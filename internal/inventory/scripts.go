package inventory

import (
	"cmp"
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
func (m ScriptMap) find(run refs.Ref, script string) string {
	for _, e := range m.Entries {
		if e.Run == run && e.RunPath == script {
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
	r, m, err := s.scriptMap(study)
	if err == nil {
		err = s.cleared(study, m)
	}
	if err != nil {
		return refs.Ref{}, ScriptMap{}, err
	}
	return r, m, nil
}

func (m ScriptMap) covers() (string, []Target) {
	out := []Target{}
	for _, e := range m.Entries {
		out = append(out, ofRun(e.Run), Target{Path: e.DirPath, SHA256: e.SHA256})
	}
	for _, x := range m.Successions {
		out = append(out, ofRun(x.Older), ofRun(x.Newer))
	}
	return useScripts, out
}

// scriptMap is for what looks at single entries and gives none of them out.
func (s *Store) scriptMap(study refs.Study) (r refs.Ref, m ScriptMap, err error) {
	err = s.Journal.Read(study, []refs.Lock{refs.Library}, func(v *refs.View) error {
		r, m, err = scriptMap(v)
		return err
	})
	return r, m, err
}

// scriptMap is for a caller that holds the lock already.
func scriptMap(v *refs.View) (refs.Ref, ScriptMap, error) {
	o, err := v.Latest("script_map", refs.Sole)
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
	p.read = 0 // the names were counted, and what follows is read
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
	info, err := f.Stat()
	if err != nil {
		return "", ErrMoving
	}
	if err = t.count(rel, info.Size()); err != nil {
		return "", err
	}
	r, err := digest(t.ctx, f, 0)
	if t.ctx.Err() != nil {
		return "", t.ctx.Err()
	}
	if err != nil || !r.steady {
		return "", ErrMoving
	}
	t.sums[rel] = r.sha256
	return r.sha256, nil
}

// state compares one script. A file of the same name in another folder is only
// offered, because the name alone does not make it that script. What is too large
// ends the whole comparison, and is no state of a script.
func (t *tree) state(script, sha, mapped string) (ScriptState, error) {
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
		return x, nil
	}
	sum, err := t.sum(x.DirPath)
	var limit *Limit
	if errors.As(err, &limit) || t.ctx.Err() != nil {
		return x, err
	}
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
	return x, nil
}

// ScriptStatus compares the scripts of every trusted run with a directory.
func (s *Store) ScriptStatus(ctx context.Context, study refs.Study, dir string) ([]RunScripts, error) {
	if err := s.allowed(study, useScripts); err != nil {
		return nil, err
	}
	if s.Trust == nil {
		return nil, ErrUnwired
	}
	if err := s.apart(dir); err != nil {
		return nil, err
	}
	runs, err := s.Trust.Trusted(study)
	if err != nil {
		return nil, err
	}
	_, m, err := s.scriptMap(study)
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
		x, err := a.scripts(r, t, m)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	targets := []Target{}
	for rel, sum := range t.sums {
		targets = append(targets, Target{Path: rel, SHA256: sum})
	}
	for _, e := range a.runs {
		targets = append(targets, ofRun(e.run))
	}
	for _, x := range m.Entries { // what an entry was made of counts, whatever became of the file
		if e := a.runs[x.Run.ID]; e != nil && e.run == x.Run {
			targets = append(targets, Target{Path: x.DirPath, SHA256: x.SHA256})
		}
	}
	if err = s.clearedFor(study, useScripts, targets); err != nil {
		return nil, err
	}
	return out, nil
}

func (a *opened) scripts(r refs.Ref, t *tree, m ScriptMap) (RunScripts, error) {
	x := RunScripts{Run: r, Origin: r, Programs: []Program{}, Dependencies: []baseline.Source{}, Probes: []Probe{}, Outputs: []Produced{}, Scripts: []ScriptState{}}
	e, err := a.open(r)
	if err != nil {
		x.Problem = "run_unread"
		return x, nil
	}
	x.executed(e)
	from, err := a.origin(e)
	if err != nil {
		x.Problem = "origin_unread"
		return x, nil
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
		mapped := m.find(r, f.Path)
		if mapped == "" {
			mapped = m.find(from.run, f.Path)
		}
		if source[f.Path] == "" { // the change of the run added it
			x.Scripts = append(x.Scripts, ScriptState{Path: f.Path, State: "unknown", RunSHA256: f.SHA256, Candidates: []string{}})
			continue
		}
		state, err := t.state(f.Path, source[f.Path], mapped)
		if err != nil {
			return x, err
		}
		if state.Rerun {
			state.SucceededBy = a.successor(r, f.Path, state.CurrentSHA256, m)
			state.Rerun = state.SucceededBy == nil
		}
		x.Scripts = append(x.Scripts, state)
	}
	return x, nil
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
// it is now. Each step goes on with the path that the script has in the run found.
func (a *opened) successor(r refs.Ref, script, sum string, m ScriptMap) *refs.Ref {
	for range m.Successions {
		i := slices.IndexFunc(m.Successions, func(x Succession) bool { return x.Older == r && x.Path == script })
		if i < 0 {
			return nil
		}
		next, err := a.open(m.Successions[i].Newer)
		if err != nil {
			return nil
		}
		if script = m.renamed(r, script, next); script == "" {
			return nil
		}
		if r = next.run; next.script(script) == sum {
			return &r
		}
	}
	return nil
}

// renamed is the path of a script of one run in a later run, or nothing. What the
// researcher said of both runs decides. Without that a name has to be the only one
// that fits, because which of two is meant is not for the program to choose.
func (m ScriptMap) renamed(older refs.Ref, script string, newer *evidence) string {
	at := m.find(older, script)
	now := cmp.Or(at, script)
	var said, same []string
	for _, p := range newer.files("script") {
		switch to := m.find(newer.run, p); {
		case to == now && at != "":
			said = append(said, p)
		case to == "" && (p == now || p == script), at == "" && to == now, at == "" && p == script:
			same = append(same, p)
		}
	}
	if len(said) == 0 {
		said = same
	}
	if len(said) != 1 {
		return ""
	}
	return said[0]
}

// script is the digest of a script in a run, or nothing.
func (e *evidence) script(name string) string {
	for _, f := range e.manifest.Files {
		if f.Role == "script" && f.Path == name {
			return f.SHA256
		}
	}
	return ""
}

// ScriptMapping adds to the map. An entry replaces an older one for the same
// script, and one without a file takes it away. So does a succession without a
// later run. To take something away no run is read, because it may be the reason
// that the run is not to be used any more.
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
	return s.put(study, by, h, "script_map", r, dir, func() error {
		return a.named(ctx, r, dir, sums)
	}, func(tx *refs.Tx) (covered, error) {
		s.at("map")
		for _, e := range a.runs {
			if err := s.unchanged(ctx, e); err != nil {
				return nil, err
			}
		}
		if err := a.still(ctx, dir, sums); err != nil {
			return nil, err
		}
		m, err := base[ScriptMap](&tx.View, "script_map", h)
		if err != nil {
			return nil, err
		}
		return m.with(r, sums, a.runs, tx.By(), tx.At())
	})
}

// still reads the named files again just before the map is published.
func (a *opened) still(ctx context.Context, dir string, sums map[string]string) error {
	p, err := a.Store.open(dir)
	if err != nil {
		return err
	}
	defer p.close()
	t := &tree{project: p, ctx: ctx, sums: map[string]string{}}
	for rel, was := range sums {
		if now, err := t.sum(rel); err != nil {
			return err
		} else if now != was {
			return ErrMoving
		}
	}
	return nil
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
		if x.DirPath == "" {
			continue
		}
		e, err := a.open(x.Run)
		if err != nil {
			return err
		}
		if !slices.Contains(e.files("script"), x.RunPath) {
			return invalid("entries.run_path")
		}
		if !relative(x.DirPath) {
			return invalid("entries.dir_path")
		}
		if _, err = t.sum(x.DirPath); err != nil {
			return err
		}
	}
	for _, x := range r.Successions {
		if x.Newer == (refs.Ref{}) {
			continue
		}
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
		n := len(out.Entries)
		out.Entries = slices.DeleteFunc(out.Entries, func(e Mapped) bool { return e.Run == x.Run && e.RunPath == x.RunPath })
		if x.DirPath == "" && len(out.Entries) == n {
			return out, invalid("entries.run_path")
		}
		if x.DirPath != "" {
			out.Entries = append(out.Entries, Mapped{x.Run, x.RunPath, x.DirPath, sums[x.DirPath], by, at})
		}
	}
	for _, x := range r.Successions {
		n := len(out.Successions)
		out.Successions = slices.DeleteFunc(out.Successions, func(s Succession) bool { return s.Older == x.Older && s.Path == x.Path })
		if x.Newer == (refs.Ref{}) {
			if len(out.Successions) == n {
				return out, invalid("successions.path")
			}
			continue
		}
		if out.renamed(x.Older, x.Path, runs[x.Newer.ID]) == "" {
			return out, invalid("successions.path")
		}
		out.Successions = append(out.Successions, Succession{x.Path, x.Older, x.Newer, by, at})
	}
	return out, nil
}
