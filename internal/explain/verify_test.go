package explain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// changed alters the fit file of a right model.
func changed(t *testing.T, m tableModel, change func(map[string]any)) *Frame {
	t.Helper()
	f := m.frame(t).reported(t)
	var w map[string]any
	must(t, json.Unmarshal(f.fit, &w))
	change(w)
	f.fit = get[[]byte](t)(json.Marshal(w))
	return f
}

func item(x any, i int) map[string]any { return x.([]any)[i].(map[string]any) }
func times(x map[string]any, key string, by float64) {
	x[key] = x[key].(float64) * by
}

// Every part of the fit file is compared, also what is not about the target.
func TestEveryPartOfTheFitIsCompared(t *testing.T) {
	m := panel(6)
	for name, c := range map[string]struct {
		what   string
		change func(map[string]any)
	}{
		"target estimate": {"estimate", func(w map[string]any) { times(item(w["terms"], 0), "estimate", 1+2e-6) }},
		"target se":       {"se", func(w map[string]any) { times(item(w["terms"], 0), "se", 1+2e-6) }},
		"other estimate":  {"estimate.z", func(w map[string]any) { times(item(w["terms"], 1), "estimate", 1+2e-6) }},
		"other se":        {"se.z", func(w map[string]any) { times(item(w["terms"], 1), "se", 1+2e-6) }},
		"variance": {"vcov.x.x", func(w map[string]any) {
			row := w["vcov"].([]any)[0].([]any)
			row[0] = row[0].(float64) * (1 + 2e-4)
		}},
		"diagonal": {"vcov.x.se", func(w map[string]any) {
			row := w["vcov"].([]any)[0].([]any)
			row[0] = row[0].(float64) * (1 + 1e-5)
		}},
		"covariance": {"vcov.x.z", func(w map[string]any) {
			row := w["vcov"].([]any)[0].([]any)
			row[1] = row[1].(float64) * (1 + 2e-4)
		}},
		"n":          {"n", func(w map[string]any) { w["n"] = 28 }},
		"k":          {"k", func(w map[string]any) { w["k"] = 3 }},
		"rank":       {"rank", func(w map[string]any) { w["rank"] = 1 }},
		"df":         {"df", func(w map[string]any) { w["df"] = 6 }},
		"absorbed":   {"absorbed", func(w map[string]any) { w["absorbed"] = []string{"u"} }},
		"intercept":  {"intercept", func(w map[string]any) { w["intercept"] = true }},
		"levels":     {"fixed_effects", func(w map[string]any) { item(w["fixed_effects"], 1)["redundant"] = 0 }},
		"factors":    {"factors.z", func(w map[string]any) { item(item(w["terms"], 1)["factors"], 0)["column"] = "x" }},
		"power":      {"factors.z", func(w map[string]any) { item(item(w["terms"], 1)["factors"], 0)["power"] = 2 }},
		"kind":       {"kind.z", func(w map[string]any) { item(w["terms"], 1)["kind"] = "square" }},
		"correction": {"correction", func(w map[string]any) { w["correction"] = "none" }},
		"one name for two": {"terms", func(w map[string]any) {
			one := item(w["terms"], 0)
			one["name"] = "x z"
			w["terms"], w["vcov_order"], w["vcov"] = []any{one}, []string{"x z"}, [][]float64{{77}}
		}},
		"other order": {"terms", func(w map[string]any) {
			terms, rows := w["terms"].([]any), w["vcov"].([]any)
			slices.Reverse(terms)
			slices.Reverse(rows)
			for _, r := range rows {
				slices.Reverse(r.([]any))
			}
			w["vcov_order"] = []string{"z", "x"}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			v := get[*Verification](t)(changed(t, m, c.change).Verify())
			if v.State != NotReproduced || v.Estimate != nil || v.SE != nil || v.usable() || !slices.ContainsFunc(v.Diffs, func(d Diff) bool { return d.What == c.what }) {
				t.Fatalf("%+v", v)
			}
		})
	}
	v := get[*Verification](t)(changed(t, m, func(w map[string]any) { times(item(w["terms"], 0), "estimate", 1+5e-7) }).Verify())
	if v.State != Verified {
		t.Fatalf("a difference inside the tolerance is refused: %+v", v.Diffs)
	}
}

