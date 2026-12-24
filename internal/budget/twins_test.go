package budget

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// kinds are a synthetic study and the real one with the same id.
var kinds = map[string]refs.Study{"synthetic": {ID: "s", Synthetic: true}, "real": {ID: "s"}}

func of(study refs.Study) Request {
	r := req
	r.Synthetic = jobs.KindOf(study.Synthetic)
	return r
}

// unsay removes the kind, as in a record from before it was written.
func unsay(t *testing.T, s *jobs.Store, name string) {
	t.Helper()
	raw, e := s.Root.ReadFile(name)
	check(t, e)
	var x map[string]any
	check(t, json.Unmarshal(raw, &x))
	if _, ok := x["synthetic"]; !ok {
		t.Fatal(name, "does not say the kind")
	}
	delete(x, "synthetic")
	check(t, s.Locked(func() error { return s.SaveLocked(name, x) }))
}

// unsaid checks that a refusal names the record that leaves the kind open.
func unsaid(t *testing.T, e error, record string) {
	t.Helper()
	var x *jobs.UnsaidError
	if !errors.As(e, &x) || !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), record) || x.Study != "s" {
		t.Fatalf("want a refusal that names %s, got %v", record, e)
	}
}

func TestTwinStudies(t *testing.T) {
	for name, limits := range map[string]Config{
		"study":   {Studies: map[string]Limits{"s@synthetic": {Count: 1}, "s@real": {Count: 2}}},
		"channel": {Channels: map[string]Limits{"s@synthetic/c": {Count: 1}, "s@real/c": {Count: 2}}},
	} {
		t.Run(name, func(t *testing.T) {
			s := openBudget(t)
			limits.Prices = map[string]int64{"c/call": 6}
			check(t, Publish(s, limits, true, 0))
			channel := ""
			if name == "channel" {
				channel = "c"
			}
			use := func(id string, study refs.Study, want error, count, limit int) {
				t.Helper()
				if e := Reserve(s, &jobs.Job{ID: id}, of(study)); !errors.Is(e, want) {
					t.Fatal(id, e)
				}
				st, e := Status(s, study, channel)
				if e != nil || st.Count != count || st.Committed != int64(6*count) || st.Limits.Count != limit {
					t.Fatal(id, st, e)
				}
			}
			practice, real := kinds["synthetic"], kinds["real"]
			use("a", practice, nil, 1, 1)
			use("b", practice, ErrLimit, 1, 1)
			use("c", real, nil, 1, 2)
			use("d", real, nil, 2, 2)
			use("e", real, ErrLimit, 2, 2)
			use("b", practice, ErrLimit, 1, 1)
		})
	}
	t.Run("grant", func(t *testing.T) {
		s := openBudget(t)
		check(t, Publish(s, config(6), true, 0))
		for name, study := range kinds {
			r := of(study)
			r.Limits.Count = 1 // of the grant with the same id in both
			check(t, Reserve(s, &jobs.Job{ID: name}, r))
			if e := Reserve(s, &jobs.Job{ID: name + "-2"}, r); !errors.Is(e, ErrLimit) {
				t.Fatal(name, e)
			}
		}
	})
	t.Run("queue", func(t *testing.T) {
		s := openBudget(t)
		wire(s, req)
		c := Config{Studies: map[string]Limits{"s@synthetic": {Cost: 10}, "s@real": {Cost: 6}}}
		check(t, Publish(s, c, true, 0))
		j, e := s.Dispatch(model("first")) // has no price
		if check(t, e); j.Waiting != "budget_confirm" {
			t.Fatal(j.Waiting)
		}
		check(t, Confirm(s, j.ID, 6, true))
		c.Prices = map[string]int64{"c/call": 6}
		check(t, Publish(s, c, true, 1))
		if e = Reserve(s, &jobs.Job{ID: "again"}, of(kinds["synthetic"])); !errors.Is(e, ErrLimit) {
			t.Fatal(e)
		}
		check(t, Reserve(s, &jobs.Job{ID: "other"}, of(kinds["real"])))
	})
	t.Run("a job that has its allocation", func(t *testing.T) {
		s := openBudget(t)
		wire(s, req)
		check(t, Publish(s, config(6), true, 0))
		check(t, s.Locked(func() error {
			return s.Task(jobs.Task{ID: "t", Study: "s", Synthetic: jobs.Synthetic, Channel: "c"})
		}))
		j, e := s.Dispatch(model("held"))
		check(t, e)
		for name, study := range kinds {
			e := s.Locked(func() error { _, e := Check(s, j, of(study)); return e })
			if study.Synthetic && e != nil || !study.Synthetic && !errors.Is(e, jobs.ErrUnverified) {
				t.Fatal("asked for the study", name, e)
			}
		}
		// A commitment that was moved to the other study does not fit the task.
		file := authority(j.ID)
		raw, e := s.Root.ReadFile(file)
		check(t, e)
		moved := strings.Replace(string(raw), `"synthetic":true`, `"synthetic":false`, 1)
		if moved == string(raw) {
			t.Fatal(moved)
		}
		check(t, s.Root.WriteFile(file, []byte(moved), 0600))
		if _, e = Status(s, kinds["real"], ""); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), file) {
			t.Fatal("moved", e)
		}
	})
	t.Run("a request that does not say", func(t *testing.T) {
		s := openBudget(t)
		check(t, Publish(s, config(6), true, 0))
		r := req
		r.Synthetic = jobs.Unsaid
		unsaid(t, Reserve(s, &jobs.Job{ID: "undecided"}, r), "undecided")
	})
}

