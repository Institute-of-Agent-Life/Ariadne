package session

import (
	"encoding/json"
	"fmt"

	"reflect"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func (r *replay) verifyDrafts() {
	t := r.t
	vs, err := r.s.ListBreakpoints()
	must(t, err)
	if len(vs) != len(r.versions) {
		t.Fatal("draft count", r.step)
	}
	for _, v := range vs {
		if r.versions[v.BPID] != v.Version || !reflect.DeepEqual(v.Breakpoint, r.latest[v.BPID]) {
			t.Fatal("draft mismatch", r.step, v.BPID)
		}
	}
}
func (r *replay) verifyRestore() Target {
	t := r.t
	res, err := r.s.Restore()
	must(t, err)
	target := res.Target
	if target.Rule == "home" {
		if target.Pos != nil {
			t.Fatal("home position")
		}
		return target
	}
	if target.Seq < 1 || target.Seq > int64(len(r.expected)) {
		t.Fatal("invalid target seq", r.step)
	}
	ev := r.expected[target.Seq-1]
	if ev.Pos == nil {
		t.Fatal("no target position", r.step)
	}
	p := *ev.Pos
	if p.Breakpoint != nil {
		id := *p.Breakpoint
		for _, later := range r.expected[target.Seq:] {
			if later.Type == "cursor" && *later.Pos.Breakpoint == id {
				p.Version = later.Pos.Version
				p.Filters = later.Pos.Filters
				p.Viewport = later.Pos.Viewport
			}
		}
		historic, e := r.s.ReadBreakpoint(id, p.Version)
		must(t, e)
		if res.Editor == nil || !reflect.DeepEqual(res.Editor.Fields, r.latest[id].Editor.Fields) || res.Editor.Focus != historic.Editor.Focus || !reflect.DeepEqual(res.Selection, historic.Selection) || !reflect.DeepEqual(res.Anchors, r.latest[id].Anchors) {
			t.Fatal("restored fields", r.step)
		}
		if r.id == "cursor-zoom-only" && r.step == 4 && (res.Editor.Focus.Start != 2 || res.Editor.Focus.End != 2 || p.Viewport.Zoom != 1.75) {
			t.Fatal("cursor before next input")
		}
	}
	if !reflect.DeepEqual(target.Pos, &p) {
		t.Fatal("target snapshot", r.step)
	}
	return target
}
func (r *replay) readTarget(to string, s State) {
	t := r.t
	if to == "changes" {
		r.gap("changes", "changes query", "P05-C")
		return
	}
	id := to
	switch to {
	case "last_edit", "last_view", "last_discussion":
		ev := map[string]*Event{"last_edit": s.LastEdit, "last_view": s.LastView, "last_discussion": s.LastDiscussion}[to]
		if ev == nil || !reflect.DeepEqual(ev.Pos, r.expected[ev.Seq-1].Pos) {
			t.Fatal("switch position", to)
		}
		if to == "last_view" {
			if _, e := lineage.Open(r.archive(t, ev.Pos.Place.Run)).Locate(ev.Pos.Place.Context, ev.Pos.Place.Map, nil); e != nil {
				t.Fatal("switch view")
			}
			return
		}
		id = *ev.Pos.Breakpoint
	}
	v, e := r.s.ReadBreakpoint(id, 0)
	must(t, e)
	if !reflect.DeepEqual(v.Breakpoint, r.latest[id]) {
		t.Fatal("switch draft", id)
	}
	if r.original != nil && id == r.original.BPID && !reflect.DeepEqual(r.original, v) {
		t.Fatal("R01.34 changed draft on switch")
	}
}
func (r *replay) check(point row) {
	t := r.t
	r.checks++
	s := r.state()
	target := r.verifyRestore()
	r.verifyDrafts()
	positions := map[string]*Event{"last_edit": s.LastEdit, "last_discussion": s.LastDiscussion, "last_view": s.LastView}
	// Independently check the full last snapshots, including omitted fields
	// and the message range, even at a checkpoint specifying only a mark.
	for name, kind := range map[string]string{"last_edit": "edit", "last_discussion": "discuss_send", "last_view": "view"} {
		last := positions[name]
		n := len(r.expected)
		for n > 0 && r.expected[n-1].Type != kind {
			n--
		}
		if n == 0 && last != nil || n > 0 && (last == nil || last.Seq != int64(n) || !reflect.DeepEqual(last.Pos, r.expected[n-1].Pos)) {
			t.Fatal("position", name, r.step)
		}
	}
	if len(point) == 0 {
		t.Fatal("empty checkpoint")
	}
	if _, ok := point["positions"]; ok {
		for k, want := range take[map[string]*string](t, point, "positions") {
			ev, known := positions[k]
			if !known || (ev == nil) != (want == nil) {
				t.Fatal("position presence", k, r.step)
			}
			if want == nil {
				continue
			}
			if ev.Pos.Breakpoint != nil {
				if *ev.Pos.Breakpoint != *want {
					t.Fatal("position breakpoint", k, r.step)
				}
			} else if !reflect.DeepEqual(ev.Pos.Place, r.places[*want]) {
				t.Fatal("view", r.step)
			}
		}
	}
	if _, ok := point["target"]; ok {
		expect := take[row](t, point, "target")
		rule := take[string](t, expect, "rule")
		if rule != target.Rule {
			t.Fatalf("step %d got %s want %s", r.step, target.Rule, rule)
		}
		if _, ok := expect["breakpoint"]; ok {
			bp := take[string](t, expect, "breakpoint")
			if target.Pos == nil || target.Pos.Breakpoint == nil || *target.Pos.Breakpoint != bp || !reflect.DeepEqual(target.Pos.Place, r.latest[bp].Place) {
				t.Fatal("target breakpoint", r.step)
			}
		}
		if _, ok := expect["place"]; ok && !reflect.DeepEqual(target.Pos.Place, r.places[take[string](t, expect, "place")]) {
			t.Fatal("target place", r.step)
		}
		if _, ok := expect["message_id"]; ok {
			msg := take[*string](t, expect, "message_id")
			d := target.Pos.Discussion
			if d == nil || (msg == nil) != (d.MessageID == nil) {
				t.Fatal("target discussion", r.step)
			}
			if msg != nil {
				m := r.messages[*msg]
				if m.task != d.TaskID || *d.MessageID != m.id || d.Start != 0 || d.End != 4 {
					t.Fatal("message identity", r.step)
				}
			} else if d.TaskID != r.tasks["thread"] || r.expected[target.Seq-1].Type != "discuss_draft" {
				t.Fatal("draft target", r.step)
			}
		}
		exhausted(t, expect)
	} else {
		// The two R01.34 pairs and the switch back specify only positions.
		// Before q1 the active mark or editor owns the target. After q1
		// the original send owns it, including after switching back.
		if r.id != "discussion-releases" && r.id != "v329-discussion-switch" {
			t.Fatal("missing target expectation")
		}
		rule, id := "last_discussion", "talkB"
		if s.LastDiscussion == nil {
			rule, id = "last_edit", "bpC"
			if r.id == "discussion-releases" {
				rule, id = "mark", "bpB"
			}
		}
		if target.Rule != rule || target.Pos == nil || target.Pos.Breakpoint == nil || *target.Pos.Breakpoint != id {
			t.Fatal("R01.34 target", r.step)
		}
		if rule == "last_discussion" && target.Seq != s.LastDiscussion.Seq {
			t.Fatal("R01.34 send")
		}
	}
	if _, ok := point["mark"]; ok {
		m := take[struct {
			ID    string     `json:"id"`
			State MarkStatus `json:"state"`
		}](t, point, "mark")
		if s.Mark == nil || m.ID != s.Mark.ID || m.State != s.Mark.State {
			t.Fatal("mark", r.step)
		}
	} else if r.id == "discussion-releases" {
		status := Released
		if s.LastDiscussion == nil {
			status = Active
		}
		if s.Mark == nil || s.Mark.ID != "m1" || s.Mark.State != status {
			t.Fatal("R01.34 mark", r.step)
		}
	} else if s.Mark != nil {
		t.Fatal("unexpected mark", r.step)
	}
	if (s.Mark != nil && s.Mark.State == Active) != (target.Rule == "mark") {
		t.Fatal("mark priority")
	}
}

type evidence struct {
	Piece
	RecordSHA256 string `json:"record_sha256"`
	Text         string `json:"text"`
	RunDigest    string
	Original     string
}

func (r *replay) compareEvidence() {
	t := r.t
	if r.id != "discussion-releases" && r.id != "v329-discussion-switch" {
		return
	}
	id, text := "bpB", "保留原句"
	if r.id == "v329-discussion-switch" {
		id, text = "bpC", "理论解释"
	}
	draft, e := r.s.ReadBreakpoint(id, 0)
	must(t, e)
	if r.body(id) != text || draft.Editor.Focus != (Focus{"text", 2, 2, "none"}) || !reflect.DeepEqual(draft.Editor.Fields, r.latest[id].Editor.Fields) {
		t.Fatal("original draft")
	}
	raw := data(t, r.selectionFile)
	if fs.Hash(raw) != r.selection.SHA256 {
		t.Fatal("selection changed")
	}
	var sel struct {
		ID    string
		Items []evidence
	}
	must(t, json.Unmarshal(raw, &sel))
	if sel.ID != r.selection.ID || len(sel.Items) != 2 || draft.Kind != "edit" {
		t.Fatal("selection snapshot")
	}
	p := r.places["pairB"]
	dir := r.archive(t, p.Run)
	v, e := baseline.OpenVerified(dir)
	must(t, e)
	defer v.Close()
	a := lineage.Open(dir)
	for i, key := range []string{"c00638", "c00650"} {
		item := &sel.Items[i]
		rec, e := a.Record(key)
		must(t, e)
		if rec.Text == nil || item.Piece != (Piece{p.Run, key, 0, 8}) || v.RunSHA256() != p.RunSHA256 || fs.Hash([]byte(*rec.Text)) != item.RecordSHA256 || string([]rune(*rec.Text)[:8]) != item.Text {
			t.Fatal("selection evidence", key)
		}
		item.Original = *rec.Text
		item.RunDigest = v.RunSHA256()
	}
	if r.original == nil {
		r.original = draft
		r.evidence = sel.Items
		return
	}
	if !reflect.DeepEqual(r.evidence, sel.Items) || !reflect.DeepEqual(r.original, draft) {
		t.Fatal("R01.34 changed")
	}
	for _, k := range []string{"cleaning", "mainline", "pending", "decisions"} {
		r.gap(k, "R01.34 decision snapshot", "P05-B")
	}
}

// Derive the journal skeleton before executing any action. In particular,
// dispatch and the test oracle do not share the close/reopen conversion.
type expectedLine struct {
	Type      string
	RequestID string
	To        string
	EventsSeq *int64
}

func expectedLines(t *testing.T, sc scenario) []expectedLine {
	var lines []expectedLine
	var pending, window string
	var elapsed float64
	points := map[int]bool{}
	for _, p := range sc.Expect {
		var n int
		must(t, json.Unmarshal(p["after"], &n))
		points[n] = true
	}
	for i, raw := range sc.Steps {
		var x struct {
			Op, Window, Breakpoint, To string
			Seconds                    float64
			Error                      int `json:"expect_error"`
		}
		must(t, json.Unmarshal(marshal(t, raw), &x))
		if x.Window == "" {
			x.Window = "w1"
		}
		if x.Op == "wait" {
			elapsed += x.Seconds
			if elapsed >= 5 || points[i+1] {
				pending = ""
			}
			continue
		}
		if x.Op == "edit" && pending != "" && pending == x.Breakpoint && window == x.Window {
			lines = lines[:len(lines)-1]
		} else {
			elapsed = 0
		}
		pending = ""
		if x.Error != 0 || x.Op == "assert" || x.Op == "external" {
			continue
		}
		line := expectedLine{Type: x.Op, RequestID: fmt.Sprintf("%s-%d", x.Window, i+1), To: x.To}
		switch x.Op {
		case "close":
			line.Type = "leave"
			line.EventsSeq = new(int64(101 + i))
		case "reopen":
			line.Type = "open_study"
		case "edit":
			if !points[i+1] {
				pending = x.Breakpoint
				window = x.Window
			}
		}
		lines = append(lines, line)
	}
	return lines
}
func matchesLines(log []Event, want []expectedLine) bool {
	if len(log) != len(want) {
		return false
	}
	for i, e := range log {
		if e.Actor != "researcher" || !reflect.DeepEqual(expectedLine{e.Type, e.RequestID, e.To, e.EventsSeq}, want[i]) {
			return false
		}
	}
	return true
}
