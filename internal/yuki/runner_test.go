package yuki

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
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
	svc.Count("POST", "/") // its lock orders the line above before the requests of another process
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
				svc.Count("POST", "/") // its lock orders the lines above before the request of the child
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
				if point != "submit" && (j.Accepted != RequestID(j.ID) || j.Evidence["execution"] != "missing") {
					t.Error("acceptance not recorded, or an execution claimed", j.Accepted, j.Evidence)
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

// What was sent before its record named the kind of study is followed to its end.
func TestEarlierRecord(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "summary")
	if childCommand(l, "accepted").Run() == nil {
		t.Fatal("the child survived")
	}
	id := egressID(jobs.ID(l.request.ID))
	for _, name := range []string{"egress/" + id + ".json", "egress/requests/" + id + ".json"} {
		raw, e := l.Store.Root.ReadFile(name)
		must(t, e)
		old := bytes.Replace(raw, []byte(`"synthetic":true,`), nil, 1)
		if bytes.Equal(old, raw) {
			t.Fatal(name, string(raw))
		}
		must(t, l.Store.Root.WriteFile(name, old, 0600))
	}
	next := l.reopen(l.channel)
	_, e := next.Follow(t.Context(), jobs.ID(l.request.ID))
	must(t, e)
	if j := l.job(); j.Exec != "exited" || svc.Count("POST", "/") != 1 {
		t.Fatal(j.Exec, svc.Count("POST", "/"))
	}
	// The latest policy is asked with the terms of the record.
	svc.Handle = func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
		page := strings.HasSuffix(r.URL.Path, "/events")
		if page {
			yukitest.Reply(w, 200, map[string]any{"events": []any{}})
		}
		return page
	}
	_, e = next.Hints(t.Context(), jobs.ID(l.request.ID))
	must(t, e)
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
	// The researcher decides again. Only the Work that still runs is asked.
	c.codes["w2"] = ""
	sent, e := l.Cancel(t.Context(), j.ID, "again")
	must(t, e)
	if len(sent) != 1 || sent[0].WorkID != "w2" || sent[0].State != "accepted" || c.sent[1] == c.sent[2] {
		t.Fatal(sent, c.sent)
	}
	// The adopted Work still runs, so the job is not finished either.
	l.clocked(1)
	j, e = l.Follow(t.Context(), j.ID)
	paused(t, e)
	c.attach(svc, yukitest.Root("existing", "succeeded", 5, false))
	l.clocked(1)
	j, e = l.Follow(t.Context(), j.ID)
	must(t, e)
	if j.Outcome != "stopped" || !slices.Equal(j.Receipt.Keys, []string{"w1@2", "w2@9", "existing@5"}) || svc.Cancels()["existing"] != 0 {
		t.Fatal(j.Outcome, j.Receipt, svc.Cancels())
	}
}

// Each decision is one command with an answer of its own. A reader that was held
// up since an earlier decision adds none.
func TestCommandOfEachDecision(t *testing.T) {
	t.Parallel()
	for name, code := range map[string]string{"unconfirmed": "unavailable", "accepted": ""} {
		l, svc := serving(t, "summary")
		c := &cancelling{works: map[string]map[string]any{"w1": yukitest.Root("w1", "running", 1, true)}, codes: map[string]string{"w1": "unavailable"}}
		c.attach(svc, nil)
		l.clocked(0)
		j, e := l.Delegate(t.Context(), l.request)
		paused(t, e)
		seen := l.state().Observation
		if sent, e := l.Cancel(t.Context(), j.ID, "enough"); e != nil || len(sent) != 1 || sent[0].State != "unconfirmed" {
			t.Fatal(name, e, sent)
		}
		late, came, release := l.reopen(l.channel), make(chan struct{}), make(chan struct{})
		late.fault = func(at string) {
			if at == "cancel" {
				close(came)
				<-release
			}
		}
		done := make(chan error, 1)
		go func() { _, e := late.stop(t.Context(), l.job(), *seen); done <- e }()
		<-came
		c.codes["w1"] = code
		if sent, e := l.Cancel(t.Context(), j.ID, "really"); e != nil || len(sent) != 1 || sent[0].State != name {
			t.Fatal(name, e, sent)
		}
		close(release)
		must(t, <-done)
		for _, request := range []string{"enough", "really"} {
			for _, x := range []*lab{l, l.reopen(l.channel)} {
				if sent, e := x.Cancel(t.Context(), j.ID, request); e != nil && !errors.Is(e, jobs.ErrConflict) || len(sent) != 0 {
					t.Error(name, "sent again", e, sent)
				}
			}
		}
		got := l.state().Cancels
		if len(c.sent) != 2 || c.sent[0] == c.sent[1] || len(got) != 2 || got[0].RequestID == got[1].RequestID ||
			got[0].Decision != "enough" || got[0].State != "unconfirmed" || got[1].Decision != "really" || got[1].State != name {
			t.Error(name, c.sent, got)
		}
	}
}

