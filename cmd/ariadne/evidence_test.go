package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func (f *jobFixture) compareEvidence(t *testing.T, api apiClient, run, sweep, table string, allow bool) {
	t.Helper()
	args := []string{"contrast", "-base", f.base, "-against", run}
	if sweep != "" {
		args = append(args, "-sweep", sweep)
	}
	c := f.command(args...)
	c.Stderr = nil
	raw, e := c.CombinedOutput()
	status, err := api.call("contrast", map[string]any{"base": f.base, "against": []string{run}, "sweep": sweep}, nil)
	require(t, err)
	t.Logf("allow=%t sweep=%s compare=%v HTTP=%d", allow, sweep, e, status)
	if (e == nil) != allow || allow && status != 200 || !allow && status != 400 {
		t.Errorf("evidence gate: %.110s", raw)
	}
	if table == "" {
		return
	}
	if allow {
		require(t, os.WriteFile(table, raw, 0600))
	}
	v := f.command("contrast", "-verify", table)
	v.Stderr = nil
	out, err := v.CombinedOutput()
	if (err == nil) != allow || !allow && v.ProcessState.ExitCode() != 1 {
		t.Errorf("verify err=%v output %.120s", err, out)
	}
}

func TestPublishedGate(t *testing.T) {
	t.Parallel()
	f := jobSetup(t, func(m *baseline.Manifest, src string) {
		path := filepath.Join(src, "scripts/clean.py")
		old := []byte(`    write("out/membership.csv", header, members)`)
		require(t, os.WriteFile(path, bytes.Replace(data(t, path), old, append([]byte("    if restored and not args.preview: members[0][4]='late'\n"), old...), 1), 0600))
	})
	instrument(t, f)
	p := f.record(t)
	a := f.authorize(t, p)
	api := f.serve(t)
	c := f.runCmd(p.ID, a.ID, "publishing")
	pid := stopPoint(t, c, "published")
	var run string
	entries, e := os.ReadDir(f.runs)
	require(t, e)
	for _, x := range entries {
		if x.IsDir() && x.Name() != f.base && !strings.HasPrefix(x.Name(), ".") {
			run = x.Name()
		}
	}
	if run == "" {
		t.Fatal("missing P01")
	}
	if _, e = os.Stat(filepath.Join(f.work, "quarantine", run+".json")); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	f.compareEvidence(t, api, run, "", "", false)
	path := filepath.Join(f.work, "proposals", p.ID, "previews", "1", "out", "membership.csv")
	original := data(t, path)
	require(t, os.Remove(path))
	require(t, syscall.Kill(pid, syscall.SIGKILL))
	c.Wait()
	gone(t, pid)
	require(t, f.command("job", "recover").Run())
	if j := f.terminal(t, "publishing"); j.Exec != "unverified" {
		t.Fatal(j.Exec)
	}
	require(t, os.WriteFile(path, original, 0600))
	if got, e := f.Run(branch.Request{Proposal: p.ID, RequestID: "publishing", Authorization: a.ID}); e == nil && got.Status == "succeeded" {
		t.Error("repaired unverified as success")
	}
	if state, e := f.ProposalStatus(p.ID); e == nil && bytes.Contains(encodeTest(state.Authorizations), []byte(`"status":"succeeded"`)) {
		t.Error("query exposed success")
	}
	f.compareEvidence(t, api, run, "", "", false)
	id := jobs.ID("publishing")
	for _, r := range []jobs.Resolution{
		{Outcome: "succeeded", Artifact: run},
		{Outcome: "failed", Artifact: "absent"},
		{Outcome: "failed", ExitEvidence: " "},
		{Outcome: "failed", ExitEvidence: "jobs/" + jobs.ID("other") + "/receipt.json"},
	} {
		if err := f.Jobs().Resolve(id, r); !errors.Is(err, jobs.ErrUnverified) {
			t.Fatal("accepted invalid proof", r, err)
		}
	}
	require(t, f.Jobs().Resolve(id, jobs.Resolution{Outcome: "failed", Artifact: run}))
	resolved := f.terminal(t, "publishing")
	if resolved.Outcome != "failed" || resolved.Receipt == nil || resolved.Receipt.Reason != "preview_mismatch" {
		t.Fatal(resolved)
	}
}

