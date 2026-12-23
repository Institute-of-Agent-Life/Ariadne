package impact

import (
	"path"
	"slices"
	"strings"
)

// These run text as code, or read the source, its comments or its line numbers.
// With one of them a comment can reach the result.
var (
	pythonWatched = []string{"eval", "exec", "execfile", "compile", "builtins", "__builtins__", "globals", "__globals__",
		"__file__", "__code__", "__loader__", "__spec__", "__cached__", "inspect", "linecache", "traceback", "tokenize", "dis",
		"symtable", "runpy", "getsource", "getsourcelines", "getcomments", "currentframe", "_getframe", "settrace", "setprofile",
		"co_code", "co_consts", "co_lines", "co_linetable", "co_lnotab", "co_positions", "findCaller"}
	rWatched = []string{"eval", "evalq", "eval.parent", "eval_tidy", "eval_bare", "evaluate", "parse", "parse_expr", "parse_exprs",
		"parse_quo", "parse_quos", "str2lang", "str2expression", "deparse", "deparse1", "dput", "dump", "srcref", "srcfile", "getSrcref",
		"getSrcLines", "getSrcLocation", "getSrcFilename", "getSrcDirectory", "getParseData", "getParseText", "keep.source", "sys.source",
		"sys.function", "sys.call", "sys.calls", "commandArgs", "this.path", "getActiveDocumentContext", "getSourceEditorContext",
		"exec", "current_filename"}
)

const (
	runsText  = "脚本会把文字当代码执行，或读取自己的源代码、注释或行号"
	readsSelf = "脚本里出现了自己的文件名，它可能读取自己的源代码"
)

func (s *source) reflective() (out []doubt) {
	if s.lang == stata {
		return s.stataReflective()
	}
	watched := pythonWatched
	if s.lang == rlang {
		watched = rWatched
	}
	note := func(t token, rule, reason string) { out = append(out, doubt{t.at, t.text, rule, reason}) }
	for i, t := range s.tokens {
		switch t.kind {
		case word:
			name := strings.Trim(t.text, "`")
			if (slices.Contains(watched, name) || strings.Contains(name, "lineno")) && !s.harmless(i) {
				note(t, "reflective", runsText)
			}
			if s.lang == python && name == "argv" && s.follows(i, "[", "0") {
				note(t, "own_name", readsSelf)
			}
		case text:
			// A name in a string can still be looked up and called.
			if inside := unquoted(t.text); slices.Contains(watched, inside) || strings.Contains(inside, "lineno") {
				note(t, "reflective", runsText)
			}
			if s.ownName(t.text) {
				note(t, "own_name", readsSelf)
			}
		}
	}
	for _, t := range s.inner {
		if slices.Contains(watched, t.text) || strings.Contains(t.text, "lineno") {
			note(t, "reflective", runsText)
		}
	}
	return out
}

func unquoted(s string) string {
	return strings.Trim(strings.TrimLeft(s, "rRuUbBfFtT"), `"'`)
}

// ownName finds the name of the script, or a pattern that may match it.
func (s *source) ownName(text string) bool {
	text, name := strings.ToLower(text), strings.ToLower(s.name)
	return strings.Contains(text, name) || strings.Contains(text, path.Ext(name)) && strings.ContainsAny(text, "*?[$^")
}

// follows compares the tokens after i.
func (s *source) follows(i int, want ...string) bool {
	if i+len(want) >= len(s.tokens) {
		return false
	}
	for j, x := range want {
		if s.tokens[i+1+j].text != x {
			return false
		}
	}
	return true
}

func (s *source) before(i int, want ...string) bool {
	return i >= len(want) && s.follows(i-len(want)-1, want...)
}

// harmless knows the few uses of a watched name that never show a comment.
func (s *source) harmless(i int) bool {
	switch name := s.tokens[i].text; {
	case s.lang == python && name == "compile":
		return s.before(i, "re", ".")
	case s.lang == python && name == "__file__":
		return s.directory(i)
	case s.lang == rlang && name == "commandArgs":
		return s.follows(i, "(", "trailingOnly", "=", "TRUE", ")") || s.follows(i, "(", "TRUE", ")")
	case s.lang == rlang && strings.HasPrefix(name, "deparse"):
		return s.follows(i, "(", "substitute", "(") && i+6 < len(s.tokens) && s.tokens[i+4].kind == word && s.follows(i+4, ")", ")")
	}
	return false
}

// directory says that only the directory of the script is asked for.
func (s *source) directory(i int) bool {
	at := i
	for s.before(at, "abspath", "(") || s.before(at, "realpath", "(") {
		if at -= 2; s.before(at, "os", ".", "path", ".") {
			at -= 4
		}
	}
	if s.before(at, "dirname", "(") {
		return true
	}
	if !s.before(i, "Path", "(") || !s.follows(i, ")") {
		return false
	}
	i++
	for s.follows(i, ".", "resolve", "(", ")") || s.follows(i, ".", "absolute", "(", ")") {
		i += 4
	}
	return s.follows(i, ".", "parent") || s.follows(i, ".", "parents")
}
