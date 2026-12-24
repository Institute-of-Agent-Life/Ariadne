package measure

import (
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
)

// rule is a step that gives a label where a condition holds.
func (l *lab) rule(definition refs.Ref, e ruleset.Expr, label string, from ...refs.Ref) ruleset.Step {
	l.t.Helper()
	o, err := l.Rules.SaveRule(l.study, me, ruleset.RuleRequest{Head: l.head("", 0), AcceptBurn: true, Wording: ruleset.Wording{Text: "写到这些词的评论", Expr: e, Definition: definition,
		Assign: []ruleset.Assign{{Label: label}}, Origin: ruleset.Origin{Judgments: list(from)}}})
	must(l.t, err)
	return ruleset.Step{ID: "label-" + o.Ref.ID, Op: ruleset.Label, Rule: &o.Ref}
}

// approved shows a ruleset on one dataset, so that nobody sees what it says of any
// other.
func (l *lab) approved(dataset, definition refs.Ref, steps ...ruleset.Step) refs.Ref {
	l.t.Helper()
	o, err := l.Rules.SaveRuleset(l.study, me, ruleset.RulesetRequest{Head: l.head("", 0), Plan: ruleset.Plan{Definition: definition, Steps: steps}})
	must(l.t, err)
	q := l.asks(o.Ref, dataset)
	p, err := l.Rules.Preview(l.study, me, q)
	must(l.t, err)
	_, err = l.Rules.Approve(l.study, me, ruleset.ApproveRequest{RequestID: l.next(), Question: q, PreviewSHA256: p.SHA256})
	must(l.t, err)
	return o.Ref
}

func (l *lab) asks(set, dataset refs.Ref) ruleset.Question {
	return ruleset.Question{Ruleset: set, Dataset: dataset, Accept: ruleset.Accept{Rule: true}}
}

func (l *lab) ran(set, dataset refs.Ref) refs.Ref {
	l.t.Helper()
	b, err := l.Rules.Run(l.study, me, ruleset.RunRequest{RequestID: l.next(), Ruleset: set, Dataset: dataset})
	must(l.t, err)
	return b.Ref
}

// byRule freezes what some runs gave.
func (l *lab) byRule(dataset, definition refs.Ref, runs ...refs.Ref) refs.Ref {
	l.t.Helper()
	q := CodingRequest{Head: l.head("", 0), Dataset: dataset, LastSeq: l.last(dataset), Layers: []LayerRequest{{Definition: definition}}}
	for i := range runs {
		q.Layers[0].Sources = append(q.Layers[0].Sources, Source{Kind: Ran, Run: &runs[i]})
	}
	o, err := l.SaveCoding(l.study, me, q)
	must(l.t, err)
	return o.Ref
}

// checked is a study with rules that were made elsewhere, and a check set for the
// dataset that they ran on.
type checked struct {
	*lab
	dataset, definition, ruleset, run, coding, set refs.Ref
}

// truth is what the researcher finds in each of the eight comments.
var truth = map[string][]string{"b1": {"slow"}, "b2": {"fine"}, "b3": {"slow", "crash"}, "b4": {"slow"}, "b5": {"fine"}, "b6": {"crash"}, "b7": {"fine"}, "b8": {unsure}}

func (l *lab) comments() string {
	table := "id,text,app\n"
	for i := 1; i <= 8; i++ {
		words, app := strings.Repeat(string(rune('a'+i)), 8), "1"
		if i <= 4 {
			words += "很慢"
		} else {
			app = "2"
		}
		table += fmt.Sprintf("b%d,%s,%s\n", i, words, app)
	}
	return table
}

func check(t testing.TB, stratum, random int, purposive ...string) *checked {
	t.Helper()
	x := &checked{lab: fresh(t)}
	x.definition = x.define("", 0, tone("slow", "fine", "crash"))
	first := x.data("id,text\na1,实在是很慢\na2,用着还行\n")
	slow := ruleset.Expr{ContainsAny: []string{"慢"}}
	x.ruleset = x.approved(first, x.definition, x.rule(x.definition, slow, "slow"), x.rule(x.definition, ruleset.Expr{Not: &slow}, "fine"))
	x.dataset = x.data(x.comments())
	x.run = x.ran(x.ruleset, x.dataset)
	x.coding = x.byRule(x.dataset, x.definition, x.run)
	q := coding.SetRequest{Head: x.head("", 0), Role: coding.Check, Dataset: x.dataset, Selection: coding.Selection{Time: coding.TimeRule{Rule: "none", Reason: "同期"}, RandomN: random}}
	if stratum > 0 {
		q.Strata = []coding.Stratum{{ID: "slow", Kind: "negative", Rule: coding.Rule{ContainsAny: []string{"慢"}}, N: stratum}}
	}
	if len(purposive) > 0 {
		q.Purposive = x.items(x.dataset, purposive...)
	}
	o, err := x.Coding.SaveSet(study, me, q)
	must(t, err)
	o, err = x.Coding.SealSet(study, me, coding.Named{RequestID: x.next(), Set: o.Ref.ID, SetSHA256: o.Ref.SHA256})
	must(t, err)
	x.set = o.Ref
	return x
}

