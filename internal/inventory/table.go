package inventory

import (
	"bytes"
	"cmp"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	ErrFormat = errors.New("无法按固定规则解析这个文件：需要 UTF-8 的 CSV、TSV、LaTeX 或 HTML 表格")
	ErrLayout = errors.New("无法按固定规则认出各栏，请指定单元格")
)

// Spot is a row and a column of a table, both counted from one.
type Spot [2]int

// Cell is one cell. An unclear one keeps its source text.
type Cell struct {
	At      Spot   `json:"at"`
	Span    Spot   `json:"span"` // rows and columns that it covers
	Text    string `json:"text"`
	Unclear bool   `json:"unclear"`

	from, to int // bytes of the file
}

// Table is one table of a file.
type Table struct {
	Number int    `json:"number"` // in the file, from one
	Rows   int    `json:"rows"`
	Cols   int    `json:"cols"`
	Cells  []Cell `json:"cells"`

	places  map[Spot]int      // the cell at each place, spans included
	body    int               // the first row with numbers
	counts  map[string][]Spot // the header cells that name a count, by their ending
	totals  []int             // the rows that are called a count
	reaches map[int][]int     // what reach has found
	looked  int               // of tests: how often a cell or a header was looked at for a count
	errors  string            // the opening brackets that hold standard errors, as the notes say
	firsts  []int             // of each row, the first column behind the names that shows something
	widths  []int             // of each row, its last column
	plain   bool              // everything in the file is seen, also a cell that is unclear
	beside  []string          // what is written around the table and belongs to it
}

const mostSpan = 999 // beyond any table that somebody reads

func (t *Table) at(s Spot) *Cell {
	if i, ok := t.places[s]; ok {
		return &t.Cells[i]
	}
	return nil
}

// add places a cell. left counts the places that may still be filled.
func (t *Table) add(c Cell, left *int) error {
	if c.Span[0] > mostSpan || c.Span[1] > mostSpan {
		return &Limit{"单元格跨越过多行列", ""}
	}
	if *left -= c.Span[0] * c.Span[1]; *left < 0 {
		return &Limit{"单元格过多", ""}
	}
	if t.places == nil {
		t.places = map[Spot]int{}
	}
	for r := range c.Span[0] {
		for k := range c.Span[1] {
			s := Spot{c.At[0] + r, c.At[1] + k}
			if i, taken := t.places[s]; taken {
				// Two cells in one place: neither is known to be the one that is seen.
				t.Cells[i].Unclear, c.Unclear = true, true
				continue
			}
			t.places[s] = len(t.Cells)
		}
	}
	t.Rows, t.Cols = max(t.Rows, c.At[0]+c.Span[0]-1), max(t.Cols, c.At[1]+c.Span[1]-1)
	t.Cells = append(t.Cells, c)
	return nil
}

func (t *Table) doubt() {
	for i := range t.Cells {
		t.Cells[i].Unclear = true
	}
}

// kinds of a source by its extension. What is seen in an image or in running
// text can only be copied by hand.
var sourceKinds = map[string]string{
	".csv": "table", ".tsv": "table", ".tab": "table", ".tex": "table", ".html": "table", ".htm": "table",
	".png": "image", ".jpg": "image", ".jpeg": "image", ".gif": "image", ".tif": "image", ".tiff": "image", ".bmp": "image", ".webp": "image",
	".pbm": "image", ".pgm": "image", ".ppm": "image", ".svg": "image", ".eps": "image", ".pdf": "image",
	".txt": "text", ".md": "text", ".log": "text",
}

func sourceKind(rel string) string { return sourceKinds[strings.ToLower(path.Ext(rel))] }

