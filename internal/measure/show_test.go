package measure

import (
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
)

// copied is the workspace as it is now in a place of its own.
func (l *lab) copied(t testing.TB) *lab {
	t.Helper()
	dir := t.TempDir()
	must(t, os.CopyFS(dir, os.DirFS(l.dir)))
	c := open(t, dir)
	*c.made, *c.calls, c.id = *l.made, *l.calls, l.id
	return c
}

// seen lists what the researcher has seen of the rules, one text for each event, as
// "<rule><item>".
func (l *lab) seen(dataset refs.Ref, rules map[refs.Ref]string) []string {
	l.t.Helper()
	at, out := map[int][]string{}, []string{}
	l.read(func(r *Reader) error {
		g, err := r.Log(dataset)
		if err != nil {
			return err
		}
		for _, e := range g.Events {
			if e.Type != coding.SeenEvent {
				continue
			}
			x, err := refs.Read[coding.Seen](refs.Object{Content: e.Body})
			if err != nil {
				return err
			}
			at[e.Seq] = append(at[e.Seq], rules[x.Suggestion]+l.short(dataset, e.Item))
		}
		for seq := range g.Last + 1 {
			if list := at[seq]; list != nil {
				slices.Sort(list)
				out = append(out, strings.Join(list, " "))
			}
		}
		return nil
	})
	return out
}

// ruled is a dataset with labels of two rules and of the researcher.
type ruled struct {
	*lab
	dataset refs.Ref
	names   map[refs.Ref]string // of the rules
	spec    Spec                // both rules and the researcher
	m, next refs.Ref            // next leaves out a and b
	model   refs.Ref
}

func rulesOf(t testing.TB) ruled {
	t.Helper()
	x := ruled{lab: fresh(t), names: map[refs.Ref]string{}}
	d := x.define("", 0, tone("slow", "other"))
	first := x.data("id,text\nz,很慢\n")
	x.dataset = x.data("id,text,app\na,很慢,1\nb,还行,1\nc,真慢,2\nd,太慢,2\ne,别的,2\nf,尚可,2\n")
	x.judge(x.dataset, nil, d, "c", "slow")
	runs := []Source{{Kind: Judged}}
	for name, word := range map[string]string{"X": "慢", "Y": "别"} {
		set := x.approved(first, d, x.rule(d, ruleset.Expr{ContainsAny: []string{word}}, "slow"))
		run := x.ran(set, x.dataset)
		x.names[set], runs = name, append(runs, Source{Kind: Ran, Run: &run})
	}
	o, err := x.SaveCoding(study, me, CodingRequest{Head: x.head("", 0), Dataset: x.dataset, LastSeq: x.last(x.dataset), Layers: []LayerRequest{{Definition: d, Sources: runs}}})
	must(t, err)
	x.spec = Spec{Dataset: x.dataset, Definition: d, Coding: o.Ref, Denominator: x.counting(Counting{Per: "app"}), Policy: x.policy(Handling{Kind: Keep}), Score: share("slow")}
	x.m = x.measure("slowness", 0, x.spec)
	csv := x.exported(x.m)
	anger := x.construct("anger")
	x.model = x.lab.model("story", x.construct("speed"), anger, x.gauge("anger", 0, anger, csv))
	y := x.spec
	y.Identity = x.grouped(x.dataset, coding.Exclude, "a", "b")
	x.next = x.measure("slowness", 1, y)
	equal(t, x.seen(x.dataset, x.names), []string{})
	return x
}

// shows expects that a question is answered to nobody but the researcher, and only
// after it is noted what that says of the rules. Want has a text for each event.
func (x ruled) shows(t *testing.T, ask func(*lab, refs.Actor) (any, error), want ...string) {
	t.Helper()
	l := x.copied(t)
	before := tree(t, l.dir)
	for _, by := range []refs.Actor{bot, {}} {
		got, err := ask(l, by)
		if is(t, err, refs.ErrIdentity); got != nil {
			t.Fatal("shown", text(t, got))
		}
	}
	equal(t, tree(t, l.dir), before)
	first, err := ask(l, me)
	must(t, err)
	noted := l.seen(x.dataset, x.names)
	equal(t, noted, want)
	// Whatever the answer names of what the rules made is among it.
	all := x.copied(t)
	all.computed(x.m)
	for _, at := range strings.Fields(strings.Join(all.seen(x.dataset, x.names), " ")) {
		if strings.Contains(text(t, first), x.items(x.dataset, at[1:])[0]) && !slices.Contains(strings.Fields(strings.Join(noted, " ")), at) {
			t.Fatal("not noted", at)
		}
	}
	// What has been seen already is no news.
	before = tree(t, l.dir)
	again, err := ask(l, me)
	must(t, err)
	equal(t, again, first)
	equal(t, tree(t, l.dir), before)

	// Nothing is shown that cannot be written down.
	l = x.copied(t)
	l.damage("coding/"+study.Dir()+"/datasets/"+x.dataset.ID+"/events.jsonl", func(s string) string { return "{}" + s[strings.Index(s, "\n"):] })
	if got, err := ask(l, me); err == nil || got != nil {
		t.Fatal("shown", err, text(t, got))
	}
}

