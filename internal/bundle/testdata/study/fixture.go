// Package study creates actual P01/P03/P04 records in private test directories.
package study

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

type Fixture struct {
	*t04.Suite
	Proposal, Derived, Other, Twin, Auth string
	TwinDerived                          string // from the proposal Twin
	Sequence                             []byte
}

func Propose(t *testing.T, f *t04.Suite, d *branch.Dispatcher, base string) string {
	t.Helper()
	r := lineage.Open(filepath.Join(f.Runs, base))
	if !r.Eligibility.OK() {
		t.Fatal(r.Eligibility)
	}
	keys := []string{"n0007", "n0008"}
	if r.Declaration.Study.ID == "t01" {
		keys = []string{"c00649", "c00650"}
	}
	req := t04.SHA([]byte(base))[:32]
	id := "sel-" + t04.SHA([]byte(base + "\n" + req))[:32]
	var items []any
	for _, k := range keys {
		rec, e := r.Record(k)
		t04.Must(t, e)
		items = append(items, map[string]any{"run": base, "record": k, "unit": rec.Unit, "start": 0, "end": 1, "text": string([]rune(*rec.Text)[:1]), "record_sha256": t04.SHA([]byte(*rec.Text))})
	}
	sel := map[string]any{"schema": "ariadne.selection/v1", "synthetic": r.Declaration.Synthetic, "id": id, "request_id": req, "context": map[string]string{"run": base, "study": r.Declaration.Study.ID, "branch": r.Declaration.Branch.ID}, "items": items}
	t04.Write(t, filepath.Join(f.Work, "selections", id, "selection.json"), t04.JSON(t, sel))
	a := map[string]branch.Answer{}
	for _, k := range []string{"duplicate_capture", "same_account", "same_event", "same_phenomenon", "original_speaker", "text_source"} {
		a[k] = branch.Answer{Value: "undetermined", Basis: "合成依據"}
	}
	_, e := d.JudgeRequest("judge-"+req, branch.JudgmentInput{Selection: id, Answers: a})
	t04.Must(t, e)
	p, e := d.Propose(branch.Input{RequestID: "proposal-" + req, Base: branch.Base{Run: base}, Scope: "record", Changes: []branch.Change{{Lever: "restore_record", Add: keys[1:]}}, Selection: &branch.Reference{ID: id}, CreatedBy: "tester", Label: "合成恢復", Purpose: "核對", Reason: "PRIVATE_REASON_824"})
	t04.Must(t, e)
	v, e := d.PreviewRequest("preview-"+req, p.ID)
	t04.Must(t, e)
	if !v.InScope || v.Status != "succeeded" || v.Version != 1 {
		t.Fatal(v.Status)
	}
	return p.ID
}

func Run(t *testing.T, d *branch.Dispatcher, props ...string) (string, string) {
	t.Helper()
	var items []branch.Item
	for _, p := range props {
		items = append(items, branch.Item{Proposal: p, Version: 1})
	}
	a, e := d.Authorize("tester", "合成測試授權", items, 1)
	t04.Must(t, e)
	result, e := d.Run(branch.Request{Proposal: props[0], Authorization: a.ID, RequestID: "exec-" + props[0], RequestedBy: "tester"})
	t04.Must(t, e)
	if result.Status != "succeeded" {
		t.Fatal(result)
	}
	return result.Run, a.ID
}

func New(t *testing.T, mixed bool) *Fixture {
	t.Helper()
	f := &Fixture{Suite: t04.New(t)}
	d, e := branch.Open(f.Runs, f.Work)
	t04.Must(t, e)
	defer d.Close()
	f.Load(t, "A")
	f.Proposal = Propose(t, f.Suite, d, f.IDs["A"])
	if mixed {
		base := f.Add(t, "t01", "../p02-three-maps/t01/base", nil)
		f.Other = Propose(t, f.Suite, d, base)
		other, _ := Run(t, d, f.Other)
		c, e := contrast.Generate(f.Runs, f.Work, contrast.Request{Base: base, Against: []string{other}})
		t04.Must(t, e)
		t04.Write(t, f.Work+"/comparisons/other.json", t04.JSON(t, c))
		twin := f.Add(t, "twin", "A", func(t *testing.T, s t04.Source) {
			s.M.Synthetic = false
			s.Replace(t, "t04.lineage.json", `"synthetic": true`, `"synthetic": false`)
		})
		f.Twin = Propose(t, f.Suite, d, twin)
		f.TwinDerived, _ = Run(t, d, f.Twin)
	}
	f.Derived, f.Auth = Run(t, d, f.Proposal)
	t04.Must(t, specdiff.VerifyDerived(f.Runs, f.Work, f.Derived))
	f.Load(t, "B", "C")
	q := specdiff.SequenceRequest{OriginalOld: f.IDs["A"], CommonOld: f.IDs["B"], CommonNew: f.IDs["C"]}
	table, e := specdiff.Sequence(f.Runs, f.Work, q)
	t04.Must(t, e)
	for _, c := range table.Cells[:3] {
		want := f.Oracle.Cells["base-"+c.Cell]
		if c.CellEstimate == nil || c.N != want.N {
			t.Fatal(c)
		}
		t04.Near(t, t04.Float(t, c.Estimate), want.Estimate)
		t04.Near(t, t04.Float(t, c.SE), want.SE["cluster_app"])
	}
	f.Sequence = t04.JSON(t, table)
	return f
}

func Load(t *testing.T, name string, dst any) {
	t.Helper()
	t04.Must(t, json.Unmarshal(t04.Read(t, t04.Root+"trials/"+name+".json"), dst))
}
