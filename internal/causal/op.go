package causal

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// At is what an operation starts from. Past reads an earlier version.
type At struct {
	Ref   refs.Ref
	Model Model
	Past  func(version int) (Model, error)
}

// Element names a part of a model.
type Element struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// Change is one consequence of an operation, whether asked for or not. An
// element that stays but says something else is "changed".
type Change struct {
	Kind    string  `json:"kind"`
	Element Element `json:"element"`
}

const (
	Added   = "added"
	Removed = "removed"
	Changed = "changed"
)

// operation changes a private copy of a model.
type operation interface {
	apply(m *Model) error
}

var operations = map[string]func() operation{
	"add_node":          func() operation { return new(addNode) },
	"remove_node":       func() operation { return new(removeNode) },
	"add_edge":          func() operation { return new(addEdge) },
	"remove_edge":       func() operation { return new(removeEdge) },
	"reverse_edge":      func() operation { return new(reverseEdge) },
	"insert_mediator":   func() operation { return new(insertMediator) },
	"remove_mediator":   func() operation { return new(removeMediator) },
	"add_moderation":    func() operation { return new(addModeration) },
	"remove_moderation": func() operation { return new(removeModeration) },
	"retarget":          func() operation { return new(retarget) },
	"to_mediator":       func() operation { return new(toMediator) },
	"to_moderator":      func() operation { return new(toModerator) },
	"add_joint":         func() operation { return new(addJoint) },
	"remove_joint":      func() operation { return new(removeJoint) },
	"add_control":       func() operation { return new(addControl) },
	"remove_control":    func() operation { return new(removeControl) },
	"redefine":          func() operation { return new(redefine) },
	"set_time":          func() operation { return new(setTime) },
	"set_focal":         func() operation { return new(setFocal) },
	"drop_contrast":     func() operation { return new(dropContrast) },
}

// Apply works out what an operation makes of a model. It reads no file and
// resolves no reference. A fork gives three models, anything else gives one.
func Apply(at At, op Op) ([]Model, [][]Change, error) {
	kind, err := kindOf(op)
	if err != nil {
		return nil, nil, err
	}
	var out []Model
	switch kind {
	case "batch":
		out, err = batch(at, op)
	case "fork_order":
		out, err = fork(at, at.Model, op, op)
	case "restore":
		out, err = restore(at, op)
	default:
		var m Model
		m, err = step(at.Model, kind, op)
		out = []Model{m}
	}
	if err != nil {
		return nil, nil, err
	}
	changes := [][]Change{}
	for i := range out {
		m := &out[i]
		if at.Ref.Version > 0 {
			m.Parent = &Parent{at.Ref, slices.Clone(op)}
			if (m.Fork != at.Model.Fork || reinterprets(at.Model, *m)) && !slices.ContainsFunc(m.Contrasts, func(c Contrast) bool { return c.Ref == at.Ref }) {
				m.Contrasts = append(m.Contrasts, Contrast{at.Ref, kind})
			}
		}
		changes = append(changes, diff(at.Model, *m))
	}
	return out, changes, nil
}

func kindOf(op Op) (string, error) {
	var head struct {
		Kind string `json:"kind"`
	}
	if !fs.UniqueJSON(op) || json.Unmarshal(op, &head) != nil || head.Kind == "" {
		return "", invalid("op")
	}
	return head.Kind, nil
}

func step(m Model, kind string, op Op) (Model, error) {
	build := operations[kind]
	if build == nil {
		return m, invalid("op.kind")
	}
	x := build()
	if err := parse(op, x); err != nil {
		return m, err
	}
	next, err := m.clone()
	if err != nil {
		return m, err
	}
	if err = x.apply(&next); err != nil {
		return m, err
	}
	err = Normalize(&next)
	return next, err
}

// parse reads the members of an operation, and refuses one that it lacks.
func parse(op Op, x any) error {
	var all map[string]json.RawMessage
	if json.Unmarshal(op, &all) != nil {
		return invalid("op")
	}
	delete(all, "kind")
	t := reflect.TypeOf(x).Elem()
	for i := range t.NumField() {
		tag, optional, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if v := all[tag]; (v == nil || string(v) == "null" && tag != "time") && optional == "" {
			return invalid("op." + tag)
		}
	}
	b, err := encode(all)
	if err != nil || fs.Decode(b, x) != nil {
		return invalid("op")
	}
	return nil
}

