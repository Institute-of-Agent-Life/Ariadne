package coding

import (
	"fmt"
	"maps"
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

// small lists the choices of n things, each of which is of some kind.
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

// shape is a record of which this dataset has some items and that of a closed
// set has some. The numbers are the strata of these items, and zero is the one
// that something is drawn from.
type shape struct{ here, there []int }

func shapes(here, there [][]int) (out []shape) {
	for _, a := range here {
		for _, b := range there {
			out = append(out, shape{a, b})
		}
	}
	return out
}

// frames lists the choices of n records of some shapes.
func frames(n int, kinds []shape) (out [][]shape) {
	for _, choice := range small(n, len(kinds)) {
		list := []shape{}
		for _, k := range choice {
			list = append(list, kinds[k])
		}
		out = append(out, list)
	}
	return out
}

// table numbers the items of some records. Sets of items are bits.
type table struct {
	items      []*Item
	all, named int   // of the stratum
	of         []int // a record
	list       []shape
}

func tabled(list []shape) table {
	f := table{list: list}
	for r, s := range list {
		of := 0
		for i, h := range s.here {
			k := 1 << len(f.items)
			f.items = append(f.items, &Item{ID: fmt.Sprintf("%d%c", r, 'a'+i), Record: fmt.Sprint(r)})
			if f.all, of = f.all|k, of|k; h == 0 {
				f.named |= k
			}
		}
		f.of = append(f.of, of)
	}
	return f
}

func (f table) at(set int) (out []*Item) {
	for i, x := range f.items {
		if set>>i&1 == 1 {
			out = append(out, x)
		}
	}
	return out
}

func (f table) bits(d *Draw) (out int) {
	for _, c := range d.Items {
		out |= 1 << slices.IndexFunc(f.items, func(x *Item) bool { return x.ID == c.Item })
	}
	return out
}

func (f table) wants(n, random int) SetRequest {
	q := SetRequest{Selection: Selection{RandomN: random}}
	if f.named != 0 {
		q.Strata = []Stratum{{"s", "rare", Rule{}, n}}
		for _, x := range f.at(f.named) {
			q.Strata[0].Rule.Items = append(q.Strata[0].Rule.Items, x.ID)
		}
	}
	return q
}

// beside is where a record stood in the draw of the closed set.
func (f table) beside(x *Item) []string {
	r, _ := strconv.Atoi(x.Record)
	return []string{fmt.Sprint(f.list[r].there)}
}

// can is how likely an item was to be a case by what the draw says of itself.
func (f table) can(d *Draw, i int) *big.Rat {
	names := func(set int) (out []string) {
		for _, x := range f.at(set) {
			if slices.Contains(f.at(f.named), x) {
				out = append(out, "s")
			} else {
				out = append(out, other)
			}
		}
		slices.Sort(out)
		return out
	}
	r, _ := strconv.Atoi(f.items[i].Record)
	s := d.Strata[slices.IndexFunc(d.Strata, func(s Sized) bool { return s.ID == names(1 << i)[0] })]
	c := slices.IndexFunc(d.Cells, func(c Cell) bool {
		return slices.Equal(c.Strata, names(f.of[r])) && slices.Equal(c.Beside[0], f.beside(f.items[i]))
	})
	if c < 0 {
		return d.chance(s, nil)
	}
	return d.chance(s, &d.Cells[c])
}

var (
	numbers = [][2]int{{0, 1}, {1, 0}, {1, 1}, {2, 0}, {0, 2}} // from the stratum and from all
	either  = [][]int{{0}, {1}}
)

// Every course of a draw that is as likely as another counts once. An item is a
// case in as many of them as its probability says.
func TestProbability(t *testing.T) {
	t.Parallel()
	designs := 0
	for _, c := range []struct {
		n     int
		kinds []shape
	}{
		{4, shapes(either, [][]int{{0}, {1}, {2}})},
		{3, shapes([][]int{{0}, {1}, {0, 0}, {0, 1}, {1, 0}, {1, 1}}, either)}, // records with two captures
	} {
		for _, list := range frames(c.n, c.kinds) {
			f := tabled(list)
			for _, number := range append(slices.Clone(numbers), [2]int{2, 1}, [2]int{0, 3}) {
				for _, closed := range []bool{false, true} {
					if f.named == 0 && number[0] > 0 {
						continue
					}
					beside, kept := []func(*Item) []string{}, []int{0}
					if closed {
						beside = append(beside, f.beside)
						parts := map[string][]int{}
						for r, s := range list {
							k := fmt.Sprint(slices.Sorted(slices.Values(s.here)), s.there)
							parts[k] = append(parts[k], f.of[r])
						}
						for _, part := range parts {
							next := []int{}
							for _, one := range part {
								for _, k := range kept {
									next = append(next, k|one)
								}
							}
							kept = next
						}
					}
					found, all := make([]int, len(f.items)), 0
					for _, k := range kept {
						for _, a := range subsets(f.named&^k, number[0]) {
							for _, b := range subsets(f.all&^k, number[1]) {
								all++
								for i := range found {
									found[i] += (a | b) >> i & 1
								}
							}
						}
					}
					d := Draw{RandomN: number[1]}
					err := d.pick(f.wants(number[0], number[1]), f.at(f.all), nil, beside)
					if all == 0 {
						refused(t, err, "not_enough_items")
						continue
					}
					must(t, err)
					designs++
					got := f.bits(&d)
					for i, x := range f.items {
						want := big.NewRat(int64(found[i]), int64(all))
						if got := f.can(&d, i); got.Cmp(want) != 0 {
							t.Fatal(list, number, closed, x.ID, got, want)
						}
						if got>>i&1 == 1 {
							c, _ := d.chosen(x.ID)
							equal(t, c.Prob, want.RatString())
						}
					}
				}
			}
		}
	}
	if designs < 2000 {
		t.Fatal("a weak test", designs)
	}
}

// In every small design with one closed set, no result tells a record of it to
// somebody who knows its strata and numbers. What was certain to be drawn was
// known before. The numbers of designs, and of those that are not refused, come
// from a separate count.
func TestNoResultNamesACase(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		n     int
		kinds []shape
		seeds uint64
		want  [2]int
	}{
		{3, shapes(either, either), 150, [2]int{410, 32}}, {4, shapes(either, either), 150, [2]int{760, 182}},
		{3, shapes([][]int{{0}, {0, 0}, {0, 1}}, [][]int{{0}, {0, 1}}), 600, [2]int{1400, 84}},
	} {
		designs, accepted := 0, 0
		for _, list := range frames(c.n, c.kinds) {
			f, there := tabled(list), []shape{}
			for _, s := range list {
				there = append(there, shape{here: s.there})
			}
			then, all := tabled(there), 1<<c.n-1 // here a bit is a record
			records := func(f table, set int) (out int) {
				for r, of := range f.of {
					if of&set != 0 {
						out |= 1 << r
					}
				}
				return out
			}
			items := func(records int) (out int) {
				for r, of := range f.of {
					if records>>r&1 == 1 {
						out |= of
					}
				}
				return out
			}
			for _, before := range numbers {
				worlds, known, sure := map[int]bool{}, all, then.all
				for _, a := range subsets(then.named, before[0]) {
					for _, b := range subsets(then.all, before[1]) {
						w := records(then, a|b)
						worlds[w], known, sure = true, known&w, sure&(a|b)
					}
				}
				for _, number := range numbers {
					if len(worlds) == 0 {
						continue
					}
					if designs++; f.named == 0 && number[0] > 0 {
						continue
					}
					told := map[int]int{} // the records that are closed whenever a result is seen
					for world := range worlds {
						seen, d := 0, Draw{}
						for seed := range c.seeds {
							d = Draw{Seed: seed, RandomN: number[1]}
							lacking := f.at(items(world &^ records(then, sure)))
							if err := d.pick(f.wants(number[0], number[1]), f.at(f.all&^items(world)), lacking, []func(*Item) []string{f.beside}); err != nil {
								refused(t, err, "not_enough_items")
								equal(t, seen, 0) // and not by chance
								break
							}
							result := f.bits(&d)
							if _, ok := told[result]; !ok {
								told[result] = all
							}
							told[result], seen = told[result]&world, seen|result
						}
						for i := range f.items {
							if seen == 0 || items(world)>>i&1 == 1 {
								continue
							}
							if can := f.can(&d, i).Sign() > 0; can != (seen>>i&1 == 1) {
								t.Error(list, before, number, world, i, "can be drawn:", can)
							}
						}
					}
					if len(told) > 0 {
						accepted++
					}
					for result, records := range told {
						if records&^known != 0 {
							t.Errorf("%v %v %v: %b tells %b", list, before, number, result, records)
						}
					}
				}
			}
		}
		equal(t, [2]int{designs, accepted}, c.want)
	}
}

