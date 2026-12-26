package impact

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type pythonLexer struct {
	lexer
	coding int // where the encoding declaration begins, or -1
	inner  [][]token
	levels [][2]int
	block  bool // within the metadata that some runners read
}

var (
	pythonOperators = []string{"**=", "//=", ">>=", "<<=", "...", "!=", "->", "+=", "-=", "*=", "/=", "%=", "@=", "&=", "|=", "^=", ":=", "==", "<=", ">=", "**", "//", "<<", ">>"}
	pythonPrefixes  = []string{"", "r", "u", "b", "br", "rb", "f", "fr", "rf", "t", "tr", "rt"}
	pythonNumber    = regexp.MustCompile(`^(?:0[xX](?:_?[0-9a-fA-F])+|0[oO](?:_?[0-7])+|0[bB](?:_?[01])+|(?:0(?:_?0)*|[1-9](?:_?[0-9])*)|(?:[0-9](?:_?[0-9])*)[jJ]|(?:(?:[0-9](?:_?[0-9])*)?\.[0-9](?:_?[0-9])*|[0-9](?:_?[0-9])*\.)(?:[eE][+-]?[0-9](?:_?[0-9])*)?[jJ]?|[0-9](?:_?[0-9])*[eE][+-]?[0-9](?:_?[0-9])*[jJ]?)$`)
	// Notebooks and reports divide a script by these comments, and take the others for
	// text or leave parts out. What they make of a script is not worked out here.
	cells = regexp.MustCompile(`^#+(?:\||\s*%[%A-Za-z]|\s*!\w|\s*In\s*\[|\s*<(?:(?:code|markdown|raw|plaintext|html)cell>|headingcell))`)
	// Compilers and checkers read these. That a "type: ignore" moves to another line
	// does not change a result, but it is not told apart from the types here.
	pythonDirectives = regexp.MustCompile(`^#\s*(?:(?:cython|distutils|nuitka-project|pythran)\b|type:)`)
	metadata         = regexp.MustCompile(`^# /// [A-Za-z0-9-]+\s*$`)
)

func (l *pythonLexer) run() error {
	l.levels = [][2]int{{0, 0}}
	start := true
	for !l.end() {
		if start && len(l.open) == 0 {
			blank, err := l.indentation()
			if err != nil {
				return err
			}
			if blank {
				continue
			}
		}
		start = false
		var err error
		switch c := l.src[l.pos]; {
		case c == ' ' || c == '\t':
			l.pos++
		case c == '\n':
			if len(l.open) == 0 {
				l.finish()
				start = true
			}
			l.pos++
		case c == '#':
			err = l.note()
		case c == '\\':
			if !l.has("\\\n") || l.pos+2 >= len(l.src) {
				return unsure(l.pos, "\\", "续行符后面不是换行")
			}
			l.pos += 2
		default:
			err = l.atom()
		}
		if err != nil {
			return err
		}
	}
	l.finish()
	for range l.levels[1:] {
		l.add(dedent, l.pos)
	}
	return l.closed()
}

// finish ends a logical line and marks one that is only a string.
func (l *pythonLexer) finish() {
	if l.idle() {
		return
	}
	l.tokens = append(l.tokens, token{kind: newline, text: "\n", at: l.pos})
	i := len(l.tokens) - 2
	for i >= 0 && l.tokens[i].kind == text && !formatted(l.tokens[i].text) {
		i--
	}
	if i == len(l.tokens)-2 {
		return
	}
	if i < 0 || slices.Contains([]kind{newline, indent, dedent, directive, docstring}, l.tokens[i].kind) || l.tokens[i].text == ":" || l.tokens[i].text == ";" {
		for j := i + 1; j < len(l.tokens); j++ {
			l.tokens[j].kind = docstring
		}
	}
}

// idle says that nothing but directives stands on the current line.
func (l *pythonLexer) idle() bool {
	for n := 0; ; n++ {
		switch l.lastBut(n).kind {
		case directive:
		case newline, indent, dedent, docstring:
			return true
		default:
			return false
		}
	}
}

