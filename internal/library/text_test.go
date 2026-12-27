package library

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// What is offered is what the check of a statistic takes.
func TestFigures(t *testing.T) {
	t.Parallel()
	for line, want := range map[string]string{
		"系数 −0.42，区间 [−0.60, −0.21]": "−0.42 −0.60 −0.21 | −0.60~−0.21",
		"区间 0.2 至 0.6":               "0.2 0.6 | 0.2~0.6",
		"from 0.2 to 0.6":            "0.2 0.6 | 0.2~0.6",
		"(0.2，0.6)":                  "0.2 0.6 | 0.2~0.6",
		"（.05, 1,234.5）":             ".05 1,234.5 | .05~1,234.5",
		"[1,234]":                    "1,234 |",
		"(0.2, 0.6]":                 "0.2 0.6 |",
		"β−0.21 与 b0.3 与 1,23":       "|",
		"p–0.5":                      "|",
		"占 12% 至 15%，共 40":           "12%* 15%* 40 | 12%~15%*",
		"12% 至 15":                   "12%* 15 |",
		"𝛽𝛽 0.5":                     "0.5 |",
	} {
		got := figures([]rune("前文"+line+"后文"), Span{2, 2 + len([]rune(line))})
		mark := map[bool]string{true: "*"}
		numbers, intervals := []string{}, []string{}
		for _, x := range got.Numbers {
			numbers = append(numbers, x.Value+mark[x.Percent])
			if printed := string([]rune(line)[x.Span[0]:x.Span[1]]); printed != x.Value {
				t.Errorf("%s: %s stands at %s", line, x.Value, printed)
			}
		}
		for _, x := range got.Intervals {
			intervals = append(intervals, x.Values[0]+"~"+x.Values[1]+mark[x.Percent])
			for _, n := range got.Numbers {
				unit := map[bool]string{true: "percent", false: "raw"}[x.Percent]
				if n.Percent == x.Percent && !(Statistic{Value: n.Value, Unit: unit, Interval: &x.Values, ValueSpan: n.Span, IntervalSpan: &x.Span}).matches([]rune("前文"+line+"后文"), 2) {
					t.Errorf("%s: %+v with %+v is offered and refused", line, n, x)
				}
			}
		}
		if text := strings.TrimSpace(strings.Join(numbers, " ") + " | " + strings.Join(intervals, " ")); text != want {
			t.Errorf("%s: %s, not %s", line, text, want)
		}
	}
	// What stands before the quote decides whether it cut a number.
	if got := figures([]rune("10.42 和 0.7"), Span{1, 11}); len(got.Numbers) != 1 || got.Numbers[0].Value != "0.7" {
		t.Errorf("%+v", got)
	}
}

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
	paragraphs, cells, err := parseHTML(`<!doctype html><style>p{}</style><!-- <p>no</p> --><h1>题 &amp; 目</h1><p>甲<br>乙  <b>丙</b></p>
<script>if (1 < 2) document.write("<p>no</p>")</script>1 < 2
<table><tr><th>期</th><th colspan=2>值</th></tr><tr><th rowspan="2">短</th><td>1</td><td></td></tr><tr><td>2</td><td><p>3</p></td></tr></table><p>末`, new(standard))
	must(t, err)
	equal(t, paragraphs, []string{"题 & 目", "甲\n乙 丙", "1 < 2", "末"})
	equal(t, cells, []Cell{{1, 1, 1, Span{1, 1}, "短", "值", "1", false}, {1, 1, 2, Span{1, 2}, "短", "值", "", false}, {1, 2, 1, Span{2, 1}, "短", "值", "2", false}, {1, 2, 2, Span{2, 2}, "短", "值", "3", false}})
	// A cell that spans several places starts at one of them.
	_, cells, err = parseHTML("<table><tr><td>x<td>a<td>b<tr><td>r<td colspan=2 rowspan=2>5<tr><td>s</table>", new(standard))
	must(t, err)
	equal(t, cells, []Cell{{1, 1, 1, Span{1, 1}, "r", "a", "5", false}, {1, 1, 2, Span{1, 1}, "r", "b", "5", false}, {1, 2, 1, Span{1, 1}, "s", "a", "5", false}, {1, 2, 2, Span{1, 1}, "s", "b", "5", false}})
	// A tag that never ends is text, like the rest of the page after it.
	paragraphs, _, err = parseHTML(`<p>1 <b and "2 > 1`, new(standard))
	must(t, err)
	equal(t, paragraphs, []string{`1 <b and "2 > 1`})
	paragraphs, _, err = parseHTML("<script>İİİ</p></SCRIPT ><p>甲<style>", new(standard))
	must(t, err)
	equal(t, paragraphs, []string{"甲"})
	// A page made to be slow is read in one pass too. Any other way would take
	// hours, and a busy machine takes a while for one.
	for name, src := range map[string]string{
		"open tags":   strings.Repeat(`<a "`, 1<<20),
		"scripts":     strings.Repeat("<script></script>", 1<<18),
		"end tags":    "<script>" + strings.Repeat("</", 1<<20),
		"wide, long":  "<table><tr>" + strings.Repeat("<td>", 1<<18) + strings.Repeat("<tr><td>", 1<<18) + "</table>",
		"comparisons": strings.Repeat("< ", 1<<20),
	} {
		start := time.Now()
		if _, _, err := parseHTML(src, new(standard)); err != nil || time.Since(start) > 3*time.Minute {
			t.Error(name, err, time.Since(start))
		}
	}
}