// A reading that loses a known Work, moves it back or contradicts itself does
// not show that everything stopped.
func TestBrokenHistory(t *testing.T) {
	t.Parallel()
	running := []map[string]any{yukitest.Root("w1", "running", 2, true), yukitest.Root("w2", "running", 2, true)}
	done := yukitest.Root("w1", "cancelled", 3, false)
	for name, x := range map[string]struct {
		works  []map[string]any
		reason string
	}{
		"missing":       {[]map[string]any{done}, "works_changed"},
		"moved back":    {[]map[string]any{done, yukitest.Root("w2", "cancelled", 1, false)}, "works_changed"},
		"same revision": {[]map[string]any{done, yukitest.Root("w2", "cancelled", 2, false)}, "works_changed"},
		"two answers":   {[]map[string]any{done, yukitest.Root("w2", "cancelled", 3, false), yukitest.Root("w2", "cancelled", 3, true)}, "response_invalid"},
	} {
		l, svc := serving(t, "summary")
		works := running
		svc.View = func(string) yukitest.View {
			return yukitest.View{Turn: "ended", Outcome: "reply", Works: works}
		}
		l.clocked(0)
		j, e := l.Delegate(t.Context(), l.request)
		paused(t, e)
		works = x.works
		must(t, l.Store.Control(j.ID, "stop"))
		j, e = l.Follow(t.Context(), j.ID)
		must(t, e)
		if j.Exec != "unverified" || l.reasons() != x.reason || len(l.state().Observation.Works) != 2 || len(svc.Cancels()) != 0 {
			t.Error(name, j.Exec, l.reasons(), svc.Cancels())
		}
		again := l.request
		again.ID, again.StepKey = "second", "second"
		if _, e = l.Delegate(t.Context(), again); !errors.Is(e, jobs.ErrConflict) {
			t.Error(name, "opened the step", e)
		}
	}
}

// A Work that existed before belongs to nobody's request, however the service
// words it later.
func TestAdoptedWork(t *testing.T) {
	t.Parallel()
	root := func(id string, revision int) map[string]any { return yukitest.Root(id, "running", revision, true) }
	for name, x := range map[string]struct {
		first, next yukitest.View
		reason      string
	}{
		"adopted to root":  {yukitest.View{Adopted: root("existing", 1)}, yukitest.View{Works: []map[string]any{root("existing", 1)}}, "works_changed"},
		"newer root":       {yukitest.View{Adopted: root("existing", 1)}, yukitest.View{Works: []map[string]any{root("existing", 2)}}, "works_changed"},
		"root to adopted":  {yukitest.View{Works: []map[string]any{root("w1", 1)}}, yukitest.View{Adopted: root("w1", 2)}, "works_changed"},
		"adopted is gone":  {yukitest.View{Adopted: root("existing", 1)}, yukitest.View{Turn: "ended", Outcome: "reply"}, "works_changed"},
		"both":             {yukitest.View{Adopted: root("existing", 1)}, yukitest.View{Turn: "ended", Outcome: "reply", Works: []map[string]any{yukitest.Root("existing", "cancelled", 1, false)}, Adopted: root("existing", 1)}, "response_invalid"},
		"both at first":    {yukitest.View{Turn: "running"}, yukitest.View{Works: []map[string]any{root("existing", 1)}, Adopted: root("existing", 1)}, "response_invalid"},
		"another root":     {yukitest.View{Works: []map[string]any{root("w1", 1)}}, yukitest.View{Works: []map[string]any{root("w1", 1), root("w2", 1)}}, ""},
		"adopted moves on": {yukitest.View{Adopted: root("existing", 1)}, yukitest.View{Adopted: root("existing", 2)}, ""},
	} {
		l, svc := serving(t, "summary")
		view := x.first
		svc.View = func(string) yukitest.View {
			if view.Turn == "" {
				view.Turn = "running"
			}
			return view
		}
		l.clocked(0)
		j, e := l.Delegate(t.Context(), l.request)
		paused(t, e)
		known := l.state().Observation
		view = x.next
		if x.reason == "" {
			_, e = l.Follow(t.Context(), j.ID)
			paused(t, e)
			if l.job().Exec != "started" || l.reasons() != "" || reflect.DeepEqual(known, l.state().Observation) {
				t.Error(name, l.job().Exec, l.reasons())
			}
			continue
		}
		must(t, l.Store.Control(j.ID, "stop"))
		j, e = l.Follow(t.Context(), j.ID)
		must(t, e)
		now := l.state().Observation
		if j.Exec != "unverified" || l.reasons() != x.reason || len(svc.Cancels()) != 0 || !slices.Equal(now.Works, known.Works) || !reflect.DeepEqual(now.Adopted, known.Adopted) {
			t.Error(name, j.Exec, l.reasons(), svc.Cancels(), now)
		}
		again := l.request
		again.ID, again.StepKey = "second", "second"
		if _, e = l.Delegate(t.Context(), again); !errors.Is(e, jobs.ErrConflict) {
			t.Error(name, "opened the step", e)
		}
	}
}

