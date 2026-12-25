package policy

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func reopened(t *testing.T, s *jobs.Store) *jobs.Store {
	t.Helper()
	s = flowStore(t, s.Root.Name())
	for range 2 {
		requireOK(t, s.Recover())
	}
	return s
}

// A review that was refused, or lost its grant, must not hold back the next one.
func TestReplacedReview(t *testing.T) {
	for _, kind := range []string{"review-reject", "missing-grant", "unregistered"} {
		t.Run(kind, func(t *testing.T) {
			s, b, peer := setupFlow(t, kind)
			calls, reviews := 0, 0
			j, e := s.ExecuteExternal(b, flowRun(s, &calls))
			requireOK(t, e)
			review := func() error {
				return Review(s, j.ID, peer, flowChecks(s).Identify, func(x jobs.Binding) (*jobs.Job, error) { return s.ExecuteExternal(x, flowRun(s, &reviews)) })
			}
			if kind == "unregistered" {
				s.Fault = func(at string) error {
					if at == "review-bound" {
						return jobs.ErrUnverified
					}
					return nil
				}
				if review() == nil {
					t.Fatal("not interrupted")
				}
				s.Fault = nil
			} else {
				requireOK(t, review())
			}
			first, e := RiskState(s, j.ID)
			requireOK(t, e)
			old := jobs.ID(first.Review.RequestID)
			p, e := Current(s, refs.Study{ID: "study", Synthetic: true})
			requireOK(t, e)
			switch kind {
			case "unregistered":
				for i := range p.Grants {
					if p.Grants[i].ID == "review" {
						p.Grants[i].ID = "review-again"
					}
				}
			default:
				if _, e = ResumeExternal(s, old, flowChecks(s), kind == "missing-grant", "read", flowRun(s, &reviews)); e == nil {
					t.Fatal("review ran")
				}
				if kind == "missing-grant" {
					p.Grants = append(p.Grants, Grant{ID: "approve", Action: "resume_after_risk", Fingerprint: peer, Object: flowObject(), ExpiresAt: time.Now().Add(time.Hour)})
				}
			}
			requireOK(t, Publish(s, p, true, p.Version))
			s = reopened(t, s)
			requireOK(t, review())
			second, e := RiskState(s, j.ID)
			requireOK(t, e)
			next := jobs.ID(second.Review.RequestID)
			if next == old {
				t.Fatal("same request")
			}
			s = reopened(t, s)
			if kind != "unregistered" {
				if _, e = ResumeExternal(s, old, flowChecks(s), true, "late", flowRun(s, &reviews)); e == nil || reviews != 0 {
					t.Fatal("the replaced review ran", reviews)
				}
				if x, e := s.Get(old); e != nil || x.Exec != "abandoned" || x.Accepted != "" {
					t.Fatal(e, x)
				}
				_, e = ResumeExternal(s, next, flowChecks(s), true, "read", flowRun(s, &reviews))
				requireOK(t, e)
			}
			recordAgreement(t, s, j.ID)
			done, e := ResumeExternal(s, j.ID, flowChecks(s), true, "ok", flowRun(s, &calls))
			requireOK(t, e)
			if done.Outcome != "succeeded" || calls != 1 || reviews != 1 {
				t.Fatal(done.Outcome, calls, reviews)
			}
		})
	}
}

