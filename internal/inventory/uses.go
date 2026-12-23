package inventory

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// use is one place where a script names a file. Without a path the reason says
// why nothing can be said about it.
type use struct {
	path   string
	line   int
	reason string // variable, remote, absolute, pattern, mode or unsupported
	writes bool
}

const mostUses = 10_000 // of one script

// Only these calls are looked at. What they get as a path counts when it is one
// plain string: anything put together while the script runs is not guessed.
var (
	rCalls = regexp.MustCompile(`\b((?:utils|readr|data\.table|haven|readxl|arrow|openxlsx|foreign|sf|vroom|ggplot2|base)::)?(` +
		`read\.csv2?|read\.table|read\.delim2?|read\.dta1?3?|read\.xlsx|read_csv2?|read_tsv|read_delim|read_table|read_excel|read_xlsx?|read_dta|read_sav|read_sas|read_rds|read_parquet|read_feather|read_lines|readLines|readRDS|fread|vroom|st_read|load|source|scan|` +
		`write\.csv2?|write\.table|write\.xlsx|write_csv|write_tsv|write_dta|write_rds|write_parquet|fwrite|saveRDS|save|ggsave|setwd)\s*\(`)
	pythonCalls = regexp.MustCompile(`\b()(` +
		`read_csv|read_table|read_excel|read_stata|read_parquet|read_json|read_pickle|read_feather|read_sas|read_spss|loadtxt|genfromtxt|open|` +
		`to_csv|to_excel|to_stata|to_parquet|to_pickle|to_json|to_feather|savetxt|savefig|chdir)\s*\(`)
	named = regexp.MustCompile(`^\s*([A-Za-z_][\w.]*)\s*=($|[^=])`)
	// open is a function of these modules, and a method of anything else.
	openers   = []string{"io", "gzip", "bz2", "lzma", "codecs", "tarfile"}
	lineEnd   = regexp.MustCompile(`^\r?\n`)
	openMode  = regexp.MustCompile(`^(?:[rwax][bt+]{0,2}|[bt][rwax]\+?|r?U[bt]?|[rwax][:|][a-z0-9*]*)$`)
	pathNames = strings.Fields("file path filepath filepath_or_buffer path_or_buf excel_writer io fname con input filename")
)

const (
	mostArguments = 4096 // bytes of one call
	blanksOf      = " \t\r\n"
)

type literal struct {
	from, to int
	value    string
	plain    bool // what is written is what the script gets
}

// language of the scripts whose calls are known.
func language(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".r":
		return "r"
	case ".py":
		return "python"
	case ".do", ".ado":
		return "stata"
	}
	return ""
}

// uses finds the files that a script names, and whether it changes the folder
// that they are relative to.
func uses(lang, text string) (out []use, moves bool) {
	if lang == "stata" {
		return stataUses(text)
	}
	code, strs := mask(lang, text)
	calls := rCalls
	if lang == "python" {
		calls = pythonCalls
	}
	line, seen := 1, 0
	for _, at := range calls.FindAllStringSubmatchIndex(code, -1) {
		name := code[at[4]:at[5]]
		if owned(lang, code[:at[0]]) {
			continue
		}
		line += strings.Count(text[seen:at[4]], "\n")
		seen = at[4]
		if name == "setwd" || name == "chdir" {
			moves = true
			continue
		}
		x := use{line: line}
		x.writes = writer(name)
		args, ok := arguments(code, at[1])
		value, plain := argument(code, args, strs, x.writes)
		if name == "open" {
			mode, known := 1, false
			on, method := strings.CutSuffix(strings.TrimRight(code[:at[4]], blanksOf), ".")
			if method && !slices.Contains(openers, lastWord(on)) {
				// The path is what it is called on, and the mode comes first.
				mode, value, plain = 0, "", false
				if inside, ok := pathOf(on); ok {
					value, plain = constant(code, inside, strs)
				}
			}
			if x.writes, known = opensToWrite(code, args, strs, mode); ok && plain && !known {
				out = append(out, use{line: line, reason: "mode"})
				continue
			}
		}
		x.path, x.reason = local(value, ok && plain)
		if out = append(out, x); len(out) == mostUses {
			return append(out, use{line: x.line, reason: "unsupported"}), moves // the rest was not looked at
		}
	}
	return out, moves
}

