package explain

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

// table is a model in memory. Its report, extraction and fit are written from
// the solution itself, so that a test can change one of them.
type tableModel struct {
	columns  map[string][]float64
	labels   map[string][]string
	terms    []estmodel.Term
	effects  []string
	se       string
	cluster  string
	constant bool
}

func linearTerm(name string) estmodel.Term {
	return estmodel.Term{Name: name, Factors: []estmodel.Factor{{Column: name, Power: 1}}}
}

func (m tableModel) frame(t testing.TB) *Frame {
	t.Helper()
	f := &Frame{Study: synthetic, Run: "run", RunSHA256: "sha", Term: m.terms[0].Name, text: map[string][]string{}, values: map[string][]float64{}}
	d := &estmodel.Design{Intercept: &m.constant, Terms: m.terms, Correction: map[string]string{"iid": "none", "hc1": "hc1", "cluster": "cluster_g"}[m.se]}
	f.settings = estmodel.Settings{Outcome: "y", FixedEffects: m.effects, Inference: estmodel.Inference{SEType: m.se}}
	if m.cluster != "" {
		f.settings.Inference.Cluster = &m.cluster
	}
	for name, x := range m.columns {
		f.N = len(x)
		for _, v := range x {
			f.text[name] = append(f.text[name], shortest(v))
		}
	}
	for name, x := range m.labels {
		f.text[name] = x
	}
	for i := range f.N {
		f.model.keys = append(f.model.keys, fmt.Sprintf("k%06d", i))
	}
	f.products = m.labels["app"]
	for _, x := range m.terms {
		f.settings.Terms = append(f.settings.Terms, x.Name)
		if m.columns[x.Name] == nil {
			for _, v := range get[[]float64](t)(f.product(x)) {
				f.text[x.Name] = append(f.text[x.Name], shortest(v))
			}
		}
	}
	must(t, f.build(d))
	return f
}

// report writes all accounts of the model as a right script would.
func (f *Frame) reported(t testing.TB) *Frame {
	t.Helper()
	s := get[*solution](t)(f.model.solve())
	at := s.position(f.Term)
	if at < 0 || s.noSE != "" {
		t.Fatal(s.states, s.noSE)
	}
	vcov, _ := s.corrected(f.design.Correction)
	terms, order, shared := []any{}, []string{}, [][]float64{}
	for a, i := range s.order {
		x := f.design.Terms[i]
		order = append(order, x.Name)
		terms = append(terms, map[string]any{"name": x.Name, "kind": x.Kind(), "factors": x.Factors, "estimate": s.estimate[a], "se": s.deviation(vcov, a)})
		row := []float64{}
		for b := range s.order {
			row = append(row, s.shared(vcov, a, b))
		}
		shared = append(shared, row)
	}
	f.fit = get[[]byte](t)(json.Marshal(map[string]any{"schema": "ariadne.fit/v1", "intercept": s.constant, "terms": terms, "vcov": shared, "vcov_order": order,
		"fixed_effects": s.levels, "n": f.N, "k": s.rank, "rank": s.rank, "df": s.df, "correction": f.design.Correction, "absorbed": s.named(Absorbed, Collinear)}))
	f.report.Inference = estmodel.Statistics{Inference: f.settings.Inference, DF: estmodel.Freedom(fmt.Sprint(s.df)), Level: ".95",
		Estimate: json.Number(shortest(s.estimate[at])), SE: json.Number(shortest(s.deviation(vcov, at)))}
	if s.cluster != nil {
		f.report.Inference.Groups = &s.cluster.count
	}
	f.extracted = [2]string{f.report.Inference.Estimate.String(), f.report.Inference.SE.String()}
	return f
}

func (m tableModel) verify(t testing.TB) *Verification {
	t.Helper()
	v := get[*Verification](t)(m.frame(t).reported(t).Verify())
	if v.State != Verified {
		t.Fatalf("%+v", v.Diffs)
	}
	return v
}

