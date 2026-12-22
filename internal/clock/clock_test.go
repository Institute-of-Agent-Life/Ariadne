package clock

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/hostprobe"
)

var start = time.Date(2026, 12, 21, 22, 0, 0, 0, time.UTC)

const minute, hour = int64(60_000), int64(3_600_000)

// fake is a probe whose sample the test sets. taken runs once, after a sample
// was read and before the caller gets it.
type fake struct {
	hostprobe.Probe
	mu    sync.Mutex
	s     hostprobe.Sample
	err   error
	taken func()
}

func (f *fake) Sample() (hostprobe.Sample, error) {
	f.mu.Lock()
	s, e, hook := f.s, f.err, f.taken
	f.taken = nil
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	return s, e
}

// at moves to mono milliseconds after the start, with the wall clock off by jump.
func (f *fake) at(mono, jump int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.s.Mono = time.Duration(100_000+mono) * time.Millisecond
	f.s.Wall = start.Add(time.Duration(mono+jump) * time.Millisecond)
}

// slept is the total length of the sleeps that a Tick returned.
func slept(k Tick) (ms int64) {
	for _, n := range k.Sleeps {
		ms += n.MS
	}
	return ms
}

func after(ms int64) time.Time { return start.Add(time.Duration(ms) * time.Millisecond) }

