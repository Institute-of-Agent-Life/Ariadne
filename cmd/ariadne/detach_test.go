package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
)

type detached struct {
	bin, runs, work string
}

func (d detached) command(args ...string) *exec.Cmd {
	return exec.Command(d.bin, append([]string{"serve", "-runs", d.runs, "-workspace", d.work}, args...)...)
}

func (d detached) attach(t *testing.T) (a apiClient) {
	t.Helper()
	out, e := d.command("-detach").Output()
	require(t, e)
	require(t, json.Unmarshal(out, &a))
	return a
}

func (d detached) record(t *testing.T) (c serve.Core) {
	t.Helper()
	data, e := os.ReadFile(filepath.Join(d.work, "core.json"))
	require(t, e)
	require(t, json.Unmarshal(data, &c))
	return c
}

func ended(t *testing.T, a apiClient) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, e := a.call("core", nil, nil); e != nil {
			return
		}
		if time.Now().After(end) {
			t.Fatal("the core is still there")
		}
	}
}

func TestDetach(t *testing.T) {
	d := detached{executable(t), t.TempDir(), t.TempDir()}
	// Windows that open together get the same core.
	var first [4]apiClient
	var group sync.WaitGroup
	for i := range first {
		group.Go(func() {
			var stderr bytes.Buffer
			c := d.command("-detach")
			c.Stderr = &stderr
			out, e := c.Output()
			if e != nil || json.Unmarshal(out, &first[i]) != nil {
				t.Error(string(out), e, stderr.String())
			}
		})
	}
	group.Wait()
	core := d.record(t)
	alive := core.PID
	t.Cleanup(func() {
		if alive != 0 {
			syscall.Kill(alive, syscall.SIGKILL)
		}
	})
	for _, a := range first {
		if a != first[0] || a.URL != core.URL {
			t.Fatal(first, core)
		}
	}
	// The windows are gone. The core runs in its own session.
	if sid, e := syscall.Getpgid(core.PID); e != nil || sid != core.PID {
		t.Fatal(sid, e)
	}
	var live serve.Core
	if code, e := first[0].call("core", nil, &live); e != nil || code != 200 || live != core {
		t.Fatal(code, e, live)
	}
	data, e := os.ReadFile(filepath.Join(d.work, "core.json"))
	require(t, e)
	if bytes.Contains(data, []byte(first[0].Token)) {
		t.Fatal("the record holds the token")
	}
	for _, name := range []string{"core.json", "core.token"} {
		if info, e := os.Stat(filepath.Join(d.work, name)); e != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatal(name, info, e)
		}
	}
	other := detached{d.bin, t.TempDir(), d.work}
	var stderr bytes.Buffer
	c := other.command("-detach")
	c.Stderr = &stderr
	if out, e := c.Output(); e == nil || len(out) != 0 || !strings.Contains(stderr.String(), "另一個運行目錄") {
		t.Fatal(string(out), stderr.String())
	}
	stderr.Reset()
	c = d.command()
	c.Stderr = &stderr
	in, e := c.StdinPipe()
	require(t, e)
	defer in.Close()
	if out, e := c.Output(); e == nil || len(out) != 0 || !strings.Contains(stderr.String(), "已有運行中的核心") {
		t.Fatal(string(out), stderr.String())
	}
	// A core that died leaves its record. It is neither used nor in the way.
	require(t, syscall.Kill(core.PID, syscall.SIGKILL))
	ended(t, first[0])
	second := d.attach(t)
	next := d.record(t)
	alive = next.PID
	if second == first[0] || next.PID == core.PID {
		t.Fatal(second, next)
	}
	// One that ends in order leaves nothing.
	require(t, syscall.Kill(next.PID, syscall.SIGTERM))
	ended(t, second)
	alive = 0
	for _, name := range []string{"core.json", "core.token"} {
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if _, e := os.Stat(filepath.Join(d.work, name)); os.IsNotExist(e) {
				break
			}
			if time.Now().After(end) {
				t.Fatal(name, "is still there")
			}
		}
	}
}
