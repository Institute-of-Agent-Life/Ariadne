package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

// desk decides about one study as the researcher does.
type desk struct {
	*branch.Dispatcher
	study decisions.Study
	n     int
}

func openDesk(t *testing.T, runs, work string, s Study) *desk {
	t.Helper()
	d, e := branch.Open(runs, work)
	t04.Must(t, e)
	t.Cleanup(func() { d.Close() })
	return &desk{Dispatcher: d, study: decisions.Study(s)}
}

// ask previews a decision and returns the request that confirms it.
func (d *desk) ask(t *testing.T, kind string, edit func(*decision.Request)) decision.Request {
	t.Helper()
	d.n++
	r := decision.Request{RequestID: fmt.Sprintf("decide-%s-%d", Study(d.study).Key(), d.n), Study: d.study, Kind: kind, By: "tester", Reason: "合成理由"}
	edit(&r)
	p, e := decision.Examine(d.Dispatcher, r)
	t04.Must(t, e)
	r.PreviewSHA256 = p.SHA256
	return r
}

func (d *desk) decide(t *testing.T, kind string, edit func(*decision.Request)) *decisions.Decision {
	t.Helper()
	x, e := decision.Decide(d.Dispatcher, d.ask(t, kind, edit))
	t04.Must(t, e)
	return x
}

func choice(run string, base int, evidence ...decisions.Ref) func(*decision.Request) {
	return func(r *decision.Request) {
		r.Mainline, r.Evidence = &decisions.Choice{Run: run, Scope: "all", BaseVersion: base}, evidence
	}
}

func deferral(proposal string, evidence ...decisions.Ref) func(*decision.Request) {
	return func(r *decision.Request) {
		r.Hold, r.Evidence = &decision.Hold{Proposal: proposal, ReopenCondition: "有新的合成證據", Impact: decisions.Impact{Scope: "proposal", ID: proposal}}, evidence
	}
}

func withdrawal(x *decisions.Decision, point ...int) func(*decision.Request) {
	return func(r *decision.Request) {
		r.Withdraw = &decision.Withdraw{TargetDecision: x.ID}
		if point != nil {
			r.Withdraw.FromPoint = &point[0]
		}
	}
}

// log reads the decisions of a workspace.
func log(t *testing.T, work string) (decisions.Log, error) {
	t.Helper()
	r, e := os.OpenRoot(work)
	t04.Must(t, e)
	defer r.Close()
	return decisions.All(r)
}

// decided opens a handoff and returns the decisions in it. They and the mainline
// that they made must be whole.
func decided(t *testing.T, file string) (out []string) {
	t.Helper()
	target := t.TempDir() + "/received"
	_, e := Open(file, target)
	t04.Must(t, e)
	all, e := log(t, target+"/workspace")
	t04.Must(t, e)
	lines := map[decisions.Study]int{}
	for _, x := range all {
		out = append(out, x.ID)
		for _, r := range x.Outputs {
			if r.Kind == "mainline" {
				lines[x.Study]++
			}
		}
	}
	for s, n := range lines {
		now, line, e := decision.Mainlines(openDesk(t, target+"/runs", target+"/workspace", Study(s)).Dispatcher, s)
		if e != nil || len(line) != n || now.Version != n {
			t.Fatal(s, "mainline", now.Version, len(line), n, e)
		}
	}
	return out
}

// visit leaves the records of one session: what was opened, a draft that was not
// finished, and how far the log of the workspace had come.
func (d *desk) visit(t *testing.T, work, run string, seq int64) {
	t.Helper()
	x, e := d.Facts(run)
	t04.Must(t, e)
	at := session.Place{Branch: x.Branch, Run: run, RunSHA256: x.RunSHA256, Map: "tree", Object: session.Object{Kind: "run", ID: run, Version: x.RunSHA256}}
	at.Context = lineage.Context{Study: d.study.ID, Branch: x.Branch, Run: run, Map: "tree", Object: lineage.Object{Kind: "run", ID: run}, Sample: []string{}}
	view := session.Viewport{Map: "tree", Zoom: 1}
	s := session.Store{Workspace: work, Study: refs.Study(d.study)}
	_, e = s.Append(session.Event{Actor: "researcher", Type: "view", RequestID: "view", Pos: &session.Position{Place: at, Viewport: view, Filters: map[string]json.RawMessage{}}})
	t04.Must(t, e)
	draft := session.Editor{Surface: "note", Target: json.RawMessage("{}"), Fields: map[string]json.RawMessage{"text": json.RawMessage(`"草稿"`)}, Focus: session.Focus{Field: "text", Direction: "none"}}
	_, _, e = s.WriteBreakpoint(session.Write{BPID: "draft", RequestID: "draft", Breakpoint: session.Breakpoint{Kind: "edit", Place: at, Viewport: view, Editor: draft, Anchors: []session.Anchor{}, EventsSeq: seq}})
	t04.Must(t, e)
	_, e = s.Append(session.Event{Actor: "researcher", Type: "leave", RequestID: "leave", EventsSeq: &seq})
	t04.Must(t, e)
}