func TestIncompleteFitIsRefused(t *testing.T) {
	m := panel(6)
	for _, name := range []string{"schema", "intercept", "vcov", "vcov_order", "fixed_effects", "n", "k", "rank", "df", "absorbed", "correction", "terms"} {
		_, err := changed(t, m, func(w map[string]any) { delete(w, name) }).Verify()
		refused(t, err, "fit_invalid", fitFile)
	}
	for name, change := range map[string]func(map[string]any){
		"order":    func(w map[string]any) { w["vcov_order"] = []string{"z", "x"} },
		"unknown":  func(w map[string]any) { w["vcov_order"] = []string{"x", "q"} },
		"twice":    func(w map[string]any) { item(w["terms"], 1)["name"] = "x"; w["vcov_order"] = []string{"x", "x"} },
		"no se":    func(w map[string]any) { delete(item(w["terms"], 0), "se") },
		"null":     func(w map[string]any) { item(w["terms"], 0)["estimate"] = nil },
		"no name":  func(w map[string]any) { delete(item(w["terms"], 0), "name") },
		"no kind":  func(w map[string]any) { delete(item(w["terms"], 0), "kind") },
		"factors":  func(w map[string]any) { delete(item(w["terms"], 0), "factors") },
		"column":   func(w map[string]any) { delete(item(item(w["terms"], 0)["factors"], 0), "column") },
		"power":    func(w map[string]any) { delete(item(item(w["terms"], 0)["factors"], 0), "power") },
		"effect":   func(w map[string]any) { delete(item(w["fixed_effects"], 0), "name") },
		"levels":   func(w map[string]any) { delete(item(w["fixed_effects"], 0), "levels") },
		"not said": func(w map[string]any) { delete(item(w["fixed_effects"], 0), "redundant") },
		"a text":   func(w map[string]any) { item(w["terms"], 0)["se"] = fmt.Sprint(item(w["terms"], 0)["se"]) },
		"row":      func(w map[string]any) { w["vcov"].([]any)[0] = []float64{1} },
		"null row": func(w map[string]any) { w["vcov"].([]any)[0] = []any{nil, 1} },
	} {
		_, err := changed(t, m, change).Verify()
		if e, ok := err.(*Error); !ok || e.Code != "fit_invalid" {
			t.Fatal(name, err)
		}
	}
	f := m.frame(t).reported(t)
	for _, raw := range []string{"", "[]", strings.Replace(string(f.fit), `"df":5`, `"df":5,"df":5`, 1), strings.Replace(string(f.fit), `"df":5`, `"df":5,"DF":5`, 1), string(f.fit) + "{}"} {
		f.fit = []byte(raw)
		_, err := f.Verify()
		refused(t, err, "fit_invalid")
	}
}

// Each account can be the wrong one, and the pairs say which.
func TestWhoDisagrees(t *testing.T) {
	m := panel(7)
	for who, change := range map[string]func(*Frame, float64){
		"report": func(f *Frame, x float64) { f.report.Inference.Estimate = json.Number(shortest(x)) },
		"extract": func(f *Frame, x float64) {
			f.extracted[0] = shortest(x)
		},
	} {
		f := m.frame(t).reported(t)
		x, _ := number(f.extracted[0])
		change(f, x*(1+3e-6))
		v := get[*Verification](t)(f.Verify())
		if len(v.Diffs) != 3 || slices.ContainsFunc(v.Diffs, func(d Diff) bool {
			return !slices.Contains(d.Between[:], who) || d.What != "estimate" || math.Abs(*d.Relative-3e-6) > 1e-8
		}) {
			t.Fatalf("%s %+v", who, v.Diffs)
		}
	}
	for what, change := range map[string]func(*Frame){
		"df":     func(f *Frame) { f.report.Inference.DF = "4" },
		"df ":    func(f *Frame) { f.report.Inference.DF = "5.0000000000000001" },
		" df":    func(f *Frame) { f.report.Inference.DF = estmodel.Normal },
		"groups": func(f *Frame) { n := 5; f.report.Inference.Groups = &n },
	} {
		f := m.frame(t).reported(t)
		change(f)
		if v := get[*Verification](t)(f.Verify()); v.State != NotReproduced || v.Diffs[0].What != strings.TrimSpace(what) {
			t.Fatalf("%s %+v", what, v)
		}
	}
}

