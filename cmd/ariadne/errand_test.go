package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/assist"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ideas"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/yuki"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/yuki/yukitest"
)

const errandToken = "synthetic-errand-token-91"

// errandFixture has a synthetic assistant and a synthetic Yuki service, and a
// policy that lets both do one kind of work.
type errandFixture struct {
	*jobFixture
	api   apiClient
	tools string // the assistant writes here
	yuki  *remote
	sha   string
	fps   map[string]string
}

// remote is a Yuki service whose one Work is under the control of a test.
type remote struct {
	*yukitest.Service
	mu      sync.Mutex
	work    map[string]any
	version string // of the input, as it was submitted
	device  string
	refuse  int // so many cancellations meet a version conflict
	events  []any
}

func (r *remote) set(state string, revision int, active bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.work = yukitest.Root("w1", state, revision, active)
}
func newRemote(t *testing.T) *remote {
	r := &remote{device: "device-1", Service: yukitest.Serve(t, errandToken, "synthetic-entry")}
	r.set("succeeded", 2, false)
	const content = "合成產物\n"
	r.View = func(string) yukitest.View {
		r.mu.Lock()
		defer r.mu.Unlock()
		return yukitest.View{Works: []map[string]any{r.work}}
	}
	r.Handle = func(w http.ResponseWriter, q *http.Request, body []byte) bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		switch q.URL.Path {
		case "/client/v1/messages":
			var sent yukitest.Submission
			json.Unmarshal(body, &sent)
			r.version = sent.AgentTarget.Version
			return false
		case "/client/v1/works/w1":
			v := map[string]any{"artifact": map[string]any{"id": "report-1", "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(content)))}}
			for k, x := range r.work {
				v[k] = x
			}
			yukitest.Reply(w, 200, v)
		case "/client/v1/works/w1/cancel":
			if r.refuse > 0 {
				r.refuse--
				yukitest.Reply(w, 409, map[string]any{"error": "version_conflict"})
				break
			}
			r.work = yukitest.Root("w1", "cancelled", 9, false)
			yukitest.Reply(w, 200, map[string]any{})
		case "/client/v1/works/w1/steps":
			yukitest.Reply(w, 200, map[string]any{"steps": []any{map[string]any{"operation_id": "op-1"}}})
		case "/agents/v1/operations/op-1":
			yukitest.Reply(w, 200, map[string]any{"operation_id": "op-1", "device_id": r.device, "instance_id": "instance-1", "input_version": r.version})
		case "/client/v1/artifacts/report-1":
			yukitest.Reply(w, 200, map[string]any{"content": content})
		case "/client/v1/conversations/notes/events":
			page := r.events
			if q.URL.Query().Get("after") != "" {
				page = []any{}
			}
			yukitest.Reply(w, 200, map[string]any{"events": page})
		default:
			return false
		}
		return true
	}
	return r
}

func errandSetup(t *testing.T) *errandFixture {
	t.Helper()
	f := &errandFixture{jobFixture: jobSetup(t, nil), tools: t.TempDir(), yuki: newRemote(t), fps: map[string]string{}}
	require(t, os.WriteFile(f.tools+"/agent.py", data(t, "../../examples/p04-agents/assist/fake_assist.py"), 0600))
	tool := f.tools + "/tool"
	require(t, os.WriteFile(tool, []byte(fmt.Sprintf("#!/bin/sh\nT='%s'\ncase \"$1\" in --version) echo 'synthetic 1'; exit;; --login-status) exit;; esac\necho run >>\"$T/launches\"\nagent() { /usr/bin/python3 -I \"$T/agent.py\" \"$1\" \"$PWD\"; }\n. \"$T/body\"\n", f.tools)), 0700))
	f.does(t, "agent edit_pipeline")
	require(t, os.WriteFile(f.tools+"/token", []byte(errandToken+"\n"), 0600))
	settings := filepath.Join(f.work, "channel-settings")
	require(t, os.MkdirAll(settings, 0700))
	require(t, os.WriteFile(settings+"/helper.json", encodeTest(obj{"id": "helper", "provider": "assist", "adapter": "fake", "path": tool, "version": "1", "model": policy.Model{Vendor: "synthetic", Name: "synthetic", Version: "1"}, "limit_seconds": 60}), 0600))
	f.settings(t, "yuki", f.yuki.URL)
	f.api = f.serve(t)
	for _, id := range []string{"helper", "yuki"} {
		a := f.probe(t, id, "before")
		if !a.Found.Passed || !a.Handshake.Passed || !a.Authenticated.Passed || a.Authorized.Passed || a.SamplePassed.Passed || a.Executor == "" {
			t.Fatal(string(encodeTest(a)))
		}
		f.fps[id] = a.Executor
	}
	v, e := baseline.OpenVerified(filepath.Join(f.runs, f.base))
	require(t, e)
	f.sha = v.RunSHA256()
	v.Close()
	f.publish(t, func(*policy.Policy) {})
	b, e := budget.Current(f.Jobs())
	require(t, e)
	b.Prices = map[string]int64{"helper/assist_code": 5, "yuki/yuki_delegate": 3}
	require(t, budget.Publish(f.Jobs(), b, true, b.Version))
	return f
}

// settings describes a Yuki channel.
func (f *errandFixture) settings(t *testing.T, id, url string) {
	t.Helper()
	require(t, os.WriteFile(filepath.Join(f.work, "channel-settings", id+".json"), encodeTest(obj{"id": id, "provider": "yuki", "endpoint": url, "entry": "synthetic-entry", "device_id": "device-1", "instance_id": "instance-1", "credential": obj{"file": f.tools + "/token"}, "conversation": "notes", "timeout_seconds": 5}), 0600))
}

// detach replaces the core by one that is no child of the test, so that its end
// can be seen.
func (f *errandFixture) detach(t *testing.T) (detached, int) {
	t.Helper()
	d := detached{f.bin, f.runs, f.work}
	var core serve.Core
	f.api.ask(t, 200, "core", nil, &core)
	require(t, syscall.Kill(core.PID, syscall.SIGTERM))
	ended(t, f.api)
	f.api = d.attach(t)
	return d, d.record(t).PID
}

// quits ends a core and requires that it does not take longer.
func quits(t *testing.T, pid int, signal syscall.Signal, limit time.Duration) {
	t.Helper()
	began := time.Now()
	require(t, syscall.Kill(pid, signal))
	until(t, "the end of the core", func() bool { return syscall.Kill(pid, 0) != nil })
	if took := time.Since(began); took > limit {
		t.Fatal("the core took", took)
	}
}

// does sets what the assistant does next.
func (f *errandFixture) does(t *testing.T, body string) {
	t.Helper()
	require(t, os.WriteFile(f.tools+"/body", []byte(body+"\n"), 0600))
}
func (f *errandFixture) launches() int {
	raw, _ := os.ReadFile(f.tools + "/launches")
	return strings.Count(string(raw), "run")
}
func (f *errandFixture) probe(t *testing.T, id, request string) (a agent.Access) {
	t.Helper()
	f.api.ask(t, 200, "channels/"+id+"/probe", obj{"request_id": request + "-" + id, "body": obj{"study": "t01", "synthetic": true}}, &a)
	return a
}
func (f *errandFixture) publish(t *testing.T, edit func(*policy.Policy)) {
	t.Helper()
	p, e := policy.Current(f.Jobs(), refs.Study{ID: "t01", Synthetic: true})
	require(t, e)
	p.Study, p.Synthetic = "t01", jobs.Synthetic
	p.Channels, p.Grants = map[string]policy.Channel{}, nil
	for id, action := range map[string]string{"helper": "assist_code", "yuki": "yuki_delegate"} {
		p.Channels[id] = policy.Channel{Fingerprint: f.fps[id], Autonomy: "explore", Egress: "summary"}
		for _, a := range []string{action, "resume_after_risk"} {
			p.Grants = append(p.Grants, policy.Grant{ID: id + "-" + a, Fingerprint: f.fps[id], Action: a, Object: policy.Object{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: f.sha, WallSeconds: 60}, ExpiresAt: time.Now().Add(time.Hour)})
		}
	}
	edit(&p)
	require(t, policy.Publish(f.Jobs(), p, true, p.Version))
}
func (f *errandFixture) request(id, channel, goal string, trial bool) obj {
	return obj{"request_id": id, "channel": channel, "study": "t01", "base_run": f.base, "goal": goal, "by": "tester", "trial": trial,
		"fields": obj{"key": "comment_id", "account": "account", "text": "text", "label": "label", "relations": []string{"unit", "product", "month"}}}
}

type errandShown struct {
	Created bool   `json:"created"`
	Task    string `json:"task_id"`
	Job     string `json:"job_id"`
	Content []struct {
		ID     string `json:"id"`
		SHA256 string `json:"sha256"`
	} `json:"content"`
	SHA256 string `json:"content_sha256"`
}

// confirm shows the content of a request and adds its digest.
func (f *errandFixture) confirm(t *testing.T, in obj) errandShown {
	t.Helper()
	var shown errandShown
	f.api.ask(t, 200, "delegations", in, &shown)
	if shown.Created || shown.Task == "" || len(shown.SHA256) != 64 || len(shown.Content) == 0 {
		t.Fatal(string(encodeTest(shown)))
	}
	in["content_sha256"] = shown.SHA256
	return shown
}

type errandTask struct {
	State agent.State `json:"state"`
	Jobs  []*jobs.Job `json:"jobs"`
	Work  struct {
		Confirmed   bool                `json:"confirmed"`
		Result      *assist.Result      `json:"result"`
		Observation *yuki.Observation   `json:"observation"`
		Cancels     []yuki.Cancellation `json:"cancellations"`
	} `json:"delegation"`
}

func (f *errandFixture) look(t *testing.T, task string) (v errandTask) {
	t.Helper()
	f.api.ask(t, 200, "tasks/"+task, nil, &v)
	return v
}
func (f *errandFixture) reaches(t *testing.T, task, state string) (v errandTask) {
	t.Helper()
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if v = f.look(t, task); v.State.State == state {
			return v
		}
	}
	t.Fatal(state, string(encodeTest(v)))
	return v
}

