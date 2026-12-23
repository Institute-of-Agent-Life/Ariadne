package decision

import (
	"errors"
	"maps"
	"os"
	"slices"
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
	base, e := archive(f.runs, "base", gate, true)
	must(t, e)
	for _, c := range []struct {
		name, stage, exec, outcome, after string
	}{
		{"queued", "before-lock", "abandoned", "abandoned", "resume"},
		{"starting", "after-holder", "exited", "failed", "resume"},
		{"running", "", "exited", "stopped", "resume"},
		{"reporting", "receipt", "exited", "succeeded", "ended"},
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
		if line := child.says(t); c.name == "queued" && (!strings.HasPrefix(line, "refused ") || !strings.Contains(line, x.ID)) {
			t.Fatal(line)
		}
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
		if v := f.examine(t, r); len(v.Work) != 1 || v.Work[0].Job != at.ID || v.Work[0].Effect != c.after || v.Work[0].Before != at.State {
			t.Fatalf("%s: %+v", c.name, v.Work)
		}
		f.decide(t, r)
		if after, e := f.Jobs().Jobs(""); e != nil || len(after) != len(list) {
			t.Fatal("went on by itself", len(list), len(after), e)
		}
	}
	// An approved run in its queue does not start either, and says why.
	p := f.propose(t, f.base, "group", restore)
	run := f.authorize(t, p)
	child := f.start(t, order{Op: "run", Stage: "before-lock", Run: run})
	child.ready(t)
	x := f.decide(t, f.deferral(p))
	child.proceed(t)
	if line := child.says(t); !strings.HasPrefix(line, "refused ") || !strings.Contains(line, x.ID) {
		t.Fatal(line)
	}
	if j := f.job(t, run.RequestID); j.Outcome != "abandoned" || j.Executed || j.CostState != "settled" {
		t.Fatalf("%+v", j)
	}
	// The other branches and proposals were never in the way.
	if v, e := f.Preview(f.propose(t, f.user, "batch", elsewhere).ID); e != nil || v.Status != "ok" && v.ExitCode != 0 {
		t.Fatal(v, e)
	}
}

func versionOf(d *record.Decision) string { return string(encode(d)) }

// The decisions cannot be read any more while a script is on its way. No process
// of it starts, and it still ends with a receipt and its cost.
func TestUnreadableDecisions(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p, away := f.propose(t, f.base, "group", restore), f.propose(t, f.base, "batch", global)
	for _, op := range []string{"preview", "run"} {
		for _, damage := range []bool{true, false} {
			order := order{Op: op, Stage: "after-holder", Run: branch.Request{RequestID: f.id(op), Proposal: p.ID}}
			if op == "run" {
				order.Run = f.authorize(t, p)
			}
			child := f.start(t, order)
			child.ready(t)
			x := f.decide(t, f.deferral(away))
			intent := f.work + "/decisions/intents/" + x.RequestID + ".json"
			whole := read(t, intent)
			if damage {
				must(t, os.WriteFile(intent, []byte("{"), 0600))
			}
			child.proceed(t)
			line := child.says(t)
			j := f.job(t, order.Run.RequestID)
			stages := string(read(t, f.work+"/jobs/"+j.ID+"/stages.jsonl"))
			if started := strings.Count(stages, "\n") > 1; started == damage {
				t.Errorf("%s %v: %s %s", op, damage, line, stages)
			}
			if j.Exec != "exited" || (j.Outcome == "succeeded") == damage || j.Receipt == nil || j.CostState != "settled" || j.StopRequested {
				t.Errorf("%s %v: %s %+v", op, damage, line, j)
			}
			must(t, os.WriteFile(intent, whole, 0600))
			f.decide(t, f.withdrawal(x.ID))
		}
	}
	// The last review comes before any process of the work.
	child := f.start(t, order{Op: "preview", Stage: "before-lock", Run: branch.Request{RequestID: "unread", Proposal: p.ID}})
	child.ready(t)
	x := f.decide(t, f.deferral(away))
	must(t, os.WriteFile(f.work+"/decisions/intents/"+x.RequestID+".json", []byte("{"), 0600))
	child.proceed(t)
	child.says(t)
	if j := f.job(t, "unread"); !j.NeverRan() || j.StopRequested || j.Cause == nil || j.Cause.Kind != jobs.CauseRefused {
		t.Errorf("%+v", j)
	}
}

