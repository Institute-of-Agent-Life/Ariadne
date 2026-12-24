package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
)

// filled completes a decision the way a dispatcher does.
func filled(d record.Decision) *record.Intent {
	none := strings.Repeat("0", 64)
	if d.Study.ID == "" {
		d.Study = record.Study{ID: "study", Synthetic: true}
	}
	d.At, d.Entry, d.ProposedBy, d.DecidedBy, d.Reason = now(), record.EntryDecision, "tester", "tester", "合成"
	d.Seen, d.PreviewSHA256 = &record.Seen{}, &none
	if d.Hold != nil {
		d.Hold.Target, d.Hold.ClaimSHA256, d.Hold.ReopenCondition = record.Ref{Kind: "proposal", ID: "p", SHA256: none}, none, "合成"
	} else {
		d.Withdraw.Carried, d.Withdraw.NotCarried = []record.Item{}, []record.Item{}
	}
	return filledAs(d)
}

// filledAs promises a decision as it is.
func filledAs(d record.Decision) *record.Intent {
	in := record.NewIntent(d)
	in.Index = &record.File{Path: record.IndexFile("decision", d.RequestID), Data: raw(map[string]any{"request_id": d.RequestID, "id": in.Decision.ID, "complete": true, "planned": []string{}, "result_sha256": sum(raw(in.Decision))})}
	return in
}
func deferral(request, scope, id string) *record.Intent {
	return filled(record.Decision{RequestID: request, Kind: record.Defer, Hold: &record.Hold{Impact: record.Impact{Scope: scope, ID: id}}})
}

// commit records a decision between the two states of its request index, as a
// dispatcher does. It does not ask anything to stop.
func (s *Store) commit(in *record.Intent, stage func(string) error) error {
	promised := bytes.Replace(in.Index.Data, []byte(`"complete":true`), []byte(`"complete":false`), 1)
	if e := errors.Join(s.Root.MkdirAll("http-requests/decision", 0700), s.Root.WriteFile(in.Index.Path, promised, 0600)); e != nil {
		return e
	}
	if e := record.Commit(s.Root, in, stage); e != nil {
		return e
	}
	return errors.Join(s.Root.WriteFile(in.Index.Path, in.Index.Data, 0600), record.Close(s.Root))
}

// decideOn records a decision and returns its id.
func (s *Store) decideOn(t *testing.T, in *record.Intent) string {
	t.Helper()
	must(t, s.Locked(func() error { return s.commit(in, nil) }))
	return in.Decision.ID
}
func (s *Store) hold(t *testing.T, request, scope, id string) string {
	t.Helper()
	return s.decideOn(t, deferral(request, scope, id))
}
func (s *Store) reopen(t *testing.T, request, target string) {
	t.Helper()
	s.decideOn(t, filled(record.Decision{RequestID: request, Kind: record.Withdraw, Withdraw: &record.Withdrawal{TargetDecision: target}}))
}

// Nothing in a deferred scope passes its last check, whoever asks, and the
// refusal names the decision.
func TestHeldScopes(t *testing.T) {
	s := setup(t)
	s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic, Branch: "main"}, Task{ID: "next", Study: "study", Synthetic: Synthetic, Branch: "side", ContinuesFrom: "task"},
		Task{ID: "side", Study: "study", Synthetic: Synthetic, Branch: "side"}, Task{ID: "twin", Study: "another", Synthetic: Synthetic, Branch: "main"})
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
		{"branch", "p", []string{"side/p"}}, // the branch that the proposal makes, in this study only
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
		// The same check comes before a result is used again.
		b := turn("reuse")
		b.TaskID, b.Proposal = "side", "p"
		if e := s.Locked(func() error { return s.ReviewReuse(b) }); errors.Is(e, ErrHeld) != slices.Contains(c.held, "side/p") {
			t.Error(c, "reuse", e)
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
	s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic, Branch: "main"})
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
	s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic, Branch: "main"}, Task{ID: "side", Study: "study", Synthetic: Synthetic, Branch: "side"})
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

// started registers external work and leaves it running.
func (s *Store) started(t *testing.T, request string) *Job {
	t.Helper()
	b := turn(request)
	b.TaskID = "task"
	j, e := s.ExecuteExternal(b, func(j *Job) error { return s.Accept(j.ID, "p") })
	must(t, e)
	lease, e := s.lock(j.dir()+"run.lock", true)
	must(t, e)
	t.Cleanup(func() { lease.Close() })
	return j
}

