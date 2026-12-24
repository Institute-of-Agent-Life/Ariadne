package night

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/clock"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// scene is a night at one minute with everything available and nothing started.
func scene(p Plan, minute int) State {
	needs, results := map[string]Needs{}, map[string]Result{}
	for _, i := range p.Items {
		needs[i.ID], results[i.ID] = Needs{Network: true}, made(p, i.ID, "queued")
	}
	return State{
		Phase: "active", Clock: clock.Reading{At: after(minute), Wall: after(minute), Trusted: true}, Results: results, Estimates: Estimates(p, nil),
		Host: Host{Workspace: true, Network: true, Limit: p.Concurrency.Max}, Needs: needs,
	}
}

// becomes gives an item a state. An item in any but the first states has
// started at the given minute.
func (s State) becomes(id, status string, minute int, cost Cost) {
	r := s.Results[id]
	r.Status, r.Cost, r.InFlight = status, cost, 0
	if minute >= 0 {
		r.Start = after(minute)
	}
	if status == "running" || status == "offline" {
		r.InFlight = 1
	}
	s.Results[id] = r
}

func decide(t *testing.T, p Plan, s State) (Decision, string) {
	t.Helper()
	d, e := Next(p, s)
	if e != nil {
		t.Fatal(e)
	}
	var out []string
	for _, c := range d.Items {
		out = append(out, strings.TrimSpace(c.Item+" "+c.Do+" "+c.Reason))
	}
	return d, strings.Join(out, ", ")
}