func (x *checked) opened() {
	x.t.Helper()
	v, err := x.Coding.OpenSet(study, me, coding.Named{RequestID: x.next(), Set: x.set.ID, SetSHA256: x.set.SHA256})
	must(x.t, err)
	x.set = v.Ref
}

// drawn are the cases by name, with how likely each was.
func (x *checked) drawn() map[string]string {
	x.t.Helper()
	out := map[string]string{}
	x.read(func(r *Reader) error {
		v, err := r.Set(x.set.ID)
		if err == nil {
			for _, c := range v.Details.Items {
				out[x.short(x.dataset, c.Item)] = c.Prob
			}
		}
		return err
	})
	return out
}

func (x *checked) judged() {
	x.t.Helper()
	for name := range x.drawn() {
		x.judge(x.dataset, &x.set, x.definition, name, truth[name]...)
	}
}

func (x *checked) asked() ErrorRequest {
	x.t.Helper()
	var q ErrorRequest
	q.Prediction.Coding, q.Prediction.Definition, q.Reference.Set = x.coding, x.definition, x.set
	x.read(func(r *Reader) error {
		g, err := r.Log(x.dataset)
		if err == nil {
			q.Reference.UptoSeq = g.Last
			q.Reference.PrefixSHA256, err = r.prefix(x.dataset, g.Last)
		}
		return err
	})
	return q
}

func (x *checked) errors(q ErrorRequest) *ErrorTable {
	x.t.Helper()
	out, err := x.Errors(study, me, q)
	must(x.t, err)
	for _, id := range x.id {
		if strings.Contains(text(x.t, out), id) {
			x.t.Fatal("it tells which items were cases")
		}
	}
	return out
}

func (e *ErrorTable) tally(standing, by, value, label string) string {
	for _, x := range e.Tallies {
		if x.Standing == standing && x.By == by && x.Value == value && x.Label == label {
			return fmt.Sprintln(x.Checked, x.FalsePositives, x.Misses, x.Undetermined, x.NotCovered, or(x.Cost))
		}
	}
	return "none\n"
}

