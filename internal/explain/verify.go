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
func (v *Verification) equal(what, who string, x, y any) {
	if !reflect.DeepEqual(x, y) {
		v.differ(what, who, "fit", shown(x), shown(y))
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
		if _, ok := account(t.Estimate.String(), false); !ok {
			return nil, bad("terms." + t.Name)
		}
		if _, ok := account(t.SE.String(), true); !ok || t.Name != w.Order[i] || slices.Contains(w.Order[:i], t.Name) || len(w.VCov[i]) != len(w.Terms) {
			return nil, bad("terms." + t.Name)
		}
		for k, x := range w.VCov[i] {
			if _, ok := account(x.String(), i == k); !ok {
				return nil, bad("vcov." + t.Name)
			}
		}
	}
	return &w, nil
}

// account reads a number that is going to be compared. Every account that a run
// gives of an estimate or a standard error passes here.
func account(raw string, deviation bool) (float64, bool) {
	x, ok := number(raw)
	return x, ok && (!deviation || x >= 0)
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
func (f *Frame) Verify() (*Verification, error) { return either(f, (*Frame).verify) }

func (f *Frame) verify() (*Verification, error) {
	if f.NoEstimate != nil {
		return nil, &Error{Code: "no_estimate", Fields: []string{f.NoEstimate.Cause}}
	}
	v := &Verification{State: NotReproduced, Tried: []string{}, Diffs: []Diff{}, WithoutEstimate: []string{}, Ambiguous: f.ambiguous(f.Term), frame: f}
	var w *written
	var err error
	if f.fit != nil {
		if w, err = parseFit(f.fit); err != nil {
			return nil, err
		}
	}
	v.stated(w)
	if v.Unsupported = f.unsupported(); len(v.Unsupported) > 0 {
		v.State, v.Alternative = Unsupported, proposal
		// The value is still shown, so all accounts of it have to agree.
		for i, what := range []string{"estimate", "se"} {
			list, err := v.accounts(w, i)
			if err != nil {
				return nil, err
			}
			v.Diffs = append(v.Diffs, compare(what, list, 0)...)
		}
		v.possible(w)
		if len(v.Diffs) > 0 {
			v.State = NotReproduced
		}
		return v, nil
	}
	m := f.model
	s, err := m.solve()
	if err != nil {
		return nil, err
	}
	v.Rank, v.DF, v.WithoutEstimate = s.rank, s.df, s.named(Absorbed, Collinear)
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
	if !s.signed(target) {
		return nil, &Error{Code: "sign_undetermined", Fields: []string{f.Term}}
	}
	if df, ok := rational(inf.DF.String()); !ok || df.Cmp(big.NewRat(int64(s.df), 1)) != 0 {
		v.differ("df", "recalculated", "report", s.df, inf.DF)
	}
	compared := func(quantity int, truth float64) ([]reading, error) {
		list, err := v.accounts(w, quantity)
		return append([]reading{{"recalculated", truth, ""}}, list...), err
	}
	list, err := compared(0, s.estimate[target])
	if err != nil {
		return nil, err
	}
	unit := math.Abs(s.scale[target])
	v.Diffs = append(v.Diffs, compare("estimate", list, unit)...)
	// Which correction was used is known from the fit. Without one, exactly one
	// of those that the kind of standard error allows has to give the number.
	options, _ := s.corrections()
	declared := ""
	if f.design != nil {
		declared = f.design.Correction
	}
	if w != nil {
		known := slices.Contains(options, w.Correction)
		if !known {
			v.differ("correction", "expected", "fit", strings.Join(options, " "), w.Correction)
		}
		if !known || declared != "" && w.Correction != declared {
			return v, nil
		}
		options = []string{w.Correction}
	}
	v.Tried = options
	matched, nearest := []string{}, []Diff(nil)
	for _, c := range options {
		vcov, why := s.corrected(c)
		if vcov == nil {
			return nil, &Error{Code: why, Fields: []string{"se", c}}
		}
		if list, err = compared(1, s.deviation(vcov, target)); err != nil {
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
		v.Correction = matched[0]
		v.vcov, _ = s.corrected(v.Correction)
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

// accounts are what the run gives for the estimate of the target, or for its
// standard error.
func (v *Verification) accounts(w *written, quantity int) ([]reading, error) {
	f, list := v.frame, []reading{}
	raw := []reading{}
	if w != nil {
		if i := slices.Index(w.Order, f.Term); i >= 0 {
			raw = append(raw, reading{who: "fit", raw: []json.Number{w.Terms[i].Estimate, w.Terms[i].SE}[quantity].String()})
		}
	}
	inf := f.report.Inference
	raw = append(raw, reading{who: "report", raw: []json.Number{inf.Estimate, inf.SE}[quantity].String()}, reading{who: "extract", raw: f.extracted[quantity]})
	for _, r := range raw {
		var ok bool
		if r.value, ok = account(r.raw, quantity == 1); !ok {
			return nil, &Error{Code: "invalid_number", Fields: []string{r.who, []string{"estimate", "se"}[quantity]}}
		}
		if r.who == "fit" {
			r.raw = "" // is never rounded
		} else if _, low := r.decimals(); low {
			v.LowPrecision = true
		}
		list = append(list, r)
	}
	return list, nil
}

// stated compares what the run says about its model with the frame, the design
// and itself. None of this needs a new estimate, so it holds for every model.
func (v *Verification) stated(w *written) {
	f := v.frame
	m, inf := f.model, f.report.Inference
	for _, name := range f.differs {
		v.differ("design."+name, "design", "frame", "declared factors", "column")
	}
	if !slices.Contains(f.settings.Terms, f.Term) {
		v.differ("estimate", "model", "report", "not_in_model", inf.Estimate)
	}
	if m.cluster != nil && (inf.Groups == nil || *inf.Groups != m.cluster.count) {
		v.differ("groups", "recalculated", "report", m.cluster.count, "different")
	}
	df, ok := rational(inf.DF.String())
	if !ok || df.Sign() <= 0 {
		v.differ("df", "report", "model", inf.DF, "not positive")
	}
	if w == nil {
		return
	}
	if !covariances(w.VCov) {
		v.differ("vcov", "fit", "model", "not positive semidefinite", "covariances")
	}
	v.equal("n", "frame", f.N, w.N)
	// Of terms that determine each other the rank counts some, and no estimate any.
	if w.K != w.Rank || w.Rank < len(w.Order) || w.Rank > len(w.Order)+len(w.Absorbed) {
		v.differ("rank", "fit", "fit", w.K, w.Rank)
	}
	if !ok || df.Cmp(big.NewRat(int64(w.DF), 1)) != 0 {
		v.differ("df", "report", "fit", inf.DF, w.DF)
	}
	if !slices.Contains(w.Order, f.Term) || slices.Contains(w.Absorbed, f.Term) {
		v.differ("estimate", "report", "fit", inf.Estimate, "absent")
	}
	if both := slices.Concat(w.Order, w.Absorbed); !slices.Equal(slices.Sorted(slices.Values(both)), slices.Sorted(slices.Values(f.settings.Terms))) {
		v.differ("terms", "model", "fit", shown(f.settings.Terms), shown(both))
	}
	// Which levels are redundant is only known for two effects.
	levels, _ := m.levels()
	if !slices.EqualFunc(levels, w.FixedEffects, func(a, b Effect) bool {
		return a.Name == b.Name && a.Levels == b.Levels && (len(levels) > 2 || a.Redundant == b.Redundant)
	}) {
		v.differ("fixed_effects", "frame", "fit", shown(levels), shown(w.FixedEffects))
	}
	if f.design != nil {
		v.equal("intercept", "design", *f.design.Intercept, w.Intercept)
		v.equal("correction", "design", f.design.Correction, w.Correction)
	}
	for a, t := range w.Terms {
		if i := slices.Index(f.settings.Terms, t.Name); i >= 0 && f.design != nil {
			v.equal("factors."+t.Name, "design", f.design.Terms[i].Factors, t.Factors)
			v.equal("kind."+t.Name, "design", f.design.Terms[i].Kind(), t.Kind)
		}
		se, _ := number(t.SE.String())
		own, _ := number(w.VCov[a][a].String())
		if !(math.Abs(se-math.Sqrt(own)) <= relative*se) {
			v.differ("vcov."+t.Name+".se", "fit", "fit.vcov", t.SE, shortest(math.Sqrt(own)))
		}
		for b := range w.Terms[:a] {
			x, _ := number(w.VCov[a][b].String())
			y, _ := number(w.VCov[b][a].String())
			other, _ := number(w.Terms[b].SE.String())
			if !(math.Abs(x-y) <= matrix*math.Abs(x)+smallMatrix*se*other) {
				v.differ("vcov."+t.Name+"."+w.Order[b], "fit", "fit", w.VCov[a][b], w.VCov[b][a])
			}
		}
	}
}

// possible compares what is said about a model that is not solved here with what
// the fixed effects leave of its terms, whatever the weights are.
func (v *Verification) possible(w *written) {
	f := v.frame
	gone := f.model.absorbed()
	if slices.Contains(gone, f.Term) {
		v.differ("estimate", "frame", "report", Absorbed, f.report.Inference.Estimate)
	}
	if w == nil {
		return
	}
	for _, t := range w.Order {
		if t != f.Term && slices.Contains(gone, t) {
			v.differ("estimate."+t, "frame", "fit", Absorbed, "a number")
		}
	}
	if most := len(f.settings.Terms) - len(gone); w.Rank > most {
		v.differ("rank", "frame", "fit", fmt.Sprint("at most ", most), w.Rank)
	}
}

// covariances says that a matrix can be one, but for the rounding of its entries:
// all correlations together leave no variance below zero.
func covariances(list [][]json.Number) bool {
	k := len(list)
	size, a := make([]float64, k), make([][]float64, k)
	for i, row := range list {
		own, _ := number(row[i].String())
		size[i] = math.Sqrt(own)
	}
	for i, row := range list {
		a[i] = make([]float64, k)
		for j := range i {
			x, _ := number(row[j].String())
			if x == 0 {
				continue
			}
			if a[i][j] = x / size[i] / size[j]; !finite(a[i][j]) {
				return false
			}
		}
		a[i][i] = 1 + matrix*float64(k)
	}
	// Cholesky, by columns.
	for j := range k {
		if !(a[j][j] > 0) {
			return false
		}
		for i := j + 1; i < k; i++ {
			by := a[i][j] / a[j][j]
			for h := j + 1; h <= i; h++ {
				a[i][h] -= by * a[h][j]
			}
		}
	}
	return true
}

// whole compares the rest of what the run wrote about its fit with the new one.
func (v *Verification) whole(w *written, s *solution) {
	f := v.frame
	order := []string{}
	for _, i := range s.order {
		order = append(order, s.names[i])
	}
	v.equal("terms", "recalculated", order, w.Order)
	v.equal("k", "recalculated", s.rank, w.K)
	v.equal("rank", "recalculated", s.rank, w.Rank)
	v.equal("df", "recalculated", s.df, w.DF)
	v.equal("intercept", "recalculated", s.constant, w.Intercept)
	v.equal("absorbed", "recalculated", s.named(Absorbed, Collinear), w.Absorbed)
	if !slices.Equal(order, w.Order) {
		return
	}
	for a := range s.order {
		t := w.Terms[a]
		unit := math.Abs(s.scale[a])
		se := s.deviation(v.vcov, a)
		estimate, _ := number(t.Estimate.String())
		stated, _ := number(t.SE.String())
		if t.Name != f.Term {
			v.Diffs = append(v.Diffs, compare("estimate."+t.Name, []reading{{"recalculated", s.estimate[a], ""}, {"fit", estimate, ""}}, unit)...)
			v.Diffs = append(v.Diffs, compare("se."+t.Name, []reading{{"recalculated", se, ""}, {"fit", stated, ""}}, unit)...)
		}
		for b := range s.order {
			got, _ := number(w.VCov[a][b].String())
			want := s.shared(v.vcov, a, b)
			if !finite(want) {
				v.differ("vcov."+t.Name+"."+order[b], "recalculated", "fit", outOfRange, shortest(got))
				continue
			}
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
