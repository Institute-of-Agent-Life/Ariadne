package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func formFocus(t *testing.T, fields, path string, n int) Write {
	t.Helper()
	w := edit("first", "base", 1)
	w.Editor.Surface = "judgment"
	w.Event.Surface = "judgment"
	w.Editor.Fields = nil
	must(t, json.Unmarshal([]byte(fields), &w.Editor.Fields))
	w.Editor.Focus = Focus{path, n, n, "none"}
	return w
}

// F4 揭露缺陷及成功對照。歷史資料直接發布為舊版檔案，不依賴新入口。
func TestHistoricalFocus(t *testing.T) {
	for _, tc := range []struct{ name, fields, field string }{
		{"array", `{"answers":[{"answer":"private","evidence":["r1"],"missing":["r2"]}]}`, "answers"},
		{"ambiguous", `{"answers/q/basis":"old","answers":{"q":{"basis":"other","value":"yes"}}}`, "answers/q/basis"},
		{"literal", `{"answers/q/basis":"old"}`, "answers/q/basis"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := formFocus(t, tc.fields, tc.field, 2)
			w.Editor.Focus.Start = 1
			w.Editor.Focus.Direction = "backward"
			s := fresh(t)
			w.Event.Study = t01
			v := Version{BPID: w.BPID, RequestID: w.RequestID, Study: t01, Version: 1, Breakpoint: w.Breakpoint, EventSHA256: payload(*w.Event)}
			v.SHA256 = v.digest()
			d := sessionPath(s, "breakpoints/bp")
			must(t, os.MkdirAll(d, 0700))
			must(t, os.WriteFile(filepath.Join(d, "v1.json"), marshal(t, v), 0600))
			e := *w.Event
			e.At = "2025-03-01T00:00:00Z"
			e.Seq = 1
			must(t, os.WriteFile(sessionPath(s, "activity.jsonl"), append(marshal(t, e), '\n'), 0600))
			_, err := s.ReadState()
			must(t, err)
			vs, err := s.ListBreakpoints()
			must(t, err)
			r, err := s.Restore()
			must(t, err)
			if len(vs) != 1 || !reflect.DeepEqual(vs[0], v) || r.FocusState != "out_of_range" || !reflect.DeepEqual(r.Editor, &w.Editor) {
				t.Error("legacy focus changed or treated as editable")
			}
			if _, _, err = fresh(t).WriteBreakpoint(w); !errors.Is(err, ErrInvalid) {
				t.Errorf("new ambiguous focus accepted: %v", err)
			}
			if tc.name == "array" {
				w.Editor.Focus = Focus{"answers", 0, 0, "none"}
			} else if tc.name == "literal" {
				w.Editor.Focus.Field = "answers~1q~1basis"
			} else {
				delete(w.Editor.Fields, tc.field)
			}
			put(t, fresh(t), w)
		})
	}
}

func TestFocusPaths(t *testing.T) {
	const answers = `{"answers":{"q":{"value":"yes","basis":"甲😀乙"},"other":{"basis":"x"}}}`
	const array = `{"changes":[{"id":"a","new":"abc"},{"id":"b","new":"def"}]}`
	for _, tc := range []struct {
		name, old, now, path string
		offset               int
		want                 string
	}{
		{"other-question", answers, `{"answers":{"q":{"value":"yes","basis":"甲😀乙"},"other":{"basis":"y"}}}`, "answers/q/basis", 3, "ok"},
		{"short", answers, `{"answers":{"q":{"basis":"😀"}}}`, "answers/q/basis", 2, "out_of_range"},
		{"removed", answers, `{"answers":{"q":{"value":"no"}}}`, "answers/q/basis", 2, "out_of_range"},
		{"escape", `{"answers":{"a/b~c":{"basis":"文章"}}}`, "", "answers/a~1b~0c/basis", 2, "ok"},
		{"array-change", array, `{"changes":[{"id":"a","new":"xyz"},{"id":"b","new":"def"}]}`, "changes/0/new", 2, "ok"},
		{"insert", array, `{"changes":[{"id":"c","new":"abc"},{"id":"a","new":"abc"},{"id":"b","new":"def"}]}`, "changes/0/new", 2, "out_of_range"},
		{"reorder", array, `{"changes":[{"id":"b","new":"def"},{"id":"a","new":"abc"}]}`, "changes/0/new", 2, "out_of_range"},
		{"array-sibling", array, `{"changes":[{"id":"a","new":"abc"},{"id":"b","new":"new"}]}`, "changes/0/new", 2, "out_of_range"},
		{"missing-evidence", `{"missing_evidence":["first","second"]}`, "", "missing_evidence/0", 2, "ok"},
		{"control", `{"flag":true}`, `{"flag":false}`, "flag", 0, "ok"},
		{"null", `{"flag":null}`, "", "flag", 0, "ok"},
		{"control-to-text", `{"flag":true}`, `{"flag":"text"}`, "flag", 0, "out_of_range"},
		{"object", answers, "", "answers/q", 0, "ok"},
		{"ambiguous-latest", answers, `{"answers/q/basis":"old","answers":{"q":{"basis":"new"}}}`, "answers/q/basis", 1, "out_of_range"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := formFocus(t, tc.old, tc.path, tc.offset)
			if tc.old == array {
				w.Editor.Surface = "proposal"
				w.Event.Surface = "proposal"
			}
			s := fresh(t)
			pinned(t, s, w)
			latest := w
			if tc.now != "" {
				latest = formFocus(t, tc.now, "other", 0)
				latest.Editor.Surface = w.Editor.Surface
				latest.Editor.Fields["other"] = json.RawMessage(`""`)
				latest.RequestID = "second"
				latest.BaseVersion = 1
				latest.Event = nil
				put(t, s, latest)
			}
			focusState(t, s, tc.want, w.Editor.Focus, latest)
		})
	}
}

