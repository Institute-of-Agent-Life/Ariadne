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
	one := func(source, table string) refs.Ref {
		b, s := l.arrives(source, "2025-04-01", first, first, table)
		return l.pick(rawdata.Latest, []refs.Ref{b}, []refs.Ref{s})
	}
	q := LeakRequest{RequestID: l.next()}
	q.Prediction.Dataset, q.Train = one("texts", texts), one("train", train)
	q.Target = Target{Dataset: one("goals", goals), Field: "target", AtField: "happened", Patterns: in.Patterns}
	q.Features = []Feature{{Name: "text", Dataset: q.Prediction.Dataset, Field: "text"}, {Name: "rank", Dataset: ranks, Field: "rank"}}
	for _, u := range in.Units {
		id := func(dataset refs.Ref) string { return l.items(dataset, u.Unit)[0] }
		q.Prediction.Units = append(q.Prediction.Units, Predicted{u.Unit, id(q.Prediction.Dataset), u.At})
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

// Two runs are a comparison only if nothing but the masked file differs.
func TestCompareLeaks(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	check, x := l.leaks(l.predicted(t))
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
		"no units":          {func(q *LeakRequest) { q.Prediction.Units = nil }, "prediction.units"},
		"no time":           {func(q *LeakRequest) { q.Prediction.Units[0].At = time.Time{} }, "prediction.units"},
		"a unit twice":      {func(q *LeakRequest) { q.Prediction.Units[0].Unit = "cycle" }, "prediction.units"},
		"no features":       {func(q *LeakRequest) { q.Features = nil }, "features"},
		"a name twice":      {func(q *LeakRequest) { q.Features[0].Name = "rank" }, "features"},
		"named the target":  {func(q *LeakRequest) { q.Features[0].Name = "target" }, "features"},
		"value of no unit":  {func(q *LeakRequest) { q.Features[0].Used[0].Unit = "nobody" }, "features.used"},
		"two values":        {func(q *LeakRequest) { q.Features[0].Used[0].Unit = "cycle" }, "features.used"},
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

	only := func(units ...string) LeakRequest {
		x := q
		x.RequestID, x.Prediction.Units, x.Target.Used, x.Features = l.next(), nil, nil, nil
		in := func(list []Taken) (out []Taken) {
			for _, u := range list {
				if slices.Contains(units, u.Unit) {
					out = append(out, u)
				}
			}
			return out
		}
		for _, u := range q.Prediction.Units {
			if slices.Contains(units, u.Unit) {
				x.Prediction.Units = append(x.Prediction.Units, u)
			}
		}
		x.Target.Used = in(q.Target.Used)
		for _, f := range q.Features {
			f.Used = in(f.Used)
			x.Features = append(x.Features, f)
		}
		return x
	}
	// Without a leak there is nothing to mask and no limit.
	_, x := l.leaks(only("stable"))
	equal(t, []any{len(x.Hits), x.Restricted, x.Text, x.BeforeSHA256 == x.AfterSHA256}, []any{0, false, "", true})
	// Of a target that nobody knows the time of, nothing is clear.
	y := only("stable")
	y.Target.Used = nil
	_, x = l.leaks(y)
	equal(t, kindsOf(x.Hits), []string{Unverified, Unverified})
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
}
