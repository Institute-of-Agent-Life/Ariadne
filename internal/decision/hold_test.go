package decision

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// within fails if a decision waits for the work that it stops.
func within(t *testing.T, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("the decision waits for the work")
	}
}

func (f *fixture) job(t *testing.T, request string) *jobs.Job {
	t.Helper()
	j, e := f.Jobs().Get(jobs.ID(request))
	must(t, e)
	return j
}

func (f *fixture) stops(t *testing.T, id string) (n int) {
	t.Helper()
	es, e := f.Jobs().Read(&jobs.Cursor{})
	must(t, e)
	for _, x := range es {
		if x.JobID == id && x.Type == "stop_requested" {
			n++
		}
	}
	return n
}

// Work of another process is in its queue, runs, or is about to report its
// result when the researcher defers its proposal.
func TestHoldWork(t *testing.T) {
	t.Parallel()
	f := setup(t)
	gate := t.TempDir()
	base, e := archive(f.runs, "base", gate)
	must(t, e)
	for _, c := range []struct {
		name, stage, exec, outcome string
	}{
		{"queued", "before-lock", "abandoned", "abandoned"},
		{"running", "", "exited", "stopped"},
		{"reporting", "receipt", "exited", "succeeded"},
	} {
		if c.name == "reporting" {
			must(t, os.WriteFile(gate+"/go", nil, 0600))
		}
		p := f.propose(t, base, "group", branch.Change{Lever: "restore", Add: []string{unit}})
		request := f.id(c.name)
		child := f.start(t, order{Op: "preview", Stage: c.stage, Run: branch.Request{RequestID: request, Proposal: p.ID}})
		if c.stage != "" {
			child.ready(t)
		} else {
			for end := time.Now().Add(60 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if _, e := os.Stat(gate + "/ready"); e == nil {
					break
				} else if time.Now().After(end) {
					t.Fatal("the preview did not start")
				}
			}
		}
		var x *record.Decision
		within(t, func() {
			r := f.deferral(p)
			v := f.examine(t, r)
			if len(v.Work) != 1 || v.Work[0].Job != jobs.ID(request) || v.Work[0].Effect != "stop" {
				t.Errorf("%s: %+v", c.name, v.Work)
			}
			x = f.decide(t, r)
		})
		if t.Failed() {
			return
		}
		at := x.Output("job")
		if at == nil || at.ID != jobs.ID(request) || at.State == "" || f.stops(t, at.ID) != 1 {
			t.Fatal(c.name, at, f.stops(t, jobs.ID(request)))
		}
		if c.stage != "" {
			child.proceed(t)
		}
		child.says(t)
		must(t, f.Transact(func(*branch.Dispatcher) error { return nil }))
		if j := f.job(t, request); j.Exec != c.exec || j.Outcome != c.outcome || j.CostState != "settled" || j.Cost != 0 {
			t.Fatalf("%s: %+v", c.name, j)
		}
		if got, e := record.Load(f.Workspace(), x.ID); e != nil || versionOf(got) != versionOf(x) {
			t.Fatal("late work changed the decision", got, e)
		}
		if _, e = f.Preview(p.ID); !errors.Is(e, jobs.ErrHeld) || !strings.Contains(e.Error(), x.ID) {
			t.Fatal(c.name, e)
		}
		// Opening the direction again starts nothing.
		list, e := f.Jobs().Jobs("")
		must(t, e)
		r := f.withdrawal(x.ID)
		if v := f.examine(t, r); len(v.Work) != 1 || v.Work[0].Job != at.ID || v.Work[0].Effect != "resume" || v.Work[0].Before != at.State {
			t.Fatalf("%s: %+v", c.name, v.Work)
		}
		f.decide(t, r)
		if after, e := f.Jobs().Jobs(""); e != nil || len(after) != len(list) {
			t.Fatal("went on by itself", len(list), len(after), e)
		}
	}
	// The other branches and proposals were never in the way.
	if v, e := f.Preview(f.propose(t, f.user, "batch", elsewhere).ID); e != nil || v.Status != "ok" && v.ExitCode != 0 {
		t.Fatal(v, e)
	}
}

func versionOf(d *record.Decision) string { return string(encode(d)) }

