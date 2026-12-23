package manuscript

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const (
	Main     = "main"
	Incoming = "incoming" // what a co-author sent back
)

type File struct {
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

// Document is one version of one text of a paper. The files behind it stay as
// they were. For a DOCX the base was written from the extract by the named
// converter, and all that is said about unchanged bytes is about the base.
type Document struct {
	Schema    string    `json:"schema"`
	Line      string    `json:"line"`
	Ancestor  *refs.Ref `json:"ancestor"` // the main version that an incoming one was made from
	Format    string    `json:"format"`
	Source    File      `json:"source"`
	Extracted *File     `json:"extracted"`
	Converter string    `json:"converter"`
	Base      File      `json:"base"`
	Structure
	Alignment *Alignment `json:"alignment"`
	Baseline  *Alignment `json:"baseline,omitempty"` // of a letter that follows another, with the ancestor
	Next      int        `json:"next"`               // the last number that an id was made of
}

// stored bytes of a paper, named by their digest.
type blob struct {
	Bytes []byte `json:"bytes"`
}

type ImportRequest struct {
	library.Head
	Paper    string    `json:"paper"`
	Incoming string    `json:"incoming"` // names what a co-author sent, or is empty
	Ancestor *refs.Ref `json:"ancestor"`
	Format   string    `json:"format"`
	Data     []byte    `json:"data"`
	Anchors  []Tie     `json:"anchors"`
}

// Import stores a new version of a document. A sentence that did not change
// keeps its id, and everything else says where it came from. What a co-author
// sent never becomes the main version here.
func (s *Store) Import(study refs.Study, by refs.Actor, q ImportRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	// What a co-author sent has its own line, which only Incoming can name.
	if strings.ContainsAny(q.ID, "@/") {
		return refs.Object{}, invalid("id")
	}
	id := q.Paper + "/" + q.ID
	if q.Incoming != "" {
		id += "@" + q.Incoming
		if q.Ancestor == nil {
			return refs.Object{}, refuse("ancestor_required")
		}
		if q.Ancestor.Kind != "document" || q.Ancestor.Study != study || q.Ancestor.ID != q.Paper+"/"+q.ID {
			return refs.Object{}, invalid("ancestor")
		}
	} else if q.Ancestor != nil {
		return refs.Object{}, invalid("ancestor")
	}
	p, err := parse(q.Format, q.Data)
	if err != nil {
		return refs.Object{}, err
	}
	d := Document{Schema: "ariadne.manuscript/v1", Line: Main, Ancestor: q.Ancestor, Format: q.Format,
		Source: File{fs.Hash(q.Data), len(q.Data)}, Base: File{fs.Hash(p.base), len(p.base)}, Structure: p.Structure}
	files := [][]byte{q.Data}
	if q.Incoming != "" {
		d.Line = Incoming
	}
	if q.Format == Docx {
		d.Converter, d.Extracted = converter, &File{fs.Hash(p.extracted), len(p.extracted)}
		files = append(files, p.extracted, p.base)
	}
	body := struct {
		ImportRequest
		Data File `json:"data"`
	}{q, d.Source}
	var no error
	plan := func(tx *refs.Tx) error {
		if err := follows(tx, "document", id, q.BaseVersion); err != nil {
			return err
		}
		if no != nil {
			return no
		}
		if err := d.succeed(tx, id, q); err != nil {
			return err
		}
		if _, err := tx.Put("document", id, q.BaseVersion, d); err != nil {
			return err
		}
		done := map[string]bool{}
		for _, b := range files {
			name := q.Paper + "/" + fs.Hash(b)
			if _, err := tx.Version("paper_file", name, 0); err == nil || done[name] {
				continue
			} else if !errors.Is(err, refs.ErrNotFound) {
				return err
			}
			done[name] = true
			if _, err := tx.Put("paper_file", name, 0, blob{b}); err != nil {
				return err
			}
		}
		return nil
	}
	r, err := s.settle(study, by, q.Head, "document", q.Paper, body, func(at *desk) (func(*refs.Tx) error, error) {
		// A tie or a likeness would tell about words that may not be shown.
		before := []refs.Ref{}
		if head := at.heads[strings.TrimPrefix(id, q.Paper+"/")]; head.ID != "" {
			before = append(before, head)
		}
		if q.Ancestor != nil {
			before = append(before, *q.Ancestor)
		}
		if no = at.permitted(before...); no == nil {
			no = at.confirmed(at.paper.Is)
		}
		return plan, nil
	})
	if err != nil {
		return refs.Object{}, err
	}
	return r.Outputs[0], nil
}

// succeed compares the new version with the one that it follows. A letter also
// follows its own line, which names its sentences. The version that it was made
// from only says what the co-author changed.
func (d *Document) succeed(tx *refs.Tx, id string, q ImportRequest) error {
	open := func(o refs.Object, err error) (*Document, refs.Ref, error) {
		if err != nil {
			return nil, o.Ref, err
		}
		x, err := refs.Read[Document](o)
		return &x, o.Ref, err
	}
	if q.Ancestor == nil && q.BaseVersion == 0 {
		if len(q.Anchors) > 0 {
			return invalid("anchors")
		}
		d.Next = d.name(nil, 0)
		return nil
	}
	var start *succession
	next, last, ref, ties := 0, (*Document)(nil), refs.Ref{}, q.Anchors
	if q.Ancestor != nil {
		was, at, err := open(tx.Resolve(*q.Ancestor))
		if err != nil {
			return err
		}
		if last, ref, next = was, at, was.Next; q.BaseVersion > 0 {
			if start, err = succeed(&was.Structure, &d.Structure, q.Anchors); err != nil {
				return err
			}
		}
	}
	if q.BaseVersion > 0 {
		var err error
		if last, ref, err = open(tx.Latest("document", id)); err != nil {
			return err
		}
		if start != nil {
			ties = last.passed(q)
		}
	}
	from, err := succeed(&last.Structure, &d.Structure, ties)
	if err != nil && start != nil {
		from, err = succeed(&last.Structure, &d.Structure, nil)
	}
	if err != nil {
		return err
	}
	d.Next = d.name(from, max(next, last.Next))
	d.Alignment = from.alignment(ref)
	if start != nil {
		d.Baseline = start.alignment(*q.Ancestor)
	}
	return nil
}

// passed turns the ties of a letter, which name sentences of the main version,
// into ties to the letter before it.
func (d *Document) passed(q ImportRequest) []Tie {
	out := []Tie{}
	since := d.since()
	if since == nil || since.Against != *q.Ancestor {
		return out
	}
	for _, t := range q.Anchors {
		at := []string{}
		for _, p := range since.Pairs {
			if p.Old == t.Sentence {
				at = append(at, p.New)
			}
		}
		if len(at) == 1 {
			out = append(out, Tie{at[0], t.Text})
		}
	}
	return out
}

// since compares a letter with the version that it was made from.
func (d *Document) since() *Alignment {
	if d.Baseline != nil {
		return d.Baseline
	}
	return d.Alignment
}

// Bytes reads a file of a document: its source, its extract or its base.
func (s *Store) Bytes(document refs.Ref, f File) ([]byte, error) {
	if document.Kind != "document" {
		return nil, refs.ErrKind
	}
	if err := s.permitted(document); err != nil {
		return nil, err
	}
	if state, err := s.shown(Copy, document); err != nil {
		return nil, err
	} else if state != open {
		return nil, refuse(state)
	}
	d, err := load[Document](s.disk(), "document", document)
	if err != nil {
		return nil, err
	}
	if f != d.Source && f != d.Base && (d.Extracted == nil || f != *d.Extracted) {
		return nil, refs.ErrNotFound
	}
	paper, _, _ := strings.Cut(document.ID, "/")
	b, err := s.disk().bytes(document.Study, paper, f.SHA256)
	if err == nil && fs.Hash(b) != f.SHA256 {
		err = refs.ErrDamaged
	}
	return b, err
}

func (d disk) bytes(study refs.Study, paper, sha256 string) ([]byte, error) {
	raw, err := d.read(refs.Ref{Study: study, Kind: "paper_file", ID: paper + "/" + sha256})
	if err != nil {
		return nil, err
	}
	b, err := refs.Read[blob](refs.Object{Content: raw})
	return b.Bytes, err
}

// Likeness says how much of a file stands word for word in a main version.
type Likeness struct {
	Document refs.Ref `json:"document"`
	Same     int      `json:"same"`
	Of       int      `json:"of"`
}

// Ancestors helps to find the version that a file was made from. The researcher
// names it, and nothing is chosen here.
func (s *Store) Ancestors(study refs.Study, paper, document, format string, data []byte) ([]Likeness, error) {
	p, err := parse(format, data)
	if err != nil {
		return nil, err
	}
	d, err := s.desk(study, paper)
	if err != nil {
		return nil, err
	}
	t, err := d.opened(document)
	if err != nil {
		return nil, err
	}
	out := []Likeness{}
	chain, err := d.chain(t.ref)
	if err != nil {
		return nil, err
	}
	for _, x := range chain {
		has, n := map[string]int{}, 0
		for _, y := range x.spots() {
			has[norm(y.text)]++
		}
		all := p.spots()
		for _, y := range all {
			if key := norm(y.text); has[key] > 0 {
				has[key]--
				n++
			}
		}
		out = append(out, Likeness{x.ref, n, len(all)})
	}
	slices.SortStableFunc(out, func(a, b Likeness) int { return cmp.Or(b.Same-a.Same, b.Document.Version-a.Document.Version) })
	return out, nil
}
