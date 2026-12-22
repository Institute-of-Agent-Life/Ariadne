package causal

import (
	"maps"
	"math"
	"slices"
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
	return run.values(m.Column)
}

// compare aligns two columns by unit, whatever the order of their rows.
func compare(x, y map[string]string) Independence {
	var a, b []float64
	same, numeric, n := true, true, 0
	for _, k := range slices.Sorted(maps.Keys(x)) {
		v, w := x[k], y[k]
		if v == "" || w == "" {
			continue
		}
		p, ok := number(v)
		q, too := number(w)
		n, same, numeric = n+1, same && v == w, numeric && ok && too
		a, b = append(a, p), append(b, q)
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
	if a == nil || b == nil {
		return Independence{Unknown, "constant", n}
	}
	u, v := norm(a), norm(b)
	scale(a, 1/u)
	scale(b, 1/v)
	if dot(a, b) < 0 {
		scale(b, -1)
	}
	// Half the square of this distance is what the correlation lacks to one. Taking
	// the correlation from one would lose it.
	apart, limit := gap(a, b), math.Sqrt(2*1e-12)
	switch {
	case apart <= limit:
		return Independence{No, "linear", n}
	case apart <= limit+noise/u+more/v:
		// Only the rounding of the cells may keep them from being a line.
		return Independence{Unknown, "rounding", n}
	}
	return Independence{Yes, "distinct", n}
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