// A request to a channel is not known to have ended, or ends after the
// deferral. Its cost counts once, and in that job only.
func TestHoldCalls(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.channel(t)
	s := calls(f.Dispatcher)
	for _, id := range []string{"held", "free"} {
		must(t, s.Locked(func() error { return s.Task(jobs.Task{ID: id, Study: "t01", Branch: "base", Channel: "synthetic"}) }))
	}
	p := f.propose(t, f.base, "group", restore)
	lost := f.start(t, order{Op: "call", Task: "held", Run: branch.Request{RequestID: "lost"}})
	lost.ready(t)
	must(t, lost.Process.Kill())
	lost.Wait()
	late := f.start(t, order{Op: "call", Task: "held", Run: branch.Request{RequestID: "late"}})
	late.ready(t)
	free := f.start(t, order{Op: "call", Task: "free", Run: branch.Request{RequestID: "free"}})
	free.ready(t)
	r := f.deferral(p)
	r.Kind = record.Reject
	r.Hold.Impact = record.Impact{Scope: "task", ID: "held"}
	effects := map[string]string{}
	for _, w := range f.examine(t, r).Work {
		effects[w.Job] = w.Effect
	}
	if len(effects) != 2 || effects[jobs.ID("lost")] != "verify" || effects[jobs.ID("late")] != "stop" {
		t.Fatal(effects)
	}
	var x *record.Decision
	within(t, func() { x = f.decide(t, r) })
	if len(x.Outputs) != 2 || f.stops(t, jobs.ID("late")) != 1 || f.stops(t, jobs.ID("lost"))+f.stops(t, jobs.ID("free")) != 0 {
		t.Fatal(x.Outputs)
	}
	for _, c := range []*process{late, free} {
		c.proceed(t)
		if line := c.says(t); line != "done" {
			t.Fatal(line)
		}
	}
	for range 2 {
		must(t, s.Settle(jobs.ID("lost"), "bill", 5))
		must(t, s.Settle(jobs.ID("late"), "provider", 7))
	}
	if j := f.job(t, "lost"); j.Exec != "unverified" || j.Cost != 5 {
		t.Fatalf("%+v", j)
	}
	if j := f.job(t, "late"); j.Outcome != "succeeded" || j.Cost != 7 || !j.StopRequested {
		t.Fatalf("%+v", j)
	}
	if j := f.job(t, "free"); j.Outcome != "succeeded" || j.StopRequested {
		t.Fatalf("%+v", j)
	}
	// The scope of a task ends with it. The proposal itself may go on.
	if _, e := f.Preview(p.ID); e != nil {
		t.Fatal(e)
	}
}

// The process that defers is killed at every step. Whoever opens the workspace
// next finishes the deferral and asks the work to stop, once.
func TestInterruptedHold(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.channel(t)
	s := calls(f.Dispatcher)
	p := f.propose(t, f.base, "group", restore)
	for _, stage := range []string{"decision-intent", "decision-recorded", "stop_requested", "decision-indexed"} {
		task := f.id("task")
		must(t, s.Locked(func() error { return s.Task(jobs.Task{ID: task, Study: "t01", Branch: "base", Channel: "synthetic"}) }))
		call := f.start(t, order{Op: "call", Task: task, Run: branch.Request{RequestID: task + "-call"}})
		call.ready(t)
		r := f.deferral(p)
		r.Hold.Impact = record.Impact{Scope: "task", ID: task}
		r.PreviewSHA256 = f.examine(t, r).SHA256
		cut := f.start(t, order{Op: "decide", Request: r, Kill: stage})
		if line := cut.says(t); line != "" {
			t.Fatal(stage, line)
		}
		cut.Wait()
		if cut.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
			t.Fatal(stage, cut.ProcessState)
		}
		f.open(t)
		s = calls(f.Dispatcher)
		for range 2 {
			must(t, s.Recover())
		}
		id := jobs.ID(task + "-call")
		if f.stops(t, id) != 1 {
			t.Fatal(stage, f.stops(t, id), "requests to stop")
		}
		x, e := Decide(f.Dispatcher, r)
		must(t, e)
		if len(f.log(t).Holds()) != 1 || x.Output("job").ID != id {
			t.Fatal(stage, x.Outputs)
		}
		if _, e = s.ExecuteExternal(turn(t, s, task+"-next", task), func(*jobs.Job) error { t.Error("started"); return nil }); !errors.Is(e, jobs.ErrHeld) {
			t.Fatal(stage, e)
		}
		call.proceed(t)
		if line := call.says(t); line != "done" {
			t.Fatal(stage, line)
		}
		must(t, s.Settle(id, "provider", 7))
		if j := f.job(t, task+"-call"); j.Cost != 7 {
			t.Fatalf("%s: %+v", stage, j)
		}
		if stage != "decision-indexed" {
			f.decide(t, f.withdrawal(x.ID))
		}
	}
	if _, e := f.Preview(p.ID); e != nil {
		t.Fatal("work outside the scope", e)
	}
}

