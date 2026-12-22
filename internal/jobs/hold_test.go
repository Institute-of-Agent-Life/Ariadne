package jobs

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
)

// decide records a decision the way a dispatcher does and returns its id. It
// does not ask anything to stop.
func (s *Store) decideOn(t *testing.T, d record.Decision) string {
	t.Helper()
	d.Study, d.At, d.DecidedBy, d.Reason = record.Study{ID: "study", Synthetic: true}, now(), "tester", "合成"
	must(t, s.Locked(func() error {
		if e := record.Commit(s.Root, record.NewIntent(d), nil); e != nil {
			return e
		}
		return record.Close(s.Root)
	}))
	return record.ID(d.RequestID)
}
func (s *Store) hold(t *testing.T, request, scope, id string) string {
	return s.decideOn(t, record.Decision{RequestID: request, Kind: record.Defer, Hold: &record.Hold{Impact: record.Impact{Scope: scope, ID: id}}})
}
func (s *Store) reopen(t *testing.T, request, target string) {
	s.decideOn(t, record.Decision{RequestID: request, Kind: record.Withdraw, Withdraw: &record.Withdrawal{TargetDecision: target}})
}

// Nothing in a deferred scope passes its last check, whoever asks, and the
// refusal names the decision.
func TestHeldScopes(t *testing.T) {
	s := setup(t)
	s.tasks(t, Task{ID: "task", Study: "study", Branch: "main"}, Task{ID: "next", Study: "study", Branch: "side", ContinuesFrom: "task"},
		Task{ID: "side", Study: "study", Branch: "side"}, Task{ID: "twin", Study: "another", Branch: "main"})
	must(t, s.Locked(func() error {
		return s.write("proposals/p/proposal.json", map[string]any{"base": map[string]string{"branch": "main"}}, false)
	}))
	n := 0
	send := func(task, proposal string) (*Job, error) {
		n++
		b := turn(fmt.Sprint("send-", n))
		b.TaskID, b.Proposal, b.Executor = task, proposal, "researcher"
		return s.ExecuteExternal(b, func(j *Job) error {
			return errors.Join(s.Accept(j.ID, "p"), s.FinishExternal(j.ID, Receipt{Outcome: "succeeded"}), s.Settle(j.ID, "p", 0))
		})
	}
	for i, c := range []struct {
		scope, id string
		held      []string // of task/proposal
	}{
		{"proposal", "p", []string{"side/p", "twin/p"}},
		{"branch", "main", []string{"next/", "side/p"}},
		{"task", "task", []string{"next/"}},
	} {
		id := s.hold(t, fmt.Sprint("hold-", i), c.scope, c.id)
		for _, at := range []string{"next/", "side/", "side/p", "twin/p"} {
			task, proposal, _ := strings.Cut(at, "/")
			j, e := send(task, proposal)
			if slices.Contains(c.held, at) {
				if !errors.Is(e, ErrHeld) || !strings.Contains(e.Error(), id) {
					t.Error(c, at, e)
				}
				got, e := s.Get(ID(fmt.Sprint("send-", n)))
				if e != nil || got.Outcome != "blocked" || got.Executed || !strings.Contains(got.Note, id) {
					t.Error(c, at, got, e)
				}
			} else if e != nil || j.Outcome != "succeeded" {
				t.Error(c, at, e)
			}
		}
		s.reopen(t, fmt.Sprint("reopen-", i), id)
	}
	if _, e := send("task", "p"); e != nil {
		t.Fatal("a withdrawn deferral still holds", e)
	}
}

// A job that waited before the deferral is refused when it goes on.
func TestHeldContinuation(t *testing.T) {
	s := setup(t)
	s.tasks(t, Task{ID: "task", Study: "study", Branch: "main"})
	run := func(*Job) error { t.Error("started"); return nil }
	wait := func(request string, cause error) *Job {
		b := turn(request)
		b.TaskID = "task"
		s.Reserve = func(*Job) error { return cause }
		if cause == ErrRisk {
			s.Reserve, s.Check = nil, func(*Job) error { return ErrRisk }
		}
		j, e := s.ExecuteExternal(b, run)
		must(t, e)
		s.Reserve, s.Check = nil, nil
		return j
	}
	budget, risk := wait("budget", ErrBudget), wait("risk", ErrRisk)
	if budget.Waiting != "budget_confirm" || risk.Waiting != "paused" {
		t.Fatal(budget, risk)
	}
	id := s.hold(t, "hold", "task", "task")
	must(t, s.Recover())
	for _, j := range []*Job{budget, risk} {
		if now, e := s.Get(j.ID); e != nil || now.StopRequested || now.Waiting != j.Waiting {
			t.Fatal("waiting work was ended by the deferral", now, e)
		}
	}
	if _, e := s.ContinueExternal(budget.ID, run); !errors.Is(e, ErrHeld) {
		t.Error("confirmed budget", e)
	}
	if _, e := s.ContinueRiskExternal(risk.ID, func(*Job) error { return nil }, run); !errors.Is(e, ErrHeld) {
		t.Error("approved risk", e)
	}
	for _, j := range []*Job{budget, risk} {
		if now, e := s.Get(j.ID); e != nil || now.Outcome != "blocked" || !strings.Contains(now.Note, id) {
			t.Error(now, e)
		}
	}
}

