package causal

import (
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/studydecl"
)

// Runs opens runs that may serve as evidence. A run that may not is an error.
type Runs interface {
	Open(run refs.Ref) (*Run, error)
}

// Archive opens the archived runs. Trust decides whether a run belongs to the
// study and may be used, exactly as for refs.Archive.
type Archive struct {
	refs.Archive
	// Request names the request that a proposal was made with, so that a binding
	// that is still to be published can be told from a missing one.
	Request func(proposal string) (string, error)
}

// Origin leads from a derived run to the proposal that it carries out.
type Origin struct {
	Proposal refs.Receipt
	Request  string
}

// Run reads an archived run. Close it after use.
type Run struct {
	Ref     refs.Ref
	Target  string // the coefficient that the run reports
	Theory  lineage.Theory
	Scripts []refs.Ref
	Keys    []string // the units of the sample, or nil when the run does not list them
	Derived *Origin
	Lineage *lineage.Run
	// Estimate is nil when the run declares no model.
	Estimate *Estimate

	archive *baseline.VerifiedRun
	close   func()
	tables  map[string]*table
	key     string // the name of the trusted unit key
	units   map[string]pair
	audit   studydecl.AuditDecl
	rules   *rules
}

// Estimate is the model that a run declares and reports.
type Estimate struct {
	Declaration  estmodel.Declaration
	Settings     estmodel.Settings
	Formula      estmodel.Formula
	SHA256       string // of the declaration
	LeversSHA256 string
	levers       branch.Levers
	blocked      bool // the command cannot be a base of another model
	argv         []string
	sources      map[string]string // the table of each audited source
}

type pair struct{ product, time string }

type table struct {
	file, sha256 string
	header       []string
	rows         [][]string
}

func (r *Run) Close() { r.close() }

func (a Archive) Open(ref refs.Ref) (*Run, error) {
	if a.Trust == nil || ref.Kind != "run" {
		return nil, refs.ErrKind
	}
	if !fs.ID(ref.ID) || ref.Version != 0 {
		return nil, refs.ErrNotFound
	}
	dir := filepath.Join(a.Runs, ref.ID)
	v, err := baseline.OpenVerified(dir)
	if err != nil {
		return nil, errors.Join(refs.ErrDamaged, err)
	}
	r := &Run{Ref: ref, archive: v, close: func() { v.Close() }, tables: map[string]*table{}, units: map[string]pair{}, Lineage: lineage.Open(dir)}
	if err = a.Trust(ref.Study, ref.ID, v.RunSHA256()); err == nil && v.RunSHA256() != ref.SHA256 {
		err = refs.ErrDigest
	}
	if err == nil {
		err = r.load()
	}
	if x := v.Record.Derivation; err == nil && x != nil {
		r.Derived = &Origin{Proposal: refs.Receipt{ID: x.Proposal, ContentSHA256: x.ContentSHA256}}
		if a.Request != nil {
			r.Derived.Request, err = a.Request(x.Proposal)
		}
	}
	if err != nil {
		v.Close()
		return nil, err
	}
	return r, nil
}

func (r *Run) load() error {
	m := r.archive.Manifest
	r.Target = canonical(m.Target.Term)
	for _, f := range m.Files {
		if f.Role == "script" {
			r.Scripts = append(r.Scripts, refs.Ref{Study: r.Ref.Study, Kind: "script", ID: r.Ref.ID + "/" + f.Path, SHA256: f.SHA256})
		}
	}
	if d := r.Lineage.Declaration; d != nil {
		r.Theory = d.Theory
		if err := r.index(d.Levels["unit"]); err != nil {
			return err
		}
	}
	if s := m.Extract; s != nil && s.Sample != nil && len(s.Sample.KeyCols) == 1 {
		t, err := r.table("outputs/" + s.Sample.File)
		if err != nil {
			return err
		}
		if i := slices.Index(t.header, s.Sample.KeyCols[0]); i >= 0 {
			keys := []string{}
			for _, row := range t.rows {
				keys = append(keys, row[i])
			}
			slices.Sort(keys)
			// A list of anything else than units does not say which units there were.
			if !slices.ContainsFunc(keys, func(k string) bool { _, ok := r.units[k]; return !ok }) {
				r.Keys = keys
			}
		}
	}
	return r.estimate()
}

