package explain

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

// States of a verification. Only the first two let anything else be computed.
const (
	Verified      = "verified"
	TargetOnly    = "target_only"
	NotReproduced = "not_reproduced"
)

// How far two accounts of the same number may differ.
const (
	relative    = 1e-6
	matrix      = 1e-4
	small       = 1e-10 // below this a number is compared by its difference
	smallMatrix = 1e-12
)

// Diff is one disagreement between two accounts of the model.
type Diff struct {
	What    string    `json:"what"`
	Between [2]string `json:"between"`
	Values  [2]string `json:"values"`
	// Relative is absent when the difference is not one of size.
	Relative *float64 `json:"relative,omitempty"`
}

// Verification compares a recalculation with every account that the run gives.
type Verification struct {
	State        string   `json:"state"`
	Unsupported  []string `json:"unsupported,omitempty"`
	Alternative  string   `json:"alternative,omitempty"`
	Correction   string   `json:"correction,omitempty"`
	Tried        []string `json:"tried"`
	Diffs        []Diff   `json:"diffs"`
	LowPrecision bool     `json:"low_precision"`
	Estimate     *float64 `json:"estimate"`
	SE           *float64 `json:"se"`
	Rank         int      `json:"rank,omitempty"`
	DF           int      `json:"df,omitempty"`
	// WithoutEstimate are the terms of the model that have no coefficient.
	WithoutEstimate []string `json:"without_estimate"`
	Ambiguous       []string `json:"ambiguous_in_sample,omitempty"`

	frame *Frame
	fit   *solution
	vcov  [][]float64
}

func (v *Verification) usable() bool {
	return v != nil && v.fit != nil && (v.State == Verified || v.State == TargetOnly)
}

func (v *Verification) differ(what, a, b string, x, y any) {
	v.Diffs = append(v.Diffs, Diff{What: what, Between: [2]string{a, b}, Values: [2]string{fmt.Sprint(x), fmt.Sprint(y)}})
}

// equal compares two values item by item, and shows them so that the items stay
// apart: a name can have a space in it.
func (v *Verification) equal(what string, x, y any) {
	if !reflect.DeepEqual(x, y) {
		v.differ(what, "recalculated", "fit", shown(x), shown(y))
	}
}
func shown(x any) string { b, _ := json.Marshal(x); return string(b) }

// written is the format ariadne.fit/v1. K and the rank count the estimable terms
// only, without the fixed effects or the intercept.
type written struct {
	Schema    string `json:"schema"`
	Intercept bool   `json:"intercept"`
	Terms     []struct {
		Name     string            `json:"name"`
		Kind     string            `json:"kind"`
		Factors  []estmodel.Factor `json:"factors"`
		Estimate json.Number       `json:"estimate"`
		SE       json.Number       `json:"se"`
	} `json:"terms"`
	VCov         [][]json.Number `json:"vcov"`
	Order        []string        `json:"vcov_order"`
	FixedEffects []Effect        `json:"fixed_effects"`
	N            int             `json:"n"`
	K            int             `json:"k"`
	Rank         int             `json:"rank"`
	DF           int             `json:"df"`
	Correction   string          `json:"correction"`
	Absorbed     []string        `json:"absorbed"`
}

// incomplete names a member that the format requires and the file does not have.
// The decoder would take a missing one for zero, and a text for a number.
func incomplete(tree any) string {
	missing := ""
	members := func(path string, x any, names ...string) map[string]any {
		m, _ := x.(map[string]any)
		for _, n := range names {
			if m[n] == nil && missing == "" {
				missing = path + n
			}
		}
		return m
	}
	numeric := func(path string, x any) {
		if _, ok := x.(json.Number); !ok && missing == "" {
			missing = path
		}
	}
	list := func(x any) []any { l, _ := x.([]any); return l }
	fit := members("", tree, "schema", "intercept", "terms", "vcov", "vcov_order", "fixed_effects", "n", "k", "rank", "df", "correction", "absorbed")
	for _, x := range list(fit["terms"]) {
		t := members("terms.", x, "name", "kind", "factors", "estimate", "se")
		numeric("terms.estimate", t["estimate"])
		numeric("terms.se", t["se"])
		for _, y := range list(t["factors"]) {
			members("terms.factors.", y, "column", "power")
		}
	}
	for _, x := range list(fit["fixed_effects"]) {
		members("fixed_effects.", x, "name", "levels", "redundant")
	}
	for _, row := range list(fit["vcov"]) {
		for _, x := range list(row) {
			numeric("vcov", x)
		}
	}
	return missing
}

