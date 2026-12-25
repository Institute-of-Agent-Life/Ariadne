package budget

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Work that does not say under which limits it was let out may know of later ones.
func TestUnreadCommitment(t *testing.T) {
	s := openBudget(t)
	wire(s, req)
	check(t, Publish(s, config(6), true, 0))
	j, e := s.Dispatch(model("first"))
	check(t, e)
	check(t, errors.Join(s.Accept(j.ID, "p"), s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"}), s.Settle(j.ID, "p", 6)))
	whole, e := s.Root.ReadFile(authority(j.ID))
	check(t, e)
	for _, half := range []string{"{", "null", `{"schema":"ariadne.commitment/v1","job_id":"another"}`} {
		check(t, s.Root.WriteFile(authority(j.ID), []byte(half), 0600))
		if e := s.Root.Remove("events.jsonl"); e != nil && !errors.Is(e, os.ErrNotExist) {
			t.Fatal(e)
		}
		// This one was read whole before, and then the log shrank.
		c, e := Current(s)
		if e != nil || c.Version != 1 || c.Doubt() == nil || !slices.Equal(c.Doubt().Unread, []string{j.ID}) {
			t.Fatalf("%+v %v", c, e)
		}
		if e = Publish(s, config(6), true, 1); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), j.ID) {
			t.Fatal("published", e)
		}
	}
	mended := func(raw []byte) { check(t, s.Root.WriteFile(authority(j.ID), raw, 0600)) }
	mended(whole)
	check(t, Publish(s, config(6), true, 1))
	mended([]byte("{"))
	other := openBudget(t) // so that this process has to look again
	check(t, other.Root.Mkdir("jobs", 0700))
	check(t, errors.Join(other.Root.Mkdir("jobs/"+j.ID, 0700), other.Root.WriteFile(authority(j.ID), []byte("{"), 0600)))
	check(t, Republish(other, config(6), true, 0))
	c, e := Current(other)
	if e != nil || c.Version != 1 || !slices.Equal(c.Repaired.Unread, []string{j.ID}) || c.Doubt() != nil {
		t.Fatalf("%+v %v", c, e)
	}
	// It is in the way of no other publication, now and later.
	check(t, Publish(other, config(6), true, 1))
	check(t, Publish(other, config(6), true, 2))
	if e := Republish(other, config(6), true, 3); !errors.Is(e, jobs.ErrConflict) {
		t.Fatal(e)
	}
}

// The program starts, and the researcher goes on, in the very workspace where only what
// was set aside for some work is damaged. What it used is not taken for nothing.
func TestDamagedCommitment(t *testing.T) {
	for _, settled := range []bool{true, false} {
		for _, gone := range []bool{false, true} {
			s := openBudget(t)
			wire(s, req)
			check(t, Publish(s, config(6), true, 0))
			check(t, Publish(s, config(6), true, 1))
			check(t, s.Locked(func() error { return s.Task(jobs.Task{ID: "t", Study: "s", Synthetic: jobs.Synthetic, Channel: "c"}) }))
			j, e := s.Dispatch(model("first"))
			check(t, e)
			check(t, errors.Join(s.Accept(j.ID, "p"), s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"})))
			if settled {
				check(t, s.Settle(j.ID, "p", 6))
			}
			base := 2
			if gone {
				check(t, s.Root.Remove(authority(j.ID)))
			} else {
				check(t, s.Root.WriteFile(authority(j.ID), []byte("{"), 0600))
			}
			for _, id := range []string{"second", "third"} {
				s = fresh(t, s, req)
				s.RepairCharge = func(j *jobs.Job) error { return RepairCharge(s, j) }
				check(t, s.Recover())
				c, e := Current(s)
				if check(t, e); c.Version != base || (c.Doubt() != nil) != (!gone && base == 2) {
					t.Fatal(settled, gone, c, c.Doubt())
				}
				if j, e := s.Dispatch(model(id)); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), authority(jobs.ID("first"))) {
					t.Fatal("goes on without what was used", j, e)
				}
				if _, e = Status(s, kinds["synthetic"], ""); !errors.Is(e, jobs.ErrUnverified) {
					t.Fatal(e)
				}
				// It is in the way of nobody else.
				if st, e := Status(s, kinds["real"], ""); e != nil || st.Count != 0 {
					t.Fatal(st, e)
				}
				if c.Doubt() != nil {
					if e = Publish(s, config(6), true, base); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), j.ID) {
						t.Fatal("published", e)
					}
					check(t, Republish(s, config(6), true, base))
					if c, e = Current(s); e != nil || !slices.Equal(c.Repaired.Unread, []string{j.ID}) {
						t.Fatal(c, e)
					}
				} else {
					check(t, Publish(s, config(6), true, base))
				}
				base++
			}
		}
	}
}

