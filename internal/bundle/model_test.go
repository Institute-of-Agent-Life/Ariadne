package bundle

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// A proposal about the model and its run are handed over and shared like others.
func modelsTest(t *testing.T, f *study.Fixture, q Request) {
	runs, w := t.TempDir(), copyWork(t, f)
	t04.Copy(t, runs, f.Runs)
	d, e := branch.Open(runs, w)
	t04.Must(t, e)
	defer d.Close()
	p, e := d.Propose(branch.Input{RequestID: "proposal-model", Base: branch.Base{Run: f.IDs["A"]}, Scope: "model", Changes: []branch.Change{{Lever: "sample", Old: "original", New: "common_lag"}}, CreatedBy: "tester", Label: "合成樣本", Purpose: "核對", Reason: "PRIVATE_REASON_826"})
	t04.Must(t, e)
	_, e = d.PreviewRequest("preview-model", p.ID)
	t04.Must(t, e)
	run, _ := study.Run(t, d, p.ID)

	file, _ := emit(t, runs, w, q, "model")
	target := t.TempDir() + "/received"
	_, e = Open(file, target)
	t04.Must(t, e)
	rep, e := Check(target, nil)
	t04.Must(t, e)
	if x := runCheck(t, rep, run); !x.Rerunnable {
		t.Fatalf("%+v", x)
	}
	got, e := branch.ParseProposal(t04.Read(t, target+"/workspace/proposals/"+p.ID+"/proposal.json"), p.ID, refs.Study{ID: "t04", Synthetic: true})
	t04.Must(t, e)
	if got.Scope != "model" || got.ContentSHA256 != p.ContentSHA256 {
		t.Fatalf("%+v", got)
	}
	_, e = estmodel.Open(target+"/runs", run)
	t04.Must(t, e)

	// Its sample lacks one product of a month, as that of the same run by hand does.
	suite := *f.Suite
	suite.Runs, suite.IDs = runs, map[string]string{"model": run}
	_, alone := emit(t, only(t, &study.Fixture{Suite: &suite}, "model"), t.TempDir(), sharing(0), "alone")
	docs := map[string]json.RawMessage{}
	for name, b := range alone.members {
		docs[name] = b
	}
	assertSuppressed(t, t04.JSON(t, []any{alone.m, docs}))
	_, shared := emit(t, runs, w, sharing(0), "shared-model")
	for name, b := range shared.members {
		if bytes.Contains(b, []byte(p.Reason)) || bytes.Contains(b, []byte("n0008")) {
			t.Error("shared", name)
		}
	}
}