func parseFit(raw []byte) (*written, error) {
	var w written
	bad := func(field string) error { return &Error{Code: "fit_invalid", Fields: []string{fitFile, field}} }
	tree, err := contrast.DecodeUnique(raw, &w)
	if err != nil {
		return nil, bad("json")
	}
	if field := incomplete(tree); field != "" {
		return nil, bad(field)
	}
	if w.Schema != "ariadne.fit/v1" {
		return nil, bad("schema")
	}
	if len(w.VCov) != len(w.Terms) || len(w.Order) != len(w.Terms) {
		return nil, bad("vcov")
	}
	for i, t := range w.Terms {
		_, a := number(t.Estimate.String())
		_, b := number(t.SE.String())
		if !a || !b || t.Name != w.Order[i] || slices.Contains(w.Order[:i], t.Name) || len(w.VCov[i]) != len(w.Terms) {
			return nil, bad("terms." + t.Name)
		}
		for _, x := range w.VCov[i] {
			if _, ok := number(x.String()); !ok {
				return nil, bad("vcov." + t.Name)
			}
		}
	}
	return &w, nil
}

// reading is one account of a number. Only a report and an extracted value can
// be rounded so far that their own decimals decide.
type reading struct {
	who   string
	value float64
	raw   string
}

func (r reading) decimals() (int, bool) {
	if r.raw == "" {
		return 0, false
	}
	mantissa, exp, _ := strings.Cut(strings.ToLower(r.raw), "e")
	whole, fraction, _ := strings.Cut(strings.TrimLeft(mantissa, "+-"), ".")
	n, _ := strconv.Atoi(exp)
	return max(0, len(fraction)-n), len(strings.TrimLeft(whole+fraction, "0")) < 6
}

// agree compares two accounts. unit is the size of a coefficient between
// variables of equal spread: a number is small only next to that, so that a
// coefficient in small units is still compared by its digits.
func agree(a, b reading, truth, unit float64) bool {
	da, la := a.decimals()
	db, lb := b.decimals()
	if la || lb {
		d := da
		if !la || lb && db < da {
			d = db
		}
		x, _ := strconv.ParseFloat(strconv.FormatFloat(a.value, 'f', d, 64), 64)
		y, _ := strconv.ParseFloat(strconv.FormatFloat(b.value, 'f', d, 64), 64)
		return x == y
	}
	if limit := floor(unit); math.Abs(truth) < limit {
		return math.Abs(a.value) <= limit && math.Abs(b.value) <= limit && math.Abs(a.value-b.value) <= limit
	}
	return math.Abs(a.value-b.value) <= relative*math.Abs(truth)
}

func floor(unit float64) float64 { return small * min(1, unit) }

// negligible says that the target is too close to zero to have a sign.
func (v *Verification) negligible() bool {
	return math.Abs(*v.Estimate) < floor(math.Abs(v.fit.scale[v.fit.position(v.frame.Term)]))
}

// compare adds a Diff for every pair of accounts that disagree.
func compare(what string, list []reading, unit float64) []Diff {
	out := []Diff{}
	for i, a := range list {
		for _, b := range list[i+1:] {
			if !agree(a, b, list[0].value, unit) {
				d := Diff{What: what, Between: [2]string{a.who, b.who}, Values: [2]string{shortest(a.value), shortest(b.value)}}
				if r := math.Abs(a.value-b.value) / max(math.Abs(a.value), math.Abs(b.value)); finite(r) {
					d.Relative = &r
				}
				out = append(out, d)
			}
		}
	}
	return out
}

