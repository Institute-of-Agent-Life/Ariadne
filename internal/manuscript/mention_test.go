package manuscript

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

// paper writes the scripted mentions, one paragraph each, and ties six of them
// to the estimate of a run.
func (l *lab) mentions() Query {
	l.t.Helper()
	s := script(l.t).Evidence
	lines := []string{}
	for _, m := range s.Mentions {
		lines = append(lines, m.Text)
	}
	l.write(strings.Join(lines, "\n\n") + "\n")
	old, marks := at("old", "speed", "estimate"), Marks{}
	for i, m := range s.Mentions {
		switch {
		case m.Result == nil:
		case strings.Contains(m.Text, "%"):
			marks.Numbers = append(marks.Numbers, Binding{ID: "n" + string(rune('0'+i)), Anchor: l.words(m.Text, "20%"), Value: Formula{Loc: &old}, Unit: Fraction})
		default:
			l.claim("c", m.Text, says("0", m.Text, m.Text, measured(old, Supports)))
		}
	}
	l.mark(marks)
	return Query{Results: []ResultLoc{old}, Names: []string{s.Variable}, Direction: up}
}

func (l *lab) search(q Query) *Mentions {
	l.t.Helper()
	m, err := l.Mentions(home, l.paper, q)
	must(l.t, err)
	return m
}

func (l *lab) scan(q Query) []refs.Object {
	l.t.Helper()
	l.calls++
	o, err := l.Scan(home, me, ScanRequest{RequestID: l.head("", 0).RequestID, Paper: l.paper, Query: q})
	must(l.t, err)
	return o
}

func (l *lab) holds(sentence string) []string {
	l.t.Helper()
	x := l.open(l.doc)
	out, err := l.Holds(home, x.ofSentence(x.Structure.idOf(l.t, sentence)))
	must(l.t, err)
	return out
}

func TestP13_V285(t *testing.T) {
	s := script(t)
	want := s.Expected.V285
	l := newLab(t)
	q := l.mentions()
	m := l.search(q)
	equal(t, len(m.Bound), want.Bound)
	equal(t, len(m.Candidates), len(want.Unresolved))
	c := m.Candidates[0]
	equal(t, []string{c.Text, c.Confidence}, []string{s.Evidence.Mentions[want.Unresolved[0]].Text, lowConfidence})
	equal(t, c.Words, []Word{{"name", Span{0, 2}, "回覆"}, {up, Span{6, 8}, "越高"}})
	// The two that state no number are found as well as the five that do.
	for _, i := range want.No_Numbers {
		equal(t, len(numbers(s.Evidence.Mentions[i].Text)), 0)
	}
	// Nothing is bound by its words alone, and the sentence waits for an answer.
	equal(t, l.holds(c.Text), []string{})
	asked := l.scan(q)
	equal(t, len(asked), 1)
	equal(t, slices.Contains(l.holds(c.Text), "mention_unresolved"), want.Suspended)
	equal(t, len(l.search(q).Bound), want.Bound)
	equal(t, l.scan(q), []refs.Object{})
	// An eighth place shows up beside the seven.
	lines := []string{"摘要也說回覆提高意願"}
	for _, x := range s.Evidence.Mentions {
		lines = append(lines, x.Text)
	}
	l.write(strings.Join(lines, "\n\n") + "\n")
	m = l.search(q)
	equal(t, []int{len(m.Bound), len(m.Candidates)}, []int{want.Bound, 2})
	l.write("```\n回覆越快意願越高\n```\n")
	equal(t, l.search(q).Candidates, []Candidate{})
}

func TestP13_Q1172(t *testing.T) {
	l := newLab(t)
	q := l.mentions()
	first := script(t).Evidence.Mentions[0].Text
	asked := l.scan(q)[0].Ref
	claim := l.desked().claims[0].Ref
	_, err := l.Answer(home, me, AnswerRequest{Head: l.head(asked.ID[len("paper/"):], 1), Paper: l.paper, State: Settled, Claim: &claim, Assertion: "0", Result: &q.Results[0]})
	must(t, err)
	m := l.search(q)
	equal(t, []int{len(m.Bound), len(m.Candidates)}, []int{7, 0})
	equal(t, l.holds(first), []string{})
	// Other words need another answer. The sentence keeps its question.
	l.write(first + "，但仍需核對原始記錄。\n")
	equal(t, l.holds(first+"，但仍需核對原始記錄。"), []string{})
}

