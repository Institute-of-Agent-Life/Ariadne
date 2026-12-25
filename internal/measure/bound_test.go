package measure

import (
	"fmt"
	"maps"
	"math/big"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bounds"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type t03 struct {
	dataset, definition, coding refs.Ref
	spec                        Spec
}

// pairs enters two groups of ten comments. The first four of each are the same
// words, and nobody can tell what they are.
func (l *lab) pairs(t testing.TB) t03 {
	t.Helper()
	groups := example[struct {
		Groups []struct {
			ID                    string
			Positive, Denominator int
			Unknown               []string
		}
	}](t, "bounds.json").Groups
	x, table, says := t03{}, "id,text,group,account\n", ""
	for _, g := range groups {
		for i := 1; i <= g.Denominator; i++ {
			words, label := fmt.Sprintf("第%s组第%d条", g.ID, i), "negative"
			if i <= len(g.Unknown) {
				words, label = fmt.Sprintf("一样的话第%d条", i), unsure
			} else if i <= len(g.Unknown)+g.Positive {
				label = "positive"
			}
			account := fmt.Sprint("p", i)
			if i > 4 {
				account = g.ID
			}
			table += fmt.Sprintf("%s%d,%s,%s,%s\n", g.ID, i, words, g.ID, account)
			says += fmt.Sprintf("%s%d:%s ", g.ID, i, label)
		}
	}
	x.dataset, x.definition = l.data(table), l.define("", 0, tone("positive", "negative"))
	l.labelled(x.dataset, x.definition, says)
	x.coding = l.snap(x.dataset, x.definition)
	x.spec = Spec{Dataset: x.dataset, Definition: x.definition, Coding: x.coding, Denominator: l.counting(Counting{Per: "group"}), Score: share("positive")}
	return x
}

// bound writes down a constraint of the researcher with the words of each item.
func (l *lab) bound(x t03, kind string, value *bool, items ...string) refs.Ref {
	l.t.Helper()
	b := coding.Bond{Kind: kind, Definition: x.definition, Label: "positive", Items: l.items(x.dataset, items...), Value: value, Reason: "原文说明"}
	for _, name := range items {
		words := l.item(x.dataset, name).Text
		b.Prev = append(b.Prev, l.state(x.dataset, x.definition, name).Seq)
		b.Evidence = append(b.Evidence, coding.BondEvidence{Item: l.items(x.dataset, name)[0], Evidence: coding.Evidence{Span: library.Span{0, len([]rune(words))}, Quote: words}})
	}
	must(l.t, l.Coding.Constrain(l.study, me, coding.BondRequest{RequestID: l.next(), Dataset: x.dataset, Bond: b}))
	return l.event(fmt.Sprintf("%s#%d", x.dataset.ID, l.last(x.dataset)))
}

func (l *lab) fixed(x t03, item string, value bool) Constraint {
	l.t.Helper()
	return Constraint{Kind: coding.Fixed, Label: "positive", Item: l.items(x.dataset, item)[0], Value: &value, Basis: Basis{ByResearcher, new(l.bound(x, coding.Fixed, &value, item))}}
}

func (l *lab) alikeTexts(x t03, a, b string) Constraint {
	ids := l.items(x.dataset, a, b)
	return Constraint{Kind: coding.Equal, Label: "positive", Item: ids[0], Other: ids[1], Basis: Basis{Kind: BySameText}}
}

func (x t03) handling(list ...Constraint) Handling {
	return Handling{Kind: Bound, Coding: &x.coding, Definition: &x.definition, Constraints: list}
}

func TestP11_T03_Cases(t *testing.T) {
	t.Parallel()
	want := example[struct{ T03 map[string][6]float64 }](t, "expected.json").T03
	l := fresh(t)
	x := l.pairs(t)
	paired := []Constraint{}
	for i := 1; i <= 4; i++ {
		paired = append(paired, l.alikeTexts(x, fmt.Sprint("a", i), fmt.Sprint("b", i)))
	}
	cases := map[string][]Constraint{"free": nil, "fixA": {l.fixed(x, "a1", true)}, "fixB": {l.fixed(x, "b1", true), l.fixed(x, "b2", true)}, "paired": paired}
	equal(t, len(want), len(cases))
	for name, list := range cases {
		h := Handling{Kind: Bound}
		if list != nil {
			h = x.handling(list...)
		}
		x.spec.Policy = l.policy(h)
		m := l.measure("", 0, x.spec)
		d, err := l.Difference(study, me, m, "a", "b")
		must(t, err)
		o := d.Outcome
		t.Log(name, *o)
		equal(t, []float64{float64(o.Legal), float64(o.AMore), float64(o.Tie), float64(o.BMore), *d.Low, *d.High}, want[name])
		equal(t, []any{len(d.Used), d.Wide, d.Notice != ""}, []any{len(list), false, true})
	}
	// Without any bounds the groups cannot be compared, and they can without what
	// nobody could tell.
	x.spec.Policy = l.policy(Handling{Kind: Keep})
	_, err := l.Difference(study, me, l.measure("", 0, x.spec), "a", "b")
	refused(t, err, HasOpen)
	x.spec.Policy = l.policy(Handling{Kind: Without})
	m := l.measure("", 0, x.spec)
	d, err := l.Difference(study, me, m, "a", "b")
	must(t, err)
	equal(t, []any{*d.Low, *d.High, d.Outcome.Legal}, []any{100.0 / 3, 100.0 / 3, 1})
	_, err = l.Difference(study, me, m, "a", "c")
	is(t, err, refs.ErrNotFound)
}

func ends(b *Bounds) string {
	return strings.Join([]string{or(b.Low), or(b.High), or(b.ScoreLow), or(b.ScoreHigh), fmt.Sprint(b.Unknown), fmt.Sprint(b.Legal), fmt.Sprint(len(b.Used)), b.Note}, " ")
}