func TestAgree(t *testing.T) {
	raw := func(s string) reading { x, _ := number(s); return reading{"report", x, s} }
	own := func(x float64) reading { return reading{"recalculated", x, ""} }
	for _, c := range []struct {
		a, b        reading
		truth, unit float64
		want        bool
	}{
		{own(1), own(1 + 1e-6), 1, 1, true},
		{own(1), own(1 + 2e-6), 1, 1, false},
		// Small numbers are compared by their difference, but only where the
		// size of a coefficient makes them small.
		{own(1e-12), own(-5e-11), 1e-12, 1, true},
		{own(1e-12), own(3e-10), 1e-12, 1, false},
		{own(1e-12), own(2e-12), 1e-12, 1e-12, false},
		{own(1e-12), own(1e-12 * (1 + 1e-7)), 1e-12, 1e-12, true},
		// Few digits decide by themselves.
		{own(0.12345678), raw("0.123"), 0.12345678, 1, true},
		{own(0.12365678), raw("0.123"), 0.12365678, 1, false},
		{own(1234.4), raw("1234"), 1234.4, 1, true},
		{own(0.00012345), raw("1.2e-4"), 0.00012345, 1, true},
		{own(0.00012645), raw("1.2e-4"), 0.00012645, 1, false},
		{raw("0.123"), raw("0.12346"), 0.12345678, 1, true},
		{own(math.Inf(1)), own(1), 1, 1, false},
		{own(math.NaN()), own(1), 1, 1, false},
	} {
		if got := agree(c.a, c.b, c.truth, c.unit); got != c.want {
			t.Fatalf("%+v %+v: %v", c.a, c.b, got)
		}
	}
	m := panel(7)
	f := m.frame(t).reported(t)
	x, _ := number(f.extracted[0])
	f.extracted[0] = decimalText(x, 3)
	if v := get[*Verification](t)(f.Verify()); v.State != Verified || !v.LowPrecision {
		t.Fatalf("%+v", v)
	}
	f.extracted[0] = decimalText(x+.002, 3)
	if v := get[*Verification](t)(f.Verify()); v.State != NotReproduced {
		t.Fatalf("%+v", v)
	}
}

func decimalText(x float64, digits int) string {
	b, _ := json.Marshal(math.Round(x*math.Pow10(digits)) / math.Pow10(digits))
	return string(b)
}

// Without a fit exactly one correction has to give the standard error.
func TestCorrectionHasToBeFound(t *testing.T) {
	m := panel(8)
	f := m.frame(t).reported(t)
	f.fit = nil
	if v := get[*Verification](t)(f.Verify()); v.State != TargetOnly || v.Correction != "cluster_g" {
		t.Fatalf("%+v", v)
	}
	f.design.Correction = "none"
	v := get[*Verification](t)(f.Verify())
	if v.State != NotReproduced || v.Diffs[len(v.Diffs)-1].What != "correction" {
		t.Fatalf("%+v", v)
	}
	// So few digits that several corrections fit say nothing.
	f = m.frame(t).reported(t)
	f.fit = nil
	f.design = nil
	f.report.Inference.SE, f.extracted[1] = "0", "0"
	v = get[*Verification](t)(f.Verify())
	if v.State != NotReproduced || v.SE != nil {
		t.Fatalf("%+v", v)
	}
}

