package session

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func viewWith(key string, raw json.RawMessage) Event {
	e := event("view", "view")
	e.Pos = position("base", 0)
	e.Pos.Breakpoint = nil
	e.Pos.Filters = map[string]json.RawMessage{key: raw}
	return e
}

// F6 揭露缺陷。0xff 在 JSON 字串內，單純 json.Valid 無法偵測。
// JSON 語法錯誤原本會拒絕（保護案例），但首次呼叫會留下檔案。
// 成功對照為重開後以有效值重送同一請求。
func TestRawInput(t *testing.T) {
	for _, field := range []string{"filters", "attached-filters", "target", "fields"} {
		for _, bad := range []string{"utf8", "json"} {
			t.Run(field+"/"+bad, func(t *testing.T) {
				t.Parallel()
				raw := json.RawMessage{'"', 0xff, '"'}
				if bad == "json" {
					raw = json.RawMessage(`"unfinished`)
				}
				submit := func(s *Store, value json.RawMessage) error {
					if field == "filters" {
						_, err := s.Append(viewWith("branch", value))
						return err
					}
					w := edit("draft", "base", 1)
					if field == "attached-filters" {
						w.Event.Pos.Filters["branch"] = value
					} else if field == "target" {
						w.Editor.Target = value
					} else {
						w.Editor.Fields["text"] = value
					}
					_, _, err := s.WriteBreakpoint(w)
					return err
				}
				for _, existing := range []bool{false, true} {
					s := fresh(t)
					if existing {
						post(t, s, event("o", "open_study"))
					}
					before := disk(t, s)
					if err := submit(s, raw); !errors.Is(err, ErrInvalid) {
						t.Errorf("%s accepted %s: %v", field, bad, err)
					}
					unchanged(t, s, before)
					reopened := &Store{Workspace: s.Workspace, Study: s.Study}
					log, err := reopened.Events()
					if err != nil || len(log) != map[bool]int{false: 0, true: 1}[existing] {
						t.Errorf("%s reopened journal: %v", field, err)
					}
					if _, err = reopened.ListBreakpoints(); err != nil {
						t.Errorf("%s reopened versions: %v", field, err)
					}
					if err = submit(reopened, json.RawMessage(`"valid"`)); err != nil {
						t.Errorf("valid retry: %v", err)
					}
				}
			})
		}
	}
}

// F6 揭露缺陷與成功對照。只變更違規的鍵或值。
func TestFilterPolicy(t *testing.T) {
	const sentinel = "SENTINEL"
	maxText := strings.Repeat("字", 64)
	list := func(n int) string { return "[" + strings.Repeat(`"v",`, n-1) + `"SENTINEL"]` }
	for _, tc := range []struct{ name, key, bad, goodKey, good string }{
		{"draft", "draft", `"SENTINEL"`, "unit", `"SENTINEL"`},
		{"text", "text", `["SENTINEL"]`, "branch", `["SENTINEL"]`},
		{"note", "note", `"SENTINEL"`, "run", `"SENTINEL"`},
		{"comment", "comment", `"SENTINEL"`, "product", `"SENTINEL"`},
		{"query", "query", `"SENTINEL"`, "kind", `"SENTINEL"`},
		{"object", "product", `{"draft":{"text":"SENTINEL"}}`, "product", `"SENTINEL"`},
		{"nested", "run", `[["SENTINEL"]]`, "run", `["SENTINEL"]`},
		{"long", "rule", `"` + maxText + `字"`, "rule", `"` + maxText + `"`},
		{"space", "unit", `"SENTINEL x"`, "unit", `"SENTINELx"`},
		{"newline", "time", `["SENTINEL\nx"]`, "time", `["SENTINELx"]`},
		{"comma", "status", `"SENTINEL,"`, "status", `"SENTINEL"`},
		{"stop", "kind", `"SENTINEL。"`, "kind", `"SENTINEL"`},
		{"empty", "unit", `""`, "unit", `"x"`},
		{"many", "branch", list(51), "branch", list(50)},
		{"null", "run", `null`, "run", `"x"`},
		{"nonstring", "rule", `[1]`, "rule", `["1"]`},
		{"bool", "kept", `"true"`, "kept", `true`},
		{"flag", "in_sample", `1`, "in_sample", `false`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			post(t, s, event("o", "open_study"))
			before := disk(t, s)
			_, err := s.Append(viewWith(tc.key, json.RawMessage(tc.bad)))
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("accepted forbidden filter %s: %v", tc.name, err)
			}
			if err != nil && strings.Contains(err.Error(), sentinel) {
				t.Error("filter value in error")
			}
			if strings.Contains(string(data(t, sessionPath(s, "activity.jsonl"))), sentinel) {
				t.Error("filter value in journal")
			}
			unchanged(t, s, before)
			control := fresh(t)
			post(t, control, event("o", "open_study"))
			e := viewWith(tc.goodKey, json.RawMessage(tc.good))
			post(t, control, e)
			state, err := control.ReadState()
			must(t, err)
			if !reflect.DeepEqual(state.LastView.Pos.Filters, e.Pos.Filters) {
				t.Error("legal filter changed")
			}
		})
	}
}
