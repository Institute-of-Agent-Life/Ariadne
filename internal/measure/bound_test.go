package measure

import (
	"fmt"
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
	apart := Constraint{Kind: coding.Exclusive, Label: "positive", Item: l.items(x.dataset, "a3")[0], Other: l.items(x.dataset, "a4")[0], Basis: Basis{ByResearcher, new(l.bound(x, coding.Exclusive, nil, "a3", "a4"))}}
	_, a, _ = rows(x.spec, x.handling(apart))
	equal(t, a, "4/10 7/10 0.4 0.7 4 12 1 ")

	// Constraints that cannot all hold leave nothing to say.
	r, a, b = rows(x.spec, x.handling(a1, l.alikeTexts(x, "a1", "b1"), l.fixed(x, "b1", false)))
	equal(t, []string{a, b}, []string{"- - - - 4 0 3 约束互相矛盾", "- - - - 4 0 3 约束互相矛盾"})
	equal(t, r.row(t, "a").Reasons, []string{HasOpen, Contradiction})
	d, _, err := r.difference("a", "b")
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

// What is already labelled is a constant of the constraints.
func TestBoundConstants(t *testing.T) {
	t.Parallel()
	yes, no := true, false
	for name, c := range map[string]struct {
		c     Constraint
		rules string
		wrong bool
	}{
		"fixed as it is":       {Constraint{Kind: coding.Fixed, Item: "p", Value: &yes}, "", false},
		"fixed otherwise":      {Constraint{Kind: coding.Fixed, Item: "p", Value: &no}, "", true},
		"open":                 {Constraint{Kind: coding.Fixed, Item: "u", Value: &no}, "fixed u 0", false},
		"both open":            {Constraint{Kind: coding.Equal, Item: "u", Other: "v"}, "equal u v", false},
		"equal to a yes":       {Constraint{Kind: coding.Equal, Item: "u", Other: "p"}, "fixed u 1", false},
		"a no equal to it":     {Constraint{Kind: coding.Equal, Item: "n", Other: "u"}, "fixed u 0", false},
		"equal and not":        {Constraint{Kind: coding.Equal, Item: "n", Other: "p"}, "", true},
		"exclusive with a yes": {Constraint{Kind: coding.Exclusive, Item: "p", Other: "u"}, "fixed u 0", false},
		"exclusive with a no":  {Constraint{Kind: coding.Exclusive, Item: "u", Other: "n"}, "", false},
		"two exclusive yes":    {Constraint{Kind: coding.Exclusive, Item: "p", Other: "q"}, "", true},
		"left out":             {Constraint{Kind: coding.Equal, Item: "u", Other: "x"}, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			r := &Result{standing: map[string]*standing{"p": {status: coding.Labelled, labels: []string{"l"}}, "q": {status: coding.Labelled, labels: []string{"l"}},
				"n": {status: coding.Labelled}, "u": {status: coding.Undetermined}, "v": {status: coding.Undetermined}, "x": {status: coding.Excluded}}}
			c.c.Label = "l"
			rules, wrong := r.simple(c.c)
			got := []string{}
			for _, x := range rules {
				if x.Value != nil {
					x.Other = fmt.Sprint(*x.Value)
				}
				got = append(got, x.Kind+" "+x.Item+" "+x.Other)
			}
			equal(t, []any{strings.Join(got, ","), wrong}, []any{c.rules, c.wrong})
		})
	}
	// An object with two open items has the label if one of them has it.
	low, high, legal := try([]string{"a", "b", "c"}, [][]string{{"a", "b"}, {"c"}}, []bounds.Constraint{{Kind: coding.Equal, Item: "b", Other: "c"}})
	equal(t, []int{low, high, legal}, []int{0, 2, 4})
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
		// What is known of another unit alone would not make these ends narrower.
		other := x.spec
		other.Policy = l.policy(x.handling(l.fixed(x, "z1", true)))
		b = l.computed(l.measure("", 0, other)).row(t, "a").Bounds
		equal(t, []any{b.Wide, b.Note, len(b.Used)}, []any{false, "", 0})
		d, _, err := r.difference("a", "b")
		must(t, err)
		equal(t, []any{d.Wide, d.Note != "", d.Outcome == nil, *d.High}, []any{wide, wide, wide, 50.0})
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
}
