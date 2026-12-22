package library

import (
	"cmp"
	"html"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	tag       = regexp.MustCompile(`^<(/?)([a-zA-Z][a-zA-Z0-9]*)((?:"[^"]*"|'[^']*'|[^'">])*)>`)
	opening   = regexp.MustCompile(`^</?[a-zA-Z]`)
	attribute = regexp.MustCompile(`(?i)\b(colspan|rowspan)\s*=\s*["']?\s*([0-9]+)`)
	blocks    = strings.Fields("p div h1 h2 h3 h4 h5 h6 li dt dd blockquote pre figcaption caption section article header footer main aside ul ol dl body table")
	opaque    = strings.Fields("script style textarea title template noscript")
)

// mostSpan is far beyond any table that somebody reads. To take a longer span
// for a shorter one would put the cells after it under other headers.
const mostSpan = 999

// table collects one table. grid repeats a cell that spans several places.
type table struct {
	number   int
	grid     map[[2]int]placed
	row, col int
	cell     bool
}

type placed struct {
	text  string
	start [2]int
}

type htmlReader struct {
	paragraphs []string
	tables     []*table // innermost last
	done       []*table
	count      int
	limits     *limits
	err        error // the first limit that was passed
	text       strings.Builder
}

// flush ends the text collected so far. Runs of white space are one space, as
// a browser shows them, and only <br> breaks a line.
func (h *htmlReader) flush() string {
	lines := strings.Split(h.text.String(), "\x00")
	h.text.Reset()
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(html.UnescapeString(l)), " ")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func (h *htmlReader) paragraph() {
	if text := h.flush(); text != "" && h.may(count(text), len(text)) {
		h.paragraphs = append(h.paragraphs, text)
	}
}

func (h *htmlReader) may(parts, text int) bool {
	if h.err == nil {
		h.err = h.limits.add(parts, text)
	}
	return h.err == nil
}

// place counts all that the cell will take in the result before it takes any.
func (h *htmlReader) place(t *table, span Span, text string) {
	rows, cols := max(span[0], 1), max(span[1], 1)
	if !h.may(rows*cols, rows*cols*len(text)) {
		return
	}
	for {
		if _, taken := t.grid[[2]int{t.row, t.col}]; !taken {
			break
		}
		t.col++
	}
	x := placed{text, [2]int{t.row, t.col}}
	for r := range rows {
		for c := range cols {
			t.grid[[2]int{t.row + r, x.start[1] + c}] = x
		}
	}
	t.col += cols
}

func (h *htmlReader) endCell(span Span) {
	if t := h.inner(); t != nil && t.cell {
		t.cell = false
		h.place(t, span, h.flush())
	}
}
func (h *htmlReader) inner() *table {
	if len(h.tables) == 0 {
		return nil
	}
	return h.tables[len(h.tables)-1]
}

// parseHTML reads the paragraphs and the table cells of a page. It has no
// other effect, so the page cannot load anything or run a script. It passes over
// the page once, however the page is made.
func parseHTML(src string, m *limits) ([]string, []Cell, error) {
	h := &htmlReader{limits: m}
	var span Span
	for len(src) > 0 && h.err == nil {
		i := strings.IndexByte(src, '<')
		if i < 0 {
			i = len(src)
		}
		h.text.WriteString(src[:i])
		if src = src[i:]; src == "" {
			break
		}
		if rest, ok := strings.CutPrefix(src, "<!--"); ok {
			_, src, _ = strings.Cut(rest, "-->")
			continue
		}
		if strings.HasPrefix(src, "<!") || strings.HasPrefix(src, "<?") {
			_, src, _ = strings.Cut(src, ">")
			continue
		}
		m := tag.FindStringSubmatch(src)
		if m == nil && opening.MatchString(src) {
			// This tag never ends, so there is no other one behind it.
			h.text.WriteString(html.EscapeString(src))
			break
		}
		if m == nil {
			h.text.WriteString("&lt;")
			src = src[1:]
			continue
		}
		src = src[len(m[0]):]
		name, closing := strings.ToLower(m[2]), m[1] != ""
		if !closing && slices.Contains(opaque, name) {
			src = src[ending(src, name):]
			continue
		}
		h.element(name, closing, m[3], &span)
	}
	h.endCell(span)
	h.paragraph()
	cells := h.cells()
	if h.err != nil {
		return nil, nil, h.err
	}
	return h.paragraphs, cells, nil
}

// ending finds the end tag of an element whose content is not read.
func ending(src, name string) int {
	for at := 0; ; at += 2 {
		i := strings.Index(src[at:], "</")
		if i < 0 {
			return len(src)
		}
		at += i
		if rest := src[at+2:]; len(rest) >= len(name) && strings.EqualFold(rest[:len(name)], name) {
			return at
		}
	}
}

func (h *htmlReader) element(name string, closing bool, attributes string, span *Span) {
	t := h.inner()
	switch {
	case name == "br":
		h.text.WriteByte(0)
	case name == "table" && !closing:
		if t == nil {
			h.paragraph()
		} else {
			h.flush() // the text before a nested table is not a cell of its own
		}
		if h.count++; len(h.tables) >= h.limits.tables {
			h.err = ErrTooLarge
		}
		h.tables = append(h.tables, &table{number: h.count, grid: map[[2]int]placed{}, row: -1})
	case name == "table" && t != nil:
		h.endCell(*span)
		h.done, h.tables = append(h.done, t), h.tables[:len(h.tables)-1]
		h.flush()
	case t != nil && (name == "tr" || name == "td" || name == "th"):
		h.endCell(*span)
		h.flush()
		if closing {
			return
		}
		if name == "tr" || t.row < 0 {
			t.row, t.col = t.row+1, 0
		}
		if name != "tr" {
			t.cell, *span = true, Span{1, 1}
			for _, a := range attribute.FindAllStringSubmatch(attributes, -1) {
				n, err := strconv.Atoi(a[2])
				if err != nil || n > mostSpan {
					h.err = ErrTooLarge
					return
				}
				span[map[bool]int{true: 1, false: 0}[strings.EqualFold(a[1], "colspan")]] = n
			}
		}
	case t != nil && t.cell && slices.Contains(blocks, name):
		h.text.WriteByte(0)
	case t == nil && slices.Contains(blocks, name):
		h.paragraph()
	}
}

func (h *htmlReader) cells() []Cell {
	out := []Cell{}
	slices.SortFunc(h.done, func(a, b *table) int { return a.number - b.number })
	for _, t := range h.done {
		// The table may be as wide as one row and as long as one column.
		for _, p := range slices.SortedFunc(maps.Keys(t.grid), func(a, b [2]int) int {
			return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1]))
		}) {
			if p[0] == 0 || p[1] == 0 {
				continue
			}
			row, col, x := t.grid[[2]int{p[0], 0}].text, t.grid[[2]int{0, p[1]}].text, t.grid[p]
			if !h.may(0, len(row)+len(col)) {
				return nil
			}
			out = append(out, Cell{t.number, p[0], p[1], x.start, row, col, x.text})
		}
	}
	return out
}