// owned reports a function or a member of the script itself, by what stands
// before its name.
func owned(lang, before string) bool {
	near := strings.TrimRight(before, blanksOf)
	if lang == "python" {
		return near != before && (near == "def" || strings.HasSuffix(near, "def") && !wordByte(near[len(near)-4]))
	}
	return strings.HasSuffix(before, ".") || strings.HasSuffix(near, "$") || strings.HasSuffix(near, "@")
}

// lastWord is the name at the end, with what it is a member of. This and pathOf
// go backwards, so that a script of many calls is not read again for each.
func lastWord(code string) string {
	code = strings.TrimRight(code, blanksOf)
	i := len(code)
	for i > 0 && wordByte(code[i-1]) {
		i--
	}
	return code[i:]
}

// pathOf finds what stands in the brackets of Path(...) at the end.
func pathOf(code string) (inside [2]int, ok bool) {
	code, ok = strings.CutSuffix(strings.TrimRight(code, blanksOf), ")")
	open := strings.LastIndexAny(code, "()")
	if !ok || open < 0 || code[open] == ')' {
		return inside, false
	}
	before, ok := strings.CutSuffix(strings.TrimRight(code[:open], blanksOf), "Path")
	of, member := strings.CutSuffix(strings.TrimRight(before, blanksOf), ".")
	alone := before == "" || !wordByte(before[len(before)-1])
	return [2]int{open + 1, len(code)}, ok && (alone || member && lastWord(of) == "pathlib")
}

func writer(name string) bool {
	return strings.HasPrefix(name, "write") || strings.HasPrefix(name, "to_") || slices.Contains([]string{"fwrite", "saveRDS", "save", "ggsave", "savetxt", "savefig"}, name)
}

var drive = regexp.MustCompile(`^[A-Za-z]:`)

