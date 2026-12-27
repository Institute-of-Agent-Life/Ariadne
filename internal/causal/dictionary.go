package causal

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type Definition struct {
	Text    string    `json:"text"`
	Passage *refs.Ref `json:"passage"`
}

// Meaning is what a construct says, apart from what the core adds.
type Meaning struct {
	Name       string      `json:"name"`
	Definition *Definition `json:"definition"`
	Theories   []string    `json:"theories"`
	Aliases    []string    `json:"aliases"`
	Evidence   []Evidence  `json:"evidence"`
}

// Construct is one version of a variable in the sense of the theory. It stays
// temporary until somebody says what it means.
type Construct struct {
	Schema    string `json:"schema"`
	Temporary bool   `json:"temporary"`
	Meaning
	library.Origin
}

type ConstructRequest struct {
	library.Head
	Meaning
}

// SaveConstruct stores a construct. A name is enough to put it on the canvas.
func (s *Store) SaveConstruct(study refs.Study, by refs.Actor, q ConstructRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "construct", q, func(r *reader) (any, error) {
		old, err := before[Construct](r, q.Head, "construct")
		if err != nil {
			return nil, err
		}
		return r.construct(q.Meaning, old)
	})
}

func (r *reader) construct(m Meaning, old Construct) (Construct, error) {
	c := Construct{Schema: "ariadne.construct/v1", Temporary: m.Definition == nil, Meaning: m}
	c.Theories, c.Aliases, c.Evidence = list(m.Theories), list(m.Aliases), list(m.Evidence)
	if blank(m.Name) {
		return c, invalid("name")
	}
	if slices.ContainsFunc(slices.Concat(m.Theories, m.Aliases), blank) {
		return c, invalid("aliases")
	}
	if d := m.Definition; d != nil {
		if blank(d.Text) {
			return c, invalid("definition")
		}
		var was *refs.Ref
		if old.Definition != nil {
			was = old.Definition.Passage
		}
		if err := r.quoted(d.Passage, was); err != nil {
			return c, err
		}
	}
	return c, r.admit(m.Evidence, old.Evidence)
}

// Source says how a value comes about from the files of a run. Two measures
// are the same only if their sources and their files are.
type Source struct {
	Kind   string  `json:"kind"` // column, unit, lag or derived
	Table  string  `json:"table,omitempty"`
	Column string  `json:"column,omitempty"`
	Scale  float64 `json:"scale,omitempty"`
	Step   int     `json:"step,omitempty"`
	From   string  `json:"from,omitempty"`
	Rule   string  `json:"rule,omitempty"`
}

// ColumnAt is a column of an archived run. Name is what an equation calls it.
type ColumnAt struct {
	Run    refs.Ref `json:"run"`
	File   string   `json:"file"`
	Column string   `json:"column"`
	SHA256 string   `json:"file_sha256"`
	Name   string   `json:"name"`
	Source Source   `json:"source"`
}

type Scale struct {
	Name    string    `json:"name"`
	Items   []string  `json:"items"`
	Passage *refs.Ref `json:"passage"`
}

// Known is a property with the place that it is known from.
type Known[T any] struct {
	Value *T     `json:"value"`
	From  string `json:"from"`
}

const (
	Unknown        = "unknown"
	FromLineage    = "lineage"
	FromResearcher = "researcher"
)

func said[T any](x *T, declared *T) Known[T] {
	switch {
	case declared != nil:
		return Known[T]{declared, FromLineage}
	case x != nil:
		return Known[T]{x, FromResearcher}
	}
	return Known[T]{nil, Unknown}
}

type Window struct {
	Start string `json:"start"`
	End   string `json:"end"`
}
type Timing struct {
	Point      string `json:"point"`
	RelativeTo string `json:"relative_to"`
}
type Meta struct {
	Unit      Known[string] `json:"unit"`
	Direction Known[string] `json:"direction"`
	Window    Known[Window] `json:"window"`
	Timing    Known[Timing] `json:"timing"`
}

// Values describes a column. Min and Max are null for text.
type Values struct {
	Min      *float64 `json:"min"`
	Max      *float64 `json:"max"`
	Distinct int      `json:"distinct"`
}
type Missing struct {
	N  int `json:"n"`
	Of int `json:"of"`
}

type Measure struct {
	Schema    string    `json:"schema"`
	Construct refs.Ref  `json:"construct"`
	Kind      string    `json:"kind"`
	Column    *ColumnAt `json:"column"`
	Scale     *Scale    `json:"scale"`
	Coding    *Coded    `json:"coding,omitempty"`
	Meta      Meta      `json:"meta"`
	Values    *Values   `json:"values"`
	Missing   *Missing  `json:"missing"`
	library.Origin
}

