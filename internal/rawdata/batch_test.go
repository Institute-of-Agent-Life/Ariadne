package rawdata

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestP11_R04_03_Population(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.enter("may", "2025-05-03", "id,text\n1,好\n")
	l.read(func(r *Reader) error {
		_, err := r.Questions(l.batch["may"])
		refused(t, err, "row_meaning_missing")
		return nil
	})
	q := MeaningRequest{RequestID: l.id(), Batch: l.batch["may"], Meaning: Meaning{Unit: "一条评论", GeneratedBy: "写评论的用户", Population: "写过评论的人", Excludes: []string{"没有评论的用户", "已退出的用户"}}}
	bad := q
	bad.Unit = " "
	_, err := l.SetMeaning(study, me, bad)
	names(t, err, "row_meaning")
	_, err = l.SetMeaning(study, bot, q)
	is(t, err, refs.ErrIdentity)
	_, err = l.SetMeaning(study, me, q)
	must(t, err)
	l.read(func(r *Reader) error {
		got, err := r.Questions(l.batch["may"])
		must(t, err)
		equal(t, got.Columns, []string{"id", "text"})
		equal(t, got.Cannot, []string{"本表不能直接回答关于「没有评论的用户」的问题", "本表不能直接回答关于「已退出的用户」的问题"})
		return nil
	})
}

func TestP11_R06_01_Batch(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	const content = "id,text\n1,好\n"
	q := snapshot("2025-05-03", nil)
	q.RequestID = "first"
	x := l.load(q, upload("a.csv", content))
	if x.Existing || len(x.Same) > 0 {
		t.Fatal("a first import has no equal", x)
	}
	l.confirm("may", x, comments("id", "text"))
	before := tree(t, l.dir)
	// The same act of collecting is one batch, under this request or another.
	for _, id := range []string{"first", "second"} {
		q.RequestID = id
		again := l.load(q, upload("a.csv", content))
		equal(t, again.Object.Ref, x.Object.Ref)
		equal(t, again.Existing, id == "second")
	}
	equal(t, tree(t, l.dir), before)

	// Another account of it is a conflict that says what differs.
	other := q
	other.RequestID, other.Mode = "third", Partial
	_, err := l.Import(study, me, other, []Upload{upload("a.csv", content+"2,坏\n")})
	is(t, err, refs.ErrConflict)
	var c *BatchConflict
	if !errors.As(err, &c) || c.Batch != x.Batch {
		t.Fatal(err)
	}
	equal(t, c.Differences, []string{"files", "mode"})
	for name, content := range before {
		equal(t, tree(t, l.dir)[name], content)
	}
	other.RequestID = "first"
	_, err = l.Import(study, me, other, []Upload{upload("a.csv", content)})
	is(t, err, refs.ErrConflict)

	// A correction stands beside the batch, and no dataset counts both.
	fix := q
	fix.RequestID, fix.Corrects = "fourth", new(l.batch["may"])
	l.confirm("fixed", l.load(fix, upload("a.csv", content+"2,坏\n")), comments("id", "text"))
	for name, content := range before {
		equal(t, tree(t, l.dir)[name], content)
	}
	l.read(func(r *Reader) error {
		_, err := r.Select(l.pick("2025-12-31T00:00:00Z", Latest, "include", "may", "fixed"))
		refused(t, err, "batch_and_correction:"+l.batch["fixed"].ID)
		return nil
	})
	wrong := snapshot("2025-05-04", nil)
	wrong.RequestID, wrong.Corrects = "fifth", new(l.batch["may"])
	_, err = l.Import(study, me, wrong, []Upload{upload("a.csv", content)})
	names(t, err, "corrects")

	// The same content on another day is another batch, and says so.
	june := l.load(snapshot("2025-06-03", nil), upload("b.csv", content))
	if june.Existing || june.Batch == x.Batch {
		t.Fatal("another day is another act of collecting")
	}
	equal(t, june.Same, []Twin{{"b.csv", x.Batch}})
}

func TestOrigin(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.clock = day("2025-06-01")
	file := []Upload{upload("a.csv", "id,text\n1,好\n")}
	for field, change := range map[string]func(*ImportRequest){
		"source":         func(q *ImportRequest) { q.Source = "a:b" },
		"source ":        func(q *ImportRequest) { q.Source = "tmp" },
		"mode":           func(q *ImportRequest) { q.Mode = "all" },
		"collected_at":   func(q *ImportRequest) { q.CollectedAt = day("2025-06-02") },
		"window":         func(q *ImportRequest) { q.Window.TZ = "Local" },
		"window ":        func(q *ImportRequest) { q.Window.End = q.Window.Start },
		"deletions":      func(q *ImportRequest) { q.Deletions = []Removal{{"1", nil, day("2025-06-02")}} },
		"deletions ":     func(q *ImportRequest) { q.Deletions = []Removal{{"1", new(day("2025-05-09")), day("2025-05-08")}} },
		"deletions  ":    func(q *ImportRequest) { q.Deletions = []Removal{{"\u200b", nil, day("2025-05-08")}} },
		"targets":        func(q *ImportRequest) { q.Targets = append(q.Targets, q.Targets[0]) },
		"targets ":       func(q *ImportRequest) { q.Targets[0].ReceivedPages = []int{2} },
		"targets  ":      func(q *ImportRequest) { q.Targets[0].Failures = []Page{{1, "x"}} },
		"targets.window": func(q *ImportRequest) { q.Targets[0].Window = &Period{} },
	} {
		q := snapshot("2025-05-31", nil)
		q.RequestID = l.id()
		change(&q)
		_, err := l.Import(study, me, q, file)
		names(t, err, strings.TrimSpace(field))
	}
	q := snapshot("2025-05-31", nil)
	q.RequestID = l.id()
	_, err := l.Import(study, bot, q, file)
	is(t, err, refs.ErrIdentity)
	_, err = l.Import(study, me, q, nil)
	names(t, err, "files")
	// The batch before has to be of the same source.
	l.enter("may", "2025-05-03", "id,text\n1,好\n")
	q.Source, q.Previous = "other", new(l.batch["may"])
	_, err = l.Import(study, me, q, file)
	names(t, err, "previous")
}

