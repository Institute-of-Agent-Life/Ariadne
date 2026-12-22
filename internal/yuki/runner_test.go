package yuki

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/yuki/yukitest"
)

// clocked replaces the clock. Each pause moves it, up to a number of pauses.
func (l *lab) clocked(pauses int) {
	clock := time.Now()
	l.now = func() time.Time { return clock }
	l.Pause = func(_ context.Context, d time.Duration) error {
		if pauses--; pauses < 0 {
			return errPaused
		}
		clock = clock.Add(d)
		return nil
	}
}
func paused(t *testing.T, e error) {
	t.Helper()
	if !errors.Is(e, errPaused) {
		t.Fatal("not paused", e)
	}
}

func TestResend(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "summary")
	var ids []string
	for range 10 {
		j, e := l.Delegate(t.Context(), l.request)
		must(t, e)
		ids = append(ids, j.ID)
	}
	if n := svc.Count("POST", "/"); n != 1 || len(slices.Compact(ids)) != 1 {
		t.Fatal(n, ids)
	}
	before := svc.Count("", "/")
	first := l.request
	for name, edit := range map[string]func(){
		"text":    func() { l.say("另一段文字") },
		"work":    func() { l.request.Work = "existing" },
		"version": func() { l.request.InputVersion = "v2" },
		"grant":   func() { l.request.GrantIDs = []string{"other"} },
	} {
		l.request = first
		edit()
		if _, e := l.Delegate(t.Context(), l.request); !errors.Is(e, jobs.ErrConflict) {
			t.Error("the request id was reused for another", name, e)
		}
	}
	for name, edit := range map[string]func(*Channel){"instance": func(c *Channel) { c.InstanceID = "instance-2" }, "device": func(c *Channel) { c.DeviceID = "device-2" }} {
		ch := l.channel
		edit(&ch)
		if _, e := l.reopen(ch).Delegate(t.Context(), first); !errors.Is(e, jobs.ErrConflict) {
			t.Error("the request id moved to another", name, e)
		}
	}
	if svc.Count("", "/") != before {
		t.Error("a conflicting request reached the service")
	}
}

func TestTwoProcesses(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "summary")
	svc.View = func(string) yukitest.View { return yukitest.View{Turn: "running"} }
	var wg sync.WaitGroup
	out := make([]string, 3)
	for i := range out {
		cmd := childCommand(l, "none")
		wg.Go(func() {
			b, e := cmd.CombinedOutput()
			if out[i] = string(bytes.TrimSpace(b)); e != nil {
				t.Error(e, out[i])
			}
		})
	}
	wg.Wait()
	list, repeats := svc.Accepted()
	if len(list) != 1 || repeats != 0 || svc.Count("POST", "/") != 1 || len(slices.Compact(out)) != 1 {
		t.Fatal(len(list), repeats, out)
	}
	if j := l.job(); j.Exec != "started" || j.ID != out[0] {
		t.Fatal(j.Exec, out)
	}
}

