package layout

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

// A step is one thing that happens to a discussion. These write a version:
//
//	draft, send, read  with their event and a new text
//	clear, sendoff     a draft without text, and a message with the present one
//	repeat             a draft of the present text with another caret
//	cursor             with its event, the text stays
//	write, copy        without an event, a new text or the present one
//
// These only log an event about a version that is there:
//
//	look, say, note    a reading, a message or a draft of the present version
//	back               a draft of the version before
//	borrow             a draft under the request id of the first version
//	point              a cursor at the present version, whoever wrote it
type step struct{ kind, bp, task string }

func (s step) versioned() bool {
	return !slices.Contains([]string{"look", "say", "note", "back", "borrow", "point"}, s.kind)
}
func (s step) sends() bool { return slices.Contains([]string{"send", "sendoff", "say"}, s.kind) }
func (s step) writes() bool {
	return s.sends() || slices.Contains([]string{"draft", "clear", "repeat", "note", "back", "borrow"}, s.kind)
}

type play struct {
	site Site
	past map[string][]session.Version
	b    *seat
}

func newPlay(b *seat) *play { return &play{past: map[string][]session.Version{}, b: b} }

// next builds what step number i writes. It reports false for a step that the
// session would refuse. Lengths and carets vary, so that a caret can also lie
// outside a later text.
func (p *play) next(i int, s step) (session.Write, bool) {
	past := p.past[s.bp]
	n := len(past)
	if n == 0 && !slices.Contains([]string{"draft", "send", "read", "clear", "write"}, s.kind) || s.kind == "back" && n < 2 {
		return session.Write{}, false
	}
	// The session takes a cursor only at a version that has the text and the
	// anchors of the one before.
	if s.kind == "point" && (n < 2 || jsonOf(past[n-1].Editor.Fields) != jsonOf(past[n-2].Editor.Fields) || jsonOf(past[n-1].Anchors) != jsonOf(past[n-2].Anchors)) {
		return session.Write{}, false
	}
	id := fmt.Sprintf("r%d", i)
	w := session.Write{BPID: s.bp, RequestID: id, BaseVersion: n}
	text := ""
	if n > 0 {
		w.Breakpoint = past[n-1].Breakpoint
		text, _ = draft(&past[n-1])
	} else {
		place := p.b.place("b", "flow_node", "clean-"+s.bp)
		w.Breakpoint = session.Breakpoint{Kind: "discussion", Place: place, Viewport: session.Viewport{Map: place.Map, Zoom: 1},
			Editor: session.Editor{Surface: "discussion", Target: json.RawMessage(`"` + s.bp + `"`)}}
	}
	switch s.kind {
	case "draft", "send", "read", "write":
		text = strings.Repeat("字", []int{4, 6, 1, 3, 5}[i%5]) + id
	case "clear":
		text = ""
	}
	if s.versioned() {
		raw, _ := json.Marshal(text)
		w.Editor.Fields = map[string]json.RawMessage{"draft": raw}
		at := max(0, utf8.RuneCountInString(text)-i%2)
		w.Editor.Focus = session.Focus{Field: "draft", Start: at, End: at, Direction: "none"}
		w.Selection = nil
		if i%3 > 0 {
			w.Selection = &session.Selection{Pieces: []session.Piece{{Run: "run-1", Record: id, End: 1}}}
		}
		if s.kind != "cursor" && s.kind != "repeat" {
			w.Anchors = []session.Anchor{{Run: "run-1", RunSHA256: strings.Repeat("1", 64), Record: id, RecordSHA256: strings.Repeat("2", 64), End: 1, Text: "甲"}}
		}
	}
	if s.task == "" {
		return w, true
	}
	about := n
	switch {
	case s.versioned():
		about++
	case s.kind == "back":
		about--
	case s.kind == "borrow":
		id = past[0].RequestID
		if slices.ContainsFunc(p.site.Moments, func(m Moment) bool { return m.RequestID == id }) {
			return w, false
		}
	}
	at := w.Breakpoint
	if s.kind == "back" {
		at = past[about-1].Breakpoint
	}
	e := &session.Event{Actor: "researcher", RequestID: id, Type: "discuss_draft", Pos: &session.Position{Place: at.Place, Viewport: at.Viewport,
		Filters: map[string]json.RawMessage{}, Breakpoint: &w.BPID, Version: about, Discussion: &session.Discussion{TaskID: s.task}}}
	switch {
	case s.sends():
		e.Type, e.Pos.Discussion.MessageID = "discuss_send", &id
	case s.kind == "read" || s.kind == "look":
		e.Type, e.Pos.Discussion.MessageID = "discuss_read", new("m1")
	case s.kind == "cursor" || s.kind == "point":
		e.Type = "cursor"
	}
	w.Event = e
	return w, true
}

