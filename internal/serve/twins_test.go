package serve

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline/baselinetest"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ideas"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// What a synthetic study was given does not serve the real one with its id.
func TestTwinStudies(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	run, sha := baselinetest.Twin(t, l.runs)
	practice, real := refs.Study{ID: "t01", Synthetic: true}, refs.Study{ID: "t01"}
	var o policy.Object
	l.ask("grant-objects/"+run+"?study=t01", nil, &o)
	if o.Synthetic != jobs.Real || o.BaseRunSHA256 != sha {
		t.Fatal(string(encoded(o)))
	}
	in := func(id, channel string) object {
		x := l.want(id, channel, "核對產品月的規則。")
		x["base_run"] = run
		return x
	}
	before := l.yuki.Count("", "/")
	for _, channel := range []string{"yuki", "helper"} {
		if code, got := l.call("delegations", in("early-"+channel, channel)); code != 403 {
			t.Fatal(channel, code, string(got))
		}
	}
	if code, got := l.call("channels/yuki/ideas", object{"request_id": "ideas", "body": object{"study": "t01", "base_run": run, "selection": "", "fields": l.want("", "", "")["fields"]}}); code != 403 {
		t.Fatal(code, string(got))
	}
	if l.yuki.Count("", "/") != before || l.launches() != 0 {
		t.Fatal("asked with the permission of the synthetic study")
	}

	// The real study gets its own policy, and the synthetic one loses its grants.
	p, e := policy.Current(l.desk.s, practice)
	must(t, e)
	p.Synthetic = jobs.Real
	for i := range p.Grants {
		p.Grants[i].Object.Synthetic, p.Grants[i].Object.BaseRunSHA256 = jobs.Real, sha
	}
	must(t, policy.Publish(l.desk.s, p, true, 0))
	l.publish(func(p *policy.Policy) { p.Grants = nil })
	x := in("real", "yuki")
	task := l.shown(x).Task
	l.ask("delegations", x, nil)
	l.reaches(task, "completed")
	for study, n := range map[refs.Study]int{real: 1, practice: 0} {
		var got struct {
			Name   string
			Status budget.Summary
		}
		l.ask(fmt.Sprintf("budget?study=t01&synthetic=%t", study.Synthetic), nil, &got)
		if got.Name != study.Dir() || got.Status.Count != n {
			t.Error(study, got)
		}
	}
}

// A message may name a run of the other study that has this id.
func TestIdeaForTwin(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	run, _ := baselinetest.Twin(t, l.runs)
	c := &visit{desk: l.desk}
	at := func(version string) ideas.Target {
		return ideas.Target{Study: "t01", Branch: "base", Node: "agg", Version: version}
	}
	for _, x := range []struct {
		study refs.Study
		own   string
		other string
	}{{refs.Study{ID: "t01", Synthetic: true}, l.base, run}, {refs.Study{ID: "t01"}, run, l.base}} {
		if _, e := c.known(x.study, at(x.own)); e != nil {
			t.Error(x.study, e)
		}
		if _, e := c.known(x.study, at(x.other)); !errors.Is(e, ideas.ErrOtherStudy) {
			t.Error(x.study, e)
		}
	}
	// The run says the kind for a task from before, and nothing else does.
	if study, e := l.desk.owner(jobs.Task{ID: "old", Study: "t01"}, run); e != nil || study != (refs.Study{ID: "t01"}) {
		t.Error(study, e)
	}
	var unsaid *jobs.UnsaidError
	if _, e := l.desk.owner(jobs.Task{ID: "old", Study: "t01"}, "gone"); !errors.As(e, &unsaid) || !strings.Contains(describe(e), "old") {
		t.Error(e)
	}
}

