package branch

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Code pins the bytes of a recorded script change. Impact is how far the
// researcher expects it to reach, because no lever states that.
type Code struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
	Impact Impact `json:"impact"`
}
type Impact struct {
	Scope string   `json:"scope"`
	Keys  []string `json:"keys"`
}

// scriptChange is a verified change. Raw and Data hold the bytes that were
// hashed, so nothing reads the workspace again between the check and the use.
type scriptChange struct {
	Raw   []byte
	Files []changedFile
	Data  map[string][]byte
}
type changedFile struct {
	Path   string `json:"path"`
	Op     string `json:"op"`
	Before string `json:"before_sha256"`
	After  string `json:"after_sha256"`
	Kind   string `json:"kind"`
}

// languages are the extensions that a study writes its programs with.
var languages = []string{".py", ".R", ".do"}

var contentHash = regexp.MustCompile("^[0-9a-f]{64}$")

// ReadChange returns a recorded script change after the checks that a run makes.
func ReadChange(work *os.Root, id string) (json.RawMessage, error) {
	if !valid(id) {
		return nil, ErrInvalid
	}
	raw, e := readFile(work, "code_changes/"+id+".json")
	if e != nil {
		return nil, e
	}
	x, e := (&Dispatcher{work: work}).change(&Code{ID: id, SHA256: hash(raw)})
	if e != nil {
		return nil, e
	}
	return x.Raw, nil
}

func (d *Dispatcher) change(ref *Code) (*scriptChange, error) {
	x, _, e := openChange(ref, func(name string) ([]byte, error) { return readFile(d.work, name) })
	return x, e
}

// openChange also names the file that it could not take.
func openChange(ref *Code, read func(string) ([]byte, error)) (_ *scriptChange, at string, _ error) {
	at = "code_changes/" + ref.ID + ".json"
	if !valid(ref.ID) {
		return nil, at, ErrInvalid
	}
	raw, e := read(at)
	if e != nil {
		return nil, at, e
	}
	if hash(raw) != ref.SHA256 {
		return nil, at, fmt.Errorf("%w: 代码变更 %s", ErrStale, ref.ID)
	}
	var c struct {
		Job   string        `json:"job"`
		Files []changedFile `json:"files"`
		Diff  string        `json:"diff"`
	}
	// Equal canonical forms leave no room for a missing, unknown or
	// differently spelled field.
	if !utf8.Valid(raw) || !json.Valid(raw) || !distinctKeys(json.NewDecoder(strings.NewReader(string(raw)))) || json.Unmarshal(raw, &c) != nil || canonical(json.RawMessage(raw)) != canonical(c) {
		return nil, at, fmt.Errorf("%w: 代码变更 %s 格式不符", ErrInvalid, ref.ID)
	}
	if ref.ID != "cc-"+canonical(map[string]any{"job": c.Job, "files": c.Files})[:32] {
		return nil, at, fmt.Errorf("%w: 代码变更 %s", ErrStale, ref.ID)
	}
	if !valid(c.Job) || len(c.Files) == 0 {
		return nil, at, ErrInvalid
	}
	x := &scriptChange{Raw: raw, Files: c.Files, Data: map[string][]byte{}}
	for i, f := range c.Files {
		if i > 0 && c.Files[i-1].Path >= f.Path || !contentHash.MatchString(f.After) {
			return nil, at, fmt.Errorf("%w: 代码变更 %q", ErrInvalid, f.Path)
		}
		file := "code_changes/" + ref.ID + ".files/" + f.After
		data, e := read(file)
		if e != nil {
			return nil, file, e
		}
		if hash(data) != f.After {
			return nil, file, fmt.Errorf("%w: 代码变更 %q", ErrStale, f.Path)
		}
		x.Data[f.Path] = data
	}
	return x, at, nil
}

// Case variants name the same file on the default macOS volume.
func fold(p string) string { return strings.ToLower(strings.ToUpper(p)) }

