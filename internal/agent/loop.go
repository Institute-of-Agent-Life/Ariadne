package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

// State says why a task does not move on by itself.
type State struct {
	State   string `json:"state"`
	Waiting string `json:"waiting,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Job     string `json:"job_id,omitempty"`
	// Decision is the deferral or rejection that holds the task up. If there are
	// others, they show once this one is withdrawn.
	Decision string `json:"decision_id,omitempty"`
}

// send registers the turn, lets the final review decide, and delivers it.
// Exactly one job belongs to a send, and an existing job is never sent again.
func (r *Runner) send(ctx context.Context, spec Spec, t jobs.Task, n int, origin string, m message, inputs []string) (*jobs.Job, error) {
	if origin == "" {
		origin = "step-" + Letters(fmt.Sprintf("%s/%d", t.ID, n))
	}
	b, e := r.turnBinding(spec, t, n, origin)
	if e != nil {
		return nil, e
	}
	if j, e := r.s.Get(jobs.ID(b.RequestID)); e == nil {
		return j, nil
	}
	content, e := r.compose(spec, t, b.RequestID, n-1-skipped(r, t.ID), m, inputs)
	if e != nil {
		return nil, e
	}
	b.ContextID, b.ContextSHA256, b.Args = content.ContextID, content.ContextSHA256, content.Args
	return r.s.ExecuteExternal(b, r.Deliver(ctx))
}

// skipped counts the turns that never became part of the conversation.
func skipped(r *Runner, task string) int {
	hist, _ := r.history(task)
	n := 0
	for _, x := range hist {
		if !x.answered() {
			n++
		}
	}
	return n
}

// fresh lists the inputs that no answered turn contained.
func (r *Runner) fresh(task string, hist []turnState) ([]Input, error) {
	list, e := r.inputs(task)
	if e != nil {
		return nil, e
	}
	var used []string
	for _, x := range hist {
		if x.answered() {
			used = append(used, x.inputs()...)
		}
	}
	return slices.DeleteFunc(list, func(x Input) bool { return slices.Contains(used, x.ID) }), nil
}

// batch is what the next turn answers: the first words that wait, and those after
// them up to the first that are about other materials.
func batch(list []Input) (ids []string, materials int) {
	for _, x := range list {
		if x.Materials > 0 && materials > 0 && x.Materials != materials {
			break
		}
		ids, materials = append(ids, x.ID), max(materials, x.Materials)
	}
	return ids, materials
}

// next composes the request that follows the given history.
func (r *Runner) next(spec Spec, t jobs.Task, hist []turnState) (message, []string, error) {
	var m message
	if t.ContinuesFrom != "" {
		if e := r.handover(&m, spec, t); e != nil {
			return m, nil, e
		}
	}
	list, e := r.fresh(t.ID, hist)
	if e != nil {
		return m, nil, e
	}
	inputs, materials := batch(list)
	if materials == 0 {
		for _, x := range hist { // without new words it goes on with what the last turn was about
			if was := x.shown(); was != nil && x.answered() {
				materials = was.Materials
			}
		}
	}
	if e := r.offer(&m, spec, t, materials); e != nil {
		return m, nil, e
	}
	if e := r.turns(&m, spec, t, hist); e != nil {
		return m, nil, e
	}
	for _, id := range inputs {
		m.part(egress.Reference{Kind: "input", ID: id, TaskID: t.ID}, "研究者说明。")
	}
	return m, inputs, nil
}

// step is the logical number of the next turn. A turn that failed or never ran
// leaves its step open, and the next attempt inherits the origin.
func (r *Runner) step(t jobs.Task, hist []turnState) (string, error) {
	n := 1
	for _, x := range hist {
		if x.answered() {
			n++
		}
	}
	if n == 1 && t.ContinuesFrom != "" {
		h, e := r.handoff(t.ID)
		return h.Origin, e
	}
	return "step-" + Letters(fmt.Sprintf("%s/%d", t.ID, n)), nil
}

// pending reports a run request that only the researcher holds up.
func pending(j *jobs.Job) bool {
	return j != nil && j.Tool == "request_run" && j.Outcome == "blocked" && len(j.Required) > 0 && !slices.Contains(j.Required, "preview")
}

// Asks reports a run request that lacked a permission of the researcher.
func Asks(j *jobs.Job) bool { return pending(j) && !slices.Equal(j.Required, []string{"run"}) }

// Wanted reports a run request that still lacks one now. If nobody can tell whether
// the run may start, because of the records of other work, it does not start either.
func (r *Runner) Wanted(call *jobs.Job) (bool, error) {
	if ok, e := r.s.Approvable(call); e != nil || !ok {
		return false, e
	}
	spec, t, e := r.spec(call.TaskID)
	if e != nil {
		return false, e
	}
	p, e := r.d.Proposal(call.Proposal)
	if e != nil {
		return false, e
	}
	if auth, e := r.authorized(p); e != nil || auth == "" {
		return true, nil
	}
	_, ok, e := r.runnable(spec, t, p)
	return e != nil || !ok, nil
}

// waitsForRun reports a request of the last turn that a researcher can still
// authorize.
func (r *Runner) waitsForRun(spec Spec, x turnState) (string, error) {
	for _, c := range x.calls {
		if !pending(c.job) {
			continue
		}
		child, e := r.child(spec, c.job, "run")
		if e != nil {
			return "", e
		}
		if child == nil {
			return c.job.ID, nil
		}
	}
	return "", nil
}

// asks reports a turn that leaves a question for the researcher.
func (r *Runner) asks(x turnState, met bool) (bool, error) {
	if len(x.turn.Response.ToolCalls) == 0 {
		return !met, nil
	}
	for _, c := range x.calls {
		if c.job == nil || c.job.Tool != "note" || c.job.Outcome != "succeeded" {
			continue
		}
		res, e := r.result(c.job)
		if e != nil {
			return false, e
		}
		if res.Note == "question" {
			return true, nil
		}
	}
	return false, nil
}

// settle finishes what a reply asked for. It is safe to repeat.
func (r *Runner) settle(ctx context.Context, spec Spec, t jobs.Task, hist []turnState) error {
	for _, x := range hist {
		if !x.answered() {
			continue
		}
		calls, refused := x.turn.Response.ToolCalls, ""
		if repeated(calls) {
			refused = "duplicate"
		}
		for i, c := range calls {
			if x.calls[i].job != nil {
				continue
			}
			if e := r.call(ctx, spec, t, x.job, c, slices.ContainsFunc(x.turn.Redacted, func(v jobs.Redaction) bool { return v.Reason == inCalls }) && spoiled(c), refused); e != nil {
				return e
			}
		}
	}
	hist, e := r.history(t.ID)
	if e != nil {
		return e
	}
	for _, x := range hist {
		if e := r.join(spec, x); e != nil {
			return e
		}
		for _, c := range x.calls {
			if !pending(c.job) {
				continue
			}
			if _, e := r.start(spec, t, c.job); e != nil {
				return e
			}
		}
	}
	return nil
}

// join waits for the previews of a turn that run on their own by now.
func (r *Runner) join(spec Spec, x turnState) error {
	for _, c := range x.calls {
		if c.job == nil || c.job.Tool != "preview" {
			continue
		}
		child, e := r.child(spec, c.job, "preview")
		if e == nil && child != nil && !child.Terminal() && child.Exec != "unverified" && child.Waiting == "" {
			_, e = r.s.Wait(child.ID)
		}
		if e != nil {
			return e
		}
	}
	return nil
}

// Advance moves a task until it needs the researcher, ends, or meets a limit.
// One call retries a turn that failed or never ran at most once.
func (r *Runner) Advance(ctx context.Context, task string) (State, error) {
	return r.advance(ctx, task, nil)
}

// Proceed is Advance for requests that may arrive twice. A turn that failed or
// waits for its price is tried again only if it is one of those that the
// researcher had seen so.
func (r *Runner) Proceed(ctx context.Context, task string, seen []string) (State, error) {
	return r.advance(ctx, task, append([]string{}, seen...))
}

func (r *Runner) advance(ctx context.Context, task string, seen []string) (State, error) {
	st, e := r.proceed(ctx, task, seen)
	if e != nil {
		return st, e
	}
	return st, r.remember(task, st)
}

// proceed takes nil for whichever turn comes last.
func (r *Runner) proceed(ctx context.Context, task string, seen []string) (State, error) {
	spec, t, e := r.spec(task)
	if e != nil {
		return State{}, e
	}
	if spec.Kind != "task" {
		return State{}, ErrInvalid
	}
	release, ok, e := r.lease(task)
	if e != nil {
		return State{}, e
	}
	if !ok {
		return State{State: "running", Detail: "另一個進程正在推進這個任務"}, nil
	}
	defer release()
	if e = r.s.Locked(r.s.RecoverLocked); e != nil {
		return State{}, e
	}
	if t.ContinuesFrom != "" && !r.handed(t.ID) {
		return State{State: "blocked", Detail: "交接還沒有完成。請以同一請求號重送續接"}, nil
	}
	for first := true; ; first = false {
		if ctx.Err() != nil {
			return State{}, ctx.Err()
		}
		if r.stopped(task) {
			return State{State: "stopped"}, nil
		}
		if e := r.s.Locked(func() error {
			return r.s.TakenLocked(&jobs.Job{Binding: jobs.Binding{TaskID: task, Executor: spec.Executor}})
		}); errors.Is(e, jobs.ErrTaken) {
			return State{State: "taken_over", Detail: e.Error()}, nil
		} else if st, held := r.refusedHold(e); held {
			return st, nil
		} else if e != nil {
			return State{}, e
		}
		if r.Halt != nil && r.Halt() {
			return State{State: "halted", Detail: errHalted.Error()}, nil
		}
		if e = r.complete(spec); e != nil {
			return State{}, e
		}
		hist, e := r.history(task)
		if e != nil {
			return State{}, e
		}
		if r.Paused(task) {
			if len(hist) > 0 {
				e = r.settle(ctx, spec, t, hist)
			}
			return State{State: "paused"}, e
		}
		retry := first && (seen == nil || len(hist) > 0 && slices.Contains(seen, hist[len(hist)-1].job.ID))
		st, e := r.move(ctx, spec, t, hist, retry)
		if now, held := r.refusedHold(e); held {
			return now, nil
		}
		if e != nil {
			return State{}, e
		}
		if st.State != "" {
			return st, nil
		}
	}
}

// move takes one step. An empty state means that there is more to do.
func (r *Runner) move(ctx context.Context, spec Spec, t jobs.Task, hist []turnState, retry bool) (State, error) {
	if len(hist) > 0 {
		x := hist[len(hist)-1]
		st, more, e := r.unfinished(ctx, spec, t, hist, x.job, retry)
		if e != nil || !more {
			return st, e
		}
		if x.answered() {
			if e := r.settle(ctx, spec, t, hist); e != nil {
				return State{}, e
			}
			if hist, e = r.history(t.ID); e != nil {
				return State{}, e
			}
			x = hist[len(hist)-1]
			st, e := r.after(ctx, spec, t, hist, x)
			if e != nil || st.State != "" || st.Detail == "continue" {
				if st.Detail == "continue" {
					st = State{}
				}
				return st, e
			}
		}
	}
	if st, e := r.limited(spec, hist); e != nil || st.State != "" {
		return st, e
	}
	origin, e := r.step(t, hist)
	if e != nil {
		return State{}, e
	}
	if spec.Discussion && len(hist) == 0 {
		if list, e := r.inputs(t.ID); e != nil || len(list) == 0 {
			return State{State: "idle", Detail: "第一条发言还没有送出"}, e
		}
	}
	m, inputs, e := r.next(spec, t, hist)
	if e != nil {
		return r.refusedState(t, e)
	}
	_, e = r.send(ctx, spec, t, len(hist)+1, origin, m, inputs)
	return r.refusedState(t, e)
}

// Stuck names the last turn of a task if it goes on only when the researcher
// asks for that: it failed, or its price is not known.
func (r *Runner) Stuck(task string) (string, error) {
	hist, e := r.history(task)
	if e != nil || len(hist) == 0 {
		return "", e
	}
	x := hist[len(hist)-1]
	if x.answered() || !x.job.Terminal() && x.job.Waiting != "budget_confirm" {
		return "", nil
	}
	return x.job.ID, nil
}

// refusedState turns a refusal into a state. Nothing was sent. When the content
// itself was refused there is no job, so the journal names the task.
func (r *Runner) refusedState(t jobs.Task, e error) (State, error) {
	if e == nil {
		return State{}, nil
	}
	if r.stopped(t.ID) {
		return State{State: "stopped"}, nil
	}
	if errors.Is(e, jobs.ErrTaken) {
		return State{State: "taken_over", Detail: jobs.ErrTaken.Error()}, nil
	}
	if st, held := r.refusedHold(e); held {
		return st, nil
	}
	if errors.Is(e, ErrMaterial) {
		return State{State: "blocked", Detail: e.Error() + "。没有送出。材料恢复原样后可以继续；要换用新的材料，请另开一段讨论"}, nil
	}
	if errors.Is(e, errHalted) {
		return State{State: "halted", Detail: errHalted.Error()}, nil
	}
	if errors.Is(e, errPaused) {
		return State{State: "paused"}, nil
	}
	hist, err := r.history(t.ID)
	if err != nil {
		return State{}, err
	}
	if len(hist) > 0 {
		j := hist[len(hist)-1].job
		if j.Outcome == "blocked" || errors.Is(e, jobs.ErrBudget) {
			return State{State: "blocked", Detail: e.Error(), Job: j.ID}, nil
		}
		if errors.Is(e, budget.ErrLimit) {
			return State{State: "limit", Detail: e.Error(), Job: j.ID}, nil
		}
	}
	if !errors.Is(e, egress.ErrRestricted) && !errors.Is(e, policy.ErrDenied) {
		return State{}, e
	}
	err = r.s.Locked(func() error {
		return r.s.Emit("turn_blocked", t.ID, "", map[string]string{"task_id": t.ID, "reason": "egress"})
	})
	return State{State: "blocked", Detail: e.Error()}, err
}

func (r *Runner) limited(spec Spec, hist []turnState) (State, error) {
	n, cost := 0, int64(0)
	for _, x := range hist {
		if x.job.NeverRan() {
			continue
		}
		n++
		if cost += x.job.Cost; spec.Limits.Cost > 0 && x.job.CostState != "settled" {
			return State{State: "limit", Detail: "有回合的費用尚未核實，無法判斷是否超過任務上限", Job: x.job.ID}, nil
		}
	}
	if n >= spec.Limits.Turns {
		return State{State: "limit", Detail: fmt.Sprintf("已達 %d 個回合的上限", spec.Limits.Turns)}, nil
	}
	if spec.Limits.Cost == 0 {
		return State{}, nil
	}
	// An unknown price is judged once the researcher has confirmed an amount.
	c, e := budget.Current(r.s)
	next := c.Prices[spec.Settings.ID+"/model_call"]
	if e == nil && (cost >= spec.Limits.Cost || next > spec.Limits.Cost-cost) {
		return State{State: "limit", Detail: fmt.Sprintf("已用費用 %d，下一回合需預留 %d，上限 %d", cost, next, spec.Limits.Cost)}, nil
	}
	return State{}, e
}

// unfinished handles the last turn when it has no reply yet.
func (r *Runner) unfinished(ctx context.Context, spec Spec, t jobs.Task, hist []turnState, j *jobs.Job, retry bool) (State, bool, error) {
	switch {
	case j.Exec == "registered" && j.Waiting == "researcher_input":
		done := hist[:len(hist)-1]
		inputs, e := r.fresh(t.ID, done)
		if e != nil {
			return State{}, false, e
		}
		if len(inputs) == 0 {
			return State{State: "waiting", Waiting: "researcher_input", Job: j.ID}, false, nil
		}
		return r.answer(ctx, spec, t, done, j)
	case j.Exec == "registered" && j.Waiting == "budget_confirm" && retry:
		// A turn that waits is not given up for this. It goes on waiting.
		got, e := j, r.standing(spec, j)
		if e == nil {
			got, e = r.s.ContinueExternal(j.ID, r.Deliver(ctx))
		}
		if e != nil {
			st, e := r.refusedState(t, e)
			return st, false, e
		}
		if got.Waiting != "" {
			return State{State: "waiting", Waiting: string(got.Waiting), Job: j.ID}, false, nil
		}
		return State{}, false, nil
	case j.Exec == "registered" && j.Waiting != "":
		return State{State: "waiting", Waiting: string(j.Waiting), Job: j.ID}, false, nil
	case j.Exec == "unverified":
		return State{State: "unverified", Detail: "無法確認這個回合是否已執行，額度繼續保留，不會重發", Job: j.ID}, false, nil
	case !j.Terminal():
		return State{State: "running", Job: j.ID}, false, nil
	}
	last := hist[len(hist)-1]
	if j.Outcome == "succeeded" && !last.answered() {
		// It ran and was paid for. Only the researcher can want it once more.
		return State{State: "unverified", Detail: "這個回合已確認執行過，但沒有保存回覆，不會自動重發。需要重做時請續接到新任務", Job: j.ID}, false, nil
	}
	if last.answered() || retry {
		return State{}, true, nil
	}
	detail := j.Note
	if j.HeldBy() != nil {
		detail = "这一步曾被暂缓或否决拦下，没有送出。那个决定已撤回，可以让任务继续"
	} else if j.Receipt != nil {
		detail = j.Receipt.Reason
	}
	state := j.Outcome
	if j.Exec == "abandoned" {
		state = "stopped"
	}
	if j.HeldBy() != nil {
		state = "blocked"
	}
	return State{State: state, Detail: detail, Job: j.ID}, false, nil
}

// answer continues the parked turn. Its content is composed only now.
func (r *Runner) answer(ctx context.Context, spec Spec, t jobs.Task, done []turnState, j *jobs.Job) (State, bool, error) {
	m, inputs, e := r.next(spec, t, done)
	if e == nil {
		var content jobs.Binding
		if content, e = r.compose(spec, t, j.RequestID, len(done)-skipped(r, t.ID)+1, m, inputs); e == nil {
			b := j.Binding
			b.GrantNonceSHA256 = ""
			b.ContextID, b.ContextSHA256, b.Args = content.ContextID, content.ContextSHA256, content.Args
			_, e = r.s.AwaitResearcher(b, done[len(done)-1].job.ID, r.Deliver(ctx))
		}
	}
	st, e := r.refusedState(t, e)
	return st, false, e
}

var errAdvancing = fmt.Errorf("任務正在另一個進程中推進，請稍後再批准：%w", jobs.ErrConflict)

// open reports a call, or work that it asked for, which has not ended. Nothing
// that depends on its result may go on before.
func (r *Runner) open(spec Spec, x turnState) (State, error) {
	for _, c := range x.calls {
		if c.job == nil {
			continue
		}
		work := []*jobs.Job{c.job}
		for _, kind := range []string{"preview", "run"} {
			child, e := r.child(spec, c.job, kind)
			if e != nil {
				return State{}, e
			}
			work = append(work, child)
		}
		for _, j := range work {
			switch {
			case j == nil:
			case j.Exec == "unverified":
				return State{State: "unverified", Detail: "無法確認這個步驟的結果，不會引用，也不會重跑", Job: j.ID}, nil
			case j.Terminal():
			case j.Exec == "registered" && j.Waiting != "":
				return State{State: "waiting", Waiting: string(j.Waiting), Job: j.ID}, nil
			default:
				return State{State: "running", Job: j.ID}, nil
			}
		}
	}
	return State{}, nil
}

// Approve records the researcher's decision on work that a risk holds up. The
// policy package has the independent review and checks everything again. The
// same job then goes on with the request that it was registered with.
func (r *Runner) Approve(ctx context.Context, id string, c policy.Checks, approved bool, reason string) (*jobs.Job, error) {
	j, e := r.s.Get(id)
	if e != nil {
		return nil, e
	}
	release, ok, e := r.lease(j.TaskID)
	if e != nil {
		return nil, e
	}
	if !ok {
		return nil, errAdvancing
	}
	defer release()
	if j.Kind == "preview" || j.Kind == "run" {
		return policy.Resume(r.s, id, c, approved, reason)
	}
	if j.Kind == "model_turn" {
		spec, _, e := r.spec(j.TaskID)
		if e == nil {
			e = r.standing(spec, j)
		}
		if e != nil {
			return nil, e
		}
		return policy.ResumeExternal(r.s, id, c, approved, reason, r.Deliver(ctx))
	}
	if spec, t, x, e := r.again(j); approved && e == nil && x.reason == "" {
		if e = r.clear(spec, t, r.report(spec, j.Tool, x), asIs); e != nil {
			return nil, e
		}
	}
	return policy.ResumeExternal(r.s, id, c, approved, reason, func(j *jobs.Job) error { return r.repeat(ctx, j) })
}

// again plans a call that waited, from the reply that asked for it.
func (r *Runner) again(j *jobs.Job) (spec Spec, t jobs.Task, x plannedCall, e error) {
	if spec, t, e = r.spec(j.TaskID); e != nil {
		return spec, t, x, e
	}
	asked, e := r.s.Get(j.Parent)
	if e != nil {
		return spec, t, x, e
	}
	_, turn, e := r.s.Turn(asked)
	if e != nil {
		return spec, t, x, e
	}
	i := slices.IndexFunc(turn.Response.ToolCalls, func(c jobs.ToolCall) bool { return c.ID == j.CallID })
	if i < 0 || hash(turn.Response.ToolCalls[i].Arguments) != j.ArgumentsSHA256 {
		return spec, t, x, jobs.ErrUnverified
	}
	x, e = r.plan(spec, t, turn.Response.ToolCalls[i], false)
	return spec, t, x, e
}

// repeat carries out a call that waited.
func (r *Runner) repeat(ctx context.Context, j *jobs.Job) error {
	e := func() error {
		spec, t, x, e := r.again(j)
		if e != nil {
			return e
		}
		if x.reason != "" || len(x.required) > 0 || x.proposal != nil && x.proposal.ContentSHA256 != j.ContentSHA256 {
			return policy.ErrDenied
		}
		return r.execute(ctx, spec, t, j, x)
	}()
	if now, err := r.s.Get(j.ID); e != nil && err == nil && now.Exec == "intent" {
		return errors.Join(e, r.abandon(j.ID, "批准後的核對未通過，沒有執行"))
	}
	return e
}

// abandon closes work that this process knows it never started.
func (r *Runner) abandon(id, reason string) error {
	return errors.Join(r.s.Lost(id), r.s.Resolve(id, jobs.Resolution{Outcome: "abandoned", Reason: reason}))
}

// after decides what follows a complete reply and its tool calls.
func (r *Runner) after(ctx context.Context, spec Spec, t jobs.Task, hist []turnState, x turnState) (State, error) {
	if st, e := r.open(spec, x); e != nil || st.State != "" {
		return st, e
	}
	inputs, e := r.fresh(t.ID, hist)
	if e != nil {
		return State{}, e
	}
	call, e := r.waitsForRun(spec, x)
	if e != nil {
		return State{}, e
	}
	if call != "" && len(inputs) == 0 {
		return State{State: "waiting", Waiting: "authorization", Job: call}, nil
	}
	met, e := r.met(spec, t, hist)
	if e != nil {
		return State{}, e
	}
	ask, e := r.asks(x, met)
	if e != nil {
		return State{}, e
	}
	if !ask {
		if len(x.turn.Response.ToolCalls) == 0 && len(inputs) == 0 {
			return State{State: "completed", Detail: "已有核驗過的派生運行，等待研究者決定是否採納"}, nil
		}
		return State{}, nil
	}
	if st, e := r.limited(spec, hist); e != nil || st.State != "" {
		return st, e
	}
	origin, e := r.step(t, hist)
	if e != nil {
		return State{}, e
	}
	b, e := r.turnBinding(spec, t, len(hist)+1, origin)
	if e != nil {
		return State{}, e
	}
	if _, e = r.s.AwaitResearcher(b, x.job.ID, nil); e != nil {
		return State{}, e
	}
	return State{Detail: "continue"}, nil
}
