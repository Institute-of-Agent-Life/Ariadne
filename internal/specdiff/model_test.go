package specdiff

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

// The runs of proposals about the model are compared with the run that they are from.
func models(t *testing.T, f *t04.Suite) {
	d, e := branch.Open(f.Runs, f.Work)
	t04.Must(t, e)
	defer d.Close()
	base := f.IDs["A"]
	sample, spec := branch.Change{Lever: "sample", Old: "original", New: "common_lag"}, branch.Change{Lever: "spec", Old: "old", New: "new"}
	run := func(name string, changes ...branch.Change) string {
		t.Helper()
		x, e := d.Run(allowed(t, d, branch.Input{RequestID: "proposal-model-" + name, Base: branch.Base{Run: base}, Scope: "model", Changes: changes}))
		t04.Must(t, e)
		if x.Status != "succeeded" {
			t.Fatal(x)
		}
		return x.Run
	}
	b, c := run("B", sample), run("C", spec, sample)
	table := seq(t, f, SequenceRequest{OriginalOld: base, CommonOld: b, CommonNew: c})
	raw := verified(t, f.Runs, f.Work, table)
	for i, name := range []string{"A", "B", "C"} {
		want := f.Oracle.Cells["base-"+name]
		if cell := table.Cells[i]; cell.Status != OK || cell.N != want.N {
			t.Fatal(name, cell)
		}
		t04.Near(t, t04.Float(t, table.Cells[i].Estimate), want.Estimate)
	}
	t04.Near(t, t04.Float(t, *table.Total), f.Oracle.Deltas["total"])

	inference, e := Inference(f.Runs, f.Work, InferenceRequest{Runs: []string{base, run("vcov", branch.Change{Lever: "vcov", Old: "cluster_app", New: "hc1"})}})
	t04.Must(t, e)
	verified(t, f.Runs, f.Work, inference)
	lists, e := Lists(f.Runs, f.Work, ListsRequest{A: base, B: run("products", branch.Change{Lever: "products", Old: "original", New: "reselect"}), By: "product"})
	t04.Must(t, e)
	if !slices.Equal(lists.Exited.Names, f.Oracle.Lists["exited"]) || !slices.Equal(lists.Entered.Names, f.Oracle.Lists["entered"]) {
		t.Fatal(lists.Exited.Names, lists.Entered.Names)
	}
	verified(t, f.Runs, f.Work, lists)
	engines, e := Engines(f.Runs, f.Work, EnginesRequest{A: base, B: run("engine", branch.Change{Lever: "engine", Old: "r", New: "python"})})
	t04.Must(t, e)
	if engines.Status != "agree" {
		t.Fatal(engines.Status, engines.FirstDivergence)
	}
	verified(t, f.Runs, f.Work, engines)

	// Only the branch and the note of the derivation can differ.
	before, e := readRun(f.Runs, f.Work, base, false)
	t04.Must(t, e)
	after, e := readRun(f.Runs, f.Work, b, false)
	t04.Must(t, e)
	file := t04.Read(t, filepath.Join(f.Runs, b, "evidence/files/t04.lineage.json"))
	declared := lineage.Open(filepath.Join(f.Runs, b)).Declaration
	for name, change := range map[string][2]string{
		"":           {"", ""},
		"rule":       {"保留的每条记 1", "保留的每条记 2"},
		"key":        {`"key": "notice"`, `"key": "seq"`},
		"question":   {"有何关系", "有无关系"},
		"note":       {`；派生：`, `；派生了：`},
		"other note": {`；派生：`, `；派定：`},
		"new field":  {`"synthetic": true`, `"synthetic": true, "x": 1`},
		"space":      {`"synthetic": true`, `"synthetic":  true`},
	} {
		edited := bytes.Replace(file, []byte(change[0]), []byte(change[1]), 1)
		if name != "" && bytes.Equal(edited, file) {
			t.Fatal("nothing changed", name)
		}
		x := *after
		x.lineage = normalizedLineage(edited, declared, after.Derivation)
		if same := len(prerequisites(before, &x, false)) == 0; same != (name == "") {
			t.Error(name, prerequisites(before, &x, false))
		}
	}

	// Other bytes of a label are another declaration, also if they spell the same text.
	label := []byte(`"同 App 同月同文计一次`)
	for _, spelled := range []string{`"\u540c App 同月同文计一次`, `" 同 App 同月同文计一次`, `"同 App 同月同文计一次 `} {
		edited := bytes.Replace(file, label, []byte(spelled), 1)
		if bytes.Equal(edited, file) || bytes.Equal(normalizedLineage(edited, declared, after.Derivation), before.lineage) {
			t.Error(spelled)
		}
	}

	// The command has to be the one that the proposal asked for.
	v, e := estmodel.Archive(f.Runs, b)
	t04.Must(t, e)
	argv := slices.Clone(v.Manifest.Steps[0].Pipeline[0])
	v.Close()
	argv[slices.Index(argv, "--sample")+1] = "original"
	forged := rebound(t, f.Runs, argv, b, base, c)
	_, e = estmodel.Open(forged, b)
	rejected(t, e, "model_mismatch", "steps[0].pipeline[0].argv.--sample")
	_, e = Verify(forged, f.Work, raw)
	rejected(t, e, "unverified_derivation", "job.binding")
}