func TestP11_R08_11_Bounds(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.pairs(t)
	rows := func(s Spec, h Handling) (*Result, string, string) {
		t.Helper()
		s.Policy = l.policy(h)
		r := l.computed(l.measure("", 0, s))
		return r, ends(r.row(t, "a").Bounds), ends(r.row(t, "b").Bounds)
	}
	r, a, b := rows(x.spec, Handling{Kind: Bound})
	equal(t, []string{a, b, brief(r.row(t, "a"))}, []string{"4/10 8/10 0.4 0.8 4 16 0 ", "2/10 6/10 0.2 0.6 4 16 0 ", "4 10 4 - - undetermined"})
	turned := x.spec
	turned.Score.Direction = "-"
	_, a, _ = rows(turned, Handling{Kind: Bound})
	equal(t, a, "4/10 8/10 0.2 0.6 4 16 0 ")

	// A constraint reaches into the other group, where the same words are.
	a1, a2 := l.fixed(x, "a1", true), l.fixed(x, "a2", false)
	r, a, b = rows(x.spec, x.handling(a1, a2, l.alikeTexts(x, "a1", "b1"), l.alikeTexts(x, "a2", "b2")))
	equal(t, []string{a, b}, []string{"5/10 7/10 0.5 0.7 4 4 4 ", "3/10 5/10 0.3 0.5 4 4 4 "})
	apart := func(a, b string) Constraint {
		return Constraint{Kind: coding.Exclusive, Label: "positive", Item: l.items(x.dataset, a)[0], Other: l.items(x.dataset, b)[0], Basis: Basis{ByResearcher, new(l.bound(x, coding.Exclusive, nil, a, b))}}
	}
	_, a, _ = rows(x.spec, x.handling(apart("a3", "a4")))
	equal(t, a, "4/10 7/10 0.4 0.7 4 12 1 ")
	_, a, _ = rows(x.spec, x.handling(apart("a3", "a10"))) // which is no anyway
	equal(t, a, "4/10 8/10 0.4 0.8 4 16 0 ")

	// Constraints that cannot all hold leave nothing to say.
	r, a, b = rows(x.spec, x.handling(a1, l.alikeTexts(x, "a1", "b1"), l.fixed(x, "b1", false)))
	equal(t, []string{a, b}, []string{"- - - - 4 0 3 约束互相矛盾", "- - - - 4 0 3 约束互相矛盾"})
	equal(t, r.row(t, "a").Reasons, []string{HasOpen, Contradiction})
	d, err := r.difference("a", "b")
	must(t, err)
	equal(t, []any{d.Low, d.High, d.Outcome, d.Note, len(d.Used)}, []any{nil, nil, nil, "约束互相矛盾", 3})

	// They are about this label in this snapshot, and lapse with anything else.
	negative := x.spec
	negative.Score = share("negative")
	r, a, _ = rows(negative, x.handling(a1))
	equal(t, []any{a, len(r.Lapsed)}, []any{"2/10 6/10 0.2 0.6 4 16 0 ", 1})
	l.judge(x.dataset, nil, x.definition, "a10", "positive")
	newer := x.spec
	newer.Coding = l.snapped(x.coding.ID, 1, x.dataset, x.definition)
	r, a, _ = rows(newer, x.handling(a1))
	equal(t, []any{a, len(r.Lapsed)}, []any{"5/10 9/10 0.5 0.9 4 16 0 ", 1})

	other := l.define("", 0, tone("positive", "negative")) // with the same words
	l.labelled(x.dataset, other, "a1:positive")
	both := x
	both.coding = l.snap(x.dataset, x.definition, other)
	under := x.spec
	under.Definition, under.Coding, under.Policy = other, both.coding, l.policy(both.handling(a1))
	equal(t, len(l.computed(l.measure("", 0, under)).Lapsed), 1)

	// A mean has no such ends here, and nothing pretends so.
	mean := x.spec
	mean.Score.Aggregate, mean.Policy = Mean, l.policy(Handling{Kind: Bound})
	row := l.computed(l.measure("", 0, mean)).row(t, "a")
	equal(t, []any{row.Reasons, row.Bounds}, []any{[]string{HasOpen, Unsupported}, nil})
	_, err = l.Difference(study, me, l.measure("", 0, mean), "a", "b")
	refused(t, err, Unsupported)
	mean.Policy = l.policy(Handling{Kind: Without}) // even if nothing is open
	_, err = l.Difference(study, me, l.measure("", 0, mean), "a", "b")
	refused(t, err, Unsupported)
}

// formed is a result with what a policy says of its items, as if it had been measured.
func formed(rows []Row, list []Constraint) *Result {
	r := &Result{Rows: rows, standing: map[string]*standing{}, used: list, parts: &parts{policy: Policy{Handling: Handling{Kind: Bound}}}}
	r.Score = share("l")
	for _, row := range rows {
		for _, e := range row.Entries {
			for _, m := range e.Items {
				r.standing[m.Item] = &standing{Member: m, labelled: m.Status == coding.Labelled, own: m.Labels}
			}
		}
	}
	r.truth = r.solve()
	return r
}

// thing is an object with items like "p+", "q-" and "u?" that speak for it.
func thing(items ...string) Entry {
	e := Entry{Object: strings.Join(items, " "), Status: coding.Labelled, Counts: true, Value: new("0")}
	for _, x := range items {
		m := Member{x[:len(x)-1], ItemState{Status: coding.Labelled}}
		switch x[len(x)-1] {
		case '+':
			m.Labels, e.Value = []string{"l"}, new("1")
		case '?':
			m.Status = coding.Undetermined
		}
		e.Items = append(e.Items, m)
	}
	open := slices.ContainsFunc(e.Items, func(m Member) bool { return m.Status == coding.Undetermined })
	if open && *e.Value == "0" { // one that has the label is enough
		e.Status, e.Value = coding.Undetermined, nil
	}
	return e
}

// unit is a row of such objects.
func unit(name string, things ...Entry) Row {
	return Row{Unit: name, Denominator: len(things), Entries: things}
}

