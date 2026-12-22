package jobs

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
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
		return Task{ID: id, Study: "study", Branch: branch, Selection: selection, Goal: "goal", Channel: "local", By: "r", ContinuesFrom: from}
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
		b, e := s.HandBack(back)
		if e != nil || b.At == "" || b.Next == nil {
			t.Fatal(b, e)
		}
	}
	back.Exceptions = nil
	if _, e = s.HandBack(back); !errors.Is(e, ErrConflict) {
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
	for name, text := range map[string]string{"cut": `{"schema":`, "empty": `{}`, "other": `{"schema":"ariadne.takeover/v1","takeover_id":"take-x","task_id":"task"}`} {
		s := setup(t)
		s.tasks(t, Task{ID: "task", Study: "study"})
		held, e := s.TakeOver("take", "task", "r", "researcher")
		must(t, e)
		must(t, s.Root.WriteFile("takeovers/"+held.ID+".json", []byte(text), 0600))
		if _, e = s.ExecuteExternal(turn("one"), func(*Job) error { t.Error(name, "started"); return nil }); e == nil {
			t.Error(name, "accepted")
		}
	}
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
