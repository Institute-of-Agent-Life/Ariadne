package rawdata

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestReadings(t *testing.T) {
	t.Parallel()
	read := func(f Field, raw string) Value {
		t.Helper()
		r, err := f.reader()
		must(t, err)
		return r(raw)
	}
	when := func(f Field, raw, want string) {
		t.Helper()
		v := read(f, raw)
		if v.At == nil || v.Missing != "" || !v.At.Equal(at(want)) {
			t.Fatalf("%s is %+v, want %s", raw, v, want)
		}
	}
	shanghai, york := "Asia/Shanghai", "America/New_York"
	minutes := Field{Type: "datetime", Format: "YYYY-MM-DD HH:mm", TZ: york}
	when(Field{Type: "date", Format: "DD/MM/YYYY", TZ: shanghai}, "3/4/2025", "2025-04-03T00:00:00+08:00")
	when(Field{Type: "date", Format: "MM/DD/YYYY", TZ: shanghai}, "03/04/2025", "2025-03-04T00:00:00+08:00")
	when(Field{Type: "date", Format: "YYYY年MM月DD日", TZ: "UTC"}, "2024年2月29日", "2024-02-29T00:00:00Z")
	when(minutes, "2025-03-09 01:59", "2025-03-09T06:59:00Z")
	when(minutes, "2025-03-09 03:00", "2025-03-09T07:00:00Z")
	when(minutes, "2025-11-02 02:00", "2025-11-02T07:00:00Z")
	when(Field{Type: "datetime", Format: "RFC3339"}, "2025-05-31T23:30:00-04:00", "2025-06-01T03:30:00Z")
	when(Field{Type: "datetime", Format: "YYYY-MM-DD HH:mm:ss ZZ"}, "2025-05-31 23:30:00 +0800", "2025-05-31T15:30:00Z")
	// The day begins at 01:00 where the clocks jump at midnight.
	when(Field{Type: "date", Format: "YYYY-MM-DD", TZ: "America/Havana"}, "2025-03-09", "2025-03-09T05:00:00Z")
	when(Field{Type: "date", Format: "YYYY-MM-DD", TZ: "America/Havana"}, "2025-11-02", "2025-11-02T04:00:00Z")

	// A wall time that never was, or was twice, is not made into an instant.
	for raw, problem := range map[string]string{"2025-03-09 02:30": "time_skipped", "2025-11-02 01:30": "time_twice", "2025-02-30 01:00": "", "03/04/2025": ""} {
		equal(t, read(minutes, raw), Value{raw, nil, Unrecognized, problem})
	}
	codes := map[string]Missing{"-99": NotVisible, "": NotApplicable}
	for raw, want := range map[string]Missing{"-99": NotVisible, "": NotApplicable, "-99 ": Unrecognized, "１": Unrecognized, "0": "", "+5": ""} {
		equal(t, read(Field{Type: "integer", MissingCodes: codes}, raw).Missing, want)
	}
	equal(t, read(Field{Type: "text"}, "").Missing, Unknown)
	equal(t, read(Field{Type: "decimal", Unit: "MB"}, "3.2MB").Missing, "")
	equal(t, read(Field{Type: "decimal"}, "3.2MB").Missing, Unrecognized)
	equal(t, read(Field{Type: "bool"}, "True").Missing, "")

	for field, f := range map[string]Field{
		"type":           {Type: "number"},
		"tz":             {Type: "date", Format: "YYYY-MM-DD"},
		"tz ":            {Type: "datetime", Format: "YYYY-MM-DD HH:mm", TZ: "Local"},
		"tz  ":           {Type: "datetime", Format: "YYYY-MM-DD HH:mm", TZ: "Mars/Base"},
		"format":         {Type: "date", TZ: "UTC"},
		"format ":        {Type: "date", Format: "YYYY-MM-DD HH:mm", TZ: "UTC"},
		"format  ":       {Type: "text", Format: "YYYY-MM-DD"},
		"missing_codes":  {Type: "text", MissingCodes: map[string]Missing{"0": TrueZero}},
		"missing_codes ": {Type: "text", MissingCodes: map[string]Missing{"0": "other"}},
	} {
		_, err := f.reader()
		for field[len(field)-1] == ' ' {
			field = field[:len(field)-1]
		}
		names(t, err, field)
	}
}

