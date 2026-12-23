package branch

import (
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// A formal run that waited only for another job's risk and was interrupted
// while it resumed gives back its single slot and its amount.
func TestInterruptedResume(t *testing.T) {
	for _, at := range []string{"cost-reserved", "after-debit", "issued"} {
		t.Run(at, func(t *testing.T) {
			f, p, a, pol := agentSetup(t)
			pol.Risks = []string{"preview"}
			must(t, policy.Publish(f.Jobs(), pol, true, 0))
			req := f.authorize(t, p)
			f.AgentPreview(a, "watched", p.ID)
			s := f.Jobs()
			id := jobs.ID(req.RequestID)
			must(t, policy.Expand(s, jobs.ID("watched"), []string{id}))
			idle, e := budget.Status(s, refs.Study{ID: "t01", Synthetic: true}, "")
			must(t, e)
			f.AgentRun(a, req)
			j, e := s.Get(id)
			must(t, e)
			if _, e = policy.RiskState(s, id); j.Waiting != "paused" || e == nil {
				t.Fatal(j.Exec, j.Waiting, j.Outcome, e)
			}
			must(t, s.Control(jobs.ID("watched"), "stop"))
			f.interrupt = stopAt(at)
			if _, e = policy.Resume(f.Jobs(), id, policy.Checks{Volumes: func(*jobs.Job) error { return nil }}, false, ""); e == nil {
				t.Fatal("not interrupted")
			}
			f.interrupt = nil
			f.reopen(t)
			defer f.Close()
			s = f.Jobs()
			for range 2 {
				must(t, s.Recover())
			}
			j, e = s.Get(id)
			must(t, e)
			st, e := budget.Status(s, refs.Study{ID: "t01", Synthetic: true}, "")
			must(t, e)
			if j.Exec != "abandoned" || j.Waiting != "" || st != idle {
				t.Fatal(j.Exec, j.Waiting, st, idle)
			}
			noDebit(t, f, req.RequestID)
			req.RequestID = "again"
			_, e = f.AgentRun(a, req)
			must(t, e)
		})
	}
}