// interruptedTest exports after a decision was cut off, once for every point at
// which it can be.
func interruptedTest(t *testing.T, f *study.Fixture, q Request) {
	stop := errors.New("cut")
	kinds := map[string]func(*decision.Request){
		decisions.Mainline:       choice(f.Derived, 0),
		decisions.Defer:          deferral(f.Proposal),
		decisions.AdoptException: func(r *decision.Request) { r.Exception = &decisions.Exception{Proposal: f.Proposal, Run: f.Derived} },
	}
	// cut decides up to one stage, counted from one, and returns those passed.
	cut := func(t *testing.T, w, kind string, at int) (request string, stages []string) {
		t.Helper()
		d := openDesk(t, f.Runs, w, q.Study)
		r := d.ask(t, kind, kinds[kind])
		d.Configure = func(s *jobs.Store) {
			s.Fault = func(stage string) error {
				if !strings.HasPrefix(stage, "decision-") {
					return nil
				}
				if stages = append(stages, stage); len(stages) == at {
					return stop
				}
				return nil
			}
		}
		if _, e := decision.Decide(d.Dispatcher, r); errors.Is(e, stop) != (at > 0) || at == 0 && e != nil {
			t.Fatal(at, stages, e)
		}
		return r.RequestID, stages
	}
	open := func(t *testing.T, w string) string {
		t.Helper()
		r, e := os.OpenRoot(w)
		t04.Must(t, e)
		defer r.Close()
		request, e := decisions.Unfinished(r)
		t04.Must(t, e)
		return request
	}
	intent := func(request string) string { return "/decisions/intents/" + request + ".json" }
	const marker = "/decisions/.tmp-open"
	for kind, outputs := range map[string]int{decisions.Mainline: 2, decisions.Defer: 0, decisions.AdoptException: 1} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			_, stages := cut(t, copyWork(t, f), kind, 0)
			if want := slices.Concat([]string{"decision-intent"}, slices.Repeat([]string{"decision-output"}, outputs), []string{"decision-recorded", "decision-indexed"}); !slices.Equal(stages, want) {
				t.Fatal(stages)
			}
			for i := range stages {
				w := copyWork(t, f)
				request, _ := cut(t, w, kind, i+1)
				if open(t, w) != request {
					t.Fatal("not cut off")
				}
				file, _ := emit(t, f.Runs, w, q, "whole")
				if got := decided(t, file); !slices.Equal(got, []string{decisions.ID(request)}) {
					t.Fatal(stages[:i+1], got)
				}
				// Only the job store can ask work to stop, so that is left to it.
				if left := open(t, w); (left == request) != (kind == decisions.Defer) {
					t.Fatal("left open", left)
				}
				d := openDesk(t, f.Runs, w, q.Study)
				t04.Must(t, d.Transact(func(*branch.Dispatcher) error { return nil }))
				if open(t, w) != "" {
					t.Fatal("still open")
				}
			}
		})
	}
	t.Run("before", func(t *testing.T) {
		t.Parallel()
		// The request has its identity, but the decision was not promised yet.
		for _, marked := range []bool{true, false} {
			w := copyWork(t, f)
			request, _ := cut(t, w, decisions.Mainline, 1)
			t04.Must(t, os.Remove(w+intent(request)))
			if !marked {
				t04.Must(t, os.Remove(w+marker))
			}
			_, e := Preview(f.Runs, w, q)
			refused(t, e, Unclassified, "workspace/http-requests/decision/"+request+".json")
		}
	})
	t.Run("damaged", func(t *testing.T) {
		t.Parallel()
		// Nobody can complete what is no longer what was promised.
		w := copyWork(t, f)
		request, _ := cut(t, w, decisions.Mainline, 4)
		edit(t, w+intent(request), func(v object) { v["study"].(object)["id"] = "t05" })
		_, e := Preview(f.Runs, w, q)
		refused(t, e, Unclassified, "workspace/decisions")
		_, e = Export(f.Runs, w, ExportRequest{q, "damaged", strings.Repeat("0", 64)})
		refused(t, e, Unclassified, "workspace/decisions")
	})
	t.Run("alone", func(t *testing.T) {
		t.Parallel()
		// Whoever completes a decision is the only holder of the lock.
		w := copyWork(t, f)
		cut(t, w, decisions.Mainline, 4)
		r, e := os.OpenRoot(w)
		t04.Must(t, e)
		defer r.Close()
		reader, e := storage.Lock(r, "dispatch.lock", syscall.LOCK_SH)
		t04.Must(t, e)
		done := make(chan error)
		go func() { _, e := Preview(f.Runs, w, q); done <- e }()
		select {
		case <-done:
			t.Error("completed beside a reader")
			reader.Close()
		case <-time.After(3 * time.Second):
			reader.Close()
			t04.Must(t, <-done)
		}
	})
}

