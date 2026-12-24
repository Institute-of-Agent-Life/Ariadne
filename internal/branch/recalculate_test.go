package branch

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func (f *fixture) ref(t *testing.T) refs.Ref {
	t.Helper()
	r := lineage.Open(filepath.Join(f.runs, f.base))
	return refs.Ref{Study: refs.Study{ID: r.Declaration.Study.ID, Synthetic: r.Declaration.Synthetic}, Kind: "run", ID: f.base, SHA256: sum(read(t, filepath.Join(f.runs, f.base, "run.json")))}
}

func TestProposeIf(t *testing.T) {
	f := setup(t, "t01", "interaction", nil)
	in := input(f.base, "group", f.selection(t, "c00650"), Change{Lever: "restore", Base: []string{}, Add: []string{focus}, Remove: []string{}})
	in.RequestID = ""
	raw, e := json.Marshal(in)
	must(t, e)
	no := &refs.Refusal{Reason: "levers_changed"}
	asked := 0
	refuse := func() error { asked++; return no }
	allow := func() error { asked++; return nil }

	// What the condition refuses comes back as it is, and nothing is proposed.
	_, e = f.ProposeIf(raw, "child-1", refuse)
	if got := (*refs.Refusal)(nil); !errors.As(e, &got) || got.Reason != no.Reason {
		t.Fatalf("the reason was lost: %v", e)
	}
	if all, e := f.Proposals(); e != nil || len(all) != 0 {
		t.Fatal(all, e)
	}
	made, e := f.ProposeIf(raw, "child-1", allow)
	must(t, e)
	p, e := f.Proposal(made.ID)
	must(t, e)
	if p.RequestID != "child-1" || p.ContentSHA256 != made.ContentSHA256 {
		t.Fatalf("%+v", p)
	}
	// Later the condition is no longer asked.
	again, e := f.ProposeIf(raw, "child-1", refuse)
	must(t, e)
	if again != made || asked != 2 {
		t.Fatal(again, asked)
	}
	// Another input under the same id is another request, also one that the
	// condition would let through.
	for name, change := range map[string]func(*Input){"reason": func(x *Input) { x.Reason = "另一个理由" },
		"lever": func(x *Input) { x.Changes = []Change{{Lever: "definition", Old: "a", New: "b"}} },
		"set": func(x *Input) {
			x.Changes = []Change{{Lever: "restore", Base: []string{}, Add: []string{focus, "c00001"}, Remove: []string{}}}
		},
		"base":      func(x *Input) { x.Base.RunSHA256 = strings.Repeat("0", 64) },
		"selection": func(x *Input) { x.Selection = nil }} {
		other := in
		change(&other)
		raw, e := json.Marshal(other)
		must(t, e)
		if got, e := f.ProposeIf(raw, "child-1", allow); !errors.Is(e, ErrConflict) || got != (refs.Receipt{}) {
			t.Errorf("another %s: %v %v", name, got, e)
		}
	}
	// Neither does another base run make it another request, even one that the
	// condition refuses. Without the id it would be a proposal of its own.
	first := f.base
	f.generate(t, t.TempDir(), "t01", "interaction", nil)
	elsewhere := in
	elsewhere.Base, elsewhere.Selection = Base{Run: f.base}, &Reference{ID: f.selection(t, "c00650")}
	f.base = first
	nowhere := in
	nowhere.Base = Base{Run: "run-none"}
	for name, other := range map[string]Input{"a run that is there": elsewhere, "a run that is not": nowhere} {
		raw, e := json.Marshal(other)
		must(t, e)
		for _, cond := range []func() error{refuse, allow} {
			if got, e := f.ProposeIf(raw, "child-1", cond); !errors.Is(e, ErrConflict) || got != (refs.Receipt{}) || asked != 2 {
				t.Errorf("%s: %v %v %d", name, got, e, asked)
			}
		}
	}
	if all, e := f.Proposals(); e != nil || len(all) != 1 {
		t.Fatal(len(all), e)
	}
	fromSecond, e := json.Marshal(elsewhere)
	must(t, e)
	if got, e := f.ProposeIf(fromSecond, "child-other", func() error { return nil }); e != nil || got == made {
		t.Fatal("the other run is no base at all:", got, e)
	}
	// The whole name of the same base is no difference.
	same := in
	same.Base = p.Base
	whole, e := json.Marshal(same)
	must(t, e)
	if again, e = f.ProposeIf(whole, "child-1", refuse); e != nil || again != made || asked != 2 {
		t.Fatal(again, e, asked)
	}
	if name, e := f.Request(made.ID); e != nil || name != "child-1" {
		t.Fatal(name, e)
	}
	if name, e := f.Request("prop-elsewhere"); e != nil || name != "" {
		t.Fatal(name, e)
	}
	in.RequestID = "mine"
	raw, e = json.Marshal(in)
	must(t, e)
	if _, e = f.ProposeIf(raw, "child-2", allow); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	// The condition runs under the lock of the dispatcher.
	in.RequestID = ""
	raw, _ = json.Marshal(in)
	_, e = f.ProposeIf(raw, "child-3", func() error {
		other, e := os.OpenFile(filepath.Join(f.work, "dispatch.lock"), os.O_RDWR, 0)
		must(t, e)
		defer other.Close()
		if e = syscall.Flock(int(other.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); !errors.Is(e, syscall.EWOULDBLOCK) {
			t.Error("the lock is free")
		}
		return no
	})
	if e == nil {
		t.Fatal("no refusal")
	}
}

func TestTrustedRuns(t *testing.T) {
	f := setup(t, "t01", "interaction", nil)
	run := f.ref(t)
	must(t, f.Trusted(run.Study, run.ID, run.SHA256))
	real := run.Study
	real.Synthetic = false
	for name, x := range map[string]struct {
		study    refs.Study
		run, sha string
		want     error
	}{
		"another study":       {refs.Study{ID: "other", Synthetic: true}, run.ID, run.SHA256, refs.ErrStudy},
		"the real namesake":   {real, run.ID, run.SHA256, refs.ErrStudy},
		"another digest":      {run.Study, run.ID, strings.Repeat("0", 64), refs.ErrDigest},
		"a run that is not":   {run.Study, "run-none", run.SHA256, refs.ErrNotFound},
		"a path as its name":  {run.Study, "../work", run.SHA256, refs.ErrNotFound},
		"what was not wanted": {run.Study, "", run.SHA256, refs.ErrNotFound},
	} {
		if e := f.Trusted(x.study, x.run, x.sha); !errors.Is(e, x.want) {
			t.Errorf("%s: %v", name, e)
		}
	}
	levers, model, e := f.Declarations(run)
	must(t, e)
	v, e := baseline.OpenVerified(filepath.Join(f.runs, f.base))
	must(t, e)
	defer v.Close()
	for _, x := range v.Record.Files {
		if x.Path == "levers.json" && x.SHA256 != levers {
			t.Error(levers)
		}
	}
	if model != "" {
		t.Error(model)
	}
	changed := run
	changed.SHA256 = strings.Repeat("0", 64)
	if _, _, e = f.Declarations(changed); !errors.Is(e, refs.ErrDigest) {
		t.Error(e)
	}

	save(t, filepath.Join(f.work, "quarantine", f.base+".json"), quarantine{f.base, run.SHA256, "preview_mismatch", []string{focus}})
	if e = f.Trusted(run.Study, run.ID, run.SHA256); !errors.Is(e, ErrQuarantine) {
		t.Error(e)
	}
	refusedFor(t, f, run, "base_run_quarantined")
}

func refusedFor(t *testing.T, f *fixture, run refs.Ref, reason string) {
	t.Helper()
	_, _, e := f.Declarations(run)
	if no := (*refs.Refusal)(nil); !errors.As(e, &no) || no.Reason != reason {
		t.Errorf("got %v, want %s", e, reason)
	}
}

// No dispatcher can change a model yet. It says so for good, and does not leave
// the recalculation waiting.
func TestModelLeverIsMissing(t *testing.T) {
	f := setup(t, "t01", "base", func(src string) {
		raw := read(t, filepath.Join(src, "t01", "levers.json"))
		var l map[string]any
		must(t, json.Unmarshal(raw, &l))
		l["levers"] = append(l["levers"].([]any), map[string]any{"id": "spec", "label": "规格", "kind": "model", "flag": "--spec", "default": "full"})
		patch(t, src, "levers.json", string(raw), string(encode(l)))
	})
	refusedFor(t, f, f.ref(t), "model_lever_missing")
}

// The proposal keeps the files in their order and names the change and the record
// of the scripts. The same request without them is still the same.
func TestProposeIfReplaced(t *testing.T) {
	t.Parallel()
	f := inputs(t, nil)
	script := f.amended(t, cleaner, `value = number(100 * numerator / denominator)`, `value = number(50 * numerator / denominator)`)
	list := append([]Replace{f.put(t, cleaner, upload(script), []byte(script))}, f.pair(t, units, 2, f.newUnits(t))...)
	in := f.input("", list...)
	ask := func(in Input, cond func() error) (refs.Receipt, error) {
		raw, e := json.Marshal(in)
		must(t, e)
		return f.ProposeIf(raw, "child-inputs", cond)
	}
	never := func() error { t.Error("asked for a proposal that exists"); return nil }
	made, e := ask(in, func() error { return nil })
	must(t, e)
	if again, e := ask(in, never); e != nil || again != made {
		t.Fatal("the same request", again, e)
	}
	p, e := f.Proposal(made.ID)
	must(t, e)
	other := in
	other.Replace = list[1:]
	named := in
	named.Changes = []Change{{Lever: scopeInputs, Old: p.Changes[0].Old, New: p.Changes[0].Old}}
	coded := in
	coded.Code = &Code{ID: p.Code.ID}
	for name, in := range map[string]Input{"fewer files": other, "another change": named, "a record of code": coded} {
		if got, e := ask(in, never); !errors.Is(e, ErrConflict) || got != (refs.Receipt{}) {
			t.Error(name, got, e)
		}
	}
}