// The order of resumption must not let work run before a parked ancestor is judged.
func TestDependentOrder(t *testing.T) {
	for _, order := range []string{"grandchild", "child", "together"} {
		t.Run(order, func(t *testing.T) {
			s, b, peer := setupFlow(t, "dependencies")
			c := flowChecks(s)
			calls, reviews := 0, 0
			approve := func(id string) {
				t.Helper()
				requireOK(t, Review(s, id, peer, c.Identify, func(x jobs.Binding) (*jobs.Job, error) { return s.ExecuteExternal(x, flowRun(s, &reviews)) }))
				recordAgreement(t, s, id)
				_, e := ResumeExternal(s, id, c, true, "ok", flowRun(s, &calls))
				requireOK(t, e)
			}
			parent, e := s.ExecuteExternal(b, flowRun(s, &calls))
			requireOK(t, e)
			x := b
			x.RequestID, x.StepKey, x.OriginStep, x.Parent = "child", "child", "child", parent.ID
			child, e := s.ExecuteExternal(x, flowRun(s, &calls))
			requireOK(t, e)
			x.RequestID, x.StepKey, x.OriginStep, x.Parent = "grand", "grand", "grand", child.ID
			x.Kind, x.ContextID, x.ContextSHA256, x.GrantIDs = "model_turn", "ctx", "digest", []string{"call"}
			grand, e := s.ExecuteExternal(x, flowRun(s, &calls))
			requireOK(t, e)
			approve(parent.ID)
			calls = 0
			switch order {
			case "together":
				cmds := []*exec.Cmd{flowChild(s, grand.ID, "approve"), flowChild(s, child.ID, "approve")}
				for _, c := range cmds {
					requireOK(t, c.Start())
				}
				for _, c := range cmds {
					if _ = c.Wait(); c.ProcessState.ExitCode() != 19 {
						t.Fatal(c.ProcessState)
					}
				}
			default:
				ids := []string{grand.ID, child.ID}
				if order == "child" {
					ids = []string{child.ID, grand.ID}
				}
				for _, id := range ids {
					if _, e = ResumeExternal(s, id, c, true, "ok", flowRun(s, &calls)); !errors.Is(e, jobs.ErrRisk) {
						t.Fatal(id, e)
					}
				}
			}
			if calls != 0 {
				t.Fatal("ran before the child was approved", calls)
			}
			approve(child.ID)
			_, e = ResumeExternal(s, grand.ID, c, false, "", flowRun(s, &calls))
			requireOK(t, e)
			if calls != 2 {
				t.Fatal(calls)
			}
		})
	}
}

func TestToolCheckpoint(t *testing.T) {
	s, b, peer := setupFlow(t, "dependencies")
	p, e := Current(s, refs.Study{ID: "study", Synthetic: true})
	requireOK(t, e)
	p.Risks = []string{"read_summary"}
	p.Grants = append(p.Grants, Grant{ID: "tool", Action: "read_summary", Fingerprint: b.Executor, Object: flowObject(), ExpiresAt: time.Now().Add(time.Hour)})
	requireOK(t, Publish(s, p, true, p.Version))
	calls, reviews := 0, 0
	turn := b
	turn.Kind, turn.ContextID, turn.ContextSHA256, turn.GrantIDs = "model_turn", "ctx", "digest", []string{"call"}
	turn.InstructionSHA256, turn.CopySHA256 = "", ""
	parent, e := s.ExecuteExternal(turn, flowRun(s, &calls))
	requireOK(t, e)
	x := jobs.Binding{Kind: "tool_call", Tool: "describe_run", ArgumentsSHA256: "args", CallID: "one", Parent: parent.ID, TaskID: "task", RequestID: "tool", StepKey: "tool", OriginStep: "tool", GrantIDs: []string{"tool", "back"}, Executor: b.Executor, PolicyVersion: 2}
	j, e := s.ExecuteExternal(x, flowRun(s, &calls))
	requireOK(t, e)
	r, e := RiskState(s, j.ID)
	requireOK(t, e)
	if j.Waiting != "paused" || r.Checkpoint != "args" {
		t.Fatal(j.Waiting, r.Checkpoint)
	}
	c := flowChecks(s)
	requireOK(t, Review(s, j.ID, peer, c.Identify, func(b jobs.Binding) (*jobs.Job, error) { return s.ExecuteExternal(b, flowRun(s, &reviews)) }))
	recordAgreement(t, s, j.ID)
	s = reopened(t, s)
	c = flowChecks(s)
	c.Snapshot = func(*jobs.Job) (string, string, error) { return "changed", "inputs", nil }
	if _, e = ResumeExternal(s, j.ID, c, true, "ok", flowRun(s, &calls)); !errors.Is(e, jobs.ErrRisk) {
		t.Fatal(e)
	}
	c.Snapshot = func(j *jobs.Job) (string, string, error) { return j.ArgumentsSHA256, "inputs", nil }
	_, e = ResumeExternal(s, j.ID, c, true, "ok", flowRun(s, &calls))
	requireOK(t, e)
	if calls != 2 {
		t.Fatal(calls)
	}
}

