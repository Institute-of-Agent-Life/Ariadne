package causal

import (
	"maps"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Independence compares two measures. Yes only means that they are not one
// measurement: it says nothing about discriminant validity.
type Independence struct {
	State string `json:"state"` // yes, no or unknown
	Basis string `json:"basis"`
	N     int    `json:"n"` // the units that both have
}

const (
	Yes = "yes"
	No  = "no"
	// fewest is the number of common units below which any two columns may
	// happen to be a line.
	fewest = 10
)

// Independent compares two stored measures.
func (s *Store) Independent(study refs.Study, a, b refs.Ref) (out Independence, err error) {
	err = s.read(study, func(r *reader) error {
		x, err := load[Measure](r, "measure", a)
		if err != nil {
			return err
		}
		y, err := load[Measure](r, "measure", b)
		if err == nil {
			out, err = r.independent(x, y)
		}
		return err
	})
	return out, err
}

func (r *reader) independent(a, b Measure) (Independence, error) {
	if x, y := a.Column, b.Column; x != nil && y != nil && x.File == y.File && x.SHA256 == y.SHA256 && x.Column == y.Column {
		return Independence{No, "same_column", 0}, nil
	}
	if a.Scale != nil && b.Scale != nil {
		if slices.ContainsFunc(a.Scale.Items, func(s string) bool {
			return slices.ContainsFunc(b.Scale.Items, func(t string) bool { return plain(s) == plain(t) })
		}) {
			return Independence{No, "shared_items", 0}, nil
		}
	}
	for _, m := range []Measure{a, b} {
		if m.Column == nil {
			continue
		}
		// A run in quarantine takes its values away, and nothing else.
		if _, err := r.run(m.Column.Run); err != nil {
			return Independence{Unknown, "run_unavailable", 0}, nil
		}
	}
	x, err := r.measured(a)
	if err != nil {
		return Independence{}, err
	}
	y, err := r.measured(b)
	if err != nil {
		return Independence{}, err
	}
	if x == nil || y == nil {
		return Independence{Unknown, "no_key", 0}, nil
	}
	out := compare(x, y)
	if out.State == Yes && (a.Scale == nil || b.Scale == nil || len(a.Scale.Items) == 0 || len(b.Scale.Items) == 0) {
		out.State, out.Basis = Unknown, "items_unknown"
	}
	return out, nil
}

func (r *reader) measured(m Measure) (map[string]string, error) {
	if m.Column == nil {
		return nil, nil
	}
	run, err := r.run(m.Column.Run)
	if err != nil {
		return nil, err
	}
	c := *m.Column
	if c.Source.Kind != "unit" {
		return run.values(&c)
	}
	// Multiplied as the decimals that they are, the cells are not rounded.
	c.Source.Kind = "column"
	all, err := run.values(&c)
	by := decimal(strconv.FormatFloat(c.Source.Scale, 'g', -1, 64))
	for k, cell := range all {
		if _, ok := number(cell); !ok {
			continue // decimal also reads fractions, which a script would not
		}
		if x := decimal(cell); x != nil {
			n, _ := x.Mul(x, by).FloatPrec()
			all[k] = x.FloatString(n)
		}
	}
	return all, err
}

// compare aligns two columns by unit, whatever the order of their rows.
func compare(x, y map[string]string) Independence {
	var a, b []float64
	cells := [2][]string{}
	same, numeric, tiny, n := true, true, false, 0
	for _, k := range slices.Sorted(maps.Keys(x)) {
		v, w := x[k], y[k]
		if v == "" || w == "" {
			continue
		}
		p, ok := number(v)
		q, too := number(w)
		n, numeric, tiny = n+1, numeric && ok && too, tiny || faint(p, v) || faint(q, w)
		// Cells that a float tells apart are not the same number.
		same = same && (v == w || ok && too && p == q && alike(v, w))
		a, b, cells = append(a, p), append(b, q), [2][]string{append(cells[0], v), append(cells[1], w)}
	}
	switch {
	case n < fewest:
		return Independence{Unknown, "few_units", n}
	case same:
		return Independence{No, "same_values", n}
	case !numeric:
		return Independence{Unknown, "not_numeric", n}
	}
	a, noise := centered(a)
	b, more := centered(b)
	if !tiny && a != nil && b != nil {
		u, v := norm(a), norm(b)
		scale(a, 1/u)
		scale(b, 1/v)
		if dot(a, b) < 0 {
			scale(b, -1)
		}
		// Half the square of this distance is what the correlation lacks to one.
		// Taking the correlation from one would lose it.
		if gap(a, b) > math.Sqrt(2*1e-12)+noise/u+more/v {
			return Independence{Yes, "distinct", n}
		}
	}
	state, basis := line(cells[0], cells[1])
	return Independence{state, basis, n}
}

// alike says whether two cells are one number, however it is written.
func alike(a, b string) bool {
	x, y := decimal(a), decimal(b)
	return x != nil && y != nil && x.Cmp(y) == 0
}

// faint says whether a cell is too close to zero for the relative precision of
// a float, which the comparison of floats counts on.
func faint(x float64, cell string) bool {
	if math.Abs(x) >= 0x1p-1022 {
		return false
	}
	exact := decimal(cell)
	return x != 0 || exact == nil || exact.Sign() != 0
}

// line compares the very decimals of two columns that look like one as floats.
// They are a line when the correlation is within 1e-12 of one.
func line(a, b []string) (state, basis string) {
	x, y := integers(a), integers(b)
	if x == nil || y == nil {
		return Unknown, "rounding"
	}
	of := func(u, v []*big.Int) *big.Int { // the covariance, n² times
		s, su, sv := new(big.Int), new(big.Int), new(big.Int)
		for i := range u {
			s.Add(s, new(big.Int).Mul(u[i], v[i]))
			su.Add(su, u[i])
			sv.Add(sv, v[i])
		}
		return s.Sub(s.Mul(s, big.NewInt(int64(len(u)))), su.Mul(su, sv))
	}
	xx, yy, xy := of(x, x), of(y, y), of(x, y)
	if xx.Sign() == 0 || yy.Sign() == 0 {
		return Unknown, "constant"
	}
	whole, least := big.NewInt(1e12), big.NewInt(1e12-1)
	got, want := xy.Mul(xy, whole), new(big.Int).Mul(xx, yy)
	if got.Mul(got, got).Cmp(want.Mul(want, least.Mul(least, least))) >= 0 {
		return No, "linear"
	}
	return Yes, "distinct"
}

// decimal reads the very number in a cell. One with an absurd exponent, which
// would take for ever, gives nothing.
func decimal(cell string) *big.Rat {
	if i := strings.IndexAny(cell, "eEpP"); i >= 0 {
		if e, err := strconv.Atoi(cell[i+1:]); err != nil || max(e, -e) > 1000 {
			return nil
		}
	}
	x, ok := new(big.Rat).SetString(cell)
	if !ok {
		return nil
	}
	return x
}

// integers multiplies the cells of a column by one number that makes all of them
// whole.
func integers(cells []string) []*big.Int {
	all, by := []*big.Rat{}, big.NewInt(1)
	for _, c := range cells {
		x := decimal(c)
		if x == nil {
			return nil
		}
		rest := new(big.Int).Quo(x.Denom(), new(big.Int).GCD(nil, nil, by, x.Denom()))
		all, by = append(all, x), new(big.Int).Mul(by, rest)
	}
	out := []*big.Int{}
	for _, x := range all {
		n := new(big.Int).Quo(by, x.Denom())
		out = append(out, n.Mul(n, x.Num()))
	}
	return out
}

// plain drops case, width, spaces and punctuation from the text of an item.
func plain(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= 0xFF01 && c <= 0xFF5E {
			c -= 0xFEE0
		}
		if !unicode.IsLetter(c) && !unicode.IsNumber(c) {
			return -1
		}
		return unicode.ToLower(c)
	}, s)
}
