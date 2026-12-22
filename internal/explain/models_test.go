package explain

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
)

func sorted(s []string) []string { return slices.Sorted(slices.Values(s)) }

// Every model of the examples gives what the independent checker gives.
func TestVerifyExamples(t *testing.T) {
	want := oracle(t).Models
	for _, name := range []string{"base", "legacy", "square", "rank_drop", "paths", "ambiguous"} {
		t.Run(name, func(t *testing.T) {
			w, v := want[name], verified(t, name)
			if v.State != w.State || len(v.Diffs) > 0 || v.Rank != w.Rank || !slices.Equal(v.WithoutEstimate, w.Absorbed) || !slices.Equal(v.Ambiguous, w.Ambiguous) {
				t.Fatalf("%+v", v)
			}
			near(t, "estimate", *v.Estimate, *w.Estimate)
			near(t, "se", *v.SE, *w.SE)
		})
	}
}

// Without a fit file only the target is confirmed, by the one correction that
// gives its standard error, and nothing that needs covariances is answered.
func TestTargetOnly(t *testing.T) {
	v := verified(t, "legacy")
	if v.State != TargetOnly || v.Correction != "cluster_g" || !slices.Equal(v.Tried, []string{"none", "cluster_g", "hc1", "cluster_g_nk"}) {
		t.Fatalf("%+v", v)
	}
	_, err := v.Conditional(Question{X: "x", By: "w", Compare: []string{"1", "0"}})
	refused(t, err, "needs_verified", TargetOnly)
}

// Each of the three failures stops in its own layer.
func TestFailuresStopInTheirLayer(t *testing.T) {
	for _, name := range []string{"inflated", "inflated_legacy"} {
		v := verified(t, name)
		if v.State != NotReproduced || v.Estimate != nil || v.SE != nil || len(v.Diffs) == 0 {
			t.Fatalf("%s %+v", name, v)
		}
		blamed := []string{}
		for _, d := range v.Diffs {
			if d.What != "se" || math.Abs(*d.Relative-.01/1.01) > 1e-6 {
				t.Fatalf("%s %+v", name, d)
			}
			if d.Between[0] == "recalculated" {
				blamed = append(blamed, d.Between[1]+".se")
			}
			if d.Between == [2]string{"recalculated", "fit"} {
				t.Fatal("the fit is right in this example")
			}
		}
		if !slices.Equal(blamed, oracle(t).Models[name].Diffs) {
			t.Fatal(name, blamed)
		}
		_, err := v.Influence("a7", DeleteRefit, nil)
		refused(t, err, NotReproduced)
		_, err = Refit(v, []string{"a7-2025-01"})
		refused(t, err, "not_verified")
		_, err = v.Conditional(Question{X: "x", By: "w", Compare: []string{"1", "0"}})
		refused(t, err, "needs_verified", NotReproduced)
	}
	runs, id := archive(t, "mismatch")
	s := &Store{Runs: runs, Gate: &open{}}
	_, err := s.OpenFrame(synthetic, id)
	refused(t, err, "model_mismatch", "report.sample")
	_, err = s.Flow(synthetic, id)
	refused(t, err, "model_mismatch", "report.sample")
}

func TestWeightedModelIsUnsupported(t *testing.T) {
	v := verified(t, "weighted")
	if v.State != Unsupported || v.Alternative != oracle(t).Models["weighted"].Alternative || v.Estimate != nil || !slices.Equal(v.Unsupported, []string{"weights"}) {
		t.Fatalf("%+v", v)
	}
	x := get[*Influence](t)(v.Influence("a7", DeleteRefit, nil))
	if x.State != Unsupported || x.Alternative == "" || x.Change != nil || x.EstimateAfter != nil {
		t.Fatalf("%+v", x)
	}
	_, err := Refit(v, []string{"a7-2025-01"})
	refused(t, err, "not_verified")
	_, err = v.frame.Absorbed()
	refused(t, err, Unsupported)
	_, err = v.frame.Variation("xw")
	refused(t, err, Unsupported)
}

// A run without a coefficient can be diagnosed, and never shows a number.
func TestAbsorbedTarget(t *testing.T) {
	want := oracle(t).Models["absorbed"]
	f := frame(t, "absorbed")
	if f.NoEstimate == nil || f.NoEstimate.Cause != Structural || f.NoEstimate.Found != want.Reason || !strings.HasPrefix(f.NoEstimate.Message, "没有估计值") {
		t.Fatalf("%+v", f.NoEstimate)
	}
	a := get[*Absorption](t)(f.Absorbed())
	if !slices.Equal(a.Remaining, want.Remaining) {
		t.Fatalf("%+v", a)
	}
	for _, x := range a.Terms {
		if (x.Term == "w") != (x.State == Absorbed) {
			t.Fatalf("%+v", x)
		}
		if x.Term == "w" && (!slices.Equal(x.By, []string{"app"}) || !strings.HasPrefix(x.Message, "没有估计值")) {
			t.Fatalf("%+v", x)
		}
	}
	if len(a.Alternatives) != 1 || a.Alternatives[0].Without != "app" || !slices.Equal(a.Alternatives[0].Estimable, []string{"w"}) {
		t.Fatalf("%+v", a.Alternatives)
	}
	get[*Decomposition](t)(f.Variation("xw"))
	raw := string(get[[]byte](t)(json.Marshal([]any{f, a})))
	if strings.Contains(raw, "\"estimate\":") {
		t.Fatal("an absorbed term has a number", raw)
	}
	_, err := f.Verify()
	refused(t, err, "no_estimate", Structural)
	if _, err = Refit(nil, []string{"a0-2025-01"}); err == nil {
		t.Fatal("a frame without an estimate was fitted again")
	}
}

