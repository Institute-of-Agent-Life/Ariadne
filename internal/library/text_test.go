package library

import (
	"bytes"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func TestNumbers(t *testing.T) {
	t.Parallel()
	s, err := script()
	must(t, err)
	text := s.Literature.Quotes["survey"].Quote
	survey := (&lab{}).stat()
	with := func(change func(*Statistic)) Statistic {
		x := survey
		change(&x)
		return x
	}
	for name, c := range map[string]struct {
		x    Statistic
		want bool
	}{
		"as printed":       {survey, true},
		"another minus":    {with(func(x *Statistic) { x.Value = "-0.21"; x.Interval = &[2]string{"-0.37", "-0.05"} }), true},
		"lost sign":        {with(func(x *Statistic) { x.Value = "0.21" }), false},
		"sign outside":     {with(func(x *Statistic) { x.Value = "0.21"; x.ValueSpan[0]++ }), false},
		"cut digit":        {with(func(x *Statistic) { x.Value = "-0.2" }), false},
		"cut span":         {with(func(x *Statistic) { x.Value = "-0.2"; x.ValueSpan[1]-- }), false},
		"interval swapped": {with(func(x *Statistic) { x.Interval = &[2]string{"-0.05", "-0.37"} }), false},
		"interval sign":    {with(func(x *Statistic) { x.Interval = &[2]string{"0.37", "-0.05"} }), false},
		"interval end":     {with(func(x *Statistic) { x.Interval = &[2]string{"-0.37", "0.05"} }), false},
		"interval missing": {with(func(x *Statistic) { x.IntervalSpan = nil }), false},
		"interval unsaid":  {with(func(x *Statistic) { x.Interval = nil }), false},
		"percent":          {with(func(x *Statistic) { x.Unit = "percent" }), false},
		"outside":          {with(func(x *Statistic) { x.ValueSpan = Span{4, 99} }), false},
	} {
		if got := c.x.matches([]rune(text), 0); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	single := func(value, unit string, at Span) Statistic {
		return Statistic{Kind: "other", Value: value, Unit: unit, ValueSpan: at}
	}
	for _, token := range []string{"-1", "−1", "－1", "+1", "＋1", "1,234.56", "－2.5％", "+5%", ".05", "0%"} {
		line := []rune("0 1.96 " + token + ".")
		percent := strings.ContainsAny(token, "%％")
		at := Span{7, len(line) - 1}
		if !single(token, map[bool]string{true: "percent", false: "raw"}[percent], at).matches(line, 0) {
			t.Error("refused", token)
		}
		if single(token, map[bool]string{true: "raw", false: "percent"}[percent], at).matches(line, 0) {
			t.Error("took the wrong unit of", token)
		}
	}
	for _, c := range []struct{ line, value string }{
		{"x-1,234.56", "234.56"}, {"1.96", "96"}, {"－0.37", "0.37"}, {"1,234.56", "234.56"}, {"a0.5", "0.5"}, {"p–0.5", "0.5"}, {"1,23", "1,23"},
	} {
		n := len([]rune(c.line))
		at := Span{n - len(c.value), n}
		if single(c.value, "raw", at).matches([]rune(c.line), 0) {
			t.Error("took a part of a number", c)
		}
		// The quote may start in the middle of the number.
		if single(c.value, "raw", Span{0, len(c.value)}).matches([]rune(c.line), at[0]) {
			t.Error("took a number that the quote cut", c)
		}
	}
	if single("5", "raw", Span{0, 1}).matches([]rune("5%"), 0) {
		t.Error("took a percentage for a number")
	}
	if single("5%", "raw", Span{0, 1}).matches([]rune("5"), 0) {
		t.Error("took a number for a percentage")
	}
	// A comma that groups thousands does not separate two ends.
	if (Statistic{Value: "7", Unit: "raw", ValueSpan: Span{0, 1}, Interval: &[2]string{"1", "234"}, IntervalSpan: &Span{2, 9}}).matches([]rune("7 [1,234]"), 0) {
		t.Error("took one number for an interval")
	}
	for form, want := range map[string]bool{
		"[1, 2]": true, "(1, 2)": true, "1 至 2": true, "1至2": true, "1 to 2": true, "（1，2）": true, "[1,2]": true,
		"[1,234]": false, "1, 2": false, "[1; 2]": false, "[1, 2, 3]": false, "1 or 2": false,
	} {
		line := []rune("7 " + form)
		x := Statistic{Value: "7", Unit: "raw", ValueSpan: Span{0, 1}, Interval: &[2]string{"1", "2"}, IntervalSpan: &Span{2, len(line)}}
		if x.matches(line, 0) != want {
			t.Errorf("%s: want %v", form, want)
		}
	}
	if x := (Statistic{Value: "7", Unit: "raw", ValueSpan: Span{0, 1}, Interval: &[2]string{"1,234", "2,345.5"}, IntervalSpan: &Span{2, 18}}); !x.matches([]rune("7 [1,234, 2,345.5]"), 0) {
		t.Error("thousands in an interval")
	}
}

func TestHTML(t *testing.T) {
	t.Parallel()
	paragraphs, cells := parseHTML(`<!doctype html><style>p{}</style><!-- <p>no</p> --><h1>题 &amp; 目</h1><p>甲<br>乙  <b>丙</b></p>
<script>if (1 < 2) document.write("<p>no</p>")</script>1 < 2
<table><tr><th>期</th><th colspan=2>值</th></tr><tr><th rowspan="2">短</th><td>1</td><td></td></tr><tr><td>2</td><td><p>3</p></td></tr></table><p>末`)
	equal(t, paragraphs, []string{"题 & 目", "甲\n乙 丙", "1 < 2", "末"})
	equal(t, cells, []Cell{{1, 1, 1, "短", "值", "1"}, {1, 1, 2, "短", "值", ""}, {1, 2, 1, "短", "值", "2"}, {1, 2, 2, "短", "值", "3"}})
	// A page cannot ask for more places than there is room for.
	if _, cells = parseHTML("<table>" + strings.Repeat("<tr><td colspan=999 rowspan=999>x</td></tr>", 50) + "</table>"); len(cells) > 2<<20 {
		t.Fatal(len(cells))
	}
}

func TestImport(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	add := func(kind string, data []byte) error {
		sha, err := l.AddFile(study, me, data)
		must(t, err)
		_, err = l.AddSource(study, me, SourceRequest{l.head("", 0), Article{Title: "甲", Edition: "other", File: File{sha, kind}}})
		return err
	}
	is(t, add("text", []byte{0xff, 0xfe, 'a'}), ErrFile)
	is(t, add("pdf", []byte("not a PDF")), ErrFile)
	is(t, add("pdf", []byte("%PDF-1.4 broken")), ErrFile)
	is(t, add("doc", []byte("a")), refs.ErrInvalid)
	_, err := l.AddSource(study, me, SourceRequest{l.head("", 0), Article{Title: "甲", Edition: "other", File: File{fs.Hash([]byte("absent")), "text"}}})
	is(t, err, refs.ErrNotFound)
	_, err = l.AddSource(study, me, SourceRequest{l.head("", 0), Article{Title: "甲", Edition: "other", File: File{"../../../secret", "text"}}})
	is(t, err, refs.ErrInvalid)
	// A digest is no way into another study.
	other := refs.Study{ID: "other"}
	secret, err := l.AddFile(other, me, []byte("secret"))
	must(t, err)
	_, err = l.AddSource(other, me, SourceRequest{Head{RequestID: "r"}, Article{Title: "甲", Edition: "other", File: File{secret, "text"}}})
	must(t, err)
	_, err = l.Reading(study, File{"../../" + other.Dir() + "/text/" + secret, "text"})
	is(t, err, refs.ErrNotFound)

	// The same bytes read as another kind keep their own paragraphs.
	page := []byte("\ufeff<p>一</p>\r\n\r\n<p>二</p>")
	must(t, add("html", page))
	must(t, add("text", page))
	for kind, want := range map[string]int{"html": 2, "text": 3} {
		got, err := l.Reading(study, File{fs.Hash(page), kind})
		must(t, err)
		if n := len(got.Pages[0].Paragraphs); n != want {
			t.Errorf("%s has %d paragraphs", kind, n)
		}
	}
}

// The reader of PDF files gets text that nobody checked, so it may touch
// nothing but its input and its output.
func TestConfinement(t *testing.T) {
	t.Parallel()
	secret := t.TempDir() + "/secret"
	must(t, os.WriteFile(secret, []byte("x"), 0600))
	var asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.Write([]byte("x"))
	}))
	defer server.Close()
	const probe = `ObjC.import("Foundation");
function run([input, output, secret, url]) {
	const reads = (p) => !$.NSData.dataWithContentsOfFile(p).isNil();
	const writes = (p) => $.NSString.alloc.initWithUTF8String("x").writeToFileAtomicallyEncodingError(p, false, 4, null);
	let started = false;
	try {
		const t = $.NSTask.alloc.init;
		t.launchPath = "/usr/bin/true"; t.launch; t.waitUntilExit;
		started = t.terminationStatus === 0;
	} catch (e) {}
	const answers = !$.NSData.dataWithContentsOfURL($.NSURL.URLWithString(url)).isNil();
	return [reads(input), writes(output + "/a"), reads(secret), writes(secret), writes(output + "/../b"), started, answers].join();
}`
	must(t, confined(probe, []byte("%PDF-"), func(out string, dir *os.Root) error {
		if got := strings.TrimSpace(out); got != "true,true,false,false,false,false,false" {
			t.Error("input, output, other file, other write, folder, process, network:", got)
		}
		return nil
	}, secret, server.URL))
	if asked.Load() != 0 {
		t.Error("the reader reached the network")
	}
	if b, err := os.ReadFile(secret); err != nil || string(b) != "x" {
		t.Fatal(string(b), err)
	}
}

