package measure

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func (l *lab) window(w rawdata.WindowSpec) *refs.Ref {
	l.t.Helper()
	o, err := l.Raw.SaveWindow(l.study, me, rawdata.WindowRequest{Head: l.head("", 0), WindowSpec: w})
	must(l.t, err)
	return &o.Ref
}

func TestP11_R08_12_Rolling(t *testing.T) {
	t.Parallel()
	in := example[struct {
		AsOf   time.Time
		Length int `json:"length_days"`
	}](t, "windows.json")
	want := example[struct {
		Windows struct {
			Rolling struct {
				Start      string
				Days       int
				Missing    []int
				Assumption bool
			}
			Calendar, Full struct{ Start, End string }
		}
	}](t, "expected.json").Windows
	l := fresh(t)
	// Nobody collected anything on the 28th.
	b1, s1 := l.arrives("store", "2025-05-01", day("2025-05-28"), day("2025-05-28"), "id,text,date,app\na,很慢,2025-05-25,1\nb,不错,2025-05-26,1\nold,很慢,2025-05-10,1\ne,很慢,2025-05-10,2\n")
	b2, s2 := l.arrives("store", "2025-05-29", day("2025-06-01"), day("2025-06-01"), "id,text,date,app\nc,还行,2025-05-30,1\nd,慢,2025-05-31,1\n")
	dataset := l.pick(rawdata.PerCapture, []refs.Ref{b1, b2}, []refs.Ref{s1, s2})
	d := l.define("", 0, tone("slow"))
	l.labelled(dataset, d, "a:slow d:slow old:slow e:slow")
	l.judge(dataset, nil, d, "b")
	l.judge(dataset, nil, d, "c")
	rolling := rawdata.WindowSpec{Kind: rawdata.Rolling, TZ: "UTC", LengthDays: in.Length, Partial: rawdata.Assumption, AsOf: in.AsOf}
	x := Spec{Dataset: dataset, Definition: d, Coding: l.snap(dataset, d), Window: l.window(rolling), Denominator: l.counting(Counting{Per: "app"}), Policy: l.policy(Handling{Kind: Keep}), Score: share("slow")}
	m := l.measure("", 0, x)
	r := l.computed(m)
	row := r.row(t, "1")
	equal(t, brief(row), "2 4 0 2/4 0.5")
	equal(t, []any{row.Start.Format(time.DateOnly), row.End.Equal(in.AsOf), in.Length - len(row.Days), row.Days, row.Assumption},
		[]any{want.Rolling.Start, true, want.Rolling.Days, []string{fmt.Sprintf("2025-05-%d", want.Rolling.Missing[0])}, want.Rolling.Assumption})
	equal(t, l.short(dataset, r.Outside...), "e old")
	e, err := l.Explain(study, me, m, "1")
	must(t, err)
	if !strings.Contains(e.Formula, "假设：缺 1 天，只按已收集的日子计") {
		t.Fatal(e.Formula)
	}
	// Of the second one there is no comment, but a day is missing.
	total := x
	total.Score = Score{"+", x.Score.Weights, Sum, Zero}
	row = l.computed(l.measure("", 0, total)).row(t, "2")
	equal(t, []any{row.Score, row.Missing, row.Reasons, row.Assumption}, []any{nil, rawdata.NotCollected, []string{Empty}, true})
	// Whoever does not want to assume anything gets no number, and the reason.
	rolling.Partial = rawdata.Exclude
	x.Window = l.window(rolling)
	row = l.computed(l.measure("", 0, x)).row(t, "1")
	equal(t, []any{row.Share, row.Score, row.Missing, len(row.Reasons), row.Assumption}, []any{nil, nil, rawdata.NotCollected, 1, false})

	// The month of an event and the first whole month after it.
	event := day("2025-05-04")
	x.Denominator = l.counting(Counting{Per: "app", Events: []Happened{{"1", event}}})
	x.Window = l.window(rawdata.WindowSpec{Kind: rawdata.CalendarMonth, TZ: "UTC", Partial: rawdata.Assumption, AsOf: day("2025-08-01")})
	row = l.computed(l.measure("", 0, x)).row(t, "1")
	equal(t, []string{row.Start.Format(time.DateOnly), row.End.Format(time.DateOnly), brief(row)}, []string{want.Calendar.Start, want.Calendar.End, "3 5 0 3/5 0.6"})
	whole := x
	whole.Denominator = l.counting(Counting{Events: []Happened{{Whole, event}}})
	r = l.computed(l.measure("", 0, whole))
	equal(t, []any{len(r.Rows), brief(r.row(t, Whole))}, []any{1, "4 6 0 4/6 0.6666666666666666"})
	x.Window = l.window(rawdata.WindowSpec{Kind: rawdata.FullMonthsAfter, TZ: "UTC", Partial: rawdata.Assumption, AsOf: day("2025-08-01")})
	x.Score = Score{"+", x.Score.Weights, Sum, Zero}
	row = l.computed(l.measure("", 0, x)).row(t, "1")
	equal(t, []string{row.Start.Format(time.DateOnly), row.End.Format(time.DateOnly)}, []string{want.Full.Start, want.Full.End})
	// June was not collected, so to have none then is no nought.
	if row.Score != nil || row.Missing == rawdata.TrueZero || row.Missing == "" {
		t.Fatal(text(t, row))
	}

	// Where everything was collected, none is none.
	b, s := l.arrives("other", "2025-01-01", day("2025-12-01"), day("2025-12-01"), "id,text,date,app\na,很慢,2025-05-25,1\n")
	full := l.pick(rawdata.PerCapture, []refs.Ref{b}, []refs.Ref{s})
	l.labelled(full, d, "a:slow")
	x.Dataset, x.Coding = full, l.snap(full, d)
	x.Window = l.window(rawdata.WindowSpec{Kind: rawdata.FullMonthsAfter, TZ: "UTC", Partial: rawdata.Exclude, AsOf: day("2025-12-05")})
	row = l.computed(l.measure("", 0, x)).row(t, "1")
	equal(t, []any{row.Score, row.Missing, row.Reasons}, []any{"0", "", []string{}})
	x.Score = share("slow")
	row = l.computed(l.measure("", 0, x)).row(t, "1")
	equal(t, []any{row.Score, row.Share, row.Missing, row.Reasons}, []any{nil, nil, rawdata.TrueZero, []string{Empty}}) // a share of none is none
}

