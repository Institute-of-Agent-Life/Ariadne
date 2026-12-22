package agent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

// at runs f once when the store reaches a stage for the nth time.
func (f *fixture) at(stage string, nth int, run func()) {
	n := 0
	f.fault = func(name string) error {
		if name == stage {
			if n++; n == nth {
				run()
			}
		}
		return nil
	}
}

// A pause or the end of the core can come after the turn was registered. The
// turn is not sent, and the task goes on from there later.
func TestHeldTurn(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"paused", "halted"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			id := f.task("held", "model/normal.json")
			var ending atomic.Bool
			f.Halt = ending.Load
			f.at("turn-launch", 2, func() {
				if how == "halted" {
					ending.Store(true)
				} else {
					must(t, f.Pause(id))
				}
			})
			f.advance(id, how, "")
			if x := f.show(id).Turns[1]; f.sent() != 1 || x.Exec != "abandoned" || x.Cost != 0 || f.show(id).Usage.Held != 0 {
				t.Fatal(f.sent(), string(encode(x)))
			}
			f.fault = nil
			ending.Store(false)
			must(t, f.Unpause(id))
			f.advance(id, "waiting", "authorization")
			answered := 0
			for _, x := range f.show(id).Turns {
				if x.Outcome == "succeeded" {
					answered++
				}
			}
			if f.sent() != answered || answered != len(f.show(id).Turns)-1 {
				t.Fatal(f.sent(), answered)
			}
		})
	}
}

// The other ways to send a turn ask the same question.
func TestHeldElsewhere(t *testing.T) {
	t.Parallel()
	t.Run("capability", func(t *testing.T) {
		t.Parallel()
		f := setup(t)
		q := f.capability("held", "capability/model_pass.json")
		f.permit("summary", actions, q.Settings)
		var ending atomic.Bool
		f.Halt = ending.Load
		f.at("turn-launch", 2, func() { ending.Store(true) })
		a, e := f.Capability(t.Context(), q)
		if e == nil && a.SamplePassed.Passed || f.sent() != 1 {
			t.Fatal(e, f.sent())
		}
	})
	for _, how := range []string{"paused", "halted"} {
		t.Run("approval/"+how, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			q := f.request("held", "model/normal.json")
			peer := f.settings("two", "model/handoff_b.json")
			peer.Model.Vendor = "other"
			f.permit("summary", append([]string{"resume_after_risk"}, actions...), q.Settings, peer)
			f.trust(q.Settings, peer)
			f.republish(func(p *policy.Policy) { p.Risks = []string{"model_call"} })
			id := f.start(q)
			st := f.advance(id, "waiting", "paused")
			checks := f.reviewed(st.Job, peer)
			var ending atomic.Bool
			f.Halt = ending.Load
			f.at("turn-launch", 1, func() {
				if how == "halted" {
					ending.Store(true)
				} else {
					must(t, f.Pause(id))
				}
			})
			if _, e := f.Approve(t.Context(), st.Job, checks, true, "已核对"); e == nil || f.sent() != 0 {
				t.Fatal(e, f.sent())
			}
			if j := f.job(st.Job); j.Exec != "abandoned" || j.Cost != 0 {
				t.Fatal(string(encode(j)))
			}
		})
	}
}

// A call that was handed out is given up if a damaged record keeps the last
// check from telling whether the task was taken over.
func TestUnreadableTakeover(t *testing.T) {
	t.Parallel()
	f := setup(t)
	id := f.task("taken", "model/normal.json")
	const broken = "takeovers/x.json"
	var call string
	f.fault = func(at string) error {
		if at != "external-delivered" || call != "" {
			return nil
		}
		list, e := f.s.Active()
		must(t, e)
		for _, j := range list {
			if j.Tool == "propose" && j.Exec == "intent" {
				call = j.ID
				must(t, f.s.Root.MkdirAll("takeovers", 0700))
				must(t, f.s.Root.WriteFile(broken, []byte("{"), 0600))
			}
		}
		return nil
	}
	if _, e := f.Advance(t.Context(), id); e == nil {
		t.Fatal("went on")
	}
	f.fault = nil
	must(t, f.s.Root.Remove(broken))
	must(t, f.s.Recover())
	if j := f.job(call); j.Exec != "abandoned" || j.CostState != "settled" || j.Cost != 0 || !j.NeverRan() || len(f.events("proposal")) != 0 {
		t.Fatal(string(encode(j)))
	}
}

