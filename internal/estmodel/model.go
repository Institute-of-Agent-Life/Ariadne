package estmodel

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
)

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,199}$`)

// Archive accepts a portable id only. All subsequent reads use the P01 inventory.
func Archive(runs, run string) (*baseline.VerifiedRun, error) {
	if runs == "" || !identifier.MatchString(run) {
		return nil, mismatch("run")
	}
	if info, e := os.Lstat(runs); e != nil || !info.IsDir() {
		return nil, mismatch("runs")
	}
	if info, e := os.Lstat(filepath.Join(runs, run)); e != nil || !info.IsDir() {
		return nil, mismatch("run_sha256")
	}
	v, e := baseline.OpenVerified(filepath.Join(runs, run))
	if e != nil {
		return nil, mismatch("run_sha256")
	}
	return v, nil
}

func SHA(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// File checks both the role and the content hash, including for report outputs.
func File(v *baseline.VerifiedRun, role, name string) ([]byte, error) {
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\\x00") {
		return nil, mismatch(role + ".path")
	}
	path := "evidence/files/" + name
	hash := ""
	if role == "output" {
		path = "outputs/" + name
		for _, o := range v.Record.Outputs {
			if o.Path == name && o.Error == "" {
				hash = o.SHA256
			}
		}
	} else {
		for _, f := range v.Manifest.Files {
			if f.Role == role && f.Path == name {
				hash = f.SHA256
			}
		}
	}
	if hash != "" {
		b, err := v.Evidence(path)
		if err == nil && SHA(b) == hash {
			return b, nil
		}
	}
	return nil, mismatch(role + "." + name)
}

func Open(runs, run string) (*Model, error) {
	v, e := Archive(runs, run)
	if e != nil {
		return nil, e
	}
	defer v.Close()
	m, e := Check(v)
	if e != nil {
		return nil, e
	}
	return m, nil
}

// Check retains partial evidence on failure so comparisons can explain invalid cells.
func Check(v *baseline.VerifiedRun) (*Model, error) {
	r, m := v.Record, v.Manifest
	out := &Model{Run: r.RunID, RunSHA256: v.RunSHA256()}
	// Even a failed execution can have a valid archived command. Retain
	// its role for prerequisite checks without admitting its estimates.
	d, declErr := declaration(v)
	if declErr == nil {
		out.Declaration = d
		out.Expected, out.Flags, out.FixedArgs, declErr = command(v, d)
		for _, file := range r.Outputs {
			if file.Path == d.Output && file.Error == "" {
				out.ModelSHA256 = file.SHA256
			}
		}
	}
	if r.Status != "succeeded" || len(r.EvidenceChanged)+len(r.OriginalsUnchanged) > 0 {
		return out, mismatch("run.status")
	}
	if !reflect.DeepEqual(r.Derivation, m.Derivation) {
		return out, mismatch("derivation")
	}
	if len(m.Steps) != len(r.Steps) {
		return out, mismatch("steps")
	}
	for i, s := range m.Steps {
		actual := r.Steps[i]
		if s.Name != actual.Name || s.Workdir != actual.Workdir || s.Role != actual.Role || len(s.Pipeline) != len(actual.Stages) {
			return out, mismatch(fmt.Sprintf("steps[%d]", i))
		}
		for j, argv := range s.Pipeline {
			if !slices.Equal(argv, actual.Stages[j].Argv) {
				return out, mismatch(fmt.Sprintf("steps[%d].pipeline[%d]", i, j))
			}
		}
	}
	if declErr != nil {
		return out, declErr
	}
	s := out.Expected
	if m.Extract == nil || m.Extract.Sample == nil || len(m.Extract.Sample.KeyCols) != 1 || v.Sample.Reason != "" || len(v.Sample.EmptyKeys) > 0 || v.Sample.Rows <= 0 {
		return out, mismatch("extract.sample")
	}
	if len(v.Sample.Duplicates) > 0 {
		return out, mismatch("sample.duplicates")
	}
	n, err := strconv.Atoi(v.N.Raw)
	if err != nil || v.N.Reason != "" || n != v.Sample.Rows {
		return out, mismatch("sample.n")
	}
	csv, err := v.CSV("outputs/" + m.Extract.Sample.File)
	if err != nil || csv == nil {
		return out, mismatch("extract.sample.file")
	}
	rows, err := csv.ReadAll()
	if err != nil || len(rows) != n+1 {
		return out, mismatch("extract.sample.rows")
	}
	col := slices.Index(rows[0], m.Extract.Sample.KeyCols[0])
	if col < 0 {
		return out, mismatch("extract.sample.key_cols")
	}
	for _, row := range rows[1:] {
		out.Keys = append(out.Keys, row[col])
	}
	slices.Sort(out.Keys)
	b, e := File(v, "output", d.Output)
	if e != nil {
		return out, e
	}
	out.ModelSHA256 = SHA(b)
	tree, err := contrast.DecodeUnique(b, &out.Report)
	if err != nil {
		return out, mismatch("report")
	}
	p := out.Report
	var fields []string
	check := func(ok bool, path string) {
		if !ok && !slices.Contains(fields, path) {
			fields = append(fields, path)
		}
	}
	for _, path := range []string{"weights", "inference.cluster", "inference.estimate", "inference.se", "inference.groups", "inference.df", "inference.conditions", "formula.fixed_effects", "engine.defaults"} {
		node := tree
		for _, part := range strings.Split(path, ".") {
			obj, _ := node.(map[string]any)
			var ok bool
			node, ok = obj[part]
			if !ok {
				check(false, "report."+path)
				break
			}
		}
		if path != "weights" && path != "inference.cluster" && path != "inference.groups" {
			check(node != nil, "report."+path)
		}
	}
	check(p.Schema == "ariadne.model-report/v1", "report.schema")
	check(p.Term == m.Target.Term, "report.term")
	check(p.Formula.Outcome == s.Outcome, "report.formula.outcome")
	check(reflect.DeepEqual(p.Formula.Terms, s.Terms), "report.formula.terms")
	check(reflect.DeepEqual(p.Formula.FixedEffects, s.FixedEffects), "report.formula.fixed_effects")
	check(reflect.DeepEqual(p.Weights, s.Weights), "report.weights")
	check(p.Sample == s.Sample, "report.sample")
	check(p.Products == s.Products, "report.products")
	check(p.N == n, "report.n")
	check(p.Engine.Name == s.Engine, "report.engine.name")
	check(p.Engine.Algorithm != "", "report.engine.algorithm")
	check(p.Engine.Precision != "", "report.engine.precision")
	check(p.Engine.Missing != "", "report.engine.missing")
	if path := probe(v, d.Engines[s.Engine], p.Engine.Version); path != "" {
		check(false, path)
	}
	inf := p.Inference
	check(inf.SEType == s.Inference.SEType, "report.inference.se_type")
	check(reflect.DeepEqual(inf.Cluster, s.Inference.Cluster), "report.inference.cluster")
	check(inf.Level > 0 && inf.Level < 1, "report.inference.level")
	// JSON null silently decodes as numeric zero in a []float64.
	obj, _ := tree.(map[string]any)
	inference, _ := obj["inference"].(map[string]any)
	check(numericPair(inference["ci"]) && Contains(inf.CI, inf.Estimate), "report.inference.ci")
	if p.Joint != nil {
		joint, _ := obj["joint"].(map[string]any)
		if !numericPair(joint["ci"]) {
			p.Joint.CI = nil
		}
	}
	if m.Tolerance == nil {
		return out, mismatch("tolerance")
	}
	check(matches(inf.Estimate, v.Estimate, m.Tolerance.EstimateAbs), "report.inference.estimate")
	check(inf.SE >= 0 && matches(inf.SE, v.SE, m.Tolerance.SEAbs), "report.inference.se")
	if (out.Flags["--joint"] == "") != (p.Joint == nil) {
		check(false, "report.joint")
	}
	if len(fields) > 0 {
		return out, mismatch(fields...)
	}
	return out, nil
}
func numericPair(raw any) bool {
	values, ok := raw.([]any)
	return ok && len(values) == 2 && values[0] != nil && values[1] != nil
}

func Contains(ci []float64, value float64) bool {
	return len(ci) == 2 && ci[0] <= value && value <= ci[1]
}
func matches(value float64, r baseline.Reading, tol string) bool {
	x, e := strconv.ParseFloat(r.Raw, 64)
	t, err := strconv.ParseFloat(tol, 64)
	return r.Reason == "" && e == nil && err == nil && math.Abs(value-x) <= t
}
func probe(v *baseline.VerifiedRun, engine Engine, version string) string {
	path := "env_probes." + engine.Probe
	if len(engine.Argv) == 0 || engine.Probe == "" {
		return "engines.probe"
	}
	var declared bool
	for _, p := range v.Manifest.EnvProbes {
		if p.Name == engine.Probe {
			if declared || !slices.Equal(p.Argv, engine.Argv) {
				return path + ".argv"
			}
			declared = true
		}
	}
	if !declared {
		return path
	}
	for _, p := range v.Record.EnvProbes {
		if p.Name != engine.Probe {
			continue
		}
		program := engine.Argv[0]
		if !slices.Equal(p.Argv, engine.Argv) || p.Program != program && (strings.Contains(program, "/") || filepath.Base(p.Program) != program) {
			return path + ".argv"
		}
		if p.ExitCode == nil || *p.ExitCode != 0 || p.TimedOut || p.Error != "" {
			return path + ".exit"
		}
		b, e := v.Evidence(p.Stdout)
		line := strings.TrimSuffix(string(b), "\n")
		re, err := regexp.Compile(engine.Version)
		if e != nil || err != nil || strings.ContainsAny(line, "\r\n") {
			return path + ".stdout"
		}
		m := re.FindStringSubmatch(line)
		if len(m) < 2 || m[0] != line || m[1] == "" {
			return path + ".stdout"
		}
		if m[1] != version {
			return "report.engine.version"
		}
		return ""
	}
	return path
}
