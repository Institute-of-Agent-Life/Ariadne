package serve

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/yuki/yukitest"
)

const labToken = "synthetic-desk-token-17"

// lab is a core inside the test, with a synthetic assistant and a synthetic
// Yuki service, and a policy that lets both do one kind of work.
type lab struct {
	*testing.T
	*api
	runs, work, tools string
	base, other, sha  string // two runs of one study, and the digest of the first
	yuki              *service1
	fps               map[string]string
	hook              atomic.Pointer[func(string) error] // called at every point of the core
}

// service1 is a Yuki service whose one Work is under the control of a test.
type service1 struct {
	*yukitest.Service
	mu      sync.Mutex
	work    map[string]any
	version string // of the input, as it was submitted
	first   func(http.ResponseWriter, *http.Request) bool
	cancel  func(http.ResponseWriter) bool
}

func (s *service1) set(state string, revision int, active bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.work = yukitest.Root("w1", state, revision, active)
}

// posts and reads count what reached the service.
func (s *service1) posts() int { return s.Count("POST", "/client/v1/messages") }
func (s *service1) reads() int { return s.Count("GET", "/client/v1/requests/") }

func newService(t *testing.T) *service1 {
	s := &service1{Service: yukitest.Serve(t, labToken, "synthetic-entry")}
	s.set("succeeded", 2, false)
	const content = "合成產物\n"
	s.View = func(string) yukitest.View {
		s.mu.Lock()
		defer s.mu.Unlock()
		return yukitest.View{Works: []map[string]any{s.work}}
	}
	s.Handle = func(w http.ResponseWriter, q *http.Request, body []byte) bool {
		s.mu.Lock()
		first, cancel := s.first, s.cancel
		s.mu.Unlock()
		if first != nil && first(w, q) {
			return true
		}
		if q.URL.Path == "/client/v1/works/w1/cancel" && cancel != nil && cancel(w) {
			return true
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		switch q.URL.Path {
		case "/client/v1/messages":
			var sent yukitest.Submission
			json.Unmarshal(body, &sent)
			s.version = sent.AgentTarget.Version
			return false
		case "/client/v1/works/w1":
			v := map[string]any{"artifact": map[string]any{"id": "report-1", "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(content)))}}
			for k, x := range s.work {
				v[k] = x
			}
			yukitest.Reply(w, 200, v)
		case "/client/v1/works/w1/cancel":
			s.work = yukitest.Root("w1", "cancelled", 90, false)
			yukitest.Reply(w, 200, map[string]any{})
		case "/client/v1/works/w1/steps":
			yukitest.Reply(w, 200, map[string]any{"steps": []any{map[string]any{"operation_id": "op-1"}}})
		case "/agents/v1/operations/op-1":
			yukitest.Reply(w, 200, map[string]any{"operation_id": "op-1", "device_id": "device-1", "instance_id": "instance-1", "input_version": s.version})
		case "/client/v1/artifacts/report-1":
			yukitest.Reply(w, 200, map[string]any{"content": content})
		default:
			return false
		}
		return true
	}
	return s
}

// labArchive is a folder with two finished runs and their ids.
var labArchive = sync.OnceValues(func() (out [3]string, e error) {
	exe, e := os.Executable()
	if e != nil {
		return out, e
	}
	dir, e := os.MkdirTemp(filepath.Dir(exe), "serve-lab-")
	if e != nil {
		return out, e
	}
	if e = os.CopyFS(dir+"/src", os.DirFS("../../examples/p02-three-maps/t01")); e != nil {
		return out, e
	}
	out[0] = dir + "/runs"
	for i, name := range []string{"base", "all"} {
		line, code, e := baseline.Run(dir+"/src/"+name+".manifest.json", out[0])
		if e != nil || code != 0 {
			return out, fmt.Errorf("%s %d %w", line, code, e)
		}
		out[i+1] = strings.Fields(line)[1]
	}
	return out, nil
})

func newLab(t *testing.T) *lab {
	t.Helper()
	archive, e := labArchive()
	must(t, e)
	dir := t.TempDir()
	l := &lab{T: t, runs: dir + "/runs", work: dir + "/work", tools: t.TempDir(), base: archive[1], other: archive[2], yuki: newService(t), fps: map[string]string{}}
	must(t, os.CopyFS(l.runs, os.DirFS(archive[0])))
	must(t, os.MkdirAll(l.work+"/channel-settings", 0700))
	must(t, os.WriteFile(l.tools+"/agent.py", contents(t, "../../examples/p04-agents/assist/fake_assist.py"), 0600))
	must(t, os.WriteFile(l.tools+"/tool", []byte(fmt.Sprintf("#!/bin/sh\nT='%s'\ncase \"$1\" in --version) echo 'synthetic 1'; exit;; --login-status) exit;; esac\necho run >>\"$T/launches\"\nagent() { /usr/bin/python3 -I \"$T/agent.py\" \"$1\" \"$PWD\"; }\n. \"$T/body\"\n", l.tools)), 0700))
	must(t, os.WriteFile(l.tools+"/token", []byte(labToken+"\n"), 0600))
	l.does("agent edit_pipeline")
	l.settings("helper", object{"provider": "assist", "adapter": "fake", "path": l.tools + "/tool", "version": "1", "model": policy.Model{Vendor: "synthetic", Name: "synthetic", Version: "1"}, "limit_seconds": 60})
	l.settings("yuki", l.remote(l.yuki.URL))
	l.open()
	for _, id := range []string{"helper", "yuki"} {
		l.fps[id] = l.probe(id)
	}
	v, e := baseline.OpenVerified(filepath.Join(l.runs, l.base))
	must(t, e)
	l.sha = v.RunSHA256()
	v.Close()
	l.publish(nil)
	l.prices(map[string]int64{"helper/assist_code": 5, "yuki/yuki_delegate": 3})
	return l
}

func (l *lab) remote(url string) object {
	return object{"provider": "yuki", "endpoint": url, "entry": "synthetic-entry", "device_id": "device-1", "instance_id": "instance-1", "credential": object{"file": l.tools + "/token"}, "conversation": "notes", "timeout_seconds": 30}
}
func (l *lab) settings(id string, v object) {
	l.Helper()
	v["id"] = id
	must(l.T, os.WriteFile(l.work+"/channel-settings/"+id+".json", raw(l.T, v), 0600))
}

// open starts a core on the workspace. An earlier one has to be closed.
func (l *lab) open() {
	l.Helper()
	must(l.T, jobs.Recover(l.work, l.runs, branch.RecoveryStore))
	a, e := newAPI(l.runs, l.work, host, token)
	must(l.T, e)
	a.desk, e = openDesk(l.Context(), a)
	must(l.T, e)
	a.desk.s.Fault = func(name string) error {
		if f := l.hook.Load(); f != nil {
			return (*f)(name)
		}
		return nil
	}
	l.api = a
	a.desk.reconnect()
	l.Cleanup(func() { l.shut(a) })
}

func (l *lab) shut(a *api) {
	if a.desk == nil {
		return
	}
	a.desk.engine.close(soon(l.T, 5*time.Second))
	a.desk.Close()
	a.close()
	a.desk = nil
}

// restart ends this core and starts the next one.
func (l *lab) restart() { l.Helper(); l.shut(l.api); l.open() }

func (l *lab) prices(p map[string]int64) {
	l.Helper()
	b, e := budget.Current(l.desk.s)
	must(l.T, e)
	b.Prices = p
	must(l.T, budget.Publish(l.desk.s, b, true, b.Version))
}
func (l *lab) publish(edit func(*policy.Policy)) {
	l.Helper()
	p, e := policy.Current(l.desk.s, refs.Study{ID: "t01", Synthetic: true})
	must(l.T, e)
	p.Study, p.Synthetic = "t01", jobs.Synthetic
	p.Channels, p.Grants = map[string]policy.Channel{}, nil
	for id, action := range map[string]string{"helper": "assist_code", "yuki": "yuki_delegate"} {
		p.Channels[id] = policy.Channel{Fingerprint: l.fps[id], Autonomy: "explore", Egress: "summary"}
		p.Grants = append(p.Grants, policy.Grant{ID: id, Fingerprint: l.fps[id], Action: action, Object: policy.Object{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: l.sha, WallSeconds: 60}, ExpiresAt: time.Now().Add(time.Hour)})
	}
	if edit != nil {
		edit(&p)
	}
	must(l.T, policy.Publish(l.desk.s, p, true, p.Version))
}

func (l *lab) does(body string) {
	l.Helper()
	must(l.T, os.WriteFile(l.tools+"/body", []byte(body+"\n"), 0600))
}
func (l *lab) launches() int {
	b, _ := os.ReadFile(l.tools + "/launches")
	return strings.Count(string(b), "run")
}

// call sends one request to the core. A body makes it a POST.
func (l *lab) call(path string, body any) (int, []byte) {
	l.Helper()
	method, in := "GET", []byte(nil)
	if body != nil {
		method, in = "POST", raw(l.T, body)
	}
	q := httptest.NewRequest(method, "/v1/"+path, bytes.NewReader(in))
	q.Host = host
	q.Header.Set("Authorization", "Bearer "+token)
	q.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	l.ServeHTTP(w, q)
	return w.Code, w.Body.Bytes()
}

// settled sends a request until its answer is known. While the core cannot tell
// yet whether the work was taken, it says to ask again.
func (l *lab) settled(path string, body any) (int, []byte) {
	l.Helper()
	code, got := l.call(path, body)
	for end := time.Now().Add(2 * time.Minute); code == 409 && strings.Contains(string(got), pending) && time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond)
		code, got = l.call(path, body)
	}
	return code, got
}

// ask sends a request that has to succeed.
func (l *lab) ask(path string, body, out any) {
	l.Helper()
	code, got := l.settled(path, body)
	if code != 200 {
		l.Fatalf("%s: %d %s", path, code, got)
	}
	if out != nil {
		must(l.T, json.Unmarshal(got, out))
	}
}

// pending is how errPending begins.
var pending, _, _ = strings.Cut(errPending.Error(), ":")

// refused requires an error with a code.
func (l *lab) refused(status int, code, path string, body any) {
	l.Helper()
	var x struct {
		Error problem `json:"error"`
	}
	n, got := l.call(path, body)
	must(l.T, json.Unmarshal(got, &x))
	if n != status || x.Error.Code != code {
		l.Fatalf("%s: %d %s", path, n, got)
	}
}

func (l *lab) probe(id string) string {
	l.Helper()
	var a struct{ Executor string }
	l.ask("channels/"+id+"/probe", object{"request_id": "probe-" + id + "-" + fmt.Sprint(time.Now().UnixNano()), "body": object{"study": "t01", "synthetic": true}}, &a)
	if a.Executor == "" {
		l.Fatal(id)
	}
	return a.Executor
}

// want is a delegation as the window sends it.
func (l *lab) want(id, channel, goal string) object {
	return object{"request_id": id, "channel": channel, "study": "t01", "base_run": l.base, "goal": goal, "by": "tester", "trial": true, "work_id": "", "selection": "",
		"fields": object{"key": "comment_id", "account": "account", "text": "text", "label": "label", "relations": []string{"unit", "product", "month"}}}
}

type labAnswer struct {
	Created bool   `json:"created"`
	Task    string `json:"task_id"`
	Job     string `json:"job_id"`
	SHA256  string `json:"content_sha256"`
}

// shown displays a delegation and adds the digest that confirms it.
func (l *lab) shown(in object) labAnswer {
	l.Helper()
	var got labAnswer
	l.ask("delegations", in, &got)
	if got.Created || got.Task == "" || len(got.SHA256) != 64 {
		l.Fatal(got)
	}
	in["content_sha256"] = got.SHA256
	return got
}

func (l *lab) look(task string) (v taskView) {
	l.Helper()
	l.ask("tasks/"+task, nil, &v)
	return v
}

// patience ends a wait for something that never comes. It says nothing about
// speed: with the whole suite running, one errand can take half a minute.
const patience = 5 * time.Minute

func (l *lab) until(what string, ok func() bool) {
	l.Helper()
	for end := time.Now().Add(patience); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			l.Fatal("no sign of ", what)
		}
	}
}
func (l *lab) reaches(task, state string) (v taskView) {
	l.Helper()
	l.until(state, func() bool { v = l.look(task); return v.State.State == state })
	return v
}

