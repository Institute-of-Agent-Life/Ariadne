package egress

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func read(t *testing.T, s *jobs.Store, name string) []byte {
	t.Helper()
	b, e := s.Root.ReadFile(name)
	must(t, e)
	return b
}
func jsonBytes(v any) []byte {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return b
}

var fields = Fields{"comment_id", "account", "text", "label", []string{"unit", "product", "month"}}

func syntheticExecutor(name string) policy.Executor {
	return policy.Executor{Kind: "cli", DeviceID: "fixture", InstanceID: name, Workdir: "study", Tool: policy.Tool{Name: name, Path: "tool", Version: "1"}}
}

var summary = Access{Recipient: syntheticExecutor("agent").Fingerprint(), Study: "t01", Synthetic: jobs.Synthetic, Level: "summary", Channel: "fake", PolicyVersion: 1}
var other = Access{Recipient: syntheticExecutor("other").Fingerprint(), Study: "t01", Synthetic: jobs.Synthetic, Level: "summary", Channel: "another", PolicyVersion: 1}

func archiveRun(t *testing.T, tmp, name string, old, next string) string {
	t.Helper()
	dir := tmp + "/src/t01/"
	file := dir + "data/" + name + ".csv"
	original, e := os.ReadFile(file)
	must(t, e)
	changed := bytes.Replace(original, []byte(old), []byte(next), 1)
	if bytes.Equal(changed, original) {
		t.Fatal("unchanged")
	}
	must(t, os.WriteFile(file, changed, 0600))
	manifest := dir + "base.manifest.json"
	raw, e := os.ReadFile(manifest)
	must(t, e)
	raw = bytes.ReplaceAll(raw, []byte(hash(original)), []byte(hash(changed)))
	var m baseline.Manifest
	must(t, json.Unmarshal(raw, &m))
	must(t, os.WriteFile(manifest, raw, 0600))
	d, e := baseline.Digest(manifest)
	must(t, e)
	must(t, os.WriteFile(manifest, bytes.Replace(raw, []byte(m.Confirmation.Digest), []byte(d), 1), 0600))
	line, status, e := baseline.Run(manifest, tmp+"/runs")
	must(t, e)
	if status != 0 {
		t.Fatal(line)
	}
	return strings.Fields(line)[1]
}
func fixture(t *testing.T) *Catalog {
	t.Helper()
	tmp := t.TempDir()
	must(t, os.CopyFS(tmp+"/src", os.DirFS("../../examples/p02-three-maps")))
	must(t, os.CopyFS(tmp+"/agents", os.DirFS("../../examples/p04-agents")))
	run := archiveRun(t, tmp, "batch-2025-07", "没问我就把内容改了，想要自己选。", "短句甲")
	c, e := Open(tmp+"/runs", run, fields)
	must(t, e)
	return c
}
func workspace(t *testing.T) *jobs.Store {
	root, e := os.OpenRoot(t.TempDir())
	must(t, e)
	t.Cleanup(func() { root.Close() })
	s := &jobs.Store{Root: root}
	for _, name := range []string{"agent", "other"} {
		must(t, policy.ConfirmExecutor(s, syntheticExecutor(name), true))
	}
	must(t, policy.Publish(s, policy.Policy{Study: "t01", Synthetic: jobs.Synthetic, Channels: map[string]policy.Channel{
		summary.Channel: {Fingerprint: summary.Recipient, Autonomy: "trial", Egress: "full"},
		other.Channel:   {Fingerprint: other.Recipient, Autonomy: "trial", Egress: "summary"},
	}}, true, 0))
	return s
}

type pick struct {
	Key        string
	Start, End int
}

// Serve is the real service. It uses this package, so only the external part
// of the tests can import it.
var Serve func(context.Context, string, string, string, io.Reader, io.Writer) error

func selectText(t *testing.T, s *jobs.Store, c *Catalog, picks ...pick) Access {
	t.Helper()
	in, w := io.Pipe()
	out, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- Serve(context.Background(), c.runs, s.Root.Name(), "127.0.0.1:0", in, writer)
		writer.Close()
	}()
	defer func() { w.Close(); must(t, <-done); out.Close() }()
	var ready struct{ URL, Token string }
	must(t, json.NewDecoder(out).Decode(&ready))
	var items []any
	for _, p := range picks {
		items = append(items, map[string]any{"run": c.run.ID, "record": p.Key, "start": p.Start, "end": p.End})
	}
	req := hash(jsonBytes(items))[:32]
	ctx := lineage.Context{Study: "t01", Branch: "base", Run: c.run.ID, Map: "tree", Object: lineage.Object{Kind: "coefficient", ID: "x"}, Sample: []string{}}
	body := jsonBytes(map[string]any{"request_id": req, "context": ctx, "items": items, "note": "synthetic"})
	r, e := http.NewRequest("POST", ready.URL+"/v1/selections", bytes.NewReader(body))
	must(t, e)
	r.Header.Set("Authorization", "Bearer "+ready.Token)
	resp, e := http.DefaultClient.Do(r)
	must(t, e)
	defer resp.Body.Close()
	if resp.StatusCode != 201 && resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatal(resp.Status, string(b))
	}
	a := summary
	a.Level = "excerpt"
	a.Selection = "sel-" + hash([]byte(c.run.ID + "\n" + req))[:32]
	a.GrantID = "view"
	return a
}
func grant(t *testing.T, s *jobs.Store, c *Catalog, a Access, n int) {
	t.Helper()
	p, e := policy.Current(s, a.owner())
	must(t, e)
	sel, e := c.selection(s, a.Selection)
	must(t, e)
	p.Grants = []policy.Grant{{ID: a.GrantID, Fingerprint: a.Recipient, Action: "read_excerpt", Limits: budget.Limits{Count: n}, ExpiresAt: time.Now().Add(time.Hour), Object: policy.Object{Study: a.Study, Synthetic: a.Synthetic, BaseRunSHA256: c.base, Selection: a.Selection, SelectionSHA256: sel.digest}}}
	must(t, policy.Publish(s, p, true, p.Version))
}

