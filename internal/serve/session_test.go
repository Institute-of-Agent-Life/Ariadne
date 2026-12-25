package serve

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

const siteOf = "session/t01?synthetic=true"

// kill ends the core at once, like a power cut.
func (s *service) kill(t *testing.T) {
	t.Helper()
	must(t, s.cmd.Process.Kill())
	if s.cmd.Wait() == nil {
		t.Fatal("expected SIGKILL")
	}
	s.stdin.Close()
}

func answer[T any](t *testing.T, s endpoint, path string, in any) T {
	t.Helper()
	return unpack[T](t, s.check(t, path, in, 200))
}

// refusal is what a window gets instead of an answer.
type refusal struct {
	Error          problem
	Latest         json.RawMessage
	Mark           *session.Mark
	MarkVersion    int64 `json:"mark_version"`
	ClassesVersion int64 `json:"classes_version"`
	Study          *record.Study
	Field          string
}

func (s endpoint) refuses(t *testing.T, status int, code, path string, in any) refusal {
	t.Helper()
	x := unpack[refusal](t, s.check(t, path, in, status))
	if x.Error.Code != code || x.Error.Message == "" {
		t.Fatalf("%s: %+v", path, x)
	}
	return x
}

func runDigest(t *testing.T, runs, run string) string {
	t.Helper()
	v, e := baseline.OpenVerified(filepath.Join(runs, run))
	must(t, e)
	defer v.Close()
	return v.RunSHA256()
}

func placeIn(run, sha, branch, kind, id string) session.Place {
	o := lineage.Object{Kind: kind, ID: id}
	return session.Place{Branch: branch, Run: run, RunSHA256: sha, Map: "tree", Object: session.Object{Kind: kind, ID: id, Version: run},
		Context: lineage.Context{Study: "t01", Branch: branch, Run: run, Map: "tree", Object: o, Sample: []string{}}}
}

// draft is a note as the window saves it, with the event that it was edited.
func draft(request, id string, base int, p session.Place, text string, at int) session.Write {
	view := session.Viewport{Map: "tree", X: 1, Y: 2, Zoom: 1}
	w := session.Write{BPID: id, RequestID: request, BaseVersion: base, Breakpoint: session.Breakpoint{Kind: "edit", Place: p, Viewport: view, Anchors: []session.Anchor{},
		Editor: session.Editor{Surface: "note", Target: json.RawMessage(`{"node":"n1"}`), Fields: map[string]json.RawMessage{"text": encoded(text)}, Focus: session.Focus{Field: "text", Start: at, End: at, Direction: "none"}}}}
	w.Event = &session.Event{Actor: "researcher", Type: "edit", RequestID: request, Surface: "note", Pos: &session.Position{Place: p, Viewport: view, Filters: map[string]json.RawMessage{}, Breakpoint: &w.BPID, Version: base + 1}}
	return w
}

type writtenBreakpoint struct {
	Breakpoint session.Version
	Event      *session.Event
}

