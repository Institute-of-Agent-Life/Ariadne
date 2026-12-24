package night

import (
	"maps"
	"math"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/clock"
)

// Ledger adds up the costs of one or more batches. Ordinary is the part of the
// sum that is not for reserved items or what they depend on.
type Ledger struct {
	Settled   int64 `json:"settled"`
	Unknown   int64 `json:"unknown"`
	Committed int64 `json:"committed"`
	Ordinary  int64 `json:"ordinary"`
}

func (l Ledger) sum() int64 { return l.Settled + l.Unknown + l.Committed }

// plus adds without passing the largest number unnoticed.
func plus(a, b int64) (int64, bool) {
	return a + b, a >= 0 && b >= 0 && a <= math.MaxInt64-b
}

// Sum adds up ledgers. It refuses parts below zero and sums that no number can
// hold, since either would make money out of nothing.
func Sum(list ...Ledger) (Ledger, error) {
	var out Ledger
	for _, l := range list {
		for _, x := range [][2]*int64{{&out.Settled, &l.Settled}, {&out.Unknown, &l.Unknown}, {&out.Committed, &l.Committed}, {&out.Ordinary, &l.Ordinary}} {
			sum, ok := plus(*x[0], *x[1])
			if !ok {
				return Ledger{}, ErrState
			}
			*x[0] = sum
		}
	}
	if x, ok := plus(out.Settled, out.Unknown); !ok || x > math.MaxInt64-out.Committed {
		return Ledger{}, ErrState
	}
	return out, nil
}

// Tally adds up a batch. An item that can go on keeps the whole of its limit, so
// that it can finish. One without a record that can be read, or with the record of
// another batch, counts as if it had used all of it.
func Tally(p Plan, results map[string]Result) Ledger { return tally(p, results, true) }

// TallyEnded adds up a batch that a newer version replaced. It starts nothing
// more, so only what its jobs have committed counts.
func TallyEnded(p Plan, results map[string]Result) Ledger { return tally(p, results, false) }

func tally(p Plan, results map[string]Result, live bool) (l Ledger) {
	reserved := closure(p)
	for _, i := range p.Items {
		r := p.result(i, results)
		held := r.Cost.Committed
		switch {
		case r.Status == unreadable:
			held = i.Budget.MaxMicros
		case live:
			held = r.held(i)
		}
		l.Settled += r.Cost.Settled
		l.Unknown += r.Cost.Unknown
		l.Committed += held
		if !reserved[i.ID] {
			l.Ordinary += r.spent() + held
		}
	}
	return l
}

// left is what the limit of the item still allows it to spend.
func (r Result) left(i Item) int64 { return max(0, i.Budget.MaxMicros-r.spent()) }

// closure finds the reserved items and everything they depend on.
func closure(p Plan) map[string]bool {
	out := map[string]bool{}
	var add func(string)
	add = func(id string) {
		if i, ok := p.item(id); ok && !out[id] {
			out[id] = true
			for _, d := range i.DependsOn {
				add(d)
			}
		}
	}
	for _, i := range p.Items {
		if i.Reserve {
			add(i.ID)
		}
	}
	return out
}

// Gap says that the reserve cannot pay for the items it is meant for.
type Gap struct {
	Items    []string `json:"items"`
	Needed   int64    `json:"needed"`
	Reserved int64    `json:"reserved"`
}

// ReserveGap compares the reserve with the estimated cost of the reserved items
// and all that they depend on. The researcher decides what to change.
func ReserveGap(p Plan, est map[string]Estimate) (*Gap, error) {
	g := Gap{Items: []string{}, Reserved: p.Budget.MaxMicros - p.Budget.ordinary()}
	for id := range closure(p) {
		e, ok := est[id]
		if !ok || !between(e.Micros, 0, mostMicros) {
			return nil, ErrState
		}
		g.Items, g.Needed = append(g.Items, id), g.Needed+e.Micros
	}
	if g.Needed <= g.Reserved {
		return nil, nil
	}
	slices.Sort(g.Items)
	return &g, nil
}

// Limit is how many items may run at once. It drops when the researcher begins
// to use the computer and returns after five idle minutes. yielding is the last
// answer. An idle time below zero is unknown and changes nothing.
func Limit(c Concurrency, yielding bool, idle int64) (limit int, yields bool) {
	switch {
	case idle >= 0 && idle < 60:
		yielding = true
	case idle > 300:
		yielding = false
	}
	if yielding {
		return c.WhenActive, true
	}
	return c.Max, false
}

// Host is what the computer offers now. A zero Host offers nothing.
type Host struct {
	Workspace bool     // the workspace can be read and written
	Network   bool     // the network is reachable
	Volumes   []string // the volumes that are mounted
	Limit     int      // from Limit
}

