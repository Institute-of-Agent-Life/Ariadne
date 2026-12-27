package ruleset

import (
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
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
	_, err := fresh(t).Consequences(bot, x.ruleset) // also where nobody uses it
	is(t, err, refs.ErrIdentity)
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
	is(t, try(Scope{}, with(give, func(s *Step) {
		rule := *s.Rule
		rule.SHA256 = strings.Repeat("0", 64)
		s.Rule = &rule
	})), refs.ErrDigest)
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

// A run goes by all approvals together. So whoever is asked for one more sees what
// they come to with it, and agrees to that and to nothing else.
func TestApprovedTogether(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text,language,group\na,慢,zh,g\nb,慢慢,en,g\nc,慢,ja,h\n"), l.define(tone())
	ruleset := l.set(definition, merges("text", "asc", "group"), l.gives(definition, words("慢"), "slow"))
	ask := func(language string) Question {
		q := asks(ruleset, dataset)
		q.Scope = Scope{Languages: []string{language}}
		return q
	}
	zh, en := l.preview(ask("zh")), l.preview(ask("en"))
	equal(t, []any{zh.Denominators, en.Denominators, zh.InForce}, []any{Denominators{3, 3}, Denominators{3, 3}, []InForce{}})
	_, err := l.Approve(jia, me, ApproveRequest{l.next(), ask("zh"), zh.SHA256, ""})
	must(t, err)

	// The other preview was made before that, so it says something else by now.
	_, err = l.Approve(jia, me, ApproveRequest{l.next(), ask("en"), en.SHA256, ""})
	var old *Outdated
	if !errors.As(err, &old) {
		t.Fatal(err)
	}
	now := old.Preview
	equal(t, []any{now.Denominators, now.Scope, now.InForce}, []any{Denominators{3, 2}, ask("en").Scope, []InForce{{1, ask("zh").Scope}}})
	merged := slices.IndexFunc(now.Out, func(p Place) bool { return p.Destination == Merged })
	equal(t, []any{len(now.Hits), l.short(dataset, now.Out[merged].Item), l.short(dataset, now.Out[merged].Representative)}, []any{1, "b", "a"})
	// A change of the order is about the same items.
	x, err := l.Swap(jia, me, SwapRequest{ask("en"), 1, 2})
	must(t, err)
	equal(t, l.short(dataset, x.Original[0].In...), "a b")
	// Single items are taken from the scope that was asked about, and from no other.
	one := ask("en")
	one.Accept = Accept{Items: l.items(dataset, "b")}
	equal(t, []any{l.preview(one).InForce, l.preview(one).Denominators}, []any{[]InForce{}, Denominators{3, 3}})

	_, err = l.Approve(jia, me, ApproveRequest{l.next(), ask("en"), now.SHA256, ""})
	must(t, err)
	b := l.ran(ruleset, dataset)
	equal(t, []any{b.Denominators, b.Counts}, []any{now.Denominators, now.Destinations})
	next := l.data("id,text,language,group\nd,慢,zh,d\ne,慢,en,e\n")
	l.approves(func() Question { q := ask("ja"); q.Dataset = next; return q }())
	l.read(func(r *Reader) error { // of which the shares are what later runs are compared with
		own, err := r.inForce(ruleset)
		base := own[2].Approval.Baseline
		_, run, err2 := r.batch(ruleset, dataset)
		equal(t, []any{base.Hits, own[1].Approval.Baseline}, []any{2, run.Shares})
		return errors.Join(err, err2)
	})
	l.withdraws(ruleset)
	equal(t, l.preview(ask("en")).InForce, []InForce{})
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
	l.made.list = []Use{{"measure", jia, "m", 1, ""}}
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
	was := tree(t, x.a.dir)
	x.a.approves(x.questionA)
	x.b.approves(x.askB)
	lost, before := map[string]*string{}, map[string]*string{}
	for name := range tree(t, x.a.dir) {
		if !strings.HasPrefix(name, "coding/jia@synthetic/") {
			continue
		}
		if before[name] = nil; was[name] != "" {
			before[name] = new(was[name])
		}
		if strings.HasPrefix(name, "coding/jia@synthetic/rule-effects") || strings.HasPrefix(name, "coding/jia@synthetic/rule-log-ends/rule_effect/") {
			lost[name] = nil
		}
	}
	runs := func() error { _, err := x.b.runs(x.ruleset, x.dataB); return err }
	x.a.instead(lost, func() { is(t, runs(), refs.ErrDamaged) })
	// All that the study has is from before it said so.
	x.a.instead(before, func() { refusedFor(t, runs(), "source_not_approved") })
	must(t, runs())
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
	q := Question{ruleset, dataset, Scope{Languages: []string{"zh"}, From: &at}, &dataset, &Mapping{definition, definition, renamed("slow", "slow", "pass", "seen"), "x"}, []string{"job"}, Accept{Items: []string{"a"}}}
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
	// A label can be called what only the core writes. As a member that stays refused.
	var core *refs.FieldError
	if err := refs.Parse([]byte(strings.Replace(jsonOf(q), `"to":"seen"`, `"seen":true`, 1)), new(Question)); !errors.As(err, &core) || !slices.Equal(core.Fields, []string{"mapping.map.seen"}) {
		t.Fatal(err)
	}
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

// A request that was carried out has its answer, whatever has gone or come since: the
// receipts of its jobs, another study whose rules run here, or a case that was closed.
func TestSentAgain(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,慢\n"), l.define(tone())
	box, step := l.scripted(definition, func(x inputLine) coding.Labels { return claims(x, "slow") }, Assign{Label: "slow"})
	ruleset := l.set(definition, step)
	q := asks(ruleset, dataset)
	q.Jobs = l.tries(ruleset, dataset)
	approve := ApproveRequest{l.next(), q, l.preview(q).SHA256, ""}
	run := RunRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: dataset, Jobs: q.Jobs}
	decided, err := l.Approve(jia, me, approve)
	must(t, err)
	batch, err := l.Run(jia, me, run)
	must(t, err)
	box.jobs = nil
	was := tree(t, l.dir)
	d, err := l.Approve(jia, me, approve)
	must(t, err)
	b, err := l.Run(jia, me, run)
	must(t, err)
	equal(t, []any{d, b, tree(t, l.dir)}, []any{decided, batch, was})
	_, err = l.Approve(jia, bot, approve)
	is(t, err, refs.ErrIdentity)
	_, err = l.Run(jia, bot, run)
	is(t, err, refs.ErrIdentity)
	approve.Reason, run.Jobs = "别的", nil // the same request does not ask for something else
	_, err = l.Approve(jia, me, approve)
	is(t, err, refs.ErrConflict)
	_, err = l.Run(jia, me, run)
	is(t, err, refs.ErrConflict)

	x := adopted(t)
	x.a.approves(x.questionA)
	x.b.approves(x.askB)
	own := x.b.set(x.toneB, x.b.gives(x.toneB, words("慢"), "slow"))
	x.b.approves(asks(own, x.dataB))
	x.b.ran(own, x.dataB)
	p := ordinary()
	p.Rate = "1"
	_, err = x.b.SavePolicy(yi, me, PolicyRequest{x.b.next(), 0, own, p})
	must(t, err)
	x.b.draws(own, x.dataB)
	wrong := x.b.items(x.dataB, "d")[0]
	must(t, x.b.looks(own, x.dataB, wrong, Wrong))
	open := RecheckRequest{x.b.next(), own, x.dataB, wrong, SameRule, "x"}
	first, err := x.b.OpenRecheck(yi, me, open)
	must(t, err)
	x.b.ran(x.ruleset, x.dataB)
	again, err := x.b.OpenRecheck(yi, me, open)
	must(t, err)
	equal(t, again, first)
	open.Reason = "别的"
	_, err = x.b.OpenRecheck(yi, me, open)
	is(t, err, refs.ErrConflict)

	l = fresh(t)
	dataset, definition = l.data("id,text\na,更新后慢\nb,慢\nc,好\n"), l.define(tone())
	w := wording(definition, words("慢"), "negative")
	w.Readings, w.Discriminating = &Readings{"a", "b"}, []Discriminating{{dataset, l.items(dataset, "b")[0], "negative", None}}
	g := coding.Excerpts{Study: jia, Dataset: dataset, Items: l.items(dataset, "a", "b"), Fields: []string{"text"}}
	propose := ProposalRequest{RequestID: l.next(), Tool: SuggestRule, Dataset: dataset, Definition: definition, Rule: &w}
	o, err := l.Propose(jia, bot, g, propose)
	must(t, err)
	l.sealed(dataset, "a", "c")
	same, err := l.Propose(jia, bot, g, propose)
	must(t, err)
	equal(t, same.Ref, o.Ref)
	propose.RequestID = l.next()
	if _, err = l.Propose(jia, bot, g, propose); err == nil {
		t.Fatal("an item of a closed set was handed in")
	}
}

// A request that asked for a batch which was there got that batch, and it does not ask
// for another one later. It needs no receipts for that, and neither does a new one.
func TestSecondRequest(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, other, definition := l.data("id,text\na,慢\n"), l.data("id,text\nb,慢\n"), l.define(tone())
	box, step := l.scripted(definition, func(x inputLine) coding.Labels { return claims(x, "slow") }, Assign{Label: "slow"})
	ruleset := l.set(definition, step)
	q := asks(ruleset, dataset)
	q.Jobs = l.tries(ruleset, dataset)
	l.approves(q)
	run := RunRequest{RequestID: "first", Ruleset: ruleset, Dataset: dataset, Jobs: q.Jobs}
	first, err := l.Run(jia, me, run)
	must(t, err)
	log := func() string { return tree(t, l.dir)["coding/jia@synthetic/datasets/"+dataset.ID+"/events.jsonl"] }
	labels := log()
	run.RequestID = "second"
	second, err := l.Run(jia, me, run)
	must(t, err)
	jobs := box.jobs
	box.jobs = nil
	was := tree(t, l.dir)
	again, err := l.Run(jia, me, run)
	must(t, err)
	equal(t, tree(t, l.dir), was)
	run.RequestID = "third"
	third, err := l.Run(jia, me, run)
	must(t, err)
	equal(t, []any{second, again, third, log()}, []any{first, first, first, labels})
	for _, id := range []string{"first", "second", "third"} {
		for name, change := range map[string]func(*RunRequest){
			"dataset": func(q *RunRequest) { q.Dataset = other },
			"jobs":    func(q *RunRequest) { q.Jobs = nil },
		} {
			x := run
			x.RequestID = id
			change(&x)
			if _, err = l.Run(jia, me, x); !errors.Is(err, refs.ErrConflict) {
				t.Fatal(id, name, err)
			}
		}
	}

	// One that came to nothing is no answer. It can ask for something else.
	box.jobs = jobs
	run = RunRequest{RequestID: "early", Ruleset: ruleset, Dataset: other}
	_, err = l.Run(jia, me, run)
	refusedFor(t, err, "script_receipt_missing:"+step.Rule.ID)
	run.Jobs = l.tries(ruleset, other)
	q = asks(ruleset, other)
	q.Jobs = run.Jobs
	l.approves(q)
	_, err = l.Run(jia, me, run)
	must(t, err)
}

// Everything that writes knows a request again. It gives the first answer once more and
// changes nothing, and it does not take the same request for something else. What
// another request for the same thing comes to depends on the thing.
func TestEveryEntry(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,慢\nb,又慢\nc,好\n"), l.define(tone())
	a, elsewhere := l.items(dataset, "a"), l.data("id,text\nz,慢\n")
	_, script := l.scripted(definition, func(x inputLine) coding.Labels { return claims(x, "slow") }, Assign{Label: "slow"})
	scripted := l.set(definition, script)
	p := ordinary()
	p.Rate = "1"
	var rule, ruleset, proposal refs.Ref
	var recheck string
	other := func(changed bool, was, now string) string { return map[bool]string{true: now, false: was}[changed] }
	reason := func(changed bool) string { return other(changed, "因为", "别的") }
	stored := func(to *refs.Ref, o refs.Object, err error) (any, error) {
		if err == nil && to != nil {
			*to = o.Ref
		}
		return o.Ref, err
	}
	only := func(err error) (any, error) { return nil, err }
	computed := map[string]string{} // the preview that a request confirms
	for _, c := range []struct {
		name    string
		send    func(id string, changed bool) (any, error)
		another string // a reason, a conflict, or nothing if it is carried out too
	}{
		{"save a rule", func(id string, changed bool) (any, error) {
			w := wording(definition, words("慢"), "slow")
			w.Text = reason(changed)
			o, err := l.SaveRule(jia, me, RuleRequest{Head: library.Head{RequestID: id, ID: "one"}, Wording: w})
			return stored(&rule, o, err)
		}, "conflict"},
		{"save a ruleset", func(id string, changed bool) (any, error) {
			o, err := l.SaveRuleset(jia, me, RulesetRequest{library.Head{RequestID: id, ID: "one"}, Plan{definition, Scope{}, []Step{{ID: reason(changed), Op: Label, Rule: &rule}}}})
			return stored(&ruleset, o, err)
		}, "conflict"},
		{"try", func(id string, changed bool) (any, error) {
			q := TrialRequest{id, scripted, dataset}
			if changed {
				q.Dataset = elsewhere
			}
			return l.Try(jia, me, q)
		}, ""},
		{"approve", func(id string, changed bool) (any, error) {
			q := asks(ruleset, dataset)
			if len(computed) == 0 {
				computed["it"] = l.computed(q)
			}
			return l.Approve(jia, me, ApproveRequest{id, q, computed["it"], reason(changed)})
		}, "conflict"}, // the preview does not know of the first one
		{"run", func(id string, changed bool) (any, error) {
			q := RunRequest{RequestID: id, Ruleset: ruleset, Dataset: dataset, Jobs: []string{}}
			if changed {
				q.Ruleset = scripted
			}
			return l.Run(jia, me, q)
		}, ""},
		{"save a policy", func(id string, changed bool) (any, error) {
			q := p
			q.MinN += len(other(changed, "", "x"))
			o, err := l.SavePolicy(jia, me, PolicyRequest{id, 0, ruleset, q})
			return stored(nil, o, err)
		}, "conflict"},
		{"draw", func(id string, changed bool) (any, error) {
			q := DrawRequest{id, ruleset, dataset}
			if changed {
				q.Ruleset = scripted
			}
			return only(l.Draw(jia, me, q))
		}, "already_drawn"},
		{"look", func(id string, changed bool) (any, error) {
			return only(l.Look(jia, me, LookRequest{RequestID: id, Ruleset: ruleset, Dataset: dataset, Looked: Looked{Item: a[0], Outcome: Wrong, Reason: reason(changed)}}))
		}, "conflict"},
		{"propose", func(id string, changed bool) (any, error) {
			o, err := l.Propose(jia, bot, coding.Excerpts{Study: jia, Dataset: dataset, Items: a, Fields: []string{"text"}},
				ProposalRequest{RequestID: id, Tool: FlagRisky, Dataset: dataset, Definition: definition, Ruleset: &ruleset, Risks: []Risk{{a[0], reason(changed), "慢"}}})
			return stored(&proposal, o, err)
		}, ""},
		{"review", func(id string, changed bool) (any, error) {
			return only(l.Review(jia, me, ReviewRequest{id, proposal, a, reason(changed)}))
		}, ""},
		{"open a copy", func(id string, changed bool) (any, error) {
			x, err := l.OpenRecheck(jia, me, RecheckRequest{id, ruleset, dataset, a[0], SameRule, reason(changed)})
			if err == nil {
				recheck = x
			}
			return x, err
		}, ""},
		{"judge in it", func(id string, changed bool) (any, error) {
			return only(l.Rejudge(jia, me, RejudgeRequest{id, recheck, Rejudged{1, 0, coding.Labels{}, "", reason(changed)}}))
		}, "conflict"},
		{"judge the other one", func(id string, changed bool) (any, error) {
			return only(l.Rejudge(jia, me, RejudgeRequest{id, recheck, Rejudged{2, 0, coding.Labels{}, "", reason(changed)}}))
		}, "conflict"},
		{"write it back", func(id string, changed bool) (any, error) {
			q := WriteBackRequest{id, recheck, ""}
			l.read(func(r *Reader) error { x, err := r.recheck(recheck); q.CopySHA256 = x.CopySHA256; return err })
			q.CopySHA256 += other(changed, "", "0")
			return only(l.WriteBack(jia, me, q))
		}, "already_applied"},
		{"curate", func(id string, changed bool) (any, error) {
			o, err := l.Curate(jia, me, CurateRequest{id, 0, dataset, a[0], []Added{{Item: l.items(dataset, "b")[0], Category: Phenomenon, Reason: reason(changed)}}, nil})
			return stored(nil, o, err)
		}, "conflict"},
		{"correct", func(id string, changed bool) (any, error) {
			w := wording(definition, words("慢"), "slow")
			o, err := l.Correct(jia, me, CorrectionRequest{rule, reason(changed), nil, RuleRequest{Head: library.Head{RequestID: id, ID: "one", BaseVersion: 1}, Wording: w}})
			return stored(nil, o, err)
		}, "conflict"},
		{"withdraw", func(id string, changed bool) (any, error) {
			return only(l.Withdraw(jia, me, WithdrawRequest{id, ruleset, reason(changed)}))
		}, "rule_withdrawn"},
		{"choose", func(id string, changed bool) (any, error) {
			o, err := l.Choose(jia, me, ChooseRequest{id, ruleset, 1, AcceptCorrection, reason(changed)})
			return stored(nil, o, err)
		}, "already_corrected"},
	} {
		id := strings.ReplaceAll(c.name, " ", "-")
		first, err := c.send(id, false)
		if err != nil {
			t.Fatal(c.name, err)
		}
		was := tree(t, l.dir)
		again, err := c.send(id, false)
		if err != nil {
			t.Fatal(c.name, "again", err)
		}
		equal(t, []any{c.name, again}, []any{c.name, first})
		if _, err = c.send(id, true); !errors.Is(err, refs.ErrConflict) {
			t.Fatal(c.name, "changed", err)
		}
		equal(t, tree(t, l.dir), was)
		_, err = c.send("another-"+id, false)
		switch c.another {
		case "":
			if err != nil {
				t.Fatal(c.name, "another", err)
			}
		case "conflict":
			if stale := new(refs.Stale); !errors.Is(err, refs.ErrConflict) && !errors.As(err, &stale) {
				t.Fatal(c.name, "another", err)
			}
		default:
			refusedFor(t, err, c.another)
		}
	}
	sha, err := l.KeepScript(jia, me, []byte("two"))
	must(t, err)
	was := tree(t, l.dir)
	again, err := l.KeepScript(jia, me, []byte("two"))
	must(t, err)
	equal(t, []any{again, tree(t, l.dir)}, []any{sha, was}) // it is known by what it says
}