// A limit from before is for one of the two studies. It stops neither of them
// until it would be exceeded, and then nobody can tell.
func TestEarlierLimits(t *testing.T) {
	for part, config := range map[string]func(string, int) Config{
		"study": func(key string, n int) Config { return Config{Studies: map[string]Limits{key: {Count: n}}} },
		"channel": func(key string, n int) Config {
			return Config{Channels: map[string]Limits{key + "/c": {Count: n}}}
		},
	} {
		t.Run(part, func(t *testing.T) {
			s := openBudget(t)
			unsaid(t, Publish(s, config("s", 1), true, 0), "額度上限 s")
			old := config("s", 1)
			old.Schema, old.Version, old.Prices = "ariadne.budget/v1", 1, map[string]int64{"c/call": 6}
			check(t, s.Locked(func() error { return s.SaveLocked("budget/v1.json", old) }))
			for name, study := range kinds {
				check(t, Reserve(s, &jobs.Job{ID: name}, of(study)))
				unsaid(t, Reserve(s, &jobs.Job{ID: name + "-2"}, of(study)), "budget/v1.json")
				channel := map[string]string{"channel": "c"}[part]
				if st, e := Status(s, study, channel); e != nil || st.Count != 1 || st.Limits != (Limits{}) {
					t.Fatal("shows a limit that may be of the other study", st, e)
				}
			}
			changed := config("s", 3)
			changed.Prices = old.Prices
			unsaid(t, Publish(s, changed, true, 1), "額度上限 s")
			// It can stay as it is while something else changes.
			next := config("s", 1)
			next.Prices = map[string]int64{"c/call": 5}
			check(t, Publish(s, next, true, 1))
			for key, l := range config("s@real", 2).Studies {
				next.Studies[key] = l
			}
			for key, l := range config("s@real", 2).Channels {
				next.Channels[key] = l
			}
			check(t, Publish(s, next, true, 2))
			check(t, Reserve(s, &jobs.Job{ID: "real-2"}, of(kinds["real"])))
			if e := Reserve(s, &jobs.Job{ID: "real-3"}, of(kinds["real"])); !errors.Is(e, ErrLimit) {
				t.Fatal(e)
			}
			unsaid(t, Reserve(s, &jobs.Job{ID: "synthetic-2"}, of(kinds["synthetic"])), "budget/v3.json")
		})
	}
}

// A use from before counts for the study of its task. If that does not say the
// kind either, it is in the way of both studies, but only at their limit.
func TestEarlierUses(t *testing.T) {
	for _, known := range []bool{true, false} {
		t.Run(map[bool]string{true: "task says", false: "nothing says"}[known], func(t *testing.T) {
			s := openBudget(t)
			wire(s, req)
			check(t, Publish(s, Config{Prices: map[string]int64{"c/call": 6}, Studies: map[string]Limits{"s@synthetic": {Count: 2}, "s@real": {Count: 2}}}, true, 0))
			check(t, s.Locked(func() error {
				return s.Task(jobs.Task{ID: "t", Study: "s", Synthetic: jobs.Synthetic, Channel: "c"})
			}))
			j, e := s.Dispatch(model("old"))
			check(t, e)
			unsay(t, s, authority(j.ID))
			if !known {
				unsay(t, s, "tasks/t/task.json")
			}
			for name, study := range kinds {
				check(t, Reserve(s, &jobs.Job{ID: name}, of(study)))
				count := 1
				if known && study.Synthetic {
					count = 2
				}
				if st, e := Status(s, study, ""); e != nil || st.Count != count {
					t.Fatal(name, st, e)
				}
				e := Reserve(s, &jobs.Job{ID: name + "-2"}, of(study))
				switch {
				case !known:
					unsaid(t, e, authority(j.ID))
				case study.Synthetic && !errors.Is(e, ErrLimit), !study.Synthetic && e != nil:
					t.Fatal(name, e)
				}
			}
			check(t, s.Recover()) // both can still be read
		})
	}
}

