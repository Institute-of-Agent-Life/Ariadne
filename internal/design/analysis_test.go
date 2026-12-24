package design

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// analysis is the main analysis of the sample.
func analysis(t testing.TB) Analysis {
	t.Helper()
	b, err := os.ReadFile(examples + "analysis.json")
	must(t, err)
	var a Analysis
	must(t, fs.Decode(b, &a))
	a.Design = nil
	return a
}

func (l *lab) analyse(design refs.Ref) refs.Ref {
	l.t.Helper()
	a := analysis(l.t)
	a.Design = &design
	o, err := l.SaveAnalysis(study, me, AnalysisRequest{l.head("", 0), a})
	must(l.t, err)
	return o.Ref
}

// edit changes one member of a JSON text.
func edit(t testing.TB, raw json.RawMessage, value any, path ...any) json.RawMessage {
	t.Helper()
	var x any
	must(t, json.Unmarshal(raw, &x))
	at := x
	for _, p := range path[:len(path)-1] {
		if i, ok := p.(int); ok {
			at = at.([]any)[i]
		} else {
			at = at.(map[string]any)[p.(string)]
		}
	}
	if i, ok := path[len(path)-1].(int); ok {
		at.([]any)[i] = value
	} else {
		at.(map[string]any)[path[len(path)-1].(string)] = value
	}
	b, err := json.Marshal(x)
	must(t, err)
	return b
}

func TestAnalysis(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	design := l.save(p)
	ref := l.analyse(design)
	var stored Analysis
	must(t, l.Read(study, func(r *Reader) (err error) { stored, err = r.Analysis(ref); return err }))
	if stored.Primary.Contrast.Term != "fast" {
		t.Fatal(stored.Primary)
	}
	// The terms that tell the mechanisms apart have to be reported.
	x := l.page(p).Predictions
	equal(t, stored.Uncovered(x), []string{"second", "unique"})
	stored.Comparisons = []Extra{{ID: "a", Comparison: Comparison{Contrast: Contrast{"unique"}}}}
	equal(t, stored.Uncovered(x), []string{"second"})

	bounds := &[2]json.Number{"-0.2", "0.2"}
	for name, change := range map[string]func(*Analysis){
		"schema":    func(a *Analysis) { a.Schema = "ariadne.analysis/v2" },
		"missing":   func(a *Analysis) { a.Missing = "drop" },
		"decl":      func(a *Analysis) { a.Decl = edit(t, a.Decl, 1, "surprise") },
		"primary":   func(a *Analysis) { a.Primary.Contrast.Term = "slow" },
		"primary#1": func(a *Analysis) { a.Primary.Outcome = "z" },
		"primary#2": func(a *Analysis) { a.Primary.Sides = 3 },
		"primary#3": func(a *Analysis) { a.Primary.Direction = "zero" },
		"primary#4": func(a *Analysis) { a.Primary.Equivalence = bounds },
		"primary#5": func(a *Analysis) { a.Primary.Test, a.Primary.Direction = "equivalence", "zero" },
		"comparisons.x": func(a *Analysis) {
			a.Comparisons = []Extra{{ID: "x", Comparison: a.Primary}}
			a.Comparisons[0].Contrast.Term = "none"
		},
		"comparisons": func(a *Analysis) { a.Comparisons = []Extra{{"x", a.Primary}, {"x", a.Primary}} },
		"manifest": func(a *Analysis) {
			a.Manifest = edit(t, a.Manifest, map[string]string{"digest": "y"}, "confirmation")
		},
		"manifest.files.input.csv": func(a *Analysis) { a.Manifest = edit(t, a.Manifest, strings.Repeat("a", 64), "files", 0, "sha256") },
		"manifest.steps.outputs":   func(a *Analysis) { a.Decl = edit(t, a.Decl, "out/other.json", "output") },
	} {
		a := analysis(t)
		a.Design = &design
		change(&a)
		_, err := l.SaveAnalysis(study, me, AnalysisRequest{l.head("", 0), a})
		want, _, _ := strings.Cut(name, "#")
		field(t, err, want)
	}
	for _, change := range []func(*Analysis){
		func(a *Analysis) { a.Manifest = edit(t, a.Manifest, "slow", "target", "term") },
		func(a *Analysis) { a.Manifest = edit(t, a.Manifest, []string{`^\w+\s`}, "extract", "block", "require") },
	} {
		a := analysis(t)
		change(&a)
		_, err := l.SaveAnalysis(study, me, AnalysisRequest{l.head("", 0), a})
		refused(t, err, "manifest_extracts_another_term")
	}
	for _, change := range []func(*Analysis){
		func(a *Analysis) { a.Measures = []refs.Ref{design} },
		func(a *Analysis) { a.Exclusions = []refs.Ref{design} },
		func(a *Analysis) { a.Measures = []refs.Ref{{Study: study, Kind: "no_such_kind", ID: "x", Version: 1}} },
		func(a *Analysis) {
			a.Exclusions = []refs.Ref{{Study: study, Kind: "no_such_kind", ID: "x", Version: 1}}
		},
	} {
		a := analysis(t)
		change(&a)
		_, err := l.SaveAnalysis(study, me, AnalysisRequest{l.head("", 0), a})
		is(t, err, refs.ErrKind)
	}
	// A ruleset has to be there before an analysis can leave out what it says.
	rules := func(ref refs.Ref) (refs.Object, error) {
		a := analysis(t)
		a.Exclusions = []refs.Ref{ref}
		return l.SaveAnalysis(study, me, AnalysisRequest{l.head("", 0), a})
	}
	_, err := rules(refs.Ref{Study: study, Kind: "ruleset", ID: "rules", Version: 1})
	is(t, err, refs.ErrNotFound)
	set := l.keep("ruleset", "rules")
	o, err := rules(set)
	must(t, err)
	saved, err := refs.Read[Analysis](o)
	must(t, err)
	equal(t, saved.Exclusions, []refs.Ref{set})
	p.Primary = "slow"
	a := analysis(t)
	a.Design = ptr(l.save(p))
	_, err = l.SaveAnalysis(study, me, AnalysisRequest{l.head("", 0), a})
	refused(t, err, "primary_differs_from_design")
	a = analysis(t)
	a.Primary.Test, a.Primary.Direction, a.Primary.Equivalence = "equivalence", "zero", bounds
	_, err = l.SaveAnalysis(study, me, AnalysisRequest{l.head("", 0), a})
	must(t, err)
}

