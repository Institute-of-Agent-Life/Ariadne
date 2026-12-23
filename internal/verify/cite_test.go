package verify

import (
	"slices"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// revealed runs a version that is locked and shows its result.
func (l *lab) revealed(x Saved, job, estimate string) {
	l.t.Helper()
	l.begin(x, l.grant(x, "main"), job)
	l.end(x, job, estimate)
	l.pass(time.Hour)
	_, err := l.uncover(x)
	must(l.t, err)
}

// accept goes on knowingly with units that were seen.
func (l *lab) accept(source, domain refs.Ref) {
	l.t.Helper()
	_, err := l.Design.AcceptOverlap(study, me, design.AcceptRequest{RequestID: l.id(), Source: source, Domain: domain, Reason: "known"})
	must(l.t, err)
}

// A standard is held against the data of the version whose result it judges. An
// older version that was locked on other data cannot make it any older.
func TestCitedStandardFacesTheResult(t *testing.T) {
	for _, c := range []struct {
		seen  string // the units that somebody saw before the first lock
		known bool
		want  string
		kind  string
	}{{"u3", true, After, CriteriaAdded}, {"u1", true, After, CriteriaAdded}, {"u9", false, Unverified, OrderUnverified}, {"u9", true, Before, CriteriaMet}} {
		l := fresh(t)
		first, second, seen := l.source("d1", "u1 u2", 1), l.source("d2", "u3 u4", 1), l.give("dataset", "seen", "seen")
		domain := l.domain("units", first, second)
		an := l.analysis("an", "y", "fast")
		l.saw(Content{Outcomes: []string{"y"}, Source: &seen, Domain: &domain, Keys: []string{c.seen}, Complete: c.known})
		l.accept(seen, domain)
		l.pass(time.Minute)
		old := l.locked("p", 0, l.plain(l.snap(first, &domain), an))
		x := l.locked("p", 1, l.plain(l.snap(second, &domain), an))
		l.revealed(x, "job", "2")
		r := l.revise(x, l.cites(old, 1, "k1"), false)
		if r.Cites[0].Order != c.want || r.Kind != c.kind {
			t.Errorf("%s: %s %s, want %s %s", c.seen, r.Cites[0].Order, r.Kind, c.want, c.kind)
		}
		if c.seen == "u3" {
			if own := l.revise(x, l.cites(x, 2, "k1"), false); own.Cites[0].Order != c.want || own.Kind != c.kind {
				t.Errorf("its own: %s %s", own.Cites[0].Order, own.Kind)
			}
		}
	}
}

// A standard says nothing about a result of another arm, of another comparison
// or of another main comparison.
func TestCitedStandardFitsTheResult(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	b := l.analysis("alt", "y", "fast")
	d.Arms = append(d.Arms, Arm{"alt", &b, ptr(l.passed(b))})
	d.RevisionCriteria = append(slices.Clone(d.RevisionCriteria), Criterion{ID: "k3", Arm: "alt", Comparison: "primary", Kind: Mechanical,
		Test: &Test{"estimate", ">=", "1"}, Evidence: "difference", WouldChange: "narrow it"})
	old := l.locked("p", 0, d)
	z := l.analysis("z", "z", "fast")
	d.Arms, d.RevisionCriteria = []Arm{{"main", &z, ptr(l.passed(z))}}, d.RevisionCriteria[:2]
	x := l.locked("p", 1, d)
	l.revealed(x, "job", "2")
	for _, id := range []string{"k1", "k2", "k3"} {
		if r := l.revise(x, l.cites(old, 1, id), false); r.Cites[0].Met != nil || r.Kind == CriteriaMet {
			t.Errorf("%s judged another result: %s", id, text(t, r))
		}
	}
	if r := l.revise(x, l.cites(x, 2, "k1"), false); r.Kind != CriteriaMet {
		t.Error(text(t, r))
	}
	_, err := l.Decide(study, me, DecideRequest{RequestID: l.id(), Kind: "criterion_confirmed", Protocol: "p", Version: 2, Criterion: &l.cites(old, 1, "k2")[0], Value: true, Reason: "yes"})
	is(t, err, ErrPhase)
}

// The researcher confirms that the evidence of one result is enough. It says
// nothing about the next result, also where the standard is the same.
func TestConfirmationIsOfOneResult(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	first := l.locked("p", 0, d)
	l.revealed(first, "one", "2")
	k := l.cites(first, 1, "k2")
	confirm := func(version int, value bool, old *string) (refs.Ref, error) {
		return l.Decide(study, me, DecideRequest{RequestID: l.id(), Kind: "criterion_confirmed", Protocol: "p", Version: version, Criterion: &k[0], Value: value, Reason: "read it", Supersedes: old})
	}
	one, err := confirm(1, true, nil)
	must(t, err)
	l.accept(l.inside(first).source(l), l.stored("unit_domain", "p-units", 1))
	x := l.locked("p", 1, d)
	l.revealed(x, "two", "-1")
	if r := l.revise(x, k, false); *r.Cites[0].Met || r.Cites[0].Confirmation != nil {
		t.Fatal("confirmed by the result of another version", text(t, r))
	}
	two, err := confirm(2, true, nil)
	must(t, err)
	for x, want := range map[Saved]refs.Ref{first: one, x: two} {
		if r := l.revise(x, k, false); !*r.Cites[0].Met || *r.Cites[0].Confirmation != want {
			t.Fatal(text(t, r))
		}
	}
	_, err = confirm(2, false, nil)
	is(t, err, refs.ErrDecision)
	_, err = confirm(2, false, &two.ID)
	must(t, err)
	if r := l.revise(x, k, false); *r.Cites[0].Met {
		t.Fatal(text(t, r))
	}
	if r := l.revise(first, k, false); !*r.Cites[0].Met {
		t.Fatal(text(t, r))
	}
}

func TestVisibilityInOneStudy(t *testing.T) {
	l := fresh(t)
	x := l.finished("p", "2")
	run := refs.Ref{Study: study, Kind: "run", ID: "run-job-p"}
	if v, err := l.Visibility(study, bot, run); err != nil || v.Mode != Sealed {
		t.Fatal(x, v, err)
	}
	for _, other := range []refs.Study{{ID: study.ID}, {ID: "another", Synthetic: true}} {
		for _, by := range []refs.Actor{me, bot} {
			v, err := l.Visibility(other, by, run)
			if is(t, err, refs.ErrStudy); v.Mode != Sealed {
				t.Fatal(v)
			}
		}
	}
}

func TestWorseOfTwoOrders(t *testing.T) {
	for _, c := range [][3]string{{Before, Before, Before}, {Before, Unverified, Unverified}, {Before, After, After}, {Unverified, Unverified, Unverified}, {Unverified, After, After}, {After, After, After}} {
		if later(c[0], c[1]) != c[2] || later(c[1], c[0]) != c[2] {
			t.Error(c, later(c[0], c[1]), later(c[1], c[0]))
		}
	}
}
