package explain

import (
	"errors"
	"math"
	"slices"
)

// States of a term. Only an estimable one ever has a number.
const (
	Estimable    = "estimable"
	Absorbed     = "absorbed_by_fe"
	Collinear    = "collinear"
	Undetermined = "undetermined"
)

// outOfRange marks a result that no float64 holds with all its digits.
const outOfRange = "out_of_range"

// regression is a linear model on the rows of a frame.
type regression struct {
	keys    []string
	outcome []float64
	names   []string // of the terms, as the model declares them
	terms   [][]float64
	origins []origin // of the terms, then of the outcome
	effects []grouping
	// constant is there for a model with an intercept, which is one group.
	constant bool
	se       string
	cluster  *grouping
}

func (m regression) groups() []grouping {
	if len(m.effects) == 0 && m.constant {
		return []grouping{together(len(m.keys))}
	}
	return m.effects
}

// rows is the same model on some of the rows.
func (m regression) rows(keep []int) regression {
	out := m
	out.keys, out.outcome = picked(m.keys, keep), picked(m.outcome, keep)
	out.terms, out.origins, out.effects = [][]float64{}, []origin{}, []grouping{}
	for _, x := range m.terms {
		out.terms = append(out.terms, picked(x, keep))
	}
	for _, o := range m.origins {
		o.text = picked(o.text, keep)
		out.origins = append(out.origins, o)
	}
	for _, g := range m.effects {
		out.effects = append(out.effects, g.rows(keep))
	}
	if m.cluster != nil {
		g := m.cluster.rows(keep)
		out.cluster = &g
	}
	return out
}

func picked[T any](list []T, keep []int) []T {
	if list == nil {
		return nil
	}
	out := []T{}
	for _, i := range keep {
		out = append(out, list[i])
	}
	return out
}

// prepared holds the demeaned variables of a model, each at length one.
type prepared struct {
	regression
	size   []verdict // whether a term varies at all
	unit   []float64 // length of each demeaned term
	exp    []int     // and its power of two
	passes int       // over the fixed effects, at most
	at     []vector  // coordinates of the terms, then of the outcome
	basis  [][]float64
	states []string
	proofs map[string]bool // of determined, which are asked for again and again
}

func (m regression) prepare() (*prepared, error) {
	p := &prepared{regression: m, proofs: map[string]bool{}}
	list := [][]float64{}
	noise := []float64{}
	for i, x := range append(slices.Clone(m.terms), m.outcome) {
		c, err := newColumn(x, len(m.groups()) > 0, m.origins[i].rounded).within(m.groups())
		if err != nil {
			return nil, err
		}
		p.passes = max(p.passes, c.passes)
		size := judge(largest(c.x), c.noise)
		n := norm(c.x)
		if size != something && additive(m.exact(i), m.groups()) {
			size, c.noise = nothing, 0
			clear(c.x)
		}
		if size == nothing || n == 0 {
			n = 1
		}
		p.size, p.unit, p.exp = append(p.size, size), append(p.unit, n), append(p.exp, c.exp)
		list, noise = append(list, scaled(c.x, 1/n)), append(noise, c.noise*math.Sqrt(float64(len(m.keys)))/n+4*epsilon)
	}
	var at [][]float64
	p.basis, at = coordinates(list)
	for i := range at {
		p.at = append(p.at, vector{at[i], noise[i]})
	}
	for i := range m.terms {
		p.states = append(p.states, p.state(i))
	}
	return p, nil
}

// varying are the other terms that have any variation of their own.
func (p *prepared) varying(but int) []int {
	out := []int{}
	for i := range p.terms {
		if i != but && p.size[i] != nothing {
			out = append(out, i)
		}
	}
	return out
}
func (p *prepared) vectors(of []int) []vector {
	out := []vector{}
	for _, i := range of {
		out = append(out, p.at[i])
	}
	return out
}

func (p *prepared) state(i int) string {
	switch p.size[i] {
	case nothing:
		return Absorbed
	case unclear:
		return Undetermined
	}
	return map[verdict]string{something: Estimable, nothing: Collinear, unclear: Undetermined}[p.apart(i, p.varying(i))]
}

