package lineage

import (
	"fmt"
	"slices"
)

type Object struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}
type Anchor struct {
	Term string `json:"term"`
}
type TimeRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}
type Context struct {
	Study  string     `json:"study"`
	Branch string     `json:"branch"`
	Run    string     `json:"run"`
	Map    string     `json:"map"`
	Object Object     `json:"object"`
	Anchor *Anchor    `json:"anchor"`
	Sample []string   `json:"sample"`
	Time   *TimeRange `json:"time"`
}
type Candidate struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Relation string `json:"relation"`
}
type Missing struct {
	Relation string   `json:"relation"`
	Detail   string   `json:"detail"`
	Actions  []string `json:"actions"`
}
type Location struct {
	Context    Context     `json:"context"`
	Highlight  []string    `json:"highlight"`
	Candidates []Candidate `json:"candidates"`
	Missing    []Missing   `json:"missing"`
	Back       Context     `json:"back"`
}

func (l *Location) missing(relation, detail string) {
	l.Missing = append(l.Missing, Missing{relation, detail, []string{"检查来源声明和对应的证据，补齐后重新运行"}})
}

// Locate uses selection record keys supplied by the selection owner. The
// owner validates the items' run IDs. Every item must have a return path.
func (r *Run) Locate(ctx Context, to string, selection []string) (*Location, error) {
	if !r.Eligibility.OK() {
		return nil, ErrIneligible
	}
	d := r.Declaration
	if ctx.Run != r.ID || ctx.Study != d.Study.ID || ctx.Branch != d.Branch.ID || !one(to, "tree", "theory", "flow") || !one(ctx.Map, "tree", "theory", "flow") {
		return nil, ErrBadRequest
	}
	l := &Location{ctx, []string{}, []Candidate{}, []Missing{}, ctx}
	l.Context.Map = to
	obj := ctx.Object
	if obj.Kind == "selection" {
		if len(selection) == 0 {
			return nil, ErrBadRequest
		}
		if to != "tree" {
			obj = Object{"record", selection[0]}
		}
	}
	id := obj.ID
	var edge TheoryEdge
	var flow FlowNode
	switch obj.Kind {
	case "run":
		if id != r.ID {
			return nil, ErrNotFound
		}
	case "coefficient":
		if id != r.coefficient.Term {
			return nil, ErrNotFound
		}
	case "theory_node":
		if !slices.ContainsFunc(d.Theory.Nodes, func(n TheoryNode) bool { return n.ID == id }) {
			return nil, ErrNotFound
		}
	case "theory_edge":
		for _, e := range d.Theory.Edges {
			if e.ID == id {
				edge = e
			}
		}
		if edge.ID == "" {
			return nil, ErrNotFound
		}
	case "flow_node":
		for _, n := range d.Flow.Nodes {
			if n.ID == id {
				flow = n
			}
		}
		if flow.ID == "" {
			return nil, ErrNotFound
		}
	case "record":
		if _, err := r.Record(id); err != nil {
			return nil, err
		}
	case "unit":
		if _, err := r.Unit(id); err != nil {
			return nil, err
		}
	case "selection":
	default:
		return nil, ErrBadRequest
	}
	if to == "tree" {
		r.locateTree(l, obj, edge, selection)
		return l, nil
	}

	var targets []Object
	var candidates []Candidate
	add := func(kind, id, label, relation string) {
		if slices.Contains(l.Highlight, id) {
			return
		}
		targets = append(targets, Object{kind, id})
		candidates = append(candidates, Candidate{id, label, relation})
		l.Highlight = append(l.Highlight, id)
	}
	if to == "flow" {
		if obj.Kind == "flow_node" {
			add(obj.Kind, id, flow.Label, "self")
		}
		if one(obj.Kind, "theory_node", "theory_edge") {
			for _, b := range d.Binds {
				if b.Theory == id {
					for _, n := range d.Flow.Nodes {
						if n.ID == b.Flow {
							add("flow_node", n.ID, n.Label, b.Relation)
						}
					}
				}
			}
		}
		term := edge.Term
		if one(obj.Kind, "run", "coefficient") {
			term = r.coefficient.Term
		}
		for _, n := range d.Flow.Nodes {
			if term != "" && n.Kind == "estimate" && slices.Contains(n.Terms, term) {
				add("flow_node", n.ID, n.Label, "estimated_by")
			}
			if one(obj.Kind, "unit", "record") && n.Level == obj.Kind {
				add("flow_node", n.ID, n.Label, "level")
			}
		}
	} else {
		matches := func(e TheoryEdge) bool {
			if e.Term == "" {
				return false
			}
			if obj.Kind != "flow_node" {
				return one(obj.Kind, "run", "coefficient") && e.Term == r.coefficient.Term
			}
			if flow.Kind != "estimate" {
				return false
			}
			if ctx.Anchor != nil {
				return e.Term == ctx.Anchor.Term
			}
			return slices.Contains(flow.Terms, e.Term)
		}
		edgeLabel := func(e TheoryEdge) string {
			if e.Term != "" {
				return e.Term
			}
			return e.ID
		}
		if one(obj.Kind, "theory_node", "theory_edge") {
			add(obj.Kind, id, id, "self")
		}
		bind := func(kind string) {
			for _, b := range d.Binds {
				if obj.Kind == "flow_node" {
					if b.Flow != id {
						continue
					}
				} else if !slices.ContainsFunc(d.Flow.Nodes, func(n FlowNode) bool { return n.ID == b.Flow && n.Kind == kind }) {
					continue
				}
				if flow.Kind != "estimate" {
					for _, n := range d.Theory.Nodes {
						if b.Theory == n.ID {
							add("theory_node", n.ID, n.Label, b.Relation)
						}
					}
				}
				if obj.Kind == "flow_node" {
					for _, e := range d.Theory.Edges {
						if b.Theory == e.ID && (flow.Kind != "estimate" || matches(e)) {
							add("theory_edge", e.ID, edgeLabel(e), b.Relation)
						}
					}
				}
			}
		}
		switch obj.Kind {
		case "unit":
			bind("aggregate")
		case "record":
			bind("source")
			if len(targets) == 0 {
				bind("cleaning")
			}
		case "flow_node":
			bind("")
		}
		for _, e := range d.Theory.Edges {
			if matches(e) {
				add("theory_edge", e.ID, edgeLabel(e), "estimated_by")
			}
		}
	}
	switch len(targets) {
	case 0:
		l.missing(obj.Kind+"_to_"+to, fmt.Sprintf("%s 缺少与 %s 的对应关系", id, to))
	case 1:
		l.Context.Object = targets[0]
	default:
		l.Candidates = candidates
	}
	return l, nil
}

