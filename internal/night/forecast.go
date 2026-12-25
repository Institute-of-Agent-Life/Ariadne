package night

import (
	"maps"
	"slices"
	"time"
)

// Stop records why nothing more was started. It covers the whole plan, one
// item, or one channel. With the scope place it says only that an item was cut off
// and has to be given a place again. Reached lists the items that had met their exit
// condition by then. The others can no longer do so while the stop holds.
type Stop struct {
	Batch     string    `json:"batch"`
	Scope     string    `json:"scope"`
	Target    string    `json:"target"`
	Reason    string    `json:"reason"`
	At        time.Time `json:"at"`
	Completed []string  `json:"completed"`
	InFlight  []string  `json:"in_flight"`
	Pending   []string  `json:"pending"`
	Reached   []string  `json:"reached,omitempty"`
}

// Forecast is a simulated night in which every item takes its estimated time
// and all of its money, and every dependency succeeds.
type Forecast struct {
	Order      []string             `json:"order"`
	Start      map[string]time.Time `json:"start"`
	Finish     map[string]time.Time `json:"finish"`
	Priority   map[string]Priority  `json:"priority"`
	Latest     map[string]Latest    `json:"latest"`
	Dependents map[string][]string  `json:"dependents"`
	Reserved   []string             `json:"reserved"`
	Deferred   map[string]string    `json:"deferred"` // the first reason an item had to wait
	Stops      []Stop               `json:"stops"`
	Spent      int64                `json:"spent"`
}

// board is one moment of a night. Next and Predict both choose from it, so what
// a preview shows is what the core later does.
type board struct {
	g        *graph
	now      time.Time
	order    []string             // everything started or ended, in that order
	finish   map[string]time.Time // expected, for what is not done
	done     map[string]bool
	ended    map[string]time.Time // when what is done came to its end, unless nobody can tell
	failed   map[string]bool
	gone     map[string]bool   // its work ended, and it goes no further
	ready    map[string]bool   // waits only for others, since what it took over is enough
	flying   map[string]bool   // has work or money out, but no place in the night now
	veto     map[string]string // cannot start or go on, whatever is free
	left     map[string]int64  // of its limit, for what has not ended
	held     map[string]int64  // the part of that which total has in it
	slots    int
	total    int64 // settled, unknown and held
	ordinary int64 // the same without reserved items
	spent    int64 // settled and unknown
	dry      bool  // the stop for want of money is on record
}

// newBoard places every item by its result.
func newBoard(p Plan, est map[string]Estimate, results map[string]Result, before Ledger, now time.Time, slots int) (*board, error) {
	left, ready := map[string]time.Duration{}, map[string]bool{}
	for _, i := range p.Items {
		r, ok := results[i.ID]
		if !ok || r.Item != i.ID || r.Batch != p.Batch() {
			return nil, ErrState
		}
		r = p.result(i, results)
		if ready[i.ID] = !r.Dispatched() && r.Status == "queued" && r.Reached != ""; ready[i.ID] {
			left[i.ID] = 0
		}
		if r.Dispatched() && !r.ended() {
			left[i.ID] = max(est[i.ID].Duration-r.elapsed(p, now), time.Minute)
		}
	}
	g, e := newGraph(p, est, left)
	if e != nil {
		return nil, e
	}
	l, e := Sum(before, Tally(p, results))
	if e != nil {
		return nil, e
	}
	b := &board{
		g: g, now: now, finish: map[string]time.Time{}, done: map[string]bool{}, ended: map[string]time.Time{}, failed: map[string]bool{}, gone: map[string]bool{}, ready: ready,
		flying: map[string]bool{}, veto: map[string]string{}, left: map[string]int64{}, held: map[string]int64{},
		slots: slots, total: l.sum(), ordinary: l.Ordinary, spent: l.Settled + l.Unknown,
	}
	for _, id := range g.sequence {
		r := p.result(g.items[id], results)
		b.held[id] = r.held(g.items[id])
		if r.ended() || ready[id] {
			b.ended[id] = r.End
		}
		if !ready[id] {
			b.left[id] = r.left(g.items[id])
		}
		slot, money := r.claims()
		switch {
		case r.ended():
			b.done[id], b.failed[id], b.order = true, r.Status == "failed", append(b.order, id)
			continue
		case slot:
			b.finish[id], b.order = now.Add(left[id]), append(b.order, id)
		case r.InFlight > 0 || money && !r.Paused:
			b.flying[id] = true
		}
		switch {
		case r.Barred != "" && r.finish() == "":
			b.veto[id] = r.Barred
		case r.Status == "queued" && !ready[id] && r.used(g.items[id], 0):
			b.veto[id] = "budget_exhausted"
		case slot || r.Paused || r.Status == "queued":
		default:
			b.veto[id] = r.reason()
		}
		if b.gate(id) == "dependency_failed" && !b.begun(id) && b.veto[id] == "" {
			b.veto[id] = "dependency_failed"
		}
	}
	return b, nil
}

// gate applies the same rule as Assess to what was simulated so far.
func (b *board) gate(id string) string {
	return b.g.items[id].gate(func(d string) string {
		switch {
		case b.failed[d]:
			return "failed"
		case b.done[d]:
			return "ended"
		}
		return "open"
	})
}