// gapsTest refuses a log of decisions that nobody could read afterwards.
func gapsTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	x := openDesk(t, f.Runs, w, q.Study).decide(t, decisions.Mainline, choice(f.Derived, 0))
	other := openDesk(t, f.Runs, w, Study{"t01", true}).decide(t, decisions.Reject, deferral(f.Other))
	files := func(x *decisions.Decision) []string {
		out := []string{decisions.Path(x.ID), "decisions/intents/" + x.RequestID + ".json", decisions.IndexFile("decision", x.RequestID)}
		for _, ref := range x.Outputs {
			out = append(out, ref.File)
		}
		return out
	}
	for _, name := range files(x) {
		name = w + "/" + name
		whole := t04.Read(t, name)
		changed := append(slices.Clone(whole), ' ')
		if strings.Contains(name, "/intents/") { // it is not compared byte by byte
			changed = bytes.ReplaceAll(whole, []byte(`"all"`), []byte(`"one"`))
		}
		for _, broken := range [][]byte{nil, changed} {
			if broken == nil {
				t04.Must(t, os.Remove(name))
			} else {
				t04.Write(t, name, broken)
			}
			why, at := Unclassified, "workspace/decisions"
			if broken == nil {
				why, at = Interrupted, "workspace"+strings.TrimPrefix(name, w)
			}
			_, e := Preview(f.Runs, w, q)
			refused(t, e, why, at)
			_, e = Export(f.Runs, w, ExportRequest{q, "gap", strings.Repeat("0", 64)})
			refused(t, e, why, at)
		}
		t04.Write(t, name, whole)
	}
	// The other study is damaged, and this one is not.
	t04.Must(t, os.Remove(w+"/"+files(other)[2]))
	if _, e := log(t, w); !errors.Is(e, decisions.ErrDamaged) {
		t.Fatal(e)
	}
	file, _ := emit(t, f.Runs, w, q, "whole")
	if got := decided(t, file); !slices.Equal(got, []string{x.ID}) {
		t.Fatal(got)
	}
	// While that one waits to be completed, nobody can say what it still writes.
	t04.Write(t, w+"/decisions/.tmp-open", t04.JSON(t, object{"request_id": other.RequestID, "intent_sha256": strings.Repeat("0", 64)}))
	_, e := Preview(f.Runs, w, q)
	refused(t, e, Unclassified, "workspace/decisions")
}

// partsTest keeps the shared decisions of a study back with all that they wrote.
func partsTest(t *testing.T, f *study.Fixture, q Request) {
	cited := decisions.Ref{Kind: "run", ID: f.IDs["t01"]}
	w := copyWork(t, f)
	d := openDesk(t, f.Runs, w, q.Study)
	kept := d.decide(t, decisions.Mainline, choice(f.Derived, 0))
	shared := d.decide(t, decisions.Reject, deferral(f.Proposal, cited))
	_, e := Preview(f.Runs, w, q)
	refused(t, e, Shared, "workspace/decisions/intents/"+shared.RequestID+".json")
	q.Settings.ExcludeShared = true
	file, a := emit(t, f.Runs, w, q, "parts")
	if got := decided(t, file); !slices.Equal(got, []string{kept.ID}) {
		t.Fatal(got)
	}
	for p, data := range a.members {
		if strings.Contains(string(data), cited.ID) {
			t.Fatal("foreign run in", p)
		}
	}
	// Damage to what stays behind does not matter to the recipient.
	index := w + "/" + decisions.IndexFile("decision", shared.RequestID)
	t04.Write(t, index, append(t04.Read(t, index), ' '))
	if _, e = log(t, w); !errors.Is(e, decisions.ErrDamaged) {
		t.Fatal(e)
	}
	file, _ = emit(t, f.Runs, w, q, "left")
	if got := decided(t, file); !slices.Equal(got, []string{kept.ID}) {
		t.Fatal(got)
	}

	// The mainline is handed over whole or not at all.
	line := func(n int) string { return "workspace/" + decisions.MainlineFile(decisions.Study(q.Study), n) }
	for name, decide := range map[string]func(*desk) []string{
		"only": func(d *desk) []string {
			x := d.decide(t, decisions.Mainline, choice(f.Derived, 0, cited))
			return []string{line(2), "workspace/" + decisions.Path(x.ID)}
		},
		"first": func(d *desk) []string {
			x := d.decide(t, decisions.Mainline, choice(f.Derived, 0, cited))
			d.decide(t, decisions.Mainline, choice(f.IDs["A"], 2))
			return []string{line(2), "workspace/" + decisions.Path(x.ID)}
		},
		"last": func(d *desk) []string {
			d.decide(t, decisions.Mainline, choice(f.Derived, 0))
			x := d.decide(t, decisions.Mainline, choice(f.IDs["A"], 2, cited))
			return []string{line(3), "workspace/" + decisions.Path(x.ID)}
		},
		// The version that applies again names no other study, but its decision does.
		"withdrawn": func(d *desk) []string {
			d.decide(t, decisions.Mainline, choice(f.Derived, 0))
			x := d.decide(t, decisions.Mainline, choice(f.IDs["A"], 2, cited))
			back := d.decide(t, decisions.Withdraw, withdrawal(x, 2))
			return []string{line(3), "workspace/" + decisions.Path(x.ID), "workspace/" + decisions.Path(back.ID)}
		},
	} {
		w := copyWork(t, f)
		want := decide(openDesk(t, f.Runs, w, q.Study))
		slices.Sort(want)
		_, e := Preview(f.Runs, w, q)
		var why *Error
		if !errors.As(e, &why) || why.Code != Interrupted || !slices.Equal(why.Paths, want) {
			t.Errorf("%s: %+v, not %v", name, e, want)
		}
		// A share does not tell what the mainline is.
		share := sharing(0)
		share.Study, share.Settings.ExcludeShared = q.Study, true
		if _, e := Preview(f.Runs, w, share); e != nil {
			t.Errorf("%s: %+v", name, e)
		}
	}
	// A version that nobody decided is damage.
	w = copyWork(t, f)
	openDesk(t, f.Runs, w, q.Study).decide(t, decisions.Mainline, choice(f.Derived, 0))
	t04.Write(t, w+strings.TrimPrefix(line(3), "workspace"), []byte("{}"))
	_, e = Preview(f.Runs, w, q)
	refused(t, e, Unclassified, "workspace/mainline/"+refs.Study(q.Study).Dir())
}

