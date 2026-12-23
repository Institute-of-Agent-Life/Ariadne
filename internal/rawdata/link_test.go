package rawdata

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func compare(a, b string) int { return strings.Compare(a, b) }

// side of a join from a file with a batch and a meaning of its own.
func (l *lab) table(name, on, content string) {
	l.t.Helper()
	r := comments(strings.Split(strings.SplitN(content, "\n", 2)[0], ",")...)
	if r.Roles.Text = ""; r.Columns["id"].Type == "" {
		r.Roles.ID = ""
	}
	l.confirm(name, l.load(snapshot(on, nil), upload(name+".csv", content)), r)
	l.meaning(name)
}

func TestP11_R06_10_Cardinality(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.clock = day("2025-05-10")
	l.table("left", "2025-05-03", "id,app,date\nr1,001,2025-05-01\nr2,002,2025-05-02\nr3,3,2025-05-02\nr4,,2025-05-02\nr5,001,2025-04-01\n")
	l.table("right", "2025-05-04", "app,version,rating\n001,1.0,4\n001,1.1,5\n002,1.0,3\n003,1.0,2\n,1.0,1\n9,9,9\n")
	l.clock = day("2025-07-01")
	l.table("late", "2025-05-05", "app,version,rating\n001,1.0,4\n")
	l.clock = day("2025-12-31")
	q := JoinSpec{Left: l.side("left", "app"), Right: l.side("right", "app"), Cardinality: OneMany, Unit: "app", Carry: []string{},
		Window: nil}
	left, right := l.batch["left"], l.batch["right"]
	l.read(func(r *Reader) error {
		got, err := r.PreviewJoin(q)
		must(t, err)
		equal(t, []int{got.Pairs, got.LeftRows, got.RightRows, got.Expansion}, []int{5, 5, 6, 2})
		// An empty key belongs to nothing, not even to another empty key.
		equal(t, got.LeftOnly, []Row{{capture(left, 0, 4), []string{"3"}, ""}, {capture(left, 0, 5), []string{""}, "key_missing"}})
		equal(t, got.RightOnly, []Row{{capture(right, 0, 5), []string{"003"}, ""}, {capture(right, 0, 6), []string{""}, "key_missing"}, {capture(right, 0, 7), []string{"9"}, ""}})
		equal(t, got.Lookalikes, [][]string{{"3", "003"}})
		equal(t, []any{got.DuplicateLeft, got.DuplicateRight}, []any{[][]string{{"001"}}, [][]string{{"001"}}})
		equal(t, got.Warnings, []string{"「001」在右表有多行，未加权汇总会使多行者权重较大", "键的重复次数与所声明的对应关系不符"})
		return nil
	})
	create := func(q JoinSpec) (refs.Ref, error) {
		o, err := l.CreateJoin(study, me, JoinRequest{library.Head{RequestID: l.id()}, q})
		return o.Ref, err
	}
	for _, c := range []string{OneOne, ManyOne, OneMany} { // 001 repeats on both sides
		q.Cardinality = c
		_, err := create(q)
		refused(t, err, "cardinality")
	}
	// In May alone each key is once on the left.
	q.Window = &Period{day("2025-05-01"), day("2025-06-01"), "UTC"}
	l.table("dated", "2025-05-06", "app,date,rating\n001,2025-05-01,4\n001,2025-05-31,5\n001,2025-06-01,1\n")
	q.Right, q.Cardinality = l.side("dated", "app"), OneMany
	join, err := create(q)
	must(t, err)
	l.read(func(r *Reader) error {
		j, err := load[Join](r, "join", join)
		must(t, err)
		report, err := r.JoinReport(join)
		equal(t, []int{j.Pairs, j.LeftOnly, j.RightOnly, report.Pairs, report.Expansion}, []int{2, len(report.LeftOnly), 1, 2, 1})
		equal(t, report.RightOnly, []Row{{capture(l.batch["dated"], 0, 4), []string{"001"}, "outside_window"}})
		return err
	})
	// A joined dataset has the items of the left table, and the pairs beside them.
	ds := l.dataset(l.pick("2025-05-31T00:00:00Z", Latest, "exclude", "left"))
	equal(t, l.rowsOf(ds), []string{})
	l.clock = day("2025-12-31")
	ds = l.dataset(l.pick("2025-12-31T00:00:00Z", Latest, "exclude", "left"), join)
	item := capture(left, 0, 2)
	equal(t, l.rowsOf(ds), []string{item + "|" + capture(l.batch["dated"], 0, 2), item + "|" + capture(l.batch["dated"], 0, 3)})
	l.read(func(r *Reader) error {
		d, err := r.Dataset(ds)
		equal(t, []int{d.N, d.Joined}, []int{5, 2})
		return err
	})
	// The right table arrived in July, so in May nobody could join it.
	q.Window, q.Right, q.Left = nil, l.side("late", "app"), l.side("left", "id")
	q.Right.Keys = []string{"rating"}
	late, err := create(q)
	must(t, err)
	q.Left, q.Right = l.side("left", "app"), l.side("late", "app")
	q.Cardinality = ManyOne
	late, err = create(q)
	must(t, err)
	l2 := func(asOf string) int {
		q := l.pick(asOf, Latest, "exclude", "left")
		o, err := l.CreateDataset(study, me, DatasetRequest{RequestID: l.id(), Selection: q, Joins: []refs.Ref{late}})
		must(t, err)
		return len(l.rowsOf(o.Ref))
	}
	equal(t, []int{l2("2025-06-30T00:00:00Z"), l2("2025-12-31T00:00:00Z")}, []int{0, 2})
	for field, change := range map[string]func(*JoinSpec){
		"cardinality": func(q *JoinSpec) { q.Cardinality = "many_many" },
		"keys":        func(q *JoinSpec) { q.Left.Keys = []string{"app", "id"} },
		"columns:x":   func(q *JoinSpec) { q.Carry = []string{"x"} },
		"row_meaning": func(q *JoinSpec) { q.Left.RowMeaning = q.Right.RowMeaning },
		"window":      func(q *JoinSpec) { q.Window = &Period{TZ: "UTC"} },
	} {
		bad := q
		change(&bad)
		_, err := create(bad)
		names(t, err, field)
	}
	_, err = l.CreateDataset(study, me, DatasetRequest{RequestID: l.id(), Selection: l.pick("2025-12-31T00:00:00Z", Latest, "include", "right"), Joins: []refs.Ref{late}})
	refused(t, err, "join_outside_dataset:"+late.ID)
	_, err = l.CreateDataset(study, me, DatasetRequest{RequestID: l.id(), Selection: l.pick("2025-12-31T00:00:00Z", Latest, "include", "left"), Joins: []refs.Ref{late, late}})
	names(t, err, "joins")
}

