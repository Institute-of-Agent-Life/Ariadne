package jobs

import (
	"errors"
	"testing"
)

func turn(id string) Binding {
	return Binding{Kind: "model_turn", TaskID: "task", RequestID: id, StepKey: id, OriginStep: id, Executor: "fake", ContextID: "ctx", ContextSHA256: sum(nil)}
}

func TestExistingTask(t *testing.T) {
	for _, from := range []string{"", "original"} {
		s := setup(t)
		task := Task{ID: "task", Study: "study", Synthetic: Synthetic, Branch: "branch", Selection: "sel", Goal: "goal", Channel: "local", By: "r", ContinuesFrom: from}
		must(t, s.Locked(func() error { return s.Task(task) }))
		before, e := s.Root.ReadFile("tasks/task/task.json")
		must(t, e)
		run := func(j *Job) error {
			if e := s.Accept(j.ID, j.RequestID); e != nil {
				return e
			}
			return s.FinishExternal(j.ID, Receipt{Outcome: "succeeded"})
		}
		b := turn("one")
		parent, e := s.ExecuteExternal(b, run)
		must(t, e)
		c := Binding{Kind: "tool_call", TaskID: task.ID, Parent: parent.ID, StepKey: "tool", RequestID: "call", OriginStep: "child", Executor: "fake", CallID: "id", Tool: "describe_run", ArgumentsSHA256: sum(nil)}
		child, e := s.ExecuteExternal(c, run)
		must(t, e)
		after, e := s.Root.ReadFile("tasks/task/task.json")
		must(t, e)
		if string(before) != string(after) || child.Parent != parent.ID || child.OriginStep != c.OriginStep || child.Outcome != "succeeded" {
			t.Fatal(child)
		}
		if _, e = s.Dispatch(c); e != nil {
			t.Fatal(e)
		}
		c.CallID = "other"
		if _, e = s.Dispatch(c); !errors.Is(e, ErrConflict) {
			t.Fatal(e)
		}
	}
}

func TestDirtyChanges(t *testing.T) {
	for _, kind := range []string{"settled", "stop_requested"} {
		t.Run(kind, func(t *testing.T) {
			s := setup(t)
			other, e := s.Dispatch(turn("other"))
			must(t, e)
			// Keep the unrelated external turn alive across the second dispatch.
			lease, e := s.lock(other.dir()+"run.lock", true)
			must(t, e)
			defer lease.Close()
			j, e := s.Dispatch(turn("first"))
			must(t, e)
			must(t, s.Accept(j.ID, "source"))
			calls := 0
			s.Charge = func(*Job, string, int64) error { calls++; return nil }
			if kind == "settled" {
				must(t, s.FinishExternal(j.ID, Receipt{Outcome: "succeeded"}))
			}
			apply := func() error {
				if kind == "settled" {
					return s.Settle(j.ID, "source", 8)
				}
				return s.Control(j.ID, "stop")
			}
			crash := errors.New("after sync")
			s.Fault = func(k string) error {
				if k == kind+"-synced" {
					return crash
				}
				return nil
			}
			if !errors.Is(apply(), crash) {
				t.Fatal("fault not hit")
			}
			s.Fault = nil
			must(t, s.Control(other.ID, "stop"))
			original, e := s.Get(j.ID)
			must(t, e)
			if kind == "stop_requested" && !original.StopRequested {
				t.Error("lost stop after other write")
			}
			ch := make(chan error, 2)
			for range 2 {
				go func() { ch <- apply() }()
			}
			for range 2 {
				must(t, <-ch)
			}
			events, e := s.Read(&Cursor{})
			must(t, e)
			count := 0
			for _, v := range events {
				if v.Type == kind && v.JobID == j.ID {
					count++
				}
			}
			got, e := s.Get(j.ID)
			must(t, e)
			t.Logf("charges=%d cost=%d %s events=%d stop=%t", calls, got.Cost, kind, count, got.StopRequested)
			if count != 1 || kind == "settled" && (calls != 1 || got.Cost != 8) {
				t.Fatal("duplicate effects")
			}
		})
	}
}

func TestResolutionSources(t *testing.T) {
	cases := map[string]Resolution{
		"missing":       {Outcome: "succeeded", Artifact: "absent"},
		"blank":         {Outcome: "succeeded", ExitEvidence: "   "},
		"foreign":       {Outcome: "succeeded", ExitEvidence: "jobs/" + ID("other") + "/receipt.json"},
		"self":          {Outcome: "abandoned", NotFound: true},
		"contradiction": {Outcome: "failed", ExitEvidence: "jobs/" + ID("one") + "/receipt.json"},
	}
	for name, r := range cases {
		t.Run(name, func(t *testing.T) {
			s := setup(t)
			b := turn("one")
			b.Kind = "yuki"
			b.Yuki = &YukiBinding{Origin: "fake", Operation: "message", PayloadHash: sum(nil)}
			j, e := s.Dispatch(b)
			must(t, e)
			must(t, s.Lost(j.ID))
			for _, id := range []string{"other", "one"} {
				must(t, s.write("jobs/"+ID(id)+"/receipt.json", Receipt{JobID: ID(id), Outcome: "succeeded"}, true))
			}
			if e = s.Resolve(j.ID, r); !errors.Is(e, ErrUnverified) {
				t.Fatalf("accepted %s: %v", name, e)
			}
			retry := turn("next")
			retry.OriginStep = b.OriginStep
			if _, e = s.Dispatch(retry); !errors.Is(e, ErrConflict) {
				t.Fatal("origin reopened", e)
			}
			if e = s.Resolve(j.ID, Resolution{Outcome: "failed", AcceptRisk: true, Reason: "  "}); !errors.Is(e, ErrUnverified) {
				t.Fatal("blank risk reason accepted")
			}
			if name == "self" {
				s.Query = func(j *Job) (string, *Receipt, error) {
					if j.RequestID != "one" {
						t.Fatal(j)
					}
					return "not_found", nil, nil
				}
				must(t, s.Resolve(j.ID, r))
			} else {
				must(t, s.Resolve(j.ID, Resolution{Outcome: "failed", AcceptRisk: true, Reason: "explicit approval"}))
			}
		})
	}
}