func publish(t *testing.T, c *Catalog, s *jobs.Store, id string, a Access, report Report) string {
	t.Helper()
	rec, e := c.Publish(s, id, a, report)
	must(t, e)
	b := read(t, s, content(id))
	if rec.SHA256 != hash(b) || rec.Bytes != len(b) || !rec.Passed || bytes.Contains(b, []byte("c00001")) || !bytes.Equal(read(t, s, receipt(id)), jsonBytes(rec)) {
		t.Fatal(string(b))
	}
	return string(b)
}
func TestArchivedDisclosure(t *testing.T) {
	c := fixture(t)
	s := workspace(t)
	if _, e := Open(c.runs, c.run.ID, Fields{Key: "missing", Text: "missing"}); e == nil {
		t.Fatal("invalid disclosure schema")
	}
	rows := c.data["data/comments.csv"]
	first, second := rows[1], rows[2]
	short := first[6]
	for _, r := range c.data["data/batch-2025-07.csv"][1:] {
		if len([]rune(r[6])) < len([]rune(short)) {
			short = r[6]
		}
	}
	if len([]rune(short)) >= 8 {
		t.Fatal(short)
	}
	t.Logf("shortest archived text %d characters", len([]rune(short)))
	for name, data := range map[string]string{"short": short, "sentence": first[6], "normalized": " " + strings.Join(strings.Split(first[6], ""), " "), "eight": string([]rune(first[6])[1:9]), "key": first[0], "hash": hash([]byte(first[0])), "account": first[5], "row": strings.Join(c.data["data/units.csv"][1], ","), "numbers": "57.9 4.9 43.6", "escaped": `"\u006300001"`} {
		t.Run(name, func(t *testing.T) {
			if c.Check(s, summary, []byte(data)) == nil || c.Log([]byte(data)) != "" {
				t.Error("disclosed", name)
			}
		})
	}
	if c.Log([]byte("Authorization: Bearer synthetic-secret")) != "" {
		t.Error("credentials")
	}
	a := selectText(t, s, c, pick{first[0], 0, len([]rune(first[6]))})
	if _, e := c.Stage(s, "unauthorized", a, []Reference{{Kind: "copy", Seed: "seed"}}); e == nil {
		t.Fatal("selected text staged without read_excerpt")
	}
	grant(t, s, c, a, 0)
	must(t, c.Check(s, a, []byte(first[6])))
	for _, val := range []string{first[0], first[5], second[6]} {
		if c.Check(s, a, []byte(val)) == nil {
			t.Error("unselected detail")
		}
	}
	r := Report{Run: c.run.ID, Units: []string{first[4]}, Rules: []string{"text"}}
	got := publish(t, c, s, "base", summary, r)
	t.Log(got)
	if !strings.Contains(got, `"denominator":12`) || !strings.Contains(got, `"numerator":1`) || !strings.Contains(got, `"n":48`) || !strings.Contains(got, "-0.345329896") {
		t.Fatal(got)
	}
	if !strings.Contains(publish(t, c, s, "other", other, r), "denominator") {
		t.Error("recipient bleed")
	}
	none := summary
	none.Level = "none"
	if _, e := c.Publish(s, "none", none, r); e == nil {
		t.Fatal("none")
	}
	must(t, s.Locked(func() error { return s.Task(jobs.Task{ID: "task", Study: "t01", Synthetic: jobs.Synthetic}) }))
	inputID, e := RecordInput(s, "task", "researcher", second[6])
	must(t, e)
	if _, e = c.Stage(s, "bad", summary, []Reference{{Kind: "input", TaskID: "task", ID: inputID}}); e == nil {
		t.Error("bad file staged")
	}
	if _, e = s.Root.Stat("egress/bad"); !os.IsNotExist(e) {
		t.Error("restricted copy written")
	}
	raw := read(t, s, receipt("bad"))
	var denied Record
	if json.Unmarshal(raw, &denied) != nil || denied.Passed || denied.Bytes != len(jsonBytes([]string{second[6]})) || bytes.Contains(raw, []byte(second[6])) {
		t.Error("missing rejection", string(raw))
	}
	for _, n := range []string{"927,1", "12,0"} {
		var x, y int
		fmt.Sscanf(n, "%d,%d", &x, &y)
		if strings.Join([]string{rows[x][1], rows[x][7]}, ",") != n {
			t.Fatal("not an archive row", n)
		}
		for _, line := range []string{n, rows[x][0] + "," + n, "[" + n + "]", fmt.Sprintf(`{"label":%d,"seq":%d}`, y, x), fmt.Sprintf(`{"text":"[%d,%d]"}`, x, y), fmt.Sprintf("seq %d label %d", x, y)} {
			if c.Check(s, summary, []byte(line)) == nil || c.Log([]byte(line)) != "" {
				t.Error("numeric disclosure", line)
			}
		}
		must(t, c.Check(s, summary, fmt.Appendf(nil, "%d 個月、%d 款", x, y)))
	}
}
