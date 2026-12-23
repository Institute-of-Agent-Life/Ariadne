package ruleset

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func (l *lab) withdraws(ruleset refs.Ref) {
	l.t.Helper()
	must(l.t, l.Withdraw(l.study, me, WithdrawRequest{l.next(), ruleset, "发现误判"}))
}

func (l *lab) chooses(ruleset refs.Ref, decision string) error {
	_, err := l.Choose(l.study, me, ChooseRequest{l.next(), ruleset, 1, decision, "看过已处理的记录"})
	return err
}

// here is a mapping of the labels of tone to those of a definition like it.
func here(from, to refs.Ref) *Mapping {
	return &Mapping{From: from, To: to, Map: map[string]string{"negative": "negative", "positive": "positive", "slow": "slow", "crash": "crash"}, Reason: "两项研究用同一套说法"}
}

// shared is a ruleset of one study that another study uses too, each on its data.
type shared struct {
	a, b            *lab
	ruleset         refs.Ref
	dataA, dataB    refs.Ref
	toneA, toneB    refs.Ref
	questionA, askB Question
}

func adopted(t testing.TB) shared {
	t.Helper()
	x := shared{a: fresh(t)}
	x.b = x.a.at(yi)
	x.dataA, x.dataB = x.a.data("id,text\na,慢\nb,真慢\nc,好\n"), x.b.data("id,text\nd,慢\ne,又慢\n")
	x.toneA, x.toneB = x.a.define(tone()), x.b.define(tone())
	x.ruleset = x.a.set(x.toneA, x.a.gives(x.toneA, words("慢"), "slow"))
	x.questionA, x.askB = asks(x.ruleset, x.dataA), asks(x.ruleset, x.dataB)
	x.askB.Mapping = here(x.toneA, x.toneB)
	return x
}

// After a withdrawal nothing more is written on account of the ruleset, in no
// study, and it does not come back.
func TestP11_R07_16_Withdraw(t *testing.T) {
	t.Parallel()
	x := adopted(t)
	a, b := x.a, x.b
	_, err := b.confirm(x.askB)
	refusedFor(t, err, "source_not_approved")
	a.approves(x.questionA)
	b.approves(x.askB)
	a.ran(x.ruleset, x.dataA)
	was := a.state(x.dataA, x.toneA, "a")
	equal(t, []any{was.Rule, was.Labels.IDs()}, []any{x.ruleset, []string{"slow"}})

	refusedFor(t, a.Withdraw(jia, me, WithdrawRequest{a.next(), x.ruleset, " "}), "reason_missing")
	is(t, a.Withdraw(jia, bot, WithdrawRequest{a.next(), x.ruleset, "x"}), refs.ErrIdentity)
	a.withdraws(x.ruleset)
	refusedFor(t, a.Withdraw(jia, me, WithdrawRequest{a.next(), x.ruleset, "再一次"}), "rule_withdrawn")
	more := a.data("id,text\nz,慢\n")
	before := tree(t, a.dir)
	_, err = a.runs(x.ruleset, more)
	refusedFor(t, err, "rule_withdrawn")
	_, err = b.runs(x.ruleset, x.dataB)
	refusedFor(t, err, "rule_withdrawn")
	equal(t, tree(t, a.dir), before)
	for _, l := range []*lab{a, b} { // and nobody can approve it again
		q := x.questionA
		if l == b {
			q = x.askB
		}
		_, err = l.confirm(q)
		refusedFor(t, err, "rule_withdrawn")
	}

	// What was there stays until the study has decided, and says so.
	equal(t, a.state(x.dataA, x.toneA, "a"), was)
	r := a.ran(x.ruleset, x.dataA) // the same batch, not another one
	equal(t, []any{r.Before, r.Note, r.Counts[Applied]}, []any{true, "撤回前已处理", 2})
	list, err := a.Consequences(me, x.ruleset)
	must(t, err)
	equal(t, []any{len(list), list[0].Study, list[0].Note, a.short(x.dataA, list[0].Labelled[0].Items...), list[1].Note, len(list[1].Labelled)},
		[]any{2, jia, "规则已撤回，待决定", "a b", "规则已撤回，待决定", 0})
	next := a.set(x.toneA, a.gives(x.toneA, words("慢"), "slow"))
	a.approves(asks(next, more)) // another version is another decision
	a.ran(next, more)
}

