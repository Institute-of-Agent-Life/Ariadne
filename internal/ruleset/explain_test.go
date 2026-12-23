package ruleset

import (
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Somebody doubts one item. They see which rules hit it and with what, what was
// taken out by hand and what was not known, and return this one item only.
func TestP11_R07_18_Return(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text,score\na,更新后很慢,1\nb,更新后又慢,\nc,更新后慢,1\nd,更新后也慢,1\ne,别的,1\n"), l.define(tone())
	slow := wording(definition, Expr{All: []Expr{words("更新"), words("慢")}}, "slow")
	slow.Text = "更新之后变慢"
	bad := wording(definition, Expr{Any: []Expr{field("score", "1"), {Label: "slow"}}}, "negative")
	bad.Text, bad.Priority = "评分低", 5
	bad.Exceptions = []Exception{{Dataset: dataset, Item: l.items(dataset, "c")[0], Keep: coding.Undetermined, Reason: "反话", Recheck: "下次抽查"}}
	first, second := l.rule(slow), l.rule(bad)
	ruleset := l.set(definition, labelling(first), labelling(second))
	l.approves(asks(ruleset, dataset))
	l.ran(ruleset, dataset)

	explain := func(name string) Account {
		t.Helper()
		x, err := l.Explain(jia, me, dataset, l.items(dataset, name)[0])
		must(t, err)
		equal(t, []any{len(x.Runs), x.Runs[0].Ruleset}, []any{1, ruleset})
		return x.Runs[0]
	}
	a := explain("a")
	equal(t, []any{a.Place.Destination, a.Now.Rule, a.Now.Labels.IDs(), a.Note}, []any{Applied, ruleset, []string{"negative", "slow"}, ""})
	equal(t, []any{a.Rules[0].Rule, a.Rules[0].Text, a.Rules[0].Priority, a.Rules[0].Step, a.Rules[1].Rule, a.Rules[1].Step}, []any{second, "评分低", 5, 2, first, 1})
	equal(t, []any{a.Rules[1].Hit, a.Rules[1].Clauses[0].Is, a.Rules[1].Clauses[0].Quotes, a.Rules[1].Clauses[1].Quotes[0].Quote},
		[]any{true, Yes, []coding.Evidence{{Span: library.Span{0, 2}, Quote: "更新"}}, "慢"})
	equal(t, []Truth{a.Rules[0].Clauses[0].Is, a.Rules[0].Clauses[1].Is}, []Truth{Yes, Yes}) // the label is that of the first rule
	b := explain("b")
	equal(t, []any{b.Place.Destination, b.Rules[0].Clauses[0].Is, b.Rules[0].Clauses[0].Missing, b.Rules[0].Hit}, []any{Applied, Unknown, []string{"field:score"}, true})
	c := explain("c")
	equal(t, []any{c.Place.Destination, c.Place.With, c.Rules[0].Exception.Reason, c.Rules[0].Exception.Recheck, c.Rules[0].Reached, c.Now}, []any{Excepted, "rule", "反话", "下次抽查", false, nil})
	e := explain("e")
	equal(t, []any{e.Place.Destination, e.Rules[1].Hit, e.Rules[1].Clauses[1].Is, e.Rules[0].Hit}, []any{Applied, false, No, true})

	was, d := l.state(dataset, definition, "d"), l.state(dataset, definition, "e")
	l.act(dataset, definition, coding.ReturnedEvent, "a", "看不出是抱怨")
	s := l.state(dataset, definition, "a")
	equal(t, []any{s.Status, s.Rule, len(s.Labels)}, []any{coding.Returned, nil, 0})
	equal(t, []coding.State{l.state(dataset, definition, "d"), l.state(dataset, definition, "e")}, []coding.State{was, d})
	equal(t, explain("a").Now.Status, coding.Returned)

	// It teaches nobody anything: the rule is as it was, and this item is no
	// source of any rule.
	from, err := l.Used(jia)
	must(t, err)
	if slices.Contains(from, l.item(dataset, "a").Capture) {
		t.Fatal(from)
	}
	next := l.set(definition, labelling(first), labelling(second), drops(words("没有")))
	l.approves(asks(next, dataset))
	equal(t, l.ran(next, dataset).Counts[Conflict], 1) // and no version takes it back
	equal(t, l.state(dataset, definition, "a").Status, coding.Returned)

	_, err = l.Explain(jia, me, dataset, "nowhere")
	is(t, err, refs.ErrNotFound)
	_, err = l.Explain(jia, bot, dataset, l.items(dataset, "a")[0])
	is(t, err, refs.ErrIdentity)
	l.withdraws(ruleset)
	x, err := l.Explain(jia, me, dataset, l.items(dataset, "d")[0])
	must(t, err)
	notes := []string{x.Runs[0].Note, x.Runs[1].Note}
	slices.Sort(notes)
	equal(t, notes, []string{"", "撤回前已处理"})
}

// Cases with like texts, those with the same template or columns, and those that
// look alike and were judged differently. All of them are only like it.
func TestP11_R07_04_lexical_Similar(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,account,app\na,更新之后每次打开都闪退。,p,1.0\nb,更新之后每次打开都闪退。,q,1.0\nc,更新之后每次打开都闪退。,r,2.0\nd,更新之后每次打开都不闪退。,s,2.0\ne,物流太慢了没有人管。,t,1.0\nf,NA,u,1.0\n")
	l.data("id,text\nz,别的数据\n")
	definition, search := l.define(tone()), l.templates(dataset)
	l.judge(dataset, definition, "a", "crash")
	l.judge(dataset, definition, "d", "positive")
	q := SimilarQuestion{dataset, l.items(dataset, "a")[0], &definition, &search, []string{"app"}}
	x, err := l.Similar(jia, q)
	must(t, err)
	got := map[string][]string{}
	for _, a := range x.List {
		if a.By != "core" || a.Reason == "" || a.Difference == "" {
			t.Fatalf("%+v", a)
		}
		name := a.Category
		if a.Counter {
			name = "counter"
		}
		got[name] = append(got[name], l.short(dataset, a.Item))
	}
	for k := range got {
		slices.Sort(got[k])
	}
	equal(t, got, map[string][]string{Literal: {"b", "c"}, Structural: {"b", "c", "e", "f"}, "counter": {"d"}})
	i := slices.IndexFunc(x.List, func(a Alike) bool { return a.Counter })
	equal(t, []any{x.List[i].Difference, strings.Contains(x.List[i].Reason, "positive")}, []any{"文字：“”／“不”；版本：1.0／2.0", true})
	equal(t, x.Unsearched, []Gap{{"other_datasets", 1}, {"text_missing", 1}, {Semantic, 1}, {Event, 1}, {Phenomenon, 1}})

	// The researcher adds and strikes out cases, and that changes no label.
	was := l.state(dataset, definition, "e")
	c := CurateRequest{l.next(), 0, dataset, q.Item, []Added{{Item: l.items(dataset, "e")[0], Category: Phenomenon, Reason: "都是更新之后的抱怨", Difference: "对象不同"}},
		[]Struck{{l.items(dataset, "c")[0], Literal, "同一人重复发布"}}}
	_, err = l.Curate(jia, me, c)
	must(t, err)
	x, err = l.Similar(jia, q)
	must(t, err)
	last := x.List[len(x.List)-1]
	equal(t, []any{x.Version, x.Removed, last.By, last.Category, l.short(dataset, last.Item)}, []any{1, c.Removed, "researcher", Phenomenon, "e"})
	if slices.ContainsFunc(x.List, func(a Alike) bool { return a.Category == Literal && a.Item == c.Removed[0].Item }) {
		t.Fatal("struck out and still there")
	}
	equal(t, l.state(dataset, definition, "e"), was)
	c.BaseVersion = 1
	for field, change := range map[string]func(*CurateRequest){
		"category": func(c *CurateRequest) { c.Added = []Added{{Item: c.Added[0].Item, Category: "same", Reason: "x"}} },
		"similar":  func(c *CurateRequest) { c.Removed = []Struck{{c.Added[0].Item, Phenomenon, "x"}} },
	} {
		y := c
		y.RequestID = l.next()
		change(&y)
		_, err = l.Curate(jia, me, y)
		names(t, err, field)
	}
	c.RequestID, c.Added = l.next(), []Added{{Item: q.Item, Category: Semantic, Reason: "x"}}
	_, err = l.Curate(jia, me, c)
	names(t, err, "similar")

	none := SimilarQuestion{Dataset: dataset, Item: l.items(dataset, "f")[0]}
	x, err = l.Similar(jia, none)
	must(t, err)
	equal(t, []any{len(x.List), x.Unsearched[1], x.Unsearched[2]}, []any{0, Gap{"text_missing", 5}, Gap{"templates", 1}})
	none.Fields = []string{"app", "app"}
	_, err = l.Similar(jia, none)
	names(t, err, "fields")
}

// What an assistant finds alike comes with the way in which it is and the words of
// the original, once the researcher has judged the item.
func TestP11_R07_04_assistant_fixture_Suggested(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text\na,更新之后一直闪退\nb,升级完就崩溃\nc,昨天那次故障我也遇到\nd,闪退一词的来历\n")
	definition := l.define(tone())
	ids := l.items(dataset, "a", "b", "c", "d")
	list := []coding.Similar{
		{Item: ids[1], Relation: "similar", Reason: "说法不同，意思一样", Quote: "崩溃", Category: Semantic, Difference: "没有说持续多久"},
		{Item: ids[2], Relation: "similar", Reason: "同一次故障", Quote: "那次故障", Category: Event, Difference: "只提到一次"},
		{Item: ids[3], Relation: "counter", Reason: "只是在谈这个词", Quote: "闪退", Category: Phenomenon, Difference: "不是使用经历"},
	}
	grant := coding.Excerpts{Study: jia, Dataset: dataset, Items: ids, Fields: []string{"text"}}
	o, err := l.Coding.Submit(jia, bot, grant, coding.SuggestionRequest{RequestID: l.next(), Tool: coding.SuggestSimilar, Dataset: dataset, Definition: definition,
		Proposals: []coding.Proposal{{Item: ids[0], Reason: "三条相关", Quote: "闪退", Similar: list}}})
	must(t, err)
	q := SimilarQuestion{Dataset: dataset, Item: ids[0]}
	ask := func() (out []Alike, gaps []Gap) {
		x, err := l.Similar(jia, q)
		must(t, err)
		for _, a := range x.List {
			if a.By == "assistant" {
				out = append(out, a)
			}
		}
		return out, x.Unsearched
	}
	found, gaps := ask()
	if len(found) > 0 || !slices.Contains(gaps, Gap{"suggestions_not_opened", 1}) {
		t.Fatal(found, gaps)
	}
	for _, name := range []string{"a", "b", "c", "d"} {
		l.judge(dataset, definition, name)
	}
	_, err = l.Coding.Open(jia, me, coding.OpenRequest{RequestID: l.next(), Suggestion: o.Ref, Item: ids[0]})
	must(t, err)
	found, _ = ask()
	equal(t, len(found), len(list))
	for _, a := range found {
		i := slices.IndexFunc(list, func(b coding.Similar) bool { return b.Item == a.Item })
		b := list[i]
		equal(t, a, Alike{b.Item, b.Category, b.Relation == "counter", "assistant", b.Reason, b.Difference, b.Quote, nil, &o.Ref})
	}
}

// A rule that an assistant makes of judgments comes with cases that tell its two
// readings apart. It is a draft only when the researcher saves it.
func TestP11_Q112_Discriminating(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,更新后慢\nb,慢\nc,更新后快\nd,别的\n"), l.define(tone())
	set := func(names ...string) coding.Excerpts {
		return coding.Excerpts{Study: jia, Dataset: dataset, Items: l.items(dataset, names...), Fields: []string{"text"}}
	}
	judgment := l.judge(dataset, definition, "a", "negative")
	w := wording(definition, Expr{All: []Expr{words("更新"), words("慢")}}, "negative")
	w.Text, w.Readings = "更新之后变慢的抱怨", &Readings{"凡是说慢的都算", "只有说到更新的才算"}
	w.Discriminating = []Discriminating{{dataset, l.items(dataset, "b")[0], "negative", None}}
	w.Origin.Judgments = []refs.Ref{judgment}
	propose := func(by refs.Actor, g coding.Excerpts, change func(*ProposalRequest)) (refs.Object, error) {
		x := w
		q := ProposalRequest{RequestID: l.next(), Tool: SuggestRule, Dataset: dataset, Definition: definition, Rule: &x}
		change(&q)
		return l.Propose(jia, by, g, q)
	}
	same := func(*ProposalRequest) {}
	was := tree(t, l.dir)
	for reason, change := range map[string]func(*ProposalRequest){
		"discriminating_missing": func(q *ProposalRequest) { q.Rule.Readings, q.Rule.Discriminating = nil, nil },
		"not_granted": func(q *ProposalRequest) {
			q.Rule.Discriminating = []Discriminating{{dataset, l.items(dataset, "d")[0], "negative", None}}
		},
		"unknown_label:fast": func(q *ProposalRequest) { q.Rule.Assign = []Assign{{Label: "fast"}} },
	} {
		_, err := propose(bot, set("a", "b"), change)
		refusedFor(t, err, reason)
	}
	_, err := propose(bot, set("b"), same) // the judgment is about an item that it did not get
	refusedFor(t, err, "not_granted")
	_, err = propose(me, set("a", "b"), same)
	is(t, err, refs.ErrIdentity)
	_, err = propose(bot, set("a", "b"), func(q *ProposalRequest) {
		q.Rule.Discriminating = []Discriminating{{dataset, l.items(dataset, "b")[0], "slow", "slow"}}
	})
	names(t, err, "discriminating")
	_, err = propose(bot, set("a", "b"), func(q *ProposalRequest) { q.Tool = "suggest_label" })
	names(t, err, "tool")
	equal(t, tree(t, l.dir), was) // not even kept

	o, err := propose(bot, set("a", "b"), same)
	must(t, err)
	if strings.Contains(string(o.Content), "更新") {
		t.Fatal("the proposal shows before it is asked for")
	}
	c, err := l.Suggested(jia, me, o.Ref)
	must(t, err)
	equal(t, []any{c.Rule.Text, c.Rule.Readings, c.Rule.Discriminating[0].IfA, c.Rule.Discriminating[0].IfB}, []any{w.Text, w.Readings, "negative", None})
	text := jsonOf(c.Rule)
	if !(strings.Index(text, `"text"`) < strings.Index(text, `"discriminating"`) && strings.Index(text, `"discriminating"`) < strings.Index(text, `"expr"`)) {
		t.Fatal("the words and the cases come first", text)
	}

	// It is no rule yet. Saved without the case, the rule still knows of it.
	l.read(func(r *Reader) error {
		ids, err := r.IDs("rule")
		equal(t, len(ids), 0)
		return err
	})
	mine := w
	mine.Discriminating, mine.Readings = nil, nil
	saved, err := l.SaveRule(jia, me, RuleRequest{Head: l.head("", 0), Wording: mine, Suggestion: &o.Ref})
	must(t, err)
	rule, err := refs.Read[Rule](saved)
	must(t, err)
	equal(t, []any{rule.Suggested, rule.MadeFrom}, []any{o.Ref, []refs.Ref{judgment, l.item(dataset, "b").Capture}})
	_, err = l.runs(l.set(definition, labelling(saved.Ref)), dataset)
	refusedFor(t, err, "not_approved")

	other, err := propose(bot, set("a", "b"), same)
	must(t, err)
	refusedFor(t, l.Review(jia, me, ReviewRequest{RequestID: l.next(), Suggestion: other.Ref}), "reason_missing")
	must(t, l.Review(jia, me, ReviewRequest{RequestID: l.next(), Suggestion: other.Ref, Reason: "两种说法都不对"}))
	names(t, l.Review(jia, me, ReviewRequest{RequestID: l.next(), Suggestion: other.Ref, Accept: l.items(dataset, "a"), Reason: "x"}), "accept")
}

// The items that a rule was made from are lost to check sets, in both directions.
func TestOriginsBurn(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,慢\nb,真慢\nc,好\n"), l.define(tone())
	judgment := l.judge(dataset, definition, "a", "slow")
	w := wording(definition, words("慢"), "slow")
	w.Origin.Judgments = []refs.Ref{judgment}
	l.rule(w)
	o, err := l.Coding.SaveSet(jia, me, coding.SetRequest{Head: l.head("", 0), Role: coding.Check, Dataset: dataset,
		Selection: coding.Selection{Time: coding.TimeRule{Rule: "none", Reason: "同期"}, RandomN: 2}})
	must(t, err)
	_, err = l.Coding.SealSet(jia, me, coding.Named{RequestID: l.next(), Set: o.Ref.ID, SetSHA256: o.Ref.SHA256})
	must(t, err)
	// The other two are in the set, and a rule that takes one of them for an
	// exception needs a word for it.
	w.Exceptions = []Exception{{Dataset: dataset, Item: l.items(dataset, "b")[0], Keep: coding.Undetermined, Reason: "看过"}}
	q := RuleRequest{Head: l.head("", 0), Wording: w}
	was := tree(t, l.dir)
	if _, err = l.SaveRule(jia, me, q); err == nil {
		t.Fatal("no question")
	}
	equal(t, tree(t, l.dir), was)
	q.AcceptBurn = true
	_, err = l.SaveRule(jia, me, q)
	must(t, err)
	l.read(func(r *Reader) error {
		g, err := r.Log(dataset)
		equal(t, g.Events[len(g.Events)-1].Type, coding.BurnedEvent)
		return err
	})
}

// So is a rule that somebody corrects because of an item. The correction names the
// item beside the rule, and the next version is made from it all the same.
func TestCorrectionBurns(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,慢工出细活\nb,真慢\nc,好\n"), l.define(tone())
	w := wording(definition, words("慢"), "slow")
	rule := l.rule(w)
	l.sealed(dataset, "a", "c")
	w.Expr = Expr{All: []Expr{words("慢"), not(words("慢工"))}}
	q := CorrectionRequest{rule, "成语", []Misused{{dataset, l.items(dataset, "a")[0]}}, RuleRequest{Head: l.head(rule.ID, 1), Wording: w}}
	was := tree(t, l.dir)
	_, err := l.Correct(jia, me, q)
	refusedFor(t, err, "check_set_independence")
	equal(t, tree(t, l.dir), was)

	q.Next.AcceptBurn = true
	o, err := l.Correct(jia, me, q)
	must(t, err)
	x, err := refs.Read[Correction](o)
	must(t, err)
	misused := l.item(dataset, "a").Capture
	l.read(func(r *Reader) error {
		v, err := load[Rule](r, "rule", x.Branch)
		equal(t, v.MadeFrom, []refs.Ref{misused})
		return err
	})
	equal(t, len(l.events(dataset, coding.BurnedEvent)), 1)
}

// An explanation has what the run found, step by step. A script can say more than its
// rule was written for, and a later step can rest on that.
func TestExplainScript(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,慢\nb,好\n"), l.define(tone())
	_, step := l.scripted(definition, func(x inputLine) coding.Labels {
		if *x.Text == "好" {
			return coding.Labels{}
		}
		return claims(x, "slow", "crash")
	}, Assign{Label: "slow"})
	ruleset := l.set(definition, step, l.gives(definition, Expr{Label: "crash"}, "negative"), drops(words("好")), l.gives(definition, words("好"), "positive"))
	q := asks(ruleset, dataset)
	q.Jobs = l.tries(ruleset, dataset)
	l.approves(q)
	_, err := l.Run(jia, me, RunRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: dataset, Jobs: q.Jobs})
	must(t, err)
	explain := func(name string) []Reasoning {
		x, err := l.Explain(jia, me, dataset, l.items(dataset, name)[0])
		must(t, err)
		return x.Runs[0].Rules
	}
	a := explain("a")
	equal(t, []any{len(a), a[0].Hit, a[0].Labels.IDs(), a[0].Clauses}, []any{3, true, []string{"crash", "slow"}, []Clause{}})
	equal(t, []any{a[1].Hit, a[1].Labels.IDs(), a[1].Clauses[0].Is}, []any{true, []string{"negative"}, Yes})
	equal(t, []any{a[2].Reached, a[2].Hit, a[2].Clauses[0].Is}, []any{true, false, No})
	// Nobody can say of an item without a label that it has none, so it left before
	// the last rule, which would have hit it.
	b := explain("b")
	equal(t, []any{b[0].Hit, b[0].Clauses, b[1].Clauses[0].Is, b[1].Clauses[0].Missing}, []any{false, []Clause{}, Unknown, []string{"label"}})
	equal(t, []any{b[2].Reached, b[2].Hit, b[2].Clauses}, []any{false, false, []Clause{}})
}
