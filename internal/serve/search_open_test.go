package serve

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// searching is a study without runs that may use both databases.
type searching struct {
	*testing.T
	*Bench
	work string
	s    *jobs.Store
}

func newSearching(t *testing.T) searching {
	t.Helper()
	work := t.TempDir()
	databases(t, work)
	b := openBench(t, t.TempDir(), work)
	allow(t, b.d.Jobs(), v86)
	return searching{t, b, work, b.d.Jobs()}
}

func (x searching) requests(database string) int {
	return x.adapters[database].(*library.Scripted).Requests()
}

func (x searching) ask(id, database, words string) (library.Outcome, error) {
	return x.Ask(x.Context(), v86, asking(id, database, words))
}

func (x searching) job(id string) *jobs.Job {
	x.Helper()
	j, e := x.s.Get(jobs.ID(id))
	must(x.T, e)
	return j
}

// spent is what the study used and what is still set aside for it.
func (x searching) spent() (consumed, committed int64) {
	x.Helper()
	sum, e := budget.Status(x.s, v86.ID, "")
	must(x.T, e)
	return sum.Consumed, sum.Committed
}

func paid(id string, n int64) jobs.Resolution {
	return jobs.Resolution{Outcome: "succeeded", ProviderID: id, Usage: &n, ConfirmUsage: true, Reason: "账单上有这一笔"}
}

// The answer of a database that cannot be asked again is lost. The money stays
// set aside until the researcher says what the provider charged, and nothing
// else ends the search.
func TestLostSearchEndsWithEvidence(t *testing.T) {
	x := newSearching(t)
	out, e := x.ask("lost", "offline", "lost")
	must(t, e)
	if j := x.job("lost"); out.State != library.Unverified || j.Accepted != "" {
		t.Fatalf("a client token passed for an id of the provider: %+v %+v", out, j)
	}
	n := int64(3)
	for name, r := range map[string]jobs.Resolution{
		"failed":             {Outcome: "failed", Reason: "没有回来"},
		"stopped":            {Outcome: "stopped", Reason: "没有回来"},
		"succeeded":          {Outcome: "succeeded", Reason: "没有回来"},
		"only the cost":      {Outcome: "abandoned", AcceptUnknownCost: true, Reason: "没有回来"},
		"failed, cost open":  {Outcome: "failed", AcceptUnknownCost: true, Reason: "没有回来"},
		"no usage":           {Outcome: "succeeded", ProviderID: "p-1", ConfirmUsage: true, Reason: "账单"},
		"no provider":        {Outcome: "succeeded", Usage: &n, ConfirmUsage: true, Reason: "账单"},
		"not confirmed":      {Outcome: "succeeded", ProviderID: "p-1", Usage: &n, Reason: "账单"},
		"no reason":          {Outcome: "succeeded", ProviderID: "p-1", Usage: &n, ConfirmUsage: true},
		"risk, no reason":    {Outcome: "failed", AcceptRisk: true},
		"the client's token": paid(jobs.ID("lost"), 3),
	} {
		if e := x.s.Resolve(jobs.ID("lost"), r); e == nil {
			t.Fatalf("%s ended a search: %+v", name, x.job("lost"))
		}
	}
	if used, held := x.spent(); used != 0 || held != 3 {
		t.Fatal(used, held)
	}
	// The same search under another id would be paid for again.
	if _, e := x.ask("again", "offline", "lost"); !errors.Is(e, jobs.ErrUnverified) || x.requests("offline") != 1 {
		t.Fatal(e, x.requests("offline"))
	}
	if j, e := x.s.Searched("again"); j != nil || e != nil {
		t.Fatal("registered:", j, e)
	}
	if _, e := x.ask("different", "offline", "reply speed"); e != nil {
		t.Fatal("another search is held back:", e)
	}

	must(t, x.s.Resolve(jobs.ID("lost"), paid("p-1", 3)))
	j := x.job("lost")
	if j.CostState != "settled" || j.Cost != 3 || j.Accepted != "p-1" || len(j.Usage) != 1 {
		t.Fatalf("%+v", j)
	}
	if e := x.s.Resolve(jobs.ID("lost"), paid("p-1", 3)); !errors.Is(e, jobs.ErrConflict) {
		t.Fatal("settled twice:", e)
	}
	if used, held := x.spent(); used != 6 || held != 0 { // with the different one
		t.Fatal(used, held)
	}
	must(t, x.Reconcile(t.Context()))
	if out, e = x.ask("lost", "offline", "lost"); e != nil || out.State != "closed" || out.Record != nil {
		t.Fatal(out, e)
	}
	if out, e = x.ask("again", "offline", "lost"); e != nil || out.State != library.Unverified || x.requests("offline") != 3 {
		t.Fatal("a settled search holds back the next:", out, e, x.requests("offline"))
	}
}

