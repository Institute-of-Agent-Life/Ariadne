package measure

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type history struct {
	History map[string][]struct {
		Value     *string
		Available *time.Time `json:"available_at"`
		Arrived   time.Time  `json:"arrived_at"`
	}
	Units []struct {
		Unit, Text string
		At         time.Time `json:"prediction_at"`
		Happened   time.Time `json:"target_at"`
		Target     int
	}
	Train, Patterns []string
}

// arrives enters a table that was available on one day and arrived on another.
func (l *lab) arrives(source, from string, available, arrived time.Time, table string) (batch, schema refs.Ref) {
	l.t.Helper()
	was := *l.clock
	defer func() { *l.clock = was }()
	*l.clock = arrived
	return l.enter(source, from, available.Format(time.DateOnly), table)
}

// predicted enters the units of the example and asks for a check. A capture whose
// time nobody knows is here a row without an id that arrived late, because an
// earlier one could be anywhere.
func (l *lab) predicted(t testing.TB) LeakRequest {
	t.Helper()
	in := example[history](t, "leak.json")
	first, late := day("2025-05-01"), day("2025-05-08")
	type act struct{ available, arrived time.Time }
	rows := map[act]string{}
	for _, unit := range slices.Sorted(maps.Keys(in.History)) {
		for _, x := range in.History[unit] {
			value, id, a := "", unit, act{arrived: x.Arrived}
			if x.Value != nil {
				value = *x.Value
			}
			if x.Available != nil {
				a.available = *x.Available
			} else {
				id, a = "", act{late, late}
			}
			rows[a] += id + "," + unit + "," + value + "\n"
		}
	}
	batches, schemas := []refs.Ref{}, []refs.Ref{}
	acts := slices.SortedFunc(maps.Keys(rows), func(a, b act) int { return cmp.Or(a.arrived.Compare(b.arrived), a.available.Compare(b.available)) })
	for i, a := range acts {
		b, s := l.arrives("history", fmt.Sprintf("2025-04-%02d", i+1), a.available, a.arrived, "id,text,rank\n"+rows[a])
		batches, schemas = append(batches, b), append(schemas, s)
	}
	ranks := l.pick(rawdata.Latest, batches, schemas)
	texts, goals, train := "id,text\n", "id,text,target,happened\n", "id,text\n"
	for _, u := range in.Units {
		texts += u.Unit + "," + u.Text + "\n"
		goals += fmt.Sprintf("%s,结果,%d,%s\n", u.Unit, u.Target, u.Happened.Format(time.DateOnly))
	}
	for i, x := range in.Train {
		train += fmt.Sprintf("t%d,%s\n", i, x)
	}
	once := func(source, table string) refs.Ref {
		b, s := l.arrives(source, "2025-04-01", first, first, table)
		return l.pick(rawdata.Latest, []refs.Ref{b}, []refs.Ref{s})
	}
	q := LeakRequest{RequestID: l.next()}
	q.Prediction.Dataset, q.Train = once("texts", texts), once("train", train)
	q.Target = Target{Dataset: once("goals", goals), Field: "target", AtField: "happened", Patterns: in.Patterns}
	q.Features = []Feature{{Name: "text", Dataset: q.Prediction.Dataset, Field: "text", Aggregate: OnlyOne}, {Name: "rank", Dataset: ranks, Field: "rank", Aggregate: OnlyOne}}
	for _, u := range in.Units {
		id := func(dataset refs.Ref) string { return l.items(dataset, u.Unit)[0] }
		q.Prediction.Units = append(q.Prediction.Units, Predicted{u.Unit, id(q.Prediction.Dataset), &u.At})
		q.Target.Used = append(q.Target.Used, Taken{u.Unit, id(q.Target.Dataset)})
		for i := range q.Features {
			q.Features[i].Used = append(q.Features[i].Used, Taken{u.Unit, id(q.Features[i].Dataset)})
		}
	}
	return q
}

func (l *lab) leaks(q LeakRequest) (refs.Ref, LeakCheck) {
	l.t.Helper()
	o, err := l.CheckLeaks(study, me, q)
	must(l.t, err)
	x, err := refs.Read[LeakCheck](o)
	must(l.t, err)
	return o.Ref, x
}

