package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func TestAtomicSource(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	for _, point := range []string{"source-created", "source-manifest-writing"} {
		for _, kind := range []string{"cli", "http"} {
			t.Run(kind+"/"+point, func(t *testing.T) {
				in := input(f.base, "batch", "", Change{Lever: "dedupe", Old: "merge", New: "keep"})
				in.RequestID = kind + point
				p := f.propose(t, in)
				send := func() (*Preview, error) {
					if kind == "cli" {
						return f.Preview(p.ID)
					}
					return f.PreviewRequest(in.RequestID, p.ID)
				}
				f.interrupt = stopAt(point)
				_, e := send()
				if !errors.Is(e, errStopped) {
					t.Errorf("source interruption %s missed: %v", point, e)
				}
				f.reopen(t)
				v, e := send()
				must(t, e)
				if v.Status != "succeeded" {
					t.Fatal(v.Status)
				}
				file := filepath.Join(f.work, p.source(), "manifest.json")
				raw := read(t, file)
				must(t, os.WriteFile(file, append(raw, ' '), 0600))
				_, e = f.Preview(p.ID)
				if !errors.Is(e, ErrStale) {
					t.Fatal("changed source accepted", e)
				}
			})
		}
	}
}
func TestInnerIndexReplacement(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	p := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "merge", New: "keep"}))
	v, e := f.PreviewRequest("rotate", p.ID)
	must(t, e)
	for _, name := range []string{"same", "different"} {
		t.Run(name, func(t *testing.T) {
			changed := false
			f.interrupt = func(s string) error {
				if s == "http-index-before-open" && !changed {
					changed = true
					path := "http-requests/preview/rotate.json"
					return replace(f.Dispatcher.work, path, read(t, filepath.Join(f.work, path)))
				}
				return nil
			}
			defer func() { f.interrupt = nil }()
			id := p.ID
			if name == "different" {
				id = "other"
			}
			got, e := f.PreviewRequest("rotate", id)
			t.Logf("replacement=%v err=%v", changed, e)
			if !changed || name == "same" && (e != nil || got.Version != v.Version) || name == "different" && !errors.Is(e, ErrConflict) {
				t.Fatal("identity race not retried", e)
			}
		})
	}
}
func TestLegacyLedger(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	req := f.independent(t, "legacy")
	v := f.execute(t, req, 0)
	for _, p := range []string{"jobs", "events.jsonl", "tasks"} {
		must(t, os.RemoveAll(filepath.Join(f.work, p)))
	}
	file := filepath.Join(f.work, "requests", req.RequestID+".json")
	var b Binding
	must(t, json.Unmarshal(read(t, file), &b))
	save(t, file, b)
	f.reopen(t)
	got, e := f.Run(req)
	must(t, e)
	if got.Run != v.Run {
		t.Fatal(got)
	}
	// Such a run has no job, and is still a base.
	_, e = f.Levers(v.Run)
	must(t, e)
	req.RequestID += "-new"
	_, e = f.Run(req)
	if e == nil || !strings.Contains(e.Error(), "额度") {
		t.Fatal(e)
	}
}