func TestNextWaitsAndStops(t *testing.T) {
	two := func(p *Plan) { p.Concurrency = Concurrency{2, 1} }
	for name, x := range map[string]struct {
		minute int
		change func(*Plan, *State)
		want   string
		record string
	}{
		"free":                    {0, nil, "a dispatch, b wait slot, c wait dependency_pending", ""},
		"two places":              {0, func(p *Plan, s *State) { s.Host.Limit = 2 }, "a dispatch, b dispatch, c wait dependency_pending", ""},
		"yielding to nobody":      {0, func(p *Plan, s *State) { s.Host.Limit = 0 }, "a wait slot, b wait slot, c wait dependency_pending", ""},
		"before the window":       {-1, nil, "a wait before_window, b wait before_window, c wait before_window", ""},
		"end of the window":       {540, nil, "a stop window_end, b stop window_end, c stop window_end", "plan window_end"},
		"workspace gone":          {1, func(p *Plan, s *State) { s.Host.Workspace = false }, "a stop workspace_offline, b stop workspace_offline, c stop workspace_offline", "plan workspace_offline"},
		"clock lost":              {1, func(p *Plan, s *State) { s.Clock.Lost = true }, "a stop clock_lost, b stop clock_lost, c stop clock_lost", ""},
		"clock derived":           {1, func(p *Plan, s *State) { s.Clock.Trusted = false }, "a dispatch, b wait slot, c wait dependency_pending", ""},
		"derived time is decided": {1, func(p *Plan, s *State) { s.Clock = clock.Reading{At: after(540), Wall: after(1)} }, "a stop window_end, b stop window_end, c stop window_end", "plan window_end"},
		"revoked":                 {1, func(p *Plan, s *State) { s.Phase = "revoked" }, "a stop revoked, b stop revoked, c stop revoked", "plan revoked"},
		"draft":                   {1, func(p *Plan, s *State) { s.Phase = "draft" }, "a stop draft, b stop draft, c stop draft", ""},
		"no network":              {1, func(p *Plan, s *State) { s.Host.Network = false; s.Needs["b"] = Needs{} }, "a wait network_offline, b dispatch, c wait network_offline", ""},
		"volume gone":             {1, func(p *Plan, s *State) { s.Needs["a"] = Needs{Volumes: []string{"disk"}} }, "a wait volume_offline, b dispatch, c wait dependency_pending", ""},
		"volume there": {1, func(p *Plan, s *State) {
			s.Needs["a"] = Needs{Volumes: []string{"disk"}}
			s.Host.Volumes = []string{"disk"}
		}, "a dispatch, b wait slot, c wait dependency_pending", ""},
		"channel without budget": {1, func(p *Plan, s *State) { s.Exhausted = []string{"model-a"} }, "a stop budget_exhausted, b stop budget_exhausted, c stop budget_exhausted", "channel budget_exhausted"},
		"decision needed": {1, func(p *Plan, s *State) {
			r := s.Results["a"]
			r.Status, r.Reasons, r.Waiting = "blocked", []string{"unknown_price"}, "unknown_price"
			s.Results["a"] = r
		}, "a stop needs_decision, b dispatch, c wait dependency_pending", "item needs_decision"},
		"one runs":           {1, func(p *Plan, s *State) { s.becomes("a", "running", 0, Cost{}) }, "a continue, b wait slot, c wait dependency_pending", ""},
		"one used its time":  {5, func(p *Plan, s *State) { s.becomes("a", "running", 0, Cost{}) }, "a stop budget_exhausted, b wait slot, c wait dependency_pending", "item budget_exhausted"},
		"one used its money": {1, func(p *Plan, s *State) { s.becomes("a", "running", 0, Cost{Settled: 9, Unknown: 1}) }, "a stop budget_exhausted, b wait slot, c wait dependency_pending", "item budget_exhausted"},
		"one is cut off":     {1, func(p *Plan, s *State) { s.becomes("a", "offline", 0, Cost{}) }, "a wait offline, b dispatch, c wait dependency_pending", "place offline"},
		"one stops, still working": {1, func(p *Plan, s *State) {
			s.becomes("a", "stopped", 0, Cost{Settled: 10})
			r := s.Results["a"]
			r.InFlight = 1
			s.Results["a"] = r
		}, "a stop budget_exhausted, b wait slot, c wait dependency_pending", "item budget_exhausted"},
		"one ended":           {5, func(p *Plan, s *State) { s.becomes("a", "no_hit", 0, Cost{Settled: 3}) }, "a done no_hit, b dispatch, c wait slot", ""},
		"one failed for good": {5, func(p *Plan, s *State) { s.becomes("a", "failed", 0, Cost{}); s.becomes("c", "blocked", -1, Cost{}) }, "a done failed, b dispatch, c stop blocked", ""},
	} {
		p := night(t, two, item("a"), item("b"), item("c", follows("a")))
		s := scene(p, x.minute)
		s.Host.Limit = 1
		if x.change != nil {
			x.change(&p, &s)
		}
		d, got := decide(t, p, s)
		if got != x.want {
			t.Errorf("%s: %s, want %s", name, got, x.want)
		}
		var record []string
		for _, r := range d.Record {
			record = append(record, r.Scope+" "+r.Reason)
		}
		if got := strings.Join(record, ", "); got != x.record {
			t.Errorf("%s: records %q, want %q", name, got, x.record)
		}
		// The same stop is not recorded again while it lasts.
		s.Stops = append(s.Stops, d.Record...)
		s.Clock.At = s.Clock.At.Add(time.Second)
		if again, _ := decide(t, p, s); x.minute != -1 && len(again.Record) != 0 {
			t.Errorf("%s: recorded again: %+v", name, again.Record)
		}
	}
}

func TestExitEndsTheNextStep(t *testing.T) {
	p := night(t, nil, item("a", func(i *Item) { i.Exit = []Exit{{"verified_claims", 1, 0}, {Kind: "tool_calls", Max: 2}} }))
	s := scene(p, 1)
	s.becomes("a", "running", 0, Cost{})
	r := s.Results["a"]
	for _, x := range []struct {
		calls, carried, hits int
		want                 string
	}{{1, 0, 0, "a continue"}, {2, 0, 0, "a finish tool_calls"}, {1, 1, 0, "a finish tool_calls"}, {0, 0, 1, "a finish verified_claims"}} {
		found := made(p, "a", []string{"no_hit", "evidence"}[x.hits])
		r.Calls, r.CarriedUse, r.Reads, r.Hits = x.calls, x.carried, found.Reads, found.Hits
		s.Results["a"] = r
		if _, got := decide(t, p, s); got != x.want {
			t.Errorf("%+v: %s", x, got)
		}
	}
}