// A takeover can finish after a call was handed out. The call does not run.
func TestTakenCall(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"describe_run", "propose", "preview"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			id := f.task("taken", "model/normal.json")
			var call string
			f.fault = func(at string) error {
				if at != "external-delivered" || call != "" {
					return nil
				}
				list, e := f.s.Active()
				must(t, e)
				for _, j := range list {
					if j.Tool == tool && j.Exec == "intent" {
						call = j.ID
						_, e = f.s.TakeOver("take", id, "r", policy.Local())
						must(t, e)
					}
				}
				return nil
			}
			f.advance(id, "taken_over", "")
			f.fault = nil
			j := f.job(call)
			if j.Exec != "abandoned" || j.CostState != "settled" || j.Cost != 0 || !j.NeverRan() {
				t.Fatal(string(encode(j)))
			}
			if _, e := f.s.Root.Stat(resultFile(id, call)); !os.IsNotExist(e) {
				t.Fatal("the call left a result", e)
			}
			if tool == "propose" && len(f.events("proposal")) != 0 {
				t.Fatal("a proposal was made")
			}
			n := f.sent()
			_, e := f.s.HandBack(id, jobs.Handback{TakeoverID: jobs.TakeoverID("take"), RequestID: "back", By: "r"})
			must(t, e)
			if _, e = f.Advance(t.Context(), id); e != nil && f.sent() == n {
				t.Fatal(e)
			}
		})
	}
}

// What the researcher decided at a handback reaches the next channel. Words
// that it may not read are only announced.
func TestHandoffDecisions(t *testing.T) {
	t.Parallel()
	for name, text := range map[string]string{"kept": "单位甲不恢复", "restricted": "记录 c00001 不恢复"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			q, next := f.request("first", "model/normal.json"), f.request("second", "model/handoff_b.json")
			next.Settings = f.settings("two", "model/handoff_b.json")
			f.permit("summary", actions, q.Settings, next.Settings)
			f.trust(q.Settings, next.Settings)
			id := f.start(q)
			f.advance(id, "waiting", "authorization")
			_, e := f.s.TakeOver("take", id, "r", policy.Local())
			must(t, e)
			_, e = f.s.HandBack(id, jobs.Handback{TakeoverID: jobs.TakeoverID("take"), RequestID: "back", By: "r", Exceptions: []string{text}, Open: []string{"阈值未定"}})
			must(t, e)
			n := f.sent()
			var to string
			for range 2 {
				to, e = f.Continue(id, next)
				must(t, e)
			}
			if _, e = f.Advance(t.Context(), to); e != nil && f.sent() == n {
				t.Fatal(e)
			}
			body := string(f.bodies[n])
			if said := strings.Contains(body, text); said != (name == "kept") || strings.Contains(body, "阈值未定") != said || strings.Contains(body, "内容不能提供给你") == said {
				t.Fatal(said, body)
			}
			// The copy of the words says where they come from.
			files, e := filepath.Glob(filepath.Join(f.s.Root.Name(), "tasks", to, "inputs", "*.json"))
			must(t, e)
			copies := 0
			for _, file := range files {
				data, e := os.ReadFile(file)
				must(t, e)
				has := strings.Contains(string(data), "阈值未定")
				if has != strings.Contains(string(data), `"takeover_id":"`+jobs.TakeoverID("take")+`"`) {
					t.Fatal(string(data))
				}
				if has {
					copies++
				}
			}
			if copies != map[string]int{"kept": 1}[name] {
				t.Fatal(copies)
			}
			if h, e := f.handoff(to); e != nil || len(h.Returned) != 1 || h.Returned[0].Withheld != (name == "restricted") {
				t.Fatal(h.Returned, e)
			}
		})
	}
}

// A new task never starts from a handoff that misses a decision: not while the
// source is taken over, and not if a takeover came and went meanwhile.
func TestHandoffTaken(t *testing.T) {
	t.Parallel()
	for _, when := range []string{"before", "between", "between, still held"} {
		t.Run(when, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			q, next := f.request("first", "model/normal.json"), f.request("second", "model/handoff_b.json")
			next.Settings = f.settings("two", "model/handoff_b.json")
			f.permit("summary", actions, q.Settings, next.Settings)
			f.trust(q.Settings, next.Settings)
			id := f.start(q)
			f.advance(id, "waiting", "authorization")
			take := func() {
				_, e := f.s.TakeOver("take", id, "r", policy.Local())
				must(t, e)
			}
			back := func() {
				_, e := f.s.HandBack(id, jobs.Handback{TakeoverID: jobs.TakeoverID("take"), RequestID: "back", By: "r", Exceptions: []string{"单位甲不恢复"}})
				must(t, e)
			}
			want := jobs.ErrTaken
			switch when {
			case "before":
				take()
			case "between":
				want = jobs.ErrConflict
				f.at("handoff-ready", 1, func() { take(); back() })
			default:
				f.at("handoff-ready", 1, take)
			}
			if _, e := f.Continue(id, next); !errors.Is(e, want) {
				t.Fatal(e)
			}
			f.fault = nil
			if when != "between" {
				back()
			}
			// The same request may not go on from the old summary.
			if when != "before" {
				if _, e := f.Continue(id, next); !errors.Is(e, jobs.ErrConflict) {
					t.Fatal(e)
				}
				next.RequestID = "third"
			}
			to, e := f.Continue(id, next)
			must(t, e)
			n := f.sent()
			if _, e = f.Advance(t.Context(), to); e != nil && f.sent() == n {
				t.Fatal(e)
			}
			if body := string(f.bodies[n]); !strings.Contains(body, "单位甲不恢复") {
				t.Fatal(body)
			}
		})
	}
}
