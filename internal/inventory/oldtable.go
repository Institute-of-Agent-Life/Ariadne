package inventory

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Status says how far one column of an old table is backed by a run.
type Status string

const (
	Contradicted Status = "contradicted"  // the table states something else than the run did
	Candidate    Status = "candidate"     // some number is missing or different, or nothing was matched
	NumericMatch Status = "numeric_match" // the numbers agree, and that is all
	Reproduced   Status = "reproduced"
)

// StatusLabel is what the researcher reads. A column that was copied by hand says so
// whatever its numbers do.
func (c Column) StatusLabel() string {
	switch {
	case c.Transcribed:
		return "依图标注，尚未复现"
	case c.Status == NumericMatch:
		return "数值相符，尚未复现"
	case c.Status == Reproduced:
		return "已复现"
	case c.Status == Contradicted:
		return "与运行不符"
	}
	return "候选"
}

// OldTable is one table of an existing result file. Empty text means that
// something is not stated.
type OldTable struct {
	Source     TableSource `json:"source"`
	Outcome    string      `json:"outcome"`
	Focal      string      `json:"focal"`
	Columns    []Column    `json:"columns"`
	Missing    []string    `json:"missing"`
	Candidates []Likely    `json:"candidates"`
	By         refs.Actor  `json:"by"`
	At         time.Time   `json:"at"`
}

type TableSource struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
	Kind   string `json:"kind"`  // table, image or text
	Table  int    `json:"table"` // in the file. Zero for what was copied by hand
}

// Statement is what the researcher, or the source of a table, says about one
// column. A null list is not stated, and an empty one says that there is none.
type Statement struct {
	Spec         string   `json:"spec"`
	SamplePeriod []string `json:"sample_period"`
	Script       string   `json:"script"`
	Source       string   `json:"source"`
	Controls     []string `json:"controls"`
	FixedEffects []string `json:"fixed_effects"`
	SEType       string   `json:"se_type"`
	Cluster      string   `json:"cluster"`
}

type Column struct {
	Label string `json:"label"`
	Statement
	Terms         []Term    `json:"terms"`
	N             string    `json:"n"`
	NCell         *Spot     `json:"n_cell"`
	Conflicts     []Spot    `json:"conflicts,omitempty"` // counts of the table that differ
	R2            string    `json:"r2"`
	R2Cell        *Spot     `json:"r2_cell"`
	Unclear       []Unclear `json:"unclear"`
	Aside         []Aside   `json:"aside"`
	Transcribed   bool      `json:"transcribed"`
	TranscribedBy string    `json:"transcribed_by,omitempty"`
	Match         *Match    `json:"match"`
	Status        Status    `json:"status"`
	Reasons       []string  `json:"reasons"`
}

// Term holds numbers as the table shows them: sign, digits and point.
type Term struct {
	Name     string `json:"name"`
	Label    string `json:"label"` // in the table
	Estimate string `json:"estimate"`
	SE       string `json:"se"`
	Stars    string `json:"stars"`
	Decimals int    `json:"decimals"` // of the estimate
	Cell     *Spot  `json:"cell"`
	SECell   *Spot  `json:"se_cell"`
}

// Unclear is a cell that could not be read as a number. It counts as missing.
type Unclear struct {
	Term  string `json:"term,omitempty"`
	Field field  `json:"field"`
	Cell  *Spot  `json:"cell"`
	Raw   string `json:"raw"`
}

// Aside is something else that the table shows in the column, such as a statistic
// of the fit or a yes for a fixed effect. It is kept and compared with nothing.
type Aside struct {
	Label string `json:"label"`
	Cell  *Spot  `json:"cell"`
	Raw   string `json:"raw"`
}

// Likely is a trusted run whose estimate a column shows. Nothing follows from it
// until the researcher names the run.
type Likely struct {
	Column    string   `json:"column"`
	Run       refs.Ref `json:"run"`
	Equal     []string `json:"equal"`
	Different []string `json:"different"`
	Against   []string `json:"against"`
}

// Import asks for a new old table, or for a new version of one with other
// statements or other content. A version stays with its file.
type Import struct {
	Head
	File    string            `json:"file"`
	Table   int               `json:"table"` // from one. Zero is the only table of the file
	Outcome string            `json:"outcome"`
	Focal   string            `json:"focal"`
	Names   map[string]string `json:"names"` // names in the run for labels of the table
	Columns []ColumnImport    `json:"columns"`
}