// A decision that cannot be read may cover any work, and one that does not say
// what it covers is as good as unreadable.
// No job works on a hypothesis, an explanation or a finding. A scope that this
// program does not know could be any work.
func TestScopeWithoutWork(t *testing.T) {
	s := setup(t)
	j := &Job{Binding: turn("send")}
	for scope, want := range map[string]error{"hypothesis": nil, "explanation": nil, "finding": nil, "rumor": ErrUnverified, "": ErrUnverified} {
		d := deferral("hold", scope, j.TaskID).Decision
		if in, e := s.covers(d, j); in || !errors.Is(e, want) {
			t.Errorf("%q: %v %v", scope, in, e)
		}
	}
	const digest = "0c6729a4e8e7ca64395ee86e1e646c179b8a414b3e24e7cb8b6c32676156a921"
	in := deferral("hold", "hypothesis", "h")
	h := in.Decision.Hold
	h.Target = record.Thought(in.Decision.Study, "hypothesis", "h", 1, digest)
	claim, e := h.Target.Claim()
	must(t, e)
	h.ClaimSHA256 = claim
	in = filledAs(in.Decision)
	s.decideOn(t, in)
	if _, e := s.ExecuteExternal(turn("send"), func(j *Job) error {
		return errors.Join(s.Accept(j.ID, "p"), s.FinishExternal(j.ID, Receipt{Outcome: "succeeded"}), s.Settle(j.ID, "p", 0))
	}); e != nil {
		t.Fatal(e)
	}
}

func TestDamagedHold(t *testing.T) {
	rewrite := func(old, next string) func(string) string {
		return func(text string) string {
			if !strings.Contains(text, old) {
				t.Fatal("nothing to change", old, text)
			}
			return strings.Replace(text, old, next, 1)
		}
	}
	const at, intent, index = `"impact":{"scope":"task","id":"elsewhere"}`, "decisions/intents/hold.json", "http-requests/decision/hold.json"
	id := record.ID("hold")
	gone := func(string) string { return "" }
	for name, c := range map[string]struct {
		file   string
		open   bool
		damage func(string) string
	}{
		"only an index is left": {record.Path(id), false, gone},
		"decision":              {record.Path(id), false, func(string) string { return "{" }},
		"marker":                {"decisions/.tmp-open", false, func(string) string { return "../x" }},
		"no id":                 {record.Path(id), false, rewrite(at, `"impact":{"scope":"task","id":""}`)},
		"no scope":              {record.Path(id), false, rewrite(at, `"impact":{}`)},
		"unknown scope":         {record.Path(id), false, rewrite(at, `"impact":{"scope":"rumor","id":"elsewhere"}`)},
		"no longer the work":    {record.Path(id), false, rewrite(at, `"impact":{"scope":"hypothesis","id":"elsewhere"}`)},
		// Each of these is whole by itself, and only the others tell.
		"another scope":   {record.Path(id), false, rewrite(at, `"impact":{"scope":"task","id":"nowhere"}`)},
		"another promise": {intent, false, rewrite(at, `"impact":{"scope":"task","id":"nowhere"}`)},
		"another index":   {index, false, rewrite(`"request_id":"hold"`, `"at":"then","request_id":"hold"`)},
		"no decision":     {record.Path(id), false, gone},
		"no intent":       {intent, false, gone},
		"lost index":      {index, false, gone},
		"also withdraws":  {record.Path(id), false, rewrite(`"hold":`, `"withdraw":{"target_decision":"dec-x"},"hold":`)},
		"unfinished, id":  {intent, true, rewrite(at, `"impact":{"scope":"task","id":""}`)},
		"unfinished, two": {intent, true, rewrite(`"hold":`, `"withdraw":{"target_decision":"dec-x"},"hold":`)},
		"other scope":     {intent, true, rewrite(at, `"impact":{"scope":"task","id":"nowhere"}`)},
		"no index":        {intent, true, rewrite(`"index":{`, `"was":{`)},
		"file":            {intent, true, rewrite(`"files":[]`, `"files":[{"path":"adoptions/x.json","data":{}}]`)},
	} {
		s := setup(t)
		s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic, Branch: "main"})
		first := s.started(t, "first")
		errCut := errors.New("cut")
		must(t, s.Locked(func() error {
			e := s.commit(deferral("hold", "task", "elsewhere"), func(string) error {
				if c.open {
					return errCut
				}
				return nil
			})
			if c.open && errors.Is(e, errCut) {
				return nil
			}
			return e
		}))
		text, e := s.Root.ReadFile(c.file)
		if name != "marker" {
			must(t, e)
		}
		if changed := c.damage(string(text)); changed != "" {
			must(t, s.Root.WriteFile(c.file, []byte(changed), 0600))
		} else {
			must(t, s.Root.Remove(c.file))
		}
		if name == "only an index is left" {
			must(t, s.Root.RemoveAll("decisions"))
		}
		next := turn("second")
		next.TaskID = "task"
		if e := s.Locked(func() error { return s.ReviewReuse(next) }); !errors.Is(e, ErrUnverified) {
			t.Error(name, "reuse", e)
		}
		if _, e := s.ExecuteExternal(next, func(*Job) error { t.Error(name, "started"); return nil }); !errors.Is(e, ErrUnverified) {
			t.Error(name, e)
		}
		if _, e := record.Load(s.Root, id); c.open && e == nil {
			t.Error(name, "counts as decided")
		}
		must(t, s.Control(first.ID, "stop"))
		must(t, s.FinishExternal(first.ID, Receipt{Outcome: "succeeded"}))
		must(t, s.Settle(first.ID, "p", 3))
		must(t, s.Settle(first.ID, "late", 2))
		must(t, s.Recover())
		if j, e := s.Get(first.ID); e != nil || !j.StopRequested || j.Cost != 5 || j.CostState != "settled" {
			t.Error(name, j, e)
		}
	}
}

