package inventory

import (
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	tag       = regexp.MustCompile(`^<(/?)([a-zA-Z][a-zA-Z0-9]*)((?:"[^"]*"|'[^']*'|[^'">])*)>`)
	opening   = regexp.MustCompile(`^</?[a-zA-Z]`)
	attribute = regexp.MustCompile(`([^\s=/"'>]+)(?:\s*=\s*("[^"]*"|'[^']*'|[^\s"'>]*))?`)
	hiding    = regexp.MustCompile(`(?i)display\s*:\s*none|visibility\s*:\s*(?:hidden|collapse)|(?:font-size|opacity)\s*:\s*0(?:\.0*)?\s*(?:px|pt|em|rem|%)?\s*(?:[;!]|$)`)
	opaque    = strings.Fields("script style textarea title template noscript")
	inline    = strings.Fields("a abbr b big br center code div em font i nobr p small span strong sub sup thead tbody tfoot tt u var wbr caption colgroup col")
	alone     = strings.Fields("tr td th br hr img input col wbr p li meta link source area embed")
	apart     = strings.Fields("br p div center")
)

type htmlTable struct {
	*Table
	row, col int
	open     bool // inside a cell
	cell     Cell
	text     strings.Builder
	raised   int  // place in text where <sup> or <sub> began, or -1
	hidden   bool // the row is not shown
}

type htmlPage struct {
	raw   string
	stack []*htmlTable // innermost last
	done  []*Table     // in the order in which they began
	left  int
	err   error

	unseen string // the element that hides all up to its end
	depth  int    // how many of that name are open
}

// parseHTML passes over the page once, whatever stands in it, and runs nothing.
func parseHTML(raw []byte, left int) ([]*Table, error) {
	h := &htmlPage{raw: string(raw), left: left}
	src := h.raw
	for len(src) > 0 && h.err == nil {
		at := len(h.raw) - len(src)
		i := strings.IndexByte(src, '<')
		if i < 0 {
			i = len(src)
		}
		h.write(src[:i])
		if src = src[i:]; src == "" {
			break
		}
		at += i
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
			h.doubt() // this tag never ends
			break
		}
		if m == nil {
			h.write("&lt;")
			src = src[1:]
			continue
		}
		src = src[len(m[0]):]
		name, closing := strings.ToLower(m[2]), m[1] != ""
		if !closing && slices.Contains(opaque, name) {
			h.doubt()
			src = src[ending(src, name):]
			continue
		}
		h.element(name, closing, m[3], at, at+len(m[0]))
	}
	for len(h.stack) > 0 {
		h.shut(len(h.raw))
		h.stack = h.stack[:len(h.stack)-1]
	}
	return h.done, h.err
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

func (h *htmlPage) inner() *htmlTable {
	if len(h.stack) == 0 {
		return nil
	}
	return h.stack[len(h.stack)-1]
}

func (h *htmlPage) write(text string) {
	if t := h.inner(); t != nil && t.open {
		t.text.WriteString(text)
	}
}

func (h *htmlPage) doubt() {
	if t := h.inner(); t != nil && t.open {
		t.cell.Unclear = true
	}
}

// shut ends the open cell, if there is one, before the place at.
func (h *htmlPage) shut(at int) {
	t := h.inner()
	if t == nil || !t.open {
		return
	}
	t.open = false
	c := t.cell
	c.to = at
	c.Text = strings.Join(strings.FieldsFunc(html.UnescapeString(t.text.String()), space), " ")
	for t.at(Spot{t.row, t.col}) != nil {
		t.col++
	}
	c.At = Spot{t.row, t.col}
	t.col += c.Span[1]
	if h.err == nil {
		h.err = t.add(c, &h.left)
	}
}

// hide keeps track of an element that is not shown. Cells and rows are looked at
// on their own, because they may end without a tag.
func (h *htmlPage) hide(name string, closing bool, attributes string) {
	switch {
	case h.depth > 0 && name == h.unseen && closing:
		h.depth--
	case h.depth > 0 && name == h.unseen:
		h.depth++
	case h.depth == 0 && !closing && !slices.Contains(alone, name) && conceals(attributesOf(attributes)):
		h.unseen, h.depth = name, 1
	}
}

func (h *htmlPage) element(name string, closing bool, attributes string, at, next int) {
	h.hide(name, closing, attributes)
	t := h.inner()
	switch {
	case name == "table" && !closing:
		h.doubt() // a table inside a cell is a table of its own
		if len(h.stack) == 32 {
			h.err = &Limit{"表格嵌套过深", ""}
			return
		}
		t = &htmlTable{Table: &Table{}, raised: -1}
		h.stack, h.done = append(h.stack, t), append(h.done, t.Table)
	case t == nil:
	case name == "table":
		h.shut(at)
		h.stack = h.stack[:len(h.stack)-1]
	case name == "tr" || name == "td" || name == "th":
		h.shut(at)
		if closing {
			return
		}
		if name == "tr" || t.row == 0 {
			t.row, t.col = t.row+1, 1
		}
		if name == "tr" {
			t.hidden = conceals(attributesOf(attributes))
		} else {
			h.start(t, attributesOf(attributes), next)
		}
	case !t.open:
	case !slices.Contains(inline, name) || conceals(attributesOf(attributes)):
		t.cell.Unclear = true
	case name == "sup" || name == "sub":
		if !closing {
			t.raised = t.text.Len()
		} else if t.raised >= 0 && !onlyMarks(html.UnescapeString(t.text.String()[t.raised:])) {
			t.cell.Unclear = true
		}
	case slices.Contains(apart, name):
		t.text.WriteByte(' ')
	}
}

func (h *htmlPage) start(t *htmlTable, attributes map[string]string, next int) {
	t.open, t.raised, t.cell = true, -1, Cell{Span: Spot{1, 1}, from: next, Unclear: h.depth > 0 || t.hidden || conceals(attributes)}
	t.text.Reset()
	for i, name := range []string{"rowspan", "colspan"} {
		value, given := attributes[name]
		if !given {
			continue
		}
		// Zero rows mean all that follow, which is not counted here.
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < 0 || n > mostSpan || n == 0 && name == "rowspan" {
			h.err = &Limit{"单元格跨越过多行列", ""}
			return
		}
		t.cell.Span[i] = max(n, 1)
	}
}

// attributesOf reads the attributes of a tag. The first of a name counts.
func attributesOf(text string) map[string]string {
	out := map[string]string{}
	for _, m := range attribute.FindAllStringSubmatch(text, -1) {
		if name := strings.ToLower(m[1]); out[name] == "" {
			out[name] = html.UnescapeString(strings.Trim(m[2], `"'`))
		}
	}
	return out
}

// conceals reports an element that a browser does not show.
func conceals(attributes map[string]string) bool {
	_, hidden := attributes["hidden"]
	return hidden || hiding.MatchString(attributes["style"])
}

func space(r rune) bool { return strings.ContainsRune(" \t\r\n\f", r) }
