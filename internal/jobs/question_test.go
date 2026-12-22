package jobs

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

type questionFixture struct {
	*Store
	asked                               *Job
	next                                Binding
	checks, reserves, releases, started int
}

func (f *questionFixture) run(j *Job) error {
	f.started++
	return errors.Join(f.Accept(j.ID, "p"), f.FinishExternal(j.ID, Receipt{Outcome: "succeeded"}), f.Settle(j.ID, "p", 0))
}
func question(t *testing.T) *questionFixture {
	t.Helper()
	f := &questionFixture{Store: setup(t)}
	j, e := f.ExecuteExternal(turn("one"), f.run)
	must(t, e)
	f.asked, f.started = j, 0
	f.Check = func(*Job) error { f.checks++; return nil }
	f.Reserve = func(*Job) error { f.reserves++; return nil }
	f.Release = func(*Job) error { f.releases++; return nil }
	f.next = turn("two")
	f.next.ContextID, f.next.ContextSHA256 = "", ""
	return f
}
func (f *questionFixture) events(t *testing.T, id string) []Event {
	t.Helper()
	all, e := f.Read(&Cursor{})
	must(t, e)
	var out []Event
	for _, v := range all {
		if v.JobID == id {
			out = append(out, v)
		}
	}
	return out
}
func types(list []Event) string {
	var out []string
	for _, v := range list {
		out = append(out, v.Type)
	}
	return strings.Join(out, ",")
}

func TestAwaitResearcher(t *testing.T) {
	f := question(t)
	var j *Job
	for range 2 {
		var e error
		j, e = f.AwaitResearcher(f.next, f.asked.ID, nil)
		must(t, e)
		must(t, f.Recover())
	}
	if j.Exec != "registered" || j.Waiting != "researcher_input" || j.ContextSHA256 != "" || j.CostState != "" || f.checks+f.reserves+f.started != 0 {
		t.Fatal(j.Exec, j.Waiting, j.CostState, f.checks, f.reserves, f.started)
	}
	list := f.events(t, j.ID)
	if types(list) != "researcher_asked,registered" || !strings.Contains(string(list[0].Data), f.asked.ID) {
		t.Fatal(types(list), string(list[0].Data))
	}
	b := f.next
	b.ContextID, b.ContextSHA256, b.Args = "ctx-two", sum([]byte("answer")), json.RawMessage(`{"n":1}`)
	for range 2 {
		got, e := f.AwaitResearcher(b, f.asked.ID, f.run)
		must(t, e)
		if got.ID != j.ID || got.Outcome != "succeeded" || got.ContextSHA256 != b.ContextSHA256 || string(got.Args) != string(b.Args) {
			t.Fatal(got)
		}
		must(t, f.Recover())
	}
	if f.checks != 1 || f.reserves != 1 || f.started != 1 {
		t.Fatal(f.checks, f.reserves, f.started)
	}
	if got := types(f.events(t, j.ID)); got != "researcher_asked,registered,researcher_answered,reserved,intent,started,exited,settled" {
		t.Fatal(got)
	}
	b.ContextSHA256 = sum([]byte("other"))
	if _, e := f.AwaitResearcher(b, f.asked.ID, f.run); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
}

