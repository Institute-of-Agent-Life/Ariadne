package policy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func requireOK(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func TestAutonomyMatrix(t *testing.T) {
	for i, level := range []string{"suggest", "branch", "simulate", "trial", "explore"} {
		for action, min := range map[string]int{"read_summary": 0, "read_excerpt": 0, "model_call": 0, "propose": 1, "assist_code": 1, "preview": 2, "run_derived": 3, "background": 4, "yuki_delegate": 4, "resume_after_risk": 0, "unlisted": 5} {
			t.Run(level+"/"+action, func(t *testing.T) {
				if Allows(level, action) != (i >= min) {
					t.Fatal("wrong ceiling")
				}
			})
		}
	}
}

func flowStore(t *testing.T, dir string) *jobs.Store {
	r, e := os.OpenRoot(dir)
	requireOK(t, e)
	t.Cleanup(func() { r.Close() })
	s := &jobs.Store{Root: r}
	Attach(s, func(*jobs.Job) (Object, error) { return flowObject(), nil })
	return s
}

func flowObject() Object {
	return Object{Study: "study", Synthetic: jobs.Synthetic, BaseRunSHA256: "inputs", WallSeconds: 60, Excerpt: true}
}

func flowChecks(s *jobs.Store) Checks {
	return Checks{Identify: func(fp string) (Executor, error) { return Remeasure(s, fp, nil) }, Volumes: func(*jobs.Job) error { return nil }, Snapshot: func(j *jobs.Job) (string, string, error) {
		if j.Kind == "model_turn" {
			return j.ContextSHA256, "inputs", nil
		}
		return "cp", "inputs", nil
	}}
}

func setupFlow(t *testing.T, kind string) (*jobs.Store, jobs.Binding, string) {
	s := flowStore(t, t.TempDir())
	a := testIdentity(t, s, Executor{Model: Model{Vendor: "one", Name: "a"}}).Fingerprint()
	b := testIdentity(t, s, Executor{Model: Model{Vendor: "two", Name: "b"}}).Fingerprint()
	p := Policy{Study: "study", Synthetic: jobs.Synthetic, Risks: []string{"assist_code"}, Channels: map[string]Channel{"a": {a, "trial", "summary"}, "b": {b, "trial", "summary"}}}
	if kind == "review-risk" || kind == "review-reject" || kind == "missing-grant" {
		p.Risks = append(p.Risks, "model_call")
	}
	if kind == "budget" {
		p.Risks = nil
	}
	for id, act := range map[string]string{"do": "assist_code", "call": "model_call", "back": "resume_after_risk", "review": "model_call", "approve": "resume_after_risk"} {
		if id == "approve" && kind == "missing-grant" {
			continue
		}
		grant := Grant{ID: id, Action: act, Fingerprint: a, Object: flowObject(), ExpiresAt: time.Now().Add(time.Hour)}
		if id == "review" || id == "approve" {
			grant.Fingerprint = b
		}
		if id == "back" && kind == "count" {
			grant.Limits.Count = 1
		}
		p.Grants = append(p.Grants, grant)
	}
	requireOK(t, Publish(s, p, true, 0))
	prices := map[string]int64{"a/model_call": 0, "b/model_call": 0, "a/assist_code": 6}
	if kind == "budget" || strings.Contains(kind, "first") {
		delete(prices, "a/assist_code")
	}
	requireOK(t, budget.Publish(s, budget.Config{Prices: prices}, true, 0))
	requireOK(t, s.Locked(func() error {
		return s.Task(jobs.Task{ID: "task", Study: "study", Synthetic: jobs.Synthetic, Channel: "a"})
	}))
	return s, jobs.Binding{Kind: "assist", TaskID: "task", RequestID: "act", StepKey: "act", OriginStep: "review-forged", GrantIDs: []string{"do", "back"}, Executor: a, PolicyVersion: 1, InstructionSHA256: "cp", CopySHA256: "inputs"}, b
}

func flowRun(s *jobs.Store, count *int) func(*jobs.Job) error {
	return func(j *jobs.Job) error {
		*count++
		if e := s.Accept(j.ID, "accepted"); e != nil {
			return e
		}
		if e := s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"}); e != nil {
			return e
		}
		return s.Settle(j.ID, "accepted", 0)
	}
}

