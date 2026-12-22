package session

import (
	"cmp"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

type gap struct {
	Scenario string `json:"scenario"`
	Step     int    `json:"step"`
	Item     string `json:"item"`
	Missing  string `json:"missing"`
	Owner    string `json:"owner"`
}
type gaps []gap

func (g *gaps) add(id string, n int, item, missing, owner string) {
	*g = append(*g, gap{id, n, item, missing, owner})
}

// This inventory is intentionally independent of the replay dispatch. Its
// indices refer to input steps, including waits and rejected submissions.
func expectedGaps() gaps {
	var want gaps
	for id, ops := range map[string]string{
		"v327-browse-twice":            "edit mark_set edit close reopen view close reopen view close reopen",
		"v325-edit-browse-hint":        "edit view close external.work_complete reopen edit external.suggest switch switch switch",
		"v327-start-edit":              "edit mark_set edit close reopen edit edit close reopen",
		"two-todos-one-breakpoint":     "edit todo_create todo_create mark_set discuss_send todo_done edit close reopen todo_done close reopen",
		"changed-condition-old-todo":   "edit todo_create mark_set mark_change todo_done discuss_send edit close reopen",
		"cancel-while-editing":         "edit mark_set edit mark_cancel close reopen switch",
		"switch-drafts":                "edit edit edit switch switch switch switch close reopen",
		"flush-before-mark":            "edit wait edit mark_set close reopen",
		"input-after-mark":             "edit mark_set edit close reopen",
		"todo-done-before-rebind":      "edit todo_create todo_create mark_set todo_done mark_change edit close reopen",
		"rebind-before-todo-done":      "edit todo_create todo_create mark_set mark_change todo_done todo_done edit close reopen",
		"two-windows-one-base":         "edit edit mark_set mark_set close reopen",
		"zero-base-after-cancel":       "edit edit mark_set mark_cancel mark_set close reopen",
		"discussion-releases":          "edit mark_set assert discuss_send assert close reopen switch",
		"classes-both-values":          "edit mark_set classes_set discuss_send classes_set discuss_send close reopen",
		"edit-as-browse-elsewhere":     "edit classes_set edit close reopen",
		"draft-preserves-edit":         "discuss_send edit discuss_draft close reopen",
		"draft-as-research":            "discuss_send edit classes_set discuss_draft close reopen",
		"reread-other-message":         "discuss_send external.reply mark_set discuss_read close reopen",
		"same-text-two-marks":          "discuss_send external.reply discuss_read mark_set discuss_send external.reply discuss_read mark_set discuss_read close reopen",
		"cursor-zoom-only":             "edit cursor close reopen edit",
		"v329-discussion-switch":       "edit assert discuss_send assert view close reopen switch switch switch external.suggest external.reply switch switch switch",
		"v329-pinned-edit":             "edit mark_set discuss_send view close reopen switch",
		"hint-keeps-position":          "edit mark_set view external.suggest assert close reopen",
		"reread-keeps-last-discussion": "edit discuss_send external.reply discuss_send discuss_read close reopen",
	} {
		first := true
		for i, op := range strings.Fields(ops) {
			want.add(id, i+1, op, "desktop replay", "P05-E")
			switch op {
			case "discuss_send":
				item := "message"
				if first {
					item = "create discussion"
					first = false
				}
				want.add(id, i+1, item, "discussion endpoint", "P05-C")
			case "external.suggest":
				want.add(id, i+1, "pan", "reminder UI", "P05-D")
				want.add(id, i+1, "scroll", "reminder UI", "P05-D")
				fallthrough
			case "external.reply", "external.work_complete":
				want.add(id, i+1, op, "real job event", "P05-C")
			}
		}
	}
	for id, n := range map[string]int{"discussion-releases": 5, "v329-discussion-switch": 4} {
		for _, item := range []string{"cleaning", "mainline", "pending", "decisions"} {
			want.add(id, n, item, "R01.34 decision snapshot", "P05-B")
		}
	}
	want.add("v325-edit-browse-hint", 9, "changes", "changes query", "P05-C")
	return want
}
func checkGaps(t *testing.T, got gaps) {
	var ui struct {
		Synthetic bool `json:"synthetic"`
		Ops       map[string]struct {
			TestID string `json:"testid"`
			Action string `json:"action"`
		} `json:"ops"`
		External map[string]string `json:"external"`
	}
	must(t, fs.Decode(data(t, samples+"/ui-steps.json"), &ui))
	if !ui.Synthetic {
		t.Fatal("UI fixture")
	}
	for _, g := range got {
		if g.Owner != "P05-E" {
			continue
		}
		op, kind, _ := strings.Cut(g.Item, ".")
		if d := ui.Ops[op]; d.TestID == "" || d.Action == "" || op == "external" && ui.External[kind] == "" {
			t.Fatal("missing UI op", g.Item)
		}
	}
	// Include operations defined by the UI table even if no script uses them.
	want := expectedGaps()
	for i, k := range strings.Fields("assert classes_set close cursor decide discuss_draft discuss_read discuss_send edit external leave mark_cancel mark_change mark_set open_study reopen run_request switch todo_create todo_done view wait external.reply external.suggest external.work_complete") {
		want.add("ui-steps.json", i+1, k, "desktop action", "P05-E")
	}
	var ops, extras []string
	for op := range ui.Ops {
		ops = append(ops, op)
	}
	for k := range ui.External {
		extras = append(extras, "external."+k)
	}
	slices.Sort(ops)
	slices.Sort(extras)
	for i, op := range append(ops, extras...) {
		got.add("ui-steps.json", i+1, op, "desktop action", "P05-E")
	}
	sortGaps := func(g gaps) {
		slices.SortFunc(g, func(a, b gap) int {
			return cmp.Or(cmp.Compare(a.Scenario, b.Scenario), cmp.Compare(a.Step, b.Step), cmp.Compare(a.Item, b.Item), cmp.Compare(a.Owner, b.Owner))
		})
	}
	sortGaps(want)
	sortGaps(got)
	b, err := json.Marshal(got)
	must(t, err)
	t.Logf("pending-integration=%s", b)
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("integration inventory mismatch want %d got %d", len(want), len(got))
	}
	t.Log("pending-integration-count", len(got))
}
