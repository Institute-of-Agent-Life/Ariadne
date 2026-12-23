package ruleset

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestRulesetIdentity(t *testing.T) {
	t.Parallel()
	x := adopted(t)
	l := x.a
	l.approves(x.questionA)
	l.ran(x.ruleset, x.dataA)
	was := tree(t, l.dir)
	item := l.items(x.dataA, "a")[0]
	for name, call := range map[string]func() error{
		"SaveRule": func() error {
			_, err := l.SaveRule(jia, bot, RuleRequest{Head: l.head("", 0), Wording: wording(x.toneA, words("慢"), "slow")})
			return err
		},
		"SaveRuleset": func() error { _, err := l.SaveRuleset(jia, bot, RulesetRequest{Head: l.head("", 0)}); return err },
		"Approve":     func() error { _, err := l.Approve(jia, bot, ApproveRequest{l.next(), x.questionA, "", ""}); return err },
		"Run": func() error {
			_, err := l.Run(jia, bot, RunRequest{RequestID: l.next(), Ruleset: x.ruleset, Dataset: x.dataA})
			return err
		},
		"Queue":        func() error { _, err := l.Queue(jia, bot, x.ruleset, x.dataA, Applied); return err },
		"Swap":         func() error { _, err := l.Swap(jia, bot, SwapRequest{x.questionA, 1, 2}); return err },
		"Consequences": func() error { _, err := l.Consequences(bot, x.ruleset); return err },
		"Choose": func() error {
			_, err := l.Choose(jia, bot, ChooseRequest{l.next(), x.ruleset, 1, KeepOriginal, "x"})
			return err
		},
		"Correct": func() error {
			_, err := l.Correct(jia, bot, CorrectionRequest{Next: RuleRequest{Head: l.head("", 0)}})
			return err
		},
		"Curate": func() error { _, err := l.Curate(jia, bot, CurateRequest{RequestID: l.next()}); return err },
		"SavePolicy": func() error {
			_, err := l.SavePolicy(jia, bot, PolicyRequest{l.next(), 0, x.ruleset, ordinary()})
			return err
		},
		"Draw": func() error { return l.Draw(jia, bot, DrawRequest{l.next(), x.ruleset, x.dataA}) },
		"Look": func() error {
			return l.Look(jia, bot, LookRequest{RequestID: l.next(), Ruleset: x.ruleset, Dataset: x.dataA})
		},
		"Audit": func() error { _, err := l.Audit(jia, bot, x.ruleset, x.dataA); return err },
		"OpenRecheck": func() error {
			_, err := l.OpenRecheck(jia, bot, RecheckRequest{l.next(), x.ruleset, x.dataA, item, SameRule, "x"})
			return err
		},
		"Rechecked": func() error { _, err := l.Rechecked(jia, bot, "x"); return err },
		"Rejudge":   func() error { return l.Rejudge(jia, bot, RejudgeRequest{RequestID: l.next()}) },
		"WriteBack": func() error { return l.WriteBack(jia, bot, WriteBackRequest{RequestID: l.next()}) },
		"Suggested": func() error { _, err := l.Suggested(jia, bot, x.ruleset); return err },
		"Review":    func() error { return l.Review(jia, bot, ReviewRequest{RequestID: l.next()}) },
	} {
		if err := call(); !errors.Is(err, refs.ErrIdentity) {
			t.Fatal(name, err)
		}
	}
	equal(t, tree(t, l.dir), was)
}