// Verify recalculates the model from the frame and compares the target in all
// accounts, and the whole fit where the run wrote one.
func (f *Frame) Verify() (*Verification, error) {
	if f.NoEstimate != nil {
		return nil, &Error{Code: "no_estimate", Fields: []string{f.NoEstimate.Cause}}
	}
	v := &Verification{State: NotReproduced, Tried: []string{}, Diffs: []Diff{}, WithoutEstimate: []string{}, Ambiguous: f.ambiguous(f.Term), frame: f}
	if v.Unsupported = f.unsupported(); len(v.Unsupported) > 0 {
		v.State, v.Alternative = Unsupported, proposal
		// The value is still shown, so its two accounts have to agree.
		inf := f.report.Inference
		for i, x := range []struct{ what, report string }{{"estimate", inf.Estimate.String()}, {"se", inf.SE.String()}} {
			a, first := number(x.report)
			b, second := number(f.extracted[i])
			if !first || !second {
				return nil, &Error{Code: "invalid_number", Fields: []string{x.what}}
			}
			v.Diffs = append(v.Diffs, compare(x.what, []reading{{"report", a, x.report}, {"extract", b, f.extracted[i]}}, 0)...)
		}
		if !slices.Contains(f.settings.Terms, f.Term) {
			v.differ("estimate", "model", "report", "not_in_model", inf.Estimate)
		}
		if len(v.Diffs) > 0 {
			v.State = NotReproduced
		}
		return v, nil
	}
	var w *written
	var err error
	if f.fit != nil {
		if w, err = parseFit(f.fit); err != nil {
			return nil, err
		}
	}
	m := f.model
	if f.design == nil && w != nil && len(m.effects) == 0 {
		m.constant = w.Intercept
	}
	s, err := m.solve()
	if err != nil {
		return nil, err
	}
	v.Rank, v.DF, v.WithoutEstimate = s.rank, s.df, s.named(Absorbed, Collinear)
	for _, name := range f.differs {
		v.differ("design."+name, "design", "frame", "declared factors", "column")
	}
	target := s.position(f.Term)
	inf := f.report.Inference
	if target < 0 {
		state := "not_in_model"
		if i := slices.Index(m.names, f.Term); i >= 0 {
			state = s.states[i]
		}
		v.differ("estimate", "recalculated", "report", state, inf.Estimate)
		return v, nil
	}
	if s.noSE != "" {
		return nil, &Error{Code: s.noSE, Fields: []string{"se"}}
	}
	if df, ok := rational(inf.DF.String()); !ok || df.Cmp(big.NewRat(int64(s.df), 1)) != 0 {
		v.differ("df", "recalculated", "report", s.df, inf.DF)
	}
	if m.cluster != nil && (inf.Groups == nil || *inf.Groups != m.cluster.count) {
		v.differ("groups", "recalculated", "report", m.cluster.count, "different")
	}
	accounts := func(quantity int, truth float64) ([]reading, error) {
		list := []reading{{"recalculated", truth, ""}}
		if w != nil {
			if i := slices.Index(w.Order, f.Term); i >= 0 {
				x, _ := number([]json.Number{w.Terms[i].Estimate, w.Terms[i].SE}[quantity].String())
				list = append(list, reading{"fit", x, ""})
			}
		}
		for _, r := range []struct{ who, raw string }{{"report", []json.Number{inf.Estimate, inf.SE}[quantity].String()}, {"extract", f.extracted[quantity]}} {
			x, ok := number(r.raw)
			if !ok {
				return nil, &Error{Code: "invalid_number", Fields: []string{r.who}}
			}
			y := reading{r.who, x, r.raw}
			if _, low := y.decimals(); low {
				v.LowPrecision = true
			}
			list = append(list, y)
		}
		return list, nil
	}
	list, err := accounts(0, s.estimate[target])
	if err != nil {
		return nil, err
	}
	unit := math.Abs(s.scale[target])
	v.Diffs = append(v.Diffs, compare("estimate", list, unit)...)
	// Which correction was used is known from the fit. Without one, exactly one
	// of those that the kind of standard error allows has to give the number.
	options, factors := s.corrections()
	declared := ""
	if f.design != nil {
		declared = f.design.Correction
	}
	if w != nil {
		if !slices.Contains(options, w.Correction) || declared != "" && w.Correction != declared {
			v.differ("correction", "expected", "fit", strings.Join(append(options, declared), " "), w.Correction)
			return v, nil
		}
		options = []string{w.Correction}
	}
	v.Tried = options
	matched, nearest := []string{}, []Diff(nil)
	for _, c := range options {
		se := s.deviation(s.vcov, target) * math.Sqrt(factors[c])
		if list, err = accounts(1, se); err != nil {
			return nil, err
		}
		diffs := compare("se", list, unit)
		if len(diffs) == 0 {
			matched = append(matched, c)
		}
		if nearest == nil || c == declared {
			nearest = diffs
		}
	}
	switch {
	case len(matched) == 0:
		v.Diffs = append(v.Diffs, nearest...)
	case len(matched) > 1:
		v.differ("correction", "recalculated", "report", strings.Join(matched, " "), "not distinguishable")
	case declared != "" && matched[0] != declared:
		v.differ("correction", "design", "recalculated", declared, matched[0])
	default:
		v.Correction, v.vcov = matched[0], s.corrected(matched[0])
	}
	if w != nil && v.vcov != nil {
		v.whole(w, s)
	}
	if len(v.Diffs) > 0 {
		v.vcov = nil
		return v, nil
	}
	v.State, v.fit = TargetOnly, s
	if w != nil && f.design != nil {
		v.State = Verified
	}
	estimate, se := s.estimate[target], s.deviation(v.vcov, target)
	v.Estimate, v.SE = &estimate, &se
	return v, nil
}

