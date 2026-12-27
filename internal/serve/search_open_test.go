package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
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
	sum, e := budget.Status(x.s, v86, "")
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

// emptied loses its record just before it looks there.
type emptied struct {
	*library.Scripted
	lose func()
}

func (x emptied) Lookup(ctx context.Context, token string) (string, library.Results, error) {
	x.lose()
	return x.Scripted.Lookup(ctx, token)
}

// A database that has no trace of a search only says something about it if its
// record began before that search was sent, and is the one that was in use.
func TestOnlyItsOwnRecordTells(t *testing.T) {
	folder := func(x searching, id string) string { return filepath.Join(x.work, "library-scripts", id) }
	lookup := func(x searching, id string) {
		var a script
		raw, e := os.ReadFile(folder(x, id) + ".json")
		must(x.T, errors.Join(e, json.Unmarshal(raw, &a)))
		a.About.Lookup = true
		saveJSON(x.T, folder(x, id)+".json", a)
	}
	for name, c := range map[string]struct {
		database string
		change   func(searching)
		reopened bool
	}{
		"it could not be asked then": {"offline", func(x searching) { lookup(x, "offline") }, true},
		"its record is gone":         {"one", func(x searching) { must(x.T, os.Rename(folder(x, "one"), folder(x, "one")+"-old")) }, true},
		"gone while it is in use":    {"one", func(x searching) { must(x.T, os.RemoveAll(folder(x, "one"))) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			x := newSearching(t)
			_, e := x.ask("lost", c.database, "lost")
			must(t, e)
			before := x.requests(c.database)
			c.change(x)
			b := x.Bench
			if c.reopened {
				b = openBench(t, t.TempDir(), x.work)
			}
			must(t, b.Reconcile(t.Context()))
			must(t, b.Reconcile(t.Context()))
			if used, held := x.spent(); x.job("lost").Exec != "unverified" || used != 0 || held != 3 {
				t.Fatalf("%d %d %+v", used, held, x.job("lost"))
			}
			if out, e := b.Ask(t.Context(), v86, asking("again", c.database, "lost")); !errors.Is(e, jobs.ErrUnverified) {
				t.Fatal("it may be paid for twice:", out, e)
			}
			if n := b.adapters[c.database].(*library.Scripted).Requests(); before != 1 || c.reopened && n != 0 || !c.reopened && n != 1 {
				t.Fatal(before, n)
			}
			must(t, x.s.Resolve(jobs.ID("lost"), paid("p-1", 3)))
		})
	}
	t.Run("gone while it is asked", func(t *testing.T) {
		x := newSearching(t)
		_, e := x.ask("lost", "one", "lost")
		must(t, e)
		x.adapters["one"] = emptied{x.adapters["one"].(*library.Scripted), func() { must(t, os.RemoveAll(folder(x, "one"))) }}
		must(t, x.Reconcile(t.Context()))
		if used, held := x.spent(); x.job("lost").Exec != "unverified" || used != 0 || held != 3 {
			t.Fatalf("%d %d %+v", used, held, x.job("lost"))
		}
	})
	// The request arrived, and what it was told is not there any more. That is not
	// the same as a request that never came.
	for _, reopened := range []bool{false, true} {
		t.Run(fmt.Sprint("only its reply is gone, reopened ", reopened), func(t *testing.T) {
			x := newSearching(t)
			_, e := x.ask("lost", "one", "lost")
			must(t, e)
			if x.requests("one") != 1 {
				t.Fatal(x.requests("one"))
			}
			must(t, os.Remove(filepath.Join(folder(x, "one"), hashed([]byte(jobs.ID("lost")))+".json")))
			b := x.Bench
			if reopened {
				b = openBench(t, t.TempDir(), x.work)
			}
			must(t, b.Reconcile(t.Context()))
			if used, held := x.spent(); x.job("lost").Exec != "unverified" || used != 0 || held != 3 {
				t.Fatalf("%d %d %+v", used, held, x.job("lost"))
			}
			if out, e := b.Ask(t.Context(), v86, asking("again", "one", "lost")); !errors.Is(e, jobs.ErrUnverified) {
				t.Fatal("it may be paid for twice:", out, e)
			}
		})
	}
	// No name is not the same name.
	t.Run("without a name both times", func(t *testing.T) {
		x := newSearching(t)
		_, e := x.ask("lost", "offline", "lost")
		must(t, e)
		lookup(x, "offline")
		b := openBench(t, t.TempDir(), x.work)
		b.adapters["offline"] = emptied{b.adapters["offline"].(*library.Scripted), func() { must(t, os.RemoveAll(folder(x, "offline"))) }}
		must(t, b.Reconcile(t.Context()))
		if used, held := x.spent(); x.job("lost").Exec != "unverified" || used != 0 || held != 3 {
			t.Fatalf("%d %d %+v", used, held, x.job("lost"))
		}
	})
	// One that began to be asked later tells of what is sent from then on.
	t.Run("its own record", func(t *testing.T) {
		x := newSearching(t)
		lookup(x, "offline")
		x.Bench = openBench(t, t.TempDir(), x.work)
		one := x.adapters["offline"]
		x.adapters["offline"] = interrupted{one}
		func() {
			defer func() { recover() }()
			x.ask("gone", "offline", "reply speed")
		}()
		b := openBench(t, t.TempDir(), x.work)
		must(t, b.Reconcile(t.Context()))
		if used, held := x.spent(); used != 0 || held != 0 || x.job("gone").Exec != "abandoned" {
			t.Fatalf("%d %d %+v", used, held, x.job("gone"))
		}
		if out, e := b.Ask(t.Context(), v86, asking("again", "offline", "reply speed")); e != nil || out.State != library.Finished {
			t.Fatal(out, e)
		}
	})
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
	list, _, e := x.Searches(v86)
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
	// Somebody asks for it again while the database is being asked. The search was
	// called lost by then, and nobody can say that it is on its way.
	t.Run("asked again meanwhile", func(t *testing.T) {
		x := newSearching(t)
		_, e := x.ask("lost", "one", "lost")
		must(t, e)
		scripted := x.adapters["one"]
		h := halting{scripted, make(chan struct{}, 9), make(chan struct{})}
		x.adapters["one"] = h
		done := make(chan error, 1)
		go func() { done <- x.Reconcile(context.Background()) }()
		<-h.on
		out, e := x.ask("lost", "one", "lost")
		close(h.off)
		must(t, <-done)
		if e != nil || out.State != library.Unverified || out.Record != nil || len(h.on) != 0 || scripted.(*library.Scripted).Requests() != 1 {
			t.Fatal(out, e, len(h.on))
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
		must(x.T, budget.Publish(x.s, budget.Config{Prices: map[string]int64{"local/search_library": price}, Studies: map[string]budget.Limits{v86.Dir(): {Cost: limit}}}, true, base))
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
		for _, n := range []int64{0, 1, 4} {
			if e := budget.Confirm(x.s, jobs.ID("first"), n, true); !errors.Is(e, jobs.ErrConflict) {
				t.Fatal("this is not its price:", n, e)
			}
		}
		must(t, budget.Confirm(x.s, jobs.ID("first"), 3, true))
		out, e := x.ask("first", "one", "reply speed")
		if used, held := x.spent(); e != nil || out.State != library.Finished || x.requests("one") != 1 || used != 3 || held != 0 {
			t.Fatal(out, e, x.requests("one"), used, held)
		}
	})
	// The database asks for something else while the search waits. It is the same
	// search at another price, and an earlier word does not cover that.
	for name, c := range map[string]struct {
		price    int64
		limit    int64
		accepted bool // the first price
	}{
		"it asks for less by now":                {1, 1, false},
		"for less than was accepted":             {1, 9, true},
		"for more than was accepted":             {5, 9, true},
		"for more":                               {5, 9, false},
		"for nothing":                            {0, 9, false},
		"for nothing, and the first is accepted": {0, 9, true},
	} {
		t.Run(name, func(t *testing.T) {
			x := newSearching(t) // each request costs 3
			prices(x, 1, c.limit, 1)
			job := jobs.ID("first")
			if out, e := x.ask("first", "one", "reply speed"); !errors.Is(e, jobs.ErrBudget) {
				t.Fatal(out, e)
			}
			if c.accepted {
				must(t, budget.Confirm(x.s, job, 3, true))
			}
			scripted := x.adapters["one"].(*library.Scripted)
			scripted.About.Price = c.price
			for range 2 {
				if out, e := x.ask("first", "one", "reply speed"); !errors.Is(e, jobs.ErrBudget) || scripted.Requests() != 0 {
					t.Fatal("sent at a price that nobody accepted:", out, e)
				}
			}
			if j := x.job("first"); j.Exec != "registered" || j.Waiting != "budget_confirm" {
				t.Fatalf("%+v", j)
			}
			if n, ok := x.job("first").Asked(); !ok || n != c.price {
				t.Fatal("the search still has the old price:", n)
			}
			if e := budget.Confirm(x.s, job, 3, true); !errors.Is(e, jobs.ErrConflict) {
				t.Fatal("this is not its price any more:", e)
			}
			must(t, budget.Confirm(x.s, job, c.price, true))
			out, e := x.ask("first", "one", "reply speed")
			if used, held := x.spent(); e != nil || out.Job != job || out.State != library.Finished || scripted.Requests() != 1 || used != c.price || held != 0 {
				t.Fatal(out, e, scripted.Requests(), used, held)
			}
		})
	}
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
	}) // It asks for less, and the table says so too. Nobody agreed to that yet.
	for name, c := range map[string]struct {
		price, table int64
		confirmed    bool // the old price was accepted for this search
	}{
		"cheaper":                        {2, 2, false},
		"cheaper than what was accepted": {2, 2, true},
		"cheaper than in the table":      {2, 3, false},
		"free":                           {0, 0, false},
		"free, but not in the table":     {0, 3, true},
	} {
		t.Run(name, func(t *testing.T) {
			x := newSearching(t)
			first := int64(3)
			if c.confirmed {
				first = 1 // the table does not know the price, so it has to be accepted
			}
			prices(x, first, 9, 1)
			scripted := x.adapters["one"].(*library.Scripted)
			l := ledger{x.Bench, x.s}
			job, state, e := l.Register(t.Context(), x.task("first", "one", "reply speed"))
			if c.confirmed {
				if !errors.Is(e, jobs.ErrBudget) {
					t.Fatal(e)
				}
				must(t, budget.Confirm(x.s, jobs.ID("first"), 3, true))
				job, state, e = l.Register(t.Context(), x.task("first", "one", "reply speed"))
			}
			if e != nil || state != library.Prepared {
				t.Fatal(state, e)
			}
			scripted.About.Price = c.price
			prices(x, c.table, 9, 2)
			if release, e := l.Send(t.Context(), job); release != nil || !errors.Is(e, jobs.ErrBudget) {
				t.Fatal(release != nil, e)
			}
			for range 2 {
				if out, e := x.ask("first", "one", "reply speed"); !errors.Is(e, jobs.ErrBudget) || scripted.Requests() != 0 {
					t.Fatal("sent at a price that nobody accepted:", out, e)
				}
			}
			if e := budget.Confirm(x.s, job, 3, true); !errors.Is(e, jobs.ErrConflict) {
				t.Fatal("this is not its price any more:", e)
			}
			must(t, budget.Confirm(x.s, job, c.price, true))
			if _, held := x.spent(); held != c.price {
				t.Fatal(held)
			}
			out, e := x.ask("first", "one", "reply speed")
			if used, held := x.spent(); e != nil || out.State != library.Finished || scripted.Requests() != 1 || used != c.price || held != 0 {
				t.Fatal(out, e, scripted.Requests(), used, held)
			}
		})
	}
	// The answer says what it cost, and how often it was asked. The two may differ.
	for name, c := range map[string]struct {
		usage map[string]int64
		cost  int64 // below zero if nobody can tell
	}{
		"both alike":        {map[string]int64{"requests": 2, "cost": 6}, 6},
		"only the cost":     {map[string]int64{"cost": 2}, 2},
		"only the requests": {map[string]int64{"requests": 2}, 6},
		"costs nothing":     {map[string]int64{"requests": 1, "cost": 0}, -1},
		"costs more":        {map[string]int64{"requests": 1, "cost": 4}, -1},
		"no such number":    {map[string]int64{"requests": -1, "cost": 3}, -1},
		"no such cost":      {map[string]int64{"requests": 1, "cost": -3}, -1},
		"too many":          {map[string]int64{"requests": 1 << 62, "cost": 3}, -1},
		"neither":           {map[string]int64{"pages": 1}, -1},
	} {
		t.Run(name, func(t *testing.T) {
			x := newSearching(t)
			answers := x.adapters["one"].(*library.Scripted).Answers
			r := answers["reply speed"]
			r.Usage = c.usage
			answers["reply speed"] = r
			out, e := x.ask("first", "one", "reply speed")
			must(t, e)
			used, held := x.spent()
			if c.cost >= 0 {
				if out.State != library.Finished || used != c.cost || held != 0 {
					t.Fatal(out.State, used, held)
				}
				return
			}
			if out.State != library.Unsettled || out.Record == nil || used != 0 || held != 3 {
				t.Fatal(out.State, used, held)
			}
			must(t, x.Reconcile(t.Context()))
			if used, held = x.spent(); used != 0 || held != 3 {
				t.Fatal(used, held)
			}
			must(t, x.s.Resolve(jobs.ID("first"), paid("p-1", 5)))
			if used, held = x.spent(); used != 5 || held != 0 {
				t.Fatal(used, held)
			}
		})
	}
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
	list, _, e := x.Searches(v86)
	if e != nil || len(list) != 1 || list[0].State != "unsettled" || list[0].Record == nil {
		t.Fatalf("%+v %v", list, e)
	}
	// The receipt says what it cost, so nobody can say something else.
	for _, r := range []jobs.Resolution{paid("p-1", 0), paid("p-1", 4)} {
		if e := x.s.Resolve(jobs.ID("first"), r); !errors.Is(e, jobs.ErrConflict) {
			t.Fatal(*r.Usage, e)
		}
	}
	if e := x.s.Settle(jobs.ID("first"), "p-1", 0); !errors.Is(e, jobs.ErrConflict) {
		t.Fatal(e)
	}
	if e := x.s.Settle(jobs.ID("first"), "p-2", 3); !errors.Is(e, jobs.ErrConflict) {
		t.Fatal(e)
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
	must(t, x.d.Jobs().Recover())
	if used, held := x.spent(); used != 3 || held != 0 || x.job("first").CostState != "settled" {
		t.Fatalf("%d %d %+v", used, held, x.job("first"))
	}
}