// ColumnImport describes one column. Cells says where its numbers are. When no
// column has any, the columns are found by the fixed rules. Values are typed in,
// which is the only way for an image or a text, and not possible for a table.
type ColumnImport struct {
	Label string `json:"label"`
	Statement
	Cells  *Layout `json:"cells"`
	Values *Values `json:"values"`
}

type Values struct {
	Terms []TermValues `json:"terms"`
	N     string       `json:"n"`
	R2    string       `json:"r2"`
}

type TermValues struct {
	Name     string `json:"name"`
	Estimate string `json:"estimate"`
	SE       string `json:"se"`
}

var month = regexp.MustCompile(`^[0-9]{4}(?:-(?:0[1-9]|1[0-2])(?:-(?:0[1-9]|[12][0-9]|3[01]))?)?$`)

func (x Statement) check(p *project) error {
	for name, text := range map[string]string{"script": x.Script, "source": x.Source} {
		if text != "" && (!relative(text) || !p.clean(text)) {
			return invalid(name)
		}
	}
	if !p.clean(slices.Concat([]string{x.Spec, x.SEType, x.Cluster}, x.Controls, x.FixedEffects)...) {
		return invalid("columns")
	}
	if s := x.SamplePeriod; s != nil && (len(s) != 2 || !month.MatchString(s[0]) || !month.MatchString(s[1]) || len(s[0]) != len(s[1]) || s[0] > s[1]) {
		return invalid("sample_period")
	}
	return nil
}

// content is a source file as it was read for a table.
type content struct {
	source TableSource
	raw    []byte
	tables []*Table
}

