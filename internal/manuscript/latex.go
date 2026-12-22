package manuscript

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Commands whose argument is no text of the paper, or that would bring in
// something that is not in the file. Nothing is expanded and nothing is opened.
var (
	texSections = map[string]int{"part": 1, "chapter": 1, "section": 1, "subsection": 2, "subsubsection": 3, "paragraph": 4, "subparagraph": 5}
	texForeign  = []string{"input", "include", "includeonly", "import", "subimport", "subfile", "usepackage", "RequirePackage", "documentclass", "bibliography", "addbibresource",
		"newcommand", "renewcommand", "providecommand", "newenvironment", "renewenvironment", "DeclareMathOperator", "NewDocumentCommand", "def", "gdef", "edef", "xdef", "let",
		"csname", "openin", "openout", "read", "write", "immediate", "catcode", "lstinputlisting", "verbatiminput", "footnotetext", "special", "directlua"}
	texSilent = []string{"title", "author", "date", "label", "bibliographystyle", "pagestyle", "thispagestyle", "vspace", "hspace", "setlength", "setcounter", "thanks", "keywords",
		"centering", "noindent", "maketitle", "newpage", "clearpage", "tableofcontents", "bigskip", "medskip", "smallskip", "hline", "toprule", "midrule", "bottomrule", "cline", "cmidrule",
		"small", "footnotesize", "scriptsize", "normalsize", "large", "raggedright", "includegraphics", "footnotemark"}
	texMath   = []string{"equation", "align", "gather", "multline", "eqnarray", "displaymath", "math", "alignat", "flalign"}
	texBare   = []string{"verbatim", "lstlisting", "minted", "comment", "tikzpicture", "filecontents", "thebibliography", "algorithm", "algorithmic"}
	texTables = []string{"table", "longtable", "sidewaystable", "threeparttable"}
	texGrids  = []string{"tabular", "tabularx", "tabulary", "array", "longtable"}
)

// latex reads a LaTeX text in one pass.
type latex struct {
	*draft
	s        string
	match    []int32 // the end of every group, by its brace or bracket
	at, end  int
	now      block
	size     int // code points of now
	from     int // the first byte that now does not have yet
	figure   int
	table    int
	notes    []block // of the paragraph that is being read
	appendix bool
}

func readLatex(s string) *draft {
	r := &latex{draft: &draft{}, s: s, match: groups(s), end: len(s)}
	r.at = len(s) - len(strings.TrimPrefix(s, "\ufeff"))
	if n := strings.Index(s, `\begin{document}`); n >= 0 {
		r.preamble(r.at, n)
		r.at = n + len(`\begin{document}`)
		if n = strings.LastIndex(s, `\end{document}`); n >= r.at {
			r.end = n
		}
	}
	r.start(Text)
	for r.at < r.end {
		r.step()
	}
	r.flush(Text)
	return r.draft
}

// groups finds the end of each {group} and [option].
func groups(s string) []int32 {
	out, open := make([]int32, len(s)+1), []int32{}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '%':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case '{':
			open = append(open, int32(i))
		case '}':
			if n := len(open) - 1; n >= 0 {
				out[open[n]], open = int32(i), open[:n]
			}
		case '[':
			if n := strings.IndexAny(s[i+1:min(len(s), i+500)], "]\n"); n >= 0 && s[i+1+n] == ']' {
				out[i] = int32(i + 1 + n)
			}
		}
	}
	return out
}

func (r *latex) preamble(from, to int) {
	for at := from; at < to; {
		n := strings.IndexByte(r.s[at:to], '\\')
		if n < 0 {
			return
		}
		at += n
		name, next := r.command(at)
		if slices.Contains(texForeign, name) {
			next = r.arguments(next, 4, true)
			r.gap(name, r.s[at:next], Range{at, next})
		}
		at = max(next, at+1)
	}
}

