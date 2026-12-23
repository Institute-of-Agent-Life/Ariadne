package jobs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
)

// RestoreUsageLocked completes a charge whose authoritative write survived a crash.
func (s *Store) RestoreUsageLocked(j *Job, usage map[string]int64) error {
	if j.Exec != "exited" && j.Exec != "unverified" {
		return ErrConflict
	}
	for source, n := range usage {
		if err := s.settle(j, source, n); err != nil {
			return err
		}
	}
	return nil
}

// CreateLocked publishes a complete value once. dispatch.lock serializes
// creators, and the rename leaves no half-written file under the final name.
// Bytes that are not JSON come from an interrupted create, so they move aside.
func (s *Store) CreateLocked(name string, v any) error {
	data, e := s.Root.ReadFile(name)
	if e == nil {
		if json.Valid(data) {
			return &fs.PathError{Op: "create", Path: name, Err: os.ErrExist}
		}
		e = s.Root.Rename(name, name+".partial-"+token())
	}
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return s.write(name, v, false)
}
func (s *Store) RemoveLocked(name string) error {
	if e := s.Root.Remove(name); e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return s.syncDir(path.Dir(name))
}
func (s *Store) Boundary(name string) error { return s.stage(name) }

var ErrRisk = errors.New("风险暂停")

// ContinueRisk reuses the nonce and delivery path of a parked registration.
// Validation and the final check run in the same critical section.
func (s *Store) ContinueRisk(id string, check func(*Job) error) (*Job, error) {
	if check == nil {
		return nil, ErrRisk
	}
	return s.continueWaiting(id, "paused", "risk_approved", check, nil)
}

func (s *Store) GroupGone(j *Job) bool {
	st, e := s.leader(j)
	return errors.Is(e, os.ErrNotExist) || e == nil && gone(st.PGID)
}

// SaveLocked publishes a policy or budget snapshot under dispatch.lock.
func (s *Store) SaveLocked(name string, v any) error { return s.write(name, v, false) }

// Work that has not started can hold money, and a formal run also holds a slot
// in the branch ledger. Only a store that can return both may cancel it.
func (s *Store) voidable(j *Job) error {
	if s.Release == nil {
		_, e := s.Root.Lstat(j.dir() + "commitment.json")
		if e == nil || j.CostState == "reserved" {
			return fmt.Errorf("%s 需由能釋放額度的程序恢復: %w", j.ID, ErrUnverified)
		}
		if !errors.Is(e, os.ErrNotExist) {
			return e
		}
	}
	if j.Kind == "run" && j.ReuseFrom == "" && j.Runs != "" && (s.CheckVoid == nil || s.Void == nil) {
		return fmt.Errorf("%s 需由分支派發程序恢復: %w", j.ID, ErrUnverified)
	}
	return nil
}

// WithdrawLocked ends a registration that is still waiting. The stop request
// is saved first, so recovery can finish an interrupted withdrawal.
func (s *Store) WithdrawLocked(j *Job, reason string) error {
	if j.Exec != "registered" || j.Waiting == "" {
		return ErrConflict
	}
	if !j.StopRequested {
		j.because(Cause{Kind: CauseWithdrawn})
		j.StopRequested = true
		j.Note = reason
		if e := s.save(j, "stop_requested"); e != nil {
			return e
		}
	}
	if s.voidable(j) != nil {
		return nil
	}
	return s.cancelUnstarted(j, false)
}

// The handoff file separates issued external work from work whose callback may
// have begun. It is written before the intent, so a job without it comes from
// an earlier version and counts as possibly started. Gated work stays held until
// its start is on record.
const held, delivered = "held", "delivered"

func (j *Job) handoffFile() string { return j.dir() + "handoff.json" }

func (s *Store) neverDelivered(j *Job) bool {
	var state string
	return !j.script() && j.Exec == "intent" && s.load(j.handoffFile(), &state) == nil && state == held
}

// handoff decides between the callback and a withdrawal that arrived after the
// grant was issued. Whichever takes dispatch.lock first wins.
func (s *Store) handoff(id string) (*Job, error) {
	if e := s.stage("external-delivery"); e != nil {
		return nil, e
	}
	var j *Job
	e := s.Locked(func() (e error) {
		if j, e = s.Get(id); e != nil {
			return e
		}
		if !s.neverDelivered(j) {
			return ErrConflict
		}
		if e = s.StoppedLocked(j); e != nil {
			return errors.Join(ErrConflict, e, s.cancelUnstarted(j, true))
		}
		if s.Gated {
			return nil
		}
		// The last check was made before the lock was let go.
		if e := s.TakenLocked(j); e != nil {
			if errors.Is(e, ErrHeld) {
				j.Note = e.Error()
			}
			j.because(causeOf(e))
			return errors.Join(ErrConflict, e, s.cancelUnstarted(j, true))
		}
		return s.write(j.handoffFile(), delivered, false)
	})
	if e != nil {
		return nil, e
	}
	return j, s.stage("external-delivered")
}

// Registered returns what a request was registered as, whatever its job says now.
func (s *Store) Registered(request string) (b Binding, e error) {
	if !safe.MatchString(request) {
		return b, ErrConflict
	}
	e = s.load((&Job{Binding: Binding{RequestID: request}}).requestFile(), &b)
	return b, e
}

// AcceptLocked records the start of work inside the step that made the last
// check of it. The work may begin only after this returned.
func (s *Store) AcceptLocked(id, provider string) error {
	j, e := s.Get(id)
	if e != nil {
		return e
	}
	return s.accept(j, provider)
}

// GiveUp closes held work that will not begin. A crash leaves it either closed
// or untouched, and recovery closes that the same way.
func (s *Store) GiveUp(id, reason string) error {
	return s.change(id, func(j *Job) error {
		if !s.neverDelivered(j) {
			return ErrConflict
		}
		if e := s.voidable(j); e != nil {
			return e
		}
		j.Note = reason
		return s.abandon(j)
	})
}

// Unstarted reports whether a job has no execution to wait for.
func (j *Job) Unstarted() bool { return j.Exec == "registered" || j.Exec == "reserved" }

// NeverRan reports a closed job that no executor accepted.
func (j *Job) NeverRan() bool {
	return !j.executed() && (j.Exec == "abandoned" || j.Exec == "exited" && j.Outcome == "blocked")
}

// RevokeLocked shares the lock used to publish a new policy and issue grants.
func (s *Store) RevokeLocked(j *Job, reason string) error {
	if j.Terminal() || j.StopRequested && !j.Unstarted() {
		return nil
	}
	if j.Unstarted() {
		if e := s.voidable(j); e != nil {
			return e
		}
	}
	j.Note = reason
	if j.Unstarted() {
		if !j.script() {
			var g Grant
			if e := s.load(j.dir()+"grant.json", &g); e == nil {
				if !g.matches(j) || (g.State != "issued" && g.State != "revoked") {
					return s.lost(j)
				}
			} else if !errors.Is(e, os.ErrNotExist) || j.Exec == "reserved" {
				return s.lost(j)
			}
		}
		j.because(Cause{Kind: CauseWithdrawn})
		return s.cancelUnstarted(j, true)
	}
	j.because(Cause{Kind: CauseWithdrawn})
	j.StopRequested = true
	return s.save(j, "stop_requested")
}
