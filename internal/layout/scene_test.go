package layout

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

// seat stands in for the session service. The journal, the versions and the
// target of a scene come from the real session store. Only the four optional
// parts of a position, which that store does not have yet, are kept beside it.
type seat struct {
	t     *testing.T
	store *session.Store
	extra map[string]Moment
	last  map[string]session.Breakpoint
	count map[string]int
	run   string
	fail  error
	jobs  []jobs.Event
}
type sites map[Study]*seat

func bench(t *testing.T, study string) *seat {
	return &seat{t: t, store: &session.Store{Workspace: t.TempDir(), Study: refs.Study{ID: study, Synthetic: true}}, extra: map[string]Moment{},
		last: map[string]session.Breakpoint{}, count: map[string]int{}, run: "run-1"}
}
func (s sites) Work(study Study) ([]jobs.Event, error) {
	if b := s[study]; b != nil {
		return b.jobs, nil
	}
	return nil, nil
}

// Snapshot only reads files, since the session store has no reading that
// leaves its folder alone. It counts the event of an interrupted request once
// the version is there, as the next writer would.
func (s sites) Snapshot(study Study) (Visit, error) {
	var out Visit
	b := s[study]
	if b == nil {
		return out, nil
	}
	if b.fail != nil {
		return out, b.fail
	}
	dir := filepath.Join(b.store.Workspace, "sessions", b.store.Study.Dir())
	raw, err := os.ReadFile(filepath.Join(dir, "activity.jsonl"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return out, err
	}
	lines := bytes.SplitAfter(raw, []byte("\n"))
	for _, line := range lines[:len(lines)-1] {
		var e session.Event
		if err = json.Unmarshal(line, &e); err != nil {
			return out, err
		}
		out.Events = append(out.Events, e)
	}
	var owed []struct {
		Path  string        `json:"path"`
		Event session.Event `json:"event"`
	}
	raw, err = os.ReadFile(filepath.Join(dir, "pending.json"))
	if err == nil {
		err = json.Unmarshal(raw, &owed)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return out, err
	}
	for _, p := range owed {
		if _, err = os.Lstat(filepath.Join(b.store.Workspace, p.Path)); err == nil && p.Event.Seq == int64(len(out.Events))+1 {
			out.Events = append(out.Events, p.Event)
		}
	}
	out.Target = session.Resolve(session.Fold(out.Events))
	return out, nil
}

// site restores the session, which may write.
func (b *seat) site() Site {
	b.t.Helper()
	log, err := b.store.Events()
	must(b.t, err)
	var site Site
	for _, e := range log {
		m := b.extra[e.RequestID]
		m.Event = e
		site.Moments = append(site.Moments, m)
	}
	site.Restored, err = b.store.Restore()
	must(b.t, err)
	list, err := b.store.ListBreakpoints()
	must(b.t, err)
	for _, last := range list {
		for n := range last.Version {
			v, err := b.store.ReadBreakpoint(last.BPID, n+1)
			must(b.t, err)
			site.Versions = append(site.Versions, *v)
		}
	}
	return site
}

func (b *seat) place(branch, kind, id string) session.Place {
	where := "tree"
	if kind == "flow_node" {
		where = "flow"
	}
	return session.Place{Branch: branch, Run: b.run, RunSHA256: strings.Repeat("1", 64), Map: where, Object: session.Object{Kind: kind, ID: id, Version: "v1"},
		Context: lineage.Context{Study: b.store.Study.ID, Branch: branch, Run: b.run, Map: where, Object: lineage.Object{Kind: kind, ID: id}, Sample: []string{}}}
}
func (b *seat) append(e session.Event, extra Moment) {
	b.t.Helper()
	b.extra[e.RequestID] = extra
	_, err := b.store.Append(e)
	must(b.t, err)
}
func (b *seat) event(id, kind string) {
	b.t.Helper()
	e := session.Event{Actor: "researcher", Type: kind, RequestID: id}
	if kind == "leave" {
		e.EventsSeq = new(int64(len(b.jobs)))
	}
	b.append(e, Moment{})
}
func (b *seat) view(id, branch string, extra Moment) {
	b.t.Helper()
	p := b.place(branch, "run", "result")
	b.append(session.Event{Actor: "researcher", Type: "view", RequestID: id, Pos: &session.Position{Place: p,
		Viewport: session.Viewport{Map: p.Map, Zoom: 1}, Filters: map[string]json.RawMessage{}}}, extra)
}

// save writes the next version of a breakpoint with its event. A name that
// starts with "note" is an editor on the canvas, any other one a discussion.
func (b *seat) save(id, kind, name, text string, caret int, change func(*session.Breakpoint), extra Moment) {
	b.t.Helper()
	bp, ok := b.last[name]
	note := strings.HasPrefix(name, "note")
	if !ok {
		p, field, surface := b.place("b", "flow_node", "clean-"+name), "draft", "discussion"
		bp.Kind = "discussion"
		if note {
			p, field, surface, bp.Kind = b.place("a", "run", "result"), "text", "note", "edit"
		}
		bp.Place, bp.Viewport = p, session.Viewport{Map: p.Map, Zoom: 1}
		bp.Editor = session.Editor{Surface: surface, Target: json.RawMessage(`"` + name + `"`), Focus: session.Focus{Field: field, Direction: "none"}}
	}
	raw, _ := json.Marshal(text)
	bp.Editor.Fields = map[string]json.RawMessage{bp.Editor.Focus.Field: raw}
	bp.Editor.Focus.Start, bp.Editor.Focus.End = caret, caret
	if change != nil {
		change(&bp)
	}
	base := b.count[name]
	e := session.Event{Actor: "researcher", Type: kind, RequestID: id, Pos: b.position(name, bp, base+1)}
	if kind == "edit" {
		e.Surface = "note"
	}
	if kind == "discuss_send" {
		e.Pos.Discussion.MessageID = &id
	}
	if kind == "discuss_read" {
		e.Pos.Discussion.MessageID = new("m1")
	}
	b.extra[id] = extra
	_, _, err := b.store.WriteBreakpoint(session.Write{BPID: name, RequestID: id, BaseVersion: base, Breakpoint: bp, Event: &e})
	must(b.t, err)
	b.last[name], b.count[name] = bp, base+1
}
func (b *seat) position(name string, bp session.Breakpoint, version int) *session.Position {
	p := &session.Position{Place: bp.Place, Viewport: bp.Viewport, Filters: map[string]json.RawMessage{}, Breakpoint: &name, Version: version}
	if bp.Kind == "discussion" {
		p.Discussion = &session.Discussion{TaskID: "task-" + name}
	}
	return p
}

// said logs a sent or a reread message at the current version.
func (b *seat) said(id, kind, name, message string, extra Moment) {
	b.t.Helper()
	p := b.position(name, b.last[name], b.count[name])
	p.Discussion.MessageID = &message
	b.append(session.Event{Actor: "researcher", Type: kind, RequestID: id, Pos: p}, extra)
}
func (b *seat) mark(id string, p *session.Position) {
	b.t.Helper()
	b.append(session.Event{Actor: "researcher", Type: "mark_set", RequestID: id, MarkID: id, MarkBase: new(int64), Pos: p, Condition: &session.Condition{Kind: "pinned"}}, Moment{})
}
func (b *seat) scene() Scene {
	b.t.Helper()
	site := b.site()
	before := disk(b.t, b.store.Workspace)
	scene, err := ResolveScene(site)
	must(b.t, err)
	unchanged(b.t, b.store.Workspace, before)
	if !reflect.DeepEqual(scene.Target, site.Restored.Target) {
		b.t.Fatal("the scene changed the session's own target")
	}
	return scene
}

func reading(message string, offset int) Moment {
	return Moment{Scroll: &Scroll{message, offset}}
}
func table(id string, depth int) Moment {
	return Moment{Depth: &depth, Table: &Table{id, "x", "N", [2]int{0, 40}}, Selection: &session.Selection{Pieces: []session.Piece{{Run: "run-1", Record: "r1", End: 2}}}}
}

// The first example: a message in B, the table of A, another message of B
// and more of the draft.
func TestSceneOnTwoSurfaces(t *testing.T) {
	t.Parallel()
	b := bench(t, "jia")
	b.save("m1", "discuss_send", "b", "", 0, nil, Moment{})
	b.save("d1", "discuss_draft", "b", "第二句", 3, nil, Moment{})
	b.said("m2", "discuss_send", "b", "m2", Moment{})
	b.view("v1", "a", table("all", 2))
	b.said("read", "discuss_read", "b", "m1", reading("m1", 12))
	b.save("d2", "discuss_draft", "b", "甲乙丙丁", 2, func(bp *session.Breakpoint) { bp.Anchors = nil }, Moment{})
	s := b.scene()
	if s.Focus != "discussion" || s.Target.Rule != "last_discussion" || *s.Target.Pos.Discussion.MessageID != "m2" {
		t.Fatalf("focus %+v", s.Target)
	}
	d := s.Discussion
	if d.TaskID != "task-b" || d.Place.Branch != "b" || d.Place.Object.ID != "clean-b" || d.Draft != "甲乙丙丁" || d.Caret.Start != 2 || d.Version != 3 || *d.Reading != (Scroll{"m1", 12}) {
		t.Fatalf("discussion %+v", d)
	}
	want := table("all", 2)
	if c := s.Canvas; c.Place.Branch != "a" || c.Depth != 2 || !reflect.DeepEqual(c.Table, want.Table) || !reflect.DeepEqual(c.Selection, want.Selection) {
		t.Fatalf("canvas %+v", c)
	}
	// Scrolling on after the reread wins over it.
	b.save("c1", "cursor", "b", "甲乙丙丁", 1, nil, reading("m2", 3))
	if d = b.scene().Discussion; *d.Reading != (Scroll{"m2", 3}) || d.Caret.Start != 1 || d.Draft != "甲乙丙丁" {
		t.Fatalf("after scrolling %+v", d)
	}
}

// The second example: only the caret moved before the window closed.
func TestSceneCaretAfterDraft(t *testing.T) {
	t.Parallel()
	b := bench(t, "jia")
	b.save("m1", "discuss_send", "b", "", 0, nil, Moment{})
	b.save("d1", "discuss_draft", "b", "甲乙丙丁戊己", 6, nil, Moment{})
	b.save("c1", "cursor", "b", "甲乙丙丁戊己", 2, nil, Moment{})
	b.event("leave", "leave")
	if d := b.scene().Discussion; d.Draft != "甲乙丙丁戊己" || d.Caret.Start != 2 || d.Caret.End != 2 {
		t.Fatalf("caret %+v", d)
	}
}

func TestSceneSentDraftIsEmpty(t *testing.T) {
	t.Parallel()
	b := bench(t, "jia")
	b.save("m1", "discuss_send", "b", "", 0, nil, Moment{})
	b.save("d1", "discuss_draft", "b", "已经发出的话", 6, nil, Moment{})
	b.said("m2", "discuss_send", "b", "m2", Moment{})
	b.said("read", "discuss_read", "b", "m1", Moment{})
	b.save("c1", "cursor", "b", "已经发出的话", 1, nil, reading("m1", 4))
	s := b.scene()
	if s.Discussion.Draft != "" || s.Discussion.Caret.End != 0 {
		t.Fatalf("a sent message came back as a draft: %+v", s.Discussion)
	}
	if raw, _ := json.Marshal(s); strings.Contains(string(raw), "已经发出的话") {
		t.Fatal("the scene carries the sent text elsewhere")
	}
	b.save("d2", "discuss_draft", "b", "新的话", 3, nil, Moment{})
	if d := b.scene().Discussion; d.Draft != "新的话" || d.Caret.End != 3 {
		t.Fatalf("new draft %+v", d)
	}
}

func TestSceneChoosesDiscussion(t *testing.T) {
	t.Parallel()
	b := bench(t, "jia")
	b.view("v0", "a", Moment{})
	if s := b.scene(); s.Discussion != nil || s.Focus != "canvas" {
		t.Fatal("no discussion yet", s.Discussion)
	}
	b.save("m1", "discuss_send", "b", "", 0, nil, Moment{})
	b.save("n1", "discuss_send", "c", "", 0, nil, Moment{})
	b.save("d1", "discuss_draft", "b", "一", 1, nil, Moment{})
	// The session returns to the message sent last, so its task wins over
	// the later draft of the other one.
	if s := b.scene(); s.Focus != "discussion" || s.Discussion.TaskID != "task-c" {
		t.Fatalf("focused task %+v", s.Discussion)
	}
	// With the focus on the canvas the last activity decides.
	b.save("e1", "edit", "note", "字", 1, nil, Moment{})
	s := b.scene()
	if s.Focus != "canvas" || s.Target.Rule != "last_edit" || s.Discussion.TaskID != "task-b" || s.Discussion.Draft != "一" || string(s.Editor.Fields["text"]) != `"字"` {
		t.Fatalf("task on the canvas %+v", s.Discussion)
	}
	b.save("c1", "cursor", "c", "", 0, nil, Moment{})
	if s = b.scene(); s.Discussion.TaskID != "task-c" {
		t.Fatal("a cursor is activity too")
	}
}

func TestSceneMarks(t *testing.T) {
	t.Parallel()
	b := bench(t, "jia")
	b.save("m1", "discuss_send", "b", "", 0, nil, Moment{})
	b.save("n1", "discuss_send", "c", "", 0, nil, Moment{})
	b.view("v1", "a", table("text", 1))
	in := b.position("b", b.last["b"], 1)
	in.Discussion.MessageID = new("m1")
	b.mark("mark-talk", in)
	s := b.scene()
	if s.Focus != "discussion" || s.Target.Rule != "mark" || s.Discussion.TaskID != "task-b" || s.Canvas.Table.ID != "text" || s.Canvas.Depth != 1 {
		t.Fatalf("mark in a discussion %+v", s)
	}

	b = bench(t, "jia")
	b.view("v1", "a", table("all", 3))
	b.save("m1", "discuss_send", "b", "", 0, nil, Moment{})
	p := b.place("a", "coefficient", "x")
	b.mark("mark-canvas", &session.Position{Place: p, Viewport: session.Viewport{Map: p.Map, X: 7, Zoom: 2}, Filters: map[string]json.RawMessage{}})
	b.view("v2", "c", table("text", 1))
	s = b.scene()
	if s.Focus != "canvas" || s.Canvas.Place.Object.ID != "x" || s.Canvas.Viewport.Zoom != 2 || s.Canvas.Table != nil || s.Discussion.TaskID != "task-b" {
		t.Fatalf("mark on the canvas %+v", s.Canvas)
	}
}

func TestSceneCanvasUpdates(t *testing.T) {
	t.Parallel()
	b := bench(t, "jia")
	b.save("e1", "edit", "note", "字", 1, nil, table("all", 1))
	zoom := func(x float64) func(*session.Breakpoint) {
		return func(bp *session.Breakpoint) { bp.Viewport.X = x }
	}
	b.save("c1", "cursor", "note", "字", 0, zoom(30), Moment{Depth: new(2)})
	s := b.scene()
	if s.Canvas.Selection != nil {
		t.Fatalf("the breakpoint has no selection, got %+v", s.Canvas.Selection)
	}
	if s.Canvas.Viewport.X != 30 || s.Canvas.Depth != 2 || s.Canvas.Table.ID != "all" || s.Editor.Focus.Start != 0 {
		t.Fatalf("edited note %+v", s.Canvas)
	}
	// Then a message is sent and the canvas becomes the other surface.
	b.view("v1", "a", table("text", 3))
	b.save("m1", "discuss_send", "b", "", 0, nil, Moment{})
	b.save("c2", "cursor", "b", "", 0, zoom(99), Moment{Depth: new(4)})
	if s = b.scene(); s.Focus != "discussion" || s.Canvas.Viewport.X != 0 || s.Canvas.Depth != 3 || s.Canvas.Table.ID != "text" {
		t.Fatalf("a cursor in the discussion moved the canvas %+v", s.Canvas)
	}
	// Not even when the discussion is about the object on the canvas.
	b.save("m2", "discuss_send", "same", "", 0, func(bp *session.Breakpoint) {
		bp.Place = b.place("a", "run", "result")
		bp.Viewport.Map = bp.Place.Map
	}, Moment{})
	b.save("c2b", "cursor", "same", "", 0, zoom(99), Moment{Depth: new(4)})
	if s = b.scene(); s.Discussion.TaskID != "task-same" || s.Canvas.Viewport.X != 0 || s.Canvas.Depth != 3 {
		t.Fatalf("a cursor in the discussion of the same object moved the canvas %+v", s.Canvas)
	}
	b.save("c3", "cursor", "note", "字", 0, zoom(55), Moment{Selection: &session.Selection{}})
	if s = b.scene(); s.Canvas.Viewport.X != 55 || s.Canvas.Depth != 3 || len(s.Canvas.Selection.Pieces) != 0 {
		t.Fatalf("cursor on the canvas %+v", s.Canvas)
	}
	// A cursor on another branch does not move this one.
	b.view("v2", "c", Moment{})
	b.save("c4", "cursor", "note", "字", 1, zoom(77), Moment{})
	if s = b.scene(); s.Canvas.Place.Branch != "c" || s.Canvas.Viewport.X != 0 || s.Canvas.Depth != 0 || s.Canvas.Table != nil || s.Canvas.Selection != nil {
		t.Fatalf("other branch %+v", s.Canvas)
	}
}

// A cleared selection stays cleared on either surface.
func TestSceneSelectionCleared(t *testing.T) {
	t.Parallel()
	b := bench(t, "jia")
	old := table("all", 1)
	choose := func(s *session.Selection) func(*session.Breakpoint) {
		return func(bp *session.Breakpoint) { bp.Selection = s }
	}
	b.save("e1", "edit", "note", "字", 1, choose(old.Selection), Moment{Table: old.Table})
	if s := b.scene(); !reflect.DeepEqual(s.Canvas.Selection, old.Selection) {
		t.Fatalf("selection of the edit %+v", s.Canvas.Selection)
	}
	b.save("c1", "cursor", "note", "字", 0, choose(nil), Moment{})
	if s := b.scene(); s.Canvas.Selection != nil || s.Canvas.Table.ID != "all" || s.Target.Pos.Version != 2 {
		t.Fatalf("cleared on the focused canvas %+v", s.Canvas)
	}
	b.view("v1", "a", old)
	b.save("m1", "discuss_send", "b", "", 0, nil, Moment{})
	if s := b.scene(); s.Focus != "discussion" || !reflect.DeepEqual(s.Canvas.Selection, old.Selection) {
		t.Fatalf("selection of the view %+v", s.Canvas)
	}
	b.save("c2", "cursor", "note", "字", 1, nil, Moment{})
	if s := b.scene(); s.Canvas.Selection != nil || s.Canvas.Table.ID != "all" {
		t.Fatalf("cleared on the other canvas %+v", s.Canvas)
	}
	site := b.site()
	site.Versions = slices.DeleteFunc(site.Versions, func(v session.Version) bool { return v.BPID == "note" })
	if _, err := ResolveScene(site); !errors.Is(err, ErrDamaged) {
		t.Fatal("accepted a missing version of the note", err)
	}
}

func TestSceneOfNewStudy(t *testing.T) {
	t.Parallel()
	s := bench(t, "jia").scene()
	if s.Focus != "canvas" || s.Target.Rule != "home" || s.Canvas != nil || s.Discussion != nil {
		t.Fatalf("home %+v", s)
	}
	b := bench(t, "jia")
	b.view("v", "a", Moment{})
	b.save("m1", "discuss_send", "b", "", 0, nil, Moment{})
	b.event("leave", "leave")
	site := b.site()
	b.save("d1", "discuss_draft", "b", "字", 1, nil, Moment{})
	b.save("d2", "discuss_draft", "b", "字字", 1, nil, Moment{})
	b.save("c1", "cursor", "b", "字字", 0, nil, Moment{})
	hole := b.site()
	hole.Versions = slices.DeleteFunc(hole.Versions, func(v session.Version) bool { return v.BPID == "b" && v.Version == 2 })
	lost, gap := site, site
	lost.Versions = nil
	gap.Moments = site.Moments[1:]
	for name, x := range map[string]Site{"breakpoint": lost, "version": hole, "journal": gap} {
		if _, err := ResolveScene(x); !errors.Is(err, ErrDamaged) {
			t.Fatal("accepted a missing", name, err)
		}
	}
}
