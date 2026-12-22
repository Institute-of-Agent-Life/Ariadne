package design

import (
	"cmp"
	"encoding/json"
	"math"
	"math/big"
	"slices"
	"sort"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const (
	// minUnits is the fewest units a group needs for the normal approximation.
	minUnits = 10
	maxUnits = 1_000_000
)

// Assumptions are one scenario. The researcher states every one of them, since
// a value filled in for them would pass for advice. R is the ratio of assigned
// units between the groups, M the people in each unit, and Rho their
// correlation. Variance is that of a person. Without a contrast, two groups are
// compared directly.
type Assumptions struct {
	Name        string      `json:"name"`
	Basis       *refs.Ref   `json:"basis"`
	Outcome     string      `json:"outcome"`
	Sizes       string      `json:"sizes"`
	R           []int       `json:"r"`
	Approximate bool        `json:"approximate"`
	Contrast    []int       `json:"contrast"`
	M           int         `json:"m"`
	Rho         json.Number `json:"rho"`
	Variance    json.Number `json:"variance"`
	Alpha       json.Number `json:"alpha"`
	Sides       int         `json:"sides"`
	Power       json.Number `json:"power"`
	Delta       json.Number `json:"delta"`
	TeamLoss    json.Number `json:"team_loss"`
	PersonLoss  json.Number `json:"person_loss"`
	MinUnits    int         `json:"min_units"`
	MaxUnits    int         `json:"max_units"`
	Fixed       int64       `json:"fixed"`
	Team        int64       `json:"team"`
	Person      int64       `json:"person"`
	Budget      *int64      `json:"budget"`
}

// Point is one feasible size of a design. Units are analysed and Recruit adds
// the units that will be lost. A launch that takes Recruit as its ratio assigns
// exactly these numbers. Q multiplies the ratio, or is the number of all
// units when the ratio is only approximate.
type Point struct {
	Feasible    bool     `json:"feasible"`
	Method      string   `json:"method"`
	Q           *int     `json:"q"`
	Units       []int    `json:"units"`
	Recruit     []int    `json:"recruit"`
	Cost        *int64   `json:"cost"`
	Detectable  *float64 `json:"detectable"`
	MinimumCost *int64   `json:"minimum_cost"`
}

// Estimate answers both questions on one set of sizes: Forward is the smallest
// that detects the effect, Reverse the largest within the budget.
type Estimate struct {
	Name    string `json:"name"`
	Assumed bool   `json:"assumed"`
	Forward Point  `json:"forward"`
	Reverse Point  `json:"reverse"`
	Minimum Point  `json:"minimum"`
	// Formula is the multiple that the formula alone asks for.
	Formula *int   `json:"formula"`
	Limited bool   `json:"limited"`
	Choices []Note `json:"choices"`
	Notes   []Note `json:"notes"`
}

func share(n json.Number) bool {
	x, ok := exact(n)
	return ok && x.Sign() > 0 && x.Cmp(big.NewRat(1, 1)) < 0
}

// power holds checked assumptions.
type power struct {
	Assumptions
	contrast   []int
	total      int
	m          float64 // people who answer in a unit
	empty      bool    // fewer than one answers
	spread     float64 // variance of the mean of one unit
	factor     float64 // quantile of the test plus quantile of the power
	delta      float64
	kept       *big.Rat // share of units that are not lost
	unitMicros int64
}

func (a Assumptions) check() (*power, error) {
	p := &power{Assumptions: a, contrast: a.Contrast}
	whole := big.NewRat(1, 1)
	divisor := 0
	for _, r := range a.R {
		if r <= 0 || r > maxUnits {
			return nil, invalid("r")
		}
		p.total += r
		divisor = int(new(big.Int).GCD(nil, nil, big.NewInt(int64(divisor)), big.NewInt(int64(r))).Int64())
	}
	if len(a.R) < 2 || len(a.R) > maxGroups || divisor != 1 && !a.Approximate {
		return nil, invalid("r")
	}
	if p.contrast == nil && len(a.R) == 2 {
		p.contrast = []int{1, -1}
	}
	balance, used := 0, false
	for _, c := range p.contrast {
		balance, used = balance+c, used || c != 0
	}
	if len(p.contrast) != len(a.R) || balance != 0 || !used {
		return nil, invalid("contrast")
	}
	values := map[string]*big.Rat{}
	for _, n := range []struct {
		name  string
		value json.Number
	}{{"rho", a.Rho}, {"variance", a.Variance}, {"alpha", a.Alpha}, {"power", a.Power}, {"delta", a.Delta},
		{"team_loss", a.TeamLoss}, {"person_loss", a.PersonLoss}} {
		x, ok := exact(n.value)
		switch n.name {
		case "alpha", "power":
			ok = ok && share(n.value)
		case "team_loss", "person_loss":
			ok = ok && x.Sign() >= 0 && x.Cmp(whole) < 0
		case "rho":
			ok = ok && x.Sign() >= 0 && x.Cmp(whole) <= 0
		default:
			ok = ok && x.Sign() > 0
		}
		if !ok {
			return nil, invalid(n.name)
		}
		values[n.name] = x
	}
	switch {
	case a.M < 1 || a.M > maxUnits:
		return nil, invalid("m")
	case a.M == 1 && values["rho"].Sign() != 0:
		return nil, invalid("rho") // one person has nobody to correlate with
	case a.Sides != 1 && a.Sides != 2:
		return nil, invalid("sides")
	case a.MinUnits < minUnits:
		return nil, invalid("min_units")
	case a.MaxUnits < 1 || a.MaxUnits > maxUnits:
		return nil, invalid("max_units")
	case a.Budget != nil && *a.Budget < 0:
		return nil, invalid("budget")
	}
	low := new(big.Rat).Quo(values["alpha"], big.NewRat(int64(a.Sides), 1))
	if values["power"].Cmp(low) <= 0 {
		return nil, invalid("power")
	}
	var err error
	if p.unitMicros, err = sum(a.Team, [2]int64{int64(a.M), a.Person}); err == nil {
		_, err = sum(a.Fixed, [2]int64{int64(a.MaxUnits), p.unitMicros})
	}
	if err != nil {
		return nil, err
	}
	float := func(name string) float64 { f, _ := values[name].Float64(); return f }
	for _, name := range []string{"variance", "delta"} {
		if x := float(name); x < 1e-100 || x > 1e100 { // beyond, squares leave the range of a float
			return nil, invalid(name)
		}
	}
	answer := new(big.Rat).Sub(whole, values["person_loss"])
	answer.Mul(answer, big.NewRat(int64(a.M), 1))
	p.empty = answer.Cmp(whole) < 0
	p.kept = new(big.Rat).Sub(whole, values["team_loss"])
	p.m, _ = answer.Float64()
	p.spread = float("variance") * (1 + (p.m-1)*float("rho")) / p.m
	p.factor, p.delta = gap(low, values["power"]), float("delta")
	return p, nil
}

// units gives the analysed units of each group.
func (p *power) units(q int) []int {
	if p.Approximate {
		return allocate(p.R, q)
	}
	return allocate(p.R, q*p.total)
}

// allocate divides n units by a ratio. It is the only place that does, so that a
// plan and the draw of the groups give the same numbers. It hands out one unit at
// a time, each to the group that is furthest behind its share, so that no group
// shrinks as n grows.
func allocate(ratio []int, n int) []int {
	total := 0
	for _, r := range ratio {
		total += r
	}
	out, whole, left := make([]int, len(ratio)), n/total, n%total
	// Rounding each share gives the same as handing out nearly all that is left.
	rest := left
	for i, r := range ratio {
		out[i] = (2*rest*r + total) / (2 * total)
		left -= out[i]
	}
	// The unit k of group i is due at (2k-1)/ratio[i]. Ties go to the first group.
	due := func(i, k, j, l int) int { return cmp.Compare((2*k-1)*ratio[j], (2*l-1)*ratio[i]) }
	for ; left > 0; left-- {
		next := 0
		for i := range out {
			if due(i, out[i]+1, next, out[next]+1) < 0 {
				next = i
			}
		}
		out[next]++
	}
	for ; left < 0; left++ {
		last := -1
		for i := range out {
			if out[i] > 0 && (last < 0 || due(i, out[i], last, out[last]) >= 0) {
				last = i
			}
		}
		out[last]--
	}
	for i, r := range ratio {
		out[i] += whole * r
	}
	return out
}

// recruit adds the units that will be lost. An approximate ratio is kept, so a
// launch with the same ratio gives every group enough.
func (p *power) recruit(units []int) (list []int, total int) {
	for _, k := range units {
		x := new(big.Rat).Quo(big.NewRat(int64(k), 1), p.kept)
		n := new(big.Int).Add(x.Num(), new(big.Int).Sub(x.Denom(), big.NewInt(1)))
		n.Quo(n, x.Denom())
		if !n.IsInt64() || n.Int64() > maxUnits {
			return nil, maxUnits + 1
		}
		list, total = append(list, int(n.Int64())), total+int(n.Int64())
	}
	if p.Approximate {
		total = sort.Search(maxUnits+1, func(n int) bool {
			got := allocate(p.R, n)
			for i, need := range list {
				if got[i] < need {
					return false
				}
			}
			return true
		})
		list = allocate(p.R, total)
	}
	return list, total
}

// detectable is the smallest difference that this size detects.
func (p *power) detectable(q int) float64 {
	v := 0.0
	for i, k := range p.units(q) {
		v += float64(p.contrast[i]) * float64(p.contrast[i]) * p.spread / float64(k)
	}
	return p.factor * math.Sqrt(v)
}

func (p *power) cost(q int) int64 {
	_, n := p.recruit(p.units(q))
	return p.Fixed + int64(n)*p.unitMicros // check bounds the product
}

func (p *power) point(q int) Point {
	units := p.units(q)
	recruit, _ := p.recruit(units)
	cost, delta := p.cost(q), p.detectable(q)
	return Point{Feasible: true, Method: "normal", Q: &q, Units: units, Recruit: recruit, Cost: &cost, Detectable: &delta}
}

func nothing(method string, minimum *int64) Point {
	return Point{Method: method, Units: []int{}, Recruit: []int{}, MinimumCost: minimum}
}

// Estimate finds the sizes by formula. Where the formula does not hold it says
// so and gives no number.
func (a Assumptions) Estimate() (Estimate, error) {
	out := Estimate{Name: a.Name, Assumed: a.Basis == nil, Choices: []Note{}, Notes: []Note{note("normal", "")}}
	if out.Assumed {
		out.Notes = append(out.Notes, note("assumed", ""))
	}
	p, err := a.check()
	if err != nil {
		return out, err
	}
	if !one(a.Outcome, "continuous", "binary", "count", "other") {
		return out, invalid("outcome")
	}
	if !one(a.Sizes, "equal", "unequal") {
		return out, invalid("sizes")
	}
	if out.Limited = p.unitMicros > 0; !out.Limited {
		out.Notes = append(out.Notes, note("cost_free", ""))
	}
	// Fewer than one answer a unit leaves units empty, which the formula ignores.
	covered := a.Outcome == "continuous" && a.Sizes == "equal" && !p.empty
	// Every quantity below moves one way as q grows.
	last := sort.Search(a.MaxUnits+1, func(q int) bool { _, n := p.recruit(p.units(q)); return n > a.MaxUnits }) - 1
	first := 1 + sort.Search(last, func(q int) bool {
		return slices.Min(p.units(q+1)) >= a.MinUnits // at least ten, so degrees of freedom remain
	})
	if !covered || first > last {
		none := nothing("needs_simulation", nil)
		out.Forward, out.Reverse, out.Minimum = none, none, none
		out.Notes = append(out.Notes[1:], note("needs_simulation", ""))
		return out, nil
	}
	if a.Approximate {
		out.Notes = append(out.Notes, note("approximate", ""))
	}
	out.Minimum = p.point(first)
	enough := func(q int) bool { return p.detectable(q) <= p.delta }
	if x := math.Ceil(math.Pow(p.detectable(1)/p.delta, 2)); !a.Approximate && x <= 1e15 {
		n := int(x)
		out.Formula = &n
		if n < first {
			out.Choices = append(out.Choices, note("minimum", ""), note("simulation", ""))
		}
	}
	forward := first + sort.Search(last-first+1, func(i int) bool { return enough(first + i) })
	out.Forward = nothing("infeasible", out.Minimum.Cost)
	if forward <= last {
		out.Forward = p.point(forward)
	}
	budget := a.Budget
	if budget == nil {
		budget = out.Forward.Cost
	}
	out.Reverse = nothing("infeasible", out.Minimum.Cost)
	if budget != nil {
		if i := sort.Search(last-first+1, func(i int) bool { return p.cost(first+i) > *budget }); i > 0 {
			out.Reverse = p.point(first + i - 1)
		}
	}
	return out, nil
}

// gap is the distance between two quantiles of the normal distribution.
func gap(low, high *big.Rat) float64 {
	z := quantile(low)
	d := quantile(high) - z
	if d*(1+math.Abs(z)) >= 1 {
		return d
	}
	// Subtracting two close quantiles cancels. Their distance d solves
	// high - low = density(z) * integral of exp(-z*t-t*t/2) from 0 to d.
	want := math.Exp(logarithm(new(big.Rat).Sub(high, low)) + z*z/2 + math.Log(2*math.Pi)/2)
	d = want
	for range 50 {
		area := 0.0
		for i, x := range nodes {
			for _, t := range [2]float64{d / 2 * (1 - x), d / 2 * (1 + x)} {
				area += weights[i] * d / 2 * math.Exp(-t*(z+t/2))
			}
		}
		step := (area - want) * math.Exp(d*(z+d/2))
		if d -= step; math.Abs(step) <= 1e-15*d {
			break
		}
	}
	return d
}

// Nodes and weights of the Gauss-Legendre rule with ten points.
var (
	nodes   = []float64{0.14887433898163122, 0.4333953941292472, 0.6794095682990244, 0.8650633666889845, 0.9739065285171717}
	weights = []float64{0.29552422471475287, 0.26926671930999635, 0.21908636251598204, 0.1494513491505806, 0.06667134430868814}
)

// logarithm also takes numbers that are too small for a float.
func logarithm(x *big.Rat) float64 {
	part := new(big.Float).SetPrec(64).SetRat(x)
	exponent := part.MantExp(part)
	f, _ := part.Float64()
	return math.Log(f) + float64(exponent)*math.Ln2
}

// quantile is a point of the normal distribution. Only half of it is computed,
// so that a tail always keeps its digits.
func quantile(p *big.Rat) float64 {
	t := new(big.Rat).Sub(big.NewRat(1, 1), new(big.Rat).Mul(big.NewRat(2, 1), p))
	if t.Sign() < 0 {
		return -quantile(new(big.Rat).Sub(big.NewRat(1, 1), p))
	}
	x, _ := t.Float64()
	if x < 0.9 {
		return -math.Sqrt2 * math.Erfinv(x)
	}
	// Near one, x has lost the digits of a small p. Newton's method on the
	// logarithm of the tail brings them back.
	want := logarithm(p)
	z := math.Sqrt(-2 * want)
	for range 50 {
		// The continued fraction of the tail over the density, from its far end.
		ratio := z
		for k := 200.0; k > 0; k-- {
			ratio = z + k/ratio
		}
		step := (-z*z/2 - math.Log(2*math.Pi)/2 - math.Log(ratio) - want) / ratio
		if z += step; math.Abs(step) <= 1e-16*z {
			break
		}
	}
	return -z
}

// PowerPage shows the scenarios side by side, with what simulations found for
// an analysis of the same design.
type PowerPage struct {
	Groups     []string    `json:"groups"`
	Estimates  []Estimate  `json:"estimates"`
	Simulation *SimSummary `json:"simulation"`
}

// Power estimates every scenario for a stored design. A ratio and a contrast
// follow the groups as the design lists them.
func (s *Store) Power(design refs.Ref, list []Assumptions, result *refs.Ref) (PowerPage, error) {
	out := PowerPage{Estimates: []Estimate{}}
	err := s.Read(design.Study, func(r *Reader) error {
		d, err := r.Design(design)
		if err != nil {
			return err
		}
		layout, err := d.Layout()
		if err != nil {
			return err
		}
		out.Groups = layout.ids()
		if d.Allocation == nil {
			return invalid("allocation") // nobody knows what the units are
		}
		for _, a := range list {
			if len(a.R) != len(layout.Kept()) {
				return invalid("r")
			}
			if !d.Allocation.Nested && a.M != 1 {
				return invalid("m") // each person is a unit
			}
			if a.Basis != nil {
				if _, err := r.Resolve(*a.Basis); err != nil {
					return err
				}
			}
			e, err := a.Estimate()
			if err != nil {
				return err
			}
			out.Estimates = append(out.Estimates, e)
		}
		return nil
	})
	if err != nil || result == nil {
		return out, err
	}
	sim, err := s.simulation(design, *result)
	if err == nil {
		out.Simulation = &sim
	}
	return out, err
}