func TestFailedScriptIsNotAFinding(t *testing.T) {
	f := frame(t, "script_failed")
	if f.NoEstimate == nil || f.NoEstimate.Cause != ScriptFailed || strings.Contains(f.NoEstimate.Message, "原因是") {
		t.Fatalf("%+v", f.NoEstimate)
	}
	if a := get[*Absorption](t)(f.Absorbed()); !slices.Contains(a.Remaining, "xw") {
		t.Fatalf("%+v", a)
	}
	_, err := f.Verify()
	refused(t, err, "no_estimate", ScriptFailed)
}

func TestVariation(t *testing.T) {
	f := frame(t, "base")
	d := get[*Decomposition](t)(f.Variation("xw"))
	want := oracle(t).Models["base"].Variation
	if d.Units != 64 || len(d.Parts) != 3 {
		t.Fatalf("%+v", d)
	}
	for _, p := range d.Parts {
		w := want[p.Column]
		near(t, p.Column+" total", p.Total, w.Total)
		near(t, p.Column+" within", *p.Effects[0].Within, w.Within)
		near(t, p.Column+" between", *p.Effects[0].Between, w.Between)
		near(t, p.Column+" all", *p.Within, w.Within)
		near(t, p.Column+" remaining", *p.Remaining, w.Remaining)
		near(t, p.Column+" share", *p.Share, w.Share)
	}
	if !strings.Contains(d.Note, "“w”去除固定效应（“app”）后没有变化") || !strings.Contains(d.Note, "“x”的组内变化") {
		t.Fatal(d.Note)
	}
	_, err := f.Variation("rare")
	refused(t, err, "unknown_term", "rare")
}

func TestDeleteUnit(t *testing.T) {
	for _, name := range []string{"base", "rank_drop"} {
		w, v := oracle(t).Models[name].Delete, verified(t, name)
		for _, method := range []string{DeleteRefit, DFBeta} {
			x := get[*Influence](t)(v.Influence("a7", method, nil))
			if x.State != w.State || x.NAfter != w.N || x.NBefore != 64 || x.Label != "本机重算，未另立运行" || x.Note != "这是估计值对样本的敏感度，不是该产品的因果贡献" || x.Cited != "" {
				t.Fatalf("%s %+v", name, x)
			}
			if w.Change == nil {
				if x.Change != nil || x.EstimateAfter != nil || !slices.Contains(x.Lost, v.frame.Term) {
					t.Fatalf("%s %+v", name, x)
				}
				continue
			}
			near(t, name+" "+method, *x.Change, *w.Change)
			near(t, name+" after", *x.EstimateAfter, *v.Estimate+*w.Change)
		}
		keys := []string{}
		for _, k := range v.frame.model.keys {
			if strings.HasPrefix(k, "a7-") {
				keys = append(keys, k)
			}
		}
		if r := get[*Fit](t)(Refit(v, keys)); r.State != w.State || r.N != w.N || r.Rank != w.Rank {
			t.Fatalf("%s %+v", name, r)
		}
	}
	v := verified(t, "base")
	_, err := v.Influence("a9", DeleteRefit, nil)
	refused(t, err, "unknown_unit", "a9")
	_, err = v.Influence("a7", "leave_one_out", nil)
	refused(t, err, "unknown_method")
	for _, keys := range [][]string{nil, {"none"}, {"a7-2025-01", "a7-2025-01"}} {
		_, err = Refit(v, keys)
		refused(t, err, "unknown_key")
	}
}

func TestConditionalSquare(t *testing.T) {
	v := verified(t, "square")
	w := oracle(t).Models["square"].Conditional
	q := Question{X: "x", By: "w", Compare: []string{"1", "0"}, At: []string{"5", "4"}, X0: "4"}
	p := get[*Prediction](t)(v.Conditional(q))
	if p.State != "ok" || !p.CommonSupport || p.DF != 7 || p.Level != .95 || len(p.Positions) != 2 {
		t.Fatalf("%+v", p)
	}
	at := p.Positions[0]
	for name, got := range map[string]*Linear{"prediction": at.Groups[0].Prediction, "effect": at.Groups[0].Effect, "gap": at.Gaps[0].Linear} {
		x := w[name]
		if got == nil {
			t.Fatal(name, at)
		}
		c := []float64{}
		for _, term := range []string{"x", "xw", "x2"} {
			c = append(c, got.C[slices.Index(p.Terms, term)])
		}
		if !slices.Equal(c, x.C) {
			t.Fatal(name, p.Terms, got.C, x.C)
		}
		near(t, name, got.Estimate, x.Estimate)
		near(t, name+" se", *got.SE, x.SE)
		near(t, name+" low", got.CI[0], x.CI[0])
		near(t, name+" high", got.CI[1], x.CI[1])
	}
	// The effect of a square moves with the position by twice its coefficient.
	i := slices.IndexFunc(v.fit.order, func(i int) bool { return v.fit.names[i] == "x2" })
	near(t, "slope", p.Positions[0].Groups[0].Effect.Estimate-p.Positions[1].Groups[0].Effect.Estimate, 2*(5-4)*v.fit.estimate[i])
	if v.fit.estimate[i] == 0 {
		t.Fatal("the example has no curvature")
	}
}
