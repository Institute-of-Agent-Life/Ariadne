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
	Lapsed      bool       `json:"lapsed"` // it held no more when it was last judged, and nothing here says what the run gave
}

type Binding struct {
	TableSHA256      string `json:"table_sha256"`
	RunSHA256        string `json:"run_sha256"`
	ComparisonSHA256 string `json:"comparison_sha256"` // empty when there was none
	Script           *Proof `json:"script"`            // what shows that the stated script is the one of the run, unless only their paths do
}

// Proof is an entry of the script map whose file had the content that the run
// kept, and has it still. Without that an entry says only where the script is now.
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
		if slices.Contains(f.because, "reconfirm") {
			return f.confirmed, f.because
		}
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

// data compares the stated source with the one file that all variables of the
// model come from. With several files, or none that is known, no single source
// can be proven or refuted.
func (c Column) data(e *evidence) string {
	switch {
	case c.Source == "" || len(e.data) != 1:
		return "open"
	case c.Source == e.data[0]:
		return ""
	case slices.Contains(e.files("input"), c.Source) || !namesake(e.data, c.Source):
		return "against"
	}
	return "open"
}

func (c Column) runs(e *evidence, m ScriptMap) string {
	files := e.files("script")
	p, known := e.proof(m, c.Script)
	switch {
	case p != nil, !known && slices.Contains(files, c.Script): // what the researcher said goes before the name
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
	doubted := map[string]bool{}
	for _, u := range c.Unclear {
		if u.Field == fieldN {
			u.Term = focal
		}
		doubted[Check{Term: u.Term, Field: u.Field}.name()] = true
	}
	add := func(term string, as field, at *Spot, text string) {
		if text == "" {
			switch {
			case as == fieldN && len(c.Conflicts) > 0:
				f.absent = append(f.absent, "conflict:"+string(as))
			case doubted[Check{Term: term, Field: as}.name()]:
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
	return grid.together(*t.Cell, *t.SECell, *c.NCell)
}

func (c *Cell) holds(from, to int) bool { return c.from <= from && to <= c.to }

func (c *Cell) covers(col int) bool { return c.At[1] <= col && col < c.At[1]+c.Span[1] }

// together reports whether the header and the names of the rows show that the
// three numbers make up one column of results. Where they leave it open the
// answer is no.
func (t *Table) together(estimate, se, n Spot) bool {
	return t.header(estimate)*t.Cols <= mostPlaces && t.at(estimate).Span[1] == 1 && t.errorOf(estimate, se) && (t.alongside(estimate, t.at(n), countHead) || t.countBelow(estimate, se, n))
}

// header is the end of the rows over an estimate that name columns: all above the
// first one with numbers.
func (t *Table) header(estimate Spot) int { return min(t.body, estimate[0]) }

// errorOf accepts the cell under the estimate, before another row has a name and
// under a header that names the column, and the one beside it under a header that
// makes the two a pair.
func (t *Table) errorOf(estimate, se Spot) bool {
	c := t.at(se)
	if c.Span[1] != 1 {
		return false
	}
	if c.At[1] == estimate[1] {
		for row := estimate[0] + 1; row <= c.At[0]; row++ {
			if name := t.at(Spot{row, 1}); name != nil && (name.Text != "" || name.Unclear) {
				return false
			}
		}
		names, ok := t.groups(t.header(estimate), 0, estimate[1])
		return c.At[0] > estimate[0] && ok && strings.Join(names, "") != ""
	}
	return t.alongside(estimate, c, errorHead)
}

// countBelow accepts a count in a row of its own that is called so.
func (t *Table) countBelow(estimate, se, n Spot) bool {
	c, name := t.at(n), t.at(Spot{n[0], 1})
	return name != nil && !name.Unclear && countRow.MatchString(name.Text) && (c.covers(estimate[1]) || c.Span[1] == 1 && c.covers(se[1]))
}

// alongside reports whether a cell of the same row stands under a header of the kind
// that has the same ending and the same groups over it as the header of the
// estimate. There must be only one such pair. A count without any group or ending
// is one for all.
func (t *Table) alongside(estimate Spot, c *Cell, kind *regexp.Regexp) bool {
	if c.At[0] > estimate[0] || estimate[0] >= c.At[0]+c.Span[0] || c.Span[1] != 1 {
		return false
	}
	end := t.header(estimate)
	top, whose := t.heading(end, estimate[1])
	m := kind.FindStringSubmatch(t.seen(Spot{top, c.At[1]}))
	if m == nil {
		return false
	}
	mine, ok := t.groups(end, top, estimate[1])
	if !ok {
		return false
	}
	other, ok := t.groups(end, top, c.At[1])
	if ok && m[1] == whose && slices.Equal(mine, other) {
		return t.only(end, top, whose, mine, kind) && t.only(end, top, whose, mine, estimateHead)
	}
	shared := kind == countHead && m[1] == "" && strings.Join(other, "") == ""
	return ok && shared && t.only(end, top, "", other, kind)
}

// heading is the row of the header that calls a column an estimate, and the ending
// that it gives it. Without one the row is zero.
func (t *Table) heading(end, col int) (int, string) {
	for row := end - 1; row > 0; row-- {
		if m := estimateHead.FindStringSubmatch(t.seen(Spot{row, col})); m != nil {
			return row, m[1]
		}
	}
	return 0, ""
}

// only reports whether one single header of a kind has this ending and these
// groups. One whose groups are not known could have them too.
func (t *Table) only(end, row int, ending string, groups []string, kind *regexp.Regexp) bool {
	found := 0
	for col := 1; col <= t.Cols && found < 2; col++ {
		if m := kind.FindStringSubmatch(t.seen(Spot{row, col})); m != nil && m[1] == ending {
			if g, ok := t.groups(end, row, col); !ok || slices.Equal(g, groups) {
				found++
			}
		}
	}
	return found == 1
}

// groups are the names that the other rows of the header give to a column, from the
// top. It does not matter whether they stand above or below that row.
func (t *Table) groups(end, row, col int) ([]string, bool) {
	out := []string{}
	for at := 1; at < end; at++ {
		if own := t.at(Spot{row, col}); at == row || own != nil && own == t.at(Spot{at, col}) {
			out = append(out, "")
			continue
		}
		name, known := t.over(at, col)
		if !known {
			return nil, false
		}
		out = append(out, name)
	}
	return out, true
}

// over is the name that a row of the header gives to a column. A blank to the right
// of a name may belong to that name or to nobody, so nothing is known then.
func (t *Table) over(row, col int) (name string, known bool) {
	switch c := t.at(Spot{row, col}); {
	case c != nil && c.Unclear:
		return "", false
	case c != nil && c.Text != "" && c.At[1] <= 2 && c.At[1]+c.Span[1] > t.Cols: // a title
		return "", true
	case c != nil && c.Text != "":
		return c.Text, true
	}
	first := t.firsts[row]
	return "", first == 0 || first >= col
}

func (t *Table) shows(s Spot) bool {
	c := t.at(s)
	return c != nil && (c.Text != "" || c.Unclear)
}

// seen is the text of a header that a reader of the table sees for sure.
func (t *Table) seen(s Spot) string {
	if c := t.at(s); c != nil && !c.Unclear {
		return t.text(s)
	}
	return ""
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
	m, err := s.mapped(ctx, study, p.table, dir)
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
	var runs map[string]*evidence
	look := func() error {
		var err error
		if p, err = s.pair(ctx, study, r, dir); err != nil {
			return err
		}
		m, err := s.mapped(ctx, study, p.table, dir)
		if err == nil {
			_, err = p.confirmed(m, r)
		}
		runs = s.reread(study, p.table, true)
		return err
	}
	return s.put(study, by, r.Head, "oldtable", r, dir, look, func(tx *refs.Tx) (covered, error) {
		s.at("confirm")
		if err := s.still(ctx, study, p, dir); err != nil {
			return nil, err
		}
		_, m, err := scriptMap(&tx.View)
		if err != nil {
			return nil, err
		}
		if m, err = s.live(ctx, study, m, p.table, dir); err != nil {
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
		x.Columns[i].Match = nil
		if err = s.recheck(ctx, runs); err != nil {
			return nil, err
		}
		s.renew(study, &x, m, p.file, runs)
		s.recount(study, &x, m, runs)
		c := &x.Columns[i]
		c.Match = &Match{Run: r.Run, Checks: v.Checks, Bound: v.Bound, ConfirmedBy: tx.By(), At: tx.At()}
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
func (s *Store) admitted(study refs.Study, r refs.Ref) error {
	if err := s.trusted(study, r); err != nil {
		return err
	}
	return s.allowed(study, useTable, ofRun(r))
}

// tells reports a match that says something about its run, be it only that the
// table states something else.
func (m *Match) tells() bool { return m != nil && !m.Lapsed }

// shown lists the runs that a table says something about.
func (x OldTable) shown() (out []refs.Ref) {
	seen := map[refs.Ref]bool{}
	add := func(r refs.Ref) {
		if !seen[r] {
			out, seen[r] = append(out, r), true
		}
	}
	for _, c := range x.Columns {
		if c.Match.tells() {
			add(c.Match.Run)
		}
	}
	for _, c := range x.Candidates {
		add(c.Run)
	}
	return out
}

func (x OldTable) covers() (string, []Target) {
	out := []Target{{Path: x.Source.File, SHA256: x.Source.SHA256}}
	for _, r := range x.shown() {
		out = append(out, ofRun(r))
	}
	for _, c := range x.Columns {
		if c.Match.tells() && c.Match.Bound.Script != nil {
			out = append(out, Target{Path: c.Match.Bound.Script.DirPath, SHA256: c.Match.Bound.Script.SHA256})
		}
	}
	return useTable, out
}

// mapped is the script map as far as it holds for a table now.
func (s *Store) mapped(ctx context.Context, study refs.Study, x OldTable, dir string) (ScriptMap, error) {
	_, m, err := s.scriptMap(study)
	if err != nil {
		return m, err
	}
	return s.live(ctx, study, m, x, dir)
}

// live looks at the files of the script map that a table names. An entry whose
// file is gone, is another one by now or may not be read still says where the
// script was, but loses the digest that could prove anything.
func (s *Store) live(ctx context.Context, study refs.Study, m ScriptMap, x OldTable, dir string) (ScriptMap, error) {
	said := map[string]bool{}
	for _, c := range x.Columns {
		said[c.Script] = true
	}
	m.Entries = slices.Clone(m.Entries)
	var t *tree
	for i := range m.Entries {
		e := &m.Entries[i]
		if !said[e.DirPath] || e.SHA256 == "" {
			continue
		}
		if s.allowed(study, useTable, Target{Path: e.DirPath, SHA256: e.SHA256}) != nil {
			e.SHA256 = ""
			continue
		}
		if t == nil {
			p, err := s.open(dir)
			if err != nil {
				return m, err
			}
			defer p.close()
			t = &tree{project: p, ctx: ctx, sums: map[string]string{}}
		}
		now, err := t.sum(e.DirPath)
		var limit *Limit
		if errors.As(err, &limit) || ctx.Err() != nil {
			return m, err
		}
		if err != nil || now != e.SHA256 {
			e.SHA256 = ""
		}
	}
	return m, nil
}

// reread opens the runs that a stored table rests on. One that cannot be read is
// left out.
func (s *Store) reread(study refs.Study, x OldTable, candidates bool) map[string]*evidence {
	out := map[string]*evidence{}
	add := func(r refs.Ref) {
		if _, done := out[r.ID]; !done {
			out[r.ID], _ = s.evidence(study, r, useTable)
		}
	}
	for _, c := range x.Columns {
		if c.Match != nil {
			add(c.Match.Run)
		}
	}
	for _, c := range x.Candidates {
		if candidates {
			add(c.Run)
		}
	}
	return out
}

// recheck drops the runs that are no longer what was read. It is asked under the
// lock, and once for each run.
func (s *Store) recheck(ctx context.Context, runs map[string]*evidence) error {
	for id, e := range runs {
		if e != nil && s.unchanged(ctx, e) != nil {
			runs[id] = nil
		}
	}
	return ctx.Err()
}

// renew judges every confirmed column again, for whoever looks at the table and
// before it is stored in a new version. A match that does not hold any more falls
// back and loses what the run said.
func (s *Store) renew(study refs.Study, x *OldTable, m ScriptMap, file *content, runs map[string]*evidence) {
	for i := range x.Columns {
		c := &x.Columns[i]
		if c.Match == nil {
			c.Status, c.Reasons = judge(facts{})
			continue
		}
		c.lapse(s.again(study, *x, *c, m, file, runs[c.Match.Run.ID]))
	}
}

func (c *Column) lapse(f facts) {
	c.Status, c.Reasons = judge(f)
	was := *c.Match
	if was.Lapsed = len(f.lapsed) > 0; was.Lapsed {
		was.Checks = []Check{}
	}
	c.Match = &was
}

// recount names again those candidates of an older version that still hold.
func (s *Store) recount(study refs.Study, x *OldTable, m ScriptMap, runs map[string]*evidence) {
	old, columns := x.Candidates, map[string]Column{}
	for _, c := range x.Columns {
		columns[c.Label] = c
	}
	x.Candidates = []Likely{}
	for _, was := range old {
		e := runs[was.Run.ID]
		if e == nil || e.run != was.Run || s.admitted(study, was.Run) != nil {
			continue
		}
		if l, ok := columns[was.Column].likely(*x, e, m); ok {
			x.Candidates = append(x.Candidates, l)
		}
	}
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
	if err = s.allowed(study, useTable, Target{Path: x.Source.File, SHA256: x.Source.SHA256}); err != nil {
		return View{}, err
	}
	x.Candidates = slices.DeleteFunc(x.Candidates, func(l Likely) bool { return s.admitted(study, l.Run) != nil })
	if !slices.ContainsFunc(x.Columns, func(c Column) bool { return c.Match != nil }) {
		return View{o.Ref, x}, nil
	}
	file, err := s.source(ctx, study, x.Source, dir)
	if ctx.Err() != nil {
		return View{}, ctx.Err()
	}
	if err != nil {
		lapsed := "table_unread"
		if errors.Is(err, ErrSource) {
			lapsed = "table_changed"
		}
		for i := range x.Columns {
			if x.Columns[i].Match != nil {
				x.Columns[i].lapse(facts{matched: true, lapsed: []string{lapsed}})
			}
		}
		return View{o.Ref, x}, nil
	}
	m, err := s.mapped(ctx, study, x, dir)
	if err != nil {
		return View{}, err
	}
	s.renew(study, &x, m, file, s.reread(study, x, false))
	return View{o.Ref, x}, nil
}

// again collects the facts about a confirmed match anew. It takes no lock and
// reads nothing from the journal.
func (s *Store) again(study refs.Study, x OldTable, c Column, m ScriptMap, file *content, e *evidence) facts {
	gone := func(why string) facts { return facts{matched: true, lapsed: []string{why}} }
	if s.admitted(study, c.Match.Run) != nil {
		return gone("run_untrusted")
	}
	if e == nil || e.run != c.Match.Run {
		return gone("run_changed")
	}
	if e.compared != c.Match.Bound.ComparisonSHA256 {
		return gone("comparison_changed")
	}
	if was := c.Match.Bound.Script; was != nil {
		if p, _ := e.proof(m, c.Script); p == nil || *p != *was {
			return gone("script_changed")
		}
	}
	f, _ := weigh(x, c, e, m, file)
	f.confirmed, f.because = c.Status, c.Reasons
	return f
}