// Limits that are gone do not bring back the ones before.
func TestLostLimits(t *testing.T) {
	for _, lost := range [][]string{{"budget/v2.json"}, {"budget/v1.json", "budget/v2.json"}} {
		s := openBudget(t)
		check(t, Publish(s, config(6), true, 0))
		strict := config(6)
		strict.Studies = map[string]Limits{"s@synthetic": {Count: 1}}
		check(t, Publish(s, strict, true, 1))
		check(t, Reserve(s, &jobs.Job{ID: "one"}, of(kinds["synthetic"])))
		for _, name := range lost {
			check(t, s.Root.Remove(name))
		}
		for range 2 { // the first look mends nothing
			if _, e := Current(s); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), "budget/v2.json") {
				t.Fatal(lost, e)
			}
		}
		if e := Reserve(s, &jobs.Job{ID: "two"}, of(kinds["synthetic"])); !errors.Is(e, jobs.ErrUnverified) {
			t.Fatal(lost, e)
		}
	}
}

// Without the shortcut nobody knows which limits were the last ones. Only a
// workspace from before the limits said that it is there goes on without it.
func TestLostShortcut(t *testing.T) {
	const name = "budget/prices.json"
	for what, damage := range map[string]func(*jobs.Store) error{
		"gone":            func(s *jobs.Store) error { return s.Root.Remove(name) },
		"null":            func(s *jobs.Store) error { return s.Root.WriteFile(name, []byte("null"), 0600) },
		"half":            func(s *jobs.Store) error { return s.Root.WriteFile(name, []byte(`{"schema`), 0600) },
		"with the limits": func(s *jobs.Store) error { return errors.Join(s.Root.Remove(name), s.Root.Remove("budget/v3.json")) },
		"far behind": func(s *jobs.Store) error {
			return s.Root.WriteFile(name, []byte(`{"schema":"ariadne.budget/v1","version":1}`), 0600)
		},
	} {
		s := openBudget(t)
		for base := range 3 {
			check(t, Publish(s, config(6), true, base))
		}
		check(t, damage(s))
		for range 2 {
			if _, e := Current(s); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), name) {
				t.Error(what, e)
			}
		}
		if e := Publish(s, config(6), true, 3); !errors.Is(e, jobs.ErrUnverified) {
			t.Error(what, e)
		}
	}
	s := openBudget(t)
	check(t, Publish(s, config(6), true, 0))
	check(t, s.Root.WriteFile(name, []byte("null"), 0600))
	if _, e := Current(s); !errors.Is(e, jobs.ErrUnverified) {
		t.Fatal("nothing tells whether there was another", e)
	}
	raw, e := s.Root.ReadFile("budget/v1.json")
	check(t, e)
	earlier := bytes.Replace(raw, []byte(`,"listed":true`), nil, 1)
	if bytes.Equal(earlier, raw) {
		t.Fatal(string(raw))
	}
	check(t, s.Root.WriteFile("budget/v1.json", earlier, 0600))
	check(t, s.Root.Remove(name))
	if c, e := Current(s); e != nil || c.Version != 1 {
		t.Fatal("from before", c, e)
	}
	check(t, Publish(s, config(6), true, 1))
}