// exactly solves the same problem in rational numbers: dummies for all groups,
// normal equations, no rounding anywhere.
func exactly(t testing.TB, m tableModel) []*big.Rat {
	t.Helper()
	cols := [][]*big.Rat{}
	column := func(x []float64) []*big.Rat {
		out := []*big.Rat{}
		for _, v := range x {
			out = append(out, new(big.Rat).SetFloat64(v))
		}
		return out
	}
	for _, x := range m.terms {
		cols = append(cols, column(m.columns[x.Name]))
	}
	for k, e := range m.effects {
		for i, level := range slices.Compact(slices.Sorted(slices.Values(m.labels[e]))) {
			if k > 0 && i == 0 {
				continue
			}
			x := []float64{}
			for _, l := range m.labels[e] {
				if l == level {
					x = append(x, 1)
				} else {
					x = append(x, 0)
				}
			}
			cols = append(cols, column(x))
		}
	}
	y := column(m.columns["y"])
	n := len(cols)
	a := make([][]*big.Rat, n)
	product := func(x, y []*big.Rat) *big.Rat {
		s := new(big.Rat)
		for i := range x {
			s.Add(s, new(big.Rat).Mul(x[i], y[i]))
		}
		return s
	}
	for i := range cols {
		for j := range cols {
			a[i] = append(a[i], product(cols[i], cols[j]))
		}
		a[i] = append(a[i], product(cols[i], y))
	}
	for i := range n {
		p := i
		for p < n && a[p][i].Sign() == 0 {
			p++
		}
		if p == n {
			t.Fatal("the exact problem is singular")
		}
		a[i], a[p] = a[p], a[i]
		pivot := new(big.Rat).Set(a[i][i])
		for k := range a[i] {
			a[i][k].Quo(a[i][k], pivot)
		}
		for j := range n {
			if j != i {
				f := new(big.Rat).Set(a[j][i])
				for k := range a[j] {
					a[j][k].Sub(a[j][k], new(big.Rat).Mul(f, a[i][k]))
				}
			}
		}
	}
	out := []*big.Rat{}
	for i := range m.terms {
		out = append(out, a[i][n])
	}
	return out
}

// panel is a sample of products and months with two regressors.
func panel(seed uint64) tableModel {
	r := rand.New(rand.NewPCG(seed, 7))
	m := tableModel{columns: map[string][]float64{}, labels: map[string][]string{}, terms: []estmodel.Term{linearTerm("x"), linearTerm("z")},
		effects: []string{"app", "month"}, se: "cluster", cluster: "app"}
	for a := range 6 {
		for q := range 5 {
			if a == 2 && q == 3 {
				continue // unbalanced, so one pass over the effects is not enough
			}
			x, z := float64(r.IntN(100)), float64(r.IntN(100))
			m.columns["x"] = append(m.columns["x"], x)
			m.columns["z"] = append(m.columns["z"], z)
			m.columns["y"] = append(m.columns["y"], 3*x-2*z+float64(a*10+q+r.IntN(20)))
			m.labels["app"] = append(m.labels["app"], fmt.Sprint("a", a))
			m.labels["month"] = append(m.labels["month"], fmt.Sprint("m", q))
		}
	}
	return m
}

func (m tableModel) with(name string, change func(float64) float64) tableModel {
	out := m
	out.columns = map[string][]float64{}
	for k, x := range m.columns {
		out.columns[k] = slices.Clone(x)
	}
	for i, v := range out.columns[name] {
		out.columns[name][i] = change(v)
	}
	return out
}

func (m tableModel) compare(t *testing.T, tolerance float64) {
	t.Helper()
	s := get[*solution](t)(m.frame(t).model.solve())
	if len(s.order) != len(m.terms) {
		t.Fatal(s.states)
	}
	for i, want := range exactly(t, m) {
		w := float(want)
		if !(math.Abs(s.estimate[i]-w) <= tolerance*math.Abs(w)) {
			t.Fatalf("%s: got %.17g want %.17g", s.names[i], s.estimate[i], w)
		}
	}
}

func TestSolveIsExactOnHardColumns(t *testing.T) {
	m := panel(1)
	for name, c := range map[string]struct {
		tableModel
		tolerance float64
	}{
		"plain": {m, 1e-12},
		// A mean of 2^40 with steps of one: a tolerance relative to the raw
		// column would call this constant.
		"large mean":            {m.with("x", func(v float64) float64 { return v + 1<<40 }), 1e-11},
		"large mean, fractions": {m.with("x", func(v float64) float64 { return 1e6 + v/1024 }), 1e-8},
		"huge and tiny":         {m.with("x", func(v float64) float64 { return v * 0x1p400 }).with("z", func(v float64) float64 { return v * 0x1p-400 }), 1e-12},
		"near the limit":        {m.with("x", func(v float64) float64 { return v * 0x1p1015 }), 1e-12},
		"nearly collinear":      {almost(m, 0x1p-20), 1e-8},
	} {
		t.Run(name, func(t *testing.T) { c.compare(t, c.tolerance) })
	}
}

