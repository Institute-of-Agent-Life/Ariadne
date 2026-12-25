package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

// Handoff is everything that a continued task receives. It holds references
// and codes only, so nothing that was said in the old task can travel along.
type Handoff struct {
	Schema string `json:"schema"`
	From   string `json:"from_task"`
	// Origin is the logical step that the new task takes over.
	Origin    string   `json:"origin_step"`
	LastStep  string   `json:"last_step,omitempty"`
	LastTurn  string   `json:"last_turn,omitempty"`
	Facts     []Fact   `json:"facts"`
	Open      []string `json:"disagreements"`
	Gaps      []string `json:"gaps"`
	Unsettled []string `json:"unverified,omitempty"`
	Forbidden []string `json:"forbidden"`
	// Returned are the takeovers that the researcher ended. The new task gets
	// their decisions as inputs, which pass the usual checks.
	Returned []Returned `json:"returned,omitempty"`
}

type Returned struct {
	Takeover string `json:"takeover_id"`
	Withheld bool   `json:"withheld,omitempty"` // this channel may not read it
}

// Fact points to a finished job. A report is computed again from the archive
// for the new recipient.
type Fact struct {
	Job    string         `json:"job_id"`
	Kind   string         `json:"kind"`
	Run    string         `json:"run,omitempty"`
	Report *egress.Report `json:"report,omitempty"`
}

var gaps = map[string]string{
	"plan":      "还没有登记方案",
	"preview":   "还没有完整的 preview",
	"execution": "没有正式 run 的回执",
	"contrast":  "没有与基准的对照",
	"review":    "没有内容复核",
	"adoption":  "上一任务自己的结果还没有被采纳",
}
var forbidden = map[string]string{
	"authorize": "不能自行授权",
	"adopt":     "不能自行采纳",
	"widen":     "不能扩大研究者给定的范围",
	"repeat":    "不能重发状态未核实的步骤",
}

var errProgress = fmt.Errorf("來源任務在交接期間又有進展，請用新的請求號交接：%w", jobs.ErrConflict)
var errBusy = fmt.Errorf("來源任務還有步驟在進行，請等它結束再交接：%w", jobs.ErrConflict)

func handoffFile(task string) string { return "tasks/" + task + "/handoff.json" }

// The new task may start once this file exists. That the source has ended does
// not tell: a researcher can end it too, after more steps.
func handedFile(task string) string { return "tasks/" + task + "/handed.json" }
func (r *Runner) handed(task string) bool {
	_, e := r.s.Root.Lstat(handedFile(task))
	return e == nil
}
func (r *Runner) handoff(task string) (Handoff, error) {
	var h Handoff
	e := load(r.s, handoffFile(task), &h)
	if e == nil && h.Schema != "ariadne.handoff/v1" {
		e = jobs.ErrUnverified
	}
	return h, e
}

