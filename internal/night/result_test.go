package night

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	estimateOf = "/out/model.json/inference/estimate"
	errorOf    = "/out/model.json/inference/se"
	intervalOf = "/out/model.json/inference/ci"
)

// facts are outputs in which the two runs have opposite signs and are precise.
func facts(change map[string]string) output {
	o := output{
		"run-base" + estimateOf: "0.1", "run-base" + errorOf: "0.01", "run-base" + intervalOf: "[0.05,0.15]",
		"run-other" + estimateOf: "-0.1", "run-other" + errorOf: "0.01", "run-other" + intervalOf: "[-0.15,-0.05]",
	}
	maps.Copy(o, change)
	return o
}

func call(tool string, units ...Unit) Call {
	return Call{Job: "job-" + tool, Role: "tool_call", Tool: tool, Units: units, Exec: "exited", Outcome: "succeeded", Response: hash("answer"), Start: start, End: start}
}

func says(verdict string, claims ...Claim) *Report {
	return &Report{Verdict: verdict, Claims: claims, Speculation: []string{}}
}

// one assesses a plan with a single item.
func one(t *testing.T, i Item, a Activity, ev Evidence, s Scene) Result {
	t.Helper()
	if s.Phase == "" {
		s.Phase = "active"
	}
	if s.Now.IsZero() {
		s.Now = after(2)
	}
	out, e := assess(t, night(t, nil, i), map[string]Activity{i.ID: a}, ev, s)
	if e != nil {
		t.Fatal(e)
	}
	return out[i.ID]
}

func both(i *Item) { i.Scope.Units = []Unit{run("base"), run("other")} }

func TestChecksAreDecidedExactly(t *testing.T) {
	for _, x := range []struct{ op, value, base, want string }{
		{"<", "1", "2", True}, {"<", "2", "2", False}, {"<=", "2", "2", True}, {"<=", "2.1", "2", False},
		{">", "2.1", "2", True}, {">", "2", "2", False}, {">=", "2", "2", True}, {">=", "1", "2", False},
		{"=", "0.3000000001", "0.3", True}, {"=", "0.300000001", "0.3", True}, {"=", "0.3000000011", "0.3", False},
		{"!=", "0.3000000001", "0.3", False}, {"!=", "0.31", "0.3", True},
		{"sign_differs", "-0.1", "0.1", True}, {"sign_differs", "0.2", "0.1", False}, {"sign_differs", "0", "0.1", True},
		{">", "0.30000000000000000001", "0.3", True}, {"<", "-1e-7", "0", True},
		{"<", `"1"`, "2", Undecidable}, {"<", "null", "2", Undecidable}, {"<", "true", "2", Undecidable}, {"<", "[1]", "2", Undecidable},
		{"<", "1", "null", Undecidable}, {"<", "1e999999999", "2", Undecidable}, {"<", "1e-401", "2", Undecidable}, {">", "1e401", "2", Undecidable}, {">", "1e400", "2", True}, {"<", `"1"`, "2", Undecidable}, {"<", "", "2", Undecidable},
		{"ci_excludes_zero", "[0.1,0.2]", "0", True}, {"ci_excludes_zero", "[-0.2,-0.1]", "0", True}, {"ci_excludes_zero", "[-0.1,0.1]", "0", False},
		{"ci_excludes_zero", "[0,0.1]", "0", False}, {"ci_excludes_zero", "[0.2,0.1]", "0", Undecidable}, {"ci_excludes_zero", "[0.1]", "0", Undecidable},
		{"ci_excludes_zero", "[null,0.1]", "0", Undecidable}, {"ci_excludes_zero", "0.1", "0", Undecidable},
	} {
		c := item("a").Checks[0]
		c.Op = x.op
		ev := output{"run-other" + estimateOf: x.value, "run-base" + estimateOf: x.base}
		if got := evaluate(c, run("other"), ev); got != x.want {
			t.Errorf("%s %s %s is %s, want %s", x.value, x.op, x.base, got, x.want)
		}
	}
	if got := evaluate(item("a").Checks[0], run("other"), output{"run-base" + estimateOf: "1"}); got != Undecidable {
		t.Errorf("a missing field is %s", got)
	}
}