// The researcher types, sets a mark and leaves. The machine loses power, and the
// next day the window finds the place, the draft and the caret again.
func TestSceneAfterPowerCut(t *testing.T) {
	t.Parallel()
	f := newExperiment(t, nil)
	f.build(t)
	s := f.start(t)
	empty := answer[sceneView](t, s.endpoint, siteOf, nil)
	if empty.Restoration.Target.Rule != "home" || empty.Breakpoints == nil || empty.State.Mark != nil {
		t.Fatalf("%+v", empty)
	}
	p := placeIn(f.base, runDigest(t, f.runs, f.base), "base", "record", "c00650")
	first := draft("typed-1", "bp1", 0, p, "明天接着写", 5)
	one := answer[writtenBreakpoint](t, s.endpoint, "session/t01/breakpoints?synthetic=true", first)
	mark := session.Event{Actor: "researcher", Type: "mark_set", RequestID: "mark-1", MarkID: "m1", Pos: first.Event.Pos, Condition: &session.Condition{Kind: "pinned"}, MarkBase: new(int64)}
	events := "session/t01/events?synthetic=true"
	marked := answer[struct{ Event session.Event }](t, s.endpoint, events, mark)
	other := placeIn(f.base, p.RunSHA256, "base", "coefficient", "x")
	answer[writtenBreakpoint](t, s.endpoint, "session/t01/breakpoints?synthetic=true", draft("typed-2", "bp2", 0, other, "别处", 0))
	s.kill(t)

	s = f.start(t)
	got := answer[sceneView](t, s.endpoint, siteOf, nil)
	if r := got.Restoration; r.Target.Rule != "mark" || r.Target.Pos.Place.Object.ID != "c00650" || r.FocusState != "ok" || r.Editor.Focus.Start != 5 || string(r.Editor.Fields["text"]) != `"明天接着写"` {
		t.Fatalf("%+v", r)
	}
	if len(got.Breakpoints) != 2 || got.State.LastEdit.Seq != 3 {
		t.Fatalf("%+v", got)
	}
	// The window lost the answers and sends everything again.
	if again := answer[writtenBreakpoint](t, s.endpoint, "session/t01/breakpoints?synthetic=true", first); !reflect.DeepEqual(again, one) {
		t.Fatalf("%+v %+v", again, one)
	}
	if again := answer[struct{ Event session.Event }](t, s.endpoint, events, mark); !reflect.DeepEqual(again, marked) {
		t.Fatalf("%+v %+v", again, marked)
	}
	before := snapshot(t, f.work+"/sessions")
	for range 3 { // reconnecting only reads
		if again := answer[sceneView](t, s.endpoint, siteOf, nil); !reflect.DeepEqual(again, got) {
			t.Fatalf("%+v", again)
		}
	}
	if after := snapshot(t, f.work+"/sessions"); !reflect.DeepEqual(before, after) {
		t.Fatal("reading changed the scene")
	}
}

// Whoever comes second is told what there is now, and overwrites nothing.
func TestSceneConflicts(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	to := func(path string, in any) refusal {
		t.Helper()
		code, got := l.call(path, in)
		x := unpack[refusal](t, got)
		if code != 409 || x.Error.Code != "conflict" {
			t.Fatal(code, string(got))
		}
		return x
	}
	p := placeIn(l.base, l.sha, "base", "record", "c00650")
	const drafts, events = "session/t01/breakpoints?synthetic=true", "session/t01/events?synthetic=true"
	var one writtenBreakpoint
	l.ask(drafts, draft("w1", "bp", 0, p, "甲", 1), &one)
	x := to(drafts, draft("w2", "bp", 0, p, "乙", 1))
	if latest := unpack[session.Version](t, x.Latest); !reflect.DeepEqual(latest, one.Breakpoint) || !strings.Contains(x.Error.Message, "更新的版本") {
		t.Fatalf("%+v", x)
	}
	to(drafts, draft("w1", "bp", 0, p, "丙", 1)) // the same request with other words

	pos := draft("w1", "bp", 0, p, "", 0).Event.Pos
	set := func(request, id string, base int64) session.Event {
		return session.Event{Actor: "researcher", Type: "mark_set", RequestID: request, MarkID: id, Pos: pos, Condition: &session.Condition{Kind: "pinned"}, MarkBase: &base}
	}
	// Two windows set a mark from the same state.
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := range codes {
		wg.Go(func() { codes[i], _ = l.call(events, set(fmt.Sprint("m", i), fmt.Sprint("mark", i), 0)) })
	}
	wg.Wait()
	if codes[0]+codes[1] != 200+409 {
		t.Fatal(codes)
	}
	if x = to(events, set("late", "mark2", 0)); x.Mark == nil || x.MarkVersion != x.Mark.Seq || !strings.Contains(x.Error.Message, "现在的标记") {
		t.Fatalf("%+v", x)
	}
	zero := int64(0)
	classes := session.Event{Actor: "researcher", Type: "classes_set", RequestID: "c1", Classes: session.Classes{"view": session.Research}, ClassesBase: &zero}
	l.ask(events, classes, nil)
	classes.RequestID = "c2"
	if x = to(events, classes); x.ClassesVersion == 0 {
		t.Fatalf("%+v", x)
	}
	// What the store does not take names the field.
	bad := draft("w3", "bp3", 0, p, "", 0)
	bad.Place.RunSHA256 = ""
	code, got := l.call(drafts, bad)
	if x = unpack[refusal](t, got); code != 400 || x.Field != "place.run_sha256" {
		t.Fatal(code, string(got))
	}
	// A message is only recorded by sending it.
	saying, bp, message := *pos, "bp", "d1"
	saying.Breakpoint, saying.Version, saying.Discussion = &bp, 1, &session.Discussion{TaskID: "agent-none", MessageID: &message}
	send := session.Event{Actor: "researcher", Type: "discuss_send", RequestID: message, Pos: &saying}
	fake := draft("w4", "bp4", 0, p, "", 0)
	fake.Event.Type = "discuss_send"
	for path, in := range map[string]any{events: send, drafts: fake} {
		if code, got := l.call(path, in); code != 400 || !strings.Contains(string(got), "只能从讨论里送出") {
			t.Fatal(code, string(got))
		}
	}
	// Neither a hint nor an assistant is a researcher.
	l.refused(400, "bad_request", events, session.Event{Actor: "assistant", Type: "open_study", RequestID: "a1"})
	for _, path := range []string{"session/t01", "session/t01?synthetic=yes", "session/t01?synthetic=true&synthetic=false"} {
		l.refused(400, "bad_request", path, nil)
	}
	l.refused(404, "not_found", "session/a%2Fb?synthetic=true", nil)
	l.refused(404, "not_found", "session/a%2Fb/breakpoints/bp/relink?synthetic=true", object{})
}

