package explain

import (
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// The models of the other examples have two fixed effects, no declared design
// and no fit file. Every kind of standard error is found with its correction.
func TestModelsWithTwoEffects(t *testing.T) {
	s := t04.New(t)
	for name, correction := range map[string]string{"A": "cluster_g_nk", "A-hc1-reselect": "hc1", "A-iid-reselect": "none"} {
		id := s.Add(t, name, name, nil)
		store := &Store{Runs: s.Runs, Gate: &open{}}
		study := refs.Study{ID: "t04", Synthetic: true}
		f := get[*Frame](t)(store.OpenFrame(study, id))
		v := get[*Verification](t)(f.Verify())
		if v.State != TargetOnly || v.Correction != correction || len(f.model.effects) != 2 {
			t.Fatalf("%s %+v", name, v)
		}
		if x, _ := number(f.extracted[0]); math.Abs(x-*v.Estimate) > 1e-6*math.Abs(x) {
			t.Fatal(name, x, *v.Estimate)
		}
		unit := f.products[0]
		a, b := get[*Influence](t)(v.Influence(unit, DeleteRefit, nil)), get[*Influence](t)(v.Influence(unit, DFBeta, nil))
		if a.Change == nil || math.Abs(*a.Change-*b.Change) > 1e-8*math.Abs(*a.Change) {
			t.Fatalf("%s %+v %+v", name, a, b)
		}
		if p := get[*Path](t)(store.Flow(study, id)); p.State != "no_step_evidence" || len(p.Steps) != 0 {
			t.Fatalf("%+v", p)
		}
	}
}

// A run that has no number for another reason than the model is a failed run,
// whatever its report claims.
func TestMissingEstimates(t *testing.T) {
	in := func(name, old, next string) edit {
		return edit{name: name, files: map[string]func(string) string{"estimate.py": func(s string) string { return strings.Replace(s, old, next, 1) }}}
	}
	gone := in("gone", `    if estimate:
        print(`, `    if False:
        print(`)
	drop := in("drop", `    if estimate:
        b,se = `, `    if False:
        b,se = `)
	for _, c := range []struct {
		name  string
		model string
		edits []edit
		cause string
		found string
	}{
		{"claims absorption", "base", []edit{gone, drop}, OutputMissing, Estimable},
		{"nothing printed", "base", []edit{gone}, OutputMissing, Estimable},
		{"another reason", "absorbed", []edit{in("reason", `reason="absorbed_by_fe"`, `reason="collinear"`)}, OutputMissing, Absorbed},
		{"absorbed, then failed", "absorbed", []edit{in("exit", `    if args.mode=="script_failed":`, `    if True:`)}, ScriptFailed, Absorbed},
		{"no report", "base", []edit{gone, in("report", `    write("model",dict(`, `    if False: write("model",dict(`)}, OutputMissing, Estimable},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := frame(t, c.model, c.edits...)
			if f.NoEstimate == nil || f.NoEstimate.Cause != c.cause || f.NoEstimate.Found != c.found || strings.Contains(f.NoEstimate.Message, "原因是") {
				t.Fatalf("%+v", f.NoEstimate)
			}
			get[*Absorption](t)(f.Absorbed())
			_, err := f.Verify()
			refused(t, err, "no_estimate", c.cause)
		})
	}
	// Both a claim and a number at once is no report at all, printed or not.
	both := in("both", `info.update(estimate=b,se=se,`, `info.update(state="not_estimable",reason="absorbed_by_fe",estimate=b,se=se,`)
	for _, edits := range [][]edit{{both}, {both, gone}} {
		runs, id := archive(t, "base", edits...)
		_, err := (&Store{Runs: runs, Gate: &open{}}).OpenFrame(synthetic, id)
		refused(t, err, "model_mismatch", "report.inference.state")
	}
}

// Nothing that a script changed on the side can be explained.
func TestTamperedArchive(t *testing.T) {
	runs := t.TempDir()
	id := produce(t, runs, "legacy")
	file := runs + "/" + id + "/outputs/out/frame.csv"
	raw := get[[]byte](t)(os.ReadFile(file))
	i := slices.Index(raw, '7')
	raw[i] = '8'
	must(t, os.Chmod(file, 0600))
	must(t, os.WriteFile(file, raw, 0600))
	s := &Store{Runs: runs, Gate: &open{}}
	if _, err := s.OpenFrame(synthetic, id); err == nil {
		t.Fatal("a changed archive was read")
	}
	if _, err := s.Flow(synthetic, id); err == nil {
		t.Fatal("a changed archive was read")
	}
}
