package manuscript

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func read(t testing.TB, format, text string) parsed {
	t.Helper()
	p, err := parse(format, []byte(text))
	must(t, err)
	if !p.reads(p.base) {
		t.Fatalf("a sentence is not where it is said to be in %q", p.base)
	}
	return p
}

// said lists the sentences of the running text.
func (p parsed) said(kinds ...string) []string {
	out := []string{}
	for _, x := range p.Paragraphs {
		if slices.Contains(kinds, x.Kind) || len(kinds) == 0 && x.Kind == Text {
			for _, s := range x.Sentences {
				out = append(out, cut(x.Text, s.Span))
			}
		}
	}
	return out
}

func example(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(examples + name)
	must(t, err)
	return b
}

func docx(t testing.TB, document, footnotes string) []byte {
	t.Helper()
	parts := [][2]string{{"[Content_Types].xml", "<Types/>"}, {"word/document.xml", word("document", "<w:body>"+document+"</w:body>")}}
	if footnotes != "" {
		parts = append(parts, [2]string{"word/footnotes.xml", word("footnotes", footnotes)})
	}
	return zipped(t, parts...)
}

func word(name, inner string) string {
	return `<w:` + name + ` xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` + inner + `</w:` + name + `>`
}

func zipped(t testing.TB, parts ...[2]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, p := range parts {
		w, err := z.Create(p[0])
		must(t, err)
		_, err = w.Write([]byte(p[1]))
		must(t, err)
	}
	must(t, z.Close())
	return b.Bytes()
}

func paragraphXML(text string) string {
	return "<w:p><w:r><w:t>" + text + "</w:t></w:r></w:p>"
}

func TestThreeFormatsReadAlike(t *testing.T) {
	want := script(t).Expected.Formats
	var first []string
	for format, name := range map[string]string{Markdown: "paper.md", Latex: "paper.tex", Docx: "paper.docx"} {
		p := read(t, format, string(example(t, name)))
		if n := len(p.Paragraphs) - len(p.Footnotes); n != want.Paragraphs || len(p.said()) != want.Sentences || len(p.Footnotes) != want.Notes {
			t.Fatal(name, n, len(p.said()), len(p.Footnotes))
		}
		if first == nil {
			first = p.said()
		}
		equal(t, p.said(), first)
		equal(t, p.said(Note), []string{"合成註記只適用於原觀察。"})
		// The note stands behind the second sentence of the second paragraph.
		if f := p.Footnotes[0]; f.Sentence != p.Paragraphs[1].Sentences[1].ID || f.At != 28 {
			t.Fatal(name, f)
		}
		if format == Docx {
			nodes := p.Paragraphs[0].Sentences[0].Nodes
			equal(t, len(nodes) > 1, want.Cross_Node)
			equal(t, nodes, []Node{{"document", 0, Span{0, 2}}, {"document", 1, Span{0, 26}}})
			equal(t, string(p.base), string(example(t, "paper.md")))
		}
	}
	// The character outside the basic plane is one code point and four bytes.
	s := read(t, Markdown, string(example(t, "paper.md"))).Paragraphs[0].Sentences[0]
	equal(t, s.Span, Span{0, 28})
	equal(t, s.Base, []Range{{0, 85}})
}

func TestMarkdownBlocks(t *testing.T) {
	p := read(t, Markdown, "\ufeff---\ntitle: x\n---\n# 引言 #\r\n\r\n第一句。\r\n第二句[^a]续完。\r\n\r\n方法\n----\n- 甲项\n  续行\n- 乙项\n1. 丙项\n> 引文一\n> 引文二\n\n表 1 估计\n\n| 组 | 值 |\n|---|---:|\n| 快 | 0.21 |\n| 慢 \\| 迟 | |\n\n![图 1 走势](a.png)\n\n```go\nx. y\n```\n<!-- 隐藏 -->可见。\n\n[^a]: 脚注。\n    续注。\n\n---\n")
	equal(t, p.said(), []string{"第一句。", "第二句续完。", "引文一\n引文二", "可见。"})
	equal(t, p.said(Item), []string{"甲项\n  续行", "乙项", "丙项"})
	equal(t, p.said(CellText), []string{"组", "值", "快", "0.21", "慢 | 迟"})
	equal(t, p.said(Note), []string{"脚注。", "续注。"})
	equal(t, p.said(Caption), []string{"表 1 估计", "图 1 走势"})
	if len(p.Sections) != 2 || p.Sections[0].Kind != "theory" || p.Sections[1].Kind != "method" || p.Sections[1].Title != "方法" {
		t.Fatal(p.Sections)
	}
	if x := p.Tables[0]; x.Label != "表 1" || x.Caption == "" || x.Cells[4].Row != 2 || x.Cells[3].Col != 1 {
		t.Fatal(x)
	}
	if x := p.Figures[0]; x.File != "a.png" || x.Label != "图 1" || x.Caption == "" {
		t.Fatal(x)
	}
	if p.Paragraphs[len(p.Paragraphs)-3].Kind != Code || p.Unparsed[0].What != "front_matter" || p.Unparsed[1].Text != "<!-- 隐藏 -->" {
		t.Fatal(p.Unparsed)
	}
	// The mark of the note splits the sentence in the file and not in the text.
	if x := p.Paragraphs[0].Sentences[1]; len(x.Base) != 2 || p.Footnotes[0].Sentence != x.ID {
		t.Fatal(x, p.Footnotes)
	}
}

