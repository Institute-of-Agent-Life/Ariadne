package night

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Sample is what one finished item of the same kind and channel took. Duration
// leaves out the time in which the computer could not work, as a result does.
type Sample struct {
	Study    refs.Study
	Kind     string
	Channel  string
	Duration time.Duration
	Micros   int64
}

// Estimate is what an item is expected to take. Without a sample it is the
// limit of the item, and Samples is zero. Spread is the interquartile range.
type Estimate struct {
	Duration time.Duration `json:"duration"`
	Spread   time.Duration `json:"spread"`
	Micros   int64         `json:"micros"`
	Samples  int           `json:"samples"`
}

// Estimates reads the durations of finished work. A lower tolerance for risk
// takes a higher percentile.
func Estimates(p Plan, past []Sample) map[string]Estimate {
	percent := map[string]int{"low": 90, "medium": 75, "high": 50}[p.Risk]
	out := map[string]Estimate{}
	for _, i := range p.Items {
		var took []time.Duration
		var cost []int64
		for _, s := range past {
			if s.Study == p.Study && s.Kind == i.Kind && s.Channel == i.Channel && s.Duration >= 0 && s.Micros >= 0 {
				took, cost = append(took, s.Duration), append(cost, s.Micros)
			}
		}
		if len(took) == 0 {
			out[i.ID] = Estimate{Duration: time.Duration(i.Budget.MaxMinutes) * time.Minute, Micros: i.Budget.MaxMicros}
			continue
		}
		out[i.ID] = Estimate{
			percentile(took, percent), percentile(took, 75) - percentile(took, 25), percentile(cost, percent), len(took),
		}
	}
	return out
}

// percentile takes the nearest rank, so the result is always a recorded value.
func percentile[T cmp.Ordered](list []T, percent int) T {
	list = slices.Sorted(slices.Values(list))
	return list[max(0, (len(list)*percent+99)/100-1)]
}

// Latest holds the latest times at which an item can start. Hard follows only
// hard deadlines and is nil when none depends on the item. All follows every
// deadline and the end of the window. It is also the latest time to decide.
type Latest struct {
	Hard *time.Time `json:"hard"`
	All  time.Time  `json:"all"`
}

// Weight is the priority of an item: its own or that of an item that needs it,
// whichever is higher as a whole.
type Weight struct {
	Hard      bool  `json:"hard"`
	Must      bool  `json:"must"`
	ShakeCore int64 `json:"shake_core"`
	Value     int64 `json:"value"`
}

func (a Weight) compare(b Weight) int {
	return cmp.Or(flag(a.Hard, b.Hard), flag(a.Must, b.Must), cmp.Compare(a.ShakeCore, b.ShakeCore), cmp.Compare(a.Value, b.Value))
}

func flag(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// Priority says why an item went first: the first of the six rules that
// separated it from Over, the next item in line. The last rule is the id.
type Priority struct {
	Rule   int    `json:"rule"`
	Over   string `json:"over"`
	Weight Weight `json:"weight"`
	Latest Latest `json:"latest"`
}

// graph holds what follows from a plan and the estimates alone.
type graph struct {
	plan     Plan
	items    map[string]Item
	sequence []string // every item after all that it depends on
	children map[string][]string
	duration map[string]time.Duration
	latest   map[string]Latest
	weight   map[string]Weight
	reserved map[string]bool // reserved items and all that they depend on
	first    []string        // goes before all others
	last     string          // goes after all others
}

// newGraph works backwards from the deadlines. left replaces the estimate of
// items that already run.
func newGraph(p Plan, est map[string]Estimate, left map[string]time.Duration) (*graph, error) {
	order, ok := sequence(p.Items)
	if !ok {
		return nil, ErrCycle
	}
	g := &graph{
		plan: p, sequence: order, items: map[string]Item{}, children: map[string][]string{},
		duration: map[string]time.Duration{}, latest: map[string]Latest{}, weight: map[string]Weight{}, reserved: map[string]bool{},
	}
	for _, i := range p.Items {
		e, ok := est[i.ID]
		if !ok || e.Duration < 0 || e.Micros < 0 {
			return nil, ErrState
		}
		g.items[i.ID], g.duration[i.ID] = i, e.Duration
		if d, ok := left[i.ID]; ok {
			g.duration[i.ID] = d
		}
		for _, d := range i.DependsOn {
			g.children[d] = append(g.children[d], i.ID)
		}
	}
	for _, id := range slices.Backward(order) {
		slices.Sort(g.children[id])
		g.back(id)
	}
	return g, nil
}

// back derives one item from its dependents, which are done already.
func (g *graph) back(id string) {
	i, p := g.items[id], g.plan
	d, due := p.deadline(i.DeliverBy)
	all := p.Window.End
	if due {
		all = p.ready(d)
	}
	var hard *time.Time
	if due && d.Hard {
		at := all
		hard = &at
	}
	w := Weight{due && d.Hard, i.Must, i.ShakeCore, i.Value}
	g.reserved[id] = g.reserved[id] || i.Reserve
	for _, c := range g.children[id] {
		next := g.latest[c]
		all = earlier(all, next.All)
		if next.Hard != nil && (hard == nil || next.Hard.Before(*hard)) {
			hard = next.Hard
		}
		if g.weight[c].compare(w) > 0 {
			w = g.weight[c]
		}
		g.reserved[id] = g.reserved[id] || g.reserved[c]
	}
	l := Latest{All: all.Add(-g.duration[id])}
	if hard != nil {
		t := hard.Add(-g.duration[id])
		l.Hard = &t
	}
	g.latest[id], g.weight[id] = l, w
}

// ready is when an item has to end so that the time to review and to repair it
// is left before its deadline.
func (p Plan) ready(d Deadline) time.Time {
	return d.At.Add(-time.Duration(p.ReviewMinutes+p.RemedyMinutes) * time.Minute)
}

func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// compare orders two items that could both start. The rule is the number of the
// first one that tells them apart.
func (g *graph) compare(a, b string) (order, rule int) {
	x, y, v, w := g.latest[a], g.latest[b], g.weight[a], g.weight[b]
	for n, c := range []int{
		sooner(x.Hard, y.Hard),
		flag(w.Must, v.Must),
		cmp.Compare(w.ShakeCore, v.ShakeCore),
		cmp.Compare(w.Value, v.Value),
		x.All.Compare(y.All),
	} {
		if c != 0 {
			return c, n + 1
		}
	}
	return strings.Compare(a, b), 6
}

// sooner puts the earlier of two times first, and one that is not there last.
func sooner(a, b *time.Time) int {
	if a == nil || b == nil {
		return flag(a == nil, b == nil)
	}
	return a.Compare(*b)
}

func (g *graph) sort(ids []string) {
	place := func(id string) int {
		if n := slices.Index(g.first, id); n >= 0 {
			return n - len(g.first)
		}
		return flag(id == g.last, false)
	}
	slices.SortFunc(ids, func(a, b string) int {
		c, _ := g.compare(a, b)
		return cmp.Or(cmp.Compare(place(a), place(b)), c)
	})
}

// priority explains why line[0] is ahead of the rest of the line.
func (g *graph) priority(line []string) Priority {
	p := Priority{Rule: 6, Weight: g.weight[line[0]], Latest: g.latest[line[0]]}
	if len(line) > 1 {
		p.Over = line[1]
		_, p.Rule = g.compare(line[0], line[1])
	}
	return p
}
