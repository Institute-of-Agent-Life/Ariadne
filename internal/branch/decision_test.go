package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

// Earlier decisions belong to an answer. In a stored proposal they are forged.
func TestForgedPrior(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	p := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"}))
	if got, e := f.Proposal(p.ID); e != nil || got.Prior != nil {
		t.Fatal(got, e)
	}
	forged := *p
	forged.Prior = []PriorDecision{{Decision: decisions.Decision{Reason: "synthetic"}}}
	must(t, f.Workspace().WriteFile("proposals/"+p.ID+"/proposal.json", encode(forged), 0600))
	if _, e := f.Proposal(p.ID); !errors.Is(e, ErrStale) {
		t.Fatal(e)
	}
}

func TestPin(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	ref, e := f.Pin(decisions.Ref{Kind: "run", ID: f.base})
	must(t, e)
	if len(ref.SHA256) != 64 {
		t.Fatal(ref)
	}
	ref.SHA256 = hash(nil)
	if _, e = f.Pin(ref); !errors.Is(e, ErrStale) {
		t.Fatal("another content", e)
	}
	for _, ref := range []decisions.Ref{{Kind: "run", ID: "none"}, {Kind: "run", ID: "../x"}, {Kind: "note", File: "dispatch.lock", Version: 1}, {Kind: "word", ID: "x"}} {
		if got, e := f.Pin(ref); e == nil {
			t.Error(got)
		}
	}
}

// enter sends one adoption through one of the two entries.
func (f *fixture) enter(entry, request, run, by string, p *Proposal) error {
	if entry == "adoption" {
		_, e := f.AdoptRequest(request, p.ID, run, by)
		return e
	}
	_, e := f.Decide(request, []string{p.ID, run, by}, func(d *Dispatcher) (*decisions.Intent, error) {
		_, in, e := d.PlanAdoption("adopt-"+hash([]byte(request))[:32], request, p.ID, run, by)
		if e == nil {
			in.Decision.Entry, in.Decision.PreviewSHA256 = decisions.EntryDecision, new(hash(nil))
		}
		return in, e
	})
	return e
}

// One request id means one thing, whichever entry it comes through, also while
// there is only an index.
func TestOneRequest(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	p := f.propose(t, input(f.base, "group", f.selection(t, "c00650"), Change{Lever: "restore", Add: []string{focus}}))
	res, e := f.Run(f.authorize(t, p))
	must(t, e)
	if e := f.enter("decision", migrated+"adopt-x", res.Run, "tester", p); !errors.Is(e, ErrConflict) {
		t.Fatal("the id of a migrated decision", e)
	}
	for i, entries := range [][2]string{{"adoption", "decision"}, {"decision", "adoption"}} {
		first, other := entries[0], entries[1]
		request := "through-" + first
		index := func(entry string) string { return f.work + "/" + decisions.IndexFile(entry, request) }
		f.interrupt = stopAt("http-indexed")
		if e := f.enter(first, request, res.Run, "tester", p); !errors.Is(e, errStopped) {
			t.Fatal(first, e)
		}
		f.interrupt = nil
		mine := read(t, index(first))
		refused := func(when string, count int) {
			t.Helper()
			for _, by := range []string{"tester", "another"} {
				if e := f.enter(other, request, res.Run, by, p); !errors.Is(e, ErrConflict) {
					t.Error(first, when, by, e)
				}
			}
			if _, e := os.Stat(index(other)); !errors.Is(e, os.ErrNotExist) {
				t.Error(first, when, "the other entry has an index", e)
			}
			if log, e := decisions.All(f.Workspace()); e != nil || len(log) != count {
				t.Error(first, when, len(log), e)
			}
		}
		refused("indexed", i)
		if string(read(t, index(first))) != string(mine) {
			t.Error(first, "its index was changed")
		}
		for range 2 {
			must(t, f.enter(first, request, res.Run, "tester", p))
		}
		refused("decided", i+1)
		// The decision keeps its request, whatever became of the index.
		mine = read(t, index(first))
		must(t, os.Remove(index(first)))
		for _, by := range []string{"tester", "another"} {
			if e := f.enter(other, request, res.Run, by, p); !errors.Is(e, ErrConflict) {
				t.Error(first, "without its index", by, e)
			}
		}
		if log, e := decisions.All(f.Workspace()); !errors.Is(e, decisions.ErrDamaged) {
			t.Error(first, "without its index", len(log), e)
		}
		must(t, os.WriteFile(index(first), mine, 0600))
		refused("with its index again", i+1)
		log, e := decisions.All(f.Workspace())
		must(t, e)
		x := log.Find(decisions.ID(request))
		if x == nil || x.DecidedBy != "tester" || (x.Entry == decisions.EntryLegacy) != (first == "adoption") {
			t.Fatalf("%s %+v", first, x)
		}
		// An index that came from elsewhere is not completed with this decision.
		stray := httpIndex{RequestID: request, Digest: canonical([]string{p.ID, res.Run, "another"}), ID: x.ID, At: now(), Planned: []string{}}
		if other == "adoption" {
			stray.ID = x.Output("adoption").ID
		}
		must(t, os.MkdirAll(filepath.Dir(index(other)), 0700))
		must(t, os.WriteFile(index(other), encode(stray), 0600))
		if e := f.enter(other, request, res.Run, "another", p); e == nil {
			t.Error(first, "one decision for two requests")
		}
		if string(read(t, index(other))) != string(encode(stray)) {
			t.Error(first, "the stray index was completed")
		}
		must(t, os.Remove(index(other)))
		must(t, f.enter(first, request, res.Run, "tester", p))
		// Neither is one whose content was changed.
		changed := x.Reason + "。"
		y := *x
		y.Reason = changed
		must(t, os.WriteFile(f.work+"/"+decisions.Path(x.ID), encode(y), 0600))
		if e := f.enter(first, request, res.Run, "tester", p); e == nil {
			t.Error(first, "a decision that is not the promised one")
		}
		must(t, os.WriteFile(f.work+"/"+decisions.Path(x.ID), encode(*x), 0600))
	}
}

