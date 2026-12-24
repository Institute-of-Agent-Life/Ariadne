package verify

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// A decision that another one took back does not stand again when the file of that
// other one is lost.
func TestDecisionsDoNotComeBack(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "2")
	_, err := l.uncover(x)
	must(t, err)
	k := l.cites(x, 1, "k2")
	confirm := func(value bool, old *string) string {
		d, err := l.Decide(study, me, DecideRequest{RequestID: l.id(), Kind: "criterion_confirmed", Protocol: "p", Version: 1, Criterion: &k[0], Value: value, Reason: "read it", Supersedes: old})
		must(t, err)
		return d.ID
	}
	revise := RevisionRequest{Head: design.Head{RequestID: l.id(), ID: "r"}, Protocol: "p", Version: 1, Cites: k, Reason: "why"}
	_, _, err = l.Revise(study, me, revise)
	must(t, err)
	yes, adopt := confirm(true, nil), l.decide("p/r", 1, true, nil).ID
	no, reject := confirm(false, &yes), l.decide("p/r", 1, false, &adopt).ID
	cite := func() (*bool, error) {
		q := revise
		q.Head = design.Head{RequestID: l.id()}
		_, r, err := l.Revise(study, me, q)
		if err != nil {
			return nil, err
		}
		return r.Cites[0].Met, nil
	}
	ask := func(want bool) {
		t.Helper()
		if ok, err := l.Adopted(study, Target{"p/r", 1}); err != nil || ok != want {
			t.Error("adopted:", ok, err)
		}
		if met, err := cite(); err != nil || *met != want {
			t.Error("met:", met, err)
		}
	}
	ask(false)
	for _, id := range []string{no, reject, yes, adopt} {
		name := l.file("/" + id + ".json")
		b, err := l.root().ReadFile(name)
		must(t, err)
		must(t, l.root().Remove(name))
		l.Store = l.store(l.root())
		if slices.Contains([]string{no, reject}, id) {
			if id == reject {
				if ok, err := l.Adopted(study, Target{"p/r", 1}); ok || !errors.Is(err, refs.ErrDamaged) {
					t.Error("adopted again:", ok, err)
				}
				_, err = l.Decide(study, me, DecideRequest{RequestID: l.id(), Kind: "revision_adopted", Protocol: "p", Version: 1, Revision: &Target{"p/r", 1}, Value: true, Reason: "again", Supersedes: &adopt})
				if !errors.Is(err, refs.ErrDamaged) {
					t.Error("adopted anew:", err)
				}
			} else if met, err := cite(); !errors.Is(err, refs.ErrDamaged) {
				t.Error("met again:", met, err)
			}
			_, err = l.Decide(study, me, DecideRequest{RequestID: l.id(), Kind: "criterion_confirmed", Protocol: "p", Version: 1, Criterion: &k[0], Value: true, Reason: "again", Supersedes: &yes})
			if id == no && !errors.Is(err, refs.ErrDamaged) {
				t.Error("decided anew:", err)
			}
		} else {
			ask(false) // that one stands for nothing any more
		}
		must(t, l.root().WriteFile(name, b, 0600))
	}
	again, once := confirm(true, &no), l.decide("p/r", 1, true, &reject).ID
	ask(true)
	// Nor is one there that is not in the order.
	l.swap(l.file("order.jsonl"), again, "d-else")
	l.swap(l.file("order.jsonl"), once, "d-else")
	if ok, err := l.Adopted(study, Target{"p/r", 1}); !errors.Is(err, refs.ErrDamaged) {
		t.Error(ok, err)
	}
	if met, err := cite(); !errors.Is(err, refs.ErrDamaged) {
		t.Error(met, err)
	}
}

