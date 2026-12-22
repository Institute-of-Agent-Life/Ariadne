package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
)

// A turn is marked before its last check and is sent right after it. If the core
// ends between the two, it is rightly given up. These tests want one that left.
const onItsWay = 700 * time.Millisecond

// A core that ends lets the turn on its way finish within a few seconds and
// starts no other. The next core leaves the task alone until the researcher
// resumes it, and a turn that was cut off is never sent again.
func TestCoreEnds(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		slow    int
		exec    string
		resumed string
	}{"finishes": {2500, "exited", ""}, "past the grace": {8000, "unverified", "unverified"}, "cut": {60000, "unverified", "unverified"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := taskSetup(t)
			f.share(t)
			f.qualify(t)
			id := f.create(t, f.input("ending", "核对产品月 08-2025-05 的规则。"))
			var script map[string]any
			require(t, json.Unmarshal(data(t, "../../examples/p04-agents/model/normal.json"), &script))
			script["turns"].([]any)[0].(obj)["fault"] = obj{"slow_ms": c.slow}
			require(t, os.WriteFile(f.script, encodeTest(script), 0600))
			f.api.ask(t, 200, "tasks/"+id+"/resume", obj{"request_id": "go"}, nil)
			var v deskTask
			until(t, "the send", func() bool {
				v = deskTask{}
				f.api.ask(t, 200, "tasks/"+id, nil, &v)
				return len(v.Agent.Turns) == 1 && (v.Agent.Turns[0].Exec == "intent" || v.Agent.Turns[0].Exec == "started")
			})
			time.Sleep(onItsWay)
			// A connection without a request keeps the listener busy for longer
			// than the first turn takes. No second turn may start meanwhile.
			idle, e := net.Dial("tcp", strings.TrimPrefix(f.api.URL, "http://"))
			require(t, e)
			defer idle.Close()
			var core serve.Core
			f.api.ask(t, 200, "core", nil, &core)
			require(t, syscall.Kill(core.PID, syscall.SIGTERM))
			ended(t, f.api)

			d := detached{f.bin, f.runs, f.work}
			f.api = d.attach(t)
			next := d.record(t)
			t.Cleanup(func() { syscall.Kill(next.PID, syscall.SIGTERM); ended(t, f.api) })
			if next.PID == core.PID {
				t.Fatal("the old core is still there")
			}
			v = deskTask{}
			f.api.ask(t, 200, "tasks/"+id, nil, &v)
			if len(v.Agent.Turns) != 1 || v.Agent.Turns[0].Exec != c.exec || v.State.State != "idle" {
				t.Fatal(string(encodeTest(v)))
			}
			f.api.ask(t, 200, "tasks/"+id+"/resume", obj{"request_id": "again"}, nil)
			v = f.settled(t, id)
			if c.resumed != "" && (v.State.State != c.resumed || len(v.Agent.Turns) != 1) || c.resumed == "" && len(v.Agent.Turns) < 2 {
				t.Fatal(string(encodeTest(v)))
			}
		})
	}
}