// Several requests for the same may wait. Once one of them left, no other does.
func TestSearchNotSentTwice(t *testing.T) {
	x := newSearching(t)
	l := ledger{x.Bench, x.s}
	tasks := []library.Task{x.task("first", "one", "lost"), x.task("second", "one", "lost"), x.task("third", "one", "lost"), x.task("other", "one", "reply speed")}
	ids := []string{}
	for _, i := range []int{0, 1, 3} { // nothing left yet, so all of them may wait
		id, state, e := l.Register(t.Context(), tasks[i])
		if e != nil || state != library.Prepared {
			t.Fatal(state, e)
		}
		ids = append(ids, id)
	}
	release, e := l.Send(t.Context(), ids[0])
	if e != nil || release == nil {
		t.Fatal(e)
	}
	defer release()
	no := (*jobs.OpenSearch)(nil)
	if again, e := l.Send(t.Context(), ids[1]); again != nil || !errors.As(e, &no) || no.Job != ids[0] {
		t.Fatal("sent twice", e)
	}
	if j := x.job("second"); !j.NeverRan() || j.Cause == nil {
		t.Fatalf("%+v", j)
	}
	if _, _, e := l.Register(t.Context(), tasks[2]); !errors.As(e, &no) || no.Job != ids[0] {
		t.Fatal(e)
	}
	if j, e := x.s.Searched("third"); j != nil || e != nil {
		t.Fatal("registered", j, e)
	}
	also, e := l.Send(t.Context(), ids[2])
	if e != nil || also == nil {
		t.Fatal("another search is refused too", e)
	}
	also()
}

// Whoever accepts to pay twice may search again. What the first one cost stays
// open and set aside, and can still be settled.
func TestSearchAgainAtARisk(t *testing.T) {
	x := newSearching(t)
	_, e := x.ask("lost", "offline", "lost")
	must(t, e)
	must(t, x.s.Resolve(jobs.ID("lost"), jobs.Resolution{Outcome: "failed", AcceptRisk: true, Reason: "接受重复执行与重复付费的风险"}))
	if j := x.job("lost"); j.CostState != "unknown" {
		t.Fatalf("%+v", j)
	}
	if used, held := x.spent(); used != 0 || held != 3 {
		t.Fatal(used, held)
	}
	out, e := x.ask("again", "offline", "lost")
	if e != nil || out.Job != jobs.ID("again") || x.requests("offline") != 2 {
		t.Fatal(out, e, x.requests("offline"))
	}
	list, e := x.Searches(v86)
	must(t, e)
	states := map[string]string{}
	for _, v := range list {
		states[v.Job] = v.State
	}
	if len(states) != 2 || states[jobs.ID("lost")] != "closed" || states[jobs.ID("again")] != library.Unverified {
		t.Fatal(states)
	}
	late := paid("p-1", 3)
	late.Outcome = "failed"
	must(t, x.s.Resolve(jobs.ID("lost"), late))
	if j := x.job("lost"); j.CostState != "settled" || j.Cost != 3 {
		t.Fatalf("%+v", j)
	}
}