// almost makes z almost the same as x.
func almost(m tableModel, by float64) tableModel {
	i := -1
	x := m.columns["x"]
	return m.with("z", func(v float64) float64 { i++; return x[i] + v*by })
}

// Between a clear remainder and pure rounding nobody can tell, and nothing is
// said. The size of the gap decides, not the unit of the columns.
func TestTermStates(t *testing.T) {
	m := panel(2)
	apps := map[string]float64{"a0": 1, "a1": 5, "a2": 2, "a3": 8, "a4": 0.1, "a5": 7}
	i := -1
	constant := m.with("z", func(float64) float64 { i++; return apps[m.labels["app"][i]] })
	for name, c := range map[string]struct {
		tableModel
		want [2]string
	}{
		"both":               {m, [2]string{Estimable, Estimable}},
		"near":               {almost(m, 0x1p-20), [2]string{Estimable, Estimable}},
		"too near":           {almost(m, 0x1p-37), [2]string{Undetermined, Undetermined}},
		"same":               {almost(m, 0), [2]string{Collinear, Collinear}},
		"same in other unit": {almost(m, 0).with("z", func(v float64) float64 { return v / 1e22 }), [2]string{Collinear, Collinear}},
		"same but rounded":   {almost(m, 0).with("z", func(v float64) float64 { return v / 3 }), [2]string{Undetermined, Undetermined}},
		"one zero":           {m.with("z", func(float64) float64 { return 0 }), [2]string{Estimable, Absorbed}},
		"one constant":       {m.with("z", func(float64) float64 { return 0.1 }), [2]string{Estimable, Absorbed}},
		"by product":         {constant, [2]string{Estimable, Absorbed}},
		"by product, tiny":   {constant.with("z", func(v float64) float64 { return v * 1e-300 }), [2]string{Estimable, Absorbed}},
		"large mean":         {m.with("z", func(v float64) float64 { return 1<<50 + v }), [2]string{Estimable, Estimable}},
	} {
		t.Run(name, func(t *testing.T) {
			f := c.frame(t)
			a := get[*Absorption](t)(f.Absorbed())
			for k, x := range a.Terms {
				if x.State != c.want[k] || (x.Message == "") != (x.State == Estimable) {
					t.Fatalf("%+v", a.Terms)
				}
			}
			if c.want[0] == Collinear && !slices.Equal(a.Terms[0].With, []string{"z"}) {
				t.Fatalf("%+v", a.Terms)
			}
			_, err := f.model.solve()
			if c.want[0] == Undetermined {
				refused(t, err, Undetermined, "x")
			} else {
				must(t, err)
			}
		})
	}
	// Each effect that suffices is named, and only those.
	f := constant.frame(t)
	if a := get[*Absorption](t)(f.Absorbed()); !slices.Equal(a.Terms[1].By, []string{"app"}) || len(a.Alternatives) != 1 || a.Alternatives[0].Without != "app" {
		t.Fatalf("%+v", a)
	}
}

func TestCollinearNamesOnlyWhatIsNeeded(t *testing.T) {
	m := panel(3)
	m.columns["u"], m.columns["v"] = []float64{}, []float64{}
	for i, x := range m.columns["x"] {
		m.columns["u"] = append(m.columns["u"], float64(i*i%17))
		m.columns["v"] = append(m.columns["v"], x+2*m.columns["z"][i])
	}
	m.terms = append(m.terms, linearTerm("u"), linearTerm("v"))
	a := get[*Absorption](t)(m.frame(t).Absorbed())
	if a.Terms[2].State != Estimable || a.Terms[3].State != Collinear || !slices.Equal(a.Terms[3].With, []string{"x", "z"}) || !slices.Equal(a.Remaining, []string{"u"}) {
		t.Fatalf("%+v", a)
	}
	s := get[*solution](t)(m.frame(t).model.solve())
	if s.rank != 3 || len(s.order) != 1 || s.position("x") >= 0 {
		t.Fatal(s.rank, s.order)
	}
}