// index reads the units that the lineage of the run vouches for.
func (r *Run) index(l lineage.Level) error {
	if l.File == "" {
		return nil
	}
	t, err := r.table(l.File)
	if err != nil {
		return err
	}
	key, product, month := slices.Index(t.header, l.Key), slices.Index(t.header, l.Columns["product"]), slices.Index(t.header, l.Columns["time"])
	if key < 0 || product < 0 || month < 0 {
		return nil
	}
	r.key = l.Key
	for _, row := range t.rows {
		r.units[row[key]] = pair{row[product], row[month]}
	}
	return nil
}

// estimate reads the declared model with the options of the command.
func (r *Run) estimate() error {
	raw, err := r.support("model.json")
	if raw == nil || err != nil {
		return err
	}
	e := &Estimate{SHA256: fs.Hash(raw), sources: map[string]string{}}
	if e.Declaration, err = studydecl.Model(raw); err != nil {
		return refs.ErrDamaged
	}
	d, steps := e.Declaration, r.archive.Manifest.Steps
	if d.Stage.Step < 0 || d.Stage.Step >= len(steps) || d.Stage.Stage < 0 || d.Stage.Stage >= len(steps[d.Stage.Step].Pipeline) {
		return refs.ErrDamaged
	}
	e.argv = steps[d.Stage.Step].Pipeline[d.Stage.Stage]
	if e.Settings, err = e.settings(e.argv); err != nil {
		return err
	}
	report, err := estmodel.File(r.archive, "output", d.Output)
	if err != nil {
		return refs.ErrDamaged
	}
	var got struct {
		Formula *estmodel.Formula `json:"formula"`
	}
	if json.Unmarshal(report, &got) != nil || got.Formula == nil {
		return refs.ErrDamaged
	}
	e.Formula = *got.Formula
	if e.Formula.Outcome != e.Settings.Outcome || !slices.Equal(canonicals(e.Formula.Terms), canonicals(e.Settings.Terms)) || !slices.Equal(e.Formula.FixedEffects, e.Settings.FixedEffects) {
		return refs.ErrDamaged
	}
	if raw, err = r.support("levers.json"); err != nil {
		return err
	}
	if raw != nil {
		if _, err = studydecl.DecodeUnique(raw, &e.levers); err != nil {
			return refs.ErrDamaged
		}
		e.LeversSHA256 = fs.Hash(raw)
		_, issues := e.levers.Command(d, steps, branch.Inherited(r.archive))
		e.blocked = len(issues) > 0 && slices.ContainsFunc(e.levers.Levers, func(l branch.Lever) bool { return l.Kind == "model" })
	}
	r.Estimate = e
	return r.readRules()
}

func (r *Run) support(file string) ([]byte, error) {
	for _, f := range r.archive.Manifest.Files {
		if f.Path == file && f.Role == "support" {
			return estmodel.File(r.archive, "support", file)
		}
	}
	return nil, nil
}

// option finds the value that a command gives to a flag.
func option(argv []string, flag string) string {
	for i, x := range argv {
		if name, value, joined := strings.Cut(x, "="); name == flag && joined {
			return value
		} else if name == flag && i+1 < len(argv) {
			return argv[i+1]
		}
	}
	return ""
}

func patched(s estmodel.Settings, p estmodel.Patch) (out estmodel.Settings, err error) {
	b, err := json.Marshal(s)
	if err != nil {
		return out, err
	}
	all := map[string]json.RawMessage{}
	if err = json.Unmarshal(b, &all); err != nil {
		return out, err
	}
	for k, v := range p {
		all[k] = v
	}
	if b, err = json.Marshal(all); err == nil {
		err = json.Unmarshal(b, &out)
	}
	return out, err
}

