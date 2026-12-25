package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

const system = "你协助一位社会科学研究者核对数据清洗。你只能通过列出的工具提出请求，由本机程序执行并核对。" +
	"你不能授权运行，也不能采纳结论。没有工具回执时，不要声称已经运行。" +
	"每条消息的第一部分是程序的说明，按段号解释第二部分 JSON 数组中的各段。引用较早的方案或运行时使用对应调用的 job_id。"

// These two replace a restricted fragment and unreadable arguments.
const (
	hidden = "[已隐去]"
	lost   = `{"hidden":true}`
)

type callState struct {
	call jobs.ToolCall
	job  *jobs.Job
}
type turnState struct {
	n     int
	job   *jobs.Job
	turn  *jobs.Turn
	calls []callState
}

// bound is what a turn's binding records besides the egress record.
type bound struct {
	Request string   `json:"request_sha256"`
	Inputs  []string `json:"inputs"`
	// Reads are the readings whose numbers the request carries.
	Reads []reading `json:"reads,omitempty"`
	// Shown is what a discussion let this turn see of its materials.
	Shown *Shown `json:"shown,omitempty"`
}

func (t turnState) inputs() []string {
	var b bound
	json.Unmarshal(t.job.Args, &b)
	return b.Inputs
}

// Sent reports a turn whose request left this machine, or may have.
func (v TurnView) Sent() bool {
	return v.Exec == "started" || v.Exec == "unverified" || v.Exec == "exited" && v.Outcome != "blocked" && v.Outcome != "stopped" && v.Outcome != "abandoned"
}

func (t turnState) shown() *Shown {
	var b bound
	json.Unmarshal(t.job.Args, &b)
	return b.Shown
}

// told reports that a turn says which words it answered, and which complete copy it
// read if it read one. Without that nobody would miss them.
func (t turnState) told() bool {
	var b bound
	if json.Unmarshal(t.job.Args, &b) != nil || b.Inputs == nil {
		return false
	}
	full := b.Shown != nil && b.Shown.Level == "full"
	return b.Shown == nil || full == (b.Shown.Copy != "") && full == (b.Shown.CopySHA256 != "")
}

// answered reports a turn whose saved reply belongs to the conversation.
func (t turnState) answered() bool { return t.turn != nil && t.job.Outcome == "succeeded" }

func turnBase(spec Spec, n int) string { return fmt.Sprintf("%s-turn-%d", spec.TaskID, n) }
func (r *Runner) turnName(spec Spec, n int) (string, error) {
	return r.name(spec, turnBase(spec, n))
}

// history reads the turns and their calls back from the job store.
func (r *Runner) history(task string) ([]turnState, error) {
	spec, _, e := r.spec(task)
	if e != nil {
		return nil, e
	}
	var out []turnState
	for n := 1; ; n++ {
		j, e := r.saved(turnBase(spec, n))
		if errors.Is(e, os.ErrNotExist) {
			return out, nil
		}
		if e != nil {
			return nil, e
		}
		x := turnState{n: n, job: j}
		if spec.Discussion && (TurnView{Exec: j.Exec, Outcome: j.Outcome}).Sent() && !x.told() {
			return nil, Broken("jobs/"+j.ID+"/job.json", j.ID, nil)
		}
		if j.Exec == "exited" && j.Receipt != nil && j.Receipt.ReplySHA256 != "" {
			_, t, e := r.s.Turn(j)
			if e != nil {
				return nil, Broken("tasks/"+task+"/turns/"+j.ID+".json", j.ID, e)
			}
			x.turn = &t
			for _, c := range t.Response.ToolCalls {
				call, e := r.saved(callBase(j, c.ID))
				if e != nil && !errors.Is(e, os.ErrNotExist) {
					return nil, e
				}
				x.calls = append(x.calls, callState{c, call})
			}
		}
		out = append(out, x)
	}
}

// message collects the numbered parts of one request. Lines are constants of
// this program with counters and job ids. The parts are egress references.
type message struct {
	lines []string
	refs  []egress.Reference
	reads []reading
	shown *Shown
}

// reading is what a grant to read has to cover.
type reading struct {
	Tool string `json:"tool"`
	Run  string `json:"run"`
}

// report adds published numbers.
func (m *message) report(x reading, id, line string) {
	m.part(egress.Reference{Kind: "published", ID: id}, "%s", line)
	if !slices.Contains(m.reads, x) {
		m.reads = append(m.reads, x)
	}
}