// Nor is the only decision about something forgotten when its file is lost, or its
// line in the order.
func TestOnlyDecisionIsNotForgotten(t *testing.T) {
	for _, name := range []string{"file", "line"} {
		l := fresh(t)
		x := l.finished("p", "2")
		_, err := l.uncover(x)
		must(t, err)
		_, _, err = l.Revise(study, me, RevisionRequest{Head: design.Head{RequestID: l.id(), ID: "r"}, Protocol: "p", Version: 1, Cites: l.cites(x, 1, "k1"), Reason: "why"})
		must(t, err)
		if ok, err := l.Adopted(study, Target{"p/r", 1}); ok || err != nil {
			t.Error("before:", ok, err)
		}
		lost := l.file("/" + l.decide("p/r", 1, true, nil).ID + ".json")
		if name == "line" {
			lost = l.file("order.jsonl")
		}
		b, err := l.root().ReadFile(lost)
		must(t, err)
		must(t, l.root().Remove(lost))
		if name == "line" {
			lines := strings.SplitAfter(string(b), "\n")
			must(t, l.root().WriteFile(lost, []byte(strings.Join(lines[:len(lines)-2], "")), 0600))
		}
		l.Store = l.store(l.root())
		if ok, err := l.Adopted(study, Target{"p/r", 1}); ok || !errors.Is(err, refs.ErrDamaged) {
			t.Error(name, ok, err)
		}
	}
}

// A line that does not say what it is about, or what it stored, is damaged.
func TestLinesOfDecisionsAreWhole(t *testing.T) {
	for name, change := range map[string]func(*Order){
		"no matter":              func(x *Order) { x.Matter = nil },
		"nothing stored":         func(x *Order) { x.Stored = nil },
		"a revision of a matter": func(x *Order) { x.Op = reviseOp },
	} {
		l := fresh(t)
		x := l.finished("p", "2")
		_, err := l.uncover(x)
		must(t, err)
		_, _, err = l.Revise(study, me, RevisionRequest{Head: design.Head{RequestID: l.id(), ID: "r"}, Protocol: "p", Version: 1, Cites: l.cites(x, 1, "k1"), Reason: "why"})
		must(t, err)
		l.decide("p/r", 1, true, nil)
		relines(l, l.file("order.jsonl"), func(y *Order) {
			if y.Op == decideOp {
				change(y)
			}
		})
		l.Store = l.store(l.root())
		if ok, err := l.Adopted(study, Target{"p/r", 1}); ok || !errors.Is(err, refs.ErrDamaged) {
			t.Error(name, ok, err)
		}
	}
}

// An older version of a revision cannot be adopted because the last one is lost.
func TestLostRevisionIsNoticed(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "2")
	_, err := l.uncover(x)
	must(t, err)
	for n := range 2 {
		_, _, err = l.Revise(study, me, RevisionRequest{Head: design.Head{RequestID: l.id(), ID: "r", BaseVersion: n}, Protocol: "p", Version: 1, Cites: l.cites(x, 1, "k1"), Reason: "why"})
		must(t, err)
	}
	_, err = l.Decide(study, me, DecideRequest{RequestID: l.id(), Kind: "revision_adopted", Protocol: "p", Version: 1, Revision: &Target{"p/r", 1}, Value: true, Reason: "read it"})
	is(t, err, refs.ErrInvalid) // there is a newer one
	last := l.file("/revisions/r/v2")
	must(t, l.root().Remove(last))
	_, err = l.Decide(study, me, DecideRequest{RequestID: l.id(), Kind: "revision_adopted", Protocol: "p", Version: 1, Revision: &Target{"p/r", 1}, Value: true, Reason: "read it"})
	is(t, err, refs.ErrDamaged)
}

// The only version of one is noticed too, by its file and by its line in the order.
func TestOnlyRevisionIsNotForgotten(t *testing.T) {
	for _, name := range []string{"file", "line"} {
		l := fresh(t)
		x := l.finished("p", "2")
		_, err := l.uncover(x)
		must(t, err)
		revise := func() error {
			_, _, err := l.Revise(study, me, RevisionRequest{Head: design.Head{RequestID: l.id(), ID: "r"}, Protocol: "p", Version: 1, Cites: l.cites(x, 1, "k1"), Reason: "why"})
			return err
		}
		must(t, revise())
		if name == "file" {
			must(t, l.root().Remove(l.file("/revisions/r/v1")))
			is(t, revise(), refs.ErrDamaged)
		} else {
			b, err := l.root().ReadFile(l.file("order.jsonl"))
			must(t, err)
			lines := strings.SplitAfter(string(b), "\n")
			must(t, l.root().WriteFile(l.file("order.jsonl"), []byte(strings.Join(lines[:len(lines)-2], "")), 0600))
		}
		l.Store = l.store(l.root())
		_, err = l.Decide(study, me, DecideRequest{RequestID: l.id(), Kind: "revision_adopted", Protocol: "p", Version: 1, Revision: &Target{"p/r", 1}, Value: true, Reason: "read it"})
		is(t, err, refs.ErrDamaged)
	}
}

