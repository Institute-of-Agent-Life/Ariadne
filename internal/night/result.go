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
// the digest of the answer. An empty Response means that nothing was read. Start
// and End are zero when the store has no such time: work that was lost before it
// was accepted, or that only repeats an earlier job, never got a beginning.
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

// outcomes lists every state of a job with the outcomes that go with it. A job
// that ends as exited and abandoned was lost, and the researcher gave it up without
// knowing what it cost. One that is doubted after it ended keeps its outcome.
var outcomes = map[string][]string{
	"registered": {""}, "reserved": {""}, "intent": {""}, "started": {""}, "abandoned": {"abandoned"},
	"exited":     {"succeeded", "failed", "stopped", "blocked", "abandoned"},
	"unverified": {"", "succeeded", "failed", "stopped", "blocked", "abandoned"},
}

func (c Call) over() bool { return c.Exec == "exited" || c.Exec == "abandoned" }
func (c Call) sent() bool {
	return !slices.Contains([]string{"registered", "reserved", "abandoned"}, c.Exec)
}
func (c Call) worked() bool { return c.Exec == "exited" && c.Outcome == "succeeded" }
func (c Call) failed() bool {
	return c.Exec == "exited" && c.Outcome != "succeeded" && c.Outcome != "abandoned"
}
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
	Previews    []Unit        `json:"previews"` // the ones that it made itself, and may read outside of its scope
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
	Lost        int           `json:"lost"` // the ones in flight of which nobody knows whether they still run
	Cost        Cost          `json:"cost"`
	Suspended   time.Duration `json:"suspended"` // time since Start in which the computer could not work
	Intervals   []Interval    `json:"intervals"`
	Failure     *Failure      `json:"failure"`
	Waiting     string        `json:"waiting"`
	CarriedFrom string        `json:"carried_from"`
	CarriedUse  int           `json:"carried_calls"`
	Last        time.Time     `json:"last"`    // when its last step began
	Resumed     time.Time     `json:"resumed"` // when the workspace came back while a step went on
	End         time.Time     `json:"end"`     // when it came to its class, or zero when nobody can tell
	// Closing is report or closed once the model takes no further step by itself.
	Closing string `json:"closing"`
	Standing

	away    bool // some evidence was out of reach
	carried *Carried
}

// Standing says whether an item may take a further step. Barred is the reason why
// not, and Final that this holds for the rest of the batch. Paused is set for an
// item that gave its place away and took no step since: it has to be given one
// again. It needs money again too, unless that was Kept. Reached names the exit
// condition that the item meets.
type Standing struct {
	Barred  string `json:"barred"`
	Final   bool   `json:"final"`
	Paused  bool   `json:"paused"`
	Kept    bool   `json:"kept"`
	Reached string `json:"reached"`
}

// finish is why an item takes no further step by itself: it reported, its model
// stopped, or it met its exit condition before anything stopped it.
func (r Result) finish() string {
	if r.Final && (r.Barred == r.Closing || r.Barred == r.Reached) {
		return r.Barred
	}
	return ""
}

// cut tells whether sight of the item was lost, or of what it found. It has no
// place then, and what is left of its limit stays set aside.
func (r Result) cut() bool {
	return r.away || r.Lost > 0 || len(r.Intervals) > 0 || r.Status == "offline" || r.Status == "blocked" && r.Dispatched()
}

const unreadable = "unreadable"

// result gives what is on record for an item, or an unreadable one when that cannot
// be true: it belongs to another item or batch, or it is none that Assess gives.
// Everyone who counts results reads them here.
func (p Plan) result(i Item, results map[string]Result) Result {
	r := results[i.ID]
	if r.Item != i.ID || r.Batch != p.Batch() || section[r.Status] == "" || !r.Cost.valid() || !r.consistent(i) {
		return Result{Batch: p.Batch(), Item: i.ID, Status: unreadable, Reasons: []string{unreadable}}
	}
	return r
}

