package causal

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Project draws a model as a theory map, with the names of the measured columns.
func project(m Model, b book, name func(node string) string) lineage.Theory {
	out := lineage.Theory{Nodes: []lineage.TheoryNode{}, Edges: []lineage.TheoryEdge{}}
	kinds := []string{Moderator, Mediator, Controls, Plain}
	names := map[string]string{Moderator: "调节", Mediator: "中介", Controls: "控制"}
	roles := Roles(m)
	for _, n := range m.Nodes {
		mine := slices.Clone(roles[n.ID])
		slices.SortFunc(mine, func(x, y string) int { return slices.Index(kinds, x) - slices.Index(kinds, y) })
		label := b.label(n.ID)
		if len(mine) > 1 {
			also := []string{}
			for _, role := range mine[1:] {
				also = append(also, names[role])
			}
			label += "（兼：" + strings.Join(also, "、") + "）"
		}
		out.Nodes = append(out.Nodes, lineage.TheoryNode{ID: n.ID, Label: label, Kind: mine[0]})
	}
	for _, e := range m.Edges {
		kind := "effect"
		if slices.Contains(roles[e.From], Mediator) || slices.Contains(roles[e.To], Mediator) {
			kind = "mediation"
		}
		out.Edges = append(out.Edges, lineage.TheoryEdge{ID: e.ID, From: e.From, To: e.To, Kind: kind, Term: name(e.From)})
	}
	for _, w := range m.Moderations {
		on := m.on(&w)
		if on == nil {
			continue
		}
		term := ""
		if a, b := name(on.From), name(w.Moderator); a != "" && b != "" {
			term = a + ":" + b
		}
		out.Edges = append(out.Edges, lineage.TheoryEdge{ID: w.ID, From: w.Moderator, To: on.ID, Kind: "moderation", Term: term})
	}
	for _, c := range m.Controls {
		if c.Status != Active {
			continue
		}
		for _, y := range c.Outcomes {
			out.Edges = append(out.Edges, lineage.TheoryEdge{ID: controlEdge(c.ID, y), From: c.Node, To: y, Kind: "control", Term: name(c.Node)})
		}
	}
	slices.SortFunc(out.Nodes, func(x, y lineage.TheoryNode) int { return strings.Compare(x.ID, y.ID) })
	slices.SortFunc(out.Edges, func(x, y lineage.TheoryEdge) int { return strings.Compare(x.ID, y.ID) })
	return out
}

func (b book) theory(m Model, run *Run) lineage.Theory {
	return project(m, b, func(node string) string {
		f := b.factor(node)
		if f.column == nil {
			return ""
		}
		if run != nil {
			f = run.named(f)
		}
		return f.Name
	})
}

// incoming describes how the variables of one equation are connected, by the
// kind and the ends of each arrow. A moderation has the arrow that it is on, by
// where that starts: the product alone does not tell which of the two moderates.
// Names of elements and labels do not count. Whether an arrow is also a step of
// a mediation depends on other equations, so that does not count either.
func incoming(t lineage.Theory, outcome string) []string {
	out, paths := []string{}, map[string]string{}
	name := func(e lineage.TheoryEdge) string {
		if e.Term == "" {
			return "?" + e.From
		}
		return canonical(e.Term)
	}
	for _, e := range t.Edges {
		if e.To == outcome && one(e.Kind, "effect", "mediation") {
			paths[e.ID] = name(e)
			out = append(out, "path "+name(e))
		} else if e.To == outcome && e.Kind == "control" {
			out = append(out, "control "+name(e))
		}
	}
	for _, e := range t.Edges {
		if on, ok := paths[e.To]; ok && e.Kind == "moderation" {
			out = append(out, "moderation "+name(e)+" on "+on)
		}
	}
	slices.Sort(out)
	return out
}

// sources names the variable that each node of a declared theory stands for. The
// terms say it: the one of an arrow is its source, and that of a moderation is
// the product with the source of its arrow. A node with two names has none, and
// neither have two nodes with one name.
func sources(t lineage.Theory) map[string]string {
	term := map[string]string{}
	for _, e := range t.Edges {
		term[e.ID] = canonical(e.Term)
	}
	names := map[string][]string{}
	for _, n := range t.Nodes {
		names[n.ID] = nil
	}
	for _, e := range t.Edges {
		if e.Term == "" {
			continue
		}
		parts := strings.Split(canonical(e.Term), ":")
		if i := slices.Index(parts, term[e.To]); e.Kind == "moderation" && i >= 0 {
			parts = slices.Delete(parts, i, i+1)
		}
		if name := strings.Join(parts, ":"); !slices.Contains(names[e.From], name) {
			names[e.From] = append(names[e.From], name)
		}
	}
	out := map[string]string{}
	for id, list := range names {
		if len(list) != 1 || strings.Contains(list[0], ":") {
			continue
		}
		clash := false
		for other, more := range names {
			clash = clash || other != id && (other == list[0] || slices.Contains(more, list[0]))
		}
		if !clash {
			out[id] = list[0]
		}
	}
	return out
}

