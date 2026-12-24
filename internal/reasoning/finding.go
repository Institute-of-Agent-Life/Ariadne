package reasoning

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust"
)

// Origin is what a record came out of.
type Origin struct {
	Kind string `json:"kind"` // hypothesis, deliberation, explanation or finding
	ID   string `json:"id"`
}

func (o *op) origin(x Origin) error {
	if x.Kind == "deliberation" {
		if o.store.Deliberation == nil {
			return ErrNotWired
		}
		return o.store.Deliberation(o.Study, x.ID)
	}
	kind := outside[x.Kind]
	if kind == "" {
		return invalid("origin.kind")
	}
	if o.latest(kind, x.ID) == 0 {
		return refs.ErrNotFound
	}
	return nil
}

// Trigger is an anomaly that an explanation answers.
type Trigger struct {
	Ref  refs.Ref `json:"ref"`
	What string   `json:"what"`
}

// Explanation is a branch of its own. The question it came from stays as it is,
// and the time says that it was thought of later.
type Explanation struct {
	placed
	Trigger                []Trigger `json:"trigger"`
	AlternativePredictions []string  `json:"alternative_predictions"`
	FalsifiableIf          []string  `json:"falsifiable_if"`
	NextStep               string    `json:"next_step"`
	Origin                 Origin    `json:"origin"`
	Moment
	By      refs.Actor `json:"by"`
	Reopens string     `json:"reopens,omitempty"`
}

type ExplanationRequest struct {
	RequestID              string    `json:"request_id"`
	Trigger                []Trigger `json:"trigger"`
	AlternativePredictions []string  `json:"alternative_predictions"`
	FalsifiableIf          []string  `json:"falsifiable_if"`
	NextStep               string    `json:"next_step"`
	Origin                 Origin    `json:"origin"`
}

type ExplanationView struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
	Explanation
}

func (s *Store) Explain(study refs.Study, by refs.Actor, q ExplanationRequest) (ExplanationView, error) {
	switch {
	case len(q.Trigger) == 0:
		return ExplanationView{}, invalid("trigger")
	case len(q.AlternativePredictions) == 0 || blank(q.AlternativePredictions...):
		return ExplanationView{}, invalid("alternative_predictions")
	case len(q.FalsifiableIf) == 0 || blank(q.FalsifiableIf...):
		return ExplanationView{}, invalid("falsifiable_if")
	case blank(q.NextStep):
		return ExplanationView{}, invalid("next_step")
	}
	id := newID("x", q.RequestID, study)
	_, err := s.write(s.Journal.Write, s.request(study, by, q.RequestID, "explanation", q), func(o *op) error {
		for _, t := range q.Trigger {
			if blank(t.What) {
				return invalid("trigger")
			}
			if _, err := o.Resolve(t.Ref); err != nil {
				return err
			}
		}
		if err := o.origin(q.Origin); err != nil {
			return err
		}
		return o.put(explanation, id, 0, Explanation{o.here(), q.Trigger, q.AlternativePredictions, q.FalsifiableIf, q.NextStep, q.Origin, o.now, by, ""})
	})
	if err != nil {
		return ExplanationView{}, err
	}
	return s.Explanation(study, id)
}

func (o *op) explanation(id string) (ExplanationView, error) {
	x, n, sha, err := last[Explanation](o, explanation, id)
	return ExplanationView{id, n, sha, x}, err
}

func (s *Store) Explanation(study refs.Study, id string) (x ExplanationView, err error) {
	err = s.read(study, func(o *op) error { x, err = o.explanation(id); return err })
	return x, err
}

func (s *Store) Explanations(study refs.Study) (list []ExplanationView, bad []Damaged, err error) {
	err = s.read(study, func(o *op) error { list, bad = each(o, explanation, o.explanation); return nil })
	return list, bad, err
}

// The standing of a finding. Only the researcher establishes one.
const (
	Exploratory = "exploratory"
	Established = "established"
)

type Group struct {
	Products []string `json:"products"`
}

// TestSpec names columns of the model frame, not terms of a formula: an engine is
// free to call an interaction what it likes.
type TestSpec struct {
	Indicator         string `json:"indicator"`
	BaseTerm          string `json:"base_term"`
	InteractionColumn string `json:"interaction_column"`
}

