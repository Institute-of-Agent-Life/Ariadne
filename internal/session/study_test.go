package session

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// A real study and a synthetic one can have the same id. Neither sees the scene
// of the other, and a request id of one means nothing to the other.
func TestTwins(t *testing.T) {
	t.Parallel()
	synthetic := fresh(t)
	real := &Store{Workspace: synthetic.Workspace, Study: refs.Study{ID: "t01"}}
	before, err := real.ReadState()
	must(t, err)
	w := edit("a", "base", 1)
	v, ev, err := synthetic.WriteBreakpoint(w)
	must(t, err)
	post(t, synthetic, mark("m", 0))
	if v.Study != t01 || ev.Study != t01 {
		t.Fatal("not signed", v.Study, ev.Study)
	}
	if after, err := real.ReadState(); err != nil || !reflect.DeepEqual(after, before) {
		t.Fatal(after, err)
	}
	if list, err := real.ListBreakpoints(); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	if _, err = real.ReadBreakpoint("bp", 0); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	own, ev, err := real.WriteBreakpoint(w)
	must(t, err)
	if own.Version != 1 || own.Study != real.Study || ev.Seq != 1 || ev.Study != real.Study {
		t.Fatal(own, ev)
	}
	if log, err := synthetic.Events(); err != nil || len(log) != 2 || log[0].Study != t01 || log[1].Study != t01 {
		t.Fatal(log, err)
	}

	stray := event("stray", "open_study")
	stray.Study = real.Study
	if _, err = synthetic.Append(stray); !errors.Is(err, ErrInvalid) {
		t.Fatal("an event of the other study", err)
	}
	w = edit("b", "base", 2)
	w.Event.Study = real.Study
	if _, _, err = synthetic.WriteBreakpoint(w); !errors.Is(err, ErrInvalid) {
		t.Fatal("a draft with an event of the other study", err)
	}
	w.Event.Study = t01
	put(t, synthetic, w)
}

// The files say themselves whose they are. In the directory of another study, or
// without a study, they are damaged.
func TestStudyInFiles(t *testing.T) {
	t.Parallel()
	for name, x := range map[string]struct{ file, old, new string }{
		"event of the twin":      {"activity.jsonl", `"study":{"id":"t01","synthetic":true}`, `"study":{"id":"t01","synthetic":false}`},
		"event of another":       {"activity.jsonl", `"study":{"id":"t01","synthetic":true}`, `"study":{"id":"t02","synthetic":true}`},
		"event without one":      {"activity.jsonl", `,"study":{"id":"t01","synthetic":true}`, ``},
		"breakpoint of the twin": {"breakpoints/bp/v1.json", `"study":{"id":"t01","synthetic":true}`, `"study":{"id":"t01","synthetic":false}`},
		"breakpoint without one": {"breakpoints/bp/v1.json", `"study":{"id":"t01","synthetic":true},`, ``},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			w := edit("a", "base", 1)
			w.Event = nil
			v := put(t, s, w)
			post(t, s, event("open", "open_study"))
			file := filepath.Join(s.Workspace, "sessions/t01@synthetic", x.file)
			raw := data(t, file)
			changed := bytes.Replace(raw, []byte(x.old), []byte(x.new), 1)
			if bytes.Equal(changed, raw) {
				t.Fatal("nothing to change in", string(raw))
			}
			if x.file != "activity.jsonl" {
				// Everything else about the version is right.
				other := *v
				other.Study = refs.Study{ID: "t01"}
				if x.new == "" {
					other.Study = refs.Study{}
				}
				changed = bytes.Replace(changed, []byte(v.SHA256), []byte(other.digest()), 1)
			}
			must(t, os.WriteFile(file, changed, 0600))
			if _, err := s.ListBreakpoints(); !errors.Is(err, ErrDamaged) {
				t.Fatal(err)
			}
			if after := data(t, file); !bytes.Equal(after, changed) {
				t.Fatal("changed a damaged file")
			}
		})
	}
	t.Run("moved", func(t *testing.T) {
		t.Parallel()
		s := fresh(t)
		put(t, s, edit("a", "base", 1))
		must(t, os.Rename(filepath.Join(s.Workspace, "sessions/t01@synthetic"), filepath.Join(s.Workspace, "sessions/t01@real")))
		if _, err := (&Store{Workspace: s.Workspace, Study: refs.Study{ID: "t01"}}).ReadState(); !errors.Is(err, ErrDamaged) {
			t.Fatal(err)
		}
	})
	t.Run("repaired", func(t *testing.T) {
		t.Parallel()
		s := fresh(t)
		post(t, s, event("open", "open_study"))
		log := filepath.Join(s.Workspace, "sessions/t01@synthetic/activity.jsonl")
		must(t, os.WriteFile(log, append(data(t, log), `{"seq":2`...), 0600))
		events, err := s.Events()
		must(t, err)
		if len(events) != 2 || events[1].Type != "log_repaired" || events[1].Study != t01 {
			t.Fatal(events)
		}
		raw := data(t, log)
		at := bytes.LastIndex(raw, []byte("true"))
		must(t, os.WriteFile(log, append(append(raw[:at:at], "false"...), raw[at+4:]...), 0600))
		if _, err = s.Events(); !errors.Is(err, ErrDamaged) {
			t.Fatal(err)
		}
	})
}

// From a directory that is named by the id alone nobody can tell which of the
// two studies it is for, so none is opened beside it.
func TestOldDirectory(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"t01", "t02", "t02@other"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			must(t, os.MkdirAll(filepath.Join(s.Workspace, "sessions", name), 0700))
			_, read := s.ReadState()
			_, written := s.Append(event("open", "open_study"))
			for _, err := range []error{read, written} {
				if !errors.Is(err, ErrDamaged) || !strings.Contains(err.Error(), "sessions/"+name+" ") {
					t.Fatal(err)
				}
			}
			if _, err := os.Lstat(filepath.Join(s.Workspace, "sessions/t01@synthetic")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("left something behind", err)
			}
		})
	}
}