func TestPassages(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	s, _ := script()
	q := s.Literature.Quotes["coef"]
	base := Excerpt{Source: l.source["s2"], Loc: Loc{Page: 1, Paragraph: q.Paragraph}, Quote: q.Quote, Span: q.Span}
	for name, change := range map[string]func(*Excerpt){
		"one character":   func(x *Excerpt) { x.Quote = strings.Replace(x.Quote, "0.42", "0.43", 1) },
		"other paragraph": func(x *Excerpt) { x.Loc.Paragraph++ },
		"no paragraph":    func(x *Excerpt) { x.Loc.Paragraph = 99 },
		"no page":         func(x *Excerpt) { x.Loc.Page = 2 },
		"shifted":         func(x *Excerpt) { x.Span = Span{1, x.Span[1] + 1} },
	} {
		x := base
		change(&x)
		if p := l.quote(t, "wrong", x); p.Check != QuoteMismatch {
			t.Error(name, p.Check)
		}
		equal(t, l.admit(t, l.passage["wrong"], "", Parts{}), []string{QuoteMismatch})
	}
	if p := l.quote(t, "part", Excerpt{Source: base.Source, Loc: base.Loc, Quote: "0.42", Span: Span{18, 22}}); p.Context != (Context{"Delay coefficient ", "."}) {
		t.Errorf("%+v", p.Context)
	}
	_, err := l.AddPassage(study, me, PassageRequest{l.head("", 0), Excerpt{Source: base.Source, Loc: base.Loc, Quote: strings.Repeat("a", 301), Span: Span{0, 301}}})
	is(t, err, refs.ErrInvalid)

	// A claim that quotes what is not there never becomes evidence.
	x := base
	x.Quote = strings.Replace(x.Quote, "0.42", "0.43", 1)
	l.quote(t, "misquote", x)
	l.draft(t, "misquoted", 0, statement("descriptive", l.cite("support", "misquote")...))
	_, err = l.AdoptClaim(study, me, AdoptRequest{l.head("misquoted", 1), "理由"})
	refused(t, err, QuoteMismatch)
}