// twin adds a run that says it belongs to the real study of the same name.
func twin(t *testing.T, runs, run string) string {
	t.Helper()
	id := run + "-real"
	must(t, os.CopyFS(filepath.Join(runs, id), os.DirFS(filepath.Join(runs, run))))
	file := filepath.Join(runs, id, "manifest.json")
	must(t, os.Chmod(file, 0600))
	m := unpack[object](t, contents(t, file))
	m["synthetic"] = false
	must(t, os.WriteFile(file, raw(t, m), 0600))
	return id
}

// A real study and a synthetic one of the same name are two studies. Nothing of
// one is put at a place in the other.
func TestStudiesOfOneName(t *testing.T) {
	t.Parallel()
	const drafts, events = "session/t01/breakpoints?synthetic=", "session/t01/events?synthetic="
	l := newLab(t)
	run := twin(t, l.runs, l.base)
	ours := draft("w1", "bp", 0, placeIn(l.base, l.sha, "base", "record", "c00650"), "甲", 1)
	theirs := draft("w2", "bp2", 0, placeIn(run, l.sha, "base", "record", "c00650"), "乙", 1)
	view := func(w session.Write) session.Event {
		return session.Event{Actor: "researcher", Type: "view", RequestID: "v-" + w.RequestID, Pos: &session.Position{Place: w.Place, Viewport: w.Viewport, Filters: map[string]json.RawMessage{}}}
	}
	l.ask(drafts+"true", ours, nil)
	before := snapshot(t, l.work+"/sessions")
	l.refused(409, "other_study", drafts+"true", theirs)
	l.refused(409, "other_study", events+"true", view(theirs))
	l.refused(409, "other_study", drafts+"false", ours)
	l.refused(409, "other_study", events+"false", view(ours))
	// The place is right, and something else in the draft is not.
	must(t, os.MkdirAll(l.work+"/tasks/agent-theirs", 0700))
	must(t, os.WriteFile(l.work+"/tasks/agent-theirs/task.json", []byte(`{"task_id":"agent-theirs","study":"t01","synthetic":false}`), 0600))
	r, e := lineage.Open(filepath.Join(l.runs, l.base)).Record("c00650")
	must(t, e)
	for name, spoil := range map[string]func(*session.Write){
		"anchor": func(w *session.Write) {
			w.Anchors = []session.Anchor{{Run: run, RunSHA256: l.sha, Record: "c00650", RecordSHA256: digest(*r.Text), Start: 0, End: len([]rune(*r.Text)), Text: *r.Text}}
		},
		"piece": func(w *session.Write) {
			w.Selection = &session.Selection{Pieces: []session.Piece{{Run: run, Record: "c00650", Start: 0, End: 1}}}
		},
		"discussion": func(w *session.Write) {
			w.Editor.Surface, w.Editor.Target = "discussion", json.RawMessage(`{"task_id":"agent-theirs"}`)
		},
		"event": func(w *session.Write) { *w.Event = view(theirs) },
	} {
		w := draft("w3", "bp3", 0, ours.Place, "丙", 1)
		spoil(&w)
		if code, got := l.call(drafts+"true", w); code != 409 || !strings.Contains(string(got), "other_study") {
			t.Errorf("%s: %d %s", name, code, got)
		}
	}
	if after := snapshot(t, l.work+"/sessions"); !reflect.DeepEqual(before, after) {
		maps.DeleteFunc(after, func(name, text string) bool { return before[name] == text })
		t.Fatal("something was written", after)
	}
	// The same ids in the real one are other drafts and other notes.
	theirs = draft("w1", "bp", 0, theirs.Place, "乙", 1)
	l.ask(drafts+"false", theirs, nil)
	note := func(synthetic bool, text string) object {
		return object{"request_id": "n1", "study": object{"id": "t01", "synthetic": synthetic}, "branch": "base", "node": "n1", "base_version": 0, "text": text}
	}
	l.ask("notes", note(true, "甲"), nil)
	l.ask("notes", note(false, "乙"), nil)
	for kind, text := range map[string]string{"true": "甲", "false": "乙"} {
		var at struct{ Breakpoints []session.Version }
		var kept struct{ Note *notes.Version }
		l.ask("session/t01?synthetic="+kind, nil, &at)
		l.ask("notes?study=t01&branch=base&node=n1&synthetic="+kind, nil, &kept)
		if len(at.Breakpoints) != 1 || string(at.Breakpoints[0].Editor.Fields["text"]) != `"`+text+`"` || kept.Note.Text != text {
			t.Fatalf("%s: %+v %+v", kind, at, kept.Note)
		}
	}
	for _, x := range []object{{"id": "t01"}, {"id": "", "synthetic": true}, {"id": "../t01", "synthetic": true}} {
		l.refused(400, "bad_request", "notes", object{"request_id": "n1", "study": x, "branch": "base", "node": "n1", "base_version": 0, "text": "定义"})
	}
}

