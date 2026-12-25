package impact

import (
	"bytes"
	"path"
	"slices"
	"strings"
)

// Script is one version of a script. The name tells its language.
type Script struct {
	Name string
	Data []byte
}

type language int

const (
	unknown language = iota
	python
	rlang
	stata
)

func languageOf(name string) language {
	switch strings.ToLower(path.Ext(name)) {
	case ".py":
		return python
	case ".r":
		return rlang
	case ".do", ".ado":
		return stata
	}
	return unknown
}

// CompareScripts tells whether two versions of a script are the same but for
// comments and white space. It reads them and never runs them.
func CompareScripts(old, new Script) Verdict {
	part := path.Base(new.Name)
	missing := []Basis{}
	for _, x := range []struct {
		side string
		Script
	}{{Old, old}, {New, new}} {
		if blank(x.Name) {
			missing = append(missing, Basis{Part: "script", Side: x.side, Rule: "missing", Reason: "没有脚本的文件名"})
		}
		if len(x.Data) == 0 {
			missing = append(missing, Basis{Part: "script", Side: x.side, Rule: "missing", Reason: "没有脚本的内容"})
		}
	}
	if len(missing) > 0 {
		return undecided(missing...)
	}
	if old.Name != new.Name {
		return undecided(Basis{Part: part, Rule: "name", Reason: "脚本的文件名不同，程序可能按文件名读取内容"})
	}
	if bytes.Equal(old.Data, new.Data) {
		return decided([]Basis{{Part: part, Rule: "same_bytes", Reason: "两版内容完全相同"}}, Cosmetic)
	}
	lang := languageOf(new.Name)
	if lang == unknown {
		return undecided(Basis{Part: part, Rule: "language", Reason: "只能比较 Python、R 和 Stata 脚本"})
	}
	a, b := parse(lang, old), parse(lang, new)
	basis := append(a.doubts(part, Old), b.doubts(part, New)...)
	if len(basis) > 0 {
		return undecided(basis...)
	}
	if a.form != b.form {
		return undecided(Basis{Part: part, Rule: "encoding", Reason: "两版的编码、BOM 或换行种类不同"})
	}
	return compare(part, a, b)
}

func compare(part string, a, b *source) Verdict {
	switch {
	case same(a.tokens, b.tokens, nil) && (a.held != nil || b.held != nil):
		out := []Basis{}
		for i, s := range []*source{a, b} {
			if d := s.held; d != nil {
				out = append(out, s.place(part, []string{Old, New}[i], d.at, d.token, d.rule, d.reason))
			}
		}
		return undecided(out...)
	case same(a.tokens, b.tokens, nil):
		return decided([]Basis{{Part: part, Rule: "tokens", Reason: "去掉注释和空白后，代码完全相同"}}, Cosmetic)
	case !same(a.tokens, b.tokens, func(t token) bool { return !t.directs() }):
		return undecided(differ(part, a, b, func(t token) bool { return !t.directs() }, "directive", "改动了会影响运行的指令注释或指令行")...)
	case same(a.tokens, b.tokens, token.directs):
		return undecided(Basis{Part: part, Rule: "directive", Reason: "指令注释换了位置"})
	case a.lang != python && same(loose(a.tokens), loose(b.tokens), nil):
		return undecided(differ(part, a, b, nil, "layout", "只有换行或空格不同，但在这种语言里它们可能改变计算")...)
	case a.lang == python && same(widthless(a.tokens), widthless(b.tokens), nil):
		return undecided(differ(part, a, b, nil, "layout", "只有缩进宽度不同")...)
	case a.lang == python && same(a.tokens, b.tokens, func(t token) bool { return t.kind == docstring }):
		return undecided(differ(part, a, b, nil, "docstring", "只有说明字符串不同，程序可能读取它")...)
	}
	// A mark that may count as well does not matter here. The results have to be made
	// again from the whole new script, so nothing old is kept.
	x, fx := a.filters()
	y, fy := b.filters()
	classes := []Class{}
	if !same(fx, fy, nil) {
		classes = append(classes, Sample)
	}
	if len(classes) == 0 || !same(x, y, nil) {
		classes = append(classes, Value)
	}
	return decided(differ(part, a, b, nil, "tokens", "代码内容不同"), classes...)
}

// same compares two sequences without the tokens that skip names.
func same(a, b []token, skip func(token) bool) bool {
	if skip != nil {
		a, b = slices.DeleteFunc(slices.Clone(a), skip), slices.DeleteFunc(slices.Clone(b), skip)
	}
	return slices.EqualFunc(a, b, token.is)
}

func loose(list []token) (out []token) {
	for _, t := range list {
		if t.gap = ""; t.kind != newline {
			out = append(out, t)
		}
	}
	return out
}

func widthless(list []token) []token {
	list = slices.Clone(list)
	for i := range list {
		if list[i].kind == indent {
			list[i].text = ""
		}
	}
	return list
}

// differ names the first token on either side that the other does not have.
func differ(part string, a, b *source, skip func(token) bool, rule, reason string) []Basis {
	x, y := slices.Clone(a.tokens), slices.Clone(b.tokens)
	if skip != nil {
		x, y = slices.DeleteFunc(x, skip), slices.DeleteFunc(y, skip)
	}
	i := 0
	for i < min(len(x), len(y)) && x[i].is(y[i]) {
		i++
	}
	at := func(s *source, list []token, side string) Basis {
		t := token{kind: newline, at: len(s.text)}
		if i < len(list) {
			t = list[i]
		}
		return s.place(part, side, t.at, t.text, rule, reason)
	}
	return []Basis{at(a, x, Old), at(b, y, New)}
}

// filters takes the statements that choose observations out of the others.
func (s *source) filters() (rest, chosen []token) {
	for _, line := range s.statements() {
		if s.chooses(line) {
			chosen = append(chosen, line...)
		} else {
			rest = append(rest, line...)
		}
	}
	return rest, chosen
}

// statements splits the tokens after each line end or semicolon.
func (s *source) statements() (out [][]token) {
	from := 0
	for i, t := range s.tokens {
		if (t.kind == newline || t.kind == docstring) && t.text != "///" || t.kind == op && t.text == ";" {
			out = append(out, s.tokens[from:i+1])
			from = i + 1
		}
	}
	return append(out, s.tokens[from:])
}

var (
	chosen = []string{"keep", "sample", "subset"}
	filter = []string{"filter", "query", "slice", "dropna", "drop_duplicates", "drop_na", "na.omit", "complete.cases"}
)

func (s *source) chooses(line []token) bool {
	if s.lang == stata {
		places, _ := commands(line)
		for _, i := range places {
			if line[i].text == "if" {
				break // it is not certain where the command behind it begins
			}
			if slices.Contains([]string{"keep", "drop", "sample", "bsample"}, line[i].text) {
				return true
			}
		}
		return false
	}
	for i, t := range line[:max(len(line)-1, 0)] {
		next := line[i+1].text
		if t.kind == word && (slices.Contains(chosen, t.text) && slices.Contains([]string{"=", "(", "<-"}, next) ||
			slices.Contains(filter, t.text) && next == "(") {
			return true
		}
	}
	return false
}
