package assist

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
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
	gate     *os.File
	began    time.Time     // as the kernel has it, which with the id names the process
	ended    time.Time     // set before exited is closed
	exited   chan struct{} // closed when the leader ended, before it is reaped
	abort    chan struct{} // closed when the core gives the assistant up
	reaped   bool
}

// The shell becomes the assistant when it reads a line. If the core dies or
// gives up before that, the pipe ends and the assistant never runs.
const gated = `read -r go <&3 || exit 1; exec 3<&-; exec "$@"`

func newProcess(argv []string, dir string, env []string, input string) *process {
	p := &process{cmd: exec.Command("/bin/sh", append([]string{"-c", gated, "sh"}, argv...)...), out: buffer{limit: maxOutput}, err: buffer{limit: maxOutput}, exited: make(chan struct{}), abort: make(chan struct{})}
	p.cmd.Dir, p.cmd.Env = dir, env
	p.cmd.Stdin = strings.NewReader(input)
	p.cmd.Stdout, p.cmd.Stderr = &p.out, &p.err
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// A descendant that left the group can keep the pipes open.
	p.cmd.WaitDelay = time.Second
	return p
}

// start leaves the process at its gate, with its identity known.
func (p *process) start() error {
	in, out, err := os.Pipe()
	if err != nil {
		return err
	}
	defer in.Close()
	p.gate, p.cmd.ExtraFiles = out, []*os.File{in}
	if err = p.cmd.Start(); err != nil {
		return errors.Join(err, out.Close())
	}
	if p.began, err = startOf(p.cmd.Process.Pid); err != nil {
		out.Close()
		p.cmd.Wait()
		return err
	}
	go func() { p.leaderExit(); p.ended = time.Now(); close(p.exited) }()
	return nil
}

// open lets the assistant run. A process that was stopped at the gate is gone,
// and its end is on record like any other.
func (p *process) open() { p.gate.WriteString("go\n") }

func (p *process) name() string {
	return fmt.Sprintf("local-%d-%d", p.cmd.Process.Pid, p.began.UnixNano())
}

// startOf asks the kernel when a process began, to the microsecond. Running
// another program does not change it.
func startOf(pid int) (time.Time, error) {
	mib := [4]int32{1, 14, 1, int32(pid)} // kern.proc.pid
	var info [1024]byte
	n := uintptr(len(info))
	_, _, errno := syscall.Syscall6(syscall.SYS___SYSCTL, uintptr(unsafe.Pointer(&mib[0])), 4, uintptr(unsafe.Pointer(&info[0])), uintptr(unsafe.Pointer(&n)), 0, 0)
	if errno != 0 {
		return time.Time{}, errno
	}
	if n < 12 {
		return time.Time{}, syscall.ESRCH
	}
	sec, micro := binary.NativeEndian.Uint64(info[:]), binary.NativeEndian.Uint32(info[8:])
	return time.Unix(int64(sec), int64(micro)*1000), nil
}

// abandoned finds what still runs of an assistant whose core died. Only a
// leader with the recorded id and start is proven to be ours. If the leader is
// gone but its group is not, that cannot be proven either way. Settling the job
// by hand does not end a process.
func abandoned(j *jobs.Job) (pid int, ours, unsure bool) {
	var began int64
	if n, _ := fmt.Sscanf(j.Accepted, "local-%d-%d", &pid, &began); j.Kind != "assist" || j.Exec != "unverified" && j.Resolution == nil || n != 2 || pid < 2 {
		return 0, false, false
	}
	at, err := startOf(pid)
	if err != nil {
		return pid, false, syscall.Kill(-pid, 0) == nil
	}
	group, err := syscall.Getpgid(pid)
	return pid, err == nil && group == pid && at.UnixNano() == began, false
}