// The process dies before the submission, while the answer is on its way,
// before the acceptance is recorded and after it.
func TestRestart(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"submit", "answer", "submitted", "accepted"} {
		for _, way := range []string{"recover", "follow"} {
			t.Run(point+"-"+way, func(t *testing.T) {
				t.Parallel()
				l, svc := serving(t, "summary")
				cmd := childCommand(l, point)
				started := make(chan struct{})
				if point == "answer" {
					svc.Taken = func(w http.ResponseWriter) bool {
						<-started
						cmd.Process.Kill()
						yukitest.Drop(w)
						return true
					}
				}
				must(t, cmd.Start())
				close(started)
				if cmd.Wait() == nil {
					t.Fatal("the child survived")
				}
				want := map[string]string{"submit": "intent", "answer": "intent", "submitted": "intent", "accepted": "started"}[point]
				if j := l.job(); j.Exec != want {
					t.Fatal(j.Exec)
				}
				next := l.reopen(l.channel)
				if way == "recover" {
					must(t, next.Store.Recover())
				} else {
					_, e := next.Follow(t.Context(), jobs.ID(l.request.ID))
					must(t, e)
				}
				j := l.job()
				posts := svc.Count("POST", "/")
				if point == "submit" {
					if j.Exec != "abandoned" || posts != 0 || j.CostState != "settled" {
						t.Fatal(j.Exec, posts, j.CostState)
					}
				} else if j.Exec != "exited" || j.Receipt.Reason != "reply_without_work" || posts != 1 || j.CostState != "unknown" {
					t.Fatal(j.Exec, posts, j.CostState)
				}
				if way == "follow" && point != "submit" && j.Accepted != RequestID(j.ID) {
					t.Error("acceptance not recorded", j.Accepted)
				}
				again, e := next.Delegate(t.Context(), l.request)
				must(t, e)
				if again.ID != j.ID || svc.Count("POST", "/") != posts {
					t.Error("a restart sent it again")
				}
				l.sound()
			})
		}
	}
}

// A second reader may not close a job whose submission is still on its way.
func TestFollowDuringSubmission(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "summary")
	arrived, proceed := make(chan struct{}), make(chan struct{})
	svc.Handle = func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
		if r.Method == "POST" {
			close(arrived)
			<-proceed
		}
		return false
	}
	done := make(chan error, 1)
	go func() { _, e := l.Delegate(context.Background(), l.request); done <- e }()
	<-arrived
	next := l.reopen(l.channel)
	next.clocked(3)
	_, e := next.Follow(t.Context(), jobs.ID(l.request.ID))
	during := l.job().Exec
	close(proceed)
	must(t, <-done)
	paused(t, e)
	if during != "intent" || l.job().Exec != "exited" || svc.Count("POST", "/") != 1 {
		t.Fatal(during, l.job().Exec, svc.Count("POST", "/"))
	}
}

// The submission lost its answer. Only the original request is read, and the
// step stays closed to every other job.
func TestLostAnswer(t *testing.T) {
	t.Parallel()
	for _, silent := range []time.Duration{30 * time.Second, 5 * time.Minute} {
		l, svc := serving(t, "summary")
		var down atomic.Bool
		svc.Taken = func(w http.ResponseWriter) bool { down.Store(true); yukitest.Drop(w); return true }
		svc.Handle = func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
			if down.Load() {
				yukitest.Drop(w)
			}
			return down.Load()
		}
		clock := time.Now()
		start := clock
		l.now = func() time.Time { return clock }
		rounds := 0
		l.Pause = func(_ context.Context, d time.Duration) error {
			rounds++
			if clock = clock.Add(d); clock.Sub(start) >= silent {
				down.Store(false)
			}
			j := l.job()
			if j.Exec != "intent" {
				t.Error("decided within the first minute", j.Exec, clock.Sub(start))
			}
			b := jobs.Binding{Kind: "assist", RequestID: fmt.Sprint("assist-", rounds), TaskID: "task", StepKey: fmt.Sprint(rounds), OriginStep: l.request.OriginStep, Executor: j.Executor, GrantIDs: j.GrantIDs, PolicyVersion: 1, CopySHA256: "c", InstructionSHA256: "i"}
			if _, e := l.Store.ExecuteExternal(b, func(*jobs.Job) error { t.Error("the assistant took the step over"); return nil }); !errors.Is(e, jobs.ErrConflict) {
				t.Error("the step was open to the assistant", e)
			}
			return nil
		}
		j, e := l.Delegate(t.Context(), l.request)
		must(t, e)
		want := map[bool]string{true: "exited", false: "unverified"}[silent < time.Minute]
		if j.Exec != want || svc.Count("POST", "/") != 1 || j.CostState != "unknown" {
			t.Fatal(silent, j.Exec, svc.Count("POST", "/"), j.CostState)
		}
		if want == "unverified" && l.reasons() != "request_unreadable" {
			t.Error(l.reasons())
		}
		if want == "unverified" {
			down.Store(false)
			again := l.request
			again.ID, again.StepKey = "second", "second"
			if _, e = l.Delegate(t.Context(), again); !errors.Is(e, jobs.ErrConflict) || svc.Count("POST", "/") != 1 {
				t.Error("a second delegation of an unresolved step", e)
			}
		}
	}
}

