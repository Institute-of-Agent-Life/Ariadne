package trial

import (
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

func TestDecision(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	x := first(t, s)
	_, e := s.Materials("registry", 0, Materials{Materials: []Material{{"one", "a", 2}, {"two", "a", 2}}})
	t04.Must(t, e)
	var end End
	study.Load(t, "sessions/next-reminder/end", &end)
	end.Checks = nil
	x.Task = NextDay
	x.Material = "one"
	a, e := s.Start("a", "a", x)
	t04.Must(t, e)
	y, e := s.End("a-end", "a", end)
	t04.Must(t, e)
	ref := SessionRef{ID: "a", EndSHA256: t04.SHA(t04.JSON(t, y))}
	var v Decision
	study.Load(t, "decisions/incomplete", &v)
	v.Criteria = a.CriteriaLock
	v.PerCriterion[0].Sessions = []SessionRef{ref}
	_, e = s.Decision("decide", "first", v)
	expect(t, e, RetestMissing, "retest")
	x.Material = "two"
	_, e = s.Start("b", "b", x)
	t04.Must(t, e)
	z, e := s.End("b-end", "b", end)
	t04.Must(t, e)
	v.Retest = &SessionRef{ID: "b", EndSHA256: t04.SHA(t04.JSON(t, z))}
	_, e = s.Decision("decide", "first", v)
	t04.Must(t, e)
	_, e = s.Criteria("late", 1, Criteria{ChosenBy: "researcher"})
	t04.Must(t, e)
	var late Criteria
	t04.Must(t, s.Read("criteria/v2.json", &late))
	v.Criteria = Lock{2, t04.SHA(t04.JSON(t, late))}
	_, e = s.Decision("changed", "other", v)
	expect(t, e, Unlocked, "criteria")
	v.Criteria = a.CriteriaLock
	before, e := s.ReplayDecision("first")
	t04.Must(t, e)
	var correction Correction
	study.Load(t, "sessions/next-reminder/corrections/v1", &correction)
	_, e = s.Correct("adjust", "a", 0, correction)
	t04.Must(t, e)
	after, e := s.ReplayDecision("first")
	t04.Must(t, e)
	latest, e := s.Summary()
	t04.Must(t, e)
	if before.Sessions["a"].Failed[Independent] != Reminder || before.Sessions["a"].Human != 25 || after.Sessions["a"].Human != 25 || latest.Sessions["a"].Human != 30 {
		t.Fatal(before, after, latest)
	}
	rev := Revision{DecisionRef: "first", Rule: "1", Original: "old", Change: "change", Conditions: "when", Affected: "demo", Acceptance: "rerun"}
	rev.Status.Written = &Milestone{"2025-09-30T09:00:00Z", []string{"first"}}
	_, e = s.Revision("r1", "r", 0, rev)
	t04.Must(t, e)
	_, e = s.Revision("r2", "another", 0, rev)
	expect(t, e, Conflict, "rule")
	reset := rev
	reset.Status.Written = nil
	_, e = s.Revision("r3", "r", 1, reset)
	expect(t, e, Conflict, "status")
	rev.Status.Implemented = rev.Status.Written
	_, e = s.Revision("r3", "r", 1, rev)
	t04.Must(t, e)
}
