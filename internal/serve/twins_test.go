package serve

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline/baselinetest"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ideas"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/yuki/yukitest"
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
	useless := unusable(t, l.runs)
	c := &visit{desk: l.desk}
	at := func(version string) ideas.Target {
		return ideas.Target{Study: "t01", Branch: "base", Node: "f-agg", Version: version}
	}
	for _, x := range []struct {
		study refs.Study
		own   string
		other string
	}{{refs.Study{ID: "t01", Synthetic: true}, l.base, run}, {refs.Study{ID: "t01"}, run, l.base}} {
		if ok, e := c.known(x.study, at(x.own)); !ok || e != nil {
			t.Error(x.study, ok, e)
		}
		if _, e := c.known(x.study, at(x.other)); !errors.Is(e, ideas.ErrOtherStudy) {
			t.Error(x.study, e)
		}
		if ok, e := c.known(x.study, at(useless)); ok || errors.Is(e, ideas.ErrOtherStudy) != x.study.Synthetic {
			t.Error("the run that is of no use", x.study, ok, e)
		}
		if ok, e := c.known(x.study, at("none")); ok || e != nil {
			t.Error("no run", x.study, ok, e)
		}
	}
}

// unusable is a run of the real study that nobody can go on from. Whose it is can still
// be told.
func unusable(t *testing.T, runs string) string {
	t.Helper()
	run, _ := baselinetest.Twin(t, runs, func(text string) string { return strings.Replace(text, `"schema"`, `"unknown": 1, "schema"`, 1) })
	study, synthetic, e := lineage.Owner(runs + "/" + run)
	if must(t, e); study != "t01" || synthetic || lineage.Open(runs+"/"+run).Eligibility.OK() {
		t.Fatal(study, synthetic)
	}
	return run
}

// Both studies read the same conversation, in any order. An idea is kept once, and by
// the study that its run belongs to, whether that run can be used or not.
func TestIdeasOfTwinsInAnyOrder(t *testing.T) {
	t.Parallel()
	for _, first := range []bool{true, false} {
		l := newLab(t)
		run, sha := baselinetest.Twin(t, l.runs)
		useless := unusable(t, l.runs)
		p, e := policy.Current(l.desk.s, refs.Study{ID: "t01", Synthetic: true})
		must(t, e)
		p.Synthetic = jobs.Real
		for i := range p.Grants {
			p.Grants[i].Object.Synthetic, p.Grants[i].Object.BaseRunSHA256 = jobs.Real, sha
		}
		must(t, policy.Publish(l.desk.s, p, true, 0))
		l.yuki.mu.Lock()
		l.yuki.first = func(w http.ResponseWriter, q *http.Request) bool {
			if q.URL.Path != "/client/v1/conversations/notes/events" {
				return false
			}
			events := []any{}
			if q.URL.Query().Get("after") == "" {
				for i, at := range []string{useless, run, l.base, "none"} {
					events = append(events, object{"event_id": fmt.Sprint("e-", i), "direction": "inbound", "author": "person", "person_id": "requester-1", "binding_id": "elsewhere", "text": "#ariadne idea t01/base/f-agg@" + at + " 想法", "attachments": []any{}})
				}
			}
			yukitest.Reply(w, 200, object{"events": events, "source": "synthetic"})
			return true
		}
		l.yuki.mu.Unlock()
		pull := func(synthetic bool) (n ideas.Counts) {
			base := map[bool]string{true: l.base, false: run}[synthetic]
			var got struct{ Counts ideas.Counts }
			l.ask("channels/yuki/ideas", object{"request_id": fmt.Sprint("pull-", synthetic), "body": object{"study": "t01", "base_run": base, "selection": "", "fields": l.want("", "", "")["fields"]}}, &got)
			return got.Counts
		}
		counts := map[bool]ideas.Counts{first: pull(first), !first: pull(!first)}
		// Nobody can tell whose the run is that does not exist. Whoever comes first has it.
		own := map[bool]int{true: 1, false: 2}
		want := map[bool]ideas.Counts{first: {Drafts: own[first] + 1, OtherStudy: own[!first]}, !first: {Drafts: own[!first], Repeated: own[first] + 1}}
		if !maps.Equal(counts, want) {
			t.Errorf("synthetic first: %v, got %+v, want %+v", first, counts, want)
		}
		list, e := ideas.Drafts(l.desk.s)
		must(t, e)
		of := map[string]string{}
		for _, d := range list {
			of[d.Target.Version] = fmt.Sprint(d.Target.Synthetic == jobs.Synthetic, d.TargetMissing)
		}
		if want := map[string]string{useless: "false true", run: "false false", l.base: "true false", "none": fmt.Sprint(first, true)}; !maps.Equal(of, want) {
			t.Errorf("synthetic first: %v, got %v, want %v", first, of, want)
		}
	}
}