// A selection and a discussion belong to a study too, wherever something refers to
// them. A task that does not say which kind of study it is from cannot be told.
func TestReferencesToOtherStudies(t *testing.T) {
	t.Parallel()
	const drafts, events = "session/t01/breakpoints?synthetic=true", "session/t01/events?synthetic=true"
	l := newTalks(t, "summary")
	real := genuine(t, l.runs)
	theirs := l.pick(real, "base")
	mine := placeIn(l.base, l.sha, "base", "selection", l.selection.ID)
	task := l.talk("discussions", l.topic("d1", "怎么看？")).Discussion.TaskID
	l.answered(task)
	for id, says := range map[string]string{"agent-old": `{"task_id":"agent-old","study":"t01"}`, "agent-torn": `{"task_id":`} {
		must(t, os.MkdirAll(l.work+"/tasks/"+id, 0700))
		must(t, os.WriteFile(l.work+"/tasks/"+id+"/task.json", []byte(says), 0600))
	}
	p := placeIn(l.base, l.sha, "base", "selection", theirs)
	pos := session.Position{Place: p, Viewport: session.Viewport{Map: "tree", Zoom: 1}, Filters: map[string]json.RawMessage{}}
	before := snapshot(t, l.work+"/sessions")
	kept := snapshot(t, l.work+"/discussions")
	refuse := func(name, code, path string, in any, says string) {
		t.Helper()
		if n, got := l.call(path, in); n != 409 || unpack[refusal](t, got).Error.Code != code || !strings.Contains(string(got), says) {
			t.Errorf("%s: %s: %d %s", name, path, n, got)
		}
	}
	w := draft("w1", "bp", 0, p, "甲", 1)
	refuse("draft", "other_study", drafts, w, "")
	w = draft("w1", "bp", 0, mine, "甲", 1)
	w.Event.Pos.Place = p
	refuse("event of a draft", "other_study", drafts, w, "")
	refuse("view", "other_study", events, session.Event{Actor: "researcher", Type: "view", RequestID: "v1", Pos: &pos}, "")
	refuse("decision", "other_study", events, session.Event{Actor: "researcher", Type: "decide", RequestID: "v2", Place: &p, Ref: "dec-1"}, "")
	at := pos
	at.Breakpoint, at.Version = &task, 1
	refuse("message", "other_study", "discussions/"+task+"/messages", object{"request_id": "m1", "text": "再问", "pos": at}, "")
	about := func(task string) session.Write {
		w := draft("w-"+task, "bp-"+task, 0, mine, "甲", 1)
		w.Kind, w.Event = "discussion", nil
		w.Editor.Surface, w.Editor.Target = "discussion", raw(t, object{"task_id": task})
		w.Editor.Fields, w.Editor.Focus.Field = map[string]json.RawMessage{"draft": encoded("甲")}, "draft"
		return w
	}
	read := *l.sends()[0].Pos
	read.Discussion = &session.Discussion{TaskID: "agent-old", MessageID: read.Discussion.MessageID}
	refuse("old task", "unverified", drafts, about("agent-old"), "agent-old")
	refuse("old task", "unverified", events, session.Event{Actor: "researcher", Type: "discuss_read", RequestID: "v3", Pos: &read}, "agent-old")
	if !reflect.DeepEqual(snapshot(t, l.work+"/sessions"), before) || !reflect.DeepEqual(snapshot(t, l.work+"/discussions"), kept) {
		t.Fatal("something was written")
	}
	// What cannot be read now is no reason to lose a draft.
	for _, task := range []string{"agent-torn", "agent-none"} {
		l.ask(drafts, about(task), nil)
	}
	l.ask(drafts, draft("w2", "bp2", 0, mine, "甲", 1), nil)
	l.ask(events, session.Event{Actor: "researcher", Type: "decide", RequestID: "v2", Place: &mine, Ref: "dec-1"}, nil)
}

