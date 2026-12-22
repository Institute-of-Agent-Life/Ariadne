// Package t04 builds real P01 archives for the three P06 test suites.
package t04

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
)

const Root = "../../examples/p06-app/"

func Must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func Read(t *testing.T, p string) []byte { t.Helper(); b, e := os.ReadFile(p); Must(t, e); return b }
func Write(t *testing.T, p string, b []byte) {
	t.Helper()
	Must(t, os.MkdirAll(filepath.Dir(p), 0700))
	Must(t, os.WriteFile(p, b, 0600))
}

// Copy keeps private test cases independent and skips exFAT metadata.
func Copy(t *testing.T, dst, src string) {
	t.Helper()
	Must(t, filepath.WalkDir(src, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if strings.HasPrefix(d.Name(), "._") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, e := filepath.Rel(src, path)
		if e != nil {
			return e
		}
		name := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(name, 0700)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("unexpected test entry %s", rel)
		}
		Write(t, name, Read(t, path))
		return nil
	}))
}
func JSON(t *testing.T, x any) []byte { t.Helper(); b, e := json.Marshal(x); Must(t, e); return b }
func SHA(b []byte) string             { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func Float(t *testing.T, n json.Number) float64 {
	t.Helper()
	x, e := n.Float64()
	Must(t, e)
	return x
}
func Near(t *testing.T, x, y float64) {
	t.Helper()
	if !(math.Abs(x-y) <= max(1e-12, 1e-9*max(math.Abs(x), math.Abs(y)))) {
		t.Fatalf("got %.17g want %.17g", x, y)
	}
}

type Oracle struct {
	Cells map[string]struct {
		Estimate  float64
		SE        map[string]float64
		N, Groups int
	}
	Deltas  map[string]float64
	Samples map[string]map[string]struct {
		Keys     []string
		Excluded map[string]Exclusion
	}
	Lists map[string][]string
	Exits map[string]Exclusion
}
type Exclusion struct {
	Reason  string
	Missing []string
}
type Suite struct {
	Bin, Runs, Work string
	IDs             map[string]string
	Oracle          Oracle
}

func New(t *testing.T) *Suite {
	t.Helper()
	bin := os.Getenv("P06_ARIADNE")
	if bin == "" {
		dir, e := os.MkdirTemp("/tmp", "p06-bin-")
		Must(t, e)
		t.Cleanup(func() { os.RemoveAll(dir) })
		bin = filepath.Join(dir, "ariadne")
		c := exec.Command("go", "build", "-o", bin, "../../cmd/ariadne")
		c.Env = append(os.Environ(), "GOTMPDIR="+dir)
		if b, e := c.CombinedOutput(); e != nil {
			t.Fatalf("build: %v %s", e, b)
		}
	}
	s := &Suite{Bin: bin, Runs: t.TempDir(), Work: t.TempDir(), IDs: map[string]string{}}
	Must(t, json.Unmarshal(Read(t, Root+"expected.json"), &s.Oracle))
	return s
}

type Source struct {
	Dir string
	M   *baseline.Manifest
}

func (s Source) Replace(t *testing.T, name, old, next string) {
	t.Helper()
	file := filepath.Join(s.Dir, name)
	b := Read(t, file)
	if bytes.Count(b, []byte(old)) != 1 {
		t.Fatalf("anchor %q in %s", old, name)
	}
	Write(t, file, bytes.Replace(b, []byte(old), []byte(next), 1))
}
func (s Source) Script(t *testing.T, old, next string) {
	t.Helper()
	s.Replace(t, "scripts/pipeline.py", old, next)
}
func (s Source) Report(t *testing.T, code string) {
	t.Helper()
	s.Script(t, `    (OUT/"model.json")`, "    "+code+"\n"+`    (OUT/"model.json")`)
}

type Edit func(*testing.T, Source)

func (s *Suite) Add(t *testing.T, name, fixture string, edit Edit) string {
	t.Helper()
	return s.run(t, name, fixture, edit, "")
}

// Failed requires a real failed run and the targeted step error.
func (s *Suite) Failed(t *testing.T, name, fixture string, edit Edit, reason string) string {
	t.Helper()
	return s.run(t, name, fixture, edit, reason)
}
func (s *Suite) run(t *testing.T, name, fixture string, edit Edit, failure string) string {
	t.Helper()
	src := Root + fixture + ".manifest.json"
	var m baseline.Manifest
	raw := Read(t, src)
	Must(t, json.Unmarshal(raw, &m))
	if !m.Synthetic {
		t.Fatal("expected synthetic fixture")
	}
	dir := t.TempDir()
	copyFile := func(name string) { Write(t, filepath.Join(dir, name), Read(t, filepath.Join(filepath.Dir(src), name))) }
	for _, f := range m.Files {
		copyFile(f.Path)
	}
	for _, name := range m.Reference.Files {
		copyFile(name)
	}
	copyFile(*m.Reference.SampleFile)
	path := filepath.Join(dir, "case.manifest.json")
	if edit != nil {
		edit(t, Source{dir, &m})
		for i, f := range m.Files {
			m.Files[i].SHA256 = SHA(Read(t, filepath.Join(dir, f.Path)))
		}
		Write(t, path, JSON(t, m))
		digest, e := baseline.Digest(path)
		Must(t, e)
		m.Confirmation.Digest = digest
		raw = JSON(t, m)
	}
	Write(t, path, raw)
	c := exec.Command(s.Bin, "baseline", "run", "-manifest", path, "-runs", s.Runs)
	b, e := c.CombinedOutput()
	fields := strings.Fields(string(b))
	if len(fields) < 4 || e != nil && (failure == "" || c.ProcessState == nil || c.ProcessState.ExitCode() != 1) {
		t.Fatalf("%s: %s %v", name, b, e)
	}
	id := fields[len(fields)-3]
	v, e := baseline.OpenVerified(filepath.Join(s.Runs, id))
	Must(t, e)
	defer v.Close()
	if v.RunSHA256() != fields[len(fields)-1] {
		t.Fatal("receipt", name)
	}
	if failure != "" {
		if v.Record.Status != "failed" || len(v.Record.Steps) == 0 || !strings.Contains(v.Record.Steps[0].Error, failure) {
			t.Fatalf("%s expected failed step %s, got %s %v", name, failure, v.Record.Status, v.Record.Errors)
		}
	} else if v.Record.Status != "succeeded" || v.Estimate.Raw == "" || v.SE.Raw == "" || v.N.Raw == "" {
		t.Fatalf("%s: %s %v %v %s", name, v.Record.Status, v.Record.Refusal, v.Record.Errors, b)
	}
	s.IDs[name] = id
	return id
}
func (s *Suite) Load(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		s.Add(t, name, name, nil)
	}
}