// Interrupt the process between the risk record and the waiting event.
func TestInterruptedPause(t *testing.T) {
	for _, at := range []string{"recorded", "waiting-synced"} {
		t.Run(at, func(t *testing.T) {
			s, b, peer := setupFlow(t, "dependencies")
			calls, reviews := 0, 0
			check := s.Check
			s.Check = func(j *jobs.Job) error {
				e := check(j)
				if errors.Is(e, jobs.ErrRisk) && at == "recorded" {
					panic(at)
				}
				return e
			}
			s.Fault = func(stage string) error {
				if stage == at {
					panic(at)
				}
				return nil
			}
			func() {
				defer func() {
					if recover() != at {
						t.Fatal("not interrupted")
					}
				}()
				s.ExecuteExternal(b, flowRun(s, &calls))
			}()
			s = reopened(t, s)
			j, e := s.ExecuteExternal(b, flowRun(s, &calls))
			requireOK(t, e)
			x := b
			x.RequestID, x.StepKey = "again", "again"
			same, e := s.ExecuteExternal(x, flowRun(s, &calls))
			requireOK(t, e)
			if j.Waiting != "paused" || same.Waiting != "paused" || calls != 0 {
				t.Fatal(j.Exec, j.Waiting, same.Waiting, calls)
			}
			for _, id := range []string{j.ID, same.ID} {
				c := flowChecks(s)
				if _, e := RiskState(s, id); errors.Is(e, os.ErrNotExist) {
					if _, e = ResumeExternal(s, id, c, true, "ok", flowRun(s, &calls)); !errors.Is(e, jobs.ErrRisk) {
						t.Fatal(e)
					}
				}
				requireOK(t, Review(s, id, peer, c.Identify, func(b jobs.Binding) (*jobs.Job, error) { return s.ExecuteExternal(b, flowRun(s, &reviews)) }))
				recordAgreement(t, s, id)
				_, e = ResumeExternal(s, id, c, true, "ok", flowRun(s, &calls))
				requireOK(t, e)
			}
			if calls != 2 || reviews != 2 {
				t.Fatal(calls, reviews)
			}
		})
	}
}

func TestInterruptedCreate(t *testing.T) {
	s, b, peer := setupFlow(t, "dependencies")
	x := testIdentity(t, s, Executor{Model: Model{Vendor: "three", Name: "c"}})
	name := executorFile(x.Fingerprint())
	whole, e := s.Root.ReadFile(name)
	requireOK(t, e)
	for _, half := range [][]byte{nil, whole[:len(whole)/2]} {
		requireOK(t, s.Root.WriteFile(name, half, 0600))
		for range 2 {
			requireOK(t, ConfirmExecutor(s, x, true))
		}
		if got, _ := s.Root.ReadFile(name); string(got) != string(whole) {
			t.Fatal(string(got))
		}
	}
	requireOK(t, s.Root.WriteFile(name, []byte(`{"kind":"other"}`), 0600))
	if ConfirmExecutor(s, x, true) == nil {
		t.Fatal("replaced a complete identity")
	}

	calls, reviews := 0, 0
	j, e := s.ExecuteExternal(b, flowRun(s, &calls))
	requireOK(t, e)
	requireOK(t, Review(s, j.ID, peer, flowChecks(s).Identify, func(b jobs.Binding) (*jobs.Job, error) { return s.ExecuteExternal(b, flowRun(s, &reviews)) }))
	r, e := RiskState(s, j.ID)
	requireOK(t, e)
	result := ReviewResult{RiskID: j.ID, ReviewID: jobs.ID(r.Review.RequestID), Reviewer: peer, Checkpoint: "cp", Inputs: "inputs", Conclusion: Disagree, Reason: "checked"}
	requireOK(t, s.Root.MkdirAll("policy/reviews/"+j.ID, 0700))
	for _, half := range []string{"", `{"schema":"ariadne.review/v1","risk_`} {
		requireOK(t, s.Root.WriteFile(reviewFile(r), []byte(half), 0600))
		s = reopened(t, s)
		requireOK(t, RecordReview(s, result))
	}
	saved, e := s.Root.ReadFile(reviewFile(r))
	requireOK(t, e)
	requireOK(t, RecordReview(s, result))
	other := result
	other.Conclusion = Agree
	if e = RecordReview(s, other); !errors.Is(e, os.ErrExist) {
		t.Fatal(e)
	}
	if again, _ := s.Root.ReadFile(reviewFile(r)); string(again) != string(saved) {
		t.Fatal("replaced a complete result")
	}
	if r, e = RiskState(s, j.ID); e != nil || r.Status != Reviewed {
		t.Fatal(r.Status, e)
	}
}

