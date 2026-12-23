package inventory

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReadNumber(t *testing.T) {
	t.Parallel()
	const none = "\x00"
	for _, c := range []struct {
		cell                string
		estimate, se, count string // none means unclear
	}{
		{"0.683", "0.683", "0.683", none},
		{" .683 ", "0.683", "0.683", none},
		{"0.683***", "0.683", "0.683", none},
		{"0.683 ∗∗", "0.683", "0.683", none},
		{"0.05+", "0.05", "0.05", none},
		{"-0.683", "-0.683", none, none},
		{"−0.683†", "-0.683", none, none},
		{"–0.683", "-0.683", none, none},
		{"－ .5", "-0.5", none, none},
		{"+0.5", "0.5", none, none},
		{"(0.123)", none, "0.123", none},
		{"（0.123）**", none, "0.123", none},
		{"[0.123***]", none, "0.123", none},
		{"(0.123", none, none, none},
		{"(-0.123)", none, none, none},
		{"1,234", none, none, "1234"},
		{"1,234.50", "1234.50", "1234.50", none},
		{"1,234,567", none, none, "1234567"},
		{"1\u2009234", none, none, "1234"},
		{"1\u00a0234.5", "1234.5", "1234.5", none},
		{"0,683", none, none, none},
		{"1.234,5", none, none, none},
		{"12,34", none, none, none},
		{"1,234\u2009567", none, none, none},
		{"1 234", none, none, none},
		{"64", "64", "64", "64"},
		{"007", none, none, none},
		{"64.0", "64.0", "64.0", none},
		{"(64)", none, "64", none},
		{"64*", "64", "64", none},
		{"0.", none, none, none},
		{"6.8e-1", none, none, none},
		{"12%", none, none, none},
		{"0.68a", none, none, none},
		{"<0.01", none, none, none},
		{"0.5 (0.1)", none, none, none},
		{"0·5", none, none, none},
		{"٣", none, none, none},
		{"***", none, none, none},
		{"-0.000", "-0.000", none, none},
		{"-", "", "", ""}, {"", "", "", ""}, {"—", "", "", ""}, {".", "", "", ""}, {"NA", "", "", ""},
	} {
		for as, want := range map[field]string{fieldEstimate: c.estimate, fieldSE: c.se, fieldN: c.count} {
			x, how := readNumber(c.cell, as)
			switch {
			case want == none && how != unclear, want == "" && how != blank, want != none && want != "" && (how != clear || x.text != want):
				t.Errorf("%q as %s: got %q %v, want %q", c.cell, as, x.text, how, want)
			}
		}
	}
	if x, _ := readNumber("(0.5*)**", fieldSE); x.stars != "***" || x.decimals != 1 {
		t.Fatal(x)
	}
}

func TestRound(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		value    string
		decimals int
		want     string
		tie      bool
	}{
		{"0.6827335601864", 3, "0.683", false}, {"0.6827335601864", 12, "0.682733560186", false},
		{"0.125", 2, "0.13", true}, {"0.135", 2, "0.14", true}, {"-0.125", 2, "-0.13", true}, {"0.1249999999999", 2, "0.12", false}, {"0.12500000001", 2, "0.13", false},
		{"2.5", 0, "3", true}, {"3.5", 0, "4", true}, {"-2.5", 0, "-3", true}, {"0.5", 0, "1", true},
		{"9.995", 2, "10.00", true}, {"0.0004", 3, "0.000", false}, {"-0.0004", 3, "-0.000", false}, {"64", 0, "64", false}, {"64", 2, "64.00", false},
		{"1.5e-05", 5, "0.00002", true}, {"1E3", 1, "1000.0", false}, {"0", 2, "0.00", false},
	} {
		if got, tie, ok := round(c.value, c.decimals); !ok || got != c.want || tie != c.tie {
			t.Errorf("%s to %d: got %s %v %v", c.value, c.decimals, got, tie, ok)
		}
	}
	for _, bad := range []string{"", "x", "1e999", "1e-999", "NaN", "0x1", "1_000", "1e999999999", "--1", strings.Repeat("9", 500)} {
		if got, _, ok := round(bad, 2); ok {
			t.Errorf("%q gave %s", bad, got)
		}
	}
}