func (m *message) part(ref egress.Reference, format string, a ...any) {
	m.refs = append(m.refs, ref)
	m.lines = append(m.lines, fmt.Sprintf("第 %d 段：", len(m.refs))+fmt.Sprintf(format, a...))
}
func (m *message) line(format string, a ...any) {
	m.lines = append(m.lines, fmt.Sprintf(format, a...))
}
func (m *message) status(id, format string, a ...any) {
	m.part(egress.Reference{Kind: "status", ID: id}, format, a...)
}

// turns adds what the model said and what the program found, in order.
func (r *Runner) turns(m *message, spec Spec, t jobs.Task, hist []turnState) error {
	a, e := r.access(spec, t)
	if e != nil {
		return e
	}
	excerpt := a.Level == "excerpt"
	may := map[reading]bool{}
	for _, x := range hist {
		if !x.answered() {
			continue
		}
		for _, id := range x.inputs() {
			m.part(egress.Reference{Kind: "input", ID: id, TaskID: t.ID}, "研究者说明。")
		}
		withheld, e := r.withheld(m, spec, a, x)
		if e != nil {
			return e
		}
		if withheld {
			m.line("你第 %d 回合的回复已省略（外发级别）。", x.n)
		} else {
			m.part(egress.Reference{Kind: "reply", ID: x.job.ID}, "你第 %d 回合的回复。", x.n)
		}
		if len(x.turn.Redacted) > 0 {
			m.line("该回复中的受限片段已隐去，不得再次引用。")
		}
		for i, c := range x.calls {
			if c.job == nil || slices.ContainsFunc(x.calls[:i], func(o callState) bool { return o.call.ID == c.call.ID }) {
				continue
			}
			res, e := r.result(c.job)
			if e != nil {
				return e
			}
			line := "工具 " + c.job.Tool + " 的状态。"
			if res.Proposal != "" && c.job.Tool == "propose" && res.Outcome == "succeeded" {
				line += "proposal 已登记，用这一段的 job_id 引用。"
			}
			if reasons[res.Reason] != "" {
				line += reasons[res.Reason] + "。"
			}
			m.status(c.job.ID, "%s", line)
			for _, kind := range []string{"preview", "run"} {
				child, e := r.child(spec, c.job, kind)
				if e != nil {
					return e
				}
				if child != nil {
					m.status(child.ID, "%s", map[string]string{"preview": "该方案 preview 的执行状态。", "run": "该请求的正式 run 的执行状态。用请求试跑的 job_id 引用。"}[kind])
				}
			}
			if res.Published != "" && res.Outcome == "succeeded" && withheld {
				m.line("这个工具读到的统计已省略（外发级别）。")
			} else if res.Published != "" && res.Outcome == "succeeded" {
				seen := reading{c.job.Tool, res.Report.Run}
				if _, known := may[seen]; !known {
					if may[seen], e = r.readable(spec, t, seen); e != nil {
						return e
					}
				}
				if !may[seen] {
					m.line("这个工具读到的统计现在不能提供给你。")
					continue
				}
				line := "由封存运行重算的统计。"
				if c.job.Tool == "contrast" {
					line = "与基准的对照：coefficient 是这次运行的 estimate，added 与 removed 是相对基准的成员计数。"
				}
				m.report(seen, res.Published, line)
				if c.job.Tool == "describe_unit" && excerpt {
					m.part(egress.Reference{Kind: "copy", Seed: t.ID}, "可见副本：只有获准记录的原文与标签为真，其余单元格都是替代值。")
					excerpt = false
				}
			}
		}
	}
	return nil
}

// envelope is the saved request of a turn. The content itself stays in the
// egress copy, and the binding holds the digest of the complete body.
type envelope struct {
	Schema    string `json:"schema"`
	ContextID string `json:"context_id"`
	// CopyID is a complete copy that goes along as a message of its own.
	CopyID  string        `json:"copy_id,omitempty"`
	Request model.Request `json:"request"`
}

func envelopeFile(task, id string) string { return "tasks/" + task + "/requests/" + id + ".json" }