// Each study decides by itself what becomes of its labels.
func TestChoose(t *testing.T) {
	t.Parallel()
	x := adopted(t)
	a, b := x.a, x.b
	a.approves(x.questionA)
	refusedFor(t, b.chooses(x.ruleset, KeepOriginal), "not_approved")
	b.approves(x.askB)
	a.ran(x.ruleset, x.dataA)
	b.ran(x.ruleset, x.dataB)
	refusedFor(t, b.chooses(x.ruleset, AcceptCorrection), "rule_not_withdrawn")
	b.act(x.dataB, x.toneB, coding.LockedEvent, "e", "已经核对")
	a.withdraws(x.ruleset)

	want := fixture[example](t, "rules.json").Corrections
	was := a.state(x.dataA, x.toneA, "a")
	must(t, a.chooses(x.ruleset, want["jia"]))
	must(t, b.chooses(x.ruleset, want["yi"]))
	corrected := []string{}
	for study, l := range map[string]*lab{"jia": a, "yi": b} {
		list, err := l.Consequences(me, x.ruleset)
		must(t, err)
		i := slices.IndexFunc(list, func(c Consequence) bool { return c.Study == l.study })
		if equal(t, []any{list[i].Decision, list[i].Note}, []any{want[study], ""}); list[i].Decision == AcceptCorrection {
			corrected = append(corrected, study)
		}
	}
	equal(t, corrected, fixture[expected](t, "expected.json").Rules.Corrected)
	equal(t, a.state(x.dataA, x.toneA, "a"), was) // kept
	d, e := b.state(x.dataB, x.toneB, "d"), b.state(x.dataB, x.toneB, "e")
	equal(t, []any{d.Status, d.Reason, e.Status, e.Labels.IDs()}, []any{coding.Returned, "看过已处理的记录", coding.Labelled, []string{"slow"}})
	b.read(func(r *Reader) error {
		_, last, err := r.adoption(x.ruleset)
		equal(t, []any{b.short(x.dataB, last.Returned[0].Items...), b.short(x.dataB, last.Returned[0].Locked...)}, []any{"d", "e"})
		return err
	})
	_, err := b.Choose(yi, me, ChooseRequest{b.next(), x.ruleset, 2, KeepOriginal, "反悔"})
	refusedFor(t, err, "already_corrected")
	must(t, func() error { // who kept them can still correct later
		_, err := a.Choose(jia, me, ChooseRequest{a.next(), x.ruleset, 2, AcceptCorrection, "再看之后"})
		return err
	}())
	equal(t, a.state(x.dataA, x.toneA, "a").Status, coding.Returned)
	for _, no := range []ChooseRequest{{Decision: Adopted, Reason: "x"}, {Decision: "", Reason: "x"}} {
		no.RequestID, no.Ruleset = a.next(), x.ruleset
		_, err = a.Choose(jia, me, no)
		names(t, err, "decision")
	}
}

// A study that uses the rules of another one sees what its own data says first, and
// says what the labels are called here.
func TestAdoption(t *testing.T) {
	t.Parallel()
	x := adopted(t)
	a, b := x.a, x.b
	a.approves(x.questionA)
	bare := x.askB
	bare.Mapping = nil
	_, err := b.Preview(yi, me, bare)
	refusedFor(t, err, "mapping_missing")
	change := func(f func(*Mapping)) error {
		q, m := x.askB, *here(x.toneA, x.toneB)
		f(&m)
		q.Mapping = &m
		_, err := b.Preview(yi, me, q)
		return err
	}
	refusedFor(t, change(func(m *Mapping) { m.Reason = "" }), "reason_missing")
	refusedFor(t, change(func(m *Mapping) { m.Map = map[string]string{"negative": "negative"} }), "mapping_missing:slow")
	names(t, change(func(m *Mapping) { m.Map = map[string]string{"slow": "fast"} }), "mapping")
	names(t, change(func(m *Mapping) { m.Map["fast"] = "slow" }), "mapping")
	names(t, change(func(m *Mapping) { m.From, m.To = m.To, m.From }), "mapping")
	names(t, change(func(m *Mapping) { m.To = x.toneA }), "mapping")
	names(t, change(func(m *Mapping) { m.From = a.define(tone()) }), "mapping") // the labels are not those of that one
	_, err = b.runs(x.ruleset, x.dataB)
	refusedFor(t, err, "not_approved")
	b.approves(x.askB)
	b.ran(x.ruleset, x.dataB)
	s := b.state(x.dataB, x.toneB, "d")
	equal(t, []any{s.Rule, s.Labels.IDs(), s.Definition}, []any{x.ruleset, []string{"slow"}, x.toneB})

	// Whoever measures with these labels finds what they rest on.
	b.read(func(r *Reader) error {
		basis, err := r.Basis(x.ruleset, x.dataB)
		equal(t, []any{len(basis.Rules), basis.Mapping.By, basis.Mapping.To, basis.Mapping.Reason}, []any{1, me, x.toneB, "两项研究用同一套说法"})
		return err
	}, jia)

	// One version means one thing in a study.
	q := x.askB
	m := *q.Mapping
	m.Reason = "另一种理由"
	q.Mapping = &m
	_, err = b.confirm(q)
	refusedFor(t, err, "mapping_changed")

	// An example does not reach into real research, nor the other way round.
	real := a.at(refs.Study{ID: "real"})
	_, err = real.Preview(real.study, me, x.questionA)
	is(t, err, refs.ErrStudy)
}