// halting is a database that keeps its caller waiting.
type halting struct {
	library.Searcher
	on, off chan struct{}
}

func (h halting) Lookup(ctx context.Context, token string) (string, library.Results, error) {
	h.on <- struct{}{}
	<-h.off
	return h.Searcher.Lookup(ctx, token)
}

// The researcher and the database say what became of a search, at once. The
// first decides, and the other finds it decided.
func TestOneEndOfASearch(t *testing.T) {
	t.Run("database first", func(t *testing.T) {
		x := newSearching(t)
		_, e := x.ask("lost", "one", "lost")
		must(t, e)
		h := halting{x.adapters["one"], make(chan struct{}), make(chan struct{})}
		x.adapters["one"] = h
		done := make(chan error, 1)
		go func() { done <- x.Reconcile(context.Background()) }()
		<-h.on
		e = x.s.Resolve(jobs.ID("lost"), paid("p-2", 7))
		close(h.off)
		must(t, <-done)
		j := x.job("lost")
		if !errors.Is(e, jobs.ErrConflict) || j.Receipt == nil || j.Cost != 3 || j.Resolution != nil {
			t.Fatalf("%v %+v", e, j)
		}
	})
	t.Run("researcher first", func(t *testing.T) {
		x := newSearching(t)
		_, e := x.ask("lost", "one", "lost")
		must(t, e)
		list, e := ledger{x.Bench, x.s}.pending()
		must(t, e)
		must(t, x.s.Resolve(jobs.ID("lost"), paid("p-2", 7)))
		for _, p := range list {
			out, e := x.Search().Reconcile(t.Context(), p.Pending)
			if e != nil || out.State != "closed" || out.Record != nil {
				t.Fatal(out, e)
			}
		}
		if j := x.job("lost"); len(list) != 1 || j.Cost != 7 || j.Receipt != nil {
			t.Fatalf("%d %+v", len(list), j)
		}
	})
	// Whoever sent it is gone, and the database is not there to be asked.
	t.Run("nobody left", func(t *testing.T) {
		x := newSearching(t)
		one := x.adapters["one"]
		x.adapters["one"] = interrupted{one}
		func() {
			defer func() { recover() }()
			x.ask("gone", "one", "reply speed")
		}()
		if j := x.job("gone"); j.Exec != "started" {
			t.Fatal(j.Exec)
		}
		must(t, x.s.Resolve(jobs.ID("gone"), paid("p-1", 0)))
		if j := x.job("gone"); j.CostState != "settled" || j.Cost != 0 {
			t.Fatalf("%+v", j)
		}
	})
}

