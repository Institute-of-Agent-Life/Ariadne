package night

import (
	"slices"
	"strings"
	"time"
)

// Needs lists the resources that work uses besides this computer.
type Needs struct {
	Network bool     `json:"network"`
	Volumes []string `json:"volumes"`
}

// Call is one piece of work of an item, as the job store recorded it. Role is
// model_turn, tool_call or preview. Exec and Outcome are the states of the job.
// Units are taken from the arguments that were actually used, and Response is
// the digest of the answer. An empty Response means that nothing was read.
type Call struct {
	Job      string    `json:"job"`
	Role     string    `json:"role"`
	Tool     string    `json:"tool"`
	Units    []Unit    `json:"units"`
	Exec     string    `json:"exec"`
	Outcome  string    `json:"outcome"`
	Error    string    `json:"error"`
	Response string    `json:"response"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Needs    Needs     `json:"needs"`
	Proposal string    `json:"proposal"`
	Preview  *Unit     `json:"preview"` // the verified preview that this work made
}

// outcomes lists every state of a job with the outcomes that go with it.
var outcomes = map[string][]string{
	"registered": {""}, "reserved": {""}, "intent": {""}, "started": {""}, "unverified": {""},
	"exited": {"succeeded", "failed", "stopped", "blocked"}, "abandoned": {"abandoned"},
}

// begins tells whether work in this state was started for sure.
func (c Call) begins() bool {
	return c.Exec == "started" || c.Exec == "unverified" || c.Exec == "exited" && c.Outcome != "blocked"
}

func (c Call) over() bool   { return c.Exec == "exited" || c.Exec == "abandoned" }
func (c Call) sent() bool   { return c.Exec != "registered" && c.Exec != "reserved" }
func (c Call) worked() bool { return c.Exec == "exited" && c.Outcome == "succeeded" }
func (c Call) failed() bool { return c.Exec == "exited" && c.Outcome != "succeeded" }
func (c Call) reads() bool {
	return c.Role == "tool_call" && slices.Contains([]string{"describe_run", "describe_unit", "contrast"}, c.Tool)
}

// Claim says that a check holds on a unit.
type Claim struct {
	Check string `json:"check"`
	Unit  Unit   `json:"unit"`
}

func (c Claim) key() string { return c.Check + "|" + c.Unit.Key() }

// Report is what the model hands in last. It never decides the class of a
// result.
type Report struct {
	Verdict     string   `json:"verdict"`
	Claims      []Claim  `json:"claims"`
	Speculation []string `json:"speculation"`
}

// DecodeReport accepts only a complete report.
func DecodeReport(raw []byte) (Report, error) {
	r, e := exact[Report](raw)
	if e != nil {
		return Report{}, e
	}
	if !slices.Contains([]string{"evidence", "no_hit", "insufficient"}, r.Verdict) || !all(r.Claims, func(c Claim) bool { return c.Check != "" && c.Unit.valid() }) {
		return Report{}, refuse("报告的结论或主张不对")
	}
	return r, nil
}

// Cost is in millionths of the unit of the price list.
type Cost struct {
	Settled   int64 `json:"settled"`
	Unknown   int64 `json:"unknown"`
	Committed int64 `json:"committed"`
}

func (c Cost) valid() bool {
	return between(c.Settled, 0, mostMicros) && between(c.Unknown, 0, mostMicros) && between(c.Committed, 0, mostMicros)
}

// Activity is everything that happened to one item in one batch. Start is zero
// while nothing was dispatched. Closed means that the model takes no further
// step by itself, so a failed call is final and a missing report stays missing.
// Waiting says what the researcher must decide. Carried is evidence taken over
// from an earlier batch.
type Activity struct {
	Start   time.Time
	Closed  bool
	Calls   []Call
	Report  *Report
	Waiting string
	Cost    Cost
	Carried *Carried
}

// Interval is a time in which something was not available. To is zero while it
// lasts. Target names the volume or job when only that was affected.
type Interval struct {
	Reason string    `json:"reason"`
	Target string    `json:"target"`
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
}

func (v Interval) meets(from, to time.Time) bool {
	return v.From.Before(to) && (v.To.IsZero() || from.Before(v.To))
}

// whole tells whether nothing at all could be done.
func (v Interval) whole() bool {
	return slices.Contains([]string{"asleep", "core_down", "workspace_offline"}, v.Reason)
}

// hits tells whether the interruption concerns this work.
func (v Interval) hits(c Call) bool {
	if v.whole() {
		return true
	}
	switch v.Reason {
	case "network_offline":
		return c.Needs.Network
	case "volume_offline":
		return slices.Contains(c.Needs.Volumes, v.Target)
	case "heartbeat_lost":
		return v.Target == c.Job
	}
	return false
}

// Guess is a claim that the evidence does not carry. Why is unknown_check,
// outside, unread, false or undecidable.
type Guess struct {
	Why   string `json:"why"`
	Claim Claim  `json:"claim"`
}

// Failure is the step at which an item failed.
type Failure struct {
	Job   string `json:"job"`
	Step  string `json:"step"`
	Error string `json:"error"`
}

// Product points to a file that a result rests on. An empty digest means that
// the file could not be verified.
type Product struct {
	Unit   Unit   `json:"unit"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// Result is what the core found out about one item in one batch.
type Result struct {
	Batch       string        `json:"batch"`
	Item        string        `json:"item"`
	Status      string        `json:"status"`
	Reasons     []string      `json:"reasons"`
	Flags       []string      `json:"flags"`
	Start       time.Time     `json:"start"`
	Reads       []Judgment    `json:"reads"`
	Attempts    []bool        `json:"attempts"` // for each read, whether a check held
	Covered     int           `json:"covered"`
	Scope       int           `json:"scope"`
	Hits        []Claim       `json:"hits"`
	Unreported  []Claim       `json:"unreported_hits"`
	FalseClaims []Claim       `json:"false_claims"`
	Guesses     []Guess       `json:"guesses"`
	Speculation []string      `json:"speculation"`
	Delivery    []Product     `json:"delivery"`
	Prepared    []string      `json:"prepared"`
	Calls       int           `json:"calls"`
	Succeeded   int           `json:"succeeded"`
	Failed      int           `json:"failed"`
	InFlight    int           `json:"in_flight"`
	Cost        Cost          `json:"cost"`
	Suspended   time.Duration `json:"suspended"` // time since Start in which the computer could not work
	Intervals   []Interval    `json:"intervals"`
	Failure     *Failure      `json:"failure"`
	Waiting     string        `json:"waiting"`
	CarriedFrom string        `json:"carried_from"`
	CarriedUse  int           `json:"carried_calls"`
	Last        time.Time     `json:"last"` // when its last step began
	End         time.Time     `json:"end"`  // when the last work ended, for an item that has a class
	// Closing is report or closed once the model takes no further step by itself.
	Closing string `json:"closing"`
	Standing

	away    bool // some evidence was out of reach
	carried *Carried
}

// Standing says whether an item may take a further step. Barred is the reason why
// not, and Final that this holds for the rest of the batch. Paused is set for an
// item that stopped with its channel and took no step since. It needs a place and
// money again.
type Standing struct {
	Barred string `json:"barred"`
	Final  bool   `json:"final"`
	Paused bool   `json:"paused"`
}

const unreadable = "unreadable"

var classes = []string{"evidence", "no_hit", "insufficient", "failed"}

func (r Result) ended() bool      { return slices.Contains(classes, r.Status) }
func (r Result) Dispatched() bool { return !r.Start.IsZero() }
func (r Result) active() bool {
	slot, money := r.claims()
	return slot || money || r.InFlight > 0
}

// bar finds what holds an item back, from what it did, the stops that are on record
// for this batch and the channels whose budget is used up now. It is the only place
// that decides this, for what is now as for what is simulated.
func (r *Result) bar(p Plan, i Item, stops []Stop, exhausted []string, now time.Time) {
	r.Standing = Standing{}
	stopped := func(scope, reason string) *Stop {
		for n := range slices.Backward(stops) {
			if x := &stops[n]; x.Batch == p.Batch() && x.Scope == scope && x.Reason == reason && x.covers(i) {
				return x
			}
		}
		return nil
	}
	// One that is cut off keeps its money, whatever else holds it back.
	cut := r.Status == "offline" || r.Status == "blocked" || r.away
	at := r.elapsed(p, now)
	reached := r.Dispatched() && r.exit(i, at) != "" // it needs neither money nor an answer
	switch pause := stopped("channel", "budget_exhausted"); {
	case r.ended() || r.Status == unreadable:
	case r.Dispatched() && r.Closing != "":
		r.Standing = Standing{Barred: r.Closing, Final: true}
	case r.Waiting != "" && !reached || stopped("item", "needs_decision") != nil:
		r.Standing = Standing{Barred: "needs_decision", Final: true}
	case stopped("item", "budget_exhausted") != nil || !cut && !reached && r.used(i, at):
		r.Standing = Standing{Barred: "budget_exhausted", Final: true}
	case slices.Contains(exhausted, i.Channel):
		r.Standing = Standing{Barred: "budget_exhausted", Paused: r.Dispatched() && !cut}
	default:
		r.Paused = r.Dispatched() && !cut && pause != nil && !pause.At.Before(r.step())
	}
}

// step is when the item last began something.
func (r Result) step() time.Time { return later(r.Start, r.Last) }

// claims tells whether an item that was dispatched takes a place, and whether what
// is left of its limit stays set aside. What is settled, unknown or committed counts
// in any case.
func (r Result) claims() (slot, money bool) {
	switch {
	case !r.Dispatched() || r.ended() || r.Status == unreadable || r.Paused:
		return false, false
	case r.Final:
		return r.InFlight > 0 && r.Barred != "needs_decision", false
	case r.Status == "offline" || r.Status == "blocked":
		return false, true
	}
	return r.Status != "stopped", r.Status != "stopped"
}

func (r Result) reason() string {
	if len(r.Reasons) == 0 {
		return r.Status
	}
	return r.Reasons[0]
}

// phases are the states of a plan version.
var phases = []string{"draft", "confirmed", "active", "ended", "superseded", "revoked"}

// Scene is what surrounds the items at one moment. Phase is the state of the
// plan version. Stops are all that are on record for this batch, in that order.
// Exhausted lists the channels whose own budget is used up.
type Scene struct {
	Phase         string
	Now           time.Time
	Interruptions []Interval
	Stops         []Stop
	Exhausted     []string
}

// Assess finds the state or the class of every item. Each item needs an entry
// in work, also when nothing happened to it. One without an entry, or with an
// impossible one, is unreadable, which is never the same as not run.
func Assess(p Plan, work map[string]Activity, ev Evidence, s Scene) (map[string]Result, error) {
	order, ok := sequence(p.Items)
	if !ok {
		return nil, ErrCycle
	}
	if !slices.Contains(phases, s.Phase) || s.Now.IsZero() {
		return nil, ErrState
	}
	out := map[string]Result{}
	for _, id := range order {
		i, _ := p.item(id)
		a, ok := work[id]
		if !ok || !a.valid() || a.Carried != nil && a.Carried.Item != id {
			out[id] = Result{Batch: p.Batch(), Item: id, Status: unreadable, Reasons: []string{unreadable}}
			continue
		}
		r := gather(i, a, ev)
		r.Batch = p.Batch()
		if a.Start.IsZero() {
			r.wait(p, i, s, out)
		} else {
			r.settle(p, i, a, s)
		}
		out[id] = r
	}
	return out, nil
}

func (a Activity) valid() bool {
	return a.Cost.valid() && (!a.Start.IsZero() || len(a.Calls) == 0 && a.Report == nil) && all(a.Calls, func(c Call) bool {
		return slices.Contains(outcomes[c.Exec], c.Outcome) && (!c.begins() || !c.Start.IsZero()) && slices.Contains([]string{"model_turn", "tool_call", "preview"}, c.Role)
	})
}

// gather evaluates what was read and compares it with what the model claims.
func gather(i Item, a Activity, ev Evidence) Result {
	r := Result{
		Item: i.ID, Reasons: []string{}, Flags: []string{}, Start: a.Start, Reads: []Judgment{}, Attempts: []bool{},
		Hits: []Claim{}, Unreported: []Claim{}, FalseClaims: []Claim{}, Guesses: []Guess{}, Speculation: []string{}, Delivery: []Product{},
		Prepared: []string{}, Cost: a.Cost, Intervals: []Interval{}, Waiting: a.Waiting, End: a.Start,
	}
	switch {
	case a.Report != nil:
		r.Closing = "report"
	case a.Closed:
		r.Closing = "closed"
	}
	source := newReader(ev)
	inside := map[string]bool{}
	for _, u := range i.Scope.Units {
		inside[u.Key()] = true
	}
	r.Scope = len(inside)
	// A preview that the item made itself may support a claim, but the scope
	// that has to be searched stays the one that was planned.
	allowed := map[string]bool{}
	for _, c := range a.Calls {
		if c.Preview != nil && c.worked() {
			allowed[c.Preview.Key()] = true
		}
	}
	read := func(u Unit) {
		k := u.Key()
		if !inside[k] && !allowed[k] {
			return
		}
		n := slices.IndexFunc(r.Reads, func(j Judgment) bool { return j.Unit.Key() == k })
		if n < 0 {
			n = len(r.Reads)
			r.Reads = append(r.Reads, judge(i, u, source))
			if inside[k] {
				r.Covered++
			}
		}
		r.Attempts = append(r.Attempts, r.Reads[n].hit())
	}
	if c := a.Carried; c != nil {
		r.carried = c
		r.CarriedFrom, r.CarriedUse, r.End = c.From, c.Calls, later(r.End, c.End)
		for _, u := range c.Reads {
			allowed[u.Key()] = true
			read(u)
		}
		r.Attempts = []bool{}
	}
	for _, c := range a.Calls {
		r.count(c)
		if c.reads() && c.worked() && sha.MatchString(c.Response) {
			for _, u := range c.Units {
				read(u)
			}
		}
	}
	for _, j := range r.Reads {
		for _, c := range i.Checks {
			if j.Checks[c.ID] == True {
				r.Hits = append(r.Hits, Claim{c.ID, j.Unit})
			}
		}
		r.deliver(i, j.Unit, source)
	}
	r.away = source.away
	r.Unreported = append(r.Unreported, r.Hits...)
	if a.Report != nil {
		r.compare(i, *a.Report, inside, allowed)
	}
	return r
}

func (r *Result) count(c Call) {
	r.Last, r.End = later(r.Last, c.Start), later(r.End, c.End)
	if !c.over() {
		r.InFlight++
	}
	if c.Role == "tool_call" && c.sent() {
		r.Calls++
		if c.worked() {
			r.Succeeded++
		} else if c.failed() {
			r.Failed++
		}
	}
	if c.Proposal != "" && c.worked() {
		r.Prepared = append(r.Prepared, c.Proposal)
	}
}

func (r *Result) deliver(i Item, u Unit, ev *reader) {
	for _, path := range i.paths() {
		digest, _ := ev.verified(u, path)
		r.Delivery = append(r.Delivery, Product{u, path, digest})
	}
}

// paths lists the files of a unit that the item reads its fields from.
func (i Item) paths() []string {
	var out []string
	for _, c := range i.Checks {
		out = append(out, c.Field.Path)
	}
	if i.Precision != nil {
		out = append(out, i.Precision.Field.Path)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// compare sets the claims of the model against what the core found.
func (r *Result) compare(i Item, m Report, inside, allowed map[string]bool) {
	r.Speculation = append(r.Speculation, m.Speculation...)
	valid := false
	for _, c := range m.Claims {
		same := func(x Claim) bool { return x.key() == c.key() }
		if slices.ContainsFunc(r.Hits, same) {
			valid = true
			r.Unreported = slices.DeleteFunc(r.Unreported, same)
			continue
		}
		k := c.Unit.Key()
		n := slices.IndexFunc(r.Reads, func(j Judgment) bool { return j.Unit.Key() == k })
		why := "unread"
		switch {
		case !slices.ContainsFunc(i.Checks, func(x Check) bool { return x.ID == c.Check }):
			why = "unknown_check"
		case !inside[k] && !allowed[k]:
			why = "outside"
		case n >= 0:
			why = r.Reads[n].Checks[c.Check]
		}
		if why == False {
			r.FalseClaims = append(r.FalseClaims, c)
		}
		r.Guesses = append(r.Guesses, Guess{why, c})
	}
	if len(m.Claims) > 0 && !valid {
		r.Flags = append(r.Flags, "no_valid_claim")
	}
}

// spent is what counts against the limits of the item.
func (r Result) spent() int64 { return r.Cost.Settled + r.Cost.Unknown }

// elapsed is the time an item has used. Nothing counts after the window, or an
// item that was cut off would seem to reach its exit condition the next day.
func (r Result) elapsed(p Plan, now time.Time) time.Duration {
	return earlier(p.Window.End, now).Sub(r.Start) - r.Suspended
}

// pauses are the times in which an item was stopped by itself: for the rest of the
// batch, or with its channel until its next step. Without them it would come to
// another end only because time goes by.
func (s Scene) pauses(p Plan, i Item, calls []Call) []Interval {
	var out []Interval
	for _, x := range s.Stops {
		if x.Batch != p.Batch() || x.Scope == "plan" || !x.covers(i) {
			continue
		}
		v := Interval{Reason: x.Reason, From: x.At}
		for _, c := range calls {
			if x.Scope == "channel" && c.Start.After(x.At) && (v.To.IsZero() || c.Start.Before(v.To)) {
				v.To = c.Start
			}
		}
		out = append(out, v)
	}
	return out
}

// suspended is the time since from in which nothing at all could be done, up to
// the end that elapsed uses. Interruptions that overlap count once.
func (s Scene) suspended(p Plan, from time.Time, pauses []Interval) time.Duration {
	var sum time.Duration
	end := earlier(p.Window.End, s.Now)
	list := append(slices.DeleteFunc(slices.Clone(s.Interruptions), func(v Interval) bool { return !v.whole() }), pauses...)
	slices.SortFunc(list, func(a, b Interval) int { return a.From.Compare(b.From) })
	for _, v := range list {
		to := end
		if !v.To.IsZero() {
			to = earlier(v.To, end)
		}
		if v.From.After(from) {
			from = v.From
		}
		if to.After(from) {
			sum, from = sum+to.Sub(from), to
		}
	}
	return sum
}

// exit names the exit condition that is reached, if any.
func (r Result) exit(i Item, elapsed time.Duration) string {
	for _, e := range i.Exit {
		reached := false
		switch e.Kind {
		case "verified_claims":
			reached = int64(len(r.Hits)) >= e.Count
		case "tool_calls":
			reached = int64(r.Calls+r.CarriedUse) >= e.Max
		case "micros":
			reached = r.spent() >= e.Max
		case "minutes":
			reached = r.Dispatched() && int64(elapsed/time.Minute) >= e.Max
		}
		if reached {
			return e.Kind
		}
	}
	return ""
}

// used reports whether the budget of the item itself is gone.
func (r Result) used(i Item, elapsed time.Duration) bool {
	return r.Dispatched() && (r.spent() >= i.Budget.MaxMicros || elapsed >= time.Duration(i.Budget.MaxMinutes)*time.Minute)
}

func (r *Result) set(status string, reasons ...string) {
	r.Status, r.Reasons = status, append([]string{}, reasons...)
}

// classify gives the class of an item that ended, from the evaluations alone.
func (r *Result) classify() {
	if r.away {
		r.set("offline", "evidence_offline")
		return
	}
	if len(r.Hits) > 0 {
		r.set("evidence")
		return
	}
	var why []string
	if r.Covered < r.Scope {
		why = append(why, "partial_search")
	}
	unclear := func(j Judgment) bool {
		for _, v := range j.Checks {
			if v == Undecidable {
				return true
			}
		}
		return j.Precision == Undecidable
	}
	if slices.ContainsFunc(r.Reads, unclear) {
		why = append(why, "undecidable")
	}
	if slices.ContainsFunc(r.Reads, func(j Judgment) bool { return j.Precision == Insufficient }) {
		why = append(why, "precision")
	}
	if len(why) > 0 {
		r.set("insufficient", why...)
		return
	}
	r.set("no_hit")
}

// settle finds the state of an item that was dispatched.
func (r *Result) settle(p Plan, i Item, a Activity, s Scene) {
	r.Suspended = s.suspended(p, r.Start, s.pauses(p, i, a.Calls))
	r.cutOff(a, s)
	r.bar(p, i, s.Stops, s.Exhausted, s.Now)
	finished := r.Closing != "" || !r.Final && r.exit(i, r.elapsed(p, s.Now)) != ""
	if finished || r.Final {
		r.fail(a)
	}
	switch {
	case finished && r.InFlight == 0:
		// What was found stands, and what is out of reach may hold a hit.
		if r.Failure != nil && len(r.Hits) == 0 && !r.away {
			r.set("failed", r.why(a))
			break
		}
		if r.Failure != nil {
			r.Flags = append(r.Flags, "call_failed")
		}
		if a.Report == nil {
			r.Flags = append(r.Flags, "no_report")
		}
		r.classify()
	case r.Final && r.Barred == "needs_decision" && r.Waiting != "":
		r.set("blocked", r.Waiting)
	case r.Final && r.Closing == "":
		r.set("stopped", r.Barred)
	case r.Status == "offline":
	case !s.Now.Before(p.Window.End):
		r.set("stopped", "window_end")
	case s.Phase != "confirmed" && s.Phase != "active":
		r.set("stopped", s.Phase)
	case r.Paused:
		r.set("stopped", "budget_exhausted")
	case r.away:
		r.set("offline", "evidence_offline")
	}
	if r.ended() {
		r.Standing = Standing{}
	}
}

// cutOff finds whether the work under way was lost sight of, or the workspace itself.
func (r *Result) cutOff(a Activity, s Scene) {
	var why []string
	for _, v := range s.Interruptions {
		hit := slices.ContainsFunc(a.Calls, func(c Call) bool {
			return !c.over() && c.sent() && v.hits(c) && v.meets(c.Start, s.Now)
		})
		if hit || v.Reason == "workspace_offline" && v.To.IsZero() && !v.From.After(s.Now) {
			r.Intervals = append(r.Intervals, v)
			why = append(why, v.Reason)
		}
	}
	switch {
	case len(why) > 0:
		slices.Sort(why)
		r.set("offline", slices.Compact(why)...)
	case slices.ContainsFunc(a.Calls, func(c Call) bool { return c.Exec == "unverified" }):
		r.set("blocked", "unverified")
	default:
		r.set("running")
	}
}

// fail notes the step at which an item came to its end. It is final because nothing
// follows it, whoever decided that.
func (r *Result) fail(a Activity) {
	if len(a.Calls) == 0 || a.Report != nil {
		return
	}
	if c := a.Calls[len(a.Calls)-1]; c.failed() {
		r.Failure = &Failure{c.Job, c.Tool, c.Error}
		if c.Tool == "" {
			r.Failure.Step = c.Role
		}
	}
}

// why names the kind of the last call, which failed.
func (r *Result) why(a Activity) string {
	c := a.Calls[len(a.Calls)-1]
	if c.Outcome == "blocked" {
		return "night_forbidden"
	}
	return map[string]string{"model_turn": "model_error", "tool_call": "tool_error", "preview": "preview_error"}[c.Role]
}

func (x Stop) covers(i Item) bool {
	return x.Scope == "plan" || x.Scope == "item" && x.Target == i.ID || x.Scope == "channel" && x.Target == i.Channel
}

// gate tells whether what comes before an item lets it start, and why not. state
// gives one of ended, failed, open and stuck. A failure decides at once, since
// nothing that ends later can undo it.
func (i Item) gate(state func(string) string) string {
	why := ""
	for _, d := range i.DependsOn {
		switch state(d) {
		case "failed":
			if i.OnDependency != "continue" {
				return "dependency_failed"
			}
		case "open":
			if why == "" {
				why = "dependency_open"
			}
		case "stuck":
			why = "dependency_stuck"
		}
	}
	return why
}

// before is what an item means for those that need it.
func (r Result) before() string {
	switch {
	case r.Status == "failed":
		return "failed"
	case r.ended():
		return "ended"
	case r.Status == unreadable || r.Final && r.Closing == "":
		return "stuck"
	case r.Status == "queued" || r.Status == "offline" || r.Dispatched() && (r.Status != "stopped" || r.Paused):
		return "open"
	}
	return "stuck"
}

// wait finds the state of an item that was never dispatched. results holds
// everything it depends on.
func (r *Result) wait(p Plan, i Item, s Scene, results map[string]Result) {
	over := !s.Now.Before(p.Window.End)
	r.bar(p, i, s.Stops, s.Exhausted, s.Now)
	gate, blocked := i.gate(func(id string) string { return results[id].before() }), ""
	if r.carried != nil {
		blocked = r.carried.Blocked
	}
	switch {
	case blocked != "":
		r.set("blocked", blocked)
	case r.Waiting != "":
		r.set("blocked", r.Waiting)
	case r.Final && !over:
		r.set("blocked", r.Barred)
	case r.away:
		r.set("offline", "evidence_offline")
	case gate == "dependency_failed":
		r.set("blocked", gate)
	case gate == "dependency_stuck" || gate != "" && over:
		r.set("blocked", "dependency_pending")
	case gate == "" && r.carried != nil && r.exit(i, 0) != "":
		r.classify()
	case s.Phase != "confirmed" && s.Phase != "active" && s.Phase != "ended":
		r.set("not_scheduled")
	case over || s.Phase == "ended":
		r.set("not_started", s.causes(p, i)...)
	case gate != "":
		r.set("queued", "dependency_pending")
	default:
		r.set("queued")
	}
}

// causes lists why an item was never started, the earliest first.
func (s Scene) causes(p Plan, i Item) []string {
	type cause struct {
		at     time.Time
		reason string
	}
	list := []cause{{p.Window.End, "window_end"}}
	for _, v := range s.Interruptions {
		if slices.Contains([]string{"asleep", "core_down", "workspace_offline", "yield"}, v.Reason) && v.meets(p.Window.Start, p.Window.End) {
			at := v.From
			if at.Before(p.Window.Start) {
				at = p.Window.Start
			}
			list = append(list, cause{at, v.Reason})
		}
	}
	for _, x := range s.Stops {
		if x.Batch == p.Batch() && x.covers(i) {
			list = append(list, cause{x.At, x.Reason})
		}
	}
	slices.SortStableFunc(list, func(a, b cause) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		return strings.Compare(a.reason, b.reason)
	})
	var out []string
	for _, c := range list {
		if !slices.Contains(out, c.reason) {
			out = append(out, c.reason)
		}
	}
	return out
}
