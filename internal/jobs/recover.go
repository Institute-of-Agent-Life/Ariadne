package jobs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
)

// Recover replays the authoritative log before accepting new traffic.
func (s *Store) Recover() error {
	if _, e := s.Root.Stat("events.jsonl"); errors.Is(e, os.ErrNotExist) {
		if _, e = s.Root.Stat("jobs"); errors.Is(e, os.ErrNotExist) && s.ReplayPolicy == nil {
			return nil
		}
	}
	return s.Locked(func() error {
		if e := s.replay(true); e != nil {
			return e
		}
		if s.RepairMetering != nil {
			if e := s.RepairMetering(); e != nil {
				return e
			}
		}
		return s.recoverLocked(true)
	})
}

const historyGap = "事件日誌缺漏，保留原投影"

func usagePreserved(prior, current map[string]int64) bool {
	for k, v := range prior {
		if n, ok := current[k]; !ok || n != v {
			return false
		}
	}
	return true
}
func (s *Store) replay(startup bool) error {
	es, e := s.Read(&Cursor{})
	if e != nil {
		return e
	}
	last := map[string][]byte{}
	started, lost := map[string]bool{}, map[string]bool{}
	for _, ev := range es {
		if ev.Type == "task" && safe.MatchString(ev.TaskID) {
			last["tasks/"+ev.TaskID+"/task.json"] = ev.Data
		}
		if name, e := decided(ev); e != nil {
			return e
		} else if name != "" {
			last[name] = ev.Data
		}
		if safe.MatchString(ev.JobID) && bytes.Contains(ev.Data, []byte(`"schema":"ariadne.job/v1"`)) {
			var step Job
			if json.Unmarshal(ev.Data, &step) != nil || step.ID != ev.JobID {
				return ErrUnverified
			}
			started[ev.JobID] = started[ev.JobID] || step.executed() || ev.Type == "started" || ev.Type == "committed"
			lost[ev.JobID] = lost[ev.JobID] || ev.Type == "unverified"
			last["jobs/"+ev.JobID+"/job.json"] = ev.Data
		}
	}
	// A truncated log may have no events for a projected job at all.
	dir, err := s.Root.Open("jobs")
	if err == nil {
		ids, err := dir.Readdirnames(-1)
		dir.Close()
		if err != nil {
			return err
		}
		for _, id := range ids {
			if !strings.HasPrefix(id, "job-") || !safe.MatchString(id) {
				continue
			}
			name := "jobs/" + id + "/job.json"
			if _, ok := last[name]; !ok {
				last[name] = nil
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for name, b := range last {
		if filepath.Base(name) == "job.json" {
			var j Job
			if b != nil && (json.Unmarshal(b, &j) != nil || !safe.MatchString(j.ID) || j.dir()+"job.json" != name) {
				return ErrUnverified
			}
			id := filepath.Base(filepath.Dir(name))
			j.Executed = started[id]
			old, err := s.projection(id)
			if err == nil {
				// Never overwrite stronger projection evidence with a prefix.
				missing := b == nil || old.Exec == "unverified" && !lost[id] ||
					old.executed() && !j.Executed || old.Accepted != "" && old.Accepted != j.Accepted ||
					!usagePreserved(old.Usage, j.Usage) || !old.Resolution.leadsTo(j.Resolution)
				if missing || old.UsageConflict || startup && old.conflictingUsage() {
					j = *old
					j.Executed = j.executed() || started[id]
					j.Exec = "unverified"
					j.Note = historyGap
				}
			} else if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, ErrUnverified) {
				return err
			} else if b == nil {
				continue
			}
			if j.UsageConflict || startup && j.conflictingUsage() {
				j.Exec = "unverified"
				j.UsageConflict = true
				j.Note = "研究者確認的用量與結算紀錄不符"
			}
			b = raw(&j)
			active := "active/" + j.ID
			if !j.Terminal() || j.Exec == "unverified" || j.CostState != "settled" {
				if _, e := s.Root.Stat(active); errors.Is(e, os.ErrNotExist) {
					if e = s.write(active, &j, false); e != nil {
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

// RepairDirtyLocked restores the last synced projection before a writer
// resumes a transaction after dropping dispatch.lock.
func (s *Store) RepairDirtyLocked() error {
	if e := s.repairDirty(); e != nil {
		return e
	}
	// A decision that cannot be completed keeps new work from starting, at the
	// last check. It must not keep finished work from being settled.
	if e := s.completeDecision(); e != nil && !errors.Is(e, record.ErrDamaged) {
		return e
	}
	if s.ReplayPolicy != nil {
		return s.ReplayPolicy()
	}
	return nil
}
func (s *Store) repairDirty() error {
	if _, e := s.Root.Stat("jobs/.dirty"); e == nil {
		if e = s.replay(false); e != nil {
			return e
		}
		if e = s.Root.Remove("jobs/.dirty"); e != nil {
			return e
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return nil
}
func (s *Store) RecoverLocked() error { return s.recoverLocked(false) }
func (s *Store) recoverLocked(report bool) error {
	if e := s.RepairDirtyLocked(); e != nil {
		return e
	}
	var pending Job
	if e := s.load(registering, &pending); e == nil {
		if !safe.MatchString(pending.RequestID) || !safe.MatchString(pending.TaskID) || pending.ID != ID(pending.RequestID) || pending.Exec != "registered" {
			return ErrUnverified
		}
		if j, err := s.Get(pending.ID); errors.Is(err, os.ErrNotExist) {
			var restore func() error
			if pending.Kind == "run" && pending.Runs != "" && pending.ReuseFrom == "" {
				if s.Restore == nil {
					return ErrUnverified
				}
				restore = func() error { return s.Restore(&pending) }
			}
			if e = s.register(&pending, restore); e != nil {
				if !errors.Is(e, ErrContradiction) {
					return e
				}
				if err := s.archiveConflict(&pending); err != nil {
					return err
				}
				if report {
					return e
				}
			}
		} else if err != nil || !bytes.Equal(raw(j.Binding), raw(pending.Binding)) {
			return ErrUnverified
		} else if e = s.Root.Remove(registering); e != nil {
			return e
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	// A record that cannot be read already keeps new work from starting. It must
	// not keep finished work from being settled.
	if e := s.stopTaken(); e != nil && !errors.Is(e, ErrUnverified) {
		return e
	}
	if e := s.StopHeldLocked(); e != nil && !errors.Is(e, ErrUnverified) {
		return e
	}
	list, e := s.Active()
	if e != nil {
		return e
	}
	for _, j := range list {
		if e = s.finishStop(j); e == nil {
			e = s.recoverOne(j)
		}
		// Such work stays as it is, and the budget lets no new work of its study out.
		if e != nil && !errors.Is(e, ErrCharge) {
			return e
		}
	}
	return nil
}

// ErrCharge is what the budget says of work when it cannot tell what was set aside for it.
var ErrCharge = fmt.Errorf("%w", ErrUnverified)

func (s *Store) recoverOne(j *Job) error {
	if !j.UsageConflict && j.conflictingUsage() {
		j.Exec, j.UsageConflict = "unverified", true
		return s.save(j, "unverified")
	}
	if s.RepairCharge != nil && (j.Exec == "exited" || j.Exec == "unverified") && j.CostState != "settled" {
		if err := s.RepairCharge(j); err != nil {
			return err
		}
	}
	if s.Release != nil && (j.Exec == "unverified" || j.Exec == "registered" && j.Waiting == "budget_confirm" && j.CostState == "reserved") {
		var r Resolution
		if e := s.load(j.dir()+"pending-release.json", &r); e == nil {
			if r.Outcome != "abandoned" {
				return ErrUnverified
			}
			j.Resolution = &r
			return s.abandon(j)
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		}
	}
	switch j.Exec {
	case "registered", "reserved":
		if j.Waiting != "" {
			if j.StopRequested && s.voidable(j) == nil {
				return s.cancelUnstarted(j, false)
			}
			return nil
		}
		if j.Exec == "registered" && !j.StopRequested && s.Paused != nil {
			paused, e := s.Paused(j)
			if e != nil {
				return e
			}
			var nonce string
			if paused && s.load(j.dir()+"pending-nonce.json", &nonce) == nil && sum([]byte(nonce)) == j.GrantNonceSHA256 {
				j.Waiting = "paused"
				return s.save(j, "waiting")
			}
		}
		if s.Release == nil && s.voidable(j) != nil {
			return nil
		}
		return s.abandon(j)
	case "exited":
		if r := j.Resolution; r != nil && r.Usage != nil && j.CostState != "settled" {
			return s.settle(j, r.ProviderID, *r.Usage)
		}
		if r := j.Receipt; j.Kind == LibrarySearch && r != nil && r.Amount != nil && j.CostState != "settled" {
			return s.settle(j, j.Accepted, *r.Amount)
		}
		if j.Kind == "model_turn" && j.Outcome == "succeeded" && j.CostState != "settled" && j.Receipt != nil && j.Receipt.ReplySHA256 != "" {
			// FinishExternal can precede the adapter's own Settle call.
			lease, e := s.lock(j.dir()+"run.lock", true)
			if errors.Is(e, syscall.EWOULDBLOCK) {
				return nil
			}
			if e != nil {
				return e
			}
			defer lease.Close()
			return s.recoverTurn(j)
		}
		if j.script() && j.CostState == "reserved" {
			return s.settle(j, "local", 0)
		}
		return nil
	case "started", "intent":
		if j.Kind == LibrarySearch {
			if j.Exec == "intent" && j.StopRequested && s.voidable(j) == nil {
				return s.abandon(j)
			}
			return nil // only whoever has the database can say what became of it
		}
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
		if s.neverDelivered(j) {
			if s.voidable(j) != nil {
				return nil
			}
			return s.abandon(j)
		}
		if j.Kind == "model_turn" {
			return s.recoverTurn(j)
		}
		return s.external(j, false)
	}
	if s.CheckStorage != nil && j.Runs != "" {
		if err := s.CheckStorage(j); err != nil {
			return err
		}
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
		if _, e = os.Stat(filepath.Join(work, "jobs")); errors.Is(e, os.ErrNotExist) {
			if _, e = os.Stat(filepath.Join(work, "policy", "pending.json")); errors.Is(e, os.ErrNotExist) {
				return nil
			}
		}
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

// ErrElsewhere says that another channel has to be asked about a job. The job
// stays as it is.
var ErrElsewhere = errors.New("這個工作由另一個通道查詢")

func (s *Store) external(j *Job, retryable bool) error {
	if j.Kind == "yuki" && s.Query == nil {
		return nil // only a store that can ask the service may judge it
	}
	if j.Kind == "yuki" {
		state, r, e := s.Query(j)
		if errors.Is(e, ErrElsewhere) {
			return nil
		}
		if e != nil && retryable {
			return nil
		}
		if e != nil {
			return s.lost(j)
		}
		if state == "not_found" && j.Exec == "intent" {
			recorded, e := s.executionRecorded(j)
			if e != nil {
				return e
			}
			if recorded {
				return s.lost(j)
			}
			return s.abandon(j)
		}
		if state == "running" || state == "ended" {
			if j.Exec == "intent" {
				j.Exec = "started"
				j.CostState = "committed"
				if s.Provider != nil {
					j.Accepted = s.Provider(j)
				}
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

const registering = "jobs/.registering"

// Registration may have been interrupted before the active index exists.
func (s *Store) RegistrationRuns() (string, error) {
	var j Job
	e := s.load(registering, &j)
	if errors.Is(e, os.ErrNotExist) {
		return "", nil
	}
	return j.Runs, e
}

func (j *Job) stepFile() string {
	return "tasks/" + j.TaskID + "/steps/" + sum(raw([]string{j.Parent, j.StepKey}))
}
func (j *Job) requestFile() string { return "requests/" + j.RequestID + ".json" }

// An interrupted exclusive write can only be a prefix of the pinned value.
// Never replace an unrelated step or request during recovery.
func (s *Store) registerFile(name string, x any) error {
	data, e := s.Root.ReadFile(name)
	if errors.Is(e, os.ErrNotExist) {
		return s.write(name, x, true)
	}
	if e != nil {
		return e
	}
	expected := raw(x)
	if bytes.Equal(data, expected) {
		return nil
	}
	if !bytes.HasPrefix(expected, data) {
		return errors.Join(ErrConflict, ErrContradiction)
	}
	return s.write(name, x, false)
}
func (s *Store) register(j *Job, register func() error) error {
	if e := s.registerFile(j.stepFile(), j.ID); e != nil {
		return e
	}
	if e := s.stage("step-synced"); e != nil {
		return e
	}
	if register == nil {
		register = func() error { return s.registerFile(j.requestFile(), j.Binding) }
	}
	if e := register(); e != nil {
		return e
	}
	if e := s.stage("request-synced"); e != nil {
		return e
	}
	if e := s.write("active/"+j.ID, j, false); e != nil {
		return e
	}
	if e := s.stage("before-registered"); e != nil {
		return e
	}
	if e := s.save(j, "registered"); e != nil {
		return e
	}
	return s.Root.Remove(registering)
}
