package baseline

import (
	"errors"
	"fmt"
	"math/big"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	namePattern   = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")
	hashPattern   = regexp.MustCompile("^[a-f0-9]{64}$")
	numberPattern = regexp.MustCompile("^[+-]?([0-9]+(\\.[0-9]*)?|\\.[0-9]+)([eE][+-]?[0-9]+)?$")
)

func decimal(s string) *big.Rat {
	if !numberPattern.MatchString(s) {
		return nil
	}
	n, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil
	}
	return n
}

func tolerance(s string) bool { n := decimal(s); return n != nil && n.Sign() >= 0 }
func invalid(reason string, paths ...string) *Refusal {
	return &Refusal{"invalid_manifest", reason, paths}
}

func conflict(reason string, paths ...string) *Refusal {
	return &Refusal{"path_conflict", reason, paths}
}

func metadata(s string) bool { return s == ".DS_Store" || strings.HasPrefix(s, "._") }
func cleanFile(p string) (string, bool) {
	if path.IsAbs(p) || strings.ContainsAny(p, "\\\x00") {
		return "", false
	}
	for segment := range strings.SplitSeq(p, "/") {
		if segment == ".." || metadata(segment) {
			return "", false
		}
	}
	name := path.Clean(p)
	return name, name != "."
}

func validWorkdir(dir string, files map[string]bool) bool {
	if dir == "." {
		return true
	}
	p, ok := cleanFile(dir)
	if !ok {
		return false
	}
	for file := range files {
		if strings.HasPrefix(file, p+"/") {
			return true
		}
	}
	return false
}

func validArgv(argv []string, dir string, original bool) bool {
	if len(argv) == 0 || argv[0] == "" || (!path.IsAbs(argv[0]) && strings.Contains(argv[0], "/")) {
		return false
	}
	for i, arg := range argv {
		if strings.ContainsRune(arg, 0) {
			return false
		}
		if !original || i == 0 {
			continue
		}
		if strings.HasPrefix(arg, "-") {
			if _, v, ok := strings.Cut(arg, "="); ok {
				arg = v
			}
		}
		if path.IsAbs(arg) || !filepath.IsLocal(path.Join(dir, arg)) {
			return false
		}
	}
	return true
}

func validTimeout(seconds int) bool {
	return seconds > 0 && int64(seconds) <= int64((1<<63-1)/time.Second)
}

func validName(seen map[string]bool, name string) bool {
	key := strings.ToLower(name)
	if !namePattern.MatchString(name) || seen[key] {
		return false
	}
	seen[key] = true
	return true
}

func (s Step) products() []string {
	if s.Stdout == nil {
		return s.Outputs
	}
	return append([]string{*s.Stdout}, s.Outputs...)
}

// Normalize declared paths once. References to a declaration (e.g. the
// extract block) are checked separately and do not count as more files.
type declarations struct {
	root     *os.Root
	files    map[string]bool
	products map[string]string
	paths    map[string]string
}

func (d *declarations) add(p *string, field string) *Refusal {
	name, ok := cleanFile(*p)
	if !ok {
		return invalid(field+": invalid path", *p)
	}
	// A comparison reuses the static rules on the archived manifest.
	// Only run and digest have a live study root to check.
	if d.root != nil {
		if _, err := sourcePath(d.root, name); errors.Is(err, errEscape) {
			return invalid(field+": symlink outside study", *p)
		}
	}
	key := strings.ToUpper(name)
	if prev, ok := d.paths[key]; ok {
		return conflict(field+": duplicate path", prev, name)
	}
	d.paths[key] = name
	*p = name
	return nil
}

func (d *declarations) checkAncestors() *Refusal {
	for key, name := range d.paths {
		for p := path.Dir(key); p != "."; p = path.Dir(p) {
			if prev, ok := d.paths[p]; ok {
				return conflict("file is also a directory", prev, name)
			}
		}
	}
	return nil
}