// body rebuilds the exact request from saved files.
func (r *Runner) body(spec Spec, p model.Provider, id string) (model.Request, []byte, error) {
	var x envelope
	if e := load(r.s, envelopeFile(spec.TaskID, id), &x); e != nil {
		return x.Request, nil, e
	}
	for _, id := range []string{id, x.CopyID} {
		if id == "" {
			continue
		}
		content, e := r.s.Root.ReadFile("egress/" + id + "/content.json")
		if e != nil {
			return x.Request, nil, e
		}
		x.Request.Messages = append(x.Request.Messages, string(content))
	}
	raw, e := p.Body(x.Request)
	return x.Request, raw, e
}

// compose stages the content, builds the whole request, checks it, and returns
// a binding that pins both. Nothing changes the request afterwards.
func (r *Runner) compose(spec Spec, t jobs.Task, request string, turn int, m message, inputs []string) (b jobs.Binding, e error) {
	a, e := r.access(spec, t)
	if e != nil {
		return b, e
	}
	c, e := r.catalog(spec)
	if e != nil {
		return b, e
	}
	p, e := r.Provider(spec.Settings)
	if e != nil {
		return b, e
	}
	secret, e := spec.Settings.Secret()
	if e != nil {
		return b, e
	}
	// A crash can leave content that no job took. If something is added before
	// the next attempt, that is another delivery and needs another name. The name is
	// that of the task as it was stored, so that content from before the kind of a study
	// was recorded is found again.
	var stored jobs.Task
	if e = load(r.s, "tasks/"+t.ID+"/task.json", &stored); e != nil {
		return b, e
	}
	named := a
	named.Synthetic = stored.Synthetic
	draft, _ := json.Marshal([]any{named, m.refs})
	b.ContextID = fmt.Sprintf("ctx-%s-v%d-%s", request, a.PolicyVersion, Letters(string(draft))[:16])
	record, e := c.Stage(r.s, b.ContextID, a, m.refs, secret)
	if e != nil {
		return b, e
	}
	b.ContextSHA256 = record.SHA256
	if m.shown != nil && m.shown.Level == "full" {
		copied, e := r.whole(c, t, a, secret)
		if e != nil {
			return b, e
		}
		m.shown.Copy, m.shown.CopySHA256 = copied.ID, copied.SHA256
	}
	x := envelope{Schema: "ariadne.model-request/v1", ContextID: b.ContextID, Request: model.Request{System: system, Tools: toolsOf(spec), Turn: turn, Messages: []string{strings.Join(m.lines, "\n")}}}
	if m.shown != nil {
		x.CopyID = m.shown.Copy
	}
	if e = r.s.Locked(func() error { return r.s.SaveLocked(envelopeFile(t.ID, b.ContextID), x) }); e != nil {
		return b, e
	}
	q, body, e := r.body(spec, p, b.ContextID)
	if e != nil {
		return b, e
	}
	// Stage has checked the content itself. The complete body is checked again,
	// except around a copy: escaped into one line, its columns and numbers look
	// like a row of the records.
	checked, copies := body, 0
	if x.CopyID != "" {
		copies++
	}
	if slices.ContainsFunc(m.refs, func(x egress.Reference) bool { return x.Kind == "copy" }) {
		copies++
	}
	if copies > 0 {
		q.Messages = q.Messages[:len(q.Messages)-copies]
		if checked, e = p.Body(q); e != nil {
			return b, e
		}
	}
	if e = errors.Join(withoutSecret(spec.Settings, string(body)), c.Check(r.s, a, checked)); e != nil {
		return b, e
	}
	if inputs == nil {
		inputs = []string{}
	}
	b.Args, e = json.Marshal(bound{hash(body), inputs, m.reads, m.shown})
	return b, e
}

// turnBinding is the part of a turn that is known before its content.
func (r *Runner) turnBinding(spec Spec, t jobs.Task, n int, origin string) (jobs.Binding, error) {
	b := jobs.Binding{Kind: "model_turn", TaskID: t.ID, StepKey: fmt.Sprintf("turn-%d", n), OriginStep: origin, Executor: spec.Executor}
	var e error
	if b.RequestID, e = r.turnName(spec, n); e != nil {
		return b, e
	}
	b.GrantIDs, b.PolicyVersion, e = r.grants(t, spec.Executor, "model_call")
	return b, e
}

