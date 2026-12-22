package design

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

type Contrast struct {
	Term string `json:"term"`
}

// Comparison is a test of one term. The main comparison of an analysis is
// defined here and nowhere else.
type Comparison struct {
	Outcome     string          `json:"outcome"`
	Contrast    Contrast        `json:"contrast"`
	Test        string          `json:"test"`
	Sides       int             `json:"sides"`
	Direction   string          `json:"direction"`
	Equivalence *[2]json.Number `json:"equivalence"`
}

type Extra struct {
	ID string `json:"id"`
	Comparison
}

// Analysis is one version of the way to analyse the data. Decl is the
// declaration of the model. Manifest is a template that lacks only the digests
// of the input files.
type Analysis struct {
	Schema      string          `json:"schema"`
	Design      *refs.Ref       `json:"design"`
	Measures    []refs.Ref      `json:"measures"`
	Exclusions  []refs.Ref      `json:"exclusions"`
	Decl        json.RawMessage `json:"decl"`
	Primary     Comparison      `json:"primary"`
	Comparisons []Extra         `json:"comparisons"`
	Missing     string          `json:"missing"`
	Manifest    json.RawMessage `json:"manifest"`
}

const (
	CompleteCase = "complete_case"
	Impute       = "impute"
)

type AnalysisRequest struct {
	Head
	Analysis
}

func (s *Store) SaveAnalysis(study refs.Study, by refs.Actor, q AnalysisRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "analysis", q, func(r *Reader) (any, error) {
		a := q.Analysis
		if a.Measures == nil {
			a.Measures = []refs.Ref{}
		}
		if a.Exclusions == nil {
			a.Exclusions = []refs.Ref{}
		}
		for i, ref := range slices.Concat(a.Measures, a.Exclusions) {
			if i < len(a.Measures) && !one(ref.Kind, "measure", "measurement") || i >= len(a.Measures) && ref.Kind != "ruleset" {
				return nil, refs.ErrKind
			}
			if _, err := r.Resolve(ref); err != nil {
				return nil, err
			}
		}
		if a.Comparisons == nil {
			a.Comparisons = []Extra{}
		}
		if err := a.check(); err != nil {
			return nil, err
		}
		if a.Design == nil {
			return a, nil
		}
		d, err := r.Design(*a.Design)
		if err == nil && d.Primary != a.Primary.Contrast.Term {
			err = refuse("primary_differs_from_design")
		}
		return a, err
	})
}

func (c Comparison) check(base estmodel.Settings) bool {
	switch {
	case c.Outcome != base.Outcome, !slices.Contains(base.Terms, c.Contrast.Term), c.Sides != 1 && c.Sides != 2:
		return false
	case c.Test == "difference":
		return one(c.Direction, "positive", "negative") && c.Equivalence == nil
	}
	return c.Test == "equivalence" && c.Direction == "zero" && c.Equivalence != nil && interval(*c.Equivalence)
}

// check compares the main comparison with the model that is declared and with
// the number that the manifest extracts.
func (a Analysis) check() error {
	if a.Schema != "ariadne.analysis/v1" {
		return invalid("schema")
	}
	if !one(a.Missing, CompleteCase, Impute) {
		return invalid("missing")
	}
	// What is left out must not pass for the first step or for no weights.
	decl := estmodel.Declaration{Stage: estmodel.Stage{Step: -1, Stage: -1}, Base: estmodel.Settings{Weights: ""}}
	if fs.Decode(a.Decl, &decl) != nil {
		return invalid("decl")
	}
	m, err := a.template()
	if err != nil {
		return err
	}
	if err = declared(decl, m); err != nil {
		return err
	}
	if !a.Primary.check(decl.Base) {
		return invalid("primary")
	}
	ids := []string{}
	for _, c := range a.Comparisons {
		ids = append(ids, c.ID)
		if !c.check(decl.Base) {
			return invalid("comparisons." + c.ID)
		}
	}
	if !distinct(ids) {
		return invalid("comparisons")
	}
	return a.extracts(m, decl)
}

// template reads the manifest and lets the archive judge it by the rules that a
// run has to pass. Only the digests of the inputs are open.
func (a Analysis) template() (baseline.Manifest, error) {
	var m baseline.Manifest
	if fs.Decode(a.Manifest, &m) != nil || m.Confirmation != nil || m.Derivation != nil {
		return m, invalid("manifest")
	}
	inputs := []Input{}
	for _, f := range m.Files {
		if f.Role != "input" {
			continue
		}
		if f.SHA256 != "" {
			return m, invalid("manifest.files." + f.Path)
		}
		inputs = append(inputs, Input{f.Path, strings.Repeat("0", 64)})
	}
	if len(inputs) == 0 {
		return m, invalid("manifest.files")
	}
	full, err := complete(a.Manifest, inputs)
	if err != nil {
		return m, err
	}
	return m, runnable(full)
}

