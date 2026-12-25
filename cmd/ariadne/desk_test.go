package main

import (
	"archive/zip"
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

type obj = map[string]any

// ask calls a route and requires the status.
func (a apiClient) ask(t *testing.T, want int, route string, body, out any) {
	t.Helper()
	code, raw, e := a.answer(route, body, want != 409)
	if e != nil || code != want {
		t.Fatalf("%s: %d %v %s", route, code, e, raw)
	}
	if out != nil {
		require(t, json.Unmarshal(raw, out))
	}
}

// refused requires an error with a code.
func (a apiClient) refused(t *testing.T, status int, code, route string, body any) {
	t.Helper()
	var x struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	got, raw, e := a.answer(route, body, code != "unverified")
	if e != nil || got != status {
		t.Fatalf("%s: %d %v %s", route, got, e, raw)
	}
	require(t, json.Unmarshal(raw, &x))
	if x.Error.Code != code || strings.Contains(x.Error.Message, "/") {
		t.Fatalf("%s: %+v", route, x)
	}
}

// answer sends a request. While the core cannot tell yet whether confirmed work was
// taken, it says to ask again, and patient does.
func (a apiClient) answer(route string, body any, patient bool) (code int, raw json.RawMessage, e error) {
	for end := time.Now().Add(2 * time.Minute); ; time.Sleep(50 * time.Millisecond) {
		var x struct {
			Error struct {
				Code, Message string
			}
		}
		raw = nil
		code, e = a.call(route, body, &raw)
		if !patient || e != nil || code != 409 || json.Unmarshal(raw, &x) != nil || x.Error.Code != "unverified" || !strings.Contains(x.Error.Message, "還不知道對方是否接下") || time.Now().After(end) {
			return code, raw, e
		}
	}
}

type deskTask struct {
	State    agent.State    `json:"state"`
	Paused   bool           `json:"paused"`
	Agent    *agent.View    `json:"agent"`
	Takeover *jobs.Takeover `json:"takeover"`
	Jobs     []*jobs.Job    `json:"jobs"`
}

func (f *taskFixture) settled(t *testing.T, id string) (v deskTask) {
	t.Helper()
	until(t, "the task", func() bool {
		v = deskTask{}
		f.api.ask(t, 200, "tasks/"+id, nil, &v)
		return v.State.State != "running"
	})
	return v
}

func (f *taskFixture) share(t *testing.T) {
	t.Helper()
	dir := filepath.Join(f.work, "channel-settings")
	require(t, os.MkdirAll(dir, 0700))
	require(t, os.WriteFile(filepath.Join(dir, "local.json"), data(t, f.channel), 0600))
}

func TestDesk(t *testing.T) {
	t.Parallel()
	f := taskSetup(t)
	f.share(t)
	api := f.api
	x := f.input("normal", "核对产品月 08-2025-05 的规则。")
	columns := obj{"key": x.Fields.Key, "account": x.Fields.Account, "text": x.Fields.Text, "label": x.Fields.Label, "relations": x.Fields.Relations}
	create := obj{"request_id": x.RequestID, "channel": "local", "study": x.Study, "base_run": x.Base, "fields": columns, "selection": x.Selection, "goal": x.Goal, "by": x.By, "limits": x.Limits}

	var channels struct {
		Channels []struct {
			ID     string        `json:"id"`
			Access *agent.Access `json:"access"`
		} `json:"channels"`
	}
	api.ask(t, 200, "channels", nil, &channels)
	if len(channels.Channels) != 1 || channels.Channels[0].Access == nil || channels.Channels[0].Access.SamplePassed.Passed {
		t.Fatal(string(encodeTest(channels)))
	}
	var a agent.Access
	probe := obj{"request_id": "ability", "body": obj{"study": x.Study, "base_run": x.Base, "fields": columns, "by": x.By, "proposal": f.proposal(t, "capability-preview").ID, "sample": string(data(t, "../../examples/p04-agents/capability/records.csv"))}}
	for range 2 {
		api.ask(t, 200, "channels/local/capability", probe, &a)
		if !a.SamplePassed.Passed || len(a.Steps) != 5 {
			t.Fatal(string(encodeTest(a)))
		}
	}

	var shown struct {
		Created bool       `json:"created"`
		Copy    agent.Copy `json:"visible_copy"`
	}
	api.ask(t, 200, "tasks", create, &shown)
	var sent struct {
		Record  struct{ SHA256 string }
		Content string
	}
	api.ask(t, 200, "egress/"+shown.Copy.ID, nil, &sent)
	if shown.Created || sent.Record.SHA256 != shown.Copy.SHA256 || !strings.Contains(sent.Content, "comment_id") || strings.Contains(sent.Content, "c00650") {
		t.Fatal(string(encodeTest(shown)), sent)
	}
	create["copy_sha256"] = strings.Repeat("0", 64)
	if code, e := api.call("tasks", create, nil); e != nil || code == 200 {
		t.Fatal("created without the copy that was shown", code, e)
	}
	// The same request comes from the command and twice from the window.
	id := f.create(t, x)
	api.refused(t, 409, "conflict", "tasks", create) // still with another copy
	r, e := agent.Open(f.runs, f.work)
	require(t, e)
	defer r.Close()
	name := func(turn int) string {
		job, e := r.CallJob(id, turn, "call-normal-"+string(rune('0'+turn)))
		require(t, e)
		return `"` + job + `"`
	}
	f.play(t, "model/normal.json", `"$base"`, `"`+f.base+`"`, `"$group"`, name(3), `"$group_run"`, name(5), `"$global"`, name(7))
	create["copy_sha256"] = shown.Copy.SHA256
	var group sync.WaitGroup
	for range 2 {
		group.Go(func() {
			var made taskCreated
			if code, e := api.call("tasks", create, &made); e != nil || code != 200 || made.TaskID != id {
				t.Error(code, e, made)
			}
		})
	}
	group.Wait()
	// The copy that was shown belongs to the request.
	create["copy_sha256"] = strings.Repeat("0", 64)
	if code, e := api.call("tasks", create, nil); e != nil || code != 409 {
		t.Fatal("answered for another copy", code, e)
	}
	create["copy_sha256"] = shown.Copy.SHA256
	v := f.settled(t, id)
	if v.State.State != "waiting" || v.State.Waiting != "authorization" {
		t.Fatal(v.State)
	}
	turns := len(v.Agent.Turns)
	// The next core says the same without asking the model again.
	var core serve.Core
	api.ask(t, 200, "core", nil, &core)
	require(t, syscall.Kill(core.PID, syscall.SIGTERM))
	ended(t, api)
	f.api = f.serve(t)
	api = f.api
	if later := f.settled(t, id); later.State != v.State || len(later.Agent.Turns) != turns {
		t.Fatal(later.State, v.State)
	}

	take := obj{"request_id": "take", "body": obj{"by": "tester"}}
	var held struct {
		Takeover jobs.Takeover `json:"takeover"`
		Cost     int64         `json:"cost"`
	}
	for range 2 {
		api.ask(t, 200, "tasks/"+id+"/takeover", take, &held)
	}
	if held.Takeover.TaskID != id || held.Cost == 0 {
		t.Fatal(string(encodeTest(held)))
	}
	// Permission for the run arrives too late, whoever asks for it.
	call, e := f.Jobs().Get(v.State.Job)
	require(t, e)
	api.refused(t, 404, "not_found", "code-grants/"+call.Proposal, nil) // it changes no code
	status, e := f.ProposalStatus(call.Proposal)
	require(t, e)
	_, e = f.Authorize("tester", "", []branch.Item{{Proposal: call.Proposal, Version: status.Previews[len(status.Previews)-1]}}, 1)
	require(t, e)
	api.refused(t, 409, "taken_over", "tasks/"+id+"/resume", obj{"request_id": "early"})
	var st agent.State
	f.task(t, &st, "run", "-task", id)
	if v = f.settled(t, id); st.State != "taken_over" || len(v.Agent.Turns) != turns || v.Takeover == nil || slices.ContainsFunc(v.Jobs, func(j *jobs.Job) bool { return j.Kind == "run" }) {
		t.Fatal(st, string(encodeTest(v)))
	}

	draft := func(request string, base int, by, label, rule string) obj {
		return obj{"request_id": request, "body": obj{"draft_id": "rule", "task_id": id, "base_version": base, "by": by, "content": obj{"label": label, "rule": rule}}}
	}
	for range 2 {
		api.ask(t, 200, "drafts", draft("d1", 0, "tester", "a", "x"), nil)
	}
	api.ask(t, 200, "drafts", draft("d2", 1, "model", "a", "y"), nil)
	api.refused(t, 409, "draft_conflict", "drafts", draft("d3", 1, "tester", "b", "z"))
	var three struct {
		Start, Theirs, Yours jobs.Draft
		Fields               []string
	}
	api.ask(t, 409, "drafts", draft("d3", 1, "tester", "b", "z"), &three)
	if three.Start.Version != 1 || three.Theirs.By != "model" || three.Yours.By != "tester" || !slices.Equal(three.Fields, []string{"rule"}) {
		t.Fatalf("%+v", three)
	}
	var drafts struct {
		Drafts []struct {
			Version int
			Changed []string
			Invalid []string `json:"invalid_jobs"`
		}
	}
	api.ask(t, 200, "drafts?task="+id, nil, &drafts)
	if len(drafts.Drafts) != 1 || drafts.Drafts[0].Version != 2 || !slices.Equal(drafts.Drafts[0].Changed, []string{"rule"}) || len(drafts.Drafts[0].Invalid) != 1 {
		t.Fatalf("%+v", drafts)
	}

	api.refused(t, 409, "conflict", "tasks/agent-none/handback", obj{"request_id": "wrong", "body": obj{"takeover_id": held.Takeover.ID, "by": "tester"}})
	if v = f.settled(t, id); v.Takeover == nil {
		t.Fatal("another task ended the takeover")
	}
	back := obj{"request_id": "back", "body": obj{"takeover_id": held.Takeover.ID, "by": "tester", "exceptions": []string{"c00650"}}}
	for range 2 {
		api.ask(t, 200, "tasks/"+id+"/handback", back, nil)
	}
	api.ask(t, 200, "tasks/"+id+"/pause", obj{"request_id": "pause"}, nil)
	f.task(t, &st, "run", "-task", id)
	if v = f.settled(t, id); st.State != "paused" || !v.Paused || len(v.Agent.Turns) != turns {
		t.Fatal(st, string(encodeTest(v)))
	}
	api.ask(t, 200, "tasks/"+id+"/resume", obj{"request_id": "go"}, nil)
	if v = f.settled(t, id); v.State.State != "completed" || len(v.Agent.Turns) != 8 || v.Agent.Usage.Settled != 1032 {
		t.Fatal(string(encodeTest(v)))
	}
	// A result counts as seen once somebody reads the delivery that has it.
	noted := func() bool {
		log, e := os.ReadFile(filepath.Join(f.work, "sessions", x.Study+"@synthetic", "activity.jsonl"))
		return e == nil && strings.Contains(string(log), `"surface":"task"`)
	}
	if noted() {
		t.Fatal("nobody read a result, and it was written down")
	}
	records, e := filepath.Glob(filepath.Join(f.work, "egress", "*.json"))
	require(t, e)
	with := 0
	for _, file := range records {
		api.ask(t, 200, "egress/"+strings.TrimSuffix(filepath.Base(file), ".json"), nil, &sent)
		if strings.Contains(sent.Content, `"coefficient":`) {
			with++
		}
	}
	if with == 0 || !noted() {
		t.Fatal("deliveries with a result:", with, "written down:", noted())
	}
	// Late copies of earlier requests change nothing.
	api.ask(t, 200, "tasks/"+id+"/pause", obj{"request_id": "pause"}, nil)
	api.ask(t, 200, "tasks/"+id+"/takeover", take, nil)
	if v = f.settled(t, id); v.Paused || v.Takeover != nil || v.State.State != "completed" {
		t.Fatal(string(encodeTest(v)))
	}
	api.refused(t, 409, "conflict", "tasks/"+id+"/pause", obj{"request_id": "go"})
	// The answer to the creation does not depend on settings that are gone.
	require(t, os.Remove(filepath.Join(f.work, "channel-settings", "local.json")))
	var made taskCreated
	if api.ask(t, 200, "tasks", create, &made); made.TaskID != id || len(f.settled(t, id).Agent.Turns) != 8 {
		t.Fatal(made)
	}

	var list struct {
		Events []jobs.Event `json:"events"`
	}
	api.ask(t, 200, "events?after=3", nil, &list)
	if len(list.Events) < 10 || list.Events[0].Seq != 4 {
		t.Fatal(list)
	}
	q, e := http.NewRequestWithContext(t.Context(), "GET", api.URL+"/v1/events/stream?after=3", nil)
	require(t, e)
	q.Header.Set("Authorization", "Bearer "+api.Token)
	stream, e := http.DefaultClient.Do(q)
	require(t, e)
	defer stream.Body.Close()
	if line, e := bufio.NewReader(stream.Body).ReadString('\n'); e != nil || line != "id: 4\n" {
		t.Fatal(line, e)
	}
}

func TestDeskDecisions(t *testing.T) {
	t.Parallel()
	f := taskSetup(t)
	f.share(t)
	api := f.api
	var p policy.Policy
	api.ask(t, 200, "policy/t01?synthetic=true", nil, &p)
	if p.Version != 1 || len(p.Grants) != 10 {
		t.Fatal(string(encodeTest(p)))
	}
	// A grant can be written from what the core says about its object.
	for _, g := range p.Grants {
		var o policy.Object
		api.ask(t, 200, "grant-objects/"+f.base+"?study=t01&selection="+g.Object.Selection, nil, &o)
		if len(o.Scripts) == 0 || len(o.Scopes) != 0 {
			t.Fatal(string(encodeTest(o)))
		}
		if o.Scopes = g.Object.Scopes; string(encodeTest(o)) != string(encodeTest(g.Object)) {
			t.Fatal(string(encodeTest(o)), string(encodeTest(g.Object)))
		}
	}
	for _, path := range []string{f.base + "?study=t02", f.base, "none?study=t01", f.base + "?study=t01&selection=sel-none"} {
		api.refused(t, 404, "not_found", "grant-objects/"+path, nil)
	}
	p.Grants = p.Grants[:1]
	publish := func(request, confirm string, base int) obj {
		return obj{"request_id": request, "body": obj{"base_version": base, "confirm": confirm, "policy": p}}
	}
	api.refused(t, 403, "unauthorized", "policy/t01", publish("p1", "", 1))
	api.refused(t, 400, "bad_request", "policy/t02", publish("p2", "我確認這份策略", 1))
	unsaid := publish("p5", "我確認這份策略", 1)
	unsaid["body"].(obj)["policy"] = policy.Policy{Study: "t01", Channels: p.Channels}
	api.refused(t, 400, "bad_request", "policy/t01", unsaid)
	loose := p
	loose.Grants = slices.Clone(p.Grants)
	loose.Grants[0].Object.Synthetic = jobs.Unsaid
	unsaid["request_id"], unsaid["body"].(obj)["policy"] = "p6", loose
	var named struct {
		Error struct{ Code, Message string }
	}
	api.ask(t, 409, "policy/t01", unsaid, &named)
	if named.Error.Code != "unverified" || !strings.Contains(named.Error.Message, "授予 "+p.Grants[0].ID) {
		t.Fatal(named)
	}
	// The real study of the same id has a policy and limits of its own.
	var none policy.Policy
	api.ask(t, 200, "policy/t01?synthetic=false", nil, &none)
	if none.Version != 0 || len(none.Grants) != 0 {
		t.Fatal(string(encodeTest(none)))
	}
	for _, route := range []string{"policy/t01", "policy/t01?synthetic=", "policy/t01?synthetic=1", "policy/t01?synthetic=true&synthetic=false", "budget?study=t01", "budget?synthetic=true"} {
		api.refused(t, 400, "bad_request", route, nil)
	}
	api.refused(t, 400, "bad_request", "channels/local/probe", obj{"request_id": "unsaid", "body": obj{"study": "t01"}})
	api.refused(t, 409, "conflict", "policy/t01", publish("p3", "我確認這份策略", 7))
	for range 2 {
		var now policy.Policy
		api.ask(t, 200, "policy/t01", publish("p4", "我確認這份策略", 1), &now)
		if now.Version != 2 || len(now.Grants) != 1 {
			t.Fatal(string(encodeTest(now)))
		}
	}
	var money struct {
		Config struct {
			Version int              `json:"version"`
			Prices  map[string]int64 `json:"prices"`
		} `json:"config"`
	}
	api.ask(t, 200, "budget?study=t01&synthetic=true", nil, &money)
	change := func(request, confirm string) obj {
		return obj{"request_id": request, "body": obj{"base_version": money.Config.Version, "confirm": confirm, "config": obj{"prices": obj{"local/model_call": 5}}}}
	}
	api.refused(t, 403, "unauthorized", "budget", change("b1", "yes"))
	api.ask(t, 200, "budget", change("b2", "我確認這份額度與價格"), nil)
	api.ask(t, 200, "budget?study=t01&synthetic=true", nil, &money)
	if money.Config.Prices["local/model_call"] != 5 {
		t.Fatal(money)
	}
	var all struct {
		Acceptance []struct {
			Path            string
			Synthetic, Real struct{ Status string }
		}
	}
	api.ask(t, 200, "acceptance", nil, &all)
	if len(all.Acceptance) != 4 || all.Acceptance[0].Real.Status != "pending" || all.Acceptance[0].Synthetic.Status != "pending" {
		t.Fatal(all)
	}
	require(t, os.MkdirAll(filepath.Join(f.work, "acceptance"), 0700))
	proof, blank := []string{"V337"}, []string{" "}
	open := obj{"status": "pending", "missing": []string{"模型帳號"}}
	for name, c := range map[string]struct {
		synthetic, real obj
		ok              bool
	}{
		"pass":           {obj{"status": "pass", "evidence": proof}, open, true},
		"fail":           {obj{"status": "fail", "evidence": proof}, open, true},
		"both":           {obj{"status": "pass", "evidence": proof}, obj{"status": "pass", "evidence": proof}, true},
		"no evidence":    {obj{"status": "pass", "evidence": []string{}}, open, false},
		"blank evidence": {obj{"status": "pass", "evidence": blank}, open, false},
		"unproven fail":  {obj{"status": "fail"}, open, false},
		"no result":      {obj{"status": "pending", "missing": proof}, open, false},
		"unknown":        {obj{"status": "done", "evidence": proof}, open, false},
		"needs nothing":  {obj{"status": "pass", "evidence": proof}, obj{"status": "pending"}, false},
		"blank need":     {obj{"status": "pass", "evidence": proof}, obj{"status": "pending", "missing": blank}, false},
		"real, unproven": {obj{"status": "pass", "evidence": proof}, obj{"status": "pass"}, false},
		"real, blank":    {obj{"status": "pass", "evidence": proof}, obj{"status": "fail", "evidence": blank}, false},
	} {
		require(t, os.WriteFile(filepath.Join(f.work, "acceptance", "direct.json"), encodeTest(obj{"schema": "ariadne.acceptance/v1", "path": "direct", "synthetic": c.synthetic, "real": c.real}), 0600))
		if !c.ok {
			if code, e := api.call("acceptance", nil, nil); e != nil || code != 409 {
				t.Error(name, code, e)
			}
			continue
		}
		api.ask(t, 200, "acceptance", nil, &all)
		if i := slices.IndexFunc(all.Acceptance, func(x struct {
			Path            string
			Synthetic, Real struct{ Status string }
		}) bool {
			return x.Path == "direct"
		}); i < 0 || all.Acceptance[i].Synthetic.Status != c.synthetic["status"] || all.Acceptance[i].Real.Status != c.real["status"] {
			t.Error(name, all)
		}
	}

	// A script change is shown as it was recorded, or not at all.
	hash := func(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
	script := []byte("print(1)\n")
	files := []obj{{"path": "a.py", "op": "add", "before_sha256": "", "after_sha256": hash(script), "kind": "code"}}
	changeID := "cc-" + hash(encodeTest(obj{"job": "job-fake", "files": files}))[:32]
	record := encodeTest(obj{"job": "job-fake", "files": files, "diff": "synthetic"})
	at := filepath.Join(f.work, "code_changes", changeID)
	require(t, os.MkdirAll(at+".files", 0700))
	require(t, os.WriteFile(filepath.Join(at+".files", hash(script)), script, 0600))
	require(t, os.WriteFile(at+".json", record, 0600))
	var got struct {
		SHA256 string
		Change struct{ Job, Diff string }
	}
	api.ask(t, 200, "code-changes/"+changeID, nil, &got)
	if got.Change.Job != "job-fake" || got.Change.Diff != "synthetic" || got.SHA256 != hash(record) {
		t.Fatal(got)
	}
	require(t, os.WriteFile(filepath.Join(at+".files", hash(script)), []byte("print(2)\n"), 0600))
	api.refused(t, 409, "stale", "code-changes/"+changeID, nil)

	for _, route := range []string{"jobs/none", "tasks/agent-none", "code-changes/none", "code-grants/none", "egress/none", "drafts/none"} {
		if code, e := api.call(route, nil, nil); e != nil || code != 404 {
			t.Error(route, code, e)
		}
	}
	for name, body := range map[string]any{
		"no id":   obj{"body": obj{}},
		"path":    obj{"request_id": "../x"},
		"unknown": obj{"request_id": "u", "body": obj{"force": true}},
	} {
		if code, e := api.call("tasks/task/stop", body, nil); e != nil || code != 400 {
			t.Error(name, code, e)
		}
	}
	without := api
	without.Token = strings.Repeat("0", 64)
	for _, route := range []string{"tasks", "events", "policy/t01?synthetic=true", "channels"} {
		if code, e := without.call(route, nil, nil); e != nil || code != 401 {
			t.Error(route, code, e)
		}
	}
}

// A task goes on without a window only where the grant names the base and the
// selection that it works on.
func TestDeskBackground(t *testing.T) {
	t.Parallel()
	f := taskSetup(t)
	f.share(t)
	f.qualify(t)
	s := f.Jobs()
	publish := func(edit func(*policy.Policy)) {
		t.Helper()
		p, e := policy.Current(s, refs.Study{ID: "t01", Synthetic: true})
		require(t, e)
		edit(&p)
		require(t, policy.Publish(s, p, true, p.Version))
	}
	publish(func(p *policy.Policy) { p.Risks = []string{"model_call"} })
	id := f.create(t, f.input("background", "核对规则。"))
	f.api.ask(t, 200, "tasks/"+id+"/resume", obj{"request_id": "go"}, nil)
	job := f.settled(t, id).State.Job
	for _, x := range []struct {
		name string
		edit func(*policy.Object)
		want bool
	}{
		{"its own", func(*policy.Object) {}, true},
		{"another base", func(o *policy.Object) { o.BaseRunSHA256 = strings.Repeat("0", 64) }, false},
		{"another selection", func(o *policy.Object) { o.Selection, o.SelectionSHA256 = "sel-other", strings.Repeat("0", 64) }, false},
		{"no selection", func(o *policy.Object) { o.Selection, o.SelectionSHA256 = "", "" }, false},
	} {
		publish(func(p *policy.Policy) {
			ch := p.Channels["local"]
			ch.Autonomy = "explore"
			p.Channels["local"] = ch
			p.Grants = slices.DeleteFunc(p.Grants, func(g policy.Grant) bool { return g.Action == "background" })
			i := slices.IndexFunc(p.Grants, func(g policy.Grant) bool {
				return g.Action == "model_call" && g.Fingerprint == ch.Fingerprint && g.Object.Selection == f.selection
			})
			g := p.Grants[i]
			g.ID, g.Action = "alone", "background"
			x.edit(&g.Object)
			p.Grants = append(p.Grants, g)
		})
		var task, step struct {
			Background bool `json:"background"`
		}
		f.api.ask(t, 200, "tasks/"+id, nil, &task)
		f.api.ask(t, 200, "jobs/"+job, nil, &step)
		if task.Background != x.want || step.Background != x.want {
			t.Error(x.name, task, step)
		}
	}
}

// Work that a risk stopped goes on only with the words of the researcher, a
// reason and a review by another model.
func TestDeskRisk(t *testing.T) {
	t.Parallel()
	f := taskSetup(t)
	f.share(t)
	f.qualify(t)
	var peer agent.Access
	f.task(t, &peer, "probe", "-study", "t01", "-synthetic", "true", "-channel", f.write(t, "peer.json", model.Settings{ID: "peer", Provider: "fake", Model: policy.Model{Vendor: "another", Name: "reviewer", Version: "1"}, Script: filepath.Join(f.dir, "peer-script.json")}))
	require(t, os.WriteFile(filepath.Join(f.work, "channel-settings", "peer.json"), data(t, filepath.Join(f.dir, "peer.json")), 0600))
	s := f.Jobs()
	p, e := policy.Current(s, refs.Study{ID: "t01", Synthetic: true})
	require(t, e)
	p.Risks = []string{"propose"}
	p.Channels["peer"] = policy.Channel{Fingerprint: peer.Executor, Autonomy: "trial", Egress: "summary"}
	for _, g := range slices.Clone(p.Grants) {
		if name, ok := strings.CutSuffix(g.ID, "-model_call"); ok {
			g.ID, g.Action = name+"-resume", "resume_after_risk"
			p.Grants = append(p.Grants, g)
			g.ID, g.Action, g.Fingerprint = name+"-peer", "model_call", peer.Executor
			p.Grants = append(p.Grants, g)
		}
	}
	require(t, policy.Publish(s, p, true, p.Version))

	id := f.create(t, f.input("risk", "核对产品月 08-2025-05 的规则。"))
	f.play(t, "model/normal.json", `"$base"`, `"`+f.base+`"`)
	f.api.ask(t, 200, "tasks/"+id+"/resume", obj{"request_id": "go"}, nil)
	v := f.settled(t, id)
	if v.State.State != "waiting" || v.State.Waiting != "paused" {
		t.Fatal(v.State)
	}
	job := v.State.Job
	approve := func(request, confirm, reason string) obj {
		return obj{"request_id": request, "body": obj{"confirm": confirm, "reason": reason}}
	}
	const words = "我批准繼續這項工作"
	f.api.refused(t, 403, "unauthorized", "jobs/"+job+"/resume", approve("a1", "", "已核对"))
	f.api.refused(t, 403, "unauthorized", "jobs/"+job+"/resume", approve("a2", words, " "))
	f.api.refused(t, 409, "risk", "jobs/"+job+"/resume", approve("a3", words, "已核对"))

	ask := func(request, channel string) obj { return obj{"request_id": request, "body": obj{"channel": channel}} }
	review := "jobs/" + job + "/review"
	f.api.refused(t, 404, "not_found", review, ask("r0", "nobody"))
	// Neither the author nor a channel without a passed sample may review.
	f.api.refused(t, 409, "risk", review, ask("r1", "local"))
	f.api.refused(t, 409, "access", review, ask("r2", "peer"))
	require(t, agent.PassTrial(s, "peer", peer.Executor, "synthetic", "合成樣例"))
	verdict := "先核对同文评论的账号，系数约为 " + f.quoted(t) + "。"
	f.write(t, "peer-script.json", obj{"turns": []any{obj{"expect": obj{"tools": []string{}, "contains": "08-2025-05"},
		"response": obj{"text": "Disagree\n" + verdict, "tool_calls": []any{}, "usage": obj{"input_tokens": 3, "output_tokens": 4}, "request_id": "synthetic-review-1"}}}})
	if got := f.surfaces(t); len(got) != 0 {
		t.Fatal("no result was shown yet:", got)
	}
	var got jobView
	f.api.ask(t, 200, review, ask("r3", "peer"), &got)
	// The price of the reviewer is not known, so the review waits first.
	asked := jobs.ID(got.Risk.Review.RequestID)
	var waits jobView
	f.api.ask(t, 200, "jobs/"+asked, nil, &waits)
	if got.Verdict != nil || waits.Waiting != "budget_confirm" {
		t.Fatal(string(encodeTest(got)), string(encodeTest(waits)))
	}
	f.api.ask(t, 200, "budget/confirm", obj{"request_id": "r4", "body": obj{"job_id": asked, "amount": 50, "confirm": "我接受這次費用"}}, nil)
	f.api.ask(t, 200, "jobs/"+job, nil, &got)
	if got.Verdict == nil || got.Verdict.Conclusion != policy.Disagree || got.Verdict.Reason != verdict || got.Verdict.Reviewer != peer.Executor {
		t.Fatal(string(encodeTest(got)))
	}
	// The reviewer repeats a result, and with that the researcher has seen it.
	if got := f.surfaces(t); !slices.Equal(got, []string{"task"}) {
		t.Fatal(got)
	}
	f.api.ask(t, 200, "jobs/"+asked, nil, &waits)
	if waits.Outcome != "succeeded" || waits.Cost != 7 || waits.CostState != "settled" {
		t.Fatal(string(encodeTest(waits)))
	}
	f.api.refused(t, 409, "conflict", review, ask("r5", "peer"))
	f.api.refused(t, 409, "risk", "jobs/"+job+"/resume", approve("a5", words, "已核对"))
	approve = func(request, confirm, reason string) obj {
		return obj{"request_id": request, "body": obj{"confirm": confirm, "reason": reason, "dissent_seen": true}}
	}
	for range 2 {
		got = jobView{}
		f.api.ask(t, 200, "jobs/"+job+"/resume", approve("a4", words, "已核对"), &got)
		if got.Outcome != "succeeded" || got.Risk == nil || !got.Risk.Approved {
			t.Fatal(string(encodeTest(got)))
		}
	}
}

type jobView struct {
	jobs.Job
	Risk    *policy.Risk         `json:"risk"`
	Verdict *policy.ReviewResult `json:"verdict"`
}

// forget leaves a request as a core does that ends before it kept the answer.
func (f *taskFixture) forget(t *testing.T, request string) {
	t.Helper()
	name := filepath.Join(f.work, "core-requests", request+".json")
	var x obj
	require(t, json.Unmarshal(data(t, name), &x))
	if x["answer"] == nil {
		t.Fatal(request, x)
	}
	delete(x, "answer")
	require(t, os.WriteFile(name, encodeTest(x), 0600))
}

// A reply that was cut short was paid for. Only a new decision sends its step
// again, not the late copy of a request that already led to it.
func TestDeskCutReply(t *testing.T) {
	t.Parallel()
	f := taskSetup(t)
	f.share(t)
	f.qualify(t)
	var script map[string]any
	require(t, json.Unmarshal(data(t, "../../examples/p04-agents/model/normal.json"), &script))
	turns := script["turns"].([]any)
	turns[1].(obj)["response"].(obj)["cut"] = true
	raw := strings.ReplaceAll(string(encodeTest(script)), "$base", f.base)
	require(t, os.WriteFile(f.script, []byte(raw), 0600))
	id := f.create(t, f.input("cut", "核对产品月 08-2025-05 的规则。"))
	sent := 1
	for _, x := range []struct {
		request, op string
		body        obj
	}{{"go", "resume", obj{}}, {"again", "resume", obj{}}, {"word", "inputs", obj{"text": "请继续核对。"}}} {
		ask := obj{"request_id": x.request, "body": x.body}
		f.api.ask(t, 200, "tasks/"+id+"/"+x.op, ask, nil)
		sent++
		for range 3 {
			v := f.settled(t, id)
			if v.State.State != "failed" || v.State.Detail != "reply_incomplete" || len(v.Agent.Turns) != sent || v.Agent.Turns[sent-1].Outcome != "failed" {
				t.Fatal(x.request, sent, string(encodeTest(v)))
			}
			f.forget(t, x.request)
			f.api.ask(t, 200, "tasks/"+id+"/"+x.op, ask, nil)
		}
	}
}

// quoted is the result of the base run as an assistant would write it.
func (f *taskFixture) quoted(t *testing.T) string {
	t.Helper()
	c, e := lineage.Open(filepath.Join(f.runs, f.base)).Coefficient()
	require(t, e)
	x, e := strconv.ParseFloat(c.Estimate, 64)
	require(t, e)
	return strconv.FormatFloat(x, 'e', 2, 64)
}

// surfaces are the places where a result was shown.
func (f *taskFixture) surfaces(t *testing.T) (out []string) {
	t.Helper()
	log, e := (&session.Store{Workspace: f.work, Study: archived}).Events()
	require(t, e)
	for _, x := range log {
		if x.Type == session.ResultShown {
			out = append(out, x.Surface)
		}
	}
	return out
}

// An assistant repeats a result in its reply. Whoever reads that, in whatever
// way, has seen the result.
func TestTaskQuotesResult(t *testing.T) {
	t.Parallel()
	f := taskSetup(t)
	f.share(t)
	f.qualify(t)
	said := f.quoted(t)
	var script map[string]any
	require(t, json.Unmarshal(data(t, "../../examples/p04-agents/model/normal.json"), &script))
	turn := script["turns"].([]any)[0].(obj)
	turn["response"].(obj)["text"], turn["response"].(obj)["tool_calls"] = "系数约为 "+said+"。", []any{}
	f.write(t, "script.json", obj{"synthetic": true, "turns": []any{turn}})
	id := f.create(t, f.input("quote", "核对产品月 08-2025-05 的规则。"))
	var st agent.State
	f.task(t, &st, "run", "-task", id)
	if got := f.surfaces(t); len(got) != 0 {
		t.Fatal("nobody read the reply yet:", got)
	}

	log := filepath.Join(f.work, "sessions", archived.Dir())
	stop := func() {
		t.Helper()
		var core serve.Core
		f.api.ask(t, 200, "core", nil, &core)
		require(t, syscall.Kill(core.PID, syscall.SIGTERM))
		ended(t, f.api)
	}
	command := func(op string) func() {
		return func() {
			raw, e := f.command("task", op, "-task", id).Output()
			require(t, e)
			if !strings.Contains(string(raw), said) {
				t.Errorf("%s: %s", op, raw)
			}
		}
	}
	ask := func(path string) func() {
		return func() {
			f.api = f.serve(t) // a new one has nothing written down yet
			var got any
			f.api.ask(t, 200, path, nil, &got)
			if !strings.Contains(string(encodeTest(got)), said) {
				t.Errorf("%s: %s", path, encodeTest(got))
			}
			stop()
		}
	}
	stop()
	for _, x := range []struct {
		name, surface string
		look          func()
	}{{"task show", "command", command("show")}, {"list", "task", ask("tasks")}, {"detail", "task", ask("tasks/" + id)}, {"task stop", "command", command("stop")}} {
		require(t, os.RemoveAll(log))
		x.look()
		if got := f.surfaces(t); !slices.Equal(got, []string{x.surface}) {
			t.Errorf("%s: %v", x.name, got)
		}
	}

	// Nobody can write it down, so nobody gets to read it.
	require(t, os.RemoveAll(log))
	require(t, os.MkdirAll(filepath.Join(log, "activity.jsonl"), 0700))
	for _, op := range []string{"show", "stop"} {
		c := f.command("task", op, "-task", id)
		c.Stderr = nil
		if raw, e := c.Output(); e == nil || len(raw) != 0 {
			t.Errorf("%s: %v %s", op, e, raw)
		}
	}
	f.api = f.serve(t)
	for _, path := range []string{"tasks", "tasks/" + id} {
		f.api.refused(t, 503, "unrecorded", path, nil)
	}
	f.api.refused(t, 503, "unrecorded", "tasks/"+id+"/stop", obj{"request_id": "stop"})
	// What has no reply is still there.
	f.api.ask(t, 200, "jobs?task="+id, nil, nil)
	var list struct{ Tasks []any }
	f.task(t, &list, "list")
	if !strings.Contains(string(encodeTest(list)), id) {
		t.Fatal(list)
	}
}

// What the researcher wrote at a handback goes to the next model and may come
// back in its replies. A bundle holds none of it.
func TestHandbackStaysHere(t *testing.T) {
	t.Parallel()
	const secret, typed = "只在交還說明裡的句子", "研究者直接輸入的句子"
	f := taskSetup(t)
	f.share(t)
	f.qualify(t)
	// Two turns: a call with the word as its argument, then a question.
	play := func(expect, word string) {
		var script map[string]any
		require(t, json.Unmarshal(data(t, "../../examples/p04-agents/model/normal.json"), &script))
		turns := script["turns"].([]any)[:2]
		for _, x := range turns {
			x.(obj)["expect"].(obj)["contains"] = expect
			x.(obj)["response"].(obj)["text"] = "收到：" + word
			x.(obj)["response"].(obj)["request_id"] = fmt.Sprintf("synthetic-%x", sha256.Sum256(encodeTest(x)))[:40]
		}
		turns[0].(obj)["response"].(obj)["tool_calls"].([]any)[0].(obj)["arguments"] = obj{"run": word}
		turns[1].(obj)["response"].(obj)["tool_calls"] = []any{}
		require(t, os.WriteFile(f.script, encodeTest(obj{"synthetic": true, "turns": turns}), 0600))
	}
	play("08-2025-05", f.base)
	from := f.create(t, f.input("first", "核对产品月 08-2025-05 的规则。"))
	f.api.ask(t, 200, "tasks/"+from+"/inputs", obj{"request_id": "typed", "body": obj{"text": typed}}, nil)
	f.settled(t, from)
	var held struct {
		Takeover jobs.Takeover `json:"takeover"`
	}
	f.api.ask(t, 200, "tasks/"+from+"/takeover", obj{"request_id": "take", "body": obj{"by": "tester"}}, &held)
	f.api.ask(t, 200, "tasks/"+from+"/handback", obj{"request_id": "back", "body": obj{"takeover_id": held.Takeover.ID, "by": "tester", "exceptions": []string{secret}}}, nil)

	play(secret, secret)
	x := f.input("second", "")
	var made taskCreated
	f.api.ask(t, 200, "tasks", obj{"request_id": "second", "channel": "local", "study": x.Study, "base_run": x.Base, "fields": obj{"key": x.Fields.Key, "account": x.Fields.Account, "text": x.Fields.Text, "label": x.Fields.Label, "relations": x.Fields.Relations}, "selection": x.Selection, "goal": "", "by": x.By, "limits": x.Limits, "continues_from": from}, &made)
	if v := f.settled(t, made.TaskID); v.State.Waiting != "researcher_input" || len(v.Agent.Turns) < 2 {
		t.Fatal(string(encodeTest(v)))
	}
	replies, e := filepath.Glob(filepath.Join(f.work, "tasks", made.TaskID, "turns", "*.json"))
	require(t, e)
	if len(replies) != 2 || !strings.Contains(string(data(t, replies[0])), secret) || !strings.Contains(string(data(t, replies[1])), secret) {
		t.Fatal("the model did not repeat it", replies)
	}

	// A bundle waits until nothing is open any more.
	f.api.ask(t, 200, "tasks/"+made.TaskID+"/stop", obj{"request_id": "stop"}, nil)
	q := bundle.Request{Profile: bundle.Handoff, Study: bundle.Study{ID: "t01", Synthetic: true}}
	plan, e := bundle.Preview(f.runs, f.work, q)
	if e != nil {
		t.Fatalf("%#v", e)
	}
	_, e = bundle.Export(f.runs, f.work, bundle.ExportRequest{Request: q, RequestID: "words", PreviewSHA256: plan.PreviewSHA256})
	require(t, e)
	z, e := zip.OpenReader(filepath.Join(f.work, "bundles", "words.zip"))
	require(t, e)
	defer z.Close()
	ordinary, turnsKept := false, 0
	for _, m := range z.File {
		r, e := m.Open()
		require(t, e)
		text, e := io.ReadAll(r)
		require(t, e)
		require(t, r.Close())
		if strings.Contains(string(text), secret) {
			t.Error("left in", m.Name)
		}
		ordinary = ordinary || strings.Contains(string(text), typed)
		if strings.Contains(m.Name, "tasks/"+made.TaskID+"/turns/") {
			t.Error("reply left in", m.Name)
		}
		if strings.Contains(m.Name, "tasks/"+from+"/turns/") {
			turnsKept++
		}
	}
	if !ordinary || turnsKept == 0 {
		t.Fatal("the rest of the work is missing", ordinary, turnsKept)
	}
}
