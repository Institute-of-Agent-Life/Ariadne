package jobs

import (
	"errors"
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
func (s *Store) CreateLocked(name string, v any) error { return s.write(name, v, true) }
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

// RevokeLocked shares the lock used to publish a new policy and issue grants.
func (s *Store) RevokeLocked(j *Job, reason string) error {
	if j.Terminal() || j.StopRequested {
		return nil
	}
	j.Note = reason
	if j.Exec == "registered" || j.Exec == "reserved" {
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
		return s.cancelUnstarted(j, true)
	}
	j.StopRequested = true
	return s.save(j, "stop_requested")
}
