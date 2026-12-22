//go:build nightsim

package hostprobe

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// script replays recorded samples. Every process that opened the same file
// follows the position in <file>.cursor, which the test driver replaces by
// renaming a new file over it.
type script struct {
	path    string
	samples []map[string]json.RawMessage
	between func() // tests move the cursor between two fields of one sample
}

var active Probe = host{}

func Default() Probe { return active }

// UseScript makes Default replay path. Call it before starting other work.
func UseScript(path string) error {
	raw, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	s := &script{path: path}
	doc := struct {
		Samples *[]map[string]json.RawMessage `json:"samples"`
	}{&s.samples}
	if e = json.Unmarshal(raw, &doc); e != nil {
		return e
	}
	if len(s.samples) == 0 {
		return errors.New("hostprobe: script without samples")
	}
	active = s
	return nil
}

func (s *script) position() (int, error) {
	raw, e := os.ReadFile(s.path + ".cursor")
	if errors.Is(e, fs.ErrNotExist) {
		return 0, nil
	}
	if e != nil {
		return 0, e
	}
	n, e := strconv.Atoi(strings.TrimSpace(string(raw)))
	if e != nil || n < 0 || n >= len(s.samples) {
		return 0, errors.New("hostprobe: script position out of range")
	}
	return n, nil
}

// at decodes the field at position n, or its latest earlier value.
func (s *script) at(n int, name string, v any) error {
	for ; n >= 0; n-- {
		if raw, ok := s.samples[n][name]; ok {
			if string(raw) == "null" && name != "sleep_wake" {
				break
			}
			if e := json.Unmarshal(raw, v); e != nil {
				return fmt.Errorf("hostprobe: script %s: %w", name, e)
			}
			return nil
		}
	}
	return fmt.Errorf("hostprobe: script has no %s", name)
}

func (s *script) read(name string, v any) error {
	n, e := s.position()
	if e != nil {
		return e
	}
	return s.at(n, name, v)
}

// Now has no error result. A zero time is before every deadline, so callers
// that decide anything use Sample instead.
func (s *script) Now() (t time.Time) {
	if s.read("wall", &t) != nil {
		return time.Time{}
	}
	return t.UTC()
}

func (s *script) Mono() (time.Duration, error) {
	var ms int64
	if e := s.read("mono_ms", &ms); e != nil {
		return 0, e
	}
	return span(ms)
}

// span refuses readings that a duration cannot hold. Multiplied first, they
// would wrap around to ordinary values.
func span(ms int64) (time.Duration, error) {
	if ms < 0 || ms > math.MaxInt64/int64(time.Millisecond) {
		return 0, errors.New("hostprobe: script mono_ms out of range")
	}
	return time.Duration(ms) * time.Millisecond, nil
}

func (s *script) BootSession() (id string, e error) {
	e = s.read("boot_session", &id)
	return
}

func (s *script) SleepWake() (Sleep, error) {
	var v Sleep
	e := s.read("sleep_wake", &v)
	return v, e
}

func (s *script) Network() (online bool, e error) {
	e = s.read("network", &online)
	return
}

func (s *script) IdleSeconds() (n int64, e error) {
	e = s.read("idle_seconds", &n)
	return
}

func (s *script) VolumeUUID(path string) (string, error) {
	var volumes map[string]string
	if e := s.read("volumes", &volumes); e != nil {
		return "", e
	}
	if id := volumes[path]; id != "" {
		return id, nil
	}
	return "", errors.New("hostprobe: script has no such volume")
}

func (s *script) Sample() (Sample, error) {
	var out Sample
	n, e := s.position()
	if e != nil {
		return out, e
	}
	var ms int64
	for _, f := range []struct {
		name string
		to   any
	}{{"wall", &out.Wall}, {"mono_ms", &ms}, {"boot_session", &out.BootSession}, {"sleep_wake", &out.Sleep}} {
		if e = s.at(n, f.name, f.to); e != nil {
			return Sample{}, e
		}
		if s.between != nil {
			s.between()
		}
	}
	out.Wall = out.Wall.UTC()
	if out.Mono, e = span(ms); e != nil {
		return Sample{}, e
	}
	return out, nil
}