// admits decides from the base archive which files the change may touch. The
// recorded kind never makes a path a script.
func (b *baseData) admits(x *scriptChange) error {
	taken := map[string]bool{"manifest.json": true}
	take := func(names ...string) {
		for _, name := range names {
			if name != "" {
				taken[fold(path.Clean(name))] = true
			}
		}
	}
	scripts := map[string]string{}
	var dirs []string
	for _, f := range b.manifest.Files {
		take(f.Path)
		if f.Role == "script" {
			scripts[f.Path] = f.SHA256
			dirs = append(dirs, path.Dir(f.Path))
		}
	}
	for _, step := range b.manifest.Steps {
		take(step.Outputs...)
		if step.Stdout != nil {
			take(*step.Stdout)
		}
	}
	ref := b.manifest.Reference
	for _, name := range ref.Files {
		take(name)
	}
	for _, name := range []*string{ref.SampleFile, ref.Image} {
		if name != nil {
			take(*name)
		}
	}
	// The declaration names evidence by its place in the archive.
	evidence := func(name string) {
		take(name, strings.TrimPrefix(name, "outputs/"), strings.TrimPrefix(name, "evidence/files/"))
	}
	for _, level := range b.decl.Levels {
		evidence(level.File)
	}
	for _, n := range b.decl.Flow.Nodes {
		evidence(n.File)
	}
	for _, f := range x.Files {
		ok := f.Kind == "code"
		switch f.Op {
		case "modify":
			ok = ok && scripts[f.Path] != "" && scripts[f.Path] == f.Before && f.After != f.Before
		case "add":
			ok = ok && f.Before == "" && free(taken, f.Path) && slices.Contains(languages, path.Ext(f.Path)) &&
				slices.ContainsFunc(dirs, func(dir string) bool { return dir == "." || strings.HasPrefix(f.Path, dir+"/") })
			take(f.Path)
		default:
			ok = false
		}
		if !ok {
			return fmt.Errorf("%w: 代码变更不允许 %s %q", ErrScope, f.Op, f.Path)
		}
	}
	return nil
}

// free also refuses a file in place of a directory, and the reverse.
func free(taken map[string]bool, name string) bool {
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00") {
		return false
	}
	key := fold(name)
	top, _, _ := strings.Cut(key, "/")
	if run, _ := path.Match("run-*.json", top); run {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == ".DS_Store" || strings.HasPrefix(part, "._") {
			return false
		}
	}
	for old := range taken {
		if old == key || strings.HasPrefix(old, key+"/") || strings.HasPrefix(key, old+"/") {
			return false
		}
	}
	return true
}

// validateCode applies the key rules of the levers to the expected impact.
func (d *Dispatcher) validateCode(p *Proposal, b *baseData, unit string, selected map[string]bool) error {
	x := p.Code.Impact
	var want []string
	switch x.Scope {
	case "record":
		for _, k := range x.Keys {
			if !selected[k] {
				return ErrScope
			}
		}
		want = x.Keys
	case "group":
		want = []string{unit}
	case "class":
		want = b.class(unit)
	case "product":
		want = []string{b.product(unit)}
	}
	if !unique(x.Keys) || !slices.IsSorted(x.Keys) || !slices.Equal(x.Keys, want) || (len(want) == 0) != (x.Scope == "batch" || x.Scope == "definition") {
		return ErrScope
	}
	c, e := d.change(p.Code)
	if e != nil {
		return e
	}
	if e = b.admits(c); e != nil {
		return e
	}
	p.change = c
	return nil
}

