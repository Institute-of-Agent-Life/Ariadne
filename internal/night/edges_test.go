package night

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

func lost(job string, minute int) Call {
	c := flight(job, minute)
	c.Exec = "unverified"
	return c
}

// ended is a step that read nothing, from one minute to another.
func step(job string, from, to int) Call {
	c := call("note")
	c.Job, c.Start, c.End = job, after(from), after(to)
	return c
}

func leaves(e Exit) func(*Item) { return func(i *Item) { i.Exit = []Exit{e} } }

func TestEachFileOfAUnitCounts(t *testing.T) {
	const alt, limits = "/out/alt.json/inference/estimate", "/out/ci.csv/inference/se"
	interval := Check{"c1", estimate("ci"), "ci_excludes_zero", Baseline{"run-base", hash("base"), "out/model.json", []string{"inference"}, "estimate"}}
	apart := Check{"c2", estimate("estimate"), "sign_differs", Baseline{"run-base", hash("base"), "out/alt.json", []string{"inference"}, "estimate"}}
	two := func(i *Item) { i.Checks = []Check{interval, apart} }
	ev := facts(map[string]string{"run-base" + alt: "0.1", "run-base" + limits: "0.01", "run-other" + limits: "0.01"})
	read := func(names ...string) Activity {
		var units []Unit
		for _, n := range names {
			units = append(units, run(n))
		}
		return Activity{Start: start, Calls: []Call{call("contrast", units...)}, Report: says("no_hit")}
	}
	if e := Ground(night(t, nil, item("a", two)), ev); e != nil {
		t.Fatal(e)
	}
	precise := func(i *Item) { i.Precision.Field.Path = "out/ci.csv" }
	for name, x := range map[string]struct {
		i    Item
		a    Activity
		ev   Evidence
		want string
	}{
		"all there":                  {item("a", two), read("base"), ev, "evidence c1=true c2=false"},
		"compared file broken":       {item("a", two), read("base"), unreachable{ev, "run-base", "out/alt.json", io.ErrUnexpectedEOF}, "insufficient undecidable c1=undecidable c2=undecidable"},
		"compared file away":         {item("a", two), read("base"), unreachable{ev, "run-base", "out/alt.json", ErrAway}, "offline evidence_offline c1=undecidable c2=undecidable"},
		"of another unit":            {item("a", both, two), read("other"), unreachable{ev, "run-base", "out/alt.json", io.ErrUnexpectedEOF}, "evidence c1=true c2=undecidable"},
		"precision of the other one": {item("a", both, precise), read("other"), unreachable{ev, "run-base", "out/ci.csv", io.ErrUnexpectedEOF}, "insufficient partial_search undecidable c1=undecidable"},
		"precision of the unit":      {item("a", both, precise), read("other"), unreachable{ev, "run-other", "out/ci.csv", io.ErrUnexpectedEOF}, "insufficient partial_search undecidable c1=undecidable"},
	} {
		r := one(t, x.i, x.a, x.ev, Scene{})
		got := append([]string{r.Status}, r.Reasons...)
		for _, c := range x.i.Checks {
			got = append(got, c.ID+"="+r.Reads[0].Checks[c.ID])
		}
		if s := strings.Join(got, " "); s != x.want {
			t.Errorf("%s: %s, want %s", name, s, x.want)
		}
	}
	for names, want := range map[string]string{
		"base": "run-base out/alt.json, run-base out/model.json", "other": "run-other out/model.json, run-base out/alt.json", "": "",
	} {
		r := one(t, item("a", both, two), read(strings.Fields(names)...), ev, Scene{})
		var got []string
		for _, d := range r.Delivery {
			got = append(got, d.Unit.Run+" "+d.Path)
		}
		if s := strings.Join(got, ", "); s != want {
			t.Errorf("read %q: delivers %s, want %s", names, s, want)
		}
	}
}

// ends plays an item whose last turn still runs when it reports or is closed, and
// fails after that.
func ends(t *testing.T, a Activity, units ...Unit) (Result, string) {
	t.Helper()
	turn := flight("turn", 1)
	read, last := call("contrast", units...), step("report", 2, 2)
	a.Start, a.Calls = start, []Call{read, turn, last}
	r := begin(night(t, nil, item("a", both)), map[string]Activity{"a": a})
	if results, _, got := r.at(t, after(2)); results["a"].Status != "running" || !strings.HasPrefix(got, "a finish") {
		t.Fatalf("%s: %s", results["a"].Status, got)
	}
	turn.Exec, turn.Outcome, turn.Error, turn.End = "exited", "failed", "合成", after(3)
	a.Calls = []Call{read, turn, last}
	r.work["a"] = a
	results, _, _ := r.at(t, after(4))
	x := results["a"]
	if x.Failure == nil || *x.Failure != (Failure{"turn", "model_turn", "合成"}) {
		t.Errorf("the failure is gone: %+v", x.Failure)
	}
	return x, strings.Join(slices.Concat([]string{x.Status}, x.Reasons, x.Flags), " ")
}