// add plays a step in memory only.
func (p *play) add(i int, s step) bool {
	w, ok := p.next(i, s)
	if !ok {
		return false
	}
	if s.versioned() {
		v := session.Version{BPID: w.BPID, RequestID: w.RequestID, Version: w.BaseVersion + 1, Breakpoint: w.Breakpoint}
		if w.Event != nil {
			v.EventSHA256 = "stored with its event"
		}
		p.site.Versions = append(p.site.Versions, v)
		p.past[s.bp] = append(p.past[s.bp], v)
	}
	if w.Event != nil {
		e := *w.Event
		e.Seq = int64(len(p.site.Moments)) + 1
		p.site.Moments = append(p.site.Moments, Moment{Event: e})
	}
	return true
}

func (p *play) scene(t *testing.T) Scene {
	t.Helper()
	log := make([]session.Event, len(p.site.Moments))
	for i, m := range p.site.Moments {
		log[i] = m.Event
	}
	p.site.Restored = session.Restoration{FocusState: "ok", Target: session.Resolve(session.Fold(log))}
	out, err := ResolveScene(p.site)
	must(t, err)
	return out
}

// told is what the input surface has to show.
type told struct {
	task, bp, draft, state string
	version, caret         int
	source                 string // The step that the anchors come from.
	selection              *session.Selection
}

func shown(s Scene) *told {
	d := s.Discussion
	if d == nil {
		return nil
	}
	out := &told{d.TaskID, d.Breakpoint, d.Draft, d.CaretState, d.Version, d.Caret.End, "", d.Selection}
	if len(d.Anchors) > 0 {
		out.source = d.Anchors[0].Record
	}
	return out
}

// A sheet is one text with the cursor updates that followed it.
type sheet struct {
	author string // Who stored it together with an event.
	claims []string
}

