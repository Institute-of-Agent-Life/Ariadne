package verify

import (
	"slices"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// One standard has one age, whichever version it is cited from.
func TestCitedFromEitherVersion(t *testing.T) {
	l := fresh(t)
	first, second, seen := l.source("d1", "u1 u2", 1), l.source("d2", "u3 u4", 1), l.give("dataset", "seen", "seen")
	domain := l.domain("units", first, second)
	an := l.analysis("an", "y", "fast")
	l.saw(Content{Outcomes: []string{"y"}, Source: &seen, Domain: &domain, Keys: []string{"u1"}, Complete: true})
	l.accept(seen, domain)
	l.pass(time.Minute)
	old := l.locked("p", 0, l.plain(l.snap(first, &domain), an))
	x := l.locked("p", 1, l.plain(l.snap(second, &domain), an))
	l.revealed(x, "job", "2")
	for version, from := range []Saved{old, x} {
		if r := l.revise(x, l.cites(from, version+1, "k1"), false); r.Cites[0].Order != After || r.Kind != CriteriaAdded {
			t.Error("cited from version", version+1, r.Cites[0].Order, r.Kind)
		}
	}
}

// So does the data of the version itself, when it is about other units than the
// one in which the standard began.
func TestStandardFacesItsOwnData(t *testing.T) {
	for key, want := range map[string]string{"u1": After, "u3": After, "u9": Before} {
		l := fresh(t)
		first, second, seen := l.source("d1", "u1 u2", 1), l.source("d2", "u3 u4", 1), l.give("dataset", "seen", "seen")
		domain := l.domain("units", first, second)
		an := l.analysis("an", "y", "fast")
		l.saw(Content{Outcomes: []string{"y"}, Source: &seen, Domain: &domain, Keys: []string{key}, Complete: true})
		l.accept(seen, domain)
		l.pass(time.Minute)
		l.locked("p", 0, l.plain(l.snap(first, &domain), an))
		l.locked("p", 1, l.plain(l.snap(second, &domain), an))
		if got := l.stands("p", 2); got != want {
			t.Error(key, got)
		}
	}
}

// The data that a run really used decide too, and not only those that were locked.
func TestStandardFacesTheDataThatWereUsed(t *testing.T) {
	l := fresh(t)
	first, second, seen := l.source("d1", "u1 u2", 1), l.source("d2", "u3 u4", 1), l.give("dataset", "seen", "seen")
	domain := l.domain("units", first, second)
	an := l.analysis("an", "y", "fast")
	l.saw(Content{Outcomes: []string{"y"}, Source: &seen, Domain: &domain, Keys: []string{"u3"}, Complete: true})
	l.pass(time.Minute)
	x := l.locked("p", 0, l.plain(l.snap(first, &domain), an))
	l.wrong = &Inputs{an, l.snap(second, &domain)}
	l.begin(x, l.grant(x, "main"), "job")
	l.end("job", "2")
	l.pass(time.Hour)
	l.acknowledge(x)
	r, err := l.uncover(x)
	must(t, err)
	if c := r.Outcomes[0].Criteria[0]; c.Order != After {
		t.Error("revealed:", c.Order)
	}
	if c := l.revise(x, l.cites(x, 1, "k1"), false).Cites[0]; c.Order != After {
		t.Error("cited:", c.Order)
	}
}

// The same main comparison with another way to deal with missing rows is another
// analysis, and its standard starts anew.
func TestAnotherAnalysisStartsAnew(t *testing.T) {
	l := fresh(t)
	d := l.protocol("p")
	x := l.locked("p", 0, d)
	l.revealed(x, "job", "2")
	o, err := l.journal().Resolve(*d.Arms[0].Analysis)
	must(t, err)
	an, err := refs.Read[design.Analysis](o)
	must(t, err)
	an.Missing = "impute"
	other := l.keep("analysis", "imputed", 0, an)
	l.accept(l.inside(x).source(l), l.stored("unit_domain", "p-units", 1))
	d.Arms = []Arm{{"main", &other, ptr(l.passed(other))}}
	l.locked("p", 1, d)
	if got := l.stands("p", 2); got != After {
		t.Error(got)
	}
}

// stands is the order of the first criterion of a version.
func (l *lab) stands(id string, version int) (order string) {
	l.t.Helper()
	must(l.t, l.read(study, func(o *op) error {
		x, err := o.state(id, version)
		if err != nil {
			return err
		}
		order, err = o.stood(x, x.p.RevisionCriteria[0])
		return err
	}))
	return order
}

// A note without a time that comes on record at the moment of the lock leaves
// open which was first.
func TestNoteInTheSameMoment(t *testing.T) {
	for at, want := range map[*time.Time]string{nil: Unverified, &start: After} {
		l := fresh(t)
		l.locked("p", 0, l.protocol("p"))
		domain := l.stored("unit_domain", "p-units", 1)
		l.told(Content{Outcomes: []string{"y"}, Domain: &domain, Keys: []string{"u1"}, Complete: true}, at)
		if got := l.stands("p", 1); got != want {
			t.Error(at, got)
		}
	}
	// One that was on record before the lock came first, whatever it leaves out.
	l := fresh(t)
	d := l.protocol("p")
	domain, seen := l.stored("unit_domain", "p-units", 1), l.give("dataset", "seen", "seen")
	l.told(Content{Outcomes: []string{"y"}, Source: &seen, Domain: &domain, Keys: []string{"u1"}, Complete: true}, nil)
	l.accept(seen, domain)
	l.locked("p", 0, d)
	if got := l.stands("p", 1); got != After {
		t.Error(got)
	}
}

// Received exposures, a method and a launch belong to one version.
func TestLaunchFitsItsVersion(t *testing.T) {
	l := fresh(t)
	d, received := l.designed("p")
	l.locked("p", 0, d)
	x := l.locked("p", 1, d)
	refused(t, l.Bind(study, me, BindRequest{l.id(), "p", 2, nil, &received}), "received")
	got := l.keep("received", "second", 0, design.Received{Launch: *d.Launch, ProtocolVersion: 2})
	must(t, l.Bind(study, me, BindRequest{l.id(), "p", 2, nil, &got}))
	l.grant(x, "main")

	launch := func(id string, ratio []int) *refs.Ref {
		return ptr(l.keep("launch", id, 0, design.Launch{Design: *d.Design, Analysis: d.Arms[0].Analysis,
			Assignment: design.Assignment{Unit: "team", Seed: [2]uint64{1, 2}, Ratio: ratio}, Review: design.SignedEthics{By: me}}))
	}
	d.Launch = nil
	l.locked("q", 0, d)
	l.locked("r", 0, d)
	uneven := d
	uneven.Assignment = &Assignment{Method: BySeed, Unit: "team", Seed: [2]uint64{1, 2}, Ratio: []int{3, 1}}
	l.locked("s", 0, uneven)
	bind := func(id string, launch *refs.Ref) error {
		return l.Bind(study, me, BindRequest{l.id(), id, 1, launch, nil})
	}
	refused(t, bind("r", launch("uneven", []int{3, 1})), "launch")
	refused(t, bind("s", launch("equal", nil)), "launch")
	must(t, bind("s", launch("uneven2", []int{3, 1})))
	must(t, bind("q", launch("even", nil)))
	must(t, bind("r", launch("even2", []int{1, 1})))
	c, err := l.Compare(study, []Target{{"q", 1}, {"r", 1}})
	must(t, err)
	if i := slices.Index(dimensions, "sample"); c.Dimensions[i].Same {
		t.Error("two assignments are one sample")
	}
	d.Assignment = &Assignment{Method: "by hand", Unit: "team", Seed: [2]uint64{1, 2}}
	_, err = l.lockIt(l.put("t", 0, d))
	refused(t, err, "assignment")
	d.Launch = launch("even3", nil)
	_, err = l.lockIt(l.put("u", 0, d))
	refused(t, err, "launch")
}
