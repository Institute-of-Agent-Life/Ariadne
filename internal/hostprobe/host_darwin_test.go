package hostprobe

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/hostprobe/machtest"
)

func TestSampleBracket(t *testing.T) {
	const ms = time.Millisecond
	// The first two pairs were interrupted, by a pause and by a clock that ran
	// backwards. The third belongs together.
	s := &steps{mono: []time.Duration{0, time.Second, 5 * ms, 0, 2000 * ms, 2100 * ms}}
	if v, e := sample(s); e != nil || v.Mono != 2050*ms || v.Wall.Unix() != 5 || v.BootSession != "a" {
		t.Fatal(v, e)
	}
	s = &steps{mono: []time.Duration{0, 101 * ms, 0, 101 * ms, 0, 101 * ms, 0, 101 * ms, 0, 101 * ms}}
	if v, e := sample(s); e == nil {
		t.Fatal("accepted values from different moments", v)
	}
	for _, name := range []string{"mono", "boot", "sleep"} {
		if _, e := sample(&steps{mono: []time.Duration{0}, failed: name}); !errors.Is(e, errStep) {
			t.Error(name, e)
		}
	}
}

func TestMain(m *testing.M) {
	if os.Getenv("HOSTPROBE_HELPER") != "" {
		v, e := Default().Mono()
		if e != nil {
			panic(e)
		}
		os.Stdout.WriteString(strconv.FormatInt(int64(v), 10))
		return
	}
	os.Exit(m.Run())
}

func TestMonoAcrossProcesses(t *testing.T) {
	for range 5 {
		before, e := Default().Mono()
		if e != nil {
			t.Fatal(e)
		}
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "HOSTPROBE_HELPER=1")
		out, e := cmd.Output()
		if e != nil {
			t.Fatal(e)
		}
		child, e := strconv.ParseInt(string(out), 10, 64)
		if e != nil {
			t.Fatal(e)
		}
		after, e := Default().Mono()
		if e != nil || time.Duration(child) < before || time.Duration(child) > after {
			t.Fatal("not one clock:", before, time.Duration(child), after, e)
		}
	}
}

// between reports whether read stays inside two readings of reference.
func between(read, reference func() time.Duration) bool {
	for range 100 {
		before := reference()
		v := read()
		if after := reference(); v < before || v > after {
			return false
		}
	}
	return true
}

