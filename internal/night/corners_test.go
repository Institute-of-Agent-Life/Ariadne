package night

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// The workspace goes away twice while the same work runs.
func TestEachInterruptionIsAnotherStop(t *testing.T) {
	read, turn := call("describe_run", run("base")), flight("t", 1)
	p := night(t, nil, item("a", takes(60, 10), leaves(Exit{Kind: "micros", Max: 2})), item("b", follows("a")))
	r := begin(p, map[string]Activity{"a": {Start: start, Calls: []Call{read, turn}, Cost: Cost{Committed: 2}}})
	say := func(minute, records int, want string) {
		t.Helper()
		results, _, got := r.at(t, after(minute))
		if got != want || strings.Count(r.records(), "plan ") != records {
			t.Errorf("minute %d: %s (%s), want %s, recorded %s", minute, got, results["a"].Status, want, r.records())
		}
	}
	const gone = "a stop workspace_offline, b stop workspace_offline"
	r.cut, r.gaps = true, []Interval{{Reason: "workspace_offline", From: after(2)}}
	say(2, 1, gone)
	say(3, 1, gone)
	r.cut, r.gaps[0].To = false, after(4)
	say(4, 1, "a wait workspace_offline, b wait dependency_pending")
	r.cut, r.gaps = true, append(r.gaps, Interval{Reason: "workspace_offline", From: after(5)})
	say(5, 2, gone)
	turn.Exec, turn.Outcome, turn.End = "exited", "succeeded", after(6)
	r.work["a"] = Activity{Start: start, Calls: []Call{read, turn}, Cost: Cost{Settled: 2}}
	say(6, 2, gone)
	r.cut, r.gaps[1].To = false, after(7)
	for minute := 7; minute < 10; minute++ {
		say(minute, 2, "a stop workspace_offline, b stop dependency_pending")
	}
}

// The time without the network or a volume is used up. What follows it, while the
// item waits for a place, is not.
func TestTimeWithoutTheNetworkCounts(t *testing.T) {
	turn := flight("t", 0)
	turn.Needs = Needs{Network: true, Volumes: []string{"disk"}}
	over := turn
	over.Exec, over.Outcome, over.End = "exited", "succeeded", after(8)
	read := call("describe_run", run("base"))
	gap := func(reason, target string, from, to int) Interval {
		return Interval{Reason: reason, Target: target, From: after(from), To: after(to)}
	}
	for name, away := range map[string]Interval{"network": gap("network_offline", "", 1, 8), "volume": gap("volume_offline", "disk", 1, 8)} {
		for how, x := range map[string]struct {
			limit int64
			exit  Exit
			more  []Interval
			want  string // at minute 8, and at 30 without a place
		}{
			"limit":           {5, Exit{Kind: "tool_calls", Max: 60}, nil, "stopped budget_exhausted, stopped budget_exhausted"},
			"exit":            {60, Exit{Kind: "minutes", Max: 5}, nil, "no_hit no_hit, no_hit no_hit"},
			"time left":       {9, Exit{Kind: "tool_calls", Max: 60}, nil, "running slot, running slot"},
			"asleep as well":  {7, Exit{Kind: "tool_calls", Max: 60}, []Interval{gap("asleep", "", 3, 5)}, "running slot, running slot"},
			"but not so long": {6, Exit{Kind: "tool_calls", Max: 60}, []Interval{gap("asleep", "", 3, 5)}, "stopped budget_exhausted, stopped budget_exhausted"},
			"away again":      {12, Exit{Kind: "tool_calls", Max: 60}, []Interval{gap(away.Reason, away.Target, 10, 14)}, "running slot, stopped budget_exhausted"},
			"not so long":     {13, Exit{Kind: "tool_calls", Max: 60}, []Interval{gap(away.Reason, away.Target, 10, 14)}, "running slot, running slot"},
			"another volume":  {9, Exit{Kind: "tool_calls", Max: 60}, []Interval{gap("volume_offline", "other", 7, 20)}, "running slot, running slot"},
		} {
			r := begin(night(t, nil, item("a", takes(x.limit, 10), leaves(x.exit))), map[string]Activity{"a": {Start: start, Calls: []Call{read, turn}}})
			r.gaps = []Interval{{Reason: away.Reason, Target: away.Target, From: away.From}}
			r.at(t, after(2))
			if got := r.records(); got != "place a "+away.Reason {
				t.Fatalf("%s, %s: recorded %s", name, how, got)
			}
			if results, _, _ := r.at(t, after(4)); results["a"].Suspended != 0 {
				t.Errorf("%s, %s: %s do not count while it is away", name, how, results["a"].Suspended)
			}
			r.gaps, r.limit = append([]Interval{away}, x.more...), 0
			r.work["a"] = Activity{Start: start, Calls: []Call{read, over}}
			var got []string
			for _, minute := range []int{8, 30} {
				results, _, _ := r.at(t, after(minute))
				got = append(got, results["a"].Status+" "+results["a"].reason())
			}
			if s := strings.Join(got, ", "); s != x.want {
				t.Errorf("%s, %s: %s, want %s", name, how, s, x.want)
			}
		}
	}
}

