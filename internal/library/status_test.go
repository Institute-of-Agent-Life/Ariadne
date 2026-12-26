package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestP10_R04_09_Component(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	s, _ := script()
	want := s.Expected.Literature
	must(t, l.Read(study, func(r *Reader) error {
		w, err := r.Works()
		must(t, err)
		if w.Articles != want.Articles || w.Independent != want.Independent {
			t.Errorf("%+v", w)
		}
		equal(t, w.Work, want.Work)
		for id, paragraphs := range want.Changed {
			c, err := r.Changes(l.source[id], l.source["s2"])
			must(t, err)
			got := []int{}
			for _, x := range c.Paragraphs {
				if x.Old == nil || x.New == nil || x.Old.Text == x.New.Text {
					t.Errorf("%s: %+v", id, x)
					continue
				}
				got = append(got, x.Old.Paragraph)
			}
			equal(t, got, paragraphs)
		}
		return nil
	}))
	// A relation that joins two works makes them one.
	x := decode[Source](t, l.latest(t, "source", "s8"))
	_, err := l.AddSource(study, me, SourceRequest{l.head("s8", 1), Article{Title: "s8", Edition: "other", File: x.File, Relations: []Relation{{"shares_data", l.source["s6"]}}}})
	must(t, err)
	must(t, l.Read(study, func(r *Reader) error {
		w, err := r.Works()
		if w.Independent != want.Independent-1 || w.Work["s8"] != "s6" {
			t.Errorf("%+v", w)
		}
		return err
	}))
	for name, r := range map[string]Relation{"kind": {"cites", l.source["s1"]}, "itself": {"corrects", l.source["s8"]}} {
		if _, err := l.AddSource(study, me, SourceRequest{l.head("s8", 2), Article{Title: "s8", Edition: "other", File: x.File, Relations: []Relation{r}}}); err == nil {
			t.Error("accepted", name)
		}
	}
}

func TestChanges(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	old := l.write(t, "a", 0, []byte("一\n二\n二\n三\n四\n"), "text", "preprint")
	new := l.write(t, "b", 0, []byte("零\n一\n\n二\n三\n五\n"), "text", "published")
	table := func(id, value string) refs.Ref {
		return l.write(t, id, 0, []byte("<p>甲</p><table><tr><th>期<th>值<tr><th>短<td>"+value+"<tr><th>长<td>1</table>"), "html", "other")
	}
	c, d := table("c", "1"), table("d", "2")
	scan := l.article(t, "scan", 0, "sources/s7.pdf", "pdf", "other")
	must(t, l.Read(study, func(r *Reader) error {
		x, err := r.Changes(old, new)
		must(t, err)
		text := func(a *At) string {
			if a == nil {
				return ""
			}
			return a.Text
		}
		var got [][2]string
		for _, p := range x.Paragraphs {
			got = append(got, [2]string{text(p.Old), text(p.New)})
		}
		equal(t, got, [][2]string{{"", "零"}, {"二", ""}, {"四", "五"}})
		x, err = r.Changes(c, d)
		must(t, err)
		equal(t, x, Changes{Paragraphs: []Changed{}, Cells: [][3]int{{1, 1, 1}}})
		_, err = r.Changes(old, scan)
		refused(t, err, "page_without_text")
		return nil
	}))
}

// The same line many times in both editions costs too much to pair up.
func TestRepeats(t *testing.T) {
	t.Parallel()
	list := func(n int) []At { return slices.Repeat([]At{{Page: 1, Paragraph: 1, Text: "1"}}, n) }
	for _, n := range []int{1, 5, 200} {
		if pairs, err := align(list(n), list(2*n)); err != nil || len(pairs) != n {
			t.Error(n, len(pairs), err)
		}
	}
	_, err := align(list(1<<12), list(1<<12+1))
	is(t, err, ErrTooLarge)
}

// models answers from the script which objects rest on which, as the package
// that keeps the models will.
type models struct {
	*lab
	t *testing.T
}

func (m *models) ref(name string) refs.Ref {
	kind := map[string]string{"path": "model"}[name]
	if kind == "" {
		kind = name
	}
	return refs.Ref{Study: study, Kind: kind, ID: name, Version: 1}
}