// table opens a source file and reads the tables in it.
func (p *project) table(ctx context.Context, rel string) (*content, error) {
	kind := sourceKind(rel)
	if !relative(rel) {
		return nil, invalid("file")
	}
	if kind == "" {
		return nil, ErrFormat
	}
	f, err := p.file(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	most, keep := p.limits.file, 0
	if kind == "table" {
		most, keep = p.limits.table, int(p.limits.table)
	}
	info, err := f.Stat()
	if err != nil {
		return nil, ErrMoving
	}
	if info.Size() > most {
		return nil, &Limit{"文件过大", rel}
	}
	r, err := digest(ctx, f, keep)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || !r.steady {
		return nil, ErrMoving
	}
	c := &content{source: TableSource{File: rel, SHA256: r.sha256, Kind: kind}, raw: r.head}
	if kind == "table" {
		c.tables, err = parse(rel, r.head, p.limits.cells)
	}
	return c, err
}

// Tables shows the tables of a file, so that cells can be chosen.
func (s *Store) Tables(ctx context.Context, study refs.Study, dir, rel string) ([]*Table, error) {
	if err := s.allowed(study, useTable); err != nil {
		return nil, err
	}
	p, err := s.open(dir)
	if err != nil {
		return nil, err
	}
	defer p.close()
	c, err := p.table(ctx, rel)
	if err != nil {
		return nil, err
	}
	if err = s.allowed(study, useTable, Target{Path: rel, SHA256: c.source.SHA256}); err != nil {
		return nil, err
	}
	for _, t := range c.tables {
		for i := range t.Cells {
			t.Cells[i].Text = clipped(p.redact(t.Cells[i].Text))
		}
	}
	return c.tables, nil
}

// Import copies one table of a file.
func (s *Store) Import(ctx context.Context, study refs.Study, by refs.Actor, r Import, dir string) (refs.Object, error) {
	var x OldTable
	var runs []*evidence
	var kept map[string]*evidence // what the matches of the older version rest on
	return s.put(study, by, r.Head, "oldtable", r, dir, func() error {
		p, err := s.open(dir)
		if err != nil {
			return err
		}
		defer p.close()
		c, err := p.table(ctx, r.File)
		if err != nil {
			return err
		}
		if err = s.allowed(study, useTable, Target{Path: r.File, SHA256: c.source.SHA256}); err != nil {
			return err
		}
		if x, err = p.build(r, c); err != nil {
			return err
		}
		if runs, err = s.trustedRuns(ctx, study); err != nil || r.BaseVersion == 0 {
			return err
		}
		_, old, err := s.stored(study, r.ID, r.BaseVersion)
		kept = s.reread(study, old, false)
		return err
	}, func(tx *refs.Tx) (covered, error) {
		s.at("import")
		file, err := s.source(ctx, study, x.Source, dir)
		if err != nil {
			return nil, err
		}
		_, m, err := scriptMap(&tx.View)
		if err != nil {
			return nil, err
		}
		if m, err = s.live(ctx, study, m, x, dir); err != nil {
			return nil, err
		}
		if err = s.candidates(ctx, study, &x, runs, m); err != nil {
			return nil, err
		}
		old, err := base[OldTable](&tx.View, "oldtable", r.Head)
		if err != nil {
			return nil, err
		}
		if r.BaseVersion > 0 && old.Source.File != x.Source.File {
			return nil, invalid("file")
		}
		x.keep(old)
		if err = s.recheck(ctx, kept); err != nil {
			return nil, err
		}
		s.renew(study, &x, m, file, kept)
		x.By, x.At = tx.By(), tx.At()
		return x, nil
	})
}

// candidates lists the runs that a column may come from. Each of them is still
// what was read, or nothing is published.
func (s *Store) candidates(ctx context.Context, study refs.Study, x *OldTable, runs []*evidence, m ScriptMap) error {
	x.Candidates = []Likely{}
	for _, e := range runs {
		found := false
		for _, c := range x.Columns {
			if l, ok := c.likely(*x, e, m); ok {
				x.Candidates, found = append(x.Candidates, l), true
			}
		}
		if !found {
			continue
		}
		if err := s.unchanged(ctx, e); err != nil {
			return err
		}
	}
	return nil
}

// keep leaves a match in place where nothing that it rests on was stated anew.
func (x *OldTable) keep(old OldTable) {
	if old.Source != x.Source || old.Outcome != x.Outcome || old.Focal != x.Focal {
		return
	}
	before := map[string]Column{}
	for _, c := range old.Columns {
		before[c.Label] = c
	}
	for i := range x.Columns {
		c := &x.Columns[i]
		was := before[c.Label]
		same := was
		same.Match, same.Status, same.Reasons = c.Match, c.Status, c.Reasons
		if reflect.DeepEqual(same, *c) {
			*c = was
		}
	}
}

func (p *project) build(r Import, c *content) (OldTable, error) {
	x := OldTable{Source: c.source, Outcome: r.Outcome, Focal: r.Focal, Columns: []Column{}}
	if !p.clean(r.Outcome, r.Focal) {
		return x, invalid("outcome")
	}
	for _, label := range slices.Sorted(maps.Keys(r.Names)) {
		if !p.clean(label, r.Names[label]) {
			return x, invalid("names")
		}
	}
	labels := map[string]bool{}
	for _, in := range r.Columns {
		if err := in.check(p); err != nil {
			return x, err
		}
		if in.Label == "" || labels[in.Label] || !p.clean(in.Label) || clipped(in.Label) != in.Label {
			return x, invalid("columns.label")
		}
		labels[in.Label] = true
	}
	var err error
	if c.source.Kind == "table" {
		err = p.cells(&x, r, c)
	} else {
		err = p.typed(&x, r)
	}
	if err != nil {
		return x, err
	}
	for i := range x.Columns {
		x.Columns[i].Status, x.Columns[i].Reasons = judge(facts{})
	}
	x.Missing = x.missing()
	return x, nil
}

// typed takes numbers that the researcher read off an image or a text. The mark
// stays on the column for good.
func (p *project) typed(x *OldTable, r Import) error {
	if len(r.Columns) == 0 || r.Table != 0 {
		return invalid("columns")
	}
	places := 0
	for _, in := range r.Columns {
		if in.Values == nil || in.Cells != nil || len(in.Values.Terms) == 0 {
			return invalid("columns.values")
		}
		if places += 2*len(in.Values.Terms) + 2; places > p.limits.cells {
			return &Limit{"单元格过多", ""}
		}
		c := Column{Label: in.Label, Statement: in.Statement, Transcribed: true, TranscribedBy: "researcher", Unclear: []Unclear{}, Aside: []Aside{}}
		seen := map[string]bool{}
		for _, v := range in.Values.Terms {
			if v.Name == "" || seen[v.Name] || !p.clean(v.Name) {
				return invalid("columns.values")
			}
			seen[v.Name] = true
			t := Term{Name: v.Name, Label: v.Name}
			p.fill(&c, &t, Cell{Text: v.Estimate}, Cell{Text: v.SE})
			c.Terms = append(c.Terms, t)
		}
		c.N, _ = p.number(&c, "", fieldN, nil, Cell{Text: in.Values.N})
		c.R2, _ = p.number(&c, "", fieldR2, nil, Cell{Text: in.Values.R2})
		x.Columns = append(x.Columns, c)
	}
	return nil
}

func (p *project) cells(x *OldTable, r Import, c *content) error {
	n := r.Table
	if n == 0 && len(c.tables) == 1 {
		n = 1
	}
	if n < 1 || n > len(c.tables) {
		return invalid("table")
	}
	x.Source.Table = n
	t := c.tables[n-1]
	var layouts []Layout
	for _, in := range r.Columns {
		if in.Values != nil {
			return invalid("columns.values")
		}
		if in.Cells != nil {
			l := *in.Cells
			l.Label = in.Label
			layouts = append(layouts, l)
		}
	}
	if layouts == nil {
		var err error
		if layouts, err = t.detect(t.label(r)); err != nil {
			return err
		}
		p.label(layouts)
	} else if len(layouts) != len(r.Columns) {
		return invalid("columns.cells")
	}
	for _, in := range r.Columns {
		if !slices.ContainsFunc(layouts, func(l Layout) bool { return l.Label == in.Label }) {
			return invalid("columns.label")
		}
	}
	if len(layouts)*(len(t.counts[""])*min(t.body, t.Rows)+len(t.totals)) > mostPairs {
		return &Limit{"单元格过多", ""}
	}
	taken := map[Spot]bool{}
	for _, l := range layouts {
		col, err := p.column(t, l, r.Names, taken)
		if err != nil {
			return err
		}
		col.agree(t, r.Focal)
		for _, in := range r.Columns {
			if in.Label == l.Label {
				col.Statement = in.Statement
			}
		}
		x.Columns = append(x.Columns, col)
	}
	return nil
}

// mostPairs bounds the columns times the counts that could belong to any of them,
// each with the header over it.
const mostPairs = 4_000_000

// label gives every column its final name. It comes after cutting and hiding, which
// can make two names the same. The first of them keeps the name.
func (p *project) label(list []Layout) {
	taken := map[string]bool{}
	for i := range list {
		list[i].Label = clipped(p.redact(list[i].Label))
		taken[list[i].Label] = true
	}
	seen := map[string]bool{}
	for i := range list {
		name := []rune(list[i].Label)
		for n := i + 1; seen[list[i].Label] || n > i+1 && taken[list[i].Label]; n++ {
			end := fmt.Sprintf(" #%d", n)
			list[i].Label = string(name[:min(len(name), clip-len(end))]) + end
		}
		seen[list[i].Label] = true
	}
}

// label is what the table calls the focal term.
func (t *Table) label(r Import) string {
	for _, label := range slices.Sorted(maps.Keys(r.Names)) {
		if r.Names[label] == r.Focal {
			return label
		}
	}
	return r.Focal
}

// column reads the cells of one layout. An estimate or a standard error belongs
// to one column. A count may be printed once for several.
func (p *project) column(t *Table, l Layout, names map[string]string, taken map[Spot]bool) (Column, error) {
	c := Column{Label: l.Label, Unclear: []Unclear{}, Aside: []Aside{}, Terms: []Term{}}
	seen := map[string]bool{}
	get := func(s *Spot, own bool) (Cell, *Spot, error) {
		if s == nil {
			return Cell{}, nil, nil
		}
		cell := t.at(*s)
		if cell == nil || own && taken[cell.At] && !l.found {
			return Cell{}, nil, invalid("columns.cells")
		}
		if own {
			if l.found && (taken[cell.At] || cell.Span[1] > 1) {
				x := *cell
				x.Unclear = true // one cell over two columns belongs to neither
				return x, &Spot{x.At[0], x.At[1]}, nil
			}
			taken[cell.At] = true
		}
		return *cell, &Spot{cell.At[0], cell.At[1]}, nil
	}
	for _, at := range l.Terms {
		estimate, one, err := get(at.Estimate, true)
		if err != nil {
			return c, err
		}
		se, two, err := get(at.SE, true)
		if err != nil {
			return c, err
		}
		term := Term{Name: cmp.Or(names[at.Name], at.Name), Label: clipped(p.redact(at.Name)), Cell: one, SECell: two}
		if at.guess {
			se.Unclear = true // nothing says what the number in brackets is
		}
		if l.found && one != nil && t.unnamed(one[0]) {
			estimate.Unclear, se.Unclear = true, se.Unclear || two != nil
		}
		if term.Name = clipped(p.redact(term.Name)); term.Name == "" || seen[term.Name] || one == nil && !l.found {
			return c, invalid("columns.cells")
		}
		seen[term.Name] = true
		p.fill(&c, &term, estimate, se)
		c.Terms = append(c.Terms, term)
	}
	if len(c.Terms) == 0 {
		return c, invalid("columns.cells")
	}
	for _, a := range l.aside {
		if cell := t.at(a.at); cell != nil {
			c.Aside = append(c.Aside, Aside{clipped(p.redact(a.name)), &a.at, clipped(p.redact(cell.Text))})
		}
	}
	n, at, err := get(l.N, false)
	if err != nil {
		return c, err
	}
	c.NCell = at
	if l.found && at != nil && t.unnamed(at[0]) {
		n.Unclear = true
	}
	c.N, _ = p.number(&c, "", fieldN, at, n)
	r2, at, err := get(l.R2, false)
	c.R2Cell = at
	c.R2, _ = p.number(&c, "", fieldR2, at, r2)
	return c, err
}

// unnamed reports a row whose name may not be seen, or not read.
func (t *Table) unnamed(row int) bool {
	c := t.at(Spot{row, 1})
	return c != nil && c.Unclear
}

// agree looks at all counts that the table gives for a column: the rows that are
// called so, and what stands beside the focal estimate. When two differ, none of
// them is taken.
func (c *Column) agree(t *Table, focal string) {
	x := c.focal(focal)
	if x == nil {
		x = &c.Terms[0]
	}
	if x.Cell == nil || c.NCell == nil {
		return
	}
	places, known := []Spot{*c.NCell}, map[Spot]bool{*c.NCell: true}
	see := func(s Spot) {
		t.looked++
		if cell := t.at(s); cell != nil && !known[cell.At] && t.read(s, fieldN) != blank {
			places, known[cell.At] = append(places, cell.At), true
		}
	}
	for _, row := range t.totals {
		see(Spot{row, x.Cell[1]})
		if x.SECell != nil {
			see(Spot{row, x.SECell[1]})
		}
	}
	for _, s := range t.counted(*x.Cell) {
		see(s)
	}
	for _, s := range places[1:] {
		n, how := readNumber(t.at(s).Text, fieldN)
		if t.at(s).Unclear || how != clear || c.N == "" || !sameNumber(c.N, n.text, fieldN, 0) {
			c.N, c.Conflicts = "", places
			return
		}
	}
}

func (p *project) fill(c *Column, t *Term, estimate, se Cell) {
	var x shown
	t.Estimate, x = p.number(c, t.Name, fieldEstimate, t.Cell, estimate)
	t.Decimals, t.Stars = x.decimals, x.stars
	t.SE, _ = p.number(c, t.Name, fieldSE, t.SECell, se)
}

// number reads one cell, and keeps the source text of one that is unclear.
func (p *project) number(c *Column, term string, as field, at *Spot, cell Cell) (string, shown) {
	x, how := readNumber(cell.Text, as)
	if cell.Unclear || how == unclear {
		c.Unclear = append(c.Unclear, Unclear{term, as, at, clipped(p.redact(cell.Text))})
		return "", shown{}
	}
	return x.text, x
}

func (c Column) focal(name string) *Term {
	for i := range c.Terms {
		if name != "" && c.Terms[i].Name == name {
			return &c.Terms[i]
		}
	}
	return nil
}

// missing lists what neither the table nor the researcher has given.
func (x OldTable) missing() []string {
	out := []string{}
	add := func(empty bool, name string) {
		if empty {
			out = append(out, name)
		}
	}
	add(x.Outcome == "", "outcome")
	add(x.Focal == "", "focal")
	for _, c := range x.Columns {
		at := "columns[" + c.Label + "]."
		add(c.Spec == "", at+"spec")
		add(c.SamplePeriod == nil, at+"sample_period")
		add(c.Script == "", at+"script")
		add(c.Source == "", at+"source")
		t := c.focal(x.Focal)
		add(t == nil || t.Estimate == "", at+"estimate")
		add(t == nil || t.SE == "", at+"se")
		add(c.N == "" && len(c.Conflicts) == 0, at+"n")
		add(len(c.Conflicts) > 0, at+"n.conflict")
		for _, t := range c.Terms {
			if t.Name != x.Focal {
				add(t.Estimate == "", at+t.Name+".estimate")
				add(t.SE == "", at+t.Name+".se")
			}
		}
	}
	return out
}
