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

// plainest is the simplest fraction next to a number, times a power of ten, since
// units differ by those. It is nil outside the range of numbers.
func plainest(x float64) *big.Rat {
	if !normal(x) {
		return nil
	}
	unit, _ := rational("1e" + strconv.Itoa(int(math.Floor(math.Log10(math.Abs(x))))))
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
			return out.Mul(out, unit)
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

// together is one group of all rows.
func together(n int) grouping { return grouping{"(intercept)", make([]int, n), 1} }

// explained is the part of the sum of squares that the means of the groups have.
func explained(x []*big.Rat, g grouping) *big.Rat {
	sums, sizes := make([]big.Rat, g.count), make([]int64, g.count)
	for i, n := range g.of {
		sums[n].Add(&sums[n], x[i])
		sizes[n]++
	}
	out := new(big.Rat)
	for n := range sums {
		square := new(big.Rat).Mul(&sums[n], &sums[n])
		out.Add(out, square.Quo(square, big.NewRat(sizes[n], 1)))
	}
	return out
}