// show prints a table with the unclear cells in angle brackets.
func show(t *Table) []string {
	var out []string
	for row := 1; row <= t.Rows; row++ {
		var line []string
		for col := 1; col <= t.Cols; col++ {
			switch c := t.at(Spot{row, col}); {
			case c == nil:
				line = append(line, "·")
			case c.At != Spot{row, col}:
				line = append(line, "~")
			case c.Unclear:
				line = append(line, "<"+c.Text+">")
			default:
				line = append(line, c.Text)
			}
		}
		out = append(out, strings.Join(line, "|"))
	}
	return out
}

func TestParse(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		file, text string
		want       []string
	}{
		"quotes":                    {"a.csv", "\ufeffa,\"b,\"\"c\"\"\"\r\n x , \"1,234\" ,\n\"two\nlines\",2", []string{`a|b,"c"|·`, "<x>|<\"1,234\">|<>", "two\nlines|2|·"}},
		"wrong quotes":              {"a.csv", "a,b\n5\" pipe,1\n\"x\"y,2\nz,3\n", []string{"a|b", `<5" pipe>|1`, `<"x"y>|2`, "z|3"}},
		"never closed":              {"a.csv", "a,b\n1,\"2\n3,4\n", []string{"a|b", "1|<\"2\n3,4>"}},
		"a comma more":              {"a.csv", "a,b\nx,1,234\ny,2\nz,3\n", []string{"a|b|·", "<x>|<1>|<234>", "y|2|·", "z|3|·"}},
		"a title":                   {"a.csv", "Table 1\na,b\nx,1\n", []string{"Table 1|·", "a|b", "x|1"}},
		"tabs":                      {"a.tsv", "a\tb\nx, y\t1", []string{"a|b", "x, y|1"}},
		"tex":                       {"a.tex", "\\begin{tabular}{lcc}\n\\toprule\n & (1) & (2)\\\\ \\midrule\nA \\& B & $-$0.5$^{***}$ & 1{,}234\\\\[2pt]\n & (0.1) & % 9 &\n 7 \\\\\\cmidrule(lr){2-3}\n\\bottomrule\\end{tabular}", []string{"|(1)|(2)", "A & B|-0.5***|1,234", "|(0.1)|7"}},
		"tex spans":                 {"a.tex", `\begin{tabular*}{\textwidth}[t]{@{\extracolsep{\fill}}l*{2}{c}@{}} \hline & \multicolumn{2}{c}{\textbf{y}} \\ \cline{2-3} \multirow{2}{*}{x} & \num{0.5} & 2 \\ & 3 & 4 \end{tabular*}`, []string{"|y|~", "x|0.5|2", "|3|4"}},
		"tex macros":                {"a.tex", `\begin{tabular}{lcc} x & \mystery{0.5} & 0.5\\ y & \input{z} & 1 \\ \end{tabular}`, []string{`<x>|<\mystery{0.5}>|<0.5>`, `<y>|<\input{z}>|<1>`}},
		"tex one macro":             {"a.tex", `\begin{tabular}{lcc} x & \mystery{0.5} & $10^{2}$\\ y & 0.5$^{a}$ & \makecell{1\\2} \\ \end{tabular}`, []string{`x|<\mystery{0.5}>|<$10^{2}$>`, `y|<0.5$^{a}$>|<\makecell{1\\2}>`}},
		"tex redefined":             {"a.tex", `\renewcommand{\textbf}[1]{9#1}\begin{tabular}{lc} x & \textbf{0.5} \\ y & \emph{0.5}\end{tabular}`, []string{`x|<\textbf{0.5}>`, "y|0.5"}},
		"tex marks":                 {"a.tex", `{\def\sym#1{\ifmmode^{#1}\else\(^{#1}\)\fi}\begin{tabular}{lc} x & 0.5\sym{***} \end{tabular}}`, []string{"x|0.5***"}},
		"tex not printed":           {"a.tex", `\iffalse \begin{tabular}{lc} x & 0.5 \end{tabular} \fi`, []string{"<x>|<0.5>"}},
		"tex branch":                {"a.tex", `\begin{tabular}{lc} x & 0.5 \\ \iffalse a & 1 \\ y & 0.6 \\ \fi \end{tabular}`, []string{"<x>|<0.5>", `<\iffalse a>|<1>`, "<y>|<0.6>", `<\fi>|·`}},
		"tex white":                 {"a.tex", `\begin{tabular}{lcc} x & \textcolor{white}{0.5} & \textcolor{red}{0.5} \end{tabular}`, []string{`x|<\textcolor{white}{0.5}>|0.5`}},
		"tex apart":                 {"a.tex", `\begin{tabular}{lcc} x & 1\quad5 & 1\hspace{1em}5 \end{tabular}`, []string{"x|1 5|1 5"}},
		"tex split point":           {"a.tex", `\begin{tabular}{lr@{.}l} x & 0 & 683 \end{tabular}`, []string{"<x>|<0>|<683>"}},
		"tex sign column":           {"a.tex", `\begin{tabular}{l>{-}c} x & 0.683 \end{tabular}`, []string{"<x>|<0.683>"}},
		"tex nested":                {"a.tex", `\begin{tabular}{lc} x & \begin{tabular}{c}1 & 2\\3\end{tabular} \\ y & 4 \end{tabular}`, []string{`x|<\begin{tabular}{c}1 & 2\\3\end{tabular}>`, "y|4"}},
		"html":                      {"a.html", `<p>no</p><TABLE><tr><th></th><th colspan="2">y</th></tr><tr><td rowspan=2>x &amp; z<td>&minus;0.5<sup>***</sup><td>1&nbsp;234</tr><tr><td>(0.1)</td><td><!-- 9 -->2</td></table>`, []string{"|y|~", "x & z|−0.5***|1\u00a0234", "~|(0.1)|2"}},
		"html hidden":               {"a.html", `<table><tr><td>x</td><td><span style="display: none">1</span>0.5</td><td><b>0.5</b><sup>a</sup></td><td><s>3</s></td></tr><tr style='visibility:hidden'><td>y</td></tr><tr><td><script>1</script>5</td><td style="font-size:0.9em">6</td></tr></table>`, []string{`x|<<span style="display: none">1</span>0.5>|<<b>0.5</b><sup>a</sup>>|<<s>3</s>>`, "<y>|·|·|·", "<<script>1</script>5>|6|·|·"}},
		"html nested":               {"a.html", `<table><tr><td>a<table><tr><td>1</td></tr></table></td><td>b</td></tr></table>`, []string{"<a<table><tr><td>1</td></tr></table>>|b", "--", "1"}},
		"html overlap":              {"a.html", `<table><tr><td>a</td><td rowspan=2>b</td></tr><tr><td colspan=2>c</td></tr></table>`, []string{"a|<b>", "<c>|~"}},
		"html unseen":               {"a.html", `<div hidden><div></div><table><tr><td>1</td></tr></table></div><table><tbody style="display:none"><tr><td>2</td></tr></tbody><tr><td>3</td></tr></table>`, []string{"<1>", "--", "<2>", "3"}},
		"csv aligned by its header": {"a.csv", "term,estimate,se\nxw,0,683,0.123\nx,0.5,0.1,\ny 0.5,0.1\nEnd\n", []string{"term|estimate|se|·", "<xw>|<0>|<683>|<0.123>", "<x>|<0.5>|<0.1>|<>", "<y 0.5>|<0.1>|·|·", "End|·|·|·"}},
		"csv with no known width":   {"a.csv", "a,b,c\n1,2,3,4\n", []string{"<a>|<b>|<c>|·", "<1>|<2>|<3>|<4>"}},
		"html sheet": {"a.html", `<style>/* .shown{display:none} */ td .old, td.gone:first-child { color:red; display : none } @media print {#p{visibility:hidden}} .shown{font-weight:bold}</style><table><tr><td class="shown">1</td><td class="x gone">2</td><td>0.<span class="OLD">5</span>6</td><td id=p>7</td><td>8</td></tr></table>`,
			[]string{`<1>|<2>|<0.<span class="OLD">5</span>6>|<7>|<8>`}},
		"html sheet on a column":  {"a.html", `<style>.c{visibility:collapse}</style><table><col><col class=c><tr><td>1</td><td>2</td></tr></table><table><col><tr><td>3</td></tr></table>`, []string{"<1>|<2>", "--", "<3>"}},
		"html hidden column":      {"a.html", `<table><col><col style="visibility:collapse"><tr><td>1</td><td>2</td></tr></table><table><col style="width:50%"><tr><td>3</td></tr></table>`, []string{"<1>|<2>", "--", "3"}},
		"html style off the page": {"a.html", `<table><tr><td style="position:absolute;left:-999px">1</td><td style="background-color:transparent">2</td></tr></table>`, []string{"<1>|<2>"}},
		"html sheet on elements":  {"a.html", `<style>tr:nth-child(2) td{opacity:0}</style><table><tr><th>1</th><td>2</td></tr></table>`, []string{"<1>|<2>"}},
		"html sheet in a rule":    {"a.html", `<style>.a{color:red;.b{color:blue}display:none}</style><table><tr><td class="a">1</td><td>2</td></tr></table>`, []string{"<1>|<2>"}},
		"html sheet on anything":  {"a.html", `<style>[data-x]{display:none}</style><table><tr><td>1</td></tr></table>`, []string{"<1>"}},
		"html sheet elsewhere":    {"a.html", `<link href="a.css" rel="stylesheet"><table><tr><td>1</td></tr></table>`, []string{"<1>"}},
		"html harmless sheet":     {"a.html", `<style>td{padding:0;border-width:0;line-height:0.9}</style><table><tr><td class="a">1</td></tr></table>`, []string{"1"}},
		"html quoted":             {"a.html", `<table><tr><td title=" colspan=3 ">a</td><td>1</td></tr></table>`, []string{"a|1"}},
		"html unended":            {"a.html", `<table><tr><td>a</td><td>5<b class="`, []string{`<a>|<5<b class=">`}},
	} {
		tables, err := parse(c.file, []byte(c.text), 1000)
		if err != nil {
			t.Error(name, err)
			continue
		}
		var got []string
		for i, x := range tables {
			if i > 0 {
				got = append(got, "--")
			}
			got = append(got, show(x)...)
			for _, cell := range x.Cells {
				if !cell.Unclear && x.Number != i+1 || cell.from > cell.to || cell.to > len(c.text) {
					t.Error(name, cell)
				}
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s\ngot  %q\nwant %q", name, got, c.want)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		file, text string
		limit      bool
	}{
		"binary": {"a.csv", "a\x00b", false}, "encoding": {"a.csv", "\xc4\xe3,1", false}, "empty": {"a.csv", "", false}, "no table": {"a.html", "<p>x</p>", false},
		"unended": {"a.tex", `\begin{tabular}{l} x`, false}, "no columns": {"a.tex", `\begin{tabular}`, false},
		"other":        {"a.dta", "x", false},
		"cells":        {"a.csv", strings.Repeat("a,", 1001), true},
		"spans":        {"a.html", `<table><tr><td colspan=100 rowspan=11>x</table>`, true},
		"long span":    {"a.html", `<table><tr><td colspan=1000>x</table>`, true},
		"no span":      {"a.html", `<table><tr><td rowspan=0>x</table>`, true},
		"tex span":     {"a.tex", `\begin{tabular}{l}\multicolumn{999999}{l}{x}\end{tabular}`, true},
		"nested depth": {"a.html", strings.Repeat("<table><tr><td>", 40), true},
	} {
		tables, err := parse(c.file, []byte(c.text), 1000)
		var limit *Limit
		if errors.As(err, &limit) != c.limit || !c.limit && !errors.Is(err, ErrFormat) || tables != nil && err == nil {
			t.Error(name, err)
		}
	}
	// None of these takes long.
	start := time.Now()
	for _, c := range [][2]string{{"a.html", "<table><tr><td>" + strings.Repeat("<", 1<<20)}, {"a.html", strings.Repeat("<table><td a='", 1<<16)}, {"a.html", "<table><td>" + strings.Repeat("<sup>1</sup>", 1<<17)},
		{"a.tex", strings.Repeat(`\begin{tabular}{l`, 1<<16)}, {"a.tex", `\begin{tabular}{l}` + strings.Repeat("{", 1<<20)}, {"a.tex", `\begin{tabular}{l}` + strings.Repeat(`\hline`, 1<<17) + `\end{tabular}`},
		{"a.csv", strings.Repeat(`"`, 1<<20+1)}, {"a.csv", strings.Repeat("a,b\n", 1<<18)}, {"a.tex", `\begin{tabular}{l}` + strings.Repeat(`\textbf{`, 1<<16) + strings.Repeat("}", 1<<16) + `\end{tabular}`}} {
		parse(c[0], []byte(c[1]), standard.cells)
	}
	wide, err := parse("a.csv", []byte(strings.Repeat("a,", 90_000)+strings.Repeat("\na", 90_000)), standard.cells)
	must(t, err)
	_, err = parse("a.tex", []byte(`\begin{tabular}{l}\multicolumn{1000}{l}{x}\end{tabular}`), standard.cells)
	var limit *Limit
	if !errors.As(err, &limit) {
		t.Fatal(err)
	}
	_, err = wide[0].detect("")
	is(t, err, ErrLayout)
	if time.Since(start) > 3*time.Minute { // the race detector alone makes this twenty times slower
		t.Fatal(time.Since(start))
	}
}

func TestDetect(t *testing.T) {
	t.Parallel()
	brief := func(list []Layout) (out []string) {
		at := func(s *Spot) string {
			if s == nil {
				return "-"
			}
			return fmt.Sprintf("%d.%d", s[0], s[1])
		}
		for _, x := range list {
			line := x.Label + ":"
			for _, y := range x.Terms {
				line += " " + y.Name + "=" + at(y.Estimate) + "/" + at(y.SE)
				if y.guess {
					line += "?"
				}
			}
			out = append(out, line+" n="+at(x.N)+" r2="+at(x.R2))
		}
		return out
	}
	old, err := os.ReadFile(samples + "project/a/old.csv")
	must(t, err)
	stack := ",(1),(2)\nx1,0.5**,0.6\n,(0.1),(0.2)\nx2,,0.7\n,,(0.3)\nFirm FE,Yes,No\nMean,3.1,3.2\nObservations,\"1,234\",900\nR-squared,0.4,0.5\n"
	for name, c := range map[string]struct {
		file, text, focal string
		want              []string
	}{
		"sample":        {"a.csv", string(old), "xw", []string{"A: xw=2.2/2.3 n=3.2 r2=-", "B: xw=2.4/2.5 n=3.4 r2=-"}},
		"n by row":      {"a.csv", "term,estimate,se,n\nx,1.5,0.1,10\nz,2.5,0.2,11\n", "z", []string{"2: x=2.2/2.3 z=3.2/3.3 n=3.4 r2=-"}},
		"stack":         {"a.csv", stack + "Standard errors in parentheses\n", "", []string{"(1): x1=2.2/3.2 n=8.2 r2=9.2", "(2): x1=2.3/3.3 x2=4.3/5.3 n=8.3 r2=9.3"}},
		"no note":       {"a.csv", stack, "", []string{"(1): x1=2.2/3.2? n=8.2 r2=9.2", "(2): x1=2.3/3.3? x2=4.3/5.3? n=8.3 r2=9.3"}},
		"t values":      {"a.csv", stack + "t-statistics from robust standard errors in parentheses\n", "", []string{"(1): x1=2.2/3.2? n=8.2 r2=9.2", "(2): x1=2.3/3.3? x2=4.3/5.3? n=8.3 r2=9.3"}},
		"no clear pair": {"a.csv", ",(1),(2)\ny,0.5,0.6\n,(0.1),(0.2)\nx,999,?\n,(?),(0.1x)\n", "", []string{"(1): y=2.2/3.2? x=4.2/5.2? n=- r2=-", "(2): y=2.3/3.3? x=4.3/5.3? n=- r2=-"}},
		"numbered":      {"a.csv", "Variable,2010,2011\n,(1),(2)\nx,0.5,0.6\n,(0.1),(0.2)\n", "", []string{"2010 / (1): x=3.2/4.2? n=- r2=-", "2011 / (2): x=3.3/4.3? n=- r2=-"}},
		"same names":    {"a.csv", "term,estimate_A,estimate_A,se_A\nx,1.5,2.5,0.1\n", "", nil},
		"plain":         {"a.csv", "a,b\nc,d\n", "", nil},
		"no header":     {"a.tex", `\begin{tabular}{lrrr} xw & 0.68 & 0.12 & 64 \end{tabular}`, "xw", nil},
	} {
		tables, err := parse(c.file, []byte(c.text), 1000)
		must(t, err)
		got, err := tables[0].detect(c.focal)
		if (c.want == nil) != errors.Is(err, ErrLayout) || !slices.Equal(brief(got), c.want) {
			t.Errorf("%s\ngot  %q %v\nwant %q", name, brief(got), err, c.want)
		}
	}
}

// The two ways to end a line give the same table.
func TestLineEnds(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"term,estimate,se\nxw,0.683,0.123\nx,0.5,\ny,,\n", ",(1),(2)\nx,0.5,0.6 \n,(0.1),(0.2)\nN,1,2,\nEnd,\n", "\"a\",\"b\"\n\"1\",2\n"} {
		var got [2][]string
		for i, end := range []string{"\n", "\r\n"} {
			tables, err := parse("a.csv", []byte(strings.ReplaceAll(text, "\n", end)), 1000)
			must(t, err)
			got[i] = show(tables[0])
		}
		if !slices.Equal(got[0], got[1]) {
			t.Errorf("%q\n%q", got[0], got[1])
		}
	}
	tables, err := parse("a.csv", []byte("a,b\nx,1\r2\n"), 1000)
	must(t, err)
	if !tables[0].at(Spot{2, 2}).Unclear {
		t.Error("a line end inside a cell was read as nothing")
	}
}

