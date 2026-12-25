package budget

import (
	"errors"
	"os"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestLimits(t *testing.T) {
	for _, limit := range []string{"cost", "channel", "process", "time", "grant"} {
		t.Run(limit, func(t *testing.T) {
			root, e := os.OpenRoot(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			defer root.Close()
			s := &jobs.Store{Root: root}
			max := Limits{}
			channel := Limits{}
			r := Request{Study: "study", Synthetic: jobs.Synthetic, Channel: "channel", Grant: "g", Local: true, Seconds: 6, Price: "p"}
			switch limit {
			case "cost":
				max.Cost = 10
			case "channel":
				channel.Cost = 10
			case "process":
				max.Processes = 1
			case "time":
				max.Seconds = 10
			case "grant":
				r.Limits.Count = 1
			}
			c := Config{Studies: map[string]Limits{"study@synthetic": max}, Channels: map[string]Limits{"study@synthetic/channel": channel}, Prices: map[string]int64{"p": 6}}
			if Publish(s, c, false, 0) == nil {
				t.Fatal("unconfirmed")
			}
			if e := Publish(s, c, true, 0); e != nil {
				t.Fatal(e)
			}
			j := &jobs.Job{ID: "a"}
			if e := Reserve(s, j, r); e != nil {
				t.Fatal(e)
			}
			if e := Reserve(s, &jobs.Job{ID: "b"}, r); !errors.Is(e, ErrLimit) {
				t.Fatal("combined excess accepted", e)
			}
			if e := Release(s, j); e != nil {
				t.Fatal(e)
			}
			if e := Reserve(s, &jobs.Job{ID: "b"}, r); e != nil {
				t.Fatal(e)
			}
		})
	}
}

func TestUnknownPrice(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	s := &jobs.Store{Root: root}
	r := Request{Study: "s", Synthetic: jobs.Synthetic, Channel: "ch", Price: "missing"}
	s.Reserve = func(j *jobs.Job) error { return Reserve(s, j, r) }
	s.Charge = func(j *jobs.Job, key string, cost int64) error { return Charge(s, j, key, cost) }
	j, e := s.Dispatch(jobs.Binding{Kind: "model_turn", TaskID: "task", RequestID: "u", OriginStep: "o", StepKey: "s", ContextID: "ctx", ContextSHA256: "hash"})
	if e != nil || j.Waiting != "budget_confirm" {
		t.Fatal("unknown price issued", e, j)
	}
	if Confirm(s, j.ID, 9, false) == nil || Confirm(s, j.ID, 0, true) == nil {
		t.Fatal("bad approval")
	}
	if e = Confirm(s, j.ID, 9, true); e != nil {
		t.Fatal(e)
	}
	j, e = s.ContinueExternal(j.ID, func(j *jobs.Job) error { return nil })
	if e != nil || j.Exec != "intent" {
		t.Fatal(j, e)
	}
	if e = s.Accept(j.ID, "p"); e != nil {
		t.Fatal(e)
	}
	if e = s.FinishExternal(j.ID, jobs.Receipt{JobID: j.ID, Outcome: "succeeded"}); e != nil {
		t.Fatal(e)
	}
	stat, e := Status(s, refs.Study{ID: "s", Synthetic: true}, "ch")
	if e != nil || stat.Committed != 9 || stat.Unknown != 9 {
		t.Fatal(stat, e)
	}
	for range 2 {
		if e = s.Settle(j.ID, "p", 7); e != nil {
			t.Fatal(e)
		}
	}
	stat, e = Status(s, refs.Study{ID: "s", Synthetic: true}, "ch")
	if e != nil || stat.Consumed != 7 || stat.Committed != 0 {
		t.Fatal(stat, e)
	}
	t.Logf("late usage %+v", stat)
}

func TestQueuedLimits(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	s := &jobs.Store{Root: root}
	if e = Publish(s, Config{Studies: map[string]Limits{"s@synthetic": {Cost: 10}}}, true, 0); e != nil {
		t.Fatal(e)
	}
	r := Request{Study: "s", Synthetic: jobs.Synthetic, Channel: "c", Price: "missing"}
	s.Reserve = func(j *jobs.Job) error { return Reserve(s, j, r) }
	for _, id := range []string{"one", "two"} {
		j, e := s.Dispatch(jobs.Binding{Kind: "model_turn", TaskID: "task", RequestID: id, OriginStep: id, StepKey: id, ContextID: "ctx", ContextSHA256: "hash"})
		if e != nil || j.Waiting != "budget_confirm" {
			t.Fatal(j, e)
		}
		e = Confirm(s, j.ID, 6, true)
		if id == "one" && e != nil || id == "two" && !errors.Is(e, ErrLimit) {
			t.Error("queue overcommit", id, e)
		}
	}
	st, e := Status(s, refs.Study{ID: "s", Synthetic: true}, "c")
	if e != nil || st.Queued != 6 {
		t.Fatal(st, e)
	}
}

func TestUnknownRemainsPending(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	s := &jobs.Store{Root: root}
	r := Request{Study: "s", Synthetic: jobs.Synthetic, Channel: "ch", Price: "p"}
	s.Reserve = func(j *jobs.Job) error { return Reserve(s, j, r) }
	j, e := s.Dispatch(jobs.Binding{Kind: "model_turn", TaskID: "t", RequestID: "wait", StepKey: "s", OriginStep: "o", ContextID: "c", ContextSHA256: "digest"})
	if e != nil || j.Waiting != "budget_confirm" {
		t.Fatal(j, e)
	}
	if e = Publish(s, Config{Prices: map[string]int64{"p": 3}}, true, 0); e != nil {
		t.Fatal(e)
	}
	j, e = s.ContinueExternal(j.ID, func(j *jobs.Job) error { return nil })
	if e != nil || j.Waiting != "budget_confirm" {
		t.Fatal("released without explicit consent", e)
	}
}