// A record that contradicts itself or the plan is as good as none.
func TestContradictionsAreNotBelieved(t *testing.T) {
	version := func(n int) func(*Plan) { return func(p *Plan) { p.Version, p.Budget = n, Budget{10, 0} } }
	p, next := night(t, version(1), item("a", both), item("b", follows("a"))), night(t, version(2), item("a", both), item("b", follows("a")))
	b, o, foreign := run("base"), run("other"), Unit{Kind: "preview", Job: "job-q", PreviewSHA256: hash("q")}
	runs, reads := Activity{Start: start, Calls: []Call{call("describe_run", b), flight("t", 1)}}, Activity{Start: start, Closed: true, Calls: []Call{call("contrast", b)}}
	hits := Activity{Start: start, Closed: true, Calls: []Call{call("contrast", b, o)}}
	for name, x := range map[string]struct {
		from   Activity
		change func(*Result)
	}{
		"no hit, still working":       {runs, func(r *Result) { r.Status = "no_hit" }},
		"insufficient, still working": {runs, func(r *Result) { r.Status = "insufficient" }},
		"failed, still working":       {runs, func(r *Result) { r.Status = "failed" }},
		"evidence, still working":     {hits, func(r *Result) { r.InFlight = 1 }},
		"no hit, half read":           {reads, func(r *Result) { r.Status = "no_hit" }},
		"no hit, and a hit":           {hits, func(r *Result) { r.Status = "no_hit" }},
		"insufficient, and a hit":     {hits, func(r *Result) { r.Status = "insufficient" }},
		"failed, and a hit":           {hits, func(r *Result) { r.Status = "failed" }},
		"evidence without a hit":      {reads, func(r *Result) { r.Status = "evidence" }},
		"a hit that nothing shows":    {reads, func(r *Result) { r.Status, r.Hits = "evidence", []Claim{{"c1", o}} }},
		"a hit less":                  {hits, func(r *Result) { r.Status, r.Hits = "no_hit", nil }},
		"more read than was":          {reads, func(r *Result) { r.Status, r.Covered = "no_hit", 2 }},
		"a smaller scope":             {reads, func(r *Result) { r.Status, r.Scope = "no_hit", 1 }},
		"read twice":                  {reads, func(r *Result) { r.Status, r.Covered, r.Reads = "no_hit", 2, append(slices.Clone(r.Reads), r.Reads...) }},
		"read outside":                {hits, func(r *Result) { r.Reads = slices.Clone(r.Reads); r.Reads[0].Unit = run("third") }},
		"read outside, as its own": {hits, func(r *Result) {
			r.Reads = slices.Clone(r.Reads)
			r.Reads[0].Unit, r.Covered, r.Previews = run("third"), 1, []Unit{run("third")}
		}},
		"the preview of another item": {hits, func(r *Result) { r.Reads = slices.Clone(r.Reads); r.Reads[0].Unit, r.Covered = foreign, 1 }},
		"part of a run":               {hits, func(r *Result) { r.Reads = slices.Clone(r.Reads); r.Reads[0].Unit = pick(b, "s1") }},
	} {
		s := Scene{Phase: "active", Now: after(2)}
		results, e := assess(t, p, map[string]Activity{"a": x.from, "b": {}}, facts(nil), s)
		if e != nil {
			t.Fatal(name, e)
		}
		bad := results["a"]
		x.change(&bad)
		results["a"] = bad
		if l := Tally(p, results); l.Committed != 10 || l.Settled != 0 {
			t.Errorf("%s: %+v is set aside", name, l)
		}
		now := scene(p, 2)
		now.Results = results
		if d, got := decide(t, p, now); len(d.Dispatch) != 0 || !strings.HasPrefix(got, "a stop unreadable") {
			t.Errorf("%s: %s", name, got)
		}
		if f, e := Predict(p, Estimates(p, nil), results, Ledger{}, after(2)); e != nil || len(f.Order) != 0 {
			t.Errorf("%s: forecast %v %v", name, f.Order, e)
		}
		if y := Reconcile(p, results, nil, nil); y.Complete || y.Items[0].Result != nil || len(y.Counterexamples) != 0 {
			t.Errorf("%s: told as %+v", name, y.Items[0])
		}
		if c, e := Carry([]Past{{p, results, map[string][]string{"a": {"exited"}, "b": {}}}}, next); e != nil || len(c) != 0 {
			t.Errorf("%s: takes over %+v %v", name, c, e)
		}
	}
	// What a stored entry names outside of the scope is not read either.
	one := night(t, nil, item("a"))
	results, e := assess(t, one, map[string]Activity{"a": {Carried: &Carried{Item: "a", From: "np-0123456789abcdef@0", Reads: []Unit{o}, Calls: 60}}}, facts(nil), Scene{Phase: "active", Now: after(1)})
	if r := results["a"]; e != nil || len(r.Hits) != 0 || len(r.Reads) != 0 {
		t.Errorf("another run is evidence: %s %+v %v", r.Status, r.Reads, e)
	}
}