func TestBudgetOfThePlan(t *testing.T) {
	total := func(max, reserve int64) func(*Plan) {
		return func(p *Plan) { p.Budget, p.Concurrency = Budget{max, reserve}, Concurrency{3, 1} }
	}
	for name, x := range map[string]struct {
		plan   Plan
		change func(*State)
		want   string
	}{
		"ordinary work keeps out of the reserve": {
			night(t, total(100, 200), item("a", takes(5, 81)), item("r", reserved, takes(5, 20))), nil,
			"a wait budget_exhausted, r dispatch",
		},
		"up to the reserve": {
			night(t, total(100, 200), item("a", takes(5, 80)), item("r", reserved, takes(5, 20))), nil,
			"a dispatch, r dispatch",
		},
		"everything under way counts": {
			night(t, total(100, 0), item("a", takes(5, 60)), item("b", takes(5, 60))), func(s *State) { s.becomes("a", "running", 0, Cost{Settled: 1}) },
			"a continue, b wait budget_exhausted",
		},
		"what was not used is free again": {
			night(t, total(100, 0), item("a", takes(5, 60)), item("b", takes(5, 60))), func(s *State) { s.becomes("a", "no_hit", 0, Cost{Settled: 1}) },
			"a done no_hit, b dispatch",
		},
		"unknown costs stay": {
			night(t, total(100, 0), item("a", takes(5, 60)), item("b", takes(5, 60))), func(s *State) { s.becomes("a", "failed", 0, Cost{Unknown: 41}) },
			"a done failed, b stop budget_exhausted",
		},
		"nothing that waits can be paid": {
			night(t, total(100, 0), item("a", takes(5, 60)), item("b", takes(5, 60), follows("a"))), func(s *State) { s.becomes("a", "running", 0, Cost{Settled: 41}) },
			"a continue, b stop budget_exhausted",
		},
		"the batch before counts": {
			night(t, total(100, 0), item("a", takes(5, 60))), func(s *State) { s.Earlier = Ledger{Settled: 20, Committed: 21, Ordinary: 41} },
			"a stop budget_exhausted",
		},
		"what a reserved item needs is reserved": {
			night(t, total(100, 200), item("a", takes(5, 10)), item("b", takes(5, 80)), item("r", reserved, follows("a"), takes(5, 10))),
			func(s *State) { s.becomes("b", "no_hit", 0, Cost{Settled: 80}) },
			"a dispatch, b done no_hit, r wait dependency_pending",
		},
		"the reserve opens when it is not needed": {
			night(t, total(100, 200), item("a", takes(5, 100)), item("r", reserved, takes(5, 20))), func(s *State) { s.becomes("r", "no_hit", 0, Cost{}) },
			"a dispatch, r done no_hit",
		},
	} {
		s := scene(x.plan, 1)
		if x.change != nil {
			x.change(&s)
		}
		if _, got := decide(t, x.plan, s); got != x.want {
			t.Errorf("%s: %s, want %s", name, got, x.want)
		}
	}
}

func TestTimeOfReservedItems(t *testing.T) {
	short := func(end int) func(*Plan) {
		return func(p *Plan) { p.Window.End, p.Budget = after(end), Budget{1000, 500} }
	}
	big := item("a", takes(10, 10), func(i *Item) { i.Must, i.ShakeCore = true, 3 })
	tight := night(t, short(14), big, item("r", reserved))
	if _, got := decide(t, tight, scene(tight, 0)); got != "a wait slot, r dispatch" {
		t.Errorf("no time left for the reserved item: %s", got)
	}
	enough := night(t, short(15), big, item("r", reserved))
	if _, got := decide(t, enough, scene(enough, 0)); got != "a dispatch, r wait slot" {
		t.Errorf("time enough: %s", got)
	}
	// A reserved item that is ruled out holds nobody back.
	s := scene(tight, 0)
	s.becomes("r", "blocked", -1, Cost{})
	if _, got := decide(t, tight, s); got != "a dispatch, r stop blocked" {
		t.Errorf("behind a blocked item: %s", got)
	}
}

