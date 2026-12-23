package manuscript

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	iofs "io/fs"
	"math/big"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

// ResultLoc is one place in a result. Exactly one member of the locator is set.
type ResultLoc struct {
	Ref     refs.Ref `json:"ref"`
	Locator Locator  `json:"locator"`
}

type Locator struct {
	Report      *ReportAt     `json:"report,omitempty"`
	Measurement *MeasuredAt   `json:"measurement,omitempty"`
	Comparison  *ComparisonAt `json:"comparison,omitempty"`
	Output      *OutputAt     `json:"output,omitempty"`
}

// ReportAt is a field of the report of the model that a run declares.
type ReportAt struct {
	Term  string `json:"term"`
	Field string `json:"field"`
}

type MeasuredAt struct {
	Row    string `json:"row"`
	Column string `json:"column"`
}

// ComparisonAt names a cell, or a step as "from>to:kind". The total has no key.
type ComparisonAt struct {
	Table string `json:"table"`
	Key   string `json:"key"`
	Field string `json:"field"`
}

// OutputAt is a file that a run wrote. Without a column it stands for the file,
// which can be evidence but has no number.
type OutputAt struct {
	Path   string            `json:"path"`
	SHA256 string            `json:"sha256"`
	Key    map[string]string `json:"key,omitempty"`
	Column string            `json:"column,omitempty"`
}

var (
	cellFields = []string{"estimate", "se", "ci.lo", "ci.hi", "n", "groups"}
	stepFields = []string{"delta", "interval.lo", "interval.hi"}
)

func (l ResultLoc) check() error {
	at, n := l.Locator, 0
	fits := func(kind string, ok bool) { n++; n += map[bool]int{false: 9}[ok && l.Ref.Kind == kind] }
	if x := at.Report; x != nil {
		fits("run", !blank(x.Term) && one(x.Field, cellFields...))
	}
	if x := at.Measurement; x != nil {
		fits("measurement", !blank(x.Row) && !blank(x.Column))
	}
	if x := at.Comparison; x != nil {
		fits("comparison", x.Table == "cells" && !blank(x.Key) && one(x.Field, cellFields...) ||
			x.Table == "steps" && !blank(x.Key) && one(x.Field, stepFields...) || x.Table == "total" && x.Key == "" && one(x.Field, stepFields...))
	}
	if x := at.Output; x != nil {
		fits("run", iofs.ValidPath(x.Path) && len(x.SHA256) == 64 && (x.Column == "") == (len(x.Key) == 0))
	}
	if n != 1 {
		return invalid("locator")
	}
	return nil
}

// field is the name of the quantity, whichever kind of result holds it.
func (l ResultLoc) field() string {
	switch {
	case l.Locator.Report != nil:
		return l.Locator.Report.Field
	case l.Locator.Comparison != nil:
		return l.Locator.Comparison.Field
	}
	return ""
}

func (l ResultLoc) same(m ResultLoc) bool { return Formula{Loc: &l}.same(Formula{Loc: &m}) }

// Quantity is a number from a result, or the reason why there is none.
type Quantity struct {
	Number string `json:"number,omitempty"`
	Reason string `json:"reason,omitempty"`
	*Lack

	rat     *big.Rat
	about   string // the outcome and the term of an estimate
	unit    string
	context Context
}

// Lack is what a comparison says about a cell without an estimate.
type Lack struct {
	Detail  string          `json:"detail,omitempty"`
	Missing json.RawMessage `json:"missing,omitempty"`
}

func quantity(s, reason string) Quantity {
	if s == "" {
		return Quantity{Reason: reason}
	}
	x := decimal(s)
	if x == nil {
		return Quantity{Reason: "not_finite"}
	}
	return Quantity{Number: s, rat: x}
}