// A rule that could never run, or that would drop items without a word, is not
// saved.
func TestRefuseRule(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,慢\n"), l.define(tone())
	item := l.items(dataset, "a")[0]
	try := func(change func(*Wording)) error {
		w := wording(definition, words("慢"), "slow")
		change(&w)
		_, err := l.SaveRule(jia, me, RuleRequest{Head: l.head("", 0), Wording: w})
		return err
	}
	for field, list := range map[string][]func(*Wording){
		"text":   {func(w *Wording) { w.Text = " " }},
		"assign": {func(w *Wording) { w.Assign = nil }},
		"exceptions": {func(w *Wording) { w.Exceptions = []Exception{{dataset, item, "fast", "x", ""}} }, func(w *Wording) { w.Exceptions = []Exception{{dataset, item, "slow", "", ""}} },
			func(w *Wording) {
				w.Exceptions = []Exception{{dataset, item, "slow", "x", ""}, {dataset, item, "crash", "x", ""}}
			}},
		"readings": {func(w *Wording) { w.Readings = &Readings{"a", "b"} }, func(w *Wording) { w.Discriminating = []Discriminating{{dataset, item, "slow", None}} }},
		"discriminating": {func(w *Wording) {
			w.Readings, w.Discriminating = &Readings{"a", "b"}, []Discriminating{{dataset, item, "slow", "fast"}}
		}},
		"origin": {func(w *Wording) {
			e := l.judge(dataset, definition, "a", "slow")
			w.Origin.Judgments = []refs.Ref{e, e}
		}},
	} {
		for _, change := range list {
			names(t, try(change), field)
		}
	}
	refusedFor(t, try(func(w *Wording) { w.Assign = []Assign{{Label: "negative"}, {Label: "positive"}} }), "exclusive:negative,positive")
	refusedFor(t, try(func(w *Wording) { w.Assign = []Assign{{Label: "fast"}} }), "unknown_label:fast")
	is(t, try(func(w *Wording) { w.Exceptions = []Exception{{dataset, "nowhere", "slow", "x", ""}} }), refs.ErrNotFound)
	is(t, try(func(w *Wording) { w.Definition.SHA256 = strings.Repeat("0", 64) }), refs.ErrDigest)
	is(t, try(func(w *Wording) {
		e := l.judge(dataset, definition, "a", "crash")
		e.SHA256 = strings.Repeat("0", 64)
		w.Origin.Judgments = []refs.Ref{e}
	}), refs.ErrDigest)
}

func TestRefusePlan(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	definition := l.define(tone())
	give, drop, same := l.gives(definition, words("慢"), "slow"), drops(words("x")), merges("text", "asc", "text")
	try := func(scope Scope, steps ...Step) error {
		_, err := l.SaveRuleset(jia, me, RulesetRequest{Head: l.head("", 0), Plan: Plan{definition, scope, steps}})
		return err
	}
	with := func(s Step, change func(*Step)) Step { change(&s); return s }
	other := l.gives(l.define(tone()), words("慢"), "slow")
	names(t, try(Scope{}), "steps")
	for field, list := range map[string][][]Step{
		"steps.id":     {{with(give, func(s *Step) { s.ID = "" })}, {give, with(drop, func(s *Step) { s.ID = give.ID })}},
		"steps.op":     {{with(give, func(s *Step) { s.Op = "drop" })}, {with(give, func(s *Step) { s.Reason = "x" })}, {with(drop, func(s *Step) { s.Rule = give.Rule })}, {with(drop, func(s *Step) { s.Same = same.Same })}, {with(give, func(s *Step) { s.Rule = nil })}},
		"steps.filter": {{with(drop, func(s *Step) { s.OnTrue = "hide" })}, {with(drop, func(s *Step) { s.Expr = nil })}},
		"steps.dedupe": {{with(same, func(s *Step) { s.Representative = nil })}, {merges("", "asc", "text")}, {merges("text", "up", "text")}},
		"steps.same": {{with(same, func(s *Step) { s.Same = &Same{} })}, {with(same, func(s *Step) { s.Same = &Same{Fields: []string{"a"}, Template: true} })},
			{merges("text", "asc", "a", "a")}, {merges("text", "asc", " ")}},
		"steps.rule": {{other}, {give, with(give, func(s *Step) { s.ID = "again" })}},
	} {
		for i, steps := range list {
			if err := try(Scope{}, steps...); !errors.Is(err, refs.ErrInvalid) || !strings.HasSuffix(err.Error(), "："+field) {
				t.Fatal(field, i, err)
			}
		}
	}
	refusedFor(t, try(Scope{}, with(drop, func(s *Step) { s.Reason = " " })), "reason_missing")
	refusedFor(t, try(Scope{}, drops(Expr{Label: "fast"})), "unknown_label:fast")
	is(t, try(Scope{}, with(give, func(s *Step) { s.Rule = &definition })), refs.ErrKind)
	at := day("2025-01-01")
	for _, s := range []Scope{{Languages: []string{}}, {Sources: []string{" "}}, {AppVersions: []string{"1", "1"}}, {From: &at, To: &at}} {
		names(t, try(s, give), "scope")
	}
	must(t, try(Scope{}, drop, same, give))
}

// Only the last version of a ruleset can be approved, and an approval of the one
// before says nothing about it.
func TestOlderVersion(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,慢\nb,卡\n"), l.define(tone())
	first := l.set(definition, l.gives(definition, words("慢"), "slow"))
	l.approves(asks(first, dataset))
	q := RulesetRequest{Head: l.head(first.ID, 1), Plan: Plan{definition, Scope{}, []Step{l.gives(definition, words("慢", "卡"), "slow")}}}
	o, err := l.SaveRuleset(jia, me, q)
	must(t, err)
	second := o.Ref
	_, err = l.runs(second, dataset)
	refusedFor(t, err, "not_approved")
	var stale *refs.Stale
	if _, err = l.confirm(asks(first, dataset)); !errors.As(err, &stale) || stale.Latest.Ref != second {
		t.Fatal(err)
	}
	l.ran(first, dataset) // which was approved
	l.approves(asks(second, dataset))
	l.ran(second, dataset)
	equal(t, l.state(dataset, definition, "a").Rule, second) // a rule replaces what a rule said
	equal(t, l.state(dataset, definition, "b").Rule, second)
}

