package session

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	ErrInvalid    = fs.Invalid
	ErrDamaged    = fs.Damaged
	digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")
)

func (*Conflict) Error() string { return "session version or request conflict" }
func (s State) conflict() *Conflict {
	return &Conflict{Mark: s.Mark, MarkVersion: s.MarkVersion, ClassesVersion: s.ClassesVersion}
}

func (p Place) valid(study string) bool {
	c := p.Context
	if c.Study != study || c.Branch != p.Branch || c.Run != p.Run || c.Map != p.Map || c.Object.ID != p.Object.ID || c.Object.Kind != p.Object.Kind {
		return false
	}
	if !fs.ID(p.Branch) || !fs.ID(p.Run) || !digestPattern.MatchString(p.RunSHA256) || p.Object.ID == "" || p.Object.Version == "" {
		return false
	}
	return slices.Contains([]string{"tree", "theory", "flow"}, p.Map) &&
		slices.Contains([]string{"run", "coefficient", "theory_node", "theory_edge", "flow_node", "record", "selection"}, p.Object.Kind)
}
func validSurface(s string) bool {
	return slices.Contains([]string{"note", "proposal", "judgment", "discussion"}, s)
}
func (p *Position) valid(study string) bool {
	if p == nil || !p.Place.valid(study) || p.Viewport.Map != p.Place.Map || !(p.Viewport.Zoom > 0) {
		return false
	}
	if d := p.Discussion; d != nil && (!fs.ID(d.TaskID) || d.MessageID != nil && !fs.ID(*d.MessageID) || d.Start < 0 || d.End < d.Start) {
		return false
	}
	if p.Breakpoint == nil {
		return p.Version == 0 && p.Discussion == nil
	}
	return fs.ID(*p.Breakpoint) && p.Version > 0
}
func (c *Condition) valid() bool {
	return c != nil && ((c.Kind == "pinned" || c.Kind == "until_start") && c.TodoID == "" || c.Kind == "until_todo" && fs.ID(c.TodoID))
}

