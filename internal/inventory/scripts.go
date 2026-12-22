package inventory

import (
	"context"
	"errors"
	"os"
	"path"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// ScriptMap says which file of the directory is a script that a run kept under
// another path, and which run came after another one. Only the researcher does.
type ScriptMap struct {
	Entries     []Mapped     `json:"entries"`
	Successions []Succession `json:"successions"`
}

// Mapped holds the digest that the file had when it was named. The file may
// change later: it is still that script, and its state is looked up again.
type Mapped struct {
	Run     refs.Ref   `json:"run"`
	RunPath string     `json:"run_path"`
	DirPath string     `json:"dir_path"`
	SHA256  string     `json:"sha256"`
	By      refs.Actor `json:"by"`
	At      time.Time  `json:"at"`
}

type Succession struct {
	Path  string     `json:"path"`
	Older refs.Ref   `json:"older"`
	Newer refs.Ref   `json:"newer"`
	By    refs.Actor `json:"by"`
	At    time.Time  `json:"at"`
}

// find is the file that stands for a script of a run, or nothing.
func (m ScriptMap) find(run, script string) string {
	for _, e := range m.Entries {
		if e.Run.ID == run && e.RunPath == script {
			return e.DirPath
		}
	}
	return ""
}

// ScriptState compares one script of a run with the directory.
type ScriptState struct {
	Path          string    `json:"path"`     // in the run
	DirPath       string    `json:"dir_path"` // in the directory
	State         string    `json:"state"`    // same, renamed, changed, missing, moved_candidate or unknown
	RunSHA256     string    `json:"run_sha256"`
	CurrentSHA256 string    `json:"current_sha256"`
	Candidates    []string  `json:"candidates"` // files of the same name in other folders
	Rerun         bool      `json:"rerun"`      // the results are older than the script
	SucceededBy   *refs.Ref `json:"succeeded_by"`
}

// Label is what the tree shows beside the run.
func (s ScriptState) Label() string {
	if s.Rerun {
		return "待重跑"
	}
	return ""
}

// RunScripts shows a run beside the directory: what it executed, with what, and
// what came out last.
type RunScripts struct {
	Run          refs.Ref          `json:"run"`
	Origin       refs.Ref          `json:"origin"`  // a derived run took its scripts from this one
	Problem      string            `json:"problem"` // why nothing could be compared
	Programs     []Program         `json:"programs"`
	Dependencies []baseline.Source `json:"dependencies"`
	Probes       []Probe           `json:"probes"`
	Outputs      []Produced        `json:"outputs"`
	Scripts      []ScriptState     `json:"scripts"`
}

type Program struct {
	Step    string   `json:"step"`
	Program string   `json:"program"`
	Argv    []string `json:"argv"`
}

type Probe struct {
	Name   string `json:"name"`
	Output string `json:"output"`
}

type Produced struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// ScriptMap reads the newest map, which may be empty.
func (s *Store) ScriptMap(study refs.Study) (refs.Ref, ScriptMap, error) {
	var o refs.Object
	err := s.Journal.Read(study, []refs.Lock{refs.Library}, func(v *refs.View) (err error) { o, err = v.Latest("script_map", refs.Sole); return err })
	if errors.Is(err, refs.ErrNotFound) {
		return refs.Ref{}, ScriptMap{Entries: []Mapped{}, Successions: []Succession{}}, nil
	}
	if err != nil {
		return refs.Ref{}, ScriptMap{}, err
	}
	m, err := refs.Read[ScriptMap](o)
	return o.Ref, m, err
}

// opened keeps the runs that one question has opened.
type opened struct {
	*Store
	study refs.Study
	runs  map[string]*evidence
}

func (a *opened) open(r refs.Ref) (*evidence, error) {
	if e := a.runs[r.ID]; e != nil && e.run == r {
		return e, nil
	}
	e, err := a.evidence(a.study, r, useScripts)
	if err == nil {
		a.runs[r.ID] = e
	}
	return e, err
}

// origin follows a derived run to the run whose scripts the researcher wrote. A
// derived run has a copy that the core made, and maybe changed.
func (a *opened) origin(e *evidence) (*evidence, error) {
	seen := map[string]bool{}
	for e.record.Derivation != nil {
		if seen[e.run.ID] {
			return nil, ErrRun
		}
		seen[e.run.ID] = true
		d := e.record.Derivation
		var err error
		if e, err = a.open(refs.Ref{Study: a.study, Kind: "run", ID: d.BaseRun, SHA256: d.BaseRunSHA256}); err != nil {
			return nil, err
		}
	}
	return e, nil
}

// tree is a directory of which only the names are known until a file is asked
// for.
type tree struct {
	*project
	*walker
	ctx   context.Context
	files map[string]bool
	named map[string][]string // by their last name
	sums  map[string]string
}

func (p *project) tree(ctx context.Context) (*tree, error) {
	t := &tree{project: p, ctx: ctx, files: map[string]bool{}, named: map[string][]string{}, sums: map[string]string{}}
	var err error
	t.walker, err = p.walk(ctx, func(_ *os.Root, name, rel string, _ os.FileInfo) error {
		t.files[rel], t.named[name] = true, append(t.named[name], rel)
		return nil
	})
	return t, err
}

func (t *tree) sum(rel string) (string, error) {
	if sum := t.sums[rel]; sum != "" {
		return sum, nil
	}
	f, err := t.file(rel)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || info.Size() > t.project.limits.file {
		return "", &Limit{"文件过大", rel}
	}
	r, err := digest(t.ctx, f, 0)
	if err != nil {
		return "", err
	}
	if !r.steady {
		return "", ErrMoving
	}
	t.sums[rel] = r.sha256
	return r.sha256, nil
}

// state compares one script. A file of the same name in another folder is only
// offered, because the name alone does not make it that script.
func (t *tree) state(script, sha, mapped string) ScriptState {
	x := ScriptState{Path: script, DirPath: script, RunSHA256: sha, Candidates: []string{}}
	if mapped != "" {
		x.DirPath = mapped
	}
	if !t.files[x.DirPath] {
		x.State = "missing"
		if t.shut(x.DirPath) {
			x.State = "unknown"
		} else if list := t.named[path.Base(script)]; len(list) > 0 {
			x.State, x.Candidates = "moved_candidate", list
		}
		x.DirPath = ""
		return x
	}
	sum, err := t.sum(x.DirPath)
	x.CurrentSHA256 = sum
	switch {
	case err != nil:
		x.State = "unknown"
	case sum != sha:
		x.State, x.Rerun = "changed", true
	case x.DirPath != script:
		x.State = "renamed"
	default:
		x.State = "same"
	}
	return x
}

// ScriptStatus compares the scripts of every trusted run with a directory.
func (s *Store) ScriptStatus(ctx context.Context, study refs.Study, dir string) ([]RunScripts, error) {
	if err := s.allowed(study, useScripts); err != nil {
		return nil, err
	}
	if s.Trust == nil {
		return nil, ErrUnwired
	}
	runs, err := s.Trust.Trusted(study)
	if err != nil {
		return nil, err
	}
	_, m, err := s.ScriptMap(study)
	if err != nil {
		return nil, err
	}
	p, err := s.open(dir)
	if err != nil {
		return nil, err
	}
	defer p.close()
	t, err := p.tree(ctx)
	if err != nil {
		return nil, err
	}
	a := &opened{s, study, map[string]*evidence{}}
	out := []RunScripts{}
	for _, r := range runs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out = append(out, a.scripts(r, t, m))
	}
	targets := []Target{}
	for rel, sum := range t.sums {
		targets = append(targets, Target{Path: rel, SHA256: sum})
	}
	return out, s.allowed(study, useScripts, targets...)
}