// Every correction that software uses is tried. Two that both fit are none.
func TestCorrectionsThatCannotBeToldApart(t *testing.T) {
	m := tableModel{columns: map[string][]float64{"x": {1, 2, 3, 4, 5, 6}, "z": {1, 0, 1, 0, 1, 0}, "y": {1, 2, 2, 5, 7, 8}}, labels: map[string][]string{"app": {"a", "a", "b", "b", "c", "c"}},
		terms: []estmodel.Term{linearTerm("x"), linearTerm("z")}, se: "cluster", cluster: "app"}
	legacy := func(m tableModel, factor float64) *Verification {
		f := m.frame(t).reported(t)
		se, _ := number(f.extracted[1])
		f.extracted[1] = shortest(se * math.Sqrt(factor))
		f.report.Inference.SE = json.Number(f.extracted[1])
		f.fit, f.design = nil, nil
		return get[*Verification](t)(f.Verify())
	}
	// With six rows, two terms and three clusters n/(n-k) is g/(g-1).
	if v := legacy(m, 1); v.State != NotReproduced || !slices.ContainsFunc(v.Diffs, func(d Diff) bool { return d.What == "correction" && strings.Contains(d.Values[0], "hc1") }) {
		t.Fatalf("%+v", v)
	}
	if v := legacy(m, 2./3); v.State != TargetOnly || v.Correction != "none" {
		t.Fatalf("%+v", v)
	}
	s := get[*solution](t)(panel(8).frame(t).model.solve())
	_, factors := s.corrections()
	if v := legacy(panel(8), factors["hc1"]/factors["cluster_g"]); v.State != TargetOnly || v.Correction != "hc1" {
		t.Fatalf("%+v", v)
	}
}

// What cannot be recalculated is refused by every entry, for the same reasons.
func TestOnePlaceDecidesWhatIsSupported(t *testing.T) {
	for name, c := range map[string]struct {
		field  string
		change func(*Frame)
	}{
		"supported":    {"", func(*Frame) {}},
		"another name": {"", func(f *Frame) { f.report.Engine.Algorithm = "modified_gram_schmidt" }},
		"not linear":   {"engine.algorithm", func(f *Frame) { f.report.Engine.Algorithm = "logit_mle" }},
		"not known":    {"engine.algorithm", func(f *Frame) { f.report.Engine.Algorithm = "QR (weighted)" }},
		"weights":      {"weights", func(f *Frame) { w := "w"; f.settings.Weights = &w }},
		"three effects": {"fixed_effects", func(f *Frame) {
			one := f.model.effects[0]
			f.model.effects = append(slices.Clone(f.model.effects), one)
			f.fit = bytes.Replace(f.fit, []byte(`],"intercept"`), fmt.Appendf(nil, `,{"name":%q,"levels":%d,"redundant":%[2]d}],"intercept"`, one.name, one.count), 1)
		}},
		"error type": {"inference.se_type", func(f *Frame) { f.model.se = "hac" }},
	} {
		// x has no variation, so that a diagnosis would have something to find.
		still := panel(4).with("x", func(float64) float64 { return 3 }).frame(t)
		f := panel(4).frame(t).reported(t)
		c.change(f)
		c.change(still)
		v := get[*Verification](t)(f.Verify())
		_, a := f.Absorbed()
		_, b := f.Variation("x")
		n := still.explainMissing(&estmodel.Declared{State: estmodel.NotEstimable, Reason: Absorbed}, "")
		if c.field == "" {
			if v.State != Verified || a != nil || b != nil || n.Cause != Structural {
				t.Fatal(name, v.State, a, b, n)
			}
			continue
		}
		if v.State != Unsupported || !slices.Equal(v.Unsupported, []string{c.field}) || n.Cause != OutputMissing || n.Found != "" {
			t.Fatal(name, v.State, v.Unsupported, n)
		}
		refused(t, a, Unsupported, c.field)
		refused(t, b, Unsupported, c.field)
		if x := get[*Influence](t)(v.Influence("a0", DFBeta, nil)); x.State != Unsupported {
			t.Fatal(name, x)
		}
	}
	// Nothing recalculates such a number, so its two accounts have to agree, and
	// the model has to have the term.
	for name, change := range map[string]func(*Frame){
		"extract":      func(f *Frame) { f.extracted[1] = "77.7777777" },
		"not in model": func(f *Frame) { f.Term = "u" },
	} {
		f := panel(4).frame(t).reported(t)
		f.report.Engine.Algorithm = "logit_mle"
		change(f)
		if v := get[*Verification](t)(f.Verify()); v.State != NotReproduced || len(v.Diffs) == 0 {
			t.Fatal(name, v.State)
		}
	}
}

