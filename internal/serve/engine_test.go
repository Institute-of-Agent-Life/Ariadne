package serve

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

func TestEngine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &agent.Runner{}
		e := newEngine(r)
		var calls, now, most atomic.Int32
		hold := make(chan struct{})
		e.advance = func(ctx context.Context, task string) (agent.State, error) {
			calls.Add(1)
			most.Store(max(most.Load(), now.Add(1)))
			defer now.Add(-1)
			switch task {
			case "bad":
				return agent.State{}, &os.PathError{Op: "open", Path: "/secret/place", Err: errors.New("x")}
			case "stuck":
				<-ctx.Done()
				return agent.State{State: "unverified"}, nil
			}
			<-hold
			return agent.State{State: "waiting"}, nil
		}
		if got := e.state("task").State; got != "idle" {
			t.Fatal(got)
		}
		for range 5 {
			e.drive("task")
		}
		synctest.Wait()
		if calls.Load() != 1 || e.state("task").State != "running" {
			t.Fatal(calls.Load(), e.state("task"))
		}
		hold <- struct{}{}
		synctest.Wait()
		// What came in meanwhile is looked at once more, not five times.
		if calls.Load() != 2 {
			t.Fatal(calls.Load())
		}
		hold <- struct{}{}
		synctest.Wait()
		if calls.Load() != 2 || most.Load() != 1 || e.state("task").State != "waiting" {
			t.Fatal(calls.Load(), most.Load(), e.state("task"))
		}
		e.drive("bad")
		synctest.Wait()
		if st := e.state("bad"); st.State != "error" || st.Detail != "無法讀取或保存工作紀錄" {
			t.Fatal(st)
		}
		if r.Halt() {
			t.Fatal("halted while the core runs")
		}
		e.drive("stuck")
		synctest.Wait()
		start := time.Now()
		e.close(soon(t, 5*time.Second))
		if took := time.Since(start); took != 5*time.Second || !r.Halt() || e.state("stuck").State != "unverified" {
			t.Fatal(took, e.state("stuck"))
		}
		// A request that changes something gets the same grace.
		for wait, want := range map[time.Duration]time.Duration{2 * time.Second: 2 * time.Second, 9 * time.Second: 5 * time.Second} {
			x := newEngine(&agent.Runner{})
			var how error
			go x.during(true, func() (any, error) {
				select {
				case <-time.After(wait):
				case <-x.ctx.Done():
					how = x.ctx.Err()
				}
				return nil, nil
			})
			synctest.Wait()
			start = time.Now()
			x.close(soon(t, 5*time.Second))
			if took := time.Since(start); took != want || (how != nil) != (wait > want) {
				t.Fatal(wait, took, how)
			}
			ran := false
			f := func() (any, error) { ran = true; return nil, nil }
			if _, err := x.during(true, f); !errors.Is(err, jobs.ErrConflict) || ran {
				t.Fatal("ran while the core was ending", err)
			}
			if _, err := x.during(false, f); err != nil || !ran {
				t.Fatal("a reader was refused", err)
			}
		}
		e.drive("late")
		if e.state("late").State == "running" {
			t.Fatal("started while the core was ending")
		}
	})
}

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		pattern string
		path    []string
		id      string
		ok      bool
	}{
		{"tasks/*/stop", []string{"tasks", "a-1", "stop"}, "a-1", true},
		{"tasks/*/stop", []string{"tasks", "a-1"}, "", false},
		{"tasks/*", []string{"tasks", "../x"}, "../x", false},
		{"tasks/*", []string{"tasks", ".."}, "..", false},
		{"tasks/*", []string{"tasks", "a/b"}, "a/b", false},
		{"budget/confirm", []string{"budget", "confirm"}, "", true},
	} {
		if id, ok := match(c.pattern, c.path); ok != c.ok || ok && id != c.id {
			t.Error(c, id, ok)
		}
	}
	for _, x := range routes {
		if x.method != "GET" && x.method != "POST" || x.run == nil {
			t.Error(x)
		}
	}
}

