package library

import (
	"fmt"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// On a page that is only a picture the researcher types the text. A number
// belongs to the row label that stands on its own line, and to no other.
func TestScannedRow(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	scan := l.article(t, "scan", 0, "sources/s7.pdf", "pdf", "other")
	for i, c := range []struct {
		name, text, row, quote string
		label                  *Span
		at, value              Span
		want                   string
	}{
		{"same line", "A 1\nB 2", "A", "1", &Span{0, 1}, Span{2, 3}, Span{0, 1}, ByResearcher},
		{"second line", "A 1\nB 2", "B", "2", &Span{4, 5}, Span{6, 7}, Span{0, 1}, ByResearcher},
		{"other line", "A 1\nB 2", "A", "2", &Span{0, 1}, Span{6, 7}, Span{0, 1}, Unverifiable},
		{"same value above", "A 2\nB 2", "A", "2", &Span{0, 1}, Span{6, 7}, Span{0, 1}, Unverifiable},
		{"same value here", "A 2\nB 2", "B", "2", &Span{4, 5}, Span{6, 7}, Span{0, 1}, ByResearcher},
		{"old Mac", "A 1\rB 2", "A", "2", &Span{0, 1}, Span{6, 7}, Span{0, 1}, Unverifiable},
		{"Windows", "A 1\r\nB 2", "A", "2", &Span{0, 1}, Span{7, 8}, Span{0, 1}, Unverifiable},
		{"Windows, same line", "A 1\r\nB 2", "B", "2", &Span{5, 6}, Span{7, 8}, Span{0, 1}, ByResearcher},
		{"line separator", "A 1\u2028B 2", "A", "2", &Span{0, 1}, Span{6, 7}, Span{0, 1}, Unverifiable},
		{"quote of two lines", "A 1\nB 2", "A", "1\nB 2", &Span{0, 1}, Span{2, 7}, Span{4, 5}, Unverifiable},
		{"label of two lines", "A\nB 2", "A\nB", "2", &Span{0, 3}, Span{4, 5}, Span{0, 1}, Unverifiable},
		{"later line of many", "甲 1\n\n乙 2 3\n丙 4", "乙", "3", &Span{5, 6}, Span{9, 10}, Span{0, 1}, ByResearcher},
		{"no label", "A 1\nB 2", "A", "1", nil, Span{2, 3}, Span{0, 1}, Unverifiable},
	} {
		at := Loc{Page: 1, Paragraph: 1, Table: &CellAt{Row: 1, Col: 1, RowHeader: c.row, ColHeader: "值"}}
		p := l.quote(t, c.name, Excerpt{Source: scan, Loc: at, Quote: c.quote, Span: c.at, Corrected: &Corrected{c.text}, RowLabelSpan: c.label, ColumnConfirmed: true})
		if p.Check != OK || *p.TableCheck != c.want {
			t.Errorf("%s: %s, %s", c.name, p.Check, *p.TableCheck)
			continue
		}
		value := string([]rune(c.quote)[c.value[0]:c.value[1]])
		id := fmt.Sprintf("c%d", i)
		l.draft(t, id, 0, statement("association", l.cite("support", c.name)...), Statistic{Kind: "coef", Value: value, Unit: "raw", Passage: l.passage[c.name], ValueSpan: c.value})
		l.adopt(t, id)
		want := map[string][]string{ByResearcher: {}, Unverifiable: {"table_unverified"}}[c.want]
		equal(t, l.admit(t, l.claim[id], "support", Parts{[]int{0}, []int{0}}), want)
	}
}

// number is a claim that rests on three passages, with its only number in the
// second of them.
func (l *lab) number(t *testing.T) (ref refs.Ref, coef Statistic) {
	t.Helper()
	paper := l.write(t, "paper", 0, []byte("甲\n系数 0.42\n丙\n"), "text", "preprint")
	for i, x := range []string{"甲", "系数 0.42", "丙"} {
		l.quote(t, fmt.Sprint("p", i), Excerpt{Source: paper, Loc: Loc{Page: 1, Paragraph: i + 1}, Quote: x, Span: Span{0, len([]rune(x))}})
	}
	coef = Statistic{Kind: "coef", Value: "0.42", Unit: "raw", Passage: l.passage["p1"], ValueSpan: Span{3, 7}}
	l.draft(t, "number", 0, statement("association", l.cite("support", "p0", "p1", "p2")...), coef)
	l.adopt(t, "number")
	return l.claim["number"], coef
}

func (l *lab) amend(t *testing.T, id string, names ...string) StatusLine {
	t.Helper()
	q := StatusRequest{RequestID: l.head("", 0).RequestID, ID: id, Status: Amended, Reason: "理由"}
	for _, n := range names {
		q.Affected.Passages = append(q.Affected.Passages, l.passage[n])
	}
	line, err := l.SetStatus(study, me, q)
	must(t, err)
	return line
}

// A number stands with the passage that prints it. What a review let go of
// supports nothing later, neither a use nor the next review.
func TestNumberKept(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	number, _ := l.number(t)
	l.amend(t, "paper", "p0")
	refused(t, l.settle(t, number, Kept, Parts{[]int{2}, []int{0}}, 1), "not_kept")
	must(t, l.settle(t, number, Kept, Parts{[]int{2}, nil}, 1))
	equal(t, l.admit(t, number, "support", Parts{[]int{2}, nil}), []string{})
	equal(t, l.admit(t, number, "support", Parts{[]int{1}, nil}), []string{"not_kept"})
	equal(t, l.admit(t, number, "support", Parts{[]int{2}, []int{0}}), []string{"not_kept"})

	line := l.amend(t, "paper", "p2")
	if s := line.Impact.Claims; len(s) != 1 || s[0].State != NeedsReview {
		t.Fatalf("what was let go still counts as support: %+v", s)
	}
	if last := l.reviews(t)[2]; last.State != NeedsReview {
		t.Fatalf("%+v", last)
	}
	// Nor can the next review take it back.
	refused(t, l.settle(t, number, Kept, Parts{[]int{1}, []int{0}}, 3), "not_kept")
	refused(t, l.settle(t, number, Kept, Parts{[]int{1}, nil}, 3), "not_kept")
}

// A log written before the rule existed is read by the same rule.
func TestNumberWithoutPassage(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	number, _ := l.number(t)
	l.amend(t, "paper", "p0")
	_, err := l.Journal.Write(refs.Request{Study: study, ID: "old", By: me, Locks: []refs.Lock{refs.Library}}, func(tx *refs.Tx) error {
		_, err := tx.Append("review", refs.Sole, func(seq int) any {
			return ReviewLine{Seq: seq, Kind: Settled, Target: number, State: Kept, Settles: []int{1}, Keep: &Parts{[]int{2}, []int{0}}, Reason: "理由"}
		})
		return err
	})
	must(t, err)
	equal(t, l.admit(t, number, "support", Parts{[]int{2}, []int{0}}), []string{"not_kept"})
}

// A review that keeps a number also has to know its row.
func TestKeptRow(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	scan := l.article(t, "scan", 0, "sources/s7.pdf", "pdf", "other")
	paper := l.write(t, "paper", 0, []byte("甲\n"), "text", "other")
	l.quote(t, "words", Excerpt{Source: paper, Loc: Loc{Page: 1, Paragraph: 1}, Quote: "甲", Span: Span{0, 1}})
	l.quote(t, "cell", Excerpt{Source: scan, Loc: Loc{Page: 1, Paragraph: 1, Table: &CellAt{RowHeader: "A", ColHeader: "值"}}, Quote: "2", Span: Span{2, 3}, Corrected: &Corrected{"A 2"}})
	l.draft(t, "c", 0, statement("association", l.cite("support", "words", "cell")...), Statistic{Kind: "coef", Value: "2", Unit: "raw", Passage: l.passage["cell"], ValueSpan: Span{0, 1}})
	l.adopt(t, "c")
	l.amend(t, "paper", "words")
	refused(t, l.settle(t, l.claim["c"], Kept, Parts{[]int{1}, []int{0}}, 1), "table_unverified")
	must(t, l.settle(t, l.claim["c"], Kept, Parts{[]int{1}, nil}, 1))
}

// The edition that a correction points at is looked up before anything is
// compared with it.
func TestByDiff(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	one := l.write(t, "one", 0, []byte("甲\n"), "text", "preprint")
	l.write(t, "many", 0, []byte("甲\n乙\n"), "text", "preprint")
	l.write(t, "many", 1, []byte("甲\n丙\n"), "text", "preprint")
	last := l.write(t, "many", 2, []byte("丁\n丙\n"), "text", "published")
	quoted := l.quote(t, "q", Excerpt{Source: one, Loc: Loc{Page: 1, Paragraph: 1}, Quote: "甲", Span: Span{0, 1}})
	if quoted.Check != OK {
		t.Fatal(quoted.Check)
	}
	first := func(ref refs.Ref) (out refs.Ref) {
		must(t, l.Read(study, func(r *Reader) error {
			o, err := r.Version("source", ref.ID, 1)
			out = o.Ref
			return err
		}))
		return out
	}
	with := func(ref refs.Ref, change func(*refs.Ref)) refs.Ref { change(&ref); return ref }
	for _, id := range []string{"one", "many"} {
		own := first(l.source[id])
		for name, c := range map[string]struct {
			ref  refs.Ref
			want error
		}{
			"version zero":   {with(own, func(r *refs.Ref) { r.Version = 0 }), refs.ErrNotFound},
			"negative":       {with(own, func(r *refs.Ref) { r.Version = -1 }), refs.ErrNotFound},
			"no such one":    {with(own, func(r *refs.Ref) { r.Version = 9 }), refs.ErrNotFound},
			"digest":         {with(own, func(r *refs.Ref) { r.SHA256 = fmt.Sprintf("%064d", 0) }), refs.ErrDigest},
			"study":          {with(own, func(r *refs.Ref) { r.Study.ID = "other" }), refs.ErrStudy},
			"kind":           {l.passage["q"], refs.ErrKind},
			"nothing before": {own, nil},
		} {
			t.Run(id+" "+name, func(t *testing.T) {
				_, err := l.SetStatus(study, me, StatusRequest{RequestID: l.head("", 0).RequestID, ID: id, Status: Amended, Reason: "理由", Affected: Affected{ByDiff: &c.ref}})
				if c.want == nil {
					refused(t, err, "no_difference")
				} else {
					is(t, err, c.want)
				}
			})
		}
	}
	must(t, l.Read(study, func(r *Reader) error {
		for _, id := range []string{"one", "many"} {
			if lines, err := r.Lines("status", id); err != nil || len(lines) != 0 {
				t.Error("a refused request left a line", id, len(lines), err)
			}
		}
		return nil
	}))
	if len(l.reviews(t)) != 0 {
		t.Error("a refused request opened a review")
	}
	line, err := l.SetStatus(study, me, StatusRequest{RequestID: "good", ID: "many", Status: Amended, Reason: "理由", Affected: Affected{ByDiff: &last}})
	must(t, err)
	if line.Through != 2 || len(line.Affected) != 3 {
		t.Fatalf("%+v", line)
	}
	line, err = l.SetStatus(study, me, StatusRequest{RequestID: "article", ID: "one", Status: Amended, Reason: "理由", Affected: Affected{ByDiff: &last}})
	must(t, err)
	if line.Through != 1 || !slices.Equal(line.Impact.Passages, []refs.Ref{l.passage["q"]}) {
		t.Fatalf("%+v", line)
	}
}

// Two articles can be registered with the same file. A correction is about one
// of them.
func TestTwins(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	text := []byte("甲\n乙\n")
	all := Parts{Passages: []int{0}}
	for _, id := range []string{"a", "b"} {
		l.write(t, id, 0, text, "text", "other")
		l.quote(t, id, Excerpt{Source: l.source[id], Loc: Loc{Page: 1, Paragraph: 1}, Quote: "甲", Span: Span{0, 1}})
		l.draft(t, id, 0, statement("theoretical", l.cite("support", id)...))
		l.adopt(t, id)
	}
	for _, q := range []Affected{{Passages: []refs.Ref{l.passage["a"]}}, {All: true}} {
		line, err := l.SetStatus(study, me, StatusRequest{RequestID: l.head("", 0).RequestID, ID: "a", Status: Amended, Reason: "理由", Affected: q})
		must(t, err)
		equal(t, names(l.passage, line.Impact.Passages), []string{"a"})
		if c := line.Impact.Claims; len(c) != 1 || c[0].Claim != l.claim["a"] {
			t.Errorf("%+v", c)
		}
	}
	for _, r := range l.reviews(t) {
		if r.Target != l.claim["a"] {
			t.Errorf("a review of the other article: %+v", r)
		}
	}
	equal(t, l.admit(t, l.claim["a"], "support", all), []string{"review_open", "passage_affected"})
	equal(t, l.admit(t, l.claim["b"], "support", all), []string{})
	state := func(ref refs.Ref) (s string) {
		must(t, l.Read(study, func(r *Reader) error {
			m, err := r.States(study, []refs.Ref{ref})
			s = m[ref]
			return err
		}))
		return s
	}
	if a, b := state(l.source["a"]), state(l.source["b"]); a != Amended || b != Active {
		t.Error(a, b)
	}

	// Registering the same file again as a new version does not undo what is
	// known about its text. A new text starts clean.
	again := l.write(t, "a", 1, text, "text", "other")
	l.quote(t, "again", Excerpt{Source: again, Loc: Loc{Page: 1, Paragraph: 1}, Quote: "甲", Span: Span{0, 1}})
	equal(t, l.admit(t, l.passage["again"], "", Parts{}), []string{"passage_affected"})
	if s := state(again); s != Amended {
		t.Error("the same text is now", s)
	}
	better := l.write(t, "a", 2, []byte("甲\n丙\n"), "text", "other")
	l.quote(t, "better", Excerpt{Source: better, Loc: Loc{Page: 1, Paragraph: 1}, Quote: "甲", Span: Span{0, 1}})
	equal(t, l.admit(t, l.passage["better"], "", Parts{}), []string{})
	if s := state(better); s != Active {
		t.Error("the new text is", s)
	}
	_, err := l.SetStatus(study, me, StatusRequest{RequestID: "restore", ID: "a", Status: Active, Reason: "理由", Affected: Affected{All: true}})
	must(t, err)
	if s := state(again); s != Active {
		t.Error("the restored text is", s)
	}
	// A retraction is about the article, whichever text of it was quoted.
	_, err = l.SetStatus(study, me, StatusRequest{RequestID: "retract", ID: "a", Status: Retracted, Reason: "理由", Affected: Affected{Passages: []refs.Ref{l.passage["better"]}}})
	must(t, err)
	if a, b := state(again), state(better); a != Retracted || b != Retracted {
		t.Error("retracted, and yet", a, b)
	}
}

// asked records which references a correction asks about.
type asked struct {
	of   []refs.Ref
	uses []Use
}

func (a *asked) Uses(_ refs.Study, of []refs.Ref) (out []Use, err error) {
	a.of = of
	for more := true; more; {
		more = false
		for _, u := range a.uses {
			if slices.Contains(of, u.Of) && !slices.Contains(out, u) {
				out, of, more = append(out, u), append(slices.Clone(of), u.User), true
			}
		}
	}
	return out, nil
}

// A model refers to one version of a claim. A later version, which only says
// how it is measured, does not take the model out of reach.
func TestEveryVersion(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	for id, x := range map[string]string{"paper": "甲", "rest": "乙"} {
		l.write(t, id, 0, []byte(x), "text", "other")
		l.quote(t, x, Excerpt{Source: l.source[id], Loc: Loc{Page: 1, Paragraph: 1}, Quote: x, Span: Span{0, 1}})
	}
	l.draft(t, "c", 0, statement("theoretical", l.cite("support", "甲")...))
	l.adopt(t, "c")
	second := l.claim["c"]
	o, err := l.SetMeasurable(study, me, MeasurableRequest{l.head("c", 2), new("量表"), "yes"})
	must(t, err)
	third := o.Ref
	object := func(kind string) refs.Ref { return refs.Ref{Study: study, Kind: kind, ID: kind, Version: 1} }
	source := &asked{uses: []Use{{User: object("model"), Element: "e1", Of: second}, {User: object("measure"), Of: object("model")}}}
	l.Impact = source
	line := l.amend(t, "paper", "甲")
	for _, ref := range []refs.Ref{second, third, l.passage["甲"]} {
		if !slices.Contains(source.of, ref) {
			t.Error("not asked about", ref.Kind, ref.Version)
		}
	}
	equal(t, users(line.Impact.Indirect), []string{"measure", "model"})
	if all := l.reviews(t); len(all) != 1 || all[0].Target != third || len(line.Impact.Claims) != 1 {
		t.Errorf("one adoption needs one review: %+v", all)
	}
	// A version that rests on something else is not in question.
	l.draft(t, "c", 3, statement("theoretical", l.cite("support", "乙")...))
	l.adopt(t, "c")
	l.amend(t, "paper", "甲")
	for _, ref := range source.of {
		if ref.Kind == "claim" && ref.Version > 3 {
			t.Error("asked about an unaffected version", ref.Version)
		}
	}
}
