package serve

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bounds"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
)

func TestDispatchErrors(t *testing.T) {
	t.Parallel()
	f := newExperiment(t, func(src string) {
		name := filepath.Join(src, "base.manifest.json")
		m := unpack[object](t, contents(t, name))
		pipe := m["steps"].([]any)[0].(object)["pipeline"].([]any)
		for _, u := range strings.Fields(string(contents(t, filepath.Join(src, "reference/base/sample.csv"))))[3:] {
			pipe[0] = append(pipe[0].([]any), "--restore", u)
		}
		must(t, os.WriteFile(name, raw(t, m), 0600))
	})
	a := setup(t, f.runs, f.work)
	srv := httptest.NewUnstartedServer(a)
	a.host = srv.Listener.Addr().String()
	srv.Start()
	defer srv.Close()
	s := endpoint{srv.URL, token}
	t.Run("nonRun", func(t *testing.T) {
		resp := s.check(t, "runs/RECEIPTS.jsonl/levers", nil, 404)
		if err := unpack[struct{ Error problem }](t, resp).Error; err.Code != "not_found" {
			t.Fatal(err)
		}
	})
	t.Run("limit", func(t *testing.T) {
		spec := bounds.Spec{Schema: "ariadne.bounds/v1", Groups: []bounds.Group{{ID: "a", Denominator: 20}, {ID: "b", Denominator: 1}}, Cases: []bounds.Case{{ID: "free"}}}
		for i := range 20 {
			spec.Groups[0].Unknown = append(spec.Groups[0].Unknown, fmt.Sprint(i))
		}
		v := unpack[bounds.Result](t, s.check(t, "bounds", spec, 200))
		if len(v.Cases) != 1 || v.Cases[0].Legal != 1<<20 {
			t.Fatal(v)
		}
		spec.Groups[1].Unknown = []string{"21"}
		err := unpack[struct{ Error problem }](t, s.check(t, "bounds", spec, 400)).Error
		t.Logf("20 legal=%d, 21 HTTP 400 %s %s", v.Cases[0].Legal, err.Code, err.Message)
		if err.Code != "bad_request" || !strings.Contains(err.Message, "20") || !strings.Contains(err.Message, "未定项") || strings.Contains(err.Message, "/") {
			t.Fatal(err)
		}
	})
	t.Run("generated", func(t *testing.T) {
		sw := unpack[branch.Sweep](t, s.check(t, "sweeps", object{"request_id": "create", "base": f.base, "lever": "restore", "each": "unit"}, 200))
		auth := unpack[branch.Authorization](t, s.check(t, "authorizations", object{"request_id": "grant", "confirm": confirmation, "items": []branch.Item{{Sweep: sw.ID}}}, 200))
		id := sw.Entries[0].Proposal
		before := treeDigest(t, f.runs, filepath.Join(f.work, "authorizations"))
		r, e := s.send("proposals/"+id+"/runs", raw(t, object{"request_id": "direct", "authorization": auth.ID}), false)
		must(t, e)
		defer r.Body.Close()
		var msg struct{ Error problem }
		must(t, json.NewDecoder(r.Body).Decode(&msg))
		if r.StatusCode != 403 && r.StatusCode != 409 || r.StatusCode == 403 && msg.Error.Code != "unauthorized" || r.StatusCode == 409 && msg.Error.Code != "stale" {
			t.Errorf("generated HTTP %d %s", r.StatusCode, msg.Error.Code)
		}
		refusals := unpack[struct{ Refusals []branch.Refusal }](t, s.check(t, "refusals", nil, 200)).Refusals
		if len(refusals) != 1 || refusals[0].Proposal != id || refusals[0].RequestID != "direct" || refusals[0].Reason != branch.ErrScope.Error() || !reflect.DeepEqual(refusals[0].AuthorizationsChecked, []string{auth.ID}) {
			t.Fatal(refusals)
		}
		if !reflect.DeepEqual(before, treeDigest(t, f.runs, filepath.Join(f.work, "authorizations"))) {
			t.Fatal("generated run wrote evidence or reservation")
		}
		t.Logf("generated HTTP %d %s, refusals=1 additional runs/uses=0", r.StatusCode, msg.Error.Code)
	})
}

