package jobs

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func decision(t *testing.T, fields map[string]any) Resolution {
	t.Helper()
	var r Resolution
	must(t, json.Unmarshal(raw(fields), &r))
	return r
}

func rejectResolution(t *testing.T, s *Store, j *Job, r Resolution) {
	t.Helper()
	before, e := s.Root.ReadFile("events.jsonl")
	must(t, e)
	err := s.Resolve(j.ID, r)
	after, e := s.Root.ReadFile("events.jsonl")
	must(t, e)
	got, e := s.Get(j.ID)
	must(t, e)
	if err == nil || !bytes.Equal(before, after) || got.Exec != "unverified" || got.Cost != j.Cost || got.Resolution != nil {
		t.Fatalf("resolve err=%v exec=%s cost=%d events changed=%t", err, got.Exec, got.Cost, !bytes.Equal(before, after))
	}
	next := turn("retry")
	next.OriginStep = j.OriginStep
	if _, e = s.Dispatch(next); !errors.Is(e, ErrConflict) {
		t.Fatal("origin released", e)
	}
}

func TestResolutionUsage(t *testing.T) {
	for _, outcome := range []string{"succeeded", "failed", "stopped"} {
		for _, prior := range []bool{true, false} {
			name := "unconfirmed"
			if prior {
				name = "settled"
			}
			t.Run(outcome+"/"+name, func(t *testing.T) {
				s := setup(t)
				j, e := s.Dispatch(turn("model"))
				must(t, e)
				must(t, s.Accept(j.ID, "P"))
				must(t, s.Lost(j.ID))
				if prior {
					must(t, s.Settle(j.ID, "P", 8))
				}
				j, e = s.Get(j.ID)
				must(t, e)
				fields := map[string]any{"outcome": outcome, "usage": 9, "provider_id": "P", "confirm_usage": prior}
				rejectResolution(t, s, j, decision(t, fields))
				fields["usage"] = 8
				fields["confirm_usage"] = !prior
				must(t, s.Resolve(j.ID, decision(t, fields)))
				got, e := s.Get(j.ID)
				must(t, e)
				if got.Cost != 8 || got.Outcome != outcome || got.Usage["P"] != 8 {
					t.Fatal(got)
				}
				if !prior && !bytes.Contains(raw(got.Resolution), []byte(`"confirm_usage":true`)) {
					t.Fatal("confirmation missing")
				}
			})
		}
	}
}
func TestExecutionHistory(t *testing.T) {
	for _, kind := range []string{"model_turn", "yuki", "usage", "unused", "failed", "stopped"} {
		t.Run(kind, func(t *testing.T) {
			s := setup(t)
			b := turn("turn")
			if kind == "yuki" {
				b.Kind = "yuki"
				b.Yuki = &YukiBinding{Origin: "fake", Operation: "message", PayloadHash: sum(nil)}
			}
			j, e := s.Dispatch(b)
			must(t, e)
			releases := 0
			s.Release = func(*Job) error { releases++; return nil }
			switch kind {
			case "yuki":
				s.Query = func(*Job) (string, *Receipt, error) { return "running", nil, nil }
				must(t, s.Observe(j.ID, time.Second))
				s.Query = func(*Job) (string, *Receipt, error) { return "not_found", nil, nil }
			case "usage", "unused":
			default:
				must(t, s.Accept(j.ID, "P"))
			}
			must(t, s.Lost(j.ID))
			if kind == "usage" {
				must(t, s.Settle(j.ID, "P", 8))
			}
			j, e = s.Get(j.ID)
			must(t, e)
			if kind == "failed" || kind == "stopped" {
				must(t, s.Resolve(j.ID, Resolution{Outcome: kind}))
			} else {
				fields := map[string]any{"outcome": "abandoned", "not_found": kind == "yuki"}
				if kind != "unused" {
					fields["accept_risk"] = true
					fields["reason"] = "acknowledge rerun only"
					rejectResolution(t, s, j, decision(t, fields))
					fields["accept_unknown_cost"] = true
				}
				must(t, s.Resolve(j.ID, decision(t, fields)))
			}
			got, e := s.Get(j.ID)
			must(t, e)
			if kind == "unused" {
				if releases != 1 || got.Exec != "abandoned" {
					t.Fatal(got, releases)
				}
				return
			}
			if releases != 0 || got.Exec != "exited" || got.Cost != j.Cost || kind != "usage" && got.CostState != "unknown" {
				t.Fatal(got, releases)
			}
		})
	}
}