// A run that was moved away is no reason to lose what is being typed.
func TestDraftWithoutRun(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	must(t, os.Rename(filepath.Join(l.runs, l.base), filepath.Join(l.work, "..", "moved")))
	l.ask("session/t01/breakpoints?synthetic=true", draft("w1", "bp", 0, placeIn(l.base, l.sha, "base", "record", "c00650"), "甲", 1), nil)
}

func TestNoteRoutes(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	const at = "notes?study=t01&synthetic=true&branch=base&node=n1"
	type answer struct{ Note *notes.Version }
	var got, one answer
	if l.ask(at, nil, &got); got.Note != nil {
		t.Fatal(got)
	}
	write := func(request string, base int, text string) object {
		return object{"request_id": request, "study": object{"id": "t01", "synthetic": true}, "branch": "base", "node": "n1", "base_version": base, "text": text}
	}
	l.ask("notes", write("n1", 0, "一"), &one)
	l.ask("notes", write("n1", 0, "一"), &got)
	if !reflect.DeepEqual(got, one) || one.Note.Version != 1 {
		t.Fatal(got, one)
	}
	for _, in := range []object{write("n2", 0, "二"), write("n1", 0, "三")} {
		code, b := l.call("notes", in)
		x := unpack[refusal](t, b)
		if latest := unpack[notes.Version](t, x.Latest); code != 409 || x.Error.Code != "conflict" || latest != *one.Note {
			t.Fatal(code, string(b))
		}
	}
	l.ask("notes", write("n2", 1, "二"), nil)
	if l.ask(at, nil, &got); got.Note.Text != "二" || got.Note.Version != 2 {
		t.Fatal(got)
	}
	if l.ask(at+"&version=1", nil, &got); *got.Note != *one.Note {
		t.Fatal(got)
	}
	l.refused(404, "not_found", at+"&version=9", nil)
	l.refused(400, "bad_request", at+"&version=0", nil)
	l.refused(400, "bad_request", "notes?study=t01&branch=base&node=n1", nil)
	in := write("n3", 2, "三")
	in["study"] = object{"id": "t01"}
	l.refused(400, "bad_request", "notes", in)
	in = write("n3", 2, "三")
	in["decision_request_id"] = "d1" // only a decision says so
	l.refused(400, "bad_request", "notes", in)
}

