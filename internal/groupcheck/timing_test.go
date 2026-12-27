package groupcheck

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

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

// What the study declares and nobody observed is missing and does not drop out of
// sight, and nothing is compared with it.
func TestTimingUnobserved(t *testing.T) {
	t.Parallel()
	without := func(text string) func([]byte) []byte {
		return func(b []byte) []byte {
			lines := slices.DeleteFunc(strings.SplitAfter(string(b), "\n"), func(line string) bool { return strings.Contains(line, text) })
			return []byte(strings.Join(lines, ""))
		}
	}
	read := func(files edits) (*Timing, error) {
		runs := t.TempDir()
		id, sha := ran(t, runs, app.Case{Manifest: "s002", Files: files})
		return ReadTiming(runs, t.TempDir(), study, id, sha)
	}
	drop := func(text string) edits {
		return edits{"data/panel.csv": without(text), "data/bulletins.csv": without(text)}
	}
	const months = `"range": [
      "2025-01",
      "2025-08"
    ]`
	whole, e := read(nil)
	app.Must(t, e)
	if whole.OutsideRange != 0 {
		t.Error("outside", whole.OutsideRange)
	}
	for _, text := range []string{"-2025-01", "-2025-08", "a12-2025"} {
		x, e := read(drop(text))
		app.Must(t, e)
		for i, a := range []Assignment{x.Current, x.Next} {
			b := []Assignment{whole.Current, whole.Next}[i]
			if len(a.Cells) != 96 || !slices.Equal(sorted(a.Cells), sorted(b.Cells)) || !slices.Equal(sorted(a.Events), sorted(b.Events)) {
				t.Fatal(text, len(a.Cells), len(a.Events))
			}
			for k, flags := range a.Cells {
				want := slices.Clone(b.Cells[k])
				if strings.Contains(k, text) && !slices.Contains(want, Missing) {
					want = append(want, Missing)
				}
				if !slices.Equal(flags, want) {
					t.Error(text, k, flags, want)
				}
			}
			for k, event := range a.Events {
				// Only a product that was observed in the whole window is a control.
				want := slices.DeleteFunc(slices.Clone(b.Events[k].Controls), func(p string) bool {
					if text == "a12-2025" {
						return p == "a12"
					}
					month, e := time.Parse("2006-01", k[len(k)-7:])
					gone, bad := time.Parse("-2006-01", text)
					app.Must(t, errors.Join(e, bad))
					return max(monthOf(month)-monthOf(gone), monthOf(gone)-monthOf(month)) <= 2
				})
				if !slices.Equal(event.Controls, want) || (event.Status == NoSupport) != (len(want) == 0) {
					t.Error(text, k, event, want)
				}
			}
		}
	}
	x, e := read(drop("-2025-08"))
	app.Must(t, e)
	if flags := x.Current.Cells["a05-2025-08"]; !slices.Equal(flags, []string{Treated, Missing}) {
		t.Error("an event in a month that nobody observed", flags)
	}
	x, e = read(edits{"audit.json": app.Swap(months, `"range": ["1925-09","2025-08"]`)})
	app.Must(t, e)
	if len(x.Current.Cells) != 12*1200 {
		t.Error("as many months as there may be", len(x.Current.Cells))
	}
	// Without a range of months there is only what was observed.
	files := drop("-2025-08")
	files["audit.json"] = app.Swap(months, `"range": []`)
	x, e = read(files)
	app.Must(t, e)
	if _, ok := x.Current.Cells["a05-2025-08"]; ok || len(x.Current.Cells) != 84 {
		t.Error("months out of nowhere", len(x.Current.Cells))
	}
	for name, bad := range map[string]string{"the wrong way round": `"range": ["2025-08","2025-01"]`, "no month": `"range": ["2025-01","2025-13"]`, "without end": `"range": ["0001-01","9999-12"]`, "a month too many": `"range": ["1925-08","2025-08"]`} {
		_, e = read(edits{"audit.json": app.Swap(months, bad)})
		refusal(t, name, e, "timing_invalid", "audit.json.time.range")
	}
}

