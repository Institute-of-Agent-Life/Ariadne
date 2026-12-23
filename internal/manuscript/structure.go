package manuscript

import (
	"errors"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var ErrFile = errors.New("无法读取这份稿件：需要 UTF-8 的 Markdown 或 LaTeX，或未加密的 DOCX")

// What a manuscript may have. A file that nobody has vouched for is counted
// before anything is made for its parts.
const (
	mostText       = 4 << 20 // bytes of Markdown or LaTeX
	mostParagraphs = 40000
	mostSentences  = 40000
	mostGaps       = 2000
)

// Range is a half-open range of bytes in the base of a version.
type Range [2]int

// Node is a piece of a text node of a DOCX. Nodes are counted from zero in the
// order of the part.
type Node struct {
	Part string `json:"part"`
	Node int    `json:"node"`
	Span Span   `json:"span"`
}

// Origin is the sentence of the earlier version that a sentence was made from.
type Origin struct {
	Sentence string `json:"sentence"`
	Span     Span   `json:"span"`
}

// Sentence is a range of the text of its paragraph. Its bytes in the base are
// several ranges when a footnote mark stands inside it.
type Sentence struct {
	ID     string   `json:"id"`
	Span   Span     `json:"span"`
	SHA256 string   `json:"sha256"`
	Base   []Range  `json:"base"`
	Nodes  []Node   `json:"nodes,omitempty"`
	From   []Origin `json:"from,omitempty"`
}

// Paragraph is any piece of text that stands for itself.
type Paragraph struct {
	ID        string     `json:"id"`
	Kind      string     `json:"kind"` // text, item, caption, cell, footnote or code
	Text      string     `json:"text"`
	SHA256    string     `json:"sha256"`
	Sentences []Sentence `json:"sentences"`
}

const (
	Text     = "text"
	Item     = "item"
	Caption  = "caption"
	CellText = "cell"
	Note     = "footnote"
	Code     = "code"
)

type Section struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Title      string   `json:"title"`
	Level      int      `json:"level"`
	Paragraphs []string `json:"paragraphs"`
}

type Cell struct {
	Row       int    `json:"row"`
	Col       int    `json:"col"`
	Paragraph string `json:"paragraph"`
}

// Table counts its rows and columns from zero. Row and column zero are taken as
// the headers.
type Table struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Caption string `json:"caption"` // a paragraph
	Cells   []Cell `json:"cells"`
	Partial bool   `json:"partial,omitempty"` // its cells may stand in other places
}

type Figure struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	File    string `json:"file"`
	Caption string `json:"caption"`
}

// Footnote stands after At code points of the paragraph that holds Sentence.
type Footnote struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Paragraph string `json:"paragraph"` // its own text
	Sentence  string `json:"sentence"`
	At        int    `json:"at"`
}

// Gap is a part of the file that was not read as text.
type Gap struct {
	What string `json:"what"`
	Text string `json:"text"`
	Base Range  `json:"base"`
}

type Structure struct {
	Sections   []Section   `json:"sections"`
	Paragraphs []Paragraph `json:"paragraphs"`
	Tables     []Table     `json:"tables"`
	Figures    []Figure    `json:"figures"`
	Footnotes  []Footnote  `json:"footnotes"`
	Unparsed   []Gap       `json:"unparsed"`
}

// piece is text that stands in the base byte for byte.
type piece struct {
	text string
	base int
	part string // of a DOCX, with its node and the place in the node
	node int
	from int
}

type mark struct {
	label string
	at    int // code points
}

// block is one paragraph as a reader of a format found it.
type block struct {
	kind   string
	pieces []piece
	marks  []mark
	label  string // of a footnote
	table  int    // of a cell, from one
	row    int
	col    int
	level  int // of a heading
	owner  int // the figure, from one, that a caption belongs to
}

func (b *block) add(p piece) {
	if p.text != "" {
		b.pieces = append(b.pieces, p)
	}
}

func (b *block) text() string {
	var s strings.Builder
	for _, p := range b.pieces {
		s.WriteString(p.text)
	}
	return s.String()
}

// trim takes white space off both ends.
func (b *block) trim() {
	const space = " \t\r\n"
	lead := 0
	for len(b.pieces) > 0 {
		p := &b.pieces[0]
		rest := strings.TrimLeft(p.text, space)
		cut := len(p.text) - len(rest)
		p.text, p.base, p.from, lead = rest, p.base+cut, p.from+cut, lead+cut
		if rest != "" {
			break
		}
		b.pieces = b.pieces[1:]
	}
	for len(b.pieces) > 0 {
		p := &b.pieces[len(b.pieces)-1]
		if p.text = strings.TrimRight(p.text, space); p.text != "" {
			break
		}
		b.pieces = b.pieces[:len(b.pieces)-1]
	}
	n := utf8.RuneCountInString(b.text())
	for i := range b.marks {
		b.marks[i].at = min(max(0, b.marks[i].at-lead), n)
	}
}

