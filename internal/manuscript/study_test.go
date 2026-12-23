package manuscript

import (
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// A question about a real run finds nothing in a made-up paper, and keeps
// nothing there.
func TestScanOfAnotherKindOfStudy(t *testing.T) {
	l := newLab(t)
	l.write("回覆越快意願越高\n")
	real := at("old", "speed", "estimate")
	real.Ref.Study.Synthetic = false
	l.digests["old"] = real.Ref.SHA256
	q := Query{Results: []ResultLoc{real}, Names: []string{"回覆"}, Direction: up}
	_, err := l.Mentions(home, l.paper, q)
	refused(t, err, "synthetic_mixed")
	_, err = l.Scan(home, me, ScanRequest{RequestID: "s", Paper: l.paper, Query: q})
	refused(t, err, "synthetic_mixed")
	equal(t, len(l.desked().mentions), 0)
	real.Ref.Study = south // another made-up study may be asked about
	q.Results[0] = real
	equal(t, len(l.scan(q)), 1)
	q.Constructs = []refs.Ref{{Study: refs.Study{ID: "north"}, Kind: "construct", ID: "speed", Version: 1}}
	_, err = l.Mentions(home, l.paper, q)
	refused(t, err, "synthetic_mixed")
}

func (l *lab) construct(study refs.Study, id, name string, aliases ...string) refs.Ref {
	l.t.Helper()
	words := &causal.Store{Journal: l.Journal, Library: l.Library}
	o, err := words.SaveConstruct(study, me, causal.ConstructRequest{Head: l.head(id, 0), Meaning: causal.Meaning{Name: name, Aliases: aliases}})
	must(l.t, err)
	return o.Ref
}

func TestConstructsOfTwoStudies(t *testing.T) {
	l := newLab(t)
	l.write("回覆越快意願越高\n")
	here, there := l.construct(home, "speed", "速度", "reply"), l.construct(south, "speed", "長度", "reply")
	q := Query{Results: []ResultLoc{at("old", "speed", "estimate")}, Constructs: []refs.Ref{there}, Direction: up}
	got := l.search(q).Conflicts
	equal(t, []refs.Ref{got[0].Construct, got[1].Construct}, []refs.Ref{there, here})
	// A construct does not conflict with itself.
	m := newLab(t)
	m.write("回覆越快意願越高\n")
	q.Constructs = []refs.Ref{m.construct(south, "speed", "長度", "reply")}
	equal(t, m.search(q).Conflicts, []Alias{})
}

// The sentence of another study with the same name is another sentence.
func TestSentenceOfTheSameName(t *testing.T) {
	l := newLab(t)
	line := "北边的一句话在这里。"
	x := l.write(line + "\n")
	_, err := l.SavePaper(south, me, PaperRequest{Head: l.head("paper", 0), Plan: Plan{Title: "南"}})
	must(t, err)
	o, err := l.Import(south, me, l.asksImport(0, "南边的一句话在这里。\n"))
	must(t, err)
	d, err := l.desk(south, "paper")
	must(t, err)
	other, err := d.text(o.Ref)
	must(t, err)
	there, here := other.ofSentence("s2"), x.ofSentence("s2")
	equal(t, there.ID, here.ID)
	l.claim("b", line, says("0", line, "北边", measured(at("new", "speed", "estimate"), Supports)))
	first := "引言的一句话在此。"
	l.write(first + "\n\n" + line + "\n")
	cites := func(ref refs.Ref) []string {
		l.claim("a", first, says("0", first, "引言", Support{Ref: ref, Aspect: "inference", Relation: Supports, Reviewed: true}))
		return l.steps(first, "sample")
	}
	equal(t, cites(there), []string{})
	equal(t, len(cites(l.open(l.doc).ofSentence("s2"))), 4)
	for _, study := range []refs.Study{home, south} {
		ref := map[refs.Study]refs.Ref{home: there, south: here}[study]
		_, err = l.Chain(study, ref, "sample")
		is(t, err, refs.ErrStudy)
		_, err = l.Holds(study, ref)
		is(t, err, refs.ErrStudy)
	}
}

// What came back after the result stays exploratory in other words too.
func TestRestoredMeaningInOtherWords(t *testing.T) {
	jan := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	fifth := func(at *time.Time, change func(*Past)) moment {
		return moments(t, past(t, func(p *Past) {
			v := p.Versions[3]
			v.At, v.Ref.Version = at, 5
			v.Meaning.Scope = " " + v.Meaning.Scope
			if p.Versions = append(p.Versions, v); change != nil {
				change(p)
			}
		}))[4]
	}
	equal(t, fifth(&jan, nil), moment{false, true, Exploratory})
	equal(t, fifth(nil, nil), moment{false, true, Exploratory})
	equal(t, fifth(&jan, func(p *Past) { p.Locked = []Meaning{p.Versions[0].Meaning} }), moment{false, true, Confirmatory})
	// It came back before there was a result.
	early := script(t).Review.Dates[2]
	equal(t, fifth(&jan, func(p *Past) { p.Versions[3].At = &early; p.Available = &jan }).Role, Confirmatory)
}

// A result that turns up later can be older than the plan of the paper.
func TestImportAsksAgainAboutHypotheses(t *testing.T) {
	l := newLab(t)
	l.past["h"] = past(t, nil)
	plan := func(base int, role string) {
		_, err := l.SavePaper(home, me, PaperRequest{Head: l.head("paper", base), Plan: Plan{Title: "a", Studies: []Cited{{Study: home, Hypotheses: []HypothesisRole{{l.past["h"].Versions[0].Ref, role}}}}}})
		must(t, err)
	}
	plan(1, Confirmatory)
	q := l.asksImport(0, "第一稿的内容。\n")
	first, err := l.Import(home, me, q)
	must(t, err)
	p := l.past["h"]
	p.Available = &script(t).Review.Dates[0]
	l.past["h"] = p
	_, err = l.Import(home, me, l.asksImport(1, "第二稿的内容。\n"))
	refused(t, err, "post_hoc_hypothesis")
	again, err := l.Import(home, me, q)
	must(t, err)
	equal(t, again.Ref, first.Ref)
	plan(2, Exploratory)
	l.doc = first.Ref
	l.write("第二稿的内容。\n")
}

func TestNamesOfLetters(t *testing.T) {
	l := newLab(t)
	x := l.write("甲句在这里说明。\n")
	for _, id := range []string{"body@l", "a/b"} {
		q := l.asksImport(0, "甲句在这里说明。\n")
		q.ID = id
		_, err := l.Import(home, me, q)
		is(t, err, refs.ErrInvalid)
	}
	_, err := l.SavePaper(home, me, PaperRequest{Head: l.head("p", 0), Plan: Plan{Title: "a", Documents: []PaperDocument{{ID: "body@l", Role: "body"}}}})
	is(t, err, refs.ErrInvalid)
	l.receive("l", 0, x.ref, "甲句在这里说明。\n")
	_, err = l.Received(home, l.paper, "body")
	must(t, err)
	// A record that says nothing about its start gives an error, and no more.
	bad := x.Document
	bad.Line = Incoming
	_, err = l.Store.write(home, me, library.Head{RequestID: "bad"}, "document", bad, func(tx *refs.Tx) error {
		_, err := tx.Put("document", "paper/body@z", 0, bad)
		return err
	})
	must(t, err)
	_, err = l.Received(home, l.paper, "body")
	is(t, err, refs.ErrDamaged)
}

// The second letter follows the first, and is still compared with the version
// that both were made from.
func TestSecondLetterKeepsItsNames(t *testing.T) {
	l := newLab(t)
	kept, added := "甲句在这里说明，系数为 0.20。", "来稿加的第一句话。"
	x := l.write(kept + "\n")
	first := l.receive("l", 0, x.ref, kept+added+"\n")
	a := l.open(first)
	mark := Anchor{Document: first, Sentence: a.idOf(t, added), Span: Span{0, 2}, Text: "来稿"}
	_, err := l.Annotate(home, me, NotesRequest{Head: l.head("body@l", 0), Paper: l.paper, Marks: Marks{Margins: []Margin{{ID: "m", Anchor: mark, Text: "再看"}}, Handwritten: []Handwritten{{first, a.Paragraphs[0].ID}}}})
	must(t, err)
	changed := strings.Replace(kept, "0.20", "0.25", 1)
	b := l.open(l.receive("l", 1, x.ref, changed+"\n\n"+added+"\n"))
	equal(t, b.idOf(t, added), a.idOf(t, added))
	equal(t, l.follow2(mark), []Place{{a.idOf(t, added), Span{0, 2}, "来稿", Confirmed, ""}})
	held, err := l.Holds(home, b.ofSentence(b.idOf(t, added)))
	must(t, err)
	equal(t, held, []string{"handwritten"})
	in, err := l.Received(home, l.paper, "body")
	must(t, err)
	equal(t, []any{in.Received[0].Ancestor, len(in.Received[0].NoRun), in.Received[0].NoRun[0].Was}, []any{x.ref, 1, kept})
	// What was tied to the main version leads on from the first letter as well.
	english := "The claim is explained here."
	q := l.asksImport(2, english+"\n\n"+added+"\n")
	q.Incoming, q.Ancestor, q.Anchors = "l", &x.ref, []Tie{{x.idOf(t, kept), english}}
	o, err := l.Import(home, me, q)
	must(t, err)
	c := l.open(o.Ref)
	equal(t, c.Paragraphs[0].Sentences[0].From[0].Sentence, b.idOf(t, changed))
}

// The question about the hypotheses is asked again when the paper changed while
// it was being answered.
func TestImportSeesThePaperAsItIs(t *testing.T) {
	l := newLab(t)
	l.past["h"] = past(t, nil)
	_, err := l.SavePaper(home, me, PaperRequest{Head: l.head("paper", 1), Plan: Plan{Title: "a", Studies: []Cited{{Study: home, Hypotheses: []HypothesisRole{{l.past["h"].Versions[0].Ref, Confirmatory}}}}}})
	must(t, err)
	p := l.past["h"]
	p.Available = &script(t).Review.Dates[0]
	l.past["h"] = p
	l.Store.Hypotheses = &meanwhile{l.shelf, func() {
		l.Store.Hypotheses = l.shelf
		_, err := l.SavePaper(home, me, PaperRequest{Head: l.head("paper", 2), Plan: Plan{Title: "b"}})
		must(t, err)
	}}
	l.write("第一稿的内容。\n")
	equal(t, l.doc.Version, 1)
}

// meanwhile does something the first time that it is asked.
type meanwhile struct {
	Hypotheses
	do func()
}

func (m *meanwhile) Past(h refs.Ref) (Past, error) {
	p, err := m.Hypotheses.Past(h)
	m.do()
	return p, err
}
