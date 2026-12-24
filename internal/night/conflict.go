package night

import (
	"maps"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Delay is how much later an item ends than it should.
type Delay struct {
	Item string        `json:"item"`
	By   time.Duration `json:"by"`
}

// Due lists the items that one deadline waits for. Short are the ones among Met
// that take some of the time to review and to repair, and how much. Unfinished
// ones would not end within the window, or have a class and nobody knows since
// when, so no delay can be given for them.
type Due struct {
	Deadline   Deadline `json:"deadline"`
	Met        []string `json:"met"`
	Short      []Delay  `json:"short"`
	Late       []Delay  `json:"late"`
	Unfinished []string `json:"unfinished"`
}

func (d Due) kept() bool { return len(d.Late) == 0 && len(d.Unfinished) == 0 }

// By is the longest delay.
func (d Due) By() time.Duration {
	var most time.Duration
	for _, x := range d.Late {
		most = max(most, x.By)
	}
	return most
}

// Dues compares a forecast with every deadline of the plan. An item that has a
// class already is held to the time at which its work really ended.
func Dues(p Plan, f Forecast, results map[string]Result) []Due {
	out := []Due{}
	for _, d := range p.Deadlines {
		x := Due{Deadline: d, Met: []string{}, Short: []Delay{}, Late: []Delay{}, Unfinished: []string{}}
		for _, i := range p.Items {
			if i.DeliverBy == nil || *i.DeliverBy != d.ID {
				continue
			}
			at, planned := f.Finish[i.ID]
			r := Result{}
			if _, known := results[i.ID]; known {
				r = p.result(i, results)
			}
			if r.ended() || r.Status == unreadable {
				at, planned = r.End, !r.End.IsZero()
			}
			switch {
			case !planned || at.After(p.Window.End) && !r.ended():
				x.Unfinished = append(x.Unfinished, i.ID)
			case at.After(d.At):
				x.Late = append(x.Late, Delay{i.ID, at.Sub(d.At)})
			default:
				x.Met = append(x.Met, i.ID)
				if by := at.Sub(p.ready(d)); by > 0 {
					x.Short = append(x.Short, Delay{i.ID, by})
				}
			}
		}
		out = append(out, x)
	}
	return out
}

// Broken lists the hard deadlines that cannot be kept.
func Broken(dues []Due) []string {
	out := []string{}
	for _, d := range dues {
		if d.Deadline.Hard && !d.kept() {
			out = append(out, d.Deadline.ID)
		}
	}
	return out
}

// Option is one of two ways through the night.
type Option struct {
	Forecast Forecast `json:"forecast"`
	Dues     []Due    `json:"dues"`
}

// Conflict compares the plan as it is, A, with a draft that also takes in new
// items, B. Common are the cheap steps that both begin with. They may go first
// because no hard deadline suffers in either option.
type Conflict struct {
	PlanID      string   `json:"plan_id"`
	BaseVersion int      `json:"base_version"`
	New         []string `json:"new"`
	A           Option   `json:"a"`
	B           Option   `json:"b"`
	Common      []string `json:"common"`
}

// Decide reports whether the researcher has to choose, because the new items
// would break a deadline that the plan keeps.
func (c Conflict) Decide() bool { return len(c.lost()) > 0 }

// lost lists the deadlines that only the plan without the new items keeps.
func (c Conflict) lost() []string {
	out := []string{}
	for n, d := range c.B.Dues {
		if !d.kept() && c.A.Dues[n].kept() {
			out = append(out, d.Deadline.ID)
		}
	}
	return out
}

// Compare simulates both options from the same moment. past holds the batches of
// the plan up to the one that runs now, which is the plan as it is. b must be the
// next version of it with items added and nothing else changed. It begins as it
// would after its confirmation: with what Carry takes over and Assess makes of it.
func Compare(past []Past, b Plan, est map[string]Estimate, ev Evidence, s Scene, before Ledger) (Conflict, error) {
	if len(past) == 0 {
		return Conflict{}, ErrState
	}
	a, results := past[len(past)-1].Plan, past[len(past)-1].Results
	c := Conflict{PlanID: a.ID, BaseVersion: a.Version, New: []string{}, Common: []string{}}
	rest := b
	rest.Version, rest.Items = a.Version, a.Items
	if b.Version != a.Version+1 || !same(a, rest) || len(b.Items) <= len(a.Items) {
		return c, ErrState
	}
	for _, i := range b.Items {
		if _, known := a.item(i.ID); !known {
			c.New = append(c.New, i.ID)
		}
	}
	for _, i := range a.Items {
		if j, ok := b.item(i.ID); !ok || !same(i, j) {
			return c, ErrState
		}
	}
	carried, e := Carry(past, b)
	if e != nil {
		return c, e
	}
	work := map[string]Activity{}
	for _, i := range b.Items {
		if x, ok := carried[i.ID]; ok {
			work[i.ID] = Activity{Carried: &x}
		} else {
			work[i.ID] = Activity{}
		}
	}
	both, e := Assess(b, work, ev, s)
	if e != nil {
		return c, e
	}
	all, e := Sum(before, TallyEnded(a, results))
	if e != nil {
		return c, e
	}
	option := func(p Plan, r map[string]Result, l Ledger, first []string) (Option, error) {
		f, e := predict(p, est, r, l, s.Now, first, "")
		return Option{f, Dues(p, f, r)}, e
	}
	if c.A, e = option(a, results, before, nil); e != nil {
		return c, e
	}
	if c.B, e = option(b, both, all, nil); e != nil {
		return c, e
	}
	cheap := shared(a, c.A.Forecast.Order, c.B.Forecast.Order)
	x, e1 := option(a, results, before, cheap)
	y, e2 := option(b, both, all, cheap)
	if e1 == nil && e2 == nil && len(Broken(x.Dues))+len(Broken(y.Dues)) == 0 {
		c.Common = cheap
	}
	return c, nil
}

func same(a, b any) bool {
	x, e1 := refs.Digest(a)
	y, e2 := refs.Digest(b)
	return e1 == nil && e2 == nil && x == y
}

// shared lists the steps before the two orders part that cost less than an
// average item of the plan.
func shared(p Plan, a, b []string) []string {
	var sum int64
	for _, i := range p.Items {
		sum += i.Budget.MaxMicros
	}
	out := []string{}
	for n := 0; n < min(len(a), len(b)) && a[n] == b[n]; n++ {
		if i, _ := p.item(a[n]); i.Budget.MaxMicros*int64(len(p.Items)) < sum {
			out = append(out, a[n])
		}
	}
	return out
}

// Effect is how much further a deadline slips when an item goes last.
type Effect struct {
	Deadline   string        `json:"deadline"`
	By         time.Duration `json:"by"`
	Unfinished bool          `json:"unfinished"`
}

// Postponed simulates the night once for each item that has not started, with
// that item behind all others, and lists the deadlines that slip.
func Postponed(p Plan, est map[string]Estimate, results map[string]Result, earlier Ledger, now time.Time) (map[string][]Effect, error) {
	base, e := predict(p, est, results, earlier, now, nil, "")
	if e != nil {
		return nil, e
	}
	before := Dues(p, base, results)
	out := map[string][]Effect{}
	for _, id := range base.Order {
		f, e := predict(p, est, results, earlier, now, nil, id)
		if e != nil {
			return nil, e
		}
		out[id] = []Effect{}
		for n, d := range Dues(p, f, results) {
			by, lost := max(0, d.By()-before[n].By()), len(d.Unfinished) > len(before[n].Unfinished)
			if by > 0 || lost {
				out[id] = append(out[id], Effect{d.Deadline.ID, by, lost})
			}
		}
	}
	return out, nil
}

// Situation is one set of inputs for the latest times to decide.
type Situation struct {
	Plan      Plan
	Estimates map[string]Estimate
	Results   map[string]Result
	Earlier   Ledger
	Now       time.Time
}

func (s Situation) predict() (Forecast, error) {
	return Predict(s.Plan, s.Estimates, s.Results, s.Earlier, s.Now)
}

// Reminder says that a decision is needed earlier than before, and why:
// deadline, estimate, or progress when the item would now start after its
// latest time.
type Reminder struct {
	Item string    `json:"item"`
	Was  time.Time `json:"was"`
	Now  time.Time `json:"now"`
	Why  []string  `json:"why"`
}

// Reminders compares two situations of the same plan. An item is listed when
// its latest time moved forward or can no longer be met.
func Reminders(before, after Situation) ([]Reminder, error) {
	a, e := before.predict()
	if e != nil {
		return nil, e
	}
	b, e := after.predict()
	if e != nil {
		return nil, e
	}
	// Changing one input alone shows whether it moved the time.
	deadlines, estimates := before, before
	deadlines.Plan.Deadlines, deadlines.Plan.Window = after.Plan.Deadlines, after.Plan.Window
	deadlines.Plan.ReviewMinutes, deadlines.Plan.RemedyMinutes = after.Plan.ReviewMinutes, after.Plan.RemedyMinutes
	estimates.Estimates = maps.Clone(before.Estimates)
	maps.Copy(estimates.Estimates, after.Estimates)
	x, e := deadlines.predict()
	if e != nil {
		return nil, e
	}
	y, e := estimates.predict()
	if e != nil {
		return nil, e
	}
	behind := func(f Forecast, id string) bool {
		at, ok := f.Start[id]
		return ok && at.After(f.Latest[id].All)
	}
	out := []Reminder{}
	for _, i := range after.Plan.Items {
		was, ok := a.Latest[i.ID]
		now, left := b.Latest[i.ID]
		if !ok || !left || after.Results[i.ID].Dispatched() {
			continue
		}
		r := Reminder{Item: i.ID, Was: was.All, Now: now.All, Why: []string{}}
		if now.All.Before(was.All) {
			if x.Latest[i.ID].All.Before(was.All) {
				r.Why = append(r.Why, "deadline")
			}
			if y.Latest[i.ID].All.Before(was.All) {
				r.Why = append(r.Why, "estimate")
			}
			if len(r.Why) == 0 {
				r.Why = append(r.Why, "plan")
			}
		}
		if behind(b, i.ID) && !behind(a, i.ID) {
			r.Why = append(r.Why, "progress")
		}
		if len(r.Why) > 0 {
			out = append(out, r)
		}
	}
	return out, nil
}