// The shortcut that a publication has begun with is not taken at its word when it was
// damaged. What the version says stays, and otherwise the researcher is asked.
func TestDamagedShortcut(t *testing.T) {
	cut := errors.New("cut")
	for _, stage := range []string{"price-begun", "price-version"} {
		s := openBudget(t)
		wire(s, req)
		check(t, Publish(s, config(6), true, 0))
		s.Fault = func(at string) error {
			if at == stage {
				return cut
			}
			return nil
		}
		if e := Publish(s, config(7), true, 1); !errors.Is(e, cut) {
			t.Fatal(e)
		}
		s.Fault = nil
		before, _ := s.Root.ReadFile("budget/v2.json")
		if (before != nil) != (stage == "price-version") {
			t.Fatal(string(before))
		}
		raw, e := s.Root.ReadFile("budget/prices.json")
		check(t, e)
		var x map[string]any
		check(t, json.Unmarshal(raw, &x))
		delete(x, "studies")
		raw, e = json.Marshal(x)
		check(t, e)
		check(t, s.Root.WriteFile("budget/prices.json", raw, 0600))
		var gone *jobs.Loss
		for _, id := range []string{"one", "two"} {
			s = fresh(t, s, req)
			if _, e = Current(s); !errors.As(e, &gone) || gone.List != "budget/prices.json" {
				t.Fatal(stage, e)
			}
			if after, _ := s.Root.ReadFile("budget/v2.json"); string(after) != string(before) {
				t.Fatal(string(after))
			}
			if _, e = s.Dispatch(model(id)); !errors.Is(e, jobs.ErrUnverified) {
				t.Fatal("no limit", e)
			}
		}
		check(t, Republish(s, config(8), true, gone.Last))
		if c, e := Current(s); e != nil || c.Version != gone.Last+1 || c.Studies["s@synthetic"].Cost != 10 {
			t.Fatal(c, e)
		}
	}
}

