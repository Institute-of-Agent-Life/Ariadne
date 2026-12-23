package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// scopeInputs repeats a run with other data or scripts and turns no lever. It is
// also the only name in the changes of such a proposal.
const scopeInputs = "inputs"

// ErrNotWired is ErrInvalid to a caller that does not know replaced inputs.
var ErrNotWired = fmt.Errorf("%w: not_wired 尚未接入替换输入的来源", ErrInvalid)

// Replace puts other content in the place of one registered file.
type Replace struct {
	Path   string `json:"path"`
	Role   string `json:"role"`
	Old    string `json:"old_sha256"`
	Source Source `json:"source"`
	SHA256 string `json:"sha256"`
}

// Source says where the content comes from. Exactly one of its kinds is set.
type Source struct {
	Measurement *refs.Ref     `json:"measurement,omitempty"`
	File        string        `json:"file,omitempty"` // csv or sidecar, of a measurement
	Output      *Archived     `json:"output,omitempty"`
	Script      *ScriptSource `json:"script,omitempty"`
}
type Archived struct {
	Run  refs.Ref `json:"run"`
	Path string   `json:"path"`
}

// ScriptSource is a script of an archived run, or an uploaded one by its digest.
type ScriptSource struct {
	Run    *refs.Ref `json:"run,omitempty"`
	Path   string    `json:"path,omitempty"`
	Upload string    `json:"upload,omitempty"`
}

// InputSource opens the content that replaces a file. It verifies the digest of
// the reference itself and that the study may still use it. It is asked again
// before a preview, an authorization and a run, always under dispatch.lock.
type InputSource interface {
	Open(Source) (content []byte, sha256 string, study refs.Study, err error)
}

// from reports whether content of a role may come from this kind of source.
func (s Source) from(r Replace, study refs.Study) bool {
	ours := func(ref *refs.Ref, kind string) bool { return ref != nil && ref.Kind == kind && ref.Study == study }
	switch {
	case s.Measurement != nil:
		return r.Role == "input" && s.Output == nil && s.Script == nil && ours(s.Measurement, "measurement") && (s.File == "csv" || s.File == "sidecar")
	case s.File != "":
		return false
	case s.Output != nil:
		return r.Role == "input" && s.Script == nil && ours(&s.Output.Run, "run") && fs.ValidPath(s.Output.Path)
	case s.Script != nil && s.Script.Upload != "":
		return r.Role == "script" && s.Script.Upload == r.SHA256 && s.Script.Run == nil && s.Script.Path == ""
	case s.Script != nil:
		return r.Role == "script" && ours(s.Script.Run, "run") && fs.ValidPath(s.Script.Path)
	}
	return false
}

func (b *baseData) study() refs.Study {
	return refs.Study{ID: b.decl.Study.ID, Synthetic: b.decl.Synthetic}
}

const sidecarName = "measurement.json"

// controls state what a run means. Replacing one would turn a lever unseen.
// They are also known by the declaration that names them and by their schema.
var controls = []string{"manifest.json", "levers.json", "model.json", "audit.json", "figure_spec.json", "figure_style.json"}

func isSidecar(name string) bool { return path.Base(fold(name)) == sidecarName }

// replaceable is the only place that tells which files of a base can be replaced.
// The registered role alone never makes a file data.
func (b *baseData) replaceable(name string) (*baseline.Source, error) {
	i := slices.IndexFunc(b.manifest.Files, func(f baseline.Source) bool { return f.Path == name })
	if i < 0 {
		return nil, fmt.Errorf("%w: 基准清单没有 %q", ErrScope, name)
	}
	f := &b.manifest.Files[i]
	key := path.Base(fold(name))
	var typed struct {
		Schema string `json:"schema"`
	}
	control := json.Unmarshal(b.files[name], &typed) == nil && strings.HasPrefix(typed.Schema, "ariadne.")
	control = control || slices.Contains(controls, key) || strings.HasSuffix(key, ".lineage.json") || name == b.declarationFile
	control = control || b.commands.Batch != nil && b.commands.Batch.File == name
	for _, l := range b.levers {
		for _, v := range l.Values {
			control = control || v.File == name
		}
	}
	if control {
		return nil, fmt.Errorf("%w: %q 是控制档，不能替换", ErrScope, name)
	}
	_, declared := b.keyOf(name)
	if f.Role != "script" && (f.Role != "input" || f.Rows == nil && !declared && !isSidecar(name)) {
		return nil, fmt.Errorf("%w: %q 没有登记为资料或脚本", ErrScope, name)
	}
	return f, nil
}

