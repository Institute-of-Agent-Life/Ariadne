package impact

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Longer or deeper than this no script is read, so none can hold up the core.
const (
	longestScript = 1 << 19
	deepest       = 100
)

type kind int

const (
	word kind = iota
	number
	text
	docstring
	op
	newline
	indent
	dedent
	directive
	macro
)

// token is what counts in a script. The gap is the white space before it, kept
// only where the language may give it a meaning. A directive has its place in the
// line there, since some of them only count in one place.
type token struct {
	kind kind
	text string
	gap  string
	at   int
	sets bool // whether the command tells how the others are read
}

func (t token) directs() bool   { return t.kind == directive || t.sets }
func (t token) is(u token) bool { return t.kind == u.kind && t.text == u.text && t.gap == u.gap }

// doubt is why a script cannot be judged, and where.
type doubt struct {
	at                  int
	token, rule, reason string
}

func (d *doubt) Error() string { return d.reason }

func unsure(at int, token, reason string) error { return &doubt{at, token, "tokens", reason} }

// form is what two versions must share before their text is compared.
type form struct {
	encoding string
	bom      bool
	lines    string
}

type source struct {
	lang   language
	name   string
	form   form
	text   string
	tokens []token
	inner  [][]token // the expressions of formatted strings
	found  []doubt
	held   *doubt // why a comment may count, if one may
}

func parse(lang language, s Script) *source {
	x := &source{lang: lang, name: strings.ToLower(path.Base(s.Name))}
	coding, err := x.decode(s.Data)
	if err == nil {
		switch lang {
		case python:
			l := &pythonLexer{lexer: lexer{src: x.text}, coding: coding}
			err = l.run()
			x.tokens, x.inner, x.held = l.tokens, l.inner, l.held
		case rlang:
			l := &rLexer{lexer: lexer{src: x.text}}
			err = l.run()
			x.tokens, x.held = l.tokens, l.held
		case stata:
			l := &stataLexer{lexer: lexer{src: x.text}}
			err = l.run()
			x.tokens, x.held = l.tokens, l.held
		}
	}
	if d, ok := err.(*doubt); ok {
		x.found = []doubt{*d}
	} else {
		x.found = x.reflective()
	}
	return x
}

func (s *source) doubts(part, side string) (out []Basis) {
	for _, d := range s.found[:min(len(s.found), 5)] {
		out = append(out, s.place(part, side, d.at, d.token, d.rule, d.reason))
	}
	return out
}

func (s *source) place(part, side string, at int, token, rule, reason string) Basis {
	before := s.text[:min(at, len(s.text))]
	line := before[strings.LastIndexByte(before, '\n')+1:]
	if r := []rune(token); len(r) > 60 {
		token = string(r[:60]) + "…"
	}
	return Basis{part, side, strings.Count(before, "\n") + 1, utf8.RuneCountInString(line) + 1, token, rule, reason}
}

var (
	// A tab before the declaration is the same to Python as a space.
	codingLine = regexp.MustCompile(`^[ \t\f]*#.*?coding[:=][ \t]*([-\w.]+)`)
	loneEnd    = regexp.MustCompile(`(?:^|[^\r])\n`)
	emptyLine  = regexp.MustCompile(`^[ \t\f]*(?:#.*)?$`)
)

