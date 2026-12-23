package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func disk(t *testing.T, s *Store) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	must(t, filepath.WalkDir(s.Workspace, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), "._") {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			must(t, err)
			files[p] = []byte("link:" + target)
		} else if d.IsDir() {
			files[p] = nil
		} else {
			files[p] = data(t, p)
		}
		return nil
	}))
	return files
}
func unchanged(t *testing.T, s *Store, before map[string][]byte) {
	t.Helper()
	if !reflect.DeepEqual(before, disk(t, s)) {
		t.Error("operation changed files")
	}
}
func sessionPath(s *Store, p string) string {
	return filepath.Join(s.Workspace, "sessions", s.Study.Dir(), p)
}
func snapshotCopy(t *testing.T, s *Store) *Store {
	other := fresh(t)
	must(t, os.CopyFS(other.Workspace, os.DirFS(s.Workspace)))
	return other
}
func secondBP() Write {
	b := edit("b", "base", 1)
	b.BPID = "second"
	b.Event.Pos.Breakpoint = new("second")
	return b
}
func exercise(s *Store, op string, n int) error {
	switch op {
	case "state":
		_, e := s.ReadState()
		return e
	case "restore":
		_, e := s.Restore()
		return e
	case "list":
		_, e := s.ListBreakpoints()
		return e
	case "read":
		_, e := s.ReadBreakpoint("bp", 0)
		return e
	case "write":
		_, _, e := s.WriteBreakpoint(edit("new", "base", n+1))
		return e
	case "append":
		e := mark("mark", 0)
		e.Pos.Version = n
		_, err := s.Append(e)
		return err
	case "open":
		_, err := s.Append(event("open", "open_study"))
		return err
	}
	panic("unknown operation")
}
func expectDamaged(t *testing.T, s *Store, op string, n int) {
	t.Helper()
	before := disk(t, s)
	if err := exercise(s, op, n); !errors.Is(err, ErrDamaged) {
		t.Errorf("%s accepted inconsistent history or returned wrong error: %v", op, err)
	}
	unchanged(t, s, before)
}

// F1 揭露缺陷。Restore 對缺少目標版本或目錄的
// 原有拒絕另作保護案例。每個操作先在未改動的副本上跑成功對照。
func TestHistoryIntegrity(t *testing.T) {
	for _, damage := range []string{"last", "all", "directory", "log", "empty", "place", "filters"} {
		t.Run(damage, func(t *testing.T) {
			t.Parallel()
			base := fresh(t)
			put(t, base, edit("first", "base", 1))
			put(t, base, edit("last", "base", 2))
			ops := []string{"state", "restore", "list", "read", "write", "append"}
			if damage == "log" || damage == "empty" {
				ops = append(ops, "open")
			}
			for _, op := range ops {
				t.Run(op, func(t *testing.T) {
					must(t, exercise(snapshotCopy(t, base), op, 2))
					s := snapshotCopy(t, base)
					dir := sessionPath(s, "breakpoints/bp")
					log := sessionPath(s, "activity.jsonl")
					move := func(p string) { must(t, os.Rename(p, filepath.Join(t.TempDir(), "moved"))) }
					switch damage {
					case "all":
						move(filepath.Join(dir, "v1.json"))
						fallthrough
					case "last":
						move(filepath.Join(dir, "v2.json"))
					case "directory":
						move(dir)
					case "log":
						move(log)
					case "empty":
						must(t, os.Truncate(log, 0))
					case "place", "filters":
						rows := bytes.Split(data(t, log), []byte("\n"))
						var e Event
						must(t, json.Unmarshal(rows[0], &e))
						if damage == "place" {
							e.Pos.Place = testPlace("other")
						} else {
							e.Pos.Filters["kept"] = json.RawMessage("false")
						}
						if !e.valid(t01) {
							t.Fatal("mutation must remain a valid event")
						}
						rows[0] = marshal(t, e)
						must(t, os.WriteFile(log, bytes.Join(rows, []byte("\n")), 0600))
					}
					expectDamaged(t, s, op, 2)
				})
			}
		})
	}
}

