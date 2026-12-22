package manuscript

import (
	"errors"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Anchor ties something to words of one version, or to a figure of it.
type Anchor struct {
	Document refs.Ref `json:"document"`
	Sentence string   `json:"sentence"`
	Span     Span     `json:"span"`
	Text     string   `json:"text"`
	Figure   string   `json:"figure,omitempty"`
}

// Place is where an anchor stands in another version. It is pending when the
// words around it changed, and nobody looked at it since.
type Place struct {
	Sentence string `json:"sentence"`
	Span     Span   `json:"span"`
	Text     string `json:"text"`
	State    string `json:"state"`
}

const (
	Confirmed = "confirmed"
	Pending   = "pending"
)

// text is a version of a document that is open on the desk.
type text struct {
	Document
	ref  refs.Ref
	at   map[string]spot
	born map[string][]string // the sentences that were made from one
}

func (t *text) said(sentence string) string { return t.at[sentence].text }

// ofSentence names a sentence of the version.
func (t *text) ofSentence(id string) refs.Ref {
	return refs.Ref{Study: t.ref.Study, Kind: "sentence", ID: t.ref.ID + "#" + id, Version: t.ref.Version, SHA256: t.Document.at(t.at[id]).SHA256}
}

type kept[T any] struct {
	Ref refs.Ref
	Is  T
}

// desk holds the newest state of a paper. It was read under one lock, and
// everything older that it needs never changes.
type desk struct {
	*Store
	study    refs.Study
	id       string
	paper    kept[Paper]
	heads    map[string]refs.Ref // the newest version of every document
	claims   []kept[Claim]
	notes    map[string]kept[Notes]
	mentions []kept[Mention]
	texts    map[refs.Ref]*text
}

func (s *Store) desk(study refs.Study, paper string) (*desk, error) {
	d := &desk{Store: s, study: study, id: paper, heads: map[string]refs.Ref{}, notes: map[string]kept[Notes]{}, texts: map[refs.Ref]*text{}}
	err := s.Journal.Read(study, []refs.Lock{refs.Papers}, func(v *refs.View) error {
		o, err := v.Latest("paper", paper)
		if err != nil {
			return err
		}
		d.paper.Ref = o.Ref
		if d.paper.Is, err = refs.Read[Paper](o); err != nil {
			return err
		}
		return errors.Join(
			members(v, "document", paper, func(id string, o refs.Object) error { d.heads[id] = o.Ref; return nil }),
			members(v, "paper_claim", paper, func(_ string, o refs.Object) error { return push(&d.claims, o) }),
			members(v, "mention", paper, func(_ string, o refs.Object) error { return push(&d.mentions, o) }),
			members(v, "annotation", paper, func(id string, o refs.Object) error {
				x, err := refs.Read[Notes](o)
				d.notes[id] = kept[Notes]{o.Ref, x}
				return err
			}))
	})
	return d, err
}

func push[T any](list *[]kept[T], o refs.Object) error {
	x, err := refs.Read[T](o)
	*list = append(*list, kept[T]{o.Ref, x})
	return err
}

// members reads the newest version of every object of a kind in a paper.
func members(v *refs.View, kind, paper string, fn func(id string, o refs.Object) error) error {
	ids, err := v.IDs(kind)
	if err != nil {
		return err
	}
	for _, full := range ids {
		id, ok := strings.CutPrefix(full, paper+"/")
		if !ok {
			continue
		}
		o, err := v.Latest(kind, full)
		if err == nil {
			err = fn(id, o)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// text opens a version of a document.
func (d *desk) text(ref refs.Ref) (*text, error) {
	if t := d.texts[ref]; t != nil {
		return t, nil
	}
	x, err := load[Document](d.disk(), "document", ref)
	if err != nil {
		return nil, err
	}
	t := &text{x, ref, map[string]spot{}, map[string][]string{}}
	for _, y := range x.spots() {
		s := x.at(y)
		t.at[s.ID] = y
		for _, o := range s.From {
			if list := t.born[o.Sentence]; len(list) == 0 || list[len(list)-1] != s.ID {
				t.born[o.Sentence] = append(list, s.ID)
			}
		}
	}
	d.texts[ref] = t
	return t, nil
}

// chain lists the versions that led to one, from the first.
func (d *desk) chain(to refs.Ref) ([]*text, error) {
	out := []*text{}
	for {
		t, err := d.text(to)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
		if t.Alignment == nil {
			break
		}
		to = t.Alignment.Against
	}
	slices.Reverse(out)
	return out, nil
}

// checkAnchor compares an anchor with the version that it names.
func (d *desk) checkAnchor(a Anchor) error {
	owner, _, _ := strings.Cut(a.Document.ID, "/")
	if a.Document.Study != d.study || owner != d.id {
		return invalid("anchor.document")
	}
	t, err := d.text(a.Document)
	if err != nil {
		return err
	}
	if a.Figure != "" {
		if a.Sentence != "" || !slices.ContainsFunc(t.Figures, func(f Figure) bool { return f.ID == a.Figure }) {
			return invalid("anchor.figure")
		}
		return nil
	}
	if _, ok := t.at[a.Sentence]; !ok {
		return invalid("anchor.sentence")
	}
	return quoted(t.said(a.Sentence), a.Span, a.Text)
}

// follow finds the words of an anchor in another version. A sentence that was
// divided can be in several places, and one that was deleted is in none.
func (d *desk) follow(a Anchor, to refs.Ref) ([]Place, error) {
	chain, err := d.chain(to)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(chain, func(t *text) bool { return t.ref == a.Document })
	if i < 0 || a.Figure != "" {
		return []Place{}, nil
	}
	out := []Place{{a.Sentence, a.Span, a.Text, Confirmed}}
	for ; i+1 < len(chain); i++ {
		next := []Place{}
		for _, p := range out {
			next = append(next, p.step(chain[i], chain[i+1])...)
		}
		out = next
	}
	return out, nil
}

func (p Place) step(from, to *text) []Place {
	if at, ok := to.at[p.Sentence]; ok {
		p.Span = carried(from.said(p.Sentence), at.text, p.Span)
		p.Text = cut(at.text, p.Span)
		return []Place{p}
	}
	out := []Place{}
	for _, id := range to.born[p.Sentence] {
		s := to.Document.at(to.at[id])
		if !slices.ContainsFunc(s.From, func(o Origin) bool { return o.Sentence == p.Sentence && meets(o.Span, p.Span) }) {
			continue
		}
		q := Place{id, Span{0, s.Span[1] - s.Span[0]}, to.said(id), Pending}
		// The same words may still stand there once. Else it is the whole sentence.
		if i := strings.Index(q.Text, p.Text); i >= 0 && !strings.Contains(q.Text[i+1:], p.Text) {
			from := counter(q.Text)
			q.Span = Span{from(i), from(i + len(p.Text))}
			q.Text = p.Text
		}
		out = append(out, q)
	}
	return out
}

// carried moves a range into a text that differs only in spaces, width or case.
func carried(from, to string, s Span) Span {
	if from == to {
		return s
	}
	_, a := normalized(from)
	_, b := normalized(to)
	out := Span{-1, -1}
	for i, at := range a {
		if i < len(b) && meets(at, s) {
			if out[0] < 0 {
				out[0] = b[i][0]
			}
			out[1] = b[i][1]
		}
	}
	if out[0] < 0 {
		return Span{0, len([]rune(to))}
	}
	return out
}

// head is the newest version of the document that a version belongs to.
func (d *desk) head(document refs.Ref) refs.Ref {
	return d.heads[strings.TrimPrefix(document.ID, d.id+"/")]
}

// now finds an anchor in the newest version of its document.
func (d *desk) now(a Anchor) ([]Place, error) { return d.follow(a, d.head(a.Document)) }

// cutSentence splits the name of a sentence into its document and its own id.
func cutSentence(ref refs.Ref) (document refs.Ref, id string, ok bool) {
	owner, id, ok := strings.Cut(ref.ID, "#")
	return refs.Ref{Study: ref.Study, Kind: "document", ID: owner, Version: ref.Version}, id, ok
}

// version completes the name of a version of this paper with its digest.
func (d *desk) version(document refs.Ref) (refs.Ref, bool) {
	head := d.head(document)
	if head.Kind == "" {
		return refs.Ref{}, false
	}
	chain, err := d.chain(head)
	if err != nil {
		return refs.Ref{}, false
	}
	for _, t := range chain {
		if t.ref.ID == document.ID && t.ref.Version == document.Version {
			return t.ref, true
		}
	}
	return refs.Ref{}, false
}

func sortedKeys[T any](m map[string]T) []string { return slices.Sorted(maps.Keys(m)) }

// each reads the published version of every object in a folder, newest only.
func each[T any](d disk, study refs.Study, kind, dir string, fn func(refs.Ref, T) error) error {
	ids, err := d.list(dir)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err = newest(d, study, kind, id, path.Join(dir, id), fn); err != nil {
			return err
		}
	}
	return nil
}

func newest[T any](d disk, study refs.Study, kind, id, dir string, fn func(refs.Ref, T) error) error {
	files, err := d.list(dir)
	if err != nil {
		return err
	}
	ref := refs.Ref{Study: study, Kind: kind, ID: id}
	for _, f := range files {
		if n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(f, "v"), ".json")); err == nil {
			ref.Version = max(ref.Version, n)
		}
	}
	if ref.Version == 0 {
		return nil
	}
	b, err := d.root.ReadFile(path.Join(dir, "v"+strconv.Itoa(ref.Version)+".json"))
	if err != nil {
		return err
	}
	ref.SHA256 = fs.Hash(b)
	x, err := refs.Read[T](refs.Object{Ref: ref, Content: b})
	if err != nil {
		return err
	}
	return fn(ref, x)
}

// list names the entries of a folder in order. A missing folder is empty.
func (d disk) list(dir string) ([]string, error) {
	names, err := fs.Names(d.root, dir)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil, nil
	}
	names = slices.DeleteFunc(names, func(n string) bool { return strings.HasPrefix(n, ".") })
	slices.Sort(names)
	return names, err
}
