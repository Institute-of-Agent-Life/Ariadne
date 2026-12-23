package inventory

import (
	"bytes"
	"cmp"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"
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

	places map[Spot]int // the cell at each place, spans included
	errors string       // the opening brackets that hold standard errors, as the notes say
	firsts []int        // of each row, the first column behind the names that shows something
	plain  bool         // everything in the file is seen, also a cell that is unclear
	beside []string     // what is written around the table and belongs to it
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
		t.errors = brackets(t.notes())
		for k := range t.Cells {
			if c := &t.Cells[k]; c.Unclear {
				c.Text = strings.TrimSpace(string(raw[c.from:c.to]))
			}
		}
	}
	return tables, err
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

// What stands in brackets is a standard error only when the notes of the table
// say so of the whole table, in words that nothing beside them takes back or asks.
var (
	errorWords = `(?:standard errors?|std\.? ?err(?:or)?s?\.?|标准误|標準誤)`
	saysErrors = regexp.MustCompile(`(?i)` + errorWords + `[^.。;；\n]{0,80}?((?:square )?brackets?|parenthes[ie]s|方?括[号號])|((?:square )?brackets?|parenthes[ie]s|方?括[号號])[^.。;；\n]{0,40}?` + errorWords)
	saysOther  = regexp.MustCompile(`(?i)\b[tz][- ]?(?:stat|value|ratio)|\bp[- ]?values?[^.。\n]{0,40}(?:parenthes|bracket)|(?:parenthes|bracket)[^.。\n]{0,40}\bp[- ]?value|[tzp] ?值|confidence interval|\bCIs?\b|置信区间|置信區間`)
	takesBack  = regexp.MustCompile(`(?i)\b(?:not|no|never|neither|nor|without|rather|instead|except|cannot|omitted)\b|n['’]t\b|\b(?:whether|if|unless|may|might|maybe|perhaps|possibly|false|wrong|untrue)\b|不|非|没|沒|未|无|無|否|可能|如果|错|錯`)
	asks       = regexp.MustCompile(`[?？]|吗|嗎|是否`)
	ofThis     = regexp.MustCompile(`(?i)\bthis table\b`)
	ofAnother  = regexp.MustCompile(`(?i)\b(?:tables?|columns?|panels? [a-z0-9])\b|[下上另他]表|表 ?[0-9一二三四五六七八九十]|面板 ?[a-z0-9]|第.{1,4}[列栏欄]`)
	denies     = regexp.MustCompile(`(?i)^\W*(?:no|not|never|false|wrong|untrue)\b[^,]*$|^\s*(?:不|并非|否|错|錯)`)
	sentence   = regexp.MustCompile(`[。;；\n!！]|\.(?:\s|$)`)
	fewWords   = regexp.MustCompile(`(?i)(std|err|s\.e|no|obs)\.`)
)

// brackets gives the opening brackets that hold standard errors.
func brackets(notes []string) string {
	open := ""
	for i, text := range notes {
		text = fewWords.ReplaceAllString(strings.Join(strings.Fields(text), " "), "$1")
		if saysOther.MatchString(text) {
			return ""
		}
		parts := sentence.Split(text, -1)
		for k, part := range parts {
			m := saysErrors.FindStringSubmatch(part)
			if m == nil {
				continue
			}
			near := strings.Join(parts[max(0, k-1):min(k+2, len(parts))], ". ")
			if asks.MatchString(text) || takesBack.MatchString(near) || i+1 < len(notes) && denies.MatchString(notes[i+1]) {
				return ""
			}
			if ofAnother.MatchString(ofThis.ReplaceAllString(part, "")) {
				continue
			}
			switch kind := strings.ToLower(m[1] + m[2]); {
			case strings.HasPrefix(kind, "square"), strings.HasPrefix(kind, "方"):
				open += "[［"
			case strings.HasPrefix(kind, "parenthes"):
				open += "(（"
			default:
				open += "(（[［"
			}
		}
	}
	return open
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
// title or a note.
func (t *Table) align(exact bool) {
	width, texts := make([]int, t.Rows+1), make([]int, t.Rows+1)
	t.firsts = make([]int, t.Rows+1)
	estimates, errors := make([]bool, t.Rows+1), make([]bool, t.Rows+1)
	for _, c := range t.Cells {
		last := c.At[1] + c.Span[1] - 1
		for row := c.At[0]; row < c.At[0]+c.Span[0]; row++ {
			width[row] = max(width[row], last)
			if c.Text == "" && !c.Unclear {
				continue
			}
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
			if texts[row] > 1 && (width[row] > want || exact && width[row] < want) {
				c.Unclear = true
			}
		}
	}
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
