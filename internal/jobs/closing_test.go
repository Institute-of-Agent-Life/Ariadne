package jobs

import (
	"bytes"
	"errors"
	"os"
	"testing"
	"time"
)

func TestWaitingResolution(t *testing.T) {
	for _, mode := range []string{"missing", "wrong"} {
		t.Run(mode, func(t *testing.T) {
			s := setup(t)
			reserves, releases := 0, 0
			s.Reserve = func(*Job) error { reserves++; return ErrBudget }
			s.Release = func(*Job) error { releases++; return nil }
			s.Void = s.Release
			b := Binding{Kind: "run", TaskID: "task", RequestID: "wait", StepKey: "wait", OriginStep: "wait"}
			j, e := s.Dispatch(b)
			must(t, e)
			name := j.dir() + "pending-nonce.json"
			if mode == "missing" {
				must(t, s.Root.Remove(name))
			} else {
				must(t, s.write(name, "new", false))
			}
			must(t, s.Recover())
			if _, e = s.Continue(j.ID); !errors.Is(e, ErrUnverified) {
				t.Fatal(e)
			}
			if e = s.Resolve(j.ID, Resolution{Outcome: "abandoned", Reason: " "}); e == nil {
				t.Fatal("blank reason")
			}
			if e = s.Resolve(j.ID, Resolution{Outcome: "abandoned", Reason: "cancel pending"}); e != nil {
				t.Fatal("waiting job stuck", e)
			}
			must(t, s.Recover())
			got, e := s.Dispatch(b)
			must(t, e)
			if got.Exec != "abandoned" || got.Waiting != "" || reserves != 1 || releases != 0 {
				t.Fatal(got, reserves, releases)
			}
		})
	}
}

func TestTruncatedHistory(t *testing.T) {
	for _, kind := range []string{"accepted", "usage", "running", "unused"} {
		for _, cut := range []string{"missing", "intent"} {
			for _, path := range []string{"direct", "recover", "dirty"} {
				t.Run(kind+"/"+cut+"/"+path, func(t *testing.T) {
					s := setup(t)
					b := turn("model")
					if kind == "running" {
						b.Kind = "yuki"
						b.Yuki = &YukiBinding{Origin: "fake", Operation: "message", PayloadHash: "hash"}
					}
					j, e := s.Dispatch(b)
					must(t, e)
					prefix, e := s.Root.ReadFile("events.jsonl")
					must(t, e)
					releases := 0
					s.Release = func(*Job) error { releases++; return nil }
					if kind == "running" {
						s.Query = func(*Job) (string, *Receipt, error) { return "running", nil, nil }
						must(t, s.Observe(j.ID, time.Second))
						s.Query = func(*Job) (string, *Receipt, error) { return "not_found", nil, nil }
					}
					if kind == "accepted" {
						must(t, s.Accept(j.ID, "P"))
					}
					must(t, s.Lost(j.ID))
					if kind == "usage" {
						must(t, s.Settle(j.ID, "P", 8))
					}
					if cut == "missing" {
						must(t, s.Root.Remove("events.jsonl"))
						prefix = nil
					} else {
						must(t, s.Root.WriteFile("events.jsonl", prefix, 0600))
					}
					switch path {
					case "recover":
						must(t, s.Recover())
					case "dirty":
						must(t, s.Root.WriteFile("jobs/.dirty", []byte(j.ID), 0600))
						must(t, s.Locked(func() error { return nil }))
					}
					err := s.Resolve(j.ID, Resolution{Outcome: "abandoned"})
					got, e := s.Get(j.ID)
					must(t, e)
					log, _ := s.Root.ReadFile("events.jsonl")
					if !errors.Is(err, ErrUnverified) || releases != 0 || got.Exec != "unverified" || !bytes.Equal(prefix, log) || kind == "accepted" && got.Accepted != "P" || kind == "usage" && got.Usage["P"] != 8 {
						t.Fatalf("resolve=%v releases=%d exec=%s accepted=%s usage=%v", err, releases, got.Exec, got.Accepted, got.Usage)
					}
					if kind != "unused" && !bytes.Contains(raw(got), []byte(`"executed":true`)) {
						t.Fatal("execution lost")
					}
					next := turn("retry")
					next.OriginStep = j.OriginStep
					if _, e = s.Dispatch(next); !errors.Is(e, ErrConflict) {
						t.Fatal("origin released", e)
					}
					must(t, s.Resolve(j.ID, Resolution{Outcome: "abandoned", AcceptUnknownCost: true}))
					if releases != 0 {
						t.Fatal("released")
					}
				})
			}
		}
	}
}

