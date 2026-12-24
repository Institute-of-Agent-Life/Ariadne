package jobs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

func (s *Store) tasks(t *testing.T, list ...Task) {
	t.Helper()
	for _, x := range list {
		must(t, s.Locked(func() error { return s.Task(x) }))
	}
}

func TestTakeover(t *testing.T) {
	s := setup(t)
	at := func(id, branch, selection, from string) Task {
		return Task{ID: id, Study: "study", Synthetic: Synthetic, Branch: branch, Selection: selection, Goal: "goal", Channel: "local", By: "r", ContinuesFrom: from}
	}
	s.tasks(t, at("task", "main", "sel", ""), at("next", "side", "", "task"), at("same", "main", "sel", ""), at("other", "main", "sel-2", ""), at("side", "side", "", ""))
	done := func(j *Job) error {
		return errors.Join(s.Accept(j.ID, "p"), s.FinishExternal(j.ID, Receipt{Outcome: "succeeded"}), s.Settle(j.ID, "p", 0))
	}
	send := func(task, request, executor string) (*Job, error) {
		b := turn(request)
		b.TaskID, b.Executor = task, executor
		return s.ExecuteExternal(b, done)
	}
	first, e := send("task", "first", "model")
	must(t, e)
	q := turn("asked")
	q.ContextID, q.ContextSHA256, q.Executor = "", "", "model"
	waiting, e := s.AwaitResearcher(q, first.ID, nil)
	must(t, e)

	var held Takeover
	for range 2 {
		held, e = s.TakeOver("take", "task", "r", "researcher")
		must(t, e)
	}
	if held.Branch != "main" || held.Selection != "sel" || !slices.Equal(held.Jobs, []string{waiting.ID}) || held.Step == 0 {
		t.Fatalf("%+v", held)
	}
	if j, e := s.Get(waiting.ID); e != nil || j.Outcome != "abandoned" {
		t.Fatal(j, e)
	}
	for request, by := range map[string][2]string{"take": {"task", "another"}, "again": {"task", "r"}} {
		if _, e = s.TakeOver(request, by[0], by[1], "researcher"); !errors.Is(e, ErrConflict) {
			t.Error(request, e)
		}
	}
	for i, c := range []struct {
		task, executor string
		held           bool
	}{{"task", "model", true}, {"next", "model", true}, {"same", "model", true}, {"other", "model", false}, {"side", "model", false}, {"task", "researcher", false}} {
		j, e := send(c.task, "held-"+string(rune('a'+i)), c.executor)
		if c.held != errors.Is(e, ErrTaken) || !c.held && (e != nil || j.Outcome != "succeeded") {
			t.Error(c, e)
		}
		if got, e := s.Get(ID("held-" + string(rune('a'+i)))); e != nil || got.Executed == c.held || c.held && got.Outcome != "blocked" {
			t.Error(c, got, e)
		}
	}
	back := Handback{TakeoverID: held.ID, RequestID: "back", By: "r", Exceptions: []string{"c1"}}
	for range 2 {
		b, e := s.HandBack("task", back)
		if e != nil || b.At == "" || b.Next == nil {
			t.Fatal(b, e)
		}
	}
	back.Exceptions = nil
	if _, e = s.HandBack("task", back); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if _, e = send("task", "after", "model"); e != nil {
		t.Fatal(e)
	}
	// What was refused or stopped does not come back, and a late retry of the
	// takeover neither holds the scope again nor stops anything.
	if j, e := s.Get(ID("held-a")); e != nil || j.Outcome != "blocked" {
		t.Fatal(j, e)
	}
	late, e := s.TakeOver("take", "task", "r", "researcher")
	must(t, e)
	if list, e := s.Takeovers(); e != nil || len(list) != 0 || late.ID != held.ID {
		t.Fatal(list, e)
	}
}