func flowFiles(t *testing.T, s *jobs.Store) map[string]string {
	m := map[string]string{}
	requireOK(t, fs.WalkDir(s.Root.FS(), ".", func(path string, d fs.DirEntry, e error) error {
		if e != nil || d.IsDir() {
			return e
		}
		b, e := s.Root.ReadFile(path)
		m[path] = string(b)
		return e
	}))
	return m
}

func TestFlowChild(t *testing.T) {
	dir := os.Getenv("FLOW_DIR")
	if dir == "" {
		return
	}
	s := flowStore(t, dir)
	id := os.Getenv("FLOW_ID")
	count := 0
	if os.Getenv("FLOW_MODE") == "die" {
		_, e := s.ContinueExternal(id, func(j *jobs.Job) error {
			requireOK(t, s.CreateLocked("delivery.json", j.ID))
			requireOK(t, syscall.Kill(os.Getpid(), syscall.SIGKILL))
			// Keep a timer live until SIGKILL arrives. A bare select can
			// trigger Go's deadlock detector before the kernel delivers it.
			<-time.After(10 * time.Second)
			return errors.New("SIGKILL did not terminate child")
		})
		t.Fatal("did not enter callback", e)
	}
	if os.Getenv("FLOW_MODE") == "replay" {
		requireOK(t, s.Recover())
		j, e := s.Get(id)
		requireOK(t, e)
		got, e := s.ExecuteExternal(j.Binding, flowRun(s, &count))
		requireOK(t, e)
		if count != 0 || got.Exec != "intent" {
			t.Fatal(count, got.Exec)
		}
		return
	}
	_, e := ResumeExternal(s, id, flowChecks(s), true, "ok", flowRun(s, &count))
	if errors.Is(e, jobs.ErrRisk) && count == 0 {
		os.Exit(19)
	}
	requireOK(t, e)
	if count != 1 {
		t.Fatal(count)
	}
}

func flowChild(s *jobs.Store, id, mode string) *exec.Cmd {
	c := exec.Command(os.Args[0], "-test.run=^TestFlowChild$")
	c.Env = append(os.Environ(), "FLOW_DIR="+s.Root.Name(), "FLOW_ID="+id, "FLOW_MODE="+mode)
	return c
}

