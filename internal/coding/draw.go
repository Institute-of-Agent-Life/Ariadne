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

func spanOf(items []*Item) span {
	out := span{known: len(items) > 0}
	for i, x := range items {
		if x == nil || x.EventAt == nil {
			return span{}
		}
		if i == 0 || x.EventAt.Before(out.from) {
			out.from = *x.EventAt
		}
		if i == 0 || x.EventAt.After(out.to) {
			out.to = *x.EventAt
		}
	}
	return out
}

// touches says whether an item is not isolated from the span. What has no time
// cannot be shown to be.
func (s span) touches(x *Item, days int) bool {
	gap := time.Duration(days) * 24 * time.Hour
	return !s.known || x == nil || x.EventAt == nil || !x.EventAt.Before(s.from.Add(-gap)) && !x.EventAt.After(s.to.Add(gap))
}

func (d *drawn) span() span {
	out := spanOf(d.ever)
	out.dark = d.dark()
	return out
}

type window struct {
	span
	days int
}

// windows lists the times that the cases of a new set must keep away from.
func (u *used) windows(q *SetRequest) ([]window, error) {
	out := []window{}
	if q.Role != Check { // a check set keeps its distance from later development too
		for _, d := range u.sets {
			if d.set.Role == Check && d.Time.Rule == "disjoint" && len(d.ever) > 0 {
				out = append(out, window{d.span(), d.Time.GapDays})
			}
		}
		return out, nil
	}
	if q.Time.Rule != "disjoint" {
		return out, nil
	}
	for _, d := range u.sets {
		if d.set.Role != Check && len(d.ever) > 0 {
			out = append(out, window{d.span(), q.Time.GapDays})
		}
	}
	for _, o := range u.origins {
		if o.by == nil {
			out = append(out, window{spanOf([]*Item{o.item}), q.Time.GapDays})
		}
	}
	if slices.ContainsFunc(out, func(w window) bool { return !w.known }) {
		return nil, refuse("time_unverifiable")
	}
	return out, nil
}

// tooFew refuses a draw. It is the same for every stratum, since a closed set
// may be the reason and the place would tell what it has.
const tooFew = "not_enough_items"

// sample finds what can be drawn and draws from it.
func (r *Reader) sample(q SetRequest, f *Frame, u *used) (*Draw, error) {
	windows, err := u.windows(&q)
	if err != nil {
		return nil, err
	}
	g, err := r.groups(u.origins, f)
	if err != nil {
		return nil, err
	}
	d := &Draw{Time: q.Time, RandomN: q.RandomN, Excluded: []Exclusion{}, Items: []Chosen{}, Against: []string{},
		Seed: r.store.random(), OrderSeed: r.store.random()}
	for _, x := range u.sets {
		if x.opened == 0 {
			d.Against = append(d.Against, x.id)
		}
	}
	why := u.reasons(g, windows)
	free, held, purposive := []*Item{}, false, map[string]bool{}
	for _, item := range q.Purposive {
		purposive[item] = true
	}
	for _, x := range f.Items {
		out := Exclusion{Item: x.ID, Reason: x.judgeable()}
		if out.Reason == "" && q.Time.Rule == "disjoint" && x.EventAt == nil {
			out.Reason = timeMissing // nothing could show that it is isolated
		}
		if out.Reason == "" {
			out = why(x)
		}
		if purposive[x.ID] && out.Reason != "" && (q.Role == Check || x.judgeable() != "") {
			return nil, refuse("purposive_not_independent")
		} else if purposive[x.ID] {
			out = Exclusion{Item: x.ID, Reason: Purposive}
		}
		if out.Reason != "" {
			d.Excluded, held = append(d.Excluded, out), held || out.Reason == reserved
			continue
		}
		free = append(free, x)
	}
	if err = d.pick(q, free); err != nil {
		return nil, err
	}
	if held && len(free) > 0 && len(d.Items) == len(free)+len(q.Purposive) {
		return nil, refuse(tooFew) // what is left would be what a closed set holds
	}
	return d, nil
}

// reasons returns why an item is not independent of what was used. A closed set
// comes last and is not named.
func (u *used) reasons(g *groups, windows []window) func(*Item) Exclusion {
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
	near := func(x *Item, dark bool) bool {
		return slices.ContainsFunc(windows, func(w window) bool { return w.dark == dark && w.touches(x, w.days) })
	}
	return func(x *Item) Exclusion {
		out := Exclusion{Item: x.ID}
		if o, ok := direct[x.Record]; ok {
			if out.Reason = o.reason; o.by != nil {
				out.Set = o.by.id
			}
		} else if shared[g.of(x.Record)] {
			out.Reason = sameGroup
		} else if near(x, false) {
			out.Reason = tooClose
		} else if dark[g.of(x.Record)] || near(x, true) {
			out.Reason = reserved
		}
		return out
	}
}

// pick draws twice, from each stratum and from all items, without putting one
// back. An item that both draws find is one case.
func (d *Draw) pick(q SetRequest, free []*Item) error {
	slices.SortFunc(free, func(a, b *Item) int { return strings.Compare(a.ID, b.ID) })
	d.Eligible = len(free)
	layers := make([][]*Item, len(q.Strata)+1)
	matched, at := map[string][]string{}, map[string]int{}
	for _, x := range free {
		home := len(q.Strata)
		matched[x.ID] = []string{}
		for h := range q.Strata {
			if !q.Strata[h].Rule.fits(x) {
				continue
			}
			if home == len(q.Strata) {
				home = h
			} else {
				matched[x.ID] = append(matched[x.ID], q.Strata[h].ID)
			}
		}
		layers[home], at[x.ID] = append(layers[home], x), home
	}
	if q.RandomN > len(free) {
		return refuse(tooFew)
	}
	d.Strata = []Sized{}
	strata, random := map[string]bool{}, map[string]bool{}
	for h, s := range q.Strata {
		if s.N > len(layers[h]) {
			return refuse(tooFew)
		}
		d.Strata = append(d.Strata, Sized{s, len(layers[h])})
		for _, k := range permutation(d.Seed, h+1, len(layers[h]))[:s.N] {
			strata[layers[h][k].ID] = true
		}
	}
	if n := len(layers[len(q.Strata)]); n > 0 {
		d.Strata = append(d.Strata, Sized{Stratum{ID: other, Kind: other, Rule: Rule{}}, n})
	}
	for _, k := range permutation(d.Seed, 0, len(free))[:q.RandomN] {
		random[free[k].ID] = true
	}
	for _, x := range free {
		if !strata[x.ID] && !random[x.ID] {
			continue
		}
		s := d.Strata[min(at[x.ID], len(d.Strata)-1)]
		c := Chosen{Item: x.ID, Stratum: s.ID, Matched: matched[x.ID], Via: Stratified, Prob: probability(s.N, s.Size, q.RandomN, len(free)).RatString()}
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

// permutation has a stream of its own for each stratum and stream zero for all.
func permutation(seed uint64, stream, n int) []int {
	return rand.New(rand.NewPCG(seed, uint64(stream))).Perm(n)
}

// probability is how likely at least one of the two draws finds an item: of n
// from its stratum of size and of random from all.
func probability(n, size, random, all int) *big.Rat {
	missed := big.NewRat(int64(size-n), int64(size))
	missed.Mul(missed, big.NewRat(int64(all-random), int64(all)))
	return missed.Sub(big.NewRat(1, 1), missed)
}