// What is already labelled is a constant of the constraints.
func TestBoundConstants(t *testing.T) {
	t.Parallel()
	yes, no := true, false
	const all = "00 01 10 11"
	for name, c := range map[string]struct {
		list []Constraint
		can  string // the ways to label u and v
	}{
		"none":                   {nil, all},
		"fixed as it is":         {[]Constraint{{Kind: coding.Fixed, Item: "p", Value: &yes}}, all},
		"fixed otherwise":        {[]Constraint{{Kind: coding.Fixed, Item: "p", Value: &no}}, ""},
		"open":                   {[]Constraint{{Kind: coding.Fixed, Item: "u", Value: &no}}, "00 01"},
		"both ways":              {[]Constraint{{Kind: coding.Fixed, Item: "u", Value: &no}, {Kind: coding.Fixed, Item: "u", Value: &yes}}, ""},
		"both open":              {[]Constraint{{Kind: coding.Equal, Item: "u", Other: "v"}}, "00 11"},
		"equal to a yes":         {[]Constraint{{Kind: coding.Equal, Item: "u", Other: "p"}}, "10 11"},
		"a no equal to it":       {[]Constraint{{Kind: coding.Equal, Item: "n", Other: "u"}}, "00 01"},
		"equal and not":          {[]Constraint{{Kind: coding.Equal, Item: "n", Other: "p"}}, ""},
		"one of two":             {[]Constraint{{Kind: coding.Exclusive, Item: "u", Other: "v"}}, "00 01 10"},
		"exclusive with a yes":   {[]Constraint{{Kind: coding.Exclusive, Item: "p", Other: "u"}}, "00 01"},
		"exclusive with a no":    {[]Constraint{{Kind: coding.Exclusive, Item: "u", Other: "n"}}, all},
		"two exclusive yes":      {[]Constraint{{Kind: coding.Exclusive, Item: "p", Other: "q"}}, ""},
		"left out":               {[]Constraint{{Kind: coding.Equal, Item: "u", Other: "x"}}, all},
		"by way of one left out": {[]Constraint{{Kind: coding.Equal, Item: "u", Other: "x"}, {Kind: coding.Equal, Item: "x", Other: "p"}}, "10 11"},
		"by way of the other":    {[]Constraint{{Kind: coding.Equal, Item: "u", Other: "v"}, {Kind: coding.Fixed, Item: "v", Value: &yes}}, "11"},
		"alike and apart":        {[]Constraint{{Kind: coding.Equal, Item: "u", Other: "v"}, {Kind: coding.Exclusive, Item: "v", Other: "u"}}, "00"},
		"one after the other":    {[]Constraint{{Kind: coding.Equal, Item: "u", Other: "v"}, {Kind: coding.Exclusive, Item: "v", Other: "u"}, {Kind: coding.Equal, Item: "u", Other: "p"}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			for i := range c.list {
				c.list[i].Label = "l"
			}
			r := formed([]Row{unit("a", thing("p+"), thing("q+"), thing("n-"), thing("u?"), thing("v?"))}, c.list)
			got, can := []string{}, r.allows([]string{"v", "u"})
			for v := range uint(4) {
				if !r.truth.wrong && can.has(v) {
					got = append(got, fmt.Sprintf("%02b", v))
				}
			}
			equal(t, strings.Join(got, " "), c.can)
		})
	}
}

// drawn makes constraints about some items, any way they come.
func drawn(rnd *rand.Rand, items []string, n int) (list []Constraint) {
	for range n {
		x := Constraint{Label: "l", Item: items[rnd.IntN(len(items))], Kind: []string{coding.Fixed, coding.Equal, coding.Exclusive}[rnd.IntN(3)]}
		if x.Kind == coding.Fixed {
			x.Value = new(rnd.IntN(2) == 1)
		} else {
			x.Other = items[rnd.IntN(len(items))]
		}
		list = append(list, x)
	}
	return list
}

// Where every object has one item of its own, the outcome is that of the calculator, in
// every number.
func TestBoundsAsCalculated(t *testing.T) {
	t.Parallel()
	rnd := rand.New(rand.NewPCG(11, 5))
	wrong := 0
	for range 400 {
		q, rows, open := bounds.Spec{Schema: "ariadne.bounds/v1", Synthetic: true}, []Row{}, []string{}
		for _, name := range []string{"a", "b"} {
			g, list := bounds.Group{ID: name, Unknown: []string{}}, []Entry{}
			for i := range 1 + rnd.IntN(5) {
				id := fmt.Sprint(name, i)
				switch sign := []string{"+", "-", "?", "?"}[rnd.IntN(4)]; sign {
				case "?":
					g.Unknown = append(g.Unknown, id)
					list = append(list, thing(id+sign))
				case "+":
					g.Positive++
					fallthrough
				default:
					list = append(list, thing(id+sign))
				}
				g.Denominator++
			}
			q.Groups, rows, open = append(q.Groups, g), append(rows, unit(name, list...)), append(open, g.Unknown...)
		}
		list := []Constraint{}
		if len(open) > 0 {
			list = drawn(rnd, open, rnd.IntN(4))
		}
		c := bounds.Case{ID: "case"}
		for _, x := range list {
			y := bounds.Constraint{Kind: x.Kind, Item: x.Item, Other: x.Other}
			if x.Value != nil {
				y.Value = new(map[bool]int{true: 1}[*x.Value])
			}
			c.Constraints = append(c.Constraints, y)
		}
		q.Cases = []bounds.Case{c}
		want, err := bounds.Calculate(q)
		must(t, err)
		got, err := formed(rows, list).difference("a", "b")
		must(t, err)
		if want.Cases[0].Legal == 0 {
			wrong++
			equal(t, []any{got.Outcome, got.Low, got.High, got.Note}, []any{nil, nil, nil, contradiction})
			continue
		}
		equal(t, got.Outcome, want.Cases[0])
		equal(t, []any{got.Low, got.High}, []any{want.Cases[0].MinPP, want.Cases[0].MaxPP})
	}
	if wrong == 0 || wrong == 400 {
		t.Fatal("no contradictions, or nothing else", wrong)
	}
}

