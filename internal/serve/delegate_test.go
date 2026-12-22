package serve

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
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
	p, e := policy.Current(l.desk.s, "t01")
	must(l.T, e)
	p.Study = "t01"
	p.Channels, p.Grants = map[string]policy.Channel{}, nil
	for id, action := range map[string]string{"helper": "assist_code", "yuki": "yuki_delegate"} {
		p.Channels[id] = policy.Channel{Fingerprint: l.fps[id], Autonomy: "explore", Egress: "summary"}
		p.Grants = append(p.Grants, policy.Grant{ID: id, Fingerprint: l.fps[id], Action: action, Object: policy.Object{Study: "t01", BaseRunSHA256: l.sha, WallSeconds: 60}, ExpiresAt: time.Now().Add(time.Hour)})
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
func (l *lab) ask(path string, body, out any) {
	l.Helper()
	code, got := l.call(path, body)
	if code != 200 {
		l.Fatalf("%s: %d %s", path, code, got)
	}
	if out != nil {
		must(l.T, json.Unmarshal(got, out))
	}
}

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
	l.ask("channels/"+id+"/probe", object{"request_id": "probe-" + id + "-" + fmt.Sprint(time.Now().UnixNano()), "body": object{"study": "t01"}}, &a)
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

func (l *lab) until(what string, ok func() bool) {
	l.Helper()
	for end := time.Now().Add(90 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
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
	l.desk.s.Fault = func(name string) error {
		if name == point && passed.CompareAndSwap(false, true) {
			return do()
		}
		return nil
	}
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
				l.desk.s.Fault = nil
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
	l.ask("channels", nil, &v)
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
		o := policy.Object{Study: "t01", BaseRunSHA256: l.sha}
		p, e := policy.Current(l.desk.s, "t01")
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
