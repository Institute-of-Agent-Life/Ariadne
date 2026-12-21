package egress

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
)

func TestArchiveChanges(t *testing.T) {
	c := fixture(t)
	s := workspace(t)
	sel := selectText(t, s, c, pick{"c00650", 0, 2})
	d, e := branch.Open(c.runs, s.Root.Name())
	must(t, e)
	defer d.Close()
	p, e := d.Propose(branch.Input{RequestID: "propose", Base: branch.Base{Run: c.run.ID}, Scope: "record", Selection: &branch.Reference{ID: sel.Selection}, Changes: []branch.Change{{Lever: "restore_record", Add: []string{"c00650"}}}, Reason: "保留原话", Label: "合成", Purpose: "核对", CreatedBy: "test"})
	must(t, e)
	v, e := d.Preview(p.ID)
	must(t, e)
	a, e := d.Authorize("tester", "", []branch.Item{{Proposal: p.ID, Version: v.Version}}, 1)
	must(t, e)
	result, e := d.Run(branch.Request{Proposal: p.ID, RequestID: "restore", RequestedBy: "tester", Authorization: a.ID})
	must(t, e)
	if result.Status != "succeeded" {
		t.Fatal(result)
	}
	base := Report{Run: c.run.ID, Units: []string{"01-2025-03", "08-2025-05"}}
	u, e := c.run.Unit(base.Units[0])
	must(t, e)
	if len(u.Denominator.Members) != 12 || len(u.Excluded) != 23 {
		t.Fatal(u)
	}
	if b := publish(t, c, s, "base", summary, base); strings.Count(b, `"denominator":12`) != 2 {
		t.Fatal(b)
	}
	report := Report{Run: result.Run, Compare: c.run.ID, Units: []string{"08-2025-05"}}
	b := publish(t, c, s, "restored", summary, report)
	t.Log(b)
	if !strings.Contains(b, "抑制：會辨識 1 條記錄") || !strings.Contains(b, `"added":"抑制：少於 5 條記錄"`) || !strings.Contains(b, `"removed":0`) || strings.Contains(b, "denominator") {
		t.Fatal(b)
	}
	if rec, e := c.Publish(s, "ungranted", sel, report); e == nil || rec.Passed {
		t.Fatal("ungranted exception")
	}
	grant(t, s, c, sel, 0)
	if b := publish(t, c, s, "explicit", sel, report); !strings.Contains(b, `"denominator":13`) || !strings.Contains(b, `"added":1`) {
		t.Fatal(b)
	}
	if b := publish(t, c, s, "other", other, report); !strings.Contains(b, `"denominator":13`) {
		t.Fatal("recipient bleed", b)
	}
	changed := archiveRun(t, filepath.Dir(c.runs), "comments", "，想要自己选。,1,t01/v1", "，想要自己选。,0,t01/v1")
	label := Report{Run: changed, Units: []string{"01-2025-03"}}
	if b := publish(t, c, s, "changed", summary, label); !strings.Contains(b, "抑制：會辨識 1 條記錄") || strings.Contains(b, "denominator") {
		t.Fatal(b)
	}
	// The orphan would suppress the changed label if it were counted.
	pending := workspace(t)
	release, wait := launch(t, c, pending, "original", summary, true, "appended")
	release()
	wait()
	before := read(t, pending, ledger(summary.Recipient))
	if b := publish(t, c, pending, "changed", summary, label); !strings.Contains(b, `"numerator":0`) {
		t.Fatal("orphan influenced decision", b)
	}
	rec, e := send(c, pending, "original", summary, true)
	must(t, e)
	after := read(t, pending, ledger(summary.Recipient))
	lines := bytes.Split(bytes.TrimSpace(after), []byte("\n"))
	if !bytes.HasPrefix(after, before) || len(lines) != 3 || hash(lines[2]) != rec.LedgerSHA256 || !bytes.Contains(read(t, pending, content(rec.ID)), []byte("抑制：會辨識 1 條記錄")) {
		t.Fatal("changed decision did not replace orphan")
	}
	if b := publish(t, c, s, "label-other", other, label); !strings.Contains(b, `"numerator":0`) {
		t.Fatal(b)
	}
}

