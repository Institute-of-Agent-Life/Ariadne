package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func tearLog(t *testing.T, s *Store) {
	t.Helper()
	f, err := os.OpenFile(sessionPath(s, "activity.jsonl"), os.O_APPEND|os.O_WRONLY, 0600)
	must(t, err)
	_, err = f.WriteString(`{"seq":`)
	must(t, err)
	must(t, f.Close())
}

func absent(t *testing.T, file string) {
	t.Helper()
	if _, err := os.Lstat(file); !os.IsNotExist(err) {
		t.Fatalf("unexpected %s: %v", filepath.Base(file), err)
	}
}

// F1 揭露缺陷。即使包含可清除的暫存檔，拒絕前也不能截尾或清理。
// 同一份現場只移除非法項後，作為成功對照。
func TestCleanupPreflight(t *testing.T) {
	for _, kind := range []string{"temp-dir", "temp-link", "conflict-file", "unknown", "repair-dir", "conflict-link", "version-link"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			base := fresh(t)
			put(t, base, edit("a", "base", 1))
			tearLog(t, base)
			for _, op := range []string{"state", "restore", "list", "write", "append"} {
				t.Run(op, func(t *testing.T) {
					s := snapshotCopy(t, base)
					dir := sessionPath(s, "breakpoints/bp")
					temp := sessionPath(s, ".tmp-pending.json")
					must(t, os.WriteFile(temp, []byte("partial"), 0600))
					bad := filepath.Join(dir, ".tmp-v2.json")
					switch kind {
					case "temp-dir":
						must(t, os.Mkdir(bad, 0700))
					case "temp-link", "version-link":
						if kind == "version-link" {
							bad = filepath.Join(dir, "v2.json")
						}
						must(t, os.Symlink("v1.json", bad))
					case "conflict-file":
						bad = filepath.Join(dir, "conflicts")
						must(t, os.WriteFile(bad, []byte("bad"), 0600))
					case "unknown", "conflict-link":
						d := filepath.Join(dir, "conflicts")
						must(t, os.Mkdir(d, 0700))
						if kind == "unknown" {
							bad = filepath.Join(d, "unexpected")
							must(t, os.WriteFile(bad, nil, 0600))
						} else {
							bad = filepath.Join(d, "1.json")
							must(t, os.Symlink("../v1.json", bad))
						}
					case "repair-dir":
						bad = sessionPath(s, ".tmp-repair.json")
						must(t, os.Mkdir(bad, 0700))
					}
					expectDamaged(t, s, op, 1)
					must(t, os.Remove(bad))
					must(t, exercise(s, op, 1))
					absent(t, temp)
					log, err := s.Events()
					must(t, err)
					if len(log) < 2 || log[1].Type != "log_repaired" {
						t.Fatal("missing repair")
					}
				})
			}
		})
	}
}

// F1 揭露缺陷。核對所有副本，包含與第一份命中之後的副本。
func TestConflictPreflight(t *testing.T) {
	for _, kind := range []string{"pending", "pending-later", "stale", "current", "hole"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			w := edit("new", "base", 1)
			pendingWrite := kind == "pending" || kind == "pending-later"
			if pendingWrite {
				workers(t, s, operation{Write: &w, Kill: "before-rename"})
			} else {
				put(t, s, edit("saved", "base", 1))
				if kind == "current" {
					w = edit("new", "base", 2)
				}
			}
			tearLog(t, s)
			dir := sessionPath(s, "breakpoints/bp")
			temp := filepath.Join(dir, ".tmp-v1.json")
			if !pendingWrite {
				must(t, os.WriteFile(temp, []byte("partial"), 0600))
			}
			d := filepath.Join(dir, "conflicts")
			must(t, os.Mkdir(d, 0700))
			first := filepath.Join(d, "1.json")
			valid := data(t, temp)
			if !pendingWrite {
				valid = data(t, filepath.Join(dir, "v1.json"))
			}
			bad := first
			if kind == "pending-later" {
				must(t, os.WriteFile(first, valid, 0600))
				bad = filepath.Join(d, "2.json")
			}
			if kind == "hole" {
				bad = filepath.Join(d, "2.json")
				must(t, os.WriteFile(bad, valid, 0600))
			} else {
				must(t, os.WriteFile(bad, []byte("{"), 0600))
			}
			run := func() error {
				if pendingWrite {
					_, err := s.ReadState()
					return err
				}
				_, _, err := s.WriteBreakpoint(w)
				return err
			}
			before := disk(t, s)
			if err := run(); !errors.Is(err, ErrDamaged) {
				t.Errorf("accepted malformed conflict history: %v", err)
			}
			unchanged(t, s, before)
			if kind == "pending-later" || kind == "hole" {
				must(t, os.Remove(bad))
			}
			must(t, os.WriteFile(first, valid, 0600))
			err := run()
			if pendingWrite || kind == "current" {
				must(t, err)
				absent(t, filepath.Join(d, "2.json"))
			} else {
				collision(t, err)
			}
			absent(t, temp)
			log, err := s.Events()
			must(t, err)
			idx := 1
			if pendingWrite {
				idx = 0
			}
			if len(log) <= idx || log[idx].Type != "log_repaired" {
				t.Fatal("repair missing after valid conflict")
			}
		})
	}
}