// chain has products that share one month each with the next, so that every pass
// over the effects moves little. The size of a step says nothing then.
func chain(n int) tableModel {
	m := tableModel{columns: map[string][]float64{}, labels: map[string][]string{}, terms: []estmodel.Term{linearTerm("x")}, effects: []string{"app", "month"}, se: "iid"}
	for i := range n {
		for j := range 2 {
			m.columns["x"] = append(m.columns["x"], float64((i*7919+j*31)%1009))
			m.columns["y"] = append(m.columns["y"], float64((i*104729+j*17)%997))
			m.labels["app"] = append(m.labels["app"], fmt.Sprint("a", i))
			m.labels["month"] = append(m.labels["month"], fmt.Sprint("m", i+j))
		}
	}
	m.columns["x"], m.columns["y"] = append(m.columns["x"], 5), append(m.columns["y"], 11)
	m.labels["app"], m.labels["month"] = append(m.labels["app"], "a0"), append(m.labels["month"], fmt.Sprint("m", n/2))
	return m
}

func TestSlowEffects(t *testing.T) {
	m := chain(20).frame(t).model
	c, err := newColumn(m.terms[0], true, false).within(m.effects)
	must(t, err)
	// What another pass would still remove, over all of them.
	left := slices.Clone(c.x)
	for range sweeps {
		for _, g := range m.effects {
			g.offsets(left)
		}
	}
	less(left, 1, c.x)
	if most := largest(left); most > 2*settled {
		t.Fatalf("%g is left", most)
	}
}

func TestSolveRefusesWhatItCannotSettle(t *testing.T) {
	_, err := chain(2000).frame(t).model.solve()
	refused(t, err, "not_converged", "app", "month")
	// The effects explain the outcome together, but neither does alone. What is
	// left of it is rounding, not zero.
	m, i := panel(4), -1
	_, err = m.with("y", func(float64) float64 {
		i++
		return float64(m.labels["app"][i][1]-'0') + float64(m.labels["month"][i][1]-'0')/3
	}).frame(t).model.solve()
	refused(t, err, Undetermined, "outcome")
}

func plain(se string, x, y []float64) tableModel {
	return tableModel{columns: map[string][]float64{"x": x, "y": y}, labels: map[string][]string{}, terms: []estmodel.Term{linearTerm("x")}, se: se, constant: true}
}

// The digits in which a column varies survive a large mean.
func TestVariationBesideALargeMean(t *testing.T) {
	const big, half = 1 << 53, 1 << 52
	for _, c := range []struct {
		x     []float64
		total float64
	}{
		{[]float64{big - 1, big, big - 1, big}, 1},
		{[]float64{half, half, half + 1}, 2. / 3},
		{[]float64{0, 0, 1}, 2. / 3},
	} {
		f := plain("iid", c.x, []float64{1, 2, 4, 3}[:len(c.x)]).frame(t)
		if a := get[*Absorption](t)(f.Absorbed()); a.Terms[0].State != Estimable {
			t.Fatal(c.x, a.Terms)
		}
		if p := get[*Decomposition](t)(f.Variation("x")).Parts[0]; math.Abs(p.Total-c.total) > 1e-15 || *p.Share != 1 {
			t.Fatal(c.x, text(p))
		}
	}
	// Halves are stored as exactly as whole numbers are.
	m := plain("iid", nil, []float64{1, 2, 4, 3})
	m.effects, m.labels["app"], m.constant = []string{"app"}, []string{"A", "A", "B", "B"}, false
	for _, shift := range []float64{0, .5} {
		m.columns["x"] = []float64{1<<50 + shift, 1<<50 + 2 + shift, 1<<50 + shift, 1<<50 + 2 + shift}
		f := m.frame(t)
		a, p := get[*Absorption](t)(f.Absorbed()), get[*Decomposition](t)(f.Variation("x")).Parts[0]
		if a.Terms[0].State != Estimable || p.Effects[0].Within == nil || *p.Effects[0].Within != 4 || *p.Effects[0].Between != 0 || *p.Effects[0].Varying != 2 {
			t.Fatal(shift, a.Terms, text(p))
		}
	}
	// A shift of whole numbers changes no state.
	for shift := range 53 {
		m := panel(2).with("x", func(v float64) float64 { return v + float64(int64(1)<<shift) })
		if a := get[*Absorption](t)(m.frame(t).Absorbed()); !slices.Equal(a.Remaining, []string{"x", "z"}) {
			t.Fatal(shift, a.Terms)
		}
	}
}