func TestP11_R06_13_Missing(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	r := comments("id", "text", "date", "score")
	r.Columns["score"] = Field{Type: "integer", MissingCodes: map[string]Missing{"-99": NotVisible, "NA": NotApplicable}}
	x := l.load(snapshot("2025-05-03", nil), upload("a.csv", "id,text,date,score\n1,a,2025-05-01,0\n2,b,2025-05-01,-99\n3,c,2025-05-01,NA\n4,d,2025-05-01,\n5,e,2025-05-01,很多\n"))
	q := FieldsRequest{RequestID: l.id(), Batch: x.Batch, Reading: r}
	for field, change := range map[string]func(*Reading){
		"columns":        func(r *Reading) { delete(r.Columns, "text") },
		"roles.id":       func(r *Reading) { r.Roles.ID = "score" },
		"roles.text":     func(r *Reading) { r.Roles.Text = "body" },
		"roles.event_at": func(r *Reading) { r.Roles.EventAt = "text" },
		"roles":          func(r *Reading) { r.Roles.Account = "who" },
	} {
		bad := q
		bad.Reading = comments("id", "text", "date", "score")
		bad.Columns["score"] = r.Columns["score"]
		bad.RequestID = l.id()
		change(&bad.Reading)
		_, err := l.Confirm(study, me, bad)
		names(t, err, field)
	}
	// Until the columns are confirmed there is no record.
	l.read(func(r *Reader) error {
		list, err := r.Batches()
		equal(t, len(list), 0)
		_, _, err2 := textOf(r, "store:1", 1)
		is(t, err2, refs.ErrNotFound)
		return err
	})
	_, err := l.Confirm(study, bot, q)
	is(t, err, refs.ErrIdentity)
	l.confirm("may", x, r)
	l.read(func(r *Reader) error {
		s, err := r.Fields(l.field["may"])
		equal(t, s.Missing, map[string]map[Missing]int{"score": {NotVisible: 1, NotApplicable: 1, Unknown: 1, Unrecognized: 1}})
		return err
	})
	ds := l.dataset(l.pick("2025-05-31T00:00:00Z", Latest, "exclude", "may"))
	got := map[string]Missing{}
	l.read(func(r *Reader) error {
		return r.Records(ds, func(x Record) error { got[x.Record] = x.Values["score"].Missing; return nil })
	})
	equal(t, got, map[string]Missing{"store:1": "", "store:2": NotVisible, "store:3": NotApplicable, "store:4": Unknown, "store:5": Unrecognized})

	// An empty day is a zero only where the collection was complete.
	q2 := snapshot("2025-05-03", nil)
	q2.Source, q2.Targets[0].ExpectedPages = "forum", new(2)
	l.confirm("forum", l.load(q2, upload("a.csv", "id,text,date,score\n")), r)
	window := l.window(WindowSpec{Kind: Rolling, TZ: "UTC", LengthDays: 1, Partial: Assumption, AsOf: day("2025-05-03")})
	for name, want := range map[string]Missing{"may": TrueZero, "forum": NotCollected} {
		ds := l.dataset(l.pick("2025-05-03T00:00:00Z", Latest, "exclude", name))
		l.clock = day("2025-12-31")
		l.read(func(r *Reader) error {
			got, err := r.Observe(ObserveRequest{Dataset: ds, Windows: []refs.Ref{window}})
			must(t, err)
			equal(t, []any{len(got.Windows[0].Items), got.Windows[0].CountMissing}, []any{0, want})
			return nil
		})
	}
}

func TestP11_R06_05_Visibility(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	const end = "2025-05-31T23:59:59Z"
	l.clock = at("2025-05-03T01:00:00Z")
	l.enter("may", "2025-05-03", "id,text,date\n1,原文,2025-05-01\n2,留着,2025-05-01\n3,先走,2025-05-02\n")
	may := l.asOf(end, "may")

	// In June a text changes, a record is deleted, and it is learned that another
	// one was deleted in May.
	l.clock = at("2025-06-03T01:00:00Z")
	q := snapshot("2025-06-03", new(l.batch["may"]))
	q.Deletions = []Removal{{"3", new(day("2025-05-09")), day("2025-05-10")}}
	l.confirm("june", l.load(q, upload("june.csv", "id,text,date\n1,改过,2025-05-01\n")), comments("id", "text", "date"))
	equal(t, l.asOf(end, "may", "june"), may)
	june := l.asOf("2025-06-03T01:00:00Z", "may", "june")
	equal(t, []any{june["1"].Version, june["2"].Deleted, june["3"].Deleted}, []any{2, true, true})
	equal(t, l.asOf("2025-06-03T00:59:59Z", "may", "june"), may)

	// The item of a deleted record is the deletion, and leads to its last capture.
	gone := june["3"]
	equal(t, []any{gone.Item, gone.Version, gone.Capture.ID, *gone.EventAt}, []any{l.batch["june"].ID + ":d1", 1, capture(l.batch["may"], 0, 4), day("2025-05-09")})
	equal(t, []any{june["2"].EventAt, june["2"].EventMissing, june["2"].AvailableAt}, []any{nil, Unknown, day("2025-06-03")})

	// What was collected in May and arrives in July is not known in June.
	l.clock = at("2025-07-01T00:00:00Z")
	late := snapshot("2025-05-04", nil)
	late.Mode = Incremental
	l.confirm("late", l.load(late, upload("late.csv", "id,text,date\n1,更早的改写,2025-05-01\n9,补录,2025-05-01\n")), comments("id", "text", "date"))
	equal(t, l.asOf(end, "may", "june", "late"), may)
	equal(t, l.asOf("2025-06-30T00:00:00Z", "may", "june", "late"), june)
	july := l.asOf("2025-07-01T00:00:00Z", "may", "june", "late")
	equal(t, []any{july["1"].Version, july["9"].Version}, []any{2, 1}) // the June text is still the later one

	// A record that is collected after its deletion is there again, and at one
	// instant the deletion comes first.
	l.clock = at("2025-08-01T00:00:00Z")
	again := snapshot("2025-08-01", new(l.batch["june"]))
	again.Deletions = []Removal{{"2", nil, day("2025-08-01")}, {"1", nil, day("2025-07-31")}}
	l.confirm("august", l.load(again, upload("august.csv", "id,text,date\n2,留着,2025-05-01\n1,改过,2025-05-01\n")), comments("id", "text", "date"))
	august := l.asOf("2025-08-01T00:00:00Z", "may", "june", "august")
	equal(t, []bool{august["1"].Deleted, august["2"].Deleted, august["3"].Deleted}, []bool{false, false, true})
	// Only the batches that are named count.
	equal(t, sorted(l.asOf("2025-12-31T00:00:00Z", "june")), []string{"1"})
}

