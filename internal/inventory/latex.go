package inventory

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	tabulars = strings.Fields("tabular tabular* tabularx tabulary longtable")
	// rules stand between two rows. The number says how many groups each takes.
	rules = map[string]int{"hline": 0, "toprule": 0, "midrule": 0, "bottomrule": 0, "addlinespace": 0, "endhead": 0, "endfirsthead": 0, "endfoot": 0, "endlastfoot": 0,
		"cline": 1, "cmidrule": 1, "hhline": 1, "Xhline": 1, "noalign": 1, "rowcolor": 1, "caption": 1, "label": 1, "specialrule": 3}
	options  = strings.Fields("toprule midrule bottomrule addlinespace cmidrule rowcolor caption") // these take square or round brackets
	dropped  = strings.Fields("phantom hphantom vphantom hspace vspace cellcolor color textcolor label footnote footnotemark tnote")
	switches = strings.Fields("centering raggedright raggedleft small footnotesize scriptsize tiny normalsize bfseries itshape rmfamily boldmath displaystyle textstyle")
	wrappers = strings.Fields("textbf textit textrm textsf texttt textsc textnormal emph text mathrm mathbf mathit mbox num ensuremath underline sym textsuperscript boldsymbol bm")
	signs    = map[string]string{"&": "&", "%": "%", "_": "_", "$": "$", "#": "#", "{": "{", "}": "}", ",": "\u2009", ";": " ", ":": " ", " ": " ", "!": "", "/": "", "-": "",
		"star": "*", "ast": "*", "textasteriskcentered": "*", "dagger": "†", "ddagger": "‡", "dag": "†", "ddag": "‡", "textdagger": "†", "textdaggerdbl": "‡",
		"quad": " ", "qquad": " ", "times": "×", "textminus": "−", "textendash": "–", "ldots": "…", "dots": "…", "checkmark": "✓"}
	// What a column puts between or around its cells is part of what is seen.
	// Only spaces and formats leave the cells as they are written.
	columnText = regexp.MustCompile(`[@!<>]\s*\{`)
	columnOnly = regexp.MustCompile(`^(?:\s|\$|\\(?:hspace|hskip|extracolsep|kern)\*?\s*(?:\{[^{}]*\}|\\[a-z]+|[0-9.]+(?:pt|em|cm|mm|ex))?|\\(?:fill|centering|raggedleft|raggedright|arraybackslash|bfseries|itshape|small|footnotesize|tabcolsep|quad|,|;|:|!))*$`)
)

var command = regexp.MustCompile(`\\([a-zA-Z]+)`)

// tex reads LaTeX source. It knows a fixed list of commands and expands nothing,
// so a cell with any other command is unclear.
type tex struct {
	src   string
	left  *int
	other map[string]bool // commands that the file defines itself
}

var (
	definitions = regexp.MustCompile(`\\(?:(?:re)?newcommand|providecommand|DeclareMathOperator|DeclareRobustCommand|def|gdef|edef|let)\*?\s*\{?\s*\\([a-zA-Z]+)`)
	// The one definition that is known. Programs that export tables write it.
	superscript = regexp.MustCompile(`\\def\\sym#1\{\\ifmmode\^\{#1\}\\else\\\(\^\{#1\}\\\)\\fi\}`)
	// Behind one of these it is not known what is printed at all.
	unprinted = regexp.MustCompile(`\\(?:if(?:f[a-zA-Z]+|[a-eg-zA-Z][a-zA-Z]*)?\b|endinput|begin\s*\{(?:comment|verbatim|lstlisting|filecontents)\*?\}|end\s*\{document\})`)
	rewriting = regexp.MustCompile(`\\(?:if(?:f[a-zA-Z]+|[a-eg-zA-Z][a-zA-Z]*)?|else|fi|input|include|def|let|catcode|(?:re)?newcommand)\b`)
)

