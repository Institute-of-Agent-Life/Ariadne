package jobs

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
)

// ErrHeld refuses work in a direction that the researcher deferred or rejected.
// It names the decision, so that the researcher can look it up or withdraw it.
var ErrHeld = fmt.Errorf("%w：研究者已暂缓或否决这个范围", ErrConflict)

// heldLocked returns ErrHeld for work that a deferral or a rejection covers.
// Unlike a takeover it holds for the researcher too.
func (s *Store) heldLocked(j *Job) error {
	// A decision that cannot be completed may be the one that covers this work.
	e := s.completeDecision()
	if e != nil {
		return errors.Join(ErrUnverified, e)
	}
	holds, e := s.holds()
	if e != nil {
		return e
	}
	for _, d := range holds {
		if in, e := s.covers(d, j); e != nil {
			return e
		} else if in {
			return fmt.Errorf("%w（决定 %s）", ErrHeld, d.ID)
		}
	}
	return nil
}

// completeDecision finishes a decision that was cut off. The work that it covers
// is asked to stop before the decision counts as complete, so that no holder of
// dispatch.lock can go on with that work in between.
func (s *Store) completeDecision() error {
	return record.Reconcile(s.Root, func(d record.Decision) error {
		if e := s.stopHeld(d); !errors.Is(e, ErrUnverified) {
			return e
		}
		return nil // work of unknown scope meets the decision at its next check
	})
}

func (s *Store) holds() (record.Log, error) {
	all, e := record.All(s.Root)
	if errors.Is(e, record.ErrDamaged) {
		return nil, errors.Join(ErrUnverified, e)
	}
	return all.Holds(), e
}

// covers reports whether a job works in the scope of a decision: on the
// proposal, on the branch or from a result of it, or in the task or one that
// continues it.
func (s *Store) covers(d record.Decision, j *Job) (bool, error) {
	at := d.Hold.Impact
	started := false // the proposal of this job starts from the branch
	switch at.Scope {
	case "proposal":
		return j.Proposal == at.ID, nil
	case "branch":
		if j.Proposal == at.ID {
			return true, nil // a result of the proposal is its branch
		}
		if j.Proposal != "" {
			var p struct{ Base struct{ Branch string } }
			if e := s.load("proposals/"+j.Proposal+"/proposal.json", &p); e != nil {
				return false, ErrUnverified
			}
			started = p.Base.Branch == at.ID
		}
	case "task":
	default:
		return false, ErrUnverified
	}
	seen := map[string]bool{}
	for id := j.TaskID; id != "" && !seen[id]; {
		if at.Scope == "task" && id == at.ID {
			return true, nil
		}
		var of Task
		e := s.load("tasks/"+id+"/task.json", &of)
		if errors.Is(e, os.ErrNotExist) && len(seen) == 0 {
			return false, nil // a reuse is reviewed once before the task is stored
		}
		if e != nil || of.ID != id {
			return false, ErrUnverified
		}
		if at.Scope == "branch" && of.Study == d.Study.ID && (of.Branch == at.ID || started) {
			return true, nil
		}
		seen[id], started = true, false
		id = of.ContinuesFrom
	}
	return false, nil
}

// HeldLocked lists the work in the scope of a decision that has not ended, for
// a caller that holds dispatch.lock. Work whose scope cannot be told is an error
// but does not hide the rest.
func (s *Store) HeldLocked(d record.Decision) ([]*Job, error) {
	list, e := s.Active()
	if e != nil {
		return nil, e
	}
	var out []*Job
	var bad error
	for _, j := range list {
		if j.Exec == "exited" || j.Exec == "abandoned" {
			continue
		}
		in, e := s.covers(d, j)
		if in {
			out = append(out, j)
		}
		bad = errors.Join(bad, e)
	}
	slices.SortFunc(out, func(a, b *Job) int { return strings.Compare(a.ID, b.ID) })
	return out, bad
}

// Passed reports whether a job got through its last check and may be running.
// Work that waits is not stopped. It meets the check when it goes on.
func (j *Job) Passed() bool { return !j.Terminal() && j.Exec != "registered" }

// StopHeldLocked asks the work that a deferral or a rejection covers to stop,
// once per job. The caller holds dispatch.lock.
func (s *Store) StopHeldLocked() error {
	holds, e := s.holds()
	if e != nil {
		return e
	}
	var bad error
	for _, d := range holds {
		if e = s.stopHeld(d); e != nil && !errors.Is(e, ErrUnverified) {
			return e
		}
		bad = errors.Join(bad, e)
	}
	return bad
}

func (s *Store) stopHeld(d record.Decision) error {
	list, bad := s.HeldLocked(d)
	for _, j := range list {
		if j.Passed() {
			if e := s.stopLocked(j); e != nil {
				return e
			}
		}
	}
	return bad
}

// AwaitingLocked lists the run requests in the scope of a decision that wait for
// the researcher only. They have ended as jobs, but an approval still continues
// them.
func (s *Store) AwaitingLocked(d record.Decision) ([]*Job, error) {
	f, e := s.Root.Open("pending")
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	names, e := f.Readdirnames(-1)
	if e != nil {
		return nil, e
	}
	slices.Sort(names)
	var out []*Job
	for _, name := range names {
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || !strings.HasPrefix(id, "job-") {
			continue
		}
		j, e := s.Get(id)
		if e != nil {
			return nil, e
		}
		if ok, e = s.Approvable(j); e != nil {
			return nil, e
		} else if !ok {
			continue
		}
		if ok, e = s.covers(d, j); e != nil {
			return nil, e
		} else if ok {
			out = append(out, j)
		}
	}
	return out, nil
}

// Approvable reports a run request that an approval would still continue. What
// lacks a preview cannot be approved, and neither can a request that has its run
// or whose task was stopped, as a continued task stops the one before.
func (s *Store) Approvable(j *Job) (bool, error) {
	if j.Kind != "tool_call" || j.Tool != "request_run" || j.Outcome != "blocked" || len(j.Required) == 0 || slices.Contains(j.Required, "preview") {
		return false, nil
	}
	run := Job{Binding: Binding{TaskID: j.TaskID, Parent: j.ID, StepKey: "run"}}
	if _, e := s.Root.Lstat(run.stepFile()); !errors.Is(e, os.ErrNotExist) {
		return false, e
	}
	stopped, e := s.Ended(j.TaskID)
	return !stopped, e
}

// Ended reports whether the researcher stopped a task for good.
func (s *Store) Ended(task string) (bool, error) {
	_, e := s.Root.Lstat("tasks/" + task + "/stopped.json")
	if errors.Is(e, os.ErrNotExist) {
		return false, nil
	}
	return e == nil, e
}