// draft is what a reader of a format found, in the order of the file.
type draft struct {
	blocks  []block
	figures []Figure
	places  []int // of the figures: how many blocks came before
	tables  []Table
	gaps    []Gap
}

// push keeps one block more than a manuscript may have, which build then refuses.
func (d *draft) push(b block) {
	if len(d.blocks) <= mostParagraphs {
		d.blocks = append(d.blocks, b)
	}
}

func (d *draft) figure(file, label string) int {
	d.figures, d.places = append(d.figures, Figure{File: file, Label: label}), append(d.places, len(d.blocks))
	return len(d.figures)
}

func (d *draft) table(label string) int {
	d.tables = append(d.tables, Table{Label: label, Cells: []Cell{}})
	return len(d.tables)
}

func (d *draft) gap(what, text string, at Range) {
	if len(text) > 200 {
		text = strings.ToValidUTF8(text[:200], "") + "…"
	}
	if len(d.gaps) < mostGaps {
		d.gaps = append(d.gaps, Gap{what, text, at})
	} else {
		d.gaps[mostGaps-1] = Gap{"more", "", Range{d.gaps[mostGaps-1].Base[0], at[1]}}
	}
}

const (
	heading = "heading"
	other   = "other"
)

// The kind of a section follows from the first word of its title that fits.
var sectionKinds = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"abstract", regexp.MustCompile(`(?i)摘要|abstract`)},
	{"appendix", regexp.MustCompile(`(?i)附[录錄]|appendix|supplement`)},
	{"method", regexp.MustCompile(`(?i)方法|[数數][据據]|[样樣]本|[测測]量|method|data|sample|measure|design`)},
	{"discussion", regexp.MustCompile(`(?i)[讨討][论論]|[结結][论論]|discussion|conclusion|implication|limitation`)},
	{"result", regexp.MustCompile(`(?i)[结結]果|[发發][现現]|result|finding|analys[ie]s`)},
	{"theory", regexp.MustCompile(`(?i)理[论論]|文[献獻]|假[设設]|引言|[导導][论論]|introduction|theor|literature|hypothes|background`)},
}

func sectionKind(title string) string {
	for _, k := range sectionKinds {
		if k.re.MatchString(title) {
			return k.kind
		}
	}
	return other
}

var captioned = regexp.MustCompile(`(?i)^(?:[*_]*)((?:表|图|圖|table|figure|fig\.)\s*[0-9A-Z][0-9A-Za-z.]*)`)

// build makes the structure of a version. The ids are only numbers here, because
// most of the names come from the version before.
func (d *draft) build() (Structure, error) {
	for _, b := range d.blocks {
		for _, p := range b.pieces {
			for _, at := range strange(p.text) {
				if b.kind != Code {
					name := p.text[at[0]+1 : at[1]]
					if n := strings.IndexFunc(name, func(r rune) bool { return !unicode.IsLetter(r) }); n >= 0 {
						name = name[:n]
					}
					d.gap(name, p.text[at[0]:at[1]], Range{p.base + at[0], p.base + at[1]})
				}
			}
		}
	}
	for _, t := range d.tables {
		if t.Partial {
			d.gap("table_incomplete", "", Range{})
		}
	}
	s := Structure{Sections: []Section{}, Paragraphs: []Paragraph{}, Tables: list(d.tables), Figures: list(d.figures), Footnotes: []Footnote{}, Unparsed: list(d.gaps)}
	if len(d.blocks) > mostParagraphs {
		return s, refuse("too_many_paragraphs")
	}
	total := 0
	places := []int{} // of the blocks among the paragraphs
	calls := map[string]Footnote{}
	for _, b := range d.blocks {
		b.trim()
		places = append(places, len(s.Paragraphs))
		if b.kind == heading {
			x := Section{Kind: sectionKind(b.text()), Title: b.text(), Level: b.level, Paragraphs: []string{}}
			if b.label != "" {
				x.Kind = b.label
			}
			s.Sections = append(s.Sections, x)
			continue
		}
		if len(b.pieces) == 0 {
			continue
		}
		if len(s.Sections) == 0 {
			s.Sections = append(s.Sections, Section{Kind: other, Paragraphs: []string{}})
		}
		p, fits := b.paragraph(mostSentences - total)
		if !fits {
			return s, refuse("too_many_sentences")
		}
		p.ID = strconv.Itoa(len(s.Paragraphs))
		for i := range p.Sentences {
			p.Sentences[i].ID = strconv.Itoa(total)
			total++
		}
		s.Paragraphs = append(s.Paragraphs, p)
		for _, m := range b.marks {
			if _, twice := calls[m.label]; !twice {
				calls[m.label] = Footnote{Sentence: p.before(m.at), At: m.at}
			}
		}
		switch b.kind {
		case CellText:
			t := &s.Tables[b.table-1]
			t.Cells = append(t.Cells, Cell{b.row, b.col, p.ID})
			continue
		case Note:
			s.Footnotes = append(s.Footnotes, Footnote{Label: b.label, Paragraph: p.ID})
			continue
		case Caption:
			if b.owner > 0 {
				s.Figures[b.owner-1].Caption = p.ID
			} else if b.table > 0 {
				s.Tables[b.table-1].Caption = p.ID
			}
		}
		last := &s.Sections[len(s.Sections)-1]
		last.Paragraphs = append(last.Paragraphs, p.ID)
	}
	for i := range s.Footnotes {
		f := &s.Footnotes[i]
		f.Sentence, f.At = calls[f.Label].Sentence, calls[f.Label].At
		delete(calls, f.Label) // a second note of the same name has no place
	}
	for _, label := range slices.Sorted(maps.Keys(calls)) {
		s.Unparsed = append(s.Unparsed, Gap{What: "footnote_missing", Text: label})
	}
	if len(s.Paragraphs) == 0 {
		return s, refuse("no_text")
	}
	s.Sections = slices.DeleteFunc(s.Sections, func(x Section) bool { return x.Title == "" && len(x.Paragraphs) == 0 })
	s.captions(append(places, len(s.Paragraphs)), d.places)
	return s, nil
}