// Whoever has seen what a rule says of a comment can no longer judge it on their own.
// So that is written down before anything is shown, wherever it is shown.
func TestShown(t *testing.T) {
	t.Parallel()
	x := rulesOf(t)
	two := x.spec
	two.Identity, two.Policy = x.grouped(x.dataset, coding.Exclude, "a", "b"), x.policy(Handling{Kind: Without})
	far := x.measure("far", 0, two)
	twin := x.spec
	twin.Identity = x.grouped(x.dataset, coding.Merge, "a", "d")
	merged := x.measure("merged", 0, twin)
	runs := []refs.Ref{}
	x.read(func(r *Reader) error {
		c, err := load[Coding](r, "coding", x.spec.Coding)
		for _, s := range c.Layers[0].Sources {
			if s.Run != nil {
				runs = append(runs, *s.Run)
			}
		}
		return err
	})
	only := x.spec
	only.Coding = x.byRule(x.dataset, x.spec.Definition, runs...)
	without := x.measure("without", 0, only)
	only.Coding = x.snap(x.dataset, x.spec.Definition)
	bare := x.measure("bare", 0, only)
	never := tone("late", "lost") // the one goes only with the other
	never.Constraints = []coding.Constraint{{Kind: "co_occur", Labels: []string{"late", "lost"}}}
	mapped, sources, last := x.define("", 0, never), latest[Coding](x.lab, "coding", x.spec.Coding.ID).Layers[0].Sources, x.last(x.dataset)
	frozen := func(l *lab, by refs.Actor, from, to string) (refs.Object, error) {
		q := CodingRequest{Head: library.Head{RequestID: "mapped"}, Dataset: x.dataset, LastSeq: last, Layers: []LayerRequest{{mapped, sources, &Mapping{x.spec.Definition, renamed(from, to), "只是改名"}}}}
		o, err := l.SaveCoding(study, by, q)
		if late := (*coding.Outdated)(nil); errors.As(err, &late) {
			q.LastSeq = late.LastSeq
			o, err = l.SaveCoding(study, by, q)
		}
		return o, err
	}

	const all = "Xa Xb Xd Xf Yb Ye Yf"
	for name, c := range map[string]struct {
		ask  func(*lab, refs.Actor) (any, error)
		want []string
	}{
		"compute":          {func(l *lab, by refs.Actor) (any, error) { return nothing(l.Compute(study, by, x.m)) }, []string{all}},
		"explain one unit": {func(l *lab, by refs.Actor) (any, error) { return nothing(l.Explain(study, by, x.m, "1")) }, []string{"Xa Xb Yb"}},
		// The researcher judged c, which no longer is what a rule says, whether or not
		// the snapshot has that judgment.
		"without judgments":    {func(l *lab, by refs.Actor) (any, error) { return nothing(l.Compute(study, by, without)) }, []string{all}},
		"a twin in other unit": {func(l *lab, by refs.Actor) (any, error) { return nothing(l.Explain(study, by, merged, "1")) }, []string{"Xa Xb Xd Yb"}},
		"what changed":         {func(l *lab, by refs.Actor) (any, error) { return nothing(l.Diff(study, by, x.m, x.next)) }, []string{"Xa Xb Yb"}},
		"four cells":           {func(l *lab, by refs.Actor) (any, error) { return nothing(l.Diff(study, by, x.m, far)) }, []string{all}},
		"a cross": {func(l *lab, by refs.Actor) (any, error) {
			return nothing(l.Cross(study, by, CrossRequest{x.m, Axis{"identity", []byte("null"), []byte(text(t, two.Identity))}, Axis{"undetermined_policy", []byte(text(t, x.spec.Policy)), []byte(text(t, two.Policy))}}))
		}, []string{all}},
		"an upgrade beforehand": {func(l *lab, by refs.Actor) (any, error) {
			return nothing(l.PreviewUpgrade(study, by, x.m, x.next, []refs.Ref{x.model}))
		}, []string{"Xa Xb Yb"}},
		"an upgrade too late": {func(l *lab, by refs.Actor) (any, error) {
			_, err := l.Upgrade(study, by, UpgradeRequest{"late", x.m, x.next, []refs.Ref{x.model}, "another"})
			if stale := (*UpgradeStale)(nil); errors.As(err, &stale) {
				return stale.Now, nil
			}
			return nil, err
		}, []string{"Xa Xb Yb"}},
		// To say which label a mapping leaves out tells who has it.
		"a mapping that lacks a label": {func(l *lab, by refs.Actor) (any, error) {
			_, err := frozen(l, by, "other", "late")
			if no := (*library.Refused)(nil); errors.As(err, &no) {
				return no.Reasons, nil
			}
			return nil, err
		}, []string{"Xa Xd Ye"}},
		"labels that the definition does not allow": {func(l *lab, by refs.Actor) (any, error) {
			o, err := frozen(l, by, "slow", "late")
			if err != nil {
				return nil, err
			}
			return o, nil
		}, []string{"Xa Xd Ye"}},
		"what the rules add": {func(l *lab, by refs.Actor) (any, error) { return nothing(l.Diff(study, by, bare, x.m)) }, []string{all}},
	} {
		t.Run(name, func(t *testing.T) { x.shows(t, c.ask, c.want...) })
	}

	// What was seen in one place counts in the other, so only the rest is news.
	l := x.copied(t)
	_, err := l.Explain(study, me, x.m, "1")
	must(t, err)
	_, err = l.Compute(study, me, x.m)
	must(t, err)
	equal(t, l.seen(x.dataset, x.names), []string{"Xa Xb Yb", "Xd Xf Ye Yf"})

	// Such numbers leave open what a rule makes of which comment.
	l = x.copied(t)
	before := l.last(x.dataset)
	l.exported(x.m)
	_, err = l.Difference(study, me, x.m, "1", "2")
	refused(t, err, NoLabels)
	_, _, err = l.Uses(study, x.m)
	must(t, err)
	equal(t, l.last(x.dataset), before)

	// An assistant can read what no rule has to do with, and nothing is written.
	own := x.spec
	own.Coding = x.snap(x.dataset, x.spec.Definition)
	mine := x.measure("mine", 0, own)
	before = x.last(x.dataset)
	r, err := x.Compute(study, bot, mine)
	must(t, err)
	equal(t, r, x.computed(mine))
	equal(t, x.last(x.dataset), before)
	_, err = x.Compute(study, refs.Actor{}, mine)
	is(t, err, refs.ErrIdentity)
}

