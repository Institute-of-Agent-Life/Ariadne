package inventory

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func (l *lab) status(t testing.TB, dir string, run refs.Ref) RunScripts {
	t.Helper()
	all, err := l.ScriptStatus(context.Background(), study, dir)
	must(t, err)
	i := slices.IndexFunc(all, func(x RunScripts) bool { return x.Run == run })
	if i < 0 {
		t.Fatal("the run is not listed")
	}
	return all[i]
}

func states(x RunScripts) map[string]string {
	out := map[string]string{}
	for _, s := range x.Scripts {
		out[s.Path] = s.State
	}
	return out
}

func (x RunScripts) script(t testing.TB, path string) ScriptState {
	t.Helper()
	for _, s := range x.Scripts {
		if s.Path == path {
			return s
		}
	}
	t.Fatal(path)
	return ScriptState{}
}

func TestSampleScripts(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	_, run := withRuns(t, l, false)
	dir, before := samples+"project", state(t, samples+"project")
	x := l.status(t, dir, run)
	if got := states(x)["old.R"]; got != "missing" {
		t.Fatal("a script was mapped by nobody", got)
	}
	_, err := l.MapScripts(context.Background(), study, me, ScriptMapping{RequestID: "map", Entries: []MappingEntry{{run, "old.R", "new.R"}}}, dir)
	must(t, err)
	x = l.status(t, dir, run)
	got, want := states(x), answers(t).Inventory.Scripts
	if got["estimate.py"] != "missing" {
		t.Fatal(got)
	}
	delete(got, "estimate.py")
	equal(t, got, want)
	changed, moved := x.script(t, "b/analyse.R"), x.script(t, "c/analyse.R")
	if !changed.Rerun || changed.Label() != "待重跑" || changed.RunSHA256 == changed.CurrentSHA256 || changed.CurrentSHA256 == "" {
		t.Fatal(changed)
	}
	if moved.Rerun || moved.Label() != "" || !slices.Equal(moved.Candidates, []string{"a/analyse.R", "b/analyse.R"}) {
		t.Fatal(moved)
	}
	if len(x.Programs) != 1 || x.Programs[0].Argv[1] != "estimate.py" || len(x.Probes) != 1 || !strings.HasPrefix(x.Probes[0].Output, "3.") || len(x.Dependencies) != 1 || len(x.Outputs) == 0 || x.Outputs[0].SHA256 == "" {
		t.Fatal(x)
	}
	equal(t, state(t, dir), before)
}

