package branch

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

// DataChange is one difference from the base that replaced inputs may cause.
// Input tables are listed by key and column without their cells, which can hold
// raw text. A preview is shared more widely than the data.
type DataChange struct {
	Level   string        `json:"level"` // file, rows, column, input, membership, unit, sample or output
	File    string        `json:"file"`
	Key     string        `json:"key,omitempty"`
	Change  string        `json:"change"` // replaced, added, removed, moved or changed
	Old     string        `json:"old,omitempty"`
	New     string        `json:"new,omitempty"`
	Columns []string      `json:"columns,omitempty"`
	Fields  []FieldChange `json:"fields,omitempty"`
}

// FieldChange is null on the side where the row or the column does not exist.
type FieldChange struct {
	Column string  `json:"column"`
	Old    *string `json:"old"`
	New    *string `json:"new"`
}

const outOfScope = "out_of_scope"

// noEstimate tells the researcher before the authorization that only the three
// tables of the run will be compared with this preview.
const noEstimate = "没有可核对的估计"

// fixed is the single list of what a run with replaced inputs has in common with
// its base. Everything else that differs belongs in the data changes. What a
// derivation always rewrites is put back first, so that it is not reported.
func (b *baseData) fixed(p *Proposal, m baseline.Manifest, files map[string][]byte) ([]string, error) {
	outside := map[string]bool{}
	replaced := map[string]Replace{}
	for _, r := range p.Replace {
		replaced[r.Path] = r
	}
	got := map[string]baseline.Source{}
	for _, f := range m.Files {
		r, ok := replaced[f.Path]
		data, sha := files[f.Path], f.SHA256
		if ok && sha == r.SHA256 && hash(data) == sha {
			f.SHA256 = r.Old
		}
		if f.Path == b.declarationFile && hash(data) == sha {
			var decl lineage.Declaration
			if e := json.Unmarshal(data, &decl); e != nil {
				return nil, e
			}
			decl.Branch = b.decl.Branch
			for i, n := range decl.Flow.Nodes {
				if n.Kind == "cleaning" {
					decl.Flow.Nodes[i].Label = strings.TrimSuffix(n.Label, p.inputNote())
				}
			}
			if canonical(decl) == canonical(b.decl) {
				f.SHA256 = b.LineageSHA256
			}
		}
		got[f.Path] = f
	}
	for _, f := range b.manifest.Files {
		if !reflect.DeepEqual(got[f.Path], f) {
			outside[f.Path] = true
		}
		delete(got, f.Path)
	}
	for name := range got {
		outside[name] = true
	}
	spec := *m.Spec
	spec.Parameters = strings.TrimSuffix(spec.Parameters, p.inputNote())
	old := b.manifest
	for _, x := range []struct {
		name     string
		old, new any
	}{
		{"study", []any{old.Study, old.Synthetic}, []any{m.Study, m.Synthetic}},
		{"target", old.Target, m.Target},
		{"spec", *old.Spec, spec},
		{"steps", old.Steps, m.Steps},
		{"env_probes", old.EnvProbes, m.EnvProbes},
		{"extract", old.Extract, m.Extract},
		{"tolerance", old.Tolerance, m.Tolerance},
	} {
		if canonical(x.old) != canonical(x.new) {
			outside[x.name] = true
		}
	}
	return sorted(outside), nil
}

// foresee compares what the preview is about to run with the base and lists the
// replaced files. It reports whether the preview can start.
func (d *Dispatcher) foresee(p *Proposal, b *baseData, m baseline.Manifest, files map[string][]byte, v *Preview) (bool, error) {
	report, e := d.baseReport(b)
	if errors.Is(e, ErrInvalid) {
		v.Error = e.Error()
		return false, nil
	}
	if e != nil {
		return false, e
	}
	if report == nil {
		v.Note = noEstimate
	}
	if v.Outside, e = b.fixed(p, m, files); e != nil {
		return false, e
	}
	v.Outside = append([]string{}, v.Outside...)
	if len(v.Outside) > 0 {
		v.Error = outOfScope
		return false, nil
	}
	if v.DataChanges, e = b.inputChanges(p); e != nil {
		v.Error = e.Error()
	}
	return e == nil, nil
}

