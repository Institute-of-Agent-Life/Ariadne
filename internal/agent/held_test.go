package agent

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
)

func (f *fixture) decide(q decision.Request) *decisions.Decision {
	f.t.Helper()
	q.Study, q.By, q.Reason = decisions.Study{ID: "t01", Synthetic: true}, "tester", "合成理由"
	p, e := decision.Examine(f.d, q)
	must(f.t, e)
	q.PreviewSHA256 = p.SHA256
	x, e := decision.Decide(f.d, q)
	must(f.t, e)
	return x
}

// hold defers everything that a task does, or one proposal.
func (f *fixture) hold(id, kind, scope, what string) *decisions.Decision {
	f.t.Helper()
	p, e := f.d.Propose(branch.Input{Base: branch.Base{Run: f.base}, RequestID: "for-" + id, Scope: "batch", Changes: []branch.Change{{Lever: "dedupe", Old: "text", New: "all"}}, Label: "合成", Purpose: "核对", Reason: "逐条", CreatedBy: "tester"})
	must(f.t, e)
	if what == "" {
		what = p.ID
	}
	return f.decide(decision.Request{RequestID: id, Kind: kind, Hold: &decision.Hold{Proposal: p.ID, ReopenCondition: "有新的合成证据", Impact: decisions.Impact{Scope: scope, ID: what}}})
}

// A deferral stops a task before its next step or in the middle of one. The task
// waits and says why. It does not count as failed, and nothing is sent again.
func TestTaskOnHold(t *testing.T) {
	t.Parallel()
	for name, stage := range map[string]string{"before a step": "", "within a step": "turn-launch"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			id := f.task("held", "model/normal.json")
			var x *decisions.Decision
			hold := func() { x = f.hold("h1", decisions.Defer, "task", id) }
			if stage == "" {
				hold()
			} else {
				f.at(stage, 1, hold)
			}
			for range 2 {
				st := f.advance(id, "held", "")
				if st.Decision != x.ID || !strings.Contains(st.Detail, "合成理由") || !strings.Contains(st.Detail, "撤回") || f.sent() != 0 {
					t.Fatalf("%+v %d", st, f.sent())
				}
			}
			f.fault = nil
			f.open()
			if st := f.Rest(id); st.State == "failed" || st.State == "completed" {
				t.Fatalf("%+v", st)
			}
			f.decide(decision.Request{RequestID: "w1", Kind: decisions.Withdraw, Withdraw: &decision.Withdraw{TargetDecision: x.ID}})
			if st, e := f.Held(id); e != nil || st.State != "" || f.sent() != 0 {
				t.Fatal(st, e, f.sent())
			}
			if stage != "" {
				st, e := f.Proceed(context.Background(), id, nil)
				must(t, e)
				if st.State != "blocked" || !strings.Contains(st.Detail, "可以让任务继续") || f.sent() != 0 {
					t.Fatalf("%+v %d", st, f.sent())
				}
			}
			f.advance(id, "waiting", "authorization")
		})
	}
}

// While the decisions are damaged nobody can say what was adopted. The rest of the
// task can still be looked at.
func TestTaskWithDamagedDecisions(t *testing.T) {
	t.Parallel()
	f := setup(t)
	id := f.task("held", "model/normal.json")
	f.advance(id, "waiting", "authorization")
	x := f.hold("h1", decisions.Defer, "proposal", "")
	file := f.work + "/decisions/" + x.ID + ".json"
	must(t, os.WriteFile(file, read(t, file)[:40], 0600))
	v := f.show(id)
	i := slices.IndexFunc(v.Evidence, func(l Layer) bool { return l.Name == "adoption" })
	if i < 0 || v.Evidence[i].State != "unread" || !strings.Contains(v.Evidence[i].Missing, "决定记录不完整") {
		t.Fatalf("%+v", v.Evidence)
	}
	if _, e := f.Held(id); !errors.Is(e, decisions.ErrDamaged) {
		t.Fatal(e)
	}
}

// What was confirmed for one program is not sent to another.
func TestExecutorAsSeen(t *testing.T) {
	t.Parallel()
	f := setup(t)
	q := f.request("seen", "model/normal.json")
	f.permit("summary", actions, q.Settings)
	f.trust(q.Settings)
	x, e := f.executor(q.Settings)
	must(t, e)
	q.Executor = strings.Repeat("0", 64)
	if _, e = f.Preview(q); !errors.Is(e, ErrExecutor) {
		t.Fatal(e)
	}
	if _, e = f.Create(q); !errors.Is(e, ErrExecutor) {
		t.Fatal(e)
	}
	if e = f.Review(t.Context(), "ask", "job-none", Reviewer{Settings: q.Settings, Base: q.Base, Fields: q.Fields, Executor: q.Executor}); !errors.Is(e, ErrExecutor) {
		t.Fatal(e)
	}
	q.Executor = "" // a window that does not say what it saw
	_, e = f.Preview(q)
	must(t, e)
	q.Executor = x.Fingerprint()
	id := f.start(q)
	if f.show(id); f.sent() != 0 {
		t.Fatal("sent before anybody advanced it")
	}
}
