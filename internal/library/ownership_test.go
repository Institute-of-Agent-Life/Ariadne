package library

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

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
		by, at := tx.By(), tx.At()
		_, err := tx.Append("review", refs.Sole, func(seq int) any {
			return ReviewLine{Seq: seq, Kind: Settled, Target: number, State: Kept, Settles: []int{1}, Keep: &Parts{[]int{2}, []int{0}}, Reason: "理由", By: &by, At: &at}
		})
		return err
	})
	must(t, err)
	equal(t, l.admit(t, number, "support", Parts{[]int{2}, []int{0}}), []string{"not_kept"})
}

// Two reviews with one number could be settled at once, so nobody settles or uses
// anything while a log is numbered like that.
func TestMisnumbered(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	number, _ := l.number(t)
	l.draft(t, "other", 0, statement("association", l.cite("support", "p0", "p2")...))
	l.adopt(t, "other")
	l.amend(t, "paper", "p0")
	reviews := l.reviews(t)
	if len(reviews) != 2 {
		t.Fatalf("%+v", reviews)
	}
	settle := func(target refs.Ref, seq int) error {
		_, err := l.Settle(study, me, ReviewRequest{l.head("", 0).RequestID, target, 2, []int{seq}, Kept, Parts{Passages: []int{map[bool]int{true: 2, false: 1}[target == number]}}, "重读原文"})
		return err
	}
	admit := func(target refs.Ref) error {
		return l.Read(study, func(r *Reader) error {
			_, err := r.Admissible(target, "support", Parts{Passages: []int{0}})
			return err
		})
	}
	file := l.dir + "/library/" + study.Dir() + "/reviews.jsonl"
	good, err := os.ReadFile(file)
	must(t, err)
	for _, bad := range []string{`"seq":1`, `"seq":3`, `"place":2`} {
		must(t, os.WriteFile(file, []byte(strings.Replace(string(good), `"seq":2`, bad, 1)), 0600))
		for _, x := range reviews {
			is(t, settle(x.Target, 1), refs.ErrDamaged)
			is(t, admit(x.Target), refs.ErrDamaged)
		}
	}
	must(t, os.WriteFile(file, good, 0600))
	must(t, settle(reviews[0].Target, 1))
	equal(t, l.admit(t, reviews[1].Target, "support", Parts{Passages: []int{1}}), []string{"review_open"})
}

// A line that does not say which claim it is about, or what became of it, may be
// the review that takes the claim out of use.
func TestDamagedReview(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	number, _ := l.number(t)
	l.amend(t, "paper", "p0")
	file := l.dir + "/library/" + study.Dir() + "/reviews.jsonl"
	check := func(kind string, changes map[string]any) {
		good, err := os.ReadFile(file)
		must(t, err)
		lines := strings.SplitAfter(strings.TrimSpace(string(good)), "\n")
		for name, value := range changes {
			var x map[string]any
			must(t, json.Unmarshal([]byte(lines[len(lines)-1]), &x))
			x[name] = value
			data, err := json.Marshal(x)
			must(t, err)
			must(t, os.WriteFile(file, append([]byte(strings.Join(lines[:len(lines)-1], "")), append(data, '\n')...), 0o600))
			must(t, l.Read(study, func(r *Reader) error {
				if v, err := r.Admissible(number, "support", Parts{Passages: []int{0}}); err != refs.ErrDamaged {
					t.Errorf("%s, %s: %+v %v", kind, name, v, err)
				}
				return nil
			}))
		}
		must(t, os.WriteFile(file, good, 0o600))
	}
	equal(t, l.admit(t, number, "support", Parts{Passages: []int{1}}), []string{"review_open"})
	check("opened", map[string]any{"target": l.passage["p0"], "state": "fine", "correction": nil, "extra": 1})
	must(t, l.settle(t, number, Kept, Parts{Passages: []int{1}}, 1))
	equal(t, l.admit(t, number, "support", Parts{Passages: []int{1}}), []string{})
	check("settled", map[string]any{"target": nil, "state": "fine", "settles": []int{}, "keep": nil, "by": nil, "at": nil})
}