// only asks about some of the units.
func (l *lab) only(q LeakRequest, units ...string) LeakRequest {
	in := func(list []Taken) []Taken {
		return slices.DeleteFunc(slices.Clone(list), func(x Taken) bool { return !slices.Contains(units, x.Unit) })
	}
	q.RequestID, q.Target.Used, q.Features = l.next(), in(q.Target.Used), slices.Clone(q.Features)
	q.Prediction.Units = slices.DeleteFunc(slices.Clone(q.Prediction.Units), func(x Predicted) bool { return !slices.Contains(units, x.Unit) })
	for i := range q.Features {
		q.Features[i].Used = in(q.Features[i].Used)
	}
	return q
}

// capture reads what a hit refers to.
func (l *lab) capture(ref *refs.Ref) (c rawdata.Capture) {
	l.t.Helper()
	if ref == nil {
		l.t.Fatal("no reference")
	}
	must(l.t, l.Raw.Read(l.study, func(r *rawdata.Reader) (err error) { c, err = r.Capture(*ref); return err }))
	return c
}

func (x LeakCheck) of(unit string) (out []Hit) {
	for _, h := range x.Hits {
		if h.Unit == unit {
			out = append(out, h)
		}
	}
	return out
}

func kindsOf(hits []Hit) []string {
	out := []string{}
	for _, h := range hits {
		out = append(out, h.Kind)
	}
	return out
}

func TestP11_R08_15_Leak(t *testing.T) {
	t.Parallel()
	want := example[struct {
		Leak struct {
			Hits       map[string]map[string][]string
			Removed    []string
			Reasons    map[string][]string
			Restricted bool
		}
	}](t, "expected.json").Leak
	l := fresh(t)
	q := l.predicted(t)
	check, x := l.leaks(q)
	for unit, reasons := range want.Reasons {
		equal(t, kindsOf(x.of(unit)), reasons)
		for kind, features := range want.Hits[unit] {
			got := []string{}
			for _, h := range x.of(unit) {
				if h.Kind == kind {
					got = append(got, h.Feature)
				}
			}
			equal(t, got, features)
		}
	}
	equal(t, []any{x.Removed, x.Restricted, x.Text}, []any{want.Removed, want.Restricted, restricted})
	equal(t, x.Cleared, []Cleared{{"rank", "rank", rawdata.NotVisible}, {"cycle", "rank", rawdata.NotVisible}, {"missing", "rank", rawdata.Unknown}})

	// Each hit names the capture that was used and the one since which the value is
	// what it is. What went away and came back counts from when it came back.
	h := x.of("cycle")[0]
	equal(t, []any{h.VisibleAt, h.TargetAt, h.Start == nil || *h.Start != *h.Used}, []any{day("2025-05-07"), day("2025-05-07"), false})
	equal(t, x.of("rank")[0].VisibleAt, day("2025-05-08")) // it says of itself to be older
	equal(t, x.of("words")[0].Span, []int{1, 5})
	twin := x.of("near")[0]
	equal(t, []any{twin.Train, *twin.Sim}, []any{l.items(q.Train, "t0")[0], 1})

	// Everybody can find a hit again from the captures that it names.
	for _, h := range x.Hits {
		used := l.capture(h.Used)
		var got, want any
		switch h.Kind {
		case LateFeature:
			got, want = []any{h.Item, h.Against, later(l.capture(h.Start))}, []any{l.items(q.Features[1].Dataset, h.Unit)[0], nil, h.VisibleAt}
		case AfterTarget, AlreadyHappened:
			goal := h.Against
			if h.Kind == AlreadyHappened {
				goal = h.Used
			}
			got, want = l.capture(goal).Values["happened"], h.TargetAt.Format(time.DateOnly)
		case Backfilled:
			old := l.capture(h.Against)
			got, want = []bool{old.Values["rank"] == used.Values["rank"], later(old).After(day("2025-05-05"))}, []bool{false, false}
		case TargetInText:
			got, want = string([]rune(used.Values["text"])[h.Span[0]:h.Span[1]]), "只给一星"
		case NearDuplicate:
			got, want = l.capture(h.Against).Values["text"], used.Values["text"]
		case Unverified:
			got, want = used.NoReliableID, true
		}
		equal(t, got, want)
	}

	// The two files are those of the archived runs of the example, byte for byte.
	for side, sha := range map[string]string{"before": x.BeforeSHA256, "after": x.AfterSHA256} {
		b, err := l.kept(study, sha)
		must(t, err)
		file, err := os.ReadFile(examples + side + "/features.csv")
		must(t, err)
		equal(t, string(b), string(file))
	}
	runs := t.TempDir()
	l.Runs = Archive{refs.Archive{Runs: runs, Trust: func(refs.Study, string, string) error { return nil }}}
	run := map[string]refs.Ref{}
	for _, side := range []string{"before", "after"} {
		said, exit, err := baseline.Run(examples+side+"/manifest.json", runs)
		if err != nil || exit != 0 {
			t.Fatal(side, exit, err)
		}
		id := strings.Fields(said)[1]
		v, err := baseline.OpenVerified(filepath.Join(runs, id))
		must(t, err)
		run[side] = refs.Ref{Study: study, Kind: "run", ID: id, SHA256: v.RunSHA256()}
		v.Close()
	}
	c, err := l.CompareLeaks(study, check, run["before"], run["after"])
	must(t, err)
	equal(t, c, Compared{"features.csv", run["before"], run["after"]})
	_, err = l.CompareLeaks(study, check, run["after"], run["before"])
	refused(t, err, "input_differs")
}