// A dataset gives the same bytes whatever is added or read anew later.
func TestDatasets(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	const head = "id,text,date\n"
	l.enter("one", "2025-05-03", head+"1,甲,2025-05-01\n2,乙,2025-05-01\n")
	l.enter("two", "2025-05-04", head+"1,甲,2025-05-01\n2,丙,2025-05-01\n", "one")
	l.enter("three", "2025-05-05", head+"1,甲,2025-05-01\n", "two")
	const when = "2025-12-31T00:00:00Z"
	batches := []string{"three", "one", "two"} // in any order
	want := map[string][]string{
		PerCapture + " include": {"one 2 1 false", "one 3 1 true", "two 2 1 false", "two 3 2 true", "three 2 1 false"},
		PerCapture + " exclude": {"one 2 1 false", "two 2 1 false", "three 2 1 false"},
		PerVersion + " include": {"one 2 1 false", "one 3 1 true", "two 3 2 true"},
		PerVersion + " exclude": {"one 2 1 false"},
		Latest + " include":     {"two 3 2 true", "three 2 1 false"},
		Latest + " exclude":     {"three 2 1 false"},
	}
	names := map[string]string{}
	for name, ref := range l.batch {
		names[ref.ID] = name
	}
	made := map[string]refs.Ref{}
	items := func(ref refs.Ref) []string {
		out := []string{}
		l.read(func(r *Reader) error {
			return r.Items(ref, func(x Item) error {
				id := x.Capture.ID
				out = append(out, names[id[:16]]+" "+id[19:]+" "+string(rune('0'+x.Version))+" "+map[bool]string{true: "true", false: "false"}[x.Deleted])
				if (x.Item == id) == (x.Deleted && x.Item[17] == 'd') {
					t.Fatal("item", x)
				}
				return nil
			})
		})
		return out
	}
	for key, list := range want {
		basis, deleted := key[:len(key)-8], key[len(key)-7:]
		made[key] = l.dataset(l.pick(when, basis, deleted, batches...))
		equal(t, items(made[key]), list)
	}
	before := tree(t, l.dir)
	l.enter("late", "2025-05-02", head+"1,更早,2025-05-01\n8,补,2025-05-01\n")
	r := comments("id", "text", "date")
	r.Columns["date"] = Field{Type: "date", Format: "YYYY-MM-DD", TZ: "Asia/Tokyo"}
	_, err := l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: l.batch["one"].ID, BaseVersion: 1, Reading: r})
	must(t, err)
	after := tree(t, l.dir)
	for name, content := range before {
		equal(t, after[name], content)
	}
	for key, list := range want {
		equal(t, items(made[key]), list)
	}
	// The new reading moves the event, only for who asks for it.
	l.read(func(r *Reader) error {
		q := l.pick(when, Latest, "include", "one")
		old, err := r.Select(q)
		must(t, err)
		fields, _, err := r.latestFields(l.batch["one"].ID)
		must(t, err)
		q.Schemas = []refs.Ref{fields}
		moved, err := r.Select(q)
		must(t, err)
		equal(t, old[0].EventAt.Sub(*moved[0].EventAt), 9*time.Hour)
		return nil
	})

	bad := func(change func(*Selection)) error {
		q := l.pick(when, Latest, "include", batches...)
		change(&q)
		_, err := l.CreateDataset(study, me, DatasetRequest{RequestID: l.id(), Selection: q})
		return err
	}
	names2 := map[string]func(*Selection){
		"as_of":       func(q *Selection) { q.AsOf = time.Time{} },
		"count_basis": func(q *Selection) { q.CountBasis = "all" },
		"deleted":     func(q *Selection) { q.Deleted = "" },
		"batches":     func(q *Selection) { q.Batches[1] = q.Batches[0] },
		"schemas":     func(q *Selection) { q.Schemas = append(q.Schemas, l.field["late"]) },
	}
	for field, change := range names2 {
		wrong(t, bad(change), field)
	}
	refused(t, bad(func(q *Selection) { q.Schemas = q.Schemas[1:] }), "schema_missing:"+l.batch["three"].ID)
	is(t, bad(func(q *Selection) { q.Schemas[0].SHA256 = "" }), refs.ErrDigest)
	_, err = l.CreateDataset(study, bot, DatasetRequest{RequestID: l.id(), Selection: l.pick(when, Latest, "include", "one")})
	is(t, err, refs.ErrIdentity)
	// A batch whose columns nobody confirmed has no reference to name.
	x := l.load(snapshot("2025-06-03", nil), upload("a.csv", head))
	unread := l.batch["one"]
	unread.ID = x.Batch
	is(t, bad(func(q *Selection) { q.Batches[0] = unread }), refs.ErrNotFound)
	// The identifier and the text of a record stay what they were.
	other := comments("id", "text", "date")
	other.Roles.Text = ""
	_, err = l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: l.batch["two"].ID, BaseVersion: 1, Reading: other})
	refused(t, err, "record_columns_fixed")
}

func wrong(t testing.TB, err error, field string) { t.Helper(); names(t, err, field) }