func oneKey(t *testing.T) *jobFixture {
	return jobSetup(t, func(m *baseline.Manifest, src string) {
		var l branch.Levers
		require(t, json.Unmarshal(data(t, filepath.Join(src, "levers.json")), &l))
		decl := filepath.Join(src, "base.lineage.json")
		require(t, os.WriteFile(decl, bytes.Replace(data(t, decl), []byte(`"rules": {`), []byte(`"rules": {"all":`+string(encodeTest(l.Levers[0].Values["all"].Rule))+","), 1), 0600))
		units := bytes.Fields(data(t, filepath.Join(src, "reference/base/sample.csv")))
		for _, u := range units[2:] {
			m.Steps[0].Pipeline[0] = append(m.Steps[0].Pipeline[0], "--restore", string(u))
		}
	})
}
func TestFixedSweepEvidence(t *testing.T) {
	t.Parallel()
	f := oneKey(t)
	s, e := f.CreateSweep(f.base, "restore", "unit")
	require(t, e)
	a, e := f.Authorize("t", "", []branch.Item{{Sweep: s.ID}}, 1)
	require(t, e)
	summary, e := f.RunSweep(s.ID, a.ID, "scan")
	require(t, e)
	row := summary.Rows[0]
	p := f.proposal(t, "other")
	auth := f.authorize(t, p)
	r, e := f.Run(branch.Request{RequestID: "global", Proposal: p.ID, Authorization: auth.ID})
	require(t, e)
	api := f.serve(t)
	table := filepath.Join(t.TempDir(), "table")
	sweep := fmt.Sprintf("%s:%d", s.ID, summary.Version)
	f.compareEvidence(t, api, r.Run, sweep, table, true)
	var use branch.Reservation
	require(t, json.Unmarshal(data(t, filepath.Join(f.work, "authorizations", a.ID, "uses", "0", row.Key+".json")), &use))
	require(t, os.Remove(filepath.Join(f.work, "jobs", jobs.ID(use.RequestID), "receipt.json")))
	f.compareEvidence(t, api, r.Run, sweep, table, false)
}

func TestMixedProtocol(t *testing.T) {
	t.Parallel()
	f := jobSetup(t, nil)
	p := f.record(t)
	run := func(id string) (*branch.Result, branch.Request) {
		a := f.authorize(t, p)
		req := branch.Request{Proposal: p.ID, RequestID: id, Authorization: a.ID}
		r, e := f.Run(req)
		require(t, e)
		return r, req
	}
	legacy, req := run("legacy")
	// Convert only the registration and workspace projections to P03 format.
	file := filepath.Join(f.work, "requests", "legacy.json")
	var binding branch.Binding
	require(t, json.Unmarshal(data(t, file), &binding))
	require(t, os.WriteFile(file, encodeTest(binding), 0600))
	for _, dir := range []string{"jobs", "events.jsonl", "tasks"} {
		require(t, os.RemoveAll(filepath.Join(f.work, dir)))
	}
	fresh, _ := run("new")
	api := f.serve(t)
	tmp := t.TempDir()
	f.compareEvidence(t, api, legacy.Run, "", filepath.Join(tmp, "old"), true)
	_, e := f.Adopt(p.ID, legacy.Run, "test")
	require(t, e)
	req.RequestID = "another"
	if _, e = f.Run(req); !errors.Is(e, branch.ErrUnauthorized) {
		t.Fatal(e)
	}
	table := filepath.Join(tmp, "new")
	f.compareEvidence(t, api, fresh.Run, "", table, true)
	require(t, os.Remove(filepath.Join(f.work, "jobs", jobs.ID("new"), "receipt.json")))
	f.compareEvidence(t, api, fresh.Run, "", table, false)
	if _, e = f.Adopt(p.ID, fresh.Run, "test"); e == nil {
		t.Error("adopted without evidence")
	}
}

func snapshotWork(t *testing.T, root string) map[string]string {
	m := map[string]string{}
	require(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		m[path] = info.ModTime().String()
		if info.Mode().IsRegular() {
			m[path] += fmt.Sprintf("%x", sha256.Sum256(data(t, path)))
		}
		return nil
	}))
	return m
}