// Each kind of line has what it is written with and nothing of the other kind, and
// one settles what was opened before it about the same claim. Whoever decides reads
// all of them or none. Whoever shows them still has the sound ones.
func TestReviewLines(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	number, _ := l.number(t)
	l.draft(t, "other", 0, statement("association", l.cite("support", "p0", "p2")...))
	l.adopt(t, "other")
	l.amend(t, "paper", "p0")
	seq := func(target refs.Ref) int {
		return 1 + slices.IndexFunc(l.reviews(t), func(x ReviewLine) bool { return x.Target == target })
	}
	mine, others := seq(number), seq(l.claim["other"])
	must(t, l.settle(t, number, Kept, Parts{Passages: []int{1}, Statistics: []int{0}}, mine))
	must(t, l.settle(t, l.claim["other"], Revised, Parts{}, others))
	if got := l.reviews(t); len(got) != 4 || len(unsettled(got)) != 0 {
		t.Fatalf("what the core wrote is not read back: %+v", got)
	}
	file := l.dir + "/library/" + study.Dir() + "/reviews.jsonl"
	good, err := os.ReadFile(file)
	must(t, err)
	lines := strings.SplitAfter(strings.TrimSuffix(string(good), "\n"), "\n")
	line := func(i int) (x map[string]any) { must(t, json.Unmarshal([]byte(lines[i]), &x)); return x }
	opened, settled, revised := line(mine-1), line(2), line(3)
	gone := any(json.RawMessage(nil))
	type member struct {
		name  string
		value any
	}
	check := func(name string, i int, text string, want ...int) {
		t.Helper()
		all := slices.Clone(lines)
		all[i] = text + "\n"
		all[3] = strings.TrimSuffix(all[3], "\n") + "\n"
		must(t, os.WriteFile(file, []byte(strings.Join(all, "")), 0o600))
		must(t, l.Read(study, func(r *Reader) error {
			if _, err := r.Reviews(); err != refs.ErrDamaged {
				t.Errorf("%s passes: %v", name, err)
			}
			if _, err := r.Admissible(number, "support", Parts{Passages: []int{1}}); err != refs.ErrDamaged {
				t.Errorf("%s: the claim is judged by it: %v", name, err)
			}
			got, lost, err := r.LegibleReviews()
			if err != nil || !slices.Equal(lost, want) || len(got)+len(lost) != 4 {
				t.Errorf("%s: %+v without %v, %v", name, got, lost, err)
			}
			return nil
		}))
	}
	for _, c := range []struct {
		of      map[string]any
		at      int
		changes []member
	}{
		{opened, mine, []member{{"settles", []int{mine}}, {"keep", Parts{}}, {"reason", "理由"}, {"by", me}, {"at", "2026-01-02T00:00:00Z"},
			{"settles", nil}, {"settles", []int{}}, {"keep", nil}, {"reason", nil}, {"reason", ""}, {"by", nil}, {"at", nil},
			{"correction", gone}, {"correction", map[string]any{}}, {"correction", number}, {"passages", gone}, {"passages", nil}, {"passages", []any{}}, {"passages", []any{nil}}, {"passages", []any{map[string]any{}}}, {"passages", []refs.Ref{number}}}},
		{settled, 3, []member{{"correction", opened["correction"]}, {"passages", opened["passages"]}, {"reason", gone}, {"reason", " "}, {"reason", nil}, {"settles", gone}, {"settles", nil},
			{"settles", []int{mine, mine}}, {"settles", []int{mine, 3}}, {"settles", []int{4}}, {"settles", []int{0}}, {"keep", gone}, {"keep", map[string]any{}}, {"keep", map[string]any{"passages": []int{1}}}, {"keep", Parts{}},
			{"correction", nil}, {"passages", nil}, {"passages", []any{}}, {"settles", []int{-1}}, {"keep", nil}, {"keep", Parts{Passages: []int{1, 1}, Statistics: []int{0}}},
			{"keep", Parts{Passages: []int{1}, Statistics: []int{0, 0}}}, {"keep", Parts{Passages: []int{-1}}}, {"keep", Parts{Passages: []int{1, 9}}}, {"keep", Parts{Passages: []int{1}, Statistics: []int{1}}},
			{"target", l.claim["other"]}, {"by", gone}, {"by", map[string]any{}}, {"by", bot}, {"at", gone}, {"at", nil}, {"at", time.Time{}}}},
		{revised, 4, []member{{"settles", []int{mine}}, {"keep", Parts{Passages: []int{1}}}, {"state", Kept}}},
	} {
		for _, m := range c.changes {
			x := maps.Clone(c.of)
			if x[m.name] = m.value; reflect.DeepEqual(m.value, gone) {
				delete(x, m.name)
			}
			text, err := json.Marshal(x)
			must(t, err)
			check(fmt.Sprintf("line %d with %s %v", c.at, m.name, m.value), c.at-1, string(text), c.at)
		}
	}
	settled["seq"] = 5
	twice, err := json.Marshal(settled)
	must(t, err)
	// Half a line may have been a correction, or the word that ended one. What is
	// settled cannot be settled again.
	for _, tail := range []string{`{"seq":5,"kind":"opened"`, "{", string(twice) + "\n"} {
		must(t, os.WriteFile(file, append(slices.Clone(good), tail...), 0o600))
		must(t, l.Read(study, func(r *Reader) error {
			if _, err := r.Reviews(); err != refs.ErrDamaged {
				t.Errorf("%s is passed over: %v", tail, err)
			}
			got, lost, err := r.LegibleReviews()
			if err != nil || len(got) != 4 || !slices.Equal(lost, []int{5}) {
				t.Errorf("%+v without %v, %v", got, lost, err)
			}
			return nil
		}))
	}
	// Parts that the claim does not have.
	x := maps.Clone(settled)
	x["keep"] = Parts{Passages: []int{1, 9}}
	text, err := json.Marshal(x)
	must(t, err)
	must(t, os.WriteFile(file, []byte(strings.Join(lines[:2], "")+string(text)+"\n"), 0o600))
	must(t, l.Read(study, func(r *Reader) error {
		_, err := r.Admissible(number, "support", Parts{Passages: []int{1}})
		is(t, err, refs.ErrDamaged)
		return nil
	}))
}

