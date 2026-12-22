package explain

import (
	"math"
	"slices"
)

// The numbers behind each judgment here.
const (
	settled    = 1e-12 // a column counts as demeaned when what is left to remove is below this part of it
	sweeps     = 10000 // passes over the fixed effects, if rounding is not reached before
	negligible = 1e-10 // what is left of a column counts only above this part of it
	epsilon    = 0x1p-52
)

// sum adds with the rounding errors carried along (Neumaier), in the order given.
type sum struct{ total, lost float64 }

func (s *sum) add(x float64) {
	t := s.total + x
	if math.Abs(s.total) >= math.Abs(x) {
		s.lost += s.total - t + x
	} else {
		s.lost += x - t + s.total
	}
	s.total = t
}
func (s *sum) value() float64 { return s.total + s.lost }

func dot(a, b []float64) float64 {
	var s sum
	for i, x := range a {
		p := x * b[i]
		s.add(p)
		s.lost += math.FMA(x, b[i], -p)
	}
	return s.value()
}
func norm(x []float64) float64 { return math.Sqrt(dot(x, x)) }
func largest(x []float64) float64 {
	m := 0.
	for _, v := range x {
		m = max(m, math.Abs(v))
	}
	return m
}

// less subtracts h times y from x in place.
func less(x []float64, h float64, y []float64) {
	for i, v := range y {
		x[i] = math.FMA(-h, v, x[i])
	}
}
func scaled(x []float64, by float64) []float64 {
	out := make([]float64, len(x))
	for i, v := range x {
		out[i] = v * by
	}
	return out
}
func shifted(x []float64, exp int) []float64 {
	out := make([]float64, len(x))
	for i, v := range x {
		out[i] = math.Ldexp(v, exp)
	}
	return out
}
func exponent(x []float64) int {
	_, e := math.Frexp(largest(x))
	return e
}

// grouping gives each row the number of its group.
type grouping struct {
	name  string
	of    []int
	count int
}

func groupBy(name string, labels []string) grouping {
	g := grouping{name: name}
	number := map[string]int{}
	for _, l := range labels {
		n, ok := number[l]
		if !ok {
			n = len(number)
			number[l] = n
		}
		g.of = append(g.of, n)
	}
	g.count = len(number)
	return g
}

// rows keeps some rows, and numbers the groups that are left anew.
func (g grouping) rows(keep []int) grouping {
	out := grouping{name: g.name}
	number := map[int]int{}
	for _, i := range keep {
		n, ok := number[g.of[i]]
		if !ok {
			n = len(number)
			number[g.of[i]] = n
		}
		out.of = append(out.of, n)
	}
	out.count = len(number)
	return out
}

// offsets subtracts the mean of each group and returns the largest of them.
func (g grouping) offsets(x []float64) float64 {
	sums, sizes := make([]sum, g.count), make([]float64, g.count)
	for i, n := range g.of {
		sums[n].add(x[i])
		sizes[n]++
	}
	step := 0.
	means := make([]float64, g.count)
	for n := range sums {
		means[n] = sums[n].value() / sizes[n]
		step = max(step, math.Abs(means[n]))
	}
	for i, n := range g.of {
		x[i] -= means[n]
	}
	return step
}

// column is a variable in units of 2^exp, in which no entry exceeds one. noise
// bounds the error of an entry.
type column struct {
	x      []float64
	exp    int
	noise  float64
	passes int // over the fixed effects
}

// newColumn scales by powers of two only, which loses nothing. A shift makes the
// column relative to its mean, by way of one of its own values: the difference of
// two stored numbers keeps its digits where the mean of large ones does not.
// What is no more than the rounding of the stored numbers is no variation.
func newColumn(x []float64, shift bool) column {
	c := column{exp: exponent(x)}
	c.x = shifted(x, -c.exp)
	stored := epsilon
	if !slices.ContainsFunc(x, func(v float64) bool { return v != math.Trunc(v) || math.Abs(v) > 1<<53 }) {
		stored = 0 // whole numbers are stored as they are
	}
	if shift {
		var s sum
		middle := slices.Sorted(slices.Values(c.x))[len(x)/2]
		for i := range c.x {
			c.x[i] -= middle
		}
		for _, v := range c.x {
			s.add(v)
		}
		mean := s.value() / float64(len(x))
		for i := range c.x {
			c.x[i] -= mean
		}
	}
	if largest(c.x) <= 2*stored {
		clear(c.x)
		return c
	}
	e := exponent(c.x)
	c.x = shifted(c.x, -e)
	c.exp += e
	c.noise = math.Ldexp(stored, -e) + 4*epsilon
	return c
}

