package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/yuki/yukitest"
)

type happenings struct {
	Last    int64 `json:"last_seq"`
	Changes []happening
}

func (l *lab) changes(after int64) (x happenings) {
	l.Helper()
	l.ask(fmt.Sprintf("changes?study=t01&synthetic=true&after_seq=%d", after), nil, &x)
	if x.Changes == nil {
		l.Fatal("no list of changes")
	}
	for i, v := range x.Changes {
		if v.Seq <= after || i > 0 && v.Seq <= x.Changes[i-1].Seq || v.Seq > x.Last {
			l.Fatal(string(encoded(x)))
		}
	}
	return x
}

func (x happenings) of(kind string) (out []happening) {
	for _, v := range x.Changes {
		if v.Kind == kind {
			out = append(out, v)
		}
	}
	return out
}

// reconnect reads the stream of events from the start, as a window does that lost
// its connection.
func (l *lab) reconnect() string {
	ctx, end := context.WithTimeout(l.Context(), 300*time.Millisecond)
	defer end()
	q := httptest.NewRequestWithContext(ctx, "GET", "/v1/events/stream?after=0", nil)
	q.Host = host
	q.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	l.ServeHTTP(w, q)
	return w.Body.String()
}

// What happened since the researcher left shows once each, however often they come
// back, and what was there before does not show again.
func TestChanges(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	one := int64(1)
	l.partner.says = func(n int, _ model.Request) (model.Response, error) {
		r := model.Response{Text: "好的。", Model: "partner", RequestID: "synthetic", Usage: &one}
		if n == 1 || n == 3 {
			r.ToolCalls = []jobs.ToolCall{pointing("one", coefficient)}
		}
		return r, nil
	}
	task := l.talk("discussions", l.topic("d1", "哪里要再看？")).Discussion.TaskID
	l.answered(task)
	all := l.changes(0)
	if h, p, r := all.of("hint"), all.of("pending"), all.of("result"); len(h) != 1 || h[0].Hint == nil || len(p) != 1 || !p[0].Open || p[0].Waiting != "researcher_input" || len(r) != 2 || r[0].Outcome != "succeeded" || r[0].Work != "model_turn" {
		t.Fatal(string(encoded(all)))
	}
	l.ask("session/t01/events?synthetic=true", object{"actor": "researcher", "type": "leave", "request_id": "bye", "events_seq": all.Last}, nil)
	left := func() int64 {
		scene := unpack[sceneView](t, func() []byte { _, b := l.call(siteOf, nil); return b }())
		return *scene.State.LastLeave.EventsSeq
	}
	if x := l.changes(left()); len(x.Changes) != 0 || x.Last != all.Last {
		t.Fatal(string(encoded(x)))
	}
	l.talk("discussions/"+task+"/messages", object{"request_id": "m1", "text": "继续"})
	l.answered(task)
	now := l.changes(left())
	if h, p := now.of("hint"), now.of("pending"); len(h) != 1 || h[0].Job == all.of("hint")[0].Job || len(p) != 1 || !p[0].Open || len(now.of("result")) != 2 || len(now.Changes) != 4 {
		t.Fatal(string(encoded(now)))
	}
	if got := l.reconnect(); !strings.Contains(got, now.of("hint")[0].Job) {
		t.Fatal(got)
	}
	l.restart()
	if again := l.changes(left()); left() != all.Last || !reflect.DeepEqual(again, now) {
		t.Fatal(left(), string(encoded(again)))
	}
	// The question of the first evening was answered since.
	if x := l.changes(0); x.of("pending")[0].Open || !x.of("pending")[1].Open || len(x.Changes) != len(all.Changes)+4 {
		t.Fatal(string(encoded(x)))
	}
	var other happenings
	if l.ask("changes?study=t01&synthetic=false&after_seq=0", nil, &other); len(other.Changes) != 0 {
		t.Fatal(string(encoded(other)))
	}
	// The journal that the researcher left had more than this one.
	l.refused(409, "damaged", fmt.Sprintf("changes?study=t01&synthetic=true&after_seq=%d", l.changes(0).Last+1), nil)
	for _, path := range []string{"changes?study=t01&after_seq=0", "changes?study=t01&synthetic=true", "changes?study=t01&synthetic=true&after_seq=-1"} {
		l.refused(400, "bad_request", path, nil)
	}
}