func TestTables(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	s, _ := script()
	cell := s.Literature.Cell
	at := func(change func(*Excerpt)) Excerpt {
		c := cell.CellAt
		x := Excerpt{Source: l.source["s5"], Loc: Loc{Page: 1, Table: &c}, Quote: cell.Text, Span: Span{0, 5}}
		change(&x)
		return x
	}
	if p := l.quote(t, "cell", at(func(*Excerpt) {})); p.Check != OK || *p.TableCheck != OK {
		t.Fatal(p.Check, *p.TableCheck)
	}
	// The other row has the same number.
	for name, x := range map[string]Excerpt{
		"row":    at(func(x *Excerpt) { x.Loc.Table.RowHeader = "長期" }),
		"column": at(func(x *Excerpt) { x.Loc.Table.ColHeader = "期間" }),
		"place":  at(func(x *Excerpt) { x.Loc.Table.Row = 2 }),
		"none":   at(func(x *Excerpt) { x.Loc.Table.Row = 9 }),
	} {
		if p := l.quote(t, "cell-"+name, x); p.Check != QuoteMismatch {
			t.Error(name, p.Check)
		}
	}

	// Plain text has no cells. The label must share the line of the number, and
	// the researcher has to look up the column.
	l.write(t, "plain", 0, []byte("          r\nshort  -0.21\nlong   -0.21\n"), "text", "other")
	line := Excerpt{Source: l.source["plain"], Loc: Loc{Page: 1, Paragraph: 2, Table: &CellAt{1, 1, 1, "short", "r"}},
		Quote: "-0.21", Span: Span{7, 12}, RowLabelSpan: &Span{0, 5}, ColumnConfirmed: true}
	if p := l.quote(t, "line", line); *p.TableCheck != ByResearcher {
		t.Fatal(*p.TableCheck)
	}
	number := func(passage string) Statistic {
		return Statistic{Kind: "corr", Value: "-0.21", Unit: "raw", Passage: l.passage[passage], ValueSpan: Span{0, 5}}
	}
	for name, change := range map[string]func(*Excerpt){
		"unconfirmed": func(x *Excerpt) { x.ColumnConfirmed = false },
		"no label":    func(x *Excerpt) { x.RowLabelSpan = nil },
		"wrong label": func(x *Excerpt) { x.Loc.Table = &CellAt{1, 1, 1, "long", "r"} },
	} {
		x := line
		change(&x)
		if p := l.quote(t, name[:2], x); p.Check != OK || *p.TableCheck != Unverifiable {
			t.Error(name, p.Check, *p.TableCheck)
		}
		l.draft(t, "c-"+name[:2], 0, statement("association", l.cite("support", name[:2])...), number(name[:2]))
		l.adopt(t, "c-"+name[:2])
		equal(t, l.admit(t, l.claim["c-"+name[:2]], "support", Parts{[]int{0}, []int{0}}), []string{"table_unverified"})
		equal(t, l.admit(t, l.claim["c-"+name[:2]], "support", Parts{[]int{0}, nil}), []string{})
	}
}