// openByRules is a dataset on which two rules say different things of two captures of
// one comment, a and h, so that nobody can tell what it is. B and d have the same words.
// App 3 has one comment with words, and in app 4 each rule says something of one.
func openByRules(t testing.TB) (ruled, refs.Ref) {
	t.Helper()
	x := ruled{lab: fresh(t), names: map[refs.Ref]string{}}
	d := x.define("", 0, tone("slow", "fine"))
	first := x.data("id,text\nz,很慢\n")
	x.dataset = x.data("id,text,app\na,很慢,1\nb,真慢,1\nh,很好,1\nd,真慢,2\ne,更好,2\nf,又慢,3\ng,,3\ni,还慢,4\nk,也好,4\n")
	runs := []refs.Ref{}
	for name, says := range map[string][2]string{"X": {"慢", "slow"}, "Y": {"好", "fine"}} {
		set := x.approved(first, d, x.rule(d, ruleset.Expr{ContainsAny: []string{says[0]}}, says[1]))
		x.names[set], runs = name, append(runs, x.ran(set, x.dataset))
	}
	x.spec = Spec{Dataset: x.dataset, Definition: d, Coding: x.byRule(x.dataset, d, runs...), Identity: x.grouped(x.dataset, coding.Merge, "a", "h"),
		Denominator: x.counting(Counting{Per: "app"}), Policy: x.policy(Handling{Kind: Bound}), Score: share("slow")}
	x.m = x.measure("open", 0, x.spec)
	equal(t, x.seen(x.dataset, x.names), []string{})
	return x, d
}

