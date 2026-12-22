//go:build nightsim

package hostprobe

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func load(t *testing.T, text string) (*script, func(string)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script.json")
	if e := os.WriteFile(path, []byte(text), 0600); e != nil {
		t.Fatal(e)
	}
	old := active
	t.Cleanup(func() { active = old })
	if e := UseScript(path); e != nil {
		t.Fatal(e)
	}
	return Default().(*script), func(n string) {
		if e := os.WriteFile(path+".new", []byte(n), 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.Rename(path+".new", path+".cursor"); e != nil {
			t.Fatal(e)
		}
	}
}

func TestRecordedFields(t *testing.T) {
	for _, name := range []string{"active", "asleep", "link", "moved", "period", "same", "sleep"} {
		path := filepath.Join("../../examples/p08-night/probe", name+".json")
		data, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		var doc struct {
			Samples []struct {
				Wall    time.Time
				Mono    int64  `json:"mono_ms"`
				Boot    string `json:"boot_session"`
				Network bool
				Idle    int64  `json:"idle_seconds"`
				Sleep   *Sleep `json:"sleep_wake"`
				Volumes map[string]string
			}
		}
		if e = json.Unmarshal(data, &doc); e != nil {
			t.Fatal(e)
		}
		p, move := load(t, string(data))
		for i, w := range doc.Samples {
			if i > 0 { // without a cursor the first sample is current
				move(strconv.Itoa(i) + "\n")
			}
			if w.Sleep == nil {
				w.Sleep = &Sleep{}
			}
			mono, e1 := p.Mono()
			boot, e2 := p.BootSession()
			online, e3 := p.Network()
			idle, e4 := p.IdleSeconds()
			sleep, e5 := p.SleepWake()
			s, e6 := p.Sample()
			for _, e := range []error{e1, e2, e3, e4, e5, e6} {
				if e != nil {
					t.Fatal(path, i, e)
				}
			}
			if !p.Now().Equal(w.Wall) || mono.Milliseconds() != w.Mono || boot != w.Boot || online != w.Network || idle != w.Idle || sleep != *w.Sleep {
				t.Fatal(path, i, "field differs from the script")
			}
			if s != (Sample{Wall: w.Wall, Mono: mono, BootSession: boot, Sleep: sleep}) {
				t.Fatal(path, i, s)
			}
			for mount, id := range w.Volumes {
				if v, e := p.VolumeUUID(mount); e != nil || v != id {
					t.Fatal(path, i, v, e)
				}
			}
			if v, e := p.VolumeUUID("/nowhere"); e == nil {
				t.Fatal("volume that is not mounted", v)
			}
		}
	}
}

const short = `{"samples":[
 {"wall":"2026-12-21T22:00:00Z","mono_ms":1,"boot_session":"a","sleep_wake":null,"network":true},
 {"wall":"2026-12-21T23:00:00Z","mono_ms":2},
 {"wall":"2026-12-22T00:00:00Z","mono_ms":3,"boot_session":"b","network":null}]}`

// Multiplied before the check, the first value would wrap to less than a millisecond.
func TestScriptRange(t *testing.T) {
	for ms, ok := range map[string]bool{"18446744073710": false, "9223372036855": false, "-1": false, "9223372036854": true, "3155760000000": true, "3155760000001": true} {
		p, _ := load(t, `{"samples":[{"wall":"2026-12-21T22:00:00Z","mono_ms":`+ms+`,"boot_session":"a","sleep_wake":null}]}`)
		_, e1 := p.Mono()
		_, e2 := p.Sample()
		if (e1 == nil) != ok || (e2 == nil) != ok {
			t.Error(ms, e1, e2)
		}
	}
}

func TestScriptPosition(t *testing.T) {
	p, move := load(t, short)
	move("1")
	if s, e := p.Sample(); e != nil || s.Mono != 2*time.Millisecond || s.BootSession != "a" {
		t.Fatal("an omitted field keeps its earlier value", s, e)
	}
	if n, e := p.IdleSeconds(); e == nil {
		t.Fatal("a field that never appeared", n)
	}
	move("2")
	if v, e := p.Network(); e == nil {
		t.Fatal("null is not a value", v)
	}
	for _, n := range []string{"3", "-1", "x", ""} {
		move(n)
		if s, e := p.Sample(); e == nil {
			t.Errorf("position %q gave %v", n, s)
		}
		if !p.Now().IsZero() {
			t.Errorf("position %q has a time", n)
		}
	}
}

// Another process moves the script while one sample is being read.
func TestScriptMovesDuringSample(t *testing.T) {
	p, move := load(t, short)
	for from := range 2 {
		for step := range 4 {
			move(strconv.Itoa(from))
			n := 0
			p.between = func() {
				if n == step {
					move("2")
				}
				n++
			}
			s, e := p.Sample()
			if e != nil || s.Mono != time.Duration(from+1)*time.Millisecond || s.BootSession != "a" || s.Wall.Hour() != 22+from {
				t.Fatal(from, step, s, e)
			}
		}
	}
	p.between = nil
	if s, e := p.Sample(); e != nil || s.BootSession != "b" {
		t.Fatal(s, e)
	}
}

func TestScriptFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "script.json")
	if UseScript(path) == nil {
		t.Error("missing script")
	}
	for _, text := range []string{"", "{}", `{"samples":[]}`, `{"samples":[1]}`} {
		if e := os.WriteFile(path, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
		if UseScript(path) == nil {
			t.Errorf("accepted %q", bytes.TrimSpace([]byte(text)))
		}
	}
	if _, scripted := Default().(*script); scripted {
		t.Error("a refused script became active")
	}
}