func TestP11_R08_07_Errors(t *testing.T) {
	t.Parallel()
	x := check(t, 0, 8) // all eight are cases
	x.opened()
	x.judged()
	q := x.asked()
	q.GroupBy = []string{"app"}
	q.Costs = []Cost{{"slow", "1", "5"}, {"crash", "1", "5.5"}}
	e := x.errors(q)
	got := ""
	for _, at := range [][3]string{{"", "", "slow"}, {"", "", "fine"}, {"", "", "crash"}, {"app", "1", "crash"}, {"app", "2", "crash"}, {"app", "2", "slow"}} {
		got += e.tally(coding.Independent, at[0], at[1], at[2])
	}
	equal(t, got, "7 1 0 1 0 1\n7 1 1 1 0 -\n7 0 2 1 0 11\n4 0 1 0 0 5.5\n3 0 1 1 0 5.5\n3 0 0 1 0 0\n")
	// Beside how many are right stands what is missed, however rare it is.
	equal(t, e.Accuracy, []Accuracy{{coding.Independent, 7, 4, []Missed{{"fine", 1}, {"crash", 2}}, "全对 4/7；漏收「fine」1 条；漏收「crash」2 条"}})
	equal(t, []any{e.Independent, e.Note, len(e.Reasons), len(e.Population)}, []any{true, "", 0, 6})
	for _, p := range e.Population {
		if p.Label == "crash" && p.Mistake == missed {
			equal(t, []string{or(p.Value), or(p.Low), or(p.High)}, []string{"-", "1/4", "3/8"}) // of one nobody could tell
		}
	}

	// It knows no more than it did at the line that the request names.
	early := q
	early.Costs = nil
	x.judge(x.dataset, &x.set, x.definition, "b1", "crash") // the first judgment stays the reference
	equal(t, x.errors(early).tally(coding.Independent, "", "", "slow"), "7 1 0 1 0 -\n")
	early.Reference.PrefixSHA256 = strings.Repeat("0", 64)
	_, err := x.Errors(study, me, early)
	is(t, err, refs.ErrDigest)
	bad := q
	bad.GroupBy = []string{"nobody"}
	_, err = x.Errors(study, me, bad)
	names(t, err, "group_by")
	for _, costs := range [][]Cost{{{"fast", "1", "1"}}, {{"slow", "1", "1"}, {"slow", "1", "1"}}, {{"slow", "-1", "1"}}, {{Label: "slow", Miss: "1"}}} {
		bad = q
		bad.Costs = costs
		_, err = x.Errors(study, me, bad)
		names(t, err, "costs")
	}

	// Labels that were frozen after the cases were known are no independent guess.
	late := q
	late.Prediction.Coding = x.byRule(x.dataset, x.definition, x.run)
	e = x.errors(late)
	equal(t, []any{e.Independent, strings.HasPrefix(e.Note, "非独立"), len(e.Population), e.Reasons}, []any{false, true, 0, []string{"snapshot_after_opening"}})

	// Nor are those that come from the cases, by hand or through a rule.
	o, err := x.SaveCoding(study, me, CodingRequest{Head: x.head("", 0), Dataset: x.dataset, LastSeq: x.last(x.dataset), Layers: []LayerRequest{{Definition: x.definition, Sources: []Source{{Kind: Judged, Set: &x.set}}}}})
	must(t, err)
	own := q
	own.Prediction.Coding = o.Ref
	_, err = x.Errors(study, me, own)
	refused(t, err, "reference_in_prediction")
	learnt := x.rule(x.definition, ruleset.Expr{ContainsAny: []string{"慢"}}, "slow", x.event(x.state(x.dataset, x.definition, "b4").Event))
	run := x.ran(x.approved(x.data("id,text\nn1,新来的也很慢\n"), x.definition, learnt), x.dataset)
	own.Prediction.Coding = x.byRule(x.dataset, x.definition, run)
	_, err = x.Errors(study, me, own)
	refused(t, err, "rule_from_reference")
}

// What was drawn with different chances counts with different weights.
func TestErrorsOfAll(t *testing.T) {
	t.Parallel()
	x := check(t, 2, 3)
	x.opened()
	x.judged()
	guess := func(name string) string {
		if name <= "b4" {
			return "slow"
		}
		return "fine"
	}
	drawn := x.drawn()
	for _, p := range x.errors(x.asked()).Population {
		low, high, all := new(big.Rat), new(big.Rat), new(big.Rat)
		for name, prob := range drawn {
			w, _ := new(big.Rat).SetString(prob)
			w.Inv(w)
			all.Add(all, w)
			says, is := guess(name) == p.Label, slices.Contains(truth[name], p.Label)
			if name == "b8" {
				high.Add(high, w)
			} else if p.Mistake == falsePositive && says && !is || p.Mistake == missed && is && !says {
				low.Add(low, w)
				high.Add(high, w)
			}
		}
		equal(t, []string{or(p.Low), or(p.High)}, []string{low.Quo(low, all).RatString(), high.Quo(high, all).RatString()})
	}

	// A stratum that nothing was drawn from leaves no number for all.
	x = check(t, 2, 0)
	x.opened()
	x.judged()
	for _, p := range x.errors(x.asked()).Population {
		equal(t, []any{p.Value, p.Low, p.Text, slices.Contains(p.Reasons, "strata_missing")}, []any{nil, nil, "无法估计总体", true})
	}
	// Cases that somebody chose stand for nobody else.
	x = check(t, 0, 0, "b1", "b2")
	x.opened()
	x.judged()
	e := x.errors(x.asked())
	equal(t, e.tally(coding.Independent, "", "", "slow"), "2 1 0 0 0 -\n")
	for _, p := range e.Population {
		equal(t, []any{p.Value, p.Text, p.Aside}, []any{nil, "无法估计总体", 2})
	}
}