func (m *models) Uses(_ refs.Study, of []refs.Ref) ([]Use, error) {
	for _, dir := range []string{"library/", "models/"} {
		f, err := os.Open(m.dir + "/" + dir + study.Dir() + "/.lock")
		must(m.t, err)
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
			m.t.Error("asked without the lock of", dir)
		}
		f.Close()
	}
	s, err := script()
	must(m.t, err)
	uses := s.Literature.Uses
	out := []Use{}
	for more := true; more; {
		more = false
		for _, user := range slices.Sorted(maps.Keys(uses)) {
			for _, name := range uses[user] {
				ref := m.ref(name)
				if _, model := uses[name]; !model {
					if ref = m.passage[name]; ref.ID == "" {
						ref = m.claim[name]
					}
				}
				use := Use{User: m.ref(user), Of: ref}
				if slices.Contains(of, ref) && !slices.Contains(out, use) {
					out, of, more = append(out, use), append(of, use.User), true
				}
			}
		}
	}
	return out, nil
}

func users(list []Use) []string {
	out := []string{}
	for _, u := range list {
		if !slices.Contains(out, u.User.ID) {
			out = append(out, u.User.ID)
		}
	}
	slices.Sort(out)
	return out
}

// correct replays a correction of the script.
func (l *lab) correct(t *testing.T, i int) StatusLine {
	t.Helper()
	s, _ := script()
	c := s.Literature.Corrections[i]
	q := StatusRequest{RequestID: l.head("", 0).RequestID, ID: c.Source, Target: new(l.source[c.Source]), Status: c.Status, Reason: c.Reason}
	if q.Status == "" {
		q.Status = Amended
	}
	if c.By_Diff != "" {
		q.Affected.ByDiff = new(l.source[c.By_Diff])
	}
	for _, name := range c.Passages {
		q.Affected.Passages = append(q.Affected.Passages, l.passage[name])
	}
	line, err := l.SetStatus(study, me, q)
	must(t, err)
	again, err := l.SetStatus(study, me, q)
	must(t, err)
	equal(t, again, line)
	return line
}

func (l *lab) reviews(t testing.TB) (out []ReviewLine) {
	t.Helper()
	must(t, l.Read(study, func(r *Reader) (err error) { out, err = r.Reviews(); return err }))
	return out
}

func (l *lab) settle(t testing.TB, target refs.Ref, state string, keep Parts, seq ...int) error {
	t.Helper()
	_, err := l.Settle(study, me, ReviewRequest{l.head("", 0).RequestID, target, len(l.reviews(t)), seq, state, keep, "重读原文"})
	return err
}

// A line that does not say what it is about may be a withdrawal, so neither the
// source nor what it says passes for sound.
func TestDamagedCorrection(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	number, _ := l.number(t)
	l.amend(t, "paper", "p1")
	l.write(t, "other", 0, []byte("另一篇\n"), "text", "preprint")
	l.write(t, "paper", 1, []byte("甲\n系数 0.42\n丙\n丁\n"), "text", "published") // no correction reaches it
	place := func(source, file string) []Position {
		return []Position{{Source: source, File: l.file(t, l.source[file]), Page: 1, Paragraph: 2}}
	}
	good := *decode[Passage](t, l.latest(t, "passage", l.passage["p1"].ID)).Place
	file := filepath.Join(l.dir, "library", study.Dir(), "sources", "paper", "status.jsonl")
	line, err := os.ReadFile(file)
	must(t, err)
	for name, set := range map[string]map[string]any{"affected": {"affected": nil}, "through": {"through": 0}, "at": {"at": nil}, "extra": {"extra": 1},
		"another source": {"affected": []Position{{Source: "other", File: good.File, Page: 1, Paragraph: 2}}},
		"another file":   {"affected": place("paper", "other")}, "one of two files": {"affected": append(place("paper", "other"), good)},
		"the file of a later version": {"affected": place("paper", "paper")}, "a later version": {"through": 3}} {
		var x map[string]any
		must(t, json.Unmarshal(line, &x))
		maps.Copy(x, set)
		data, err := json.Marshal(x)
		must(t, err)
		must(t, os.WriteFile(file, append(data, '\n'), 0o600))
		must(t, l.Read(study, func(r *Reader) error {
			if _, err := r.standing(l.source["paper"]); err != refs.ErrDamaged {
				t.Errorf("%s: the source: %v", name, err)
			}
			if _, err := r.Admissible(l.passage["p2"], "", Parts{}); err != refs.ErrDamaged {
				t.Errorf("%s: a passage: %v", name, err)
			}
			if _, err := r.Admissible(number, "support", Parts{Passages: []int{2}}); err != refs.ErrDamaged {
				t.Errorf("%s: a claim: %v", name, err)
			}
			if _, err := r.standing(l.source["other"]); err != nil {
				t.Errorf("%s: the other source: %v", name, err)
			}
			return nil
		}))
	}
}