// What two units differ by names what is open, and a number about one comment says what
// that is. Both can come from a rule.
func TestShownByNumbers(t *testing.T) {
	t.Parallel()
	x, d := openByRules(t)
	same := x.items(x.dataset, "b", "d")
	tied := x.spec
	tied.Policy = x.policy(Handling{Kind: Bound, Coding: &x.spec.Coding, Definition: &d, Constraints: []Constraint{{Kind: coding.Equal, Label: "slow", Item: same[0], Other: same[1], Basis: Basis{Kind: BySameText}}}})
	constrained := x.measure("tied", 0, tied)
	back := x.spec
	back.Score.Direction = "-"
	turned := x.measure("open", 1, back)
	table := func(e *ruleset.Expr) func(*lab, refs.Actor) (any, error) {
		y := x.spec
		y.Denominator = x.counting(Counting{Per: "app", Filter: e})
		m := x.measure("", 0, y)
		return func(l *lab, by refs.Actor) (any, error) {
			return nothing(l.Export(study, by, ExportRequest{"table", m}))
		}
	}
	compared := func(m refs.Ref, a, b string) func(*lab, refs.Actor) (any, error) {
		return func(l *lab, by refs.Actor) (any, error) { return nothing(l.Difference(study, by, m, a, b)) }
	}
	for name, c := range map[string]struct {
		ask  func(*lab, refs.Actor) (any, error)
		want string
	}{
		"what is open": {compared(x.m, "1", "2"), "Xa Yh"},
		// Which pairs of numerators have the same difference depends on the units.
		"beside one comment": {compared(x.m, "3", "1"), "Xa Xb Xf Yh"},
		// B and d are the same, and whichever they are, this is the difference only if e is not slow.
		"a constraint not listed": {compared(constrained, "1", "2"), "Xa Xb Xd Ye Yh"},
		"a table":                 {table(nil), "Xf"},
		// Those without the word are known to be left out, so one is alone.
		"some by their words": {table(&ruleset.Expr{ContainsAny: []string{"慢"}}), "Xd Xf Xi"},
		// Nobody can tell which of two has the label, but of one alone that it has, and of
		// none that all have not.
		"some by their labels": {table(&ruleset.Expr{Label: "slow"}), "Xf"},
		"none by its label":    {table(&ruleset.Expr{Label: "fine"}), "Xa Xb Xf Yh"},
		// Nothing has changed, and still the numbers are there.
		"no difference":       {func(l *lab, by refs.Actor) (any, error) { return nothing(l.Diff(study, by, x.m, x.m)) }, "Xf"},
		"the other direction": {func(l *lab, by refs.Actor) (any, error) { return nothing(l.Diff(study, by, x.m, turned)) }, "Xf"},
		"an upgrade to it": {func(l *lab, by refs.Actor) (any, error) {
			return nothing(l.PreviewUpgrade(study, by, x.m, turned, nil))
		}, "Xf"},
		// The ends of one unit tell that a constraint about others had no effect.
		"a constraint of others": {func(l *lab, by refs.Actor) (any, error) { return nothing(l.Explain(study, by, constrained, "1")) }, "Xa Xb Xd Yh"},
	} {
		t.Run(name, func(t *testing.T) { x.shows(t, c.ask, c.want) })
	}

	// One comment that speaks for several objects is still the only one, whether nobody can
	// tell what it is or its value is neither the least nor the most.
	topics := []refs.Ref{x.issue(x.dataset, "a", "很", 0), x.issue(x.dataset, "a", "慢", 1), x.issue(x.dataset, "f", "又", 0), x.issue(x.dataset, "f", "慢", 1)}
	twice := x.spec
	twice.Policy, twice.Denominator = x.policy(Handling{Kind: Keep}), x.counting(Counting{Unit: PerIssue, Per: "app", Issues: topics})
	open := x.measure("twice", 0, twice)
	t.Run("one comment about two things", func(t *testing.T) {
		x.shows(t, func(l *lab, by refs.Actor) (any, error) {
			_, err := l.Difference(study, by, open, "1", "2")
			if no := (*library.Refused)(nil); errors.As(err, &no) {
				return no.Reasons, nil
			}
			return nil, err
		}, "Xa Yh")
	})
	twice.Score = Score{"+", []Weight{{"slow", "1"}, {"fine", "2"}}, Mean, Leave}
	twice.Denominator = x.counting(Counting{Unit: PerIssue, Per: "app", Issues: topics[2:]})
	middle := x.measure("middle", 0, twice)
	t.Run("a mean of one comment about two things", func(t *testing.T) {
		x.shows(t, func(l *lab, by refs.Actor) (any, error) {
			return nothing(l.Export(study, by, ExportRequest{"table", middle}))
		}, "Xf")
	})

	// Two of three objects are slow, and one comment speaks for two of them. So everybody
	// can work out which. Of such rows all is noted, also if another answer were possible.
	twice.Score = share("slow")
	of := func(items string) (out []refs.Ref) {
		for _, item := range strings.Fields(items) {
			out = append(out, x.issue(x.dataset, item, string([]rune(x.item(x.dataset, item).Text)[:1]), 0), x.issue(x.dataset, item, "慢", 1))
		}
		return out
	}
	twice.Denominator = x.counting(Counting{Unit: PerIssue, Per: "app", Issues: append(of("i"), x.issue(x.dataset, "k", "好", 1))})
	three := x.measure("three", 0, twice)
	twice.Denominator = x.counting(Counting{Unit: PerIssue, Per: "app", Issues: append(of("i d"), x.issue(x.dataset, "k", "好", 1), x.issue(x.dataset, "e", "好", 1))})
	level := x.measure("level", 0, twice)
	for name, c := range map[string]struct {
		ask  func(*lab, refs.Actor) (any, error)
		want string
	}{
		"two of three": {func(l *lab, by refs.Actor) (any, error) { return nothing(l.Diff(study, by, three, three)) }, "Xi Yk"},
		"a table of two of three": {func(l *lab, by refs.Actor) (any, error) {
			return nothing(l.Export(study, by, ExportRequest{"table", three}))
		}, "Xi Yk"},
		"two units that are level": {compared(level, "2", "4"), "Xd Xi Ye Yk"},
	} {
		t.Run(name, func(t *testing.T) { x.shows(t, c.ask, c.want) })
	}

	// What the researcher judged cannot be otherwise. So if there is no difference to that,
	// the rule must have said the same.
	y := ruled{lab: fresh(t), names: map[refs.Ref]string{}}
	e := y.define("", 0, tone("slow"))
	first := y.data("id,text\nz,很慢\n")
	y.dataset = y.data("id,text,app\na,很慢,1\nb,不好说,2\nc,不好说,3\nd,慢,4\ne,还慢,4\nf,不好说,5\ng,也不好说,5\n")
	y.labelled(y.dataset, e, "b:slow f:slow")
	y.judge(y.dataset, nil, e, "c")
	y.judge(y.dataset, nil, e, "g")
	set := y.approved(first, e, y.rule(e, ruleset.Expr{ContainsAny: []string{"很慢", "还慢"}}, "slow"))
	run := y.ran(set, y.dataset)
	y.names[set] = "X"
	o, err := y.SaveCoding(study, me, CodingRequest{Head: y.head("", 0), Dataset: y.dataset, LastSeq: y.last(y.dataset), Layers: []LayerRequest{{Definition: e, Sources: []Source{{Kind: Judged}, {Kind: Ran, Run: &run}}}}})
	must(t, err)
	y.m = y.measure("", 0, Spec{Dataset: y.dataset, Definition: e, Coding: o.Ref, Denominator: y.counting(Counting{Per: "app"}), Policy: y.policy(Handling{Kind: Bound}), Score: share("slow")})
	for unit, name := range map[string]string{"2": "beside a yes", "3": "beside a no", "5": "beside one of each"} {
		t.Run(name, func(t *testing.T) { y.shows(t, compared(y.m, "1", unit), "Xa") })
	}

	// To refuse is to say something as well.
	kept := x.spec
	kept.Policy = x.policy(Handling{Kind: Keep})
	m := x.measure("kept", 0, kept)
	l := x.copied(t)
	_, err = l.Difference(study, bot, m, "3", "1")
	is(t, err, refs.ErrIdentity)
	_, err = l.Difference(study, me, m, "3", "1")
	refused(t, err, HasOpen)
	equal(t, l.seen(x.dataset, x.names), []string{"Xf"})
}