func TestLatexBlocks(t *testing.T) {
	p := read(t, Latex, `\documentclass{article}
\newcommand{\eff}{0.21}
\begin{document}
\begin{abstract}摘要句。\end{abstract}
\section*{Results} % 注释 0.99
Growth is 20\% here. % hidden 7
 It is \emph{small}.\footnote{A note, with {braces}.} Then \eff{} more.

\input{../secret}
\begin{itemize}
\item[a] First.
\item Second.
\end{itemize}
\begin{table}[ht]
\caption{Estimates} \label{tab:e}
\begin{tabular}{l|r}
\hline Group & Value \\ \hline
fast & 0.21 \\[2pt]
slow & \\
\end{tabular}
\end{table}
\begin{figure}\includegraphics[width=1cm]{plot.pdf}\caption{Trend.}\end{figure}
\begin{equation} y = 3 \end{equation}
\begin{verbatim}
\end{document} 5
\end{verbatim}
After. \[ x \]
\appendix
\section{More}
Last \unclosed{
\end{document}
ignored`)
	equal(t, p.said(), []string{"摘要句。", `Growth is 20\% here.`, `It is \emph{small}.`, `Then \eff{} more.`, "After.", `Last \unclosed{`})
	equal(t, p.said(Item), []string{"First.", "Second."})
	equal(t, p.said(Note), []string{"A note, with {braces}."})
	equal(t, p.said(CellText), []string{"Group", "Value", "fast", "0.21", "slow"})
	equal(t, p.said(Caption), []string{"Estimates", "Trend."})
	kinds := []string{}
	for _, s := range p.Sections {
		kinds = append(kinds, s.Kind)
	}
	equal(t, kinds, []string{"abstract", "result", "appendix"})
	if x := p.Tables[0]; x.Label != "tab:e" || x.Caption == "" || x.Cells[4].Row != 2 {
		t.Fatal(x)
	}
	if p.Figures[0].File != "plot.pdf" || p.Figures[0].Caption == "" {
		t.Fatal(p.Figures)
	}
	what := []string{}
	for _, g := range p.Unparsed {
		what = append(what, g.What)
	}
	// Nothing was expanded, and the file that \input names was not looked for.
	equal(t, what, []string{"documentclass", "newcommand", "input", "item_label", "equation", "verbatim", "math", "eff", "unclosed"})
}

// unread lists what was left out, with its words in the file.
func (p parsed) unread(t testing.TB) []string {
	t.Helper()
	out := []string{}
	for _, g := range p.Unparsed {
		if text := string(p.base[g.Base[0]:g.Base[1]]); text != g.Text {
			t.Fatal(text, g)
		}
		out = append(out, g.What+" "+g.Text)
	}
	return out
}

