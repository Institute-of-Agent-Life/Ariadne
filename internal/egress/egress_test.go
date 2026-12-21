package egress

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

func TestArchivedDisclosure(t *testing.T) {
	tmp := t.TempDir()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(os.CopyFS(tmp+"/src", os.DirFS("../../examples/p02-three-maps")))
	must(os.CopyFS(tmp+"/agents", os.DirFS("../../examples/p04-agents")))
	// The supplementary batch is archived, but does not affect baseline estimates.
	dir := tmp + "/src/t01/"
	batch := dir + "data/batch-2025-07.csv"
	manifest := dir + "base.manifest.json"
	original, e := os.ReadFile(batch)
	must(e)
	changed := bytes.Replace(original, []byte("没问我就把内容改了，想要自己选。"), []byte("短句甲"), 1)
	must(os.WriteFile(batch, changed, 0600))
	raw, e := os.ReadFile(manifest)
	must(e)
	raw = bytes.ReplaceAll(raw, []byte(hash(original)), []byte(hash(changed)))
	must(os.WriteFile(manifest, raw, 0600))
	var m baseline.Manifest
	must(json.Unmarshal(raw, &m))
	d, e := baseline.Digest(manifest)
	must(e)
	must(os.WriteFile(manifest, bytes.Replace(raw, []byte(m.Confirmation.Digest), []byte(d), 1), 0600))
	line, status, e := baseline.Run(tmp+"/src/t01/base.manifest.json", tmp+"/runs")
	must(e)
	if status != 0 {
		t.Fatal(line)
	}
	v, e := baseline.OpenVerified(tmp + "/runs/" + strings.Fields(line)[1])
	must(e)
	defer v.Close()
	c, e := Archive(v, Fields{"comment_id", "account", "text", "label"})
	must(e)
	first := c.Data["data/comments.csv"][1]
	second := c.Data["data/comments.csv"][2]
	short := first[6]
	for _, r := range c.Data["data/batch-2025-07.csv"][1:] {
		if len([]rune(r[6])) < len([]rune(short)) {
			short = r[6]
		}
	}
	if len([]rune(short)) >= 8 {
		t.Fatal(short)
	}
	t.Logf("shortest archived text %d characters", len([]rune(short)))
	a := Access{Recipient: hash([]byte("agent")), Study: "t01", Level: "summary", Channel: "fake"}
	for name, data := range map[string]string{"short": short, "sentence": first[6], "normalized": " " + strings.Join(strings.Split(first[6], ""), " "), "eight": string([]rune(first[6])[1:9]), "key": first[0], "hash": hash([]byte(first[0])), "account": first[5], "row": strings.Join(c.Data["data/units.csv"][1], ","), "numbers": "57.9 4.9 43.6", "escaped": `"\u006300001"`} {
		t.Run(name, func(t *testing.T) {
			if c.Check(a, []byte(data)) == nil {
				t.Error("allowed", name)
			}
			if c.Log(a, []byte(data)) != "" {
				t.Error("log disclosed", name)
			}
		})
	}
	if c.Log(a, []byte("Authorization: Bearer synthetic-secret")) != "" {
		t.Error("credentials")
	}
	a.Level = "excerpt"
	a.Selection = "sel"
	a.Version = 1
	a.Selected = map[string]bool{first[0]: true}
	must(c.Check(a, []byte(first[6])))
	for _, val := range []string{first[0], first[5], second[6]} {
		if c.Check(a, []byte(val)) == nil {
			t.Error("unselected detail disclosed")
		}
	}
	copy, e := c.Assistant(a, "seed")
	must(e)
	for k, rows := range c.Data {
		got, e := csv.NewReader(bytes.NewReader(copy[k])).ReadAll()
		must(e)
		if len(got) != len(rows) || strings.Join(rows[0], ",") != strings.Join(got[0], ",") {
			t.Fatal(k)
		}
		if strings.HasSuffix(k, "comments.csv") && (got[1][6] != first[6] || got[1][7] != first[7] || got[1][0] == first[0] || got[1][5] == first[5] || got[1][1] == first[1] || got[2][6] == second[6]) {
			t.Error("assistant field isolation")
		}
	}
	for path, b := range c.Scripts {
		if !bytes.Equal(copy[path], b) {
			t.Error(path)
		}
	}
	root, e := os.OpenRoot(t.TempDir())
	must(e)
	defer root.Close()
	s := &jobs.Store{Root: root}
	if _, e := Archive(v, Fields{Key: "missing", Text: "missing"}); e == nil {
		t.Error("invalid disclosure schema accepted")
	}
	if e := c.Stage(s, "unauthorized", a, copy); e == nil {
		t.Error("selected text staged without read_excerpt")
	}
	a.GrantIDs = []string{"excerpt"}
	a.PolicyVersion = 1
	pol := policy.Policy{Study: a.Study, Channels: map[string]policy.Channel{
		a.Channel: {Fingerprint: a.Recipient, Autonomy: "trial", Egress: "excerpt"},
		"another": {Fingerprint: hash([]byte("other")), Autonomy: "trial", Egress: "summary"},
	}, Grants: []policy.Grant{{ID: "excerpt", Fingerprint: a.Recipient, Action: "read_excerpt", ExpiresAt: time.Now().Add(time.Hour),
		Object: policy.Object{Study: a.Study, BaseRunSHA256: v.RunSHA256(), Selection: a.Selection, SelectionVersion: a.Version}}}}
	must(policy.Publish(s, pol, true))
	if e := c.Stage(s, "assistant", a, copy); e != nil {
		for name, data := range copy {
			if c.Check(a, data) != nil {
				t.Error("cannot stage assistant", name)
			}
		}
		t.Error(e)
	}
	a.Level = "summary"
	a.Selected = nil
	ag := Aggregate{Table: "full", Unit: first[4], Members: map[string]bool{}}
	rows := c.Data["data/comments.csv"]
	for _, r := range rows[1:13] {
		ag.Members[r[0]] = r[7] == "1"
	}
	publish := func(id string) string {
		t.Helper()
		b, e := c.Publish(s, id, a, Report{Units: []Aggregate{ag}})
		must(e)
		var ev Record
		raw, e := root.ReadFile("egress/" + id + ".json")
		must(e)
		must(json.Unmarshal(raw, &ev))
		if ev.SHA256 != hash(b) || ev.Bytes != len(b) || !ev.Passed || bytes.Contains(b, []byte(first[0])) {
			t.Fatal(string(b))
		}
		return string(b)
	}
	if !strings.Contains(publish("full"), "denominator") {
		t.Fatal("safe aggregate missing")
	}
	ag.Members[rows[13][0]] = true
	for i, table := range []string{"full", "export"} {
		ag.Table = table
		if table == "export" {
			ag.Unit = "export-" + first[4]
		}
		if b := publish(fmt.Sprint("delta", i)); !strings.Contains(b, "抑制：會辨識 1 條記錄") || strings.Contains(b, "denominator") {
			t.Error("delta exposed", b)
		}
	}
	a.Level = "excerpt"
	a.Selected = map[string]bool{rows[13][0]: true}
	a.Version++
	if b, e := c.Publish(s, "ungranted", a, Report{Units: []Aggregate{ag}}); e == nil || len(b) > 0 {
		t.Error("selection alone exempted difference")
	}
	pol.Grants[0].Object.SelectionVersion = a.Version
	must(policy.Publish(s, pol, true))
	if !strings.Contains(publish("explicit"), "denominator") {
		t.Fatal("granted excerpt suppressed")
	}
	a.Selected = nil
	a.Level = "summary"
	a.Channel = "another"
	a.Recipient = hash([]byte("other"))
	if !strings.Contains(publish("other"), "denominator") {
		t.Fatal("recipient bleed")
	}
	ag.Members = map[string]bool{first[0]: true}
	if strings.Contains(publish("small"), ag.Unit) {
		t.Error("small unit")
	}
	a.Level = "none"
	if _, e = c.Publish(s, "none", a, Report{}); e == nil {
		t.Fatal("none allowed")
	}
	a.Level = "summary"
	if e = c.Stage(s, "bad", a, map[string][]byte{"sub/message": []byte(second[6])}); e == nil {
		t.Error("bad file staged")
	}
	if _, err := root.Stat("egress/bad"); !os.IsNotExist(err) {
		t.Error("restricted copy written")
	}
	raw, err := root.ReadFile("egress/bad.json")
	var denied Record
	if err != nil || json.Unmarshal(raw, &denied) != nil || denied.Passed || denied.Bytes != len(second[6]) || bytes.Contains(raw, []byte(second[6])) {
		t.Error("missing rejection record", err)
	}
}

func TestIndependentCounts(t *testing.T) {
	old := Aggregate{Members: map[string]bool{"1": true, "2": true, "3": false, "4": false, "5": false}}
	next := Aggregate{Members: map[string]bool{"1": true, "2": true, "3": false, "4": false, "5": false, "6": true, "7": false, "8": false, "9": false, "10": false}}
	if n := delta(old, next, Access{}); n != 1 {
		t.Errorf("one identifiable positive out of five additions was released: %d", n)
	}
	if n := delta(old, next, Access{Level: "excerpt", Selection: "s", Version: 1, Selected: map[string]bool{"6": true}}); n != 0 {
		t.Error(n)
	}
}
