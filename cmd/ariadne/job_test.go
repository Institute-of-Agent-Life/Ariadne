package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
)

func require(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

// All process tests run the same command or the same instrumented build.
// Keep both binaries on the executable volume even for exFAT fixtures.
var plainBuild, hookBuild, archiveOnce sync.Once
var archiveID string
var binaryDir, plainBinary, hookBinary string

func TestMain(m *testing.M) {
	code := m.Run()
	if binaryDir != "" {
		if err := os.RemoveAll(binaryDir); err != nil {
			panic(err)
		}
	}
	os.Exit(code)
}
func executable(t *testing.T) string {
	t.Helper()
	plainBuild.Do(func() { plainBinary = buildCommand(t) })
	if plainBinary == "" {
		t.Fatal("command build failed")
	}
	return plainBinary
}
func buildCommand(t *testing.T) string {
	t.Helper()
	exe, e := os.Executable()
	require(t, e)
	dir, e := os.MkdirTemp(filepath.Dir(exe), "ariadne-job-")
	require(t, e)
	binaryDir = dir
	bin := filepath.Join(dir, "ariadne")
	c := exec.Command("go", "build", "-o", bin, ".")
	c.Env = append(os.Environ(), "GOTMPDIR="+dir)
	if b, e := c.CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	return bin
}

type jobFixture struct {
	*branch.Dispatcher
	work, runs, base, bin string
}

func encodeTest(v any) []byte {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return b
}
func data(t *testing.T, p string) []byte { b, e := os.ReadFile(p); require(t, e); return b }

func jobSetup(t *testing.T, edit func(*baseline.Manifest, string)) *jobFixture {
	t.Helper()
	tmp := t.TempDir()
	f := &jobFixture{work: filepath.Join(tmp, "work"), runs: filepath.Join(tmp, "runs"), bin: executable(t)}
	if edit == nil {
		original := filepath.Join(binaryDir, "runs")
		created := false
		archiveOnce.Do(func() {
			archiveID = generateBase(t, tmp, f.runs, nil)
			require(t, os.CopyFS(original, os.DirFS(f.runs)))
			created = true
		})
		if !created {
			require(t, os.CopyFS(f.runs, os.DirFS(original)))
		}
		f.base = archiveID
	} else {
		f.base = generateBase(t, tmp, f.runs, edit)
	}
	require(t, os.Mkdir(f.work, 0700))
	var e error
	f.Dispatcher, e = branch.Open(f.runs, f.work)
	require(t, e)
	t.Cleanup(f.Close)
	return f
}
func generateBase(t *testing.T, tmp, runs string, edit func(*baseline.Manifest, string)) string {
	t.Helper()
	root := filepath.Join(tmp, "src")
	require(t, os.CopyFS(root, os.DirFS("../../examples/p02-three-maps")))
	src := filepath.Join(root, "t01")
	file := filepath.Join(src, "base.manifest.json")
	if edit != nil {
		var m baseline.Manifest
		require(t, json.Unmarshal(data(t, file), &m))
		edit(&m, src)
		for i, x := range m.Files {
			m.Files[i].SHA256 = fmt.Sprintf("%x", sha256.Sum256(data(t, filepath.Join(src, x.Path))))
			m.Reference.FileSHA256[x.Path] = m.Files[i].SHA256
		}
		require(t, os.WriteFile(file, encodeTest(m), 0600))
		digest, e := baseline.Digest(file)
		require(t, e)
		m.Confirmation.Digest = digest
		require(t, os.WriteFile(file, encodeTest(m), 0600))
	}
	line, code, e := baseline.Run(file, runs)
	require(t, e)
	if code != 0 {
		t.Fatal(code, line)
	}
	return strings.Fields(line)[1]
}
func (f *jobFixture) proposal(t *testing.T, id string) *branch.Proposal {
	p, e := f.Propose(branch.Input{Base: branch.Base{Run: f.base}, RequestID: id, Scope: "batch", Changes: []branch.Change{{Lever: "dedupe", Old: "text", New: "all"}}, Label: "batch", Purpose: "test", Reason: "test", CreatedBy: "tester"})
	require(t, e)
	return p
}

type apiClient struct{ URL, Token string }

func (f *jobFixture) serve(t *testing.T) apiClient {
	c := exec.Command(f.bin, "serve", "-workspace", f.work, "-runs", f.runs)
	stdin, e := c.StdinPipe()
	require(t, e)
	out, e := c.StdoutPipe()
	require(t, e)
	c.Stderr = os.Stderr
	require(t, c.Start())
	var a apiClient
	t.Cleanup(func() {
		stdin.Close()
		require(t, c.Wait())
		if _, e := a.call("tree", nil, nil); e == nil {
			t.Error("listener survived")
		}
	})
	require(t, json.NewDecoder(out).Decode(&a))
	return a
}
func (a apiClient) call(route string, body, out any) (int, error) {
	var r io.Reader
	method := "GET"
	if body != nil {
		method = "POST"
		r = bytes.NewReader(encodeTest(body))
	}
	req, e := http.NewRequest(method, a.URL+"/v1/"+route, r)
	if e != nil {
		return 0, e
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		return 0, e
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(resp.Body)
	if e == nil && out != nil {
		e = json.Unmarshal(b, out)
	}
	return resp.StatusCode, e
}
func TestSweepReads(t *testing.T) {
	t.Parallel()
	f := jobSetup(t, nil)
	s, e := f.CreateSweep(f.base, "restore", "unit")
	require(t, e)
	if len(s.Entries) != 48 {
		t.Fatal(len(s.Entries))
	}
	a, e := f.Authorize("tester", "", []branch.Item{{Sweep: s.ID}}, 1)
	require(t, e)
	api := f.serve(t)
	done := make(chan error, 1)
	go func() {
		var v branch.Summary
		code, e := api.call("sweeps/"+s.ID+"/runs", map[string]string{"request_id": "scan", "authorization": a.ID}, &v)
		if e == nil && (code != 200 || len(v.Rows) != 48) {
			e = fmt.Errorf("scan %d rows=%d", code, len(v.Rows))
		}
		done <- e
	}()
	routes := []string{"proposals", "proposals/" + s.Entries[0].Proposal, "sweeps/" + s.ID, "adoptions", "refusals", "runs/" + f.base + "/levers", "tree"}
	counts := make([]int, len(routes))
	bad := make(map[string]int)
	start := time.Now()
loop:
	for {
		for i, r := range routes {
			code, e := api.call(r, nil, nil)
			require(t, e)
			select {
			case err := <-done:
				require(t, err)
				break loop
			default:
			}
			counts[i]++
			if code != 200 {
				bad[fmt.Sprint(r, " ", code)]++
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Logf("during 48 runs %v counts=%v non200=%v elapsed=%v", routes, counts, bad, time.Since(start))
	for _, n := range counts {
		if n < 2 {
			t.Error("insufficient reads")
		}
	}
	if len(bad) > 0 {
		t.Error(bad)
	}
	file := filepath.Join(f.work, "sweeps", s.ID, "sweep.json")
	require(t, os.WriteFile(file, []byte("{}"), 0600))
	code, e := api.call("proposals", nil, nil)
	require(t, e)
	t.Logf("changed sweep.json GET proposals=%d", code)
	if code != 409 {
		t.Fatal("real corruption", code)
	}
}
func TestReservedManifest(t *testing.T) {
	f := jobSetup(t, func(m *baseline.Manifest, root string) {
		m.Steps[0].Outputs = append(m.Steps[0].Outputs, "manifest.json")
		file := filepath.Join(root, "scripts/pipeline.py")
		require(t, os.WriteFile(file, bytes.Replace(data(t, file), []byte("    clean.clean(args)"), []byte("    clean.clean(args)\n    open('manifest.json','w').write('overwritten')"), 1), 0600))
	})
	p := f.proposal(t, "p")
	api := f.serve(t)
	for _, kind := range []string{"preview", "sweep"} {
		route := "proposals/" + p.ID + "/previews"
		in := map[string]string{"request_id": kind}
		if kind == "sweep" {
			route = "sweeps"
			in["base"] = f.base
			in["lever"] = "restore"
			in["each"] = "unit"
		}
		var problem struct{ Error struct{ Message string } }
		code, e := api.call(route, in, &problem)
		require(t, e)
		t.Log(kind, code, problem.Error.Message)
		if code != 400 || !strings.Contains(problem.Error.Message, "保留") {
			t.Error("accepted overwritten manifest")
		}
		var idx struct{ Complete bool }
		require(t, json.Unmarshal(data(t, filepath.Join(f.work, "http-requests", kind, kind+".json")), &idx))
		if idx.Complete {
			t.Error("completed")
		}
		paths, e := filepath.Glob(filepath.Join(f.work, "proposals", "*", "previews", "1", "*"))
		require(t, e)
		for _, file := range paths {
			if name := filepath.Base(file); name != "interrupted" && name != "._interrupted" {
				t.Error("moved before rejection", name)
			}
		}
	}
}