// runnable asks the archive about a manifest, which it reads from a file.
func runnable(manifest []byte) error {
	dir, err := os.MkdirTemp("", "manifest-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	name := filepath.Join(dir, "manifest.json")
	if err = os.WriteFile(name, manifest, 0o600); err != nil {
		return err
	}
	if _, err = baseline.Digest(name); err != nil {
		return invalid("manifest: " + err.Error())
	}
	return nil
}

// declared checks what the archive would refuse of a declaration once the model
// has run, as far as that shows without a run.
func declared(d estmodel.Declaration, m baseline.Manifest) error {
	b := d.Base
	_, known := d.Engines[b.Engine]
	weight, named := b.Weights.(string)
	_, weighted := d.Variables[weight]
	for _, x := range []struct {
		ok    bool
		field string
	}{
		{d.Schema == "ariadne.model-decl/v1", "schema"},
		{!blank(b.Outcome) && len(b.Terms) > 0 && b.Sample != "" && b.Inference.SEType != "" && b.Products != "", "base"},
		{b.Weights == nil || named && weighted, "base.weights"},
		{d.Stage.Step >= 0 && d.Stage.Step < len(m.Steps) && d.Stage.Stage >= 0 && d.Stage.Stage < len(m.Steps[d.Stage.Step].Pipeline), "stage"},
		{known, "base.engine"},
	} {
		if !x.ok {
			return invalid("decl." + x.field)
		}
	}
	for _, flag := range slices.Sorted(maps.Keys(d.Flags)) {
		field := estmodel.Field(flag)
		for value, patch := range d.Flags[flag] {
			if _, ok := patch[field]; value == "" || len(patch) != 1 || !ok {
				return invalid("decl.flags." + flag)
			}
		}
		if field == "" || len(d.Flags[flag]) == 0 {
			return invalid("decl.flags." + flag)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(d.Engines)) {
		if !bound(d.Engines[name], m) {
			return invalid("decl.engines." + name)
		}
		for _, other := range slices.Sorted(maps.Keys(d.Engines)) {
			if o := d.Engines[other]; other < name && (o.Probe == d.Engines[name].Probe || slices.Equal(o.Argv, d.Engines[name].Argv)) {
				return invalid("decl.engines." + name)
			}
		}
	}
	return nil
}

// bound reports whether the probe of an engine runs its command and yields one
// version, and whether its files are part of the analysis.
func bound(e estmodel.Engine, m baseline.Manifest) bool {
	version, err := regexp.Compile(e.Version)
	probed := slices.ContainsFunc(m.EnvProbes, func(p baseline.Probe) bool { return p.Name == e.Probe && slices.Equal(p.Argv, e.Argv) })
	missing := slices.ContainsFunc(e.Files, func(name string) bool {
		return !slices.ContainsFunc(m.Files, func(f baseline.Source) bool { return f.Path == name && f.Role == "script" })
	})
	return probed && !missing && err == nil && version.NumSubexp() > 0
}

func (a Analysis) extracts(m baseline.Manifest, decl estmodel.Declaration) error {
	term := a.Primary.Contrast.Term
	if m.Target.Term != term {
		return refuse("manifest_extracts_another_term")
	}
	x := m.Extract
	if x == nil || x.Sample == nil || len(x.Sample.KeyCols) != 1 {
		return invalid("manifest.extract")
	}
	requires := false
	for _, pattern := range x.Block.Require {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return invalid("manifest.extract")
		}
		// A pattern that another term fits too would not hold the block to this one.
		requires = requires || re.MatchString(term+" ") && !re.MatchString(term+"x ")
	}
	if !requires {
		return refuse("manifest_extracts_another_term")
	}
	made := []string{}
	for _, s := range m.Steps {
		made = append(made, s.Outputs...)
		if s.Stdout != nil {
			made = append(made, *s.Stdout)
		}
	}
	if !slices.Contains(made, decl.Output) {
		return invalid("manifest.steps.outputs")
	}
	return nil
}

var sha256Text = regexp.MustCompile(`^[0-9a-f]{64}$`)

func digest(s string) bool { return sha256Text.MatchString(s) }

// Uncovered lists the terms that would tell the mechanisms apart and that the
// analysis does not report. Of a measure with copies, only the term that Judge
// reads counts.
func (a Analysis) Uncovered(r Reading) []string {
	reported, out := []string{a.Primary.Contrast.Term}, []string{}
	for _, c := range a.Comparisons {
		reported = append(reported, c.Contrast.Term)
	}
	for _, o := range r.Observations {
		if o.Kind == "differs" && !slices.Contains(reported, o.Rule.ReportTerm) {
			out = append(out, o.Rule.ReportTerm)
		}
	}
	return out
}

// Input is a file that an analysis reads, at the path of the template.
type Input struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// Manifest completes the template for a set of input files. Simulated and real
// runs both start from it, so a script cannot tell which of them it is in.
func Manifest(a Analysis, inputs []Input) ([]byte, error) {
	if _, err := a.template(); err != nil {
		return nil, err
	}
	return complete(a.Manifest, inputs)
}

func complete(template []byte, inputs []Input) ([]byte, error) {
	given := map[string]string{}
	for _, x := range inputs {
		if !digest(x.SHA256) || given[x.Path] != "" {
			return nil, invalid("inputs." + x.Path)
		}
		given[x.Path] = x.SHA256
	}
	d := json.NewDecoder(bytes.NewReader(template))
	d.UseNumber()
	var m map[string]any
	if err := d.Decode(&m); err != nil {
		return nil, err
	}
	for _, f := range m["files"].([]any) {
		f := f.(map[string]any)
		if f["role"] != "input" {
			continue
		}
		path := f["path"].(string)
		if given[path] == "" {
			return nil, invalid("inputs." + path)
		}
		f["sha256"] = given[path]
		delete(given, path)
	}
	if len(given) > 0 {
		return nil, invalid("inputs")
	}
	return refs.Canonical(m)
}
