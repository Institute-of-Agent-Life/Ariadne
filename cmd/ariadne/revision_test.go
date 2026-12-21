package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func TestWorkspaceIdentity(t *testing.T) {
	t.Parallel()
	a := jobSetup(t, nil)
	instrument(t, a)
	b := slowFixture(t, 60)
	p := a.proposal(t, "one")
	auth := a.authorize(t, p)
	other, pg := b.startSlow(t, "same", "normal", "12")
	c := a.runCmd(p.ID, auth.ID, "same")
	pid := stopPoint(t, c, "started")
	st := jobs.Stage{Role: "hold", PID: pg, PGID: pg, Start: "expired"}
	require(t, os.WriteFile(filepath.Join(a.work, "jobs", jobs.ID("same"), "stages.jsonl"), append(encodeTest(st), '\n'), 0600))
	require(t, syscall.Kill(pid, syscall.SIGKILL))
	c.Wait()
	gone(t, pid)
	require(t, a.command("job", "recover").Run())
	aJob := a.terminal(t, "same")
	if e := syscall.Kill(-pg, 0); e != nil {
		t.Fatalf("other workspace group %d gone: %v", pg, e)
	}
	if aJob.Exec != "unverified" {
		t.Fatal(aJob.Exec)
	}
	b.control(t, "pause", "same")
	b.control(t, "resume", "same")
	b.control(t, "stop", "same")
	other.Wait()
	gone(t, -pg)
}

func TestLaunchGate(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"after-holder", "after-stage"} {
		for _, op := range []string{"resume", "stop"} {
			t.Run(point+"-"+op, func(t *testing.T) {
				t.Parallel()
				f := slowFixture(t, 60)
				instrument(t, f)
				p := f.proposal(t, "p")
				a := f.authorize(t, p)
				c := f.runCmd(p.ID, a.ID, "wait")
				gate := filepath.Join(t.TempDir(), "waiting")
				c.Env = append(os.Environ(), "TEST_GATE="+gate, "ARIADNE_SLOW_LAUNCH_LOG="+gate+"-log", "ARIADNE_SLOW_SECONDS=1")
				pid := stopPoint(t, c, point)
				id := jobs.ID("wait")
				stages := filepath.Join(f.work, "jobs", id, "stages.jsonl")
				before := data(t, stages)
				var holder jobs.Stage
				require(t, json.Unmarshal(bytes.Split(before, []byte("\n"))[0], &holder))
				f.control(t, "pause", "wait")
				require(t, syscall.Kill(pid, syscall.SIGCONT))
				until(t, "wait or new stage", func() bool { _, e := os.Stat(gate); return e == nil || !bytes.Equal(before, data(t, stages)) })
				if !bytes.Equal(before, data(t, stages)) {
					t.Error("launched while paused")
				}
				f.control(t, op, "wait")
				err := c.Wait()
				gone(t, pid)
				gone(t, -holder.PGID)
				got := data(t, stages)
				if op == "resume" {
					if err != nil || bytes.Count(got, []byte(`"role":"stage"`)) != 2 {
						t.Fatal("did not resume", err)
					}
				} else if !bytes.Equal(got, before) {
					t.Error("stage launched despite cancel")
				}
			})
		}
	}
}