// The months that a study declares are all that it compares. What was observed in
// others is counted, and an event there still reaches into them.
func TestTimingRange(t *testing.T) {
	t.Parallel()
	read := func(files edits) *Timing {
		runs := t.TempDir()
		id, sha := ran(t, runs, app.Case{Manifest: "s002", Files: files})
		x, e := ReadTiming(runs, t.TempDir(), study, id, sha)
		app.Must(t, e)
		return x
	}
	const months = `"range": [
      "2025-01",
      "2025-08"
    ]`
	short := app.Swap(months, `"range": ["2025-02","2025-07"]`)
	whole, x := read(nil), read(edits{"audit.json": short})
	month := func(k string) string { return k[len(k)-7:] }
	in := func(k string) bool { return "2025-02" <= month(k) && month(k) <= "2025-07" }
	outside := 0
	for k, flags := range whole.Current.Cells {
		if !in(k) && !slices.Contains(flags, Missing) {
			outside++
		}
	}
	if x.OutsideRange != outside || outside < 20 {
		t.Error("units outside the range", x.OutsideRange, outside)
	}
	for i, a := range []Assignment{x.Current, x.Next} {
		b := []Assignment{whole.Current, whole.Next}[i]
		if len(a.Cells) != 72 || !slices.Equal(sorted(a.Events), sorted(b.Events)) {
			t.Fatal(len(a.Cells), sorted(a.Events))
		}
		for k, flags := range a.Cells {
			if !in(k) || !slices.Equal(flags, b.Cells[k]) {
				t.Error(k, flags, b.Cells[k])
			}
		}
		fewer := 0
		for k, event := range a.Events {
			at, e := time.Parse("2006-01", month(k))
			app.Must(t, e)
			product, window := k[:len(k)-8], []string{}
			for m := -2; m <= 2; m++ {
				window = append(window, at.AddDate(0, m, 0).Format("-2006-01"))
			}
			seen := 0
			for _, m := range window {
				if in(m) && !slices.Contains(b.Cells[product+m], Missing) {
					seen++
				}
			}
			want := slices.DeleteFunc(slices.Clone(b.Events[k].Controls), func(string) bool { return slices.ContainsFunc(window, func(m string) bool { return !in(m) }) })
			if event.Observations != seen || !slices.Equal(event.Controls, want) || (event.Status == NoSupport) != (len(want) == 0) {
				t.Error(k, event, seen, want)
			}
			if len(want) < len(b.Events[k].Controls) {
				fewer++
			}
		}
		if fewer != 4 {
			t.Error("events that lost their comparison", fewer)
		}
	}
	// A run can have observed nothing at all.
	const end = `    print("N=",len(frame))` + "\n"
	nothing := app.Swap(end, `    f = OUT/"product_month.csv"; f.write_text(f.read_text().splitlines(True)[0])`+"\n"+end)
	x = read(edits{"scripts/pipeline.py": nothing})
	for _, a := range []Assignment{x.Current, x.Next} {
		for k, flags := range a.Cells {
			if !slices.Contains(flags, Missing) {
				t.Error(k, flags)
			}
		}
		if len(a.Cells) != 96 || len(a.Events) != 18 {
			t.Error(len(a.Cells), len(a.Events))
		}
	}
	x = read(edits{"scripts/pipeline.py": nothing, "audit.json": app.Swap(months, `"range": []`)})
	if len(x.Current.Cells) != 0 || len(x.Current.Events) != 18 || x.OutsideRange != 0 {
		t.Error("cells of no month", len(x.Current.Cells))
	}
	// Months that were observed are no more than those that can be declared.
	since := func(month string) func([]byte) []byte {
		return app.Swap(end, `    f = OUT/"product_month.csv"; f.write_text(f.read_text().replace(",2025-01,",",`+month+`,",1))`+"\n"+end)
	}
	if x = read(edits{"scripts/pipeline.py": since("1925-09"), "audit.json": app.Swap(months, `"range": []`)}); len(x.Current.Cells) != 12*1200 {
		t.Error("as many months as there may be", len(x.Current.Cells))
	}
	if x = read(edits{"scripts/pipeline.py": since("1925-08")}); len(x.Current.Cells) != 96 || x.OutsideRange != 1 {
		t.Error("long before the declared months", len(x.Current.Cells), x.OutsideRange)
	}
	runs := t.TempDir()
	id, sha := ran(t, runs, app.Case{Manifest: "s002", Files: edits{"scripts/pipeline.py": since("1925-08"), "audit.json": app.Swap(months, `"range": []`)}})
	_, e := ReadTiming(runs, t.TempDir(), study, id, sha)
	refusal(t, "a month too many", e, "timing_invalid", "unit.time")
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
	last := regexp.MustCompile(`(?m)^(.*,([^,\n]+))$`)
	for _, twice := range []string{"$1,$2", "$2,$1"} {
		id, sha = ran(t, runs, app.Case{Manifest: "s002", Files: edits{"data/notices.csv": func(b []byte) []byte { return last.ReplaceAll(b, []byte(twice)) }}})
		_, e = ReadTiming(runs, t.TempDir(), study, id, sha)
		refusal(t, "one column twice "+twice, e, "group_check_mismatch", "data/notices.csv.notice_date")
	}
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