func (s *Store) stops(t *testing.T, id string) (n int) {
	t.Helper()
	es, e := s.Read(&Cursor{})
	must(t, e)
	for _, ev := range es {
		if ev.JobID == id && ev.Type == "stop_requested" {
			n++
		}
	}
	return n
}

// What the researcher decides between the last check and the delivery still
// counts, also if the process that wrote it down ended before it could ask
// anything to stop.
func TestDecidedBeforeDelivery(t *testing.T) {
	errCut := errors.New("cut")
	cut := func(at string) func(string) error {
		return func(stage string) error {
			if stage == at {
				return errCut
			}
			return nil
		}
	}
	commit := func(stage string, damage bool) func(*testing.T, *Store) error {
		return func(t *testing.T, s *Store) error {
			must(t, s.Locked(func() error {
				if e := s.commit(deferral("hold", "task", "task"), cut(stage)); !errors.Is(e, errCut) {
					return errors.Join(errors.New("not cut"), e)
				}
				return nil
			}))
			if damage {
				must(t, s.Root.WriteFile("decisions/intents/hold.json", []byte("{"), 0600))
			}
			return nil
		}
	}
	for name, c := range map[string]struct {
		decide func(*testing.T, *Store) error
		want   error
		stops  int
		cause  string
	}{
		"intent":   {commit("decision-intent", false), ErrConflict, 1, CauseHeld},
		"recorded": {commit("decision-recorded", false), ErrConflict, 1, CauseHeld},
		"damaged":  {commit("decision-intent", true), ErrUnverified, 0, CauseRefused},
		"takeover": {func(t *testing.T, s *Store) error {
			s.Fault = cut("taken_over")
			if _, e := s.TakeOver("over", "task", "tester", "researcher"); !errors.Is(e, errCut) {
				t.Fatal(e)
			}
			return nil
		}, ErrTaken, 0, CauseTaken},
	} {
		s := setup(t)
		s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic, Branch: "main"}, Task{ID: "other", Study: "study", Synthetic: Synthetic, Branch: "side"})
		send := func(task string, decide func(*testing.T, *Store) error) (ran bool, e error) {
			b := turn(task + "-call")
			b.TaskID = task
			s.Fault = func(at string) error {
				if at == "external-delivery" && decide != nil {
					return decide(t, &Store{Root: s.Root}) // another process
				}
				return nil
			}
			_, e = s.ExecuteExternal(b, func(j *Job) error {
				ran = true
				return errors.Join(s.Accept(j.ID, "p"), s.FinishExternal(j.ID, Receipt{Outcome: "succeeded"}), s.Settle(j.ID, "p", 0))
			})
			return ran, e
		}
		if ran, e := send("task", c.decide); ran || !errors.Is(e, ErrConflict) || !errors.Is(e, c.want) {
			t.Error(name, ran, e)
		}
		id := ID("task-call")
		if j, e := s.Get(id); e != nil || j.Outcome != "blocked" || j.CostState != "settled" || j.Executed || j.Cause == nil || j.Cause.Kind != c.cause {
			t.Error(name, j, e)
		}
		for range 2 {
			must(t, s.Recover())
		}
		if n := s.stops(t, id); n != c.stops {
			t.Error(name, n, "requests to stop")
		}
		if ran, e := send("other", nil); name != "damaged" && (!ran || e != nil) {
			t.Error(name, "work elsewhere", e)
		}
	}
}

