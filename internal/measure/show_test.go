package measure

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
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
	d := x.define("", 0, tone("slow"))
	first := x.data("id,text\nz,很慢\n")
	x.dataset = x.data("id,text,app\na,很慢,1\nb,还行,1\nc,真慢,2\nd,太慢,2\ne,别的,2\n")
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
	equal(t, l.seen(x.dataset, x.names), want)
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

	const all = "Xa Xb Xd Yb Ye"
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
	} {
		t.Run(name, func(t *testing.T) { x.shows(t, c.ask, c.want...) })
	}

	// What was seen in one place counts in the other, so only the rest is news.
	l := x.copied(t)
	_, err := l.Explain(study, me, x.m, "1")
	must(t, err)
	_, err = l.Compute(study, me, x.m)
	must(t, err)
	equal(t, l.seen(x.dataset, x.names), []string{"Xa Xb Yb", "Xd Ye"})

	// Numbers do not say what a rule makes of any comment.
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
		"what is open":            {compared(x.m, "1", "2"), "Xa Yh"},
		"beside one comment":      {compared(x.m, "3", "1"), "Xa Xf Yh"},
		"a constraint not listed": {compared(constrained, "1", "2"), "Xa Xb Xd Yh"},
		"a table":                 {table(nil), "Xf"},
		// Those without the word are known to be left out, so one is alone.
		"some by their words": {table(&ruleset.Expr{ContainsAny: []string{"慢"}}), "Xd Xf Xi"},
		// Nobody can tell which of two has the label, but of one alone that it has not.
		"some by their labels": {table(&ruleset.Expr{Label: "slow"}), "Xf"},
		"none by its label":    {table(&ruleset.Expr{Label: "fine"}), "Xf"},
	} {
		t.Run(name, func(t *testing.T) { x.shows(t, c.ask, c.want) })
	}

	// To refuse is to say something as well.
	kept := x.spec
	kept.Policy = x.policy(Handling{Kind: Keep})
	m := x.measure("kept", 0, kept)
	l := x.copied(t)
	_, err := l.Difference(study, bot, m, "3", "1")
	is(t, err, refs.ErrIdentity)
	_, err = l.Difference(study, me, m, "3", "1")
	refused(t, err, HasOpen)
	equal(t, l.seen(x.dataset, x.names), []string{"Xf"})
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