// Deliver sends the pinned request of a turn. It is the callback for every
// path that lets a waiting turn continue.
func (r *Runner) Deliver(ctx context.Context) func(*jobs.Job) error {
	return func(j *jobs.Job) error {
		ctx, cancel := context.WithTimeout(ctx, turnSeconds*time.Second)
		defer cancel()
		answered, e := r.launch(ctx, j)
		if e != nil {
			// Nothing was sent. The next attempt composes its own content.
			return errors.Join(e, r.abandon(j.ID, "發送前的最後復核未通過，沒有發送"))
		}
		got, e := answered()
		spec, t, bad := r.spec(j.TaskID)
		if bad != nil {
			return bad
		}
		return r.receive(spec, t, j, got, e)
	}
}

// launch repeats the disclosure and policy checks and starts the request in the
// same step under dispatch.lock. A withdrawal is either seen here or comes
// after the start. An error means that nothing was sent.
func (r *Runner) launch(ctx context.Context, j *jobs.Job) (func() (model.Response, error), error) {
	spec, t, e := r.spec(j.TaskID)
	if e != nil {
		return nil, e
	}
	p, e := r.Provider(spec.Settings)
	if e != nil {
		return nil, e
	}
	q, body, e := r.body(spec, p, j.ContextID)
	if e != nil {
		return nil, e
	}
	var b bound
	if json.Unmarshal(j.Args, &b) != nil || b.Request != hash(body) {
		return nil, jobs.ErrUnverified
	}
	c, e := r.catalog(spec)
	if e != nil {
		return nil, e
	}
	if e = r.s.Boundary("turn-launch"); e != nil {
		return nil, e
	}
	if e = r.standing(spec, j); e != nil {
		return nil, e
	}
	var answered func() (model.Response, error)
	e = r.s.Locked(func() error {
		now, e := r.s.Get(j.ID)
		if e != nil {
			return e
		}
		if now.Exec != "intent" || r.s.CheckPrice == nil {
			return policy.ErrDenied
		}
		if e = r.s.StoppedLocked(now); e != nil {
			return fmt.Errorf("%w: %w", policy.ErrDenied, e)
		}
		if e = errors.Join(r.s.TakenLocked(now), r.waits(spec), known(r.s, now.Executor)); e != nil {
			return e
		}
		if _, e = r.pinned(spec, now); e != nil {
			return e
		}
		sent, e := c.Standing(r.s, now.ContextID, now.ContextSHA256)
		if e != nil {
			return e
		}
		// Standing gives an earlier receipt the kind of the run that it was made from.
		if sent.Study != t.Study || sent.Synthetic != t.Synthetic || sent.Channel != t.Channel || sent.Recipient != now.Executor {
			return egress.ErrRestricted
		}
		if x := b.Shown; x != nil && x.Copy != "" {
			whole, e := c.Standing(r.s, x.Copy, x.CopySHA256)
			if e != nil {
				return e
			}
			if whole.Study != t.Study || whole.Synthetic != t.Synthetic || whole.Channel != t.Channel || whole.Recipient != now.Executor {
				return egress.ErrRestricted
			}
		}
		for _, x := range b.Reads {
			if ok, e := r.readableLocked(spec, t, x); e != nil {
				return e
			} else if !ok {
				return policy.ErrDenied
			}
		}
		if e = r.s.CheckPrice(now); e != nil {
			return e
		}
		if e = r.within(spec, now); e != nil {
			return e
		}
		answered = egress.Start(ctx, func(ctx context.Context) (model.Response, error) { return p.Send(ctx, q) })
		return nil
	})
	if answered != nil {
		return answered, nil
	}
	return nil, e
}

func committed(s *jobs.Store, id string) (int64, error) {
	var c budget.Commitment
	e := load(s, "jobs/"+id+"/commitment.json", &c)
	if errors.Is(e, os.ErrNotExist) {
		e = nil
	}
	return c.Amount, e
}

// spent adds what the turns cost and what those without a bill still hold.
func (r *Runner) spent(hist []turnState) (settled, held int64, open int, e error) {
	for _, x := range hist {
		switch {
		case x.job.NeverRan() || x.job.Unstarted():
		case x.job.CostState == "settled":
			settled += x.job.Cost
		default:
			n, e := committed(r.s, x.job.ID)
			if e != nil {
				return 0, 0, 0, e
			}
			held += n
			open++
		}
	}
	return settled, held, open, nil
}

