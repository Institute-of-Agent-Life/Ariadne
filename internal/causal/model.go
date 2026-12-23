package causal

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Node is a variable at one time. A variable that is measured twice has two
// nodes with the same construct.
type Node struct {
	ID        string    `json:"id"`
	Construct refs.Ref  `json:"construct"`
	Measure   *refs.Ref `json:"measure"`
	Time      *int      `json:"time"`
}

type Edge struct {
	ID        string     `json:"id"`
	From      string     `json:"from"`
	To        string     `json:"to"`
	Expected  string     `json:"expected"`
	Rationale string     `json:"rationale"`
	Evidence  []Evidence `json:"evidence"`
}

// Moderation points at an edge, not at a variable. Was is the edge that it
// pointed at before that edge went away.
type Moderation struct {
	ID        string     `json:"id"`
	Moderator string     `json:"moderator"`
	Target    *string    `json:"target"`
	Was       *string    `json:"was"`
	Status    string     `json:"status"`
	Question  string     `json:"question"`
	Evidence  []Evidence `json:"evidence"`
}

// Joint asks how several moderators work together. Only the researcher adds one.
type Joint struct {
	ID          string     `json:"id"`
	Moderations []string   `json:"moderations"`
	Status      string     `json:"status"`
	Evidence    []Evidence `json:"evidence"`
}

type Control struct {
	ID       string   `json:"id"`
	Node     string   `json:"node"`
	Outcomes []string `json:"outcomes"`
	Reason   string   `json:"reason"`
	Status   string   `json:"status"`
}

type Contrast struct {
	Ref    refs.Ref `json:"ref"`
	Reason string   `json:"reason"`
}

// Op is one change of a model as JSON. Its member "kind" says which one, and it
// carries everything that the change needs.
type Op = json.RawMessage

// Parent is the version that an operation changed.
type Parent struct {
	Ref refs.Ref `json:"ref"`
	Op  Op       `json:"op"`
}

// Model is one version of one branch. The role of a variable is not stored: it
// follows from how the variable is connected.
type Model struct {
	Schema      string             `json:"schema"`
	ID          string             `json:"model"`
	Parent      *Parent            `json:"parent"`
	Fork        string             `json:"fork,omitempty"`
	Nodes       []Node             `json:"nodes"`
	Focal       map[string]*string `json:"focal"`
	Edges       []Edge             `json:"edges"`
	Moderations []Moderation       `json:"moderations"`
	Joints      []Joint            `json:"joints"`
	Controls    []Control          `json:"controls"`
	Contrasts   []Contrast         `json:"contrasts"`
	library.Origin
}

// States of an element. Only an active one enters an equation.
const (
	Active  = "active"
	Pending = "pending"
	Invalid = "invalid"
)

func blankModel(id string) Model {
	return Model{Schema: "ariadne.model/v1", ID: id, Nodes: []Node{}, Focal: map[string]*string{}, Edges: []Edge{},
		Moderations: []Moderation{}, Joints: []Joint{}, Controls: []Control{}, Contrasts: []Contrast{}}
}

func (m *Model) node(id string) *Node {
	for i := range m.Nodes {
		if m.Nodes[i].ID == id {
			return &m.Nodes[i]
		}
	}
	return nil
}

func (m *Model) edge(id string) *Edge {
	for i := range m.Edges {
		if m.Edges[i].ID == id {
			return &m.Edges[i]
		}
	}
	return nil
}

func (m *Model) between(from, to string) *Edge {
	for i := range m.Edges {
		if m.Edges[i].From == from && m.Edges[i].To == to {
			return &m.Edges[i]
		}
	}
	return nil
}

func (m *Model) moderation(id string) *Moderation {
	for i := range m.Moderations {
		if m.Moderations[i].ID == id {
			return &m.Moderations[i]
		}
	}
	return nil
}