func TestMapping(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := fresh(t)
	base, run := withRuns(t, l, false)
	b, err := os.ReadFile(samples + "legacy/old.R")
	must(t, err)
	dir := write(t, t.TempDir(), map[string]string{"new.R": string(b), "secrets/old.R": "x", "more/old.R": "y"})
	must(t, os.Symlink("more", dir+"/b"))
	good := ScriptMapping{RequestID: "m1", Entries: []MappingEntry{{run, "old.R", "new.R"}}}
	for name, c := range map[string]struct {
		want error
		by   refs.Actor
		edit func(*ScriptMapping, *MappingEntry)
	}{
		"by an assistant": {refs.ErrIdentity, refs.Assistant("job", "seat"), func(*ScriptMapping, *MappingEntry) {}},
		"nothing":         {refs.ErrInvalid, me, func(m *ScriptMapping, _ *MappingEntry) { m.Entries = nil }},
		"no such script":  {refs.ErrInvalid, me, func(_ *ScriptMapping, e *MappingEntry) { e.RunPath = "none.R" }},
		"an input":        {refs.ErrInvalid, me, func(_ *ScriptMapping, e *MappingEntry) { e.RunPath = "input.csv" }},
		"no such file":    {ErrMissing, me, func(_ *ScriptMapping, e *MappingEntry) { e.DirPath = "none.R" }},
		"hidden":          {ErrHidden, me, func(_ *ScriptMapping, e *MappingEntry) { e.DirPath = "Secrets/old.R" }},
		"link":            {ErrLink, me, func(_ *ScriptMapping, e *MappingEntry) { e.DirPath = "b/old.R" }},
		"other run":       {errRevoked, me, func(_ *ScriptMapping, e *MappingEntry) { e.Run.SHA256 = strings.Repeat("0", 64) }},
		"other study":     {refs.ErrInvalid, me, func(_ *ScriptMapping, e *MappingEntry) { e.Run.Study.Synthetic = false }},
		"same run": {refs.ErrInvalid, me, func(m *ScriptMapping, _ *MappingEntry) {
			m.Entries, m.Successions = nil, []MappingSuccess{{"old.R", run, run}}
		}},
		"no such script later": {refs.ErrInvalid, me, func(m *ScriptMapping, _ *MappingEntry) {
			older, newer := inOrder(t, l, base, run)
			m.Entries, m.Successions = nil, []MappingSuccess{{l.only(t, older, newer), older, newer}}
		}},
	} {
		m := ScriptMapping{RequestID: "bad", Entries: []MappingEntry{good.Entries[0]}}
		c.edit(&m, &m.Entries[0])
		_, err := l.MapScripts(ctx, study, c.by, m, dir)
		if err == nil || strings.Contains(err.Error(), dir) {
			t.Fatal(name, err)
		}
		is(t, err, c.want)
	}
	if got := l.status(t, dir, run); got.script(t, "b/analyse.R").State != "unknown" || !slices.Equal(got.script(t, "old.R").Candidates, []string{"more/old.R"}) {
		t.Fatal(got.Scripts)
	}
	o, err := l.MapScripts(ctx, study, me, good, dir)
	m := decode[ScriptMap](t, o, err)
	if m.Entries[0].SHA256 == "" || m.Entries[0].By != me || m.Entries[0].At.IsZero() {
		t.Fatal(m)
	}
	// The mapping stays when the file changes, and the state follows the file.
	if s := l.status(t, dir, run).script(t, "old.R"); s.State != "renamed" || s.Rerun {
		t.Fatal(s)
	}
	write(t, dir, map[string]string{"new.R": "changed"})
	if s := l.status(t, dir, run).script(t, "old.R"); s.State != "changed" || !s.Rerun || s.DirPath != "new.R" {
		t.Fatal(s)
	}
	must(t, os.Remove(dir+"/new.R"))
	if s := l.status(t, dir, run).script(t, "old.R"); s.State != "moved_candidate" {
		t.Fatal(s)
	}
	_, err = l.MapScripts(ctx, study, me, ScriptMapping{RequestID: "m2", BaseVersion: 1, Entries: []MappingEntry{{run, "old.R", ""}}}, dir)
	must(t, err)
	if _, m, err = l.ScriptMap(study); err != nil || len(m.Entries) != 0 {
		t.Fatal(m, err)
	}
	l.pause = func(string) { l.distrust[run.ID] = true }
	_, err = l.MapScripts(ctx, study, me, ScriptMapping{RequestID: "m3", BaseVersion: 2, Entries: []MappingEntry{{run, "old.R", "more/old.R"}}}, dir)
	is(t, err, errRevoked)
	if all, err := l.ScriptStatus(ctx, study, dir); err != nil || len(all) != 1 || all[0].Run != base {
		t.Fatal("a run that is no longer trusted is compared", all, err)
	}
	l.refuse = func(_ string, targets []Target) error {
		if len(targets) > 0 && targets[0].Run == "" {
			return errRevoked
		}
		return nil
	}
	_, err = l.ScriptStatus(ctx, study, samples+"project")
	is(t, err, nil)
	write(t, dir, map[string]string{"estimate.py": "x"})
	_, err = l.ScriptStatus(ctx, study, dir)
	is(t, err, errRevoked)
}

func inOrder(t testing.TB, l *lab, a, b refs.Ref) (older, newer refs.Ref) {
	t.Helper()
	x, err := l.evidence(study, a, useScripts)
	must(t, err)
	y, err := l.evidence(study, b, useScripts)
	must(t, err)
	if x.record.StartedAt < y.record.StartedAt {
		return a, b
	}
	return b, a
}

// only is a script that the newer run does not have, or one that neither has.
func (l *lab) only(t testing.TB, older, newer refs.Ref) string {
	t.Helper()
	x, err := l.evidence(study, older, useScripts)
	must(t, err)
	y, err := l.evidence(study, newer, useScripts)
	must(t, err)
	for _, f := range x.files("script") {
		if !slices.Contains(y.files("script"), f) {
			return f
		}
	}
	return "none.R"
}

// rerun runs the sample study again after a change of its files.
func (l *lab) rerun(t testing.TB, edit func(dir string, m map[string]any), derived bool) refs.Ref {
	t.Helper()
	dir := t.TempDir()
	must(t, os.CopyFS(dir, os.DirFS(samples+"models/base")))
	b, err := os.ReadFile(dir + "/manifest.json")
	must(t, err)
	var m map[string]any
	must(t, json.Unmarshal(b, &m))
	edit(dir, m)
	save := func() {
		b, err := json.Marshal(m)
		must(t, err)
		must(t, os.WriteFile(dir+"/manifest.json", b, 0600))
	}
	save()
	m["confirmation"].(map[string]any)["digest"], err = baseline.Digest(dir + "/manifest.json")
	must(t, err)
	save()
	var line string
	var code int
	if derived {
		line, code, err = baseline.RunDerived(dir+"/manifest.json", l.Runs, func(*baseline.Derivation, string) error { return nil })
	} else {
		line, code, err = baseline.Run(dir+"/manifest.json", l.Runs)
	}
	must(t, err)
	if code != 0 {
		t.Fatal(line)
	}
	v, err := baseline.OpenVerified(filepath.Join(l.Runs, strings.Fields(line)[1]))
	must(t, err)
	defer v.Close()
	r := refs.Ref{Study: study, Kind: "run", ID: v.Record.RunID, SHA256: v.RunSHA256()}
	l.runs = append(l.runs, r)
	return r
}

