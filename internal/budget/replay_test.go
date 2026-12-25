package budget

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func check(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func openBudget(t *testing.T) *jobs.Store {
	root, e := os.OpenRoot(t.TempDir())
	check(t, e)
	t.Cleanup(func() { root.Close() })
	return &jobs.Store{Root: root}
}

func config(n int64) Config {
	return Config{Prices: map[string]int64{"c/call": n}, Studies: map[string]Limits{"s@synthetic": {Cost: 10}}}
}

func wire(s *jobs.Store, r Request) {
	s.InitializeMetering = func() error { return Initialize(s) }
	s.RepairMetering = func() error { return Repair(s) }
	s.Reserve = func(j *jobs.Job) error { return Reserve(s, j, r) }
	s.Release = func(j *jobs.Job) error { return Release(s, j) }
	s.Charge = func(j *jobs.Job, k string, n int64) error { return Charge(s, j, k, n) }
}

func model(id string) jobs.Binding {
	return jobs.Binding{RequestID: id, TaskID: "t", StepKey: id, OriginStep: id, Kind: "model_turn", ContextID: "c", ContextSHA256: "hash", Executor: "fake", GrantIDs: []string{"g"}}
}

var req = Request{Study: "s", Synthetic: jobs.Synthetic, Channel: "c", Grant: "g", Price: "c/call", Seconds: 3}

func TestCommitmentRecovery(t *testing.T) {
	for _, state := range []string{"running", "lost", "unknown", "settled"} {
		for _, damage := range []string{"missing", "broken"} {
			t.Run(state+"/"+damage, func(t *testing.T) {
				s := openBudget(t)
				wire(s, req)
				check(t, Publish(s, config(6), true, 0))
				j, e := s.Dispatch(model("first"))
				check(t, e)
				check(t, s.Accept(j.ID, "p"))
				if s.Settle(j.ID, "p", 6) == nil {
					t.Fatal("early usage")
				}
				switch state {
				case "lost":
					check(t, s.Lost(j.ID))
				case "unknown", "settled":
					check(t, s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"}))
					if state == "settled" {
						for range 2 {
							check(t, s.Settle(j.ID, "p", 6))
						}
					}
				}
				j, e = s.Get(j.ID)
				check(t, e)
				path := file(j.ID)
				b, e := s.Root.ReadFile(path)
				check(t, e)
				if damage == "missing" {
					check(t, s.Root.Remove(path))
				} else {
					check(t, s.Root.WriteFile(path, []byte("{"), 0600))
				}
				otherRoot, e := os.OpenRoot(s.Root.Name())
				check(t, e)
				defer otherRoot.Close()
				other := &jobs.Store{Root: otherRoot}
				check(t, Publish(other, config(1), true, 1))
				for range 2 {
					status, e := Status(other, refs.Study{ID: "s", Synthetic: true}, "c")
					check(t, e)
					if status.Consumed+status.Committed != 6 || status.Count != 1 {
						t.Fatal(status)
					}
					got, e := other.Get(j.ID)
					check(t, e)
					if got.CostState != j.CostState || got.Exec != j.Exec {
						t.Fatal("state changed")
					}
					fixed, e := otherRoot.ReadFile(path)
					check(t, e)
					if !bytes.Equal(fixed, b) {
						t.Fatal("projection")
					}
				}
				check(t, Publish(other, config(6), true, 2))
				if e = Reserve(other, &jobs.Job{ID: "second"}, req); !errors.Is(e, ErrLimit) {
					t.Fatal("lost charge", e)
				}
			})
		}
	}
}

func TestBrokenCommitment(t *testing.T) {
	for _, bad := range []string{"missing", "broken", "study", "channel", "grant", "metering"} {
		t.Run(bad, func(t *testing.T) {
			s := openBudget(t)
			wire(s, req)
			check(t, Publish(s, config(6), true, 0))
			check(t, s.Locked(func() error { return s.Task(jobs.Task{ID: "t", Study: "s", Synthetic: jobs.Synthetic, Channel: "c"}) }))
			j, e := s.Dispatch(model("first"))
			check(t, e)
			v, e := lookup(s, j.ID)
			check(t, e)
			name, blamed := authority(j.ID), j.ID
			switch bad {
			case "metering":
				blamed = meteringFile
				check(t, s.Root.Remove(meteringFile))
			case "missing":
				check(t, s.Root.Remove(name))
			case "broken":
				check(t, s.Root.WriteFile(name, []byte("{"), 0600))
			default:
				switch bad {
				case "study":
					v.Study = "another"
				case "channel":
					v.Channel = "other"
				case "grant":
					v.Grant = "other"
				}
				check(t, s.SaveLocked(name, v))
			}
			e = Reserve(s, &jobs.Job{ID: "second"}, req)
			if e == nil || !strings.Contains(e.Error(), blamed) {
				t.Fatal(e)
			}
			t.Log(e)
		})
	}
}

func TestCommitmentBoundaries(t *testing.T) {
	for _, pt := range []string{"commitment-reserved", "cost-reserved", "commitment-settled", "commitment-released"} {
		t.Run(pt, func(t *testing.T) {
			s := openBudget(t)
			wire(s, req)
			check(t, Publish(s, config(6), true, 0))
			stop := errors.New("interrupted")
			s.Fault = func(x string) error {
				if x == pt {
					return stop
				}
				return nil
			}
			j, e := s.Dispatch(model("first"))
			switch pt {
			case "commitment-settled":
				check(t, e)
				check(t, s.Accept(j.ID, "p"))
				check(t, s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"}))
				e = s.Settle(j.ID, "p", 6)
			case "commitment-released":
				check(t, e)
				check(t, s.Lost(j.ID))
				e = s.Resolve(j.ID, jobs.Resolution{Outcome: "abandoned"})
			}
			if !errors.Is(e, stop) {
				t.Fatal(e)
			}
			s.Fault = nil
			for range 2 {
				check(t, s.Recover())
			}
			j, e = s.Get(jobs.ID("first"))
			check(t, e)
			v, e := lookup(s, j.ID)
			check(t, e)
			if pt == "commitment-settled" {
				if j.Cost != 6 || v.Settled.Usage["p"] != 6 {
					t.Fatal("not reconciled", j.Cost, v.State)
				}
				check(t, s.Settle(j.ID, "p", 6))
			} else if v.State != Released {
				t.Fatal(v.State)
			}
		})
	}
}

func TestCurrentPrice(t *testing.T) {
	for _, mode := range []string{"raised", "removed", "confirm-again"} {
		t.Run(mode, func(t *testing.T) {
			s := openBudget(t)
			wire(s, req)
			c := config(6)
			c.Studies = nil
			check(t, Publish(s, c, true, 0))
			j, e := s.Dispatch(model("one"))
			check(t, e)
			check(t, s.Locked(func() error { _, e := Check(s, j, req); return e }))
			c.Prices["c/call"] = 11
			if mode == "removed" {
				delete(c.Prices, "c/call")
			}
			check(t, Publish(s, c, true, 1))
			if _, e = Check(s, j, req); !errors.Is(e, jobs.ErrBudget) {
				t.Fatal(e)
			}
			if mode == "confirm-again" {
				r := req
				r.Price = "unknown"
				wire(s, r)
				x, e := s.Dispatch(model("confirm"))
				check(t, e)
				for _, n := range []int64{6, 11} {
					check(t, Confirm(s, x.ID, n, true))
				}
				x, e = s.ContinueExternal(x.ID, func(j *jobs.Job) error { return s.Accept(j.ID, "new") })
				check(t, e)
				v, e := lookup(s, x.ID)
				check(t, e)
				if v.Amount != 11 {
					t.Fatal(v.Amount)
				}
			}
		})
	}
}

func TestPriceWriter(t *testing.T) {
	dir := os.Getenv("R12_PRICE")
	if dir == "" {
		return
	}
	root, e := os.OpenRoot(dir)
	check(t, e)
	defer root.Close()
	s := &jobs.Store{Root: root, Fault: func(pt string) error {
		if pt == os.Getenv("R12_POINT") {
			if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
				return err
			}
			// Keep a timer live until SIGKILL arrives. A bare select can
			// trigger Go's deadlock detector before the kernel delivers it.
			<-time.After(10 * time.Second)
			return errors.New("SIGKILL did not terminate child")
		}
		return nil
	}}
	old, e := Current(s)
	check(t, e)
	if old.Version != 1 {
		t.Fatal("wrong base")
	}
	if os.Getenv("R12_POINT") == "limit" {
		old.Studies["s@synthetic"] = Limits{Cost: 5}
	} else {
		old.Prices["c/call"] = 9
	}
	fmt.Println("ready")
	var goOn string
	fmt.Scanln(&goOn)
	if e = Publish(s, old, true, 1); errors.Is(e, jobs.ErrConflict) {
		os.Exit(23)
	}
	check(t, e)
}

func TestPricePublication(t *testing.T) {
	for _, pt := range []string{"limit", "price", "price-half", "price-rename", "price-version", "empty", "partial", "gap"} {
		t.Run(pt, func(t *testing.T) {
			s := openBudget(t)
			check(t, Publish(s, config(6), true, 0))
			start := func(mode string) func() int {
				c := exec.Command(os.Args[0], "-test.run=^TestPriceWriter$")
				c.Env = append(os.Environ(), "R12_PRICE="+s.Root.Name(), "R12_POINT="+mode)
				in, e := c.StdinPipe()
				check(t, e)
				out, e := c.StdoutPipe()
				check(t, e)
				check(t, c.Start())
				t.Cleanup(func() {
					if c.ProcessState == nil {
						c.Process.Kill()
						c.Wait()
					}
				})
				var line string
				_, e = fmt.Fscanln(out, &line)
				check(t, e)
				if line != "ready" {
					t.Fatal(line)
				}
				return func() int { fmt.Fprintln(in, "go"); in.Close(); c.Wait(); return c.ProcessState.ExitCode() }
			}
			switch pt {
			case "partial", "empty", "gap":
				path := "budget/v2.json"
				b := []byte("{")
				if pt == "empty" {
					b = nil
				}
				if pt == "gap" {
					path = "budget/v3.json"
				}
				check(t, s.Root.WriteFile(path, b, 0600))
				if _, e := Current(s); e == nil || !strings.Contains(e.Error(), "v2.json") {
					t.Fatal(e)
				}
				return
			case "price", "limit":
				a := start(pt)
				b := start(map[string]string{"price": "limit", "limit": "price"}[pt])
				if a() != 0 || b() != 23 {
					t.Fatal("stale write")
				}
			default:
				if start(pt)() != -1 {
					t.Fatal("not killed")
				}
				// It was confirmed, so whoever comes next goes on with it.
				if v, e := Current(s); e != nil || v.Version != 2 || v.Prices["c/call"] != 9 {
					t.Fatal(v, e)
				}
			}
			b, e := s.Root.ReadFile("budget/v2.json")
			check(t, e)
			v, e := Current(s)
			check(t, e)
			if v.Version != 2 {
				t.Fatal(v.Version)
			}
			if e = Publish(s, config(20), true, 1); !errors.Is(e, jobs.ErrConflict) {
				t.Fatal(e)
			}
			after, e := s.Root.ReadFile("budget/v2.json")
			check(t, e)
			if !bytes.Equal(b, after) {
				t.Fatal("overwritten")
			}
		})
	}
}

func TestThousandCommitments(t *testing.T) {
	s := openBudget(t)
	check(t, Initialize(s))
	check(t, s.Locked(func() error { return s.Task(jobs.Task{ID: "t", Study: "s", Synthetic: jobs.Synthetic, Channel: "c"}) }))
	for i := range 1000 {
		b := model(fmt.Sprintf("history-%03d", i))
		id := jobs.ID(b.RequestID)
		v := Commitment{Request: req, JobID: id, Schema: "ariadne.commitment/v1", Amount: 3, State: Settled, Start: time.Now().UTC()}
		v.Settled.Seconds = 1
		v.Settled.Usage = map[string]int64{"provider": 3}
		j := jobs.Job{Schema: "ariadne.job/v1", ID: id, Binding: b, Exec: "exited", Outcome: "succeeded", CostState: "settled", Cost: 3, Usage: v.Settled.Usage}
		for path, x := range map[string]any{authority(id): v, file(id): projection(v), "jobs/" + id + "/job.json": j} {
			b, e := json.Marshal(x)
			check(t, e)
			check(t, s.Root.MkdirAll(path[:strings.LastIndex(path, "/")], 0700))
			check(t, s.Root.WriteFile(path, b, 0600))
		}
	}
	r := req
	r.Price = ""
	// Each process goes through all work once, to learn which versions it used.
	if all, e := s.Uses(); e != nil || len(all.Unread)+len(all.Unpriced) > 0 {
		t.Fatal(len(all.Unread), len(all.Unpriced), e) // those are read again each time
	}
	// Another program can hold up one of these on a busy machine, but not all.
	best := time.Hour
	for i := 0; i < 5 && best > time.Second; i++ {
		start := time.Now()
		check(t, s.Locked(func() error { return Reserve(s, &jobs.Job{ID: fmt.Sprint("final-", i)}, r) }))
		best = min(best, time.Since(start))
	}
	t.Log("1000", best)
	if best > time.Second {
		t.Fatal(best)
	}
}