// Two readers overtake each other between the reading and the store.
func TestOvertaken(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T) (*lab, *yukitest.Service, *jobs.Job) {
		l, svc := serving(t, "summary")
		svc.View = func(string) yukitest.View {
			return yukitest.View{Works: []map[string]any{yukitest.Root("w1", "running", 1, true)}, Turn: "running"}
		}
		l.clocked(0)
		j, e := l.Delegate(t.Context(), l.request)
		paused(t, e)
		return l, svc, j
	}
	t.Run("closed", func(t *testing.T) {
		l, svc, j := start(t)
		must(t, l.Store.Control(j.ID, "stop"))
		j = l.job()
		a := l.assess(t.Context(), j)
		// Meanwhile a second process finds that the binding differs.
		svc.Edit = func(m map[string]any) { m["payload_hash"] = strings.Repeat("0", 64) }
		_, e := l.reopen(l.channel).Follow(t.Context(), j.ID)
		must(t, e)
		must(t, l.apply(j, a, 0))
		sent, e := l.stop(t.Context(), j, a.seen)
		must(t, e)
		if len(sent) != 0 || len(svc.Cancels()) != 0 || l.job().Exec != "unverified" {
			t.Fatal(sent, svc.Cancels(), l.job().Exec)
		}
	})
	t.Run("newer", func(t *testing.T) {
		l, svc, j := start(t)
		must(t, l.Store.Control(j.ID, "stop"))
		a := l.assess(t.Context(), l.job())
		svc.View = func(string) yukitest.View {
			return yukitest.View{Turn: "running", Works: []map[string]any{yukitest.Root("w1", "running", 2, true), yukitest.Root("w2", "running", 1, true)}}
		}
		b := l.assess(t.Context(), l.job())
		must(t, l.apply(j, b, 0))
		must(t, l.apply(j, a, 0))
		if works := l.state().Observation.Works; len(works) != 2 || works[0].Revision != 2 || l.job().Exec != "started" {
			t.Fatal("an older reading replaced a newer one", works)
		}
		if sent, e := l.stop(t.Context(), j, a.seen); e != nil || len(sent) != 0 {
			t.Fatal("cancelled by an older reading", sent, e)
		}
	})
	// Two readings disagree about who created a Work. Whichever is stored first,
	// nothing may be cancelled.
	for _, revision := range []int{1, 2} {
		for _, first := range []string{"root", "adopted"} {
			t.Run(fmt.Sprint(first, " first, revision ", revision), func(t *testing.T) {
				l, svc := serving(t, "summary")
				svc.View = func(string) yukitest.View { return yukitest.View{Turn: "running"} }
				l.clocked(0)
				j, e := l.Delegate(t.Context(), l.request)
				paused(t, e)
				must(t, l.Store.Control(j.ID, "stop"))
				views := map[string]yukitest.View{
					"root":    {Turn: "running", Works: []map[string]any{yukitest.Root("existing", "running", 1, true)}},
					"adopted": {Turn: "running", Adopted: yukitest.Root("existing", "running", revision, true)},
				}
				read := map[string]answer{}
				for name, v := range views {
					svc.View = func(string) yukitest.View { return v }
					read[name] = l.assess(t.Context(), l.job())
				}
				second := map[string]string{"root": "adopted", "adopted": "root"}[first]
				must(t, l.apply(j, read[first], 0))
				must(t, l.apply(j, read[second], 0))
				sent, e := l.stop(t.Context(), j, read["root"].seen)
				if e != nil || len(sent) != 0 || len(svc.Cancels()) != 0 || l.job().Exec != "unverified" || l.reasons() != "works_changed" {
					t.Fatal(sent, svc.Cancels(), l.job().Exec, l.reasons(), e)
				}
				again := l.request
				again.ID, again.StepKey = "second", "second"
				if _, e = l.Delegate(t.Context(), again); !errors.Is(e, jobs.ErrConflict) {
					t.Error("opened the step", e)
				}
			})
		}
	}
	t.Run("own answers", func(t *testing.T) {
		l, svc, j := start(t)
		// Each answer names itself. None may be lost or handed over twice.
		reads := svc.Count("", "/")
		var wg sync.WaitGroup
		for i := range 20 {
			wg.Go(func() {
				seen := l.blank(j, fmt.Sprint("reader-", i))
				if e := l.apply(j, answer{state: "running", seen: seen}, 0); e != nil {
					t.Error(e)
				}
			})
		}
		wg.Wait()
		log, e := l.Store.Root.ReadFile("events.jsonl")
		must(t, e)
		for i := range 20 {
			if n := bytes.Count(log, fmt.Appendf(nil, `"reader-%d"`, i)); n != 1 {
				t.Error("reader", i, "recorded", n)
			}
		}
		if svc.Count("", "/") != reads {
			t.Error("an answer was replaced by another reading")
		}
	})
}

