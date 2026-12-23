package simulate

import (
	"math"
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

// manyDF is where Student's t is taken from the normal distribution. The beta
// function loses digits from there on, while the terms in 1/df and 1/df² of the
// expansion of Cornish and Fisher leave out less than 1e-10.
const manyDF = 1e5

// fewDF is where the tail is too long for a number to reach its end. No estimate
// decides anything below it.
const fewDF = 0.01

// critical is the value that a statistic exceeds with probability alpha. No
// degrees of freedom mean the normal distribution.
func critical(alpha float64, df *float64) float64 {
	if alpha > 0.5 {
		return -critical(1-alpha, df)
	}
	if df != nil && *df < fewDF {
		return math.Inf(1)
	}
	if df != nil && *df > manyDF {
		z := critical(alpha, nil)
		return z + z*(z*z+1)/(4**df) + z*((5*z*z+16)*z*z+3)/(96**df**df)
	}
	tail := func(t float64) float64 { return math.Erfc(t/math.Sqrt2) / 2 }
	if df != nil {
		tail = func(t float64) float64 { return beta(*df/2, 0.5, *df/(*df+t*t)) / 2 }
	}
	high := 1.0
	for tail(high) > alpha {
		high *= 2
	}
	return root(func(t float64) float64 { return -tail(t) }, -alpha, 0, high)
}

// classify gives the sign of an estimate, and nothing when it is undecided.
// Within the bounds of equivalence it is zero, whatever else it is.
func (q quantiles) classify(t Term, alpha float64, direction string, bounds *[2]float64) string {
	if bounds != nil {
		z := q.critical(alpha, t.DF) * t.SE
		if t.Estimate-bounds[0] >= z && bounds[1]-t.Estimate >= z {
			return "0"
		}
	}
	switch direction {
	case "positive", "negative":
		sign, side := "+", 1.0
		if direction == "negative" {
			sign, side = "-", -1
		}
		if side*t.Estimate >= q.critical(alpha, t.DF)*t.SE {
			return sign
		}
		return ""
	}
	if math.Abs(t.Estimate) < q.critical(alpha/2, t.DF)*t.SE {
		return ""
	}
	if t.Estimate > 0 {
		return "+"
	}
	return "-"
}
