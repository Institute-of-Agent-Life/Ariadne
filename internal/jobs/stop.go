package jobs

import (
	"errors"
	"fmt"
	"os"
	"slices"
)

// ErrStopped refuses work that the researcher stopped before it began.
var ErrStopped = fmt.Errorf("研究者已停止這項工作，不再開始: %w", ErrConflict)

// Stop holds what the researcher decided about one job: every request to stop
// it, in order. It counts before the job is registered and after the core
// ended. A withdrawn grant, a takeover and the end of the core set only the
// stop request of the job itself, because none of them is a decision about
// work that goes on elsewhere.
type Stop struct {
	Schema   string   `json:"schema"`
	TaskID   string   `json:"task_id"`
	JobID    string   `json:"job"` // not "job_id", which has to name a job on record
	Requests []string `json:"requests"`
}

const stopDecided = "stop_decided"

// TaskStopFile marks a task that the researcher stopped as a whole.
func TaskStopFile(task string) string { return "tasks/" + task + "/stopped.json" }

func stopFile(task, id string) string { return "tasks/" + task + "/stops/" + id + ".json" }

// Stops lists the requests of the researcher to stop a job, oldest first.
func (s *Store) Stops(task, id string) ([]string, error) {
	if !safe.MatchString(task) || !safe.MatchString(id) {
		return nil, ErrConflict
	}
	var x Stop
	if e := s.load(stopFile(task, id), &x); errors.Is(e, os.ErrNotExist) {
		return nil, nil
	} else if e != nil {
		return nil, e
	}
	if x.Schema != "ariadne.stop/v1" || x.TaskID != task || x.JobID != id || len(x.Requests) == 0 {
		return nil, ErrUnverified
	}
	return x.Requests, nil
}

// Stop keeps the decision first and then asks the job to stop, if there is one
// yet. The same request again is the same decision.
func (s *Store) Stop(request, task, id string) error {
	return s.Locked(func() error {
		j, e := s.Get(id)
		if errors.Is(e, os.ErrNotExist) {
			return s.decideStop(request, task, id)
		}
		if e != nil {
			return e
		}
		if j.TaskID != task {
			return ErrConflict
		}
		if said, e := s.Stops(task, id); e != nil || j.Terminal() {
			if e == nil && !slices.Contains(said, request) {
				e = ErrConflict
			}
			return e
		}
		if e = s.decideStop(request, task, id); e != nil {
			return e
		}
		return s.stopLocked(j, Cause{Kind: CauseStopped})
	})
}

func (s *Store) decideStop(request, task, id string) error {
	said, e := s.Stops(task, id)
	if e != nil || slices.Contains(said, request) {
		return e
	}
	if !safe.MatchString(request) {
		return ErrConflict
	}
	return s.decide(stopDecided, task, stopFile(task, id), Stop{"ariadne.stop/v1", task, id, append(said, request)})
}

// StoppedLocked is the last question before each start. Whoever finds a decision
// also carries it out, because the core that took it may have died before it
// asked the job. A record that cannot be read may be such a decision.
func (s *Store) StoppedLocked(j *Job) error {
	if j.Terminal() {
		return ErrConflict
	}
	if _, e := s.Root.Lstat(TaskStopFile(j.TaskID)); !errors.Is(e, os.ErrNotExist) {
		return errors.Join(ErrStopped, e, s.stopLocked(j, Cause{Kind: CauseStopped}))
	}
	if e := s.finishStop(j); e != nil {
		return e
	}
	if !j.StopRequested {
		return nil
	}
	if c := j.Cause; c != nil && c.Kind == CauseHeld && len(c.Decisions) > 0 {
		return errors.Join(ErrStopped, &Held{c.Decisions})
	}
	return ErrStopped
}

// finishStop asks a job whose stop was decided right before the core died.
func (s *Store) finishStop(j *Job) error {
	if j.Terminal() || j.StopRequested {
		return nil
	}
	said, e := s.Stops(j.TaskID, j.ID)
	if e != nil || len(said) == 0 {
		return e
	}
	return s.stopLocked(j, Cause{Kind: CauseStopped})
}
