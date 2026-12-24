package night

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func flight(job string, minute int) Call {
	return Call{Job: job, Role: "model_turn", Exec: "started", Start: after(minute)}
}

func broken(minute int) Call {
	c := call("note")
	c.Job, c.Outcome, c.Error, c.Start, c.End = "job-broken", "failed", "合成", after(minute), after(minute)
	return c
}

func priced(micros int64, limit int) func(*Plan) {
	return func(p *Plan) { p.Budget, p.Concurrency = Budget{micros, 0}, Concurrency{limit, 1} }
}

func TestNothingFollowsTheReport(t *testing.T) {
	p := night(t, nil, item("a"))
	read := call("describe_run", run("base"))
	for want, a := range map[string]Activity{
		"a finish report": {Start: start, Calls: []Call{read, flight("t", 1)}, Report: says("no_hit")},
		"a finish closed": {Start: start, Calls: []Call{read, flight("t", 1)}, Closed: true},
		"a continue":      {Start: start, Calls: []Call{read, flight("t", 1)}},
	} {
		r, _, got := begin(p, map[string]Activity{"a": a}).at(t, after(2))
		if r["a"].Status != "running" || got != want {
			t.Errorf("%s: %s, want %s", r["a"].Status, got, want)
		}
	}
}

func TestLastFailureIsNotedWhoeverEndedTheItem(t *testing.T) {
	i := item("a", both, func(i *Item) { i.Exit = []Exit{{Kind: "tool_calls", Max: 2}} })
	for name, x := range map[string]struct {
		first Call
		want  string
	}{
		"with a hit":    {call("describe_run", run("other")), "evidence call_failed no_report"},
		"without a hit": {call("describe_run", run("base")), "failed"},
	} {
		r := one(t, i, Activity{Start: start, Calls: []Call{x.first, broken(1)}}, facts(nil), Scene{})
		if got := strings.Join(append([]string{r.Status}, r.Flags...), " "); got != x.want {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
		if r.Failure == nil || *r.Failure != (Failure{"job-broken", "note", "合成"}) {
			t.Errorf("%s: the failure is gone: %+v", name, r.Failure)
		}
	}
}

func TestTimeAloneGivesNoClass(t *testing.T) {
	timed := item("a", func(i *Item) { i.Exit = []Exit{{Kind: "minutes", Max: 3}} })
	read := []Call{call("describe_run", run("base"))}
	for name, x := range map[string]struct {
		a         Activity
		exhausted []string
		want      string
	}{
		"own money gone":       {Activity{Cost: Cost{Settled: 10}}, nil, "stopped budget_exhausted"},
		"waits for a decision": {Activity{Waiting: "unknown_price"}, nil, "blocked unknown_price"},
		"channel without any":  {Activity{}, []string{"model-a"}, "stopped budget_exhausted"},
	} {
		x.a.Start, x.a.Calls = start, read
		r := begin(night(t, nil, timed), map[string]Activity{"a": x.a})
		r.exhausted = x.exhausted
		for _, minute := range []int{1, 3, 5, 60} {
			results, _, _ := r.at(t, after(minute))
			if got := results["a"].Status + " " + results["a"].reason(); got != x.want {
				t.Errorf("%s, after %d minutes: %s, want %s", name, minute, got, x.want)
			}
		}
		if len(r.stops) != 1 {
			t.Errorf("%s: recorded %s", name, r.records())
		}
	}
}

func TestWaitingItemIsLeftForTheMorning(t *testing.T) {
	for name, x := range map[string]struct {
		cost   Cost
		flying bool
		want   string
	}{
		"nothing spent":   {Cost{}, false, "a stop needs_decision, b dispatch"},
		"something spent": {Cost{Settled: 1}, false, "a stop needs_decision, b stop budget_exhausted"},
		"unknown cost":    {Cost{Unknown: 1}, false, "a stop needs_decision, b stop budget_exhausted"},
		"work under way":  {Cost{Committed: 1}, true, "a stop needs_decision, b wait budget_exhausted"},
	} {
		a := Activity{Start: start, Waiting: "unknown_price", Cost: x.cost, Calls: []Call{call("note")}}
		if x.flying {
			a.Calls = append(a.Calls, flight("t", 1))
		}
		r := begin(night(t, priced(10, 1), item("a"), item("b")), map[string]Activity{"a": a})
		for n := range 3 {
			_, _, got := r.at(t, after(1).Add(time.Duration(n)*time.Second))
			if got != x.want {
				t.Errorf("%s, round %d: %s, want %s", name, n, got, x.want)
			}
		}
	}
	// What is still under way is on record with the stop.
	busy := begin(night(t, nil, item("a")), map[string]Activity{"a": {Start: start, Waiting: "unknown_price", Calls: []Call{flight("t", 1)}}})
	busy.at(t, after(2))
	if x := busy.stops[0]; strings.Join(x.InFlight, " ") != "a" || len(x.Pending) != 0 {
		t.Errorf("recorded %+v", x)
	}
	// The question was answered in the same night. The item goes on with the next version.
	a := Activity{Start: start, Waiting: "unknown_price", Calls: []Call{call("note")}}
	r := begin(night(t, nil, item("a"), item("b", follows("a"))), map[string]Activity{"a": a, "b": {}})
	r.at(t, after(1))
	a.Waiting = ""
	r.work["a"] = a
	results, _, got := r.at(t, after(2))
	if got != "a stop needs_decision, b stop dependency_pending" || results["a"].Status != "stopped" {
		t.Errorf("answered since: %s, %+v", got, results["a"].Status)
	}
	// The same for one that never started.
	r = begin(night(t, nil, item("a")), map[string]Activity{"a": {Waiting: "unknown_price"}})
	r.at(t, after(1))
	r.work["a"] = Activity{}
	if _, d, got := r.at(t, after(2)); got != "a stop needs_decision" || len(d.Dispatch) != 0 {
		t.Errorf("answered before it started: %s", got)
	}
}

func TestChannelComesBackThroughTheBoard(t *testing.T) {
	on := func(channel string) func(*Item) { return func(i *Item) { i.Channel = channel } }
	p := night(t, priced(1000, 1), item("a", on("model-a"), func(i *Item) { i.Must = true }), item("b", on("model-b")), item("c", on("model-b")))
	r := begin(p, map[string]Activity{"a": {Start: start, Calls: []Call{call("note")}}})
	r.exhausted = []string{"model-a"}
	say := func(minute int, want string) {
		t.Helper()
		if _, _, got := r.at(t, after(minute)); got != want {
			t.Errorf("minute %d: %s, want %s", minute, got, want)
		}
	}
	say(1, "a stop budget_exhausted, b dispatch, c wait slot")
	r.work["b"] = Activity{Start: after(1), Calls: []Call{flight("b", 1)}}
	r.exhausted = nil
	say(2, "a wait slot, b continue, c wait slot")
	r.work["b"] = Activity{Start: after(1), Closed: true, Calls: []Call{call("note")}}
	say(3, "a continue, b done insufficient, c wait slot")
	// Until it takes a step nothing says that it runs, so it is asked for again.
	say(3, "a continue, b done insufficient, c wait slot")
	next := call("note")
	next.Start, next.End = after(4), after(4)
	r.work["a"] = Activity{Start: start, Calls: []Call{call("note"), next}}
	say(4, "a continue, b done insufficient, c wait slot")
	if results, _, _ := r.at(t, after(4)); results["a"].Status != "running" {
		t.Errorf("it went on, and is %s", results["a"].Status)
	}
	r.exhausted = []string{"model-a"}
	say(5, "a stop budget_exhausted, b done insufficient, c dispatch")
	if got := r.records(); got != "channel model-a budget_exhausted, channel model-a budget_exhausted" {
		t.Errorf("recorded %s", got)
	}

	// Somebody else has used the money in the meantime.
	p = night(t, priced(15, 1), item("a", on("model-a")), item("b", on("model-b")))
	r = begin(p, map[string]Activity{"a": {Start: start, Calls: []Call{call("note")}, Cost: Cost{Settled: 1}}})
	r.exhausted = []string{"model-a"}
	say(1, "a stop budget_exhausted, b dispatch")
	r.work["b"], r.exhausted = Activity{Start: after(1), Closed: true, Calls: []Call{call("note")}, Cost: Cost{Settled: 9}}, nil
	say(2, "a stop budget_exhausted, b done insufficient")
}

func TestPlaceAndMoneyOfWhatIsCutOff(t *testing.T) {
	lost := flight("t", 1)
	lost.Exec = "unverified"
	p := night(t, priced(20, 1), item("a"), item("b"), item("c"))
	r := begin(p, map[string]Activity{"a": {Start: start, Calls: []Call{lost}}})
	// It gives its place to b and keeps its money, so c cannot be paid.
	if _, _, got := r.at(t, after(9)); got != "a wait unverified, b dispatch, c wait slot" {
		t.Errorf("%s", got)
	}
	r.limit = 2
	if _, _, got := r.at(t, after(9)); got != "a wait unverified, b dispatch, c wait budget_exhausted" {
		t.Errorf("%s", got)
	}
}

func TestStopsOutliveOtherStops(t *testing.T) {
	a := Activity{Start: start, Waiting: "unknown_price", Calls: []Call{call("note")}}
	r := begin(night(t, nil, item("a"), item("b", func(i *Item) { i.Channel = "model-b" })), map[string]Activity{"a": a})
	r.exhausted = []string{"model-b"}
	r.at(t, after(1))
	want := r.records()
	if want != "item a needs_decision, channel model-b budget_exhausted" {
		t.Fatalf("recorded %s", want)
	}
	r.cut, r.gaps = true, []Interval{{Reason: "workspace_offline", From: after(2)}}
	r.at(t, after(2))
	r.at(t, after(3))
	r.cut, r.gaps[0].To = false, after(4)
	r.at(t, after(4))
	r.at(t, after(5))
	if got := r.records(); got != want+", plan np-0123456789abcdef workspace_offline" {
		t.Errorf("recorded %s", got)
	}
	list, e := StopNotices(r.p, r.stops)
	if e != nil || len(list) != 1 {
		t.Errorf("%+v %v", list, e)
	}
}

// The same facts give the same answer, however often they are asked for and
// whatever the answers before were.
func TestSameFactsSameAnswer(t *testing.T) {
	read, gone := call("describe_run", run("base")), flight("t", 1)
	gone.Exec = "unverified"
	long := func(i *Item) { i.Budget.MaxMinutes = 60 }
	open := func(reason, target string) []Interval {
		return []Interval{{Reason: reason, Target: target, From: after(1)}}
	}
	disk := flight("t", 1)
	disk.Needs.Volumes = []string{"disk"}
	for name, x := range map[string]struct {
		a         Activity
		gaps      []Interval
		exhausted []string
		cut       bool
	}{
		"runs":                  {a: Activity{Calls: []Call{read, flight("t", 1)}}},
		"between two steps":     {a: Activity{Calls: []Call{read}}},
		"report, still working": {a: Activity{Calls: []Call{read, flight("t", 1)}, Report: says("no_hit")}},
		"closed":                {a: Activity{Calls: []Call{read, broken(1)}, Closed: true}},
		"waits":                 {a: Activity{Calls: []Call{read}, Waiting: "unknown_price"}},
		"waits, still working":  {a: Activity{Calls: []Call{read, flight("t", 1)}, Waiting: "unknown_price", Cost: Cost{Committed: 2}}},
		"own money gone":        {a: Activity{Calls: []Call{read}, Cost: Cost{Settled: 10}}},
		"money gone, working":   {a: Activity{Calls: []Call{read, flight("t", 1)}, Cost: Cost{Settled: 10}}},
		"channel":               {a: Activity{Calls: []Call{read}}, exhausted: []string{"model-a"}},
		"channel, working":      {a: Activity{Calls: []Call{read, flight("t", 1)}}, exhausted: []string{"model-a"}},
		"unverified":            {a: Activity{Calls: []Call{read, gone}}},
		"volume gone":           {a: Activity{Calls: []Call{read, disk}}, gaps: open("volume_offline", "disk")},
		"workspace gone":        {a: Activity{Calls: []Call{read}}, gaps: open("workspace_offline", ""), cut: true},
	} {
		x.a.Start = start
		r := begin(night(t, priced(20, 1), item("a", long), item("b", long), item("c", long, follows("a"))), map[string]Activity{"a": x.a})
		r.gaps, r.exhausted, r.cut = x.gaps, x.exhausted, x.cut
		first := ""
		for n := range 3 {
			results, d, said := r.at(t, after(2+n))
			for id, y := range results {
				y.Suspended = 0
				results[id] = y
			}
			got := text([]any{results, said, d.Dispatch, d.Force, r.records()})
			if n == 0 {
				first = got
			} else if got != first {
				t.Errorf("%s, round %d: %s\nwas %s", name, n, got, first)
			}
		}
	}
}

func TestReserveKeepsWhatItStillNeeds(t *testing.T) {
	p := night(t, func(p *Plan) { p.Budget, p.Concurrency = Budget{100, 200}, Concurrency{1, 1} },
		item("b", takes(5, 80), func(i *Item) { i.Must = true }), item("r1", reserved, takes(5, 10)), item("r2", reserved, takes(5, 10)))
	for spent, want := range map[int64]string{
		10: "b dispatch, r1 done no_hit, r2 wait slot",
		15: "b wait slot, r1 done no_hit, r2 dispatch",
	} {
		s := scene(p, 1)
		s.becomes("r1", "no_hit", 0, Cost{Settled: spent})
		if _, got := decide(t, p, s); got != want {
			t.Errorf("r1 took %d: %s, want %s", spent, got, want)
		}
		f, e := Predict(p, s.Estimates, s.Results, Ledger{}, after(1))
		if e != nil || strings.Join(f.Order, " ") != map[int64]string{10: "b r2", 15: "r2"}[spent] {
			t.Errorf("r1 took %d: forecast %v %v", spent, f.Order, e)
		}
	}
	// What it needs as well counts once, and only while it has not started.
	p = night(t, func(p *Plan) { p.Budget, p.Concurrency = Budget{100, 0}, Concurrency{3, 1} },
		item("b", takes(5, 80), func(i *Item) { i.Must = true }), item("first", takes(5, 10)), item("r1", reserved, follows("first"), takes(5, 5)), item("r2", reserved, follows("first"), takes(5, 5)))
	s := scene(p, 1)
	if _, got := decide(t, p, s); !strings.HasPrefix(got, "b dispatch, first dispatch") {
		t.Errorf("just enough: %s", got)
	}
	s.Earlier.Settled = 1
	if _, got := decide(t, p, s); !strings.HasPrefix(got, "b wait budget_exhausted, first dispatch") {
		t.Errorf("one short: %s", got)
	}
}

func TestLostCostsAreNoMoney(t *testing.T) {
	p := night(t, priced(20, 1), item("a"), item("b"))
	done := func(cost Cost) Result { return Result{Batch: p.Batch(), Item: "a", Status: "no_hit", Cost: cost} }
	foreign := done(Cost{})
	foreign.Batch = "np-0123456789abcdef@9"
	for name, r := range map[string]map[string]Result{
		"no result":         {},
		"of another batch":  {"a": foreign},
		"of another item":   {"a": {Batch: p.Batch(), Item: "b", Status: "no_hit"}},
		"below zero":        {"a": done(Cost{Settled: 1, Unknown: -1})},
		"more than allowed": {"a": done(Cost{Settled: math.MaxInt64})},
		"without a state":   {"a": {Batch: p.Batch(), Item: "a"}},
	} {
		r["b"] = Result{Batch: p.Batch(), Item: "b", Status: "no_hit", Cost: Cost{Settled: 2}}
		for _, l := range []Ledger{Tally(p, r), TallyEnded(p, r)} {
			if l != (Ledger{Settled: 2, Committed: 10, Ordinary: 12}) {
				t.Errorf("%s: %+v", name, l)
			}
		}
	}
	for name, list := range map[string][]Ledger{
		"too much":            {{Settled: math.MaxInt64 - 5}, {Settled: 10}},
		"too much in one":     {{Settled: math.MaxInt64 - 5, Committed: 10}},
		"below zero":          {{Settled: 10}, {Settled: -3}},
		"hidden by the rest":  {{Settled: 10, Unknown: -3}},
		"ordinary below zero": {{Ordinary: -1}},
	} {
		if l, e := Sum(list...); !errors.Is(e, ErrState) {
			t.Errorf("%s: %+v %v", name, l, e)
		}
		if len(list) == 1 {
			s := scene(p, 1)
			s.Earlier = list[0]
			if _, e := Next(p, s); !errors.Is(e, ErrState) {
				t.Errorf("%s: decided all the same: %v", name, e)
			}
		}
	}
	s := scene(p, 1)
	s.Earlier.Settled = math.MaxInt64 - 5
	if d, e := Next(p, s); e == nil && len(d.Dispatch) > 0 {
		t.Errorf("everything is spent: %+v", d.Dispatch)
	}
	var charges []Charge
	for range 9224 {
		charges = append(charges, Charge{start, mostMicros, "settled"})
	}
	if use, e := (Period{"none", "00:00", "UTC"}).Use(charges); !errors.Is(e, ErrState) {
		t.Errorf("a sum that no number holds: %v %v", use, e)
	}
}

func TestVersionsInBetweenHideNothing(t *testing.T) {
	v := func(n int, ids ...string) Plan {
		items := []Item{}
		for _, id := range ids {
			items = append(items, item(id))
		}
		return night(t, func(p *Plan) { p.Version = n }, items...)
	}
	one, three := v(1, "a", "x"), v(3, "a", "x")
	ended := Result{Batch: one.Batch(), Item: "a", Status: "no_hit", Start: start, End: after(2), Calls: 1, Reads: []Judgment{{Unit: run("base")}}}
	other := Result{Batch: one.Batch(), Item: "x", Status: "queued"}
	for name, two := range map[string]Plan{"blocked in between": v(2, "a", "x"), "left out in between": v(2, "x")} {
		between := Past{two, map[string]Result{}, map[string][]string{}}
		for _, i := range two.Items {
			between.Results[i.ID] = Result{Batch: two.Batch(), Item: i.ID, Status: "blocked", Reasons: []string{"prior_unverified"}}
			between.Executions[i.ID] = []string{}
		}
		for state, want := range map[string]string{"unverified": "a stop prior_unverified, x dispatch", "abandoned": "a dispatch, x wait slot"} {
			past := []Past{{one, map[string]Result{"a": ended, "x": other}, map[string][]string{"a": {"exited", state}, "x": {}}}, between}
			carried, e := Carry(past, three)
			if e != nil {
				t.Fatal(name, e)
			}
			work := map[string]Activity{}
			if c, ok := carried["a"]; ok {
				work["a"] = Activity{Carried: &c}
			}
			results, _, got := begin(three, work).at(t, after(1))
			if got != want {
				t.Errorf("%s, %s: %s, want %s", name, state, got, want)
			}
			if state == "abandoned" && results["a"].CarriedFrom != one.Batch() {
				t.Errorf("%s: the evidence of the first version is gone: %+v", name, results["a"])
			}
		}
	}
	for name, past := range map[string][]Past{
		"out of order": {{Plan: v(2, "z")}, {Plan: v(1, "z")}}, "twice": {{Plan: v(1, "z")}, {Plan: v(1, "z")}},
	} {
		if c, e := Carry(past, three); !errors.Is(e, ErrState) {
			t.Errorf("%s: %+v %v", name, c, e)
		}
	}
}

func TestDraftStartsAsItWouldAfterItsConfirmation(t *testing.T) {
	due6 := func(version int) func(*Plan) {
		return func(p *Plan) {
			p.Version, p.Deadlines = version, []Deadline{{"d", "submission", true, after(6)}}
		}
	}
	a := night(t, due6(1), item("a", due("d")))
	b := night(t, due6(2), item("a", due("d")), item("new", func(i *Item) { i.Value = 0 }))
	read := call("describe_run", run("base"))
	read.End = after(2)
	work := map[string]Activity{"a": {Start: start, Calls: []Call{read}, Report: says("no_hit")}}
	s := Scene{Phase: "active", Now: after(2)}
	results, e := Assess(a, work, facts(nil), s)
	if e != nil || results["a"].Status != "no_hit" || !results["a"].End.Equal(after(2)) {
		t.Fatalf("%+v %v", results, e)
	}
	past := []Past{{a, results, map[string][]string{"a": {"exited"}}}}
	c, e := Compare(past, b, Estimates(b, nil), facts(nil), s, Ledger{})
	if e != nil {
		t.Fatal(e)
	}
	if len(c.A.Dues[0].Met) != 1 || fmt.Sprint(c.B.Dues[0].Late) != "[{a 1m0s}]" || !c.Decide() || !c.B.Forecast.Finish["a"].Equal(after(7)) {
		t.Errorf("A %+v, B %+v, finish %s", c.A.Dues, c.B.Dues, stamp(c.B.Forecast.Finish["a"]))
	}
	// What the old batch used is gone for the new one too.
	poor := func(p Plan) Plan { p.Budget.MaxMicros = 25; return p }
	x := results["a"]
	x.Cost.Settled = 9
	past[0].Plan, past[0].Results = poor(a), map[string]Result{"a": x}
	if c, e = Compare(past, poor(b), Estimates(b, nil), facts(nil), s, Ledger{}); e != nil || strings.Join(c.B.Forecast.Order, " ") != "a" {
		t.Errorf("paid twice: %v %v", c.B.Forecast.Order, e)
	}
}

func TestDuesGoByTheRealEnd(t *testing.T) {
	p := night(t, func(p *Plan) { p.Deadlines = []Deadline{{"d", "submission", true, after(6)}} }, item("a", due("d")))
	for minute, want := range map[int]string{5: "[a] [] []", 9: "[] [{a 3m0s}] []"} {
		c := call("describe_run", run("base"))
		c.End = after(minute)
		results, e := Assess(p, map[string]Activity{"a": {Start: start, Calls: []Call{c}, Closed: true}}, facts(nil), Scene{Phase: "active", Now: after(20)})
		if e != nil {
			t.Fatal(e)
		}
		f, e := Predict(p, Estimates(p, nil), results, Ledger{}, after(20))
		if e != nil {
			t.Fatal(e)
		}
		if d := Dues(p, f, results)[0]; fmt.Sprint(d.Met, d.Late, d.Unfinished) != want {
			t.Errorf("ended at %d: %v %v %v, want %s", minute, d.Met, d.Late, d.Unfinished, want)
		}
	}
	if d := Dues(p, Forecast{}, map[string]Result{"a": {Item: "a", Status: "no_hit"}})[0]; d.kept() {
		t.Errorf("nobody knows when it ended: %+v", d)
	}
}

func TestFailureReachesTheForecast(t *testing.T) {
	p := night(t, nil, item("a"), item("b"), item("c", follows("a", "b")), item("d", follows("a", "b"), onward))
	failed := broken(1)
	r := begin(p, map[string]Activity{"a": {Start: start, Closed: true, Calls: []Call{failed}}, "b": {Start: start, Calls: []Call{flight("b", 1)}}})
	results, _, _ := r.at(t, after(2))
	f, e := Predict(p, Estimates(p, nil), results, Ledger{}, after(2))
	if e != nil || strings.Join(f.Order, " ") != "d" || f.Deferred["c"] != "dependency_failed" {
		t.Errorf("forecast %v, %v, %v", f.Order, f.Deferred, e)
	}
	// The board sees that by itself too, when the item was looked at before.
	early := results["c"]
	early.Status, early.Reasons = "queued", []string{}
	results["c"] = early
	if f, e = Predict(p, Estimates(p, nil), results, Ledger{}, after(2)); e != nil || strings.Join(f.Order, " ") != "d" || f.Deferred["c"] != "dependency_failed" {
		t.Errorf("forecast %v, %v, %v", f.Order, f.Deferred, e)
	}
	done := call("describe_run", run("base"))
	r.work["b"] = Activity{Start: start, Closed: true, Calls: []Call{done}}
	if _, d, got := r.at(t, after(4)); strings.Join(d.Dispatch, " ") != "d" {
		t.Errorf("then %s", got)
	}
	// One that stopped for good is no success either, though its work ends.
	r = begin(p, map[string]Activity{"a": {Start: start, Cost: Cost{Settled: 10}, Calls: []Call{flight("a", 1)}}, "b": {Start: start, Closed: true, Calls: []Call{done}}})
	results, _, _ = r.at(t, after(2))
	if f, e = Predict(p, Estimates(p, nil), results, Ledger{}, after(2)); e != nil || len(f.Order) != 0 || !f.Finish["a"].IsZero() {
		t.Errorf("after a stopped item: %v %v %v", f.Order, f.Finish, e)
	}
}

func TestSharedDependenciesAreLookedAtOnce(t *testing.T) {
	var items []Item
	var ids []string
	for n := range 40 {
		i := item(fmt.Sprintf("n%02d", n), takes(1, 1), follows(append([]string{}, ids...)...))
		i.Reserve = n == 39
		items, ids = append(items, i), append(ids, i.ID)
	}
	items = append(items, item("big", takes(1, 1), func(i *Item) { i.Must, i.ShakeCore = true, 9 }))
	p := night(t, nil, items...)
	done := make(chan string, 1)
	go func() {
		f, e := Predict(p, Estimates(p, nil), Fresh(p), Ledger{}, start)
		d, e2 := Next(p, scene(p, 0))
		done <- fmt.Sprint(f.Order[:2], len(f.Order), d.Dispatch, e, e2)
	}()
	select {
	case got := <-done:
		if got != "[big n00] 41 [big] <nil> <nil>" {
			t.Errorf("%s", got)
		}
	case <-time.After(10 * time.Second):
		t.Error("no decision within ten seconds")
	}
}

func TestConflictIsToldAgainWhenItGrows(t *testing.T) {
	limit := func(version int) func(*Plan) {
		return func(p *Plan) {
			p.Version, p.Deadlines = version, []Deadline{{"d", "submission", true, after(6)}}
		}
	}
	a := night(t, limit(1), item("a", due("d")))
	of := func(minutes int64) Notice {
		b := night(t, limit(2), item("a", due("d")), item("new", takes(minutes, 10), due("d"), func(i *Item) { i.Must = true }))
		c, e := proposed(a, b, Estimates(b, nil), start)
		if e != nil {
			t.Fatal(e)
		}
		list, e := ConflictNotices(a, c)
		if e != nil || len(list) != 1 {
			t.Fatalf("%+v %v", list, e)
		}
		return list[0]
	}
	seen, e := Ack(of(5), 1)
	if e != nil {
		t.Fatal(e)
	}
	if n, changed := Post(&seen, of(5)); changed || n.State != "delivered" {
		t.Errorf("the same conflict is told again: %+v", n)
	}
	if n, changed := Post(&seen, of(9)); !changed || n.Version != 2 || n.State != "pending" {
		t.Errorf("a longer delay is not told: %+v", n)
	}
}

// A stop is recorded again only when something that it covers went on since.
func TestStopIsRecordedOnce(t *testing.T) {
	step := func(job string, minute int) Call {
		c := call("note")
		c.Job, c.Start, c.End = job, after(minute), after(minute)
		return c
	}
	on := func(channel string) func(*Item) { return func(i *Item) { i.Channel = channel } }
	for want, x := range map[string]struct {
		budget    int64
		a, b      Activity
		exhausted []string
	}{
		"channel model-a budget_exhausted":          {100, Activity{Calls: []Call{step("a", 0)}}, Activity{Calls: []Call{step("b", 0)}}, []string{"model-a"}},
		"item a needs_decision":                     {100, Activity{Calls: []Call{step("a", 0)}, Waiting: "unknown_price"}, Activity{Calls: []Call{step("b", 0)}}, nil},
		"plan np-0123456789abcdef budget_exhausted": {21, Activity{Calls: []Call{step("a", 0)}, Cost: Cost{Settled: 1}}, Activity{Calls: []Call{step("b", 0)}, Cost: Cost{Settled: 1}}, nil},
	} {
		p := night(t, priced(x.budget, 2), item("a", takes(60, 10), on("model-a")), item("b", takes(60, 10), on("model-b")), item("c", takes(60, 20), on("model-c")))
		x.a.Start, x.b.Start = start, start
		r := begin(p, map[string]Activity{"a": x.a, "b": x.b})
		r.exhausted = x.exhausted
		r.at(t, after(1))
		x.b.Calls = append(x.b.Calls, step("b2", 2))
		if x.a.Waiting != "" {
			x.a.Calls = append(x.a.Calls, step("a2", 2)) // it was registered before
		}
		r.work["a"], r.work["b"] = x.a, x.b
		r.at(t, after(3))
		if got := r.records(); got != want {
			t.Errorf("recorded %s, want %s", got, want)
		}
	}
	// One of another batch says nothing about this one.
	r := begin(night(t, nil, item("a")), map[string]Activity{"a": {Start: start, Calls: []Call{step("a", 0)}}})
	r.stops = []Stop{{Batch: "np-0123456789abcdef@7", Scope: "item", Target: "a", Reason: "needs_decision", At: after(0)}}
	if _, _, got := r.at(t, after(1)); got != "a continue" {
		t.Errorf("another batch: %s", got)
	}
}

func TestStoppedItemStaysStopped(t *testing.T) {
	two := func(i *Item) { i.Exit = []Exit{{Kind: "tool_calls", Max: 2}} }
	read, late := call("describe_run", run("base")), call("note")
	late.Start, late.End = after(1), after(3)
	spent := Activity{Start: start, Cost: Cost{Settled: 10}, Calls: []Call{read, flight("t", 1)}}
	r := begin(night(t, nil, item("a", two)), map[string]Activity{"a": spent})
	r.at(t, after(2))
	// Its last work ends, and reaches the exit too late.
	for minute, calls := range [][]Call{{read, late, flight("t", 1)}, {read, late}} {
		spent.Calls = calls
		r.work["a"] = spent
		if results, _, got := r.at(t, after(3+minute)); got != "a stop budget_exhausted" || results["a"].Status != "stopped" {
			t.Errorf("%d: %s, %s", minute, got, results["a"].Status)
		}
	}
	// One that has what it was meant to find does not wait for an answer.
	r = begin(night(t, nil, item("a", two)), map[string]Activity{"a": {Start: start, Waiting: "unknown_price", Calls: []Call{read, late}}})
	if _, _, got := r.at(t, after(3)); got != "a done no_hit" || len(r.stops) != 0 {
		t.Errorf("%s, recorded %s", got, r.records())
	}
	// The time of a pause does not count, and what follows it does.
	next := call("note")
	next.Start, next.End = after(4), after(4)
	a := Activity{Start: start, Calls: []Call{read}}
	r = begin(night(t, nil, item("a")), map[string]Activity{"a": a})
	r.exhausted = []string{"model-a"}
	r.at(t, after(1))
	r.exhausted, a.Calls = nil, []Call{read, next}
	r.work["a"] = a
	for minute, want := range map[int]string{7: "a continue", 8: "a stop budget_exhausted"} {
		saved := r.stops
		if _, _, got := r.at(t, after(minute)); got != want {
			t.Errorf("minute %d: %s, want %s", minute, got, want)
		}
		r.stops = saved
	}
}

func TestMoneyOfWhatStillWorks(t *testing.T) {
	// A closed item gives back what it does not need.
	a := Activity{Start: start, Closed: true, Cost: Cost{Committed: 1}, Calls: []Call{flight("t", 1)}}
	r := begin(night(t, priced(12, 2), item("a"), item("b")), map[string]Activity{"a": a})
	r.limit = 2
	if _, _, got := r.at(t, after(2)); got != "a finish closed, b dispatch" {
		t.Errorf("closed: %s", got)
	}
	// One that comes back pays only for what is not set aside yet.
	a = Activity{Start: start, Cost: Cost{Committed: 3}, Calls: []Call{flight("t", 1)}}
	r = begin(night(t, priced(10, 1), item("a")), map[string]Activity{"a": a})
	r.exhausted = []string{"model-a"}
	r.at(t, after(2))
	r.exhausted = nil
	if _, _, got := r.at(t, after(3)); got != "a continue" {
		t.Errorf("back again: %s", got)
	}
	results, e := Assess(r.p, r.work, facts(nil), Scene{Phase: "active", Now: after(3), Stops: r.stops})
	if e != nil {
		t.Fatal(e)
	}
	f, e := Predict(r.p, map[string]Estimate{"a": {Duration: 10 * time.Hour}}, results, Ledger{}, after(3))
	if e != nil || len(f.Stops) != 1 || strings.Join(f.Stops[0].InFlight, " ") != "a" {
		t.Errorf("under way at the end: %+v %v", f.Stops, e)
	}
	// It gets no place while its network is gone, or its work is lost.
	p := night(t, nil, item("a"))
	s := scene(p, 3)
	s.Results, s.Stops, s.Host.Network, s.Needs = results, r.stops, false, map[string]Needs{"a": {Network: true}}
	if _, got := decide(t, p, s); got != "a wait network_offline" {
		t.Errorf("without a network: %s", got)
	}
	a.Calls[0].Exec = "unverified"
	if results, _, got := r.at(t, after(3)); got != "a wait unverified" || Tally(r.p, results).Committed != 10 {
		t.Errorf("lost: %s, %+v", got, Tally(r.p, results))
	}
	r.exhausted = []string{"model-a"}
	if results, _, _ := r.at(t, after(3)); Tally(r.p, results).Committed != 10 {
		t.Errorf("lost, and the channel is dry: %+v", Tally(r.p, results))
	}
	// The channel ran dry after the item was looked at.
	p = night(t, priced(10, 1), item("a"), item("b", func(i *Item) { i.Channel = "model-b" }))
	s = scene(p, 1)
	s.Results["a"] = Result{Batch: p.Batch(), Item: "a", Status: "running", Start: start}
	s.Exhausted = []string{"model-a"}
	if _, got := decide(t, p, s); got != "a stop budget_exhausted, b dispatch" {
		t.Errorf("since then: %s", got)
	}
	// What stopped and still works does not end the share that is kept back.
	p = night(t, func(p *Plan) { p.Budget, p.Concurrency = Budget{100, 200}, Concurrency{1, 1} }, item("a", reserved), item("b", takes(5, 85)))
	results, _, _ = begin(p, map[string]Activity{"a": {Start: start, Cost: Cost{Settled: 10}, Calls: []Call{flight("t", 1)}}}).at(t, after(2))
	if f, e := Predict(p, Estimates(p, nil), results, Ledger{}, after(2)); e != nil || len(f.Order) != 0 {
		t.Errorf("forecast %v %v", f.Order, e)
	}
}

func TestCarriedClassKeepsItsTime(t *testing.T) {
	p := night(t, nil, item("a", both, func(i *Item) { i.Exit = []Exit{{Kind: "verified_claims", Count: 1}} }))
	c := Carried{Item: "a", From: "np-0123456789abcdef@0", Reads: []Unit{run("other")}, Calls: 1, End: after(4)}
	if r := one(t, p.Items[0], Activity{Carried: &c}, facts(nil), Scene{Now: after(9)}); r.Status != "evidence" || !r.End.Equal(after(4)) {
		t.Errorf("%s, ended %s", r.Status, stamp(r.End))
	}
}

func TestReserveNeedsRealEstimates(t *testing.T) {
	p := night(t, nil, item("a", reserved))
	for _, micros := range []int64{-1, mostMicros + 1, math.MinInt64} {
		if g, e := ReserveGap(p, map[string]Estimate{"a": {Micros: micros}}); !errors.Is(e, ErrState) {
			t.Errorf("%d: %+v %v", micros, g, e)
		}
	}
}