// verified says whether every arrow of an equation in a declared theory comes
// from the variable that its term names.
func verified(t lineage.Theory, outcome string) bool {
	from, paths := sources(t), map[string]bool{}
	for _, e := range t.Edges {
		paths[e.ID] = e.To == outcome
	}
	return !slices.ContainsFunc(t.Edges, func(e lineage.TheoryEdge) bool {
		return (e.To == outcome || paths[e.To]) && (e.Term == "" || from[e.From] == "")
	})
}

// about keeps the outcome that a run estimated, where the theory shows which of
// several it is.
func about(t lineage.Theory, all []string, outcome string) []string {
	from := sources(t)
	is := func(y string) bool { return from[y] == outcome || from[y] == "" && y == outcome }
	return slices.DeleteFunc(all, func(y string) bool {
		return !is(y) && (from[y] != "" || slices.ContainsFunc(t.Nodes, func(n lineage.TheoryNode) bool { return is(n.ID) }))
	})
}

// estimated lists the outcomes whose equation a run may have estimated. Only the
// run says it, by its outcome and by the arrow that it binds to its estimate,
// and never the model that it is compared with. Where these two disagree, both
// remain.
func (r *Run) estimated() []string {
	out := explained(r.Theory, r.Target, nil)
	if r.Estimate != nil {
		out = about(r.Theory, out, r.Estimate.Settings.Outcome)
	}
	d := r.Lineage.Declaration
	if d == nil || len(out) == 0 {
		return out
	}
	bound := []string{}
	for _, b := range d.Binds {
		if b.Relation == "estimated_by" {
			bound = append(bound, b.Theory)
		}
	}
	if len(bound) == 0 {
		return out
	}
	named := explained(r.Theory, r.Target, bound)
	if both := slices.DeleteFunc(slices.Clone(out), func(y string) bool { return !slices.Contains(named, y) }); len(both) > 0 {
		return both
	}
	return append(out, named...)
}

// explained finds what the reported coefficient of a run explains, by all arrows
// that have its term or by some of them.
func explained(t lineage.Theory, target string, some []string) (out []string) {
	to := map[string]string{}
	for _, e := range t.Edges {
		to[e.ID] = e.To
	}
	for _, e := range t.Edges {
		if canonical(e.Term) != target || some != nil && !slices.Contains(some, e.ID) {
			continue
		}
		y := e.To
		if e.Kind == "moderation" {
			y = to[y]
		}
		if y != "" && !slices.Contains(out, y) {
			out = append(out, y)
		}
	}
	return out
}

// Unspecified is the answer where nothing says what it should be.
const Unspecified = "unspecified"

// States of a comparison between an equation and a run.
const (
	Match        = "match"
	Partial      = "partial"
	Mismatch     = "mismatch"
	Unverifiable = "unverifiable"
)

type Compared struct {
	Term    string    `json:"term"`
	Factor  string    `json:"factor"`
	Column  string    `json:"column"`
	SHA256  string    `json:"file_sha256"`
	Measure *refs.Ref `json:"measure"`
	Same    string    `json:"same"` // yes, no or unknown
}

type Matching struct {
	State     string `json:"state"`
	Structure string `json:"structure"` // same, different or unknown
	Theory    string `json:"theory"`    // declared, or bound
	Terms     struct {
		Missing []string `json:"missing"`
		Extra   []string `json:"extra"`
	} `json:"terms"`
	OutcomeSame string `json:"outcome_same"`
	// FixedEffectsSame is yes or no for a run that was asked for with some, and
	// otherwise unspecified, because a model does not prescribe any.
	FixedEffectsSame string     `json:"fixed_effects_same"`
	Measures         []Compared `json:"measures"`
	Mapping          Mapping    `json:"mapping"`
}

// same compares a measured variable with the one of that name in the run.
func (r *Run) same(f Factor) string {
	if f.column == nil {
		return No
	}
	c := *f.column
	c.Source = *f.Source
	return r.reads(f.Name, &c)
}

