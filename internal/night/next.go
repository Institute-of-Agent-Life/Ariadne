package night

import (
	"slices"
	"time"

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

func (l Ledger) plus(m Ledger) Ledger {
	return Ledger{l.Settled + m.Settled, l.Unknown + m.Unknown, l.Committed + m.Committed, l.Ordinary + m.Ordinary}
}

// Tally adds up a batch. An item that is still active keeps the whole of its
// limit, so that it can finish. One that cannot be read counts as if it had
// used all of it.
func Tally(p Plan, results map[string]Result) Ledger { return tally(p, results, true) }

// TallyEnded adds up a batch that a newer version replaced. It starts nothing
// more, so only what its jobs have committed counts.
func TallyEnded(p Plan, results map[string]Result) Ledger { return tally(p, results, false) }

func tally(p Plan, results map[string]Result, live bool) (l Ledger) {
	reserved := closure(p)
	for _, i := range p.Items {
		r := results[i.ID]
		held := r.Cost.Committed
		if live && r.active() {
			held = max(held, i.Budget.MaxMicros-r.spent())
		}
		if r.Status == unreadable {
			held = i.Budget.MaxMicros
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
		if !ok {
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
// each item that is not dispatched yet. Exhausted lists the channels whose own
// budget is used up. Force holds the stops of the last decision.
type State struct {
	Phase     string
	Clock     clock.Reading
	Results   map[string]Result
	Estimates map[string]Estimate
	Earlier   Ledger
	Host      Host
	Needs     map[string]Needs
	Exhausted []string
	Force     []Stop
}

// Choice is the decision for one item. Do is dispatch, continue, finish, stop,
// wait or done. After finish and stop an item takes no further step, and work
// that is under way may end.
type Choice struct {
	Item     string    `json:"item"`
	Do       string    `json:"do"`
	Reason   string    `json:"reason"`
	Priority *Priority `json:"priority"`
}

// Decision covers every item once, in the order of the plan. Dispatch repeats
// the ones to start, first things first. Force holds the stops in effect, and
// Record the ones among them that are new and have to be stored.
type Decision struct {
	Items    []Choice `json:"items"`
	Dispatch []string `json:"dispatch"`
	Force    []Stop   `json:"force"`
	Record   []Stop   `json:"record"`
}

// Next decides what to start, what to stop and what has to wait. It is the only
// place that decides this.
func Next(p Plan, s State) (Decision, error) {
	if !slices.Contains(phases, s.Phase) || s.Earlier.sum() < 0 || s.Clock.At.IsZero() && !s.Clock.Lost {
		return Decision{}, ErrState
	}
	now := s.Clock.At
	b, e := newBoard(p, s.Estimates, s.Results, s.Earlier, now, s.Host.Limit)
	if e != nil {
		return Decision{}, e
	}
	d := &decision{p: p, s: s, b: b, choice: map[string]Choice{}}
	do, reason := d.gate()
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

// standing settles every item that is not a candidate for a free place.
func (d *decision) standing(i Item, do, reason string) error {
	r := d.s.Results[i.ID]
	switch {
	case r.ended():
		d.say(i.ID, "done", r.Status)
	case do != "":
		d.say(i.ID, do, reason)
	case r.Waiting != "":
		d.halt("item", i.ID, "needs_decision")
		d.say(i.ID, "stop", "needs_decision")
	case r.Dispatched():
		d.running(i, r)
	case r.Status != "queued":
		d.say(i.ID, "stop", r.reason())
	default:
		n, ok := d.s.Needs[i.ID]
		if !ok {
			return ErrState
		}
		if slices.Contains(d.s.Exhausted, i.Channel) {
			d.halt("channel", i.Channel, "budget_exhausted")
			d.b.veto[i.ID] = "budget_exhausted"
			d.say(i.ID, "stop", "budget_exhausted")
		} else if why := d.s.Host.offers(n); why != "" {
			d.b.veto[i.ID] = why
			d.say(i.ID, "wait", why)
		}
	}
	return nil
}

func (d *decision) running(i Item, r Result) {
	elapsed := r.elapsed(d.p, d.b.now)
	if why := r.exit(i, elapsed); why != "" {
		d.say(i.ID, "finish", why)
		return
	}
	switch {
	case slices.Contains(d.s.Exhausted, i.Channel):
		d.halt("channel", i.Channel, "budget_exhausted")
		d.say(i.ID, "stop", "budget_exhausted")
	case r.used(i, elapsed):
		d.halt("item", i.ID, "budget_exhausted")
		d.say(i.ID, "stop", "budget_exhausted")
	case r.Status == "offline" || r.Status == "blocked":
		d.say(i.ID, "wait", r.reason())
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
		v := d.b.g.priority(line)
		d.choice[line[0]] = Choice{line[0], "dispatch", "", &v}
		d.order = append(d.order, line[0])
		d.b.begin(line[0])
		why = map[string]string{}
	}
	pending := d.b.pending()
	broke := d.b.broke(pending, d.b.spent)
	stuck := len(d.b.running()) == 0 && short(why)
	if broke || stuck {
		d.halt("plan", d.p.ID, "budget_exhausted")
	}
	for _, id := range pending {
		i := d.b.g.items[id]
		switch {
		case broke || stuck && why[id] == "budget_exhausted":
			d.say(id, "stop", "budget_exhausted")
		case !all(i.DependsOn, func(x string) bool { return d.b.done[x] }):
			d.say(id, "wait", "dependency_pending")
		case why[id] != "":
			d.say(id, "wait", why[id])
		default:
			d.say(id, "wait", "slot")
		}
	}
}

// halt puts a stop in effect. One that already was keeps its first time.
func (d *decision) halt(scope, target, reason string) {
	same := func(x Stop) bool {
		return x.Batch == d.p.Batch() && x.Scope == scope && x.Target == target && x.Reason == reason
	}
	if slices.ContainsFunc(d.force, same) {
		return
	}
	if n := slices.IndexFunc(d.s.Force, same); n >= 0 {
		d.force = append(d.force, d.s.Force[n])
		return
	}
	x := d.b.stop(reason)
	x.Scope, x.Target = scope, target
	outside := func(id string) bool { return !x.covers(d.b.g.items[id]) }
	x.Completed = slices.DeleteFunc(x.Completed, outside)
	x.InFlight = slices.DeleteFunc(x.InFlight, outside)
	x.Pending = slices.DeleteFunc(x.Pending, outside)
	d.force = append(d.force, x)
}

func (d *decision) close() Decision {
	out := Decision{Items: []Choice{}, Dispatch: append([]string{}, d.order...), Force: append([]Stop{}, d.force...), Record: []Stop{}}
	for _, i := range d.p.Items {
		out.Items = append(out.Items, d.choice[i.ID])
	}
	for _, x := range d.force {
		if !slices.ContainsFunc(d.s.Force, func(y Stop) bool { return x.key() == y.key() }) {
			out.Record = append(out.Record, x)
		}
	}
	return out
}

func (x Stop) key() [5]string {
	return [5]string{x.Batch, x.Scope, x.Target, x.Reason, x.At.Format(time.RFC3339Nano)}
}
