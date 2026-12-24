package specdiff

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"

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
		"":          {"", ""},
		"rule":      {"保留的每条记 1", "保留的每条记 2"},
		"key":       {`"key": "notice"`, `"key": "seq"`},
		"question":  {"有何关系", "有无关系"},
		"note":      {`；派生：`, `；派生了：`},
		"new field": {`"synthetic": true`, `"synthetic": true, "x": 1`},
		"space":     {`"synthetic": true`, `"synthetic":  true`},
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
