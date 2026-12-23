package manuscript

import (
	"regexp"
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
		"bigskip": 0, "medskip": 0, "smallskip": 0, "hline": 0, "endhead": 0, "endfirsthead": 0, "endfoot": 0, "endlastfoot": 0, "toprule": 0, "midrule": 0, "bottomrule": 0,
		"small": 0, "footnotesize": 0, "scriptsize": 0, "normalsize": 0, "large": 0, "raggedright": 0}
	texMath   = []string{"equation", "align", "gather", "multline", "eqnarray", "displaymath", "math", "alignat", "flalign"}
	texBare   = []string{"verbatim", "lstlisting", "minted", "comment", "tikzpicture", "filecontents", "thebibliography", "algorithm", "algorithmic"}
	texTables = []string{"table", "longtable", "sidewaystable", "threeparttable"}
	texGrids  = map[string]int{"tabular": 1, "tabular*": 2, "tabularx": 2, "tabulary": 2, "array": 1, "longtable": 1, "longtable*": 1}
)

// texKnown are the commands that leave what they are given as it is, or are signs.
// Any other one can stand for anything, a number or a column too.
var texKnown = known(`textbf textit emph texttt textsc textrm textsf textsl textup textmd textnormal underline mbox hbox fbox text ensuremath textsuperscript textsubscript
	ref autoref cref Cref eqref pageref nameref vref cite citep citet citealp citealt citeauthor citeyear citeyearpar parencite textcite footcite autocite nocite url href
	and ldots dots cdots textendash textemdash textbackslash textasciitilde textless textgreater textpercent LaTeX TeX S P quad qquad enspace thinspace newline linebreak nolinebreak
	pagebreak bf it rm tt sc em bfseries itshape upshape mdseries rmfamily sffamily ttfamily scshape normalfont hfill hfil vfill left right big Big bigg Bigg bigl bigr Bigl Bigr
	sym tnote makecell shortstack protect relax indent i j l o c v u H k b d r t
	alpha beta gamma delta epsilon varepsilon zeta eta theta vartheta iota kappa lambda mu nu xi pi rho sigma tau upsilon phi varphi chi psi omega
	Gamma Delta Theta Lambda Xi Pi Sigma Upsilon Phi Psi Omega le leq ge geq lt gt ne neq approx sim simeq equiv cong propto times cdot div pm mp ast star circ bullet
	in notin subset subseteq cup cap land lor forall exists to rightarrow leftarrow Rightarrow Leftarrow leftrightarrow mapsto infty partial nabla sum prod int hat widehat bar overline
	tilde widetilde vec dot ddot mathrm mathbf mathit mathsf mathcal mathbb mathtt boldsymbol bm operatorname log ln exp min max sup inf lim Pr det dim arg sin cos tan mid vert Vert
	lvert rvert langle rangle ell prime dagger ddagger displaystyle textstyle scriptstyle limits nolimits perp parallel ll gg`)

func known(names string) map[string]bool {
	out := map[string]bool{}
	for _, name := range strings.Fields(names) {
		out[name] = true
	}
	return out
}

// strange finds the commands of a text that nobody here knows, each with all that
// is given to it, in bytes. What they stand for cannot be told.
func strange(text string) []Range {
	out := []Range{}
	for at := 0; ; {
		n := strings.IndexByte(text[at:], '\\')
		if n < 0 {
			return out
		}
		at += n
		end := at + 1
		for end < len(text) && (text[end]|0x20 >= 'a' && text[end]|0x20 <= 'z') {
			end++
		}
		name := text[at+1 : end]
		if name == "" {
			at = min(len(text), at+2)
			continue
		}
		if !texKnown[name] {
			end = given(text, end)
			out = append(out, Range{at, end})
		}
		at = end
	}
}