func (l *lab) rowsOf(ds refs.Ref) []string {
	out := []string{}
	l.read(func(r *Reader) error {
		return r.JoinedRows(ds, func(x JoinedRow) error {
			_, err := r.Resolve(x.Right)
			out = append(out, x.Row)
			return err
		})
	})
	return out
}

// Two files that change places have the same number of rows. Only the columns
// that both tables carry show it.
func TestP11_R06_11_Carry(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	const head = "key,app,date,rating\n"
	l.table("left", "2025-06-03", "key,app,date\nk1,甲,2025-05-01\nk2,甲,2025-05-02\nk3,甲,2025-05-03\n")
	l.table("right", "2025-06-04", head+"k1,甲,2025-05-01,4\nk2,甲,2025-05-02,5\nk3,甲,2025-05-03,1\n")
	l.table("swapped", "2025-06-05", head+"k1,乙,2025-05-01,2\nk2,乙,2025-05-02,2\nk3,甲,2025-05-03,3\n")
	spec := func(right string, seed uint64) JoinSpec {
		return JoinSpec{Left: l.side("left", "key"), Right: l.side(right, "key"), Cardinality: OneOne, Unit: "key", Carry: []string{"app"}, Seed: seed}
	}
	l.read(func(r *Reader) error {
		good, err := r.PreviewJoin(spec("right", 1))
		must(t, err)
		bad, err := r.PreviewJoin(spec("swapped", 1))
		must(t, err)
		equal(t, []int{good.Pairs, len(good.Mismatches)}, []int{3, 0})
		equal(t, bad.Pairs, good.Pairs)
		keys := []string{}
		for _, m := range bad.Mismatches {
			equal(t, []string{m.Column, m.Left, m.Right}, []string{"app", "甲", "乙"})
			keys = append(keys, m.Key...)
		}
		equal(t, keys, []string{"k1", "k2"})
		equal(t, good.Sample[0], Checked{Matched{capture(l.batch["left"], 0, 2), capture(l.batch["right"], 0, 2)}, []string{"k1"}, "2025-05",
			map[string]string{"app": "甲"}, map[string]string{"key": "k1", "app": "甲", "date": "2025-05-01", "rating": "4"}})
		return nil
	})
	_, err := l.CreateJoin(study, me, JoinRequest{library.Head{RequestID: l.id()}, spec("swapped", 1)})
	refused(t, err, "carry_mismatch")
	_, err = l.CreateJoin(study, me, JoinRequest{library.Head{RequestID: l.id()}, spec("right", 1)})
	must(t, err)

	// The sample follows from the seed and nothing else.
	rows := "key\n"
	for i := range 200 {
		rows += fmt.Sprintf("n%d\n", i)
	}
	l.table("many", "2025-06-06", rows)
	l.table("more", "2025-06-07", rows)
	drawn := func(seed uint64) []string {
		out := []string{}
		l.read(func(r *Reader) error {
			got, err := r.PreviewJoin(JoinSpec{Left: l.side("many", "key"), Right: l.side("more", "key"), Cardinality: OneOne, Seed: seed})
			for _, x := range got.Sample {
				out = append(out, x.Key[0])
			}
			return err
		})
		return out
	}
	equal(t, drawn(7), drawn(7))
	if slices.Equal(drawn(7), drawn(8)) || len(drawn(7)) != sampled {
		t.Fatal("another seed draws other pairs")
	}
}