// A correction may name the files of all versions that it reaches, and what it was
// about stays with a file that a later version does not have.
func TestCorrectionAcrossVersions(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.number(t)
	l.write(t, "paper", 1, []byte("甲\n系数 0.43\n丙\n"), "text", "published")
	l.quote(t, "later", Excerpt{Source: l.source["paper"], Loc: Loc{Page: 1, Paragraph: 2}, Quote: "系数 0.43", Span: Span{0, 7}})
	l.amend(t, "paper", "p1", "later")
	l.write(t, "paper", 2, []byte("甲\n系数 0.44\n丙\n"), "text", "published")
	must(t, l.Read(study, func(r *Reader) error {
		for name, want := range map[string]bool{"p0": true, "p1": false, "later": false} {
			if v, err := r.Admissible(l.passage[name], "", Parts{}); err != nil || v.OK != want {
				t.Error(name, v, err)
			}
		}
		return nil
	}))
}

// Each place stands by itself, so a source is restored in part as long as somebody
// restored one of them and another is still withdrawn.
func TestCondition(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.number(t)
	paper := l.source["paper"]
	set := func(status string, names ...string) {
		t.Helper()
		q := StatusRequest{RequestID: l.head("", 0).RequestID, ID: "paper", Target: new(l.source["paper"]), Status: status, Reason: "理由", Affected: Affected{All: len(names) == 0}}
		for _, n := range names {
			q.Affected.Passages = append(q.Affected.Passages, l.passage[n])
		}
		_, err := l.SetStatus(study, me, q)
		must(t, err)
	}
	check := func(state string, restored bool, places ...string) {
		t.Helper()
		must(t, l.Read(study, func(r *Reader) error {
			got, err := r.Condition(paper)
			at := []string{}
			for _, p := range got.Places {
				at = append(at, fmt.Sprint(p.Paragraph, " ", p.State))
			}
			if err != nil || got.State != state || got.Restored != restored || !slices.Equal(at, places) {
				t.Errorf("%s %v %v, %v", got.State, got.Restored, at, err)
			}
			return nil
		}))
	}
	check(Active, false)
	set(Retracted, "p0", "p1")
	check(Retracted, false, "1 retracted", "2 retracted")
	set(Active, "p0")
	check(Retracted, true, "1 active", "2 retracted")
	set(Amended, "p0")
	check(Retracted, false, "1 corrected", "2 retracted")
	set(Active, "p1")
	check(Amended, true, "1 corrected", "2 active")
	set(Active)
	check(Active, true, "1 active", "2 active")
	set(Retracted)
	check(Retracted, false, "0 retracted")
	set(Active, "p2") // the rest of the file is still withdrawn
	check(Retracted, true, "0 retracted", "3 active")
	equal(t, l.admit(t, l.passage["p2"], "", Parts{}), []string{})
	equal(t, l.admit(t, l.passage["p1"], "", Parts{}), []string{"passage_affected"})
}

