package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

var t01 = refs.Study{ID: "t01", Synthetic: true}

func fresh(t *testing.T) *Store { return &Store{Workspace: t.TempDir(), Study: t01} }
func put(t *testing.T, s *Store, w Write) *Version {
	t.Helper()
	v, _, err := s.WriteBreakpoint(w)
	must(t, err)
	return v
}
func post(t *testing.T, s *Store, e Event) Event {
	t.Helper()
	r, err := s.Append(e)
	must(t, err)
	return r
}
func collision(t *testing.T, err error) *Conflict {
	t.Helper()
	var c *Conflict
	if !errors.As(err, &c) {
		t.Fatalf("expected conflict, got %v", err)
	}
	return c
}
func TestJournalAndRestore(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	w := edit("first", "base", 1)
	put(t, s, w)
	post(t, s, mark("m", 0))
	cur := edit("cur", "base", 2)
	cur.Event.Type = "cursor"
	cur.Event.Surface = ""
	cur.Editor.Focus.Start = 0
	cur.Editor.Focus.End = 0
	cur.Viewport.Zoom = 2
	cur.Event.Pos.Viewport = cur.Viewport
	cur.Selection = &Selection{Pieces: []Piece{{"run1", "r1", 0, 1}}}
	put(t, s, cur)
	state, err := s.ReadState()
	must(t, err)
	if state.Mark.State != Active || state.LastEdit.Seq != 1 {
		t.Fatal("cursor consumed mark")
	}
	latest := edit("later", "other", 3)
	latest.Event = nil
	latest.Editor.Fields["text"] = json.RawMessage(`"另稿"`)
	put(t, s, latest)
	r, err := s.Restore()
	must(t, err)
	if r.Target.Pos.Place.Branch != "base" || r.Target.Pos.Version != 2 || r.Target.Pos.Viewport.Zoom != 2 || r.Editor.Focus != cur.Editor.Focus || !reflect.DeepEqual(r.Selection, cur.Selection) || !reflect.DeepEqual(r.Editor.Fields, latest.Editor.Fields) {
		t.Fatal("mixed historical and latest fields")
	}
	put(t, s, edit("yes", "base", 4))
	later := edit("later2", "other", 5)
	later.Event = nil
	put(t, s, later)
	before, err := s.ReadState()
	must(t, err)
	if before.Mark.State != Released || before.MarkVersion != 4 {
		t.Fatal("retroactive mark change")
	}
	path := filepath.Join(s.Workspace, "sessions/t01@synthetic/activity.jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	must(t, err)
	_, err = f.WriteString(`{"seq":5`)
	must(t, err)
	must(t, f.Close())
	after, err := s.ReadState()
	must(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("torn tail changed state")
	}
	if post(t, s, event("open", "open_study")).Seq != 6 {
		t.Fatal("missing repair")
	}
	log, err := s.Events()
	must(t, err)
	if log[4].Type != "log_repaired" || !reflect.DeepEqual(before, Fold(log)) {
		t.Fatal("repair altered replay")
	}
	data, err := os.ReadFile(path)
	must(t, err)
	if strings.Contains(string(data), "另稿") {
		t.Fatal("draft in journal")
	}
	must(t, os.WriteFile(path, append(data, []byte("{}\n")...), 0600))
	if _, err = s.Events(); !errors.Is(err, ErrDamaged) {
		t.Fatal("accepted corrupt line")
	}
}
func TestControls(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	put(t, s, edit("w", "base", 1))
	create := event("create", "todo_create")
	create.TodoID = "todo"
	create.Breakpoint = "bp"
	create.Title = "test"
	post(t, s, create)
	create.RequestID = "again"
	_, err := s.Append(create)
	collision(t, err)
	done := event("done", "todo_done")
	done.TodoID = "todo"
	a := post(t, s, done)
	if !reflect.DeepEqual(a, post(t, s, done)) {
		t.Fatal("retry changed event")
	}
	done.RequestID = "other"
	_, err = s.Append(done)
	collision(t, err)
	for _, id := range []string{"todo", "foreign"} {
		m := mark("m", 0)
		m.Condition = &Condition{"until_todo", id}
		_, err = s.Append(m)
		collision(t, err)
	}
	m := post(t, s, mark("m", 0))
	m2 := mark("m2", m.Seq)
	post(t, s, m2)
	cancel := event("can", "mark_cancel")
	cancel.MarkID = "m"
	cancel.MarkBase = new(m.Seq + 1)
	_, err = s.Append(cancel)
	if collision(t, err).Mark.ID != "m2" {
		t.Fatal("wrong mark")
	}
	cancel.MarkID = "m2"
	end := post(t, s, cancel)
	cancel.RequestID = "twice"
	cancel.MarkBase = &end.Seq
	_, err = s.Append(cancel)
	collision(t, err)
	_, err = s.Append(mark("late", 0))
	if collision(t, err).MarkVersion != end.Seq {
		t.Fatal("lost cancellation version")
	}
	state, err := s.ReadState()
	must(t, err)
	if len(state.Prior) != 1 || state.Prior[0].State != Replaced {
		t.Fatal("replacement")
	}
	cls := event("cls", "classes_set")
	cls.ClassesBase = new(int64)
	cls.Classes = Classes{"cursor": Research}
	_, err = s.Append(cls)
	if !errors.Is(err, ErrInvalid) {
		t.Fatal("cursor configurable")
	}
	cls.Classes = Classes{"edit": Browse}
	post(t, s, cls)
	cls.RequestID = "stale"
	_, err = s.Append(cls)
	collision(t, err)
	x := event("w", "open_study")
	_, err = s.Append(x)
	collision(t, err)
	x.RequestID = "x"
	x.Actor = "assistant"
	_, err = s.Append(x)
	if !errors.Is(err, ErrInvalid) {
		t.Fatal("actor")
	}
}
func TestVersions(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	w := edit("a", "base", 1)
	w.Event = nil
	v := put(t, s, w)
	list, err := s.ListBreakpoints()
	must(t, err)
	if len(list) != 1 || !reflect.DeepEqual(list[0], *v) {
		t.Fatal("unreferenced version missing")
	}
	put(t, s, edit("b", "base", 2))
	if put(t, s, w).Version != 1 {
		t.Fatal("false conflict")
	}
	w.Editor.Fields["text"] = json.RawMessage(`"private"`)
	_, _, err = s.WriteBreakpoint(w)
	if collision(t, err).Latest.Version != 2 || strings.Contains(err.Error(), "private") {
		t.Fatal("retry collision")
	}
	w.BPID = "BP"
	_, _, err = s.WriteBreakpoint(w)
	if err == nil {
		t.Fatal("case alias")
	}
	dir := filepath.Join(s.Workspace, "sessions/t01@synthetic/breakpoints")
	must(t, os.WriteFile(filepath.Join(dir, "._bp"), nil, 0600))
	_, err = s.ListBreakpoints()
	must(t, err)
	path := filepath.Join(dir, "bp/v1.json")
	data, err := os.ReadFile(path)
	must(t, err)
	must(t, os.WriteFile(path, []byte(strings.Replace(string(data), "字", "改", 1)), 0600))
	if _, err = s.ListBreakpoints(); !errors.Is(err, ErrDamaged) {
		t.Fatal("modified version")
	}
}

func TestFileBoundaries(t *testing.T) {
	for _, name := range []string{"session.lock", "activity.jsonl", "pending.json", "breakpoints", "breakpoints/bp", "breakpoints/bp/v1.json"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			dir := filepath.Join(s.Workspace, "sessions", "t01@synthetic")
			p := filepath.Join(dir, name)
			must(t, os.MkdirAll(filepath.Dir(p), 0700))
			if err := os.Symlink("sibling", p); err != nil {
				t.Fatal("symlink fixture", err)
			}
			_, _, e := s.WriteBreakpoint(edit("x", "base", 1))
			if !errors.Is(e, ErrDamaged) {
				t.Fatalf("accepted symlink %s: %v", name, e)
			}
			if _, e = os.Lstat(filepath.Join(filepath.Dir(p), "sibling")); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("followed symlink")
			}
		})
	}
	t.Run("rename", func(t *testing.T) {
		t.Parallel()
		s := fresh(t)
		path := filepath.Join(s.Workspace, "sessions/t01@synthetic/breakpoints/bp/v1.json")
		s.stage = func(phase string) {
			if phase == "before-rename" {
				must(t, os.WriteFile(path, []byte("existing"), 0600))
			}
		}
		w := edit("one", "base", 1)
		w.Event = nil
		_, _, err := s.WriteBreakpoint(w)
		if !errors.Is(err, ErrDamaged) || string(data(t, path)) != "existing" {
			t.Fatal("overwrote existing file")
		}
	})
}
func TestStandaloneRecovery(t *testing.T) {
	for _, phase := range []string{"writing", "published"} {
		t.Run(phase, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			w := edit("only", "base", 1)
			w.Event = nil
			workers(t, s, operation{Write: &w, Kill: phase})
			dir := filepath.Join(s.Workspace, "sessions/t01@synthetic")
			if _, err := os.Lstat(filepath.Join(dir, "pending.json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("unattached pending")
			}
			post(t, s, event("unrelated", "open_study"))
			if _, err := os.Lstat(filepath.Join(dir, "breakpoints/bp/.tmp-v1.json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("unrelated writer left a temp")
			}
			list, err := s.ListBreakpoints()
			must(t, err)
			if phase == "published" && (len(list) != 1 || list[0].RequestID != w.RequestID) || phase == "writing" && len(list) != 0 {
				t.Fatal("unreferenced breakpoint")
			}
			if put(t, s, w).Version != 1 {
				t.Fatal("retry")
			}
		})
	}
}
func TestFormsAndPrivacy(t *testing.T) {
	for _, surface := range []string{"proposal", "judgment", "note"} {
		t.Run(surface, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			w := edit("form", "base", 1)
			w.Editor.Surface = surface
			w.Event.Surface = surface
			fields := map[string]string{
				"proposal": `{"scope":"batch","changes":[{"lever":"dedupe","new":"all"}],"selection":{"version":1},"judgment":{"version":2},"reason":"private","purpose":"test"}`,
				"judgment": `{"answers":{"q":{"value":"yes","basis":"private"}},"missing_evidence":[]}`,
				"note":     `{"text":"🧪字private"}`,
			}
			must(t, json.Unmarshal([]byte(fields[surface]), &w.Editor.Fields))
			w.Editor.Focus = Focus{map[string]string{"proposal": "reason", "judgment": "answers/q/basis", "note": "text"}[surface], 1, 2, "backward"}
			put(t, s, w)
			r, err := s.Restore()
			must(t, err)
			if r.FocusState != "ok" {
				t.Errorf("unchanged %s focus_state=%s", surface, r.FocusState)
			}
			if !reflect.DeepEqual(r.Editor, &w.Editor) {
				t.Fatal("field loss")
			}
			if strings.Contains(string(data(t, filepath.Join(s.Workspace, "sessions/t01@synthetic/activity.jsonl"))), "private") {
				t.Fatal("private field in log")
			}
			if surface == "note" {
				w.Editor.Focus.End = 10
				_, _, err = s.WriteBreakpoint(w)
				if !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "private") {
					t.Fatal("invalid code point offset")
				}
			}
		})
	}
}
func TestBadRequests(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	put(t, s, edit("e", "base", 1))
	for _, id := range []string{"../x", "a/b", "T01", "._foo", ""} {
		other := &Store{Workspace: s.Workspace, Study: refs.Study{ID: id, Synthetic: true}}
		if _, err := other.ReadState(); !errors.Is(err, ErrInvalid) {
			t.Fatal("study id", id)
		}
	}
	for _, kind := range []string{"view", "discuss_send", "discuss_draft", "discuss_read", "cursor", "edit", "mark_cancel", "mark_change", "open_study", "switch", "leave", "todo_create", "todo_done", "decide", "run_request", "classes_set", "suggest"} {
		x := event("bad", kind)
		x.Title = "private"
		if _, err := s.Append(x); !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "private") {
			t.Fatal("invalid request", kind)
		}
	}
	m := mark("m", 0)
	m.Pos.Place.Context.Study = "other"
	if _, err := s.Append(m); !errors.Is(err, ErrInvalid) {
		t.Fatal("foreign study")
	}
	x := event("t", "todo_create")
	x.TodoID = "t"
	x.Breakpoint = "bp"
	x.Title = "t"
	post(t, s, x)
	other := &Store{Workspace: s.Workspace, Study: refs.Study{ID: "second", Synthetic: true}}
	foreign := mark("m", 0)
	foreign.Pos.Place.Context.Study = other.Study.ID
	foreign.Condition = &Condition{"until_todo", "t"}
	_, err := other.Append(foreign)
	collision(t, err)
}