// expected tells the story of the steps in their order. Every text is a sheet
// of paper: it has the author who handed it in, or else those who later said
// that it was theirs. A sheet that two people claim is nobody's.
func expected(p *play, steps []step) *told {
	var sheets []*sheet
	on := map[string][]int{} // The sheet of each version of a breakpoint.
	seen := map[string]map[string]bool{"A": {}, "B": {}}
	type mark struct{ sheet, version, step int }
	wrote, touched, moved := map[string]mark{}, map[string]mark{}, map[string][]mark{}
	focus, last := "", ""
	for i, s := range steps {
		if s.versioned() {
			if s.kind != "cursor" {
				sheets = append(sheets, &sheet{})
				on[s.bp] = append(on[s.bp], len(sheets)-1)
				if s.writes() {
					sheets[len(sheets)-1].author = s.task
				}
			} else {
				on[s.bp] = append(on[s.bp], on[s.bp][len(on[s.bp])-1])
			}
		}
		if s.task == "" {
			continue
		}
		seen[s.bp][s.task] = true
		at := mark{version: len(on[s.bp]), step: i}
		if s.kind == "back" {
			at.version--
		}
		at.sheet = on[s.bp][at.version-1]
		last, touched[s.task] = s.task, at
		if s.sends() {
			focus = s.task
		}
		if s.kind == "cursor" || s.kind == "point" {
			moved[s.task] = append(moved[s.task], at)
		}
		if s.writes() {
			wrote[s.task] = at
			if !s.versioned() {
				sheets[at.sheet].claims = append(sheets[at.sheet].claims, s.task)
			}
		}
	}
	out := &told{task: focus, state: "ok"}
	if out.task == "" {
		out.task = last
	}
	if out.task == "" {
		return nil
	}
	from, sure := wrote[out.task]
	if !sure {
		from = touched[out.task]
	}
	out.bp = steps[from.step].bp
	mine := sheets[from.sheet]
	alone := len(seen[out.bp]) == 1
	if owner := append(slices.Compact(slices.Sorted(slices.Values(mine.claims))), "nobody"); !alone &&
		(!sure || mine.author != out.task && (mine.author != "" || len(owner) != 2 || owner[0] != out.task)) {
		return out
	}
	place := from.version
	for _, m := range moved[out.task] {
		if steps[m.step].bp == out.bp && (m.step > from.step || !sure) && (alone || m.sheet == from.sheet) {
			place = m.version
		}
	}
	for n, x := range on[out.bp] {
		if alone || x == from.sheet {
			out.version = n + 1
		}
	}
	text, at := p.past[out.bp][out.version-1], p.past[out.bp][place-1]
	out.source, out.selection = text.Anchors[0].Record, at.Selection
	if !steps[from.step].sends() {
		out.draft, _ = draft(&text)
		out.caret = at.Editor.Focus.End
	}
	if out.caret > utf8.RuneCountInString(out.draft) {
		out.state = "out_of_range"
	}
	return out
}

// Every short story of two discussions at one or two breakpoints is compared
// with the plain model.
func TestSceneSequences(t *testing.T) {
	t.Parallel()
	alphabet := func(bps, kinds, plain string) (all []step) {
		for _, bp := range strings.Fields(bps) {
			for _, kind := range strings.Fields(plain) {
				all = append(all, step{kind, bp, ""})
			}
			for _, task := range []string{"one", "two"} {
				for _, kind := range strings.Fields(kinds) {
					all = append(all, step{kind, bp, task})
				}
			}
		}
		return all
	}
	const every = "draft clear repeat send sendoff read cursor look say note back borrow point"
	for name, x := range map[string]struct {
		all    []step
		length int
	}{
		"one breakpoint":  {alphabet("A", every, "write copy"), 4},
		"two breakpoints": {alphabet("A B", every, "write copy"), 4},
		"longer":          {alphabet("A", "draft clear cursor note", "copy"), 6},
		"cursors":         {alphabet("A", "draft repeat cursor point", "copy"), 6},
		"longer, two":     {alphabet("A B", "draft sendoff cursor note", "write"), 5},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := bench(t, "jia")
			checked, bad := 0, 0
			var walk func(steps []step)
			walk = func(steps []step) {
				p := newPlay(b)
				for i, s := range steps {
					if !p.add(i, s) {
						return
					}
				}
				if len(steps) > 0 {
					checked++
					got, want := shown(p.scene(t)), expected(p, steps)
					for i, s := range steps {
						// Whatever the model says, no version that the other
						// discussion handed in.
						if got != nil && got.version > 0 && s.versioned() && s.writes() && s.task != got.task && p.past[got.bp][got.version-1].RequestID == fmt.Sprintf("r%d", i) {
							t.Fatalf("%v: a version of the other discussion %+v", steps, got)
						}
					}
					if !reflect.DeepEqual(got, want) {
						if bad++; bad < 10 {
							t.Errorf("%v\n got %+v\nwant %+v", steps, got, want)
						}
					}
				}
				if len(steps) == x.length || bad >= 10 {
					return
				}
				for _, s := range x.all {
					// The names are interchangeable, so the first ones come first.
					if len(steps) == 0 && s.bp == "B" || s.task == "two" && !slices.ContainsFunc(steps, func(x step) bool { return x.task == "one" }) {
						continue
					}
					walk(append(slices.Clone(steps), s))
				}
			}
			walk(nil)
			t.Log(checked, "sequences")
			if checked < 5000 {
				t.Fatal("too few sequences", checked)
			}
		})
	}
}