func TestReserveMustPay(t *testing.T) {
	// Total 100 with a tenth kept back. The reserved item and what it needs
	// cost 10 each, which the reserve cannot pay.
	p := night(t, func(p *Plan) { p.Budget = Budget{100, 100} }, item("a", takes(5, 10)), item("b", takes(5, 90)), item("r", reserved, follows("a"), takes(5, 10)))
	g, e := ReserveGap(p, Estimates(p, nil))
	if e != nil || g == nil || g.Needed != 20 || g.Reserved != 10 || !slices.Equal(g.Items, []string{"a", "r"}) {
		t.Fatalf("%+v %v", g, e)
	}
	past := []Sample{{study, "counterexample", "model-a", time.Minute, 5}}
	if g, e = ReserveGap(p, Estimates(p, past)); e != nil || g != nil {
		t.Fatalf("with cheaper experience: %+v %v", g, e)
	}
	// An item that two reserved ones need counts once.
	p = night(t, func(p *Plan) { p.Budget = Budget{100, 300} }, item("a", takes(5, 10)), item("r", reserved, follows("a")), item("s", reserved, follows("a")))
	if g, e = ReserveGap(p, Estimates(p, nil)); e != nil || g != nil {
		t.Fatalf("%+v %v", g, e)
	}
	if b := (Budget{1<<50 + 7, 1}); b.ordinary() != (1<<50+7)/1000*999+((1<<50+7)%1000)*999/1000 || (Budget{101, 100}).ordinary() != 90 {
		t.Fatal("the ordinary part is rounded wrongly")
	}
}

func TestNextRefusesDamagedState(t *testing.T) {
	p := night(t, nil, item("a"), item("b"))
	for name, change := range map[string]func(*State){
		"lost result":     func(s *State) { delete(s.Results, "b") },
		"other batch":     func(s *State) { r := s.Results["b"]; r.Batch = "np-0123456789abcdef@2"; s.Results["b"] = r },
		"lost estimate":   func(s *State) { delete(s.Estimates, "b") },
		"unknown needs":   func(s *State) { delete(s.Needs, "b") },
		"unknown phase":   func(s *State) { s.Phase = "" },
		"no clock":        func(s *State) { s.Clock = clock.Reading{} },
		"negative ledger": func(s *State) { s.Earlier.Settled = -1 },
	} {
		s := scene(p, 1)
		change(&s)
		if d, e := Next(p, s); !errors.Is(e, ErrState) {
			t.Errorf("%s: %+v %v", name, d, e)
		}
	}
	// A state that says nothing about the computer starts nothing.
	s := scene(p, 1)
	s.Host = Host{}
	if d, got := decide(t, p, s); len(d.Dispatch) != 0 {
		t.Errorf("%s", got)
	}
}

// What a preview shows and what the core then does come from the same choice.
func TestForecastIsWhatHappens(t *testing.T) {
	for _, name := range []string{"t09", "alternative", "priority", "abcd", "reserve", "v284", "claims"} {
		p := planOf(t, name)
		f := forecast(t, p)
		s := scene(p, 0)
		var order []string
		for now := start; now.Before(p.Window.End); now = now.Add(time.Minute) {
			for id, r := range s.Results {
				if i, _ := p.item(id); r.Status == "running" && !now.Before(r.Start.Add(time.Duration(i.Budget.MaxMinutes)*time.Minute)) {
					s.becomes(id, "no_hit", -1, Cost{Settled: i.Budget.MaxMicros})
				}
			}
			s.Clock.At = now
			d, _ := decide(t, p, s)
			for _, id := range d.Dispatch {
				if !f.Start[id].Equal(now) {
					t.Errorf("%s: %s starts at %s, forecast %s", name, id, stamp(now), stamp(f.Start[id]))
				}
				order = append(order, id)
				s.becomes(id, "running", int(now.Sub(start)/time.Minute), Cost{})
			}
		}
		if !slices.Equal(order, f.Order) {
			t.Errorf("%s: %v, forecast %v", name, order, f.Order)
		}
	}
}