// A mistake that is counted among one case alone says what the rules made of it. A case
// that nobody has judged tells nothing about them.
func TestErrorsOfOne(t *testing.T) {
	t.Parallel()
	x := check(t, 0, 0, "b1", "b2", "b5", "b6")
	x.opened()
	for _, name := range []string{"b1", "b2", "b5"} {
		x.judge(x.dataset, &x.set, x.definition, name, truth[name]...)
	}
	q, names, before := x.asked(), map[refs.Ref]string{x.ruleset: "X"}, x.last(x.dataset)
	all, err := x.Errors(study, bot, q)
	must(t, err)
	equal(t, all, x.errors(q))
	equal(t, x.last(x.dataset), before)
	_, err = x.Errors(study, refs.Actor{}, q)
	is(t, err, refs.ErrIdentity)

	q.GroupBy = []string{"app"}
	none, err := x.Errors(study, bot, q)
	if is(t, err, refs.ErrIdentity); none != nil {
		t.Fatal("shown", none)
	}
	open := filepath.Join(x.dir, "intents", study.Dir())
	must(t, os.Chmod(open, 0500))
	none, err = x.Errors(study, me, q)
	must(t, os.Chmod(open, 0700))
	if err == nil || none != nil {
		t.Fatal("told without a note", none, err)
	}
	equal(t, x.last(x.dataset), before)
	first := x.errors(q)
	equal(t, first.tally(coding.Independent, "app", "2", "fine"), "1 0 0 0 1 -\n")
	equal(t, x.seen(x.dataset, names), []string{"Xb5"})
	equal(t, x.errors(q), first) // and what was judged before stays independent
	equal(t, x.last(x.dataset), before+1)

	// So does an estimate that rests on the only case that was drawn by chance.
	x = check(t, 0, 1, "b1", "b2")
	x.opened()
	x.judged()
	chance := ""
	for name, prob := range x.drawn() {
		if prob != "" {
			chance = name
		}
	}
	equal(t, x.errors(x.asked()).Population[0].Cases, 1)
	equal(t, x.seen(x.dataset, map[refs.Ref]string{x.ruleset: "X"}), []string{"X" + chance})
}

// Somebody who saw what the rules say can no longer measure them.
func TestErrorsSeen(t *testing.T) {
	t.Parallel()
	x := check(t, 0, 8)
	early := x.asked()
	_, err := x.Errors(study, me, early)
	refused(t, err, "set_not_opened")
	x.opened()
	early.Reference.Set = x.set
	_, err = x.Errors(study, me, early) // until that line it was still closed
	refused(t, err, "set_not_opened")
	before := x.asked()
	x.judge(x.dataset, &x.set, x.definition, "b5", truth["b5"]...)
	_, err = x.Rules.Preview(study, me, x.asks(x.ruleset, x.dataset))
	must(t, err)
	for name := range x.drawn() {
		if name != "b5" {
			x.judge(x.dataset, &x.set, x.definition, name, truth[name]...)
		}
	}
	e := x.errors(x.asked())
	equal(t, []string{e.tally(coding.Independent, "", "", "slow"), e.tally(coding.SeenBefore, "", "", "slow")}, []string{"1 0 0 0 0 -\n", "6 1 0 1 0 -\n"})
	equal(t, []any{len(e.Population), e.Reasons, len(e.Accuracy)}, []any{0, []string{"not_all_independent"}, 2})
	// Up to the line before that nobody had judged anything.
	equal(t, x.errors(before).tally(coding.Independent, "", "", "slow"), "0 0 0 0 1 -\n")

	// The first judgment counts wherever it was made, so it is no guess either.
	loose := check(t, 0, 8)
	loose.opened()
	loose.judge(loose.dataset, nil, loose.definition, "b5", truth["b5"]...)
	q := loose.asked()
	q.Prediction.Coding = loose.snap(loose.dataset, loose.definition)
	_, err = loose.Errors(study, me, q)
	refused(t, err, "reference_in_prediction")

	// What is for development measures nothing.
	dev, err := x.Coding.SaveSet(study, me, coding.SetRequest{Head: x.head("", 0), Role: coding.Dev, AcceptBurn: true, Dataset: x.dataset, Selection: coding.Selection{Purposive: x.items(x.dataset, "b1", "b2")}})
	must(t, err)
	x.set = dev.Ref
	x.opened()
	x.judged()
	e = x.errors(x.asked())
	equal(t, []any{len(e.Accuracy), e.Accuracy[0].Standing}, []any{1, coding.Development})

	other := x.data("id,text\na,别的\n")
	far, err := x.Coding.SaveSet(study, me, coding.SetRequest{Head: x.head("", 0), Role: coding.Dev, Dataset: other, Selection: coding.Selection{Purposive: x.items(other, "a")}})
	must(t, err)
	q = x.asked()
	q.Reference.Set = far.Ref
	_, err = x.Errors(study, me, q)
	refused(t, err, "other_dataset")
	q = x.asked()
	q.Prediction.Definition = x.define("", 0, tone("slow"))
	_, err = x.Errors(study, me, q)
	refused(t, err, "layer_missing")
}
