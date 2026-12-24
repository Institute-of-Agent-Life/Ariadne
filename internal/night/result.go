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

var executions = []string{"registered", "reserved", "intent", "started", "exited", "abandoned", "unverified"}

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

	away bool // some evidence was out of reach
}

const unreadable = "unreadable"

var classes = []string{"evidence", "no_hit", "insufficient", "failed"}

func (r Result) ended() bool      { return slices.Contains(classes, r.Status) }
func (r Result) Dispatched() bool { return !r.Start.IsZero() }
func (r Result) active() bool {
	return r.Dispatched() && !r.ended() && (r.Status != "stopped" || r.InFlight > 0)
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
// plan version. Stops are those of this batch, in the order recorded, and Force
// are the ones that hold now.
type Scene struct {
	Phase         string
	Now           time.Time
	Interruptions []Interval
	Stops         []Stop
	Force         []Stop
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
			r.wait(p, i, a, s, out)
		} else {
			r.settle(p, i, a, s)
		}
		out[id] = r
	}
	return out, nil
}

func (a Activity) valid() bool {
	return a.Cost.valid() && (!a.Start.IsZero() || len(a.Calls) == 0 && a.Report == nil) && all(a.Calls, func(c Call) bool {
		return slices.Contains(executions, c.Exec) && (!c.sent() || !c.Start.IsZero()) && slices.Contains([]string{"model_turn", "tool_call", "preview"}, c.Role)
	})
}

// gather evaluates what was read and compares it with what the model claims.
func gather(i Item, a Activity, ev Evidence) Result {
	r := Result{
		Item: i.ID, Reasons: []string{}, Flags: []string{}, Start: a.Start, Reads: []Judgment{}, Attempts: []bool{},
		Hits: []Claim{}, Unreported: []Claim{}, FalseClaims: []Claim{}, Guesses: []Guess{}, Speculation: []string{}, Delivery: []Product{},
		Prepared: []string{}, Cost: a.Cost, Intervals: []Interval{}, Waiting: a.Waiting,
	}
	source := &reader{Evidence: ev}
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
		r.CarriedFrom, r.CarriedUse = c.From, c.Calls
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
		r.deliver(i, j.Unit, ev)
	}
	r.away = source.away
	r.Unreported = append(r.Unreported, r.Hits...)
	if a.Report != nil {
		r.compare(i, *a.Report, inside, allowed)
	}
	return r
}

func (r *Result) count(c Call) {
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

func (r *Result) deliver(i Item, u Unit, ev Evidence) {
	var paths []string
	for _, c := range i.Checks {
		paths = append(paths, c.Field.Path)
	}
	if i.Precision != nil {
		paths = append(paths, i.Precision.Field.Path)
	}
	slices.Sort(paths)
	for _, path := range slices.Compact(paths) {
		digest, e := ev.File(u, path)
		if e != nil || !sha.MatchString(digest) {
			digest = ""
		}
		r.Delivery = append(r.Delivery, Product{u, path, digest})
	}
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

// suspended is the time since from in which nothing at all could be done, up to
// the end that elapsed uses. Interruptions that overlap count once.
func (s Scene) suspended(p Plan, from time.Time) time.Duration {
	var sum time.Duration
	end := earlier(p.Window.End, s.Now)
	for _, v := range slices.SortedFunc(slices.Values(s.Interruptions), func(a, b Interval) int { return a.From.Compare(b.From) }) {
		if !v.whole() {
			continue
		}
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
			reached = r.Dispatched() && elapsed >= time.Duration(e.Max)*time.Minute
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
	last := func() (Call, bool) {
		if len(a.Calls) == 0 {
			return Call{}, false
		}
		return a.Calls[len(a.Calls)-1], true
	}
	r.Suspended = s.suspended(p, r.Start)
	finished := a.Report != nil || a.Closed || r.exit(i, r.elapsed(p, s.Now)) != ""
	if r.InFlight == 0 {
		if c, ok := last(); ok && a.Closed && c.failed() && a.Report == nil {
			step := c.Tool
			if step == "" {
				step = c.Role
			}
			r.Failure = &Failure{c.Job, step, c.Error}
			why := map[string]string{"model_turn": "model_error", "tool_call": "tool_error", "preview": "preview_error"}[c.Role]
			if c.Outcome == "blocked" {
				why = "night_forbidden"
			}
			// What was found stands, and what is out of reach may hold a hit.
			if len(r.Hits) == 0 && !r.away {
				r.set("failed", why)
				return
			}
			r.Flags = append(r.Flags, "call_failed")
		}
		if finished {
			if a.Report == nil {
				r.Flags = append(r.Flags, "no_report")
			}
			r.classify()
			return
		}
	}
	unverified := false
	var why []string
	for _, v := range s.Interruptions {
		for _, c := range a.Calls {
			if !c.over() && c.sent() && v.hits(c) && v.meets(c.Start, s.Now) {
				r.Intervals = append(r.Intervals, v)
				why = append(why, v.Reason)
				break
			}
		}
	}
	for _, c := range a.Calls {
		unverified = unverified || c.Exec == "unverified"
	}
	switch stop := s.covering(p, i); {
	case len(why) > 0:
		slices.Sort(why)
		r.set("offline", slices.Compact(why)...)
	case stop != "":
		r.set("stopped", stop)
	case !finished && r.used(i, r.elapsed(p, s.Now)):
		r.set("stopped", "budget_exhausted")
	case a.Waiting != "":
		r.set("blocked", a.Waiting)
	case unverified:
		r.set("blocked", "unverified")
	default:
		r.set("running")
	}
}

// covering names the stop that holds for an item now.
func (s Scene) covering(p Plan, i Item) string {
	if !s.Now.Before(p.Window.End) {
		return "window_end"
	}
	if s.Phase != "confirmed" && s.Phase != "active" {
		return s.Phase
	}
	for _, x := range s.Force {
		// What runs has its share of the plan's budget set aside.
		if x.Batch == p.Batch() && x.covers(i) && (x.Scope != "plan" || x.Reason != "budget_exhausted") {
			return x.Reason
		}
	}
	return ""
}

func (x Stop) covers(i Item) bool {
	return x.Scope == "plan" || x.Scope == "item" && x.Target == i.ID || x.Scope == "channel" && x.Target == i.Channel
}

// wait finds the state of an item that was never dispatched. before holds the
// results of everything it depends on.
func (r *Result) wait(p Plan, i Item, a Activity, s Scene, before map[string]Result) {
	over := !s.Now.Before(p.Window.End)
	stuck, open, failed := false, false, false
	for _, d := range i.DependsOn {
		switch x := before[d]; {
		case x.Status == "failed":
			failed = true
		case x.ended():
		case x.Status == "queued" || x.Status == "running" || x.Status == "offline":
			open = true
		default:
			stuck = true
		}
	}
	ready := !stuck && !open && (!failed || i.OnDependency == "continue")
	switch {
	case a.Carried != nil && a.Carried.Blocked != "":
		r.set("blocked", a.Carried.Blocked)
	case a.Waiting != "":
		r.set("blocked", a.Waiting)
	case stuck || open && over:
		r.set("blocked", "dependency_pending")
	case !open && !ready:
		r.set("blocked", "dependency_failed")
	case ready && a.Carried != nil && r.exit(i, r.elapsed(p, s.Now)) != "":
		r.classify()
	case s.Phase != "confirmed" && s.Phase != "active" && s.Phase != "ended":
		r.set("not_scheduled")
	case over || s.Phase == "ended":
		r.set("not_started", s.causes(p, i)...)
	case open:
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