// on is the arrow that a moderation is on, or nothing while it waits for one.
func (m *Model) on(w *Moderation) *Edge {
	if w == nil || w.Status != Active || w.Target == nil {
		return nil
	}
	return m.edge(*w.Target)
}

// under is the arrow that all moderations of a joint are on.
func (m *Model) under(j Joint) *Edge {
	if j.Status != Active || len(j.Moderations) == 0 {
		return nil
	}
	return m.on(m.moderation(j.Moderations[0]))
}

// release takes a moderation off its arrow, and remembers which one it was.
func (w *Moderation) release() {
	if w.Target != nil {
		w.Was = w.Target
	}
	w.Status, w.Target = Pending, nil
}

// needs lists some parts with everything that they stand on, down to the
// variables. Whoever asks what a change or a withdrawal reaches asks here. One
// arrow of a control lists the control, and does not follow it to its other
// outcomes. Somebody else may still ask for that.
func (m *Model) needs(ids ...string) []string {
	listed, followed := map[string]bool{}, map[string]bool{}
	for queue := slices.Clone(ids); len(queue) > 0; queue = queue[1:] {
		id := queue[0]
		if followed[id] {
			continue
		}
		listed[id], followed[id] = true, true
		if e := m.edge(id); e != nil {
			queue = append(queue, e.From, e.To)
		}
		if w := m.moderation(id); w != nil {
			if queue = append(queue, w.Moderator); m.on(w) != nil {
				queue = append(queue, *w.Target)
			}
		}
		for _, j := range m.Joints {
			if j.ID == id {
				queue = append(queue, j.Moderations...)
			}
		}
		for _, c := range m.Controls {
			if c.ID == id {
				queue = append(append(queue, c.Node), c.Outcomes...)
			}
			for _, y := range c.Outcomes {
				if controlEdge(c.ID, y) == id {
					listed[c.ID], queue = true, append(queue, c.Node, y)
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(listed))
}

// places says where each part stands, whatever its name: an arrow by what it
// goes from and to, and a moderation by its moderator and the arrow that it is
// on. One that waits, or a joint that broke, is on none, and shares its place
// with no other: it goes by its own name and what it was on. A variable is known
// by its construct, and by its name as well if that matters to the caller.
func (m *Model) places(named bool) map[string]string {
	of := func(parts ...string) string { return fmt.Sprintf("%q", parts) }
	end := func(id string) string {
		n := m.node(id)
		switch {
		case n == nil:
			return of(id)
		case named:
			return of(id, n.Construct.ID)
		}
		return of(n.Construct.ID)
	}
	out := map[string]string{}
	for _, n := range m.Nodes {
		out[n.ID] = of("node", end(n.ID))
	}
	for _, e := range m.Edges {
		out[e.ID] = of("edge", end(e.From), end(e.To))
	}
	for _, w := range m.Moderations {
		if e := m.on(&w); e != nil {
			out[w.ID] = of("moderation", end(w.Moderator), out[e.ID])
		} else {
			w.release()
			out[w.ID] = of("waiting", w.ID, end(w.Moderator), *cmp.Or(w.Was, new("")))
		}
	}
	for _, j := range m.Joints {
		if j.Status != Active {
			out[j.ID] = of("broken", j.ID, of(sortedCopy(j.Moderations)...))
			continue
		}
		all := []string{}
		for _, id := range j.Moderations {
			all = append(all, out[id])
		}
		out[j.ID] = of("joint", of(sortedCopy(all)...))
	}
	return out
}

// ids lists every name in the model, with those that its projection adds.
func (m *Model) ids() (out []string) {
	for _, x := range m.Nodes {
		out = append(out, x.ID)
	}
	for _, x := range m.Edges {
		out = append(out, x.ID)
	}
	for _, x := range m.Moderations {
		out = append(out, x.ID)
	}
	for _, x := range m.Joints {
		out = append(out, x.ID)
	}
	for _, x := range m.Controls {
		out = append(out, x.ID)
		for _, y := range x.Outcomes {
			out = append(out, controlEdge(x.ID, y))
		}
	}
	return out
}

func controlEdge(control, outcome string) string { return "ctl-" + control + "-" + outcome }

// free makes a name that nothing in the model has yet.
func (m *Model) free(name string) string {
	all, out := m.ids(), name
	for n := 2; slices.Contains(all, out); n++ {
		out = fmt.Sprintf("%s-%d", name, n)
	}
	return out
}

// Normalize settles what a change leaves behind: nothing keeps pointing at an
// element that is gone, and nothing becomes active again by itself. It takes any
// model. An operation that takes an edge away also settles its moderations at
// once, by drop, because the name may be used again before this runs.
func Normalize(m *Model) error {
	for i := range m.Moderations {
		if w := &m.Moderations[i]; w.Status == Pending || w.Status == Active && m.on(w) == nil {
			w.release()
		}
	}
	for i := range m.Joints {
		if j := &m.Joints[i]; j.Status == Active && !m.joinable(j.Moderations) {
			j.Status = Invalid
		}
	}
	for i := range m.Controls {
		c := &m.Controls[i]
		c.Outcomes = slices.DeleteFunc(slices.Clone(c.Outcomes), func(y string) bool { return m.node(y) == nil })
		if len(c.Outcomes) == 0 {
			c.Status = Pending
		}
	}
	if m.Focal == nil {
		m.Focal = map[string]*string{}
	}
	for y, x := range m.Focal {
		if m.node(y) == nil {
			delete(m.Focal, y)
		} else if x != nil && m.between(*x, y) == nil {
			m.Focal[y] = nil
		}
	}
	return m.check()
}

func (m *Model) joinable(list []string) bool {
	var target *Edge
	for i, id := range list {
		e := m.on(m.moderation(id))
		if e == nil || slices.Contains(list[:i], id) || i > 0 && e != target {
			return false
		}
		target = e
	}
	return len(list) > 1
}

// check refuses a graph that cannot be drawn. A loop can be drawn.
func (m *Model) check() error {
	seen := map[string]bool{}
	for _, id := range m.ids() {
		if !fs.ID(id) || seen[id] {
			return fmt.Errorf("%w：%s", errTaken, id)
		}
		seen[id] = true
	}
	for i, e := range m.Edges {
		if m.node(e.From) == nil || m.node(e.To) == nil || e.From == e.To {
			return invalid("edge")
		}
		if m.between(e.From, e.To) != &m.Edges[i] {
			return refuse("edge_exists")
		}
		if !one(e.Expected, "+", "-", "0", "?") {
			return invalid("expected")
		}
	}
	for _, w := range m.Moderations {
		if m.node(w.Moderator) == nil {
			return invalid("moderator")
		}
		if !one(w.Status, Active, Pending) {
			return invalid("moderation.status")
		}
		if e := m.on(&w); e != nil && one(w.Moderator, e.From, e.To) {
			return refuse("node_is_endpoint")
		}
	}
	for _, j := range m.Joints {
		if !one(j.Status, Active, Invalid) {
			return invalid("joint.status")
		}
	}
	for _, c := range m.Controls {
		if m.node(c.Node) == nil || slices.Contains(c.Outcomes, c.Node) {
			return invalid("control")
		}
		if !one(c.Status, Active, Pending) {
			return invalid("control.status")
		}
	}
	return nil
}

var errTaken = fmt.Errorf("%w：编号无效或已被使用", refs.ErrInvalid)

// Roles of a variable. It can have several at once.
const (
	Mediator  = "mediator"
	Moderator = "moderator"
	Controls  = "control"
	Plain     = "construct"
)

func Roles(m Model) map[string][]string {
	out := map[string][]string{}
	for _, n := range m.Nodes {
		roles := []string{}
		if slices.ContainsFunc(m.Moderations, func(w Moderation) bool { return w.Status == Active && w.Moderator == n.ID }) {
			roles = append(roles, Moderator)
		}
		if slices.ContainsFunc(m.Edges, func(e Edge) bool { return e.To == n.ID }) && slices.ContainsFunc(m.Edges, func(e Edge) bool { return e.From == n.ID }) {
			roles = append(roles, Mediator)
		}
		if slices.ContainsFunc(m.Controls, func(c Control) bool { return c.Status == Active && c.Node == n.ID }) {
			roles = append(roles, Controls)
		}
		if len(roles) == 0 {
			roles = append(roles, Plain)
		}
		out[n.ID] = roles
	}
	return out
}

// Order is what the times of a model say about its arrows.
type Order struct {
	Cycles   [][]string `json:"cycles"`   // nodes, each loop once
	Reversed []string   `json:"reversed"` // edges whose cause is measured later
	Same     []string   `json:"same_time"`
	Open     []string   `json:"time_missing"`
	Advice   string     `json:"advice,omitempty"`
}

const advice = "存在回路或时间倒置，不能写成方程、实验或重算。请改为跨期变量，或换用能处理该关系的设计"

func (o Order) Executable() bool { return len(o.Cycles)+len(o.Reversed) == 0 }

// Check finds loops and arrows against time. Such a sketch can be kept.
func Check(m Model) Order {
	o := Order{Cycles: [][]string{}, Reversed: []string{}, Same: []string{}, Open: []string{}}
	for _, e := range m.Edges {
		a, b := m.node(e.From).Time, m.node(e.To).Time
		switch {
		case a == nil || b == nil:
			o.Open = append(o.Open, e.ID)
		case *a > *b:
			o.Reversed = append(o.Reversed, e.ID)
		case *a == *b:
			o.Same = append(o.Same, e.ID)
		}
	}
	// One loop for each group of nodes that reach each other.
	seen := map[string]bool{}
	for _, n := range m.Nodes {
		if seen[n.ID] {
			continue
		}
		if loop := m.path(n.ID, n.ID); loop != nil {
			o.Cycles = append(o.Cycles, loop)
			for _, id := range loop {
				seen[id] = true
			}
		}
	}
	if !o.Executable() {
		o.Advice = advice
	}
	return o
}

// path finds the nodes of a shortest directed path of at least one edge.
func (m *Model) path(from, to string) []string {
	came := map[string]string{}
	for queue := []string{from}; len(queue) > 0; queue = queue[1:] {
		for _, e := range m.Edges {
			if _, ok := came[e.To]; e.From != queue[0] || ok {
				continue
			}
			came[e.To] = e.From
			if e.To == to {
				out := []string{to}
				for at := came[to]; at != from; at = came[at] {
					out = append(out, at)
				}
				if from != to {
					out = append(out, from)
				}
				slices.Reverse(out)
				return out
			}
			queue = append(queue, e.To)
		}
	}
	return nil
}

// routes lists every directed path without a repeated node.
func (m *Model) routes(from, to string) [][]string {
	var out [][]string
	var walk func(at []string)
	walk = func(at []string) {
		last := at[len(at)-1]
		if last == to && len(at) > 1 {
			out = append(out, slices.Clone(at))
			return
		}
		for _, e := range m.Edges {
			if e.From == last && !slices.Contains(at, e.To) {
				walk(append(at, e.To))
			}
		}
	}
	walk([]string{from})
	return out
}

// Validate resolves every reference of a model.
func (r *reader) validate(m Model) error {
	for _, n := range m.Nodes {
		if _, err := load[Construct](r, "construct", n.Construct); err != nil {
			return err
		}
		if n.Measure == nil {
			continue
		}
		x, err := load[Measure](r, "measure", *n.Measure)
		if err != nil {
			return err
		}
		if x.Construct.ID != n.Construct.ID {
			return refuse("measure_of_other_construct")
		}
	}
	for _, c := range m.Contrasts {
		if _, err := load[Model](r, "model", c.Ref); err != nil {
			return err
		}
	}
	return nil
}

// admitted checks the new evidence of a model. What was there before may have
// lost its standing since, and is only marked. Evidence is new when it is put
// behind another arrow, also one that took over the name. What is no longer on
// any arrow claims nothing, and keeps what it had.
func (r *reader) admitted(m, old Model) error {
	idle := old
	idle.Moderations, idle.Joints = slices.Clone(old.Moderations), slices.Clone(old.Joints)
	for i := range idle.Moderations {
		idle.Moderations[i].release()
	}
	for i := range idle.Joints {
		idle.Joints[i].Status = Invalid
	}
	was := map[string][]Evidence{}
	for _, x := range []Model{old, idle} {
		at := x.places(true)
		for id, list := range x.evidence() {
			was[at[id]] = append(was[at[id]], list...)
		}
	}
	at, now := m.places(true), m.evidence()
	for _, id := range slices.Sorted(maps.Keys(now)) {
		if err := r.admit(now[id], was[at[id]]); err != nil {
			return err
		}
	}
	return nil
}

// evidence lists what each element rests on.
func (m Model) evidence() map[string][]Evidence {
	out := map[string][]Evidence{}
	for _, x := range m.Edges {
		out[x.ID] = x.Evidence
	}
	for _, x := range m.Moderations {
		out[x.ID] = x.Evidence
	}
	for _, x := range m.Joints {
		out[x.ID] = x.Evidence
	}
	return out
}

type ModelRequest struct {
	RequestID string `json:"request_id"`
	ID        string `json:"id"`
	Nodes     []Node `json:"nodes"`
	Edges     []Edge `json:"edges"`
}

// CreateModel starts a model that has no earlier version. Everything after that
// goes through a preview.
func (s *Store) CreateModel(study refs.Study, by refs.Actor, q ModelRequest) (refs.Object, error) {
	h := library.Head{RequestID: q.RequestID, ID: q.ID}
	return s.put(study, by, h, "model", q, func(r *reader) (any, error) {
		m := blankModel(named(h, "model"))
		m.Nodes = list(q.Nodes)
		for _, e := range q.Edges {
			m.Edges = append(m.Edges, e.filled())
		}
		if err := Normalize(&m); err != nil {
			return nil, err
		}
		if err := r.validate(m); err != nil {
			return nil, err
		}
		return m, r.admitted(m, Model{})
	})
}

func (e Edge) filled() Edge {
	if e.Expected == "" {
		e.Expected = "?"
	}
	e.Evidence = list(e.Evidence)
	return e
}

// label names a variable for people.
func (b book) label(id string) string {
	if x, ok := b[id]; ok && !blank(x.Construct.Name) {
		return strings.TrimSpace(x.Construct.Name)
	}
	return id
}

// book is the dictionary as the nodes of one model refer to it.
type book map[string]entry

type entry struct {
	Node      Node
	Construct Construct
	Measure   *Measure
}

func (r *reader) book(m Model) (book, error) {
	out := book{}
	for _, n := range m.Nodes {
		c, err := load[Construct](r, "construct", n.Construct)
		if err != nil {
			return nil, err
		}
		x := entry{Node: n, Construct: c}
		if n.Measure != nil {
			y, err := load[Measure](r, "measure", *n.Measure)
			if err != nil {
				return nil, err
			}
			x.Measure = &y
		}
		out[n.ID] = x
	}
	return out, nil
}

// gaps lists what an entry still needs before anything can be estimated.
func (x entry) gaps() []string {
	out := []string{}
	if x.Construct.Definition == nil {
		out = append(out, "no_definition")
	}
	if x.Measure == nil {
		out = append(out, "no_measure")
	} else if x.Measure.Column == nil {
		out = append(out, "not_a_column")
	}
	return out
}