// The researcher may also say what the receipt says.
func TestSearchIsPaidByHand(t *testing.T) {
	x := newSearching(t)
	cut, s := x.Search(), x.d.Jobs()
	s.Charge = func(*jobs.Job, string, int64) error { return errors.New("cut") }
	cut.Ledger = ledger{x.Bench, s}
	if _, e := cut.Run(t.Context(), v86, refs.Researcher(), asking("first", "one", "reply speed")); e == nil {
		t.Fatal("nothing was cut off")
	}
	must(t, x.s.Resolve(jobs.ID("first"), paid("p-1", 3)))
	must(t, x.s.Recover())
	if used, held := x.spent(); used != 3 || held != 0 {
		t.Fatal(used, held)
	}
}

// watched is a ledger that lets something happen right before a step.
type watched struct {
	ledger
	send   func()
	finish func() error
}

func (w watched) Send(ctx context.Context, job string) (func(), error) {
	if w.send != nil {
		w.send()
	}
	return w.ledger.Send(ctx, job)
}
func (w watched) Finish(job string, r library.Receipt) (string, error) {
	if w.finish != nil {
		if e := w.finish(); e != nil {
			return "", e
		}
	}
	return w.ledger.Finish(job, r)
}

func cost(t *testing.T, file string) {
	t.Helper()
	old, e := os.ReadFile(file)
	must(t, e)
	record := unpack[object](t, old)
	usage := maps.Clone(record["usage"].(object))
	for name, x := range usage {
		if _, number := x.(float64); number {
			usage[name] = 1
		}
	}
	must(t, os.WriteFile(file, raw(t, with(record, object{"usage": usage})), 0600))
}

