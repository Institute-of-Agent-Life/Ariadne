package causal

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Factor is one variable of a term.
type Factor struct {
	Node    string    `json:"node"`
	Measure *refs.Ref `json:"measure"`
	Name    string    `json:"name"`
	Source  *Source   `json:"source"`

	column *ColumnAt
}

// Kinds of a term.
const (
	Main        = "main"
	Interaction = "interaction"
	JointTerm   = "joint"
	ControlTerm = "control"
)

// Term is one item of an equation. Elements are the parts of the model that it
// stands for. A blocked term cannot be produced yet.
type Term struct {
	Term     string   `json:"term"`
	Kind     string   `json:"kind"`
	Elements []string `json:"elements"`
	Factors  []Factor `json:"factors"`
	Blocked  []string `json:"blocked"`
}

// Equation explains one variable by everything that points at it.
type Equation struct {
	Outcome Factor `json:"outcome"`
	Terms   []Term `json:"terms"`
	// Blocked are the reasons that concern the outcome or the whole graph.
	Blocked   []string   `json:"blocked"`
	Estimable *Estimable `json:"estimable,omitempty"`
}

func (e Equation) names() []string {
	out := []string{}
	for _, t := range e.Terms {
		out = append(out, t.Term)
	}
	slices.Sort(out)
	return out
}