func TestP11_R06_17_Captures(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.enter("one", "2025-05-01", "id,text\n1,闪退\n")
	l.enter("two", "2025-05-02", "id,text\n1,闪退\n", "one")
	l.enter("three", "2025-05-03", "id,text\n1,修好了\n", "two")
	l.enter("four", "2025-05-04", "id,text\n1,闪退\n", "three") // the first text again
	track := func(batches ...string) (x Track) {
		l.read(func(r *Reader) (err error) {
			list := []refs.Ref{}
			for _, b := range batches {
				list = append(list, l.batch[b])
			}
			x, err = r.Track("store:1", list, day("2025-12-31"))
			return err
		})
		return x
	}
	x := track("one", "two", "three")
	equal(t, x.Counts, Counts{3, 2, 1})
	equal(t, x.Versions, []Seen{{1, "闪退", day("2025-05-01"), day("2025-05-02"), 2}, {2, "修好了", day("2025-05-03"), day("2025-05-03"), 1}})
	x = track("one", "two", "three", "four")
	equal(t, x.Counts, Counts{4, 2, 1})
	equal(t, x.Versions[0].LastSeen, day("2025-05-04"))
	equal(t, l.asOf("2025-12-31T00:00:00Z", "one", "three", "four")["1"].Version, 1)
	// Numbers go by who was confirmed first, and stay when an older batch follows.
	other := fresh(t)
	first := other.load(snapshot("2025-05-01", nil), upload("a.csv", "id,text\n1,早\n"))
	second := other.load(snapshot("2025-05-02", nil), upload("a.csv", "id,text\n1,晚\n"))
	other.confirm("second", second, comments("id", "text"))
	other.confirm("first", first, comments("id", "text"))
	other.enter("third", "2025-05-03", "id,text\n1,晚\n1,新\n1,早\n")
	other.read(func(r *Reader) error {
		got := []int{}
		err := r.Captures(other.batch["third"], func(_ refs.Ref, c Capture) error {
			_, text, err := r.Text(c)
			got = append(got, c.Version)
			equal(t, []any{text.Text, text.Version}, []any{c.Values["text"], c.Version})
			return err
		})
		equal(t, got, []int{1, 3, 2})
		return err
	})
	// The same number is another record in another source.
	q := snapshot("2025-05-05", nil)
	q.Source = "forum"
	l.confirm("forum", l.load(q, upload("a.csv", "id,text\n1,别处\n")), comments("id", "text"))
	equal(t, track("one", "forum").Counts, Counts{1, 1, 1})
}

