package library

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// File is an original that AddFile stored.
type File struct {
	SHA256 string `json:"sha256"`
	Kind   string `json:"kind"`
}

// Relation joins two reports of the same work.
type Relation struct {
	Kind   string   `json:"kind"`
	Source refs.Ref `json:"source"`
}

// Article is what the researcher states about a source.
type Article struct {
	Title           string     `json:"title"`
	Authors         []string   `json:"authors"`
	Year            *int       `json:"year"`
	Venue           string     `json:"venue"`
	DOI             string     `json:"doi"`
	Edition         string     `json:"edition"`
	File            File       `json:"file"`
	DataID          string     `json:"data_id"`
	Relations       []Relation `json:"relations"`
	AllowFullEgress bool       `json:"allow_full_egress"`
}

type Extraction struct {
	Tool      string `json:"tool"`
	OSVersion string `json:"os_version"`
}

type Source struct {
	Schema string `json:"schema"`
	Article
	Extraction Extraction `json:"extraction"`
}

type SourceRequest struct {
	Head
	Article
}

func (a *Article) check(r *Reader, id string) error {
	if a.Authors == nil {
		a.Authors = []string{}
	}
	if a.Relations == nil {
		a.Relations = []Relation{}
	}
	for _, x := range a.Relations {
		if !one(x.Kind, "preprint_of", "published_as", "corrects", "shares_data") || x.Source.ID == id {
			return invalid("relations")
		}
		if _, err := r.Source(x.Source); err != nil {
			return err
		}
	}
	return nil
}

// AddSource registers an article, or a new version of it. The text of its file
// is read on the first import.
func (s *Store) AddSource(study refs.Study, by refs.Actor, q SourceRequest) (refs.Object, error) {
	switch {
	case !by.IsResearcher():
		return refs.Object{}, refs.ErrIdentity
	case blank(q.Title):
		return refs.Object{}, invalid("title")
	case !one(q.Edition, "preprint", "published", "correction", "other"):
		return refs.Object{}, invalid("edition")
	case !one(q.File.Kind, "pdf", "html", "text"), !digest(q.File.SHA256):
		return refs.Object{}, invalid("file")
	}
	text, err := s.text(study, q.File)
	if err != nil {
		return refs.Object{}, err
	}
	return s.put(study, by, q.Head, "source", q, func(r *Reader) (any, error) {
		return Source{"ariadne.source/v1", q.Article, Extraction{text.Tool, text.OSVersion}}, q.check(r, q.name("source"))
	})
}

// CellAt says which cell of a table a passage quotes, and under which headers.
type CellAt struct {
	Table     int    `json:"table"`
	Row       int    `json:"row"`
	Col       int    `json:"col"`
	RowHeader string `json:"row_header"`
	ColHeader string `json:"col_header"`
}

type Loc struct {
	Page      int     `json:"page"`
	Paragraph int     `json:"paragraph"`
	Table     *CellAt `json:"table"`
	Figure    *string `json:"figure"`
}

type Context struct {
	Before string `json:"before"`
	After  string `json:"after"`
}

// Corrected is what the researcher read on a page that is only a picture.
type Corrected struct {
	Text string `json:"text"`
}

// Excerpt points at a passage. ColumnConfirmed says that the researcher looked
// up the column of a number on the page, which the text layer cannot show.
type Excerpt struct {
	Source          refs.Ref   `json:"source"`
	Loc             Loc        `json:"loc"`
	Quote           string     `json:"quote"`
	Span            Span       `json:"span"`
	Corrected       *Corrected `json:"corrected"`
	RowLabelSpan    *Span      `json:"row_label_span"`
	ColumnConfirmed bool       `json:"column_confirmed"`
}

const (
	OK            = "ok"
	QuoteMismatch = "quote_mismatch"
	ValueMismatch = "value_mismatch"
	Unverifiable  = "unverifiable"
	ByResearcher  = "confirmed_by_researcher"
)

// Passage is an excerpt with what the comparison found. A passage whose quote
// does not match is only shown.
type Passage struct {
	Schema string `json:"schema"`
	Excerpt
	Context    Context `json:"context"`
	Check      string  `json:"check"`
	TableCheck *string `json:"table_check"`
	Origin
}

// Origin marks what came from an adopted suggestion.
type Origin struct {
	Origin    *refs.Ref   `json:"origin,omitempty"`
	DecidedBy *refs.Actor `json:"decided_by,omitempty"`
}

type PassageRequest struct {
	Head
	Excerpt
}

const longestQuote = 300

// AddPassage stores an excerpt and what the comparison with the text found.
func (s *Store) AddPassage(study refs.Study, by refs.Actor, q PassageRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "passage", q, func(r *Reader) (any, error) { return r.Compare(q.Excerpt) })
}

