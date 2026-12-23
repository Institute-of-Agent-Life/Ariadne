package coding

import (
	"fmt"
	"math/big"
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// subsets lists the parts of a set of items with n of them, all as bits.
func subsets(set, n int) []int {
	out := []int{}
	for x := set; ; x = (x - 1) & set {
		if bits.OnesCount(uint(x)) == n {
			out = append(out, x)
		}
		if x == 0 {
			return out
		}
	}
}

// small lists the frames of n items, each of which is of some kind.
func small(n, kinds int) (out [][]int) {
	if n == 0 {
		return [][]int{{}}
	}
	for _, rest := range small(n-1, kinds) {
		for k := range kinds {
			if len(rest) == 0 || k >= rest[len(rest)-1] {
				out = append(out, append(slices.Clone(rest), k))
			}
		}
	}
	return out
}

func thing(i int) *Item { return &Item{ID: fmt.Sprint(i), Version: i} }

func things(set int) (out []*Item) {
	for i := range bits.Len(uint(set)) {
		if set>>i&1 == 1 {
			out = append(out, thing(i))
		}
	}
	return out
}

// wants asks for n items of one stratum and some of all.
func wants(stratum []int, n, random int) SetRequest {
	q := SetRequest{Selection: Selection{RandomN: random}}
	if len(stratum) > 0 {
		ids := []string{}
		for _, i := range stratum {
			ids = append(ids, fmt.Sprint(i))
		}
		q.Strata = []Stratum{{"s", "rare", Rule{Items: ids}, n}}
	}
	return q
}

var numbers = [][2]int{{0, 1}, {1, 0}, {1, 1}, {2, 0}, {0, 2}} // from the stratum and from all

// Every course of a draw that is as likely as another counts once. An item is a
// case in as many of them as its probability says.
func TestProbability(t *testing.T) {
	t.Parallel()
	const n = 4
	designs := 0
	for _, kinds := range small(n, 6) { // two strata here, three in a closed set
		for _, number := range numbers {
			for _, closed := range []bool{false, true} {
				stratum, in, parts := []int{}, 0, map[int]int{}
				for i, k := range kinds {
					if k < 3 {
						stratum, in = append(stratum, i), in|1<<i
					}
					parts[k] |= 1 << i
				}
				q := wants(stratum, number[0], number[1])
				if len(stratum) == 0 && number[0] > 0 {
					continue
				}
				beside := []func(*Item) []string{}
				kept := []int{0}
				if closed {
					beside = append(beside, func(x *Item) []string { return []string{fmt.Sprint(kinds[x.Version] % 3)} })
					for _, part := range parts {
						next := []int{}
						for _, one := range subsets(part, 1) {
							for _, k := range kept {
								next = append(next, k|one)
							}
						}
						kept = next
					}
				}
				found, all := make([]int, n), 0
				for _, k := range kept {
					left := (1<<n - 1) &^ k
					for _, a := range subsets(left&in, number[0]) {
						for _, b := range subsets(left, number[1]) {
							all++
							for i := range n {
								found[i] += (a | b) >> i & 1
							}
						}
					}
				}
				d := Draw{RandomN: number[1]}
				err := d.pick(q, things(1<<n-1), nil, beside)
				if all == 0 {
					refused(t, err, "not_enough_items")
					continue
				}
				must(t, err)
				designs++
				for i, k := range kinds {
					s := d.Strata[len(d.Strata)-1]
					if k < 3 {
						s = d.Strata[0]
					}
					if got, want := d.chance(s, d.at(s.ID, fmt.Sprint(k%3))), big.NewRat(int64(found[i]), int64(all)); got.Cmp(want) != 0 {
						t.Fatal(kinds, number, closed, i, got, want)
					}
				}
				for _, c := range d.Items {
					i := c.Item[0] - '0'
					equal(t, c.Prob, big.NewRat(int64(found[i]), int64(all)).RatString())
				}
			}
		}
	}
	if designs < 500 {
		t.Fatal("a weak test", designs)
	}
}

// at finds the cell of an item.
func (d *Draw) at(stratum string, beside ...string) *Cell {
	for i, c := range d.Cells {
		if c.Stratum == stratum && slices.Equal(c.Beside[0], beside) {
			return &d.Cells[i]
		}
	}
	return nil
}

// In every small design with one closed set, no result tells a case of it to
// somebody who knows its strata and numbers. What was certain to be drawn was
// known before. The two counts for each size come from a separate count.
func TestNoResultNamesACase(t *testing.T) {
	t.Parallel()
	for n, want := range map[int][2]int{3: {410, 32}, 4: {760, 182}} {
		designs, accepted, all := 0, 0, 1<<n-1
		for _, kinds := range small(n, 4) { // two strata in the closed set, two here
			there, here := 0, []int{}
			for i, k := range kinds {
				if k < 2 {
					there |= 1 << i
				}
				if k%2 == 0 {
					here = append(here, i)
				}
			}
			beside := func(x *Item) []string { return []string{fmt.Sprint(there >> x.Version & 1)} }
			for _, before := range numbers {
				worlds, sure := map[int]bool{}, all
				for _, a := range subsets(there, before[0]) {
					for _, b := range subsets(all, before[1]) {
						worlds[a|b], sure = true, sure&(a|b)
					}
				}
				for _, number := range numbers {
					if len(worlds) == 0 {
						continue
					}
					if designs++; len(here) < number[0] {
						continue
					}
					told := map[int]int{} // the cases that are closed whenever a result is seen
					for world := range worlds {
						seen, d := 0, Draw{}
						for seed := range uint64(150) {
							d = Draw{Seed: seed, RandomN: number[1]}
							if err := d.pick(wants(here, number[0], number[1]), things(all&^world), things(world&^sure), []func(*Item) []string{beside}); err != nil {
								refused(t, err, "not_enough_items")
								equal(t, seen, 0) // and not by chance
								break
							}
							result := 0
							for _, c := range d.Items {
								result |= 1 << (c.Item[0] - '0')
							}
							if _, ok := told[result]; !ok {
								told[result] = all
							}
							told[result], seen = told[result]&world, seen|result
						}
						for _, x := range things(all &^ world) {
							s := d.Strata[len(d.Strata)-1]
							if slices.Contains(here, x.Version) {
								s = d.Strata[0]
							}
							if can := seen > 0 && d.chance(s, d.at(s.ID, beside(x)...)).Sign() > 0; can != (seen>>x.Version&1 == 1) {
								t.Error(kinds, before, number, world, x.ID, "can be drawn:", can)
							}
						}
					}
					if len(told) > 0 {
						accepted++
					}
					for result, cases := range told {
						if cases&^sure != 0 {
							t.Errorf("%v %v %v: %b tells %b", kinds, before, number, result, cases)
						}
					}
				}
			}
		}
		equal(t, [2]int{designs, accepted}, want)
	}
}

func (l *lab) stratum(n int, items ...string) Stratum {
	return Stratum{"s" + items[0], "rare", Rule{Items: l.ids(items...)}, n}
}

// An item belongs to the first stratum that it fits.
func TestHomes(t *testing.T) {
	t.Parallel()
	home := homes([]Stratum{{ID: "all", Rule: Rule{Items: []string{"a", "b"}, ContainsAny: []string{"bug"}, Fields: map[string][]string{"source": {"store"}}}},
		{ID: "words", Rule: Rule{ContainsAny: []string{"闪退", " BUG"}}}, {ID: "items", Rule: Rule{Items: []string{"a", "c"}}}})
	for _, c := range []struct {
		x    Item
		want string
	}{
		{Item{ID: "a", Source: "store", Text: "有 Bug"}, "all+words+items"}, {Item{ID: "a", Source: "forum", Text: "有 Bug"}, "words+items"}, {Item{ID: "a", Source: "store", Text: "闪退"}, "words+items"},
		{Item{ID: "c", Source: "store", Text: "bug"}, "words+items"}, {Item{ID: "c", Text: "很好"}, "items"}, {Item{ID: "b", Source: "store", Text: "很好"}, other},
	} {
		id, also := home(&c.x)
		equal(t, strings.Join(append([]string{id}, also...), "+"), c.want)
	}
}

// draws are the results that a draw can have, or the refusal. The one or the
// other does not depend on chance.
func (l *lab) draws(dataset refs.Ref, q Selection) string {
	l.t.Helper()
	out := []string{}
	for _, role := range []string{Dev, Train, Check} {
		for seed := range uint64(12) {
			l.seed = func() uint64 { return seed }
			x := SetRequest{Role: role, Dataset: dataset, Selection: q}
			if role == Check {
				x.Time = anyTime
			}
			l.read(func(r *Reader) error {
				f, err := r.Frame(dataset)
				must(l.t, err)
				u, err := r.used("")
				must(l.t, err)
				d, err := r.sample(x, f, u)
				if err != nil {
					refused(l.t, err, "not_enough_items")
					out = append(out, "refused")
				} else {
					out = append(out, l.short(d.ids()))
				}
				return nil
			})
		}
	}
	slices.Sort(out)
	if out = slices.Compact(out); len(out) > 1 && slices.Contains(out, "refused") {
		l.t.Fatal("refused by chance", out)
	}
	return strings.Join(out, "|")
}

// Each of these draws once told which case is closed, or was refused without
// need.
func TestDrawNamesNoCase(t *testing.T) {
	t.Parallel()
	of := func(n int) func(*lab) (refs.Ref, refs.Ref) {
		return func(l *lab) (refs.Ref, refs.Ref) { x := l.data(spread(n, "", nothing)); return x, x }
	}
	one := func(items ...string) func(*lab) Selection {
		return func(l *lab) Selection { return Selection{Strata: []Stratum{l.stratum(1, items...)}} }
	}
	both := func(items ...string) func(*lab) Selection {
		return func(l *lab) Selection { return Selection{RandomN: 1, Strata: []Stratum{l.stratum(1, items...)}} }
	}
	random := func(*lab) Selection { return Selection{RandomN: 1} }
	earlier := refs.Ref{}
	certain := func(l *lab) (refs.Ref, refs.Ref) { // i00 is the only one of its stratum that is far from the example
		dataset, _ := of(12)(l)
		l.define(tone(), l.shows(dataset, "i10"))
		o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Check, Dataset: dataset, Selection: Selection{Time: TimeRule{Rule: "disjoint", GapDays: 2}, Strata: []Stratum{l.stratum(1, "i00", "i08", "i09")}}})
		must(t, err)
		l.sealed(o.Ref)
		return dataset, dataset
	}
	for name, c := range map[string]struct {
		data        func(*lab) (closed, now refs.Ref)
		closed, now func(*lab) Selection
		then        func(l *lab, dataset refs.Ref, world string) // once the set is closed
		want        map[string]string                            // by the case that is closed
	}{
		"the other one of a stratum": {of(3), one("i00", "i01"), one("i00", "i01"), nil, map[string]string{"i00": "refused", "i01": "refused"}},
		"refused after drawing":      {of(3), random, both("i01"), nil, map[string]string{"i00": "refused", "i01": "refused", "i02": "refused"}},
		"two of three":               {of(4), random, both("i00", "i01", "i02"), nil, map[string]string{"i00": "i01|i02", "i01": "i00|i02", "i02": "i00|i01", "i03": "refused"}},
		"strata that cross":          {of(4), one("i01", "i03"), one("i01", "i02"), nil, map[string]string{"i01": "refused", "i03": "refused"}},
		// The closed set could not have i00, which was the only one of its stratum in
		// a set that was closed then.
		"beside a set that is open now": {func(l *lab) (refs.Ref, refs.Ref) {
			dataset, _ := of(6)(l)
			o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Check, Dataset: dataset, Selection: Selection{Time: anyTime, Strata: []Stratum{l.stratum(0, "i00"), l.stratum(1, "i05")}}})
			must(t, err)
			earlier = l.sealed(o.Ref)
			return dataset, dataset
		}, one("i00", "i01", "i02"), func(l *lab) Selection {
			return Selection{RandomN: 1, Strata: []Stratum{l.stratum(0, "i00", "i01")}}
		}, func(l *lab, _ refs.Ref, _ string) { l.opened(earlier) }, map[string]string{"i01": "refused", "i02": "refused"}},
		"a dataset with less": {func(l *lab) (refs.Ref, refs.Ref) {
			first, a := l.enter("store", "2025-05-01", "id,text\ni00,很慢\ni01,不错\ni02,\n", nil)
			second, b := l.enter("store", "2025-06-01", "id,text\ni00,很慢\ni01,不错\ni02,卡顿\ni03,好用\ni04,闪退\n", &first)
			now := l.pick([]refs.Ref{first, second}, []refs.Ref{a, b})
			return l.pick([]refs.Ref{first}, []refs.Ref{a}), now
		}, random, random, func(l *lab, dataset refs.Ref, _ string) { l.learn(dataset) }, map[string]string{"i00": "i02|i03|i04", "i01": "i02|i03|i04"}},
		"certain to be drawn": {of(4), one("i00"), random, nil, map[string]string{"i00": "i01|i02|i03"}},
		"certain and not":     {certain, one("i08", "i09"), random, nil, map[string]string{"i08": "i01|i02|i03|i04|i05|i06|i07|i11", "i09": "i01|i02|i03|i04|i05|i06|i07|i11"}},
		"nobody left but them": {certain, one("i08", "i09"), random, func(l *lab, dataset refs.Ref, world string) {
			l.define(tone(), l.shows(dataset, map[string]string{"i08": "i09", "i09": "i08"}[world]))
		}, map[string]string{"i08": "refused", "i09": "refused"}},
	} {
		got := map[string]string{}
		for seed := uint64(1); len(got) < len(c.want) && seed < 40; seed++ {
			l := fresh(t)
			dataset, now := c.data(l)
			l.seed = func() uint64 { return seed }
			q := SetRequest{Head: l.head("", 0), Role: Check, Dataset: dataset, Selection: c.closed(l)}
			q.Time = anyTime
			o, err := l.SaveSet(study, me, q)
			must(t, err)
			world := l.cases(o.Ref)
			if got[world] != "" {
				continue
			}
			l.sealed(o.Ref)
			if c.then != nil {
				c.then(l, now, world)
			}
			got[world] = l.draws(now, c.now(l))
		}
		if fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}

	// What an earlier draw of a closed set lost is as secret as its cases.
	lost := map[string]bool{}
	for seed := uint64(1); len(lost) < 2 && seed < 40; seed++ {
		l := fresh(t)
		dataset := l.data(spread(8, "", nothing))
		l.seed = func() uint64 { return seed }
		q := SetRequest{Head: l.head("", 0), Role: Check, Dataset: dataset, Selection: Selection{Time: TimeRule{Rule: "disjoint", GapDays: 1}, Strata: []Stratum{l.stratum(1, "i00", "i02")}}}
		o, err := l.SaveSet(study, me, q)
		must(t, err)
		lost[l.cases(o.Ref)] = true
		_, err = l.uses("example", dataset, "i01", true)
		must(t, err)
		l.sealed(l.draft(l.head(o.Ref.ID, 1), dataset, anyTime, "i07"))
		equal(t, l.draws(dataset, random(l)), "i03|i04|i05|i06")
	}

	// What is picked on purpose is not drawn from what is left.
	l := fresh(t)
	dataset := l.data(spread(3, "", nothing))
	l.dev(dataset, "i00")
	set, err := l.check(dataset, 2, anyTime) // nothing is closed that it could tell about
	must(t, err)
	l.sealed(set)
	l.dev(dataset, "i00")
	refused(t, func() error { _, err := l.check(dataset, 1, anyTime); return err }(), "not_enough_items")
}