func TestP11_R06_09_Package(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := func(from, to string, change func(*Segment)) Segment {
		s := Segment{From: day(from), PlatformID: "p1", Developer: "d1", Name: "星", Category: "工具", Versions: []string{"1.9"}}
		if to != "" {
			s.To = new(day(to))
		}
		if change != nil {
			change(&s)
		}
		return s
	}
	same := x("2025-01-01", "2025-02-01", nil)
	next := func(change func(*Segment)) []Segment { return []Segment{same, x("2025-02-01", "", change)} }
	for changed, list := range map[string][]Segment{
		"":            next(func(s *Segment) { s.Versions = []string{"1.10"} }),
		"platform_id": next(func(s *Segment) { s.PlatformID = "p2" }),
		"developer":   next(func(s *Segment) { s.Developer = "d2" }),
		"name":        next(func(s *Segment) { s.Name = "星星" }),
		"category":    next(func(s *Segment) { s.Category = "游戏" }),
		"versions":    next(func(s *Segment) { s.Versions = []string{"1.8.5"} }),
		"time":        {same, x("2025-02-02", "", nil)},
	} {
		got, err := Divide(list)
		must(t, err)
		if changed == "" {
			equal(t, []any{len(got.Segments), len(got.Breaks), got.Segments[0].Versions, got.Segments[0].To}, []any{1, 0, []string{"1.9", "1.10"}, nil})
			continue
		}
		equal(t, []any{len(got.Segments), got.Breaks}, []any{2, []Break{{0, []string{changed}, nil}}})
	}
	// Two packages of one name stay two until the researcher says why not.
	q := ProductRequest{Head: library.Head{RequestID: l.id(), ID: "star"}, Observed: next(func(s *Segment) { s.PlatformID = "p2" })}
	_, err := l.SaveProduct(study, me, q)
	must(t, err)
	q.RequestID, q.BaseVersion = l.id(), 1
	q.Join = []JoinSegments{{0, " "}}
	_, err = l.SaveProduct(study, me, q)
	names(t, err, "join")
	q.Join = []JoinSegments{{1, "换包"}}
	_, err = l.SaveProduct(study, me, q)
	names(t, err, "join")
	q.Join = []JoinSegments{{0, "开发者公告说明换包"}}
	o, err := l.SaveProduct(study, me, q)
	must(t, err)
	got, err := refs.Read[Product](o)
	must(t, err)
	equal(t, []any{len(got.Segments), got.Breaks[0].Joined}, []any{2, Joined{"开发者公告说明换包", me}})
	for _, list := range [][]Segment{nil, {x("2025-01-01", "", nil), same}, {x("2025-02-01", "2025-01-01", nil)}, {x("2025-01-01", "", func(s *Segment) { s.PlatformID = "" })}} {
		_, err := Divide(list)
		names(t, err, "observed")
	}
}

