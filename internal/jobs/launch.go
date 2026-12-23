package jobs

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Tests of callers in other packages also exercise the installed command
// protocol. Build once beside the test executable, never on the data volume.
var supervisorBinary = sync.OnceValues(func() (string, error) {
	exe, e := os.Executable()
	if e != nil || !strings.HasSuffix(exe, ".test") {
		return exe, e
	}
	dir, e := os.MkdirTemp(filepath.Dir(exe), "supervisor-")
	if e != nil {
		return "", e
	}
	bin := filepath.Join(dir, "ariadne")
	c := exec.Command("go", "build", "-o", bin, "../../cmd/ariadne")
	c.Env = append(os.Environ(), "GOTMPDIR="+dir)
	if b, e := c.CombinedOutput(); e != nil {
		return "", fmt.Errorf("%w: %s", e, b)
	}
	return bin, nil
})

// Failed begins the line in which a supervisor says why it gives up.
const Failed = "failed: "

// Deliver starts with dispatch.lock held. A short lived delivery lock
// bridges fork/exec until the child owns run.lock. Neither is inherited.
func (s *Store) Deliver(j *Job, nonce string, unlock func()) error {
	if nonce == "" {
		unlock()
		return nil
	}
	l, e := s.lock(j.dir()+"delivery.lock", false)
	if e != nil {
		return e
	}
	defer l.Close()
	unlock()
	exe, e := supervisorBinary()
	if e != nil {
		return e
	}
	c := exec.Command(exe, "supervise", "-workspace", s.Root.Name(), "-job", j.ID)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	c.Stderr = os.Stderr
	in, e := c.StdinPipe()
	if e != nil {
		return e
	}
	defer in.Close()
	out, e := c.StdoutPipe()
	if e != nil {
		return e
	}
	defer out.Close()
	if e = c.Start(); e != nil {
		return e
	}
	// Nonce is private to the delivery pipe. Test hooks, when installed,
	// synchronize durable boundaries with the originating dispatcher.
	_, e = fmt.Fprintln(in, nonce, s.Fault != nil)
	scan, reason := bufio.NewScanner(out), ""
	for e == nil && scan.Scan() {
		if scan.Text() == "ready" {
			l.Close()
			continue
		}
		if why, ok := strings.CutPrefix(scan.Text(), Failed); ok {
			reason = why
			continue
		}
		if s.Fault == nil {
			continue
		}
		if e = s.Fault(scan.Text()); e == nil {
			_, e = fmt.Fprintln(in, "ok")
		}
	}
	if e != nil {
		in.Close()
	}
	err := c.Wait()
	if e != nil {
		return e
	}
	if err != nil {
		return fmt.Errorf("supervisor: %w: %s", err, reason)
	}
	return scan.Err()
}
func (s *Store) Wait(id string) (*Job, error) {
	for {
		j, e := s.Get(id)
		if e != nil || j.Terminal() || j.Exec == "registered" && j.Waiting != "" {
			return j, e
		}
		l, e := s.lock(j.dir()+"run.lock", true)
		if e == nil {
			l.Close()
			if e = s.Locked(func() error { return s.RecoverLocked() }); e != nil {
				return nil, e
			}
		} else if !errors.Is(e, syscall.EWOULDBLOCK) {
			return nil, e
		}
		time.Sleep(50 * time.Millisecond)
	}
}
