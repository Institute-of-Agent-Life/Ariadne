// Package causal keeps the variables of a study and the models drawn with
// them. A change of a model is shown with everything that it touches before it
// is made, and every version leads back to its literature and to its runs.
package causal

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Store reads and writes the dictionary, the models and the drafts of
// experiments. Only the researcher writes here.
type Store struct {
	Journal *refs.Journal
	Library *library.Store
	Runs    Runs
	Coding  CodingSource
	// Activity tells which results were already shown. Without it nobody can
	// say that a rule was written before the results were seen.
	Activity Activity
	// Usage estimates the cost of repeating a run, or gives nil.
	Usage func(run refs.Ref) (*Usage, error)
}

type Usage struct {
	Cost    float64 `json:"cost"`
	Seconds float64 `json:"seconds"`
}

func refuse(reasons ...string) error { return &library.Refused{Reasons: reasons} }

func invalid(field string) error { return fmt.Errorf("%w：%s", refs.ErrInvalid, field) }

func blank(s string) bool { return strings.TrimSpace(s) == "" }

func one[T comparable](x T, of ...T) bool { return slices.Contains(of, x) }

func isMissing(err error) bool { return errors.Is(err, refs.ErrNotFound) }

// list keeps an empty list apart from a missing one in the stored JSON.
func list[T any](x []T) []T {
	if x == nil {
		return []T{}
	}
	return x
}

func named(h library.Head, kind string) string {
	if h.ID != "" || h.BaseVersion != 0 {
		return h.ID
	}
	return kind + "-" + fs.Hash([]byte(h.RequestID))[:16]
}

// Models and literature are judged together, on one snapshot.
var locks = []refs.Lock{refs.Library, refs.Models}

// reader is a study while its locks are held. It keeps the runs open that one
// operation reads.
type reader struct {
	*refs.View
	store *Store
	runs  map[refs.Ref]*Run
}

func (s *Store) at(v *refs.View) *reader { return &reader{v, s, map[refs.Ref]*Run{}} }

func (r *reader) close() {
	for _, x := range r.runs {
		x.Close()
	}
}

// with sees more outputs, and shares the open runs.
func (r *reader) with(out ...refs.Output) (*reader, error) {
	v, err := r.View.With(out...)
	return &reader{v, r.store, r.runs}, err
}

func (r *reader) library() *library.Reader { return r.store.Library.At(r.View) }

func (r *reader) run(ref refs.Ref) (*Run, error) {
	if x := r.runs[ref]; x != nil {
		return x, nil
	}
	if ref.Kind != "run" || r.store.Runs == nil {
		return nil, refs.ErrKind
	}
	if ref.Study != r.Study {
		return nil, refs.ErrStudy
	}
	x, err := r.store.Runs.Open(ref)
	if err == nil {
		r.runs[ref] = x
	}
	return x, err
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

func (s *Store) read(study refs.Study, fn func(*reader) error) error {
	return s.Journal.Read(study, locks, func(v *refs.View) error {
		r := s.at(v)
		defer r.close()
		return fn(r)
	})
}

func request(study refs.Study, by refs.Actor, id, op string, body any) refs.Request {
	return refs.Request{Study: study, ID: id, Op: op, Body: body, By: by, Locks: locks}
}

func (s *Store) write(study refs.Study, by refs.Actor, id, op string, body any, plan func(*reader, *refs.Tx) error) (refs.Result, error) {
	if !by.IsResearcher() {
		return refs.Result{}, refs.ErrIdentity
	}
	return s.Journal.Write(request(study, by, id, op, body), func(tx *refs.Tx) error {
		r := s.at(&tx.View)
		defer r.close()
		return plan(r, tx)
	})
}

func (s *Store) put(study refs.Study, by refs.Actor, h library.Head, kind string, body any, content func(*reader) (any, error)) (refs.Object, error) {
	out, err := s.write(study, by, h.RequestID, kind, body, func(r *reader, tx *refs.Tx) error {
		x, err := content(r)
		if err == nil {
			_, err = tx.Put(kind, named(h, kind), h.BaseVersion, x)
		}
		return err
	})
	if err == nil && len(out.Outputs) == 0 { // the id is that of something else
		err = refs.ErrConflict
	}
	if err != nil {
		return refs.Object{}, err
	}
	return out.Outputs[0], nil
}

// before reads the version that a request starts from, or nothing for a new
// object.
func before[T any](r *reader, h library.Head, kind string) (x T, err error) {
	if h.BaseVersion == 0 {
		return x, nil
	}
	o, err := r.Latest(kind, h.ID)
	if err != nil {
		return x, err
	}
	if o.Ref.Version != h.BaseVersion {
		return x, &refs.Stale{Latest: o}
	}
	return refs.Read[T](o)
}

// Evidence is a claim, or parts of it, that something rests on.
type Evidence struct {
	Claim refs.Ref      `json:"claim"`
	Use   string        `json:"use"`
	Parts library.Parts `json:"parts"`
}

func (e Evidence) same(o Evidence) bool {
	return e.Claim == o.Claim && e.Use == o.Use && slices.Equal(e.Parts.Passages, o.Parts.Passages) && slices.Equal(e.Parts.Statistics, o.Parts.Statistics)
}

// admit refuses new evidence that may not be used. What an earlier version
// rested on stays, and its state is shown instead.
func (r *reader) admit(list, old []Evidence) error {
	for _, e := range list {
		if slices.ContainsFunc(old, e.same) {
			continue
		}
		if e.Claim.Kind != "claim" {
			return invalid("evidence.claim")
		}
		if err := r.admissible(e.Claim, e.Use, e.Parts); err != nil {
			return err
		}
	}
	return nil
}

func (r *reader) admissible(ref refs.Ref, use string, parts library.Parts) error {
	v, err := r.library().Admissible(ref, use, parts)
	if err == nil && !v.OK {
		err = refuse(v.Reasons...)
	}
	return err
}

// quoted checks a passage that a field quotes directly.
func (r *reader) quoted(ref, old *refs.Ref) error {
	if ref == nil || old != nil && *old == *ref {
		return nil
	}
	if ref.Kind != "passage" {
		return invalid("passage")
	}
	return r.admissible(*ref, "", library.Parts{})
}

// Finding is something about an element that the researcher should know.
type Finding struct {
	Element string `json:"element"`
	Code    string `json:"code"`
	Detail  string `json:"detail,omitempty"`
}

func encode(x any) (json.RawMessage, error) {
	b, err := json.Marshal(x)
	if err != nil {
		return nil, refs.ErrInvalid
	}
	return b, nil
}
