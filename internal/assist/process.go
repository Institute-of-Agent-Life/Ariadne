package assist

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const maxOutput = 1 << 20

// buffer keeps the first part of a stream and drops the rest without blocking.
type buffer struct {
	data      []byte
	limit     int
	truncated bool
}

func (b *buffer) Write(p []byte) (int, error) {
	n := min(len(p), b.limit-len(b.data))
	b.data = append(b.data, p[:n]...)
	b.truncated = b.truncated || n < len(p)
	return len(p), nil
}

// text drops the last line of a cut stream, which may hold half a value.
func (b *buffer) text() []byte {
	if !b.truncated {
		return b.data
	}
	return b.data[:bytes.LastIndexByte(b.data, '\n')+1]
}

// process is one assistant in its own process group.
type process struct {
	cmd      *exec.Cmd
	out, err buffer
	began    time.Time
	ended    time.Time     // set before exited is closed
	exited   chan struct{} // closed when the leader ended, before it is reaped
	abort    chan struct{} // closed when the core gives the assistant up
	reaped   bool
}

func newProcess(argv []string, dir string, env []string, input string) *process {
	p := &process{cmd: exec.Command(argv[0], argv[1:]...), out: buffer{limit: maxOutput}, err: buffer{limit: maxOutput}, exited: make(chan struct{}), abort: make(chan struct{})}
	p.cmd.Dir, p.cmd.Env = dir, env
	p.cmd.Stdin = strings.NewReader(input)
	p.cmd.Stdout, p.cmd.Stderr = &p.out, &p.err
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// A descendant that left the group can keep the pipes open.
	p.cmd.WaitDelay = time.Second
	return p
}

func (p *process) name() string {
	return fmt.Sprintf("local-%d-%d", p.cmd.Process.Pid, p.began.UnixNano())
}

// launch makes the last check and the fork one step under dispatch.lock. A
// withdrawal is either seen here or finds a process to stop.
func (x *work) launch(p *process) error {
	return x.Store.Locked(func() error {
		if err := x.permitted(); err != nil {
			return err
		}
		if err := p.cmd.Start(); err != nil {
			return errors.Join(ErrSandbox, err)
		}
		p.began = time.Now()
		go func() { p.leaderExit(); p.ended = time.Now(); close(p.exited) }()
		return nil
	})
}

// leaderExit waits without reaping. The process id, and with it the group id,
// cannot be reused until finish collects the status. Darwin also answers for a
// suspended process here, so the code in the third field decides.
func (p *process) leaderExit() {
	const pPID, wExited, wNoWait, stopped = 1, 4, 0x20, 5
	for {
		var info [32]int32
		_, _, errno := syscall.Syscall6(syscall.SYS_WAITID, pPID, uintptr(p.cmd.Process.Pid), uintptr(unsafe.Pointer(&info[0])), wExited|wNoWait, 0, 0)
		if errno != syscall.EINTR && (errno != 0 || info[2] < stopped) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (p *process) signal(sig syscall.Signal) error { return syscall.Kill(-p.cmd.Process.Pid, sig) }

// empty reports a group without running members. An unreaped leader makes the
// kernel answer EPERM instead of ESRCH.
func (p *process) empty() bool { return p.signal(0) != nil }

func (p *process) emptyWithin(d time.Duration) bool {
	for end := time.Now().Add(d); !p.empty(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

func (p *process) stop(grace time.Duration) {
	if p.reaped || p.empty() {
		return
	}
	p.signal(syscall.SIGTERM)
	p.signal(syscall.SIGCONT)
	if !p.emptyWithin(grace) {
		p.signal(syscall.SIGKILL)
		p.emptyWithin(3 * time.Second)
	}
}

// finish reaps the leader. It reports whether the whole group is gone.
func (p *process) finish() bool {
	if !p.reaped {
		select {
		case <-p.exited:
		case <-time.After(3 * time.Second):
			return false
		}
		p.cmd.Wait()
		p.reaped = true
	}
	for end := time.Now().Add(3 * time.Second); !p.gone(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

func (p *process) gone() bool { return p.reaped && errors.Is(p.signal(0), syscall.ESRCH) }

func (x *work) limit() time.Duration {
	if x.Channel.Limit > 0 {
		return min(x.Channel.Limit, x.wall)
	}
	return x.wall
}

// watch waits for the assistant, its time limit or a stop request.
func (x *work) watch(p *process) Exit {
	state := "exited"
	deadline := p.began.Add(x.limit())
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for state == "exited" {
		select {
		case <-p.exited:
		case <-timer.C:
			state = "timeout"
		case <-p.abort:
			state = "stopped"
		case <-tick.C:
			if j, err := x.Store.Get(x.job.ID); err == nil && j.StopRequested {
				state = "stopped"
			}
			continue
		}
		break
	}
	if state != "stopped" {
		// Several of these can be ready at once. The end itself decides.
		select {
		case <-p.exited:
			if state = "exited"; p.ended.After(deadline) {
				state = "timeout"
			}
		default:
		}
	}
	p.stop(x.grace())
	if !p.finish() {
		return Exit{State: "unverified"}
	}
	out := Exit{State: state, Code: p.cmd.ProcessState.ExitCode()}
	if ws, ok := p.cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		out.Signal = ws.Signal().String()
		if state == "exited" {
			out.State = "killed"
		}
	}
	return out
}

// holders counts the processes that work in the copy or can still write to it,
// and all that have anything of it open.
func holders(dir string) (writers, users int, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-w", "-n", "-P", "-F", "pfa", "+D", dir).Output()
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return 0, 0, err // status 1 only means that some name had no user
	}
	writing, using := map[string]bool{}, map[string]bool{}
	var pid, fd string
	for line := range strings.Lines(string(out)) {
		line = strings.TrimRight(line, "\n")
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			pid = line[1:]
		case 'f':
			fd = line[1:]
			using[pid] = true
			if fd == "cwd" {
				writing[pid] = true
			}
		case 'a':
			if strings.ContainsAny(line[1:], "wu") {
				writing[pid] = true
			}
		}
	}
	return len(writing), len(using), nil
}