// The service records a submission only after its connection broke. An early
// "not_found" does not close the job, a late one does.
func TestSlowSubmission(t *testing.T) {
	t.Parallel()
	for _, misses := range []int64{3, 1000} {
		l, svc := serving(t, "summary")
		var asked atomic.Int64
		svc.Taken = func(w http.ResponseWriter) bool { yukitest.Drop(w); return true }
		svc.Handle = func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
			if !strings.HasPrefix(r.URL.Path, "/client/v1/requests/") || asked.Add(1) > misses {
				return false
			}
			yukitest.Reply(w, 404, map[string]any{"error": "not_found"})
			return true
		}
		l.clocked(100)
		j, e := l.Delegate(t.Context(), l.request)
		must(t, e)
		if want := map[int64]string{3: "exited", 1000: "abandoned"}[misses]; j.Exec != want || svc.Count("POST", "/") != 1 {
			t.Error(misses, j.Exec, svc.Count("POST", "/"))
		}
	}
}

// Without a recorded end the job stays open, however long that takes.
func TestUnknownTurn(t *testing.T) {
	t.Parallel()
	for name, v := range map[string]yukitest.View{
		"unknown": {Turn: "unknown"},
		"sending": {Turn: "ended", Outcome: "reply", Disposition: "sending"},
		"open":    {Turn: "ended", Outcome: "reply", Disposition: "open"},
		"stopped": {Turn: "unknown", Works: []map[string]any{yukitest.Root("w1", "succeeded", 2, false)}},
	} {
		l, svc := serving(t, "summary")
		if name == "open" {
			// A supplement that nothing has adopted yet.
			l.request.Work = "existing"
		}
		svc.View = func(string) yukitest.View { return v }
		l.clocked(20)
		j, e := l.Delegate(t.Context(), l.request)
		paused(t, e)
		if j.Exec != "started" || l.state().Observation.Turn != v.Turn || svc.Count("GET", "/client/v1/requests/") != 21 {
			t.Error(name, j.Exec, l.state().Observation)
		}
	}
}

func TestClosedWithoutWork(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "summary")
	var v yukitest.View
	svc.View = func(string) yukitest.View { return v }
	for i, x := range []struct {
		view            yukitest.View
		outcome, reason string
	}{
		{yukitest.View{Turn: "ended", Outcome: "reply"}, "failed", "reply_without_work"},
		{yukitest.View{Turn: "ended", Outcome: "silent"}, "failed", "silent"},
		{yukitest.View{Turn: "ended", Outcome: "failed"}, "failed", "turn_failed"},
		{yukitest.View{Turn: "ended", Outcome: "silent", Disposition: "withdrawn"}, "stopped", "withdrawn"},
		{yukitest.View{Turn: "ended", Outcome: "reply", Works: []map[string]any{yukitest.Root("w1", "failed", 3, false), yukitest.Root("w2", "cancelled", 3, false)}}, "failed", "work_failed"},
	} {
		v = x.view
		n := string(rune('a' + i))
		l.request.ID, l.request.StepKey, l.request.OriginStep = n, n, n
		j, e := l.Delegate(t.Context(), l.request)
		must(t, e)
		if j.Outcome != x.outcome || j.Receipt.Reason != x.reason || j.Evidence["artifacts"] != "missing" {
			t.Error(j.Outcome, j.Receipt.Reason, x)
		}
	}
	v = yukitest.View{Turn: "ended", Outcome: "reply", Works: []map[string]any{yukitest.Root("w1", "dissolved", 3, false)}}
	l.request.ID, l.request.StepKey, l.request.OriginStep = "z", "z", "z"
	if j, e := l.Delegate(t.Context(), l.request); e != nil || j.Exec != "unverified" || l.reasons() != "work_state_unknown" {
		t.Error("guessed the meaning of an unknown state", e, j.Exec)
	}
}

