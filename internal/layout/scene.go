package layout

import (
	"encoding/json"
	"slices"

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

// work leaves out opening, closing and switching, which every visit has.
func (m Moment) work() bool {
	return slices.Contains([]string{"edit", "discuss_draft", "discuss_send", "discuss_read", "cursor", "view", "decide", "run_request",
		"mark_set", "mark_change", "mark_cancel", "todo_create", "todo_done"}, m.Type)
}

// Site is a snapshot of one study's session. The reader takes all three parts
// under one session lock, after it has finished interrupted requests.
type Site struct {
	Restored session.Restoration
	// Moments is the whole journal from sequence number one.
	Moments []Moment
	// Breakpoints has the latest version of each.
	Breakpoints []session.Version
}

// Sessions is what this package needs from the session store.
type Sessions interface {
	Session(Study) (Site, error)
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
type Talk struct {
	TaskID     string             `json:"task_id"`
	Place      session.Place      `json:"place"`
	Breakpoint string             `json:"breakpoint"`
	Version    int                `json:"version"`
	Draft      string             `json:"draft"`
	Caret      session.Focus      `json:"caret"`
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
	out.Canvas = site.canvas(out.Focus == "canvas")
	return out, nil
}

func (s Site) talk() (*Talk, error) {
	inside := func(m Moment) bool {
		return m.Pos != nil && m.Pos.Discussion != nil && m.Pos.Breakpoint != nil &&
			slices.Contains([]string{"discuss_draft", "discuss_send", "discuss_read", "cursor"}, m.Type)
	}
	last := s.Restored.Target.Pos
	if last == nil || last.Discussion == nil {
		last = nil
		for _, m := range s.Moments {
			if inside(m) {
				last = m.Pos
			}
		}
	}
	if last == nil {
		return nil, nil
	}
	i := slices.IndexFunc(s.Breakpoints, func(v session.Version) bool { return v.BPID == *last.Breakpoint })
	if i < 0 {
		return nil, ErrDamaged
	}
	// Each draft and each cursor update is a version of its own, so the latest
	// one holds the newest text together with the newest caret.
	v := s.Breakpoints[i]
	t := &Talk{TaskID: last.Discussion.TaskID, Place: last.Place, Breakpoint: v.BPID, Version: v.Version,
		Caret: v.Editor.Focus, Selection: v.Selection, Anchors: v.Anchors}
	if json.Unmarshal(v.Editor.Fields["draft"], &t.Draft) != nil {
		return nil, ErrDamaged
	}
	sent := false
	for _, m := range s.Moments {
		if !inside(m) || m.Pos.Discussion.TaskID != t.TaskID {
			continue
		}
		switch m.Type {
		case "discuss_draft":
			sent = false
			continue
		case "discuss_send":
			sent = true
		case "cursor":
			if m.Scroll == nil {
				continue
			}
		}
		if t.Reading = m.Scroll; t.Reading == nil {
			t.Reading = &Scroll{MessageID: *m.Pos.Discussion.MessageID}
		}
	}
	if sent {
		t.Draft, t.Caret = "", session.Focus{Field: "draft", Direction: "none"}
	}
	return t, nil
}

func (s Site) canvas(focused bool) *Canvas {
	var from *Moment
	if focused {
		if s.Restored.Target.Pos == nil {
			return nil
		}
		from = &s.Moments[s.Restored.Target.Seq-1]
	} else {
		for i, m := range s.Moments {
			if m.Type == "view" {
				from = &s.Moments[i]
			}
		}
	}
	if from == nil {
		return nil
	}
	p := from.Pos
	c := &Canvas{Place: p.Place}
	apply := func(m Moment) {
		c.Viewport, c.Filters = m.Pos.Viewport, m.Pos.Filters
		if m.Depth != nil {
			c.Depth = *m.Depth
		}
		if m.Table != nil {
			c.Table = m.Table
		}
		if m.Selection != nil {
			c.Selection = m.Selection
		}
	}
	apply(*from)
	if focused && c.Selection == nil {
		c.Selection = s.Restored.Selection
	}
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
		apply(m)
	}
	return c
}
