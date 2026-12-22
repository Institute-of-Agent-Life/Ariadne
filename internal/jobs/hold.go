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
	e := record.Reconcile(s.Root)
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
// once per job. The caller holds dispatch.lock. A recovery repeats it for what
// was cut off between the decision and the request.
func (s *Store) StopHeldLocked() error {
	holds, e := s.holds()
	if e != nil {
		return e
	}
	var bad error
	for _, d := range holds {
		list, e := s.HeldLocked(d)
		bad = errors.Join(bad, e)
		for _, j := range list {
			if j.Passed() {
				if e = s.stopLocked(j); e != nil {
					return e
				}
			}
		}
	}
	return bad
}