func (e Equation) elements() []string {
	out := []string{e.Outcome.Node}
	for _, t := range e.Terms {
		for _, id := range t.Elements {
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}

// factors lists every variable once, the outcome first.
func (e Equation) factors() []Factor {
	out := []Factor{e.Outcome}
	for _, t := range e.Terms {
		for _, f := range t.Factors {
			if !slices.ContainsFunc(out, func(x Factor) bool { return x.Node == f.Node }) {
				out = append(out, f)
			}
		}
	}
	return out
}

func (e Equation) blocked() []string {
	out := slices.Clone(e.Blocked)
	for _, t := range e.Terms {
		out = append(out, t.Blocked...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (b book) factor(id string) Factor {
	x := b[id]
	f := Factor{Node: id, Measure: x.Node.Measure, Name: id}
	if x.Measure != nil && x.Measure.Column != nil {
		c := x.Measure.Column
		f.Name, f.Source, f.column = c.Name, &c.Source, c
	}
	return f
}

// Equations writes one equation for every variable that an arrow points at.
func equations(m Model, b book) []Equation {
	out, order := []Equation{}, Check(m)
	graph := []string{}
	if len(order.Cycles) > 0 {
		graph = append(graph, "cycle")
	}
	if len(order.Reversed) > 0 {
		graph = append(graph, "time_reversed")
	}
	nodes := slices.Clone(m.Nodes)
	slices.SortFunc(nodes, func(x, y Node) int { return strings.Compare(x.ID, y.ID) })
	for _, y := range nodes {
		q := builder{book: b, at: map[string]int{}}
		for _, e := range m.Edges {
			if e.To == y.ID {
				q.edge(m, e)
			}
		}
		if len(q.terms) == 0 {
			continue
		}
		for _, c := range m.Controls {
			if c.Status == Active && slices.Contains(c.Outcomes, y.ID) {
				q.add(ControlTerm, c.ID, c.Node)
			}
		}
		slices.SortFunc(q.terms, func(a, b Term) int {
			return cmp.Or(cmp.Compare(len(a.Factors), len(b.Factors)), strings.Compare(a.Term, b.Term))
		})
		out = append(out, Equation{Outcome: b.factor(y.ID), Terms: q.terms, Blocked: append(slices.Clone(graph), b[y.ID].gaps()...)})
	}
	return out
}

type builder struct {
	book  book
	terms []Term
	at    map[string]int
}

// add writes a product of variables. The same product for another reason, such
// as a moderator that also has an arrow of its own, stays one term.
func (q *builder) add(kind, element string, nodes ...string) {
	slices.Sort(nodes)
	key := strings.Join(nodes, " ")
	if i, ok := q.at[key]; ok {
		if !slices.Contains(q.terms[i].Elements, element) {
			q.terms[i].Elements = append(q.terms[i].Elements, element)
		}
		return
	}
	t := Term{Kind: kind, Elements: []string{element}, Blocked: []string{}}
	names := []string{}
	for _, id := range nodes {
		f := q.book.factor(id)
		t.Factors, names = append(t.Factors, f), append(names, f.Name)
		t.Blocked = append(t.Blocked, q.book[id].gaps()...)
	}
	slices.Sort(t.Blocked)
	t.Blocked = slices.Compact(t.Blocked)
	t.Term = canonical(strings.Join(names, ":"))
	q.at[key] = len(q.terms)
	q.terms = append(q.terms, t)
}

// together lists every set of at least two moderators of a joint. Each is in the
// equation, alone and with the source.
func (m *Model) together(j Joint) [][]string {
	out := [][]string{}
	for set := 1; set < 1<<len(j.Moderations); set++ {
		nodes := []string{}
		for i, id := range j.Moderations {
			if set&(1<<i) != 0 {
				nodes = append(nodes, m.moderation(id).Moderator)
			}
		}
		if len(nodes) > 1 {
			out = append(out, nodes)
		}
	}
	return out
}

func (q *builder) edge(m Model, e Edge) {
	q.add(Main, e.ID, e.From)
	if a, b := q.book[e.From].Node.Time, q.book[e.To].Node.Time; a != nil && b != nil && *a > *b {
		t := &q.terms[q.at[e.From]]
		t.Blocked = append(t.Blocked, "time_reversed")
	}
	for _, w := range m.Moderations {
		if on := m.on(&w); on != nil && on.ID == e.ID {
			q.add(Main, w.Moderator, w.Moderator)
			q.add(Interaction, w.ID, e.From, w.Moderator)
		}
	}
	for _, j := range m.Joints {
		if on := m.under(j); on == nil || on.ID != e.ID {
			continue
		}
		for _, nodes := range m.together(j) {
			q.add(JointTerm, j.ID, append(slices.Clone(nodes), e.From)...)
			q.add(JointTerm, j.ID, nodes...)
		}
	}
}

// Path is the effect that runs through mediators, in the symbols of its
// equations. A moderated step depends on the value of its moderators.
type Path struct {
	Nodes       []string `json:"nodes"`
	Edges       []string `json:"edges"`
	Product     string   `json:"product"`
	Conditional bool     `json:"conditional"`
}

func paths(m Model, b book) []Path {
	out := []Path{}
	if len(Check(m).Cycles) > 0 {
		return out
	}
	ends := func(id string) (in, on bool) {
		for _, e := range m.Edges {
			in, on = in || e.To == id, on || e.From == id
		}
		return in, on
	}
	for _, x := range m.Nodes {
		for _, y := range m.Nodes {
			if in, on := ends(x.ID); in || !on {
				continue
			}
			if in, on := ends(y.ID); !in || on {
				continue
			}
			for _, route := range m.routes(x.ID, y.ID) {
				if len(route) > 2 {
					out = append(out, m.effect(route, b))
				}
			}
		}
	}
	return out
}

func (m *Model) effect(route []string, b book) Path {
	p := Path{Nodes: route}
	steps := []string{}
	for i, from := range route[:len(route)-1] {
		e := m.between(from, route[i+1])
		p.Edges = append(p.Edges, e.ID)
		in := b.factor(e.To).Name
		sum := []string{"β[" + b.factor(from).Name + "→" + in + "]"}
		for _, w := range m.Moderations {
			if m.on(&w) == e {
				by := b.factor(w.Moderator).Name
				sum = append(sum, "β["+canonical(b.factor(from).Name+":"+by)+"→"+in+"]·"+by)
			}
		}
		for _, j := range m.Joints {
			if m.under(j) != e {
				continue
			}
			for _, nodes := range m.together(j) {
				names := []string{}
				for _, id := range nodes {
					names = append(names, b.factor(id).Name)
				}
				slices.Sort(names) // two joints may share a set, which counts once
				step := "β[" + canonical(strings.Join(append([]string{b.factor(from).Name}, names...), ":")) + "→" + in + "]·" + strings.Join(names, "·")
				if !slices.Contains(sum, step) {
					sum = append(sum, step)
				}
			}
		}
		step := strings.Join(sum, " + ")
		if len(sum) > 1 {
			p.Conditional, step = true, "("+step+")"
		}
		steps = append(steps, step)
	}
	p.Product = strings.Join(steps, " × ")
	return p
}

// Estimable says whether the data of one run can tell the terms of an equation
// apart. Unknown is never a yes. The units, the fixed effects and the answer
// are those of that run, and never say anything about another.
type Estimable struct {
	State        string    `json:"state"`
	Reasons      []string  `json:"reasons"`
	Dependent    []string  `json:"dependent"` // terms that are combinations of each other
	N            *int      `json:"n"`         // null when the sample is not known
	FixedEffects []string  `json:"fixed_effects"`
	Run          *refs.Ref `json:"run"`

	run  *Run
	keys []string
}

// holding lists the runs that have every column of some equations, each in the
// version that the equation asks for.
func holding(runs []*Run, list ...*Equation) (out []*Run) {
	for _, x := range runs {
		if !slices.ContainsFunc(list, func(e *Equation) bool {
			return e != nil && slices.ContainsFunc(e.factors(), func(f Factor) bool { return !x.holds(f.column) })
		}) {
			out = append(out, x)
		}
	}
	return out
}

// estimable judges an equation on the first of the runs that gives an answer.
// Within limits the units, for the common sample of several equations.
func estimable(e Equation, runs []*Run, within []string) (Estimable, error) {
	if reasons := e.blocked(); len(reasons) > 0 {
		return Estimable{State: No, Reasons: reasons, Dependent: []string{}, FixedEffects: []string{}}, nil
	}
	out := Estimable{State: Unknown, Reasons: []string{"no_common_run"}, Dependent: []string{}, FixedEffects: []string{}}
	for _, run := range holding(runs, &e) {
		x, err := run.estimable(e, within)
		if err != nil || x.State != Unknown {
			return x, err
		}
		if out.Run == nil {
			out = x
		}
	}
	return out, nil
}

func (r *Run) estimable(e Equation, within []string) (Estimable, error) {
	out := Estimable{State: Unknown, Reasons: []string{}, Dependent: []string{}, FixedEffects: []string{}, Run: &r.Ref, run: r}
	s, err := r.sample(&e)
	if err != nil {
		return out, err
	}
	if r.Estimate == nil || !s.known {
		out.Reasons = append(out.Reasons, "sample_unknown")
		return out, nil
	}
	out.FixedEffects = list(r.Estimate.Settings.FixedEffects)
	allowed := set(within)
	for _, k := range s.keys {
		if within == nil || allowed[k] {
			out.keys = append(out.keys, k)
		}
	}
	out.N = new(len(out.keys))
	if len(out.keys) == 0 {
		out.State, out.Reasons = No, append(out.Reasons, "no_units")
		return out, nil
	}
	columns, noise, reason, err := r.design(e, out.keys)
	if err != nil {
		return out, err
	}
	if reason != "" {
		out.Reasons = append(out.Reasons, reason)
		return out, nil
	}
	// The script reads the cells as float64 too. Columns that are the same after
	// that are the same to the run, whatever other digits their cells have.
	bad := dependent(columns, tolerance)
	if len(bad) > 0 {
		out.State, out.Reasons = No, append(out.Reasons, "collinear")
	} else if bad = dependent(columns, max(noise, tolerance)); len(bad) > 0 {
		// What tells these apart may be nothing but the rounding of the cells.
		out.Reasons = append(out.Reasons, "rounding")
	} else {
		out.State = Yes
	}
	for _, i := range bad {
		out.Dependent = append(out.Dependent, e.Terms[i].Term)
	}
	return out, nil
}

// design gives one column of length one for each term, without the intercept and
// the fixed effects of the run, or the reason why some value is not known. A
// product comes with all that it is made of, so its factors may be centred.
func (r *Run) design(e Equation, keys []string) (out [][]float64, worst float64, reason string, err error) {
	type column struct {
		x     []float64
		noise float64
	}
	values := map[string]column{}
	for _, f := range e.factors()[1:] {
		all, err := r.values(f.column)
		if err != nil {
			return nil, 0, "", err
		}
		x := []float64{}
		for _, k := range keys {
			v, ok := number(all[k])
			if !ok {
				return nil, 0, "values_unknown", nil
			}
			x = append(x, v)
		}
		x, noise := centered(x)
		values[f.Node] = column{x, noise}
	}
	groups := []grouping{}
	for _, name := range r.Estimate.Settings.FixedEffects {
		all, err := r.groups(name)
		if err != nil {
			return nil, 0, "", err
		}
		names := []string{}
		for _, k := range keys {
			names = append(names, all[k])
		}
		if slices.Contains(names, "") {
			return nil, 0, "fixed_effects_unknown", nil
		}
		groups = append(groups, grouped(names))
	}
	if len(groups) == 0 {
		groups = append(groups, grouped(make([]string, len(keys))))
	}
	for _, t := range e.Terms {
		x, noise := slices.Repeat([]float64{1}, len(keys)), 0.0
		for _, f := range t.Factors {
			v := values[f.Node]
			if v.x == nil {
				v.x = make([]float64, len(keys))
			}
			for i := range x {
				x[i] *= v.x[i]
			}
			noise += v.noise
		}
		size := norm(x)
		if !demean(x, groups) {
			return nil, 0, "not_converged", nil
		}
		if left := norm(x); left <= tolerance*size {
			clear(x)
		} else {
			scale(x, 1/left)
			worst = max(worst, (noise+1e-12*size)/left)
		}
		out = append(out, x)
	}
	return out, worst, "", nil
}
