package explain

import (
	"fmt"
	"math"
	"slices"
)

// TermState says whether a term has a coefficient. There is no number here, so
// that nobody can read a missing one as zero.
type TermState struct {
	Term  string `json:"term"`
	State string `json:"state"`
	// By are the fixed effects that each suffice to absorb it, and With the
	// smallest set of terms that determines it.
	By      []string `json:"by,omitempty"`
	With    []string `json:"with,omitempty"`
	Message string   `json:"message,omitempty"`
}

// Proposal is a setting without one fixed effect. It is never applied here.
type Proposal struct {
	Without   string   `json:"without"`
	Estimable []string `json:"estimable"`
}

type Absorption struct {
	Terms        []TermState `json:"terms"`
	Remaining    []string    `json:"remaining"` // estimable with all fixed effects kept
	Alternatives []Proposal  `json:"alternatives"`
	Note         string      `json:"note"`
}

func (f *Frame) diagnosable() error {
	if f.settings.Weights != nil {
		return &Error{Code: Unsupported, Fields: []string{"weights"}}
	}
	return nil
}

// Absorbed judges every term of the model. It needs no estimate.
func (f *Frame) Absorbed() (*Absorption, error) {
	if err := f.diagnosable(); err != nil {
		return nil, err
	}
	p, err := f.model.prepare()
	if err != nil {
		return nil, err
	}
	out := &Absorption{Terms: []TermState{}, Remaining: p.named(Estimable), Alternatives: []Proposal{},
		Note: "去掉固定效应会改变识别所用的变化，只能另立提案，不会自动采用"}
	for i, state := range p.states {
		t := TermState{Term: p.names[i], State: state}
		switch state {
		case Absorbed:
			t.By = p.absorbers(i)
		case Collinear:
			t.With = p.companions(i)
		}
		if state != Estimable {
			t.Message = "没有估计值：" + p.reason(i)
		}
		out.Terms = append(out.Terms, t)
	}
	lost := p.named(Absorbed)
	for i, g := range f.model.effects {
		if len(lost) == 0 {
			break
		}
		m := f.model
		m.effects, m.constant = without(m.effects, i), true
		q, err := m.prepare()
		if err != nil {
			return nil, err
		}
		gained := slices.DeleteFunc(q.named(Estimable), func(t string) bool { return !slices.Contains(lost, t) })
		if len(gained) > 0 {
			out.Alternatives = append(out.Alternatives, Proposal{g.name, gained})
		}
	}
	return out, nil
}

// Split divides the variation of a column by one fixed effect.
type Split struct {
	Effect  string  `json:"effect"`
	Groups  int     `json:"groups"`
	Varying int     `json:"varying"` // groups inside which the column varies
	Between float64 `json:"between"`
	Within  float64 `json:"within"`
}

// Part is the variation of one column, as sums of squares about the mean, or
// about zero in a model through the origin.
type Part struct {
	Column  string  `json:"column"`
	Factor  bool    `json:"factor"` // a factor of the term, not the term itself
	Total   float64 `json:"total"`
	Effects []Split `json:"effects"`
	// Within is what all fixed effects leave together, and Remaining what the
	// other terms leave of that. Share is Remaining of Total.
	Within    float64  `json:"within"`
	Remaining *float64 `json:"remaining"`
	Share     *float64 `json:"share"`
	Reason    string   `json:"reason,omitempty"` // why Remaining is absent
}

type Decomposition struct {
	Term  string `json:"term"`
	Units int    `json:"units"`
	Parts []Part `json:"parts"`
	Note  string `json:"note"`
}

// square is the sum of squares of a column in the units of the data.
func (c column) square() float64 { n := norm(c.x); return math.Ldexp(n*n, 2*c.exp) }