// What an approval covers is a scope, and several of them reach as far as all
// together. Outside of it nothing gets a label, though it was a hit elsewhere.
func TestApprovedScope(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	table := "id,text,language\na,慢,zh\nb,慢,en\nc,慢,ja\n"
	first, second, definition := l.data(table), l.data(table), l.define(tone())
	ruleset := l.set(definition, l.gives(definition, words("慢"), "slow"))
	q := asks(ruleset, first)
	for _, language := range []string{"zh", "en"} {
		q.Scope = Scope{Languages: []string{language}}
		l.approves(q)
	}
	b := l.ran(ruleset, first)
	equal(t, []int{b.Counts[Applied], b.Counts[OutOfScope], b.Denominators.Before, b.After}, []int{2, 1, 3, 3})
	equal(t, []bool{l.state(first, definition, "b").Rule != nil, l.state(first, definition, "c").Rule != nil}, []bool{true, false})
	// An approval is for all data in its scope, and not only for that of the
	// preview.
	equal(t, l.ran(ruleset, second).Counts[Applied], 2)
	q.Scope = Scope{}
	l.approves(q)
	equal(t, l.ran(ruleset, first).Counts[Applied], 2) // the batch that there was stays as it is
	equal(t, l.state(first, definition, "c").Seq, 0)
}

// Filters and merging change what counts only through a run, and that takes an
// approval.
func TestDenominators(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text,group\na,慢,x\nb,慢,x\nc,广告,y\nd,好,z\n"), l.define(tone())
	ruleset := l.set(definition, drops(words("广告")), merges("text", "asc", "group"), l.gives(definition, words("慢"), "slow"))
	count := func() (out Denominators) {
		l.read(func(r *Reader) (err error) { out, err = r.Denominators(ruleset, dataset); return err })
		return out
	}
	equal(t, l.preview(asks(ruleset, dataset)).Denominators, Denominators{4, 2})
	equal(t, count(), Denominators{4, 4})
	q := asks(ruleset, dataset)
	q.Accept = Accept{Items: []string{l.preview(asks(ruleset, dataset)).Hits[0].Item}}
	_, err := l.confirm(q)
	must(t, err)
	equal(t, count(), Denominators{4, 4}) // one item taken over is no approval
	l.approves(asks(ruleset, dataset))
	equal(t, count(), Denominators{4, 4})
	l.ran(ruleset, dataset)
	equal(t, count(), Denominators{4, 2})

	// What it left out stays out until the study takes that back.
	l.made.list = []Use{{"measure", jia, "m", 1}}
	l.withdraws(ruleset)
	list, err := l.Consequences(me, ruleset)
	must(t, err)
	equal(t, []any{list[0].Runs[0].Denominators, list[0].Affected.Measures, l.made.from}, []any{Denominators{4, 2}, l.made.list, []refs.Ref{ruleset}})
	must(t, l.chooses(ruleset, KeepOriginal))
	equal(t, count(), Denominators{4, 2})
	_, err = l.Choose(jia, me, ChooseRequest{l.next(), ruleset, 2, AcceptCorrection, "全部退回"})
	must(t, err)
	equal(t, count(), Denominators{4, 4})
}

// The rules of another study count only as long as that study says so itself.
func TestSourceNeverApproved(t *testing.T) {
	t.Parallel()
	x := adopted(t)
	x.a.approves(x.questionA)
	x.b.approves(x.askB)
	must(t, os.Remove(filepath.Join(x.a.dir, "coding/jia@synthetic/rule-effects.jsonl")))
	must(t, os.RemoveAll(filepath.Join(x.a.dir, "coding/jia@synthetic/rule-adoptions")))
	_, err := x.b.runs(x.ruleset, x.dataB)
	refusedFor(t, err, "source_not_approved")
}