// A request to a channel is not known to have ended, or ends after the
// deferral. Its cost counts once, and in that job only.
func TestHoldCalls(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.channel(t)
	s := calls(f.Dispatcher)
	for _, id := range []string{"held", "free"} {
		must(t, s.Locked(func() error {
			return s.Task(jobs.Task{ID: id, Study: "t01", Synthetic: jobs.Synthetic, Branch: "base", Channel: "synthetic"})
		}))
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
	// What has ended by itself or is not known cannot be taken up again.
	effects = map[string]string{}
	for _, w := range f.examine(t, f.withdrawal(x.ID)).Work {
		effects[w.Job] = w.Effect + " " + w.State
	}
	if len(effects) != 2 || effects[jobs.ID("lost")] != "verify unverified" || effects[jobs.ID("late")] != "ended exited:succeeded:stop_requested" {
		t.Fatal(effects)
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
		must(t, s.Locked(func() error {
			return s.Task(jobs.Task{ID: task, Study: "t01", Synthetic: jobs.Synthetic, Branch: "base", Channel: "synthetic"})
		}))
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

// The process that defers is killed once the decision is written, and then its file
// is changed. The work stops as long as both copies still name the same scope.
// Nothing new starts either way.
func TestChangedHold(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.channel(t)
	p := f.propose(t, f.base, "group", restore)
	whole := f.work
	for name, c := range map[string]struct {
		old, next string
		stops     int
	}{
		"another reason": {`"reason":"合成理由"`, `"reason":"另一理由"`, 1},
		"another scope":  {`"impact":{"scope":"task","id":"task"}`, `"impact":{"scope":"task","id":"elsewhere"}`, 0},
		"withdrawn":      {`"reason":"合成理由"`, `"reason":"另一理由"`, 0},
	} {
		f.work = t.TempDir()
		must(t, os.CopyFS(f.work, os.DirFS(whole)))
		f.open(t)
		s := calls(f.Dispatcher)
		must(t, s.Locked(func() error {
			return s.Task(jobs.Task{ID: "task", Study: "t01", Synthetic: jobs.Synthetic, Branch: "base", Channel: "synthetic"})
		}))
		r := f.deferral(p)
		r.Hold.Impact = record.Impact{Scope: "task", ID: "task"}
		if name == "withdrawn" {
			f.decide(t, f.withdrawal(f.decide(t, r).ID))
		}
		call := f.start(t, order{Op: "call", Task: "task", Run: branch.Request{RequestID: "call"}})
		call.ready(t)
		if name != "withdrawn" {
			r.PreviewSHA256 = f.examine(t, r).SHA256
			cut := f.start(t, order{Op: "decide", Request: r, Kill: "decision-recorded"})
			if line := cut.says(t); line != "" {
				t.Fatal(name, line)
			}
			cut.Wait()
		}
		file := f.work + "/" + record.Path(record.ID(r.RequestID))
		text := string(read(t, file))
		if !strings.Contains(text, c.old) {
			t.Fatal("nothing to change", text)
		}
		must(t, os.WriteFile(file, []byte(strings.Replace(text, c.old, c.next, 1)), 0600))
		for range 2 {
			must(t, s.Recover())
		}
		if n := f.stops(t, jobs.ID("call")); n != c.stops {
			t.Error(name, n, "requests to stop")
		}
		if _, e := s.ExecuteExternal(turn(t, s, "next", "task"), func(*jobs.Job) error { t.Error("started"); return nil }); !errors.Is(e, jobs.ErrUnverified) {
			t.Error(name, e)
		}
		call.proceed(t)
		if line := call.says(t); line != "done" {
			t.Error(name, line)
		}
		for range 2 {
			must(t, s.Settle(jobs.ID("call"), "provider", 7))
		}
		if j := f.job(t, "call"); j.Cost != 7 || j.CostState != "settled" || j.StopRequested != (c.stops > 0) {
			t.Errorf("%s: %+v", name, j)
		}
	}
}

// A deferral on a branch stops the work of its own study. The real study and the
// synthetic one of the same id both have a branch of that name.
func TestHeldTwinBranch(t *testing.T) {
	t.Parallel()
	f := setup(t)
	real := record.Study{ID: study.ID}
	run, e := archive(f.runs, "base", "", false)
	must(t, e)
	proposals := map[record.Study]*branch.Proposal{study: f.propose(t, f.base, "group", restore), real: f.propose(t, run, "group", restore)}
	for _, held := range []record.Study{study, real} {
		asked := map[record.Study]branch.Request{}
		for s, p := range proposals {
			asked[s] = f.authorize(t, p)
		}
		r := f.deferral(proposals[held])
		r.Study, r.Hold.Impact = held, record.Impact{Scope: "branch", ID: "base"}
		x := f.decide(t, r)
		for s, q := range asked {
			_, e := f.Run(q)
			if s == held && (!errors.Is(e, jobs.ErrHeld) || !strings.Contains(e.Error(), x.ID)) || s != held && e != nil {
				t.Errorf("%v deferred, %v: %v", held, s, e)
			}
		}
		back := f.withdrawal(x.ID)
		back.Study = held
		f.decide(t, back)
	}
}

// An authorization from before the deferral does not let anything start, and is
// not used up. The same claim brings the reason back.
func TestHeldProposal(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p := f.propose(t, f.base, "group", restore)
	run := f.authorize(t, p)
	s := f.Jobs()
	must(t, s.Locked(func() error {
		return s.Task(jobs.Task{ID: "twin", Study: "t01", Synthetic: jobs.Real, Branch: "base", Channel: "synthetic"})
	}))
	// A task from before the kind of a study was recorded cannot be told apart.
	must(t, f.Workspace().MkdirAll("tasks/earlier", 0700))
	must(t, f.Workspace().WriteFile("tasks/earlier/task.json", []byte(`{"task_id":"earlier","study":"t01","branch":"base"}`), 0600))
	earlier := f.deferral(p)
	earlier.Hold.Impact = record.Impact{Scope: "task", ID: "earlier"}
	if _, e := Examine(f.Dispatcher, earlier); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), "任务 earlier ") || !strings.Contains(e.Error(), "synthetic") {
		t.Error(e)
	}
	for name, change := range map[string]func(*Request){
		"twin":      func(r *Request) { r.Hold.Impact = record.Impact{Scope: "task", ID: "twin"} },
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
	r.Evidence = []record.Ref{{Kind: "note", File: "notes/t01@synthetic/base/idea/v1.json", Version: 1}, {Kind: "run", ID: f.user}}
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

// The request to a channel passed its last check. Then the researcher defers its
// task, and the process that writes this down is killed. Whoever holds the lock
// next, the request does not go out.
func TestHoldBeforeDelivery(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.channel(t)
	s := calls(f.Dispatcher)
	p := f.propose(t, f.base, "group", restore)
	n := 0
	for _, stage := range []string{"decision-intent", "decision-recorded"} {
		for _, next := range []string{"the delivery", "a note"} {
			held, free := f.id("held"), f.id("free")
			var out []*process
			for _, task := range []string{held, free} {
				must(t, s.Locked(func() error {
					return s.Task(jobs.Task{ID: task, Study: "t01", Synthetic: jobs.Synthetic, Branch: "base", Channel: "synthetic"})
				}))
				out = append(out, f.start(t, order{Op: "call", Stage: "external-delivery", Task: task, Run: branch.Request{RequestID: task + "-call"}}))
				out[len(out)-1].ready(t)
			}
			r := f.deferral(p)
			r.Hold.Impact = record.Impact{Scope: "task", ID: held}
			r.PreviewSHA256 = f.examine(t, r).SHA256
			cut := f.start(t, order{Op: "decide", Request: r, Kill: stage})
			if line := cut.says(t); line != "" {
				t.Fatal(stage, line)
			}
			cut.Wait()
			if next == "a note" {
				f.save(t, "base", "idea", "另一处的编辑", n)
				n++
			}
			for i, c := range out {
				c.proceed(t)
				line := c.says(t)
				if i == 0 && !strings.HasPrefix(line, "refused ") {
					t.Fatal(stage, next, "the request went out: ", line)
				}
				if i == 1 {
					if line != "ready" {
						t.Fatal(stage, next, "work elsewhere: ", line)
					}
					c.proceed(t)
					if line = c.says(t); line != "done" {
						t.Fatal(line)
					}
				}
			}
			id := jobs.ID(held + "-call")
			for range 2 {
				must(t, s.Recover())
				if f.stops(t, id) != 1 || f.stops(t, jobs.ID(free+"-call")) != 0 {
					t.Fatal(stage, next, f.stops(t, id), "requests to stop")
				}
			}
			if j := f.job(t, held+"-call"); j.Outcome != "blocked" || j.Executed || j.Cost != 0 {
				t.Fatalf("%s %+v", stage, j)
			}
			x, e := Decide(f.Dispatcher, r)
			must(t, e)
			if len(f.log(t).Holds()) != 1 || x.Output("job").ID != id {
				t.Fatal(stage, x.Outputs)
			}
			f.decide(t, f.withdrawal(x.ID))
		}
	}
}

// An agent works on a proposal from a task on the base. Deferring the branch
// that the proposal makes reaches this work too, and the run requests that only
// lack an authorization.
func TestHoldAgent(t *testing.T) {
	t.Parallel()
	f := setup(t)
	a := f.agent(t)
	s := calls(f.Dispatcher)
	must(t, s.Locked(func() error {
		return s.Task(jobs.Task{ID: "work", Study: "t01", Synthetic: jobs.Synthetic, Branch: "base", Channel: "synthetic"})
	}))
	p, q := f.propose(t, f.base, "batch", global), f.propose(t, f.base, "batch", branch.Change{Lever: "dedupe", Old: "text", New: "user"})
	approved := f.authorize(t, p)
	f.call(t, a, "work", "asked", "request_run", p.ID)
	f.call(t, a, "work", "elsewhere", "request_run", q.ID)
	look := f.call(t, a, "work", "look", "preview", p.ID)
	step := func(parent *jobs.Job, key string) branch.Agent {
		b := a
		b.Step = &branch.Step{TaskID: "work", Parent: parent.ID, StepKey: key, OriginStep: parent.OriginStep}
		return b
	}
	child := f.start(t, order{Op: "preview", Stage: "before-lock", Agent: new(step(look, "preview")), Run: branch.Request{RequestID: "seen", Proposal: p.ID}})
	child.ready(t)
	r := f.deferral(p)
	r.Hold.Impact = record.Impact{Scope: "branch", ID: p.ID}
	list := func(v *Preview) map[string]string {
		out := map[string]string{}
		for _, w := range v.Work {
			for _, id := range []string{"seen", "asked", "late", "elsewhere"} {
				if w.Job == jobs.ID(id) {
					out[id] = w.Effect
				}
			}
			if (w.Effect == "block" || w.Job == jobs.ID("asked") && w.Effect == "resume") && w.State != Awaiting {
				t.Errorf("%+v", w)
			}
		}
		if len(out) != len(v.Work) {
			t.Errorf("%+v", v.Work)
		}
		return out
	}
	v := f.examine(t, r)
	if got := list(v); !maps.Equal(got, map[string]string{"seen": "stop", "asked": "block"}) {
		t.Fatal(got)
	}
	r.PreviewSHA256 = v.SHA256
	f.call(t, a, "work", "late", "request_run", p.ID)
	var stale *Stale
	if _, e := Decide(f.Dispatcher, r); !errors.As(e, &stale) || len(stale.Preview.Work) != 3 || len(f.log(t)) != 0 {
		t.Fatal("a request came in after the preview", e)
	}
	x := f.decide(t, r)
	states := map[string]string{}
	for _, out := range x.Outputs {
		states[out.ID] = out.State
	}
	if len(states) != 3 || states[jobs.ID("asked")] != Awaiting || states[jobs.ID("late")] != Awaiting || states[jobs.ID("seen")] == "" {
		t.Fatal(x.Outputs)
	}
	child.proceed(t)
	child.says(t)
	for range 2 {
		must(t, s.Recover())
	}
	if j := f.job(t, "seen"); f.stops(t, j.ID) != 1 || j.Outcome != "abandoned" || j.Executed {
		t.Fatalf("%d %+v", f.stops(t, j.ID), j)
	}
	back := f.withdrawal(x.ID)
	if got := list(f.examine(t, back)); !maps.Equal(got, map[string]string{"seen": "resume", "asked": "resume", "late": "resume"}) {
		t.Fatal(got)
	}
	// Neither the agent nor an approval gets past the deferral.
	if _, e := f.AgentPreview(step(look, "again"), "again", p.ID); !errors.Is(e, jobs.ErrHeld) {
		t.Fatal(e)
	}
	goes := step(f.job(t, "asked"), "run")
	goes.Step.Continues = jobs.ID("asked")
	approved.RequestID = "asked-run"
	if _, e := f.AgentRun(goes, approved); !errors.Is(e, jobs.ErrHeld) {
		t.Fatal(e)
	}
	if j := f.job(t, "asked-run"); j.Outcome != "blocked" || j.Executed {
		t.Fatalf("%+v", j)
	}
	list2, e := f.Refusals()
	must(t, e)
	refused := map[string]string{}
	for _, r := range list2 {
		refused[r.RequestID] = r.Reason
	}
	if len(list2) != 3 || !maps.Equal(refused, map[string]string{"seen": "held", "again": "held", "asked-run": "held"}) {
		t.Fatal(list2)
	}
	if v, e := f.AgentPreview(step(look, "other"), "other", q.ID); e != nil || !v.InScope {
		t.Fatal("work on another proposal", e)
	}
	// The request has had its run.
	if got := list(f.examine(t, back)); !maps.Equal(got, map[string]string{"seen": "resume", "asked": "ended", "late": "resume"}) {
		t.Fatal(got)
	}
	before, e := f.Jobs().Jobs("")
	must(t, e)
	f.decide(t, back)
	if after, e := f.Jobs().Jobs(""); e != nil || len(after) != len(before) {
		t.Fatal("went on by itself", e)
	}
	if _, e = f.AgentPreview(step(look, "third"), "third", p.ID); e != nil {
		t.Fatal("still held", e)
	}
	// The refused request still says why.
	if _, e = f.AgentRun(goes, approved); !errors.Is(e, jobs.ErrHeld) {
		t.Fatal(e)
	}
}

// Work was asked to stop by a deferral that the researcher took back before the
// work came to its last check. It does not go on by itself, and still says why.
func TestHeldThenReopened(t *testing.T) {
	t.Parallel()
	f := setup(t)
	a := f.agent(t)
	s := calls(f.Dispatcher)
	must(t, s.Locked(func() error {
		return s.Task(jobs.Task{ID: "work", Study: "t01", Synthetic: jobs.Synthetic, Branch: "base", Channel: "synthetic"})
	}))
	p := f.propose(t, f.base, "batch", global)
	look := f.call(t, a, "work", "look", "preview", p.ID)
	a.Step = &branch.Step{TaskID: "work", Parent: look.ID, StepKey: "seen", OriginStep: look.OriginStep}
	child := f.start(t, order{Op: "preview", Stage: "before-lock", Agent: &a, Run: branch.Request{RequestID: "seen", Proposal: p.ID}})
	child.ready(t)
	x := f.decide(t, f.deferral(p))
	f.decide(t, f.withdrawal(x.ID))
	child.proceed(t)
	if line := child.says(t); !strings.HasPrefix(line, "refused ") || !strings.Contains(line, jobs.ErrHeld.Error()) {
		t.Error(line)
	}
	for range 2 {
		must(t, s.Recover())
		if _, e := f.AgentPreview(a, "seen", p.ID); !errors.Is(e, jobs.ErrHeld) {
			t.Error("the same request again", e)
		}
	}
	if j := f.job(t, "seen"); j.Outcome != "abandoned" || j.Executed || f.stops(t, j.ID) != 1 {
		t.Errorf("%+v", j)
	}
	list, e := f.Refusals()
	must(t, e)
	for _, r := range list {
		if r.RequestID != "seen" || r.Reason != "held" {
			t.Errorf("%+v", r)
		}
	}
	a.Step.StepKey = "next"
	if _, e := f.AgentPreview(a, "next", p.ID); e != nil {
		t.Error("another request", e)
	}
}

// Two deferrals hold the same work. Ending one of them leaves it to the other,
// and what the researcher had stopped before does not come back with either. Any
// other decision about that branch shows the work as it is, too.
func TestHeldTwice(t *testing.T) {
	t.Parallel()
	f := setup(t)
	a := f.agent(t)
	s := calls(f.Dispatcher)
	must(t, s.Locked(func() error {
		return s.Task(jobs.Task{ID: "work", Study: "t01", Synthetic: jobs.Synthetic, Branch: "base", Channel: "synthetic"})
	}))
	p := f.propose(t, f.base, "batch", global)
	f.call(t, a, "work", "asked", "request_run", p.ID)
	begin := func(id string) *process {
		look := f.call(t, a, "work", "look-"+id, "preview", p.ID)
		b := a
		b.Step = &branch.Step{TaskID: "work", Parent: look.ID, StepKey: id, OriginStep: look.OriginStep}
		child := f.start(t, order{Op: "preview", Stage: "before-lock", Agent: &b, Run: branch.Request{RequestID: id, Proposal: p.ID}})
		child.ready(t)
		return child
	}
	want := func(r Request, held []string, effects map[string]string) {
		t.Helper()
		got := map[string]string{}
		for _, w := range f.examine(t, r).Work {
			for _, name := range []string{"asked", "mine", "theirs"} {
				if w.Job == jobs.ID(name) {
					got[name] = w.Effect
				}
			}
			if w.Effect == "block" && !slices.Equal(w.HeldBy, held) || w.Effect != "block" && w.HeldBy != nil {
				t.Errorf("%+v", w)
			}
		}
		if !maps.Equal(got, effects) {
			t.Error(got, "instead of", effects)
		}
	}
	mine, theirs := begin("mine"), begin("theirs")
	must(t, s.Control(jobs.ID("mine"), "stop"))
	turn := f.choice(f.base, 0)
	want(turn, nil, map[string]string{"asked": "continue", "mine": "stop", "theirs": "continue"})
	first := f.deferral(p)
	second := f.request(record.Reject)
	second.Hold = &Hold{Proposal: p.ID, Impact: record.Impact{Scope: "task", ID: "work"}}
	ids := []string{f.decide(t, first).ID, f.decide(t, second).ID}
	want(turn, ids, map[string]string{"asked": "block", "mine": "stop", "theirs": "stop"})
	// Each of the two says why it did not start.
	for name, c := range map[string]*process{"mine": mine, "theirs": theirs} {
		c.proceed(t)
		if line := c.says(t); !strings.HasPrefix(line, "refused ") || strings.Contains(line, jobs.ErrHeld.Error()) != (name == "theirs") {
			t.Error(name, line)
		}
	}
	list, e := f.Refusals()
	must(t, e)
	for _, r := range list {
		if (r.Reason == "held") != (r.RequestID == "theirs") {
			t.Errorf("%+v", r)
		}
	}
	if len(list) != 1 {
		t.Errorf("%+v", list)
	}
	must(t, s.Recover())
	for i := range ids {
		want(f.withdrawal(ids[i]), []string{ids[1-i]}, map[string]string{"asked": "block", "theirs": "block", "mine": "ended"})
	}
	if t.Failed() {
		return
	}
	f.decide(t, f.withdrawal(ids[0]))
	want(turn, ids[1:], map[string]string{"asked": "block"})
	want(f.withdrawal(ids[1]), nil, map[string]string{"asked": "resume", "theirs": "resume", "mine": "ended"})
	if n := f.stops(t, jobs.ID("theirs")); n != 1 {
		t.Error(n, "requests to stop")
	}
}