// A program without the job store may complete the decision. It cannot stop
// the work, so the next one that can does that first.
func TestHoldLeftOpen(t *testing.T) {
	s := setup(t)
	s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic, Branch: "main"})
	j := s.started(t, "running")
	errCut := errors.New("cut")
	if e := s.commit(deferral("hold", "task", "task"), func(string) error { return errCut }); !errors.Is(e, errCut) {
		t.Fatal(e)
	}
	must(t, record.Reconcile(s.Root, nil))
	if n := s.stops(t, j.ID); n != 0 {
		t.Fatal(n)
	}
	// The request to stop is cut off as well.
	s.Fault = func(at string) error {
		if at == "stop_requested" {
			return errCut
		}
		return nil
	}
	if e := s.Locked(func() error { t.Error("went on"); return nil }); !errors.Is(e, errCut) {
		t.Fatal(e)
	}
	s.Fault = nil
	for range 2 {
		must(t, s.Locked(func() error {
			if j, e := s.Get(j.ID); e != nil || !j.StopRequested {
				t.Error("went on before the work was asked to stop", e)
			}
			return nil
		}))
	}
	if n := s.stops(t, j.ID); n != 1 {
		t.Fatal(n)
	}
	if open, e := record.Unfinished(s.Root); e != nil || open != "" {
		t.Fatal(open, e)
	}
}

// A run request that lacks an approval is no job that runs, but an approval
// would let it go on.
func TestAwaiting(t *testing.T) {
	s := setup(t)
	s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic, Branch: "main"}, Task{ID: "ended", Study: "study", Synthetic: Synthetic, Branch: "main"})
	ask := func(task, id, proposal string, required ...string) *Job {
		t.Helper()
		b := turn(id + "-turn")
		b.TaskID = task
		parent, e := s.ExecuteExternal(b, func(j *Job) error {
			return errors.Join(s.Accept(j.ID, "p"), s.FinishExternal(j.ID, Receipt{Outcome: "succeeded"}), s.Settle(j.ID, "p", 0))
		})
		must(t, e)
		j, e := s.BlockRun(Binding{Kind: "tool_call", TaskID: task, Parent: parent.ID, StepKey: id, RequestID: id, OriginStep: id, Executor: "fake", CallID: id, Tool: "request_run", ArgumentsSHA256: sum(nil), Proposal: proposal}, required)
		must(t, e)
		return j
	}
	open := ask("task", "open", "p", "authorization")
	ask("task", "elsewhere", "q", "authorization", "run_derived")
	ask("task", "unseen", "p", "preview", "authorization")
	ask("ended", "stopped", "p", "authorization")
	must(t, s.Locked(func() error {
		return s.CreateLocked("tasks/ended/stopped.json", map[string]string{"at": now()})
	}))
	list := func(scope, id string) (ids []string) {
		t.Helper()
		must(t, s.Locked(func() error {
			out, e := s.AwaitingLocked(deferral("hold", scope, id).Decision)
			for _, j := range out {
				ids = append(ids, j.RequestID)
			}
			return e
		}))
		slices.Sort(ids)
		return ids
	}
	if got := list("proposal", "p"); !slices.Equal(got, []string{"open"}) {
		t.Fatal(got)
	}
	if got := list("task", "task"); !slices.Equal(got, []string{"elsewhere", "open"}) {
		t.Fatal(got)
	}
	must(t, s.Locked(func() error {
		j, _, e := s.Begin(Binding{Kind: "run", TaskID: "task", Parent: open.ID, StepKey: "run", Continues: open.ID, RequestID: "open-run", OriginStep: "open", Executor: "fake", Proposal: "p"}, Task{ID: "task", Study: "study", Synthetic: Synthetic, Branch: "main"}, "", 0, nil)
		if e == nil && j == nil {
			e = errors.New("no run")
		}
		return e
	}))
	if got := list("proposal", "p"); len(got) != 0 {
		t.Fatal("its run exists", got)
	}
}

