package inventory

import (
	"bytes"
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// ErrPreview refuses a confirmation of something that is no longer what the
// researcher saw.
var ErrPreview = errors.New("预览之后内容已改变，请重新预览")

// Match is the run that the researcher named for a column, with what was
// compared. It holds only as long as the three files stay what they were.
type Match struct {
	Run         refs.Ref   `json:"run"`
	Checks      []Check    `json:"checks"`
	Supplement  []string   `json:"supplement"` // fields that the comparison of the run left out, checked here by their cells
	Bound       Binding    `json:"bound"`
	ConfirmedBy refs.Actor `json:"confirmed_by"`
	At          time.Time  `json:"at"`
}

type Binding struct {
	TableSHA256      string `json:"table_sha256"`
	RunSHA256        string `json:"run_sha256"`
	ComparisonSHA256 string `json:"comparison_sha256"` // empty when there was none
}

// Check compares one cell. Rounded is the value of the run with the decimals of
// the table, where an exact half goes away from zero.
type Check struct {
	Term     string `json:"term"`
	Cell     *Spot  `json:"cell"`
	Field    field  `json:"field"`
	Shown    string `json:"shown"`
	RunValue string `json:"run_value"`
	Rounded  string `json:"rounded"`
	Equal    bool   `json:"equal"`
	Tie      bool   `json:"tie"`
}

func (c Check) name() string { return c.Term + "." + string(c.Field) }

// facts are all that the status of a column depends on.
type facts struct {
	matched     bool
	lapsed      []string // what a match rested on and that is no longer so
	against     []string // stated otherwise than the run has it
	different   []string // cells
	absent      []string // cells that are needed and not there, or that the run says nothing about
	unproven    []string // what keeps equal numbers from being a reproduction
	transcribed bool
}

// judge is the only place that decides a status. The order matters: a table that
// says something else than the run is not saved by its numbers, and nothing that
// was copied by hand gets past the numbers.
func judge(f facts) (Status, []string) {
	switch {
	case !f.matched:
		return Candidate, []string{"no_run"}
	case len(f.lapsed) > 0:
		return Candidate, f.lapsed
	case len(f.against) > 0:
		return Contradicted, f.against
	case len(f.different)+len(f.absent) > 0:
		return Candidate, slices.Concat(f.different, f.absent)
	case f.transcribed:
		return NumericMatch, slices.Concat([]string{"transcribed"}, f.unproven)
	case len(f.unproven) > 0:
		return NumericMatch, f.unproven
	}
	return Reproduced, []string{}
}

// weigh collects the facts about a column and a run, except for the
// confirmation and for what has lapsed.
func weigh(x OldTable, c Column, e *evidence, file *content) (facts, []Check, []string) {
	f := facts{matched: true, transcribed: c.Transcribed}
	if e.model == nil {
		f.absent = []string{"model_report"}
		return f, []Check{}, nil
	}
	c.stated(x, e, &f)
	checks := c.checks(x.Focal, e, &f)
	switch {
	case e.comparison == nil:
		f.unproven = append(f.unproven, "comparison")
	case !e.comparison.Reproduced:
		f.unproven = append(f.unproven, "not_reproduced")
	}
	if e.reference != x.Source.SHA256 {
		f.unproven = append(f.unproven, "reference")
	}
	var supplement []string
	if e.comparison != nil && file != nil && file.tables != nil {
		own := false
		if own, supplement = c.located(x, e, file); !own {
			f.unproven = append(f.unproven, "column")
		}
	}
	return f, checks, supplement
}

// stated compares what the table or its source says with what the run did.
func (c Column) stated(x OldTable, e *evidence, f *facts) {
	run := e.model.Expected
	text := func(name, said, did string) {
		if said != "" && said != did {
			f.against = append(f.against, name)
		}
	}
	list := func(name string, said, did []string) {
		if said != nil && !slices.Equal(ordered(said), ordered(did)) {
			f.against = append(f.against, name)
		}
	}
	text("outcome", x.Outcome, run.Outcome)
	text("focal", x.Focal, e.manifest.Target.Term)
	list("controls", c.Controls, slices.DeleteFunc(slices.Clone(run.Terms), func(t string) bool { return t == x.Focal }))
	for _, t := range c.Terms {
		if !e.knows(t.Name) && !slices.Contains(f.against, "controls") {
			f.against = append(f.against, "controls")
		}
	}
	list("fixed_effects", c.FixedEffects, run.FixedEffects)
	text("se_type", c.SEType, run.Inference.SEType)
	cluster := ""
	if run.Inference.Cluster != nil {
		cluster = *run.Inference.Cluster
	}
	text("cluster", c.Cluster, cluster)

	// The rest has to be stated and has to agree before numbers mean more.
	open := func(name string) { f.unproven = append(f.unproven, name) }
	if x.Outcome == "" {
		open("outcome")
	}
	flag, named := e.model.Flags["--spec"]
	switch {
	case c.Spec != "" && (named && c.Spec == flag || e.manifest.Spec != nil && c.Spec == e.manifest.Spec.Model):
	case c.Spec != "" && named:
		f.against = append(f.against, "spec")
	default:
		open("spec")
	}
	switch s := c.SamplePeriod; {
	case s == nil || len(e.period) != 2 || len(s[0]) != len(e.period[0]):
		open("sample_period")
	case !slices.Equal(s, e.period):
		f.against = append(f.against, "sample_period")
	}
	for name, said := range map[string]string{"script": c.Script, "source": c.Source} {
		role := map[string]string{"script": "script", "source": "input"}[name]
		files := e.files(role)
		if name == "script" {
			files = append(files, e.mapped...)
		}
		switch {
		case slices.Contains(files, said):
		case said == "" || slices.ContainsFunc(files, func(p string) bool { return path.Base(p) == path.Base(said) }):
			open(name) // not stated, or a file of that name in another folder
		default:
			f.against = append(f.against, name)
		}
	}
	slices.Sort(f.against)
	slices.Sort(f.unproven)
}

func ordered(list []string) []string { return slices.Compact(slices.Sorted(slices.Values(list))) }

// checks compares every number of the column, and wants the three of the focal
// term.
func (c Column) checks(focal string, e *evidence, f *facts) []Check {
	out := []Check{}
	add := func(term string, as field, at *Spot, text string) {
		if text == "" {
			if term == focal || as == fieldN {
				f.absent = append(f.absent, "absent:"+string(as))
			}
			return
		}
		_, after, _ := strings.Cut(text, ".")
		value, agree := e.value(term, as, len(after))
		x := Check{Term: term, Cell: at, Field: as, Shown: text, RunValue: value}
		var ok bool
		x.Rounded, x.Tie, ok = round(value, len(after))
		x.Equal = ok && agree && x.Rounded == text
		out = append(out, x)
		if !ok {
			f.absent = append(f.absent, "unchecked:"+x.name())
		} else if !x.Equal {
			f.different = append(f.different, "different:"+x.name())
		}
	}
	if c.focal(focal) == nil {
		f.absent = append(f.absent, "absent:focal")
	}
	for _, t := range c.Terms {
		add(t.Name, fieldEstimate, t.Cell, t.Estimate)
		add(t.Name, fieldSE, t.SECell, t.SE)
	}
	add(focal, fieldN, c.NCell, c.N)
	for _, u := range c.Unclear {
		if u.Term != focal && u.Field != fieldN && u.Field != fieldR2 {
			f.absent = append(f.absent, "unclear:"+u.Term+"."+string(u.Field))
		}
	}
	return out
}

// located reports whether the comparison of the run read this very column. It
// splits lines into fields as the comparison does, and looks which cell each of
// the three fields lies in. The estimate has to lie in this column, and the others
// too unless they are no numbers of this table at all. Those are returned.
func (c Column) located(x OldTable, e *evidence, file *content) (bool, []string) {
	t := c.focal(x.Focal)
	d, rule := e.comparison.NumericDetails, e.manifest.Extract
	if t == nil || d == nil || rule == nil {
		return false, nil
	}
	grid := file.tables[x.Source.Table-1] // the digest says that it is the file of the import
	var supplement []string
	for _, r := range []struct {
		as    field
		line  int
		field int
		cell  *Spot
	}{{fieldEstimate, d.Estimate.Reference.Line, rule.Estimate.EstimateField, t.Cell},
		{fieldSE, d.SE.Reference.Line, rule.Estimate.SEField, t.SECell}, {fieldN, d.N.Reference.Line, rule.N.Field, c.NCell}} {
		from, to, ok := token(file.raw, r.line, r.field)
		if r.cell != nil && ok && grid.at(*r.cell).holds(from, to) {
			continue
		}
		if r.as == fieldEstimate || ok && grid.number(from, to) {
			return false, nil
		}
		supplement = append(supplement, string(r.as))
	}
	return true, supplement
}

func (c *Cell) holds(from, to int) bool { return c.from <= from && to <= c.to }

// number reports whether a place lies in a cell that holds a number.
func (t *Table) number(from, to int) bool {
	return slices.ContainsFunc(t.Cells, func(c Cell) bool {
		_, one := readNumber(c.Text, fieldSE)
		_, two := readNumber(c.Text, fieldEstimate)
		return c.holds(from, to) && (one == clear || two == clear)
	})
}

// token finds a field of a line, both counted from one.
func token(raw []byte, line, field int) (from, to int, ok bool) {
	for ; line > 1; line-- {
		i := bytes.IndexByte(raw[from:], '\n')
		if i < 0 {
			return 0, 0, false
		}
		from += i + 1
	}
	if line < 1 {
		return 0, 0, false
	}
	end := len(raw)
	if i := bytes.IndexByte(raw[from:], '\n'); i >= 0 {
		end = from + i
	}
	for at := from; at < end; at++ {
		if raw[at] == ' ' || raw[at] == '\t' || raw[at] == '\r' {
			continue
		}
		to = at
		for to < end && raw[to] != ' ' && raw[to] != '\t' && raw[to] != '\r' {
			to++
		}
		if field--; field == 0 {
			return at, to, true
		}
		at = to
	}
	return 0, 0, false
}

// likely compares every column with every trusted run.
func (s *Store) likely(ctx context.Context, study refs.Study, x OldTable) ([]Likely, error) {
	out := []Likely{}
	if s.Trust == nil {
		return nil, ErrUnwired
	}
	runs, err := s.Trust.Trusted(study)
	if err != nil {
		return nil, err
	}
	for _, r := range runs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		e, err := s.evidence(study, r, useTable)
		if err != nil || e.model == nil {
			continue // it cannot be named for a column either
		}
		for _, c := range x.Columns {
			f, checks, _ := weigh(x, c, e, nil)
			l := Likely{Column: c.Label, Run: r, Equal: []string{}, Different: append([]string{}, slices.Concat(f.different, f.absent)...), Against: append([]string{}, f.against...)}
			same := false
			for _, k := range checks {
				if k.Equal {
					l.Equal = append(l.Equal, k.name())
					same = same || k.Term == x.Focal && k.Field == fieldEstimate
				}
			}
			if same {
				out = append(out, l)
			}
		}
	}
	return out, nil
}