func TestReviewFlow(t *testing.T) {
	for _, kind := range []string{"review-bound", "replace", "resolved", "projection", "missing-result", "review-risk", "review-reject", "missing-grant", "disagree", "unsure", "budget", "fee-first", "risk-first", "lease", "dependencies", "count"} {
		t.Run(kind, func(t *testing.T) {
			s, b, peer := setupFlow(t, kind)
			var calls, reviews int
			j, e := s.ExecuteExternal(b, flowRun(s, &calls))
			requireOK(t, e)
			check := flowChecks(s)
			if j.Waiting == "" || calls != 0 {
				t.Fatal("early dispatch")
			}
			before := flowFiles(t, s)
			if kind == "budget" {
				_, e = s.Continue(j.ID)
			} else {
				_, e = Resume(s, j.ID, check, true, "ok")
			}
			if !errors.Is(e, jobs.ErrConflict) || !reflect.DeepEqual(before, flowFiles(t, s)) {
				t.Fatal("callback-free continuation changed files")
			}
			review := func(bind jobs.Binding) (*jobs.Job, error) { return s.ExecuteExternal(bind, flowRun(s, &reviews)) }
			var deps []*jobs.Job
			if kind == "dependencies" {
				requireOK(t, Expand(s, j.ID, []string{"manual"}))
				for _, name := range []string{"child", "grand", "manual", "independent"} {
					x := b
					x.Kind = "model_turn"
					x.ContextID = "ctx"
					x.ContextSHA256 = "digest"
					x.GrantIDs = []string{"call"}
					x.RequestID = name
					x.OriginStep = name
					x.StepKey = name
					if name == "child" {
						x.Parent = j.ID
					}
					if name == "grand" {
						x.Parent = deps[0].ID
					}
					d, e := s.ExecuteExternal(x, flowRun(s, &calls))
					requireOK(t, e)
					if name == "independent" {
						if d.Outcome != "succeeded" || calls != 1 {
							t.Fatal("unrelated blocked")
						}
						calls = 0
						continue
					}
					if d.Waiting != "paused" {
						t.Fatal(name, d.Waiting)
					}
					if _, e = ResumeExternal(s, d.ID, check, true, "ok", flowRun(s, &calls)); e == nil || !strings.Contains(e.Error(), j.ID) {
						t.Fatal(name, e)
					}
					deps = append(deps, d)
				}
			}
			if kind != "budget" {
				var fixed string
				if kind == "review-bound" || kind == "resolved" || kind == "projection" {
					s.Fault = func(stage string) error {
						if stage == "review-bound" {
							return jobs.ErrUnverified
						}
						return nil
					}
					if Review(s, j.ID, peer, check.Identify, review) == nil {
						t.Fatal("boundary missed")
					}
					r, e := RiskState(s, j.ID)
					requireOK(t, e)
					fixed = r.Review.RequestID
					if r.Status != Ready || r.ReviewOf != "" || fixed == "" {
						t.Fatal(r.Status)
					}
					s = flowStore(t, s.Root.Name())
					check = flowChecks(s)
					if kind != "review-bound" {
						x, e := s.Dispatch(r.Review)
						requireOK(t, e)
						if kind == "resolved" {
							requireOK(t, s.Lost(x.ID))
							requireOK(t, s.Resolve(x.ID, jobs.Resolution{AcceptRisk: true, Outcome: "succeeded", Reason: "test"}))
						} else {
							x.Exec = "exited"
							x.Outcome = "succeeded"
							x.Accepted = "fake"
							x.Receipt = &jobs.Receipt{JobID: x.ID, Outcome: "succeeded"}
							requireOK(t, s.SaveLocked("jobs/"+x.ID+"/job.json", x))
						}
						if _, e = ResumeExternal(s, j.ID, check, true, "ok", flowRun(s, &calls)); e == nil || calls != 0 {
							t.Fatal("false evidence")
						}
						r, e = RiskState(s, j.ID)
						requireOK(t, e)
						if r.Status != Invalid || r.Reason == "" {
							t.Fatal(r.Status)
						}
						fixed = ""
					}
				}
				requireOK(t, Review(s, j.ID, peer, check.Identify, review))
				r, e := RiskState(s, j.ID)
				requireOK(t, e)
				if r.ReviewOf != "" || fixed != "" && r.Review.RequestID != fixed || r.Object.WallSeconds != 60 || !r.Object.Excerpt {
					t.Fatal("lost binding")
				}
				rid := jobs.ID(r.Review.RequestID)
				if kind == "review-risk" || kind == "review-reject" || kind == "missing-grant" {
					child, e := RiskState(s, rid)
					requireOK(t, e)
					if r.Status != AwaitingApproval || child.ReviewOf != j.ID || reviews != 0 || calls != 0 {
						t.Fatal(r.Status, reviews)
					}
					if !errors.Is(Review(s, rid, peer, check.Identify, review), jobs.ErrConflict) {
						t.Fatal("recursive review")
					}
					_, e = ResumeExternal(s, rid, check, kind != "review-reject", "approve review", flowRun(s, &reviews))
					if kind != "review-risk" {
						if e == nil || reviews != 0 {
							t.Fatal("unauthorized review")
						}
						r, e = RiskState(s, j.ID)
						requireOK(t, e)
						if r.Status != Invalid {
							t.Fatal(r.Status)
						}
						return
					}
					requireOK(t, e)
					all, e := risks(s)
					requireOK(t, e)
					if len(all) != 2 {
						t.Fatal(len(all))
					}
				}
				if reviews != 1 {
					t.Fatal("reviews", reviews)
				}
				result := ReviewResult{RiskID: j.ID, ReviewID: rid, Reviewer: peer, Checkpoint: "cp", Inputs: "inputs", Conclusion: Agree, Reason: "checked"}
				if kind == "missing-result" {
					if _, e = ResumeExternal(s, j.ID, check, true, "ok", flowRun(s, &calls)); e == nil {
						t.Fatal("receipt alone")
					}
					for _, bad := range []string{"reason", "conclusion", "binding"} {
						t.Run(bad, func(t *testing.T) {
							v := result
							switch bad {
							case "reason":
								v.Reason = " "
							case "conclusion":
								v.Conclusion = "maybe"
							case "binding":
								v.Reviewer = b.Executor
							}
							if RecordReview(s, v) == nil {
								t.Fatal(bad)
							}
						})
					}
				}
				if kind == "disagree" || kind == "unsure" {
					result.Conclusion = Conclusion(kind)
				}
				requireOK(t, RecordReview(s, result))
				if kind == "replace" {
					x, e := recorded(s, peer)
					requireOK(t, e)
					requireOK(t, os.WriteFile(x.Tool.Path, []byte("changed"), 0700))
					if _, e = ResumeExternal(s, j.ID, check, true, "ok", flowRun(s, &calls)); e == nil {
						t.Fatal("stale identity")
					}
					other := testIdentity(t, s, Executor{Model: Model{Vendor: "another", Name: "replacement"}}).Fingerprint()
					pol, e := Current(s, refs.Study{ID: "study", Synthetic: true})
					requireOK(t, e)
					ch := pol.Channels["b"]
					ch.Fingerprint = other
					pol.Channels["b"] = ch
					for i, g := range pol.Grants {
						if g.Fingerprint == peer {
							pol.Grants[i].Fingerprint = other
						}
					}
					requireOK(t, Publish(s, pol, true, pol.Version))
					requireOK(t, Review(s, j.ID, other, check.Identify, review))
					recordAgreement(t, s, j.ID)
					next, e := RiskState(s, j.ID)
					requireOK(t, e)
					if next.Review.RequestID == r.Review.RequestID || next.Review.Executor != other || reviews != 2 {
						t.Fatal("replacement not registered")
					}
				}
				if result.Conclusion != Agree {
					if _, e = ResumeExternal(s, j.ID, check, true, "ok", flowRun(s, &calls)); e == nil {
						t.Fatal("unseen dissent")
					}
					check.DissentSeen = true
				}
			}
			if kind == "count" {
				b.RequestID = "other"
				b.StepKey = "other"
				b.OriginStep = "other"
				other, e := s.ExecuteExternal(b, flowRun(s, &calls))
				requireOK(t, e)
				requireOK(t, Review(s, other.ID, peer, check.Identify, review))
				recordAgreement(t, s, other.ID)
				cmds := []*exec.Cmd{flowChild(s, j.ID, "approve"), flowChild(s, other.ID, "approve")}
				for _, c := range cmds {
					requireOK(t, c.Start())
				}
				won := 0
				for _, c := range cmds {
					_ = c.Wait()
					switch c.ProcessState.ExitCode() {
					case 0:
						won++
					case 19:
					default:
						t.Fatal(c.ProcessState)
					}
				}
				if won != 1 {
					t.Fatal(won)
				}
				for _, id := range []string{j.ID, other.ID} {
					r, e := RiskState(s, id)
					requireOK(t, e)
					if r.Approved {
						if r.GrantID != "back" {
							t.Fatal("no debit")
						}
						if _, e = ResumeExternal(s, id, check, true, "again", flowRun(s, &calls)); !errors.Is(e, jobs.ErrConflict) {
							t.Fatal("retry")
						}
					}
				}
				return
			}
			if kind == "risk-first" {
				_, e = ResumeExternal(s, j.ID, check, true, "ok", flowRun(s, &calls))
				if !errors.Is(e, jobs.ErrBudget) {
					t.Fatal(e)
				}
				r, e := RiskState(s, j.ID)
				requireOK(t, e)
				if r.Approved || r.Approval == "" {
					t.Fatal("approval before price")
				}
			}
			if strings.Contains(kind, "first") || kind == "budget" {
				requireOK(t, budget.Confirm(s, j.ID, 6, true))
			}
			if kind == "risk-first" {
				// The reason that waits is the one that counts.
				if _, e = ResumeExternal(s, j.ID, check, true, "another reason", flowRun(s, &calls)); !errors.Is(e, jobs.ErrConflict) || calls != 0 {
					t.Fatal("reason replaced", e, calls)
				}
				if r, e := RiskState(s, j.ID); e != nil || r.Approved || r.Approval != "ok" {
					t.Fatal(r, e)
				}
			}
			hit := false
			if kind == "lease" || kind == "budget" {
				s.Fault = func(pt string) error {
					if pt == "external-delivery" {
						hit = true
						out, e := flowChild(s, j.ID, "replay").CombinedOutput()
						if e != nil {
							return fmt.Errorf("%w %s", e, out)
						}
					}
					return nil
				}
			}
			var done *jobs.Job
			if kind == "budget" {
				done, e = s.ContinueExternal(j.ID, flowRun(s, &calls))
			} else {
				done, e = ResumeExternal(s, j.ID, check, kind != "risk-first", "ok", flowRun(s, &calls))
			}
			requireOK(t, e)
			if calls != 1 || done.Accepted == "" || done.Outcome != "succeeded" || (kind == "budget" || kind == "lease") && !hit {
				t.Fatal(calls, done.Exec, hit)
			}
			for _, d := range deps {
				got, e := ResumeExternal(s, d.ID, check, false, "", flowRun(s, &calls))
				requireOK(t, e)
				if got.Outcome != "succeeded" {
					t.Fatal(got.Exec)
				}
			}
			if calls != 1+len(deps) {
				t.Fatal(calls)
			}
			raw, e := s.Root.ReadFile("jobs/" + j.ID + "/job.json")
			requireOK(t, e)
			if !json.Valid(raw) {
				t.Fatal("bad projection")
			}
		})
	}
}

