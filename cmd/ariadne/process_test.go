package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func slowFixture(t *testing.T, timeout int) *jobFixture {
	samples := filepath.Join(t.TempDir(), "agents")
	require(t, os.CopyFS(samples, os.DirFS("../../examples/p04-agents")))
	return jobSetup(t, func(m *baseline.Manifest, src string) {
		m.Steps[0].TimeoutSeconds = timeout
		m.Steps[0].Pipeline = append(m.Steps[0].Pipeline, []string{"/usr/bin/python3", "scripts/pass.py"})
		m.Reference.Commands[m.Steps[0].Name] = baseline.Command{Workdir: m.Steps[0].Workdir, Pipeline: m.Steps[0].Pipeline}
		for _, file := range []string{"slow.py", "pass.py"} {
			m.Files = append(m.Files, baseline.Source{Path: "scripts/" + file, Role: "script"})
		}
		require(t, os.WriteFile(filepath.Join(src, "scripts/slow.py"), data(t, filepath.Join(samples, "slow/slow.py")), 0600))
		call := `import os, sys
sys.dont_write_bytecode = True
if os.getenv("ARIADNE_JOB_ID") and os.getenv("ARIADNE_SLOW_LAUNCH_LOG") and "--preview" not in sys.argv:
    import slow
    slow.main(os.path.basename(__file__),os.getenv("MODE","normal"))
`
		require(t, os.WriteFile(filepath.Join(src, "scripts/pass.py"), []byte(call+"sys.stdout.write(sys.stdin.read())\n"), 0600))
		file := filepath.Join(src, "scripts/pipeline.py")
		require(t, os.WriteFile(file, append([]byte(call), data(t, file)...), 0600))
	})
}
func (f *jobFixture) authorize(t *testing.T, p *branch.Proposal) *branch.Authorization {
	v, e := f.Preview(p.ID)
	require(t, e)
	a, e := f.Authorize("tester", "", []branch.Item{{Proposal: p.ID, Version: v.Version}}, 1)
	require(t, e)
	return a
}
func (f *jobFixture) command(args ...string) *exec.Cmd {
	c := exec.Command(f.bin, append(args, "-workspace", f.work, "-runs", f.runs)...)
	c.Stderr = os.Stderr
	return c
}
func (f *jobFixture) runCmd(p string, a, req string) *exec.Cmd {
	return f.command("branch", "run", "-proposal", p, "-authorization", a, "-request-id", req, "-by", "tester")
}
func (f *jobFixture) control(t *testing.T, op, id string) {
	t.Helper()
	_, e := f.command("job", op, "-job", jobs.ID(id)).Output()
	require(t, e)
}
func until(t *testing.T, what string, fn func() bool) {
	t.Helper()
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end); {
		if fn() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("timeout", what)
}
func (f *jobFixture) terminal(t *testing.T, id string) *jobs.Job {
	t.Helper()
	var j *jobs.Job
	until(t, id, func() bool {
		var e error
		j, e = f.Jobs().Get(jobs.ID(id))
		return e == nil && j.Terminal() && j.CostState != "reserved"
	})
	_, mark := os.Stat(filepath.Join(f.work, "proposals", j.Proposal, "previews", strconv.Itoa(j.Version), "complete"))
	raw, _ := os.ReadFile(filepath.Join(f.work, "jobs", j.ID, "stages.jsonl"))
	t.Logf("job_id=%s request_id=%s v=%d complete=%t exec=%s outcome=%s pipeline=%d cost=%v", j.ID, id, j.Version, mark == nil, j.Exec, j.Outcome, bytes.Count(raw, []byte(`"role":"stage"`))+bytes.Count(raw, []byte(`"role":"preview"`)), j.Usage)
	return j
}
func (f *jobFixture) startSlow(t *testing.T, id, mode, seconds string) (*exec.Cmd, int) {
	return f.startPrepared(t, id, mode, seconds, f.prepareSlow(t, id))
}
func (f *jobFixture) prepareSlow(t *testing.T, id string) *exec.Cmd {
	p := f.proposal(t, "proposal-"+id)
	a := f.authorize(t, p)
	return f.runCmd(p.ID, a.ID, id)
}
func (f *jobFixture) startPrepared(t *testing.T, id, mode, seconds string, c *exec.Cmd) (*exec.Cmd, int) {
	log := filepath.Join(t.TempDir(), "launch")
	c.Env = append(os.Environ(), "MODE="+mode, "ARIADNE_SLOW_SECONDS="+seconds, "ARIADNE_SLOW_LAUNCH_LOG="+log)
	require(t, c.Start())
	t.Cleanup(func() {
		if c.ProcessState == nil {
			_ = f.Jobs().Control(jobs.ID(id), "stop")
			c.Wait()
		}
	})
	var pg int
	until(t, id+" stages", func() bool {
		b, _ := os.ReadFile(log)
		lines := bytes.Split(bytes.TrimSpace(b), []byte("\n"))
		n := 2
		if mode == "children" || mode == "leader_exits" {
			n = 4
		}
		if len(lines) < n {
			return false
		}
		for _, line := range lines {
			var s jobs.Stage
			if json.Unmarshal(line, &s) != nil {
				return false
			}
			if pg != 0 && pg != s.PGID {
				t.Fatal("separate groups")
			}
			pg = s.PGID
		}
		return pg > 1
	})
	return c, pg
}
func gone(t *testing.T, pid int) {
	t.Helper()
	until(t, fmt.Sprint("ESRCH ", pid), func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) })
}
func TestJobControl(t *testing.T) {
	for _, mode := range []string{"children", "ignore_term", "timeout", "death"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			timeout := 60
			if mode == "timeout" {
				timeout = 5
			}
			f := slowFixture(t, timeout)
			c, pg := f.startSlow(t, mode, mode, "35")
			if mode == "death" {
				var started struct{ PID int }
				require(t, json.Unmarshal(data(t, filepath.Join(f.work, "jobs", jobs.ID(mode), "started")), &started))
				require(t, syscall.Kill(started.PID, syscall.SIGKILL))
				gone(t, started.PID)
				require(t, f.command("job", "recover").Run())
			} else {
				f.control(t, "pause", mode)
				stats, e := exec.Command("ps", "-o", "stat=", "-g", strconv.Itoa(pg)).Output()
				require(t, e)
				fields := strings.Fields(string(stats))
				if len(fields) < 3 {
					t.Fatal(fields)
				}
				for _, stat := range fields {
					if stat[0] != 'T' {
						t.Fatal(fields)
					}
				}
				if mode != "timeout" {
					f.control(t, "stop", mode)
				}
			}
			err := c.Wait()
			j := f.terminal(t, mode)
			gone(t, -pg)
			if mode == "death" {
				if j.Exec != "unverified" {
					t.Fatal(j.Exec)
				}
				return
			}
			if c.ProcessState.ExitCode() != 1 {
				t.Fatal(err)
			}
			if j.Outcome != "stopped" || j.Receipt == nil || len(j.Receipt.ExitCodes) != 2 {
				t.Fatal(j.Receipt)
			}
		})
	}
}
func TestConcurrentJobs(t *testing.T) {
	t.Parallel()
	f := slowFixture(t, 60)
	// Only dispatch C after the stop event, without spending B's grace
	// period running a separate preview for C.
	next := f.prepareSlow(t, "C")
	a, pgA := f.startSlow(t, "A", "normal", "7")
	f.control(t, "pause", "A")
	b, pgB := f.startSlow(t, "B", "ignore_term", "45")
	if pgA == pgB || syscall.Kill(-pgA, 0) != nil {
		t.Fatal("jobs did not overlap")
	}
	s := httptest.NewServer(f.Jobs().Handler(func([]jobs.Event) error { return nil }))
	defer s.Close()
	r, e := s.Client().Get(s.URL + "/v1/events/stream?after=0")
	require(t, e)
	defer r.Body.Close()
	scan := bufio.NewScanner(r.Body)
	seen := make(chan jobs.Event, 128)
	go func() {
		defer close(seen)
		for scan.Scan() {
			if rest, ok := strings.CutPrefix(scan.Text(), "data: "); ok {
				var ev jobs.Event
				if json.Unmarshal([]byte(rest), &ev) == nil {
					seen <- ev
				}
			}
		}
	}()
	var seq int64
	waitEvent := func(id, kind string) {
		t.Helper()
		for {
			select {
			case ev := <-seen:
				seq++
				if ev.Seq != seq {
					t.Fatal("hole", seq)
				}
				if ev.JobID == jobs.ID(id) && ev.Type == kind {
					return
				}
			case <-time.After(8 * time.Second):
				t.Fatal("missed", kind)
			}
		}
	}
	f.control(t, "stop", "B")
	waitEvent("B", "stop_requested")
	c, pgC := f.startPrepared(t, "C", "normal", "1", next)
	if j, err := f.Jobs().Get(jobs.ID("B")); err != nil || !j.StopRequested || j.Receipt != nil {
		t.Fatal("B must still be stopping when C starts", err)
	}
	if e = b.Wait(); b.ProcessState.ExitCode() != 1 {
		t.Fatal(e)
	}
	gone(t, -pgB)
	jb := f.terminal(t, "B")
	if jb.Outcome != "stopped" || jb.Receipt.JobID != jb.ID || jb.Receipt.Run == "" || syscall.Kill(-pgA, 0) != nil {
		t.Fatal("wrong cancellation")
	}
	require(t, c.Wait())
	gone(t, -pgC)
	f.control(t, "resume", "A")
	waitEvent("A", "resumed")
	require(t, a.Wait())
	gone(t, -pgA)
	waitEvent("A", "settled")
	ja, jc := f.terminal(t, "A"), f.terminal(t, "C")
	if ja.Outcome != "succeeded" || jc.Outcome != "succeeded" || jc.Receipt.JobID != jc.ID || jc.Receipt.Run == jb.Receipt.Run || ja.Receipt.Run == jc.Receipt.Run || len(ja.Receipt.Scripts) < 5 {
		t.Fatal(ja.Receipt, jc.Receipt)
	}
}
func TestOrphanedGroup(t *testing.T) {
	t.Parallel()
	f := slowFixture(t, 60)
	c, pg := f.startSlow(t, "orphan", "children", "45")
	var started struct{ PID int }
	require(t, json.Unmarshal(data(t, filepath.Join(f.work, "jobs", jobs.ID("orphan"), "started")), &started))
	// Force the group leader to disappear while descendants still run.
	require(t, syscall.Kill(pg, syscall.SIGKILL))
	gone(t, pg)
	require(t, syscall.Kill(-pg, 0))
	killCore(t, c)
	require(t, f.command("job", "recover").Run())
	require(t, syscall.Kill(-pg, 0))
	require(t, syscall.Kill(started.PID, syscall.SIGKILL))
	gone(t, started.PID)
	require(t, f.command("job", "recover").Run())
	gone(t, -pg)
	if j := f.terminal(t, "orphan"); j.Exec != "unverified" || j.CostState != "unknown" {
		t.Fatal(j)
	}
}