// cancelling records cancel commands and answers them by a table.
type cancelling struct {
	mu    sync.Mutex
	works map[string]map[string]any
	codes map[string]string
	sent  []string
}

func (c *cancelling) attach(svc *yukitest.Service, adopted map[string]any) {
	svc.View = func(string) yukitest.View {
		c.mu.Lock()
		defer c.mu.Unlock()
		v := yukitest.View{Adopted: adopted}
		for _, id := range []string{"w1", "w2"} {
			if w := c.works[id]; w != nil {
				v.Works = append(v.Works, w, w)
			}
		}
		return v
	}
	svc.Handle = func(w http.ResponseWriter, r *http.Request, body []byte) bool {
		rest, ok := strings.CutPrefix(r.URL.Path, "/client/v1/works/")
		if !ok || strings.HasSuffix(rest, "/inputs") {
			return false
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		id, cancel := strings.CutSuffix(rest, "/cancel")
		if !cancel {
			yukitest.Reply(w, 200, c.works[id])
			return true
		}
		c.sent = append(c.sent, id+string(body))
		switch c.codes[id] {
		case "":
			c.works[id] = yukitest.Root(id, "cancelled", 9, false)
			yukitest.Reply(w, 200, map[string]any{})
		case "unavailable":
			yukitest.Reply(w, 503, map[string]any{})
		default:
			yukitest.Reply(w, 409, map[string]any{"error": c.codes[id]})
		}
		return true
	}
}

// A root that appears after the stop request is cancelled too, once, and the
// job ends only when every root has stopped.
func TestCancelLateRoot(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "summary")
	c := &cancelling{works: map[string]map[string]any{"w1": yukitest.Root("w1", "running", 1, true)}, codes: map[string]string{"w1": "unavailable", "w2": "unavailable"}}
	c.attach(svc, yukitest.Root("existing", "running", 4, true))
	pauses := 0
	l.Pause = func(context.Context, time.Duration) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		switch pauses++; pauses {
		case 1:
			if e := l.Store.Control(jobs.ID(l.request.ID), "stop"); e != nil {
				t.Error(e)
			}
		case 2:
			c.works["w2"] = yukitest.Root("w2", "running", 1, true)
		case 4:
			c.works["w1"] = yukitest.Root("w1", "cancelled", 2, false)
		case 5:
			return errPaused
		}
		return nil
	}
	j, e := l.Delegate(t.Context(), l.request)
	paused(t, e)
	if j.Exec != "started" || !j.StopRequested {
		t.Fatal("reported a stop that nobody confirmed", j.Exec)
	}
	if n := svc.Cancels(); len(n) != 2 || n["w1"] != 1 || n["w2"] != 1 {
		t.Fatal(n)
	}
	if o := l.state().Observation; len(o.Works) != 2 || o.Works[0].State != "cancelled" {
		t.Fatal(o.Works)
	}
	// The researcher repeats the call. Only the Work that still runs is asked.
	c.codes["w2"] = ""
	sent, e := l.Cancel(t.Context(), j.ID)
	must(t, e)
	if len(sent) != 1 || sent[0].WorkID != "w2" || sent[0].State != "accepted" || c.sent[1] != c.sent[2] {
		t.Fatal(sent, c.sent)
	}
	// The adopted Work still runs, so the job is not finished either.
	l.clocked(1)
	j, e = l.Follow(t.Context(), j.ID)
	paused(t, e)
	c.attach(svc, nil)
	l.clocked(1)
	j, e = l.Follow(t.Context(), j.ID)
	must(t, e)
	if j.Outcome != "stopped" || !slices.Equal(j.Receipt.Keys, []string{"w1@2", "w2@9"}) || svc.Cancels()["existing"] != 0 {
		t.Fatal(j.Outcome, j.Receipt, svc.Cancels())
	}
}