// The captures of a record are closed, drawn and set aside together. Otherwise
// all that is left of the others would say which one is missing.
func TestCapturesOfARecord(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]string{1: "A: b c, B: a c, C: a b", 2: "A: bb cc, B: aa cc, C: aa bb", 3: "A: refused, B: refused, C: refused"} {
		got := map[string]map[string]bool{}
		for seed := uint64(1); len(got) < 3 && seed < 40; seed++ {
			l := fresh(t)
			l.seed = func() uint64 { return seed }
			may, one := l.enter("store", "2025-05-01", "id,text\na,很慢\nb,不错\nc,找不到入口\n", nil)
			june, two := l.enter("store", "2025-06-01", "id,text\na,卡顿了\nb,好用\nc,闪退两次\n", &may)
			set, err := l.check(l.pick([]refs.Ref{may}, []refs.Ref{one}), 1, anyTime)
			must(t, err)
			world := strings.ToUpper(l.cases(set))
			if got[world] != nil {
				continue
			}
			got[world] = map[string]bool{}
			l.sealed(set)
			now := l.captures([]refs.Ref{may, june}, []refs.Ref{one, two})
			for seed := range uint64(30) {
				l.seed = func() uint64 { return seed }
				l.read(func(r *Reader) error {
					f, err := r.Frame(now)
					must(t, err)
					u, err := r.used("")
					must(t, err)
					d, err := r.sample(SetRequest{Role: Dev, Dataset: now, Selection: Selection{RandomN: n}}, f, u)
					if err != nil {
						refused(t, err, "not_enough_items")
						got[world]["refused"] = true
						return nil
					}
					records := ""
					for _, c := range d.Items {
						records += f.at[c.Item].Record[len("store:"):]
						equal(t, c.Prob, big.NewRat(int64(n), 4).RatString()) // of its own record, one of two, and n of two items
					}
					got[world][records] = true
					return nil
				})
			}
		}
		out := []string{}
		for _, world := range slices.Sorted(maps.Keys(got)) {
			out = append(out, world+": "+strings.Join(slices.Sorted(maps.Keys(got[world])), " "))
		}
		equal(t, strings.Join(out, ", "), want)
	}

	// One capture is too close in time to a closed set, so the other one is not
	// there to be drawn either. What is known to be close is another matter.
	l := fresh(t)
	may, one := l.enter("store", "2025-05-01", "id,text,date\na,很慢,2025-04-01\nb,不错,2025-04-02\nc,找不到入口,2025-04-20\nd,没有回音,2025-04-21\ne,一切都好,2025-01-10\nf,界面清楚,2025-02-10\n", nil)
	june, two := l.enter("store", "2025-06-01", "id,text,date\na,卡顿了,2025-05-20\nb,好用,2025-05-21\nc,闪退两次,2025-05-22\nd,还算可以,2025-05-23\ne,没有变化,2025-05-24\nf,比较满意,2025-05-25\n", &may)
	now := l.captures([]refs.Ref{may, june}, []refs.Ref{one, two})
	set := l.rare(l.pick([]refs.Ref{may}, []refs.Ref{one}), TimeRule{Rule: "disjoint", GapDays: 1}, "a", "c")
	o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: now, Selection: Selection{RandomN: 1}})
	must(t, err)
	l.opened(o.Ref)
	equal(t, l.view(o.Ref.ID).Details.Withheld, true)
	l.opened(set)
	reasons := map[string]string{}
	l.read(func(r *Reader) error {
		f, err := r.Frame(now)
		must(t, err)
		v, err := r.Set(o.Ref.ID)
		for _, x := range v.Details.Excluded {
			reasons[f.at[x.Item].Record[len("store:"):]] += x.Reason + " "
		}
		equal(t, []any{*v.Details.Eligible, len(v.Details.Cells), v.Details.Cells[0].Size, len(v.Details.Cells[0].Kept)}, []any{4, 1, 2, 2})
		return err
	})
	equal(t, reasons, map[string]string{"a": "reserved reserved ", "b": "reserved reserved ", "c": "reserved reserved ", "d": "reserved reserved "})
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

