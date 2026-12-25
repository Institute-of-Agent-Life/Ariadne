package session

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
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

func boundedID(s string, spaces bool) bool {
	if s == "" || !utf8.ValidString(s) || utf8.RuneCountInString(s) > 200 {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || !spaces && unicode.IsSpace(r) || strings.ContainsRune("，。！？；：、", r) {
			return false
		}
	}
	return true
}

func (p Place) check(study refs.Study) error {
	c := p.Context
	bad := func(field string) error { return fmt.Errorf("%w: place.%s", ErrInvalid, field) }
	if !fs.ID(study.ID) || c.Study != study.ID {
		return bad("context.study")
	}
	if !fs.ID(p.Branch) || c.Branch != p.Branch {
		return bad("branch")
	}
	if !fs.ID(p.Run) || c.Run != p.Run {
		return bad("run")
	}
	if !digestPattern.MatchString(p.RunSHA256) {
		return bad("run_sha256")
	}
	if c.Map != p.Map || !slices.Contains([]string{"tree", "theory", "flow"}, p.Map) {
		return bad("map")
	}
	if c.Object.Kind != p.Object.Kind || !slices.Contains([]string{"run", "coefficient", "theory_node", "theory_edge", "flow_node", "record", "selection"}, p.Object.Kind) {
		return bad("object.kind")
	}
	if c.Object.ID != p.Object.ID || !boundedID(p.Object.ID, false) {
		return bad("object.id")
	}
	if !boundedID(p.Object.Version, false) {
		return bad("object.version")
	}
	if c.Sample == nil {
		return bad("context.sample")
	}
	for _, id := range c.Sample {
		if !boundedID(id, false) {
			return bad("context.sample")
		}
	}
	if c.Anchor != nil && !boundedID(c.Anchor.Term, true) {
		return bad("context.anchor.term")
	}
	if c.Time != nil {
		if _, err := time.Parse("2006-01", c.Time.From); err != nil {
			return bad("context.time.from")
		}
		if _, err := time.Parse("2006-01", c.Time.To); err != nil {
			return bad("context.time.to")
		}
	}
	return nil
}

func (p Place) valid(study refs.Study) bool { return p.check(study) == nil }
func (e Event) checkPosition(study refs.Study) error {
	if e.Place != nil {
		return e.Place.check(study)
	}
	if e.Pos != nil {
		if err := e.Pos.Place.check(study); err != nil {
			return err
		}
	}
	return e.Pos.checkFilters()
}
func validSurface(s string) bool {
	return slices.Contains([]string{"note", "proposal", "judgment", "discussion"}, s)
}
func validRaw(raw []byte) bool { return utf8.Valid(raw) && json.Valid(raw) }

func (e Editor) validJSON(valid func([]byte) bool) bool {
	if !valid(e.Target) {
		return false
	}
	for k, v := range e.Fields {
		if !utf8.ValidString(k) || !valid(v) {
			return false
		}
	}
	return true
}

// Only identifiers and flags belong in the activity log.
var filterRules = map[string]func(json.RawMessage) bool{
	"branch": filterIDs, "run": filterIDs, "product": filterIDs, "unit": filterIDs,
	"time": filterIDs, "kind": filterIDs, "status": filterIDs, "rule": filterIDs,
	"kept": filterFlag, "in_sample": filterFlag,
}

func filterFlag(raw json.RawMessage) bool {
	var flag *bool
	return json.Unmarshal(raw, &flag) == nil && flag != nil
}
func filterIDs(raw json.RawMessage) bool {
	var values []string
	if json.Unmarshal(raw, &values) != nil {
		var id string
		if json.Unmarshal(raw, &id) != nil {
			return false
		}
		values = []string{id}
	}
	if values == nil || len(values) > 50 {
		return false
	}
	for _, id := range values {
		if id == "" || utf8.RuneCountInString(id) > 64 {
			return false
		}
		for _, ch := range id {
			if unicode.IsSpace(ch) || unicode.IsControl(ch) || strings.ContainsRune("，。！？；：、,.!?;:", ch) {
				return false
			}
		}
	}
	return true
}

func (p *Position) checkFilters() error {
	if p == nil {
		return nil
	}
	for k, v := range p.Filters {
		check := filterRules[k]
		if check == nil || !fs.UniqueJSON(v) || !check(v) {
			if !fs.ID(k) {
				return fmt.Errorf("%w: filters", ErrInvalid)
			}
			return fmt.Errorf("%w: filters.%s", ErrInvalid, k)
		}
	}
	return nil
}

func (p *Position) valid(study refs.Study) bool {
	if p == nil || p.checkFilters() != nil || !p.Place.valid(study) || p.Viewport.Map != p.Place.Map || !(p.Viewport.Zoom > 0) {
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
func (e Event) valid(study refs.Study) bool {
	if e.Actor != "researcher" || !fs.ID(e.RequestID) || e.Study != study {
		return false
	}
	a := Event{Actor: e.Actor, RequestID: e.RequestID, Study: e.Study, Type: e.Type, Seq: e.Seq, At: e.At}
	switch e.Type {
	case "edit", "cursor", "discuss_send", "discuss_draft", "discuss_read", "view":
		a.Pos = e.Pos
		if !e.Pos.valid(study) || (e.Type == "view") != (e.Pos.Breakpoint == nil) {
			return false
		}
		if e.Type == "cursor" && e.Pos.Version < 2 {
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
	case CoverageStarted, ResultShown:
		if !e.Shown.valid(e.Type, e.Surface) {
			return false
		}
		a.Shown, a.Surface = e.Shown, e.Surface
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
func (b Breakpoint) valid(study refs.Study, n int) bool {
	e := b.Editor
	f := e.Focus
	if !b.Place.valid(study) || b.Viewport.Map != b.Place.Map || !(b.Viewport.Zoom > 0) || b.EventsSeq < 0 {
		return false
	}
	if !validSurface(e.Surface) || b.Kind != "edit" && b.Kind != "discussion" || (b.Kind == "discussion") != (e.Surface == "discussion") {
		return false
	}
	if len(e.Fields) == 0 || !e.validJSON(validRaw) || f.Field == "" || f.Start < 0 || f.End < f.Start || !slices.Contains([]string{"none", "forward", "backward"}, f.Direction) {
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

// A cursor can carry only a new focus, selection, viewport and event watermark.
// Compare the full remainder so that future content fields are protected too.
func cursorOnly(v Version, vs []Version) bool {
	if v.Version < 2 || v.Version-2 >= len(vs) {
		return false
	}
	prev := vs[v.Version-2].Breakpoint
	prev.Editor.Focus = v.Editor.Focus
	prev.Selection = v.Selection
	prev.Viewport = v.Viewport
	prev.EventsSeq = v.EventsSeq
	return fs.Meaning(prev) == fs.Meaning(v.Breakpoint)
}

func sameSurface(a, b Version) bool {
	return a.Kind == b.Kind && a.Editor.Surface == b.Editor.Surface
}
