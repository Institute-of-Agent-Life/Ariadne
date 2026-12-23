package policy

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func same(a, b jobs.Binding) bool {
	a.GrantNonceSHA256 = b.GrantNonceSHA256
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func reviewFile(r Risk) string {
	return "policy/reviews/" + r.Job + "/" + jobs.ID(r.Review.RequestID) + ".json"
}

func (r Risk) evidence(s *jobs.Store) error {
	j, e := s.Get(jobs.ID(r.Review.RequestID))
	if e != nil || !same(r.Review, j.Binding) || j.GrantNonceSHA256 == "" {
		return errors.New("複核工作綁定不符")
	}
	if j.Resolution != nil {
		return errors.New("人工解除不能代替複核")
	}
	if j.Accepted == "" {
		return errors.New("缺供應方接納")
	}
	if j.Exec != "exited" || j.Outcome != "succeeded" || j.Receipt == nil || j.Receipt.JobID != j.ID || j.Receipt.Outcome != "succeeded" {
		return errors.New("缺複核回執")
	}
	raw, e := s.Root.ReadFile("requests/" + j.RequestID + ".json")
	want, _ := json.Marshal(j.Binding)
	if e != nil || !bytes.Equal(raw, want) {
		return errors.New("複核請求不符")
	}
	events, e := s.Read(&jobs.Cursor{})
	if e != nil {
		return jobs.ErrUnverified
	}
	var state int
	for _, event := range events {
		if event.JobID != j.ID {
			continue
		}
		var v jobs.Job
		if json.Unmarshal(event.Data, &v) != nil || v.ID != j.ID || v.GrantNonceSHA256 != j.GrantNonceSHA256 || !same(v.Binding, j.Binding) || v.Resolution != nil {
			return errors.New("複核事件綁定不符")
		}
		switch event.Type {
		case "registered":
			if state != 0 || v.Exec != "registered" {
				return jobs.ErrUnverified
			}
			state++
		case "started":
			if state != 1 || v.Exec != "started" || v.Accepted != j.Accepted {
				return jobs.ErrUnverified
			}
			state++
		case "exited":
			got, _ := json.Marshal(v.Receipt)
			want, _ := json.Marshal(j.Receipt)
			if state != 2 || v.Exec != "exited" || v.Outcome != j.Outcome || v.Accepted != j.Accepted || !bytes.Equal(got, want) {
				return jobs.ErrUnverified
			}
			state++
		case "resolved":
			return jobs.ErrUnverified
		}
	}
	if state != 3 {
		return errors.New("缺複核登記、開始或結束事件")
	}
	return nil
}

// Verdict returns the review of a risk, or nothing while there is none.
func Verdict(s *jobs.Store, r Risk) *ReviewResult {
	var v ReviewResult
	if r.Status != Reviewed || load(s, reviewFile(r), &v) != nil || !r.matches(v) {
		return nil
	}
	return &v
}

func (r Risk) matches(v ReviewResult) bool {
	return v.Schema == "ariadne.review/v1" && v.RiskID == r.Job && v.ReviewID == jobs.ID(r.Review.RequestID) && v.Reviewer == r.Review.Executor && v.Checkpoint == r.Checkpoint && v.Inputs == r.Inputs &&
		(v.Conclusion == Agree || v.Conclusion == Disagree || v.Conclusion == Unsure) && strings.TrimSpace(v.Reason) != "" && !v.At.IsZero()
}

func RecordReview(s *jobs.Store, v ReviewResult) error {
	return s.Locked(func() error {
		r, e := RiskState(s, v.RiskID)
		if e != nil {
			return e
		}
		if v.Schema == "" {
			v.Schema = "ariadne.review/v1"
		}
		if v.At.IsZero() {
			v.At = time.Now().UTC()
		}
		if !r.matches(v) || r.ReviewOf != "" || r.Approved || r.Status == Invalid {
			return jobs.ErrConflict
		}
		if e = r.evidence(s); e != nil {
			return r.deny(s, e.Error())
		}
		if e = s.CreateLocked(reviewFile(r), v); errors.Is(e, os.ErrExist) {
			// The result was saved before the risk record. The same result
			// completes the pair. A different one never replaces it.
			var old ReviewResult
			if load(s, reviewFile(r), &old) == nil {
				v.At = old.At
				if v == old {
					e = nil
				}
			}
		}
		if e != nil {
			return e
		}
		r.Status = Reviewed
		return r.save(s, "等待研究者批准")
	})
}

func (r *Risk) refresh(s *jobs.Store) error {
	if r.Review.RequestID == "" || r.Status == Invalid {
		return nil
	}
	j, e := s.Get(jobs.ID(r.Review.RequestID))
	if errors.Is(e, os.ErrNotExist) && r.Status == Ready {
		return nil
	}
	if e != nil || !same(r.Review, j.Binding) || j.Resolution != nil || j.Terminal() && j.Exec != "unverified" && j.Outcome != "succeeded" {
		r.Status = Invalid
		return r.save(s, "複核綁定、結果不符或人工解除")
	}
	if j.Waiting == "paused" {
		if nested, err := RiskState(s, j.ID); r.Status == AwaitingApproval && err == nil && nested.ReviewOf == r.Job {
			study, err := r.study()
			if err != nil {
				return err
			}
			p, err := Current(s, study)
			if err != nil {
				return err
			}
			for _, action := range []string{"model_call", "resume_after_risk"} {
				if _, err = p.Authorize(j, r.Object, action); err != nil {
					r.Status = Invalid
					return r.save(s, "缺 "+action+" 授予")
				}
			}
		}
		r.Status = AwaitingApproval
		return r.save(s, string(AwaitingApproval))
	}
	r.Status = Reviewing
	if j.Exec != "exited" {
		return r.save(s, "複核中或未確認")
	}
	if e = r.evidence(s); e != nil {
		r.Status = Invalid
		return r.save(s, e.Error())
	}
	var v ReviewResult
	if load(s, reviewFile(*r), &v) != nil || !r.matches(v) {
		return r.save(s, "缺複核結果")
	}
	r.Status = Reviewed
	return r.save(s, "等待研究者批准")
}

// Asked reports whether a request asked for a review of this risk already,
// and brings the risk up to date with what came of it. That stands, so ErrRisk
// tells of a review that gave no result.
func Asked(s *jobs.Store, request, id string) (asked bool, e error) {
	e = s.Locked(func() error {
		j, e := s.Get(jobs.ID(request))
		if errors.Is(e, os.ErrNotExist) {
			return nil
		}
		asked = true
		if e != nil {
			return e
		}
		r, e := RiskState(s, id)
		if e != nil {
			return e
		}
		if j.ContextID != id {
			return jobs.ErrConflict
		}
		if r.Review.RequestID == request && !r.Approved {
			if e = r.refresh(s); e != nil {
				return e
			}
		}
		if j.Terminal() && j.Exec != "unverified" && j.Outcome != "succeeded" {
			return jobs.ErrRisk
		}
		return nil
	})
	return asked, e
}

// Review asks under an id of its own, or again under a pinned one that was
// never registered.
func Review(s *jobs.Store, id, peer string, probe Probe, run func(jobs.Binding) (*jobs.Job, error)) error {
	return ReviewAs(s, "", id, peer, probe, run)
}

// ReviewAs asks once for one request of the researcher, which names the review
// job. The file lease prevents concurrent adapters from handing off the same
// review. A process death before registration leaves the request retryable.
func ReviewAs(s *jobs.Store, request, id, peer string, probe Probe, run func(jobs.Binding) (*jobs.Job, error)) error {
	if !safe.MatchString(id) || run == nil {
		return jobs.ErrConflict
	}
	lock, e := s.Root.OpenFile("policy/risks/"+id+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return jobs.ErrConflict
	}
	// A child that is just starting shares the open file, so closing it may not
	// end the lock yet.
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	var b jobs.Binding
	e = s.Locked(func() error {
		r, e := RiskState(s, id)
		if e != nil {
			return e
		}
		if r.ReviewOf != "" || r.Approved {
			return jobs.ErrConflict
		}
		j, e := s.Get(id)
		if e != nil || j.Terminal() {
			return errors.Join(jobs.ErrConflict, e)
		}
		var of jobs.Task
		if e = load(s, "tasks/"+j.TaskID+"/task.json", &of); e != nil {
			return e
		}
		study, e := r.study()
		if e != nil {
			return e
		}
		p, e := Current(s, study)
		if e != nil {
			return e
		}
		if e = r.refresh(s); e != nil {
			return e
		}
		old, e := s.Get(jobs.ID(r.Review.RequestID))
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
		if e != nil && r.Status == Ready {
			// The pinned request was never registered. Bind another one when
			// the policy no longer covers it, or when another request asks.
			why := ""
			if _, e = p.Authorize(&jobs.Job{Binding: r.Review}, r.Object, "model_call"); e != nil {
				why = "待送複核的授予已失效"
			} else if request != "" && r.Review.RequestID != request {
				why = "待送的複核已由新請求取代"
			}
			if why != "" {
				r.Status = Invalid
				if e = r.save(s, why); e != nil {
					return e
				}
			}
		}
		if r.Status != Invalid && r.Review.RequestID != "" {
			if r.validate(s, p, r.Review.Executor, probe) != nil {
				r.Status = Invalid
				if e = r.save(s, "複核身份已失效"); e != nil {
					return e
				}
			} else if r.Status != Ready || r.Review.Executor != peer {
				return errors.Join(jobs.ErrConflict, errors.New(r.Reason))
			}
		}
		if e = r.validate(s, p, peer, probe); e != nil {
			return e
		}
		if r.Status == Ready {
			b = r.Review
		} else {
			// The review is a task in the study of the job.
			if e = of.Identified(); e != nil {
				return e
			}
			req := request
			if req == "" {
				req = "review-" + rand.Text()
			}
			args, _ := json.Marshal(map[string]string{"job": id, "author": r.Author, "reviewer": peer, "checkpoint": r.Checkpoint, "inputs": r.Inputs})
			b = jobs.Binding{RequestID: req, Kind: "model_turn", TaskID: req, StepKey: req, OriginStep: "review-" + id, ContextID: id, ContextSHA256: digest(args), Args: args, Executor: peer, PolicyVersion: p.Version}
			for _, g := range p.Grants {
				if g.Fingerprint == peer && (g.Action == "model_call" || g.Action == "resume_after_risk") {
					one := b
					one.GrantIDs = []string{g.ID}
					if _, err := p.Authorize(&jobs.Job{Binding: one}, r.Object, g.Action); err == nil {
						b.GrantIDs = append(b.GrantIDs, g.ID)
					}
				}
			}
		}
		if r.Status == Invalid {
			// An earlier approval was tied to a review which is no longer valid.
			r.Approval = ""
			r.DissentSeen = false
			// The replaced review can no longer be approved. Close it too.
			if old != nil && old.Exec == "registered" && old.Waiting != "" {
				if e = s.WithdrawLocked(old, "複核已由新請求取代"); e != nil {
					return e
				}
			}
		}
		req, e := p.Authorize(&jobs.Job{Binding: b}, r.Object, "model_call")
		if e != nil {
			return r.deny(s, "待聯調")
		}
		r.Review = b
		r.Status = Ready
		if e = r.save(s, string(Ready)); e != nil {
			return e
		}
		if e = s.Boundary("review-bound"); e != nil {
			return e
		}
		return s.Task(jobs.Task{ID: b.TaskID, Study: p.Study, Synthetic: p.Synthetic, Channel: req.Channel, By: r.Author, Goal: "複核 " + id})
	})
	if e != nil {
		return e
	}
	j, err := run(b)
	return s.Locked(func() error {
		r, e := RiskState(s, id)
		if e != nil {
			return e
		}
		if r.Review.RequestID != b.RequestID {
			return jobs.ErrConflict
		}
		if e = r.refresh(s); e != nil {
			return e
		}
		if err != nil {
			return err
		}
		if j == nil || j.ID != jobs.ID(b.RequestID) || r.Status == Invalid {
			return jobs.ErrRisk
		}
		return nil
	})
}
