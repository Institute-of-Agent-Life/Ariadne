package inventory

import (
	"bytes"
	"context"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// ErrPreview refuses a confirmation of something that is no longer what the
// researcher saw.
var ErrPreview = errors.New("预览之后内容已改变，请重新预览")

// Match is the run that the researcher named for a column, with what was
// compared. It holds only as long as all that it is bound to stays what it was.
type Match struct {
	Run         refs.Ref   `json:"run"`
	Checks      []Check    `json:"checks"`
	Bound       Binding    `json:"bound"`
	ConfirmedBy refs.Actor `json:"confirmed_by"`
	At          time.Time  `json:"at"`
}

type Binding struct {
	TableSHA256      string `json:"table_sha256"`
	RunSHA256        string `json:"run_sha256"`
	ComparisonSHA256 string `json:"comparison_sha256"` // empty when there was none
	Script           *Proof `json:"script"`            // what shows that the stated script is the one of the run, unless their paths are the same
}

// Proof is an entry of the script map whose file had the content that the run
// kept. Without that content an entry says only where the script is now.
type Proof struct {
	RunPath string `json:"run_path"`
	DirPath string `json:"dir_path"`
	SHA256  string `json:"sha256"`
}

// proof looks in the map for the script that a column states. known says that the
// researcher called that file a script of this run, whatever is in it.
func (e *evidence) proof(m ScriptMap, said string) (p *Proof, known bool) {
	for _, x := range m.Entries {
		if x.Run != e.run || x.DirPath != said || said == "" {
			continue
		}
		known = true
		if x.SHA256 != "" && x.SHA256 == e.script(x.RunPath) {
			return &Proof{x.RunPath, x.DirPath, x.SHA256}, true
		}
	}
	return nil, known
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
	Fit      string `json:"fit"` // why the report of all terms does not bear the value out: absent, repeated, different or unread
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

	confirmed Status   // what the researcher has seen and confirmed, if that was before
	because   []string // the reasons at that time
}

// judge is the only place that decides a status. The order matters: a table that
// says something else than the run is not saved by its numbers, and nothing that
// was copied by hand gets past the numbers. Evidence that has become better since
// the confirmation lifts nothing until it is confirmed as well.
func judge(f facts) (Status, []string) {
	status, reasons := f.status()
	if f.confirmed != "" && slices.Index(ranks, status) > slices.Index(ranks, f.confirmed) {
		return f.confirmed, append(slices.Clone(f.because), "reconfirm")
	}
	return status, reasons
}

var ranks = []Status{Contradicted, Candidate, NumericMatch, Reproduced}

func (f facts) status() (Status, []string) {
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
func weigh(x OldTable, c Column, e *evidence, m ScriptMap, file *content) (facts, []Check) {
	f := facts{matched: true, transcribed: c.Transcribed}
	if e.model == nil {
		f.absent = []string{"model_report"}
		return f, []Check{}
	}
	c.stated(x, e, m, &f)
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
	if e.comparison != nil && file != nil && file.tables != nil && !c.located(x, e, file) {
		f.unproven = append(f.unproven, "column")
	}
	return f, checks
}

// stated compares what the table or its source says with what the run did.
func (c Column) stated(x OldTable, e *evidence, m ScriptMap, f *facts) {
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
		// A row without a standard error may be a statistic and no term at all.
		if t.Estimate != "" && t.SE != "" && !e.knows(t.Name) && !slices.Contains(f.against, "controls") {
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
	result := func(name, how string) {
		switch how {
		case "open":
			open(name)
		case "against":
			f.against = append(f.against, name)
		}
	}
	result("sample_period", periods(c.SamplePeriod, e.period))
	result("source", c.data(e))
	result("script", c.runs(e, m))
	slices.Sort(f.against)
	slices.Sort(f.unproven)
}

// periods compares months, days or years. With another precision only periods that
// have nothing in common are known to differ.
func periods(said, did []string) string {
	for _, p := range [][]string{said, did} {
		if len(p) != 2 || !month.MatchString(p[0]) || !month.MatchString(p[1]) || len(p[0]) != len(p[1]) {
			return "open"
		}
	}
	first := func(s string) string { return (s + "-01-01")[:len("2000-01-01")] }
	last := func(s string) string { return s + "-12-31"[min(len(s)-len("2000"), len("-12-31")):] }
	switch {
	case slices.Equal(said, did):
		return ""
	case len(said[0]) == len(did[0]), last(said[1]) < first(did[0]), last(did[1]) < first(said[0]):
		return "against"
	}
	return "open"
}

// data compares the stated source with the files that the variables of the model
// come from. That a file is among the inputs of the run is not enough.
func (c Column) data(e *evidence) string {
	if c.Source == "" {
		return "open"
	}
	files := e.data
	if files == nil {
		files = e.files("input")
	}
	switch {
	case slices.Equal(e.data, []string{c.Source}):
		return ""
	case slices.Contains(files, c.Source): // one of several, or not known to be the one
		return "open"
	case slices.Contains(e.files("input"), c.Source) || !namesake(files, c.Source):
		return "against"
	}
	return "open"
}

func (c Column) runs(e *evidence, m ScriptMap) string {
	files := e.files("script")
	if slices.Contains(files, c.Script) {
		return ""
	}
	p, known := e.proof(m, c.Script)
	switch {
	case p != nil:
		return ""
	case c.Script == "" || known || namesake(files, c.Script):
		return "open"
	}
	return "against"
}

// namesake finds a file of the same name in another folder.
func namesake(files []string, name string) bool {
	return slices.ContainsFunc(files, func(p string) bool { return path.Base(p) == path.Base(name) })
}

func ordered(list []string) []string { return slices.Compact(slices.Sorted(slices.Values(list))) }

// checks compares every number of the column, and wants the three of the focal
// term.
func (c Column) checks(focal string, e *evidence, f *facts) []Check {
	out := []Check{}
	add := func(term string, as field, at *Spot, text string) {
		if text == "" {
			switch {
			case slices.ContainsFunc(c.Unclear, func(u Unclear) bool { return u.Field == as && (as == fieldN || u.Term == term) }):
				f.absent = append(f.absent, "unclear:"+Check{Term: term, Field: as}.name())
			case term == focal || as == fieldN:
				f.absent = append(f.absent, "absent:"+string(as))
			default:
				f.absent = append(f.absent, "absent:"+Check{Term: term, Field: as}.name())
			}
			return
		}
		_, after, _ := strings.Cut(text, ".")
		value, gap := e.value(term, as, len(after))
		x := Check{Term: term, Cell: at, Field: as, Shown: text, RunValue: value, Fit: gap}
		var ok bool
		x.Rounded, x.Tie, ok = round(value, len(after))
		x.Equal = ok && gap == "" && x.Rounded == text
		out = append(out, x)
		if gap != "" {
			f.absent = append(f.absent, "fit_"+gap+":"+x.name())
		}
		if !ok {
			f.absent = append(f.absent, "unchecked:"+x.name())
		} else if x.Rounded != text {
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
	return out
}

// located reports whether the comparison of the run read this very column. It
// splits lines into fields as the comparison does, and looks which cell each of
// the three fields lies in. All of them have to lie in the cells of this column,
// and the cells have to belong to it: a reading from another column or another
// table proves nothing, however equal the number is. In a file that the run was not
// compared with, which is a gap of its own, only the estimate can be looked for.
func (c Column) located(x OldTable, e *evidence, file *content) bool {
	t := c.focal(x.Focal)
	d, rule := e.comparison.NumericDetails, e.manifest.Extract
	if t == nil || d == nil || rule == nil || t.Cell == nil || t.SECell == nil || c.NCell == nil {
		return false
	}
	grid := file.tables[x.Source.Table-1] // the digest says that it is the file of the import
	for _, r := range []struct {
		line  int
		field int
		cell  *Spot
	}{{d.Estimate.Reference.Line, rule.Estimate.EstimateField, t.Cell}, {d.SE.Reference.Line, rule.Estimate.SEField, t.SECell}, {d.N.Reference.Line, rule.N.Field, c.NCell}} {
		from, to, ok := token(file.raw, r.line, r.field)
		if !ok || !grid.at(*r.cell).holds(from, to) {
			return false
		}
		if e.reference != x.Source.SHA256 {
			return true
		}
	}
	return grid.belongs(*t.Cell, *t.SECell, errorHead) &&
		(grid.belongs(*t.Cell, *c.NCell, countHead) || grid.at(*c.NCell).covers(t.SECell[1]))
}

func (c *Cell) holds(from, to int) bool { return c.from <= from && to <= c.to }

func (c *Cell) covers(col int) bool { return c.At[1] <= col && col < c.At[1]+c.Span[1] }

// belongs reports whether a cell goes with an estimate: it stands in the same
// column or spans it, or in the same row under a header that does not name another
// column of results.
func (t *Table) belongs(estimate, other Spot, name *regexp.Regexp) bool {
	c := t.at(other)
	if c.covers(estimate[1]) {
		return true
	}
	if c.At[0] > estimate[0] || estimate[0] >= c.At[0]+c.Span[0] {
		return false
	}
	head := func(col int, name *regexp.Regexp) (string, bool) {
		for row := min(estimate[0], c.At[0]) - 1; row > 0; row-- {
			if above := t.at(Spot{row, col}); above != nil {
				if m := name.FindStringSubmatch(above.Text); m != nil {
					return m[1], true
				}
			}
		}
		return "", false
	}
	if _, another := head(c.At[1], estimateHead); another {
		return false
	}
	whose, named := head(c.At[1], name)
	mine, _ := head(estimate[1], estimateHead)
	return !named || whose == "" || whose == mine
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

// trustedRuns reads every trusted run that can be named for a column.
func (s *Store) trustedRuns(ctx context.Context, study refs.Study) ([]*evidence, error) {
	if s.Trust == nil {
		return nil, ErrUnwired
	}
	runs, err := s.Trust.Trusted(study)
	if err != nil {
		return nil, err
	}
	var out []*evidence
	for _, r := range runs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if e, err := s.evidence(study, r, useTable); err == nil && e.model != nil {
			out = append(out, e)
		}
	}
	return out, nil
}

// likely says whether a run gives the estimate that a column shows.
func (c Column) likely(x OldTable, e *evidence, m ScriptMap) (Likely, bool) {
	f, checks := weigh(x, c, e, m, nil)
	l := Likely{Column: c.Label, Run: e.run, Equal: []string{}, Different: append([]string{}, slices.Concat(f.different, f.absent)...), Against: append([]string{}, f.against...)}
	same := false
	for _, k := range checks {
		if k.Equal {
			l.Equal = append(l.Equal, k.name())
			same = same || k.Term == x.Focal && k.Field == fieldEstimate
		}
	}
	return l, same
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
	Table   refs.Ref `json:"table"`
	Column  string   `json:"column"`
	Run     refs.Ref `json:"run"`
	Checks  []Check  `json:"checks"`
	Bound   Binding  `json:"bound"`
	Status  Status   `json:"status"` // after the confirmation
	Reasons []string `json:"reasons"`
	SHA256  string   `json:"preview_sha256"`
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

// pairing is a column and a run with everything that was read about them.
type pairing struct {
	ref   refs.Ref // of the table
	table OldTable
	col   Column
	run   *evidence
	file  *content
}

// Preview compares a column with a run and writes nothing.
func (s *Store) Preview(ctx context.Context, study refs.Study, r MatchRequest, dir string) (Preview, error) {
	p, err := s.pair(ctx, study, r, dir)
	if err != nil {
		return Preview{}, err
	}
	_, m, err := s.ScriptMap(study)
	if err != nil {
		return Preview{}, err
	}
	return p.preview(m)
}

func (s *Store) pair(ctx context.Context, study refs.Study, r MatchRequest, dir string) (*pairing, error) {
	if r.BaseVersion == 0 {
		return nil, invalid("base_version")
	}
	if err := s.apart(dir); err != nil {
		return nil, err
	}
	o, x, err := s.stored(study, r.ID, r.BaseVersion)
	if err != nil {
		return nil, err
	}
	i, err := x.column(r.Column)
	if err != nil {
		return nil, err
	}
	p := &pairing{ref: o.Ref, table: x, col: x.Columns[i]}
	if p.file, err = s.source(ctx, study, x.Source, dir); err != nil {
		return nil, err
	}
	p.run, err = s.evidence(study, r.Run, useTable)
	return p, err
}

// column finds the one column of a name. A name that stands for two says nothing
// about which of them the researcher has looked at.
func (x OldTable) column(label string) (int, error) {
	found := -1
	for i, c := range x.Columns {
		if c.Label == label {
			if found >= 0 {
				return 0, invalid("column")
			}
			found = i
		}
	}
	if found < 0 {
		return 0, invalid("column")
	}
	return found, nil
}

// preview reads nothing, so that it gives the same under the lock as before
// unless the script map says something else by then.
func (p *pairing) preview(m ScriptMap) (Preview, error) {
	f, checks := weigh(p.table, p.col, p.run, m, p.file)
	proof, _ := p.run.proof(m, p.col.Script)
	x := Preview{Table: p.ref, Column: p.col.Label, Run: p.run.run, Checks: checks, Bound: Binding{p.table.Source.SHA256, p.run.run.SHA256, p.run.compared, proof}}
	x.Status, x.Reasons = judge(f)
	var err error
	x.SHA256, err = refs.Digest(x)
	return x, err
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
	var p *pairing
	look := func() error {
		var err error
		if p, err = s.pair(ctx, study, r, dir); err != nil {
			return err
		}
		_, m, err := s.ScriptMap(study)
		if err == nil {
			_, err = p.confirmed(m, r)
		}
		return err
	}
	return s.put(study, by, r.Head, "oldtable", r, dir, look, func(tx *refs.Tx) (any, error) {
		s.at("confirm")
		if err := s.still(ctx, study, p, dir); err != nil {
			return nil, err
		}
		_, m, err := scriptMap(&tx.View)
		if err != nil {
			return nil, err
		}
		v, err := p.confirmed(m, r)
		if err != nil {
			return nil, err
		}
		x, err := base[OldTable](&tx.View, "oldtable", r.Head)
		if err != nil {
			return nil, err
		}
		i, err := x.column(r.Column)
		if err != nil {
			return nil, err
		}
		c := &x.Columns[i]
		c.Match = &Match{r.Run, v.Checks, v.Bound, tx.By(), tx.At()}
		c.Status, c.Reasons = v.Status, v.Reasons
		x.By, x.At = tx.By(), tx.At()
		return x, nil
	})
}

// confirmed gives the preview that the request names.
func (p *pairing) confirmed(m ScriptMap, r MatchRequest) (Preview, error) {
	v, err := p.preview(m)
	if err == nil && v.SHA256 != r.PreviewSHA256 {
		err = ErrPreview
	}
	return v, err
}

// still checks just before a match is published that what it rests on is what
// was compared. The data of the run are not read again, only what was used.
func (s *Store) still(ctx context.Context, study refs.Study, p *pairing, dir string) error {
	if err := s.admitted(study, p.run); err != nil {
		return err
	}
	if _, err := s.source(ctx, study, p.table.Source, dir); err != nil {
		return err
	}
	if err := s.unchanged(ctx, p.run); errors.Is(err, ErrRun) {
		return ErrPreview
	} else if err != nil {
		return err
	}
	return nil
}

// admitted asks again whether a run may be used.
func (s *Store) admitted(study refs.Study, e *evidence) error {
	if err := s.trusted(study, e.run); err != nil {
		return err
	}
	return s.allowed(study, useTable, Target{Run: e.run.ID, SHA256: e.run.SHA256})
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
	if err := s.apart(dir); err != nil {
		return View{}, err
	}
	o, x, err := s.stored(study, id, 0)
	if err != nil {
		return View{}, err
	}
	_, m, err := s.ScriptMap(study)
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
			f = s.again(study, x, *c, m, file)
		}
		c.Status, c.Reasons = judge(f)
	}
	return View{o.Ref, x}, nil
}

// again collects the facts about a confirmed match anew.
func (s *Store) again(study refs.Study, x OldTable, c Column, m ScriptMap, file *content) facts {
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
	if was := c.Match.Bound.Script; was != nil {
		if p, _ := e.proof(m, c.Script); p == nil || *p != *was {
			f.lapsed = []string{"script_changed"}
			return f
		}
	}
	f, _ = weigh(x, c, e, m, file)
	f.confirmed, f.because = c.Status, c.Reasons
	return f
}