// Any object can have several items, any item several objects, and what is known can be in
// a third unit. Then the ends are those of trying all items of all units at once.
func TestBoundsByTrying(t *testing.T) {
	t.Parallel()
	rnd := rand.New(rand.NewPCG(3, 8))
	shared, wrong := 0, 0
	for range 400 {
		items := []string{}
		for i := range 7 {
			items = append(items, fmt.Sprint("i", i, []string{"+", "-", "?", "?", "?"}[rnd.IntN(5)]))
		}
		rows := []Row{}
		for _, name := range []string{"a", "b", "c"} {
			list := []Entry{}
			for range 1 + rnd.IntN(3) {
				of := []string{}
				for _, i := range rnd.Perm(len(items))[:1+rnd.IntN(3)] {
					of = append(of, items[i])
				}
				list = append(list, thing(of...))
			}
			rows = append(rows, unit(name, list...))
		}
		// All that is anywhere, with its sign.
		sign := map[string]byte{}
		for _, row := range rows {
			for _, e := range row.Entries {
				for _, x := range strings.Fields(e.Object) {
					sign[x[:len(x)-1]] = x[len(x)-1]
				}
			}
		}
		names := slices.Sorted(maps.Keys(sign))
		list := drawn(rnd, names, rnd.IntN(4))
		can := []map[string]bool{}
	all:
		for v := range 1 << len(names) {
			has := map[string]bool{}
			for i, name := range names {
				if has[name] = v>>i&1 == 1; sign[name] == '+' && !has[name] || sign[name] == '-' && has[name] {
					continue all
				}
			}
			for _, x := range list {
				a, b := has[x.Item], has[x.Other]
				if x.Kind == coding.Fixed && a != *x.Value || x.Kind == coding.Equal && a != b || x.Kind == coding.Exclusive && a && b {
					continue all
				}
			}
			can = append(can, has)
		}
		r := formed(rows, list)
		got, err := r.difference("a", "b")
		must(t, err)
		if len(can) == 0 {
			wrong++
			equal(t, []any{got.Low, got.Note}, []any{nil, contradiction})
			continue
		}
		// open are the undetermined items that some objects depend on.
		open := func(rows ...Row) (out []string) {
			for _, row := range rows {
				for _, e := range row.Entries {
					for _, m := range e.Items {
						if e.Status == coding.Undetermined && m.Status == coding.Undetermined && !slices.Contains(out, m.Item) {
							out = append(out, m.Item)
						}
					}
				}
			}
			return out
		}
		ways := func(items []string) int {
			seen := map[string]bool{}
			for _, has := range can {
				key := ""
				for _, item := range items {
					key += fmt.Sprint(has[item], " ")
				}
				seen[key] = true
			}
			return len(seen)
		}
		n := func(row Row, has map[string]bool) (n int) {
			for _, e := range row.Entries {
				if slices.ContainsFunc(e.Items, func(m Member) bool { return has[m.Item] }) {
					n++
				}
			}
			return n
		}
		gaps := []float64{}
		for _, has := range can {
			x, _ := big.NewRat(int64(100*(n(rows[0], has)*rows[1].Denominator-n(rows[1], has)*rows[0].Denominator)), int64(rows[0].Denominator*rows[1].Denominator)).Float64()
			gaps = append(gaps, x)
		}
		equal(t, []any{*got.Low, *got.High, got.Outcome.Legal}, []any{slices.Min(gaps), slices.Max(gaps), ways(open(rows[0], rows[1]))})
		if len(open(rows[0]))+len(open(rows[1])) > len(open(rows[0], rows[1])) {
			shared++
		}
		for i := range rows {
			low, high := rows[i].Denominator, 0
			for _, has := range can {
				low, high = min(low, n(rows[i], has)), max(high, n(rows[i], has))
			}
			r.bound(&rows[i])
			b := rows[i].Bounds
			equal(t, []any{*b.Low, *b.High, b.Legal}, []any{fmt.Sprint(low, "/", rows[i].Denominator), fmt.Sprint(high, "/", rows[i].Denominator), ways(open(rows[i]))})
		}
	}
	if shared == 0 || wrong == 0 {
		t.Fatal("nothing was shared or wrong", shared, wrong)
	}
}

// What is known of other comments reaches the two units that are compared.
func TestBoundsByOthers(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := t03{dataset: l.data("id,text,group,account\na,一,a,p\na2,二,a,p\nb,三,b,q\nc,四,c,r\np,五,d,s\nu,六,d,t\n"), definition: l.define("", 0, tone("positive", "negative"))}
	l.labelled(x.dataset, x.definition, "a:? a2:? b:? c:? p:positive u:?")
	x.coding = l.snap(x.dataset, x.definition)
	x.spec = Spec{Dataset: x.dataset, Definition: x.definition, Coding: x.coding, Denominator: l.counting(Counting{Per: "group"}), Score: share("positive")}
	// P is a yes, and somebody says that it is a no.
	x.spec.Policy = l.policy(x.handling(l.fixed(x, "p", false)))
	equal(t, ends(l.computed(l.measure("", 0, x.spec)).row(t, "d").Bounds), "- - - - 1 0 1 约束互相矛盾")
	alike := func(a, b string) Constraint {
		ids := l.items(x.dataset, a, b)
		return Constraint{Kind: coding.Equal, Label: "positive", Item: ids[0], Other: ids[1], Basis: Basis{ByResearcher, new(l.bound(x, coding.Equal, nil, a, b))}}
	}
	// What it says of p everybody knows, so that one is neither used nor left.
	x.spec.Policy = l.policy(x.handling(alike("a", "c"), alike("a2", "c"), l.fixed(x, "c", true), l.fixed(x, "b", false), l.fixed(x, "u", true), l.fixed(x, "p", true)))
	d, err := l.Difference(study, me, l.measure("", 0, x.spec), "a", "b")
	must(t, err)
	equal(t, []any{*d.Low, *d.High, d.Outcome.Legal, len(d.Used), len(d.Unused)}, []any{100, 100, 1, 4, 1})
	// Two comments of one account are one object, which has the label if one of them has it.
	x.spec.Policy, x.spec.Denominator = l.policy(Handling{Kind: Bound}), l.counting(Counting{Per: "group", Unit: PerAccount})
	m := l.measure("", 0, x.spec)
	d, err = l.Difference(study, me, m, "a", "b")
	must(t, err)
	o := d.Outcome
	equal(t, []any{*d.Low, *d.High, o.Legal, o.AMore, o.Tie, o.BMore}, []any{-100, 100, 8, 3, 4, 1})
	equal(t, ends(l.computed(m).row(t, "a").Bounds), "0/1 1/1 0 1 1 4 0 ")
	_, err = l.Difference(study, me, m, "a", "a")
	names(t, err, "groups")
}