// Work that had passed its last check is asked to stop once. What it reports
// afterwards goes to that job only, and its cost counts once.
func TestHeldRunning(t *testing.T) {
	s := setup(t)
	charged := map[string]int64{}
	s.Charge = func(j *Job, usage string, n int64) error { charged[j.ID+usage] += n; return nil }
	s.tasks(t, Task{ID: "task", Study: "study", Branch: "main"}, Task{ID: "side", Study: "study", Branch: "side"})
	errOut := errors.New("reply lost")
	// Nobody executes these any more. Their leases are held while they run.
	start := func(task, request string) *Job {
		b := turn(request)
		b.TaskID = task
		if _, e := s.ExecuteExternal(b, func(j *Job) error { return errors.Join(s.Accept(j.ID, request), errOut) }); !errors.Is(e, errOut) {
			t.Fatal(e)
		}
		j, e := s.Get(ID(request))
		must(t, e)
		lease, e := s.lock(j.dir()+"run.lock", true)
		must(t, e)
		t.Cleanup(func() { lease.Close() })
		return j
	}
	unknown := start("task", "unknown")
	must(t, s.Lost(unknown.ID))
	running, other := start("task", "running"), start("side", "other")
	id := s.hold(t, "hold", "branch", "main")
	stops := func() (n int) {
		es, e := s.Read(&Cursor{})
		must(t, e)
		for _, ev := range es {
			if ev.Type == "stop_requested" {
				n++
			}
		}
		return n
	}
	if stops() != 0 {
		t.Fatal("stopped before the request")
	}
	for range 3 {
		must(t, s.Recover())
	}
	now, e := s.Get(running.ID)
	must(t, e)
	if !now.StopRequested || now.Exec != "started" || stops() != 1 {
		t.Fatal(now, stops())
	}
	if j, e := s.Get(other.ID); e != nil || j.StopRequested {
		t.Fatal("another branch was stopped", j, e)
	}
	if j, e := s.Get(unknown.ID); e != nil || j.StopRequested || j.Exec != "unverified" {
		t.Fatal("unknown work was touched", j, e)
	}
	must(t, s.FinishExternal(running.ID, Receipt{Outcome: "succeeded"}))
	for range 2 {
		must(t, s.Settle(running.ID, "bill", 7))
		must(t, s.Recover())
	}
	now, e = s.Get(running.ID)
	must(t, e)
	if now.Cost != 7 || charged[running.ID+"bill"] != 7 || now.CostState != "settled" {
		t.Fatal(now, charged)
	}
	if all, e := record.All(s.Root); e != nil || len(all) != 1 || all[0].ID != id {
		t.Fatal("late work changed the decision", all, e)
	}
}

// A decision that cannot be read may cover any work.
func TestDamagedHold(t *testing.T) {
	for _, file := range []string{"decision", "marker"} {
		s := setup(t)
		s.tasks(t, Task{ID: "task", Study: "study", Branch: "main"})
		b := turn("first")
		b.TaskID = "task"
		if _, e := s.ExecuteExternal(b, func(j *Job) error { return s.Accept(j.ID, "p") }); e != nil {
			t.Fatal(e)
		}
		lease, e := s.lock("jobs/"+ID("first")+"/run.lock", true)
		must(t, e)
		defer lease.Close()
		id := s.hold(t, "hold", "task", "elsewhere")
		name, text := record.Path(id), "{"
		if file == "marker" {
			name, text = "decisions/.tmp-open", "../x"
		}
		must(t, s.Root.WriteFile(name, []byte(text), 0600))
		next := turn("second")
		next.TaskID = "task"
		if _, e := s.ExecuteExternal(next, func(*Job) error { t.Error(file, "started"); return nil }); !errors.Is(e, ErrUnverified) {
			t.Error(file, e)
		}
		must(t, s.FinishExternal(ID("first"), Receipt{Outcome: "succeeded"}))
		must(t, s.Settle(ID("first"), "p", 3))
	}
}