func TestP11_R08_16_Threshold(t *testing.T) {
	t.Parallel()
	in := example[struct {
		Units     map[string][]int
		Merge     []any
		Threshold rawdata.Threshold
	}](t, "windows.json")
	want := example[struct {
		Windows struct {
			Pre, Post map[string]int
			Dropped   []string
			Eligible  map[string]bool
		}
	}](t, "expected.json").Windows
	l := fresh(t)
	table, items := "id,text,app\n", []string{}
	for unit, list := range in.Units {
		for _, n := range list {
			table += fmt.Sprintf("%s%d,第%d条,%s\n", unit, n, n, unit)
			items = append(items, fmt.Sprint(unit, n))
		}
	}
	dataset, d := l.data(table), l.define("", 0, tone("slow"))
	for i, name := range items {
		if i%2 == 0 {
			l.judge(dataset, nil, d, name, "slow")
		} else {
			l.judge(dataset, nil, d, name)
		}
	}
	unit, a, b := in.Merge[0], in.Merge[1], in.Merge[2]
	x := Spec{Dataset: dataset, Definition: d, Policy: l.policy(Handling{Kind: Keep}), Score: share("slow"), Denominator: l.counting(Counting{Per: "app", Threshold: &in.Threshold})}
	// Both say the same, so that only their number changes.
	for _, name := range []string{fmt.Sprint(unit, a), fmt.Sprint(unit, b)} {
		l.judge(dataset, nil, d, name, "slow")
	}
	x.Coding, x.Identity = l.snap(dataset, d), l.grouped(dataset, coding.Merge, fmt.Sprint(unit, a), fmt.Sprint(unit, b))
	m := l.measure("", 0, x)
	r := l.computed(m)
	for _, u := range []string{"x", "y", "z"} {
		row := r.row(t, u)
		equal(t, []any{row.Threshold.Pre, row.Threshold.Post, row.Threshold.Eligible, row.Score != nil}, []any{want.Pre[u], want.Post[u], want.Eligible[u], want.Eligible[u]})
		if !want.Eligible[u] {
			equal(t, []any{row.Reasons, row.Missing}, []any{[]string{BelowThreshold}, rawdata.NotApplicable})
		}
	}
	formula := func(m refs.Ref, unit string) *Explanation {
		t.Helper()
		e, err := l.Explain(study, me, m, unit)
		must(t, err)
		return e
	}
	e := formula(m, "y")
	dropped := []string{}
	for _, c := range e.Crossed {
		dropped = append(dropped, "y:"+strings.TrimPrefix(l.short(dataset, l.id[dataset.ID+" "+c.Item[strings.LastIndex(c.Item, ":")+1:]]), "y"))
		equal(t, c.Step, coding.Merge)
	}
	equal(t, dropped, want.Dropped)
	for _, words := range []string{"门槛 筛选后 9 ≥ 10（等于 10 也算够）：不够", "由 10 减到 9：", "（merge）"} {
		if !strings.Contains(e.Formula, words) {
			t.Fatal(e.Formula)
		}
	}
	// Counted before anything is merged, exactly ten are enough, and more than ten
	// they are not.
	for op, words := range map[string]string{">=": "门槛 筛选前 10 ≥ 10（等于 10 也算够）：够", ">": "门槛 筛选前 10 > 10（等于 10 不算够）：不够"} {
		h := in.Threshold
		h.CountBasis, h.Op = rawdata.PreFilter, op
		y := x
		y.Denominator = l.counting(Counting{Per: "app", Threshold: &h})
		m := l.measure("", 0, y)
		if e := formula(m, "y"); !strings.Contains(e.Formula, words) || (e.Row.Score != nil) != (op == ">=") {
			t.Fatal(e.Formula)
		}
		equal(t, l.computed(m).Edge.At, []string{"y"})
	}
}