func (h Host) offers(n Needs) string {
	if n.Network && !h.Network {
		return "network_offline"
	}
	if !all(n.Volumes, func(v string) bool { return slices.Contains(h.Volumes, v) }) {
		return "volume_offline"
	}
	return ""
}

// State is everything that the next decision depends on. Needs has an entry for
// each item that is not dispatched yet, and may have one for an item that waits for
// a place again. Exhausted lists the channels whose own budget is used up. Stops are
// all that are on record for this batch, with the marks of the scope place.
type State struct {
	Phase     string
	Clock     clock.Reading
	Results   map[string]Result
	Estimates map[string]Estimate
	Earlier   Ledger
	Host      Host
	Needs     map[string]Needs
	Exhausted []string
	Stops     []Stop
}

// Choice is the decision for one item. Do is dispatch, continue, finish, stop,
// wait or done. After finish and stop an item takes no further step, and work
// that is under way may end. An item that had given its place away gets one like a
// new item, so its continue has a priority too.
type Choice struct {
	Item     string    `json:"item"`
	Do       string    `json:"do"`
	Reason   string    `json:"reason"`
	Priority *Priority `json:"priority"`
}

// Decision covers every item once, in the order of the plan. Dispatch repeats
// the ones to start, first things first. Force holds the stops in effect. Record
// holds the ones among them that are new and have to be stored, and a mark of the
// scope place for each item that gives its place away. Such a mark stops nothing.
type Decision struct {
	Items    []Choice `json:"items"`
	Dispatch []string `json:"dispatch"`
	Force    []Stop   `json:"force"`
	Record   []Stop   `json:"record"`
}

// Next decides what to start, what to stop and what has to wait. It is the only
// place that decides this.
func Next(p Plan, s State) (Decision, error) {
	if !slices.Contains(phases, s.Phase) || s.Clock.At.IsZero() && !s.Clock.Lost {
		return Decision{}, ErrState
	}
	now := s.Clock.At
	s.Results = maps.Clone(s.Results)
	for _, i := range p.Items {
		if r, ok := s.Results[i.ID]; ok && r.Item == i.ID && r.Batch == p.Batch() {
			if r = p.result(i, s.Results); !s.Clock.Lost {
				r.bar(p, i, s.Stops, s.Exhausted, now)
			}
			s.Results[i.ID] = r
		}
	}
	b, e := newBoard(p, s.Estimates, s.Results, s.Earlier, now, s.Host.Limit)
	if e != nil {
		return Decision{}, e
	}
	d := &decision{p: p, s: s, b: b, choice: map[string]Choice{}}
	do, reason := d.gate()
	if do == "" {
		d.holds()
	}
	for _, i := range p.Items {
		if e := d.standing(i, do, reason); e != nil {
			return Decision{}, e
		}
	}
	if do == "" {
		d.dispatch()
	}
	return d.close(), nil
}

type decision struct {
	p      Plan
	s      State
	b      *board
	choice map[string]Choice
	order  []string
	force  []Stop
	record []Stop
}

func (d *decision) say(id, do, reason string) {
	d.choice[id] = Choice{Item: id, Do: do, Reason: reason}
}

// gate holds back the whole plan. After a restart with an untrusted clock no
// time can be derived, so every permission counts as expired.
func (d *decision) gate() (do, reason string) {
	now, w := d.b.now, d.p.Window
	switch {
	case d.s.Phase != "confirmed" && d.s.Phase != "active":
		if (d.s.Phase == "superseded" || d.s.Phase == "revoked") && !d.s.Clock.Lost {
			d.halt("plan", d.p.ID, d.s.Phase)
		}
		return "stop", d.s.Phase
	case d.s.Clock.Lost:
		return "stop", "clock_lost"
	case !now.Before(w.End):
		d.halt("plan", d.p.ID, "window_end")
		return "stop", "window_end"
	case !d.s.Host.Workspace:
		d.halt("plan", d.p.ID, "workspace_offline")
		return "stop", "workspace_offline"
	case now.Before(w.Start):
		return "wait", "before_window"
	}
	return "", ""
}

// holds puts the stops of single items and of channels in effect, whatever else
// keeps them waiting at the same time.
func (d *decision) holds() {
	for _, i := range d.p.Items {
		r := d.s.Results[i.ID]
		switch {
		case r.ended() || r.Barred == "" || r.finish() != "":
		case r.Final && r.Reached != "": // that stop is on record
		case r.Final:
			d.halt("item", i.ID, r.Barred)
		case r.Dispatched() || r.Status == "queued":
			d.halt("channel", i.Channel, r.Barred)
		}
		if slot, money := r.claims(); money && !slot && !r.Paused {
			d.halt("place", i.ID, r.reason())
		}
	}
}