func (m Model) clone() (out Model, err error) {
	b, err := encode(m)
	if err != nil {
		return out, err
	}
	return out, fs.Decode(b, &out)
}

// batch applies several operations as one version. Only the last may fork.
func batch(at At, op Op) ([]Model, error) {
	var x struct {
		Ops []Op `json:"ops"`
	}
	if err := parse(op, &x); err != nil {
		return nil, err
	}
	m := at.Model
	for i, next := range x.Ops {
		kind, err := kindOf(next)
		if err != nil {
			return nil, err
		}
		if kind == "fork_order" && i == len(x.Ops)-1 {
			return fork(at, m, next, op)
		}
		if m, err = step(m, kind, next); err != nil {
			return nil, err
		}
	}
	if len(x.Ops) == 0 {
		return nil, invalid("op.ops")
	}
	return []Model{m}, nil
}

// restore takes the content of an earlier version. The comparisons that were
// kept meanwhile stay.
func restore(at At, op Op) ([]Model, error) {
	var x struct {
		Version int `json:"version"`
	}
	if err := parse(op, &x); err != nil {
		return nil, err
	}
	if at.Past == nil || x.Version < 1 || x.Version >= at.Ref.Version {
		return nil, invalid("op.version")
	}
	m, err := at.Past(x.Version)
	m.Contrasts = slices.Clone(at.Model.Contrasts)
	return []Model{m}, err
}

// elements lists the parts of a model with their content.
func (m Model) elements() map[Element]any {
	out := map[Element]any{}
	for _, x := range m.Nodes {
		out[Element{"node", x.ID}] = x
	}
	for _, x := range m.Edges {
		out[Element{"edge", x.ID}] = x
	}
	for _, x := range m.Moderations {
		out[Element{"moderation", x.ID}] = x
	}
	for _, x := range m.Joints {
		out[Element{"joint", x.ID}] = x
	}
	for _, x := range m.Controls {
		out[Element{"control", x.ID}] = x
	}
	for y, x := range m.Focal {
		if x != nil {
			out[Element{"focal", y}] = *x
		}
	}
	return out
}

func statusOf(x any) string {
	switch x := x.(type) {
	case Moderation:
		return x.Status
	case Joint:
		return x.Status
	case Control:
		return x.Status
	}
	return Active
}

// diff compares two models part by part, so that no side effect goes unlisted.
func diff(a, b Model) []Change {
	old, now, out := a.elements(), b.elements(), []Change{}
	for e, x := range now {
		was, ok := old[e]
		status := statusOf(x)
		switch {
		case !ok:
			out = append(out, Change{Added, e})
		case status != Active && statusOf(was) != status:
			out = append(out, Change{status, e})
		case !reflect.DeepEqual(was, x):
			out = append(out, Change{Changed, e})
		}
	}
	for e := range old {
		if _, ok := now[e]; !ok {
			out = append(out, Change{Removed, e})
		}
	}
	slices.SortFunc(out, func(x, y Change) int {
		return strings.Compare(x.Element.Kind+" "+x.Element.ID, y.Element.Kind+" "+y.Element.ID)
	})
	return out
}

// reinterprets reports whether a change says something else about the study: a
// variable gives up a role, an arrow turns, or a variable means another thing. The
// first role of a variable takes nothing back.
func reinterprets(a, b Model) bool {
	old, now := Roles(a), Roles(b)
	for id, roles := range old {
		if now[id] != nil && roles[0] != Plain && !slices.Equal(roles, now[id]) {
			return true
		}
	}
	for _, n := range a.Nodes {
		if x := b.node(n.ID); x != nil && x.Construct != n.Construct {
			return true
		}
	}
	return slices.ContainsFunc(a.Edges, func(e Edge) bool {
		x := b.edge(e.ID)
		return x != nil && x.Expected != e.Expected || b.between(e.From, e.To) == nil && b.between(e.To, e.From) != nil
	})
}

// nodeOrID is a node that is on the canvas already, or a whole new one.
type nodeOrID struct {
	id  string
	new *Node
}

func (x *nodeOrID) UnmarshalJSON(b []byte) error {
	if json.Unmarshal(b, &x.id) == nil {
		return nil
	}
	x.new = new(Node)
	err := fs.Decode(b, x.new)
	x.id = x.new.ID
	return err
}