// shown is what the window sees without asking the channel anything.
func (f *errandFixture) shown(t *testing.T, id string) agent.Access {
	t.Helper()
	var v struct {
		Channels []struct {
			ID     string        `json:"id"`
			Access *agent.Access `json:"access"`
		} `json:"channels"`
	}
	f.api.ask(t, 200, "channels?study=t01&synthetic=true", nil, &v)
	for _, c := range v.Channels {
		if c.ID == id && c.Access != nil {
			return *c.Access
		}
	}
	t.Fatal(string(encodeTest(v)))
	return agent.Access{}
}
func (f *errandFixture) passed(t *testing.T, id string) bool {
	return f.shown(t, id).SamplePassed.Passed
}

// An assistant works only on content that was shown and confirmed. A channel
// gets formal work after the program itself has checked a trial.
func TestErrandAssistant(t *testing.T) {
	t.Parallel()
	f := errandSetup(t)
	// The permission came after the last probe, and it can go again.
	for _, id := range []string{"helper", "yuki"} {
		if a := f.shown(t, id); !a.Authorized.Passed {
			t.Fatal(string(encodeTest(a)))
		}
	}
	f.publish(t, func(now *policy.Policy) { now.Grants = nil })
	if a := f.shown(t, "helper"); a.Authorized.Passed || !a.Authenticated.Passed {
		t.Fatal(string(encodeTest(a)))
	}
	f.publish(t, func(*policy.Policy) {})
	if a := f.probe(t, "helper", "after"); !a.Authorized.Passed {
		t.Fatal(string(encodeTest(a)))
	}
	// A request id that other work already has starts nothing.
	taken := f.request("taken", "helper", "撞號", true)
	require(t, f.Jobs().Locked(func() error {
		return f.Jobs().Task(jobs.Task{ID: "other", Study: "t01", Synthetic: jobs.Synthetic, By: "tester"})
	}))
	if _, e := f.Jobs().ExecuteExternal(jobs.Binding{Kind: "assist", RequestID: "taken", TaskID: "other", StepKey: "other", OriginStep: "other", Executor: f.fps["helper"], GrantIDs: []string{"helper-assist_code"}, PolicyVersion: 1, CopySHA256: strings.Repeat("0", 64), InstructionSHA256: strings.Repeat("0", 64)}, func(j *jobs.Job) error { return nil }); e != nil {
		t.Log(e)
	}
	if _, e := f.Jobs().Get(jobs.ID("taken")); e != nil {
		t.Fatal(e)
	}
	f.api.refused(t, 409, "conflict", "delegations", taken)
	formal := f.request("formal", "helper", "請整理清理腳本的參數寫法。", false)
	f.confirm(t, formal)
	f.api.refused(t, 409, "access", "delegations", formal)

	// A trial that changes data, or nothing, leaves nothing to check.
	var shown errandShown
	for i, does := range []string{"agent edit_data", "echo '# nothing changed'"} {
		f.does(t, does)
		bad := f.request(fmt.Sprint("bad-trial-", i), "helper", fmt.Sprint("試派零", i), true)
		shown = f.confirm(t, bad)
		f.api.ask(t, 200, "delegations", bad, nil)
		until(t, "the end of the trial", func() bool { return f.look(t, shown.Task).State.State != "running" })
		if v := f.look(t, shown.Task); v.Work.Result == nil || v.Work.Result.CodeChange != "" || f.passed(t, "helper") {
			t.Fatal(string(encodeTest(v)))
		}
	}

	f.does(t, "agent edit_pipeline")
	trial := f.request("trial", "helper", "試派二", true)
	shown = f.confirm(t, trial)
	if v := f.look(t, shown.Task); v.State.State != "idle" || v.Work.Confirmed || len(v.Jobs) != 0 {
		t.Fatal(string(encodeTest(v)))
	}
	f.api.ask(t, 200, "tasks/"+shown.Task+"/resume", obj{"request_id": "early"}, nil)
	until(t, "the early resume", func() bool { return f.look(t, shown.Task).State.State != "running" })
	if v := f.look(t, shown.Task); v.State.State != "idle" || len(v.Jobs) != 0 {
		t.Fatal("started before it was confirmed", string(encodeTest(v)))
	}
	for _, c := range shown.Content {
		var sent struct{ Content string }
		f.api.ask(t, 200, "egress/"+c.ID, nil, &sent)
		if sent.Content == "" || strings.Contains(sent.Content, "c00650") {
			t.Fatal(c.ID, len(sent.Content))
		}
	}
	right := trial["content_sha256"]
	trial["content_sha256"] = strings.Repeat("0", 64)
	f.api.refused(t, 409, "conflict", "delegations", trial)
	if f.launches() != 2 {
		t.Fatal("started without the confirmed content")
	}
	trial["content_sha256"] = right
	var first, again errandShown
	f.api.ask(t, 200, "delegations", trial, &first)
	f.api.ask(t, 200, "delegations", trial, &again)
	if !first.Created || first.Job != again.Job || first.Task != shown.Task {
		t.Fatal(first, again)
	}
	v := f.reaches(t, shown.Task, "completed")
	if len(v.Jobs) != 1 || v.Work.Result == nil || v.Work.Result.CodeChange == "" || f.launches() != 3 || !f.passed(t, "helper") {
		t.Fatal(f.launches(), string(encodeTest(v)))
	}
	// The delivered scripts run here only as a proposal, and only once the
	// policy names exactly this change.
	var change struct{ SHA256 string }
	f.api.ask(t, 200, "code-changes/"+v.Work.Result.CodeChange, nil, &change)
	var p branch.Proposal
	f.api.ask(t, 200, "proposals", obj{"request_id": "changed", "base": obj{"run": f.base}, "scope": "code", "changes": []any{}, "label": "l", "purpose": "p", "reason": "r", "created_by": "tester",
		"code": obj{"id": v.Work.Result.CodeChange, "sha256": change.SHA256, "impact": obj{"scope": "batch", "keys": []string{}}}}, &p)
	var need struct {
		Executor string `json:"executor_fingerprint"`
		Object   policy.Object
	}
	f.api.ask(t, 200, "code-grants/"+p.ID, nil, &need)
	if need.Executor != policy.Local() || need.Object.ChangeSHA256 == "" {
		t.Fatal(need)
	}
	if code, e := f.api.call("proposals/"+p.ID+"/previews", obj{"request_id": "early-preview"}, nil); e != nil || code != 403 {
		t.Fatal(code, e)
	}
	f.publish(t, func(now *policy.Policy) {
		now.Grants = append(now.Grants, policy.Grant{ID: "changed", Fingerprint: need.Executor, Action: "preview", Object: need.Object, ExpiresAt: time.Now().Add(time.Hour)})
	})
	var seen branch.Preview
	f.api.ask(t, 200, "proposals/"+p.ID+"/previews", obj{"request_id": "preview"}, &seen)
	if seen.Status != "succeeded" || !seen.InScope {
		t.Fatal(seen.Status, seen.Error)
	}

	f.api.ask(t, 200, "delegations", formal, &first)
	f.reaches(t, first.Task, "completed")
	formal["goal"] = "另一個目標"
	f.api.refused(t, 409, "conflict", "delegations", formal)
	delete(formal, "content_sha256")
	f.api.refused(t, 409, "conflict", "delegations", formal)
	if f.launches() != 4 {
		t.Fatal(f.launches())
	}

	// Stopping ends the assistant. Nothing of it counts as done.
	f.does(t, "sleep 60")
	long := f.request("long", "helper", "很久的工作", false)
	shown = f.confirm(t, long)
	f.api.ask(t, 200, "delegations", long, nil)
	f.reaches(t, shown.Task, "running")
	f.api.ask(t, 200, "tasks/"+shown.Task+"/stop", obj{"request_id": "stop-long"}, nil)
	f.reaches(t, shown.Task, "stopped")
}