// Without any money an item does not begin. What it took over may be enough.
func TestNothingToSpendStartsNothing(t *testing.T) {
	free := func(i *Item) { i.Budget = Limits{0, 5}; i.Exit = []Exit{{Kind: "tool_calls", Max: 60}} }
	p := night(t, nil, item("a", free), item("b", follows("a")), item("c"))
	if d, got := decide(t, p, scene(p, 0)); got != "a stop budget_exhausted, b wait dependency_pending, c dispatch" {
		t.Errorf("%s, starts %v", got, d.Dispatch)
	}
	f, e := Predict(p, Estimates(p, nil), Fresh(p), Ledger{}, start)
	if e != nil || strings.Join(f.Order, " ") != "c" || f.Deferred["a"] != "budget_exhausted" || !f.Finish["a"].IsZero() {
		t.Errorf("forecast %v, %v, %v", f.Order, f.Deferred, e)
	}
	r := begin(p, nil)
	for minute := range 3 {
		results, _, got := r.at(t, after(minute))
		if got != "a stop budget_exhausted, b stop dependency_pending, c dispatch" || results["a"].Status != "blocked" {
			t.Errorf("minute %d: %s, %s", minute, got, results["a"].Status)
		}
	}
	if got := r.records(); got != "item a budget_exhausted" {
		t.Errorf("recorded %s", got)
	}

	hit := leaves(Exit{Kind: "verified_claims", Count: 1})
	kept := Carried{Item: "b", From: "np-0123456789abcdef@0", Reads: []Unit{run("other")}, Calls: 1, End: after(-60)}
	q := night(t, nil, item("a"), item("b", free, both, hit, follows("a")), item("c", follows("b")))
	r = begin(q, map[string]Activity{"b": {Carried: &kept}})
	results, _, got := r.at(t, start)
	if got != "a dispatch, b wait dependency_pending, c wait dependency_pending" {
		t.Errorf("taken over: %s", got)
	}
	if f, e = Predict(q, Estimates(q, nil), results, Ledger{}, start); e != nil || strings.Join(f.Order, " ") != "a c" {
		t.Errorf("taken over: forecast %v %v", f.Order, e)
	}
	r.work["a"] = Activity{Start: start, Closed: true, Calls: []Call{call("describe_run", run("base"))}}
	if _, _, got = r.at(t, after(1)); got != "a done no_hit, b done evidence, c dispatch" {
		t.Errorf("taken over, then: %s", got)
	}
}