// parse reads the tables of a file by fixed rules. cells bounds them all.
func parse(rel string, raw []byte, cells int) ([]*Table, error) {
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return nil, ErrFormat
	}
	var tables []*Table
	var err error
	switch strings.ToLower(path.Ext(rel)) {
	case ".csv":
		tables, err = parseCSV(raw, ',', cells)
	case ".tsv", ".tab":
		tables, err = parseCSV(raw, '\t', cells)
	case ".tex":
		tables, err = parseLaTeX(raw, cells)
	case ".html", ".htm":
		tables, err = parseHTML(raw, cells)
	}
	if err == nil && !slices.ContainsFunc(tables, func(t *Table) bool { return len(t.Cells) > 0 }) {
		err = ErrFormat
	}
	exact := err == nil && len(tables) == 1 && tables[0].plain
	for i, t := range tables {
		t.Number = i + 1
		t.align(exact)
		t.body = t.begin()
		t.count()
		t.errors = brackets(t.notes())
		for k := range t.Cells {
			if c := &t.Cells[k]; c.Unclear {
				c.Text = strings.TrimSpace(string(raw[c.from:c.to]))
			}
		}
	}
	return tables, err
}

// count finds what the table calls a count.
func (t *Table) count() {
	t.counts = map[string][]Spot{}
	for _, c := range t.Cells {
		if c.Unclear {
			continue
		}
		if c.At[1] == 1 && countRow.MatchString(c.Text) {
			t.totals = append(t.totals, c.At[0])
		}
		if m := countHead.FindStringSubmatch(c.Text); m != nil && c.At[0] < t.body {
			t.counts[m[1]] = append(t.counts[m[1]], c.At)
		}
	}
}

// notes are the lines in which a table explains itself. What is not known to be
// seen does not count.
func (t *Table) notes() []string {
	lines, last := slices.Clone(t.beside), 0
	var line strings.Builder
	end := func() {
		if line.Len() > 0 {
			lines = append(lines, line.String())
			line.Reset()
		}
	}
	for _, c := range t.Cells {
		if c.Text == "" || c.Unclear && !t.plain {
			continue
		}
		if c.At[0] != last {
			end()
			last = c.At[0]
		} else {
			line.WriteString(", ")
		}
		line.WriteString(c.Text)
	}
	end()
	return lines
}

// What stands in brackets is a standard error only when a sentence of the notes says
// so in one of a few fixed ways. Any other sentence about brackets, and any doubt
// beside it, makes all of them worthless.
var (
	says = func() []*regexp.Regexp {
		words := strings.NewReplacer(
			"NOTE", `(?:notes?[:.]?,? ?)?`,
			"KIND", `(?:the )?((?:square |round )?brackets|parenthes[ei]s)`,
			"SE", `(?:(?:heteroskedasticity-|cluster-)?robust |clustered )?(?:standard errors?|std\.? ?err(?:or)?s?\.?)`,
			"BY", `(?:,? (?:clustered|adjusted) (?:by|at|on) (?:the )?[a-z]+(?: level)?,?)?`,
			"STARS", `(?:, ?\*[*†‡+ p<>=.,，0-9]*)?`,
			"注", `(?:[注註][:：]? ?)?`, "括", `([圆圓小方]?括[号號])`, "误", `(?:(?:稳健|穩健|聚类|聚類)的?)?(?:标准误|標準誤)`, "内", `(?:[内內中里裡])`)
		var out []*regexp.Regexp
		for _, s := range []string{
			`NOTE(?:this table has )?SEBY(?: are)?(?: reported| shown| given)? in KINDSTARS`,
			`NOTEKIND (?:contain|show|report|give) SEBYSTARS`,
			`NOTE(?:the )?(?:numbers|values|figures) in KIND are SEBYSTARS`,
			`注括内(?:的?(?:数字|數字|数值|數值))?(?:为|為|是)误`,
			`注误(?:在|报告于|報告於|列于|列於)括内`,
		} {
			out = append(out, regexp.MustCompile(`(?i)^\s*`+words.Replace(s)+`\s*$`))
		}
		return out
	}()
	aboutBrackets = regexp.MustCompile(`(?i)parenthes|bracket|括[号號弧]|[(（\[［][ …]*[)）\]］] ?(?:are|is|contain|show|report|give|[:：=为為是])`)
	saysOther     = regexp.MustCompile(`(?i)\b[tz][- ]?(?:stat|value|ratio)|[tzp] ?值|confidence interval|\bCIs?\b|置信区间|置信區間`)
	takesBack     = regexp.MustCompile(`(?i)\b(?:not|no|never|neither|nor|without|rather|instead|except|cannot|omitted|only)\b|n['’]t\b|\b(?:whether|if|unless|may|might|maybe|perhaps|possibly|false|wrong|untrue)\b|不|非|没|沒|未|无|無|否|可能|如果|错|錯|仅|僅|只`)
	asks          = regexp.MustCompile(`[?？]|吗|嗎|是否`)
	denies        = regexp.MustCompile(`(?i)^\W*(?:no|not|never|false|wrong|untrue)\b[^,]*$|^\s*(?:不|并非|否|错|錯)`)
	sentence      = regexp.MustCompile(`[。;；\n!！]|\.(?:\s|$)`)
	fewWords      = regexp.MustCompile(`(?i)(std|err|s\.e|no|obs)\.`)
)