// A goal that quotes a record is refused before anything of it is stored.
func TestErrandRestricted(t *testing.T) {
	t.Parallel()
	f := errandSetup(t)
	for i, goal := range []string{"看看 c00650 這一條", "憑據是 " + errandToken} {
		in := f.request(fmt.Sprint("quote-", i), "yuki", goal, true)
		f.api.refused(t, 403, "restricted", "delegations", in)
	}
	found := exec.Command("/usr/bin/grep", "-rlE", "c00650|"+errandToken, f.work)
	out, e := found.Output()
	var code *exec.ExitError
	if !errors.As(e, &code) || code.ExitCode() != 1 {
		t.Fatal(e, string(out))
	}
}

// Yuki gets one request, and no other channel the same change meanwhile.
func TestErrandRemote(t *testing.T) {
	t.Parallel()
	f := errandSetup(t)
	f.yuki.set("running", 1, true)
	in := f.request("trial", "yuki", "核對產品月的規則。", true)
	shown := f.confirm(t, in)
	if f.yuki.Count("POST", "/") != 0 {
		t.Fatal("sent before it was confirmed")
	}
	f.api.ask(t, 200, "delegations", in, nil)
	until(t, "the first reading", func() bool {
		v := f.look(t, shown.Task)
		return v.State.State == "running" && v.Work.Observation != nil && len(v.Work.Observation.Works) == 1
	})

	// Only the policy lets work go on without a window.
	alone := func(ends time.Duration) bool {
		t.Helper()
		f.publish(t, func(p *policy.Policy) {
			if ends > 0 {
				p.Grants = append(p.Grants, policy.Grant{ID: "alone", Fingerprint: f.fps["yuki"], Action: "background", Object: policy.Object{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: f.sha}, ExpiresAt: time.Now().Add(ends)})
			}
		})
		var v struct {
			Background bool `json:"background"`
		}
		f.api.ask(t, 200, "jobs/"+jobs.ID("trial"), nil, &v)
		job := v.Background
		if f.api.ask(t, 200, "tasks/"+shown.Task, nil, &v); v.Background != job {
			t.Fatal("the task and its job disagree")
		}
		return job
	}
	if alone(0) || !alone(time.Hour) || alone(0) {
		t.Fatal("the background permission does not follow the policy")
	}

	// The same change over another channel has to wait for this one.
	twin := f.request("twin", "helper", "核對產品月的規則。", true)
	f.confirm(t, twin)
	f.api.refused(t, 409, "conflict", "delegations", twin)
	if f.launches() != 0 {
		t.Fatal("the same change was given to two channels")
	}
	// Withdrawing the policy does not touch what is already there, and nothing
	// new goes out.
	f.publish(t, func(p *policy.Policy) { p.Grants = nil })
	late := f.request("late", "yuki", "撤權之後", true)
	f.confirm(t, late)
	if code, e := f.api.call("delegations", late, nil); e != nil || code != 403 {
		t.Fatal(code, e)
	}
	if f.yuki.Count("POST", "/") != 1 {
		t.Fatal("sent without a grant")
	}

	f.yuki.set("succeeded", 2, false)
	v := f.reaches(t, shown.Task, "completed")
	if j := v.Jobs[0]; j.Outcome != "succeeded" || j.CostState != "unknown" || f.yuki.Count("POST", "/") != 1 || !f.passed(t, "yuki") {
		t.Fatal(string(encodeTest(v)), f.yuki.Count("POST", "/"))
	}
}