func TestP11_R06_12_Month(t *testing.T) {
	t.Parallel()
	span := func(w WindowSpec, event string) (string, int) {
		t.Helper()
		var e *time.Time
		if event != "" {
			e = new(at(event))
		}
		days := w.days(e)
		return days[0].Format(time.RFC3339) + " " + days[len(days)-1].Format(time.RFC3339), len(days) - 1
	}
	for _, c := range []struct {
		w     WindowSpec
		event string
		want  string
		days  int
	}{
		{WindowSpec{Kind: CalendarMonth, TZ: "UTC"}, "2025-05-31T20:00:00Z", "2025-05-01T00:00:00Z 2025-06-01T00:00:00Z", 31},
		{WindowSpec{Kind: CalendarMonth, TZ: "Asia/Shanghai"}, "2025-05-31T20:00:00Z", "2025-06-01T00:00:00+08:00 2025-07-01T00:00:00+08:00", 30},
		{WindowSpec{Kind: CalendarMonth, TZ: "UTC"}, "2024-02-29T00:00:00Z", "2024-02-01T00:00:00Z 2024-03-01T00:00:00Z", 29},
		{WindowSpec{Kind: FullMonthsAfter, TZ: "UTC"}, "2025-01-31T12:00:00Z", "2025-02-01T00:00:00Z 2025-03-01T00:00:00Z", 28},
		{WindowSpec{Kind: FullMonthsAfter, TZ: "UTC"}, "2025-12-01T00:00:00Z", "2026-01-01T00:00:00Z 2026-02-01T00:00:00Z", 31},
		{WindowSpec{Kind: Rolling, TZ: "America/New_York", LengthDays: 7, AsOf: at("2025-03-12T15:00:00Z")}, "", "2025-03-05T00:00:00-05:00 2025-03-12T00:00:00-04:00", 7},
	} {
		got, n := span(c.w, c.event)
		equal(t, []any{got, n}, []any{c.want, c.days})
	}

	l := fresh(t)
	const top = "id,text,date,app\n"
	reading := func() Reading {
		r := comments("id", "text", "date", "app")
		r.Roles.Product = "app"
		return r
	}
	enter := func(name, from, to, app, content string) {
		q := snapshot(to, nil)
		q.Window, q.Mode = Period{day(from), day(to), "UTC"}, Incremental
		q.Targets[0].Product = app
		l.clock = day(to)
		l.confirm(name, l.load(q, upload("a.csv", top+content)), reading())
	}
	enter("a1", "2025-05-01", "2025-05-30", "甲", "1,初稿,2025-05-29,甲\n2,四月,2025-04-30,甲\n3,无日期,,甲\n4,删,2025-05-02,甲\n") // two days of May are missing
	enter("b1", "2025-05-01", "2025-06-01", "乙", "5,乙,2025-05-31,乙\n6,乙,2025-05-02,乙\n7,无产品,2025-05-02,\n")
	enter("a2", "2025-06-01", "2025-06-05", "甲", "1,六月改写,2025-05-29,甲\n8,迟到,2025-05-03,甲\n9,六月,2025-06-01,甲\n")
	gone := snapshot("2025-06-06", nil)
	gone.Mode, gone.Deletions, gone.Targets = Incremental, []Removal{{"4", nil, day("2025-06-06")}}, nil
	l.clock = day("2025-06-06")
	l.confirm("del", l.load(gone, upload("a.csv", top)), reading())
	ds := l.dataset(l.pick("2025-06-30T00:00:00Z", Latest, "include", "a1", "a2", "b1", "del"))
	observe := func(partial string, asof string, min int) map[string]Observation {
		w := l.window(WindowSpec{Kind: CalendarMonth, TZ: "UTC", MinDays: min, Partial: partial, AsOf: day(asof)})
		out := map[string]Observation{}
		may := day("2025-05-15")
		l.read(func(r *Reader) error {
			got, err := r.Observe(ObserveRequest{Dataset: ds, Windows: []refs.Ref{w}, Unit: "app", Events: map[string]time.Time{"甲": may, "乙": may}})
			must(t, err)
			if asof == "2025-05-20" { // before anything arrived
				equal(t, []int{len(got.NoEvent), len(got.NoUnit), len(got.Future)}, []int{0, 0, 2})
			} else {
				equal(t, [][]string{got.NoEvent, got.NoUnit, got.Future}, [][]string{{"store:3"}, {"store:7"}, {}})
			}
			for _, o := range got.Windows {
				out[o.Unit] = o
			}
			return nil
		})
		return out
	}
	x := observe(Assumption, "2025-06-01", 0)
	equal(t, []any{x["甲"].Days, x["甲"].Missing, x["甲"].Assumption, x["甲"].Excluded}, []any{29, []string{"2025-05-30", "2025-05-31"}, true, ""})
	equal(t, x["甲"].Items, []string{capture(l.batch["a1"], 0, 2), capture(l.batch["a1"], 0, 5)})
	// What came in June is listed and not counted: a change, a late one, a deletion.
	equal(t, x["甲"].Future, []string{capture(l.batch["a2"], 0, 2), l.batch["del"].ID + ":d1", capture(l.batch["a2"], 0, 3)})
	equal(t, x["甲"].Crossings, []Crossing{{"store:1", 1, 2}})
	equal(t, []any{x["乙"].Days, x["乙"].Assumption, len(x["乙"].Items)}, []any{31, false, 2})
	// Seen from later, it is.
	later := observe(Assumption, "2025-06-30", 0)["甲"]
	equal(t, []any{len(later.Items), later.Future, later.Deleted}, []any{2, []string{}, []string{"store:4"}})

	x = observe(Exclude, "2025-06-01", 0)
	equal(t, []string{x["甲"].Excluded, x["乙"].Excluded}, []string{"not_enough_days", ""})
	x = observe(Common, "2025-06-01", 0)
	equal(t, []any{len(x["甲"].Counted), len(x["乙"].Counted), len(x["乙"].Items)}, []any{29, 29, 1}) // without the 31st
	equal(t, observe(Common, "2025-06-01", 30)["乙"].Excluded, "not_enough_days")
	equal(t, observe(Assumption, "2025-06-01", 30)["甲"].Excluded, "not_enough_days")
	// On the 20th nothing had arrived.
	equal(t, observe(Assumption, "2025-05-20", 0)["乙"].CountMissing, NotCollected)

	// A collection cannot cover the days after it, whatever it says.
	early := snapshot("2025-05-20", nil)
	early.Window = Period{day("2025-05-01"), day("2025-06-01"), "UTC"}
	l.clock = day("2025-06-06")
	l.confirm("early", l.load(early, upload("a.csv", top)), reading())
	short := l.dataset(l.pick("2025-06-30T00:00:00Z", Latest, "include", "early"))
	w := l.window(WindowSpec{Kind: CalendarMonth, TZ: "UTC", Partial: Assumption, AsOf: day("2025-06-30")})
	l.read(func(r *Reader) error {
		got, err := r.Observe(ObserveRequest{Dataset: short, Windows: []refs.Ref{w}, Events: map[string]time.Time{"": day("2025-05-15")}})
		must(t, err)
		equal(t, []any{got.Windows[0].Days, got.Windows[0].Missing[0], got.Windows[0].CountMissing}, []any{19, "2025-05-20", NotCollected})
		return nil
	})
	l.read(func(r *Reader) error {
		_, err := r.Observe(ObserveRequest{Dataset: ds, Unit: "没有这一列"})
		names(t, err, "unit")
		return nil
	})

	for field, w := range map[string]WindowSpec{
		"kind":        {Kind: "week", TZ: "UTC", Partial: Exclude, AsOf: day("2025-06-01")},
		"tz":          {Kind: Rolling, Partial: Exclude, AsOf: day("2025-06-01"), LengthDays: 7},
		"length_days": {Kind: Rolling, TZ: "UTC", Partial: Exclude, AsOf: day("2025-06-01")},
		"min_days":    {Kind: Rolling, TZ: "UTC", Partial: Exclude, AsOf: day("2025-06-01"), LengthDays: 7, MinDays: 8},
		"partial":     {Kind: CalendarMonth, TZ: "UTC", AsOf: day("2025-06-01")},
		"asof":        {Kind: CalendarMonth, TZ: "UTC", Partial: Exclude},
	} {
		_, err := l.SaveWindow(study, me, WindowRequest{head(l.id(), "", 0), w})
		names(t, err, field)
	}
}