// A script goes from one stage to the next by itself. The takeover was written
// down, but the process that did ended before it asked the script to stop.
func TestTakenBetweenStages(t *testing.T) {
	s := setup(t)
	s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic, Branch: "main"}, Task{ID: "side", Study: "study", Synthetic: Synthetic, Branch: "side"})
	stage := func(j *Job) (bool, error) {
		cmd := exec.Command("true")
		e := (&Group{store: s, JobID: j.ID}).Start(t.Context(), cmd)
		if e == nil {
			must(t, cmd.Wait())
		}
		return cmd.Process != nil, e
	}
	taken := s.started(t, "taken")
	if ran, e := stage(taken); !ran || e != nil {
		t.Fatal(e)
	}
	errCut := errors.New("cut")
	s.Fault = func(at string) error {
		if at == tookOver {
			return errCut
		}
		return nil
	}
	if _, e := s.TakeOver("over", "task", "tester", "researcher"); !errors.Is(e, errCut) {
		t.Fatal(e)
	}
	s.Fault = nil
	for range 2 {
		if ran, e := stage(taken); ran || !errors.Is(e, context.Canceled) {
			t.Fatal("the next stage started", e)
		}
		must(t, s.Recover())
	}
	if j, e := s.Get(taken.ID); e != nil || !j.StopRequested || s.stops(t, j.ID) != 1 {
		t.Fatal(j, e)
	}
}

// Nobody can tell whether a script may go on while the decisions cannot be read.
// It is not started, neither for the first time nor again. A deferral that is
// written down stops its work, also if the promise of it is damaged.
func TestUnverifiedStages(t *testing.T) {
	const intent = "decisions/intents/hold.json"
	for name, c := range map[string]struct {
		covers bool
		stage  string
		next   bool // a stage ran before
		damage bool
		idle   bool // somebody recovers before the next stage is due
		stops  int  // once the records can be read again
		while  int  // before that
	}{
		"first":              {true, "decision-recorded", false, true, false, 1, 1},
		"next":               {true, "decision-recorded", true, true, false, 1, 1},
		"recovered":          {true, "decision-recorded", true, true, true, 1, 1},
		"promised":           {true, "decision-intent", true, true, false, 1, 0},
		"elsewhere, first":   {false, "decision-recorded", false, true, false, 0, 0},
		"elsewhere, next":    {false, "decision-recorded", true, true, true, 0, 0},
		"elsewhere, whole":   {false, "decision-recorded", true, false, true, 0, 0},
		"elsewhere, whole 1": {false, "decision-recorded", false, false, false, 0, 0},
	} {
		s := setup(t)
		s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic, Branch: "main"}, Task{ID: "side", Study: "study", Synthetic: Synthetic, Branch: "side"})
		j := s.started(t, "script")
		g := &Group{store: s, JobID: j.ID}
		stage := func() (bool, error) {
			cmd := exec.Command("true")
			e := g.Start(t.Context(), cmd)
			if e == nil {
				must(t, cmd.Wait())
			}
			return cmd.Process != nil, e
		}
		if c.next {
			if ran, e := stage(); !ran || e != nil {
				t.Fatal(name, e)
			}
		}
		errCut := errors.New("cut")
		if e := s.commit(deferral("hold", "task", map[bool]string{true: "task", false: "elsewhere"}[c.covers]), func(at string) error {
			if at == c.stage {
				return errCut
			}
			return nil
		}); !errors.Is(e, errCut) {
			t.Fatal(e)
		}
		whole, e := s.Root.ReadFile(intent)
		must(t, e)
		if c.damage {
			must(t, s.Root.WriteFile(intent, []byte("{"), 0600))
		}
		for range 2 {
			if c.idle {
				must(t, s.Recover())
				if n := s.stops(t, j.ID); n != c.while {
					t.Error(name, n, "requests to stop by a recovery")
				}
			}
			ran, e := stage()
			if ran == c.damage || (e == nil) == c.damage {
				t.Error(name, ran, e)
			}
			must(t, s.Recover())
			if n := s.stops(t, j.ID); n != c.while {
				t.Error(name, n, "requests to stop")
			}
		}
		must(t, s.Root.WriteFile(intent, whole, 0600))
		for range 2 {
			must(t, s.Recover())
			if n := s.stops(t, j.ID); n != c.stops {
				t.Error(name, n, "requests to stop, repaired")
			}
		}
		if ran, _ := stage(); ran != (c.stops == 0) {
			t.Error(name, "after the repair", ran)
		}
		must(t, s.FinishExternal(j.ID, Receipt{Outcome: "stopped"}))
		for range 2 {
			must(t, s.Settle(j.ID, "p", 3))
			must(t, s.Recover())
		}
		if j, e = s.Get(j.ID); e != nil || j.Exec != "exited" || j.Cost != 3 || j.CostState != "settled" {
			t.Error(name, j, e)
		}
	}
}