// Every kind of record that a decision can name has a study that can be found. A
// kind that nothing here knows counts as unresolved, wherever the decision names
// it, and is not passed over.
func TestCitedKinds(t *testing.T) {
	own := Study{"t04", true}
	c := newCatalog(own)
	where := []string{`{"schema":"ariadne.decision/v1","kind":"defer","inputs":[%s]}`, `{"evidence":[%s]}`, `{"outputs":[%s]}`, `{"hold":{"target":%s}}`,
		`{"withdraw":{"from_point":%s}}`, `{"withdraw":{"carried":[%s]}}`, `{"withdraw":{"not_carried":[%s]}}`, `{"schema":"ariadne.decision-intent/v1","decision":{"schema":"ariadne.decision/v1","kind":"defer","inputs":[%s]}}`}
	cite := func(form string, class Class, r decisions.Ref) node {
		t.Helper()
		n, ok := c.references(class, fmt.Appendf(nil, form, t04.JSON(t, r)))
		if !ok {
			t.Fatal(form)
		}
		return n
	}
	for _, kind := range decisions.Kinds() {
		var ref decisions.Ref
		for _, r := range []decisions.Ref{{ID: "x"}, {ID: "x", Version: 1}, {Version: 1, File: decisions.NoteFile(decisions.Study(own), "base", "node", 1)}, {Version: 1, File: decisions.MainlineFile(decisions.Study(own), 1)}, decisions.Thought(decisions.Study(own), kind, "x", 1, "")} {
			r.Kind = kind
			if _, e := r.Path(); e == nil {
				ref = r
			}
		}
		if ref.Kind == "" {
			t.Fatal("no reference to try for", kind)
		}
		for _, form := range where {
			if n := cite(form, DecisionFile, ref); n.owner&unknown != 0 || n.owner != local && len(n.refs) == 0 {
				t.Errorf("%s in %s: %+v", kind, form, n)
			}
		}
	}
	// Its directory tells whose a hypothesis is. One without a study belongs to nobody known.
	theirs := decisions.Thought(decisions.Study{ID: "t01", Synthetic: true}, "hypothesis", "x", 1, "")
	if n := cite(where[0], DecisionFile, theirs); n.owner != foreign {
		t.Errorf("of another study: %+v", n)
	}
	theirs.File = "reasoning/v1.json"
	if n := cite(where[0], DecisionFile, theirs); n.owner&unknown == 0 {
		t.Errorf("of no study: %+v", n)
	}
	strange := decisions.Ref{Kind: "rumor", ID: "x"}
	for _, form := range where {
		if n := cite(form, DecisionFile, strange); n.owner&unknown == 0 {
			t.Errorf("passed over in %s", form)
		}
	}
	// What the researcher had opened is part of a run and has kinds of its own.
	for _, form := range []string{`{"seen":{"objects":[{"run":"r","object":%s}]}}`, `{"decision":{"seen":{"objects":[{"run":"r","object":%s}]}}}`, `{"files":[{"path":"adoptions/a.json","data":%s}]}`} {
		if n := cite(form, DecisionFile, strange); n.owner&unknown != 0 {
			t.Errorf("not a reference: %s", form)
		}
	}
	if n := cite(`{"inputs":[%s]}`, Session, strange); n.owner != 0 {
		t.Errorf("no decision: %+v", n)
	}
}

// evidenceTest follows every record that a decision names, and every decision
// that another one names.
func evidenceTest(t *testing.T, f *study.Fixture, q Request) {
	start := copyWork(t, f)
	other := openDesk(t, f.Runs, start, Study{"t01", true}).decide(t, decisions.Reject, deferral(f.Other))
	own := openDesk(t, f.Runs, start, q.Study).decide(t, decisions.Reject, deferral(f.Proposal, decisions.Ref{Kind: "run", ID: f.Derived}))
	_, e := Preview(f.Runs, start, q)
	t04.Must(t, e)
	paths := func(list ...*decisions.Decision) (out []string) {
		for _, x := range list {
			out = append(out, "workspace/"+decisions.Path(x.ID), "workspace/decisions/intents/"+x.RequestID+".json", "workspace/"+decisions.IndexFile("decision", x.RequestID))
		}
		return out
	}
	for name, ref := range map[string]decisions.Ref{
		"run": {Kind: "run", ID: f.IDs["t01"]}, "twin": {Kind: "run", ID: f.IDs["twin"]}, "proposal": {Kind: "proposal", ID: f.Other}, "preview": {Kind: "preview", ID: f.Twin, Version: 1},
		"selection": {Kind: "selection", ID: selectionOf(t, start, f.Other)}, "job": {Kind: "job", ID: jobs.ID("exec-" + f.Other)}, "decision": {Kind: "decision", ID: other.ID},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := t.TempDir()
			t04.Copy(t, w, start)
			d := openDesk(t, f.Runs, w, q.Study)
			d.n = 1
			x := d.decide(t, decisions.Defer, deferral(f.Proposal, ref))
			undone := d.decide(t, decisions.Withdraw, withdrawal(x))
			_, e := Preview(f.Runs, w, q)
			for _, p := range paths(x, undone) {
				refused(t, e, Shared, p)
			}
			q := q
			q.Settings.ExcludeShared = true
			file, a := emit(t, f.Runs, w, q, "own")
			for p, data := range a.members {
				for _, mark := range []string{ref.ID, x.ID, undone.ID} {
					if strings.Contains(p, mark) || bytes.Contains(data, []byte(mark)) {
						t.Fatal(mark, "in", p)
					}
				}
			}
			if got := decided(t, file); !slices.Equal(got, []string{own.ID}) {
				t.Fatal(got)
			}
		})
	}
	t.Run("lost", func(t *testing.T) {
		t.Parallel()
		w := t.TempDir()
		t04.Copy(t, w, start)
		t04.Write(t, w+"/comparisons/draft.json", f.Sequence)
		d := openDesk(t, f.Runs, w, q.Study)
		d.n = 1
		x := d.decide(t, decisions.Defer, deferral(f.Proposal, decisions.Ref{Kind: "comparison", ID: "draft"}))
		_, e := Preview(f.Runs, w, q)
		t04.Must(t, e)
		t04.Must(t, os.Remove(w+"/comparisons/draft.json"))
		_, e = Preview(f.Runs, w, q)
		for _, p := range paths(x) {
			refused(t, e, Unclassified, p)
		}
	})
}

