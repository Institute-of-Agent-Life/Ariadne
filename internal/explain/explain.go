// Package explain shows what a coefficient rests on: which rows entered, which
// variation identifies it, how much it depends on single units, where it can be
// compared and which settings were tried. It recalculates the archived model
// first and shows no number that it could not confirm. Nothing here writes to a
// run or replaces its estimate.
package explain

import (
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Error names what stopped an explanation and the fields or files concerned.
type Error = estmodel.Error

const (
	maxRows  = 200_000
	maxTerms = 64
	fitFile  = "out/fit.json"
	flowFile = "out/flow.json"
)

// Unsupported marks a model that this package cannot recalculate.
const (
	Unsupported = "unsupported_model"
	// proposal is what the researcher can run instead.
	proposal = "delete_refit_proposal"
)

// Gate says whether a study may read a run now: that the archive belongs to it,
// that nothing in it was withdrawn and that a derived run was authorized. It
// must not require an estimate.
type Gate interface {
	Archive(study refs.Study, run, sha256 string) error
}

// Store explains the runs in a directory. Every reading entry goes through open,
// so the Gate is the one place to refuse a run.
type Store struct {
	Runs    string
	Gate    Gate
	Journal *refs.Journal // of the workspace, for coverage declarations
	Rosters Rosters       // optional
}

// source is one admitted run while its archive is open.
type source struct {
	*baseline.VerifiedRun
	study refs.Study
	run   string
	model *estmodel.Declared
	data  *lineage.DataRun
	audit *audit.Result
}

func (s *Store) open(study refs.Study, run string) (*source, error) {
	v, err := estmodel.Archive(s.Runs, run)
	if err != nil {
		return nil, err
	}
	x := &source{VerifiedRun: v, study: study, run: run}
	if err = s.admit(x); err != nil {
		v.Close()
		return nil, err
	}
	return x, nil
}

func (s *Store) admit(x *source) error {
	if s.Gate == nil {
		return &Error{Code: "no_gate", Fields: []string{"run"}}
	}
	if err := s.Gate.Archive(x.study, x.run, x.RunSHA256()); err != nil {
		return err
	}
	if x.Record.Status != "succeeded" && x.failure() == "" {
		return &Error{Code: "run_unusable", Fields: []string{"run.status." + x.Record.Status}}
	}
	var missing []string
	for _, name := range []string{"model.json", "audit.json"} {
		if !slices.ContainsFunc(x.Manifest.Files, func(f baseline.Source) bool { return f.Role == "support" && f.Path == name }) {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return &Error{Code: "no_model_report", Fields: missing}
	}
	var err error
	if x.model, err = estmodel.OpenDeclared(x.VerifiedRun); err != nil {
		return err
	}
	if x.data, err = lineage.OpenData(filepath.Join(s.Runs, x.run)); err != nil {
		return err
	}
	if d := x.data.Declaration(); (refs.Study{ID: d.Study.ID, Synthetic: d.Synthetic}) != x.study {
		return &Error{Code: "study_mismatch", Fields: []string{"study"}}
	}
	x.audit = audit.RunData(x.VerifiedRun, x.model, x.data)
	return auditFailure(x.audit)
}

// failure says why a run failed that can still be diagnosed: a script gave up,
// or an output is missing. After any other failure the files prove nothing.
func (x *source) failure() string {
	r := x.Record
	if r.Status != "failed" || len(r.EvidenceChanged)+len(r.OriginalsUnchanged) > 0 {
		return ""
	}
	out := ""
	for _, s := range r.Steps {
		if s.TimedOut || len(s.Before)+len(s.After)+len(s.UndeclaredFiles) > 0 {
			return ""
		}
		for _, stage := range s.Stages {
			if stage.ExitCode == nil {
				return ""
			}
			if *stage.ExitCode != 0 {
				out = ScriptFailed
			}
		}
		for _, o := range s.Outputs {
			if o.Error != "" && out == "" {
				out = OutputMissing
			}
		}
	}
	return out
}

// auditFailure refuses a frame or a sample that the inputs do not give. A
// difference between the panel and its own sources is shown, not refused.
func auditFailure(a *audit.Result) error {
	fields := []string{}
	for _, c := range a.Checks {
		if c.Kind == audit.Source || c.Status == audit.OK {
			continue
		}
		for _, i := range c.Items {
			path := []string{string(c.Kind), i.Reason}
			for _, part := range []string{i.File, i.Key, i.Variable} {
				if part != "" {
					path = append(path, part)
				}
			}
			if name := strings.Join(path, ":"); len(fields) < 50 && !slices.Contains(fields, name) {
				fields = append(fields, name)
			}
		}
	}
	if len(fields) > 0 {
		return &Error{Code: "audit_failed", Fields: fields}
	}
	return nil
}

// Causes of a missing estimate. Only the first is a finding about the model.
const (
	Structural    = "structural"
	OutputMissing = "output_missing"
	ScriptFailed  = "script_failed"
)

// NoEstimate says why a run has no coefficient.
type NoEstimate struct {
	Cause   string `json:"cause"`
	Stated  string `json:"stated,omitempty"` // by the report
	Found   string `json:"found,omitempty"`  // state of the term in the frame
	Message string `json:"message"`
}

// Frame is the archived table that a model was fitted on, audited against the
// inputs. A frame without an estimate serves diagnosis only.
type Frame struct {
	Study      refs.Study   `json:"study"`
	Run        string       `json:"run"`
	RunSHA256  string       `json:"run_sha256"`
	Term       string       `json:"term"`
	N          int          `json:"n"`
	NoEstimate *NoEstimate  `json:"no_estimate,omitempty"`
	Sources    audit.Status `json:"sources"` // of the check of the panel against its exports
	Unused     []string     `json:"unused,omitempty"`

	settings  estmodel.Settings
	report    estmodel.Report
	extracted [2]string // estimate and standard error as P01 read them
	fit       []byte    // nil when the run has none
	model     regression
	products  []string
	text      map[string][]string
	values    map[string][]float64
	design    *estmodel.Design // nil unless it gives the columns of the frame
	differs   []string         // terms whose columns the design does not give
}

// OpenFrame reads the model frame of a run, which may be without an estimate.
func (s *Store) OpenFrame(study refs.Study, run string) (*Frame, error) {
	x, err := s.open(study, run)
	if err != nil {
		return nil, err
	}
	defer x.Close()
	return x.frame()
}

func (x *source) frame() (*Frame, error) {
	m := x.model.Model
	f := &Frame{Study: x.study, Run: x.run, RunSHA256: x.RunSHA256(), Term: x.Manifest.Target.Term, N: len(m.Keys),
		Sources: x.audit.Checks[0].Status, Unused: x.audit.Unused, settings: m.Expected, report: m.Report,
		text: map[string][]string{}, values: map[string][]float64{}}
	if x.model.State == estmodel.Estimated {
		f.extracted = [2]string{x.Estimate.Raw, x.SE.Raw}
	}
	if x.has(fitFile) {
		var err error
		if f.fit, err = estmodel.File(x.VerifiedRun, "output", fitFile); err != nil {
			return nil, err
		}
	}
	if err := f.load(x); err != nil {
		return nil, err
	}
	if x.model.State != estmodel.Estimated {
		f.NoEstimate = f.explainMissing(x.model, x.failure())
	}
	return f, nil
}

func (x *source) has(output string) bool {
	return slices.ContainsFunc(x.Record.Outputs, func(o baseline.Output) bool { return o.Path == output && o.Error == "" })
}

func (f *Frame) load(x *source) error {
	terms := f.settings.Terms
	if len(terms) > maxTerms || f.N > maxRows {
		return &Error{Code: "too_large", Fields: []string{x.audit.FrameFile}}
	}
	for i, name := range append(slices.Clone(terms), f.settings.FixedEffects...) {
		if !estmodel.Legible(name) || i < len(terms) && slices.Contains(terms[:i], name) || i >= len(terms) && slices.Contains(f.settings.FixedEffects[:i-len(terms)], name) {
			return &Error{Code: "ambiguous_name", Fields: []string{name}}
		}
	}
	design, err := x.model.Model.Declaration.ParseDesign()
	if err != nil {
		return err
	}
	r, err := x.CSV("outputs/" + x.audit.FrameFile)
	if err != nil || r == nil {
		return &Error{Code: "audit_failed", Fields: []string{x.audit.FrameFile}}
	}
	rows, err := r.ReadAll()
	if err != nil || len(rows) != f.N+1 {
		return &Error{Code: "audit_failed", Fields: []string{x.audit.FrameFile}}
	}
	// The order of the rows in the file must not change the last digit.
	key := slices.Index(rows[0], x.audit.FrameKey)
	slices.SortFunc(rows[1:], func(a, b []string) int { return strings.Compare(a[key], b[key]) })
	for i, name := range rows[0] {
		for _, row := range rows[1:] {
			f.text[name] = append(f.text[name], row[i])
		}
	}
	f.model.keys = f.text[x.audit.FrameKey]
	for _, k := range f.model.keys {
		product, _ := x.audit.Labels(k)
		f.products = append(f.products, product)
	}
	return f.build(design)
}

// build makes the regression from the columns.
func (f *Frame) build(design *estmodel.Design) (err error) {
	m := &f.model
	m.names = f.settings.Terms
	if m.outcome, err = f.numbers(f.settings.Outcome); err != nil {
		return err
	}
	for _, name := range m.names {
		v, err := f.numbers(name)
		if err != nil {
			return err
		}
		m.terms = append(m.terms, v)
	}
	for _, name := range f.settings.FixedEffects {
		g, err := f.labels(name)
		if err != nil {
			return err
		}
		m.effects = append(m.effects, g)
	}
	m.se = f.settings.Inference.SEType
	if c := f.settings.Inference.Cluster; m.se == "cluster" && c != nil {
		g, err := f.labels(*c)
		if err != nil {
			return err
		}
		m.cluster = &g
	}
	// With fixed effects an intercept adds nothing. Without them, a model that
	// does not say is taken to have one, and Verify shows whether that is right.
	m.constant = len(m.effects) == 0
	return f.apply(design)
}

// apply rebuilds each term from its declared factors.
func (f *Frame) apply(d *estmodel.Design) error {
	if d == nil {
		return nil
	}
	if *d.Intercept && len(f.model.effects) > 0 {
		return &Error{Code: "model_mismatch", Fields: []string{"model.json.design.intercept"}}
	}
	f.model.constant = *d.Intercept
	own := *d
	own.Terms = nil
	for i, name := range f.settings.Terms {
		k := slices.IndexFunc(d.Terms, func(t estmodel.Term) bool { return t.Name == name })
		if k < 0 {
			return &Error{Code: "model_mismatch", Fields: []string{"model.json.design.terms." + name}}
		}
		built, err := f.product(d.Terms[k])
		if err != nil {
			return err
		}
		if !same(built, f.model.terms[i]) {
			f.differs = append(f.differs, name)
		}
		own.Terms = append(own.Terms, d.Terms[k])
	}
	if len(f.differs) == 0 {
		f.design = &own
	}
	return nil
}

func (f *Frame) product(t estmodel.Term) ([]float64, error) {
	out := make([]float64, f.N)
	for i := range out {
		out[i] = 1
	}
	for _, x := range t.Factors {
		v, err := f.numbers(x.Column)
		if err != nil {
			return nil, err
		}
		for i := range out {
			for range x.Power {
				out[i] *= v[i]
			}
		}
	}
	if slices.ContainsFunc(out, func(x float64) bool { return !finite(x) }) {
		return nil, &Error{Code: "non_finite", Fields: []string{t.Name}}
	}
	return out, nil
}

// same compares two columns of a design row by row.
func same(a, b []float64) bool {
	for i, x := range a {
		if math.Abs(x-b[i]) > 1e-9*max(math.Abs(x), math.Abs(b[i])) {
			return false
		}
	}
	return true
}

// ambiguous lists the declared products that no row of the sample tells apart
// from a term, with the term itself. The declaration still decides what it is.
func (f *Frame) ambiguous(term string) []string {
	i := slices.Index(f.settings.Terms, term)
	if f.design == nil || i < 0 {
		return nil
	}
	out := []string{term}
	for _, c := range append(slices.Clone(f.design.Candidates), f.design.Terms...) {
		if v, err := f.product(c); err == nil && !slices.Contains(out, c.Name) && same(v, f.model.terms[i]) {
			out = append(out, c.Name)
		}
	}
	if len(out) == 1 {
		return nil
	}
	slices.Sort(out)
	return out
}

func (f *Frame) numbers(name string) ([]float64, error) {
	if v := f.values[name]; v != nil {
		return v, nil
	}
	column := f.text[name]
	if column == nil {
		return nil, &Error{Code: "missing_column", Fields: []string{name}}
	}
	out := []float64{}
	for i, s := range column {
		v, ok := number(s)
		if !ok {
			return nil, &Error{Code: "invalid_number", Fields: []string{name, f.model.keys[i]}}
		}
		out = append(out, v)
	}
	f.values[name] = out
	return out, nil
}

func (f *Frame) labels(name string) (grouping, error) {
	column := f.text[name]
	if column == nil {
		return grouping{}, &Error{Code: "missing_column", Fields: []string{name}}
	}
	for i, s := range column {
		if !estmodel.Legible(s) {
			return grouping{}, &Error{Code: "ambiguous_name", Fields: []string{name, f.model.keys[i]}}
		}
	}
	return groupBy(name, column), nil
}

var decimal = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$`)

// number reads a finite decimal. A number too small to store is refused, since
// it would become zero.
func number(s string) (float64, bool) {
	if !decimal.MatchString(s) {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	mantissa, _, _ := strings.Cut(strings.ToLower(s), "e")
	return v, err == nil && finite(v) && (v != 0 || !strings.ContainsAny(mantissa, "123456789"))
}

// exact is the number that a text or a float stands for in decimal. It is only
// used on what number accepts, whose exponent is bounded.
func exact(s string) *big.Rat {
	r, _ := new(big.Rat).SetString(s)
	return r
}
func float(x *big.Rat) float64  { v, _ := x.Float64(); return v }
func shortest(x float64) string { return strconv.FormatFloat(x, 'g', -1, 64) }

// explainMissing calls it structural only when the report and the frame come to
// the same conclusion. Everything else is a failure of the run.
func (f *Frame) explainMissing(m *estmodel.Declared, failure string) *NoEstimate {
	out := &NoEstimate{Cause: OutputMissing, Stated: m.Reason, Message: "没有估计值：报告或抽取缺失，不能据此判断模型"}
	if i := slices.Index(f.settings.Terms, f.Term); i >= 0 && f.settings.Weights == nil {
		if p, err := f.model.prepare(); err == nil {
			out.Found = p.states[i]
			if m.State == estmodel.NotEstimable && m.Reason == out.Found && (out.Found == Absorbed || out.Found == Collinear) {
				out.Cause = Structural
				out.Message = "没有估计值，原因是" + p.reason(i)
			}
		}
	}
	if m.State == estmodel.Failed {
		out.Cause, out.Message = ScriptFailed, "没有估计值：脚本没有正常结束，写出的数值不采用"
		if failure == OutputMissing {
			out.Cause, out.Message = OutputMissing, "没有估计值：运行缺少声明的产物"
		}
	}
	return out
}

func quoted(names []string) string { return "“" + strings.Join(names, "”、“") + "”" }

// reason tells the researcher why a term has no estimate.
func (p *prepared) reason(i int) string {
	name := quoted([]string{p.names[i]})
	switch p.states[i] {
	case Absorbed:
		by := p.absorbers(i)
		if len(p.effects) == 0 {
			return name + "在样本中没有变化"
		}
		if len(by) == 0 {
			return fmt.Sprintf("%s去除全部固定效应（%s）后没有变化", name, quoted(names(p.effects)))
		}
		return fmt.Sprintf("%s在每个%s内没有变化", name, quoted(by))
	case Collinear:
		return fmt.Sprintf("%s由其他项（%s）线性决定", name, quoted(p.companions(i)))
	case Undetermined:
		return name + "剩余的变化小到无法与舍入误差区分"
	}
	return ""
}

// absorbers are the fixed effects that each suffice to absorb a term.
func (p *prepared) absorbers(i int) []string {
	out := []string{}
	for _, g := range p.effects {
		c, err := newColumn(p.terms[i], true).within([]grouping{g})
		if err == nil && judge(largest(c.x), c.noise) == nothing {
			out = append(out, g.name)
		}
	}
	return out
}

// IDs lists what may be runs in the directory, in order.
func (s *Store) ids() ([]string, error) {
	entries, err := os.ReadDir(s.Runs)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	return out, nil
}
