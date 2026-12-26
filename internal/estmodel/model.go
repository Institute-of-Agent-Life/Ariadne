package estmodel

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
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

// Open checks command, derivation and report consistency within the archive.
// Authorization and quarantine require specdiff.VerifyDerived.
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
	d, e := check(v, false)
	return &d.Model, e
}

func check(v *baseline.VerifiedRun, diagnosis bool) (*Declared, error) {
	r, m := v.Record, v.Manifest
	found := &Declared{Model: Model{Run: r.RunID, RunSHA256: v.RunSHA256()}, State: Estimated}
	out := &found.Model
	// Even a failed execution can have a valid archived command. Retain
	// its role for prerequisite checks without admitting its estimates.
	d, checks, declErr := declaration(v)
	if declErr == nil {
		out.Declaration = d
		out.Expected, out.Flags, out.FixedArgs, declErr = command(v, d)
		if name, ok := out.Flags["--groupcheck"]; ok {
			out.GroupCheck = checks[name]
		}
		for _, file := range r.Outputs {
			if file.Path == d.Output && file.Error == "" {
				out.ModelSHA256 = file.SHA256
			}
		}
	}
	failed := diagnosis && r.Status == "failed"
	if r.Status != "succeeded" && !failed || len(r.EvidenceChanged)+len(r.OriginalsUnchanged) > 0 {
		return found, mismatch("run.status")
	}
	// A failed step ends the run, so the steps after it have no record.
	if len(m.Steps) != len(r.Steps) && !(failed && len(r.Steps) < len(m.Steps)) {
		return found, mismatch("steps")
	}
	for i, actual := range r.Steps {
		s := m.Steps[i]
		if s.Name != actual.Name || s.Workdir != actual.Workdir || s.Role != actual.Role || len(s.Pipeline) != len(actual.Stages) {
			return found, mismatch(fmt.Sprintf("steps[%d]", i))
		}
		for j, argv := range s.Pipeline {
			if !slices.Equal(argv, actual.Stages[j].Argv) {
				return found, mismatch(fmt.Sprintf("steps[%d].pipeline[%d]", i, j))
			}
		}
	}
	if declErr != nil {
		return found, declErr
	}
	s := out.Expected
	if m.Extract == nil || m.Extract.Sample == nil || len(m.Extract.Sample.KeyCols) != 1 || v.Sample.Reason != "" || len(v.Sample.EmptyKeys) > 0 || v.Sample.Rows <= 0 {
		return found, mismatch("extract.sample")
	}
	if len(v.Sample.Duplicates) > 0 {
		return found, mismatch("sample.duplicates")
	}
	n, err := strconv.Atoi(v.N.Raw)
	// Where the estimate is missing its count may be too. A run with an estimate
	// has to give both.
	lenient := diagnosis && lineage.NoEstimate(v)
	if lenient && v.N.Reason != "" {
		n, err = v.Sample.Rows, nil
	}
	if err != nil || v.N.Reason != "" && !lenient || n != v.Sample.Rows {
		return found, mismatch("sample.n")
	}
	csv, err := v.CSV("outputs/" + m.Extract.Sample.File)
	if err != nil || csv == nil {
		return found, mismatch("extract.sample.file")
	}
	rows, err := csv.ReadAll()
	if err != nil || len(rows) != n+1 {
		return found, mismatch("extract.sample.rows")
	}
	col := slices.Index(rows[0], m.Extract.Sample.KeyCols[0])
	if col < 0 {
		return found, mismatch("extract.sample.key_cols")
	}
	for _, row := range rows[1:] {
		out.Keys = append(out.Keys, row[col])
	}
	slices.Sort(out.Keys)
	b, e := File(v, "output", d.Output)
	if e != nil && diagnosis && !produced(v, d.Output) {
		found.State = Missing
		return found, nil
	}
	if e != nil {
		return found, e
	}
	out.ModelSHA256 = SHA(b)
	tree, err := contrast.DecodeUnique(b, &out.Report)
	if err != nil {
		// Recover the precise numeric field even if typed decoding stopped early.
		var raw any
		tree, _ = contrast.DecodeUnique(b, &raw)
		if tree == nil {
			return found, mismatch("report")
		}
	}
	if diagnosis {
		if e = found.state(tree, v); e != nil {
			return found, e
		}
	}
	if fields := reportFields(d, tree, s.Inference.Cluster != nil, found.State != Estimated); len(fields) > 0 {
		return found, mismatch(fields...)
	}
	if err != nil {
		if t, ok := err.(*json.UnmarshalTypeError); ok && t.Field != "" {
			return found, mismatch("report." + t.Field)
		}
		return found, mismatch("report")
	}
	p := out.Report
	var fields []string
	check := func(ok bool, path string) {
		if !ok && !slices.Contains(fields, path) {
			fields = append(fields, path)
		}
	}
	for _, path := range []string{"weights", "inference.cluster", "inference.groups", "inference.conditions", "formula.fixed_effects", "engine.defaults"} {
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
	check(validWeight(d, p.Weights) && reflect.DeepEqual(p.Weights, s.Weights), "report.weights")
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
	level, _ := new(big.Rat).SetString(inf.Level.String())
	check(level != nil && level.Sign() > 0 && level.Cmp(big.NewRat(1, 1)) < 0, "report.inference.level")
	if found.State == Estimated {
		check(Contains(inf.CI, inf.Estimate), "report.inference.ci")
		if m.Tolerance == nil {
			return found, mismatch("tolerance")
		}
		check(diagnosis || matches(inf.Estimate, v.Estimate, m.Tolerance.EstimateAbs), "report.inference.estimate")
		se, _ := new(big.Rat).SetString(inf.SE.String())
		check(se != nil && se.Sign() >= 0 && (diagnosis || matches(inf.SE, v.SE, m.Tolerance.SEAbs)), "report.inference.se")
	} else {
		out.Report.Inference.Estimate, out.Report.Inference.SE, out.Report.Inference.CI = "", "", nil
	}
	if (out.Flags["--joint"] == "") != (p.Joint == nil) {
		check(false, "report.joint")
	}
	if len(fields) > 0 {
		return found, mismatch(fields...)
	}
	return found, nil
}

// JSON decoding into integers accepts null, and json.Number also accepts
// quoted numbers. Check the original tokens before admitting either.
// Without an estimate the fields of one may be absent, but not malformed.
func reportFields(d Declaration, tree any, clustered, unestimated bool) []string {
	var fields []string
	number := func(path string, value any, integer bool) {
		n, ok := value.(json.Number)
		if ok {
			if integer {
				_, err := n.Int64()
				ok = err == nil
			} else {
				_, err := n.Float64()
				ok = err == nil
			}
		}
		if !ok {
			fields = append(fields, "report."+path)
		}
	}
	pair := func(path string, value any) {
		v, _ := value.([]any)
		if len(v) != 2 {
			fields = append(fields, "report."+path)
			return
		}
		for i, n := range v {
			number(fmt.Sprintf("%s[%d]", path, i), n, false)
		}
	}
	obj, _ := tree.(map[string]any)
	number("n", obj["n"], true)
	inf, _ := obj["inference"].(map[string]any)
	for _, name := range []string{"estimate", "se", "df", "level"} {
		if name == "df" && inf[name] == string(Normal) || (name == "estimate" || name == "se") && unestimated && inf[name] == nil {
			continue
		}
		number("inference."+name, inf[name], false)
	}
	if clustered || inf["groups"] != nil {
		number("inference.groups", inf["groups"], true)
	}
	if !unestimated || inf["ci"] != nil {
		pair("inference.ci", inf["ci"])
	}
	if obj["joint"] != nil {
		j, _ := obj["joint"].(map[string]any)
		number("joint.delta", j["delta"], false)
		number("joint.level", j["level"], false)
		pair("joint.ci", j["ci"])
		method, _ := j["method"].(map[string]any)
		for _, name := range []string{"seed", "reps"} {
			number("joint.method."+name, method[name], true)
		}
		cells, _ := j["cells"].([]any)
		if len(cells) != 2 {
			fields = append(fields, "report.joint.cells")
		}
		for i, cell := range cells {
			c, _ := cell.(map[string]any)
			settings, _ := c["settings"].(map[string]any)
			if weight, present := settings["weights"]; !present || !validWeight(d, weight) {
				fields = append(fields, fmt.Sprintf("report.joint.cells[%d].settings.weights", i))
			}
			for _, name := range []string{"estimate", "se", "n"} {
				number(fmt.Sprintf("joint.cells[%d].%s", i, name), c[name], name == "n")
			}
		}
	}
	return fields
}

func Contains(ci []json.Number, value json.Number) bool {
	if len(ci) != 2 {
		return false
	}
	lo, _ := new(big.Rat).SetString(ci[0].String())
	hi, _ := new(big.Rat).SetString(ci[1].String())
	x, _ := new(big.Rat).SetString(value.String())
	return lo != nil && hi != nil && x != nil && lo.Cmp(x) <= 0 && x.Cmp(hi) <= 0
}
func matches(value json.Number, r baseline.Reading, tol string) bool {
	ok, err := baseline.WithinTolerance(value.String(), r.Raw, tol)
	return r.Reason == "" && err == nil && ok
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