// confine completes the preview after the command. A script may not have
// written to any of the registered files, replaced or not.
func (d *Dispatcher) confine(p *Proposal, b *baseData, dir string, files map[string][]byte, t tables, v *Preview) error {
	for _, name := range sorted(files) {
		data, e := readFile(d.work, dir+"/"+name)
		if e != nil || !bytes.Equal(data, files[name]) {
			v.Outside = append(v.Outside, name)
		}
	}
	v.DataChanges = append(v.DataChanges, b.outputChanges(v.Outputs, t)...)
	for _, x := range b.decl.Exceptions {
		if t["membership"][x.Key] == nil {
			v.Error = fmt.Sprintf("新资料没有声明为例外的记录 %s", x.Key)
		}
	}
	if len(v.Outside) > 0 {
		v.Error = outOfScope
	}
	if v.Error != "" {
		v.Status, v.InScope = "failed", false
	}
	return nil
}

type sheet struct {
	columns []string
	rows    int
	table   table // nil without a declared key
}

func readSheet(raw []byte, key string) (*sheet, error) {
	r := baseline.NewCSVReader(raw)
	if r == nil {
		return nil, ErrInvalid
	}
	s := &sheet{}
	var e error
	if s.columns, e = r.Read(); e != nil {
		return nil, e
	}
	for {
		if _, e = r.Read(); e == io.EOF {
			break
		}
		if e != nil {
			return nil, e
		}
		s.rows++
	}
	if key != "" {
		s.table, e = parseCSV(raw, key)
	}
	return s, e
}

// inputChanges lists the replaced files and, for tables, what differs in them.
func (b *baseData) inputChanges(p *Proposal) (out []DataChange, _ error) {
	for _, r := range p.Replace {
		if r.Old == r.SHA256 {
			continue
		}
		out = append(out, DataChange{Level: "file", File: r.Path, Change: "replaced", Old: r.Old, New: r.SHA256})
		if r.Role != "input" || isSidecar(r.Path) {
			continue
		}
		key, declared := b.keyOf(r.Path)
		i := slices.IndexFunc(b.manifest.Files, func(f baseline.Source) bool { return f.Path == r.Path })
		if !declared && b.manifest.Files[i].Rows == nil {
			continue
		}
		old, e := readSheet(b.files[r.Path], key)
		if e != nil {
			// The base never had to be readable as a keyed table.
			if old, e = readSheet(b.files[r.Path], ""); e != nil {
				continue
			}
			key = ""
		}
		next, e := readSheet(p.inputs[r.Path], key)
		if e != nil {
			return out, fmt.Errorf("新资料 %q 无法读取: %w", r.Path, e)
		}
		for _, name := range b.columnsOf(r.Path) {
			if slices.Contains(old.columns, name) && !slices.Contains(next.columns, name) {
				return out, fmt.Errorf("%w: 新资料 %q 缺少声明的列 %s", ErrInvalid, r.Path, name)
			}
		}
		out = append(out, rowCount(r.Path, old.rows, next.rows)...)
		out = append(out, columnChanges(r.Path, old.columns, next.columns)...)
		for _, k := range union(old.table, next.table) {
			c, differs := rowChange("input", r.Path, k, old.table[k], next.table[k])
			if differs {
				for _, f := range c.Fields {
					c.Columns = append(c.Columns, f.Column)
				}
				if c.Change != "changed" {
					c.Columns = nil
				}
				c.Fields = nil
				out = append(out, c)
			}
		}
	}
	return out, nil
}

// columnsOf names the columns of a registered file that the declaration reads.
func (b *baseData) columnsOf(name string) (out []string) {
	file := "evidence/files/" + name
	for _, l := range b.decl.Levels {
		if l.File == file {
			out = append(out, l.Key, l.Unit)
			for _, c := range l.Columns {
				out = append(out, c)
			}
		}
	}
	for _, n := range b.decl.Flow.Nodes {
		if n.File == file {
			out = append(out, n.Key)
		}
	}
	slices.Sort(out)
	return out
}