func TestP11_R06_16_Exit(t *testing.T) {
	t.Parallel()
	n := func(v int, what string) Count { return Count{N: &v, Definition: what} }
	p := People{Active: n(80, "近三十天打开过的账号"), Inactive: n(20, "近三十天没有打开的账号"), Eligible: n(50, "可以评论的账号"), Speaking: n(10, "写过评论的账号"),
		Complains: n(4, "写过抱怨的账号"), Assumed: []string{"0", "0.5", "1"}}
	got, err := p.Observe()
	must(t, err)
	equal(t, []string{got.ActiveShare.Value, got.VoiceRate.Value, got.Complaints.Value}, []string{"80/100", "10/50", "4/10"})
	equal(t, got.VoiceRate.Denominator, "可以评论的账号")
	values := []string{}
	for _, s := range got.Scenarios {
		values = append(values, s.Assumed+" "+s.Value)
	}
	equal(t, values, []string{"0 1/25", "0.5 7/50", "1 6/25"})

	// Without the number of those who left there is no share of all, and it says why.
	p.Inactive = Count{Definition: "没有打开的账号", Missing: NotVisible}
	got, err = p.Observe()
	must(t, err)
	equal(t, []any{got.ActiveShare.Value, got.ActiveShare.Missing, got.Scenarios[1].Value, got.Scenarios[1].Missing, got.VoiceRate.Value}, []any{"", NotVisible, "", NotVisible, "10/50"})
	p.Eligible = n(0, "可以评论的账号")
	p.Speaking, p.Complains = n(0, "写过评论的账号"), n(0, "写过抱怨的账号")
	got, err = p.Observe()
	must(t, err)
	equal(t, got.VoiceRate, Share{"", "可以评论的账号", NotApplicable})
	for field, change := range map[string]func(*People){
		"people":         func(p *People) { p.Active.Definition = "" },
		"people ":        func(p *People) { p.Active.N = nil },
		"people  ":       func(p *People) { p.Speaking = n(1, "多于可以评论的") },
		"people.missing": func(p *People) { p.Active.N, p.Active.Missing = nil, TrueZero },
		"assumed":        func(p *People) { p.Assumed = []string{"1.1"} },
		"assumed ":       func(p *People) { p.Assumed = []string{"1/2"} },
	} {
		bad := p
		change(&bad)
		_, err := bad.Observe()
		names(t, err, strings.TrimSpace(field))
	}
}

func TestThreshold(t *testing.T) {
	t.Parallel()
	units := map[string][]string{"a": {"1", "2"}, "b": {"1", "2", "3"}, "c": {"1", "2", "3", "4"}}
	steps := []Step{{"过滤", map[string][]string{"c": {"4"}}}, {"合并", map[string][]string{"b": {"3"}, "c": {"1"}}}}
	at := func(op, basis string) ThresholdReport {
		got, err := Threshold{op, 3, basis, 0, "after"}.Apply(units, steps)
		must(t, err)
		return got
	}
	equal(t, at(">=", PreFilter).Edge, Edge{[]string{"a"}, []string{"b"}, []string{"c"}})
	equal(t, at(">=", PostFilter).Edge, Edge{[]string{"a", "b", "c"}, []string{}, []string{}})
	list := at(">=", PostFilter).Units
	equal(t, []any{list[0].Dropped, list[1].Reasons, list[2].Reasons}, []any{false, []Removed{{"合并", "3"}}, []Removed{{"过滤", "4"}, {"合并", "1"}}})
	equal(t, []bool{at(">=", PreFilter).Units[1].Eligible, at(">", PreFilter).Units[1].Eligible, at(">", PreFilter).Units[2].Eligible}, []bool{true, false, true})
	for field, c := range map[string]struct {
		t     Threshold
		units map[string][]string
		steps []Step
	}{
		"op":          {Threshold{"=", 3, PreFilter, 0, "after"}, units, steps},
		"count_basis": {Threshold{">=", 3, "", 0, "after"}, units, steps},
		"precision":   {Threshold{">=", 3, PreFilter, -1, "after"}, units, steps},
		"rounding":    {Threshold{">=", 3, PreFilter, 0, "never"}, units, steps},
		"rounding ":   {Threshold{">=", 3, PreFilter, 0, ""}, units, steps},
		"steps":       {Threshold{">=", 3, PreFilter, 0, "after"}, units, append(slices.Clone(steps), steps[0])},
		"units":       {Threshold{">=", 3, PreFilter, 0, "after"}, map[string][]string{"a": {"1", "1"}}, nil},
	} {
		_, err := c.t.Apply(c.units, c.steps)
		names(t, err, strings.TrimSpace(field))
	}
}