// A takeover that cannot be read keeps everything closed.
func TestDamagedTakeover(t *testing.T) {
	edit := func(f func(*Takeover)) func([]byte) []byte {
		return func(b []byte) []byte {
			var x Takeover
			must(t, json.Unmarshal(b, &x))
			f(&x)
			return raw(x)
		}
	}
	text := func(s string) func([]byte) []byte { return func([]byte) []byte { return []byte(s) } }
	for name, change := range map[string]func([]byte) []byte{
		"cut": text(`{"schema":`), "empty": text(`{}`), "other": text(`{"schema":"ariadne.takeover/v1","takeover_id":"take-x","task_id":"task"}`),
		"no study":      edit(func(x *Takeover) { x.Study = "" }),
		"other kind":    edit(func(x *Takeover) { x.Synthetic = Real }),
		"no kind":       edit(func(x *Takeover) { x.Synthetic = Unsaid }),
		"no branch":     edit(func(x *Takeover) { x.Branch = "" }),
		"new selection": edit(func(x *Takeover) { x.Selection = "sel-2" }),
		"new task":      edit(func(x *Takeover) { x.TaskID = "side" }),
	} {
		s := setup(t)
		scope := Task{ID: "task", Study: "study", Synthetic: Synthetic, Branch: "main", Selection: "sel"}
		same, side := scope, scope
		same.ID, side.ID, side.Branch = "same", "side", "side"
		s.tasks(t, scope, same, side)
		held, e := s.TakeOver("take", "task", "r", "researcher")
		must(t, e)
		file := "takeovers/" + held.ID + ".json"
		b, e := s.Root.ReadFile(file)
		must(t, e)
		must(t, s.Root.WriteFile(file, change(b), 0600))
		for _, task := range []string{"task", "same", "side"} {
			q := turn("one-" + task)
			q.TaskID, q.Executor = task, "model"
			if _, e = s.ExecuteExternal(q, func(*Job) error { t.Error(name, task, "started"); return nil }); e == nil {
				t.Error(name, task, "accepted")
			}
		}
		// The log still knows the takeover. A restart restores it, and work on
		// another branch goes on.
		must(t, s.Recover())
		if got, e := s.Root.ReadFile(file); e != nil || string(got) != string(b) {
			t.Error(name, string(got), e)
		}
		q := turn("two")
		q.TaskID, q.Executor = "side", "model"
		if _, e = s.Dispatch(q); e != nil {
			t.Error(name, e)
		}
	}
}

// Whose work a job is cannot be told without the tasks that it continues.
func TestTakeoverLostTask(t *testing.T) {
	s := setup(t)
	s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic}, Task{ID: "next", Study: "study", Synthetic: Synthetic, Branch: "b", ContinuesFrom: "gone"})
	_, e := s.TakeOver("take", "task", "r", "researcher")
	must(t, e)
	q := turn("one")
	q.TaskID, q.Executor = "next", "model"
	if _, e = s.ExecuteExternal(q, func(*Job) error { t.Error("started"); return nil }); !errors.Is(e, ErrUnverified) {
		t.Fatal(e)
	}
}