func (a *opened) scripts(r refs.Ref, t *tree, m ScriptMap) RunScripts {
	x := RunScripts{Run: r, Origin: r, Programs: []Program{}, Dependencies: []baseline.Source{}, Probes: []Probe{}, Outputs: []Produced{}, Scripts: []ScriptState{}}
	e, err := a.open(r)
	if err != nil {
		x.Problem = "run_unread"
		return x
	}
	x.executed(e)
	from, err := a.origin(e)
	if err != nil {
		x.Problem = "origin_unread"
		return x
	}
	x.Origin = from.run
	source := map[string]string{}
	for _, f := range from.manifest.Files {
		source[f.Path] = f.SHA256
	}
	for _, f := range e.manifest.Files {
		if f.Role != "script" {
			continue
		}
		mapped := m.find(r.ID, f.Path)
		if mapped == "" {
			mapped = m.find(from.run.ID, f.Path)
		}
		if source[f.Path] == "" { // the change of the run added it
			x.Scripts = append(x.Scripts, ScriptState{Path: f.Path, State: "unknown", RunSHA256: f.SHA256, Candidates: []string{}})
			continue
		}
		state := t.state(f.Path, source[f.Path], mapped)
		if state.Rerun {
			state.SucceededBy = a.successor(r, f.Path, state.CurrentSHA256, m)
			state.Rerun = state.SucceededBy == nil
		}
		x.Scripts = append(x.Scripts, state)
	}
	return x
}

func (x *RunScripts) executed(e *evidence) {
	for _, step := range e.record.Steps {
		for _, stage := range step.Stages {
			x.Programs = append(x.Programs, Program{step.Name, stage.Program, stage.Argv})
		}
	}
	for _, f := range e.manifest.Files {
		if f.Role != "script" {
			x.Dependencies = append(x.Dependencies, f)
		}
	}
	x.Probes = append(x.Probes, e.probes...)
	for _, o := range e.record.Outputs {
		x.Outputs = append(x.Outputs, Produced{o.Path, o.SHA256})
	}
}