func TestP10_R04_13_model_Impact(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	l.Impact = &models{l, t}
	s, _ := script()
	quotes, err := os.ReadDir(l.dir + "/library/" + study.Dir() + "/passages")
	must(t, err)
	for i, want := range s.Expected.Literature.Changes {
		got := l.correct(t, i).Impact
		equal(t, names(l.passage, got.Passages), want.Passages)
		equal(t, users(got.Direct), want.Direct)
		equal(t, users(got.Indirect), want.Indirect)
		equal(t, got.Manuscripts, []refs.Ref{})
		hints := []string{}
		for name, state := range want.Status {
			j := slices.IndexFunc(got.Claims, func(c ClaimState) bool { return c.Claim == l.claim[name] })
			if j < 0 && state != Unchanged || j >= 0 && got.Claims[j].State != state {
				t.Errorf("correction %d: %s is not %s: %+v", i, name, state, got.Claims)
			}
			if j >= 0 && got.Claims[j].Hint {
				hints = append(hints, name)
			}
		}
		equal(t, hints, want.Hints)
	}

	// Each correction opened its own review. The claim is usable again only
	// after the last of them, and only in the part that was kept.
	mixed := l.claim["mixed"]
	other := Parts{[]int{2}, nil}
	for i, review := range s.Literature.Reviews {
		equal(t, l.admit(t, mixed, "support", other), []string{"review_open"})
		seq := []int{}
		for _, line := range l.reviews(t) {
			if line.Kind == Opened && line.Target == mixed {
				seq = append(seq, line.Seq)
			}
		}
		if len(seq) != len(s.Literature.Reviews) {
			t.Fatal(seq)
		}
		must(t, l.settle(t, mixed, Kept, other, seq[review.Settles[0]-1]))
		equal(t, names(l.passage, []refs.Ref{decode[Claim](t, l.latest(t, "claim", "mixed")).Passages[2].Ref}), s.Expected.Literature.Changes[i].Kept)
	}
	equal(t, l.admit(t, mixed, "support", other), []string{})
	equal(t, l.admit(t, mixed, "support", Parts{[]int{0, 2}, nil}), []string{"passage_affected", "not_kept"})
	equal(t, l.admit(t, l.claim["stable"], "support", Parts{[]int{0}, nil}), []string{})
	equal(t, l.admit(t, l.claim["effect"], "support", Parts{[]int{0}, nil}), []string{"review_open", "passage_affected"})

	// The quotes and the claims are still there as they were.
	after, err := os.ReadDir(l.dir + "/library/" + study.Dir() + "/passages")
	must(t, err)
	if len(after) != len(quotes) {
		t.Fatal("passages changed")
	}
	for name, ref := range l.passage {
		if o, err := l.Journal.Resolve(ref); err != nil || decode[Passage](t, o).Check != OK {
			t.Error(name, err)
		}
	}
}

func TestReviews(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	effect, mixed := l.claim["effect"], l.claim["mixed"]
	l.correct(t, 0)
	all := l.reviews(t)
	if len(all) != 2 || all[0].Target != effect || all[0].State != NeedsReview || all[1].Target != mixed || all[1].State != PartlyAffected || *all[0].Correction != l.source["s2"] {
		t.Fatalf("%+v", all)
	}
	is(t, l.settle(t, mixed, Kept, Parts{[]int{2}, nil}, 1), refs.ErrInvalid) // the review of another claim
	is(t, l.settle(t, mixed, Kept, Parts{[]int{2}, nil}), refs.ErrInvalid)
	is(t, l.settle(t, mixed, Kept, Parts{[]int{2}, nil}, 2, 2), refs.ErrInvalid)
	is(t, l.settle(t, mixed, Kept, Parts{[]int{2, 2}, nil}, 2), refs.ErrInvalid)
	is(t, l.settle(t, mixed, Kept, Parts{[]int{3}, nil}, 2), refs.ErrInvalid)
	is(t, l.settle(t, mixed, Revised, Parts{[]int{2}, nil}, 2), refs.ErrInvalid)
	refused(t, l.settle(t, mixed, Kept, Parts{[]int{0, 2}, nil}, 2), "passage_affected")
	refused(t, l.settle(t, mixed, Kept, Parts{}, 2), "no_support")
	refused(t, l.settle(t, effect, Kept, Parts{[]int{0}, nil}, 1), "passage_affected")
	_, err := l.Settle(study, me, ReviewRequest{"late", mixed, 1, []int{2}, Kept, Parts{[]int{2}, nil}, "理由"})
	if stale, ok := err.(*refs.Stale); !ok || stale.Latest.Ref.ID != "2" {
		t.Fatal(err)
	}

	// What a review did not keep is lost to this adoption, affected or not.
	must(t, l.settle(t, mixed, Kept, Parts{[]int{2}, nil}, 2))
	equal(t, l.admit(t, mixed, "support", Parts{[]int{1}, nil}), []string{"not_kept"})
	is(t, l.settle(t, mixed, Kept, Parts{[]int{2}, nil}, 2), refs.ErrInvalid) // settled before
	// A version that only changes the measure is still the same judgment.
	o, err := l.SetMeasurable(study, me, MeasurableRequest{l.head("mixed", 2), new("量表"), "yes"})
	must(t, err)
	equal(t, l.admit(t, o.Ref, "support", Parts{[]int{1}, nil}), []string{"not_kept"})
	equal(t, l.admit(t, o.Ref, "support", Parts{[]int{2}, nil}), []string{})

	// A claim without support left has to be revised and adopted again, from the
	// corrected article.
	_, err = l.AdoptClaim(study, me, AdoptRequest{l.head("effect", l.draft(t, "effect", 2, statement("theoretical", l.cite("support", "other")...)).Ref.Version), "理由"})
	refused(t, err, "source_corrected")
	l.quote(t, "new", Excerpt{Source: l.source["s4"], Loc: Loc{Page: 1, Paragraph: 2}, Quote: "Delay coefficient 0.24.", Span: Span{0, 23}})
	l.draft(t, "effect", 3, statement("theoretical", l.cite("support", "new")...))
	l.adopt(t, "effect")
	equal(t, l.admit(t, l.claim["effect"], "support", Parts{[]int{0}, nil}), []string{})
	must(t, l.settle(t, effect, Revised, Parts{}, 1))
	equal(t, l.admit(t, effect, "support", Parts{[]int{0}, nil}), []string{Revised, "passage_affected", "not_kept"})
	var decided []refs.Decided
	must(t, l.Read(study, func(r *Reader) (err error) { decided, err = r.Decisions("claim", "effect"); return err }))
	if last := decided[len(decided)-1]; last.Kind != "review" || last.Target != effect {
		t.Fatalf("%+v", last)
	}
}

