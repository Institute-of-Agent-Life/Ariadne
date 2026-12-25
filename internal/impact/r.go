package impact

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type rLexer struct {
	lexer
	started int // how many tokens there were when the last line ended
}

var (
	rOperators = []string{"<<-", "->>", ":::", "<-", "->", "<=", ">=", "==", "!=", "|>", "||", "&&", "::", ":=", "=>", "**", "[[", "]]"}
	rNumber    = regexp.MustCompile(`^(?:0[xX][0-9a-fA-F]+(?:\.[0-9a-fA-F]*)?(?:[pP][+-]?[0-9]+)?|(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][+-]?[0-9]+)?)[Li]?$`)
	// The parser itself and some runners read these comments.
	rDirectives = regexp.MustCompile(`^#(?:!|line\b|\s*options\b)`)
	// These are the marks of a report, as knitr::spin and read_chunk take them.
	rCells = regexp.MustCompile(`^#(?:#|--)*\s*@knitr|^#+(?:['+]| -{4,}|\s*-{4,}\s*[^-\s])|^[# ]*/\*|\*/\s*$`)
)

const marked = "脚本里有报告或笔记本的标记，别的注释也可能改变运行的内容"

func (l *rLexer) run() error {
	for !l.end() {
		from := l.pos
		var err error
		switch c := l.src[l.pos]; {
		case c == ' ' || c == '\t':
			l.pos++
		case c == '\n':
			l.finish()
			l.pos++
		case c == '#':
			var s string
			if s, err = l.comment(); cells.MatchString(s) || rCells.MatchString(s) {
				l.hold(from, s, "cell", marked)
				l.direct(from)
			} else if rDirectives.MatchString(s) {
				l.direct(from)
			}
		case digit(c) || c == '.' && l.digitAt(l.pos+1):
			err = l.numeral(func(second, before byte) bool {
				hex := second == 'x' || second == 'X'
				return !hex && (before == 'e' || before == 'E') || hex && (before == 'p' || before == 'P')
			}, rNumber)
		case c == '"' || c == '\'' || c == '`':
			err = l.quoted(from)
		case c == '.' || c >= 0x80 || letter(rune(c)):
			err = l.name()
		case c == '%':
			i := strings.IndexAny(l.src[from+1:], "%\n")
			if i < 0 || l.src[from+1+i] == '\n' {
				return unsure(from, "%", "运算符没有结束")
			}
			l.pos += i + 2
			l.add(op, from)
		default:
			err = l.operator(rOperators, `+-*/^<>=!&|~?:$@()[]{},;\_`)
		}
		if err != nil {
			return err
		}
	}
	l.finish()
	return l.closed()
}

// finish ends a line. Several ends in a row are one, also around comments.
func (l *rLexer) finish() {
	if slices.ContainsFunc(l.tokens[l.started:], func(t token) bool { return t.kind != directive }) {
		l.tokens = append(l.tokens, token{kind: newline, text: "\n", at: l.pos})
	}
	l.started = len(l.tokens)
}

func (l *rLexer) name() error {
	from := l.pos
	s := l.span(func(r rune) bool {
		return r == '.' || r == '_' || letter(r) || r < 0x80 && digit(byte(r)) || r >= 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r))
	})
	if s == "" {
		return l.operator(nil, "")
	}
	if l.end() || l.src[l.pos] != '"' && l.src[l.pos] != '\'' {
		l.add(word, from)
		return nil
	}
	if s != "r" && s != "R" {
		return unsure(from, s, "字符串前缀无法识别")
	}
	return l.raw(from)
}

func (l *rLexer) quoted(from int) error {
	quote := l.src[l.pos]
	for l.pos++; l.pos < len(l.src); l.pos++ {
		switch l.src[l.pos] {
		case '\\':
			l.pos++
		case quote:
			l.pos++
			k := text
			if quote == '`' {
				k = word
			}
			l.add(k, from)
			return nil
		}
	}
	l.pos = len(l.src)
	return unsure(from, "", "字符串没有结束")
}

func (l *rLexer) raw(from int) error {
	quote := l.src[l.pos : l.pos+1]
	l.pos++
	dashes := l.span(func(r rune) bool { return r == '-' })
	if l.end() || !strings.ContainsRune("([{", rune(l.src[l.pos])) {
		return unsure(from, "", "原始字符串的写法无法识别")
	}
	end := string(map[byte]byte{'(': ')', '[': ']', '{': '}'}[l.src[l.pos]]) + dashes + quote
	i := strings.Index(l.rest(), end)
	if i < 0 {
		return unsure(from, "", "字符串没有结束")
	}
	l.pos += i + len(end)
	l.add(text, from)
	return nil
}