func tornStudy(t *testing.T, withPending bool) (*Store, Event) {
	t.Helper()
	s := fresh(t)
	w := edit("a", "base", 1)
	var original Event
	if withPending {
		workers(t, s, operation{Write: &w, Kill: "published"})
		var p []pending
		must(t, json.Unmarshal(data(t, sessionPath(s, "pending.json")), &p))
		original = p[0].Event
	} else {
		_, ev, err := s.WriteBreakpoint(w)
		must(t, err)
		original = *ev
	}
	tearLog(t, s)
	return s, original
}

// F2 揭露缺陷。用 SIGKILL 再次中斷修復，同一現場的一次完成為成功對照。
func TestRepairRestart(t *testing.T) {
	for _, mode := range []string{"pending", "plain"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			base, original := tornStudy(t, mode == "pending")
			next := event("resume", "open_study")
			finish := func(t *testing.T, s *Store) []Event {
				t.Helper()
				a := workers(t, s, operation{Event: &next}, operation{Event: &next})
				if !reflect.DeepEqual(a[0], a[1]) {
					t.Fatal("retry mismatch")
				}
				log, err := s.Events()
				must(t, err)
				if len(log) != 3 || !reflect.DeepEqual(log[0], original) || log[1].Type != "log_repaired" || log[1].Seq != 2 || log[2].Seq != 3 || log[2].RequestID != next.RequestID {
					t.Fatalf("expected original, log_repaired, resume; got %d events", len(log))
				}
				for _, n := range []string{"repair.json", ".tmp-repair.json", "pending.json"} {
					absent(t, sessionPath(s, n))
				}
				return log
			}
			control := finish(t, snapshotCopy(t, base))
			phases := []string{"repair-writing", "repair-before-rename", "repair-published", "truncated", "repaired"}
			if mode == "pending" {
				phases = append(phases, "pending-appended", "pending-cleared", "torn-again")
			}
			for _, phase := range phases {
				t.Run(phase, func(t *testing.T) {
					t.Parallel()
					s := snapshotCopy(t, base)
					kill := phase
					if phase == "torn-again" {
						kill = "pending-appended"
					}
					workers(t, s, operation{Event: &next, Kill: kill})
					if phase == "torn-again" {
						tearLog(t, s)
					}
					var marker struct {
						ID string `json:"request_id"`
					}
					if phase == "repair-writing" || phase == "repair-before-rename" {
						b := data(t, sessionPath(s, ".tmp-repair.json"))
						if len(b) == 0 || json.Valid(b) != (phase == "repair-before-rename") {
							t.Fatal("wrong marker interrupt")
						}
					} else {
						raw, err := os.ReadFile(sessionPath(s, "repair.json"))
						if err != nil {
							t.Error("durable repair marker missing")
						} else {
							must(t, json.Unmarshal(raw, &marker))
							if marker.ID == "" {
								t.Error("missing repair request id")
							}
						}
					}
					got := finish(t, s)
					if marker.ID != "" && got[1].RequestID != marker.ID {
						t.Fatal("replaced repair identity")
					}
					// Independent controls allocate their own repair ID. A durable ID
					// must already have matched the exact one observed above.
					got[1].RequestID = control[1].RequestID
					got[1].At = control[1].At
					got[2].At = control[2].At
					if !reflect.DeepEqual(got, control) {
						t.Fatal("repair sequence changed")
					}
				})
			}
		})
	}
}

// F2 保護案例。標記被改時只讀拒絕，還原後即使末行完整也要補修復事件。
func TestRepairTamper(t *testing.T) {
	t.Parallel()
	s, _ := tornStudy(t, false)
	next := event("next", "open_study")
	workers(t, s, operation{Event: &next, Kill: "truncated"})
	file := sessionPath(s, "repair.json")
	raw := data(t, file)
	var marker map[string]string
	must(t, json.Unmarshal(raw, &marker))
	id := marker["request_id"]
	marker["request_id"] = "other"
	must(t, os.WriteFile(file, marshal(t, marker), 0600))
	expectDamaged(t, s, "state", 1)
	must(t, os.WriteFile(file, raw, 0600))
	log, err := s.Events()
	must(t, err)
	if len(log) != 2 || log[1].Type != "log_repaired" || log[1].RequestID != id {
		t.Fatal("lost marker")
	}
	absent(t, file)
}