func TestCrossKindHTTP(t *testing.T) {
	t.Parallel()
	f := jobSetup(t, nil)
	p := f.proposal(t, "p")
	a := f.authorize(t, p)
	api := f.serve(t)
	send := func(kind, id string) int {
		body := map[string]string{"request_id": id}
		if kind == "runs" {
			body["authorization"] = a.ID
		}
		code, e := api.call("proposals/"+p.ID+"/"+kind, body, nil)
		if e != nil {
			t.Error(e)
		}
		return code
	}
	if code := send("runs", "run"); code != 200 {
		t.Fatal(code)
	}
	before := snapshotWork(t, f.work)
	code := send("previews", "run")
	changed := !reflect.DeepEqual(before, snapshotWork(t, f.work))
	if code != 409 || changed {
		t.Errorf("HTTP=%d workspace changed=%t", code, changed)
	}
	a = f.authorize(t, p)
	start := make(chan struct{})
	result := make(chan int, 2)
	for _, kind := range []string{"runs", "previews"} {
		go func() { <-start; result <- send(kind, "race") }()
	}
	close(start)
	x, y := <-result, <-result
	if !(x == 200 && y == 409 || x == 409 && y == 200) {
		t.Fatal(x, y)
	}
}

func TestPreviewClaim(t *testing.T) {
	t.Parallel()
	f := oneKey(t)
	instrument(t, f)
	p := f.proposal(t, "A")
	q := f.proposal(t, "B")
	s, e := f.CreateSweep(f.base, "restore", "unit")
	require(t, e)
	auth, e := f.Authorize("t", "", []branch.Item{{Sweep: s.ID}}, 1)
	require(t, e)
	a := f.authorize(t, q)
	for idx, at := range []string{"owner-published", "http-index-synced", "http-preview-created", "owner-external", "owner-dispatch", "owner-sweep", "owner-run"} {
		t.Run(at, func(t *testing.T) {
			id := at
			point := at
			if idx > 2 {
				point = "owner-published"
			}
			cmd := f.command("serve")
			marker := filepath.Join(t.TempDir(), "paused")
			cmd.Env = append(os.Environ(), "TEST_PAUSE="+point, "TEST_READY="+marker)
			input, e := cmd.StdinPipe()
			require(t, e)
			defer input.Close()
			out, e := cmd.StdoutPipe()
			require(t, e)
			require(t, cmd.Start())
			defer func() {
				if cmd.ProcessState == nil {
					cmd.Process.Kill()
					cmd.Wait()
				}
			}()
			var api apiClient
			require(t, json.NewDecoder(out).Decode(&api))
			post := func(api apiClient, p string) (branch.Preview, int, error) {
				var v struct{ Version int }
				code, e := api.call("proposals/"+p+"/previews", map[string]string{"request_id": id}, &v)
				return branch.Preview{Version: v.Version}, code, e
			}
			done := make(chan struct{})
			go func() { defer close(done); post(api, p.ID) }()
			until(t, at, func() bool { _, e := os.Stat(marker); return e == nil })
			killCore(t, cmd)
			<-done
			if _, e = api.call("tree", nil, nil); e == nil {
				t.Fatal("old port alive")
			}
			api = f.serve(t)
			if idx == 0 {
				before := snapshotWork(t, f.work)
				_, code, e := post(api, q.ID)
				require(t, e)
				if code != 409 || !reflect.DeepEqual(before, snapshotWork(t, f.work)) {
					t.Errorf("other preview HTTP=%d or modified files", code)
				}
			}
			if idx >= 3 {
				b := jobs.Binding{Kind: "model_turn", TaskID: "ext", RequestID: id, StepKey: id, OriginStep: id, ContextID: "ctx", ContextSHA256: "sha"}
				if idx == 3 {
					if _, e = f.Jobs().ExecuteExternal(b, func(*jobs.Job) error { t.Error("executor called"); return nil }); !errors.Is(e, jobs.ErrConflict) {
						t.Error("external", e)
					}
				}
				if idx == 4 {
					if _, e = f.Jobs().Dispatch(b); !errors.Is(e, jobs.ErrConflict) {
						t.Error("dispatch", e)
					}
				}
				if idx == 5 {
					if _, e = f.RunSweep(s.ID, auth.ID, id); !errors.Is(e, branch.ErrConflict) {
						t.Error("sweep", e)
					}
				}
			}
			if idx == 6 || idx == 1 || idx == 2 {
				code, e := api.call("proposals/"+q.ID+"/runs", map[string]string{"request_id": id, "authorization": a.ID}, nil)
				require(t, e)
				if code != 409 {
					t.Errorf("run HTTP=%d", code)
				}
			}
			if _, e = os.Stat(filepath.Join(f.work, "requests", id+".json")); !os.IsNotExist(e) {
				t.Error("claimed by another writer")
			}
			replies := make(chan int, 2)
			for range 2 {
				go func() {
					v, code, e := post(api, p.ID)
					if e != nil || v.Version != idx+1 {
						t.Errorf("retry v%d: %v", v.Version, e)
					}
					replies <- code
				}()
			}
			for range 2 {
				if code := <-replies; code != 200 {
					t.Errorf("retry HTTP=%d", code)
				}
			}
			if t.Failed() {
				return
			}
			j := f.terminal(t, id)
			if j.Kind != "preview" || j.Version != idx+1 || j.Outcome != "succeeded" || bytes.Count(data(t, filepath.Join(f.work, "jobs", j.ID, "stages.jsonl")), []byte(`"role":"preview"`)) != 1 {
				t.Fatal(j)
			}
			for _, authID := range []string{a.ID, auth.ID} {
				if _, err := os.Stat(filepath.Join(f.work, "authorizations", authID, "uses")); !os.IsNotExist(err) {
					t.Error("charged", err)
				}
			}
		})
	}
}