// The end of a core leaves the work at the service alone. The next core follows
// it, and only an explicit stop cancels it there.
func TestErrandRestart(t *testing.T) {
	t.Parallel()
	f := errandSetup(t)
	_, pid := f.detach(t)
	f.yuki.set("running", 1, true)
	in := f.request("trial", "yuki", "核對產品月的規則。", true)
	shown := f.confirm(t, in)
	f.yuki.Taken = func(http.ResponseWriter) bool { time.Sleep(300 * time.Millisecond); return false }
	f.api.ask(t, 200, "delegations", in, nil)
	if j, e := f.Jobs().Get(jobs.ID("trial")); e != nil || j.Exec != "started" {
		t.Fatal("answered before the service had taken it", e)
	}
	quits(t, pid, syscall.SIGTERM, 3*time.Second)
	j, e := f.Jobs().Get(jobs.ID("trial"))
	require(t, e)
	if j.Terminal() || j.StopRequested || len(f.yuki.Cancels()) != 0 {
		t.Fatal(string(encodeTest(j)))
	}

	f.yuki.set("running", 5, true)
	f.api = f.serve(t)
	until(t, "a reading by the next core", func() bool {
		v := f.look(t, shown.Task)
		return v.State.State == "running" && v.Work.Observation != nil && v.Work.Observation.Works[0].Revision == 5
	})

	// Work for another service starts without asking that one about this job.
	second := newRemote(t)
	f.settings(t, "second", second.URL)
	f.fps["second"] = f.probe(t, "second", "new").Executor
	f.publish(t, func(p *policy.Policy) {
		p.Channels["second"] = policy.Channel{Fingerprint: f.fps["second"], Autonomy: "explore", Egress: "summary"}
		p.Grants = append(p.Grants, policy.Grant{ID: "second", Fingerprint: f.fps["second"], Action: "yuki_delegate", Object: policy.Object{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: f.sha}, ExpiresAt: time.Now().Add(time.Hour)})
	})
	b, e := budget.Current(f.Jobs())
	require(t, e)
	b.Prices["second/yuki_delegate"] = 1
	require(t, budget.Publish(f.Jobs(), b, true, b.Version))
	next := f.request("next", "second", "別處的工作", true)
	other := f.confirm(t, next)
	f.api.ask(t, 200, "delegations", next, nil)
	f.reaches(t, other.Task, "completed")
	if v := f.look(t, shown.Task); v.State.State != "running" || v.Jobs[0].Exec != "started" {
		t.Fatal("asked the wrong service", string(encodeTest(v)))
	}

	// A Work that changed meanwhile is addressed again only when asked again.
	f.yuki.mu.Lock()
	f.yuki.refuse = 1
	f.yuki.mu.Unlock()
	f.api.ask(t, 200, "tasks/"+shown.Task+"/stop", obj{"request_id": "enough"}, nil)
	if n := f.yuki.Cancels()["w1"]; n != 1 {
		t.Fatal("cancellations", n)
	}
	f.api.ask(t, 200, "tasks/"+shown.Task+"/stop", obj{"request_id": "really"}, nil)
	v := f.reaches(t, shown.Task, "stopped")
	if n := f.yuki.Cancels(); n["w1"] != 2 || len(n) != 1 || len(v.Work.Cancels) == 0 || second.Count("POST", "/") != 1 || v.Work.Cancels[len(v.Work.Cancels)-1].State != "accepted" || f.passed(t, "yuki") {
		t.Fatal(n, string(encodeTest(v)))
	}
}