// What cannot be told from rounding has no number, in either of the two answers.
func TestVariationThatIsUndetermined(t *testing.T) {
	m := plain("iid", nil, []float64{1, 2, 4, 3})
	m.effects, m.labels["app"], m.constant = []string{"app"}, []string{"A", "A", "B", "B"}, false
	for far, want := range map[float64]string{1 << 40: Undetermined, 1 << 10: Estimable} {
		m.columns["x"] = []float64{0, 1, far, far + 1}
		f := m.frame(t)
		a, d := get[*Absorption](t)(f.Absorbed()), get[*Decomposition](t)(f.Variation("x"))
		p := d.Parts[0]
		s := p.Effects[0]
		known := want == Estimable
		if a.Terms[0].State != want || (p.Reason == "") != known || (p.Within != nil) != known || (p.Remaining != nil) != known || (p.Share != nil) != known ||
			(s.Within != nil) != known || (s.Between != nil) != known || (s.Varying != nil) != known {
			t.Fatal(far, a.Terms, text(d))
		}
		if known && (*p.Remaining != 1 || *s.Varying != 2) || !known && !strings.Contains(d.Note, "不能说明") {
			t.Fatal(text(d))
		}
	}
}

// Between is made of the means of the groups. The total less the part within has
// lost it here.
func TestVariationBetween(t *testing.T) {
	m := plain("iid", []float64{-1000000000, 1000000000, -999999998, 1000000002}, []float64{1, 2, 4, 3})
	m.effects, m.labels["app"], m.constant = []string{"app"}, []string{"A", "A", "B", "B"}, false
	if b := get[*Decomposition](t)(m.frame(t).Variation("x")).Parts[0].Effects[0].Between; b == nil || math.Abs(*b-4) > 1e-5 {
		t.Fatal(b)
	}
}

// Two effects can absorb a column together. That is said when it holds exactly,
// and nothing is said when only rounding speaks for it.
func TestAbsorbedTogether(t *testing.T) {
	m := panel(4)
	for by, want := range map[float64]string{1: Absorbed, 4: Absorbed, 3: Undetermined} {
		i := -1
		f := m.with("x", func(float64) float64 {
			i++
			return float64(m.labels["app"][i][1]-'0') + float64(m.labels["month"][i][1]-'0')/by
		}).frame(t)
		a := get[*Absorption](t)(f.Absorbed())
		if a.Terms[0].State != want || len(a.Terms[0].By) != 0 {
			t.Fatal(by, a.Terms)
		}
	}
	// A difference too small to see beside the rest does not make two terms one.
	m = plain("iid", []float64{0, 1 << 52, 1, 1 << 51}, []float64{1, 2, 4, 3})
	m.columns["z"], m.terms = []float64{0, 1 << 52, 0, 1 << 51}, append(m.terms, linearTerm("z"))
	if a := get[*Absorption](t)(m.frame(t).Absorbed()); a.Terms[0].State != Undetermined || a.Terms[1].State != Undetermined {
		t.Fatal(a.Terms)
	}
	// The last digit of one value is no variation to rely on, and no proof of none.
	m = panel(4).with("x", func(float64) float64 { return .3 })
	m.columns["x"][3] = math.Nextafter(.3, 1)
	if a := get[*Absorption](t)(m.frame(t).Absorbed()); a.Terms[0].State != Undetermined {
		t.Fatal(a.Terms)
	}
}