// The two reference clocks differ by the time this computer has slept since it
// started, so they can only be told apart after some sleep.
func TestMonoIncludesSleep(t *testing.T) {
	slept := machtest.Continuous() - machtest.Absolute()
	if slept < 10*time.Second {
		t.Skipf("this boot has slept %v; at least 10s are needed to tell the clocks apart", slept)
	}
	mono := func() time.Duration {
		v, e := Default().Mono()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	if !between(mono, machtest.Continuous) {
		t.Error("Mono is not the clock that includes sleep")
	}
	if between(machtest.Absolute, machtest.Continuous) {
		t.Error("the check cannot tell a clock that stops during sleep")
	}
}

// Real values are private to this computer, so failures do not print them.
func TestThisComputer(t *testing.T) {
	p := Default()
	if d := time.Since(p.Now()); d < 0 || d > time.Minute {
		t.Error("wall clock")
	}
	if id, e := p.BootSession(); e != nil || len(id) != 36 {
		t.Error("boot session", e)
	}
	if v, e := p.SleepWake(); e != nil || v.Sleep.IsZero() && !v.Wake.IsZero() {
		t.Error("sleep", e)
	}
	if v, e := p.Sample(); e != nil || v.Wall.IsZero() || v.Mono <= 0 || v.BootSession == "" {
		t.Error("sample", e)
	}
	for name, read := range map[string]func() error{
		"network": func() error { _, e := p.Network(); return e },
		"idle": func() error {
			n, e := p.IdleSeconds()
			if e == nil && n < 0 {
				t.Error("negative idle time")
			}
			return e
		},
		"volume": func() error {
			id, e := p.VolumeUUID(os.TempDir())
			if e == nil && id == "" {
				t.Error("empty volume identity")
			}
			return e
		},
	} {
		t.Run(name, func(t *testing.T) {
			if e := read(); e != nil {
				t.Skip("not available on this computer: ", e)
			}
		})
	}
	if _, e := p.VolumeUUID(filepath.Join(t.TempDir(), "missing")); e == nil {
		t.Error("volume of a missing path")
	}
}

func TestCommandErrors(t *testing.T) {
	const secret = "192.0.2.7"
	begin := time.Now()
	for name, e := range map[string]error{
		"timed out":     second(run(50*time.Millisecond, "/bin/sleep", "20")),
		"exit status 3": second(run(time.Second, "/bin/sh", "-c", "echo "+secret+"; echo "+secret+" >&2; exit 3")),
		"could not run": second(run(time.Second, "/missing/"+secret+"/tool")),
	} {
		if e == nil || !strings.Contains(e.Error(), name) || strings.Contains(e.Error(), secret) {
			t.Error(name, e)
		}
	}
	if time.Since(begin) > 10*time.Second {
		t.Error("the limit did not stop the command")
	}
	if out, e := run(time.Second, "/usr/bin/env"); e != nil || out != "LC_ALL=C\n" {
		t.Error("environment is not fixed")
	}
}

func second(_ string, e error) error { return e }

// A build without the tag has no way to replace the clock.
func TestBuilds(t *testing.T) {
	dir := t.TempDir()
	here, e := os.Getwd()
	if e != nil {
		t.Fatal(e)
	}
	build := func(out, body, tag string) (string, error) {
		t.Helper()
		src, overlay := filepath.Join(dir, "main.go"), filepath.Join(dir, "overlay.json")
		text := `package main
import "os"
import "github.com/Institute-of-Agent-Life/Ariadne/internal/hostprobe"
func main() { ` + body + `
	id, e := hostprobe.Default().BootSession()
	if e != nil { panic(e) }
	os.Stdout.WriteString(id) }`
		if e := errors.Join(os.WriteFile(src, []byte(text), 0600),
			os.WriteFile(overlay, []byte(`{"Replace":{`+strconv.Quote(filepath.Join(here, "buildtest", "main.go"))+`:`+strconv.Quote(src)+`}}`), 0600)); e != nil {
			t.Fatal(e)
		}
		msg, e := exec.Command("go", "build", "-overlay", overlay, "-tags", tag, "-o", filepath.Join(dir, out), "./buildtest").CombinedOutput()
		return string(msg), e
	}
	const use = `if e := hostprobe.UseScript(os.Args[1]); e != nil { panic(e) }`
	if msg, e := build("refused", use, ""); e == nil || !strings.Contains(msg, "undefined: hostprobe.UseScript") {
		t.Fatal("an ordinary build offers UseScript", msg, e)
	}
	for out, args := range map[string][2]string{"ordinary": {"", ""}, "simulated": {use, "nightsim"}} {
		if msg, e := build(out, args[0], args[1]); e != nil {
			t.Fatal(msg, e)
		}
	}
	script := filepath.Join(dir, "script.json")
	if e := os.WriteFile(script, []byte(`{"samples":[{"boot_session":"scripted"}]}`), 0600); e != nil {
		t.Fatal(e)
	}
	id, e := Default().BootSession()
	if e != nil {
		t.Fatal(e)
	}
	for out, want := range map[string]string{"ordinary": id, "simulated": "scripted"} {
		cmd := exec.Command(filepath.Join(dir, out), script)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "ARIADNE_PROBE="+script, "ARIADNE_NIGHTSIM="+script, "NIGHTSIM=1")
		if got, e := cmd.Output(); e != nil || string(got) != want {
			t.Error(out, "used another clock", e)
		}
		raw, e := os.ReadFile(filepath.Join(dir, out))
		if e != nil {
			t.Fatal(e)
		}
		if bytes.Contains(raw, []byte("script position out of range")) != (out == "simulated") {
			t.Error(out, "script code in the binary")
		}
	}
}