// Where a cell stands follows from its own spans, as a browser reads them. A table
// that does not say clearly what they are is marked.
func TestSpans(t *testing.T) {
	t.Parallel()
	read := func(body string) (cells string, unsure bool) {
		_, list, err := parseHTML("<table><tr><td>项目<td>A<td>B<td>C"+body+"</table>", new(standard))
		must(t, err)
		b, err := json.Marshal(list)
		must(t, err)
		out := []string{}
		for _, c := range list {
			out = append(out, c.RowHeader+c.ColHeader+"="+c.Text)
		}
		if n := strings.Count(string(b), `"unsure":true`); n != 0 && n != len(list) {
			t.Errorf("%s: only a part of the table is unsure: %s", body, b)
		}
		return strings.Join(out, " "), strings.Contains(string(b), `"unsure":true`)
	}
	for body, want := range map[string]string{
		`<tr><td>r<td colspan="2">5<td>7`:                         "rA=5 rB=5 rC=7",
		`<tr><td>r<td COLSPAN = '2'title=x>5<td>7`:                "rA=5 rB=5 rC=7",
		`<tr><td>r<td colspan=" 2 ">5<td>7`:                       "rA=5 rB=5 rC=7",
		`<tr><td>r<td colspan="&#50;">5<td>7`:                     "rA=5 rB=5 rC=7",
		`<tr><td>r<td colspan=&#x32;>5<td>7`:                      "rA=5 rB=5 rC=7",
		`<tr><td>r<td colspan=2 colspan=1>5<td>7`:                 "rA=5 rB=5 rC=7",
		`<tr><td>r<td title="colspan" x/colspan=2>5<td>7`:         "rA=5 rB=5 rC=7",
		`<tr><td>r<td title=5" colspan=2>5<td title=6">7`:         "rA=5 rB=5 rC=7",
		`<tr><td>r<td title="a>b" colspan=2>5<td>7`:               "rA=5 rB=5 rC=7",
		`<tr><td>r<td data-colspan="2">5<td>7`:                    "rA=5 rB=7",
		`<tr><td>r<td title="colspan=2">5<td>7`:                   "rA=5 rB=7",
		`<tr><td>r<td title='x colspan=2 rowspan=2'>5<td>7`:       "rA=5 rB=7",
		`<tr><td>r<td title=colspan=2>5<td>7`:                     "rA=5 rB=7",
		`<tr><td>r<td colspan=1 colspan=2>5<td>7`:                 "rA=5 rB=7",
		`<tr><td>r<td colspans=2 xcolspan=2>5<td>7`:               "rA=5 rB=7",
		`<tr><td>r<td colspan=2><table><tr><td>x</table>5<td>7`:   "rA=5 rB=5 rC=7",
		`<tr><td>r<td><table><tr><td colspan=2>x</table>5<td>7`:   "rA=5 rB=7",
		`<tr><td>r<td-note colspan=2>5<td>7`:                      "r5A=7",
		`<tr><td>r<td rowspan="&#50;">5<td>7<tr><td>s<td>8`:       "rA=5 rB=7 sA=5 sB=8",
		`<tr><td>r<td data-rowspan="2">5<td>7<tr><td>s<td>8`:      "rA=5 rB=7 sA=8",
		`<tbody><tr><td>r<td rowspan=2>5<tr><td>s</tbody><tbody>`: "rA=5 sA=5",
	} {
		if got, unsure := read(body); got != want || unsure {
			t.Errorf("%s gives %s, want %s; unsure: %v", body, got, want, unsure)
		}
	}
	for _, body := range []string{
		`<tr><td>r<td colspan>5<td>7`, `<tr><td>r<td colspan="">5<td>7`, `<tr><td>r<td colspan=two>5<td>7`, `<tr><td>r<td colspan="-1">5<td>7`,
		`<tr><td>r<td colspan=0>5<td>7`, `<tr><td>r<td rowspan=0>5<td>7`, `<tr><td>r<td colspan=1.5>5<td>7`, `<tr><td>r<td colspan="2 2">5<td>7`,
		`<tr><td>r<td colspan="&two;">5<td>7`, `<tr><td>r<td colspan=two colspan=2>5<td>7`,
		`<tr><td>r<td x"y" colspan=2>5<td>7`,                           // a quote where no browser expects one
		`<tr><td>r<td>1<td rowspan=2>5<tr><td>s<td colspan=2>7`,        // two cells at one place
		`<tbody><tr><td rowspan=2>r<td>5</tbody><tbody><tr><td>s<td>7`, // a cell that would leave its group
	} {
		if got, unsure := read(body); !unsure {
			t.Errorf("%s is taken for %s", body, got)
		}
	}
	// The next table has nothing to do with it, whatever groups it has.
	_, cells, err := parseHTML("<table><tr><td><td>A<tr><td>r<td colspan=x>5</table><table><thead><tr><td><td>A</thead><tbody><tr><td>r<td>5</tbody></table>", new(standard))
	must(t, err)
	if b, _ := json.Marshal(cells); strings.Count(string(b), `"unsure":true`) != 1 || len(cells) != 2 {
		t.Errorf("%s", b)
	}
}