// Construct the allowed payload for each event. Extra fields (including
// free text on a non-todo event) must never reach the journal.
func (e Event) valid(study string) bool {
	if e.Actor != "researcher" || !fs.ID(e.RequestID) {
		return false
	}
	a := Event{Actor: e.Actor, RequestID: e.RequestID, Type: e.Type, Seq: e.Seq, At: e.At}
	switch e.Type {
	case "edit", "cursor", "discuss_send", "discuss_draft", "discuss_read", "view":
		a.Pos = e.Pos
		if !e.Pos.valid(study) || (e.Type == "view") != (e.Pos.Breakpoint == nil) {
			return false
		}
		d := e.Pos.Discussion
		switch e.Type {
		case "edit":
			if d != nil || !validSurface(e.Surface) || e.Surface == "discussion" {
				return false
			}
			a.Surface = e.Surface
		case "discuss_draft", "discuss_send", "discuss_read":
			if d == nil || (e.Type == "discuss_draft") != (d.MessageID == nil) || e.Type == "discuss_send" && *d.MessageID != e.RequestID {
				return false
			}
		}
	case "decide", "run_request":
		if e.Place == nil || !e.Place.valid(study) || !fs.ID(e.Ref) {
			return false
		}
		a.Place, a.Ref = e.Place, e.Ref
	case "switch":
		if !fs.ID(e.To) {
			return false
		}
		a.To = e.To
	case "leave":
		if e.EventsSeq == nil || *e.EventsSeq < 0 {
			return false
		}
		a.EventsSeq = e.EventsSeq
	case "open_study":
	case "mark_set", "mark_change", "mark_cancel":
		if !fs.ID(e.MarkID) || e.MarkBase == nil || *e.MarkBase < 0 {
			return false
		}
		a.MarkID, a.MarkBase = e.MarkID, e.MarkBase
		if e.Type != "mark_cancel" {
			if !e.Condition.valid() {
				return false
			}
			a.Condition = e.Condition
		}
		if e.Type == "mark_set" {
			if !e.Pos.valid(study) {
				return false
			}
			a.Pos = e.Pos
		}
	case "todo_create", "todo_done":
		if !fs.ID(e.TodoID) {
			return false
		}
		a.TodoID = e.TodoID
		if e.Type == "todo_create" {
			if !fs.ID(e.Breakpoint) || strings.TrimSpace(e.Title) == "" || !utf8.ValidString(e.Title) {
				return false
			}
			a.Breakpoint, a.Title = e.Breakpoint, e.Title
		}
	case "classes_set":
		if e.ClassesBase == nil || *e.ClassesBase < 0 || len(e.Classes) == 0 {
			return false
		}
		for k, v := range e.Classes {
			if defaults()[k] == "" || v != Research && v != Browse {
				return false
			}
		}
		a.Classes, a.ClassesBase = e.Classes, e.ClassesBase
	default:
		return false
	}
	h := fs.Digest(a)
	return h != "" && h == fs.Digest(e)
}
func (s State) check(e Event) error {
	if e.MarkBase != nil {
		if *e.MarkBase != s.MarkVersion || e.Type != "mark_set" && (s.Mark == nil || s.Mark.State != Active || s.Mark.ID != e.MarkID) {
			return s.conflict()
		}
		if c := e.Condition; c != nil && c.Kind == "until_todo" {
			if t, ok := s.Todos[c.TodoID]; !ok || t.DoneSeq != 0 {
				return s.conflict()
			}
		}
	}
	if e.ClassesBase != nil && *e.ClassesBase != s.ClassesVersion {
		return s.conflict()
	}
	t, ok := s.Todos[e.TodoID]
	if e.Type == "todo_create" && ok || e.Type == "todo_done" && (!ok || t.DoneSeq != 0) {
		return s.conflict()
	}
	return nil
}
func (a Anchor) valid() bool {
	return fs.ID(a.Run) && digestPattern.MatchString(a.RunSHA256) &&
		a.Record != "" && digestPattern.MatchString(a.RecordSHA256) &&
		a.Start >= 0 && a.End > a.Start && a.End-a.Start == utf8.RuneCountInString(a.Text) &&
		a.Caret >= 0 && a.Caret <= a.End-a.Start &&
		utf8.RuneCountInString(a.Before) <= 40 && utf8.RuneCountInString(a.After) <= 40
}
func (b Breakpoint) valid(study string, n int) bool {
	e := b.Editor
	f := e.Focus
	if !b.Place.valid(study) || b.Viewport.Map != b.Place.Map || !(b.Viewport.Zoom > 0) || b.EventsSeq < 0 {
		return false
	}
	if !validSurface(e.Surface) || b.Kind != "edit" && b.Kind != "discussion" || (b.Kind == "discussion") != (e.Surface == "discussion") {
		return false
	}
	if len(e.Fields) == 0 || !json.Valid(e.Target) || f.Field == "" || f.Start < 0 || f.End < f.Start || !slices.Contains([]string{"none", "forward", "backward"}, f.Direction) {
		return false
	}
	if e.Surface == "note" || e.Surface == "discussion" {
		field := "text"
		if e.Surface == "discussion" {
			field = "draft"
		}
		var text *string
		if f.Field != field || json.Unmarshal(e.Fields[field], &text) != nil || text == nil || f.End > utf8.RuneCountInString(*text) {
			return false
		}
	}
	if sel := b.Selection; sel != nil {
		if sel.ID != "" {
			if !fs.ID(sel.ID) || !digestPattern.MatchString(sel.SHA256) || len(sel.Pieces) > 0 {
				return false
			}
		} else {
			if len(sel.Pieces) == 0 || sel.SHA256 != "" {
				return false
			}
			for _, p := range sel.Pieces {
				if !fs.ID(p.Run) || p.Record == "" || p.Start < 0 || p.End <= p.Start {
					return false
				}
			}
		}
	}
	for _, a := range b.Anchors {
		if !a.valid() {
			return false
		}
	}
	if r := b.Relinks; r != nil {
		if _, err := time.Parse(time.RFC3339Nano, r.At); err != nil || r.By == "" || r.Version <= 0 || r.Version >= n {
			return false
		}
	}
	return fs.Digest(b) != ""
}