// More than twenty comments are not tried out. The ends are as wide as they can
// be, and it says so.
func TestBoundsOfMany(t *testing.T) {
	t.Parallel()
	for n, wide := range map[int]bool{20: false, 21: true} {
		l := fresh(t)
		table, says := "id,text,group\nz1,别的话一,b\nz2,别的话二,b\n", "z1:positive z2:negative "
		for i := 1; i <= n; i++ {
			table += fmt.Sprintf("a%d,话第%d条,a\n", i, i)
			says += fmt.Sprintf("a%d:? ", i)
		}
		x := t03{dataset: l.data(table), definition: l.define("", 0, tone("positive", "negative"))}
		l.labelled(x.dataset, x.definition, says)
		x.coding = l.snap(x.dataset, x.definition)
		x.spec = Spec{Dataset: x.dataset, Definition: x.definition, Coding: x.coding, Denominator: l.counting(Counting{Per: "group"}), Policy: l.policy(x.handling(l.fixed(x, "a1", true))), Score: share("positive")}
		r := l.computed(l.measure("", 0, x.spec))
		b, low := r.row(t, "a").Bounds, "1/20 20/20 0.05 1 20 524288 1 "
		if wide {
			low = "0/21 21/21 0 1 21 0 0 " + tooMany
		}
		equal(t, []any{ends(b), b.Wide}, []any{low, wide})
		d, err := r.difference("a", "b")
		must(t, err)
		equal(t, []any{d.Wide, d.Note, d.Outcome == nil, *d.High}, []any{wide, map[bool]string{true: tooMany}[wide], wide, 50.0})
		// What is known of another unit alone does not make these ends narrower. They are
		// exact, and still nobody has tried.
		untried := map[bool]string{true: notTried}[wide]
		for _, h := range []Handling{x.handling(l.fixed(x, "z1", true)), {Kind: Bound}} {
			other := x.spec
			other.Policy = l.policy(h)
			r := l.computed(l.measure("", 0, other))
			b = r.row(t, "a").Bounds
			equal(t, []any{*b.Low, b.Wide, b.Note, len(b.Used)}, []any{fmt.Sprint("0/", n), false, untried, 0})
			d, err := r.difference("a", "b")
			must(t, err)
			equal(t, []any{*d.Low, d.Wide, d.Note}, []any{-50, false, untried})
		}
	}
}

// Those that depend on each other count together, wherever they are.
func TestBoundsOfConnected(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]string{20: "0/1 1/1 0 1 1 2 19 ", 21: "0/1 1/1 0 1 1 0 0 " + tooMany} {
		l := fresh(t)
		table, says := "id,text,group\n", ""
		for i := range n {
			table += fmt.Sprintf("a%d,一样的话,g%d\n", i, i)
			says += fmt.Sprintf("a%d:? ", i)
		}
		x := t03{dataset: l.data(table), definition: l.define("", 0, tone("positive", "negative"))}
		l.labelled(x.dataset, x.definition, says)
		x.coding = l.snap(x.dataset, x.definition)
		all := []Constraint{}
		for i := range n - 1 {
			all = append(all, l.alikeTexts(x, fmt.Sprint("a", i), fmt.Sprint("a", i+1)))
		}
		r := l.computed(l.measure("", 0, Spec{Dataset: x.dataset, Definition: x.definition, Coding: x.coding, Denominator: l.counting(Counting{Per: "group"}), Policy: l.policy(x.handling(all...)), Score: share("positive")}))
		b := r.row(t, "g0").Bounds
		equal(t, []any{ends(b), b.Wide}, []any{want, n > 20})
	}
}

// Those that stand for groups whose members disagree count too, though nothing that is
// known of a member reaches them.
func TestBoundsOfSplit(t *testing.T) {
	for n, want := range map[int]string{20: "0/20 20/20 0 1 20 1048576 0 ", 21: "0/21 21/21 0 1 21 0 0 " + notTried} {
		things := []Entry{}
		for i := range n {
			things = append(things, thing(fmt.Sprintf("a%d?", i)))
		}
		r := formed([]Row{unit("a", things...)}, nil)
		for _, s := range r.standing {
			s.split = true
		}
		r.bound(&r.Rows[0])
		equal(t, ends(r.Rows[0].Bounds), want)
	}
}