// sessionsTest takes the records of a session along as they are.
func sessionsTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	seq := int64(bytes.Count(t04.Read(t, w+"/events.jsonl"), []byte("\n")))
	openDesk(t, f.Runs, w, q.Study).visit(t, w, f.Derived, seq)
	dir := "sessions/" + refs.Study(q.Study).Dir() + "/"
	_, a := emit(t, f.Runs, w, q, "sessions")
	for _, name := range []string{"activity.jsonl", "breakpoints/draft/v1.json"} {
		p := "workspace/" + dir + name
		if a.members[p] == nil || !bytes.Equal(a.members[p], t04.Read(t, w+"/"+dir+name)) || !slices.ContainsFunc(a.m.Items, func(it Item) bool { return it.Path == p && it.Class == Session }) {
			t.Fatal("changed", p)
		}
	}
	var idx EventIndex
	t04.Must(t, json.Unmarshal(a.members[journalIndex], &idx))
	if idx.Cursor(seq) != seq || len(idx.After(seq)) != 0 {
		t.Fatal("the session points elsewhere", seq, idx)
	}
	log := w + "/" + dir + "activity.jsonl"
	whole := t04.Read(t, log)
	view, leave, _ := bytes.Cut(whole, []byte("\n"))
	for _, tc := range []struct {
		text []byte
		ok   bool
	}{
		{whole, true}, {slices.Concat(view, []byte("\n\n"), leave), false}, {view[:len(view)-1], false},
		{bytes.Replace(whole, []byte(`,"at"`), []byte(",\n\"at\""), 1), false}, {slices.Concat(view, []byte(" "), leave), false},
	} {
		t04.Write(t, log, tc.text)
		if _, e := Preview(f.Runs, w, q); tc.ok {
			t04.Must(t, e)
		} else {
			refused(t, e, Unclassified, "workspace/"+dir+"activity.jsonl")
		}
	}
}