// A process ends after it stored the results and before the job hears of them.
// Whoever asks for the same next settles that search by its results.
func TestStoredResultsComeFirst(t *testing.T) {
	stored := func(t *testing.T) searching {
		x := newSearching(t)
		cut := x.Search()
		cut.Ledger = watched{ledger: ledger{x.Bench, x.s}, finish: func() error { return errors.New("cut") }}
		if _, e := cut.Run(t.Context(), v86, refs.Researcher(), asking("first", "one", "reply speed")); e == nil {
			t.Fatal("nothing was cut off")
		}
		if j := x.job("first"); j.Exec != "started" || j.Receipt != nil || x.requests("one") != 1 {
			t.Fatalf("%+v", j)
		}
		return x
	}
	settled := func(x searching) {
		x.Helper()
		if j := x.job("first"); j.Receipt == nil || j.Accepted != "p-1" || j.CostState != "settled" || j.Cost != 3 || j.Resolution != nil {
			x.Fatalf("%+v", j)
		}
	}
	t.Run("another request", func(t *testing.T) {
		x := stored(t)
		next := openBench(t, t.TempDir(), x.work) // a command, and no core
		out, e := next.Ask(t.Context(), v86, asking("second", "one", "reply speed"))
		if e != nil || out.State != library.Finished || out.Job != jobs.ID("second") {
			t.Fatal(out, e)
		}
		settled(x)
		if used, held := x.spent(); used != 6 || held != 0 || next.adapters["one"].(*library.Scripted).Requests() != 1 {
			t.Fatal(used, held)
		}
	})
	// Results that are of another search, or were lost, say nothing about this one. It
	// stays open, whoever asks, and nothing is paid or written for it.
	for name, damage := range map[string]func(t *testing.T, x searching, file string){
		"the results of another search": func(t *testing.T, x searching, file string) {
			old, e := os.ReadFile(file)
			must(t, e)
			must(t, os.WriteFile(file, raw(t, with(unpack[object](t, old), object{"job": jobs.ID("another")})), 0600))
		},
		"those, in a study without a journal": func(t *testing.T, x searching, file string) {
			old, e := os.ReadFile(file)
			must(t, e)
			must(t, os.WriteFile(file, raw(t, with(unpack[object](t, old), object{"job": jobs.ID("another")})), 0600))
			must(t, os.RemoveAll(filepath.Join(x.work, "intents", v86.Dir())))
		},
		"another cost":     func(t *testing.T, x searching, file string) { cost(t, file) },
		"results are gone": func(t *testing.T, x searching, file string) { must(t, os.Remove(file)) },
	} {
		t.Run(name, func(t *testing.T) {
			x := stored(t)
			job := jobs.ID("first")
			file := filepath.Join(x.work, "library", v86.Dir(), "searches", job+".json")
			damage(t, x, file)
			used, held := x.spent()
			open := func(who string, e error) {
				t.Helper()
				if !errors.Is(e, refs.ErrDamaged) {
					t.Errorf("%s: %v", who, e)
				}
				j := x.job("first")
				if u, h := x.spent(); j.Exec != "started" || j.Receipt != nil || j.Accepted != "" || u != used || h != held || held == 0 || x.requests("one") != 1 {
					t.Errorf("%s: %+v %d %d", who, j, u, h)
				}
			}
			open("the core", x.Reconcile(t.Context()))
			root, e := os.OpenRoot(x.work)
			must(t, e)
			defer root.Close()
			open("the researcher", ResolveJob(root, x.s, job, paid("p-2", 7)))
			_, e = x.ask("first", "one", "reply speed")
			open("the same request", e)
			_, e = x.ask("second", "one", "reply speed")
			open("another request for the same", e)
			_, e = x.Library.SaveScreening(v86, refs.Researcher(), library.ScreeningRequest{Head: library.Head{RequestID: "s", ID: job}, Results: []library.Screened{{Result: 0, Decision: "include", Reason: "相关"}}})
			open("a screening", e)
			if _, e := os.Stat(filepath.Join(x.work, "library", v86.Dir(), "searches", job, "screening")); !os.IsNotExist(e) {
				t.Error("a screening was written")
			}
			list, left, e := x.Searches(v86)
			if e != nil || !slices.ContainsFunc(left, func(u unread) bool { return u.ID == job }) || slices.ContainsFunc(list, func(v SearchView) bool { return v.Record != nil }) {
				t.Errorf("%+v %+v %v", list, left, e)
			}
		})
	}
	t.Run("one that waited", func(t *testing.T) {
		x := newSearching(t)
		must(t, os.MkdirAll(x.work, 0700))
		if _, state, e := (ledger{x.Bench, x.s}).Register(t.Context(), x.task("second", "one", "reply speed")); e != nil || state != library.Prepared {
			t.Fatal(state, e)
		}
		cut := x.Search()
		cut.Ledger = watched{ledger: ledger{x.Bench, x.s}, finish: func() error { return errors.New("cut") }}
		if _, e := cut.Run(t.Context(), v86, refs.Researcher(), asking("first", "one", "reply speed")); e == nil {
			t.Fatal("nothing was cut off")
		}
		if out, e := x.ask("second", "one", "reply speed"); e != nil || out.State != library.Finished {
			t.Fatal(out, e)
		}
		settled(x)
	})
	t.Run("the researcher", func(t *testing.T) {
		x := stored(t)
		root, e := os.OpenRoot(x.work)
		must(t, e)
		defer root.Close()
		if e := ResolveJob(root, x.s, jobs.ID("first"), paid("p-2", 7)); !errors.Is(e, jobs.ErrConflict) {
			t.Fatal(e)
		}
		settled(x)
	})
	// The one who sent it still has it when the researcher speaks, and is gone before
	// that is written down. The results are stored by then.
	t.Run("the researcher, meanwhile", func(t *testing.T) {
		x := newSearching(t)
		root, e := os.OpenRoot(x.work)
		must(t, e)
		defer root.Close()
		held, free, said := make(chan struct{}), make(chan struct{}), make(chan error, 1)
		cut := x.Search()
		cut.Ledger = watched{ledger: ledger{x.Bench, x.s}, finish: func() error {
			go x.s.Locked(func() error { close(held); <-free; return nil })
			<-held
			go func() { said <- ResolveJob(root, x.s, jobs.ID("first"), paid("p-2", 7)) }()
			time.Sleep(100 * time.Millisecond) // it asked who has the search by now
			return errors.New("cut")
		}}
		if _, e := cut.Run(t.Context(), v86, refs.Researcher(), asking("first", "one", "reply speed")); e == nil {
			t.Fatal("nothing was cut off")
		}
		close(free)
		if e := <-said; !errors.Is(e, jobs.ErrConflict) {
			t.Errorf("%v %+v", e, x.job("first"))
		}
		if e := ResolveJob(root, x.s, jobs.ID("first"), paid("p-2", 7)); !errors.Is(e, jobs.ErrConflict) {
			t.Error(e)
		}
		settled(x)
		if used, held := x.spent(); used != 3 || held != 0 {
			t.Fatal(used, held)
		}
	})
	// Whoever restarts the core can still settle it if the record of what left is gone.
	t.Run("no record of what left", func(t *testing.T) {
		x := stored(t)
		bound, e := x.job("first").Search()
		must(t, e)
		must(t, os.Remove(filepath.Join(x.work, outgoingFile(bound.Egress))))
		must(t, x.Reconcile(t.Context()))
		settled(x)
	})
	t.Run("whoever sent it still has it", func(t *testing.T) {
		x := newSearching(t)
		other := openBench(t, t.TempDir(), x.work)
		mine := x.Search()
		mine.Ledger = watched{ledger: ledger{x.Bench, x.s}, finish: func() error {
			if out, e := other.Ask(t.Context(), v86, asking("second", "one", "reply speed")); !errors.Is(e, jobs.ErrUnverified) {
				t.Error(out, e)
			}
			must(t, other.Reconcile(t.Context()))
			if j := x.job("first"); j.Exec != "started" || j.Receipt != nil {
				t.Errorf("somebody else settled it: %+v", j)
			}
			return nil
		}}
		if out, e := mine.Run(t.Context(), v86, refs.Researcher(), asking("first", "one", "reply speed")); e != nil || out.State != library.Finished {
			t.Fatal(out, e)
		}
		settled(x)
	})
}

