package manuscript

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const plainLine = "快覆提升溫暖。"

// adopted puts a claim with its own scope into the library.
func (l *lab) adopted(id string, scope library.Scope, passages ...refs.Ref) refs.Ref {
	l.t.Helper()
	cited := []library.Cited{}
	for _, p := range passages {
		cited = append(cited, library.Cited{Ref: p, Role: "support"})
	}
	draft, err := l.Library.AddClaim(home, me, library.ClaimRequest{Head: l.head(id, 0), Statement: library.Statement{Text: "x", Relation: "association", Scope: scope, Strength: "moderate", Measurable: "pending", Passages: cited}})
	must(l.t, err)
	o, err := l.Library.AdoptClaim(home, me, library.AdoptRequest{Head: l.head(id, draft.Ref.Version), Reason: "合成"})
	must(l.t, err)
	return o.Ref
}

// A claim of the library shows no more people and no more years than it says.
func TestScopeOfALibraryClaim(t *testing.T) {
	l := newLab(t)
	l.write(plainLine + "\n")
	_, passage, _ := l.source("s", "published")
	ref := l.adopted("scoped", library.Scope{Population: "east", Time: "2024", Design: "survey"}, passage)
	for _, x := range []struct {
		says Wording
		want string
	}{
		{Wording{Population: "all", Window: "2025"}, OutOfScope},
		{Wording{Population: "east", Window: "2025"}, OutOfScope},
		{Wording{Population: "all", Window: "2024"}, OutOfScope},
		{Wording{Population: "east", Window: "2024"}, Supported},
	} {
		e := Support{Ref: ref, Parts: library.Parts{Passages: []int{0}}, Aspect: "literature", Relation: Supports, Reviewed: true, Primary: true, Shows: Wording{Population: x.says.Population, Window: x.says.Window}}
		a := says("0", plainLine, plainLine, e)
		a.Wording = x.says
		l.claim("c", plainLine, a)
		equal(t, l.assess().states(0)[0], x.want)
	}
}

// Two findings each hold for some people. Without one of them only the words for
// its people have to go, and what speaks of something else supports nothing.
func TestNarrowedToThePeopleThatAreLost(t *testing.T) {
	l := newLab(t)
	line := "年輕人和年長者都更願意回覆。"
	l.write(line + "\n")
	who := func(name string) func(*Support) {
		return func(e *Support) { e.Relation, e.Shows.Population = PartlySupports, name }
	}
	a := says("0", line, line, l.of("a", who("young")), l.of("c", who("old")), l.of("e", nil))
	a.Wording, a.Marks = Wording{Population: "young and old"}, map[string]Span{"population": {0, 7}}
	l.claim("c", line, a)
	equal(t, l.assess().Narrow, []Narrowed{})
	got := l.assess(l.lit["a"])
	equal(t, got.states(0), []string{Partial})
	equal(t, len(got.Narrow), 1)
	n := got.Narrow[0]
	equal(t, []any{n.Span, n.Text, n.Remaining}, []any{Span{0, 7}, "年輕人和年長者", []refs.Ref{l.lit["c"]}})
	// Without the one that says nothing about it no word has to change.
	equal(t, l.assess(l.lit["e"]).Narrow, []Narrowed{})
}

func (l *lab) thaw(state string) error {
	l.t.Helper()
	_, err := l.Unfreeze(home, me, ThawRequest{Head: l.head("c", l.desked().claims[0].Ref.Version), Paper: l.paper, Thaw: Thaw{"0", state, "看过"}})
	return err
}

func (l *lab) first() Judged {
	l.t.Helper()
	return l.assess().Claims[0].Assertions[0]
}

