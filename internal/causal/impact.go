package causal

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Reading is everything that follows from one version of a model.
type Reading struct {
	Model     Model               `json:"model"`
	Roles     map[string][]string `json:"roles"`
	Order     Order               `json:"order"`
	Equations []Equation          `json:"equations"`
	Paths     []Path              `json:"paths"`
	Theory    lineage.Theory      `json:"theory"`
	// Checks are what an element still lacks, or has lost.
	Checks   []Finding  `json:"checks"`
	Pairs    []Pair     `json:"pairs"`
	Retime   []string   `json:"retime"`
	Estimand []Estimand `json:"estimand"`
	Cells    []Cells    `json:"cells"`
}

// Pair compares the measures of two mediators.
type Pair struct {
	Nodes [2]string `json:"nodes"`
	Independence
}

// Estimand warns that a control may change what the equation estimates. It does
// not say that taking the paths away would identify anything.
type Estimand struct {
	Control string     `json:"control"`
	Outcome string     `json:"outcome"`
	Focal   *string    `json:"focal"`
	State   string     `json:"state"` // clear, changes, time_missing or no_focal
	Paths   [][]string `json:"paths"`
	Text    string     `json:"text"`
}

// Cells counts the units for each combination of the moderators of a joint.
type Cells struct {
	Joint    string    `json:"joint"`
	Run      *refs.Ref `json:"run"`
	Cells    int       `json:"cells"`
	Smallest *int      `json:"smallest"`
}

func (r *reader) reading(m Model, runs []*Run) (Reading, error) {
	b, err := r.book(m)
	if err != nil {
		return Reading{}, err
	}
	out := Reading{Model: m, Roles: Roles(m), Order: Check(m), Paths: paths(m, b), Theory: b.theory(m, nil), Retime: retime(m),
		Checks: []Finding{}, Pairs: []Pair{}, Estimand: []Estimand{}, Cells: []Cells{}}
	if out.Equations, err = estimated(m, b, runs, nil); err != nil {
		return out, err
	}
	for _, n := range m.Nodes {
		for _, gap := range b[n.ID].gaps() {
			out.Checks = append(out.Checks, Finding{Element: n.ID, Code: gap})
		}
	}
	for _, id := range out.Order.Reversed {
		out.Checks = append(out.Checks, Finding{id, "hypothesis_only", "测量早于它所依赖的事件，这条关系只能作为假设"})
	}
	for _, id := range out.Order.Same {
		out.Checks = append(out.Checks, Finding{id, "same_time", "同时测量，方向待证"})
	}
	for _, id := range out.Order.Open {
		out.Checks = append(out.Checks, Finding{id, "time_missing", "时点待补"})
	}
	if err = r.weighEvidence(m, &out); err != nil {
		return out, err
	}
	for i, x := range m.Nodes {
		for _, y := range m.Nodes[i+1:] {
			if !slices.Contains(out.Roles[x.ID], Mediator) || !slices.Contains(out.Roles[y.ID], Mediator) {
				continue
			}
			p, err := r.pair(b, x.ID, y.ID)
			if err != nil {
				return out, err
			}
			out.Pairs = append(out.Pairs, Pair{[2]string{x.ID, y.ID}, p})
		}
	}
	for _, c := range m.Controls {
		if c.Status != Active {
			continue
		}
		for _, y := range c.Outcomes {
			out.Estimand = append(out.Estimand, m.estimand(c, y, m.focal(y, out.Equations, runs)))
		}
	}
	for _, j := range m.Joints {
		if j.Status == Active {
			x, err := r.cells(m, b, j, out.Equations)
			if err != nil {
				return out, err
			}
			out.Cells = append(out.Cells, x)
		}
	}
	return out, nil
}