// pdf makes a file with one line of text on each page.
func pdf(pages int) []byte {
	var b bytes.Buffer
	at := []int{}
	object := func(format string, x ...any) {
		at = append(at, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n"+format+"\nendobj\n", append([]any{len(at)}, x...)...)
	}
	b.WriteString("%PDF-1.4\n")
	kids := ""
	for i := range pages {
		kids += fmt.Sprintf("%d 0 R ", 4+2*i)
	}
	object("<</Type/Catalog/Pages 2 0 R>>")
	object("<</Type/Pages/Count %d/Kids[%s]>>", pages, kids)
	object("<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>")
	for i := range pages {
		line := fmt.Sprintf("BT /F 24 Tf 20 100 Td (Synthetic %d) Tj ET", i+1)
		object("<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Resources<</Font<</F 3 0 R>>>>/Contents %d 0 R>>", 5+2*i)
		object("<</Length %d>>stream\n%s\nendstream", len(line), line)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(at)+1)
	for _, n := range at {
		fmt.Fprintf(&b, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&b, "trailer<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(at)+1, start)
	return b.Bytes()
}

// A file that costs too much is refused whole. Nothing of it can be quoted, and
// the next file is read as if it had never come.
func TestLimits(t *testing.T) {
	t.Parallel()
	page := func(rows string) []byte { return []byte("<table>" + rows + "</table>") }
	three := pdf(3)
	for name, c := range map[string]struct {
		kind  string
		data  []byte
		lower func(*limits)
	}{
		"breaks":        {"html", []byte("<p>甲" + strings.Repeat("<br>", 99) + "乙"), func(m *limits) { m.parts = 99 }},
		"empty tables":  {"html", bytes.Repeat(page(""), 99), func(m *limits) { m.parts = 98 }},
		"text file":     {"text", []byte("甲乙丙"), func(m *limits) { m.file = 8 }},
		"html file":     {"html", []byte("<p>甲</p>"), func(m *limits) { m.file = 8 }},
		"pdf file":      {"pdf", three, func(m *limits) { m.file = 8 }},
		"text":          {"text", []byte("甲乙丁"), func(m *limits) { m.text = 8 }},
		"lines":         {"text", []byte("甲\n乙\n丙"), func(m *limits) { m.parts = 1 }},
		"html text":     {"html", []byte("<p>甲乙</p><p>丙"), func(m *limits) { m.text = 8 }},
		"paragraphs":    {"html", []byte("<p>甲<p>乙<p>丙"), func(m *limits) { m.parts = 2 }},
		"nested tables": {"html", page("<tr><td>" + string(page("<tr><td>"+string(page(""))))), func(m *limits) { m.tables = 2 }},
		"cells":         {"html", page("<tr><td>1<td>2<tr><td>3<td>4"), func(m *limits) { m.parts = 3 }},
		"spans":         {"html", page("<tr><td colspan=9 rowspan=9>1"), func(m *limits) { m.parts = 80 }},
		"wide cell":     {"html", page("<tr><td>x<tr><td>r<td colspan=9 rowspan=9>" + strings.Repeat("a", 99)), func(m *limits) { m.text = 8000 }},
		"headers":       {"html", page("<tr><td><td>" + strings.Repeat("a", 99) + strings.Repeat("<tr><td><td>1", 99)), func(m *limits) { m.text = 9000 }},
		"pages":         {"pdf", three, func(m *limits) { m.pages = 2 }},
		"pdf text":      {"pdf", three, func(m *limits) { m.text = 30 }},
		"pictures":      {"pdf", three, func(m *limits) { m.images = 5000 }},
		"output":        {"pdf", three, func(m *limits) { m.text = -16 << 20 }},
		"time":          {"pdf", three, func(m *limits) { m.time = 50 * time.Millisecond }},
		"no time":       {"pdf", three, func(m *limits) { m.time = 0 }}, // over before the reader begins
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			add := func() (refs.Object, error) {
				sha, err := l.AddFile(study, me, c.data)
				if err != nil {
					return refs.Object{}, err
				}
				return l.AddSource(study, me, SourceRequest{l.head("", 0), Article{Title: "甲", Edition: "other", File: File{sha, c.kind}}})
			}
			m := standard
			c.lower(&m)
			l.limits = &m
			_, err := add()
			l.limits = nil
			is(t, err, ErrTooLarge)
			file := File{fs.Hash(c.data), c.kind}
			_, err = l.Reading(study, file)
			is(t, err, refs.ErrNotFound)
			if left, err := filepath.Glob(l.dir + "/library/" + study.Dir() + "/text/*"); err != nil || len(left) != 0 {
				t.Error("left behind:", left, err)
			}
			// The same file is fine under the usual limits.
			o, err := add()
			must(t, err)
			got, err := l.Reading(study, decode[Source](t, o).File)
			must(t, err)
			if c.kind != "pdf" {
				return
			}
			for i, p := range got.Pages {
				if image, err := l.Image(study, file, i+1); err != nil || p.Text != "layer" || !strings.Contains(p.Paragraphs[0].Text, fmt.Sprint("Synthetic ", i+1)) || !bytes.HasPrefix(image, []byte("\x89PNG")) {
					t.Error(i, p, err)
				}
			}
			if len(got.Pages) != 3 {
				t.Error("pages:", len(got.Pages))
			}
		})
	}
}

// Every line costs a part, the last one too, whatever ends a line.
func TestExactLimits(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		kind  string
		data  []byte
		parts int
	}{
		{"text", []byte("A"), 1}, {"text", []byte("A\nB"), 2}, {"text", []byte("A\nB\n"), 2}, {"text", []byte("A\r\n\r\nB\r\n"), 3},
		{"text", []byte("A\vB\fC\u0085D\u2028E\u2029F"), 6}, {"html", []byte("<p>A<br>B<p>C"), 3}, {"pdf", pdf(3), 3},
	} {
		t.Run(fmt.Sprintf("%s %d %d", c.kind, c.parts, len(c.data)), func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			sha, err := l.AddFile(study, me, c.data)
			must(t, err)
			file := File{sha, c.kind}
			add := func(parts int) error {
				m := standard
				m.parts = parts
				l.limits = &m
				_, err := l.AddSource(study, me, SourceRequest{l.head("s", 0), Article{Title: "甲", Edition: "other", File: file}})
				return err
			}
			is(t, add(c.parts-1), ErrTooLarge)
			_, err = l.Reading(study, file)
			is(t, err, refs.ErrNotFound)
			must(t, l.Read(study, func(r *Reader) error {
				if ids, err := r.IDs("source"); err != nil || len(ids) != 0 {
					t.Error("a refused file made a source", ids, err)
				}
				return nil
			}))
			must(t, add(c.parts))
			got, err := l.Reading(study, file)
			must(t, err)
			n := 0
			for _, p := range got.Pages {
				for _, x := range p.Paragraphs {
					n += len(x.Lines)
				}
			}
			if n != c.parts {
				t.Errorf("%d lines cost %d parts", n, c.parts)
			}
		})
	}
}

