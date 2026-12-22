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
	if fields := f.unsupported(); len(fields) > 0 {
		return &Error{Code: Unsupported, Fields: fields}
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

// Split divides the variation of a column by one fixed effect. The numbers are
// absent when what is within cannot be told from rounding.
type Split struct {
	Effect  string   `json:"effect"`
	Groups  int      `json:"groups"`
	Varying *int     `json:"varying"` // groups inside which the column varies
	Between *float64 `json:"between"`
	Within  *float64 `json:"within"`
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
	Within    *float64 `json:"within"`
	Remaining *float64 `json:"remaining"`
	Share     *float64 `json:"share"`
	Reason    string   `json:"reason,omitempty"` // why one of the numbers is absent
}

type Decomposition struct {
	Term  string `json:"term"`
	Units int    `json:"units"`
	Parts []Part `json:"parts"`
	Note  string `json:"note"`
}

// square is a length in units of 2^exp, squared in the units of the data. It is
// nil when too much of the length is error.
func square(length, noise float64, exp int, v verdict) (*float64, error) {
	if v == nothing {
		return new(float64), nil
	}
	if v == unclear || noise > relative*length {
		return nil, nil
	}
	out := math.Ldexp(length*length, 2*exp)
	if !normal(out) {
		return nil, &Error{Code: outOfRange, Fields: []string{"variation"}}
	}
	return &out, nil
}

func (c column) square() (*float64, error) {
	size := largest(c.x)
	return square(norm(c.x), c.noise*math.Sqrt(float64(len(c.x))), c.exp, judge(size, c.noise))
}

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
	total, err := raw.square()
	if err != nil {
		return nil, err
	}
	if total == nil {
		return nil, &Error{Code: Undetermined, Fields: []string{name}}
	}
	out := &Part{Column: name, Total: *total, Effects: []Split{}}
	for _, g := range f.model.effects {
		s, err := raw.split(g, *total)
		if err != nil {
			return nil, err
		}
		out.Effects = append(out.Effects, *s)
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
	i := len(m.terms) - 1
	if out.Within, err = square(p.unit[i], p.unit[i]*p.at[i].noise, p.exp[i], p.size[i]); err != nil {
		return nil, err
	}
	size, noise := beyond(p.at[i], p.vectors(p.varying(i)))
	left := map[string]verdict{Estimable: something, Absorbed: nothing, Collinear: nothing}[p.states[i]]
	if p.states[i] == Undetermined {
		left = unclear
	}
	if out.Remaining, err = square(p.unit[i]*size, p.unit[i]*noise, p.exp[i], left); err != nil {
		return nil, err
	}
	if out.Remaining != nil && out.Total > 0 {
		share := min(1, *out.Remaining/out.Total)
		out.Share = &share
	}
	if out.Remaining == nil || out.Within == nil || slices.ContainsFunc(out.Effects, func(s Split) bool { return s.Within == nil }) {
		out.Reason = "剩余的变化小到无法与舍入误差区分"
	}
	return out, nil
}

func (c column) split(g grouping, total float64) (*Split, error) {
	out := &Split{Effect: g.name, Groups: g.count}
	c, err := c.within([]grouping{g})
	if err != nil {
		return nil, err
	}
	if out.Within, err = c.square(); err != nil || out.Within == nil {
		return out, err
	}
	most := make([]float64, g.count)
	for i, v := range c.x {
		most[g.of[i]] = max(most[g.of[i]], math.Abs(v))
	}
	varying, between := 0, max(0, total-*out.Within)
	for _, v := range most {
		switch judge(v, c.noise) {
		case something:
			varying++
		case unclear:
			out.Within = nil
			return out, nil
		}
	}
	out.Varying, out.Between = &varying, &between
	return out, nil
}

// identified says in words which part of the variation the coefficient rests on.
func (f *Frame) identified(parts []Part) string {
	own := parts[len(parts)-1]
	switch {
	case own.Remaining == nil:
		return fmt.Sprintf("%s%s，不能说明它由哪部分变化识别", quoted([]string{own.Column}), own.Reason)
	case *own.Remaining == 0:
		return fmt.Sprintf("扣除固定效应和其他项后，%s没有剩余变化，没有估计值", quoted([]string{own.Column}))
	}
	var still, moving []string
	for _, p := range parts[:len(parts)-1] {
		switch {
		case p.Within == nil:
			return fmt.Sprintf("%s%s，不能说明%s由哪部分变化识别", quoted([]string{p.Column}), p.Reason, quoted([]string{own.Column}))
		case *p.Within == 0:
			still = append(still, p.Column)
		default:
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