func TestAnsweredMentions(t *testing.T) {
	l := newLab(t)
	q := l.mentions()
	first := script(t).Evidence.Mentions[0].Text
	id := l.scan(q)[0].Ref.ID[len("paper/"):]
	claim := l.desked().claims[0].Ref
	answer := func(base int, a AnswerRequest) error {
		a.Head, a.Paper = l.head(id, base), l.paper
		_, err := l.Answer(home, me, a)
		return err
	}
	is(t, answer(1, AnswerRequest{State: Dismissed}), refs.ErrInvalid)
	is(t, answer(1, AnswerRequest{State: "done"}), refs.ErrInvalid)
	is(t, answer(1, AnswerRequest{State: Settled}), refs.ErrInvalid)
	is(t, answer(1, AnswerRequest{State: Settled, Claim: &claim, Assertion: "9", Result: &q.Results[0]}), refs.ErrInvalid)
	lost := at("lost", "speed", "estimate")
	is(t, answer(1, AnswerRequest{State: Settled, Claim: &claim, Assertion: "0", Result: &lost}), refs.ErrNotFound)
	must(t, answer(1, AnswerRequest{State: Dismissed, Reason: "说的是另一件事"}))
	equal(t, l.holds(first), []string{})
	open, err := l.Open(home, l.paper, Unresolved)
	must(t, err)
	equal(t, len(open), 0)
	// It is dismissed for these words only.
	text := func(s string) string {
		return strings.Replace(strings.Join([]string{first, "回覆與意願相關"}, "\n\n")+"\n", first, s, 1)
	}
	l.write(text("回覆越快，意願越高，這點已多次出現。"), Tie{l.open(l.doc).Structure.idOf(t, first), "回覆越快，意願越高，這點已多次出現。"})
	equal(t, l.holds("回覆越快，意願越高，這點已多次出現。"), []string{"mention_unresolved"})
	refused(t, answer(2, AnswerRequest{State: Dismissed, Reason: "说的是另一件事"}), "text_changed")
	open, err = l.Open(home, l.paper, Unresolved)
	must(t, err)
	equal(t, []any{len(open[0].Now), open[0].Reason}, []any{1, ""})
	must(t, answer(2, AnswerRequest{State: Dismissed, Reason: "说的是另一件事", Sentence: &open[0].Now[0]}))
	must(t, answer(3, AnswerRequest{State: Unresolved}))
	equal(t, l.holds("回覆越快，意願越高，這點已多次出現。"), []string{"mention_unresolved"})
	// With the sentence the question goes too.
	l.write("回覆與意願相關\n")
	refused(t, answer(4, AnswerRequest{State: Unresolved}), "sentence_deleted")
	open, err = l.Open(home, l.paper, "")
	must(t, err)
	equal(t, len(open), 0)
}

func TestHiddenResultOfAMention(t *testing.T) {
	l := newLab(t)
	q := l.mentions()
	id := l.scan(q)[0].Ref.ID[len("paper/"):]
	claim := l.desked().claims[0].Ref
	_, err := l.Answer(home, me, AnswerRequest{Head: l.head(id, 1), Paper: l.paper, State: Settled, Claim: &claim, Assertion: "0", Result: new(at("new", "speed", "estimate"))})
	must(t, err)
	get := func() Mention {
		all, err := l.Open(home, l.paper, "")
		must(t, err)
		equal(t, len(all), 1)
		return all[0].Mention
	}
	equal(t, get().Bound.Result, at("new", "speed", "estimate"))
	for _, run := range []string{"old", "new"} { // the one that was asked for, and the one that was bound
		l.revoked = map[refs.Ref]bool{runRef(run): true}
		got := get()
		equal(t, []any{got.Reason, got.Bound, got.Candidates, got.Words}, []any{revokedText, nil, nil, nil})
	}
}

func TestWhatHoldsASentence(t *testing.T) {
	l := newLab(t)
	first, other := "快覆提升溫暖，兩組都是如此。", "旁邊的另一句話。"
	x := l.write(first + "\n\n" + other + "\n")
	l.claim("c", first, says("0", first, first, l.of("a", nil), l.of("d", nil)))
	equal(t, l.holds(first), []string{Conflict})
	equal(t, l.holds(other), []string{})
	// The second text of the paper has sentences of the same names.
	o, err := l.Import(home, me, ImportRequest{Head: l.head("talk", 0), Paper: l.paper, Format: Markdown, Data: []byte(first + "\n\n" + other + "\n")})
	must(t, err)
	talk := l.open(o.Ref)
	equal(t, talk.Paragraphs[0].Sentences[0].ID, x.Paragraphs[0].Sentences[0].ID)
	held, err := l.Holds(home, talk.ofSentence(talk.Paragraphs[0].Sentences[0].ID))
	must(t, err)
	equal(t, held, []string{})
	l.revoked[l.lit["a"]] = true
	equal(t, l.holds(first), []string{Restricted})
	l.revoked = map[refs.Ref]bool{}
	next := "快覆提升溫暖，只有一組如此。"
	l.write(next+"\n\n"+other+"\n", Tie{x.Paragraphs[0].Sentences[0].ID, next})
	equal(t, l.holds(next), []string{"anchor_pending", Conflict})
}