// Only the arguments of a command go with it. A group behind them is text.
func TestLatexGroupsAreText(t *testing.T) {
	cells := func(text string) string {
		p, out := read(t, Latex, text), []string{}
		for _, c := range p.Tables[0].Cells {
			out = append(out, fmt.Sprint(c.Row, c.Col, " ", p.paragraph(c.Paragraph).Text))
		}
		return strings.Join(out, "; ")
	}
	want := "0 0 {Fast}; 0 1 0.21; 1 0 {Slow}; 1 1 0.20"
	for _, begin := range []string{`\begin{tabular}{ll}`, `\begin{tabular}[t]{l@{ }l}`, `\begin{tabular*}{5cm}{ll}`, `\begin{tabularx}{\textwidth}{lX}`, `\begin{tabulary}{5cm} {LL}`, `\begin{tabular}{ll}\hline`, `\begin{tabular}{ll}\toprule\addlinespace[2pt]`} {
		env := strings.TrimSuffix(strings.Split(begin, "}")[0], "}")[len(`\begin{`):]
		equal(t, cells(begin+`{Fast} & 0.21 \\ \cmidrule(lr){1-2} {Slow} & 0.20 \\ \bottomrule\end{`+env+`}`), want)
	}
	p := read(t, Latex, `\centering {Kept one.} \small{Kept two.}

\noindent[1] Kept three. \hspace{2em}{Kept four.}

\begin{itemize}\item {Bold} one.\item[Speed] two.\item{Three}.\end{itemize}
\begin{table}\caption{Data for {both} groups\label{tab:d}}\end{table}`)
	equal(t, p.said(), []string{"{Kept one.} {Kept two.}", "[1] Kept three.", "{Kept four.}"})
	equal(t, p.said(Item), []string{"{Bold} one.", "two.", "{Three}."})
	equal(t, p.unread(t), []string{`item_label \item[Speed]`})
	equal(t, []string{p.said(Caption)[0], p.Tables[0].Label}, []string{"Data for {both} groups", "tab:d"})
}

// What comes from another file is listed wherever it stands, and is no text.
func TestLatexInputInEveryPart(t *testing.T) {
	p := read(t, Latex, `\title{A {title}}
\section{Results \input{a}}
Body \input{b}{kept}. Then \input c more.\footnote{See \input{d}. Up 5\% % 0.99
 here.}
\begin{table}\caption{Data \input{e}}
\begin{tabular}{ll}
A\footnote{In a cell.} & \input{f} \\
\begin{tabular}{c}1 & 2\\3\end{tabular} & 0.21 \\
4 & \foo{5}
\end{tabular}\end{table}
\thanks{Somebody.} \def\x#1{y}End.`)
	equal(t, p.said(), []string{"Body {kept}.", "Then  more.", "End."})
	equal(t, p.Sections[len(p.Sections)-1].Title, "Results")
	equal(t, p.said(Note), []string{"See .", `Up 5\% here.`, "In a cell."})
	equal(t, p.said(Caption), []string{"Data"})
	equal(t, p.said(CellText), []string{"A", "0.21", "4", `\foo{5}`})
	last := p.Tables[0].Cells[3]
	equal(t, []int{last.Row, last.Col}, []int{2, 1})
	equal(t, p.unread(t), []string{`title \title{A {title}}`, `input \input{a}`, `input \input{b}`, `input \input c`, `input \input{d}`, `input \input{e}`, `input \input{f}`,
		`tabular \begin{tabular}{c}1 & 2\\3\end{tabular}`, `thanks \thanks{Somebody.}`, `def \def\x#1{y}`, `foo \foo{5}`, "table_incomplete "})
	// Each note belongs to the sentence that its mark stands in.
	of := []string{}
	for _, f := range p.Footnotes {
		of = append(of, p.sentence(f.Sentence))
	}
	equal(t, of, []string{"Then  more.", "A"})
	// Parts inside parts are read to some depth, and the rest is listed.
	deep := read(t, Latex, "Text."+strings.Repeat(`\footnote{a `, 100)+strings.Repeat("}", 100))
	equal(t, []any{len(deep.Footnotes), deep.Unparsed[0].What}, []any{deepest, "too_deep"})
}

