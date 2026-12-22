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
		"quotes":          {"a.csv", "\ufeffa,\"b,\"\"c\"\"\"\r\n x , \"1,234\" ,\n\"two\nlines\",2", []string{`a|b,"c"|·`, "x|1,234|", "two\nlines|2|·"}},
		"wrong quotes":    {"a.csv", "a,b\n5\" pipe,1\n\"x\"y,2\nz,3\n", []string{"a|b", `<5" pipe>|1`, `<"x"y>|2`, "z|3"}},
		"never closed":    {"a.csv", "a,b\n1,\"2\n3,4\n", []string{"a|b", "1|<\"2\n3,4>"}},
		"a comma more":    {"a.csv", "a,b\nx,1,234\ny,2\nz,3\n", []string{"a|b|·", "<x>|<1>|<234>", "y|2|·", "z|3|·"}},
		"a title":         {"a.csv", "Table 1\na,b\nx,1\n", []string{"Table 1|·", "a|b", "x|1"}},
		"tabs":            {"a.tsv", "a\tb\nx, y\t1", []string{"a|b", "x, y|1"}},
		"tex":             {"a.tex", "\\begin{tabular}{lcc}\n\\toprule\n & (1) & (2)\\\\ \\midrule\nA \\& B & $-$0.5$^{***}$ & 1{,}234\\\\[2pt]\n & (0.1) & % 9 &\n 7 \\\\\\cmidrule(lr){2-3}\n\\bottomrule\\end{tabular}", []string{"|(1)|(2)", "A & B|-0.5***|1,234", "|(0.1)|7"}},
		"tex spans":       {"a.tex", `\begin{tabular*}{\textwidth}[t]{@{\extracolsep{\fill}}l*{2}{c}@{}} \hline & \multicolumn{2}{c}{\textbf{y}} \\ \cline{2-3} \multirow{2}{*}{x} & \num{0.5} & 2 \\ & 3 & 4 \end{tabular*}`, []string{"|y|~", "x|0.5|2", "|3|4"}},
		"tex macros":      {"a.tex", `\begin{tabular}{lcc} x & \mystery{0.5} & 0.5\\ y & \input{z} & 1 \\ \end{tabular}`, []string{`<x>|<\mystery{0.5}>|<0.5>`, `<y>|<\input{z}>|<1>`}},
		"tex one macro":   {"a.tex", `\begin{tabular}{lcc} x & \mystery{0.5} & $10^{2}$\\ y & 0.5$^{a}$ & \makecell{1\\2} \\ \end{tabular}`, []string{`x|<\mystery{0.5}>|<$10^{2}$>`, `y|<0.5$^{a}$>|<\makecell{1\\2}>`}},
		"tex redefined":   {"a.tex", `\renewcommand{\textbf}[1]{9#1}\begin{tabular}{lc} x & \textbf{0.5} \\ y & \emph{0.5}\end{tabular}`, []string{`x|<\textbf{0.5}>`, "y|0.5"}},
		"tex marks":       {"a.tex", `{\def\sym#1{\ifmmode^{#1}\else\(^{#1}\)\fi}\begin{tabular}{lc} x & 0.5\sym{***} \end{tabular}}`, []string{"x|0.5***"}},
		"tex not printed": {"a.tex", `\iffalse \begin{tabular}{lc} x & 0.5 \end{tabular} \fi`, []string{"<x>|<0.5>"}},
		"tex branch":      {"a.tex", `\begin{tabular}{lc} x & 0.5 \\ \iffalse a & 1 \\ y & 0.6 \\ \fi \end{tabular}`, []string{"<x>|<0.5>", `<\iffalse a>|<1>`, "<y>|<0.6>", `<\fi>|·`}},
		"tex white":       {"a.tex", `\begin{tabular}{lcc} x & \textcolor{white}{0.5} & \textcolor{red}{0.5} \end{tabular}`, []string{`x|<\textcolor{white}{0.5}>|0.5`}},
		"tex apart":       {"a.tex", `\begin{tabular}{lcc} x & 1\quad5 & 1\hspace{1em}5 \end{tabular}`, []string{"x|1 5|1 5"}},
		"tex split point": {"a.tex", `\begin{tabular}{lr@{.}l} x & 0 & 683 \end{tabular}`, []string{"<x>|<0>|<683>"}},
		"tex sign column": {"a.tex", `\begin{tabular}{l>{-}c} x & 0.683 \end{tabular}`, []string{"<x>|<0.683>"}},
		"tex nested":      {"a.tex", `\begin{tabular}{lc} x & \begin{tabular}{c}1 & 2\\3\end{tabular} \\ y & 4 \end{tabular}`, []string{`x|<\begin{tabular}{c}1 & 2\\3\end{tabular}>`, "y|4"}},
		"html":            {"a.html", `<p>no</p><TABLE><tr><th></th><th colspan="2">y</th></tr><tr><td rowspan=2>x &amp; z<td>&minus;0.5<sup>***</sup><td>1&nbsp;234</tr><tr><td>(0.1)</td><td><!-- 9 -->2</td></table>`, []string{"|y|~", "x & z|−0.5***|1\u00a0234", "~|(0.1)|2"}},
		"html hidden":     {"a.html", `<table><tr><td>x</td><td><span style="display: none">1</span>0.5</td><td><b>0.5</b><sup>a</sup></td><td><s>3</s></td></tr><tr style='visibility:hidden'><td>y</td></tr><tr><td><script>1</script>5</td><td style="font-size:0.9em">6</td></tr></table>`, []string{`x|<<span style="display: none">1</span>0.5>|<<b>0.5</b><sup>a</sup>>|<<s>3</s>>`, "<y>|·|·|·", "<<script>1</script>5>|6|·|·"}},
		"html nested":     {"a.html", `<table><tr><td>a<table><tr><td>1</td></tr></table></td><td>b</td></tr></table>`, []string{"<a<table><tr><td>1</td></tr></table>>|b", "--", "1"}},
		"html overlap":    {"a.html", `<table><tr><td>a</td><td rowspan=2>b</td></tr><tr><td colspan=2>c</td></tr></table>`, []string{"a|<b>", "<c>|~"}},
		"html unseen":     {"a.html", `<div hidden><div></div><table><tr><td>1</td></tr></table></div><table><tbody style="display:none"><tr><td>2</td></tr></tbody><tr><td>3</td></tr></table>`, []string{"<1>", "--", "<2>", "3"}},
		"html quoted":     {"a.html", `<table><tr><td title=" colspan=3 ">a</td><td>1</td></tr></table>`, []string{"a|1"}},
		"html unended":    {"a.html", `<table><tr><td>a</td><td>5<b class="`, []string{`a|<5<b class=">`}},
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
	if time.Since(start) > time.Minute {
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
		"sample":     {"a.csv", string(old), "xw", []string{"A: xw=2.2/2.3 n=3.2 r2=-", "B: xw=2.4/2.5 n=3.4 r2=-"}},
		"n by row":   {"a.csv", "term,estimate,se,n\nx,1.5,0.1,10\nz,2.5,0.2,11\n", "z", []string{"2: x=2.2/2.3 z=3.2/3.3 n=3.4 r2=-"}},
		"stack":      {"a.csv", stack + "Standard errors in parentheses\n", "", []string{"(1): x1=2.2/3.2 n=8.2 r2=9.2", "(2): x1=2.3/3.3 x2=4.3/5.3 n=8.3 r2=9.3"}},
		"no note":    {"a.csv", stack, "", []string{"(1): x1=2.2/- n=8.2 r2=9.2", "(2): x1=2.3/- x2=4.3/- n=8.3 r2=9.3"}},
		"t values":   {"a.csv", stack + "t-statistics from robust standard errors in parentheses\n", "", []string{"(1): x1=2.2/- n=8.2 r2=9.2", "(2): x1=2.3/- x2=4.3/- n=8.3 r2=9.3"}},
		"same names": {"a.csv", "term,estimate_A,estimate_A,se_A\nx,1.5,2.5,0.1\n", "", nil},
		"plain":      {"a.csv", "a,b\nc,d\n", "", nil},
		"no header":  {"a.tex", `\begin{tabular}{lrrr} xw & 0.68 & 0.12 & 64 \end{tabular}`, "xw", nil},
	} {
		tables, err := parse(c.file, []byte(c.text), 1000)
		must(t, err)
		got, err := tables[0].detect(c.focal)
		if (c.want == nil) != errors.Is(err, ErrLayout) || !slices.Equal(brief(got), c.want) {
			t.Errorf("%s\ngot  %q %v\nwant %q", name, brief(got), err, c.want)
		}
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