func TestClassFollowsTheEvidence(t *testing.T) {
	b, o := run("base"), run("other")
	preview := Unit{Kind: "preview", Job: "job-p", PreviewSHA256: hash("p")}
	silent := func(c Call) Call { c.Response = ""; return c }
	made := func(c Call) Call { c.Role, c.Preview = "preview", &preview; return c }
	for name, x := range map[string]struct {
		item   Item
		calls  []Call
		report *Report
		change map[string]string
		want   string
	}{
		"nothing read":                {item("a", both), nil, says("no_hit"), nil, "insufficient partial_search | "},
		"half read":                   {item("a", both), []Call{call("describe_run", b)}, says("no_hit"), nil, "insufficient partial_search | "},
		"all read, one holds":         {item("a", both), []Call{call("describe_run", b), call("describe_run", o)}, says("evidence", Claim{"c1", o}), nil, "evidence | "},
		"model missed it":             {item("a", both), []Call{call("contrast", b, o)}, says("no_hit"), nil, "evidence | unreported"},
		"all read, none holds":        {item("a"), []Call{call("describe_run", b)}, says("no_hit"), nil, "no_hit | "},
		"answer without a digest":     {item("a"), []Call{silent(call("describe_run", b))}, says("no_hit"), nil, "insufficient partial_search | "},
		"a note is not a read":        {item("a"), []Call{call("note", b)}, says("no_hit"), nil, "insufficient partial_search | "},
		"a selection is not the run":  {item("a"), []Call{call("describe_run", pick(b, "s1"))}, says("no_hit"), nil, "insufficient partial_search | "},
		"too imprecise":               {item("a"), []Call{call("describe_run", b)}, says("no_hit"), map[string]string{"run-base" + errorOf: "0.21"}, "insufficient precision | "},
		"as precise as asked":         {item("a"), []Call{call("describe_run", b)}, says("no_hit"), map[string]string{"run-base" + errorOf: "0.2"}, "no_hit | "},
		"precision unknown":           {item("a"), []Call{call("describe_run", b)}, says("no_hit"), map[string]string{"run-base" + errorOf: "null"}, "insufficient undecidable | "},
		"no precision asked":          {item("a", func(i *Item) { i.Precision = nil }), []Call{call("describe_run", b)}, says("no_hit"), map[string]string{"run-base" + errorOf: "null"}, "no_hit | "},
		"field missing":               {item("a", both), []Call{call("contrast", b, o)}, says("no_hit"), map[string]string{"run-other" + estimateOf: "null"}, "insufficient undecidable | "},
		"imprecise but it holds":      {item("a", both), []Call{call("contrast", b, o)}, says("no_hit"), map[string]string{"run-other" + errorOf: "9"}, "evidence | unreported"},
		"claim about an unread run":   {item("a", both), []Call{call("describe_run", b)}, says("evidence", Claim{"c1", o}), nil, "insufficient partial_search | no_valid_claim unread"},
		"claim outside":               {item("a"), []Call{call("describe_run", b)}, says("evidence", Claim{"c1", o}), nil, "no_hit | no_valid_claim outside"},
		"claim of its own making":     {item("a"), []Call{call("describe_run", b)}, says("evidence", Claim{"mine", b}), nil, "no_hit | no_valid_claim unknown_check"},
		"false claim":                 {item("a"), []Call{call("describe_run", b)}, says("evidence", Claim{"c1", b}), nil, "no_hit | no_valid_claim false false_claim"},
		"claim that cannot be judged": {item("a"), []Call{call("describe_run", b)}, says("evidence", Claim{"c1", b}), map[string]string{"run-base" + estimateOf: "null"}, "insufficient undecidable | no_valid_claim undecidable"},
		"one good claim of two":       {item("a", both), []Call{call("contrast", b, o)}, says("evidence", Claim{"c1", b}, Claim{"c1", o}), nil, "evidence | false false_claim"},
		"own preview without field":   {item("a"), []Call{call("describe_run", b), made(call("preview")), call("describe_run", preview)}, says("no_hit"), nil, "insufficient undecidable | "},
		"own preview does not cover":  {item("a"), []Call{made(call("preview")), call("describe_run", preview)}, says("no_hit"), map[string]string{"job-p" + estimateOf: "1", "job-p" + errorOf: "0"}, "insufficient partial_search | "},
		"own preview holds":           {item("a"), []Call{made(call("preview")), call("describe_run", preview)}, says("evidence", Claim{"c1", preview}), map[string]string{"job-p" + estimateOf: "-1"}, "evidence | "},
		"somebody else's preview":     {item("a"), []Call{call("describe_run", b), call("describe_run", preview)}, says("evidence", Claim{"c1", preview}), map[string]string{"job-p" + estimateOf: "-1"}, "no_hit | no_valid_claim outside"},
	} {
		r := one(t, x.item, Activity{Start: start, Calls: x.calls, Report: x.report}, facts(x.change), Scene{})
		got := strings.TrimSpace(r.Status+" "+strings.Join(r.Reasons, " ")) + " | " + strings.Join(r.Flags, " ")
		if len(r.Unreported) > 0 {
			got += "unreported"
		}
		for _, g := range r.Guesses {
			got = strings.TrimSuffix(got, " ") + " " + g.Why
		}
		if len(r.FalseClaims) > 0 {
			got += " false_claim"
		}
		if got != x.want {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
	}
}

func TestStateOfDispatchedItems(t *testing.T) {
	b := run("base")
	read := call("describe_run", b)
	flying := func(exec string, n Needs) Call {
		c := Call{Job: "turn", Role: "model_turn", Exec: exec, Start: after(1), Needs: n}
		if exec == "abandoned" {
			c.Outcome = exec
		}
		return c
	}
	failed := call("describe_run", b)
	failed.Outcome, failed.Error = "failed", "合成"
	forbidden := failed
	forbidden.Outcome = "blocked"
	gap := func(reason, target string, from, to int) Interval {
		return Interval{Reason: reason, Target: target, From: after(from), To: after(to)}
	}
	net, disk := Needs{Network: true}, Needs{Volumes: []string{"disk"}}
	limited := item("a", func(i *Item) { i.Exit = []Exit{{Kind: "tool_calls", Max: 1}} })
	stop := func(scope, target, reason string) []Stop {
		return []Stop{{Batch: "np-0123456789abcdef@1", Scope: scope, Target: target, Reason: reason, At: after(1)}}
	}
	for name, x := range map[string]struct {
		item Item
		a    Activity
		s    Scene
		want string
	}{
		"under way":                              {item("a"), Activity{Calls: []Call{flying("started", net)}}, Scene{}, "running"},
		"between two steps":                      {item("a"), Activity{Calls: []Call{read}}, Scene{}, "running"},
		"failed step, model goes on":             {item("a"), Activity{Calls: []Call{failed}}, Scene{}, "running"},
		"failed step, model has stopped":         {item("a"), Activity{Closed: true, Calls: []Call{failed}}, Scene{}, "failed tool_error"},
		"model stopped, no report":               {item("a"), Activity{Closed: true, Calls: []Call{read}}, Scene{}, "no_hit no_report"},
		"model said nothing":                     {item("a"), Activity{Closed: true}, Scene{}, "insufficient partial_search no_report"},
		"forbidden step":                         {item("a"), Activity{Closed: true, Calls: []Call{forbidden}}, Scene{}, "failed night_forbidden"},
		"report while a call runs":               {item("a"), Activity{Calls: []Call{read, flying("started", net)}, Report: says("no_hit")}, Scene{}, "running"},
		"second turn lost with network":          {item("a"), Activity{Calls: []Call{read, flying("unverified", net)}}, Scene{Interruptions: []Interval{gap("network_offline", "", 1, 9)}}, "offline network_offline"},
		"network back since":                     {item("a"), Activity{Calls: []Call{flying("started", net)}}, Scene{Now: after(8), Interruptions: []Interval{gap("network_offline", "", 2, 3)}}, "offline network_offline"},
		"network back before":                    {item("a"), Activity{Calls: []Call{flying("started", net)}}, Scene{Interruptions: []Interval{gap("network_offline", "", 0, 1)}}, "running"},
		"network lost, local work":               {item("a"), Activity{Calls: []Call{flying("started", disk)}}, Scene{Interruptions: []Interval{gap("network_offline", "", 0, 9)}}, "running"},
		"its volume lost":                        {item("a"), Activity{Calls: []Call{flying("started", disk)}}, Scene{Interruptions: []Interval{gap("volume_offline", "disk", 0, 9)}}, "offline volume_offline"},
		"another volume lost":                    {item("a"), Activity{Calls: []Call{flying("started", disk)}}, Scene{Interruptions: []Interval{gap("volume_offline", "other", 0, 9)}}, "running"},
		"its supplier silent":                    {item("a"), Activity{Calls: []Call{flying("started", net)}}, Scene{Interruptions: []Interval{gap("heartbeat_lost", "turn", 0, 9)}}, "offline heartbeat_lost"},
		"asleep":                                 {item("a"), Activity{Calls: []Call{flying("started", Needs{})}}, Scene{Interruptions: []Interval{gap("asleep", "", 1, 9)}}, "offline asleep"},
		"still open interruption":                {item("a"), Activity{Calls: []Call{flying("started", net)}}, Scene{Interruptions: []Interval{{Reason: "network_offline", From: after(0)}}}, "offline network_offline"},
		"unverified without a cause":             {item("a"), Activity{Calls: []Call{flying("unverified", net)}}, Scene{}, "blocked unverified"},
		"waiting for a decision":                 {item("a"), Activity{Calls: []Call{read}, Waiting: "needs_decision"}, Scene{}, "blocked needs_decision"},
		"still waiting, on record":               {item("a"), Activity{Calls: []Call{read}, Waiting: "needs_decision"}, Scene{Stops: stop("item", "a", "needs_decision")}, "blocked needs_decision"},
		"decided since":                          {item("a"), Activity{Calls: []Call{read}}, Scene{Stops: stop("item", "a", "needs_decision")}, "stopped needs_decision"},
		"stop of another item":                   {item("a"), Activity{Calls: []Call{read}}, Scene{Stops: stop("item", "b", "needs_decision")}, "running"},
		"stop of its channel":                    {item("a"), Activity{Calls: []Call{read}}, Scene{Stops: stop("channel", "model-a", "budget_exhausted")}, "stopped budget_exhausted"},
		"plan budget used up":                    {item("a"), Activity{Calls: []Call{read}}, Scene{Stops: stop("plan", "np-0123456789abcdef", "budget_exhausted")}, "running"},
		"window over":                            {item("a", takes(600, 10)), Activity{Calls: []Call{read}}, Scene{Now: after(540)}, "stopped window_end"},
		"own money used up":                      {item("a"), Activity{Calls: []Call{read}, Cost: Cost{Settled: 6, Unknown: 4}}, Scene{}, "stopped budget_exhausted"},
		"own time used up":                       {item("a"), Activity{Calls: []Call{read}}, Scene{Now: after(5)}, "stopped budget_exhausted"},
		"plan revoked":                           {item("a"), Activity{Calls: []Call{read}}, Scene{Phase: "revoked"}, "stopped revoked"},
		"exit reached without a report":          {limited, Activity{Calls: []Call{read}}, Scene{}, "no_hit no_report"},
		"money gone at the exit, call under way": {limited, Activity{Calls: []Call{read, flying("started", net)}, Cost: Cost{Settled: 10}}, Scene{}, "running"},
		"exit reached, call under way":           {limited, Activity{Calls: []Call{read, flying("started", net)}}, Scene{}, "running"},
		"abandoned step":                         {item("a"), Activity{Calls: []Call{read, flying("abandoned", net)}}, Scene{Interruptions: []Interval{gap("network_offline", "", 0, 9)}}, "running"},
	} {
		x.a.Start = start
		r := one(t, x.item, x.a, facts(nil), x.s)
		got := strings.Join(append(append([]string{r.Status}, r.Reasons...), r.Flags...), " ")
		if got != x.want {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
		if r.Status == "offline" && len(r.Intervals) != 1 {
			t.Errorf("%s: no interval given", name)
		}
	}
	// Evidence that was read before the loss is kept.
	r := one(t, item("a"), Activity{Start: start, Calls: []Call{read, flying("unverified", net)}}, facts(nil), Scene{Interruptions: []Interval{gap("network_offline", "", 1, 9)}})
	if r.Covered != 1 || len(r.Reads) != 1 || r.InFlight != 1 {
		t.Errorf("partial evidence is gone: %+v", r)
	}
	// What was cut off stays cut off when it is looked at the next day.
	late := item("a", takes(60, 10), func(i *Item) { i.Exit = []Exit{{Kind: "minutes", Max: 60}} })
	for _, now := range []int{540, 2000} {
		if r = one(t, late, Activity{Start: after(530), Calls: []Call{read}}, facts(nil), Scene{Now: after(now)}); r.Status != "stopped" || r.reason() != "window_end" {
			t.Errorf("seen at %d: %s %v", now, r.Status, r.Reasons)
		}
	}
}

func TestFailureDoesNotUndoEvidence(t *testing.T) {
	b, o := run("base"), run("other")
	broken := call("describe_run", b)
	broken.Job, broken.Outcome, broken.Error = "job-broken", "failed", "合成"
	forbidden := broken
	forbidden.Outcome = "blocked"
	for name, x := range map[string]struct {
		calls []Call
		ev    Evidence
		want  string
	}{
		"a hit before":        {[]Call{call("describe_run", o), broken}, facts(nil), "evidence delivered call_failed no_report"},
		"a hit, then refused": {[]Call{call("describe_run", o), forbidden}, facts(nil), "evidence delivered call_failed no_report"},
		"no hit before":       {[]Call{call("describe_run", b), broken}, facts(nil), "failed fault"},
		"cannot be looked up": {[]Call{call("describe_run", o), broken}, away{facts(nil)}, "offline fault call_failed no_report"},
	} {
		i := item("a", both)
		r := one(t, i, Activity{Start: start, Closed: true, Calls: x.calls}, x.ev, Scene{})
		e := Reconcile(night(t, nil, i), map[string]Result{"a": r}, nil, nil).Items[0]
		if got := strings.Join(append([]string{e.Result.Status, e.Section}, e.Result.Flags...), " "); got != x.want {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
		if f := e.Result.Failure; f == nil || *f != (Failure{"job-broken", "describe_run", "合成"}) {
			t.Errorf("%s: the failure is gone: %+v", name, f)
		}
	}
}

func TestSuspendedTimeIsNotUsed(t *testing.T) {
	gap := func(reason string, from, to int) Interval {
		return Interval{Reason: reason, From: after(from), To: after(to)}
	}
	done := []Call{call("note")}
	for name, x := range map[string]struct {
		from, now int
		gaps      []Interval
		want      int
	}{
		"nothing":            {0, 50, nil, 0},
		"asleep":             {0, 50, []Interval{gap("asleep", 10, 30)}, 20},
		"core down":          {0, 50, []Interval{gap("core_down", 10, 30)}, 20},
		"workspace gone":     {0, 50, []Interval{gap("workspace_offline", 10, 30)}, 20},
		"network and others": {0, 50, []Interval{gap("network_offline", 10, 30), gap("volume_offline", 10, 30), gap("heartbeat_lost", 10, 30), gap("yield", 10, 30)}, 0},
		"overlapping":        {0, 50, []Interval{gap("core_down", 25, 40), gap("asleep", 10, 30), gap("workspace_offline", 12, 15)}, 30},
		"twice":              {0, 50, []Interval{gap("asleep", 10, 20), gap("core_down", 30, 35)}, 15},
		"before the start":   {20, 50, []Interval{gap("asleep", 5, 10)}, 0},
		"across the start":   {20, 50, []Interval{gap("asleep", 5, 30)}, 10},
		"still going on":     {0, 50, []Interval{{Reason: "asleep", From: after(35)}}, 15},
		"after now":          {0, 50, []Interval{gap("asleep", 45, 70)}, 5},
		"after the window":   {500, 700, []Interval{gap("asleep", 530, 650)}, 10},
	} {
		r := one(t, item("a", takes(600, 10)), Activity{Start: after(x.from), Calls: done}, facts(nil), Scene{Now: after(x.now), Interruptions: x.gaps})
		if r.Suspended != time.Duration(x.want)*time.Minute {
			t.Errorf("%s: %s, want %d minutes", name, r.Suspended, x.want)
		}
	}

	// Two hours of sleep after ten minutes of work. The item goes on for as long
	// as it could have before.
	timed := func(i *Item) { i.Exit = []Exit{{Kind: "minutes", Max: 50}} }
	s := Scene{Phase: "active", Interruptions: []Interval{gap("asleep", 10, 130)}}
	for _, x := range []struct {
		change func(*Item)
		now    int
		status string
		do     string
	}{
		{timed, 169, "running", "a continue"}, {timed, 170, "insufficient", "a finish minutes"},
		{nil, 179, "running", "a continue"}, {nil, 180, "stopped", "a stop budget_exhausted"},
	} {
		i := item("a", takes(60, 10))
		if x.change != nil {
			x.change(&i)
		}
		p := night(t, nil, i)
		s.Now = after(x.now)
		assess := func(calls ...Call) map[string]Result {
			out, e := assess(t, p, map[string]Activity{"a": {Start: start, Calls: calls}}, facts(nil), s)
			if e != nil {
				t.Fatal(e)
			}
			return out
		}
		if got := assess(done...)["a"].Status; got != x.status {
			t.Errorf("at %d: %s, want %s", x.now, got, x.status)
		}
		next := scene(p, x.now)
		next.Results = assess(done[0], Call{Job: "turn", Role: "model_turn", Exec: "started", Start: after(131)})
		if _, got := decide(t, p, next); got != x.do {
			t.Errorf("at %d: %s, want %s", x.now, got, x.do)
		}
		f, e := Predict(p, next.Estimates, next.Results, Ledger{}, after(131))
		want := after(180)
		if x.status == "stopped" {
			want = time.Time{} // it does not get what was asked for
		}
		if e != nil || !f.Finish["a"].Equal(want) {
			t.Errorf("ends at %s, want %s: %v", stamp(f.Finish["a"]), stamp(want), e)
		}
	}
}

func TestExitConditions(t *testing.T) {
	b, o := run("base"), run("other")
	for name, x := range map[string]struct {
		exit Exit
		a    Activity
		want string
	}{
		"one claim":     {Exit{Kind: "verified_claims", Count: 1}, Activity{Calls: []Call{call("contrast", b, o)}}, "evidence"},
		"two claims":    {Exit{Kind: "verified_claims", Count: 2}, Activity{Calls: []Call{call("contrast", b, o)}}, "running"},
		"claims stated": {Exit{Kind: "verified_claims", Count: 1}, Activity{Calls: []Call{call("describe_run", b)}}, "running"},
		"calls":         {Exit{Kind: "tool_calls", Max: 2}, Activity{Calls: []Call{call("note"), call("note")}}, "insufficient"},
		"money":         {Exit{Kind: "micros", Max: 3}, Activity{Calls: []Call{call("note")}, Cost: Cost{Settled: 1, Unknown: 2}}, "insufficient"},
		"less money":    {Exit{Kind: "micros", Max: 3}, Activity{Calls: []Call{call("note")}, Cost: Cost{Settled: 1, Unknown: 1}}, "running"},
		"minutes":       {Exit{Kind: "minutes", Max: 2}, Activity{Calls: []Call{call("note")}}, "insufficient"},
		"less minutes":  {Exit{Kind: "minutes", Max: 3}, Activity{Calls: []Call{call("note")}}, "running"},
	} {
		x.a.Start = start
		if r := one(t, item("a", both, func(i *Item) { i.Exit = []Exit{x.exit} }), x.a, facts(nil), Scene{}); r.Status != x.want {
			t.Errorf("%s: %s, want %s", name, r.Status, x.want)
		}
	}
}

func TestStateOfWaitingItems(t *testing.T) {
	failed := call("describe_run", run("base"))
	failed.Outcome = "failed"
	broken := Activity{Start: start, Closed: true, Calls: []Call{failed}}
	busy := Activity{Start: start, Calls: []Call{{Job: "x", Role: "model_turn", Exec: "started", Start: start}}}
	long := takes(600, 10)
	gaps := []Interval{{Reason: "asleep", From: after(-60), To: after(10)}, {Reason: "core_down", From: after(5), To: after(30)}}
	budget := []Stop{{Batch: "np-0123456789abcdef@1", Scope: "plan", Reason: "budget_exhausted", At: after(20)}, {Batch: "np-0123456789abcdef@0", Scope: "plan", Reason: "needs_decision", At: after(1)}}
	for name, x := range map[string]struct {
		change func(*Item)
		first  Activity
		b      Activity
		s      Scene
		want   string
	}{
		"dependency runs":          {nil, busy, Activity{}, Scene{Now: after(1)}, "queued dependency_pending"},
		"dependency failed":        {nil, broken, Activity{}, Scene{Now: after(1)}, "blocked dependency_failed"},
		"failed, but goes on":      {onward, broken, Activity{}, Scene{Now: after(1)}, "queued"},
		"dependency waits":         {onward, Activity{Waiting: "needs_decision"}, Activity{}, Scene{Now: after(1)}, "blocked dependency_pending"},
		"dependency never ended":   {onward, busy, Activity{}, Scene{Now: after(540)}, "blocked dependency_pending"},
		"dependency is offline":    {onward, busy, Activity{}, Scene{Now: after(540), Interruptions: gaps}, "blocked dependency_pending"},
		"needs a decision":         {onward, broken, Activity{Waiting: "unknown_price"}, Scene{Now: after(1)}, "blocked unknown_price"},
		"earlier work may go on":   {onward, broken, Activity{Carried: &Carried{Item: "b", Blocked: "prior_unverified"}}, Scene{Now: after(1)}, "blocked prior_unverified"},
		"window over":              {onward, broken, Activity{}, Scene{Now: after(540)}, "not_started window_end"},
		"several causes":           {onward, broken, Activity{}, Scene{Now: after(540), Interruptions: gaps, Stops: budget}, "not_started asleep core_down budget_exhausted window_end"},
		"never confirmed":          {onward, broken, Activity{}, Scene{Now: after(540), Phase: "draft"}, "not_scheduled"},
		"replaced before it began": {onward, broken, Activity{}, Scene{Now: after(1), Phase: "superseded"}, "not_scheduled"},
	} {
		if x.s.Phase == "" {
			x.s.Phase = "active"
		}
		i := item("b", follows("a"))
		if x.change != nil {
			x.change(&i)
		}
		p := night(t, nil, item("a", long), i)
		out, e := assess(t, p, map[string]Activity{"a": x.first, "b": x.b}, facts(nil), x.s)
		if e != nil {
			t.Fatal(name, e)
		}
		if got := strings.Join(append([]string{out["b"].Status}, out["b"].Reasons...), " "); got != x.want {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
	}
}

func TestCarriedEvidenceIsJudgedAgain(t *testing.T) {
	c := &Carried{Item: "a", From: "np-0123456789abcdef@0", Reads: []Unit{run("base"), run("other")}, Calls: 3}
	for count, want := range map[int64]string{1: "evidence", 3: "queued"} {
		i := item("a", both, func(i *Item) { i.Exit = []Exit{{Kind: "verified_claims", Count: count}} })
		r := one(t, i, Activity{Carried: c}, facts(nil), Scene{})
		if r.Status != want || r.CarriedFrom != c.From || len(r.Hits) != 1 || r.Calls != 0 || r.Dispatched() {
			t.Errorf("%d claims wanted: %+v", count, r)
		}
	}
	// The evidence is read again, so an output that is gone by now carries nothing.
	i := item("a", both, func(i *Item) { i.Exit = []Exit{{Kind: "tool_calls", Max: 3}} })
	if r := one(t, i, Activity{Carried: c}, output{}, Scene{}); r.Status != "insufficient" || r.reason() != "undecidable" {
		t.Errorf("%s %v", r.Status, r.Reasons)
	}
}

func TestLostRecordsAreNotEmptyOnes(t *testing.T) {
	p := night(t, nil, item("a"), item("b"))
	s := Scene{Phase: "active", Now: after(1)}
	bad := map[string]map[string]Activity{
		"no entry":               {"a": {}},
		"calls without a start":  {"a": {}, "b": {Calls: []Call{call("note")}}},
		"report without a start": {"a": {}, "b": {Report: says("no_hit")}},
		"unknown state":          {"a": {}, "b": {Start: start, Calls: []Call{{Role: "tool_call", Exec: "gone", Start: start}}}},
		"unknown role":           {"a": {}, "b": {Start: start, Calls: []Call{{Role: "x", Exec: "started", Start: start}}}},
		"call without a start":   {"a": {}, "b": {Start: start, Calls: []Call{{Role: "tool_call", Exec: "started"}}}},
		"negative cost":          {"a": {}, "b": {Start: start, Cost: Cost{Settled: -1}}},
		"evidence of another":    {"a": {}, "b": {Carried: &Carried{Item: "a"}}},
	}
	for name, work := range bad {
		out, e := assess(t, p, work, facts(nil), s)
		if e != nil || out["b"].Status != "unreadable" || out["a"].Status != "queued" {
			t.Errorf("%s: %+v %v", name, out, e)
			continue
		}
		next := scene(p, 1)
		next.Results = out
		if _, got := decide(t, p, next); got != "a dispatch, b stop unreadable" {
			t.Errorf("%s: %s", name, got)
		}
		if l := Tally(p, out); l.Committed != 10 {
			t.Errorf("%s: %+v", name, l)
		}
	}
	for name, s := range map[string]Scene{"no state": {Now: after(1)}, "no time": {Phase: "active"}} {
		if _, e := assess(t, p, map[string]Activity{"a": {}, "b": {}}, facts(nil), s); !errors.Is(e, ErrState) {
			t.Errorf("%s: %v", name, e)
		}
	}
}

// away is a volume that is not mounted.
type away struct{ output }

func (a away) Field(u Unit, f Field) (json.RawMessage, error) {
	if u.Run == "run-other" {
		return nil, ErrAway
	}
	return a.output.Field(u, f)
}

func TestNoClassWhileEvidenceIsOutOfReach(t *testing.T) {
	a := Activity{Start: start, Calls: []Call{call("contrast", run("base"), run("other"))}, Report: says("no_hit")}
	if r := one(t, item("a", both), a, away{facts(nil)}, Scene{}); r.Status != "offline" || r.reason() != "evidence_offline" {
		t.Errorf("%s %v", r.Status, r.Reasons)
	}
	if r := one(t, item("a", both), a, facts(nil), Scene{}); r.Status != "evidence" {
		t.Errorf("back again: %s %v", r.Status, r.Reasons)
	}
}

func TestReportIsStrict(t *testing.T) {
	raw := []byte(`{"verdict":"evidence","claims":[{"check":"c1","unit":{"kind":"run","run":"r","run_sha256":"` + hash("r") + `","selection":null}}],"speculation":["x"]}`)
	if _, e := DecodeReport(raw); e != nil {
		t.Fatal(e)
	}
	var v any
	if e := json.Unmarshal(raw, &v); e != nil {
		t.Fatal(e)
	}
	for _, path := range paths(v) {
		if _, e := DecodeReport(edit(t, raw, path, func(m map[string]any, k string) { delete(m, k) })); e == nil {
			t.Errorf("accepted without %v", path)
		}
		if _, e := DecodeReport(edit(t, raw, path, func(m map[string]any, k string) { m[k] = nil })); (e == nil) != (path[len(path)-1] == "selection") {
			t.Errorf("null in %v: %v", path, e)
		}
	}
	for _, x := range [][2]string{{`"evidence"`, `"sure"`}, {`"x"]`, `"x"],"threshold":"9"`}} {
		if _, e := DecodeReport([]byte(strings.Replace(string(raw), x[0], x[1], 1))); e == nil {
			t.Errorf("accepted %s", x[1])
		}
	}
}

func TestFieldsMustExistSomewhere(t *testing.T) {
	p := night(t, nil, item("a", both))
	for name, x := range map[string]struct {
		change map[string]string
		ok     bool
	}{
		"complete":                 {nil, true},
		"one unit lacks the field": {map[string]string{"run-other" + estimateOf: "null"}, true},
		"no unit has a precision":  {map[string]string{"run-other" + errorOf: "null", "run-base" + errorOf: "null"}, false},
		"no value to compare with": {map[string]string{"run-base" + estimateOf: `"x"`}, false},
	} {
		if e := Ground(p, facts(x.change)); (e == nil) != x.ok {
			t.Errorf("%s: %v", name, e)
		}
	}
	q := night(t, nil, item("a", func(i *Item) { i.Checks[0].Field.Field = "typo" }))
	if e := Ground(q, facts(nil)); !errors.Is(e, ErrPlan) {
		t.Errorf("a field that no run has: %v", e)
	}
	q = night(t, nil, item("a", func(i *Item) { i.Checks[0].Op, i.Checks[0].Field.Field = "ci_excludes_zero", "ci" }))
	if e := Ground(q, facts(nil)); e != nil {
		t.Errorf("an interval: %v", e)
	}
}

// files answers every question about a file in the same way.
type files struct {
	hash string
	err  error
}

func (f files) Field(u Unit, x Field) (json.RawMessage, error) { return facts(nil).Field(u, x) }
func (f files) File(Unit, string) (string, error)              { return f.hash, f.err }

func TestDeliveryNamesItsFiles(t *testing.T) {
	r := one(t, item("a", both), Activity{Start: start, Calls: []Call{call("describe_run", run("base"))}, Report: says("no_hit")}, facts(nil), Scene{})
	if len(r.Delivery) != 1 || r.Delivery[0].SHA256 != hash("base output") {
		t.Errorf("%+v", r.Delivery)
	}
	gone := Unit{Kind: "run", Run: "run-gone", RunSHA256: hash("gone")}
	i := item("a", func(i *Item) { i.Scope.Units = append(i.Scope.Units, gone) })
	r = one(t, i, Activity{Start: start, Calls: []Call{call("describe_run", gone)}, Report: says("no_hit")}, facts(nil), Scene{})
	if len(r.Delivery) != 1 || r.Delivery[0].SHA256 != "" || slices.Contains([]string{"no_hit", "evidence"}, r.Status) {
		t.Errorf("a file that cannot be verified: %+v", r)
	}
	for name, ev := range map[string]Evidence{"no digest": files{hash: "x"}, "an error": files{hash("x"), io.ErrUnexpectedEOF}} {
		r = one(t, item("a"), Activity{Start: start, Calls: []Call{call("describe_run", run("base"))}, Report: says("no_hit")}, ev, Scene{})
		if len(r.Delivery) != 1 || r.Delivery[0].SHA256 != "" {
			t.Errorf("%s: %+v", name, r.Delivery)
		}
	}
}
