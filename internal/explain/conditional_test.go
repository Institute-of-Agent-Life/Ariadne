package explain

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

// histograms are the groups of the example: how often each x occurs.
func histograms(t *testing.T) map[string][]map[string]int {
	var story struct{ Support map[string][]map[string]int }
	must(t, json.Unmarshal(get[[]byte](t)(os.ReadFile(examples+"story.json")), &story))
	return story.Support
}

// moderated is a verified model of y on x, x times w and x times a third factor
// in which the two groups of w have these values of x.
func moderated(t *testing.T, groups []map[string]int, more ...estmodel.Term) *Verification {
	t.Helper()
	return moderatedModel(groups, more...).verify(t)
}

func moderatedModel(groups []map[string]int, more ...estmodel.Term) tableModel {
	m := tableModel{columns: map[string][]float64{}, labels: map[string][]string{}, effects: []string{"app"}, se: "hc1"}
	m.terms = append([]estmodel.Term{linearTerm("x"), {Name: "xw", Factors: []estmodel.Factor{{Column: "x", Power: 1}, {Column: "w", Power: 1}}}}, more...)
	for w, g := range groups {
		n := 0
		for _, k := range slices.Sorted(maps.Keys(g)) {
			x, _ := strconv.ParseFloat(k, 64)
			for range g[k] {
				m.columns["x"] = append(m.columns["x"], x)
				m.columns["w"] = append(m.columns["w"], float64(w))
				m.columns["c"] = append(m.columns["c"], float64(n*n%7))
				m.columns["y"] = append(m.columns["y"], x*(1+float64(w))+float64(n*n*n%11))
				m.labels["app"] = append(m.labels["app"], fmt.Sprint("g", w))
				n++
			}
		}
	}
	return m
}

func TestSupportExamples(t *testing.T) {
	want := oracle(t).Support
	for name, groups := range histograms(t) {
		t.Run(name, func(t *testing.T) {
			w := want[name]
			v := moderated(t, groups)
			p := get[*Prediction](t)(v.Conditional(Question{X: "x", By: "w", Compare: []string{"0", "1"}}))
			if p.CommonSupport != w.Common || !slices.Equal(p.References, w.References) || p.Question.MinNear != 5 {
				t.Fatalf("%+v", p)
			}
			near, gaps, both := [][]int{}, []float64{}, true
			for i, r := range p.Reference {
				if r.OK != w.Supported[i] {
					t.Fatalf("%+v", p.Reference)
				}
				both = both && r.OK
			}
			if (p.State == "ok") != both || (p.State == "reference_unsupported") == both || (p.Message == "") != (both && w.Common) {
				t.Fatal(p.State, p.Message)
			}
			for _, x := range p.Positions {
				counts := []int{}
				for _, g := range x.Groups {
					counts = append(counts, g.Near)
					// Nothing outside of what the group has, or where it is thin.
					if !g.OK && (g.Effect != nil || g.Prediction != nil || len(g.Missing) == 0) || g.Prediction != nil && !both {
						t.Fatalf("%+v", g)
					}
					if g.OK && g.Effect == nil {
						t.Fatalf("%+v", g)
					}
				}
				near = append(near, counts)
				if x.Gaps[0].Linear != nil {
					gaps = append(gaps, x.X)
				} else if len(x.Gaps[0].Missing) == 0 {
					t.Fatalf("%+v", x.Gaps)
				}
			}
			if !slices.EqualFunc(near, w.Near, slices.Equal[[]int]) || !slices.Equal(gaps, w.Gaps) {
				t.Fatal(near, gaps)
			}
		})
	}
}

// A reference that the researcher picks from the list makes the gap possible.
func TestReferenceIsChosenNotReplaced(t *testing.T) {
	v := moderated(t, histograms(t)["reference"])
	q := Question{X: "x", By: "w", Compare: []string{"0", "1"}}
	p := get[*Prediction](t)(v.Conditional(q))
	if p.State != "reference_unsupported" || p.X0 != 0 || !strings.Contains(p.Message, "参考点") {
		t.Fatalf("%+v", p)
	}
	q.X0 = shortest(p.References[0])
	if p = get[*Prediction](t)(v.Conditional(q)); p.State != "ok" || p.X0 != 10 {
		t.Fatalf("%+v", p)
	}
	last := p.Positions[len(p.Positions)-1]
	if g := last.Gaps[0].Linear; g == nil || g.Estimate != 0 || !slices.Equal(g.C, []float64{0, 0}) {
		t.Fatalf("%+v", last)
	}
	// Inside the range of both groups, but in the hole of one.
	v = moderated(t, histograms(t)["hole"])
	p = get[*Prediction](t)(v.Conditional(Question{X: "x", By: "w", Compare: []string{"0", "1"}, At: []string{"5"}, X0: "5"}))
	g := p.Positions[0]
	if g.Groups[0].Near != 0 || g.Groups[0].Extrapolated || g.Groups[0].Effect != nil || g.Gaps[0].Linear != nil || !strings.Contains(g.Groups[0].Missing[0], "附近的样本不足") {
		t.Fatalf("%+v", g)
	}
	// Outside of the range of one group.
	v = moderated(t, histograms(t)["separate"])
	p = get[*Prediction](t)(v.Conditional(Question{X: "x", By: "w", Compare: []string{"0", "1"}, At: []string{"0"}}))
	if g = p.Positions[0]; !g.Groups[1].Extrapolated || !strings.Contains(g.Groups[1].Missing[0], "范围之外") || !strings.Contains(p.Message, "没有共同支持") {
		t.Fatalf("%+v %s", g, p.Message)
	}
}

