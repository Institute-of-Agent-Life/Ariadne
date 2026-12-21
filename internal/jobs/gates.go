package jobs

import (
	"errors"
	"os"
)

var ErrRisk = errors.New("风险暂停")

// ContinueRisk reuses the nonce and delivery path of a parked registration.
// Validation and the final check run in the same critical section.
func (s *Store) ContinueRisk(id string, check func(*Job) error) (*Job, error) {
	if check == nil {
		return nil, ErrRisk
	}
	return s.continueWaiting(id, "paused", "risk_approved", check)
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
	if j.Exec == "registered" {
		j.Waiting = ""
		j.Exec = "exited"
		j.Outcome = "blocked"
		j.CostState = "settled"
		return s.save(j, "blocked")
	}
	j.StopRequested = true
	return s.save(j, "stop_requested")
}