// value looks a place up. The caller has asked the gate about l.Ref.
func (s *Store) value(l ResultLoc) (Quantity, error) {
	if err := l.check(); err != nil {
		return Quantity{}, err
	}
	if s.lost(l.Ref) {
		return Quantity{}, errLost
	}
	switch at := l.Locator; {
	case at.Report != nil:
		r, err := s.result(l.Ref)
		if err != nil {
			return Quantity{}, err
		}
		if r.Report == nil || r.Report.Term != at.Report.Term {
			return Quantity{Reason: "missing"}, nil
		}
		i := r.Report.Inference
		q := numbered(at.Report.Field, i.Estimate, i.SE, i.CI, &r.Report.N, i.Groups)
		q.about = r.Report.Formula.Outcome + "\n" + r.Report.Term
		return q, nil
	case at.Measurement != nil:
		if s.Measurements == nil {
			return Quantity{}, ErrNotWired
		}
		c, err := s.Measurements.Cell(l.Ref, at.Measurement.Row, at.Measurement.Column)
		if c.Value == "" && c.Reason == "" {
			c.Reason = "missing"
		}
		q := quantity(c.Value, c.Reason)
		q.unit, q.context = c.Unit, c.Context
		return q, err
	case at.Comparison != nil:
		x, err := load[Comparison](s.disk(), "comparison", l.Ref)
		if err != nil {
			return Quantity{}, err
		}
		// The table was stored. It stands as long as every run that it was made from.
		for _, r := range x.Request.runs() {
			if _, err := s.result(r); err != nil {
				return Quantity{}, err
			}
		}
		return x.value(*at.Comparison)
	}
	at := l.Locator.Output
	if s.Runs == nil {
		return Quantity{}, ErrNotWired
	}
	b, err := s.Runs.Output(l.Ref, at.Path, at.SHA256)
	if err != nil || at.Column == "" {
		return Quantity{Reason: "not_a_number"}, err
	}
	return csvCell(b, *at), nil
}

func (s *Store) result(run refs.Ref) (*Result, error) {
	if s.Runs == nil {
		return nil, ErrNotWired
	}
	if run.Kind != "run" {
		return nil, refs.ErrKind
	}
	if s.lost(run) {
		return nil, errLost
	}
	if s.memory == nil {
		return s.Runs.Result(run)
	}
	if s.memory.runs[run] == nil {
		s.memory.runs[run] = sync.OnceValues(func() (*Result, error) { return s.Runs.Result(run) })
	}
	return s.memory.runs[run]()
}

func numbered(field string, estimate, se json.Number, ci []json.Number, n, groups *int) Quantity {
	count := func(x *int) string {
		if x == nil {
			return ""
		}
		return strconv.Itoa(*x)
	}
	v := map[string]string{"estimate": estimate.String(), "se": se.String(), "n": count(n), "groups": count(groups)}
	if len(ci) == 2 {
		v["ci.lo"], v["ci.hi"] = ci[0].String(), ci[1].String()
	}
	return quantity(v[field], "missing")
}

// csvCell reads the one row that the key fits.
func csvCell(b []byte, at OutputAt) Quantity {
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(b), "\ufeff")))
	header, err := r.Read()
	if err != nil {
		return Quantity{Reason: "not_a_table"}
	}
	index := func(name string) int {
		i := slices.Index(header, name)
		if i >= 0 && slices.Contains(header[i+1:], name) {
			return -1
		}
		return i
	}
	column, found, rows := index(at.Column), "", 0
	for name := range at.Key {
		if index(name) < 0 {
			column = -1
		}
	}
	if column < 0 {
		return Quantity{Reason: "missing"}
	}
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Quantity{Reason: "not_a_table"}
		}
		fits := true
		for name, value := range at.Key {
			fits = fits && row[index(name)] == value
		}
		if fits {
			found, rows = row[column], rows+1
		}
	}
	if rows > 1 {
		return Quantity{Reason: "ambiguous"}
	}
	return quantity(found, "missing")
}