// A cell that says nothing cannot confirm that two rows are about one thing.
func TestCarryMissing(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	reading := func(columns ...string) Reading {
		r := comments(columns...)
		r.Roles = Roles{}
		r.Columns["app"] = Field{Type: "text", MissingCodes: map[string]Missing{"NA": NotVisible}}
		r.Columns["build"] = Field{Type: "integer"}
		return r
	}
	enter := func(name, on, content string) Side {
		l.confirm(name, l.load(snapshot(on, nil), upload("a.csv", content)), reading(strings.Split(strings.SplitN(content, "\n", 2)[0], ",")...))
		l.meaning(name)
		return l.side(name, "key")
	}
	left := enter("left", "2025-05-01", "key,app,build\nboth,,1\ncode,NA,1\none,甲,1\nseen,\u200b,1\nodd,甲,x\nother,甲,1\ngood,甲,1\n")
	right := enter("right", "2025-05-02", "key,app,build\nboth,,1\ncode,NA,1\none,,1\nseen,\u200b,1\nodd,甲,x\nother,乙,1\ngood,甲,1\n")
	spec := JoinSpec{Left: left, Right: right, Cardinality: OneOne, Carry: []string{"app", "build"}, Unit: "app"}
	keys := func(list []Mismatch) []string {
		out := []string{}
		for _, m := range list {
			out = append(out, m.Key[0]+" "+m.Column)
		}
		return out
	}
	l.read(func(r *Reader) error {
		got, err := r.PreviewJoin(spec)
		must(t, err)
		equal(t, keys(got.Unverified), []string{"both app", "code app", "one app", "seen app", "odd build"})
		equal(t, keys(got.Mismatches), []string{"other app"})
		// No unit is no unit with many rows. Only 甲 has two.
		equal(t, got.Warnings, []string{"「甲」在右表有多行，未加权汇总会使多行者权重较大"})
		return nil
	})
	create := func(left, right Side) error {
		_, err := l.CreateJoin(study, me, JoinRequest{head(l.id(), "", 0), JoinSpec{Left: left, Right: right, Cardinality: OneOne, Carry: []string{"app", "build"}}})
		return err
	}
	refused(t, create(left, right), "carry_mismatch", "carry_unverified")
	for i, c := range []struct{ left, right, want string }{{"", "", "carry_unverified"}, {"NA", "NA", "carry_unverified"}, {"甲", "", "carry_unverified"}, {"NA", "甲", "carry_unverified"}, {"甲", "乙", "carry_mismatch"}, {"甲", "甲", ""}} {
		on := func(k int) string { return fmt.Sprintf("2025-06-%02d", 2*i+k) }
		err := create(enter(fmt.Sprint("l", i), on(1), "key,app,build\nk,"+c.left+",1\n"), enter(fmt.Sprint("r", i), on(2), "key,app,build\nk,"+c.right+",1\n"))
		if c.want == "" {
			must(t, err)
			continue
		}
		refused(t, err, c.want)
	}
}