// Promotion is why the researcher holds a difference between groups for real.
type Promotion struct {
	Test             Tested     `json:"test"`
	Base             Tested     `json:"base"` // the same model without the interaction
	Comparison       string     `json:"comparison"`
	ComparisonSHA256 string     `json:"comparison_sha256"`
	Reason           string     `json:"reason"`
	By               refs.Actor `json:"by"`
	Moment
}

type Tested struct {
	Run       string `json:"run"`
	RunSHA256 string `json:"run_sha256"`
}

type Finding struct {
	placed
	Group           Group    `json:"group"`
	TestSpec        TestSpec `json:"test_spec"`
	Method          string   `json:"method"`
	SearchRange     string   `json:"search_range"`
	CommonFeatures  []string `json:"common_features"`
	Counterexamples []string `json:"counterexamples"`
	Alternatives    []string `json:"alternatives"`
	Status          string   `json:"status"`
	Origin          *Origin  `json:"origin"`
	Moment
	By          refs.Actor `json:"by"`
	Established *Promotion `json:"established,omitempty"`
	Reopens     string     `json:"reopens,omitempty"`
}

type FindingRequest struct {
	RequestID       string   `json:"request_id"`
	Group           Group    `json:"group"`
	TestSpec        TestSpec `json:"test_spec"`
	Method          string   `json:"method"`
	SearchRange     string   `json:"search_range"`
	CommonFeatures  []string `json:"common_features"`
	Counterexamples []string `json:"counterexamples"`
	Alternatives    []string `json:"alternatives"`
	Origin          *Origin  `json:"origin"`
}

type FindingView struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
	Finding
	// Doubt says that a run it was established with can no longer be trusted.
	Doubt string `json:"doubt,omitempty"`
}

func (q FindingRequest) check() error {
	products := slices.Compact(slices.Sorted(slices.Values(q.Group.Products)))
	if len(products) == 0 || len(products) != len(q.Group.Products) || blank(products...) {
		return invalid("group.products")
	}
	t := q.TestSpec
	if blank(t.Indicator, t.BaseTerm, t.InteractionColumn) || t.Indicator == t.BaseTerm || t.Indicator == t.InteractionColumn || t.BaseTerm == t.InteractionColumn {
		return invalid("test_spec")
	}
	if blank(q.Method) {
		return invalid("method")
	}
	if blank(q.SearchRange) {
		return invalid("search_range")
	}
	// Having looked and found none is an answer too, and has to be written down.
	for name, list := range map[string][]string{"common_features": q.CommonFeatures, "counterexamples": q.Counterexamples, "alternatives": q.Alternatives} {
		if len(list) == 0 || blank(list...) {
			return invalid(name)
		}
	}
	return nil
}

// Find registers a group that looks different. That is no more than a reason to
// look closer.
func (s *Store) Find(study refs.Study, by refs.Actor, q FindingRequest) (FindingView, error) {
	if err := q.check(); err != nil {
		return FindingView{}, err
	}
	id := newID("f", q.RequestID, study)
	_, err := s.write(s.Journal.Write, s.request(study, by, q.RequestID, "finding", q), func(o *op) error {
		if q.Origin != nil {
			if err := o.origin(*q.Origin); err != nil {
				return err
			}
		}
		return o.put(finding, id, 0, Finding{placed: o.here(), Group: q.Group, TestSpec: q.TestSpec, Method: q.Method, SearchRange: q.SearchRange,
			CommonFeatures: q.CommonFeatures, Counterexamples: q.Counterexamples, Alternatives: q.Alternatives, Status: Exploratory, Origin: q.Origin, Moment: o.now, By: by})
	})
	if err != nil {
		return FindingView{}, err
	}
	return s.Finding(study, id)
}

func (o *op) finding(id string) (FindingView, error) {
	x, n, sha, err := last[Finding](o, finding, id)
	v := FindingView{ID: id, Version: n, SHA256: sha, Finding: x}
	if err != nil || x.Established == nil {
		return v, err
	}
	for _, t := range []Tested{x.Established.Test, x.Established.Base} {
		if err := trust.Run(o.store.Runs, o.store.Workspace, o.Study, t.Run, t.RunSHA256); err != nil {
			v.Doubt = t.Run + "：" + err.Error()
		}
	}
	return v, nil
}

func (s *Store) Finding(study refs.Study, id string) (x FindingView, err error) {
	err = s.read(study, func(o *op) error { x, err = o.finding(id); return err })
	return x, err
}