// twinsTest works in a real study and in a synthetic one of the same id. Each
// takes its own notes, session and mainline along, and nothing of the other.
func twinsTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	real := Study{q.Study.ID, false}
	both := []Study{q.Study, real}
	runs, desks := map[Study]string{q.Study: f.Derived, real: f.TwinDerived}, map[Study]*desk{}
	made := map[Study][]*decisions.Decision{}
	for _, s := range both {
		desks[s] = openDesk(t, f.Runs, w, s)
		desks[s].visit(t, w, runs[s], 0)
		desks[s].note(t, w, "node", "合成笔记")
	}
	for _, s := range both {
		made[s] = append(made[s], desks[s].decide(t, decisions.Mainline, choice(runs[s], 0)))
	}
	for _, s := range both {
		made[s] = append(made[s], desks[s].decide(t, decisions.Withdraw, withdrawal(made[s][0], 1)))
	}
	for i, s := range both {
		other := both[1-i]
		marks := []string{refs.Study(other).Dir(), runs[other], made[other][0].ID, made[other][1].ID, made[other][0].RequestID, made[other][1].RequestID}
		apart := func(a *archive) {
			t.Helper()
			for p, data := range a.members {
				for _, mark := range marks {
					if strings.Contains(p, mark) || bytes.Contains(data, []byte(mark)) {
						t.Fatal(s.Key(), "takes", mark, "along in", p)
					}
				}
			}
			for _, it := range a.m.Items {
				if strings.Contains(it.Path, marks[0]) {
					t.Fatal(s.Key(), "lists", it.Path)
				}
			}
		}
		q := q
		q.Study = s
		file, a := emit(t, f.Runs, w, q, "handoff-"+s.Key())
		apart(a)
		if got := decided(t, file); !slices.Equal(got, []string{made[s][0].ID, made[s][1].ID}) {
			t.Fatal(s.Key(), got)
		}
		own := []string{"sessions/" + refs.Study(s).Dir() + "/activity.jsonl", "sessions/" + refs.Study(s).Dir() + "/breakpoints/draft/v1.json", decisions.NoteFile(decisions.Study(s), "base", "node", 1)}
		for n := range 3 {
			own = append(own, decisions.MainlineFile(decisions.Study(s), n+1))
		}
		for _, p := range own {
			if a.members["workspace/"+p] == nil {
				t.Fatal("missing", p)
			}
		}
		q = sharing(0)
		q.Study = s
		_, a = emit(t, f.Runs, w, q, "share-"+s.Key())
		apart(a)
		var doc struct{ Decisions []struct{ Kind, At string } }
		t04.Must(t, json.Unmarshal(a.members["workspace/study.json"], &doc))
		var told []string
		for _, x := range doc.Decisions {
			told = append(told, x.Kind+x.At)
		}
		want := []string{decisions.Mainline + made[s][0].At, decisions.Withdraw + made[s][1].At}
		slices.Sort(want)
		if slices.Sort(told); !slices.Equal(told, want) {
			t.Fatal(s.Key(), told)
		}
	}
	// The mainline of the other study is a record like any other.
	line := decisions.Ref{Kind: "mainline", File: decisions.MainlineFile(decisions.Study(real), 1), Version: 1}
	x := desks[q.Study].decide(t, decisions.Mainline, choice(runs[q.Study], 3, line))
	_, e := Preview(f.Runs, w, q)
	refused(t, e, Shared, "workspace/"+decisions.Path(x.ID))
	// Neither is a file taken along, nor left out in silence, whose path does not
	// tell which of the two it belongs to.
	for top, file := range map[string]string{"mainline/": "/v1.json", "notes/": "/base/node/v1.json", "sessions/": "/activity.jsonl"} {
		w = copyWork(t, f)
		d := openDesk(t, f.Runs, w, q.Study)
		d.visit(t, w, f.Derived, 0)
		d.note(t, w, "node", "合成笔记")
		d.decide(t, decisions.Mainline, choice(f.Derived, 0))
		old := w + "/" + top + q.Study.ID
		t04.Copy(t, old, w+"/"+top+refs.Study(q.Study).Dir())
		if top == "notes/" { // whose text said no more than the directory
			said := []byte(`"study":{"id":"t04","synthetic":true}`)
			if raw := t04.Read(t, old+file); bytes.Count(raw, said) != 1 {
				t.Fatal(string(raw))
			} else {
				t04.Write(t, old+file, bytes.Replace(raw, said, []byte(`"study":"t04"`), 1))
			}
		}
		_, e = Preview(f.Runs, w, q)
		refused(t, e, Unclassified, "workspace/"+top+q.Study.ID+file)
	}
}

func (d *desk) note(t *testing.T, work, node, text string) {
	t.Helper()
	_, e := notes.Save(work, notes.Write{Key: notes.Key{Study: refs.Study(d.study), Branch: "base", Node: node}, Note: notes.Note{Text: text, RequestID: "note"}})
	t04.Must(t, e)
}