// within removes the groups from a column by alternating over them. The error
// that is left is estimated from how fast the steps shrink, because a small step
// alone does not show that little remains.
func (c column) within(groups []grouping) (column, error) {
	c.x = slices.Clone(c.x)
	if len(groups) == 0 {
		return c, nil
	}
	last, left := math.Inf(1), math.Inf(1)
	for range sweeps {
		c.passes++
		step := 0.
		for _, g := range groups {
			step = max(step, g.offsets(c.x))
		}
		rate := min(step/last, 1-1./sweeps)
		if left = step / (1 - rate); step <= 4*epsilon || left <= 4*epsilon {
			break
		}
		last = step
	}
	if left <= settled {
		c.noise += left
		return c, nil
	}
	return c, &Error{Code: "not_converged", Fields: names(groups)}
}

func names(groups []grouping) []string {
	out := []string{}
	for _, g := range groups {
		out = append(out, g.name)
	}
	return out
}

type verdict int

const (
	nothing verdict = iota
	unclear
	something
)

// judge says whether a remainder is there at all. Sizes are parts of the column
// that it is left of. Between the noise and the tolerance nobody can tell, nor
// when the noise itself is large.
func judge(size, noise float64) verdict {
	switch {
	case size > max(negligible, noise):
		return something
	case size <= noise && noise <= 1e-4:
		return nothing
	}
	return unclear
}

// vector is a column of length one, by its coordinates, with the error of its length.
type vector struct {
	at    []float64
	noise float64
}

// coordinates writes vectors by an orthonormal basis of what they span. All that
// follows then works on a few numbers for each.
func coordinates(list [][]float64) (basis, at [][]float64) {
	for _, x := range list {
		r, c := slices.Clone(x), make([]float64, len(list))
		reduce := func(c []float64) {
			for range 2 {
				for i, q := range basis {
					h := dot(q, r)
					less(r, h, q)
					c[i] += h
				}
			}
		}
		reduce(c)
		if n := norm(r); n > 0 {
			// Orthogonal once more at its new length, or it was only rounding.
			r = scaled(r, 1/n)
			reduce(make([]float64, len(list)))
			if again := norm(r); again > .5 {
				c[len(basis)] = n * again
				basis = append(basis, scaled(r, 1/again))
			}
		}
		at = append(at, c)
	}
	return basis, at
}

// axis is a direction of the space that some vectors span. from has the
// combination of the vectors that gives it.
type axis struct {
	vector
	from []float64
}

// axes orthogonalises with the longest remainder first.
func axes(set []vector) []axis {
	work := []axis{}
	for i, v := range set {
		from := make([]float64, len(set))
		from[i] = 1
		work = append(work, axis{vector{slices.Clone(v.at), v.noise}, from})
	}
	out := []axis{}
	for {
		best, size := -1, 0.
		for i, w := range work {
			if n := norm(w.at); n > size && judge(n, w.noise) == something {
				best, size = i, n
			}
		}
		if best < 0 {
			return out
		}
		w := work[best]
		q := axis{vector{scaled(w.at, 1/size), w.noise / size}, scaled(w.from, 1/size)}
		out = append(out, q)
		work = slices.Delete(work, best, best+1)
		for i := range work {
			for range 2 {
				h := dot(q.at, work[i].at)
				less(work[i].at, h, q.at)
				less(work[i].from, h, q.from)
				work[i].noise += math.Abs(h) * q.noise
			}
		}
	}
}

// beyond is the length that a vector has outside the span of others, with its
// error. Judged, it is the one test of whether a term can be told apart from the
// rest.
func beyond(v vector, others []vector) (size, noise float64) {
	r := slices.Clone(v.at)
	noise = v.noise
	for _, q := range axes(others) {
		for range 2 {
			h := dot(q.at, r)
			less(r, h, q.at)
			noise += math.Abs(h) * q.noise
		}
	}
	return norm(r), noise
}

func without[T any](list []T, i int) []T { return slices.Delete(slices.Clone(list), i, i+1) }