func TestP11_R06_14_Arrival(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	const head = "id,text,date\n"
	l.clock = day("2025-05-31")
	l.enter("may", "2025-05-31", head+"1,甲,2025-05-01\n2,乙,2025-05-02\n3,丙,2025-05-03\n4,丁,2025-04-30\n")
	l.dataset(l.pick("2025-05-31T00:00:00Z", Latest, "exclude", "may"))
	old := l.window(WindowSpec{Kind: Rolling, TZ: "UTC", LengthDays: 31, Partial: Exclude, AsOf: day("2025-05-31")})
	april := l.window(WindowSpec{Kind: Rolling, TZ: "UTC", LengthDays: 7, Partial: Exclude, AsOf: day("2025-04-08")})
	monthly := l.window(WindowSpec{Kind: CalendarMonth, TZ: "UTC", Partial: Exclude, AsOf: day("2025-06-30")})
	sealed := l.dir + "/datasets/sealed.json" // of a later package
	must(t, writeFile(sealed, `{"state":"sealed"}`))
	before := tree(t, l.dir)

	l.clock = day("2025-06-30")
	l.enter("june", "2025-06-30", head+"1,甲,2025-05-01\n2,改,2025-05-02\n3,丙,2025-05-04\n5,新,2025-06-02\n", "may")
	for name, content := range before {
		equal(t, tree(t, l.dir)[name], content)
	}
	l.read(func(r *Reader) error {
		d, err := r.Diff(l.batch["june"])
		must(t, err)
		may, june := l.batch["may"], l.batch["june"]
		equal(t, d.Added, []Change{{"store:5", "", capture(june, 0, 5), true}})
		equal(t, d.Modified, []Change{{"store:2", capture(may, 0, 3), capture(june, 0, 3), true}, {"store:3", capture(may, 0, 4), capture(june, 0, 4), false}})
		equal(t, d.Deleted, []Gone{{"store:4", june.ID + ":d1", true}})
		equal(t, [][]string{d.Months, d.MonthsAdded}, [][]string{{"2025-04", "2025-05", "2025-06"}, {"2025-06"}})
		// The old window stays: the batch arrived after its time.
		want := []Affected{{old, []string{"2025-04", "2025-05"}, false, []string{PerCapture, PerVersion, Latest}},
			{monthly, []string{"2025-04", "2025-05", "2025-06"}, true, []string{PerCapture, PerVersion, Latest, covering}}}
		slices.SortFunc(want, func(a, b Affected) int { return compare(a.Window.ID, b.Window.ID) })
		if slices.ContainsFunc(d.Windows, func(a Affected) bool { return a.Window == april }) {
			t.Fatal("nothing changed in that week")
		}
		equal(t, d.Windows, want)
		return nil
	})
}

// A window counts a record for the unit that it had at the time of the window.
func TestUnitThen(t *testing.T) {
	t.Parallel()
	const top = "id,text,date,app\n"
	reading := comments("id", "text", "date", "app")
	reading.Roles.Product = "app"
	for name, june := range map[string]string{
		"another unit": "1,改,2025-05-10,乙\n",
		"no unit":      "1,改,2025-05-10,\n",
		"another day":  "1,改,2025-06-02,甲\n",
		"another one":  "2,新,2025-05-11,丙\n",
		"no day":       "1,改,,甲\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			enter := func(name, on, content string) {
				q := snapshot(on, nil)
				q.Targets = []Target{{ExpectedPages: new(1), ReceivedPages: []int{1}}}
				l.confirm(name, l.load(q, upload("a.csv", top+content)), reading)
			}
			enter("may", "2025-06-01", "1,原,2025-05-10,甲\n1,原,2025-05-12,丁\n1,二稿,2025-05-13,甲\n")
			enter("june", "2025-07-01", june)
			for _, basis := range []string{PerCapture, PerVersion, Latest} {
				for _, partial := range []string{Common, Assumption} {
					seen := []Observed{}
					w := l.window(WindowSpec{Kind: Rolling, LengthDays: 31, TZ: "UTC", Partial: partial, AsOf: day("2025-06-01")})
					for _, list := range [][]string{{"may"}, {"may", "june"}} {
						ds := l.dataset(l.pick("2025-12-01T00:00:00Z", basis, "include", list...))
						l.read(func(r *Reader) error {
							x, err := r.Observe(ObserveRequest{Dataset: ds, Windows: []refs.Ref{w}, Unit: "app"})
							must(t, err)
							seen = append(seen, *x)
							return nil
						})
					}
					late := slices.Clone(seen[1].Future)
					for i, o := range seen[1].Windows {
						late = append(late, o.Future...)
						if o.Unit != seen[0].Windows[min(i, len(seen[0].Windows)-1)].Unit {
							t.Fatal("a unit that nobody knew yet", o.Unit)
						}
						seen[1].Windows[i].Future, seen[1].Windows[i].Crossings = []string{}, seen[0].Windows[i].Crossings
					}
					if seen[1].Future = []string{}; len(late) == 0 || slices.ContainsFunc(late, func(id string) bool { return id != capture(l.batch["june"], 0, 2) }) {
						t.Fatal("what came later is not listed", late)
					}
					equal(t, seen[1], seen[0])
					got := map[string][]string{}
					for _, o := range seen[0].Windows {
						for _, x := range o.Items {
							got[o.Unit] = append(got[o.Unit], x[17:])
						}
					}
					equal(t, got, map[string]map[string][]string{PerCapture: {"甲": {"0:2", "0:4"}, "丁": {"0:3"}}, PerVersion: {"甲": {"0:2", "0:4"}}, Latest: {"甲": {"0:4"}}}[basis])
				}
			}
			// Seen from later, the change counts.
			if name == "another unit" {
				ds := l.dataset(l.pick("2025-12-01T00:00:00Z", Latest, "include", "may", "june"))
				w := l.window(WindowSpec{Kind: Rolling, LengthDays: 62, TZ: "UTC", Partial: Assumption, AsOf: day("2025-07-01")})
				l.read(func(r *Reader) error {
					x, err := r.Observe(ObserveRequest{Dataset: ds, Windows: []refs.Ref{w}, Unit: "app"})
					equal(t, []any{len(x.Windows), x.Windows[0].Unit, len(x.Windows[0].Items), x.Windows[0].Future}, []any{1, "乙", 1, []string{}})
					return err
				})
			}
		})
	}
}

