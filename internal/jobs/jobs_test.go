package jobs

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func setup(t *testing.T) *Store {
	r, e := os.OpenRoot(t.TempDir())
	must(t, e)
	t.Cleanup(func() { r.Close() })
	return &Store{Root: r}
}
func TestTail(t *testing.T) {
	s := setup(t)
	must(t, s.Emit("one", "", "", nil))
	cur := Cursor{}
	es, e := s.Read(&cur)
	must(t, e)
	if len(es) != 1 {
		t.Fatal(es)
	}
	f, e := s.Root.OpenFile("events.jsonl", os.O_APPEND|os.O_WRONLY, 0600)
	must(t, e)
	_, e = f.Write(bytes.Repeat([]byte{'a'}, 10000))
	must(t, e)
	must(t, f.Close())
	old := cur
	es, e = s.Read(&cur)
	must(t, e)
	if cur != old || len(es) != 0 {
		t.Fatal(cur)
	}
	must(t, s.Emit("two", "", "", nil))
	es, e = s.Read(&cur)
	must(t, e)
	if len(es) != 2 || es[0].Type != "log_repaired" || es[1].Seq != 3 {
		t.Fatal(es)
	}
	srv := httptest.NewServer(s.Handler(func([]Event) error { return nil }))
	defer srv.Close()
	res, e := srv.Client().Get(srv.URL + "/v1/events/stream?after=2")
	must(t, e)
	defer res.Body.Close()
	must(t, s.Emit("between", "", "", nil))
	sc := bufio.NewScanner(res.Body)
	for _, want := range []string{"id: 3", "id: 4"} {
		for sc.Scan() && !strings.HasPrefix(sc.Text(), "id:") {
		}
		if sc.Text() != want {
			t.Fatal(sc.Text())
		}
	}
	r, e := srv.Client().Get(srv.URL + "/v1/events?after=1")
	must(t, e)
	defer r.Body.Close()
	var out struct{ Events []Event }
	must(t, json.NewDecoder(r.Body).Decode(&out))
	if len(out.Events) != 3 || out.Events[0].Seq != 2 {
		t.Fatal(out)
	}
}
func TestBindings(t *testing.T) {
	s := setup(t)
	for _, kind := range []string{"model_turn", "tool_call", "assist", "yuki"} {
		b := Binding{RequestID: kind, Kind: kind, OriginStep: kind, TaskID: "task", StepKey: kind, Executor: "fake", Args: json.RawMessage(`{"test":true}`)}
		switch kind {
		case "model_turn":
			b.ContextID, b.ContextSHA256 = "egress", sum(nil)
		case "tool_call":
			b.Parent, b.Tool, b.ArgumentsSHA256, b.CallID = ID("model_turn"), "describe_run", sum(nil), "call"
		case "assist":
			b.CopySHA256, b.InstructionSHA256 = sum(nil), sum(nil)
		case "yuki":
			b.Yuki = &YukiBinding{Origin: "fake", Operation: "message", Entry: "binding", PayloadHash: sum(nil)}
		}
		j, e := s.Dispatch(b)
		must(t, e)
		same, e := s.Dispatch(b)
		must(t, e)
		if j.ID != same.ID {
			t.Fatal("duplicate")
		}
		other := b
		other.Executor = "different"
		if _, e = s.Dispatch(other); !errors.Is(e, ErrConflict) {
			t.Fatal(e)
		}
		other.RequestID += "2"
		if kind != "tool_call" {
			other.TaskID = "handoff"
		}
		other.StepKey += "2"
		if _, e = s.Dispatch(other); e == nil {
			t.Fatal("origin reused")
		}
		must(t, s.Lost(j.ID))
		other.RequestID += "b"
		other.StepKey += "b"
		if _, e = s.Dispatch(other); e == nil {
			t.Fatal("unverified reused")
		}
		if e = s.Resolve(j.ID, Resolution{Outcome: "succeeded"}); e == nil {
			t.Fatal("no evidence")
		}
		must(t, s.Resolve(j.ID, Resolution{Outcome: "failed", AcceptRisk: true, Reason: "test"}))
		must(t, s.Settle(j.ID, "u", 7))
		must(t, s.Settle(j.ID, "u", 7))
		j, e = s.Get(j.ID)
		must(t, e)
		if j.Cost != 7 || j.CostState != "settled" {
			t.Fatal(j)
		}
		other.RequestID += "c"
		other.StepKey += "c"
		if _, e = s.Dispatch(other); e != nil {
			t.Fatal(e)
		}
	}
}
func TestWaitingAndReplay(t *testing.T) {
	s := setup(t)
	b := Binding{Kind: "model_turn", RequestID: "one", TaskID: "t", StepKey: "1", OriginStep: "o", Executor: "fake", ContextID: "egress", ContextSHA256: sum(nil)}
	s.Reserve = func(*Job) error { return ErrBudget }
	j, e := s.Dispatch(b)
	must(t, e)
	if j.Waiting != "budget_confirm" {
		t.Fatal(j)
	}
	must(t, s.Root.WriteFile("jobs/"+j.ID+"/job.json", []byte("{}"), 0600))
	must(t, s.Recover())
	must(t, s.Recover())
	got, e := s.Get(j.ID)
	must(t, e)
	if got.Waiting != "budget_confirm" || got.Exec != "registered" {
		t.Fatal(got)
	}
	s.Reserve = nil
	j, e = s.ContinueExternal(j.ID, func(j *Job) error { return nil })
	must(t, e)
	if j.Exec != "intent" {
		t.Fatal(j)
	}
	must(t, s.Accept(j.ID, "provider"))
	must(t, s.FinishExternal(j.ID, Receipt{Outcome: "succeeded"}))
	j, e = s.Get(j.ID)
	must(t, e)
	if j.CostState != "unknown" {
		t.Fatal(j)
	}
	must(t, s.Settle(j.ID, "late", 4))

}
func TestRepeat(t *testing.T) {
	s := setup(t)
	b := Binding{Kind: "run", TaskID: "demo", Executor: "fake", RequestID: "first", OriginStep: "origin", StepKey: "first"}
	conditions := Conditions{Deterministic: true, Inputs: "inputs", Scripts: "scripts", Environment: "probes", Random: "fixed", Command: "clean"}
	b.Conditions = &conditions
	j, e := s.Dispatch(b)
	must(t, e)
	must(t, s.change(j.ID, func(j *Job) error { return s.finish(j, &Receipt{JobID: j.ID, Run: "first-run", Outcome: "succeeded"}) }))
	next := b
	next.RequestID = "next"
	next.StepKey = "next"
	dup, e := s.Dispatch(next)
	if !errors.Is(e, ErrDuplicate) || dup.ID != j.ID {
		t.Fatal(dup, e)
	}
	next.ReuseFrom = j.ID
	// Successful reuse requires the real dispatcher probe (TestDispatcherDuplicate).
	if _, e = s.Dispatch(next); !errors.Is(e, ErrUnverified) {
		t.Fatal(e)
	}
	next.RequestID = "new"
	next.StepKey = "new"
	next.ReuseFrom = ""
	next.Rerun = true
	fresh, e := s.Dispatch(next)
	must(t, e)
	if fresh.Exec != "intent" || fresh.Receipt != nil {
		t.Fatal(fresh)
	}
	for i := range 6 {
		alt := conditions
		switch i {
		case 0:
			alt.Deterministic = false
		case 1:
			alt.Random += "2"
		case 2:
			alt.Environment += "2"
		case 3:
			alt.Scripts += "2"
		case 4:
			alt.Inputs += "2"
		case 5:
			alt.Command += "2"
		}
		changed := b
		changed.Conditions = &alt
		changed.RequestID = fmt.Sprint("changed", i)
		changed.StepKey = changed.RequestID
		changed.OriginStep = changed.RequestID
		changed.ReuseFrom = j.ID
		if _, err := s.Dispatch(changed); !errors.Is(err, ErrUnverified) {
			t.Fatal(err)
		}
		if _, err := s.Duplicate(changed); !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
		changed.ReuseFrom = ""
		newJob, e := s.Dispatch(changed)
		must(t, e)
		if newJob.Exec != "intent" {
			t.Fatal(newJob)
		}
	}
}
func TestPendingAndRecovery(t *testing.T) {
	s := setup(t)
	b := Binding{Kind: "model_turn", RequestID: "model", TaskID: "task", StepKey: "turn", OriginStep: "turn", ContextID: "egress", ContextSHA256: sum(nil), Executor: "fake"}
	j, e := s.Dispatch(b)
	must(t, e)
	must(t, s.Accept(j.ID, "provider-id"))
	must(t, s.Recover())
	j, e = s.Get(j.ID)
	must(t, e)
	if j.Exec != "unverified" {
		t.Fatal(j)
	}
	n := int64(7)
	must(t, s.Resolve(j.ID, Resolution{Outcome: "succeeded", Usage: &n, ProviderID: "provider-id", ConfirmUsage: true}))
	tool := Binding{Kind: "tool_call", Parent: j.ID, RequestID: "call", TaskID: b.TaskID, StepKey: "tool", OriginStep: "plan", Tool: "request_run", ArgumentsSHA256: sum(nil), CallID: "call-id", Executor: "fake"}
	count := 0
	s.Reserve = func(*Job) error { count++; return nil }
	blocked, e := s.BlockRun(tool, []string{"grant", "authorization"})
	must(t, e)
	if blocked.Outcome != "blocked" || count != 0 {
		t.Fatal(blocked, count)
	}
	if _, e = s.Root.Stat("pending/" + blocked.ID + ".json"); e != nil {
		t.Fatal(e)
	}
	next := Binding{Kind: "run", RequestID: "authorized", StepKey: "continue", Parent: blocked.ID, OriginStep: "plan", Continues: blocked.ID, TaskID: b.TaskID}
	wrong := next
	wrong.OriginStep = "changed"
	if _, e = s.Dispatch(wrong); e == nil {
		t.Fatal("lost origin")
	}
	_, e = s.Dispatch(next)
	must(t, e)
	if count != 1 {
		t.Fatal(count)
	}
	must(t, s.Recover())
	for _, state := range []string{"running", "not_found", "unknown", "ended"} {
		b.Kind = "yuki"
		b.Yuki = &YukiBinding{Origin: "fake", Operation: "message", Entry: "binding", PayloadHash: sum(nil)}
		b.RequestID = state
		b.StepKey = state
		b.OriginStep = state
		j, e = s.Dispatch(b)
		must(t, e)
		s.Query = func(*Job) (string, *Receipt, error) {
			if state == "ended" {
				return state, &Receipt{Outcome: "succeeded"}, nil
			}
			return state, nil, nil
		}
		must(t, s.Recover())
		got, e := s.Get(j.ID)
		must(t, e)
		if got.Exec != map[string]string{"running": "started", "not_found": "abandoned", "unknown": "unverified", "ended": "exited"}[state] {
			t.Fatal(got)
		}
		if state == "running" {
			must(t, s.FinishExternal(j.ID, Receipt{Outcome: "succeeded"}))
		}
	}
}