// weighEvidence shows which arrows rest on something that no longer holds, or
// on a mere association.
func (r *reader) weighEvidence(m Model, out *Reading) error {
	all := m.evidence()
	for _, id := range slices.Sorted(maps.Keys(all)) {
		for _, e := range all[id] {
			c, err := r.library().Claim(e.Claim)
			if err != nil {
				return err
			}
			v, err := r.library().Admissible(e.Claim, e.Use, e.Parts)
			if err != nil {
				return err
			}
			if !v.OK {
				out.Checks = append(out.Checks, Finding{id, "evidence_lost", strings.Join(v.Reasons, ",")})
			}
			if c.Direction() == "unverified" {
				out.Checks = append(out.Checks, Finding{id, "direction_unverified", "依据只报告相关，因果方向待检验"})
			}
		}
	}
	return nil
}

// focal is the variable whose effect an equation is about: the one that the
// researcher named, or the source of what a run of this equation was made to
// report.
func (m *Model) focal(outcome string, all []Equation, runs []*Run) *string {
	if x := m.Focal[outcome]; x != nil {
		return x
	}
	e := find(all, outcome)
	if e == nil {
		return nil
	}
	for _, r := range runs {
		if !r.explains(*e) {
			continue
		}
		t := r.reported(*e)
		if t == nil || slices.ContainsFunc(t.Factors, func(f Factor) bool { return r.same(r.named(f)) != Yes }) {
			continue
		}
		from := []string{}
		for _, id := range t.Elements {
			at := m.edge(id)
			if w := m.moderation(id); w != nil {
				at = m.on(w)
			}
			if at != nil && at.To == outcome && !slices.Contains(from, at.From) {
				from = append(from, at.From)
			}
		}
		// Where two variables moderate each other, the product is about either.
		if len(from) == 1 {
			return &from[0]
		}
	}
	return nil
}

func (m *Model) estimand(c Control, outcome string, focal *string) Estimand {
	out := Estimand{Control: c.ID, Outcome: outcome, Focal: focal, State: "clear", Paths: [][]string{}}
	if focal == nil {
		out.State, out.Text = "no_focal", "未指定处理变量，无法判定"
		return out
	}
	if *focal != c.Node {
		for _, route := range m.routes(*focal, c.Node) {
			out.Paths = append(out.Paths, append(route, outcome))
		}
	}
	x, z := m.node(*focal).Time, m.node(c.Node).Time
	switch {
	case len(out.Paths) > 0 || x != nil && z != nil && *z > *x:
		out.State, out.Text = "changes", "加入后可能改变估计目标"
	case x == nil || z == nil:
		out.State, out.Text = "time_missing", "时点待补"
	}
	return out
}

// cells counts within the sample of the equation that the joint belongs to.
func (r *reader) cells(m Model, b book, j Joint, all []Equation) (Cells, error) {
	out := Cells{Joint: j.ID}
	target := m.under(j)
	x := find(all, target.To).Estimable
	if x.N == nil {
		return out, nil
	}
	nodes := []string{target.From}
	for _, id := range j.Moderations {
		nodes = append(nodes, m.moderation(id).Moderator)
	}
	n, crossed := map[string]int{}, 1
	cell := map[string]string{}
	for _, id := range nodes {
		values, err := x.run.values(b.factor(id).column)
		if err != nil {
			return out, err
		}
		levels := map[string]bool{}
		for _, k := range x.keys {
			levels[values[k]] = true
			cell[k] += strconv.Quote(values[k])
		}
		crossed *= len(levels)
	}
	for _, k := range x.keys {
		n[cell[k]]++
	}
	smallest := len(x.keys)
	for _, count := range n {
		smallest = min(smallest, count)
	}
	if len(n) < crossed {
		smallest = 0
	}
	out.Run, out.Cells, out.Smallest = x.Run, crossed, &smallest
	return out, nil
}

// Effect is one model that a change would make, compared with the base.
type Effect struct {
	Reading
	Changes []Change       `json:"changes"`
	Terms   []TermChange   `json:"terms"`
	Sample  []SampleChange `json:"sample"`
	Reruns  []Rerun        `json:"reruns"`
}

// TermChange is how one equation differs from before.
type TermChange struct {
	Outcome string   `json:"outcome"`
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
}