// A study without limits looks like no other one: not like the one that goes on with
// the limits of an id, or whose limits were lost, or whose use is not certain.
func TestStanding(t *testing.T) {
	stands := func(t *testing.T, s *jobs.Store, study string, want Standing) {
		t.Helper()
		got, e := Stands(s, kinds[study], "")
		check(t, e)
		got.Summary = Summary{Limits: got.Limits}
		if x, y := fmt.Sprintf("%+v", got), fmt.Sprintf("%+v", want); x != y {
			t.Fatalf("%s\ngot  %s\nwant %s", study, x, y)
		}
	}
	none := map[string]Limits{}
	s := openBudget(t)
	reserve := func(job, study string) error {
		r := of(kinds[study])
		r.Price = ""
		return Reserve(s, &jobs.Job{ID: job}, r)
	}
	old := Config{Studies: map[string]Limits{"s": {Count: 2}, "other": {Count: 1}},
		Channels: map[string]Limits{"s/c": {Count: 7}, "s/d": {Cost: 3}, "s@real/d": {}, "s@synthetic/d": {Cost: 5}, "other/e": {Count: 1}}}
	check(t, s.SaveLocked("budget/v1.json", Config{Schema: "ariadne.budget/v1", Version: 1, Studies: old.Studies, Channels: old.Channels}))
	stands(t, s, "real", Standing{Older: Limits{Count: 2}, Channels: none, OlderChannels: map[string]Limits{"c": {Count: 7}}})
	stands(t, s, "synthetic", Standing{Older: Limits{Count: 2}, Channels: map[string]Limits{"d": {Cost: 5}}, OlderChannels: map[string]Limits{"c": {Count: 7}}})
	// It is what the next job gets.
	for i := range 2 {
		check(t, reserve(fmt.Sprint("real-", i), "real"))
	}
	unsaid(t, reserve("real-2", "real"), "budget/v1.json")
	// Its own limits, also if they are none, stand for all of these.
	next := old
	next.Studies = map[string]Limits{"s": {Count: 2}, "other": {Count: 1}, "s@real": {}}
	check(t, Publish(s, next, true, 1))
	stands(t, s, "real", Standing{Channels: none, OlderChannels: map[string]Limits{"c": {Count: 7}}})
	check(t, reserve("real-2", "real"))
	// A use that can be of either study is certain for none.
	unsay(t, s, authority("real-1"))
	stands(t, s, "real", Standing{Channels: none, OlderChannels: map[string]Limits{"c": {Count: 7}}, Unclear: []string{authority("real-1")}})
	unsure := Standing{Older: Limits{Count: 2}, Channels: map[string]Limits{"d": {Cost: 5}}, OlderChannels: map[string]Limits{"c": {Count: 7}}, Unclear: []string{authority("real-1")}}
	stands(t, s, "synthetic", unsure)
	// After a loss only what was stated again is known.
	check(t, s.Root.Remove("budget/v2.json"))
	if _, e := Stands(s, kinds["real"], ""); !errors.Is(e, jobs.ErrUnverified) {
		t.Fatal(e)
	}
	check(t, Republish(s, Config{Studies: map[string]Limits{"s@real": {}}}, true, 2))
	stands(t, s, "real", Standing{Channels: none, OlderChannels: none, Unclear: unsure.Unclear})
	stands(t, s, "synthetic", Standing{Unsaid: true, Channels: none, OlderChannels: none, Unclear: unsure.Unclear})
	if e := reserve("synthetic", "synthetic"); !errors.Is(e, ErrUnsaid) {
		t.Fatal(e)
	}
	check(t, reserve("real-3", "real"))
}