// A decision ends with the state that it was made on, also when another state
// comes that looks the same.
func TestThawDoesNotComeBack(t *testing.T) {
	l := newLab(t)
	l.write(plainLine + "\n")
	both := func() Judged { return l.judge(l.of("a", nil), l.of("d", nil)) }
	thawed := func() {
		t.Helper()
		must(t, l.thaw(l.first().StateSHA256))
		equal(t, l.first().Frozen, nil)
	}
	frozen := func() {
		t.Helper()
		equal(t, l.first().Frozen, []string{Conflict})
	}
	both()
	thawed()
	// Saved again as it is, it stays decided.
	equal(t, both().Frozen, nil)
	equal(t, l.judge(l.of("a", nil)).State, Supported)
	both()
	frozen()
	// The library withdrew a source, and took that back.
	thawed()
	src := l.behindClaim("d")
	l.retract(src)
	equal(t, l.first().State, Supported)
	_, err := l.Library.SetStatus(home, me, library.StatusRequest{RequestID: l.head("", 0).RequestID, ID: src.ID, Target: &src, Status: library.Active, Reason: "合成", Affected: library.Affected{All: true}})
	must(t, err)
	_, err = l.Library.Settle(home, me, library.ReviewRequest{RequestID: l.head("", 0).RequestID, Target: l.lit["d"], BaseSeq: 1, Settles: []int{1}, State: library.Kept, Keep: library.Parts{Passages: []int{0}}, Reason: "重读原文"})
	must(t, err)
	frozen()
	// The sentence was reworded, and then worded as before.
	thawed()
	x := l.open(l.doc)
	other := "快覆令人溫暖。"
	y := l.write(other+"\n", Tie{x.Structure.idOf(t, plainLine), other})
	l.write(plainLine+"\n", Tie{y.Structure.idOf(t, other), plainLine})
	frozen()
	// Marks on other words change nothing.
	l.write(plainLine + "\n\n系数为 0.215。\n")
	l.claim("c", plainLine, says("0", plainLine, "快覆提升溫暖", l.of("a", nil), l.of("d", nil)))
	thawed()
	value := Formula{Loc: new(at("new", "speed", "estimate"))}
	l.mark(Marks{Numbers: []Binding{{ID: "n", Anchor: l.words("系数为 0.215。", "0.215"), Value: value}}})
	equal(t, l.first().Frozen, nil)
}

// behindClaim gives the source of a claim that the lab made.
func (l *lab) behindClaim(id string) refs.Ref {
	l.t.Helper()
	all, err := l.closure(l.lit[id])
	must(l.t, err)
	return all[slices.IndexFunc(all, func(r refs.Ref) bool { return r.Kind == "source" })]
}

// A number in the words was bound, set free and bound again.
func TestThawEndsWithItsMarks(t *testing.T) {
	l := newLab(t)
	line := "快覆提升溫暖，系数为 0.215。"
	l.write(line + "\n")
	l.claim("c", line, says("0", line, line, l.of("a", nil), l.of("d", nil)))
	marks := Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(line, "0.215"), Value: Formula{Loc: new(at("new", "speed", "estimate"))}}}}
	l.mark(marks)
	must(t, l.thaw(l.first().StateSHA256))
	equal(t, l.first().Frozen, nil)
	l.mark(Marks{})
	equal(t, l.first().Frozen, []string{Conflict})
	l.mark(marks)
	equal(t, l.first().Frozen, []string{Conflict})
}

// Nobody can decide that a guess was there before the data.
func TestThawLeavesALateHypothesis(t *testing.T) {
	l := newLab(t)
	l.write(plainLine + "\n")
	l.past["h"] = past(t, nil)
	save := func(e ...Support) {
		a := says("0", plainLine, plainLine, e...)
		a.Hypothesis, a.Role = &l.past["h"].Versions[0].Ref, Confirmatory
		l.claim("c", plainLine, a)
	}
	save(l.of("a", nil))
	equal(t, l.first().Frozen, nil)
	save(l.of("a", nil), l.of("d", nil))
	p := l.past["h"]
	p.Available = &script(t).Review.Dates[0]
	l.past["h"] = p
	equal(t, l.first().Frozen, []string{Conflict, PostHoc})
	must(t, l.thaw(l.first().StateSHA256))
	equal(t, l.first().Frozen, []string{PostHoc})
	refused(t, l.thaw(l.first().StateSHA256), PostHoc)
	equal(t, l.holds(plainLine), []string{PostHoc})
}

