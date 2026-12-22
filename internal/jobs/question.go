package jobs

import (
	"errors"
	"os"
)

// AwaitResearcher holds the turn that follows a question to the researcher.
// Without run it registers the turn. The turn has no content yet, holds no
// money, and its first event names the turn that asked. With run it continues
// the same job: b then carries the content composed after the answer, and the
// job passes the whole final review. A retry returns the original job.
func (s *Store) AwaitResearcher(b Binding, asked string, run func(*Job) error) (*Job, error) {
	if b.Kind != "model_turn" || (b.ContextID == "") != (run == nil) || (b.ContextSHA256 == "") != (run == nil) {
		return nil, ErrConflict
	}
	context, digest, args := b.ContextID, b.ContextSHA256, b.Args
	b.ContextID, b.ContextSHA256, b.Args = "", "", nil
	var j *Job
	if e := s.Locked(func() (e error) {
		if e = s.RecoverLocked(); e == nil {
			j, e = s.question(b, asked)
		}
		return e
	}); e != nil || run == nil {
		return j, e
	}
	if j.Exec != "registered" || j.Waiting != "researcher_input" {
		// The first answer is bound for good. Work that ended before any answer
		// has none to compare.
		if j.ContextID == "" && j.NeverRan() || j.ContextID == context && j.ContextSHA256 == digest && sum(raw(j.Args)) == sum(raw(args)) {
			return j, nil
		}
		return nil, ErrConflict
	}
	return s.continueWaiting(j.ID, "researcher_input", "researcher_answered", func(j *Job) error {
		j.ContextID, j.ContextSHA256, j.Args = context, digest, args
		return nil
	}, run)
}

// question registers the turn once. The caller holds dispatch.lock.
func (s *Store) question(b Binding, asked string) (*Job, error) {
	if !safe.MatchString(b.RequestID) || !safe.MatchString(b.TaskID) || b.StepKey == "" || b.OriginStep == "" || b.GrantNonceSHA256 != "" || s.RequireIdentity && b.Executor == "" {
		return nil, ErrConflict
	}
	from, e := s.Get(asked)
	if e != nil || from.Kind != "model_turn" || from.TaskID != b.TaskID || from.Exec != "exited" {
		return nil, ErrConflict
	}
	id := ID(b.RequestID)
	if old, e := s.Get(id); e == nil {
		same := old.Binding
		same.ContextID, same.ContextSHA256, same.Args = "", "", nil
		b.GrantNonceSHA256 = same.GrantNonceSHA256
		if sum(raw(same)) != sum(raw(b)) {
			return nil, ErrConflict
		}
		return old, nil
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if e = s.CheckPreviewClaim(b.RequestID, "", ""); e != nil {
		return nil, e
	}
	if s.InitializeMetering != nil {
		if e = s.InitializeMetering(); e != nil {
			return nil, e
		}
	}
	nonce := token()
	b.GrantNonceSHA256 = sum([]byte(nonce))
	j := &Job{Binding: b, Schema: "ariadne.job/v1", ID: id, Exec: "registered", Waiting: "researcher_input", Evidence: map[string]string{"plan": "present", "command": "missing", "execution": "missing", "artifacts": "missing", "review": "missing", "adoption": "missing"}}
	for _, name := range []string{conflictDir + id + ".json", j.stepFile(), j.requestFile(), registering} {
		if _, e = s.Root.Lstat(name); !errors.Is(e, os.ErrNotExist) {
			return nil, ErrConflict
		}
	}
	// Both come before the registration, so no waiting turn lacks them.
	if e = s.write(j.dir()+"pending-nonce.json", nonce, false); e != nil {
		return nil, e
	}
	if e = s.Emit("researcher_asked", b.TaskID, id, map[string]string{"job_id": id, "request_id": b.RequestID, "asked_by": asked}); e != nil {
		return nil, e
	}
	if e = s.write(registering, j, false); e != nil {
		return nil, e
	}
	return j, s.register(j, nil)
}