func (x nodeOrID) place(m *Model) error {
	if x.new != nil {
		return (&addNode{*x.new}).apply(m)
	}
	if m.node(x.id) == nil {
		return refuse("node_missing")
	}
	return nil
}

type addNode struct {
	Node Node `json:"node"`
}

func (x *addNode) apply(m *Model) error {
	if m.node(x.Node.ID) != nil {
		return refuse("node_exists")
	}
	m.Nodes = append(m.Nodes, x.Node)
	return nil
}

type removeNode struct {
	Node string `json:"node"`
}

func (x *removeNode) apply(m *Model) error {
	if m.node(x.Node) == nil {
		return refuse("node_missing")
	}
	m.Nodes = slices.DeleteFunc(m.Nodes, func(n Node) bool { return n.ID == x.Node })
	m.drop(func(e Edge) bool { return e.From == x.Node || e.To == x.Node })
	m.Moderations = slices.DeleteFunc(m.Moderations, func(w Moderation) bool { return w.Moderator == x.Node })
	m.Controls = slices.DeleteFunc(m.Controls, func(c Control) bool { return c.Node == x.Node })
	return nil
}

type addEdge struct {
	Edge Edge `json:"edge"`
}

func (x *addEdge) apply(m *Model) error {
	m.Edges = append(m.Edges, x.Edge.filled())
	return nil
}

type removeEdge struct {
	Edge string `json:"edge"`
}

func (x *removeEdge) apply(m *Model) error {
	_, err := m.cut(x.Edge)
	return err
}

// drop takes edges away, and their moderations off them at once: an edge that is
// drawn next may get the name of one that is gone.
func (m *Model) drop(gone func(Edge) bool) {
	for _, e := range m.Edges {
		if !gone(e) {
			continue
		}
		for i := range m.Moderations {
			if w := &m.Moderations[i]; w.Status == Active && *w.Target == e.ID {
				w.Status, w.Was, w.Target = Pending, w.Target, nil
			}
		}
	}
	m.Edges = slices.DeleteFunc(m.Edges, gone)
}

func (m *Model) cut(id string) (Edge, error) {
	e := m.edge(id)
	if e == nil {
		return Edge{}, refuse("edge_missing")
	}
	old := *e
	m.drop(func(e Edge) bool { return e.ID == id })
	return old, nil
}

// join draws an edge that is named after its ends.
func (m *Model) join(from, to string) error {
	if m.between(from, to) != nil {
		return refuse("edge_exists")
	}
	m.Edges = append(m.Edges, Edge{ID: m.free(from + "-" + to), From: from, To: to}.filled())
	return nil
}

type reverseEdge struct {
	Edge string `json:"edge"`
}

func (x *reverseEdge) apply(m *Model) error {
	// The reasons for one direction say nothing about the other.
	old, err := m.cut(x.Edge)
	if err != nil {
		return err
	}
	return m.join(old.To, old.From)
}

type insertMediator struct {
	Edge       string   `json:"edge"`
	Node       nodeOrID `json:"node"`
	KeepDirect bool     `json:"keep_direct"`
}

func (x *insertMediator) apply(m *Model) error {
	e := m.edge(x.Edge)
	if e == nil {
		return refuse("edge_missing")
	}
	return m.mediate(e.From, x.Node, e.To, x.KeepDirect)
}

func (m *Model) mediate(from string, node nodeOrID, to string, keep bool) error {
	direct := m.between(from, to)
	if direct == nil {
		return refuse("edge_missing")
	}
	if node.id == from || node.id == to {
		return refuse("node_is_endpoint")
	}
	id := direct.ID
	if err := node.place(m); err != nil {
		return err
	}
	if err := m.join(from, node.id); err != nil {
		return err
	}
	if err := m.join(node.id, to); err != nil {
		return err
	}
	if !keep {
		_, err := m.cut(id)
		return err
	}
	return nil
}

type removeMediator struct {
	In            string `json:"in_edge"`
	Out           string `json:"out_edge"`
	RestoreDirect bool   `json:"restore_direct"`
}

func (x *removeMediator) apply(m *Model) error {
	in, out, err := m.unlink(x.In, x.Out)
	if err != nil || !x.RestoreDirect || m.between(in.From, out.To) != nil {
		return err
	}
	return m.join(in.From, out.To)
}