// After a loss the researcher states the limits again. What nobody has stated since
// is not known, which is not the same as no limit.
func TestRepublish(t *testing.T) {
	const v1, v2, v3, short = "budget/v1.json", "budget/v2.json", "budget/v3.json", "budget/prices.json"
	for what, x := range map[string]struct {
		gone []string
		want jobs.Loss
		says string
	}{
		"the last ones":  {[]string{v2, v3}, jobs.Loss{Last: 3, Missing: []int{2, 3}}, "第 2、3 版遗失或读不懂（" + v2 + "、" + v3 + "）"},
		"one between":    {[]string{v2}, jobs.Loss{Last: 3, Missing: []int{2}}, "第 2 版"},
		"the shortcut":   {[]string{short}, jobs.Loss{Last: 3, List: short}, short + " 遗失、读不懂或已过时，第 3 版之后可能还有"},
		"both":           {[]string{short, v3}, jobs.Loss{Last: 2, List: short}, "第 2 版之后可能还有"},
		"half of a file": {nil, jobs.Loss{Last: 3, Missing: []int{3}}, "第 3 版"},
	} {
		t.Run(what, func(t *testing.T) {
			s := openBudget(t)
			both := config(6)
			both.Studies["s@real"] = Limits{Count: 1}
			for base := range 3 {
				check(t, Publish(s, both, true, base))
			}
			check(t, Reserve(s, &jobs.Job{ID: "one"}, of(kinds["synthetic"])))
			for _, name := range x.gone {
				check(t, s.Root.Remove(name))
			}
			if x.gone == nil {
				check(t, s.Root.WriteFile(v3, []byte("{"), 0600))
			}
			var lost *jobs.Loss
			_, e := Current(s)
			x.want.Of, x.want.Dir = "额度与价格", "budget"
			if !errors.As(e, &lost) || !reflect.DeepEqual(lost, &x.want) || !strings.Contains(e.Error(), x.want.Of) || !strings.Contains(e.Error(), x.says) {
				t.Fatalf("%+v %v", lost, e)
			}
			next := config(6)
			if e := Republish(s, next, false, lost.Last); !errors.Is(e, jobs.ErrConflict) {
				t.Fatal("not confirmed", e)
			}
			for base := range 5 {
				if e := Publish(s, next, true, base); e == nil {
					t.Fatal("published over it", base)
				}
				if base != lost.Last {
					if e := Republish(s, next, true, base); !errors.Is(e, jobs.ErrConflict) {
						t.Fatal("from another version", base, e)
					}
				}
			}
			// Cut off before its file is there, it has not happened.
			s.Fault = func(at string) error {
				if at == "price-version" {
					return errors.New("cut")
				}
				return nil
			}
			if e := Republish(s, next, true, lost.Last); e == nil {
				t.Fatal("not cut")
			}
			s.Fault = nil
			version := fmt.Sprintf("budget/v%d.json", lost.Last+1)
			raw, e := s.Root.ReadFile(version)
			check(t, e)
			check(t, s.Root.Remove(version))
			if _, e := Current(s); !errors.Is(e, jobs.ErrUnverified) {
				t.Fatal("forgot the loss", e)
			}
			// Cut off after it, it has.
			check(t, s.Root.WriteFile(version, raw, 0600))
			c, e := Current(s)
			check(t, e)
			x.want.Of, x.want.Dir = "", ""
			if c.Version != lost.Last+1 || !reflect.DeepEqual(c.Repaired, &x.want) {
				t.Fatalf("%+v", c)
			}
			if e := Republish(s, next, true, c.Version); !errors.Is(e, jobs.ErrConflict) {
				t.Fatal("nothing is missing", e)
			}
			// What was used before still counts: 6 of 10.
			if e := Reserve(s, &jobs.Job{ID: "two"}, of(kinds["synthetic"])); !errors.Is(e, ErrLimit) {
				t.Fatal(e)
			}
			// The other study had a limit that nobody has stated again.
			for base := c.Version; base < c.Version+2; base++ {
				if e := Reserve(s, &jobs.Job{ID: "real"}, of(kinds["real"])); !errors.Is(e, ErrUnsaid) || !errors.Is(e, jobs.ErrUnverified) {
					t.Fatal(e)
				}
				check(t, Publish(s, next, true, base))
			}
			next.Studies["s@real"] = Limits{}
			check(t, Publish(s, next, true, c.Version+2))
			if c, e = Current(s); e != nil || c.Repaired != nil || c.Unsaid(kinds["real"]) || !c.Unsaid(refs.Study{ID: "another"}) {
				t.Fatalf("%+v %v", c, e)
			}
			check(t, Reserve(s, &jobs.Job{ID: "real"}, of(kinds["real"])))
			// Another loss is one again.
			check(t, s.Root.Remove("budget/v1.json"))
			if _, e := Current(s); !errors.Is(e, jobs.ErrUnverified) {
				t.Fatal(e)
			}
		})
	}
}

// Limits that were cut off between the two files hold, whether they were the first
// or not.
func TestLimitsCutOff(t *testing.T) {
	s, cut := openBudget(t), errors.New("cut")
	for base := range 3 {
		s.Fault = func(at string) error {
			if at == "price-version" {
				return cut
			}
			return nil
		}
		if e := Publish(s, config(int64(base)), true, base); !errors.Is(e, cut) {
			t.Fatal(e)
		}
		s.Fault = nil
		if c, e := Current(s); e != nil || c.Version != base+1 {
			t.Fatal(base, c, e)
		}
		if e := Publish(s, config(9), true, base); !errors.Is(e, jobs.ErrConflict) {
			t.Fatal(e)
		}
	}
	// The first one can also end before there are any.
	s = openBudget(t)
	check(t, s.Locked(func() error { return s.SaveLocked("budget/prices.json", Config{Schema: "ariadne.budget/v1"}) }))
	if c, e := Current(s); e != nil || c.Version != 0 {
		t.Fatal(c, e)
	}
	check(t, Publish(s, config(6), true, 0))
}