func TestHardDeadlinesFirst(t *testing.T) {
	dues := func(list ...Deadline) func(*Plan) { return func(p *Plan) { p.Deadlines = list } }
	hard := func(id string, m int) Deadline { return Deadline{id, "submission", true, after(m)} }
	soft := func(id string, m int) Deadline { return Deadline{id, "meeting", false, after(m)} }
	p := night(t, dues(soft("s", 3), hard("h", 10), hard("d", 3)),
		item("A", takes(2, 10)), item("S", takes(1, 10), follows("A"), due("s")), item("H", takes(1, 10), follows("A"), due("h")), item("D", takes(2, 10), due("d")))
	f := forecast(t, p)
	if f.Order[0] != "D" || len(Broken(Dues(p, f, Fresh(p)))) != 0 {
		t.Fatalf("%v %+v", f.Order, Dues(p, f, Fresh(p)))
	}
	late := map[string]time.Duration{}
	for _, d := range Dues(p, f, Fresh(p)) {
		late[d.Deadline.ID] = d.By()
	}
	if late["s"] != 3*time.Minute || late["h"] != 0 {
		t.Fatalf("%v", late)
	}
	// What ends after the window is not delivered, even if its deadline is later.
	q := night(t, dues(hard("d", 700)), item("A", takes(600, 10), due("d")))
	if d := Dues(q, forecast(t, q), nil)[0]; !slices.Equal(d.Unfinished, []string{"A"}) || len(d.Met) != 0 {
		t.Fatalf("%+v", d)
	}
	// Time for review and repair moves the latest start forward.
	q = p
	q.ReviewMinutes, q.RemedyMinutes = 1, 2
	g := forecast(t, q)
	if d := f.Latest["H"].All.Sub(g.Latest["H"].All); d != 3*time.Minute {
		t.Fatalf("moved by %v", d)
	}
}

func TestSixRules(t *testing.T) {
	soon := func(p *Plan) {
		p.Deadlines = []Deadline{{"h", "submission", true, after(60)}, {"m", "meeting", false, after(30)}}
	}
	set := func(must bool, shake, value int64) func(*Item) {
		return func(i *Item) { i.Must, i.ShakeCore, i.Value = must, shake, value }
	}
	for rule, x := range map[int][2]Item{
		1: {item("z", set(false, 0, 0), due("h")), item("a", set(true, 9, 9), due("m"))},
		2: {item("z", set(true, 0, 0)), item("a", set(false, 9, 9), due("m"))},
		3: {item("z", set(false, 1, 0)), item("a", set(false, 0, 9), due("m"))},
		4: {item("z", set(false, 0, 1)), item("a", set(false, 0, 0), due("m"))},
		5: {item("z", set(false, 0, 0), due("m")), item("a", set(false, 0, 0))},
		6: {item("a", set(false, 0, 0)), item("b", set(false, 0, 0))},
	} {
		for _, items := range [][]Item{{x[0], x[1]}, {x[1], x[0]}} {
			f := forecast(t, night(t, soon, items...))
			if f.Order[0] != x[0].ID || f.Priority[x[0].ID].Rule != rule || f.Priority[x[0].ID].Over != x[1].ID {
				t.Errorf("rule %d: %v %+v", rule, f.Order, f.Priority[x[0].ID])
			}
		}
	}
	// The whole priority of a dependent passes to what it needs, over two steps.
	f := forecast(t, night(t, nil, item("a", set(false, 1, 5)), item("y", set(false, 0, 0)), item("z", set(false, 0, 0), follows("y")), item("zz", set(false, 2, 0), follows("z"))))
	if got := strings.Join(f.Order, " "); got != "y z zz a" {
		t.Errorf("order %s", got)
	}
}

