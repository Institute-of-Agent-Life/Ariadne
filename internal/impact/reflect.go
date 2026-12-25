package impact

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// These run text as code, or read the source, its comments or its line numbers.
// With one of them a comment can reach the result. The console that R reads is the
// script itself while that runs.
var (
	pythonWatched = []string{"eval", "exec", "execfile", "compile", "builtins", "__builtins__", "globals", "__globals__",
		"__file__", "__code__", "__loader__", "__spec__", "__cached__", "inspect", "linecache", "traceback", "tokenize", "dis",
		"symtable", "runpy", "getsource", "getsourcelines", "getcomments", "currentframe", "_getframe", "settrace", "setprofile",
		"co_code", "co_consts", "co_lines", "co_linetable", "co_lnotab", "co_positions", "findCaller", "orig_argv", "pydoc", "help", "getdoc"}
	rWatched = []string{"eval", "evalq", "eval.parent", "eval_tidy", "eval_bare", "evaluate", "parse", "parse_expr", "parse_exprs",
		"parse_quo", "parse_quos", "str2lang", "str2expression", "deparse", "deparse1", "dput", "dump", "srcref", "srcfile", "getSrcref",
		"getSrcLines", "getSrcLocation", "getSrcFilename", "getSrcDirectory", "getParseData", "getParseText", "keep.source", "sys.source",
		"sys.function", "sys.call", "sys.calls", "commandArgs", "this.path", "getActiveDocumentContext", "getSourceEditorContext",
		"exec", "current_filename", "sys.frame", "sys.frames", "ofile", "stdin", "scan", "readLines"}
)

const (
	runsText  = "脚本会把文字当代码执行，或读取自己的源代码、注释或行号"
	readsSelf = "脚本里出现了自己的文件名，它可能读取自己的源代码"
)

func (s *source) reflective() (out []doubt) {
	if s.lang == stata {
		return s.stataReflective()
	}
	out = s.watch(s.tokens)
	for _, list := range s.inner {
		out = append(out, s.watch(list)...)
	}
	return out
}

type tokens []token

// watch looks through the tokens of the script or of one expression in a string.
func (s *source) watch(list tokens) (out []doubt) {
	watched := pythonWatched
	if s.lang == rlang {
		watched = rWatched
	}
	note := func(t token, rule, reason string) { out = append(out, doubt{t.at, t.text, rule, reason}) }
	for i, t := range list {
		switch t.kind {
		case word:
			name := strings.Trim(t.text, "`")
			if (slices.Contains(watched, name) || strings.Contains(name, "lineno")) && !s.harmless(list, i) {
				note(t, "reflective", runsText)
			}
			if s.lang == python && name == "argv" && !list.arguments(i) {
				note(t, "own_name", readsSelf)
			}
		case text:
			// A name in a string can still be looked up and called.
			if inside := s.unquoted(t.text); slices.Contains(watched, inside) || strings.Contains(inside, "lineno") {
				note(t, "reflective", runsText)
			}
			if s.ownName(t.text) || s.lang == python && s.unquoted(t.text) == "argv" {
				note(t, "own_name", readsSelf)
			}
		}
	}
	return out
}

// unquoted is what stands within a string.
func (s *source) unquoted(text string) string {
	if s.lang == rlang && strings.IndexByte("rR", text[0]) >= 0 {
		text = text[2 : len(text)-1]
		n := len(text) - len(strings.TrimLeft(text, "-")) + 1 // the dashes and a bracket
		return text[n : len(text)-n]
	}
	return strings.Trim(strings.TrimLeft(text, "rRuUbBfFtT"), `"'`)
}

// ownName finds the name of the script, or a pattern that may match it.
func (s *source) ownName(text string) bool {
	text = strings.ToLower(text)
	return strings.Contains(text, s.name) || strings.Contains(text, path.Ext(s.name)) && strings.ContainsAny(text, "*?[$^")
}

// follows compares the tokens after i.
func (l tokens) follows(i int, want ...string) bool {
	if i+len(want) >= len(l) {
		return false
	}
	for j, x := range want {
		if l[i+1+j].text != x {
			return false
		}
	}
	return true
}