// The same words in another place are not the finding that was deleted.
func TestTwinOfADeletedCounterevidence(t *testing.T) {
	l := newLab(t)
	twin, between := "唯一反證是另一組的反向訪談。", "中间的一段话。"
	text := func(parts ...string) string { return strings.Join(parts, "\n\n") + "\n" }
	x := l.write(text(plainLine, twin, between, twin))
	second := x.Paragraphs[len(x.Paragraphs)-1].Sentences[0].ID
	l.claim("c", plainLine, says("0", plainLine, plainLine, Support{Ref: x.ofSentence(second), Aspect: "inference", Relation: Contradicts, Reviewed: true}))
	equal(t, len(l.assess().Tombstones), 0)
	l.write(text(plainLine, twin, between))
	equal(t, len(l.assess().Tombstones), 1)
	equal(t, l.first().Frozen, []string{CounterRemoved})
	l.write(text(plainLine, twin, between, twin))
	equal(t, len(l.assess().Tombstones), 0)
	l.write(text(plainLine, twin, between))
	equal(t, len(l.assess().Tombstones), 1)
	// Words that were added while it still stood in another form are no return.
	m := newLab(t)
	other := "另一組的訪談方向相反。"
	x = m.write(text(plainLine, twin))
	m.claim("c", plainLine, says("0", plainLine, plainLine, Support{Ref: x.ofSentence(x.Structure.idOf(t, twin)), Aspect: "inference", Relation: Contradicts, Reviewed: true}))
	y := m.write(text(plainLine, other), Tie{x.Structure.idOf(t, twin), other})
	m.write(text(plainLine, other, between, twin), Tie{y.Structure.idOf(t, other), other})
	equal(t, len(m.assess().Tombstones), 0)
	m.write(text(plainLine, between, twin))
	equal(t, len(m.assess().Tombstones), 1)
}

// split writes the scripted sentence with evidence for each of its two parts, and
// then the version that divides it and turns the parts round.
func (l *lab) split() (head, tail string, x *text) {
	l.t.Helper()
	old, now, _ := plan(l.t, "split")
	l.write(old[0] + "\n\n" + old[1] + "\n")
	r := []rune(old[0])
	head, tail = string(r[:68]), string(r[68:80])
	l.claim("c", old[0], says("0", old[0], head, l.of("a", nil), l.of("d", nil)), says("1", old[0], tail, l.of("b", nil)))
	return head, tail, l.write(strings.Join(now, "\n\n") + "\n")
}

func TestDividedSentenceKeepsItsEvidenceApart(t *testing.T) {
	l := newLab(t)
	head, tail, x := l.split()
	of := func(ref refs.Ref) string { return x.said(ref.ID[len("paper/body#"):]) }
	for id, words := range map[string]string{"a": head, "b": tail} {
		uses, err := l.Uses(home, []refs.Ref{l.lit[id]})
		must(t, err)
		equal(t, len(uses), 1)
		equal(t, []bool{strings.Contains(of(uses[0].User), head), strings.Contains(of(uses[0].User), tail)}, []bool{words == head, words == tail})
		n := l.assess(l.lit[id]).Narrow
		equal(t, len(n), 1)
		equal(t, []any{of(n[0].Sentence) == of(uses[0].User), n[0].Text, n[0].State}, []any{true, words, Pending})
	}
	// Only the part with the conflict is held by it.
	for _, z := range x.spots() {
		s := x.Document.at(z)
		held, err := l.Holds(home, x.ofSentence(s.ID))
		must(t, err)
		want := []string{}
		if strings.Contains(z.text, head) {
			want = []string{"anchor_pending", Conflict}
		} else if strings.Contains(z.text, tail) {
			want = []string{"anchor_pending"}
		}
		equal(t, held, want)
	}
}

func TestMergedSentencesKeepTheirNumbersApart(t *testing.T) {
	l := newLab(t)
	a, b := "甲组这里的系数为 0.215，样本很小，", "乙组那里的系数为 0.215，样本很大。"
	l.write(a + "\n\n" + b + "\n")
	l.runs["old"] = report("speed", "0.215", "0.04", 3)
	bind := func(id, sentence, run string) Binding {
		return Binding{ID: id, Anchor: l.words(sentence, "0.215"), Value: Formula{Loc: new(at(run, "speed", "estimate"))}}
	}
	l.mark(Marks{Numbers: []Binding{bind("a", a, "new"), bind("b", b, "old")}})
	l.write(a + b + "\n")
	got := l.report().Numbers
	equal(t, len(got), 2)
	for i, want := range []string{"a", "b"} {
		equal(t, []any{got[i].Binding, got[i].State, got[i].Pending}, []any{want, Agrees, true})
	}
}

