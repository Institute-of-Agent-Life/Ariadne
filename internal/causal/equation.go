package causal

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strconv"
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
		if w.Status == Active && *w.Target == e.ID {
			q.add(Main, w.Moderator, w.Moderator)
			q.add(Interaction, w.ID, e.From, w.Moderator)
		}
	}
	for _, j := range m.Joints {
		if j.Status != Active || *m.moderation(j.Moderations[0]).Target != e.ID {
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
			if w.Status == Active && *w.Target == e.ID {
				by := b.factor(w.Moderator).Name
				sum = append(sum, "β["+canonical(b.factor(from).Name+":"+by)+"→"+in+"]·"+by)
			}
		}
		for _, j := range m.Joints {
			if j.Status != Active || *m.moderation(j.Moderations[0]).Target != e.ID {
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
// apart. Unknown is never a yes.
type Estimable struct {
	State     string    `json:"state"`
	Reasons   []string  `json:"reasons"`
	Dependent []string  `json:"dependent"` // terms that are combinations of each other
	N         int       `json:"n"`
	Run       *refs.Ref `json:"run"`

	keys []string
}

// estimable judges an equation on the first of the runs that has all of its
// columns. Within limits the units, for the common sample of several equations.
func (r *reader) estimable(e Equation, runs []*Run, within []string) (Estimable, error) {
	out := Estimable{State: No, Reasons: e.blocked(), Dependent: []string{}}
	if len(out.Reasons) > 0 {
		return out, nil
	}
	out.State = Unknown
	run := common(e, runs)
	if run == nil {
		out.Reasons = append(out.Reasons, "no_common_run")
		return out, nil
	}
	out.Run = &run.Ref
	s, err := run.sample(&e)
	if err != nil {
		return out, err
	}
	if run.Estimate == nil || !s.known {
		out.Reasons = append(out.Reasons, "sample_unknown")
		return out, nil
	}
	allowed := set(within)
	for _, k := range s.keys {
		if within == nil || allowed[k] {
			out.keys = append(out.keys, k)
		}
	}
	out.N = len(out.keys)
	columns, err := run.design(e, out.keys)
	if err != nil {
		return out, err
	}
	if columns == nil {
		out.Reasons = append(out.Reasons, "values_unknown")
		return out, nil
	}
	if bad := dependent(columns); len(bad) > 0 {
		out.State, out.Reasons = No, append(out.Reasons, "collinear")
		for _, i := range bad {
			out.Dependent = append(out.Dependent, e.Terms[i].Term)
		}
		return out, nil
	}
	out.State = Yes
	return out, nil
}

// common finds a run that has every column of an equation.
func common(e Equation, runs []*Run) *Run {
	for _, x := range runs {
		if !slices.ContainsFunc(e.factors(), func(f Factor) bool { return !x.holds(f.column) }) {
			return x
		}
	}
	return nil
}

// design gives one column for each term, without the intercept and the fixed
// effects of the run. It gives nothing if some value is not known.
func (r *Run) design(e Equation, keys []string) ([][]float64, error) {
	values := map[string][]float64{}
	for _, f := range e.factors()[1:] {
		all, err := r.values(f.column)
		if err != nil || all == nil {
			return nil, err
		}
		for _, k := range keys {
			x, err := strconv.ParseFloat(all[k], 64)
			if err != nil {
				return nil, nil
			}
			values[f.Node] = append(values[f.Node], x)
		}
	}
	groups := [][]int{make([]int, len(keys))}
	for _, name := range r.Estimate.Settings.FixedEffects {
		all, err := r.groups(name)
		if err != nil || all == nil {
			return nil, err
		}
		seen, group := map[string]int{}, []int{}
		for _, k := range keys {
			if _, ok := seen[all[k]]; !ok {
				seen[all[k]] = len(seen)
			}
			group = append(group, seen[all[k]])
		}
		groups = append(groups, group)
	}
	out := [][]float64{}
	for _, t := range e.Terms {
		column := slices.Repeat([]float64{1}, len(keys))
		for _, f := range t.Factors {
			for i, x := range values[f.Node] {
				column[i] *= x
			}
		}
		out = append(out, demean(column, groups))
	}
	return out, nil
}

const tolerance = 1e-10

// demean takes the means of every grouping out by turns, and gives a column of
// length one. A column that the groups explain becomes zero.
func demean(x []float64, groups [][]int) []float64 {
	size := norm(x)
	for range 10000 {
		moved := 0.0
		for _, g := range groups {
			sum, n := map[int]float64{}, map[int]float64{}
			for i, k := range g {
				sum[k], n[k] = sum[k]+x[i], n[k]+1
			}
			for i, k := range g {
				x[i] -= sum[k] / n[k]
			}
			for _, k := range slices.Sorted(maps.Keys(sum)) {
				moved = max(moved, math.Abs(sum[k]/n[k]))
			}
		}
		if len(groups) < 3 || moved <= 1e-14*size {
			break
		}
	}
	left := norm(x)
	for i := range x {
		if left <= tolerance*size {
			x[i] = 0
		} else {
			x[i] /= left
		}
	}
	return x
}

// dependent runs a QR decomposition with column pivoting on columns of length
// one. It names the columns of one linear dependency, or none at full rank.
func dependent(columns [][]float64) []int {
	left := []int{}
	work := [][]float64{}
	for i, c := range columns {
		left, work = append(left, i), append(work, slices.Clone(c))
	}
	var chosen []int
	var basis [][]float64
	for len(left) > 0 {
		at := 0
		for i := range left {
			if norm(work[left[i]]) > norm(work[left[at]]) {
				at = i
			}
		}
		j := left[at]
		size := norm(work[j])
		if size <= tolerance {
			return partners(columns, chosen, basis, j)
		}
		q := work[j]
		for i := range q {
			q[i] /= size
		}
		chosen, basis, left = append(chosen, j), append(basis, q), slices.Delete(left, at, at+1)
		for _, k := range left {
			c := dot(q, work[k])
			for i := range q {
				work[k][i] -= c * q[i]
			}
		}
	}
	return nil
}

// partners solves for the combination of the chosen columns that gives column j.
func partners(columns [][]float64, chosen []int, basis [][]float64, j int) []int {
	out, rest := []int{j}, slices.Clone(columns[j])
	for i := len(chosen) - 1; i >= 0; i-- {
		c := dot(basis[i], rest) / dot(basis[i], columns[chosen[i]])
		if math.Abs(c) <= 1e-8 {
			continue
		}
		out = append(out, chosen[i])
		for k := range rest {
			rest[k] -= c * columns[chosen[i]][k]
		}
	}
	slices.Sort(out)
	return out
}