// An outcome without variation has an effect of zero. That is an estimate, while
// a term without variation has none.
func TestConstantOutcome(t *testing.T) {
	v := plain("iid", []float64{1, 2, 3, 4}, []float64{5, 5, 5, 6}).verify(t)
	r := get[*Fit](t)(Refit(v, []string{"k000003"}))
	if r.State != "estimated" || *r.Estimate != 0 || r.SE != nil || r.NoSE != "outcome_constant" {
		t.Fatal(text(r))
	}
	v = plain("iid", []float64{1, 1, 1, 2}, []float64{5, 7, 5, 6}).verify(t)
	if r = get[*Fit](t)(Refit(v, []string{"k000003"})); r.State != "not_estimable" || r.Estimate != nil {
		t.Fatal(text(r))
	}
	m := panel(4).with("y", func(float64) float64 { return 0.1 })
	if s := get[*solution](t)(m.frame(t).model.solve()); s.estimate[0] != 0 || s.estimate[1] != 0 {
		t.Fatal(s.estimate)
	}
}

// A standard error is given with all its digits or not at all.
func TestStandardErrorsInExtremeUnits(t *testing.T) {
	x, y := []float64{1, 2, 3}, []float64{1, 2, 4}
	for _, unit := range []float64{1, 1e200, 1e-200} {
		s := get[*solution](t)(plain("iid", scaled(x, unit), y).frame(t).model.solve())
		if s.noSE != "" || math.Abs(s.deviation(s.vcov, 0)*unit/0.2886751345948129-1) > 1e-14 {
			t.Fatal(unit, s.noSE)
		}
	}
	_, err := plain("iid", scaled(x, 1e200), scaled(y, 1e-200)).frame(t).model.solve()
	refused(t, err, outOfRange, "x")
	// Nothing is left of the outcome but rounding.
	s := get[*solution](t)(plain("iid", []float64{1, 2, 3, 4}, []float64{.1, .2, .3, .4}).frame(t).model.solve())
	if s.noSE != "residuals_undetermined" || s.vcov != nil {
		t.Fatal(s.noSE, s.vcov)
	}
}

func TestStandardErrors(t *testing.T) {
	// y on a constant and x, small enough to do by hand: slope 3/2, residuals
	// 1/6 -1/3 1/6.
	m := tableModel{columns: map[string][]float64{"x": {1, 2, 3}, "y": {1, 2, 4}}, labels: map[string][]string{"app": {"a", "b", "b"}},
		terms: []estmodel.Term{linearTerm("x")}, constant: true}
	for se, want := range map[string]float64{"iid": 1. / 12, "hc1": 3 * (2. / 36) / 4, "cluster": 2 * (2. / 36) / 4} {
		m.se = se
		if m.cluster = ""; se == "cluster" {
			m.cluster = "app"
		}
		v := m.verify(t)
		near(t, se, *v.Estimate, 1.5)
		near(t, se, *v.SE**v.SE, want)
		if df := map[string]int{"iid": 1, "hc1": 1, "cluster": 1}[se]; v.DF != df {
			t.Fatal(se, v.DF)
		}
	}
	m.se, m.cluster, m.labels["app"] = "cluster", "app", []string{"a", "a", "a"}
	_, err := m.frame(t).Verify()
	refused(t, err, "insufficient_clusters")
	// Through the origin the model is another one: slope 17/14.
	m.se, m.cluster, m.constant = "iid", "", false
	near(t, "origin", *m.verify(t).Estimate, 17./14)
}

// Two parts that share neither products nor months lose one more level.
func TestConnectedEffects(t *testing.T) {
	a := groupBy("app", []string{"a", "a", "b", "b", "c", "c"})
	b := groupBy("month", []string{"1", "2", "2", "1", "3", "4"})
	list, used := regression{effects: []grouping{a, b}}.levels()
	if used != 5 || list[1].Redundant != 2 {
		t.Fatal(list, used)
	}
}

func TestDeletionAgreesOnHardColumns(t *testing.T) {
	for name, m := range map[string]tableModel{
		"plain":            panel(5),
		"large mean":       panel(5).with("x", func(v float64) float64 { return v + 1<<40 }),
		"scales":           panel(5).with("x", func(v float64) float64 { return v * 1e-60 }).with("y", func(v float64) float64 { return v * 1e60 }),
		"nearly collinear": almost(panel(5), 0x1p-8),
	} {
		v := m.verify(t)
		for _, unit := range []string{"a0", "a2", "a5"} {
			a := get[*Influence](t)(v.Influence(unit, DeleteRefit, nil))
			b := get[*Influence](t)(v.Influence(unit, DFBeta, nil))
			if !(math.Abs(*a.Change-*b.Change) <= 1e-8*math.Abs(*a.Change)) || *a.Change == 0 {
				t.Fatal(name, unit, *a.Change, *b.Change)
			}
		}
	}
	// Nearer still the formula has not enough digits to be called exact.
	v := almost(panel(5), 0x1p-14).verify(t)
	a, b := get[*Influence](t)(v.Influence("a2", DeleteRefit, nil)), get[*Influence](t)(v.Influence("a2", DFBeta, nil))
	if a.Change == nil || b.Change != nil || b.Reason == "" || *b.EstimateAfter != *a.EstimateAfter {
		t.Fatal(text(a), text(b))
	}
}