// A frame is only read after it was opened, so that requests can share it.
func TestFrameIsSharedSafely(t *testing.T) {
	for range 3 {
		m := panel(6)
		f := m.frame(t).reported(t)
		g := &Frame{Study: f.Study, Run: f.Run, RunSHA256: f.RunSHA256, Term: f.Term, N: f.N, settings: f.settings, text: f.text, values: map[string][]float64{},
			products: f.products, fit: f.fit, report: f.report, extracted: f.extracted}
		g.model.keys = f.model.keys
		d := *f.design
		d.Candidates = []estmodel.Term{{Name: "yz", Factors: []estmodel.Factor{{Column: "y", Power: 1}, {Column: "z", Power: 1}}}, {Name: "gone", Factors: []estmodel.Factor{{Column: "gone", Power: 1}}}}
		must(t, g.build(&d))
		before := len(g.values)
		out := make([]string, 8)
		var w sync.WaitGroup
		for i := range out {
			w.Go(func() {
				v, a := g.Verify()
				x, b := g.Variation("x")
				out[i] = text([]any{v, x, a == nil, b == nil})
			})
		}
		w.Wait()
		if len(slices.Compact(out)) != 1 || !strings.Contains(out[0], "true,true") || len(g.values) != before {
			t.Fatal(out[0], len(g.values), before)
		}
	}
}

// Without a declared design even a complete fit confirms only the target.
func TestWithoutDesign(t *testing.T) {
	plain := edit{name: "no design", files: map[string]func(string) string{"model.json": func(s string) string {
		var x map[string]any
		_ = json.Unmarshal([]byte(s), &x)
		x["designs"] = x["design"]
		delete(x, "design")
		b, _ := json.Marshal(x)
		return string(b)
	}, "estimate.py": func(s string) string {
		return strings.Replace(s, `design = model["design"]`, `design = model["designs"]`, 1)
	}}}
	v := verified(t, "base", plain)
	if v.State != TargetOnly || v.Ambiguous != nil {
		t.Fatalf("%+v", v)
	}
	_, err := v.Conditional(Question{X: "x", By: "w", Compare: []string{"1", "0"}})
	refused(t, err, "needs_verified")
	d := get[*Decomposition](t)(v.frame.Variation("xw"))
	if len(d.Parts) != 1 || strings.Contains(d.Note, "“w”") {
		t.Fatalf("%+v", d)
	}
}

// The declared factors decide what a column is, not its name or the fit.
func TestDesignIsRebuilt(t *testing.T) {
	f := panel(9).frame(t)
	d := *f.design
	d.Terms = slices.Clone(d.Terms)
	d.Terms[1].Factors = []estmodel.Factor{{Column: "z", Power: 2}}
	g := &Frame{Study: f.Study, Run: f.Run, RunSHA256: f.RunSHA256, Term: f.Term, N: f.N, settings: f.settings, text: f.text, values: map[string][]float64{}, products: f.products}
	g.model.keys = f.model.keys
	must(t, g.build(&d))
	f.reported(t)
	g.fit, g.report, g.extracted = f.fit, f.report, f.extracted
	v := get[*Verification](t)(g.Verify())
	if v.State != NotReproduced || v.Diffs[0].What != "design.z" {
		t.Fatalf("%+v", v)
	}
	d.Terms = d.Terms[:1]
	refused(t, (&Frame{N: f.N, settings: f.settings, text: f.text, values: map[string][]float64{}, model: regression{keys: f.model.keys}}).build(&d), "model_mismatch", "design.terms.z")
}

