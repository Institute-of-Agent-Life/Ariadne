package policy

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

type Probe func(string) (Executor, error)
type Checks struct {
	Identify Probe
	Snapshot func(*jobs.Job) (string, string, error)
	Volumes  func(*jobs.Job) error
	Idle     func(*jobs.Job) bool
}

type Risk struct {
	Job          string       `json:"job_id"`
	Origin       string       `json:"origin_step"`
	Author       string       `json:"author"`
	Object       Object       `json:"object"`
	Action       string       `json:"action"`
	Evidence     string       `json:"evidence"`
	Plan         string       `json:"plan"`
	Alternative  string       `json:"alternative"`
	Checkpoint   string       `json:"checkpoint"`
	Inputs       string       `json:"inputs"`
	Dependencies []string     `json:"dependencies"`
	Review       jobs.Binding `json:"review"`
	Reason       string       `json:"reason"`
	Approved     bool         `json:"approved"`
}

func riskFile(id string) string { return "policy/risks/" + id + ".json" }
func RiskState(s *jobs.Store, id string) (Risk, error) {
	var r Risk
	if !safe.MatchString(id) {
		return r, ErrDenied
	}
	err := load(s, riskFile(id), &r)
	if err == nil && r.Job != id {
		return r, jobs.ErrConflict
	}
	return r, err
}

func (r *Risk) save(s *jobs.Store, reason string) error {
	r.Reason = reason
	return s.SaveLocked(riskFile(r.Job), r)
}

func (r *Risk) deny(s *jobs.Store, reason string) error {
	return errors.Join(jobs.ErrRisk, r.save(s, reason))
}

func gate(s *jobs.Store, j *jobs.Job, p Policy, o Object) error {
	entries, e := fs.ReadDir(s.Root.FS(), "policy/risks")
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	approved := false
	for _, f := range entries {
		if !strings.HasPrefix(f.Name(), "job-") || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		r, e := RiskState(s, strings.TrimSuffix(f.Name(), ".json"))
		if e != nil {
			return e
		}
		if r.Approved {
			if r.Job == j.ID {
				approved = true
			}
			continue
		}
		if j.ID == r.Job || r.Origin == j.OriginStep || j.Parent == r.Job || j.Continues == r.Job || slices.Contains(r.Dependencies, j.OriginStep) {
			j.Note = "风险暂停 " + r.Job
			return jobs.ErrRisk
		}
	}
	action := Action(j, o.Excerpt)
	if approved || !slices.Contains(p.Risks, action) {
		return nil
	}
	checkpoint := j.ContentSHA256
	if checkpoint == "" {
		checkpoint = j.InstructionSHA256
	}
	if checkpoint == "" {
		checkpoint = j.ContextSHA256
	}
	r := Risk{Job: j.ID, Author: j.Executor, Origin: j.OriginStep, Object: o, Action: action, Plan: action, Alternative: "停止该步骤，改由研究者核验", Evidence: "策略标记不可逆风险", Checkpoint: checkpoint, Inputs: o.BaseRunSHA256}
	j.Note = "风险暂停 " + r.Job
	return r.deny(s, "等待独立复核")
}

func Expand(s *jobs.Store, id string, dependencies []string) error {
	return s.Locked(func() error {
		r, e := RiskState(s, id)
		if e != nil {
			return e
		}
		if r.Approved {
			return jobs.ErrConflict
		}
		r.Dependencies = append(r.Dependencies, dependencies...)
		return r.save(s, r.Reason)
	})
}

func independent(a, b Model) bool {
	for _, m := range []Model{a, b} {
		if m.Vendor == "" || m.Name == "" || m.Name == "unknown" || m.Vendor == "unknown" {
			return false
		}
	}
	return a.Vendor != b.Vendor && a.Name != b.Name
}

func (r *Risk) validate(s *jobs.Store, p Policy, peer string, probe Probe) error {
	if probe == nil {
		return r.deny(s, "待聯調")
	}
	found := false
	for _, ch := range p.Channels {
		if ch.Fingerprint == peer && ch.Egress != "none" {
			found = true
		}
	}
	if !found {
		return r.deny(s, "待聯調")
	}
	a, e := probe(r.Author)
	if e != nil || a.Fingerprint() != r.Author {
		return r.deny(s, "作者身份不符")
	}
	b, e := probe(peer)
	if e != nil || b.Fingerprint() != peer {
		return r.deny(s, "复核身份不符")
	}
	if !independent(a.Model, b.Model) {
		return r.deny(s, "底层模型相同或不明")
	}
	return nil
}