// orphan ends such an assistant, because nobody holds it to its time or its
// cost any more. What is not proven to be ours is not touched.
func orphan(j *jobs.Job) error {
	pid, ours, unsure := abandoned(j)
	if unsure {
		return jobs.ErrUnverified
	}
	if !ours {
		return nil
	}
	// The kernel gives out the id of a group again only when the group is empty,
	// so the second signal needs no second proof.
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		if err := syscall.Kill(-pid, sig); err != nil {
			return ignore(err, syscall.ESRCH)
		}
		syscall.Kill(-pid, syscall.SIGCONT)
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if syscall.Kill(-pid, 0) != nil {
				return nil
			}
		}
	}
	return jobs.ErrUnverified
}

// Leftover says what an ended delegation left behind that Sweep could not
// clear, or "" if nothing did. It looks each time and keeps no record.
func Leftover(s *jobs.Store, j *jobs.Job) string {
	if j.Kind != "assist" || !j.Terminal() {
		return ""
	}
	if _, ours, unsure := abandoned(j); ours || unsure {
		return "上次核心留下的助手進程可能還在運行，請確認後手動結束"
	}
	if _, e := s.Root.Lstat(folder(j.ID) + "/" + credentialFile); !errors.Is(e, os.ErrNotExist) {
		return "副本裡可能還留有憑據，尚未清理完成"
	}
	return ""
}

// admit makes the last check, the record of the start and the opening of the
// gate one step under dispatch.lock. A withdrawal is either seen here or finds
// a process to stop, and without the record the assistant never ran.
func (x *work) admit(p *process) error {
	return x.Store.Locked(func() error {
		if err := x.permitted(); err != nil {
			return err
		}
		if err := x.Store.AcceptLocked(x.job.ID, p.name()); err != nil {
			return err
		}
		p.open()
		return nil
	})
}

// dismiss ends a process whose gate stays closed.
func (p *process) dismiss() {
	p.gate.Close()
	p.stop(time.Second)
	p.finish()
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
	// The first list goes by file, so it knows other names of a file too. It
	// leaves out folders that it cannot open and says so only in a warning.
	// The second goes by path and needs no access to the copy.
	list, _, err := handles("/", "+D", dir)
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return 0, 0, err // status 1 only means that some name had no user
	}
	all, self, err := handles(dir, "-u", strconv.Itoa(os.Getuid()))
	if err != nil {
		return 0, 0, err
	}
	// lsof itself works in the copy. Its own entry proves that the list covers
	// the copy, and shows how lsof writes the path.
	i := slices.IndexFunc(all, func(h handle) bool { return h.pid == self && h.fd == "cwd" && h.name != "" })
	if i < 0 {
		return 0, 0, jobs.ErrUnverified
	}
	own := all[i].name
	for _, h := range all {
		if h.pid != self && h.parent != self && (h.name == own || strings.HasPrefix(h.name, own+"/")) {
			list = append(list, h)
		}
	}
	writing, using := map[string]bool{}, map[string]bool{}
	for _, h := range list {
		using[h.pid] = true
		if h.fd == "cwd" || strings.ContainsAny(h.access, "wu") {
			writing[h.pid] = true
		}
	}
	return len(writing), len(using), nil
}

type handle struct{ pid, parent, fd, access, name string }

// handles runs lsof in a folder and returns its list and its process id.
func handles(dir string, args ...string) ([]handle, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/lsof", append([]string{"-w", "-n", "-P", "-F", "pRfan"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if cmd.Process == nil {
		return nil, "", err
	}
	var list []handle
	var h handle
	for line := range strings.Lines(string(out)) {
		line = strings.TrimRight(line, "\n")
		if line == "" {
			continue
		}
		value := line[1:]
		switch line[0] {
		case 'p':
			h = handle{pid: value}
		case 'R':
			h.parent = value
		case 'f':
			list = append(list, handle{pid: h.pid, parent: h.parent, fd: value})
		case 'a':
			if len(list) > 0 {
				list[len(list)-1].access = value
			}
		case 'n':
			if len(list) > 0 {
				list[len(list)-1].name = value
			}
		}
	}
	return list, strconv.Itoa(cmd.Process.Pid), err
}
