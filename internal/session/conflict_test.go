package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// F3 揭露缺陷。逐欄核對被拒版本，拒絕重送不得新增正式版本、事件或副本。
func checkRejected(t *testing.T, s *Store, w Write, latest *Version, first *Conflict, wantLog []Event) {
	t.Helper()
	state, err := s.ReadState()
	must(t, err)
	log, err := s.Events()
	must(t, err)
	if !reflect.DeepEqual(log, wantLog) {
		t.Error("first rejection changed journal")
	}
	d := sessionPath(s, "breakpoints/bp/conflicts")
	if _, err := os.Stat(filepath.Join(d, "1.json")); err != nil {
		t.Error("missing copy on first rejection")
	}
	before := disk(t, s)
	for i := 0; i < 3; i++ {
		c := first
		if i > 0 {
			_, _, err := s.WriteBreakpoint(w)
			c = collision(t, err)
		}
		if c == nil || !reflect.DeepEqual(c.Latest, latest) || !reflect.DeepEqual(c.Mark, state.Mark) || c.MarkVersion != state.MarkVersion || c.ClassesVersion != state.ClassesVersion {
			t.Error("missing Latest or control state")
		}
	}
	current, err := s.ReadBreakpoint(w.BPID, 0)
	must(t, err)
	after, err := s.Events()
	must(t, err)
	if !reflect.DeepEqual(current, latest) || !reflect.DeepEqual(log, after) {
		t.Error("conflict changed version or events")
	}
	unchanged(t, s, before)
	var got Version
	raw, err := os.ReadFile(filepath.Join(d, "1.json"))
	if err != nil {
		t.Fatal("rejected breakpoint missing")
	}
	must(t, json.Unmarshal(raw, &got))
	want := Version{BPID: w.BPID, RequestID: w.RequestID, Study: t01, Version: w.BaseVersion + 1, Breakpoint: w.Breakpoint}
	if w.Event != nil {
		ev := *w.Event
		ev.Study = t01
		want.EventSHA256 = payload(ev)
	}
	want.SHA256 = want.digest()
	if !reflect.DeepEqual(got, want) {
		t.Fatal("wrong conflict snapshot")
	}
	absent(t, filepath.Join(d, "2.json"))
}

func TestRejectedDrafts(t *testing.T) {
	t.Run("request", func(t *testing.T) {
		t.Parallel()
		s := fresh(t)
		a, b := edit("same", "base", 1), edit("same", "base", 1)
		b.Editor.Fields["text"] = json.RawMessage(`"other"`)
		res := workers(t, s, operation{Write: &a}, operation{Write: &b})
		if res[0].Conflict != nil {
			res[0], res[1] = res[1], res[0]
			a, b = b, a
		}
		if res[0].Version == nil || res[1].Conflict == nil || !reflect.DeepEqual(res[0].Version.Breakpoint, a.Breakpoint) {
			t.Fatal("missing unique winner")
		}
		if put(t, s, a).Version != 1 {
			t.Fatal("retry")
		}
		checkRejected(t, s, b, res[0].Version, res[1].Conflict, []Event{*res[0].Event})
	})
	t.Run("mark", func(t *testing.T) {
		t.Parallel()
		s := fresh(t)
		latest := put(t, s, edit("saved", "base", 1))
		current := mark("m", 0)
		workers(t, s, operation{Event: &current})
		w := edit("new", "base", 2)
		w.Editor.Fields["text"] = json.RawMessage(`"new"`)
		m := mark("new", 0)
		m.Pos = w.Event.Pos
		w.Event = &m
		log, err := s.Events()
		must(t, err)
		c := workers(t, s, operation{Write: &w})[0].Conflict
		checkRejected(t, s, w, latest, c, log)
		w.Event.MarkBase = new(int64(2))
		put(t, s, w)
	})
	t.Run("refreshed-base", func(t *testing.T) {
		t.Parallel()
		s := fresh(t)
		a := edit("a", "base", 1)
		put(t, s, a)
		latest := put(t, s, edit("b", "base", 2))
		w := edit("a", "base", 3)
		w.Editor.Fields["text"] = json.RawMessage(`"updated"`)
		log, err := s.Events()
		must(t, err)
		_, _, err = s.WriteBreakpoint(w)
		checkRejected(t, s, w, latest, collision(t, err), log)
		w.RequestID = "new"
		w.Event.RequestID = w.RequestID
		put(t, s, w)
	})
	// 保護案例及成功對照。分類事件只能獨立追加。
	t.Run("classes", func(t *testing.T) {
		t.Parallel()
		s := fresh(t)
		put(t, s, edit("saved", "base", 1))
		e := event("new", "classes_set")
		e.Classes = Classes{"edit": Browse}
		e.ClassesBase = new(int64)
		w := edit("new", "base", 2)
		w.Event = &e
		before := disk(t, s)
		if _, _, err := s.WriteBreakpoint(w); !errors.Is(err, ErrInvalid) {
			t.Fatalf("attached classes: %v", err)
		}
		unchanged(t, s, before)
		saved := post(t, s, e)
		e.RequestID = "later"
		_, err := s.Append(e)
		if collision(t, err).ClassesVersion != saved.Seq {
			t.Fatal("missing classes version")
		}
		e.ClassesBase = &saved.Seq
		post(t, s, e)
		absent(t, sessionPath(s, "breakpoints/bp/conflicts"))
	})
}