func TestDocxBlocks(t *testing.T) {
	table := `<w:tbl><w:tblPr/><w:tr><w:tc>` + paragraphXML("组") + `</w:tc><w:tc>` + paragraphXML("值") + `</w:tc></w:tr><w:tr><w:tc>` + paragraphXML("快") + paragraphXML("组") + `</w:tc><w:tc>` + paragraphXML("0.21") + `</w:tc></w:tr></w:tbl>`
	p, err := parse(Docx, docx(t, `<w:p><w:pPr><w:pStyle w:val="Heading2"/></w:pPr><w:r><w:t>结果</w:t></w:r></w:p>`+
		`<w:p><w:r><w:t>旧</w:t></w:r><w:del><w:r><w:delText>删去</w:delText></w:r></w:del><w:ins><w:r><w:t>新增</w:t></w:r></w:ins><w:r><w:rPr><w:vanish/></w:rPr><w:t>隐藏</w:t></w:r><w:r><w:tab/><w:t>句。</w:t><w:footnoteReference w:id="2"/></w:r></w:p>`+
		`<w:p><w:pPr><w:pStyle w:val="Caption"/></w:pPr><w:r><w:t>表 1 估计</w:t></w:r></w:p>`+table+
		`<w:p><w:r><w:drawing/></w:r></w:p><w:p><w:r><w:t>图 1 走势</w:t></w:r></w:p>`+
		`<w:p><w:pPr><w:numPr/></w:pPr><w:r><w:t>甲项</w:t></w:r></w:p>`,
		`<w:footnote w:id="0" w:type="separator">`+paragraphXML("----")+`</w:footnote><w:footnote w:id="2">`+paragraphXML("脚")+paragraphXML("注。")+`</w:footnote>`))
	must(t, err)
	if !p.reads(p.base) {
		t.Fatal("ranges")
	}
	equal(t, string(p.base), "## 结果\n\n旧新增\t句。[^2]\n\n表 1 估计\n\n| 组 | 值 |\n| --- | --- |\n| 快 组 | 0.21 |\n\n图 1 走势\n\n- 甲项\n\n[^2]: 脚 注。\n")
	if p.Tables[0].Caption == "" || p.Figures[0].Caption == "" || p.Footnotes[0].Sentence == "" || p.Sections[0].Kind != "result" {
		t.Fatal(p.Structure)
	}
	what := map[string]string{}
	for _, g := range p.Unparsed {
		what[g.What] = g.Text
	}
	if _, hidden := what["hidden"]; !hidden || len(what) != 2 {
		t.Fatal(what)
	}
	// What the converter writes reads the same as Markdown.
	again := read(t, Markdown, string(p.base))
	equal(t, again.said(Text, Caption), p.said(Text, Caption))
	equal(t, again.said(CellText), p.said(CellText))
}

func rowXML(properties string, cells ...string) string {
	s := "<w:tr>" + properties
	for _, c := range cells {
		s += "<w:tc>" + paragraphXML(c) + "</w:tc>"
	}
	return s + "</w:tr>"
}

func tableXML(rows ...string) string { return "<w:tbl>" + strings.Join(rows, "") + "</w:tbl>" }

// again reads a DOCX, and then what the converter wrote for it. Both have the
// same tables with the same words in the same places.
func again(t testing.TB, document, notes string) (parsed, [][]string) {
	t.Helper()
	p, err := parse(Docx, docx(t, document, notes))
	must(t, err)
	if !p.reads(p.base) {
		t.Fatal("ranges")
	}
	grid := func(p parsed) [][]string {
		out := [][]string{}
		for _, x := range p.Tables {
			cells := []string{}
			for _, c := range x.Cells {
				cells = append(cells, fmt.Sprint(c.Row, ",", c.Col, " ", p.paragraph(c.Paragraph).Text))
			}
			out = append(out, cells)
		}
		return out
	}
	second := read(t, Markdown, string(p.base))
	equal(t, grid(second), grid(p))
	equal(t, second.said(), p.said())
	return p, grid(p)
}

func TestDocxTablesOfTwoParts(t *testing.T) {
	first, second := tableXML(rowXML("", "a", "b"), rowXML("", "1", "2")), tableXML(rowXML("", "c", "d"), rowXML("", "3", "4"))
	_, got := again(t, paragraphXML("正文。")+first, `<w:footnote w:id="2">`+paragraphXML("注")+second+`</w:footnote>`)
	equal(t, got, [][]string{{"0,0 a", "0,1 b", "1,0 1", "1,1 2"}, {"0,0 c", "0,1 d", "1,0 3", "1,1 4"}})
	// A table inside a cell is one of its own too, after the one around it.
	inner := "<w:tr><w:tc>" + paragraphXML("x") + second + paragraphXML("y") + "</w:tc><w:tc>" + paragraphXML("z") + "</w:tc></w:tr>"
	_, got = again(t, paragraphXML("正文。")+tableXML(rowXML("", "a", "b"), inner, rowXML("", "1", "2"))+paragraphXML("后文。"), "")
	equal(t, got, [][]string{{"0,0 a", "0,1 b", "1,0 x y", "1,1 z", "2,0 1", "2,1 2"}, {"0,0 c", "0,1 d", "1,0 3", "1,1 4"}})
}

