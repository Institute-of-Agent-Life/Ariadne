package egress

import (
	"encoding/json"
	"errors"
	"maps"
	"math/big"
	"path/filepath"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

type statistics struct {
	SampleUnits int                     `json:"sample_units"`
	Coefficient json.Number             `json:"coefficient"`
	SE          json.Number             `json:"se"`
	N           int                     `json:"n"`
	Rules       map[string]lineage.Rule `json:"rules,omitempty"`
	Units       []any                   `json:"units"`
	Added       any                     `json:"added,omitempty"`
	Removed     any                     `json:"removed,omitempty"`
	Excerpt     []map[string]string     `json:"excerpt,omitempty"`
}

type archive struct {
	stats statistics
	units map[string]*lineage.Unit
	kept  vector
	rules map[string]lineage.Rule
	table string
}

// lineage checks membership sums and ratio, including the archive's decimal
// rounding rules. A conflict in any unit invalidates the whole comparison.
func (c *Catalog) load(s *jobs.Store, id string) (*archive, error) {
	if !identifier.MatchString(id) {
		return nil, ErrRestricted
	}
	dir := filepath.Join(c.runs, id)
	r := lineage.Open(dir)
	if !r.Eligibility.OK() || r.Declaration.Study.ID != c.run.Declaration.Study.ID || r.Declaration.Synthetic != c.run.Declaration.Synthetic {
		return nil, ErrRestricted
	}
	v, e := baseline.OpenVerified(dir)
	if e != nil {
		return nil, ErrRestricted
	}
	defer v.Close()
	if id == c.run.ID && v.RunSHA256() != c.base {
		return nil, ErrRestricted
	}
	if x := v.Record.Derivation; x != nil {
		d, e := branch.Open(c.runs, s.Root.Name())
		if e != nil {
			return nil, ErrRestricted
		}
		defer d.Close()
		if d.CheckRunEvidence(id, v.RunSHA256(), v.Record.Status, x) != nil {
			return nil, ErrRestricted
		}
	}
	coef, e := r.Coefficient()
	if e != nil {
		return nil, ErrRestricted
	}
	a := &archive{units: map[string]*lineage.Unit{}, kept: vector{}, rules: r.Declaration.Rules}
	a.stats = statistics{SampleUnits: len(coef.Units), N: coef.N, Coefficient: json.Number(coef.Estimate), SE: json.Number(coef.SE), Units: []any{}, Rules: map[string]lineage.Rule{}}
	level := r.Declaration.Levels["unit"]
	a.table = level.File
	reader, e := v.CSV(level.File)
	if e != nil || reader == nil {
		return nil, ErrRestricted
	}
	rows, e := reader.ReadAll()
	if e != nil || len(rows) == 0 {
		return nil, ErrRestricted
	}
	col := slices.Index(rows[0], level.Key)
	if col < 0 {
		return nil, ErrRestricted
	}
	for _, row := range rows[1:] {
		u, e := r.Unit(row[col])
		if e != nil || u.Status != "verified" || u.Numerator == nil || u.Denominator == nil {
			return nil, ErrRestricted
		}
		a.units[u.Unit] = u
		for _, k := range u.Denominator.Members {
			a.kept[k] = "1"
		}
	}
	return a, nil
}
func contribution(table string, u *lineage.Unit) (aggregate, error) {
	x := aggregate{Table: table, Unit: u.Unit, Positive: vector{}, Negative: vector{}}
	for _, k := range u.Denominator.Members {
		w, ok := new(big.Rat).SetString(u.Weights[k])
		if !ok || w.Sign() <= 0 {
			return x, ErrRestricted
		}
		if slices.Contains(u.Numerator.Members, k) {
			x.Positive[k] = w.RatString()
		} else {
			x.Negative[k] = w.RatString()
		}
	}
	return x, nil
}
func difference(a, b vector) vector {
	out := vector{}
	for k := range a {
		if b[k] == "" {
			out[k] = "1"
		}
	}
	return out
}

func (r Report) sorted() Report {
	r.Units, r.Rules = slices.Sorted(slices.Values(r.Units)), slices.Sorted(slices.Values(r.Rules))
	return r
}

func (c *Catalog) Publish(s *jobs.Store, id string, a Access, report Report) (Record, error) {
	report = report.sorted()
	return c.deliver(s, id, a, "publish", report, c.composer(s, a, report))
}

// Clear fails if somebody has to verify an earlier delivery before the report can be
// decided. A step that ends with the report asks this first, so that it can still begin
// once that is done.
func (c *Catalog) Clear(s *jobs.Store, a Access, report Report) error {
	return s.Locked(func() error {
		st, e := c.audit(s.Root, a)
		if e != nil {
			return nil // which the report says itself
		}
		sel, e := c.authorize(s, a, st.records)
		if e == nil && slices.ContainsFunc(st.given, func(g given) bool { return g.doubt != "" }) {
			_, _, e = c.composer(s, a, report.sorted())(st, sel)
		}
		if errors.Is(e, jobs.ErrUnverified) {
			return e
		}
		return nil
	})
}

// composer makes the text of a report and says what it tells about the records.
func (c *Catalog) composer(s *jobs.Store, a Access, report Report) build {
	return func(st *state, sel selection) ([]byte, []aggregate, error) {
		current, e := c.load(s, report.Run)
		if e != nil {
			return nil, nil, e
		}
		result := current.stats
		result.Excerpt = sel.excerpts()
		for _, code := range report.Rules {
			rule, ok := current.rules[code]
			if !ok {
				return nil, nil, ErrRestricted
			}
			result.Rules[code] = rule
		}
		judge := st.judge(a.Study, sel.allowed)
		var accepted []aggregate
		accept := func(x aggregate) (string, error) {
			reason, e := judge(x)
			if e == nil && reason == "" && len(x.Positive)+len(x.Negative) > 0 {
				accepted = append(accepted, x)
			}
			return reason, e
		}
		units := slices.Compact(report.Units)
		if len(units) == 0 {
			units = slices.Sorted(maps.Keys(current.units))
		}
		for _, key := range units {
			u := current.units[key]
			if u == nil {
				return nil, nil, ErrRestricted
			}
			if len(u.Denominator.Members) < 5 {
				continue
			}
			x, e := contribution(current.table, u)
			if e != nil {
				return nil, nil, e
			}
			row := map[string]any{"unit": key}
			if reason, e := accept(x); e != nil {
				return nil, nil, e
			} else if reason != "" {
				row["reason"] = reason
			} else {
				if u.Value == nil {
					return nil, nil, ErrRestricted
				}
				row["numerator"] = json.Number(u.Numerator.Value)
				row["denominator"] = json.Number(u.Denominator.Value)
				ratio, ok := new(big.Rat).SetString(*u.Value)
				if !ok {
					return nil, nil, ErrRestricted
				}
				row["ratio"], _ = ratio.Quo(ratio, big.NewRat(100, 1)).Float64()
			}
			result.Units = append(result.Units, row)
		}
		if report.Compare != "" {
			other, e := c.load(s, report.Compare)
			if e != nil {
				return nil, nil, e
			}
			count := func(name string, v vector) (any, error) {
				if reason, e := accept(aggregate{Count: true, Table: current.table, Unit: name, Positive: v}); reason != "" || e != nil {
					return reason, e
				}
				return len(v), nil
			}
			if result.Added, e = count("added", difference(current.kept, other.kept)); e != nil {
				return nil, nil, e
			}
			if result.Removed, e = count("removed", difference(other.kept, current.kept)); e != nil {
				return nil, nil, e
			}
		}
		body, e := json.Marshal(result)
		if e != nil {
			return nil, nil, e
		}
		fields, _, _ := inspectJSON(body)
		for _, v := range fields {
			if c.inspect(sel, v, a.Level == "full") != nil {
				return body, nil, ErrRestricted
			}
		}
		return body, accepted, nil
	}
}