// ColumnRequest names a column of a run. Variable is one of the variables that
// the model declaration of the run draws from it, and Derived says how a script
// made the values when nothing declares it.
type ColumnRequest struct {
	Run      refs.Ref `json:"run"`
	File     string   `json:"file"`
	Column   string   `json:"column"`
	Variable string   `json:"variable"`
	Derived  *struct {
		Name string `json:"name"`
		Rule string `json:"rule"`
	} `json:"derived"`
}

type MeasureRequest struct {
	library.Head
	Construct refs.Ref       `json:"construct"`
	Kind      string         `json:"kind"`
	Column    *ColumnRequest `json:"column"`
	Scale     *Scale         `json:"scale"`
	Coding    *Coded         `json:"coding,omitempty"`
	Unit      *string        `json:"unit"`
	Direction *string        `json:"direction"`
	Window    *Window        `json:"window"`
	Timing    *Timing        `json:"timing"`
}

// SaveMeasure stores how a construct is measured. The core reads the values and
// what is declared about them, and leaves the rest unknown.
func (s *Store) SaveMeasure(study refs.Study, by refs.Actor, q MeasureRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "measure", q, func(r *reader) (any, error) {
		old, err := before[Measure](r, q.Head, "measure")
		if err != nil {
			return nil, err
		}
		return r.measure(q, old)
	})
}

func (r *reader) measure(q MeasureRequest, old Measure) (Measure, error) {
	m := Measure{Schema: "ariadne.measure/v1", Construct: q.Construct, Kind: q.Kind, Scale: q.Scale, Coding: q.Coding}
	if !one(q.Kind, "column", "scale", "manipulation", "coding") {
		return m, invalid("kind")
	}
	if _, err := load[Construct](r, "construct", q.Construct); err != nil {
		return m, err
	}
	if err := r.coded(q.Kind, q.Coding); err != nil {
		return m, err
	}
	if q.Kind == "column" && q.Column == nil || q.Kind == "scale" && q.Scale == nil {
		return m, invalid(q.Kind)
	}
	if x := q.Scale; x != nil {
		if blank(x.Name) || slices.ContainsFunc(x.Items, blank) {
			return m, invalid("scale")
		}
		x.Items = list(x.Items)
		var was *refs.Ref
		if old.Scale != nil && old.Scale.Name == x.Name && old.Construct.ID == q.Construct.ID {
			was = old.Scale.Passage
		}
		if err := r.quoted(x.Passage, was); err != nil {
			return m, err
		}
	}
	var window *Window
	if c := q.Column; c != nil {
		p, err := r.column(c.Run, c.File, c.Column)
		if err != nil {
			return m, err
		}
		m.Column = &ColumnAt{Run: c.Run, File: p.File, Column: c.Column, SHA256: p.SHA256}
		if m.Column.Name, m.Column.Source, err = p.source(*c); err != nil {
			return m, err
		}
		m.Values, m.Missing, window = &p.Values, &p.Missing, p.Window
	}
	m.Meta = Meta{said(q.Unit, nil), said(q.Direction, nil), said(q.Window, window), said(q.Timing, nil)}
	return m, nil
}

// Variable is what the model declaration of a run draws from a column.
type Variable struct {
	Name   string `json:"name"`
	Source Source `json:"source"`
}

type Cell struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Profile is a column before it becomes a measure. Without a trusted unit key
// there are no cells, because the order of the rows says nothing.
type Profile struct {
	Run       refs.Ref   `json:"run"`
	File      string     `json:"file"`
	Column    string     `json:"column"`
	SHA256    string     `json:"file_sha256"`
	Key       string     `json:"key"`
	Cells     []Cell     `json:"cells"`
	Values    Values     `json:"values"`
	Missing   Missing    `json:"missing"`
	Window    *Window    `json:"window"`
	Variables []Variable `json:"variables"`
	// Constructs are those that already have this name.
	Constructs []refs.Ref `json:"constructs"`
}

func (p Profile) source(q ColumnRequest) (string, Source, error) {
	switch {
	case q.Variable != "" && q.Derived != nil:
		return "", Source{}, invalid("column.derived")
	case q.Derived != nil:
		if blank(q.Derived.Name) || blank(q.Derived.Rule) || strings.Contains(q.Derived.Name, ":") {
			return "", Source{}, invalid("column.derived")
		}
		return q.Derived.Name, Source{Kind: "derived", From: q.Column, Rule: q.Derived.Rule}, nil
	case q.Variable != "":
		i := slices.IndexFunc(p.Variables, func(v Variable) bool { return v.Name == q.Variable })
		if i < 0 {
			return "", Source{}, invalid("column.variable")
		}
		return q.Variable, p.Variables[i].Source, nil
	}
	direct := Source{Kind: "column", Table: p.File, Column: p.Column}
	for _, v := range p.Variables {
		if v.Source == direct {
			return v.Name, direct, nil
		}
	}
	return p.Column, direct, nil
}