// Two labels that are one here are given once, with the evidence of both, and what
// contradicts each other is judged by the names of this study.
func TestMapping(t *testing.T) {
	t.Parallel()
	x := adopted(t)
	a, b := x.a, x.b
	data := b.data("id,text\nd,慢还闪退\ne,慢但是好\nf,好\ng,慢\n")
	ruleset := a.set(x.toneA, a.gives(x.toneA, words("慢"), "slow"), a.gives(x.toneA, words("闪退"), "crash"), a.gives(x.toneA, words("好"), "positive"))
	a.approves(asks(ruleset, x.dataA))
	q := asks(ruleset, data)
	q.Mapping = here(x.toneA, x.toneB)
	q.Mapping.Map = map[string]string{"slow": "negative", "crash": "negative", "positive": "positive"}
	got := b.ends(q, "d:applied e:conflict f:applied g:applied")
	c := got["d"].Labels
	equal(t, []any{c.IDs(), c[0].Count, c[0].Spans[0].Quote, c[0].Spans[1].Quote}, []any{[]string{"negative"}, 2, "慢", "闪退"})
	equal(t, got["e"].Reasons, []string{"exclusive:negative,positive"})

	// The definition here can ask for more than that of the rule.
	strict := tone()
	strict.Roles = true
	q.Mapping = here(x.toneA, b.define(strict))
	_, err := b.Preview(yi, me, q)
	refusedFor(t, err, "roles:slow")

	// The same goes for two versions of a definition in one study.
	own := asks(ruleset, x.dataA)
	next := a.define(tone())
	own.Mapping = here(x.toneA, next)
	a.ends(own, "a:applied b:applied c:applied")
	equal(t, a.preview(own).Definition, next)

	// A condition about a label asks for it by the name that it has here.
	about := a.set(x.toneA, a.gives(x.toneA, words("慢"), "slow"), a.gives(x.toneA, Expr{All: []Expr{{Label: "slow"}, words("还")}}, "crash"))
	q = asks(about, data)
	q.Mapping = here(x.toneA, x.toneB)
	q.Mapping.Map["slow"], q.Mapping.Map["crash"] = "crash", "slow"
	got = b.ends(q, "d:applied e:applied f:no_match g:applied")
	equal(t, got["d"].Labels.IDs(), []string{"crash", "slow"})
}