func (s *Store) Findings(study refs.Study) (list []FindingView, bad []Damaged, err error) {
	err = s.read(study, func(o *op) error { list, bad = each(o, finding, o.finding); return nil })
	return list, bad, err
}

type PromoteRequest struct {
	RequestID   string `json:"request_id"`
	BaseVersion int    `json:"base_version"`
	Test        Tested `json:"test"`
	Comparison  string `json:"comparison"`
	Reason      string `json:"reason"`
}

// Promote establishes a finding. The researcher decides, and only a test that can
// be checked again supports the decision.
func (s *Store) Promote(study refs.Study, by refs.Actor, id string, q PromoteRequest) (FindingView, error) {
	if !by.IsResearcher() {
		return FindingView{}, refs.ErrIdentity
	}
	if blank(q.Reason) || !fs.ID(q.Comparison) {
		return FindingView{}, invalid("reason, comparison")
	}
	r := s.request(study, by, q.RequestID, "finding.promote", []any{id, q})
	_, done, err := s.Journal.Answered(r)
	if err != nil {
		return FindingView{}, err
	}
	if !done {
		x, err := s.Finding(study, id)
		if err != nil {
			return FindingView{}, err
		}
		if x.Status != Exploratory {
			return FindingView{}, ErrSettled
		}
		p, err := s.proven(study, x.Finding, q)
		if err != nil {
			return FindingView{}, err
		}
		if _, err = s.write(s.Journal.Write, r, func(o *op) error {
			now, _, sha, err := last[Finding](o, finding, id)
			if err != nil {
				return err
			}
			if sha != x.SHA256 {
				return ErrSettled
			}
			p.By, p.Moment = by, o.now
			now.placed, now.Status, now.Established = o.here(), Established, p
			return o.put(finding, id, q.BaseVersion, now)
		}); err != nil {
			return FindingView{}, err
		}
	}
	return s.Finding(study, id)
}

func unproven(what string) error { return fmt.Errorf("%w：%s", ErrPromote, what) }

// tested opens a run that can be trusted and checks its report.
func (s *Store) tested(study refs.Study, t Tested) (*baseline.VerifiedRun, *estmodel.Model, error) {
	v, err := trust.Open(s.Runs, s.Workspace, study, t.Run, t.RunSHA256)
	if err != nil {
		return nil, nil, err
	}
	m, err := estmodel.Check(v)
	if err != nil {
		v.Close()
		return nil, nil, fmt.Errorf("%w：%s：%w", ErrPromote, t.Run, err)
	}
	return v, m, nil
}

// proven checks the test of a difference between groups.
func (s *Store) proven(study refs.Study, f Finding, q PromoteRequest) (*Promotion, error) {
	v, m, err := s.tested(study, q.Test)
	if err != nil {
		return nil, err
	}
	defer v.Close()
	if err = reported(v, m, f.TestSpec); err != nil {
		return nil, err
	}
	if err = framed(v, m, f); err != nil {
		return nil, err
	}
	raw, err := s.Journal.Root.ReadFile("comparisons/" + q.Comparison + ".json")
	if err != nil {
		return nil, fmt.Errorf("%w：比较表：%w", ErrPromote, err)
	}
	base, err := s.opposite(raw, study, q.Test)
	if err != nil {
		return nil, err
	}
	other, without, err := s.tested(study, base)
	if err != nil {
		return nil, err
	}
	defer other.Close()
	want := m.Expected
	want.Terms = slices.DeleteFunc(slices.Clone(want.Terms), func(t string) bool { return t == f.TestSpec.InteractionColumn })
	if len(want.Terms) != len(m.Expected.Terms)-1 || !sameSettings(want, without.Expected) || m.Report.Term != without.Report.Term {
		return nil, unproven("对照运行不是去掉交互项的同一模型")
	}
	if keysSHA(m.Keys) != keysSHA(without.Keys) {
		return nil, unproven("两个运行的样本不同")
	}
	return &Promotion{Test: q.Test, Base: base, Comparison: q.Comparison, ComparisonSHA256: fs.Hash(raw), Reason: q.Reason}, nil
}