func TestNumbers(t *testing.T) {
	for s, want := range map[string]bool{"1": true, "-1.5e3": true, ".5": true, "0": true, "0e5": true, "-0.0": true, "": false, " 1": false, "NaN": false, "Inf": false,
		"1e999": false, "1e-999": false, "0x10": false, "1_000": false, "1,5": false, "１": false, "1\u200b": false, "--1": false, "0e999999999": false, "0e-999999999": false, "1e-99999999999": false,
		"0e9223372036854775808": false, "0e401": false, "0e400": true, "1e-300": true, "1" + strings.Repeat("0", 99): true, "0." + strings.Repeat("0", 99): false} {
		if _, ok := number(s); ok != want {
			t.Fatalf("%q %v", s, ok)
		} else if ok && exact(s) == nil {
			t.Fatalf("%q has no exact value", s)
		}
	}
}

// names that cannot be told apart by a reader never reach a result.
func TestFrameNamesAndValues(t *testing.T) {
	in := func(name, old, next string) edit {
		return edit{name: name, files: map[string]func(string) string{"estimate.py": func(s string) string { return strings.Replace(s, old, next, 1) }}}
	}
	for _, c := range []struct {
		edit
		code string
	}{
		{in("nan", `            frame.append(row)`, `            row["x"]=row["x"] if len(frame) else "nan"
            frame.append(row)`), "audit_failed"},
		{in("repeated column", `    table("frame",frame)`, `    table("frame",frame)
    p=Path("out/frame.csv")
    p.write_text("\n".join(l+","+("x" if i==0 else l.split(",")[3]) for i,l in enumerate(p.read_text().splitlines()))+"\n")`), "audit_failed"},
		{in("changed value", `            frame.append(row)`, `            row["xw"]=row["xw"]+(1 if not frame else 0)
            frame.append(row)`), "audit_failed"},
		{in("missing row", `    table("frame",frame)`, `    table("frame",frame[1:])`), "audit_failed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			runs, id := archive(t, "base", c.edit)
			_, err := (&Store{Runs: runs, Gate: &open{}}).OpenFrame(synthetic, id)
			refused(t, err, c.code)
		})
	}
	twice := in("term twice", `selected = config["terms"]`, `selected = list(dict.fromkeys(config["terms"]))`)
	twice.files["model.json"] = func(s string) string {
		var x map[string]any
		_ = json.Unmarshal([]byte(s), &x)
		for _, terms := range []map[string]any{x["base"].(map[string]any), x["flags"].(map[string]any)["--spec"].(map[string]any)["main"].(map[string]any)} {
			terms["terms"] = []string{"x", "w", "xw", "xw"}
		}
		b, _ := json.Marshal(x)
		return string(b)
	}
	runs, id := archive(t, "base", twice)
	_, err := (&Store{Runs: runs, Gate: &open{}}).OpenFrame(synthetic, id)
	refused(t, err, "ambiguous_name", "xw")
	f := panel(1).frame(t)
	f.text["app"] = slices.Clone(f.text["app"])
	f.text["app"][3] = "a0\u200b"
	_, err = f.labels("app")
	refused(t, err, "ambiguous_name", "app")
	f.text["w"] = append([]string{"1e-400"}, f.text["x"][1:]...)
	_, err = f.numbers("w")
	refused(t, err, "invalid_number", "w")
	_, err = f.numbers("unknown")
	refused(t, err, "missing_column", "unknown")
}