// When the money is gone, what runs still ends, and so does what needs none.
func TestForecastGoesOnWithoutMoney(t *testing.T) {
	plan := func(micros int64, items ...Item) Plan {
		return night(t, func(p *Plan) {
			p.Budget, p.Deadlines = Budget{micros, 0}, []Deadline{{"d", "submission", true, after(10)}}
		}, items...)
	}
	kept := Carried{Item: "c", From: "np-0123456789abcdef@0", Reads: []Unit{run("other")}, Calls: 1, End: after(-60)}
	a, x := item("a", takes(5, 10), func(i *Item) { i.Must = true }), item("x", takes(1, 1))
	c := item("c", both, leaves(Exit{Kind: "verified_claims", Count: 1}), follows("a"), due("d"))
	look := func(p Plan) (Forecast, map[string]Result) {
		t.Helper()
		work := map[string]Activity{}
		for _, i := range p.Items {
			work[i.ID] = Activity{}
		}
		work["c"] = Activity{Carried: &kept}
		results, e := assess(t, p, work, facts(nil), Scene{Phase: "active", Now: start})
		if e != nil {
			t.Fatal(e)
		}
		f, e := Predict(p, Estimates(p, nil), results, Ledger{}, start)
		if e != nil {
			t.Fatal(e)
		}
		return f, results
	}
	p := plan(10, a, c, x, item("y", takes(1, 1), follows("a")))
	f, results := look(p)
	if strings.Join(f.Order, " ") != "a" || !f.Finish["a"].Equal(after(5)) || !f.Finish["c"].Equal(after(5)) || !Dues(p, f, results)[0].kept() {
		t.Errorf("order %v, finish %v, %+v", f.Order, f.Finish, Dues(p, f, results))
	}
	if !maps.Equal(f.Deferred, map[string]string{"x": "budget_exhausted", "y": "budget_exhausted"}) || len(f.Stops) != 1 || f.Stops[0].Reason != "budget_exhausted" || !f.Stops[0].At.Equal(start) {
		t.Errorf("deferred %v, stops %+v", f.Deferred, f.Stops)
	}
	// What still ran at the end of the window leaves the others open.
	long := a
	long.Budget.MaxMinutes = 600
	if f, _ = look(plan(10, long, c, x)); len(f.Stops) != 1 || !f.Finish["a"].Equal(after(600)) || !maps.Equal(f.Deferred, map[string]string{"x": "budget_exhausted", "c": "window_end"}) {
		t.Errorf("deferred %v, stops %+v", f.Deferred, f.Stops)
	}
	// Nothing runs any more, and one item waits only for another that has no money.
	rich := item("a", takes(5, 11))
	if f, _ = look(plan(10, rich, c, x)); strings.Join(f.Order, " ") != "x" || !maps.Equal(f.Deferred, map[string]string{"a": "budget_exhausted", "c": "dependency_pending"}) || len(f.Stops) != 1 {
		t.Errorf("order %v, deferred %v, stops %+v", f.Order, f.Deferred, f.Stops)
	}
	// Nor has one that could be paid, but waits for one that cannot.
	if f, _ = look(plan(10, rich, c, item("y", takes(1, 1), follows("a")))); len(f.Order) != 0 || !maps.Equal(f.Deferred, map[string]string{"a": "budget_exhausted", "c": "dependency_pending", "y": "dependency_pending"}) || len(f.Stops) != 1 {
		t.Errorf("order %v, deferred %v, stops %+v", f.Order, f.Deferred, f.Stops)
	}
	// One of the two that it waits for is done already.
	p = plan(20, a, item("x", takes(5, 10)), item("c", both, leaves(Exit{Kind: "verified_claims", Count: 1}), follows("a", "x"), due("d")))
	early := call("describe_run", run("base"))
	early.End = after(3)
	results, e := assess(t, p, map[string]Activity{"a": {Start: start, Closed: true, Calls: []Call{early}}, "x": {}, "c": {Carried: &kept}}, facts(nil), Scene{Phase: "active", Now: after(3)})
	if e != nil {
		t.Fatal(e)
	}
	if f, e = Predict(p, Estimates(p, nil), results, Ledger{}, after(3)); e != nil || !f.Finish["c"].Equal(after(8)) {
		t.Errorf("finish %v %v", f.Finish, e)
	}

	// Nobody knows when the evidence was found. Others may go on, and no time is given.
	kept.End = time.Time{}
	p = plan(20, a, c, item("z", takes(1, 1), follows("c")))
	f, results = look(p)
	if _, told := f.Finish["c"]; told || strings.Join(f.Order, " ") != "a z" || !f.Start["z"].Equal(after(5)) {
		t.Errorf("order %v, start %v, finish %v", f.Order, f.Start, f.Finish)
	}
	want := fmt.Sprint([]string{"c"})
	if d := Dues(p, f, results)[0]; fmt.Sprint(d.Unfinished) != want {
		t.Errorf("forecast: %+v", d)
	}
	read := call("describe_run", run("base"))
	read.End = after(5)
	results, e = assess(t, p, map[string]Activity{"a": {Start: start, Closed: true, Calls: []Call{read}}, "c": {Carried: &kept}, "z": {}}, facts(nil), Scene{Phase: "active", Now: after(5)})
	if d := Dues(p, f, results)[0]; e != nil || results["c"].Status != "evidence" || fmt.Sprint(d.Unfinished) != want {
		t.Errorf("then: %+v %v", d, e)
	}
}