func (l tokens) before(i int, want ...string) bool {
	return i >= len(want) && l.follows(i-len(want)-1, want...)
}

var positive = regexp.MustCompile(`^[1-9][0-9]*$`)

// arguments knows the only uses of the arguments that leave out the first one, which
// is the script itself: their number, one of the others, or all from one of them on.
func (l tokens) arguments(i int) bool {
	if !l.before(i, "sys", ".") || l.before(i, ".", "sys", ".") {
		return false
	}
	if l.follows(i, "[") && i+2 < len(l) && positive.MatchString(l[i+2].text) {
		return l.follows(i+2, "]") || l.follows(i+2, ":", "]")
	}
	return l.before(i, "len", "(", "sys", ".") && !l.before(i, ".", "len", "(", "sys", ".") && l.follows(i, ")")
}

// harmless knows the few uses of a watched name that never show a comment.
func (s *source) harmless(l tokens, i int) bool {
	switch name := l[i].text; {
	case s.lang == python && name == "compile":
		return l.before(i, "re", ".")
	case s.lang == python && name == "__file__":
		return l.directory(i)
	case s.lang == python && name == "help":
		return l.follows(i, "=") // the text of an option
	case s.lang == rlang && name == "scan":
		return s.file(l.given(i))
	case s.lang == rlang && name == "readLines":
		return slices.ContainsFunc(l.given(i), func(a argument) bool { return len(a.value) > 0 && (a.name == "" || a.name == "con") })
	case s.lang == rlang && name == "commandArgs":
		return l.follows(i, "(", "trailingOnly", "=", "TRUE", ")") || l.follows(i, "(", "TRUE", ")")
	case s.lang == rlang && strings.HasPrefix(name, "deparse"):
		return l.follows(i, "(", "substitute", "(") && i+6 < len(l) && l[i+4].kind == word && l.follows(i+4, ")", ")")
	}
	return false
}

// argument is what a call gets in one place.
type argument struct {
	name  string
	value tokens
}

// given lists the arguments of the call of R after i.
func (l tokens) given(i int) (out []argument) {
	if !l.follows(i, "(") {
		return nil
	}
	depth, one := 0, tokens{}
	for _, t := range l[i+1:] {
		if t.kind == newline || t.kind == directive {
			continue
		}
		if t.kind == op {
			depth += strings.Count(t.text, "(") + strings.Count(t.text, "[") + strings.Count(t.text, "{")
			depth -= strings.Count(t.text, ")") + strings.Count(t.text, "]") + strings.Count(t.text, "}")
		}
		if depth > 1 || t.text != "," && depth == 1 {
			one = append(one, t)
			continue
		}
		a := argument{value: one[1:]} // without the bracket or comma
		if len(a.value) > 1 && a.value[1].text == "=" {
			a.name, a.value = strings.Trim(a.value[0].text, "`'\""), a.value[2:]
		}
		out, one = append(out, a), tokens{t}
		if depth == 0 {
			break
		}
	}
	return out
}

// file says that what scan reads is named in the script. Without a name it reads the
// console.
func (s *source) file(list []argument) bool {
	i := slices.IndexFunc(list, func(a argument) bool { return a.name == "file" })
	if i < 0 && len(list) > 0 && list[0].name == "" {
		i = 0
	}
	return i >= 0 && len(list[i].value) == 1 && list[i].value[0].kind == text && s.unquoted(list[i].value[0].text) != ""
}

// directory says that only the directory of the script is asked for.
func (l tokens) directory(i int) bool {
	at := i
	for l.before(at, "abspath", "(") || l.before(at, "realpath", "(") {
		if at -= 2; l.before(at, "os", ".", "path", ".") {
			at -= 4
		}
	}
	if l.before(at, "dirname", "(") {
		return true
	}
	if !l.before(i, "Path", "(") || !l.follows(i, ")") {
		return false
	}
	i++
	for l.follows(i, ".", "resolve", "(", ")") || l.follows(i, ".", "absolute", "(", ")") {
		i += 4
	}
	return l.follows(i, ".", "parent") || l.follows(i, ".", "parents")
}
