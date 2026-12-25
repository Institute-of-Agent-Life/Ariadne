package impact

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// stataLexer reads a do-file. White space between two words can matter to a
// command, so it is kept, and only that around comments and line ends is not.
type stataLexer struct {
	lexer
	gap     []byte
	started bool // whether the current command has a token
	semi    bool // whether a semicolon ends a command
	data    bool // whether these are data lines, where a star is a value
	block   bool // whether a block comment opened the current command
}

var (
	delimiter = regexp.MustCompile(`^#d(?:e|el|eli|elim|elimi|elimit)?[ \t]+(;|cr)[ \t]*$`)
	input     = regexp.MustCompile(`^inp(?:u|ut)?$`)
	version   = regexp.MustCompile(`^vers(?:i|io|ion)?$`)
	foreign   = regexp.MustCompile(`^(?:mata|python|java)$`)
	prefixes  = regexp.MustCompile(`^(?:qui(?:e|et|etl|etly)?|n(?:o|oi|ois|oisi|oisil|oisily)?|cap(?:t|tu|tur|ture)?)$`)
	// Behind these another command follows a colon.
	colons = regexp.MustCompile(`^(?:vers(?:i|io|ion)?|by|bys(?:o|or|ort)?|statsby|bootstrap|bs|jackknife|jknife|simul(?:a|at|ate)?|permute|roll(?:i|in|ing)?|svy|stepwise|sw|xi|mi|nestreg|mfp|fp|collect|frames?|bayes|fmm|eststo)$`)
	keeper = regexp.MustCompile(`^(?:loc(?:a|al)?|gl(?:o|ob|oba|obal)?)$`)
)

func (l *stataLexer) run() error {
	for !l.end() {
		if err := l.next(); err != nil {
			return err
		}
	}
	if l.started {
		l.lines()
	}
	return l.fixed()
}

func (l *stataLexer) next() error {
	from, c := l.pos, l.src[l.pos]
	free := from == 0 || strings.IndexByte(" \t\n", l.src[from-1]) >= 0
	switch {
	case c == ' ' || c == '\t':
		l.pos++
		l.gap = append(l.gap, c)
	case c == '\n':
		l.pos++
		if l.gap = append(l.gap, '\n'); !l.semi {
			l.finish(from)
		}
	case l.has("/*"):
		return l.enclosed(free)
	case l.has("*/"):
		return unsure(from, "*/", "注释结束符没有对应的开头")
	case l.has("//") && free:
		return l.trailing()
	case c == '*' && !l.started:
		return l.star()
	case c == '#' && !l.started:
		return l.delimit()
	case c == ';' && l.semi:
		l.pos++
		l.lines()
		l.emit(newline, from)
		l.started, l.block = false, false
	case c == '"':
		return l.simple()
	case l.has("`\""):
		return l.compound()
	case c == '`':
		if err := l.expand(); err != nil {
			return err
		}
		l.emit(macro, from)
	default:
		s := l.span(func(r rune) bool {
			return r == '_' || r == '.' || letter(r) || r < 0x80 && digit(byte(r)) || r >= 0x80 && unicode.IsLetter(r)
		})
		if s != "" {
			l.emit(word, from)
			return nil
		}
		if c <= ' ' || c > '~' {
			return unsure(from, string([]rune(l.rest())[:1]), "有无法识别的字符")
		}
		l.pos++
		l.emit(op, from)
	}
	return nil
}

func (l *stataLexer) emit(k kind, from int) {
	if !l.started {
		l.gap = nil // the indentation of a command means nothing
	}
	l.tokens = append(l.tokens, token{kind: k, text: l.src[from:l.pos], gap: string(l.gap), at: from})
	l.gap, l.started = nil, true
}

// finish ends a command at the end of its line. White space at the end can
// become a part of a macro.
func (l *stataLexer) finish(at int) {
	if l.started {
		t := token{kind: newline, text: "\n", at: at}
		if command := l.lines(); len(l.gap) > 1 && l.last().kind != text && slices.ContainsFunc(command, func(t token) bool { return keeper.MatchString(t.text) }) {
			t.gap = " "
		}
		l.tokens = append(l.tokens, t)
	}
	l.gap, l.started, l.block = nil, false, false
}

// lines tells at the end of a command whether data lines follow, and returns the
// command. One that may be any command can begin data or another language, where a
// comment of Stata is none.
func (l *stataLexer) lines() []token {
	list := l.command()
	if l.data {
		l.data = len(list) != 1 || list[0].text != "end"
		return list
	}
	places, unknown := commands(list)
	l.data = slices.ContainsFunc(places, func(i int) bool { return input.MatchString(list[i].text) })
	if unknown >= 0 {
		l.hold(list[unknown].at, list[unknown].text, "command", "这里可能是任何命令，后面的注释可能是数据或别的语言")
	}
	return list
}