// What somebody can still verify is no refusal, and the answer names it.
func TestDoubtIsNoRefusal(t *testing.T) {
	for _, refusal := range []error{nil, egress.ErrRestricted, policy.ErrDenied} {
		e := errors.Join(refusal, &jobs.UnsaidError{Record: "外發紀錄 egress/one.json", Study: "t01"})
		w := httptest.NewRecorder()
		refuse(w, e)
		if text := w.Body.String(); w.Code != 409 || !strings.Contains(text, `"unverified"`) || !strings.Contains(text, "egress/one.json") {
			t.Error(refusal, w.Code, text)
		}
		w = httptest.NewRecorder()
		if refuse(w, errors.Join(refusal, jobs.ErrUnverified)); w.Code != 409 || !strings.Contains(w.Body.String(), jobs.ErrUnverified.Error()) {
			t.Error(refusal, w.Code, w.Body)
		}
		if refusal != nil {
			w = httptest.NewRecorder()
			if refuse(w, refusal); w.Code != 403 {
				t.Error(refusal, w.Code)
			}
		}
	}
}

// What is known of a channel holds for every study. Whether it may be used is told for
// the study that the window asks about, and a probe for one changes nothing in the other.
func TestTwinChannels(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	asked := func(query string) agent.Access {
		t.Helper()
		var v struct{ Channels []channelView }
		l.ask("channels"+query, nil, &v)
		for _, x := range v.Channels {
			if x.ID == "yuki" {
				if x.Problem != "" || x.Access == nil {
					t.Fatal(string(encoded(x)))
				}
				return *x.Access
			}
		}
		t.Fatal("no channel")
		return agent.Access{}
	}
	const practice, real = "?study=t01&synthetic=true", "?study=t01&synthetic=false"
	must(t, agent.PassTrial(l.desk.s, "yuki", l.fps["yuki"], "job", "合成樣例"))
	check := func() {
		t.Helper()
		for query, want := range map[string]struct {
			kind       jobs.StudyKind
			study      string
			authorized bool
		}{practice: {jobs.Synthetic, "t01", true}, real: {jobs.Real, "t01", false}, "": {}} {
			if a := asked(query); a.Synthetic != want.kind || a.Study != want.study || a.Authorized.Passed != want.authorized || !a.Found.Passed || !a.SamplePassed.Passed {
				t.Fatal(query, string(encoded(a)))
			}
		}
	}
	check()
	for i, synthetic := range []bool{false, true, false} {
		var a agent.Access
		l.ask("channels/yuki/probe", object{"request_id": fmt.Sprint("again-", i), "body": object{"study": "t01", "synthetic": synthetic}}, &a)
		if a.Authorized.Passed != synthetic || !a.SamplePassed.Passed {
			t.Fatal(synthetic, string(encoded(a)))
		}
		check()
	}
	for _, query := range []string{"?study=t01", "?study=t01&synthetic=maybe", "?study=&synthetic=true"} {
		if code, got := l.call("channels"+query, nil); code != 400 {
			t.Error(query, code, string(got))
		}
	}
	// A record from before says for whom it was probed last, and may be wrong by now.
	file := l.work + "/channels/yuki/" + l.fps["yuki"] + ".json"
	old := bytes.Replace(contents(t, file), []byte(`"executor":`), []byte(`"study":"t01","authorized":{"passed":true,"without":""},"executor":`), 1)
	must(t, os.WriteFile(file, old, 0600))
	check()
}