func waitForScript(t *testing.T, ok func() bool) {
	t.Helper()
	for until := time.Now().Add(15 * time.Second); time.Now().Before(until); {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("script synchronization timed out")
}

// Keep the first real script alive across SIGKILL. It deliberately rewrites
// its outputs only after the next process has committed the same version.
func TestPreviewAttemptIsolation(t *testing.T) {
	t.Parallel()
	gate := t.TempDir()
	f := newExperiment(t, func(src string) {
		script := filepath.Join(src, "scripts/pipeline.py")
		code := fmt.Sprintf(`    import os, time, pathlib
    gate = pathlib.Path(%q)
    first = False
    if args.preview:
        with (gate / "starts").open("a") as starts:
            starts.write("1")
        try:
            (gate / "first").mkdir()
        except FileExistsError:
            pass
        else:
            first = True
            (gate / "pid").write_text(str(os.getpid()))
            (gate / "cwd").write_text(os.getcwd())
            deadline = time.monotonic() + 60
            while not (gate / "release").exists():
                if time.monotonic() > deadline:
                    sys.exit(4)
                time.sleep(.02)
    clean.clean(args)
    if first:
        (gate / "finished").touch()`, gate)
		updated := bytes.Replace(contents(t, script), []byte("    clean.clean(args)"), []byte(code), 1)
		must(t, os.WriteFile(script, updated, 0600))
		name := filepath.Join(src, "base.manifest.json")
		m := unpack[object](t, contents(t, name))
		for _, item := range m["files"].([]any) {
			file := item.(object)
			if file["path"] == "scripts/pipeline.py" {
				file["sha256"] = digest(string(updated))
			}
		}
		must(t, os.WriteFile(name, raw(t, m), 0600))
	})
	f.build(t)
	old := f.start(t)
	p := unpack[branch.Proposal](t, old.check(t, "proposals", f.batch(), 200))
	route := "proposals/" + p.ID + "/previews"
	data := raw(t, object{"request_id": "retry"})
	release := func() { must(t, os.WriteFile(filepath.Join(gate, "release"), nil, 0600)) }
	defer release()
	done := make(chan error, 1)
	go func() {
		r, e := old.send(route, data, false)
		if r != nil {
			r.Body.Close()
		}
		done <- e
	}()
	var cwd string
	waitForScript(t, func() bool {
		b, e := os.ReadFile(filepath.Join(gate, "cwd"))
		cwd = string(b)
		return e == nil && cwd != ""
	})
	pid, e := strconv.Atoi(string(contents(t, filepath.Join(gate, "pid"))))
	must(t, e)
	gone := func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }
	defer func() {
		if !gone() {
			release()
			waitForScript(t, gone)
		}
	}()
	must(t, old.cmd.Process.Kill())
	if old.cmd.Wait() == nil {
		t.Fatal("expected SIGKILL")
	}
	old.stdin.Close()
	if e := <-done; e == nil {
		t.Fatal("unexpected response before release")
	}
	s := f.start(t)
	// A known conflict must not start recovery even while the old script waits.
	before := treeDigest(t, f.work, f.runs)
	conflict := s.check(t, "proposals/other/previews", data, 409)
	if unpack[struct{ Error problem }](t, conflict).Error.Code != "conflict" {
		t.Fatal(string(conflict))
	}
	if !reflect.DeepEqual(before, treeDigest(t, f.work, f.runs)) {
		t.Error("409 wrote workspace")
	}
	results := make(chan []byte, 2)
	for range 2 {
		go func() {
			r, err := s.send(route, data, false)
			if err != nil {
				results <- nil
				return
			}
			defer r.Body.Close()
			b, err := io.ReadAll(r.Body)
			if err != nil || r.StatusCode != 200 {
				results <- nil
				return
			}
			results <- b
		}()
	}
	select {
	case <-results:
		t.Fatal("retry did not join")
	case <-time.After(300 * time.Millisecond):
	}
	if gone() {
		t.Fatal("lost supervisor")
	}
	release()
	v := unpack[branch.Preview](t, <-results)
	if !reflect.DeepEqual(v, unpack[branch.Preview](t, <-results)) || string(contents(t, filepath.Join(gate, "starts"))) != "1" {
		t.Fatal("duplicate execution")
	}
	if v.Version != 1 || v.Status != "succeeded" || len(v.Outputs) != 3 {
		t.Fatal(v.Status, v.Error)
	}
	dir := filepath.Join(f.work, route, "1")
	published := treeDigest(t, filepath.Join(dir, "out"), filepath.Join(dir, "preview.json"), filepath.Join(dir, "complete"))
	waitForScript(t, gone)
	// A late writer in the execution tree cannot change the published files.
	file, err := os.OpenFile(filepath.Join(cwd, "out/membership.csv"), os.O_APPEND|os.O_WRONLY, 0600)
	must(t, err)
	_, err = file.WriteString("late-writer")
	must(t, err)
	must(t, file.Close())
	if !reflect.DeepEqual(published, treeDigest(t, filepath.Join(dir, "out"), filepath.Join(dir, "preview.json"), filepath.Join(dir, "complete"))) {
		t.Error("late writer modified published data")
	}
	t.Logf("job_id=%s request_id=retry version=%d complete=true exited starts=1", jobs.ID("retry"), v.Version)
	for path, want := range v.Outputs {
		data := contents(t, filepath.Join(cwd, path))
		if path == "out/membership.csv" {
			if !bytes.HasSuffix(data, []byte("late-writer")) {
				t.Error("old attempt did not write sentinel")
			}
			data = bytes.TrimSuffix(data, []byte("late-writer"))
		}
		if digest(string(data)) != want {
			t.Errorf("old attempt did not finish %s", path)
		}
	}
	d, e := branch.Open(f.runs, f.work)
	must(t, e)
	defer d.Close()
	got, e := d.ReadPreview(p.ID, 1)
	must(t, e)
	if !reflect.DeepEqual(*got, v) || !reflect.DeepEqual(v, unpack[branch.Preview](t, s.check(t, route, data, 200))) || f.count(t, route+"/*/complete") != 1 {
		t.Fatal("late writer changed preview")
	}
	t.Logf("old pid=%d exited; original attempt=%s; version=%d outputs=%d", pid, filepath.Base(cwd), v.Version, len(v.Outputs))
}

