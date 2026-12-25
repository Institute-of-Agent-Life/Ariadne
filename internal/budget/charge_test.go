package budget

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func saveTurn(t *testing.T, s *jobs.Store, j *jobs.Job, at time.Time) string {
	t.Helper()
	n := int64(6)
	x := jobs.Turn{Schema: "ariadne.turn/v1", JobID: j.ID, TaskID: j.TaskID, RequestID: j.RequestID, ContextID: j.ContextID, ContextSHA256: j.ContextSHA256, Channel: "c", Provider: "p", At: at, Usage: &n, Response: jobs.Response{Text: "ok", ToolCalls: []jobs.ToolCall{}}}
	x.Model.Requested, x.Model.Reported = "m", "m"
	raw, _ := json.Marshal(x)
	check(t, s.Root.MkdirAll("tasks/t/turns", 0700))
	check(t, s.Root.WriteFile("tasks/t/turns/"+j.ID+".json", raw, 0600))
	return digestOf(raw)
}

func held(t *testing.T, s *jobs.Store, id string) Commitment {
	t.Helper()
	v, e := lookup(s, id)
	check(t, e)
	return v
}

// One reply is charged once, whichever of recovery and settlement comes first.
func TestOneUsageSource(t *testing.T) {
	for _, order := range []string{"recover", "settle", "together"} {
		t.Run(order, func(t *testing.T) {
			s := openBudget(t)
			wire(s, req)
			check(t, Publish(s, config(6), true, 0))
			j, e := s.Dispatch(model("turn"))
			check(t, e)
			check(t, s.Accept(j.ID, "p"))
			digest := saveTurn(t, s, j, time.Now().UTC())
			check(t, s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded", ReplySHA256: digest}))
			late := func(s *jobs.Store) {
				if e := s.Settle(j.ID, "late", 6); !errors.Is(e, jobs.ErrConflict) {
					t.Error("second name accepted", e)
				}
			}
			switch order {
			case "settle":
				late(s)
				if e := s.Settle(j.ID, "p", 5); !errors.Is(e, jobs.ErrConflict) {
					t.Error("amount differs from the reply", e)
				}
				check(t, s.Recover())
			case "recover":
				check(t, s.Recover())
				late(s)
			default:
				root, e := os.OpenRoot(s.Root.Name())
				check(t, e)
				defer root.Close()
				other := &jobs.Store{Root: root}
				wire(other, req)
				var wg sync.WaitGroup
				wg.Go(func() { late(other) })
				wg.Go(func() {
					if e := s.Recover(); e != nil {
						t.Error(e)
					}
				})
				wg.Wait()
			}
			check(t, s.Settle(j.ID, "p", 6))
			check(t, s.Recover())
			got, e := s.Get(j.ID)
			check(t, e)
			st, e := Status(s, refs.Study{ID: "s", Synthetic: true}, "")
			check(t, e)
			r, e := existing(s, j.ID)
			check(t, e)
			v := held(t, s, j.ID)
			if got.Cost != 6 || st.Consumed != 6 || len(v.Settled.Usage) != 1 || v.Settled.Usage["p"] != 6 || len(r.Usage) != 1 {
				t.Fatal(got.Cost, st.Consumed, v.Settled.Usage, r.Usage)
			}
		})
	}
}

// Waiting for usage, or for a restart, is not time the work was running.
func TestSettledSeconds(t *testing.T) {
	for _, kind := range []string{"now", "late", "recovered", "reply", "lost", "no end"} {
		t.Run(kind, func(t *testing.T) {
			s := openBudget(t)
			r := req
			r.Seconds = 2
			wire(s, r)
			check(t, Publish(s, config(6), true, 0))
			j, e := s.Dispatch(model("work"))
			check(t, e)
			check(t, s.Accept(j.ID, "p"))
			time.Sleep(300 * time.Millisecond)
			digest := saveTurn(t, s, j, time.Now().UTC())
			want := int64(1)
			switch kind {
			case "now", "late", "recovered":
				check(t, s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded", ReplySHA256: digest}))
			case "lost":
				check(t, s.Lost(j.ID))
			}
			if kind != "now" {
				time.Sleep(2100 * time.Millisecond)
			}
			switch kind {
			case "recovered", "reply":
				check(t, s.Recover())
			case "no end":
				check(t, s.Root.Remove("tasks/t/turns/"+j.ID+".json"))
				check(t, s.Recover())
				want = 2
				fallthrough
			default:
				check(t, s.Settle(j.ID, "p", 6))
			}
			for range 2 {
				check(t, s.Recover())
			}
			st, e := Status(s, refs.Study{ID: "s", Synthetic: true}, "")
			check(t, e)
			if v := held(t, s, j.ID); v.Settled.Seconds != want || st.Seconds != want {
				t.Fatal(v.Settled.Seconds, st.Seconds)
			}
		})
	}
}

// Before metering, a researcher preview was registered without any reservation.
func TestUpgradedPreview(t *testing.T) {
	for _, state := range []string{"reserved", "intent"} {
		t.Run(state, func(t *testing.T) {
			s := openBudget(t)
			s.Fault = func(at string) error {
				if at == state {
					return jobs.ErrUnverified
				}
				return nil
			}
			b := jobs.Binding{RequestID: "old", TaskID: "t", StepKey: "old", OriginStep: "old", Kind: "preview", Proposal: "p", ContentSHA256: "hash", Executor: "researcher"}
			s.Dispatch(b)
			s.Fault = nil
			j, e := s.Get(jobs.ID("old"))
			check(t, e)
			if j.Exec != state {
				t.Fatal(j.Exec)
			}
			request, e := s.Root.ReadFile("requests/old.json")
			check(t, e)
			wire(s, Request{Study: "s", Synthetic: jobs.Synthetic, Channel: "local", Local: true, Seconds: 1})
			for range 2 {
				check(t, s.Recover())
			}
			j, e = s.Get(j.ID)
			check(t, e)
			again, e := s.Root.ReadFile("requests/old.json")
			check(t, e)
			st, e := Status(s, refs.Study{ID: "s", Synthetic: true}, "")
			check(t, e)
			if j.Exec != "abandoned" || string(again) != string(request) || st.Processes != 0 || st.Count != 0 {
				t.Fatal(j.Exec, st)
			}
		})
	}
}

// A provider can accept work and report it blocked. Its cost stays unknown.
func TestBlockedAfterAcceptance(t *testing.T) {
	s := openBudget(t)
	wire(s, req)
	check(t, Publish(s, config(6), true, 0))
	j, e := s.Dispatch(model("first"))
	check(t, e)
	check(t, s.Accept(j.ID, "p"))
	check(t, s.FinishExternal(j.ID, jobs.Receipt{Outcome: "blocked"}))
	if _, e = s.Dispatch(model("second")); !errors.Is(e, ErrLimit) {
		t.Fatal(e)
	}
	check(t, s.Root.Remove(authority(j.ID)))
	check(t, s.Root.Remove(file(j.ID)))
	if _, e = s.Dispatch(model("third")); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), j.ID) {
		t.Fatal(e)
	}

	s = openBudget(t)
	wire(s, req)
	check(t, Publish(s, config(6), true, 0))
	s.Check = func(*jobs.Job) error { return ErrLimit }
	if _, e = s.Dispatch(model("refused")); !errors.Is(e, ErrLimit) {
		t.Fatal(e)
	}
	s.Check = nil
	_, e = s.Dispatch(model("next"))
	check(t, e)
}

func digestOf(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