// keyOf finds the key column of a registered file that the declaration reads.
func (b *baseData) keyOf(name string) (key string, declared bool) {
	file := "evidence/files/" + name
	for _, l := range b.decl.Levels {
		if l.File == file {
			return l.Key, true
		}
	}
	for _, n := range b.decl.Flow.Nodes {
		if n.File == file {
			key, declared = n.Key, true
		}
	}
	return key, declared
}

// exchanged states the change by the digests of the list of files, so that every
// reader of changes sees another one for other content.
func (b *baseData) exchanged(list []Replace) []Change {
	files := slices.Clone(b.manifest.Files)
	for i, f := range files {
		for _, r := range list {
			if r.Path == f.Path {
				files[i].SHA256 = r.SHA256
			}
		}
	}
	return []Change{{Lever: scopeInputs, Old: canonical(b.manifest.Files), New: canonical(files)}}
}

// admitsReplace checks everything that the content does not decide.
func (b *baseData) admitsReplace(p *Proposal) error {
	if len(p.Replace) == 0 {
		return ErrScope
	}
	for i, r := range p.Replace {
		f, e := b.replaceable(r.Path)
		if e != nil {
			return e
		}
		if i > 0 && p.Replace[i-1].Path >= r.Path {
			return fmt.Errorf("%w: %q 重复或次序不符", ErrScope, r.Path)
		}
		if r.Old != f.SHA256 {
			return fmt.Errorf("%w: %q 的原摘要与基准不符", ErrStale, r.Path)
		}
		// A new version of a measurement can leave one of its two files as it was.
		if r.Role != f.Role || !r.Source.from(r, b.study()) || !contentHash.MatchString(r.SHA256) || r.SHA256 == r.Old && r.Source.Measurement == nil {
			return fmt.Errorf("%w: %q 的替换来源不符", ErrScope, r.Path)
		}
	}
	want := b.exchanged(p.Replace)
	if want[0].Old == want[0].New || !reflect.DeepEqual(p.Changes, want) {
		return fmt.Errorf("%w: 替换输入时不能另改杠杆", ErrScope)
	}
	return nil
}

type sidecar struct {
	Study       refs.Study `json:"study"`
	Measurement refs.Ref   `json:"measurement"`
	CSV         string     `json:"csv_sha256"`
}

func readSidecar(raw []byte) (sidecar, error) {
	var x sidecar
	var fields map[string]json.RawMessage
	if !utf8.Valid(raw) || !json.Valid(raw) || !distinctKeys(json.NewDecoder(bytes.NewReader(raw))) || json.Unmarshal(raw, &x) != nil || json.Unmarshal(raw, &fields) != nil {
		return x, ErrInvalid
	}
	// The decoder also takes another case of a name.
	for name, v := range map[string]any{"study": x.Study, "measurement": x.Measurement, "csv_sha256": x.CSV} {
		if fields[name] == nil || canonical(fields[name]) != canonical(v) {
			return x, ErrInvalid
		}
	}
	return x, nil
}

// paired keeps the table of a measurement and the file that describes it
// together. A table is found by its digest, never by its name.
func (b *baseData) paired(p *Proposal) error {
	by := map[string]*Replace{}
	data := false
	for i := range p.Replace {
		r := &p.Replace[i]
		by[r.Path] = r
		data = data || r.Role == "input"
		if r.Source.Measurement != nil && isSidecar(r.Path) != (r.Source.File == "sidecar") {
			return fmt.Errorf("%w: %q 与测量的档案种类不符", ErrScope, r.Path)
		}
	}
	for _, f := range b.manifest.Files {
		if !isSidecar(f.Path) || !data {
			continue
		}
		var tables []string
		old, e := readSidecar(b.files[f.Path])
		for _, g := range b.manifest.Files {
			if e == nil && g.Path != f.Path && g.SHA256 == old.CSV {
				tables = append(tables, g.Path)
			}
		}
		if len(tables) == 0 {
			return fmt.Errorf("%w: 无法核对 %q 说明的是哪张表", ErrScope, f.Path)
		}
		side := by[f.Path]
		for _, name := range tables {
			table := by[name]
			if side == nil && table == nil {
				continue
			}
			if side == nil || table == nil {
				return fmt.Errorf("%w: %q 与 %q 须成对替换", ErrScope, name, f.Path)
			}
			from := side.Source.Measurement
			if from == nil || table.Source.Measurement == nil || *from != *table.Source.Measurement {
				return fmt.Errorf("%w: %q 与 %q 不是同一测量", ErrScope, name, f.Path)
			}
			next, e := readSidecar(p.inputs[f.Path])
			if e != nil || next.CSV != table.SHA256 || next.Measurement != *from || next.Study != from.Study {
				return fmt.Errorf("%w: %q 的说明与所换的表不符", ErrStale, f.Path)
			}
		}
	}
	return nil
}

