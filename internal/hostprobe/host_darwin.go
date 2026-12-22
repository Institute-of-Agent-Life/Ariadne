package hostprobe

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type host struct{}

func (host) Now() time.Time { return time.Now().Round(0) }

func (host) Mono() (time.Duration, error) { return continuous() }

func (host) BootSession() (string, error) {
	id, e := syscall.Sysctl("kern.bootsessionuuid")
	if e != nil || id == "" {
		return "", malformed("boot session")
	}
	return id, nil
}

func (host) SleepWake() (Sleep, error) {
	var out Sleep
	for name, t := range map[string]*time.Time{"kern.sleeptime": &out.Sleep, "kern.waketime": &out.Wake} {
		raw, e := syscall.Sysctl(name)
		if e != nil {
			return Sleep{}, malformed(name)
		}
		if *t, e = parseTimeval([]byte(raw)); e != nil {
			return Sleep{}, e
		}
	}
	if out.Sleep.IsZero() {
		return Sleep{}, nil
	}
	return out, nil
}

// Sample brackets the wall clock between two monotonic readings, so a pause or
// a sleep in between cannot pair values from different moments.
func (h host) Sample() (Sample, error) { return sample(h) }

func sample(h Probe) (Sample, error) {
	for range 5 {
		before, e := h.Mono()
		if e != nil {
			return Sample{}, e
		}
		s := Sample{Wall: h.Now()}
		if s.BootSession, e = h.BootSession(); e != nil {
			return Sample{}, e
		}
		if s.Sleep, e = h.SleepWake(); e != nil {
			return Sample{}, e
		}
		after, e := h.Mono()
		if e != nil {
			return Sample{}, e
		}
		if spread := after - before; spread >= 0 && spread <= 100*time.Millisecond {
			s.Mono = before + spread/2
			return s, nil
		}
	}
	return Sample{}, errors.New("hostprobe: clock could not be sampled at one moment")
}

func (host) Network() (bool, error) {
	out, e := run(5*time.Second, "/usr/sbin/scutil", "--nwi")
	if e != nil {
		return false, e
	}
	return parseNetwork(out)
}

func (host) IdleSeconds() (int64, error) {
	out, e := run(5*time.Second, "/usr/sbin/ioreg", "-c", "IOHIDSystem")
	if e != nil {
		return 0, e
	}
	return parseIdle(out)
}

func (host) VolumeUUID(path string) (string, error) {
	var fs syscall.Statfs_t
	if e := syscall.Statfs(path, &fs); e != nil {
		return "", fmt.Errorf("hostprobe: statfs: %w", e)
	}
	var mount strings.Builder
	for _, c := range fs.Mntonname {
		if c == 0 {
			break
		}
		mount.WriteByte(byte(c))
	}
	out, e := run(5*time.Second, "/usr/sbin/diskutil", "info", "-plist", mount.String())
	if e != nil {
		return "", e
	}
	return parseVolume(out)
}

// run reports only the command name and how it failed.
func run(limit time.Duration, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = []string{"LC_ALL=C"}
	cmd.WaitDelay = time.Second
	out, e := cmd.Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("hostprobe: %s: timed out", filepath.Base(program))
	}
	if e != nil {
		var exit *exec.ExitError
		if errors.As(e, &exit) {
			return "", fmt.Errorf("hostprobe: %s: %s", filepath.Base(program), exit.ProcessState)
		}
		return "", fmt.Errorf("hostprobe: %s: could not run", filepath.Base(program))
	}
	return string(out), nil
}
