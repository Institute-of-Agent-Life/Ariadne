package baseline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// Cmd.Dir is a pathname. Check the entry it will use against the open
// work root, including the selected subdirectory when one is requested.
func (s *session) workDir(subdir string) (string, error) {
	paths := []string{"."}
	if subdir != "." {
		paths = append(paths, subdir)
	}
	for _, rel := range paths {
		dir := filepath.Join(s.work.Name(), rel)
		expected, err := s.work.Lstat(rel)
		if err != nil {
			return "", err
		}
		actual, err := os.Lstat(dir)
		if err != nil {
			return "", err
		}
		if !actual.IsDir() || !os.SameFile(actual, expected) {
			return "", fmt.Errorf("%s: work directory replaced", dir)
		}
	}
	return filepath.Join(s.work.Name(), subdir), nil
}

func (s *session) probe(p Probe) error {
	prefix := "logs/probe." + p.Name
	rec := ProbeRecord{Name: p.Name, Stdout: prefix + ".stdout"}
	stdout, err := s.archive.create(rec.Stdout)
	if err != nil {
		return err
	}
	stderr, err := s.archive.create(prefix + ".stderr")
	if err != nil {
		stdout.Close()
		return err
	}
	stages := []StageRecord{{Argv: p.Argv, Program: s.programs[p.Argv[0]], Stderr: prefix + ".stderr"}}
	dir, err := s.workDir(".")
	if err != nil {
		return errors.Join(err, stdout.Close(), stderr.Close())
	}
	// Probe exit failures and timeouts are facts, not step failures.
	control := s.control
	if control != nil {
		probe := *control
		probe.role = "probe"
		control = &probe
	}
	rec.TimedOut, _ = pipeline(dir, p.TimeoutSeconds, stages, stdout, []*os.File{stderr}, control)
	rec.StageRecord = stages[0]
	s.rec.EnvProbes = append(s.rec.EnvProbes, rec)
	return errors.Join(s.finishLog(stdout, rec.Stdout), s.finishLog(stderr, rec.Stderr))
}

func (s *session) finishLog(f *os.File, p string) error {
	st, err := syncedStat(f)
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	_, fp, err := transfer(s.archive.Root, p, nil, "")
	if err != nil {
		return err
	}
	if !os.SameFile(st, fp.info) {
		return fmt.Errorf("%s: log replaced", p)
	}
	s.evidence[p] = fp.hash
	return nil
}

func (s *session) step(step Step) bool {
	start := time.Now()
	rec := StepRecord{Name: step.Name, Role: step.Role, Workdir: step.Workdir, Stages: []StageRecord{},
		Before: []Change{}, After: []Change{}, Outputs: []Output{}, UndeclaredFiles: []string{}}
	if n := len(s.rec.Steps); n > 0 {
		rec.Previous = s.rec.Steps[n-1].Name
	}
	err := s.runStep(step, &rec)
	rec.DurationMS = time.Since(start).Milliseconds()
	if err != nil {
		rec.Error = err.Error()
		s.rec.Status = "failed"
	}
	if rec.TimedOut {
		s.rec.Status = "timed_out"
	}
	s.rec.Steps = append(s.rec.Steps, rec)
	return err == nil && !rec.TimedOut
}