// before finds the sentence that ends at a mark or holds it.
func (p *Paragraph) before(at int) string {
	id := ""
	for _, x := range p.Sentences {
		if id == "" || x.Span[0] < at {
			id = x.ID
		}
	}
	return id
}

// captions finds the title that stands beside a table or a figure, by the word
// and the number that such a title begins with.
func (s *Structure) captions(places, figures []int) {
	title := func(i int, word string) (string, string) {
		if i < 0 || i >= len(s.Paragraphs) || s.Paragraphs[i].Kind != Text && s.Paragraphs[i].Kind != Caption {
			return "", ""
		}
		p := &s.Paragraphs[i]
		m := captioned.FindStringSubmatch(p.Text)
		if m == nil || !strings.Contains(word, strings.ToLower(string([]rune(m[1])[:1]))) {
			return "", ""
		}
		p.Kind = Caption
		return p.ID, m[1]
	}
	at := map[string]int{}
	for i, p := range s.Paragraphs {
		at[p.ID] = i
	}
	beside := func(caption, label *string, word string, spots ...int) {
		if *caption != "" {
			if _, name := title(at[*caption], word); *label == "" {
				*label = name
			}
			return
		}
		for _, i := range spots {
			if id, name := title(i, word); id != "" {
				*caption = id
				if *label == "" {
					*label = name
				}
				return
			}
		}
	}
	for i := range s.Tables {
		if t := &s.Tables[i]; len(t.Cells) > 0 {
			beside(&t.Caption, &t.Label, "表t", at[t.Cells[0].Paragraph]-1, at[t.Cells[len(t.Cells)-1].Paragraph]+1)
		}
	}
	for i := range s.Figures {
		place := places[figures[i]]
		beside(&s.Figures[i].Caption, &s.Figures[i].Label, "图圖f", place, place+1, place-1)
	}
}

// paragraph finds the sentences of a block, unless there are more than most.
func (b *block) paragraph(most int) (Paragraph, bool) {
	text := b.text()
	p := Paragraph{Kind: b.kind, Text: text, SHA256: fs.Hash([]byte(text)), Sentences: []Sentence{}}
	bytes := []int{}
	for i := range text {
		bytes = append(bytes, i)
	}
	bytes = append(bytes, len(text))
	spans := []Span{{0, len(bytes) - 1}}
	if b.kind == Code {
		return p, true
	} else if b.kind != CellText {
		spans = sentences(text)
	}
	if len(spans) > most {
		return p, false
	}
	// Both lists run in the order of the text, so no piece is looked at twice
	// but for the ones that two sentences share.
	first, passed, sizes := 0, 0, []int{}
	for _, q := range b.pieces {
		sizes = append(sizes, utf8.RuneCountInString(q.text))
	}
	for _, at := range spans {
		x := Sentence{Span: at, SHA256: fs.Hash([]byte(text[bytes[at[0]]:bytes[at[1]]])), Base: []Range{}}
		start := passed
		for i := first; i < len(b.pieces) && start < at[1]; i++ {
			q := b.pieces[i]
			end := start + sizes[i]
			if from, to := max(start, at[0]), min(end, at[1]); from < to {
				lo, hi := q.base+bytes[from]-bytes[start], q.base+bytes[to]-bytes[start]
				if n := len(x.Base) - 1; n >= 0 && x.Base[n][1] == lo {
					x.Base[n][1] = hi
				} else {
					x.Base = append(x.Base, Range{lo, hi})
				}
				if q.part != "" {
					x.Nodes = append(x.Nodes, Node{q.part, q.node, Span{q.from + from - start, q.from + to - start}})
				}
			}
			if end <= at[1] {
				first, passed = i+1, end
			}
			start = end
		}
		p.Sentences = append(p.Sentences, x)
	}
	return p, true
}