func TestAwaitResearcherEnds(t *testing.T) {
	for _, how := range []string{"stop", "revoke", "refused", "budget", "paused"} {
		t.Run(how, func(t *testing.T) {
			f := question(t)
			j, e := f.AwaitResearcher(f.next, f.asked.ID, nil)
			must(t, e)
			b := f.next
			b.ContextID, b.ContextSHA256, b.Args = "ctx-two", sum(nil), json.RawMessage(`{"n":1}`)
			switch how {
			case "stop":
				must(t, f.Control(j.ID, "stop"))
			case "revoke":
				must(t, f.change(j.ID, func(j *Job) error { return f.RevokeLocked(j, "withdrawn") }))
			case "refused":
				f.Check = func(*Job) error { return os.ErrPermission }
			case "budget":
				f.Reserve = func(*Job) error { return ErrBudget }
			case "paused":
				f.Check = func(*Job) error { return ErrRisk }
			}
			must(t, f.Recover())
			got, e := f.AwaitResearcher(b, f.asked.ID, f.run)
			if (how == "refused") != errors.Is(e, os.ErrPermission) {
				t.Fatal(e)
			}
			got, e = f.Get(j.ID)
			must(t, e)
			want := map[string]string{"stop": "abandoned/abandoned/", "revoke": "exited/blocked/", "refused": "exited/blocked/", "budget": "registered//budget_confirm", "paused": "registered//paused"}[how]
			if s := got.Exec + "/" + got.Outcome + "/" + string(got.Waiting); s != want || f.started != 0 {
				t.Fatal(s, f.started)
			}
			if how != "budget" && how != "paused" {
				return
			}
			// The answer is bound. The same one is a retry, another one is refused.
			if same, e := f.AwaitResearcher(b, f.asked.ID, f.run); e != nil || same.ID != j.ID || f.started != 0 {
				t.Fatal(e)
			}
			for _, edit := range []func(*Binding){
				func(b *Binding) { b.ContextID = "ctx-other" },
				func(b *Binding) { b.ContextSHA256 = sum([]byte("other")) },
				func(b *Binding) { b.Args = json.RawMessage(`{"n":2}`) },
				func(b *Binding) { b.Args = nil },
			} {
				other := b
				edit(&other)
				if _, e := f.AwaitResearcher(other, f.asked.ID, f.run); !errors.Is(e, ErrConflict) {
					t.Fatal(e)
				}
			}
		})
	}
}

func TestAwaitResearcherInterrupted(t *testing.T) {
	for _, at := range []string{"step-synced", "request-synced", "before-registered", "registered-synced", "registered", "researcher_answered", "cost-reserved", "issued", "reserved"} {
		t.Run(at, func(t *testing.T) {
			f := question(t)
			f.Fault = func(name string) error {
				if name == at {
					return os.ErrDeadlineExceeded
				}
				return nil
			}
			j, e := f.AwaitResearcher(f.next, f.asked.ID, nil)
			b := f.next
			b.ContextID, b.ContextSHA256 = "ctx-two", sum(nil)
			answered := e == nil
			if answered {
				_, e = f.AwaitResearcher(b, f.asked.ID, f.run)
			}
			if !errors.Is(e, os.ErrDeadlineExceeded) {
				t.Fatal(e)
			}
			f.Fault = nil
			must(t, f.Recover())
			j, e = f.Get(ID(b.RequestID))
			must(t, e)
			if answered {
				// The same rule as the other waits: an interrupted dispatch ends.
				if j.Exec != "abandoned" || f.releases != 1 || f.started != 0 {
					t.Fatal(j.Exec, f.releases)
				}
				return
			}
			if j.Waiting != "researcher_input" || f.reserves != 0 {
				t.Fatal(j.Exec, j.Waiting)
			}
			if j, e = f.AwaitResearcher(b, f.asked.ID, f.run); e != nil || j.Outcome != "succeeded" || f.started != 1 {
				t.Fatal(j, e)
			}
		})
	}
}

func TestAwaitResearcherRefuses(t *testing.T) {
	f := question(t)
	for name, change := range map[string]func(*Binding, *string){
		"kind":    func(b *Binding, _ *string) { b.Kind = "assist" },
		"context": func(b *Binding, _ *string) { b.ContextID = "ctx-two" },
		"content": func(b *Binding, _ *string) { b.ContextSHA256 = sum(nil) },
		"task":    func(b *Binding, _ *string) { b.TaskID = "other" },
		"asked":   func(_ *Binding, asked *string) { *asked = ID("absent") },
		"step":    func(b *Binding, _ *string) { b.StepKey = "one" },
	} {
		t.Run(name, func(t *testing.T) {
			b, asked := f.next, f.asked.ID
			change(&b, &asked)
			if _, e := f.AwaitResearcher(b, asked, nil); !errors.Is(e, ErrConflict) {
				t.Fatal(e)
			}
			if _, e := f.Root.Stat("requests/two.json"); !os.IsNotExist(e) {
				t.Fatal("registered")
			}
		})
	}
}