// Whether a constraint still holds tells whether a rule has given the item a label since
// it was made, be the answer yes or no.
func TestShownByConstraint(t *testing.T) {
	t.Parallel()
	x := ruled{lab: fresh(t), names: map[refs.Ref]string{}}
	d := x.define("", 0, tone("positive"))
	first := x.data("id,text\nz,很慢\n")
	x.dataset = x.data("id,text\nu,很慢\nv,还行\nw,也行\n")
	x.judge(x.dataset, nil, d, "w", "positive")
	y := t03{dataset: x.dataset, definition: d}
	hit, miss, own := x.fixed(y, "u", true), x.fixed(y, "v", true), x.fixed(y, "w", true)
	set := x.approved(first, d, x.rule(d, ruleset.Expr{ContainsAny: []string{"慢"}}, "positive"))
	run := x.ran(set, x.dataset)
	x.names[set] = "X"
	o, err := x.SaveCoding(study, me, CodingRequest{Head: x.head("", 0), Dataset: x.dataset, LastSeq: x.last(x.dataset), Layers: []LayerRequest{{Definition: d, Sources: []Source{{Kind: Judged}, {Kind: Ran, Run: &run}}}}})
	must(t, err)
	y.coding = o.Ref
	x.m = x.measure("", 0, Spec{Dataset: x.dataset, Definition: d, Coding: y.coding, Denominator: x.counting(Counting{}), Policy: x.policy(Handling{Kind: Keep}), Score: share("positive")})
	saved := func(l *lab, by refs.Actor, id string, list ...Constraint) (any, error) {
		o, err := l.SavePolicy(study, by, PolicyRequest{library.Head{RequestID: id}, y.handling(list...)})
		if no := (*library.Refused)(nil); errors.As(err, &no) {
			return no.Reasons, nil
		} else if err != nil {
			return nil, err
		}
		return o, nil
	}
	for name, c := range map[string]struct {
		list []Constraint
		want string
	}{
		"a rule gave it one":  {[]Constraint{hit}, "Xu"},
		"no rule did":         {[]Constraint{miss}, "Xv"},
		"one after the other": {[]Constraint{own, miss, hit}, "Xu Xv"},
	} {
		t.Run(name, func(t *testing.T) {
			x.shows(t, func(l *lab, by refs.Actor) (any, error) { return saved(l, by, "policy", c.list...) }, c.want)
		})
	}
	// Of what the researcher judged it tells nothing.
	l := x.copied(t)
	_, err = saved(l, me, "own", own)
	must(t, err)
	equal(t, l.seen(x.dataset, x.names), []string{})
	// If it is stored and cannot be noted, nobody is told, and the same request makes up for it.
	log := filepath.Join(l.dir, "coding", study.Dir(), "datasets", x.dataset.ID)
	must(t, errors.Join(os.Chmod(filepath.Join(log, "events.jsonl"), 0400), os.Chmod(log, 0500)))
	got, err := saved(l, me, "policy", miss)
	must(t, errors.Join(os.Chmod(log, 0700), os.Chmod(filepath.Join(log, "events.jsonl"), 0600)))
	if err == nil || got != nil {
		t.Fatal("told without a note", got, err)
	}
	got, err = saved(l, me, "policy", miss)
	must(t, err)
	equal(t, got, l.latest("undetermined_policy", got.(refs.Object).Ref.ID))
	equal(t, l.seen(x.dataset, x.names), []string{"Xv"})
	// So it does if the program ended between the two.
	l = x.copied(t)
	q := PolicyRequest{library.Head{RequestID: "policy"}, y.handling(miss)}
	stored, err := l.put(study, me, q.Head, "undetermined_policy", q, func(*Reader, *refs.Tx) (any, error) {
		return Policy{"ariadne.undetermined-policy/v1", q.Handling}, nil
	})
	must(t, err)
	equal(t, l.seen(x.dataset, x.names), []string{})
	got, err = saved(l, me, "policy", miss)
	must(t, err)
	equal(t, got, any(stored))
	equal(t, l.seen(x.dataset, x.names), []string{"Xv"})
}

