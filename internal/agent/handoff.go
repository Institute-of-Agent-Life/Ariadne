package agent

import (
	"errors"
	"fmt"
	"os"
	"slices"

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
	Facts     []Fact   `json:"facts"`
	Open      []string `json:"disagreements"`
	Gaps      []string `json:"gaps"`
	Unsettled []string `json:"unverified,omitempty"`
	Forbidden []string `json:"forbidden"`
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
	"adoption":  "研究者尚未采纳任何结果",
}
var forbidden = map[string]string{
	"authorize": "不能自行授权",
	"adopt":     "不能自行采纳",
	"widen":     "不能扩大研究者给定的范围",
	"repeat":    "不能重发状态未核实的步骤",
}

func handoffFile(task string) string { return "tasks/" + task + "/handoff.json" }
func (r *Runner) handoff(task string) (Handoff, error) {
	var h Handoff
	e := load(r.s, handoffFile(task), &h)
	if e == nil && h.Schema != "ariadne.handoff/v1" {
		e = jobs.ErrUnverified
	}
	return h, e
}

// Continue ends a task and starts a new one on another channel. The new task
// starts from the handoff alone.
func (r *Runner) Continue(from string, q Request) (string, error) {
	old, t, e := r.spec(from)
	if e != nil {
		return "", e
	}
	if old.Kind != "task" {
		return "", ErrInvalid
	}
	q.Study, q.Base, q.Fields, q.Selection, q.Goal = t.Study, old.Base, old.Fields, t.Selection, t.Goal
	if q.Limits.Turns == 0 {
		q.Limits = old.Limits
	}
	spec, next, e := r.begin(q, "task", from)
	if e != nil {
		return "", e
	}
	if e = passed(r.s, spec); e != nil {
		return "", e
	}
	h, e := r.handoff(spec.TaskID)
	if errors.Is(e, os.ErrNotExist) {
		if e = r.Stop(from); e != nil {
			return "", e
		}
		h, e = r.summarize(old, t)
	}
	if e != nil {
		return "", e
	}
	return spec.TaskID, r.create(q, spec, next, &h)
}

// summarize reads the handoff from jobs, receipts and archives.
func (r *Runner) summarize(spec Spec, t jobs.Task) (Handoff, error) {
	h := Handoff{Schema: "ariadne.handoff/v1", From: t.ID, Facts: []Fact{}, Open: []string{}, Gaps: []string{}, Forbidden: []string{"authorize", "adopt", "widen", "repeat"}}
	if t.ContinuesFrom != "" {
		prior, e := r.handoff(t.ID)
		if e != nil {
			return h, e
		}
		h.Facts, h.Open, h.LastStep, h.Unsettled = append(h.Facts, prior.Facts...), append(h.Open, prior.Open...), prior.LastStep, prior.Unsettled
	}
	hist, e := r.history(t.ID)
	if e != nil {
		return h, e
	}
	if h.Origin, e = r.step(t, hist); e != nil {
		return h, e
	}
	for _, x := range hist {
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
		case kind == "preview" && child.Outcome == "succeeded" && call.Outcome == "succeeded":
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
		id, e := r.publish(spec, t, fmt.Sprintf("pub-%s-fact-%s", t.ID, letters(fmt.Sprint(i))[:8]), *f.Report)
		if errors.Is(e, egress.ErrRestricted) || errors.Is(e, policy.ErrDenied) {
			m.line("这项事实的数值不能提供给你。")
			continue
		}
		if e != nil {
			return e
		}
		m.part(egress.Reference{Kind: "published", ID: id}, "上一项事实的数值，由封存运行重算。")
	}
	for _, id := range h.Open {
		m.status(id, "未决分歧，由研究者处理。")
	}
	for _, id := range h.Unsettled {
		m.status(id, "状态未核实，不得重发。")
	}
	for _, code := range h.Gaps {
		m.line("材料缺口：%s。", gaps[code])
	}
	for _, code := range h.Forbidden {
		m.line("不能做的事：%s。", forbidden[code])
	}
	if len(m.refs) == 0 {
		// A request needs at least one part.
		m.status(h.anchor(), "上一任务的最后状态。")
	}
	return nil
}
func (h Handoff) anchor() string {
	if len(h.Unsettled) > 0 {
		return h.Unsettled[0]
	}
	return h.LastStep
}