// A changed revision is reported and not retried. The next decision uses it.
func TestVersionConflict(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "summary")
	c := &cancelling{works: map[string]map[string]any{"w1": yukitest.Root("w1", "running", 1, true)}, codes: map[string]string{"w1": "version_conflict"}}
	c.attach(svc, nil)
	l.clocked(0)
	j, e := l.Delegate(t.Context(), l.request)
	paused(t, e)
	for i, request := range []string{"enough", "really"} {
		sent, e := l.Cancel(t.Context(), j.ID, request)
		must(t, e)
		if len(sent) != 1 || sent[0].State != "version_conflict" || sent[0].Latest == nil || len(c.sent) != i+1 {
			t.Fatal(sent, c.sent)
		}
		c.works["w1"] = yukitest.Root("w1", "running", int(sent[0].Revision)+1, true)
		l.clocked(5)
		_, e = l.Follow(t.Context(), j.ID)
		paused(t, e)
		// The same request comes again, here and in the next process.
		for _, x := range []*lab{l, l.reopen(l.channel)} {
			if sent, e = x.Cancel(t.Context(), j.ID, request); e != nil || len(sent) != 0 || len(c.sent) != i+1 {
				t.Fatal("retried without a new decision", e, sent, c.sent)
			}
		}
	}
	if c.sent[0] == c.sent[1] || !strings.Contains(c.sent[0], CancelID(j.ID, "w1", 1, "enough")) || !strings.Contains(c.sent[1], CancelID(j.ID, "w1", 2, "really")) {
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
	for field, reason := range map[string]string{"person_id": "identity_mismatch", "request_person_id": "person_mismatch", "conversation_id": "conversation_mismatch", "binding_id": "response_invalid"} {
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
	for field, reason := range map[string]string{"device": "identity_mismatch", "instance": "identity_mismatch", "person_id": "identity_mismatch", "request_person_id": "person_mismatch", "conversation_id": "conversation_mismatch", "binding_id": "response_invalid"} {
		l, svc := serving(t, "summary")
		svc.View = func(string) yukitest.View {
			return yukitest.View{Turn: "running", Works: []map[string]any{yukitest.Root("w1", "running", 1, true)}}
		}
		l.clocked(0)
		j, e := l.Delegate(t.Context(), l.request)
		paused(t, e)
		must(t, l.Store.Control(j.ID, "stop"))
		ch := l.channel
		switch field {
		case "device":
			ch.DeviceID = "device-2"
		case "instance":
			ch.InstanceID = "instance-2"
		default:
			svc.Handle = changedMe(field)
		}
		reads := svc.Count("GET", "/client/v1/requests/")
		j, e = l.reopen(ch).Follow(t.Context(), j.ID)
		must(t, e)
		if len(svc.Cancels()) != 0 {
			t.Error("cancelled under another identity", field)
		}
		if j.Exec != "unverified" || l.reasons() != reason || svc.Count("GET", "/client/v1/requests/") != reads {
			t.Error(field, j.Exec, l.reasons())
		}
	}
}

// holding refuses every contact after the first n questions. The result says
// what had reached the service when it first refused.
func (l *lab) holding(svc *yukitest.Service, n int) *int {
	at := -1
	l.Client.Ready = func() error {
		if n--; n >= 0 {
			return nil
		}
		if at < 0 {
			at = svc.Count("", "/")
		}
		return errMade
	}
	return &at
}

var errMade = errors.New("made by the test")

// Wherever a follower is held, it leaves the service alone and the job as it is.
// A stop goes out once the follower may go on, and only once.
func TestHeldFollower(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "summary")
	c := &cancelling{works: map[string]map[string]any{"w1": yukitest.Root("w1", "running", 1, true)}, codes: map[string]string{}}
	c.attach(svc, nil)
	l.clocked(0)
	j, e := l.Delegate(t.Context(), l.request)
	paused(t, e)
	must(t, l.Store.Stop("enough", "task", j.ID))
	inTheWay := false
	for n := 0; ; n++ {
		x := l.reopen(l.channel)
		x.clocked(9)
		at := x.holding(svc, n)
		j, e := x.Follow(t.Context(), j.ID)
		if *at < 0 {
			must(t, e)
			if n < 4 || j.Outcome != "stopped" {
				t.Fatal(n, j.Exec, j.Outcome)
			}
			break
		}
		must(t, x.Store.Recover())
		if j, _ = x.Store.Get(j.ID); !errors.Is(e, ErrHeld) || !errors.Is(e, errMade) || svc.Count("", "/") != *at || j.Exec != "started" {
			t.Fatal(n, e, svc.Count("", "/"), *at, j.Exec)
		}
		if made := x.state().Cancels; len(c.sent) == 0 && len(made) > 0 {
			if inTheWay = true; len(made) != 1 || made[0].State != "held" {
				t.Fatal(n, made)
			}
		}
	}
	if made := l.state().Cancels; !inTheWay || len(c.sent) != 1 || len(made) != 1 || made[0].State != "accepted" || svc.Count("POST", "/client/v1/messages") != 1 {
		t.Fatal(inTheWay, c.sent, made)
	}
}