// A changed revision is reported and not retried. The next call uses it.
func TestVersionConflict(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "summary")
	c := &cancelling{works: map[string]map[string]any{"w1": yukitest.Root("w1", "running", 1, true)}, codes: map[string]string{"w1": "version_conflict"}}
	c.attach(svc, nil)
	l.clocked(0)
	j, e := l.Delegate(t.Context(), l.request)
	paused(t, e)
	for i := range 2 {
		sent, e := l.Cancel(t.Context(), j.ID)
		must(t, e)
		if len(sent) != 1 || sent[0].State != "version_conflict" || sent[0].Latest == nil || len(c.sent) != i+1 {
			t.Fatal(sent, c.sent)
		}
		c.works["w1"] = yukitest.Root("w1", "running", int(sent[0].Revision)+1, true)
		l.clocked(5)
		_, e = l.Follow(t.Context(), j.ID)
		paused(t, e)
		if len(c.sent) != i+1 {
			t.Fatal("retried by itself", c.sent)
		}
	}
	if c.sent[0] == c.sent[1] || !strings.Contains(c.sent[0], CancelID(j.ID, "w1", 1)) || !strings.Contains(c.sent[1], CancelID(j.ID, "w1", 2)) {
		t.Fatal(c.sent)
	}
	if j = l.job(); j.Exec != "started" || !j.StopRequested {
		t.Fatal(j.Exec)
	}
}

// A request whose binding differs stops everything, including the cancel.
func TestChangedRequest(t *testing.T) {
	t.Parallel()
	for _, x := range []struct {
		reason string
		edit   func(map[string]any)
	}{
		{"operation_mismatch", func(m map[string]any) { m["operation"] = "work_input" }},
		{"target_mismatch", func(m map[string]any) { m["target"] = "other" }},
		{"payload_mismatch", func(m map[string]any) { m["payload_hash"] = strings.Repeat("0", 64) }},
		{"agent_target_mismatch", func(m map[string]any) {
			m["agent_target"] = yukitest.Target{Device: "device-1", Client: "instance-2", Version: "v1"}
		}},
		{"agent_target_mismatch", func(m map[string]any) { m["agent_target"] = nil }},
	} {
		l, svc := serving(t, "summary")
		svc.View = func(string) yukitest.View {
			return yukitest.View{Works: []map[string]any{yukitest.Root("w1", "running", 1, true)}}
		}
		svc.Edit = x.edit
		l.fault = func(at string) {
			if at == "accepted" {
				must(t, l.Store.Control(jobs.ID(l.request.ID), "stop"))
			}
		}
		j, e := l.Delegate(t.Context(), l.request)
		if e != nil && !errors.Is(e, errPaused) {
			t.Fatal(e)
		}
		if j.Exec != "unverified" || l.reasons() != x.reason || svc.Count("POST", "/") != 1 {
			t.Error(x.reason, j.Exec, l.reasons(), svc.Cancels())
		}
	}
}

func changedMe(field string) func(http.ResponseWriter, *http.Request, []byte) bool {
	return func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
		if r.URL.Path != "/client/v1/me" {
			return false
		}
		me := map[string]any{"person_id": "person-1", "request_person_id": "requester-1", "binding_id": "synthetic-entry", "conversation_id": "chat-1"}
		me[field] = "someone-else"
		yukitest.Reply(w, 200, me)
		return true
	}
}