// at runs do the first time that the core passes a point. What do asks the core
// for may pass it again.
func (l *lab) at(point string, do func() error) {
	var passed atomic.Bool
	hook := func(name string) error {
		if name == point && passed.CompareAndSwap(false, true) {
			return do()
		}
		return nil
	}
	l.hook.Store(&hook)
}

func stopping(request string) object { return object{"request_id": request} }

// The digest of what would leave is no secret. Alone it confirms nothing.
func TestDelegationIsShownFirst(t *testing.T) {
	t.Parallel()
	other, l := newLab(t), newLab(t)
	for _, channel := range []string{"yuki", "helper"} {
		in := l.want("first-"+channel, channel, "核對產品月的規則。")
		task := other.shown(in).Task
		before := l.yuki.posts() + l.launches()
		l.refused(409, "conflict", "delegations", in)
		if _, e := os.Lstat(l.work + "/tasks/" + task); !errors.Is(e, os.ErrNotExist) {
			t.Error("a confirmation created the task", e)
		}
		if l.yuki.posts()+l.launches() != before {
			t.Fatal("started work that was never shown", channel)
		}
		// Once it was shown, the same confirmation counts.
		delete(in, "content_sha256")
		l.shown(in)
		if log, e := os.ReadFile(l.work + "/sessions/" + in["study"].(string) + "@synthetic/activity.jsonl"); strings.Contains(string(log), `"result_shown"`) {
			t.Fatal("only names and digests were shown, and a result was written down", e)
		}
		l.ask("delegations", in, nil)
		l.reaches(task, "completed")
	}
}

// Two requests with one id can both find it free. Only one binding is kept,
// and the other request learns that it is not its own.
func TestDelegationIDTakenMeanwhile(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	for name, edit := range map[string]func(object){
		"same":  func(object) {},
		"trial": func(in object) { in["trial"] = false },
		"work":  func(in object) { in["work_id"] = "w1" },
	} {
		mine, theirs := l.want("both-"+name, "yuki", "核對產品月的規則。"), l.want("both-"+name, "yuki", "核對產品月的規則。")
		edit(theirs)
		l.at("delegation-prepared", func() error { l.shown(theirs); return nil })
		code, got := l.call("delegations", mine)
		if name == "same" && code != 200 || name != "same" && code != 409 {
			t.Error(name, code, string(got))
		}
		if _, ok := theirs["content_sha256"]; !ok {
			t.Fatal("the other request did not run")
		}
	}
}

// Between the confirmation and the registration there is no job yet. A stop, or
// the end of the core, still keeps the work from starting.
func TestDelegationStopsBeforeItIsRegistered(t *testing.T) {
	t.Parallel()
	for _, channel := range []string{"yuki", "helper"} {
		t.Run(channel, func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			none := func(when string) {
				t.Helper()
				l.desk.engine.group.Wait()
				if l.yuki.posts() != 0 || l.launches() != 0 {
					t.Fatal("started ", when)
				}
			}
			for _, how := range []string{"stop", "stop after a crash"} {
				in := l.want("stop-"+fmt.Sprint(len(how)), channel, "停下 "+how)
				task := l.shown(in).Task
				l.at("delegation-confirmed", func() error {
					if how != "stop" {
						return errors.New("cut")
					}
					l.ask("tasks/"+task+"/stop", stopping("s-"+channel), nil)
					return nil
				})
				if code, got := l.call("delegations", in); code == 200 {
					t.Fatal(string(got))
				}
				l.hook.Store(nil)
				l.restart()
				if how != "stop" {
					l.ask("tasks/"+task+"/stop", stopping("s2-"+channel), nil)
				}
				none("after the stop")
				l.refused(409, "conflict", "delegations", in)
				l.ask("tasks/"+task+"/resume", stopping("go-"+fmt.Sprint(len(how))), nil)
				none("when it was asked again")
				if v := l.look(task); v.State.State != "stopped" || len(v.Jobs) != 0 {
					t.Fatal(string(encoded(v)))
				}
			}

			in := l.want("closing", channel, "核心結束")
			task := l.shown(in).Task
			l.at("delegation-confirmed", func() error { l.desk.engine.halt(); return nil })
			l.refused(409, "conflict", "delegations", in)
			none("while the core ended")
			l.restart()
			none("without being asked")
			// Nobody stopped it, so the confirmed request may still be sent, once.
			for range 2 {
				l.ask("delegations", in, nil)
			}
			l.reaches(task, "completed")
			if n := l.yuki.posts() + l.launches(); n != 1 {
				t.Fatal("started", n)
			}
		})
	}
}

// The core can also end after the last look at it and before the registration.
// The check under the lock that starts work sees that.
func TestDelegationWhileTheCoreEnds(t *testing.T) {
	t.Parallel()
	for _, channel := range []string{"yuki", "helper"} {
		l := newLab(t)
		made := l.shown(l.want("late", channel, "核心結束"))
		w, e := l.desk.workerFor(made.Task)
		must(t, e)
		must(t, w.say(sentFile(made.Task), made.SHA256))
		l.desk.engine.halt()
		if _, e = w.send(t.Context()); !errors.Is(e, errClosing) || l.yuki.posts() != 0 || l.launches() != 0 {
			t.Error(channel, e, l.yuki.posts(), l.launches())
		}
	}
}

// Before the service has said who is asking, nothing is registered. A late
// answer is no success, and the refusal that follows is not taken for one.
func TestDelegationSlowService(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	release, fails := make(chan struct{}), false
	let := sync.OnceFunc(func() { close(release) })
	defer let()
	l.yuki.mu.Lock()
	l.yuki.first = func(w http.ResponseWriter, q *http.Request) bool {
		if q.URL.Path != "/client/v1/me" {
			return false
		}
		<-release
		if fails {
			yukitest.Reply(w, 503, map[string]any{})
		}
		return fails
	}
	l.yuki.mu.Unlock()
	in := l.want("slow", "yuki", "核對產品月的規則。")
	task := l.shown(in).Task
	l.refused(409, "unverified", "delegations", in)
	l.refused(409, "unverified", "delegations", in) // still on its way
	fails = true
	let()
	l.desk.engine.group.Wait()
	if code, got := l.call("delegations", in); code == 200 {
		t.Fatal("a service that never answered took the work", string(got))
	}
	if v := l.look(task); len(v.Jobs) != 0 || l.yuki.posts() != 0 {
		t.Fatal(string(encoded(v)), l.yuki.posts())
	}
	l.yuki.mu.Lock()
	l.yuki.first = nil
	l.yuki.mu.Unlock()
	l.ask("delegations", in, nil)
	l.reaches(task, "completed")
	if l.yuki.posts() != 1 {
		t.Fatal(l.yuki.posts())
	}
}

// A step that waits for the researcher is still that step. Another channel
// gets it only after the first was settled.
func TestDelegationOneStepAtATime(t *testing.T) {
	t.Parallel()
	for wait, prepare := range map[string]func(*lab){
		"cost": func(l *lab) { l.prices(map[string]int64{"helper/assist_code": 5}) },
		"risk": func(l *lab) { l.publish(func(p *policy.Policy) { p.Risks = []string{"yuki_delegate"} }) },
	} {
		t.Run(wait, func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			prepare(l)
			in := l.want("waits", "yuki", "核對產品月的規則。")
			task := l.shown(in).Task
			var first labAnswer
			l.ask("delegations", in, &first)
			if v := l.look(task); v.State.State != "waiting" {
				t.Fatal(string(encoded(v)))
			}
			twin := l.want("twin", "helper", "核對產品月的規則。")
			l.shown(twin)
			l.refused(409, "conflict", "delegations", twin)
			if l.launches() != 0 || l.yuki.posts() != 0 {
				t.Fatal("one step was given to two channels")
			}
			l.ask("delegations", in, nil) // the first one is still the same
			l.ask("tasks/"+task+"/stop", stopping("enough"), nil)
			next := l.want("next", "helper", "核對產品月的規則。")
			made := l.shown(next)
			l.ask("delegations", next, nil)
			l.reaches(made.Task, "completed")
			if l.launches() != 1 || l.yuki.posts() != 0 {
				t.Fatal(l.launches(), l.yuki.posts())
			}
		})
	}
}

// Withdrawing a grant and taking over end what Ariadne does. Only a stop of
// the researcher is sent to the service.
func TestOnlyAStopCancelsAtTheService(t *testing.T) {
	t.Parallel()
	for name, withdraw := range map[string]func(*lab, string){
		"revoke": func(l *lab, _ string) { l.publish(func(p *policy.Policy) { p.Grants = nil }) },
		"takeover": func(l *lab, task string) {
			l.ask("tasks/"+task+"/takeover", object{"request_id": "take", "body": object{"by": "tester"}}, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			l.yuki.set("running", 1, true)
			in := l.want("remote", "yuki", "核對產品月的規則。")
			task := l.shown(in).Task
			l.ask("delegations", in, nil)
			followed := func(more int) {
				t.Helper()
				from := l.yuki.reads()
				l.until("more readings", func() bool { return l.yuki.reads() >= from+more })
				if n := l.yuki.Cancels(); len(n) != 0 {
					t.Fatal("cancelled without a decision", n)
				}
			}
			followed(1)
			withdraw(l, task)
			if v := l.look(task); !v.Jobs[0].StopRequested {
				t.Fatal(string(encoded(v)))
			}
			followed(2)
			l.restart()
			followed(2)
			l.ask("tasks/"+task+"/stop", stopping("enough"), nil)
			l.until("the cancellation", func() bool { return l.yuki.Cancels()["w1"] == 1 })
			l.reaches(task, "stopped")
		})
	}
}

