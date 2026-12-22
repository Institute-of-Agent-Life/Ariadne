package inventory

import (
	"bytes"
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
	for i, t := range tables {
		t.Number = i + 1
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
	for _, c := range t.Cells {
		if c.Text == "" || c.Unclear && !t.plain {
			continue
		}
		if c.At[0] != last {
			lines, last = append(lines, c.Text), c.At[0]
		} else {
			lines[len(lines)-1] += ", " + c.Text
		}
	}
	return lines
}

// What stands in brackets is a standard error only when the notes of the table
// say so, in words that nothing in them takes back.
var (
	errorWords = `(?:standard errors?|std\.? ?err(?:or)?s?\.?|标准误|標準誤)`
	saysErrors = regexp.MustCompile(`(?i)` + errorWords + `[^.。;；\n]{0,80}?((?:square )?brackets?|parenthes[ie]s|方?括[号號])|((?:square )?brackets?|parenthes[ie]s|方?括[号號])[^.。;；\n]{0,40}?` + errorWords)
	saysOther  = regexp.MustCompile(`(?i)\b[tz][- ]?(?:stat|value|ratio)|\bp[- ]?values?[^.。\n]{0,40}(?:parenthes|bracket)|(?:parenthes|bracket)[^.。\n]{0,40}\bp[- ]?value|[tzp] ?值|confidence interval|\bCIs?\b|置信区间|置信區間`)
	takesBack  = regexp.MustCompile(`(?i)\b(?:not|no|never|neither|nor|without|rather|instead|except|cannot|omitted)\b|n['’]t\b|不|非|没|沒|未|无|無|否`)
	sentence   = regexp.MustCompile(`[。;；\n!?！？]|\.(?:\s|$)`)
	fewWords   = regexp.MustCompile(`(?i)(std|err|s\.e|no|obs)\.`)
)

// brackets gives the opening brackets that hold standard errors.
func brackets(notes []string) string {
	open := ""
	for _, text := range notes {
		text = fewWords.ReplaceAllString(strings.Join(strings.Fields(text), " "), "$1")
		if saysOther.MatchString(text) {
			return ""
		}
		for _, part := range sentence.Split(text, -1) {
			m := saysErrors.FindStringSubmatch(part)
			if m == nil {
				continue
			}
			if takesBack.MatchString(part) {
				return ""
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
	width, t := columns(rows), &Table{plain: true}
	for _, row := range rows {
		n := filled(row)
		for _, c := range row {
			if n > 1 && (n > width || len(row) < width) {
				c.Unclear = true // a comma too many or too few moves the fields behind it
			}
			if err := t.add(c, &left); err != nil {
				return nil, err
			}
		}
	}
	return []*Table{t}, nil
}

// filled counts the fields up to the last one that has something in it.
func filled(row []Cell) int {
	n := len(row)
	for n > 0 && row[n-1].Text == "" && !row[n-1].Unclear {
		n--
	}
	return n
}

// columns is the number of fields that a row has to have. A header that names
// estimates and errors decides. Without one it is the most frequent number, and
// none at all when two are equally frequent.
func columns(rows [][]Cell) int {
	count, best, tie := map[int]int{}, 1, false
	for _, row := range rows {
		n := len(row)
		if n < 2 {
			continue
		}
		has := func(name *regexp.Regexp) bool {
			return slices.ContainsFunc(row, func(c Cell) bool { return name.MatchString(c.Text) })
		}
		if has(estimateHead) && has(errorHead) {
			return filled(row)
		}
		count[n]++
	}
	for n, k := range count {
		switch {
		case best == 1 || k > count[best]:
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