func rowCount(file string, old, next int) []DataChange {
	if old == next {
		return nil
	}
	return []DataChange{{Level: "rows", File: file, Change: "changed", Old: strconv.Itoa(old), New: strconv.Itoa(next)}}
}

func columnChanges(file string, old, next []string) (out []DataChange) {
	for _, c := range old {
		if !slices.Contains(next, c) {
			out = append(out, DataChange{Level: "column", File: file, Key: c, Change: "removed"})
		}
	}
	for _, c := range next {
		if !slices.Contains(old, c) {
			out = append(out, DataChange{Level: "column", File: file, Key: c, Change: "added"})
		}
	}
	return out
}

func rowChange(level, file, key string, old, next row) (DataChange, bool) {
	c := DataChange{Level: level, File: file, Key: key, Change: "changed"}
	if reflect.DeepEqual(old, next) {
		return c, false
	}
	switch {
	case old == nil:
		c.Change = "added"
	case next == nil:
		c.Change = "removed"
	}
	names := map[string]bool{}
	for _, r := range []row{old, next} {
		for k := range r {
			names[k] = true
		}
	}
	at := func(r row, k string) *string {
		if x, ok := r[k]; ok {
			return &x
		}
		return nil
	}
	for _, k := range sorted(names) {
		if a, z := at(old, k), at(next, k); !reflect.DeepEqual(a, z) {
			c.Fields = append(c.Fields, FieldChange{k, a, z})
		}
	}
	return c, true
}

// outputChanges lists every row of the three tables that differs, with every
// column, and the other files that a preview produces.
func (b *baseData) outputChanges(outputs map[string]string, t tables) (out []DataChange) {
	listed := map[string]bool{}
	for _, level := range []string{"membership", "unit", "sample"} {
		file := strings.TrimPrefix(b.decl.Levels[level].File, "outputs/")
		listed[file] = true
		out = append(out, rowCount(file, len(b.data[level]), len(t[level]))...)
		for _, k := range union(b.data[level], t[level]) {
			c, differs := rowChange(level, file, k, b.data[level][k], t[level][k])
			if !differs {
				continue
			}
			unit := func(t tables) string { return b.get(t, "membership", k, "unit") }
			if level == "membership" && c.Change == "changed" && unit(b.data) != unit(t) {
				c.Change = "moved"
			}
			out = append(out, c)
		}
	}
	for _, file := range sorted(outputs) {
		if !listed[file] && outputs[file] != b.outputs[file] {
			out = append(out, DataChange{Level: "output", File: file, Change: "changed", Old: b.outputs[file], New: outputs[file]})
		}
	}
	return out
}

// arrival corrects the kind of a record that only one of the two runs has and
// that is not counted there.
func arrival(kind string, old, next row) string {
	switch {
	case old == nil && next["kept"] != "1":
		return "added"
	case next == nil && old["kept"] != "1":
		return "removed"
	}
	return kind
}

// reachedBy follows the declared flow from the replaced files. A script, or a
// table without a place in the flow, can alter every step.
func (b *baseData) reachedBy(p *Proposal) []Reached {
	if p.Scope != scopeInputs {
		return b.reaches()
	}
	files, all := map[string]bool{}, false
	for _, r := range p.Replace {
		_, declared := b.keyOf(r.Path)
		files["evidence/files/"+r.Path] = true
		all = all || !declared && !isSidecar(r.Path)
	}
	raw := func(kind string) bool { return kind == "source" || kind == "input" }
	out := b.downstream(func(n lineage.FlowNode) bool {
		return all && raw(n.Kind) || files[cmp.Or(n.File, b.decl.Levels[n.Level].File)]
	})
	return slices.DeleteFunc(out, func(x Reached) bool { return raw(x.Kind) })
}

type report struct {
	Schema string `json:"schema"`
	Term   string `json:"term"`
	N      int    `json:"n"`
}

