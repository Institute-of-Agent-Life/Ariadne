package serve

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

func TestEngine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &agent.Runner{}
		e := newEngine(r)
		var calls, now, most atomic.Int32
		hold := make(chan struct{})
		e.advance = func(ctx context.Context, task string) (agent.State, error) {
			calls.Add(1)
			most.Store(max(most.Load(), now.Add(1)))
			defer now.Add(-1)
			switch task {
			case "bad":
				return agent.State{}, &os.PathError{Op: "open", Path: "/secret/place", Err: errors.New("x")}
			case "stuck":
				<-ctx.Done()
				return agent.State{State: "unverified"}, nil
			}
			<-hold
			return agent.State{State: "waiting"}, nil
		}
		if got := e.state("task").State; got != "idle" {
			t.Fatal(got)
		}
		for range 5 {
			e.drive("task")
		}
		synctest.Wait()
		if calls.Load() != 1 || e.state("task").State != "running" {
			t.Fatal(calls.Load(), e.state("task"))
		}
		hold <- struct{}{}
		synctest.Wait()
		// What came in meanwhile is looked at once more, not five times.
		if calls.Load() != 2 {
			t.Fatal(calls.Load())
		}
		hold <- struct{}{}
		synctest.Wait()
		if calls.Load() != 2 || most.Load() != 1 || e.state("task").State != "waiting" {
			t.Fatal(calls.Load(), most.Load(), e.state("task"))
		}
		e.drive("bad")
		synctest.Wait()
		if st := e.state("bad"); st.State != "error" || st.Detail != "無法讀取或保存工作紀錄" {
			t.Fatal(st)
		}
		if r.Halt() {
			t.Fatal("halted while the core runs")
		}
		e.drive("stuck")
		synctest.Wait()
		start := time.Now()
		e.close(5 * time.Second)
		if took := time.Since(start); took != 5*time.Second || !r.Halt() || e.state("stuck").State != "unverified" {
			t.Fatal(took, e.state("stuck"))
		}
		e.drive("late")
		if e.state("late").State == "running" {
			t.Fatal("started while the core was ending")
		}
	})
}

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		pattern string
		path    []string
		id      string
		ok      bool
	}{
		{"tasks/*/stop", []string{"tasks", "a-1", "stop"}, "a-1", true},
		{"tasks/*/stop", []string{"tasks", "a-1"}, "", false},
		{"tasks/*", []string{"tasks", "../x"}, "../x", false},
		{"tasks/*", []string{"tasks", ".."}, "..", false},
		{"tasks/*", []string{"tasks", "a/b"}, "a/b", false},
		{"budget/confirm", []string{"budget", "confirm"}, "", true},
	} {
		if id, ok := match(c.pattern, c.path); ok != c.ok || ok && id != c.id {
			t.Error(c, id, ok)
		}
	}
	for _, x := range routes {
		if x.method != "GET" && x.method != "POST" || x.run == nil {
			t.Error(x)
		}
	}
}

// A failed request can be sent again, and an answered one is never repeated.
func TestOnce(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	d := &desk{s: &jobs.Store{Root: root}, work: root, turns: map[string]*sync.Mutex{}}
	n := 0
	run := func(e error) func() (any, error) {
		return func() (any, error) { n++; return map[string]int{"n": n}, e }
	}
	if _, e = d.once("one", "POST /x", []byte("a"), run(policy.ErrDenied)); !errors.Is(e, policy.ErrDenied) || n != 1 {
		t.Fatal(e, n)
	}
	for _, body := range []string{"b", "a "} {
		if _, e = d.once("one", "POST /x", []byte(body), run(nil)); !errors.Is(e, jobs.ErrConflict) || n != 1 {
			t.Fatal(e, n)
		}
	}
	for range 2 {
		if v, e := d.once("one", "POST /x", []byte("a"), run(nil)); e != nil || n != 2 || string(encoded(v)) != `{"n":2}` {
			t.Fatal(string(encoded(v)), e, n)
		}
	}
	if _, e = d.once("one", "POST /y", []byte("a"), run(nil)); !errors.Is(e, jobs.ErrConflict) {
		t.Fatal(e)
	}
	if _, e = d.once("../one", "POST /x", nil, run(nil)); e == nil || n != 2 {
		t.Fatal(e, n)
	}
}

func encoded(v any) []byte { b, _ := json.Marshal(v); return b }