func TestDescendantDeadline(t *testing.T) {
	for _, mode := range []string{"inherited", "minimal", "unknown"} {
		t.Run(mode, func(t *testing.T) { t.Parallel(); descendantDeadline(t, mode) })
	}
}
func descendantDeadline(t *testing.T, mode string) {
	f := jobSetup(t, func(m *baseline.Manifest, src string) {
		m.Steps[0].TimeoutSeconds = 5
		file := filepath.Join(src, "scripts/pipeline.py")
		extra := `
import os,sys,subprocess
if os.getenv('DESCENDANT') and "--preview" not in sys.argv:
    subprocess.Popen([sys.executable,'-c',"import os,time,signal;signal.signal(signal.SIGTERM,signal.SIG_IGN);open(os.environ['DESCENDANT'],'w').write(str(os.getpid()));time.sleep(90)"],stdin=subprocess.DEVNULL,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,env={"DESCENDANT":os.environ["DESCENDANT"]} if os.getenv("MINIMAL") else None)
`
		require(t, os.WriteFile(file, append([]byte(extra), data(t, file)...), 0600))
	})
	p := f.proposal(t, "p")
	a := f.authorize(t, p)
	c := f.runCmd(p.ID, a.ID, "orphan")
	marker := filepath.Join(t.TempDir(), "child")
	c.Env = append(os.Environ(), "DESCENDANT="+marker)
	if mode != "inherited" {
		c.Env = append(c.Env, "MINIMAL=1")
	}
	checkQueries := func(kill bool) {
		if mode != "unknown" {
			return
		}
		for _, raw := range bytes.Fields(data(t, marker+".ps")) {
			q, e := strconv.Atoi(string(raw))
			require(t, e)
			if q <= 1 {
				t.Fatal(q)
			}
			if kill {
				syscall.Kill(q, syscall.SIGKILL)
			} else {
				gone(t, q)
			}
		}
	}
	if mode == "unknown" {
		// Simulate failure to enumerate a group, without interfering with
		// process-start evidence or the test's own identity checks.
		dir, err := os.MkdirTemp(filepath.Dir(f.bin), "no-group-")
		require(t, err)
		t.Cleanup(func() { os.RemoveAll(dir) })
		ps, err := exec.LookPath("ps")
		require(t, err)
		require(t, os.WriteFile(filepath.Join(dir, "ps"), []byte("#!/bin/sh\nif [ \"$3\" = -g ]; then echo $$ >> \"$DESCENDANT.ps\"; exec /bin/sleep 35; fi\nexec "+ps+" \"$@\"\n"), 0700))
		c.Env = append(c.Env, "PATH="+dir+":"+os.Getenv("PATH"))
	}
	require(t, c.Start())
	var pid int
	until(t, "descendant", func() bool { b, _ := os.ReadFile(marker); pid, _ = strconv.Atoi(string(b)); return pid > 1 })
	pg, e := syscall.Getpgid(pid)
	require(t, e)
	start := time.Now()
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	gone(t, pg)
	require(t, syscall.Kill(pid, 0))
	limit := 19 * time.Second
	if mode == "unknown" {
		limit += 3 * time.Second
	}
	select {
	case err := <-done:
		t.Log("deadline", time.Since(start), err)
		if time.Since(start) < 9*time.Second {
			t.Error("no grace period")
		}
		if mode == "unknown" {
			// Only the fixture owns this child now. The supervisor must
			// leave it alone and retain the slot.
			if syscall.Kill(pid, 0) != nil {
				t.Error("unverified group was killed")
			} else {
				require(t, syscall.Kill(pid, syscall.SIGKILL))
			}
			if j := f.terminal(t, "orphan"); j.Exec != "unverified" || j.CostState != "unknown" {
				t.Error(j.Exec, j.CostState)
			}
		}
	case <-time.After(limit):
		t.Error("deadline expired, child still running")
		syscall.Kill(pid, syscall.SIGKILL)
		checkQueries(true)
		<-done
	}
	checkQueries(false)
	gone(t, -pg)
	gone(t, pid)
	f.terminal(t, "orphan")
}

