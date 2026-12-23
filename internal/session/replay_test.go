package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"

	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type message struct{ task, id, text string }
type replay struct {
	t *testing.T
	fixtures
	id       string
	step     int
	windows  map[string]*Store
	s        *Store
	latest   map[string]Breakpoint
	versions map[string]int
	current  map[string]*Discussion
	messages map[string]message
	tasks    map[string]string
	external map[string]string
	pending  *Write
	elapsed  float64
	expected []Event
	gaps     gaps
	evidence []evidence
	original *Version
	checks   int
}

func replaySuite(t *testing.T, f fixtures, cases []scenario) {
	var mu sync.Mutex
	var inventory gaps
	var steps, checks int
	t.Run("synthetic-ids", func(t *testing.T) {
		t.Cleanup(func() {
			if !t.Failed() {
				t.Logf("synthetic-ids scenarios=%d steps=%d checkpoints=%d", len(cases), steps, checks)
				checkGaps(t, inventory)
			}
		})
		for _, sc := range cases {
			t.Run(sc.ID, func(t *testing.T) {
				t.Parallel()
				r := &replay{t: t, fixtures: f.local(t), id: sc.ID, windows: map[string]*Store{}, latest: map[string]Breakpoint{}, versions: map[string]int{}, current: map[string]*Discussion{}, messages: map[string]message{}, tasks: map[string]string{}, external: map[string]string{}}
				r.run(sc)
				mu.Lock()
				defer mu.Unlock()
				steps += len(sc.Steps)
				checks += r.checks
				inventory = append(inventory, r.gaps...)
			})
		}
	})
}
func (r *replay) run(sc scenario) {
	t := r.t
	if len(sc.Rules) == 0 || len(sc.Steps) == 0 || len(sc.Expect) == 0 {
		t.Fatal("incomplete scenario")
	}
	lines := expectedLines(t, sc)
	r.s = fresh(t)
	r.windows["w1"] = r.s
	for _, d := range sc.Breakpoints {
		place, ok := r.places[d.Place]
		if !ok || r.latest[d.ID].Kind != "" {
			t.Fatal("invalid declaration", d.ID)
		}
		field := "text"
		if d.Kind == "discussion" {
			field = "draft"
		}
		if d.Surface != "note" && d.Surface != "discussion" {
			t.Fatal("unsupported surface")
		}
		bp := Breakpoint{Kind: d.Kind, Place: place, Viewport: Viewport{Map: place.Map, Zoom: 1}, Editor: Editor{Surface: d.Surface, Target: marshal(t, place.Object), Fields: map[string]json.RawMessage{field: json.RawMessage(`""`)}, Focus: Focus{Field: field, Direction: "none"}}}
		if place.Object.Kind == "selection" {
			bp.Selection = &r.selection
		}
		r.latest[d.ID] = bp
	}
	points := map[int][]row{}
	for _, p := range sc.Expect {
		n := take[int](t, p, "after")
		if n < 1 || n > len(sc.Steps) {
			t.Fatal("checkpoint index")
		}
		points[n] = append(points[n], p)
	}
	for i, x := range sc.Steps {
		r.step = i + 1
		r.execute(x)
		exhausted(t, x)
		for _, p := range points[r.step] {
			r.flush()
			r.check(p)
			exhausted(t, p)
		}
	}
	r.flush()
	log, e := r.s.Events()
	must(t, e)
	if !matchesLines(log, lines) || !sequence(log, r.expected) {
		t.Fatalf("unexpected journal sequence, got %d want %d", len(log), len(r.expected))
	}
	again, err := r.s.Events()
	must(t, err)
	if !reflect.DeepEqual(Fold(log), Fold(again)) || !reflect.DeepEqual(Fold(log), r.state()) {
		t.Fatal("non-deterministic replay")
	}
	r.verifyDrafts()
	switch sc.ID {
	case "flush-before-mark":
		if len(log) != 4 || log[0].Type != "edit" || log[1].Pos.Version != 1 || r.body("bpB") != "先核" {
			t.Fatal("flush/coalescing")
		}
	case "cursor-zoom-only":
		if r.body("bpC") != "先核实对原文" {
			t.Fatal("cursor insertion")
		}
	case "v325-edit-browse-hint":
		if r.body("bpA") != "还需再核对" {
			t.Fatal("reopened insertion")
		}
	case "same-text-two-marks":
		a, b := r.messages["a1"], r.messages["a2"]
		if a.id == b.id || a.text != b.text || a.text == "" {
			t.Fatal("repeated replies")
		}
	}
}
func sequence(log, want []Event) bool {
	if len(log) != len(want) {
		return false
	}
	for i, ev := range log {
		if _, err := time.Parse(time.RFC3339Nano, ev.At); err != nil || ev.Seq != int64(i+1) || ev.Study != t01 {
			return false
		}
		ev.At = ""
		ev.Seq = 0
		ev.Study = refs.Study{}
		if !reflect.DeepEqual(ev, want[i]) {
			return false
		}
	}
	return true
}
func TestRejectSubstitutedLeave(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"switch", "open_study"} {
		e := event("x", kind)
		if kind == "switch" {
			e.To = "changes"
		}
		bad := event("x", "leave")
		bad.EventsSeq = new(int64)
		bad.Seq = 1
		bad.At = "2026-01-01T00:00:00Z"
		bad.RequestID = "w1-1"
		e.RequestID = bad.RequestID
		op := kind
		if kind == "open_study" {
			op = "reopen"
		}
		lines := expectedLines(t, scenario{Steps: []row{{"op": marshal(t, op), "to": marshal(t, e.To)}}})
		if !matchesLines([]Event{e}, lines) || matchesLines([]Event{bad}, lines) || sequence([]Event{bad}, []Event{e}) {
			t.Fatal("accepted leave for", kind)
		}
	}
}
func (r *replay) gap(item, missing, owner string) { r.gaps.add(r.id, r.step, item, missing, owner) }
func (r *replay) state() State                    { s, e := r.s.ReadState(); must(r.t, e); return s }
func (r *replay) body(id string) string {
	ed := r.latest[id].Editor
	var text string
	must(r.t, json.Unmarshal(ed.Fields[ed.Focus.Field], &text))
	return text
}
func (r *replay) pos(id string, n int) *Position {
	b := r.latest[id]
	return &Position{Place: b.Place, Viewport: b.Viewport, Filters: map[string]json.RawMessage{"in_sample": json.RawMessage("true")}, Breakpoint: &id, Version: n, Discussion: r.current[id]}
}
func (r *replay) flush() {
	if r.pending == nil {
		return
	}
	w := *r.pending
	r.pending = nil
	r.commit(w, 0)
}
func (r *replay) commit(w Write, code int) bool {
	t := r.t
	v, ev, e := r.s.WriteBreakpoint(w)
	if !r.accept(e, code, *w.Event) {
		return false
	}
	if v.Version != w.BaseVersion+1 || ev == nil || !reflect.DeepEqual(v.Breakpoint, w.Breakpoint) {
		t.Fatal("saved snapshot", r.step)
	}
	r.versions[w.BPID] = v.Version
	r.latest[w.BPID] = v.Breakpoint
	return true
}
func (r *replay) accept(err error, code int, ev Event) bool {
	t := r.t
	t.Helper()
	if code != 0 {
		var c *Conflict
		if !(code == 409 && errors.As(err, &c) || code == 400 && errors.Is(err, ErrInvalid)) {
			t.Fatalf("step %d want %d got %v", r.step, code, err)
		}
		return false
	}
	if err != nil {
		t.Fatalf("step %d %s: %v", r.step, ev.Type, err)
	}
	r.expected = append(r.expected, ev)
	return true
}

