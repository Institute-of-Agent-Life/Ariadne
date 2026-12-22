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
	errors bool         // the notes say that the brackets hold standard errors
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
	errors := saysErrors.Match(raw) && !saysOther.Match(raw)
	for i, t := range tables {
		t.Number, t.errors = i+1, errors
		for k := range t.Cells {
			if c := &t.Cells[k]; c.Unclear {
				c.Text = strings.TrimSpace(string(raw[c.from:c.to]))
			}
		}
	}
	return tables, err
}

// What stands in brackets under an estimate is a standard error only when the
// notes of the table say so.
var (
	saysErrors = regexp.MustCompile(`(?i)(?:standard errors?|std\.? ?err(?:or)?s?\.?|标准误|標準誤)[^.。\n]{0,60}(?:parenthes|bracket|括号|括號)|(?:括号|括號)[^.。\n]{0,20}(?:标准误|標準誤)`)
	saysOther  = regexp.MustCompile(`(?i)\b[tz][- ]?(?:stat|value|ratio)|p[- ]?values?[^.。\n]{0,30}(?:parenthes|bracket)|[tzp] ?值`)
)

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
	width, t := usual(rows), &Table{}
	for _, row := range rows {
		filled := len(row)
		for filled > 0 && row[filled-1].to == row[filled-1].from {
			filled--
		}
		for _, c := range row {
			if filled > width {
				c.Unclear = true // a comma too many moves the fields behind it
			}
			if err := t.add(c, &left); err != nil {
				return nil, err
			}
		}
	}
	return []*Table{t}, nil
}

// usual is the most frequent number of fields, without the lines of one field.
func usual(rows [][]Cell) int {
	count, best := map[int]int{}, 1
	for _, row := range rows {
		if n := len(row); n > 1 {
			if count[n]++; best == 1 || count[n] > count[best] || count[n] == count[best] && n > best {
				best = n
			}
		}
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