// Two corrections that each leave some support can leave none together.
func TestSupportRunsOut(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	l.correct(t, 0)
	line, err := l.SetStatus(study, me, StatusRequest{"rest", "s2", nil, Amended, "理由", Affected{Passages: []refs.Ref{l.passage["scale"], l.passage["other"]}}})
	must(t, err)
	i := slices.IndexFunc(line.Impact.Claims, func(c ClaimState) bool { return c.Claim == l.claim["mixed"] })
	if i < 0 || line.Impact.Claims[i].State != NeedsReview {
		t.Fatalf("%+v", line.Impact.Claims)
	}
}

// A number is lost with its own passage, even when another one still supports
// what the claim says in words.
func TestCorrectedNumber(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	coef := Statistic{Kind: "coef", Value: "0.42", Unit: "raw", Passage: l.passage["coef"], ValueSpan: Span{18, 22}}
	l.draft(t, "number", 0, statement("association", l.cite("support", "coef", "other")...), coef)
	c := l.adopt(t, "number")
	if c.Statistics[0].Check != OK {
		t.Fatal(c.Statistics)
	}
	number, words := Parts{[]int{1}, []int{0}}, Parts{[]int{1}, nil}
	equal(t, l.admit(t, l.claim["number"], "support", number), []string{})
	l.correct(t, 0)
	all := l.reviews(t)
	seq := all[slices.IndexFunc(all, func(r ReviewLine) bool { return r.Target == l.claim["number"] })].Seq
	refused(t, l.settle(t, l.claim["number"], Kept, number, seq), "passage_affected", "not_kept")
	must(t, l.settle(t, l.claim["number"], Kept, words, seq))
	equal(t, l.admit(t, l.claim["number"], "support", words), []string{})
	equal(t, l.admit(t, l.claim["number"], "support", number), []string{"passage_affected", "not_kept"})
}