// unlink takes away two edges that meet, and nothing else: the variable may be
// on another path too.
func (m *Model) unlink(first, second string) (Edge, Edge, error) {
	in, out := m.edge(first), m.edge(second)
	if in == nil || out == nil {
		return Edge{}, Edge{}, refuse("edge_missing")
	}
	if in.To != out.From || in.From == out.To {
		return Edge{}, Edge{}, refuse("edges_do_not_meet")
	}
	a, _ := m.cut(first)
	b, err := m.cut(second)
	return a, b, err
}

type addModeration struct {
	Node     nodeOrID `json:"node"`
	Edge     string   `json:"edge"`
	Question string   `json:"question,omitempty"`
}

func (x *addModeration) apply(m *Model) error {
	if err := x.Node.place(m); err != nil {
		return err
	}
	return m.moderate(x.Node.id, x.Edge, x.Question)
}

func (m *Model) moderate(node, edge, question string) error {
	e := m.edge(edge)
	switch {
	case e == nil:
		return refuse("edge_missing")
	case e.From == node || e.To == node:
		return refuse("node_is_endpoint")
	case slices.ContainsFunc(m.Moderations, func(w Moderation) bool { return w.Moderator == node && w.Target != nil && *w.Target == edge }):
		return refuse("moderation_exists")
	}
	if blank(question) {
		question = node + " 是否改变 " + e.From + " → " + e.To + " 的关系"
	}
	m.Moderations = append(m.Moderations, Moderation{ID: m.free("w-" + node), Moderator: node, Target: new(e.ID), Status: Active, Question: question, Evidence: []Evidence{}})
	return nil
}

type removeModeration struct {
	Moderation string `json:"moderation"`
}

func (x *removeModeration) apply(m *Model) error {
	if m.moderation(x.Moderation) == nil {
		return refuse("moderation_missing")
	}
	m.Moderations = slices.DeleteFunc(m.Moderations, func(w Moderation) bool { return w.ID == x.Moderation })
	return nil
}

type retarget struct {
	Moderation string `json:"moderation"`
	Edge       string `json:"edge"`
}

func (x *retarget) apply(m *Model) error {
	w, e := m.moderation(x.Moderation), m.edge(x.Edge)
	switch {
	case w == nil:
		return refuse("moderation_missing")
	case e == nil:
		return refuse("edge_missing")
	case e.From == w.Moderator || e.To == w.Moderator:
		return refuse("node_is_endpoint")
	case slices.ContainsFunc(m.Moderations, func(o Moderation) bool {
		return o.Moderator == w.Moderator && o.Target != nil && *o.Target == e.ID
	}):
		return refuse("moderation_exists")
	}
	w.Target, w.Was, w.Status = new(e.ID), nil, Active
	return nil
}

type toMediator struct {
	Moderation string `json:"moderation"`
	Node       string `json:"node"`
	From       string `json:"from"`
	To         string `json:"to"`
	KeepDirect bool   `json:"keep_direct"`
}

func (x *toMediator) apply(m *Model) error {
	w := m.moderation(x.Moderation)
	if w == nil || w.Status != Active || w.Moderator != x.Node {
		return refuse("moderation_not_active")
	}
	if err := (&removeModeration{x.Moderation}).apply(m); err != nil {
		return err
	}
	return m.mediate(x.From, nodeOrID{id: x.Node}, x.To, x.KeepDirect)
}

type toModerator struct {
	Node   string        `json:"node"`
	In     string        `json:"in_edge"`
	Out    string        `json:"out_edge"`
	Target edgeOrBetween `json:"target"`
}

// edgeOrBetween is an edge, or two ends that still need a direct one.
type edgeOrBetween struct {
	id       string
	From, To string
}

func (x *edgeOrBetween) UnmarshalJSON(b []byte) error {
	if json.Unmarshal(b, &x.id) == nil {
		return nil
	}
	var ends struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	err := fs.Decode(b, &ends)
	x.From, x.To = ends.From, ends.To
	return err
}

func (x *toModerator) apply(m *Model) error {
	in, _, err := m.unlink(x.In, x.Out)
	if err != nil {
		return err
	}
	if in.To != x.Node {
		return refuse("edges_do_not_meet")
	}
	target := x.Target.id
	if target == "" {
		if m.node(x.Target.From) == nil || m.node(x.Target.To) == nil {
			return refuse("node_missing")
		}
		if m.between(x.Target.From, x.Target.To) == nil {
			if err = m.join(x.Target.From, x.Target.To); err != nil {
				return err
			}
		}
		target = m.between(x.Target.From, x.Target.To).ID
	}
	return m.moderate(x.Node, target, "")
}