func (r *replay) execute(x row) {
	t := r.t
	op := take[string](t, x, "op")
	window := optional(t, x, "window", "w1")
	if window != "w1" && window != "w2" {
		t.Fatal("window")
	}
	var id string
	switch op {
	case "edit", "cursor", "discuss_send", "discuss_draft", "discuss_read", "mark_set", "todo_create":
		id = take[string](t, x, "breakpoint")
	}
	if id != "" && r.latest[id].Kind == "" {
		t.Fatal("unknown breakpoint", id)
	}
	if r.pending != nil && op != "wait" && (op != "edit" || id != r.pending.BPID || r.elapsed >= 5 || r.windows[window] != r.s) {
		r.flush()
	}
	if r.windows[window] == nil {
		r.windows[window] = &Store{Workspace: r.s.Workspace, Study: r.s.Study}
	}
	r.s = r.windows[window]
	ui := op
	if op == "external" {
		var k string
		must(t, json.Unmarshal(x["kind"], &k))
		ui += "." + k
	}
	r.gap(ui, "desktop replay", "P05-E")
	code := 0
	if _, ok := x["expect_error"]; ok {
		code = take[int](t, x, "expect_error")
		if code != 400 && code != 409 || op == "external" || op == "wait" || op == "assert" {
			t.Fatal("invalid expect_error")
		}
	}
	if code != 0 || op == "external" {
		old := r.state()
		log, err := r.s.Events()
		must(t, err)
		defer func() {
			now := r.state()
			after, err := r.s.Events()
			must(t, err)
			if !reflect.DeepEqual(log, after) || !reflect.DeepEqual(old, now) || !reflect.DeepEqual(Resolve(old), Resolve(now)) {
				t.Fatal("external or rejected step changed session", r.step)
			}
		}()
	}
	req := fmt.Sprintf("%s-%d", window, r.step)
	ev := event(req, op)
	switch op {
	case "wait":
		seconds := take[float64](t, x, "seconds")
		if seconds < 0 {
			t.Fatal("negative wait")
		}
		r.elapsed += seconds
		if r.elapsed >= 5 {
			r.flush()
		}
		return
	case "external":
		r.arrive(x, req)
		return
	case "assert":
		r.check(x)
		r.compareEvidence()
		return
	case "edit", "cursor":
		if id == "" || r.latest[id].Kind != "edit" {
			t.Fatal("edit target")
		}
		b := r.latest[id]
		b.Editor.Fields = maps.Clone(b.Editor.Fields)
		if op == "edit" {
			text := []rune(r.body(id))
			f := b.Editor.Focus
			insert := []rune(optional(t, x, "text", "字"))
			next := string(text[:f.Start]) + string(insert) + string(text[f.End:])
			if next == string(text) {
				t.Fatal("unchanged edit")
			}
			b.Editor.Fields[f.Field] = marshal(t, next)
			at := f.Start + len(insert)
			b.Editor.Focus = Focus{f.Field, at, at, "none"}
			ev.Surface = b.Editor.Surface
		}
		b.Editor.Focus = optional(t, x, "focus", b.Editor.Focus)
		b.Viewport = optional(t, x, "viewport", Viewport{Map: b.Place.Map, Zoom: 1})
		b.EventsSeq = int64(100 + r.step)
		n := r.versions[id]
		ev.Pos = r.pos(id, n+1)
		ev.Pos.Viewport = b.Viewport
		w := Write{id, req, n, b, &ev}
		if op == "cursor" || code != 0 {
			r.commit(w, code)
			return
		}
		if r.pending == nil {
			r.elapsed = 0
		}
		r.pending = &w
		r.latest[id] = b
		return
	case "discuss_send", "discuss_read", "discuss_draft":
		r.discuss(x, id, ev, code)
		return
	case "view":
		p, ok := r.places[take[string](t, x, "place")]
		if !ok {
			t.Fatal("view")
		}
		ev.Pos = &Position{Place: p, Viewport: optional(t, x, "viewport", Viewport{Map: p.Map, Zoom: 1}), Filters: map[string]json.RawMessage{}}
	case "switch":
		ev.To = take[string](t, x, "to")
	case "close":
		ev.Type = "leave"
		ev.EventsSeq = new(int64(100 + r.step))
	case "reopen":
		r.s = &Store{Workspace: r.s.Workspace, Study: r.s.Study}
		r.windows[window] = r.s
		r.verifyDrafts()
		target := r.verifyRestore()
		if target.Pos != nil && target.Pos.Breakpoint != nil {
			bp := *target.Pos.Breakpoint
			latest, e := r.s.ReadBreakpoint(bp, 0)
			must(t, e)
			r.latest[bp] = latest.Breakpoint
		}
		ev.Type = "open_study"
	case "mark_set", "mark_change", "mark_cancel":
		ev.MarkID = take[string](t, x, "mark_id")
		ev.MarkBase = new(optional(t, x, "mark_base", r.state().MarkVersion))
		if op != "mark_cancel" {
			ev.Condition = new(take[Condition](t, x, "condition"))
		}
		if op == "mark_set" {
			ev.Pos = r.pos(id, optional(t, x, "version", r.versions[id]))
		}
	case "todo_create", "todo_done":
		ev.TodoID = take[string](t, x, "todo_id")
		if op == "todo_create" {
			ev.Breakpoint = id
			ev.Title = take[string](t, x, "title")
		}
	case "classes_set":
		ev.ClassesBase = new(optional(t, x, "classes_base", r.state().ClassesVersion))
		ev.Classes = take[Classes](t, x, "classes")
	default:
		t.Fatal("unsupported operation", op)
	}
	var before State
	if op == "switch" {
		before = r.state()
	}
	_, err := r.s.Append(ev)
	if !r.accept(err, code, ev) {
		return
	}
	switch op {
	case "close":
		delete(r.windows, window)
	case "switch":
		after := r.state()
		if !reflect.DeepEqual(before, after) {
			t.Fatal("switch changed positions or mark")
		}
		r.readTarget(ev.To, after)
	}
}
func (r *replay) discuss(x row, id string, ev Event, code int) {
	t := r.t
	alias := take[string](t, x, "task_id")
	msg := take[*string](t, x, "message_id")
	task := r.tasks[alias]
	first := task == ""
	if first {
		if ev.Type != "discuss_send" {
			t.Fatal("missing task")
		}
		task = "synthetic-" + alias
	}
	d := &Discussion{TaskID: task, End: 4}
	b := r.latest[id]
	b.Editor.Fields = maps.Clone(b.Editor.Fields)
	var text string
	switch ev.Type {
	case "discuss_send":
		if msg == nil {
			t.Fatal("missing message")
		}
		d.MessageID = &ev.RequestID
		text = optional(t, x, "text", map[bool]string{true: "为什么算重复？", false: "请再核对一次"}[first])
		for _, m := range optional(t, x, "materials", []string{}) {
			if m == "excerpt" {
				v, e := baseline.OpenVerified(r.archive(t, r.places["long-base"].Run))
				must(t, e)
				b, e := v.Evidence("evidence/files/support/excerpt.txt")
				v.Close()
				must(t, e)
				if len(b) == 0 {
					t.Fatal("excerpt")
				}
			} else if _, ok := r.places[m]; !ok {
				t.Fatal("material", m)
			}
		}
	case "discuss_read":
		if msg == nil || r.messages[*msg].task != task {
			t.Fatal("unregistered message")
		}
		m := r.messages[*msg]
		d.MessageID = &m.id
	case "discuss_draft":
		if msg != nil {
			t.Fatal("draft message")
		}
		text = take[string](t, x, "text")
		b.Editor.Fields["draft"] = marshal(t, text)
		n := len([]rune(text))
		b.Editor.Focus = Focus{"draft", n, n, "none"}
		d.Start = n
		d.End = n
	}
	n := r.versions[id]
	ev.Pos = r.pos(id, n+1)
	ev.Pos.Discussion = d
	b.EventsSeq = int64(100 + r.step)
	if !r.commit(Write{id, ev.RequestID, n, b, &ev}, code) {
		return
	}
	r.current[id] = d
	if ev.Type == "discuss_send" {
		if first {
			r.tasks[alias] = task
			r.gap("create discussion", "discussion endpoint", "P05-C")
		} else {
			r.gap("message", "discussion endpoint", "P05-C")
		}
		if r.messages[*msg].id != "" {
			t.Fatal("duplicate alias")
		}
		r.messages[*msg] = message{task, ev.RequestID, text}
	}
}
func (r *replay) arrive(x row, req string) {
	t := r.t
	kind := take[string](t, x, "kind")
	job := "synthetic-job-" + req
	task := ""
	if _, ok := x["task_id"]; ok {
		task = r.tasks[take[string](t, x, "task_id")]
		if task == "" {
			t.Fatal("unknown task")
		}
	}
	switch kind {
	case "reply":
		msg := take[string](t, x, "message_id")
		if task == "" || r.messages[msg].id != "" {
			t.Fatal("reply alias")
		}
		file, index := "repeated", 0
		if msg == "a2" {
			index = 1
		} else if msg == "late" {
			file, index = "discussion", 1
		} else if msg != "a1" {
			t.Fatal("reply")
		}
		var model struct {
			Turns []struct{ Response struct{ Text string } }
		}
		must(t, json.Unmarshal(data(t, samples+"/model/"+file+".json"), &model))
		r.messages[msg] = message{task, job, model.Turns[index].Response.Text}
	case "suggest", "work_complete":
		if _, ok := r.places[take[string](t, x, "place")]; !ok {
			t.Fatal("arrival position")
		}
		if kind == "suggest" {
			r.gap("pan", "reminder UI", "P05-D")
			r.gap("scroll", "reminder UI", "P05-D")
		}
	default:
		t.Fatal("unsupported external", kind)
	}
	r.external[job] = kind
	r.gap("external."+kind, "real job event", "P05-C")
}
