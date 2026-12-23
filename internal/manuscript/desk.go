package manuscript

import (
	"errors"
	"maps"
	"os"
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
	seen     []refs.Ref // everything that was read, in its order
	texts    map[refs.Ref]*text
}

func (s *Store) empty(study refs.Study, paper string) *desk {
	return &desk{Store: s.remembering(), study: study, id: paper, heads: map[string]refs.Ref{}, notes: map[string]kept[Notes]{}, texts: map[refs.Ref]*text{}}
}

func (s *Store) desk(study refs.Study, paper string) (*desk, error) {
	d := s.empty(study, paper)
	return d, s.Journal.Read(study, []refs.Lock{refs.Papers}, d.read)
}

func (d *desk) read(v *refs.View) error {
	o, err := v.Latest("paper", d.id)
	if err != nil {
		return err
	}
	d.paper.Ref, d.seen = o.Ref, append(d.seen, o.Ref)
	if d.paper.Is, err = refs.Read[Paper](o); err != nil {
		return err
	}
	for _, kind := range members {
		ids, err := v.IDs(kind)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if !strings.HasPrefix(id, d.id+"/") {
				continue
			}
			o, err := v.Latest(kind, id)
			if err == nil {
				err = d.lay(o)
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// members are the kinds that belong to a paper and have versions.
var members = []string{"document", "annotation", "paper_claim", "mention"}

// lay puts the newest version of a member on the desk.
func (d *desk) lay(o refs.Object) error {
	id := strings.TrimPrefix(o.Ref.ID, d.id+"/")
	d.seen = append(d.seen, o.Ref)
	switch o.Ref.Kind {
	case "document":
		d.heads[id] = o.Ref
	case "annotation":
		x, err := refs.Read[Notes](o)
		d.notes[id] = kept[Notes]{o.Ref, x}
		return err
	case "paper_claim":
		return push(&d.claims, o)
	case "mention":
		return push(&d.mentions, o)
	}
	return nil
}

func push[T any](list *[]kept[T], o refs.Object) error {
	x, err := refs.Read[T](o)
	*list = append(*list, kept[T]{o.Ref, x})
	return err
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
	first := slices.IndexFunc(a, func(at Span) bool { return meets(at, s) })
	last := first
	for last+1 < len(a) && meets(a[last+1], s) {
		last++
	}
	return Span{b[first][0], b[last][1]}
}

// meet says whether two anchors stand in the same sentence, in the later of
// their versions.
func (d *desk) meet(a, b Anchor) (bool, error) {
	if a.Document.Study != b.Document.Study || a.Document.ID != b.Document.ID {
		return false, nil
	}
	to := a.Document
	if b.Document.Version > to.Version {
		to = b.Document
	}
	x, err := d.follow(a, to)
	if err != nil {
		return false, err
	}
	y, err := d.follow(b, to)
	return slices.ContainsFunc(x, func(p Place) bool {
		return slices.ContainsFunc(y, func(q Place) bool { return p.Sentence == q.Sentence })
	}), err
}

// whole anchors all words of a sentence of this paper.
func (d *desk) whole(sentence refs.Ref) (Anchor, bool, error) {
	document, id, _ := cutSentence(sentence)
	at, ok := d.version(document)
	if !ok {
		return Anchor{}, false, nil
	}
	t, err := d.text(at)
	if err != nil {
		return Anchor{}, false, err
	}
	text := t.said(id)
	return Anchor{Document: at, Sentence: id, Span: Span{0, len([]rune(text))}, Text: text}, text != "", nil
}

// under lists the evidence and the results of a sentence of this paper, by the
// newest marks.
func (d *desk) under(sentence refs.Ref) ([]refs.Ref, error) {
	at, ok, err := d.whole(sentence)
	if err != nil || !ok {
		return nil, err
	}
	out := []refs.Ref{}
	add := func(a Anchor, list []refs.Ref) {
		here, e := d.meet(a, at)
		if err = errors.Join(err, e); here {
			out = append(out, list...)
		}
	}
	for _, c := range d.claims {
		add(c.Is.Anchor, c.Is.refs())
	}
	for _, id := range sortedKeys(d.notes) {
		for _, b := range d.notes[id].Is.Numbers {
			add(b.Anchor, b.Value.refs())
		}
		for _, m := range d.notes[id].Is.Margins {
			add(m.Anchor, m.refs())
		}
	}
	return out, err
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
	chain, err := d.chain(d.head(document))
	if err != nil {
		return refs.Ref{}, false
	}
	for _, t := range chain {
		if t.ref.Study == document.Study && t.ref.ID == document.ID && t.ref.Version == document.Version {
			return t.ref, true
		}
	}
	return refs.Ref{}, false
}

func sortedKeys[T any](m map[string]T) []string { return slices.Sorted(maps.Keys(m)) }

// versions lists every version of an object that has versions.
func (d disk) versions(study refs.Study, kind, id string) ([]refs.Ref, error) {
	files, err := d.list(d.dir(study, kind, id))
	out := []refs.Ref{}
	for _, f := range files {
		if n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(f, "v"), ".json")); err == nil {
			out = append(out, refs.Ref{Study: study, Kind: kind, ID: id, Version: n})
		}
	}
	return out, err
}

// latest reads the newest version of every object that all lists, which names
// the versions of one object after another. A change that is not there as a whole
// is left out: what is being published was asked for between two equal lists.
func (d disk) latest(study refs.Study, all func() ([]refs.Ref, error)) ([]refs.Object, error) {
	for {
		before, err := all()
		half, e := d.j.Unpublished(study)
		after, f := all()
		if err = errors.Join(err, e, f); err != nil {
			return nil, err
		}
		if !slices.Equal(before, after) {
			continue
		}
		out := []refs.Object{}
		for _, r := range before {
			if half[d.file(r)] {
				continue
			}
			if n := len(out) - 1; n < 0 || out[n].Ref.Kind != r.Kind || out[n].Ref.ID != r.ID {
				out = append(out, refs.Object{Ref: r})
			} else {
				out[n].Ref.Version = max(out[n].Ref.Version, r.Version)
			}
		}
		for i := range out {
			o := &out[i]
			if o.Content, err = d.j.Root.ReadFile(d.file(o.Ref)); err != nil {
				return nil, err
			}
			o.Ref.SHA256 = fs.Hash(o.Content)
		}
		return out, nil
	}
}

// list names the entries of a folder in order. A missing folder is empty.
func (d disk) list(dir string) ([]string, error) {
	names, err := fs.Names(d.j.Root, dir)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil, nil
	}
	names = slices.DeleteFunc(names, func(n string) bool { return strings.HasPrefix(n, ".") })
	slices.Sort(names)
	return names, err
}