// One press of stop sends one cancellation for each Work, whoever sends it and
// however often the request comes. After a conflict the researcher decides anew.
func TestOneStopOneCancellation(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T) (*lab, string) {
		l := newLab(t)
		l.yuki.set("running", 1, true)
		revision := 1
		l.yuki.cancel = func(w http.ResponseWriter) bool {
			revision++
			l.yuki.set("running", revision, true)
			yukitest.Reply(w, 409, map[string]any{"error": "version_conflict"})
			return true
		}
		in := l.want("remote", "yuki", "核對產品月的規則。")
		task := l.shown(in).Task
		l.ask("delegations", in, nil)
		l.until("a reading", func() bool { v := l.look(task); return v.Errand.Observation != nil })
		return l, task
	}
	once := func(l *lab, want int) {
		l.Helper()
		from := l.yuki.reads()
		l.until("two more readings", func() bool { return l.yuki.reads() >= from+2 })
		if n := l.yuki.Cancels()["w1"]; n != want {
			l.Fatal("cancellations", n)
		}
	}
	t.Run("follower first", func(t *testing.T) {
		t.Parallel()
		l, task := start(t)
		// The stop itself waits at the service until the follower has met the
		// conflict.
		var held sync.Once
		l.yuki.mu.Lock()
		l.yuki.first = func(w http.ResponseWriter, q *http.Request) bool {
			if q.URL.Path == "/client/v1/me" && l.stopWanted(task) {
				mine := false
				held.Do(func() { mine = true })
				if mine {
					l.until("the first cancellation", func() bool { return l.yuki.Cancels()["w1"] == 1 })
				}
			}
			return false
		}
		l.yuki.mu.Unlock()
		l.ask("tasks/"+task+"/stop", stopping("enough"), nil)
		once(l, 1)
		l.yuki.mu.Lock()
		l.yuki.cancel = nil
		l.yuki.mu.Unlock()
		once(l, 1)
		l.ask("tasks/"+task+"/stop", stopping("really"), nil)
		l.reaches(task, "stopped")
		if n := l.yuki.Cancels()["w1"]; n != 2 {
			t.Fatal("cancellations", n)
		}
	})
	// The first decision got no usable answer. The next one is a command of its
	// own, and both stay on record with what became of them.
	t.Run("refused, then decided again", func(t *testing.T) {
		t.Parallel()
		l, task := start(t)
		l.yuki.mu.Lock()
		l.yuki.cancel = func(w http.ResponseWriter) bool {
			yukitest.Reply(w, 503, map[string]any{"error": "unavailable"})
			return true
		}
		l.yuki.mu.Unlock()
		l.ask("tasks/"+task+"/stop", stopping("enough"), nil)
		once(l, 1)
		l.yuki.mu.Lock()
		l.yuki.cancel = nil
		l.yuki.mu.Unlock()
		once(l, 1)
		for range 2 {
			for _, request := range []string{"really", "enough"} {
				if code, got := l.call("tasks/"+task+"/stop", stopping(request)); code != 200 {
					t.Fatal(request, string(got))
				}
			}
			v := l.reaches(task, "stopped")
			said := map[string]string{}
			for _, c := range v.Errand.Cancels {
				said[c.Decision] = c.State + " " + c.RequestID
			}
			if len(v.Errand.Cancels) != 2 || !strings.HasPrefix(said["enough"], "unconfirmed ") || !strings.HasPrefix(said["really"], "accepted ") || said["enough"][len("unconfirmed "):] == said["really"][len("accepted "):] {
				t.Fatal(string(encoded(v.Errand.Cancels)))
			}
			if n := l.yuki.Cancels()["w1"]; n != 2 {
				t.Fatal("cancellations", n)
			}
			l.restart()
		}
	})
	t.Run("answer lost", func(t *testing.T) {
		t.Parallel()
		l, task := start(t)
		l.at("core-answer", func() error { return errors.New("cut") })
		if code, got := l.call("tasks/"+task+"/stop", stopping("enough")); code == 200 {
			t.Fatal(string(got))
		}
		l.until("the cancellation", func() bool { return l.yuki.Cancels()["w1"] == 1 })
		l.restart()
		l.ask("tasks/"+task+"/stop", stopping("enough"), nil)
		once(l, 1)
	})
}

// Once the settings are not the confirmed ones any more, nothing is read from the
// service and nothing is sent there, whoever asks. A stop stays decided. With the
// settings back it is carried out once, and the work is not sent again.
func TestSettingsChangedWhileItRuns(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"endpoint", "instance_id", "credential", "timeout_seconds"} {
		for _, reopened := range []bool{false, true} {
			t.Run(fmt.Sprint(name, " reopened ", reopened), func(t *testing.T) {
				t.Parallel()
				l := newLab(t)
				l.yuki.set("running", 1, true)
				in := l.want("remote", "yuki", "核對產品月的規則。")
				task := l.shown(in).Task
				l.ask("delegations", in, nil)
				l.until("a reading", func() bool { v := l.look(task); return v.Errand.Observation != nil })
				other := newService(t)
				must(t, os.WriteFile(l.tools+"/same", []byte(labToken+"\n"), 0600))
				first, second := l.remote(l.yuki.URL), l.remote(l.yuki.URL)
				second[name] = map[string]any{"endpoint": other.URL, "instance_id": "instance-2", "credential": object{"file": l.tools + "/same"}, "timeout_seconds": 31}[name]
				l.settings("yuki", second)
				total := func() int { return l.yuki.Count("", "/") + other.Count("", "/") }
				if name == "timeout_seconds" {
					// How long to wait for an answer is nobody's decision about the work.
					l.ask("tasks/"+task+"/stop", stopping("enough"), nil)
					l.reaches(task, "stopped")
				} else {
					l.until("the reason", func() bool {
						v := l.look(task).State
						return v.State == "error" && strings.Contains(v.Detail, "設定")
					})
					l.desk.engine.group.Wait()
					if reopened {
						l.restart()
						l.desk.engine.group.Wait()
					}
					before := total()
					l.ask("tasks/"+task+"/stop", stopping("enough"), nil)
					l.desk.engine.group.Wait()
					l.ask("tasks/"+task+"/resume", stopping("on"), nil)
					l.desk.engine.group.Wait()
					v := l.look(task)
					said, e := l.desk.s.Stops(task, v.Jobs[0].ID)
					if total() != before || len(l.yuki.Cancels()) != 0 || len(v.Errand.Cancels) != 0 {
						t.Fatal("it went on", total()-before, l.yuki.Cancels(), string(encoded(v.Errand.Cancels)))
					}
					if e != nil || !slices.Equal(said, []string{"enough"}) || !v.Jobs[0].StopRequested || v.Jobs[0].Exec != "started" || v.State.State != "error" || !strings.Contains(v.State.Detail, "設定") {
						t.Fatal(said, e, string(encoded(v.Jobs)), string(encoded(v.State)))
					}
					l.settings("yuki", first)
					if reopened {
						l.restart()
					} else {
						l.ask("tasks/"+task+"/resume", stopping("again"), nil)
					}
					l.reaches(task, "stopped")
				}
				l.desk.engine.group.Wait()
				if n := l.yuki.Cancels(); len(n) != 1 || n["w1"] != 1 || l.yuki.posts() != 1 || other.Count("", "/") != 0 {
					t.Fatal(n, l.yuki.posts(), other.Count("", "/"))
				}
			})
		}
	}
}

// stopWanted reads the request to stop without asking the core.
func (l *lab) stopWanted(task string) bool {
	list, e := l.desk.s.Jobs(task)
	return e == nil && len(list) == 1 && list[0].StopRequested
}

// Closing a job by hand is a decision on this Mac. It needs the service only
// if it relies on what the service says.
func TestSettleWithoutTheChannel(t *testing.T) {
	t.Parallel()
	for name, remove := range map[string]func(*lab){
		"token":    func(l *lab) { must(l.T, os.Remove(l.tools+"/token")) },
		"settings": func(l *lab) { must(l.T, os.Remove(l.work+"/channel-settings/yuki.json")) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			l.yuki.first = func(w http.ResponseWriter, q *http.Request) bool {
				if q.URL.Path != "/agents/v1/operations/op-1" {
					return false
				}
				yukitest.Reply(w, 200, map[string]any{"operation_id": "op-1", "device_id": "device-2", "instance_id": "instance-1", "input_version": "x"})
				return true
			}
			in := l.want("unproven", "yuki", "核對產品月的規則。")
			made := l.shown(in)
			l.ask("delegations", in, &made)
			l.reaches(made.Task, "unverified")
			remove(l)
			l.restart()
			before := l.yuki.Count("", "/")
			settle := func(request string, body object) object { return object{"request_id": request, "body": body} }
			if code, got := l.call("jobs/"+made.Job+"/resolve", settle("gone", object{"outcome": "abandoned", "not_found": true, "reason": "服務方說沒有"})); code == 200 {
				t.Fatal("closed without the proof it names", string(got))
			}
			l.ask("jobs/"+made.Job+"/resolve", settle("closed", object{"outcome": "failed", "accept_risk": true, "reason": "已向服務方核對"}), nil)
			if n := l.yuki.Count("", "/"); n != before {
				t.Fatal("asked the service", n-before)
			}
			next := l.want("next", "helper", "核對產品月的規則。")
			task := l.shown(next).Task
			l.ask("delegations", next, nil)
			l.reaches(task, "completed")
		})
	}
}

// A settlement that rests on what the service says needs the settings that were
// confirmed, and otherwise says what is wrong without asking anybody.
func TestSettleByTheConfirmedService(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"endpoint", "instance_id", "credential"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			gone := false
			l.yuki.first = func(w http.ResponseWriter, q *http.Request) bool {
				if strings.HasPrefix(q.URL.Path, "/client/v1/requests/") {
					if gone {
						yukitest.Reply(w, 404, map[string]any{"error": "not_found"})
					} else {
						yukitest.Reply(w, 200, map[string]any{})
					}
					return true
				}
				return false
			}
			in := l.want("unproven", "yuki", "核對產品月的規則。")
			made := l.shown(in)
			l.ask("delegations", in, &made)
			l.reaches(made.Task, "unverified")
			l.desk.engine.group.Wait()
			gone = true
			other := newService(t)
			must(t, os.WriteFile(l.tools+"/same", []byte(labToken+"\n"), 0600))
			first, second := l.remote(l.yuki.URL), l.remote(l.yuki.URL)
			second[name] = map[string]any{"endpoint": other.URL, "instance_id": "instance-2", "credential": object{"file": l.tools + "/same"}}[name]
			settle := func(request string) object {
				return object{"request_id": request, "body": object{"outcome": "abandoned", "not_found": true, "accept_unknown_cost": true, "reason": "服務方說沒有"}}
			}
			l.settings("yuki", second)
			before := l.yuki.Count("", "/")
			if code, got := l.call("jobs/"+made.Job+"/resolve", settle("one")); code != 409 || !strings.Contains(string(got), "設定") {
				t.Fatal(code, string(got))
			}
			if n := l.yuki.Count("", "/") - before + other.Count("", "/"); n != 0 || l.look(made.Task).State.State != "unverified" {
				t.Fatal("asked", n)
			}
			l.settings("yuki", first)
			l.ask("jobs/"+made.Job+"/resolve", settle("one"), nil)
			if j := l.look(made.Task).Jobs[0]; j.Outcome != "abandoned" || l.yuki.posts() != 1 {
				t.Fatal(j.Outcome, l.yuki.posts())
			}
		})
	}
}