func numbered(from, to int) (out []string) {
	for i := from; i < to; i++ {
		out = append(out, fmt.Sprintf("i%02d", i))
	}
	return out
}

// Closed cases can leave too few items to draw from, or none of a part, however
// many there are elsewhere. That is refused whatever the seed is, says no more than
// that, and writes nothing. Once the set is open the same draw goes through.
func TestTooFewBesideClosed(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		of    int // the closed set has two of so many
		n     int // that are wanted of the closed ones and these
		more  []string
		after string
	}{
		"one of two is set aside":                   {2, 2, []string{"i10", "i11"}, "i10 i11"},
		"nothing is left to stand for a closed one": {3, 1, []string{"i10", "i11", "i12"}, "i10|i11|i12"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			dataset := l.data(spread(20, "", nothing))
			o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Check, Dataset: dataset, Selection: Selection{Time: anyTime, Strata: []Stratum{l.stratum(2, numbered(0, c.of)...)}}})
			must(t, err)
			closed := l.sealed(o.Ref)
			mine := Selection{Strata: []Stratum{l.stratum(c.n, append(strings.Fields(l.cases(closed)), c.more...)...)}}
			was := tree(t, l.dir)
			_, err = l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: dataset, Selection: mine})
			refused(t, err, "not_enough_items")
			equal(t, tree(t, l.dir), was)
			equal(t, l.draws(dataset, mine), "refused")
			l.opened(closed)
			equal(t, l.draws(dataset, mine), c.after)
		})
	}
}

// Once all sets are open, a draw beside them shows everything that it takes to
// draw it again. Before that it does not even say that there is something.
func TestDrawAgain(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	// Each part that a draw looks at has more items than the sets before it can take,
	// whatever the seeds are. TestTooFewBesideClosed has what happens otherwise.
	dataset := l.data(spread(30, "", nothing))
	o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Check, Dataset: dataset, Selection: Selection{RandomN: 2, Time: anyTime, Strata: []Stratum{l.stratum(2, numbered(0, 12)...)}}})
	must(t, err)
	closed := l.sealed(o.Ref)
	mine := l.stratum(2, numbered(6, 18)...)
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
		items := slices.DeleteFunc(slices.Clone(free), func(i string) bool { return in(mine, i) != c.Strata[0] || in(there, i) != c.Beside[0][0] })
		equal(t, []any{c.Size, c.Kept}, []any{len(items), []string{items[permutation(seed, -1-n, len(items))[0]]}})
		left = slices.DeleteFunc(left, func(i string) bool { return i == c.Kept[0] })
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