// ComparisonRequest is a comparison of runs with all its settings. Another
// tolerance makes another object.
type ComparisonRequest struct {
	OriginalOld refs.Ref            `json:"original_old"`
	CommonOld   refs.Ref            `json:"common_old"`
	CommonNew   refs.Ref            `json:"common_new"`
	OriginalNew *refs.Ref           `json:"original_new,omitempty"`
	JointSample *refs.Ref           `json:"joint_sample,omitempty"`
	JointSpec   *refs.Ref           `json:"joint_spec,omitempty"`
	Tolerance   *specdiff.Tolerance `json:"tolerance,omitempty"`
}

func (q ComparisonRequest) runs() []refs.Ref {
	out := []refs.Ref{}
	for _, r := range []*refs.Ref{&q.OriginalOld, &q.CommonOld, &q.CommonNew, q.OriginalNew, q.JointSample, q.JointSpec} {
		if r != nil && !slices.Contains(out, *r) {
			out = append(out, *r)
		}
	}
	return out
}

// cell is the run that a cell of the table stands for.
func (q ComparisonRequest) cell(name string) *refs.Ref {
	return map[string]*refs.Ref{"A": &q.OriginalOld, "B": &q.CommonOld, "C": &q.CommonNew, "D": q.OriginalNew}[name]
}

// Comparison keeps a comparison that a paper cites, with what it was made from.
type Comparison struct {
	Schema  string            `json:"schema"`
	Request ComparisonRequest `json:"request"`
	Output  json.RawMessage   `json:"output"`
}

type SaveComparisonRequest struct {
	RequestID string `json:"request_id"`
	Paper     string `json:"paper"`
	ComparisonRequest
}