// Work whose submission was held was never sent. Once it was sent, holding the
// follower does not close it.
func TestHeldSubmission(t *testing.T) {
	t.Parallel()
	kept, sent := 0, 0
	for n := 0; ; n++ {
		x, svc := serving(t, "summary")
		x.clocked(9)
		at := x.holding(svc, n)
		j, e := x.Delegate(t.Context(), x.request)
		posts := svc.Count("POST", "/client/v1/messages")
		if *at < 0 {
			if must(t, e); posts != 1 || j.Exec != "exited" {
				t.Fatal(n, posts, j.Exec)
			}
			break
		}
		if !errors.Is(e, ErrHeld) || svc.Count("", "/") != *at {
			t.Fatal(n, e, svc.Count("", "/"), *at)
		}
		if j, e = x.Store.Get(jobs.ID(x.request.ID)); errors.Is(e, os.ErrNotExist) && posts == 0 {
			continue
		}
		must(t, e)
		if posts == 0 {
			if kept++; !j.NeverRan() || j.CostState != "settled" || x.reasons() != "not_sent" {
				t.Fatal(n, j.Exec, j.CostState, x.reasons())
			}
			continue
		}
		if sent++; posts != 1 || j.Exec != "started" {
			t.Fatal(n, posts, j.Exec)
		}
	}
	if kept < 1 || sent < 2 {
		t.Fatal("not every moment was tried", kept, sent)
	}
}

