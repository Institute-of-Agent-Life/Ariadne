package session

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func formVersion(id, kind string, n int) Write {
	w := edit(id, "base", n)
	switch kind {
	case "form":
		w.Event.Surface = "proposal"
		w.Editor.Surface = "proposal"
		w.Editor.Fields = map[string]json.RawMessage{"reason": json.RawMessage(`"a"`), "purpose": json.RawMessage(`"b"`)}
		w.Editor.Focus.Field = "reason"
	case "draft":
		w.Kind = "discussion"
		w.Event.Surface = ""
		w.Event.Type = "discuss_draft"
		w.Event.Pos.Discussion = &Discussion{TaskID: "thread"}
		w.Editor.Surface = "discussion"
		w.Editor.Focus.Field = "draft"
		w.Editor.Fields = map[string]json.RawMessage{"draft": json.RawMessage(`"a"`)}
	case "anchor":
		w.Anchors = []Anchor{{Run: "run1", RunSHA256: w.Place.RunSHA256, Record: "r1", RecordSHA256: strings.Repeat("a", 64), Text: "ab", End: 2}}
	}
	return w
}

// F3 揭露缺陷與成功對照。只改指定欄位，兩條提交路徑使用同一快照。
func TestCursorContent(t *testing.T) {
	for _, kind := range []string{"body", "form", "draft", "target", "anchor", "place", "no-base"} {
		for _, route := range []string{"attached", "separate"} {
			for _, bad := range []bool{false, true} {
				label := "control"
				if bad {
					label = "reject"
				}
				t.Run(kind+"/"+route+"/"+label, func(t *testing.T) {
					t.Parallel()
					s := fresh(t)
					n := 2
					m := mark("m", 0)
					if kind == "no-base" && bad {
						n = 1
						m.Pos.Breakpoint = nil
						m.Pos.Version = 0
					} else {
						first := formVersion("first", kind, 1)
						put(t, s, first)
						m.Pos = first.Event.Pos
					}
					post(t, s, m)
					w := formVersion("cursor", kind, n)
					w.Event.Type = "cursor"
					w.Event.Surface = ""
					w.Editor.Focus.Start = 0
					w.Editor.Focus.End = 0
					w.Viewport.Zoom = 2
					w.Event.Pos.Viewport = w.Viewport
					w.Selection = &Selection{Pieces: []Piece{{"run1", "r1", 0, 1}}}
					w.EventsSeq = 25
					w.Event.Pos.Filters["kept"] = json.RawMessage("false")
					if bad {
						switch kind {
						case "body":
							w.Editor.Fields["text"] = json.RawMessage(`"另稿"`)
						case "form":
							w.Editor.Fields["purpose"] = json.RawMessage(`"c"`)
						case "draft":
							w.Editor.Fields["draft"] = json.RawMessage(`"b"`)
						case "target":
							w.Editor.Target = json.RawMessage(`"r2"`)
						case "anchor":
							w.Anchors[0].Caret = 1
						case "place":
							w.Place = testPlace("other")
							w.Event.Pos.Place = w.Place
						}
					}
					ev := *w.Event
					if route == "separate" {
						w.Event = nil
						put(t, s, w)
					}
					state, err := s.ReadState()
					must(t, err)
					before := disk(t, s)
					if route == "separate" {
						_, err = s.Append(ev)
					} else {
						_, _, err = s.WriteBreakpoint(w)
					}
					if bad {
						if !errors.Is(err, ErrInvalid) {
							t.Errorf("cursor accepted %s via %s: %v", kind, route, err)
						}
						unchanged(t, s, before)
						after, e := s.ReadState()
						must(t, e)
						if !reflect.DeepEqual(state, after) {
							t.Error("cursor changed state")
						}
						return
					}
					must(t, err)
					r, err := s.Restore()
					must(t, err)
					if r.Target.Rule != "mark" || r.Editor.Focus != w.Editor.Focus || !reflect.DeepEqual(r.Selection, w.Selection) || r.Target.Pos.Viewport != w.Viewport || !reflect.DeepEqual(r.Target.Pos.Filters, ev.Pos.Filters) {
						t.Fatal("legal cursor not restored")
					}
				})
			}
		}
	}
}