// scripts are the digests of what a run of the base runs.
func (l *talks) scripts() (out []string) {
	l.Helper()
	v, e := baseline.OpenVerified(l.runs + "/" + l.base)
	must(l.T, e)
	defer v.Close()
	for _, x := range v.Manifest.Files {
		if x.Role == "script" {
			out = append(out, x.SHA256)
		}
	}
	return out
}

// A request of the model for a run is something to decide only if the researcher is
// what it lacks. Such an evening may leave nothing but that and a hint.
func TestNightOfRequests(t *testing.T) {
	t.Parallel()
	for name, x := range map[string]struct {
		previewed, granted, asks bool
	}{"no preview": {false, false, false}, "granted already": {true, true, false}, "waits": {true, false, true}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newTalks(t, "summary")
			scripts, actions := l.scripts(), []string{"model_call", "read_summary", "propose", "preview"}
			if x.granted {
				actions = append(actions, "run_derived")
			}
			l.publish(func(p *policy.Policy) {
				p.Channels["talk"] = policy.Channel{Fingerprint: l.fps["talk"], Autonomy: "trial", Egress: "summary"}
				for _, action := range actions {
					for id, o := range map[string]policy.Object{"any": {}, "chosen": {Selection: l.selection.ID, SelectionSHA256: l.selection.SHA256}} {
						o.Study, o.Synthetic, o.BaseRunSHA256, o.WallSeconds, o.Scopes, o.Scripts = "t01", jobs.Synthetic, l.sha, 600, []string{"batch"}, scripts
						p.Grants = append(p.Grants, policy.Grant{ID: action + "-" + id, Fingerprint: l.fps["talk"], Action: action, Object: o, ExpiresAt: time.Now().Add(time.Hour)})
					}
				}
			})
			one, task := int64(1), ""
			l.partner.says = func(n int, _ model.Request) (model.Response, error) {
				r := model.Response{Text: "好的。", Model: "partner", RequestID: "synthetic", Usage: &one}
				if n > 2 {
					return r, nil
				}
				list, e := os.ReadDir(l.work + "/discussions/requests")
				if e != nil {
					return r, e
				}
				task = unpack[remark](t, contents(t, l.work+"/discussions/requests/"+list[0].Name())).TaskID
				id, e := l.desk.CallJob(task, 1, "p")
				if e != nil {
					return r, e
				}
				if n == 1 {
					r.ToolCalls = []jobs.ToolCall{{ID: "p", Name: "propose", Arguments: encoded(object{"scope": "batch", "dedupe": "all"})}}
					if x.previewed {
						r.ToolCalls = append(r.ToolCalls, jobs.ToolCall{ID: "v", Name: "preview", Arguments: encoded(object{"proposal": id})})
					}
					return r, nil
				}
				if x.granted {
					all, e := l.desk.branches.Proposals()
					if e != nil {
						return r, e
					}
					if _, e = l.desk.branches.Authorize("tester", "", []branch.Item{{Proposal: all[0].ID, Version: 1}}, 1); e != nil {
						return r, e
					}
				}
				r.ToolCalls = []jobs.ToolCall{pointing("one", coefficient), {ID: "r", Name: "request_run", Arguments: encoded(object{"proposal": id})}}
				return r, nil
			}
			l.talk("discussions", l.topic("d1", "换一种去重？"))
			var asked *agent.CallView
			l.until("the request", func() bool {
				l.partner.mu.Lock()
				id := task
				l.partner.mu.Unlock()
				if id == "" {
					return false
				}
				for _, turn := range l.talk("discussions/"+id, nil).Discussion.Turns {
					for _, c := range turn.Calls {
						if c.Tool == "request_run" && c.Outcome != "" {
							asked = &c
						}
					}
				}
				return asked != nil
			})
			all := l.changes(0)
			requests := slices.DeleteFunc(all.of("pending"), func(y happening) bool { return y.Work != "tool_call" })
			if len(requests) != map[bool]int{true: 1, false: 0}[x.asks] || x.asks && !requests[0].Open {
				t.Fatal(string(encoded(asked)), string(encoded(all)))
			}
			if !x.asks {
				return
			}
			// They left when the last turn was over.
			results := all.of("result")
			night := l.changes(results[len(results)-1].Seq)
			if len(night.Changes) != 2 || len(night.of("hint")) != 1 || len(night.of("pending")) != 1 {
				t.Fatal(string(encoded(night)))
			}
			l.reconnect()
			l.restart()
			if again := l.changes(results[len(results)-1].Seq); !reflect.DeepEqual(again, night) {
				t.Fatal(string(encoded(again)))
			}
		})
	}
}