// A stop counts at the last check before the submission, although the core that
// took the decision died before it asked the job.
func TestStoppedBeforeSubmission(t *testing.T) {
	t.Parallel()
	cut := errors.New("cut")
	for _, how := range []string{"stop_decided-synced", "stop_decided", "unreadable", "other"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			l, svc := serving(t, "summary")
			id := jobs.ID(l.request.ID)
			l.fault = func(at string) {
				if at != "submit" {
					return
				}
				l.fault = nil
				of, point := id, how
				if how == "unreadable" || how == "other" {
					of, point = jobs.ID("other"), "stop_decided"
				}
				s, e := openStore(l.dir)
				must(t, e)
				defer s.Root.Close()
				s.Fault = func(at string) error {
					if at == point {
						return cut
					}
					return nil
				}
				if e = s.Stop("enough", "task", of); !errors.Is(e, cut) {
					t.Error(e)
				}
				if how == "unreadable" {
					must(t, s.Root.Rename("tasks/task/stops/"+of+".json", "tasks/task/stops/"+id+".json"))
				}
			}
			j, e := l.Delegate(t.Context(), l.request)
			if how == "other" {
				if svc.Count("POST", "/client/v1/messages") != 1 {
					t.Fatal("not the same work", e)
				}
				return
			}
			if e == nil || svc.Count("POST", "/client/v1/messages") != 0 {
				t.Fatal("sent all the same", e)
			}
			if how == "unreadable" {
				return
			}
			if j.Exec != "abandoned" || !j.StopRequested || j.CostState != "settled" || l.reasons() != "not_sent" {
				t.Fatal(j.Exec, j.StopRequested, j.CostState, l.reasons())
			}
			again := l.reopen(l.channel)
			must(t, again.Store.Recover())
			if j, e = again.Delegate(t.Context(), l.request); e != nil || !j.NeverRan() || svc.Count("POST", "/client/v1/messages") != 0 {
				t.Fatal("sent later", e, j.Exec)
			}
			if said, e := again.Store.Stops("task", id); e != nil || !slices.Equal(said, []string{"enough"}) {
				t.Fatal(said, e)
			}
		})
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
	// The last moment before the submission starts, in its first or second check.
	for name, lower := range map[string]bool{"grant": false, "disclosure": true, "takeover": false} {
		t.Run("sending-"+name, func(t *testing.T) {
			l, svc := serving(t, "full")
			l.request.Access.Level = "full"
			l.fault = func(at string) {
				if at != "submit" {
					return
				}
				l.fault = nil
				if name == "takeover" {
					held := jobs.Takeover{Schema: "ariadne.takeover/v1", ID: jobs.TakeoverID("take"), RequestID: "take", TaskID: l.request.TaskID, Study: "t01", Synthetic: jobs.Synthetic, By: "r", Researcher: policy.Local()}
					must(t, l.Store.Locked(func() error { return l.Store.CreateLocked("takeovers/"+held.ID+".json", held) }))
					return
				}
				if !lower {
					l.revoke()
					return
				}
				p, e := policy.Current(l.Store, refs.Study{ID: "t01", Synthetic: true})
				must(t, e)
				p.Channels["yuki"] = policy.Channel{Fingerprint: l.request.Access.Recipient, Autonomy: "explore", Egress: "summary"}
				must(t, policy.Publish(l.Store, p, true, p.Version))
			}
			j, e := l.Delegate(t.Context(), l.request)
			if e == nil || svc.Count("POST", "/") != 0 || j.Exec != "abandoned" || j.CostState != "settled" {
				t.Fatal(e, svc.Count("POST", "/"), j.Exec, j.CostState)
			}
		})
	}
	t.Run("hints", func(t *testing.T) {
		l, svc := serving(t, "summary")
		j, e := l.Delegate(t.Context(), l.request)
		must(t, e)
		svc.Handle = changedMe("person_id")
		if _, e = l.Hints(t.Context(), j.ID); !errors.Is(e, policy.ErrDenied) {
			t.Error("hints under another identity", e)
		}
		events := svc.Count("GET", "/client/v1/conversations/")
		svc.Handle = func(_ http.ResponseWriter, r *http.Request, _ []byte) bool {
			if r.URL.Path == "/client/v1/me" {
				l.revoke()
			}
			return false
		}
		if got, e := l.Hints(t.Context(), j.ID); !errors.Is(e, policy.ErrDenied) || got != nil || svc.Count("GET", "/client/v1/conversations/") != events {
			t.Error("hints withdrawn during the identity check", got, e)
		}
		before := svc.Count("", "/")
		if _, e = l.Hints(t.Context(), j.ID); !errors.Is(e, policy.ErrDenied) || svc.Count("", "/") != before {
			t.Error("hints after the withdrawal", e)
		}
	})
	// The lock is free while the service answers. A withdrawal then comes after
	// the submission, which is followed to its end.
	t.Run("on the way", func(t *testing.T) {
		l, svc := serving(t, "summary")
		svc.Taken = func(http.ResponseWriter) bool { l.reopen(l.channel).revoke(); return false }
		j, e := l.Delegate(t.Context(), l.request)
		must(t, e)
		if j.Exec != "exited" || svc.Count("POST", "/") != 1 {
			t.Fatal(j.Exec, svc.Count("POST", "/"))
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
		pauses := 0
		l.Pause = func(context.Context, time.Duration) error {
			if pauses++; pauses == 3 {
				c.mu.Lock()
				defer c.mu.Unlock()
				c.works["w1"] = yukitest.Root("w1", "cancelled", 2, false) // by someone at the service
			}
			return nil
		}
		j, e := l.Delegate(t.Context(), l.request)
		must(t, e)
		// The accepted request is still followed to its end. Nobody decided to
		// cancel it at the service.
		if j.Exec != "exited" || j.Outcome != "stopped" || !j.StopRequested || j.CostState != "unknown" || svc.Count("POST", "/client/v1/messages") != 1 || len(svc.Cancels()) != 0 {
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

// Another process publishes a policy right when the submission is due. It is
// neither refused for that nor sent under the old policy.
func TestPublishedMeanwhile(t *testing.T) {
	t.Parallel()
	for name, x := range map[string]struct {
		edit  func(*policy.Policy)
		crash bool
		posts int
	}{
		"kept":        {func(*policy.Policy) {}, false, 1},
		"interrupted": {func(*policy.Policy) {}, true, 1},
		"withdrawn":   {func(p *policy.Policy) { p.Grants = nil }, false, 0},
		"lowered": {func(p *policy.Policy) {
			ch := p.Channels["yuki"]
			ch.Egress = "summary"
			p.Channels["yuki"] = ch
		}, false, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l, svc := serving(t, "full")
			l.request.Access.Level = "full"
			other := l.reopen(l.channel).Store
			pending, done, broken := make(chan struct{}), make(chan error, 1), errors.New("interrupted")
			other.Fault = func(at string) error {
				if at != "policy-pending" {
					return nil
				}
				close(pending)
				if x.crash {
					return broken
				}
				time.Sleep(200 * time.Millisecond)
				return nil
			}
			l.fault = func(at string) {
				if at != "submit" {
					return
				}
				l.fault = nil
				p, e := policy.Current(l.Store, refs.Study{ID: "t01", Synthetic: true})
				must(t, e)
				x.edit(&p)
				go func() { done <- policy.Publish(other, p, true, p.Version) }()
				<-pending
			}
			j, e := l.Delegate(t.Context(), l.request)
			if err := <-done; x.crash != errors.Is(err, broken) || !x.crash && err != nil {
				t.Fatal("publication", err)
			}
			if svc.Count("POST", "/") != x.posts || x.posts == 1 && (e != nil || j.Exec != "exited") || x.posts == 0 && (e == nil || j.Exec != "abandoned") {
				t.Fatal(e, j.Exec, svc.Count("POST", "/"))
			}
			if p, e := policy.Current(l.Store, refs.Study{ID: "t01", Synthetic: true}); e != nil || p.Version != 2 {
				t.Fatal(p.Version, e)
			}
		})
	}
}

// Two lines are harmless apart. The recipient reads them on one line, where
// they repeat two columns of a record.
func TestJoinedLines(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "summary")
	l.say("seq 1\nlabel 1")
	j, e := l.Delegate(t.Context(), l.request)
	if !errors.Is(e, egress.ErrRestricted) || svc.Count("POST", "/") != 0 || j.Exec != "abandoned" || j.CostState != "settled" {
		t.Fatal(e, svc.Count("POST", "/"), j)
	}
}

// An earlier attempt staged its text and stopped before there was a job. The
// text holds what is the token today.
func TestStagedToken(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "summary")
	l.say("see " + synthetic + " here")
	id := jobs.ID(l.request.ID)
	if _, e := l.Catalog.Stage(l.Store, egressID(id), l.request.Access, l.request.References); e != nil {
		t.Fatal(e)
	}
	holding := func() (names []string) {
		must(t, fs.WalkDir(l.Store.Root.FS(), ".", func(name string, d fs.DirEntry, e error) error {
			if e == nil && !d.IsDir() {
				if raw, err := l.Store.Root.ReadFile(name); err != nil || bytes.Contains(raw, []byte(synthetic)) {
					names = append(names, name)
				}
			}
			return e
		}))
		return names
	}
	before := holding()
	_, e := l.reopen(l.channel).Delegate(t.Context(), l.request)
	if now := holding(); !errors.Is(e, egress.ErrRestricted) || strings.Contains(e.Error(), synthetic) || svc.Count("POST", "/") != 0 || !slices.Equal(before, now) {
		t.Fatal(e, svc.Count("POST", "/"), before, now)
	}
	if _, e = l.Store.Get(id); e == nil {
		t.Fatal("a job for the refused text")
	}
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
	// The other fields of a request are checked like its text, and the token
	// is refused before anything is stored.
	files := func() (n int) {
		must(t, fs.WalkDir(l.Store.Root.FS(), ".", func(_ string, d fs.DirEntry, e error) error {
			if e == nil && !d.IsDir() {
				n++
			}
			return e
		}))
		return n
	}
	before, first := files(), l.request
	for name, edit := range map[string]func(){
		"version": func() { l.request.InputVersion = keys[2] },
		"part":    func() { l.request.InputVersion = "v1-" + keys[2] },
		"work":    func() { l.request.Work = keys[2] },
		"token":   func() { l.request.InputVersion = synthetic },
		"origin":  func() { l.request.OriginStep = synthetic },
	} {
		l.request = first
		l.request.ID, l.request.StepKey, l.request.OriginStep, l.request.References = name, name, name, []egress.Reference{safe}
		edit()
		if _, e := l.Delegate(t.Context(), l.request); !errors.Is(e, egress.ErrRestricted) || strings.Contains(e.Error(), synthetic) || files() != before {
			t.Error("not refused before it was stored:", name, e)
		}
	}
	// A reference resolves to its text only when the delivery is composed. Its
	// refusal leaves a receipt without the text.
	l.say("see " + synthetic + " here")
	copies := func() (n int) {
		must(t, fs.WalkDir(l.Store.Root.FS(), ".", func(name string, d fs.DirEntry, e error) error {
			if e == nil && !d.IsDir() {
				if raw, err := l.Store.Root.ReadFile(name); err != nil || bytes.Contains(raw, []byte(synthetic)) {
					n++
				}
			}
			return e
		}))
		return n
	}
	typed := copies()
	l.request.InputVersion = "v1"
	if e := send("resolved", l.request.References...); !errors.Is(e, egress.ErrRestricted) || strings.Contains(e.Error(), synthetic) || copies() != typed {
		t.Error("the token was stored with the delivery", copies(), typed, e)
	}
	if _, e := l.Store.Get(jobs.ID("resolved")); e == nil {
		t.Error("a job for a refused delivery")
	}
	for name, edit := range map[string]func(*Channel){"device": func(c *Channel) { c.DeviceID = synthetic }, "instance": func(c *Channel) { c.InstanceID = "a-" + synthetic }, "entry": func(c *Channel) { c.Entry = synthetic }} {
		ch := l.channel
		edit(&ch)
		if _, e := Open(ch); !errors.Is(e, ErrChannel) || strings.Contains(e.Error(), synthetic) {
			t.Error("opened with the token as", name, e)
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
}

// A grant for one study does not carry the content of another one.
func TestOtherStudy(t *testing.T) {
	t.Parallel()
	// The grant belongs to another study. The channel of t01 allows summaries.
	granted := func(id string, kind jobs.StudyKind) func(*lab) {
		return func(l *lab) {
			o := policy.Object{Study: id, Synthetic: kind}
			fp := l.request.Access.Recipient
			policy.Attach(l.Store, func(*jobs.Job) (policy.Object, error) { return o, nil })
			must(t, policy.Publish(l.Store, policy.Policy{Study: id, Synthetic: kind, Channels: l.policy.Channels, Grants: []policy.Grant{{ID: "delegate", Fingerprint: fp, Action: "yuki_delegate", Object: o, ExpiresAt: time.Now().Add(time.Hour)}}}, true, 0))
			p, e := policy.Current(l.Store, refs.Study{ID: "t01", Synthetic: true})
			must(t, e)
			p.Grants = nil
			must(t, policy.Publish(l.Store, p, true, p.Version))
		}
	}
	for name, edit := range map[string]func(*lab){
		"study":   granted("t02", jobs.Synthetic),
		"same id": granted("t01", jobs.Real),
		"channel": func(l *lab) { l.request.Access.Channel = "other" },
	} {
		l, svc := serving(t, "summary")
		edit(l)
		if _, e := l.Delegate(t.Context(), l.request); !errors.Is(e, policy.ErrDenied) || svc.Count("", "/") != 0 {
			t.Error(name, e, svc.Count("", "/"))
		}
		if _, e := l.Store.Root.Stat("egress"); e == nil {
			t.Error("staged content for", name)
		}
	}
}

// excerpt selects one comment and grants one reading of it until a moment.
func (l *lab) excerpt(t *testing.T, until time.Time) string {
	t.Helper()
	keys, _ := originals(t)
	run := lineage.Open(archive.runs + "/" + archive.run)
	rec, e := run.Record(keys[0])
	must(t, e)
	text := *rec.Text
	name := strings.Repeat("a", 32)
	id := "sel-" + digest([]byte(archive.run + "\n" + name))[:32]
	d := run.Declaration
	file, e := json.Marshal(map[string]any{"schema": "ariadne.selection/v1", "id": id, "request_id": name, "synthetic": d.Synthetic,
		"context": map[string]any{"study": d.Study.ID, "branch": d.Branch.ID, "run": archive.run},
		"items":   []any{map[string]any{"run": archive.run, "record": keys[0], "start": 0, "end": len([]rune(text)), "text": text, "record_sha256": digest([]byte(text)), "unit": *rec.Unit}}})
	must(t, e)
	must(t, l.Store.Root.MkdirAll("selections/"+id, 0700))
	must(t, l.Store.Root.WriteFile("selections/"+id+"/selection.json", file, 0600))
	record, e := os.ReadFile(archive.runs + "/" + archive.run + "/run.json")
	must(t, e)
	p, e := policy.Current(l.Store, refs.Study{ID: "t01", Synthetic: true})
	must(t, e)
	fp := l.request.Access.Recipient
	p.Grants = append(p.Grants, policy.Grant{ID: "read", Fingerprint: fp, Action: "read_excerpt", Limits: budget.Limits{Count: 1}, ExpiresAt: until,
		Object: policy.Object{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: digest(record), Selection: id, SelectionSHA256: digest(file)}})
	must(t, policy.Publish(l.Store, p, true, p.Version))
	l.request.Access = egress.Access{Recipient: fp, Study: "t01", Synthetic: jobs.Synthetic, Channel: "yuki", Level: "excerpt", PolicyVersion: 2, Selection: id, GrantID: "read"}
	l.say("請核對這一條：" + text)
	return text
}

// A grant for one excerpt covers one delegation, its repeats included.
func TestCountedExcerpt(t *testing.T) {
	t.Parallel()
	l, svc := serving(t, "excerpt")
	text := l.excerpt(t, time.Now().Add(time.Hour))
	for range 2 {
		j, e := l.Delegate(t.Context(), l.request)
		must(t, e)
		if j.Exec != "exited" || svc.Count("POST", "/") != 1 {
			t.Fatal(j.Exec, svc.Count("POST", "/"))
		}
	}
	if !strings.Contains(strings.Join(svc.Bodies(), "\n"), text[:12]) {
		t.Error("the excerpt was not sent")
	}
	l.request.ID, l.request.StepKey, l.request.OriginStep = "second", "second", "second"
	if _, e := l.Delegate(t.Context(), l.request); !errors.Is(e, egress.ErrRestricted) || svc.Count("POST", "/") != 1 {
		t.Fatal("the grant was used twice", e)
	}
}

// The reading ends just before the submission. No policy was published and the
// grant for the delegation itself still holds.
func TestExpiredExcerpt(t *testing.T) {
	t.Parallel()
	// A busy machine may need longer to get to the submission.
	for _, d := range []time.Duration{2 * time.Second, 10 * time.Second, time.Minute} {
		l, svc := serving(t, "excerpt")
		until := time.Now().Add(d)
		l.excerpt(t, until)
		reached := false
		l.fault = func(at string) {
			if at == "submit" {
				reached = time.Now().Before(until)
				time.Sleep(time.Until(until) + 10*time.Millisecond)
			}
		}
		j, e := l.Delegate(t.Context(), l.request)
		if !reached {
			continue
		}
		if e == nil || svc.Count("POST", "/") != 0 || j.Exec != "abandoned" || j.CostState != "settled" {
			t.Fatal(e, svc.Count("POST", "/"), j.Exec)
		}
		return
	}
	t.Fatal("never got to the submission in time")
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
	status, e := budget.Status(l.Store, refs.Study{ID: "t01", Synthetic: true}, "yuki")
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
