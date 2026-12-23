package audit

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

type unit struct{ Key, Product, Month string }
type panel struct {
	units   map[string]unit
	sources map[string]*source
	listed  map[string]bool
	decl    estmodel.Declaration
	unit    func(string) (*lineage.Unit, error) // nil without an eligible lineage
	column  string                              // declared as the value of a unit
}

func selectProducts(d estmodel.Products, name string, rows []row) (map[string]bool, error) {
	def, ok := d.Lists[name]
	if !ok || (def.Column == "") == (def.RankBy == "") {
		return nil, invalid
	}
	seen := map[string]bool{}
	scores := map[string]float64{}
	list := map[string]bool{}
	for _, row := range rows {
		k := row.data[d.Key]
		if k == "" || seen[k] {
			return nil, invalid
		}
		seen[k] = true
		if def.Column != "" {
			switch row.data[def.Column] {
			case "1":
				list[k] = true
			case "0":
			default:
				return nil, invalid
			}
		} else {
			n, e := strconv.ParseFloat(row.data[def.RankBy], 64)
			if e != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return nil, invalid
			}
			scores[k] = n
		}
	}
	if def.RankBy != "" {
		if def.Top < 1 || def.Top > len(scores) {
			return nil, invalid
		}
		keys := slices.SortedFunc(maps.Keys(scores), func(a, b string) int { return cmp.Or(cmp.Compare(scores[b], scores[a]), cmp.Compare(a, b)) })
		for _, k := range keys[:def.Top] {
			list[k] = true
		}
	}
	return list, nil
}

func (p *panel) value(u unit, v estmodel.Variable) (string, string) {
	if v.Unit != "" {
		if p.unit == nil || p.column != v.Unit || v.Scale == 0 {
			return "", "invalid_unit"
		}
		x, e := p.unit(u.Key)
		if e != nil || x.Status != "verified" || x.Product == nil || x.Time == nil || *x.Product != u.Product || *x.Time != u.Month {
			return "", "invalid_unit"
		}
		if x.Value == nil {
			return "", "missing_input"
		}
		n, e := strconv.ParseFloat(*x.Value, 64)
		if e != nil {
			return "", "invalid_unit"
		}
		return strconv.FormatFloat(n*v.Scale, 'g', -1, 64), ""
	}
	id, col, month := v.Source, v.Column, u.Month
	if l := v.Lag; l != nil {
		if l.Step <= 0 {
			return "", "invalid_variable"
		}
		date, e := time.Parse("2006-01", month)
		if e != nil {
			return "", "invalid_variable"
		}
		id, col, month = l.Source, l.Value, date.AddDate(0, -l.Step, 0).Format("2006-01")
	}
	s := p.sources[id]
	if s == nil || col == "" || s.cols != nil && !s.cols[col] {
		return "", "invalid_variable"
	}
	r, found := s.rows[pair{u.Product, month}]
	if !found && v.Lag != nil {
		if month < s.first {
			return "", "first_month"
		}
		return "", "gap"
	}
	if r.data[col] == "" {
		return "", "missing_input"
	}
	return r.data[col], ""
}

func variables(s estmodel.Settings) []string { return append([]string{s.Outcome}, s.Terms...) }

// Rebuild uses the same audited inputs and product list for a counterfactual
// sample/specification. It does not consult the run's extracted sample.
func (a *Result) Rebuild(s estmodel.Settings) ([]string, []Exclusion, error) {
	p := a.data
	if p == nil || s.Products != a.Expected.Products {
		return nil, nil, invalid
	}
	sample, ok := p.decl.Samples[s.Sample]
	if !ok {
		return nil, nil, invalid
	}
	vars := append(variables(s), sample.Require...)
	keys := []string{}
	excluded := []Exclusion{}
	for _, key := range slices.Sorted(maps.Keys(p.units)) {
		u := p.units[key]
		x := Exclusion{Key: key, Product: u.Product, Month: u.Month, Missing: []string{}}
		if !p.listed[u.Product] {
			x.Reason = "not_listed"
		} else {
			for _, name := range vars {
				_, why := p.value(u, p.decl.Variables[name])
				if why == "invalid_variable" || why == "invalid_unit" {
					return nil, nil, invalid
				}
				if why != "" && !slices.Contains(x.Missing, name) {
					if x.Reason == "" {
						x.Reason = why
					}
					x.Missing = append(x.Missing, name)
				}
			}
		}
		if x.Reason != "" {
			excluded = append(excluded, x)
		} else {
			keys = append(keys, key)
		}
	}
	return keys, excluded, nil
}

func (a *Result) Labels(key string) (string, string) {
	u := a.data.units[key]
	return u.Product, u.Month
}
func (a *Result) checkList(m *estmodel.Model, c *Check) {
	c.Counts["expected"] = len(a.Keys)
	c.Counts["actual"] = len(m.Keys)
	for _, key := range slices.Sorted(slices.Values(slices.Concat(a.Keys, m.Keys))) {
		_, want := slices.BinarySearch(a.Keys, key)
		_, got := slices.BinarySearch(m.Keys, key)
		if want != got {
			product, month := a.Labels(key)
			c.add(Mismatch, Item{Key: key, Product: product, Month: month, Reason: "sample_mismatch", Expected: strconv.FormatBool(want), Actual: strconv.FormatBool(got)})
		}
	}
}