// Compare looks an excerpt up in the stored text of its source.
func (r *Reader) Compare(x Excerpt) (Passage, error) {
	n := utf8.RuneCountInString(x.Quote)
	if blank(x.Quote) || n > longestQuote || x.Span[1]-x.Span[0] != n {
		return Passage{}, invalid("quote")
	}
	source, err := r.Source(x.Source)
	if err != nil {
		return Passage{}, err
	}
	text, err := r.store.Reading(r.Study, source.File)
	if err != nil {
		return Passage{}, err
	}
	p := Passage{Schema: "ariadne.passage/v1", Excerpt: x, Check: QuoteMismatch}
	if x.Loc.Page < 1 || x.Loc.Page > len(text.Pages) {
		return p, nil
	}
	page := text.Pages[x.Loc.Page-1]
	if page.Text == "layer" && x.Corrected != nil {
		return Passage{}, invalid("corrected")
	}
	if x.Loc.Table != nil {
		p.TableCheck = new(Unverifiable)
	}
	around, ok := p.surroundings(text)
	if !ok || x.Span[0] < 0 || x.Span[1] > len(around) || string(around[x.Span[0]:x.Span[1]]) != x.Quote {
		return p, nil
	}
	p.Check = OK
	p.Context = Context{string(around[max(0, x.Span[0]-40):x.Span[0]]), string(around[x.Span[1]:min(len(around), x.Span[1]+40)])}
	if x.Loc.Table != nil {
		p.table(text, page)
	}
	return p, nil
}

// surroundings returns the text that the span of a passage counts in.
func (p *Passage) surroundings(t *Text) ([]rune, bool) {
	page := t.Pages[p.Loc.Page-1]
	if page.Text != "layer" {
		if p.Corrected == nil {
			return nil, false
		}
		return []rune(p.Corrected.Text), true
	}
	if c := p.Loc.Table; c != nil && len(t.Cells) > 0 {
		i := slices.IndexFunc(t.Cells, func(x Cell) bool { return x.Table == c.Table && x.Row == c.Row && x.Col == c.Col })
		if i < 0 {
			return nil, false
		}
		return []rune(t.Cells[i].Text), true
	}
	if p.Loc.Paragraph < 1 || p.Loc.Paragraph > len(page.Paragraphs) {
		return nil, false
	}
	return []rune(page.Paragraphs[p.Loc.Paragraph-1].Text), true
}

// table compares the headers. Only HTML has cells. In other text the label of
// the row has to be on the line of the number, and nobody but the researcher
// can tell the column.
func (p *Passage) table(t *Text, page Page) {
	at := p.Loc.Table
	if len(t.Cells) > 0 {
		same := slices.Contains(t.Cells, Cell{at.Table, at.Row, at.Col, at.RowHeader, at.ColHeader, p.Quote})
		if *p.TableCheck = OK; !same {
			p.Check = QuoteMismatch
			*p.TableCheck = Unverifiable
		}
		return
	}
	around, _ := p.surroundings(t)
	lines := []Span{{0, len(around)}}
	if page.Text == "layer" {
		lines = page.Paragraphs[p.Loc.Paragraph-1].Lines
	}
	label := p.RowLabelSpan
	if label == nil || label[0] < 0 || label[1] <= label[0] || label[1] > len(around) || !p.ColumnConfirmed {
		return
	}
	onLine := slices.ContainsFunc(lines, func(l Span) bool {
		return l[0] <= min(label[0], p.Span[0]) && max(label[1], p.Span[1]) <= l[1]
	})
	if onLine && strings.TrimSpace(string(around[label[0]:label[1]])) == at.RowHeader && !blank(at.RowHeader) && !blank(at.ColHeader) {
		*p.TableCheck = ByResearcher
	}
}

// Works joins the reports of one work. The smallest id names each work.
type Works struct {
	Articles    int               `json:"articles"`
	Independent int               `json:"independent"`
	Work        map[string]string `json:"work"`
}

// Works follows the relations between sources in both directions.
func (r *Reader) Works() (Works, error) {
	all, err := r.latest("source")
	if err != nil {
		return Works{}, err
	}
	w := Works{Articles: len(all), Work: map[string]string{}}
	for _, o := range all {
		w.Work[o.Ref.ID] = o.Ref.ID
	}
	for _, o := range all {
		x, err := refs.Read[Source](o)
		if err != nil {
			return Works{}, err
		}
		for _, to := range x.Relations {
			a, b := w.Work[o.Ref.ID], w.Work[to.Source.ID]
			for id, name := range w.Work {
				if name == a || name == b {
					w.Work[id] = min(a, b)
				}
			}
		}
	}
	for id, name := range w.Work {
		if id == name {
			w.Independent++
		}
	}
	return w, nil
}