// Brackets hold standard errors where the notes of this very table say so.
func TestNotes(t *testing.T) {
	t.Parallel()
	const yes, no = true, false
	csv := func(note string) (string, string) {
		return "a.csv", ",(1),(2)\nx,0.5,0.6\n,(0.1),(0.2)\nN,10,11\n" + note + "\n"
	}
	tex := func(before, after string) (string, string) {
		return "a.tex", before + `\begin{tabular}{lcc} & (1) & (2) \\ x & 0.5 & 0.6 \\ & (0.1) & (0.2) \\ N & 10 & 11 \end{tabular}` + after
	}
	page := func(before, inside, after string) (string, string) {
		return "a.html", before + `<table>` + inside + `<tr><td></td><td>(1)</td><td>(2)</td></tr><tr><td>x</td><td>0.5</td><td>0.6</td></tr><tr><td></td><td>(0.1)</td><td>(0.2)</td></tr><tr><td>N</td><td>10</td><td>11</td></tr></table>` + after
	}
	type file struct{ name, text string }
	make := func(name, text string) file { return file{name, text} }
	other := `\begin{tabular}{lc} & (1) \\ z & 0.7 \\ & (0.3) \\ N & 9 \end{tabular}`
	for name, c := range map[string]struct {
		file file
		want bool
	}{
		"plain":                {make(csv("Standard errors in parentheses")), yes},
		"with commas":          {make(csv("Notes: standard errors, clustered by firm, are in parentheses.")), yes},
		"turned":               {make(csv("Parentheses contain robust std. err.")), yes},
		"Chinese":              {make(csv("注：括号内为稳健标准误")), yes},
		"none":                 {make(csv("")), no},
		"denied":               {make(csv("Standard errors are not in parentheses")), no},
		"denied otherwise":     {make(csv("Numbers in parentheses aren't standard errors")), no},
		"denied in Chinese":    {make(csv("括号内不是标准误")), no},
		"t values":             {make(csv("t-values in parentheses")), no},
		"two things":           {make(csv("Standard errors in parentheses. 95% confidence intervals in brackets.")), no},
		"other brackets":       {make(csv("Standard errors in square brackets")), no},
		"tex after":            {make(tex(`\begin{table}`, `\par\footnotesize \textit{Notes:} Standard errors in parentheses.\end{table}`)), yes},
		"tex comment":          {make(tex("% Standard errors in parentheses\n", "")), no},
		"tex denied":           {make(tex("", ` Standard errors are \textbf{not} in parentheses.`)), no},
		"tex unprinted":        {make(tex("", `\iffalse Standard errors in parentheses \fi`)), no},
		"tex swallowed":        {make(tex(`\newcommand{\gone}[1]{}\begin{document}`, `\gone{Standard errors in parentheses}`)), no},
		"tex after the end":    {make(tex(`\begin{document}`, `\end{document} Standard errors in parentheses`)), no},
		"tex other float":      {make(tex(`\begin{table}`, `\end{table}\begin{table}`+other+` Standard errors in parentheses\end{table}`)), no},
		"tex own float":        {make(tex(`\begin{table}`, ` Standard errors in parentheses\end{table}\begin{table}`+other+`\end{table}`)), yes},
		"tex no float":         {make(tex("", ` Standard errors in parentheses `+other)), no},
		"tex shared float":     {make(tex(`\begin{table}`, ` Standard errors in parentheses `+other+`\end{table}`)), no},
		"tex shared, apart":    {make(tex(`\begin{table}`, `\par Standard errors in parentheses \par `+other+`\end{table}`)), no},
		"tex own, apart":       {make(tex(`\begin{table}`, `\par Standard errors in parentheses \par \end{table}`)), yes},
		"tex unprinted, apart": {make(tex(`\begin{table}`, `\iffalse \par Standard errors in parentheses \par \fi \end{table}`)), no},
		"tex white, apart":     {make(tex(`\begin{table}`, `\color{white} \par Standard errors in parentheses \end{table}`)), no},
		"tex phantom":          {make(tex("", ` \phantom{Standard errors in parentheses}`)), no},
		"tex white":            {make(tex("", ` \textcolor{white}{Standard errors in parentheses}`)), no},
		"tex in document":      {make(tex(`\begin{document}`, ` Standard errors in parentheses \end{document}`)), no},
		"html hidden row":      {make(page("", "<tr hidden><td colspan=3>Standard errors in parentheses</td></tr>", "")), no},
		"html shown row":       {make(page("", "<tr><td colspan=3>Standard errors in parentheses</td></tr>", "")), yes},
		"html after":           {make(page("", "", "<p>Standard <i>errors</i> in parentheses</p>")), no},
		"html caption":         {make(page("", "<caption>Standard errors in parentheses</caption>", "<table><tr><td>1</td></tr></table>")), yes},
		"html comment":         {make(page("", "", "<!-- Standard errors in parentheses -->")), no},
		"html hidden":          {make(page("", "", "<p hidden>Standard errors in parentheses</p>")), no},
		"html two tables":      {make(page("", "", "<table><tr><td>1</td></tr></table><p>Standard errors in parentheses</p>")), no},
	} {
		tables, err := parse(c.file.name, []byte(c.file.text), 1000)
		must(t, err)
		list, err := tables[0].detect("")
		if err != nil || len(list) != 2 || len(list[0].Terms) != 1 {
			t.Errorf("%s: %v %+v", name, err, list)
			continue
		}
		if got := !list[0].Terms[0].guess; got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// Only a sentence that says one thing of one kind of brackets, and of the whole
// table, is taken.
func TestNoteSentences(t *testing.T) {
	t.Parallel()
	const none, round, square, both = "", "(", "[", "(["
	for note, want := range map[string]string{
		"Standard errors in parentheses":                                                round,
		"Standard errors in parentheses.":                                               round,
		"Standard errors are in parentheses":                                            round,
		"Robust standard errors are reported in parentheses.":                           round,
		"Notes: Standard errors clustered by firm are in parentheses.":                  round,
		"Note: Standard errors, clustered at the firm level, are shown in parentheses.": round,
		"Std. Err. in parentheses":                                                      round,
		"Standard errors in square brackets":                                            square,
		"Standard errors in brackets.":                                                  both,
		"Parentheses contain robust standard errors.":                                   round,
		"Numbers in parentheses are standard errors.":                                   round,
		"The values in square brackets are clustered standard errors":                   square,
		"Standard errors in parentheses, * p<0.1, ** p<0.05, *** p<0.01":                round,
		"Standard errors in parentheses. * p<0.1, ** p<0.05.":                           round,
		"Standard errors in parentheses. Firm effects are included.":                    round,
		"Standard errors in parentheses\nRobust standard errors in parentheses":         round,
		"Table 3. Results. Standard errors in parentheses.":                             round,
		"括号内为标准误":                                                                       both,
		"注：括号内为稳健标准误。":                                                                  both,
		"圆括号内是聚类标准误":                                                                    round,
		"方括號內為標準誤":                                                                      square,
		"括号中的数字为标准误；*** p<0.01。":                                                        both,
		"标准误在括号内":                                                                       both,
		"标准误报告于圆括号内":                                                                    round,

		"Standard deviations in parentheses, standard errors in square brackets.": none,
		"Standard errors in square brackets, standard deviations in parentheses.": none,
		"Standard errors in parentheses and square brackets":                      none,
		"Standard errors or standard deviations in parentheses":                   none,
		"Standard errors in parentheses, clustered standard errors in brackets":   none,
		"Standard errors in square brackets. Standard deviations in parentheses.": none,
		"Standard errors in parentheses\nStandard deviations in parentheses":      none,
		"Standard deviations in parentheses\nStandard errors in parentheses":      none,
		"Standard errors in parentheses\nThe numbers in parentheses are means.":   none,
		"Standard errors in parentheses\nt statistics in parentheses":             none,
		"Standard errors in parentheses\nt statistics below":                      none,
		"Standard errors in parentheses. Really?":                                 none,
		"Standard errors in parentheses\n() are standard deviations":              none,
		"Standard errors in parentheses for model B":                              none,
		"For model B, standard errors in parentheses":                             none,
		"model B: standard errors in parentheses":                                 none,
		"Model B only. Standard errors in parentheses.":                           none,
		"Standard errors in parentheses. Only for model B.":                       none,
		"Standard errors of column 2 in parentheses":                              none,
		"Standard errors in parentheses in the last column":                       none,
		"Standard errors clustered by firm in column 2 are in parentheses":        none,
		"Standard errors in parentheses (model B)":                                none,
		"Standard errors in parentheses, except in the first row":                 none,
		"Standard errors are shown, estimates in parentheses":                     none,
		"Standard errors in parentheses are bootstrapped in model B":              none,
		"The mean and the standard error of y, in parentheses":                    none,
		"Bootstrapped p values in parentheses":                                    none,
		"Standard errors outside parentheses":                                     none,
		"括号外为标准误，括号内为标准差。":                                                        none,
		"括号内为标准差，括号外为标准误。":                                                        none,
		"括号外为标准误":                                                                 none,
		"括号内为标准误，方括号内为标准差":                                                        none,
		"括号内为标准误或标准差":                                                             none,
		"圆括号内为标准误。方括号内为标准差。":                                                      none,
		"模型B括号内为标准误":                                                              none,
		"括号内为模型B的标准误":                                                             none,
		"第二列括号内为标准误":                                                              none,
		"仅模型B。括号内为标准误。":                                                           none,
		"括号内为标准误\n括号内为标准差":                                                        none,
		"括号内为标准误（模型B）":                                                            none,
	} {
		if got := brackets(strings.Split(note, "\n")); strings.ContainsAny(got, "(") != strings.Contains(want, "(") || strings.Contains(got, "[") != strings.Contains(want, "[") {
			t.Errorf("%q: %q, want %q", note, got, want)
		}
	}
	// What cannot be told is unclear in every cell, and the header or the
	// researcher can still say it.
	const text = ",A,B\nxw,0.683,0.7\n,(0.123),(0.2)\nN,64,64\nStandard errors in parentheses for model B\n"
	dir := write(t, t.TempDir(), map[string]string{"t.csv": text, "h.csv": "term,estimate,se\nxw,0.683,(0.123)\n(standard deviations in parentheses)\n"})
	_, x := fresh(t).imported(t, Import{Head: Head{RequestID: "a"}, File: "t.csv", Focal: "xw"}, dir)
	for _, c := range x.Columns {
		if c.Terms[0].SE != "" || len(c.Unclear) != 1 || c.Unclear[0].Field != fieldSE {
			t.Error(c.Label, c.Terms, c.Unclear)
		}
	}
	given := []ColumnImport{{Label: "A", Cells: &Layout{Terms: []TermAt{{Name: "xw", Estimate: &Spot{2, 2}, SE: &Spot{3, 2}}}}}}
	if _, x = fresh(t).imported(t, Import{Head: Head{RequestID: "a"}, File: "t.csv", Focal: "xw", Columns: given}, dir); x.Columns[0].Terms[0].SE != "0.123" {
		t.Error("the researcher has said it", x.Columns[0])
	}
	if _, x = fresh(t).imported(t, Import{Head: Head{RequestID: "a"}, File: "h.csv", Focal: "xw"}, dir); x.Columns[0].Terms[0].SE != "0.123" {
		t.Error("the header has said it", x.Columns[0])
	}
}

// Whole numbers over others in brackets are a term, also in the first row.
func TestWholeNumbersFirst(t *testing.T) {
	t.Parallel()
	tables, err := parse("a.csv", []byte("term,A,B\nw,5,6\n,(3),(4)\nx,0.5,0.6\n,(0.1),(0.2)\nN,10,11\nStandard errors in parentheses\n"), 1000)
	must(t, err)
	list, err := tables[0].detect("")
	if err != nil || len(list) != 2 || len(list[0].Terms) != 2 || list[0].Label != "A" {
		t.Fatal(err, list)
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{`\begin{tabular}{l}a&\multicolumn{2}{c}{b}\\\end{tabular}`, "<table><tr><td>1<sup>*</sup></table>", "a,\"b\"\n", "\\begin{tabular}{\\"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, name := range []string{"a.csv", "a.tsv", "a.tex", "a.html"} {
			tables, err := parse(name, []byte(s), 5000)
			if err != nil {
				continue
			}
			for _, x := range tables {
				x.detect("a")
				for _, c := range x.Cells {
					if c.from < 0 || c.to < c.from || c.to > len(s) {
						t.Fatal(name, c)
					}
				}
			}
		}
	})
}