type addJoint struct {
	Moderations []string `json:"moderations"`
}

func (x *addJoint) apply(m *Model) error {
	if !m.joinable(x.Moderations) {
		return refuse("moderations_not_joinable")
	}
	list := slices.Sorted(slices.Values(x.Moderations))
	if slices.ContainsFunc(m.Joints, func(j Joint) bool { return j.Status == Active && slices.Equal(j.Moderations, list) }) {
		return refuse("joint_exists")
	}
	m.Joints = append(m.Joints, Joint{ID: m.free("joint"), Moderations: list, Status: Active, Evidence: []Evidence{}})
	return nil
}

type removeJoint struct {
	Joint string `json:"joint"`
}

func (x *removeJoint) apply(m *Model) error {
	n := len(m.Joints)
	if m.Joints = slices.DeleteFunc(m.Joints, func(j Joint) bool { return j.ID == x.Joint }); len(m.Joints) == n {
		return refuse("joint_missing")
	}
	return nil
}

type addControl struct {
	Node     nodeOrID `json:"node"`
	Outcomes []string `json:"outcomes"`
	Reason   string   `json:"reason"`
}

func (x *addControl) apply(m *Model) error {
	if err := x.Node.place(m); err != nil {
		return err
	}
	if blank(x.Reason) {
		return invalid("op.reason")
	}
	for i, y := range x.Outcomes {
		if m.node(y) == nil || y == x.Node.id || slices.Contains(x.Outcomes[:i], y) {
			return invalid("op.outcomes")
		}
	}
	if len(x.Outcomes) == 0 {
		return invalid("op.outcomes")
	}
	if slices.ContainsFunc(m.Controls, func(c Control) bool {
		return c.Node == x.Node.id && slices.ContainsFunc(c.Outcomes, func(y string) bool { return slices.Contains(x.Outcomes, y) })
	}) {
		return refuse("control_exists")
	}
	m.Controls = append(m.Controls, Control{ID: m.free("ctl-" + x.Node.id), Node: x.Node.id, Outcomes: x.Outcomes, Reason: x.Reason, Status: Active})
	return nil
}

type removeControl struct {
	Control string `json:"control"`
}

func (x *removeControl) apply(m *Model) error {
	n := len(m.Controls)
	if m.Controls = slices.DeleteFunc(m.Controls, func(c Control) bool { return c.ID == x.Control }); len(m.Controls) == n {
		return refuse("control_missing")
	}
	return nil
}

type redefine struct {
	Element string                     `json:"element"`
	Fields  map[string]json.RawMessage `json:"fields"`
}

func (x *redefine) apply(m *Model) error {
	if n := m.node(x.Element); n != nil {
		return amend(n, x.Fields, "construct", "measure")
	}
	if e := m.edge(x.Element); e != nil {
		return amend(e, x.Fields, "expected", "rationale", "evidence")
	}
	if w := m.moderation(x.Element); w != nil {
		return amend(w, x.Fields, "question", "evidence")
	}
	for i := range m.Joints {
		if m.Joints[i].ID == x.Element {
			return amend(&m.Joints[i], x.Fields, "evidence")
		}
	}
	for i := range m.Controls {
		if m.Controls[i].ID == x.Element {
			return amend(&m.Controls[i], x.Fields, "reason")
		}
	}
	return refuse("element_missing")
}

// amend replaces some fields of an element, and only those that may change here.
func amend[T any](x *T, fields map[string]json.RawMessage, allowed ...string) error {
	if len(fields) == 0 {
		return invalid("op.fields")
	}
	b, err := encode(x)
	if err != nil {
		return err
	}
	all := map[string]json.RawMessage{}
	if json.Unmarshal(b, &all) != nil {
		return invalid("op.fields")
	}
	for k, v := range fields {
		if !slices.Contains(allowed, k) || string(v) == "null" && k != "measure" {
			return invalid("op.fields." + k)
		}
		all[k] = v
	}
	var next T
	if b, err = encode(all); err != nil || fs.Decode(b, &next) != nil {
		return invalid("op.fields")
	}
	*x = next
	return nil
}

type setTime struct {
	Node string `json:"node"`
	Time *int   `json:"time"`
}

func (x *setTime) apply(m *Model) error {
	n := m.node(x.Node)
	if n == nil {
		return refuse("node_missing")
	}
	n.Time = x.Time
	return nil
}