// Continue ends a task and starts a new one on another channel. The new task
// starts from the handoff alone. The old one is held still while its state is
// read, and ends only after the new one was stored.
func (r *Runner) Continue(from string, q Request) (string, error) {
	old, t, e := r.spec(from)
	if e != nil {
		return "", e
	}
	if old.Kind != "task" {
		return "", ErrInvalid
	}
	if e = t.Identified(); e != nil {
		return "", e // the new task could not refer to anything in it
	}
	q.Study, q.Base, q.Fields, q.Selection, q.Goal = t.Study, old.Base, old.Fields, t.Selection, t.Goal
	if q.Limits.Turns == 0 {
		q.Limits = old.Limits
	}
	spec, next, e := r.begin(q, "task", from)
	if e != nil {
		return "", e
	}
	if e = passed(r.s, spec.Settings.ID, spec.Executor); e != nil {
		return "", e
	}
	release, ok, e := r.lease(from)
	if e != nil {
		return "", e
	}
	if !ok {
		return "", errBusy
	}
	defer release()
	if t.ContinuesFrom != "" && !r.handed(from) {
		return "", fmt.Errorf("來源任務自己的交接還沒有完成：%w", jobs.ErrConflict)
	}
	if e = r.s.Locked(r.s.RecoverLocked); e != nil {
		return "", e
	}
	h, e := r.handoff(spec.TaskID)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return "", e
	}
	source := &jobs.Job{Binding: jobs.Binding{TaskID: from, Executor: old.Executor}}
	if !r.handed(spec.TaskID) {
		// What the researcher decides is only known at the handback.
		if bad := r.s.Locked(func() error { return r.s.TakenLocked(source) }); bad != nil {
			return "", bad
		}
		active, bad := r.s.Active()
		if bad != nil {
			return "", bad
		}
		if slices.ContainsFunc(active, func(j *jobs.Job) bool { return j.TaskID == from && (j.Exec == "intent" || j.Exec == "started") }) {
			return "", errBusy
		}
		now, bad := r.summarize(old, t)
		if bad != nil {
			return "", bad
		}
		for i, x := range now.Returned {
			text, bad := r.decisions(x.Takeover)
			if bad == nil {
				bad = errors.Join(withoutSecret(spec.Settings, text), r.check(spec, next, text))
			}
			if now.Returned[i].Withheld = errors.Is(bad, egress.ErrRestricted); bad != nil && !now.Returned[i].Withheld {
				return "", bad
			}
		}
		// An earlier attempt was cut off if there is a summary. It counts only
		// if the source did nothing since.
		a, _ := json.Marshal(h)
		b, _ := json.Marshal(now)
		if e == nil && string(a) != string(b) {
			return "", errProgress
		}
		h = now
	}
	if e = r.create(q, spec, next, &h); e != nil {
		return "", e
	}
	for _, x := range h.Returned {
		if x.Withheld {
			continue
		}
		text, e := r.decisions(x.Takeover)
		if e == nil {
			_, e = r.input(next, "handback "+x.Takeover, text, x.Takeover)
		}
		if e != nil {
			return "", e
		}
	}
	if e = r.Stop(from); e != nil {
		return "", e
	}
	if e = r.s.Boundary("handoff-ready"); e != nil {
		return "", e
	}
	return spec.TaskID, r.s.Locked(func() error {
		if r.handed(spec.TaskID) {
			return nil
		}
		// The new task must not start without a decision that was made since the
		// summary.
		if e := r.s.TakenLocked(source); e != nil {
			return e
		}
		ended, e := r.s.Returned(from)
		if e != nil {
			return e
		}
		for i := range ended {
			if n := len(h.Returned) - len(ended) + i; n < 0 || h.Returned[n].Takeover != ended[i] {
				return errProgress
			}
		}
		return r.s.CreateLocked(handedFile(spec.TaskID), map[string]string{"from": from})
	})
}

// decisions words what the researcher decided when a takeover ended.
func (r *Runner) decisions(takeover string) (string, error) {
	b, e := r.s.HandedBack(takeover)
	if e != nil {
		return "", e
	}
	if b == nil {
		return "", jobs.ErrUnverified
	}
	lines := []string{"研究者接管后交还，以下决定有效。"}
	for _, x := range []struct {
		name string
		list []string
	}{{"研究者的改动", b.Changes}, {"保留的例外", b.Exceptions}, {"未决问题", b.Open}, {"可以做的下一步", b.Next}} {
		for _, text := range x.list {
			lines = append(lines, x.name+"："+text)
		}
	}
	return strings.Join(lines, "\n"), nil
}