// What a review may keep is what the next one would accept: not what an earlier one
// let go, nor a number whose row is not known.
func TestDue(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	number, coef := l.number(t)
	early := number // stays adopted, and waits on its own
	scan := l.article(t, "scan", 0, "sources/s7.pdf", "pdf", "other")
	l.quote(t, "cell", Excerpt{Source: scan, Loc: Loc{Page: 1, Paragraph: 1, Table: &CellAt{RowHeader: "A", ColHeader: "值"}}, Quote: "2", Span: Span{2, 3}, Corrected: &Corrected{"A 2"}})
	l.draft(t, "number", number.Version, statement("association", l.cite("support", "p0", "p1", "p2", "cell")...), coef,
		Statistic{Kind: "coef", Value: "2", Unit: "raw", Passage: l.passage["cell"], ValueSpan: Span{0, 1}})
	l.adopt(t, "number")
	number = l.claim["number"]
	due := func() []Due {
		t.Helper()
		var out []Due
		must(t, l.Read(study, func(r *Reader) error {
			got, lost, err := r.Due()
			if len(lost) > 0 {
				t.Error(lost)
			}
			out = got
			return err
		}))
		return out
	}
	reasons := func(list []Verdict) (out [][]string) {
		for _, v := range list {
			if v.OK != (len(v.Reasons) == 0) {
				t.Error(v)
			}
			out = append(out, v.Reasons)
		}
		return out
	}
	equal(t, due(), []Due{})
	l.amend(t, "paper", "p0")
	l.amend(t, "paper", "p0")
	got := due()
	if len(got) != 2 || got[0].Target != early || !slices.Equal(got[0].Settles, []int{1, 3}) || !slices.Equal(got[0].With, []int{1}) ||
		got[1].Target != number || !slices.Equal(got[1].Settles, []int{2, 4}) || !slices.Equal(got[1].With, []int{1, 3}) {
		t.Fatalf("%+v", got)
	}
	equal(t, reasons(got[1].Passages), [][]string{{"passage_affected"}, {}, {}, {}})
	equal(t, reasons(got[1].Statistics), [][]string{{}, {"table_unverified"}})
	refused(t, l.settle(t, number, Kept, Parts{[]int{3}, []int{1}}, 2, 4), "table_unverified")
	must(t, l.settle(t, number, Kept, Parts{[]int{2, 3}, nil}, 2, 4))
	l.amend(t, "paper", "p2")
	got = due()
	if len(got) != 2 || !slices.Equal(got[0].Settles, []int{1, 3, 6}) || got[1].Target != number || !slices.Equal(got[1].Settles, []int{7}) {
		t.Fatalf("%+v", got)
	}
	equal(t, reasons(got[1].Passages), [][]string{{"passage_affected", "not_kept"}, {"not_kept"}, {"passage_affected"}, {}})
	equal(t, reasons(got[1].Statistics), [][]string{{"not_kept"}, {"not_kept", "table_unverified"}})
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
				_, err := l.SetStatus(study, me, StatusRequest{RequestID: l.head("", 0).RequestID, ID: id, Target: new(l.source[id]), Status: Amended, Reason: "理由", Affected: Affected{ByDiff: &c.ref}})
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
	line, err := l.SetStatus(study, me, StatusRequest{RequestID: "good", ID: "many", Target: new(l.source["many"]), Status: Amended, Reason: "理由", Affected: Affected{ByDiff: &last}})
	must(t, err)
	if line.Through != 2 || len(line.Affected) != 3 {
		t.Fatalf("%+v", line)
	}
	line, err = l.SetStatus(study, me, StatusRequest{RequestID: "article", ID: "one", Target: new(l.source["one"]), Status: Amended, Reason: "理由", Affected: Affected{ByDiff: &last}})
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
		line, err := l.SetStatus(study, me, StatusRequest{RequestID: l.head("", 0).RequestID, ID: "a", Target: new(l.source["a"]), Status: Amended, Reason: "理由", Affected: q})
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
	_, err := l.SetStatus(study, me, StatusRequest{RequestID: "restore", ID: "a", Target: new(l.source["a"]), Status: Active, Reason: "理由", Affected: Affected{All: true}})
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

// Each adoption of a claim is reviewed by itself. What the researcher keeps of
// one says nothing about the other, and both can be settled.
func TestTwoAdoptions(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.write(t, "paper", 0, []byte("甲\n乙\n丙\n"), "text", "other")
	for i, x := range []string{"甲", "乙", "丙"} {
		l.quote(t, x, Excerpt{Source: l.source["paper"], Loc: Loc{Page: 1, Paragraph: i + 1}, Quote: x, Span: Span{0, 1}})
	}
	l.draft(t, "c", 0, statement("theoretical", l.cite("support", "甲", "乙")...))
	l.adopt(t, "c")
	first := l.claim["c"]
	l.draft(t, "c", 2, statement("theoretical", l.cite("support", "甲", "丙")...))
	l.adopt(t, "c")
	second := l.claim["c"]
	line := l.amend(t, "paper", "甲")
	all := l.reviews(t)
	if len(all) != 2 || all[0].Target != first || all[1].Target != second || len(line.Impact.Claims) != 2 {
		t.Fatalf("%+v %+v", all, line.Impact.Claims)
	}
	kept := Parts{Passages: []int{1}}
	is(t, l.settle(t, second, Kept, kept, 1), refs.ErrInvalid) // the review of the other one
	must(t, l.settle(t, second, Kept, kept, 2))
	equal(t, l.admit(t, second, "support", kept), []string{})
	equal(t, l.admit(t, first, "support", kept), []string{"review_open"})
	must(t, l.settle(t, first, Kept, kept, 1))
	for _, ref := range []refs.Ref{first, second} {
		equal(t, l.admit(t, ref, "support", kept), []string{})
		equal(t, l.admit(t, ref, "support", Parts{Passages: []int{0}}), []string{"passage_affected", "not_kept"})
	}
	// Giving one of them up leaves the other.
	l.amend(t, "paper", "丙")
	must(t, l.settle(t, second, Revised, Parts{}, 5))
	equal(t, l.admit(t, second, "support", kept), []string{Revised, "passage_affected", "not_kept"})
	equal(t, l.admit(t, first, "support", kept), []string{})
	var decided []refs.Decided
	must(t, l.Read(study, func(r *Reader) (err error) { decided, err = r.Decisions("claim", "c"); return err }))
	n := 0
	for _, d := range decided {
		if d.Kind == "review" {
			n++
			if d.Supersedes != nil {
				t.Error("one review takes back another", d.Value)
			}
		}
	}
	if n != 3 {
		t.Error("decisions about reviews:", n)
	}
	// Nobody rests on a draft. It is named, and there is nothing to review.
	l.draft(t, "c", 4, statement("theoretical", l.cite("support", "甲")...))
	line = l.amend(t, "paper", "甲")
	if s := line.Impact.Claims; len(s) != 3 || s[2].Claim != l.claim["c"] || s[2].State != NeedsReview {
		t.Errorf("%+v", s)
	}
	for _, r := range l.reviews(t) {
		if r.Target == l.claim["c"] {
			t.Errorf("a review of a draft: %+v", r)
		}
	}
}

// Two numbers can be equal in every word. Keeping one of them keeps that one.
func TestTwinNumbers(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	_, coef := l.number(t)
	l.draft(t, "twins", 0, statement("association", l.cite("support", "p0", "p1", "p2")...), coef, coef)
	l.adopt(t, "twins")
	l.amend(t, "paper", "p0")
	twins := l.claim["twins"]
	for _, r := range l.reviews(t) {
		if r.Target == twins {
			must(t, l.settle(t, twins, Kept, Parts{[]int{1, 2}, []int{0}}, r.Seq))
		}
	}
	equal(t, l.admit(t, twins, "support", Parts{[]int{1}, []int{0}}), []string{})
	equal(t, l.admit(t, twins, "support", Parts{[]int{1}, []int{1}}), []string{"not_kept"})
	equal(t, l.admit(t, twins, "support", Parts{[]int{2}, []int{1}}), []string{"not_kept"})
	// Nor does the next review bring the other one back.
	l.amend(t, "paper", "p2")
	all := l.reviews(t)
	next := all[len(all)-1]
	if next.Target != twins {
		t.Fatalf("%+v", next)
	}
	refused(t, l.settle(t, twins, Kept, Parts{[]int{1}, []int{1}}, next.Seq), "not_kept")
	must(t, l.settle(t, twins, Kept, Parts{[]int{1}, []int{0}}, next.Seq))
}

// A correction holds for the place, however the next quote names it.
func TestOnePlace(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.article(t, "scan", 0, "sources/s7.pdf", "pdf", "other")
	l.write(t, "page", 0, []byte("<p>5</p><p>6</p><table><tr><th>x<th>a<th>b<tr><th>r<td colspan=2>5</td></table>"), "html", "other")
	at := func(source string, loc Loc, quote string) Excerpt {
		x := Excerpt{Source: l.source[source], Loc: loc, Quote: quote, Span: Span{0, 1}}
		if source == "scan" {
			x.Corrected = &Corrected{"7"}
		}
		return x
	}
	cell := func(row, col int, head string) *CellAt { return &CellAt{1, row, col, "r", head} }
	number := 3
	for _, c := range []struct {
		name, source string
		corrected    Loc
		same         []Loc // other names of the place
		other        []Loc
		quote        string
	}{
		{"scan", "scan", Loc{Page: 1, Paragraph: 1}, []Loc{{Page: 1, Paragraph: 2}, {Page: 1}, {Page: 1, Table: cell(3, 3, "a")}}, nil, "7"},
		{"cell", "page", Loc{Page: 1, Table: cell(1, 1, "a")}, []Loc{{Page: 1, Paragraph: number, Table: cell(1, 1, "a")}, {Page: 1, Table: cell(1, 2, "b")}}, []Loc{{Page: 1, Paragraph: 1}}, "5"},
		{"paragraph", "page", Loc{Page: 1, Paragraph: 1}, []Loc{{Page: 1, Paragraph: 1, Figure: new("1")}}, nil, "5"},
	} {
		if p := l.quote(t, c.name, at(c.source, c.corrected, c.quote)); p.Check != OK || p.Place == nil {
			t.Fatal(c.name, p.Check, p.Place)
		}
		l.amend(t, c.source, c.name)
		for i, loc := range c.same {
			if p := l.quote(t, "same", at(c.source, loc, c.quote)); p.Check != OK {
				t.Errorf("%s %d: %s", c.name, i, p.Check)
			}
			equal(t, l.admit(t, l.passage["same"], "", Parts{}), []string{"passage_affected"})
		}
		for _, loc := range c.other {
			l.quote(t, "other", at(c.source, loc, c.quote))
			equal(t, l.admit(t, l.passage["other"], "", Parts{}), []string{})
		}
	}
	// What is not in the original cannot be quoted, and nobody can correct it.
	for name, loc := range map[string]Loc{
		"no such cell":  {Page: 1, Paragraph: 2, Table: cell(7, 7, "a")},
		"a header":      {Page: 1, Paragraph: 2, Table: cell(0, 1, "a")},
		"no such table": {Page: 1, Paragraph: 2, Table: &CellAt{2, 1, 1, "r", "a"}},
		"no paragraph":  {Page: 1, Paragraph: 9},
		"no page":       {Page: 2, Paragraph: 1},
	} {
		if p := l.quote(t, "nowhere", at("page", loc, "6")); p.Check != QuoteMismatch || p.Place != nil {
			t.Errorf("%s: %s %v", name, p.Check, p.Place)
		}
		equal(t, l.admit(t, l.passage["nowhere"], "", Parts{}), []string{QuoteMismatch})
		_, err := l.SetStatus(study, me, StatusRequest{RequestID: l.head("", 0).RequestID, ID: "page", Status: Amended, Reason: "理由", Affected: Affected{Passages: []refs.Ref{l.passage["nowhere"]}}})
		is(t, err, refs.ErrInvalid)
	}
	// A page without any table, and one that is named all the same.
	l.write(t, "plain", 0, []byte("<p>5</p>"), "html", "other")
	if p := l.quote(t, "invented", at("plain", Loc{Page: 1, Paragraph: 1, Table: cell(1, 1, "a")}, "5")); p.Check != QuoteMismatch || p.Place != nil {
		t.Error("a cell of no table:", p.Check, p.Place)
	}
}

// A new edition that changes a wide cell changes one place, and reaches the
// quotes of each of its columns.
func TestWideCellCorrected(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	table := func(id string, base int, value string) refs.Ref {
		return l.write(t, id, base, []byte("<table><tr><th>x<th>a<th>b<th>c<tr><th>r<td colspan=2>"+value+"<td>1</table>"), "html", "other")
	}
	old := table("s", 0, "5")
	quote := func(name string, col int, text string) {
		l.quote(t, name, Excerpt{Source: old, Loc: Loc{Page: 1, Table: &CellAt{1, 1, col, "r", name}}, Quote: text, Span: Span{0, 1}})
	}
	quote("a", 1, "5")
	quote("b", 2, "5")
	quote("c", 3, "1")
	next := table("s", 1, "6")
	line, err := l.SetStatus(study, me, StatusRequest{RequestID: "diff", ID: "s", Target: &next, Status: Amended, Reason: "理由", Affected: Affected{ByDiff: &next}})
	must(t, err)
	equal(t, names(l.passage, line.Impact.Passages), []string{"a", "b"})
	if len(line.Affected) != 1 || line.Affected[0].Cell != [3]int{1, 1, 1} {
		t.Errorf("%+v", line.Affected)
	}
	// Two cells that say what one said before are no change of the words.
	split := l.write(t, "split", 0, []byte("<table><tr><th>x<th>a<th>b<th>c<tr><th>r<td>5<td>5<td>1</table>"), "html", "other")
	must(t, l.Read(study, func(r *Reader) error {
		c, err := r.Changes(old, split)
		if len(c.Cells) != 0 {
			t.Error(c.Cells)
		}
		return err
	}))
}

// A correction of one place takes nothing back from the withdrawal of another.
func TestWithdrawalStands(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	source := l.write(t, "s", 0, []byte("甲\n乙\n"), "text", "other")
	for i, x := range []string{"甲", "乙"} {
		l.quote(t, x, Excerpt{Source: source, Loc: Loc{Page: 1, Paragraph: i + 1}, Quote: x, Span: Span{0, 1}})
	}
	for _, c := range []struct{ status, place, state string }{
		{Retracted, "甲", Retracted}, {Amended, "乙", Retracted}, {Active, "乙", Retracted}, {Active, "甲", Active},
	} {
		_, err := l.SetStatus(study, me, StatusRequest{RequestID: l.head("", 0).RequestID, ID: "s", Status: c.status, Reason: "理由", Affected: Affected{Passages: []refs.Ref{l.passage[c.place]}}})
		must(t, err)
		must(t, l.Read(study, func(r *Reader) error {
			states, err := r.States(study, []refs.Ref{source})
			_, hidden := r.Visible([]Allowed{{Source: source, Level: "metadata"}}, "excerpt")
			if states[source] != c.state || (hidden != nil) != (c.state == Retracted) {
				t.Errorf("%s %s: the source is %s, %v", c.status, c.place, states[source], hidden)
			}
			return err
		}))
		want := map[string][]string{Retracted: {"passage_affected"}, Active: {}}[c.state]
		equal(t, l.admit(t, l.passage["甲"], "", Parts{}), want)
	}
}