func checkMismatch(t *testing.T, f *fixture, v *Result, key string) {
	t.Helper()
	if v.Status != "failed" || !strings.Contains(string(encode(v)), "preview_mismatch") || !strings.Contains(string(encode(v)), key) {
		t.Fatalf("expected preview_mismatch %s, got %s", key, encode(v))
	}
	raw := read(t, filepath.Join(f.work, "quarantine", v.Run+".json"))
	if !strings.Contains(string(raw), key) || !strings.Contains(string(raw), v.RunSHA256) {
		t.Fatal(string(raw))
	}
	t.Logf("quarantine %s", raw)
}
func assertJob(t *testing.T, f *fixture, req, exec string, starts int) {
	t.Helper()
	j, e := f.Jobs().Get(jobs.ID(req))
	must(t, e)
	path := filepath.Join(f.work, "jobs", j.ID, "stages.jsonl")
	b, e := os.ReadFile(path)
	if e != nil && !os.IsNotExist(e) {
		t.Fatal(e)
	}
	count := bytes.Count(b, []byte(`"role":"preview"`)) + bytes.Count(b, []byte(`"role":"stage"`))
	_, mark := os.Stat(filepath.Join(f.work, previewPath(j.Proposal, j.Version), "complete"))
	t.Logf("job_id=%s request_id=%s v=%d complete=%t exec=%s outcome=%s stages=%d", j.ID, req, j.Version, mark == nil, j.Exec, j.Outcome, count)
	if j.Exec != exec || starts >= 0 && starts != count {
		t.Fatal("unexpected job or stage count")
	}
}
func TestScriptBinding(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	p := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"}))
	req := f.authorize(t, p)
	res := f.execute(t, req, 980)
	archive, e := baseline.OpenVerified(filepath.Join(f.runs, res.Run))
	must(t, e)
	defer archive.Close()
	m := archive.Manifest
	var receipt struct{ Scripts map[string]string }
	lines := bytes.Split(bytes.TrimSpace(read(t, filepath.Join(f.runs, "RECEIPTS.jsonl"))), []byte("\n"))
	original, e := baseline.OpenVerified(filepath.Join(f.runs, f.base))
	must(t, e)
	defer original.Close()
	for _, source := range original.Manifest.Files {
		if source.Role != "script" {
			continue
		}
		raw, e := original.Evidence("evidence/files/" + source.Path)
		must(t, e)
		if sum(raw) != source.SHA256 {
			t.Fatal("baseline script digest", source.Path)
		}
	}
	must(t, json.Unmarshal(lines[len(lines)-1], &receipt))
	job, e := f.Jobs().Get(jobs.ID(req.RequestID))
	must(t, e)
	for _, item := range m.Files {
		if item.Role == "script" && (job.Receipt.Scripts[item.Path] != item.SHA256 || receipt.Scripts[item.Path] != item.SHA256) {
			t.Fatal(item.Path)
		}
	}
	if len(receipt.Scripts) == 0 {
		t.Fatal("missing scripts")
	}
	for _, st := range archive.Record.Steps[0].Stages {
		if st.PID <= 1 || st.PGID <= 1 || st.StartedAt == "" {
			t.Fatal(st)
		}
	}
	dir := t.TempDir()
	must(t, os.CopyFS(dir, os.DirFS(filepath.Join(f.work, p.source()))))
	file := filepath.Join(dir, "manifest.json")
	add := []byte("# extra\n")
	must(t, os.WriteFile(filepath.Join(dir, "scripts/extra.py"), add, 0600))
	m.Files = append(m.Files, baseline.Source{Path: "scripts/extra.py", Role: "script", SHA256: sum(add)})
	m.Derivation.CodeChange = &baseline.CodeChange{ID: "code-test", SHA256: sum(add)}
	must(t, os.WriteFile(file, manifestBytes(m), 0600))
	_, e = baseline.Digest(file)
	must(t, e)
	m.Derivation.CodeChange.SHA256 = "broken"
	must(t, os.WriteFile(file, manifestBytes(m), 0600))
	if _, e = baseline.Digest(file); e == nil {
		t.Fatal("invalid code_change")
	}
}

func TestSweepJoins(t *testing.T) {
	t.Parallel()
	f := smallSweep(t)
	join := func(fn func() (string, error)) {
		type answer struct {
			hash string
			err  error
		}
		c := make(chan answer, 2)
		for range 2 {
			go func() { h, e := fn(); c <- answer{h, e} }()
		}
		a, b := <-c, <-c
		if a.err != nil || b.err != nil || a.hash != b.hash {
			t.Fatalf("different results: %s %v / %s %v", a.hash, a.err, b.hash, b.err)
		}
	}
	join(func() (string, error) {
		s, e := f.CreateSweepRequest("together", f.base, "restore", "unit")
		return canonical(s), e
	})
	idx, e := readJSON[httpIndex](f.Dispatcher.work, "http-requests/sweep/together.json")
	must(t, e)
	a, e := f.Authorize("tester", "", []Item{{Sweep: idx.ID}}, 1)
	must(t, e)
	join(func() (string, error) {
		s, e := f.RunSweep(idx.ID, a.ID, "both")
		return canonical(s), e
	})
}

func TestLocalBudgetConfirmation(t *testing.T) {
	f := setup(t, "v86", "merge", nil)
	req := f.independent(t, "budget")
	f.Configure = func(s *jobs.Store) { s.Reserve = func(*jobs.Job) error { return jobs.ErrBudget } }
	r, e := f.Run(req)
	must(t, e)
	if r.Status != "registered" {
		t.Fatal(r)
	}
	f.reopen(t)
	r, e = f.Run(req)
	must(t, e)
	if r.Status != "registered" {
		t.Fatal(r)
	}
	uses, e := list(f.Dispatcher.work, Binding{Authorization: req.Authorization}.uses())
	must(t, e)
	if len(uses) != 0 {
		t.Fatal(uses)
	}
	j, e := f.Jobs().Continue(jobs.ID(req.RequestID))
	must(t, e)
	if j.Outcome != "succeeded" {
		t.Fatal(j.Exec, j.Outcome)
	}
	r, e = f.Run(req)
	must(t, e)
	if r.Run != j.Receipt.Run {
		t.Fatal(r)
	}
}