func TestChainGoesToTheRunOfTheCell(t *testing.T) {
	l := newLab(t)
	line := "系数为 0.215，两組人裡都看得到。"
	x := l.write(line + "\n")
	ref := l.compared("comparison-0.0001.json")
	for _, id := range []string{"A1", "A3"} {
		l.runs[id] = report("speed", "0.215", "0.04", 4)
		l.runs[id].Report.Sample = id
	}
	for column, want := range map[string]string{"C": "A3", "A": "A1"} {
		l.claim("c", line, says("0", line, line, measured(cell(ref, "cells", column, "estimate"), Supports)))
		links, err := l.Chain(home, x.ofSentence("s2"), "sample")
		must(t, err)
		equal(t, links[len(links)-1].Label, want)
	}
}

func TestChainGoesToThePassageThatWasUsed(t *testing.T) {
	l := newLab(t)
	x := l.write(plainLine + "\n")
	unused, p1, _ := l.source("p1", "published")
	used, p2, _ := l.source("p2", "published")
	e := Support{Ref: l.adopted("both", library.Scope{Design: "survey"}, p1, p2), Parts: library.Parts{Passages: []int{1}}, Aspect: "literature", Relation: Supports, Reviewed: true, Primary: true}
	l.claim("c", plainLine, says("0", plainLine, plainLine, e))
	equal(t, l.assess(unused).states(0), []string{Supported})
	equal(t, l.assess(used).states(0), []string{Missing})
	chain := func() []Link {
		links, err := l.Chain(home, x.ofSentence("s2"), "source")
		must(t, err)
		return links
	}
	links := chain()
	equal(t, []refs.Ref{links[2].Ref, links[3].Ref}, []refs.Ref{p2, used})
	// Evidence that is not looked at, or speaks of something else, leads nowhere,
	// and neither does what fell away.
	for _, change := range []func(*Support){func(e *Support) { e.Reviewed = false }, func(e *Support) { e.Relation = DoesNotAddress }} {
		other := e
		change(&other)
		l.claim("c", plainLine, says("0", plainLine, plainLine, other))
		equal(t, chain(), []Link{})
	}
	l.claim("c", plainLine, says("0", plainLine, plainLine, e))
	l.retract(used)
	equal(t, chain(), []Link{})
}

// Only evidence for the words that were turned round fills the gap.
func TestReversalNeedsEvidenceForItsWords(t *testing.T) {
	l := newLab(t)
	first := "合成研究的回覆速度和意願正相關，這在兩組人裡都看得到。"
	second := strings.Replace(first, "正相關", "負相關", 1)
	l.write(first + "\n")
	l.write(second + "\n")
	gap := func() bool {
		r, err := l.Reversals(home, l.paper, "body")
		must(t, err)
		equal(t, len(r), 1)
		return r[0].Gap
	}
	l.claim("c", second, says("0", second, "兩組人", l.of("a", nil)))
	equal(t, gap(), true)
	l.claim("c", second, says("0", second, "回覆速度和意願負相關", l.of("a", nil)))
	equal(t, gap(), false)
	l.claim("c", second, says("0", second, "兩組人"))
	// The talk has a sentence of the same name.
	o, err := l.Import(home, me, ImportRequest{Head: l.head("talk", 0), Paper: l.paper, Format: Markdown, Data: []byte("一句。\n\n" + second + "\n")})
	must(t, err)
	talk := l.open(o.Ref)
	id := talk.Structure.idOf(t, second)
	_, err = l.SaveClaim(home, me, ClaimRequest{Head: l.head("t", 0), Paper: l.paper, Anchor: talk.whole(id), Assertions: []Assertion{says("0", second, second, l.of("a", nil))}})
	must(t, err)
	equal(t, gap(), true)
}

func (l *lab) settles(id string, base int, claim refs.Ref, r ResultLoc) {
	l.t.Helper()
	_, err := l.Answer(home, me, AnswerRequest{Head: l.head(id, base), Paper: l.paper, State: Settled, Claim: &claim, Assertion: "0", Result: &r})
	must(l.t, err)
}

func mentionOf(o refs.Object) string { return o.Ref.ID[len("paper/"):] }