func TestFirstRegistration(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"ledger-created", "ledger-writing", "step-synced", "request-synced", "active-created", "active-writing", "before-registered"} {
		t.Run(point, func(t *testing.T) {
			f := jobSetup(t, nil)
			instrument(t, f)
			p := f.proposal(t, "p")
			v, e := f.Preview(p.ID)
			require(t, e)
			a, e := f.Authorize("tester", point, []branch.Item{{Proposal: p.ID, Version: v.Version}}, 1)
			require(t, e)
			c := f.runCmd(p.ID, a.ID, point)
			stopPoint(t, c, point)
			killCore(t, c)
			if e = exec.Command(f.bin, "job", "recover", "-workspace", f.work).Run(); e != nil {
				t.Error("recovery failed", e)
			}
			var pair [2]*exec.Cmd
			var outputs [2]bytes.Buffer
			for i := range pair {
				pair[i] = f.runCmd(p.ID, a.ID, point)
				pair[i].Stdout = &outputs[i]
				require(t, pair[i].Start())
			}
			for i, retry := range pair {
				err := retry.Wait()
				var result branch.Result
				if err == nil || retry.ProcessState.ExitCode() != 1 || json.Unmarshal(outputs[i].Bytes(), &result) != nil || result.Status != "abandoned" {
					t.Errorf("retry %d: %v %s", i, err, outputs[i].String())
				}
			}
			j, e := f.Jobs().Get(jobs.ID(point))
			if e != nil || j.Exec != "abandoned" {
				t.Errorf("missing original job %s err=%v", point, e)
				return
			}
			f.terminal(t, point)
			events, e := f.Jobs().Read(&jobs.Cursor{})
			require(t, e)
			n := 0
			for _, v := range events {
				if v.JobID == j.ID && v.Type == "registered" {
					n++
				}
			}
			if n != 1 {
				t.Errorf("registered events=%d", n)
			}
			if _, err := os.Stat(filepath.Join(f.work, "jobs", j.ID, "stages.jsonl")); !os.IsNotExist(err) {
				t.Fatal("started")
			}
			require(t, f.runCmd(p.ID, a.ID, point+"-fresh").Run())
			if f.runCmd(p.ID, a.ID, point+"-again").Run() == nil {
				t.Fatal("duplicate debit")
			}
		})
	}
}

func TestGrantEvidence(t *testing.T) {
	t.Parallel()
	f := jobSetup(t, nil)
	instrument(t, f)
	p := f.proposal(t, "p")
	for _, at := range []string{"validated", "consumed", "missing", "empty", "foreign", "digest", "state", "nonce", "ledger"} {
		t.Run(at, func(t *testing.T) {
			a := f.authorize(t, p)
			c := f.runCmd(p.ID, a.ID, at)
			point := at
			if at != "validated" {
				point = "consumed"
			}
			pid := stopPoint(t, c, point)
			require(t, syscall.Kill(pid, syscall.SIGKILL))
			c.Wait()
			gone(t, pid)
			require(t, f.command("job", "recover").Run())
			j := f.terminal(t, at)
			if point == "consumed" {
				if j.Exec != "unverified" {
					t.Fatal(j.Exec)
				}
				if at != "consumed" {
					path := filepath.Join(f.work, "jobs", j.ID, "grant.json")
					if at == "ledger" {
						path = filepath.Join(f.work, "ledger", at+".jsonl")
					}
					orig := data(t, path)
					var g jobs.Grant
					if at != "ledger" {
						require(t, json.Unmarshal(orig, &g))
					}
					switch at {
					case "missing":
						require(t, os.Remove(path))
					case "empty":
						require(t, os.WriteFile(path, []byte("{}"), 0600))
					case "foreign":
						var owner struct {
							Request string `json:"request_id"`
						}
						require(t, json.Unmarshal(data(t, filepath.Join(f.work, "proposals", p.ID, "http-previews", strconv.Itoa(a.Items[0].Version), "owner.json")), &owner))
						require(t, os.WriteFile(path, data(t, filepath.Join(f.work, "jobs", jobs.ID(owner.Request), "grant.json")), 0600))
					case "ledger":
						lines := bytes.Split(orig, []byte("\n"))
						require(t, os.WriteFile(path, append(orig, append(bytes.Replace(lines[1], []byte(`"reserved"`), []byte(`"started"`), 1), '\n')...), 0600))
					default:
						switch at {
						case "nonce":
							g.Nonce += "x"
						case "digest":
							g.Digest = "bad"
						case "state":
							g.State = "bad"
						}
						require(t, os.WriteFile(path, encodeTest(g), 0600))
					}
					before := snapshotWork(t, f.work)
					err := f.Jobs().Resolve(j.ID, jobs.Resolution{Outcome: "abandoned"})
					got, e := f.Jobs().Get(j.ID)
					require(t, e)
					if err == nil || got.Exec != "unverified" || !reflect.DeepEqual(before, snapshotWork(t, f.work)) {
						t.Fatalf("bad %s grant: err=%v exec=%s", at, err, got.Exec)
					}
					require(t, os.WriteFile(path, orig, 0600))
				}
				require(t, f.Jobs().Resolve(j.ID, jobs.Resolution{Outcome: "abandoned"}))
				j = f.terminal(t, at)
			}
			if j.Exec != "abandoned" {
				t.Fatalf("%s stuck %s", at, j.Exec)
			}
			if _, e := os.Stat(filepath.Join(f.work, "jobs", j.ID, "started")); !os.IsNotExist(e) {
				t.Fatal(e)
			}
			require(t, f.runCmd(p.ID, a.ID, at+"-fresh").Run())
			if f.runCmd(p.ID, a.ID, at+"-again").Run() == nil {
				t.Fatal("double debit")
			}
		})
	}
}