func (l *lab) passes(id string) bool {
	l.Helper()
	for _, c := range l.channels() {
		if c.ID == id {
			return c.Access != nil && c.Access.SamplePassed.Passed
		}
	}
	l.Fatal(id)
	return false
}
func (l *lab) channels() []channelView {
	l.Helper()
	var v struct {
		Channels []channelView `json:"channels"`
	}
	l.ask("channels?study=t01&synthetic=true", nil, &v)
	return v.Channels
}

// A trial passes only with a change that this very job is proven to have
// delivered.
func TestTrialNeedsItsOwnChange(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	trial := func(id, does string) labAnswer {
		l.does(does)
		in := l.want(id, "helper", "試派 "+id)
		made := l.shown(in)
		l.ask("delegations", in, &made)
		return made
	}
	first := trial("nothing", "echo '# nothing changed'")
	l.until("the end", func() bool { return l.look(first.Task).State.State == "completed" })
	if l.passes("helper") {
		t.Fatal("a trial without a change passed")
	}
	result := func(job string) string { return l.work + "/assist/" + job + "/result.json" }
	var mine, theirs map[string]any
	must(t, json.Unmarshal(contents(t, result(first.Job)), &mine))
	second := l.want("real", "other", "真正的改動")
	must(t, os.WriteFile(l.tools+"/second", append(contents(t, l.tools+"/tool"), "# another assistant\n"...), 0700))
	var s object
	must(t, json.Unmarshal(contents(t, l.work+"/channel-settings/helper.json"), &s))
	s["path"] = l.tools + "/second"
	l.settings("other", s)
	l.fps["other"] = l.probe("other")
	l.publish(func(p *policy.Policy) {
		ch := p.Channels["helper"]
		ch.Fingerprint = l.fps["other"]
		p.Channels["other"] = ch
		g := p.Grants[slices.IndexFunc(p.Grants, func(g policy.Grant) bool { return g.ID == "helper" })]
		g.ID, g.Fingerprint = "other", ch.Fingerprint
		p.Grants = append(p.Grants, g)
	})
	l.prices(map[string]int64{"helper/assist_code": 5, "other/assist_code": 5})
	l.does("agent edit_pipeline")
	made := l.shown(second)
	l.ask("delegations", second, &made)
	l.reaches(made.Task, "completed")
	must(t, json.Unmarshal(contents(t, result(made.Job)), &theirs))
	mine["code_change"] = theirs["code_change"]
	must(t, os.WriteFile(result(first.Job), raw(t, mine), 0600))
	l.restart()
	l.ask("tasks/"+first.Task+"/resume", stopping("again"), nil)
	l.desk.engine.group.Wait()
	if l.passes("helper") {
		t.Fatal("a trial passed with the change of another job")
	}
	formal := l.want("formal", "helper", "正式工作")
	formal["trial"] = false
	l.shown(formal)
	l.refused(409, "access", "delegations", formal)
}

// What an assistant left behind and nobody could clean up shows in the task for
// as long as it is there.
func TestLeftoverIsVisible(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	in := l.want("left", "helper", "核對產品月的規則。")
	made := l.shown(in)
	l.ask("delegations", in, &made)
	l.reaches(made.Task, "completed")
	mark := l.work + "/assist/" + made.Job + "/credential"
	for _, left := range []bool{false, true, false} {
		if left {
			must(t, os.WriteFile(mark, []byte("SYNTHETIC_TOKEN unknown"), 0600))
			l.restart()
			l.desk.engine.group.Wait()
		} else if e := os.Remove(mark); e != nil && !errors.Is(e, os.ErrNotExist) {
			t.Fatal(e)
		}
		if v := l.look(made.Task); (v.Errand.Leftover != "") != left || (v.State.Detail != "") != left {
			t.Error(left, string(encoded(v)))
		}
	}
}

// Work goes on without a window only where the grant names its base and its
// selection.
func TestBackgroundNamesItsObject(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	picked := l.pick(l.base, "base")
	l.publish(func(p *policy.Policy) {
		g := p.Grants[slices.IndexFunc(p.Grants, func(g policy.Grant) bool { return g.ID == "yuki" })]
		g.ID, g.Object.Selection, g.Object.SelectionSHA256 = "yuki-picked", picked, digest(string(contents(t, l.work+"/selections/"+picked+"/selection.json")))
		p.Grants = append(p.Grants, g)
	})
	l.yuki.set("running", 1, true)
	tasks := map[string]string{}
	for name, selection := range map[string]string{"whole": "", "picked": picked} {
		in := l.want(name, "yuki", "核對 "+name)
		in["selection"] = selection
		tasks[name] = l.shown(in).Task
		l.ask("delegations", in, nil)
		l.reaches(tasks[name], "running")
	}
	allow := func(edit func(*policy.Object)) {
		o := policy.Object{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: l.sha}
		p, e := policy.Current(l.desk.s, refs.Study{ID: "t01", Synthetic: true})
		must(t, e)
		p.Grants = slices.DeleteFunc(p.Grants, func(g policy.Grant) bool { return g.Action == "background" })
		if edit != nil {
			edit(&o)
			p.Grants = append(p.Grants, policy.Grant{ID: "alone", Fingerprint: l.fps["yuki"], Action: "background", Object: o, ExpiresAt: time.Now().Add(time.Hour)})
		}
		must(t, policy.Publish(l.desk.s, p, true, p.Version))
	}
	shows := func(what string, whole, part bool) {
		t.Helper()
		for name, want := range map[string]bool{"whole": whole, "picked": part} {
			v := l.look(tasks[name])
			if v.Background != want || v.Jobs[0].Background != want {
				t.Error(what, name, v.Background, v.Jobs[0].Background)
			}
		}
	}
	allow(func(*policy.Object) {})
	shows("the whole base", true, false)
	allow(func(o *policy.Object) {
		o.Selection, o.SelectionSHA256 = picked, digest(string(contents(t, l.work+"/selections/"+picked+"/selection.json")))
	})
	shows("the selection", false, true)
	allow(func(o *policy.Object) { o.BaseRunSHA256 = strings.Repeat("0", 64) })
	shows("another base", false, false)
	allow(nil)
	shows("nothing", false, false)
}

// pick stores a selection of a run the way the window does.
func (l *lab) pick(run, branch string) string {
	l.Helper()
	code, got := l.call("selections", createRequest{RequestID: strings.Repeat("a", 32), Note: "合成選區", Items: []pick{{run, "c00650", 0, 1}},
		Context: lineage.Context{Run: run, Study: "t01", Branch: branch, Map: "tree", Object: lineage.Object{Kind: "coefficient", ID: "x"}, Sample: []string{}}})
	var made struct{ ID string }
	must(l.T, json.Unmarshal(got, &made))
	if code != 201 || made.ID == "" {
		l.Fatal(code, string(got))
	}
	return made.ID
}

// A selection belongs to one run. Under another one it is no object of a grant,
// of a delegation or of a message.
func TestSelectionOfAnotherRun(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	mine, theirs := l.pick(l.base, "base"), l.pick(l.other, "all")
	object1 := func(run, selection string) string {
		return "grant-objects/" + run + "?study=t01&selection=" + selection
	}
	var o policy.Object
	l.ask(object1(l.base, mine), nil, &o)
	if o.Selection != mine || o.SelectionSHA256 != digest(string(contents(t, l.work+"/selections/"+mine+"/selection.json"))) {
		t.Fatal(string(encoded(o)))
	}
	l.ask(object1(l.other, theirs), nil, nil)
	ideas := func(request, selection string) object {
		return object{"request_id": request, "body": object{"study": "t01", "base_run": l.base, "selection": selection, "fields": l.want("", "", "")["fields"]}}
	}
	delegation := func(id, selection string) object {
		in := l.want(id, "yuki", "核對產品月的規則。")
		in["selection"] = selection
		return in
	}
	crossed := func(what string, status int, code string, id string) {
		t.Helper()
		before := l.yuki.Count("", "/")
		l.refused(status, code, object1(l.base, id), nil)
		in := delegation("d-"+what, id)
		l.refused(status, code, "delegations", in)
		l.refused(status, code, "channels/yuki/ideas", ideas("i-"+what, id))
		if _, e := os.Lstat(l.work + "/tasks/" + errands + agent.Letters("d-"+what)); !errors.Is(e, os.ErrNotExist) {
			t.Error("a delegation of", what, e)
		}
		if l.yuki.Count("", "/") != before {
			t.Error("asked the service about", what)
		}
	}
	crossed("foreign", 404, "not_found", theirs)
	file := l.work + "/selections/" + mine + "/selection.json"
	whole := contents(t, file)
	for what, bad := range map[string][]byte{
		"half":   whole[:len(whole)/2],
		"edited": bytes.Replace(whole, []byte(`"status":"ok"`), []byte(`"status":"path_blocked"`), 1),
		"unsaid": bytes.Replace(whole, []byte(`"synthetic":true,`), nil, 1),
		"null":   bytes.Replace(whole, []byte(`"synthetic":true`), []byte(`"synthetic":null`), 1),
	} {
		if bytes.Equal(bad, whole) {
			t.Fatal(what)
		}
		must(t, os.WriteFile(file, bad, 0600))
		crossed(what, 409, "unverified", mine)
	}
	must(t, os.WriteFile(file, whole, 0600))
	l.shown(delegation("right", mine))
}