// A local run that is held does not keep the core. It stays as it is under its
// own supervisor, and the next core finds it and can let it go on.
func TestCoreLeavesRun(t *testing.T) {
	t.Parallel()
	f := taskSetup(t)
	f.share(t)
	f.qualify(t)
	id := f.create(t, f.input("normal", "核对产品月 08-2025-05 的规则。"))
	r, e := agent.Open(f.runs, f.work)
	require(t, e)
	defer r.Close()
	name := func(turn int) string {
		job, e := r.CallJob(id, turn, "call-normal-"+string(rune('0'+turn)))
		require(t, e)
		return `"` + job + `"`
	}
	f.play(t, "model/normal.json", `"$base"`, `"`+f.base+`"`, `"$group"`, name(3), `"$group_run"`, name(5), `"$global"`, name(7))
	f.api.ask(t, 200, "tasks/"+id+"/resume", obj{"request_id": "go"}, nil)
	v := f.settled(t, id)
	if v.State.Waiting != "authorization" {
		t.Fatal(string(encodeTest(v)))
	}
	call, e := f.Jobs().Get(v.State.Job)
	require(t, e)
	status, e := f.ProposalStatus(call.Proposal)
	require(t, e)
	_, e = f.Authorize("tester", "", []branch.Item{{Proposal: call.Proposal, Version: status.Previews[len(status.Previews)-1]}}, 1)
	require(t, e)
	f.api.ask(t, 200, "tasks/"+id+"/resume", obj{"request_id": "run"}, nil)
	var run *jobs.Job
	for end := time.Now().Add(25 * time.Second); run == nil && time.Now().Before(end); time.Sleep(time.Millisecond) {
		list, e := f.Jobs().Jobs(id)
		require(t, e)
		for _, j := range list {
			if j.Kind == "run" && j.Exec == "started" && f.Jobs().Control(j.ID, "pause") == nil {
				run = j
			}
		}
	}
	if run == nil {
		t.Fatal("the run was never held")
	}
	t.Cleanup(func() { f.Jobs().Control(run.ID, "resume") })

	var core serve.Core
	f.api.ask(t, 200, "core", nil, &core)
	start := time.Now()
	require(t, syscall.Kill(core.PID, syscall.SIGTERM))
	ended(t, f.api)
	f.api = detached{f.bin, f.runs, f.work}.attach(t)
	if took := time.Since(start); took > 12*time.Second {
		t.Fatal("the held run kept the core", took)
	}
	next := detached{f.bin, f.runs, f.work}.record(t)
	t.Cleanup(func() { syscall.Kill(next.PID, syscall.SIGTERM); ended(t, f.api) })
	if now, e := f.Jobs().Get(run.ID); e != nil || now.Exec != "started" || now.Waiting != "paused" {
		t.Fatal(now, e)
	}
	// Late copies of a decision about the task leave a newer one about this run
	// alone, in both directions.
	now := time.Now()
	keep := func(request, route string, after time.Duration, answered bool) obj {
		body := obj{"request_id": request}
		what := "POST /v1/" + route
		x := obj{"request_sha256": fmt.Sprintf("%x", sha256.Sum256(append([]byte(what+"\n"), encodeTest(body)...))), "what": what, "at": now.Add(after * time.Millisecond).UTC().Format(time.RFC3339Nano)}
		if answered {
			x["answer"] = obj{}
		}
		require(t, os.WriteFile(filepath.Join(f.work, "core-requests", request+".json"), encodeTest(x), 0600))
		return body
	}
	held := func() {
		t.Helper()
		if now, e := f.Jobs().Get(run.ID); e != nil || now.Exec != "started" || now.Waiting != "paused" {
			t.Fatal("the later pause was undone", now, e)
		}
	}
	on := keep("late-on", "jobs/"+run.ID+"/resume", 1, false)
	keep("hold-task", "tasks/"+id+"/pause", 2, true)
	f.api.ask(t, 200, "jobs/"+run.ID+"/resume", on, nil)
	held()
	var said struct {
		Paused    []string `json:"paused"`
		Overruled bool     `json:"overruled"`
	}
	resume := keep("late-resume", "tasks/"+id+"/resume", 3, false)
	keep("hold", "jobs/"+run.ID+"/pause", 4, true)
	f.api.ask(t, 200, "tasks/"+id+"/resume", resume, &said)
	held()
	if said.Overruled {
		t.Fatal("the task itself was not resumed")
	}
	pause := keep("late-pause", "tasks/"+id+"/pause", 5, false)
	f.api.ask(t, 200, "jobs/"+run.ID+"/resume", obj{"request_id": "on"}, nil)
	f.api.ask(t, 200, "tasks/"+id+"/pause", pause, &said)
	if len(said.Paused) != 0 || said.Overruled {
		t.Fatal("the later resume was undone", said)
	}
	until(t, "the run", func() bool { now, e := f.Jobs().Get(run.ID); return e == nil && now.Terminal() })
	f.api.ask(t, 200, "tasks/"+id+"/resume", obj{"request_id": "again"}, nil)
	v = f.settled(t, id)
	runs := 0
	for _, j := range v.Jobs {
		if j.Kind == "run" {
			runs++
		}
	}
	if v.State.State != "completed" || runs != 1 {
		t.Fatal(runs, string(encodeTest(v)))
	}
}

// A turn that a request sent itself gets the same grace as that of a task.
func TestCoreEndsRequest(t *testing.T) {
	t.Parallel()
	for exec, slow := range map[string]int{"exited": 2500, "unverified": 8000} {
		t.Run(exec, func(t *testing.T) {
			t.Parallel()
			f := taskSetup(t)
			f.share(t)
			var script map[string]any
			require(t, json.Unmarshal(data(t, "../../examples/p04-agents/capability/model_pass.json"), &script))
			script["turns"].([]any)[0].(obj)["fault"] = obj{"slow_ms": slow}
			require(t, os.WriteFile(f.script, encodeTest(script), 0600))
			x := f.input("ability", "")
			columns := obj{"key": x.Fields.Key, "account": x.Fields.Account, "text": x.Fields.Text, "label": x.Fields.Label, "relations": x.Fields.Relations}
			body := encodeTest(obj{"request_id": "ability", "body": obj{"study": x.Study, "base_run": x.Base, "fields": columns, "by": x.By, "proposal": f.proposal(t, "capability-preview").ID, "sample": string(data(t, "../../examples/p04-agents/capability/records.csv"))}})
			q, e := http.NewRequest("POST", f.api.URL+"/v1/channels/local/capability", bytes.NewReader(body))
			require(t, e)
			q.Header.Set("Authorization", "Bearer "+f.api.Token)
			q.Header.Set("Content-Type", "application/json")
			answered := make(chan struct{})
			go func() {
				defer close(answered)
				if r, e := http.DefaultClient.Do(q); e == nil {
					r.Body.Close()
				}
			}()
			turns := func() (out []*jobs.Job) {
				list, e := f.Jobs().Jobs("")
				require(t, e)
				for _, j := range list {
					if j.Kind == "model_turn" {
						out = append(out, j)
					}
				}
				return out
			}
			until(t, "the send", func() bool {
				x := turns()
				return len(x) == 1 && (x[0].Exec == "intent" || x[0].Exec == "started")
			})
			time.Sleep(onItsWay)
			var core serve.Core
			f.api.ask(t, 200, "core", nil, &core)
			require(t, syscall.Kill(core.PID, syscall.SIGTERM))
			ended(t, f.api)
			<-answered
			d := detached{f.bin, f.runs, f.work}
			f.api = d.attach(t)
			next := d.record(t)
			t.Cleanup(func() { syscall.Kill(next.PID, syscall.SIGTERM); ended(t, f.api) })
			// A second turn may have been registered, but was not sent.
			for _, j := range turns() {
				if first := strings.HasSuffix(j.RequestID, "-turn-1"); first && j.Exec != exec || !first && !j.NeverRan() {
					t.Fatal(string(encodeTest(j)))
				}
			}
		})
	}
}
