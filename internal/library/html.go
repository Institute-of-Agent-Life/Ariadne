package library

import (
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	tag       = regexp.MustCompile(`^<(/?)([a-zA-Z][a-zA-Z0-9]*)((?:"[^"]*"|'[^']*'|[^'">])*)>`)
	attribute = regexp.MustCompile(`(?i)\b(colspan|rowspan)\s*=\s*["']?\s*([0-9]{1,3})`)
	blocks    = strings.Fields("p div h1 h2 h3 h4 h5 h6 li dt dd blockquote pre figcaption caption section article header footer main aside ul ol dl body table")
	opaque    = strings.Fields("script style textarea title template noscript")
)

// table collects one table. grid repeats a cell that spans several places.
type table struct {
	number   int
	grid     map[[2]int]string
	row, col int
	cell     bool
	rows     int
	cols     int
}

type htmlReader struct {
	paragraphs []string
	tables     []*table // innermost last
	done       []*table
	count      int
	spare      int // places that spanning cells may still fill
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
	if text := h.flush(); text != "" {
		h.paragraphs = append(h.paragraphs, text)
	}
}

func (h *htmlReader) place(t *table, span Span, text string) {
	if h.spare -= span[0] * span[1]; h.spare < 0 {
		span = Span{1, 1}
	}
	for t.grid[[2]int{t.row, t.col}] != "" {
		t.col++
	}
	for r := range max(span[0], 1) {
		for c := range max(span[1], 1) {
			// An empty cell still takes its place.
			t.grid[[2]int{t.row + r, t.col + c}] = " " + text
			t.rows, t.cols = max(t.rows, t.row+r+1), max(t.cols, t.col+c+1)
		}
	}
	t.col += max(span[1], 1)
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
// other effect, so the page cannot load anything or run a script.
func parseHTML(src string) ([]string, []Cell) {
	h := &htmlReader{spare: 1 << 20}
	var span Span
	for len(src) > 0 {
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
		if m == nil {
			h.text.WriteString("&lt;")
			src = src[1:]
			continue
		}
		src = src[len(m[0]):]
		name, closing := strings.ToLower(m[2]), m[1] != ""
		if !closing && slices.Contains(opaque, name) {
			end := strings.Index(strings.ToLower(src), "</"+name)
			if end < 0 {
				break
			}
			src = src[end:]
			continue
		}
		h.element(name, closing, m[3], &span)
	}
	h.endCell(span)
	h.paragraph()
	return h.paragraphs, h.cells()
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
		h.count++
		h.tables = append(h.tables, &table{number: h.count, grid: map[[2]int]string{}, row: -1})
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
				n, _ := strconv.Atoi(a[2])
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
	at := func(t *table, r, c int) (string, bool) {
		x, ok := t.grid[[2]int{r, c}]
		return strings.TrimPrefix(x, " "), ok
	}
	for _, t := range h.done {
		for r := 1; r < t.rows; r++ {
			for c := 1; c < t.cols; c++ {
				if text, ok := at(t, r, c); ok {
					row, _ := at(t, r, 0)
					col, _ := at(t, 0, c)
					out = append(out, Cell{t.number, r, c, row, col, text})
				}
			}
		}
	}
	return out
}