// local says whether a string names one file below the project.
func local(value string, plain bool) (string, string) {
	value = strings.ReplaceAll(value, `\`, "/")
	switch {
	case !plain || value == "" || strings.ContainsAny(value, "\x00\n\r"):
		return "", "variable"
	case strings.HasPrefix(value, "/"), strings.HasPrefix(value, "~"), drive.MatchString(value), strings.HasPrefix(strings.ToLower(value), "file:"):
		return "", "absolute"
	case strings.Contains(value, "://"):
		return "", "remote"
	case strings.ContainsAny(value, "*?"):
		return "", "pattern"
	}
	return path.Clean(value), ""
}

// arguments splits the arguments that start at from.
func arguments(code string, from int) ([][2]int, bool) {
	depth, start := 0, from
	var out [][2]int
	for i := from; i < len(code) && i < from+mostArguments; i++ {
		switch code[i] {
		case '(', '[', '{':
			depth++
		case ',':
			if depth == 0 {
				out, start = append(out, [2]int{start, i}), i+1
			}
		case ')', ']', '}':
			if depth == 0 {
				return append(out, [2]int{start, i}), true
			}
			depth--
		}
	}
	return nil, false
}

// argument picks the path: by its name, or the first unnamed one. A call that
// writes may get its data first, and then the first plain string is the path.
func argument(code string, args [][2]int, strs []literal, writes bool) (string, bool) {
	first := -1
	for i, a := range args {
		m := named.FindStringSubmatchIndex(code[a[0]:a[1]])
		if m == nil {
			if _, plain := constant(code, a, strs); first < 0 && (!writes || plain) {
				first = i
			}
			continue
		}
		if slices.Contains(pathNames, code[a[0]+m[2]:a[0]+m[3]]) {
			return constant(code, [2]int{a[0] + strings.IndexByte(code[a[0]:a[1]], '=') + 1, a[1]}, strs)
		}
	}
	if first < 0 {
		return "", false
	}
	return constant(code, args[first], strs)
}

// constant reads an argument that is nothing but one plain string.
func constant(code string, a [2]int, strs []literal) (string, bool) {
	for a[0] < a[1] && strings.IndexByte(" \t\r\n", code[a[0]]) >= 0 {
		a[0]++
	}
	for a[0] < a[1] && strings.IndexByte(" \t\r\n", code[a[1]-1]) >= 0 {
		a[1]--
	}
	i, ok := slices.BinarySearchFunc(strs, a[0], func(l literal, at int) int { return l.from - at })
	if !ok || strs[i].to != a[1] {
		return "", false
	}
	return strs[i].value, strs[i].plain
}

// opensToWrite is not known when the mode is no plain string, or when it may be
// among arguments that are put together elsewhere.
func opensToWrite(code string, args [][2]int, strs []literal, place int) (writes, known bool) {
	for i, a := range args {
		text := strings.TrimSpace(code[a[0]:a[1]])
		mode := i == place && text != ""
		if m := named.FindStringSubmatchIndex(code[a[0]:a[1]]); m != nil {
			mode = code[a[0]+m[2]:a[0]+m[3]] == "mode"
			a[0] += strings.IndexByte(code[a[0]:a[1]], '=') + 1
		}
		if strings.HasPrefix(text, "*") {
			return false, false
		}
		if mode {
			value, plain := constant(code, a, strs)
			known = plain && openMode.MatchString(value)
			what, _, _ := strings.Cut(strings.ReplaceAll(value, "|", ":"), ":") // behind it stands a compression
			return known && strings.ContainsAny(what, "wax"), known
		}
	}
	return false, true
}

// mask blanks comments and the inside of strings, so that what is left is code
// at its old place. It returns the strings in order.
func mask(lang, text string) (string, []literal) {
	code := []byte(text)
	blank := func(from, to int) {
		for ; from < to; from++ {
			if code[from] != '\n' {
				code[from] = ' '
			}
		}
	}
	var strs []literal
	for i := 0; i < len(text); {
		switch c := text[i]; {
		case c == '#':
			end := until(text, i, '\n')
			blank(i, end)
			i = end
		case c == '\\' && lang == "python" && lineEnd.MatchString(text[i+1:]):
			blank(i, i+1) // the line goes on
			i++
		case c == '`' && lang == "r":
			end := min(until(text, i+1, '`')+1, len(text))
			blank(i, end)
			i = end
		case c == '"' || c == '\'':
			l := stringAt(lang, text, i)
			blank(l.from, l.to)
			code[l.from], code[l.to-1] = '"', '"' // so that the string keeps its place
			strs, i = append(strs, l), l.to
		default:
			i++
		}
	}
	return string(code), strs
}

// until finds the next b from i on, or the end.
func until(text string, i int, b byte) int {
	if k := strings.IndexByte(text[i:], b); k >= 0 {
		return i + k
	}
	return len(text)
}

// stringAt reads the string whose first quote is at i, with its prefix.
func stringAt(lang, text string, i int) literal {
	from := i
	for from > 0 && i-from < 2 && strings.IndexByte("rRbBuUfF", text[from-1]) >= 0 {
		from--
	}
	if from > 0 && wordByte(text[from-1]) {
		from = i // the letters end a longer word
	}
	prefix := strings.ToLower(text[from:i])
	quote, raw := text[i:i+1], strings.Contains(prefix, "r")
	if lang == "r" && prefix != "" && prefix != "r" {
		from, raw = i, false
	}
	if lang == "r" && raw {
		return rawString(text, from, i)
	}
	if triple := strings.Repeat(quote, 3); lang == "python" && strings.HasPrefix(text[i:], triple) {
		quote = triple
	}
	var b strings.Builder
	plain := !strings.Contains(prefix, "f") && !strings.Contains(prefix, "b")
	at := i + len(quote)
	for at < len(text) && !strings.HasPrefix(text[at:], quote) {
		if text[at] == '\\' && at+1 < len(text) {
			if raw {
				b.WriteByte('\\')
			} else if strings.IndexByte(`\'"`, text[at+1]) < 0 {
				plain = false // an escape that is not looked up
			}
			at++
		} else if text[at] == '\n' && lang == "python" && len(quote) == 1 {
			return literal{from, at, "", false}
		}
		b.WriteByte(text[at])
		at++
	}
	if at >= len(text) {
		return literal{from, len(text), "", false}
	}
	return literal{from, at + len(quote), b.String(), plain}
}

