package library

import (
	"cmp"
	"html"
	"maps"
	"slices"
	"strconv"
	"strings"
)

var (
	blocks = strings.Fields("p div h1 h2 h3 h4 h5 h6 li dt dd blockquote pre figcaption caption section article header footer main aside ul ol dl body table")
	groups = strings.Fields("thead tbody tfoot")
	opaque = strings.Fields("script style textarea title template noscript")
	spans  = [2]string{"rowspan", "colspan"}
)

// space separates the parts of a tag.
const space = " \t\n\f\r"

// mostSpan is far beyond any table that somebody reads. To take a longer span
// for a shorter one would put the cells after it under other headers.
const mostSpan = 999

// table collects one table. grid repeats a cell that spans several places. It is
// unsure when the page does not say clearly where the cells are.
type table struct {
	number       int
	grid         map[[2]int]placed
	row, col     int
	deepest      int  // the last row that a cell reaches
	span         Span // of the cell that is open
	cell, unsure bool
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

	line   strings.Builder // the source of the last line
	text   strings.Builder // the words of the lines before it
	breaks int             // the lines that ended since the last word
	lines  int             // the line breaks in the text
}

// endLine adds the words of the last line to the text. Runs of white space are
// one space, as a browser shows them, and only <br> breaks a line. Breaks are
// written once a word follows them, and nothing is written past a limit.
func (h *htmlReader) endLine() {
	for word := range strings.FieldsSeq(html.UnescapeString(h.line.String())) {
		gap, sep := 0, byte(' ')
		if h.text.Len() == 0 {
			h.breaks = 0
		} else if gap = max(h.breaks, 1); h.breaks > 0 {
			sep = '\n'
		}
		h.lines += h.breaks
		if h.inner() == nil && h.lines >= h.limits.parts || int64(h.text.Len()+gap+len(word)) > h.limits.text {
			h.err = ErrTooLarge
			return
		}
		for range gap {
			h.text.WriteByte(sep)
		}
		h.text.WriteString(word)
		h.breaks = 0
	}
	h.line.Reset()
	h.breaks++
}

// drop forgets text that belongs to nothing.
func (h *htmlReader) drop() {
	h.line.Reset()
	h.text.Reset()
	h.breaks, h.lines = 0, 0
}

// flush ends the text collected so far.
func (h *htmlReader) flush() string {
	h.endLine()
	text := h.text.String()
	h.drop()
	return text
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
func (h *htmlReader) place(t *table, text string) {
	rows, cols := t.span[0], t.span[1]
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
			at := [2]int{t.row + r, x.start[1] + c}
			if _, taken := t.grid[at]; taken {
				t.unsure = true
			}
			t.grid[at] = x
		}
	}
	t.col += cols
	t.deepest = max(t.deepest, t.row+rows-1)
}

func (h *htmlReader) endCell() {
	if t := h.inner(); t != nil && t.cell {
		text := h.flush()
		t.cell = false
		h.place(t, text)
	}
}
func (h *htmlReader) inner() *table {
	if len(h.tables) == 0 {
		return nil
	}
	return h.tables[len(h.tables)-1]
}

// htmlTag is what matters in a tag.
type htmlTag struct {
	name    string
	closing bool
	given   [2]bool // of the spans
	span    [2]string
	quote   bool // one stands in a name, where it cannot be
	size    int
}

// readTag takes the tag at the start of src apart as a browser does, which opens
// quotes only after "=" and goes by the first of two attributes with one name. It
// is not ok if the tag never ends.
func readTag(src string) (x htmlTag, ok bool) {
	s, closing := strings.CutPrefix(src[1:], "/")
	n := strings.IndexAny(s, space+"/>")
	if n < 0 {
		return x, false
	}
	x.name, x.closing, x.quote = strings.ToLower(s[:n]), closing, strings.ContainsAny(s[:n], `"'`)
	for s = strings.TrimLeft(s[n:], space+"/"); s != "" && s[0] != '>'; s = strings.TrimLeft(s, space+"/") {
		n = strings.IndexAny(s[1:], space+"/=>") + 1
		if n == 0 {
			return x, false
		}
		name, value := s[:n], ""
		x.quote = x.quote || strings.ContainsAny(name, `"'`)
		s = strings.TrimLeft(s[n:], space)
		if rest, given := strings.CutPrefix(s, "="); given {
			if value, s, ok = cutValue(strings.TrimLeft(rest, space)); !ok {
				return x, false
			}
		}
		for i, span := range spans {
			if !x.given[i] && len(name) == len(span) && strings.EqualFold(name, span) {
				x.given[i], x.span[i] = true, value
			}
		}
	}
	x.size = len(src) - len(s) + 1
	return x, s != ""
}