// consistent holds what a result says against itself and the item. Work is over once
// there is a class, and the class is the one that follows from what was read. All of
// that is in the scope, or a preview that the item made.
func (r Result) consistent(i Item) bool {
	inside, seen := i.Scope.keys(), map[string]bool{}
	covered := 0
	for _, j := range r.Reads {
		k := j.Unit.Key()
		own := j.Unit.Kind == "preview" && slices.ContainsFunc(r.Previews, func(u Unit) bool { return u.Key() == k })
		if seen[k] || !inside[k] && !own {
			return false
		}
		if seen[k] = true; inside[k] {
			covered++
		}
	}
	if r.Scope != len(inside) || r.Covered != covered || !slices.EqualFunc(r.Hits, i.found(r.Reads), func(a, b Claim) bool { return a.key() == b.key() }) {
		return false
	}
	switch {
	case !r.ended():
		return true
	case r.InFlight > 0:
		return false
	case r.Status == "failed":
		return len(r.Hits) == 0
	}
	x := r
	x.away = false
	x.classify()
	return x.Status == r.Status
}

func (s Scope) keys() map[string]bool {
	out := map[string]bool{}
	for _, u := range s.Units {
		out[u.Key()] = true
	}
	return out
}

// found lists the checks that held on what was read.
func (i Item) found(reads []Judgment) []Claim {
	out := []Claim{}
	for _, j := range reads {
		for _, c := range i.Checks {
			if j.Checks[c.ID] == True {
				out = append(out, Claim{c.ID, j.Unit})
			}
		}
	}
	return out
}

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
	if r.ended() || r.Status == unreadable {
		return
	}
	last := func(scope, reason string) *Stop {
		for n := range slices.Backward(stops) {
			if x := &stops[n]; x.Batch == p.Batch() && x.Scope == scope && (x.Reason == reason || reason == "") && x.covers(i) {
				return x
			}
		}
		return nil
	}
	since := func(x *Stop) bool { return x != nil && !x.At.Before(r.step()) }
	at, begun := r.elapsed(p, now), r.Dispatched()
	reached, late := r.exit(i, at), ""
	if begun && reached != "" {
		late = r.late(p, i, stops)
	}
	switch {
	case begun && r.Closing != "":
		r.Standing = Standing{Barred: r.Closing, Final: true}
	case begun && reached != "" && late == "": // it needs neither money nor an answer
		r.Standing = Standing{Barred: reached, Final: true, Reached: reached}
	case r.Waiting != "" || last("item", "needs_decision") != nil:
		r.Standing = Standing{Barred: "needs_decision", Final: true}
	// One that is cut off keeps its money, whatever else holds it back, and one that
	// took over enough needs none.
	case last("item", "budget_exhausted") != nil || !r.cut() && (begun || reached == "") && r.used(i, at):
		r.Standing = Standing{Barred: "budget_exhausted", Final: true}
	case late != "":
		r.Standing = Standing{Barred: late, Final: true, Reached: reached}
	case reached != "": // by what it took over, so it waits only for others
		r.Standing = Standing{Reached: reached}
	case slices.Contains(exhausted, i.Channel):
		r.Standing = Standing{Barred: "budget_exhausted", Paused: begun && !r.cut()}
	case begun && !r.cut():
		channel, place := since(last("channel", "budget_exhausted")), since(last("place", ""))
		r.Standing = Standing{Paused: channel || place, Kept: place && !channel}
	}
}

// late finds the stop that came before the item met its exit condition. What an
// item meets only afterwards, as when a cost is settled, does not undo the stop.
func (r Result) late(p Plan, i Item, stops []Stop) string {
	for _, x := range stops {
		switch {
		case x.Batch != p.Batch() || !x.covers(i) || x.Scope == "place" || x.Scope == "plan" && x.Reason == "budget_exhausted":
		case slices.Contains(x.Reached, i.ID) || slices.Contains(x.Completed, i.ID):
		case x.lasting() || !x.At.Before(r.since(x)):
			return x.Reason
		}
	}
	return ""
}