// Each decision survives a cut at every step, once.
func TestInterruptedDecisions(t *testing.T) {
	cut := errors.New("cut")
	for _, kind := range []string{tookOver, gaveBack, draftSaved} {
		for _, at := range []string{kind + "-synced", kind, "stop_requested-synced"} {
			if at == "stop_requested-synced" && kind != tookOver {
				continue
			}
			for _, again := range []bool{false, true} {
				t.Run(fmt.Sprint(kind, "/", at, "/", again), func(t *testing.T) {
					s := setup(t)
					s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic})
					q := turn("running")
					q.Executor = "model"
					j, e := s.Dispatch(q)
					must(t, e)
					must(t, s.Accept(j.ID, "p"))
					var v any
					do := func() (e error) {
						switch kind {
						case tookOver:
							v, e = s.TakeOver("take", "task", "r", "researcher")
						case gaveBack:
							v, e = s.HandBack("task", Handback{TakeoverID: TakeoverID("take"), RequestID: "back", By: "r", Open: []string{"q"}})
						default:
							v, e = s.SaveDraft(Draft{ID: "draft", RequestID: "one", TaskID: "task", By: "r", Content: map[string]json.RawMessage{"rule": raw("x")}})
						}
						return e
					}
					if kind == gaveBack {
						_, e = s.TakeOver("take", "task", "r", "researcher")
						must(t, e)
					}
					s.Fault = func(name string) error {
						if name == at {
							return cut
						}
						return nil
					}
					if e = do(); !errors.Is(e, cut) {
						t.Fatal(e)
					}
					s.Fault = nil
					if again {
						must(t, do())
					}
					// A restart alone completes what the log holds.
					must(t, s.Recover())
					held, e := s.Takeovers()
					must(t, e)
					if len(held) != map[string]int{tookOver: 1}[kind] {
						t.Fatal(held)
					}
					now, e := s.Get(j.ID)
					must(t, e)
					if now.StopRequested != (kind != draftSaved) {
						t.Fatal(now.StopRequested)
					}
					must(t, do())
					first := string(raw(v))
					must(t, do())
					if string(raw(v)) != first {
						t.Fatal(string(raw(v)), first)
					}
					events, e := s.Read(&Cursor{})
					must(t, e)
					n := map[string]int{}
					for _, ev := range events {
						n[ev.Type]++
					}
					if n[kind] != 1 || kind != draftSaved && n["stop_requested"] != 1 {
						t.Fatal(n)
					}
				})
			}
		}
	}
}

// Work is given up if nobody can tell whether it was taken over.
func TestEnterUnreadable(t *testing.T) {
	s := setup(t)
	s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic})
	q := turn("late")
	q.Executor = "model"
	j, e := s.Dispatch(q)
	must(t, e)
	must(t, s.Root.MkdirAll("takeovers", 0700))
	for _, data := range []string{"{", `{"schema":"ariadne.takeover/v1"}`} {
		must(t, s.Root.WriteFile("takeovers/x.json", []byte(data), 0600))
		if e = s.Enter(j.ID, "ariadne"); !errors.Is(e, ErrConflict) || errors.Is(e, ErrTaken) {
			t.Fatal(data, e)
		}
	}
	if now, e := s.Get(j.ID); e != nil || now.Exec != "intent" {
		t.Fatal(now, e)
	}
}

// Only the task that was taken over can be handed back.
func TestHandBackOther(t *testing.T) {
	s := setup(t)
	s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic}, Task{ID: "free", Study: "study", Synthetic: Synthetic, Branch: "b"}, Task{ID: "ended", Study: "study", Synthetic: Synthetic, Branch: "c"})
	_, e := s.TakeOver("old", "ended", "r", "researcher")
	must(t, e)
	_, e = s.HandBack("ended", Handback{TakeoverID: TakeoverID("old"), RequestID: "back", By: "r"})
	must(t, e)
	held, e := s.TakeOver("take", "task", "r", "researcher")
	must(t, e)
	for _, task := range []string{"free", "ended", "none"} {
		if _, e = s.HandBack(task, Handback{TakeoverID: held.ID, RequestID: "x-" + task, By: "r"}); !errors.Is(e, ErrConflict) {
			t.Error(task, e)
		}
	}
	if list, e := s.Takeovers(); e != nil || len(list) != 1 {
		t.Fatal(list, e)
	}
}