func directions(t *testing.T) {
	t.Helper()
	l := newLab(t)
	q := l.mentions()
	equal(t, len(l.search(q).Candidates), 1)
	l.scan(q)
	equal(t, l.holds(script(t).Evidence.Mentions[0].Text), []string{"mention_unresolved"})
	m := newLab(t)
	m.mentions()
	m.write("回覆越快意願降低\n")
	got := m.search(q)
	equal(t, []int{len(got.Candidates), len(got.Opposite)}, []int{0, 1})
	equal(t, m.scan(q), []refs.Object{})
	equal(t, m.holds("回覆越快意願降低"), []string{})
}

func TestP13_Q7572(t *testing.T)                      { directions(t) }
func TestP13_C17_unbound_direction_word(t *testing.T) { directions(t) }

func TestP13_Q7573(t *testing.T) {
	want := script(t).Expected.Q7573.Distinct
	for _, second := range []string{"new", "old"} {
		l := newLab(t)
		l.write("正文一句話。\n\n![圖 1 走勢](one.png)\n\n![圖 2 走勢](two.png)\n")
		figures := l.open(l.doc).Figures
		first, other := at("old", "speed", "estimate"), at(second, "speed", "estimate")
		l.mark(Marks{Margins: []Margin{{ID: "a", Anchor: Anchor{Document: l.doc, Figure: figures[0].ID}, Result: &first}, {ID: "b", Anchor: Anchor{Document: l.doc, Figure: figures[1].ID}, Result: &other}}})
		m := l.search(Query{Results: []ResultLoc{first, at("new", "speed", "estimate")}})
		equal(t, len(m.Bound), 2)
		if second == "new" {
			equal(t, len(m.Versions), want)
		} else {
			equal(t, len(m.Versions), 1)
		}
	}
}

func TestP13_Q7578(t *testing.T) {
	s := script(t).Evidence
	for _, line := range []string{s.Discussion, "本組適用"} {
		l := newLab(t)
		l.write(line + "\n")
		q := Query{Results: []ResultLoc{at("old", "speed", "estimate")}, Narrowed: s.Sample[1]}
		m := l.search(q)
		if line != s.Discussion {
			equal(t, m.Scope, []Candidate{})
			continue
		}
		equal(t, len(m.Scope) == 1, script(t).Expected.V285.Scope)
		equal(t, m.Scope[0].Words[0].Text, "全樣本")
		l.scan(q)
		equal(t, l.holds(line), []string{"mention_unresolved"})
		q.Narrowed = ""
		equal(t, l.search(q).Scope, []Candidate{})
	}
}

func TestP13_Q7580(t *testing.T) {
	s := script(t)
	for _, apart := range []bool{true, false} {
		l := newLab(t)
		l.mentions()
		words := &causal.Store{Journal: l.Journal, Library: l.Library}
		names := map[string][]string{}
		for _, alias := range sortedKeys(s.Evidence.Aliases) {
			to := s.Evidence.Aliases[alias]
			if !apart {
				to = "speed"
			}
			names[to] = append(names[to], alias)
		}
		for _, name := range sortedKeys(names) {
			_, err := words.SaveConstruct(home, me, causal.ConstructRequest{Head: l.head(name, 0), Meaning: causal.Meaning{Name: name, Aliases: names[name]}})
			must(t, err)
		}
		must(t, l.Journal.Root.MkdirAll("dictionary/"+home.Dir()+"/constructs/empty", 0o700))
		m := l.search(Query{Results: []ResultLoc{at("old", "speed", "estimate")}, Names: []string{"回覆", "reply"}, Direction: up})
		equal(t, len(m.Conflicts) > 0, apart == s.Expected.V285.Alias_Conflict)
		if apart {
			equal(t, []string{m.Conflicts[0].Construct.ID, m.Conflicts[1].Construct.ID}, []string{"length", "speed"})
		}
	}
}