// apart says whether a term has any variation that others do not give. It is the
// one test of whether a term can be told apart from the rest. A direction of the
// others that is too small to use could still be the one that gives the term. So
// all that were left out have to be proved to add nothing.
func (p *prepared) apart(i int, from []int) verdict {
	used, left := []int{}, slices.Clone(from)
	for _, q := range axes(p.vectors(from)) {
		used = append(used, from[q.of])
	}
	slices.Sort(used)
	left = slices.DeleteFunc(left, func(j int) bool { return slices.Contains(used, j) })
	if judge(beyond(p.at[i], p.vectors(used))) != something {
		if p.determined(i, used) {
			return nothing
		}
		return unclear
	}
	if slices.ContainsFunc(left, func(j int) bool { return !p.determined(j, used) }) {
		return unclear
	}
	return something
}

// companions is a smallest set of the other terms that already gives term i.
func (p *prepared) companions(i int) []string {
	set := p.varying(i)
	for k := len(set) - 1; k >= 0; k-- {
		if p.apart(i, without(set, k)) == nothing {
			set = without(set, k)
		}
	}
	out := []string{}
	for _, k := range set {
		out = append(out, p.names[k])
	}
	return out
}

// Effect is a fixed effect with the number of its levels, and of those that the
// effects before it already determine.
type Effect struct {
	Name      string `json:"name"`
	Levels    int    `json:"levels"`
	Redundant int    `json:"redundant"`
}

// levels counts what the fixed effects take from the degrees of freedom. Two of
// them share one level for each part of the sample that they do not connect. For
// more there is no such count, and unsupported refuses them.
func (m regression) levels() ([]Effect, int) {
	out, used := []Effect{}, 0
	for i, g := range m.effects {
		x := Effect{Name: g.name, Levels: g.count}
		if i == 1 {
			x.Redundant = parts(m.effects[0], g)
		}
		out = append(out, x)
		used += x.Levels - x.Redundant
	}
	if len(m.effects) == 0 && m.constant {
		used = 1
	}
	return out, used
}

func parts(a, b grouping) int {
	up := make([]int, a.count+b.count)
	for i := range up {
		up[i] = i
	}
	root := func(i int) int {
		for up[i] != i {
			up[i] = up[up[i]]
			i = up[i]
		}
		return i
	}
	left := len(up)
	for i := range a.of {
		if x, y := root(a.of[i]), root(a.count+b.of[i]); x != y {
			up[x] = y
			left--
		}
	}
	return left
}

// solution is the least squares fit of the estimable terms.
type solution struct {
	*prepared
	order    []int // the estimable terms
	rank, df int
	used     int // by the fixed effects or the intercept
	levels   []Effect
	kept     []int // these, and those of others that determine each other
	estimate []float64
	wrong    []float64 // bounds of the errors of the estimates
	scale    []float64 // of an estimate whose variables have length one
	// vcov is of the estimates divided by their scale, since a square leaves the
	// range of numbers long before a standard error does.
	vcov [][]float64
	noSE string // why there is no covariance

	fitted    []vector    // directions of the fitted space
	rowsOf    [][]float64 // of the pseudo-inverse, one for each estimable term
	rowNoise  []float64   // the error of the length of each
	residuals []float64
	noise     float64 // the error of their length
	flat      bool
}

// normal says that a number that is not zero has all its digits.
func normal(x float64) bool { return finite(x) && math.Abs(x) >= 0x1p-1022 }

// deviation is a standard error, and shared a covariance, in the units of the data.
func (s *solution) deviation(vcov [][]float64, a int) float64 {
	return math.Sqrt(vcov[a][a]) * math.Abs(s.scale[a])
}
func (s *solution) shared(vcov [][]float64, a, b int) float64 {
	return vcov[a][b] * s.scale[a] * s.scale[b]
}