// An answer holds for the results that were asked about, in any order.
func TestNewResultAsksAgain(t *testing.T) {
	l := newLab(t)
	q := l.mentions()
	q.Results = append(q.Results, at("old", "speed", "se"))
	l.settles(mentionOf(l.scan(q)[0]), 1, l.desked().claims[0].Ref, q.Results[0])
	equal(t, len(l.search(q).Candidates), 0)
	slices.Reverse(q.Results)
	equal(t, len(l.search(q).Candidates), 0)
	q.Results = append(q.Results, at("new", "speed", "estimate"))
	equal(t, len(l.search(q).Candidates), 1)
	equal(t, len(l.scan(q)), 1)
	equal(t, len(l.scan(q)), 0)
}

func TestAnswerIsForTheWordsThatWereSeen(t *testing.T) {
	l := newLab(t)
	q := l.mentions()
	first := script(t).Evidence.Mentions[0].Text
	id, claim := mentionOf(l.scan(q)[0]), l.desked().claims[0].Ref
	l.settles(id, 1, claim, q.Results[0])
	all := func() []Asked {
		open, err := l.Open(home, l.paper, "")
		must(t, err)
		return open
	}
	equal(t, all()[0].Bound.Result, q.Results[0])
	x := l.open(l.doc)
	changed := "回覆越快，意願越高，這點已多次出現。"
	y := l.write(changed+"\n", Tie{x.Structure.idOf(t, first), changed})
	equal(t, []any{all()[0].State, all()[0].Bound}, []any{Unresolved, nil})
	equal(t, len(l.search(q).Bound), 0)
	answer := func(base int, s *refs.Ref) error {
		_, err := l.Answer(home, me, AnswerRequest{Head: l.head(id, base), Paper: l.paper, State: Dismissed, Reason: "说的是另一件事", Sentence: s})
		return err
	}
	seen := y.ofSentence(y.Structure.idOf(t, changed))
	refused(t, answer(2, nil), "text_changed")
	for _, change := range []func(*refs.Ref){func(r *refs.Ref) { r.ID = "paper/body#s99" }, func(r *refs.Ref) { r.SHA256 = strings.Repeat("0", 64) }, func(r *refs.Ref) { r.Study = south }} {
		other := seen
		change(&other)
		refused(t, answer(2, &other), "text_changed")
	}
	must(t, answer(2, &seen))
	equal(t, l.holds(changed), []string{})
	// Words that changed while somebody answered need another look.
	l.write(first+"\n", Tie{y.Structure.idOf(t, changed), first})
	refused(t, answer(3, &seen), "text_changed")
	equal(t, l.holds(first), []string{"mention_unresolved"})
}

// The answer about one half of a sentence leaves the other half open.
func TestAnswerForOneHalf(t *testing.T) {
	l := newLab(t)
	a, b := "甲组这里的回覆越快意願就越高，", "乙组那里的回覆越快意願也越高。"
	l.write(a + b + "\n")
	q := Query{Results: []ResultLoc{at("old", "speed", "estimate")}, Names: []string{"回覆"}, Direction: up}
	id := mentionOf(l.scan(q)[0])
	x := l.write(b + "\n\n" + a + "\n")
	equal(t, []any{l.holds(a), l.holds(b)}, []any{[]string{"mention_unresolved"}, []string{"mention_unresolved"}})
	open, err := l.Open(home, l.paper, "")
	must(t, err)
	equal(t, len(open[0].Now), 2)
	half := x.ofSentence(x.Structure.idOf(t, a))
	ask := AnswerRequest{Head: l.head(id, 1), Paper: l.paper, State: Dismissed, Reason: "说的是另一件事", Sentence: &half}
	o, err := l.Answer(home, me, ask)
	must(t, err)
	equal(t, []any{l.holds(a), l.holds(b)}, []any{[]string{}, []string{"mention_unresolved"}})
	// The same request again, after the sentence was deleted, is the same answer.
	l.write("别的一句话。\n")
	again, err := l.Answer(home, me, ask)
	must(t, err)
	equal(t, again.Ref, o.Ref)
}

func TestTwoScansAtOnce(t *testing.T) {
	l := newLab(t)
	q := l.mentions()
	var wait sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, errs[i] = l.Scan(home, me, ScanRequest{RequestID: "scan-" + string(rune('a'+i)), Paper: l.paper, Query: q})
		}()
	}
	wait.Wait()
	for _, err := range errs {
		must(t, err)
	}
	equal(t, len(l.desked().mentions), 1)
}

