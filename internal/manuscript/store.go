package manuscript

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

// Store keeps the papers. A paper belongs to one study and may cite others,
// which it only reads. Only the researcher writes here.
type Store struct {
	Journal *refs.Journal
	Library *library.Store
	Runs    Runs
	// Access and Visibility are asked about every source before anything that
	// was read from it is shown. Without them nothing is shown.
	Access     Access
	Visibility Visibility

	Measurements Measurements
	Hypotheses   Hypotheses
	Compare      func(specdiff.SequenceRequest) (any, error)

	memory *memory
}

// memory keeps what is looked up again and again for one answer: the runs, whose
// files are all read each time, and the papers whose sentences are cited. Lost
// names what is to be taken as if it could not be used any more, and words is what
// was answered about the words of a document, or about an object by itself.
type memory struct {
	runs   map[refs.Ref]func() (*Result, error)
	papers map[string]*desk
	lost   []refs.Ref
	words  map[refs.Ref]string
}

var errLost = errors.New("taken as lost")

func (s *Store) lost(ref refs.Ref) bool {
	return s.memory != nil && slices.Contains(s.memory.lost, ref)
}

func (s *Store) remembering() *Store {
	if s.memory != nil {
		return s
	}
	c := *s
	c.memory = &memory{map[refs.Ref]func() (*Result, error){}, map[string]*desk{}, nil, map[refs.Ref]string{}}
	return &c
}

var (
	ErrNotWired = errors.New("尚未接入所需的来源")
	// ErrRevoked is what Access answers for a source whose permission ended.
	ErrRevoked = errors.New("依据已受限")
)

// How something that is shown was made from a source.
const (
	Derived  = "derived"
	Fragment = "fragment"
	Citation = "citation"
	Copy     = "copy"
)

type Access interface {
	Check(ref refs.Ref, use string) error
}

// Visibility tells the results of a plan that is still blinded from others.
type Visibility interface {
	Visible(ref refs.Ref) (bool, error)
}

// Runs reads the runs that may serve as evidence. One that may not is an error.
type Runs interface {
	Result(run refs.Ref) (*Result, error)
	Output(run refs.Ref, path, sha256 string) ([]byte, error)
}

// Result is what a run reports. Report is nil when it declares no model.
type Result struct {
	Report      *estmodel.Report
	ModelSHA256 string
	EndedAt     time.Time
	Files       []RunFile
}

// RunFile is a file of a run with its role: script, input, support or output.
type RunFile struct {
	Role   string
	SHA256 string
}

// Measurements reads one cell of a stored measurement.
type Measurements interface {
	Cell(ref refs.Ref, row, column string) (Measured, error)
}

// Measured is a number with what is known about it. What is not known is
// empty. The unit is fraction, percent, point or the name of another one. A cell
// without a value gives a reason.
type Measured struct {
	Value   string
	Reason  string
	Unit    string
	Context Context
}

// disk reads published versions without a lock. A version never changes, so a
// writer that holds the lock of a paper can look at other studies this way.
type disk struct{ j *refs.Journal }

// read gives a file unless the change that it belongs to is still being
// published. The other files of that change may not be there yet.
func (d disk) read(ref refs.Ref) ([]byte, error) {
	name := d.file(ref)
	b, err := d.j.Root.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, refs.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	half, err := d.j.Unpublished(ref.Study)
	if err == nil && half[name] {
		err = refs.ErrNotFound
	}
	return b, err
}

func (d disk) dir(study refs.Study, kind, id string) string {
	switch kind {
	case "source", "passage", "claim":
		return path.Join("library", study.Dir(), kind+"s", id)
	case "construct", "measure":
		return path.Join("dictionary", study.Dir(), kind+"s", id)
	case "model":
		return path.Join("models", study.Dir(), id)
	case "paper":
		return path.Join("papers", study.Dir(), id)
	case "comparison", "figure_card":
		return path.Join("papers", study.Dir(), strings.Replace(kind, "_", "-", 1)+"s", id)
	}
	group := map[string]string{"document": "documents", "annotation": "annotations", "paper_claim": "claims", "mention": "mentions", "paper_file": "files"}[kind]
	owner, name, _ := strings.Cut(id, "/")
	return path.Join("papers", study.Dir(), owner, group, strings.Replace(name, "@", "/incoming/", 1))
}