func (s *session) runStep(step Step, rec *StepRecord) error {
	if step.Role == "original" && s.beforeOriginal != nil {
		s.beforeOriginal(s.work.Root)
	}
	rec.Before = s.recheck()
	if step.Role == "original" {
		rec.UndeclaredFiles = s.undeclared(nil)
	}
	if len(rec.Before)+len(rec.UndeclaredFiles) > 0 {
		return errors.New("work files changed before step")
	}
	for _, p := range step.products() {
		if err := parents(s.work.Root, p, true); err != nil {
			return err
		}
		if _, err := s.work.Lstat(p); err == nil {
			return fmt.Errorf("%s already exists", p)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	var stdout *os.File
	if step.Stdout != nil {
		var err error
		stdout, err = s.work.create(*step.Stdout)
		if err != nil {
			return err
		}
	}
	logs := make([]*os.File, 0, len(step.Pipeline))
	stages := make([]StageRecord, len(step.Pipeline))
	for i, argv := range step.Pipeline {
		name := fmt.Sprintf("logs/step.%s.%d.stderr", step.Name, i)
		log, err := s.archive.create(name)
		if err != nil {
			if stdout != nil {
				stdout.Close()
			}
			for _, f := range logs {
				f.Close()
			}
			return err
		}
		logs = append(logs, log)
		stages[i] = StageRecord{Argv: argv, Program: s.programs[argv[0]], Stderr: name}
	}
	dir, err := s.workDir(step.Workdir)
	if err == nil {
		rec.Stages = stages
		rec.TimedOut, err = pipeline(dir, step.TimeoutSeconds, stages, stdout, logs, s.control)
	}
	if stdout != nil {
		err = errors.Join(err, stdout.Sync(), stdout.Close())
	}
	for i, log := range logs {
		err = errors.Join(err, s.finishLog(log, stages[i].Stderr))
	}
	if len(rec.Stages) == 0 {
		return err
	}
	rec.After = s.recheck()
	if step.Role == "original" {
		rec.UndeclaredFiles = s.undeclared(step.products())
	}
	if len(rec.After)+len(rec.UndeclaredFiles) > 0 {
		err = errors.Join(err, errors.New("work files changed after step"))
	}
	return errors.Join(err, s.collect(step, rec))
}

// Control joins supervised stages to a session-local holder. Ordinary P01
// invocations retain the original process group and timeout semantics.
type Control struct {
	role   string
	PGID   int
	JobID  string
	Start  func(context.Context, *exec.Cmd) error
	Record func(int, string) error
	Stop   func()
}

// Start every stage before reaping the group leader. The parent closes both
// ends of each pipe so EOF and SIGPIPE reflect only the child processes.
func pipeline(dir string, seconds int, stages []StageRecord, stdout *os.File, logs []*os.File, controls ...*Control) (bool, error) {
	var control *Control
	if len(controls) > 0 {
		control = controls[0]
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(seconds)*time.Second)
	defer cancel()
	commands := make([]*exec.Cmd, len(stages))
	starts := make([]time.Time, len(stages))
	var pipes []*os.File
	closePipes := func() {
		for _, p := range pipes {
			p.Close()
		}
	}
	for i, st := range stages {
		cmd := exec.CommandContext(ctx, st.Program, st.Argv[1:]...)
		cmd.Args[0] = st.Argv[0]
		cmd.Dir = dir
		cmd.Stderr = logs[i]
		if i > 0 {
			rd, wr, err := os.Pipe()
			if err != nil {
				closePipes()
				return false, err
			}
			pipes = append(pipes, rd, wr)
			commands[i-1].Stdout = wr
			cmd.Stdin = rd
		}
		commands[i] = cmd
	}
	if stdout != nil {
		commands[len(commands)-1].Stdout = stdout
	}
	group, started := 0, 0
	if control != nil {
		group = control.PGID
	}
	var failure error
	for i, cmd := range commands {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: group}
		if control != nil {
			cmd.Env = append(os.Environ(), "ARIADNE_JOB_ID="+control.JobID)
		}
		cmd.Cancel = func() error {
			if control != nil {
				control.Stop()
				return nil
			}
			// The first command starts its own group. Later stages join it.
			id := cmd.SysProcAttr.Pgid
			if id == 0 {
				id = cmd.Process.Pid
			}
			return syscall.Kill(-id, syscall.SIGKILL)
		}
		starts[i] = time.Now()
		var err error
		if control != nil && control.Start != nil {
			err = control.Start(ctx, cmd)
		} else {
			err = cmd.Start()
		}
		if err != nil {
			stages[i].Error = err.Error()
			failure = err
			if control != nil {
				control.Stop()
			} else if group != 0 {
				syscall.Kill(-group, syscall.SIGKILL)
			}
			break
		}
		if group == 0 {
			group = cmd.Process.Pid
		}
		started++
		if control != nil {
			stages[i].PID = cmd.Process.Pid
			stages[i].PGID = group
			stages[i].StartedAt = starts[i].UTC().Format(time.RFC3339Nano)
			role := control.role
			if role == "" {
				role = "stage"
			}
			if e := control.Record(cmd.Process.Pid, role); e != nil {
				control.Stop()
				failure = e
				break
			}
		}
	}
	closePipes()
	var wg sync.WaitGroup
	for i, cmd := range commands[:started] {
		wg.Go(func() {
			err := cmd.Wait()
			st := &stages[i]
			st.DurationMS = time.Since(starts[i]).Milliseconds()
			if cmd.ProcessState != nil {
				code := cmd.ProcessState.ExitCode()
				st.ExitCode = &code
			}
			if err != nil {
				st.Error = err.Error()
			}
		})
	}
	wg.Wait()
	for i, st := range stages[:started] {
		if st.Error != "" {
			failure = errors.Join(failure, fmt.Errorf("stage %d: %s", i, st.Error))
		}
	}
	return ctx.Err() == context.DeadlineExceeded, failure
}
