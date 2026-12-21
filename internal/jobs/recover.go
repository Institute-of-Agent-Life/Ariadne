package jobs

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Recover replays the authoritative log before accepting new traffic.
func (s *Store) Recover() error {
	if _, e := s.Root.Stat("events.jsonl"); errors.Is(e, os.ErrNotExist) {
		return nil
	}
	return s.Locked(func() error {
		if e := s.replay(); e != nil {
			return e
		}
		return s.RecoverLocked()
	})
}
func (s *Store) replay() error {
	es, e := s.Read(&Cursor{})
	if e != nil {
		return e
	}
	last := map[string][]byte{}
	for _, ev := range es {
		if ev.Type == "task" && safe.MatchString(ev.TaskID) {
			last["tasks/"+ev.TaskID+"/task.json"] = ev.Data
		}
		if safe.MatchString(ev.JobID) && bytes.Contains(ev.Data, []byte(`"schema":"ariadne.job/v1"`)) {
			last["jobs/"+ev.JobID+"/job.json"] = ev.Data
		}
	}
	for name, b := range last {
		if filepath.Base(name) == "job.json" {
			var j Job
			if json.Unmarshal(b, &j) != nil || !safe.MatchString(j.ID) || j.dir()+"job.json" != name {
				return ErrUnverified
			}
			active := "active/" + j.ID
			if !j.Terminal() || j.Exec == "unverified" || j.CostState != "settled" {
				if _, e := s.Root.Stat(active); errors.Is(e, os.ErrNotExist) {
					if e = s.write(active, &j, true); e != nil {
						return e
					}
				}
			} else if e := s.Root.Remove(active); e != nil && !errors.Is(e, os.ErrNotExist) {
				return e
			}
		}
		if old, e := s.Root.ReadFile(name); e == nil && bytes.Equal(old, b) {
			continue
		}
		if e := s.project(name, json.RawMessage(b)); e != nil {
			return e
		}
	}
	return nil
}
func (s *Store) RecoverLocked() error {
	if _, e := s.Root.Stat("jobs/.dirty"); e == nil {
		if e = s.replay(); e != nil {
			return e
		}
		if e = s.Root.Remove("jobs/.dirty"); e != nil {
			return e
		}
	}
	list, e := s.Active()
	if e != nil {
		return e
	}
	for _, j := range list {
		if e = s.recoverOne(j); e != nil {
			return e
		}
	}
	return nil
}
func (s *Store) recoverOne(j *Job) error {
	switch j.Exec {
	case "registered", "reserved":
		if j.Waiting != "" {
			return nil
		}
		return s.abandon(j)
	case "exited":
		if r := j.Resolution; r != nil && r.Usage != nil && j.CostState != "settled" {
			return s.settle(j, r.ProviderID, *r.Usage)
		}
		if j.script() && j.CostState == "reserved" {
			return s.settle(j, "local", 0)
		}
		return nil
	case "started", "intent":
	default:
		return nil
	}
	// The core holds delivery.lock only until the child owns run.lock.
	// Never wait for either while holding dispatch.lock.
	for _, file := range []string{"delivery.lock", "run.lock"} {
		l, e := s.lock(j.dir()+file, true)
		if errors.Is(e, syscall.EWOULDBLOCK) {
			return nil
		}
		if e != nil {
			return e
		}
		defer l.Close()
	}
	if !j.script() {
		return s.external(j, false)
	}
	if j.Exec == "intent" {
		var g Grant
		_, err := s.Root.Lstat(j.dir() + "started")
		if errors.Is(err, os.ErrNotExist) && s.load(j.dir()+"grant.json", &g) == nil && (g.State == "issued" || g.State == "revoked") && g.Digest == sum(raw(j.Binding)) {
			return s.abandon(j)
		}
	}
	if !s.takeover(j) {
		return s.lost(j)
	}
	var r Receipt
	if e := s.load(j.dir()+"receipt.json", &r); e == nil && r.JobID == j.ID {
		return s.finish(j, &r)
	}
	if s.Inspect != nil {
		r, e := s.Inspect(j)
		if e == nil && r != nil {
			if j.Kind == "run" {
				j.Note = "監管中斷，按 P01 封存判定"
			}
			r.JobID = j.ID
			if e = s.write(j.dir()+"receipt.json", r, false); e != nil {
				return e
			}
			return s.finish(j, r)
		}
	}
	return s.lost(j)
}

// Recover starts with validated workspace roots supplied by the dispatcher.
// Empty P03 workspaces require no migration or lock file.
func Recover(work, runs string, open func(string, string) (*Store, func(), error)) error {
	if _, e := os.Stat(filepath.Join(work, "events.jsonl")); errors.Is(e, os.ErrNotExist) {
		return nil
	}
	s, close, e := open(work, runs)
	if e != nil {
		return e
	}
	defer close()
	return s.Recover()
}

// Observe is called by an online executor after a response is lost.
// A Yuki UUID can still be queried during the first minute.
func (s *Store) Observe(id string, elapsed time.Duration) error {
	return s.change(id, func(j *Job) error {
		if j.script() || j.Exec != "started" && j.Exec != "intent" || elapsed < 0 {
			return ErrConflict
		}
		return s.external(j, elapsed <= time.Minute)
	})
}

func (s *Store) external(j *Job, retryable bool) error {
	if j.Kind == "yuki" && s.Query != nil {
		state, r, e := s.Query(j)
		if e != nil && retryable {
			return nil
		}
		if e != nil {
			return s.lost(j)
		}
		if state == "not_found" && j.Exec == "intent" {
			return s.abandon(j)
		}
		if state == "running" || state == "ended" {
			if j.Exec == "intent" {
				j.Exec = "started"
				j.CostState = "committed"
				if e = s.save(j, "started"); e != nil {
					return e
				}
			}
			if r != nil {
				r.JobID = j.ID
				return s.finish(j, r)
			}
			if state == "running" {
				return nil
			}
		}
	}
	return s.lost(j)
}