// The completed template is a manifest that the archive really runs.
func TestManifest(t *testing.T) {
	t.Parallel()
	a, dir := analysis(t), t.TempDir()
	var m baseline.Manifest
	must(t, json.Unmarshal(a.Manifest, &m))
	inputs := []Input{}
	for _, f := range m.Files {
		from := f.Path
		if from == "input.csv" {
			from = "formal.csv"
		}
		b, err := os.ReadFile(examples + from)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(dir, f.Path), b, 0600))
		if f.Role == "input" {
			inputs = append(inputs, Input{f.Path, fs.Hash(b)})
		}
	}
	full, err := Manifest(a, inputs)
	must(t, err)
	slices.Reverse(inputs)
	again, err := Manifest(a, inputs)
	must(t, err)
	if string(full) != string(again) {
		t.Fatal("the order of the files changed the manifest")
	}
	// Nothing but the digests of the inputs differs from the template.
	back := json.RawMessage(full)
	for i, f := range m.Files {
		if f.Role == "input" {
			back = edit(t, back, nil, "files", i, "sha256")
		}
	}
	equal(t, back, a.Manifest)

	must(t, os.WriteFile(dir+"/reference.txt", nil, 0600))
	must(t, os.WriteFile(dir+"/reference.csv", []byte("observe_unit\n"), 0600))
	file := dir + "/manifest.json"
	must(t, os.WriteFile(file, full, 0600))
	digest, err := baseline.Digest(file)
	must(t, err)
	must(t, os.WriteFile(file, edit(t, full, map[string]string{"by": "synthetic", "digest": digest}, "confirmation"), 0600))
	runs := t.TempDir() + "/runs"
	line, code, err := baseline.Run(file, runs)
	must(t, err)
	if code != 0 {
		t.Fatal(line, code)
	}
	v, err := baseline.OpenVerified(runs + "/" + strings.Fields(line)[1])
	must(t, err)
	defer v.Close()

	for _, bad := range [][]Input{inputs[1:], append(slices.Clone(inputs), Input{"analyze.py", inputs[0].SHA256}), append(slices.Clone(inputs), inputs[0]), {{"input.csv", "x"}}} {
		if _, err := Manifest(a, bad); err == nil {
			t.Error("accepted", bad)
		}
	}
}