// linear are the names under which a program reports least squares.
var linear = []string{"normal_equations", "qr", "modified_gram_schmidt", "ols", "least_squares"}

// unsupported lists what keeps this package from recalculating a model. It is the
// only place that decides this, for a diagnosis as well as for a verification. A
// run without a report has no algorithm to judge, only the declared settings.
func (f *Frame) unsupported() []string {
	out := []string{}
	if f.settings.Weights != nil {
		out = append(out, "weights")
	}
	if len(f.model.effects) > 2 {
		out = append(out, "fixed_effects")
	}
	if se := f.model.se; !slices.Contains([]string{"iid", "hc1", "cluster"}, se) || (se == "cluster") != (f.model.cluster != nil) {
		out = append(out, "inference.se_type")
	}
	if a := f.report.Engine.Algorithm; a != "" && !slices.Contains(linear, a) {
		out = append(out, "engine.algorithm")
	}
	return out
}

// whole compares everything else that the run wrote about its fit.
func (v *Verification) whole(w *written, s *solution) {
	f := v.frame
	order := []string{}
	for _, i := range s.order {
		order = append(order, s.names[i])
	}
	v.equal("terms", order, w.Order)
	v.equal("n", len(s.keys), w.N)
	v.equal("k", s.rank, w.K)
	v.equal("rank", s.rank, w.Rank)
	v.equal("df", s.df, w.DF)
	v.equal("intercept", s.constant, w.Intercept)
	v.equal("fixed_effects", s.levels, w.FixedEffects)
	v.equal("absorbed", s.named(Absorbed, Collinear), w.Absorbed)
	if !slices.Equal(order, w.Order) {
		return
	}
	for a, i := range s.order {
		t := w.Terms[a]
		if f.design != nil {
			v.equal("factors."+t.Name, f.design.Terms[i].Factors, t.Factors)
			v.equal("kind."+t.Name, f.design.Terms[i].Kind(), t.Kind)
		}
		unit := math.Abs(s.scale[a])
		se := s.deviation(v.vcov, a)
		estimate, _ := number(t.Estimate.String())
		stated, _ := number(t.SE.String())
		own, _ := number(w.VCov[a][a].String())
		if t.Name != f.Term {
			v.Diffs = append(v.Diffs, compare("estimate."+t.Name, []reading{{"recalculated", s.estimate[a], ""}, {"fit", estimate, ""}}, unit)...)
			v.Diffs = append(v.Diffs, compare("se."+t.Name, []reading{{"recalculated", se, ""}, {"fit", stated, ""}}, unit)...)
		}
		v.Diffs = append(v.Diffs, compare("vcov."+t.Name+".se", []reading{{"recalculated", se, ""}, {"fit", stated, ""}, {"fit.vcov", math.Sqrt(own), ""}}, unit)...)
		for b := range s.order {
			got, _ := number(w.VCov[a][b].String())
			want := s.shared(v.vcov, a, b)
			// A covariance can cancel out. What is left is then only rounding of
			// the two standard errors, which has no digits to compare.
			both := se * s.deviation(v.vcov, b)
			limit := max(matrix*math.Abs(want), smallMatrix*both)
			if math.Abs(want) < small {
				limit = max(limit, min(smallMatrix, max(matrix*both, small*small*unit*math.Abs(s.scale[b]))))
			}
			if !(math.Abs(got-want) <= limit) {
				v.differ("vcov."+t.Name+"."+order[b], "recalculated", "fit", shortest(want), shortest(got))
			}
		}
	}
}