func TestDocxRowsAndColumns(t *testing.T) {
	gone := "<w:trPr><w:del/></w:trPr>"
	p, got := again(t, paragraphXML("正文。")+tableXML(rowXML("", "a", "b", ""), rowXML(gone, "gone", "2", "3"), rowXML("<w:trPr><w:ins/></w:trPr>", "", "4", ""), rowXML("", "5", "", "6|7")), "")
	equal(t, got, [][]string{{"0,0 a", "0,1 b", "1,1 4", "2,0 5", "2,2 6|7"}})
	equal(t, p.Unparsed, []Gap{{What: "accepted_changes", Text: "deleted 1"}, {What: "accepted_changes", Text: "inserted 1"}})
	equal(t, string(p.base), "正文。\n\n| a | b |  |\n| --- | --- | --- |\n|  | 4 |  |\n| 5 |  | 6\\|7 |\n")
	// The first row can be the one that was deleted, and a header can be narrow.
	p, got = again(t, paragraphXML("正文。")+tableXML(rowXML(gone, "gone"), rowXML("", "a</w:t><w:br/><w:t>b"), rowXML("", "1", "2")), "")
	equal(t, got, [][]string{{"0,0 a b", "1,0 1", "1,1 2"}})
	equal(t, string(p.base), "正文。\n\n| a b | |\n| --- | --- |\n| 1 | 2 |\n")
	wide := make([]string, 120)
	for i := range wide {
		wide[i] = fmt.Sprint("c", i)
	}
	p, got = again(t, paragraphXML("正文。")+tableXML(rowXML("", wide...), rowXML("", wide...)), "")
	equal(t, []any{len(got[0]), got[0][239], strings.Count(string(p.base), "---")}, []any{240, "1,119 c119", 120})
	span := `<w:tc><w:tcPr><w:gridSpan w:val="110"/></w:tcPr>` + paragraphXML("wide") + `</w:tc><w:tc>` + paragraphXML("last") + `</w:tc>`
	_, got = again(t, paragraphXML("正文。")+tableXML("<w:tr>"+span+"</w:tr>", `<w:tr><w:trPr><w:gridBefore w:val="109"/></w:trPr><w:tc>`+paragraphXML("x")+`</w:tc><w:tc>`+paragraphXML("y")+`</w:tc></w:tr>`), "")
	equal(t, got, [][]string{{"0,0 wide", "0,110 last", "1,109 x", "1,110 y"}})
	// Without any limit a few cells could ask for any amount of columns.
	cell := `<w:tc><w:tcPr><w:gridSpan w:val="999"/></w:tcPr></w:tc>`
	_, err := parse(Docx, docx(t, paragraphXML("正文。")+tableXML("<w:tr>"+strings.Repeat(cell, 1100)+"</w:tr>"), ""))
	refused(t, err, "too_large")
}

func TestPositionsCountCodePoints(t *testing.T) {
	for name, x := range map[string]struct {
		text  string
		want  []string
		spans []Span
	}{
		"zero width":  {"甲\u200b乙。丙\ufeff。", []string{"甲\u200b乙。", "丙\ufeff。"}, []Span{{0, 4}, {4, 7}}},
		"combining":   {"Cafe\u0301. Then?\u0301 End.", []string{"Cafe\u0301.", "Then?\u0301", "End."}, []Span{{0, 6}, {7, 13}, {14, 18}}},
		"planes":      {"𠮷𠮷。👩\u200d🔬好。", []string{"𠮷𠮷。", "👩\u200d🔬好。"}, []Span{{0, 3}, {3, 8}}},
		"line breaks": {"甲\r\n乙。\r\n丙。", []string{"甲\r\n乙。", "丙。"}, []Span{{0, 5}, {7, 9}}},
	} {
		p := read(t, Markdown, x.text+"\r\n\r\n次段。\r\n")
		got := []Span{}
		for _, s := range p.Paragraphs[0].Sentences {
			got = append(got, s.Span)
		}
		if !slices.Equal(p.said()[:len(x.want)], x.want) || !slices.Equal(got, x.spans) || len(p.Paragraphs) != 2 {
			t.Fatal(name, p.said(), got, len(p.Paragraphs))
		}
	}
}

func TestSentenceEnds(t *testing.T) {
	for text, want := range map[string][]string{
		"系数为 0.21。见 v1.2 版。":                               {"系数为 0.21。", "见 v1.2 版。"},
		"See Fig. 2 (e.g. the slope). It holds.":           {"See Fig. 2 (e.g. the slope).", "It holds."},
		"As Lee et al. (2020) show, it is. J. Doe agrees.": {"As Lee et al. (2020) show, it is.", "J. Doe agrees."},
		"他说：“成立。”接着走。":                                     {"他说：“成立。”", "接着走。"},
		"结果（见附录。含表。）成立。余下。":                                {"结果（见附录。含表。）成立。", "余下。"},
		"Really?! Yes. etc. And more":                      {"Really?!", "Yes.", "etc.", "And more"},
		"没有结尾":                                             {"没有结尾"},
		"1. 编号后。":                                          {"1. 编号后。"},
		"p < .05. Next.":                                   {"p < .05.", "Next."},
	} {
		got := []string{}
		for _, s := range sentences(text) {
			got = append(got, cut(text, s))
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%q: %q", text, got)
		}
	}
}

