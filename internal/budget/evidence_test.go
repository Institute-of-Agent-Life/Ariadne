package budget

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// An earlier version could settle a reply under another name. The provider's
// own name must not add the same usage again.
func TestEarlierSource(t *testing.T) {
	for _, cut := range []string{"", "commitment-settled"} {
		for _, first := range []string{"recover", "settle"} {
			t.Run(cut+"/"+first, func(t *testing.T) {
				s := openBudget(t)
				wire(s, req)
				check(t, Publish(s, config(6), true, 0))
				j, e := s.Dispatch(model("turn"))
				check(t, e)
				check(t, s.Accept(j.ID, "p"))
				digest := saveTurn(t, s, j, time.Now().UTC())
				check(t, s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded", ReplySHA256: digest}))
				s.Fault = func(at string) error {
					if at == cut {
						return jobs.ErrUnverified
					}
					return nil
				}
				e = s.Locked(func() error {
					x, e := s.Get(j.ID)
					check(t, e)
					return s.RestoreUsageLocked(x, map[string]int64{"late": 6})
				})
				if (e != nil) != (cut != "") {
					t.Fatal(e)
				}
				s.Fault = nil
				if first == "recover" {
					check(t, s.Recover())
				}
				if e = s.Settle(j.ID, "p", 6); !errors.Is(e, jobs.ErrConflict) {
					t.Fatal("charged twice", e)
				}
				for range 2 {
					check(t, s.Recover())
				}
				check(t, s.Settle(j.ID, "late", 6))
				got, e := s.Get(j.ID)
				check(t, e)
				st, e := Status(s, refs.Study{ID: "s", Synthetic: true}, "")
				check(t, e)
				if got.Cost != 6 || st.Consumed != 6 || got.CostState != "settled" {
					t.Fatal(got.Cost, st)
				}
			})
		}
	}
}

// A reply that cannot be read now decides the amount when it is back.
func TestUnreadableReply(t *testing.T) {
	s := openBudget(t)
	wire(s, req)
	check(t, Publish(s, config(6), true, 0))
	j, e := s.Dispatch(model("turn"))
	check(t, e)
	check(t, s.Accept(j.ID, "p"))
	digest := saveTurn(t, s, j, time.Now().UTC())
	check(t, s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded", ReplySHA256: digest}))
	name := "tasks/t/turns/" + j.ID + ".json"
	check(t, s.Root.Rename(name, name+".away"))
	for _, n := range []int64{5, 6} {
		if e = s.Settle(j.ID, "p", n); !errors.Is(e, jobs.ErrUnverified) {
			t.Fatal(n, e)
		}
	}
	if st, e := Status(s, refs.Study{ID: "s", Synthetic: true}, ""); e != nil || st.Consumed != 0 || st.Count != 1 {
		t.Fatal(st, e)
	}
	check(t, s.Root.Rename(name+".away", name))
	check(t, s.Recover())
	if got, e := s.Get(j.ID); e != nil || got.Cost != 6 || got.Usage["p"] != 6 {
		t.Fatal(got.Usage, e)
	}
}

// The time of a recovery is not the time of the work.
func TestRecoveredSeconds(t *testing.T) {
	for _, kind := range []string{"not accepted", "earlier exited", "earlier recovered"} {
		t.Run(kind, func(t *testing.T) {
			s := openBudget(t)
			r := req
			r.Seconds = 60
			wire(s, r)
			check(t, Publish(s, config(6), true, 0))
			j, e := s.Dispatch(model("work"))
			check(t, e)
			strip := func() {
				x, e := s.Get(j.ID)
				check(t, e)
				x.Began, x.Ended = "", ""
				check(t, s.Locked(func() error { return s.SaveLocked("jobs/"+j.ID+"/job.json", x) }))
			}
			if kind == "earlier exited" {
				check(t, s.Accept(j.ID, "p"))
			}
			time.Sleep(1200 * time.Millisecond)
			switch kind {
			case "earlier exited":
				// The provider reported no saved reply, so only events have times.
				check(t, s.FinishExternal(j.ID, jobs.Receipt{Outcome: "failed"}))
				strip()
			default:
				saveTurn(t, s, j, time.Now().UTC())
			}
			time.Sleep(1200 * time.Millisecond)
			if kind == "earlier recovered" {
				check(t, s.Accept(j.ID, "p"))
				strip()
			}
			if kind == "earlier exited" {
				check(t, s.Settle(j.ID, "p", 6))
			}
			for range 2 {
				check(t, s.Recover())
			}
			if v := held(t, s, j.ID); v.Settled.Seconds != 2 || v.Settled.Usage["p"] != 6 {
				t.Fatal(v.Settled)
			}
		})
	}
}

// The upgrade list excuses local work without a reservation, not paid work
// whose reservation is gone.
func TestUpgradedLoss(t *testing.T) {
	for _, kind := range []string{"before", "after", "preview"} {
		t.Run(kind, func(t *testing.T) {
			s := openBudget(t)
			wire(s, req)
			check(t, Publish(s, config(10), true, 0))
			b := model("old")
			if kind == "preview" {
				b = jobs.Binding{RequestID: "old", TaskID: "t", StepKey: "old", OriginStep: "old", Kind: "preview", Proposal: "p", ContentSHA256: "hash", Executor: "researcher"}
				s.Reserve, s.Debit, s.Release = nil, nil, nil
				s.Fault = func(at string) error {
					if at == "intent" {
						return jobs.ErrUnverified
					}
					return nil
				}
				s.Dispatch(b)
				s.Fault = nil
			} else {
				j, e := s.Dispatch(b)
				check(t, e)
				check(t, s.Accept(j.ID, "p"))
				check(t, s.FinishExternal(j.ID, jobs.Receipt{Outcome: "blocked"}))
			}
			id := jobs.ID("old")
			raw, e := s.Root.ReadFile("budget/metering.json")
			check(t, e)
			var m Metering
			check(t, json.Unmarshal(raw, &m))
			if !slices.Contains(m.Legacy, id) {
				m.Legacy = append(m.Legacy, id)
			}
			check(t, s.Locked(func() error { return s.SaveLocked("budget/metering.json", m) }))
			wire(s, req)
			next := model("next")
			if kind == "preview" {
				_, e = s.Dispatch(next)
				check(t, e)
				return
			}
			if kind == "before" {
				check(t, s.Root.Remove(authority(id)))
				if _, e = Status(s, refs.Study{ID: "s", Synthetic: true}, ""); e != nil {
					t.Fatal("the old reservation no longer migrates", e)
				}
			}
			check(t, s.Root.Remove(authority(id)))
			check(t, s.Root.Remove(file(id)))
			if _, e = s.Dispatch(next); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), id) {
				t.Fatal(e)
			}
		})
	}
}