func TestPreviewStartEvidence(t *testing.T) {
	t.Parallel()
	f := jobSetup(t, nil)
	instrument(t, f)
	p := f.proposal(t, "preview")
	c := f.command("branch", "preview", "-proposal", p.ID)
	pid := stopPoint(t, c, "http-preview-json")
	require(t, syscall.Kill(pid, syscall.SIGKILL))
	c.Wait()
	gone(t, pid)
	require(t, f.command("job", "recover").Run())
	var owner struct {
		Request string `json:"request_id"`
	}
	require(t, json.Unmarshal(data(t, filepath.Join(f.work, "proposals", p.ID, "http-previews", "1", "owner.json")), &owner))
	j := f.terminal(t, owner.Request)
	dir := filepath.Join(f.work, "jobs", j.ID)
	if j.Exec != "unverified" || !bytes.Contains(data(t, filepath.Join(dir, "stages.jsonl")), []byte(`"role":"preview"`)) {
		t.Fatal(j)
	}
	require(t, os.Remove(filepath.Join(dir, "started")))
	before := snapshotWork(t, f.work)
	s := f.Jobs()
	released := false
	s.Release = func(*jobs.Job) error { released = true; return nil }
	err := s.Resolve(j.ID, jobs.Resolution{Outcome: "abandoned"})
	got, e := s.Get(j.ID)
	require(t, e)
	if err == nil || released || got.Exec != "unverified" || !reflect.DeepEqual(before, snapshotWork(t, f.work)) {
		t.Errorf("resolve=%v exec=%s released=%t", err, got.Exec, released)
	}
}