// rawString reads r"(...)" with any number of dashes.
func rawString(text string, from, i int) literal {
	open := i + 1
	for open < len(text) && text[open] == '-' {
		open++
	}
	if open < len(text) {
		if k := strings.IndexByte("([{", text[open]); k >= 0 {
			end := ")]}"[k:k+1] + text[i+1:open] + text[i:i+1]
			if n := strings.Index(text[open+1:], end); n >= 0 {
				return literal{from, open + 1 + n + len(end), text[open+1 : open+1+n], true}
			}
		}
	}
	return literal{from, len(text), "", false}
}

func wordByte(b byte) bool {
	return b == '_' || b == '.' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80
}

var (
	stataPrefix = regexp.MustCompile(`^\s*(?:(?:qui(?:etly)?|cap(?:ture)?|noi(?:sily)?)\s*:?\s+)*`)
	stataRead   = regexp.MustCompile(`^(use|merge|append|joinby|insheet|infile|infix|import\s+(?:delimited|excel)|do|run|include)\b`)
	stataWrite  = regexp.MustCompile(`^(sa(?:ve?)|export\s+(?:delimited|excel)|outsheet|graph\s+export)\b`)
	stataUsing  = regexp.MustCompile(`\busing(?:\s|$)`)
	stataMoves  = regexp.MustCompile(`^(cd|chdir)\b`)
	stataEnds   = regexp.MustCompile(`^\s*#d(?:e|el|eli|elim|elimi|elimit)?\s*(;|cr)`)
	extension   = map[string]string{"use": ".dta", "merge": ".dta", "append": ".dta", "joinby": ".dta", "do": ".do", "run": ".do", "include": ".do", "save": ".dta", "sav": ".dta", "sa": ".dta"}
)

func stataUses(text string) (out []use, moves bool) {
	for _, c := range stataCommands(text) {
		code := c.text[len(stataPrefix.FindString(c.text)):]
		if stataMoves.MatchString(code) {
			moves = true
		}
		m, writes := stataRead.FindStringSubmatch(code), false
		if m == nil {
			m, writes = stataWrite.FindStringSubmatch(code), true
		}
		if m == nil {
			continue
		}
		verb := strings.Join(strings.Fields(m[1]), " ")
		names := stataNames(verb, code[len(m[0]):])
		if verb == "save" && names == nil {
			continue // saves the file in use
		}
		if names == nil {
			names = []string{""}
		}
		for _, name := range names {
			if strings.ContainsAny(name, "`$'\"") {
				name = ""
			}
			if name != "" && path.Ext(name) == "" {
				name += extension[verb]
			}
			x := use{line: c.line, writes: writes}
			x.path, x.reason = local(name, name != "")
			if out = append(out, x); len(out) == mostUses {
				return append(out, use{line: x.line, reason: "unsupported"}), moves // the rest was not looked at
			}
		}
	}
	return out, moves
}

// stataNames gives the files that a command names, as they are written. What
// stands in quotes is one name, and no part of the command.
func stataNames(verb, rest string) []string {
	masked, depth := []byte(rest), 0
	for i := 0; i < len(rest); {
		end := stataQuoted(rest, i)
		for k := i; k < end; k++ {
			masked[k] = 'q'
		}
		if end > i {
			i = end
			continue
		}
		switch rest[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth <= 0 {
				rest = rest[:i] // the options
			}
		}
		i++
	}
	code := string(masked[:len(rest)])
	runs := slices.Contains([]string{"do", "run", "include"}, verb) // what follows are arguments
	if at := stataUsing.FindStringIndex(code); at != nil && !runs {
		rest, code = rest[at[1]:], code[at[1]:]
	} else if slices.Contains([]string{"merge", "append", "joinby", "infile", "infix"}, verb) {
		return nil
	}
	var out []string
	for i := 0; i < len(code); {
		if code[i] == ' ' || code[i] == '\t' {
			i++
			continue
		}
		end := i
		for end < len(code) && code[end] != ' ' && code[end] != '\t' {
			end++
		}
		name := rest[i:end]
		for _, q := range [][2]string{{"`\"", "\"'"}, {`"`, `"`}} {
			if inner, ok := strings.CutPrefix(name, q[0]); ok && stataQuoted(name, 0) == len(name) && strings.HasSuffix(inner, q[1]) {
				name = strings.TrimSuffix(inner, q[1])
				break
			}
		}
		if out, i = append(out, name), end; verb != "append" && verb != "merge" {
			break
		}
	}
	return out
}