// What is set aside is what the database asks, and a table that says something
// else is no consent to that.
func TestSearchAtTheDeclaredPrice(t *testing.T) {
	prices := func(x searching, price, limit int64, base int) {
		x.Helper()
		must(x.T, budget.Publish(x.s, budget.Config{Prices: map[string]int64{"local/search_library": price}, Studies: map[string]budget.Limits{v86.ID: {Cost: limit}}}, true, base))
	}
	t.Run("before", func(t *testing.T) {
		x := newSearching(t) // each request costs 3
		prices(x, 1, 1, 1)
		if out, e := x.ask("first", "one", "reply speed"); !errors.Is(e, jobs.ErrBudget) || x.requests("one") != 0 {
			t.Fatal(out, e, x.requests("one"))
		}
		if e := budget.Confirm(x.s, jobs.ID("first"), 3, true); !errors.Is(e, budget.ErrLimit) {
			t.Fatal(e)
		}
		prices(x, 1, 5, 2)
		must(t, budget.Confirm(x.s, jobs.ID("first"), 1, true))
		if _, e := x.ask("first", "one", "reply speed"); !errors.Is(e, jobs.ErrBudget) || x.requests("one") != 0 {
			t.Fatal("too little was accepted:", e)
		}
		must(t, budget.Confirm(x.s, jobs.ID("first"), 3, true))
		out, e := x.ask("first", "one", "reply speed")
		if used, held := x.spent(); e != nil || out.State != library.Finished || x.requests("one") != 1 || used != 3 || held != 0 {
			t.Fatal(out, e, x.requests("one"), used, held)
		}
	})
	// The price rises after the money was set aside and before anything left.
	t.Run("at the last moment", func(t *testing.T) {
		x := newSearching(t)
		prices(x, 3, 4, 1)
		l := ledger{x.Bench, x.s}
		job, state, e := l.Register(t.Context(), x.task("first", "one", "reply speed"))
		if e != nil || state != library.Prepared {
			t.Fatal(state, e)
		}
		prices(x, 9, 4, 2)
		if release, e := l.Send(t.Context(), job); release != nil || !errors.Is(e, jobs.ErrBudget) {
			t.Fatal(release != nil, e)
		}
		if j := x.job("first"); j.Exec != "registered" || j.Waiting != "budget_confirm" {
			t.Fatalf("nobody can go on with it: %+v", j)
		}
		if out, e := x.ask("first", "one", "reply speed"); !errors.Is(e, jobs.ErrBudget) || x.requests("one") != 0 {
			t.Fatal(out, e, x.requests("one"))
		}
		if used, held := x.spent(); used != 0 || held != 3 {
			t.Fatal(used, held)
		}
		must(t, budget.Confirm(x.s, jobs.ID("first"), 3, true))
		for range 2 {
			if out, e := x.ask("first", "one", "reply speed"); e != nil || out.State != library.Finished {
				t.Fatal(out, e)
			}
		}
		if used, held := x.spent(); x.requests("one") != 1 || used != 3 || held != 0 {
			t.Fatal(x.requests("one"), used, held)
		}
	})
	// The database itself asks for more than when the search was registered.
	t.Run("another declaration", func(t *testing.T) {
		x := newSearching(t)
		scripted := x.adapters["one"].(*library.Scripted)
		l := ledger{x.Bench, x.s}
		task := x.task("first", "one", "reply speed")
		job, state, e := l.Register(t.Context(), task)
		if e != nil || state != library.Prepared {
			t.Fatal(state, e)
		}
		scripted.About.Price = 4
		if release, e := l.Send(t.Context(), job); release != nil || !errors.Is(e, jobs.ErrBudget) {
			t.Fatal(release != nil, e)
		}
		if _, e := x.ask("first", "one", "reply speed"); !errors.Is(e, jobs.ErrBudget) || scripted.Requests() != 0 {
			t.Fatal(e, scripted.Requests())
		}
		must(t, budget.Confirm(x.s, job, 4, true))
		out, e := x.ask("first", "one", "reply speed")
		if used, held := x.spent(); e != nil || out.State != library.Finished || scripted.Requests() != 1 || used != 4 || held != 0 {
			t.Fatal(out, e, scripted.Requests(), used, held)
		}
	})
}

// task is what the search asks the ledger for, once the guard let it pass.
func (x searching) task(id, database, words string) library.Task {
	x.Helper()
	q := asking(id, database, words)
	q.Filters = map[string]string{} // as every search has them
	l := ledger{x.Bench, x.s}
	record, e := l.guard(v86, refs.Researcher(), id, q.Query)
	must(x.T, e)
	query, e := refs.Digest(q.Query.Query)
	must(x.T, e)
	filters, e := refs.Digest(q.Filters)
	must(x.T, e)
	return library.Task{RequestID: id, Study: v86, Library: database, QuerySHA256: query, FiltersSHA256: filters, Disciplines: []string{q.Discipline}, Egress: record}
}

