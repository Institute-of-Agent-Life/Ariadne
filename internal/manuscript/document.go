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
	Next      int        `json:"next"` // the last number that an id was made of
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
	r, err := s.write(study, by, q.Head, "document", body, func(tx *refs.Tx) error {
		if _, err := tx.Latest("paper", q.Paper); err != nil {
			return err
		}
		if err := follows(tx, "document", id, q.BaseVersion); err != nil {
			return err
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
	})
	if err != nil {
		return refs.Object{}, err
	}
	return r.Outputs[0], nil
}

// succeed compares the new version with the one that it follows.
func (d *Document) succeed(tx *refs.Tx, id string, q ImportRequest) error {
	var old refs.Object
	var err error
	switch {
	case q.Ancestor != nil:
		old, err = tx.Resolve(*q.Ancestor)
	case q.BaseVersion > 0:
		old, err = tx.Latest("document", id)
	default:
		if len(q.Anchors) > 0 {
			return invalid("anchors")
		}
		d.Next = d.name(nil, 0)
		return nil
	}
	if err != nil {
		return err
	}
	was, err := refs.Read[Document](old)
	if err != nil {
		return err
	}
	next := was.Next
	if q.Ancestor != nil && q.BaseVersion > 0 {
		// The numbers of an earlier copy from the same person are taken too.
		last, err := tx.Latest("document", id)
		if err != nil {
			return err
		}
		sent, err := refs.Read[Document](last)
		if err != nil {
			return err
		}
		next = max(next, sent.Next)
	}
	from, err := succeed(&was.Structure, &d.Structure, q.Anchors)
	if err != nil {
		return err
	}
	d.Next = d.name(from, next)
	d.Alignment = from.alignment(old.Ref)
	return nil
}

// Bytes reads a file of a document: its source, its extract or its base.
func (s *Store) Bytes(document refs.Ref, f File) ([]byte, error) {
	paper, _, _ := strings.Cut(document.ID, "/")
	b, err := s.disk().bytes(document.Study, paper, f.SHA256)
	if err == nil && fs.Hash(b) != f.SHA256 {
		err = refs.ErrDamaged
	}
	return b, err
}

func (d disk) bytes(study refs.Study, paper, sha256 string) ([]byte, error) {
	raw, err := d.root.ReadFile(d.dir(study, "paper_file", paper+"/"+sha256) + ".json")
	if err != nil {
		return nil, refs.ErrNotFound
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
	head, ok := d.heads[document]
	if !ok {
		return nil, refs.ErrNotFound
	}
	out := []Likeness{}
	chain, err := d.chain(head)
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