func TestSavedSelection(t *testing.T) {
	c := fixture(t)
	s := workspace(t)
	first := selectText(t, s, c, pick{"c00001", 2, 4})
	grant(t, s, c, first, 0)
	both := selectText(t, s, c, pick{"c00001", 2, 4}, pick{"c00002", 2, 4})
	second := selectText(t, s, c, pick{"c00002", 2, 4})
	fragments := selectText(t, s, c, pick{"c00001", 7, 9}, pick{"c00001", 2, 4}, pick{"c00001", 3, 5})
	sel, e := c.selection(s, fragments.Selection)
	must(t, e)
	if sel.text["c00001"] != "我就把……改了" {
		t.Fatal(sel.text)
	}
	for _, str := range []string{"没问", "没问我就把内容改", "我就把内容改了，想要", "没问我就把内容改了，想要自己选。", "更新后打开快了一点。"} {
		if c.Check(s, first, []byte(str)) == nil {
			t.Fatal("selection overrun", str)
		}
	}
	must(t, c.Check(s, first, []byte("我就")))
	path := func(a Access) string { return "selections/" + a.Selection + "/selection.json" }
	orig := read(t, s, path(first))
	var data map[string]any
	must(t, json.Unmarshal(orig, &data))
	replaceItems := func(access Access) []byte {
		var src map[string]any
		must(t, json.Unmarshal(read(t, s, path(access)), &src))
		data["items"] = src["items"]
		return jsonBytes(data)
	}
	task(t, s, "task", "t01")
	in := inputRef(t, s, "task", "我就")
	report := Report{Run: c.run.ID, Units: []string{"01-2025-03"}}
	for i, b := range [][]byte{replaceItems(both), replaceItems(second), bytes.ReplaceAll(orig, []byte(c.run.ID), []byte("another")), bytes.ReplaceAll(orig, []byte("t01"), []byte("other"))} {
		must(t, s.Root.WriteFile(path(first), b, 0600))
		if _, e := c.Publish(s, fmt.Sprint("pub-", i), first, report); e == nil {
			t.Fatal("altered selection accepted")
		}
		for j, ref := range []Reference{in, {Kind: "copy", Seed: "7"}} {
			if _, e := c.Stage(s, fmt.Sprintf("stage-%d-%d", i, j), first, []Reference{ref}); e == nil {
				t.Fatal("altered selection staged")
			}
		}
		if _, e := c.authorize(s, first, map[string]Record{}); e == nil {
			t.Fatal("untrusted difference exception")
		}
		must(t, s.Root.WriteFile(path(first), orig, 0600))
		must(t, c.Check(s, first, []byte("我就")))
	}
	if b := publish(t, c, s, "fragment", first, report); !strings.Contains(b, `"text":"我就"`) || strings.Contains(b, "没问") || strings.Contains(b, "把内容") {
		t.Fatal(b)
	}
}

func TestArchiveKeyBoundaries(t *testing.T) {
	orig := fixture(t)
	tmp := filepath.Dir(orig.runs)
	raw, e := os.ReadFile(tmp + "/src/t01/data/comments.csv")
	must(t, e)
	rows := strings.Split(string(raw), "\n")
	rows[1] = strings.Replace(rows[1], "c00001,", "12,", 1)
	rows[2] = strings.Replace(rows[2], "c00002,", "--,", 1)
	for i, row := range rows {
		if strings.Contains(row, ",02-2025-03,") {
			parts := strings.Split(row, ",")
			parts[6] = "縮小單位"
			rows[i] = strings.Join(parts, ",")
		}
	}
	id := archiveRun(t, tmp, "comments", string(raw), strings.Join(rows, "\n"))
	c, e := Open(orig.runs, id, fields)
	must(t, e)
	s := workspace(t)
	task(t, s, "task", "t01")
	for _, key := range []string{"12", "--"} {
		if _, e := c.Stage(s, "blocked"+hash([]byte(key))[:8], summary, []Reference{inputRef(t, s, "task", "查詢 "+key+" 資料")}); e == nil {
			t.Fatal(key)
		}
	}
	_, e = c.Stage(s, "ok", summary, []Reference{inputRef(t, s, "task", "查詢 2012 資料")})
	must(t, e)
	got := publish(t, c, s, "report", summary, Report{Run: id, Units: []string{"02-2025-03", "01-2025-03"}})
	if !strings.Contains(got, `"denominator":12`) || strings.Contains(got, "02-2025-03") {
		t.Fatal(got)
	}
}