func TestAnotherPictureNeedsAnotherLook(t *testing.T) {
	l := newLab(t)
	l.write("正文一句話。\n\n![](screenshot.png)\n")
	r := at("old", "speed", "estimate")
	figure := l.open(l.doc).Figures[0].ID
	l.mark(Marks{Margins: []Margin{{ID: "m", Anchor: Anchor{Document: l.doc, Figure: figure}, Result: &r}}})
	bound := func() []string {
		m := l.search(Query{Results: []ResultLoc{r}})
		return []string{m.Bound[0].Figure, m.Bound[0].State, strings.Repeat("x", len(m.Unsearched))}
	}
	equal(t, bound(), []string{figure, Confirmed, ""})
	l.write("正文另一句話。\n\n![](screenshot.png)\n")
	equal(t, bound(), []string{figure, Confirmed, ""})
	l.write("正文另一句話。\n\n![](other.png)\n")
	equal(t, bound(), []string{figure, Pending, "x"})
	// Without the name of a file nobody knows which picture stands there.
	m := newLab(t)
	for i := range 2 {
		q := m.asksImport(i, `正文一句話。\begin{figure}\caption{趨勢。}\end{figure}`)
		q.Format = Latex
		o, err := m.Import(home, me, q)
		must(t, err)
		if i == 0 {
			m.doc = o.Ref
			m.mark(Marks{Margins: []Margin{{ID: "m", Anchor: Anchor{Document: m.doc, Figure: m.open(m.doc).Figures[0].ID}, Result: &r}}})
		}
		equal(t, m.search(Query{Results: []ResultLoc{r}}).Bound[0].State, []string{Confirmed, Pending}[i])
	}
}

// A margin that names a claim speaks of the results of that claim.
func TestMarginWithAClaim(t *testing.T) {
	l := newLab(t)
	a, b := "回覆越快意願越高", "旁邊的另一句話。"
	x := l.write(a + "\n\n" + b + "\n")
	r := at("old", "speed", "estimate")
	c := l.claim("c", a, says("0", a, a, measured(r, Supports)))
	here := x.ofSentence(x.Structure.idOf(t, b))
	found := func() []bool {
		uses, err := l.Uses(home, []refs.Ref{r.Ref})
		must(t, err)
		return []bool{slices.ContainsFunc(l.search(Query{Results: []ResultLoc{r}}).Bound, func(p BoundPlace) bool { return p.Sentence == here }),
			slices.ContainsFunc(uses, func(u library.Use) bool { return u.User == here })}
	}
	l.mark(Marks{Margins: []Margin{{ID: "m", Anchor: l.words(b, b), Text: "备注"}}})
	equal(t, found(), []bool{false, false})
	l.mark(Marks{Margins: []Margin{{ID: "m", Anchor: l.words(b, b), Claim: &c}}})
	equal(t, found(), []bool{true, true})
}

func TestThawEndsWithEveryTurn(t *testing.T) {
	l := newLab(t)
	against, between := "唯一反證是另一組的反向訪談。", "中间的一段话。"
	text := func(parts ...string) string { return strings.Join(parts, "\n\n") + "\n" }
	x := l.write(text(plainLine, between, against))
	l.claim("c", plainLine, says("0", plainLine, plainLine, Support{Ref: x.ofSentence(x.Structure.idOf(t, against)), Aspect: "inference", Relation: Contradicts, Reviewed: true}))
	l.write(text(plainLine, between))
	was := l.first().StateSHA256
	must(t, l.thaw(was))
	equal(t, l.first().Frozen, nil)
	l.write(text(plainLine, between, "無關的新段落。"))
	equal(t, l.first().Frozen, nil)
	l.write(text(plainLine, between, against))
	l.write(text(plainLine, between))
	equal(t, l.first().Frozen, []string{CounterRemoved})
	refused(t, l.thaw(was), "state_changed")
	// The result of the claim became another one, and then the first again.
	m := newLab(t)
	m.write(plainLine + "\n")
	save := func(run string) {
		q := m.asks("c", plainLine, says("0", plainLine, plainLine, m.of("a", nil), m.of("d", nil)))
		q.Result = new(at(run, "speed", "estimate"))
		_, err := m.SaveClaim(home, me, q)
		must(t, err)
	}
	save("new")
	must(t, m.thaw(m.first().StateSHA256))
	save("new")
	equal(t, m.first().Frozen, nil)
	save("old")
	save("new")
	equal(t, m.first().Frozen, []string{Conflict})
}