// One pair is one row of a dataset, whichever of its joins brings it.
func TestJoinOverlap(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.table("left", "2025-05-01", "id,app,date\n1,甲,2025-05-01\n2,乙,2025-05-02\n3,丙,2025-05-03\n")
	l.table("right", "2025-05-02", "app,date,score\n甲,2025-05-01,1\n乙,2025-05-02,2\n丙,2025-05-03,3\n")
	q := snapshot("2025-05-02", nil)
	q.Corrects = new(l.batch["right"])
	r := comments("app", "date", "score")
	r.Roles.Text, r.Roles.ID = "", ""
	l.confirm("fixed", l.load(q, upload("a.csv", "app,date,score\n甲,2025-05-01,9\n")), r)
	l.meaning("fixed")
	join := func(id string, base int, right string, from, to string) refs.Ref {
		o, err := l.CreateJoin(study, me, JoinRequest{head(l.id(), id, base), JoinSpec{Left: l.side("left", "app"), Right: l.side(right, "app"), Cardinality: OneOne,
			Window: &Period{day(from), day(to), "UTC"}}})
		must(t, err)
		return o.Ref
	}
	whole := join("a", 0, "right", "2025-05-01", "2025-06-01")
	again := join("a", 1, "right", "2025-05-01", "2025-07-01")
	part := join("b", 0, "right", "2025-05-02", "2025-05-03")
	first := join("c", 0, "right", "2025-05-01", "2025-05-02")
	fixed := join("d", 0, "fixed", "2025-05-01", "2025-06-01")
	row := func(i int) string { return capture(l.batch["left"], 0, i) + "|" + capture(l.batch["right"], 0, i) }
	try := func(joins ...refs.Ref) (refs.Object, error) {
		return l.CreateDataset(study, me, DatasetRequest{RequestID: l.id(), Selection: l.pick("2025-12-31T00:00:00Z", Latest, "include", "left"), Joins: joins})
	}
	was := tree(t, l.dir)
	for _, c := range []struct {
		joins []refs.Ref
		rows  []string
	}{{[]refs.Ref{whole, again}, []string{row(2), row(3), row(4)}}, {[]refs.Ref{part, whole}, []string{row(3)}}} {
		_, err := try(c.joins...)
		var x *JoinOverlap
		if is(t, err, refs.ErrConflict); !errors.As(err, &x) {
			t.Fatal(err)
		}
		equal(t, x.Rows, c.rows)
		if !strings.Contains(err.Error(), c.rows[0]) {
			t.Fatal("the message names no pair", err)
		}
	}
	// A table and its correction are two accounts of the same rows.
	_, err := try(part, fixed)
	refused(t, err, "batch_and_correction:"+l.batch["fixed"].ID)
	for name := range tree(t, l.dir) {
		if _, ok := was[name]; !ok && !strings.HasSuffix(name, "items.jsonl") {
			t.Fatal("left over", name)
		}
	}
	o, err := try(part, first)
	must(t, err)
	equal(t, l.rowsOf(o.Ref), []string{row(3), row(2)})
	d, err := refs.Read[Dataset](o)
	equal(t, d.Joined, 2)
	must(t, err)
}

// A count is whole, so every way to round it gives the same units.
func TestThresholdSettings(t *testing.T) {
	t.Parallel()
	units := map[string][]string{}
	for name, n := range map[string]int{"x": 9, "y": 10, "z": 11} {
		for i := range n {
			units[name] = append(units[name], fmt.Sprint(i))
		}
	}
	steps := []Step{{"合并", map[string][]string{"y": {"9"}}}}
	for _, op := range []string{">=", ">"} {
		for _, basis := range []string{PreFilter, PostFilter} {
			for _, rounding := range []string{"before", "after"} {
				for _, precision := range []int{0, 1, 6} {
					q := Threshold{op, 10, basis, precision, rounding}
					got, err := q.Apply(units, steps)
					must(t, err)
					equal(t, got.Threshold, q)
					edge := Edge{[]string{"x"}, []string{"y"}, []string{"z"}}
					if basis == PostFilter {
						edge = Edge{[]string{"x", "y"}, []string{}, []string{"z"}}
					}
					equal(t, got.Edge, edge)
					equal(t, []bool{got.Units[0].Eligible, got.Units[1].Eligible, got.Units[2].Eligible}, []bool{false, op == ">=" && basis == PreFilter, true})
					equal(t, []any{got.Units[1].Pre, got.Units[1].Post, got.Units[1].Dropped, len(got.Units[1].Reasons)}, []any{10, 9, op == ">=", map[bool]int{true: 1}[op == ">="]})
				}
			}
		}
	}
}