// The real session accepts these stories and restores the same scene. The
// texts are named after the steps that wrote them.
func TestSceneSequencesInSession(t *testing.T) {
	t.Parallel()
	for name, x := range map[string]struct {
		bp, draft string
		caret     int
		steps     []step
	}{
		"same task, other breakpoint":      {"B", "字r2", 3, []step{{"draft", "A", "one"}, {"send", "A", "one"}, {"draft", "B", "one"}}},
		"same breakpoint, other task":      {"A", "字r2", 3, []step{{"draft", "A", "one"}, {"say", "A", "one"}, {"draft", "A", "one"}, {"draft", "A", "two"}, {"cursor", "A", "two"}}},
		"sent by the other task":           {"A", "", 0, []step{{"draft", "A", "one"}, {"sendoff", "A", "two"}, {"look", "A", "two"}}},
		"cleared by the one who claims it": {"A", "", 0, []step{{"draft", "A", "two"}, {"clear", "A", "one"}, {"copy", "A", ""}, {"note", "A", "two"}}},
		"another version, same request id": {"A", "字r2", 3, []step{{"write", "A", ""}, {"draft", "A", "one"}, {"draft", "A", "two"}, {"borrow", "A", "one"}, {"note", "A", "two"}}},
		"claimed by both":                  {"A", "", 0, []step{{"write", "A", ""}, {"note", "A", "one"}, {"note", "A", "two"}}},
		"reading after the cursor":         {"A", "字字字r3", 8, []step{{"send", "A", "one"}, {"draft", "A", "one"}, {"cursor", "A", "one"}, {"read", "A", "one"}}},
		"version without an event":         {"A", "字字字r3", 8, []step{{"send", "A", "one"}, {"draft", "A", "one"}, {"cursor", "A", "one"}, {"write", "A", ""}}},
		"same text, other caret":           {"A", "字字字字r0", 5, []step{{"draft", "A", "one"}, {"repeat", "A", "two"}}},
		"a cursor on it afterwards":        {"A", "字字字字r0", 5, []step{{"draft", "A", "one"}, {"repeat", "A", "two"}, {"point", "A", "two"}}},
		"a cursor of the first author":     {"A", "字字字字r0", 6, []step{{"draft", "A", "one"}, {"repeat", "A", "two"}, {"point", "A", "one"}, {"back", "A", "one"}}},
		"text of nobody at a shared place": {"A", "", 0, []step{{"draft", "A", "one"}, {"look", "A", "two"}, {"write", "A", ""}}},
	} {
		b, p := bench(t, "jia"), newPlay(nil)
		p.b = b
		for i, s := range x.steps {
			w, ok := p.next(i, s)
			if !ok || !p.add(i, s) {
				t.Fatal(name, s)
			}
			if s.versioned() {
				_, _, err := b.store.WriteBreakpoint(w)
				must(t, err)
			} else {
				_, err := b.store.Append(*w.Event)
				must(t, err)
			}
		}
		d, inMemory := b.scene().Discussion, p.scene(t).Discussion
		if jsonOf(d) != jsonOf(inMemory) {
			t.Errorf("%s\nstored    %s\nin memory %s", name, jsonOf(d), jsonOf(inMemory))
		}
		if d.Breakpoint != x.bp || d.Draft != x.draft || d.Caret.End != x.caret || (d.CaretState == "ok") != (x.caret <= utf8.RuneCountInString(x.draft)) {
			t.Errorf("%s: %s", name, jsonOf(d))
		}
	}
}
func jsonOf(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}