// within refuses a turn that could take the task over its own limit. What the
// turn reserved is included, also when a researcher confirmed another price.
func (r *Runner) within(spec Spec, j *jobs.Job) error {
	if spec.Limits.Cost == 0 {
		return nil
	}
	hist, e := r.history(j.TaskID)
	if e != nil {
		return e
	}
	settled, held, _, e := r.spent(hist)
	if e == nil && settled+held > spec.Limits.Cost {
		e = fmt.Errorf("%w：任務已用 %d，連同預留的 %d 超過上限 %d", budget.ErrLimit, settled, held, spec.Limits.Cost)
	}
	return e
}

// spoiled reports a call that lost a part of its arguments.
func spoiled(c jobs.ToolCall) bool {
	return strings.Contains(string(c.Arguments), hidden) || string(c.Arguments) == lost
}

// billed is the name under which a request is kept, to match it to a bill. The
// provider makes it up, so it can contain a record key by chance. Then a name
// made from it stands in, and the reply that was paid for is not lost.
func billed(id string, safe func(string) bool) string {
	if strings.TrimSpace(id) != "" && !safe(id) {
		id = "hidden-" + Letters(id)
	}
	if strings.TrimSpace(id) == "" || !safe(id) {
		return ""
	}
	return id
}

// receive keeps the reply. The order lets recovery continue after each step:
// accepted, identity evidence, saved reply, receipt, usage.
func (r *Runner) receive(spec Spec, t jobs.Task, j *jobs.Job, got model.Response, failure error) error {
	safe := func(s string) bool { return r.check(spec, t, s) == nil }
	if a, e := r.access(spec, t); e != nil || a.Level == "summary" {
		// The access can be gone by now. The strictest rule needs none.
		c, e := r.catalog(spec)
		if e != nil {
			return e
		}
		safe = func(s string) bool { return s == "" || c.Log([]byte(s)) != "" }
	}
	got.RequestID = billed(got.RequestID, safe)
	var refused *model.StatusError
	if errors.As(failure, &refused) && billed(refused.RequestID, safe) != "" {
		return errors.Join(r.s.Accept(j.ID, billed(refused.RequestID, safe)), r.s.FinishExternal(j.ID, jobs.Receipt{Outcome: "failed", Reason: fmt.Sprintf("provider_status_%d", refused.Code)}))
	}
	if errors.Is(failure, model.ErrScript) {
		return errors.Join(r.s.Lost(j.ID), failure)
	}
	if failure != nil {
		return r.s.Lost(j.ID)
	}
	// Who answered is known even if the reply cannot be matched to a bill.
	if got.Model == "" || !safe(got.Model) {
		got.Model = "unknown"
	}
	taken := r.s.Lost
	if got.RequestID != "" {
		taken = func(id string) error { return r.s.Accept(id, got.RequestID) }
	}
	if e := errors.Join(taken(j.ID), r.identify(spec, got.Model)); e != nil {
		return e
	}
	if now, e := r.s.Get(j.ID); e != nil || now.Exec != "started" {
		return e
	}
	if got.Cut {
		// A part is no answer. It was paid for, and the step stays open.
		e := r.s.FinishExternal(j.ID, jobs.Receipt{Outcome: "failed", Reason: "reply_incomplete"})
		if e == nil && got.Usage != nil {
			e = r.s.Settle(j.ID, got.RequestID, *got.Usage)
		}
		return e
	}
	turn := jobs.Turn{Schema: "ariadne.turn/v1", JobID: j.ID, TaskID: j.TaskID, RequestID: j.RequestID, ContextID: j.ContextID, ContextSHA256: j.ContextSHA256, Channel: t.Channel, Usage: got.Usage, Provider: got.RequestID, At: time.Now().UTC()}
	turn.Model.Requested, turn.Model.Reported = spec.Settings.Model.Name, got.Model
	turn.Response, turn.Redacted = clean(jobs.Response{Text: got.Text, ToolCalls: got.ToolCalls}, safe)
	raw, e := json.Marshal(turn)
	if e != nil {
		return e
	}
	if e = r.s.Boundary("turn-accepted"); e != nil {
		return e
	}
	if e = r.writeOnce("tasks/"+t.ID+"/turns/"+j.ID+".json", raw); e != nil {
		return e
	}
	if e = r.s.Boundary("turn-saved"); e != nil {
		return e
	}
	started, e := r.s.Get(j.ID)
	if e != nil {
		return e
	}
	saved, _, e := r.s.Turn(started)
	if e != nil {
		return e
	}
	if e = r.s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded", ReplySHA256: hash(saved)}); e != nil {
		return e
	}
	if e = r.s.Boundary("turn-received"); e != nil || got.Usage == nil {
		return e
	}
	return r.s.Settle(j.ID, got.RequestID, *got.Usage)
}