// Who cannot read what is in force writes nothing.
func TestDamagedEffects(t *testing.T) {
	t.Parallel()
	file := "coding/jia@synthetic/rule-effects.jsonl"
	set := func(t *testing.T) (*lab, refs.Ref, refs.Ref, string) {
		l := fresh(t)
		dataset, definition := l.data("id,text\na,慢\n"), l.define(tone())
		ruleset := l.set(definition, l.gives(definition, words("慢"), "slow"))
		l.approves(asks(ruleset, dataset))
		l.withdraws(ruleset)
		return l, ruleset, dataset, filepath.Join(l.dir, file)
	}
	for name, damage := range map[string]func(string) string{
		"half a withdrawal": func(s string) string { return s[:len(s)-9] },
		"no line end":       func(s string) string { return strings.TrimSuffix(s, "\n") },
		"another kind":      func(s string) string { return strings.Replace(s, `"withdrawn"`, `"suspended"`, 1) },
		"unknown member":    func(s string) string { return strings.Replace(s, `"reason"`, `"because"`, 1) },
		"no approval":       func(s string) string { return strings.SplitAfter(s, "\n")[1] },
		"nothing":           func(string) string { return "" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l, ruleset, dataset, file := set(t)
			b, err := os.ReadFile(file)
			must(t, err)
			must(t, os.WriteFile(file, []byte(damage(string(b))), 0600))
			if _, err = l.runs(ruleset, dataset); !errors.Is(err, refs.ErrDamaged) {
				t.Fatal(err)
			}
		})
	}
	t.Run("removed", func(t *testing.T) {
		t.Parallel()
		l, ruleset, dataset, file := set(t)
		must(t, os.Remove(file))
		if _, err := l.runs(ruleset, dataset); !errors.Is(err, refs.ErrDamaged) {
			t.Fatal(err)
		}
	})
}

// A rule that was used wrongly gets a version after it. The version itself, its
// labels and what was made from them stay.
func TestCorrect(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\nold,慢工出细活\nb,慢\nc,别的\n"), l.define(tone())
	w := wording(definition, words("慢"), "negative")
	rule := l.rule(w)
	ruleset := l.set(definition, labelling(rule))
	l.approves(asks(ruleset, dataset))
	l.ran(ruleset, dataset)
	l.act(dataset, definition, coding.LockedEvent, "b", "核对过")
	l.made.list = []Use{{"measure", jia, "m", 1}}
	was := tree(t, l.dir)

	w.Expr = Expr{All: []Expr{words("慢"), not(words("慢工"))}}
	next := RuleRequest{Head: l.head(rule.ID, 1), Wording: w}
	ask := func(change func(*CorrectionRequest)) (refs.Object, error) {
		q := CorrectionRequest{rule, "成语不是抱怨", []Misused{{dataset, l.items(dataset, "old")[0]}}, next}
		q.Next.RequestID = l.next()
		change(&q)
		return l.Correct(jia, me, q)
	}
	_, err := ask(func(q *CorrectionRequest) { q.Misuse = "" })
	refusedFor(t, err, "reason_missing")
	_, err = ask(func(q *CorrectionRequest) { q.Next.ID = "another" })
	names(t, err, "next")
	_, err = ask(func(q *CorrectionRequest) { q.Items[0].Item = "nowhere" })
	is(t, err, refs.ErrNotFound)
	o, err := ask(func(*CorrectionRequest) {})
	must(t, err)
	x, err := refs.Read[Correction](o)
	must(t, err)
	want := fixture[expected](t, "expected.json").Rules
	equal(t, []any{x.Rule, x.Branch.ID, x.Branch.Version, l.short(dataset, x.Items[0].Item), x.Affected.Measures},
		[]any{rule, rule.ID, want.Branch.Version, want.Branch.Items[0].Item, l.made.list})
	equal(t, []string{l.short(dataset, x.Affected.Items[0].Items...), l.short(dataset, x.Affected.Items[0].Locked...)}, []string{"b old", "b"})
	l.read(func(r *Reader) error {
		v, err := load[Rule](r, "rule", x.Branch)
		equal(t, *v.Parent, want.Branch.Parent)
		return err
	})
	now := tree(t, l.dir)
	for name, b := range was { // everything that there was is as it was, or longer
		if !strings.HasPrefix(now[name], b) {
			t.Fatal(name)
		}
	}
	equal(t, l.state(dataset, definition, "old").Rule, ruleset)

	// A later version does not take the place of the one that was misused.
	l.made.list = nil
	w.Text = "第三版"
	_, err = l.SaveRule(jia, me, RuleRequest{Head: l.head(rule.ID, 2), Wording: w})
	must(t, err)
	o, err = ask(func(q *CorrectionRequest) { q.Next.BaseVersion = 3 })
	must(t, err)
	x, err = refs.Read[Correction](o)
	must(t, err)
	l.read(func(r *Reader) error {
		v, err := load[Rule](r, "rule", x.Branch)
		equal(t, []int{x.Branch.Version, *v.Parent}, []int{4, 1})
		return err
	})
}