// F4 揭露缺陷。每個拒絕例只修正焦點後重送。
func TestInvalidFocusPaths(t *testing.T) {
	for _, tc := range []struct {
		name, bad, good string
		at, valid       int
		direction       string
	}{
		{"missing", "a/2", "a/0", 1, 1, "none"},
		{"leading-zero", "a/00", "a/0", 1, 1, "none"},
		{"overflow", "a/0", "a/0", 2, 1, "none"},
		{"control", "n", "n", 1, 0, "none"},
		{"direction", "n", "n", 0, 0, "forward"},
		{"escape", "a~2", "a~02", 1, 1, "none"},
		{"slash", "/a/0", "a/0", 1, 1, "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			w := formFocus(t, `{"a":["😀"],"n":3,"a~2":"x"}`, tc.bad, tc.at)
			w.Editor.Focus.Direction = tc.direction
			if _, _, err := s.WriteBreakpoint(w); !errors.Is(err, ErrInvalid) {
				t.Errorf("invalid path accepted: %v", err)
			}
			w.Editor.Focus = Focus{tc.good, tc.valid, tc.valid, "none"}
			put(t, s, w)
		})
	}
}

// r14 F2 揭露缺陷。陣列項目或其子容器變更時不得沿用零位置控制焦點。
func TestArrayControlFocus(t *testing.T) {
	for _, tc := range []struct{ name, field, old, now, want string }{
		{"object-id", "changes/0", `[{"lever":"a","new":"A"}]`, `[{"lever":"b","new":"A"}]`, "out_of_range"},
		{"object-child", "changes/0", `[{"lever":"a","new":"A"}]`, `[{"lever":"a","new":"B"}]`, "out_of_range"},
		{"object-insert", "changes/0", `[{"lever":"a"}]`, `[{"lever":"b"},{"lever":"a"}]`, "out_of_range"},
		{"object-swap", "changes/0", `[{"lever":"a"},{"lever":"b"}]`, `[{"lever":"b"},{"lever":"a"}]`, "out_of_range"},
		{"array-id", "changes/0", `[[{"lever":"a","new":"A"}]]`, `[[{"lever":"b","new":"A"}]]`, "out_of_range"},
		{"array-child", "changes/0", `[["a","A"]]`, `[["a","B"]]`, "out_of_range"},
		{"array-insert", "changes/0", `[["a"]]`, `[["b"],["a"]]`, "out_of_range"},
		{"array-swap", "changes/0", `[["a"],["b"]]`, `[["b"],["a"]]`, "out_of_range"},
		{"object-member", "changes/0/new", `[{"new":{"id":"a"}}]`, `[{"new":{"id":"b"}}]`, "out_of_range"},
		{"array-member", "changes/0/new", `[{"new":[1]}]`, `[{"new":[2]}]`, "out_of_range"},
		{"text", "changes/0/new", `[{"lever":"a","new":"A"}]`, `[{"lever":"a","new":"B"}]`, "ok"},
		{"boolean", "changes/0/new", `[{"new":false}]`, `[{"new":true}]`, "ok"},
		{"number", "changes/0", `[1]`, `[2]`, "ok"},
		{"null", "changes/0", `[null]`, `[true]`, "ok"},
		{"no-array", "changes/item", `{"item":{"id":"a"}}`, `{"item":{"id":"b"}}`, "ok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			write := func(value string) Write {
				w := formFocus(t, `{"changes":`+value+`}`, tc.field, 0)
				w.Editor.Surface = "proposal"
				w.Event.Surface = "proposal"
				return w
			}
			first := write(tc.old)
			s := fresh(t)
			pinned(t, s, first)
			latest := write(tc.old)
			latest.RequestID = "same"
			latest.BaseVersion = 1
			latest.Event = nil
			put(t, s, latest)
			focusState(t, s, "ok", first.Editor.Focus, latest)
			latest = write(tc.now)
			latest.RequestID = "changed"
			latest.BaseVersion = 2
			latest.Event = nil
			put(t, s, latest)
			focusState(t, s, tc.want, first.Editor.Focus, latest)
		})
	}
}
