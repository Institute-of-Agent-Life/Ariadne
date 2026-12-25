package main

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
)

// killedAt starts a core that stops at a stage, sends it a request, and kills it
// there.
func (f *jobFixture) killedAt(t *testing.T, stage, route string, body any) {
	t.Helper()
	c := f.command("serve")
	in, e := c.StdinPipe()
	require(t, e)
	defer in.Close()
	out, e := c.StdoutPipe()
	require(t, e)
	ready := filepath.Join(t.TempDir(), "ready")
	c.Env = append(c.Environ(), "TEST_PAUSE="+stage, "TEST_READY="+ready)
	require(t, c.Start())
	var a apiClient
	require(t, json.NewDecoder(out).Decode(&a))
	sent := make(chan int, 1)
	go func() {
		code, _ := a.call(route, body, nil)
		sent <- code
	}()
	until(t, stage, func() bool {
		b, e := os.ReadFile(ready)
		if e != nil || string(b) != strconv.Itoa(c.Process.Pid) {
			return false
		}
		state, _ := exec.Command("ps", "-o", "stat=", "-p", string(b)).Output()
		return strings.HasPrefix(strings.TrimSpace(string(state)), "T")
	})
	killCore(t, c)
	if code := <-sent; code != 0 {
		t.Fatal(stage, "answered", code)
	}
}

// quit ends a core, so that another one can have the workspace.
func quit(t *testing.T, a apiClient) {
	t.Helper()
	var core serve.Core
	a.ask(t, 200, "core", nil, &core)
	require(t, syscall.Kill(core.PID, syscall.SIGTERM))
	ended(t, a)
}

// The window adopts through the old entry and through the one with a preview. The
// core is killed at each step, an unrelated writer goes first, and the window sends
// the same again twice at once. That makes one decision with one result, and it
// says what the researcher had seen when they first pressed the button.
func TestDecideAfterKill(t *testing.T) {
	t.Parallel()
	f := jobSetup(t, nil)
	p := f.record(t)
	a := f.authorize(t, p)
	r, e := f.Run(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "formal", RequestedBy: "tester"})
	require(t, e)
	instrument(t, f)
	log := func() record.Log {
		all, e := record.All(f.Workspace())
		require(t, e)
		return all
	}
	study := obj{"id": "t01", "synthetic": true}
	f.view(t, "view", f.base)
	views := int64(1)
	for _, stage := range []string{"http-indexed", "decision-intent", "decision-output", "decision-recorded", "decision-indexed"} {
		for _, entry := range []string{record.EntryLegacy, record.EntryDecision} {
			name := stage + "-" + entry
			route, body := "adoptions", obj{"request_id": name, "proposal": p.ID, "run": r.Run, "by": "tester"}
			before := len(log())
			if entry == record.EntryDecision {
				route = "decisions"
				body = obj{"request_id": name, "study": study, "kind": "adopt_exception", "by": "tester", "reason": "合成理由", "evidence": []any{}, "exception": obj{"proposal": p.ID, "run": r.Run}}
				api := f.serve(t)
				var shown decision.Preview
				api.ask(t, 200, "decisions/preview", body, &shown)
				body["preview_sha256"] = strings.Repeat("0", 64)
				api.refused(t, 409, "preview_stale", route, body)
				body["preview_sha256"] = shown.SHA256
				quit(t, api)
			}
			f.killedAt(t, stage, route, body)
			// Work of another kind comes to the lock first and finishes the decision.
			f.view(t, name, r.Run)
			f.proposal(t, "unrelated-"+name)
			api := f.serve(t)
			other := maps.Clone(body)
			other["by"] = "somebody"
			var got [2]json.RawMessage
			done, differs := make(chan int, 2), make(chan int, 1)
			require(t, f.Jobs().Locked(func() error {
				for i := range got {
					go func() {
						code, _ := api.call(route, body, &got[i])
						done <- code
					}()
				}
				go func() {
					code, _ := api.call(route, other, nil)
					differs <- code
				}()
				time.Sleep(200 * time.Millisecond) // they come while somebody else has the lock
				return nil
			}))
			if x, y, z := <-done, <-done, <-differs; x != 200 || y != 200 || z != 409 || string(got[0]) != string(got[1]) {
				t.Fatal(name, x, y, z, string(got[0]), string(got[1]))
			}
			seen := views
			if stage == "http-indexed" {
				seen++ // nothing was decided yet, so what was looked at since counts too
			}
			x := log().Find(record.ID(name))
			if len(log()) != before+1 || x == nil || x.Entry != entry || x.DecidedBy != "tester" || x.Seen.Events != seen {
				t.Fatalf("%s %d %+v", name, len(log())-before, x)
			}
			views++
			list, e := f.Adoptions()
			require(t, e)
			if len(list) != 1 || list[0].ID != x.Output("adoption").ID {
				t.Fatal(name, list)
			}
			indexes := func() int {
				n := 0
				for _, dir := range []string{"http-requests/adoption", "http-requests/decision"} {
					files, _ := os.ReadDir(filepath.Join(f.work, dir))
					n += len(slices.DeleteFunc(files, func(x os.DirEntry) bool { return !strings.HasSuffix(x.Name(), ".json") }))
				}
				return n
			}
			before = indexes()
			// The same id with other content, and at the other entry.
			api.refused(t, 409, "conflict", route, other)
			if entry == record.EntryLegacy {
				api.refused(t, 409, "conflict", "decisions", obj{"request_id": name, "study": study, "kind": "adopt_exception", "by": "tester", "reason": x.Reason, "evidence": []any{}, "exception": obj{"proposal": p.ID, "run": r.Run}, "preview_sha256": strings.Repeat("0", 64)})
			} else {
				api.refused(t, 409, "conflict", "adoptions", obj{"request_id": name, "proposal": p.ID, "run": r.Run, "by": "tester"})
			}
			if indexes() != before {
				t.Fatal(name, "another request was kept")
			}
			back := obj{"request_id": "back-" + name, "study": study, "kind": "withdraw", "by": "tester", "reason": "合成", "evidence": []any{}, "withdraw": obj{"target_decision": x.ID, "from_point": nil}}
			var shown decision.Preview
			api.ask(t, 200, "decisions/preview", back, &shown)
			back["preview_sha256"] = shown.SHA256
			api.ask(t, 200, "decisions", back, nil)
			quit(t, api)
		}
	}
}