// Simulate a changed price at the last durable boundary before issuance.
// The injected snapshot is written under the dispatch lock already held here.
// A review is a task in the study of the job that it looks at. If the task of
// that job does not say which study this is, and nothing else does, no review of it
// can start.
func TestReviewTask(t *testing.T) {
	for how, want := range map[string]jobs.StudyKind{`"synthetic":true,`: jobs.Synthetic, `"synthetic":false,`: jobs.Real, "": jobs.Unsaid, "its base run says": jobs.Synthetic} {
		s, b, peer := setupFlow(t, "review-task")
		said := how
		if how == "its base run says" {
			said = ""
			s.Identify = func(t jobs.Task) jobs.Task { t.Synthetic = jobs.Synthetic; return t }
		}
		raw, e := s.Root.ReadFile("tasks/task/task.json")
		requireOK(t, e)
		requireOK(t, s.Root.WriteFile("tasks/task/task.json", []byte(strings.Replace(string(raw), `"synthetic":true,`, said, 1)), 0600))
		if want == jobs.Real { // the policy and the object are those of the real study then
			p, e := Current(s, practice)
			requireOK(t, e)
			p.Synthetic = jobs.Real
			for i := range p.Grants {
				p.Grants[i].Object.Synthetic = jobs.Real
			}
			requireOK(t, Publish(s, p, true, 0))
			o := flowObject()
			o.Synthetic = jobs.Real
			Attach(s, func(*jobs.Job) (Object, error) { return o, nil })
		}
		calls, reviews := 0, 0
		j, e := s.ExecuteExternal(b, flowRun(s, &calls))
		requireOK(t, e)
		e = Review(s, j.ID, peer, flowChecks(s).Identify, func(bind jobs.Binding) (*jobs.Job, error) {
			var of jobs.Task
			requireOK(t, load(s, "tasks/"+bind.TaskID+"/task.json", &of))
			if of.Study != "study" || of.Synthetic != want {
				t.Errorf("%s: %+v", how, of)
			}
			return s.ExecuteExternal(bind, flowRun(s, &reviews))
		})
		if want == jobs.Unsaid {
			if !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), "任务 task ") || reviews != 0 {
				t.Error(e, reviews)
			}
		} else if e != nil || reviews != 1 {
			t.Error(how, e, reviews)
		}
	}
}