func validate(m *Manifest, root *os.Root) *Refusal {
	if m.Schema != "ariadne.baseline/v1" {
		return invalid("schema: unsupported version")
	}
	if m.Confirmation != nil {
		if strings.TrimSpace(m.Confirmation.By) == "" {
			return invalid("confirmation.by: empty")
		}
		if !hashPattern.MatchString(m.Confirmation.Digest) {
			return invalid("confirmation.digest: expected lowercase sha256")
		}
	}
	if m.Reference.Kind == "transcribed" {
		if m.Tolerance != nil {
			return invalid("$.tolerance: expected null for transcribed reference")
		}
	} else if m.Tolerance == nil {
		return invalid("$.tolerance: expected object")
	} else if !tolerance(m.Tolerance.EstimateAbs) || !tolerance(m.Tolerance.SEAbs) || !tolerance(m.Tolerance.BlockAbs) {
		return invalid("tolerance: expected nonnegative decimal strings")
	}
	d := declarations{root, map[string]bool{}, map[string]string{}, map[string]string{}}
	for i := range m.Files {
		item := &m.Files[i]
		field := fmt.Sprintf("files[%d]", i)
		if err := d.add(&item.Path, field+".path"); err != nil {
			return err
		}
		if !slices.Contains([]string{"script", "input", "support"}, item.Role) || !hashPattern.MatchString(item.SHA256) || item.Rows != nil && item.Rows.Format != "csv" {
			return invalid(field+": invalid role, sha256 or rows", item.Path)
		}
		d.files[item.Path] = true
	}
	names, probes := map[string]bool{}, map[string]bool{}
	for i, p := range m.EnvProbes {
		if !validName(names, p.Name) {
			return conflict("invalid or duplicate probe name", p.Name)
		}
		if !validArgv(p.Argv, ".", false) || !validTimeout(p.TimeoutSeconds) {
			return invalid(fmt.Sprintf("env_probes[%d]: invalid argv or timeout_seconds", i))
		}
		probes[p.Name] = true
	}
	if len(m.Steps) == 0 && m.Reference.Kind != "transcribed" {
		return invalid("steps: expected one original")
	}
	names = map[string]bool{}
	for i := range m.Steps {
		s := &m.Steps[i]
		at := fmt.Sprintf("steps[%d]", i)
		if !validName(names, s.Name) {
			return conflict(at+": invalid or duplicate step name", s.Name)
		}
		if i == 0 && s.Role != "original" || i != 0 && s.Role != "adapter" {
			return invalid(at + ".role: expected one original followed by adapters")
		}
		if !validWorkdir(s.Workdir, d.files) {
			return invalid(at+".workdir: expected ancestor of registered file", s.Workdir)
		}
		s.Workdir = path.Clean(s.Workdir)
		if !validTimeout(s.TimeoutSeconds) || len(s.Pipeline) == 0 {
			return invalid(at + ": invalid timeout_seconds or empty pipeline")
		}
		for j, argv := range s.Pipeline {
			if !validArgv(argv, s.Workdir, i == 0) {
				return invalid(fmt.Sprintf("%s.pipeline[%d]: invalid argv", at, j))
			}
		}
		if s.Stdout != nil {
			if err := d.add(s.Stdout, at+".stdout"); err != nil {
				return err
			}
		}
		for j := range s.Outputs {
			if err := d.add(&s.Outputs[j], at+".outputs"); err != nil {
				return err
			}
		}
		for _, p := range s.products() {
			d.products[p] = s.Role
		}
	}
	if err := d.checkAncestors(); err != nil {
		return err
	}
	if err := d.reference(m, probes); err != nil {
		return err
	}
	if err := d.checkAncestors(); err != nil {
		return err
	}
	if m.Extract != nil {
		return d.extract(m.Extract)
	}
	return nil
}

// origins names what stands in for a reference.
func (m *Manifest) origins() []string {
	var out []string
	if m.Derivation != nil {
		out = append(out, "derivation")
	}
	if m.Simulated != nil {
		out = append(out, "simulated")
	}
	return out
}

func (s *Simulation) valid() bool {
	p := s.Plan
	return p.Study.ID != "" && p.Kind == "simulation" && p.ID != "" && p.Version > 0 && hashPattern.MatchString(p.SHA256) &&
		s.Scenario != "" && s.Rep > 0
}

