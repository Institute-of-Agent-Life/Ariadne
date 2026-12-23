package audit

import (
	"cmp"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

// Run audits the archive only. It does not verify workspace authorization
// or quarantine. Call specdiff.VerifyDerived when admitting a run.
func Run(runs, run string) (*Result, error) {
	v, e := estmodel.Archive(runs, run)
	if e != nil {
		return nil, e
	}
	defer v.Close()
	m, e := estmodel.Check(v)
	if e != nil {
		return nil, e
	}
	return Inspect(v, m, lineage.Open(filepath.Join(runs, run))), nil
}

// Inspect operates on the verified run already held by the comparison.
func Inspect(v *baseline.VerifiedRun, m *estmodel.Model, r *lineage.Run) *Result {
	p := &panel{}
	if r != nil && r.Eligibility.OK() {
		p.unit, p.column = r.Unit, r.Declaration.Levels["unit"].Columns["value"]
	}
	return inspect(v, m, p, false)
}

// RunData audits a run that is only to be explained, which may have no estimate.
// A frame may also carry declared variables that the model does not use. Their
// values are audited like the others, and they are listed in Unused.
func RunData(v *baseline.VerifiedRun, m *estmodel.Declared, d *lineage.DataRun) *Result {
	return inspect(v, &m.Model, &panel{unit: d.Unit, column: d.Declaration().Levels["unit"].Columns["value"]}, true)
}

func inspect(v *baseline.VerifiedRun, m *estmodel.Model, p *panel, diagnosis bool) *Result {
	p.decl, p.units, p.sources = m.Declaration, map[string]unit{}, map[string]*source{}
	a := &Result{Schema: "ariadne.audit-result/v1", Run: m.Run, RunSHA256: m.RunSHA256, Expected: m.Expected, Excluded: []Exclusion{}, data: p}
	for _, k := range []Kind{Source, Sample, List, Frame} {
		a.Checks = append(a.Checks, Check{ID: string(k), Kind: k, Status: OK, Items: []Item{}, Counts: map[string]int{}})
	}
	src, sample, list, frame := &a.Checks[0], &a.Checks[1], &a.Checks[2], &a.Checks[3]
	var d declaration
	raw, e := estmodel.File(v, "support", "audit.json")
	if e == nil {
		_, e = contrast.DecodeUnique(raw, &d)
	}
	if e != nil || d.Schema != "ariadne.audit/v1" {
		for i := range a.Checks {
			fileError(&a.Checks[i], "audit.json")
		}
		return a
	}
	for _, spec := range d.Sources {
		t, err := read(v, "input", spec.Table, slices.Concat(spec.Key, spec.Values)...)
		s, e := indexSource(spec, d.Candidates, t.rows)
		if err != nil || e != nil || spec.ID == "" || p.sources[spec.ID] != nil {
			fileError(src, spec.Table)
			continue
		}
		s.cols = t.cols
		p.sources[spec.ID] = s
		checkSource(v, s, spec, t.rows, src)
	}
	c := d.Candidates
	a.Entity = c.Entity
	t, e := read(v, "input", c.Table, c.Key, c.Entity, c.Time)
	months := d.Time.Range
	if e != nil || d.Time.Column != c.Time || d.Time.Format != "YYYY-MM" || len(months) != 2 || !validMonth(months[0]) || !validMonth(months[1]) {
		fileError(sample, c.Table)
	} else {
		for _, row := range t.rows {
			u := unit{row.data[c.Key], row.data[c.Entity], row.data[c.Time]}
			if u.Product == "" || !validMonth(u.Month) || u.Month < months[0] || u.Month > months[1] || u.Key != u.Product+"-"+u.Month || p.units[u.Key].Key != "" {
				sample.add(Error, Item{Key: u.Key, File: c.Table, Row: row.line, Reason: "invalid_candidate"})
				continue
			}
			p.units[u.Key] = u
		}
	}
	prod := p.decl.Products
	pt, err := read(v, "input", prod.Table, prod.Key)
	p.listed, e = selectProducts(prod, m.Expected.Products, pt.rows)
	if err != nil || e != nil {
		fileError(sample, prod.Table)
	}
	if sample.Status == OK {
		a.Keys, a.Excluded, e = a.Rebuild(m.Expected)
		if e != nil {
			sample.add(Error, Item{Reason: "invalid_variable_or_unit"})
		}
	}
	sample.Counts["candidates"] = len(p.units)
	sample.Counts["included"] = len(a.Keys)
	sample.Counts["excluded"] = len(a.Excluded)
	if sample.Status == OK {
		a.checkList(m, list)
	} else {
		list.add(Error, Item{Reason: "sample_unavailable"})
	}
	a.FrameFile, a.FrameKey, a.Period = d.Frame.File, d.Frame.Key, months
	a.checkFrame(v, m, d, frame, diagnosis)
	for _, check := range a.Checks {
		slices.SortStableFunc(check.Items, func(x, y Item) int {
			return cmp.Or(cmp.Compare(x.Key, y.Key), cmp.Compare(x.Row, y.Row), cmp.Compare(x.Variable, y.Variable))
		})
	}
	return a
}
func equal(x, y string) bool {
	if x == y {
		return true
	}
	a, e := strconv.ParseFloat(x, 64)
	b, err := strconv.ParseFloat(y, 64)
	return e == nil && err == nil && !math.IsInf(a, 0) && !math.IsInf(b, 0) && math.Abs(a-b) <= max(1e-12, 1e-9*max(math.Abs(a), math.Abs(b)))
}
func (a *Result) checkFrame(v *baseline.VerifiedRun, m *estmodel.Model, d declaration, c *Check, diagnosis bool) {
	file := d.Frame.File
	t, e := read(v, "output", file)
	if e != nil {
		fileError(c, file)
		return
	}
	c.Counts["rows"] = len(t.rows)
	required := map[string]bool{d.Frame.Key: true}
	for _, name := range variables(m.Expected) {
		required[name] = true
	}
	a.FixedGroups = map[string]map[string]int{}
	for _, name := range m.Expected.FixedEffects {
		required[name] = true
		a.FixedGroups[name] = map[string]int{}
	}
	if weight, ok := m.Expected.Weights.(string); ok && weight != "" {
		required[weight] = true
	}
	for _, name := range slices.Sorted(maps.Keys(required)) {
		if !t.cols[name] {
			c.add(Mismatch, Item{File: file, Variable: name, Reason: "missing_column"})
		}
	}
	// T04 joint-spec exports the from frame only. A union frame may also
	// include the other cell's controls. Audit any such values if present.
	allowed := maps.Clone(required)
	if j := m.Report.Joint; m.Flags["--joint"] == "spec" && j != nil && len(j.Cells) == 2 {
		for _, name := range j.Cells[1].Settings.Terms {
			allowed[name] = true
		}
	}
	var vars []string
	for _, name := range slices.Sorted(maps.Keys(t.cols)) {
		if _, ok := m.Declaration.Variables[name]; ok {
			vars = append(vars, name)
			if !allowed[name] && diagnosis {
				a.Unused = append(a.Unused, name)
			} else if !allowed[name] {
				c.add(Mismatch, Item{File: file, Variable: name, Reason: "unexpected_variable"})
			}
		} else if !allowed[name] {
			a.UnrecognizedColumns = append(a.UnrecognizedColumns, name)
		}
	}
	if !t.cols[d.Frame.Key] {
		return
	}
	seen := map[string]bool{}
	for _, row := range t.rows {
		key := row.data[d.Frame.Key]
		u := a.data.units[key]
		item := Item{Key: key, Product: u.Product, Month: u.Month, File: file, Row: row.line}
		if seen[key] {
			item.Reason = "duplicate"
			c.add(Mismatch, item)
		}
		seen[key] = true
		if _, ok := slices.BinarySearch(m.Keys, key); !ok {
			item.Reason = "extra"
			c.add(Mismatch, item)
		}
		if u.Key == "" {
			item.Reason = "unknown_candidate"
			c.add(Mismatch, item)
			continue
		}
		for _, name := range vars {
			want, why := a.data.value(u, m.Declaration.Variables[name])
			got, exists := row.data[name]
			item.Variable, item.Expected, item.Actual = name, want, got
			if why == "invalid_unit" || why == "invalid_variable" {
				item.Reason = why
				c.add(Error, item)
				continue
			}
			if exists && equal(want, got) {
				continue
			}
			item.Reason = "value_mismatch"
			if want == "" && equal(got, "0") {
				item.Reason = "zero_filled"
			}
			c.add(Mismatch, item)
		}
		for _, name := range m.Expected.FixedEffects {
			val, ok := row.data[name]
			if !ok {
				continue
			}
			a.FixedGroups[name][val]++
			var expected string
			switch name {
			case d.Candidates.Entity:
				expected = u.Product
			case d.Candidates.Time:
				expected = u.Month
			default:
				continue
			}
			if val != expected {
				c.add(Mismatch, Item{Key: key, Product: u.Product, Month: u.Month, File: file, Row: row.line, Variable: name, Expected: expected, Actual: val, Reason: "value_mismatch"})
			}
		}
	}
	for _, key := range m.Keys {
		if !seen[key] {
			p, month := a.Labels(key)
			c.add(Mismatch, Item{Key: key, Product: p, Month: month, File: file, Reason: "missing"})
		}
	}
}
