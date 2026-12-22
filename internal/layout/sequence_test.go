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

// A step is one thing that happens to a discussion. "write" adds a version
// without an event, "look" and "say" log an event about the present version.
// "sendoff" sends the present text with a version of its own.
type step struct{ kind, bp, task string }

func (s step) versioned() bool { return s.kind != "look" && s.kind != "say" }

type play struct {
	site Site
	last map[string]session.Version
	b    *seat
}

func newPlay(b *seat) *play { return &play{last: map[string]session.Version{}, b: b} }

// next builds what step number i writes. It reports false for a step that the
// session would refuse. Lengths and carets vary, so that a caret can also lie
// outside a later text.
func (p *play) next(i int, s step) (session.Write, bool) {
	last := p.last[s.bp]
	if last.Version == 0 && (!s.versioned() || s.kind == "cursor" || s.kind == "sendoff") {
		return session.Write{}, false
	}
	id := fmt.Sprintf("r%d", i)
	w := session.Write{BPID: s.bp, RequestID: id, BaseVersion: last.Version}
	w.Breakpoint = last.Breakpoint
	if last.Version == 0 {
		place := p.b.place("b", "flow_node", "clean-"+s.bp)
		w.Breakpoint = session.Breakpoint{Kind: "discussion", Place: place, Viewport: session.Viewport{Map: place.Map, Zoom: 1},
			Editor: session.Editor{Surface: "discussion", Target: json.RawMessage(`"` + s.bp + `"`)}}
	}
	text, _ := draft(&last)
	if s.versioned() && s.kind != "cursor" && s.kind != "sendoff" {
		text = strings.Repeat("字", []int{4, 6, 1, 3, 5}[i%5]) + id
	}
	if s.versioned() {
		raw, _ := json.Marshal(text)
		w.Editor.Fields = map[string]json.RawMessage{"draft": raw}
		at := utf8.RuneCountInString(text) - i%2
		w.Editor.Focus = session.Focus{Field: "draft", Start: at, End: at, Direction: "none"}
		w.Selection = nil
		if i%3 > 0 {
			w.Selection = &session.Selection{Pieces: []session.Piece{{Run: "run-1", Record: id, End: 1}}}
		}
	}
	if s.kind == "write" {
		return w, true
	}
	version := last.Version
	if s.versioned() {
		version++
	}
	e := &session.Event{Actor: "researcher", RequestID: id, Pos: &session.Position{Place: w.Place, Viewport: w.Viewport,
		Filters: map[string]json.RawMessage{}, Breakpoint: &w.BPID, Version: version, Discussion: &session.Discussion{TaskID: s.task}}}
	e.Type = map[string]string{"draft": "discuss_draft", "send": "discuss_send", "say": "discuss_send", "sendoff": "discuss_send", "read": "discuss_read", "look": "discuss_read", "cursor": "cursor"}[s.kind]
	switch e.Type {
	case "discuss_send":
		e.Pos.Discussion.MessageID = &id
	case "discuss_read":
		e.Pos.Discussion.MessageID = new("m1")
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
		p.site.Versions = append(p.site.Versions, v)
		p.last[s.bp] = v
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
	selection              *session.Selection
}

// expected tells the story of the steps from the first to the last. It knows
// who wrote the present text of a breakpoint, or that nobody can tell.
func expected(p *play, steps []step) *told {
	sent := func(s step) bool { return s.kind == "send" || s.kind == "say" || s.kind == "sendoff" }
	wrote := func(s step) bool { return s.kind == "draft" || sent(s) }
	last := func(match func(step) bool) int {
		for i, s := range slices.Backward(steps) {
			if match(s) {
				return i
			}
		}
		return -1
	}
	// A message is what the session returns to. Otherwise the last activity
	// decides.
	from := last(sent)
	if from < 0 {
		from = last(func(s step) bool { return s.task != "" })
	}
	if from < 0 {
		return nil
	}
	out := &told{task: steps[from].task, state: "ok"}
	if i := last(func(s step) bool { return s.task == out.task && wrote(s) }); i >= 0 {
		from = i
	} else {
		from = last(func(s step) bool { return s.task == out.task })
	}
	out.bp = steps[from].bp
	shared := slices.ContainsFunc(steps, func(s step) bool { return s.bp == out.bp && s.task != "" && s.task != out.task })

	author, now, n := "", session.Version{}, 0
	for i, s := range steps {
		if s.bp != out.bp {
			continue
		}
		if s.versioned() {
			n++
			now = p.site.Versions[slices.IndexFunc(p.site.Versions, func(v session.Version) bool { return v.BPID == s.bp && v.Version == n })]
		}
		switch s.kind {
		case "draft", "send", "sendoff":
			author = s.task
		case "read", "write":
			author = ""
		case "say":
			if author == "" {
				author = s.task
			}
		}
		if shared && author != out.task {
			continue
		}
		out.version = n
		out.draft, _ = draft(&now)
		if i == from || s.kind == "cursor" && s.task == out.task && (i > from || !wrote(steps[from])) {
			out.caret, out.selection = now.Editor.Focus.End, now.Selection
		}
	}
	// A cursor counts more than a mere reading, also when it came first.
	if !wrote(steps[from]) && steps[from].kind != "cursor" {
		if i := last(func(s step) bool { return s.kind == "cursor" && s.task == out.task && s.bp == out.bp }); i >= 0 && !(shared && author != out.task) {
			v := p.site.Versions[slices.IndexFunc(p.site.Versions, func(v session.Version) bool { return v.RequestID == fmt.Sprintf("r%d", i) })]
			out.caret, out.selection = v.Editor.Focus.End, v.Selection
		}
	}
	if sent(steps[from]) {
		out.draft, out.caret = "", 0
	}
	if out.caret > utf8.RuneCountInString(out.draft) {
		out.state = "out_of_range"
	}
	return out
}

// Every short story of two discussions at two breakpoints is compared with
// the plain model.
func TestSceneSequences(t *testing.T) {
	t.Parallel()
	b := bench(t, "jia")
	var all []step
	for _, bp := range []string{"A", "B"} {
		all = append(all, step{"write", bp, ""})
		for _, task := range []string{"one", "two"} {
			for _, kind := range []string{"draft", "send", "read", "cursor", "look", "say", "sendoff"} {
				all = append(all, step{kind, bp, task})
			}
		}
	}
	checked, bad := 0, 0
	view := func(s Scene) *told {
		d := s.Discussion
		if d == nil {
			return nil
		}
		return &told{d.TaskID, d.Breakpoint, d.Draft, d.CaretState, d.Version, d.Caret.End, d.Selection}
	}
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
			got, want := view(p.scene(t)), expected(p, steps)
			for i, s := range steps {
				// Whatever the model says, no text of the other discussion.
				if got != nil && (s.kind == "draft" || s.kind == "send") && s.task != got.task && strings.HasSuffix(got.draft, fmt.Sprintf("r%d", i)) {
					t.Fatalf("%v: text of the other discussion %+v", steps, got)
				}
			}
			if !reflect.DeepEqual(got, want) {
				if bad++; bad < 10 {
					t.Errorf("%v\n got %+v\nwant %+v", steps, got, want)
				}
			}
		}
		if len(steps) == 4 || bad >= 10 {
			return
		}
		for _, s := range all {
			// The names are interchangeable, so the first ones come first.
			if len(steps) == 0 && s.bp == "B" || s.task == "two" && !slices.ContainsFunc(steps, func(x step) bool { return x.task == "one" }) {
				continue
			}
			walk(append(slices.Clone(steps), s))
		}
	}
	walk(nil)
	t.Log(checked, "sequences")
	if checked < 10000 {
		t.Fatal("too few sequences", checked)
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
		"reading after the cursor":         {"A", "字字字r3", 8, []step{{"send", "A", "one"}, {"draft", "A", "one"}, {"cursor", "A", "one"}, {"read", "A", "one"}}},
		"version without an event":         {"A", "字字字r3", 8, []step{{"send", "A", "one"}, {"draft", "A", "one"}, {"cursor", "A", "one"}, {"write", "A", ""}}},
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
