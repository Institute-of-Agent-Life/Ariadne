package policy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type Probe func(string) (Executor, error)
type Checks struct {
	DissentSeen bool
	Identify    Probe
	Snapshot    func(*jobs.Job) (string, string, error)
	Volumes     func(*jobs.Job) error
	Idle        func(*jobs.Job) bool
}

type ReviewStatus string

const (
	NotRequested     ReviewStatus = "未要求"
	AwaitingApproval ReviewStatus = "待研究者批准複核"
	Ready            ReviewStatus = "已登記待送"
	Reviewing        ReviewStatus = "進行中"
	Reviewed         ReviewStatus = "已完成"
	Invalid          ReviewStatus = "已失效"
)

type Conclusion string

const (
	Agree    Conclusion = "agree"
	Disagree Conclusion = "disagree"
	Unsure   Conclusion = "unsure"
)

type ReviewResult struct {
	Schema     string     `json:"schema"`
	RiskID     string     `json:"risk_job_id"`
	ReviewID   string     `json:"review_job_id"`
	Reviewer   string     `json:"reviewer"`
	Checkpoint string     `json:"checkpoint"`
	Inputs     string     `json:"inputs"`
	Conclusion Conclusion `json:"conclusion"`
	Reason     string     `json:"reason"`
	At         time.Time  `json:"at"`
}
type Waiting struct {
	Upstream []string `json:"upstream"`
	// Cleared is set when the job passed the gate after all.
	Cleared bool `json:"cleared,omitempty"`
}
type Risk struct {
	ReviewOf     string       `json:"review_of,omitempty"`
	Status       ReviewStatus `json:"review_status"`
	GrantID      string       `json:"grant_id,omitempty"`
	Approval     string       `json:"approval,omitempty"`
	DissentSeen  bool         `json:"dissent_seen,omitempty"`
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
	if err == nil && r.Object.Synthetic == jobs.Unsaid {
		// A risk from before may have a task that says the kind.
		var t jobs.Task
		if j, e := s.Get(id); e == nil && load(s, "tasks/"+j.TaskID+"/task.json", &t) == nil && t.Study == r.Object.Study {
			r.Object.Synthetic = t.Synthetic
		}
	}
	return r, err
}

// study is where the risk belongs.
func (r Risk) study() (refs.Study, error) { return r.Object.Owner(riskFile(r.Job)) }

func (r *Risk) save(s *jobs.Store, reason string) error {
	r.Reason = reason
	return s.SaveLocked(riskFile(r.Job), r)
}

func (r *Risk) deny(s *jobs.Store, reason string) error {
	return errors.Join(jobs.ErrRisk, r.save(s, reason))
}

func risks(s *jobs.Store) ([]Risk, error) {
	files, e := fs.ReadDir(s.Root.FS(), "policy/risks")
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	var list []Risk
	for _, f := range files {
		if !strings.HasPrefix(f.Name(), "job-") || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		r, e := RiskState(s, strings.TrimSuffix(f.Name(), ".json"))
		if e != nil {
			return nil, e
		}
		list = append(list, r)
	}
	return list, nil
}

// retired lists unapproved risks that nobody can approve any more: their job
// ended before it ran, or a later review replaced it. They keep their records
// and stay closed themselves, but do not hold back other work on the step.
func retired(s *jobs.Store, list []Risk) (map[string]bool, error) {
	out := map[string]bool{}
	for _, r := range list {
		if r.Approved {
			continue
		}
		j, e := s.Get(r.Job)
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
		if e == nil && j.NeverRan() {
			out[r.Job] = true
		}
		if r.ReviewOf == "" {
			continue
		}
		if i := slices.IndexFunc(list, func(p Risk) bool { return p.Job == r.ReviewOf }); i >= 0 && (list[i].Status == Invalid || jobs.ID(list[i].Review.RequestID) != r.Job) {
			out[r.Job] = true
		}
	}
	return out, nil
}

// paused reports whether the gate recorded a reason to park this job.
func paused(s *jobs.Store, j *jobs.Job) (bool, error) {
	r, e := RiskState(s, j.ID)
	if e == nil {
		return !r.Approved, nil
	}
	if !errors.Is(e, os.ErrNotExist) {
		return false, e
	}
	return undecided(s, j.ID)
}

// undecided reports a job that waited for others and was never judged itself.
func undecided(s *jobs.Store, id string) (bool, error) {
	var w Waiting
	e := load(s, waitFile(id), &w)
	if errors.Is(e, os.ErrNotExist) {
		return false, nil
	}
	return e == nil && !w.Cleared, e
}

// checkpoint identifies the immutable request that a review covers.
func checkpoint(j *jobs.Job) string {
	if j.Kind == "tool_call" {
		return j.ArgumentsSHA256
	}
	if j.Kind == "yuki" && j.Yuki != nil {
		return j.Yuki.PayloadHash
	}
	for _, x := range []string{j.ContentSHA256, j.InstructionSHA256, j.ContextSHA256} {
		if x != "" {
			return x
		}
	}
	return ""
}

