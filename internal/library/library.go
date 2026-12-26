// Package library keeps the literature of a study: files and what was read
// from them, quoted passages, claims, searches, corrections and reviews, and
// the question or observation that a study starts from. Every quote and every
// number is compared with the original before anything may rest on it.
package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Store reads and writes the library. Only the researcher writes here: what an
// assistant proposes goes to the suggest package.
type Store struct {
	Journal *refs.Journal
	// Impact finds what the models and drafts of a study built on literature.
	Impact ImpactSource
	// HasRuns reports whether a study has runs on the tree.
	HasRuns func(refs.Study) (bool, error)

	limits *limits // of tests, instead of the standard ones
}

// Use says that an object rests on another. Element names the part of User, and
// Of the reference that it holds.
type Use struct {
	User    refs.Ref `json:"user"`
	Element string   `json:"element"`
	Of      refs.Ref `json:"of"`
}

// ImpactSource is implemented by the package that keeps the models. Uses is
// called with both locks of the study held and must take neither. It follows its
// own links to the end: a use of a construct that quotes a passage is listed,
// with that construct as Of.
type ImpactSource interface {
	Uses(study refs.Study, of []refs.Ref) ([]Use, error)
}

// Snapshot reads the current state of what a model rests on. It changes
// whenever something could change what a reference may be used for.
type Snapshot interface {
	States(study refs.Study, list []refs.Ref) (map[refs.Ref]string, error)
}

// Refused explains why something cannot be used or decided, with one code for
// each reason.
type Refused struct {
	Reasons []string `json:"reasons"`
}

func (r *Refused) Error() string { return "条件未满足：" + strings.Join(r.Reasons, "、") }

func refuse(reasons ...string) error { return &Refused{reasons} }

// codes collects reasons, each of them once.
type codes []string

func (c *codes) add(reason string) {
	if reason != "" && !slices.Contains(*c, reason) {
		*c = append(*c, reason)
	}
}

func invalid(field string) error { return fmt.Errorf("%w：%s", refs.ErrInvalid, field) }

// Head names the object that a request writes. An empty id with base version
// zero makes a new object, whose id follows from the request.
type Head struct {
	RequestID   string `json:"request_id"`
	ID          string `json:"id"`
	BaseVersion int    `json:"base_version"`
}

func (h Head) name(kind string) string {
	if h.ID != "" || h.BaseVersion != 0 {
		return h.ID
	}
	return kind + "-" + fs.Hash([]byte(h.RequestID))[:16]
}

// write runs a change that only the researcher may make.
func (s *Store) write(study refs.Study, by refs.Actor, id, op string, body any, plan func(*Reader, *refs.Tx) error, locks ...refs.Lock) (refs.Result, error) {
	if !by.IsResearcher() {
		return refs.Result{}, refs.ErrIdentity
	}
	r := refs.Request{Study: study, ID: id, Op: op, Body: body, By: by, Locks: append(locks, refs.Library)}
	return s.Journal.Write(r, func(tx *refs.Tx) error { return plan(s.At(&tx.View), tx) })
}

// put writes one version of one object. Nothing is put on top of a damaged one.
func (s *Store) put(study refs.Study, by refs.Actor, h Head, kind string, body any, content func(*Reader) (any, error), locks ...refs.Lock) (refs.Object, error) {
	r, err := s.write(study, by, h.RequestID, kind, body, func(at *Reader, tx *refs.Tx) error {
		x, err := content(at)
		if err != nil {
			return err
		}
		return at.put(tx, kind, h.name(kind), h.BaseVersion, x)
	}, locks...)
	if err != nil {
		return refs.Object{}, err
	}
	return r.Outputs[0], nil
}

func (r *Reader) put(tx *refs.Tx, kind, id string, base int, content any) error {
	if _, err := r.Latest(kind, id); err != nil && !isMissing(err) {
		return err
	}
	_, err := tx.Put(kind, id, base, content)
	return err
}

// Read runs fn on the published library of a study.
func (s *Store) Read(study refs.Study, fn func(*Reader) error) error {
	return s.Journal.Read(study, []refs.Lock{refs.Library}, func(v *refs.View) error { return fn(s.At(v)) })
}