// A failed request can be sent again, and an answered one is never repeated.
func TestOnce(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	d := &desk{s: &jobs.Store{Root: root}, work: root, turns: map[string]*sync.Mutex{}}
	n := 0
	run := func(e error) func() (any, error) {
		return func() (any, error) { n++; return map[string]int{"n": n}, e }
	}
	// A refused request may come again, also corrected. One that broke off for
	// another reason stays as it is.
	for i, x := range []struct {
		first     error
		corrected error
	}{{policy.ErrDenied, nil}, {jobs.ErrUnverified, jobs.ErrConflict}, {os.ErrPermission, jobs.ErrConflict}} {
		n = 0
		id := "one-" + string(rune('a'+i))
		if _, e = d.once(id, "POST /x", []byte("a"), nil, run(x.first)); !errors.Is(e, x.first) || n != 1 {
			t.Fatal(e, n)
		}
		if _, e = d.once(id, "POST /y", []byte("a"), nil, run(nil)); !errors.Is(e, jobs.ErrConflict) || n != 1 {
			t.Fatal(e, n)
		}
		body := "b"
		if _, e = d.once(id, "POST /x", []byte(body), nil, run(nil)); !errors.Is(e, x.corrected) {
			t.Fatal(i, e)
		} else if x.corrected != nil {
			body = "a"
		}
		for range 2 {
			if v, e := d.once(id, "POST /x", []byte(body), nil, run(nil)); e != nil || n != 2 || string(encoded(v)) != `{"n":2}` {
				t.Fatal(string(encoded(v)), e, n)
			}
		}
		if _, e = d.once(id, "POST /x", []byte("c"), nil, run(nil)); !errors.Is(e, jobs.ErrConflict) || n != 2 {
			t.Fatal(e, n)
		}
	}
	if _, e = d.once("../one", "POST /x", nil, nil, run(nil)); e == nil || n != 2 {
		t.Fatal(e, n)
	}
}

func soon(t *testing.T, d time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

// A wait for a local process does not listen to the core. Its supervisor goes on
// alone, so the core gives the wait up and lets go of the workspace.
func TestEngineGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &agent.Runner{}
		e := newEngine(r)
		release := make(chan struct{})
		e.advance = func(context.Context, string) (agent.State, error) { <-release; return agent.State{}, nil }
		e.drive("local")
		synctest.Wait()
		start := time.Now()
		e.close(soon(t, 5*time.Second))
		if took := time.Since(start); took != 7*time.Second {
			t.Fatal(took)
		}
		close(release)
	})
}

// An answer can be lost after the request had its effect.
func TestOnceInterrupted(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	d := &desk{s: &jobs.Store{Root: root}, work: root, turns: map[string]*sync.Mutex{}}
	n, state := 0, ""
	set := func(v string) func() (any, error) {
		return func() (any, error) { n++; state = v; return v, nil }
	}
	cut := errors.New("cut")
	lose := func(id, op string) {
		t.Helper()
		d.s.Fault = func(at string) error {
			if at == "core-answer" {
				return cut
			}
			return nil
		}
		if _, e := d.once(id, "POST /v1/tasks/a/"+op, nil, nil, set(op)); !errors.Is(e, cut) {
			t.Fatal(e)
		}
		d.s.Fault = nil
	}
	c := &visit{desk: d, id: "a"}
	found := func(id string) func() (any, error) {
		return func() (any, error) { return c.pausedTask(id, nothing{}) }
	}
	// Nothing came later, so the pause is set again.
	lose("one", "pause")
	if _, e = d.once("one", "POST /v1/tasks/a/pause", nil, found("one"), set("pause")); e != nil || n != 2 {
		t.Fatal(e, n)
	}
	// Another task or a refused resume does not matter. A later resume stands.
	lose("two", "pause")
	if _, e = d.once("other", "POST /v1/tasks/b/resume", nil, nil, set("pause")); e != nil {
		t.Fatal(e)
	}
	if _, e = d.once("bad", "POST /v1/tasks/a/resume", nil, nil, func() (any, error) { return nil, policy.ErrDenied }); e == nil {
		t.Fatal("accepted")
	}
	if late, e := c.overruled("two"); e != nil || late {
		t.Fatal(late, e)
	}
	if _, e = d.once("three", "POST /v1/tasks/a/resume", nil, nil, set("resume")); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		before := n
		if _, e = d.once("two", "POST /v1/tasks/a/pause", nil, found("two"), set("pause")); e != nil || n != before || state != "resume" {
			t.Fatal(e, n, state)
		}
	}
}

