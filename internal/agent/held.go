package agent

import (
	"errors"
	"os"

	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Held returns the state of a task that a deferral or a rejection covers, or an
// empty one. Such a task has not failed, and trying again would only be refused
// again. It waits until the researcher withdraws the decision. Reading the
// decisions needs no lock.
func (r *Runner) Held(task string) (State, error) {
	ids, e := r.s.HeldByLocked(&jobs.Job{Binding: jobs.Binding{TaskID: task}})
	if len(ids) == 0 {
		return State{}, e
	}
	return onHold(r.s.Root, ids), nil
}

func onHold(work *os.Root, ids []string) State {
	st := State{State: "held", Detail: "研究者已暂缓或否决这个方向", Decision: ids[0]}
	if d, e := decisions.Load(work, ids[0]); e == nil {
		st.Detail = map[string]string{decisions.Defer: "研究者已暂缓这个方向", decisions.Reject: "研究者已否决这个方向"}[d.Kind] + "，理由：" + d.Reason
	}
	st.Detail += "。撤回这个决定之后才能继续，撤回不会让它自动重新开始"
	return st
}

// refusedHold is Held for a step that a decision refused in the meantime.
func (r *Runner) refusedHold(e error) (State, bool) {
	var by *jobs.Held
	if !errors.As(e, &by) {
		return State{}, false
	}
	return onHold(r.s.Root, by.Decisions), true
}