type Affected struct {
	Hypotheses  []refs.Ref `json:"hypotheses"`
	Runs        []refs.Ref `json:"runs"`
	Scripts     []refs.Ref `json:"scripts"`
	Experiments []refs.Ref `json:"experiments"`
	Manuscripts []refs.Ref `json:"manuscripts"`
}

// Basis is the state of something that a model rests on. It is part of what the
// researcher confirms.
type Basis struct {
	Ref   refs.Ref `json:"ref"`
	State string   `json:"state"`
}

// Preview shows a change before it is made. SHA256 covers all of it except the
// expected cost.
type Preview struct {
	Base     refs.Ref `json:"base"`
	Op       Op       `json:"op"`
	Before   Reading  `json:"before"`
	After    []Effect `json:"after"`
	Fork     *Fork    `json:"fork"`
	Affected Affected `json:"affected"`
	// Refused are the reasons why the new evidence may not be used, or no longer.
	// Such a change can be looked at, and cannot be made.
	Refused []string          `json:"refused"`
	Basis   []Basis           `json:"basis"`
	Reviews int               `json:"reviews"`
	Links   int               `json:"links"`
	Usage   map[string]*Usage `json:"usage"` // by run, null when unknown
	SHA256  string            `json:"preview_sha256"`
}

// PreviewStale says that something changed since the preview was shown.
type PreviewStale struct{ Now Preview }

func (*PreviewStale) Error() string {
	return "预览之后模型、依据或引用已有变化，请重新核对"
}
func (*PreviewStale) Is(target error) bool { return target == refs.ErrConflict }

// runsFor lists the runs that can speak for a model: the linked ones, the last
// first, and those that its variables were measured in.
func (r *reader) runsFor(models []string, words ...book) (runs []*Run, states []Basis, err error) {
	order := []refs.Ref{}
	add := func(ref refs.Ref) {
		if !slices.Contains(order, ref) {
			order = append(order, ref)
		}
	}
	for _, id := range models {
		all, err := r.links(id)
		if err != nil {
			return nil, nil, err
		}
		slices.Reverse(all)
		for _, x := range all {
			if x.Kind == "run" {
				add(x.Ref)
			}
		}
	}
	measured := []refs.Ref{}
	for _, b := range words {
		for _, x := range b {
			if x.Measure != nil && x.Measure.Column != nil {
				measured = append(measured, x.Measure.Column.Run)
			}
		}
	}
	slices.SortFunc(measured, func(a, b refs.Ref) int { return strings.Compare(a.ID, b.ID) })
	for _, ref := range measured {
		add(ref)
	}
	for _, ref := range order {
		x, err := r.run(ref)
		if err != nil {
			// A run in quarantine takes its options away, and nothing else.
			states = append(states, Basis{ref, "unavailable"})
			continue
		}
		runs, states = append(runs, x), append(states, Basis{ref, "trusted"})
	}
	return runs, states, nil
}

// admissible gives the refusal of a change that rests on what may not be used.
func (p Preview) admissible() error {
	if len(p.Refused) > 0 {
		return refuse(p.Refused...)
	}
	return nil
}

