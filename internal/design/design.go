package design

import (
	"cmp"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Level is one value of a factor. Operation says how it is brought about.
type Level struct {
	ID        string `json:"id"`
	Operation string `json:"operation"`
	Element   string `json:"element"`
}

const (
	Manipulated = "manipulated"
	Measured    = "measured"
)

// Factor is a cause under study. Only a manipulated one makes groups. A
// measured one says when it is measured and how it enters the analysis.
type Factor struct {
	Node     string  `json:"node"`
	Kind     string  `json:"kind"`
	Levels   []Level `json:"levels"`
	Occasion string  `json:"occasion,omitempty"`
	Method   string  `json:"method,omitempty"`
}

// Groups are the terms that every group shares unless its cell says otherwise.
// N has no default.
type Groups struct {
	N           *int   `json:"n"`
	PriceMicros int64  `json:"price_micros"`
	FixedMicros int64  `json:"fixed_micros"`
	Exclude     string `json:"exclude"`
	Replace     string `json:"replace"`
}

// Cell is what one group does differently. Levels maps each manipulated factor
// to a level. A removed group stays visible.
type Cell struct {
	Levels      map[string]string `json:"levels"`
	Material    *refs.Ref         `json:"material"`
	N           *int              `json:"n"`
	PriceMicros *int64            `json:"price_micros"`
	Exclude     *string           `json:"exclude"`
	Replace     *string           `json:"replace"`
	Removed     bool              `json:"removed"`
}

// Allocation keeps the units that are assigned apart from those that answer.
type Allocation struct {
	AssignUnit  string `json:"assign_unit"`
	ObserveUnit string `json:"observe_unit"`
	NAssign     *int   `json:"n_assign"`
	NObserve    *int   `json:"n_observe"`
	Nested      bool   `json:"nested"`
}

// Plan is the part of a design that the researcher writes. It has no place for
// a sample size, which only a decision can set.
type Plan struct {
	Draft       *refs.Ref    `json:"draft,omitempty"`
	Target      string       `json:"target"`
	Path        []string     `json:"path"`
	Mechanisms  []refs.Ref   `json:"mechanisms"`
	Controls    []string     `json:"controls"`
	Primary     string       `json:"primary"`
	Material    *refs.Ref    `json:"material"`
	Factors     []Factor     `json:"factors"`
	Groups      Groups       `json:"groups"`
	Cells       []Cell       `json:"cells,omitempty"`
	Allocation  *Allocation  `json:"allocation,omitempty"`
	Predictions []Prediction `json:"predictions"`
	Order       []string     `json:"order"`
}

// Origin leads from a part of a design back to an element of a model.
type Origin struct {
	Model   refs.Ref `json:"model"`
	Kind    string   `json:"kind"`
	Element string   `json:"element"`
}

// Gap is something the design still lacks. The core never fills one in.
type Gap struct {
	Element string `json:"element"`
	Missing string `json:"missing"`
}

type Design struct {
	Schema string `json:"schema"`
	Plan
	Interventions []string            `json:"interventions"`
	Measures      []string            `json:"measures"`
	Origins       map[string][]Origin `json:"origins"`
	Gaps          []Gap               `json:"gaps"`
	Discriminant  string              `json:"discriminant"`
	PlannedN      *int                `json:"planned_n"`
	Decision      *refs.Ref           `json:"decision"`
}

// DesignRequest saves a plan. Preview is the digest of the page that the
// researcher saw, so that nothing else can be saved in its place.
type DesignRequest struct {
	Head
	Plan
	Preview string `json:"preview"`
}

// Elsewhere is the state of evidence that other constructs or questions differ.
const Elsewhere = "elsewhere"

// Propose starts a plan from a drafted experiment. What the draft does not say
// stays open: no expected sign, no number of people, no price.
func (s *Store) Propose(study refs.Study, experiment refs.Ref, mechanisms []refs.Ref) (Plan, error) {
	p := Plan{Draft: &experiment, Mechanisms: mechanisms, Predictions: []Prediction{}, Order: []string{}}
	err := s.Read(study, func(r *Reader) error {
		c, err := r.causal()
		if err != nil {
			return err
		}
		d, err := c.Draft(r.View, experiment)
		if err != nil {
			return err
		}
		p.Path, p.Factors, p.Controls, p.Primary = d.Path, d.Factors, d.Controls, d.Primary
		if len(p.Path) > 0 {
			p.Target = p.Path[len(p.Path)-1]
		}
		for i := range d.Measures {
			q := Prediction{Observation: d.Measures[i].ID, Measure: &d.Measures[i], ReportTerm: d.Measures[i].ID, Direction: "two_sided", Expected: map[string]string{}}
			for _, m := range mechanisms {
				q.Expected[m.ID] = Unspecified
			}
			p.Predictions = append(p.Predictions, q)
		}
		return nil
	})
	return p, err
}

func (p Plan) check() error {
	ids := []string{}
	for _, m := range p.Mechanisms {
		if m.Kind != "model" {
			return refs.ErrKind
		}
		ids = append(ids, m.ID)
	}
	switch {
	case blank(p.Target):
		return invalid("target")
	case !distinct(p.Path), len(p.Path) > 0 && p.Path[len(p.Path)-1] != p.Target:
		return invalid("path")
	case len(ids) == 0 || !distinct(ids):
		return invalid("mechanisms")
	case !distinct(p.Controls):
		return invalid("controls")
	case p.Groups.N != nil && *p.Groups.N <= 0:
		return invalid("groups.n")
	}
	nodes := []string{}
	for _, f := range p.Factors {
		nodes = append(nodes, f.Node)
		levels := []string{}
		for _, l := range f.Levels {
			if l.Element != f.Node {
				return invalid("factors.levels.element")
			}
			levels = append(levels, l.ID)
		}
		if !one(f.Kind, Manipulated, Measured) || len(levels) < 2 || !distinct(levels) {
			return invalid("factors." + f.Node)
		}
	}
	if !distinct(nodes) {
		return invalid("factors")
	}
	if a := p.Allocation; a != nil {
		if blank(a.AssignUnit) || blank(a.ObserveUnit) || a.Nested == alike(a.AssignUnit, a.ObserveUnit) {
			return invalid("allocation")
		}
		if a.NAssign != nil && *a.NAssign <= 0 || a.NObserve != nil && *a.NObserve <= 0 || a.NAssign != nil && a.NObserve != nil &&
			(*a.NObserve < *a.NAssign || !a.Nested && *a.NObserve != *a.NAssign) {
			return invalid("allocation")
		}
	}
	if err := checkPredictions(p.Predictions, ids); err != nil {
		return err
	}
	return checkOrder(p.Order)
}

// assemble checks a plan and adds what the core knows about it. A sample size
// carries over only while the groups stay the same.
func (r *Reader) assemble(p Plan, old *Design) (Design, error) {
	if p.Controls == nil {
		p.Controls = []string{}
	}
	if p.Order == nil {
		p.Order = []string{}
	}
	d := Design{Schema: "ariadne.design/v1", Plan: p, Discriminant: "untested"}
	if err := p.check(); err != nil {
		return d, err
	}
	if _, err := p.Layout(); err != nil {
		return d, err
	}
	materials := []*refs.Ref{p.Material}
	for _, c := range p.Cells {
		materials = append(materials, c.Material)
	}
	for _, m := range materials {
		if m != nil {
			if _, err := r.Material(*m); err != nil {
				return d, err
			}
		}
	}
	models, err := r.models(p.Mechanisms)
	if err != nil {
		return d, err
	}
	seen, err := r.observed(p.Predictions)
	if err != nil {
		return d, err
	}
	if p.Draft != nil {
		draft, err := r.store.Causal.Draft(r.View, *p.Draft)
		if err != nil {
			return d, err
		}
		if e := draft.Discriminant; one(e.State, "pass", "fail") {
			if d.Discriminant = e.State; !e.covers(models, seen) {
				d.Discriminant = Elsewhere
			}
		}
	}
	d.trace(models, seen)
	if old != nil && old.PlannedN != nil {
		before, err := r.assigned(old.Plan)
		if err != nil {
			return d, err
		}
		now, err := r.assigned(p)
		if err != nil {
			return d, err
		}
		if reflect.DeepEqual(before, now) {
			d.PlannedN, d.Decision = old.PlannedN, old.Decision
		}
	}
	return d, nil
}

// assigned is what a sample size was decided for: the groups, what each of them
// is given and reads, the traits that are measured, and the units that are drawn
// and that answer. How a trait enters the analysis is not part of it.
func (r *Reader) assigned(p Plan) (any, error) {
	type level struct{ Factor, Level, Operation string }
	type text struct {
		Text           string
		Carries, Order []string
	}
	l, err := p.Layout()
	if err != nil {
		return nil, err
	}
	groups := []any{}
	for _, g := range l.Kept() {
		row, texts := []level{}, []text{}
		versions, err := r.given(g)
		if err != nil {
			return nil, err
		}
		for _, v := range versions {
			texts = append(texts, text{v.Text, v.Carries, v.Order})
		}
		for _, f := range p.Factors {
			for _, x := range f.Levels {
				if g.Levels[f.Node] == x.ID {
					row = append(row, level{f.Node, x.ID, x.Operation})
				}
			}
		}
		slices.SortFunc(row, func(a, b level) int { return strings.Compare(a.Factor, b.Factor) })
		groups = append(groups, row, texts)
	}
	traits := []level{}
	for _, f := range p.Factors {
		for _, x := range f.Levels {
			if f.Kind == Measured {
				traits = append(traits, level{f.Node, x.ID, x.Operation})
			}
		}
	}
	slices.SortFunc(traits, func(a, b level) int {
		return cmp.Or(strings.Compare(a.Factor, b.Factor), strings.Compare(a.Level, b.Level))
	})
	units := [2]string{}
	if a := p.Allocation; a != nil {
		units = [2]string{a.AssignUnit, a.ObserveUnit}
	}
	return []any{groups, traits, units}, nil
}

// trace finds the element of a model behind each part, and lists what is open.
func (d *Design) trace(models []Model, seen []observed) {
	d.Interventions, d.Measures, d.Origins, d.Gaps = []string{}, []string{}, map[string][]Origin{}, []Gap{}
	lack := func(element, missing string) { d.Gaps = append(d.Gaps, Gap{element, missing}) }
	origin := func(name string) {
		if _, done := d.Origins[name]; done {
			return
		}
		d.Origins[name] = []Origin{}
		for i, m := range models {
			for _, e := range m.Edges {
				if e.From == name || e.To == name {
					d.Origins[name] = append(d.Origins[name], Origin{d.Mechanisms[i], "edge", e.ID})
				}
			}
			for _, x := range m.Moderations {
				if x.Node == name {
					d.Origins[name] = append(d.Origins[name], Origin{d.Mechanisms[i], "moderation", x.ID})
				}
			}
			if slices.Contains(m.Controls, name) {
				d.Origins[name] = append(d.Origins[name], Origin{d.Mechanisms[i], "control", name})
			}
		}
		if len(d.Origins[name]) == 0 {
			lack(name, "origin")
		}
	}
	covered := map[string]bool{}
	for _, f := range d.Factors {
		origin(f.Node)
		covered[f.Node] = true
		if f.Kind == Manipulated {
			d.Interventions = append(d.Interventions, f.Node)
		} else if blank(f.Occasion) || blank(f.Method) {
			lack(f.Node, "occasion_or_method")
		}
		for _, l := range f.Levels {
			if blank(l.Operation) {
				lack(f.Node+"/"+l.ID, "operation")
			}
		}
	}
	for i, x := range seen {
		if name := d.Predictions[i].label(); !slices.Contains(d.Measures, name) {
			d.Measures = append(d.Measures, name)
		}
		if x.construct != "" {
			origin(x.construct)
		}
		covered[x.construct] = covered[x.construct] || x.known()
	}
	for _, c := range d.Controls {
		origin(c)
	}
	needed := slices.Clone(d.Path)
	for _, m := range models {
		needed = append(needed, m.Mediator)
	}
	needed = append(needed, d.Target)
	for i, n := range needed {
		if n != "" && !covered[n] && !slices.Contains(needed[:i], n) {
			lack(n, "measure")
		}
	}
	if blank(d.Primary) {
		lack("primary", "primary")
	}
	if len(d.Order) == 0 {
		lack("order", "order")
	}
}

func (r *Reader) models(list []refs.Ref) ([]Model, error) {
	c, err := r.causal()
	if err != nil {
		return nil, err
	}
	out := []Model{}
	for _, ref := range list {
		m, err := c.Model(r.View, ref)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

// base reads the version that a request builds on. There is none for a new
// design.
func (r *Reader) base(h Head) (*Design, error) {
	if h.ID == "" && h.BaseVersion == 0 {
		return nil, nil
	}
	o, err := r.Latest("design", h.ID)
	if h.BaseVersion == 0 && errors.Is(err, refs.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if o.Ref.Version != h.BaseVersion {
		return nil, &refs.Stale{Latest: o}
	}
	d, err := refs.Read[Design](o)
	return &d, err
}

func (s *Store) SaveDesign(study refs.Study, by refs.Actor, q DesignRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "design", q, func(r *Reader) (any, error) {
		page, err := r.preview(q.Head, q.Plan)
		if err == nil && page.Digest != q.Preview {
			err = refuse("preview_differs")
		}
		return page.Design, err
	})
}

type SampleRequest struct {
	Head
	N          int     `json:"n"`
	Reason     string  `json:"reason"`
	Supersedes *string `json:"supersedes"`
}

// SetSample records how many people the researcher decided to observe.
func (s *Store) SetSample(study refs.Study, by refs.Actor, q SampleRequest) (refs.Object, error) {
	r, err := s.write(study, by, q.RequestID, "sample_n", q, func(r *Reader, tx *refs.Tx) error {
		if q.N <= 0 {
			return invalid("n")
		}
		if blank(q.Reason) {
			return invalid("reason")
		}
		d, err := r.base(q.Head)
		if err != nil {
			return err
		}
		if d == nil {
			return refs.ErrNotFound
		}
		target, err := r.Latest("design", q.ID)
		if err != nil {
			return err
		}
		n, err := json.Marshal(q.N)
		if err != nil {
			return err
		}
		ref, err := tx.Decide(refs.Decision{Kind: "sample_n", Target: target.Ref, Value: n, Reason: q.Reason, Supersedes: q.Supersedes}, nil)
		if err != nil {
			return err
		}
		d.PlannedN, d.Decision = &q.N, &ref
		_, err = tx.Put("design", q.ID, q.BaseVersion, d)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return r.Outputs[0], nil
}

// Page is what a design can and cannot show, computed from its content.
type Page struct {
	Design      Design              `json:"design"`
	Layout      Layout              `json:"layout"`
	Split       map[string][]string `json:"split"`
	Predictions Reading             `json:"predictions"`
	Timing      []Note              `json:"timing"`
	Mentioned   []Mentioned         `json:"mentioned"`
	Simulation  *SimSummary         `json:"simulation"`
	Conditions  []Condition         `json:"conditions"`
	// Digest is set by Preview and stands for everything above.
	Digest string `json:"digest"`
	// SampleDecision is the decision about the size that a new one supersedes,
	// even when it no longer applies to these groups.
	SampleDecision *string `json:"sample_decision"`
}

func (r *Reader) page(d Design, before *Design) (Page, error) {
	p := Page{Design: d, Timing: Timing(d.Order), Split: map[string][]string{}, Mentioned: []Mentioned{}, Conditions: []Condition{}}
	var err error
	if p.Layout, err = r.layout(d.Plan); err != nil {
		return p, err
	}
	if before != nil {
		old, err := before.Layout()
		if err != nil {
			return p, err
		}
		p.Split = Split(old, p.Layout)
	}
	if p.Predictions, err = r.Predictions(d); err != nil {
		return p, err
	}
	if d.Draft == nil {
		return p, nil
	}
	c, err := r.causal()
	if err != nil {
		return p, err
	}
	draft, err := c.Draft(r.View, *d.Draft)
	if err == nil && draft.Mentioned != nil {
		p.Mentioned = draft.Mentioned
	}
	return p, err
}

// Preview shows what a plan would be before anything is written.
func (s *Store) Preview(study refs.Study, h Head, plan Plan) (Page, error) {
	var out Page
	err := s.Read(study, func(r *Reader) (err error) {
		out, err = r.preview(h, plan)
		return err
	})
	return out, err
}

func (r *Reader) preview(h Head, plan Plan) (Page, error) {
	old, err := r.base(h)
	if err != nil {
		return Page{}, err
	}
	d, err := r.assemble(plan, old)
	if err != nil {
		return Page{}, err
	}
	p, err := r.page(d, old)
	if err == nil {
		p.Digest, err = refs.Digest([]any{h.ID, h.BaseVersion, p})
	}
	return p, err
}

// Page reads a stored design. The result of a simulation is shown beside it.
func (s *Store) Page(design refs.Ref, result *refs.Ref) (Page, error) {
	var out Page
	err := s.Read(design.Study, func(r *Reader) error {
		d, err := r.Design(design)
		if err != nil {
			return err
		}
		var before *Design
		if design.Version > 1 {
			o, err := r.Version("design", design.ID, design.Version-1)
			if err != nil {
				return err
			}
			old, err := refs.Read[Design](o)
			if err != nil {
				return err
			}
			before = &old
		}
		if out, err = r.page(d, before); err != nil {
			return err
		}
		last, err := r.Standing("sample_n", design, nil)
		if last != nil {
			out.SampleDecision = &last.Ref.ID
		}
		return err
	})
	if err != nil || result == nil {
		return out, err
	}
	sim, err := s.simulation(design, *result)
	if err != nil {
		return out, err
	}
	out.Simulation, out.Conditions = &sim, conditions(sim.Cells)
	return out, nil
}

// simulation reads a result that belongs to an analysis of the design.
func (s *Store) simulation(design, result refs.Ref) (SimSummary, error) {
	if s.Simulated == nil {
		return SimSummary{}, ErrNotWired
	}
	sim, err := s.Simulated.Get(result)
	if err != nil {
		return sim, err
	}
	return sim, s.Read(design.Study, func(r *Reader) error {
		a, err := r.Analysis(sim.Analysis)
		if err == nil && (a.Design == nil || *a.Design != design) {
			err = refuse("simulation_of_another_design")
		}
		return err
	})
}
