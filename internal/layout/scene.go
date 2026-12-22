package layout

import (
	"encoding/json"
	"slices"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

// Scroll is the message at the top of a discussion and the offset into it.
type Scroll struct {
	MessageID string `json:"message_id"`
	Offset    int    `json:"offset"`
}

// Table is the cell that the researcher reads.
type Table struct {
	ID     string `json:"table_id"`
	Row    string `json:"row_key"`
	Column string `json:"col_key"`
	Scroll [2]int `json:"scroll"`
}

// Moment is one session event with the optional parts of its position. An
// older event has none of them. A cursor without one leaves it as it was.
type Moment struct {
	session.Event
	Scroll    *Scroll
	Depth     *int
	Table     *Table
	Selection *session.Selection
}

// Site is what a scene is made of. The session returns all three parts under
// one lock, after it has finished interrupted requests.
type Site struct {
	Restored session.Restoration
	// Moments is the whole journal from sequence number one.
	Moments []Moment
	// Versions has every version of every breakpoint, in any order.
	Versions []session.Version
}

// Visit is what a journal says about where the researcher was.
type Visit struct {
	Target session.Target
	Events []session.Event
}

// Snapshots reads a session without a trace. Unlike the reading that a Site
// needs, Snapshot creates no folder and no lock, and it repairs, cleans up and
// finishes nothing. It counts an interrupted request as the next writer would,
// or returns an error. A study without a session gives an empty Visit.
type Snapshots interface {
	Snapshot(Study) (Visit, error)
}

// work leaves out opening, closing and switching, which every visit has.
func work(e session.Event) bool {
	return slices.Contains([]string{"edit", "discuss_draft", "discuss_send", "discuss_read", "cursor", "view", "decide", "run_request",
		"mark_set", "mark_change", "mark_cancel", "todo_create", "todo_done"}, e.Type)
}

// Scene is where the researcher left the study. The target is the session's
// own answer. The scene adds the surface that the target is not on.
type Scene struct {
	Focus      string          `json:"focus"`
	Target     session.Target  `json:"target"`
	FocusState string          `json:"focus_state"`
	Editor     *session.Editor `json:"editor"`
	Discussion *Talk           `json:"discussion"`
	Canvas     *Canvas         `json:"canvas"`
}

// Talk is one discussion. Its breakpoint is the one that holds the draft,
// which need not be the one that the target refers to.
type Talk struct {
	TaskID     string        `json:"task_id"`
	Place      session.Place `json:"place"`
	Breakpoint string        `json:"breakpoint"`
	Version    int           `json:"version"`
	Draft      string        `json:"draft"`
	Caret      session.Focus `json:"caret"`
	// CaretState is "ok", or "out_of_range" when a later version of the text
	// has no such place. The window then does not place the caret itself.
	CaretState string             `json:"caret_state"`
	Selection  *session.Selection `json:"selection"`
	Anchors    []session.Anchor   `json:"anchors"`
	Reading    *Scroll            `json:"reading"`
}
type Canvas struct {
	Place     session.Place              `json:"place"`
	Viewport  session.Viewport           `json:"viewport"`
	Filters   map[string]json.RawMessage `json:"filters"`
	Depth     int                        `json:"depth"`
	Table     *Table                     `json:"table"`
	Selection *session.Selection         `json:"selection"`
}

// ResolveScene reads only its argument and writes nothing.
func ResolveScene(site Site) (Scene, error) {
	r := site.Restored
	out := Scene{Focus: "canvas", Target: r.Target, FocusState: r.FocusState}
	for i, m := range site.Moments {
		if m.Seq != int64(i)+1 {
			return out, ErrDamaged
		}
	}
	if p := r.Target.Pos; p != nil && (r.Target.Seq < 1 || r.Target.Seq > int64(len(site.Moments))) {
		return out, ErrDamaged
	} else if p != nil && p.Discussion != nil {
		out.Focus = "discussion"
	} else {
		out.Editor = r.Editor
	}
	var err error
	if out.Discussion, err = site.talk(); err != nil {
		return out, err
	}
	out.Canvas, err = site.canvas(out.Focus == "canvas")
	return out, err
}

// version finds one version of a breakpoint.
func (s Site) version(id string, n int) *session.Version {
	i := slices.IndexFunc(s.Versions, func(v session.Version) bool { return v.BPID == id && v.Version == n })
	if i < 0 {
		return nil
	}
	return &s.Versions[i]
}

func draft(v *session.Version) (string, bool) {
	var text string
	return text, json.Unmarshal(v.Editor.Fields["draft"], &text) == nil
}

// owned returns the versions of a breakpoint whose text is known to belong to
// a discussion, oldest first. The session lets one breakpoint serve several
// discussions. Then a version belongs to the one that was written with it. One
// with the same text as the version before belongs with that, and any other
// one to the first discussion that sent it later.
func (s Site) owned(id, task string) ([]*session.Version, error) {
	only := true
	written, later := map[string]string{}, map[int]string{}
	for _, m := range s.Moments {
		if m.Pos == nil || m.Pos.Discussion == nil || *m.Pos.Breakpoint != id {
			continue
		}
		only = only && m.Pos.Discussion.TaskID == task
		if m.Type == "discuss_draft" || m.Type == "discuss_send" {
			written[m.RequestID] = m.Pos.Discussion.TaskID
			if n := m.Pos.Version; later[n] == "" {
				later[n] = m.Pos.Discussion.TaskID
			}
		}
	}
	versions := map[int]*session.Version{}
	for i, v := range s.Versions {
		if v.BPID == id {
			versions[v.Version] = &s.Versions[i]
		}
	}
	var out []*session.Version
	before, owner := "", ""
	for n := 1; n <= len(versions); n++ {
		v := versions[n]
		if v == nil {
			return nil, ErrDamaged
		}
		text, ok := draft(v)
		if !ok {
			return nil, ErrDamaged
		}
		if by := written[v.RequestID]; by != "" {
			owner = by
		} else if n == 1 || text != before || owner == "" {
			owner = later[n]
		}
		if before = text; only || owner == task {
			out = append(out, v)
		}
	}
	return out, nil
}

// task is the discussion on show: that of the target, else the last active one.
func (s Site) task() string {
	if p := s.Restored.Target.Pos; p != nil && p.Discussion != nil {
		return p.Discussion.TaskID
	}
	for _, m := range slices.Backward(s.Moments) {
		if m.Pos != nil && m.Pos.Discussion != nil && slices.Contains([]string{"discuss_draft", "discuss_send", "discuss_read", "cursor"}, m.Type) {
			return m.Pos.Discussion.TaskID
		}
	}
	return ""
}

func (s Site) talk() (*Talk, error) {
	t := &Talk{TaskID: s.task(), CaretState: "ok"}
	if t.TaskID == "" {
		return nil, nil
	}
	// The last draft or message says which breakpoint holds the draft and
	// whether there is one. A discussion with neither has its last event.
	var from *Moment
	written := func(m *Moment) bool { return m != nil && (m.Type == "discuss_draft" || m.Type == "discuss_send") }
	for i := range s.Moments {
		m := &s.Moments[i]
		if m.Pos == nil || m.Pos.Discussion == nil || m.Pos.Discussion.TaskID != t.TaskID {
			continue
		}
		if written(m) || !written(from) {
			from = m
		}
		if m.Type == "discuss_send" || m.Type == "discuss_read" || m.Type == "cursor" && m.Scroll != nil {
			if t.Reading = m.Scroll; t.Reading == nil {
				t.Reading = &Scroll{MessageID: *m.Pos.Discussion.MessageID}
			}
		}
	}
	if from == nil || s.version(*from.Pos.Breakpoint, from.Pos.Version) == nil {
		return nil, ErrDamaged
	}
	t.Place, t.Breakpoint = from.Pos.Place, *from.Pos.Breakpoint
	t.Caret = session.Focus{Field: "draft", Direction: "none"}
	list, err := s.owned(t.Breakpoint, t.TaskID)
	if err != nil || len(list) == 0 {
		return t, err
	}
	latest := list[len(list)-1]
	t.Version, t.Anchors = latest.Version, latest.Anchors
	// The caret and the selection come from that event or a later cursor. A
	// version that was written for another reason does not move them.
	mine := func(m *Moment) *session.Version {
		if *m.Pos.Breakpoint == t.Breakpoint && m.Pos.Discussion.TaskID == t.TaskID {
			if i := slices.IndexFunc(list, func(v *session.Version) bool { return v.Version == m.Pos.Version }); i >= 0 {
				return list[i]
			}
		}
		return nil
	}
	at := mine(from)
	for i := range s.Moments {
		m := &s.Moments[i]
		if m.Type != "cursor" || m.Pos.Discussion == nil || written(from) && m.Seq < from.Seq {
			continue
		}
		if v := mine(m); v != nil {
			at = v
		}
	}
	if at != nil {
		t.Selection = at.Selection
	}
	if from.Type == "discuss_send" {
		return t, nil
	}
	t.Draft, _ = draft(latest)
	if at != nil {
		t.Caret = at.Editor.Focus
	}
	if t.Caret.End > utf8.RuneCountInString(t.Draft) {
		t.CaretState = "out_of_range"
	}
	return t, nil
}

func (s Site) canvas(focused bool) (*Canvas, error) {
	p := s.Restored.Target.Pos
	var from *Moment
	if focused && p != nil {
		from = &s.Moments[s.Restored.Target.Seq-1]
	} else if !focused {
		for i, m := range s.Moments {
			if m.Type == "view" {
				from = &s.Moments[i]
			}
		}
	}
	if from == nil {
		return nil, nil
	}
	if !focused {
		p = from.Pos
	}
	c := &Canvas{Place: p.Place, Viewport: p.Viewport, Filters: p.Filters, Selection: from.Selection}
	if from.Depth != nil {
		c.Depth = *from.Depth
	}
	c.Table = from.Table
	for _, m := range s.Moments[from.Seq:] {
		if m.Type != "cursor" || m.Pos.Discussion != nil {
			continue
		}
		// The session updates its target only from the same breakpoint. A view
		// has none and takes any cursor on the same map of the same run.
		q := m.Pos.Place
		if focused && (p.Breakpoint == nil || *p.Breakpoint != *m.Pos.Breakpoint) || !focused && (q.Branch != p.Place.Branch || q.Run != p.Place.Run || q.Map != p.Place.Map) {
			continue
		}
		c.Viewport, c.Filters = m.Pos.Viewport, m.Pos.Filters
		if m.Depth != nil {
			c.Depth = *m.Depth
		}
		if m.Table != nil {
			c.Table = m.Table
		}
		// An event without a selection still has that of its version, which
		// may be none.
		if c.Selection = m.Selection; c.Selection == nil {
			v := s.version(*m.Pos.Breakpoint, m.Pos.Version)
			if v == nil {
				return nil, ErrDamaged
			}
			c.Selection = v.Selection
		}
	}
	if focused && p.Breakpoint != nil {
		c.Selection = s.Restored.Selection
	}
	return c, nil
}