// lasting tells whether nothing that a stop covers goes on in the same batch.
func (x Stop) lasting() bool {
	return x.Scope == "item" || slices.Contains([]string{"window_end", "superseded", "revoked"}, x.Reason)
}

// step is when the item last began something.
func (r Result) step() time.Time { return later(r.Start, r.Last) }

// since is when the item last went on, as far as a stop like x is concerned. Work that
// outlives an interruption of the workspace goes on when it is back. When nothing new
// can be paid, what runs may go on.
func (r Result) since(x Stop) time.Time {
	switch {
	case x.Reason == "workspace_offline":
		return later(r.step(), r.Resumed)
	case x.Scope == "plan" && x.Reason == "budget_exhausted":
		return r.Start
	}
	return r.step()
}

// claims tells whether an item that was dispatched takes a place, and whether what
// is left of its limit stays set aside. What is settled, unknown or committed counts
// in any case.
func (r Result) claims() (slot, money bool) {
	switch {
	case !r.Dispatched() || r.ended() || r.Status == unreadable:
		return false, false
	case r.Final:
		return r.InFlight > 0 && !r.cut() && r.Barred != "needs_decision", false
	case r.Paused:
		return false, r.Kept
	case r.Status == "stopped":
		return false, false
	}
	return !r.cut(), true
}

// held is what has to stay set aside for an item, besides what it has spent.
func (r Result) held(i Item) int64 {
	if _, money := r.claims(); money {
		return max(r.Cost.Committed, r.left(i))
	}
	return r.Cost.Committed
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
			out[id] = p.result(i, nil)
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
		return slices.Contains(outcomes[c.Exec], c.Outcome) && (c.Exec != "started" || !c.Start.IsZero()) && slices.Contains([]string{"model_turn", "tool_call", "preview"}, c.Role)
	})
}