func TestConflictCommand(t *testing.T) {
	t.Parallel()
	for _, runs := range []bool{false, true} {
		f := jobSetup(t, nil)
		instrument(t, f)
		p := f.proposal(t, "conflict")
		a := f.authorize(t, p)
		c := f.runCmd(p.ID, a.ID, "broken")
		stopPoint(t, c, "step-synced")
		killCore(t, c)
		raw := data(t, filepath.Join(f.work, "jobs", ".registering"))
		var j jobs.Job
		require(t, json.Unmarshal(raw, &j))
		var b branch.Binding
		require(t, json.Unmarshal(j.Args, &b))
		b.Authorization = "other"
		path := filepath.Join(f.work, "ledger", j.RequestID+".jsonl")
		require(t, os.MkdirAll(filepath.Dir(path), 0700))
		stage := func(name string) []byte {
			return append(encodeTest(struct {
				branch.Binding
				Stage string `json:"stage"`
			}{b, name}), '\n')
		}
		initial := stage("registered")
		require(t, os.WriteFile(path, append(append(stage("registered"), stage("reserved")...), stage("started")...), 0600))
		if f.command("job", "recover").Run() == nil {
			t.Error("contradiction not detected")
		}
		file := filepath.Join(t.TempDir(), "resolve.json")
		require(t, os.WriteFile(file, encodeTest(jobs.Resolution{Outcome: "abandoned", Reason: "reviewed"}), 0600))
		call := func(op string) ([]byte, error) {
			args := []string{"job", op, j.ID, "-workspace", f.work}
			if runs {
				args = []string{"job", op, "-workspace", f.work, "-job", j.ID}
			}
			if runs {
				args = append(args, "-runs", f.runs)
			}
			if op == "resolve" {
				args = append(args, "-in", file)
			}
			return exec.Command(f.bin, args...).CombinedOutput()
		}
		before := snapshotWork(t, f.work)
		if _, e := call("resolve"); e == nil || !reflect.DeepEqual(before, snapshotWork(t, f.work)) {
			t.Error("ledger start ignored")
		}
		// Replace the synthetic contradiction with a pre-start one.
		require(t, os.WriteFile(path, initial, 0600))
		for _, op := range []string{"show", "resolve", "show"} {
			out, e := call(op)
			if e != nil || op == "show" && !bytes.Contains(out, []byte("矛盾登記")) || op == "resolve" && !bytes.Contains(out, []byte("reviewed")) {
				t.Errorf("runs=%t %s %v %s", runs, op, e, out)
			}
		}
		if _, e := os.Stat(filepath.Join(f.work, "jobs", j.ID, "job.json")); !os.IsNotExist(e) {
			t.Error("unexpected projection")
		}
	}
}

func TestDeclaredRandomness(t *testing.T) {
	dep := t.TempDir()
	t.Setenv("R_LIBS_USER", dep)
	seed := filepath.Join(dep, "seed")
	require(t, os.WriteFile(seed, []byte("42"), 0600))
	f := jobSetup(t, func(_ *baseline.Manifest, src string) {
		path := filepath.Join(src, "scripts/pipeline.py")
		require(t, os.WriteFile(path, append([]byte("import os, random\nrandom.seed(int(open(os.path.join(os.environ['R_LIBS_USER'],'seed')).read()))\n"), data(t, path)...), 0600))
	})
	p := f.proposal(t, "p")
	a := f.authorize(t, p)
	req := branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "first", RequestedBy: "tester"}
	opt := branch.RunOptions{Deterministic: true, Random: "none"}
	first, e := f.RunWithOptions(req, opt)
	require(t, e)
	origin := f.terminal(t, "first")
	opt.Expected = origin.Conditions
	require(t, os.WriteFile(seed, []byte("51"), 0600))
	req.RequestID = "second"
	for range 2 {
		candidate, err := f.RunWithOptions(req, opt)
		if err != jobs.ErrDuplicate || candidate == nil || candidate.JobID != origin.ID {
			t.Fatal(candidate, err)
		}
		if !bytes.Contains(encodeTest(candidate), []byte(`"random_basis":"declared"`)) {
			t.Error("unlabelled candidate", candidate.Status)
		}
		if _, e := f.Jobs().Get(jobs.ID(req.RequestID)); !os.IsNotExist(e) {
			t.Fatal("automatic reuse", e)
		}
	}
	opt.ReuseFrom = origin.ID
	copy, e := f.RunWithOptions(req, opt)
	require(t, e)
	if copy.Run != first.Run || !bytes.Contains(encodeTest(copy), []byte(`"random_basis":"declared"`)) {
		t.Error("unlabelled reuse", copy.Status)
	}
	for _, id := range []string{origin.ID, copy.JobID} {
		out, e := f.command("job", "show", "-job", id).Output()
		require(t, e)
		if !bytes.Contains(out, []byte("沒有隨機性由宣告者聲明，未經核驗")) || !bytes.Contains(out, []byte(`"random_basis":"declared"`)) {
			t.Error("missing declaration warning", id)
		}
	}
}