// F3 保護案例。已發布的重新關聯版本即使以較舊基準重送，也照原版本核對。
func TestRelinkRequestBeforeBase(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	put(t, s, edit("a", "base", 1))
	w := edit("relink", "base", 2)
	w.Relinks = &Relink{Version: 1, By: "researcher", At: "2025-03-01T00:00:00Z"}
	v := put(t, s, w)
	w.BaseVersion = 0
	if retry := put(t, s, w); !reflect.DeepEqual(retry, v) {
		t.Fatal("false conflict on relink retry")
	}
	absent(t, sessionPath(s, "breakpoints/bp/conflicts"))
}

// r14 F1 揭露缺陷。只有正文改變才新增副本，首次的版本號與摘要不得重寫。
func TestConflictIdentity(t *testing.T) {
	for _, mode := range []string{"standalone", "attached", "event-only", "concurrent"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			w := edit("same", "base", 1)
			if mode == "standalone" {
				w.Event = nil
			}
			latest := put(t, s, w)
			log, err := s.Events()
			must(t, err)
			w.Editor.Fields = map[string]json.RawMessage{"text": json.RawMessage(`"second"`)}
			reject := func(w Write) {
				t.Helper()
				_, _, err := s.WriteBreakpoint(w)
				if !reflect.DeepEqual(collision(t, err).Latest, latest) {
					t.Fatal("wrong latest")
				}
			}
			d := sessionPath(s, "breakpoints/bp/conflicts")
			check := func(n string, version int) {
				t.Helper()
				var got Version
				must(t, json.Unmarshal(data(t, filepath.Join(d, n)), &got))
				if got.Version != version || got.SHA256 != got.digest() || got.RequestID != w.RequestID || !reflect.DeepEqual(got.Breakpoint, w.Breakpoint) {
					t.Fatal("wrong copy", n)
				}
			}
			reject(w)
			check("1.json", 1)
			first := disk(t, s)
			if mode == "event-only" {
				w.Event.Pos.Filters["kept"] = json.RawMessage("false")
			} else {
				w.BaseVersion = 1
			}
			if mode == "concurrent" {
				op := operation{Write: &w}
				for _, r := range workers(t, s, op, op) {
					if r.Conflict == nil || !reflect.DeepEqual(r.Conflict.Latest, latest) {
						t.Fatal("concurrent conflict")
					}
				}
			} else {
				reject(w)
				reject(w)
			}
			if _, err := os.Stat(filepath.Join(d, "2.json")); !os.IsNotExist(err) {
				t.Error("same rejected body created a second copy")
			}
			unchanged(t, s, first)
			w.Editor.Fields["text"] = json.RawMessage(`"third"`)
			reject(w)
			reject(w)
			check("2.json", w.BaseVersion+1)
			second := disk(t, s)
			delete(second, filepath.Join(d, "2.json"))
			if !reflect.DeepEqual(first, second) {
				t.Error("unexpected change outside second copy")
			}
			after, err := s.Events()
			must(t, err)
			if !reflect.DeepEqual(log, after) {
				t.Fatal("journal changed")
			}
		})
	}
}

// r14 F1 揭露缺陷。對帳先保留未發布的 v2，當次過期請求仍只留這一份。
func TestPendingConflictIdentity(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	latest := put(t, s, edit("initial", "base", 1))
	w := edit("retry", "base", 2)
	workers(t, s, operation{Write: &w, Kill: "before-rename"})
	d := sessionPath(s, "breakpoints/bp")
	original := data(t, filepath.Join(d, ".tmp-v2.json"))
	w.BaseVersion = 0
	w.Event = nil
	for range 2 {
		_, _, err := s.WriteBreakpoint(w)
		if !reflect.DeepEqual(collision(t, err).Latest, latest) {
			t.Fatal("wrong latest after recovery")
		}
		if !reflect.DeepEqual(data(t, filepath.Join(d, "conflicts/1.json")), original) {
			t.Fatal("pending copy changed")
		}
		absent(t, filepath.Join(d, "conflicts/2.json"))
	}
	absent(t, sessionPath(s, "pending.json"))
	log, err := s.Events()
	must(t, err)
	if len(log) != 1 || log[0].RequestID != "initial" {
		t.Fatal("unpublished event committed")
	}
	w.BaseVersion = 1
	put(t, s, w)
}