// gather evaluates what was read and compares it with what the model claims.
func gather(i Item, a Activity, ev Evidence) Result {
	r := Result{
		Item: i.ID, Reasons: []string{}, Flags: []string{}, Start: a.Start, Reads: []Judgment{}, Attempts: []bool{}, Previews: []Unit{},
		Unreported: []Claim{}, FalseClaims: []Claim{}, Guesses: []Guess{}, Speculation: []string{}, Delivery: []Product{},
		Prepared: []string{}, Cost: a.Cost, Intervals: []Interval{}, Waiting: a.Waiting, End: lastEnd(a.Calls),
	}
	switch {
	case a.Report != nil:
		r.Closing = "report"
	case a.Closed:
		r.Closing = "closed"
	}
	source := newReader(ev)
	inside := i.Scope.keys()
	r.Scope = len(inside)
	// A preview that the item made itself may support a claim, but the scope
	// that has to be searched stays the one that was planned.
	allowed := map[string]bool{}
	own := func(u Unit) {
		if k := u.Key(); u.Kind == "preview" && !allowed[k] {
			allowed[k], r.Previews = true, append(r.Previews, u)
		}
	}
	for _, c := range a.Calls {
		if c.Preview != nil && c.worked() {
			own(*c.Preview)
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
		if r.CarriedFrom, r.CarriedUse = c.From, c.Calls; a.Start.IsZero() {
			r.End = c.End
		}
		for _, u := range c.Reads {
			if !inside[u.Key()] {
				own(u)
			}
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
	r.Hits = i.found(r.Reads)
	r.deliver(i, source)
	r.away = source.away
	r.Unreported = append(r.Unreported, r.Hits...)
	if a.Report != nil {
		r.compare(i, *a.Report, inside, allowed)
	}
	return r
}

func (r *Result) count(c Call) {
	r.Last = later(r.Last, c.Start)
	if !c.over() {
		r.InFlight++
	}
	if c.Exec == "unverified" {
		r.Lost++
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

// lastEnd is when the last work ended. It is zero as soon as work ran of which the
// end is not on record, since that may have been the last. What was refused before
// it began ends nothing, unless nothing came after it.
func lastEnd(calls []Call) (end time.Time) {
	for n, c := range calls {
		never := c.Start.IsZero() && (c.Outcome == "blocked" || c.Exec == "abandoned")
		if c.End.IsZero() && (!never || n == len(calls)-1) {
			return time.Time{}
		}
		end = later(end, c.End)
	}
	return end
}

// deliver lists the files that the evaluations rest on: those of each unit that was
// read, and those that it was compared with.
func (r *Result) deliver(i Item, ev *reader) {
	add := func(u Unit, path string) {
		digest, _ := ev.verified(u, path)
		r.Delivery = append(r.Delivery, Product{u, path, digest})
	}
	for _, j := range r.Reads {
		for _, path := range i.files(j.Unit) {
			add(j.Unit, path)
		}
	}
	if !slices.ContainsFunc(r.Reads, func(j Judgment) bool { return ev.whole(i, j.Unit) }) {
		return // then nothing was compared
	}
	for _, c := range i.Checks {
		if !c.compares() {
			continue
		}
		b := c.Baseline
		digest, _ := ev.verified(b.unit(), b.Path)
		if !slices.ContainsFunc(r.Delivery, func(x Product) bool { return x.Unit.Run == b.Run && x.Path == b.Path && x.SHA256 == digest }) {
			add(b.unit(), b.Path)
		}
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

// pauses are the times in which an item was stopped by itself: for the rest of the
// batch, or without its channel or a place until its next step. Without them it
// would come to another end only because time goes by. While its own work is cut off
// an item does not wait for a place yet, and uses up its time.
func (s Scene) pauses(p Plan, i Item, calls []Call) []Interval {
	var out []Interval
	cuts := slices.DeleteFunc(slices.Clone(s.Interruptions), func(v Interval) bool { return !slices.ContainsFunc(calls, v.hits) })
	slices.SortFunc(cuts, func(a, b Interval) int { return a.From.Compare(b.From) })
	for _, x := range s.Stops {
		if x.Batch != p.Batch() || x.Scope == "plan" || !x.covers(i) {
			continue
		}
		v := Interval{Reason: x.Reason, From: x.At}
		for _, c := range calls {
			if x.Scope != "item" && c.Start.After(x.At) && (v.To.IsZero() || c.Start.Before(v.To)) {
				v.To = c.Start
			}
		}
		if x.Scope != "place" {
			out = append(out, v)
			continue
		}
		if v.To.IsZero() {
			v.To = s.Now
		}
		out = append(out, v.without(cuts)...)
	}
	return out
}

// without is what is left of an interval that has an end. The others are in the order
// in which they began.
func (v Interval) without(others []Interval) (out []Interval) {
	for _, x := range others {
		if !x.meets(v.From, v.To) {
			continue
		}
		if x.From.After(v.From) {
			out = append(out, Interval{Reason: v.Reason, From: v.From, To: x.From})
		}
		if v.From = x.To; x.To.IsZero() {
			v.From = v.To
		}
	}
	return append(out, v)
}

// idle lists the times since from in which nothing at all could be done, up to the
// end that elapsed uses. They come in order, and those that overlap count once.
func (s Scene) idle(p Plan, from time.Time, pauses []Interval) (out []Span) {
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
			out, from = append(out, Span{from, to}), to
		}
	}
	return out
}

func total(list []Span) (sum time.Duration) {
	for _, x := range list {
		sum += x.End.Sub(x.Start)
	}
	return sum
}

// reach is when an item that began at from has used that much time.
func reach(from time.Time, used time.Duration, idle []Span) time.Time {
	at := from.Add(used)
	for _, x := range idle {
		if x.Start.Before(at) {
			at = at.Add(x.End.Sub(x.Start))
		}
	}
	return at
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

// minutes is the time after which the item has met its exit condition.
func (i Item) minutes() time.Duration {
	least := int64(mostMinutes)
	for _, e := range i.Exit {
		if e.Kind == "minutes" {
			least = min(least, e.Max)
		}
	}
	return time.Duration(least) * time.Minute
}

// used reports whether the budget of the item itself is gone.
func (r Result) used(i Item, elapsed time.Duration) bool {
	return r.spent() >= i.Budget.MaxMicros || r.Dispatched() && elapsed >= time.Duration(i.Budget.MaxMinutes)*time.Minute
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
	idle := s.idle(p, r.Start, s.pauses(p, i, a.Calls))
	r.Suspended = total(idle)
	r.cutOff(a, s)
	r.bar(p, i, s.Stops, s.Exhausted, s.Now)
	finished, why := r.finish() != "", ""
	// Only its time brought it here, and not the last work.
	if r.finish() == "minutes" && r.exit(i, 0) == "" && !r.End.IsZero() {
		r.End = later(r.End, reach(r.Start, i.minutes(), idle))
	}
	if r.Final {
		why = r.fail(a.Calls)
	}
	switch {
	case finished && r.InFlight == 0:
		// What was found stands, and what is out of reach may hold a hit. A model
		// that reported came to its end by itself, whatever failed on the way.
		if r.Failure != nil && a.Report == nil && len(r.Hits) == 0 && !r.away {
			r.set("failed", why)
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
	case r.Final && !finished:
		r.set("stopped", r.Barred)
	case r.Status == "offline":
	case !s.Now.Before(p.Window.End):
		r.set("stopped", "window_end")
	case s.Phase != "confirmed" && s.Phase != "active":
		r.set("stopped", s.Phase)
	case r.Paused && !r.Kept:
		r.set("stopped", "budget_exhausted")
	case r.away:
		r.set("offline", "evidence_offline")
	case r.Paused:
		r.set("running", "slot")
	}
	if r.ended() {
		r.Standing = Standing{}
	}
}

// cutOff finds whether the work under way was lost sight of, or the workspace itself.
func (r *Result) cutOff(a Activity, s Scene) {
	var why []string
	for _, v := range s.Interruptions {
		// Without a beginning nobody can tell what the work met with.
		hit := slices.ContainsFunc(a.Calls, func(c Call) bool {
			return !c.over() && c.sent() && !c.Start.IsZero() && v.hits(c) && v.meets(c.Start, s.Now)
		})
		if v.Reason == "workspace_offline" && slices.ContainsFunc(a.Calls, func(c Call) bool {
			return !c.Start.IsZero() && c.Start.Before(v.To) && (!c.over() || c.End.After(v.To))
		}) {
			r.Resumed = later(r.Resumed, v.To)
		}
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

// fail notes the step at which an item came to its end, and names its kind. It is
// final because nothing follows it, whoever decided that. The turn in which a model
// reports may fail after the report, so what ended last counts too.
func (r *Result) fail(calls []Call) string {
	if len(calls) == 0 {
		return ""
	}
	last := len(calls) - 1
	if !calls[last].failed() {
		for n, c := range calls {
			if !c.End.Before(calls[last].End) {
				last = n
			}
		}
	}
	c := calls[last]
	if !c.failed() || slices.ContainsFunc(calls[last+1:], func(x Call) bool { return !x.over() || !x.Start.Before(c.End) }) {
		return "" // or something came after it
	}
	r.Failure = &Failure{c.Job, c.Tool, c.Error}
	if c.Tool == "" {
		r.Failure.Step = c.Role
	}
	if c.Outcome == "blocked" {
		return "night_forbidden"
	}
	return map[string]string{"model_turn": "model_error", "tool_call": "tool_error", "preview": "preview_error"}[c.Role]
}

func (x Stop) covers(i Item) bool {
	return x.Scope == "plan" || (x.Scope == "item" || x.Scope == "place") && x.Target == i.ID || x.Scope == "channel" && x.Target == i.Channel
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
	case r.Status == unreadable || r.Final && r.finish() == "":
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
		// It had to wait for the others, so it did not come to its class before them.
		for _, d := range i.DependsOn {
			r.End = joint(r.End, results[d].End)
		}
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

// joint is when two things are done. Nobody can tell when one of the times is missing.
func joint(a, b time.Time) time.Time {
	if a.IsZero() || b.IsZero() {
		return time.Time{}
	}
	return later(a, b)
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