// The dictionary of every study is searched that a construct of the question is in.
func TestAliasInAnotherStudy(t *testing.T) {
	l := newLab(t)
	l.mentions()
	words := &causal.Store{Journal: l.Journal, Library: l.Library}
	save := func(id, name string) refs.Ref {
		o, err := words.SaveConstruct(south, me, causal.ConstructRequest{Head: l.head(id, 0), Meaning: causal.Meaning{Name: name, Aliases: []string{"reply"}}})
		must(t, err)
		return o.Ref
	}
	speed := save("speed", "速度")
	save("length", "長度")
	m := l.search(Query{Results: []ResultLoc{at("old", "speed", "estimate")}, Constructs: []refs.Ref{speed}, Direction: up})
	for _, id := range []string{"speed", "length"} {
		equal(t, slices.ContainsFunc(m.Conflicts, func(a Alias) bool { return a.Construct.ID == id }), true)
	}
}

func TestP13_Q7581(t *testing.T) {
	l := newLab(t)
	l.write("正文一句話。\n\n![](screenshot.png)\n")
	q := Query{Results: []ResultLoc{at("old", "speed", "estimate")}}
	m := l.search(q)
	equal(t, len(m.Unsearched), len(script(t).Expected.V285.Unsearched))
	l.mark(Marks{Margins: []Margin{{ID: "m", Anchor: Anchor{Document: l.doc, Figure: m.Unsearched[0].Figure}, Result: &q.Results[0]}}})
	m = l.search(q)
	equal(t, m.Unsearched, []Unread{})
	equal(t, []any{len(m.Bound), m.Bound[0].Figure}, []any{1, l.open(l.doc).Figures[0].ID})
}

func TestP13_Q7881(t *testing.T) {
	s := script(t)
	line, want := s.Evidence.Candidate, s.Expected.Q7881
	l := newLab(t)
	x := l.write(line + "\n")
	l.mark(Marks{Handwritten: []Handwritten{{x.ref, x.Paragraphs[0].ID}}})
	r := l.report()
	equal(t, len(r.Causal), 1)
	equal(t, r.Causal[0].Word, Word{"causal", want.Flag, "促進"})
	equal(t, slices.Contains(l.holds(line), "handwritten"), want.Protected)
	other := strings.Replace(line, "促進", "相關", 1)
	l.write(other+"\n", Tie{x.Paragraphs[0].Sentences[0].ID, other})
	equal(t, l.report().Causal, []Strong{})
	equal(t, l.holds(other), []string{"handwritten"})
}

func (l *lab) report() *Report {
	l.t.Helper()
	r, err := l.Store.Check(home, l.paper, "body")
	must(l.t, err)
	return r
}

func TestP13_Q7574(t *testing.T) {
	s := script(t)
	got := []int{}
	for i, word := range s.Evidence.Strengths {
		l := newLab(t)
		line := "回覆" + word + "意願"
		l.write(line + "\n")
		e := l.of("a", nil)
		e.Shows.Strength = "association"
		l.claim("c", line, says("0", line, line, e))
		if r := l.report(); len(r.Causal) > 0 {
			equal(t, r.Causal[0].Shown, "association")
			got = append(got, i)
		}
	}
	equal(t, got, s.Expected.V285.Causal)
	for line, words := range map[string][]string{"回覆伴隨意願上升": {}, "回覆沒有導致意願上升": {}, "回覆導致意願上升": {"導致"}, "Fast replies cause goodwill": {"cause"}, "回覆並不影響意願": {}, "回覆帶動意願": {"帶動"}} {
		l := newLab(t)
		l.write(line + "\n")
		l.mark(Marks{CausalWords: []string{"帶動"}})
		found := []string{}
		for _, x := range l.report().Causal {
			found = append(found, x.Word.Text)
		}
		equal(t, found, words)
	}
}