// decode reads the bytes as the language does. It returns where the comment with a
// valid encoding declaration begins, or -1.
func (s *source) decode(data []byte) (coding int, err error) {
	if len(data) > longestScript {
		return -1, &doubt{0, "", "limit", "脚本太大，没有比较"}
	}
	data, s.form.bom = bytes.CutPrefix(data, []byte("\ufeff"))
	s.form.encoding, s.text = "utf-8", string(data)
	at, name, line := 0, "", 0
	refuse := func(reason string) (int, error) { return -1, &doubt{at, name, "encoding", reason} }
	if s.lang == python {
		if at, name, line = declaration(data); line > 0 {
			if s.form.encoding = encoding(name); s.form.encoding == "" {
				return refuse("声明的编码无效，或无法按它解码")
			}
			// Together with a BOM Python takes only one spelling of the name.
			if s.form.bom && strings.ReplaceAll(strings.ToLower(name), "_", "-") != "utf-8" {
				return refuse("编码声明和 BOM 矛盾")
			}
		}
	}
	switch s.form.encoding {
	case "latin-1":
		r := make([]rune, len(data))
		for i, b := range data {
			r[i] = rune(b)
		}
		s.text = string(r)
	case "ascii":
		if bytes.ContainsFunc(data, func(r rune) bool { return r > 127 }) {
			return refuse("内容不符合声明的编码")
		}
	default:
		if !utf8.Valid(data) {
			for i, r := range s.text {
				if line == 0 && r == utf8.RuneError && !strings.HasPrefix(s.text[i:], "\ufffd") {
					at = i
					break
				}
			}
			return refuse("内容不是有效的 UTF-8")
		}
	}
	crlf, lf := strings.Count(s.text, "\r\n"), strings.Count(s.text, "\n")
	if crlf > 0 && crlf != lf {
		// The first line that ends in another way than the one before it.
		if at = loneEnd.FindStringIndex(s.text)[1] - 1; at == strings.IndexByte(s.text, '\n') {
			at = strings.Index(s.text, "\r\n")
		}
		return -1, &doubt{at, "", "encoding", "同一脚本里有几种换行"}
	}
	if crlf > 0 {
		s.form.lines, s.text = "crlf", strings.ReplaceAll(s.text, "\r\n", "\n")
	} else if lf > 0 {
		s.form.lines = "lf"
	}
	for i, r := range s.text {
		if r < ' ' && r != '\n' && r != '\t' || r == 127 {
			return -1, &doubt{i, "", "encoding", "脚本里有控制字符"}
		}
	}
	coding = -1
	if line > 0 {
		from := strings.IndexByte(s.text, '\n')*(line-1) + line - 1
		coding = from + strings.IndexByte(s.text[from:], '#')
	}
	return coding, nil
}

// declaration finds the encoding that Python reads in the first two lines: where the
// name is, the name and the line. The second line counts only below an empty one or a
// comment.
func declaration(data []byte) (at int, name string, line int) {
	lines := bytes.SplitN(data, []byte("\n"), 3)
	for i, s := range lines[:min(len(lines), 2)] {
		s = bytes.TrimSuffix(s, []byte("\r"))
		if m := codingLine.FindSubmatchIndex(s); m != nil {
			return at + m[2], string(s[m[2]:m[3]]), i + 1
		}
		if !emptyLine.Match(s) {
			break
		}
		at += len(lines[i]) + 1
	}
	return 0, "", 0
}

func encoding(name string) string {
	name = strings.ReplaceAll(strings.ToLower(name), "_", "-")
	switch name {
	case "utf-8", "utf8":
		return "utf-8"
	case "latin-1", "latin1", "iso-8859-1", "iso8859-1", "iso-latin-1":
		return "latin-1"
	case "ascii", "us-ascii":
		return "ascii"
	}
	return ""
}

// lexer holds what the readers of the three languages have in common.
type lexer struct {
	src    string
	pos    int
	tokens []token
	open   []byte
	after  int // where the line below the last directive begins
	held   *doubt
}

func (l *lexer) rest() string      { return l.src[l.pos:] }
func (l *lexer) has(s string) bool { return strings.HasPrefix(l.src[l.pos:], s) }
func (l *lexer) end() bool         { return l.pos >= len(l.src) }
func (l *lexer) last() token       { return l.lastBut(0) }
func (l *lexer) lastBut(n int) token {
	if len(l.tokens) <= n {
		return token{kind: newline}
	}
	return l.tokens[len(l.tokens)-1-n]
}
func (l *lexer) add(k kind, from int) {
	l.tokens = append(l.tokens, token{kind: k, text: l.src[from:l.pos], at: from})
}