type appendOnFlush struct {
	http.ResponseWriter
	once   sync.Once
	append func()
}

func (w *appendOnFlush) Flush() { w.once.Do(w.append); w.ResponseWriter.(http.Flusher).Flush() }
func TestReconnectWindow(t *testing.T) {
	s := setup(t)
	must(t, s.Locked(func() error { return s.Emit("backlog", "", "", nil) }))
	injected := make(chan error, 1)
	handler := s.Handler(func([]Event) error { return nil })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(&appendOnFlush{ResponseWriter: w, append: func() {
			injected <- s.Locked(func() error { return s.Emit("between", "", "", nil) })
		}}, r)
	}))
	defer srv.Close()
	client := srv.Client()
	client.Timeout = 5 * time.Second
	response, e := client.Get(srv.URL + "/v1/events/stream?after=0")
	must(t, e)
	defer response.Body.Close()
	must(t, <-injected)
	scan := bufio.NewScanner(response.Body)
	for _, id := range []string{"id: 1", "id: 2"} {
		for scan.Scan() && !strings.HasPrefix(scan.Text(), "id:") {
		}
		if scan.Text() != id {
			t.Fatal(scan.Text())
		}
	}
	cursor := Cursor{}
	_, e = s.Read(&cursor)
	must(t, e)
	last := cursor
	f, e := s.Root.OpenFile("events.jsonl", os.O_APPEND|os.O_WRONLY, 0600)
	must(t, e)
	_, e = f.WriteString("{\"seq\":4}\n")
	must(t, e)
	must(t, f.Close())
	if _, e = s.Read(&cursor); !errors.Is(e, ErrUnverified) || cursor != last {
		t.Fatal(e, cursor)
	}
}
func TestStopCompletionAndLateUsage(t *testing.T) {
	s := setup(t)
	b := Binding{Kind: "assist", Executor: "fake", OriginStep: "a", TaskID: "task", StepKey: "a", RequestID: "a", CopySHA256: sum([]byte("copy")), InstructionSHA256: sum([]byte("instruction"))}
	j, e := s.Dispatch(b)
	must(t, e)
	must(t, s.Accept(j.ID, "first"))
	must(t, s.Control(j.ID, "stop"))
	must(t, s.FinishExternal(j.ID, Receipt{Outcome: "succeeded"}))
	j, e = s.Get(j.ID)
	must(t, e)
	if j.Note == "" || j.Outcome != "succeeded" {
		t.Fatal(j)
	}
	calls := 0
	s.Charge = func(*Job, string, int64) error { calls++; return nil }
	must(t, s.Settle(j.ID, "usage", 6))
	must(t, s.Settle(j.ID, "usage", 6))
	if calls != 1 || !errors.Is(s.Settle(j.ID, "usage", 7), ErrConflict) {
		t.Fatal(calls)
	}
	b.Kind = "yuki"
	b.StepKey = "b"
	b.RequestID = "b"
	b.OriginStep = "b"
	b.Yuki = &YukiBinding{Origin: "fake", Entry: "entry", Operation: "message", AgentTarget: raw("worker"), PayloadHash: sum(nil)}
	lost, e := s.Dispatch(b)
	must(t, e)
	must(t, s.Lost(lost.ID))
	if e = s.Resolve(lost.ID, Resolution{Outcome: "abandoned", Artifact: "success"}); !errors.Is(e, ErrUnverified) {
		t.Fatal(e)
	}
	s.Query = func(j *Job) (string, *Receipt, error) {
		if j.ID != lost.ID {
			t.Fatal(j.ID)
		}
		return "not_found", nil, nil
	}
	must(t, s.Resolve(lost.ID, Resolution{Outcome: "abandoned", NotFound: true}))
	got, e := s.Get(lost.ID)
	must(t, e)
	if got.Exec != "abandoned" || got.CostState != "settled" {
		t.Fatal(got)
	}
}

