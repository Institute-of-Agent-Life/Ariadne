package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Compile a synchronization point into a private test binary. Production
// binaries have no environment variable that enables test stops.
func instrument(t *testing.T, f *jobFixture) {
	t.Helper()
	hookBuild.Do(func() {
		bin := f.bin + "-hooks"
		buildInstrumented(t, bin)
		hookBinary = bin
	})
	if hookBinary == "" {
		t.Fatal("instrumented command build failed")
	}
	f.bin = hookBinary
}
func buildInstrumented(t *testing.T, bin string) {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{}
	for file, fn := range map[string]string{"baseline/run.go": "return \"\", 2, fmt.Errorf(\"receipt: %w\", err)\n\t}", "jobs/jobs.go": "func (s *Store) stage(name string) error {", "branch/requests.go": "func (d *Dispatcher) httpStage(stage string) error {"} {
		path, e := filepath.Abs("../../internal/" + file)
		require(t, e)
		b := string(data(t, path))
		if !strings.Contains(b, fn) {
			t.Fatal(fn)
		}
		b = strings.Replace(b, "import (", "import (\n\"syscall\"\n\"strconv\"\n", 1)
		if strings.Contains(file, "requests.go") {
			b = strings.Replace(b, "\"strconv\"", "", 1)
		}
		name := "name"
		if file == "baseline/run.go" {
			name = `"p01-receipt"`
		}
		if strings.Contains(file, "requests.go") {
			name = "stage"
		}
		b = strings.Replace(b, fn, fn+`
 if `+name+`=="stage-wait" && os.Getenv("TEST_GATE")!=""{os.WriteFile(os.Getenv("TEST_GATE"),[]byte("waiting"),0600)}
 if _,testErr:=os.Stat(os.Getenv("TEST_READY"));os.IsNotExist(testErr) && os.Getenv("TEST_PAUSE")==`+name+`{
  path:=os.Getenv("TEST_READY")
  os.WriteFile(path,[]byte(strconv.Itoa(os.Getpid())),0600)
  syscall.Kill(os.Getpid(),syscall.SIGSTOP)
 }
 `, 1)
		file2 := filepath.Join(dir, filepath.Base(file))
		require(t, os.WriteFile(file2, []byte(b), 0600))
		files[path] = file2
	}
	// Split the actual first ledger write only in the fault-injection build.
	stages, e := filepath.Abs("../../internal/branch/stages.go")
	require(t, e)
	firstWrite := `_, err = f.Write(append(encode(stageEntry{b, stage}), '\n'))`
	ledger := string(data(t, stages))
	if !strings.Contains(ledger, firstWrite) {
		t.Fatal(firstWrite)
	}
	ledger = strings.Replace(ledger, firstWrite, `data := append(encode(stageEntry{b,stage}), '\n')
	if first {
		err=d.httpStage("ledger-created")
		if err==nil { _,err=f.Write(data[:1]);data=data[1:] }
		if err==nil {err=d.httpStage("ledger-writing")}
	}
	if err==nil {_,err=f.Write(data)}`, 1)
	files[stages] = filepath.Join(dir, "stages.go")
	require(t, os.WriteFile(files[stages], []byte(ledger), 0600))
	// Stop readers after the first quarantine lookup, before reading P01.
	path, e := filepath.Abs("../../internal/contrast/contrast.go")
	require(t, e)
	src := strings.Replace(string(data(t, path)), "import (", "import (\n\"syscall\"\n\"os\"\n", 1)
	const beforeRead = "r, e := src.readRun(runs, id, q.Focus)"
	if !strings.Contains(src, beforeRead) {
		t.Fatal(beforeRead)
	}
	src = strings.Replace(src, beforeRead, `
	if _,err:=os.Stat(workspace+"/gate-"+id); err==nil {
		os.WriteFile(fmt.Sprintf("%s/paused-%d",workspace,os.Getpid()),nil,0600)
		syscall.Kill(os.Getpid(),syscall.SIGSTOP)
	}
	`+beforeRead, 1)
	files[path] = filepath.Join(dir, "contrast.go")
	require(t, os.WriteFile(files[path], []byte(src), 0600))
	// Inject the policy hook into the new supervisor, which cannot inherit
	// the dispatcher's Go callbacks. Tests publish the veto under its lock.
	jobPath, e := filepath.Abs("job.go")
	require(t, e)
	source := string(data(t, jobPath))
	source = strings.Replace(source, "if supervisor {", `if supervisor {
	if path:=os.Getenv("TEST_VETO");path!="" {
		d.Configure=func(store *jobs.Store){
			store.Check=func(j *jobs.Job)error{
				if _,err:=os.Stat(path);err==nil{return jobs.ErrConflict}
				return nil
			}
		}
	}`, 1)
	file := filepath.Join(dir, "job.go")
	require(t, os.WriteFile(file, []byte(source), 0600))
	files[jobPath] = file
	overlay := filepath.Join(dir, "overlay.json")
	require(t, os.WriteFile(overlay, encodeTest(map[string]any{"Replace": files}), 0600))
	cmd := exec.Command("go", "build", "-overlay", overlay, "-o", bin, ".")
	cmd.Env = append(os.Environ(), "GOTMPDIR="+filepath.Dir(bin))
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(string(b), e)
	}
}
func stopPoint(t *testing.T, c *exec.Cmd, name string) int {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ready")
	c.Env = append(c.Environ(), "TEST_PAUSE="+name, "TEST_READY="+path)
	require(t, c.Start())
	var pid int
	t.Cleanup(func() {
		if pid > 1 {
			b, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
			if strings.HasPrefix(strings.TrimSpace(string(b)), "T") {
				syscall.Kill(pid, syscall.SIGCONT)
			}
		}
		if c.ProcessState == nil {
			c.Wait()
		}
	})
	until(t, name, func() bool {
		b, e := os.ReadFile(path)
		if e != nil {
			return false
		}
		pid, _ = strconv.Atoi(string(b))
		if pid <= 1 {
			return false
		}
		state, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		return strings.HasPrefix(strings.TrimSpace(string(state)), "T")
	})
	return pid
}
func killCore(t *testing.T, c *exec.Cmd) {
	require(t, c.Process.Kill())
	if c.Wait() == nil {
		t.Fatal("kill failed")
	}
	gone(t, c.Process.Pid)
}
func TestDelivery(t *testing.T) {
	t.Parallel()
	f := jobSetup(t, nil)
	instrument(t, f)
	p := f.proposal(t, "base")
	v, e := f.Preview(p.ID)
	require(t, e)
	for _, point := range []string{"registered", "reserved-durable", "issued", "reserved", "intent", "before-lock", "run-lock", "consumed", "started-marker", "started", "p01-receipt", "published", "lost-supervisor", "receipt", "exited", "settled", "before-holder"} {
		t.Run(point, func(t *testing.T) {
			a, e := f.Authorize("tester", point, []branch.Item{{Proposal: p.ID, Version: v.Version}}, 1)
			require(t, e)
			c := f.runCmd(p.ID, a.ID, point)
			stage := point
			if stage == "lost-supervisor" {
				stage = "published"
			}
			pid := stopPoint(t, c, stage)

			pre := pid == c.Process.Pid || point == "before-lock"
			if point == "before-holder" {
				b, e := exec.Command("pgrep", "-P", strconv.Itoa(pid)).Output()
				require(t, e)
				hold, e := strconv.Atoi(strings.TrimSpace(string(b)))
				require(t, e)
				require(t, syscall.Kill(pid, syscall.SIGKILL))
				gone(t, hold)
				c.Wait()
			} else {
				killCore(t, c)
				if point == "before-lock" {
					require(t, f.command("job", "recover").Run())
				}
				if point == "receipt" {
					// No branch request may be needed to repair a lagging projection.
					stages, e := f.Jobs().Read(&jobs.Cursor{})
					require(t, e)
					for _, ev := range stages {
						if ev.Type == "registered" && ev.JobID == jobs.ID(point) {
							require(t, os.WriteFile(filepath.Join(f.work, "jobs", ev.JobID, "job.json"), ev.Data, 0600))
							break
						}
					}
					require(t, syscall.Kill(pid, syscall.SIGKILL))
					gone(t, pid)
					f.serve(t)
					j := f.terminal(t, point)
					if j.Exec != "exited" || len(j.Usage) != 1 {
						t.Fatal("startup recovery", j.Exec)
					}
				} else if point == "lost-supervisor" {
					require(t, syscall.Kill(pid, syscall.SIGKILL))
					gone(t, pid)
				} else if pid != c.Process.Pid {
					require(t, syscall.Kill(pid, syscall.SIGCONT))
				}
			}
			var retries [2]*exec.Cmd
			var result [2]bytes.Buffer
			for i := range retries {
				cmd := f.runCmd(p.ID, a.ID, point)
				cmd.Stdout = &result[i]
				require(t, cmd.Start())
				retries[i] = cmd
			}
			for _, cmd := range retries {
				e := cmd.Wait()
				if e != nil && !pre && point != "before-holder" {
					t.Fatal(e)
				}
			}
			if pid != c.Process.Pid {
				gone(t, pid)
			}
			j := f.terminal(t, point)
			slots, e := filepath.Glob(filepath.Join(f.work, "authorizations", a.ID, "uses", "0", "[a-zA-Z0-9]*.json"))
			require(t, e)
			if pre || point == "before-holder" {
				if _, e := os.Stat(filepath.Join(f.work, "jobs", j.ID, "stages.jsonl")); !os.IsNotExist(e) {
					t.Fatal("unexpected pipeline")
				}
				if pre {
					if j.Exec != "abandoned" || len(slots) != 0 {
						t.Fatal(j.Exec, slots)
					}
					var g jobs.Grant
					if point != "registered" && point != "reserved-durable" {
						require(t, json.Unmarshal(data(t, filepath.Join(f.work, "jobs", j.ID, "grant.json")), &g))
						if g.State != "revoked" {
							t.Fatal(g.State)
						}
					}
				} else if j.Exec != "unverified" || len(slots) != 1 {
					t.Fatal(j.Exec)
				}
				return
			}
			logData := data(t, filepath.Join(f.work, "jobs", j.ID, "stages.jsonl"))
			if n := bytes.Count(logData, []byte(`"role":"stage"`)); n != 1 {
				t.Errorf("actual stage launches=%d want 1", n)
			}
			if point == "lost-supervisor" && !strings.Contains(j.Note, "P01") {
				t.Fatal(j.Note)
			}
			if j.Outcome != "succeeded" || len(j.Usage) != 1 || len(slots) != 1 || !bytes.Equal(result[0].Bytes(), result[1].Bytes()) || !bytes.Contains(result[0].Bytes(), []byte(j.Receipt.Run)) {
				t.Fatal(j.Exec, result[0].String(), result[1].String(), slots)
			}
			log, err := f.Jobs().Read(&jobs.Cursor{})
			require(t, err)
			counts := map[string]int{}
			for _, ev := range log {
				if ev.JobID == j.ID {
					counts[ev.Type]++
				}
			}
			for _, k := range []string{"registered", "reserved", "intent", "started", "exited", "settled"} {
				if counts[k] != 1 {
					t.Fatal(counts)
				}
			}
			if n := bytes.Count(data(t, filepath.Join(f.runs, "RECEIPTS.jsonl")), []byte(j.Receipt.Run)); n != 1 {
				t.Fatal("receipts", n)
			}
		})
	}
}
func TestGrant(t *testing.T) {
	t.Parallel()
	f := jobSetup(t, nil)
	instrument(t, f)
	p := f.proposal(t, "prop")
	for _, id := range []string{"revoked", "takeover", "duplicate"} {
		a := f.authorize(t, p)
		c := f.runCmd(p.ID, a.ID, id)
		if id != "duplicate" {
			file := filepath.Join(t.TempDir(), id)
			c.Env = append(os.Environ(), "TEST_VETO="+file)
			pid := stopPoint(t, c, "run-lock")
			require(t, f.Jobs().Locked(func() error { return os.WriteFile(file, []byte(id), 0600) }))
			require(t, syscall.Kill(pid, syscall.SIGCONT))
			if c.Wait() == nil {
				t.Fatal("veto ignored")
			}
			gone(t, pid)
			if _, err := os.Stat(filepath.Join(f.work, "jobs", jobs.ID(id), "stages.jsonl")); !os.IsNotExist(err) {
				t.Fatal("vetoed job launched")
			}
			if f.terminal(t, id).Exec != "abandoned" {
				t.Fatal(id)
			}
			continue
		}
		pid := stopPoint(t, c, "run-lock")
		var g jobs.Grant
		require(t, json.Unmarshal(data(t, filepath.Join(f.work, "jobs", jobs.ID(id), "grant.json")), &g))
		for range 2 {
			dup := f.command("supervise", "-job", jobs.ID(id))
			dup.Stdin = strings.NewReader(fmt.Sprintln(g.Nonce, false))
			if dup.Run() == nil {
				t.Fatal("duplicate")
			}
			if c.ProcessState == nil {
				require(t, syscall.Kill(pid, syscall.SIGCONT))
				require(t, c.Wait())
			}
		}
		j := f.terminal(t, id)
		if j.Outcome != "succeeded" || len(j.Usage) != 1 {
			t.Fatal(id)
		}
	}
}
func TestStaleGroup(t *testing.T) {
	t.Parallel()
	f := jobSetup(t, nil)
	instrument(t, f)
	p := f.proposal(t, "stale")
	a := f.authorize(t, p)
	c := f.runCmd(p.ID, a.ID, "stale")
	pid := stopPoint(t, c, "started")
	// The unrelated group has a real, live process. No job tag and a
	// different start time: even a signal to the stale group is incorrect.
	h := exec.Command(f.bin, "supervise-hold")
	h.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	input, e := h.StdinPipe()
	require(t, e)
	require(t, h.Start())
	defer func() { input.Close(); require(t, h.Wait()); gone(t, -h.Process.Pid) }()
	st := jobs.Stage{Role: "hold", PID: h.Process.Pid, PGID: h.Process.Pid, Start: "expired"}
	require(t, os.WriteFile(filepath.Join(f.work, "jobs", jobs.ID("stale"), "stages.jsonl"), append(encodeTest(st), '\n'), 0600))
	require(t, syscall.Kill(pid, syscall.SIGKILL))
	c.Wait()
	gone(t, pid)
	require(t, f.command("job", "recover").Run())
	j := f.terminal(t, "stale")
	if j.Exec != "unverified" || j.CostState != "unknown" {
		t.Fatal(j.Exec)
	}
	require(t, syscall.Kill(-st.PGID, 0))
}
func TestSimultaneousVersions(t *testing.T) {
	t.Parallel()
	f := jobSetup(t, nil)
	instrument(t, f)
	p := f.proposal(t, "versions")
	a := f.authorize(t, p)
	one := f.command("branch", "preview", "-proposal", p.ID)
	pid := stopPoint(t, one, "http-preview-json")
	killCore(t, one)
	two := f.command("branch", "preview", "-proposal", p.ID)
	formal := f.runCmd(p.ID, a.ID, "formal")
	formalPID := stopPoint(t, formal, "run-lock")
	other := stopPoint(t, two, "http-marker-ready")
	require(t, syscall.Kill(formalPID, syscall.SIGCONT))
	require(t, syscall.Kill(pid, syscall.SIGCONT))
	require(t, syscall.Kill(other, syscall.SIGCONT))
	require(t, two.Wait())
	require(t, formal.Wait())
	gone(t, formalPID)
	gone(t, pid)
	gone(t, other)
	three := f.command("branch", "preview", "-proposal", p.ID)
	done := stopPoint(t, three, "http-marker-renamed")
	killCore(t, three)
	require(t, syscall.Kill(done, syscall.SIGCONT))
	gone(t, done)
	require(t, f.command("job", "recover").Run())
	versions, e := f.PreviewVersions(p.ID)
	require(t, e)
	if fmt.Sprint(versions) != "[1 2 3 4]" {
		t.Fatal(versions)
	}
	for _, v := range versions {
		view, e := f.ReadPreview(p.ID, v)
		require(t, e)
		if !view.InScope || view.Status != "succeeded" {
			t.Fatal(view.Status)
		}
		var owner struct {
			Request string `json:"request_id"`
		}
		require(t, json.Unmarshal(data(t, filepath.Join(f.work, "proposals", p.ID, "http-previews", strconv.Itoa(v), "owner.json")), &owner))
		j := f.terminal(t, owner.Request)
		stages := data(t, filepath.Join(f.work, "jobs", j.ID, "stages.jsonl"))
		if j.Version != v || !j.Receipt.Complete || bytes.Count(stages, []byte(`"role":"preview"`)) != 1 {
			t.Fatal(j)
		}
	}
	if f.terminal(t, "formal").Outcome != "succeeded" {
		t.Fatal("formal")
	}
}