// reported reads the report that the model declaration of a run names. It is nil
// only if the run declares no model. A report that is declared and cannot be read
// is an error, because then nothing tells what the run estimates.
func reported(v *baseline.VerifiedRun) (*report, error) {
	i := slices.IndexFunc(v.Manifest.Files, func(f baseline.Source) bool { return fold(f.Path) == "model.json" })
	if i < 0 {
		return nil, nil
	}
	read := func(name string, x any) error {
		raw, e := v.Evidence(name)
		if e == nil {
			e = exact(raw, x)
		}
		return e
	}
	var decl struct {
		Schema string `json:"schema"`
		Output string `json:"output"`
	}
	if read("evidence/files/"+v.Manifest.Files[i].Path, &decl) != nil || decl.Schema != "ariadne.model-decl/v1" || decl.Output == "" {
		return nil, fmt.Errorf("%w: 模型声明 model.json 无法读取，不能核对估计", ErrInvalid)
	}
	var r report
	if read("outputs/"+decl.Output, &r) != nil || r.Schema != "ariadne.model-report/v1" || r.Term == "" {
		return nil, fmt.Errorf("%w: 模型报告 %q 无法读取，不能核对估计", ErrInvalid, decl.Output)
	}
	return &r, nil
}

func (d *Dispatcher) baseReport(b *baseData) (*report, error) {
	v, e := baseline.OpenVerified(filepath.Join(d.runs.Name(), b.Run))
	if e != nil {
		return nil, e
	}
	defer v.Close()
	return reported(v)
}

// missed names what kept a run from being compared with its preview: content
// that is not the content of the proposal, or no report of a declared model. A
// run that failed, was stopped or ran out of time has its own reason.
func (d *Dispatcher) missed(v *baseline.VerifiedRun, b *baseData) ([]string, error) {
	if x := v.Record.Refusal; x != nil && x.Kind == "hash_mismatch" {
		return slices.Sorted(slices.Values(x.Paths)), nil
	}
	if v.Record.Status != "failed" || len(v.Record.Steps) == 0 {
		return nil, nil
	}
	for _, step := range v.Record.Steps {
		for _, st := range step.Stages {
			if st.ExitCode == nil || *st.ExitCode != 0 {
				return nil, nil
			}
		}
	}
	if base, e := d.baseReport(b); e != nil || base == nil {
		return nil, e
	}
	if _, e := reported(v); e != nil {
		return []string{"model_report"}, nil
	}
	return nil, nil
}

// driftInputs adds what the comparison of the tables cannot see: that the run
// read the content of the proposal, repeated the steps of its base, and reports
// on the same term and on the sample of the preview. The estimate itself is what
// the run is for, so its value is never a difference.
func (d *Dispatcher) driftInputs(v *baseline.VerifiedRun, p *Proposal, b *baseData, sample int, diff map[string]bool) error {
	// Whatever the run used must still be what it was given: the files that it was
	// copied from, the kept content and the record of the changed scripts.
	if len(v.Record.OriginalsUnchanged) > 0 {
		return fmt.Errorf("%w: 运行期间原件改变 %q", ErrStale, v.Record.OriginalsUnchanged[0].Path)
	}
	p.inputs = nil
	if e := d.validateReplace(p, b, false); e != nil {
		return e
	}
	want, _, e := b.derive(p)
	if e != nil {
		return e
	}
	files := map[string]string{}
	for _, f := range v.Record.Files {
		files[f.Path] = f.Role + " " + f.SHA256
	}
	for _, f := range want.Files {
		if files[f.Path] != f.Role+" "+f.SHA256 {
			diff[f.Path] = true
		}
		delete(files, f.Path)
	}
	for name := range files {
		diff[name] = true
	}
	if !reflect.DeepEqual(want.Steps, v.Manifest.Steps) {
		diff["steps"] = true
	}
	base, e := d.baseReport(b)
	if e != nil || base == nil {
		return e
	}
	got, e := reported(v)
	if e != nil {
		diff["model_report"] = true
		return nil
	}
	if got.Term != base.Term {
		diff["model_report.term"] = true
	}
	if got.N != sample {
		diff["model_report.n"] = true
	}
	return nil
}