func later(c rawdata.Capture) time.Time {
	if c.ArrivedAt.After(c.AvailableAt) {
		return c.ArrivedAt
	}
	return c.AvailableAt
}

// Two runs are a comparison only if nothing but the masked file differs.
func TestCompareLeaks(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	q := l.predicted(t)
	check, x := l.leaks(q)
	manifest := func(sha, sample string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{"spec":{"sample":%q},"files":[{"path":"in.csv","sha256":%q},{"path":"run.py","sha256":"0"}],"reference":{"file_sha256":{"in.csv":%q}}}`, sample, sha, sha))
	}
	add := func(id, file, sha, sample string) refs.Ref {
		ref := l.made.reads(id)
		r := &l.made.runs[len(l.made.runs)-1]
		r.Inputs, r.Manifest = map[string]string{file: sha, "run.py": "0"}, manifest(sha, sample)
		return ref
	}
	a, b := add("a", "in.csv", x.BeforeSHA256, "all"), add("b", "in.csv", x.AfterSHA256, "all")
	_, err := l.CompareLeaks(study, check, a, b)
	must(t, err)
	for name, c := range map[string]struct {
		run    refs.Ref
		reason string
	}{
		"other sample": {add("c", "in.csv", x.AfterSHA256, "some"), "manifests_differ"},
		"other data":   {add("d", "in.csv", strings.Repeat("d", 64), "all"), "input_differs"},
		"other place":  {add("e", "moved.csv", x.AfterSHA256, "all"), "input_differs"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := l.CompareLeaks(study, check, a, c.run)
			refused(t, err, c.reason)
		})
	}
	// Without a leak both tables are the same, but one run is still no comparison.
	clean, y := l.leaks(l.only(q, "stable"))
	equal(t, y.BeforeSHA256, y.AfterSHA256)
	f, g := add("f", "in.csv", y.BeforeSHA256, "all"), add("g", "in.csv", y.AfterSHA256, "all")
	_, err = l.CompareLeaks(study, clean, f, g)
	must(t, err)
	_, err = l.CompareLeaks(study, clean, f, f)
	refused(t, err, "same_run")
	unknown := a
	unknown.ID = "z"
	_, err = l.CompareLeaks(study, check, a, unknown)
	is(t, err, refs.ErrNotFound)
	_, err = l.CompareLeaks(study, a, a, b)
	is(t, err, refs.ErrKind)
}

func TestLeakCases(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	q := l.predicted(t)
	ask := func(change func(*LeakRequest)) error {
		b, x := text(t, q), LeakRequest{}
		must(t, json.Unmarshal([]byte(b), &x))
		x.RequestID = l.next()
		change(&x)
		_, err := l.CheckLeaks(study, me, x)
		return err
	}
	for name, c := range map[string]struct {
		change func(*LeakRequest)
		field  string
	}{
		"no units":         {func(q *LeakRequest) { q.Prediction.Units = nil }, "prediction.units"},
		"a unit twice":     {func(q *LeakRequest) { q.Prediction.Units[0].Unit = "cycle" }, "prediction.units"},
		"no features":      {func(q *LeakRequest) { q.Features = nil }, "features"},
		"a name twice":     {func(q *LeakRequest) { q.Features[0].Name = "rank" }, "features"},
		"named the target": {func(q *LeakRequest) { q.Features[0].Name = "target" }, "features"},
		"value of no unit": {func(q *LeakRequest) { q.Features[0].Used[0].Unit = "nobody" }, "features.used"},
		"two values":       {func(q *LeakRequest) { q.Features[0].Used[0].Unit = "cycle" }, "features.used"},
		"one value twice": {func(q *LeakRequest) {
			q.Features[1].Aggregate, q.Features[1].Used = Mean, append(q.Features[1].Used, q.Features[1].Used[0])
		}, "features.used"},
		"no aggregate":      {func(q *LeakRequest) { q.Features[1].Aggregate = "" }, "features.aggregate"},
		"another aggregate": {func(q *LeakRequest) { q.Features[1].Aggregate = Share }, "features.aggregate"},
		"no such column":    {func(q *LeakRequest) { q.Features[1].Field = "grade" }, "features.field"},
		"no such target":    {func(q *LeakRequest) { q.Target.Field = "grade" }, "target"},
		"no such date":      {func(q *LeakRequest) { q.Target.AtField = "day" }, "target"},
		"target without at": {func(q *LeakRequest) { q.Target.AtField = "" }, "target"},
		"bad pattern":       {func(q *LeakRequest) { q.Target.Patterns = []string{"("} }, "target.patterns"},
		"empty pattern":     {func(q *LeakRequest) { q.Target.Patterns = []string{"x*"} }, "target.patterns"},
	} {
		t.Run(name, func(t *testing.T) { names(t, ask(c.change), c.field) })
	}
	is(t, ask(func(q *LeakRequest) { q.Prediction.Units[0].Item = "nothing" }), refs.ErrNotFound)
	was := tree(t, l.dir)
	_, err := l.CheckLeaks(study, bot, q)
	is(t, err, refs.ErrIdentity)
	equal(t, tree(t, l.dir), was) // not even the tables are there

	only := func(units ...string) LeakRequest { return l.only(q, units...) }
	// Without a leak there is nothing to mask and no limit.
	_, x := l.leaks(only("stable"))
	equal(t, []any{len(x.Hits), x.Restricted, x.Text, x.BeforeSHA256 == x.AfterSHA256}, []any{0, false, "", true})
	// Of a target that nobody knows the time of, nothing is clear.
	y := only("stable")
	y.Target.Used = nil
	_, x = l.leaks(y)
	equal(t, kindsOf(x.Hits), []string{Unverified, Unverified})
	// Nor of one of which nobody knows when it was predicted. The others go on.
	for _, at := range []*time.Time{nil, {}} {
		y = only("stable", "words")
		y.Prediction.Units[0].At = at
		_, x = l.leaks(y)
		_, err := l.CheckLeaks(study, me, y) // and it is the same request again
		must(t, err)
		if y.Prediction.Units[0].At != at {
			t.Fatal("the request has changed")
		}
		equal(t, []any{kindsOf(x.of("stable")), kindsOf(x.of("words")), x.Cleared, x.Prediction.Units[0].At}, []any{[]string{Unverified, Unverified}, []string{TargetInText},
			[]Cleared{{"stable", "text", rawdata.Unknown}, {"stable", "rank", rawdata.Unknown}}, nil})
	}
	// Nor of a unit without a value.
	y = only("stable")
	y.Features[1].Used = nil
	_, x = l.leaks(y)
	equal(t, kindsOf(x.Hits), []string{Unverified})
	// All patterns look at the text as it was.
	y = only("words")
	y.Target.Patterns = []string{"只给", "给一星"}
	_, x = l.leaks(y)
	after, err := l.kept(study, x.AfterSHA256)
	must(t, err)
	if !strings.Contains(string(after), "words,我□□□□,C") {
		t.Fatal(string(after))
	}

	// A record that was gone in between counts from when it was there again.
	b1, s1 := l.arrives("back", "2025-04-01", day("2025-05-01"), day("2025-05-01"), "id,text,rank\nstable,x,A\n")
	*l.clock = day("2025-05-04")
	gone, err := l.Raw.Import(study, me, rawdata.ImportRequest{RequestID: l.next(), Origin: rawdata.Origin{Source: "back", CollectedAt: day("2025-05-04"), Mode: rawdata.Incremental,
		Window: rawdata.Period{Start: day("2025-04-01"), End: day("2025-05-04"), TZ: "UTC"}, Deletions: []rawdata.Removal{{ExternalID: "stable", AvailableAt: day("2025-05-03")}}},
		Targets: []rawdata.Target{{ExpectedPages: new(1), ReceivedPages: []int{1}}}}, []rawdata.Upload{uploaded("id,text,rank\nsome,x,B\n")})
	must(t, err)
	fields, err := l.Raw.Confirm(study, me, rawdata.FieldsRequest{RequestID: l.next(), Batch: gone.Batch, Reading: reading("id,text,rank\n")})
	must(t, err)
	*l.clock = day("2025-12-02")
	b3, s3 := l.arrives("back", "2025-04-01", day("2025-05-06"), day("2025-05-06"), "id,text,rank\nstable,x,A\n")
	y = only("stable")
	y.Features[1].Dataset = l.pick(rawdata.Latest, []refs.Ref{b1, fields.Batch.Ref, b3}, []refs.Ref{s1, fields.Fields.Ref, s3})
	y.Features[1].Used[0].Item = l.items(y.Features[1].Dataset, "stable")[0]
	_, x = l.leaks(y)
	equal(t, kindsOf(x.Hits), []string{LateFeature, Backfilled})

	// A check set stays unknown to those who train.
	set := func(role string) refs.Ref {
		c := coding.SetRequest{Head: l.head("", 0), Role: role, AcceptBurn: true, Dataset: q.Prediction.Dataset, Selection: coding.Selection{Purposive: l.items(q.Prediction.Dataset, "stable")}}
		if role == coding.Check {
			c.Selection.Time = coding.TimeRule{Rule: "none", Reason: "同期"}
		}
		o, err := l.Coding.SaveSet(study, me, c)
		must(t, err)
		if role == coding.Check {
			o, err = l.Coding.SealSet(study, me, coding.Named{RequestID: l.next(), Set: o.Ref.ID, SetSHA256: o.Ref.SHA256})
			must(t, err)
			y := only("stable", "words")
			y.Train = o.Ref
			_, err = l.CheckLeaks(study, me, y)
			refused(t, err, "train_is_check_set")
		}
		v, err := l.Coding.OpenSet(study, me, coding.Named{RequestID: l.next(), Set: o.Ref.ID, SetSHA256: o.Ref.SHA256})
		must(t, err)
		return v.Ref
	}
	y = only("stable", "words")
	y.Train = set(coding.Check) // now it is open, and still one
	_, err = l.CheckLeaks(study, me, y)
	refused(t, err, "train_is_check_set")
	y = only("stable", "past")
	y.Train = set(coding.Dev)
	_, x = l.leaks(y)
	equal(t, []any{kindsOf(x.of("stable")), kindsOf(x.of("past"))}, []any{[]string{NearDuplicate}, []string{AlreadyHappened}})
	// What happens just then is no prediction either.
	y = only("past")
	y.Prediction.Units[0].At = x.of("past")[0].TargetAt
	_, x = l.leaks(y)
	if !slices.Contains(kindsOf(x.Hits), AlreadyHappened) {
		t.Fatal(kindsOf(x.Hits))
	}
}

// scores is a dataset of numbers of which some came late, are missing or are none, with
// one unit that has several of them.
func (l *lab) scores(q LeakRequest) (LeakRequest, refs.Ref) {
	l.t.Helper()
	batches, schemas := []refs.Ref{}, []refs.Ref{}
	for i, x := range []struct{ day, table string }{
		{"2025-05-01", "id,text,score\na,x,1.5\nb,x,2\nc,x,-4\nempty,x,\nword,x,很多\nzero,x,0\n"},
		{"2025-05-02", "id,text\nno,x\n"},
		{"2025-05-03", "id,text,score\nnew,x,3\n"},
		{"2025-05-06", "id,text,score\nlate,x,9\n"},
	} {
		b, s := l.arrives("scores", fmt.Sprintf("2025-04-%02d", i+1), day(x.day), day(x.day), x.table)
		batches, schemas = append(batches, b), append(schemas, s)
	}
	dataset := l.pick(rawdata.Latest, batches, schemas)
	q = l.only(q, "stable")
	q.Features = []Feature{{Name: "score", Dataset: dataset, Field: "score"}}
	return q, dataset
}

func TestLeakAggregates(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	q, dataset := l.scores(l.predicted(t))
	for name, c := range map[string]struct {
		how, items    string
		before, after string
		hits, absent  string
	}{
		"mean":              {Mean, "a b c", "-0.16666666666666666", "-0.16666666666666666", "", ""},
		"sum":               {Sum, "a b", "3.5", "3.5", "", ""},
		"least":             {Least, "a c b", "-4", "-4", "", ""},
		"most":              {Greatest, "c a b", "2", "2", "", ""},
		"count":             {Count, "a b word", "3", "3", "", ""}, // it asks for no number
		"last":              {Last, "new a b", "3", "3", "", ""},
		"last of one table": {Last, "b a", "2", "2", "", ""}, // in which it stands below
		"nought":            {Sum, "zero", "0", "0", "", ""},
		"one word":          {OnlyOne, "word", "很多", "很多", "", ""},
		// Of a value that nobody has, or that is no number, nothing is made.
		"empty":        {Sum, "a empty", "", "", "", "empty unknown " + noValue},
		"none empty":   {Count, "a empty", "", "", "", "empty unknown " + noValue},
		"no column":    {Mean, "no a", "", "", "", "no not_collected " + noValue},
		"no number":    {Mean, "a word", "", "", "", "word unrecognized " + noNumber},
		"only missing": {OnlyOne, "empty", "", "", "", "empty unknown " + noValue},
		// One that came late is enough to take the value away, and it is named.
		"late":            {Mean, "a late", "5.25", "", "late late_feature", ""},
		"late and absent": {Mean, "late empty", "", "", "late late_feature", "empty unknown " + noValue},
	} {
		t.Run(name, func(t *testing.T) {
			q := l.only(q, "stable")
			q.Features[0].Aggregate, q.Features[0].Used = c.how, nil
			for _, item := range strings.Fields(c.items) {
				q.Features[0].Used = append(q.Features[0].Used, Taken{"stable", l.items(dataset, item)[0]})
			}
			ref, x := l.leaks(q)
			hits, absent := []string{}, []string{}
			for _, h := range x.Hits {
				hits = append(hits, l.short(dataset, h.Item)+" "+h.Kind)
			}
			for _, a := range x.Absent {
				absent = append(absent, strings.Join([]string{l.short(dataset, a.Item), string(a.Missing), a.Text}, " "))
			}
			equal(t, []string{strings.Join(hits, ","), strings.Join(absent, ",")}, []string{c.hits, c.absent})
			before, after, err := l.LeakTables(study, ref)
			must(t, err)
			for got, want := range map[string]string{string(before): c.before, string(after): c.after} {
				equal(t, got, "unit,score,target\nstable,"+want+",1\n")
			}
		})
	}
	// Words that tell the target are looked for in a text, and a number that was worked out
	// is none. Of several texts it is the last one, without what somebody else said.
	for _, c := range []struct {
		how, items, patterns string
		before, after        string
		hits                 int
	}{
		{Sum, "a b", "^3[.]5$", "3.5", "3.5", 0},
		{Count, "a b", "2", "2", "2", 0},
		{Last, "a word", "很|多 很多 1", "很多", "□□", 3},
		{Last, "word new", "很多", "3", "3", 0},
		{Last, "word empty", "很多", "", "", 0},
		{OnlyOne, "word", "多", "很多", "很□", 1},
	} {
		q := l.only(q, "stable")
		q.Features[0].Aggregate, q.Features[0].Used, q.Target.Patterns = c.how, nil, strings.Fields(c.patterns)
		for _, item := range strings.Fields(c.items) {
			q.Features[0].Used = append(q.Features[0].Used, Taken{"stable", l.items(dataset, item)[0]})
		}
		ref, x := l.leaks(q)
		before, after, err := l.LeakTables(study, ref)
		must(t, err)
		equal(t, []any{string(before), string(after), len(x.Hits), x.Restricted},
			[]any{"unit,score,target\nstable," + c.before + ",1\n", "unit,score,target\nstable," + c.after + ",1\n", c.hits, c.hits > 0})
	}
	// Nor is a target nought that nobody knows.
	q.Features[0].Aggregate, q.Features[0].Used = OnlyOne, []Taken{{"stable", l.items(dataset, "a")[0]}}
	b, s := l.arrives("goal", "2025-04-01", day("2025-05-01"), day("2025-05-01"), "id,text,target,happened\ng,结果,,2025-05-07\n")
	q.Target.Dataset = l.pick(rawdata.Latest, []refs.Ref{b}, []refs.Ref{s})
	q.Target.Used = []Taken{{"stable", l.items(q.Target.Dataset, "g")[0]}}
	ref, x := l.leaks(q)
	equal(t, x.Absent, []Absent{{"stable", targetName, q.Target.Used[0].Item, rawdata.Unknown, noValue}})
	before, _, err := l.LeakTables(study, ref)
	must(t, err)
	equal(t, string(before), "unit,score,target\nstable,1.5,\n")
}

// The states of a record follow each other as they were collected, whenever they arrived.
func TestLeakOrder(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	q := l.only(l.predicted(t), "cycle")
	batches, schemas := []refs.Ref{}, []refs.Ref{}
	for i, x := range [][3]string{{"2025-05-01", "2025-05-01", "A"}, {"2025-05-02", "2025-05-08", "B"}, {"2025-05-07", "2025-05-07", "A"}} {
		b, s := l.arrives("late", fmt.Sprintf("2025-04-%02d", i+1), day(x[0]), day(x[1]), "id,text,rank\ncycle,x,"+x[2]+"\n")
		batches, schemas = append(batches, b), append(schemas, s)
	}
	q.Features = q.Features[1:]
	q.Features[0].Dataset = l.pick(rawdata.Latest, batches, schemas)
	q.Features[0].Used = []Taken{{"cycle", l.items(q.Features[0].Dataset, "cycle")[0]}}
	_, x := l.leaks(q)
	// On the day of the prediction nobody could know yet that it had been B.
	equal(t, kindsOf(x.Hits), []string{LateFeature, AfterTarget})
	equal(t, []any{x.Hits[0].VisibleAt, x.Hits[0].Start}, []any{day("2025-05-07"), x.Hits[0].Used})
}

// Whether a cell says something else than before is up to the tables that they are from.
// The prediction is of the fifth of May, and the target of the seventh.
func TestLeakReading(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	q := l.only(l.predicted(t), "stable")
	late, number := []string{LateFeature, AfterTarget, Backfilled}, rawdata.Field{Type: "decimal"}
	with := func(unit string, missing ...string) rawdata.Field {
		f := rawdata.Field{Type: "decimal", Unit: unit, MissingCodes: map[string]rawdata.Missing{}}
		for _, code := range missing {
			f.MissingCodes[code] = rawdata.NotCollected
		}
		return f
	}
	for name, c := range map[string]struct {
		was, is     string
		before, now rawdata.Field
		want        []string
		after       string
	}{
		"nought was no value":      {"0", "0", with("", "0"), number, late, ""},
		"another unit":             {"5", "5", with("kg"), with("g"), late, ""},
		"another number":           {"0.5", "5", number, number, late, ""},
		"another kind":             {"1", "1", rawdata.Field{Type: "text"}, number, late, ""},
		"another kind, same words": {"1e0", "1", rawdata.Field{Type: "text"}, number, late, ""},
		"the same nought":          {"0", "0", number, number, []string{}, "0"},
		"other digits":             {"1.50", "1.5", number, number, []string{}, "1.5"},
		"the unit beside it":       {"5kg", "5", with("kg"), with("kg"), []string{}, "5"},
		"two signs for no value":   {"NA", "-", with("", "NA"), with("", "-"), []string{}, ""},
		"there was no such column": {"", "5", rawdata.Field{}, number, late, ""},
	} {
		t.Run(name, func(t *testing.T) {
			source, batches, schemas := "reads"+l.next(), []refs.Ref{}, []refs.Ref{}
			clock := *l.clock
			defer func() { *l.clock = clock }()
			for i, x := range []struct {
				on, cell string
				as       rawdata.Field
			}{{"2025-05-01", c.was, c.before}, {"2025-05-08", c.is, c.now}} {
				table := "id,text,score\nx,一样," + x.cell + "\n"
				if x.as.Type == "" {
					table = "id,text\nx,一样\n"
				}
				as := reading(table)
				if x.as.Type != "" {
					as.Columns["score"] = x.as
				}
				*l.clock = day(x.on)
				b, s := l.entered(source, fmt.Sprintf("2025-04-%02d", i+1), x.on, table, as)
				batches, schemas = append(batches, b), append(schemas, s)
			}
			dataset := l.pick(rawdata.Latest, batches, schemas)
			q := l.only(q, "stable")
			q.Features = []Feature{{Name: "score", Dataset: dataset, Field: "score", Aggregate: OnlyOne, Used: []Taken{{"stable", l.items(dataset, "x")[0]}}}}
			ref, x := l.leaks(q)
			_, after, err := l.LeakTables(study, ref)
			must(t, err)
			equal(t, []any{kindsOf(x.Hits), string(after)}, []any{c.want, "unit,score,target\nstable," + c.after + ",1\n"})
			if len(c.want) > 0 {
				equal(t, []any{x.Hits[0].VisibleAt, *x.Hits[0].Start == *x.Hits[0].Used}, []any{day("2025-05-08"), true})
			}
		})
	}
}

// Each number is read with the unit of the table that it is from. Those of different
// units are not put together, also if they are of different predictions.
func TestLeakUnits(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	of := l.only(l.predicted(t), "stable", "cycle")
	tables := map[string]string{"kg": "p,x,1\nr,x,2kg\n", "g": "s,x,500\nu,x,\n", "": "v,x,3\n"}
	for _, order := range [][]string{{"kg", "g", ""}, {"", "g", "kg"}} {
		batches, schemas, clock := []refs.Ref{}, []refs.Ref{}, *l.clock
		*l.clock = day("2025-05-01")
		for _, unit := range order {
			table := "id,text,weight\n" + tables[unit]
			as := reading(table)
			as.Columns["weight"] = rawdata.Field{Type: "decimal", Unit: unit}
			b, s := l.entered("scales"+l.next(), "2025-04-01", "2025-05-01", table, as)
			batches, schemas = append(batches, b), append(schemas, s)
		}
		*l.clock = clock
		dataset := l.pick(rawdata.Latest, batches, schemas)
		for name, c := range map[string]struct {
			how           string
			stable, cycle string // the items of each
			values        string
			absent        string // without a value, and apart from it those of other units
		}{
			"sum":                      {Sum, "p s", "r", " ", " p r s"},
			"mean":                     {Mean, "p s", "r", " ", " p r s"},
			"least":                    {Least, "p s", "r", " ", " p r s"},
			"most":                     {Greatest, "p s", "r", " ", " p r s"},
			"with a unit and without":  {Sum, "p v", "r", " ", " p r v"},
			"of two predictions":       {Sum, "p", "s", " ", " p s"},
			"one unit":                 {Sum, "p", "r", "1 2", ""},
			"beside one without value": {Sum, "p u", "r", " 2", "u"},
			"count":                    {Count, "p s", "v", "2 1", ""},
			"one each":                 {OnlyOne, "r", "s", "2kg 500", ""},
			"last":                     {Last, "r", "v", "2kg 3", ""},
		} {
			t.Run(name+" "+strings.Join(order, ","), func(t *testing.T) {
				q := l.only(of, "stable", "cycle")
				q.Features = []Feature{{Name: "weight", Dataset: dataset, Field: "weight", Aggregate: c.how}}
				for unit, items := range map[string]string{"stable": c.stable, "cycle": c.cycle} {
					for _, item := range strings.Fields(items) {
						q.Features[0].Used = append(q.Features[0].Used, Taken{unit, l.items(dataset, item)[0]})
					}
				}
				ref, x := l.leaks(q)
				before, _, err := l.LeakTables(study, ref)
				must(t, err)
				values := map[string]string{}
				for line := range strings.Lines(string(before)) {
					cells := strings.Split(line, ",")
					values[cells[0]] = cells[1]
				}
				empty, other := []string{}, []string{}
				for _, a := range x.Absent {
					switch a.Text {
					case noValue:
						empty = append(empty, l.short(dataset, a.Item))
					case noUnit:
						equal(t, a.Missing, rawdata.Unrecognized)
						other = append(other, l.short(dataset, a.Item))
					default:
						t.Error(a)
					}
				}
				slices.Sort(other)
				equal(t, []string{values["stable"] + " " + values["cycle"], strings.TrimRight(strings.Join(empty, " ")+" "+strings.Join(other, " "), " ")}, []string{c.values, c.absent})
			})
		}
	}
}
