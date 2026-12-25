package groupcheck

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust/testdata/app"
)

func TestTiming(t *testing.T) {
	t.Parallel()
	l := setup(t, "plain")
	id := l.set.IDs["plain"]
	x, e := ReadTiming(l.Runs, l.Workspace, study, id, app.SHA(t, l.Runs, id))
	app.Must(t, e)
	var want struct{ Current, Next any }
	load(t, "timing-expected.json", &want)
	equal(t, "current", tree(t, x.Current), want.Current)
	equal(t, "next", tree(t, x.Next), want.Next)
	// Only what depends on the month of the late events differs.
	if !slices.Contains(x.Differs.Events, "a01-2025-01") || !slices.Contains(x.Differs.Events, "a01-2025-02") || slices.Contains(x.Differs.Events, "a01-2025-05") {
		t.Error(x.Differs.Events)
	}
	for k, flags := range x.Current.Cells {
		if slices.Contains(x.Differs.Cells, k) == slices.Equal(flags, x.Next.Cells[k]) {
			t.Error("difference", k)
		}
	}
	if _, e = ReadTiming(l.Runs, l.Workspace, study, id, strings.Repeat("0", 64)); !errors.Is(e, refs.ErrDigest) {
		t.Error(e)
	}
}

func TestTimingRefuses(t *testing.T) {
	t.Parallel()
	for name, x := range map[string]struct {
		file, old, next, field string
	}{
		"no window":       {"timing.json", `"pre": 2`, `"pre": null`, "timing.json"},
		"negative window": {"timing.json", `"post": 2`, `"post": -1`, "timing.json"},
		"endless window":  {"timing.json", `"post": 2`, `"post": 1000000000`, "timing.json"},
		"end of month":    {"timing.json", `"month_end_days": 3`, `"month_end_days": 40`, "timing.json"},
		"unknown member":  {"timing.json", `"window"`, `"note": 1, "window"`, "timing.json"},
		"date":            {"data/notices.csv", "n010100,a01,2025-01-31", "n010100,a01,2025-02-30", "data/notices.csv.n010100"},
		"no product":      {"data/notices.csv", "n010100,a01,", "n010100,,", "data/notices.csv.n010100"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runs := t.TempDir()
			id, sha := ran(t, runs, app.Case{Manifest: "s002", Files: edits{x.file: app.Swap(x.old, x.next)}})
			_, e := ReadTiming(runs, t.TempDir(), study, id, sha)
			refusal(t, name, e, "timing_invalid", x.field)
		})
	}
	runs := t.TempDir()
	id, sha := ran(t, runs, app.Case{Manifest: "s002", Files: edits{"data/notices.csv": app.Swap("n010108,", "n010100,")}})
	_, e := ReadTiming(runs, t.TempDir(), study, id, sha)
	refusal(t, "one id twice", e, "group_check_mismatch", "data/notices.csv.notice_id.n010100")
}

// With three days of doubt, the last three of a month are in doubt and not the one
// before them.
func TestTimingMonthEnd(t *testing.T) {
	t.Parallel()
	for day, late := range map[string]bool{"28": false, "29": true} {
		runs := t.TempDir()
		id, sha := ran(t, runs, app.Case{Manifest: "s002", Files: edits{"data/notices.csv": app.Swap("n020300,a02,2025-03-06", "n020300,a02,2025-03-"+day)}})
		x, e := ReadTiming(runs, t.TempDir(), study, id, sha)
		app.Must(t, e)
		if slices.Contains(x.Current.Cells["a02-2025-03"], Ambiguous) != late || slices.Contains(x.Differs.Cells, "a02-2025-03") != late {
			t.Error(day, x.Current.Cells["a02-2025-03"], x.Next.Cells["a02-2025-03"])
		}
	}
}
