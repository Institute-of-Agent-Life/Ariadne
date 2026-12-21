package session

import (
	"cmp"
	"slices"
)

func defaults() Classes {
	return Classes{"edit": Research, "discuss_send": Research, "decide": Research, "run_request": Research, "discuss_draft": Browse, "discuss_read": Browse, "view": Browse}
}

// Fold consumes validated events. The journal reader separately verifies
// continuity, so callers may also replay unordered copies without mutating them.
func Fold(events []Event) State {
	order := func(a, b Event) int { return cmp.Compare(a.Seq, b.Seq) }
	if !slices.IsSortedFunc(events, order) {
		events = slices.Clone(events)
		slices.SortStableFunc(events, order)
	}
	s := State{Classes: defaults(), Todos: map[string]Todo{}, Cursors: map[string]Event{}}
	for _, e := range events {
		s.apply(e)
	}
	return s
}

func (s *State) apply(e Event) {
	if e.Actor != "researcher" {
		return
	}
	switch e.Type {
	case "classes_set":
		for k, v := range e.Classes {
			if _, ok := s.Classes[k]; ok {
				s.Classes[k] = v
			}
		}
		s.ClassesVersion = e.Seq
	case "mark_set":
		if s.Mark != nil {
			if s.Mark.State == Active {
				s.Mark.State = Replaced
			}
			s.Prior = append(s.Prior, *s.Mark)
		}
		s.Mark = &Mark{e.MarkID, Active, *e.Pos, e.Seq, *e.Condition}
		s.MarkVersion = e.Seq
	case "mark_change":
		s.Mark.Condition = *e.Condition
		s.MarkVersion = e.Seq
	case "mark_cancel":
		s.Mark.State = Cancelled
		s.MarkVersion = e.Seq
	case "todo_create":
		s.Todos[e.TodoID] = Todo{e.TodoID, e.Title, e.Breakpoint, 0}
	case "todo_done":
		t := s.Todos[e.TodoID]
		t.DoneSeq = e.Seq
		s.Todos[e.TodoID] = t
	case "edit":
		s.LastEdit = &e
	case "discuss_send":
		s.LastDiscussion = &e
	case "view":
		s.LastView = &e
	case "leave":
		s.LastLeave = &e
	case "cursor":
		s.Cursors[*e.Pos.Breakpoint] = e
	}
	research := s.Classes[e.Type] == Research
	if research && e.Pos != nil {
		s.LastResearchTarget = &e
	}
	m := s.Mark
	if m == nil || m.State != Active {
		return
	}
	release := false
	switch m.Condition.Kind {
	case "until_start":
		if research {
			p := e.Place
			if e.Pos != nil {
				p = &e.Pos.Place
			}
			q := m.Pos.Place
			release = p.Branch == q.Branch && p.Object.Kind == q.Object.Kind && p.Object.ID == q.Object.ID
		}
	case "until_todo":
		release = e.Type == "todo_done" && e.TodoID == m.Condition.TodoID
	}
	if release {
		m.State = Released
		s.MarkVersion = e.Seq
	}
}

// Resolve returns the historic place and discussion. Version identifies
// the snapshot supplying focus and selection, independent of the latest text.
func Resolve(s State) Target {
	var r Target
	if m := s.Mark; m != nil && m.State == Active {
		r = Target{"mark", m.Seq, &m.Pos}
	} else {
		e := s.LastResearchTarget
		if e == nil {
			e = s.LastView
		}
		if e == nil {
			return Target{Rule: "home"}
		}
		r = Target{"last_discussion", e.Seq, e.Pos}
		switch e.Type {
		case "edit":
			r.Rule = "last_edit"
		case "view":
			r.Rule = "last_view"
		}
	}
	p := *r.Pos
	if p.Breakpoint != nil {
		if c := s.Cursors[*p.Breakpoint]; c.Seq > r.Seq {
			p.Viewport, p.Filters, p.Version = c.Pos.Viewport, c.Pos.Filters, c.Pos.Version
		}
	}
	r.Pos = &p
	return r
}