func TestRequestBeforeBase(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	w := edit("a", "base", 1)
	original, ev, err := s.WriteBreakpoint(w)
	must(t, err)
	put(t, s, edit("b", "base", 2))
	w.BaseVersion = 2
	v, retry, err := s.WriteBreakpoint(w)
	must(t, err)
	if !reflect.DeepEqual(v, original) || !reflect.DeepEqual(retry, ev) {
		t.Fatal("changed base allocated another version")
	}
	w.Event.Pos.Filters = nil
	_, _, err = s.WriteBreakpoint(w)
	if collision(t, err).Latest.Version != 2 {
		t.Fatal("event payload changed")
	}
}
func TestTornPendingLine(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	w := edit("a", "base", 1)
	workers(t, s, operation{Write: &w, Kill: "published"})
	dir := filepath.Join(s.Workspace, "sessions/t01@synthetic")
	var p []pending
	must(t, json.Unmarshal(data(t, filepath.Join(dir, "pending.json")), &p))
	raw := marshal(t, p[0].Event)
	must(t, os.WriteFile(filepath.Join(dir, "activity.jsonl"), raw[:len(raw)/2], 0600))
	workers(t, s, operation{Event: new(mark("m", 0))})
	log, err := s.Events()
	must(t, err)
	if len(log) != 3 || !reflect.DeepEqual(p[0].Event, log[0]) || log[1].Type != "log_repaired" || log[2].Type != "mark_set" || Fold(log).Mark.State != Active {
		t.Fatal("repaired wrong line")
	}
}