// Only evidence that was looked at and still stands lets a causal word pass.
func TestCausalWordNeedsEvidence(t *testing.T) {
	l := newLab(t)
	line := "回覆促進意願"
	l.write(line + "\n")
	e := measured(at("new", "speed", "estimate"), Supports)
	e.Shows.Strength = "causal"
	l.claim("c", line, says("0", line, line, e))
	equal(t, l.report().Causal, []Strong{})
	// The same words in another text have no such evidence.
	o, err := l.Import(home, me, ImportRequest{Head: l.head("talk", 0), Paper: l.paper, Format: Markdown, Data: []byte(line + "\n")})
	must(t, err)
	talk := l.open(o.Ref)
	equal(t, talk.Paragraphs[0].Sentences[0].ID, l.open(l.doc).Paragraphs[0].Sentences[0].ID)
	other, err := l.Store.Check(home, l.paper, "talk")
	must(t, err)
	equal(t, len(other.Causal), 1)
	// Nobody may say that hidden evidence does not show it.
	weak := e
	weak.Shows.Strength = "association"
	l.claim("c", line, says("0", line, line, weak))
	equal(t, l.report().Causal[0].Shown, "association")
	l.blinded[runRef("new")] = true
	equal(t, l.report().Causal, []Strong{})
	delete(l.blinded, runRef("new"))
	l.claim("c", line, says("0", line, line, e))
	l.untrusted["new"] = true
	equal(t, len(l.report().Causal), 1)
	delete(l.untrusted, "new")
	// Evidence for one half of a sentence says nothing about the other.
	both := "回覆促進意願，也導致離職"
	l.write(both + "\n")
	l.claim("c", both, says("0", both, "回覆促進意願", e), says("1", both, "也導致離職"))
	r := l.report()
	equal(t, []any{len(r.Causal), r.Causal[0].Word.Text, r.Causal[0].Shown}, []any{1, "導致", ""})
	// It was given for these words, and not for the next ones.
	l.write("回覆促進意願，也導致離職率\n", Tie{r.Causal[0].Sentence.ID[len("paper/body#"):], "回覆促進意願，也導致離職率"})
	equal(t, len(l.report().Causal), 2)
	l.write(line + "\n")
	e.Reviewed = false
	l.claim("c", line, says("0", line, line, e))
	equal(t, len(l.report().Causal), 1)
}

func TestMentionRefusals(t *testing.T) {
	l := newLab(t)
	q := l.mentions()
	for name, change := range map[string]func(*Query){
		"direction":  func(q *Query) { q.Direction = "up" },
		"no result":  func(q *Query) { q.Results = nil },
		"empty name": func(q *Query) { q.Names = []string{" "} },
		"locator":    func(q *Query) { q.Results = []ResultLoc{{Ref: runRef("old")}} },
	} {
		x := q
		change(&x)
		if _, err := l.Mentions(home, l.paper, x); !errors.Is(err, refs.ErrInvalid) {
			t.Error(name, err)
		}
	}
	_, err := l.Scan(home, bot, ScanRequest{RequestID: "x", Paper: l.paper, Query: q})
	is(t, err, refs.ErrIdentity)
	_, err = l.Answer(home, me, AnswerRequest{Head: l.head("m-none", 1), Paper: l.paper, State: Unresolved})
	is(t, err, refs.ErrNotFound)
	_, err = l.Answer(home, bot, AnswerRequest{Paper: l.paper})
	is(t, err, refs.ErrIdentity)
}

// steps names the nodes of a chain by what they are.
func (l *lab) steps(sentence, to string) []string {
	l.t.Helper()
	x := l.open(l.doc)
	links, err := l.Chain(home, x.ofSentence(x.Structure.idOf(l.t, sentence)), to)
	must(l.t, err)
	out := []string{}
	for _, k := range links {
		if k.Kind == "sentence" {
			out = append(out, k.Label)
		} else if k.Kind == "sample" || k.Kind == "model" {
			out = append(out, k.Kind)
		} else {
			out = append(out, k.Ref.ID)
		}
	}
	return out
}

func TestP13_Q7579(t *testing.T) {
	s := script(t)
	l := newLab(t)
	x := l.write("引言的一句話。\n\n交互作用的一句話。\n")
	said := map[string]string{"intro": "引言的一句話。", "interaction": "交互作用的一句話。", "new": "new", "sample": "sample", "model": "model"}
	from := Support{Ref: x.ofSentence(x.Structure.idOf(t, said["interaction"])), Aspect: "inference", Relation: Supports, Reviewed: true}
	l.claim("a", said["intro"], says("0", said["intro"], "引言", from))
	l.claim("b", said["interaction"], says("0", said["interaction"], "交互作用", Support{Ref: runRef("new"), Aspect: "data", Relation: Supports, Primary: true, Reviewed: true}))
	for _, path := range s.Expected.Q7579 {
		want := []string{}
		for _, k := range path {
			want = append(want, said[k])
		}
		equal(t, l.steps(said["intro"], path[len(path)-1]), want)
	}
	// A shorter way is taken instead.
	l.claim("a", said["intro"], says("0", said["intro"], "引言", from, Support{Ref: runRef("new"), Aspect: "data", Relation: Supports, Primary: true, Reviewed: true}))
	equal(t, l.steps(said["intro"], "sample"), []string{said["intro"], "new", "sample"})
	equal(t, l.steps(said["intro"], "source"), []string{})
}