// Pin the review before handing it to the adapter. Never hold dispatch.lock
// during the review. The adapter must return a journalled job.
func Review(s *jobs.Store, id, peer string, probe Probe, run func(jobs.Binding) (*jobs.Job, error)) error {
	var binding jobs.Binding
	e := s.Locked(func() error {
		r, e := RiskState(s, id)
		if e != nil {
			return e
		}
		if r.Review.RequestID != "" || r.Approved || run == nil {
			return jobs.ErrConflict
		}
		p, e := Current(s, r.Object.Study)
		if e != nil {
			return e
		}
		if e = r.validate(s, p, peer, probe); e != nil {
			return e
		}
		req := "review-" + rand.Text()
		args, _ := json.Marshal(map[string]string{"job": id, "author": r.Author, "reviewer": peer, "checkpoint": r.Checkpoint, "inputs": r.Inputs})
		binding = jobs.Binding{RequestID: req, Kind: "model_turn", TaskID: req, StepKey: req, OriginStep: "review-" + id, ContextID: id, ContextSHA256: digest(args), Args: args, Executor: peer, PolicyVersion: p.Version}
		for _, g := range p.Grants {
			if g.Fingerprint == peer && g.Action == "model_call" {
				binding.GrantIDs = append(binding.GrantIDs, g.ID)
			}
		}
		if _, e = p.Authorize(&jobs.Job{Binding: binding}, r.Object, "model_call"); e != nil {
			return r.deny(s, "待聯調")
		}
		r.Review = binding
		return r.save(s, "复核中")
	})
	if e != nil {
		return e
	}
	result, err := run(binding)
	return s.Locked(func() error {
		r, e := RiskState(s, id)
		if e != nil {
			return e
		}
		if err != nil || result == nil || result.ID != jobs.ID(binding.RequestID) || r.Review.RequestID != binding.RequestID || !r.reviewed(s) {
			r.Review = jobs.Binding{}
			return r.deny(s, "复核绑定或结果不符")
		}
		return r.save(s, "等待研究者批准")
	})
}

func (r Risk) reviewed(s *jobs.Store) bool {
	if r.Review.RequestID == "" {
		return false
	}
	j, e := s.Get(jobs.ID(r.Review.RequestID))
	if e != nil || j.Exec != "exited" || j.Outcome != "succeeded" {
		return false
	}
	want := r.Review
	want.GrantNonceSHA256 = j.GrantNonceSHA256
	a, _ := json.Marshal(want)
	b, _ := json.Marshal(j.Binding)
	return string(a) == string(b)
}

func Resume(s *jobs.Store, id string, c Checks, approved bool, reason string) (*jobs.Job, error) {
	return s.ContinueRisk(id, func(j *jobs.Job) error {
		r, e := RiskState(s, id)
		if e != nil {
			return e
		}
		if !r.reviewed(s) || r.Author != j.Executor {
			return jobs.ErrRisk
		}
		p, e := Current(s, r.Object.Study)
		if e != nil {
			return e
		}
		if e = r.validate(s, p, r.Review.Executor, c.Identify); e != nil {
			return e
		}
		if _, e = p.Authorize(j, r.Object, "resume_after_risk"); e != nil {
			return r.deny(s, "缺恢复授予")
		}
		if c.Snapshot == nil {
			return r.deny(s, "缺检查点")
		}
		checkpoint, inputs, e := c.Snapshot(j)
		if e != nil || checkpoint == "" || inputs == "" || checkpoint != r.Checkpoint || inputs != r.Inputs {
			return r.deny(s, "检查点或输入改变")
		}
		if c.Volumes != nil {
			e = c.Volumes(j)
		} else {
			e = CheckVolumes(s, j.Runs, nil)
		}
		if e != nil {
			return r.deny(s, "存储卷不符")
		}
		if !s.GroupGone(j) || c.Idle != nil && !c.Idle(j) {
			return r.deny(s, "原进程仍存活")
		}
		req, e := p.Authorize(j, r.Object, r.Action)
		if e != nil {
			return r.deny(s, "原授予失效")
		}
		if _, e = budget.Check(s, j, req); e != nil {
			return r.deny(s, "剩余额度不足")
		}
		if !approved || strings.TrimSpace(reason) == "" {
			return r.deny(s, "需要研究者批准和理由")
		}
		r.Approved = true
		j.Note = reason
		return r.save(s, reason)
	})
}