func TestRunsWithoutAReport(t *testing.T) {
	runs, id := archive(t, "base", edit{name: "bare", files: map[string]func(string) string{"estimate.py": func(s string) string {
		return strings.Replace(s, `Path("audit.json").read_bytes()`, `b'{"candidates":{"table":"panel.csv"},"sources":[{"id":"panel","table":"panel.csv"}]}'`, 1)
	}}, m: func(m *baseline.Manifest) {
		m.Files = slices.DeleteFunc(m.Files, func(f baseline.Source) bool { return f.Path == "audit.json" })
		delete(m.Reference.FileSHA256, "audit.json")
	}})
	s := &Store{Runs: runs, Gate: &open{}}
	_, err := s.OpenFrame(synthetic, id)
	refused(t, err, "no_model_report", "audit.json")
	if _, err = s.OpenFrame(synthetic, "none"); err == nil {
		t.Fatal("a run that is not there was opened")
	}
	if _, err = s.OpenFrame(refs.Study{ID: "s01", Synthetic: true}, "../runs/"+id); err == nil {
		t.Fatal("a path was taken for a run")
	}
}

// Of a covariance that cancels only rounding is left, in whatever unit.
func TestCancelledCovariance(t *testing.T) {
	m := tableModel{columns: map[string][]float64{"x": {-1, -1, 1, 1, -1, -1, 1, 1}, "z": {-1, 1, -1, 1, -1, 1, -1, 1}, "y": {3e9, 1e9, 4e9, 1e9, 5e9, 9e9, 2e9, 6e9}},
		labels: map[string][]string{}, terms: []estmodel.Term{linearTerm("x"), linearTerm("z")}, se: "iid", constant: true}
	for part, want := range map[float64]string{1e-13: Verified, 1e-6: NotReproduced} {
		f := changed(t, m, func(w map[string]any) {
			rows := w["vcov"].([]any)
			rows[0].([]any)[1] = part * rows[0].([]any)[0].(float64)
		})
		if v := get[*Verification](t)(f.Verify()); v.State != want {
			t.Fatalf("%g %+v", part, v.Diffs)
		}
	}
}

func TestVariationWithoutEffects(t *testing.T) {
	m := tableModel{columns: map[string][]float64{"x": {1, 2, 3}, "y": {1, 2, 4}}, labels: map[string][]string{}, terms: []estmodel.Term{linearTerm("x")}, se: "iid"}
	for constant, want := range map[bool]float64{true: 2, false: 14} {
		m.constant = constant
		p := get[*Decomposition](t)(m.frame(t).Variation("x")).Parts[0]
		near(t, "total", p.Total, want)
		if near(t, "share", *p.Share, 1); len(p.Effects) != 0 {
			t.Fatalf("%+v", p)
		}
	}
}

// A model needs the columns of its own terms, not those of other settings.
func TestFrameWithoutUnusedColumns(t *testing.T) {
	simple := edit{name: "simple", m: func(m *baseline.Manifest) { m.Steps[0].Pipeline[0][5] = "simple" }}
	v := verified(t, "base", onX, simple, script("few columns", `    table("frame",frame)`, `    table("frame",[{k:r[k] for k in ("unit","app","month","x","y")} for r in frame])`))
	if v.State != Verified || v.frame.N != 64 {
		t.Fatal(text(v))
	}
	near(t, "estimate", *v.Estimate, 3.4955203308063405)
	runs, id := archive(t, "base", onX, script("too few", `    table("frame",frame)`, `    table("frame",[{k:r[k] for k in ("unit","app","month","x","y")} for r in frame])`))
	_, err := (&Store{Runs: runs, Gate: &open{}}).OpenFrame(synthetic, id)
	refused(t, err, "audit_failed", "w")
}

