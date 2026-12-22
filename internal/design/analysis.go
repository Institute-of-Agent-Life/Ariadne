package design

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"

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
	var decl estmodel.Declaration
	if fs.Decode(a.Decl, &decl) != nil || blank(decl.Base.Outcome) {
		return invalid("decl")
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
	m, err := a.template()
	if err != nil {
		return err
	}
	return a.extracts(m, decl)
}

func (a Analysis) template() (baseline.Manifest, error) {
	var m baseline.Manifest
	if fs.Decode(a.Manifest, &m) != nil || m.Schema != "ariadne.baseline/v1" || m.Confirmation != nil || m.Derivation != nil || len(m.Steps) == 0 || m.Tolerance == nil {
		return m, invalid("manifest")
	}
	inputs, paths := 0, []string{}
	for _, f := range m.Files {
		paths = append(paths, f.Path)
		if f.Role == "input" {
			inputs++
			if f.SHA256 != "" {
				return m, invalid("manifest.files." + f.Path)
			}
		} else if !digest(f.SHA256) {
			return m, invalid("manifest.files." + f.Path)
		}
	}
	if inputs == 0 || !distinct(paths) {
		return m, invalid("manifest.files")
	}
	return m, nil
}

func (a Analysis) extracts(m baseline.Manifest, decl estmodel.Declaration) error {
	term := a.Primary.Contrast.Term
	if m.Target.Term != term {
		return refuse("manifest_extracts_another_term")
	}
	x := m.Extract
	if x == nil || x.Estimate.TermField < 1 || x.Estimate.EstimateField < 1 || x.Estimate.SEField < 1 {
		return invalid("manifest.extract")
	}
	requires := false
	for _, pattern := range x.Block.Require {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return invalid("manifest.extract.block.require")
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
	if !slices.Contains(made, decl.Output) || !slices.Contains(made, x.Block.File) {
		return invalid("manifest.steps.outputs")
	}
	return nil
}

var sha256Text = regexp.MustCompile(`^[0-9a-f]{64}$`)

func digest(s string) bool { return sha256Text.MatchString(s) }

// Uncovered lists the terms that would tell the mechanisms apart and that the
// analysis does not report.
func (a Analysis) Uncovered(r Reading) []string {
	reported, out := []string{a.Primary.Contrast.Term}, []string{}
	for _, c := range a.Comparisons {
		reported = append(reported, c.Contrast.Term)
	}
	for _, o := range r.Observations {
		if o.Kind == "differs" && !slices.ContainsFunc(o.Terms, func(t string) bool { return slices.Contains(reported, t) }) {
			out = append(out, o.Terms[0])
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
	given := map[string]string{}
	for _, x := range inputs {
		if !digest(x.SHA256) || given[x.Path] != "" {
			return nil, invalid("inputs." + x.Path)
		}
		given[x.Path] = x.SHA256
	}
	d := json.NewDecoder(bytes.NewReader(a.Manifest))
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