// Snapshot reads again what an approval compares with the risk record: the
// checkpoint of the job and the inputs that it would use now.
func Snapshot(s *jobs.Store) func(*jobs.Job) (string, string, error) {
	return func(j *jobs.Job) (string, string, error) {
		if s.ResourceObject == nil {
			return "", "", jobs.ErrUnverified
		}
		raw, e := s.ResourceObject(j)
		var o Object
		if e == nil {
			e = json.Unmarshal(raw, &o)
		}
		return checkpoint(j), o.BaseRunSHA256, e
	}
}
func waitFile(id string) string { return "policy/waiting/" + id + ".json" }
func gate(s *jobs.Store, j *jobs.Job, p Policy, o Object, approving bool) error {
	list, e := risks(s)
	if e != nil {
		return e
	}
	if len(list) == 0 && len(p.Risks) == 0 {
		return nil
	}
	closed, e := retired(s, list)
	if e != nil {
		return e
	}
	seen := map[string]bool{}
	origins := map[string]bool{}
	var unfinished []string
	var walk func(*jobs.Job) error
	walk = func(x *jobs.Job) error {
		if seen[x.ID] {
			return nil
		}
		seen[x.ID] = true
		origins[x.OriginStep] = true
		var w Waiting
		if e := load(s, waitFile(x.ID), &w); e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
		w.Upstream = slices.DeleteFunc(w.Upstream, func(id string) bool { return closed[id] })
		for _, id := range append(w.Upstream, x.Parent, x.Continues) {
			if id == "" {
				continue
			}
			prior, e := s.Get(id)
			if e != nil {
				return e
			}
			// A parked ancestor has not been judged on its own yet. It may
			// still need a review, whatever its upstream risks now say.
			// Ending it early does not make that judgment.
			open := prior.Exec == "registered" && prior.Waiting == "paused"
			if prior.NeverRan() && !slices.ContainsFunc(list, func(r Risk) bool { return r.Job == id }) {
				if open, e = undecided(s, id); e != nil {
					return e
				}
			}
			if open && !slices.Contains(unfinished, id) {
				unfinished = append(unfinished, id)
			}
			if e = walk(prior); e != nil {
				return e
			}
		}
		return nil
	}
	if e = walk(j); e != nil {
		return e
	}
	var w Waiting
	var of string
	var own *Risk
	for _, r := range list {
		if r.Job == j.ID {
			own = &r
			continue
		}
		if r.Review.RequestID != "" && same(r.Review, j.Binding) {
			of = r.Job
		}
		if !r.Approved && (seen[r.Job] || !closed[r.Job] && (origins[r.Origin] || slices.ContainsFunc(r.Dependencies, func(x string) bool { return origins[x] || seen[x] }))) {
			w.Upstream = append(w.Upstream, r.Job)
		}
	}
	for _, id := range unfinished {
		if !slices.Contains(w.Upstream, id) {
			w.Upstream = append(w.Upstream, id)
		}
	}
	if len(w.Upstream) > 0 {
		j.Note = "风险暂停 " + strings.Join(w.Upstream, ",")
		if e = s.SaveLocked(waitFile(j.ID), w); e != nil {
			return e
		}
		return fmt.Errorf("%w: %s", jobs.ErrRisk, j.Note)
	}
	if own != nil {
		if own.Approved || approving {
			return nil
		}
		return jobs.ErrRisk
	}
	action := Action(j, o.Excerpt)
	if !slices.Contains(p.Risks, action) {
		// Recovery must not park this job again for a wait that is over.
		var w Waiting
		e = load(s, waitFile(j.ID), &w)
		if errors.Is(e, os.ErrNotExist) || e == nil && w.Cleared {
			return nil
		}
		if e != nil {
			return e
		}
		w.Cleared = true
		return s.SaveLocked(waitFile(j.ID), w)
	}
	r := Risk{Status: NotRequested, ReviewOf: of, Job: j.ID, Author: j.Executor, Origin: j.OriginStep, Object: o, Action: action, Plan: action, Alternative: "停止该步骤，改由研究者核验", Evidence: "策略标记不可逆风险", Checkpoint: checkpoint(j), Inputs: o.BaseRunSHA256}
	j.Note = "风险暂停 " + r.Job
	if of != "" {
		return r.deny(s, "等待研究者批准複核 "+of)
	}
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
	if s.ValidateIdentity == nil || s.ValidateIdentity(r.Author) != nil || s.ValidateIdentity(peer) != nil {
		return r.deny(s, "身份測量不符")
	}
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

func Resume(s *jobs.Store, id string, c Checks, approved bool, reason string) (*jobs.Job, error) {
	return s.ContinueRisk(id, approval(s, c, approved, reason))
}
func ResumeExternal(s *jobs.Store, id string, c Checks, approved bool, reason string, run func(*jobs.Job) error) (*jobs.Job, error) {
	return s.ContinueRiskExternal(id, approval(s, c, approved, reason), run)
}
func invalidate(s *jobs.Store, r Risk, why string) error {
	if r.ReviewOf != "" {
		parent, e := RiskState(s, r.ReviewOf)
		if e != nil {
			return e
		}
		if jobs.ID(parent.Review.RequestID) == r.Job {
			parent.Status = Invalid
			if e = parent.save(s, why); e != nil {
				return e
			}
		}
	}
	return r.deny(s, why)
}
func approval(s *jobs.Store, c Checks, approved bool, reason string) func(*jobs.Job) error {
	return func(j *jobs.Job) error {
		if s.ResourceObject == nil || s.ValidateIdentity == nil {
			return jobs.ErrUnverified
		}
		raw, e := s.ResourceObject(j)
		var o Object
		if e != nil || json.Unmarshal(raw, &o) != nil {
			return jobs.ErrUnverified
		}
		study, e := o.Owner("工作 " + j.ID)
		if e != nil {
			return e
		}
		p, e := Current(s, study)
		if e != nil {
			return e
		}
		// Re-evaluate the entire dependency graph before recording approval.
		// The researcher may have expanded another risk after this review.
		if e = gate(s, j, p, o, true); e != nil {
			return e
		}
		r, e := RiskState(s, j.ID)
		if errors.Is(e, os.ErrNotExist) {
			return s.Check(j)
		}
		if e != nil {
			return e
		}
		if _, e = r.study(); e != nil {
			return e
		}
		original, _ := json.Marshal(r.Object)
		if string(original) != string(raw) || r.Author != j.Executor || r.Action != Action(j, o.Excerpt) {
			return r.deny(s, "資源或輸入改變")
		}
		if s.ValidateIdentity(j.Executor) != nil {
			return invalidate(s, r, "執行身份失效")
		}
		if r.ReviewOf == "" {
			if e = r.refresh(s); e != nil {
				return e
			}
			if r.Status != Reviewed {
				return jobs.ErrRisk
			}
			if e = r.validate(s, p, r.Review.Executor, c.Identify); e != nil {
				r.Status = Invalid
				return r.deny(s, r.Reason)
			}
			var v ReviewResult
			if load(s, reviewFile(r), &v) != nil || !r.matches(v) {
				return r.deny(s, "缺複核結果")
			}
			if v.Conclusion != Agree && !c.DissentSeen && !r.DissentSeen {
				return r.deny(s, "需確認已看過不同意見")
			}
		} else {
			parent, err := RiskState(s, r.ReviewOf)
			if err != nil || parent.Status == Invalid || !same(parent.Review, j.Binding) {
				return r.deny(s, "複核已失效")
			}
			if !approved && r.Approval == "" {
				return invalidate(s, r, "研究者拒絕複核")
			}
		}
		grant, e := p.Authorize(j, o, "resume_after_risk")
		if e != nil {
			return invalidate(s, r, "缺 resume_after_risk 授予")
		}
		list, e := risks(s)
		if e != nil {
			return e
		}
		used, unsure := 0, []error{}
		for _, x := range list {
			if x.Job == j.ID || !x.Approved || x.GrantID != grant.Grant || x.Object.Study != o.Study {
				continue
			}
			if _, e := x.study(); e != nil {
				unsure = append(unsure, e)
			} else if x.Object.Synthetic == o.Synthetic {
				used++
			}
		}
		if limit := grant.Limits.Count; limit > 0 && used+len(unsure) >= limit {
			if used < limit {
				return unsure[0]
			}
			return r.deny(s, "恢復授予次數不足")
		}
		if c.Snapshot == nil {
			return r.deny(s, "缺检查点")
		}
		cp, inputs, e := c.Snapshot(j)
		if e != nil || cp == "" || inputs == "" || cp != r.Checkpoint || cp != checkpoint(j) || inputs != r.Inputs {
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
		req, e := p.Authorize(j, o, r.Action)
		if e != nil {
			return invalidate(s, r, "原授予失效")
		}
		if r.Approval == "" && (!approved || strings.TrimSpace(reason) == "") {
			return r.deny(s, "需要研究者批准和理由")
		}
		if r.Approval != "" && approved && reason != r.Approval {
			return jobs.ErrConflict // approved before, for a reason that stands
		}
		_, e = budget.Check(s, j, req)
		if e != nil && !errors.Is(e, jobs.ErrBudget) {
			return r.deny(s, "剩余额度不足")
		}
		if r.Approval == "" {
			r.Approval = reason
			r.DissentSeen = c.DissentSeen
		}
		if e != nil {
			return errors.Join(e, r.save(s, "待費用確認"))
		}
		r.Approved = true
		r.GrantID = grant.Grant
		j.Note = r.Approval
		if e = r.save(s, r.Approval); e != nil {
			return e
		}
		if r.ReviewOf != "" {
			parent, e := RiskState(s, r.ReviewOf)
			if e != nil {
				return e
			}
			parent.Status = Reviewing
			return parent.save(s, "複核中")
		}
		return nil
	}
}