// Work on a task from before can be handed back, though nobody knows whose budget it
// had. What is handed back says how the limits stand for the next job: whether there are
// none, or only those from before, or nobody can say.
func TestEarlierTaskHandedBack(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	tasks := []string{"new", "based", "old"}
	for _, id := range tasks {
		must(t, l.desk.s.Locked(func() error {
			return l.desk.s.Task(jobs.Task{ID: id, Study: "t01", Synthetic: jobs.Synthetic, Goal: "核對單位", Channel: "yuki", By: "tester"})
		}))
		if id == "new" {
			continue
		}
		file := l.work + "/tasks/" + id + "/task.json"
		whole := contents(t, file)
		old := bytes.Replace(whole, []byte(`"synthetic":true,`), nil, 1)
		if bytes.Equal(old, whole) {
			t.Fatal(string(whole))
		}
		must(t, os.WriteFile(file, old, 0600))
	}
	saveJSON(t, l.work+"/tasks/based/agent.json", object{"task_id": "based", "base_run": l.base, "base_run_sha256": l.sha})
	type standing struct {
		Limits        budget.Limits
		Older         budget.Limits
		Channels      map[string]budget.Limits
		OlderChannels map[string]budget.Limits `json:"older_channels"`
		Unsaid        bool
		Unclear       []string
	}
	takes := 0
	back := func(id string) (left *standing, why string) {
		t.Helper()
		takes++
		var took struct{ Takeover jobs.Takeover }
		l.ask("tasks/"+id+"/takeover", object{"request_id": fmt.Sprint("take-", takes), "body": object{"by": "tester"}}, &took)
		for i := range 2 { // the second time it is only read
			var got struct {
				Handback   jobs.Handback
				Budget     *standing
				Unverified string
			}
			l.ask("tasks/"+id+"/handback", object{"request_id": fmt.Sprint("back-", takes), "body": object{"by": "tester", "takeover_id": took.Takeover.ID, "next": []string{"核對"}}}, &got)
			if got.Handback.At == "" || got.Handback.TakeoverID != took.Takeover.ID || i == 1 && (!reflect.DeepEqual(got.Budget, left) || got.Unverified != why) {
				t.Fatal(id, got)
			}
			left, why = got.Budget, got.Unverified
		}
		return left, why
	}
	type state struct {
		Config budget.Config
		Status standing
	}
	var now state
	read := func() { t.Helper(); now = state{}; l.ask("budget?study=t01&synthetic=true", nil, &now) }
	publish := func(lost bool, c budget.Config) {
		t.Helper()
		l.ask("budget", object{"request_id": fmt.Sprint("limits-", now.Config.Version), "body": object{"base_version": now.Config.Version, "after_loss": lost, "confirm": confirmBudget, "config": c}}, nil)
		read()
	}
	same := func(want standing) {
		t.Helper()
		for _, id := range []string{"new", "based"} {
			left, why := back(id)
			if left == nil || why != "" || !reflect.DeepEqual(*left, now.Status) {
				t.Fatal(id, "is told", left, why, "and the limits are", now.Status)
			}
		}
		if now.Status.Limits != want.Limits || now.Status.Older != want.Older || now.Status.Unsaid != want.Unsaid || now.Status.Channels["yuki"] != want.Channels["yuki"] || now.Status.OlderChannels["yuki"] != want.OlderChannels["yuki"] {
			t.Fatalf("%+v", now.Status)
		}
		if left, why := back("old"); left != nil || !strings.Contains(why, "old") || !strings.Contains(why, "t01") {
			t.Fatal(left, why)
		}
	}
	read()
	// Limits from before the kind was said, as a version from then has them.
	early := budget.Config{Schema: "ariadne.budget/v1", Version: now.Config.Version, Studies: map[string]budget.Limits{"t01": {Count: 6}}, Channels: map[string]budget.Limits{"t01/yuki": {Count: 4}}}
	saveJSON(t, fmt.Sprintf("%s/budget/v%d.json", l.work, early.Version), early)
	saveJSON(t, l.work+"/budget/prices.json", early)
	read()
	same(standing{Older: budget.Limits{Count: 6}, OlderChannels: map[string]budget.Limits{"yuki": {Count: 4}}})
	early.Studies["t01@synthetic"] = budget.Limits{}
	early.Channels["t01@synthetic/yuki"] = budget.Limits{Count: 9}
	publish(false, early)
	same(standing{Channels: map[string]budget.Limits{"yuki": {Count: 9}}})
	// The task is handed back as well while the limits are lost.
	last := now.Config.Version
	must(t, os.Remove(fmt.Sprintf("%s/budget/v%d.json", l.work, last)))
	for _, id := range tasks {
		if left, why := back(id); left != nil || !strings.Contains(why, "budget/v") && id != "old" {
			t.Fatal(id, left, why)
		}
	}
	publish(true, budget.Config{Studies: map[string]budget.Limits{"t01@real": {}}})
	same(standing{Unsaid: true})
	publish(false, budget.Config{Studies: map[string]budget.Limits{"t01@synthetic": {}, "t01@real": {}}})
	same(standing{})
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

// Both studies with one id have a grant, each for another database. What a window may
// send, and what it is told that it may, goes by the grant of its own study.
func TestDatabasesOfTwins(t *testing.T) {
	work := t.TempDir()
	databases(t, work)
	b := openBench(t, t.TempDir(), work)
	for id, a := range b.adapters {
		b.adapters[id] = interrupted{a} // the real study is not offered a script
	}
	grants := map[string]refs.Study{"offline": {ID: v86.ID}, "one": v86}
	for id, study := range grants {
		kind := jobs.KindOf(study.Synthetic)
		must(t, policy.Publish(b.d.Jobs(), policy.Policy{Study: study.ID, Synthetic: kind, Grants: []policy.Grant{{ID: "search", Fingerprint: policy.Local(), Action: "search_library", ExpiresAt: time.Now().Add(time.Hour),
			Object: policy.Object{Study: study.ID, Synthetic: kind, Runless: raw(t, object{"study": study, "run": nil, "libraries": []any{object{"id": id, "disciplines": []string{"psychology"}}}})}}}}, true, 0))
	}
	for id, study := range grants {
		list, e := b.Databases(study)
		must(t, e)
		if len(list) != 2 {
			t.Fatal(study, list)
		}
		for _, d := range list {
			if (len(d.Allowed) > 0) != (d.ID == id) {
				t.Error(study, d.ID, d.Allowed)
			}
		}
	}
}

// A window learns what is gone and goes on from there. A request that was meant for
// the versions before the loss does not do it.
func TestRepublishAfterLoss(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	const study = "t01?synthetic=true"
	cut := errors.New("cut")
	mine := object{"confirm": confirmPolicy, "policy": policy.Policy{Study: "t01", Synthetic: jobs.Synthetic}}
	for name, x := range map[string]struct {
		path, read, file, says, name string
		body                         object
		cut                          string
	}{
		"half-policy": {"policy/t01", "policy/" + study, "policy/t01@synthetic/v%d.json", "研究 t01（合成）的策略", "", mine, "core-answer"},
		"policy":      {"policy/t01", "policy/" + study, "policy/t01@synthetic/v%d.json", "研究 t01（合成）的策略", "", mine, "core-answer"},
		"budget": {"budget", "budget?study=t01&synthetic=true", "budget/v%d.json", "额度与价格", "t01@synthetic",
			object{"confirm": confirmBudget, "config": budget.Config{Studies: map[string]budget.Limits{"t01@synthetic": {Count: 7}}}}, "core-answer"},
		"budget-begun": {"budget", "budget?study=t01&synthetic=true", "budget/v%d.json", "额度与价格", "t01@synthetic",
			object{"confirm": confirmBudget, "config": budget.Config{Studies: map[string]budget.Limits{"t01@synthetic": {Count: 7}}}}, "price-begun"},
	} {
		send := func(id string, base int, after bool) (int, []byte) {
			x.body["base_version"], x.body["after_loss"] = base, after
			return l.call(x.path, object{"request_id": name + "-" + id, "body": x.body})
		}
		var now struct {
			Version int
			Config  budget.Config
			Status  struct{ Unsaid bool }
		}
		l.ask(x.read, nil, &now)
		last := max(now.Version, now.Config.Version)
		if code, got := send("early", last, true); code != 409 {
			t.Fatal("nothing is missing", code, string(got))
		}
		file := fmt.Sprintf(x.file, last)
		if must(t, os.Remove(l.work+"/"+file)); name == "half-policy" { // as good as none
			must(t, os.WriteFile(l.work+"/"+file, []byte("{"), 0600))
		}
		var gone struct {
			Error problem
			Loss  jobs.Loss
			Name  string
		}
		code, got := l.call(x.read, nil)
		must(t, json.Unmarshal(got, &gone))
		if code != 409 || gone.Error.Code != "unverified" || gone.Loss.Last != last || !slices.Contains(gone.Loss.Missing, last) || gone.Name != x.name ||
			!strings.Contains(gone.Error.Message, x.says) || !strings.Contains(gone.Error.Message, file) {
			t.Fatal(code, string(got))
		}
		for base := range last + 2 {
			if code, got := send(fmt.Sprint("plain-", base), base, false); code == 200 {
				t.Fatal(base, code, string(got))
			}
		}
		// The answer is lost, and the same request is sent again.
		cutting := func(stage string) error {
			if stage == x.cut {
				return cut
			}
			return nil
		}
		l.hook.Store(&cutting)
		if code, got := send("after", last, true); code == 200 {
			t.Fatal(string(got))
		}
		l.hook.Store(nil)
		for range 2 {
			if code, got := send("after", last, true); code != 200 || !bytes.Contains(got, []byte(fmt.Sprintf(`"version":%d`, last+1))) || !bytes.Contains(got, []byte(`"repaired":{`)) {
				t.Fatal(code, string(got))
			}
		}
		// A plain request did not decide that, also if it asked for the same before.
		for _, id := range []string{"other", fmt.Sprint("plain-", last)} {
			if code, got := send(id, last, false); code != 409 {
				t.Fatal(name, id, "passes for that one", code, string(got))
			}
		}
		l.ask(x.read, nil, &now)
		if max(now.Version, now.Config.Version) != last+1 || now.Status.Unsaid {
			t.Fatal(now)
		}
	}
	// Nobody knows whether the other study with this id had limits in what was lost.
	var other struct{ Status struct{ Unsaid bool } }
	l.ask("budget?study=t01&synthetic=false", nil, &other)
	if !other.Status.Unsaid {
		t.Fatal("looks as if it had no limits")
	}
}

// An approval that says the researcher saw the other opinion is not the one of a
// request that does not say so.
func TestApprovalWithDissent(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	j, e := (&jobs.Store{Root: l.desk.work}).Dispatch(jobs.Binding{RequestID: "turn", TaskID: "task", StepKey: "turn", OriginStep: "turn", Kind: "model_turn", ContextID: "c", ContextSHA256: "d"})
	must(t, e)
	what := "jobs/" + j.ID + "/resume"
	_, e = l.desk.once("asked", "POST /v1/"+what, nil, nil, func() (any, error) { return true, nil })
	must(t, e)
	for _, x := range []struct{ kept, says, done bool }{{true, true, true}, {true, false, false}, {false, false, true}} {
		must(t, l.desk.keep("policy/risks/"+j.ID+".json", policy.Risk{Job: j.ID, Object: policy.Object{Study: "t01", Synthetic: jobs.Synthetic}, Approved: true, Approval: "已核對", DissentSeen: x.kept}))
		c := &visit{desk: l.desk, id: j.ID, path: what}
		if got, e := c.resumedJob("asked", approval{Confirm: confirmRisk, Reason: "已核對", Dissent: x.says}); e != nil || (got != nil) != x.done {
			t.Error(x, got, e)
		}
	}
}
