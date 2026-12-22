package rawdata

import (
	"fmt"
	"slices"
	"strings"
	"testing"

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
		"precision":   {Threshold{">=", 3, PreFilter, 1, "after"}, units, steps},
		"precision ":  {Threshold{">=", 3, PreFilter, 0, "before"}, units, steps},
		"steps":       {Threshold{">=", 3, PreFilter, 0, "after"}, units, append(slices.Clone(steps), steps[0])},
		"units":       {Threshold{">=", 3, PreFilter, 0, "after"}, map[string][]string{"a": {"1", "1"}}, nil},
	} {
		_, err := c.t.Apply(c.units, c.steps)
		names(t, err, strings.TrimSpace(field))
	}
}