// touch adds a comment to the script and registers the new digest.
func touch(t testing.TB, dir string, m map[string]any) string {
	t.Helper()
	b, err := os.ReadFile(dir + "/estimate.py")
	must(t, err)
	text := string(b) + "\n# another line\n"
	must(t, os.WriteFile(dir+"/estimate.py", []byte(text), 0600))
	for _, f := range m["files"].([]any) {
		if x := f.(map[string]any); x["path"] == "estimate.py" {
			x["sha256"] = fs.Hash([]byte(text))
			m["reference"].(map[string]any)["file_sha256"].(map[string]any)["estimate.py"] = x["sha256"]
		}
	}
	return text
}

func TestSuccession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := fresh(t)
	base, _ := withRuns(t, l, false)
	var text string
	next := l.rerun(t, func(dir string, m map[string]any) { text = touch(t, dir, m) }, false)
	dir := write(t, t.TempDir(), map[string]string{"estimate.py": text})
	if s := l.status(t, dir, base).script(t, "estimate.py"); s.State != "changed" || !s.Rerun {
		t.Fatal(s)
	}
	if s := l.status(t, dir, next).script(t, "estimate.py"); s.State != "same" || s.Rerun {
		t.Fatal(s)
	}
	link := func(id string, version int, older, newer refs.Ref) error {
		_, err := l.MapScripts(ctx, study, me, ScriptMapping{RequestID: id, BaseVersion: version, Successions: []MappingSuccess{{"estimate.py", older, newer}}}, dir)
		return err
	}
	is(t, link("turned", 0, next, base), refs.ErrInvalid)
	must(t, link("s", 0, base, next))
	if s := l.status(t, dir, base).script(t, "estimate.py"); s.State != "changed" || s.Rerun || s.SucceededBy == nil || *s.SucceededBy != next {
		t.Fatal(s)
	}
	// Another change needs another run.
	write(t, dir, map[string]string{"estimate.py": text + "# more\n"})
	for _, r := range []refs.Ref{base, next} {
		if s := l.status(t, dir, r).script(t, "estimate.py"); !s.Rerun || s.SucceededBy != nil {
			t.Fatal(s)
		}
	}
	write(t, dir, map[string]string{"estimate.py": text})
	l.distrust[next.ID] = true
	if s := l.status(t, dir, base).script(t, "estimate.py"); !s.Rerun {
		t.Fatal("a run that is not trusted took the place of another", s)
	}
}

func TestDerivedRun(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	base, _ := withRuns(t, l, false)
	derive := func(dir string, m map[string]any) {
		m["derivation"] = map[string]any{"proposal": "n1", "content_sha256": strings.Repeat("1", 64), "base_run": base.ID, "base_run_sha256": base.SHA256, "changes": []any{},
			"preview": map[string]any{"version": 1, "sha256": strings.Repeat("2", 64)}, "mode": "run", "request_id": "r1", "authorization": "a1", "item": 0, "sweep_key": "",
			"code_change": map[string]any{"id": "c1", "sha256": strings.Repeat("3", 64)}}
		touch(t, dir, m)
		m["reference"] = map[string]any{"kind": "none", "files": map[string]any{}, "commands": map[string]any{}, "file_sha256": map[string]any{}, "env": map[string]any{}}
	}
	run := l.rerun(t, derive, true)
	b, err := os.ReadFile(samples + "models/base/estimate.py")
	must(t, err)
	dir := write(t, t.TempDir(), map[string]string{"estimate.py": string(b)})
	// The copy with the change was never in the directory. What counts is the
	// script that it was made from.
	x := l.status(t, dir, run)
	if s := x.script(t, "estimate.py"); x.Origin != base || s.State != "same" || s.Rerun {
		t.Fatal(x)
	}
	write(t, dir, map[string]string{"estimate.py": "changed"})
	if s := l.status(t, dir, run).script(t, "estimate.py"); s.State != "changed" || !s.Rerun {
		t.Fatal(s)
	}
	l.distrust[base.ID] = true
	if x = l.status(t, dir, run); x.Problem != "origin_unread" || len(x.Scripts) != 0 {
		t.Fatal(x)
	}
}

// A table may name its script as it is called in the directory now.
func TestMappedScriptInTable(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	dir := l.project(t)
	write(t, dir, map[string]string{"code/model.py": "x"})
	r := sampleColumns(t)["confirmed"].request()
	r.Columns[0].Script = "code/model.py"
	o, _ := l.imported(t, r, dir)
	if _, c := l.confirm(t, o.Ref, "A", run, dir); c.Status != Contradicted {
		t.Fatal(c.Status)
	}
	_, err := l.MapScripts(context.Background(), study, me, ScriptMapping{RequestID: "map", Entries: []MappingEntry{{run, "estimate.py", "code/model.py"}}}, dir)
	must(t, err)
	if status, reasons := l.now(t, o.Ref.ID, dir, "A"); status != Reproduced {
		t.Fatal(status, reasons)
	}
}