// Stopping a parked job returns the amount its confirmation had queued.
func TestStoppedWait(t *testing.T) {
	for _, at := range []string{"", "stop_requested", "abandoned-synced"} {
		t.Run("cut "+at, func(t *testing.T) {
			s, b, peer := setupFlow(t, "fee-first")
			requireOK(t, budget.Publish(s, budget.Config{Prices: map[string]int64{"a/model_call": 0, "b/model_call": 0}, Studies: map[string]budget.Limits{"study@synthetic": {Cost: 6, Count: 1}}}, true, 1))
			calls := 0
			j, e := s.ExecuteExternal(b, flowRun(s, &calls))
			requireOK(t, e)
			requireOK(t, budget.Confirm(s, j.ID, 6, true))
			if st, e := budget.Status(s, refs.Study{ID: "study", Synthetic: true}, ""); e != nil || st.Queued != 6 || st.Count != 1 {
				t.Fatal(st, e)
			}
			s.Fault = func(stage string) error {
				if at != "" && stage == at {
					return jobs.ErrUnverified
				}
				return nil
			}
			if e = s.Control(j.ID, "stop"); (e != nil) != (at != "") {
				t.Fatal(e)
			}
			s.Fault = nil
			p, e := Current(s, refs.Study{ID: "study", Synthetic: true})
			requireOK(t, e)
			grants := p.Grants
			p.Grants = nil
			requireOK(t, Publish(s, p, true, p.Version))
			s = reopened(t, s)
			got, e := s.Get(j.ID)
			requireOK(t, e)
			st, e := budget.Status(s, refs.Study{ID: "study", Synthetic: true}, "")
			requireOK(t, e)
			if !got.Terminal() || got.Exec == "unverified" || !got.StopRequested || got.Waiting != "" || st.Queued != 0 || st.Count != 0 || calls != 0 {
				t.Fatal(got.Exec, got.Waiting, st, calls)
			}
			p.Version++
			p.Grants = grants
			p.Risks = nil
			requireOK(t, Publish(s, p, true, p.Version))
			b.RequestID, b.StepKey = "next", "next"
			next, e := s.ExecuteExternal(b, flowRun(s, &calls))
			requireOK(t, e)
			requireOK(t, budget.Confirm(s, next.ID, 6, true))
			done, e := s.ContinueExternal(next.ID, flowRun(s, &calls))
			requireOK(t, e)
			if done.Outcome != "succeeded" || calls != 1 {
				t.Fatal(done.Outcome, calls)
			}
			if _, e = ResumeExternal(s, j.ID, flowChecks(s), true, "ok", flowRun(s, &calls)); e == nil || Review(s, j.ID, peer, flowChecks(s).Identify, func(jobs.Binding) (*jobs.Job, error) { return nil, nil }) == nil || calls != 1 {
				t.Fatal("a stopped job came back")
			}
		})
	}
}

// A process without the branch ledger must leave a formal run and the
// unfinished publication to one that can release the run's slot.
func TestReplayNeedsLedger(t *testing.T) {
	s, _, _ := setupFlow(t, "budget")
	p, e := Current(s, refs.Study{ID: "study", Synthetic: true})
	requireOK(t, e)
	requireOK(t, s.Locked(func() error {
		j := &jobs.Job{Binding: jobs.Binding{Kind: "run", TaskID: "task", RequestID: "formal", StepKey: "formal", OriginStep: "formal", Executor: p.Channels["a"].Fingerprint, GrantIDs: []string{"gone"}, PolicyVersion: 1}, Schema: "ariadne.job/v1", ID: jobs.ID("formal"), Runs: "runs", Exec: "reserved", CostState: "reserved"}
		requireOK(t, s.SaveLocked("active/"+j.ID, j))
		requireOK(t, s.SaveLocked("jobs/"+j.ID+"/job.json", j))
		return nil
	}))
	s.Fault = func(stage string) error {
		if stage == "policy-pending" {
			return jobs.ErrUnverified
		}
		return nil
	}
	p.Grants = nil
	if Publish(s, p, true, p.Version) == nil {
		t.Fatal("not interrupted")
	}
	s = flowStore(t, s.Root.Name())
	before := flowFiles(t, s)
	for range 2 {
		if e = s.Recover(); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), jobs.ID("formal")) {
			t.Fatal(e)
		}
	}
	bare := &jobs.Store{Root: s.Root}
	if _, e = Current(bare, refs.Study{ID: "study", Synthetic: true}); !errors.Is(e, jobs.ErrUnverified) {
		t.Fatal("read the policy that is being withdrawn", e)
	}
	after := flowFiles(t, s)
	for name, data := range before {
		if strings.HasPrefix(name, "jobs/") && !strings.HasPrefix(name, "jobs/.") && after[name] != data || name == pendingFile && after[name] != data {
			t.Fatal("changed", name)
		}
	}
}
