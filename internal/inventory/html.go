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
	opaque    = strings.Fields("script style textarea title template noscript")
	inline    = strings.Fields("a abbr b big br center code div em font i nobr p small span strong sub sup thead tbody tfoot tt u var wbr caption colgroup col")
	// The ways to take something away, or to put text in, in a style or a sheet.
	hiding     = regexp.MustCompile(`(?i)(?:^|[;{\s])(?:display\s*:\s*none|visibility\s*:\s*(?:hidden|collapse)|content-visibility|(?:font-size|opacity|(?:max-)?(?:width|height))\s*:\s*0*(?:\.0*)?(?:px|pt|em|rem|%)?\s*(?:!|;|$)|position\s*:\s*(?:absolute|fixed)|clip|text-indent|transform|color\s*:\s*transparent|content\s*:)`)
	sheet      = regexp.MustCompile(`(?is)<style\b[^>]*>(.*?)(?:</style|$)`)
	linked     = regexp.MustCompile(`(?i)<link\b[^>]*stylesheet[^>]*>`)
	cssComment = regexp.MustCompile(`(?s)/\*.*?(?:\*/|$)`)
	cssRule    = regexp.MustCompile(`([^{};]*)\{([^{}]*)\}`)
	compound   = regexp.MustCompile(`^([a-z][a-z0-9]*)?((?:[.#][\w-]+)*)((?::{1,2}[\w-]+(?:\([^()]*\))?)*)$`)
	combined   = regexp.MustCompile(`[\s>+~]+`)
	alone      = strings.Fields("tr td th br hr img input col wbr p li meta link source area embed")
	apart      = strings.Fields("br p div center")
)

type htmlTable struct {
	*Table
	row, col int
	open     bool // inside a cell
	cell     Cell
	text     strings.Builder
	raised   int  // place in text where <sup> or <sub> began, or -1
	hidden   bool // the row is not shown
	veiled   bool // some column is not shown
}

type htmlPage struct {
	raw   string
	stack []*htmlTable // innermost last
	done  []*Table     // in the order in which they began
	left  int
	err   error

	unseen string // the element that hides all up to its end
	depth  int    // how many of that name are open
	muted  bool   // inside a paragraph or an item that is not shown

	hides   styles
	outside strings.Builder // what is seen around the tables
	caption map[*Table]*strings.Builder
}

// styles are the elements that a style sheet of the page may hide. A selector
// that is not simple counts for every element, and so does a sheet that is
// somewhere else.
type styles struct {
	any   bool
	names map[string]bool // elements, .classes and #ids
}

func stylesOf(raw string) styles {
	out := styles{any: linked.MatchString(raw), names: map[string]bool{}}
	for _, m := range sheet.FindAllStringSubmatch(raw, -1) {
		css := cssComment.ReplaceAllString(m[1], " ")
		if strings.Contains(css, `\`) || strings.Contains(strings.ToLower(css), "@import") {
			out.any = true
		}
		// The innermost rules come first, then what stands around them.
		for range 8 {
			for _, rule := range cssRule.FindAllStringSubmatch(css, -1) {
				if hiding.MatchString(rule[2]) {
					out.add(rule[1])
				}
			}
			rest := cssRule.ReplaceAllString(css, " ")
			if rest == css {
				break
			}
			css = rest
		}
		out.any = out.any || hiding.MatchString(css)
	}
	return out
}

func (x *styles) add(selectors string) {
	for one := range strings.SplitSeq(strings.ToLower(selectors), ",") {
		parts := combined.Split(strings.TrimSpace(one), -1)
		m := compound.FindStringSubmatch(parts[len(parts)-1])
		switch {
		case m == nil || m[1]+m[2] == "":
			x.any = true
		case m[2] != "":
			end := strings.IndexAny(m[2][1:]+".", ".#")
			x.names[m[2][:end+1]] = true
		default:
			x.names[m[1]] = true
		}
	}
}

// conceals reports an element that is not shown, or that a style sheet may hide.
func (h *htmlPage) conceals(name string, attributes map[string]string) bool {
	if conceals(attributes) || h.hides.any || h.hides.names[name] || h.hides.names["#"+strings.ToLower(attributes["id"])] {
		return true
	}
	return slices.ContainsFunc(strings.Fields(strings.ToLower(attributes["class"])), func(c string) bool { return h.hides.names["."+c] })
}

// parseHTML passes over the page once, whatever stands in it, and runs nothing.
func parseHTML(raw []byte, left int) ([]*Table, error) {
	h := &htmlPage{raw: string(raw), left: left, caption: map[*Table]*strings.Builder{}}
	h.hides = stylesOf(h.raw)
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
	for _, t := range h.done {
		if b := h.caption[t]; b != nil {
			t.beside = append(t.beside, html.UnescapeString(b.String()))
		}
		if len(h.done) == 1 { // with several tables it is not known which one is meant
			t.beside = append(t.beside, html.UnescapeString(h.outside.String()))
		}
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
	t := h.inner()
	switch {
	case t != nil && t.open:
		t.text.WriteString(text)
	case h.depth > 0 || h.muted:
	case t == nil:
		h.outside.WriteString(text)
	default:
		if h.caption[t.Table] == nil {
			h.caption[t.Table] = &strings.Builder{}
		}
		h.caption[t.Table].WriteString(text)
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
	case h.depth == 0 && !closing && !slices.Contains(alone, name) && h.conceals(name, attributesOf(attributes)):
		h.unseen, h.depth = name, 1
	}
	if !slices.Contains(inline, name) || name == "p" || name == "div" {
		h.muted = !closing && slices.Contains(alone, name) && h.conceals(name, attributesOf(attributes))
	}
}

func (h *htmlPage) element(name string, closing bool, attributes string, at, next int) {
	h.hide(name, closing, attributes)
	t := h.inner()
	if (t == nil || !t.open) && (!slices.Contains(inline, name) || slices.Contains(apart, name)) {
		h.write("\n")
	}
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
	case (name == "col" || name == "colgroup") && !closing && h.conceals(name, attributesOf(attributes)):
		t.veiled = true // which one is not worked out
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
			t.hidden = h.conceals(name, attributesOf(attributes))
		} else {
			h.start(t, name, attributesOf(attributes), next)
		}
	case !t.open:
	case !slices.Contains(inline, name) || !closing && h.conceals(name, attributesOf(attributes)):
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

func (h *htmlPage) start(t *htmlTable, element string, attributes map[string]string, next int) {
	t.open, t.raised, t.cell = true, -1, Cell{Span: Spot{1, 1}, from: next, Unclear: h.depth > 0 || t.hidden || t.veiled || h.conceals(element, attributes)}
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