// If the numbers of a unit leave no doubt about any of its comments, they tell what each
// of them is. What the researcher judged is known beforehand.
func TestShownByTotals(t *testing.T) {
	t.Parallel()
	x := ruled{lab: fresh(t), names: map[refs.Ref]string{}}
	d, table := x.define("", 0, tone("slow", "fine")), "id,text,app\n"
	for i, words := range []string{"慢 慢", "好 好", "别 别", "慢 好", "慢 别", "慢 慢 好", "慢 慢 好", "慢 好 好", "慢 好 好", "慢 好 慢 好", "慢 好 慢", "慢 好 好", "别 好"} {
		for n, w := range strings.Fields(words) {
			table += fmt.Sprintf("%c%d,第%d组第%d条%s,%c\n", 'a'+i, n+1, i, n, w, 'a'+i)
		}
	}
	x.dataset = x.data(table)
	x.labelled(x.dataset, d, "f3:fine g1:slow h1:slow i2:slow i3:fine m2:fine")
	first, sources := x.data("id,text\nz,很慢\n"), []Source{{Kind: Judged}}
	for name, says := range map[string][2]string{"X": {"慢", "slow"}, "Y": {"好", "fine"}} {
		set := x.approved(first, d, x.rule(d, ruleset.Expr{ContainsAny: []string{says[0]}}, says[1]))
		run := x.ran(set, x.dataset)
		x.names[set], sources = name, append(sources, Source{Kind: Ran, Run: &run})
	}
	// The two of a pair say different things, so nobody can tell what they are.
	q := coding.IdentityRequest{Head: x.head("", 0), Dataset: x.dataset}
	for _, pair := range [][]string{{"j1", "j2"}, {"j3", "j4"}, {"k1", "k2"}, {"l1", "l2"}} {
		of := x.items(x.dataset, pair...)
		q.Groups = append(q.Groups, coding.IdentityGroup{Members: of, Decision: coding.Merge, Representative: &of[0], Judgments: []refs.Ref{x.compared(x.dataset, answers("duplicate_capture"), pair...)}})
	}
	identity, err := x.Coding.SaveIdentity(study, me, q)
	must(t, err)
	o, err := x.SaveCoding(study, me, CodingRequest{Head: x.head("", 0), Dataset: x.dataset, LastSeq: x.last(x.dataset), Layers: []LayerRequest{{Definition: d, Sources: sources}}})
	must(t, err)
	spec := Spec{Dataset: x.dataset, Definition: d, Coding: o.Ref, Identity: &identity.Ref, Denominator: x.counting(Counting{Per: "app"}), Policy: x.policy(Handling{Kind: Keep})}
	of := func(s Score) refs.Ref {
		spec.Score = s
		return x.measure("", 0, spec)
	}
	// Here nought is neither the least nor the most.
	slow, fine, mean := of(share("slow")), of(share("fine")), of(Score{"+", []Weight{{"slow", "2"}, {"fine", "-1"}}, Mean, Leave})
	exports := func(m refs.Ref) func(*lab, refs.Actor) (any, error) {
		return func(l *lab, by refs.Actor) (any, error) {
			return nothing(l.Export(study, by, ExportRequest{"table", m}))
		}
	}
	both := func(a, b refs.Ref) func(*lab, refs.Actor) (any, error) {
		return func(l *lab, by refs.Actor) (any, error) { return nothing(l.Diff(study, by, a, b)) }
	}
	// No comment has changed, but the other label tells of others.
	const either = "Xa1 Xa2 Xc1 Xc2 Xe1 Xe2 Xf1 Xf2 Xi1 Xj1 Xj3 Xk1 Xk3 Xl1 Xm1 Yb1 Yb2 Yc1 Yc2 Ye2 Yh2 Yh3 Yj2 Yj4 Yk2 Yl2 Yl3 Ym1"
	x.m = slow
	for name, c := range map[string]struct {
		ask  func(*lab, refs.Actor) (any, error)
		want string
	}{
		"share":        {exports(slow), "Xa1 Xa2 Xc1 Xc2 Xf1 Xf2 Xi1 Xj1 Xj3 Xl1 Xm1 Yb1 Yb2 Yc1 Yc2 Yh2 Yh3 Yj2 Yj4 Yl2 Yl3 Ym1"},
		"mean":         {exports(mean), "Xa1 Xa2 Xf1 Xf2 Xi1 Xj1 Xj3 Xm1 Yb1 Yb2 Yh2 Yh3 Yj2 Yj4 Ym1"},
		"to the other": {both(slow, fine), either},
		"and back":     {both(fine, slow), either},
	} {
		t.Run(name, func(t *testing.T) { x.shows(t, c.ask, c.want) })
	}
}