// passagesTest changes one of the two notes whose passages an adoption took or
// replaced. The words are then those of another text, and the share stops, even if
// the decision itself is one that stays behind.
func passagesTest(t *testing.T, f *study.Fixture, q Request) {
	const taken, old = "子丑寅卯辰巳", "乙丙丁戊己庚"
	twin := []decisions.Ref{{Kind: "run", ID: f.IDs["twin"]}}
	for name, evidence := range map[string][]decisions.Ref{"own": nil, "shared": twin, "insert-own": nil, "insert-shared": twin} {
		insert := strings.HasPrefix(name, "insert")
		start := copyWork(t, f)
		d := openDesk(t, f.Runs, start, q.Study)
		now, _, e := decision.Mainlines(d.Dispatcher, d.study)
		t04.Must(t, e)
		source, target := decisions.NoteKey{Branch: "aside", Node: "idea"}, decisions.NoteKey{Branch: now.Branch, Node: "idea"}
		for k, text := range map[decisions.NoteKey]string{source: "前" + taken + "後", target: "甲" + old + "辛"} {
			_, e := notes.Save(start, notes.Write{Key: notes.Key{Study: refs.Study(q.Study), Branch: k.Branch, Node: k.Node}, Note: notes.Note{Text: text, RequestID: "note-" + k.Branch}})
			t04.Must(t, e)
		}
		x := d.decide(t, decisions.AdoptText, func(r *decision.Request) {
			r.Evidence = evidence
			r.Text = &decisions.Text{SourceNote: source, SourceVersion: 1, SourceStart: 1, SourceEnd: 7, TargetNote: target, TargetBaseVersion: 1, TargetStart: 1, TargetEnd: 7, Op: "replace"}
			if insert { // which replaces nothing, and still rests on the text around it
				r.Text.TargetEnd, r.Text.Op = 1, "insert"
			}
		})
		share := sharing(0)
		share.Study, share.Settings.ExcludeShared = q.Study, true
		for change, at := range map[string]struct {
			note decisions.NoteKey
			text string
		}{"source": {source, taken}, "target": {target, old}, "nothing": {}} {
			t.Run(name+"-"+change, func(t *testing.T) {
				t.Parallel()
				w := t.TempDir()
				t04.Copy(t, w, start)
				if change != "nothing" {
					file := decisions.NoteFile(d.study, at.note.Branch, at.note.Node, 1)
					raw := t04.Read(t, w+"/"+file)
					if bytes.Count(raw, []byte(at.text)) != 1 {
						t.Fatal(string(raw))
					}
					t04.Write(t, w+"/"+file, bytes.Replace(raw, []byte(at.text), []byte("午未申酉戌亥"), 1))
					want := "workspace/" + file
					if evidence == nil {
						want = "workspace/" + decisions.Path(x.ID)
					}
					_, e := Preview(f.Runs, w, share)
					refused(t, e, Unclassified, want)
					_, e = Export(f.Runs, w, ExportRequest{share, "passage", strings.Repeat("0", 64)})
					refused(t, e, Unclassified, want)
					if evidence != nil { // the intent says it as well
						t04.Must(t, os.Remove(w+"/"+decisions.Path(x.ID)))
						_, e = Preview(f.Runs, w, share)
						refused(t, e, Unclassified, want)
					}
					return
				}
				emit(t, f.Runs, w, share, "passage")
				ask := func() {
					t.Helper()
					for _, words := range []string{taken, old} {
						asked := share
						asked.Question = "關於" + words
						if _, e := Preview(f.Runs, w, asked); words == old && insert {
							t04.Must(t, e)
						} else {
							refused(t, e, Restricted, "question")
						}
					}
				}
				ask()
				if evidence != nil { // the intent says it as well
					t04.Must(t, os.Remove(w+"/"+decisions.Path(x.ID)))
					ask()
				}
			})
		}
	}
	// The other study took the words from its own note, and named a run of this one.
	t.Run("other", func(t *testing.T) {
		t.Parallel()
		w := copyWork(t, f)
		d := openDesk(t, f.Runs, w, Study{q.Study.ID, !q.Study.Synthetic})
		now, _, e := decision.Mainlines(d.Dispatcher, d.study)
		t04.Must(t, e)
		_, e = notes.Save(w, notes.Write{Key: notes.Key{Study: refs.Study(d.study), Branch: "aside", Node: "idea"}, Note: notes.Note{Text: taken, RequestID: "note"}})
		t04.Must(t, e)
		d.decide(t, decisions.AdoptText, func(r *decision.Request) {
			r.Evidence = []decisions.Ref{{Kind: "run", ID: f.Derived}}
			r.Text = &decisions.Text{SourceNote: decisions.NoteKey{Branch: "aside", Node: "idea"}, SourceVersion: 1, SourceEnd: 6, TargetNote: decisions.NoteKey{Branch: now.Branch, Node: "idea"}, Op: "insert"}
		})
		share := sharing(0)
		share.Study, share.Settings.ExcludeShared = q.Study, true
		emit(t, f.Runs, w, share, "passage")
		share.Question = "關於" + taken
		_, e = Preview(f.Runs, w, share)
		refused(t, e, Restricted, "question")
	})
}

// restrictedTest looks for words that only a decision holds, or that it took from
// one note into another. However short they are, no question and no script may
// repeat them.
func restrictedTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	g := t04.Suite{Bin: f.Bin, Runs: t.TempDir(), Work: w, IDs: map[string]string{}, Oracle: f.Oracle}
	t04.Copy(t, g.Runs, f.Runs)
	g.Add(t, "marked", "A", func(t *testing.T, s t04.Source) {
		s.Script(t, "import argparse", "# 今日複查完畢\nimport argparse")
	})
	d := openDesk(t, g.Runs, w, q.Study)
	now, _, e := decision.Mainlines(d.Dispatcher, d.study)
	t04.Must(t, e)
	const mine, taken, condition = "甲乙丙丁戊己", "前子丑寅卯辰巳後", "只在重開條件裡的句子"
	source, target := decisions.NoteKey{Branch: "aside", Node: "idea"}, decisions.NoteKey{Branch: now.Branch, Node: "idea"}
	save := func(k decisions.NoteKey, base int, text string) {
		t.Helper()
		_, e := notes.Save(w, notes.Write{Key: notes.Key{Study: refs.Study(q.Study), Branch: k.Branch, Node: k.Node}, BaseVersion: base, Note: notes.Note{Text: text, RequestID: fmt.Sprint("note-", k.Branch, base)}})
		t04.Must(t, e)
	}
	ask := func(question string, ok bool) {
		t.Helper()
		q := sharing(0)
		q.Question = question
		if _, e := Preview(g.Runs, w, q); ok {
			t04.Must(t, e)
		} else {
			refused(t, e, Restricted, "question")
			_, e = Export(g.Runs, w, ExportRequest{q, "asked-" + t04.SHA([]byte(question))[:8], strings.Repeat("0", 64)})
			refused(t, e, Restricted, "question")
		}
	}
	scripts := func() error { _, e := Preview(g.Runs, w, sharing(12)); return e }
	save(target, 0, mine)
	save(source, 0, taken)
	ask("何時待複查子丑？", true)
	x := d.decide(t, decisions.AdoptText, func(r *decision.Request) {
		r.Text = &decisions.Text{SourceNote: source, SourceVersion: 1, SourceStart: 1, SourceEnd: 7, TargetNote: target, TargetBaseVersion: 1, TargetStart: 1, TargetEnd: 3, Op: "replace"}
	})
	passage := string([]rune(taken)[1:7])
	ask("關於"+passage, false)
	ask("關於乙丙的問題", false)
	ask("關於甲、丁、前、後", true)
	save(target, 2, passage) // the researcher takes the old text out
	x = d.decide(t, decisions.Withdraw, withdrawal(x, 1))
	if n := x.Withdraw.NotCarried; len(n) != 2 || n[0].Edit.Added != passage || n[0].Edit.Removed != "乙丙" {
		t.Fatalf("%+v", n)
	}
	defer1 := func(condition string) {
		t.Helper()
		x := d.decide(t, decisions.Defer, func(r *decision.Request) { deferral(f.Proposal)(r); r.Hold.ReopenCondition = condition })
		d.decide(t, decisions.Withdraw, withdrawal(x))
	}
	defer1(condition)
	for word, ok := range map[string]bool{"合法 0 1": true, passage: false, condition: false} {
		ask("關於"+word, ok)
	}
	defer1("是")
	ask("是", false)
	ask("是否合法", true)
	t04.Must(t, scripts())
	defer1("C++")
	ask("採用 C++ 嗎？", false)
	ask("採用 C 嗎？", true)
	defer1("⊕⊗")
	ask("加上⊕⊗之後", false)
	ask("加上⊕之後", true)
	defer1("待複查")
	ask("何時待複查？", false)
	ask("何時待複核？", true)
	t04.Must(t, scripts())
	defer1("複查")
	var bad *Error
	if e = scripts(); !errors.As(e, &bad) || bad.Code != Restricted || bad.Line != 2 {
		t.Fatalf("%+v", e)
	}
	defer1("A/B")
	ask("分組A/B2", false)
	defer1("#AI")
	ask("追蹤#AI2026", false)
	ask("a maid about AI2026", true)
	// Nobody can tell which words were taken from a note that is gone.
	t04.Must(t, os.Remove(w+"/"+decisions.NoteFile(d.study, source.Branch, source.Node, 1)))
	_, e = Preview(g.Runs, w, sharing(0))
	refused(t, e, Unclassified, "workspace/"+decisions.Path(x.Withdraw.TargetDecision))
}

