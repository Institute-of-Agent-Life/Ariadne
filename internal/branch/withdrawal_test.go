package branch

import (
	"errors"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Only the branch dispatcher can release the slot of a formal run. Another
// process that meets the unfinished withdrawal first must leave both alone.
func TestWithdrawalNeedsLedger(t *testing.T) {
	f, p, _, pol := agentSetup(t)
	s := f.Jobs()
	must(t, policy.Publish(s, pol, true, 0))
	req := f.authorize(t, p)
	idle, e := budget.Status(s, refs.Study{ID: "t01", Synthetic: true}, "")
	must(t, e)
	exited(t, child(f, "run", "after-debit", req), -1)
	if held, e := budget.Status(s, refs.Study{ID: "t01", Synthetic: true}, ""); e != nil || held.Count != idle.Count+1 {
		t.Fatal("nothing was held", held, e)
	}
	exited(t, child(f, "revoke", "policy-pending", req), -1)
	plain := &jobs.Store{Root: s.Root}
	policy.Attach(plain, nil)
	for range 2 {
		if e := plain.Recover(); !errors.Is(e, jobs.ErrUnverified) {
			t.Fatal(e)
		}
	}
	if _, e := s.Root.Stat("policy/pending.json"); e != nil {
		t.Fatal("marker removed", e)
	}
	for range 2 {
		exited(t, child(f, "recover", "", req), 0)
	}
	j, e := s.Get(jobs.ID(req.RequestID))
	must(t, e)
	st, e := budget.Status(s, refs.Study{ID: "t01", Synthetic: true}, "")
	must(t, e)
	if j.Exec != "exited" || j.Outcome != "blocked" || st != idle {
		t.Fatal(j.Exec, j.Outcome, st)
	}
	if _, e = s.Root.Stat("void/" + req.RequestID + ".json"); e != nil {
		t.Fatal("slot not void", e)
	}
	noDebit(t, f, req.RequestID)
}