// At reads the library inside an operation that already holds its lock.
func (s *Store) At(v *refs.View) *Reader {
	return &Reader{View: v, store: s, known: map[refs.Ref]any{}, texts: map[File]*Text{}, files: map[string][]File{}, stored: map[string]map[string]refs.Ref{}}
}

// Reader is the library while its lock is held.
type Reader struct {
	*refs.View
	store *Store
	// What was read and checked already, by the version, and the texts that passages
	// were compared with. A judgment about a claim asks for the same ones many times.
	known map[refs.Ref]any
	texts map[File]*Text
	files map[string][]File // of each version of a source
	// What the journal says was stored, by the kind, and whether it left anything open.
	stored map[string]map[string]refs.Ref
	unsure bool
}

func load[T record](r *Reader, kind string, ref refs.Ref, checks ...func(T) error) (T, error) {
	var none T
	if ref.Kind != kind {
		return none, refs.ErrKind
	}
	if x, ok := r.known[ref].(T); ok {
		return x, nil
	}
	o, err := r.Resolve(ref)
	if err != nil {
		return none, err
	}
	x, err := read[T](o.Content)
	for _, check := range checks {
		if err == nil {
			err = check(x)
		}
	}
	if err != nil {
		return none, err
	}
	r.known[ref] = x
	return x, nil
}

func (r *Reader) Source(ref refs.Ref) (Source, error) { return load[Source](r, "source", ref) }
func (r *Reader) Claim(ref refs.Ref) (Claim, error)   { return load[Claim](r, "claim", ref) }

// Passage also compares the passage with the original again. Whoever takes it for
// evidence, looks for its numbers or asks what a correction touches goes by what was
// found when it was stored.
func (r *Reader) Passage(ref refs.Ref) (Passage, error) {
	return load(r, "passage", ref, func(p Passage) error {
		again, err := r.Compare(p.Excerpt)
		if errors.Is(err, refs.ErrInvalid) {
			return refs.ErrDamaged
		}
		again.Origin = p.Origin
		if err == nil && !reflect.DeepEqual(again, p) {
			err = refs.ErrDamaged
		}
		return err
	})
}

// latest reads the newest version of every object of a kind.
func (r *Reader) latest(kind string) ([]refs.Object, error) {
	ids, err := r.IDs(kind)
	if err != nil {
		return nil, err
	}
	out := []refs.Object{}
	for _, id := range ids {
		o, err := r.Latest(kind, id)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

// versions reads every version of an object, oldest first.
func (r *Reader) versions(kind, id string) ([]refs.Object, error) {
	last, err := r.Latest(kind, id)
	if isMissing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]refs.Object, last.Ref.Version)
	for i := range out {
		if out[i], err = r.Version(kind, id, i+1); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// every reads all versions of all objects of a kind.
func (r *Reader) every(kind string) ([]refs.Object, error) {
	ids, err := r.IDs(kind)
	if err != nil {
		return nil, err
	}
	out := []refs.Object{}
	for _, id := range ids {
		list, err := r.versions(kind, id)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	return out, nil
}

// RefOrText is a reference, or words where nothing can be referred to yet.
type RefOrText struct {
	Ref  *refs.Ref
	Text string
}

func (x RefOrText) MarshalJSON() ([]byte, error) {
	if x.Ref != nil {
		return json.Marshal(x.Ref)
	}
	return json.Marshal(x.Text)
}
func (x *RefOrText) UnmarshalJSON(b []byte) error {
	if json.Unmarshal(b, &x.Text) == nil {
		return nil
	}
	x.Ref = new(refs.Ref)
	return fs.Decode(b, x.Ref)
}

// names says whether x is words, or a complete reference to one of a kind.
func (x RefOrText) names(kind string) bool {
	if x.Ref == nil {
		return !blank(x.Text)
	}
	return full(*x.Ref, kind)
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

func one[T comparable](x T, of ...T) bool { return slices.Contains(of, x) }

func isMissing(err error) bool { return errors.Is(err, refs.ErrNotFound) }