// The list of channels shows where a service is, and nothing else that the
// settings hold. What another service proved does not count for this one.
func TestChannelsShowOnlyTheService(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	view := func(id string) channelView {
		t.Helper()
		all := l.channels()
		i := slices.IndexFunc(all, func(v channelView) bool { return v.ID == id })
		if i < 0 {
			t.Fatal(id)
		}
		return all[i]
	}
	address := strings.TrimPrefix(l.yuki.URL, "http://")
	for name, url := range map[string]string{
		"user":     "http://marker:marker@" + address,
		"query":    "http://" + address + "?key=marker",
		"path":     "http://" + address + "/marker",
		"fragment": "http://" + address + "#marker",
		"plain":    "http://marker.example",
		"file":     "/marker/token",
	} {
		l.settings("yuki", l.remote(url))
		_, got := l.call("channels", nil)
		if v := view("yuki"); bytes.Contains(got, []byte("marker")) || v.Problem == "" || v.Endpoint != "" || v.Access != nil {
			t.Error(name, string(got))
		}
	}
	l.settings("yuki", l.remote(strings.ToUpper("http")+"://"+address+"/"))
	if v := view("yuki"); v.Endpoint != "http://"+address || v.Access == nil || !v.Access.Authenticated.Passed {
		t.Fatal(string(encoded(v)))
	}

	in := l.want("trial", "yuki", "核對產品月的規則。")
	task := l.shown(in).Task
	l.ask("delegations", in, nil)
	l.reaches(task, "completed")
	if !l.passes("yuki") {
		t.Fatal("the trial did not count")
	}
	second := newService(t)
	for name, edit := range map[string]func(object){
		"service":  func(s object) { s["endpoint"] = second.URL },
		"entry":    func(s object) { s["entry"] = "another-entry" },
		"device":   func(s object) { s["device_id"] = "device-2" },
		"instance": func(s object) { s["instance_id"] = "instance-2" },
	} {
		s := l.remote(l.yuki.URL)
		edit(s)
		l.settings("yuki", s)
		if v := view("yuki"); v.Access != nil {
			t.Error(name, string(encoded(v)))
		}
	}
	s := l.remote(second.URL)
	l.settings("yuki", s)
	l.probe("yuki")
	if v := view("yuki"); v.Access == nil || !v.Access.Authenticated.Passed || v.Access.SamplePassed.Passed {
		t.Fatal(string(encoded(v)))
	}
	l.settings("yuki", l.remote(l.yuki.URL))
	if !l.passes("yuki") {
		t.Fatal("the first service lost its trial")
	}
}

// provider counts what is sent to a model and can change the answer.
type provider struct {
	model.Provider
	calls *atomic.Int32
	edit  func(n int32, r *model.Response) error
}

func (p provider) Send(ctx context.Context, q model.Request) (model.Response, error) {
	n := p.calls.Add(1)
	r, e := p.Provider.Send(ctx, q)
	if e == nil && p.edit != nil {
		e = p.edit(n, &r)
	}
	return r, e
}

// One request asks a reviewer at most once, however that ended and whatever
// cut the core off. Only another request asks again.
func TestOneRequestOneReview(t *testing.T) {
	t.Parallel()
	half := func(n int32, r *model.Response) error { r.Cut = n == 1; return nil }
	gone := func(n int32, r *model.Response) error {
		if n == 1 {
			return model.ErrLost
		}
		return nil
	}
	// The provider names its request as it likes, also with a record key in it.
	named := func(_ int32, r *model.Response) error { r.RequestID = "req-c00650"; return nil }
	settle := func(l *lab, review string) {
		l.ask("jobs/"+review+"/resolve", object{"request_id": "closed", "body": object{"outcome": "failed", "accept_risk": true, "reason": "已向供應方核對"}}, nil)
	}
	for name, x := range map[string]struct {
		edit  func(int32, *model.Response) error
		cut   string // where the core ends
		then  func(*lab, string)
		state string
		again int // the answer to the same request
	}{
		"half an answer":              {half, "", nil, "exited", 409},
		"half an answer, interrupted": {half, "exited", nil, "exited", 409},
		"lost":                        {gone, "", nil, "unverified", 200},
		"lost, interrupted":           {gone, "unverified", nil, "unverified", 200},
		"lost, then closed by hand":   {gone, "unverified", settle, "exited", 409},
		"answered, interrupted":       {nil, "review-answered", nil, "unverified", 200},
		"answered":                    {named, "core-answer", nil, "exited", 200},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			var calls atomic.Int32
			peer := l.reviewer(&calls, x.edit)
			in := l.want("risky", "helper", "核對產品月的規則。")
			made := l.shown(in)
			l.ask("delegations", in, &made)
			if v := l.look(made.Task); v.State.Waiting != "paused" {
				t.Fatal(string(encoded(v)))
			}
			ask := func(id string) (int, []byte) {
				return l.call("jobs/"+made.Job+"/review", object{"request_id": id, "body": object{"channel": "peer"}})
			}
			if x.cut != "" {
				l.at(x.cut, func() error { return errors.New("cut") })
			}
			first, said := ask("ask")
			l.hook.Store(nil)
			risk, e := policy.RiskState(l.desk.s, made.Job)
			must(t, e)
			review := jobs.ID(risk.Review.RequestID)
			if _, e = l.desk.s.Get(review); e != nil {
				t.Fatal(first, string(said), risk.Reason)
			}
			for range 2 {
				l.restart()
				peer()
				if x.then != nil {
					x.then(l, review)
					x.then = nil
				}
				code, got := ask("ask")
				j, e := l.desk.s.Get(review)
				must(t, e)
				now, e := policy.RiskState(l.desk.s, made.Job)
				must(t, e)
				if calls.Load() != 1 || code != x.again || j.Exec != x.state || jobs.ID(now.Review.RequestID) != review {
					t.Fatal(calls.Load(), code, string(got), j.Exec, now.Status)
				}
				if (now.Status == policy.Reviewed) != (name == "answered") || (now.Status == policy.Invalid) != (x.again == 409) {
					t.Fatal(now.Status, now.Reason)
				}
			}
			if name == "answered" {
				return
			}
			if x.state == "unverified" {
				// Nobody knows how that one ended, so not even another request
				// may ask before the researcher settled it.
				if code, got := ask("another"); code == 200 || calls.Load() != 1 {
					t.Fatal(code, string(got))
				}
				settle(l, review)
			}
			if code, got := ask("another"); code != 200 || calls.Load() != 2 {
				t.Fatal(code, string(got), calls.Load())
			}
			if r, e := policy.RiskState(l.desk.s, made.Job); e != nil || policy.Verdict(l.desk.s, r) == nil {
				t.Fatal(e, r.Status, r.Reason)
			}
		})
	}
}

// The answer to a request to review is what became of its own review, also when
// that was settled after the request was answered, and whatever a later review
// says.
func TestReviewAnswersForItself(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	var calls atomic.Int32
	peer := l.reviewer(&calls, func(n int32, _ *model.Response) error {
		if n == 1 {
			return model.ErrLost
		}
		return nil
	})
	in := l.want("risky", "helper", "核對產品月的規則。")
	made := l.shown(in)
	l.ask("delegations", in, &made)
	ask := func(id string, want int, times int32) {
		t.Helper()
		for range 2 {
			code, got := l.call("jobs/"+made.Job+"/review", object{"request_id": id, "body": object{"channel": "peer"}})
			if code != want || calls.Load() != times {
				t.Fatal(id, code, string(got), calls.Load())
			}
			if want == 409 && !strings.Contains(string(got), `"risk"`) {
				t.Fatal(id, string(got))
			}
			l.restart()
			peer()
		}
	}
	ask("one", 200, 1)
	risk, e := policy.RiskState(l.desk.s, made.Job)
	must(t, e)
	l.ask("jobs/"+jobs.ID(risk.Review.RequestID)+"/resolve", object{"request_id": "closed", "body": object{"outcome": "failed", "accept_risk": true, "reason": "已向供應方核對"}}, nil)
	ask("one", 409, 1)
	ask("two", 200, 2)
	ask("one", 409, 2)
	ask("two", 200, 2)
	if code, got := l.call("jobs/"+made.Job+"/review", object{"request_id": "two", "body": object{"channel": "helper"}}); code != 409 || !strings.Contains(string(got), `"conflict"`) {
		t.Fatal("another request under this id", code, string(got))
	}
	// Neither answer changes once the work went on.
	l.ask("jobs/"+made.Job+"/resume", object{"request_id": "ok", "body": object{"confirm": "我批准繼續這項工作", "reason": "已核對"}}, nil)
	l.reaches(made.Task, "completed")
	ask("one", 409, 2)
	ask("two", 200, 2)
}

// An approval that takes long is not known yet. Asking again finds it, and the
// work runs once.
func TestSlowApproval(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	var calls atomic.Int32
	l.reviewer(&calls, func(int32, *model.Response) error { return nil })
	in := l.want("risky", "helper", "核對產品月的規則。")
	made := l.shown(in)
	l.ask("delegations", in, &made)
	l.refused(409, "executor_changed", "jobs/"+made.Job+"/review", object{"request_id": "other", "body": object{"channel": "peer", "executor": strings.Repeat("0", 64)}})
	l.ask("jobs/"+made.Job+"/review", object{"request_id": "look", "body": object{"channel": "peer"}}, nil)
	free := make(chan struct{})
	l.at("assist-ready", func() error { <-free; return nil })
	approve := object{"request_id": "ok", "body": object{"confirm": "我批准繼續這項工作", "reason": "已核對"}}
	code, got := l.call("jobs/"+made.Job+"/resume", approve)
	close(free)
	if code != 409 || !strings.Contains(string(got), pending) {
		t.Fatal(code, string(got))
	}
	l.ask("jobs/"+made.Job+"/resume", approve, nil)
	l.reaches(made.Task, "completed")
	if n := l.launches(); n != 1 {
		t.Fatal("launches", n)
	}
}

// An answer that says how work stands says so as of now, also when the request
// was answered before. The request itself is carried out once.
func TestRepeatedRequestSaysHowItStands(t *testing.T) {
	t.Parallel()
	for _, way := range []string{"tasks/stop", "jobs/stop", "tasks/takeover", "budget/confirm"} {
		t.Run(way, func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			l.yuki.set("running", 1, true)
			l.yuki.cancel = func(w http.ResponseWriter) bool { yukitest.Reply(w, 202, map[string]any{}); return true }
			if way == "budget/confirm" {
				l.prices(map[string]int64{"helper/assist_code": 5})
			}
			in := l.want("work", "yuki", "核對產品月的規則。")
			made := l.shown(in)
			l.ask("delegations", in, &made)
			path, body := way, stopping("one")
			switch way {
			case "tasks/stop":
				path = "tasks/" + made.Task + "/stop"
			case "jobs/stop":
				path = "jobs/" + made.Job + "/stop"
			case "tasks/takeover":
				path, body = "tasks/"+made.Task+"/takeover", object{"request_id": "one", "body": object{"by": "tester"}}
			case "budget/confirm":
				body = object{"request_id": "one", "body": object{"job_id": made.Job, "amount": 8, "confirm": "我接受這次費用"}}
			}
			// exec finds the job in each kind of answer.
			exec := func() string {
				t.Helper()
				var out struct {
					Exec string `json:"exec"`
					Jobs []struct {
						Exec string `json:"exec"`
					} `json:"jobs"`
				}
				l.ask(path, body, &out)
				if len(out.Jobs) == 1 {
					return out.Jobs[0].Exec
				}
				return out.Exec
			}
			if got := exec(); got == "exited" || got == "" {
				t.Fatal("too early", got)
			}
			l.until("a reading", func() bool { v := l.look(made.Task); return v.Errand.Observation != nil })
			if strings.HasSuffix(way, "/stop") {
				l.until("the cancel command", func() bool { return len(l.yuki.Cancels()) == 1 })
			}
			before := len(l.yuki.Cancels())
			l.yuki.set(map[bool]string{true: "cancelled", false: "succeeded"}[strings.HasSuffix(way, "/stop")], 90, false)
			l.until("its end", func() bool { return l.look(made.Task).Jobs[0].Exec == "exited" })
			for range 2 {
				if got := exec(); got != "exited" {
					t.Error("an old state", got)
				}
				l.restart()
			}
			if l.yuki.posts() != 1 || len(l.yuki.Cancels()) != before || l.yuki.Cancels()["w1"] > 1 {
				t.Error("done again", l.yuki.posts(), l.yuki.Cancels())
			}
		})
	}
}