func (b *board) begun(id string) bool { return slices.Contains(b.order, id) }

func (b *board) which(want func(string) bool) []string {
	out := []string{}
	for _, id := range b.order {
		if want(id) {
			out = append(out, id)
		}
	}
	return out
}

func (b *board) running() []string {
	return b.which(func(id string) bool { return !b.done[id] && !b.gone[id] })
}

// pending lists what could still start tonight.
func (b *board) pending() []string {
	out := []string{}
	for id := range b.g.items {
		if !b.begun(id) && b.veto[id] == "" {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

func (b *board) free() bool {
	return len(b.running()) < b.slots
}

// choose returns the items that could start now, beginning with the one to
// start. It is empty when none may. why holds the reason for each item refused.
func (b *board) choose() (line []string, why map[string]string) {
	why = map[string]string{}
	line = slices.DeleteFunc(b.pending(), func(id string) bool { return b.gate(id) != "" })
	b.g.sort(line)
	open := b.reserve()
	for n, id := range line {
		if why[id] = b.refusal(id, open); why[id] == "" {
			delete(why, id)
			return line[n:], why
		}
	}
	return nil, why
}

// refusal applies the budget of the plan. Reserved items may use all of it,
// ordinary ones only what is not kept back until every reserved item has ended.
// open lists the reserved items that can still start.
func (b *board) refusal(id string, open []string) string {
	most, price := b.g.plan.Budget, b.price(id)
	if price > max(0, most.MaxMicros-b.total) {
		return "budget_exhausted"
	}
	if b.g.reserved[id] {
		return ""
	}
	waits := false
	for r, reserved := range b.g.reserved {
		waits = waits || reserved && !b.done[r]
	}
	if waits && price > max(0, most.ordinary()-b.ordinary) {
		return "budget_exhausted"
	}
	// The share that is kept back was fixed beforehand. What those items still need
	// can be more than is left of it by now.
	kept := most.MaxMicros - b.total - price
	for _, r := range open {
		if kept -= b.price(r); kept < 0 && price > 0 {
			return "budget_exhausted"
		}
	}
	if waits && !b.fits(id, open) {
		return "reserve_time"
	}
	return ""
}

// price is what has to be set aside for an item to start or to go on.
func (b *board) price(id string) int64 { return max(0, b.left[id]-b.held[id]) }

// reserve lists the reserved items that have not started and can still run: neither
// they nor anything before them is ruled out. Each is looked at once.
func (b *board) reserve() []string {
	able, open := map[string]bool{}, []string{}
	for _, id := range b.g.sequence {
		able[id] = b.done[id] || b.veto[id] == "" && all(b.g.items[id].DependsOn, func(d string) bool { return able[d] })
		if able[id] && b.g.reserved[id] && !b.begun(id) {
			open = append(open, id)
		}
	}
	b.g.sort(open)
	return open
}

func (x Budget) ordinary() int64 {
	// Split so that the product cannot overflow.
	keep := 1000 - x.ReservePermille
	return x.MaxMicros/1000*keep + x.MaxMicros%1000*keep/1000
}

// fits tells whether every reserved item that can still run would end within
// the window if id started now.
func (b *board) fits(id string, open []string) bool {
	t, end := b.now, b.g.plan.Window.End
	ends := map[string]time.Time{id: t.Add(b.g.duration[id])}
	for r, at := range b.finish {
		ends[r] = at
	}
	over := func(r string) bool { at, ok := ends[r]; return b.done[r] || ok && !at.After(t) }
	left := slices.Clone(open)
	for len(left) > 0 {
		var busy []time.Time
		for _, at := range ends {
			if at.After(t) {
				busy = append(busy, at)
			}
		}
		n := slices.IndexFunc(left, func(r string) bool { return all(b.g.items[r].DependsOn, over) })
		if n >= 0 && len(busy) < b.slots {
			ends[left[n]] = t.Add(b.g.duration[left[n]])
			left = slices.Delete(left, n, n+1)
		} else if len(busy) > 0 {
			t = slices.MinFunc(busy, time.Time.Compare)
		} else {
			return false // no slot at all
		}
	}
	for r, at := range ends {
		if b.g.reserved[r] && at.After(end) {
			return false
		}
	}
	return true
}

func (b *board) begin(id string) {
	price := b.price(id)
	delete(b.flying, id)
	b.order = append(b.order, id)
	b.finish[id] = b.now.Add(b.g.duration[id])
	b.total += price
	if !b.g.reserved[id] {
		b.ordinary += price
	}
}

func (b *board) stop(reason string) Stop {
	p, waiting := b.g.plan, []string{}
	flying := slices.Sorted(maps.Keys(b.flying))
	for id := range b.g.items {
		if !b.begun(id) && !b.flying[id] {
			waiting = append(waiting, id)
		}
	}
	slices.Sort(waiting)
	return Stop{
		p.Batch(), "plan", p.ID, reason, b.now, b.which(func(id string) bool { return b.done[id] }), append(b.running(), flying...), waiting, nil,
	}
}

// Predict simulates the rest of the night from the results so far.
func Predict(p Plan, est map[string]Estimate, results map[string]Result, earlier Ledger, now time.Time) (Forecast, error) {
	return predict(p, est, results, earlier, now, nil, "")
}

// Fresh is the state of a batch in which nothing has started.
func Fresh(p Plan) map[string]Result {
	out := map[string]Result{}
	for _, i := range p.Items {
		out[i.ID] = Result{Batch: p.Batch(), Item: i.ID, Status: "queued", Scope: len(i.Scope.keys())}
	}
	return out
}

func predict(p Plan, est map[string]Estimate, results map[string]Result, earlier Ledger, now time.Time, first []string, last string) (Forecast, error) {
	if now.Before(p.Window.Start) {
		now = p.Window.Start
	}
	b, e := newBoard(p, est, results, earlier, now, p.Concurrency.Max)
	if e != nil {
		return Forecast{}, e
	}
	b.g.first, b.g.last = first, last
	f := Forecast{
		Order: []string{}, Start: map[string]time.Time{}, Finish: map[string]time.Time{}, Priority: map[string]Priority{}, Latest: map[string]Latest{},
		Dependents: map[string][]string{}, Reserved: []string{}, Deferred: map[string]string{}, Stops: []Stop{},
	}
	for _, i := range p.Items {
		f.Dependents[i.ID] = append([]string{}, b.g.children[i.ID]...)
		if b.g.reserved[i.ID] {
			f.Reserved = append(f.Reserved, i.ID)
		}
		if !b.done[i.ID] {
			f.Latest[i.ID] = b.g.latest[i.ID]
		}
		if why := b.veto[i.ID]; why != "" {
			f.Deferred[i.ID] = why
		}
	}
	slices.Sort(f.Reserved)
	for b.step(&f) {
	}
	f.Spent = b.total
	for id, at := range b.finish {
		if b.veto[id] == "" {
			f.Finish[id] = at
		}
	}
	return f, nil
}

// step starts one item or moves to the next moment. It reports false at the end
// of the night, or once nothing runs and nothing more can be paid.
func (b *board) step(f *Forecast) bool {
	end := b.g.plan.Window.End
	for id, at := range b.finish {
		if over := !at.After(b.now); over && b.veto[id] != "" {
			b.gone[id] = true
		} else if over && !b.done[id] {
			b.done[id], b.ended[id] = true, at
		}
	}
	for _, id := range b.g.sequence {
		if b.ready[id] && !b.done[id] && b.veto[id] == "" && b.gate(id) == "" {
			b.done[id], b.order = true, append(b.order, id)
			for _, d := range b.g.items[id].DependsOn {
				b.ended[id] = joint(b.ended[id], b.ended[d])
			}
			if at := b.ended[id]; !at.IsZero() {
				b.finish[id] = at
			}
		}
	}
	var line []string
	var why map[string]string
	if b.free() && b.now.Before(end) {
		line, why = b.choose()
	}
	for id, reason := range why {
		f.postpone(reason, []string{id})
	}
	if len(line) > 0 {
		id := line[0]
		f.Priority[id] = b.g.priority(line)
		b.begin(id)
		f.Order, f.Start[id] = append(f.Order, id), b.now
		return true
	}
	running, pending := b.running(), b.pending()
	broke, over := b.broke(pending, b.total, b.price), !b.now.Before(end)
	if !b.dry && !over && (broke || b.stuck(why)) {
		b.dry = true
		f.Stops = append(f.Stops, b.stop("budget_exhausted"))
		if broke {
			f.postpone("budget_exhausted", slices.DeleteFunc(slices.Clone(pending), func(id string) bool { return b.ready[id] }))
		}
	}
	switch {
	case len(running) == 0 && b.dry:
		f.postpone("dependency_pending", pending)
		return false
	case len(running)+len(pending) == 0:
		return false
	case over:
		if !b.dry { // nothing would have started anyway
			f.Stops = append(f.Stops, b.stop("window_end"))
		}
		f.postpone("window_end", pending)
		return false
	}
	next := end
	for _, id := range running {
		next = earlier(next, b.finish[id])
	}
	b.now = next
	return true
}

// postpone notes why items have to wait, unless there was a reason before.
func (f *Forecast) postpone(reason string, ids []string) {
	for _, id := range ids {
		if f.Deferred[id] == "" {
			f.Deferred[id] = reason
		}
	}
}

// broke reports whether nothing that waits for money could be paid once used is
// gone. need is what an item takes in addition to that.
func (b *board) broke(pending []string, used int64, need func(string) int64) bool {
	pending = slices.DeleteFunc(slices.Clone(pending), func(id string) bool { return b.ready[id] })
	return len(pending) > 0 && all(pending, func(id string) bool { return need(id) > max(0, b.g.plan.Budget.MaxMicros-used) })
}

// stuck reports whether money is missing and no work is under way that could give
// some back.
func (b *board) stuck(why map[string]string) bool {
	return len(b.running())+len(b.flying) == 0 && slices.Contains(slices.Collect(maps.Values(why)), "budget_exhausted")
}
