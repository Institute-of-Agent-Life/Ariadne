package manuscript

import (
	"errors"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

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
// words around it or the picture changed, and nobody looked at it since.
type Place struct {
	Sentence string `json:"sentence"`
	Span     Span   `json:"span"`
	Text     string `json:"text"`
	State    string `json:"state"`
	Figure   string `json:"figure,omitempty"`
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
	went map[string][]Pair // by the old sentence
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
	shut     map[refs.Ref]string // the newest versions whose words were asked about
}

func (s *Store) empty(study refs.Study, paper string) *desk {
	return &desk{Store: s.remembering(), study: study, id: paper, heads: map[string]refs.Ref{}, notes: map[string]kept[Notes]{}, texts: map[refs.Ref]*text{}, shut: map[refs.Ref]string{}}
}

func (s *Store) desk(study refs.Study, paper string) (*desk, error) {
	d := s.empty(study, paper)
	if err := s.Journal.Read(study, []refs.Lock{refs.Papers}, d.read); err != nil {
		return d, err
	}
	d.memory.papers[study.Dir()+"/"+paper] = d
	state, err := d.shown(Derived, d.paper.Ref)
	if err == nil && state != open {
		err = refuse(state)
	}
	return d, err
}

// closed says why the words of a document may not be shown now, or is empty. It
// asks about the newest version and all before it, because what is said about one
// depends on the others, and about the marks, which every answer about it uses.
func (d *desk) closed(document refs.Ref) (string, error) {
	head := d.head(document)
	if state, ok := d.shut[head]; ok || head.ID == "" {
		return state, nil
	}
	state, err := d.hides(head)
	if marks := d.marks(head); err == nil && marks.ID != "" {
		var more string
		more, err = d.shown(Derived, marks)
		state = worse(state, more)
	}
	if err == nil {
		d.shut[head] = state
	}
	return state, err
}

// marks names the marks that belong to a document.
func (d *desk) marks(document refs.Ref) refs.Ref {
	return d.notes[strings.TrimPrefix(document.ID, d.id+"/")].Ref
}

// writable refuses to compare a request with words that may not be shown.
func (d *desk) writable(document refs.Ref) error {
	state, err := d.closed(document)
	if err == nil && state != open {
		err = refuse(state)
	}
	return err
}

// opened gives the newest version of a document for an answer about it.
func (d *desk) opened(document string) (*text, error) {
	head, ok := d.heads[document]
	if !ok {
		return nil, refs.ErrNotFound
	}
	if err := d.writable(head); err != nil {
		return nil, err
	}
	return d.text(head)
}

func (d *desk) read(v *refs.View) error {
	o, err := v.Latest("paper", d.id)
	if err == nil {
		err = d.lay(o)
	}
	if err != nil {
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

// lay puts the newest version of the paper or of a member on the desk.
func (d *desk) lay(o refs.Object) error {
	id := strings.TrimPrefix(o.Ref.ID, d.id+"/")
	d.seen = append(d.seen, o.Ref)
	switch o.Ref.Kind {
	case "paper":
		x, err := refs.Read[Paper](o)
		d.paper = kept[Paper]{o.Ref, x}
		return err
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
	t := &text{x, ref, map[string]spot{}, map[string][]Pair{}}
	if x.Alignment != nil {
		for _, p := range x.Alignment.Pairs {
			t.went[p.Old] = append(t.went[p.Old], p)
		}
	}
	for _, y := range x.spots() {
		t.at[x.at(y).ID] = y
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
	if err := d.writable(a.Document); err != nil {
		return err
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

// follow finds the words of an anchor in another version, and is the only way
// from one version to the next. Words that were divided are in several places,
// and what was deleted is in none.
func (d *desk) follow(a Anchor, to refs.Ref) ([]Place, error) {
	chain, err := d.chain(to)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(chain, func(t *text) bool { return t.ref == a.Document })
	if i < 0 {
		return []Place{}, nil
	}
	out := []Place{{a.Sentence, a.Span, a.Text, Confirmed, a.Figure}}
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
	if p.Figure != "" {
		return p.picture(from, to)
	}
	out := []Place{}
	for _, x := range to.went[p.Sentence] {
		if !meets(x.Source, p.Span) {
			continue
		}
		q := Place{Sentence: x.New, Span: x.Target, State: Pending}
		old, now := cut(from.said(x.Old), x.Source), cut(to.said(x.New), x.Target)
		if x.How == Same {
			q.State = p.State
		}
		at, ok := carried(old, now, Span{max(p.Span[0], x.Source[0]) - x.Source[0], min(p.Span[1], x.Source[1]) - x.Source[0]})
		if !ok && norm(old) == norm(now) {
			continue // white space between the parts
		}
		if !ok && strings.Count(old, p.Text) == 1 {
			at, ok = once(now, p.Text)
		}
		if ok { // else all that became of the part is to be looked at
			q.Span = Span{x.Target[0] + at[0], x.Target[0] + at[1]}
		}
		q.Text = cut(to.said(x.New), q.Span)
		out = append(out, q)
	}
	return out
}

// stays says whether words were only moved: they stand at one place, which is
// exactly the other anchor, and nobody has to look at them again.
func (d *desk) stays(from, to Anchor) (bool, error) {
	places, err := d.follow(from, to.Document)
	return len(places) == 1 && places[0] == Place{to.Sentence, to.Span, to.Text, Confirmed, to.Figure}, err
}

// picture follows a figure. It is another one when another file stands there, and
// nobody knows which one it is when the file has no name.
func (p Place) picture(from, to *text) []Place {
	find := func(t *text) int {
		return slices.IndexFunc(t.Figures, func(f Figure) bool { return f.ID == p.Figure })
	}
	i, j := find(from), find(to)
	if i < 0 || j < 0 {
		return nil
	}
	if x := from.Figures[i].File; x == "" || x != to.Figures[j].File {
		p.State = Pending
	}
	return []Place{p}
}

// once finds words that stand in a text one time, and not as a part of a number.
func once(text, words string) (Span, bool) {
	i := strings.Index(text, words)
	if i < 0 || strings.Contains(text[i+1:], words) {
		return Span{}, false
	}
	at := counter(text)
	s := Span{at(i), at(i + len(words))}
	return s, quoted(text, s, words) == nil
}

// carried moves a range into a text that differs only in spaces, width or case, or
// that has more or less around the same words.
func carried(from, to string, s Span) (Span, bool) {
	if from == to {
		return s, true
	}
	x, a := normalized(from)
	y, b := normalized(to)
	if i := within(y, x); i >= 0 {
		b = b[i : i+len(x)]
	} else if i = within(x, y); i >= 0 {
		a = a[i : i+len(y)]
	} else {
		return Span{}, false
	}
	first := slices.IndexFunc(a, func(at Span) bool { return meets(at, s) })
	if first < 0 {
		return Span{}, false
	}
	last := first
	for last+1 < len(a) && meets(a[last+1], s) {
		last++
	}
	return Span{b[first][0], b[last][1]}, true
}

// within finds the only place of a text in another one, or gives -1.
func within(text, part []rune) int {
	all, one := string(text), string(part)
	i := strings.Index(all, one)
	if i < 0 || one == "" || strings.Contains(all[i+1:], one) {
		return -1
	}
	return utf8.RuneCountInString(all[:i])
}

// meet says whether two anchors share words or a figure, in the later of their
// versions. It is pending when one of them is, and empty when they do not.
func (d *desk) meet(a, b Anchor) (string, error) {
	if a.Document.Study != b.Document.Study || a.Document.ID != b.Document.ID {
		return "", nil
	}
	to := a.Document
	if b.Document.Version > to.Version {
		to = b.Document
	}
	x, err := d.follow(a, to)
	if err != nil {
		return "", err
	}
	y, err := d.follow(b, to)
	return together(x, y), err
}

func together(a, b []Place) string {
	out := ""
	for _, p := range a {
		for _, q := range b {
			if p.Sentence != q.Sentence || p.Figure != q.Figure || p.Figure == "" && !meets(p.Span, q.Span) {
				continue
			}
			if p.State == Confirmed && q.State == Confirmed {
				return Confirmed
			}
			out = Pending
		}
	}
	return out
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
	return t.whole(id), t.said(id) != "", nil
}

func (t *text) whole(id string) Anchor {
	text := t.said(id)
	return Anchor{Document: t.ref, Sentence: id, Span: Span{0, len([]rune(text))}, Text: text}
}

// at anchors the words of one assertion.
func (c Claim) at(a Assertion) Anchor {
	return Anchor{Document: c.Anchor.Document, Sentence: c.Anchor.Sentence, Span: a.Span, Text: a.Text}
}

// under lists the evidence and the results of a sentence of this paper, with the
// claims and the marks that name them.
func (d *desk) under(sentence refs.Ref) ([]refs.Ref, error) {
	at, ok, err := d.whole(sentence)
	if err != nil || !ok {
		return nil, err
	}
	out := []refs.Ref{}
	add := func(a Anchor, list []refs.Ref) {
		here, e := d.meet(a, at)
		if err = errors.Join(err, e); here != "" {
			out = append(out, list...)
		}
	}
	if marks := d.marks(at.Document); marks.ID != "" {
		out = append(out, marks)
	}
	for _, c := range d.claims {
		if c.Is.Result != nil {
			add(c.Is.Anchor, []refs.Ref{c.Ref, c.Is.Result.Ref})
		}
		for _, a := range c.Is.Assertions {
			add(c.Is.at(a), append(a.refs(), c.Ref))
		}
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