func TestResolutionProof(t *testing.T) {
	s := setup(t)
	j, e := s.Dispatch(Binding{Kind: "model_turn", TaskID: "task", RequestID: "model", StepKey: "turn", OriginStep: "origin", ContextID: "egress", ContextSHA256: sum(nil)})
	must(t, e)
	must(t, s.Accept(j.ID, "real-request"))
	must(t, s.Lost(j.ID))
	n := int64(4)
	if e = s.Resolve(j.ID, Resolution{Outcome: "succeeded", ProviderID: "other", Usage: &n}); !errors.Is(e, ErrUnverified) {
		t.Fatal("accepted unrelated usage", e)
	}
	n = -1
	if e = s.Resolve(j.ID, Resolution{Outcome: "succeeded", ProviderID: "real-request", Usage: &n}); e == nil {
		t.Fatal("negative usage")
	}
	got, e := s.Get(j.ID)
	must(t, e)
	if got.Exec != "unverified" {
		t.Fatal("released origin on rejected resolution")
	}
}
func TestExternalObservation(t *testing.T) {
	s := setup(t)
	b := Binding{Kind: "yuki", TaskID: "task", RequestID: "uuid", StepKey: "call", OriginStep: "request", Yuki: &YukiBinding{Origin: "fake", Operation: "message", PayloadHash: sum(nil)}}
	j, e := s.Dispatch(b)
	must(t, e)
	s.Query = func(*Job) (string, *Receipt, error) { return "", nil, errors.New("offline") }
	must(t, s.Observe(j.ID, 60*time.Second))
	got, e := s.Get(j.ID)
	must(t, e)
	if got.Exec != "intent" {
		t.Fatal("lost before deadline", got)
	}
	must(t, s.Observe(j.ID, 61*time.Second))
	got, e = s.Get(j.ID)
	must(t, e)
	if got.Exec != "unverified" || got.CostState != "unknown" {
		t.Fatal(got)
	}
}