func TestExperienceSetsTheTime(t *testing.T) {
	past := []Sample{}
	for n := 1; n <= 10; n++ {
		past = append(past, Sample{study, "counterexample", "model-a", time.Duration(n) * time.Minute, int64(n)})
	}
	other := refs.Study{ID: study.ID}
	past = append(past, Sample{other, "counterexample", "model-a", time.Hour, 99}, Sample{study, "check", "model-a", time.Hour, 99}, Sample{study, "counterexample", "model-b", time.Hour, 99})
	for risk, want := range map[string]int{"low": 9, "medium": 8, "high": 5} {
		p := night(t, func(p *Plan) { p.Risk = risk }, item("a"), item("b", func(i *Item) { i.Kind = "explore" }))
		est := Estimates(p, past)
		if a := est["a"]; a.Duration != time.Duration(want)*time.Minute || a.Micros != int64(want) || a.Spread != 5*time.Minute || a.Samples != 10 {
			t.Errorf("%s: %+v", risk, a)
		}
		if b := est["b"]; b.Duration != 5*time.Minute || b.Micros != 10 || b.Samples != 0 {
			t.Errorf("without experience: %+v", b)
		}
	}
	// A running item needs what is left, and at least one minute.
	p := night(t, nil, item("a"), item("b"))
	for minute, want := range map[int]int{2: 5, 5: 6, 30: 31} {
		s := scene(p, minute)
		s.becomes("a", "running", 0, Cost{})
		f, e := Predict(p, s.Estimates, s.Results, Ledger{}, after(minute))
		if e != nil || !f.Start["b"].Equal(after(want)) || !slices.Equal(f.Order, []string{"b"}) {
			t.Errorf("at %d: b starts at %s, %v", minute, stamp(f.Start["b"]), e)
		}
	}
}

func TestYieldToTheResearcher(t *testing.T) {
	c := Concurrency{3, 1}
	for _, x := range []struct {
		yielding bool
		idle     int64
		want     int
	}{{false, 59, 1}, {false, 60, 3}, {false, 300, 3}, {true, 60, 1}, {true, 300, 1}, {true, 301, 3}, {true, -1, 1}, {false, -1, 3}} {
		if got, _ := Limit(c, x.yielding, x.idle); got != x.want {
			t.Errorf("%+v gives %d", x, got)
		}
	}
}

func TestConflictKeepsThePlan(t *testing.T) {
	a, b := planOf(t, "t09"), planOf(t, "alternative")
	est := Estimates(b, nil)
	compare := func(b Plan) (Conflict, error) { return proposed(a, b, est, a.Window.Start) }
	change := func(f func(*Plan)) Plan {
		p := planOf(t, "alternative")
		f(&p)
		return p
	}
	for name, p := range map[string]Plan{
		"nothing new":       change(func(p *Plan) { p.Items = p.Items[:3] }),
		"a changed item":    change(func(p *Plan) { p.Items[0].Goal = "x" }),
		"another budget":    change(func(p *Plan) { p.Budget.MaxMicros++ }),
		"a later version":   change(func(p *Plan) { p.Version++ }),
		"the real study":    change(func(p *Plan) { p.Study.Synthetic = false }),
		"an item exchanged": change(func(p *Plan) { p.Items[1].ID = "i9" }),
	} {
		if c, e := compare(p); !errors.Is(e, ErrState) {
			t.Errorf("%s: %+v %v", name, c, e)
		}
	}
	harmless := change(func(p *Plan) {
		for n := range p.Items {
			if p.Items[n].ID == "lead" {
				x := &p.Items[n]
				x.Budget.MaxMinutes, x.Must, x.ShakeCore, x.Value, x.DeliverBy = 1, false, 0, 0, nil
			}
		}
	})
	est = Estimates(harmless, nil)
	if c, e := compare(harmless); e != nil || c.Decide() {
		t.Errorf("an item that delays nothing asks for a decision: %+v %v", c.B.Dues, e)
	}
}