// F1 揭露缺陷。舊序號不得被重新佔用，亦不得因失去完整一行重新綁定。
func TestMissingVersionReuse(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	put(t, s, edit("old", "base", 1))
	must(t, os.Rename(sessionPath(s, "breakpoints/bp/v1.json"), filepath.Join(t.TempDir(), "lost")))
	expectDamaged(t, s, "write", 0)
	must(t, exercise(fresh(t), "write", 0))
}

// F1 揭露缺陷。非目標斷點損壞也必須阻止修復或對帳，完整副本為成功對照。
func TestOverviewIntegrity(t *testing.T) {
	for _, kind := range []string{"non-target", "last-line", "pending-and-missing", "torn-and-missing"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			base := fresh(t)
			put(t, base, edit("a", "base", 1))
			b := secondBP()
			if kind == "pending-and-missing" {
				workers(t, base, operation{Write: &b, Kill: "published"})
			} else {
				put(t, base, b)
			}
			for _, op := range []string{"state", "restore", "list"} {
				t.Run(op, func(t *testing.T) {
					must(t, exercise(snapshotCopy(t, base), op, 1))
					s := snapshotCopy(t, base)
					log := sessionPath(s, "activity.jsonl")
					raw := data(t, log)
					switch kind {
					case "non-target":
						raw = bytes.Replace(raw, []byte(`"kept":true`), []byte(`"kept":false`), 1)
					case "last-line":
						raw = raw[:bytes.IndexByte(raw, '\n')+1]
					case "pending-and-missing", "torn-and-missing":
						must(t, os.Rename(sessionPath(s, "breakpoints/bp/v1.json"), filepath.Join(t.TempDir(), "moved")))
						if kind == "torn-and-missing" {
							raw = append(raw, `{"seq":`...)
						}
					}
					must(t, os.WriteFile(log, raw, 0600))
					expectDamaged(t, s, op, 1)
				})
			}
		})
	}
}

// F2 揭露缺陷 published/at。seq 與 appended/at 為保護案例，未修改者為成功對照。
func TestPendingIntegrity(t *testing.T) {
	for _, stage := range []string{"published", "appended"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			base := fresh(t)
			w := edit("old", "base", 1)
			workers(t, base, operation{Write: &w, Kill: stage})
			var p []pending
			must(t, json.Unmarshal(data(t, sessionPath(base, "pending.json")), &p))
			for _, field := range []string{"at", "seq", "unchanged"} {
				t.Run(field, func(t *testing.T) {
					s := snapshotCopy(t, base)
					path := sessionPath(s, "pending.json")
					if field == "unchanged" {
						op := operation{Write: &w}
						res := workers(t, s, op, op)
						log, err := s.Events()
						must(t, err)
						if len(log) != 1 || !reflect.DeepEqual(log[0], p[0].Event) || !reflect.DeepEqual(res[0].Event, &log[0]) || !reflect.DeepEqual(res[0], res[1]) {
							t.Fatal("lost or duplicated original snapshot")
						}
						if _, err = os.Stat(path); !os.IsNotExist(err) {
							t.Fatal("pending remains")
						}
						return
					}
					changed := p[0]
					if field == "at" {
						changed.Event.At = "2024-06-18T00:00:00Z"
					} else {
						changed.Event.Seq++
					}
					must(t, os.WriteFile(path, marshal(t, []pending{changed}), 0600))
					expectDamaged(t, s, "state", 1)
				})
			}
		})
	}
}

// F1 成功對照。首次使用及沒有附帶事件的版本均允許沒有日誌。
func TestUnattachedWithoutLog(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	must(t, exercise(s, "state", 0))
	w := edit("draft", "base", 1)
	w.Event = nil
	put(t, s, w)
	if err := os.Remove(sessionPath(s, "activity.jsonl")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	vs, e := s.ListBreakpoints()
	must(t, e)
	if len(vs) != 1 || vs[0].RequestID != "draft" {
		t.Fatal("lost standalone")
	}
	must(t, exercise(s, "open", 1))
}