// match compares one equation with a run. Without a binding the run speaks for
// the theory that it declares.
func (r *reader) match(m Model, equation string, run *Run) (Matching, error) {
	out := Matching{Structure: Unknown, Theory: "declared", FixedEffectsSame: Unspecified, Measures: []Compared{}}
	b, err := r.book(m)
	if err != nil {
		return out, err
	}
	all := equations(m, b)
	i := slices.IndexFunc(all, func(e Equation) bool { return e.Outcome.Node == equation })
	if i < 0 {
		return out, invalid("equation")
	}
	if !Check(m).Executable() {
		return out, refuse(NotExecutable)
	}
	if out.Mapping, err = run.mapping(all[i]); err != nil {
		return out, err
	}
	theory, outcomes := run.Theory, run.estimated()
	if run.Derived != nil {
		x, state, err := r.binding(run)
		if err != nil {
			return out, err
		}
		if state != "" {
			out.State = state
			return out, nil
		}
		if x != nil {
			theory, outcomes, out.Theory = x.Projection, []string{x.Equation}, "bound"
			out.Mapping.FixedEffects, out.FixedEffectsSame = list(x.Mapping.FixedEffects), Unknown
		}
	}
	if len(outcomes) > 0 {
		theirs := incoming(theory, outcomes[0])
		switch {
		case slices.ContainsFunc(outcomes, func(y string) bool { return !slices.Equal(incoming(theory, y), theirs) }):
			// Nobody knows which of them it was.
		case !slices.Equal(theirs, incoming(b.theory(m, run), equation)):
			out.Structure = "different"
		case out.Theory == "bound" || verified(theory, outcomes[0]):
			// The core itself wrote the sources of a bound theory.
			out.Structure = "same"
		}
	}

	want, report := out.Mapping.names(), []string{}
	out.OutcomeSame = run.same(out.Mapping.Outcome)
	if run.Estimate != nil {
		report = canonicals(run.Estimate.Formula.Terms)
		if out.FixedEffectsSame != Unspecified {
			out.FixedEffectsSame = No
			if slices.Equal(sortedCopy(run.Estimate.Formula.FixedEffects), sortedCopy(out.Mapping.FixedEffects)) {
				out.FixedEffectsSame = Yes
			}
		}
		if out.OutcomeSame == Yes && out.Mapping.Outcome.Name != run.Estimate.Formula.Outcome {
			out.OutcomeSame = No
		}
	}
	out.Terms.Missing, out.Terms.Extra = without(want, report), without(report, want)
	worst := out.OutcomeSame
	for _, t := range out.Mapping.Terms {
		if run.Estimate != nil && !slices.Contains(report, t.Term) {
			continue
		}
		for _, f := range t.Factors {
			c := Compared{Term: t.Term, Factor: f.Name, Measure: f.Measure, Same: run.same(f)}
			if f.column != nil {
				c.Column, c.SHA256 = f.column.Column, f.column.SHA256
			}
			out.Measures = append(out.Measures, c)
			if c.Same == No || worst == Yes {
				worst = c.Same
			}
		}
	}
	switch {
	case worst == No, out.Structure == "different":
		out.State = Mismatch
	case run.Estimate == nil, worst == Unknown, out.Structure == Unknown:
		out.State = Unverifiable
	case len(out.Terms.Missing)+len(out.Terms.Extra) > 0, out.FixedEffectsSame == No:
		out.State = Partial
	default:
		out.State = Match
	}
	return out, nil
}

func sortedCopy(x []string) []string { return slices.Sorted(slices.Values(x)) }

// binding finds what a derived run was proposed for, in whichever model.
func (r *reader) binding(run *Run) (*bound, string, error) {
	ids, err := r.IDs("model")
	if err != nil {
		return nil, "", err
	}
	for _, id := range ids {
		raw, state, err := r.Binding(id, run.Derived.Proposal, run.Derived.Request)
		if isMissing(err) {
			continue
		}
		if err != nil || state != "" {
			return nil, state, err
		}
		var x bound
		if fs.Decode(raw, &x) != nil {
			return nil, "", refs.ErrDamaged
		}
		if x.Proposal != nil && *x.Proposal == run.Derived.Proposal {
			return &x, "", nil
		}
	}
	return nil, "", nil
}

// Match compares one equation of a model with a run.
func (s *Store) Match(study refs.Study, model refs.Ref, equation string, run refs.Ref) (out Matching, err error) {
	err = s.read(study, func(r *reader) error {
		m, err := load[Model](r, "model", model)
		if err != nil {
			return err
		}
		x, err := r.run(run)
		if err == nil {
			out, err = r.match(m, equation, x)
		}
		return err
	})
	return out, err
}