// canonical orders the factors of a product, which mean the same in any order.
func canonical(term string) string {
	parts := strings.Split(term, ":")
	slices.Sort(parts)
	return strings.Join(parts, ":")
}

func canonicals(terms []string) []string {
	out := []string{}
	for _, t := range terms {
		out = append(out, canonical(t))
	}
	slices.Sort(out)
	return out
}

func factors(terms []string) []string {
	out := []string{}
	for _, t := range terms {
		for f := range strings.SplitSeq(t, ":") {
			if !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}
	return out
}

// sha256 finds an input by its path, or an output by "outputs/" and its path.
func (r *Run) sha256(file string) string {
	if path, ok := strings.CutPrefix(file, "outputs/"); ok {
		for _, o := range r.archive.Record.Outputs {
			if o.Path == path && o.Error == "" {
				return o.SHA256
			}
		}
		return ""
	}
	for _, f := range r.archive.Manifest.Files {
		if f.Path == file && f.Role == "input" {
			return f.SHA256
		}
	}
	return ""
}

func (r *Run) table(file string) (*table, error) {
	file = strings.TrimPrefix(file, "evidence/files/")
	if t := r.tables[file]; t != nil {
		return t, nil
	}
	t := &table{file: file, sha256: r.sha256(file)}
	if t.sha256 == "" {
		return nil, invalid("file")
	}
	path := file
	if !strings.HasPrefix(file, "outputs/") {
		path = "evidence/files/" + file
	}
	c, err := r.archive.CSV(path)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, invalid("file")
	}
	for {
		row, err := c.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, invalid("file")
		}
		if t.header == nil {
			t.header = row
		} else {
			t.rows = append(t.rows, row)
		}
	}
	r.tables[file] = t
	return t, nil
}

var errNoKey = errors.New("no trusted unit key")

// keys names the unit of every row: by the unit key itself, or by the product
// and the time that the lineage gives to a unit. The order of rows is never one.
// A row of something else than a unit has no name.
func (r *Run) keys(t *table) ([]string, error) {
	if r.key == "" {
		return nil, errNoKey
	}
	at := func(row []string) string { return "" }
	if i := slices.Index(t.header, r.key); i >= 0 {
		at = func(row []string) string { return row[i] }
	} else {
		product, month := r.pairColumns(t)
		if product < 0 {
			return nil, errNoKey
		}
		of := map[pair]string{}
		for k, p := range r.units {
			of[p] = k
		}
		at = func(row []string) string { return of[pair{row[product], row[month]}] }
	}
	seen, out := map[string]bool{"": true}, []string{}
	for _, row := range t.rows {
		k := at(row)
		if _, known := r.units[k]; !known {
			k = ""
		} else if seen[k] {
			return nil, errNoKey
		}
		seen[k] = true
		out = append(out, k)
	}
	if len(seen) == 1 {
		return nil, errNoKey
	}
	return out, nil
}

func (r *Run) window(keys []string) *Window {
	w := Window{}
	for _, k := range keys {
		if k == "" {
			continue
		}
		t := r.units[k].time
		if w.Start == "" || t < w.Start {
			w.Start = t
		}
		w.End = max(w.End, t)
	}
	if w.Start == "" {
		return nil
	}
	return &w
}

// variable copies the source of a declared variable, and names its file.
func (r *Run) variable(name string) (Source, string, bool) {
	if r.Estimate == nil {
		return Source{}, "", false
	}
	v, ok := r.Estimate.Declaration.Variables[name]
	switch {
	case !ok:
		return Source{}, "", false
	case v.Unit != "":
		file := ""
		if d := r.Lineage.Declaration; d != nil {
			file = strings.TrimPrefix(d.Levels["unit"].File, "evidence/files/")
		}
		return Source{Kind: "unit", Column: v.Unit, Scale: v.Scale}, file, true
	case v.Lag != nil:
		file := r.Estimate.sources[v.Lag.Source]
		return Source{Kind: "lag", Table: file, Column: v.Lag.Value, Step: v.Lag.Step}, file, true
	}
	file := r.Estimate.sources[v.Source]
	return Source{Kind: "column", Table: file, Column: v.Column}, file, true
}