// An adoption from before decisions existed can have got no further than its
// index, which does not name a decision. Only the same request goes on from it.
func TestEarlierIndex(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	p := f.propose(t, input(f.base, "group", f.selection(t, "c00650"), Change{Lever: "restore", Add: []string{focus}}))
	res, e := f.Run(f.authorize(t, p))
	must(t, e)
	f.interrupt = stopAt("http-indexed")
	if _, e = f.AdoptRequest("earlier", p.ID, res.Run, "tester"); !errors.Is(e, errStopped) {
		t.Fatal(e)
	}
	f.interrupt = nil
	file := decisions.IndexFile("adoption", "earlier")
	first, e := readJSON[httpIndex](f.Workspace(), file)
	must(t, e)
	first.Planned = nil
	must(t, f.Workspace().WriteFile(file, encode(first), 0600))
	untouched := func(when string) {
		t.Helper()
		if got := read(t, f.work+"/"+file); string(got) != string(encode(first)) {
			t.Fatal(when, string(got))
		}
		if all, e := f.AdoptionHistory(); e != nil || len(all) != 0 {
			t.Fatal(when, all, e)
		}
	}
	for range 2 {
		must(t, f.Transact(func(*Dispatcher) error { return nil }))
	}
	untouched("by others")
	if e = f.enter("adoption", "earlier", res.Run, "another", p); !errors.Is(e, ErrConflict) {
		t.Fatal("another content", e)
	}
	if e = f.enter("decision", "earlier", res.Run, "tester", p); !errors.Is(e, ErrConflict) {
		t.Fatal("another entry", e)
	}
	untouched("by other requests")
	var got *Adoption
	for range 2 {
		a, e := f.AdoptRequest("earlier", p.ID, res.Run, "tester")
		must(t, e)
		if got != nil && string(encode(a)) != string(encode(got)) {
			t.Fatal(a, got)
		}
		got = a
	}
	done, e := readJSON[httpIndex](f.Workspace(), file)
	must(t, e)
	if got.ID != first.ID || done.ID != first.ID || done.At != first.At || done.Digest != first.Digest || !done.Complete {
		t.Fatal(got, done)
	}
	log, e := decisions.All(f.Workspace())
	if e != nil || len(log) != 1 || log[0].Entry != decisions.EntryLegacy || log[0].Output("adoption").ID != first.ID {
		t.Fatal(log, e)
	}
}