// Work inside the program does not start once it was stopped, taken over or
// deferred, also if nobody could ask it to stop before.
func TestEnter(t *testing.T) {
	const task = "tasks/task/task.json"
	for cause, stop := range map[string]func(*Store, string) error{
		CauseStopped: func(s *Store, id string) error { return s.Control(id, "stop") },
		CauseTaken:   func(s *Store, _ string) error { _, e := s.TakeOver("take", "task", "r", "researcher"); return e },
		CauseTaken + ", cut off": func(s *Store, _ string) error {
			cut := errors.New("cut")
			s.Fault = func(at string) error {
				if at == tookOver {
					return cut
				}
				return nil
			}
			_, e := s.TakeOver("take", "task", "r", "researcher")
			s.Fault = nil
			if !errors.Is(e, cut) {
				return errors.Join(errors.New("not cut off"), e)
			}
			return nil
		},
		CauseHeld: func(s *Store, _ string) error {
			must(t, s.Root.Rename(task, task+".away"))
			s.hold(t, "hold", "branch", "main")
			return s.Root.Rename(task+".away", task)
		},
	} {
		name := cause
		cause, _, _ = strings.Cut(cause, ",")
		s := setup(t)
		s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic, Branch: "main"})
		q := turn("one")
		q.Executor = "model"
		j, e := s.Dispatch(q)
		must(t, e)
		must(t, stop(s, j.ID))
		if e = s.Enter(j.ID, "ariadne"); e == nil {
			t.Error(name, "started")
		}
		if now, e := s.Get(j.ID); e != nil || now.Exec != "intent" || !now.StopRequested || now.Cause == nil || now.Cause.Kind != cause {
			t.Error(name, now, e)
		}
	}
}

// Whether an edit belongs to a takeover is a fact of the store and not of who
// saves it.
func TestDraftTakeover(t *testing.T) {
	s := setup(t)
	s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic}, Task{ID: "side", Study: "study", Synthetic: Synthetic, Branch: "b"})
	save := func(id, task string, base int, want string) {
		t.Helper()
		d, e := s.SaveDraft(Draft{ID: id, RequestID: id + string(rune('a'+base)), TaskID: task, By: "r", Base: base, Content: map[string]json.RawMessage{"n": raw(base)}, Takeover: "take-guess"})
		if e != nil || d.Takeover != want {
			t.Fatal(d, e)
		}
	}
	save("draft", "task", 0, "")
	held, e := s.TakeOver("take", "task", "r", "researcher")
	must(t, e)
	save("draft", "task", 1, held.ID)
	save("other", "side", 0, "")
	_, e = s.HandBack("task", Handback{TakeoverID: held.ID, RequestID: "back", By: "r"})
	must(t, e)
	save("draft", "task", 2, "")
}