// command is what the current command has so far.
func (l *stataLexer) command() []token {
	i := len(l.tokens)
	for i > 0 && (l.tokens[i-1].kind != newline || l.tokens[i-1].text == "///") {
		i--
	}
	return l.tokens[i:]
}

// enclosed passes a comment between marks. Stata nests them, and it is not
// certain what one does to a word that it touches.
func (l *stataLexer) enclosed(free bool) error {
	from := l.pos
	if l.data {
		return unsure(from, "/*", "数据行里的注释符号无法确定是注释还是数据")
	}
	i := strings.Index(l.src[from+2:], "*/")
	if i < 0 {
		return unsure(from, "/*", "注释没有结束")
	}
	body := l.src[from+2 : from+2+i]
	if strings.Contains(body, "/*") || strings.HasSuffix(body, "/") {
		return unsure(from, "/*", "注释里还有注释开头")
	}
	if l.pos = from + i + 4; !free || !l.end() && strings.IndexByte(" \t\n", l.src[l.pos]) < 0 {
		return unsure(from, "/*", "注释紧贴着代码")
	}
	if l.gap = append(l.gap, "/**/"...); strings.Contains(body, "\n") {
		l.gap = append(l.gap, '\n')
	}
	l.block = !l.started
	return hidden(from+2, body)
}

// trailing passes a comment up to the end of the line. Three slashes also join
// the next line.
func (l *stataLexer) trailing() error {
	from := l.pos
	s, err := l.comment()
	switch {
	case err != nil:
		return err
	case l.semi || l.data:
		// It is not certain that this is a comment while semicolons end commands,
		// or among data.
		l.emit(directive, from)
	case strings.Contains(after(s), "/*") || strings.Contains(after(s), "*/") || strings.Contains(after(s), "///"):
		return unsure(from, "//", "行尾注释里有别的注释符号，可能延伸到下一行")
	case strings.HasPrefix(s, "///"):
		if l.end() {
			return unsure(from, "///", "续行符后面没有内容")
		}
		if l.pos++; l.started {
			l.tokens = append(l.tokens, token{kind: newline, text: "///", at: from})
			l.gap = nil
		}
	}
	return nil
}

func after(comment string) string { return strings.TrimLeft(comment, "/") }

// star passes a command that is a comment. A macro in it is still expanded, and
// another mark in it can reach the next line.
func (l *stataLexer) star() error {
	from := l.pos
	if l.block {
		return unsure(from, "*", "注释后面的星号无法确定是注释还是乘号")
	}
	var s string
	if l.semi {
		i := strings.IndexByte(l.rest(), ';')
		if i < 0 {
			return unsure(from, "*", "注释没有结束")
		}
		s = l.src[from : from+i]
		l.pos += i
	} else {
		s = l.line()
		l.pos += len(s)
	}
	if strings.Contains(s, "/*") || strings.Contains(s, "*/") || strings.Contains(s, "///") {
		return unsure(from, "*", "星号注释里有别的注释符号，可能延伸到下一行")
	}
	if l.semi || l.data || strings.ContainsAny(s, "`$") || strings.HasPrefix(s, "*!") {
		l.emit(directive, from)
		return nil
	}
	return hidden(from, s)
}

func (l *stataLexer) delimit() error {
	from, s := l.pos, l.line()
	m := delimiter.FindStringSubmatch(s)
	if m == nil {
		return unsure(from, "#", "行首的 # 无法识别")
	}
	l.pos += len(s)
	l.emit(directive, from)
	l.tokens = append(l.tokens, token{kind: newline, text: "\n", at: l.pos})
	l.semi, l.started, l.gap = m[1] == ";", false, nil
	return nil
}

func (l *stataLexer) simple() error {
	from := l.pos
	l.pos++
	end := strings.IndexByte(l.rest(), '"')
	for !l.end() && l.src[l.pos] != '"' && l.src[l.pos] != '\n' {
		if l.src[l.pos] == '`' {
			if err := l.expand(); err != nil {
				return err
			}
			continue
		}
		l.pos++
	}
	if l.pos != from+1+end { // also if there is no such quote in this line
		return unsure(from, `"`, "引号没有结束，或和宏的引号混在一起")
	}
	if l.pos++; l.has("'") {
		return unsure(from, `"'`, "引号没有结束，或和宏的引号混在一起")
	}
	l.emit(text, from)
	return nil
}

