package jobs

import (
	"errors"
	"os"
	"strings"
)

// Conditions are fingerprints supplied by the executor after probing the
// environment. An unspecified seed or probe never counts as a match.
type Conditions struct {
	Deterministic bool   `json:"deterministic"`
	Inputs        string `json:"inputs"`
	Scripts       string `json:"scripts"`
	Environment   string `json:"environment"`
	Random        string `json:"random"`
	RandomBasis   string `json:"random_basis,omitempty"`
	Command       string `json:"command"`
}

var ErrDuplicate = errors.New("相同条件已有成功运行，请选择复用或重新运行")

// ReviewReuse checks the active origin and current policy before probing
// and again before registration. The caller holds dispatch.lock.
func (s *Store) ReviewReuse(b Binding) error {
	return s.review(&Job{ID: ID(b.RequestID), Schema: "ariadne.job/v1", Binding: b, Exec: "registered"})
}

// Duplicate returns a verified candidate before the caller checks the
// remaining execution limit. Begin repeats the check under the same lock.
func (s *Store) Duplicate(b Binding) (*Job, error) { return s.repeat(b) }
func (s *Store) repeat(b Binding) (*Job, error) {
	c := b.Conditions
	if c == nil || !c.Deterministic || c.Inputs == "" || c.Scripts == "" || c.Environment == "" || c.Random == "" || c.Command == "" || b.Kind != "run" || b.Rerun {
		if b.ReuseFrom != "" {
			return nil, ErrConflict
		}
		return nil, nil
	}
	dir, e := s.Root.Open("jobs")
	if errors.Is(e, os.ErrNotExist) && b.ReuseFrom == "" {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	defer dir.Close()
	ids, e := dir.Readdirnames(-1)
	if e != nil {
		return nil, e
	}
	for _, id := range ids {
		if !strings.HasPrefix(id, "job-") || b.ReuseFrom != "" && id != b.ReuseFrom {
			continue
		}
		j, e := s.projection(id)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return nil, e
		}
		if j.Kind != "run" || j.Exec != "exited" || j.Outcome != "succeeded" || j.ReuseFrom != "" || j.Receipt == nil || !safe.MatchString(j.Receipt.Run) || j.Conditions == nil || *j.Conditions != *c || j.Executor != b.Executor || j.CodeChange != b.CodeChange {
			continue
		}
		if _, e = s.Root.Stat("quarantine/" + j.Receipt.Run + ".json"); !errors.Is(e, os.ErrNotExist) {
			continue
		}
		if s.Inspect != nil {
			verified, e := s.Inspect(j)
			if e != nil || verified == nil || verified.Run != j.Receipt.Run || verified.RunSHA256 != j.Receipt.RunSHA256 || verified.Outcome != "succeeded" {
				continue
			}
		}
		if b.ReuseFrom == "" {
			return j, ErrDuplicate
		}
		return j, nil
	}
	if b.ReuseFrom != "" {
		return nil, ErrConflict
	}
	return nil, nil
}

// BlockRun persists just the tool call. A subsequent authorized run has
// a fresh request id, continues this job and inherits its origin.
func (s *Store) BlockRun(b Binding, required []string) (*Job, error) {
	if b.Kind != "tool_call" || b.Tool != "request_run" || len(required) == 0 {
		return nil, ErrConflict
	}
	b.Required = required
	return s.Dispatch(b)
}