// Between the registration and the request something else happens to the search.
// The answer says what became of it.
func TestSearchIsNotSaidToBeSent(t *testing.T) {
	for name, c := range map[string]struct {
		send  func(x searching)
		state string
		want  error
	}{
		"stopped": {func(x searching) {
			must(x.T, x.s.Control(jobs.ID("first"), "stop"))
			must(x.T, x.s.Recover())
		}, library.NotRun, nil},
		"the price changed": {func(x searching) {
			scripted := x.adapters["one"].(*library.Scripted)
			scripted.About.Price = 4
			if _, e := (ledger{x.Bench, x.s}).Send(x.Context(), jobs.ID("first")); !errors.Is(e, jobs.ErrBudget) {
				x.Error(e)
			}
		}, "", jobs.ErrBudget},
		"another sent it": {func(x searching) {
			release, e := ledger{x.Bench, x.s}.Send(x.Context(), jobs.ID("first"))
			must(x.T, e)
			x.Cleanup(release)
		}, library.Sent, nil},
		"another has the answer": {func(x searching) {
			_, e := x.ask("first", "one", "reply speed")
			must(x.T, e)
		}, library.Finished, nil},
	} {
		t.Run(name, func(t *testing.T) {
			x := newSearching(t)
			s := x.Search()
			s.Ledger = watched{ledger: ledger{x.Bench, x.s}, send: func() { c.send(x) }}
			out, e := s.Run(t.Context(), v86, refs.Researcher(), asking("first", "one", "reply speed"))
			if !errors.Is(e, c.want) || e == nil && out.State != c.state || (out.Record != nil) != (c.state == library.Finished) {
				t.Fatal(out, e)
			}
			if n := x.requests("one"); (n == 1) != (c.state == library.Finished) {
				t.Fatal(n)
			}
		})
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

	// It gives up while the last checks run, and they find nothing wrong.
	job, _, e = l.Register(t.Context(), x.task("third", "one", "reply speed"))
	must(t, e)
	ctx, cancel := context.WithCancel(t.Context())
	release, e := x.s.SendSearch(ctx, job, func(j *jobs.Job) error {
		defer cancel()
		return l.ready(j)
	})
	if j = x.job("third"); release != nil || !errors.Is(e, context.Canceled) || !j.NeverRan() || j.Cause == nil || j.Cause.Kind != jobs.CauseStopped {
		t.Fatalf("%v %v %+v", release != nil, e, j)
	}
	if used, held := x.spent(); used != 3 || held != 0 || x.requests("one") != 1 {
		t.Fatal(used, held)
	}

	// It gives up while they run, and they find something wrong as well. Nobody is
	// asked to agree to a price for that.
	scripted := x.adapters["one"].(*library.Scripted)
	for name, change := range map[string]func(){
		"fourth": func() { scripted.About.Price = 4 },
		"fifth":  func() { scripted.About.Disciplines = nil },
	} {
		about := scripted.About
		job, _, e = l.Register(t.Context(), x.task(name, "one", "reply speed"))
		must(t, e)
		ctx, cancel := context.WithCancel(t.Context())
		release, e := x.s.SendSearch(ctx, job, func(j *jobs.Job) error {
			change()
			defer cancel()
			return l.ready(j)
		})
		if j = x.job(name); release != nil || !errors.Is(e, context.Canceled) || errors.Is(e, jobs.ErrBudget) || !j.NeverRan() || j.Waiting != "" || j.Cause == nil || j.Cause.Kind != jobs.CauseStopped {
			t.Errorf("%s: %v %v %+v", name, release != nil, e, j)
		}
		if used, held := x.spent(); used != 3 || held != 0 || x.requests("one") != 1 {
			t.Errorf("%s: %d %d", name, used, held)
		}
		scripted.About = about
	}
}

// One damaged record, or what was made of it, is named. The other searches are
// still there, and so is an open one with a damaged record.
func TestOneDamagedResult(t *testing.T) {
	for name, c := range map[string]struct{ file, text string }{
		"cut off":       {"searches/%s.json", `{"library":`},
		"nothing in it": {"searches/%s.json", "null"},
		"a part gone":   {"searches/%s.json", `{"library":"one","discipline":"","query":"reply speed","filters":null,"at":"2026-01-02T00:00:00Z","job":"j","not_obtained":[],"usage":null,"provider_request_id":""}`},
		"its screening": {"searches/%s/screening/v1.json", `[{"result":`},
		"no screening":  {"searches/%s/screening/v1.json", "null"},
		"no decision":   {"searches/%s/screening/v1.json", `[{"result":0,"reason":"相关"}]`},
		"unknown one":   {"searches/%s/screening/v1.json", `[{"result":0,"decision":"maybe","reason":"相关"}]`},
	} {
		t.Run(name, func(t *testing.T) {
			x := newSearching(t)
			bad, e := x.ask("bad", "one", "reply speed")
			must(t, e)
			good, e := x.ask("good", "offline", "reply speed")
			must(t, e)
			_, e = x.Library.SaveScreening(v86, refs.Researcher(), library.ScreeningRequest{Head: library.Head{RequestID: "screen", ID: bad.Job}, Results: []library.Screened{{Result: 0, Decision: "include", Reason: "相关"}}})
			must(t, e)
			must(t, os.WriteFile(filepath.Join(x.work, "library", v86.Dir(), fmt.Sprintf(c.file, bad.Job)), []byte(c.text), 0600))
			list, left, e := x.Searches(v86)
			if e != nil || len(list) != 1 || list[0].Job != good.Job || list[0].Record == nil {
				t.Fatalf("%+v %v", list, e)
			}
			if len(left) != 1 || left[0].ID != bad.Job || left[0].Code == "" || left[0].Message == "" {
				t.Fatalf("%+v", left)
			}

			// Its cost turns out to be open.
			j := x.job("bad")
			j.CostState = "unknown"
			saveJSON(t, filepath.Join(x.work, "jobs", j.ID, "job.json"), j)
			must(t, os.WriteFile(filepath.Join(x.work, "active", j.ID), raw(t, j), 0600))
			list, left, e = x.Searches(v86)
			if e != nil || len(list) != 2 || len(left) != 1 || list[1].Job != bad.Job || list[1].State != library.Unsettled || list[1].Record != nil {
				t.Fatalf("%+v %+v %v", list, left, e)
			}
		})
	}
}

// What was found and what was made of it are only shown if they are whole and belong
// to this search. Deciding about none of the results is a decision too.
func TestIncompleteResults(t *testing.T) {
	x := newSearching(t)
	files := map[string]string{}
	for _, id := range []string{"bad", "good"} {
		out, e := x.ask(id, map[string]string{"bad": "one", "good": "offline"}[id], "reply speed")
		must(t, e)
		files[id] = filepath.Join(x.work, "library", v86.Dir(), "searches", out.Job)
		_, e = x.Library.SaveScreening(v86, refs.Researcher(), library.ScreeningRequest{Head: library.Head{RequestID: "screen-" + id, ID: out.Job}, Results: []library.Screened{{Result: 0, Decision: "include", Reason: "合成理由"}}})
		must(t, e)
	}
	check := func(name string, whole bool) {
		t.Helper()
		list, left, e := x.Searches(v86)
		if e != nil || whole && (len(list) != 2 || len(left) != 0) || !whole && (len(list) != 1 || list[0].Job != filepath.Base(files["good"]) || len(left) != 1 || left[0].ID != filepath.Base(files["bad"]) || strings.Contains(left[0].Message, "合成")) {
			t.Errorf("%s: %d %+v %v", name, len(list), left, e)
		}
	}
	check("as written", true)
	// The journal tells of every change. Without it, only what a file holds can.
	must(t, os.RemoveAll(filepath.Join(x.work, "intents", v86.Dir())))
	record, screening := files["bad"]+".json", files["bad"]+"/screening/v1.json"
	good, e := os.ReadFile(record)
	must(t, e)
	members := unpack[object](t, good)
	for name := range members {
		one := maps.Clone(members)
		delete(one, name)
		must(t, os.WriteFile(record, raw(t, one), 0600))
		check("without "+name, false)
	}
	other, e := os.ReadFile(files["good"] + ".json")
	must(t, e)
	for name, text := range map[string][]byte{"with more": raw(t, with(members, object{"extra": 1})), "of another job": other} {
		must(t, os.WriteFile(record, text, 0600))
		check(name, false)
	}
	must(t, os.WriteFile(record, good, 0600))
	line := func(result any, decision, reason string) object {
		return object{"result": result, "decision": decision, "reason": reason}
	}
	one := line(0, "include", "合成理由")
	for name, c := range map[string]struct {
		list  any
		whole bool
	}{
		"one": {[]any{one}, true}, "none": {[]any{}, true}, "null": {nil, false}, "twice": {[]any{one, one}, false}, "beyond the last": {[]any{line(1, "include", "合成理由")}, false}, "before the first": {[]any{line(-1, "include", "合成理由")}, false},
		"no reason": {[]any{line(0, "include", " ")}, false}, "no decision": {[]any{line(0, "", "合成理由")}, false}, "no number": {[]any{line(nil, "include", "合成理由")}, false}, "with more": {[]any{with(one, object{"extra": 1})}, false}, "one is null": {[]any{nil}, false},
	} {
		must(t, os.WriteFile(screening, raw(t, c.list), 0600))
		check("screened: "+name, c.whole)
	}
}

// If nobody can read which searches are open, the finished ones are there and the
// list says that it may lack some.
func TestUnreadableJobs(t *testing.T) {
	x := newSearching(t)
	out, e := x.ask("done", "one", "reply speed")
	must(t, e)
	must(t, os.MkdirAll(filepath.Join(x.work, "active"), 0700))
	must(t, os.WriteFile(filepath.Join(x.work, "active", "job-damaged"), []byte("{"), 0600))
	list, left, e := x.Searches(v86)
	if e != nil || len(list) != 1 || list[0].Job != out.Job || len(left) != 1 || left[0].ID != "" || left[0].Message == "" {
		t.Fatalf("%+v %+v %v", list, left, e)
	}
}

// Before a search, the researcher hears which databases there are, what they ask
// and where the grant reaches. The word of the list is that of the search.
func TestDatabasesSayWhatIsGranted(t *testing.T) {
	work := t.TempDir()
	databases(t, work)
	b := openBench(t, t.TempDir(), work)
	granted := func(study refs.Study) map[string][]string {
		t.Helper()
		list, e := b.Databases(study)
		must(t, e)
		out := map[string][]string{}
		for _, d := range list {
			if d.Price != 3 || d.Lookup != (d.ID == "one") || !slices.Equal(d.Disciplines, []string{"psychology"}) {
				t.Errorf("%+v", d)
			}
			out[d.ID] = d.Allowed
		}
		return out
	}
	if got := granted(v86); !reflect.DeepEqual(got, map[string][]string{"one": {}, "offline": {}}) {
		t.Error(got)
	}
	if got := granted(refs.Study{ID: "v86"}); len(got) != 0 {
		t.Error("a real study is offered a script:", got)
	}
	s := b.d.Jobs()
	grant := func(version int, expires time.Time, id string) {
		object := raw(t, map[string]any{"study": v86, "run": nil, "libraries": []any{map[string]any{"id": id, "disciplines": []string{"psychology"}}}})
		must(t, policy.Publish(s, policy.Policy{Study: v86.ID, Synthetic: jobs.Synthetic, Grants: []policy.Grant{{ID: "search", Fingerprint: policy.Local(), Action: "search_library",
			Object: policy.Object{Study: v86.ID, Synthetic: jobs.Synthetic, Runless: object}, ExpiresAt: expires}}}, true, version))
	}
	grant(0, time.Now().Add(time.Hour), "one")
	if got := granted(v86); !reflect.DeepEqual(got, map[string][]string{"one": {"psychology"}, "offline": {}}) {
		t.Error(got)
	}
	if got := granted(refs.Study{ID: "other", Synthetic: true}); len(got["one"]) != 0 {
		t.Error("the grant of another study:", got)
	}
	_, e := b.Ask(t.Context(), v86, asking("no", "offline", "reply speed"))
	if !errors.Is(e, policy.ErrDenied) {
		t.Error(e)
	}
	grant(1, time.Now().Add(-time.Hour), "one")
	if got := granted(v86); len(got["one"]) != 0 {
		t.Error("a grant that is over:", got)
	}
}

// A search that waits for its price is in the list, with the price and with the
// request that goes on with it.
func TestListShowsWhatWaits(t *testing.T) {
	x := newSearching(t)
	must(t, budget.Publish(x.s, budget.Config{}, true, 1))
	if _, e := x.ask("first", "one", "reply speed"); !errors.Is(e, jobs.ErrBudget) {
		t.Fatal(e)
	}
	must(t, x.Reconcile(t.Context()))
	list, _, e := x.Searches(v86)
	if e != nil || len(list) != 1 || list[0].State != library.Prepared || list[0].Asks == nil || *list[0].Asks != 3 || list[0].RequestID != "first" || list[0].Query.Query != "reply speed" {
		t.Fatalf("%+v %v", list, e)
	}
	must(t, budget.Confirm(x.s, list[0].Job, 3, true))
	// Between the two steps nothing is asked any more, however often this is read.
	for range 2 {
		must(t, x.Reconcile(t.Context()))
		list, _, e = x.Searches(v86)
		if e != nil || len(list) != 1 || list[0].State != library.Prepared || list[0].Asks != nil || list[0].Agreed == nil || *list[0].Agreed != 3 || list[0].RequestID != "first" || list[0].Problem != "" || x.requests("one") != 0 {
			t.Fatalf("%+v %v", list, e)
		}
	}
	// What they agreed to cannot be read, so nobody may go on.
	file := filepath.Join(x.work, "budget", "confirmed", list[0].Job+".json")
	old, e := os.ReadFile(file)
	must(t, e)
	must(t, os.WriteFile(file, []byte("{"), 0600))
	if list, _, e = x.Searches(v86); e != nil || len(list) != 1 || list[0].Problem == "" || list[0].Asks != nil || list[0].Agreed != nil {
		t.Fatalf("%+v %v", list, e)
	}
	must(t, os.WriteFile(file, old, 0600))
	if _, e = x.ask("first", "one", "reply speed"); e != nil {
		t.Fatal(e)
	}
	if list, _, e = x.Searches(v86); e != nil || len(list) != 1 || list[0].State != library.Finished || list[0].Asks != nil || list[0].Agreed != nil || x.requests("one") != 1 {
		t.Fatalf("%+v %v", list, e)
	}
}