// An authorization from before the deferral does not let anything start, and is
// not used up. The same claim brings the reason back.
func TestHeldProposal(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p := f.propose(t, f.base, "group", restore)
	run := f.authorize(t, p)
	for name, change := range map[string]func(*Request){
		"scope":     func(r *Request) { r.Hold.Impact = record.Impact{Scope: "proposal", ID: "another"} },
		"branch":    func(r *Request) { r.Hold.Impact = record.Impact{Scope: "branch", ID: "another"} },
		"task":      func(r *Request) { r.Hold.Impact = record.Impact{Scope: "task", ID: "another"} },
		"kind":      func(r *Request) { r.Hold.Impact.Scope = "study" },
		"condition": func(r *Request) { r.Hold.ReopenCondition = " " },
		"study":     func(r *Request) { r.Study.ID = "t02" },
	} {
		r := f.deferral(p)
		change(&r)
		if _, e := Examine(f.Dispatcher, r); !errors.Is(e, branch.ErrInvalid) {
			t.Error(name, e)
		}
	}
	f.save(t, "base", "idea", "当时的依据", 0)
	r := f.deferral(p)
	r.Reason = "暂缓的合成理由"
	r.Evidence = []record.Ref{{Kind: "note", File: "notes/t01/base/idea/v1.json", Version: 1}, {Kind: "run", ID: f.user}}
	x := f.decide(t, r)
	if _, e := f.Run(run); !errors.Is(e, jobs.ErrHeld) || !errors.Is(e, branch.ErrConflict) || !strings.Contains(e.Error(), x.ID) {
		t.Fatal(e)
	}
	status, e := f.ProposalStatus(p.ID)
	must(t, e)
	if a := status.Authorizations[0]; a.Used != 0 || len(a.Runs) != 0 {
		t.Fatalf("%+v", status)
	}
	if j := f.job(t, run.RequestID); j.Outcome != "blocked" || j.Executed || !strings.Contains(j.Note, x.ID) {
		t.Fatalf("%+v", j)
	}
	again := f.propose(t, f.base, "group", restore)
	if again.ID == p.ID || len(again.Prior) != 1 {
		t.Fatalf("%+v", again.Prior)
	}
	if o := again.Prior[0]; o.ID != x.ID || o.Reason != r.Reason || len(o.Evidence) != 2 || o.Evidence[0].SHA256 == "" || o.Hold.ReopenCondition != r.Hold.ReopenCondition || o.WithdrawnBy != "" {
		t.Fatalf("%+v", o)
	}
	a, b := *p, *p
	a.Changes = []branch.Change{{Lever: "restore", Add: []string{"b", "a"}}, {Lever: "dedupe", Old: "text", New: "all"}}
	b.Changes = []branch.Change{{Lever: "dedupe", Old: "text", New: "all"}, {Lever: "restore", Add: []string{"a", "b"}, Remove: []string{}}}
	if a.Claim() != b.Claim() || a.Claim() == p.Claim() {
		t.Fatal("a claim is a set of changes")
	}
	if other := f.propose(t, f.base, "batch", global); other.Prior != nil {
		t.Fatal("another claim", other.Prior)
	}
	// A new proposal is a new object. The old one stays held.
	run = f.authorize(t, again)
	if _, e = f.Preview(p.ID); !errors.Is(e, jobs.ErrHeld) {
		t.Fatal(e)
	}
	end := f.decide(t, f.withdrawal(x.ID))
	if _, e = f.Preview(p.ID); e != nil {
		t.Fatal("still held", e)
	}
	third := f.propose(t, f.base, "group", restore)
	if len(third.Prior) != 1 || third.Prior[0].WithdrawnBy != end.ID {
		t.Fatalf("%+v", third.Prior)
	}
}