// impact is the one calculation behind every change of a model, whoever
// proposed it. It writes nothing. The outputs are what a confirmation stores, if
// the preview is admissible.
func (r *reader) impact(at At, op Op, origin library.Origin) (Preview, []refs.Output, error) {
	p := Preview{Base: at.Ref, Op: op, Refused: []string{}}
	models, changes, err := Apply(at, op)
	if err != nil {
		return p, nil, err
	}
	outputs := []refs.Output{}
	for i := range models {
		models[i].Origin = origin
		if err = r.validate(models[i]); err != nil {
			return p, nil, err
		}
		var no *library.Refused
		if err = r.admitted(models[i], at.Model); errors.As(err, &no) {
			// The branches of a fork share what they rest on.
			p.Refused = append(p.Refused, without(no.Reasons, p.Refused)...)
		} else if err != nil {
			return p, nil, err
		}
		content, err := encode(models[i])
		if err != nil {
			return p, nil, err
		}
		o := refs.Output{Kind: "model", ID: models[i].ID, Content: content}
		if o.ID == at.Ref.ID {
			o.BaseVersion = at.Ref.Version
		}
		outputs = append(outputs, o)
	}
	if len(models) > 1 {
		f, err := newFork(at, op, models, outputs)
		if err != nil {
			return p, nil, err
		}
		f.Origin = origin
		content, err := encode(f)
		if err != nil {
			return p, nil, err
		}
		p.Fork, outputs = &f, append(outputs, refs.Output{Kind: "fork", ID: models[0].Fork, Content: content})
	}

	words := []book{}
	for _, m := range append([]Model{at.Model}, models...) {
		b, err := r.book(m)
		if err != nil {
			return p, nil, err
		}
		words = append(words, b)
	}
	runs, states, err := r.runsFor([]string{at.Ref.ID}, words...)
	if err != nil {
		return p, nil, err
	}
	if p.Before, err = r.reading(at.Model, runs); err != nil {
		return p, nil, err
	}
	for i, m := range models {
		e := Effect{Changes: changes[i], Reruns: []Rerun{}}
		if e.Reading, err = r.reading(m, runs); err != nil {
			return p, nil, err
		}
		if e.Terms, e.Sample, err = compareEquations(p.Before.Equations, e.Equations, runs); err != nil {
			return p, nil, err
		}
		for _, run := range runs {
			x, err := run.rerun(e.Equations, e.Order)
			if err != nil {
				return p, nil, err
			}
			e.Reruns = append(e.Reruns, x)
		}
		p.After = append(p.After, e)
	}
	if err = r.reach(&p, at, models); err != nil {
		return p, nil, err
	}
	if err = r.basis(&p, append([]Model{at.Model}, models...)); err != nil {
		return p, nil, err
	}
	p.Basis = append(p.Basis, states...)
	if p.SHA256, err = refs.Digest(p); err != nil {
		return p, nil, err
	}
	return p, outputs, r.usage(&p)
}

func find(all []Equation, outcome string) *Equation {
	for i := range all {
		if all[i].Outcome.Node == outcome {
			return &all[i]
		}
	}
	return nil
}

func compareEquations(old, now []Equation, runs []*Run) ([]TermChange, []SampleChange, error) {
	terms, samples, outcomes := []TermChange{}, []SampleChange{}, []string{}
	for _, e := range slices.Concat(old, now) {
		if !slices.Contains(outcomes, e.Outcome.Node) {
			outcomes = append(outcomes, e.Outcome.Node)
		}
	}
	slices.Sort(outcomes)
	for _, y := range outcomes {
		a, b := find(old, y), find(now, y)
		was, is := []string{}, []string{}
		if a != nil {
			was = a.names()
		}
		if b != nil {
			is = b.names()
		}
		if c := (TermChange{y, without(is, was), without(was, is)}); len(c.Added)+len(c.Removed) > 0 {
			terms = append(terms, c)
		}
		s, err := changedSample(a, b, runs)
		if err != nil {
			return nil, nil, err
		}
		s.Outcome = y
		samples = append(samples, s)
	}
	return terms, samples, nil
}

// reach finds what refers to the changed parts of the base.
func (r *reader) reach(p *Preview, at At, models []Model) error {
	p.Affected = Affected{[]refs.Ref{}, []refs.Ref{}, []refs.Ref{}, []refs.Ref{}, []refs.Ref{}}
	tests := []func([]string, string) bool{}
	for _, m := range models {
		f, err := r.affected(at.Model, m)
		if err != nil {
			return err
		}
		tests = append(tests, f)
	}
	hit := func(elements []string, equation string) bool {
		return slices.ContainsFunc(tests, func(f func([]string, string) bool) bool { return f(elements, equation) })
	}
	add := func(to *[]refs.Ref, list ...refs.Ref) {
		for _, x := range list {
			if !slices.Contains(*to, x) {
				*to = append(*to, x)
			}
		}
	}
	all, err := r.links(at.Ref.ID)
	if err != nil {
		return err
	}
	p.Links = len(all)
	for _, x := range all {
		switch {
		case !hit(x.Elements, x.Equation):
		case x.Kind == "hypothesis":
			add(&p.Affected.Hypotheses, x.Ref)
		default:
			add(&p.Affected.Runs, x.Ref)
			if run, err := r.run(x.Ref); err == nil {
				add(&p.Affected.Scripts, run.Scripts...)
			}
		}
	}
	ids, err := r.IDs("experiment")
	if err != nil {
		return err
	}
	for _, id := range ids {
		o, err := r.Latest("experiment", id)
		if err != nil {
			return err
		}
		x, err := refs.Read[Experiment](o)
		if err != nil {
			return err
		}
		if x.Model.ID == at.Ref.ID && hit(x.elements(), "") {
			add(&p.Affected.Experiments, o.Ref)
		}
	}
	return nil
}