// An assistant does not outlive its core. What it left counts as nothing.
func TestErrandCoreEnds(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		signal syscall.Signal
		state  string
	}{"asked": {syscall.SIGTERM, "stopped"}, "killed": {syscall.SIGKILL, "unverified"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := errandSetup(t)
			d, pid := f.detach(t)
			f.does(t, `echo $$ >"$T/pid"; sleep 60`)
			in := f.request("long", "helper", "很久的工作", true)
			shown := f.confirm(t, in)
			f.api.ask(t, 200, "delegations", in, nil)
			var tool int
			until(t, "the assistant", func() bool {
				raw, _ := os.ReadFile(f.tools + "/pid")
				n, _ := fmt.Sscan(string(raw), &tool)
				return n == 1
			})
			quits(t, pid, c.signal, 4*time.Second)
			f.api = d.attach(t)
			next := d.record(t)
			t.Cleanup(func() { syscall.Kill(next.PID, syscall.SIGTERM); ended(t, f.api) })
			until(t, "the end of the assistant", func() bool { return syscall.Kill(tool, 0) != nil })
			v := f.reaches(t, shown.Task, c.state)
			f.api.ask(t, 200, "tasks/"+shown.Task+"/resume", obj{"request_id": "again"}, nil)
			if f.launches() != 1 || f.passed(t, "helper") {
				t.Fatal(f.launches(), string(encodeTest(v)))
			}
		})
	}
}