// earlierSeal is the digest under which a delegation was shown before the kind of a study
// was recorded, from the bytes that were stored then. This is the format of that time.
func (l *lab) earlierSeal(errand, task []byte, goal, content string) string {
	origin := "delegate-" + digest(strings.Join([]string{"t01", l.sha, "", "", goal}, "\n"))[:32]
	channel := `{"id":"yuki","provider":"yuki","credential":{"file":` + string(raw(l.T, l.tools+"/token")) + `},"endpoint":` + string(raw(l.T, l.yuki.URL)) + `,"entry":"synthetic-entry","device_id":"device-1","instance_id":"instance-1"}`
	return digest(`{"delegation":` + string(errand) + `,"task":` + string(task) + `,"action":"yuki_delegate","origin_step":"` + origin + `","channel":` + channel + `,"content":` + content + `}`)
}

// The task of a delegation from before the kind of a study was recorded lacks it.
// The same request finds that task again, whether it was only shown, confirmed or done
// by then, and leaves it as it is. What the researcher saw keeps its digest.
func TestEarlierDelegation(t *testing.T) {
	t.Parallel()
	for _, was := range []string{"shown", "confirmed", "done"} {
		l := newLab(t)
		const goal = "核對產品月的規則。"
		in := l.want("work", "yuki", goal)
		var made struct {
			labAnswer
			Content json.RawMessage `json:"content"`
		}
		l.ask("delegations", in, &made)
		in["content_sha256"] = made.SHA256
		switch was {
		case "confirmed":
			l.at("delegation-confirmed", func() error { return errors.New("cut") })
			if code, got := l.call("delegations", in); code == 200 {
				t.Fatal(string(got))
			}
			l.hook.Store(nil)
		case "done":
			l.ask("delegations", in, &made)
			l.reaches(made.Task, "completed")
		}
		l.shut(l.api)
		const said = `"synthetic":true,`
		log, dir := l.work+"/events.jsonl", l.work+"/tasks/"+made.Task
		task := contents(t, dir+"/task.json")
		earlier := bytes.Replace(task, []byte(said), nil, 1)
		errand := bytes.Replace(contents(t, dir+"/delegation.json"), []byte(`,"synthetic":true`), nil, 1)
		if n := bytes.Count(contents(t, log), task); n != 1 || bytes.Contains(append(slices.Clone(earlier), errand...), []byte("synthetic\"")) {
			t.Fatal(n, string(earlier), string(errand))
		}
		must(t, errors.Join(os.WriteFile(log, bytes.Replace(contents(t, log), task, earlier, 1), 0600),
			os.WriteFile(dir+"/task.json", earlier, 0600), os.WriteFile(dir+"/delegation.json", errand, 0600)))
		sum := l.earlierSeal(errand, earlier, goal, string(made.Content))
		if sum == made.SHA256 {
			t.Fatal("nothing was taken away")
		}
		if was == "confirmed" { // the request that was cut off named that digest
			asked := func() []byte { return []byte(digest("POST /v1/delegations\n" + string(raw(t, in)))) }
			before := asked()
			in["content_sha256"] = sum
			file := l.work + "/core-requests/work.json"
			text := bytes.Replace(contents(t, file), before, asked(), 1)
			if bytes.Equal(text, contents(t, file)) {
				t.Fatal(string(text))
			}
			must(t, os.WriteFile(file, text, 0600))
		}
		records := map[string][]byte{dir + "/task.json": earlier, dir + "/delegation.json": errand}
		for _, name := range []string{"/shown.json", "/confirmed.json"} {
			raw, e := os.ReadFile(dir + name)
			if name == "/confirmed.json" && was == "shown" && errors.Is(e, os.ErrNotExist) {
				continue
			}
			must(t, e)
			text := bytes.Replace(raw, []byte(made.SHA256), []byte(sum), 1)
			if bytes.Equal(text, raw) {
				t.Fatal(string(text))
			}
			must(t, os.WriteFile(dir+name, text, 0600))
			records[dir+name] = text
		}
		l.open()
		if was != "done" {
			delete(in, "content_sha256")
			if again := l.shown(in); again.SHA256 != sum || again.Task != made.Task {
				t.Fatal(was, "it is shown as another one", again, sum)
			}
		}
		in["content_sha256"] = sum
		if was == "done" {
			in["content_sha256"] = made.SHA256 // the answer to this very request is kept
		}
		for range 2 {
			var again labAnswer
			l.ask("delegations", in, &again)
			if again.Task != made.Task || was == "done" && again.Job != made.Job || !again.Created {
				t.Fatal(was, made, again)
			}
		}
		l.reaches(made.Task, "completed")
		for name, want := range records {
			if got := contents(t, name); !bytes.Equal(got, want) {
				t.Errorf("%s: %s, was %s", name, got, want)
			}
		}
		if l.yuki.posts() != 1 {
			t.Fatal(was, l.yuki.posts())
		}
		in["goal"] = "另一個目標。"
		if code, got := l.call("delegations", in); code != 409 {
			t.Fatal(code, string(got))
		}
	}
}

// reviewer sets up a channel that may look at a delegation, for a known price.
// What it returns counts its calls in the present core.
func (l *lab) reviewer(calls *atomic.Int32, edit func(int32, *model.Response) error) func() {
	l.Helper()
	script := l.tools + "/peer.json"
	must(l.T, os.WriteFile(script, raw(l.T, object{"turns": []any{object{"expect": object{"tools": []string{}, "contains": "assist_code"},
		"response": object{"text": "agree\n範圍只有本組。", "tool_calls": []any{}, "usage": object{"input_tokens": 1, "output_tokens": 1}, "request_id": "synthetic-peer-1"}}}}), 0600))
	l.settings("peer", object{"provider": "fake", "model": policy.Model{Vendor: "another", Name: "reviewer", Version: "1"}, "script": script})
	attach := func() {
		open := l.desk.Provider
		l.desk.Provider = func(s model.Settings) (model.Provider, error) {
			p, e := open(s)
			return provider{p, calls, edit}, e
		}
	}
	attach()
	l.fps["peer"] = l.probe("peer")
	must(l.T, agent.PassTrial(l.desk.s, "peer", l.fps["peer"], "synthetic", "合成樣例"))
	l.prices(map[string]int64{"yuki/yuki_delegate": 3, "helper/assist_code": 5, "peer/model_call": 1})
	l.publish(func(p *policy.Policy) {
		p.Risks = []string{"yuki_delegate", "assist_code"}
		p.Channels["peer"] = policy.Channel{Fingerprint: l.fps["peer"], Autonomy: "trial", Egress: "summary"}
		for _, g := range slices.Clone(p.Grants) {
			g.ID, g.Action = g.ID+"-on", "resume_after_risk"
			p.Grants = append(p.Grants, g)
		}
		p.Grants = append(p.Grants, policy.Grant{ID: "peer", Fingerprint: l.fps["peer"], Action: "model_call", Object: policy.Object{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: l.sha, WallSeconds: 600}, ExpiresAt: time.Now().Add(time.Hour)})
	})
	return attach
}

// A task can be stopped from the moment it is in the list, although nothing of
// it was shown yet. It is then never shown, confirmed or started.
func TestStopWhileItIsPrepared(t *testing.T) {
	t.Parallel()
	for _, channel := range []string{"yuki", "helper"} {
		for _, then := range []string{"goes on", "is cut off"} {
			t.Run(channel+" "+then, func(t *testing.T) {
				t.Parallel()
				l := newLab(t)
				in := l.want("early", channel, "核對產品月的規則。")
				task, job := errands+agent.Letters("early"), jobs.ID("early")
				l.refused(404, "not_found", "tasks/"+task+"/stop", stopping("too-early"))
				l.at("delegation-prepared", func() error {
					var list struct{ Tasks []taskView }
					l.ask("tasks", nil, &list)
					if len(list.Tasks) != 1 || list.Tasks[0].Task.ID != task {
						t.Error("not in the list", string(encoded(list)))
					}
					l.ask("tasks/"+task+"/stop", stopping("enough"), nil)
					if then == "is cut off" {
						return errors.New("cut")
					}
					return nil
				})
				if code, got := l.call("delegations", in); code == 200 {
					t.Error("shown after the stop", string(got))
				}
				in["content_sha256"] = strings.Repeat("0", 64)
				for range 2 {
					// The log brings the decision back if its file is lost.
					must(t, os.Remove(l.work+"/tasks/"+task+"/stops/"+job+".json"))
					l.restart()
					if said, e := l.desk.s.Stops(task, job); e != nil || !slices.Equal(said, []string{"enough"}) {
						t.Fatal(said, e)
					}
					if v := l.look(task); v.State.State != "stopped" {
						t.Error("not shown as stopped", string(encoded(v)))
					}
					again := l.want("early", channel, "核對產品月的規則。")
					l.refused(409, "conflict", "delegations", again)
					l.refused(409, "conflict", "delegations", in)
					l.ask("tasks/"+task+"/resume", stopping("go-"+fmt.Sprint(time.Now().UnixNano())), nil)
					l.desk.engine.group.Wait()
					if v := l.look(task); v.State.State != "stopped" || len(v.Jobs) != 0 || l.yuki.posts()+l.launches() != 0 {
						t.Fatal(string(encoded(v)))
					}
				}
			})
		}
	}
}

// A stop that cannot be kept is refused. It never looks as if it had worked.
func TestStopThatCannotBeKept(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	l.at("delegation-prepared", func() error { return errors.New("cut") })
	l.call("delegations", l.want("old", "yuki", "核對產品月的規則。"))
	l.hook.Store(nil)
	// As an earlier version left it, without the name of its job.
	task := errands + agent.Letters("old")
	file := l.work + "/tasks/" + task + "/task.json"
	var x object
	must(t, json.Unmarshal(contents(t, file), &x))
	delete(x, "request_id")
	must(t, os.WriteFile(file, raw(t, x), 0600))
	l.refused(409, "unverified", "tasks/"+task+"/stop", stopping("enough"))
	if v := l.look(task); v.State.State != "idle" {
		t.Error(string(encoded(v)))
	}

	// Nobody knows how this one ended, so there may be something to stop.
	l.yuki.mu.Lock()
	l.yuki.first = func(w http.ResponseWriter, q *http.Request) bool {
		if q.URL.Path != "/agents/v1/operations/op-1" {
			return false
		}
		yukitest.Reply(w, 200, map[string]any{"operation_id": "op-1", "device_id": "device-2", "instance_id": "instance-1", "input_version": "x"})
		return true
	}
	l.yuki.mu.Unlock()
	in := l.want("lost", "yuki", "核對另一條規則。")
	made := l.shown(in)
	l.ask("delegations", in, nil)
	l.reaches(made.Task, "unverified")
	l.refused(409, "unverified", "tasks/"+made.Task+"/stop", stopping("really"))
}