// reads says whether a variable of the run is a measured column: the same column
// of the same file, read in the same way. A copy of the file that the run also
// has does not count.
func (r *Run) reads(name string, c *ColumnAt) string {
	if !r.holds(c) {
		return No
	}
	if r.Estimate == nil || c.Source.Kind == "derived" {
		return Unknown
	}
	if s, file, ok := r.variable(name); ok && s == c.Source && file == c.File {
		return Yes
	}
	return No
}

// drawn lists the declared variables that come from a column.
func (r *Run) drawn(file, column string) []Variable {
	out := []Variable{}
	if r.Estimate == nil {
		return out
	}
	for name := range r.Estimate.Declaration.Variables {
		if s, from, _ := r.variable(name); from == file && s.Column == column {
			out = append(out, Variable{name, s})
		}
	}
	slices.SortFunc(out, func(a, b Variable) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// nameOf finds what the run calls a measured column. The name of the measure
// itself is the answer when nothing in the declaration has the same source.
func (r *Run) nameOf(c ColumnAt) string {
	if r.reads(c.Name, &c) == Yes {
		return c.Name
	}
	for _, v := range r.drawn(c.File, c.Column) {
		if v.Source == c.Source {
			return v.Name
		}
	}
	return c.Name
}

// holds says whether the run has the very file that a measure was read from.
func (r *Run) holds(c *ColumnAt) bool {
	return c != nil && c.SHA256 != "" && r.sha256(c.File) == c.SHA256
}

// values reads a measured column by unit. It gives nothing without a trusted
// key, or for values that only the script can make.
func (r *Run) values(c *ColumnAt) (map[string]string, error) {
	if !r.holds(c) {
		return nil, nil
	}
	switch c.Source.Kind {
	case "column":
		return r.keyed(c.File, c.Column)
	case "unit":
		all, err := r.keyed(c.File, c.Column)
		for k, v := range all {
			if x, err := strconv.ParseFloat(v, 64); err == nil {
				all[k] = strconv.FormatFloat(x*c.Source.Scale, 'g', -1, 64)
			}
		}
		return all, err
	case "lag":
		return r.earlier(c.File, c.Column, c.Source.Step)
	}
	return nil, nil
}

func (r *Run) keyed(file, column string) (map[string]string, error) {
	t, err := r.table(file)
	if err != nil {
		return nil, err
	}
	i := slices.Index(t.header, column)
	keys, err := r.keys(t)
	if i < 0 || errors.Is(err, errNoKey) {
		return nil, nil
	}
	out := map[string]string{}
	for n, k := range keys {
		if k != "" {
			out[k] = t.rows[n][i]
		}
	}
	return out, err
}

// earlier reads a column some months before each unit.
func (r *Run) earlier(file, column string, step int) (map[string]string, error) {
	t, err := r.table(file)
	if err != nil {
		return nil, err
	}
	i := slices.Index(t.header, column)
	product, month := r.pairColumns(t)
	if i < 0 || product < 0 {
		return nil, nil
	}
	at := map[pair]string{}
	for _, row := range t.rows {
		at[pair{row[product], row[month]}] = row[i]
	}
	out := map[string]string{}
	for k, u := range r.units {
		date, err := time.Parse("2006-01", u.time)
		if err != nil {
			return nil, nil
		}
		out[k] = at[pair{u.product, date.AddDate(0, -step, 0).Format("2006-01")}]
	}
	return out, nil
}

// groups reads the levels of a fixed effect.
func (r *Run) groups(name string) (map[string]string, error) {
	c := r.audit.Candidates
	if name != "" && one(name, c.Entity, c.Time) {
		out := map[string]string{}
		for k, u := range r.units {
			if out[k] = u.product; name == c.Time {
				out[k] = u.time
			}
		}
		return out, nil
	}
	if s, file, ok := r.variable(name); ok {
		return r.values(&ColumnAt{File: file, Column: s.Column, SHA256: r.sha256(file), Source: s})
	}
	return nil, nil
}