// A result that cannot be proven blocks the same change everywhere until the
// researcher closes it.
func TestErrandUnproven(t *testing.T) {
	t.Parallel()
	f := errandSetup(t)
	f.yuki.device = "device-2"
	in := f.request("trial", "yuki", "核對產品月的規則。", true)
	shown := f.confirm(t, in)
	var got errandShown
	f.api.ask(t, 200, "delegations", in, &got)
	v := f.reaches(t, shown.Task, "unverified")
	if f.passed(t, "yuki") || strings.Join(v.Work.Observation.Reasons, " ") != "device_mismatch" {
		t.Fatal(string(encodeTest(v)))
	}
	twin := f.request("twin", "helper", "核對產品月的規則。", true)
	shown = f.confirm(t, twin)
	f.api.refused(t, 409, "conflict", "delegations", twin)
	f.api.refused(t, 409, "unverified", "jobs/"+got.Job+"/resolve", obj{"request_id": "bare", "body": obj{"outcome": "succeeded"}})
	f.api.ask(t, 200, "jobs/"+got.Job+"/resolve", obj{"request_id": "closed", "body": obj{"outcome": "failed", "accept_risk": true, "reason": "已向服務方核對"}}, nil)
	f.api.refused(t, 409, "conflict", "delegations", twin)
	twin = f.request("next", "helper", "核對產品月的規則。", true)
	shown = f.confirm(t, twin)
	f.api.ask(t, 200, "delegations", twin, nil)
	f.reaches(t, shown.Task, "completed")
	if f.launches() != 1 || f.yuki.Count("POST", "/") != 1 {
		t.Fatal(f.launches(), f.yuki.Count("POST", "/"))
	}
}