// The order of the rows, and running it again, leave every digit as it was.
func TestResultsAreTheSameToTheLastDigit(t *testing.T) {
	all := func() string {
		out := []any{}
		for _, model := range []string{"base", "square"} {
			f := frame(t, model)
			v := get[*Verification](t)(f.Verify())
			out = append(out, f, v, get[*Absorption](t)(f.Absorbed()), get[*Decomposition](t)(f.Variation("xw")), get[*Influence](t)(v.Influence("a3", DFBeta, nil)),
				get[*Prediction](t)(v.Conditional(Question{X: "x", By: "w", Compare: []string{"0", "1"}})), get[*Path](t)(path(t, model)))
		}
		return string(get[[]byte](t)(json.Marshal(out)))
	}
	if all() != all() {
		t.Fatal("two results differ")
	}
	turned := frame(t, "base", edit{name: "turned", files: map[string]func(string) string{"estimate.py": func(s string) string {
		return strings.Replace(s, `    table("frame",frame)`, `    table("frame",frame[::-1])`, 1)
	}}})
	if v := get[*Verification](t)(turned.Verify()); *v.Estimate != *verified(t, "base").Estimate || *v.SE != *verified(t, "base").SE {
		t.Fatal(*v.Estimate)
	}
}

func TestCritical(t *testing.T) {
	for df, want := range map[int]float64{1: 12.706204736174698, 2: 4.302652729749464, 7: 2.3646242515927844, 30: 2.0422724563012373, 100000: 1.9599877} {
		if got := critical(df, .95); math.Abs(got-want) > 1e-7*want {
			t.Fatal(df, got)
		}
	}
}

func exact(s string) *big.Rat { x, _ := rational(s); return x }

// orders gives a model with its terms in every order.
func (m tableModel) orders() []tableModel {
	if len(m.terms) == 0 {
		return []tableModel{m}
	}
	out := []tableModel{}
	for i, first := range m.terms {
		rest := m
		rest.terms = without(m.terms, i)
		for _, o := range rest.orders() {
			o.terms = append([]estmodel.Term{first}, o.terms...)
			out = append(out, o)
		}
	}
	return out
}

// A direction that is too small to use can still be the one that determines a
// term. Only when it is known to add nothing do the others count as the rest.
func TestDirectionsThatWereLeftOut(t *testing.T) {
	model := func(by, plus float64) tableModel {
		m := plain("iid", []float64{1, 1, -1, -1}, []float64{1, 2, 4, 3})
		m.columns["w"], m.columns["z"] = []float64{1, -1, 1, -1}, []float64{}
		for i, x := range m.columns["x"] {
			m.columns["z"] = append(m.columns["z"], by*x+plus*m.columns["w"][i])
		}
		m.terms = append(m.terms, linearTerm("w"), linearTerm("z"))
		return m
	}
	for _, m := range model(1<<40, 1).orders() {
		f := m.frame(t)
		a := get[*Absorption](t)(f.Absorbed())
		p := get[*Decomposition](t)(f.Variation("w")).Parts[0]
		if slices.Contains(a.Remaining, "w") || p.Remaining != nil && *p.Remaining > 0 || p.Share != nil && *p.Share > 0 {
			t.Fatal(f.settings.Terms, text(a), text(p))
		}
		if _, err := f.model.solve(); err == nil {
			t.Fatal("solved", f.settings.Terms)
		}
	}
	for _, m := range model(1<<40, 0).orders() {
		f := m.frame(t)
		a := get[*Absorption](t)(f.Absorbed())
		p := get[*Decomposition](t)(f.Variation("w")).Parts[0]
		if !slices.Equal(a.Remaining, []string{"w"}) || p.Remaining == nil || *p.Remaining != 4 {
			t.Fatal(f.settings.Terms, text(a), text(p))
		}
	}
}