// Hold four real readers between the first quarantine check and the final
// evidence decision. Only the supervisor is released to settle the job.
func TestQuarantineRace(t *testing.T) {
	t.Parallel()
	f := jobSetup(t, func(_ *baseline.Manifest, src string) {
		path := filepath.Join(src, "scripts/clean.py")
		old := []byte(`    write("out/membership.csv", header, members)`)
		require(t, os.WriteFile(path, bytes.Replace(data(t, path), old, append([]byte("    if restored and not args.preview: members[0][4]='late'\n"), old...), 1), 0600))
	})
	instrument(t, f)
	p := f.record(t)
	a := f.authorize(t, p)
	alt := generateBase(t, t.TempDir(), f.runs, nil)
	api := f.serve(t)
	c := f.runCmd(p.ID, a.ID, "settling")
	pid := stopPoint(t, c, "published")
	var run string
	files, e := os.ReadDir(f.runs)
	require(t, e)
	for _, x := range files {
		if x.IsDir() && x.Name() != alt && x.Name() != f.base && !strings.HasPrefix(x.Name(), ".") {
			run = x.Name()
		}
	}
	if run == "" {
		t.Fatal("archive missing")
	}
	// Get a pinned table from the same real archive using the old P03 registration.
	legacy := filepath.Join(t.TempDir(), "legacy")
	require(t, os.CopyFS(legacy, os.DirFS(f.work)))
	require(t, os.RemoveAll(filepath.Join(legacy, "jobs")))
	reg := filepath.Join(legacy, "requests", "settling.json")
	var binding branch.Binding
	require(t, json.Unmarshal(data(t, reg), &binding))
	require(t, os.WriteFile(reg, encodeTest(binding), 0600))
	q := contrast.Request{Base: f.base, Against: []string{run}}
	original, e := contrast.Generate(f.runs, legacy, q)
	require(t, e)
	table := filepath.Join(t.TempDir(), "old.json")
	require(t, os.WriteFile(table, encodeTest(original), 0600))
	require(t, os.WriteFile(filepath.Join(f.work, "gate-"+run), nil, 0600))
	cli := f.command("contrast", "-base", f.base, "-against", run)
	replay := f.command("contrast", "-verify", table)
	diagnostic := f.command("contrast", "-base", alt, "-against", run)
	var out [3]bytes.Buffer
	for i, cmd := range []*exec.Cmd{cli, replay, diagnostic} {
		cmd.Stdout = &out[i]
		cmd.Stderr = &out[i]
		require(t, cmd.Start())
	}
	http := make(chan int, 1)
	go func() {
		code, err := api.call("contrast", q, nil)
		if err != nil {
			t.Error(err)
		}
		http <- code
	}()
	var paused []int
	release := func() {
		for _, p := range paused {
			syscall.Kill(p, syscall.SIGCONT)
		}
		paused = nil
	}
	defer release()
	until(t, "four readers paused", func() bool {
		paths, _ := filepath.Glob(filepath.Join(f.work, "paused-*"))
		paused = nil
		for _, file := range paths {
			id, _ := strconv.Atoi(strings.TrimPrefix(filepath.Base(file), "paused-"))
			if id > 1 {
				paused = append(paused, id)
			}
		}
		if len(paused) != 4 {
			return false
		}
		for _, id := range paused {
			b, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(id)).Output()
			if !strings.HasPrefix(strings.TrimSpace(string(b)), "T") {
				return false
			}
		}
		return true
	})
	require(t, syscall.Kill(pid, syscall.SIGCONT))
	c.Wait()
	gone(t, pid)
	j := f.terminal(t, "settling")
	if j.Receipt == nil || j.Receipt.Reason != "preview_mismatch" {
		t.Fatal(j)
	}
	release()
	cli.Wait()
	replay.Wait()
	diagnostic.Wait()
	code := <-http
	var result contrast.Table
	require(t, json.Unmarshal(out[2].Bytes(), &result))
	row := result.Rows[1]
	t.Logf("cli=%d HTTP=%d verify=%d diagnostic estimate=%s reasons=%v", cli.ProcessState.ExitCode(), code, replay.ProcessState.ExitCode(), encodeTest(row.Estimate), row.Reasons)
	if cli.ProcessState.ExitCode() != 2 || code != 400 || replay.ProcessState.ExitCode() != 1 || !strings.Contains(out[1].String(), "preview_mismatch") {
		t.Errorf("readers used quarantined result %.150s", out[1].String())
	}
	if row.Estimate != nil || row.Estimate15 != "" || row.SE != nil || row.Interval != nil || row.Delta != nil || !strings.Contains(strings.Join(row.Reasons, " "), "preview_mismatch") {
		t.Error("diagnostic disclosed estimate")
	}
	require(t, os.Remove(filepath.Join(f.work, "gate-"+run)))
	path := filepath.Join(f.work, "quarantine", run+".json")
	other := bytes.ReplaceAll(data(t, path), []byte(run), []byte(alt))
	for _, condition := range []string{"missing", "foreign"} {
		t.Run(condition, func(t *testing.T) {
			if condition == "missing" {
				require(t, os.Remove(path))
			} else {
				require(t, os.WriteFile(path, other, 0600))
			}
			f.compareEvidence(t, api, run, "", table, false)
			_, err := contrast.Generate(f.runs, f.work, q)
			if !errors.Is(err, branch.ErrQuarantine) || !errors.Is(err, branch.ErrStale) {
				t.Error("missing dual error", err)
			}
			var diagnostic contrast.Table
			out, e := f.command("contrast", "-base", alt, "-against", run, "-trace", "c00650").Output()
			require(t, e)
			require(t, json.Unmarshal(out, &diagnostic))
			check := func(tbl contrast.Table) {
				r := tbl.Rows[1]
				if r.Estimate != nil || r.Estimate15 != "" || r.SE != nil || r.Interval != nil || r.Delta != nil || !strings.Contains(strings.Join(r.Reasons, " "), "preview_mismatch") || len(r.Trace) != 5 || r.Trace[4].After != "" {
					t.Errorf("estimate=%s trace=%v", encodeTest(r.Estimate), r.Trace)
				}
			}
			check(diagnostic)
			var web contrast.Table
			code, e := api.call("contrast", contrast.Request{Base: alt, Against: []string{run}, Trace: "c00650"}, &web)
			require(t, e)
			if code != 200 {
				t.Fatal(code)
			}
			check(web)
		})
	}
}