// An account has a label if one of its comments has it. If the researcher gave it to one,
// nobody learns of the others.
func TestShownByAccount(t *testing.T) {
	t.Parallel()
	x := ruled{lab: fresh(t), names: map[refs.Ref]string{}}
	d := x.define("", 0, tone("slow", "fine"))
	first := x.data("id,text\nz,很慢\n")
	x.dataset = x.data("id,text,account\na,很慢,p\nb,真慢,p\nc,又慢,q\nd,还慢,r\ne,也慢,r\n")
	x.judge(x.dataset, nil, d, "a", "slow")
	set := x.approved(first, d, x.rule(d, ruleset.Expr{ContainsAny: []string{"慢"}}, "slow"))
	x.names[set] = "X"
	run := x.ran(set, x.dataset)
	o, err := x.SaveCoding(study, me, CodingRequest{Head: x.head("", 0), Dataset: x.dataset, LastSeq: x.last(x.dataset), Layers: []LayerRequest{{Definition: d, Sources: []Source{{Kind: Judged}, {Kind: Ran, Run: &run}}}}})
	must(t, err)
	spec := Spec{Dataset: x.dataset, Definition: d, Coding: o.Ref, Denominator: x.counting(Counting{Unit: PerAccount}), Policy: x.policy(Handling{Kind: Keep}), Score: share("slow")}
	x.m = x.measure("", 0, spec)
	table := func(m refs.Ref) func(*lab, refs.Actor) (any, error) {
		return func(l *lab, by refs.Actor) (any, error) {
			return nothing(l.Export(study, by, ExportRequest{"table", m}))
		}
	}
	x.shows(t, table(x.m), "Xc Xd Xe")
	// The mean of one account alone is that of its comments, whether or not it could be more.
	spec.Denominator = x.counting(Counting{Unit: PerAccount, Filter: &ruleset.Expr{Field: "account", In: []string{"r"}}})
	spec.Score = Score{"+", []Weight{{"slow", "1"}, {"fine", "2"}}, Mean, Leave}
	x.shows(t, table(x.measure("", 0, spec)), "Xd Xe")

	// Beside a comment that has the label another one cannot change the number. That no rule
	// gave it any is shown all the same.
	y := x
	y.dataset = x.data("id,text,account\nf,很慢,p\ng,还行,p\n")
	x.judge(y.dataset, nil, d, "f", "slow")
	run = x.ran(set, y.dataset)
	o, err = x.SaveCoding(study, me, CodingRequest{Head: x.head("", 0), Dataset: y.dataset, LastSeq: x.last(y.dataset), Layers: []LayerRequest{{Definition: d, Sources: []Source{{Kind: Judged}, {Kind: Ran, Run: &run}}}}})
	must(t, err)
	y.m = x.measure("", 0, Spec{Dataset: y.dataset, Definition: d, Coding: o.Ref, Denominator: x.counting(Counting{Unit: PerAccount}), Policy: spec.Policy, Score: share("slow")})
	equal(t, brief(y.copied(t).computed(y.m).row(t, Whole)), "0 1 0 - - not_covered")
	y.shows(t, table(y.m), "Xg")
}