// The permission of a channel is shown for the study of its last probe. An
// earlier record does not say which that was.
func TestEarlierAccess(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	file := l.work + "/channels/yuki/" + l.fps["yuki"] + ".json"
	view := func() channelView {
		t.Helper()
		for _, v := range l.channels() {
			if v.ID == "yuki" {
				return v
			}
		}
		t.Fatal("no channel")
		return channelView{}
	}
	if v := view(); v.Problem != "" || !v.Access.Authorized.Passed || v.Access.Synthetic != jobs.Synthetic {
		t.Fatal(string(encoded(v)))
	}
	l.probe("yuki") // from now on the record itself says that it is authorized
	whole := contents(t, file)
	old := bytes.Replace(whole, []byte(`"synthetic":true,`), nil, 1)
	if bytes.Equal(old, whole) {
		t.Fatal(string(whole))
	}
	must(t, os.WriteFile(file, old, 0600))
	if v := view(); !strings.Contains(v.Problem, "通道 yuki 的探測紀錄") || v.Access.Authorized.Passed || !v.Access.Found.Passed {
		t.Fatal(string(encoded(v)))
	}
	l.probe("yuki")
	if v := view(); v.Problem != "" || !v.Access.Authorized.Passed {
		t.Fatal(string(encoded(v)))
	}
}

// Work on a task from before can be handed back, though nobody knows whose budget
// it used.
func TestEarlierTaskHandedBack(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	for _, id := range []string{"new", "old"} {
		must(t, l.desk.s.Locked(func() error {
			return l.desk.s.Task(jobs.Task{ID: id, Study: "t01", Synthetic: jobs.Synthetic, Goal: "核對單位", Channel: "yuki", By: "tester"})
		}))
	}
	file := l.work + "/tasks/old/task.json"
	whole := contents(t, file)
	old := bytes.Replace(whole, []byte(`"synthetic":true,`), nil, 1)
	if bytes.Equal(old, whole) {
		t.Fatal(string(whole))
	}
	must(t, os.WriteFile(file, old, 0600))
	for _, id := range []string{"new", "old"} {
		var took struct{ Takeover jobs.Takeover }
		l.ask("tasks/"+id+"/takeover", object{"request_id": "take-" + id, "body": object{"by": "tester"}}, &took)
		for range 2 { // the second time it is only read
			var back struct {
				Handback jobs.Handback
				Budget   *budget.Summary
			}
			l.ask("tasks/"+id+"/handback", object{"request_id": "back-" + id, "body": object{"by": "tester", "takeover_id": took.Takeover.ID, "next": []string{"核對"}}}, &back)
			if back.Handback.At == "" || back.Handback.TakeoverID != took.Takeover.ID || (back.Budget != nil) != (id == "new") {
				t.Error(id, back)
			}
		}
	}
}

// A grant to search for one study does not serve the other one with its id. What an
// assistant asks for is for the study of its own task.
func TestTwinSearch(t *testing.T) {
	work := t.TempDir()
	databases(t, work)
	b := openBench(t, t.TempDir(), work)
	x := searching{t, b, work, b.d.Jobs()}
	allow(t, x.s, refs.Study{ID: v86.ID})
	if out, e := x.ask("early", "one", "reply speed"); !errors.Is(e, policy.ErrDenied) || x.requests("one") != 0 {
		t.Fatal(out, e)
	}
	for kind, want := range map[string]error{`"synthetic":true,`: nil, `"synthetic":false,`: jobs.ErrConflict, "": jobs.ErrUnverified} {
		name := fmt.Sprintf("turn-%x", kind)
		id := jobs.ID(name)
		saveJSON(t, filepath.Join(work, "tasks", name, "task.json"), json.RawMessage(`{"id":"`+name+`","study":"v86",`+kind+`"channel":"a"}`))
		saveJSON(t, filepath.Join(work, "jobs", id, "job.json"), jobs.Job{Schema: "ariadne.job/v1", ID: id, Binding: jobs.Binding{RequestID: name, TaskID: name, Kind: "model_turn", Executor: "agent"}})
		bound, task, e := b.Search().Ledger.(ledger).bind(library.Task{RequestID: "asked", Study: v86, Parent: id, Library: "one"})
		if want == nil && (e != nil || bound.TaskID != name || task.Synthetic != jobs.Synthetic) || !errors.Is(e, want) {
			t.Error(kind, bound.TaskID, e)
		}
	}
}