// The passage that a draft was about is found again, and only the researcher ties
// it to another one.
func TestAnchorRoutes(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	r, e := lineage.Open(filepath.Join(l.runs, l.base)).Record("c00650")
	must(t, e)
	text := []rune(*r.Text)
	anchor := func(end int) session.Anchor {
		return session.Anchor{Run: l.base, RunSHA256: l.sha, Record: "c00650", RecordSHA256: digest(*r.Text), Start: 0, End: end, Text: string(text[:end]), After: string(text[end:min(len(text), end+40)])}
	}
	in := object{"anchor": anchor(2), "run": l.base, "run_sha256": l.sha}
	var found session.AnchorResult
	if l.ask("anchors/resolve", in, &found); found.Status != "exact" || found.Caret == nil {
		t.Fatalf("%+v", found)
	}
	in["run"], in["run_sha256"] = l.other, runDigest(t, l.runs, l.other)
	if l.ask("anchors/resolve", in, &found); found.Status != "exact" {
		t.Fatalf("%+v", found)
	}
	// Both runs are of the synthetic study, and the address says so or nothing.
	kept := func() int {
		log, e := l.desk.site(record.Study{ID: "t01", Synthetic: true}).Events()
		must(t, e)
		return len(log)
	}
	was := kept()
	for _, at := range []string{"?study=t01&synthetic=false", "?study=t02&synthetic=true", "?study=t02"} {
		if code, got := l.call("anchors/resolve"+at, in); code != 400 || strings.Contains(string(got), string(text[:2])) {
			t.Error(at, code, string(got))
		}
	}
	if l.ask("anchors/resolve?study=t01&synthetic=true", in, &found); found.Status != "exact" || kept() != was {
		t.Fatalf("%+v", found)
	}
	in["run"] = twin(t, l.runs, l.base)
	l.refused(409, "other_study", "anchors/resolve", in)

	const drafts, link = "session/t01/breakpoints?synthetic=true", "session/t01/breakpoints/bp/relink?synthetic=true"
	w := draft("w1", "bp", 0, placeIn(l.base, l.sha, "base", "record", "c00650"), "批注", 1)
	w.Anchors = []session.Anchor{anchor(2)}
	l.ask(drafts, w, nil)
	ask := func(request string, base int, a session.Anchor) object {
		return object{"request_id": request, "base_version": base, "anchors": []session.Anchor{a}, "by": "tester"}
	}
	answers := make([]writtenBreakpoint, 3) // the same request, also at the same time
	send := func(i int) {
		if code, b := l.call(link, ask("r1", 1, anchor(1))); code != 200 || json.Unmarshal(b, &answers[i]) != nil {
			t.Error(code, string(b))
		}
	}
	second := make(chan struct{})
	l.at("relink-compared", func() error {
		go func() { send(1); close(second) }()
		select {
		case <-second:
		case <-time.After(time.Second): // it waits for the first
		}
		return nil
	})
	send(0)
	<-second
	send(2)
	one := answers[0].Breakpoint
	for _, x := range answers {
		if !reflect.DeepEqual(x.Breakpoint, one) || one.Version != 2 || one.Relinks == nil || one.Relinks.By != "tester" || one.Relinks.Version != 1 || one.Anchors[0] != anchor(1) || string(one.Editor.Fields["text"]) != `"批注"` {
			t.Fatalf("%+v", x)
		}
	}
	wrong := anchor(1)
	wrong.Text = "异"
	l.refused(409, "anchor", link, ask("r2", 2, wrong))
	l.refused(409, "conflict", link, ask("r3", 1, anchor(2)))
	l.refused(409, "conflict", link, ask("r1", 1, anchor(2)))
	l.refused(404, "not_found", link, ask("r4", 7, anchor(2)))
	anonymous := ask("r5", 2, anchor(2))
	anonymous["by"] = " "
	l.refused(400, "bad_request", link, anonymous)
	// A passage of another study is there, but nothing of it is told.
	run := genuine(t, l.runs)
	foreign := anchor(2)
	foreign.Run, foreign.RunSHA256 = run, runDigest(t, l.runs, run)
	if code, got := l.call(link, ask("r6", 2, foreign)); code != 409 || unpack[refusal](t, got).Error.Code != "other_study" || strings.Contains(string(got), "candidates") || strings.Contains(string(got), string(text[:6])) {
		t.Fatal(code, string(got))
	}
	old, e := (&session.Store{Workspace: l.work, Study: refs.Study{ID: "t01", Synthetic: true}}).ReadBreakpoint("bp", 1)
	if must(t, e); old.Anchors[0] != anchor(2) || old.Relinks != nil {
		t.Fatalf("%+v", old)
	}

	// Typing on is no way to tie the draft to another passage.
	version := 2
	next := func(anchors ...session.Anchor) session.Write {
		w := draft(fmt.Sprint("next-", version), "bp", version, w.Place, "再写", 1)
		w.Anchors, w.Relinks = append([]session.Anchor{}, anchors...), one.Relinks
		return w
	}
	saved := func(w session.Write) {
		t.Helper()
		var got writtenBreakpoint
		l.ask(drafts, w, &got)
		if version++; got.Breakpoint.Version != version || !slices.Equal(got.Breakpoint.Anchors, w.Anchors) || !reflect.DeepEqual(got.Breakpoint.Relinks, one.Relinks) {
			t.Fatalf("%+v", got)
		}
	}
	l.refused(409, "relink", drafts, next(anchor(2)))
	l.refused(409, "anchor", drafts, next(anchor(1), wrong))
	forged := next(anchor(1))
	forged.Relinks = &session.Relink{Version: 1, By: "somebody", At: one.Relinks.At}
	l.refused(400, "bad_request", drafts, forged)
	fresh := draft("forged", "bp9", 0, w.Place, "新", 1)
	fresh.Relinks = one.Relinks
	l.refused(400, "bad_request", drafts, fresh)
	moved := anchor(1)
	moved.Caret = 1
	saved(next(moved)) // only the caret is elsewhere
	saved(next(anchor(1), anchor(2)))
	saved(next(anchor(2)))
	// The words of the researcher are kept also if the run cannot be read just now.
	must(t, os.Rename(filepath.Join(l.runs, l.other), filepath.Join(l.runs, "away")))
	unread := anchor(1)
	unread.Run = l.other
	saved(next(anchor(2), unread))
	must(t, os.Rename(filepath.Join(l.runs, "away"), filepath.Join(l.runs, l.other)))
	saved(next(anchor(2), unread)) // it was there before

	// Only the core knows what it showed.
	seen := session.Event{Actor: "system", Type: session.CoverageStarted, RequestID: "seen"}
	shown := session.Event{Actor: "system", Type: session.ResultShown, RequestID: "seen", Surface: "tree", Shown: &session.Shown{Run: l.base}}
	for _, x := range []session.Event{seen, shown} {
		for _, actor := range []string{"system", "researcher"} {
			x.Actor = actor
			with := next(anchor(2), unread)
			with.Event = &x
			for path, in := range map[string]any{drafts: with, "session/t01/events?synthetic=true": x} {
				if code, got := l.call(path, in); code != 400 || !strings.Contains(string(got), "核心自己记录") {
					t.Fatal(path, code, string(got))
				}
			}
		}
	}
}

// Records that somebody changed are reported, and nothing is written over them.
func TestDamagedScene(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	const drafts = "session/t01/breakpoints?synthetic=true"
	p := placeIn(l.base, l.sha, "base", "record", "c00650")
	l.ask(drafts, draft("w1", "bp", 0, p, "甲", 1), nil)
	found, e := filepath.Glob(l.work + "/sessions/*/breakpoints/bp/v1.json")
	must(t, e)
	if len(found) != 1 {
		t.Fatal(found)
	}
	file := found[0]
	must(t, os.Chmod(file, 0600))
	must(t, os.WriteFile(file, []byte(strings.Replace(string(contents(t, file)), "甲", "乙", 1)), 0600))
	l.refused(409, "damaged", siteOf, nil)
	l.refused(409, "damaged", drafts, draft("w2", "bp", 1, p, "丙", 1))
}