func TestSupportNeedsBothCountAndRange(t *testing.T) {
	// Five of the first group are within the window of 50, but it ends at 49.
	s := newSpread([]spreadGroup{{"a", rats("0", 30, "49", 10)}, {"b", rats("50", 10, "100", 30)}}, 5)
	at := s.at(exact("50"))
	if at[0].Near != 10 || !at[0].Extrapolated || at[0].OK || !at[1].OK {
		t.Fatalf("%+v", at)
	}
	// A window of zero counts only the same value, and the edge counts.
	s = newSpread([]spreadGroup{{"a", rats("0.1", 5, "0.3", 4)}}, 5)
	if x := s.at(exact("0.1")); s.window.Sign() < 0 || !x[0].OK {
		t.Fatalf("%+v", x)
	}
	s = newSpread([]spreadGroup{{"a", rats("0", 1, "10", 40, "11", 1)}}, 5)
	if s.window.Sign() != 0 || s.at(exact("10.5"))[0].Near != 0 || s.at(exact("11"))[0].OK {
		t.Fatal(s.window)
	}
}

func TestConditionalQuestionsThatAreRefused(t *testing.T) {
	groups := []map[string]int{{"0": 10, "1": 10, "2": 10}, {"0": 10, "1": 10, "2": 10}}
	xc := estmodel.Term{Name: "xc", Factors: []estmodel.Factor{{Column: "x", Power: 1}, {Column: "c", Power: 1}}}
	v := moderated(t, groups, xc)
	good := Question{X: "x", By: "w", Compare: []string{"0", "1"}, Values: map[string]string{"c": "2"}}
	p := get[*Prediction](t)(v.Conditional(good))
	if c := p.Positions[0].Groups[1].Effect.C; !slices.Equal(c, []float64{1, 1, 2}) {
		t.Fatal(c)
	}
	for name, c := range map[string]struct {
		code, field string
		change      func(*Question)
	}{
		"other factor":  {"needs_value", "c", func(q *Question) { q.Values = nil }},
		"value outside": {"value_unsupported", "c", func(q *Question) { q.Values = map[string]string{"c": "99"} }},
		"no term":       {"no_interaction", "y", func(q *Question) { q.X = "y" }},
		"not by":        {"no_interaction", "y", func(q *Question) { q.By = "y" }},
		"itself":        {"no_interaction", "x", func(q *Question) { q.By = "x" }},
		"no group":      {"invalid_question", "compare", func(q *Question) { q.Compare = nil }},
		"group twice":   {"invalid_question", "compare", func(q *Question) { q.Compare = []string{"1", "1.0"} }},
		"empty group":   {"unknown_group", "3", func(q *Question) { q.Compare = []string{"0", "3"} }},
		"not a number":  {"invalid_number", "x0", func(q *Question) { q.X0 = "NaN" }},
		"no position":   {"invalid_number", "at", func(q *Question) { q.At = []string{""} }},
		"negative near": {"invalid_question", "min_near", func(q *Question) { q.MinNear = -1 }},
	} {
		q := good
		c.change(&q)
		_, err := v.Conditional(q)
		if e, ok := err.(*Error); !ok || e.Code != c.code {
			t.Fatal(name, err)
		}
		refused(t, err, c.code, c.field)
	}
	// A term with x that has no coefficient of its own leaves no answer.
	twin := estmodel.Term{Name: "x_again", Factors: []estmodel.Factor{{Column: "x", Power: 1}}}
	m := moderated(t, groups).frame
	d := *m.design
	d.Terms = append(slices.Clone(d.Terms), twin)
	f := &Frame{Study: m.Study, Run: "run", RunSHA256: "sha", Term: "xw", N: m.N, settings: m.settings, text: m.text, values: map[string][]float64{}, products: m.products}
	f.settings.Terms = append(slices.Clone(f.settings.Terms), "x_again")
	f.text["x_again"] = f.text["x"]
	f.model.keys = m.model.keys
	must(t, f.build(&d))
	w := get[*Verification](t)(f.reported(t).Verify())
	if w.State != Verified || !slices.Equal(w.WithoutEstimate, []string{"x", "x_again"}) {
		t.Fatalf("%+v", w)
	}
	_, err := w.Conditional(Question{X: "x", By: "w", Compare: []string{"0", "1"}})
	refused(t, err, "not_estimable", "x", "x_again")
}

