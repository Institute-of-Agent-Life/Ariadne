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
	reason string // variable, remote, absolute, pattern or unsupported
	writes bool
}

const mostUses = 10_000 // of one script

// Only these calls are looked at. What they get as a path counts when it is one
// plain string: anything put together while the script runs is not guessed.
var (
	rCalls = regexp.MustCompile(`(^|[^\w.$])((?:utils|readr|data\.table|haven|readxl|arrow|openxlsx|foreign|sf|vroom|ggplot2|base)::)?(` +
		`read\.csv2?|read\.table|read\.delim2?|read\.dta1?3?|read\.xlsx|read_csv2?|read_tsv|read_delim|read_table|read_excel|read_xlsx?|read_dta|read_sav|read_sas|read_rds|read_parquet|read_feather|read_lines|readLines|readRDS|fread|vroom|st_read|load|source|scan|` +
		`write\.csv2?|write\.table|write\.xlsx|write_csv|write_tsv|write_dta|write_rds|write_parquet|fwrite|saveRDS|save|ggsave|setwd)\s*\(`)
	pythonCalls = regexp.MustCompile(`(^|[^\w])()(` +
		`read_csv|read_table|read_excel|read_stata|read_parquet|read_json|read_pickle|read_feather|read_sas|read_spss|loadtxt|genfromtxt|open|` +
		`to_csv|to_excel|to_stata|to_parquet|to_pickle|to_json|to_feather|savetxt|savefig|chdir)\s*\(`)
	named     = regexp.MustCompile(`^\s*([A-Za-z_][\w.]*)\s*=($|[^=])`)
	defines   = regexp.MustCompile(`\bdef\s+$`)
	pathNames = strings.Fields("file path filepath filepath_or_buffer path_or_buf excel_writer io fname con input filename")
)

const mostArguments = 4096 // bytes of one call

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
		name := code[at[6]:at[7]]
		if defines.MatchString(code[max(0, at[6]-16):at[6]]) {
			continue
		}
		line += strings.Count(text[seen:at[6]], "\n")
		seen = at[6]
		if name == "setwd" || name == "chdir" {
			moves = true
			continue
		}
		x := use{line: line}
		x.writes = writer(name)
		args, ok := arguments(code, at[1])
		value, plain := argument(code, args, strs, x.writes)
		if name == "open" && ok && opensToWrite(code, args, strs) {
			x.writes = true
		}
		x.path, x.reason = local(value, ok && plain)
		if out = append(out, x); len(out) == mostUses {
			return append(out, use{line: x.line, reason: "unsupported"}), moves // the rest was not looked at
		}
	}
	return out, moves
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

func opensToWrite(code string, args [][2]int, strs []literal) bool {
	for i, a := range args {
		mode := i == 1
		if m := named.FindStringSubmatchIndex(code[a[0]:a[1]]); m != nil {
			mode = code[a[0]+m[2]:a[0]+m[3]] == "mode"
			a[0] += strings.IndexByte(code[a[0]:a[1]], '=') + 1
		}
		if value, plain := constant(code, a, strs); mode && plain && strings.ContainsAny(value, "wax") {
			return true
		}
	}
	return false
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
	stataRead   = regexp.MustCompile(`^(use|merge|append|joinby|insheet|infile|infix|import\s+(?:delimited|excel)|do|run|include)\b(.*)$`)
	stataWrite  = regexp.MustCompile(`^(sa(?:ve?)|export\s+(?:delimited|excel)|outsheet|graph\s+export)\b(.*)$`)
	stataUsing  = regexp.MustCompile(`\busing\s+(.*)$`)
	stataName   = regexp.MustCompile(`^\s*(?:"([^"]*)"|([^\s,"]+))`)
	stataMoves  = regexp.MustCompile(`^(cd|chdir)\b`)
	extension   = map[string]string{"use": ".dta", "merge": ".dta", "append": ".dta", "joinby": ".dta", "do": ".do", "run": ".do", "include": ".do", "save": ".dta", "sav": ".dta", "sa": ".dta"}
)

func stataUses(text string) (out []use, moves bool) {
	block, joined := false, false
	for i, line := range strings.Split(text, "\n") {
		line, block = stataCode(strings.TrimSuffix(line, "\r"), block, joined)
		// The rest of a command that goes on over several lines names no command.
		skip := joined
		joined = strings.HasSuffix(line, "///")
		line = strings.TrimSuffix(line, "///")
		line = line[len(stataPrefix.FindString(line)):]
		if skip || line == "" {
			continue
		}
		if stataMoves.MatchString(line) {
			moves = true
		}
		m, writes := stataRead.FindStringSubmatch(line), false
		if m == nil {
			m, writes = stataWrite.FindStringSubmatch(line), true
		}
		if m == nil {
			continue
		}
		verb, rest := strings.Join(strings.Fields(m[1]), " "), m[2]
		if u := stataUsing.FindStringSubmatch(rest); u != nil {
			rest = u[1]
		} else if slices.Contains([]string{"merge", "append", "joinby", "infile", "infix"}, verb) {
			rest = ""
		}
		x := use{line: i + 1, writes: writes}
		name := stataName.FindStringSubmatch(rest)
		if verb == "save" && name == nil {
			continue // saves the file in use
		}
		value := ""
		if name != nil {
			value = name[1] + name[2]
		}
		if joined && name == nil || strings.ContainsAny(value, "`$'") {
			value = ""
		}
		if value != "" && path.Ext(value) == "" {
			value += extension[verb]
		}
		x.path, x.reason = local(value, value != "")
		if out = append(out, x); len(out) == mostUses {
			return append(out, use{line: x.line, reason: "unsupported"}), moves // the rest was not looked at
		}
	}
	return out, moves
}

// stataCode drops comments. block says whether the line starts inside /* */.
func stataCode(line string, block, joined bool) (string, bool) {
	if !block && !joined && strings.HasPrefix(strings.TrimSpace(line), "*") {
		return "", false
	}
	var b strings.Builder
	quoted := false
	for i := 0; i < len(line); i++ {
		two := line[i:min(i+2, len(line))]
		switch {
		case block:
			if two == "*/" {
				block, i = false, i+1
			}
		case line[i] == '"':
			quoted = !quoted
			b.WriteByte('"')
		case !quoted && two == "/*":
			block, i = true, i+1
		case !quoted && strings.HasPrefix(line[i:], "///") && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t'):
			b.WriteString("///")
			return b.String(), false
		case !quoted && two == "//" && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t'):
			return b.String(), false
		default:
			b.WriteByte(line[i])
		}
	}
	return b.String(), block
}