func TestLegacyAbandon(t *testing.T) {
	s := setup(t)
	j := &Job{Schema: "ariadne.job/v1", ID: ID("legacy"), Binding: Binding{Kind: "preview", RequestID: "legacy", TaskID: "task", OriginStep: "step", StepKey: "preview"}, Exec: "intent", CostState: "reserved"}
	released := false
	s.Release = func(*Job) error { released = true; return nil }
	must(t, s.Locked(func() error {
		if e := s.write(j.dir()+"grant.json", Grant{token(), sum(raw(j.Binding)), "issued"}, true); e != nil {
			return e
		}
		return s.save(j, "intent")
	}))
	must(t, s.Recover())
	got, e := s.Get(j.ID)
	must(t, e)
	if released || got.Exec != "unverified" {
		t.Fatalf("old grant released=%t exec=%s", released, got.Exec)
	}
	rejectResolution(t, s, got, Resolution{Outcome: "abandoned"})
	must(t, s.Resolve(j.ID, decision(t, map[string]any{"outcome": "abandoned", "accept_unknown_cost": true})))
	must(t, s.Recover())
	got, e = s.Get(j.ID)
	must(t, e)
	if released || got.Exec != "exited" || got.CostState != "unknown" {
		t.Fatal(got)
	}
}

// A job that ended while its cost stayed unknown is closed by the confirmed
// usage of the request that was accepted, and by nothing else.
func TestResolveUnknownCost(t *testing.T) {
	s := setup(t)
	j, e := s.Dispatch(turn("ended"))
	must(t, e)
	must(t, s.Accept(j.ID, "P"))
	must(t, s.FinishExternal(j.ID, Receipt{Outcome: "failed", Reason: "late"}))
	n, negative := int64(8), int64(-1)
	good := Resolution{Outcome: "failed", ProviderID: "P", Usage: &n, ConfirmUsage: true, Reason: "對過帳單"}
	for name, edit := range map[string]func(*Resolution){
		"no usage":      func(r *Resolution) { r.Usage = nil },
		"negative":      func(r *Resolution) { r.Usage = &negative },
		"other request": func(r *Resolution) { r.ProviderID = "Q" },
		"unnamed":       func(r *Resolution) { r.ProviderID = "" },
		"unconfirmed":   func(r *Resolution) { r.ConfirmUsage = false },
		"no reason":     func(r *Resolution) { r.Reason = " " },
		"other outcome": func(r *Resolution) { r.Outcome = "succeeded" },
		"abandoned":     func(r *Resolution) { r.Outcome = "abandoned" },
		"risk":          func(r *Resolution) { r.AcceptRisk = true },
	} {
		r := good
		edit(&r)
		if e := s.Resolve(j.ID, r); e == nil {
			t.Error("accepted", name)
		}
		if got, e := s.Get(j.ID); e != nil || got.CostState != "unknown" || got.Cost != 0 || got.Resolution != nil {
			t.Fatal(name, e, got)
		}
	}
	must(t, s.Resolve(j.ID, good))
	got, e := s.Get(j.ID)
	must(t, e)
	if got.Exec != "exited" || got.Outcome != "failed" || got.CostState != "settled" || got.Cost != 8 || got.Usage["P"] != 8 || got.Resolution == nil {
		t.Fatal(got)
	}
	if e = s.Resolve(j.ID, good); !errors.Is(e, ErrConflict) {
		t.Fatal("closed twice", e)
	}
	must(t, s.Recover())
	if again, e := s.Get(j.ID); e != nil || again.Cost != 8 || again.CostState != "settled" {
		t.Fatal(e, again)
	}
}

// The end of a remote job proves only the layers that its receipt names.
func TestReceiptEvidence(t *testing.T) {
	for name, x := range map[string]struct {
		outcome  string
		evidence map[string]string
		refused  bool
		want     [2]string
	}{
		"local end":        {"succeeded", nil, false, [2]string{"present", "present"}},
		"failed":           {"failed", nil, false, [2]string{"present", "missing"}},
		"nothing executed": {"failed", map[string]string{"execution": "missing", "artifacts": "missing"}, false, [2]string{"missing", "missing"}},
		"proven":           {"succeeded", map[string]string{"execution": "present", "artifacts": "present"}, false, [2]string{"present", "present"}},
		"hollow success":   {"succeeded", map[string]string{"execution": "present", "artifacts": "missing"}, true, [2]string{}},
		"half a statement": {"failed", map[string]string{"execution": "present"}, true, [2]string{}},
		"unknown word":     {"failed", map[string]string{"execution": "likely", "artifacts": "missing"}, true, [2]string{}},
	} {
		s := setup(t)
		j, e := s.Dispatch(turn("remote"))
		must(t, e)
		must(t, s.Accept(j.ID, "P"))
		e = s.FinishExternal(j.ID, Receipt{Outcome: x.outcome, Evidence: x.evidence})
		got, bad := s.Get(j.ID)
		must(t, bad)
		if x.refused {
			if !errors.Is(e, ErrUnverified) || got.Exec != "started" {
				t.Error(name, e, got.Exec)
			}
			continue
		}
		if have := [2]string{got.Evidence["execution"], got.Evidence["artifacts"]}; e != nil || have != x.want {
			t.Error(name, e, have)
		}
	}
}