// MatchRequest names a run for a column. The confirmation repeats the request
// with the digest of the preview.
type MatchRequest struct {
	Head
	Column        string   `json:"column"`
	Run           refs.Ref `json:"run"`
	PreviewSHA256 string   `json:"preview_sha256"`
}

// Preview is what a confirmation would write.
type Preview struct {
	Table      refs.Ref `json:"table"`
	Column     string   `json:"column"`
	Run        refs.Ref `json:"run"`
	Checks     []Check  `json:"checks"`
	Supplement []string `json:"supplement"`
	Bound      Binding  `json:"bound"`
	Status     Status   `json:"status"` // after the confirmation
	Reasons    []string `json:"reasons"`
	SHA256     string   `json:"preview_sha256"`
}

func (s *Store) stored(study refs.Study, id string, version int) (refs.Object, OldTable, error) {
	var o refs.Object
	err := s.Journal.Read(study, []refs.Lock{refs.Library}, func(v *refs.View) (err error) {
		if version == 0 {
			o, err = v.Latest("oldtable", id)
		} else {
			o, err = v.Version("oldtable", id, version)
		}
		return err
	})
	if err != nil {
		return o, OldTable{}, err
	}
	x, err := refs.Read[OldTable](o)
	return o, x, err
}

// Preview compares a column with a run and writes nothing.
func (s *Store) Preview(ctx context.Context, study refs.Study, r MatchRequest, dir string) (Preview, error) {
	p, _, err := s.preview(ctx, study, r, dir)
	return p, err
}