// file is the name of a version. Two kinds have only one.
func (d disk) file(ref refs.Ref) string {
	name := d.dir(ref.Study, ref.Kind, ref.ID)
	if one(ref.Kind, "comparison", "paper_file") {
		return name + ".json"
	}
	return path.Join(name, "v"+strconv.Itoa(ref.Version)+".json")
}

var (
	stored  = []string{"source", "passage", "claim", "construct", "measure", "model", "paper", "document", "annotation", "paper_claim", "mention", "comparison", "figure_card", "paper_file"}
	plainID = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,199}(?:/[a-z0-9][a-z0-9._-]{0,199}(?:@[a-z0-9][a-z0-9._-]{0,199})?)?$`)
)

// Resolve finds a stored version, or a sentence of a stored document.
func (d disk) Resolve(ref refs.Ref) (refs.Object, error) {
	if ref.Kind == "sentence" {
		return d.sentence(ref)
	}
	if !slices.Contains(stored, ref.Kind) {
		return refs.Object{}, refs.ErrKind
	}
	if !plainID.MatchString(ref.ID) || !fs.ID(ref.Study.ID) || ref.Version < 0 {
		return refs.Object{}, refs.ErrNotFound
	}
	if one(ref.Kind, "comparison", "paper_file") != (ref.Version == 0) {
		return refs.Object{}, refs.ErrNotFound
	}
	b, err := d.read(ref)
	if err == nil && fs.Hash(b) != ref.SHA256 {
		err = refs.ErrDigest
	}
	return refs.Object{Ref: ref, Content: b}, err
}

func (d disk) sentence(ref refs.Ref) (refs.Object, error) {
	owner, id, ok := strings.Cut(ref.ID, "#")
	if !ok || !plainID.MatchString(owner) || !strings.Contains(owner, "/") || !fs.ID(ref.Study.ID) || ref.Version < 1 {
		return refs.Object{}, refs.ErrNotFound
	}
	b, err := d.read(refs.Ref{Study: ref.Study, Kind: "document", ID: owner, Version: ref.Version})
	if err != nil {
		return refs.Object{}, err
	}
	doc, err := refs.Read[Document](refs.Object{Content: b})
	if err != nil {
		return refs.Object{}, err
	}
	for _, x := range doc.spots() {
		if s := doc.at(x); s.ID == id {
			if s.SHA256 != ref.SHA256 {
				return refs.Object{}, refs.ErrDigest
			}
			text, err := json.Marshal(x.text)
			return refs.Object{Ref: ref, Content: text}, err
		}
	}
	return refs.Object{}, refs.ErrNotFound
}

func load[T any](r refs.Resolver, kind string, ref refs.Ref) (T, error) {
	var none T
	if ref.Kind != kind {
		return none, refs.ErrKind
	}
	o, err := r.Resolve(ref)
	if err != nil {
		return none, err
	}
	return refs.Read[T](o)
}

func (s *Store) disk() disk { return disk{s.Journal} }

// Resolve serves the kind "sentence", which is a part of a document and has no
// file of its own. It gives the words, so they have to be open.
func (s *Store) Resolve(ref refs.Ref) (refs.Object, error) {
	if ref.Kind != "sentence" {
		return refs.Object{}, refs.ErrKind
	}
	document, err := s.documentOf(ref)
	if err == nil {
		err = s.permitted(document)
	}
	if err != nil {
		return refs.Object{}, err
	}
	return s.disk().Resolve(ref)
}

// write takes the lock of the papers. Its callers have checked who writes. What
// it hands out was made before, perhaps when more could be shown.
func (s *Store) write(study refs.Study, by refs.Actor, h library.Head, op string, body any, plan func(*refs.Tx) error) (refs.Result, error) {
	r, err := s.Journal.Write(asks(study, by, h, op, body), plan)
	return s.shows(r, err)
}

func asks(study refs.Study, by refs.Actor, h library.Head, op string, body any) refs.Request {
	return refs.Request{Study: study, ID: h.RequestID, Op: op, Body: body, By: by, Locks: []refs.Lock{refs.Papers}, Empty: one(op, "scan", "comparison")}
}

// again gives what a request got when it was sent before, as far as that may be
// shown now. It comes before every check that can turn out another way today.
func (s *Store) again(study refs.Study, by refs.Actor, h library.Head, op string, body any) (refs.Result, bool, error) {
	r, known, err := s.Journal.Answered(asks(study, by, h, op, body))
	r, err = s.shows(r, err)
	return r, known, err
}

func (s *Store) shows(r refs.Result, err error) (refs.Result, error) {
	for i, o := range r.Outputs {
		r.Outputs[i] = s.show(o)
	}
	if stale := (*refs.Stale)(nil); errors.As(err, &stale) {
		err = &refs.Stale{Latest: s.show(stale.Latest)}
	}
	return r, err
}

// show keeps an object back that may not be shown now itself, or that names a source
// which may not. Its digest would tell a guess about the content from a wrong one.
func (s *Store) show(o refs.Object) refs.Object {
	list, err := s.cites(o)
	state := open
	if err == nil {
		state, err = s.hides(append(list, o.Ref)...)
	}
	if err != nil {
		state = Revoked
	}
	if state == open {
		return o
	}
	var x struct {
		Schema     string `json:"schema"`
		Restricted string `json:"restricted"`
	}
	_ = json.Unmarshal(o.Content, &x)
	x.Restricted = hidden(state)
	if o.Ref.SHA256 = ""; o.Ref.Kind == "comparison" {
		o.Ref.ID = "" // which is the digest once more
	}
	o.Content, _ = json.Marshal(x)
	return o
}

// documentOf names the version of the document that a sentence stands in.
func (s *Store) documentOf(sentence refs.Ref) (refs.Ref, error) {
	document, _, ok := cutSentence(sentence)
	if !ok || !plainID.MatchString(document.ID) || !strings.Contains(document.ID, "/") || !fs.ID(document.Study.ID) || document.Version < 1 {
		return document, refs.ErrNotFound
	}
	b, err := s.disk().read(document)
	document.SHA256 = fs.Hash(b)
	return document, err
}

// cites lists the sources that are written in an object of a paper, and the
// versions whose words it repeats.
func (s *Store) cites(o refs.Object) ([]refs.Ref, error) {
	out := []refs.Ref{}
	switch o.Ref.Kind {
	case "paper":
		x, err := refs.Read[Paper](o)
		for _, c := range x.Studies {
			for _, h := range c.Hypotheses {
				out = append(out, h.Ref)
			}
		}
		for _, d := range x.Documents {
			if d.Ref != nil {
				out = append(out, *d.Ref)
			}
		}
		if x.Parent != nil {
			out = append(out, *x.Parent)
		}
		return out, err
	case "paper_claim":
		x, err := refs.Read[Claim](o)
		same, e := s.repeated(o)
		return append(x.refs(), same...), errors.Join(err, e)
	case "annotation":
		x, err := refs.Read[Notes](o)
		for _, b := range x.Numbers {
			out = append(append(out, b.Value.refs()...), b.Anchor.Document)
		}
		for _, m := range x.Margins {
			out = append(append(out, m.refs()...), m.Anchor.Document)
		}
		for _, h := range x.Handwritten {
			out = append(out, h.Document)
		}
		for _, d := range x.Deletions {
			document, e := s.documentOf(d.Sentence)
			out, err = append(out, document), errors.Join(err, e)
		}
		return out, err
	case "mention":
		x, err := refs.Read[Mention](o)
		if err != nil {
			return nil, err
		}
		document, err := s.documentOf(x.Sentence)
		same, e := s.repeated(o)
		return append(append(x.refs(), document), same...), errors.Join(err, e)
	case "comparison":
		x, err := refs.Read[Comparison](o)
		return x.Request.runs(), err
	case "figure_card":
		x, err := refs.Read[Card](o)
		for _, p := range cardParts {
			if r := x.Supplied[p].Run; r != nil {
				out = append(out, *r)
			}
		}
		same, e := s.repeated(o)
		return append(out, same...), errors.Join(err, e)
	}
	return out, nil
}

// repeated lists the versions right before one that say the same, but for what was
// decided on it since. Who may not see those may not see this one.
func (s *Store) repeated(o refs.Object) ([]refs.Ref, error) {
	says := func(o refs.Object) (string, error) {
		var out any
		var err error
		switch o.Ref.Kind {
		case "paper_claim":
			var x Claim
			x, err = refs.Read[Claim](o)
			out = []any{x.Anchor, x.Assertions, x.Result}
		case "mention":
			var x Mention
			x, err = refs.Read[Mention](o)
			out = []any{x.Sentence, x.Span, x.TextSHA256, x.Candidates, x.Words}
		case "figure_card":
			var x Card
			x, err = refs.Read[Card](o)
			out = []any{x.Title, x.File, x.Media, x.Visible, x.Claimed, x.Numbers}
		}
		sha, e := refs.Digest(out)
		return sha, errors.Join(err, e)
	}
	now, err := says(o)
	out := []refs.Ref{}
	for err == nil && o.Ref.Version > 1 {
		o.Ref.Version--
		if o.Content, err = s.disk().read(o.Ref); err != nil {
			break
		}
		var was string
		if was, err = says(o); err != nil || was != now {
			break
		}
		o.Ref.SHA256 = fs.Hash(o.Content)
		out = append(out, o.Ref)
	}
	return out, err
}

// itself says why nothing may be told that a stored object says, whatever may be
// shown of its sources.
func (s *Store) itself(ref refs.Ref) (string, error) {
	s = s.remembering()
	if state, ok := s.memory.words[ref]; ok {
		return state, nil
	}
	o, err := s.disk().Resolve(ref)
	if err != nil {
		return open, err
	}
	list, err := s.repeated(o)
	if err != nil {
		return open, err
	}
	out := open
	for _, r := range append(list, ref) {
		state, err := s.shown(Derived, r)
		if err != nil {
			return open, err
		}
		out = worse(out, state)
	}
	s.memory.words[ref] = out
	return out, nil
}

// based refuses to make the next version from one that may not be shown.
func (s *Store) based(on refs.Ref) error {
	if on.ID == "" {
		return nil
	}
	state, err := s.itself(on)
	if err == nil && state != open {
		err = refuse(state)
	}
	return err
}

var errMoved = errors.New("the paper changed meanwhile")

// settle works a change out on a desk and writes it if the paper is still the
// same under the lock. A refusal waits for the lock too, so that a request that
// was sent again gets its first answer, whatever happened since.
func (s *Store) settle(study refs.Study, by refs.Actor, h library.Head, op, paper string, body any, work func(*desk) (func(*refs.Tx) error, error)) (refs.Result, error) {
	for {
		var plan func(*refs.Tx) error
		d, no := s.desk(study, paper)
		if no == nil {
			plan, no = work(d)
		}
		out, err := s.write(study, by, h, op, body, func(tx *refs.Tx) error {
			now := s.empty(study, paper)
			if err := now.read(&tx.View); err != nil {
				return err
			}
			if !slices.Equal(now.seen, d.seen) {
				return errMoved
			}
			if no != nil {
				return no
			}
			return plan(tx)
		})
		if err != errMoved {
			return out, err
		}
	}
}

// first is the object that a write is about, or an empty one.
func first(r refs.Result) refs.Object {
	if len(r.Outputs) == 0 {
		return refs.Object{}
	}
	return r.Outputs[0]
}

// change writes the next version of something in a paper.
func (s *Store) change(study refs.Study, by refs.Actor, h library.Head, kind, paper, id string, body any, content func(*desk) (any, error)) (refs.Object, error) {
	r, err := s.settle(study, by, h, kind, paper, body, func(d *desk) (func(*refs.Tx) error, error) {
		x, no := content(d)
		return func(tx *refs.Tx) error {
			if err := follows(tx, kind, paper+"/"+id, h.BaseVersion); err != nil {
				return err
			}
			if no != nil {
				return no
			}
			_, err := tx.Put(kind, paper+"/"+id, h.BaseVersion, x)
			return err
		}, nil
	})
	return first(r), err
}

// put writes one version. The content is made under the lock of the papers.
func (s *Store) put(study refs.Study, by refs.Actor, h library.Head, kind, id string, body any, content func(*refs.Tx) (any, error)) (refs.Object, error) {
	r, err := s.write(study, by, h, kind, body, func(tx *refs.Tx) error {
		if err := follows(tx, kind, id, h.BaseVersion); err != nil {
			return err
		}
		x, err := content(tx)
		if err == nil {
			_, err = tx.Put(kind, id, h.BaseVersion, x)
		}
		return err
	})
	return first(r), err
}

// follows refuses a write that did not see the last version, before anything is
// compared with that version.
func follows(tx *refs.Tx, kind, id string, base int) error {
	last, err := tx.Latest(kind, id)
	if errors.Is(err, refs.ErrNotFound) && base == 0 {
		return nil
	}
	if err == nil && last.Ref.Version != base {
		return &refs.Stale{Latest: last}
	}
	return err
}

// name makes the id of a new object from the request, so that a repeated one gets
// the same.
func name(h library.Head, letter string) string {
	if h.ID != "" || h.BaseVersion != 0 {
		return h.ID
	}
	return letter + "-" + fs.Hash([]byte(h.RequestID))[:16]
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

func one[T comparable](x T, of ...T) bool { return slices.Contains(of, x) }

// What may be shown of something that was read from sources.
const (
	open      = ""
	Protected = "protected" // part of a plan that is still blinded
	Revoked   = "revoked"
)

const (
	protectedText = "有一项受保护的依据"
	revokedText   = "依据已受限"
)

func hidden(state string) string {
	return map[string]string{Protected: protectedText, Revoked: revokedText}[state]
}

// worse is what two answers about sources come to together. That something is
// still blinded goes first, because nothing else may be said about it.
func worse(a, b string) string {
	for _, state := range []string{Protected, Revoked} {
		if a == state || b == state {
			return state
		}
	}
	return open
}

// shown asks about one source, and not about what stands behind it.
func (s *Store) shown(use string, ref refs.Ref) (string, error) {
	if s.Access == nil || s.Visibility == nil {
		return open, ErrNotWired
	}
	visible, no := s.Visibility.Visible(ref)
	if no == nil && !visible {
		return Protected, nil
	}
	if err := s.Access.Check(ref, use); errors.Is(err, ErrRevoked) {
		return Revoked, nil
	} else if err != nil {
		return open, err
	}
	return open, no
}

// gate asks for every source, down to the ones that no other stands behind, and
// its answer does not depend on their order. It comes before a place in a source
// is looked up, so that the answer for a hidden one never depends on what is in it.
func (s *Store) gate(use string, list ...refs.Ref) (string, error) {
	s = s.remembering()
	type ask struct {
		ref refs.Ref
		use string
	}
	todo, out, failed := []ask{}, open, error(nil)
	add := func(use string, list []refs.Ref) {
		for _, r := range list {
			if !slices.Contains(todo, ask{r, use}) {
				todo = append(todo, ask{r, use})
			}
		}
	}
	add(use, list)
	for i := 0; i < len(todo); i++ {
		x := todo[i]
		state, err := s.shown(x.use, x.ref)
		if state == Protected {
			return Protected, nil
		}
		out = worse(out, state)
		if err == nil {
			var more []refs.Ref
			more, err = s.behind(x.ref)
			for _, r := range more {
				use := x.use
				// The words of every version are shown, and nothing of the evidence for them.
				if one(x.ref.Kind, "document", "sentence") && r.Kind != "document" {
					use = Derived
				}
				add(use, []refs.Ref{r})
			}
		}
		if err == nil && x.ref.Kind == "document" {
			if state, err = s.words(x.ref); state == Protected {
				return Protected, nil
			}
			out = worse(out, state)
		}
		if failed == nil {
			failed = err
		}
	}
	if out != open {
		return out, nil
	}
	return open, failed
}

// words asks about every sentence of a version. A document with a sentence that may
// not be shown is not shown either, because its parts tell about each other.
func (s *Store) words(document refs.Ref) (string, error) {
	if state, ok := s.memory.words[document]; ok {
		return state, nil
	}
	paper, _, _ := strings.Cut(document.ID, "/")
	d, err := s.paper(document.Study, paper)
	if err != nil {
		return open, err
	}
	t, err := d.text(document)
	if err != nil {
		return open, err
	}
	out := open
	for _, x := range t.spots() {
		state, err := s.shown(Fragment, t.ofSentence(t.Document.at(x).ID))
		if err != nil {
			return open, err
		}
		out = worse(out, state)
	}
	s.memory.words[document] = out
	return out, nil
}

// hides says why nothing that was made from some sources may be shown now, or is
// empty. Every answer asks it. The words of a document, a sentence and a hypothesis
// are shown as they are, which is another use of them.
func (s *Store) hides(list ...refs.Ref) (string, error) {
	state, err := s.gate(Derived, list...)
	if err != nil || state == Protected {
		return state, err
	}
	words := slices.DeleteFunc(slices.Clone(list), func(r refs.Ref) bool { return !one(r.Kind, "document", "sentence", "hypothesis") })
	more, err := s.gate(Fragment, words...)
	return worse(state, more), err
}

// behind lists what an object was made from.
func (s *Store) behind(ref refs.Ref) ([]refs.Ref, error) {
	switch ref.Kind {
	case "comparison", "paper_claim", "mention", "figure_card":
		o, err := s.disk().Resolve(ref)
		if err != nil {
			return nil, err
		}
		return s.cites(o)
	case "claim":
		x, err := load[library.Claim](s.disk(), "claim", ref)
		out := []refs.Ref{}
		for _, p := range x.Passages {
			out = append(out, p.Ref)
		}
		return out, err
	case "passage":
		x, err := load[library.Passage](s.disk(), "passage", ref)
		return []refs.Ref{x.Source}, err
	case "document":
		paper, _, _ := strings.Cut(ref.ID, "/")
		d, err := s.remembering().paper(ref.Study, paper)
		if err != nil {
			return nil, err
		}
		t, err := d.text(ref)
		if err != nil {
			return nil, err
		}
		// Its sentences are named and judged by the versions before it, and may still
		// stand in the newest one.
		out := []refs.Ref{d.paper.Ref}
		if head := d.head(ref); head.ID != "" {
			out = append(out, head)
		}
		for _, x := range []*Alignment{t.Alignment, t.Baseline} {
			if x != nil {
				out = append(out, x.Against)
			}
		}
		if t.Ancestor != nil {
			out = append(out, *t.Ancestor)
		}
		return out, nil
	case "sentence":
		paper, _, _ := strings.Cut(ref.ID, "/")
		d, err := s.remembering().paper(ref.Study, paper)
		if err != nil {
			return nil, err
		}
		out, err := d.under(ref)
		if err != nil {
			return nil, err
		}
		document, err := s.documentOf(ref)
		return append(out, document), err
	}
	return nil, nil
}

// paper opens the desk of a paper that is cited, one time for each answer.
func (s *Store) paper(study refs.Study, id string) (*desk, error) {
	key := study.Dir() + "/" + id
	if d := s.memory.papers[key]; d != nil {
		return d, nil
	}
	d, err := s.published(study, id)
	if err == nil {
		s.memory.papers[key] = d
	}
	return d, err
}

// cited checks a reference that a request wants to store. Studies that are made
// up and real ones never meet in a paper.
func (s *Store) cited(home refs.Study, field string, list ...refs.Ref) error {
	for _, ref := range list {
		if ref.Study.Synthetic != home.Synthetic {
			return refuse("synthetic_mixed")
		}
		if ref.Kind == "run" || ref.Kind == "measurement" || ref.Kind == "hypothesis" {
			continue // looked up behind the gate
		}
		if _, err := s.disk().Resolve(ref); err != nil {
			return fmt.Errorf("%s：%w", field, err)
		}
	}
	return nil
}

// permitted refuses sources that may not be used now, all in the same words.
func (s *Store) permitted(list ...refs.Ref) error {
	state, err := s.hides(list...)
	if err == nil && state != open {
		err = refuse(state)
	}
	return err
}
