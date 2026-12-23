package coding

import (
	"math/big"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
)

// span is the time from which something was learned. An item closer to it than
// the gap is not isolated in time.
type span struct {
	from, to time.Time
	known    bool
	dark     bool
}

func spanOf(times ...*time.Time) span {
	out := span{known: len(times) > 0}
	for i, at := range times {
		if at == nil {
			return span{}
		}
		if i == 0 || at.Before(out.from) {
			out.from = *at
		}
		if i == 0 || at.After(out.to) {
			out.to = *at
		}
	}
	return out
}

// touches says whether something is not isolated from the span. What has no time
// cannot be shown to be.
func (s span) touches(at *time.Time, days int) bool {
	return !s.known || at == nil || !at.Before(s.from.Add(-gap(days))) && !at.After(s.to.Add(gap(days)))
}

func gap(days int) time.Duration { return time.Duration(days) * 24 * time.Hour }

func (d *drawn) span() span {
	times := []*time.Time{}
	for _, x := range d.ever {
		times = append(times, x.EventAt)
	}
	out := spanOf(times...)
	out.dark = d.dark()
	return out
}

type window struct {
	span
	days int
}

// near returns what says whether something is too close in time to be a case of
// a new set: to a closed set, or to anything else.
func (u *used) near(q *SetRequest) (func(at *time.Time, dark bool) bool, error) {
	windows, times := []window{}, map[moment]bool{}
	if q.Role != Check { // a check set keeps its distance from later development too
		for _, d := range u.sets {
			if d.set.Role == Check && d.Time.Rule == "disjoint" && len(d.ever) > 0 {
				windows = append(windows, window{d.span(), d.Time.GapDays})
			}
		}
	} else if q.Time.Rule == "disjoint" {
		for _, d := range u.sets {
			if d.set.Role != Check && len(d.ever) > 0 {
				windows = append(windows, window{d.span(), q.Time.GapDays})
			}
		}
		done := map[*moment]bool{}
		for _, o := range u.origins {
			if o.by != nil || done[&o.when[0]] {
				continue
			}
			done[&o.when[0]] = true
			for _, m := range o.when {
				times[m] = true
			}
		}
		if times[moment{}] || slices.ContainsFunc(windows, func(w window) bool { return !w.known }) {
			return nil, refuse("time_unverifiable")
		}
	}
	points := inOrder(times)
	return func(at *time.Time, dark bool) bool {
		return !dark && points.touch(spanOf(at), q.Time.GapDays) ||
			slices.ContainsFunc(windows, func(w window) bool { return w.dark == dark && w.touches(at, w.days) })
	}, nil
}

// tooFew refuses a draw. It is the same for every stratum, since a closed set
// may be the reason and the place would tell what it has.
const tooFew = "not_enough_items"

// sample finds what can be drawn and draws from it.
func (r *Reader) sample(q SetRequest, f *Frame, u *used) (*Draw, error) {
	near, err := u.near(&q)
	if err != nil {
		return nil, err
	}
	g, err := r.groups(u.origins, f)
	if err != nil {
		return nil, err
	}
	d := &Draw{Time: q.Time, RandomN: q.RandomN, Excluded: []Exclusion{}, Items: []Chosen{}, Against: []string{}, Beside: []Making{},
		Seed: r.store.random(), OrderSeed: r.store.random()}
	if d.Datasets, err = r.IDs("dataset"); err != nil {
		return nil, err
	}
	for _, x := range u.sets {
		if x.opened == 0 {
			d.Against = append(d.Against, x.id)
		}
	}
	beside := []func(*Item) []string{}
	if q.chances() > 0 { // what is picked on purpose follows from no other set
		if d.Beside, err = r.beside(u); err != nil {
			return nil, err
		}
		for _, m := range d.Beside {
			strata, err := r.standing(m)
			if err != nil {
				return nil, err
			}
			beside = append(beside, strata)
		}
	}
	why := u.reasons(g, near)
	free, lacking, purposive, closed := []*Item{}, []*Item{}, map[string]bool{}, map[string]bool{}
	for _, item := range q.Purposive {
		purposive[item] = true
	}
	list := make([]Exclusion, len(f.Items))
	for i, x := range f.Items {
		out := Exclusion{Item: x.ID, Reason: x.judgeable()}
		if out.Reason == "" && q.Time.Rule == "disjoint" && x.EventAt == nil {
			out.Reason = timeMissing // nothing could show that it is isolated
		}
		if out.Reason == "" {
			out = why(x)
		}
		closed[x.Record] = closed[x.Record] || out.Reason == reserved
		if purposive[x.ID] && out.Reason != "" && (q.Role == Check || x.judgeable() != "") {
			return nil, refuse("purposive_not_independent")
		} else if purposive[x.ID] {
			out = Exclusion{Item: x.ID, Reason: Purposive}
		}
		list[i] = out
	}
	for i, x := range f.Items {
		out := list[i]
		if out.Reason == "" && closed[x.Record] {
			out.Reason = reserved // what is left of a record would tell about the rest
		}
		if out.Reason == "" {
			free = append(free, x)
			continue
		}
		d.Excluded = append(d.Excluded, out)
		if out.Reason == reserved && !u.certain[x.Record] {
			lacking = append(lacking, x)
		}
	}
	return d, d.pick(q, free, lacking, beside)
}