// apply overlays the changed scripts on the base files and their manifest.
func (x *scriptChange) apply(m *baseline.Manifest, files map[string][]byte) {
	for _, f := range x.Files {
		files[f.Path] = x.Data[f.Path]
		if f.Op == "add" {
			m.Files = append(m.Files, baseline.Source{Path: f.Path, Role: "script", SHA256: f.After})
			continue
		}
		for i := range m.Files {
			if m.Files[i].Path == f.Path {
				m.Files[i].SHA256 = f.After
			}
		}
	}
}
func (x *scriptChange) note(id string) string {
	note := "；代码变更 " + id + "："
	for i, f := range x.Files {
		if i > 0 {
			note += "，"
		}
		note += f.Op + " " + f.Path
	}
	return note
}

func (p *Proposal) codeID() string {
	if p.Code == nil {
		return ""
	}
	return p.Code.ID
}
func (p *Proposal) derived() *baseline.CodeChange {
	if p.Code == nil {
		return nil
	}
	return &baseline.CodeChange{ID: p.Code.ID, SHA256: p.Code.SHA256}
}

func (x Impact) allows(b *baseData, key, unit string) bool {
	switch x.Scope {
	case "batch", "definition":
		return true
	case "group", "class":
		return slices.Contains(x.Keys, unit)
	case "product":
		return slices.Contains(x.Keys, b.product(unit))
	case "record":
		if key != "" {
			return slices.Contains(x.Keys, key)
		}
		return slices.ContainsFunc(x.Keys, func(k string) bool { return b.member(k, "unit") == unit })
	}
	return false
}

// reach names the scope and the keys that the proposal may change.
func (p *Proposal) reach() (string, []string) {
	if p.Code != nil {
		return p.Code.Impact.Scope, p.Code.Impact.Keys
	}
	c := p.Changes[0]
	return p.Scope, append(slices.Clone(c.Add), c.Remove...)
}

// codeGrant finds the grant for changed code when the researcher acts without
// an agent. A registered request keeps its identity. The review before the
// start still reads the latest policy.
func (d *Dispatcher) codeGrant(request, kind string, p *Proposal, b *baseData) (grantList, int, error) {
	if p.Code == nil || d.actor != nil {
		return "", 0, nil
	}
	s := d.store()
	old, e := s.Get(jobs.ID(request))
	if e == nil {
		if old.Kind != kind || old.Executor != policy.Local() || old.Proposal != p.ID || old.CodeChange != p.Code.ID {
			return "", 0, ErrConflict
		}
		return grantList(strings.Join(old.GrantIDs, ",")), old.PolicyVersion, nil
	}
	if !errors.Is(e, os.ErrNotExist) {
		return "", 0, e
	}
	rules, e := policy.Current(s, refs.Study{ID: b.commands.Study, Synthetic: b.decl.Synthetic})
	if e != nil {
		return "", 0, e
	}
	j := &jobs.Job{ID: jobs.ID(request), Exec: "registered", Runs: d.runs.Name(), Binding: jobBinding(request, kind, p.ID, p.ContentSHA256, nil)}
	j.CodeChange = p.Code.ID
	j.PolicyVersion = rules.Version
	o, e := d.objectFor(j, p, b)
	if e != nil {
		return "", 0, e
	}
	found := ""
	for _, g := range rules.Grants {
		j.GrantIDs = []string{g.ID}
		r, e := rules.Authorize(j, o, policy.Action(j, false))
		if e != nil {
			continue
		}
		if found == "" {
			found = g.ID
		}
		// Prefer a grant with something left. If none has, the review of the
		// registered job reports the limit.
		if _, e = budget.Check(s, j, r); e == nil {
			found = g.ID
			break
		}
	}
	if found == "" {
		return "", 0, policy.ErrDenied
	}
	return grantList(found), rules.Version, nil
}

func (d *Dispatcher) previewGrant(owner previewOwner, p *Proposal, b *baseData) (grantList, int, error) {
	ids, version, e := d.codeGrant(owner.jobRequest(), "preview", p, b)
	if e != nil {
		e = d.refuse(Request{Proposal: p.ID, RequestID: owner.Request}, p.Scope, e)
	}
	return ids, version, e
}