// One that is given a number of minutes ends when they are over, whoever asks when.
func TestMinutesEndWhenTheyAreOver(t *testing.T) {
	read := call("describe_run", run("base"))
	read.End = after(1)
	p := night(t, func(p *Plan) {
		p.Deadlines = []Deadline{{"d", "submission", true, after(5)}}
	}, item("a", takes(60, 10), func(i *Item) { i.Exit = []Exit{{Kind: "minutes", Max: 10}, {Kind: "minutes", Max: 30}} }, due("d")))
	gap := func(reason string, from, to int) Interval {
		return Interval{Reason: reason, From: after(from), To: after(to)}
	}
	last := step("n", 9, 12)
	open := last
	open.End = time.Time{}
	for name, x := range map[string]struct {
		calls  []Call
		gaps   []Interval
		closed bool
		end    int // -1 when nobody knows
	}{
		"nothing in between":     {calls: []Call{read}, end: 10},
		"asleep":                 {calls: []Call{read}, gaps: []Interval{gap("asleep", 3, 7)}, end: 14},
		"asleep twice":           {calls: []Call{read}, gaps: []Interval{gap("core_down", 12, 13), gap("asleep", 3, 7), gap("workspace_offline", 5, 9)}, end: 17},
		"asleep after it":        {calls: []Call{read}, gaps: []Interval{gap("asleep", 10, 30)}, end: 10},
		"without the network":    {calls: []Call{read}, gaps: []Interval{gap("network_offline", 3, 7)}, end: 10},
		"the last work is later": {calls: []Call{read, last}, end: 12},
		"an end is missing":      {calls: []Call{read, open}, end: -1},
		"stopped by itself":      {calls: []Call{read}, closed: true, end: 1},
	} {
		for _, minute := range []int{5, 40, 41, 300, 540, 2000} {
			a := map[string]Activity{"a": {Start: start, Calls: x.calls, Closed: x.closed}}
			results, e := assess(t, p, a, facts(nil), Scene{Phase: "active", Now: after(minute), Interruptions: x.gaps})
			if e != nil {
				t.Fatal(e)
			}
			if minute == 5 && !x.closed {
				if results["a"].Status != "running" && results["a"].Status != "offline" {
					t.Errorf("%s: %s after five minutes", name, results["a"].Status)
				}
				continue
			}
			end, d := results["a"].End, Dues(p, Forecast{}, results)[0]
			if want := after(x.end); results["a"].Status != "no_hit" || x.end < 0 != end.IsZero() || x.end >= 0 && !end.Equal(want) || d.kept() != (x.end == 1) {
				t.Errorf("%s, asked at %d: %s, ended %s, %+v", name, minute, results["a"].Status, stamp(end), d)
			}
		}
	}
	// Another exit condition that is met as well was met by the work.
	q := night(t, nil, item("a", takes(60, 10), func(i *Item) { i.Exit = []Exit{{Kind: "minutes", Max: 10}, {Kind: "tool_calls", Max: 1}} }))
	for _, minute := range []int{2, 20} {
		results, e := assess(t, q, map[string]Activity{"a": {Start: start, Calls: []Call{read}}}, facts(nil), Scene{Phase: "active", Now: after(minute)})
		if e != nil || !results["a"].End.Equal(after(1)) {
			t.Errorf("asked at %d: ended %s, %v", minute, stamp(results["a"].End), e)
		}
	}
}