// A publication is several files. Whatever comes between two of them, and whichever of
// them is lost then, the earlier limits do not come back, and what nobody has stated
// since a loss stays unsaid.
func TestLimitsCutOffAndLost(t *testing.T) {
	const v1, v2, v3, short = "budget/v1.json", "budget/v2.json", "budget/v3.json", "budget/prices.json"
	cut := errors.New("cut")
	for cause, gone := range map[string][]string{"nothing": nil, "metering": {meteringFile}, "the last version": {v2}, "the shortcut": {short}, "metering and version": {meteringFile, v2}, "work": {}} {
		for _, listed := range []bool{true, false} { // or from before the versions said so
			if !listed && (cause == "the shortcut" || cause == "nothing") {
				continue // that was no loss then
			}
			for _, stage := range []string{"price-since", "price-begun", "price-metering", "price-version", ""} {
				for _, then := range []string{"", short, meteringFile, v1, v2, v3} {
					t.Run(fmt.Sprintf("%s/%v/%s/%s", cause, listed, stage, strings.TrimPrefix(then, "budget/")), func(t *testing.T) {
						t.Parallel()
						s := openBudget(t)
						free := req
						free.Price = ""
						wire(s, free)
						generous := Config{Studies: map[string]Limits{"s@synthetic": {Count: 5}, "s@real": {Count: 5}}}
						strict := Config{Studies: map[string]Limits{"s@synthetic": {Count: 2}}}
						check(t, Publish(s, generous, true, 0))
						_, e := s.Dispatch(model("first"))
						check(t, e)
						check(t, Publish(s, generous, true, 1))
						if !listed {
							for _, name := range []string{v1, v2} {
								raw, e := s.Root.ReadFile(name)
								check(t, e)
								check(t, s.Root.WriteFile(name, []byte(strings.Replace(string(raw), `,"listed":true`, "", 1)), 0600))
							}
							unversioned(t, s, authority(jobs.ID("first")))
						}
						if gone != nil && cause == "work" {
							check(t, s.Root.WriteFile(authority(jobs.ID("first")), []byte("{"), 0600))
						}
						for _, name := range gone {
							check(t, s.Root.Remove(name))
						}
						s = fresh(t, s, free)
						c, e := Current(s)
						lost := c.Doubt()
						if errors.As(e, &lost); (lost != nil) != (cause != "nothing") {
							t.Fatal(c, e)
						}
						publish, base := Publish, 2
						if lost != nil {
							publish, base = Republish, lost.Last
						}
						s.Fault = func(at string) error {
							if at == stage {
								return cut
							}
							return nil
						}
						e = publish(s, strict, true, base)
						s.Fault = nil
						if e != nil && !errors.Is(e, cut) {
							t.Fatal(e)
						}
						if then != "" {
							if e := s.Root.Remove(then); e != nil && !errors.Is(e, os.ErrNotExist) {
								t.Fatal(e)
							}
						}
						s = fresh(t, s, free)
						c, e = Current(s)
						if e != nil && !errors.Is(e, jobs.ErrUnverified) {
							t.Fatal(e)
						}
						again := c.Doubt()
						if errors.As(e, &again); e != nil && again == nil {
							t.Fatal(e)
						}
						if again == nil {
							// It goes on with all that it was begun with.
							if c.Version != base+1 {
								t.Fatal("goes by an earlier one", c)
							}
							if cause != "nothing" && !c.Unsaid(kinds["real"]) {
								t.Fatal("nobody has stated the limits of the other study", c)
							}
							if lost != nil && c.Repaired != nil {
								lost.Of, lost.Dir = "", ""
							}
							if !reflect.DeepEqual(c.Repaired, lost) {
								t.Fatalf("for other reasons: %+v, was %+v", c.Repaired, lost)
							}
						} else {
							if then == "" && !reflect.DeepEqual(again, lost) {
								t.Fatalf("other reasons: %+v, was %+v", again, lost)
							}
							check(t, Republish(s, strict, true, again.Last))
						}
						c, e = Current(s)
						if e != nil || c.Studies["s@synthetic"].Count != 2 || (e == nil && cause != "nothing" && !c.Unsaid(kinds["real"])) {
							t.Fatal(c, e)
						}
						// What was used before still counts: one of two, unless nobody can tell.
						if cause != "work" {
							_, e = s.Dispatch(model("second"))
							check(t, e)
							if _, e = s.Dispatch(model("third")); !errors.Is(e, ErrLimit) {
								t.Fatal(e)
							}
						}
						check(t, Publish(s, strict, true, c.Version))
					})
				}
			}
		}
	}
}

// fresh is the same workspace in another program, which has not seen anything of it.
func fresh(t *testing.T, s *jobs.Store, r Request) *jobs.Store {
	t.Helper()
	dir := t.TempDir() + "/again"
	check(t, os.Symlink(s.Root.Name(), dir))
	root, e := os.OpenRoot(dir)
	check(t, e)
	t.Cleanup(func() { root.Close() })
	out := &jobs.Store{Root: root}
	wire(out, r)
	return out
}

func unversioned(t *testing.T, s *jobs.Store, name string) {
	t.Helper()
	raw, e := s.Root.ReadFile(name)
	check(t, e)
	earlier := strings.Replace(string(raw), `"budget_version":1,`, "", 1)
	if earlier == string(raw) {
		t.Fatal(earlier)
	}
	check(t, s.Root.WriteFile(name, []byte(earlier), 0600))
}