// kept is where a proposal holds the content that it was made with.
func (p *Proposal) kept(sha string) string { return p.dir() + "/source/replace/" + sha }

// load verifies the kept content. What runs never comes from the source again.
func (d *Dispatcher) load(p *Proposal) error {
	p.inputs = map[string][]byte{}
	for _, r := range p.Replace {
		data, e := readFile(d.work, p.kept(r.SHA256))
		if e != nil || hash(data) != r.SHA256 {
			return fmt.Errorf("%w: %q 的替换内容", ErrStale, r.Path)
		}
		p.inputs[r.Path] = data
	}
	return nil
}

// fetch asks the source for the content. It must be the content of the proposal.
func (d *Dispatcher) fetch(p *Proposal, b *baseData) (map[string][]byte, error) {
	if len(p.Replace) == 0 {
		return nil, nil
	}
	if d.Inputs == nil {
		return nil, ErrNotWired
	}
	out := map[string][]byte{}
	for _, r := range p.Replace {
		data, sha, study, e := d.Inputs.Open(r.Source)
		if e != nil {
			return nil, fmt.Errorf("%w: %q: %w", ErrStale, r.Path, e)
		}
		if study != b.study() {
			return nil, fmt.Errorf("%w: %q 来自其他研究", ErrScope, r.Path)
		}
		if sha != r.SHA256 || hash(data) != r.SHA256 {
			return nil, fmt.Errorf("%w: %q 的替换内容与摘要不符", ErrStale, r.Path)
		}
		out[r.Path] = data
	}
	return out, nil
}

// replacing completes a new proposal that replaces inputs: the order of the
// files, the change, the content, and the record of the changed scripts.
func (d *Dispatcher) replacing(p *Proposal, b *baseData) error {
	if p.Scope != scopeInputs {
		return nil
	}
	if p.Code != nil {
		return ErrScope
	}
	p.Replace = slices.Clone(p.Replace)
	slices.SortStableFunc(p.Replace, func(a, b Replace) int { return strings.Compare(a.Path, b.Path) })
	if len(p.Changes) == 0 {
		p.Changes = b.exchanged(p.Replace)
	}
	e := b.admitsReplace(p)
	if e != nil {
		return e
	}
	// The same request gets its proposal back even if the source is gone.
	if _, old := d.Proposal(p.ID); old != nil || d.load(p) != nil {
		if p.inputs, e = d.fetch(p, b); e != nil {
			return e
		}
	}
	if e = b.paired(p); e != nil {
		return e
	}
	p.Code, e = d.recordScripts(p, b)
	return e
}

// scripts lists the replaced scripts as a recorded change does.
func (p *Proposal) scripts() (out []changedFile) {
	for _, r := range p.Replace {
		if r.Role == "script" {
			out = append(out, changedFile{Path: r.Path, Op: "modify", Before: r.Old, After: r.SHA256, Kind: "code"})
		}
	}
	return out
}