// Work that was given up before it was sent is no call.
func TestOnlyWhatWasSentIsACall(t *testing.T) {
	read, second := call("describe_run", run("base")), call("note")
	p := night(t, nil, item("a", takes(60, 10), leaves(Exit{Kind: "tool_calls", Max: 2})))
	for name, x := range map[string]struct {
		exec, outcome string
		calls         int
		want          string
	}{
		"reserved":         {"reserved", "", 1, "a continue"},
		"never sent":       {"abandoned", "abandoned", 1, "a continue"},
		"sent, given up":   {"exited", "abandoned", 2, "a done no_hit"},
		"refused":          {"exited", "blocked", 2, "a done failed"},
		"sent and it went": {"exited", "succeeded", 2, "a done no_hit"},
	} {
		c := second
		c.Exec, c.Outcome = x.exec, x.outcome
		if !c.worked() {
			c.Start, c.End, c.Response = time.Time{}, time.Time{}, ""
		}
		results, _, got := begin(p, map[string]Activity{"a": {Start: start, Calls: []Call{read, c}}}).at(t, after(2))
		if results["a"].Calls != x.calls || got != x.want {
			t.Errorf("%s: %d calls, %s, want %d, %s", name, results["a"].Calls, got, x.calls, x.want)
		}
		if x.exec != "abandoned" {
			continue
		}
		// Nor does the next version count it.
		next := p
		next.Version = 2
		closed, e := assess(t, p, map[string]Activity{"a": {Start: start, Closed: true, Calls: []Call{read, c}}}, facts(nil), Scene{Phase: "active", Now: after(2)})
		if e != nil {
			t.Fatal(e)
		}
		if taken, e := Carry([]Past{{p, closed, map[string][]string{"a": {"exited", "abandoned"}}}}, next); e != nil || taken["a"].Calls != 1 {
			t.Errorf("%s: carried %+v %v", name, taken, e)
		}
	}
}