// command reads the name after a backslash and tells where it ends.
func (r *latex) command(at int) (string, int) {
	i := at + 1
	for i < len(r.s) && (r.s[i] >= 'a' && r.s[i] <= 'z' || r.s[i] >= 'A' && r.s[i] <= 'Z') {
		i++
	}
	if i == at+1 {
		if i < len(r.s) {
			_, n := utf8.DecodeRuneInString(r.s[i:])
			i += n
		}
		return r.s[at+1 : i], i
	}
	name := r.s[at+1 : i]
	if i < len(r.s) && r.s[i] == '*' {
		i++
	}
	return name, i
}

// arguments passes over at most n arguments.
func (r *latex) arguments(at, n int, names bool) int {
	for ; n > 0; n-- {
		i := at
		for i < len(r.s) && (r.s[i] == ' ' || r.s[i] == '\t') {
			i++
		}
		// \def\name and \let\name name a command first.
		if names && i < len(r.s) && r.s[i] == '\\' && at == i {
			if _, i = r.command(i); i > at {
				at = i
				continue
			}
		}
		end := r.group(i)
		if end == 0 || end >= r.end && at < r.end {
			break
		}
		at = end + 1
	}
	return at
}

// argument finds the next {group}, after any options.
func (r *latex) argument(at int) (from, to, next int, ok bool) {
	for at < len(r.s) {
		switch c := r.s[at]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			at++
		case c == '[' && r.group(at) > 0:
			at = r.group(at) + 1
		case c == '{' && r.group(at) > 0 && r.group(at) < r.end:
			return at + 1, r.group(at), r.group(at) + 1, true
		default:
			return 0, 0, at, false
		}
	}
	return 0, 0, at, false
}

func (r *latex) start(kind string) { r.now, r.size, r.from = block{kind: kind}, 0, r.at }

// take adds the text up to a place, and goes on after it.
func (r *latex) take(to, next int) {
	if r.from < to {
		r.now.add(piece{text: r.s[r.from:to], base: r.from})
		r.size += utf8.RuneCountInString(r.s[r.from:to])
	}
	r.at, r.from = next, next
}

func (r *latex) flush(next string) {
	r.take(r.at, r.at)
	if len(r.now.pieces) > 0 {
		r.push(r.now)
	}
	for _, b := range r.notes {
		r.push(b)
	}
	r.notes = nil
	r.start(next)
}

// skip leaves something out of the text and closes the paragraph first when the
// thing stands for itself.
func (r *latex) skip(what string, next int, closes bool) {
	at := r.at
	r.take(at, next)
	if closes {
		r.flush(Text)
	}
	if what != "" {
		r.gap(what, r.s[at:next], Range{at, next})
	}
}

// plain makes a block of a part of the file, without its comments.
func (r *latex) plain(kind string, from, to int) block {
	b := block{kind: kind}
	for from < to {
		n := strings.IndexByte(r.s[from:to], '%')
		for n > 0 && r.s[from+n-1] == '\\' {
			more := strings.IndexByte(r.s[from+n+1:to], '%')
			if more < 0 {
				n = -1
				break
			}
			n += more + 1
		}
		if n < 0 {
			b.add(piece{text: r.s[from:to], base: from})
			break
		}
		b.add(piece{text: r.s[from : from+n], base: from})
		from = r.afterComment(from + n)
	}
	return b
}

func (r *latex) afterComment(at int) int {
	n := strings.IndexByte(r.s[at:], '\n')
	if n < 0 {
		return len(r.s)
	}
	at += n + 1
	for at < len(r.s) && (r.s[at] == ' ' || r.s[at] == '\t') {
		at++
	}
	return at
}