// Neither a stored file nor a message may tell where an upload came from.
func TestNoPath(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	const secret = "secret-folder"
	q := snapshot("2025-05-03", nil)
	for i, name := range []string{"/home/" + secret + "/a.csv", `C:\` + secret + `\b.csv`} {
		q.CollectedAt = q.CollectedAt.AddDate(0, 0, i)
		q.RequestID = l.id()
		x := l.load(q, upload(name, "id,text\n1,好\n"))
		got, err := refs.Read[Import](x.Object)
		must(t, err)
		equal(t, got.Files[0].Name, []string{"a.csv", "b.csv"}[i])
	}
	gone := t.TempDir() + "/" + secret
	open := func() (io.ReadCloser, error) { return os.Open(gone) }
	broken := func() (io.ReadCloser, error) { return os.Open(t.TempDir()) } // opens, and fails to read
	halfway := 0
	later := func() (io.ReadCloser, error) {
		if halfway++; halfway > 1 {
			return nil, &os.PathError{Op: "open", Path: gone, Err: os.ErrPermission}
		}
		return upload("", "id,text\n1,另一份\n").Open()
	}
	for _, f := range []func() (io.ReadCloser, error){open, broken, later} {
		q.CollectedAt = q.CollectedAt.AddDate(0, 0, 1)
		q.RequestID = l.id()
		_, err := l.Import(study, me, q, []Upload{{gone + "/c.csv", f}})
		is(t, err, ErrUnreadable)
		if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "/") {
			t.Fatal("the message names the folder:", err)
		}
	}
	for name, content := range everything(t, l.dir) {
		if strings.Contains(name+content, secret) {
			t.Fatal(name, "names the folder")
		}
	}
	for _, name := range []string{"a/", "..", "x\n.csv", " "} {
		q.RequestID = l.id()
		_, err := l.Import(study, me, q, []Upload{upload(name, "id\n")})
		names(t, err, "files.name")
	}
}

// A file that changes between the two readings is refused and leaves nothing.
func TestChangedFile(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	n := 0
	u := Upload{"a.csv", func() (io.ReadCloser, error) {
		n++
		return io.NopCloser(strings.NewReader(fmt.Sprintf("id,text\n%d,好\n", n))), nil
	}}
	q := snapshot("2025-05-03", nil)
	q.RequestID = l.id()
	_, err := l.Import(study, me, q, []Upload{u})
	is(t, err, ErrChanged)
	equal(t, len(tree(t, l.dir)), 0)
}

func TestLimits(t *testing.T) {
	t.Parallel()
	small := upload("a.csv", "id,text\n1,好\n2,坏\n")
	for name, set := range map[string]func(*limits){
		"file":       func(m *limits) { m.file = int64(len("id,text\n1,好\n2,坏\n")) - 1 },
		"row":        func(m *limits) { m.row = 6 },
		"columns":    func(m *limits) { m.columns = 1 },
		"rows":       func(m *limits) { m.rows = 1 },
		"files":      func(m *limits) { m.files = 1 },
		"every rows": func(m *limits) { m.rows = 3 }, // over all files together
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			m := l.bounds()
			l.limits = &m
			set(&m)
			q := snapshot("2025-05-03", nil)
			q.RequestID = l.id()
			_, err := l.Import(study, me, q, []Upload{small, upload("b.csv", "id,text\n3,好\n4,好\n")})
			is(t, err, ErrTooLarge)
			equal(t, len(everything(t, l.dir)), 0)
		})
	}
	// At the limits everything is fine.
	l := fresh(t)
	l.limits = &limits{file: 24, row: 7, columns: 2, rows: 2, files: 1, keys: 1}
	l.load(snapshot("2025-05-03", nil), small)
	// A row without an end is given up before all of it is in memory.
	l.limits = &limits{file: 1 << 40, row: 1 << 10, columns: 2, rows: 2, files: 1}
	read := 0
	q := snapshot("2025-05-04", nil)
	q.RequestID = l.id()
	_, err := l.Import(study, me, q, []Upload{{"a.csv", func() (io.ReadCloser, error) { return io.NopCloser(endless{&read}), nil }}})
	is(t, err, ErrTooLarge)
	if read > 1<<20 {
		t.Fatal("read", read, "bytes of a row that is too long")
	}
}

type endless struct{ n *int }

func (e endless) Read(b []byte) (int, error) {
	if *e.n > 1<<26 { // without the limit the test would take all memory
		return 0, io.EOF
	}
	for i := range b {
		b[i] = 'x'
	}
	*e.n += len(b)
	return len(b), nil
}

func everything(t testing.TB, dir string) map[string]string {
	out := map[string]string{}
	for _, sub := range []string{"", "/intents"} {
		if _, err := os.Stat(dir + sub); err == nil {
			for name, content := range tree(t, dir+sub) {
				out[sub+"/"+name] = content
			}
		}
	}
	return out
}

func TestP11_R06_02_Temporary(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	r := comments("id", "text")
	r.Columns["id"] = Field{Type: "text", MissingCodes: map[string]Missing{"NA": Unknown}}
	x := l.load(snapshot("2025-06-03", nil), upload("a.csv", "id,text\n,甲\n\u200b ,乙\n"), upload("b.csv", "id,text\n,甲\nNA,丙\n7,丁\n"))
	l.confirm("june", x, r)
	want := []string{"store:7"}
	for file := range 2 {
		for line := 2; line < 4; line++ {
			want = append(want, "tmp:"+capture(l.batch["june"], file, line))
		}
	}
	got := []string{}
	l.read(func(r *Reader) error {
		return r.Captures(l.batch["june"], func(_ refs.Ref, c Capture) error {
			equal(t, c.NoReliableID, c.Record != "store:7")
			got = append(got, c.Record)
			return nil
		})
	})
	slices.Sort(got)
	equal(t, got, want)
}

func TestP11_R06_03_utf_Encoding(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	const text = "id,text,date,score\n001,𠮷好,03/04/2025,5星\n1,坏,13/04/2025,-99\n3,中,05/05/2025,2\n"
	wide := func(big bool) string {
		out := []byte{}
		for _, u := range utf16.Encode([]rune("\ufeff" + text)) {
			if big {
				out = append(out, byte(u>>8), byte(u))
			} else {
				out = append(out, byte(u), byte(u>>8))
			}
		}
		return string(out)
	}
	files := map[string]string{"utf-8": text, "utf-8-bom": "\ufeff" + text, "utf-16le": wide(false), "utf-16be": wide(true)}
	for i, encoding := range sorted(files) {
		x := l.load(snapshot(fmt.Sprintf("2025-05-%02d", i+1), nil), upload("a.csv", files[encoding]))
		l.read(func(r *Reader) error {
			p, err := r.Parse(x.Batch)
			must(t, err)
			equal(t, []any{p.Files[0].Encoding, p.Files[0].Rows, p.Files[0].Problem}, []any{encoding, 3, ""})
			id, date, score := p.Files[0].Columns[0], p.Files[0].Columns[2], p.Files[0].Columns[3]
			equal(t, []any{id.LeadingZeros, id.Suggested, id.Unmergeable}, []any{1, "text", 2})
			equal(t, date.Formats, map[string]int{"DD/MM/YYYY": 3, "MM/DD/YYYY": 2})
			equal(t, []int{date.AmbiguousDates, date.NoTimeZone}, []int{1, 3})
			equal(t, score.Units, map[string]int{"星": 1})
			equal(t, score.MissingCodes, map[string]int{"-99": 1})
			found := []Finding{}
			must(t, r.Findings(x.Batch, func(f Finding) error { found = append(found, f); return nil }))
			equal(t, found, []Finding{{0, 2, "date", AmbiguousDate, "03/04/2025", ""}, {0, 2, "id", Unmergeable, "001", "1"}, {0, 3, "id", Unmergeable, "1", "1"}})
			return nil
		})
	}
	// Other bytes are kept as they are, and nothing is made of them.
	for i, bytes := range []string{"id,text\n1,\xba\xc3\n", "id\x00,\x00", "\xff\xfei\x00d\x00\n\x00\x00\xd8", "\xff\xfei\x00d", "\xff\xfe\x00\x00i\x00\x00\x00"} {
		x := l.load(snapshot(fmt.Sprintf("2025-06-%02d", i+1), nil), upload("a.csv", bytes))
		imported, err := refs.Read[Import](x.Object)
		must(t, err)
		equal(t, tree(t, l.dir)["raw/p11@synthetic/files/"+imported.Files[0].SHA256] == bytes, true)
		_, err = l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: x.Batch, Reading: comments("id", "text")})
		refused(t, err, "file:unsupported_encoding")
	}
	for i, content := range []string{"", "id,id\n1,2\n", "id,\n1,2\n", "\"id,text\n"} {
		x := l.load(snapshot(fmt.Sprintf("2025-07-%02d", i+1), nil), upload("a.csv", content))
		_, err := l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: x.Batch, Reading: comments("id", "text")})
		refused(t, err, "file:header")
	}
	x := l.load(snapshot("2025-08-01", nil), upload("a.csv", "id,text\n1,a\n"), upload("b.csv", "text,id\na,1\n"))
	_, err := l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: x.Batch, Reading: comments("id", "text")})
	refused(t, err, "file:columns_differ")
}

// The rows of a file as they are, with the line where each begins.
func TestRows(t *testing.T) {
	t.Parallel()
	type want struct {
		Line   int
		Cells  []string
		Broken string
	}
	for content, rows := range map[string][]want{
		"a,b\n1,2\n":                         {{2, []string{"1", "2"}, ""}},
		"a,b\r\n1,2":                         {{2, []string{"1", "2"}, ""}},
		"a,b\r1,2\r3,4\r":                    {{2, []string{"1", "2"}, ""}, {3, []string{"3", "4"}, ""}},
		"a,b\n\n\n1,\n":                      {{4, []string{"1", ""}, ""}},
		"a,b\n\"x\r\ny\"\"z\",2\n3,4\n":      {{2, []string{"x\r\ny\"z", "2"}, ""}, {4, []string{"3", "4"}, ""}},
		"a,b\nhe said \"no\",2\n":            {{2, []string{"he said \"no\"", "2"}, ""}},
		"a,b\n\"x\"y,2\n3,4\n":               {{2, nil, "\"x\"y,2"}, {3, []string{"3", "4"}, ""}},
		"a,b\n1\n1,2,3\n5,6\n":               {{2, nil, "1"}, {3, nil, "1,2,3"}, {4, []string{"5", "6"}, ""}},
		"a,b\n1,\"cut off\nin the middle 2,": {{2, nil, "1,\"cut off\nin the middle 2,"}},
		"a,b\n":                              {},
	} {
		m := (&Store{}).bounds()
		got := []want{}
		s, err := m.sheet(strings.NewReader(content), "a.csv", func(_ []string, r row) error {
			w := want{Line: r.line, Cells: r.cells}
			if r.broken {
				w = want{r.line, nil, r.raw}
			}
			got = append(got, w)
			return nil
		})
		must(t, err)
		equal(t, got, rows)
		equal(t, s.Rows+s.Failed, len(rows))
	}
	m := (&Store{}).bounds()
	s, err := m.sheet(strings.NewReader("a\tb,c\n1\t2\n"), "a.TSV", func([]string, row) error { return nil })
	must(t, err)
	equal(t, s.Header, []string{"a", "b,c"})
}

// Rows that could not be read are listed, and nobody goes on without knowing.
func TestFailedRows(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.load(snapshot("2025-05-03", nil), upload("a.csv", "id,text\n1,好\n2\n3,\"坏"))
	l.read(func(r *Reader) error {
		found := []Finding{}
		must(t, r.Findings(x.Batch, func(f Finding) error { found = append(found, f); return nil }))
		equal(t, found, []Finding{{0, 3, "", FailedRow, "2", ""}, {0, 4, "", FailedRow, "3,\"坏", ""}})
		// Whose rows these were is unknown, so nothing is complete.
		c, err := r.Coverage(x.Batch)
		equal(t, []any{c[0].Status, c[0].UnreadRows}, []any{Partial, 2})
		return err
	})
	q := FieldsRequest{RequestID: l.id(), Batch: x.Batch, Reading: comments("id", "text")}
	_, err := l.Confirm(study, me, q)
	refused(t, err, "failed_rows_unconfirmed")
	q.RequestID, q.FailedRows = l.id(), 2
	_, err = l.Confirm(study, me, q)
	must(t, err)
}

// Keys that look alike stay as many records as there are spellings.
func TestKeys(t *testing.T) {
	t.Parallel()
	keys := []string{"001", "1", "１", " 1", "1 ", "1\u200b", "A", "a", "Ａ", "0", "00", "10", "x"}
	content := "id,text\n"
	for _, k := range keys {
		content += k + ",同\n"
	}
	l := fresh(t)
	l.enter("may", "2025-05-03", content)
	equal(t, len(l.asOf("2025-12-31T00:00:00Z", "may")), len(keys))
	listed := map[string][]string{}
	l.read(func(r *Reader) error {
		return r.Findings(l.batch["may"].ID, func(f Finding) error {
			if f.Column == "id" {
				listed[f.Key] = append(listed[f.Key], f.Text)
			}
			return nil
		})
	})
	equal(t, listed, map[string][]string{"1": keys[:6], "a": keys[6:9], "0": keys[9:11]})
	// With too many odd keys the report says that nobody compared them.
	m := l.bounds()
	m.keys = 2
	l.limits = &m
	x := l.load(snapshot("2025-05-04", nil), upload("a.csv", content))
	l.read(func(r *Reader) error {
		p, err := r.Parse(x.Batch)
		equal(t, []any{p.Files[0].Columns[0].KeysUnchecked, p.Files[0].Columns[0].Unmergeable}, []any{true, 0})
		return err
	})
}

func TestP11_R06_04_Coverage(t *testing.T) {
	t.Parallel()
	for status, targets := range map[string][]Target{
		Complete: {{ExpectedPages: new(2), ReceivedPages: []int{2, 1}}, {ExpectedPages: new(1), ReceivedPages: []int{1, 1}}},
		Partial: {{ExpectedPages: new(2), ReceivedPages: []int{1}}, {ExpectedPages: new(1), ReceivedPages: []int{1}, Truncated: true},
			{ExpectedPages: new(2), ReceivedPages: []int{1}, Failures: []Page{{2, "超时"}}}, {ReceivedPages: []int{1}, Truncated: true},
			{ReceivedPages: []int{1}, Failures: []Page{{2, "超时"}}}},
		Failed:          {{ExpectedPages: new(2), Failures: []Page{{1, "拒绝"}}}},
		string(Unknown): {{}, {ExpectedPages: new(2)}, {ReceivedPages: []int{1, 2}}},
	} {
		for _, x := range targets {
			got, err := covered([]Target{x}, all)
			must(t, err)
			if got[0].Status != status {
				t.Fatalf("%+v is %s, want %s", x, got[0].Status, status)
			}
		}
	}
	got, err := covered([]Target{{ExpectedPages: new(3), ReceivedPages: []int{1, 1, 1}}}, all)
	must(t, err)
	equal(t, []any{got[0].MissingPages, got[0].Duplicates}, []any{[]int{2, 3}, []int{1}})

	// Only two complete collections show that a record is gone.
	const before, after = "id,text,date\n1,好,2025-05-01\n002,坏,2025-05-01\n,没有编号,2025-05-01\n", "id,text,date\n1,好,2025-05-01\n"
	for name, c := range map[string]struct {
		change  func(*ImportRequest)
		content string
		gone    []string
		unseen  []string
	}{
		"complete":      {nil, after, []string{"store:002"}, []string{"tmp:"}},
		"page missing":  {func(q *ImportRequest) { q.Targets[0].ExpectedPages = new(2) }, after, nil, []string{"store:002", "tmp:"}},
		"truncated":     {func(q *ImportRequest) { q.Targets[0].Truncated = true }, after, nil, []string{"store:002", "tmp:"}},
		"nothing said":  {func(q *ImportRequest) { q.Targets = nil }, after, nil, []string{"store:002", "tmp:"}},
		"incremental":   {func(q *ImportRequest) { q.Mode = Incremental }, after, nil, []string{"store:002", "tmp:"}},
		"narrower":      {func(q *ImportRequest) { q.Window.Start = day("2025-02-01") }, after, nil, []string{"store:002", "tmp:"}},
		"other product": {func(q *ImportRequest) { q.Targets[0].Product = "月" }, after, nil, []string{"store:002", "tmp:"}},
		"older":         {func(q *ImportRequest) { q.CollectedAt = day("2025-05-02") }, after, nil, []string{"store:002", "tmp:"}},
		"no name":       {nil, after + ",谁,2025-05-01\n", nil, []string{"store:002", "tmp:"}},
		"other zeros":   {nil, after + "2,坏,2025-05-01\n", nil, []string{"store:002", "tmp:"}},
		"nobody":        {nil, "id,text,date\n", []string{"store:1", "store:002"}, []string{"tmp:"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			l.enter("may", "2025-05-03", before)
			q := snapshot("2025-06-03", new(l.batch["may"]))
			if c.change != nil {
				c.change(&q)
			}
			l.confirm("june", l.load(q, upload("june.csv", c.content)), comments("id", "text", "date"))
			l.read(func(r *Reader) error {
				d, err := r.Diff(l.batch["june"])
				must(t, err)
				gone := []string(nil)
				for _, x := range d.Deleted {
					if !x.Inferred {
						t.Fatal("nobody reported", x)
					}
					gone = append(gone, x.Record)
				}
				equal(t, gone, c.gone)
				unseen := []string{}
				for _, x := range d.NotSeen {
					if strings.HasPrefix(x, "tmp:") {
						x = "tmp:"
					}
					unseen = append(unseen, x)
				}
				equal(t, unseen, c.unseen)
				if name == "other zeros" {
					equal(t, d.Lookalikes, [][2]string{{"store:002", "store:2"}})
				}
				return nil
			})
			for id, x := range l.asOf("2025-12-31T00:00:00Z", "may", "june") {
				equal(t, x.Deleted, slices.Contains(c.gone, "store:"+id))
			}
		})
	}
}

// With several products, each is judged by its own coverage.
func TestTargets(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	r := comments("id", "text", "date", "product")
	r.Roles.Product = "product"
	q := snapshot("2025-05-03", nil)
	q.Targets = []Target{{Product: "甲", ExpectedPages: new(1), ReceivedPages: []int{1}}, {Product: "乙", ExpectedPages: new(1), ReceivedPages: []int{1}},
		{Product: "丙", ExpectedPages: new(2), ReceivedPages: []int{1}}}
	l.confirm("may", l.load(q, upload("a.csv", "id,text,date,product\n1,a,2025-05-01,甲\n2,b,2025-05-01,乙\n3,c,2025-05-01,丙\n4,d,2025-05-01,丁\n")), r)
	q.Origin = snapshot("2025-06-03", new(l.batch["may"])).Origin
	q.Targets[1].ExpectedPages, q.Targets[2].ExpectedPages = new(2), new(1) // now 乙 is incomplete, as 丙 was before
	l.confirm("june", l.load(q, upload("a.csv", "id,text,date,product\n")), r)
	l.read(func(r *Reader) error {
		d, err := r.Diff(l.batch["june"])
		equal(t, d.Deleted, []Gone{{"store:1", l.batch["june"].ID + ":d1", true}})
		equal(t, d.NotSeen, []string{"store:2", "store:3", "store:4"})
		return err
	})
}

// Only a record that its target can be shown to cover is gone with it.
func TestOutsideTarget(t *testing.T) {
	t.Parallel()
	const top = "id,text,date,product,version\n"
	full := func(product, version, from, to string) Target {
		x := Target{Product: product, AppVersion: version, ExpectedPages: new(1), ReceivedPages: []int{1}}
		if from != "" {
			x.Window = &Period{day(from), day(to), "UTC"}
		}
		return x
	}
	short := func(x Target) Target { x.ExpectedPages = new(2); return x }
	named := func(change func(*Reading)) Reading {
		r := comments("id", "text", "date", "product", "version")
		r.Columns["product"] = Field{Type: "text", MissingCodes: map[string]Missing{"NA": NotVisible}}
		r.Roles.Product, r.Roles.AppVersion = "product", "version"
		if change != nil {
			change(&r)
		}
		return r
	}
	same := func(list ...Target) [2][]Target { return [2][]Target{list, list} }
	for name, c := range map[string]struct {
		rows    string
		targets [2][]Target // before and after
		change  func(*Reading)
		gone    []string
		later   func(*Reading) // of the second batch alone
	}{
		"other product":             {"1,a,2025-04-15,甲,1.0\n2,b,2025-04-15,乙,1.0\n", same(full("甲", "", "", "")), nil, []string{"store:1"}, nil},
		"other version":             {"1,a,2025-04-15,甲,1.0\n2,b,2025-04-15,甲,1.1\n", same(full("甲", "1.0", "", "")), nil, []string{"store:1"}, nil},
		"other time":                {"1,a,2025-04-15,甲,1.0\n2,b,2025-03-31,甲,1.0\n3,c,2025-05-01,甲,1.0\n", same(full("甲", "", "2025-04-01", "2025-05-01")), nil, []string{"store:1"}, nil},
		"two windows":               {"1,a,2025-04-15,甲,1.0\n2,b,2025-03-15,甲,1.0\n", same(full("甲", "", "2025-04-01", "2025-05-01"), short(full("甲", "", "2025-03-01", "2025-04-01"))), nil, []string{"store:1"}, nil},
		"nothing told":              {"1,a,2025-04-15,,\n2,b,2025-04-15,乙,1.1\n", same(full("", "", "", "")), nil, []string{"store:1", "store:2"}, nil},
		"missing cells":             {"1,a,2025-04-15,甲,1.0\n2,b,2025-04-15,NA,1.0\n3,c,2025-04-15,,1.0\n4,d,,甲,1.0\n5,e,2025-04-15,甲,\n", same(full("甲", "1.0", "", "")), nil, []string{"store:1"}, nil},
		"missing code":              {"1,a,2025-04-15,NA,1.0\n", same(full("NA", "", "", "")), nil, nil, nil},
		"no product column":         {"1,a,2025-04-15,甲,1.0\n", same(full("甲", "", "", "")), func(r *Reading) { r.Roles.Product = "" }, nil, nil},
		"no version column":         {"1,a,2025-04-15,甲,1.0\n", same(full("甲", "1.0", "", "")), func(r *Reading) { r.Roles.AppVersion = "" }, nil, nil},
		"no time column":            {"1,a,2025-04-15,甲,1.0\n", same(full("甲", "", "", "")), func(r *Reading) { r.Roles.EventAt = "" }, nil, nil},
		"two targets fit":           {"1,a,2025-04-15,甲,1.0\n2,b,2025-04-15,乙,1.0\n", same(full("甲", "", "", ""), full("", "1.0", "", "")), nil, []string{"store:2"}, nil},
		"two rows":                  {"1,a,2025-04-15,甲,1.0\n1,a,2025-04-15,乙,1.0\n2,b,2025-04-15,甲,1.0\n2,b,2025-04-15,甲,1.0\n3,c,2025-04-15,乙,1.0\n3,c,2025-04-15,甲,1.0\n", same(full("甲", "", "", "")), nil, []string{"store:2"}, nil},
		"part of it later":          {"1,a,2025-04-15,甲,1.0\n2,b,2025-03-15,甲,1.0\n", [2][]Target{{full("甲", "", "", "")}, {full("甲", "", "", ""), short(full("甲", "", "2025-04-01", "2025-05-01"))}}, nil, []string{"store:2"}, nil},
		"one product later":         {"1,a,2025-04-15,甲,1.0\n", [2][]Target{{full("", "", "", "")}, {full("甲", "", "", "")}}, nil, nil, nil},
		"one version later":         {"1,a,2025-04-15,甲,1.0\n", [2][]Target{{full("甲", "", "", "")}, {full("甲", "1.0", "", "")}}, nil, nil, nil},
		"another one is short":      {"1,a,2025-04-15,甲,1.0\n", [2][]Target{{full("甲", "", "", "")}, {full("甲", "", "", ""), short(full("乙", "", "", ""))}}, nil, []string{"store:1"}, nil},
		"no time column later":      {"1,a,2025-04-15,甲,1.0\n", same(full("", "", "", "")), nil, nil, func(r *Reading) { r.Roles.EventAt = "" }},
		"no product column later":   {"1,a,2025-04-15,甲,1.0\n", same(full("甲", "", "", "")), nil, nil, func(r *Reading) { r.Roles.Product = "" }},
		"no version column later":   {"1,a,2025-04-15,甲,1.0\n", same(full("甲", "1.0", "", "")), nil, nil, func(r *Reading) { r.Roles.AppVersion = "" }},
		"no use for a column later": {"1,a,2025-04-15,甲,1.0\n", same(full("甲", "", "", "")), nil, []string{"store:1"}, func(r *Reading) { r.Roles.AppVersion = "" }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			q := snapshot("2025-05-03", nil)
			q.Targets = c.targets[0]
			l.confirm("may", l.load(q, upload("a.csv", top+c.rows)), named(c.change))
			q = snapshot("2025-06-03", new(l.batch["may"]))
			q.Targets = c.targets[1]
			second := named(c.change)
			if c.later != nil {
				c.later(&second)
			}
			l.confirm("june", l.load(q, upload("a.csv", top)), second)
			got := []string(nil)
			l.read(func(r *Reader) error {
				d, err := r.Diff(l.batch["june"])
				for _, x := range d.Deleted {
					got = append(got, x.Record)
				}
				for id := range l.asOf2(r, "2025-05-31T00:00:00Z", "may") {
					equal(t, slices.Contains(d.NotSeen, id), !slices.Contains(c.gone, id))
				}
				return err
			})
			equal(t, got, c.gone)
			for id, x := range l.asOf("2025-12-31T00:00:00Z", "may", "june") {
				equal(t, x.Deleted, slices.Contains(c.gone, "store:"+id))
			}
		})
	}
}

// What the source reports itself needs no column to be believed.
func TestReportedWithoutTime(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.enter("may", "2025-05-03", "id,text,date\n1,a,2025-04-15\n2,b,2025-04-15\n")
	q := snapshot("2025-06-03", new(l.batch["may"]))
	q.Deletions = []Removal{{"1", nil, day("2025-06-01")}}
	l.confirm("june", l.load(q, upload("a.csv", "id,text\n")), comments("id", "text"))
	now := l.asOf("2025-12-31T00:00:00Z", "may", "june")
	equal(t, []bool{now["1"].Deleted, now["2"].Deleted}, []bool{true, false})
}

// An import that can never be confirmed can be corrected, without another time
// of collecting and with everything that was stored still there.
func TestCorrectImport(t *testing.T) {
	t.Parallel()
	const good = "id,text\n1,好\n"
	for name, files := range map[string][]Upload{
		"unsupported_encoding": {upload("a.csv", "id,text\n1,\xba\xc3\n")},
		"header":               {upload("a.csv", "id,id\n1,2\n")},
		"columns_differ":       {upload("a.csv", good), upload("b.csv", "text,id\na,1\n")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			q := snapshot("2025-05-03", nil)
			bad := l.load(q, files...)
			confirm := func(batch string) error {
				_, err := l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: batch, Reading: comments("id", "text")})
				return err
			}
			refused(t, confirm(bad.Batch), "file:"+name)
			was := tree(t, l.dir)
			q.RequestID = l.id()
			_, err := l.Import(study, me, q, []Upload{upload("a.csv", good)})
			is(t, err, refs.ErrConflict) // it has to say that it is a correction
			wrong := snapshot("2025-05-04", nil)
			wrong.RequestID, wrong.Corrects = l.id(), &bad.Object.Ref
			_, err = l.Import(study, me, wrong, []Upload{upload("a.csv", good)})
			names(t, err, "corrects")

			// The first correction is not right either.
			q.RequestID, q.Corrects = "", &bad.Object.Ref
			worse := l.load(q, upload("a.csv", "id,id\n3,4\n"))
			q.Corrects = &worse.Object.Ref
			fixed := l.load(q, upload("a.csv", good))
			for _, x := range []Imported{bad, worse} {
				refused(t, confirm(x.Batch), "corrected:"+fixed.Batch)
			}
			l.confirm("fixed", fixed, comments("id", "text"))
			now := tree(t, l.dir)
			for name, content := range was {
				equal(t, now[name], content)
			}
			l.read(func(r *Reader) error {
				list, err := r.Batches()
				must(t, err)
				equal(t, []any{len(list), list[0].Ref}, []any{1, l.batch["fixed"]})
				p, err := r.Parse(bad.Batch)
				equal(t, p.Files[len(files)-1].Problem, name)
				return err
			})
			equal(t, sorted(l.asOf("2025-12-31T00:00:00Z", "fixed")), []string{"1"})

			// What is part of the records is named as such.
			var o refs.Object
			l.read(func(r *Reader) (err error) { o, err = r.Version("import", fixed.Batch, 0); return err })
			q.RequestID, q.Corrects = l.id(), &o.Ref
			_, err = l.Import(study, me, q, []Upload{upload("a.csv", good+"2,坏\n")})
			names(t, err, "corrects")
			q.RequestID, q.Corrects = "", new(l.batch["fixed"])
			l.confirm("again", l.load(q, upload("a.csv", good+"2,坏\n")), comments("id", "text"))
		})
	}
	// One that could be confirmed can be corrected too, and then no longer is.
	l := fresh(t)
	q := snapshot("2025-05-03", nil)
	first := l.load(q, upload("a.csv", good))
	q.Corrects = &first.Object.Ref
	second := l.load(q, upload("a.csv", good+"2,坏\n"))
	_, err := l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: first.Batch, Reading: comments("id", "text")})
	refused(t, err, "corrected:"+second.Batch)
	l.confirm("second", second, comments("id", "text"))
}

// No two accounts of one act of collecting count together, however many
// corrections lie between them.
func TestCorrectionChain(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	const top = "id,text\n1,好\n"
	l.enter("a", "2025-05-03", top)
	for i, name := range []string{"b", "c"} {
		q := snapshot("2025-05-03", nil)
		q.Corrects = new(l.batch[[]string{"a", "b"}[i]])
		l.confirm(name, l.load(q, upload("a.csv", top+strings.Repeat("2,坏\n", i+1))), comments("id", "text"))
	}
	l.enter("other", "2025-05-04", top)
	const when = "2025-12-31T00:00:00Z"
	made := map[string]refs.Ref{}
	for _, name := range []string{"a", "b", "c"} {
		made[name] = l.dataset(l.pick(when, PerCapture, "include", name, "other"))
	}
	was := tree(t, l.dir)
	for _, pair := range [][]string{{"a", "b"}, {"b", "c"}, {"a", "c"}, {"c", "other", "a"}} {
		q := l.pick(when, PerCapture, "include", pair...)
		_, err := l.CreateDataset(study, me, DatasetRequest{RequestID: l.id(), Selection: q})
		late := pair[1]
		if len(pair) == 3 {
			late = "c"
		}
		refused(t, err, "batch_and_correction:"+l.batch[late].ID)
	}
	equal(t, tree(t, l.dir), was)
	// Nor when one of them is only the right table of a join.
	for _, name := range []string{"a", "b", "c", "other"} {
		l.meaning(name)
	}
	join := func(left, right, cardinality string) refs.Ref {
		o, err := l.CreateJoin(study, me, JoinRequest{head(l.id(), "", 0), JoinSpec{Left: l.side(left, "id"), Right: l.side(right, "id"), Cardinality: cardinality}})
		must(t, err)
		return o.Ref
	}
	try := func(left string, joins ...refs.Ref) error {
		_, err := l.CreateDataset(study, me, DatasetRequest{RequestID: l.id(), Selection: l.pick(when, Latest, "include", left), Joins: joins})
		return err
	}
	for _, c := range [][3]string{{"a", "b", OneOne}, {"a", "c", OneMany}, {"c", "a", ManyOne}} {
		refused(t, try(c[0], join(c[0], c[1], c[2])), "batch_and_correction:"+l.batch[c[1]].ID)
	}
	must(t, try("a", join("a", "other", OneOne)))
	must(t, try("a", join("a", "a", OneOne))) // one account twice is still one
	for i, name := range []string{"a", "b", "c"} {
		n := 0
		l.read(func(r *Reader) error { return r.Items(made[name], func(Item) error { n++; return nil }) })
		equal(t, n, i+2)
	}
}

// Of what arrives at one instant, the later import is the later one, whatever
// its digest.
func TestOneInstant(t *testing.T) {
	t.Parallel()
	for _, turn := range [][]string{{"A", "B"}, {"B", "A"}} {
		l := fresh(t)
		same := map[string]Imported{}
		for i, name := range turn {
			q := snapshot("2025-06-01", nil)
			q.Window.Start = day(map[string]string{"A": "2025-01-01", "B": "2025-02-01"}[name])
			same[name] = l.load(q, upload("a.csv", "id,text\n1,"+name+"\n"))
			x, err := refs.Read[Import](same[name].Object)
			must(t, err)
			equal(t, x.Arrival, i+1)
		}
		// Who is confirmed first does not matter, nor the order of a request.
		for _, name := range []string{"A", "B"} {
			l.confirm(name, same[name], comments("id", "text"))
		}
		l.read(func(r *Reader) error {
			list, err := r.Batches()
			equal(t, []refs.Ref{list[0].Ref, list[1].Ref}, []refs.Ref{l.batch[turn[0]], l.batch[turn[1]]})
			return err
		})
		again := open(t, l.dir)
		again.batch, again.field = l.batch, l.field
		for _, x := range []*lab{l, again} {
			for _, list := range [][]string{{"A", "B"}, {"B", "A"}} {
				equal(t, x.asOf("2025-06-01T00:00:00Z", list...)["1"].Capture.ID, capture(l.batch[turn[1]], 0, 2))
			}
		}
		// A deletion of that instant still comes before every capture.
		q := snapshot("2025-06-01", nil)
		q.Window.Start, q.Deletions = day("2025-03-01"), []Removal{{"1", nil, day("2025-06-01")}}
		l.confirm("gone", l.load(q, upload("a.csv", "id,text\n")), comments("id", "text"))
		equal(t, l.asOf("2025-06-01T00:00:00Z", "gone", "A", "B")["1"].Deleted, false)
		// Only what came before is told to have the same content.
		twin := snapshot("2025-06-01", nil)
		twin.Window.Start = day("2025-04-01")
		x := l.load(twin, upload("b.csv", "id,text\n1,A\n"))
		equal(t, x.Same, []Twin{{"b.csv", l.batch["A"].ID}})
		l.read(func(r *Reader) error {
			list, err := r.twins(l.batch["A"].ID)
			equal(t, len(list), 0)
			return err
		})
	}
}
