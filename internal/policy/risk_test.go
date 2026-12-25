package policy

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func TestRiskResume(t *testing.T) {
	dir := t.TempDir()
	if e := os.CopyFS(dir+"/agents", os.DirFS("../../examples/p04-agents")); e != nil {
		t.Fatal(e)
	}
	read := func(name string) Executor {
		var v struct{ Executor Executor }
		b, e := os.ReadFile(dir + "/agents/reviewers/" + name + ".json")
		if e != nil || json.Unmarshal(b, &v) != nil {
			t.Fatal(e)
		}
		return v.Executor
	}
	for _, kind := range []string{"same", "unknown", "absent", "binding", "changed", "checkpoint", "inputs", "volume", "offline", "live", "quota", "approval", "reason", "success"} {
		t.Run(kind, func(t *testing.T) {
			must := func(e error) {
				t.Helper()
				if e != nil {
					t.Fatal(e)
				}
			}
			r, e := os.OpenRoot(t.TempDir())
			must(e)
			defer r.Close()
			s := &jobs.Store{Root: r}
			author, peer := read("a"), read("b")
			if kind == "same" {
				peer = read("same_model")
			}
			if kind == "unknown" {
				peer.Model.Name = "unknown"
			}
			author = testIdentity(t, s, author)
			peer = testIdentity(t, s, peer)
			a, b := author.Fingerprint(), peer.Fingerprint()
			obj := Object{Study: "study", Synthetic: jobs.Synthetic, BaseRunSHA256: "inputs"}
			probe := func(id string) (Executor, error) {
				if id == a {
					return author, nil
				}
				return peer, nil
			}
			grant := func(id, fp, action string) Grant {
				return Grant{ID: id, Fingerprint: fp, Action: action, Object: obj, ExpiresAt: time.Now().Add(time.Hour)}
			}
			p := Policy{Study: "study", Synthetic: jobs.Synthetic, Risks: []string{"assist_code"}, Channels: map[string]Channel{"author": {a, "trial", "summary"}, "peer": {b, "trial", "summary"}}, Grants: []Grant{grant("make", a, "assist_code"), grant("resume", a, "resume_after_risk"), grant("review", b, "model_call")}}
			if kind == "absent" {
				delete(p.Channels, "peer")
			}
			Attach(s, func(*jobs.Job) (Object, error) { return obj, nil })
			must(Publish(s, p, true, 0))
			prices := budget.Config{Prices: map[string]int64{"author/assist_code": 4, "peer/model_call": 0}}
			must(budget.Publish(s, prices, true, 0))
			must(s.Locked(func() error {
				return s.Task(jobs.Task{ID: "task", Study: "study", Synthetic: jobs.Synthetic, Channel: "author"})
			}))
			request := jobs.Binding{Kind: "assist", RequestID: "a", TaskID: "task", Executor: a, PolicyVersion: 1, GrantIDs: []string{"make", "resume"}, OriginStep: "step", StepKey: "step", InstructionSHA256: "checkpoint", CopySHA256: "inputs"}
			j, e := s.Dispatch(request)
			must(e)
			if j.Waiting != "paused" {
				t.Fatalf("risk launched exec=%s", j.Exec)
			}
			must(Expand(s, j.ID, []string{"child"}))
			infoBefore, e := RiskState(s, j.ID)
			must(e)
			if infoBefore.Evidence == "" || infoBefore.Alternative == "" || infoBefore.Plan == "" {
				t.Fatal("missing evidence")
			}
			must(Publish(s, p, true, 1))
			if state, e := s.Get(j.ID); e != nil || state.Waiting != "paused" {
				t.Fatal("unchanged policy revoked paused job", e)
			}
			dep := request
			dep.RequestID = "child"
			dep.OriginStep = "child"
			dep.StepKey = "child"
			d, e := s.Dispatch(dep)
			must(e)
			if d.Waiting != "paused" {
				t.Fatal("dependency released")
			}
			calls := 0
			review := func(bind jobs.Binding) (*jobs.Job, error) {
				calls++
				if kind == "binding" {
					bind.Args = nil
				}
				return s.ExecuteExternal(bind, func(x *jobs.Job) error {
					if e := s.Accept(x.ID, "synthetic"); e != nil {
						return e
					}
					if e := s.FinishExternal(x.ID, jobs.Receipt{Outcome: "succeeded"}); e != nil {
						return e
					}
					return s.Settle(x.ID, "synthetic", 0)
				})
			}
			err := Review(s, j.ID, b, probe, review)
			if kind == "same" || kind == "unknown" || kind == "absent" || kind == "binding" {
				if err == nil {
					t.Fatal("invalid review accepted", kind)
				}
			} else {
				must(err)
				recordAgreement(t, s, j.ID)
			}
			check := Checks{Identify: probe, Snapshot: func(*jobs.Job) (string, string, error) { return "checkpoint", "inputs", nil }, Volumes: func(*jobs.Job) error { return nil }, Idle: func(*jobs.Job) bool { return true }}
			switch kind {
			case "changed":
				peer.Model.Version += "new"
			case "checkpoint", "inputs":
				check.Snapshot = func(*jobs.Job) (string, string, error) {
					if kind == "inputs" {
						return "checkpoint", "other", nil
					}
					return "other", "inputs", nil
				}
			case "volume", "offline":
				check.Volumes = func(*jobs.Job) error { return jobs.ErrUnverified }
			case "live":
				check.Idle = func(*jobs.Job) bool { return false }
			case "quota":
				prices.Studies = map[string]budget.Limits{"study@synthetic": {Cost: 2}}
				must(budget.Publish(s, prices, true, 1))
			}
			reason := "approved"
			if kind == "reason" {
				reason = " "
			}
			runs := 0
			run := func(x *jobs.Job) error {
				if x.Exec != "intent" {
					t.Fatal(x.Exec)
				}
				runs++
				must(s.Accept(x.ID, "ok"))
				must(s.FinishExternal(x.ID, jobs.Receipt{Outcome: "succeeded"}))
				return s.Settle(x.ID, "ok", 4)
			}
			got, e := ResumeExternal(s, j.ID, check, kind != "approval", reason, run)
			if kind == "success" {
				must(e)
				if got.Exec != "exited" || got.Outcome != "succeeded" || runs != 1 || calls != 1 {
					t.Fatal(got, calls)
				}
				if _, e = ResumeExternal(s, d.ID, check, true, reason, run); e == nil {
					t.Fatal("child needs review")
				}
				must(Review(s, d.ID, b, probe, review))
				recordAgreement(t, s, d.ID)
				_, e = ResumeExternal(s, d.ID, check, true, reason, run)
				must(e)
				if runs != 2 {
					t.Fatal(runs)
				}
				if _, e = ResumeExternal(s, j.ID, check, true, reason, run); e == nil {
					t.Fatal("duplicate")
				}
				return
			}
			if e == nil {
				t.Fatal("resumed", kind)
			}
			state, e := s.Get(j.ID)
			must(e)
			child, e := s.Get(d.ID)
			must(e)
			info, e := RiskState(s, j.ID)
			must(e)
			if info.Reason == "" || state.Waiting != "paused" || child.Waiting != "paused" || kind == "absent" && info.Reason != "待聯調" {
				t.Fatal(state, child, info)
			}
			if _, e = r.Stat("jobs/" + j.ID + "/grant.json"); !os.IsNotExist(e) {
				t.Fatal("issued")
			}
			t.Log("paused", info.Reason)
		})
	}
}

func recordAgreement(t *testing.T, s *jobs.Store, id string) {
	t.Helper()
	r, e := RiskState(s, id)
	if e != nil {
		t.Fatal(e)
	}
	if e = RecordReview(s, ReviewResult{RiskID: id, ReviewID: jobs.ID(r.Review.RequestID), Reviewer: r.Review.Executor, Checkpoint: r.Checkpoint, Inputs: r.Inputs, Reason: "核對", Conclusion: Agree}); e != nil {
		t.Fatal(e)
	}
}