// A standard error is finite and not negative, in every account and after every
// correction.
func TestStandardErrorsThatAreNone(t *testing.T) {
	m := tableModel{columns: map[string][]float64{"x": {1, -1, 1, -1}, "z": {1.5, -.5, .5, -1.5}, "y": {11, -11, -9, 9}}, labels: map[string][]string{},
		terms: []estmodel.Term{linearTerm("x"), linearTerm("z")}, se: "hc1", constant: true}
	try := func(unit float64, change func(*Frame)) (*Verification, error) {
		f := m.with("y", func(y float64) float64 { return y * unit }).frame(t)
		s := get[*solution](t)(f.model.solve())
		f.report.Inference = estmodel.Statistics{Inference: f.settings.Inference, DF: "1", Level: ".95", Estimate: json.Number(shortest(s.estimate[0])), SE: json.Number(shortest(2 * s.deviation(s.vcov, 0)))}
		if unit > 1 {
			f.report.Inference.SE = "1.234567"
		}
		f.extracted = [2]string{f.report.Inference.Estimate.String(), f.report.Inference.SE.String()}
		change(f)
		return f.Verify()
	}
	if v := get[*Verification](t)(try(1, func(*Frame) {})); v.State != TargetOnly {
		t.Fatal(text(v))
	}
	if v, err := try(1e307, func(*Frame) {}); err == nil && v.State != NotReproduced {
		t.Fatal(v.State)
	}
	for who, change := range map[string]func(*Frame){
		"report":  func(f *Frame) { f.report.Inference.SE = "-1e-12" },
		"extract": func(f *Frame) { f.extracted[1] = "-1e-12" },
	} {
		if v, err := try(1e-14, change); err == nil && v.State != NotReproduced {
			t.Fatal(who, v.State)
		}
	}
	const L = 1 << 33
	line := plain("iid", []float64{-L, -L, L, L}, []float64{-L + 1, -L - 1, L + 1, L - 1})
	line.verify(t)
	for name, change := range map[string]func(map[string]any){
		"fit":  func(w map[string]any) { item(w["terms"], 0)["se"] = -1e-12 },
		"vcov": func(w map[string]any) { w["vcov"].([]any)[0].([]any)[0] = -1e-30 },
	} {
		if v, err := changed(t, line, change).Verify(); err == nil {
			t.Fatal(name, v.State)
		}
	}
}

// The correction is that of the smaller sample, and what it makes of the
// standard error is checked there as well.
func TestCorrectionLeavesTheRange(t *testing.T) {
	m := tableModel{columns: map[string][]float64{"x": {1, -1, 1, -1, 1, -1, 1, -1}, "z": {1.5, -.5, .5, -1.5, 1.5, -.5, .5, -1.5}, "y": {11e307, -11e307, -9e307, 9e307, 0, 0, 0, 0}},
		labels: map[string][]string{}, terms: []estmodel.Term{linearTerm("x"), linearTerm("z")}, se: "hc1", constant: true}
	// No fit can hold the square of such a standard error.
	f := m.frame(t)
	s := get[*solution](t)(f.model.solve())
	vcov, _ := s.corrected("hc1")
	f.report.Inference = estmodel.Statistics{Inference: f.settings.Inference, DF: "5", Level: ".95", Estimate: json.Number(shortest(s.estimate[0])), SE: json.Number(shortest(s.deviation(vcov, 0)))}
	f.extracted = [2]string{f.report.Inference.Estimate.String(), f.report.Inference.SE.String()}
	v := get[*Verification](t)(f.Verify())
	if v.State != TargetOnly {
		t.Fatal(text(v))
	}
	r := get[*Fit](t)(Refit(v, []string{"k000004", "k000005", "k000006", "k000007"}))
	if r.Estimate == nil || r.SE != nil || r.NoSE != outOfRange {
		t.Fatal(text(r))
	}
	if r = get[*Fit](t)(Refit(v, []string{"k000004"})); r.SE == nil || r.NoSE != "" {
		t.Fatal(text(r))
	}
}

// Whatever number passes has an exact value too.
func TestEveryNumberIsExact(t *testing.T) {
	for _, s := range []string{"1.", ".5", "+.5e+3", "1.e5", "-0", "00.10", "1e-300", "1E300"} {
		v, ok := number(s)
		x, exact := rational(s)
		if !ok || !exact || x == nil || float(x) != v {
			t.Fatal(s, v, x)
		}
	}
}
