package explain

import (
	"math"
	"math/big"
	"slices"
	"strconv"
)

// origin is how the numbers of a column were written.
type origin struct {
	text    []string // nil for a column that was calculated here
	rounded bool     // some number is not stored exactly
}

func (f *Frame) origin(name string, x []float64) origin {
	out := origin{text: f.text[name]}
	for i, v := range out.exact(x) {
		out.rounded = out.rounded || v.Cmp(new(big.Rat).SetFloat64(x[i])) != 0
	}
	return out
}

// exact has the numbers of a column as they were written. Each is a new one.
func (o origin) exact(x []float64) []*big.Rat {
	out := []*big.Rat{}
	for i, v := range x {
		r := new(big.Rat).SetFloat64(v)
		if o.text != nil {
			r, _ = rational(o.text[i])
		}
		out = append(out, r)
	}
	return out
}

// exact is a term, or the outcome after all terms.
func (m regression) exact(i int) []*big.Rat {
	return m.origins[i].exact(append(slices.Clone(m.terms), m.outcome)[i])
}

// determined proves that some terms and the fixed effects give a term exactly.
// The solution in floating point only proposes the coefficients.
func (p *prepared) determined(i int, by []int) bool {
	key := text([]any{i, by})
	known, ok := p.proofs[key]
	if !ok {
		known = p.prove(i, by)
		p.proofs[key] = known
	}
	return known
}

func (p *prepared) prove(i int, by []int) bool {
	left := p.exact(i)
	for k, share := range shares(p.at[i], p.vectors(by)) {
		if math.Abs(share) <= negligible {
			continue
		}
		j := by[k]
		b := plainest(math.Ldexp(share*(p.unit[i]/p.unit[j]), p.exp[i]-p.exp[j]))
		if b == nil {
			return false
		}
		for n, x := range p.exact(j) {
			left[n].Sub(left[n], x.Mul(x, b))
		}
	}
	return additive(left, p.groups())
}

// shares are the coefficients of a vector on others. Those that the rest already
// gives have none.
func shares(v vector, others []vector) []float64 {
	r, out := slices.Clone(v.at), make([]float64, len(others))
	for _, q := range axes(others) {
		for range 2 {
			h := dot(q.at, r)
			less(r, h, q.at)
			less(out, -h, q.from)
		}
	}
	return out
}

// plainest is the simplest fraction next to a number, times a power of ten or of
// two, since units differ by those. It is nil outside the range of numbers.
func plainest(x float64) *big.Rat {
	if !normal(x) {
		return nil
	}
	ten, _ := rational("1e" + strconv.Itoa(int(math.Floor(math.Log10(math.Abs(x))))))
	two := new(big.Rat).SetFloat64(math.Ldexp(1, math.Ilogb(x)))
	a, b := simplest(x, ten), simplest(x, two)
	if b.Denom().Cmp(a.Denom()) < 0 {
		return b.Mul(b, two)
	}
	return a.Mul(a, ten)
}

// simplest is the simplest fraction next to a number in some unit.
func simplest(x float64, unit *big.Rat) *big.Rat {
	rest := new(big.Rat).SetFloat64(x)
	goal := new(big.Rat).Set(rest.Quo(rest, unit))
	limit := new(big.Rat).SetFloat64(negligible)
	p, q, lastP, lastQ := big.NewInt(1), new(big.Int), new(big.Int), big.NewInt(1)
	for { // over the continued fraction, which ends at the number itself
		whole := new(big.Int).Div(rest.Num(), rest.Denom())
		p, lastP = new(big.Int).Add(lastP, new(big.Int).Mul(whole, p)), p
		q, lastQ = new(big.Int).Add(lastQ, new(big.Int).Mul(whole, q)), q
		out := new(big.Rat).SetFrac(p, q)
		if off := new(big.Rat).Sub(out, goal); off.Abs(off).Cmp(limit) <= 0 {
			return out
		}
		rest.Inv(rest.Sub(rest, new(big.Rat).SetInt(whole)))
	}
}