// Every constraint rests on something that the core can check.
func TestConstraintBasis(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.pairs(t)
	save := func(by refs.Actor, h Handling) error {
		_, err := l.SavePolicy(study, by, PolicyRequest{l.head("", 0), h})
		return err
	}
	ask := func(c Constraint) error { return save(me, x.handling(c)) }
	ids := func(names ...string) []string { return l.items(x.dataset, names...) }
	equalled := l.alikeTexts(x, "a1", "b1")
	must(t, ask(equalled))
	is(t, save(bot, x.handling(equalled)), refs.ErrIdentity)

	// One account says one thing today and another tomorrow.
	shared := l.compared(x.dataset, answers("same_account"), "a5", "a6")
	c := Constraint{Kind: coding.Equal, Label: "positive", Item: ids("a5")[0], Other: ids("a6")[0], Basis: Basis{Kind: "same_account"}}
	refused(t, ask(c), "shared_account_only")
	c.Basis = Basis{ByResearcher, &shared} // under the name of the researcher it is still that
	refused(t, ask(c), "shared_account_only")
	c.Kind = coding.Exclusive
	refused(t, ask(c), "shared_account_only")
	event := l.compared(x.dataset, answers("same_account", "same_event"), "a5", "a7")
	c.Basis.Ref = &event
	refused(t, ask(c), "basis_insufficient")
	for _, kind := range []string{"same_record", "same_issue"} {
		c.Basis = Basis{Kind: kind}
		refused(t, ask(c), "basis_insufficient")
	}

	differs := l.alikeTexts(x, "a1", "b2")
	refused(t, ask(differs), "text_differs")
	differs = equalled
	differs.Kind = coding.Exclusive
	names(t, ask(differs), "basis")
	differs.Kind, differs.Basis = coding.Equal, Basis{Kind: "feeling"}
	names(t, ask(differs), "basis")
	differs.Basis = Basis{Kind: ByResearcher}
	names(t, ask(differs), "basis")

	// The event has to say just this, about just these comments.
	good := l.fixed(x, "a1", true)
	must(t, ask(good))
	for name, change := range map[string]func(*Constraint){
		"another item":  func(c *Constraint) { c.Item = ids("a2")[0] },
		"another value": func(c *Constraint) { c.Value = new(false) },
		"another label": func(c *Constraint) { c.Label = "negative" },
		"another kind":  func(c *Constraint) { c.Kind, c.Other, c.Value = coding.Equal, ids("a2")[0], nil },
		"no constraint": func(c *Constraint) { c.Basis.Ref = new(l.event(l.state(x.dataset, x.definition, "a5").Event)) },
	} {
		t.Run(name, func(t *testing.T) {
			c := good
			change(&c)
			refused(t, ask(c), "basis_mismatch")
		})
	}
	// That two are alike does not say that they exclude each other.
	c = Constraint{Kind: coding.Equal, Label: "positive", Item: ids("a1")[0], Other: ids("a2")[0], Basis: Basis{ByResearcher, new(l.bound(x, coding.Equal, nil, "a1", "a2"))}}
	must(t, ask(c))
	c.Kind = coding.Exclusive
	refused(t, ask(c), "basis_mismatch")
	said := l.event(l.state(x.dataset, x.definition, "a5").Event)
	c = Constraint{Kind: coding.Fixed, Label: "positive", Item: ids("a5")[0], Value: new(true), Basis: Basis{ByJudgment, &said}}
	must(t, ask(c))
	c.Value = new(false)
	refused(t, ask(c), "basis_mismatch")
	c.Value, c.Item = new(true), ids("a6")[0]
	refused(t, ask(c), "basis_mismatch")
	c.Basis.Ref.SHA256 = strings.Repeat("0", 64)
	is(t, ask(c), refs.ErrDigest)
	other := l.data("id,text\na,别的\n")
	l.labelled(other, x.definition, "a:positive")
	far := l.event(l.state(other, x.definition, "a").Event)
	c.Basis.Ref = &far
	refused(t, ask(c), "other_dataset")

	names(t, save(me, Handling{Kind: "guess"}), "kind")
	h := x.handling(equalled)
	h.Kind = Keep
	names(t, save(me, h), "constraints")
	h.Kind, h.Coding = Bound, nil
	names(t, save(me, h), "constraints")
	h = x.handling(equalled)
	h.Definition = nil
	for _, h := range []Handling{h, {Kind: Bound, Coding: &x.coding}, {Kind: Bound, Definition: &x.definition}} {
		names(t, save(me, h), "constraints")
	}
	h = x.handling(equalled)
	h.Definition = new(l.define("", 0, tone("positive")))
	refused(t, save(me, h), "layer_missing")
	c = equalled
	c.Other = c.Item
	names(t, ask(c), "constraints")
	c = equalled
	c.Label = "fast"
	names(t, ask(c), "label")

	// To lock an item says nothing new of it.
	list, err := l.Coding.Judge(study, me, coding.JudgeRequest{RequestID: l.next(), Dataset: x.dataset, Definition: x.definition, Actions: []coding.Action{{Type: coding.LockedEvent, Item: ids("a1")[0], Prev: l.state(x.dataset, x.definition, "a1").Seq, Reason: "先放着"}}})
	must(t, err)
	equal(t, len(list), 1)
	x.coding = l.snapped(x.coding.ID, 1, x.dataset, x.definition)
	must(t, ask(good))
	// Once somebody judges it anew, all that was decided about it before is about another
	// state, even if that says the same. So is what rests on a judgment that was replaced.
	x = l.pairs(t)
	good, said = l.fixed(x, "a1", true), l.event(l.state(x.dataset, x.definition, "a5").Event)
	by := Constraint{Kind: coding.Fixed, Label: "positive", Item: l.items(x.dataset, "a5")[0], Value: new(true), Basis: Basis{ByJudgment, &said}}
	must(t, save(me, x.handling(good, by)))
	l.judge(x.dataset, nil, x.definition, "a1", "negative")
	l.judge(x.dataset, nil, x.definition, "a1", unsure)
	l.judge(x.dataset, nil, x.definition, "a5", "positive")
	must(t, save(me, x.handling(good, by))) // the old snapshot is what it was
	x.coding = l.snapped(x.coding.ID, 1, x.dataset, x.definition)
	refused(t, save(me, x.handling(good)), "basis_outdated")
	refused(t, save(me, x.handling(by)), "basis_outdated")
	by.Basis.Ref = new(l.event(l.state(x.dataset, x.definition, "a5").Event))
	must(t, save(me, x.handling(l.fixed(x, "a1", true), by)))
}

