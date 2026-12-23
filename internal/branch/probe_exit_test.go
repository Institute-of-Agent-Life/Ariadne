package branch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
)

// The probe leaves an exited child in its process group. The child's parent
// has moved to another group and reaps it only after the given delay. Until
// then macOS answers EPERM for the group, which says nothing about the probe.
const lingering = `
import os, sys, time
ready, done = os.pipe()
if os.fork() == 0:
    hold, exited = os.pipe()
    child = os.fork()
    if child == 0:
        os._exit(0)
    os.close(exited)
    os.read(hold, 1)
    time.sleep(0.05)
    os.setpgid(0, 0)
    os.write(done, b"x")
    time.sleep(%s)
    os.waitpid(child, 0)
    os._exit(0)
os.read(ready, 1)
print("same")
`

func lingeringProbe(delay string) baseline.ProbeRecord {
	return baseline.ProbeRecord{StageRecord: baseline.StageRecord{
		Program: "/usr/bin/python3",
		Argv:    []string{"python3", "-c", fmt.Sprintf(lingering, delay)},
	}}
}

func TestProbeWithUnreapedChild(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, delay, stdout string
		want                error
		wait                time.Duration
	}{
		{"reaped", "0.5", "same\n", nil, 400 * time.Millisecond},
		{"changed-output", "0.5", "other\n", ErrConflict, 400 * time.Millisecond},
		{"never-reaped", "4.5", "same\n", ErrStale, 3 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			err := checkProbe(context.Background(), lingeringProbe(tc.delay), os.Environ(), []byte(tc.stdout), nil, (*exec.Cmd).Start)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if spent := time.Since(start); spent < tc.wait {
				t.Fatalf("returned after %v, before the group was gone", spent)
			}
		})
	}
}