// helper is another assistant under the settings of the first one. Both note
// the credential that they were given.
func (l *lab) helper(name, variable string, dirs ...string) (settings object, dir string) {
	l.Helper()
	dir = l.tools
	if name != "" {
		dir = l.T.TempDir()
		for _, file := range []string{"agent.py", "tool"} {
			must(l.T, os.WriteFile(dir+"/"+file, bytes.ReplaceAll(contents(l.T, l.tools+"/"+file), []byte(l.tools), []byte(dir)), 0700))
		}
	}
	must(l.T, os.WriteFile(dir+"/body", []byte(`echo "$SYNTHETIC_ONE$SYNTHETIC_TWO" >>"$T/given"; agent edit_pipeline`+"\n"), 0600))
	return object{"provider": "assist", "adapter": "fake", "path": dir + "/tool", "version": "1", "model": policy.Model{Vendor: "synthetic", Name: "synthetic", Version: "1"},
		"limit_seconds": 60, "credential": object{"env": variable}, "config_dirs": dirs}, dir
}

func init() {
	os.Setenv("SYNTHETIC_ONE", "synthetic-value-one-8Kd2")
	os.Setenv("SYNTHETIC_TWO", "synthetic-value-two-5Rm9")
}

// What was shown for one assistant never starts another one, and never gives
// the first the credential or the folders of another. Under the settings that
// were shown it goes on.
func TestChannelSwitched(t *testing.T) {
	t.Parallel()
	const cost, risk = "我接受這次費用", "我批准繼續這項工作"
	for _, way := range []string{"confirmed", "sent later", "cost", "risk"} {
		t.Run(way, func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			first, _ := l.helper("", "SYNTHETIC_ONE")
			second, other := l.helper("second", "SYNTHETIC_TWO")
			l.settings("helper", first)
			if l.probe("helper") != l.fps["helper"] {
				t.Fatal("another identity")
			}
			switch way {
			case "cost":
				l.prices(map[string]int64{"yuki/yuki_delegate": 3})
			case "risk":
				var calls atomic.Int32
				l.reviewer(&calls, nil)
			}
			in := l.want("switched", "helper", "核對產品月的規則。")
			made := l.shown(in)
			n := 0
			var act func() (int, []byte)
			switch act = func() (int, []byte) { return l.settled("delegations", in) }; way {
			case "sent later":
				l.at("delegation-confirmed", func() error { return errors.New("cut") })
				act()
				l.hook.Store(nil)
				act = func() (int, []byte) {
					n++
					return l.call("tasks/"+made.Task+"/resume", stopping("go-"+fmt.Sprint(n)))
				}
			case "cost":
				l.ask("delegations", in, &made)
				act = func() (int, []byte) {
					n++
					return l.settled("budget/confirm", object{"request_id": "pay-" + fmt.Sprint(n), "body": object{"job_id": made.Job, "amount": 8, "confirm": cost}})
				}
			case "risk":
				l.ask("delegations", in, &made)
				l.ask("jobs/"+made.Job+"/review", object{"request_id": "ask", "body": object{"channel": "peer"}}, nil)
				act = func() (int, []byte) {
					n++
					return l.settled("jobs/"+made.Job+"/resume", object{"request_id": "ok-" + fmt.Sprint(n), "body": object{"confirm": risk, "reason": "已核對"}})
				}
			}
			mixed := func(key string) object {
				s := object{}
				for k, v := range first {
					s[k] = v
				}
				s[key] = second[key]
				return s
			}
			folders := mixed("path")
			folders["path"], folders["config_dirs"] = first["path"], []string{other}
			program := contents(t, l.tools+"/tool")
			for name, s := range map[string]object{"both": second, "program": mixed("path"), "credential": mixed("credential"), "folders": folders, "update": first} {
				l.settings("helper", s)
				if name == "update" {
					must(t, os.WriteFile(l.tools+"/tool", append(slices.Clone(program), "# newer\n"...), 0700))
				}
				for _, again := range []bool{false, true} {
					if again {
						l.restart()
					}
					code, got := act()
					l.desk.engine.group.Wait()
					if code == 200 && (way == "confirmed" || way == "risk") {
						t.Error(name, "accepted", string(got))
					}
					if v := l.look(made.Task); code == 200 && (v.State.State != "error" || !strings.Contains(v.State.Detail, "設定")) {
						t.Error(name, "no reason", string(encoded(v.State)))
					}
					for _, dir := range []string{l.tools, other} {
						if _, e := os.Stat(dir + "/launches"); !errors.Is(e, os.ErrNotExist) {
							t.Fatal(name, "started", dir == other, string(contents(t, dir+"/given")))
						}
					}
				}
			}
			l.settings("helper", first)
			must(t, os.WriteFile(l.tools+"/tool", program, 0700))
			if code, got := act(); code != 200 {
				r, _ := policy.RiskState(l.desk.s, made.Job)
				t.Fatal(string(got), r.Status, r.Reason)
			}
			l.reaches(made.Task, "completed")
			if given := strings.Fields(string(contents(t, l.tools+"/given"))); !slices.Equal(given, []string{os.Getenv("SYNTHETIC_ONE")}) {
				t.Fatal(given)
			}
		})
	}
}

// The digest covers the whole delegation. If any part of what is on record
// differs from what was confirmed, nothing is sent and nothing is replaced.
func TestAlteredDelegation(t *testing.T) {
	t.Parallel()
	for _, channel := range []string{"yuki", "helper"} {
		t.Run(channel, func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			in := l.want("altered", channel, "核對產品月的規則。")
			task := l.shown(in).Task
			l.at("delegation-confirmed", func() error { return errors.New("cut") })
			l.call("delegations", in)
			l.hook.Store(nil)
			dir := l.work + "/tasks/" + task
			whole, shown, said := contents(t, dir+"/delegation.json"), contents(t, dir+"/shown.json"), contents(t, dir+"/confirmed.json")
			n := 0
			resume := func() {
				t.Helper()
				l.restart()
				n++
				l.ask("tasks/"+task+"/resume", stopping("go-"+fmt.Sprint(n)), nil)
				l.desk.engine.group.Wait()
			}
			for name, edit := range map[string]func(x, access object){
				"work":      func(x, _ object) { x["work_id"] = "w2" },
				"trial":     func(x, _ object) { x["trial"] = false },
				"run":       func(x, _ object) { x["base_run"] = l.other },
				"digest":    func(x, _ object) { x["base_run_sha256"] = strings.Repeat("0", 64) },
				"selection": func(x, _ object) { x["selection_sha256"] = strings.Repeat("0", 64) },
				"time":      func(x, _ object) { x["limit_seconds"] = 59 },
				"fields":    func(x, _ object) { x["fields"].(object)["relations"] = []string{"unit"} },
				"level":     func(_, access object) { access["level"] = "full" },
				"kind":      func(_, access object) { access["synthetic"] = false },
				"recipient": func(_, access object) {
					access["recipient"] = l.fps[map[string]string{"yuki": "helper", "helper": "yuki"}[channel]]
				},
			} {
				var x object
				must(t, json.Unmarshal(whole, &x))
				x["fields"], x["access"] = object(x["fields"].(map[string]any)), object(x["access"].(map[string]any))
				edit(x, x["access"].(object))
				must(t, os.WriteFile(dir+"/delegation.json", raw(t, x), 0600))
				if bytes.Equal(raw(t, x), whole) {
					t.Fatal(name)
				}
				resume()
				v := l.look(task)
				if l.yuki.posts()+l.launches() != 0 || len(v.Jobs) != 0 || v.State.State != "error" {
					t.Fatal(name, "sent", string(encoded(v)))
				}
				if !bytes.Equal(shown, contents(t, dir+"/shown.json")) || !bytes.Equal(said, contents(t, dir+"/confirmed.json")) {
					t.Fatal(name, "replaced a decision")
				}
			}
			must(t, os.WriteFile(dir+"/delegation.json", whole, 0600))
			for range 2 {
				resume()
				l.reaches(task, "completed")
			}
			if l.yuki.posts()+l.launches() != 1 {
				t.Fatal(l.yuki.posts(), l.launches())
			}
		})
	}
}

// What is sent has to be the delegation that was confirmed, and not only what
// the job on record says it is. If anything in the job differs, nothing starts,
// and the task says why until the job is the same again.
func TestAlteredJob(t *testing.T) {
	t.Parallel()
	const cost, risk = "我接受這次費用", "我批准繼續這項工作"
	for channel, fields := range map[string][]string{
		"yuki": {"yuki.agent_target.device_id", "yuki.agent_target.instance_id", "yuki.agent_target.input_version", "yuki.operation", "yuki.target", "yuki.payload.text", "yuki.payload_hash",
			"yuki.request_person_id", "yuki.conversation_id", "yuki.origin", "yuki.binding_id", "context_id", "context_sha256"},
		"helper": {"copy_sha256", "instruction_sha256", "tool"},
	} {
		for _, way := range []string{"cost", "risk"} {
			if channel == "yuki" && way == "risk" {
				continue // nobody can tell which model a service uses, so its risks have no independent reviewer
			}
			t.Run(channel+" "+way, func(t *testing.T) {
				t.Parallel()
				l := newLab(t)
				if way == "cost" {
					l.prices(map[string]int64{map[string]string{"yuki": "helper/assist_code", "helper": "yuki/yuki_delegate"}[channel]: 3})
				} else {
					var calls atomic.Int32
					l.reviewer(&calls, nil)
				}
				in := l.want("altered", channel, "核對產品月的規則。")
				made := l.shown(in)
				l.ask("delegations", in, &made)
				if way == "risk" {
					l.ask("jobs/"+made.Job+"/review", object{"request_id": "ask", "body": object{"channel": "peer"}}, nil)
				}
				n := 0
				act := func() (int, []byte) {
					n++
					if way == "cost" {
						return l.settled("budget/confirm", object{"request_id": "pay-" + fmt.Sprint(n), "body": object{"job_id": made.Job, "amount": 8, "confirm": cost}})
					}
					return l.settled("jobs/"+made.Job+"/resume", object{"request_id": "ok-" + fmt.Sprint(n), "body": object{"confirm": risk, "reason": "已核對"}})
				}
				file := l.work + "/jobs/" + made.Job + "/job.json"
				whole := contents(t, file)
				for _, name := range append(fields, "grant_ids", "policy_version", "step_key", "origin_step", "executor", "grant_nonce_sha256", "parent") {
					var x map[string]any
					must(t, json.Unmarshal(whole, &x))
					at := x
					path := strings.Split(name, ".")
					for _, k := range path[:len(path)-1] {
						at = at[k].(map[string]any)
					}
					switch k := path[len(path)-1]; k {
					case "grant_ids":
						at[k] = append([]any{"another"}, at[k].([]any)...)
					case "policy_version":
						at[k] = at[k].(float64) + 1
					case "operation":
						at[k] = "work_input"
					case "executor":
						at[k] = l.fps[map[string]string{"yuki": "helper", "helper": "yuki"}[channel]]
					case "text":
						at[k] = "另一句話。"
					default:
						was, _ := at[k].(string)
						at[k] = "x" + strings.TrimPrefix(was, was[:min(1, len(was))])
					}
					must(t, os.WriteFile(file, raw(t, x), 0600))
					code, got := act()
					l.desk.engine.group.Wait()
					v := l.look(made.Task)
					if l.yuki.posts()+l.launches() != 0 {
						t.Error(name, "started", code, string(got))
						return
					}
					if v.Jobs[0].Exec != "registered" || code == 200 && (v.State.State != "error" || !strings.Contains(v.State.Detail, "委派")) {
						t.Error(name, code, string(got), string(encoded(v.State)))
					}
					must(t, os.WriteFile(file, whole, 0600))
				}
				if code, got := act(); code != 200 {
					t.Fatal(string(got))
				}
				l.reaches(made.Task, "completed")
				if l.yuki.posts()+l.launches() != 1 {
					t.Fatal(l.yuki.posts(), l.launches())
				}
			})
		}
	}
}