func workspace(t *testing.T) *os.Root {
	t.Helper()
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

func open(t *testing.T) (*Clock, *fake) {
	t.Helper()
	f := &fake{s: hostprobe.Sample{BootSession: "a"}}
	f.at(0, 0)
	c := Open(workspace(t), f)
	want(t, c, after(0), true, false, 1)
	return c, f
}

func want(t *testing.T, c *Clock, at time.Time, trusted, lost bool, version int) Reading {
	t.Helper()
	r, e := c.Effective()
	if e != nil || !r.At.Equal(at) || r.Trusted != trusted || r.Lost != lost || r.State.Version != version || r.State.Trusted != trusted {
		t.Fatalf("reading %+v %v; want at %v trusted %v lost %v version %d", r, e, at, trusted, lost, version)
	}
	if lost != r.Expired(start.AddDate(1000, 0, 0)) {
		t.Fatalf("expired for a remote deadline with lost=%v", lost)
	}
	return r
}

func raw(t *testing.T, c *Clock) []byte {
	t.Helper()
	b, e := c.root.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	return b
}

// files lists the workspace with contents and change times, without the
// attribute files that external volumes add.
func files(t *testing.T, root *os.Root) map[string]string {
	t.Helper()
	out := map[string]string{}
	e := filepath.WalkDir(root.Name(), func(path string, d os.DirEntry, e error) error {
		if e != nil || strings.HasPrefix(d.Name(), "._") {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		text := info.ModTime().String()
		if !d.IsDir() {
			b, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			text += string(b)
		}
		out[path] = text
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return out
}

func same(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestFirstState(t *testing.T) {
	c, _ := open(t)
	const text = `{"trusted":true,"anchor":{"wall":"2026-12-21T22:00:00Z","mono_ms":100000,"boot_session":"a"},"seen":{"at":{"wall":"2026-12-21T22:00:00Z","mono_ms":100000,"boot_session":"a"},"sleep":"0001-01-01T00:00:00Z","wake":"0001-01-01T00:00:00Z","pending":null,"delivered":null},"sleep_ms":0,"offset_ms":0,"version":1}`
	if got := string(raw(t, c)); got != text {
		t.Fatal(got)
	}
}

func TestThreshold(t *testing.T) {
	for _, drift := range []int64{30_000, -30_000, 30_001, -30_001} {
		t.Run(fmt.Sprint(drift), func(t *testing.T) {
			c, f := open(t)
			f.at(hour, drift)
			if drift == 30_000 || drift == -30_000 {
				if r := want(t, c, after(hour+drift), true, false, 1); r.DriftMS != drift {
					t.Fatal(r.DriftMS)
				}
				return
			}
			if r := want(t, c, after(hour), false, false, 2); r.DriftMS != drift {
				t.Fatal(r.DriftMS)
			}
		})
	}
}

func TestJumpStays(t *testing.T) {
	c, f := open(t)
	f.at(minute, 0)
	if k, e := c.Tick(); e != nil || k.Jumped {
		t.Fatal(k, e)
	}
	f.at(2*minute, hour)
	want(t, c, after(2*minute), false, false, 2)
	f.at(3*minute, 0)
	want(t, c, after(3*minute), false, false, 2)
	if k, e := c.Tick(); e != nil || k.Jumped || k.JumpMS != 0 || k.Reading.Trusted {
		t.Fatal(k, e)
	}
	f.at(4*minute, 0)
	want(t, c, after(4*minute), false, false, 2)
}

// Drift is measured since the anchor, so ticks forgive slow drift.
func TestTickAnchor(t *testing.T) {
	c, f := open(t)
	for i := int64(1); i <= 5; i++ {
		f.at(i*minute, i*20_000)
		k, e := c.Tick()
		if e != nil || k.Jumped || !k.Reading.Trusted || k.Reading.DriftMS != 20_000 || k.Reading.State.Version != 1 {
			t.Fatal(i, k, e)
		}
	}
	st, _, e := c.load()
	if e != nil || st.Anchor.MonoMS != 100_000+5*minute || !st.Anchor.Wall.Equal(after(5*minute+100_000)) {
		t.Fatal(st, e)
	}
}

func TestDerivedThenSecondJump(t *testing.T) {
	c, f := open(t)
	f.at(10*minute, hour)
	r := want(t, c, after(10*minute), false, false, 2)
	st, e := c.Confirm(r.State.Version, "derived", time.Time{})
	if e != nil || st.OffsetMS != -hour || st.Version != 3 || !st.Trusted {
		t.Fatal(st, e)
	}
	want(t, c, after(10*minute), true, false, 3)
	f.at(20*minute, hour)
	want(t, c, after(20*minute), true, false, 3)
	f.at(30*minute, -4*hour)
	want(t, c, after(30*minute), false, false, 4)
	if st, e = c.Confirm(4, "derived", time.Time{}); e != nil || st.OffsetMS != 4*hour {
		t.Fatal(st, e)
	}
	want(t, c, after(30*minute), true, false, 5)
}

func TestBoot(t *testing.T) {
	c, f := open(t)
	f.at(minute, hour)
	r := want(t, c, after(minute), false, false, 2)
	if _, e := c.Confirm(r.State.Version, "derived", time.Time{}); e != nil {
		t.Fatal(e)
	}
	// Trusted: a restart sets a new anchor and keeps the confirmed offset.
	f.at(2*minute, 5*hour)
	f.s.BootSession, f.s.Mono = "b", time.Second
	want(t, c, after(2*minute+4*hour), true, false, 3)
	if st, _, e := c.load(); e != nil || st.Anchor.BootSession != "b" || st.Anchor.MonoMS != 1000 || st.OffsetMS != -hour {
		t.Fatal(st, e)
	}
	// Untrusted: nothing can be derived after a restart.
	f.s.Mono, f.s.Wall = 2*time.Second, after(24*hour)
	if r, e := c.Effective(); e != nil || r.Trusted || r.Lost {
		t.Fatal(r, e)
	}
	f.s.BootSession, f.s.Mono = "c", time.Hour
	want(t, c, after(24*hour), false, true, 4)
	if k, e := c.Tick(); e != nil || !k.Reading.Lost || k.Jumped {
		t.Fatal(k, e)
	}
	if _, e := c.Confirm(4, "derived", time.Time{}); !errors.Is(e, ErrChoice) {
		t.Fatal(e)
	}
}

func TestMonotonicBackwards(t *testing.T) {
	c, f := open(t)
	f.at(-1, 0)
	want(t, c, after(-1), false, true, 2)
	f.at(hour, 0) // past the old value again, but the baseline stays lost
	want(t, c, after(hour), false, true, 2)
	if st, e := c.Confirm(2, "system", time.Time{}); e != nil || st.Version != 3 {
		t.Fatal(st, e)
	}
	want(t, c, after(hour), true, false, 3)
}

// fresh stands for a version that a recovered workspace starts from.
const fresh = -1

func named(version, want int) bool {
	return version == want || want == fresh && version > 1<<32 && version < maxVersion
}

func TestConfirm(t *testing.T) {
	damaged := []byte(`{"trusted":true,"version":7`)
	for _, c := range []struct {
		state, choice string
		version       int // passed to Confirm
		err           error
		offset        int64
		next          int
	}{
		{"trusted", "system", 1, nil, 0, 2},
		{"trusted", "derived", 1, nil, 0, 2},
		{"trusted", "manual", 1, nil, -30 * minute, 2},
		{"jump", "system", 2, nil, 0, 3},
		{"jump", "derived", 2, nil, -hour, 3},
		{"jump", "manual", 2, nil, -30 * minute, 3},
		{"jump", "system", 1, ErrStale, 0, 0},
		{"jump", "system", 3, ErrStale, 0, 0},
		{"jump", "system", 0, ErrStale, 0, 0},
		{"jump", "zero", 2, ErrChoice, 0, 0},
		{"jump", "remote", 2, ErrChoice, 0, 0},
		{"jump", "", 2, ErrChoice, 0, 0},
		{"lost", "system", 2, nil, 0, 3},
		{"lost", "derived", 2, ErrChoice, 0, 0},
		{"lost", "manual", 2, nil, -30 * minute, 3},
		{"damaged", "system", 0, nil, 0, fresh},
		{"damaged", "derived", 0, ErrChoice, 0, 0},
		{"damaged", "manual", 0, nil, -30 * minute, fresh},
		{"damaged", "system", 2, ErrState, 0, 0},
		{"misplaced", "system", 0, nil, 0, fresh},
		{"misplaced", "derived", 0, ErrChoice, 0, 0},
		{"new", "system", 0, ErrStale, 0, 0},
	} {
		t.Run(fmt.Sprint(c.state, "/", c.choice, "/", c.version), func(t *testing.T) {
			k, f := open(t)
			f.at(10*minute, hour)
			if c.state == "trusted" {
				f.at(10*minute, 0)
			}
			switch c.state {
			case "jump", "lost":
				want(t, k, after(10*minute), false, false, 2)
				if c.state == "lost" {
					f.s.BootSession = "b"
				}
			case "damaged":
				if e := k.root.WriteFile(file, damaged, 0600); e != nil {
					t.Fatal(e)
				}
			case "misplaced":
				if e := k.root.Rename(file, backup+"1"); e != nil {
					t.Fatal(e)
				}
			case "new":
				if e := k.root.Remove(file); e != nil {
					t.Fatal(e)
				}
				k = Open(k.root, f) // has never read the file
			}
			before := files(t, k.root)
			choice, at := c.choice, f.s.Wall.Add(-30*time.Minute)
			switch choice {
			case "zero":
				choice, at = "manual", time.Time{}
			case "remote":
				choice, at = "manual", time.Date(1, 1, 2, 0, 0, 0, 0, time.UTC)
			}
			st, e := k.Confirm(c.version, choice, at)
			if c.err != nil {
				if !errors.Is(e, c.err) || !same(before, files(t, k.root)) {
					t.Fatalf("%v, want %v and no change", e, c.err)
				}
				if errors.Is(e, ErrStale) && c.state == "jump" && st.Version != 2 {
					t.Fatal("stale confirmation without the current state", st)
				}
				return
			}
			if e != nil || !st.Trusted || st.OffsetMS != c.offset || !named(st.Version, c.next) || st.SleepMS != 0 {
				t.Fatalf("%+v %v", st, e)
			}
			want(t, k, f.s.Wall.Add(time.Duration(c.offset)*time.Millisecond), true, false, st.Version)
			if c.state == "damaged" {
				if b, e := k.root.ReadFile(backup + "1"); e != nil || !bytes.Equal(b, damaged) {
					t.Fatalf("%q %v", b, e)
				}
			}
		})
	}
}

func TestDamagedFile(t *testing.T) {
	c, f := open(t)
	good := string(raw(t, c))
	for name, text := range map[string]string{
		"empty":         "",
		"null":          "null",
		"truncated":     good[:len(good)-1],
		"trailing":      good + "\n",
		"second":        good + good,
		"unknown":       strings.Replace(good, `"sleep_ms"`, `"x":1,"sleep_ms"`, 1),
		"duplicate":     strings.Replace(good, `"sleep_ms":0`, `"sleep_ms":0,"sleep_ms":0`, 1),
		"missing":       strings.Replace(good, `"offset_ms":0,`, "", 1),
		"case":          strings.Replace(good, `"offset_ms"`, `"Offset_ms"`, 1),
		"type":          strings.Replace(good, `"offset_ms":0`, `"offset_ms":"0"`, 1),
		"fraction":      strings.Replace(good, `"offset_ms":0`, `"offset_ms":0.5`, 1),
		"version":       strings.Replace(good, `"version":1`, `"version":0`, 1),
		"no session":    strings.Replace(good, `"boot_session":"a"`, `"boot_session":""`, 1),
		"no tick":       strings.Replace(good, `"seen":{"at":{"wall":"2026-12-21T22:00:00Z","mono_ms":100000,"boot_session":"a"}`, `"seen":{"at":{"wall":"2026-12-21T22:00:00Z","mono_ms":100000,"boot_session":""}`, 1),
		"far offset":    strings.Replace(good, `"offset_ms":0`, `"offset_ms":9223372036855`, 1),
		"far back":      strings.Replace(good, `"offset_ms":0`, `"offset_ms":-3155760000001`, 1),
		"far sleep":     strings.Replace(good, `"sleep_ms":0`, `"sleep_ms":9223372036854775807`, 1),
		"far mono":      strings.Replace(good, `"mono_ms":100000`, `"mono_ms":9223372036854775807`, 1),
		"far wall":      strings.Replace(good, `"wall":"2026`, `"wall":"9026`, 1),
		"far slept":     strings.Replace(good, `"sleep":"0001`, `"sleep":"2300`, 1),
		"far woken":     strings.Replace(good, `"wake":"0001`, `"wake":"2300`, 1),
		"far pending":   strings.Replace(good, `"pending":null`, `"pending":[{"sleep":"2026-12-21T21:00:00Z","wake":"2026-12-21T21:30:00Z","ms":3155760000001}]`, 1),
		"empty nap":     strings.Replace(good, `"pending":null`, `"pending":[{"sleep":"2026-12-21T21:00:00Z","wake":"2026-12-21T21:30:00Z","ms":0}]`, 1),
		"no start":      strings.Replace(good, `"pending":null`, `"pending":[{"sleep":"0001-01-01T00:00:00Z","wake":"2026-12-21T21:30:00Z","ms":1}]`, 1),
		"no end":        strings.Replace(good, `"pending":null`, `"pending":[{"sleep":"2026-12-21T21:00:00Z","wake":"2300-01-01T00:00:00Z","ms":1}]`, 1),
		"turned nap":    strings.Replace(good, `"pending":null`, `"pending":[{"sleep":"2026-12-21T21:30:00Z","wake":"2026-12-21T21:00:00Z","ms":1}]`, 1),
		"far delivered": strings.Replace(good, `"delivered":null`, `"delivered":[{"sleep":"2026-12-21T21:00:00Z","wake":"2026-12-21T21:30:00Z","ms":-1}]`, 1),
		"last version":  strings.Replace(good, `"version":1`, `"version":9223372036854775807`, 1),
		"earlier mono":  strings.Replace(good, `"mono_ms":100000`, `"mono_ms":-1`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if e := c.root.WriteFile(file, []byte(text), 0600); e != nil {
				t.Fatal(e)
			}
			r, e := c.Effective()
			if !errors.Is(e, ErrState) || !r.Lost || r.Trusted || !r.Expired(start.AddDate(1000, 0, 0)) {
				t.Fatal(r, e)
			}
			if k, e := c.Tick(); !errors.Is(e, ErrState) || !k.Reading.Lost {
				t.Fatal(k, e)
			}
			if string(raw(t, c)) != text {
				t.Fatal("damaged file was changed")
			}
		})
	}
	// A repeated confirmation keeps each damaged content once. No version is
	// used again, whatever the damaged file still shows.
	used := map[int]bool{}
	for i, text := range []string{"one", "two", "one", strings.Replace(good, `"version":1`, `"version":8 `, 1)} {
		if e := c.root.WriteFile(file, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
		if st, e := c.Confirm(0, "system", time.Time{}); e != nil || !named(st.Version, fresh) || used[st.Version] {
			t.Fatal(i, st, e)
		} else {
			used[st.Version] = true
		}
	}
	for i, text := range []string{"one", "two"} {
		if b, e := c.root.ReadFile(backup + strconv.Itoa(i+1)); e != nil || string(b) != text {
			t.Fatalf("%q %v", b, e)
		}
	}
	if _, e := c.root.Stat(backup + "4"); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
	// Losing the file afterwards is not a new workspace.
	if e := c.root.Remove(file); e != nil {
		t.Fatal(e)
	}
	if r, e := c.Effective(); !errors.Is(e, ErrState) || !r.Lost {
		t.Fatal(r, e)
	}
	f.at(minute, 0)
	if st, e := c.Confirm(0, "system", time.Time{}); e != nil || !named(st.Version, fresh) || used[st.Version] {
		t.Fatal(st, e)
	}
}

func TestSampleError(t *testing.T) {
	c, f := open(t)
	before := files(t, c.root)
	f.err = errors.New("no clock")
	r, e := c.Effective()
	if !errors.Is(e, f.err) || !r.Lost || r.Trusted || !r.Expired(start.AddDate(1000, 0, 0)) {
		t.Fatal(r, e)
	}
	if k, e := c.Tick(); !errors.Is(e, f.err) || !k.Reading.Lost {
		t.Fatal(k, e)
	}
	if _, e := c.Confirm(1, "system", time.Time{}); !errors.Is(e, f.err) {
		t.Fatal(e)
	}
	f.err, f.s.BootSession = nil, ""
	if r, e := c.Effective(); e == nil || !r.Lost {
		t.Fatal(r, e)
	}
	if !same(before, files(t, c.root)) {
		t.Fatal("a failed sample changed the workspace")
	}
}

func TestReadsDoNotWrite(t *testing.T) {
	c, f := open(t)
	before := files(t, c.root)
	for i := range int64(50) {
		f.at(i*hour, i*100)
		want(t, c, after(i*hour+i*100), true, false, 1)
	}
	if !same(before, files(t, c.root)) {
		t.Fatal("reading a trusted clock changed the workspace")
	}
}

func TestWriteFailure(t *testing.T) {
	for _, way := range []string{"read-only", "blocked"} {
		t.Run(way, func(t *testing.T) {
			c, f := open(t)
			night := filepath.Join(c.root.Name(), "night")
			if way == "blocked" {
				if e := os.MkdirAll(filepath.Join(night, ".clock.json.tmp", "x"), 0700); e != nil {
					t.Fatal(e)
				}
			} else {
				if e := os.Chmod(night, 0500); e != nil {
					t.Fatal(e)
				}
				t.Cleanup(func() { os.Chmod(night, 0700) })
				if e := os.WriteFile(filepath.Join(night, "probe"), nil, 0600); e == nil {
					t.Skip("this volume does not enforce directory permissions")
				}
			}
			old := raw(t, c)
			f.at(minute, hour)
			r, e := c.Effective()
			if !errors.Is(e, ErrState) || !r.Lost || r.Trusted || !r.Expired(start.AddDate(1000, 0, 0)) {
				t.Fatal(r, e)
			}
			if k, e := c.Tick(); e == nil || !k.Reading.Lost || k.Jumped {
				t.Fatal(k, e)
			}
			if !bytes.Equal(old, raw(t, c)) {
				t.Fatal("state changed")
			}
		})
	}
}

func TestSleep(t *testing.T) {
	nap := func(from, to int64) hostprobe.Sleep { return hostprobe.Sleep{Sleep: after(from), Wake: after(to)} }
	tick := func(t *testing.T, c *Clock, ms int64) Tick {
		t.Helper()
		k, e := c.Tick()
		if e != nil || slept(k) != ms || (len(k.Sleeps) > 0) != (ms > 0) {
			t.Fatalf("%+v %v, want sleep %d", k, e, ms)
		}
		return k
	}
	t.Run("only sleep", func(t *testing.T) {
		c, f := open(t)
		f.at(9*hour, 0)
		f.s.Sleep = nap(0, 9*hour)
		if k := tick(t, c, 9*hour); k.Jumped || !k.Reading.Trusted || k.Sleeps[0] != (Nap{after(0), after(9 * hour), 9 * hour}) || k.Reading.State.SleepMS != 0 {
			t.Fatal(k)
		}
		f.at(9*hour+minute, 0)
		tick(t, c, 0)
	})
	t.Run("clock moved during sleep", func(t *testing.T) {
		for _, jump := range []int64{hour, -hour} {
			c, f := open(t)
			f.at(minute, 0)
			tick(t, c, 0)
			f.at(3*hour, jump)
			f.s.Sleep = nap(hour, 3*hour+jump)
			if k := tick(t, c, 2*hour); !k.Jumped || k.JumpMS != jump || k.Reading.State.SleepMS != 2*hour {
				t.Fatal(k)
			}
			// A second sleep while untrusted adds up. The clock does not jump again.
			f.at(5*hour, jump)
			f.s.Sleep = nap(4*hour+jump, 5*hour+jump)
			if k := tick(t, c, hour); k.Jumped || k.Reading.State.SleepMS != 3*hour {
				t.Fatal(k)
			}
			tick(t, c, 0)
		}
	})
	t.Run("before this process", func(t *testing.T) {
		f := &fake{s: hostprobe.Sample{BootSession: "a", Sleep: nap(-hour, -minute)}}
		f.at(0, 0)
		c := Open(workspace(t), f)
		tick(t, c, 0)
		f.at(minute, 0)
		tick(t, c, 0)
	})
	t.Run("going to sleep", func(t *testing.T) {
		c, f := open(t)
		f.at(hour, 0)
		f.s.Sleep = nap(hour, -minute) // the wake time still belongs to the last sleep
		tick(t, c, 0)
		f.at(2*hour, 0)
		f.s.Sleep = nap(hour, 2*hour)
		tick(t, c, hour)
	})
	t.Run("longer than observed", func(t *testing.T) {
		c, f := open(t)
		f.at(hour, 0)
		f.s.Sleep = nap(-9*hour, hour)
		tick(t, c, hour)
	})
	// Any process may take the next tick, also after a restart.
	t.Run("another process", func(t *testing.T) {
		for _, restart := range []string{"never", "before the second sleep", "after it", "always"} {
			c, f := open(t)
			next := func(when string) {
				if restart == when || restart == "always" {
					c = Open(c.root, f)
				}
			}
			f.at(2*hour, hour)
			f.s.Sleep = nap(0, 3*hour)
			tick(t, c, 2*hour)
			if k := tick(t, Open(c.root, f), 0); k.Reading.State.SleepMS != 2*hour || !k.Reading.State.Seen.Wake.Equal(f.s.Sleep.Wake) {
				t.Fatal(k)
			}
			next("before the second sleep")
			f.at(3*hour, hour)
			tick(t, c, 0)
			f.at(4*hour, hour)
			f.s.Sleep = nap(4*hour+hour/4, 4*hour+hour*3/4)
			if k := tick(t, c, hour/2); k.Reading.State.SleepMS != 2*hour+hour/2 {
				t.Fatal(restart, k)
			}
			next("after it")
			// Setting the clock back does not make an old sleep new.
			f.at(5*hour, -hour)
			tick(t, c, 0)
			next("always")
			f.at(5*hour+minute, -hour)
			if k := tick(t, c, 0); k.Reading.State.SleepMS != 2*hour+hour/2 {
				t.Fatal(restart, k)
			}
		}
	})
	t.Run("across a confirmation", func(t *testing.T) {
		c, f := open(t)
		f.at(2*hour, hour)
		f.s.Sleep = nap(hour, 3*hour)
		want(t, c, after(2*hour), false, false, 2)
		if _, e := c.Confirm(2, "system", time.Time{}); e != nil {
			t.Fatal(e)
		}
		tick(t, c, hour)
		tick(t, c, 0)
	})
	// A change that was confirmed before the sleep is not part of the sleep.
	t.Run("after a new start", func(t *testing.T) {
		for _, jump := range []int64{hour, -hour} {
			for _, choice := range []string{"none", "system", "manual"} {
				c, f := open(t)
				f.at(minute, jump)
				want(t, c, after(minute), false, false, 2)
				if choice != "none" {
					if _, e := c.Confirm(2, choice, after(minute)); e != nil {
						t.Fatal(e)
					}
				}
				f.at(32*minute, jump)
				f.s.Sleep = nap(2*minute+jump, 32*minute+jump)
				tick(t, Open(c.root, f), 30*minute)
				tick(t, Open(c.root, f), 0)
			}
		}
		for _, choice := range []string{"trusted", "confirmed"} {
			c, f := open(t)
			version := 1
			if choice == "confirmed" {
				f.at(minute, hour)
				want(t, c, after(minute), false, false, 2)
				version = 2
			}
			f.at(2*minute, 0)
			f.s.BootSession, f.s.Mono = "b", time.Second
			if choice == "confirmed" {
				if _, e := c.Confirm(version, "system", time.Time{}); e != nil {
					t.Fatal(e)
				}
			} else {
				want(t, c, after(2*minute), true, false, 1)
			}
			f.s.Wall, f.s.Mono = after(2*minute+hour), time.Second+time.Hour
			f.s.Sleep = nap(2*minute, 2*minute+hour)
			tick(t, Open(c.root, f), hour)
			tick(t, Open(c.root, f), 0)
		}
	})
	// Two sleeps between ticks: one found by a confirmation, one after it.
	t.Run("waiting for a tick", func(t *testing.T) {
		c, f := open(t)
		f.at(2*hour, hour)
		f.s.Sleep = nap(hour, 3*hour)
		want(t, c, after(2*hour), false, false, 2)
		if _, e := c.Confirm(2, "system", time.Time{}); e != nil {
			t.Fatal(e)
		}
		f.at(4*hour, hour)
		f.s.Sleep = nap(4*hour, 5*hour)
		both := []Nap{{after(hour), after(3 * hour), hour}, {after(4 * hour), after(5 * hour), hour}}
		if k := tick(t, Open(c.root, f), 2*hour); !slices.Equal(k.Sleeps, both) {
			t.Fatal(k.Sleeps)
		}
		// The caller may have stopped before it recorded them.
		for range 2 {
			if k := tick(t, Open(c.root, f), 0); !slices.Equal(k.Reading.State.Seen.Delivered, both) {
				t.Fatal(k.Reading.State.Seen)
			}
		}
	})
	// The clock was changed while the computer was awake, not during the sleep.
	t.Run("clock moved after sleep", func(t *testing.T) {
		for _, jump := range []int64{hour, -hour} {
			c, f := open(t)
			f.at(hour/2, jump)
			f.s.Sleep = nap(0, hour/2)
			want(t, c, after(hour/2), false, false, 2)
			f.at(hour/2+minute, 0)
			if k := tick(t, Open(c.root, f), hour/2); k.Sleeps[0] != (Nap{after(0), after(hour / 2), hour / 2}) || k.Reading.State.SleepMS != hour/2 {
				t.Fatal(k)
			}
			tick(t, Open(c.root, f), 0)
		}
	})
	// A sleep before a restart and one after it stay apart.
	t.Run("restart between two sleeps", func(t *testing.T) {
		for _, confirm := range []bool{false, true} {
			c, f := open(t)
			f.at(4*hour, hour)
			f.s.Sleep = nap(hour, 4*hour)
			want(t, c, after(4*hour), false, false, 2)
			f.s = hostprobe.Sample{Wall: after(5 * hour), Mono: time.Hour, BootSession: "b", Sleep: nap(4*hour+hour/2, 5*hour)}
			if confirm {
				if _, e := c.Confirm(2, "system", time.Time{}); e != nil {
					t.Fatal(e)
				}
			}
			k := tick(t, Open(c.root, f), 2*hour+hour/2)
			if !slices.Equal(k.Sleeps, []Nap{{after(hour), after(4 * hour), 2 * hour}, {after(4*hour + hour/2), after(5 * hour), hour / 2}}) {
				t.Fatal(k.Sleeps)
			}
			// The second one is not sleep since the old anchor.
			if ms := k.Reading.State.SleepMS; !confirm && ms != 2*hour || confirm && ms != 0 {
				t.Fatal(ms)
			}
			tick(t, Open(c.root, f), 0)
		}
	})
	t.Run("longer than since the restart", func(t *testing.T) {
		c, f := open(t)
		f.s = hostprobe.Sample{Wall: after(5 * hour), Mono: time.Hour, BootSession: "b", Sleep: nap(hour, 5*hour)}
		tick(t, c, hour)
	})
	// The confirmed change was made after the last stored sample.
	t.Run("changed again before a confirmation", func(t *testing.T) {
		c, f := open(t)
		f.at(minute, hour)
		want(t, c, after(minute), false, false, 2)
		f.at(2*minute, hour+10*minute)
		if _, e := c.Confirm(2, "system", time.Time{}); e != nil {
			t.Fatal(e)
		}
		f.at(33*minute, hour+10*minute)
		f.s.Sleep = nap(hour+13*minute, hour+43*minute)
		tick(t, c, 30*minute)
	})
	// The process stops after the write and before its caller gets the result.
	t.Run("stopped after a tick", func(t *testing.T) {
		c, f := open(t)
		f.at(hour, 0)
		f.s.Sleep = nap(0, hour)
		c.stage = func(point string) {
			if point == "renamed" {
				panic("stopped")
			}
		}
		func() {
			defer func() { recover() }()
			c.Tick()
		}()
		k := tick(t, Open(c.root, f), 0)
		if !slices.Equal(k.Reading.State.Seen.Delivered, []Nap{{after(0), after(hour), hour}}) {
			t.Fatal(k)
		}
	})
	// A sample without a complete sleep does not make an old one new.
	t.Run("empty and unfinished", func(t *testing.T) {
		c, f := open(t)
		f.at(2*hour, hour)
		old := nap(0, 3*hour)
		for i, s := range []hostprobe.Sleep{old, {}, old, {Sleep: after(4 * hour), Wake: old.Wake}, {Sleep: after(4 * hour)}, {Wake: old.Wake}, old} {
			f.at(2*hour+int64(i)*minute, hour)
			f.s.Sleep = s
			ms := int64(0)
			if i == 0 {
				ms = 2 * hour
			}
			if k := tick(t, Open(c.root, f), ms); k.Reading.State.SleepMS != 2*hour || !k.Reading.State.Seen.Wake.Equal(old.Wake) {
				t.Fatal(i, k)
			}
		}
	})
}

// The slow caller took its sample before another process confirmed the clock.
func TestConfirmedDuringSample(t *testing.T) {
	c, f := open(t)
	g := &fake{s: f.s}
	other := Open(c.root, g)
	f.at(minute, hour)
	f.taken = func() {
		g.at(2*minute, hour)
		r, e := other.Effective()
		if e == nil {
			_, e = other.Confirm(r.State.Version, "system", time.Time{})
		}
		if e != nil {
			t.Error(e)
		}
		f.at(3*minute, hour)
	}
	want(t, c, after(3*minute+hour), true, false, 3)
}

// The state changes after a reader took it and before its sample. The sample
// alone would not send that reader to the lock.
func TestChangedBeforeSample(t *testing.T) {
	for _, change := range []string{"system", "manual", "damaged", "lost"} {
		t.Run(change, func(t *testing.T) {
			c, f := open(t)
			f.at(10*minute, hour)
			want(t, c, after(10*minute), false, false, 2)
			g := &fake{s: f.s}
			other := Open(c.root, g)
			var e error
			f.taken = func() {
				switch change {
				case "system":
					_, e = other.Confirm(2, change, time.Time{})
				case "manual":
					_, e = other.Confirm(2, change, after(3*hour))
				case "damaged":
					e = c.root.WriteFile(file, nil, 0600)
				case "lost":
					g.at(-minute, 0)
					_, e = other.Tick()
				}
			}
			r, got := c.Effective()
			if e != nil {
				t.Fatal(e)
			}
			g.at(10*minute, hour)
			fresh, again := other.Effective()
			if (got == nil) != (again == nil) || !r.At.Equal(fresh.At) || r.Trusted != fresh.Trusted || r.Lost != fresh.Lost || r.Lost != (change == "damaged" || change == "lost") {
				t.Fatalf("%+v %v, a new reader gets %+v %v", r, got, fresh, again)
			}
			for _, limit := range []time.Time{after(30 * minute), after(2 * hour)} {
				if r.Expired(limit) != fresh.Expired(limit) {
					t.Fatal("two answers for one deadline", limit)
				}
			}
		})
	}
}

// A file that could not be read may be intact, so no confirmation replaces it.
func TestUnreadableState(t *testing.T) {
	c, f := open(t)
	f.at(10*minute, hour)
	want(t, c, after(10*minute), false, false, 2)
	path := filepath.Join(c.root.Name(), file)
	old := raw(t, c)
	for _, way := range []string{"file", "directory"} {
		if way == "file" {
			if e := os.Chmod(path, 0); e != nil {
				t.Fatal(e)
			}
			if _, e := os.ReadFile(path); e == nil {
				t.Log("this volume does not enforce permissions")
				continue
			}
		} else {
			// A directory in its place gives a read error on every volume.
			if e := errors.Join(os.Rename(path, path+".aside"), os.Mkdir(path, 0700)); e != nil {
				t.Fatal(e)
			}
		}
		for _, choice := range []string{"system", "manual"} {
			for _, version := range []int{0, 2} {
				if _, e := c.Confirm(version, choice, after(0)); !errors.Is(e, ErrState) || errors.Is(e, errReplaceable) {
					t.Fatal(way, choice, version, e)
				}
			}
		}
		if way == "file" {
			if e := os.Chmod(path, 0600); e != nil {
				t.Fatal(e)
			}
		} else if e := errors.Join(os.Remove(path), os.Rename(path+".aside", path)); e != nil {
			t.Fatal(e)
		}
		if !bytes.Equal(old, raw(t, c)) {
			t.Fatal("replaced a state that could not be read")
		}
		if _, e := c.root.Stat(backup + "1"); !errors.Is(e, os.ErrNotExist) {
			t.Fatal(e)
		}
		want(t, c, after(10*minute), false, false, 2)
	}
}

// A confirmation sent before the damage names a state that never returns.
func TestDelayedConfirmation(t *testing.T) {
	c, f := open(t)
	f.at(10*minute, hour)
	want(t, c, after(10*minute), false, false, 2)
	if e := c.root.WriteFile(file, raw(t, c)[:30], 0600); e != nil {
		t.Fatal(e)
	}
	st, e := c.Confirm(0, "manual", after(10*minute))
	if e != nil {
		t.Fatal(e)
	}
	f.at(20*minute, 5*hour)
	want(t, c, after(20*minute), false, false, st.Version+1)
	before := raw(t, c)
	for version := range 5 {
		if _, e := c.Confirm(version, "system", time.Time{}); !errors.Is(e, ErrStale) {
			t.Fatal(version, e)
		}
	}
	if !bytes.Equal(before, raw(t, c)) {
		t.Fatal("a delayed confirmation changed the state")
	}
}

// Values at the limits of the file either work or are refused. None wraps.
func TestLimits(t *testing.T) {
	c, f := open(t)
	far := time.Duration(century) * time.Millisecond
	// From here a century fits both ways between 1970 and 2200.
	middle := time.Date(2080, 1, 1, 0, 0, 0, 0, time.UTC).Sub(start)
	at := func(mono, jump int64) {
		f.at(mono, jump)
		f.s.Wall = f.s.Wall.Add(middle)
	}
	at(minute, 0)
	want(t, c, after(minute), false, false, 2)
	for _, sign := range []time.Duration{1, -1} {
		at(minute, 0)
		if _, e := c.Confirm(mustVersion(t, c), "manual", f.s.Wall.Add(sign*(far+time.Millisecond))); !errors.Is(e, ErrChoice) {
			t.Fatal(e)
		}
		if _, e := c.Confirm(mustVersion(t, c), "manual", f.s.Wall.Add(sign*far)); e != nil {
			t.Fatal(e)
		}
		end := f.s.Wall.Add(sign * far)
		if r, e := c.Effective(); e != nil || !r.At.Equal(end) || !r.Trusted {
			t.Fatal(r, e)
		}
		// An untrusted clock adds the elapsed time to the largest offset.
		at(minute+1000*24*hour, hour)
		if r, e := c.Effective(); e != nil || !r.At.Equal(end.AddDate(0, 0, 1000)) || r.Trusted || r.Lost {
			t.Fatal(r, e)
		}
		// Keeping that time needs an offset one hour nearer to zero, or beyond.
		if _, e := c.Confirm(mustVersion(t, c), "derived", time.Time{}); sign > 0 && e != nil || sign < 0 && !errors.Is(e, ErrChoice) {
			t.Fatal(sign, e)
		}
		at(minute, 0)
		if _, e := c.Confirm(mustVersion(t, c), "system", time.Time{}); e != nil {
			t.Fatal(e)
		}
	}
	f.at(minute, 0)
	want(t, c, after(minute).Add(middle), false, false, mustVersion(t, c)+1)
	// The limits hold to the nanosecond, before anything is rounded.
	f.s.Wall = time.Unix(0, 0)
	exact := raw(t, c)
	if _, e := c.Confirm(mustVersion(t, c), "manual", time.Unix(0, -1)); !errors.Is(e, ErrChoice) {
		t.Fatal(e)
	}
	at(minute, 0)
	for _, sign := range []time.Duration{1, -1} {
		if _, e := c.Confirm(mustVersion(t, c), "manual", f.s.Wall.Add(sign*(far+1))); !errors.Is(e, ErrChoice) {
			t.Fatal(e)
		}
	}
	mono := f.s.Mono
	f.s.Mono = far + 1
	if r, e := c.Effective(); e == nil || !r.Expired(start) {
		t.Fatal(r, e)
	}
	f.s.Mono = mono
	if !bytes.Equal(exact, raw(t, c)) {
		t.Fatal("a refused limit changed the state")
	}
	f.at(minute, 0)
	// A chosen time outside the range is refused, however small the offset.
	before := raw(t, c)
	for _, when := range []time.Time{time.Unix(-1, 0), time.Date(1926, 12, 21, 0, 0, 0, 0, time.UTC), farthest, farthest.AddDate(5000, 0, 0)} {
		if _, e := c.Confirm(mustVersion(t, c), "manual", when); !errors.Is(e, ErrChoice) {
			t.Fatal(when, e)
		}
	}
	if !bytes.Equal(before, raw(t, c)) {
		t.Fatal("a refused time changed the state")
	}
	if _, e := c.Confirm(mustVersion(t, c), "manual", farthest.Add(-time.Hour)); e == nil {
		t.Fatal("an offset above a century was stored")
	}
	if _, e := c.Confirm(mustVersion(t, c), "system", time.Time{}); e != nil {
		t.Fatal(e)
	}
	// The last version is followed by one that the next read accepts.
	st, _, e := c.load()
	if e != nil {
		t.Fatal(e)
	}
	st.Version, st.SleepMS = maxVersion-1, century
	if e = c.write(st, raw(t, c)); e != nil {
		t.Fatal(e)
	}
	f.at(3*hour, hour)
	f.s.Sleep = hostprobe.Sleep{Sleep: after(hour), Wake: after(3 * hour)}
	k, e := c.Tick()
	if e != nil || !k.Jumped || k.Reading.State.SleepMS != century || !named(k.Reading.State.Version, fresh) {
		t.Fatal(k, e)
	}
	want(t, c, after(3*hour), false, false, k.Reading.State.Version)
	// A sample outside the range decides nothing.
	for _, wall := range []time.Time{time.Date(1969, 1, 1, 0, 0, 0, 0, time.UTC), farthest} {
		f.s.Wall = wall
		if r, e := c.Effective(); e == nil || !r.Lost {
			t.Fatal(r, e)
		}
	}
}

// A decision that would fall outside the range gives no deadline a chance.
func TestEffectiveLimit(t *testing.T) {
	c, f := open(t)
	f.s.Wall = time.Date(2150, 1, 1, 0, 0, 0, 0, time.UTC)
	want(t, c, after(0), false, false, 2)
	if _, e := c.Confirm(2, "manual", farthest.Add(-time.Minute)); e != nil {
		t.Fatal(e)
	}
	f.s.Wall, f.s.Mono = f.s.Wall.Add(time.Hour), f.s.Mono+time.Hour
	r, e := c.Effective()
	if e != nil || r.Trusted || !r.Lost || !r.Expired(farthest.AddDate(1000, 0, 0)) {
		t.Fatal(r, e)
	}
	if _, e = c.Confirm(3, "derived", time.Time{}); !errors.Is(e, ErrChoice) {
		t.Fatal(e)
	}
	if _, e = c.Confirm(3, "system", time.Time{}); e != nil {
		t.Fatal(e)
	}
	want(t, c, f.s.Wall, true, false, 4)
}

// A file that disappears under a running process is a loss, for every process
// and after a restart.
func TestDisappeared(t *testing.T) {
	for _, when := range []string{"during", "before", "tick", "confirm", "refused", "restored", "created", "tick sample", "confirm sample", "effective sample", "tick write", "confirm write", "effective write"} {
		t.Run(when, func(t *testing.T) {
			c, f := open(t)
			if when != "created" { // otherwise this Clock wrote the file and never read it
				f.at(hour, -hour)
				want(t, c, after(hour), false, false, 2)
			}
			f.at(hour+minute, -hour)
			remove := func() {
				if e := c.root.Rename(file, "aside.json"); e != nil {
					t.Fatal(e)
				}
			}
			var r Reading
			var e error
			switch when {
			case "during":
				f.taken = remove
				r, e = c.Effective()
			case "before", "created":
				remove()
				r, e = c.Effective()
			case "tick":
				remove()
				var k Tick
				k, e = c.Tick()
				r = k.Reading
			case "confirm":
				remove()
				_, e = c.Confirm(2, "system", time.Time{})
				r = lost(State{})
			case "refused":
				remove()
				if _, e = c.Confirm(0, "derived", time.Time{}); !errors.Is(e, ErrChoice) {
					t.Fatal(e)
				}
				r, e = lost(State{}), ErrState
			case "restored":
				remove()
				st, e := c.Confirm(0, "system", time.Time{})
				if e != nil || !named(st.Version, fresh) {
					t.Fatal(st, e)
				}
				if _, e = c.root.Stat(backup + "1"); e != nil {
					t.Fatal(e)
				}
				want(t, Open(c.root, f), after(minute), true, false, st.Version)
				return
			default:
				// The file goes away while the lock is held.
				operation, point, _ := strings.Cut(when, " ")
				if point == "write" {
					c.stage = func(at string) {
						if at == "temporary" {
							remove()
						}
					}
				} else {
					f.taken = remove
				}
				switch operation {
				case "tick":
					var k Tick
					k, e = c.Tick()
					r = k.Reading
				case "confirm":
					_, e = c.Confirm(2, "system", time.Time{})
					r = lost(State{})
				case "effective":
					// A backward counter has to be written.
					f.s.Mono = time.Millisecond
					if point == "sample" {
						f.taken = func() { f.taken = remove }
					}
					r, e = c.Effective()
				}
				c.stage = func(string) {}
				f.at(hour+minute, -hour)
			}
			if !errors.Is(e, ErrState) || !r.Lost || r.Trusted || !r.Expired(after(30*minute)) {
				t.Fatal(r, e)
			}
			other := Open(c.root, f)
			for _, x := range []*Clock{other, c} {
				if r, e = x.Effective(); !errors.Is(e, ErrState) || !r.Lost {
					t.Fatal(r, e)
				}
				if _, e = c.root.Stat(file); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("a new state was created", e)
				}
			}
			st, e := other.Confirm(0, "system", time.Time{})
			if e != nil || !named(st.Version, fresh) {
				t.Fatal(st, e)
			}
			want(t, c, after(minute), true, false, st.Version)
		})
	}
}

func mustVersion(t *testing.T, c *Clock) int {
	t.Helper()
	st, _, e := c.load()
	if e != nil {
		t.Fatal(e)
	}
	return st.Version
}

func TestInterleaving(t *testing.T) {
	c, f := open(t)
	jump, version := int64(0), 1
	for i := range int64(200) {
		jump += hour
		f.at((i+1)*minute, jump)
		var wg sync.WaitGroup
		for n := range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				k := Open(c.root, f)
				if n > 0 {
					if _, e := k.Effective(); e != nil {
						t.Error(e)
					}
					return
				}
				for {
					r, e := k.Effective()
					if e == nil {
						_, e = k.Confirm(r.State.Version, "system", time.Time{})
					}
					if e == nil {
						return
					}
					if !errors.Is(e, ErrStale) {
						t.Error(e)
						return
					}
				}
			}()
		}
		wg.Wait()
		// One discovery and one confirmation.
		version += 2
		want(t, c, after((i+1)*minute+jump), true, false, version)
	}
}

// Helper processes. Each prints "ready", waits for a line and performs one
// operation on the workspace in its first argument.
type result struct {
	At, Wall      time.Time
	Trusted, Lost bool
	Expired       bool
	Version       int
	MonoMS        int64
	Err           string
}

// moved is this computer's clock with the wall time shifted.
type moved struct {
	hostprobe.Probe
	jump time.Duration
	last *hostprobe.Sample
}

func (m moved) Sample() (hostprobe.Sample, error) {
	s, e := m.Probe.Sample()
	s.Wall, s.Sleep = s.Wall.Add(m.jump), hostprobe.Sleep{}
	*m.last = s
	return s, e
}

func shifted(jump time.Duration) moved {
	return moved{hostprobe.Default(), jump, &hostprobe.Sample{}}
}

func TestMain(m *testing.M) {
	if op := os.Getenv("CLOCK_HELPER"); op != "" {
		helper(op)
		return
	}
	os.Exit(m.Run())
}

func helper(op string) {
	root, e := os.OpenRoot(os.Args[1])
	if e != nil {
		panic(e)
	}
	jump, e := time.ParseDuration(os.Args[2])
	if e != nil {
		panic(e)
	}
	p := shifted(jump)
	c := Open(root, p)
	if stop := os.Getenv("CLOCK_STOP"); stop != "" {
		c.stage = func(at string) {
			if at == stop {
				syscall.Kill(os.Getpid(), syscall.SIGKILL)
				time.Sleep(time.Hour)
			}
		}
	}
	if own := os.Getenv("CLOCK_GENERATION"); own != "" {
		c.BeforeWrite(func() error {
			now, e := root.ReadFile("generation")
			if e == nil && string(now) != own {
				e = errors.New("older generation")
			}
			return e
		})
	}
	fmt.Println("ready")
	bufio.NewReader(os.Stdin).ReadString('\n')
	var r Reading
	switch op {
	case "effective":
		r, e = c.Effective()
	case "tick":
		var k Tick
		k, e = c.Tick()
		r = k.Reading
	default: // confirm:VERSION
		version, _ := strconv.Atoi(strings.TrimPrefix(op, "confirm:"))
		var st State
		st, e = c.Confirm(version, "system", time.Time{})
		r.State = st
	}
	out := result{r.At, r.Wall, r.Trusted, r.Lost, r.Expired(time.Now().AddDate(1000, 0, 0)), r.State.Version, p.last.Mono.Milliseconds(), ""}
	if e != nil {
		out.Err = e.Error()
	}
	json.NewEncoder(os.Stdout).Encode(out)
}

type process struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

func spawn(t *testing.T, c *Clock, op string, jump time.Duration, env ...string) *process {
	t.Helper()
	cmd := exec.Command(os.Args[0], c.root.Name(), jump.String())
	cmd.Env = append(append(os.Environ(), "CLOCK_HELPER="+op), env...)
	cmd.Stderr = os.Stderr
	in, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	p := &process{cmd, in, bufio.NewReader(out)}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	if line, e := p.out.ReadString('\n'); line != "ready\n" {
		t.Fatal(line, e)
	}
	return p
}

func (p *process) release(t *testing.T) {
	t.Helper()
	if _, e := io.WriteString(p.in, "\n"); e != nil {
		t.Fatal(e)
	}
}

func (p *process) result(t *testing.T) (r result) {
	t.Helper()
	if e := json.NewDecoder(p.out).Decode(&r); e != nil {
		t.Fatal(e)
	}
	return r
}

func run(t *testing.T, c *Clock, op string, jump time.Duration, env ...string) result {
	t.Helper()
	p := spawn(t, c, op, jump, env...)
	p.release(t)
	return p.result(t)
}

// killed runs an operation that stops itself with SIGKILL at the named step.
func killed(t *testing.T, c *Clock, op, stop string, jump time.Duration) {
	t.Helper()
	p := spawn(t, c, op, jump, "CLOCK_STOP="+stop)
	p.release(t)
	p.cmd.Wait()
	if st := p.cmd.ProcessState.Sys().(syscall.WaitStatus); !st.Signaled() || st.Signal() != syscall.SIGKILL {
		t.Fatal(stop, p.cmd.ProcessState)
	}
}

// real opens a workspace on this computer's own clock.
func real(t *testing.T) *Clock {
	t.Helper()
	if _, e := hostprobe.Default().Sample(); errors.Is(e, hostprobe.ErrUnsupported) {
		t.Skip(e)
	}
	c := Open(workspace(t), shifted(0))
	if r, e := c.Effective(); e != nil || !r.Trusted {
		t.Fatal(r, e)
	}
	return c
}

func TestProcessesAgree(t *testing.T) {
	c := real(t)
	var got []result
	for range 3 {
		got = append(got, run(t, c, "effective", time.Hour))
		time.Sleep(20 * time.Millisecond)
	}
	for _, r := range got {
		if r.Err != "" || r.Trusted || r.Lost || r.Version != 2 {
			t.Fatalf("%+v", r)
		}
		if at, mono := r.At.Sub(got[0].At).Milliseconds(), r.MonoMS-got[0].MonoMS; at != mono {
			t.Fatalf("derived time moved %d ms while %d ms passed", at, mono)
		}
		if d := r.Wall.Sub(r.At); d < time.Hour-time.Second || d > time.Hour+time.Second {
			t.Fatal(d)
		}
	}
	if got[2].MonoMS <= got[0].MonoMS {
		t.Fatal("processes do not share the monotonic clock")
	}
}

func TestProcessesDiscoverOnce(t *testing.T) {
	c := real(t)
	var all []*process
	for i := range 20 {
		all = append(all, spawn(t, c, []string{"effective", "tick"}[i%2], time.Hour))
	}
	for _, p := range all {
		p.release(t)
	}
	for _, p := range all {
		if r := p.result(t); r.Err != "" || r.Trusted || r.Lost || r.Version != 2 {
			t.Fatalf("%+v", r)
		}
	}
	if st, _, e := c.load(); e != nil || st.Version != 2 || st.Trusted {
		t.Fatal(st, e)
	}
}

func TestProcessesCreateOnce(t *testing.T) {
	c := real(t)
	for range 5 {
		if e := os.RemoveAll(filepath.Join(c.root.Name(), "night")); e != nil {
			t.Fatal(e)
		}
		var all []*process
		for range 12 {
			all = append(all, spawn(t, c, "effective", 0))
		}
		for _, p := range all {
			p.release(t)
		}
		for _, p := range all {
			if r := p.result(t); r.Err != "" || !r.Trusted || r.Version != 1 {
				t.Fatalf("%+v", r)
			}
		}
	}
}

func TestStoppedWrite(t *testing.T) {
	for stop, version := range map[string]int{"temporary": 1, "renamed": 2} {
		t.Run(stop, func(t *testing.T) {
			c := real(t)
			killed(t, c, "effective", stop, time.Hour)
			if st, _, e := c.load(); e != nil || st.Version != version || st.Trusted != (version == 1) {
				t.Fatal(st, e)
			}
			if r := run(t, c, "effective", time.Hour); r.Err != "" || r.Version != 2 || r.Trusted || r.Lost {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func TestStoppedRecovery(t *testing.T) {
	for _, stop := range []string{"before-copy", "after-copy", "temporary"} {
		t.Run(stop, func(t *testing.T) {
			c := real(t)
			damaged := raw(t, c)[:40]
			if e := c.root.WriteFile(file, damaged, 0600); e != nil {
				t.Fatal(e)
			}
			killed(t, c, "confirm:0", stop, 0)
			if !bytes.Equal(raw(t, c), damaged) {
				t.Fatal("damaged file was replaced early")
			}
			if r := run(t, c, "effective", 0); r.Err == "" || !r.Lost || !r.Expired {
				t.Fatalf("%+v", r)
			}
			if r := run(t, c, "confirm:0", 0); r.Err != "" || !named(r.Version, fresh) {
				t.Fatalf("%+v", r)
			}
			if r := run(t, c, "effective", 0); r.Err != "" || !r.Trusted {
				t.Fatalf("%+v", r)
			}
			if b, e := c.root.ReadFile(backup + "1"); e != nil || !bytes.Equal(b, damaged) {
				t.Fatalf("%q %v", b, e)
			}
			if _, e := c.root.Stat(backup + "2"); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("the same content was copied twice", e)
			}
		})
	}
}

func TestGeneration(t *testing.T) {
	const old, current = "CLOCK_GENERATION=1", "CLOCK_GENERATION=2"
	for _, op := range []string{"effective", "tick", "confirm:1"} {
		t.Run(op, func(t *testing.T) {
			c := real(t)
			if e := c.root.WriteFile("generation", []byte("1"), 0600); e != nil {
				t.Fatal(e)
			}
			p := spawn(t, c, op, time.Hour, old) // started before the workspace came back
			if e := c.root.WriteFile("generation", []byte("2"), 0600); e != nil {
				t.Fatal(e)
			}
			before := raw(t, c)
			p.release(t)
			r := p.result(t)
			if r.Err != "older generation" || r.Trusted || !bytes.Equal(before, raw(t, c)) {
				t.Fatalf("%+v", r)
			}
			if op != "confirm:1" && (!r.Lost || !r.Expired) {
				t.Fatalf("%+v", r)
			}
			if r := run(t, c, op, time.Hour, current); r.Err != "" || r.Version != 2 {
				t.Fatalf("%+v", r)
			}
		})
	}
}