// The researcher settles a cost that was unknown. Wherever that is cut off, the
// amount counts once and the reason stays with it.
func TestResolvedCost(t *testing.T) {
	for _, cut := range []string{"resolved-synced", "resolved", "commitment-settled", "settled-synced"} {
		t.Run(cut, func(t *testing.T) {
			s := openBudget(t)
			wire(s, req)
			check(t, Publish(s, config(6), true, 0))
			j, e := s.Dispatch(model("turn"))
			check(t, e)
			check(t, s.Accept(j.ID, "p"))
			check(t, s.FinishExternal(j.ID, jobs.Receipt{Outcome: "failed", Reason: "late"}))
			n, reached := int64(4), false
			r := jobs.Resolution{Outcome: "failed", ProviderID: "p", Usage: &n, ConfirmUsage: true, Reason: "對過帳單"}
			s.Fault = func(at string) error {
				if at == cut {
					reached = true
					return jobs.ErrUnverified
				}
				return nil
			}
			if e = s.Resolve(j.ID, r); e == nil || !reached {
				t.Fatal(e, reached)
			}
			s.Fault = nil
			for range 2 {
				check(t, s.Recover())
			}
			if e = s.Resolve(j.ID, r); !errors.Is(e, jobs.ErrConflict) {
				t.Fatal("closed twice", e)
			}
			got, e := s.Get(j.ID)
			check(t, e)
			st, e := Status(s, refs.Study{ID: "s", Synthetic: true}, "")
			check(t, e)
			if got.CostState != "settled" || got.Cost != 4 || got.Usage["p"] != 4 || st.Consumed != 4 || got.Resolution == nil || got.Resolution.Reason != r.Reason || !got.Resolution.ConfirmUsage {
				t.Fatal(got.CostState, got.Cost, got.Resolution, st)
			}
		})
	}
}