// elements lists the parts of its model that a draft refers to.
func (x Experiment) elements() []string {
	out := slices.Clone(x.Edges)
	for _, f := range x.Factors {
		out = append(out, f.Node)
		for _, l := range f.Levels {
			out = append(out, l.Element)
		}
	}
	for _, c := range x.Contrasts {
		out = append(out, c.Elements...)
	}
	return out
}

// basis reads the state of all literature behind the models.
func (r *reader) basis(p *Preview, models []Model) error {
	all := []refs.Ref{}
	add := func(list ...refs.Ref) {
		for _, x := range list {
			if !slices.Contains(all, x) {
				all = append(all, x)
			}
		}
	}
	for _, m := range models {
		rests, err := m.rests(r)
		if err != nil {
			return err
		}
		for _, list := range rests {
			add(list...)
		}
	}
	l := r.library()
	for i := 0; i < len(all); i++ {
		switch all[i].Kind {
		case "claim":
			c, err := l.Claim(all[i])
			if err != nil {
				return err
			}
			for _, x := range c.Passages {
				add(x.Ref)
			}
		case "passage":
			x, err := l.Passage(all[i])
			if err != nil {
				return err
			}
			add(x.Source)
		}
	}
	states, err := l.States(r.Study, all)
	if err != nil {
		return err
	}
	p.Basis = []Basis{}
	for ref, state := range states {
		p.Basis = append(p.Basis, Basis{ref, state})
	}
	slices.SortFunc(p.Basis, func(a, b Basis) int { return strings.Compare(refText(a.Ref), refText(b.Ref)) })
	lines, err := l.Reviews()
	p.Reviews = len(lines)
	return err
}

func refText(r refs.Ref) string {
	b, _ := json.Marshal(r)
	return string(b)
}

func (r *reader) usage(p *Preview) error {
	p.Usage = map[string]*Usage{}
	for _, e := range p.After {
		for _, x := range e.Reruns {
			if x.State != Ready || p.Usage[x.Run.ID] != nil {
				continue
			}
			p.Usage[x.Run.ID] = nil
			if r.store.Usage != nil {
				u, err := r.store.Usage(x.Run)
				if err != nil {
					return err
				}
				p.Usage[x.Run.ID] = u
			}
		}
	}
	return nil
}

type PreviewRequest struct {
	BaseVersion int `json:"base_version"`
	Op          Op  `json:"op"`
}

// Preview shows what a change would do. It writes nothing.
func (s *Store) Preview(study refs.Study, id string, q PreviewRequest) (p Preview, err error) {
	err = s.read(study, func(r *reader) error {
		at, err := r.history(id, q.BaseVersion)
		if err == nil {
			p, _, err = r.impact(at, q.Op, library.Origin{})
		}
		if err == nil {
			err = p.admissible()
		}
		return err
	})
	return p, err
}

// Read shows a version of a model as it reads today.
func (s *Store) Read(study refs.Study, model refs.Ref) (out Reading, err error) {
	err = s.read(study, func(r *reader) error {
		m, err := load[Model](r, "model", model)
		if err != nil {
			return err
		}
		b, err := r.book(m)
		if err != nil {
			return err
		}
		runs, _, err := r.runsFor([]string{m.ID}, b)
		if err == nil {
			out, err = r.reading(m, runs)
		}
		return err
	})
	return out, err
}