// indentation passes an empty line, or compares the width of another with
// those before it, once with tabs of eight and once with tabs of one.
func (l *pythonLexer) indentation() (blank bool, err error) {
	from := l.pos
	width := [2]int{}
	for ; !l.end() && (l.src[l.pos] == ' ' || l.src[l.pos] == '\t'); l.pos++ {
		width[1]++
		if width[0]++; l.src[l.pos] == '\t' {
			width[0] = (width[0] + 7) / 8 * 8
		}
	}
	switch {
	case l.end():
		return true, nil
	case l.src[l.pos] == '\n':
		l.pos++
		return true, nil
	case l.src[l.pos] == '#':
		return true, l.note()
	case l.src[l.pos] == '\\':
		return false, unsure(l.pos, "\\", "行首的续行符会改变缩进")
	}
	bad := unsure(from, "", "缩进不一致")
	top := l.levels[len(l.levels)-1]
	if width[0] > top[0] {
		if width[1] <= top[1] {
			return false, bad
		}
		if l.levels = append(l.levels, width); len(l.levels) > deepest {
			return false, &doubt{from, "", "limit", "缩进层数太多，没有比较"}
		}
		l.add(indent, from)
		return false, nil
	}
	for width[0] < top[0] {
		l.levels = l.levels[:len(l.levels)-1]
		top = l.levels[len(l.levels)-1]
		l.tokens = append(l.tokens, token{kind: dedent, at: from})
	}
	if width != top {
		return false, bad
	}
	return false, nil
}

func (l *pythonLexer) note() error {
	from := l.pos
	s, err := l.comment()
	if err != nil {
		return err
	}
	if metadata.MatchString(s) {
		l.block = true
	}
	cell := cells.MatchString(s)
	if cell {
		l.hold(from, s, "cell", marked)
	}
	if l.block || cell || from == l.coding || strings.HasPrefix(s, "#!") || pythonDirectives.MatchString(s) {
		l.direct(from)
	}
	if strings.TrimSpace(s) == "# ///" {
		l.block = false
	}
	return nil
}

func pythonExponent(second, before byte) bool {
	return (before == 'e' || before == 'E') && second != 'x' && second != 'X'
}

func (l *pythonLexer) atom() error {
	from := l.pos
	c := l.src[l.pos]
	l.block = false
	switch {
	case digit(c) || c == '.' && l.digitAt(l.pos+1):
		return l.numeral(pythonExponent, pythonNumber)
	case c == '"' || c == '\'':
		return l.quoted("", from, 0)
	case c == '_' || c >= 0x80 || letter(rune(c)):
		name, err := l.name()
		if err != nil {
			return err
		}
		if !l.end() && (l.src[l.pos] == '"' || l.src[l.pos] == '\'') {
			return l.quoted(name, from, 0)
		}
		l.add(word, from)
		return nil
	}
	return l.operator(pythonOperators, "+-*/%@&|^~<>()[]{},:;.=")
}

func (l *pythonLexer) name() (string, error) {
	from := l.pos
	s := l.span(func(r rune) bool { return r == '_' || letter(r) || r < 0x80 && digit(byte(r)) || r >= 0x80 })
	for i, r := range s {
		if r >= 0x80 && !plain(r) {
			return "", unsure(from+i, string(r), "名称里有不常见的字符，无法确定它代表哪个名称")
		}
	}
	return s, nil
}

// plain runes stay apart from ASCII when Python normalizes a name, so none of
// them can spell a function that this package looks for.
func plain(r rune) bool {
	switch {
	case !unicode.IsLetter(r):
		return false
	case r >= 0xc0 && r <= 0x24f:
		return !slices.Contains([]rune{0x132, 0x133, 0x13f, 0x140, 0x149, 0x17f}, r) && (r < 0x1c4 || r > 0x1cc) && (r < 0x1f1 || r > 0x1f3)
	case r >= 0x30a0 && r <= 0x30ff, r >= 0xac00 && r <= 0xd7a3:
		return true
	}
	return unicode.In(r, unicode.Han, unicode.Hiragana) || r >= 0x370 && r <= 0x52f
}

func formatted(s string) bool {
	prefix, _, _ := strings.Cut(strings.ReplaceAll(s, "'", `"`), `"`)
	return strings.ContainsAny(prefix, "fFtT")
}

// quoted takes a string whose prefix has been passed.
func (l *pythonLexer) quoted(prefix string, from, depth int) error {
	if !slices.Contains(pythonPrefixes, strings.ToLower(prefix)) {
		return unsure(from, prefix, "字符串前缀无法识别")
	}
	quote := l.src[l.pos : l.pos+1]
	if l.has(strings.Repeat(quote, 3)) {
		quote = strings.Repeat(quote, 3)
	}
	l.pos += len(quote)
	raw := strings.ContainsAny(prefix, "rR")
	var err error
	if strings.ContainsAny(prefix, "fFtT") {
		err = l.template(quote, raw, depth)
	} else {
		err = l.literal(quote)
	}
	if err == nil {
		l.add(text, from)
	}
	return err
}