// Cheap common steps go first only where no hard deadline pays for it.
func TestReviewTimeIsNotTakenSilently(t *testing.T) {
	due10 := func(review, remedy int64) func(*Plan) {
		return func(p *Plan) {
			p.Deadlines, p.ReviewMinutes, p.RemedyMinutes = []Deadline{{"d", "submission", true, after(10)}}, review, remedy
		}
	}
	p, bare := night(t, due10(1, 2), item("a", takes(5, 10), due("d"))), night(t, due10(0, 0), item("a", takes(5, 10), due("d")))
	for _, x := range []struct {
		plan             Plan
		ends             int
		met, short, late int // the last two in minutes
	}{{p, 6, 1, 0, 0}, {p, 7, 1, 0, 0}, {p, 8, 1, 1, 0}, {p, 10, 1, 3, 0}, {p, 11, 0, 0, 1}, {bare, 10, 1, 0, 0}} {
		d := Dues(x.plan, Forecast{Finish: map[string]time.Time{"a": after(x.ends)}}, nil)[0]
		short := 0
		for _, s := range d.Short {
			short += int(s.By / time.Minute)
		}
		if len(d.Met) != x.met || short != x.short || d.By() != time.Duration(x.late)*time.Minute || (len(d.Short) == 0) != (x.short == 0) {
			t.Errorf("ends at %d: %+v", x.ends, d)
		}
	}

	// The deadline is kept with a new item too, but not the time before it.
	q := night(t, due10(1, 2), item("a", takes(5, 10), due("d")), item("more", takes(4, 10), due("d")))
	q.Version = 2
	c, e := proposed(p, q, Estimates(q, nil), start)
	if e != nil || c.Decide() || len(c.A.Dues[0].Short) != 0 || !slices.Equal(c.B.Dues[0].Short, []Delay{{"more", 2 * time.Minute}}) {
		t.Fatalf("%+v %v", c, e)
	}
}

func TestCommonStepsHurtNoHardDeadline(t *testing.T) {
	build := func(limit int, extra ...Item) Plan {
		items := append([]Item{item("big", takes(10, 50), due("h")), item("cheap", takes(10, 1), func(i *Item) { i.Must = true })}, extra...)
		return night(t, func(p *Plan) {
			p.Deadlines = []Deadline{{"h", "submission", true, after(limit)}}
			p.Version = 1 + len(extra)
		}, items...)
	}
	for limit, want := range map[int]string{20: "cheap", 19: ""} {
		a, b := build(limit), build(limit, item("new", takes(10, 50)))
		c, e := proposed(a, b, Estimates(b, nil), start)
		if e != nil || strings.Join(c.Common, " ") != want {
			t.Errorf("deadline after %d minutes: %v %v", limit, c.Common, e)
		}
	}
}

func TestPostponing(t *testing.T) {
	p := night(t, func(p *Plan) {
		p.Deadlines = []Deadline{{"h", "submission", true, after(12)}, {"m", "meeting", false, after(500)}}
	}, item("a", due("h")), item("b", due("m")), item("c"))
	got, e := Postponed(p, Estimates(p, nil), Fresh(p), Ledger{}, start)
	if e != nil {
		t.Fatal(e)
	}
	if s := fmt.Sprint(got); s != "map[a:[{h 3m0s false}] b:[] c:[]]" {
		t.Errorf("%s", s)
	}
}

func TestReminders(t *testing.T) {
	build := func(minute, takesMinutes int) Situation {
		p := night(t, func(p *Plan) { p.Deadlines = []Deadline{{"h", "submission", true, after(minute)}} }, item("first", takes(30, 10)), item("a", follows("first"), due("h")))
		est := Estimates(p, nil)
		x := est["a"]
		x.Duration = time.Duration(takesMinutes) * time.Minute
		est["a"] = x
		return Situation{p, est, Fresh(p), Ledger{}, start}
	}
	base := build(60, 5)
	behind := build(60, 5)
	behind.Now = after(56)
	r := behind.Results["first"]
	r.Status, r.Start, r.InFlight = "running", start, 1
	behind.Results["first"] = r
	for name, x := range map[string]struct {
		after Situation
		want  string
	}{
		"nothing changed":   {build(60, 5), ""},
		"more time":         {build(90, 5), ""},
		"deadline earlier":  {build(50, 5), "first deadline, a deadline"},
		"takes longer":      {build(60, 9), "first estimate, a estimate"},
		"later, but longer": {build(65, 20), "first estimate, a estimate"},
		"both":              {build(50, 9), "first deadline estimate, a deadline estimate"},
		"progress behind":   {behind, "a progress"},
	} {
		list, e := Reminders(base, x.after)
		if e != nil {
			t.Fatal(e)
		}
		var out []string
		for _, m := range list {
			out = append(out, m.Item+" "+strings.Join(m.Why, " "))
		}
		if got := strings.Join(out, ", "); got != x.want {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
	}
}
