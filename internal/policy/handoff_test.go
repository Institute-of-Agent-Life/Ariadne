package policy

import (
	"errors"
	"os"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// A job that ends before it was judged leaves the question open for its
// dependents, whether or not it had reached its own risk record.
func TestEndedAncestor(t *testing.T) {
	for _, when := range []string{"waiting", "recorded"} {
		for _, link := range []string{"parent", "continues"} {
			for _, how := range []string{"stop", "revoke"} {
				t.Run(when+"/"+link+"/"+how, func(t *testing.T) {
					s, b, peer := setupFlow(t, "dependencies")
					c := flowChecks(s)
					calls, reviews := 0, 0
					parent, e := s.ExecuteExternal(b, flowRun(s, &calls))
					requireOK(t, e)
					x := b
					x.RequestID, x.StepKey, x.OriginStep, x.Parent = "child", "child", "child", parent.ID
					child, e := s.ExecuteExternal(x, flowRun(s, &calls))
					requireOK(t, e)
					x.RequestID, x.StepKey = "grand", "grand"
					x.Parent = child.ID
					if link == "continues" {
						x.Parent, x.Continues = "", child.ID
					}
					x.Kind, x.ContextID, x.ContextSHA256, x.GrantIDs = "model_turn", "ctx", "digest", []string{"call"}
					grand, e := s.ExecuteExternal(x, flowRun(s, &calls))
					requireOK(t, e)
					end := func() {
						if how == "stop" {
							requireOK(t, s.Control(child.ID, "stop"))
						} else {
							requireOK(t, s.Locked(func() error {
								j, e := s.Get(child.ID)
								requireOK(t, e)
								return s.RevokeLocked(j, "withdrawn")
							}))
						}
					}
					if when == "waiting" {
						end()
					}
					requireOK(t, Review(s, parent.ID, peer, c.Identify, func(x jobs.Binding) (*jobs.Job, error) { return s.ExecuteExternal(x, flowRun(s, &reviews)) }))
					recordAgreement(t, s, parent.ID)
					_, e = ResumeExternal(s, parent.ID, c, true, "ok", flowRun(s, &calls))
					requireOK(t, e)
					if when == "recorded" {
						if _, e = ResumeExternal(s, child.ID, c, true, "ok", flowRun(s, &calls)); !errors.Is(e, jobs.ErrRisk) {
							t.Fatal(e)
						}
						end()
					}
					s = reopened(t, s)
					if got, e := s.Get(child.ID); e != nil || !got.NeverRan() {
						t.Fatal(got, e)
					}
					calls = 0
					for range 2 {
						if _, e = ResumeExternal(s, grand.ID, flowChecks(s), true, "ok", flowRun(s, &calls)); !errors.Is(e, jobs.ErrRisk) || calls != 0 {
							t.Fatal(calls, e)
						}
						s = reopened(t, s)
					}
					requireOK(t, s.Control(grand.ID, "stop"))
				})
			}
		}
	}
}

// A wait that is over must not park the job again while it holds money.
func TestInterruptedResume(t *testing.T) {
	for _, at := range []string{"cost-reserved", "after-debit", "issued"} {
		t.Run(at, func(t *testing.T) {
			s, b, _ := setupFlow(t, "dependencies")
			calls := 0
			parent, e := s.ExecuteExternal(b, flowRun(s, &calls))
			requireOK(t, e)
			x := b
			x.RequestID, x.StepKey = "turn", "turn"
			x.Kind, x.ContextID, x.ContextSHA256, x.GrantIDs = "model_turn", "ctx", "digest", []string{"call"}
			j, e := s.ExecuteExternal(x, flowRun(s, &calls))
			requireOK(t, e)
			if j.Waiting != "paused" {
				t.Fatal(j.Exec, j.Waiting)
			}
			requireOK(t, s.Control(parent.ID, "stop"))
			s.Fault = func(stage string) error {
				if stage == at {
					return os.ErrDeadlineExceeded
				}
				return nil
			}
			if _, e = ResumeExternal(s, j.ID, flowChecks(s), false, "", flowRun(s, &calls)); !errors.Is(e, os.ErrDeadlineExceeded) {
				t.Fatal(e)
			}
			s = reopened(t, s)
			got, e := s.Get(j.ID)
			requireOK(t, e)
			st, e := budget.Status(s, refs.Study{ID: "study", Synthetic: true}, "")
			requireOK(t, e)
			if got.Exec != "abandoned" || got.Waiting != "" || st.Count != 0 || calls != 0 {
				t.Fatal(got.Exec, got.Waiting, st, calls)
			}
			x.RequestID, x.StepKey = "next", "next"
			next, e := s.ExecuteExternal(x, flowRun(s, &calls))
			requireOK(t, e)
			if next.Outcome != "succeeded" || calls != 1 {
				t.Fatal(next.Exec, next.Waiting, calls)
			}
		})
	}
}

// Between the grant and the callback a withdrawal still wins. After it, the
// work keeps its record.
func TestWithdrawalAtDelivery(t *testing.T) {
	for _, path := range []string{"first", "fee", "risk"} {
		for _, at := range []string{"external-delivery", "external-delivered"} {
			for _, end := range []string{"continues", "dies"} {
				t.Run(path+"/"+at+"/"+end, func(t *testing.T) {
					s, b, peer := setupFlow(t, map[string]string{"first": "budget", "fee": "budget", "risk": "dependencies"}[path])
					calls, reviews := 0, 0
					var j *jobs.Job
					var e error
					if path == "first" {
						b.Kind, b.ContextID, b.ContextSHA256, b.GrantIDs, b.InstructionSHA256, b.CopySHA256 = "model_turn", "ctx", "digest", []string{"call"}, "", ""
						requireOK(t, budget.Publish(s, budget.Config{Prices: map[string]int64{"a/model_call": 6}}, true, 1))
					} else {
						j, e = s.ExecuteExternal(b, flowRun(s, &calls))
						requireOK(t, e)
					}
					switch path {
					case "fee":
						requireOK(t, budget.Confirm(s, j.ID, 6, true))
					case "risk":
						requireOK(t, Review(s, j.ID, peer, flowChecks(s).Identify, func(x jobs.Binding) (*jobs.Job, error) { return s.ExecuteExternal(x, flowRun(s, &reviews)) }))
						recordAgreement(t, s, j.ID)
					}
					other := flowStore(t, s.Root.Name())
					s.Fault = func(stage string) error {
						if stage != at {
							return nil
						}
						p, e := Current(other, refs.Study{ID: "study", Synthetic: true})
						requireOK(t, e)
						p.Grants = nil
						requireOK(t, Publish(other, p, true, p.Version))
						if end == "dies" {
							return os.ErrDeadlineExceeded
						}
						return nil
					}
					switch path {
					case "first":
						_, e = s.ExecuteExternal(b, flowRun(s, &calls))
					case "fee":
						_, e = s.ContinueExternal(j.ID, flowRun(s, &calls))
					case "risk":
						_, e = ResumeExternal(s, j.ID, flowChecks(s), true, "ok", flowRun(s, &calls))
					}
					ran := at == "external-delivered" && end == "continues"
					if (e == nil) != ran {
						t.Fatal(e)
					}
					s = reopened(t, s)
					got, e := s.Get(jobs.ID(b.RequestID))
					requireOK(t, e)
					st, e := budget.Status(s, refs.Study{ID: "study", Synthetic: true}, "")
					requireOK(t, e)
					switch {
					case ran:
						if calls != 1 || got.Outcome != "succeeded" || !got.StopRequested {
							t.Fatal(calls, got.Exec, got.Outcome)
						}
					case at == "external-delivery":
						if calls != 0 || got.Accepted != "" || !got.NeverRan() || st.Queued != 0 || st.Count != reviews {
							t.Fatal(calls, got.Exec, got.Outcome, st)
						}
					default: // The callback may have begun. Its amount stays held.
						if calls != 0 || got.Exec != "unverified" || st.Count != 1+reviews {
							t.Fatal(calls, got.Exec, st)
						}
					}
				})
			}
		}
	}
}

// A process that cannot release money must not close work that holds some.
func TestEndWithoutBudget(t *testing.T) {
	for _, how := range []string{"stop", "publish", "recover"} {
		t.Run(how, func(t *testing.T) {
			s, b, _ := setupFlow(t, "budget")
			calls := 0
			j, e := s.ExecuteExternal(b, flowRun(s, &calls))
			requireOK(t, e)
			requireOK(t, budget.Confirm(s, j.ID, 6, true))
			// The price rises after the amount was held.
			s.CheckPrice = func(*jobs.Job) error { return jobs.ErrBudget }
			at := ""
			if how == "recover" {
				at = "issued"
				s.CheckPrice = nil
			}
			s.Fault = func(stage string) error {
				if at != "" && stage == at {
					return os.ErrDeadlineExceeded
				}
				return nil
			}
			_, e = s.ContinueExternal(j.ID, flowRun(s, &calls))
			if how != "recover" {
				requireOK(t, e)
			}
			s.Fault = nil
			if st, e := budget.Status(s, refs.Study{ID: "study", Synthetic: true}, ""); e != nil || st.Count != 1 {
				t.Fatal(st, e)
			}
			bare := &jobs.Store{Root: s.Root}
			switch how {
			case "stop":
				bare.Control(j.ID, "stop")
			case "publish":
				p, e := Current(s, refs.Study{ID: "study", Synthetic: true})
				requireOK(t, e)
				p.Grants = nil
				s.Fault = func(stage string) error {
					if stage == "policy-version" {
						return os.ErrDeadlineExceeded
					}
					return nil
				}
				if Publish(s, p, true, p.Version) == nil {
					t.Fatal("not interrupted")
				}
				p.Version++
				Publish(bare, p, true, p.Version-1)
			}
			bare.Recover()
			if got, e := s.Get(j.ID); e != nil || got.Terminal() || got.CostState == "settled" {
				t.Fatal("closed without returning the amount", got.Exec, got.CostState, e)
			}
			s = reopened(t, s)
			got, e := s.Get(j.ID)
			requireOK(t, e)
			st, e := budget.Status(s, refs.Study{ID: "study", Synthetic: true}, "")
			requireOK(t, e)
			if !got.NeverRan() || st.Count != 0 || st.Queued != 0 || calls != 0 {
				t.Fatal(got.Exec, got.Waiting, st, calls)
			}
			if _, e = s.Root.Stat("budget/reservations/" + j.ID + ".json"); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("the reservation is still there", e)
			}
		})
	}
}