// A day is complete when every target that reaches it is, and it needs one.
func TestEveryTarget(t *testing.T) {
	t.Parallel()
	const top = "id,text,date,app\n"
	reading := comments("id", "text", "date", "app")
	reading.Roles.Product = "app"
	type part struct {
		source string
		Target
	}
	x := func(source, product, version, from, to string, pages int) part {
		return part{source, Target{Product: product, AppVersion: version, Window: &Period{day(from), day(to), "UTC"}, ExpectedPages: &pages, ReceivedPages: []int{1}}}
	}
	for name, c := range map[string]struct {
		unit    string
		parts   []part
		days    int
		missing Missing
	}{
		"both sources":           {"", []part{x("a", "甲", "", "2025-04-01", "2025-06-01", 1), x("b", "甲", "", "2025-04-01", "2025-06-01", 1)}, 61, TrueZero},
		"one source is short":    {"", []part{x("a", "甲", "", "2025-04-01", "2025-06-01", 1), x("b", "甲", "", "2025-04-01", "2025-06-01", 2)}, 0, NotCollected},
		"it is short in May":     {"", []part{x("a", "甲", "", "2025-04-01", "2025-06-01", 1), x("b", "甲", "", "2025-05-01", "2025-06-01", 2)}, 30, NotCollected},
		"a version a month":      {"", []part{x("a", "甲", "1", "2025-04-01", "2025-05-01", 1), x("a", "甲", "2", "2025-05-01", "2025-06-01", 1)}, 61, TrueZero},
		"collected once more":    {"", []part{x("a", "甲", "", "2025-04-01", "2025-06-01", 2), x("a", "甲", "", "2025-04-01", "2025-06-01", 1)}, 61, TrueZero},
		"and once worse":         {"", []part{x("a", "甲", "", "2025-04-01", "2025-06-01", 1), x("a", "甲", "", "2025-04-01", "2025-06-01", 2)}, 61, TrueZero},
		"a month without any":    {"", []part{x("a", "甲", "", "2025-05-01", "2025-06-01", 1)}, 31, NotCollected},
		"no target at all":       {"", nil, 0, NotCollected},
		"part of a day":          {"", []part{x("a", "甲", "", "2025-04-01", "2025-06-01", 1), {"b", Target{Window: &Period{at("2025-05-01T12:00:00Z"), day("2025-06-01"), "UTC"}, ExpectedPages: new(1), ReceivedPages: []int{1}}}}, 60, NotCollected},
		"another product":        {"app", []part{x("a", "甲", "", "2025-04-01", "2025-06-01", 1), x("b", "乙", "", "2025-04-01", "2025-06-01", 2)}, 61, TrueZero},
		"the same one":           {"app", []part{x("a", "甲", "", "2025-04-01", "2025-06-01", 1), x("b", "甲", "", "2025-04-01", "2025-06-01", 2)}, 0, NotCollected},
		"a unit of no target":    {"text", []part{x("a", "甲", "", "2025-04-01", "2025-06-01", 1)}, 61, TrueZero},
		"which may be the short": {"text", []part{x("a", "甲", "", "2025-04-01", "2025-06-01", 1), x("a", "乙", "", "2025-04-01", "2025-06-01", 2)}, 0, NotCollected},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			list := []string{}
			for i, p := range append(c.parts, part{source: "none"}) {
				q := snapshot("2025-06-01", nil)
				q.Source, q.Mode, q.Targets = p.source, Incremental, []Target{p.Target}
				q.Window.Start = day("2025-01-01").AddDate(0, 0, i)
				if p.source == "none" {
					q.Targets = nil
				}
				list = append(list, fmt.Sprint(i))
				l.confirm(list[i], l.load(q, upload("a.csv", top)), reading)
			}
			ds := l.dataset(l.pick("2025-06-01T00:00:00Z", Latest, "include", list...))
			w := l.window(WindowSpec{Kind: Rolling, LengthDays: 61, TZ: "UTC", Partial: Assumption, AsOf: day("2025-06-01")})
			unit := map[string]string{"app": "甲", "text": "闪退"}[c.unit]
			l.read(func(r *Reader) error {
				got, err := r.Observe(ObserveRequest{Dataset: ds, Windows: []refs.Ref{w}, Unit: c.unit, Events: map[string]time.Time{unit: day("2025-05-01")}})
				must(t, err)
				equal(t, []any{got.Windows[0].Days, got.Windows[0].CountMissing}, []any{c.days, c.missing})
				return nil
			})
		})
	}
}