// Variation says which variation of a term identifies its coefficient. Without
// a declared design it cannot say what the term is made of.
func (f *Frame) Variation(term string) (*Decomposition, error) {
	if err := f.diagnosable(); err != nil {
		return nil, err
	}
	i := slices.Index(f.settings.Terms, term)
	if i < 0 {
		return nil, &Error{Code: "unknown_term", Fields: []string{term}}
	}
	out := &Decomposition{Term: term, Units: f.N, Parts: []Part{}}
	if f.design != nil && f.design.Terms[i].Kind() != "linear" {
		for _, x := range f.design.Terms[i].Factors {
			v, err := f.numbers(x.Column)
			if err != nil {
				return nil, err
			}
			p, err := f.part(x.Column, v)
			if err != nil {
				return nil, err
			}
			p.Factor = true
			out.Parts = append(out.Parts, *p)
		}
	}
	p, err := f.part(term, f.model.terms[i])
	if err != nil {
		return nil, err
	}
	out.Parts = append(out.Parts, *p)
	out.Note = f.identified(out.Parts)
	return out, nil
}

func (f *Frame) part(name string, x []float64) (*Part, error) {
	raw := newColumn(x, len(f.model.groups()) > 0)
	out := &Part{Column: name, Total: raw.square(), Effects: []Split{}}
	for _, g := range f.model.effects {
		c, err := raw.within([]grouping{g})
		if err != nil {
			return nil, err
		}
		s := Split{Effect: g.name, Groups: g.count, Within: c.settledSquare()}
		s.Between = max(0, out.Total-s.Within)
		most := make([]float64, g.count)
		for i, v := range c.x {
			most[g.of[i]] = max(most[g.of[i]], math.Abs(v))
		}
		for _, v := range most {
			if judge(v, c.noise) != nothing {
				s.Varying++
			}
		}
		out.Effects = append(out.Effects, s)
	}
	// The column takes its own place among the terms, after all others.
	m := f.model
	m.names, m.terms = []string{}, [][]float64{}
	for i, t := range f.model.names {
		if t != name {
			m.names, m.terms = append(m.names, t), append(m.terms, f.model.terms[i])
		}
	}
	m.names, m.terms = append(m.names, name), append(m.terms, x)
	p, err := m.prepare()
	if err != nil {
		return nil, err
	}
	last := len(m.terms) - 1
	zero := 0.
	if p.size[last] == nothing {
		out.Remaining = &zero
	} else {
		out.Within = math.Ldexp(p.unit[last]*p.unit[last], 2*p.exp[last])
		size, v := beyond(p.at[last], p.vectors(p.varying(last)))
		switch v {
		case something:
			left := out.Within * size * size
			out.Remaining = &left
		case nothing:
			out.Remaining = &zero
		default:
			out.Reason = "剩余的变化小到无法与舍入误差区分"
		}
	}
	if out.Remaining != nil && out.Total > 0 {
		share := *out.Remaining / out.Total
		out.Share = &share
	}
	// A square can leave the range of numbers where the column did not.
	if !finite(out.Total) || (out.Total == 0) != (largest(raw.x) == 0) || (out.Within == 0) != (p.size[last] == nothing) {
		return nil, &Error{Code: "non_finite", Fields: []string{name}}
	}
	return out, nil
}

// settledSquare is zero for a column that is constant up to rounding.
func (c column) settledSquare() float64 {
	if judge(largest(c.x), c.noise) == nothing {
		return 0
	}
	return c.square()
}

// identified says in words which part of the variation the coefficient rests on.
func (f *Frame) identified(parts []Part) string {
	own := parts[len(parts)-1]
	switch {
	case own.Remaining == nil:
		return fmt.Sprintf("%s的%s，不能判断它是否可以识别", quoted([]string{own.Column}), own.Reason)
	case *own.Remaining == 0:
		return fmt.Sprintf("扣除固定效应和其他项后，%s没有剩余变化，没有估计值", quoted([]string{own.Column}))
	}
	var still, moving []string
	for _, p := range parts[:len(parts)-1] {
		if p.Within == 0 {
			still = append(still, p.Column)
		} else {
			moving = append(moving, p.Column)
		}
	}
	left := "扣除固定效应和其他项后剩余的变化"
	if effects := names(f.model.effects); len(still) > 0 && len(moving) > 0 && len(effects) > 0 {
		return fmt.Sprintf("%s去除固定效应（%s）后没有变化；%s由%s的组内变化在%s不同取值之间的差异识别，所用的是%s",
			quoted(still), quoted(effects), quoted([]string{own.Column}), quoted(moving), quoted(still), left)
	}
	return fmt.Sprintf("%s由%s识别", quoted([]string{own.Column}), left)
}