func TestChainToASource(t *testing.T) {
	l := newLab(t)
	source, passage, claim := l.source("a", "published")
	line := "一句有文獻依據的話。"
	l.write(line + "\n")
	l.claim("c", line, says("0", line, line, l.of("a", nil)))
	equal(t, l.steps(line, "source"), []string{line, claim.ID, passage.ID, source.ID})
	// A loop between two sentences ends.
	other := l.write(line + "另一句繞回來的話。\n")
	here, there := other.ofSentence(other.Structure.idOf(t, line)), other.ofSentence(other.Structure.idOf(t, "另一句繞回來的話。"))
	l.claim("c", line, says("0", line, line, Support{Ref: there, Aspect: "inference", Relation: Supports}))
	l.claim("d", "另一句繞回來的話。", says("0", "另一句繞回來的話。", "另一句", Support{Ref: here, Aspect: "inference", Relation: Supports}))
	equal(t, l.steps(line, "sample"), []string{})
	_, err := l.Chain(home, here, "run")
	is(t, err, refs.ErrInvalid)
	_, err = l.Chain(home, refs.Ref{Study: home, Kind: "sentence", ID: "paper/body#s99", Version: 1}, "model")
	is(t, err, refs.ErrNotFound)
	// A source that may not be shown stands without a name.
	l.claim("c", line, says("0", line, line, l.of("a", nil)))
	l.revoked[source] = true
	links, err := l.Chain(home, l.open(l.doc).ofSentence(here.ID[len("paper/body#"):]), "source")
	must(t, err)
	equal(t, links[1:], []Link{{Kind: "claim", Assertion: "0", Hidden: revokedText}})
}

func TestChainStopsAtWhatIsNoBasis(t *testing.T) {
	l := newLab(t)
	line := "一句有依據的話。"
	x := l.write(line + "\n")
	estimate := measured(at("new", "speed", "estimate"), Supports)
	l.claim("c", line, says("0", line, line, estimate))
	links, err := l.Chain(home, x.ofSentence("s2"), "sample")
	must(t, err)
	equal(t, []any{len(links), links[1].Result.field(), links[2].Label}, []any{3, "estimate", "full"})
	l.runs["new"].Report = nil
	equal(t, l.steps(line, "sample"), []string{})
	l.untrusted["new"] = true
	equal(t, l.steps(line, "sample"), []string{})
	delete(l.untrusted, "new")
	estimate.Relation = DoesNotAddress
	l.runs["new"] = report("speed", "0.2", "0.04", 3)
	l.claim("c", line, says("0", line, line, estimate))
	equal(t, l.steps(line, "sample"), []string{})
	// A sentence of another paper is where the chain of this one ends.
	_, err = l.SavePaper(home, me, PaperRequest{Head: l.head("other", 0), Plan: Plan{Title: "另一篇"}})
	must(t, err)
	o, err := l.Import(home, me, ImportRequest{Head: l.head("body", 0), Paper: "other", Format: Markdown, Data: []byte(line + "\n")})
	must(t, err)
	d, err := l.desk(home, "other")
	must(t, err)
	there, err := d.text(o.Ref)
	must(t, err)
	l.claim("c", line, says("0", line, line, Support{Ref: there.ofSentence("s2"), Aspect: "inference", Relation: Supports}))
	equal(t, l.steps(line, "sample"), []string{})
	// And neither paper lists what is in the other.
	equal(t, []int{len(d.claims), len(d.heads), len(l.desked().heads)}, []int{0, 1, 1})
}

func TestP13_Q7777_reversal(t *testing.T) {
	l := newLab(t)
	first := "合成研究的回覆速度和意願正相關，這在兩組人裡都看得到。"
	second := strings.Replace(first, "正相關", "負相關", 1)
	l.write(first + "\n")
	start, err := l.Reversals(home, l.paper, "body")
	must(t, err)
	equal(t, start, []Reversal{})
	x := l.write(second + "\n")
	get := func() []Reversal {
		out, err := l.Reversals(home, l.paper, "body")
		must(t, err)
		return out
	}
	r := get()
	equal(t, len(r), 1)
	other := "旁邊的另一句話沒有改動。"
	l.write(first + "\n\n" + other + "\n")
	l.claim("other", other, says("0", other, other, l.of("a", nil)))
	x = l.write(second + "\n\n" + other + "\n")
	r = get()
	equal(t, len(r), 1)
	equal(t, []string{r[0].OldText, r[0].NewText, r[0].Was[0].Text, r[0].Is[0].Text}, []string{first, second, "正相關", "負相關"})
	equal(t, []any{r[0].Gap, r[0].Evidence}, []any{true, []refs.Ref{}})
	l.claim("c", second, says("0", second, "負相關", l.of("a", nil)))
	r = get()
	equal(t, []any{r[0].Gap, r[0].Evidence, r[0].New}, []any{false, []refs.Ref{l.lit["a"]}, x.ofSentence(x.Paragraphs[0].Sentences[0].ID)})
	l.write(second + "\n")
	equal(t, get(), []Reversal{})
	_, err = l.Reversals(home, l.paper, "talk")
	is(t, err, refs.ErrNotFound)
	// Only the words that one of the two has are named.
	was, now := apart("沒有證據說兩者正相關 0.2。", "沒有證據說兩者負相關 0.3。")
	equal(t, []int{len(was), len(now)}, []int{2, 2})
	equal(t, []string{was[0].Text, was[1].Text, now[0].Text, now[1].Text}, []string{"正相關", "0.2", "負相關", "0.3"})
}

