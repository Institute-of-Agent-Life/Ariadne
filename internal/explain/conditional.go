package explain

import (
	"math"
	"math/big"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

// Question asks what the model says about X in groups of By. Values are decimal
// texts, so that a position is exactly the one that the researcher wrote.
type Question struct {
	X       string            `json:"x"`
	By      string            `json:"by"`
	Compare []string          `json:"compare"` // values of By
	At      []string          `json:"at,omitempty"`
	X0      string            `json:"x0,omitempty"`     // the median when empty
	Values  map[string]string `json:"values,omitempty"` // of the other factors
	MinNear int               `json:"min_near,omitempty"`
}

// Linear is a combination c'b of the coefficients, with C in the order of Terms.
type Linear struct {
	C        []float64   `json:"c"`
	Estimate float64     `json:"estimate"`
	SE       *float64    `json:"se"`
	CI       *[2]float64 `json:"ci"`
}

// Support is what the sample has of one group near one position.
type Support struct {
	By           string `json:"by"`
	Near         int    `json:"near"`
	Extrapolated bool   `json:"extrapolated"` // outside what the group has
	OK           bool   `json:"ok"`

	distinct bool
}

// Curve is the answer for one group at one position. What the sample does not
// support is absent, and Missing says where support is lacking.
type Curve struct {
	Support
	Effect     *Linear  `json:"effect"`
	Prediction *Linear  `json:"prediction"`
	Missing    []string `json:"missing"`
}

// Gap is the prediction of the first group less that of the second.
type Gap struct {
	Between [2]string `json:"between"`
	*Linear `json:"value"`
	Missing []string `json:"missing"`
}

type Position struct {
	X      float64 `json:"x"`
	Groups []Curve `json:"groups"`
	Gaps   []Gap   `json:"gaps"`
}

// Prediction answers a Question.
type Prediction struct {
	State     string     `json:"state"` // ok or reference_unsupported
	Question  Question   `json:"question"`
	Terms     []string   `json:"terms"`
	X0        float64    `json:"x0"`
	Reference []Support  `json:"reference"`
	Window    float64    `json:"window"` // half the width that counts as near
	Level     float64    `json:"level"`
	DF        int        `json:"df"`
	Positions []Position `json:"positions"`
	// References are the positions that every group supports.
	References    []float64 `json:"references"`
	CommonSupport bool      `json:"common_support"`
	Message       string    `json:"message,omitempty"`
}

const (
	defaultNear  = 5
	maxPositions = 1000
	maxCompare   = 20
)

// spread is the pooled sample of X, and each group of it, in order.
type spread struct {
	pooled []*big.Rat
	groups []spreadGroup
	window *big.Rat
	near   int
}
type spreadGroup struct {
	label string
	x     []*big.Rat
}

// newSpread takes the tenth part of the interquartile range as near. All of
// this is exact, so that a value on the edge is in.
func newSpread(groups []spreadGroup, near int) *spread {
	s := &spread{groups: groups, near: near}
	for _, g := range groups {
		slices.SortFunc(g.x, (*big.Rat).Cmp)
		s.pooled = append(s.pooled, g.x...)
	}
	slices.SortFunc(s.pooled, (*big.Rat).Cmp)
	s.window = new(big.Rat).Sub(s.quantile(3, 4), s.quantile(1, 4))
	s.window.Quo(s.window, big.NewRat(10, 1))
	return s
}

// quantile interpolates between the two nearest values of the pooled sample.
func (s *spread) quantile(num, den int) *big.Rat {
	at := (len(s.pooled) - 1) * num
	low := s.pooled[at/den]
	if at%den == 0 {
		return low
	}
	step := new(big.Rat).Sub(s.pooled[at/den+1], low)
	return step.Add(low, step.Mul(step, big.NewRat(int64(at%den), int64(den))))
}

func (s *spread) deciles() []*big.Rat {
	out := []*big.Rat{}
	for i := range 11 {
		if q := s.quantile(i, 10); len(out) == 0 || q.Cmp(out[len(out)-1]) != 0 {
			out = append(out, q)
		}
	}
	return out
}

// at counts the observations of every group near x.
func (s *spread) at(x *big.Rat) []Support {
	low, high := new(big.Rat).Sub(x, s.window), new(big.Rat).Add(x, s.window)
	out := []Support{}
	for _, g := range s.groups {
		from, _ := slices.BinarySearchFunc(g.x, low, (*big.Rat).Cmp)
		to, _ := slices.BinarySearchFunc(g.x, high, func(v, h *big.Rat) int {
			if v.Cmp(h) <= 0 {
				return -1
			}
			return 1
		})
		first, last := g.x[0], g.x[len(g.x)-1]
		v := Support{By: g.label, Near: to - from, Extrapolated: x.Cmp(first) < 0 || x.Cmp(last) > 0, distinct: first.Cmp(last) != 0}
		v.OK = !v.Extrapolated && v.Near >= s.near
		out = append(out, v)
	}
	return out
}
func all(list []Support) bool {
	return !slices.ContainsFunc(list, func(s Support) bool { return !s.OK })
}

// Conditional answers from a verified fit only, since it needs the covariances
// and what each term means.
func (v *Verification) Conditional(q Question) (*Prediction, error) {
	if v.State != Verified || !v.usable() {
		return nil, &Error{Code: "needs_verified", Fields: []string{v.State}}
	}
	f := v.frame
	if q.MinNear == 0 {
		q.MinNear = defaultNear
	}
	if q.MinNear < 1 || len(q.At) > maxPositions || len(q.Compare) > maxCompare {
		return nil, &Error{Code: "invalid_question", Fields: []string{"min_near", "at", "compare"}}
	}
	held, err := v.held(q)
	if err != nil {
		return nil, err
	}
	s, err := f.spread(q)
	if err != nil {
		return nil, err
	}
	positions := s.deciles()
	if len(q.At) > 0 {
		if positions, err = decimals(q.At, "at"); err != nil {
			return nil, err
		}
	}
	x0 := s.quantile(1, 2)
	if q.X0 != "" {
		list, err := decimals([]string{q.X0}, "x0")
		if err != nil {
			return nil, err
		}
		x0 = list[0]
	}
	out := &Prediction{State: "ok", Question: q, Terms: []string{}, Reference: s.at(x0), DF: v.DF, References: []float64{}, Positions: []Position{}}
	for _, i := range v.fit.order {
		out.Terms = append(out.Terms, f.settings.Terms[i])
	}
	out.X0, _ = x0.Float64()
	out.Window, _ = s.window.Float64()
	out.Level, _ = f.report.Inference.Level.Float64()
	for _, x := range s.deciles() {
		if all(s.at(x)) {
			at, _ := x.Float64()
			out.References = append(out.References, at)
		}
	}
	out.CommonSupport = len(out.References) > 0
	switch {
	case !all(out.Reference):
		out.State = "reference_unsupported"
		out.Message = "所比较的组在参考点没有足够的样本，请从列出的参考点中另选"
		if !out.CommonSupport {
			out.Message = "所比较的组没有共同支持的位置，不能比较"
		}
	case !out.CommonSupport:
		out.Message = "所比较的组在各候选位置没有共同支持，不能比较"
	}
	a := &answer{v, q, held, critical(v.DF, out.Level), out}
	for _, x := range positions {
		out.Positions = append(out.Positions, a.position(x, x0, s.at(x)))
	}
	return out, nil
}

func decimals(list []string, field string) ([]*big.Rat, error) {
	out := []*big.Rat{}
	for _, s := range list {
		if _, ok := number(s); !ok {
			return nil, &Error{Code: "invalid_number", Fields: []string{field, s}}
		}
		out = append(out, exact(s))
	}
	return out, nil
}

// held checks which terms the question is about, and returns the values of the
// factors that are neither X nor By.
func (v *Verification) held(q Question) (map[string]float64, error) {
	f := v.frame
	fields, unestimated := []string{}, []string{}
	moderated := false
	values := map[string]float64{}
	for i, t := range f.design.Terms {
		if !slices.ContainsFunc(t.Factors, func(x estmodel.Factor) bool { return x.Column == q.X }) {
			continue
		}
		if !slices.Contains(v.fit.order, i) {
			unestimated = append(unestimated, t.Name)
		}
		for _, x := range t.Factors {
			switch {
			case x.Column == q.X:
			case x.Column == q.By:
				moderated = true
			case q.Values[x.Column] == "":
				if !slices.Contains(fields, x.Column) {
					fields = append(fields, x.Column)
				}
			default:
				value, ok := number(q.Values[x.Column])
				column, err := f.numbers(x.Column)
				if err != nil {
					return nil, err
				}
				if !ok || value < slices.Min(column) || value > slices.Max(column) {
					return nil, &Error{Code: "value_unsupported", Fields: []string{x.Column}}
				}
				values[x.Column] = value
			}
		}
	}
	switch {
	case q.X == q.By || !moderated:
		return nil, &Error{Code: "no_interaction", Fields: []string{q.X, q.By}}
	case len(unestimated) > 0:
		return nil, &Error{Code: "not_estimable", Fields: unestimated}
	case len(fields) > 0:
		return nil, &Error{Code: "needs_value", Fields: fields}
	}
	return values, nil
}

func (f *Frame) spread(q Question) (*spread, error) {
	if len(q.Compare) == 0 {
		return nil, &Error{Code: "invalid_question", Fields: []string{"compare"}}
	}
	wanted, err := decimals(q.Compare, "compare")
	if err != nil {
		return nil, err
	}
	groups := []spreadGroup{}
	for i, w := range wanted {
		if slices.ContainsFunc(wanted[:i], func(o *big.Rat) bool { return o.Cmp(w) == 0 }) {
			return nil, &Error{Code: "invalid_question", Fields: []string{"compare"}}
		}
		groups = append(groups, spreadGroup{label: q.Compare[i]})
	}
	for i, by := range f.text[q.By] {
		value := exact(by)
		if k := slices.IndexFunc(wanted, func(w *big.Rat) bool { return w.Cmp(value) == 0 }); k >= 0 {
			groups[k].x = append(groups[k].x, exact(f.text[q.X][i]))
		}
	}
	for _, g := range groups {
		if len(g.x) == 0 {
			return nil, &Error{Code: "unknown_group", Fields: []string{q.By, g.label}}
		}
	}
	return newSpread(groups, q.MinNear), nil
}

type answer struct {
	*Verification
	q        Question
	held     map[string]float64
	quantile float64
	to       *Prediction
}

func (a *answer) position(x, x0 *big.Rat, near []Support) Position {
	at, _ := x.Float64()
	from, _ := x0.Float64()
	out := Position{X: at, Groups: []Curve{}, Gaps: []Gap{}}
	rows := [][]float64{}
	for i, s := range near {
		by, _ := number(s.By)
		c := Curve{Support: s, Missing: []string{}}
		if !s.OK {
			c.Missing = append(c.Missing, place(a.q, s, x))
		} else if s.distinct {
			c.Effect = a.linear(a.row(at, by, true))
		} else {
			c.Missing = append(c.Missing, a.q.By+"="+s.By+"："+a.q.X+" 只有一个取值")
		}
		if r := a.to.Reference[i]; !r.OK {
			c.Missing = append(c.Missing, place(a.q, r, x0))
		}
		row, base := a.row(at, by, false), a.row(from, by, false)
		less(row, 1, base)
		rows = append(rows, row)
		if s.OK && a.to.State == "ok" {
			c.Prediction = a.linear(row)
		}
		out.Groups = append(out.Groups, c)
	}
	for i := range near {
		for j := i + 1; j < len(near); j++ {
			g := Gap{Between: [2]string{near[i].By, near[j].By}, Missing: []string{}}
			for _, k := range []int{i, j} {
				for _, s := range []struct {
					Support
					x *big.Rat
				}{{near[k], x}, {a.to.Reference[k], x0}} {
					if !s.OK {
						g.Missing = append(g.Missing, place(a.q, s.Support, s.x))
					}
				}
			}
			if len(g.Missing) == 0 && a.to.State == "ok" {
				d := slices.Clone(rows[i])
				less(d, 1, rows[j])
				g.Linear = a.linear(d)
			}
			out.Gaps = append(out.Gaps, g)
		}
	}
	return out
}

func place(q Question, s Support, x *big.Rat) string {
	at, _ := x.Float64()
	why := "附近的样本不足"
	if s.Extrapolated {
		why = "在该组范围之外"
	}
	return strings.Join([]string{q.By + "=" + s.By, q.X + "=" + shortest(at), why}, "，")
}

// row is the design row of the terms with X, or its derivative by X. Terms
// without X, and the fixed effects, cancel out of all that is asked.
func (a *answer) row(x, by float64, slope bool) []float64 {
	out := []float64{}
	for _, i := range a.fit.order {
		value, power := 1., 0
		for _, t := range a.frame.design.Terms[i].Factors {
			at := by
			switch t.Column {
			case a.q.X:
				power = t.Power
				continue
			case a.q.By:
			default:
				at = a.held[t.Column]
			}
			value *= math.Pow(at, float64(t.Power))
		}
		switch {
		case power == 0:
			value = 0
		case slope && power == 2:
			value *= 2 * x
		case !slope:
			value *= math.Pow(x, float64(power))
		}
		out = append(out, value)
	}
	return out
}

func (a *answer) linear(c []float64) *Linear {
	out := &Linear{C: c, Estimate: dot(c, a.fit.estimate)}
	spread := []float64{}
	size := 0.
	for i, row := range a.vcov {
		spread = append(spread, dot(c, row))
		for j, v := range row {
			size += math.Abs(c[i] * v * c[j])
		}
	}
	variance := dot(c, spread)
	if !finite(out.Estimate) {
		return nil
	}
	// When everything cancels, only rounding is left of the variance.
	if !finite(variance) || variance < 0 || variance <= 1e-12*size && size > 0 {
		return out
	}
	se := math.Sqrt(variance)
	out.SE = &se
	if reach := a.quantile * se; finite(reach) {
		out.CI = &[2]float64{out.Estimate - reach, out.Estimate + reach}
	}
	return out
}

// critical is the two-sided quantile of the t distribution. The substitution
// t = sqrt(df)*tan(a) turns its density into cos(a)^(df-1), whose integral has a
// recurrence in steps of two.
func critical(df int, level float64) float64 {
	area := func(a float64) float64 {
		sin, cos := math.Sincos(a)
		total, power, n := a, cos, 2
		if df%2 == 0 {
			total, power, n = sin, cos*cos, 3
		}
		for ; n < df; n += 2 {
			total = (sin*power + float64(n-1)*total) / float64(n)
			power *= cos * cos
		}
		return total
	}
	low, high := 0., math.Pi/2
	goal := level * area(high)
	for {
		mid := (low + high) / 2
		if mid == low || mid == high {
			return math.Sqrt(float64(df)) * math.Tan(high)
		}
		if area(mid) < goal {
			low = mid
		} else {
			high = mid
		}
	}
}