func TestPreIssuePrice(t *testing.T) {
	for _, kind := range []string{"raised", "removed", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			s, b, _ := setupFlow(t, "budget")
			v, e := budget.Current(s)
			requireOK(t, e)
			v.Prices["a/assist_code"] = 6
			requireOK(t, budget.Publish(s, v, true, 1))
			calls := 0
			s.Fault = func(pt string) error {
				if pt != "cost-reserved" {
					return nil
				}
				v.Version = 3
				v.Prices["a/assist_code"] = 11
				if kind == "removed" {
					delete(v.Prices, "a/assist_code")
				}
				return s.SaveLocked("budget/v3.json", v)
			}
			j, e := s.ExecuteExternal(b, flowRun(s, &calls))
			requireOK(t, e)
			if j.Waiting != "budget_confirm" || calls != 0 {
				t.Fatal(j.Exec, j.Waiting, calls)
			}
			if _, e = s.Root.Stat("jobs/" + j.ID + "/grant.json"); !errors.Is(e, os.ErrNotExist) {
				t.Fatal(e)
			}
			s.Fault = nil
			if kind == "cancel" {
				s.Fault = func(pt string) error {
					if pt == "commitment-released" {
						return jobs.ErrUnverified
					}
					return nil
				}
				if e = s.Resolve(j.ID, jobs.Resolution{Outcome: "abandoned", Reason: "withdrawn"}); !errors.Is(e, jobs.ErrUnverified) {
					t.Fatal(e)
				}
				s = flowStore(t, s.Root.Name())
				for range 2 {
					requireOK(t, s.Recover())
				}
				got, e := s.Get(j.ID)
				requireOK(t, e)
				st, e := budget.Status(s, refs.Study{ID: "study", Synthetic: true}, "a")
				requireOK(t, e)
				if got.Exec != "abandoned" || st.Count != 0 || got.Resolution == nil || got.Resolution.Reason != "withdrawn" || calls != 0 {
					t.Fatal(got.Exec, st.Count, calls)
				}
				return
			}
			for _, n := range []int64{6, 11} {
				requireOK(t, budget.Confirm(s, j.ID, n, true))
				if _, e = s.Root.Stat(fmt.Sprintf("budget/confirmations/%s/%d.json", j.ID, n)); e != nil {
					t.Fatal(e)
				}
			}
			done, e := s.ContinueExternal(j.ID, flowRun(s, &calls))
			requireOK(t, e)
			var c budget.Commitment
			requireOK(t, load(s, "jobs/"+j.ID+"/commitment.json", &c))
			if c.Amount != 11 || c.State != budget.Settled || done.Outcome != "succeeded" || calls != 1 {
				t.Fatal(c.Amount, c.State, done.Outcome, calls)
			}
		})
	}
}