// reasons returns why an item is not independent of what was used. A closed set
// comes last and is not named.
func (u *used) reasons(g *groups, near func(at *time.Time, dark bool) bool) func(*Item) Exclusion {
	direct, shared, dark := map[string]origin{}, map[int]bool{}, map[int]bool{}
	for _, o := range u.origins {
		if o.dark() {
			dark[g.of(o.record)] = true
			continue
		}
		if _, ok := direct[o.record]; !ok {
			direct[o.record] = o
		}
		shared[g.of(o.record)] = true
	}
	return func(x *Item) Exclusion {
		out := Exclusion{Item: x.ID}
		if o, ok := direct[x.Record]; ok {
			if out.Reason = o.reason; o.by != nil {
				out.Set = o.by.id
			}
		} else if shared[g.of(x.Record)] {
			out.Reason = sameGroup
		} else if near(x.EventAt, false) {
			out.Reason = tooClose
		} else if dark[g.of(x.Record)] || near(x.EventAt, true) {
			out.Reason = reserved
		}
		return out
	}
}

// chances is how many items a request wants to be drawn.
func (q *Selection) chances() int {
	n := q.RandomN
	for _, s := range q.Strata {
		n += s.N
	}
	return n
}

// pick draws twice, from each stratum and from all items, without putting one
// back. An item that both draws find is one case. Beside closed sets it draws
// from what keep leaves, and it refuses before it draws: a refusal that followed
// from the result would change how likely each item is.
func (d *Draw) pick(q SetRequest, free, lacking []*Item, beside []func(*Item) []string) error {
	slices.SortFunc(free, func(a, b *Item) int { return strings.Compare(a.ID, b.ID) })
	d.Eligible, d.Strata, d.Cells = len(free), []Sized{}, []Cell{}
	in, matched, layers := map[string]string{}, map[string][]string{}, map[string][]*Item{}
	home := homes(q.Strata)
	for _, x := range free {
		in[x.ID], matched[x.ID] = home(x)
		layers[in[x.ID]] = append(layers[in[x.ID]], x)
	}
	sized := map[string]Sized{}
	for _, s := range append(slices.Clone(q.Strata), Stratum{ID: other, Kind: other}) {
		if n := len(layers[s.ID]); n > 0 || s.ID != other {
			sized[s.ID] = Sized{s, n}
			d.Strata = append(d.Strata, sized[s.ID])
		}
	}
	cells, err := map[string]*Cell{}, error(nil)
	if len(beside) > 0 {
		if cells, err = d.keep(free, lacking, func(x *Item) string { id, _ := home(x); return id }, beside); err != nil {
			return err
		}
	}
	left := func(list []*Item) []*Item {
		return slices.DeleteFunc(slices.Clone(list), func(x *Item) bool { return cells[x.ID] != nil && slices.Contains(cells[x.ID].Kept, x.ID) })
	}
	all := left(free)
	few := q.RandomN > len(all)
	for _, s := range q.Strata {
		layers[s.ID] = left(layers[s.ID])
		few = few || s.N > len(layers[s.ID])
	}
	if few {
		return refuse(tooFew)
	}
	strata, random := map[string]bool{}, map[string]bool{}
	for h, s := range q.Strata {
		for _, k := range permutation(d.Seed, h+1, len(layers[s.ID]))[:s.N] {
			strata[layers[s.ID][k].ID] = true
		}
	}
	for _, k := range permutation(d.Seed, 0, len(all))[:q.RandomN] {
		random[all[k].ID] = true
	}
	for _, x := range all {
		if !strata[x.ID] && !random[x.ID] {
			continue
		}
		s := sized[in[x.ID]]
		c := Chosen{Item: x.ID, Stratum: s.ID, Matched: matched[x.ID], Via: Stratified, Prob: d.chance(s, cells[x.ID]).RatString()}
		if random[x.ID] {
			c.Via = Random
			if strata[x.ID] {
				c.Via = Both
			}
		}
		d.Items = append(d.Items, c)
	}
	for _, item := range q.Purposive {
		d.Items = append(d.Items, Chosen{Item: item, Matched: []string{}, Via: Purposive})
	}
	slices.SortFunc(d.Items, func(a, b Chosen) int { return strings.Compare(a.Item, b.Item) })
	return nil
}

// permutation has a stream of its own for each stratum, stream zero for all and
// the negative ones for the cells.
func permutation(seed uint64, stream, n int) []int {
	return rand.New(rand.NewPCG(seed, uint64(stream))).Perm(n)
}

// chance is how likely an item of a stratum was to be a case. One record of each
// cell was not there to be drawn, and that of this item may have been the one.
// Whichever it was, it took as many items out of each stratum.
func (d *Draw) chance(s Sized, c *Cell) *big.Rat {
	size, all := s.Size, d.Eligible
	for _, x := range d.Cells {
		all -= len(x.Strata)
		for _, id := range x.Strata {
			if id == s.ID {
				size--
			}
		}
	}
	p := probability(s.N, size, d.RandomN, all)
	if c != nil {
		p.Mul(p, big.NewRat(int64(c.Size-1), int64(c.Size)))
	}
	return p
}

// probability is how likely at least one of the two draws finds an item: of n
// from its stratum of size and of random from all.
func probability(n, size, random, all int) *big.Rat {
	missed := big.NewRat(1, 1)
	for _, x := range [][2]int{{n, size}, {random, all}} {
		if x[1] > 0 { // or there was nothing to draw from
			missed.Mul(missed, big.NewRat(int64(x[1]-x[0]), int64(x[1])))
		}
	}
	return missed.Sub(big.NewRat(1, 1), missed)
}

// covered says whether every item of a stratum could have been a case.
func (d *Draw) covered(s Sized) bool {
	if len(d.Cells) == 0 {
		return s.Size == 0 || d.chance(s, nil).Sign() > 0
	}
	return !slices.ContainsFunc(d.Cells, func(c Cell) bool { return slices.Contains(c.Strata, s.ID) && d.chance(s, &c).Sign() == 0 })
}