func (r *latex) step() {
	n := strings.IndexAny(r.s[r.at:r.end], "\\%\n\r$")
	if n < 0 {
		r.at = r.end
		return
	}
	r.at += n
	switch r.s[r.at] {
	case '%':
		r.take(r.at, min(r.end, r.afterComment(r.at)))
	case '$':
		if strings.HasPrefix(r.s[r.at:], "$$") {
			r.until("math", "$$", 2)
		} else {
			r.at++
		}
	case '\\':
		r.macro()
	default: // an empty line ends the paragraph
		i, breaks := r.at, 0
		for i < r.end && strings.IndexByte(" \t\r\n", r.s[i]) >= 0 {
			if r.s[i] == '\n' || r.s[i] == '\r' && !strings.HasPrefix(r.s[i:], "\r\n") {
				breaks++
			}
			i++
		}
		if breaks > 1 {
			r.take(r.at, i)
			r.flush(Text)
		} else {
			r.at = i
		}
	}
}

// until leaves out everything up to a mark, or the rest when there is none.
func (r *latex) until(what, close string, open int) {
	next := r.end
	if n := strings.Index(r.s[r.at+open:r.end], close); n >= 0 {
		next = r.at + open + n + len(close)
	}
	r.skip(what, next, true)
}

func (r *latex) macro() {
	name, next := r.command(r.at)
	next = min(next, r.end)
	switch {
	case name == "[":
		r.until("math", `\]`, 2)
	case name == "par":
		r.skip("", next, true)
	case name == "appendix":
		r.appendix = true
		r.skip("", next, true)
	case texSections[name] > 0:
		from, to, after, ok := r.argument(next)
		if !ok {
			r.skip("unclosed", next, true)
			return
		}
		r.skip("", after, true)
		b := r.plain(heading, from, to)
		if b.level = texSections[name]; r.appendix {
			b.label = "appendix"
		}
		r.push(b)
	case name == "footnote":
		from, to, after, ok := r.argument(next)
		if !ok {
			r.skip("unclosed", next, false)
			return
		}
		r.take(r.at, after)
		b := r.plain(Note, from, to)
		b.label = strconv.Itoa(from)
		r.now.marks, r.notes = append(r.now.marks, mark{b.label, r.size}), append(r.notes, b)
	case name == "item":
		if end := r.group(next); end > 0 && end < r.end {
			next = end + 1
		}
		r.skip("", next, true)
		r.start(Item)
	case name == "caption":
		from, to, after, ok := r.argument(next)
		if !ok || r.figure == 0 && r.table == 0 {
			r.skip("caption", next, false)
			return
		}
		r.skip("", after, true)
		b := r.plain(Caption, from, to)
		b.owner, b.table = r.figure, r.table
		r.push(b)
	case name == "begin":
		r.begin(next)
	case name == "end":
		_, _, after, ok := r.argument(next)
		if env := r.environment(next); slices.Contains(texTables, env) {
			r.table = 0
		} else if env == "figure" || env == "wrapfigure" {
			r.figure = 0
		}
		if !ok {
			after = next
		}
		r.skip("", after, true)
		if ok && r.environment(next) == "abstract" {
			r.push(block{kind: heading})
		}
	case slices.Contains(texForeign, name):
		after := min(r.end, r.arguments(next, 4, true))
		r.skip(name, after, false)
	case slices.Contains(texSilent, name):
		from, to, _, ok := r.argument(next)
		if ok && name == "label" {
			r.name(r.s[from:to])
		} else if ok && name == "includegraphics" && r.figure > 0 {
			f := &r.figures[r.figure-1]
			f.File = strings.TrimPrefix(f.File+" "+r.s[from:to], " ")
		} else if ok && name == "includegraphics" {
			r.draft.figure(r.s[from:to], "")
		}
		r.skip("", min(r.end, r.arguments(next, 3, false)), false)
	default:
		r.at = next // stays in the text as it is written
	}
}

// name gives the label of a table or a figure.
func (r *latex) name(label string) {
	if r.figure > 0 && r.figures[r.figure-1].Label == "" {
		r.figures[r.figure-1].Label = label
	} else if r.table > 0 && r.tables[r.table-1].Label == "" {
		r.tables[r.table-1].Label = label
	}
}

// group finds the end of the group that begins at a place, or nothing.
func (r *latex) group(at int) int {
	if at >= len(r.s) {
		return 0
	}
	return int(r.match[at])
}