// The fixture changes only a temporary, fully registered copy. Keep one
// sweep key so every path below runs the real preview command.
func previewExperiment(t *testing.T, output string) *experiment {
	return newExperiment(t, func(src string) {
		mfile := filepath.Join(src, "base.manifest.json")
		m := unpack[object](t, contents(t, mfile))
		step := m["steps"].([]any)[0].(object)
		pipe := step["pipeline"].([]any)
		for _, u := range strings.Fields(string(contents(t, filepath.Join(src, "reference/base/sample.csv"))))[2:] {
			pipe[0] = append(pipe[0].([]any), "--restore", u)
		}
		step["outputs"] = append(step["outputs"].([]any), output)
		levers := unpack[object](t, contents(t, filepath.Join(src, "levers.json")))
		preview := levers["preview"].(object)
		preview["outputs"] = append(preview["outputs"].([]any), output)
		code := fmt.Sprintf("    clean.clean(args)\n    from pathlib import Path\n    check=Path(%q)\n    check.parent.mkdir(exist_ok=True)\n    check.write_text('check\\n1\\n')", output)
		script := bytes.Replace(contents(t, filepath.Join(src, "scripts/pipeline.py")), []byte("    clean.clean(args)"), []byte(code), 1)
		for _, entry := range m["files"].([]any) {
			file := entry.(object)
			name := file["path"].(string)
			var data []byte
			switch name {
			case "scripts/pipeline.py":
				data = script
			case "levers.json":
				data = raw(t, levers)
			default:
				continue
			}
			must(t, os.WriteFile(filepath.Join(src, name), data, 0600))
			file["sha256"] = digest(string(data))
			m["reference"].(object)["file_sha256"].(object)[name] = file["sha256"]
		}
		must(t, os.WriteFile(mfile, raw(t, m), 0600))
		hash, e := baseline.Digest(mfile)
		must(t, e)
		m["confirmation"].(object)["digest"] = hash
		must(t, os.WriteFile(mfile, raw(t, m), 0600))
	})
}