// Whatever is known of the groups has to fit together, with one of them missing
// too.
func TestPeopleBounds(t *testing.T) {
	t.Parallel()
	const none = -1
	groups := func(active, inactive, eligible, speaking, complains int) People {
		c := func(n int, what string) Count {
			if n == none {
				return Count{Definition: what, Missing: NotCollected}
			}
			return Count{N: &n, Definition: what}
		}
		return People{c(active, "活跃"), c(inactive, "失活"), c(eligible, "可以评论"), c(speaking, "发声"), c(complains, "抱怨"), []string{"0", "1"}}
	}
	for name, c := range map[string][2]People{ // the first cannot be, the second can
		"complaints above the active":         {groups(1, 1, 2, 2, 2), groups(2, 1, 2, 2, 2)},
		"with the speakers missing":           {groups(1, 1, 2, none, 2), groups(2, 1, 2, none, 2)},
		"complaints above the eligible":       {groups(5, 1, 1, none, 2), groups(5, 1, 2, none, 2)},
		"speakers above the active":           {groups(1, 5, none, 2, 0), groups(2, 5, none, 2, 0)},
		"speakers above the eligible":         {groups(5, 5, 1, 2, 0), groups(5, 5, 2, 2, 0)},
		"complaints above the speakers":       {groups(5, 5, none, 1, 2), groups(5, 5, none, 2, 2)},
		"eligible above all":                  {groups(2, 1, 4, 1, 1), groups(2, 1, 3, 1, 1)},
		"more than a number can hold exactly": {groups(1<<53+1, 1, 1, 1, 1), groups(1<<53, 1, 1, 1, 1)},
	} {
		_, err := c[0].Observe()
		if names(t, err, "people"); err == nil {
			t.Fatal(name)
		}
		got, err := c[1].Observe()
		if err != nil {
			t.Fatal(name, err)
		}
		equal(t, len(got.Scenarios), 2)
		for _, s := range append([]Share{got.ActiveShare, got.VoiceRate, got.Complaints}, got.Scenarios[0].Share, got.Scenarios[1].Share) {
			if (s.Value == "") == (s.Missing == "") {
				t.Fatal(name, "gives neither a share nor a reason", s)
			}
			if rate, ok := new(big.Rat).SetString(s.Value); ok && rate.Cmp(big.NewRat(1, 1)) > 0 {
				t.Fatal(name, s)
			}
		}
		if c[1].Speaking.N == nil {
			equal(t, []Missing{got.VoiceRate.Missing, got.Complaints.Missing}, []Missing{NotCollected, NotCollected})
		}
	}
}