// Later means later in time, whatever the name or the digits of a request.
func TestOverruled(t *testing.T) {
	for _, n := range []int{5, 123, 124, 128} {
		root, e := os.OpenRoot(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		defer root.Close()
		d := &desk{s: &jobs.Store{Root: root}, work: root}
		later := strings.Repeat("x", n)
		for id, x := range map[string]done{
			"mine":  {What: "POST /v1/tasks/a/resume", At: "2026-01-01T00:00:00.1Z"},
			later:   {What: "POST /v1/tasks/a/pause", At: "2026-01-01T00:00:00.11Z"},
			"other": {What: "POST /v1/tasks/b/pause", At: "2026-01-01T00:00:00.2Z"},
		} {
			if e = d.keep("core-requests/"+id+".json", x); e != nil {
				t.Fatal(e)
			}
		}
		c := &visit{desk: d, id: "a"}
		for id, want := range map[string]bool{"mine": true, later: false} {
			if got, e := c.overruled(id); e != nil || got != want {
				t.Fatal(n, id == "mine", got, e)
			}
		}
	}
}

// A repeated approval or cost confirmation counts as done only if the job went
// on with exactly that decision.
func TestApprovalInterrupted(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	s := &jobs.Store{Root: root}
	d := &desk{s: s, work: root, turns: map[string]*sync.Mutex{}}
	j, e := s.Dispatch(jobs.Binding{Kind: "model_turn", TaskID: "task", RequestID: "r", StepKey: "r", OriginStep: "r", Executor: "fake", ContextID: "ctx", ContextSHA256: strings.Repeat("0", 64)})
	must(e)
	must(d.keep("core-requests/again.json", done{What: "POST /v1/jobs/" + j.ID + "/resume", At: "2026-01-01T00:00:00Z"}))
	must(d.keep("policy/risks/"+j.ID+".json", policy.Risk{Job: j.ID, Approved: true, Approval: "已核對"}))
	must(d.keep("budget/confirmed/"+j.ID+".json", 7))
	c := &visit{desk: d, id: j.ID}
	// An accepted cost is not done before it was charged.
	amount := int64(8)
	cost := jobs.Resolution{Outcome: "succeeded", ProviderID: "p", Usage: &amount, ConfirmUsage: true, Reason: "對過帳單"}
	for state, want := range map[string]bool{"unknown": false, "settled": true} {
		now, e := s.Get(j.ID)
		must(e)
		now.Resolution, now.CostState = &cost, state
		must(d.keep("jobs/"+j.ID+"/job.json", now))
		if v, e := c.resolvedJob("again", cost); e != nil || (v != nil) != want {
			t.Fatal(state, v != nil, e)
		}
	}
	for _, x := range []struct {
		waiting jobs.Wait
		done    bool
	}{{"paused", false}, {"", true}, {"budget_confirm", true}} {
		now, e := s.Get(j.ID)
		must(e)
		now.Waiting = x.waiting
		must(d.keep("jobs/"+j.ID+"/job.json", now))
		for reason, same := range map[string]bool{"已核對": true, "別的理由": false, "": false} {
			if v, e := c.resumedJob("again", approval{Reason: reason}); e != nil || (v != nil) != (same && x.done) {
				t.Fatal(x.waiting, reason, v != nil, e)
			}
		}
		for amount, same := range map[int64]bool{7: true, 8: false} {
			if v, e := c.budgetConfirmed("again", costRequest{Job: j.ID, Amount: amount}); e != nil || (v != nil) != (same && x.waiting == "") {
				t.Fatal(x.waiting, amount, v != nil, e)
			}
		}
	}
}

// A decision whose answer was lost is recognised by its effect. It is not made
// twice, and the same words still get their answer.
func TestDecisionInterrupted(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	s := &jobs.Store{Root: root}
	d := &desk{s: s, work: root, turns: map[string]*sync.Mutex{}}
	j, e := s.Dispatch(jobs.Binding{Kind: "model_turn", TaskID: "task", RequestID: "ended", StepKey: "ended", OriginStep: "ended", Executor: "fake", ContextID: "ctx", ContextSHA256: strings.Repeat("0", 64)})
	must(e)
	must(s.Accept(j.ID, "p"))
	must(s.FinishExternal(j.ID, jobs.Receipt{Outcome: "failed", Reason: "late"}))
	usage := int64(8)
	resolution := jobs.Resolution{Outcome: "failed", ProviderID: "p", Usage: &usage, ConfirmUsage: true, Reason: "對過帳單"}
	later := resolution
	later.Reason = "另一個理由"

	at := func(id string) *visit { return &visit{desk: d, id: id} }
	c, study := at(j.ID), at("t01")
	plain := policy.Policy{Study: "t01"}
	risky := policy.Policy{Study: "t01", Risks: []string{"propose"}}
	price := func(n int64) budget.Config { return budget.Config{Prices: map[string]int64{"local/model_call": n}} }
	call := func(id string, body any, found, run func() (any, error)) (any, error) {
		return d.once(id, "POST /"+id, encoded(body), found, run)
	}
	resolve := func(id string, r jobs.Resolution) (any, error) {
		return call(id, r, func() (any, error) { return c.resolvedJob(id, r) }, func() (any, error) { return c.resolveJob(id, r) })
	}
	publish := func(id string, base int, p policy.Policy) (any, error) {
		in := policyRequest{Base: base, Confirm: confirmPolicy, Policy: p}
		return call(id, in, func() (any, error) { return study.policySet(id, in) }, func() (any, error) { return study.setPolicy(id, in) })
	}
	set := func(id string, base int, x budget.Config) (any, error) {
		in := budgetRequest{Base: base, Confirm: confirmBudget, Config: x}
		return call(id, in, func() (any, error) { return study.budgetSet(id, in) }, func() (any, error) { return study.setBudget(id, in) })
	}
	cut := errors.New("cut")
	for name, x := range map[string]struct{ mine, other func(id string) (any, error) }{
		"resolve": {func(id string) (any, error) { return resolve(id, resolution) }, func(id string) (any, error) { return resolve(id, later) }},
		"policy":  {func(id string) (any, error) { return publish(id, 0, plain) }, func(id string) (any, error) { return publish(id, 0, risky) }},
		"budget":  {func(id string) (any, error) { return set(id, 0, price(5)) }, func(id string) (any, error) { return set(id, 0, price(6)) }},
	} {
		s.Fault = func(stage string) error {
			if stage == "core-answer" {
				return cut
			}
			return nil
		}
		if _, e := x.mine(name); !errors.Is(e, cut) {
			t.Fatal(name, e)
		}
		s.Fault = nil
		first, e := x.mine(name)
		if e != nil {
			t.Fatal(name, e)
		}
		if again, e := x.mine(name); e != nil || string(encoded(again)) != string(encoded(first)) {
			t.Fatal(name, e, string(encoded(again)))
		}
		// Another decision on the same thing does not pass for this one.
		if v, e := x.other(name + "-other"); !errors.Is(e, jobs.ErrConflict) {
			t.Fatal(name, string(encoded(v)), e)
		}
	}
	// A version that was replaced since still counts, and its request keeps its
	// words.
	for name, x := range map[string]struct{ mine, next, changed func() (any, error) }{
		"policy": {func() (any, error) { return publish("p2", 1, risky) }, func() (any, error) { return publish("p3", 2, plain) }, func() (any, error) { return publish("p2", 3, risky) }},
		"budget": {func() (any, error) { return set("b2", 1, price(6)) }, func() (any, error) { return set("b3", 2, price(7)) }, func() (any, error) { return set("b2", 3, price(6)) }},
	} {
		s.Fault = func(stage string) error {
			if stage == "core-answer" {
				return cut
			}
			return nil
		}
		if _, e := x.mine(); !errors.Is(e, cut) {
			t.Fatal(name, e)
		}
		s.Fault = nil
		_, e := x.next()
		must(e)
		if _, e = x.changed(); !errors.Is(e, jobs.ErrConflict) {
			t.Fatal(name, "changed words", e)
		}
		v, e := x.mine()
		if must(e); !strings.Contains(string(encoded(v)), `"version":2`) {
			t.Fatal(name, string(encoded(v)))
		}
	}
	if p, e := policy.Current(s, "t01"); e != nil || p.Version != 3 || len(p.Risks) != 0 {
		t.Fatal(p, e)
	}
	if b, e := budget.Current(s); e != nil || b.Version != 3 || b.Prices["local/model_call"] != 7 {
		t.Fatal(b, e)
	}
	if now, e := s.Get(j.ID); e != nil || now.Cost != 8 {
		t.Fatal(now, e)
	}
	// The same holds if the other one was also cut off before it was refused.
	for _, id := range []string{"left-policy", "left-budget"} {
		in := any(policyRequest{Base: 0, Confirm: confirmPolicy, Policy: risky})
		run := func() (any, error) { return publish(id, 0, risky) }
		if id == "left-budget" {
			in, run = budgetRequest{Base: 0, Confirm: confirmBudget, Config: price(6)}, func() (any, error) { return set(id, 0, price(6)) }
		}
		if _, e := call(id, in, nil, func() (any, error) { return nil, cut }); !errors.Is(e, cut) {
			t.Fatal(e)
		}
		// A refusal does not prove that the first attempt did nothing.
		for range 2 {
			if v, e := run(); !errors.Is(e, jobs.ErrConflict) {
				t.Fatal(id, string(encoded(v)), e)
			}
		}
		var x done
		data, e := root.ReadFile("core-requests/" + id + ".json")
		must(e)
		if must(json.Unmarshal(data, &x)); x.Failed {
			t.Fatal(id, "marked as without effect")
		}
	}
}

func encoded(v any) []byte { b, _ := json.Marshal(v); return b }