// F4 透過 JSON 觀察基準行為，缺少欄位與可落筆結果分別核對。
func focusState(t *testing.T, s *Store, want string, focus Focus, latest Write) {
	t.Helper()
	r, err := s.Restore()
	must(t, err)
	var wire struct {
		State string `json:"focus_state"`
	}
	must(t, json.Unmarshal(marshal(t, r), &wire))
	if r.Target.Rule != "mark" || r.Editor == nil || r.Editor.Focus != focus || !reflect.DeepEqual(r.Editor.Fields, latest.Editor.Fields) || r.LatestVersion != latest.BaseVersion+1 {
		t.Fatal("lost history or latest text")
	}
	if wire.State != want {
		t.Errorf("focus_state=%q want %s", wire.State, want)
	}
}
func pinned(t *testing.T, s *Store, w Write) {
	put(t, s, w)
	m := mark("m", 0)
	m.Condition = &Condition{Kind: "pinned"}
	m.Pos = w.Event.Pos
	post(t, s, m)
}

// F4 揭露缺陷。正常長度與同目標為成功對照。
func TestRestoreFocus(t *testing.T) {
	for _, mode := range []string{"short", "empty", "different", "both", "missing-field", "ok"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			kind := "body"
			if mode == "missing-field" {
				kind = "form"
			}
			first := formVersion("first", kind, 1)
			field := first.Editor.Focus.Field
			first.Editor.Fields[field] = json.RawMessage(`"abcd"`)
			first.Editor.Focus = Focus{field, 4, 4, "none"}
			pinned(t, s, first)
			w := formVersion("other", kind, 2)
			w.Event = nil
			w.Editor.Fields[field] = json.RawMessage(`"甲乙丙丁"`)
			want := "ok"
			switch mode {
			case "short", "both":
				w.Editor.Fields[field] = json.RawMessage(`"甲乙"`)
				want = "out_of_range"
			case "empty":
				w.Editor.Fields[field] = json.RawMessage(`""`)
				w.Editor.Focus = Focus{field, 0, 0, "none"}
				want = "out_of_range"
			case "missing-field":
				delete(w.Editor.Fields, field)
				w.Editor.Focus.Field = "purpose"
				want = "out_of_range"
			}
			if mode == "different" || mode == "both" {
				w.Editor.Target = json.RawMessage(`"r2"`)
				want = "target_changed"
			}
			if res := workers(t, s, operation{Write: &w})[0]; res.Version == nil {
				t.Fatal("other window failed")
			}
			focusState(t, &Store{Workspace: s.Workspace, Study: s.Study}, want, first.Editor.Focus, w)
		})
	}
}

// F4 揭露缺陷。目標不變為成功對照，同時檢查第三、四版。
func TestThreeFocusTargets(t *testing.T) {
	for _, change := range []bool{false, true} {
		name := "control"
		if change {
			name = "changed"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			pinned(t, s, edit("a", "base", 1))
			second := edit("b", "base", 2)
			second.Event = nil
			want := "ok"
			if change {
				second.Editor.Target = json.RawMessage(`"r2"`)
				want = "target_changed"
			}
			put(t, s, second)
			third := edit("c", "base", 3)
			third.Event.Type = "cursor"
			third.Event.Surface = ""
			third.Editor.Target = second.Editor.Target
			third.Editor.Focus = Focus{"text", 0, 0, "none"}
			put(t, s, third)
			focusState(t, s, want, third.Editor.Focus, third)
			fourth := edit("d", "base", 4)
			fourth.Event = nil
			fourth.Editor.Fields["text"] = json.RawMessage(`"足夠長"`)
			put(t, s, fourth)
			focusState(t, s, want, third.Editor.Focus, fourth)
		})
	}
}

// F4 揭露缺陷。相同編輯面連續兩版為成功對照。
func TestFixedEditor(t *testing.T) {
	for _, kind := range []string{"form", "draft"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			pinned(t, s, edit("a", "base", 1))
			w := formVersion("b", kind, 2)
			before := disk(t, s)
			_, _, err := s.WriteBreakpoint(w)
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("accepted changed surface %s: %v", kind, err)
			}
			unchanged(t, s, before)
			control := fresh(t)
			pinned(t, control, formVersion("a", kind, 1))
			put(t, control, w)
		})
	}
}

// F3 揭露缺陷。空白研究也不能因首次 cursor 留下任何資料。
func TestCursorFirstWrite(t *testing.T) {
	for _, route := range []string{"attached", "separate"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			before := disk(t, s)
			w := edit("first", "base", 1)
			w.Event.Type = "cursor"
			w.Event.Surface = ""
			var err error
			if route == "attached" {
				_, _, err = s.WriteBreakpoint(w)
			} else {
				_, err = s.Append(*w.Event)
			}
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("cursor without a predecessor: %v", err)
			}
			unchanged(t, s, before)
			put(t, fresh(t), edit("first", "base", 1))
		})
	}
}