// What a cell takes in the result is counted before it takes it. This runs
// alone, because it measures the memory of the process.
func TestWideCell(t *testing.T) {
	m := standard
	m.text = 1 << 20
	src := "<table><tr><td>x<tr><td>r<td colspan=99 rowspan=99>" + strings.Repeat("a", 1<<16) + "</table>"
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, _, err := parseHTML(src, &m)
	runtime.ReadMemStats(&after)
	is(t, err, ErrTooLarge)
	if used := after.TotalAlloc - before.TotalAlloc; used > 4<<20 {
		t.Errorf("refused after %d bytes", used)
	}
}

// Nothing grows with a page past what the page may cost. This runs alone too.
func TestCosts(t *testing.T) {
	const many = 1 << 18
	page := func(cell string) string { return "<table><tr><td>x<td>a<tr><td>r" + cell + "</table>" }
	for _, c := range []struct {
		name, src string
		lower     func(*limits)
		want      error
	}{
		{"breaks", "<p>A" + strings.Repeat("<br>", many) + "B", func(m *limits) { m.parts = many }, ErrTooLarge},
		{"breaks at the end", "<p>A" + strings.Repeat("<br>", many), func(m *limits) { m.parts = 1 }, nil},
		{"breaks in a cell", page("<td>A" + strings.Repeat("<br>", many) + "B"), func(m *limits) { m.text = many }, ErrTooLarge},
		{"tables", strings.Repeat("<table></table>", many), func(m *limits) { m.parts = 100 }, ErrTooLarge},
		{"attributes", page("<td " + strings.Repeat("colspan=9 ", many) + ">1"), func(m *limits) { m.parts = 12 }, ErrTooLarge},
		{"other attributes", page("<td " + strings.Repeat("rowspan=1 ", many) + ">1"), func(m *limits) { m.parts = 5 }, nil},
		{"one part less", page("<td>1"), func(m *limits) { m.parts = 4 }, ErrTooLarge},
		{"lines of a cell", page("<td>1<br>2<br>3"), func(m *limits) { m.parts = 5 }, nil},
		{"breaks before", "<p><br><br>A", func(m *limits) { m.parts = 1 }, nil},
		{"lines", "<p>A<br><br>B<p>C", func(m *limits) { m.parts = 4 }, nil},
		{"one line less", "<p>A<br><br>B<p>C", func(m *limits) { m.parts = 3 }, ErrTooLarge},
		{"text", "<p>A<br><br>B<p>C D", func(m *limits) { m.text = 7 }, nil},
		{"one letter less", "<p>A<br><br>B<p>C D", func(m *limits) { m.text = 6 }, ErrTooLarge},
	} {
		m := standard
		c.lower(&m)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, _, err := parseHTML(c.src, &m)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if used := after.TotalAlloc - before.TotalAlloc; used > 1<<18 {
			t.Errorf("%s: %d bytes for %d of the page", c.name, used, len(c.src))
		}
	}
}

