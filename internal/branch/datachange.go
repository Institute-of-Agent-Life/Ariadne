package branch

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/studydecl"
)

// DataChange is one difference from the base that replaced inputs may cause.
// Input tables are listed by key and column without their cells, which can hold
// raw text. A preview is shared more widely than the data.
type DataChange struct {
	Level   string        `json:"level"` // file, rows, column, key, input, membership, unit, sample or output
	File    string        `json:"file"`
	Key     string        `json:"key,omitempty"`
	Change  string        `json:"change"`           // replaced, added, removed, moved, changed or not_compared
	Reason  string        `json:"reason,omitempty"` // why the rows of an input are not listed by a key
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
	columns, e := d.resultColumns(b, dir, v)
	if e == nil {
		e = b.coherent(t)
	}
	if e != nil {
		v.Error = e.Error()
	}
	for _, level := range results {
		if columns[level] != nil {
			v.DataChanges = append(v.DataChanges, columnChanges(b.result(level), b.columns[level], columns[level])...)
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

// results are the levels that a preview computes.
var results = []string{"membership", "unit", "sample"}

func (b *baseData) result(level string) string {
	return strings.TrimPrefix(b.decl.Levels[level].File, "outputs/")
}

// resultColumns reads the kept tables of a preview once more. It refuses what a
// later reader of the run would refuse in them, and returns their columns.
func (d *Dispatcher) resultColumns(b *baseData, dir string, v *Preview) (map[string][]string, error) {
	out := map[string][]string{}
	var bad error
	for _, level := range results {
		file := b.result(level)
		if v.Outputs[file] == "" {
			continue
		}
		raw, e := readFile(d.work, dir+"/"+file)
		if e != nil || hash(raw) != v.Outputs[file] {
			return nil, fmt.Errorf("%w: 预览产物 %s", ErrStale, file)
		}
		s, e := readSheet(raw, nil)
		if e != nil {
			return nil, e
		}
		out[level] = s.columns
		if e = lineage.CheckTable(raw, level, b.decl.Levels[level], b.decl.Rules); e != nil && bad == nil {
			bad = fmt.Errorf("%w: 预览产物 %w", ErrInvalid, e)
		}
	}
	return out, bad
}

// coherent refuses tables that together could not serve as a base.
func (b *baseData) coherent(t tables) error {
	for _, k := range sorted(t["membership"]) {
		if t["unit"][b.get(t, "membership", k, "unit")] == nil {
			return fmt.Errorf("%w: 成员 %s 的单位不在单位表", ErrInvalid, k)
		}
	}
	for _, k := range sorted(t["sample"]) {
		if t["unit"][k] == nil {
			return fmt.Errorf("%w: 样本单位 %s 不在单位表", ErrInvalid, k)
		}
	}
	for _, k := range sorted(t["unit"]) {
		if (b.get(t, "unit", k, "in_sample") == "1") != (t["sample"][k] != nil) {
			return fmt.Errorf("%w: 单位 %s 的入样标志与样本名单不一致", ErrInvalid, k)
		}
	}
	if x := b.commands.Batch; x != nil {
		if k := x.overlaps(t["unit"]); k != "" {
			return fmt.Errorf("%w: 单位 %s 与保留的批次声明重叠", ErrInvalid, k)
		}
	}
	return nil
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
		keys, columns, e := b.described(r.Path)
		if e != nil {
			return out, e
		}
		// Whatever reads a declared table takes commas, also under another name.
		read := readSheet
		if len(keys) == 0 && path.Ext(fold(r.Path)) == ".tsv" {
			read = readTabs
		}
		if e = b.sound(r.Path, p.inputs[r.Path], keys, columns); e != nil {
			return out, e
		}
		next, e := read(p.inputs[r.Path], nil)
		old, unlike := read(b.files[r.Path], nil)
		if e != nil && unlike == nil {
			return out, fmt.Errorf("新资料 %q 无法读取: %w", r.Path, e)
		}
		if unlike != nil { // it never had to be readable as a table
			out = append(out, notCompared(r.Path, nil, unlike))
			continue
		}
		out = append(out, rowCount(r.Path, old.rows, next.rows)...)
		out = append(out, columnChanges(r.Path, old.columns, next.columns)...)
		if len(keys) == 0 {
			out = append(out, notCompared(r.Path, nil, errors.New("没有声明这张表的键")))
		}
		for i, key := range keys {
			was, e := readSheet(b.files[r.Path], key)
			if e != nil {
				out = append(out, notCompared(r.Path, key, e))
			}
			// The rows are listed by the first key, and by no other in its place.
			if e != nil || i > 0 {
				continue
			}
			is, e := readSheet(p.inputs[r.Path], key)
			if e != nil {
				return out, e
			}
			out = append(out, inputRows(r.Path, was.table, is.table)...)
		}
	}
	return out, nil
}

// sound checks a new table by everything that the study declares about it,
// whatever the table was before.
func (b *baseData) sound(name string, raw []byte, keys [][]string, columns []string) error {
	for _, key := range keys {
		if _, e := readSheet(raw, key); e != nil {
			return fmt.Errorf("新资料 %q 无法读取: 键 %s: %w", name, strings.Join(key, "、"), e)
		}
	}
	if len(columns) > 0 {
		s, e := readSheet(raw, nil)
		if e != nil {
			return fmt.Errorf("新资料 %q 无法读取: %w", name, e)
		}
		for _, c := range columns {
			if !slices.Contains(s.columns, c) {
				return fmt.Errorf("%w: 新资料 %q 缺少声明的列 %s", ErrInvalid, name, c)
			}
		}
	}
	for _, level := range sorted(b.decl.Levels) {
		if l := b.decl.Levels[level]; l.File == "evidence/files/"+name {
			if e := lineage.CheckTable(raw, level, l, b.decl.Rules); e != nil {
				return fmt.Errorf("%w: 新资料 %w", ErrInvalid, e)
			}
		}
	}
	return nil
}

// notCompared tells the researcher that what changed in the rows is not listed.
func notCompared(file string, key []string, why error) DataChange {
	return DataChange{Level: "key", File: file, Key: strings.Join(key, "、"), Change: "not_compared", Reason: "无法逐列比较：基准" + strings.TrimPrefix(why.Error(), ErrInvalid.Error()+": ")}
}

// inputRows lists the rows that differ by key and column, without their cells.
func inputRows(file string, old, next table) (out []DataChange) {
	for _, k := range union(old, next) {
		c, differs := rowChange("input", file, k, old[k], next[k])
		if !differs {
			continue
		}
		if c.Change == "changed" {
			for _, f := range c.Fields {
				c.Columns = append(c.Columns, f.Column)
			}
		}
		c.Fields = nil
		out = append(out, c)
	}
	return out
}

// described finds the keys of a registered table and the columns that the study
// says it has. The keys of the lineage come first, then those of the audit and of
// the model.
func (b *baseData) described(name string) (keys [][]string, columns []string, _ error) {
	add := func(table string, by []string, more ...string) {
		if table != name {
			return
		}
		if len(by) > 0 && !slices.Contains(by, "") && !slices.ContainsFunc(keys, func(k []string) bool { return slices.Equal(k, by) }) {
			keys = append(keys, by)
		}
		for _, c := range slices.Concat(by, more) {
			if c != "" && !slices.Contains(columns, c) {
				columns = append(columns, c)
			}
		}
	}
	for _, level := range sorted(b.decl.Levels) {
		l := b.decl.Levels[level]
		add(strings.TrimPrefix(l.File, "evidence/files/"), []string{l.Key}, append(slices.Sorted(maps.Values(l.Columns)), l.Unit)...)
	}
	for _, n := range b.decl.Flow.Nodes {
		add(strings.TrimPrefix(n.File, "evidence/files/"), []string{n.Key})
	}
	tables := map[string]string{}
	if raw, ok := b.files["audit.json"]; ok {
		d, e := studydecl.Audit(raw)
		if c := d.Candidates; e == nil && slices.Contains([]string{c.Table, c.Key, c.Entity, c.Time}, "") {
			e = errors.New("$.candidates 不完整")
		}
		if e != nil {
			return nil, nil, fmt.Errorf("%w: 核对声明 audit.json 无法读取，不能确定资料的键：%w", ErrInvalid, e)
		}
		c := d.Candidates
		add(c.Table, []string{c.Key}, c.Entity, c.Time)
		for _, s := range d.Sources {
			tables[s.ID] = s.Table
			add(s.Table, s.Key, append([]string{s.Label.Product, s.Label.Month}, s.Values...)...)
			if s.From != nil {
				add(s.Table, s.Key, s.From.By)
				for _, file := range s.From.Files {
					add(file, s.From.Key, s.From.Values...)
				}
			}
		}
	}
	if raw, ok := b.files["model.json"]; ok {
		d, e := modelDecl(raw)
		if e != nil {
			return nil, nil, e
		}
		add(d.Products.Table, []string{d.Products.Key})
		for _, l := range d.Products.Lists {
			add(d.Products.Table, nil, l.Column, l.RankBy)
		}
		for _, v := range d.Variables {
			add(tables[v.Source], nil, v.Column)
			if v.Lag != nil {
				add(tables[v.Lag.Source], nil, v.Lag.Value)
			}
		}
	}
	slices.Sort(columns)
	return keys, columns, nil
}

// modelDecl reads a declared model as the check of its report does. Without the
// place of the report nothing tells what a run estimates.
func modelDecl(raw []byte) (studydecl.ModelDecl, error) {
	d, e := studydecl.Model(raw)
	if e == nil && (d.Output == "" || d.Stage.Step < 0 || d.Stage.Stage < 0) {
		e = errors.New("$.output 或 $.stage 不完整")
	}
	if e != nil {
		return d, fmt.Errorf("%w: 模型声明 model.json 无法读取，不能核对估计：%w", ErrInvalid, e)
	}
	return d, nil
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
	for _, level := range results {
		file := b.result(level)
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
// table without a place in the flow, can alter every step. The coefficient is
// only reached through an estimate. A model acts after the cleaning.
func (b *baseData) reachedBy(p *Proposal, v *Preview) []Reached {
	if p.Scope == scopeModel {
		return b.reachedByModel(p, v)
	}
	if p.Scope != scopeInputs {
		return b.reaches()
	}
	files, all := map[string]bool{}, false
	for _, r := range p.Replace {
		file := "evidence/files/" + r.Path
		files[file] = true
		placed := slices.ContainsFunc(b.decl.Flow.Nodes, func(n lineage.FlowNode) bool { return cmp.Or(n.File, b.decl.Levels[n.Level].File) == file })
		all = all || !placed && !isSidecar(r.Path)
	}
	raw := func(kind string) bool { return kind == "source" || kind == "input" }
	out := b.downstream(func(n lineage.FlowNode) bool {
		return all && raw(n.Kind) || files[cmp.Or(n.File, b.decl.Levels[n.Level].File)]
	})
	linked := estimates(out)
	return slices.DeleteFunc(out, func(x Reached) bool { return raw(x.Kind) || x.Kind == "coefficient" && !linked })
}

type report struct {
	Schema string `json:"schema"`
	Term   string `json:"term"`
	N      int    `json:"n"`
}

// errNotRun is about a report that a later step would have written.
var errNotRun = errors.New("写模型报告的步骤没有运行")

// reported reads the report that the model declaration of a run names. It is nil
// only if the run declares no model. A report that is declared and cannot be read
// is an error, because then nothing tells what the run estimates.
func reported(v *baseline.VerifiedRun) (*report, error) {
	i := slices.IndexFunc(v.Manifest.Files, func(f baseline.Source) bool { return fold(f.Path) == "model.json" })
	if i < 0 {
		return nil, nil
	}
	raw, e := v.Evidence("evidence/files/" + v.Manifest.Files[i].Path)
	if e != nil {
		return nil, e
	}
	decl, e := modelDecl(raw)
	if e != nil {
		return nil, e
	}
	var r report
	at := slices.IndexFunc(v.Manifest.Steps, func(s baseline.Step) bool {
		return slices.Contains(s.Outputs, decl.Output) || s.Stdout != nil && *s.Stdout == decl.Output
	})
	if at >= len(v.Record.Steps) || at >= 0 && len(v.Record.Steps[at].Stages) == 0 {
		return nil, errNotRun
	}
	if raw, e = v.Evidence("outputs/" + decl.Output); e != nil || exact(raw, &r) != nil || r.Schema != "ariadne.model-report/v1" || r.Term == "" {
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

// missed names what differs from the preview in a run that failed although every
// program ended well: content that is not the content of the proposal, a registered
// file that was written to, and whatever drift finds in the files that are there.
// A run that failed by itself, was stopped or ran out of time has its own reason.
func (d *Dispatcher) missed(x Binding, v *baseline.VerifiedRun, p *Proposal, b *baseData) ([]string, error) {
	if x := v.Record.Refusal; x != nil && x.Kind == "hash_mismatch" {
		return slices.Sorted(slices.Values(x.Paths)), nil
	}
	if v.Record.Status != "failed" || len(v.Record.Steps) == 0 {
		return nil, nil
	}
	watched := slices.Clone(b.commands.Preview.Outputs)
	for _, f := range b.manifest.Files {
		watched = append(watched, f.Path)
	}
	var keys []string
	for _, step := range v.Record.Steps {
		if step.TimedOut || slices.ContainsFunc(step.Stages, func(st baseline.StageRecord) bool { return st.ExitCode == nil || *st.ExitCode != 0 }) {
			return nil, nil
		}
		for _, c := range slices.Concat(step.Before, step.After) {
			if slices.Contains(watched, c.Path) {
				keys = append(keys, c.Path)
			}
		}
	}
	if len(v.Record.Steps[0].Stages) == 0 {
		return keys, nil // no program has started
	}
	differ, e := d.drift(x, v, p, b)
	keys = append(keys, differ...)
	slices.Sort(keys)
	return slices.Compact(keys), e
}

// collected is the digest of an output in the archive, or empty without one.
func collected(v *baseline.VerifiedRun, file string) string {
	for _, o := range v.Record.Outputs {
		if o.Path == file && o.Error == "" {
			return o.SHA256
		}
	}
	return ""
}

// driftInputs adds what the comparison of the tables cannot see: that the run
// read the content of the proposal, repeated the steps of its base, and reports
// on the same term and on the sample of the preview. The estimate itself is what
// the run is for, so its value is never a difference.
func (d *Dispatcher) driftInputs(v *baseline.VerifiedRun, p *Proposal, b *baseData, sample int, diff map[string]bool) error {
	// Whatever the run used must still be what it was given: the files that it was
	// copied from, the kept content and the record of the changed scripts.
	if v.Record.Status == "succeeded" && len(v.Record.OriginalsUnchanged) > 0 {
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
	if errors.Is(e, errNotRun) {
		return nil
	}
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