func (s *Store) preview(ctx context.Context, study refs.Study, r MatchRequest, dir string) (Preview, TableSource, error) {
	fail := func(err error) (Preview, TableSource, error) { return Preview{}, TableSource{}, err }
	if r.BaseVersion == 0 {
		return fail(invalid("base_version"))
	}
	o, x, err := s.stored(study, r.ID, r.BaseVersion)
	if err != nil {
		return fail(err)
	}
	i := slices.IndexFunc(x.Columns, func(c Column) bool { return c.Label == r.Column })
	if i < 0 {
		return fail(invalid("column"))
	}
	file, err := s.source(ctx, study, x.Source, dir)
	if err != nil {
		return fail(err)
	}
	e, err := s.evidence(study, r.Run, useTable)
	if err != nil {
		return fail(err)
	}
	f, checks, supplement := weigh(x, x.Columns[i], e, file)
	p := Preview{Table: o.Ref, Column: r.Column, Run: r.Run, Checks: checks, Supplement: supplement, Bound: Binding{x.Source.SHA256, r.Run.SHA256, e.compared}}
	p.Status, p.Reasons = judge(f)
	p.SHA256, err = refs.Digest(p)
	return p, x.Source, err
}

// ErrSource refuses to compare a table whose file is another one by now.
var ErrSource = errors.New("旧表的原文件已改变，请重新导入")