func parseLaTeX(raw []byte, left int) ([]*Table, error) {
	x := tex{superscript.ReplaceAllStringFunc(uncommented(string(raw)), blanks), &left, map[string]bool{}}
	for _, m := range definitions.FindAllStringSubmatch(x.src, -1) {
		x.other[m[1]] = true
	}
	from := len(x.src)
	if at := unprinted.FindStringIndex(x.src); at != nil {
		from = at[0]
	}
	var out []*Table
	var places [][2]int
	for i := 0; ; {
		k := strings.Index(x.src[i:], `\begin{`)
		if k < 0 {
			if len(out) <= mostTables {
				floats := x.floats()
				for n, t := range out {
					t.beside = x.around(floats, places, n, from)
				}
			}
			return out, nil
		}
		i += k + len(`\begin{`)
		name, _, ok := strings.Cut(x.src[i:min(i+20, len(x.src))], "}")
		if !ok || !slices.Contains(tabulars, name) {
			continue
		}
		t, end, err := x.tabular(name, i+len(name)+1)
		if err != nil {
			return nil, err
		}
		if i > from || rewriting.MatchString(x.src[i:end]) {
			t.doubt()
		}
		out, places, i = append(out, t), append(places, [2]int{i - len(`\begin{`), min(end+len(name)+2, len(x.src))}), end
	}
}

const mostTables = 200 // of a file whose notes are looked for

var (
	floating = regexp.MustCompile(`\\(begin|end)\s*\{(?:(?:sideways|wrap|long)?table\*?|threeparttable|center)\}`)
	unlikely = regexp.MustCompile(`phantom|\{white\}|\\(?:sout|st|xout|cancel|marginpar|vspace\{-|input|include)\b`)
	// What is around the text of a note, and prints nothing itself.
	markup = regexp.MustCompile(`\\(?:begin|end)\s*\{(?:(?:sideways|long)?table\*?|threeparttable|tablenotes|center|flushleft|small|footnotesize|minipage)\}(?:\s*\[[^\]{}]*\])*(?:\s*\{[0-9.]*\\(?:textwidth|linewidth|columnwidth)\})?|\\(?:caption\*?(?:\s*\[[^\]{}]*\])?|noindent)|\\label\s*\{[^{}]*\}|~`)
	breaks = regexp.MustCompile(`\\\\|\\(?:par|item)\b|\n[ \t]*\n`)
)

// around is the text of the float that holds this table and no other. Anything that
// may keep it from being printed makes it worthless, and a part with a command that
// is not known does not count.
func (x tex) around(floats, places [][2]int, n, printed int) []string {
	from, to := 0, 0
	for _, f := range floats { // the outer ones come later
		if f[0] < places[n][0] && f[1] > places[n][1] && !slices.ContainsFunc(places, func(p [2]int) bool { return p != places[n] && p[0] < f[1] && p[1] > f[0] }) {
			from, to = f[0], f[1]
		}
	}
	if from >= to || to > printed {
		return nil
	}
	text := x.src[from:places[n][0]] + "\n\n" + x.src[places[n][1]:to]
	if unprinted.MatchString(text) || rewriting.MatchString(text) || unlikely.MatchString(text) {
		return nil
	}
	var out []string
	for _, part := range breaks.Split(text, -1) {
		if text, ok := (tex{src: markup.ReplaceAllString(part, " "), other: x.other}).plain(0); ok {
			out = append(out, text)
		}
	}
	return out
}

// floats finds where tables with their notes begin and end, inner ones first.
func (x tex) floats() (out [][2]int) {
	var open []int
	for _, m := range floating.FindAllStringSubmatchIndex(x.src, -1) {
		if x.src[m[2]:m[3]] == "begin" {
			open = append(open, m[0])
		} else if len(open) > 0 {
			out, open = append(out, [2]int{open[len(open)-1], m[1]}), open[:len(open)-1]
		}
	}
	return out
}

// uncommented blanks comments and keeps the place of everything else.
func uncommented(src string) string {
	b := []byte(src)
	for i := 0; i < len(b); i++ {
		if b[i] == '\\' {
			i++
		} else if b[i] == '%' {
			for ; i < len(b) && b[i] != '\n'; i++ {
				b[i] = ' '
			}
		}
	}
	return string(b)
}

func blanks(s string) string { return strings.Repeat(" ", len(s)) }

// group finds the end of a group that opens at i.
func (x tex) group(i int, open, shut byte) (int, bool) {
	depth := 0
	for ; i < len(x.src); i++ {
		switch x.src[i] {
		case '\\':
			i++
		case open:
			depth++
		case shut:
			if depth--; depth == 0 {
				return i + 1, true
			}
		}
	}
	return len(x.src), false
}

func (x tex) skip(i int) int {
	for i < len(x.src) && strings.IndexByte(" \t\r\n", x.src[i]) >= 0 {
		i++
	}
	return i
}

func (x tex) opens(i int, b byte) bool { return i < len(x.src) && x.src[i] == b }