// summarize reads the handoff from jobs, receipts and archives.
func (r *Runner) summarize(spec Spec, t jobs.Task) (Handoff, error) {
	h := Handoff{Schema: "ariadne.handoff/v1", From: t.ID, Facts: []Fact{}, Open: []string{}, Gaps: []string{}, Forbidden: []string{"authorize", "adopt", "widen", "repeat"}}
	if t.ContinuesFrom != "" {
		prior, e := r.handoff(t.ID)
		if e != nil {
			return h, e
		}
		h.Facts, h.Open, h.LastStep, h.LastTurn, h.Unsettled = append(h.Facts, prior.Facts...), append(h.Open, prior.Open...), prior.LastStep, prior.LastTurn, prior.Unsettled
		for _, x := range prior.Returned {
			h.Returned = append(h.Returned, Returned{Takeover: x.Takeover})
		}
	}
	ended, e := r.s.Returned(t.ID)
	if e != nil {
		return h, e
	}
	for _, id := range ended {
		h.Returned = append(h.Returned, Returned{Takeover: id})
	}
	hist, e := r.history(t.ID)
	if e != nil {
		return h, e
	}
	if h.Origin, e = r.step(t, hist); e != nil {
		return h, e
	}
	for _, x := range hist {
		h.LastTurn = x.job.ID
		if x.job.Exec == "unverified" {
			h.Unsettled = append(h.Unsettled, x.job.ID)
		}
		for _, c := range x.calls {
			if c.job == nil {
				continue
			}
			if e = r.collect(&h, spec, c.job); e != nil {
				return h, e
			}
		}
	}
	kinds := map[string]bool{}
	for _, f := range h.Facts {
		kinds[f.Kind] = true
	}
	for _, x := range [][2]string{{"plan", "plan"}, {"preview", "preview"}, {"run", "execution"}, {"contrast", "contrast"}} {
		if !kinds[x[0]] {
			h.Gaps = append(h.Gaps, x[1])
		}
	}
	layers, e := r.layers(spec, t, hist)
	if e != nil {
		return h, e
	}
	for _, l := range layers {
		if (l.Name == "review" || l.Name == "adoption") && l.State == "missing" {
			h.Gaps = append(h.Gaps, l.Name)
		}
	}
	return h, nil
}

// collect adds what one call left behind and where it can be checked.
func (r *Runner) collect(h *Handoff, spec Spec, call *jobs.Job) error {
	res, e := r.result(call)
	if e != nil {
		return e
	}
	add := func(f Fact) {
		h.LastStep = f.Job
		if !slices.ContainsFunc(h.Facts, func(o Fact) bool { return o.Job == f.Job }) {
			h.Facts = append(h.Facts, f)
		}
	}
	if call.Exec == "unverified" {
		h.Unsettled = append(h.Unsettled, call.ID)
	}
	if call.Outcome == "succeeded" {
		switch {
		case res.Reason == "unverified":
		case call.Tool == "propose":
			add(Fact{Job: call.ID, Kind: "plan"})
		case call.Tool == "contrast":
			add(Fact{Job: call.ID, Kind: "contrast", Run: res.Report.Run, Report: res.Report})
		case res.Report != nil:
			add(Fact{Job: call.ID, Kind: "report", Run: res.Report.Run, Report: res.Report})
		case res.Note == "disagreement":
			h.Open = append(h.Open, call.ID)
		}
	}
	for _, kind := range []string{"preview", "run"} {
		child, e := r.child(spec, call, kind)
		if e != nil {
			return e
		}
		switch {
		case child == nil:
		case child.Exec == "unverified":
			h.Unsettled = append(h.Unsettled, child.ID)
		case kind == "preview" && res.Outcome == "succeeded" && res.Preview > 0:
			add(Fact{Job: child.ID, Kind: kind})
		case kind == "run" && r.verified(child) == nil:
			// The request names the run for later tools.
			add(Fact{Job: call.ID, Kind: kind, Run: child.Receipt.Run})
		}
	}
	return nil
}

// handover opens every request of a continued task.
func (r *Runner) handover(m *message, spec Spec, t jobs.Task) error {
	h, e := r.handoff(t.ID)
	if e != nil {
		return e
	}
	m.line("这是一份交接。你只收到以下内容，看不到之前的对话。")
	if h.LastStep != "" {
		m.status(h.LastStep, "最后有效步骤。")
	}
	for i, f := range h.Facts {
		m.status(f.Job, "已核事实：%s", map[string]string{
			"plan": "proposal 已登记，用这一段的 job_id 引用。", "preview": "方案的 preview 已完成。",
			"report": "已读取封存运行的统计。", "contrast": "已与基准对照。", "run": "正式 run 已完成并核验，用这一段的 job_id 引用。"}[f.Kind])
		if f.Report == nil {
			continue
		}
		if ok, e := r.numbers(m, spec, t, fmt.Sprintf("fact-%s", Letters(fmt.Sprint(i))[:8]), *f.Report, "上一项事实的数值，由封存运行重算。"); e != nil {
			return e
		} else if !ok {
			m.line("这项事实的数值不能提供给你。")
		}
	}
	for _, id := range h.Open {
		m.status(id, "未决分歧，由研究者处理。")
	}
	for _, id := range h.Unsettled {
		m.status(id, "状态未核实，不得重发。")
	}
	if slices.ContainsFunc(h.Returned, func(x Returned) bool { return x.Withheld }) {
		m.line("研究者交还时另有决定，内容不能提供给你。相关步骤请先等研究者说明。")
	}
	for _, code := range h.Gaps {
		m.line("材料缺口：%s。", gaps[code])
	}
	for _, code := range h.Forbidden {
		m.line("不能做的事：%s。", forbidden[code])
	}
	if len(m.refs) == 0 {
		// A request needs at least one part. Without any step there is the base.
		if h.LastTurn != "" {
			m.status(h.LastTurn, "上一任务的最后状态。")
			return nil
		}
		ok, e := r.numbers(m, spec, t, "base", egress.Report{Run: spec.Base}, "任务基准的统计，由封存运行重算。")
		if e == nil && !ok {
			e = policy.ErrDenied
		}
		return e
	}
	return nil
}