// Two logs with one name would never be on record both. That is refused, and
// nothing is written.
func TestLogsHaveNamesOfTheirOwn(t *testing.T) {
	for _, lines := range []int{0, 1} {
		l := fresh(t)
		x := l.locked("p", 0, l.protocol("p"))
		g := l.grant(x, "main")
		for range lines {
			l.saw(Content{Outcomes: []string{"age"}})
		}
		views := l.logs["views"]
		l.Logs = []Log{views, views}
		before := l.files("protocols")
		soon(t, "the dispatch", func() {
			_, err := l.Reserve(study, me, "job", RunRequest{l.id(), "p", 1, g})
			if !errors.Is(err, refs.ErrInvalid) || !strings.Contains(err.Error(), views.Name(study)) {
				t.Error(err)
			}
		})
		if _, err := l.Page(study, "p", 1); !errors.Is(err, refs.ErrInvalid) {
			t.Error(err)
		}
		equal(t, l.files("protocols"), before)
	}
}

// fickle is a log that has another name each time.
type fickle struct {
	book
	calls int
}

func (f *fickle) Name(s refs.Study) string {
	f.calls++
	return f.book.Name(s) + strings.Repeat("x", f.calls%2)
}

// What cannot be put on record is not tried again and again.
func TestSyncComesToAnEnd(t *testing.T) {
	l := fresh(t)
	x := l.locked("p", 0, l.protocol("p"))
	g := l.grant(x, "main")
	l.Logs = append(l.Logs, &fickle{book: book{name: "fickle"}})
	soon(t, "the dispatch", func() {
		_, err := l.Reserve(study, me, "job", RunRequest{l.id(), "p", 1, g})
		is(t, err, refs.ErrDamaged)
	})
}

// A number that is missing is not zero, neither on the day of the reveal nor when it
// is read again.
func TestMissingIsNotZero(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	d.RevisionCriteria = slices.Clone(d.RevisionCriteria)
	d.RevisionCriteria[0].Test = &Test{"se", "<=", "1"}
	x := l.locked("p", 0, d)
	l.begin(x, l.grant(x, "main"), "job")
	in := *l.jobs["job"].Inputs
	l.reports["run-job"] = Report{Run: "run-job", Analysis: in.Analysis, Snapshot: in.Snapshot, Results: map[string]Estimate{primary: {Estimate: "2", CILow: "0"}}}
	l.jobs["job"].Process, l.jobs["job"].Receipt = Absent, &Receipt{"run-job", true, 7}
	_, err := l.Reconcile(study, "job")
	must(t, err)
	l.pass(time.Hour)
	r, err := l.uncover(x)
	must(t, err)
	if r.Outcomes[0].Criteria[0].Met != nil {
		t.Error("met on the day of the reveal")
	}
	b, err := json.Marshal(r.Outcomes[0].Report.Results[primary])
	must(t, err)
	if string(b) != `{"estimate":2,"se":null,"ci_low":0,"ci_high":null,"n":null}` {
		t.Error(string(b))
	}
	l.Store = l.store(l.root())
	if y := l.revise(x, l.cites(x, 1, "k1"), false).Cites[0]; y.Met != nil {
		t.Error("met when it is read again")
	}
}

// A draft may lack the value of a test, and cannot be locked without it. A zero is a
// value.
func TestTestNeedsAValue(t *testing.T) {
	for value, ok := range map[string]bool{``: false, `,"value":null`: false, `,"value":0`: true, `,"value":"0"`: true} {
		l := fresh(t)
		d := l.protocol("p")
		d.RevisionCriteria = slices.Clone(d.RevisionCriteria)
		var test Test
		must(t, json.Unmarshal([]byte(`{"metric":"estimate","op":">"`+value+`}`), &test))
		d.RevisionCriteria[0].Test = &test
		x := l.put("p", 0, d)
		if b, err := json.Marshal(l.show("p", 1).Protocol.RevisionCriteria[0].Test); err != nil || strings.Contains(string(b), `"value":null`) == ok {
			t.Error(value, string(b), err)
		}
		if _, err := l.lockIt(x); ok {
			must(t, err)
		} else {
			refused(t, err, "revision_criteria.k1")
		}
	}
}