// Work that needs the researcher waits before anything is sent, and goes on
// from the same request.
func TestErrandWaits(t *testing.T) {
	t.Parallel()
	f := errandSetup(t)
	b, e := budget.Current(f.Jobs())
	require(t, e)
	b.Prices = map[string]int64{}
	require(t, budget.Publish(f.Jobs(), b, true, b.Version))
	for _, id := range []string{"helper", "yuki"} {
		in := f.request("cost-"+id, id, "估價 "+id, true)
		shown := f.confirm(t, in)
		var got errandShown
		f.api.ask(t, 200, "delegations", in, &got)
		if v := f.look(t, shown.Task); v.State.State != "waiting" || v.State.Waiting != "budget_confirm" {
			t.Fatal(string(encodeTest(v)))
		}
		if f.launches() != 0 || f.yuki.Count("POST", "/") != 0 {
			t.Fatal("started before the cost was accepted")
		}
		f.api.ask(t, 200, "budget/confirm", obj{"request_id": "pay-" + id, "body": obj{"job_id": got.Job, "amount": 8, "confirm": "我接受這次費用"}}, nil)
		f.reaches(t, shown.Task, "completed")
		if id == "helper" {
			require(t, os.Remove(f.tools+"/launches"))
		}
	}

	script := f.tools + "/script.json"
	require(t, os.WriteFile(script, data(t, "../../examples/p04-agents/capability/model_pass.json"), 0600))
	require(t, os.WriteFile(filepath.Join(f.work, "channel-settings", "peer.json"), encodeTest(model.Settings{ID: "peer", Provider: "fake", Model: policy.Model{Vendor: "another", Name: "reviewer", Version: "1"}, Script: script}), 0600))
	peer := f.probe(t, "peer", "before").Executor
	b.Version++
	b.Prices = map[string]int64{"helper/assist_code": 5, "peer/model_call": 1}
	require(t, budget.Publish(f.Jobs(), b, true, b.Version))
	f.publish(t, func(p *policy.Policy) {
		p.Risks = []string{"assist_code"}
		p.Channels["peer"] = policy.Channel{Fingerprint: peer, Autonomy: "trial", Egress: "summary"}
		p.Grants = append(p.Grants, policy.Grant{ID: "peer", Fingerprint: peer, Action: "model_call", Object: policy.Object{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: f.sha, WallSeconds: 600}, ExpiresAt: time.Now().Add(time.Hour)})
	})
	in := f.request("risky", "helper", "有風險的工作", true)
	shown := f.confirm(t, in)
	var got errandShown
	f.api.ask(t, 200, "delegations", in, &got)
	if v := f.look(t, shown.Task); v.State.Waiting != "paused" {
		t.Fatal(string(encodeTest(v)))
	}
	f.api.refused(t, 409, "risk", "jobs/"+got.Job+"/resume", obj{"request_id": "too-early", "body": obj{"confirm": "我批准繼續這項工作", "reason": "已核對"}})
	if f.launches() != 0 {
		t.Fatal("started without a review")
	}
	s := f.Jobs()
	require(t, policy.Review(s, got.Job, peer, func(fp string) (policy.Executor, error) { return policy.Remeasure(s, fp, nil) }, func(b jobs.Binding) (*jobs.Job, error) {
		return s.ExecuteExternal(b, func(j *jobs.Job) error {
			return errors.Join(s.Accept(j.ID, "review"), s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"}), s.Settle(j.ID, "review", 0))
		})
	}))
	risk, e := policy.RiskState(s, got.Job)
	require(t, e)
	require(t, policy.RecordReview(s, policy.ReviewResult{RiskID: got.Job, ReviewID: jobs.ID(risk.Review.RequestID), Reviewer: peer, Checkpoint: risk.Checkpoint, Inputs: risk.Inputs, Conclusion: policy.Agree, Reason: "一致"}))
	f.api.ask(t, 200, "jobs/"+got.Job+"/resume", obj{"request_id": "approved", "body": obj{"confirm": "我批准繼續這項工作", "reason": "已核對"}}, nil)
	f.reaches(t, shown.Task, "completed")
	if f.launches() != 1 {
		t.Fatal(f.launches())
	}
}

// Marked messages become drafts, once, and nothing is answered there.
func TestErrandIdeas(t *testing.T) {
	t.Parallel()
	f := errandSetup(t)
	say := func(id, text string) obj {
		return obj{"event_id": id, "direction": "inbound", "author": "person", "person_id": "requester-1", "binding_id": "elsewhere", "text": text, "attachments": []any{}}
	}
	f.yuki.mu.Lock()
	f.yuki.events = []any{
		say("e1", "#ariadne idea t01/base/x@"+f.base+" 試試另一個規則"),
		say("e2", "#ariadne idea t01/base/nowhere@"+f.base+" 沒有這個節點"),
		say("e3", "#ariadne idea t01/other/x@"+f.base+" 沒有這個分支"),
		say("e4", "#ariadne pending t01"),
	}
	f.yuki.mu.Unlock()
	body := obj{"study": "t01", "base_run": f.base, "fields": f.request("", "", "", false)["fields"]}
	for _, request := range []string{"one", "two"} {
		f.api.ask(t, 200, "channels/yuki/ideas", obj{"request_id": request, "body": body}, nil)
	}
	var got struct {
		Drafts  []ideas.Draft     `json:"drafts"`
		Queries []json.RawMessage `json:"queries"`
	}
	f.api.ask(t, 200, "ideas", nil, &got)
	missing := map[string]bool{}
	for _, d := range got.Drafts {
		missing[d.Target.Branch+"/"+d.Target.Node] = d.TargetMissing
	}
	if len(got.Drafts) != 3 || missing["base/x"] || !missing["base/nowhere"] || !missing["other/x"] || len(got.Queries) != 1 || f.yuki.Count("POST", "/") != 0 {
		t.Fatal(string(encodeTest(got)))
	}
	f.api.refused(t, 400, "bad_request", "channels/helper/ideas", obj{"request_id": "wrong", "body": body})
}
