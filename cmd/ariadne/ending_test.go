package main

import (
	"encoding/json"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
)

// A core that ends lets the turn on its way finish within a few seconds and
// starts no other. The next core leaves the task alone until the researcher
// resumes it, and a turn that was cut off is never sent again.
func TestCoreEnds(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		slow    int
		exec    string
		resumed string
	}{"finishes": {2500, "exited", ""}, "cut": {60000, "unverified", "unverified"}} {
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