// additive says that a column is exactly the sum of one number for each level of
// one or two groupings, or zero without any. From one level each row gives the
// next, and all rows have to agree.
func additive(x []*big.Rat, groups []grouping) bool {
	switch len(groups) {
	case 0:
		return !slices.ContainsFunc(x, func(v *big.Rat) bool { return v.Sign() != 0 })
	case 1:
		groups = append(slices.Clone(groups), together(len(x)))
	case 2:
	default:
		return false
	}
	a, b := groups[0], groups[1]
	rows, level := make([][]int, a.count+b.count), make([]*big.Rat, a.count+b.count)
	for i := range x {
		for _, n := range []int{a.of[i], a.count + b.of[i]} {
			rows[n] = append(rows[n], i)
		}
	}
	for start := range level {
		if level[start] != nil {
			continue
		}
		level[start] = new(big.Rat)
		for next := []int{start}; len(next) > 0; next = next[1:] {
			for _, i := range rows[next[0]] {
				other := a.of[i] + a.count + b.of[i] - next[0]
				rest := new(big.Rat).Sub(x[i], level[next[0]])
				if level[other] == nil {
					level[other], next = rest, append(next, other)
				} else if level[other].Cmp(rest) != 0 {
					return false
				}
			}
		}
	}
	return true
}

// absorbed lists the terms that the fixed effects give exactly. Of more than two
// effects any two can do that.
func (m regression) absorbed() []string {
	sets := [][]grouping{m.groups()}
	if len(m.effects) > 2 {
		sets = nil
		for i, a := range m.effects {
			for _, b := range m.effects[:i] {
				sets = append(sets, []grouping{a, b})
			}
		}
	}
	out := []string{}
	for i, name := range m.names {
		x := m.exact(i)
		if slices.ContainsFunc(sets, func(g []grouping) bool { return additive(x, g) }) {
			out = append(out, name)
		}
	}
	return out
}

// together is one group of all rows.
func together(n int) grouping { return grouping{"(intercept)", make([]int, n), 1} }

// explained is the part of a sum of products that the means of the groups have.
func explained(x, y []*big.Rat, g grouping) *big.Rat {
	a, b, sizes := make([]big.Rat, g.count), make([]big.Rat, g.count), make([]int64, g.count)
	for i, n := range g.of {
		a[n].Add(&a[n], x[i])
		b[n].Add(&b[n], y[i])
		sizes[n]++
	}
	out := new(big.Rat)
	for n := range a {
		product := new(big.Rat).Mul(&a[n], &b[n])
		out.Add(out, product.Quo(product, big.NewRat(sizes[n], 1)))
	}
	return out
}

func inner(x, y []*big.Rat) *big.Rat {
	out := new(big.Rat)
	for i, v := range x {
		out.Add(out, new(big.Rat).Mul(v, y[i]))
	}
	return out
}

// maxProof bounds the products in the proof of a zero.
const maxProof = 1e7

// vanishes proves that an estimate is exactly zero, by elimination in the normal
// equations with the term as the last one. It knows no more than one grouping.
func (s *solution) vanishes(a int) bool {
	groups, k := s.groups(), len(s.kept)
	if len(groups) > 1 || float64(len(s.keys))*float64(k*k) > maxProof {
		return false
	}
	columns := [][]*big.Rat{}
	for _, i := range append(slices.DeleteFunc(slices.Clone(s.kept), func(i int) bool { return i == s.order[a] }), s.order[a], len(s.terms)) {
		columns = append(columns, s.exact(i))
	}
	rows := make([][]*big.Rat, k)
	for i := range rows {
		for _, y := range columns {
			v := inner(columns[i], y)
			for _, g := range groups {
				v.Sub(v, explained(columns[i], y, g))
			}
			rows[i] = append(rows[i], v)
		}
	}
	for i, pivot := range rows[:k-1] {
		if pivot[i].Sign() == 0 {
			return false
		}
		for _, row := range rows[i+1:] {
			by := new(big.Rat).Quo(row[i], pivot[i])
			for j := range row {
				row[j].Sub(row[j], new(big.Rat).Mul(by, pivot[j]))
			}
		}
	}
	return rows[k-1][k-1].Sign() != 0 && rows[k-1][k].Sign() == 0
}
