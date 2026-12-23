package causal

import (
	"maps"
	"math"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Layout is where the variables of a model stand. Moving one says nothing about
// the study, so it has versions of its own.
type Layout struct {
	Positions map[string]Point `json:"positions"`
}

// LayoutRequest moves some variables, or takes the positions of an earlier
// version back.
type LayoutRequest struct {
	library.Head
	Positions map[string]Point `json:"positions"`
	Restore   int              `json:"restore"`
}

// SaveLayout writes nothing but the layout.
func (s *Store) SaveLayout(study refs.Study, by refs.Actor, q LayoutRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	w := refs.Request{Study: study, ID: q.RequestID, Op: "layout", Body: q, By: by, Locks: []refs.Lock{refs.Models}}
	out, err := s.Journal.Write(w, func(tx *refs.Tx) error {
		o, err := tx.Latest("model", q.ID)
		if err != nil {
			return err
		}
		m, err := refs.Read[Model](o)
		if err != nil {
			return err
		}
		from := q.BaseVersion
		if q.Restore > 0 {
			if len(q.Positions) > 0 || q.Restore >= q.BaseVersion {
				return invalid("restore")
			}
			from = q.Restore
		}
		next := Layout{Positions: map[string]Point{}}
		if from > 0 {
			if o, err = tx.Version("layout", q.ID, from); err != nil {
				return err
			}
			if next, err = refs.Read[Layout](o); err != nil {
				return err
			}
		}
		for id, p := range q.Positions {
			if m.node(id) == nil {
				return invalid("positions")
			}
			next.Positions[id] = p
		}
		// The place of a variable that is gone would come back with its name.
		maps.DeleteFunc(next.Positions, func(id string, _ Point) bool { return m.node(id) == nil })
		_, err = tx.Put("layout", q.ID, q.BaseVersion, next)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return out.Outputs[0], nil
}

// Target is what a dropped arrow points at.
type Target struct {
	State string   `json:"state"` // node, edge, choose or none
	Node  string   `json:"node,omitempty"`
	Edges []string `json:"edges"`
	Text  string   `json:"text"`
}

// Hit finds the target under a point. The end of a moderation has to be an
// arrow, and when two arrows are near the researcher chooses.
func Hit(m Model, l Layout, at Point, threshold float64) Target {
	for _, n := range m.Nodes {
		if p, ok := l.Positions[n.ID]; ok && math.Hypot(p.X-at.X, p.Y-at.Y) <= threshold {
			return Target{State: "node", Node: n.ID, Edges: []string{}, Text: "落在变量上，不建立调节"}
		}
	}
	near := []string{}
	for _, e := range m.Edges {
		a, ok := l.Positions[e.From]
		b, both := l.Positions[e.To]
		if ok && both && distance(at, a, b) <= threshold {
			near = append(near, e.ID)
		}
	}
	slices.Sort(near)
	switch len(near) {
	case 0:
		return Target{State: "none", Edges: near, Text: "附近没有箭头"}
	case 1:
		return Target{State: "edge", Edges: near, Text: "指向这条箭头"}
	}
	return Target{State: "choose", Edges: near, Text: "附近有多条箭头，请先选定一条"}
}

func distance(p, a, b Point) float64 {
	dx, dy := b.X-a.X, b.Y-a.Y
	t := 0.0
	if size := dx*dx + dy*dy; size > 0 {
		t = min(1, max(0, ((p.X-a.X)*dx+(p.Y-a.Y)*dy)/size))
	}
	return math.Hypot(a.X+t*dx-p.X, a.Y+t*dy-p.Y)
}