// What was corrected stays the correction of its arm, and no arm of the new version
// can pass for one that has not seen the wrong run.
func TestCorrectedArmStays(t *testing.T) {
	l, a, _, c := three(t)
	l.wrong = ptr(l.inside(c).inputs(l.inside(c).Arms[0]))
	l.begin(a, l.grant(a, "main"), "job")
	l.end("job", "2")
	l.pass(time.Hour)
	l.acknowledge(a)
	_, err := l.uncover(a)
	must(t, err)
	right := *l.inside(a).Arms[0].Analysis
	y, err := l.Correct(study, me, CorrectRequest{l.id(), "a", 1, "main-1", "the data of another", "correction", right, ptr(l.passed(right))})
	must(t, err)
	next := l.inside(y).Draft
	for _, change := range []func(*Draft){
		func(d *Draft) {
			d.Arms, d.RevisionCriteria = slices.Clone(d.Arms), slices.Clone(d.RevisionCriteria)
			d.Arms[0].ID, d.RevisionCriteria[0].Arm, d.RevisionCriteria[1].Arm = "alt", "alt", "alt"
		},
		func(d *Draft) { d.Arms = nil },
	} {
		q := next
		change(&q)
		_, err = l.Save(study, me, SaveRequest{design.Head{RequestID: l.id(), ID: "a", BaseVersion: 2}, q})
		if !errors.Is(err, refs.ErrInvalid) {
			t.Error("the arm is gone:", err)
		}
	}
	z := l.analysis("z", "z", "slow")
	next.Arms = append(slices.Clone(next.Arms), Arm{"alt", &z, ptr(l.passed(z))})
	knows := func(x Saved) {
		t.Helper()
		e := l.fit(x)
		for _, arm := range []string{"main", "alt"} {
			if !slices.ContainsFunc(e.Affected, func(a Affected) bool { return a.Arm == arm && a.Kind == byResult }) || slices.Contains(e.Clear, arm) {
				t.Error(x.Version, arm, text(t, e))
			}
		}
	}
	x := l.locked("a", 2, next)
	knows(x)
	knows(l.put("a", 3, next)) // that one corrects nothing itself
}

// A judgment of a round that nobody can find, or of another version of the one that
// is awaited, may have been one of that.
func TestJudgmentOfAnUnknownRound(t *testing.T) {
	for name, change := range map[string]func(*lab, *refs.Ref){
		"no digest":       func(_ *lab, r *refs.Ref) { r.SHA256 = "" },
		"another digest":  func(_ *lab, r *refs.Ref) { r.SHA256 = strings.Repeat("a", 64) },
		"another version": func(_ *lab, r *refs.Ref) { r.Version = 2 },
		"nobody knows it": func(_ *lab, r *refs.Ref) { r.ID = "nowhere" },
		"both are there":  func(l *lab, r *refs.Ref) { *r = l.give("round", "blind", "changed since") },
	} {
		l := fresh(t)
		d := l.protocol("p")
		round := l.give("round", "blind", "blind")
		l.rounds["blind"] = &Round{Seats: []string{"first"}}
		free := l.put("q", 0, d)
		d.Reveal = Rule{When: allJudged, Absent: wait, Required: []Required{{round, []string{"first"}}}}
		seen := round
		change(l, &seen)
		l.saw(Content{Judgments: []Judged{{seen, "first"}}})
		x := l.locked("p", 0, d)
		if e := l.fit(x); e.Independence != Unverified || len(e.Affected) != 0 || !slices.Equal(e.Reasons, []Reason{{"exposure.1", "main"}}) {
			t.Error(name, text(t, e))
		}
		if got := l.stands("p", 1); got != Unverified {
			t.Error(name, got)
		}
		if e := l.fit(free); e.Independence != New {
			t.Error(name, "a protocol that waits for nobody:", text(t, e))
		}
	}
}