// What the columns of an identity say is compared, not how they spell it.
func TestCarryMeaning(t *testing.T) {
	t.Parallel()
	date := func(format, tz string) Field { return Field{Type: "date", Format: format, TZ: tz} }
	clock := func(format, tz string) Field { return Field{Type: "datetime", Format: format, TZ: tz} }
	text, whole, decimal := Field{Type: "text"}, Field{Type: "integer"}, Field{Type: "decimal"}
	size := func(unit string) Field { return Field{Type: "decimal", Unit: unit} }
	n := 0
	table := func(l *lab, f Field, column, cell string) string {
		n++
		name := fmt.Sprint("t", n)
		q := snapshot("2025-06-01", nil)
		q.Window.Start = day("2025-01-01").Add(time.Duration(n) * time.Minute)
		r := Reading{Columns: map[string]Field{"key": text, "x": text}}
		r.Columns[column] = f
		row := "k," + cell
		if column == "key" {
			row = cell + ",x"
		}
		l.confirm(name, l.load(q, upload("a.csv", "key,x\n"+row+"\n")), r)
		l.meaning(name)
		return name
	}
	const dmy, mdy, iso = "DD/MM/YYYY", "MM/DD/YYYY", "YYYY-MM-DD"
	for name, c := range map[string]struct {
		left   Field
		a      string
		right  Field
		b      string
		refuse string
		paired bool // as a key
	}{
		"one spelling, two days":    {date(dmy, "UTC"), "03/04/2025", date(mdy, "UTC"), "03/04/2025", "carry_mismatch", false},
		"two spellings, one day":    {date(dmy, "UTC"), "03/04/2025", date(iso, "UTC"), "2025-04-03", "", true},
		"one day, two places":       {date(iso, "UTC"), "2025-04-03", date(iso, "Asia/Tokyo"), "2025-04-03", "", true},
		"one instant":               {clock("RFC3339", ""), "2025-04-03T08:00:00+08:00", clock("YYYY-MM-DD HH:mm", "UTC"), "2025-04-03 00:00", "", true},
		"one wall time, two places": {clock("YYYY-MM-DD HH:mm", "Asia/Tokyo"), "2025-04-03 00:00", clock("YYYY-MM-DD HH:mm", "UTC"), "2025-04-03 00:00", "carry_mismatch", false},
		"a day and an instant":      {date(iso, "UTC"), "2025-04-03", clock("YYYY-MM-DD HH:mm", "UTC"), "2025-04-03 00:00", "carry_unverified", false},
		"a day and a text":          {date(iso, "UTC"), "2025-04-03", text, "2025-04-03", "carry_unverified", false},
		"texts with zeros":          {text, "001", text, "1", "carry_mismatch", false},
		"one text":                  {text, "001", text, "001", "", true},
		"numbers with zeros":        {whole, "001", whole, "1", "", false},
		"two kinds of number":       {whole, "+5", decimal, "5.0", "", false},
		"small and large":           {decimal, "-1.50e1000000000", decimal, "-.15e+1000000001", "", false},
		"two signs":                 {decimal, "-5", decimal, "5", "carry_mismatch", false},
		"nothing":                   {decimal, "-0.0", whole, "0", "", false},
		"other numbers":             {whole, "5", decimal, "5.1", "carry_mismatch", false},
		"a number and a text":       {whole, "5", text, "5", "carry_unverified", true},
		"one unit":                  {size("MB"), "3.20MB", size("MB"), "3.2", "", false},
		"two units":                 {size("MB"), "3.2", size("GB"), "3.2", "carry_unverified", true},
		"texts of two units":        {Field{Type: "text", Unit: "MB"}, "3.2", Field{Type: "text", Unit: "GB"}, "3.2", "carry_unverified", true},
		"texts of one unit":         {Field{Type: "text", Unit: "MB"}, "3.2", Field{Type: "text", Unit: "MB"}, "3.2", "", true},
		"a text with a unit":        {Field{Type: "text", Unit: "MB"}, "3.2", text, "3.2", "carry_unverified", true},
		"yes of two units":          {Field{Type: "bool", Unit: "a"}, "1", Field{Type: "bool", Unit: "b"}, "1", "carry_unverified", true},
		"yes of one unit":           {Field{Type: "bool", Unit: "a"}, "1a", Field{Type: "bool", Unit: "a"}, "1", "", false},
		"days of two units":         {Field{Type: "date", Format: iso, TZ: "UTC", Unit: "a"}, "2025-04-03", date(iso, "UTC"), "2025-04-03", "carry_unverified", true},
		"instants of two units":     {Field{Type: "datetime", Format: "YYYY-MM-DD HH:mm", TZ: "UTC", Unit: "a"}, "2025-04-03 00:00", clock("YYYY-MM-DD HH:mm", "UTC"), "2025-04-03 00:00", "carry_unverified", true},
		"yes and yes":               {Field{Type: "bool"}, "TRUE", Field{Type: "bool"}, "1", "", false},
		"yes and no":                {Field{Type: "bool"}, "true", Field{Type: "bool"}, "0", "carry_mismatch", false},
	} {
		l := fresh(t)
		left, right := table(l, c.left, "x", c.a), table(l, c.right, "x", c.b)
		_, err := l.CreateJoin(study, me, JoinRequest{head(l.id(), "", 0), JoinSpec{Left: l.side(left, "key"), Right: l.side(right, "key"), Cardinality: OneOne, Carry: []string{"x"}}})
		var why *library.Refused
		if errors.As(err, &why) != (c.refuse != "") || why != nil && !slices.Equal(why.Reasons, []string{c.refuse}) {
			t.Errorf("%s: got %v, want %q", name, err, c.refuse)
		}
		// A key that is a date pairs by the date too. Every other goes by its spelling.
		left, right = table(l, c.left, "key", c.a), table(l, c.right, "key", c.b)
		l.read(func(r *Reader) error {
			got, err := r.PreviewJoin(JoinSpec{Left: l.side(left, "key"), Right: l.side(right, "key"), Cardinality: OneOne})
			must(t, err)
			if (got.Pairs == 1) != c.paired {
				t.Errorf("%s: %d pairs", name, got.Pairs)
			}
			return nil
		})
	}
}