// The same entry with another service, identity or instance is refused before
// anything is sent or written.
func TestChangedEntry(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"person_id", "request_person_id", "conversation_id", "binding_id", "instance", "origin"} {
		l, svc := serving(t, "summary")
		other := yukitest.Serve(t, synthetic, "synthetic-entry")
		r := l
		switch field {
		case "instance":
			ch := l.channel
			ch.InstanceID = "instance-2"
			r = l.reopen(ch)
		case "origin":
			ch := l.channel
			ch.Origin = other.URL
			r = l.reopen(ch)
		default:
			svc.Handle = changedMe(field)
		}
		_, e := r.Delegate(t.Context(), l.request)
		if !errors.Is(e, policy.ErrDenied) && !errors.Is(e, jobs.ErrUnverified) || svc.Count("POST", "/")+other.Count("POST", "/") != 0 {
			t.Error(field, e)
		}
		if _, e = l.Store.Get(jobs.ID(l.request.ID)); e == nil {
			t.Error("registered a job for", field)
		}
		if _, e = l.Store.Root.Stat("egress"); e == nil {
			t.Error("staged content for", field)
		}
	}
	// The entry may be bound to someone else while a request is running.
	for field, reason := range map[string]string{"request_person_id": "person_mismatch", "conversation_id": "conversation_mismatch", "binding_id": "response_invalid"} {
		l, svc := serving(t, "summary")
		reads := 0
		svc.View = func(string) yukitest.View {
			if reads++; reads == 2 {
				svc.Handle = changedMe(field)
			}
			return yukitest.View{Turn: "running", Works: []map[string]any{{"work_id": "w1", "state": "running", "revision": 1, "reason": nil, "active": true}}}
		}
		l.clocked(10)
		j, e := l.Delegate(t.Context(), l.request)
		must(t, e)
		if j.Exec != "unverified" || l.reasons() != reason || reads != 2 || len(svc.Cancels()) != 0 {
			t.Error("rebound", field, j.Exec, l.reasons(), reads)
		}
	}
	// After a restart the identity is read again before the request is.
	for field, reason := range map[string]string{"request_person_id": "person_mismatch", "conversation_id": "conversation_mismatch", "binding_id": "response_invalid"} {
		l, svc := serving(t, "summary")
		svc.View = func(string) yukitest.View { return yukitest.View{Turn: "running"} }
		l.clocked(0)
		j, e := l.Delegate(t.Context(), l.request)
		paused(t, e)
		svc.Handle = changedMe(field)
		reads := svc.Count("GET", "/client/v1/requests/")
		j, e = l.reopen(l.channel).Follow(t.Context(), j.ID)
		must(t, e)
		if j.Exec != "unverified" || l.reasons() != reason || svc.Count("GET", "/client/v1/requests/") != reads {
			t.Error(field, j.Exec, l.reasons())
		}
	}
}

func TestRevoked(t *testing.T) {
	t.Parallel()
	t.Run("before", func(t *testing.T) {
		l, svc := serving(t, "summary")
		l.revoke()
		if _, e := l.Delegate(t.Context(), l.request); !errors.Is(e, policy.ErrDenied) || svc.Count("", "/") != 0 {
			t.Fatal(e, svc.Count("", "/"))
		}
	})
	t.Run("registered", func(t *testing.T) {
		l, svc := serving(t, "summary")
		reads := 0
		l.Store.Fault = func(at string) error {
			if at == "external-delivered" {
				reads = svc.Count("", "/")
				l.Store.Fault = nil
				l.revoke()
			}
			return nil
		}
		j, e := l.Delegate(t.Context(), l.request)
		if !errors.Is(e, policy.ErrDenied) || svc.Count("", "/") != reads || j.Exec != "abandoned" || j.CostState != "settled" || l.reasons() != "not_sent" {
			t.Fatal(e, svc.Count("", "/"), reads, j.Exec, j.CostState, l.reasons())
		}
	})
	t.Run("accepted", func(t *testing.T) {
		l, svc := serving(t, "summary")
		c := &cancelling{works: map[string]map[string]any{"w1": yukitest.Root("w1", "running", 1, true)}, codes: map[string]string{}}
		c.attach(svc, nil)
		l.fault = func(at string) {
			if at == "accepted" {
				l.revoke()
			}
		}
		l.clocked(3)
		j, e := l.Delegate(t.Context(), l.request)
		must(t, e)
		// The accepted request is still followed to its end. Its stop is the
		// only command that the service receives.
		if j.Exec != "exited" || j.Outcome != "stopped" || j.CostState != "unknown" || svc.Count("POST", "/client/v1/messages") != 1 || svc.Cancels()["w1"] != 1 {
			t.Fatal(j.Exec, j.Outcome, j.CostState, svc.Cancels())
		}
		must(t, l.Store.Settle(j.ID, j.Accepted, 2))
		if j = l.job(); j.CostState != "settled" || j.Cost != 2 {
			t.Fatal(j.CostState, j.Cost)
		}
		before := svc.Count("", "/")
		l.request.ID, l.request.StepKey, l.request.OriginStep = "next", "next", "next"
		if _, e = l.Delegate(t.Context(), l.request); !errors.Is(e, policy.ErrDenied) || svc.Count("", "/") != before {
			t.Fatal(e)
		}
	})
}