func TestStatus(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	other, stable := l.passage["other"], l.claim["stable"]
	set := func(id, status string, a Affected) error {
		var target *refs.Ref
		if ref, ok := l.source[id]; ok {
			target = &ref
		}
		_, err := l.SetStatus(study, me, StatusRequest{l.head("", 0).RequestID, id, target, status, "理由", a})
		return err
	}
	is(t, set("s2", "wrong", Affected{All: true}), refs.ErrInvalid)
	is(t, set("s2", Amended, Affected{}), refs.ErrInvalid)
	is(t, set("s2", Amended, Affected{All: true, Passages: []refs.Ref{other}}), refs.ErrInvalid)
	is(t, set("s1", Amended, Affected{Passages: []refs.Ref{other}}), refs.ErrInvalid)
	is(t, set("s9", Amended, Affected{All: true}), refs.ErrInvalid) // it names no version
	refused(t, set("s2", Amended, Affected{ByDiff: new(l.source["s2"])}), "no_difference")

	states := func() map[refs.Ref]string {
		var out map[refs.Ref]string
		must(t, l.Read(study, func(r *Reader) (err error) {
			out, err = r.States(study, []refs.Ref{l.source["s2"], other, stable, l.passage["scale"]})
			return err
		}))
		return out
	}
	before := states()
	must(t, set("s2", Retracted, Affected{All: true}))
	equal(t, l.admit(t, other, "", Parts{}), []string{"passage_affected"})
	withdrawn := states()
	for ref, state := range before {
		if withdrawn[ref] == state {
			t.Error("the state did not change", ref.Kind, state)
		}
	}
	// A passage quoted after the withdrawal is as void as the others.
	l.quote(t, "late", Excerpt{Source: l.source["s2"], Loc: Loc{Page: 1, Paragraph: 1}, Quote: "Synthetic", Span: Span{0, 9}})
	equal(t, l.admit(t, l.passage["late"], "", Parts{}), []string{"passage_affected"})

	must(t, set("s2", Active, Affected{All: true}))
	equal(t, l.admit(t, other, "", Parts{}), []string{})
	equal(t, l.admit(t, stable, "support", Parts{[]int{0}, nil}), []string{"review_open"})

	// The review is about the old adoption. One made after the restoration stands.
	l.draft(t, "stable", stable.Version, statement("theoretical", l.cite("support", "other")...))
	l.adopt(t, "stable")
	equal(t, l.admit(t, l.claim["stable"], "support", Parts{[]int{0}, nil}), []string{})
	equal(t, l.admit(t, stable, "support", Parts{[]int{0}, nil}), []string{"review_open"})

	// A new edition under the same id replaces only the paragraphs that differ,
	// and has no fault itself.
	data, err := os.ReadFile(examples + "sources/s4.txt")
	must(t, err)
	edition := l.write(t, "s2", 1, data, "text", "correction")
	must(t, set("s2", Amended, Affected{ByDiff: &edition}))
	equal(t, l.admit(t, l.passage["coef"], "", Parts{}), []string{"passage_affected"})
	equal(t, l.admit(t, other, "", Parts{}), []string{})
	must(t, l.Read(study, func(r *Reader) error {
		list, err := r.versions("source", "s2")
		must(t, err)
		for i, want := range []string{Amended, Active} {
			if got, err := r.standing(list[i].Ref); err != nil || got != want {
				t.Errorf("edition %d is %s", i+1, got)
			}
		}
		_, err = r.States(refs.Study{ID: "x"}, nil)
		is(t, err, refs.ErrStudy)
		return nil
	}))

	// A cell of a table is a place of its own.
	s, _ := script()
	cell := s.Literature.Cell
	long := cell.CellAt
	long.Row, long.RowHeader = 2, "長期"
	l.quote(t, "short", Excerpt{Source: l.source["s5"], Loc: Loc{Page: 1, Table: &cell.CellAt}, Quote: cell.Text, Span: Span{0, 5}})
	l.quote(t, "long", Excerpt{Source: l.source["s5"], Loc: Loc{Page: 1, Table: &long}, Quote: cell.Text, Span: Span{0, 5}})
	must(t, set("s5", Amended, Affected{Passages: []refs.Ref{l.passage["short"]}}))
	equal(t, l.admit(t, l.passage["short"], "", Parts{}), []string{"passage_affected"})
	equal(t, l.admit(t, l.passage["long"], "", Parts{}), []string{})
}