func (r *Runner) writeOnce(name string, raw []byte) error {
	if e := r.s.Root.MkdirAll(path.Dir(name), 0700); e != nil {
		return e
	}
	f, e := r.s.Root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(raw)
	if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
		return e
	}
	d, e := r.s.Root.Open(path.Dir(name))
	if e != nil {
		return e
	}
	return errors.Join(d.Sync(), d.Close())
}

const (
	inText  = "restricted_text"
	inCalls = "restricted_arguments"
)

// clean hides restricted fragments. A call with a hidden fragment keeps its id
// and name, and is refused later because its arguments are not the original.
func clean(in jobs.Response, safe func(string) bool) (jobs.Response, []jobs.Redaction) {
	out := jobs.Response{ToolCalls: []jobs.ToolCall{}}
	count := map[string]int{}
	var n int
	out.Text, n = hide(in.Text, safe)
	count[inText] += n
	for _, c := range in.ToolCalls {
		if strings.TrimSpace(c.ID) == "" || !safe(c.ID) {
			// The same id gets the same name, so a repeated one is still found.
			first := slices.IndexFunc(in.ToolCalls, func(o jobs.ToolCall) bool { return strings.TrimSpace(o.ID) == strings.TrimSpace(c.ID) })
			c.ID = fmt.Sprintf("hidden-%s", Letters(fmt.Sprint(first))[:8])
			count[inCalls]++
		}
		if c.Name == "" || !safe(c.Name) {
			c.Name = "hidden"
			count[inCalls]++
		}
		if !safe(string(c.Arguments)) {
			var v any
			json.Unmarshal(c.Arguments, &v)
			n = 0
			v = walk(v, func(s string) string {
				s, k := hide(s, safe)
				n += k
				return s
			})
			c.Arguments, _ = json.Marshal(v)
			if n == 0 || !safe(string(c.Arguments)) {
				c.Arguments, n = json.RawMessage(lost), max(n, 1)
			}
			count[inCalls] += n
		}
		out.ToolCalls = append(out.ToolCalls, c)
	}
	// Fragments can also be divided between the text and the calls.
	if raw, _ := json.Marshal(out); !safe(string(raw)) {
		out.Text = hidden
		count[inText]++
		for i := range out.ToolCalls {
			out.ToolCalls[i].Arguments = json.RawMessage(lost)
			count[inCalls]++
		}
	}
	var list []jobs.Redaction
	for _, reason := range []string{inText, inCalls} {
		if count[reason] > 0 {
			list = append(list, jobs.Redaction{Reason: reason, Count: count[reason]})
		}
	}
	return out, list
}
func walk(v any, fn func(string) string) any {
	switch x := v.(type) {
	case string:
		return fn(x)
	case []any:
		for i := range x {
			x[i] = walk(x[i], fn)
		}
	case map[string]any:
		out := map[string]any{}
		for k, y := range x {
			out[fn(k)] = walk(y, fn)
		}
		return out
	}
	return v
}

// hide replaces each run of overlapping restricted windows by one mark.
func hide(s string, safe func(string) bool) (string, int) {
	if s == "" || safe(s) {
		return s, 0
	}
	rs := []rune(s)
	// window finds the first shortest restricted part at or after from.
	window := func(from int) (int, int, bool) {
		if from >= len(rs) || safe(string(rs[from:])) {
			return 0, 0, false
		}
		end := from + 1 + sort.Search(len(rs)-from-1, func(i int) bool { return !safe(string(rs[from : from+1+i])) })
		start := from + sort.Search(end-from-1, func(i int) bool { return safe(string(rs[from+i+1 : end])) })
		return start, end, true
	}
	var out strings.Builder
	n, at := 0, 0
	for start, end, ok := window(0); ok; {
		next, last, more := window(start + 1)
		for more && next <= end {
			end = max(end, last)
			next, last, more = window(next + 1)
		}
		out.WriteString(string(rs[at:start]) + hidden)
		at, n = end, n+1
		start, end, ok = next, last, more
	}
	out.WriteString(string(rs[at:]))
	if n == 0 || !safe(out.String()) {
		return hidden, max(n, 1)
	}
	return out.String(), n
}