// Of more than twelve comments nobody is taken to work out what each is.
func TestTangled(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]int{2: 3, 12: 13, 13: 0} {
		all := []guess{}
		for i := range n + 1 { // the first two are about the same comment
			all = append(all, guess{items: []string{fmt.Sprint(max(i, 1))}, status: coding.Labelled, value: big.NewRat(int64(i%2), 1), low: new(big.Rat), high: big.NewRat(1, 1)})
		}
		equal(t, len(evident(all)), want)
		all[0].items = []string{"another"}
		equal(t, len(evident(all)), 0)
	}
}

// Whoever was told that an item is open because of rules no longer judges it on their
// own.
func TestJudgedAfterDifference(t *testing.T) {
	t.Parallel()
	x, d := openByRules(t)
	l := x.lab
	o, err := l.Coding.SaveSet(study, me, coding.SetRequest{Head: l.head("", 0), Role: coding.Check, Dataset: x.dataset,
		Selection: coding.Selection{Time: coding.TimeRule{Rule: "none", Reason: "同期"}, Purposive: l.items(x.dataset, "a", "b", "h")}})
	must(t, err)
	cases := &checked{lab: l, dataset: x.dataset, definition: d}
	o, err = l.Coding.SealSet(study, me, coding.Named{RequestID: l.next(), Set: o.Ref.ID, SetSHA256: o.Ref.SHA256})
	must(t, err)
	cases.set = o.Ref
	cases.opened()
	_, err = l.Difference(study, me, x.m, "1", "2")
	must(t, err)
	for _, name := range []string{"a", "b", "h"} {
		l.judge(x.dataset, &cases.set, d, name, "slow")
	}
	standing := map[string]string{}
	l.read(func(r *Reader) error {
		list, err := r.References(cases.set, d)
		for _, c := range list {
			standing[l.short(x.dataset, c.Item)] = c.Standing
		}
		return err
	})
	equal(t, standing, map[string]string{"a": coding.SeenBefore, "b": coding.Independent, "h": coding.SeenBefore})
}

// nothing turns a missing answer into nil, whatever its type.
func nothing[T any](x *T, err error) (any, error) {
	if x == nil {
		return nil, err
	}
	return x, err
}

// damage changes the only file that a pattern finds.
func (l *lab) damage(pattern string, change func(string) string) {
	l.t.Helper()
	files, err := filepath.Glob(filepath.Join(l.dir, pattern))
	must(l.t, err)
	if len(files) != 1 {
		l.t.Fatal(pattern, files)
	}
	b, err := os.ReadFile(files[0])
	must(l.t, err)
	must(l.t, os.Remove(files[0]))
	must(l.t, os.WriteFile(files[0], []byte(change(string(b))), 0600))
}