func TestP13_Q7577(t *testing.T) {
	s := script(t)
	l := newLab(t)
	h := s.Evidence.History
	l.runs["old"], l.runs["new"] = report("speed", h[0][0], h[0][1], 4), report("speed", h[1][0], h[1][1], 4)
	a, b := at("old", "speed", "estimate"), at("new", "speed", "estimate")
	got, err := l.Differences(a, b)
	must(t, err)
	equal(t, []any{got.Fields, got.OnlyUncertainty}, []any{[]string{"se"}, s.Expected.V285.SE_Only})
	l.runs["new"] = report("speed", "0.22", h[1][1], 4)
	got, err = l.Differences(a, b)
	must(t, err)
	equal(t, []any{got.Fields, got.OnlyUncertainty}, []any{[]string{"estimate", "se"}, false})
	got, err = l.Differences(a, a)
	must(t, err)
	equal(t, got, Changed{Fields: []string{}})
	_, err = l.Differences(a, ResultLoc{refs.Ref{Study: home, Kind: "comparison", ID: "x"}, Locator{Comparison: &ComparisonAt{"cells", "A", "se"}}})
	is(t, err, refs.ErrInvalid)
	_, err = l.Differences(a, ResultLoc{Ref: runRef("old")})
	is(t, err, refs.ErrInvalid)
	step := ResultLoc{refs.Ref{Study: home, Kind: "comparison", ID: "x"}, Locator{Comparison: &ComparisonAt{"steps", "A>B:sample", "delta"}}}
	whole := ResultLoc{step.Ref, Locator{Comparison: &ComparisonAt{"cells", "A", "se"}}}
	for _, pair := range [][2]ResultLoc{{step, whole}, {whole, step}} {
		_, err = l.Differences(pair[0], pair[1])
		is(t, err, refs.ErrInvalid)
	}
	ref := l.compared("comparison-0.0001.json")
	got, err = l.Differences(cell(ref, "steps", "A>B:sample", "delta"), cell(ref, "steps", "B>C:spec", "delta"))
	must(t, err)
	equal(t, got, Changed{Fields: []string{}})
	got, err = l.Differences(cell(ref, "cells", "A", "n"), cell(ref, "cells", "D", "n"))
	must(t, err)
	equal(t, got.Fields, []string{"estimate", "se", "ci.lo", "ci.hi", "n", "groups"})
	l.Compare = func(specdiff.SequenceRequest) (any, error) {
		run := `"run":"old","run_sha256":"` + runRef("old").SHA256 + `",`
		return json.RawMessage(`{"schema":"` + specdiff.SequenceSchema + `","cells":[{"cell":"A",` + run + `"status":"ok","estimate":1,"n":4},{"cell":"B",` + run + `"status":"ok","estimate":2,"n":4}]}`), nil
	}
	o, err := l.SaveComparison(home, me, SaveComparisonRequest{RequestID: "two", Paper: l.paper, ComparisonRequest: ComparisonRequest{OriginalOld: runRef("old"), CommonOld: runRef("old"), CommonNew: runRef("new")}})
	must(t, err)
	got, err = l.Differences(cell(o.Ref, "cells", "A", "n"), cell(o.Ref, "cells", "B", "n"))
	must(t, err)
	equal(t, got.Fields, []string{"estimate"})
	l.blinded[runRef("old")] = true
	_, err = l.Differences(a, b)
	refused(t, err, Protected)
}

