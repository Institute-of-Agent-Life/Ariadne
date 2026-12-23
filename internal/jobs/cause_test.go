package jobs

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// The first cause of a stop or of a refusal stays, whatever is decided later.
func TestFirstCause(t *testing.T) {
	s := setup(t)
	s.tasks(t, Task{ID: "task", Study: "study", Branch: "main"})
	want := map[string]string{}
	check := func(when string) {
		t.Helper()
		must(t, s.Recover())
		for request, cause := range want {
			j, e := s.Get(ID(request))
			must(t, e)
			got := ""
			if j.Cause != nil {
				got = strings.Join(append([]string{j.Cause.Kind}, j.Cause.Decisions...), " ")
			}
			if got != cause {
				t.Errorf("%s, %s: %q instead of %q", when, request, got, cause)
			}
		}
	}
	byHand, revoked, earlier := s.started(t, "by-hand"), s.started(t, "revoked"), s.started(t, "earlier")
	s.started(t, "held")
	must(t, s.Control(byHand.ID, "stop"))
	must(t, s.change(revoked.ID, func(j *Job) error { return s.RevokeLocked(j, "synthetic") }))
	// This one was stopped before causes were kept.
	must(t, s.change(earlier.ID, func(j *Job) error { j.StopRequested = true; return s.save(j, "stop_requested") }))
	want["by-hand"], want["revoked"], want["earlier"], want["held"] = CauseStopped, CauseWithdrawn, "", ""
	wait := func(request string) string {
		b := turn(request)
		b.TaskID = "task"
		s.Reserve = func(*Job) error { return ErrBudget }
		j, e := s.ExecuteExternal(b, func(*Job) error { t.Error("started"); return nil })
		must(t, e)
		s.Reserve = nil
		return j.ID
	}
	// Work that waits ends at once, and the end of it is no other cause.
	must(t, s.Control(wait("waiting"), "stop"))
	must(t, s.change(wait("cut-off"), func(j *Job) error {
		j.StopRequested = true
		return errors.Join(s.save(j, "stop_requested"), s.RevokeLocked(j, "synthetic"))
	}))
	want["waiting"], want["cut-off"] = CauseStopped, ""
	check("before any decision")

	first := s.hold(t, "first", "task", "task")
	want["held"] = CauseHeld + " " + first
	check("held")
	ids := []string{first, s.hold(t, "second", "branch", "main")}
	late := turn("late")
	late.TaskID = "task"
	send := func() (*Job, error) {
		return s.ExecuteExternal(late, func(*Job) error { t.Error("started"); return nil })
	}
	if _, e := send(); !errors.Is(e, ErrHeld) {
		t.Error(e)
	}
	want["late"] = CauseHeld + " " + strings.Join(ids, " ")
	check("held twice")

	s.reopen(t, "reopen-first", ids[0])
	s.reopen(t, "reopen-second", ids[1])
	s.started(t, "taken")
	_, e := s.TakeOver("over", "task", "tester", "researcher")
	must(t, e)
	want["taken"] = CauseTaken
	check("held no more")
	s.hold(t, "third", "task", "task")
	check("held again")

	j, e := send()
	must(t, e)
	var held *Held
	if !errors.As(j.HeldBy(), &held) || !slices.Equal(held.Decisions, ids) {
		t.Error(j.HeldBy())
	}
	for _, request := range []string{"by-hand", "revoked", "earlier", "held", "taken"} {
		if j, e := s.Get(ID(request)); e != nil || j.HeldBy() != nil {
			t.Error(request, "was kept from starting", e)
		}
	}
}