// successor finds a later run, named by the researcher, that used the script as
// it is now.
func (a *opened) successor(r refs.Ref, script, sum string, m ScriptMap) *refs.Ref {
	for range m.Successions {
		i := slices.IndexFunc(m.Successions, func(x Succession) bool { return x.Older == r && x.Path == script })
		if i < 0 {
			return nil
		}
		r = m.Successions[i].Newer
		e, err := a.open(r)
		if err != nil {
			return nil
		}
		if e.script(m, script) == sum {
			return &r
		}
	}
	return nil
}

// script is the digest of a script in a run, which may keep it under the path
// that it has in the directory now.
func (e *evidence) script(m ScriptMap, script string) string {
	for _, f := range e.manifest.Files {
		if f.Role == "script" && (f.Path == script || slices.ContainsFunc(m.Entries, func(x Mapped) bool { return x.RunPath == script && x.DirPath == f.Path })) {
			return f.SHA256
		}
	}
	return ""
}

// ScriptMapping adds to the map. An entry replaces an older one for the same
// script, and one without a file takes it away.
type ScriptMapping struct {
	RequestID   string           `json:"request_id"`
	BaseVersion int              `json:"base_version"`
	Entries     []MappingEntry   `json:"entries"`
	Successions []MappingSuccess `json:"successions"`
}

type MappingEntry struct {
	Run     refs.Ref `json:"run"`
	RunPath string   `json:"run_path"`
	DirPath string   `json:"dir_path"`
}

type MappingSuccess struct {
	Path  string   `json:"path"`
	Older refs.Ref `json:"older"`
	Newer refs.Ref `json:"newer"`
}

// MapScripts writes a new version of the map.
func (s *Store) MapScripts(ctx context.Context, study refs.Study, by refs.Actor, r ScriptMapping, dir string) (refs.Object, error) {
	if len(r.Entries)+len(r.Successions) == 0 {
		return refs.Object{}, invalid("entries")
	}
	a := &opened{s, study, map[string]*evidence{}}
	sums := map[string]string{}
	h := Head{RequestID: r.RequestID, ID: refs.Sole, BaseVersion: r.BaseVersion}
	return s.put(study, by, h, "script_map", r, func() error {
		if err := s.allowed(study, useScripts); err != nil {
			return err
		}
		return a.named(ctx, r, dir, sums)
	}, func(tx *refs.Tx) (any, error) {
		s.at("map")
		for _, e := range a.runs {
			if err := errors.Join(s.trusted(study, e.run), s.allowed(study, useScripts, Target{Run: e.run.ID, SHA256: e.run.SHA256})); err != nil {
				return nil, err
			}
		}
		for rel, sum := range sums {
			if err := s.allowed(study, useScripts, Target{Path: rel, SHA256: sum}); err != nil {
				return nil, err
			}
		}
		m, err := base[ScriptMap](&tx.View, "script_map", h)
		if err != nil {
			return nil, err
		}
		return m.with(r, sums, a.runs, tx.By(), tx.At())
	})
}

// named checks that the runs have the scripts, and reads the files.
func (a *opened) named(ctx context.Context, r ScriptMapping, dir string, sums map[string]string) error {
	p, err := a.Store.open(dir)
	if err != nil {
		return err
	}
	defer p.close()
	t := &tree{project: p, ctx: ctx, sums: sums}
	for _, x := range r.Entries {
		e, err := a.open(x.Run)
		if err != nil {
			return err
		}
		if !slices.Contains(e.files("script"), x.RunPath) {
			return invalid("entries.run_path")
		}
		if x.DirPath == "" {
			continue
		}
		if _, err = t.sum(x.DirPath); err != nil {
			return err
		}
	}
	for _, x := range r.Successions {
		older, err := a.open(x.Older)
		if err != nil {
			return err
		}
		newer, err := a.open(x.Newer)
		if err != nil {
			return err
		}
		from, one := time.Parse(time.RFC3339Nano, older.record.StartedAt)
		to, two := time.Parse(time.RFC3339Nano, newer.record.StartedAt)
		if one != nil || two != nil || !to.After(from) || !slices.Contains(older.files("script"), x.Path) {
			return invalid("successions")
		}
	}
	return nil
}

func (m ScriptMap) with(r ScriptMapping, sums map[string]string, runs map[string]*evidence, by refs.Actor, at time.Time) (ScriptMap, error) {
	out := ScriptMap{append([]Mapped{}, m.Entries...), append([]Succession{}, m.Successions...)}
	for _, x := range r.Entries {
		out.Entries = slices.DeleteFunc(out.Entries, func(e Mapped) bool { return e.Run == x.Run && e.RunPath == x.RunPath })
		if x.DirPath != "" {
			out.Entries = append(out.Entries, Mapped{x.Run, x.RunPath, x.DirPath, sums[x.DirPath], by, at})
		}
	}
	for _, x := range r.Successions {
		if runs[x.Newer.ID].script(out, x.Path) == "" {
			return out, invalid("successions.path")
		}
		out.Successions = slices.DeleteFunc(out.Successions, func(s Succession) bool { return s.Older == x.Older && s.Path == x.Path })
		out.Successions = append(out.Successions, Succession{x.Path, x.Older, x.Newer, by, at})
	}
	return out, nil
}