// direct keeps a comment that something reads. Such a reader may want it at the very
// start of the file, at the start of its line, or right below another one, and may
// take it for the code before it in the line.
func (l *lexer) direct(from int) {
	line := strings.LastIndexByte(l.src[:from], '\n') + 1
	n := 0
	for n < len(l.tokens) && l.lastBut(n).at >= line && l.lastBut(n).kind < newline {
		n++
	}
	where := fmt.Sprint("behind ", n)
	if strings.TrimLeft(l.src[line:from], " \t") == "" {
		where = fmt.Sprint("alone ", from-line, line > 0 && line == l.after, from == 0 && strings.HasPrefix(l.src, "#!"))
	}
	l.tokens = append(l.tokens, token{kind: directive, text: l.src[from:l.pos], gap: where, at: from})
	l.after = l.pos + 1
}

// hold notes the first thing with which any comment of the script may count.
func (l *lexer) hold(at int, token, rule, reason string) {
	if l.held == nil {
		l.held = &doubt{at, token, rule, reason}
	}
}

// line returns the rest of the line without its end.
func (l *lexer) line() string {
	s, _, _ := strings.Cut(l.rest(), "\n")
	return s
}

// span moves over the runes that ok accepts.
func (l *lexer) span(ok func(rune) bool) string {
	from := l.pos
	for !l.end() {
		r, n := utf8.DecodeRuneInString(l.rest())
		if !ok(r) {
			break
		}
		l.pos += n
	}
	return l.src[from:l.pos]
}

// comment passes a comment of Python or R. Hidden characters may show the
// reader another text than the one that runs.
func (l *lexer) comment() (string, error) {
	from := l.pos
	s := l.line()
	l.pos += len(s)
	return s, hidden(from, s)
}
func hidden(from int, s string) error {
	for i, r := range s {
		if unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) || r == '\u0085' {
			return unsure(from+i, "", "注释里有看不见的字符")
		}
	}
	return nil
}

// bracket keeps the brackets in balance.
func (l *lexer) bracket(at int, s string) error {
	for i := range len(s) {
		switch c := s[i]; c {
		case '(', '[', '{':
			if l.open = append(l.open, c); len(l.open) > deepest {
				return &doubt{at, "", "limit", "括号嵌套太深，没有比较"}
			}
		case ')', ']', '}':
			n := len(l.open) - 1
			if n < 0 || l.open[n] != map[byte]byte{')': '(', ']': '[', '}': '{'}[c] {
				return unsure(at, s, "括号不成对")
			}
			l.open = l.open[:n]
		}
	}
	return nil
}

func (l *lexer) closed() error {
	if len(l.open) > 0 {
		return unsure(len(l.src), "", "括号没有结束")
	}
	return nil
}

// operator takes the longest one of the list, or a single character.
func (l *lexer) operator(long []string, single string) error {
	from := l.pos
	for _, s := range long {
		if l.has(s) {
			l.pos += len(s)
			l.add(op, from)
			return l.bracket(from, s)
		}
	}
	r, n := utf8.DecodeRuneInString(l.rest())
	if !strings.ContainsRune(single, r) {
		return unsure(from, string(r), "有无法识别的字符")
	}
	l.pos += n
	l.add(op, from)
	return l.bracket(from, string(r))
}

// numeral takes everything that touches a number, so that nothing after it is
// misread. The pattern then tells whether it is one.
func (l *lexer) numeral(exponent func(before, c byte) bool, valid *regexp.Regexp) error {
	from := l.pos
	for !l.end() {
		c := l.src[l.pos]
		sign := (c == '+' || c == '-') && l.pos > from && exponent(l.src[from+min(1, l.pos-from-1)], l.src[l.pos-1])
		if !sign && c != '.' && c != '_' && !letter(rune(c)) && !digit(c) && c < 0x80 {
			break
		}
		l.pos++
	}
	if s := l.src[from:l.pos]; !valid.MatchString(s) {
		return unsure(from, s, "有无法识别的数字写法")
	}
	l.add(number, from)
	return nil
}

func digit(c byte) bool  { return c >= '0' && c <= '9' }
func letter(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }
func (l *lexer) digitAt(i int) bool {
	return i < len(l.src) && digit(l.src[i])
}