func TestOneValueHasNoSlope(t *testing.T) {
	v := moderated(t, []map[string]int{{"0": 10, "1": 10, "2": 10}, {"0": 10, "1": 10, "2": 10}, {"1": 10}})
	p := get[*Prediction](t)(v.Conditional(Question{X: "x", By: "w", Compare: []string{"0", "2"}, At: []string{"1"}}))
	g := p.Positions[0].Groups[1]
	if !g.OK || g.Effect != nil || len(g.Missing) == 0 {
		t.Fatalf("%+v", g)
	}
}

func rats(list ...any) []*big.Rat {
	out := []*big.Rat{}
	for i := 0; i < len(list); i += 2 {
		for range list[i+1].(int) {
			out = append(out, exact(list[i].(string)))
		}
	}
	return out
}

// The rows of the design are exact, also where two positions differ only beyond
// the digits of a float64.
func TestPositionsKeepTheirDigits(t *testing.T) {
	far := map[string]int{"0": 10, "10000000000000000": 10, "20000000000000000": 10}
	i := 0
	v := moderatedModel([]map[string]int{far, far}).with("y", func(float64) float64 { i++; return float64(i * i % 11) }).verify(t)
	p := get[*Prediction](t)(v.Conditional(Question{X: "x", By: "w", Compare: []string{"0", "1"}, X0: "10000000000000000", At: []string{"10000000000000001"}}))
	g := p.Positions[0]
	if !slices.Equal(g.Groups[0].Prediction.C, []float64{1, 0}) || !slices.Equal(g.Groups[1].Prediction.C, []float64{1, 1}) || !slices.Equal(g.Gaps[0].Linear.C, []float64{0, -1}) {
		t.Fatal(text(g))
	}
	near(t, "gap", g.Gaps[0].Estimate, -v.fit.estimate[1])
}

func TestHeldValuesAreComparedExactly(t *testing.T) {
	groups := []map[string]int{{"0": 10, "1": 10, "2": 10}, {"0": 10, "1": 10, "2": 10}}
	v := moderated(t, groups, estmodel.Term{Name: "xc", Factors: []estmodel.Factor{{Column: "x", Power: 1}, {Column: "c", Power: 1}}})
	most := shortest(slices.Max(v.frame.values["c"]))
	ask := func(c string) error {
		_, err := v.Conditional(Question{X: "x", By: "w", Compare: []string{"0", "1"}, Values: map[string]string{"c": c}})
		return err
	}
	must(t, ask(most+".0000000000000000000"))
	refused(t, ask(most+".0000000000000000001"), "value_unsupported", "c")
	refused(t, ask("-0.0000000000000000001"), "value_unsupported", "c")
}

// A position that is compared is one that the groups support in common.
func TestCommonSupportAgreesWithTheGaps(t *testing.T) {
	v := moderated(t, []map[string]int{{"0": 96, "40": 5, "60": 5}, {"40": 5, "60": 5, "100": 184}})
	q := Question{X: "x", By: "w", Compare: []string{"0", "1"}, X0: "40", At: []string{"60"}}
	p := get[*Prediction](t)(v.Conditional(q))
	if p.Positions[0].Gaps[0].Linear == nil || !p.CommonSupport || p.Message != "" || !slices.Equal(p.References, []float64{40, 60}) {
		t.Fatal(text(p))
	}
	q.X0, q.At = "", nil
	if p = get[*Prediction](t)(v.Conditional(q)); p.CommonSupport || p.State != "reference_unsupported" {
		t.Fatal(text(p))
	}
}

// A term without x cancels out. It needs no value, and is not read at all.
func TestTermsWithoutTheVariable(t *testing.T) {
	v := verified(t, "rank_drop")
	p := get[*Prediction](t)(v.Conditional(Question{X: "x", By: "w", Compare: []string{"0", "1"}, At: []string{"4"}, X0: "5", MinNear: 2}))
	g := p.Positions[0].Groups[1]
	if !slices.Equal(p.Terms, []string{"x", "xw", "rare"}) || !slices.Equal(g.Effect.C, []float64{1, 1, 0}) || !slices.Equal(g.Prediction.C, []float64{-1, -1, 0}) {
		t.Fatal(text(p))
	}
	near(t, "effect", g.Effect.Estimate, 3.854378009443224)
	near(t, "prediction", g.Prediction.Estimate, -3.854378009443224)
}