// What waits for a permission is pending until it is given, and work whose end
// nobody knows is not a result.
func TestChangesInWork(t *testing.T) {
	t.Parallel()
	l := newTalks(t, "summary")
	scripts := l.scripts()
	l.allowBut("summary", func(g *policy.Grant) { g.Object.Scopes, g.Object.Scripts = []string{"batch"}, scripts }, "model_call", "read_summary", "propose", "preview")
	one := int64(1)
	l.partner.says = func(n int, _ model.Request) (model.Response, error) {
		r := model.Response{Text: "好的。", Model: "partner", RequestID: "synthetic", Usage: &one}
		if n > 1 {
			return r, nil
		}
		list, e := os.ReadDir(l.work + "/discussions/requests")
		if e != nil {
			return r, e
		}
		task := unpack[remark](t, contents(t, l.work+"/discussions/requests/"+list[0].Name())).TaskID
		id, e := l.desk.CallJob(task, 1, "p")
		args := func(v object) json.RawMessage { return encoded(v) }
		r.ToolCalls = []jobs.ToolCall{{ID: "p", Name: "propose", Arguments: args(object{"scope": "batch", "dedupe": "all"})},
			{ID: "v", Name: "preview", Arguments: args(object{"proposal": id})}, {ID: "r", Name: "request_run", Arguments: args(object{"proposal": id})}}
		return r, e
	}
	// Somebody looks when the journal has the request already and the job is not
	// written yet.
	early := make(chan happenings, 1)
	var once sync.Once
	l.desk.s.Fault = func(at string) error {
		if !strings.HasSuffix(at, "-synced") {
			return nil
		}
		log, e := os.ReadFile(l.work + "/events.jsonl")
		if e != nil {
			return e
		}
		log = log[bytes.LastIndexByte(log[:len(log)-1], '\n')+1:]
		if j := unpack[jobs.Job](t, unpack[jobs.Event](t, log).Data); j.Tool == "request_run" && j.Outcome == "blocked" {
			once.Do(func() {
				go func() { early <- l.changes(0) }()
				time.Sleep(300 * time.Millisecond)
			})
		}
		return nil
	}
	l.talk("discussions", l.topic("d1", "换一种去重？"))
	x := <-early
	if p := x.of("pending"); len(p) != 1 || !p[0].Open {
		t.Fatal("not settled", string(encoded(x)))
	}
	if p := x.of("pending")[0]; !p.Open || p.Work != "tool_call" || len(p.Required) == 0 || len(x.of("hint")) != 0 {
		t.Fatal(string(encoded(x)))
	}
	if r := x.of("result"); len(r) != 2 || r[1].Work != "model_turn" && r[1].Work != "preview" {
		t.Fatal(string(encoded(x)))
	}

	// A service answers with something that proves nothing.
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
	last := x.Last
	if x = l.changes(last); len(x.of("unverified")) != 1 || !x.of("unverified")[0].Open || x.of("unverified")[0].Job != made.Job || len(x.of("result")) != 0 {
		t.Fatal(string(encoded(x)))
	}
	l.ask("jobs/"+made.Job+"/resolve", object{"request_id": "closed", "body": object{"outcome": "failed", "accept_risk": true, "reason": "已核对"}}, nil)
	if x = l.changes(last); len(x.of("unverified")) != 1 || x.of("unverified")[0].Open || len(x.of("result")) != 1 || x.of("result")[0].Outcome != "failed" {
		t.Fatal(string(encoded(x)))
	}
	// A job that cannot be read any more hides nothing else.
	must(t, os.WriteFile(l.work+"/jobs/"+made.Job+"/job.json", []byte("{"), 0600))
	if again := l.changes(0).of("pending"); len(again) == 0 || again[0].Damaged {
		t.Fatal(string(encoded(again)))
	}
	if x = l.changes(last); len(x.of("unverified")) != 1 || !x.of("unverified")[0].Damaged {
		t.Fatal(string(encoded(x)))
	}
}