// SaveComparison computes a comparison and keeps it. The same runs with the same
// settings give the same object, whoever stored it first.
func (s *Store) SaveComparison(study refs.Study, by refs.Actor, q SaveComparisonRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	h, runs := library.Head{RequestID: q.RequestID}, q.runs()
	if len(runs) < 2 || slices.ContainsFunc(runs, func(r refs.Ref) bool { return r.Kind != "run" }) {
		return refs.Object{}, invalid("runs")
	}
	r, known, err := s.again(study, by, h, "comparison", q)
	if err != nil || known && len(r.Outputs) > 0 {
		return first(r), err
	}
	o, err := s.compared(study, q.ComparisonRequest)
	if err != nil {
		return refs.Object{}, err
	}
	if known { // it was there before the request
		return s.show(o), nil
	}
	if err := errors.Join(s.cited(study, "runs", runs...), s.permitted(runs...)); err != nil {
		return refs.Object{}, err
	}
	for _, r := range runs {
		if _, err := s.result(r); err != nil {
			return refs.Object{}, err
		}
	}
	if o.Ref.ID == "" {
		if o, err = s.compares(study, q.ComparisonRequest); err != nil {
			return refs.Object{}, err
		}
	}
	r, err = s.write(study, by, h, "comparison", q, func(tx *refs.Tx) error {
		if _, err := tx.Latest("paper", q.Paper); err != nil {
			return err
		}
		if _, err := tx.Version("comparison", o.Ref.ID, 0); !errors.Is(err, refs.ErrNotFound) {
			return err // somebody has made it
		}
		_, err := tx.Add(refs.Output{Kind: "comparison", ID: o.Ref.ID, Content: o.Content})
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return s.show(o), nil
}

// compared finds the comparison that was stored for a request, or nothing.
func (s *Store) compared(study refs.Study, q ComparisonRequest) (refs.Object, error) {
	d := s.disk()
	want, err := refs.Digest(q)
	if err != nil {
		return refs.Object{}, err
	}
	ids, err := d.list(path.Dir(d.file(refs.Ref{Study: study, Kind: "comparison", ID: "x"})))
	for _, id := range ids {
		ref := refs.Ref{Study: study, Kind: "comparison", ID: strings.TrimSuffix(id, ".json")}
		b, err := d.read(ref)
		if errors.Is(err, refs.ErrNotFound) {
			continue
		} else if err != nil {
			return refs.Object{}, err
		}
		o := refs.Object{Ref: ref, Content: b}
		x, err := refs.Read[Comparison](o)
		if err != nil {
			return refs.Object{}, err
		}
		o.Ref.SHA256 = fs.Hash(b)
		if sha, err := refs.Digest(x.Request); err != nil || sha == want {
			return o, err
		}
	}
	return refs.Object{}, err
}

func (s *Store) compares(study refs.Study, q ComparisonRequest) (refs.Object, error) {
	if s.Compare == nil {
		return refs.Object{}, ErrNotWired
	}
	id := func(r *refs.Ref) string {
		if r == nil {
			return ""
		}
		return r.ID
	}
	out, err := s.Compare(specdiff.SequenceRequest{OriginalOld: q.OriginalOld.ID, CommonOld: q.CommonOld.ID, CommonNew: q.CommonNew.ID,
		OriginalNew: id(q.OriginalNew), JointSample: id(q.JointSample), JointSpec: id(q.JointSpec), Tolerance: q.Tolerance})
	if err != nil {
		return refs.Object{}, err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return refs.Object{}, invalid("output")
	}
	x := Comparison{"ariadne.comparison/v1", q, raw}
	table, err := x.table()
	if err == nil {
		err = table.founded()
	}
	if err != nil {
		return refs.Object{}, err
	}
	content, err := json.Marshal(x)
	if err != nil {
		return refs.Object{}, invalid("output")
	}
	sha := fs.Hash(content)
	return refs.Object{Ref: refs.Ref{Study: study, Kind: "comparison", ID: sha, SHA256: sha}, Content: content}, nil
}

// comparedTable is what a stored table is read for. The rest of it stays as it is.
type comparedTable struct {
	Schema string `json:"schema"`
	Cells  []struct {
		Cell      string        `json:"cell"`
		Run       string        `json:"run"`
		RunSHA256 string        `json:"run_sha256"`
		Status    string        `json:"status"`
		Estimate  json.Number   `json:"estimate"`
		SE        json.Number   `json:"se"`
		CI        []json.Number `json:"ci"`
		N         *int          `json:"n"`
		Groups    *int          `json:"groups"`

		Reason  string          `json:"reason"`
		Missing json.RawMessage `json:"missing"`
	} `json:"cells"`
	Steps []struct {
		From     string      `json:"from"`
		To       string      `json:"to"`
		Kind     string      `json:"kind"`
		Delta    json.Number `json:"delta"`
		Interval struct {
			Status string        `json:"status"`
			CI     []json.Number `json:"ci"`
		} `json:"interval"`
	} `json:"steps"`
	Total json.RawMessage `json:"total"`
}

// table reads the output. A cell with a value has to come from the run that the
// request names for it, and no cell from another one.
func (x Comparison) table() (comparedTable, error) {
	var t comparedTable
	if json.Unmarshal(x.Output, &t) != nil || t.Schema != specdiff.SequenceSchema {
		return t, refs.ErrDamaged
	}
	for _, c := range t.Cells {
		if r := x.Request.cell(c.Cell); (c.Status == "ok" || c.Run != "") && (r == nil || r.ID != c.Run || r.SHA256 != c.RunSHA256) {
			return t, refs.ErrDigest
		}
	}
	return t, nil
}

// founded refuses a change that is stated between cells without a value.
func (t comparedTable) founded() error {
	for _, x := range t.Steps {
		if (x.Delta != "" || x.Interval.Status == estimated) && !t.between(x.From, x.To) {
			return refs.ErrDamaged
		}
	}
	if t.total() != "" && !t.between("A", "C") {
		return refs.ErrDamaged
	}
	return nil
}

const estimated = "estimated"

// between says whether each of two cells is there one time and has a value.
func (t comparedTable) between(from, to string) bool {
	times, has := map[string]int{}, map[string]bool{}
	for _, c := range t.Cells {
		times[c.Cell]++
		has[c.Cell] = c.Status == "ok" && decimal(c.Estimate.String()) != nil
	}
	return times[from] == 1 && times[to] == 1 && has[from] && has[to]
}

// total is stated as a number, or as a step without a name.
func (t comparedTable) total() json.Number {
	var number json.Number
	var step struct {
		Delta json.Number `json:"delta"`
	}
	if json.Unmarshal(t.Total, &number) != nil && json.Unmarshal(t.Total, &step) == nil {
		number = step.Delta
	}
	return number
}

func (x Comparison) value(at ComparisonAt) (Quantity, error) {
	t, err := x.table()
	if err != nil {
		return Quantity{}, err
	}
	interval := func(from, to string, delta json.Number, status string, ci []json.Number) Quantity {
		v := map[string]string{"delta": delta.String()}
		if at.Field != "delta" && status != estimated {
			return Quantity{Reason: status}
		}
		if (delta != "" || status == estimated) && !t.between(from, to) {
			err = refs.ErrDamaged // it was stored before anybody asked
		}
		if len(ci) == 2 {
			v["interval.lo"], v["interval.hi"] = ci[0].String(), ci[1].String()
		}
		return quantity(v[at.Field], "missing")
	}
	found := []Quantity{}
	switch at.Table {
	case "cells":
		for _, c := range t.Cells {
			if c.Cell != at.Key {
				continue
			}
			if c.Status != "ok" {
				found = append(found, Quantity{Reason: c.Status, Lack: &Lack{c.Reason, c.Missing}})
			} else {
				found = append(found, numbered(at.Field, c.Estimate, c.SE, c.CI, c.N, c.Groups))
			}
		}
	case "steps":
		for _, c := range t.Steps {
			if c.From+">"+c.To+":"+c.Kind == at.Key {
				found = append(found, interval(c.From, c.To, c.Delta, c.Interval.Status, c.Interval.CI))
			}
		}
	case "total":
		found = append(found, interval("A", "C", t.total(), "not_estimated", nil))
	}
	if err != nil {
		return Quantity{}, err
	}
	if len(found) != 1 {
		return Quantity{Reason: "missing"}, nil
	}
	return found[0], nil
}

// Formula computes a number from places in results. A percent is the change
// from the first to the second, relative to the first.
type Formula struct {
	Loc  *ResultLoc  `json:"loc,omitempty"`
	Op   string      `json:"op,omitempty"`
	Args []ResultLoc `json:"args,omitempty"`
}

func (f Formula) places() []ResultLoc {
	if f.Loc != nil {
		return []ResultLoc{*f.Loc}
	}
	return f.Args
}

func (f Formula) same(g Formula) bool {
	a, _ := json.Marshal(f)
	b, _ := json.Marshal(g)
	return string(a) == string(b)
}

func (f Formula) refs() []refs.Ref {
	out := []refs.Ref{}
	for _, l := range f.places() {
		out = append(out, l.Ref)
	}
	return out
}

func (f Formula) check() error {
	if (f.Loc == nil) == (f.Op == "") || f.Loc != nil && f.Args != nil || f.Op != "" && (!one(f.Op, "diff", "ratio", "percent") || len(f.Args) != 2) {
		return invalid("value")
	}
	for _, l := range f.places() {
		if err := l.check(); err != nil {
			return err
		}
	}
	return nil
}

// unlike says why two results cannot be set against each other, or nothing when
// both are known to be numbers of one kind.
func unlike(l, m ResultLoc, a, b Quantity) string {
	x, y := l.Locator, m.Locator
	same := false
	switch {
	case l.field() != m.field():
		return "unit_mismatch"
	case x.Measurement != nil && y.Measurement != nil && a.unit != "" && b.unit != "":
		same = a.unit == b.unit && a.context.Scale == b.context.Scale
	case x.Report != nil && y.Report != nil:
		same = one(l.field(), "n", "groups") || a.about == b.about
	case one(l.field(), "n", "groups"), x.Comparison != nil && l.Ref == m.Ref,
		x.Output != nil && y.Output != nil && x.Output.SHA256 == y.Output.SHA256 && x.Output.Column == y.Output.Column:
		same = true
	default:
		return "unit_unknown"
	}
	if !same {
		return "unit_mismatch"
	}
	return ""
}

// shared keeps what two contexts both say.
func (c Context) shared(x Context) Context {
	keep := func(a, b string) string {
		if a != b {
			return ""
		}
		return a
	}
	return Context{keep(c.Denominator, x.Denominator), keep(c.Window, x.Window), keep(c.Scale, x.Scale)}
}

// compute works on the exact decimals of the results. Two results that are not
// known to have one unit give no number, and neither does a division by zero.
func (s *Store) compute(f Formula) (Quantity, error) {
	args := []Quantity{}
	for _, l := range f.places() {
		q, err := s.value(l)
		if err != nil || q.rat == nil {
			return q, err
		}
		args = append(args, q)
	}
	if f.Loc != nil {
		return args[0], nil
	}
	if reason := unlike(f.Args[0], f.Args[1], args[0], args[1]); reason != "" {
		return Quantity{Reason: reason}, nil
	}
	a, b, out := args[0].rat, args[1].rat, new(big.Rat)
	if f.Op != "diff" && a.Sign() == 0 {
		return Quantity{Reason: "zero_denominator"}, nil
	}
	if out.Sub(b, a); f.Op == "percent" {
		out.Quo(out, a)
	} else if f.Op == "ratio" {
		out.Quo(b, a)
	}
	return Quantity{rat: out, Number: short(out), unit: args[0].unit, context: args[0].context.shared(args[1].context)}, nil
}

// short writes a number for people. Comparisons use the exact one.
func short(x *big.Rat) string {
	digits, exact := x.FloatPrec()
	if !exact {
		digits = 12
	}
	return x.FloatString(min(digits, 12))
}

// Archive reads runs from the archive. Its Trust decides which of them may be
// evidence.
type Archive struct{ refs.Archive }

func (a Archive) open(run refs.Ref) (*baseline.VerifiedRun, error) {
	if a.Trust == nil || run.Kind != "run" {
		return nil, refs.ErrKind
	}
	if !fs.ID(run.ID) || run.Version != 0 {
		return nil, refs.ErrNotFound
	}
	v, err := baseline.OpenVerified(filepath.Join(a.Runs, run.ID))
	if err != nil {
		return nil, errors.Join(refs.ErrDamaged, err)
	}
	if err = a.Trust(run.Study, run.ID, v.RunSHA256()); err == nil && v.RunSHA256() != run.SHA256 {
		err = refs.ErrDigest
	}
	if err != nil {
		v.Close()
		return nil, err
	}
	return v, nil
}

func (a Archive) Result(run refs.Ref) (*Result, error) {
	v, err := a.open(run)
	if err != nil {
		return nil, err
	}
	defer v.Close()
	out := &Result{}
	if out.EndedAt, err = time.Parse(time.RFC3339, v.Record.EndedAt); err != nil {
		return nil, errors.Join(refs.ErrDamaged, err)
	}
	declares := false
	for _, f := range v.Manifest.Files {
		out.Files = append(out.Files, RunFile{f.Role, f.SHA256})
		declares = declares || f.Path == "model.json" && f.Role == "support"
	}
	for _, o := range v.Record.Outputs {
		if o.Error == "" {
			out.Files = append(out.Files, RunFile{"output", o.SHA256})
		}
	}
	if !declares {
		return out, nil
	}
	m, err := estmodel.Check(v)
	if err != nil {
		return nil, err
	}
	out.Report, out.ModelSHA256 = &m.Report, m.ModelSHA256
	return out, nil
}

func (a Archive) Output(run refs.Ref, path, sha256 string) ([]byte, error) {
	v, err := a.open(run)
	if err != nil {
		return nil, err
	}
	defer v.Close()
	b, err := estmodel.File(v, "output", path)
	if err == nil && fs.Hash(b) != sha256 {
		err = refs.ErrDigest
	}
	return b, err
}