// brackets gives the opening brackets that hold standard errors.
func brackets(notes []string) string {
	round, square := false, false
	for i, text := range notes {
		text = fewWords.ReplaceAllString(strings.Join(strings.Fields(text), " "), "$1")
		if saysOther.MatchString(text) {
			return ""
		}
		if !aboutBrackets.MatchString(text) {
			continue
		}
		if asks.MatchString(text) || i+1 < len(notes) && denies.MatchString(notes[i+1]) {
			return ""
		}
		parts := sentence.Split(text, -1)
		for k, part := range parts {
			if !aboutBrackets.MatchString(part) {
				continue
			}
			kind := saidKind(part)
			if kind == "" || takesBack.MatchString(strings.Join(parts[max(0, k-1):min(k+2, len(parts))], ". ")) {
				return ""
			}
			switch {
			case strings.HasPrefix(kind, "square"), strings.HasPrefix(kind, "方"):
				square = true
			case strings.HasPrefix(kind, "bracket"), strings.HasPrefix(kind, "括"):
				round, square = true, true // the word stands for either
			default:
				round = true
			}
		}
	}
	open := ""
	if round {
		open = "(（"
	}
	if square {
		open += "[［"
	}
	return open
}

// saidKind gives the brackets that a sentence says to hold standard errors.
func saidKind(sentence string) string {
	for _, p := range says {
		if m := p.FindStringSubmatch(sentence); m != nil {
			return strings.ToLower(m[1])
		}
	}
	return ""
}

// parseCSV splits rows itself, because it needs the place of every field and
// goes on after one with wrong quotes.
func parseCSV(raw []byte, comma byte, left int) ([]*Table, error) {
	i, n := 0, 0
	if bytes.HasPrefix(raw, []byte("\ufeff")) {
		i = 3
	}
	var rows [][]Cell
	var row []Cell
	for i < len(raw) {
		c, next := csvField(raw, i, comma)
		if n++; n > left {
			return nil, &Limit{"单元格过多", ""}
		}
		c.At, c.Span = Spot{len(rows) + 1, len(row) + 1}, Spot{1, 1}
		row, i = append(row, c), next
		if i == len(raw) || raw[i] == '\n' {
			rows, row = append(rows, row), nil
		}
		i++
	}
	if row != nil { // the last field is empty and has no line end
		rows = append(rows, append(row, Cell{At: Spot{len(rows) + 1, len(row) + 1}, Span: Spot{1, 1}, from: len(raw), to: len(raw)}))
	}
	t := &Table{plain: true}
	for _, row := range rows {
		for _, c := range row {
			if err := t.add(c, &left); err != nil {
				return nil, err
			}
		}
	}
	return []*Table{t}, nil
}