// reported makes sure that the report estimates both terms, on the whole sample.
func reported(v *baseline.VerifiedRun, m *estmodel.Model, spec TestSpec) error {
	raw, err := estmodel.File(v, "output", m.Declaration.Output)
	if err != nil {
		return fmt.Errorf("%w：%w", ErrPromote, err)
	}
	var x struct {
		Coefficients map[string]struct {
			Estimate json.Number   `json:"estimate"`
			CI       []json.Number `json:"ci"`
			N        int           `json:"n"`
		} `json:"coefficients"`
	}
	if json.Unmarshal(raw, &x) != nil {
		return unproven("报告的 coefficients 格式不对")
	}
	for _, name := range []string{spec.BaseTerm, spec.InteractionColumn} {
		c, ok := x.Coefficients[name]
		if !ok || !slices.Contains(m.Expected.Terms, name) {
			return unproven("报告没有 " + name + " 的估计")
		}
		if !estmodel.Contains(c.CI, c.Estimate) || c.N != m.Report.N {
			return unproven("报告中 " + name + " 的估计、区间或样本量缺失或不符")
		}
		if name == m.Report.Term {
			a, _ := c.Estimate.Float64()
			if b, err := m.Report.Inference.Estimate.Float64(); err != nil || a != b {
				return unproven("报告中 " + name + " 有两个不同的估计")
			}
		}
	}
	return nil
}

// framed goes through the model frame row by row: the indicator marks exactly the
// products of the group, and the interaction is the product of the other two.
func framed(v *baseline.VerifiedRun, m *estmodel.Model, f Finding) error {
	const file = "out/frame.csv"
	if _, err := estmodel.File(v, "output", file); err != nil {
		return fmt.Errorf("%w：%w", ErrPromote, err)
	}
	r, err := v.CSV("outputs/" + file)
	if err != nil || r == nil {
		return unproven("模型框无法读取")
	}
	header, err := r.Read()
	if err != nil {
		return unproven("模型框无法读取")
	}
	spec, at := f.TestSpec, []int{}
	for _, name := range []string{v.Manifest.Extract.Sample.KeyCols[0], m.Declaration.Products.Key, spec.Indicator, spec.BaseTerm, spec.InteractionColumn} {
		i := slices.Index(header, name)
		if i < 0 || slices.Contains(header[i+1:], name) {
			return unproven("模型框没有 " + name + " 一列")
		}
		at = append(at, i)
	}
	keys, inside, others := []string{}, map[string]bool{}, false
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return unproven("模型框无法读取")
		}
		keys = append(keys, row[at[0]])
		product, number := row[at[1]], [3]float64{}
		for i := range number {
			if number[i], err = strconv.ParseFloat(row[at[2+i]], 64); err != nil || math.IsNaN(number[i]) || math.IsInf(number[i], 0) {
				return unproven("模型框有无法读取的数")
			}
		}
		member := slices.Contains(f.Group.Products, product)
		if number[0] != 0 && number[0] != 1 || (number[0] == 1) != member {
			return unproven("群体成员与指示栏不符")
		}
		if math.Abs(number[2]-number[1]*number[0]) > 1e-12 {
			return unproven("交互栏不等于目标项乘指示栏")
		}
		if member {
			inside[product] = true
		} else {
			others = true
		}
	}
	slices.Sort(keys)
	if !slices.Equal(keys, m.Keys) {
		return unproven("模型框与估计样本不同")
	}
	if len(inside) != len(f.Group.Products) || !others {
		return unproven("群体成员与指示栏不符")
	}
	return nil
}

// opposite replays a comparison and returns the run that stands against the test
// where only the specification changes.
func (s *Store) opposite(raw []byte, study refs.Study, test Tested) (Tested, error) {
	changed, err := specdiff.Verify(s.Runs, s.Workspace, raw)
	if err != nil {
		return Tested{}, fmt.Errorf("%w：比较表：%w", ErrPromote, err)
	}
	var t specdiff.SequenceTable
	if len(changed) > 0 || json.Unmarshal(raw, &t) != nil || t.Schema != specdiff.SequenceSchema {
		return Tested{}, unproven("比较表核对不通过，或不是同一样本的规格比较")
	}
	if t.Study != (specdiff.Study{ID: study.ID, Synthetic: study.Synthetic}) {
		return Tested{}, refs.ErrStudy
	}
	cells := map[string]Tested{}
	for _, c := range t.Cells {
		cells[c.Cell] = Tested{c.Run, c.RunSHA256}
	}
	steps := t.Steps
	if t.Alternative != nil {
		steps = append(slices.Clone(steps), t.Alternative.Steps...)
	}
	for _, x := range steps {
		if x.Kind == "spec" && cells[x.To] == test {
			return cells[x.From], nil
		}
	}
	return Tested{}, unproven("比较表没有引用这个检验运行")
}