// compound takes a string between double marks, which can hold others.
func (l *stataLexer) compound() error {
	from, depth := l.pos, 0
	for !l.end() && l.src[l.pos] != '\n' {
		switch {
		case l.has("`\""):
			if depth++; depth > deepest {
				return &doubt{from, "", "limit", "引号嵌套太深，没有比较"}
			}
			l.pos += 2
		case l.has("\"'"):
			l.pos += 2
			if depth--; depth == 0 {
				l.emit(text, from)
				return nil
			}
		default:
			l.pos++
		}
	}
	return unsure(from, "`\"", "复合引号没有结束")
}

// expand passes a macro. The end must be the same whether or not quotes in it
// are heeded.
func (l *stataLexer) expand() error {
	from, depth, quotes := l.pos, 0, 0
	for ; !l.end() && l.src[l.pos] != '\n'; l.pos++ {
		switch l.src[l.pos] {
		case '`':
			if depth++; depth > deepest {
				return &doubt{from, "", "limit", "宏嵌套太深，没有比较"}
			}
		case '"':
			quotes++
		case '\'':
			if quotes%2 == 1 {
				return unsure(from, "`", "宏里的引号无法确定在哪里结束")
			}
			if depth--; depth == 0 {
				l.pos++
				if s := l.src[from:l.pos]; strings.Contains(s, "/*") || strings.Contains(s, "*/") || strings.Contains(s, "//") {
					return unsure(from, "`", "宏里有注释符号")
				}
				return nil
			}
		}
	}
	return unsure(from, "`", "宏没有结束")
}

// commands gives the words in a line that can be a command: its start, one after a
// prefix, and any behind a condition without a block. It also gives the first place
// where one can stand that is a macro or not known, or -1. A macro before the colon
// of a prefix can hold that colon and the command.
func commands(line []token) (places []int, unknown int) {
	for len(line) > 0 && line[len(line)-1].kind == newline {
		line = line[:len(line)-1]
	}
	expands := func(t token) bool { return t.kind == macro || t.text == "$" }
	start, anywhere, colon := true, false, false
	unknown = -1
	for i, t := range line {
		if start || anywhere {
			known := t.kind == word || t.kind == newline || t.kind == directive || strings.Contains("{}!:", t.text) || !start
			joined := t.kind == word && i+1 < len(line) && line[i+1].gap == "" && expands(line[i+1])
			if unknown < 0 && (!known || expands(t) || joined) {
				unknown = i
			}
			if t.kind == word {
				places = append(places, i)
			}
		}
		if colon = t.text != ":" && (colon || start && t.kind == word && colons.MatchString(t.text)); colon && unknown < 0 && expands(t) {
			unknown = i
		}
		anywhere = anywhere || start && t.text == "if" && line[len(line)-1].text != "{"
		block := t.text == "{" && (i == 0 || line[i-1].text != "$")
		start = t.text == ":" || block || start && (t.kind == newline || t.text == "}" || t.text == "else" || prefixes.MatchString(t.text))
	}
	return places, unknown
}

// fixed marks the lines that set how the others are read.
func (l *stataLexer) fixed() error {
	for _, line := range (&source{tokens: l.tokens}).statements() {
		sets := false
		places, _ := commands(line)
		for _, i := range places {
			if foreign.MatchString(line[i].text) {
				return unsure(line[i].at, line[i].text, "脚本里嵌有另一种语言")
			}
			sets = sets || version.MatchString(line[i].text)
		}
		for j := range line {
			line[j].sets = sets && line[j].kind != newline
		}
	}
	return nil
}

func (s *source) stataReflective() (out []doubt) {
	stem := strings.TrimSuffix(strings.TrimSuffix(s.name, ".do"), ".ado")
	for _, line := range s.statements() {
		runs := false
		var b strings.Builder
		for i, t := range line {
			b.WriteString(t.gap + strings.ToLower(t.text))
			if t.kind == word && slices.Contains([]string{"do", "ru", "run", "inc", "incl", "inclu", "includ", "include"}, t.text) {
				runs = true
			}
			if t.kind == word && slices.Contains([]string{"eval", "exec"}, t.text) && i+1 < len(line) && line[i+1].text == "(" ||
				runs && t.kind != newline && strings.ContainsAny(t.text, "`$") {
				out = append(out, doubt{t.at, t.text, "reflective", runsText})
			}
		}
		if whole := b.String(); s.ownName(whole) || runs && strings.Contains(whole, stem) {
			out = append(out, doubt{line[0].at, line[0].text, "own_name", readsSelf})
		}
	}
	return out
}