func cutValue(s string) (value, rest string, ok bool) {
	if s != "" && (s[0] == '"' || s[0] == '\'') {
		return strings.Cut(s[1:], s[:1])
	}
	n := strings.IndexAny(s, space+">")
	if n < 0 {
		return "", "", false
	}
	return s[:n], s[n:], true
}

// span reads how many rows and columns a cell takes. If that is no plain number,
// nobody can tell where the cells after it stand.
func (h *htmlReader) span(t *table, x htmlTag) Span {
	out := Span{1, 1}
	for i, given := range x.given {
		if !given {
			continue
		}
		digits := strings.Trim(html.UnescapeString(x.span[i]), space)
		n, err := strconv.Atoi(digits)
		switch {
		case strings.Trim(digits, "0123456789") != "", n == 0:
			t.unsure = true
		case err != nil, n > mostSpan:
			h.err = ErrTooLarge
		default:
			out[i] = n
		}
	}
	return out
}

// parseHTML reads the paragraphs and the table cells of a page. It has no
// other effect, so the page cannot load anything or run a script. It passes over
// the page once, however the page is made.
func parseHTML(src string, m *limits) ([]string, []Cell, error) {
	h := &htmlReader{limits: m}
	for len(src) > 0 && h.err == nil {
		i := strings.IndexByte(src, '<')
		if i < 0 {
			i = len(src)
		}
		h.line.WriteString(src[:i])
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
		if name := strings.TrimPrefix(src[1:], "/"); name == "" || (name[0]|0x20) < 'a' || (name[0]|0x20) > 'z' {
			h.line.WriteString("&lt;")
			src = src[1:]
			continue
		}
		x, ok := readTag(src)
		if !ok {
			// This tag never ends, so there is no other one behind it.
			h.line.WriteString(html.EscapeString(src))
			break
		}
		source := src[:x.size]
		src = src[x.size:]
		switch {
		case x.quote:
			// These are words, or a tag that somebody got wrong.
			h.line.WriteString(html.EscapeString(source))
			for _, t := range h.tables {
				t.unsure = true
			}
		case !x.closing && slices.Contains(opaque, x.name):
			src = src[ending(src, x.name):]
		default:
			h.element(x)
		}
	}
	h.endCell()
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

func (h *htmlReader) element(x htmlTag) {
	t, name := h.inner(), x.name
	switch {
	case name == "br":
		h.endLine()
	case name == "table" && !x.closing:
		if t == nil {
			h.paragraph()
		} else {
			h.drop() // the text before a nested table is not a cell of its own
		}
		if h.count++; len(h.tables) >= h.limits.tables {
			h.err = ErrTooLarge
		}
		if h.may(1, 0) {
			h.tables = append(h.tables, &table{number: h.count, grid: map[[2]int]placed{}, row: -1, deepest: -1})
		}
	case name == "table" && t != nil:
		h.endCell()
		h.done, h.tables = append(h.done, t), h.tables[:len(h.tables)-1]
		h.drop()
	case t != nil && slices.Contains(groups, name):
		// No cell reaches from one group of rows into the next.
		if h.endCell(); t.deepest > t.row {
			t.unsure = true
		}
	case t != nil && (name == "tr" || name == "td" || name == "th"):
		h.endCell()
		h.drop()
		if x.closing {
			return
		}
		if name == "tr" || t.row < 0 {
			t.row, t.col = t.row+1, 0
		}
		if name != "tr" {
			t.cell, t.span = true, h.span(t, x)
		}
	case t != nil && t.cell && slices.Contains(blocks, name):
		h.endLine()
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
			out = append(out, Cell{t.number, p[0], p[1], x.start, row, col, x.text, t.unsure})
		}
	}
	return out
}