// spelled are ways to write a character in JSON that the encoder of Go does not choose.
var spelled = []string{`合成&计数`, `合成<计数`, `合成>计数`, `合成\/计数`, `合成\u4e2d计数`}

// A derivation leaves the label that the study wrote as it is, and only adds to it.
func labels(t *testing.T, f *t04.Suite) {
	base := f.Add(t, "labels", "A", func(t *testing.T, s t04.Source) {
		nodes := ""
		for i, label := range spelled {
			nodes += fmt.Sprintf(`{"id": "f-clean-%d", "kind": "cleaning", "level": "membership", "label": "%s"},`+"\n", i, label)
		}
		s.Replace(t, "t04.lineage.json", `      {
        "id": "f-agg",`, nodes+`      {
        "id": "f-agg",`)
	})
	d, e := branch.Open(f.Runs, f.Work)
	t04.Must(t, e)
	defer d.Close()
	run := func(name string, changes ...branch.Change) string {
		t.Helper()
		x, e := d.Run(allowed(t, d, branch.Input{RequestID: "proposal-labels-" + name, Base: branch.Base{Run: base}, Scope: "model", Changes: changes}))
		t04.Must(t, e)
		note := string(t04.JSON(t, "；派生："+string(t04.JSON(t, changes))))[1:]
		file := string(t04.Read(t, filepath.Join(f.Runs, x.Run, "evidence/files/t04.lineage.json")))
		for _, label := range spelled {
			if !strings.Contains(file, `"`+label+note) {
				t.Errorf("%s: %s is written in another way", name, label)
			}
		}
		return x.Run
	}
	sample, spec := branch.Change{Lever: "sample", Old: "original", New: "common_lag"}, branch.Change{Lever: "spec", Old: "old", New: "new"}
	table := seq(t, f, SequenceRequest{OriginalOld: base, CommonOld: run("B", sample), CommonNew: run("C", sample, spec)})
	for i, cell := range table.Cells[:3] {
		if cell.Status != OK {
			t.Fatal(i, cell)
		}
	}
	verified(t, f.Runs, f.Work, table)
}

// An older derivation wrote the whole declaration again. Its runs have the notes in the
// same bytes, and are compared as they were.
func TestOlderNotes(t *testing.T) {
	t.Parallel()
	raw := t04.Read(t, t04.Root+"t04.lineage.json")
	var d lineage.Declaration
	t04.Must(t, json.Unmarshal(raw, &d))
	i := slices.IndexFunc(d.Flow.Nodes, func(n lineage.FlowNode) bool { return n.Kind == "cleaning" })
	d.Flow.Nodes[i].Label = "合成 A&B <一次>"
	base := t04.JSON(t, d)
	older := func(id string, changes ...branch.Change) ([]byte, *baseline.Derivation) {
		var next lineage.Declaration
		t04.Must(t, json.Unmarshal(base, &next))
		next.Branch = lineage.Branch{ID: id, Label: id, Purpose: "核对"}
		next.Flow.Nodes[i].Label += "；派生：" + string(t04.JSON(t, changes))
		return t04.JSON(t, next), &baseline.Derivation{Changes: changes}
	}
	want := normalizedLineage(base, &d, nil)
	for _, change := range []branch.Change{{Lever: "spec", Old: "old", New: "new"}, {Lever: "restore_record", Add: []string{"n0008"}}} {
		file, x := older("prop-"+change.Lever, change)
		if got := normalizedLineage(file, &d, x); !bytes.Equal(got, want) {
			t.Errorf("%s\n%s", got, want)
		}
	}
}