// PreviewColumn shows a column of a trusted run, so that the researcher can
// decide which construct it measures.
func (s *Store) PreviewColumn(study refs.Study, run refs.Ref, file, column string) (p Profile, err error) {
	err = s.read(study, func(r *reader) error {
		if p, err = r.column(run, file, column); err != nil {
			return err
		}
		names, err := r.aliases()
		if err != nil {
			return err
		}
		for _, name := range append([]string{column}, variableNames(p.Variables)...) {
			for _, id := range names[name] {
				o, err := r.Latest("construct", id)
				if err != nil {
					return err
				}
				if !slices.Contains(p.Constructs, o.Ref) {
					p.Constructs = append(p.Constructs, o.Ref)
				}
			}
		}
		return nil
	})
	return p, err
}

func variableNames(list []Variable) (out []string) {
	for _, v := range list {
		out = append(out, v.Name)
	}
	return out
}

func (r *reader) column(ref refs.Ref, file, column string) (Profile, error) {
	p := Profile{Run: ref, File: file, Column: column, Cells: []Cell{}, Constructs: []refs.Ref{}}
	run, err := r.run(ref)
	if err != nil {
		return p, err
	}
	t, err := run.table(file)
	if err != nil {
		return p, err
	}
	i := slices.Index(t.header, column)
	if i < 0 {
		return p, invalid("column")
	}
	p.File, p.SHA256, p.Variables = t.file, t.sha256, run.drawn(t.file, column)
	seen := map[string]bool{}
	numeric := true
	for _, row := range t.rows {
		p.Missing.Of++
		if row[i] == "" {
			p.Missing.N++
			continue
		}
		seen[row[i]] = true
		x, err := strconv.ParseFloat(row[i], 64)
		if err != nil {
			numeric = false
			continue
		}
		if p.Values.Min == nil {
			p.Values.Min, p.Values.Max = new(x), new(x)
		}
		*p.Values.Min, *p.Values.Max = min(*p.Values.Min, x), max(*p.Values.Max, x)
	}
	if p.Values.Distinct = len(seen); !numeric {
		p.Values.Min, p.Values.Max = nil, nil
	}
	keys, err := run.keys(t)
	if errors.Is(err, errNoKey) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	p.Key, p.Window = run.key, run.window(keys)
	for n, k := range keys {
		if k != "" {
			p.Cells = append(p.Cells, Cell{k, t.rows[n][i]})
		}
	}
	slices.SortFunc(p.Cells, func(a, b Cell) int { return strings.Compare(a.Key, b.Key) })
	return p, nil
}

// Entry is a construct in the dictionary with what it still lacks.
type Entry struct {
	Ref       refs.Ref      `json:"ref"`
	Construct Construct     `json:"construct"`
	Measures  []refs.Object `json:"measures"`
	Gaps      []string      `json:"gaps"`
}

// Dictionary lists the latest version of every construct and its measures.
func (s *Store) Dictionary(study refs.Study) (out []Entry, err error) {
	out = []Entry{}
	err = s.read(study, func(r *reader) error {
		measures, err := r.measures()
		if err != nil {
			return err
		}
		ids, err := r.IDs("construct")
		if err != nil {
			return err
		}
		for _, id := range ids {
			o, err := r.Latest("construct", id)
			if err != nil {
				return err
			}
			e, err := described(o, measures[o.Ref])
			if err != nil {
				return err
			}
			out = append(out, e)
		}
		return nil
	})
	return out, err
}

// Entry reads one version of a construct.
func (s *Store) Entry(ref refs.Ref) (e Entry, err error) {
	err = s.read(ref.Study, func(r *reader) error {
		o, err := r.Resolve(ref)
		if err != nil {
			return err
		}
		measures, err := r.measures()
		if err != nil {
			return err
		}
		e, err = described(o, measures[ref])
		return err
	})
	return e, err
}