// The same question has the same answer, to the byte, and so has the same run in
// another workspace.
func TestSameTwice(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	table := "id,text,score,account\n"
	for i := range 40 {
		table += "i" + strconv.Itoa(i) + ",第" + strconv.Itoa(i%7) + "次慢" + strings.Repeat("卡", i%3) + "," + strconv.Itoa(i%5) + ",g" + strconv.Itoa(i%11) + "\n"
	}
	dataset, definition := l.data(table), l.define(tone())
	ruleset := l.set(definition, merges("score", "desc", "account", "text"), l.gives(definition, words("慢"), "slow"), l.gives(definition, Expr{All: []Expr{words("卡"), field("score", "1", "2")}}, "crash"))
	search := l.templates(dataset)
	q := asks(ruleset, dataset)
	q.Templates = &search
	first := jsonOf(l.preview(q))
	for range 5 {
		if again := jsonOf(l.preview(q)); again != first {
			t.Fatal(again)
		}
	}
	l.approves(q)
	dir := t.TempDir()
	must(t, os.CopyFS(dir, os.DirFS(l.dir)))
	twin := open(t, dir)
	run := RunRequest{RequestID: "run", Ruleset: ruleset, Dataset: dataset, Templates: &search}
	_, err := l.Run(jia, me, run)
	must(t, err)
	_, err = twin.Run(jia, me, run)
	must(t, err)
	steps := func(l *lab) (out string) {
		l.read(func(r *Reader) error {
			_, x, err := r.batch(ruleset, dataset)
			out = jsonOf([]any{x.Execution, x.Shares, x.Near, x.Denominators})
			return err
		})
		return out
	}
	equal(t, steps(l), steps(twin))
}

// No request has a member that only the core writes, so all of them get through the
// check that every request passes first.
func TestRequestsParse(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,慢\n"), l.define(tone())
	give := l.gives(definition, words("慢"), "slow")
	ruleset := l.set(definition, give)
	at := day("2025-01-01")
	q := Question{ruleset, dataset, Scope{Languages: []string{"zh"}, From: &at}, &dataset, &Mapping{definition, definition, map[string]string{"slow": "slow"}, "x"}, []string{"job"}, Accept{Items: []string{"a"}}}
	w := wording(definition, Expr{All: []Expr{words("慢"), {Not: &Expr{Label: "fast"}}}}, "slow")
	w.Readings, w.Discriminating, w.Exceptions = &Readings{"a", "b"}, []Discriminating{{dataset, "a", "slow", None}}, []Exception{{dataset, "a", "slow", "x", ""}}
	try := func(q any, out any) {
		t.Helper()
		must(t, refs.Parse([]byte(jsonOf(q)), out))
	}
	try(RuleRequest{Head: l.head("", 0), Wording: w, Authority: &Authority{digest("x")}, Suggestion: &dataset}, new(RuleRequest))
	try(RulesetRequest{Head: l.head("", 0), Plan: Plan{definition, q.Scope, []Step{drops(words("x")), merges("text", "asc", "text"), give}}}, new(RulesetRequest))
	try(ApproveRequest{"a", q, "x", "x"}, new(ApproveRequest))
	q.Accept = Accept{Rule: true}
	try(SwapRequest{q, 1, 2}, new(SwapRequest))
	try(RunRequest{"a", ruleset, dataset, &dataset, []string{"job"}}, new(RunRequest))
	try(WithdrawRequest{"a", ruleset, "x"}, new(WithdrawRequest))
	try(ChooseRequest{"a", ruleset, 1, KeepOriginal, "x"}, new(ChooseRequest))
	try(CorrectionRequest{*give.Rule, "x", []Misused{{dataset, "a"}}, RuleRequest{Head: l.head("", 0), Wording: w}}, new(CorrectionRequest))
	try(CurateRequest{"a", 0, dataset, "a", []Added{{Item: "b", Category: Event, Reason: "x"}}, []Struck{{"c", Literal, "x"}}}, new(CurateRequest))
	try(ProposalRequest{"a", SuggestRule, dataset, definition, &w, &ruleset, []Risk{{"a", "x", "慢"}}}, new(ProposalRequest))
	try(ReviewRequest{"a", dataset, []string{"a"}, "x"}, new(ReviewRequest))
	try(PolicyRequest{"a", 0, ruleset, ordinary()}, new(PolicyRequest))
	try(DrawRequest{"a", ruleset, dataset}, new(DrawRequest))
	try(LookRequest{"a", ruleset, dataset, Looked{"a", 0, Wrong, "x"}}, new(LookRequest))
	try(RecheckRequest{"a", ruleset, dataset, "a", SameRule, "x"}, new(RecheckRequest))
	try(RejudgeRequest{"a", "x", Rejudged{1, 0, coding.Labels{}, "", "x"}}, new(RejudgeRequest))
	try(WriteBackRequest{"a", "x", "x"}, new(WriteBackRequest))
	try(TrialRequest{"a", ruleset, dataset}, new(TrialRequest))
}