// Link records that a hypothesis or a run belongs to parts of a model version.
type Link struct {
	Seq      int        `json:"seq"`
	Kind     string     `json:"kind"` // hypothesis or run
	Model    refs.Ref   `json:"model"`
	Elements []string   `json:"elements"`
	Ref      refs.Ref   `json:"ref"`
	Equation string     `json:"equation"`
	Match    *Matching  `json:"match"`
	By       refs.Actor `json:"by"`
	At       time.Time  `json:"at"`
}

type LinkRequest struct {
	RequestID   string   `json:"request_id"`
	Model       string   `json:"model"`
	BaseVersion int      `json:"base_version"`
	Kind        string   `json:"kind"`
	Elements    []string `json:"elements"`
	Ref         refs.Ref `json:"ref"`
	Equation    string   `json:"equation"`
}

// AddLink registers a hypothesis or a run. The core compares a run itself, and
// refuses one that estimates something else.
func (s *Store) AddLink(study refs.Study, by refs.Actor, q LinkRequest) (Link, error) {
	done, err := s.write(study, by, q.RequestID, "link", q, func(r *reader, tx *refs.Tx) error {
		at, err := r.history(q.Model, q.BaseVersion)
		if err != nil {
			return err
		}
		x := Link{Kind: q.Kind, Model: at.Ref, Elements: list(q.Elements), Ref: q.Ref, Equation: q.Equation, By: tx.By(), At: tx.At()}
		if !one(q.Kind, "hypothesis", "run") || q.Ref.Kind != q.Kind {
			return invalid("kind")
		}
		all := at.Model.ids()
		if len(q.Elements) == 0 || slices.ContainsFunc(q.Elements, func(id string) bool { return !slices.Contains(all, id) }) {
			return invalid("elements")
		}
		if q.Kind == "hypothesis" {
			if _, err = r.Resolve(q.Ref); err != nil {
				return err
			}
		} else {
			run, err := r.run(q.Ref)
			if err != nil {
				return err
			}
			got, err := r.match(at.Model, q.Equation, run)
			if err != nil {
				return err
			}
			if one(got.State, Mismatch, refs.BindingPending) {
				return refuse(got.State)
			}
			x.Match = &got
		}
		_, err = tx.Append("link", q.Model, func(seq int) any { x.Seq = seq; return x })
		return err
	})
	if err != nil {
		return Link{}, err
	}
	return refs.Read[Link](done.Outputs[0])
}

func (r *reader) links(model string) ([]Link, error) {
	lines, err := r.Lines("link", model)
	if err != nil && !isMissing(err) {
		return nil, err
	}
	out := []Link{}
	for _, line := range lines {
		var x Link
		if fs.Decode(line, &x) != nil {
			return nil, refs.ErrDamaged
		}
		out = append(out, x)
	}
	return out, nil
}

// Linked is a link as it stands today. An outdated one belongs to an earlier
// version, and what it is about has changed since.
type Linked struct {
	Link
	Outdated bool `json:"outdated"`
}

func (s *Store) Links(study refs.Study, model string) (out []Linked, err error) {
	out = []Linked{}
	err = s.read(study, func(r *reader) error {
		all, err := r.links(model)
		if err != nil {
			return err
		}
		o, err := r.Latest("model", model)
		if err != nil {
			return err
		}
		now, err := refs.Read[Model](o)
		if err != nil {
			return err
		}
		for _, x := range all {
			old, err := load[Model](r, "model", x.Model)
			if err != nil {
				return err
			}
			hit, err := r.affected(old, now)
			if err != nil {
				return err
			}
			out = append(out, Linked{x, hit(x.Elements, x.Equation)})
		}
		return nil
	})
	return out, err
}