// solve fits the model. A term that others determine is left out like software
// does, but gets no number, because its share is arbitrary.
func (m regression) solve() (*solution, error) {
	p, err := m.prepare()
	if err != nil {
		return nil, err
	}
	y := len(m.terms)
	// An outcome without any variation gives estimates of zero, which is a result.
	// One that only seems to have none is not.
	s := &solution{prepared: p, flat: p.size[y] == nothing}
	s.levels, s.used = m.levels()
	var vague []string
	kept := []int{}
	for i, state := range p.states {
		if state == Undetermined {
			vague = append(vague, m.names[i])
		} else if state != Absorbed {
			switch p.apart(i, kept) {
			case something:
				kept = append(kept, i)
			case unclear:
				vague = append(vague, m.names[i])
			}
		}
	}
	switch {
	case len(vague) > 0:
		return nil, &Error{Code: Undetermined, Fields: vague}
	case p.size[y] == unclear && len(kept) > 0:
		return nil, &Error{Code: Undetermined, Fields: []string{"outcome"}}
	}
	s.kept = kept
	q := axes(p.vectors(kept))
	if s.rank = len(kept); len(q) != s.rank {
		return nil, &Error{Code: Undetermined, Fields: []string{"rank"}}
	}
	rest := slices.Clone(p.at[y].at)
	onto := []float64{}
	for _, d := range q {
		s.fitted = append(s.fitted, d.vector)
		h := dot(d.at, p.at[y].at)
		onto = append(onto, h)
		less(rest, h, d.at)
	}
	s.residuals = p.combine(rest)
	_, s.noise = beyond(p.at[y], p.vectors(kept))
	for k, i := range kept {
		if p.states[i] != Estimable {
			continue
		}
		row, share := make([]float64, len(rest)), make([]float64, len(q))
		noise, size := 0., 0.
		for a, d := range q {
			share[a] = d.from[k]
			less(row, -share[a], d.at)
			noise += math.Abs(share[a]) * d.noise
			size += math.Abs(share[a])
		}
		scale := math.Ldexp(p.unit[y]/p.unit[i], p.exp[y]-p.exp[i])
		own := dot(share, onto)
		if !normal(scale) || own != 0 && !normal(own*scale) {
			return nil, &Error{Code: outOfRange, Fields: []string{m.names[i]}}
		}
		s.order = append(s.order, i)
		s.scale = append(s.scale, scale)
		s.estimate = append(s.estimate, own*scale)
		// The outcome has length one here. An error of a direction enters twice, by
		// what the outcome has of it and by the length that it is divided by.
		s.wrong = append(s.wrong, (norm(row)*p.at[y].noise+2*noise+8*epsilon*size)*math.Abs(scale))
		s.rowsOf = append(s.rowsOf, p.combine(row))
		s.rowNoise = append(s.rowNoise, noise)
	}
	s.covariance()
	return s, nil
}

// signed says that an estimate has a sign or is exactly zero. What is no more than
// its own error is neither.
func (s *solution) signed(a int) bool {
	if s.flat || math.Abs(s.estimate[a]) > s.wrong[a] {
		return true
	}
	if s.vanishes(a) {
		s.estimate[a] = 0
		return true
	}
	return false
}

func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }

// combine turns coordinates back into rows.
func (p *prepared) combine(at []float64) []float64 {
	out := make([]float64, len(p.keys))
	for i, q := range p.basis {
		less(out, -at[i], q)
	}
	return out
}

// covariance is without a small sample correction, except for iid, which has
// only one. A robust one adds up squares of the scores.
func (s *solution) covariance() {
	n := len(s.keys)
	free := n - s.rank - s.used
	k := len(s.order)
	parts := make([][]float64, k)
	s.df = free
	factor, spread := 1., 1.
	if s.se == "cluster" {
		s.df = s.cluster.count - 1
	}
	if s.flat {
		s.noSE = "outcome_constant"
		return
	}
	switch s.se {
	case "iid":
		if free < 1 {
			s.noSE = "no_residual_df"
			return
		}
		factor = dot(s.residuals, s.residuals) / float64(free)
		spread = 1 / math.Sqrt(float64(free))
		copy(parts, s.rowsOf)
	case "hc1":
		if free < 1 {
			s.noSE = "no_residual_df"
			return
		}
		for a, row := range s.rowsOf {
			parts[a] = make([]float64, n)
			for i, w := range row {
				parts[a][i] = w * s.residuals[i]
			}
		}
	case "cluster":
		if s.cluster.count < 2 {
			s.noSE = "insufficient_clusters"
			return
		}
		for a, row := range s.rowsOf {
			totals := make([]sum, s.cluster.count)
			for i, w := range row {
				totals[s.cluster.of[i]].add(w * s.residuals[i])
			}
			for _, t := range totals {
				parts[a] = append(parts[a], t.value())
			}
		}
	}
	for a := range k {
		row := []float64{}
		for b := range k {
			row = append(row, dot(parts[a], parts[b])*factor)
		}
		s.vcov = append(s.vcov, row)
		// Residuals that are only rounding give a number too, but not a standard error.
		wrong := (norm(s.rowsOf[a])*s.noise + norm(s.residuals)*s.rowNoise[a]) * spread
		if !(wrong <= noticeable*math.Sqrt(row[a])) {
			s.noSE = "residuals_undetermined"
		} else if !normal(s.deviation(s.vcov, a)) {
			s.noSE = outOfRange
		}
		if s.noSE != "" {
			s.vcov = nil
			return
		}
	}
}