type setFocal struct {
	Outcome string `json:"outcome"`
	Node    string `json:"node"`
}

func (x *setFocal) apply(m *Model) error {
	if m.between(x.Node, x.Outcome) == nil {
		return refuse("edge_missing")
	}
	m.Focal[x.Outcome] = &x.Node
	return nil
}

type dropContrast struct {
	Ref refs.Ref `json:"ref"`
}

func (x *dropContrast) apply(m *Model) error {
	n := len(m.Contrasts)
	if m.Contrasts = slices.DeleteFunc(m.Contrasts, func(c Contrast) bool { return c.Ref == x.Ref }); len(m.Contrasts) == n {
		return refuse("contrast_missing")
	}
	return nil
}

// Branches of a fork, in the order of its models.
var branches = []struct{ id, suffix string }{{"parallel", "-p"}, {"m1_first", "-a"}, {"m2_first", "-b"}}

type forkOrder struct {
	Edge       string     `json:"edge"`
	Mediators  []nodeOrID `json:"mediators"`
	KeepDirect bool       `json:"keep_direct"`
}

// forkID follows from the base and the operation, so a repeated request makes
// the same three models.
func forkID(at At, op Op) (string, error) {
	sha, err := refs.Digest(map[string]any{"study": at.Ref.Study, "base": at.Ref, "op": op})
	if err != nil {
		return "", err
	}
	return sha[:16], nil
}

// fork makes the three orders of two mediators from m, which is the base of the
// operation, or what the earlier steps of a batch made of it.
func fork(at At, m Model, op, whole Op) ([]Model, error) {
	var x forkOrder
	if err := parse(op, &x); err != nil {
		return nil, err
	}
	if len(x.Mediators) != 2 || x.Mediators[0].id == x.Mediators[1].id {
		return nil, invalid("op.mediators")
	}
	e := m.edge(x.Edge)
	if e == nil {
		return nil, refuse("edge_missing")
	}
	from, to, a, b := e.From, e.To, x.Mediators[0].id, x.Mediators[1].id
	mine := map[[2]string]bool{{from, a}: true, {a, to}: true, {from, b}: true, {b, to}: true}
	if slices.ContainsFunc(m.Edges, func(e Edge) bool {
		return !mine[[2]string{e.From, e.To}] && (one(a, e.From, e.To) || one(b, e.From, e.To))
	}) {
		return nil, refuse("mediator_on_another_path")
	}
	id, err := forkID(at, whole)
	if err != nil {
		return nil, err
	}
	out := []Model{}
	for i, want := range [][][2]string{
		{{from, a}, {a, to}, {from, b}, {b, to}},
		{{from, a}, {a, b}, {b, to}},
		{{from, b}, {b, a}, {a, to}},
	} {
		n, err := m.clone()
		if err != nil {
			return nil, err
		}
		for _, x := range x.Mediators {
			if err := x.place(&n); err != nil {
				return nil, err
			}
		}
		if from == a || from == b || to == a || to == b {
			return nil, refuse("node_is_endpoint")
		}
		n.drop(func(e Edge) bool {
			p := [2]string{e.From, e.To}
			return mine[p] && !slices.Contains(want, p) || e.ID == x.Edge && !x.KeepDirect
		})
		for _, p := range want {
			if n.between(p[0], p[1]) == nil {
				if err = n.join(p[0], p[1]); err != nil {
					return nil, err
				}
			}
		}
		n.ID, n.Fork = m.ID+"-"+id[:8]+branches[i].suffix, id
		if err = Normalize(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

// history reads the version that an operation starts from.
func (r *reader) history(id string, base int) (At, error) {
	o, err := r.Latest("model", id)
	if err != nil {
		return At{}, err
	}
	if o.Ref.Version != base {
		return At{}, &refs.Stale{Latest: o}
	}
	m, err := refs.Read[Model](o)
	return At{Ref: o.Ref, Model: m, Past: func(version int) (Model, error) {
		o, err := r.Version("model", id, version)
		if err != nil {
			return Model{}, err
		}
		return refs.Read[Model](o)
	}}, err
}

// touched names the elements that a change is about.
func touched(changes []Change) []string {
	out := map[string]bool{}
	for _, c := range changes {
		out[c.Element.ID] = true
	}
	return slices.Sorted(maps.Keys(out))
}