// numbers adds a report if this channel may read the run.
func (r *Runner) numbers(m *message, spec Spec, t jobs.Task, name string, report egress.Report, line string) (bool, error) {
	x, e := r.acquire(spec, t, name, report)
	if e != nil || x.Outcome != "succeeded" || x.Published == "" {
		return false, e
	}
	seen := reading{Tool: "describe_run", Run: report.Run}
	ok, e := r.readable(spec, t, seen)
	if e != nil || !ok {
		return false, e
	}
	m.report(seen, x.Published, line)
	return true, nil
}

// acquire reads handed numbers for the first time. To this channel they are
// new, so the reading is a job of its own that the grant counts, once. The
// originals that a researcher selected are not part of a handoff.
func (r *Runner) acquire(spec Spec, t jobs.Task, name string, report egress.Report) (Result, error) {
	request, e := r.name(spec, "read-"+t.ID+"-"+name)
	if e != nil {
		return Result{}, e
	}
	id := jobs.ID(request)
	if _, e = r.s.Get(id); errors.Is(e, os.ErrNotExist) {
		b := jobs.Binding{RequestID: request, Kind: "tool_call", TaskID: t.ID, StepKey: "handoff-" + name, OriginStep: "step-" + Letters(request), Executor: spec.Executor, Tool: "describe_run"}
		b.Args, _ = json.Marshal(toolArgs{Run: report.Run})
		b.CallID, b.ArgumentsSHA256 = b.StepKey, hash(b.Args)
		if b.GrantIDs, b.PolicyVersion, e = r.grants(t, spec.Executor, "read_summary"); e != nil {
			return Result{}, e
		}
		plain := func(a egress.Access) egress.Access {
			a.Level, a.Selection, a.GrantID = "summary", "", ""
			return a
		}
		if e = r.clear(spec, t, &report, plain); e != nil {
			return Result{}, e
		}
		_, e = r.s.ExecuteExternal(b, func(j *jobs.Job) error {
			if e := r.s.Enter(j.ID, "ariadne"); e != nil {
				return errors.Join(e, r.abandon(j.ID, "開始前已停止或被接管，沒有執行"))
			}
			a, e := r.access(spec, t)
			if e != nil {
				return e
			}
			out := Result{Report: &report}
			out.Published, e = r.publishTo(spec, plain(a), "pub-"+t.ID+"-"+name, report)
			if errors.Is(e, egress.ErrRestricted) || errors.Is(e, policy.ErrDenied) {
				out = Result{Outcome: "blocked", Reason: "restricted"}
			} else if e != nil {
				return e
			}
			return r.keep(t, j, out)
		})
	}
	j, bad := r.s.Get(id)
	if bad != nil {
		return Result{}, errors.Join(e, bad)
	}
	if j.Exec == "started" && e != nil {
		return Result{}, e
	}
	if j.Exec == "registered" && j.Waiting != "" {
		// Nobody asked for this reading, so nobody has to decide about it.
		return Result{}, r.s.Control(id, "stop")
	}
	if !j.Terminal() || j.Exec == "unverified" || j.Outcome == "abandoned" {
		return Result{}, nil
	}
	return r.result(j)
}