// without a design a model has only its fit to say whether it has an intercept.
func (f *Frame) undesigned(t *testing.T) *Frame {
	t.Helper()
	g := &Frame{Study: f.Study, Run: f.Run, RunSHA256: f.RunSHA256, Term: f.Term, N: f.N, settings: f.settings, text: f.text, values: map[string][]float64{},
		products: f.products, fit: f.fit, report: f.report, extracted: f.extracted}
	g.model.keys = f.model.keys
	must(t, g.build(nil))
	return g
}

// Every answer about a frame is about the same model, with an intercept or not.
func TestOneInterceptForAll(t *testing.T) {
	m := plain("iid", []float64{1, 1, 1, 1}, []float64{1, 2, 3, 4})
	m.constant = false
	f := m.frame(t).reported(t)
	missing := &estmodel.Declared{State: estmodel.NotEstimable, Reason: Absorbed}
	g := f.undesigned(t)
	v := get[*Verification](t)(g.Verify())
	a, d := get[*Absorption](t)(g.Absorbed()), get[*Decomposition](t)(g.Variation("x"))
	if v.State != TargetOnly || *v.Estimate != 2.5 || !slices.Equal(a.Remaining, []string{"x"}) || d.Parts[0].Total != 4 || *d.Parts[0].Remaining != 4 {
		t.Fatal(text(v), text(a), text(d))
	}
	if n := g.explainMissing(missing, ""); n.Cause == Structural {
		t.Fatal(n)
	}
	// Nothing says it, and it matters.
	f.fit = nil
	g = f.undesigned(t)
	_, err := g.Verify()
	refused(t, err, Undetermined, "intercept")
	_, err = g.Absorbed()
	refused(t, err, Undetermined, "intercept")
	_, err = g.Variation("x")
	refused(t, err, Undetermined, "intercept")
	if n := g.explainMissing(missing, ""); n.Cause == Structural || n.Found != "" {
		t.Fatal(n)
	}
	// Nothing says it, but both models give the same.
	g = plain("iid", []float64{1, 2, 4, 8}, []float64{1, 2, 4, 3}).frame(t).undesigned(t)
	if a = get[*Absorption](t)(g.Absorbed()); !slices.Equal(a.Remaining, []string{"x"}) {
		t.Fatal(text(a))
	}
	// Without variation it is absorbed only if there is an intercept.
	m.constant = true
	g = m.frame(t)
	if n := g.explainMissing(missing, ""); n.Cause != Structural {
		t.Fatal(n)
	}
}

// A coefficient that is smaller than its own error has no sign.
func TestSignsInsideTheError(t *testing.T) {
	m := plain("iid", []float64{5, 0, 1, -6}, []float64{-1000000000000000, -2000000000000000, 4999999999999999, 0})
	try := func(m tableModel, estimate, se string) (*Verification, error) {
		f := m.frame(t)
		f.report.Inference = estmodel.Statistics{Inference: f.settings.Inference, DF: "2", Level: ".95", Estimate: json.Number(estimate), SE: json.Number(se)}
		f.extracted = [2]string{estimate, se}
		return f.Verify()
	}
	_, err := try(m, "0", "483602075824675.75")
	refused(t, err, "sign_undetermined", "x")
	s := get[*solution](t)(m.frame(t).model.solve())
	if want := -1. / 62; math.Abs(s.estimate[0]-want) > s.wrong[0] {
		t.Fatal(s.estimate, s.wrong)
	}
	// Zero itself is a result when it is exact.
	v := get[*Verification](t)(try(plain("iid", []float64{-1, 0, 1, 0}, []float64{1, 5, 1, 3}), "0", shortest(math.Sqrt(5.5/2))))
	if *v.Estimate != 0 {
		t.Fatal(*v.Estimate)
	}
	// A unit left out can take the sign away as well.
	m.columns["x"], m.columns["y"] = append(m.columns["x"], 100), append(m.columns["y"], 1e18)
	v = m.verify(t)
	if r := get[*Fit](t)(Refit(v, []string{"k000004"})); r.State != Undetermined || r.Estimate != nil || r.SE != nil {
		t.Fatal(text(r))
	}
}