func TestExternalLease(t *testing.T) {
	s := setup(t)
	b := Binding{Kind: "model_turn", RequestID: "model", TaskID: "task", OriginStep: "model", StepKey: "model", Executor: "fake", ContextID: "egress", ContextSHA256: sum(nil)}
	sends := 0
	run := func(j *Job) error {
		sends++
		if err := s.Accept(j.ID, "receipt"); err != nil {
			return err
		}
		// A second core must not infer response loss from the lack of a receipt.
		peer := &Store{Root: s.Root}
		if err := peer.Recover(); err != nil {
			return err
		}
		old, err := peer.Dispatch(b)
		if err != nil || old.Exec != "started" {
			return fmt.Errorf("concurrent retry %v %v", old, err)
		}
		return s.FinishExternal(j.ID, Receipt{Outcome: "succeeded"})
	}
	for range 2 {
		got, e := s.ExecuteExternal(b, run)
		must(t, e)
		if got.Outcome != "succeeded" || sends != 1 {
			t.Fatal(got, sends)
		}
	}
}

func TestParentStep(t *testing.T) {
	s := setup(t)
	tool := Binding{Kind: "tool_call", TaskID: "research", RequestID: "orphan", StepKey: "tool", OriginStep: "idea", Executor: "fake", Tool: "note", ArgumentsSHA256: sum(nil), CallID: "call"}
	if _, e := s.Dispatch(tool); !errors.Is(e, ErrConflict) {
		t.Error("orphaned tool", e)
	}
	model := Binding{Kind: "model_turn", TaskID: "research", RequestID: "ask", StepKey: "turn", OriginStep: "question", Executor: "fake", ContextID: "context", ContextSHA256: sum(nil)}
	j, e := s.Dispatch(model)
	must(t, e)
	must(t, s.Accept(j.ID, "provider"))
	must(t, s.FinishExternal(j.ID, Receipt{Outcome: "succeeded"}))
	tool.Parent = j.ID
	tool.RequestID = "answer"
	_, e = s.Dispatch(tool)
	must(t, e)
	tool.RequestID = "repeat"
	tool.OriginStep = "other-origin"
	if _, e = s.Dispatch(tool); !errors.Is(e, ErrConflict) {
		t.Fatal("duplicate step", e)
	}
}