// A constraint is about one snapshot. If it lapses with another, the numbers change, and
// that is what the difference comes from.
func TestLapsedConstraint(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.pairs(t)
	for name, c := range map[string]struct {
		h         Handling
		verdict   string
		component string
		a, b      string
		lapsed    []int
	}{
		"none": {Handling{Kind: Bound}, Same, "", "4/10", "4/10", []int{0, 0}},
		"one":  {x.handling(l.fixed(x, "a1", true)), OneChanged, "coding", "5/10", "4/10", []int{0, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			l := l.copied(t)
			old, next := x.spec, x.spec
			old.Policy = l.policy(c.h)
			o := l.define("", 0, tone("other"))
			l.labelled(x.dataset, o, "a5:other")
			next.Policy, next.Coding = old.Policy, l.snapped(x.coding.ID, 1, x.dataset, o)
			d, err := l.Diff(study, me, l.measure("", 0, old), l.measure("", 0, next))
			must(t, err)
			if d.Rows[0].A.Bounds == nil || d.Rows[0].B.Bounds == nil {
				t.Fatal("no ends", text(t, d.Rows))
			}
			equal(t, []any{d.Verdict, d.Component, d.Rows[0].A.Bounds.Low, d.Rows[0].B.Bounds.Low, []int{len(d.LapsedA), len(d.LapsedB)}}, []any{c.verdict, c.component, c.a, c.b, c.lapsed})
		})
	}

	// One can hold for a snapshot in a combination that neither measurement is. Then the
	// other snapshot does not stand in for it, whichever comes first.
	y := t03{dataset: l.data("id,text\nu,说不准\n"), definition: l.define("", 0, tone("positive"))}
	next, third := l.define("", 0, tone("positive", "negative")), l.define("", 0, tone("other"))
	l.labelled(y.dataset, y.definition, "u:?")
	l.labelled(y.dataset, next, "u:?")
	y.coding = l.snap(y.dataset, y.definition, next)
	l.labelled(y.dataset, third, "u:?")
	a := Spec{Dataset: y.dataset, Definition: y.definition, Coding: y.coding, Denominator: l.counting(Counting{}), Score: share("positive")}
	b := a
	b.Definition, b.Coding, b.Policy = next, l.snapped(y.coding.ID, 1, y.dataset, third), l.policy(Handling{Kind: Bound})
	y.definition = next
	yes := l.fixed(y, "u", true)
	both := func(a Spec) (p, q refs.Ref, there, back *Diff) {
		p, q = l.measure("", 0, a), l.measure("", 0, b)
		there, err := l.Diff(study, me, p, q)
		must(t, err)
		back, err = l.Diff(study, me, q, p)
		must(t, err)
		return p, q, there, back
	}
	parts := func(d *Diff) (out []string) {
		for _, x := range d.Parts {
			out = append(out, x.Component)
		}
		return out
	}
	a.Policy = l.policy(y.handling(yes))
	label := a // which is about another one
	label.Definition, label.Score = next, share("negative")
	for name, c := range map[string]struct {
		of    Spec
		parts []string
	}{
		"under another definition": {a, []string{"definition", "coding", "undetermined_policy"}},
		"for another label":        {label, []string{"coding", "undetermined_policy", "score.weights"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, there, back := both(c.of)
			for _, d := range []*Diff{there, back} {
				equal(t, []any{d.Verdict, parts(d), d.Cross}, []any{ManyChanged, c.parts, nil})
			}
		})
	}
	p, q, there, back := both(a)
	for m, want := range map[refs.Ref]string{p: "1/1 1/1 1 1 1 1 1 ", q: "0/1 1/1 0 1 1 2 0 "} {
		out, err := l.Cross(study, me, CrossRequest{m, Axis{"definition", []byte(text(t, a.Definition)), []byte(text(t, b.Definition))}, Axis{"undetermined_policy", []byte(text(t, a.Policy)), []byte(text(t, b.Policy))}})
		must(t, err)
		equal(t, ends(out.Cells[2].Rows[0].Bounds), want)
	}
	// One about a third snapshot holds for neither.
	y.coding = l.snap(y.dataset, next)
	a.Policy = l.policy(y.handling(yes))
	p, q, there, back = both(a)
	equal(t, []any{there.Verdict, parts(there), parts(back)}, []any{TwoChanged, []string{"definition", "undetermined_policy"}, []string{"definition", "undetermined_policy"}})
	for i, c := range there.Cross.Cells {
		equal(t, []any{c.Rows, len(c.Lapsed)}, []any{back.Cross.Cells[3-i].Rows, []int{1, 0, 1, 0}[i]})
	}
	equal(t, []any{there.Cross.Cells[0].Rows, there.Cross.Cells[3].Rows}, []any{l.computed(p).Rows, l.computed(q).Rows})
}

// Constraints that cannot all hold leave no number of the whole measurement, also of
// units that they say nothing of and that have nothing open, wherever it is shown.
func TestContradiction(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := t03{dataset: l.data("id,text,group\np,五,d\nn,六,e\nm,七,f\n"), definition: l.define("", 0, tone("positive", "negative"))}
	l.labelled(x.dataset, x.definition, "p:positive n:negative")
	x.coding = l.snap(x.dataset, x.definition)
	spec := Spec{Dataset: x.dataset, Definition: x.definition, Coding: x.coding, Denominator: l.counting(Counting{Per: "group"}), Policy: l.policy(Handling{Kind: Bound}), Score: share("positive")}
	free := l.measure("rate", 0, spec)
	for i, c := range []struct {
		value bool // of p, which is positive
		rows  []string
		note  string
		gap   *float64
		csv   string
	}{
		{false, []string{"1 1 0 - - contradiction", "0 1 0 - - contradiction", "0 1 0 - - not_covered contradiction"}, contradiction, nil,
			"d,,1,1,0,,,,unknown,rate@2\ne,,0,1,0,,,,unknown,rate@2\nf,,0,1,0,,,,not_collected,rate@2\n"},
		{true, []string{"1 1 0 1/1 1", "0 1 0 0/1 0", "0 1 0 - - not_covered"}, "", new(100.0),
			"d,,1,1,0,1,,,,rate@3\ne,,0,1,0,0,,,,rate@3\nf,,0,1,0,,,,not_collected,rate@3\n"},
	} {
		spec.Policy = l.policy(x.handling(l.fixed(x, "p", c.value)))
		m := l.measure("rate", i+1, spec)
		rows := l.computed(m).Rows
		d, err := l.Diff(study, me, free, m)
		must(t, err)
		equal(t, []any{d.Component, len(d.Items), d.Offsetting}, []any{"undetermined_policy", 0, false})
		cross, err := l.Cross(study, me, CrossRequest{free, Axis(d.Parts[0]), Axis{"score.direction", []byte(`"+"`), []byte(`"-"`)}})
		must(t, err)
		equal(t, cross.Cells[2].Rows, rows)
		for k := range rows {
			equal(t, brief(&rows[k]), c.rows[k])
			equal(t, d.Rows[k].B, rows[k].totals())
			e, err := l.Explain(study, me, m, rows[k].Unit)
			must(t, err)
			equal(t, []any{e.Row, strings.Contains(e.Formula, contradiction)}, []any{rows[k], c.note != ""})
		}
		g, err := l.Difference(study, me, m, "d", "e")
		must(t, err)
		equal(t, []any{g.Low, g.High, g.Note}, []any{c.gap, c.gap, c.note})
		equal(t, strings.SplitN(string(l.exported(m).CSV), "\n", 2)[1], c.csv)
	}
	spec.Policy, spec.Score = l.policy(x.handling(l.fixed(x, "p", false))), Score{"+", []Weight{{"positive", "2"}}, Mean, Leave}
	equal(t, brief(l.computed(l.measure("", 0, spec)).row(t, "d")), "2 1 0 - - contradiction") // so it is with a mean
}