func TestP10_R04_06_page_image_Scan(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	file := l.file(t, l.source["s7"])
	text, err := l.Reading(study, file)
	must(t, err)
	if text.Pages[0].Text != "none" || len(text.Pages[0].Paragraphs) != 0 || text.Tool == "" || text.OSVersion == "" {
		t.Fatalf("%+v", text)
	}
	b, err := l.Image(study, file, 1)
	must(t, err)
	if c, err := png.DecodeConfig(bytes.NewReader(b)); err != nil || max(c.Width, c.Height) != 1600 {
		t.Fatal(c, err)
	}
	_, err = l.Image(study, file, 2)
	is(t, err, refs.ErrNotFound)
	_, err = l.Image(study, l.file(t, l.source["s2"]), 1)
	is(t, err, refs.ErrNotFound)

	// Only what the researcher typed from the picture can be quoted.
	scan := Excerpt{Source: l.source["s7"], Loc: Loc{Page: 1, Paragraph: 1}, Quote: "7", Span: Span{0, 1}}
	if p := l.quote(t, "guess", scan); p.Check != QuoteMismatch {
		t.Fatal("a quote without a reading", p.Check)
	}
	scan.Corrected = &Corrected{"1"}
	if p := l.quote(t, "other", scan); p.Check != QuoteMismatch {
		t.Fatal("a quote of another reading", p.Check)
	}
	scan.Corrected = &Corrected{"7"}
	if p := l.quote(t, "typed", scan); p.Check != OK {
		t.Fatal(p.Check)
	}
	// A page with a text needs no reading, which could only hide a misquote.
	_, err = l.AddPassage(study, me, PassageRequest{l.head("", 0), Excerpt{Source: l.source["s2"], Loc: Loc{Page: 1, Paragraph: 2}, Quote: "0.99", Span: Span{0, 4}, Corrected: &Corrected{"0.99"}}})
	is(t, err, refs.ErrInvalid)
}