// Work at the service is judged by what was registered. If its job says something
// else meanwhile, the job stays as it is until that is put right.
func TestAlteredWhileItRuns(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"origin", "payload_hash", "conversation_id"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			l.yuki.set("running", 1, true)
			in := l.want("running", "yuki", "核對產品月的規則。")
			made := l.shown(in)
			l.ask("delegations", in, &made)
			l.until("a reading", func() bool { v := l.look(made.Task); return v.Errand.Observation != nil })
			file := l.work + "/jobs/" + made.Job + "/job.json"
			var whole []byte
			must(t, l.desk.s.Locked(func() error {
				var x map[string]any
				whole = contents(t, file)
				must(t, json.Unmarshal(whole, &x))
				x["yuki"].(map[string]any)[name] = "http://127.0.0.1:1"
				return os.WriteFile(file, raw(t, x), 0600)
			}))
			l.until("the reason", func() bool {
				v := l.look(made.Task).State
				return v.State == "error" && strings.Contains(v.Detail, "委派")
			})
			l.desk.engine.group.Wait()
			if j := l.look(made.Task).Jobs[0]; j.Exec != "started" {
				t.Fatal("judged", j.Exec)
			}
			must(t, os.WriteFile(file, whole, 0600))
			l.yuki.set("succeeded", 2, false)
			l.ask("tasks/"+made.Task+"/resume", stopping("on"), nil)
			l.reaches(made.Task, "completed")
			if l.yuki.posts() != 1 {
				t.Fatal(l.yuki.posts())
			}
		})
	}
}

// The job changes right after it was compared. Whoever finds that first only knows
// of a conflict, or cannot read the job. The researcher still learns that it is the
// delegation.
func TestAlteredOnceCompared(t *testing.T) {
	t.Parallel()
	for name, alter := range map[string]func(*lab, []byte) []byte{
		"confirmed": func(l *lab, whole []byte) []byte {
			x := unpack[map[string]any](l.T, whole)
			x["yuki"].(map[string]any)["origin"] = "http://127.0.0.1:1"
			return raw(l.T, x)
		},
		"followed": func(l *lab, whole []byte) []byte { return whole[:len(whole)/2] }, // while it is written
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			l.yuki.set("running", 1, true)
			if name == "confirmed" {
				l.prices(map[string]int64{"helper/assist_code": 3})
			}
			in := l.want("compared", "yuki", "核對產品月的規則。")
			made := l.shown(in)
			l.ask("delegations", in, &made)
			if name == "followed" {
				l.shut(l.api)
			}
			file := l.work + "/jobs/" + made.Job + "/job.json"
			whole := contents(t, file)
			l.at("delegation-compared", func() error { return os.WriteFile(file, alter(l, whole), 0600) })
			pay := func(id string) (int, []byte) {
				return l.settled("budget/confirm", object{"request_id": id, "body": object{"job_id": made.Job, "amount": 8, "confirm": "我接受這次費用"}})
			}
			if name == "confirmed" {
				pay("pay-1")
			} else {
				l.open()
			}
			l.desk.engine.group.Wait()
			altered := contents(t, file)
			must(t, os.WriteFile(file, whole, 0600)) // a torn one cannot be shown
			if v := l.look(made.Task).State; bytes.Equal(altered, whole) || v.State != map[string]string{"confirmed": "waiting", "followed": "error"}[name] || !strings.Contains(v.Detail, "委派") {
				t.Fatalf("%+v", v)
			}
			if name == "confirmed" {
				if code, got := pay("pay-2"); code != 200 {
					t.Fatal(string(got))
				}
			}
			l.yuki.set("succeeded", 2, false)
			l.ask("tasks/"+made.Task+"/resume", stopping("on"), nil)
			l.reaches(made.Task, "completed")
			if l.yuki.posts() != 1 {
				t.Fatal(l.yuki.posts())
			}
		})
	}
}

// The job is compared once more in the step that starts the work.
func TestAlteredAtTheLastMoment(t *testing.T) {
	t.Parallel()
	for channel, was := range map[string]string{"yuki": "instance-1", "helper": "delegate"} {
		for _, now := range []string{"instance-2", was} {
			t.Run(channel+" "+now, func(t *testing.T) {
				t.Parallel()
				l := newLab(t)
				in := l.want("altered", channel, "核對產品月的規則。")
				made := l.shown(in)
				done := false
				l.at(map[string]string{"yuki": "external-delivered", "helper": "assist-forked"}[channel], func() error {
					if file := l.work + "/jobs/" + jobs.ID("altered") + "/job.json"; !done {
						done = true
						must(t, os.WriteFile(file, bytes.ReplaceAll(contents(t, file), []byte(`"`+was+`"`), []byte(`"`+now+`"`)), 0600))
					}
					return nil
				})
				l.call("delegations", in)
				l.desk.engine.group.Wait()
				if n := l.yuki.posts() + l.launches(); !done || n != map[bool]int{true: 1}[now == was] {
					t.Fatal(done, n, string(encoded(l.look(made.Task).State)))
				}
			})
		}
	}
}

// Work at the service that is no errand of this window is stopped by the same
// rule: one request is one decision, however often it is sent.
func TestStopOfOtherServiceWork(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	s := &jobs.Store{Root: l.desk.s.Root}
	must(t, s.Locked(func() error {
		return s.Task(jobs.Task{ID: "elsewhere", Study: "t01", Synthetic: jobs.Synthetic, Goal: "goal", Channel: "yuki", By: "tester"})
	}))
	j, e := s.ExecuteExternal(jobs.Binding{RequestID: "earlier", Kind: "yuki", TaskID: "elsewhere", StepKey: "step", OriginStep: "step", Executor: l.fps["yuki"],
		Yuki: &jobs.YukiBinding{Origin: "https://service.invalid", Operation: "message", PayloadHash: "x"}}, func(j *jobs.Job) error { return s.Accept(j.ID, "p") })
	must(t, e)
	l.at("core-answer", func() error { return errors.New("cut") })
	l.call("jobs/"+j.ID+"/stop", stopping("enough"))
	l.ask("jobs/"+j.ID+"/stop", stopping("enough"), nil)
	if said, e := l.desk.s.Stops("elsewhere", j.ID); e != nil || !slices.Equal(said, []string{"enough"}) {
		t.Fatal(said, e)
	}
}

// Every field of the errand, the task and the channel is under the digest, also
// one that is added later. Only two settings are left out on purpose.
func TestSealCoversEverything(t *testing.T) {
	t.Parallel()
	for _, channel := range []string{"yuki", "helper"} {
		l := newLab(t)
		w, e := l.desk.workerFor(l.shown(l.want("sealed", channel, "核對產品月的規則。")).Task)
		must(t, e)
		content, e := w.stage()
		must(t, e)
		sum, e := w.seal(content)
		must(t, e)
		var each func(name string, v reflect.Value)
		each = func(name string, v reflect.Value) {
			if v.Kind() == reflect.Struct {
				for i := range v.NumField() {
					each(name+"."+v.Type().Field(i).Name, v.Field(i))
				}
				return
			}
			old := reflect.New(v.Type()).Elem()
			old.Set(v)
			switch v.Kind() {
			case reflect.String:
				v.SetString(v.String() + "x")
			case reflect.Bool:
				v.SetBool(!v.Bool())
			case reflect.Int, reflect.Int64:
				v.SetInt(v.Int() + 1)
			case reflect.Uint8: // jobs.StudyKind
				v.SetUint(v.Uint() ^ uint64(jobs.Real^jobs.Synthetic))
			case reflect.Slice:
				v.Set(reflect.Append(v.Slice3(0, v.Len(), v.Len()), reflect.New(v.Type().Elem()).Elem()))
			default:
				t.Fatal("not altered:", name, v.Kind())
			}
			got, e := w.seal(content)
			if free := name == "channel.Timeout" || name == "channel.Conversation"; free != (got == sum) || free && e != nil {
				t.Error(channel, name, got == sum, e)
			}
			v.Set(old)
		}
		each("errand", reflect.ValueOf(&w.errand).Elem())
		each("task", reflect.ValueOf(&w.task).Elem())
		each("channel", reflect.ValueOf(&w.tool).Elem())
		each("content", reflect.ValueOf(&content[0]).Elem())
		if again, e := w.seal(content); e != nil || again != sum {
			t.Error(channel, "not restored", e)
		}
	}
}

// The core died after a review was bound and before it was sent. The same
// request sends it then. Another one takes its place, and neither sends twice.
func TestReviewBoundBeforeTheEnd(t *testing.T) {
	t.Parallel()
	for _, order := range [][]string{{"one", "one"}, {"two", "two", "one"}} {
		t.Run(strings.Join(order, " "), func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			var calls atomic.Int32
			peer := l.reviewer(&calls, nil)
			in := l.want("risky", "helper", "核對產品月的規則。")
			made := l.shown(in)
			l.ask("delegations", in, &made)
			l.at("review-bound", func() error { return errors.New("cut") })
			l.call("jobs/"+made.Job+"/review", object{"request_id": "one", "body": object{"channel": "peer"}})
			for i, request := range order {
				l.hook.Store(nil)
				l.restart()
				peer()
				if i == 0 {
					// Its own answer is lost, so the core has to find it again.
					l.at("core-answer", func() error { return errors.New("cut") })
				}
				code, got := l.call("jobs/"+made.Job+"/review", object{"request_id": request, "body": object{"channel": "peer"}})
				if calls.Load() != 1 || i > 0 && (code == 200) != (request == order[0]) {
					t.Fatal(i, request, calls.Load(), code, string(got))
				}
			}
			if r, e := policy.RiskState(l.desk.s, made.Job); e != nil || policy.Verdict(l.desk.s, r) == nil {
				t.Fatal(e, r.Status, r.Reason)
			}
		})
	}
}
