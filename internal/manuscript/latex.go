package manuscript

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Commands that are no text of the paper, or that would bring in something that
// is not in the file, with the number of their arguments. Nothing is expanded and
// nothing is opened.
var (
	texSections = map[string]int{"part": 1, "chapter": 1, "section": 1, "subsection": 2, "subsubsection": 3, "paragraph": 4, "subparagraph": 5}
	texForeign  = map[string]int{"input": 1, "include": 1, "includeonly": 1, "import": 2, "subimport": 2, "subfile": 1, "usepackage": 1, "RequirePackage": 1, "documentclass": 1, "bibliography": 1,
		"addbibresource": 1, "newcommand": 2, "renewcommand": 2, "providecommand": 2, "newenvironment": 3, "renewenvironment": 3, "DeclareMathOperator": 2, "NewDocumentCommand": 3,
		"def": 2, "gdef": 2, "edef": 2, "xdef": 2, "let": 2, "csname": 0, "openin": 1, "openout": 1, "read": 1, "write": 1, "immediate": 0, "catcode": 0, "lstinputlisting": 1,
		"verbatiminput": 1, "footnotetext": 1, "special": 1, "directlua": 1, "title": 1, "author": 1, "date": 1, "thanks": 1, "keywords": 1}
	texSilent = map[string]int{"label": 1, "bibliographystyle": 1, "pagestyle": 1, "thispagestyle": 1, "vspace": 1, "hspace": 1, "setlength": 2, "setcounter": 2, "includegraphics": 1,
		"cline": 1, "cmidrule": 1, "addlinespace": 0, "footnotemark": 0, "centering": 0, "noindent": 0, "maketitle": 0, "newpage": 0, "clearpage": 0, "tableofcontents": 0,
		"bigskip": 0, "medskip": 0, "smallskip": 0, "hline": 0, "toprule": 0, "midrule": 0, "bottomrule": 0,
		"small": 0, "footnotesize": 0, "scriptsize": 0, "normalsize": 0, "large": 0, "raggedright": 0}
	texMath   = []string{"equation", "align", "gather", "multline", "eqnarray", "displaymath", "math", "alignat", "flalign"}
	texBare   = []string{"verbatim", "lstlisting", "minted", "comment", "tikzpicture", "filecontents", "thebibliography", "algorithm", "algorithmic"}
	texTables = []string{"table", "longtable", "sidewaystable", "threeparttable"}
	texGrids  = map[string]int{"tabular": 1, "tabular*": 2, "tabularx": 2, "tabulary": 2, "array": 1, "longtable": 1, "longtable*": 1}
)

// deepest is how far one part of a text is read inside another.
const deepest = 20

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
	inside   int     // how many parts are open around this one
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
		if n, foreign := texForeign[name]; foreign {
			next = r.arguments(next, n, true)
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

// arguments passes over at most n arguments and the options before them. For
// \def\name and \let\name a command is one too.
func (r *latex) arguments(at, n int, names bool) int {
	for ; n > 0; n-- {
		i := at
		for names && i+1 < r.end && r.s[i] == '#' {
			i += 2
		}
		if names && i < r.end && r.s[i] == '\\' {
			_, at = r.command(i)
			continue
		}
		_, _, next, ok := r.argument(i)
		if !ok {
			break
		}
		at = next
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
	if r.inside > 0 {
		return // a part is one block, whatever is in it
	}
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

// part reads a title, a footnote or a cell in the way of the running text, but
// as one block.
func (r *latex) part(kind string, from, to int) block {
	if r.inside == deepest {
		r.gap("too_deep", r.s[from:to], Range{from, to})
		return block{kind: kind}
	}
	at, end, now, size, start := r.at, r.end, r.now, r.size, r.from
	r.at, r.end, r.inside = from, to, r.inside+1
	r.start(kind)
	for r.at < r.end {
		r.step()
	}
	r.take(to, to)
	b := r.now
	r.at, r.end, r.now, r.size, r.from, r.inside = at, end, now, size, start, r.inside-1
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
		if breaks > 1 && r.inside == 0 {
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
	count, foreign := texForeign[name]
	plain, silent := texSilent[name]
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
		b := r.part(heading, from, to)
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
		b := r.part(Note, from, to)
		b.label = strconv.Itoa(from)
		r.now.marks, r.notes = append(r.now.marks, mark{b.label, r.size}), append(r.notes, b)
	case name == "item":
		if end := r.group(next); end > 0 && end < r.end && r.s[next] == '[' {
			next = end + 1
			r.gap("item_label", r.s[r.at:next], Range{r.at, next})
		}
		r.skip("", next, true)
		if r.inside == 0 {
			r.start(Item)
		}
	case name == "caption":
		from, to, after, ok := r.argument(next)
		if !ok || r.figure == 0 && r.table == 0 {
			r.skip("caption", next, false)
			return
		}
		r.skip("", after, true)
		b := r.part(Caption, from, to)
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
	case foreign:
		after := min(r.end, r.arguments(next, count, true))
		if after == next && name == "input" { // \input name
			after = next + len(r.s[next:r.end]) - len(strings.TrimLeft(r.s[next:r.end], " \t"))
			for after < r.end && strings.IndexByte(" \t\r\n\\{}%&", r.s[after]) < 0 {
				after++
			}
		}
		r.skip(name, after, false)
	case silent:
		if name == "cmidrule" && strings.HasPrefix(r.s[next:r.end], "(") {
			next += strings.IndexByte(r.s[next:r.end], ')') + 1
		}
		from, to, _, ok := r.argument(next)
		if ok && name == "label" {
			r.name(r.s[from:to])
		} else if ok && name == "includegraphics" && r.figure > 0 {
			f := &r.figures[r.figure-1]
			f.File = strings.TrimPrefix(f.File+" "+r.s[from:to], " ")
		} else if ok && name == "includegraphics" {
			r.draft.figure(r.s[from:to], "")
		}
		if plain == 0 && one(name, "addlinespace", "footnotemark") {
			next = r.options(next)
		}
		r.skip("", min(r.end, r.arguments(next, plain, false)), false)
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
	env, exact := r.environment(at), strings.TrimSpace(r.s[from:to])
	columns, grid := texGrids[exact]
	close := `\end{` + r.s[from:to] + `}`
	switch {
	case grid && r.inside > 0: // the table that it stands in has no cells for it
		r.skip(env, min(r.end, r.closing(r.s[from:to], next)+len(close)), false)
		return
	case slices.Contains(texMath, env), slices.Contains(texBare, env):
		r.until(env, close, next-r.at)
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
	if grid {
		r.at = r.arguments(r.at, columns, false)
		r.grid(r.closing(r.s[from:to], r.at))
	}
	r.skip("", min(r.end, max(r.at, r.options(r.at))), false)
}

// closing finds the end of an environment that was begun before a place.
func (r *latex) closing(env string, from int) int {
	open, close := `\begin{`+env+`}`, `\end{`+env+`}`
	for depth := 1; ; {
		n := strings.Index(r.s[from:r.end], close)
		if n < 0 {
			return r.end
		}
		if depth += strings.Count(r.s[from:from+n], open) - 1; depth == 0 {
			return from + n
		}
		from += n + len(close)
	}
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
	row, col, from := 0, 0, at
	used := false
	cell := func(to int) {
		b := r.part(CellText, from, to)
		b.table, b.row, b.col = n, row, col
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
			name, next := r.command(at)
			if from, to, after, ok := r.argument(next); ok && name == "begin" {
				next = r.closing(r.s[from:to], after)
			}
			at = min(next, end)
		default:
			at++
		}
	}
	cell(end)
	r.at, r.from = end, end
}