// given passes over the groups and the options that follow a command.
func given(text string, at int) int {
	if at < len(text) && text[at] == '*' {
		at++
	}
	for {
		i := at
		for i < len(text) && strings.IndexByte(" \t\r\n", text[i]) >= 0 {
			i++
		}
		if i == len(text) || strings.Count(text[at:i], "\n") > 1 {
			return at
		}
		switch text[i] {
		case '[':
			n := option(text, i)
			if n < 0 { // nobody can tell what else belongs to it
				if at = len(text); breaking.MatchString(text[i:]) {
					at = i + breaking.FindStringIndex(text[i:])[0]
				}
				return i + len(strings.TrimRight(text[i:at], " \t\r\n"))
			}
			at = n + 1
		case '{':
			depth := 0
			for at = i; at < len(text); at++ {
				if c := text[at]; c == '\\' {
					at++
				} else if c == '{' {
					depth++
				} else if c == '}' {
					if depth--; depth == 0 {
						break
					}
				}
			}
			at = min(len(text), at+1)
		default:
			return at
		}
	}
}

// breaking ends a paragraph, whatever is still open in it.
var breaking = regexp.MustCompile(`\n[ \t\r]*\n|\\(?:begin|end|item|par|part|chapter|(?:sub)*section|(?:sub)?paragraph)\b`)

// option finds the end of the [option] that begins at a place, if it ends soon and
// in the same paragraph.
func option(s string, at int) int {
	deep, blank := 0, false
	for i := at + 1; i < min(len(s), at+500); i++ {
		switch c := s[i]; {
		case c == '\\':
			i++
		case c == '{':
			deep++
		case c == '}' && deep == 0:
			return -1
		case c == '}':
			deep--
		case c == ']' && deep == 0:
			return i
		case c == '\n' && blank:
			return -1
		}
		blank = i < len(s) && (s[i] == '\n' || blank && strings.IndexByte(" \t\r", s[i]) >= 0)
	}
	return -1
}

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
	cells    int     // the table whose cells are being read
	wide     int     // the columns that the cell takes besides its first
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
			out[i] = int32(max(0, option(s, i)))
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
	if r.cells > 0 && (foreign || len(strange(r.s[r.at:next])) > 0 && !silent && !one(name, "footnote", "caption", "begin", "end", "par", "multicolumn", "multirow")) {
		r.tables[r.cells-1].Partial = true // it can hold columns or rows
	}
	switch {
	case r.cells > 0 && one(name, "multicolumn", "multirow"):
		r.spanned(name, next)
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
	default: // stays in the text as it is written
		if r.at = next; len(name) > 0 && !texKnown[name] && name[0]|0x20 >= 'a' && name[0]|0x20 <= 'z' {
			r.at = given(r.s[:r.end], next)
		}
	}
}

// spanned reads what stands in a cell that is wider or higher than one place.
func (r *latex) spanned(name string, at int) {
	first, last, next, ok := r.argument(at)
	_, _, next, second := r.argument(next)
	from, to, next, third := r.argument(next)
	if !ok || !second || !third {
		r.tables[r.cells-1].Partial = true
		r.skip("unclosed", at, false)
		return
	}
	if name == "multicolumn" {
		n, err := strconv.Atoi(strings.TrimSpace(r.s[first:last]))
		if err != nil || n < 1 || n > 1000 || strings.TrimSpace(r.now.text()+r.s[r.from:r.at]) != "" {
			r.tables[r.cells-1].Partial = true
		} else {
			r.wide += n - 1
		}
	}
	r.take(r.at, next)
	b := r.part(CellText, from, to)
	for _, m := range b.marks {
		r.now.marks = append(r.now.marks, mark{m.label, r.size + m.at})
	}
	r.now.pieces = append(r.now.pieces, b.pieces...)
	r.size += utf8.RuneCountInString(b.text())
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
	r.cells = n
	defer func() { r.cells = 0 }()
	at := r.at
	row, col, from := 0, 0, at
	used := false
	cell := func(to int) {
		r.wide = 0
		b := r.part(CellText, from, to)
		b.table, b.row, b.col = n, row, col
		col += r.wide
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
