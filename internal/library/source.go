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

func (f File) known() bool { return one(f.Kind, "pdf", "html", "text") && digest(f.SHA256) }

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
		if !x.known() || x.Source.ID == id {
			return invalid("relations")
		}
		if _, err := r.Source(x.Source); err != nil {
			return err
		}
	}
	return nil
}

func (x Relation) known() bool {
	return one(x.Kind, "preprint_of", "published_as", "corrects", "shares_data")
}

func (a Article) stated() error {
	switch {
	case blank(a.Title):
		return invalid("title")
	case !one(a.Edition, "preprint", "published", "correction", "other"):
		return invalid("edition")
	case !a.File.known():
		return invalid("file")
	}
	return nil
}

// CheckSource says what AddSource would refuse, before anybody keeps the file.
func (s *Store) CheckSource(study refs.Study, q SourceRequest) error {
	if err := q.stated(); err != nil {
		return err
	}
	return s.Journal.Read(study, []refs.Lock{refs.Library}, func(v *refs.View) error {
		r := s.At(v)
		if err := r.sameReading(q.name("source"), q.File); err != nil {
			return err
		}
		return q.check(r, q.name("source"))
	})
}

// AddSource registers an article, or a new version of it. The text of its file
// is read on the first import.
func (s *Store) AddSource(study refs.Study, by refs.Actor, q SourceRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	if err := q.stated(); err != nil {
		return refs.Object{}, err
	}
	text, err := s.text(study, q.File)
	if err != nil {
		return refs.Object{}, err
	}
	return s.put(study, by, q.Head, "source", q, func(r *Reader) (any, error) {
		if err := r.sameReading(q.name("source"), q.File); err != nil {
			return nil, err
		}
		// It also fills in what the request left out, which the content has to have. The
		// digest of the request was taken before.
		if err := q.check(r, q.name("source")); err != nil {
			return nil, err
		}
		return Source{"ariadne.source/v1", q.Article, Extraction{text.Tool, text.OSVersion}}, nil
	})
}

// sameReading refuses to read a file of a source again as another kind. The
// places would have other numbers, and corrections would not follow.
func (r *Reader) sameReading(id string, f File) error {
	list, err := r.versions("source", id)
	for _, o := range list {
		if old, err := r.Source(o.Ref); err != nil {
			return err
		} else if old.File.SHA256 == f.SHA256 && old.File.Kind != f.Kind {
			return invalid("file.kind")
		}
	}
	return err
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
	// Place is where the excerpt stands, as the comparison found it. Without one
	// there is no such place in the original.
	Place      *Position `json:"place"`
	Context    Context   `json:"context"`
	Check      string    `json:"check"`
	TableCheck *string   `json:"table_check"`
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
	text := r.texts[source.File]
	if text == nil {
		if text, err = r.reading(source.File); err != nil {
			return Passage{}, err
		}
		r.texts[source.File] = text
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
	place, around, ok := text.place(x, source.File.Kind)
	if !ok {
		return p, nil
	}
	place.Source, place.File = x.Source.ID, source.File
	p.Place = &place
	if x.Span[0] < 0 || x.Span[1] > len(around) || string(around[x.Span[0]:x.Span[1]]) != x.Quote {
		return p, nil
	}
	p.Check = OK
	p.Context = Context{string(around[max(0, x.Span[0]-40):x.Span[0]]), string(around[x.Span[1]:min(len(around), x.Span[1]+40)])}
	if x.Loc.Table != nil {
		p.table(text, around)
	}
	return p, nil
}

// place finds where an excerpt stands, and the text that its span counts in. A
// quote, its use and a correction all go by this answer. Nobody can check a
// paragraph on a page that is only a picture, so all of the page is one place.
// So is a cell, however many rows and columns it takes.
func (t *Text) place(x Excerpt, kind string) (at Position, around []rune, ok bool) {
	page := t.Pages[x.Loc.Page-1]
	at.Page = x.Loc.Page
	switch c := x.Loc.Table; {
	case page.Text != "layer":
		if x.Corrected != nil {
			around = []rune(x.Corrected.Text)
		}
		return at, around, true
	case c != nil && kind == "html":
		i := slices.IndexFunc(t.Cells, func(x Cell) bool { return x.at(*c) })
		if i < 0 {
			return at, nil, false
		}
		at.Cell = t.Cells[i].place()
		return at, []rune(t.Cells[i].Text), true
	case x.Loc.Paragraph < 1 || x.Loc.Paragraph > len(page.Paragraphs):
		return at, nil, false
	}
	at.Paragraph = x.Loc.Paragraph
	return at, []rune(page.Paragraphs[at.Paragraph-1].Text), true
}

// table compares the headers. Only HTML has cells, and not every table there says
// clearly under which headers they are. In other text the label of the row has to
// be on the line of the number, and nobody but the researcher can tell the column.
func (p *Passage) table(t *Text, around []rune) {
	at := p.Loc.Table
	if p.Place.Cell != [3]int{} {
		x := t.Cells[slices.IndexFunc(t.Cells, func(x Cell) bool { return x.at(*at) })]
		if x.Text != p.Quote || !x.Unsure && (x.RowHeader != at.RowHeader || x.ColHeader != at.ColHeader) {
			p.Check = QuoteMismatch
		} else if !x.Unsure {
			*p.TableCheck = OK
		}
		return
	}
	label := p.RowLabelSpan
	if label == nil || label[0] < 0 || label[1] <= label[0] || label[1] > len(around) || !p.ColumnConfirmed {
		return
	}
	onLine := slices.ContainsFunc(lines(string(around)), func(l Span) bool {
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
		x, err := r.Source(o.Ref)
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
