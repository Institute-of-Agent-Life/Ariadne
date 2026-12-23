package causal

import (
	"math"
	"slices"
	"strconv"
)

// number reads a cell. One that is not finite says nothing.
func number(s string) (float64, bool) {
	x, err := strconv.ParseFloat(s, 64)
	return x, err == nil && !math.IsInf(x, 0) && !math.IsNaN(x)
}

// centered takes the mean of a column out and scales its largest value to one. It
// goes by way of the first value, so that a large common part cannot swallow
// the differences. Noise is the length that the rounding of the cells alone can
// have. A constant gives nothing.
func centered(x []float64) (out []float64, noise float64) {
	_, exp := math.Frexp(peak(x))
	mean := 0.0
	for _, v := range x {
		d := math.Ldexp(v, -exp) - math.Ldexp(x[0], -exp)
		out, mean = append(out, d), mean+d/float64(len(x))
	}
	if peak(out) == 0 {
		return nil, 0
	}
	for i := range out {
		out[i] -= mean
	}
	top := peak(out)
	scale(out, 1/top)
	return out, 0x1p-52 * math.Sqrt(float64(len(x))) / top
}

func peak(x []float64) (top float64) {
	for _, v := range x {
		top = max(top, math.Abs(v))
	}
	return top
}

func scale(x []float64, by float64) {
	for i := range x {
		x[i] *= by
	}
}

func dot(a, b []float64) (s float64) {
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}

func norm(a []float64) float64 { return math.Sqrt(dot(a, a)) }

// gap is the length of a-b.
func gap(a, b []float64) float64 {
	s := 0.0
	for i := range a {
		s += (a[i] - b[i]) * (a[i] - b[i])
	}
	return math.Sqrt(s)
}

// grouping says which group each unit is in, and how many are in each.
type grouping struct {
	of   []int
	size []float64
}

func grouped(names []string) (g grouping) {
	seen := map[string]int{}
	for _, name := range names {
		i, ok := seen[name]
		if !ok {
			i = len(seen)
			seen[name], g.size = i, append(g.size, 0)
		}
		g.of = append(g.of, i)
		g.size[i]++
	}
	return g
}

// tolerance is the part of a column below which nothing is left of it.
const tolerance = 1e-10

// demean takes the means of every grouping out by turns, until the steps that are
// still to come cannot matter either. Where the groups hang together only by a
// long chain the steps are small and go on for long. Then there is no answer.
func demean(x []float64, groups []grouping) bool {
	size, last := norm(x), math.Inf(1)
	before := slices.Clone(x)
	for range 10000 {
		for _, g := range groups {
			mean := make([]float64, len(g.size))
			for i, k := range g.of {
				mean[k] += x[i] / g.size[k]
			}
			for i, k := range g.of {
				x[i] -= mean[k]
			}
		}
		step := gap(before, x)
		if len(groups) == 1 || step == 0 || step <= 1e-14*size && step <= 1e-12*size*(1-step/last) {
			return true
		}
		copy(before, x)
		last = step
	}
	return false
}

// dependent runs a QR decomposition with column pivoting on columns of length
// one. It names the columns of one linear dependency, or none at full rank.
func dependent(columns [][]float64, tolerance float64) []int {
	left := []int{}
	work := [][]float64{}
	for i, c := range columns {
		left, work = append(left, i), append(work, slices.Clone(c))
	}
	var chosen []int
	var basis [][]float64
	for len(left) > 0 {
		at := 0
		for i := range left {
			if norm(work[left[i]]) > norm(work[left[at]]) {
				at = i
			}
		}
		j := left[at]
		size := norm(work[j])
		if size <= tolerance {
			return partners(columns, chosen, basis, j)
		}
		q := work[j]
		scale(q, 1/size)
		chosen, basis, left = append(chosen, j), append(basis, q), slices.Delete(left, at, at+1)
		for _, k := range left {
			c := dot(q, work[k])
			for i := range q {
				work[k][i] -= c * q[i]
			}
		}
	}
	return nil
}

// partners solves for the combination of the chosen columns that gives column j.
func partners(columns [][]float64, chosen []int, basis [][]float64, j int) []int {
	out, rest := []int{j}, slices.Clone(columns[j])
	for i := len(chosen) - 1; i >= 0; i-- {
		c := dot(basis[i], rest) / dot(basis[i], columns[chosen[i]])
		if math.Abs(c) <= 1e-8 {
			continue
		}
		out = append(out, chosen[i])
		for k := range rest {
			rest[k] -= c * columns[chosen[i]][k]
		}
	}
	slices.Sort(out)
	return out
}