// affected tells whether some elements or an equation of a model are changed in
// the next one. An element is, when the equation that it belongs to is, or
// anything that it stands on. A variable can change where no equation shows it.
func (r *reader) affected(old, now Model) (func(elements []string, equation string) bool, error) {
	a, err := r.book(old)
	if err != nil {
		return nil, err
	}
	b, err := r.book(now)
	if err != nil {
		return nil, err
	}
	hit, moved := map[string]bool{}, map[string]bool{}
	for _, c := range diff(old, now) {
		hit[c.Element.ID] = true
		// Another treatment leaves the variable of that name as it was.
		if c.Element.Kind != "focal" {
			moved[c.Element.ID] = true
		}
	}
	next := map[string]string{}
	for _, e := range equations(now, b) {
		next[e.Outcome.Node] = fs.Digest(e)
	}
	changed := map[string]bool{}
	for _, e := range equations(old, a) {
		if next[e.Outcome.Node] != fs.Digest(e) {
			changed[e.Outcome.Node] = true
			for _, id := range e.elements() {
				hit[id] = true
			}
		} else if slices.ContainsFunc(e.factors(), func(f Factor) bool { return moved[f.Node] }) {
			changed[e.Outcome.Node] = true
		}
	}
	return func(elements []string, equation string) bool {
		return changed[equation] || slices.ContainsFunc(elements, func(id string) bool { return hit[id] }) ||
			slices.ContainsFunc(old.needs(elements...), func(id string) bool { return moved[id] })
	}, nil
}

// Places where an element of a bound theory can fail to lead anywhere.
const (
	NotEstimated = "not_estimated"
	NotInBound   = "not_in_bound_theory"
)

type Located struct {
	State    string            `json:"state"` // located, or why not
	Reason   string            `json:"reason,omitempty"`
	Term     string            `json:"term,omitempty"`
	Location *lineage.Location `json:"location"`
}

// LocateBound follows an element of the theory that a derived run was made for
// to its coefficient, and then on to another map of the run.
func (s *Store) LocateBound(study refs.Study, run refs.Ref, element, to string) (out Located, err error) {
	err = s.bound(study, run, func(x *Run, b *bound, state string) (err error) {
		if out.State = state; b != nil {
			out, err = x.locate(b, element, to)
		}
		return err
	})
	return out, err
}

// BoundTheory draws the model that a derived run was made for. While that is not
// known yet there is a state instead.
func (s *Store) BoundTheory(study refs.Study, run refs.Ref) (out *lineage.Theory, state string, err error) {
	err = s.bound(study, run, func(_ *Run, b *bound, pending string) error {
		if state = pending; b != nil {
			out = &b.Projection
		}
		return nil
	})
	return out, state, err
}

// bound finds what a run was proposed for. The state says why nothing is found
// yet. A run that nobody proposed for a model is not found.
func (s *Store) bound(study refs.Study, run refs.Ref, fn func(x *Run, b *bound, state string) error) error {
	return s.read(study, func(r *reader) error {
		x, err := r.run(run)
		if err != nil {
			return err
		}
		if x.Derived == nil {
			return refs.ErrNotFound
		}
		b, state, err := r.binding(x)
		if err != nil {
			return err
		}
		if b == nil && state == "" {
			return refs.ErrNotFound
		}
		return fn(x, b, state)
	})
}

func (r *Run) locate(b *bound, element, to string) (Located, error) {
	term := ""
	for _, t := range b.Mapping.Terms {
		// A control is one element with an arrow to each outcome.
		if slices.ContainsFunc(t.Elements, func(id string) bool { return id == element || controlEdge(id, b.Equation) == element }) {
			term = t.Term
			break
		}
	}
	in := func(t lineage.Theory) bool {
		return slices.ContainsFunc(t.Edges, func(e lineage.TheoryEdge) bool { return e.ID == element }) || slices.ContainsFunc(t.Nodes, func(n lineage.TheoryNode) bool { return n.ID == element })
	}
	if term == "" && !in(b.Projection) {
		if in(r.Theory) {
			return Located{State: NotInBound, Reason: "原声明有这一项，但这次运行依据的模型没有"}, nil
		}
		return Located{}, refs.ErrNotFound
	}
	if term == "" || r.Estimate == nil || !slices.Contains(canonicals(r.Estimate.Formula.Terms), term) {
		return Located{State: NotEstimated, Reason: "这次运行没有估计这一项"}, nil
	}
	d := r.Lineage.Declaration
	if d == nil {
		return Located{}, lineage.ErrIneligible
	}
	written := d.Coefficient.Term
	if canonical(written) != term {
		return Located{State: NotEstimated, Reason: "这次运行只报告 " + written + " 的系数", Term: term}, nil
	}
	c := lineage.Context{Study: d.Study.ID, Branch: d.Branch.ID, Run: r.Ref.ID, Map: "tree", Object: lineage.Object{Kind: "coefficient", ID: written}, Anchor: &lineage.Anchor{Term: written}, Sample: []string{}}
	l, err := r.Lineage.Locate(c, to, nil)
	if errors.Is(err, lineage.ErrNotFound) {
		return Located{State: NotEstimated, Term: term}, nil
	}
	return Located{State: "located", Term: term, Location: l}, err
}