// environment reads a name without its star.
func (r *latex) environment(at int) string {
	from, to, _, ok := r.argument(at)
	if !ok {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSpace(r.s[from:to]), "*")
}

func (r *latex) begin(at int) {
	from, to, next, ok := r.argument(at)
	if !ok {
		r.skip("unclosed", at, false)
		return
	}
	env := r.environment(at)
	switch {
	case slices.Contains(texMath, env), slices.Contains(texBare, env):
		r.until(env, `\end{`+r.s[from:to]+`}`, next-r.at)
		return
	case env == "abstract":
		r.skip("", next, true)
		r.push(block{kind: heading, level: 1, pieces: []piece{{text: r.s[from:to], base: from}}})
		return
	case env == "figure" || env == "wrapfigure":
		r.skip("", next, true)
		r.figure = r.draft.figure("", "")
	case slices.Contains(texTables, env) && r.table == 0:
		r.skip("", next, true)
		r.table = r.draft.table("")
	default:
		r.skip("", next, true)
	}
	if slices.Contains(texGrids, env) {
		end := r.end
		if n := strings.Index(r.s[r.at:r.end], `\end{`+r.s[from:to]+`}`); n >= 0 {
			end = r.at + n
		}
		r.grid(end)
	}
	r.skip("", min(r.end, max(r.at, r.options(r.at))), false)
}

// options passes over what stands right behind \begin{...}.
func (r *latex) options(at int) int {
	for r.group(at) > 0 && r.s[at] == '[' {
		at = r.group(at) + 1
	}
	return at
}

// grid reads the cells of a tabular up to end.
func (r *latex) grid(end int) {
	n := r.table
	if n == 0 {
		n = r.draft.table("")
	}
	at := r.at
	for r.group(at) > 0 && r.group(at) < end { // the columns, with their options
		at = r.group(at) + 1
	}
	row, col, from := 0, 0, at
	used := false
	cell := func(to int) {
		b := r.plain(CellText, from, to)
		b.table, b.row, b.col = n, row, col
		if text := b.text(); strings.TrimSpace(text) != "" {
			b.pieces = r.unruled(b.pieces)
		}
		if b.trim(); len(b.pieces) > 0 {
			r.push(b)
			used = true
		}
	}
	for at < end {
		switch c := r.s[at]; {
		case c == '{' && r.group(at) > 0:
			at = min(end, r.group(at)+1)
		case c == '%':
			at = min(end, r.afterComment(at))
		case c == '&':
			cell(at)
			at, col = at+1, col+1
			from = at
		case strings.HasPrefix(r.s[at:end], `\\`):
			cell(at)
			if at += 2; r.group(at) > 0 && r.s[at] == '[' {
				at = r.group(at) + 1
			}
			if from, col = at, 0; used {
				row++
			}
			used = false
		case c == '\\':
			_, at = r.command(at)
			at = min(at, end)
		default:
			at++
		}
	}
	cell(end)
	r.at, r.from = end, end
}

// unruled takes the lines between rows away from the front of a cell.
func (r *latex) unruled(list []piece) []piece {
	for len(list) > 0 {
		p := list[0]
		text := strings.TrimLeft(p.text, " \t\r\n")
		at := p.base + len(p.text) - len(text)
		if text == "" {
			list = list[1:]
			continue
		}
		if text[0] != '\\' {
			break
		}
		name, next := r.command(at)
		if !slices.Contains([]string{"hline", "toprule", "midrule", "bottomrule", "cline", "cmidrule", "addlinespace"}, name) {
			break
		}
		if next < len(r.s) && r.s[next] == '(' {
			if n := strings.IndexByte(r.s[next:], ')'); n >= 0 {
				next += n + 1
			}
		}
		if end := r.group(next); end > 0 {
			next = end + 1
		}
		cut := min(len(p.text), next-p.base)
		list[0] = piece{text: p.text[cut:], base: p.base + cut}
	}
	return list
}