func TestUnsafeFiles(t *testing.T) {
	bomb := strings.Repeat("0", mostPart+1)
	doc := func(inner string) string { return word("document", "<w:body>"+inner+"</w:body>") }
	for name, x := range map[string]struct {
		format string
		data   []byte
		want   string // the reason, or nothing for a file that cannot be read
	}{
		"not utf8":        {Markdown, []byte("\xff\xfe"), ""},
		"nul":             {Latex, []byte("a\x00b"), ""},
		"empty":           {Markdown, []byte(" \n\n"), "no_text"},
		"huge text":       {Markdown, bytes.Repeat([]byte("a"), mostText+1), "too_large"},
		"many paragraphs": {Markdown, bytes.Repeat([]byte("a\n\n"), mostParagraphs+1), "too_many_paragraphs"},
		"many sentences":  {Markdown, bytes.Repeat([]byte("甲。"), mostSentences+1), "too_many_sentences"},
		"not a zip":       {Docx, []byte("PK"), ""},
		"no document":     {Docx, zipped(t, [2]string{"a", "b"}), ""},
		"path outside":    {Docx, zipped(t, [2]string{"word/document.xml", doc(paragraphXML("甲"))}, [2]string{"../x", ""}), ""},
		"absolute path":   {Docx, zipped(t, [2]string{"word/document.xml", doc(paragraphXML("甲"))}, [2]string{"/x", ""}), ""},
		"backslash":       {Docx, zipped(t, [2]string{"word/document.xml", doc(paragraphXML("甲"))}, [2]string{`word\document.xml`, ""}), ""},
		"twice":           {Docx, zipped(t, [2]string{"word/document.xml", doc(paragraphXML("甲"))}, [2]string{"word/Document.xml", ""}), ""},
		"bomb":            {Docx, zipped(t, [2]string{"word/document.xml", bomb}), "too_large"},
		"doctype":         {Docx, zipped(t, [2]string{"word/document.xml", `<!DOCTYPE a [<!ENTITY x SYSTEM "file:///etc/hosts">]>` + doc(paragraphXML("甲&x;"))}), ""},
		"unknown entity":  {Docx, docx(t, paragraphXML("&x;"), ""), ""},
		"broken":          {Docx, docx(t, "<w:p>", ""), ""},
		"deep":            {Docx, docx(t, strings.Repeat("<w:sdt>", mostDepth)+paragraphXML("甲")+strings.Repeat("</w:sdt>", mostDepth), ""), "too_deep"},
		"deep in a skip":  {Docx, docx(t, paragraphXML("甲")+strings.Repeat("<w:del>", mostDepth)+strings.Repeat("</w:del>", mostDepth), ""), "too_deep"},
		"long tag":        {Docx, docx(t, "<w:p "+strings.Repeat(`a=">" `, 20000)+"></w:p>", ""), "too_large"},
		"many pictures":   {Docx, docx(t, paragraphXML("甲")+strings.Repeat("<w:drawing/>", mostParagraphs+1), ""), "too_large"},
		"many nodes":      {Docx, docx(t, "<w:p><w:r>"+strings.Repeat("<w:t/>", mostNodes+1)+"</w:r></w:p>", ""), "too_large"},
	} {
		began := spent(t)
		_, err := parse(x.format, x.data)
		var r *library.Refused
		if x.want == "" && !errors.Is(err, ErrFile) || x.want != "" && (!errors.As(err, &r) || r.Reasons[0] != x.want) {
			t.Errorf("%s: %v", name, err)
		}
		if took := spent(t) - began; took > 20*time.Second {
			t.Errorf("%s took %v", name, took)
		}
	}
	entries := make([][2]string, mostEntries+1)
	for i := range entries {
		entries[i] = [2]string{fmt.Sprint(i), ""}
	}
	_, err := parse(Docx, zipped(t, entries...))
	refused(t, err, "too_large")
	// The directory of this archive understates the size of the part.
	lying := zipped(t, [2]string{"word/document.xml", bomb})
	at := bytes.LastIndex(lying, []byte("PK\x01\x02")) + 24
	copy(lying[at:], []byte{10, 0, 0, 0})
	_, err = parse(Docx, lying)
	is(t, err, ErrFile)
	// And this one states a gigabyte.
	vast := zipped(t, [2]string{"word/document.xml", doc(paragraphXML("甲"))}, [2]string{"word/media/a.png", "a"})
	copy(vast[bytes.LastIndex(vast, []byte("PK\x01\x02"))+24:], []byte{0, 0, 0, 64})
	_, err = parse(Docx, vast)
	refused(t, err, "too_large")
}

