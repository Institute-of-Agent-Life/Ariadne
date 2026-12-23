package session

import (
	"bytes"
	"errors"
	"fmt"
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

// The files say themselves whose they are. In the directory of another study,
// without a study, or with one that does not say its kind, they are damaged.
func TestStudyInFiles(t *testing.T) {
	t.Parallel()
	for _, synthetic := range []bool{true, false} {
		own := refs.Study{ID: "t01", Synthetic: synthetic}
		said := fmt.Sprintf(`"study":{"id":"t01","synthetic":%t}`, synthetic)
		for name, x := range map[string]struct{ old, new string }{
			"whole":        {said, said},
			"twin":         {said, fmt.Sprintf(`"study":{"id":"t01","synthetic":%t}`, !synthetic)},
			"another":      {said, strings.Replace(said, "t01", "t02", 1)},
			"without one":  {said, ""},
			"without kind": {said, `"study":{"id":"t01"}`},
			"null kind":    {said, `"study":{"id":"t01","synthetic":null}`},
		} {
			for _, kept := range []string{"activity.jsonl", "breakpoints/bp/v1.json"} {
				t.Run(fmt.Sprint(own.Dir(), "/", name, "/", filepath.Dir(kept)), func(t *testing.T) {
					t.Parallel()
					s := fresh(t)
					s.Study = own
					w := edit("a", "base", 1)
					w.Event = nil
					v := put(t, s, w)
					post(t, s, event("open", "open_study"))
					file := filepath.Join(s.Workspace, "sessions", own.Dir(), kept)
					raw := data(t, file)
					if bytes.Count(raw, []byte(x.old)) != 1 {
						t.Fatal(string(raw))
					}
					changed := bytes.Replace(raw, []byte(x.old), []byte(x.new), 1)
					changed = bytes.Replace(changed, []byte(",,"), []byte(","), 1)
					changed = bytes.Replace(changed, []byte(",}"), []byte("}"), 1)
					others := map[string]refs.Study{"twin": {ID: "t01", Synthetic: !synthetic}, "another": {ID: "t02", Synthetic: synthetic}, "without one": {}}
					if other, ok := others[name]; ok && kept != "activity.jsonl" {
						// Everything else about the version is right.
						y := *v
						y.Study = other
						changed = bytes.Replace(changed, []byte(v.SHA256), []byte(y.digest()), 1)
					}
					must(t, os.WriteFile(file, changed, 0600))
					if _, err := s.ListBreakpoints(); name == "whole" && err != nil || name != "whole" && !errors.Is(err, ErrDamaged) {
						t.Fatal(err)
					}
					if after := data(t, file); !bytes.Equal(after, changed) {
						t.Fatal("changed a damaged file")
					}
				})
			}
		}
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