func (d *declarations) reference(m *Manifest, probes map[string]bool) *Refusal {
	r := &m.Reference
	if m.Derivation != nil && m.Derivation.CodeChange != nil {
		c := m.Derivation.CodeChange
		if !namePattern.MatchString(c.ID) || !hashPattern.MatchString(c.SHA256) {
			return invalid("derivation.code_change")
		}
	}
	if err := replaced(m); err != nil {
		return err
	}
	if s := m.Simulated; s != nil && !s.valid() {
		return invalid("simulated")
	}
	origins := m.origins()
	if len(origins) > 1 {
		return invalid(strings.Join(origins, ", ") + ": expected at most one")
	}
	if len(origins) == 1 && r.Kind != "none" {
		return invalid(origins[0] + " requires reference.kind none")
	}
	switch r.Kind {
	case "none":
		if len(origins) == 0 || m.Extract == nil || r.Values != nil || r.Image != nil || r.Spec != nil || r.SampleFile != nil || len(r.Files)+len(r.Commands)+len(r.FileSHA256)+len(r.Env) > 0 {
			return invalid("reference.kind none requires derived manifest without reference data")
		}
	case "transcribed":
		if m.Extract != nil || len(r.Files)+len(r.Commands)+len(r.FileSHA256)+len(r.Env) > 0 || r.SampleFile != nil {
			return invalid("reference: invalid transcribed fields")
		}
		v := r.Values
		if v == nil || decimal(v.Estimate) == nil || v.SE != nil && decimal(*v.SE) == nil || v.N != nil && decimal(*v.N) == nil {
			return invalid("reference.values: invalid decimal")
		}
		if r.Image != nil {
			return d.add(r.Image, "reference.image")
		}
	case "output":
		if m.Extract == nil || r.Values != nil || r.Image != nil {
			return invalid("reference: output requires extract and no values or image")
		}
		normalized := map[string]string{}
		for k, p := range r.Files {
			name, ok := cleanFile(k)
			if !ok || d.products[name] == "" || normalized[name] != "" {
				return invalid("reference.files: unknown or duplicate product", k)
			}
			if err := d.add(&p, "reference.files"); err != nil {
				return err
			}
			normalized[name] = p
		}
		r.Files = normalized
		if r.SampleFile != nil {
			if err := d.add(r.SampleFile, "reference.sample_file"); err != nil {
				return err
			}
		}
		for k, c := range r.Commands {
			if k != m.Steps[0].Name || len(c.Pipeline) == 0 || !validWorkdir(c.Workdir, d.files) {
				return invalid("reference.commands: invalid original command", k)
			}
			for _, argv := range c.Pipeline {
				if !validArgv(argv, c.Workdir, true) {
					return invalid("reference.commands: invalid argv", k)
				}
			}
		}
		hashes := map[string]string{}
		for k, h := range r.FileSHA256 {
			p, ok := cleanFile(k)
			if !ok || !d.files[p] || !hashPattern.MatchString(h) || hashes[p] != "" {
				return invalid("reference.file_sha256: invalid file or hash", k)
			}
			hashes[p] = h
		}
		r.FileSHA256 = hashes
		for k := range r.Env {
			if !probes[k] {
				return invalid("reference.env: unknown probe", k)
			}
		}
	default:
		return invalid("reference.kind: expected output or transcribed")
	}
	return nil
}

func (d *declarations) extract(x *Extract) *Refusal {
	b := &x.Block
	p, ok := cleanFile(b.File)
	if !ok || d.products[p] != "original" {
		return invalid("extract.block.file: expected original product", b.File)
	}
	b.File = p
	if b.StartOccurrence < 1 || x.N.Occurrence < 1 || x.N.Field < 1 {
		return invalid("extract.block or extract.n: invalid occurrence or field")
	}
	e := x.Estimate
	if e.Occurrence < 1 || e.TermField < 1 || e.EstimateField < 1 || e.SEField < 1 || e.TermField == e.EstimateField || e.TermField == e.SEField || e.EstimateField == e.SEField {
		return invalid("extract.estimate: expected positive occurrence and distinct positive fields")
	}
	patterns := append([]string{b.Start, b.End, x.N.Line}, b.Require...)
	names := map[string]bool{}
	for i, f := range x.Fit {
		if !validName(names, f.Name) {
			return conflict("invalid or duplicate fit name", f.Name)
		}
		if f.Field < 1 || f.Occurrence < 1 || !tolerance(f.ToleranceAbs) {
			return invalid(fmt.Sprintf("extract.fit[%d]: invalid field, occurrence or tolerance", i))
		}
		patterns = append(patterns, f.Line)
	}
	for _, pattern := range patterns {
		if _, err := regexp.Compile(pattern); err != nil {
			return invalid("extract: " + err.Error())
		}
	}
	if s := x.Sample; s != nil {
		p, ok = cleanFile(s.File)
		if !ok || d.products[p] != "original" {
			return invalid("extract.sample.file: expected original product", s.File)
		}
		s.File = p
		if len(s.KeyCols) == 0 {
			return invalid("extract.sample.key_cols: empty")
		}
		keys := map[string]bool{}
		for _, k := range s.KeyCols {
			if k == "" || keys[k] {
				return invalid("extract.sample.key_cols: empty or duplicate column")
			}
			keys[k] = true
		}
	}
	return nil
}

// replaced checks that a derived manifest registers what it says it replaced,
// and that it changed nothing else on purpose.
func replaced(m *Manifest) *Refusal {
	x := m.Derivation
	if x == nil {
		return nil
	}
	inputs := slices.ContainsFunc(x.Changes, func(c LeverChange) bool { return c.Lever == "inputs" })
	if inputs != (len(x.Replace) > 0) || inputs && len(x.Changes) != 1 {
		return invalid("derivation.replace: changes do not match")
	}
	for i, r := range x.Replace {
		at := fmt.Sprintf("derivation.replace[%d]", i)
		if i > 0 && x.Replace[i-1].Path >= r.Path {
			return invalid(at+".path: order", r.Path)
		}
		if r.Role != "input" && r.Role != "script" || !hashPattern.MatchString(r.OldSHA256) {
			return invalid(at, r.Path)
		}
		if !slices.ContainsFunc(m.Files, func(f Source) bool { return f.Path == r.Path && f.Role == r.Role && f.SHA256 == r.SHA256 }) {
			return invalid(at+": files differ", r.Path)
		}
	}
	return nil
}