// Files that repeat what is slow to read stay within a short time.
func TestSlowFiles(t *testing.T) {
	quick(t)
	const n = 400000
	for format, parts := range map[string][]string{
		Markdown: {"[^a]", "![a](", "<!--", "| a ", "> ", "(", "1 ", "百分之 5 ", "- a\n", "`"},
		Latex:    {`\footnote{`, `\begin{x}`, `\begin{verbatim}`, "{", "[", "a&", `\input `, `\section{a}`, "%\n", "$$", `\begin{tabular}`, `\item `, `\label{a}`},
	} {
		for _, x := range parts {
			began := spent(t)
			data := strings.Repeat(x, n/len(x))
			p, err := parse(format, []byte(data))
			var r *library.Refused
			if err != nil && !errors.As(err, &r) {
				t.Errorf("%q: %v", x, err)
			}
			for _, q := range p.Paragraphs {
				numbers(q.Text)
				apart(q.Text, "不")
			}
			if took := spent(t) - began; took > 8*time.Second {
				t.Errorf("%q took %v", x, took)
			}
		}
	}
}

// reads checks that every sentence stands in the base where its ranges say.
func (s *Structure) reads(base []byte) bool {
	for _, p := range s.Paragraphs {
		if fs.Hash([]byte(p.Text)) != p.SHA256 {
			return false
		}
		runes := []rune(p.Text)
		for _, x := range p.Sentences {
			var text []byte
			for _, r := range x.Base {
				if r[0] < 0 || r[1] < r[0] || r[1] > len(base) {
					return false
				}
				text = append(text, base[r[0]:r[1]]...)
			}
			if fs.Hash(text) != x.SHA256 || string(text) != string(runes[x.Span[0]:x.Span[1]]) {
				return false
			}
		}
	}
	return true
}

// A file can end anywhere, also behind a backslash or inside a command.
func TestTextThatBreaksOff(t *testing.T) {
	texts := map[string]string{
		Markdown: "# T\n\nA line.[^1]\n\n| a \\| b | c\\\\ |\n|---|---|\n| 1\\|2 | 3\\\n\n[^1]: note \\",
		Latex: `\begin{document}\section{A \textbf{b}} T.\footnote{x \begin{tabular}{l}a & b\\ \end{tabular}} \input name \def\x#1{y} ` +
			`\begin{table}\caption{c}\begin{tabular*}{3cm}{ll}a & d\\ \cmidrule(lr){1-2} e & f\end{tabular*}\end{table}\item[x] z \cmidrule(`,
	}
	for format, text := range texts {
		for i := range text {
			if p, err := parse(format, []byte(text[:i+1])); err == nil && !p.reads(p.base) {
				t.Errorf("%s %q: a sentence is not where it is said to be", format, text[:i+1])
			}
		}
	}
}

func TestMacrosNobodyKnows(t *testing.T) {
	p := read(t, Latex, `Text \foo{5} and \textbf{kept 7}.

\begin{tabular}{lll}Group & Estimate & Size \\ \multicolumn{2}{c}{both} & 30 \\ a & 0.2 & 9\end{tabular}`)
	equal(t, p.unread(t), []string{`foo \foo{5}`})
	all := numbers(p.said()[0])
	equal(t, []any{len(all), all[0].Text}, []any{1, "7"})
	for text, want := range map[string]string{
		"Kept 7 \\foo[opt,\nmore]{42} and 8.\n\nThen 9.":                             "7 8 9 | foo \\foo[opt,\nmore]{42}",
		"Kept 7 \\foo[" + strings.Repeat("x", 90) + "\n{42} and 8.\n\nThen 9.":       "7 9 | foo \\foo[" + strings.Repeat("x", 90) + "\n{42} and 8.",
		"Kept 7 \\foo[opt{42} and 8.\n\\begin{itemize}\\item Then 9.\\end{itemize}":  "7 9 | foo \\foo[opt{42} and 8.",
		"Kept 7 \\label[a,\n42]{x} and 8.\n\nThen 9.":                                "7 8 9 | ",
		"Kept 7.\n\\includegraphics[width=42,\nheight=43]{a.png}\n\nThen 9 [1,\n2].": "7 9 1 2 | ",
	} {
		q := read(t, Latex, text)
		got := []string{}
		for _, x := range q.Paragraphs {
			for _, n := range numbers(x.Text) {
				got = append(got, n.Text)
			}
		}
		equal(t, strings.Join(got, " ")+" | "+strings.Join(q.unread(t), ";"), want)
	}
	long := read(t, Latex, "Kept 7 \\foo["+strings.Repeat("x", 600)+"]{42} and 8.\n\nThen 9.")
	equal(t, []any{len(long.said()), len(numbers(long.said()[0])), len(long.Unparsed), len(numbers(long.said()[1]))}, []any{2, 1, 1, 1})
	where := map[string][2]int{}
	for _, c := range p.Tables[0].Cells {
		where[p.paragraph(c.Paragraph).Text] = [2]int{c.Row, c.Col}
	}
	equal(t, []any{where["30"], where["9"]}, []any{[2]int{1, 2}, [2]int{2, 2}})
}