func TestReportStandsWhateverFailsAfterIt(t *testing.T) {
	b, o := run("base"), run("other")
	for want, units := range map[string][]Unit{
		"evidence call_failed": {b, o}, "insufficient partial_search call_failed": {b},
	} {
		if _, got := ends(t, Activity{Report: says("no_hit")}, units...); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	// Nothing was missed when the whole scope had been read before.
	r := one(t, item("a"), Activity{Start: start, Calls: []Call{call("describe_run", b), broken(1)}, Report: says("no_hit")}, facts(nil), Scene{})
	if got := r.Status + " " + strings.Join(r.Flags, " "); got != "no_hit call_failed" || r.Failure == nil {
		t.Errorf("%s, %+v", got, r.Failure)
	}
}

func TestClosedWithoutAReportFails(t *testing.T) {
	b, o := run("base"), run("other")
	for want, units := range map[string][]Unit{
		"evidence call_failed no_report": {b, o}, "failed model_error": {b},
	} {
		if _, got := ends(t, Activity{Closed: true}, units...); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	// A step that failed is not the end when something came after it, or still runs.
	read, late, open := call("describe_run", b), broken(1), step("open", 5, 0)
	late.End, open.End = after(4), time.Time{}
	for name, x := range map[string]struct {
		calls []Call
		want  string
	}{
		"followed":               {[]Call{broken(1), read, step("n", 1, 2)}, "no_hit"},
		"followed, no end known": {[]Call{read, late, open, step("n", 1, 2)}, "no_hit"},
		"while another runs":     {[]Call{read, late, flight("t", 2), step("n", 1, 2)}, "running"},
		"the last to end":        {[]Call{read, late, step("n", 1, 2)}, "failed"},
	} {
		r := one(t, item("a"), Activity{Start: start, Closed: true, Calls: x.calls}, facts(nil), Scene{Now: after(6)})
		if r.Status != x.want || (r.Failure != nil) != (x.want == "failed") {
			t.Errorf("%s: %s, %+v", name, r.Status, r.Failure)
		}
	}
}

// A stop comes first, or the exit does. Which one is on record, and is not found out
// again from what is known later.
func TestStopAndExitInTheirOrder(t *testing.T) {
	type change func(*rounds)
	channel := func(on bool) change {
		return func(r *rounds) {
			if r.exhausted = nil; on {
				r.exhausted = []string{"model-a"}
			}
		}
	}
	workspace := func(r *rounds) {
		r.cut = !r.cut
		if r.cut {
			r.gaps = []Interval{{Reason: "workspace_offline", From: after(r.minute())}}
		} else {
			r.gaps[0].To = after(r.minute())
		}
	}
	nothing := func(*rounds) {}
	for name, x := range map[string]struct {
		from       int
		stop, back change
		reason     string
	}{
		"window":    {530, nothing, nothing, "window_end"},
		"channel":   {0, channel(true), channel(false), "budget_exhausted"},
		"workspace": {0, workspace, workspace, "workspace_offline"},
		"revoked":   {0, func(r *rounds) { r.phase = "revoked" }, nothing, "revoked"},
	} {
		first := x.from + 10
		for _, when := range []string{"after the stop", "with the stop", "before the stop"} {
			read, turn := call("describe_run", run("base")), flight("t", x.from+1)
			read.Start, read.End = after(x.from), after(x.from)
			a := Activity{Start: after(x.from), Calls: []Call{read, turn}, Cost: Cost{Committed: 2}}
			r := begin(night(t, nil, item("a", takes(60, 10), leaves(Exit{Kind: "micros", Max: 2})), item("b", takes(1, 1), func(i *Item) { i.Channel = "model-b" }, follows("a"))), map[string]Activity{"a": a})
			settle := func(ends bool) {
				if a.Cost = (Cost{Settled: 2}); ends {
					c := turn
					c.Exec, c.Outcome, c.End = "exited", "succeeded", after(first)
					a.Calls = []Call{read, c}
				}
				r.work["a"] = a
			}
			if when == "before the stop" {
				settle(false)
				r.at(t, after(first-1))
			}
			if when == "with the stop" {
				settle(false)
			}
			r.now = after(first)
			x.stop(r)
			r.at(t, r.now)
			settle(true)
			r.now = after(first + 1)
			r.at(t, r.now)
			x.back(r)
			want := "stopped " + x.reason
			if when != "after the stop" {
				want = "no_hit no_hit"
			}
			for n := range 3 {
				results, d, got := r.at(t, after(first+2+n))
				if s := results["a"].Status + " " + results["a"].reason(); s != want {
					t.Errorf("%s, exit %s, round %d: %s, want %s", name, when, n, s, want)
				}
				if strings.Contains(got, "a continue") || slices.Contains(d.Dispatch, "a") {
					t.Errorf("%s, exit %s: %s", name, when, got)
				}
			}
			want = x.reason
			if name == "channel" && when != "after the stop" {
				want = "" // nothing on that channel was held back
			}
			if got := r.records(); strings.Contains(got, "item") || strings.Count(got, x.reason) != len(strings.Fields(want)) {
				t.Errorf("%s, exit %s: recorded %s", name, when, got)
			}
		}
	}
}

// Work that was under way at the end may still begin something. That does not undo
// a stop that holds for the rest of the batch.
func TestLastingStopsOutliveWhatRuns(t *testing.T) {
	for reason, x := range map[string]struct {
		from   int
		change func(*rounds)
	}{
		"window_end": {530, func(*rounds) {}}, "revoked": {0, func(r *rounds) { r.phase = "revoked" }}, "superseded": {0, func(r *rounds) { r.phase = "superseded" }},
	} {
		first := x.from + 10
		read, turn := call("describe_run", run("base")), flight("t", x.from+1)
		read.Start, read.End = after(x.from), after(x.from)
		r := begin(night(t, nil, item("a", takes(60, 10), leaves(Exit{Kind: "micros", Max: 2}))), map[string]Activity{"a": {Start: after(x.from), Calls: []Call{read, turn}, Cost: Cost{Committed: 2}}})
		x.change(r)
		r.at(t, after(first))
		turn.Exec, turn.Outcome, turn.End = "exited", "succeeded", after(first+2)
		r.work["a"] = Activity{Start: after(x.from), Calls: []Call{read, turn, step("note", first+1, first+1)}, Cost: Cost{Settled: 2}}
		if results, _, _ := r.at(t, after(first+3)); results["a"].Status+" "+results["a"].reason() != "stopped "+reason {
			t.Errorf("%s: %s %v", reason, results["a"].Status, results["a"].Reasons)
		}
	}
}

// What goes on after an interruption comes to its exit like any other work.
func TestWorkThatOutlivesAnInterruption(t *testing.T) {
	read, turn := call("describe_run", run("base")), flight("t", 1)
	a := Activity{Start: start, Calls: []Call{read, turn}, Cost: Cost{Committed: 2}}
	r := begin(night(t, nil, item("a", takes(60, 10), leaves(Exit{Kind: "micros", Max: 2}))), map[string]Activity{"a": a})
	r.cut, r.gaps = true, []Interval{{Reason: "workspace_offline", From: after(2)}}
	r.at(t, after(2))
	r.cut, r.gaps[0].To = false, after(4)
	r.at(t, after(4))
	turn.Exec, turn.Outcome, turn.End = "exited", "succeeded", after(6)
	a.Calls, a.Cost = []Call{read, turn}, Cost{Settled: 2}
	r.work["a"] = a
	if results, _, _ := r.at(t, after(6)); results["a"].Status != "no_hit" {
		t.Errorf("%s %v", results["a"].Status, results["a"].Reasons)
	}
}

func TestMetExitGetsNoFurtherStep(t *testing.T) {
	read, turn := call("describe_run", run("base")), flight("t", 1)
	for name, x := range map[string]struct {
		away, back func(*rounds)
	}{
		"channel":    {func(r *rounds) { r.exhausted = []string{"model-a"} }, func(r *rounds) { r.exhausted = nil }},
		"network":    {func(r *rounds) { r.gaps = []Interval{{Reason: "network_offline", From: after(1)}} }, func(r *rounds) { r.gaps[0].To = after(4) }},
		"workspace":  {func(r *rounds) { r.cut, r.gaps = true, []Interval{{Reason: "workspace_offline", From: after(2)}} }, func(r *rounds) { r.cut, r.gaps[0].To = false, after(4) }},
		"unverified": {func(r *rounds) { r.work["a"] = Activity{Start: start, Calls: []Call{read, lost("t", 1)}} }, func(r *rounds) { r.work["a"] = Activity{Start: start, Calls: []Call{read, turn}} }},
	} {
		c := turn
		c.Needs.Network = true
		r := begin(night(t, nil, item("a", takes(60, 10), leaves(Exit{Kind: "tool_calls", Max: 1}))), map[string]Activity{"a": {Start: start, Calls: []Call{read, c}}})
		x.away(r)
		r.at(t, after(2))
		x.back(r)
		for minute := 4; minute < 7; minute++ {
			if _, d, got := r.at(t, after(minute)); got != "a finish tool_calls" || len(d.Dispatch) != 0 {
				t.Errorf("%s: %s", name, got)
			}
		}
		c.Exec, c.Outcome, c.End = "exited", "succeeded", after(7)
		r.work["a"] = Activity{Start: start, Calls: []Call{read, c}}
		if _, _, got := r.at(t, after(7)); got != "a done no_hit" {
			t.Errorf("%s, then: %s", name, got)
		}
	}
}

func TestPlaceIsGivenAnew(t *testing.T) {
	read := call("describe_run", run("base"))
	long := func(i *Item) { i.Budget.MaxMinutes = 60 }
	turn := flight("t", 1)
	turn.Needs = Needs{Network: true, Volumes: []string{"disk"}}
	over := turn
	over.Exec, over.Outcome, over.End = "exited", "succeeded", after(4)
	gone := over
	gone.Outcome = "abandoned"
	gap := func(reason, target string) func(*rounds) {
		return func(r *rounds) { r.gaps = []Interval{{Reason: reason, Target: target, From: after(1)}} }
	}
	back := func(last Call) func(*rounds) {
		return func(r *rounds) {
			if len(r.gaps) > 0 {
				r.gaps[0].To = after(4)
			}
			r.ev = facts(nil)
			r.work["a"] = Activity{Start: start, Calls: []Call{read, last}}
		}
	}
	for name, x := range map[string]struct{ away, back func(*rounds) }{
		"network":      {gap("network_offline", ""), back(over)},
		"volume":       {gap("volume_offline", "disk"), back(over)},
		"heartbeat":    {gap("heartbeat_lost", "t"), back(over)},
		"evidence":     {func(r *rounds) { r.ev = unreachable{facts(nil), "run-base", "", ErrAway} }, back(over)},
		"unverified":   {func(r *rounds) { r.work["a"] = Activity{Start: start, Calls: []Call{read, lost("t", 1)}} }, back(over)},
		"and given up": {func(r *rounds) { r.work["a"] = Activity{Start: start, Calls: []Call{read, lost("t", 1)}} }, back(gone)},
	} {
		p := night(t, priced(20, 1), item("a", long, func(i *Item) { i.Must = true }), item("b", long), item("c", follows("a")))
		r := begin(p, map[string]Activity{"a": {Start: start, Calls: []Call{read, turn}}})
		say := func(minute int, want string) map[string]Result {
			t.Helper()
			results, _, got := r.at(t, after(minute))
			if got != want {
				t.Errorf("%s, minute %d: %s, want %s", name, minute, got, want)
			}
			if l := Tally(p, results); l.Committed+l.Settled > 20 || results["a"].Status != "stopped" && !results["a"].ended() && l.Committed < 10 {
				t.Errorf("%s, minute %d: %+v is set aside", name, minute, l)
			}
			return results
		}
		x.away(r)
		_, d, got := r.at(t, after(2))
		if strings.Join(d.Dispatch, " ") != "b" || !strings.HasPrefix(got, "a wait") {
			t.Fatalf("%s: %s", name, got)
		}
		if slices.ContainsFunc(d.Force, func(x Stop) bool { return x.Scope == "place" }) {
			t.Errorf("%s: it is stopped: %+v", name, d.Force)
		}
		r.work["b"] = Activity{Start: after(2), Calls: []Call{flight("b", 2)}}
		x.back(r)
		results := say(5, "a wait slot, b continue, c wait dependency_pending")
		f, e := Predict(p, Estimates(p, nil), results, Ledger{}, after(5))
		if e != nil || strings.Join(f.Order, " ") != "a" || !f.Start["a"].Equal(f.Finish["b"]) {
			t.Errorf("%s: forecast %v, a from %s, b until %s: %v", name, f.Order, stamp(f.Start["a"]), stamp(f.Finish["b"]), e)
		}
		// It does not use up its time while it waits for the place.
		say(63, "a wait slot, b stop budget_exhausted, c wait dependency_pending")
		r.work["b"] = Activity{Start: after(2), Closed: true, Calls: []Call{step("b", 2, 63)}}
		say(64, "a continue, b done insufficient, c wait dependency_pending")
		r.work["a"] = Activity{Start: start, Calls: []Call{read, over, flight("next", 65)}}
		if results = say(66, "a continue, b done insufficient, c wait dependency_pending"); results["a"].Paused {
			t.Errorf("%s: it has its place, and waits for one: %+v", name, results["a"].Standing)
		}
		say(130, "a stop budget_exhausted, b done insufficient, c stop dependency_pending") // and its time goes on
		if x := Reconcile(p, results, nil, r.stops); slices.ContainsFunc(x.Stops, func(x Stop) bool { return x.Scope == "place" }) {
			t.Errorf("%s: told as a stop: %+v", name, x.Stops)
		}
	}
}

func TestLostWorkOfAReportTakesNoPlace(t *testing.T) {
	for name, a := range map[string]Activity{
		"report": {Report: says("no_hit")}, "closed": {Closed: true}, "exit": {Calls: []Call{call("note"), call("note")}},
		"stopped": {Cost: Cost{Settled: 7, Unknown: 3}},
	} {
		a.Start, a.Calls = start, append([]Call{call("describe_run", run("base"))}, a.Calls...)
		a.Calls = append(a.Calls, flight("t", 1))
		if a.Cost == (Cost{}) {
			a.Cost = Cost{Unknown: 3}
		}
		p := night(t, priced(20, 1), item("a", takes(60, 10), leaves(Exit{Kind: "tool_calls", Max: 3})), item("b"), item("c", follows("a")))
		r := begin(p, map[string]Activity{"a": a})
		if _, d, got := r.at(t, after(2)); len(d.Dispatch) != 0 {
			t.Errorf("%s: its work goes on: %s", name, got)
		}
		a.Calls[len(a.Calls)-1] = lost("t", 1)
		r.work["a"] = a
		results, d, got := r.at(t, after(3))
		if strings.Join(d.Dispatch, " ") != "b" {
			t.Errorf("%s: %s", name, got)
		}
		if l := Tally(p, results); l.Unknown != 3 {
			t.Errorf("%s: %+v", name, l)
		}
		f, e := Predict(p, Estimates(p, nil), results, Ledger{}, after(3))
		if e != nil || strings.Join(f.Order, " ") != "b" || !f.Finish["a"].IsZero() {
			t.Errorf("%s: forecast %v, a done at %s: %v", name, f.Order, stamp(f.Finish["a"]), e)
		}
	}
}

// Nobody knows when an item goes on that is cut off, so nothing that needs it is
// forecast.
func TestCutOffItemDoesNotEndInTheForecast(t *testing.T) {
	read, turn := call("describe_run", run("base")), flight("t", 1)
	turn.Needs.Network = true
	p := night(t, func(p *Plan) { p.Deadlines = []Deadline{{"d", "submission", true, after(500)}} }, item("a", due("d")), item("b", follows("a")), item("x"))
	for name, change := range map[string]func(*rounds){
		"unverified": func(r *rounds) { r.work["a"] = Activity{Start: start, Calls: []Call{read, lost("t", 1)}} },
		"offline":    func(r *rounds) { r.gaps = []Interval{{Reason: "network_offline", From: after(1)}} },
		"evidence":   func(r *rounds) { r.ev = unreachable{facts(nil), "run-base", "", ErrAway} },
	} {
		r := begin(p, map[string]Activity{"a": {Start: start, Calls: []Call{read, turn}}})
		change(r)
		results, _, _ := r.at(t, after(2))
		f, e := Predict(p, Estimates(p, nil), results, Ledger{}, after(2))
		if e != nil || strings.Join(f.Order, " ") != "x" || !f.Finish["a"].IsZero() || Dues(p, f, results)[0].kept() {
			t.Errorf("%s: forecast %v, %v, %v", name, f.Order, f.Finish, e)
		}
	}
}

// What a cut off item keeps may still come back, so nobody else is refused for good.
func TestKeptMoneyMayComeBack(t *testing.T) {
	p := night(t, priced(10, 1), item("a", takes(60, 10)), item("b", takes(5, 10)))
	r := begin(p, map[string]Activity{"a": {Start: start, Calls: []Call{call("describe_run", run("base")), step("n", 1, 2)}}})
	r.ev = unreachable{facts(nil), "run-base", "", ErrAway}
	if _, d, got := r.at(t, after(3)); got != "a wait evidence_offline, b wait budget_exhausted" || len(d.Force) != 0 {
		t.Errorf("%s, %+v", got, d.Force)
	}
}

func TestDamagedResultsCountTheSameEverywhere(t *testing.T) {
	p := night(t, func(p *Plan) {
		p.Budget, p.Deadlines = Budget{10, 0}, []Deadline{{"d", "submission", true, after(500)}}
	}, item("a", due("d")), item("b"))
	good := Result{Batch: p.Batch(), Item: "a", Status: "no_hit", Start: start, End: after(1)}
	for name, change := range map[string]func(*Result){
		"unknown state": func(r *Result) { r.Status = "fine" },
		"no state":      func(r *Result) { r.Status = "" },
		"below zero":    func(r *Result) { r.Cost.Settled = -1 },
		"beyond limits": func(r *Result) { r.Cost.Unknown = math.MaxInt64 },
	} {
		bad := good
		change(&bad)
		s := scene(p, 2)
		s.Results["a"] = bad
		for _, l := range []Ledger{Tally(p, s.Results), TallyEnded(p, s.Results)} {
			if l != (Ledger{Committed: 10, Ordinary: 10}) {
				t.Errorf("%s: %+v", name, l)
			}
		}
		d, got := decide(t, p, s)
		if len(d.Dispatch) != 0 || got != "a stop unreadable, b stop budget_exhausted" && got != "a stop unreadable, b wait budget_exhausted" {
			t.Errorf("%s: %s", name, got)
		}
		f, e := Predict(p, s.Estimates, s.Results, Ledger{}, after(2))
		if e != nil || len(f.Order) != 0 || Dues(p, f, s.Results)[0].kept() {
			t.Errorf("%s: forecast %v, dues %+v, %v", name, f.Order, Dues(p, f, s.Results), e)
		}
		if d := Dues(p, Forecast{Finish: map[string]time.Time{"a": after(3)}}, s.Results)[0]; d.kept() {
			t.Errorf("%s: an earlier forecast stands for it: %+v", name, d)
		}
		if x := Reconcile(p, s.Results, nil, nil); x.Complete || x.Items[0].Section != unreadable || x.Items[0].Result != nil || x.Cost != (Cost{}) {
			t.Errorf("%s: %+v", name, x)
		}
		next := p
		next.Version = 2
		past := []Past{{p, s.Results, map[string][]string{"a": {"exited"}, "b": {}}}}
		if c, e := Carry(past, next); e != nil || len(c) != 0 {
			t.Errorf("%s: takes over %+v %v", name, c, e)
		}
		// What nobody can read hides what an older version found.
		last := next
		last.Version = 3
		between := bad
		between.Batch, between.Start, between.End = next.Batch(), time.Time{}, time.Time{}
		found := map[string]Result{"a": good, "b": {Batch: p.Batch(), Item: "b", Status: "queued"}}
		if c, e := Carry([]Past{{p, found, past[0].Executions}, {next, map[string]Result{"a": between, "b": {Batch: next.Batch(), Item: "b", Status: "queued"}}, past[0].Executions}}, last); e != nil || len(c) != 0 {
			t.Errorf("%s: takes over %+v from before it %v", name, c, e)
		}
		more := next
		more.Items = append(slices.Clone(p.Items), item("c"))
		if c, e := Compare(past, more, Estimates(more, nil), facts(nil), Scene{Phase: "active", Now: after(2)}, Ledger{}); e != nil || len(c.A.Forecast.Order)+len(c.B.Forecast.Order) != 0 {
			t.Errorf("%s: compared %v %v %v", name, c.A.Forecast.Order, c.B.Forecast.Order, e)
		}
		if n, _, e := ResultNotice(p, bad, ""); e != nil || n.Kind != "important" || n.Reason != unreadable {
			t.Errorf("%s: told as %+v %v", name, n, e)
		}
	}
	// Two amounts that no number holds together never become a complete account.
	big, small := good, Result{Batch: p.Batch(), Item: "b", Status: "no_hit", Cost: Cost{Settled: 1}}
	big.Cost.Settled = math.MaxInt64
	if x := Reconcile(p, map[string]Result{"a": big, "b": small}, nil, nil); x.Complete || x.Cost != (Cost{Settled: 1}) {
		t.Errorf("%+v", x)
	}
	many, results := p, map[string]Result{}
	many.Items = nil
	for n := range math.MaxInt64/mostMicros + 1 {
		i := Item{ID: fmt.Sprint("i", n), Kind: "check"}
		many.Items = append(many.Items, i)
		results[i.ID] = Result{Batch: p.Batch(), Item: i.ID, Status: "no_hit", Cost: Cost{Unknown: mostMicros}}
	}
	if x := Reconcile(many, results, nil, nil); x.Complete || x.Cost.Unknown < 0 {
		t.Errorf("complete %v, %+v", x.Complete, x.Cost)
	}
}

func TestCommitmentCountsOnce(t *testing.T) {
	on := func(channel string) func(*Item) { return func(i *Item) { i.Channel = channel } }
	p := night(t, priced(20, 1), item("a", on("model-a"), takes(60, 10)), item("b", on("model-b"), takes(5, 10)))
	r := begin(p, map[string]Activity{"a": {Start: start, Calls: []Call{call("note"), flight("t", 1)}, Cost: Cost{Committed: 5}}})
	r.exhausted = []string{"model-a"}
	if _, d, got := r.at(t, after(2)); strings.Join(d.Dispatch, " ") != "b" {
		t.Fatal(got)
	}
	r.exhausted = nil
	r.work["b"] = Activity{Start: after(2), Calls: []Call{flight("b", 2)}, Cost: Cost{Committed: 10}}
	results, _, got := r.at(t, after(3))
	f, e := Predict(p, Estimates(p, nil), results, Ledger{}, after(3))
	if got != "a wait slot, b continue" || e != nil || strings.Join(f.Order, " ") != "a" || f.Spent != 20 || len(f.Stops) != 0 {
		t.Errorf("%s, forecast %v for %d, %+v, %v", got, f.Order, f.Spent, f.Stops, e)
	}
	r.work["b"] = Activity{Start: after(2), Closed: true, Calls: []Call{step("b", 2, 7)}, Cost: Cost{Settled: 10}}
	if _, _, got = r.at(t, after(7)); !strings.HasPrefix(got, "a continue") {
		t.Errorf("then %s", got)
	}
	// One more is one too many, for both.
	p.Budget.MaxMicros = 19
	r.p = p
	results, _, got = r.at(t, after(7))
	if f, e = Predict(p, Estimates(p, nil), results, Ledger{}, after(7)); !strings.HasPrefix(got, "a stop budget_exhausted") || e != nil || len(f.Order) != 0 {
		t.Errorf("without the money: %s, forecast %v %v", got, f.Order, e)
	}
}

func TestCarriedEvidenceWaitsForNothingElse(t *testing.T) {
	at := func(version int) func(*Plan) {
		return func(p *Plan) {
			p.Version, p.Budget, p.Deadlines = version, Budget{20, 0}, []Deadline{{"d", "submission", true, after(9)}}
		}
	}
	hit := leaves(Exit{Kind: "verified_claims", Count: 1})
	items := func(way ...func(*Item)) []Item {
		return []Item{item("a", both), item("b", append(way, both, hit, follows("a"), due("d"))...)}
	}
	a := night(t, at(1), items()...)
	b := night(t, at(2), append(items(), item("new", takes(1, 1), func(i *Item) { i.Value = 0 }))...)
	read := call("describe_run", run("other"))
	read.End = after(1)
	work := map[string]Activity{"a": {Start: start, Calls: []Call{read}, Report: says("no_hit")}, "b": {Start: start, Calls: []Call{read}}}
	s := Scene{Phase: "active", Now: after(2)}
	results, e := Assess(a, work, facts(nil), s)
	if e != nil || results["b"].Status != "evidence" {
		t.Fatal(results["b"], e)
	}
	past := []Past{{a, results, map[string][]string{"a": {"exited"}, "b": {"exited"}}}}
	c, e := Compare(past, b, Estimates(b, nil), facts(nil), s, Ledger{})
	if f := c.B.Forecast; e != nil || strings.Join(f.Order, " ") != "a new" || !f.Finish["b"].Equal(after(7)) || f.Spent != 11 || c.Decide() || !c.B.Dues[0].kept() {
		t.Fatalf("order %v, b done at %s, spent %d, %+v, %v", f.Order, stamp(f.Finish["b"]), f.Spent, c.B.Dues, e)
	}

	// The same in the night itself, for both ways to go on after a failure.
	carried, e := Carry(past, b)
	if e != nil {
		t.Fatal(e)
	}
	kept := carried["b"]
	for name, x := range map[string]struct {
		way  func(*Item)
		last Call
		want string
		end  time.Time
	}{
		"succeeds":         {func(*Item) {}, call("describe_run", run("base")), "b done evidence", after(7)},
		"fails":            {func(*Item) {}, broken(7), "b stop dependency_failed", time.Time{}},
		"fails, and go on": {onward, broken(7), "b done evidence", after(7)},
	} {
		p := night(t, at(2), items(x.way)...)
		r := begin(p, map[string]Activity{"a": {Start: after(2), Calls: []Call{flight("t", 2)}}, "b": {Carried: &kept}})
		// It needs neither the channel nor the network, and no money.
		r.exhausted, r.dark = []string{"model-a"}, true
		if _, d, got := r.at(t, after(3)); !strings.HasSuffix(got, "b wait dependency_pending") || len(d.Dispatch) != 0 {
			t.Errorf("%s: %s", name, got)
		}
		r.exhausted, r.dark = nil, false
		r.p.Items = append(slices.Clone(p.Items), item("dear", takes(5, 20)))
		r.work["dear"] = Activity{}
		r.work["a"] = Activity{Start: after(2), Calls: []Call{flight("t", 2)}, Cost: Cost{Settled: 1}}
		if _, _, got := r.at(t, after(4)); got != "a continue, b wait dependency_pending, dear stop budget_exhausted" {
			t.Errorf("%s: %s", name, got)
		}
		r.p = p
		delete(r.work, "dear")
		x.last.Start, x.last.End = after(2), after(7)
		r.work["a"] = Activity{Start: after(2), Closed: true, Calls: []Call{x.last}}
		results, _, got := r.at(t, after(7))
		if !strings.HasSuffix(got, x.want) || !x.end.IsZero() && !results["b"].End.Equal(x.end) {
			t.Errorf("%s: %s, ended %s", name, got, stamp(results["b"].End))
		}
	}
	// It does not end before what it waits for, and if nobody knows when that was,
	// nobody knows when it ended.
	p := night(t, at(2), items()...)
	open := call("describe_run", run("base"))
	open.End = time.Time{}
	results, e = Assess(p, map[string]Activity{"a": {Start: after(2), Closed: true, Calls: []Call{open}}, "b": {Carried: &kept}}, facts(nil), Scene{Phase: "active", Now: after(8)})
	if e != nil || results["b"].Status != "evidence" || !results["b"].End.IsZero() {
		t.Errorf("%s, ended %s, %v", results["b"].Status, stamp(results["b"].End), e)
	}
}

func TestReservedCarriedItemNeedsNoRoom(t *testing.T) {
	p := night(t, func(p *Plan) { p.Budget, p.Window.End = Budget{20, 500}, after(10) },
		item("a", reserved, takes(5, 10)), item("b", reserved, both, follows("a"), takes(5, 10), leaves(Exit{Kind: "verified_claims", Count: 1})), item("x", takes(5, 10), func(i *Item) { i.Must = true }))
	kept := Carried{Item: "b", From: "np-0123456789abcdef@0", Reads: []Unit{run("other")}, Calls: 1, End: after(-60)}
	r := begin(p, map[string]Activity{"b": {Carried: &kept}})
	if _, _, got := r.at(t, after(0)); got != "a wait slot, b wait dependency_pending, x dispatch" {
		t.Errorf("%s", got)
	}
}

func TestUnknownEndIsNotInTime(t *testing.T) {
	p := night(t, func(p *Plan) { p.Deadlines = []Deadline{{"d", "submission", true, after(2)}} }, item("a", takes(60, 10), due("d")))
	read := call("describe_run", run("base"))
	read.End = after(1)
	open := func(from int) Call {
		c := step("open", from, 0)
		c.End = time.Time{}
		return c
	}
	refused := Call{Role: "tool_call", Tool: "propose", Exec: "exited", Outcome: "blocked"}
	reused := Call{Role: "preview", Exec: "exited", Outcome: "succeeded"}
	for name, x := range map[string]struct {
		calls []Call
		met   bool
	}{
		"all on record":              {[]Call{read}, true},
		"last without an end":        {[]Call{read, open(1)}, false},
		"begun after the deadline":   {[]Call{open(3)}, false},
		"one before without an end":  {[]Call{open(0), read}, false},
		"refused, and something new": {[]Call{refused, read}, true},
		"refused at the end":         {[]Call{read, refused}, false},
		"an earlier job repeated":    {[]Call{read, reused}, false},
		"no work at all":             {nil, false},
	} {
		results, e := Assess(p, map[string]Activity{"a": {Start: start, Calls: x.calls, Report: says("no_hit")}}, facts(nil), Scene{Phase: "active", Now: after(9)})
		if e != nil || !results["a"].ended() {
			t.Fatal(name, results["a"].Status, e)
		}
		d := Dues(p, Forecast{Finish: map[string]time.Time{"a": after(1)}}, results)[0]
		if d.kept() != x.met || len(d.Met) == 1 != x.met || len(d.Unfinished) == 0 != x.met {
			t.Errorf("%s: %+v", name, d)
		}
		c, e := Carry([]Past{{p, results, map[string][]string{"a": {"exited"}}}}, func() Plan { q := p; q.Version = 2; return q }())
		if e != nil || c["a"].End.IsZero() == x.met {
			t.Errorf("%s: carried with the end %s, %v", name, stamp(c["a"].End), e)
		}
	}
}

// Every pair of states that the job store writes, and what comes of it.
func TestStatesOfJobs(t *testing.T) {
	read := call("describe_run", run("base"))
	read.End = after(1)
	bare := func(exec, outcome string) Call {
		return Call{Job: "t", Role: "model_turn", Exec: exec, Outcome: outcome}
	}
	timed := func(c Call) Call {
		c.Start, c.End = after(1), after(2)
		return c
	}
	for name, x := range map[string]struct {
		c    Call
		want string // while it is open, and when the model has stopped
	}{
		"registered":                  {bare("registered", ""), "running, running"},
		"reserved":                    {bare("reserved", ""), "running, running"},
		"on its way":                  {bare("intent", ""), "running, running"},
		"started":                     {timed(bare("started", "")), "running, running"},
		"started without a beginning": {bare("started", ""), "unreadable, unreadable"},
		"lost before it began":        {bare("unverified", ""), "blocked, blocked"},
		"lost":                        {timed(bare("unverified", "")), "blocked, blocked"},
		"doubted after its success":   {timed(bare("unverified", "succeeded")), "blocked, blocked"},
		"doubted after its failure":   {timed(bare("unverified", "failed")), "blocked, blocked"},
		"succeeded":                   {timed(bare("exited", "succeeded")), "running, no_hit"},
		"repeats an earlier job":      {bare("exited", "succeeded"), "running, no_hit"},
		"failed":                      {timed(bare("exited", "failed")), "running, failed"},
		"stopped":                     {timed(bare("exited", "stopped")), "running, failed"},
		"found stopped, never began":  {bare("exited", "stopped"), "running, failed"},
		"refused":                     {bare("exited", "blocked"), "running, failed"},
		"refused while it ran":        {timed(bare("exited", "blocked")), "running, failed"},
		"given up at an unknown cost": {timed(bare("exited", "abandoned")), "running, no_hit"},
		"the same, never began":       {bare("exited", "abandoned"), "running, no_hit"},
		"given up before it began":    {bare("abandoned", "abandoned"), "running, no_hit"},
	} {
		var got []string
		for _, closed := range []bool{false, true} {
			r := one(t, item("a"), Activity{Start: start, Closed: closed, Calls: []Call{read, x.c}, Cost: Cost{Unknown: 1}}, facts(nil), Scene{Now: after(3)})
			got = append(got, r.Status)
			if r.Status != unreadable && (r.Covered != 1 || r.Cost.Unknown != 1) {
				t.Errorf("%s: what was read or its cost is gone: %+v", name, r)
			}
			if r.Failure != nil && (x.c.Outcome == "abandoned" || x.c.Outcome == "succeeded") {
				t.Errorf("%s is a failure", name)
			}
		}
		if s := strings.Join(got, ", "); s != x.want {
			t.Errorf("%s: %s, want %s", name, s, x.want)
		}
	}
	// It goes on after the researcher gave the lost work up.
	a := Activity{Start: start, Calls: []Call{read, bare("unverified", "")}, Cost: Cost{Unknown: 4}}
	r := begin(night(t, nil, item("a", takes(60, 10))), map[string]Activity{"a": a})
	r.gaps = []Interval{{Reason: "asleep", From: after(-60), To: after(-30)}, {Reason: "network_offline", From: after(-90)}}
	results, _, got := r.at(t, after(2))
	if got != "a wait unverified" || len(results["a"].Intervals) != 0 {
		t.Errorf("%s, %+v", got, results["a"].Intervals)
	}
	a.Calls = []Call{read, bare("exited", "abandoned")}
	r.work["a"] = a
	if results, _, got = r.at(t, after(3)); got != "a continue" || Tally(r.p, results) != (Ledger{Unknown: 4, Committed: 6, Ordinary: 10}) {
		t.Errorf("%s, %+v", got, Tally(r.p, results))
	}
}

func TestStopKeepsWhoHadMetTheExit(t *testing.T) {
	read := call("describe_run", run("base"))
	p := night(t, priced(100, 2), item("a", takes(60, 10), leaves(Exit{Kind: "tool_calls", Max: 1})), item("b", takes(60, 10)))
	r := begin(p, map[string]Activity{"a": {Start: start, Calls: []Call{read, flight("a", 1)}}, "b": {Start: start, Calls: []Call{read, flight("b", 1)}}})
	r.cut, r.gaps = true, []Interval{{Reason: "workspace_offline", From: after(2)}}
	_, d, _ := r.at(t, after(2))
	b, e := json.Marshal(d.Record)
	if e != nil || !strings.Contains(string(b), `"reached":["a"]`) || errors.Is(e, ErrState) {
		t.Errorf("%s %v", b, e)
	}
	if got := fmt.Sprint(d.Force[0].InFlight); got != "[a b]" {
		t.Errorf("under way: %s", got)
	}
}
