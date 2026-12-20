package serve

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bounds"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
)

func TestDispatchErrors(t *testing.T) {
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
	gate := t.TempDir()
	f := newExperiment(t, func(src string) {
		script := filepath.Join(src, "scripts/pipeline.py")
		code := fmt.Sprintf(`    import os, time, pathlib
    gate = pathlib.Path(%q)
    first = False
    if args.preview:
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
        with open("out/membership.csv","ab") as out:
            out.write(b"late-writer")`, gate)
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
	s.check(t, "proposals/other/previews", data, 409)
	if !reflect.DeepEqual(before, treeDigest(t, f.work, f.runs)) {
		t.Error("409 wrote workspace")
	}
	v := unpack[branch.Preview](t, s.check(t, route, data, 200))
	if v.Version != 1 || v.Status != "succeeded" || len(v.Outputs) != 3 {
		t.Fatal(v.Status, v.Error)
	}
	dir := filepath.Join(f.work, route, "1")
	published := treeDigest(t, filepath.Join(dir, "out"), filepath.Join(dir, "preview.json"), filepath.Join(dir, "complete"))
	if gone() {
		t.Fatal("first script exited before publication")
	}
	release()
	waitForScript(t, gone)
	if !reflect.DeepEqual(published, treeDigest(t, filepath.Join(dir, "out"), filepath.Join(dir, "preview.json"), filepath.Join(dir, "complete"))) {
		t.Error("late writer modified published data")
	}
	if !strings.HasPrefix(filepath.Base(cwd), ".attempt-") {
		t.Errorf("old script wrote directly in %s", filepath.Base(cwd))
	}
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
