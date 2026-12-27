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
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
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

func (c Comparison) check(run estmodel.Settings) bool {
	switch {
	case c.Outcome != run.Outcome, !slices.Contains(run.Terms, c.Contrast.Term), c.Sides != 1 && c.Sides != 2:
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
	// What is left out must not pass for the first step or for no weights. The
	// archive reads a null in the same way, so its reader has the last word.
	decl := estmodel.Declaration{Stage: estmodel.Stage{Step: -1, Stage: -1}, Base: estmodel.Settings{Weights: ""}}
	var whole struct {
		estmodel.Declaration
		Groupchecks json.RawMessage `json:"groupchecks"`
	}
	if fs.Decode(a.Decl, &whole) != nil {
		return invalid("decl")
	}
	if _, err := contrast.DecodeUnique(a.Decl, &decl); err != nil {
		return invalid("decl")
	}
	m, err := a.template()
	if err != nil {
		return err
	}
	run, err := declared(decl, m)
	if err != nil {
		return err
	}
	if _, err = estmodel.GroupChecks(a.Decl, decl); err != nil {
		return invalid("decl.groupchecks")
	}
	if !a.Primary.check(run) {
		return invalid("primary")
	}
	ids := []string{}
	for _, c := range a.Comparisons {
		ids = append(ids, c.ID)
		if !c.check(run) {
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

// declared gives the settings that the model runs with. It checks what the archive
// would refuse of a declaration once the model has run, as far as that shows
// without a run.
func declared(d estmodel.Declaration, m baseline.Manifest) (estmodel.Settings, error) {
	none := estmodel.Settings{}
	switch {
	case d.Schema != "ariadne.model-decl/v1":
		return none, invalid("decl.schema")
	case d.Stage.Step < 0 || d.Stage.Step >= len(m.Steps) || d.Stage.Stage < 0 || d.Stage.Stage >= len(m.Steps[d.Stage.Step].Pipeline):
		return none, invalid("decl.stage")
	}
	// An option that is never used is part of the declaration as well.
	for _, flag := range slices.Sorted(maps.Keys(d.Flags)) {
		for value := range d.Flags[flag] {
			if !apply(&estmodel.Settings{}, flag, value, d.Flags[flag][value]) {
				return none, invalid("decl.flags." + flag)
			}
		}
		if estmodel.Field(flag) == "" || len(d.Flags[flag]) == 0 {
			return none, invalid("decl.flags." + flag)
		}
	}
	run, err := commanded(d, m)
	if err != nil {
		return none, err
	}
	if err = effective(d, run); err != nil {
		return none, err
	}
	for _, name := range slices.Sorted(maps.Keys(d.Engines)) {
		if !bound(d.Engines[name], m) {
			return none, invalid("decl.engines." + name)
		}
		for _, other := range slices.Sorted(maps.Keys(d.Engines)) {
			if o := d.Engines[other]; other < name && (o.Probe == d.Engines[name].Probe || slices.Equal(o.Argv, d.Engines[name].Argv)) {
				return none, invalid("decl.engines." + name)
			}
		}
	}
	return run, nil
}

// effective checks the settings that the model really has, wherever they come
// from. Two terms that nobody can tell apart would be one, which the archive does
// not notice.
func effective(d estmodel.Declaration, run estmodel.Settings) error {
	weight, named := run.Weights.(string)
	_, weighted := d.Variables[weight]
	_, known := d.Engines[run.Engine]
	switch {
	case blank(run.Outcome) || len(run.Terms) == 0 || run.Sample == "" || run.Inference.SEType == "" || run.Products == "":
		return invalid("decl.base")
	case !distinct(run.Terms):
		return invalid("decl.base.terms")
	case run.Weights != nil && !(named && weight != "" && weighted):
		return invalid("decl.base.weights")
	case run.Engine == "" || !known:
		return invalid("decl.base.engine")
	}
	return nil
}

// apply changes the one setting that a flag stands for. The archive reads a patch
// by the same rules, which it keeps to itself.
func apply(s *estmodel.Settings, flag, value string, p estmodel.Patch) bool {
	field := estmodel.Field(flag)
	raw, ok := p[field]
	if value == "" || len(p) != 1 || !ok || string(raw) == "null" {
		return false
	}
	name := value
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	switch field {
	case "terms":
		s.Terms = nil // the declaration keeps its own list
		return d.Decode(&s.Terms) == nil
	case "sample":
		return d.Decode(&s.Sample) == nil
	case "inference":
		s.Inference = estmodel.Inference{}
		_, err := contrast.DecodeUnique(raw, &estmodel.Inference{}) // one spelling of each name
		return err == nil && d.Decode(&s.Inference) == nil
	case "engine":
		return d.Decode(&s.Engine) == nil
	case "products":
		return d.Decode(&s.Products) == nil
	}
	return d.Decode(&name) == nil && name == value && (field == "groupcheck" || one(name, "sample", "spec"))
}

// commanded applies the flags that the command of the model carries.
func commanded(d estmodel.Declaration, m baseline.Manifest) (estmodel.Settings, error) {
	s, used := d.Base, map[string]bool{}
	// Its levers may allow more flags, which only the archive can read.
	levers := slices.ContainsFunc(m.Files, func(f baseline.Source) bool { return f.Role == "support" && f.Path == "levers.json" })
	for i, step := range m.Steps {
		for j, argv := range step.Pipeline {
			for len(argv) > 0 {
				flag, value, width := option(argv)
				argv = argv[width:]
				if flag == "" {
					continue
				}
				options, ok := d.Flags[flag]
				if d.Stage != (estmodel.Stage{Step: i, Stage: j}) {
					// A command may take the start of a flag for the whole of it.
					if slices.ContainsFunc(slices.Collect(maps.Keys(d.Flags)), func(name string) bool { return strings.HasPrefix(name, flag) }) {
						return s, invalid("decl.command." + flag)
					}
					continue
				}
				if !ok && levers {
					continue
				}
				if used[flag] || !apply(&s, flag, value, options[value]) {
					return s, invalid("decl.command." + flag)
				}
				used[flag] = true
			}
		}
	}
	return s, nil
}

// option reads one argument, or a long option with its value.
func option(argv []string) (name, value string, width int) {
	if !strings.HasPrefix(argv[0], "--") {
		return "", "", 1
	}
	name, value, joined := strings.Cut(argv[0], "=")
	if joined || len(argv) < 2 || strings.HasPrefix(argv[1], "--") {
		return name, value, 1
	}
	return name, argv[1], 2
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
	if d.Decode(&m) != nil {
		return nil, invalid("manifest")
	}
	files, _ := m["files"].([]any)
	for _, x := range files {
		f, _ := x.(map[string]any)
		if f["role"] != "input" {
			continue
		}
		path, _ := f["path"].(string)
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