// A span is never taken for a shorter one, which would move the cells after it.
func TestLongSpan(t *testing.T) {
	for span, want := range map[string]error{"999": nil, "1000": ErrTooLarge, "1200": ErrTooLarge, "3037000500": ErrTooLarge, "99999999999999999999": ErrTooLarge} {
		for _, name := range []string{"colspan", "rowspan"} {
			_, _, err := parseHTML("<table><tr><td>x<tr><td "+name+"="+span+">1</table>", new(standard))
			is(t, err, want)
		}
	}
}

// The reader is ended as soon as it prints too much, not when it is done.
func TestEndless(t *testing.T) {
	t.Parallel()
	const endless = `ObjC.import("Foundation");
function run() {
	const line = $("0 ".repeat(1 << 15)).dataUsingEncoding(4);
	for (;;) $.NSFileHandle.fileHandleWithStandardOutput.writeData(line);
}`
	start := time.Now()
	is(t, confined(endless, nil, time.Hour, func(out io.Reader) error {
		if _, err := io.CopyN(io.Discard, out, 1<<20); err != nil {
			return err
		}
		return ErrTooLarge
	}), ErrTooLarge)
	if d := time.Since(start); d > time.Minute {
		t.Fatal(d)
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
	// The places of a source keep their numbers, so its file keeps its kind.
	twice := l.write(t, "twice", 0, []byte("<p>甲"), "html", "other")
	for _, c := range []struct {
		kind string
		want error
	}{{"text", refs.ErrInvalid}, {"html", nil}} {
		_, err := l.AddSource(study, me, SourceRequest{l.head("twice", 1), Article{Title: "甲", Edition: "other", File: File{l.file(t, twice).SHA256, c.kind}}})
		is(t, err, c.want)
	}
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

// The reader of PDF files gets text that nobody checked, so it may read its
// input and touch nothing else.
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
function run([input, secret, url]) {
	const reads = (p) => !$.NSData.dataWithContentsOfFile(p).isNil();
	const writes = (p) => $.NSString.alloc.initWithUTF8String("x").writeToFileAtomicallyEncodingError(p, false, 4, null);
	let started = false;
	try {
		const t = $.NSTask.alloc.init;
		t.launchPath = "/usr/bin/true"; t.launch; t.waitUntilExit;
		started = t.terminationStatus === 0;
	} catch (e) {}
	const answers = !$.NSData.dataWithContentsOfURL($.NSURL.URLWithString(url)).isNil();
	return [reads(input), writes(input), writes(input + "2"), reads(secret), writes(secret), started, answers].join();
}`
	must(t, confined(probe, []byte("%PDF-"), time.Minute, func(out io.Reader) error {
		b, err := io.ReadAll(out)
		if got := strings.TrimSpace(string(b)); got != "true,false,false,false,false,false,false" {
			t.Error("input, its change, its folder, other file, other write, process, network:", got)
		}
		return err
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
		"part":   at(func(x *Excerpt) { x.Quote, x.Span = string([]rune(cell.Text)[:4]), Span{0, 4} }),
	} {
		if p := l.quote(t, "cell-"+name, x); p.Check != QuoteMismatch {
			t.Error(name, p.Check)
		}
	}

	// Only a real span puts a number under two headers. Without a readable one the
	// words still stand, and no number does.
	for name, c := range map[string]struct {
		open   string
		checks [3]string // of 5 under A, 5 under B and 7 under B
	}{
		"span":  {`<td colspan="2">`, [3]string{OK, OK, QuoteMismatch}},
		"code":  {`<td colspan="&#50;">`, [3]string{OK, OK, QuoteMismatch}},
		"data":  {`<td data-colspan="2">`, [3]string{OK, QuoteMismatch, OK}},
		"title": {`<td title="colspan=2">`, [3]string{OK, QuoteMismatch, OK}},
		"twice": {`<td colspan=1 colspan=2>`, [3]string{OK, QuoteMismatch, OK}},
		"words": {`<td colspan=two>`, [3]string{Unverifiable, QuoteMismatch, Unverifiable}},
	} {
		page := l.write(t, name, 0, []byte("<table><tr><td>项目<td>A<td>B<td>C<tr><td>r"+c.open+"5<td>7</table>"), "html", "other")
		for i, want := range c.checks {
			text, col := []string{"5", "5", "7"}[i], []int{1, 2, 2}[i]
			id := fmt.Sprint(name, "-", i)
			p := l.quote(t, id, Excerpt{Source: page, Loc: Loc{Page: 1, Table: &CellAt{1, 1, col, "r", "ABC"[col-1 : col]}}, Quote: text, Span: Span{0, 1}})
			if got := map[bool]string{true: *p.TableCheck, false: p.Check}[p.Check == OK]; got != want {
				t.Errorf("%s: %s under %d is %s, want %s", name, text, col, got, want)
				continue
			}
			l.draft(t, id, 0, statement("association", l.cite("support", id)...), Statistic{Kind: "coef", Value: text, Unit: "raw", Passage: l.passage[id], ValueSpan: Span{0, 1}})
			if want == QuoteMismatch {
				_, err := l.AdoptClaim(study, me, AdoptRequest{l.head(id, 1), "理由"})
				if no := (*Refused)(nil); !errors.As(err, &no) || !slices.Contains(no.Reasons, QuoteMismatch) {
					t.Error(id, err)
				}
				continue
			}
			l.adopt(t, id)
			equal(t, l.admit(t, l.claim[id], "support", Parts{[]int{0}, []int{0}}), map[string][]string{OK: {}, Unverifiable: {"table_unverified"}}[want])
			equal(t, l.admit(t, l.claim[id], "support", Parts{[]int{0}, nil}), []string{})
		}
	}

	// There the headers are what somebody read, and nothing speaks against them.
	x := Excerpt{Source: l.source["words"], Loc: Loc{Page: 1, Table: &CellAt{1, 1, 2, "r", "C"}}, Quote: "7", Span: Span{0, 1}}
	if p := l.quote(t, "read", x); p.Check != OK || *p.TableCheck != Unverifiable {
		t.Error(p.Check, *p.TableCheck)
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

// Whatever happened to the stored text or picture of a page, it is damage. It is
// neither a page without words nor one that was never there.
func TestDamagedPage(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	file := l.file(t, l.source["s7"])
	whole, err := l.Reading(study, file)
	must(t, err)
	folder := l.dir + "/library/" + study.Dir() + "/"
	picture := folder + "text/" + whole.Pages[0].Image + ".png"
	for _, bad := range []string{"", "not a picture"} {
		must(t, os.WriteFile(picture, []byte(bad), 0600))
		_, err = l.Image(study, file, 1)
		is(t, err, refs.ErrDamaged)
	}
	must(t, os.Remove(picture))
	_, err = l.Image(study, file, 1)
	is(t, err, refs.ErrDamaged)
	for _, bad := range []string{"", "{", "null", "{}"} {
		must(t, os.WriteFile(folder+textName(file), []byte(bad), 0600))
		_, err = l.Reading(study, file)
		is(t, err, refs.ErrDamaged)
	}
}

// A page that lacks a part would pass for one that has nothing there.
func TestIncompletePage(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	for _, c := range []struct {
		source string
		spoil  map[string]func(text, page map[string]any)
	}{
		{"s7", map[string]func(text, page map[string]any){
			"no pages": func(text, _ map[string]any) { delete(text, "pages") }, "an empty list": func(text, _ map[string]any) { text["pages"] = []any{} },
			"null": func(text, _ map[string]any) { text["pages"] = nil }, "no number": func(_, page map[string]any) { delete(page, "page") },
			"another number": func(_, page map[string]any) { page["page"] = 2 }, "no layer": func(_, page map[string]any) { delete(page, "text") },
			"no paragraphs": func(_, page map[string]any) { delete(page, "paragraphs") }, "no digest of its picture": func(_, page map[string]any) { delete(page, "image") },
			"another layer": func(_, page map[string]any) { page["text"] = "layer" },
		}},
		{"s2", map[string]func(text, page map[string]any){
			"a page more": func(text, page map[string]any) { text["pages"] = []any{page, page} }, "no paragraphs": func(_, page map[string]any) { page["paragraphs"] = []any{} },
			"a picture": func(_, page map[string]any) { page["image"] = strings.Repeat("0", 64) }, "no layer": func(_, page map[string]any) { page["text"] = "none" },
			"no lines":  func(_, page map[string]any) { delete(page["paragraphs"].([]any)[0].(map[string]any), "lines") },
			"no digest": func(_, page map[string]any) { delete(page["paragraphs"].([]any)[0].(map[string]any), "sha256") },
		}},
		{"s5", map[string]func(text, page map[string]any){
			"no cells": func(text, _ map[string]any) { delete(text, "cells") }, "no row": func(text, _ map[string]any) { delete(text["cells"].([]any)[0].(map[string]any), "row") },
			"no words in a cell": func(text, _ map[string]any) { delete(text["cells"].([]any)[0].(map[string]any), "text") },
		}},
	} {
		file := l.file(t, l.source[c.source])
		name := l.dir + "/library/" + study.Dir() + "/" + textName(file)
		good, err := os.ReadFile(name)
		must(t, err)
		_, err = l.Reading(study, file)
		must(t, err)
		for what, spoil := range c.spoil {
			var text map[string]any
			must(t, json.Unmarshal(good, &text))
			spoil(text, text["pages"].([]any)[0].(map[string]any))
			data, err := json.Marshal(text)
			must(t, err)
			must(t, os.WriteFile(name, data, 0o600))
			if _, err = l.Reading(study, file); err != refs.ErrDamaged {
				t.Errorf("%s with %s is read: %v", c.source, what, err)
			}
			if _, err = l.Image(study, file, 1); err != refs.ErrDamaged {
				t.Errorf("%s with %s has a picture: %v", c.source, what, err)
			}
		}
		// No source is stored without its text, so one that is not there is lost.
		must(t, os.Remove(name))
		_, err = l.Image(study, file, 1)
		is(t, err, refs.ErrDamaged)
		must(t, l.Read(study, func(r *Reader) error {
			_, err := r.Compare(Excerpt{Source: l.source[c.source], Loc: Loc{Page: 1, Paragraph: 1}, Quote: "S", Span: Span{0, 1}})
			is(t, err, refs.ErrDamaged)
			return nil
		}))
		must(t, os.WriteFile(name, good, 0o600))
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
