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
	inline    = strings.Fields("a abbr b big br center code div em font i nobr p small span strong sub sup thead tbody tfoot tt u var wbr colgroup col")
	// Declarations that take nothing away and put nothing in. What a page looks
	// like is not worked out: with any other one its text may not be seen.
	harmless = regexp.MustCompile(`(?i)^\s*(?:(?:text-align|vertical-align|caption-side|white-space|font-weight|font-style|font-family|padding(?:-[a-z]+)?|border(?:-[a-z]+)*)\s*:[^:()]*|` +
		`font-size\s*:\s*(?:small|medium|large|(?:[6-9]|[1-9][0-9]+)(?:\.[0-9]+)?(?:px|pt)|(?:0?\.[5-9][0-9]*|[1-9](?:\.[0-9]+)?)r?em|[5-9][0-9]%|[1-9][0-9]{2}%)\s*|` +
		`line-height\s*:\s*(?:normal|(?:0?\.[5-9][0-9]*|[1-9](?:\.[0-9]+)?)(?:r?em)?)\s*|` +
		`width\s*:\s*(?:[1-9][0-9]+(?:px|pt|%)|[1-9][0-9]*r?em|auto)\s*)?$`)
	comments = regexp.MustCompile(`(?s)/\*.*?(?:\*/|$)`)
	rule     = regexp.MustCompile(`([^{};]*)\{([^{}]*)\}`)
	folded   = strings.Fields("details dialog datalist select object audio video canvas iframe svg math")
	alone    = strings.Fields("tr td th br hr img input col wbr meta link source area embed")
	apart    = strings.Fields("br p div center")
)

type htmlTable struct {
	*Table
	row, col int
	open     bool // inside a cell, or in the caption
	caption  bool
	cell     Cell
	text     strings.Builder
	raised   int  // place in text where <sup> or <sub> began, or -1
	inside   bool // the table is in a part of another one that is not shown
	dark     bool // the cell, or the caption, is not shown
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

	unknown bool // the page has styles that may hide anything
}

// shows reports a style that is known to leave the text as it is.
func shows(style string) bool {
	if strings.ContainsAny(style, `\@{}`) {
		return false
	}
	return !slices.ContainsFunc(strings.Split(style, ";"), func(s string) bool { return !harmless.MatchString(s) })
}

// style looks at a style sheet in the page.
func (h *htmlPage) style(css string) {
	css = comments.ReplaceAllString(css, " ")
	for _, m := range rule.FindAllStringSubmatch(css, -1) {
		h.unknown = h.unknown || !shows(m[2])
	}
	h.unknown = h.unknown || strings.ContainsAny(css, `\@`) || strings.TrimSpace(rule.ReplaceAllString(css, "")) != ""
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
		h.unknown = h.unknown || strings.HasPrefix(strings.ToLower(src[:min(16, len(src))]), "<?xml-stylesheet")
		if strings.HasPrefix(src, "<!") || strings.HasPrefix(src, "<?") {
			_, src, _ = strings.Cut(src, ">")
			continue
		}
		m := tag.FindStringSubmatch(src)
		if m == nil && opening.MatchString(src) {
			h.unknown = true // this tag never ends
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
			end := ending(src, name)
			if name == "style" {
				h.style(src[:end])
			} else if name == "noscript" && strings.Contains(strings.ToLower(src[:end]), "style") {
				h.unknown = true
			}
			src = src[end:]
			continue
		}
		h.element(name, closing, m[3], at, at+len(m[0]))
	}
	for len(h.stack) > 0 {
		h.shut(len(h.raw))
		h.stack = h.stack[:len(h.stack)-1]
	}
	for _, t := range h.done {
		if h.unknown {
			t.doubt()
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
	if t.caption {
		if t.caption = false; !c.Unclear {
			t.beside = append(t.beside, c.Text)
		}
		return
	}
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
	case h.depth == 0 && !closing && !slices.Contains(alone, name) && conceals(name, attributesOf(attributes)):
		h.unseen, h.depth = name, 1
	}
}

func (h *htmlPage) element(name string, closing bool, attributes string, at, next int) {
	h.hide(name, closing, attributes)
	if name == "link" && !closing {
		a := attributesOf(attributes)
		h.unknown = h.unknown || strings.Contains(strings.ToLower(a["rel"]+" "+a["as"]), "style")
	}
	t := h.inner()
	switch {
	case name == "table" && !closing:
		inside := t != nil && (t.inside || t.hidden || t.open && t.dark)
		h.doubt() // a table inside a cell is a table of its own
		if len(h.stack) == 32 {
			h.err = &Limit{"表格嵌套过深", ""}
			return
		}
		t = &htmlTable{Table: &Table{}, raised: -1, inside: inside}
		h.stack, h.done = append(h.stack, t), append(h.done, t.Table)
	case t == nil:
	case (name == "col" || name == "colgroup") && !closing && conceals(name, attributesOf(attributes)):
		t.veiled = true // which one is not worked out
	case name == "table":
		h.shut(at)
		h.stack = h.stack[:len(h.stack)-1]
	case name == "caption":
		if h.shut(at); !closing {
			t.caption = true
			h.start(t, name, nil, next)
		}
	case name == "tr" || name == "td" || name == "th":
		h.shut(at)
		if closing {
			return
		}
		if name == "tr" || t.row == 0 {
			t.row, t.col = t.row+1, 1
		}
		if name == "tr" {
			t.hidden = conceals(name, attributesOf(attributes))
		} else {
			h.start(t, name, attributesOf(attributes), next)
		}
	case !t.open:
	case !slices.Contains(inline, name) || !closing && conceals(name, attributesOf(attributes)):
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
	t.dark = h.depth > 0 || t.inside || t.hidden || t.veiled || conceals(element, attributes)
	t.open, t.raised, t.cell = true, -1, Cell{Span: Spot{1, 1}, from: next, Unclear: t.dark}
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

// conceals reports an element that a browser does not show, or that has a look
// which is not known.
func conceals(name string, attributes map[string]string) bool {
	_, hidden := attributes["hidden"]
	_, pops := attributes["popover"]
	_, color := attributes["color"]
	return hidden || pops || color || strings.EqualFold(strings.TrimSpace(attributes["dir"]), "rtl") || slices.Contains(folded, name) || !shows(attributes["style"])
}

func space(r rune) bool { return strings.ContainsRune(" \t\r\n\f", r) }