// Everything that Assess gives is believed, whatever happened on the way, and what the
// next version takes over from it as well. assess holds each result against that.
func TestWhatAssessGivesIsBelieved(t *testing.T) {
	b, o := run("base"), run("other")
	preview, foreign := Unit{Kind: "preview", Job: "job-p", PreviewSHA256: hash("p")}, Unit{Kind: "preview", Job: "job-q", PreviewSHA256: hash("q")}
	own := call("preview")
	own.Role, own.Preview = "preview", &preview
	last := func(exec, outcome string) []Call {
		c := flight("t", 1)
		if c.Exec, c.Outcome = exec, outcome; exec != "started" {
			c.End = after(2)
		}
		c.Needs.Network = true
		return []Call{c}
	}
	begun := []Activity{}
	for _, read := range [][]Call{nil, {call("describe_run", b)}, {call("contrast", b, o)}, {own, call("contrast", b, preview, foreign, run("third"))}} {
		for _, end := range [][]Call{nil, last("started", ""), last("unverified", ""), last("abandoned", "abandoned"), last("exited", "failed"), last("exited", "blocked"), last("exited", "abandoned")} {
			for _, a := range []Activity{{}, {Closed: true}, {Report: says("no_hit", Claim{"c1", preview}, Claim{"c1", b})}, {Waiting: "unknown_price"}, {Cost: Cost{Settled: 10}}} {
				a.Start, a.Calls = start, slices.Concat(read, end)
				begun = append(begun, a)
			}
		}
	}
	scenes := func(p Plan) (out []Scene) {
		stop := func(scope, target, reason string) []Stop {
			return []Stop{{Batch: p.Batch(), Scope: scope, Target: target, Reason: reason, At: after(1)}}
		}
		gap := func(reason string, to time.Time) []Interval {
			return []Interval{{Reason: reason, From: after(1), To: to}}
		}
		for _, s := range []Scene{
			{}, {Interruptions: gap("network_offline", time.Time{})}, {Stops: stop("item", "a", "budget_exhausted")},
			{Stops: stop("plan", p.ID, "workspace_offline"), Interruptions: gap("workspace_offline", after(2))},
			{Stops: stop("place", "a", "network_offline"), Interruptions: gap("network_offline", after(2))},
		} {
			for _, phase := range []string{"superseded", "ended", "active"} {
				if s.Phase, s.Now = phase, after(4); phase == "ended" {
					s.Now = after(600)
				}
				out = append(out, s)
			}
		}
		return out
	}
	preview1 := map[string]string{"job-p" + estimateOf: "-1", "job-p" + errorOf: "0.01"}
	seen := map[string]int{}
	for _, exit := range []Exit{{Kind: "verified_claims", Count: 1}, {Kind: "minutes", Max: 3}, {Kind: "tool_calls", Max: 2}} {
		first := night(t, nil, item("a", both, leaves(exit)), item("b", both, leaves(exit), follows("a"), onward))
		second, third := first, first
		second.Version, third.Version = 2, 3
		// play assesses a version in every scene, and then what the next one takes over.
		var play func(p Plan, work map[string]Activity, more ...Plan)
		play = func(p Plan, work map[string]Activity, more ...Plan) {
			for _, ev := range []Evidence{output{}, away{facts(nil)}, facts(map[string]string{"run-other" + estimateOf: "0.1"}), facts(preview1)} {
				var results map[string]Result
				for _, s := range scenes(p) {
					var e error
					if results, e = assess(t, p, work, ev, s); e != nil {
						t.Fatal(e)
					}
					for _, r := range results {
						seen[r.Status]++
						if slices.ContainsFunc(r.Hits, func(c Claim) bool { return c.Unit.Kind == "preview" }) {
							seen["preview of version "+fmt.Sprint(p.Version)]++
						}
					}
				}
				if len(more) == 0 {
					continue
				}
				taken, e := Carry([]Past{{p, results, map[string][]string{"a": {"exited"}, "b": {}}}}, more[0])
				if e != nil {
					t.Fatal(e)
				}
				next := map[string]Activity{"a": {}, "b": {}}
				for id, c := range taken {
					next[id] = Activity{Carried: &c}
				}
				if len(taken) > 0 {
					play(more[0], next, more[1:]...)
				}
			}
		}
		for _, a := range begun {
			play(first, map[string]Activity{"a": a, "b": {Carried: &Carried{Item: "b", From: "np-0123456789abcdef@0", Reads: []Unit{b, o, run("third")}, Calls: 1, End: after(-9)}}}, second, third)
		}
	}
	for _, what := range append(slices.Collect(maps.Keys(section)), "preview of version 1", "preview of version 2", "preview of version 3") {
		if seen[what] == 0 {
			t.Errorf("no %s among %v", what, seen)
		}
	}
}