func TestDeliveryDeath(t *testing.T) {
	s, b, _ := setupFlow(t, "budget")
	calls := 0
	j, e := s.ExecuteExternal(b, flowRun(s, &calls))
	requireOK(t, e)
	requireOK(t, budget.Confirm(s, j.ID, 6, true))
	c := flowChild(s, j.ID, "die")
	if err := c.Run(); err == nil || c.ProcessState == nil || c.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatal("missing callback interruption", err)
	}
	for range 2 {
		requireOK(t, s.Recover())
		got, e := s.ExecuteExternal(b, flowRun(s, &calls))
		requireOK(t, e)
		var sent string
		requireOK(t, load(s, "delivery.json", &sent))
		if sent != j.ID || got.Exec != "unverified" || calls != 0 {
			t.Fatal(sent, got.Exec, calls)
		}
	}
}

// A manually expanded risk can reach a paused job through its parent
// even after that job has obtained its own review.
func TestExpandedAfterReview(t *testing.T) {
	s, b, peer := setupFlow(t, "dependencies")
	c := flowChecks(s)
	n, checks := 0, 0
	issue := func(x jobs.Binding) *jobs.Job {
		j, e := s.ExecuteExternal(x, flowRun(s, &n))
		requireOK(t, e)
		requireOK(t, Review(s, j.ID, peer, c.Identify, func(b jobs.Binding) (*jobs.Job, error) { return s.ExecuteExternal(b, flowRun(s, &checks)) }))
		recordAgreement(t, s, j.ID)
		return j
	}
	one := issue(b)
	parent := b
	parent.RequestID, parent.StepKey, parent.OriginStep = "p", "p", "p"
	parent.Kind = "model_turn"
	parent.GrantIDs = []string{"call"}
	parent.ContextID, parent.ContextSHA256 = "ctx", "digest"
	p, e := s.ExecuteExternal(parent, flowRun(s, &n))
	requireOK(t, e)
	b.Parent = p.ID
	b.RequestID, b.StepKey, b.OriginStep = "other", "other", "other"
	two := issue(b)
	requireOK(t, Expand(s, one.ID, []string{p.ID}))
	_, e = ResumeExternal(s, two.ID, c, true, "ok", flowRun(s, &n))
	r, err := RiskState(s, two.ID)
	requireOK(t, err)
	if !errors.Is(e, jobs.ErrRisk) || r.Approved || n != 1 {
		t.Fatal("upstream risk", e, r.Approved, n)
	}
	for _, j := range []*jobs.Job{one, two} {
		_, e = ResumeExternal(s, j.ID, c, true, "ok", flowRun(s, &n))
		requireOK(t, e)
	}
	if n != 3 || checks != 2 {
		t.Fatal(n, checks)
	}
}