// Nothing that identifies a record leaves in any request of a summary channel.
func TestSummaryBodies(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "summary")
	keys, texts := originals(t)
	stats, e := l.Catalog.Publish(l.Store, "base-numbers", l.request.Access, egress.Report{Run: archive.run, Units: []string{"01-2025-03"}, Rules: []string{"text"}})
	must(t, e)
	safe := l.request.References[0]
	send := func(name string, refs ...egress.Reference) error {
		l.request.ID, l.request.StepKey, l.request.OriginStep, l.request.References = name, name, name, refs
		_, e := l.Delegate(t.Context(), l.request)
		return e
	}
	must(t, send("numbers", safe, egress.Reference{Kind: "published", ID: stats.ID}))
	for name, text := range map[string]string{"sentence": "請看 " + texts[0], "part": string([]rune(texts[0])[1:10]), "key": "核對 " + keys[2], "secret": "Bearer synthetic-other"} {
		l.say(text)
		if e := send(name, l.request.References...); !errors.Is(e, egress.ErrRestricted) {
			t.Error("not refused", name, e)
		}
	}
	bodies := strings.Join(svc.Bodies(), "\n")
	if svc.Count("POST", "/") != 1 || !strings.Contains(bodies, "-0.345329896") {
		t.Fatal(svc.Count("POST", "/"), bodies)
	}
	for _, list := range [][]string{keys, texts} {
		for _, x := range list {
			if strings.Contains(bodies, x) {
				t.Fatal("an original left the machine", x)
			}
		}
	}
	t.Logf("%d requests searched for %d keys and %d texts", len(svc.Bodies()), len(keys), len(texts))
	l.sound()
}

// The service may repeat an original in a reason. It is not stored.
func TestReturnedOriginal(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "summary")
	_, texts := originals(t)
	w := yukitest.Root("w1", "failed", 2, false)
	w["reason"] = "見 " + texts[0]
	svc.View = func(string) yukitest.View { return yukitest.View{Works: []map[string]any{w}} }
	_, e := l.Delegate(t.Context(), l.request)
	must(t, e)
	journal, e := l.Store.Root.ReadFile("events.jsonl")
	must(t, e)
	if got := l.state().Observation.Works[0].Reason; got != "已隱藏" || bytes.Contains(journal, []byte(texts[0])) {
		t.Fatal(got)
	}
}

// An unpriced delegation waits for the researcher and is then sent once.
func TestConfirmedCost(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "summary")
	must(t, budget.Publish(l.Store, budget.Config{}, true, 1))
	j, e := l.Delegate(t.Context(), l.request)
	must(t, e)
	if j.Waiting != "budget_confirm" || svc.Count("POST", "/") != 0 {
		t.Fatal(j.Waiting)
	}
	must(t, budget.Confirm(l.Store, j.ID, 8, true))
	svc.Handle = changedMe("person_id")
	if _, e = l.Continue(t.Context(), j.ID); !errors.Is(e, policy.ErrDenied) || svc.Count("POST", "/") != 0 {
		t.Fatal("continued under another identity", e)
	}
	svc.Handle = nil
	j, e = l.Continue(t.Context(), j.ID)
	must(t, e)
	status, e := budget.Status(l.Store, "t01", "yuki")
	must(t, e)
	if j.Exec != "exited" || svc.Count("POST", "/") != 1 || j.CostState != "unknown" || status.Unknown != 8 {
		t.Fatal(j.Exec, j.CostState, status)
	}
}

