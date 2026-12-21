package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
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
	t.Parallel()
	f := jobSetup(t, func(m *baseline.Manifest, src string) {
		m.Steps[0].TimeoutSeconds = 5
		file := filepath.Join(src, "scripts/pipeline.py")
		extra := `
import os,sys,subprocess
if os.getenv('DESCENDANT') and "--preview" not in sys.argv:
    subprocess.Popen([sys.executable,'-c',"import os,time,signal;signal.signal(signal.SIGTERM,signal.SIG_IGN);open(os.environ['DESCENDANT'],'w').write(str(os.getpid()));time.sleep(90)"],stdin=subprocess.DEVNULL,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
`
		require(t, os.WriteFile(file, append([]byte(extra), data(t, file)...), 0600))
	})
	p := f.proposal(t, "p")
	a := f.authorize(t, p)
	c := f.runCmd(p.ID, a.ID, "orphan")
	marker := filepath.Join(t.TempDir(), "child")
	c.Env = append(os.Environ(), "DESCENDANT="+marker)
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
	select {
	case err := <-done:
		t.Log("deadline", time.Since(start), err)
		if time.Since(start) < 9*time.Second {
			t.Error("no grace period")
		}
	case <-time.After(19 * time.Second):
		t.Error("deadline expired, child still running")
		syscall.Kill(pid, syscall.SIGKILL)
		<-done
	}
	gone(t, -pg)
	gone(t, pid)
	f.terminal(t, "orphan")
}

func TestFirstRegistration(t *testing.T) {
	t.Parallel()
	f := jobSetup(t, nil)
	instrument(t, f)
	p := f.proposal(t, "p")
	v, e := f.Preview(p.ID)
	require(t, e)
	for _, point := range []string{"step-synced", "request-synced", "active-created", "active-writing", "before-registered"} {
		t.Run(point, func(t *testing.T) {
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
	for _, at := range []string{"validated", "consumed"} {
		t.Run(at, func(t *testing.T) {
			a := f.authorize(t, p)
			c := f.runCmd(p.ID, a.ID, at)
			pid := stopPoint(t, c, at)
			require(t, syscall.Kill(pid, syscall.SIGKILL))
			c.Wait()
			gone(t, pid)
			require(t, f.command("job", "recover").Run())
			j := f.terminal(t, at)
			if at == "consumed" {
				if j.Exec != "unverified" {
					t.Fatal(j.Exec)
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
