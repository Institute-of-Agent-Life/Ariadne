package measure

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
)

type labelsExample struct {
	Records  map[string]string
	Versions []map[string]*string
}

type cellExample struct {
	Denominator, Numerator, Gap []string
	Excluded                    map[string]string
	Share                       *string
}

type t02 struct {
	dataset     refs.Ref
	definitions []refs.Ref
	identity    map[string]*refs.Ref
	coding      refs.Ref
	spec        Spec
}

// eight enters the eight comments of the example with three versions of the
// definition and three ways to treat two comments that look like one.
func (l *lab) eight(t testing.TB) t02 {
	t.Helper()
	in, out := example[labelsExample](t, "labels.json"), t02{}
	table := "id,text\n"
	for i := range 8 {
		id := fmt.Sprintf("r%d", i+1)
		table += id + "," + in.Records[id] + "\n"
	}
	out.dataset = l.data(table)
	for i := range 3 {
		m := tone("positive", "negative")
		m.Statement = fmt.Sprintf("被迫补救，第 %d 稿", i+1)
		out.definitions = append(out.definitions, l.define("rework", i, m))
	}
	for v, d := range out.definitions {
		for i := range 8 {
			if id := fmt.Sprintf("r%d", i+1); in.Versions[v][id] != nil {
				l.judge(out.dataset, nil, d, id, *in.Versions[v][id])
			}
		}
	}
	out.identity = map[string]*refs.Ref{}
	for _, how := range []string{coding.Merge, coding.Keep, coding.Exclude} {
		out.identity[how] = l.grouped(out.dataset, how, "r1", "r2")
	}
	out.coding = l.snap(out.dataset, out.definitions...)
	out.spec = Spec{Dataset: out.dataset, Definition: out.definitions[0], Coding: out.coding, Identity: out.identity[coding.Merge],
		Denominator: l.counting(Counting{}), Policy: l.policy(Handling{Kind: Keep}), Score: share("positive")}
	return out
}

func (x t02) cell(identity string, version int) Spec {
	s := x.spec
	s.Identity, s.Definition = x.identity[identity], x.definitions[version-1]
	return s
}