// recordScripts binds replaced scripts like any other changed code, so they need
// the same grants. The record follows from the content and is never overwritten.
func (d *Dispatcher) recordScripts(p *Proposal, b *baseData) (*Code, error) {
	files := p.scripts()
	if len(files) == 0 {
		return nil, nil
	}
	const job = "replace"
	name := "code_changes/cc-" + canonical(map[string]any{"job": job, "files": files})[:32]
	record := func(file string, data []byte) error {
		old, e := readFile(d.work, file)
		if errors.Is(e, os.ErrNotExist) {
			return replace(d.work, file, data)
		}
		if e == nil && !bytes.Equal(old, data) {
			e = ErrStale
		}
		return e
	}
	var diff string
	for _, f := range files {
		file := name + ".files/" + f.After
		if e := record(file, p.inputs[f.Path]); e != nil {
			return nil, e
		}
		text, e := unified(f.Path, b.files[f.Path], filepath.Join(d.work.Name(), file))
		if e != nil {
			return nil, e
		}
		diff += text
	}
	raw := encode(struct {
		Job   string        `json:"job"`
		Files []changedFile `json:"files"`
		Diff  string        `json:"diff"`
	}{job, files, diff})
	if e := record(name+".json", raw); e != nil {
		return nil, e
	}
	return &Code{ID: path.Base(name), SHA256: hash(raw), Impact: Impact{Scope: scopeInputs, Keys: []string{}}}, nil
}

func unified(name string, before []byte, after string) (string, error) {
	c := exec.Command("/usr/bin/diff", "-a", "-u", "-L", "a/"+name, "-L", "b/"+name, "-", after)
	c.Env = []string{"LC_ALL=C"}
	c.Stdin = bytes.NewReader(before)
	out, e := c.Output()
	var exit *exec.ExitError
	if errors.As(e, &exit) && exit.ExitCode() == 1 {
		e = nil // the files differ
	}
	return string(out), e
}

// validateReplace checks a proposal of replaced inputs, whether new or on record.
func (d *Dispatcher) validateReplace(p *Proposal, b *baseData, creating bool) error {
	if _, _, e := d.references(p, b, creating, false); e != nil {
		return e
	}
	if e := b.admitsReplace(p); e != nil {
		return e
	}
	if p.inputs == nil {
		if e := d.load(p); e != nil {
			return e
		}
	}
	if e := b.paired(p); e != nil {
		return e
	}
	files := p.scripts()
	if (p.Code != nil) != (len(files) > 0) {
		return ErrScope
	}
	if p.Code == nil {
		return nil
	}
	c, e := d.change(p.Code)
	if e != nil {
		return e
	}
	if !slices.Equal(c.Files, files) || canonical(p.Code.Impact) != canonical(Impact{Scope: scopeInputs, Keys: []string{}}) {
		return fmt.Errorf("%w: 代码变更与所换脚本不符", ErrScope)
	}
	p.change = c
	return b.admits(c)
}

// overlay puts the content in the place of the registered files.
func (p *Proposal) overlay(m *baseline.Manifest, files map[string][]byte) error {
	for _, r := range p.Replace {
		data, ok := p.inputs[r.Path]
		if !ok {
			return ErrStale // only validated content is ever derived
		}
		files[r.Path] = data
		for i := range m.Files {
			if m.Files[i].Path == r.Path {
				m.Files[i].SHA256 = r.SHA256
			}
		}
	}
	return nil
}

// inputNote ends as the note of a changed lever does, whatever else it names.
func (p *Proposal) inputNote() string {
	note := "；派生：" + string(encode(p.Changes))
	if p.change != nil {
		note = p.change.note(p.Code.ID) + note
	}
	return note
}

// replaced is what the archive of the run says about the replaced files.
func (p *Proposal) replaced() (out []baseline.Replacement) {
	for _, r := range p.Replace {
		out = append(out, baseline.Replacement{Path: r.Path, Role: r.Role, OldSHA256: r.Old, SHA256: r.SHA256})
	}
	return out
}

// record publishes a proposal together with the content that it was made with.
func (d *Dispatcher) record(p *Proposal) error {
	if len(p.Replace) == 0 {
		return d.publish(p.dir(), "proposal.json", p)
	}
	tmp := "proposals/.tmp-" + token()
	for _, r := range p.Replace {
		name := tmp + strings.TrimPrefix(p.kept(r.SHA256), p.dir())
		if _, e := d.work.Lstat(name); e == nil {
			continue
		}
		if e := write(d.work, name, p.inputs[r.Path]); e != nil {
			return e
		}
	}
	if e := d.httpStage("replace-kept"); e != nil {
		return e
	}
	if e := write(d.work, tmp+"/proposal.json", encode(p)); e != nil {
		return e
	}
	for _, dir := range []string{"/source/replace", "/source", ""} {
		if e := syncDir(d.work, tmp+dir); e != nil {
			return e
		}
	}
	if e := d.work.Rename(tmp, p.dir()); e != nil {
		return e
	}
	return syncDir(d.work, "proposals")
}