// tabular reads one table whose arguments start at i.
func (x tex) tabular(name string, i int) (*Table, int, error) {
	need, spec := 1, ""
	if name == "tabular*" || name == "tabularx" || name == "tabulary" {
		need = 2
	}
	for need > 0 {
		ok := false
		if i = x.skip(i); x.opens(i, '[') {
			i, ok = x.group(i, '[', ']')
		} else if from := i; x.opens(i, '{') {
			i, ok = x.group(i, '{', '}')
			spec, need = x.src[from:i], need-1
		}
		if !ok {
			return nil, 0, ErrFormat
		}
	}
	i = x.rule(i)
	t, row, col, from := &Table{}, 1, 1, i
	depth, nested := 0, 0
	end := func(to int) error {
		c := x.cell(from, to)
		if depth != 0 {
			c.Unclear = true
		}
		c.At = Spot{row, col}
		col += c.Span[1]
		return t.add(c, x.left)
	}
	for i < len(x.src) {
		switch b := x.src[i]; {
		case b == '{':
			depth++
			i++
		case b == '}':
			depth--
			i++
		case b == '&' && depth == 0 && nested == 0:
			if err := end(i); err != nil {
				return nil, 0, err
			}
			i++
			from = i
		case b == '\\':
			word, next := x.command(i)
			switch {
			case word == "begin":
				nested++
			case word == "end" && nested > 0:
				nested--
			case word == "end":
				if strings.TrimSpace(x.src[from:i]) != "" || col > 1 {
					if err := end(i); err != nil {
						return nil, 0, err
					}
				}
				if depth != 0 || !strings.HasPrefix(x.src[next:], "{"+name+"}") || !x.plainColumns(spec) {
					t.doubt()
				}
				return t, next, nil
			case (word == `\` || word == "tabularnewline") && depth == 0 && nested == 0:
				if err := end(i); err != nil {
					return nil, 0, err
				}
				row, col = row+1, 1
				if x.opens(next, '*') {
					next++
				}
				if at := x.skip(next); x.opens(at, '[') {
					next, _ = x.group(at, '[', ']')
				}
				next = x.rule(next)
				from = next
			}
			i = next
		default:
			i++
		}
	}
	return nil, 0, ErrFormat // never ends
}

func (x tex) plainColumns(spec string) bool {
	x.src = spec
	for _, m := range command.FindAllStringSubmatch(spec, -1) {
		if x.other[m[1]] {
			return false
		}
	}
	for _, at := range columnText.FindAllStringIndex(spec, -1) {
		end, ok := x.group(at[1]-1, '{', '}')
		if !ok || !columnOnly.MatchString(spec[at[1]:end-1]) {
			return false
		}
	}
	return true
}

// command reads the command at i and the place behind it.
func (x tex) command(i int) (string, int) {
	at := i + 1
	for at < len(x.src) && (x.src[at] >= 'a' && x.src[at] <= 'z' || x.src[at] >= 'A' && x.src[at] <= 'Z') {
		at++
	}
	if at == i+1 && at < len(x.src) {
		at++
	}
	return x.src[i+1 : at], at
}

// rule passes over the lines and settings that stand between two rows.
func (x tex) rule(i int) int {
	for {
		at := x.skip(i)
		if !x.opens(at, '\\') {
			return at
		}
		word, next := x.command(at)
		need, ok := rules[word]
		if !ok || x.other[word] {
			return at
		}
		for ok = true; ok; {
			switch k := x.skip(next); {
			case slices.Contains(options, word) && x.opens(k, '['):
				next, ok = x.group(k, '[', ']')
			case word == "cmidrule" && x.opens(k, '('):
				next, ok = x.group(k, '(', ')')
			case need > 0 && x.opens(k, '{'):
				next, ok = x.group(k, '{', '}')
				need--
			default:
				ok = false
			}
			if need == 0 && rules[word] > 0 {
				break
			}
		}
		if k := x.skip(next); (word == "caption" || word == "label") && strings.HasPrefix(x.src[k:], `\\`) {
			next = k + 2
		}
		i = next
	}
}

var spanning = regexp.MustCompile(`^\\multicolumn\s*\{\s*([0-9]{1,6})\s*\}\s*`)

func (x tex) cell(from, to int) Cell {
	for from < to && strings.IndexByte(" \t\r\n", x.src[from]) >= 0 {
		from++
	}
	for from < to && strings.IndexByte(" \t\r\n", x.src[to-1]) >= 0 {
		to--
	}
	src := x.src[from:to]
	c := Cell{Span: Spot{1, 1}, from: from, to: to}
	inner := src
	if m := spanning.FindStringSubmatch(src); m != nil {
		n, _ := strconv.Atoi(m[1])
		c.Span[1] = max(n, 1)
		y := tex{src: src, other: x.other}
		at, ok := y.group(len(m[0]), '{', '}')
		start := y.skip(at)
		stop, closed := y.group(start, '{', '}')
		if !ok || !closed || strings.TrimSpace(src[stop:]) != "" || n < 1 || !x.plainColumns(src[len(m[0]):at]) {
			c.Unclear = true
			return c
		}
		inner = src[start+1 : stop-1]
	}
	text, ok := tex{src: inner, other: x.other}.plain(0)
	c.Text, c.Unclear = strings.TrimSpace(text), !ok
	return c
}

// plain is the text that the source prints. It is false when that is not known.
func (x tex) plain(depth int) (string, bool) {
	if depth > 16 {
		return "", false
	}
	src := x.src
	within := func(from, to int) (string, bool) { return tex{src: src[from:to], other: x.other}.plain(depth + 1) }
	var b strings.Builder
	inner := func(i int) (string, int, bool) {
		if i = x.skip(i); i >= len(src) {
			return "", i, false
		}
		if src[i] == '\\' {
			_, next := x.command(i)
			text, ok := within(i, next)
			return text, next, ok
		}
		if src[i] != '{' {
			return src[i : i+1], i + 1, src[i] < 0x80
		}
		end, ok := x.group(i, '{', '}')
		if !ok {
			return "", i, false
		}
		text, ok := within(i+1, end-1)
		return text, end, ok
	}
	for i := 0; i < len(src); {
		switch c := src[i]; c {
		case '\\':
			word, next := x.command(i)
			text, known := signs[word]
			switch {
			case x.other[word]:
				return "", false
			case known:
				b.WriteString(text)
			case word == "(" || word == ")" || slices.Contains(switches, word):
			case slices.Contains(dropped, word):
				end, ok := next, true
				if at := x.skip(end); x.opens(at, '[') {
					end, ok = x.group(at, '[', ']')
				}
				if at := x.skip(end); ok && word != "footnotemark" {
					if end, ok = x.group(at, '{', '}'); ok && strings.HasSuffix(word, "color") && strings.Contains(src[at:end], "white") && word != "cellcolor" {
						ok = false // not to be seen
					}
				}
				if !ok {
					return "", false
				}
				if !strings.HasSuffix(word, "color") {
					b.WriteByte(' ') // it parts what stands on its two sides
				}
				next = end
			case word == "multirow":
				if at := x.skip(next); x.opens(at, '[') {
					next, _ = x.group(at, '[', ']')
				}
				for range 2 {
					if at := x.skip(next); x.opens(at, '{') {
						next, _ = x.group(at, '{', '}')
					} else if x.opens(at, '*') {
						next = at + 1
					}
					if at := x.skip(next); x.opens(at, '[') {
						next, _ = x.group(at, '[', ']')
					}
				}
				text, end, ok := inner(next)
				if !ok {
					return "", false
				}
				b.WriteString(text)
				next = end
			case slices.Contains(wrappers, word):
				text, end, ok := inner(next)
				if !ok || (word == "textsuperscript" || word == "sym") && !onlyMarks(text) {
					return "", false
				}
				b.WriteString(text)
				next = end
			default:
				return "", false
			}
			i = next
		case '{':
			text, end, ok := inner(i)
			if !ok {
				return "", false
			}
			b.WriteString(text)
			i = end
		case '^':
			text, end, ok := inner(i + 1)
			if !ok || !onlyMarks(text) {
				return "", false // a power, or a letter that points to a note
			}
			for end < len(src) && strings.IndexByte("*", src[end]) >= 0 {
				text, end = text+"*", end+1
			}
			b.WriteString(text)
			i = end
		case '}', '&', '#':
			return "", false
		case '$':
			i++
		case '~':
			b.WriteByte(' ')
			i++
		case '-':
			n := 1
			for n < 3 && i+n < len(src) && src[i+n] == '-' {
				n++
			}
			b.WriteString([]string{"-", "–", "—"}[n-1])
			i += n
		default:
			b.WriteByte(c)
			i++
		}
	}
	return strings.Join(strings.FieldsFunc(b.String(), space), " "), true
}

func onlyMarks(s string) bool { return s != "" && strings.Trim(s, marks+" ") == "" }