// align doubts the rows that do not have the cells of the header, because one too
// many or too few moves the numbers behind it. exact is for formats in which each
// row writes all its cells down. Elsewhere those at the end may be left out. The
// header is the row that names estimates and errors, or else what most rows look
// like, or the first row where that is not exact. A row with a single text is a
// title or a note. A single number is none, and is where the header says only if
// nothing before it was left out.
func (t *Table) align(exact bool) {
	texts, width := make([]int, t.Rows+1), make([]int, t.Rows+1)
	t.widths, t.firsts = width, make([]int, t.Rows+1)
	estimates, errors, lone := make([]bool, t.Rows+1), make([]bool, t.Rows+1), make([]bool, t.Rows+1)
	for _, c := range t.Cells {
		last := c.At[1] + c.Span[1] - 1
		for row := c.At[0]; row < c.At[0]+c.Span[0]; row++ {
			width[row] = max(width[row], last)
			if c.Text == "" && !c.Unclear {
				continue
			}
			lone[row] = exact && texts[row] == 0 && numeral(c.Text)
			if texts[row]++; last > 1 && (t.firsts[row] == 0 || c.At[1] < t.firsts[row]) {
				t.firsts[row] = max(c.At[1], 2)
			}
		}
		if !c.Unclear {
			estimates[c.At[0]] = estimates[c.At[0]] || estimateHead.MatchString(c.Text)
			errors[c.At[0]] = errors[c.At[0]] || errorHead.MatchString(c.Text)
		}
	}
	want, first, count := 0, 0, map[int]int{}
	for row := 1; row <= t.Rows && want == 0; row++ {
		if estimates[row] && errors[row] {
			want = width[row]
		}
		if texts[row] > 1 {
			first = cmp.Or(first, width[row])
			count[width[row]]++
		}
	}
	if want == 0 && exact {
		want = commonest(count)
	} else if want == 0 {
		want = first
	}
	for i := range t.Cells {
		c := &t.Cells[i]
		for row := c.At[0]; row < c.At[0]+c.Span[0]; row++ {
			if (texts[row] > 1 || lone[row]) && (width[row] > want || exact && width[row] < want) {
				c.Unclear = true
			}
		}
	}
}

// numeral reports a text that can only be meant as a number, readable or not.
func numeral(text string) bool {
	return strings.ContainsFunc(text, unicode.IsDigit) && !strings.ContainsFunc(text, unicode.IsLetter)
}

// commonest is the number of columns that most rows have, and none when two
// numbers are equally frequent.
func commonest(count map[int]int) int {
	best, tie := 0, false
	for n, k := range count {
		switch {
		case k > count[best]:
			best, tie = n, false
		case k == count[best]:
			tie = true
		}
	}
	if tie {
		return 0
	}
	return best
}

// csvField reads one field and returns the place of the separator behind it.
func csvField(raw []byte, from int, comma byte) (Cell, int) {
	i := from
	for i < len(raw) && raw[i] == ' ' {
		i++
	}
	end := func(at int) int {
		for at < len(raw) && raw[at] != comma && raw[at] != '\n' {
			at++
		}
		return at
	}
	if i == len(raw) || raw[i] != '"' {
		to := end(i)
		text := strings.TrimSpace(string(raw[from:to]))
		return Cell{Text: text, Unclear: strings.ContainsAny(text, "\"\r"), from: from, to: to}, to
	}
	var b strings.Builder
	for i++; i < len(raw); i++ {
		if raw[i] == '"' {
			if i+1 == len(raw) || raw[i+1] != '"' {
				break
			}
			i++
		}
		b.WriteByte(raw[i])
	}
	if i == len(raw) {
		return Cell{Unclear: true, from: from, to: len(raw)}, len(raw)
	}
	to := end(i + 1)
	if strings.TrimSpace(string(raw[i+1:to])) != "" {
		return Cell{Unclear: true, from: from, to: to}, to
	}
	return Cell{Text: strings.TrimSpace(b.String()), from: from, to: to}, to
}