// Once all sets are open, a draw beside them shows everything that it takes to
// draw it again. Before that it does not even say that there is something.
func TestDrawAgain(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(spread(20, "", nothing))
	o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Check, Dataset: dataset, Selection: Selection{RandomN: 2, Time: anyTime, Strata: []Stratum{l.stratum(2, "i00", "i01", "i02", "i03", "i04", "i05", "i06")}}})
	must(t, err)
	closed := l.sealed(o.Ref)
	mine := l.stratum(2, "i04", "i05", "i06", "i07", "i08", "i09", "i10")
	o, err = l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: dataset, Selection: Selection{RandomN: 3, Strata: []Stratum{mine}}})
	must(t, err)
	set := l.opened(o.Ref)
	d := l.view(set.ID).Details
	equal(t, []any{d.Withheld, d.Beside, d.Cells}, []any{true, nil, nil})
	for want := 1; want < 3; want++ { // the second one is beside the first one too
		next, err := l.check(dataset, 1, anyTime)
		must(t, err)
		l.read(func(r *Reader) error {
			d, err := r.drawn(next.ID)
			equal(t, len(d.Beside), want)
			return err
		})
		l.sealed(next)
	}

	l.opened(closed)
	d = l.view(set.ID).Details
	equal(t, []any{d.Withheld, len(d.Beside), d.Beside[0].Set}, []any{false, 1, closed.ID})
	there := l.view(closed.ID).Details.Strata[0].Stratum
	out := map[string]bool{}
	for _, x := range d.Excluded {
		out[x.Item] = true
	}
	free := []string{}
	for _, item := range l.id {
		if !out[item] {
			free = append(free, item)
		}
	}
	slices.Sort(free)
	in := func(s Stratum, item string) string {
		if slices.Contains(s.Rule.Items, item) {
			return s.ID
		}
		return other
	}
	seed, err := strconv.ParseUint(*d.Seed, 10, 64)
	must(t, err)
	left := slices.Clone(free)
	for n, c := range d.Cells {
		items := slices.DeleteFunc(slices.Clone(free), func(i string) bool { return in(mine, i) != c.Stratum || in(there, i) != c.Beside[0][0] })
		equal(t, []any{c.Size, c.Kept}, []any{len(items), items[permutation(seed, -1-n, len(items))[0]]})
		left = slices.DeleteFunc(left, func(i string) bool { return i == c.Kept })
	}
	equal(t, []int{len(d.Cells), *d.Eligible}, []int{4, len(free)})
	got := []string{}
	stratum := slices.DeleteFunc(slices.Clone(left), func(i string) bool { return in(mine, i) == other })
	for _, k := range permutation(seed, 1, len(stratum))[:2] {
		got = append(got, stratum[k])
	}
	for _, k := range permutation(seed, 0, len(left))[:3] {
		got = append(got, left[k])
	}
	want := []string{}
	for _, c := range d.Items {
		want = append(want, c.Item)
	}
	slices.Sort(got)
	equal(t, l.short(want), l.short(slices.Compact(got)))
}
