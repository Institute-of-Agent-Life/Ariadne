package causal

import (
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Fork keeps the rival orders of two mediators together. None of them is ever
// merged or dropped because the others fit as well.
type Fork struct {
	Schema    string    `json:"schema"`
	Base      *refs.Ref `json:"base"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	Mediators []string  `json:"mediators"`
	Branches  []Branch  `json:"branches"`
	library.Origin
}

type Branch struct {
	ID            string         `json:"id"`
	Model         refs.Ref       `json:"model"`
	OrderBasis    string         `json:"order_basis"`
	OrderEvidence *OrderEvidence `json:"order_evidence"`
	Retime        []string       `json:"retime"`
	Predictions   []string       `json:"predictions"`
	Limits        string         `json:"limits"`
}

type OrderEvidence struct {
	Passage refs.Ref   `json:"passage"`
	Verdict string     `json:"verdict"`
	By      refs.Actor `json:"by"`
	At      time.Time  `json:"at"`
}

// What the order of two mediators can rest on, and what a passage is worth.
const (
	Undetermined = "undetermined"
	Sufficient   = "sufficient"
	Supported    = "supported"
)

// newFork makes the record of three models that were just planned.
func newFork(at At, op Op, models []Model, outputs []refs.Output) (Fork, error) {
	f := Fork{Schema: "ariadne.fork/v1", Branches: []Branch{}}
	kind, err := kindOf(op)
	if err != nil {
		return f, err
	}
	if kind == "batch" {
		var x struct {
			Ops []Op `json:"ops"`
		}
		if err = parse(op, &x); err != nil {
			return f, err
		}
		op = x.Ops[len(x.Ops)-1]
	}
	var x forkOrder
	if err = parse(op, &x); err != nil {
		return f, err
	}
	f.Mediators = []string{x.Mediators[0].id, x.Mediators[1].id}
	if at.Ref.Version > 0 {
		f.Base = &at.Ref
	}
	// Each side of the first branch has the source, or the outcome, at its end.
	for _, e := range models[0].Edges {
		if e.To == f.Mediators[0] {
			f.From = e.From
		}
		if e.From == f.Mediators[0] {
			f.To = e.To
		}
	}
	for i, m := range models {
		ref, err := outputs[i].Ref(at.Ref.Study)
		if err != nil {
			return f, err
		}
		f.Branches = append(f.Branches, Branch{ID: branches[i].id, Model: ref, OrderBasis: Undetermined, Retime: retime(m), Predictions: []string{}, Limits: ""})
	}
	return f, nil
}

// retime names the variables that have to be measured at another time, because
// they are measured together with their cause.
func retime(m Model) []string {
	out := []string{}
	for _, id := range Check(m).Same {
		if to := m.edge(id).To; !slices.Contains(out, to) {
			out = append(out, to)
		}
	}
	slices.Sort(out)
	return out
}

type OrderRequest struct {
	library.Head
	Branch      string    `json:"branch"`
	OrderBasis  string    `json:"order_basis"`
	Passage     *refs.Ref `json:"passage"`
	Judgment    string    `json:"judgment"` // of the passage
	Predictions []string  `json:"predictions"`
	Limits      string    `json:"limits"`
	Reason      string    `json:"reason"`
}

// SaveOrder records what the researcher found about the order of one branch.
// Anything but undetermined needs the passage that it was read from. Going back
// to that is a decision too, in the place of the one that it takes back.
func (s *Store) SaveOrder(study refs.Study, by refs.Actor, q OrderRequest) (refs.Object, error) {
	done, err := s.write(study, by, q.RequestID, "order", q, func(r *reader, tx *refs.Tx) error {
		f, err := before[Fork](r, q.Head, "fork")
		if err != nil {
			return err
		}
		i := slices.IndexFunc(f.Branches, func(b Branch) bool { return b.ID == q.Branch })
		if i < 0 {
			return invalid("branch")
		}
		if !one(q.OrderBasis, "timed_measurement", "response_time", "theory_only", Undetermined) {
			return invalid("order_basis")
		}
		b := &f.Branches[i]
		was := b.OrderEvidence
		b.OrderBasis, b.Predictions, b.Limits, b.OrderEvidence = q.OrderBasis, list(q.Predictions), q.Limits, nil
		if q.Passage == nil && (q.Judgment != "" || q.OrderBasis != Undetermined) {
			return &refs.FieldError{Fields: []string{"passage"}}
		}
		value, basis := map[string]string{"branch": q.Branch, "order_basis": q.OrderBasis, "verdict": "unreviewed"}, []refs.Ref{}
		if q.Passage != nil {
			if !one(q.Judgment, Sufficient, "insufficient", "unreviewed") {
				return invalid("judgment")
			}
			if err = r.quoted(q.Passage, nil); err != nil {
				return err
			}
			b.OrderEvidence = &OrderEvidence{*q.Passage, q.Judgment, tx.By(), tx.At()}
			value["verdict"], basis = q.Judgment, append(basis, *q.Passage)
		}
		if was != nil || b.OrderEvidence != nil {
			o, err := r.Latest("fork", q.ID)
			if err != nil {
				return err
			}
			if _, err = r.decide(tx, refs.Decision{Kind: "order_evidence", Target: o.Ref, Basis: basis, Reason: q.Reason}, value, "branch"); err != nil {
				return err
			}
		}
		_, err = tx.Put("fork", q.ID, q.BaseVersion, f)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return done.Outputs[0], nil
}

// Judgment keeps four questions apart. A good answer to one is none to another.
type Judgment struct {
	Branch      string       `json:"branch"`
	Order       string       `json:"order"`
	Independent Independence `json:"independent"`
	Equations   []Equation   `json:"equations"`
	Conclusion  Conclusion   `json:"conclusion"`
}

type Conclusion struct {
	State   string   `json:"state"` // association or none
	Text    string   `json:"text"`
	Missing []string `json:"missing"`
	N       int      `json:"n"`
}

// JudgeFork answers them for each branch.
func (s *Store) JudgeFork(study refs.Study, id string) (out []Judgment, err error) {
	err = s.read(study, func(r *reader) error {
		o, err := r.Latest("fork", id)
		if err != nil {
			return err
		}
		f, err := refs.Read[Fork](o)
		if err != nil {
			return err
		}
		for _, b := range f.Branches {
			j, err := r.judge(f, b)
			if err != nil {
				return err
			}
			out = append(out, j)
		}
		return nil
	})
	return out, err
}

func (r *reader) judge(f Fork, b Branch) (Judgment, error) {
	out := Judgment{Branch: b.ID, Order: Undetermined}
	m, err := load[Model](r, "model", b.Model)
	if err != nil {
		return out, err
	}
	if x := b.OrderEvidence; x != nil && x.Verdict == Sufficient && one(b.OrderBasis, "timed_measurement", "response_time") {
		if ok, err := r.stands(&x.Passage); err != nil {
			return out, err
		} else if ok {
			out.Order = Supported
		}
	}
	words, err := r.book(m)
	if err != nil {
		return out, err
	}
	if out.Independent, err = r.pair(words, f.Mediators[0], f.Mediators[1]); err != nil {
		return out, err
	}
	runs, _, err := r.runsFor([]string{b.Model.ID}, words)
	if err != nil {
		return out, err
	}
	if out.Equations, runs, err = together(m, words, runs); err != nil {
		return out, err
	}
	return out, conclude(f, m, words, runs, &out)
}

// together judges all equations on one run, the first that answers for each. If
// there is none, every equation takes what run it can.
func together(m Model, b book, runs []*Run) ([]Equation, []*Run, error) {
	list := []*Equation{}
	for _, e := range equations(m, b) {
		list = append(list, &e)
	}
	for _, run := range holding(runs, list...) {
		one := []*Run{run}
		all, err := estimated(m, b, one, nil)
		if err != nil || !slices.ContainsFunc(all, func(e Equation) bool { return e.Estimable.State == Unknown }) {
			return all, one, err
		}
	}
	all, err := estimated(m, b, runs, nil)
	return all, runs, err
}

// stands reports whether a quoted passage may still be used.
func (r *reader) stands(p *refs.Ref) (bool, error) {
	v, err := r.library().Admissible(*p, "", library.Parts{})
	return v.OK, err
}

func (r *reader) pair(b book, x, y string) (Independence, error) {
	if b[x].Measure == nil || b[y].Measure == nil {
		return Independence{Unknown, "no_measure", 0}, nil
	}
	return r.independent(*b[x].Measure, *b[y].Measure)
}

func estimated(m Model, b book, runs []*Run, within []string) ([]Equation, error) {
	all := equations(m, b)
	for i, e := range all {
		x, err := estimable(e, runs, within)
		if err != nil {
			return nil, err
		}
		all[i].Estimable = &x
	}
	return all, nil
}

// conclude allows one sentence about the indirect path, and only when nothing
// that it needs is missing.
func conclude(f Fork, m Model, b book, runs []*Run, j *Judgment) error {
	c := &j.Conclusion
	c.State, c.Text, c.Missing = "none", "目前不能得出关于间接路径的结论", []string{}
	if j.Independent.State != Yes {
		c.Missing = append(c.Missing, "independent_measures")
	}
	from, first, second := m.node(f.From).Time, m.node(f.Mediators[0]).Time, m.node(f.Mediators[1]).Time
	if from == nil || first == nil || second == nil || *from >= *first || *from >= *second {
		c.Missing = append(c.Missing, "source_before_mediators")
	}
	for _, e := range j.Equations {
		if e.Estimable.State != Yes {
			c.Missing = append(c.Missing, "estimable:"+e.Outcome.Node)
		}
	}
	if len(c.Missing) > 0 {
		return nil
	}
	var shared []string
	same := true
	for i, e := range j.Equations {
		keys := e.Estimable.keys
		if *e.Estimable.Run != *j.Equations[0].Estimable.Run {
			c.Missing = append(c.Missing, "common_run")
			return nil
		}
		if i > 0 {
			has := set(keys)
			same = same && len(keys) == len(shared)
			keys = slices.DeleteFunc(slices.Clone(shared), func(k string) bool { return !has[k] })
			same = same && len(keys) == len(shared)
		}
		shared = keys
	}
	if c.N = len(shared); c.N == 0 {
		c.Missing = append(c.Missing, "common_sample")
		return nil
	}
	if !same {
		again, err := estimated(m, b, runs, shared)
		if err != nil {
			return err
		}
		for _, e := range again {
			if e.Estimable.State != Yes {
				c.Missing = append(c.Missing, "estimable_on_common_sample:"+e.Outcome.Node)
			}
		}
		if len(c.Missing) > 0 {
			return nil
		}
	}
	c.State, c.Text = "association", "此设计至多支持经过两者的整体间接关联；谁先谁后与因果方向未知"
	return nil
}