func TestDrafts(t *testing.T) {
	s := setup(t)
	content := func(label, rule, note string) map[string]json.RawMessage {
		out := map[string]json.RawMessage{"label": raw(label), "rule": raw(rule)}
		if note != "" {
			out["note"] = raw(note)
		}
		return out
	}
	save := func(request string, base int, by string, c map[string]json.RawMessage) (Draft, error) {
		return s.SaveDraft(Draft{ID: "draft", RequestID: request, TaskID: "task", By: by, Base: base, Content: c})
	}
	for range 2 {
		d, e := save("one", 0, "r", content("a", "x", ""))
		if e != nil || d.Version != 1 || d.At == "" {
			t.Fatal(d, e)
		}
	}
	if _, e := save("one", 0, "r", content("a", "y", "")); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	theirs, e := save("two", 1, "model", content("b", "y", "n"))
	must(t, e)
	_, e = save("three", 1, "r", content("c", "x", "m"))
	var c *DraftConflict
	if !errors.As(e, &c) || c.Start.Version != 1 || c.Theirs.Version != 2 || c.Yours.By != "r" || !slices.Equal(c.Fields, []string{"label", "note"}) {
		t.Fatalf("%v %+v", e, c)
	}
	// Both sides made the same change. That is still a newer version, but
	// nothing to decide.
	if _, e = save("same", 1, "r", content("b", "x", "")); !errors.As(e, &c) || len(c.Fields) != 0 {
		t.Fatal(e, c.Fields)
	}
	// Null is a value. A field that both sides removed is not.
	for i, x := range []struct {
		start, theirs, yours map[string]json.RawMessage
		want                 []string
	}{
		{content("a", "x", "n"), content("a", "y", ""), content("a", "x", ""), []string{}},
		{content("a", "x", "n"), map[string]json.RawMessage{"label": raw("a"), "rule": raw("x"), "note": raw(nil)}, content("a", "x", ""), []string{"note"}},
	} {
		id := "removed-" + string(rune('a'+i))
		for base, side := range []map[string]json.RawMessage{x.start, x.theirs} {
			_, e = s.SaveDraft(Draft{ID: id, RequestID: "v" + string(rune('1'+base)), TaskID: "task", By: "r", Base: base, Content: side})
			must(t, e)
		}
		if _, e = s.SaveDraft(Draft{ID: id, RequestID: "late", TaskID: "task", By: "r", Base: 1, Content: x.yours}); !errors.As(e, &c) || !slices.Equal(c.Fields, x.want) {
			t.Error(i, e, c.Fields)
		}
		must(t, s.Root.RemoveAll("drafts/"+id))
	}
	if all, e := s.Draft("draft"); e != nil || len(all) != 2 || all[1].At != theirs.At {
		t.Fatal(all, e)
	}
	if _, e = save("three", 2, "r", content("c", "y", "n")); e != nil {
		t.Fatal(e)
	}
	list, e := s.Drafts()
	if e != nil || len(list) != 1 || list[0].Version != 3 {
		t.Fatal(list, e)
	}
	for _, x := range []struct {
		from, to map[string]json.RawMessage
		want     []string
		useless  bool
	}{
		{content("a", "x", ""), content("b", "x", ""), []string{"label"}, false},
		{content("a", "x", ""), content("a", "y", "n"), []string{"note", "rule"}, true},
		{content("a", "x", "n"), content("a", "x", ""), []string{"note"}, true},
		{map[string]json.RawMessage{"rule": json.RawMessage(`{"a": 1}`)}, map[string]json.RawMessage{"rule": json.RawMessage(`{"a":1}`)}, []string{}, false},
	} {
		if got := Changed(x.from, x.to); !slices.Equal(got, x.want) || Invalidates(got) != x.useless {
			t.Error(got, x.want)
		}
	}
	for name, d := range map[string]Draft{
		"ahead":      {ID: "draft", RequestID: "four", TaskID: "task", By: "r", Base: 9, Content: content("a", "x", "")},
		"other task": {ID: "draft", RequestID: "five", TaskID: "task-2", By: "r", Base: 3, Content: content("a", "x", "")},
		"path":       {ID: "../x", RequestID: "six", TaskID: "task", By: "r", Content: content("a", "x", "")},
		"empty":      {ID: "new", RequestID: "seven", TaskID: "task", By: "r"},
	} {
		if _, e = s.SaveDraft(d); !errors.Is(e, ErrConflict) {
			t.Error(name, e)
		}
	}
	if _, e = s.Draft("none"); !errors.Is(e, os.ErrNotExist) {
		t.Error(e)
	}
}

// A handback can come right after a takeover that was cut off. What the
// takeover found running is still asked to stop, and later work is left alone.
func TestHandBackFinishesTakeover(t *testing.T) {
	cut := errors.New("cut")
	for _, at := range []string{tookOver + "-synced", tookOver} {
		t.Run(at, func(t *testing.T) {
			s := setup(t)
			s.tasks(t, Task{ID: "task", Study: "study", Synthetic: Synthetic})
			q := turn("running")
			q.Executor = "model"
			j, e := s.Dispatch(q)
			must(t, e)
			must(t, s.Accept(j.ID, "p"))
			s.Fault = func(name string) error {
				if name == at {
					return cut
				}
				return nil
			}
			if _, e = s.TakeOver("take", "task", "r", "researcher"); !errors.Is(e, cut) {
				t.Fatal(e)
			}
			s.Fault = nil
			_, e = s.HandBack("task", Handback{TakeoverID: TakeoverID("take"), RequestID: "back", By: "r"})
			must(t, e)
			q = turn("later")
			q.Executor = "model"
			later, e := s.Dispatch(q)
			must(t, e)
			must(t, s.Accept(later.ID, "p"))
			for range 2 {
				must(t, s.Recover())
			}
			for id, want := range map[string]bool{j.ID: true, later.ID: false} {
				if now, e := s.Get(id); e != nil || now.StopRequested != want {
					t.Fatal(id == j.ID, now.StopRequested, e)
				}
			}
		})
	}
}
