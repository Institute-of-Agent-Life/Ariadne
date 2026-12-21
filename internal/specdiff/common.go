package specdiff

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

type input struct {
	Evidence
	manifest    baseline.Manifest
	study       Study
	files       map[string]map[string]string
	rows        map[string]rawInput
	lineage     []byte
	model       *estmodel.Model
	modelFailed bool
	audit       *audit.Result
}
type rawInput struct {
	SHA256 string `json:"sha256"`
	Rows   *int64 `json:"rows"`
	Reason string `json:"reason,omitempty"`
}

// Row counts are descriptive. Match P01's CSV reader, including its
// treatment of blank lines, independently of sample membership parsing.
func inputInfo(v *baseline.VerifiedRun, f baseline.FileRecord) rawInput {
	info := rawInput{SHA256: f.SHA256, Rows: f.Rows}
	if info.Rows != nil {
		return info
	}
	if !strings.EqualFold(filepath.Ext(f.Path), ".csv") {
		info.Reason = "not_registered"
		return info
	}
	info.Reason = "unreadable_csv"
	data, err := v.Evidence("evidence/files/" + f.Path)
	if err != nil {
		return info
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.ReuseRecord = true
	if _, err = r.Read(); err != nil {
		return info
	}
	var n int64
	for {
		_, err = r.Read()
		if err == io.EOF {
			info.Rows = &n
			info.Reason = ""
			return info
		}
		if err != nil {
			return info
		}
		n++
	}
}

func digest(x any) string {
	b, e := json.Marshal(x)
	if e != nil {
		return ""
	}
	return estmodel.SHA(b)
}

func load(runs, work string, ids []string, schema string) ([]*input, error) {
	out := make([]*input, len(ids))
	for i, id := range ids {
		x, e := readRun(runs, work, id, schema == EnginesSchema)
		if e != nil {
			return nil, e
		}
		out[i] = x
	}
	return out, nil
}

func readRun(runs, work, id string, withRows bool) (*input, error) {
	v, e := estmodel.Archive(runs, id)
	if e != nil {
		return nil, e
	}
	defer v.Close()
	paths := lineage.Open(filepath.Join(runs, id))
	if e = verifyDerived(runs, work, v, paths); e != nil {
		return nil, e
	}
	x := &input{manifest: v.Manifest, files: map[string]map[string]string{"input": {}, "script": {}, "support": {}}, rows: map[string]rawInput{}}
	x.Evidence = Evidence{Run: id, RunSHA256: v.RunSHA256(), Derivation: v.Record.Derivation, Status: OK}
	if d := paths.Declaration; d != nil {
		x.study = Study{d.Study.ID, d.Synthetic}
	}
	for _, f := range v.Manifest.Files {
		if x.files[f.Role] == nil {
			continue
		}
		x.files[f.Role][f.Path] = f.SHA256
		if f.Role == "support" && strings.HasSuffix(f.Path, ".lineage.json") {
			x.LineageSHA256 = f.SHA256
			raw, e := estmodel.File(v, f.Role, f.Path)
			if e != nil {
				return nil, e
			}
			x.lineage = normalizedLineage(raw, paths.Declaration, x.Derivation)
		}
	}
	for _, f := range v.Record.Files {
		if x.files[f.Role][f.Path] != f.SHA256 {
			return nil, fail("precondition", f.Role+"."+f.Path)
		}
		if withRows && f.Role == "input" {
			x.rows[f.Path] = inputInfo(v, f)
		}
	}
	if len(v.Manifest.Files) != len(v.Record.Files) {
		return nil, fail("precondition", "files")
	}
	x.model, e = estmodel.Check(v)
	x.ModelSHA256 = x.model.ModelSHA256
	if e != nil {
		x.Status = Invalid
		x.modelFailed = true
		x.Fields = e.(*estmodel.Error).Fields
		// Check publishes keys only after the declaration, command and P01
		// sample pass. A report error cannot invalidate that independent evidence.
		if len(x.model.Keys) == 0 {
			return x, nil
		}
	}
	if x.study.ID == "" {
		return nil, fail("precondition", "study.id")
	}
	x.audit = audit.Inspect(v, x.model, paths)
	x.AuditSHA256 = digest(x.audit)
	if x.modelFailed || !x.audit.OK() {
		x.Status = Invalid
		x.Audit = x.audit
		for _, check := range x.audit.Checks {
			for _, item := range check.Items {
				path := "checks." + string(check.Kind) + "." + item.Reason
				if item.Key != "" {
					path += "." + item.Key
				}
				if item.Variable != "" {
					path += "." + item.Variable
				}
				x.Fields = append(x.Fields, path)
			}
		}
	}
	return x, nil
}

// Remove only the branch value and the exact P03 suffix on cleaning labels.
// Preserve all other bytes, including unknown fields and formatting.
func normalizedLineage(raw []byte, d *lineage.Declaration, x *baseline.Derivation) []byte {
	if d == nil {
		return raw
	}
	var suffix string
	if x != nil {
		b, _ := json.Marshal(x.Changes)
		suffix = "；派生：" + string(b)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	var out bytes.Buffer
	last := 0
	var visit func(string)
	visit = func(path string) {
		tok, e := dec.Token()
		if e != nil {
			return
		}
		switch tok {
		case json.Delim('{'):
			for dec.More() {
				name, _ := dec.Token()
				child := path + "." + name.(string)
				if child == ".branch" || strings.HasPrefix(child, ".flow.nodes[") && strings.HasSuffix(child, "].label") && suffix != "" {
					var value json.RawMessage
					if dec.Decode(&value) != nil {
						return
					}
					end := int(dec.InputOffset())
					if child == ".branch" {
						out.Write(raw[last : end-len(value)])
						out.WriteString("null")
						last = end
					} else {
						var i int
						var label string
						if _, e := fmt.Sscanf(child, ".flow.nodes[%d].label", &i); e == nil && i >= 0 && i < len(d.Flow.Nodes) && d.Flow.Nodes[i].Kind == "cleaning" && json.Unmarshal(value, &label) == nil && strings.HasSuffix(label, suffix) {
							b, _ := json.Marshal(strings.TrimSuffix(label, suffix))
							out.Write(raw[last : end-len(value)])
							out.Write(b)
							last = end
						}
					}
				} else {
					visit(child)
				}
			}
			dec.Token()
		case json.Delim('['):
			for i := 0; dec.More(); i++ {
				visit(fmt.Sprintf("%s[%d]", path, i))
			}
			dec.Token()
		}
	}
	visit("")
	out.Write(raw[last:])
	return out.Bytes()
}

func header[Q any](schema string, q Q, requested *Tolerance, xs []*input) (Header[Q], error) {
	h := Header[Q]{Schema: schema, Study: xs[0].study, Request: q, RequestSHA256: digest(q)}
	for _, x := range xs {
		h.Evidence = append(h.Evidence, x.Evidence)
	}
	for _, x := range xs {
		t := x.manifest.Tolerance
		if t == nil {
			return h, fail("precondition", "tolerance")
		}
		if h.Tolerance.EstimateAbs == "" || within(t.EstimateAbs, "0", h.Tolerance.EstimateAbs) {
			h.Tolerance.EstimateAbs = t.EstimateAbs
		}
		if h.Tolerance.SEAbs == "" || within(t.SEAbs, "0", h.Tolerance.SEAbs) {
			h.Tolerance.SEAbs = t.SEAbs
		}
	}
	if requested != nil {
		tighter := func(value, limit string) bool { return within("0", "0", value) && within(value, "0", limit) }
		if !tighter(requested.EstimateAbs, h.Tolerance.EstimateAbs) {
			return h, fail("precondition", "tolerance.estimate_abs")
		}
		if !tighter(requested.SEAbs, h.Tolerance.SEAbs) {
			return h, fail("precondition", "tolerance.se_abs")
		}
		h.Tolerance = *requested
	}
	return h, nil
}

func within[A, B ~string](a A, b B, limit string) bool {
	ok, e := baseline.WithinTolerance(string(a), string(b), limit)
	return e == nil && ok
}

func studyDiff(a, b Study) []string {
	var paths []string
	if a.ID != b.ID {
		paths = append(paths, "study.id")
	}
	if a.Synthetic != b.Synthetic {
		paths = append(paths, "study.synthetic")
	}
	return paths
}

func names[V any](a, b map[string]V) []string {
	keys := slices.Collect(maps.Keys(a))
	keys = slices.AppendSeq(keys, maps.Keys(b))
	slices.Sort(keys)
	return slices.Compact(keys)
}
func (x *input) engineFiles() map[string]string {
	files := map[string]string{}
	for _, name := range x.model.Declaration.Engines[x.model.Expected.Engine].Files {
		files[name] = x.files["script"][name]
	}
	return files
}

// prerequisites compares structure separately from allowed model switches.
// Missing optional outputs are diagnosed by the model/audit checks.
func prerequisites(a, b *input, engines bool) []string {
	diff := studyDiff(a.study, b.study)
	m, n := a.manifest, b.manifest
	if m.Target != n.Target {
		diff = append(diff, "target")
	}
	if !reflect.DeepEqual(m.Extract, n.Extract) {
		diff = append(diff, "extract")
	}
	allowed := map[string]string{}
	if engines {
		maps.Copy(allowed, a.engineFiles())
		maps.Copy(allowed, b.engineFiles())
	}
	for _, role := range []string{"input", "script", "support"} {
		if engines && role == "input" {
			continue
		}
		u, v := a.files[role], b.files[role]
		for _, file := range names(u, v) {
			if u[file] == v[file] {
				continue
			}
			if role == "script" && allowed[file] != "" {
				continue
			}
			if role == "support" && strings.HasSuffix(file, ".lineage.json") && (a.Derivation != nil || b.Derivation != nil) && u[file] != "" && v[file] != "" && bytes.Equal(a.lineage, b.lineage) {
				continue
			}
			diff = append(diff, role+"."+file+".sha256")
		}
	}
	if len(m.Steps) != len(n.Steps) {
		return append(diff, "steps.length")
	}
	for i, s := range m.Steps {
		t := n.Steps[i]
		path := fmt.Sprintf("steps[%d]", i)
		if s.Workdir != t.Workdir {
			diff = append(diff, path+".workdir")
		}
		if s.Name != t.Name || s.Role != t.Role || !reflect.DeepEqual(s.Stdout, t.Stdout) || len(s.Pipeline) != len(t.Pipeline) {
			diff = append(diff, path+".pipeline")
			continue
		}
		for j, argv := range s.Pipeline {
			other := t.Pipeline[j]
			if (estmodel.Stage{Step: i, Stage: j}) == a.model.Declaration.Stage && a.model.Declaration.Stage == b.model.Declaration.Stage && a.model.FixedArgs != nil && b.model.FixedArgs != nil {
				argv, other = a.model.FixedArgs, b.model.FixedArgs
			}
			if !slices.Equal(argv, other) {
				diff = append(diff, fmt.Sprintf("%s.pipeline[%d]", path, j))
			}
		}
	}
	return diff
}

func changed(a, b *input) []string {
	var diff []string
	for _, k := range names(a.model.Flags, b.model.Flags) {
		if a.model.Flags[k] != b.model.Flags[k] {
			diff = append(diff, k)
		}
	}
	return diff
}
func switches(a, b *input, flag string) []string {
	var diff []string
	if flags := changed(a, b); !slices.Equal(flags, []string{flag}) {
		for _, k := range flags {
			if k != flag {
				diff = append(diff, "argv."+k)
			}
		}
		if !slices.Contains(flags, flag) {
			diff = append(diff, "argv."+flag)
		}
	}
	if flag != "--joint" && (a.model.Flags["--joint"] != "" || b.model.Flags["--joint"] != "") {
		diff = append(diff, "argv.--joint")
	}
	x, y := a.model.Expected, b.model.Expected
	if flag != "--joint" && reflect.DeepEqual(x, y) {
		diff = append(diff, "expected."+estmodel.Field(flag))
	}
	switch flag {
	case "--spec":
		x.Terms = y.Terms
	case "--sample":
		x.Sample = y.Sample
	case "--vcov":
		x.Inference = y.Inference
	case "--products":
		x.Products = y.Products
	case "--engine":
		x.Engine = y.Engine
	}
	if !reflect.DeepEqual(x, y) {
		diff = append(diff, "expected")
	}
	return diff
}

func sampleMismatch(xs []*input) error {
	var fields []string
	for _, x := range xs {
		if x.audit == nil {
			continue
		}
		for _, check := range x.audit.Checks {
			if check.Kind != audit.List {
				continue
			}
			for _, item := range check.Items {
				if item.Reason == "sample_mismatch" {
					fields = append(fields, "checks.list.sample_mismatch."+item.Key)
				}
			}
		}
	}
	if len(fields) == 0 {
		return nil
	}
	slices.Sort(fields)
	return fail("sample_mismatch", slices.Compact(fields)...)
}