// A paused risk needs its review first. Nothing is sent without it.
func TestUnreviewedRisk(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "summary")
	p := l.policy
	p.Risks = []string{"yuki_delegate"}
	must(t, policy.Publish(l.Store, p, true, 1))
	j, e := l.Delegate(t.Context(), l.request)
	must(t, e)
	if j.Waiting != "paused" {
		t.Fatal(j.Exec, j.Waiting)
	}
	if _, e = l.Resume(t.Context(), j.ID, policy.Checks{}, true, "核對"); e == nil || svc.Count("POST", "/") != 0 {
		t.Fatal("resumed without a review", e)
	}
}

// Each way in which the execution receipt can fail has its own reason, and
// none of them leaves the job reproduced.
func TestExecutionReceipt(t *testing.T) {
	t.Parallel()
	content := "合成產物\n"
	l, svc := serving(t, "summary")
	var edit func(map[string]any)
	code := 200
	svc.View = func(string) yukitest.View {
		return yukitest.View{Adopted: yukitest.Root("existing", "succeeded", 2, false)}
	}
	svc.Handle = func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
		switch r.URL.Path {
		case "/client/v1/works/existing":
			v := yukitest.Root("existing", "succeeded", 2, false)
			v["artifact"] = map[string]any{"id": "report-1", "sha256": digest([]byte(content))}
			yukitest.Reply(w, 200, v)
		case "/client/v1/works/existing/steps":
			yukitest.Reply(w, 200, map[string]any{"steps": []any{map[string]any{}, map[string]any{"operation_id": "op-1"}}})
		case "/agents/v1/operations/op-1":
			v := map[string]any{"operation_id": "op-1", "device_id": "device-1", "instance_id": "instance-1", "input_version": "v1"}
			edit(v)
			yukitest.Reply(w, code, v)
		case "/client/v1/artifacts/report-1":
			yukitest.Reply(w, 200, map[string]any{"content": content})
		default:
			return false
		}
		return true
	}
	l.request.Work = "existing"
	for i, x := range []struct {
		reason string
		code   int
		edit   func(map[string]any)
	}{
		{"", 200, func(map[string]any) {}},
		{"operation_forbidden", 403, func(map[string]any) {}},
		{"operation_missing", 404, func(map[string]any) {}},
		{"operation_incomplete", 200, func(m map[string]any) { delete(m, "device_id") }},
		{"operation_incomplete", 200, func(m map[string]any) { m["input_version"] = 1 }},
		{"operation_id_mismatch", 200, func(m map[string]any) { m["operation_id"] = "op-2" }},
		{"device_mismatch", 200, func(m map[string]any) { m["device_id"] = "device-2" }},
		{"instance_mismatch", 200, func(m map[string]any) { m["instance_id"] = "instance-2" }},
		{"input_version_mismatch", 200, func(m map[string]any) { m["input_version"] = "v2" }},
	} {
		code, edit = x.code, x.edit
		n := fmt.Sprint("receipt-", i)
		l.request.ID, l.request.StepKey, l.request.OriginStep = n, n, n
		j, e := l.Delegate(t.Context(), l.request)
		must(t, e)
		if x.reason == "" {
			if j.Outcome != "succeeded" || j.CostState != "unknown" {
				t.Error("complete evidence refused", j.Exec, l.reasons())
			}
			continue
		}
		if j.Exec != "unverified" || j.Evidence["execution"] != "missing" || l.reasons() != x.reason || l.state().Observation.Execution != "missing" {
			t.Error(x.reason, j.Exec, j.Evidence["execution"], l.reasons())
		}
	}
}