// basisTest shares the scripts of a study after somebody has judged an event. A short
// basis is an ordinary word, which scripts hold as well.
func basisTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	d := openDesk(t, f.Runs, w, q.Study)
	version := 1
	judge := func(basis string) error {
		t.Helper()
		a := map[string]branch.Answer{}
		for _, k := range []string{"duplicate_capture", "same_account", "same_event", "same_phenomenon", "original_speaker", "text_source"} {
			a[k] = branch.Answer{Value: "undetermined", Basis: basis}
		}
		_, e := d.JudgeRequest("judge-"+t04.SHA([]byte(basis))[:8], branch.JudgmentInput{Selection: selectionOf(t, w, f.Proposal), Answers: a, Supersedes: version})
		version++
		t04.Must(t, e)
		_, e = Preview(f.Runs, w, sharing(12))
		return e
	}
	const long = "恢复合成转发" // a script has it in a sentence
	t04.Must(t, judge("合成"))
	t04.Must(t, judge(string([]rune(long)[1:])))
	e := judge(long)
	if bad := refused(t, e, Restricted, "workspace/scripts/1.json"); bad.Line < 1 || strings.Contains(string(t04.JSON(t, bad)), long) {
		t.Fatalf("%+v", bad)
	}
}

// A handoff says that the policy of its study stays behind. That there are others,
// and what the list of all of them says, it does not even hint at.
func policiesTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	put := func(name, data string) { t04.Write(t, w+"/policy/"+name, []byte(data)) }
	put("t04@synthetic/v1.json", `{"version":1}`)
	shared := q
	shared.Profile, shared.Question, shared.Settings = Share, "合成問題", Settings{SmallCellK: 5}
	look := func() (string, string) {
		t.Helper()
		p, e := Preview(f.Runs, w, q)
		t04.Must(t, e)
		s, e := Preview(f.Runs, w, shared)
		t04.Must(t, e)
		return string(t04.JSON(t, p.Index)), string(t04.JSON(t, s.Index))
	}
	handed, share := look()
	if !strings.Contains(handed, "workspace/policy/t04@synthetic/v1.json") {
		t.Fatal(handed)
	}
	put("latest.json", `{"t04@synthetic":1,"t04@real":1,"another@real":1}`)
	put("t04@real/v1.json", `{"version":1,"grants":[{"object":{"study":"t04","synthetic":false,"selection":"sel-gone","run":"gone"}}]}`)
	put("another@real/v1.json", `{"version":1,"study":"another","synthetic":false}`)
	put("earlier/v1.json", `{"version":1}`)
	if h, s := look(); h != handed || s != share {
		t.Fatal("the other studies show", h, s)
	}
	_, a := emit(t, f.Runs, w, q, "policies")
	for p := range a.members {
		if strings.Contains(p, "/policy/") {
			t.Fatal("handed over", p)
		}
	}
	for _, it := range a.m.Items {
		if strings.Contains(it.Path, "/policy/") && it.Path != "workspace/policy/volumes.json" && (it.Path != "workspace/policy/t04@synthetic/v1.json" || it.Decision != Withhold || it.Reason != NotTransferable) {
			t.Fatal(it)
		}
	}
}