// A process ends after the results are stored and before they are paid for. The
// same command settles that, without a core and without another request.
func TestSearchIsPaidLater(t *testing.T) {
	x := newSearching(t)
	cut, s := x.Search(), x.d.Jobs()
	s.Charge = func(*jobs.Job, string, int64) error { return errors.New("cut") }
	cut.Ledger = ledger{x.Bench, s}
	if _, e := cut.Run(t.Context(), v86, refs.Researcher(), asking("first", "one", "reply speed")); e == nil {
		t.Fatal("nothing was cut off")
	}
	if j := x.job("first"); j.Exec != "exited" || j.CostState != "unknown" {
		t.Fatalf("%+v", j)
	}
	list, e := x.Searches(v86)
	if e != nil || len(list) != 1 || list[0].State != "unsettled" || list[0].Record == nil {
		t.Fatalf("%+v %v", list, e)
	}
	next := openBench(t, t.TempDir(), x.work)
	out, e := next.Ask(t.Context(), v86, asking("first", "one", "reply speed"))
	if j := x.job("first"); e != nil || out.State != library.Finished || out.Record == nil || j.CostState != "settled" || j.Cost != 3 {
		t.Fatalf("%+v %v %+v", out, e, j)
	}
	if n := next.adapters["one"].(*library.Scripted).Requests(); n != 0 || x.requests("one") != 1 {
		t.Fatal(n, x.requests("one"))
	}
	if used, held := x.spent(); used != 3 || held != 0 {
		t.Fatal(used, held)
	}
}

// Recovery settles it by the receipt, also if nobody asks for that search again.
func TestSearchIsPaidByRecovery(t *testing.T) {
	x := newSearching(t)
	cut, s := x.Search(), x.d.Jobs()
	s.Charge = func(*jobs.Job, string, int64) error { return errors.New("cut") }
	cut.Ledger = ledger{x.Bench, s}
	if _, e := cut.Run(t.Context(), v86, refs.Researcher(), asking("first", "one", "reply speed")); e == nil {
		t.Fatal("nothing was cut off")
	}
	must(t, x.d.Jobs().Recover())
	if used, held := x.spent(); used != 3 || held != 0 || x.job("first").CostState != "settled" {
		t.Fatalf("%d %d %+v", used, held, x.job("first"))
	}
}

// Somebody gives up while the search waits for its turn.
func TestSearchCancelledInTheQueue(t *testing.T) {
	x := newSearching(t)
	hold := func(f func(ctx context.Context) error) error {
		held, free := make(chan struct{}), make(chan struct{})
		go x.s.Locked(func() error { close(held); <-free; return nil })
		<-held
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- f(ctx) }()
		time.Sleep(50 * time.Millisecond) // it waits for the lock by now
		cancel()
		close(free)
		return <-done
	}
	ask := func(ctx context.Context) error {
		_, e := x.Ask(ctx, v86, asking("first", "one", "reply speed"))
		return e
	}
	if e := hold(ask); !errors.Is(e, errNotSent) || x.requests("one") != 0 {
		t.Fatal(e, x.requests("one"))
	}
	if j, e := x.s.Searched("first"); j != nil || e != nil {
		t.Fatal("registered:", j, e)
	}
	l := ledger{x.Bench, x.s}
	job, _, e := l.Register(t.Context(), x.task("second", "one", "reply speed"))
	must(t, e)
	e = hold(func(ctx context.Context) error {
		release, e := l.Send(ctx, job)
		if release != nil {
			t.Error("sent")
		}
		return e
	})
	j := x.job("second")
	if !errors.Is(e, errNotSent) || !j.NeverRan() || j.Cause == nil || j.Cause.Kind != jobs.CauseStopped {
		t.Fatalf("%v %+v", e, j)
	}
	if used, held := x.spent(); used != 0 || held != 0 {
		t.Fatal(used, held)
	}
	if e := ask(t.Context()); e != nil || x.requests("one") != 1 {
		t.Fatal(e, x.requests("one"))
	}
}