// measures finds the last version of each measure that was made for each version
// of a construct. A new definition needs a measure of its own.
func (r *reader) measures() (map[refs.Ref][]refs.Object, error) {
	ids, err := r.IDs("measure")
	if err != nil {
		return nil, err
	}
	out := map[refs.Ref][]refs.Object{}
	for _, id := range ids {
		o, err := r.Latest("measure", id)
		if err != nil {
			return nil, err
		}
		seen := map[refs.Ref]bool{}
		for n := o.Ref.Version; n > 0; n-- {
			if o, err = r.Version("measure", id, n); err != nil {
				return nil, err
			}
			m, err := refs.Read[Measure](o)
			if err != nil {
				return nil, err
			}
			if !seen[m.Construct] {
				seen[m.Construct] = true
				out[m.Construct] = append(out[m.Construct], o)
			}
		}
	}
	return out, nil
}

func described(o refs.Object, measures []refs.Object) (Entry, error) {
	c, err := refs.Read[Construct](o)
	e := Entry{o.Ref, c, list(measures), []string{}}
	if c.Definition == nil {
		e.Gaps = append(e.Gaps, "no_definition")
	}
	if len(c.Theories) == 0 {
		e.Gaps = append(e.Gaps, "no_theory")
	}
	if len(e.Measures) == 0 {
		e.Gaps = append(e.Gaps, "no_measure")
	}
	return e, err
}

// aliases maps every name of the latest constructs to their ids.
func (r *reader) aliases() (map[string][]string, error) {
	ids, err := r.IDs("construct")
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, id := range ids {
		o, err := r.Latest("construct", id)
		if err != nil {
			return nil, err
		}
		c, err := refs.Read[Construct](o)
		if err != nil {
			return nil, err
		}
		for _, name := range append([]string{c.Name}, c.Aliases...) {
			if !slices.Contains(out[name], id) {
				out[name] = append(out[name], id)
			}
		}
	}
	return out, nil
}

// Aliases maps other names of a construct to its id, for the board of the
// suggestions. A name that two constructs share says nothing about either.
func (s *Store) Aliases(v *refs.View) (map[string]string, error) {
	all, err := s.at(v).aliases()
	out := map[string]string{}
	for name, ids := range all {
		if len(ids) == 1 {
			out[name] = ids[0]
		}
	}
	return out, err
}

// ImportRequest brings a variable from an article onto the canvas.
type ImportRequest struct {
	RequestID  string      `json:"request_id"`
	Name       string      `json:"name"`
	Definition *Definition `json:"definition"`
	Scale      *Scale      `json:"scale"`
	Theories   []string    `json:"theories"`
}

type Imported struct {
	Construct refs.Object  `json:"construct"`
	Measure   *refs.Object `json:"measure"`
	// Relations are the claims that name the variable. They are only listed: an
	// edge is drawn by the researcher.
	Relations []refs.Ref `json:"relations"`
}

// ImportVariable stores the definition and the scale as the article has them.
func (s *Store) ImportVariable(study refs.Study, by refs.Actor, q ImportRequest) (Imported, error) {
	id := library.Head{RequestID: q.RequestID}
	if q.Definition == nil || q.Definition.Passage == nil || q.Scale != nil && q.Scale.Passage == nil {
		return Imported{}, invalid("passage")
	}
	done, err := s.write(study, by, q.RequestID, "import", q, func(r *reader, tx *refs.Tx) error {
		c, err := r.construct(Meaning{Name: q.Name, Definition: q.Definition, Theories: q.Theories}, Construct{})
		if err != nil {
			return err
		}
		o, err := tx.Put("construct", named(id, "construct"), 0, c)
		if err != nil || q.Scale == nil {
			return err
		}
		m, err := r.measure(MeasureRequest{Construct: o.Ref, Kind: "scale", Scale: q.Scale}, Measure{})
		if err == nil {
			_, err = tx.Put("measure", named(id, "measure"), 0, m)
		}
		return err
	})
	if err != nil {
		return Imported{}, err
	}
	out := Imported{Construct: done.Outputs[0]}
	if len(done.Outputs) > 1 {
		out.Measure = &done.Outputs[1]
	}
	err = s.read(study, func(r *reader) error { out.Relations, err = r.about(out.Construct.Ref.ID, q.Name); return err })
	return out, err
}

// about lists the latest claims that name a construct.
func (r *reader) about(id, name string) ([]refs.Ref, error) {
	l := r.library()
	ids, err := l.IDs("claim")
	if err != nil {
		return nil, err
	}
	out := []refs.Ref{}
	for _, claim := range ids {
		o, err := l.Latest("claim", claim)
		if err != nil {
			return nil, err
		}
		c, err := l.Claim(o.Ref)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(c.Constructs, func(x library.RefOrText) bool {
			return x.Text == name || x.Ref != nil && x.Ref.Kind == "construct" && x.Ref.ID == id
		}) {
			out = append(out, o.Ref)
		}
	}
	return out, nil
}