func (l *pythonLexer) literal(quote string) error {
	from := l.pos
	for !l.end() {
		switch {
		case l.has(quote):
			l.pos += len(quote)
			return nil
		case l.src[l.pos] == '\\':
			l.pos += 2
		case l.src[l.pos] == '\n' && len(quote) == 1:
			return unsure(from, "", "字符串没有结束")
		default:
			l.pos++
		}
	}
	l.pos = len(l.src)
	return unsure(from, "", "字符串没有结束")
}

// template takes a formatted string. A quote within an expression does not end
// it, and what is in there is kept.
func (l *pythonLexer) template(quote string, raw bool, depth int) error {
	from := l.pos
	for !l.end() {
		c := l.src[l.pos]
		switch {
		case l.has(quote):
			l.pos += len(quote)
			return nil
		case l.has("{{") || l.has("}}"):
			l.pos += 2
		case c == '{':
			l.pos++
			if err := l.field(quote, raw, depth); err != nil {
				return err
			}
		case c == '}':
			return unsure(l.pos, "}", "格式化字符串的花括号不成对")
		case !raw && l.has(`\N{`):
			for !l.end() && l.src[l.pos] != '}' && l.src[l.pos] != '\n' {
				l.pos++
			}
			l.pos++
		case c == '\\' && !l.has(`\{`) && !l.has(`\}`):
			l.pos += 2
		case c == '\n' && len(quote) == 1:
			return unsure(from, "", "字符串没有结束")
		default:
			l.pos++
		}
	}
	l.pos = len(l.src)
	return unsure(from, "", "字符串没有结束")
}

// field takes one expression of a formatted string and its format. Its tokens are
// kept apart from those of the script, which have the string as a whole.
func (l *pythonLexer) field(quote string, raw bool, depth int) error {
	if depth > 10 {
		return &doubt{l.pos, "", "limit", "格式化字符串嵌套太深，没有比较"}
	}
	outer, open := l.tokens, len(l.open)
	l.tokens = nil
	defer func() { l.inner, l.tokens = append(l.inner, l.tokens), outer }()
	for !l.end() {
		c, from := l.src[l.pos], l.pos
		switch {
		case c == '#' || c == '\\' || c == '\n' && len(quote) == 1:
			return unsure(from, string(c), "格式化字符串的表达式里有注释、反斜杠或换行，不同版本的 Python 读法不同")
		case c == ' ' || c == '\t' || c == '\n':
			l.pos++
		case c == '}' && len(l.open) == open:
			l.pos++
			return nil
		case c == ':' && len(l.open) == open:
			l.pos++
			return l.spec(quote, raw, depth)
		case c == '!' && !l.has("!="):
			l.pos++
		case c == '"' || c == '\'':
			if err := l.quoted("", from, depth+1); err != nil {
				return err
			}
		case c == '_' || c >= 0x80 || letter(rune(c)):
			name, err := l.name()
			if err != nil {
				return err
			}
			if !l.end() && (l.src[l.pos] == '"' || l.src[l.pos] == '\'') {
				if err = l.quoted(name, from, depth+1); err != nil {
					return err
				}
				continue
			}
			l.add(word, from)
		case digit(c) || c == '.' && l.digitAt(from+1):
			if err := l.numeral(pythonExponent, pythonNumber); err != nil {
				return err
			}
		default:
			if err := l.operator(pythonOperators, "+-*/%@&|^~<>()[]{},:;.="); err != nil {
				return err
			}
		}
	}
	return unsure(l.pos, "", "格式化字符串没有结束")
}

func (l *pythonLexer) spec(quote string, raw bool, depth int) error {
	for !l.end() {
		c := l.src[l.pos]
		switch {
		case c == '}':
			l.pos++
			return nil
		case l.has("{{") || l.has(quote) || c == '\\' || c == '\n':
			return unsure(l.pos, string(c), "格式化字符串的格式部分无法识别")
		case c == '{':
			l.pos++
			if err := l.field(quote, raw, depth+1); err != nil {
				return err
			}
		default:
			l.pos++
		}
	}
	return unsure(l.pos, "", "格式化字符串没有结束")
}