func TestPreviewNamesHTTP(t *testing.T) {
	t.Parallel()
	for _, name := range []string{".tmp-results", ".attempt-results", ".http-owner.json", ".HTTP-OWNER.JSON", "complete", "COMPLETE", "Preview.JSON", "interrupted", "MANIFEST.json"} {
		t.Run(name, func(t *testing.T) {
			file := name + "/check.csv"
			f := previewExperiment(t, file)
			a := setup(t, f.runs, f.work)
			srv := httptest.NewUnstartedServer(a)
			a.host = srv.Listener.Addr().String()
			srv.Start()
			defer srv.Close()
			s := endpoint{srv.URL, token}
			p := unpack[branch.Proposal](t, s.check(t, "proposals", f.batch(), 200))
			for _, kind := range []string{"preview", "sweep"} {
				t.Run(kind, func(t *testing.T) {
					route := "proposals/" + p.ID + "/previews"
					body := object{"request_id": kind}
					if kind == "sweep" {
						route = "sweeps"
						body = object{"request_id": kind, "lever": "restore", "each": "unit", "base": f.base}
					}
					if strings.HasPrefix(name, ".") {
						b := s.check(t, route, body, 200)
						id := p.ID
						if kind == "sweep" {
							sw := unpack[branch.Sweep](t, b)
							if len(sw.Entries) != 1 || sw.Entries[0].Version != 1 {
								t.Fatal(sw.Entries)
							}
							id = sw.Entries[0].Proposal
						}
						v := unpack[branch.Preview](t, s.check(t, "proposals/"+id+"/previews/1", nil, 200))
						if v.Status != "succeeded" || v.Outputs[file] != digest("check\n1\n") || !bytes.Equal(s.check(t, route, body, 200), b) {
							t.Fatal(v.Status, v.Outputs)
						}
						return
					}
					err := unpack[struct{ Error problem }](t, s.check(t, route, body, 400)).Error
					t.Logf("400 %s %s", err.Code, err.Message)
					if err.Code != "bad_request" || !strings.Contains(err.Message, "保留名称") || strings.Contains(err.Message, "/") {
						t.Error(err)
					}
					index := unpack[object](t, contents(t, filepath.Join(f.work, "http-requests", kind, kind+".json")))
					if index["complete"] != false {
						t.Fatal(index)
					}
					// Re-open and acquire the dispatch lock to reconcile.
					d, e := branch.Open(f.runs, f.work)
					must(t, e)
					defer d.Close()
					_, e = d.Propose(f.batch())
					must(t, e)
					ps, e := d.Proposals()
					must(t, e)
					count := 0
					for _, prop := range ps {
						if prop.Generated != (kind == "sweep") {
							continue
						}
						count++
						versions, e := d.PreviewVersions(prop.ID)
						must(t, e)
						dir := filepath.Join(f.work, "proposals", prop.ID, "previews", "1")
						files, e := os.ReadDir(dir)
						must(t, e)
						if len(versions) != 0 {
							t.Errorf("published versions %v", versions)
						}
						for _, f := range files {
							if f.Name() != "interrupted" && f.Name() != "._interrupted" {
								t.Errorf("moved %s before rejection", f.Name())
							}
						}
					}
					if count != 1 {
						t.Fatal(count)
					}
				})
			}
		})
	}
}