func TestResolutionSettlementRace(t *testing.T) {
	s := setup(t)
	j, e := s.Dispatch(turn("turn"))
	must(t, e)
	must(t, s.Accept(j.ID, "P"))
	must(t, s.Lost(j.ID))
	stop := errors.New("crash")
	s.Fault = func(point string) error {
		if point == "resolved-synced" {
			return stop
		}
		return nil
	}
	n := int64(8)
	if e = s.Resolve(j.ID, Resolution{Outcome: "succeeded", ProviderID: "P", Usage: &n, ConfirmUsage: true}); !errors.Is(e, stop) {
		t.Fatal(e)
	}
	root, e := os.OpenRoot(s.Root.Name())
	must(t, e)
	defer root.Close()
	s = &Store{Root: root}
	calls := 0
	s.Charge = func(_ *Job, source string, amount int64) error {
		calls++
		if source != "P" || amount != 8 {
			t.Errorf("charged %s/%d", source, amount)
		}
		return nil
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- s.Settle(j.ID, "P", 9) }()
	}
	for range 2 {
		if e = <-results; !errors.Is(e, ErrConflict) {
			t.Errorf("P/9 accepted: %v", e)
		}
	}
	must(t, s.Recover())
	if e = s.Settle(j.ID, "Q", 9); !errors.Is(e, ErrConflict) {
		t.Errorf("Q/9 accepted: %v", e)
	}
	must(t, s.Settle(j.ID, "P", 8))
	got, e := s.Get(j.ID)
	must(t, e)
	es, e := s.Read(&Cursor{})
	must(t, e)
	count := 0
	for _, v := range es {
		if v.Type == "settled" {
			count++
		}
	}
	if got.Cost != 8 || calls != 1 || count != 1 {
		t.Fatal(got.Cost, calls, count)
	}
}

func TestInactiveUsageConflict(t *testing.T) {
	s := setup(t)
	j, e := s.Dispatch(turn("conflict"))
	must(t, e)
	must(t, s.Accept(j.ID, "P"))
	must(t, s.Lost(j.ID))
	n := int64(8)
	j, e = s.Get(j.ID)
	must(t, e)
	j.Resolution = &Resolution{Outcome: "succeeded", ProviderID: "P", Usage: &n, ConfirmUsage: true}
	j.Exec = "exited"
	j.Outcome = "succeeded"
	j.CostState = "settled"
	j.Cost = 9
	j.Usage = map[string]int64{"P": 9}
	must(t, s.Locked(func() error { return s.save(j, "settled") }))
	if list, e := s.Active(); e != nil || len(list) != 0 {
		t.Fatal(list, e)
	}
	for range 2 {
		must(t, s.Recover())
		got, e := s.Get(j.ID)
		must(t, e)
		active, e := s.Active()
		must(t, e)
		if got.Exec != "unverified" || len(active) != 1 || got.Usage["P"] != 9 || *got.Resolution.Usage != 8 || !bytes.Contains(raw(got), []byte(`"usage_conflict":true`)) {
			t.Fatalf("exec=%s active=%d usage=%v", got.Exec, len(active), got.Usage)
		}
		if e = s.Resolve(j.ID, Resolution{Outcome: "failed"}); !errors.Is(e, ErrConflict) {
			t.Fatal(e)
		}
	}
}
