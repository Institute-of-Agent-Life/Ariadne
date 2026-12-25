package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func replaceBytes(t *testing.T, b []byte, from, to string) []byte {
	t.Helper()
	if !bytes.Contains(b, []byte(from)) {
		t.Fatal("missing fixture key")
	}
	return bytes.Replace(b, []byte(from), []byte(to), 1)
}

func checkJSONError(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("expected %v, got %T", want, err)
	}
	if err != nil && strings.Contains(err.Error(), "哨兵") {
		t.Error("value leaked in error")
	}
}

// r14 F3 揭露缺陷。重複名稱直接放入原始值，不能先轉成 map。
// 成功對照保留大小寫不同的題目及不同物件中的同名欄位。
func TestRawMemberIdentity(t *testing.T) {
	const answers = `{"q":{"basis":"乙乙"},"Q":{"basis":"丙丙"}}`
	const target = `{"id":"r1"}`
	for _, tc := range []struct{ name, good, bad string }{
		{"basis", answers, `{"q":{"basis":"甲","basis":"乙乙"},"Q":{"basis":"丙丙"}}`},
		{"question", answers, `{"q":{"basis":"甲"},"q":{"basis":"乙乙"},"Q":{"basis":"丙丙"}}`},
		{"escaped", answers, `{"q":{"b\u0061sis":"甲","basis":"乙乙"},"Q":{"basis":"丙丙"}}`},
		{"target", target, `{"id":"哨兵","id":"r1"}`},
		{"unfocused", `{"part":2}`, `{"part":1,"part":2}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			makeWrite := func(raw string) Write {
				w := edit("first", "base", 1)
				w.Editor.Surface = "judgment"
				w.Event.Surface = "judgment"
				w.Editor.Focus = Focus{"answers/q/basis", 2, 2, "none"}
				w.Editor.Target = json.RawMessage(target)
				w.Editor.Fields = map[string]json.RawMessage{"answers": json.RawMessage(answers)}
				if tc.name == "target" {
					w.Editor.Target = json.RawMessage(raw)
				} else if tc.name == "unfocused" {
					w.Editor.Fields["extra"] = json.RawMessage(raw)
				} else {
					w.Editor.Fields["answers"] = json.RawMessage(raw)
				}
				return w
			}
			for _, route := range []string{"attached", "standalone"} {
				t.Run(route, func(t *testing.T) {
					s := fresh(t)
					before := disk(t, s)
					w := makeWrite(tc.bad)
					if route == "standalone" {
						w.Event = nil
					}
					_, _, err := s.WriteBreakpoint(w)
					checkJSONError(t, err, ErrInvalid)
					unchanged(t, s, before)
					good := makeWrite(tc.good)
					if route == "standalone" {
						good.Event = nil
					}
					control := fresh(t)
					put(t, control, good)
					if route == "standalone" {
						post(t, control, *makeWrite(tc.good).Event)
					}
					r, err := control.Restore()
					must(t, err)
					if r.FocusState != "ok" || !reflect.DeepEqual(r.Editor, &good.Editor) {
						t.Fatal("case-sensitive control lost")
					}
				})
			}
			t.Run("history", func(t *testing.T) {
				s := fresh(t)
				v := put(t, s, makeWrite(tc.good))
				file := sessionPath(s, "breakpoints/bp/v1.json")
				original := data(t, file)
				raw := replaceBytes(t, original, tc.good, tc.bad)
				unsigned := replaceBytes(t, raw, v.SHA256, "")
				raw = replaceBytes(t, raw, v.SHA256, fs.Hash(unsigned))
				must(t, os.WriteFile(file, raw, 0600))
				before := disk(t, s)
				got, err := s.ReadBreakpoint("bp", 1)
				must(t, err)
				want := makeWrite(tc.bad)
				if !reflect.DeepEqual(got.Editor, want.Editor) {
					t.Fatal("lost historical raw JSON")
				}
				r, err := s.Restore()
				must(t, err)
				state := "out_of_range"
				if tc.name == "unfocused" {
					state = "ok"
				}
				if r.FocusState != state || !reflect.DeepEqual(r.Editor, &want.Editor) {
					t.Errorf("duplicate %s history focus_state=%s", tc.name, r.FocusState)
				}
				unchanged(t, s, before)
				must(t, os.WriteFile(file, original, 0600))
				r, err = s.Restore()
				must(t, err)
				if r.FocusState != "ok" {
					t.Fatal("clean history failed")
				}
			})
		})
	}
}

// r14 F3 揭露缺陷。直接在已發布的位元組中插入隱藏欄位，或只換鍵的大小寫。
// 保留半行，證明結構錯誤在任何修復、對帳或清理之前被攔下。
func TestStoredMemberIdentity(t *testing.T) {
	for _, kind := range []string{"journal", "version", "fields", "fields-name", "filters", "conflict", "pending", "repair"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			base := fresh(t)
			w := edit("a", "base", 1)
			file, key := "breakpoints/bp/v1.json", "request_id"
			run := func(s *Store) error { _, err := s.ReadState(); return err }
			switch kind {
			case "journal":
				post(t, base, viewWith("kept", json.RawMessage("true")))
				file, key = "activity.jsonl", "sample"
			case "version":
				put(t, base, w)
			case "fields-name":
				put(t, base, w)
				key = "fields"
			case "filters":
				post(t, base, viewWith("kept", json.RawMessage("true")))
				file, key = "activity.jsonl", "kept"
			case "fields":
				put(t, base, w)
				key = "text"
			case "conflict":
				put(t, base, w)
				rejected := edit("reject", "base", 1)
				_, _, err := base.WriteBreakpoint(rejected)
				collision(t, err)
				file = "breakpoints/bp/conflicts/1.json"
				run = func(s *Store) error { _, _, err := s.WriteBreakpoint(w); return err }
			case "pending":
				workers(t, base, operation{Write: &w, Kill: "published"})
				file, key = "pending.json", "path"
			case "repair":
				put(t, base, w)
				tearLog(t, base)
				workers(t, base, operation{Event: new(event("open", "open_study")), Kill: "truncated"})
				file = "repair.json"
			}
			good := data(t, sessionPath(base, file))
			tearLog(t, base)
			for _, mode := range []string{"duplicate", "case", "alias-first"} {
				if (kind == "fields" || kind == "filters") && mode != "duplicate" || kind != "journal" && mode == "alias-first" {
					continue
				}
				t.Run(mode, func(t *testing.T) {
					s := snapshotCopy(t, base)
					name := sessionPath(s, file)
					original := data(t, name)
					token := `"` + key + `":`
					changed := `"` + strings.ToUpper(key) + `":`
					if mode != "case" {
						if mode == "duplicate" {
							changed = token
						}
						if kind == "journal" {
							changed += `["哨兵"],`
						} else if kind == "fields-name" {
							changed += `{"text":"哨兵"},`
						} else {
							changed += `"哨兵",`
						}
						changed += token
					}
					bad := replaceBytes(t, good, token, changed)
					bad = append(bad, original[len(good):]...)
					must(t, os.WriteFile(name, bad, 0600))
					before := disk(t, s)
					checkJSONError(t, run(s), ErrDamaged)
					unchanged(t, s, before)
					control := snapshotCopy(t, base)
					must(t, run(control))
				})
			}
		})
	}
}

// A window can spell what it sends again in another way. That is the same request, and
// one that says something else is not.
func TestSameWordsSpelledAgain(t *testing.T) {
	t.Parallel()
	s := fresh(t)
	spelled := func(text, branch string) Write {
		w := edit("a", "base", 1)
		w.Editor.Fields["text"] = json.RawMessage(text)
		w.Event.Pos.Filters["branch"] = json.RawMessage(branch)
		return w
	}
	first := put(t, s, spelled(`"base"`, `["base"]`))
	before := disk(t, s)
	again, _, err := s.WriteBreakpoint(spelled(`"b\u0061se"`, ` [ "b\u0061se" ] `))
	must(t, err)
	if !reflect.DeepEqual(again, first) {
		t.Fatal(again)
	}
	unchanged(t, s, before)
	for _, w := range []Write{spelled(`"bass"`, `["base"]`), spelled(`"base"`, `["bass"]`)} {
		_, _, err := s.WriteBreakpoint(w)
		collision(t, err)
	}
	// Nor is a draft that only moved the caret an edit because of its spelling.
	moved := spelled(`"b\u0061se"`, `["base"]`)
	moved.RequestID, moved.Event.RequestID, moved.BaseVersion = "moved", "moved", 1
	moved.Event.Type, moved.Event.Surface, moved.Event.Pos.Version = "cursor", "", 2
	moved.Editor.Target = json.RawMessage(`"\u00721"`)
	moved.Editor.Focus.Start, moved.Editor.Focus.End = 0, 0
	put(t, s, moved)
	if r, err := s.Restore(); err != nil || r.FocusState != "ok" || r.Editor.Focus != moved.Editor.Focus {
		t.Fatal(r, err)
	}
	seen := viewWith("branch", []byte(`["base"]`))
	one := post(t, s, seen)
	seen.Pos.Filters["branch"] = json.RawMessage(`["b\u0061se"]`)
	if two := post(t, s, seen); two.Seq != one.Seq {
		t.Fatal(two)
	}
	seen.Pos.Filters["branch"] = json.RawMessage(`["bass"]`)
	_, err = s.Append(seen)
	collision(t, err)
}

// r14 F3 保護案例。篩選原始值不能藉重複鍵繞過允許清單。
func TestRepeatedFilterMembers(t *testing.T) {
	for _, route := range []string{"append", "attached", "replay"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			const bad = `{"x":"哨兵","x":true}`
			s := fresh(t)
			if route == "replay" {
				post(t, s, viewWith("kept", []byte("true")))
				file := sessionPath(s, "activity.jsonl")
				raw := data(t, file)
				must(t, os.WriteFile(file, replaceBytes(t, raw, `"kept":true`, `"kept":`+bad), 0600))
				before := disk(t, s)
				_, err := s.ReadState()
				checkJSONError(t, err, ErrDamaged)
				unchanged(t, s, before)
				must(t, os.WriteFile(file, raw, 0600))
				_, err = s.ReadState()
				must(t, err)
				return
			}
			submit := func(raw string) error {
				if route == "append" {
					_, err := s.Append(viewWith("kept", []byte(raw)))
					return err
				}
				w := edit("a", "base", 1)
				w.Event.Pos.Filters["kept"] = json.RawMessage(raw)
				_, _, err := s.WriteBreakpoint(w)
				return err
			}
			before := disk(t, s)
			checkJSONError(t, submit(bad), ErrInvalid)
			unchanged(t, s, before)
			must(t, submit("true"))
		})
	}
}