// stataQuoted finds the end of the string that begins at i, or gives i back. The
// compound quotes may stand around others.
func stataQuoted(s string, i int) int {
	if strings.HasPrefix(s[i:], "`\"") {
		for depth, at := 0, i; at < len(s); at++ {
			switch two := s[at:min(at+2, len(s))]; two {
			case "`\"":
				depth, at = depth+1, at+1
			case "\"'":
				if depth, at = depth-1, at+1; depth == 0 {
					return at + 1
				}
			}
		}
		return len(s)
	}
	if i < len(s) && s[i] == '"' {
		return min(until(s, i+1, '"')+1, len(s))
	}
	return i
}

type stataCommand struct {
	line int // where it begins
	text string
}

// stataCommands splits a script into commands, without comments. A command ends
// with its line unless the line says that it goes on, or a comment runs over the
// end, or the script has chosen the semicolon.
func stataCommands(text string) (out []stataCommand) {
	var b strings.Builder
	line, start, semicolon := 1, 1, false
	flush := func() {
		if m := stataEnds.FindStringSubmatch(b.String()); m != nil {
			semicolon = m[1] == ";"
		} else if strings.TrimSpace(b.String()) != "" {
			out = append(out, stataCommand{start, b.String()})
		}
		b.Reset()
		start = line
	}
	empty := true // nothing but space in the command so far
	put := func(s string) {
		if empty && strings.TrimSpace(s) != "" {
			empty, start = false, line
		}
		b.WriteString(s)
	}
	apart := func(i int) bool { return i == 0 || strings.IndexByte(" \t\n\r", text[i-1]) >= 0 }
	for i := 0; i < len(text); {
		rest := text[i:]
		switch {
		case strings.HasPrefix(rest, "/*"):
			end := stataComment(text, i)
			line += strings.Count(text[i:end], "\n")
			put(" ")
			i = end
		case strings.HasPrefix(rest, "///") && apart(i):
			i = min(until(text, i, '\n')+1, len(text))
			line++
			put(" ")
		case strings.HasPrefix(rest, "//") && apart(i):
			i = until(text, i, '\n')
		case rest[0] == '*' && empty:
			end := until(text, i, '\n')
			for !semicolon && end < len(text) && strings.HasSuffix(strings.TrimRight(text[i:end], " \t\r"), "///") {
				line++
				end = until(text, end+1, '\n')
			}
			if semicolon {
				end = until(text, i, ';')
				line += strings.Count(text[i:end], "\n")
			}
			i = end
		case rest[0] == '"' || strings.HasPrefix(rest, "`\""):
			end := stataQuoted(text, i)
			if stop := until(text, i, '\n'); !semicolon {
				end = min(end, stop)
			}
			put(text[i:end])
			line += strings.Count(text[i:end], "\n")
			i = end
		case rest[0] == '\n' && (!semicolon || stataEnds.MatchString(b.String())), rest[0] == ';' && semicolon:
			flush()
			empty = true
			if rest[0] == '\n' {
				line++
			}
			i++
		case rest[0] == '\n':
			put(" ")
			line++
			i++
		case rest[0] == '\r':
			i++
		default:
			put(rest[:1])
			i++
		}
	}
	flush()
	return out
}

// stataComment finds the end of a comment, which may hold others.
func stataComment(text string, i int) int {
	depth := 0
	for ; i < len(text); i++ {
		switch text[i:min(i+2, len(text))] {
		case "/*":
			depth, i = depth+1, i+1
		case "*/":
			if depth, i = depth-1, i+1; depth == 0 {
				return i + 1
			}
		}
	}
	return len(text)
}
