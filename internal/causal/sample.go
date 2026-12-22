package causal

import (
	"cmp"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Exit is a unit that a new equation loses, with the columns that it lacks.
type Exit struct {
	Key     string   `json:"key"`
	Columns []string `json:"columns"`
}

// SampleChange compares the units of an equation before and after, in one run.
// Readmitted is null when nobody can know which units come back.
type SampleChange struct {
	Outcome    string    `json:"outcome"`
	State      string    `json:"state"` // known, or unknown with a reason
	Reason     string    `json:"reason,omitempty"`
	Run        *refs.Ref `json:"run"`
	Before     *int      `json:"before"`
	After      *int      `json:"after"`
	Excluded   []Exit    `json:"excluded"`
	Readmitted []string  `json:"readmitted"`
}

// auditing is the part of the audit declaration that says which units a run
// could have used.
type auditing struct {
	Candidates struct {
		Table  string `json:"table"`
		Key    string `json:"key"`
		Entity string `json:"entity"`
		Time   string `json:"time"`
	} `json:"candidates"`
	Sources []struct {
		ID    string `json:"id"`
		Table string `json:"table"`
	} `json:"sources"`
}

// rules are the units that the list of a run lets in, and the variables that
// its sample asks for in every equation.
type rules struct {
	units   []string
	require []string
}

// pairColumns finds the product and the time of a row.
func (r *Run) pairColumns(t *table) (product, time int) {
	c := r.audit.Candidates
	product, time = slices.Index(t.header, c.Entity), slices.Index(t.header, c.Time)
	if c.Entity == "" || product < 0 || time < 0 {
		return -1, -1
	}
	return product, time
}

// readRules prepares the audited sample. It counts only if it gives back the
// very units that the run used.
func (r *Run) readRules() error {
	raw, err := r.support("audit.json")
	if raw == nil || err != nil {
		return err
	}
	if json.Unmarshal(raw, &r.audit) != nil {
		return refs.ErrDamaged
	}
	e := r.Estimate
	for _, s := range r.audit.Sources {
		e.sources[s.ID] = s.Table
	}
	candidates, err := r.table(r.audit.Candidates.Table)
	if err != nil {
		return err
	}
	keys, err := r.keys(candidates)
	listed := r.listed()
	required, ok := e.Declaration.Samples[e.Settings.Sample]
	if errors.Is(err, errNoKey) || listed == nil || !ok {
		return nil
	}
	if err != nil {
		return err
	}
	x := &rules{require: required.Require}
	for _, k := range keys {
		if k != "" && listed[r.units[k].product] {
			x.units = append(x.units, k)
		}
	}
	slices.Sort(x.units)
	r.rules = x
	own := []Factor{}
	for _, name := range factors(append([]string{e.Settings.Outcome}, e.Settings.Terms...)) {
		own = append(own, r.declared(name))
	}
	s, err := r.complete(own)
	if err != nil || !s.known || !slices.Equal(s.keys, r.Keys) {
		r.rules = nil
	}
	return err
}

// declared makes a factor of a variable that the run names.
func (r *Run) declared(name string) Factor {
	s, file, ok := r.variable(name)
	if !ok {
		return Factor{Name: name}
	}
	return Factor{Name: name, Source: &s, column: &ColumnAt{File: file, Column: s.Column, SHA256: r.sha256(file), Name: name, Source: s}}
}

// listed reads the products that the run selected, or nothing when the
// declaration does not say it.
func (r *Run) listed() map[string]bool {
	p := r.Estimate.Declaration.Products
	list, ok := p.Lists[r.Estimate.Settings.Products]
	t, err := r.table(p.Table)
	if !ok || err != nil {
		return nil
	}
	key, by := slices.Index(t.header, p.Key), slices.Index(t.header, cmp.Or(list.Column, list.RankBy))
	if key < 0 || by < 0 {
		return nil
	}
	out := map[string]bool{}
	if list.Column != "" {
		for _, row := range t.rows {
			out[row[key]] = row[by] == "1"
		}
		return out
	}
	scores := map[string]float64{}
	for _, row := range t.rows {
		x, err := strconv.ParseFloat(row[by], 64)
		if err != nil {
			return nil
		}
		scores[row[key]] = x
	}
	order := slices.SortedFunc(maps.Keys(scores), func(a, b string) int { return cmp.Or(cmp.Compare(scores[b], scores[a]), cmp.Compare(a, b)) })
	for _, k := range order[:min(max(list.Top, 0), len(order))] {
		out[k] = true
	}
	return out
}

// sample is the set of units that an equation can use in a run. Without audited
// rules it is cut from the archived list, and nobody knows who could come back.
type sample struct {
	keys    []string
	known   bool
	missing map[string][]string
}

func (r *Run) sample(e *Equation) (sample, error) {
	// An equation that is gone uses no unit.
	if e == nil {
		return sample{known: true}, nil
	}
	return r.complete(e.factors())
}

func (r *Run) complete(list []Factor) (sample, error) {
	if r.Keys == nil {
		return sample{}, nil
	}
	s := sample{keys: slices.Clone(r.Keys), known: true, missing: map[string][]string{}}
	if r.rules != nil {
		s.keys = slices.Clone(r.rules.units)
		for _, name := range r.rules.require {
			list = append(slices.Clone(list), r.declared(name))
		}
	}
	for _, f := range list {
		all, err := r.values(f.column)
		if err != nil || all == nil {
			return sample{}, err
		}
		for _, k := range s.keys {
			if all[k] == "" {
				s.missing[k] = append(s.missing[k], f.Name)
			}
		}
	}
	s.keys = slices.DeleteFunc(s.keys, func(k string) bool { return s.missing[k] != nil })
	return s, nil
}

// changedSample compares two equations for the same outcome in the first run that
// has the columns of both and knows its units.
func changedSample(old, now *Equation, runs []*Run) (SampleChange, error) {
	out := SampleChange{State: Unknown, Reason: "no_common_run", Excluded: []Exit{}}
	for _, run := range holding(runs, old, now) {
		x, err := run.change(old, now)
		if err != nil || x.State != Unknown {
			return x, err
		}
		if out.Run == nil {
			out = x
		}
	}
	return out, nil
}

// change compares the units that two equations use. Whole columns of missing
// values are never taken for a sample.
func (r *Run) change(old, now *Equation) (SampleChange, error) {
	out := SampleChange{State: Unknown, Run: &r.Ref, Excluded: []Exit{}}
	a, err := r.sample(old)
	if err != nil {
		return out, err
	}
	b, err := r.sample(now)
	if err != nil {
		return out, err
	}
	if !a.known || !b.known {
		out.Reason = "sample_unknown"
		return out, nil
	}
	out.State, out.Before, out.After = "known", new(len(a.keys)), new(len(b.keys))
	was, stays := set(a.keys), set(b.keys)
	for _, k := range a.keys {
		if !stays[k] {
			out.Excluded = append(out.Excluded, Exit{k, list(b.missing[k])})
		}
	}
	if r.rules == nil {
		out.Reason = "readmitted_unknown"
		return out, nil
	}
	out.Readmitted = []string{}
	for _, k := range b.keys {
		if !was[k] {
			out.Readmitted = append(out.Readmitted, k)
		}
	}
	return out, nil
}

func set(keys []string) map[string]bool {
	out := map[string]bool{}
	for _, k := range keys {
		out[k] = true
	}
	return out
}
