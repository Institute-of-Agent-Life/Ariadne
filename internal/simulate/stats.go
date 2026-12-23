package simulate

import (
	"math"
	"math/big"
)

// beta is the regularized incomplete beta function, by the continued fraction of
// Lentz. The tails of the binomial and of Student's t are values of it.
func beta(a, b, x float64) float64 {
	switch {
	case x <= 0:
		return 0
	case x >= 1:
		return 1
	case x > (a+1)/(a+b+2):
		return 1 - beta(b, a, 1-x)
	}
	const tiny = 1e-300
	safe := func(v float64) float64 {
		if math.Abs(v) < tiny {
			return tiny
		}
		return v
	}
	c, d := 1.0, 1/safe(1-(a+b)*x/(a+1))
	value := d
	for i := 1.0; i <= 10000; i++ {
		z := a + 2*i
		last := value
		for _, k := range [2]float64{i * (b - i) * x / ((z - 1) * z), -(a + i) * (a + b + i) * x / (z * (z + 1))} {
			d = 1 / safe(1+k*d)
			c = safe(1 + k/c)
			value *= c * d
		}
		if math.Abs(value-last) < 1e-16*math.Abs(value) {
			break
		}
	}
	lg := func(v float64) float64 { l, _ := math.Lgamma(v); return l }
	return value * math.Exp(lg(a+b)-lg(a)-lg(b)+a*math.Log(x)+b*math.Log1p(-x)) / a
}

// root finds where a function that never falls reaches a value.
func root(f func(float64) float64, target, low, high float64) float64 {
	for range 200 {
		mid := low + (high-low)/2
		if mid <= low || mid >= high {
			break
		}
		if f(mid) < target {
			low = mid
		} else {
			high = mid
		}
	}
	return low + (high-low)/2
}

// interval is the 99% interval of Clopper and Pearson for a share of k in n.
func interval(k, n int) [2]float64 {
	if n == 0 {
		return [2]float64{0, 1}
	}
	least := func(k int) float64 {
		if k == 0 {
			return 0
		}
		return root(func(p float64) float64 { return beta(float64(k), float64(n-k+1), p) }, 0.005, 0, 1)
	}
	return [2]float64{least(k), 1 - least(n-k)}
}

// quantiles remembers the critical values, which most replicates share.
type quantiles map[[2]float64]float64

func (q quantiles) critical(alpha float64, df *float64) float64 {
	key := [2]float64{alpha, 0}
	if df != nil {
		key[1] = *df
	}
	v, ok := q[key]
	if !ok {
		v = critical(alpha, df)
		q[key] = v
	}
	return v
}

// Critical values are worked out for fewDF degrees of freedom and more, and for
// tails of at least minAlpha/2. There they were compared with sums of the series
// of the beta function in 80 digits, for 18 numbers of degrees of freedom and
// tails up to the last number below 0.5. All agree to within 1e-10 of their size.
//
// With fewer degrees of freedom a critical value soon has more than 150 digits
// before the point, and its square is no number any more: for 0.009 the one of 0.025
// is 1.7e143. Such a replicate gives no estimate, and a plan with a smaller level
// is refused. Above manyDF the beta function loses digits, while the terms in 1/df
// and 1/df² of the expansion of Cornish and Fisher leave out less than 1e-10.
const (
	minAlpha = 1e-12
	fewDF    = 0.1
	manyDF   = 1e5
)

// critical is the value that a statistic exceeds with probability alpha. No
// degrees of freedom mean the normal distribution.
func critical(alpha float64, df *float64) float64 {
	if alpha > 0.5 {
		return -critical(1-alpha, df)
	}
	if alpha == 0.5 {
		return 0
	}
	if df != nil && *df > manyDF {
		z := critical(alpha, nil)
		return z + z*(z*z+1)/(4**df) + z*((5*z*z+16)*z*z+3)/(96**df**df)
	}
	reach, target := func(t float64) float64 { return -math.Erfc(t/math.Sqrt2) / 2 }, -alpha
	if df != nil {
		reach = func(t float64) float64 { return -beta(*df/2, 0.5, *df/(*df+t*t)) / 2 }
	}
	// Near one half a tail says little about a value, but what lies between the value
	// and its negative does.
	if alpha > 0.25 {
		reach, target = func(t float64) float64 { return math.Erf(t / math.Sqrt2) }, 1-2*alpha
		if df != nil {
			reach = func(t float64) float64 { return beta(0.5, *df/2, t*t/(*df+t*t)) }
		}
	}
	high := 1.0
	for reach(high) < target {
		high *= 2
	}
	return root(reach, target, 0, high)
}

// classify gives the sign of an estimate, and nothing when it is undecided.
// Within the bounds of equivalence it is zero, whatever else it is.
func (q quantiles) classify(t Term, alpha float64, direction string, bounds *[2]float64) string {
	if bounds != nil {
		z := q.critical(alpha, t.DF)
		if reaches(t.Estimate, bounds[0], z, t.SE) && reaches(-t.Estimate, -bounds[1], z, t.SE) {
			return "0"
		}
	}
	switch direction {
	case "positive", "negative":
		sign, side := "+", 1.0
		if direction == "negative" {
			sign, side = "-", -1
		}
		if reaches(side*t.Estimate, 0, q.critical(alpha, t.DF), t.SE) {
			return sign
		}
		return ""
	}
	if !reaches(math.Abs(t.Estimate), 0, q.critical(alpha/2, t.DF), t.SE) {
		return ""
	}
	if t.Estimate > 0 {
		return "+"
	}
	return "-"
}

// whole takes a number into arithmetic that rounds nothing. The bits suffice for
// the square of a sum of all estimates, whatever numbers these are.
func whole(x float64) *big.Float { return new(big.Float).SetPrec(5000).SetFloat64(x) }

// reaches reports whether an estimate lies at least so many standard errors above
// a bound. Their product may be too small for a float.
func reaches(estimate, bound, errors, se float64) bool {
	z := whole(errors)
	return whole(estimate).Cmp(z.Add(z.Mul(z, whole(se)), whole(bound))) >= 0
}

// deviation gives the mean difference of two or more estimates from the truth with
// its standard error, and whether it is within three of them. The answer and both
// numbers are the same in any order of the estimates.
func deviation(estimates []float64, truth float64) (mean, se float64, within bool) {
	n, sum, squares := whole(float64(len(estimates))), whole(0), whole(0)
	for _, e := range estimates {
		d := whole(e)
		d.Sub(d, whole(truth))
		sum.Add(sum, d)
		squares.Add(squares, d.Mul(d, d))
	}
	less := whole(float64(len(estimates) - 1))
	square := whole(0).Mul(sum, sum)
	spread := squares.Sub(squares.Mul(squares, n), square) // of the mean, by n²(n-1)
	within = square.Mul(square, less).Cmp(whole(0).Mul(spread, whole(9))) <= 0
	short := func() *big.Float { return new(big.Float).SetPrec(100) }
	mean, _ = short().Quo(sum, n).Float64()
	variance := short().Quo(spread, less.Mul(less, n.Mul(n, n)))
	se, _ = variance.Sqrt(variance).Float64()
	return mean, se, within
}