// identify compares the reported model with the requested one. A difference
// makes the model of this identity unknown before the reply is kept.
func (r *Runner) identify(spec Spec, reported string) error {
	x, e := r.executor(spec.Settings)
	if e != nil {
		return e
	}
	actual := x.Model
	if reported != actual.Name {
		actual = policy.Model{Vendor: "unknown", Name: reported, Version: "unknown"}
	}
	id, e := policy.Identify(x, actual, nil)
	if e != nil {
		return e
	}
	return r.s.Locked(func() error {
		a, e := loadAccess(r.s, spec.Settings.ID, spec.Executor)
		if e != nil {
			return e
		}
		if a.Identity != nil && a.Identity.Executor.Model.Name == "unknown" {
			return nil
		}
		if a.Identity != nil && a.Identity.Reported == id.Reported {
			return nil
		}
		a.Identity = &id
		if id.Executor.Model.Name == "unknown" {
			a.SamplePassed = missing(stepSample, "實際模型與指定的不同，或沒有回報")
		}
		return saveAccess(r.s, a)
	})
}

// TurnView lists one turn with its state, for people and for later tools.
type TurnView struct {
	N         int              `json:"n"`
	JobID     string           `json:"job_id"`
	RequestID string           `json:"request_id"`
	Exec      string           `json:"exec"`
	Outcome   string           `json:"outcome"`
	Waiting   jobs.Wait        `json:"waiting"`
	CostState string           `json:"cost_state"`
	Cost      int64            `json:"cost"`
	Usage     *int64           `json:"usage"`
	Egress    string           `json:"egress_id"`
	SHA256    string           `json:"context_sha256"`
	Reply     string           `json:"reply_sha256,omitempty"`
	Text      string           `json:"text,omitempty"` // what the model says, which is no evidence
	Requested string           `json:"model_requested,omitempty"`
	Reported  string           `json:"model_reported,omitempty"`
	Redacted  []jobs.Redaction `json:"redacted,omitempty"`
	Inputs    []string         `json:"inputs"`
	Calls     []CallView       `json:"calls"`
	Shown     *Shown           `json:"shown,omitempty"`
}
type CallView struct {
	Result
	CallID    string `json:"call_id"`
	Exec      string `json:"exec"`
	Origin    string `json:"origin_step"`
	PreviewID string `json:"preview_job,omitempty"`
	RunJob    string `json:"run_job,omitempty"`
	Run       string `json:"run,omitempty"`
}

// Turns lists the turns of a task with their states and tool calls.
func (r *Runner) Turns(task string) ([]TurnView, error) {
	spec, _, e := r.spec(task)
	if e != nil {
		return nil, e
	}
	hist, e := r.history(task)
	if e != nil {
		return nil, e
	}
	out := []TurnView{}
	for _, x := range hist {
		j := x.job
		v := TurnView{N: x.n, JobID: j.ID, RequestID: j.RequestID, Exec: j.Exec, Outcome: j.Outcome, Waiting: j.Waiting, CostState: j.CostState, Cost: j.Cost, Egress: j.ContextID, SHA256: j.ContextSHA256, Inputs: x.inputs(), Calls: []CallView{}, Shown: x.shown()}
		if x.turn != nil {
			v.Usage, v.Reply, v.Redacted = x.turn.Usage, j.Receipt.ReplySHA256, x.turn.Redacted
			v.Text = x.turn.Response.Text
			v.Requested, v.Reported = x.turn.Model.Requested, x.turn.Model.Reported
		}
		for _, c := range x.calls {
			if c.job == nil {
				continue
			}
			res, e := r.result(c.job)
			if e != nil {
				return nil, e
			}
			y := CallView{Result: res, CallID: c.call.ID, Exec: c.job.Exec, Origin: c.job.OriginStep}
			preview, e := r.child(spec, c.job, "preview")
			if e != nil {
				return nil, e
			}
			if preview != nil {
				y.PreviewID = preview.ID
			}
			run, e := r.child(spec, c.job, "run")
			if e != nil {
				return nil, e
			}
			if run != nil {
				y.RunJob = run.ID
				if run.Receipt != nil {
					y.Run = run.Receipt.Run
				}
			}
			if !slices.ContainsFunc(v.Calls, func(z CallView) bool { return z.JobID == y.JobID }) {
				v.Calls = append(v.Calls, y)
			}
		}
		out = append(out, v)
	}
	return out, nil
}