func TestDocxAsAccepted(t *testing.T) {
	cellXML := func(properties, text string) string {
		return "<w:tc><w:tcPr>" + properties + "</w:tcPr>" + paragraphXML(text) + "</w:tc>"
	}
	p, got := again(t, paragraphXML("正文。")+tableXML(rowXML("", "a", "b", "c", "d"),
		"<w:tr>"+cellXML(`<w:gridSpan w:val="2"/><w:tcPrChange><w:tcPr><w:gridSpan w:val="3"/></w:tcPr></w:tcPrChange>`, "wide")+cellXML("", "x")+"</w:tr>",
		"<w:tr>"+cellXML("", "1")+cellXML("<w:cellDel/>", "gone")+cellXML("", "2")+"</w:tr>",
		`<w:tr><w:trPr><w:gridBefore w:val="1"/><w:trPrChange><w:trPr><w:gridBefore w:val="2"/></w:trPr></w:trPrChange></w:trPr>`+cellXML("", "y")+"</w:tr>"), "")
	equal(t, got[0][4:], []string{"1,0 wide", "1,2 x", "2,0 1", "2,1 2", "3,1 y"})
	last := p.Paragraphs[len(p.Paragraphs)-1].Sentences[0].Nodes[0]
	equal(t, last.Node, 10) // of all text nodes of the part
}

// A command that nobody knows can hold cells, or change the number beside it.
func TestTablesThatCannotBePlaced(t *testing.T) {
	table := func(row string) string {
		return "正文。\n\n\\begin{tabular}{lll}甲 & 乙 & 丙 \\\\ " + row + " \\\\ b & 0.3 & 8\\end{tabular}\n"
	}
	for row, partial := range map[string]bool{
		`a & 0.2 & 9`: false, `a & \textbf{0.2} & 9\sym{*}`: false, `\multicolumn{2}{c}{a 0.2} & 9`: false, `\multirow{2}{*}{a} & 0.2 & 9`: false, `\hline a & 0.2 & 9`: false,
		`\row{a}{0.2} & 9`: true, `\multicolumn{x}{c}{a} & 9`: true, `\multicolumn{2}{c} & 9`: true, `a \multicolumn{2}{c}{0.2} & 9`: true, `\input{rows} & 0.2 & 9`: true, `a & \mark 0.2 & 9`: true,
	} {
		p := read(t, Latex, table(row))
		equal(t, []any{row, p.Tables[0].Partial}, []any{row, partial})
		equal(t, slices.ContainsFunc(p.Unparsed, func(g Gap) bool { return g.What == "table_incomplete" }), partial)
		cells := slices.DeleteFunc(p.placed(), func(x spot) bool { return x.kind != CellText })
		equal(t, len(cells) == 0, partial)
		_, _, x := next(t, Latex, table(row), "新的一句。\n\n"+table(row))
		equal(t, []bool{x.Partial, slices.ContainsFunc(x.Deleted, func(string) bool { return true })}, []bool{partial, partial})
	}
	merged := func(properties string) Structure {
		p, _ := again(t, paragraphXML("正文。")+tableXML(rowXML("", "a", "b"), "<w:tr><w:tc><w:tcPr>"+properties+"</w:tcPr>"+paragraphXML("0.2")+"</w:tc><w:tc>"+paragraphXML("x")+"</w:tc></w:tr>"), "")
		return p.Structure
	}
	for properties, partial := range map[string]bool{"": false, `<w:gridSpan w:val="2"/>`: false, `<w:gridSpan w:val="two"/>`: true, `<w:gridSpan w:val="-1"/>`: true, `<w:cellMerge w:vMerge="rest"/>`: true, `<w:cellIns/>`: false} {
		equal(t, []any{properties, merged(properties).Tables[0].Partial}, []any{properties, partial})
	}
}