type ChangeRequest struct {
	RequestID   string   `json:"request_id"`
	BaseVersion int      `json:"base_version"`
	Op          Op       `json:"op"`
	SHA256      string   `json:"preview_sha256"`
	Rerun       []string `json:"rerun"` // options of the preview
	Reason      string   `json:"reason"`
}

type changing struct {
	Model string `json:"model"`
	ChangeRequest
}

// Changed gives what came of a change that was asked for before.
func (s *Store) Changed(study refs.Study, by refs.Actor, id string, q ChangeRequest) (refs.Result, bool, error) {
	return s.Journal.Answered(request(study, by, q.RequestID, "change", changing{id, q}))
}

// Change makes a change that the researcher saw in a preview. What it touches is
// worked out again under the locks, and has to be the same. The chosen runs are
// proposed after the models are stored.
func (s *Store) Change(study refs.Study, by refs.Actor, id string, q ChangeRequest) (refs.Result, error) {
	return s.write(study, by, q.RequestID, "change", changing{id, q}, func(r *reader, tx *refs.Tx) error {
		at, err := r.history(id, q.BaseVersion)
		if err != nil {
			return err
		}
		p, outputs, err := r.impact(at, q.Op, library.Origin{})
		if err != nil {
			return err
		}
		if p.SHA256 != q.SHA256 {
			return &PreviewStale{p}
		}
		if err = p.admissible(); err != nil {
			return err
		}
		stored := []refs.Object{}
		for _, o := range outputs {
			x, err := tx.Add(o)
			if err != nil {
				return err
			}
			stored = append(stored, x)
		}
		for i, e := range p.After {
			if err = r.decideFocal(tx, at.Model, e.Model, stored[i].Ref, q.Reason); err != nil {
				return err
			}
		}
		if len(slices.Compact(sortedCopy(q.Rerun))) != len(q.Rerun) {
			return invalid("rerun")
		}
		for _, option := range q.Rerun {
			if err = r.request(tx, p, stored, option, q); err != nil {
				return err
			}
		}
		return nil
	})
}

// decideFocal records every treatment that was named, or that went with its
// arrow.
func (r *reader) decideFocal(tx *refs.Tx, old, now Model, ref refs.Ref, reason string) error {
	named := func(m Model, y string) string {
		if x := m.Focal[y]; x != nil {
			return *x
		}
		return ""
	}
	outcomes := slices.AppendSeq(slices.Collect(maps.Keys(old.Focal)), maps.Keys(now.Focal))
	slices.Sort(outcomes)
	for _, y := range slices.Compact(outcomes) {
		x := named(now, y)
		if x == named(old, y) {
			continue
		}
		value := map[string]string{"outcome": y, "node": x}
		if x == "" {
			// A branch of a fork has no decision of its own to take back.
			is := func(raw json.RawMessage) bool { return member(raw, "outcome") == y }
			if standing, err := r.Standing("focal", ref, is); err != nil {
				return err
			} else if standing == nil {
				continue
			}
		}
		if _, err := r.decide(tx, refs.Decision{Kind: "focal", Target: ref, Reason: reason}, value, "outcome"); err != nil {
			return err
		}
	}
	return nil
}

// request plans the proposal of one option. Branches of a fork can share it, and
// then it is bound to the first.
func (r *reader) request(tx *refs.Tx, p Preview, stored []refs.Object, option string, q ChangeRequest) error {
	for i, e := range p.After {
		for _, x := range e.Reruns {
			for _, o := range x.Options {
				if o.ID != option {
					continue
				}
				b, err := r.book(e.Model)
				if err != nil {
					return err
				}
				run, err := r.run(x.Run)
				if err != nil {
					return err
				}
				reason := q.Reason
				if blank(reason) {
					reason = "模型改动后重算"
				}
				a, err := r.store.proposal(reason, stored[i], x, o, b.theory(e.Model, run))
				if err != nil {
					return err
				}
				return tx.Propose(a)
			}
		}
	}
	return invalid("rerun")
}