func TestP11_T02_Cross(t *testing.T) {
	t.Parallel()
	want := example[struct{ T02 map[string]json.RawMessage }](t, "expected.json").T02
	l := fresh(t)
	x := l.eight(t)
	at := map[string]refs.Ref{}
	expected := map[string]cellExample{}
	for _, identity := range []string{coding.Merge, coding.Keep, coding.Exclude} {
		for v := 1; v <= 2; v++ {
			name := fmt.Sprint(identity, v)
			var w cellExample
			must(t, json.Unmarshal(want[name], &w))
			expected[name], at[name] = w, l.measure("", 0, x.cell(identity, v))
			r := l.computed(at[name]).row(t, Whole)
			t.Log(name, brief(r))
			equal(t, []any{r.Share, l.short(x.dataset, r.Gap...)}, []any{w.Share, strings.Join(w.Gap, " ")})
			equal(t, l.with(x.dataset, r, func(e Entry) bool { return e.Status != coding.Excluded }), strings.Join(w.Denominator, " "))
			equal(t, l.with(x.dataset, r, positive), strings.Join(w.Numerator, " "))
			excluded := map[string]string{}
			for _, e := range r.Entries {
				if e.Status == coding.Excluded {
					excluded[l.short(x.dataset, ids(e.Items)...)] = e.Reason
				}
			}
			equal(t, excluded, w.Excluded)
		}
	}
	equal(t, l.computed(at["keep2"]).row(t, Whole).Reasons, []string{NoLabels}) // no share is made up for it

	diff := func(a, b string) *Diff {
		t.Helper()
		d, err := l.Diff(study, me, at[a], at[b])
		must(t, err)
		return d
	}
	items := func(d *Diff) string {
		out := []string{}
		for _, i := range d.Items {
			out = append(out, l.short(x.dataset, i.Item)+":"+strings.Join(i.Kinds, "+"))
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	// What did not change is the same for both, so the difference has one source.
	d := diff("merge1", "merge2")
	equal(t, []any{d.Verdict, d.Component, len(d.Parts), d.Cross, items(d)}, []any{OneChanged, "definition", 1, nil, "r3:label"})
	d = diff("merge1", "keep1")
	equal(t, []any{d.Verdict, d.Component, len(d.Parts), items(d)}, []any{OneChanged, "identity", 1, "r2:entered+group"})
	d = diff("keep1", "exclude1")
	equal(t, []any{d.Component, items(d)}, []any{"identity", "r1:left r2:left"})
	equal(t, diff("merge1", "merge1").Verdict, Same)

	// Two changes have four cells, and each is worked out by itself.
	d = diff("merge1", "keep2")
	equal(t, []any{d.Verdict, d.Text, d.Component}, []any{TwoChanged, "两项同时变化", ""})
	for i, name := range []string{"merge1", "keep1", "merge2", "keep2"} {
		c := d.Cross.Cells[i]
		equal(t, []any{c.Rows[0].Share, l.short(x.dataset, c.Gap...)}, []any{expected[name].Share, strings.Join(expected[name].Gap, " ")})
	}
	again, err := l.Cross(study, me, CrossRequest{at["exclude1"], Axis(d.Parts[0]), Axis(d.Parts[1])})
	must(t, err)
	equal(t, again.Cells, d.Cross.Cells)
	_, err = l.Cross(study, me, CrossRequest{at["merge1"], Axis(d.Parts[0]), Axis(d.Parts[0])})
	names(t, err, "component")
	_, err = l.Cross(study, me, CrossRequest{at["merge1"], Axis(d.Parts[0]), Axis{"dataset", json.RawMessage(text(t, x.dataset)), json.RawMessage(text(t, x.dataset))}})
	refused(t, err, NotCrossable)

	// With three changes nobody says which one it was.
	three := x.cell(coding.Keep, 2)
	three.Score.Direction = "-"
	at["three"] = l.measure("", 0, three)
	d = diff("merge1", "three")
	equal(t, []any{d.Verdict, d.Text, d.Cross, d.Component}, []any{ManyChanged, "多项同时变化，不归因", nil, ""})
	equal(t, d.Axes, [][2]string{{"definition", "identity"}, {"definition", "score.direction"}, {"identity", "score.direction"}})

	// One comment more and one less give the same number.
	at["keep3"] = l.measure("", 0, x.cell(coding.Keep, 3))
	d = diff("keep1", "keep3")
	equal(t, []any{d.Offsetting, d.Rows[0].Offsetting, d.Rows[0].A.Share, d.Rows[0].B.Share, items(d)}, []any{true, true, "3/8", "3/8", "r3:label r4:label"})
	if diff("merge1", "merge2").Offsetting || diff("keep1", "keep1").Offsetting {
		t.Fatal("nothing cancelled out")
	}

	// In the other direction the same count is another score.
	turned := x.cell(coding.Keep, 3)
	turned.Score.Direction = "-"
	at["turned"] = l.measure("", 0, turned)
	t.Run("another direction", func(t *testing.T) {
		d := diff("keep1", "turned")
		equal(t, []any{d.Offsetting, d.Rows[0].A.Share, d.Rows[0].B.Share, d.Rows[0].A.Score, d.Rows[0].B.Score, items(d)}, []any{false, "3/8", "3/8", "0.375", "0.625", "r3:label r4:label"})
	})

	// Somebody could not tell about the comment that was missing. That is no gap,
	// and no no either.
	before := l.computed(at["keep2"])
	l.judge(x.dataset, nil, x.definitions[1], "r2", unsure)
	equal(t, l.computed(at["keep2"]).Rows, before.Rows) // what was measured stays what it was
	next := x.cell(coding.Keep, 2)
	next.Coding = l.snapped(x.coding.ID, 1, x.dataset, x.definitions[1])
	at["variant"] = l.measure("", 0, next)
	r := l.computed(at["variant"]).row(t, Whole)
	equal(t, brief(r), "1 8 1 - - undetermined")
	equal(t, []string{l.with(x.dataset, r, func(e Entry) bool { return e.Status == coding.Undetermined }), l.with(x.dataset, r, func(e Entry) bool { return e.Value != nil && *e.Value == "0" })},
		[]string{"r2", "r3 r4 r5 r6 r7 r8"})
	equal(t, len(r.Gap), 0)

	// The new snapshot kept the other layers, so for those it is no change.
	same := x.cell(coding.Keep, 1)
	same.Coding = next.Coding
	at["same"] = l.measure("", 0, same)
	equal(t, diff("keep1", "same").Verdict, Same)
	equal(t, []any{diff("keep1", "variant").Component, diff("keep2", "variant").Component}, []any{"definition", "coding"})
	// The new one can stand in for the old one in all four cells, but not the other way
	// round. So whoever comes first, the first and the last are what was measured.
	there, back := diff("merge1", "variant"), diff("variant", "merge1")
	for i := range 4 {
		equal(t, there.Cross.Cells[i].Rows, back.Cross.Cells[3-i].Rows)
	}
	equal(t, []any{len(there.Parts), there.Cross.Cells[0].Rows, there.Cross.Cells[3].Rows}, []any{2, l.computed(at["merge1"]).Rows, l.computed(at["variant"]).Rows})
	// Of two snapshots without the layer of the other, neither can. What does not go
	// together says so, and the rest is there.
	lone := func(version int) refs.Ref {
		s := x.cell(coding.Keep, version)
		s.Coding = l.snap(x.dataset, s.Definition)
		return l.measure("", 0, s)
	}
	at["only1"], at["only3"] = lone(1), lone(3)
	d = diff("only1", "only3")
	got := []string{}
	for _, c := range d.Cross.Cells {
		got = append(got, fmt.Sprint(len(c.Rows), c.Reason))
	}
	equal(t, []any{d.Component, d.Axes, got}, []any{"", [][2]string{}, []string{"1", "0layer_missing", "0layer_missing", "1"}})
	later := x.cell(coding.Merge, 3)
	later.Coding = l.snapped(l.measurementOf(at["only1"]).Coding.ID, 1, x.dataset, x.definitions[2])
	at["later"] = l.measure("", 0, later)
	equal(t, []any{len(diff("only1", "later").Parts), diff("only1", "later").Cross.Cells[3].Rows}, []any{2, l.computed(at["later"]).Rows})
	// A share takes no weight but one. A mean does.
	mean := x.spec
	mean.Score = Score{"+", []Weight{{"positive", "2"}}, Mean, Leave}
	at["mean"] = l.measure("", 0, mean)
	d = diff("merge1", "mean")
	equal(t, []any{d.Verdict, len(d.Rows), d.Cross.Cells[0].Rows, len(d.Cross.Cells[2].Rows), d.Cross.Cells[3].Rows}, []any{TwoChanged, 1, l.computed(at["merge1"]).Rows, 0, l.computed(at["mean"]).Rows})
	for i, c := range d.Cross.Cells {
		if (c.Reason == "") != (i != 2) {
			t.Fatal(i, c.Reason)
		}
	}

	// A judgment that was missing adds nothing, and still there is a score by now.
	l.judge(x.dataset, nil, x.definitions[1], "r2", "negative")
	next.Coding = l.snapped(x.coding.ID, 2, x.dataset, x.definitions[1])
	at["filled"] = l.measure("", 0, next)
	t.Run("no gap any more", func(t *testing.T) {
		d := diff("keep2", "filled")
		equal(t, []any{brief(l.computed(at["keep2"]).row(t, Whole)), brief(l.computed(at["filled"]).row(t, Whole)), items(d), d.Offsetting}, []any{"1 8 0 - - not_covered", "1 8 0 1/8 0.125", "r2:label", false})
	})

	// Another dataset is only listed beside it.
	other := l.data("id,text\nr1,别的\n")
	l.labelled(other, x.definitions[0], "r1:positive")
	far := x.spec
	far.Dataset, far.Coding, far.Identity = other, l.snap(other, x.definitions[0]), nil
	at["far"] = l.measure("", 0, far)
	d = diff("merge1", "far")
	equal(t, []any{d.Verdict, d.Cross, d.Component, len(d.Axes)}, []any{NotCrossable, nil, "", 0})
}

func TestP11_R08_08_Score(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,app,account\na,很慢,1,p\nb,很慢又闪退,1,p\nc,闪退,1,q\nd,还行,1,\ne,慢,2,r\nf,NA,2,r\ng,不错,3,s\nh,不知道,4,s\ni,没有版本,,t\n")
	d := l.define("", 0, tone("slow", "crash"))
	l.labelled(dataset, d, "a:slow c:crash e:slow h:? i:slow")
	l.judge(dataset, nil, d, "b", "slow", "crash")
	for _, name := range []string{"d", "g"} {
		l.judge(dataset, nil, d, name)
	}
	x := Spec{Dataset: dataset, Definition: d, Coding: l.snap(dataset, d), Denominator: l.counting(Counting{Per: "app"}), Policy: l.policy(Handling{Kind: Keep})}
	weigh := func(direction, aggregate, missing string, slow, crash json.Number) Score {
		return Score{direction, []Weight{{"slow", slow}, {"crash", crash}}, aggregate, missing}
	}
	for _, c := range []struct {
		score          Score
		one, two, last string
		formula        string
	}{
		{share("slow"), "2 4 0 2/4 0.5", "1 1 0 1/1 1", "0 1 0 0/1 0", "带「slow」的评论 2 ÷ 分母 4；方向 +，得分 = 占比 = 0.5；权重 slow×1；未定 0，留在分母，不算成否，也不给单一得分；没有评论时不给分"},
		{weigh("-", Share, Leave, "1", "1"), "3 4 0 3/4 0.25", "1 1 0 1/1 0", "0 1 0 0/1 1", "带「crash」或「slow」的评论 3 ÷ 分母 4；方向 -，得分 = 1 − 占比 = 0.25；权重 crash×1、slow×1；未定 0，留在分母，不算成否，也不给单一得分；没有评论时不给分"},
		{weigh("+", Mean, Leave, "0.1", "2"), "4.2 4 0 - 1.05", "0.1 1 0 - 0.1", "0 1 0 - 0", "权重之和 4.2 ÷ 评论 4；方向 +，得分 = 均值 = 1.05；权重 crash×2、slow×0.1；未定 0，留在分母，不算成否，也不给单一得分；没有评论时不给分"},
		{weigh("-", Sum, Zero, "0.1", "2"), "4.2 4 0 - -4.2", "0.1 1 0 - -0.1", "0 1 0 - 0", "评论 4 的权重之和 4.2；方向 -，得分 = −总和 = -4.2；权重 crash×2、slow×0.1；未定 0，留在分母，不算成否，也不给单一得分；收集完整而没有评论时记 0"},
	} {
		x.Score = c.score
		m := l.measure("", 0, x)
		r := l.computed(m)
		equal(t, []string{brief(r.row(t, "1")), brief(r.row(t, "2")), brief(r.row(t, "3"))}, []string{c.one, c.two, c.last})
		equal(t, l.short(dataset, r.NoUnit...), "i") // it does not say of what version it is
		e, err := l.Explain(study, me, m, "1")
		must(t, err)
		if e.Formula != c.formula || strings.Contains(e.Formula, "\n") {
			t.Fatalf("got  %s\nwant %s", e.Formula, c.formula)
		}
	}
	// A comment without a text cannot be judged, and one that nobody could tell is no no.
	x.Score = share("slow")
	r := l.computed(l.measure("", 0, x))
	equal(t, l.with(dataset, r.row(t, "2"), func(e Entry) bool { return e.Status == coding.Excluded && e.Reason != "" }), "f")
	equal(t, brief(r.row(t, "4")), "0 1 1 - - undetermined")
	x.Policy = l.policy(Handling{Kind: Without})
	none := l.computed(l.measure("", 0, x)).row(t, "4")
	equal(t, []any{brief(none), none.Missing}, []any{"0 0 1 - - no_records", rawdata.NotApplicable})

	// An account counts once, and has a label if one of its comments has it.
	x.Policy, x.Denominator = l.policy(Handling{Kind: Keep}), l.counting(Counting{Unit: PerAccount, Per: "app"})
	accounts := l.computed(l.measure("", 0, x))
	one := accounts.row(t, "1")
	equal(t, brief(one), "1 2 0 - - unclear") // of one comment nobody knows the account
	equal(t, []any{one.Entries[slices.IndexFunc(one.Entries, func(e Entry) bool { return e.Status == Unclear })].Lacks, one.Missing}, []any{[]string{"account"}, rawdata.Unknown})
	// What each of its comments is stays there, whatever the account is.
	two := accounts.row(t, "2")
	e, f := l.said(dataset, two, "e"), l.said(dataset, two, "f")
	equal(t, []any{brief(two), two.Entries[0].Status, e.Status, e.Labels, f.Status, f.Reason, f.Labels}, []any{"1 1 0 1/1 1", coding.Labelled, coding.Labelled, []string{"slow"}, coding.Excluded, "text_missing", []string{}})

	for name, c := range map[string]struct {
		change func(*Score)
		field  string
	}{
		"direction":        {func(s *Score) { s.Direction = "" }, "score.direction"},
		"aggregate":        {func(s *Score) { s.Aggregate = "median" }, "score.aggregate"},
		"missing":          {func(s *Score) { s.Missing = "" }, "score.missing"},
		"share of nothing": {func(s *Score) { s.Missing = Zero }, "score.missing"},
		"no weights":       {func(s *Score) { s.Weights = nil }, "score.weights"},
		"weight of share":  {func(s *Score) { s.Weights[0].Weight = "2" }, "score.weights"},
		"weight twice":     {func(s *Score) { s.Weights = append(s.Weights, s.Weights[0]) }, "score.weights"},
		"no number":        {func(s *Score) { s.Weights[0].Weight = "0.12345678901234567" }, "score.weights"},
	} {
		t.Run(name, func(t *testing.T) {
			y := x
			y.Score = share("slow")
			c.change(&y.Score)
			_, err := l.SaveMeasurement(study, me, MeasurementRequest{l.head("", 0), y})
			names(t, err, c.field)
		})
	}
	y := x
	y.Score = share("fast")
	_, err := l.SaveMeasurement(study, me, MeasurementRequest{l.head("", 0), y})
	refused(t, err, "unknown_label:fast")
}

func TestFilter(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,app\na,很慢,1\nb,不错,2\nc,还行,\n")
	d := l.define("", 0, tone("slow", "crash"))
	l.labelled(dataset, d, "a:slow")
	l.judge(dataset, nil, d, "b")
	l.judge(dataset, nil, d, "c")
	x := Spec{Dataset: dataset, Definition: d, Coding: l.snap(dataset, d), Policy: l.policy(Handling{Kind: Keep}), Score: share("slow")}
	row := func(e ruleset.Expr) *Row {
		t.Helper()
		x.Denominator = l.counting(Counting{Filter: &e})
		return l.computed(l.measure("", 0, x)).row(t, Whole)
	}
	r := row(ruleset.Expr{ContainsAny: []string{"慢", "错"}})
	equal(t, []string{brief(r), l.with(dataset, r, func(e Entry) bool { return e.Status == coding.Excluded && e.Reason == filtered })}, []string{"1 2 0 1/2 0.5", "c"})
	// The comment without a version is neither in nor out, so there is no share.
	r = row(ruleset.Expr{Field: "app", In: []string{"1"}})
	equal(t, []any{brief(r), r.Missing}, []any{"1 1 0 - - unclear", rawdata.Unknown})
	for _, e := range r.Entries {
		if e.Status == Unclear {
			equal(t, []any{l.short(dataset, ids(e.Items)...), e.Lacks}, []any{"c", []string{"field:app"}})
		}
	}
	bad := ruleset.Expr{Label: "fast"}
	x.Denominator = l.counting(Counting{Filter: &bad})
	_, err := l.SaveMeasurement(study, me, MeasurementRequest{l.head("", 0), x})
	refused(t, err, "unknown_label:fast")
	_, err = l.SaveDenominator(study, me, DenominatorRequest{l.head("", 0), Counting{Unit: PerRecord, Per: Whole, Filter: &ruleset.Expr{}}})
	names(t, err, "expr")

	// Of one comment of an account nobody knows the version, and another one is not
	// judged yet. That is a gap all the same.
	dataset = l.data("id,text,app,account\ng,不错,1,s\nh,很好,,s\n")
	l.judge(dataset, nil, d, "h")
	x.Dataset, x.Coding = dataset, l.snap(dataset, d)
	x.Denominator = l.counting(Counting{Unit: PerAccount, Filter: &ruleset.Expr{Field: "app", In: []string{"1"}}})
	r = l.computed(l.measure("", 0, x)).row(t, Whole)
	equal(t, []any{l.short(dataset, r.Gap...), r.Reasons, l.said(dataset, r, "g").Status, l.said(dataset, r, "h").Lacks}, []any{"g", []string{NotClear, NoLabels}, coding.NotCovered, []string{"field:app"}})
}

// settled says what a merged group is whose members disagree. Without claims nobody can
// tell.
func (l *lab) settled(dataset, identity, definition refs.Ref, claims coding.Labels) {
	l.t.Helper()
	var u coding.Unit
	l.read(func(r *Reader) error {
		list, err := r.Units(dataset, &identity, definition)
		for _, x := range list {
			if x.Conflict {
				u = x
			}
		}
		return err
	})
	must(l.t, l.Coding.ResolveGroup(study, me, coding.ResolveRequest{RequestID: l.next(), Resolution: coding.Resolution{Identity: identity, Definition: definition, StateSHA256: u.StateSHA256, Claims: claims, Reason: "原文如此"}}))
}

// The parts of a merged comment can say different things. Then it waits for the
// word of the researcher, which holds until one of them is judged anew.
func TestMergedParts(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text\na,闪退后重写\nb,闪退后重写\nc,还行\n")
	d := l.define("", 0, tone("positive", "negative"))
	l.labelled(dataset, d, "a:positive b:negative c:negative")
	x := Spec{Dataset: dataset, Definition: d, Identity: l.grouped(dataset, coding.Merge, "a", "b"), Denominator: l.counting(Counting{}), Policy: l.policy(Handling{Kind: Keep}), Score: share("positive")}
	row := func(conflict bool) string {
		t.Helper()
		x.Coding = l.snap(dataset, d)
		r := l.computed(l.measure("", 0, x)).row(t, Whole)
		a, b := l.said(dataset, r, "a"), l.said(dataset, r, "b")
		equal(t, []any{a.Conflict, b.Status, b.Reason, b.Into}, []any{conflict, coding.Excluded, coding.Merge, l.items(dataset, "a")[0]})
		return brief(r)
	}
	equal(t, row(true), "0 2 1 - - undetermined")
	l.settled(dataset, *x.Identity, d, l.says(dataset, "a", "positive"))
	equal(t, row(false), "1 2 0 1/2 0.5")
	// It is about this list of groups and not another.
	same := x.Identity
	x.Identity = l.grouped(dataset, coding.Merge, "a", "b")
	equal(t, row(true), "0 2 1 - - undetermined")
	x.Identity = same
	equal(t, row(false), "1 2 0 1/2 0.5")
	l.judge(dataset, nil, d, "b", "negative")
	equal(t, row(true), "0 2 1 - - undetermined")
	// That nobody could tell what both are is no conflict.
	l.judge(dataset, nil, d, "a", unsure)
	l.judge(dataset, nil, d, "b", unsure)
	equal(t, row(false), "0 2 1 - - undetermined")
}

// Two definitions with the same words are two. What somebody judged by one says nothing
// about the other.
func TestSameWords(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text\na,很慢\n")
	p, q := l.define("", 0, tone("slow")), l.define("", 0, tone("slow"))
	equal(t, p.SHA256, q.SHA256)
	l.labelled(dataset, p, "a:slow")
	l.judge(dataset, nil, q, "a")
	x := Spec{Dataset: dataset, Definition: p, Coding: l.snap(dataset, p, q), Denominator: l.counting(Counting{}), Policy: l.policy(Handling{Kind: Keep}), Score: share("slow")}
	y := x
	y.Definition = q
	d, err := l.Diff(study, me, l.measure("", 0, x), l.measure("", 0, y))
	must(t, err)
	equal(t, []any{d.Verdict, d.Component, d.Rows[0].A.Score, d.Rows[0].B.Score}, []any{OneChanged, "definition", "1", "0"})
	// A policy with the same words is the same.
	y = x
	y.Policy = l.policy(Handling{Kind: Keep})
	d, err = l.Diff(study, me, l.measure("", 0, x), l.measure("", 0, y))
	must(t, err)
	equal(t, d.Verdict, Same)
}

func TestSnapshot(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text\na,很慢\nb,闪退\nc,不错\nd,还行\n")
	old, next := l.define("", 0, tone("slow", "crash")), l.define("", 0, tone("lag"))
	l.labelled(dataset, old, "a:slow b:crash c:slow")
	dev, err := l.Coding.SaveSet(study, me, coding.SetRequest{Head: l.head("", 0), Role: coding.Dev, Dataset: dataset, Selection: coding.Selection{Purposive: l.items(dataset, "c", "d")}})
	must(t, err)
	set, err := l.Coding.OpenSet(study, me, coding.Named{RequestID: l.next(), Set: dev.Ref.ID, SetSHA256: dev.Ref.SHA256})
	must(t, err)
	l.judge(dataset, &set.Ref, old, "d", "slow")
	ask := func(change func(*CodingRequest)) (*Coding, error) {
		q := CodingRequest{Head: l.head("", 0), Dataset: dataset, LastSeq: l.last(dataset), Layers: []LayerRequest{{Definition: old, Sources: judged}}}
		change(&q)
		o, err := l.SaveCoding(study, me, q)
		if err != nil {
			return nil, err
		}
		x, err := refs.Read[Coding](o)
		return &x, err
	}
	// An item is only in it if its judgment comes from a source that is named.
	x, err := ask(func(*CodingRequest) {})
	must(t, err)
	equal(t, l.short(dataset, x.Layers[0].LeftOut...), "d")
	x, err = ask(func(q *CodingRequest) { q.Layers[0].Sources = []Source{{Kind: Judged, Set: &set.Ref}} })
	must(t, err)
	equal(t, l.short(dataset, x.Layers[0].LeftOut...), "a b c")

	// The researcher says which label is which.
	mapped := func(reason string, pairs ...string) func(*CodingRequest) {
		return func(q *CodingRequest) {
			q.Layers[0] = LayerRequest{next, judged, &Mapping{old, renamed(pairs...), reason}}
		}
	}
	x, err = ask(mapped("只是改名", "slow", "lag", "crash", "lag"))
	must(t, err)
	equal(t, x.Layers[0].LabelMap.By, me)
	given, err := l.labels(study, &x.Layers[0])
	must(t, err)
	for _, s := range given.States {
		equal(t, []any{s.Mapped, s.Labels.IDs(), s.Definition}, []any{true, []string{"lag"}, next})
	}
	equal(t, len(given.States), 3)
	_, err = ask(mapped("只是改名", "slow", "lag"))
	refused(t, err, "mapping_missing:crash")
	_, err = ask(mapped(" ", "slow", "lag", "crash", "lag"))
	refused(t, err, "reason_missing")
	for _, pairs := range [][]string{{"slow", "fast"}, {"fast", "lag"}, {"slow", "lag", "crash", "lag", "slow", "lag"}, nil} {
		_, err = ask(mapped("只是改名", pairs...))
		names(t, err, "label_map")
	}

	other := l.data("id,text\na,别的\n")
	theirs, err := l.Coding.SaveSet(study, me, coding.SetRequest{Head: l.head("", 0), Role: coding.Dev, Dataset: other, Selection: coding.Selection{Purposive: l.items(other, "a")}})
	must(t, err)
	_, err = ask(func(q *CodingRequest) { q.Layers[0].Sources = []Source{{Kind: Judged, Set: &theirs.Ref}} })
	refused(t, err, "other_dataset")
	for name, sources := range map[string][]Source{"none": nil, "twice": {{Kind: Judged}, {Kind: Judged}}, "unknown": {{Kind: "guess"}}, "no run": {{Kind: Ran}}} {
		t.Run(name, func(t *testing.T) {
			_, err := ask(func(q *CodingRequest) { q.Layers[0].Sources = sources })
			names(t, err, "sources")
		})
	}
	// Somebody judged something that the researcher has not seen here.
	var late *coding.Outdated
	if _, err = ask(func(q *CodingRequest) { q.LastSeq-- }); !errors.As(err, &late) || late.LastSeq != l.last(dataset) {
		t.Fatal(err)
	}
	l.judge(dataset, nil, old, "a")
	q := CodingRequest{Head: l.head("", 0), Dataset: dataset, LastSeq: l.last(dataset), Layers: []LayerRequest{{Definition: old, Sources: judged}}}
	before := tree(t, l.dir)
	_, err = l.SaveCoding(study, bot, q)
	is(t, err, refs.ErrIdentity)
	equal(t, tree(t, l.dir), before) // not even the labels are there
	first, err := l.SaveCoding(study, me, q)
	must(t, err)
	l.judge(dataset, nil, old, "a")
	second, err := l.SaveCoding(study, me, q) // the answer got lost, and the log went on
	must(t, err)
	equal(t, second.Ref, first.Ref)

	// A definition that nobody made a layer for cannot be measured with.
	y := Spec{Dataset: dataset, Definition: next, Coding: first.Ref, Denominator: l.counting(Counting{}), Policy: l.policy(Handling{Kind: Keep}), Score: share("lag")}
	_, err = l.SaveMeasurement(study, me, MeasurementRequest{l.head("", 0), y})
	refused(t, err, "layer_missing")
	y.Definition, y.Dataset, y.Score = old, other, share("slow")
	_, err = l.SaveMeasurement(study, me, MeasurementRequest{l.head("", 0), y})
	names(t, err, "coding")
}

func TestDenominator(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	for name, c := range map[string]struct {
		c     Counting
		field string
	}{
		"nobody guesses the units": {Counting{Unit: PerRecord}, "per"},
		"unknown":                  {Counting{Unit: "word", Per: Whole}, "unit"},
		"event of no unit":         {Counting{Unit: PerRecord, Per: Whole, Events: []Happened{{"1", day("2025-05-04")}}}, "events"},
		"two events of one unit":   {Counting{Unit: PerRecord, Per: "app", Events: []Happened{{"1", day("2025-05-04")}, {"1", day("2025-05-05")}}}, "events"},
		"event at no time":         {Counting{Unit: PerRecord, Per: "app", Events: []Happened{{Unit: "1"}}}, "events"},
		"issues without any":       {Counting{Unit: PerIssue, Per: Whole}, "issues"},
		"issues of records":        {Counting{Unit: PerRecord, Per: Whole, Issues: []refs.Ref{{Kind: "issue"}}}, "issues"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := l.SaveDenominator(study, me, DenominatorRequest{l.head("", 0), c.c})
			names(t, err, c.field)
		})
	}
	if _, err := l.SaveDenominator(study, me, DenominatorRequest{l.head("", 0), Counting{Unit: PerRecord, Per: Whole, Threshold: &rawdata.Threshold{Op: "="}}}); err == nil {
		t.Fatal("a threshold that is none")
	}
	_, err := l.SaveDenominator(study, bot, DenominatorRequest{l.head("", 0), Counting{Unit: PerRecord, Per: Whole}})
	is(t, err, refs.ErrIdentity)

	// Two problems in one comment are two issues, and a comment about none counts not.
	dataset := l.data("id,text\na,闪退也很慢\nb,很慢\nc,还行\n")
	d := l.define("", 0, tone("angry"))
	l.labelled(dataset, d, "a:angry")
	l.judge(dataset, nil, d, "b")
	l.judge(dataset, nil, d, "c")
	crash, slow := l.issue(dataset, "a", "闪退", 0), l.issue(dataset, "a", "很慢", 3)
	x := Spec{Dataset: dataset, Definition: d, Coding: l.snap(dataset, d), Policy: l.policy(Handling{Kind: Keep}), Score: share("angry"),
		Denominator: l.counting(Counting{Unit: PerIssue, Issues: []refs.Ref{crash, slow}})}
	r := l.computed(l.measure("", 0, x)).row(t, Whole)
	equal(t, brief(r), "2 2 0 2/2 1")
	equal(t, l.aside(dataset, r, noIssue), "b c")
	// A comment that still counts can count for less, or for something else.
	issues := func(list ...refs.Ref) refs.Ref {
		x.Denominator = l.counting(Counting{Unit: PerIssue, Issues: list})
		return l.measure("", 0, x)
	}
	two, first, second := issues(crash, slow), issues(crash), issues(slow)
	for _, c := range []struct {
		a, b refs.Ref
		want string
	}{
		{two, first, "2/2 1/1 false [left] 2 1"},
		{first, two, "1/1 2/2 false [entered] 1 2"},
		{first, second, "1/1 1/1 true [entered left] 1 1"},
	} {
		t.Run(c.want, func(t *testing.T) {
			d, err := l.Diff(study, me, c.a, c.b)
			must(t, err)
			if len(d.Items) != 1 || d.Items[0].Item != l.items(dataset, "a")[0] {
				t.Fatal(text(t, d.Items))
			}
			in := func(s []Side) int {
				return strings.Count(text(t, s), `"`+crash.ID+`"`) + strings.Count(text(t, s), `"`+slow.ID+`"`)
			}
			equal(t, fmt.Sprint(*d.Rows[0].A.Share, " ", *d.Rows[0].B.Share, " ", d.Offsetting, " ", d.Items[0].Kinds, " ", in(d.Items[0].A), " ", in(d.Items[0].B)), c.want)
		})
	}

	// The second version of a comment does not mention the issue of the first.
	b1, s1 := l.enter("edited", "2025-01-01", "2025-05-01", "id,text\ne,闪退\n")
	b2, s2 := l.enter("edited", "2025-01-01", "2025-06-01", "id,text\ne,还行\n")
	both := l.pick(rawdata.PerVersion, []refs.Ref{b1, b2}, []refs.Ref{s1, s2})
	l.read(func(r *Reader) error {
		f, err := r.Frame(both)
		if err == nil {
			for _, i := range f.Items {
				l.id[fmt.Sprintf("%s v%d", both.ID, i.Version)] = i.ID
			}
			delete(l.id, both.ID+" e")
		}
		return err
	})
	old := l.record(both, "v1")
	o, err := l.Raw.SaveIssue(study, me, rawdata.IssueRequest{Head: l.head("", 0), Topic: "闪退", States: []rawdata.Said{
		{Record: old, State: rawdata.New, Quote: &rawdata.Quote{Record: old, Span: library.Span{0, 2}, Quote: "闪退"}}, {Record: l.record(both, "v2"), State: rawdata.NotMentioned}}})
	must(t, err)
	l.labelled(both, d, "v1:angry v2:angry")
	y := x
	y.Dataset, y.Coding, y.Denominator = both, l.snap(both, d), l.counting(Counting{Unit: PerIssue, Issues: []refs.Ref{o.Ref}})
	r = l.computed(l.measure("", 0, y)).row(t, Whole)
	equal(t, []string{brief(r), l.aside(both, r, noIssue)}, []string{"1 1 0 1/1 1", "v2"})

	x.Denominator = l.counting(Counting{Unit: PerRow})
	_, err = l.SaveMeasurement(study, me, MeasurementRequest{l.head("", 0), x})
	refused(t, err, "join_missing_or_ambiguous")
}

// A comment that is left out no longer speaks for its account, although another does.
func TestLeftBesideAnother(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,account\na,很慢,p\nb,真慢,p\n")
	d := l.define("", 0, tone("slow"))
	l.labelled(dataset, d, "a:slow b:slow")
	x := Spec{Dataset: dataset, Definition: d, Coding: l.snap(dataset, d), Policy: l.policy(Handling{Kind: Keep}), Score: share("slow"), Denominator: l.counting(Counting{Unit: PerAccount})}
	both := l.measure("", 0, x)
	x.Denominator = l.counting(Counting{Unit: PerAccount, Filter: &ruleset.Expr{ContainsAny: []string{"很"}}})
	r, err := l.Diff(study, me, both, l.measure("", 0, x))
	must(t, err)
	if len(r.Items) != 1 || r.Items[0].Item != l.items(dataset, "b")[0] {
		t.Fatal(text(t, r.Items))
	}
	equal(t, []any{*r.Rows[0].A.Share, *r.Rows[0].B.Share, r.Items[0].Kinds, len(r.Items[0].A[0].Objects), len(r.Items[0].B[0].Objects)}, []any{"1/1", "1/1", []string{Left}, 1, 0})
}

// A comment that belongs to two rows of the other table counts twice, and one that
// belongs to none does not count.
func TestJoinedRows(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	side := func(table string) rawdata.Side {
		b, s := l.enter("store"+l.next(), "2025-01-01", "2025-12-01", table)
		o, err := l.Raw.SetMeaning(study, me, rawdata.MeaningRequest{RequestID: l.next(), Batch: b, Meaning: rawdata.Meaning{Unit: "一条记录", GeneratedBy: "采集程序", Population: "写过评论的人"}})
		must(t, err)
		return rawdata.Side{Ref: b, Schema: s, RowMeaning: o.Ref, Keys: []string{"order"}}
	}
	left := side("id,text,order\na,很慢,o1\nb,还行,o2\nc,很慢,o3\n")
	joins := []refs.Ref{}
	for _, table := range []string{"id,text,order\np,一件,o1\nq,两件,o1\nr,三件,o2\n", "id,text,order\nu,一次,o1\n"} {
		o, err := l.Raw.CreateJoin(study, me, rawdata.JoinRequest{Head: l.head("", 0), JoinSpec: rawdata.JoinSpec{Left: left, Right: side(table), Cardinality: rawdata.OneMany}})
		must(t, err)
		joins = append(joins, o.Ref)
	}
	d := l.define("", 0, tone("slow"))
	c := Counting{Unit: PerRow, Threshold: &rawdata.Threshold{Op: ">=", Value: 4, CountBasis: rawdata.PreFilter, Rounding: "before"}}
	ask := func(joins ...refs.Ref) (refs.Ref, error) {
		o, err := l.Raw.CreateDataset(study, me, rawdata.DatasetRequest{RequestID: l.next(), Joins: joins, Selection: rawdata.Selection{
			Batches: []refs.Ref{left.Ref}, Schemas: []refs.Ref{left.Schema}, AsOf: day("2025-12-31"), CountBasis: rawdata.PerCapture, Deleted: "exclude"}})
		must(t, err)
		l.learn(o.Ref)
		l.labelled(o.Ref, d, "a:slow c:slow")
		l.judge(o.Ref, nil, d, "b")
		x := Spec{Dataset: o.Ref, Definition: d, Coding: l.snap(o.Ref, d), Denominator: l.counting(c), Policy: l.policy(Handling{Kind: Bound}), Score: share("slow")}
		o, err = l.SaveMeasurement(study, me, MeasurementRequest{l.head("", 0), x})
		return o.Ref, err
	}
	m, err := ask(joins[0])
	must(t, err)
	r := l.computed(m).row(t, Whole)
	equal(t, []any{brief(r), r.Threshold.Pre, r.Threshold.Post}, []any{"2 3 0 - - below_threshold", 3, 3})
	c.Threshold.Value = 3
	m, err = ask(joins[0])
	must(t, err)
	all := l.computed(m)
	equal(t, brief(all.row(t, Whole)), "2 3 0 2/3 0.6666666666666666")
	equal(t, l.aside(all.Dataset, all.row(t, Whole), noRow), "c")
	// Both rows of one comment are what it is, so they are never told apart.
	x := l.measurementOf(m)
	l.judge(x.Dataset, nil, d, "a", unsure)
	x.Coding = l.snap(x.Dataset, d)
	equal(t, ends(l.computed(l.measure("", 0, x)).row(t, Whole).Bounds), "0/3 2/3 0 0.6666666666666666 2 2 0 ")
	_, err = ask(joins...)
	refused(t, err, "join_missing_or_ambiguous") // rows of two tables are not one kind of thing
}

// A label or a unit can be called like a member that only the core writes. In all
// that is asked and stored it is a value, so nobody takes it for one.
func TestNamesOfTheCore(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,app\na,很慢,by\nb,还行,pass\n")
	old, d := l.define("", 0, tone("by", "seen")), l.define("", 0, tone("pass", "sufficient"))
	l.labelled(dataset, old, "a:by b:seen")
	o, err := l.SaveCoding(study, me, CodingRequest{Head: l.head("", 0), Dataset: dataset, LastSeq: l.last(dataset),
		Layers: []LayerRequest{{d, judged, &Mapping{old, renamed("by", "pass", "seen", "sufficient"), "只是改名"}}}})
	must(t, err)
	x := Spec{Dataset: dataset, Definition: d, Coding: o.Ref, Policy: l.policy(Handling{Kind: Keep}),
		Denominator: l.counting(Counting{Per: "app", Events: []Happened{{"by", day("2025-05-04")}, {"pass", day("2025-05-05")}}}),
		Score:       Score{"+", []Weight{{"sufficient", "1"}, {"pass", "2"}}, Mean, Leave}}
	r := l.computed(l.measure("", 0, x))
	equal(t, []string{brief(r.row(t, "by")), brief(r.row(t, "pass"))}, []string{"2 1 0 - 2", "1 1 0 - 1"})
	equal(t, r.Score.Weights, []Weight{{"pass", "2"}, {"sufficient", "1"}}) // whoever writes them in another order asks for the same
}