// What a batch does to a window is more than what became of the records.
func TestAffectedWindows(t *testing.T) {
	t.Parallel()
	const top, was = "id,text,date\n", "id,text,date\n1,A,2025-05-10\n"
	span := func(from, to string) func(*ImportRequest) {
		return func(q *ImportRequest) { q.Window = Period{day(from), day(to), "UTC"} }
	}
	delete := func(id string) func(*ImportRequest) {
		return func(q *ImportRequest) { q.Deletions = []Removal{{id, nil, day("2025-06-20")}} }
	}
	every := []string{PerCapture, PerVersion, Latest}
	for name, c := range map[string]struct {
		content  string
		change   func(*ImportRequest) // of a complete collection of June
		changes  []string             // in the window of May
		modified int
		versions []string
	}{
		"nothing":             {top, nil, nil, 0, nil},
		"the same again":      {was, nil, []string{PerCapture}, 0, nil},
		"there and back":      {top + "1,B,2025-05-10\n1,A,2025-05-10\n", nil, []string{PerCapture, PerVersion}, 0, []string{"0:2"}},
		"another text":        {top + "1,B,2025-05-10\n", nil, every, 1, []string{"0:2"}},
		"another day":         {top + "1,A,2025-06-10\n", nil, []string{Latest}, 1, nil},
		"a new one":           {top + "2,B,2025-05-11\n", nil, every, 0, []string{"0:2"}},
		"a new one in June":   {top + "2,B,2025-06-11\n", nil, nil, 0, []string{"0:2"}},
		"deleted":             {top, delete("1"), every, 0, nil},
		"deleted since April": {top, delete("0"), every, 0, nil},
		"more of May":         {top, span("2025-05-20", "2025-07-01"), []string{covering}, 0, nil},
		"April to June":       {top, span("2025-04-01", "2025-07-01"), []string{covering}, 0, nil},
		"April alone":         {top, span("2025-04-01", "2025-05-01"), nil, 0, nil},
		"May once more":       {top, span("2025-05-01", "2025-05-20"), nil, 0, nil},
		"May in part": {top, func(q *ImportRequest) {
			span("2025-05-01", "2025-05-20")(q)
			q.Targets[0].ExpectedPages = new(2)
		}, nil, 0, nil},
		"May made up for": {top, func(q *ImportRequest) {
			span("2025-05-01", "2025-05-20")(q)
			q.Targets[0].Product = "丙"
		}, []string{covering}, 0, nil},
		"May elsewhere in part": {top, func(q *ImportRequest) {
			span("2025-05-01", "2025-05-02")(q)
			q.Targets[0].Product, q.Targets[0].ExpectedPages = "乙", new(2)
		}, []string{covering}, 0, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			l.enter("april", "2025-04-20", top+"0,C,2025-05-09\n")
			enter := func(name, on, from, to, content string, previous string, change func(*ImportRequest)) {
				q := snapshot(on, new(l.batch[previous]))
				q.Mode, q.Window = Incremental, Period{day(from), day(to), "UTC"}
				if change != nil {
					change(&q)
				}
				l.confirm(name, l.load(q, upload("a.csv", content)), comments("id", "text", "date"))
			}
			enter("may", "2025-06-01", "2025-05-01", "2025-05-20", was, "april", func(q *ImportRequest) {
				q.Targets = append(q.Targets, Target{Product: "丙", ExpectedPages: new(2), ReceivedPages: []int{1}})
			})
			// The researcher widened the window, and somebody still uses the first.
			spec := WindowSpec{Kind: Rolling, LengthDays: 31, TZ: "UTC", Partial: Exclude, AsOf: day("2025-06-01")}
			old := l.window(spec)
			spec.LengthDays, spec.AsOf = 7, day("2025-03-01")
			o, err := l.SaveWindow(study, me, WindowRequest{head(l.id(), old.ID, 1), spec})
			must(t, err)
			spec.LengthDays, spec.AsOf = 40, day("2025-08-01")
			unused := l.window(spec) // from June 22 on
			ds := l.dataset(l.pick("2025-06-01T00:00:00Z", PerCapture, "include", "may"))
			before := tree(t, l.dir)
			enter("june", "2025-07-01", "2025-06-01", "2025-07-01", c.content, "may", c.change)
			now := tree(t, l.dir)
			for name, content := range before {
				equal(t, now[name], content)
			}
			l.read(func(r *Reader) error {
				d, err := r.Diff(l.batch["june"])
				must(t, err)
				equal(t, []int{len(d.Modified), d.Captures}, []int{c.modified, strings.Count(c.content, "\n") - 1})
				versions := []string(nil)
				for _, x := range d.Versions {
					versions = append(versions, x.After[17:])
				}
				equal(t, versions, c.versions)
				got := []string(nil)
				for _, x := range d.Windows {
					switch x.Window {
					case old:
						got = x.Changes
						equal(t, []any{x.Months, x.Enters}, []any{[]string{"2025-05"}, false})
					case o.Ref:
						t.Fatal("nothing changed in February")
					case unused:
						equal(t, x.Enters, true)
					}
				}
				equal(t, got, c.changes)
				n := 0
				err = r.Items(ds, func(Item) error { n++; return nil })
				equal(t, n, 1)
				return err
			})
		})
	}
}
