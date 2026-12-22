package jobs

import (
	"errors"
	"os"
	"slices"
	"testing"
)

func remote(request string) Binding {
	return Binding{RequestID: request, Kind: "yuki", TaskID: "task", StepKey: request, OriginStep: request, Executor: "service",
		Yuki: &YukiBinding{Origin: "https://service.invalid", Operation: "message", PayloadHash: "x"}}
}

// A stop counts from the moment it is on record: before there is a job, and in
// the next process.
func TestStopBeforeRegistration(t *testing.T) {
	s := setup(t)
	s.tasks(t, Task{ID: "task", Study: "study"})
	id := ID("later")
	for range 2 {
		must(t, s.Stop("enough", "task", id))
	}
	for _, name := range []string{"this process", "the next one"} {
		if _, e := s.ExecuteExternal(remote("later"), func(*Job) error { t.Error("started in", name); return nil }); !errors.Is(e, ErrStopped) {
			t.Fatal(name, e)
		}
		if _, e := s.Get(id); !errors.Is(e, os.ErrNotExist) {
			t.Fatal(name, "registered", e)
		}
		// The log restores a decision whose file is gone.
		must(t, s.Root.Remove(stopFile("task", id)))
		s = &Store{Root: s.Root}
		must(t, s.Recover())
	}
	if said, e := s.Stops("task", id); e != nil || !slices.Equal(said, []string{"enough"}) {
		t.Fatal(said, e)
	}
	ran := false
	if _, e := s.ExecuteExternal(remote("another"), func(j *Job) error { ran = true; return s.Accept(j.ID, "p") }); e != nil || !ran {
		t.Fatal("another request was held", e)
	}
}

// Only a decision of the researcher is on record as one. A withdrawn grant and
// a takeover ask the same job to stop without it.
func TestStopDecision(t *testing.T) {
	for name, c := range map[string]struct {
		stop func(*Store, *Job) error
		want int
	}{
		"request": {func(s *Store, j *Job) error {
			return errors.Join(s.Stop("one", "task", j.ID), s.Stop("one", "task", j.ID), s.Stop("two", "task", j.ID))
		}, 2},
		"command": {func(s *Store, j *Job) error { return s.Control(j.ID, "stop") }, 1},
		"revoked": {func(s *Store, j *Job) error { return s.Locked(func() error { return s.RevokeLocked(j, "withdrawn") }) }, 0},
		"takeover": {func(s *Store, j *Job) error {
			_, e := s.TakeOver("take", "task", "r", "researcher")
			return e
		}, 0},
		"cut off": {func(s *Store, j *Job) error {
			cut := errors.New("cut")
			s.Fault = func(at string) error {
				if at == stopDecided {
					return cut
				}
				return nil
			}
			if e := s.Stop("one", "task", j.ID); !errors.Is(e, cut) {
				return errors.Join(errors.New("not cut"), e)
			}
			s.Fault = nil
			return s.Recover()
		}, 1},
	} {
		s := setup(t)
		s.tasks(t, Task{ID: "task", Study: "study"})
		var id string
		_, e := s.ExecuteExternal(remote("work"), func(j *Job) error {
			id = j.ID
			if e := s.Accept(id, "p"); e != nil {
				return e
			}
			j, e := s.Get(id)
			if e != nil {
				return e
			}
			return c.stop(s, j)
		})
		must(t, e)
		j, e := s.Get(id)
		must(t, e)
		if said, e := s.Stops("task", id); e != nil || len(said) != c.want || !j.StopRequested {
			t.Error(name, said, j.StopRequested, e)
		}
		if e = s.Stop("other", "elsewhere", id); !errors.Is(e, ErrConflict) {
			t.Error(name, "stopped for another task", e)
		}
		must(t, s.FinishExternal(id, Receipt{Outcome: "stopped"}))
		if e = s.Stop("late", "task", id); !errors.Is(e, ErrConflict) {
			t.Error(name, "stopped after the end", e)
		}
	}
}

// An assistant that is handed over has not run before its start is on record.
// Other work may have been sent as soon as it was handed over.
func TestHeldUntilItsStart(t *testing.T) {
	cut := errors.New("cut")
	assistant := remote("work")
	assistant.Kind, assistant.Yuki, assistant.CopySHA256, assistant.InstructionSHA256 = "assist", nil, "x", "y"
	call := remote("work")
	call.Kind, call.Yuki, call.ContextID, call.ContextSHA256 = "model_turn", nil, "ctx", "x"
	start := func(s *Store, id string) error {
		return s.Locked(func() error { return s.AcceptLocked(id, "p") })
	}
	for name, c := range map[string]struct {
		of    Binding
		do    func(*Store, string) error // before the core dies
		ran   bool
		given error // of giving it up now
	}{
		"waiting": {assistant, func(*Store, string) error { return nil }, false, nil},
		"started": {assistant, start, true, ErrConflict},
		"half a start": {assistant, func(s *Store, id string) error {
			s.Fault = func(at string) error {
				if at == "started-synced" {
					return cut
				}
				return nil
			}
			if e := start(s, id); !errors.Is(e, cut) {
				return errors.Join(errors.New("not cut"), e)
			}
			s.Fault = nil
			return nil
		}, true, ErrConflict},
		"a call": {call, func(*Store, string) error { return nil }, true, ErrConflict},
	} {
		for _, gives := range []bool{false, true} {
			s := setup(t)
			s.Release = func(*Job) error { return nil }
			s.tasks(t, Task{ID: "task", Study: "study"})
			if _, e := s.ExecuteExternal(c.of, func(j *Job) error {
				if e := c.do(s, j.ID); e != nil {
					return e
				}
				if gives {
					if e := s.GiveUp(j.ID, "not needed"); !errors.Is(e, c.given) || (e == nil) != (c.given == nil) {
						t.Error(name, "given up", e)
					}
				}
				return cut
			}); !errors.Is(e, cut) {
				t.Fatal(name, e)
			}
			for range 2 {
				s = &Store{Root: s.Root, Release: s.Release}
				must(t, s.Recover())
				if j, e := s.Get(ID("work")); e != nil || j.NeverRan() == c.ran || c.ran != (j.Exec == "unverified") {
					t.Error(name, gives, j.Exec, e)
				}
			}
		}
	}
}
