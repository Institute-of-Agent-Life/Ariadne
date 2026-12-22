package agent

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
)

// Rule 7: another model starts from the handoff and nothing else.
func TestHandoff(t *testing.T) {
	t.Parallel()
	f := setup(t)
	const said = "甲方专用的哨兵句子，不可转交。"
	a := f.request("first", "model/handoff_a.json")
	b := f.request("second", "model/handoff_b.json")
	b.Settings = f.settings("two", "model/handoff_b.json")
	f.permit("summary", actions, a.Settings, b.Settings)
	f.trust(a.Settings, b.Settings)
	a.Goal = goal + "甲方目标的哨兵。"
	from := f.start(a)
	f.edit = func(_ int, r *model.Response) { r.Text += said }
	f.advance(from, "waiting", "researcher_input")
	_, e := f.AddInput(from, "more", "甲方补充的哨兵。")
	must(t, e)
	f.edit = nil
	old := f.show(from)
	f.mu.Lock()
	f.bodies = nil
	f.mu.Unlock()

	id, e := f.Continue(from, b)
	must(t, e)
	st := f.advance(id, "waiting", "authorization")
	if again, e := f.Continue(from, b); e != nil || again != id {
		t.Fatal(again, e)
	}
	v := f.show(id)
	if v.Task.ContinuesFrom != from || !f.show(from).Stopped {
		t.Fatal(string(encode(v)))
	}
	kinds := []string{}
	for _, x := range v.Handoff.Facts {
		kinds = append(kinds, x.Kind)
	}
	if !slices.Equal(kinds, []string{"report", "report", "plan", "preview"}) || !slices.Equal(v.Handoff.Gaps, []string{"execution", "contrast", "review", "adoption"}) || v.Handoff.LastStep != old.Turns[3].Calls[0].PreviewID || len(v.Handoff.Forbidden) != 4 {
		t.Fatal(string(encode(v.Handoff)))
	}
	parked := f.job(old.Turns[5].JobID)
	if first := f.job(v.Turns[0].JobID); first.OriginStep != parked.OriginStep || !parked.NeverRan() {
		t.Fatal(first.OriginStep, string(encode(parked)))
	}
	f.authorize("$group")
	f.advance(id, "completed", "")
	run := f.job(f.show(id).Turns[0].Calls[0].RunJob)
	if run.Continues != st.Job || run.TaskID != id || run.Outcome != "succeeded" {
		t.Fatal(string(encode(run)))
	}
	if f.sent() != 3 {
		t.Fatal(f.sent())
	}
	for _, body := range f.bodies {
		for _, x := range []string{"哨兵", "读取基准", "核对目标产品月", "call-handoff_a", from} {
			if strings.Contains(string(body), x) {
				t.Error("the new task received", x)
			}
		}
	}
	for _, x := range []string{"最后有效步骤", "已核事实", "材料缺口", "不能做的事"} {
		if !strings.Contains(string(f.bodies[0]), x) {
			t.Error("missing", x)
		}
	}
}

// A step of unknown state travels along, so another channel cannot repeat it.
func TestHandoffUnverified(t *testing.T) {
	t.Parallel()
	f := setup(t)
	a := f.request("first", "model/lost_reply.json")
	b := f.request("second", "model/handoff_b.json")
	b.Settings = f.settings("two", "model/handoff_b.json")
	f.permit("summary", actions, a.Settings, b.Settings)
	f.trust(a.Settings, b.Settings)
	from := f.start(a)
	lost := f.advance(from, "unverified", "")
	n := f.sent()
	id, e := f.Continue(from, b)
	must(t, e)
	f.advance(id, "blocked", "")
	h, e := f.handoff(id)
	must(t, e)
	if f.sent() != n || !slices.Contains(h.Unsettled, lost.Job) || h.Origin != f.job(lost.Job).OriginStep {
		t.Fatal(f.sent(), string(encode(h)))
	}
	if _, e = f.Continue(from, f.request("third", "model/handoff_b.json")); errors.Is(e, jobs.ErrUnverified) {
		t.Fatal(e)
	}
}

// A run request keeps its logical step when another channel asks for it again.
func TestHandoffOrigin(t *testing.T) {
	t.Parallel()
	f := setup(t)
	a := f.request("first", "model/normal.json")
	b := f.request("second", "model/handoff_b.json")
	b.Settings = f.settings("two", "model/handoff_b.json")
	f.permit("summary", actions, a.Settings, b.Settings)
	f.trust(a.Settings, b.Settings)
	from := f.start(a)
	first := f.job(f.advance(from, "waiting", "authorization").Job)
	id, e := f.Continue(from, b)
	must(t, e)
	second := f.job(f.advance(id, "waiting", "authorization").Job)
	if second.ID == first.ID || second.TaskID != id || second.OriginStep != first.OriginStep {
		t.Fatal(first.OriginStep, second.OriginStep)
	}
	f.authorize("$group")
	// The old task ended, so only the new one runs.
	f.advance(from, "stopped", "")
	f.advance(id, "completed", "")
	runs := 0
	for _, x := range f.events("registered") {
		if j := f.job(x.JobID); j.Kind == "run" {
			runs++
			if j.Continues != second.ID || j.OriginStep != first.OriginStep {
				t.Error(string(encode(j)))
			}
		}
	}
	if runs != 1 {
		t.Error(runs)
	}
}