func TestHiddenEvidenceMovesNowhere(t *testing.T) {
	line := "甲組升高，乙組升高，其後的差距仍然存在。"
	second := func(l *lab, q *ClaimRequest) {
		q.Assertions[0].Span = Span{7, 9}
	}
	for name, x := range map[string]struct {
		next   string
		change func(*lab, *ClaimRequest)
		ok     bool
	}{
		"same":        {line, func(*lab, *ClaimRequest) {}, true},
		"moved":       {"前面多了一段。\n\n" + line, func(*lab, *ClaimRequest) {}, true},
		"other place": {line, second, false},
		"wider": {line, func(l *lab, q *ClaimRequest) {
			q.Assertions[0] = says("0", line, "甲組升高", q.Assertions[0].Evidence...)
		}, false},
		"rewritten": {strings.Replace(line, "仍然", "還是", 1), func(l *lab, q *ClaimRequest) {}, false},
		"divided":   {"甲組升高，乙組升高，\n\n其後的差距仍然存在。", func(l *lab, q *ClaimRequest) {}, false},
	} {
		for _, hide := range []string{"revoked", "blinded"} {
			l := newLab(t)
			l.write(line + "\n")
			e := measured(at("new", "speed", "estimate"), Supports)
			l.claim("c", line, says("0", line, "升高", e))
			y := l.write(x.next + "\n")
			map[string]map[refs.Ref]bool{"revoked": l.revoked, "blinded": l.blinded}[hide][e.Ref] = true
			now := ""
			for _, z := range y.spots() {
				if strings.HasPrefix(z.text, "甲組") {
					now = z.text
				}
			}
			q := l.asks("c", now, says("0", now, "升高", e))
			x.change(l, &q)
			if _, err := l.SaveClaim(home, me, q); (err == nil) != x.ok {
				t.Error(name, hide, err)
			}
		}
	}
	// The result of a claim stays only with the very words that it was given to.
	for sentence, ok := range map[string]bool{line: true, strings.Replace(line, "仍然", "還是", 1): false} {
		l := newLab(t)
		l.write(line + "\n")
		q := l.asks("c", line, says("0", line, "甲組升高"))
		q.Result = new(at("new", "speed", "estimate"))
		_, err := l.SaveClaim(home, me, q)
		must(t, err)
		l.write(sentence + "\n")
		l.revoked[q.Result.Ref] = true
		r := l.asks("c", sentence, says("0", sentence, "甲組升高"))
		r.Result = q.Result
		if _, err = l.SaveClaim(home, me, r); (err == nil) != ok {
			t.Error(sentence, err)
		}
	}
}

// The result of a claim with one assertion is for the words of that assertion.
func TestResultStaysWithItsAssertion(t *testing.T) {
	line := "甲組升高，乙組升高，其後的差距仍然存在。"
	part := func(from int) Assertion {
		return Assertion{ID: "0", Span: Span{from, from + 2}, Text: "升高", Kind: "effect"}
	}
	for name, x := range map[string]struct {
		was, now []Assertion
		ok       bool
	}{
		"same": {[]Assertion{part(2)}, []Assertion{part(2)}, true}, "other place": {[]Assertion{part(2)}, []Assertion{part(7)}, false},
		"now of nobody":  {[]Assertion{part(2)}, []Assertion{part(2), says("1", line, "差距")}, false},
		"now of one":     {[]Assertion{part(2), says("1", line, "差距")}, []Assertion{part(2)}, false},
		"still nobody's": {[]Assertion{part(2), says("1", line, "差距")}, []Assertion{part(7), says("1", line, "差距")}, true},
	} {
		for _, hide := range []string{"revoked", "blinded"} {
			l := newLab(t)
			l.write(line + "\n")
			save := func(list []Assertion) error {
				q := l.asks("c", line, list...)
				q.Result = new(at("new", "speed", "estimate"))
				_, err := l.SaveClaim(home, me, q)
				return err
			}
			must(t, save(x.was))
			l.write("前面多了一段。\n\n" + line + "\n")
			map[string]map[refs.Ref]bool{"revoked": l.revoked, "blinded": l.blinded}[hide][runRef("new")] = true
			if err := save(x.now); (err == nil) != x.ok {
				t.Error(name, hide, err)
			}
		}
	}
}