// standing settles every item that is not a candidate for a free place.
func (d *decision) standing(i Item, do, reason string) error {
	r := d.s.Results[i.ID]
	n, listed := d.s.Needs[i.ID]
	switch {
	case r.ended():
		d.say(i.ID, "done", r.Status)
	case do != "":
		d.say(i.ID, do, reason)
	case r.Dispatched() && !r.Paused:
		d.running(i, r)
	case r.Barred != "":
		d.say(i.ID, "stop", r.Barred)
	case !r.Dispatched() && r.Status == "offline":
		d.say(i.ID, "wait", r.reason())
	case !r.Dispatched() && r.Status != "queued":
		d.say(i.ID, "stop", r.reason())
	case !r.Dispatched() && !listed:
		return ErrState
	default:
		if why := d.s.Host.offers(n); why != "" && !d.b.ready[i.ID] {
			d.b.veto[i.ID] = why
			d.say(i.ID, "wait", why)
		}
	}
	return nil
}

func (d *decision) running(i Item, r Result) {
	switch why := r.finish(); {
	case why != "":
		d.say(i.ID, "finish", why)
	case r.Barred != "":
		d.say(i.ID, "stop", r.Barred)
	case r.Status == "offline" || r.Status == "blocked":
		d.say(i.ID, "wait", r.reason())
	case r.Status == "stopped":
		d.say(i.ID, "stop", r.reason())
	default:
		d.say(i.ID, "continue", "")
	}
}

// dispatch fills the free places one by one. Each start changes what is left
// for the next.
func (d *decision) dispatch() {
	why := map[string]string{}
	for d.b.free() {
		var line []string
		if line, why = d.b.choose(); len(line) == 0 {
			break
		}
		id, v, do := line[0], d.b.g.priority(line), "continue"
		if !d.s.Results[id].Dispatched() {
			do, d.order = "dispatch", append(d.order, id)
		}
		d.choice[id] = Choice{id, do, "", &v}
		d.b.begin(id)
		why = map[string]string{}
	}
	pending := d.b.pending()
	// What others have set aside may still come back, so only what is spent counts.
	broke := d.b.broke(pending, d.b.spent, func(id string) int64 { return d.b.left[id] })
	stuck := d.b.stuck(why)
	if broke || stuck {
		d.halt("plan", d.p.ID, "budget_exhausted")
	}
	for _, id := range pending {
		switch {
		case d.b.ready[id]:
			d.say(id, "wait", "dependency_pending")
		case broke || stuck && why[id] == "budget_exhausted":
			d.say(id, "stop", "budget_exhausted")
		case d.b.gate(id) != "":
			d.say(id, "wait", "dependency_pending")
		case why[id] != "":
			d.say(id, "wait", why[id])
		default:
			d.say(id, "wait", "slot")
		}
	}
}

// halt puts a stop in effect. One that is on record already keeps its first time.
func (d *decision) halt(scope, target, reason string) {
	x := d.b.stop(reason)
	x.Scope, x.Target = scope, target
	if slices.ContainsFunc(d.force, x.same) {
		return
	}
	for n := range slices.Backward(d.s.Stops) {
		if y := d.s.Stops[n]; x.same(y) && d.lasts(y) {
			d.keep(y)
			return
		}
	}
	outside := func(id string) bool { return !x.covers(d.b.g.items[id]) }
	x.Completed = slices.DeleteFunc(x.Completed, outside)
	x.InFlight = slices.DeleteFunc(x.InFlight, outside)
	x.Pending = slices.DeleteFunc(x.Pending, outside)
	for _, i := range d.p.Items {
		if r := d.s.Results[i.ID]; x.covers(i) && r.Reached != "" && r.finish() != "" {
			x.Reached = append(x.Reached, i.ID)
		}
	}
	d.keep(x)
	d.record = append(d.record, x)
}

func (d *decision) keep(x Stop) {
	if x.Scope != "place" {
		d.force = append(d.force, x)
	}
}

// lasts tells whether a stop that holds now is the one on record. It is another one
// when something that it covers went on in between.
func (d *decision) lasts(x Stop) bool {
	if x.lasting() {
		return true
	}
	return all(d.p.Items, func(i Item) bool {
		r := d.s.Results[i.ID]
		at := r.step()
		if x.Reason == "budget_exhausted" && x.Scope == "plan" {
			at = r.Start // what runs may go on when nothing new can be paid
		}
		return !x.covers(i) || !at.After(x.At)
	})
}

func (x Stop) same(y Stop) bool {
	return x.Batch == y.Batch && x.Scope == y.Scope && x.Target == y.Target && x.Reason == y.Reason
}

func (d *decision) close() Decision {
	out := Decision{
		Items: []Choice{}, Dispatch: append([]string{}, d.order...), Force: append([]Stop{}, d.force...), Record: append([]Stop{}, d.record...),
	}
	for _, i := range d.p.Items {
		out.Items = append(out.Items, d.choice[i.ID])
	}
	return out
}