func (r *Run) locateTree(l *Location, obj Object, edge TheoryEdge, items []string) {
	target := Object{"run", r.ID}
	coefficient := Object{"coefficient", r.coefficient.Term}
	switch obj.Kind {
	case "coefficient":
		target = coefficient
	case "theory_edge":
		if edge.Term == r.coefficient.Term {
			target = coefficient
		}
	case "flow_node":
		if l.Context.Anchor != nil {
			target = coefficient
		}
	case "unit":
		trace, _ := r.Trace("unit:"+obj.ID, "up")
		if len(trace.Root.Children) > 0 {
			target = coefficient
		} else {
			detail := "单位未入样"
			if p := trace.Root.Stop; p != nil {
				detail = p.Detail
				if p.At.Level == "unit" {
					target = obj
				}
			} else {
				target = obj
			}
			l.missing("path_up", obj.ID+"："+detail)
		}
	case "record", "selection":
		if obj.Kind == "record" {
			items = []string{obj.ID}
		}
		for _, key := range items {
			v, err := r.Record(key)
			if err != nil {
				l.missing("path_up", key+"：记录不可用")
				continue
			}
			if v.Stop == nil && len(v.PathUp) > 0 && v.PathUp[len(v.PathUp)-1].Level == "coefficient" {
				continue
			}
			detail := "单位未入样"
			if v.Stop != nil {
				detail = v.Stop.Detail
			}
			l.missing("path_up", key+"："+detail)
			if obj.Kind == "record" {
				if v.Text != nil {
					target = obj
				}
				if len(v.PathUp) > 0 && v.PathUp[len(v.PathUp)-1].Level == "unit" {
					target = Object{"unit", *v.Unit}
				}
			}
		}
		if len(l.Missing) == 0 {
			target = coefficient
		}
	}
	l.Context.Object = target
	l.Highlight = []string{target.ID}
}
