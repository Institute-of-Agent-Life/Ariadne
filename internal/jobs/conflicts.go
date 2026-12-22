package jobs

import (
	"bytes"
	"errors"
	"os"
	"strings"
)

// Only a proved contradiction may retire a pending registration. A failed
// read/write leaves the shared recovery marker in place for the next opener.
var ErrContradiction = errors.New("矛盾登記")

const conflictDir = "jobs/conflicts/"

type ConflictResolution struct {
	Outcome string `json:"outcome"`
	Reason  string `json:"reason"`
	At      string `json:"at"`
}
type RegistrationConflict struct {
	Kind         string              `json:"kind"`
	Status       string              `json:"status"`
	Registration Job                 `json:"registration"`
	Resolution   *ConflictResolution `json:"resolution,omitempty"`
}

func (s *Store) Conflict(id string) (*RegistrationConflict, error) {
	if !safe.MatchString(id) {
		return nil, ErrConflict
	}
	c := &RegistrationConflict{Kind: ErrContradiction.Error(), Status: "blocked"}
	if err := s.load(conflictDir+id+".json", &c.Registration); err != nil {
		return nil, err
	}
	j := &c.Registration
	if j.ID != id || ID(j.RequestID) != id || j.Exec != "registered" {
		return nil, ErrUnverified
	}
	var r ConflictResolution
	err := s.load(conflictDir+id+".resolution.json", &r)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if r.Outcome != "abandoned" || strings.TrimSpace(r.Reason) == "" || r.At == "" {
		return nil, ErrUnverified
	}
	c.Resolution = &r
	c.Status = r.Outcome
	return c, nil
}

// dispatch.lock serializes the absence check and rename. The file already
// contains the original synced bytes. A crash cannot expose a partial copy.
func (s *Store) archiveConflict(j *Job) error {
	if err := s.Root.MkdirAll(conflictDir, 0700); err != nil {
		return err
	}
	dst := conflictDir + j.ID + ".json"
	prior, err := s.Root.ReadFile(dst)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err = s.Root.Rename(registering, dst); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		pending, e := s.Root.ReadFile(registering)
		if e != nil {
			return e
		}
		if !bytes.Equal(prior, pending) {
			return ErrConflict
		}
		if err = s.Root.Remove(registering); err != nil {
			return err
		}
	}
	if err = s.syncDir(conflictDir); err != nil {
		return err
	}
	return s.syncDir("jobs")
}

func (s *Store) resolveConflict(id string, r Resolution) error {
	l, err := s.lock("dispatch.lock", false)
	if err != nil {
		return err
	}
	defer l.Close()
	c, err := s.Conflict(id)
	if err != nil {
		return err
	}
	if r.Outcome != "abandoned" || strings.TrimSpace(r.Reason) == "" || r.Usage != nil || r.ProviderID != "" {
		return ErrConflict
	}
	if c.Resolution != nil {
		if c.Resolution.Reason == r.Reason {
			return nil
		}
		return ErrConflict
	}
	j := &c.Registration
	for _, file := range []string{"started", "stages.jsonl", "job.json", "receipt.json"} {
		if _, e := s.Root.Lstat(j.dir() + file); !errors.Is(e, os.ErrNotExist) {
			return ErrUnverified
		}
	}
	if j.Kind == "run" {
		if s.CheckConflict == nil {
			return ErrUnverified
		}
		if err = s.CheckConflict(j); err != nil {
			return err
		}
	}
	return s.write(conflictDir+id+".resolution.json", ConflictResolution{r.Outcome, r.Reason, now()}, false)
}