// A search that was registered before the deferral does not leave after it, also
// when nobody asked it to stop yet, and says which decision it was.
func TestHeldSearch(t *testing.T) {
	t.Run("task stopped", func(t *testing.T) {
		s := setup(t)
		task := Task{ID: "task", Study: "study", Synthetic: Synthetic, Branch: "main", Goal: "goal", Channel: "local", By: "r"}
		s.tasks(t, task)
		args := raw(map[string]any{"study": map[string]any{"id": "study", "synthetic": true}, "library": "one", "query_sha256": "q", "filters_sha256": "f", "disciplines": []string{"d"}, "egress": "e", "price": 0})
		j, e := s.PrepareSearch(t.Context(), Binding{Kind: LibrarySearch, RequestID: "one", TaskID: "task", StepKey: "one", OriginStep: "one", Executor: "researcher", Args: args, ArgumentsSHA256: sum(args)}, task)
		must(t, e)
		must(t, s.Locked(func() error { return s.write(TaskStopFile("task"), map[string]any{}, false) }))
		release, e := s.SendSearch(t.Context(), j.ID, func(*Job) error { return nil })
		if release != nil || !errors.Is(e, ErrStopped) {
			t.Fatal("it was sent", e)
		}
		if j, e = s.Get(j.ID); e != nil || !j.NeverRan() || j.Cause == nil || j.Cause.Kind != CauseStopped {
			t.Fatalf("%+v %v", j, e)
		}
	})
	for name, stopped := range map[string]bool{"asked to stop": true, "not asked yet": false} {
		t.Run(name, func(t *testing.T) {
			s := setup(t)
			task := func(id string) Task {
				return Task{ID: id, Study: "study", Synthetic: Synthetic, Branch: "main", Goal: "goal", Channel: "local", By: "r"}
			}
			s.tasks(t, task("task"), task("other"))
			prepare := func(request, id string) (*Job, error) {
				args := raw(map[string]any{"study": map[string]any{"id": "study", "synthetic": true}, "library": "one", "query_sha256": request, "filters_sha256": "f", "disciplines": []string{"d"}, "egress": "e", "price": 0})
				return s.PrepareSearch(t.Context(), Binding{Kind: LibrarySearch, RequestID: request, TaskID: id, StepKey: request, OriginStep: request, Executor: "researcher", Args: args, ArgumentsSHA256: sum(args)}, task(id))
			}
			held, e := prepare("held", "task")
			must(t, e)
			free, e := prepare("free", "other")
			must(t, e)
			id := s.hold(t, "defer", "task", "task")
			if stopped {
				must(t, s.Locked(s.StopHeldLocked))
			}
			for range 2 {
				release, e := s.SendSearch(t.Context(), held.ID, func(*Job) error { return nil })
				if release != nil {
					t.Fatal("it was sent", e)
				}
				j, e := s.Get(held.ID)
				must(t, e)
				if !j.NeverRan() || j.Executed || j.Cause == nil || j.Cause.Kind != CauseHeld || !slices.Equal(j.Cause.Decisions, []string{id}) {
					t.Fatalf("%+v %+v", j, j.Cause)
				}
			}
			release, e := s.SendSearch(t.Context(), free.ID, func(*Job) error { return nil })
			if e != nil || release == nil {
				t.Fatal("another direction was held too", e)
			}
			release()
			j, e := prepare("later", "task")
			if j != nil && j.Exec == "intent" {
				t.Fatal("registered in a deferred direction", j, e)
			}
		})
	}
}