// noticeable is the largest error of a standard error, as a part of it.
const noticeable = 1e-4

// corrections lists the small sample corrections that a kind of standard error
// can have, with the factor on the covariance. K counts the fixed effects too.
func (s *solution) corrections() ([]string, map[string]float64) {
	n, k, g := float64(len(s.keys)), float64(s.rank+s.used), 0.
	switch s.se {
	case "iid":
		return []string{"none"}, map[string]float64{"none": 1}
	case "hc1":
		return []string{"hc1"}, map[string]float64{"hc1": n / (n - k)}
	}
	g = float64(s.cluster.count)
	list := []string{"none", "cluster_g"}
	factors := map[string]float64{"none": 1, "cluster_g": g / (g - 1)}
	if n > k {
		list = append(list, "hc1", "cluster_g_nk")
		factors["hc1"] = n / (n - k)
		factors["cluster_g_nk"] = g / (g - 1) * (n - 1) / (n - k)
	}
	return list, factors
}

// position of a term among the estimable ones, or -1.
func (s *solution) position(term string) int {
	return slices.IndexFunc(s.order, func(i int) bool { return s.names[i] == term })
}
func (s *prepared) named(state ...string) []string {
	out := []string{}
	for i, x := range s.states {
		if slices.Contains(state, x) {
			out = append(out, s.names[i])
		}
	}
	return out
}

// corrected is the covariance with a correction applied, or why there is none.
// No standard error is used before it was checked here with its correction.
func (s *solution) corrected(correction string) ([][]float64, string) {
	_, factors := s.corrections()
	factor := factors[correction]
	switch {
	case s.noSE != "":
		return nil, s.noSE
	case !finite(factor) || factor <= 0:
		return nil, "no_residual_df"
	}
	out := [][]float64{}
	for _, row := range s.vcov {
		out = append(out, scaled(row, factor))
	}
	for a := range out {
		if !normal(s.deviation(out, a)) {
			return nil, outOfRange
		}
	}
	return out, ""
}

// removed gives the change of the estimates when rows are deleted, from the
// residuals and the block of the hat matrix for those rows. The block includes
// the fixed effects, so an effect that only these rows carry makes it singular.
// Its null space does not reach the estimates that remain identified.
func (s *solution) removed(drop []int) ([]float64, error) {
	block, fitted := []vector{}, [][]float64{}
	for _, d := range s.fitted {
		fitted = append(fitted, s.combine(d.at))
	}
	for _, i := range drop {
		e := make([]float64, len(s.keys))
		e[i] = 1
		c, err := column{x: e, noise: 4 * epsilon}.within(s.groups())
		if err != nil {
			return nil, err
		}
		for _, q := range fitted {
			less(c.x, dot(q, c.x), q)
		}
		v := vector{noise: c.noise * math.Sqrt(float64(len(drop)))}
		for _, k := range drop {
			v.at = append(v.at, c.x[k])
		}
		block = append(block, v)
	}
	missing := []float64{}
	for _, k := range drop {
		missing = append(missing, s.residuals[k])
	}
	weights := make([]float64, len(drop))
	for _, d := range axes(block) {
		less(weights, -dot(d.at, missing), d.from)
	}
	out := []float64{}
	for a, row := range s.rowsOf {
		var t sum
		for k, i := range drop {
			t.add(row[i] * weights[k])
		}
		out = append(out, -t.value()*s.scale[a])
	}
	return out, nil
}

// change gives what one estimate gains on some of the rows, by fitting the
// residuals of all rows on them. A difference of two estimates would have lost
// its digits. noise bounds its error, and is infinite when nothing can be said.
func (s *solution) change(keep []int, term string) (value, noise float64, err error) {
	m := s.regression
	m.outcome = s.residuals
	m.origins = append(slices.Clone(m.origins[:len(m.terms)]), origin{rounded: true})
	t, err := m.rows(keep).solve()
	var e *Error
	if errors.As(err, &e) && e.Code == Undetermined {
		return 0, math.Inf(1), nil
	}
	if err != nil {
		return 0, 0, err
	}
	i, y := t.position(term), len(s.terms)
	unit := math.Ldexp(s.unit[y], s.exp[y])
	value = t.estimate[i] * unit
	if k := t.order[i]; t.estimate[i] == 0 || normal(value) {
		return value, (norm(t.rowsOf[i])*s.noise/math.Ldexp(t.unit[k], t.exp[k]) + t.wrong[i]) * unit, nil
	}
	return 0, 0, &Error{Code: outOfRange, Fields: []string{term}}
}