// Somebody else adds a version while the researcher fills in a correction. What was
// seen of the one before says nothing about it, whether the request arrives now, was
// lost on its way, or did arrive and only its answer was lost.
func TestCorrectionOfTheVersionThatWasSeen(t *testing.T) {
	t.Parallel()
	for name, about := range map[string]struct {
		status string
		diff   bool
	}{"corrected": {Amended, false}, "retracted": {Retracted, false}, "restored": {Active, false}, "by comparison": {Amended, true}} {
		l := fresh(t)
		seen := l.write(t, "s", 0, []byte("甲\n乙\n"), "text", "preprint")
		edition := l.write(t, "edition", 0, []byte("甲\n丙\n"), "text", "published")
		quote := func(name string, of refs.Ref, words string) {
			l.quote(t, name, Excerpt{Source: of, Loc: Loc{Page: 1, Paragraph: 2}, Quote: words, Span: Span{0, 1}})
		}
		quote("old", seen, "乙")
		if about.status == Active {
			_, err := l.SetStatus(study, me, StatusRequest{RequestID: "before", ID: "s", Target: &seen, Status: Retracted, Reason: "理由", Affected: Affected{All: true}})
			must(t, err)
		}
		request := func(id string, target *refs.Ref) StatusRequest {
			q := StatusRequest{RequestID: id, ID: "s", Target: target, Status: about.status, Reason: "理由", Affected: Affected{All: !about.diff}}
			if about.diff {
				q.Affected.ByDiff = &edition
			}
			return q
		}
		first, err := l.SetStatus(study, me, request("arrived", &seen))
		must(t, err)
		next := l.write(t, "s", 1, []byte("丁\n戊\n"), "text", "preprint")
		quote("new", next, "戊")
		var stale *refs.Stale
		if _, err = l.SetStatus(study, me, request("late", &seen)); !errors.As(err, &stale) || stale.Latest.Ref != next {
			t.Errorf("%s: %v", name, err)
		}
		again, err := l.SetStatus(study, me, request("arrived", &seen))
		must(t, err)
		equal(t, again, first)
		if got := l.admit(t, l.passage["new"], "", Parts{}); len(got) != 0 {
			t.Errorf("%s: the new version is touched: %v", name, got)
		}
		must(t, l.Read(study, func(r *Reader) error {
			if state, err := r.standing(next); err != nil || state != Active {
				t.Errorf("%s: the new version is %s, %v", name, state, err)
			}
			lines, err := r.Corrections("s")
			if want := map[bool]int{true: 2, false: 1}[about.status == Active]; len(lines) != want {
				t.Errorf("%s: %d lines, %v", name, len(lines), err)
			}
			return err
		}))
		// Neither can it leave open which version it is about, or name another source.
		for _, target := range []*refs.Ref{nil, &edition, new(l.passage["new"])} {
			_, err = l.SetStatus(study, me, request("odd", target))
			is(t, err, refs.ErrInvalid)
		}
		_, err = l.SetStatus(study, me, request("now", &next))
		must(t, err)
	}
	// Passages name their versions. With a target, that one has to be the latest too.
	l := fresh(t)
	l.number(t)
	seen := l.source["paper"]
	q := StatusRequest{RequestID: "quotes", ID: "paper", Target: &seen, Status: Amended, Reason: "理由", Affected: Affected{Passages: []refs.Ref{l.passage["p1"]}}}
	l.write(t, "paper", 1, []byte("甲\n"), "text", "preprint")
	var stale *refs.Stale
	if _, err := l.SetStatus(study, me, q); !errors.As(err, &stale) {
		t.Error(err)
	}
	q.Target = nil
	_, err := l.SetStatus(study, me, q)
	must(t, err)
}

// Two files of one source have a page and a paragraph of the same number. What became
// of one of them says nothing about the other.
func TestPlacesOfTwoFiles(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	for i, text := range []string{"甲\n", "乙\n"} {
		of := l.write(t, "s", i, []byte(text), "text", "preprint")
		l.quote(t, fmt.Sprint("p", i), Excerpt{Source: of, Loc: Loc{Page: 1, Paragraph: 1}, Quote: strings.TrimSpace(text), Span: Span{0, 1}})
	}
	set := func(status string, passages ...refs.Ref) {
		_, err := l.SetStatus(study, me, StatusRequest{RequestID: l.head("", 0).RequestID, ID: "s", Status: status, Reason: "理由", Affected: Affected{Passages: passages}})
		must(t, err)
	}
	set(Retracted, l.passage["p0"], l.passage["p1"])
	set(Active, l.passage["p0"])
	must(t, l.Read(study, func(r *Reader) error {
		got, err := r.Condition(l.source["s"])
		said := []string{}
		for _, p := range got.Places {
			said = append(said, fmt.Sprint(p.Page, " ", p.Paragraph, " ", p.State, " ", p.Versions))
		}
		slices.Sort(said)
		equal(t, said, []string{"1 1 active [1]", "1 1 retracted [2]"})
		return err
	}))
}