func TestP13_Q7779(t *testing.T) {
	want := []bool{false, false, true}
	got := []bool{}
	for _, next := range []string{
		"第一頁的內容。\n\n![圖 1 fast](plot.png)\n\n第二頁的內容。\n\n",              // nothing changed
		"第一頁的內容。\n\n第二頁的內容。\n\n新加的一頁內容在這裡。\n\n![圖 1 fast](plot.png)\n", // another page
		"第一頁的內容。\n\n![圖 1 slow](plot.png)\n\n第二頁的內容。\n",                // another caption
	} {
		l := newLab(t)
		x := l.write("第一頁的內容。\n\n![圖 1 fast](plot.png)\n\n第二頁的內容。\n")
		l.mark(Marks{Margins: []Margin{{ID: "m", Anchor: Anchor{Document: x.ref, Figure: x.Figures[0].ID}, Text: "這張圖要重畫"}}})
		y := l.write(next)
		equal(t, y.Figures[0].ID, x.Figures[0].ID)
		equal(t, l.search(Query{Results: []ResultLoc{at("old", "speed", "estimate")}}).Unsearched, []Unread{})
		caption := func(s *text) string { return s.paragraph(s.Figures[0].Caption).Sentences[0].ID }
		i := slices.IndexFunc(y.Alignment.Pairs, func(p Pair) bool { return p.Old == caption(x) && p.New == caption(y) })
		got = append(got, y.Alignment.Pairs[i].Decision == Reconfirm)
	}
	equal(t, got, want)
}

func TestLettersOfWords(t *testing.T) {
	for _, x := range []struct {
		text, name string
		want       int
	}{{"a reply came", "reply", 1}, {"replying now", "reply", 0}, {"Reply，reply", "reply", 2}, {"回覆率", "回覆", 1}, {"ｒｅｐｌｙ", "reply", 1}, {"reply_time", "reply", 0}} {
		equal(t, len(named(x.text, []string{x.name})), x.want)
	}
}

func TestMentionsAreRepeatable(t *testing.T) {
	bytes := func() string {
		l := newLab(t)
		q := l.mentions()
		l.scan(q)
		open, err := l.Open(home, l.paper, "")
		must(t, err)
		b, err := json.Marshal([]any{l.search(q), open, l.report(), l.assess()})
		must(t, err)
		return string(b)
	}
	equal(t, bytes(), bytes())
}

func TestOtherCandidatesAskAgain(t *testing.T) {
	first, se, n := at("old", "speed", "estimate"), at("old", "speed", "se"), at("old", "speed", "n")
	for name, x := range map[string]struct {
		now  []ResultLoc
		asks bool
	}{
		"fewer": {[]ResultLoc{first}, true}, "another": {[]ResultLoc{first, n}, true}, "other": {[]ResultLoc{se}, true},
		"more": {[]ResultLoc{first, se, n}, true}, "turned": {[]ResultLoc{se, first}, false},
	} {
		for _, tied := range []bool{false, true} {
			l := newLab(t)
			q := l.mentions()
			q.Results = []ResultLoc{first, se}
			text := script(t).Evidence.Mentions[0].Text
			id, claim := mentionOf(l.scan(q)[0]), l.desked().claims[0].Ref
			l.settles(id, 1, claim, first)
			if tied {
				l.claim("more", text, says("0", text, text, measured(se, Supports)))
			}
			// What each of the outlets tells about the answer.
			told := func(state string) {
				t.Helper()
				open, err := l.Open(home, l.paper, "")
				must(t, err)
				uses, err := l.Uses(home, []refs.Ref{first.Ref})
				must(t, err)
				sentence := open[0].Now[0]
				bound := slices.ContainsFunc(l.search(q).Bound, func(b BoundPlace) bool { return b.By == "mention" })
				used := slices.ContainsFunc(uses, func(u library.Use) bool { return u.User == sentence && u.Element == "0" })
				equal(t, []any{name, tied, len(open), open[0].State, open[0].Bound != nil, bound, used, slices.Contains(l.holds(text), "mention_unresolved")},
					[]any{name, tied, 1, state, state == Settled, state == Settled, state == Settled || tied, state == Unresolved})
			}
			told(Settled)
			was := q.Results
			q.Results = x.now
			got := len(l.scan(q))
			q.Results = was
			if !x.asks {
				equal(t, got, 0)
				told(Settled)
				continue
			}
			equal(t, got, 1)
			told(Unresolved)
			// The first question again needs another look too, and then holds.
			equal(t, len(l.scan(q)), 1)
			told(Unresolved)
			equal(t, len(l.scan(q)), 0)
			l.settles(id, 4, claim, first)
			told(Settled)
		}
	}
}