// Whether constraints can all hold is up to what the snapshot says of each comment, and
// not to which one stands for a merged group.
func TestMergedContradiction(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := t03{dataset: l.data("id,text,group\na,闪退后重写,d\nb,闪退后重写,d\nc,还行,e\n"), definition: l.define("", 0, tone("positive", "negative"))}
	l.labelled(x.dataset, x.definition, "a:positive b:negative c:negative")
	x.coding = l.snap(x.dataset, x.definition)
	spec := Spec{Dataset: x.dataset, Definition: x.definition, Coding: x.coding, Denominator: l.counting(Counting{Per: "group"}), Score: share("positive")}
	for name, c := range map[string]struct {
		members []string // the first stands for them
		row     string
	}{
		"a stands for both": {[]string{"a", "b"}, "0 1 1 - - undetermined contradiction"},
		"b stands for both": {[]string{"b", "a"}, "0 1 1 - - undetermined contradiction"},
		"not merged":        {nil, "1 2 0 - - contradiction"},
	} {
		t.Run(name, func(t *testing.T) {
			y := spec
			if y.Policy = l.policy(Handling{Kind: Bound}); c.members != nil {
				y.Identity = l.grouped(x.dataset, coding.Merge, c.members...)
			}
			free := l.measure("", 0, y)
			y.Policy = l.policy(x.handling(l.alikeTexts(x, "a", "b")))
			m := l.measure("", 0, y)
			rows := l.computed(m).Rows
			equal(t, []string{brief(&rows[0]), brief(&rows[1])}, []string{c.row, "0 1 0 - - contradiction"})
			d, err := l.Diff(study, me, free, m)
			must(t, err)
			cross, err := l.Cross(study, me, CrossRequest{free, Axis(d.Parts[0]), Axis{"score.direction", []byte(`"+"`), []byte(`"-"`)}})
			must(t, err)
			equal(t, cross.Cells[2].Rows, rows)
			table := strings.Split(string(l.exported(m).CSV), "\n")[1:]
			for i, row := range rows {
				equal(t, []any{row.Bounds.Low, row.Bounds.High, row.Bounds.Note}, []any{nil, nil, contradiction})
				equal(t, d.Rows[i].B, row.totals())
				e, err := l.Explain(study, me, m, row.Unit)
				must(t, err)
				equal(t, e.Row, row)
				equal(t, strings.Split(table[i], ",")[5:8], []string{"", "", ""})
			}
			g, err := l.Difference(study, me, m, "d", "e")
			must(t, err)
			equal(t, []any{g.Low, g.High, g.Note}, []any{nil, nil, contradiction})
		})
	}
}

// As long as the members of a group disagree, or if nobody can tell what it is, nothing
// that is known or said of one of them decides about it. It still decides about others.
func TestMergedBounds(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	yes, no := true, false
	for name, c := range map[string]struct {
		says    string
		fixed   *bool // a, which stands for a and b
		same    bool  // a and c
		settled string
		row     string
		low     string
		high    string
		used    int
		unused  int
	}{
		"known":              {"a:positive b:negative c:negative", &yes, false, "", "0 2 1 - - undetermined", "0/2", "1/2", 0, 0},
		"open":               {"a:? b:positive c:negative", &no, false, "", "0 2 1 - - undetermined", "0/2", "1/2", 0, 1},
		"another goes by it": {"a:positive b:negative c:?", nil, true, "", "0 2 2 - - undetermined", "1/2", "2/2", 1, 0},
		"nobody can tell":    {"a:positive b:negative c:negative", &yes, false, unsure, "0 2 1 - - undetermined", "0/2", "1/2", 0, 0},
		"somebody can":       {"a:positive b:negative c:negative", &yes, false, "negative", "0 2 0 0/2 0", "", "", 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			x := t03{dataset: l.data("id,text,group\na,闪退后重写,d\nb,闪退后重写,d\nc,闪退后重写,d\ne,还行,e\n"), definition: l.define("", 0, tone("positive", "negative"))}
			l.labelled(x.dataset, x.definition, c.says+" e:negative")
			identity := l.grouped(x.dataset, coding.Merge, "a", "b")
			switch c.settled {
			case "":
			case unsure:
				l.settled(x.dataset, *identity, x.definition, nil)
			default:
				l.settled(x.dataset, *identity, x.definition, l.says(x.dataset, "a", c.settled))
			}
			x.coding = l.snap(x.dataset, x.definition)
			list := []Constraint{}
			if c.fixed != nil {
				list = append(list, l.fixed(x, "a", *c.fixed))
			}
			if c.same {
				list = append(list, l.alikeTexts(x, "a", "c"))
			}
			m := l.measure("", 0, Spec{Dataset: x.dataset, Definition: x.definition, Coding: x.coding, Identity: identity, Denominator: l.counting(Counting{Per: "group"}), Policy: l.policy(x.handling(list...)), Score: share("positive")})
			row := l.computed(m).row(t, "d")
			equal(t, brief(row), c.row)
			if c.low == "" {
				equal(t, row.Bounds, nil)
				return
			}
			equal(t, []any{*row.Bounds.Low, *row.Bounds.High, row.Bounds.Legal, len(row.Bounds.Used)}, []any{c.low, c.high, 2, c.used})
			g, err := l.Difference(study, me, m, "d", "e")
			must(t, err)
			equal(t, []any{*g.High - *g.Low, len(g.Used), len(g.Unused)}, []any{50.0, c.used, c.unused})
		})
	}
}
