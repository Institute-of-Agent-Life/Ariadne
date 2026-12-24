package jobs

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func remote(request string) Binding {
	return Binding{RequestID: request, Kind: "yuki", TaskID: "task", StepKey: request, OriginStep: request, Executor: "service",
		Yuki: &YukiBinding{Origin: "https://service.invalid", Operation: "message", PayloadHash: "x"}}
}
func local(request string) Binding {
	b := remote(request)
	b.Kind, b.Yuki, b.CopySHA256, b.InstructionSHA256 = "assist", nil, "x", "y"
	return b
}

// A stop counts from the moment it is on record: before there is a job, and in
// the next process.
func TestStopBeforeRegistration(t *testing.T) {
	s := setup(t)
	s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic})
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
		s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic})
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

// Gated work that is handed over has not run before its start is on record.
// Other work may have been sent as soon as it was handed over.
func TestHeldUntilItsStart(t *testing.T) {
	cut := errors.New("cut")
	b := local("work")
	start := func(s *Store, id string) error {
		return s.Locked(func() error { return s.AcceptLocked(id, "p") })
	}
	for name, c := range map[string]struct {
		gated bool
		do    func(*Store, string) error // before the core dies
		ran   bool
		given error // of giving it up now
	}{
		"waiting": {true, func(*Store, string) error { return nil }, false, nil},
		"started": {true, start, true, ErrConflict},
		"half a start": {true, func(s *Store, id string) error {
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
		"no gate": {false, func(*Store, string) error { return nil }, true, ErrConflict},
	} {
		for _, gives := range []bool{false, true} {
			s := setup(t)
			s.Gated, s.Release = c.gated, func(*Job) error { return nil }
			s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic})
			if _, e := s.ExecuteExternal(b, func(j *Job) error {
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

// Every way to a start says that the work is held before the job can be found
// on its way. A core that ends in between leaves work that never ran.
func TestHeldFromItsFirstIntent(t *testing.T) {
	cut := errors.New("cut")
	work := func(request string) Binding {
		b := local(request)
		b.OriginStep = "step"
		return b
	}
	for _, way := range []string{"at once", "cost confirmed", "risk resumed"} {
		for point, ran := range map[string]bool{"reserved": false, "intent-synced": false, "intent": false, "external-delivery": false, "external-delivered": true} {
			for _, gated := range []bool{true, false} {
				name := way + " " + point + " " + map[bool]string{true: "gated", false: "not gated"}[gated]
				started, released := 0, 0
				run := func(j *Job) error { started++; return nil }
				s := setup(t)
				open := func() {
					s = &Store{Root: s.Root, Gated: gated, Release: func(*Job) error { released++; return nil }}
				}
				open()
				s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic})
				start := func() error { _, e := s.ExecuteExternal(work("one"), run); return e }
				if way != "at once" {
					s.Reserve = func(*Job) error { return ErrBudget }
					next := func() error { _, e := s.ContinueExternal(ID("one"), run); return e }
					if way == "risk resumed" {
						s.Reserve, s.Check = nil, func(*Job) error { return ErrRisk }
						next = func() error {
							_, e := s.ContinueRiskExternal(ID("one"), func(*Job) error { return nil }, run)
							return e
						}
					}
					must(t, start())
					s.Reserve, s.Check, start = nil, nil, next
				}
				s.Fault = func(at string) error {
					if at == point {
						return cut
					}
					return nil
				}
				if e := start(); !errors.Is(e, cut) || started != 0 {
					t.Fatal(name, "not cut", e, started)
				}
				ran := ran && !gated // what is gated says itself that it started
				for range 2 {
					open()
					must(t, s.Recover())
					j, e := s.Get(ID("one"))
					must(t, e)
					if j.NeverRan() == ran || ran != (j.Exec == "unverified") || (released == 1) == ran || (j.CostState == "settled") == ran {
						t.Error(name, j.Exec, j.CostState, released)
					}
				}
				_, e := s.ExecuteExternal(work("two"), run)
				if ran != errors.Is(e, ErrConflict) || !ran && e != nil || started != map[bool]int{false: 1}[ran] {
					t.Error(name, "the same step again", e, started)
				}
			}
		}
	}
}

// A job of an earlier version says nothing about its start.
func TestIntentWithoutItsMark(t *testing.T) {
	cut := errors.New("cut")
	for _, gone := range []bool{true, false} {
		s := setup(t)
		s.Gated, s.Release = true, func(*Job) error { return nil }
		s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic})
		s.Fault = func(at string) error {
			if at == "external-delivery" {
				return cut
			}
			return nil
		}
		if _, e := s.ExecuteExternal(local("work"), func(*Job) error { return nil }); !errors.Is(e, cut) {
			t.Fatal(e)
		}
		s.Fault = nil
		j, e := s.Get(ID("work"))
		must(t, e)
		if gone {
			must(t, s.Root.Remove(j.handoffFile()))
		}
		must(t, s.Recover())
		if j, e = s.Get(j.ID); e != nil || j.NeverRan() == gone {
			t.Error(gone, j.Exec, e)
		}
	}
}

// A decision to stop counts at the last check before each start, although the
// core that took it died before it asked the job. So does one of the whole task,
// and a record that cannot be read may be one.
func TestDecidedButNotAsked(t *testing.T) {
	cut := errors.New("cut")
	model := turn("work")
	model.Executor = "model"
	script := Binding{Kind: "preview", RequestID: "work", TaskID: "task", StepKey: "work", OriginStep: "work", Executor: "model"}
	for name, c := range map[string]struct {
		binding Binding
		start   func(t *testing.T, s *Store, decide func()) (started bool, e error)
	}{
		"handed over": {local("work"), func(t *testing.T, s *Store, decide func()) (started bool, e error) {
			s.Fault = func(at string) error {
				if at == "external-delivery" {
					decide()
				}
				return nil
			}
			_, e = s.ExecuteExternal(local("work"), func(*Job) error { started = true; return nil })
			return started, e
		}},
		"in this program": {model, func(t *testing.T, s *Store, decide func()) (bool, error) {
			j, e := s.Dispatch(model)
			must(t, e)
			decide()
			e = s.Enter(j.ID, "ariadne")
			return e == nil, e
		}},
		"a script": {script, func(t *testing.T, s *Store, decide func()) (started bool, e error) {
			j, e := s.Dispatch(script)
			must(t, e)
			var g Grant
			must(t, s.load(j.dir()+"grant.json", &g))
			decide()
			s.Fault = func(at string) error {
				if at == "consumed" { // its permission is used up, and the processes come next
					started = true
					return cut
				}
				return nil
			}
			e = s.Supervise(j.ID, g.Nonce, func() {}, nil)
			return started, e
		}},
		"its next step": {script, func(t *testing.T, s *Store, decide func()) (bool, error) {
			j, e := s.Dispatch(script)
			must(t, e)
			j.Exec = "started"
			must(t, s.save(j, "started"))
			decide()
			cmd := exec.Command("/usr/bin/true")
			e = (&Group{store: s, JobID: j.ID}).Start(t.Context(), cmd)
			if cmd.Process != nil {
				must(t, cmd.Wait())
			}
			return cmd.Process != nil, e
		}},
	} {
		for _, how := range []string{"stop_decided-synced", "stop_decided", "task", "unreadable", "other work", "other task"} {
			s := setup(t)
			s.Release = func(*Job) error { return nil }
			s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic})
			started, e := c.start(t, s, func() {
				id := ID(c.binding.RequestID)
				switch how {
				case "task", "other task":
					must(t, s.Locked(func() error {
						return s.CreateLocked(TaskStopFile(map[string]string{"task": "task", "other task": "other"}[how]), "at")
					}))
				case "unreadable":
					must(t, s.Root.MkdirAll("tasks/task/stops", 0700))
					must(t, s.Root.WriteFile(stopFile("task", id), []byte("{"), 0600))
				default:
					at := how
					if how == "other work" {
						at, id = "stop_decided", ID("other")
					}
					other := &Store{Root: s.Root, Fault: func(name string) error {
						if name == at {
							return cut
						}
						return nil
					}}
					if e := other.Stop("enough", "task", id); !errors.Is(e, cut) {
						t.Fatal(name, how, "not cut", e)
					}
				}
			})
			if goes := strings.HasPrefix(how, "other"); started != goes || !goes && e == nil {
				t.Error(name, how, started, e)
			}
			if how != "stop_decided" && how != "stop_decided-synced" {
				continue
			}
			s = &Store{Root: s.Root, Release: s.Release}
			must(t, s.Recover())
			j, e := s.Get(ID("work"))
			must(t, e)
			if said, e := s.Stops("task", j.ID); e != nil || len(said) != 1 || !j.StopRequested {
				t.Error(name, how, "not kept", said, j.StopRequested, e)
			}
			if _, e = s.ExecuteExternal(local("work"), func(*Job) error { t.Error(name, how, "started later"); return nil }); e != nil && c.binding.Kind == "assist" {
				t.Error(name, how, e)
			}
		}
	}
}