// source reads the file of a table again.
func (s *Store) source(ctx context.Context, study refs.Study, from TableSource, dir string) (*content, error) {
	if err := s.allowed(study, useTable, Target{Path: from.File, SHA256: from.SHA256}); err != nil {
		return nil, err
	}
	p, err := s.open(dir)
	if err != nil {
		return nil, err
	}
	defer p.close()
	c, err := p.table(ctx, from.File)
	if err == nil && c.source.SHA256 != from.SHA256 {
		err = ErrSource
	}
	return c, err
}

// Confirm writes the match that a preview showed.
func (s *Store) Confirm(ctx context.Context, study refs.Study, by refs.Actor, r MatchRequest, dir string) (refs.Object, error) {
	var p Preview
	var from TableSource
	look := func() (err error) {
		if p, from, err = s.preview(ctx, study, r, dir); err == nil && p.SHA256 != r.PreviewSHA256 {
			err = ErrPreview
		}
		return err
	}
	return s.put(study, by, r.Head, "oldtable", r, look, func(tx *refs.Tx) (any, error) {
		s.at("confirm")
		if err := s.still(ctx, study, p, from, dir); err != nil {
			return nil, err
		}
		x, err := base[OldTable](&tx.View, "oldtable", r.Head)
		if err != nil {
			return nil, err
		}
		for i := range x.Columns {
			if c := &x.Columns[i]; c.Label == r.Column {
				c.Match = &Match{r.Run, p.Checks, p.Supplement, p.Bound, tx.By(), tx.At()}
				c.Status, c.Reasons = p.Status, p.Reasons
			}
		}
		x.By, x.At = tx.By(), tx.At()
		return x, nil
	})
}

// still checks just before a match is published that what it rests on is what
// was compared, without reading the whole run again.
func (s *Store) still(ctx context.Context, study refs.Study, p Preview, from TableSource, dir string) error {
	if err := s.trusted(study, p.Run); err != nil {
		return err
	}
	if err := s.allowed(study, useTable, Target{Run: p.Run.ID, SHA256: p.Run.SHA256}); err != nil {
		return err
	}
	if _, err := s.source(ctx, study, from, dir); err != nil {
		return err
	}
	run, err := s.sealed(p.Run.ID, "run.json")
	if err != nil || fs.Hash(run) != p.Bound.RunSHA256 {
		return ErrPreview
	}
	compared, err := s.sealed(p.Run.ID, "comparison.json")
	if err != nil || digestOf(compared) != p.Bound.ComparisonSHA256 {
		return ErrPreview
	}
	return nil
}

// View is an old table with the status that its columns have now.
type View struct {
	Ref   refs.Ref `json:"ref"`
	Table OldTable `json:"table"`
}

// Table reads the newest version and judges every column again. What is stored
// says how things stood at the confirmation. A match whose table, run or
// comparison is no longer the same, or cannot be looked at, falls back.
func (s *Store) Table(ctx context.Context, study refs.Study, id, dir string) (View, error) {
	o, x, err := s.stored(study, id, 0)
	if err != nil {
		return View{}, err
	}
	if err = s.allowed(study, useTable, Target{Path: x.Source.File, SHA256: x.Source.SHA256}); err != nil {
		return View{}, err
	}
	var file *content
	lapsed := ""
	if slices.ContainsFunc(x.Columns, func(c Column) bool { return c.Match != nil }) {
		file, err = s.source(ctx, study, x.Source, dir)
		switch {
		case ctx.Err() != nil:
			return View{}, ctx.Err()
		case errors.Is(err, ErrSource):
			lapsed = "table_changed"
		case err != nil:
			lapsed = "table_unread"
		}
	}
	for i := range x.Columns {
		c := &x.Columns[i]
		f := facts{matched: c.Match != nil}
		if f.matched && lapsed != "" {
			f.lapsed = []string{lapsed}
		} else if f.matched {
			f = s.again(study, x, *c, file)
		}
		c.Status, c.Reasons = judge(f)
	}
	return View{o.Ref, x}, nil
}

// again collects the facts about a confirmed match anew.
func (s *Store) again(study refs.Study, x OldTable, c Column, file *content) facts {
	f := facts{matched: true, lapsed: []string{"run_untrusted"}}
	if s.trusted(study, c.Match.Run) != nil || s.allowed(study, useTable, Target{Run: c.Match.Run.ID, SHA256: c.Match.Run.SHA256}) != nil {
		return f
	}
	e, err := s.evidence(study, c.Match.Run, useTable)
	if err != nil {
		f.lapsed = []string{"run_changed"}
		return f
	}
	if e.compared != c.Match.Bound.ComparisonSHA256 {
		f.lapsed = []string{"comparison_changed"}
		return f
	}
	f, _, _ = weigh(x, c, e, file)
	return f
}