// Who carried a run out is only known here if this workspace has the record of
// it.
func TestExecutor(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	req := f.independent(t, "ours")
	v := f.execute(t, req, 0)
	by := func(d *Dispatcher, run, want, why string) {
		t.Helper()
		if got, e := d.Executor(run); e != nil || got != want {
			t.Error(why, got, e)
		}
	}
	by(f.Dispatcher, v.Run, policy.Local(), "our own run")
	by(f.Dispatcher, f.base, "", "nobody derived it")
	// The same archive with another workspace.
	other, e := Open(f.runs, t.TempDir())
	must(t, e)
	defer other.Close()
	by(other, v.Run, decisions.Unknown, "a run from elsewhere")
	s := other.Jobs()
	must(t, s.Locked(func() error { return s.Task(jobs.Task{ID: "task", Study: "v86", Synthetic: jobs.Synthetic}) }))
	raw := &jobs.Store{Root: s.Root}
	_, e = raw.ExecuteExternal(jobs.Binding{TaskID: "task", Kind: "model_turn", RequestID: req.RequestID, StepKey: "p", OriginStep: "p", Executor: "somebody", ContextID: "ctx", ContextSHA256: hash(nil)}, func(j *jobs.Job) error {
		return errors.Join(raw.Accept(j.ID, "p"), raw.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"}), raw.Settle(j.ID, "p", 0))
	})
	must(t, e)
	by(other, v.Run, decisions.Unknown, "other work with the same request id")
	// The job of that id has another result.
	file := f.work + "/jobs/" + jobs.ID(req.RequestID) + "/job.json"
	whole := read(t, file)
	for _, part := range []string{v.Run, v.RunSHA256} {
		must(t, os.WriteFile(file, bytes.ReplaceAll(whole, []byte(`"`+part+`"`), []byte(`"`+strings.Repeat("0", len(part))+`"`)), 0600))
		by(f.Dispatcher, v.Run, decisions.Unknown, "another result")
	}
	must(t, os.WriteFile(file, whole, 0600))
	by(f.Dispatcher, v.Run, policy.Local(), "our own run again")
	// Without its job nobody can tell, unless it is from before there were jobs.
	for _, p := range []string{"jobs", "events.jsonl", "tasks"} {
		must(t, os.RemoveAll(filepath.Join(f.work, p)))
	}
	by(f.Dispatcher, v.Run, decisions.Unknown, "a lost job")
	reg := filepath.Join(f.work, "requests", req.RequestID+".json")
	var b Binding
	must(t, json.Unmarshal(read(t, reg), &b))
	save(t, reg, b)
	by(f.Dispatcher, v.Run, policy.Local(), "a run from before the job log")
	use := f.work + "/" + b.use()
	whole = read(t, use)
	must(t, os.WriteFile(use, bytes.ReplaceAll(whole, []byte(v.Run), []byte(strings.Repeat("0", len(v.Run)))), 0600))
	by(f.Dispatcher, v.Run, decisions.Unknown, "its authorization was used for another run")
	must(t, os.Remove(use))
	by(f.Dispatcher, v.Run, decisions.Unknown, "its authorization was not used")
}

// What a change reaches is told by the declared flow alone. A flow that does not
// lead to an estimate tells nothing.
func TestReaches(t *testing.T) {
	t.Parallel()
	facts := func(file string) *Facts {
		var d lineage.Declaration
		must(t, json.Unmarshal(read(t, "../../examples/"+file), &d))
		return &Facts{data: &baseData{decl: d}}
	}
	f := facts("p02-three-maps/t01/base.lineage.json")
	if got, _ := f.Reaches(&Proposal{}, nil); !slices.Equal(got, []Reached{{"aggregate", "f-agg"}, {"sample", "f-sample"}, {"estimate", "f-est"}, {"coefficient", "x"}}) {
		t.Fatal(got)
	}
	f.data.decl.Flow.Edges = f.data.decl.Flow.Edges[:1]
	if got, _ := f.Reaches(&Proposal{}, nil); got != nil {
		t.Fatal("the flow is cut", got)
	}
	if got, _ := facts("p10-literature/t05.lineage.json").Reaches(&Proposal{}, nil); got != nil {
		t.Fatal("no change acts on this flow", got)
	}
}

// An adoption that does not say whether its study is a synthetic one is damaged. It
// gets no decision, so none is made up for the real study of that name.
func TestUnsaidStudyIsNotMigrated(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	p := f.propose(t, input(f.base, "group", f.selection(t, "c00650"), Change{Lever: "restore", Add: []string{focus}}))
	res, e := f.Run(f.authorize(t, p))
	must(t, e)
	a, e := f.Adopt(p.ID, res.Run, "earlier")
	must(t, e)
	a.DecisionRequestID = ""
	for _, dir := range []string{"decisions", "http-requests/adoption"} {
		must(t, os.RemoveAll(filepath.Join(f.work, dir)))
	}
	name, whole := filepath.Join(f.work, "adoptions", a.ID+".json"), string(encode(a))
	nothing := func(*Dispatcher) error { return nil }
	for what, instead := range map[string]string{"nothing": "", "null": `"synthetic":null,`} {
		text := strings.Replace(whole, `"synthetic":true,`, instead, 1)
		if text == whole {
			t.Fatal(whole)
		}
		must(t, os.WriteFile(name, []byte(text), 0600))
		for range 2 {
			must(t, f.Transact(nothing))
		}
		if log, e := decisions.All(f.Workspace()); e != nil || len(log) != 0 {
			t.Errorf("it says %s: %+v %v", what, log, e)
		}
		if list, e := f.Adoptions(); len(list) != 0 || !errors.Is(e, ErrStale) || !errors.Is(e, decisions.ErrDamaged) || !strings.Contains(e.Error(), a.ID) {
			t.Errorf("it says %s: %+v %v", what, list, e)
		}
		if string(read(t, name)) != text {
			t.Errorf("it says %s: the file was changed", what)
		}
	}
	must(t, os.WriteFile(name, []byte(whole), 0600))
	must(t, f.Transact(nothing))
	if log, e := decisions.All(f.Workspace()); e != nil || len(log) != 1 || !log[0].Study.Synthetic {
		t.Errorf("a whole one: %+v %v", log, e)
	}
}
