package library

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// States of a source.
const (
	Active    = "active"
	Amended   = "corrected"
	Retracted = "retracted"
)

// Position is a place in the original of a source. It outlives the passages, so
// one that is quoted after a correction is affected too. Two sources can have
// the same file, and what is said about one of them is not about the other.
// Page zero is the whole file.
type Position struct {
	Source    string `json:"source"`
	File      File   `json:"file"`
	Page      int    `json:"page"`
	Paragraph int    `json:"paragraph"`
	Cell      [3]int `json:"cell"` // table, row and column where a cell of an HTML table begins
}

func (p Position) covers(q Position) bool {
	return p == q || p.Page == 0 && p.Source == q.Source && p.File == q.File
}

// Affected says which part of a source a change of its status is about.
type Affected struct {
	Passages []refs.Ref `json:"passages,omitempty"`
	ByDiff   *refs.Ref  `json:"by_diff,omitempty"`
	All      bool       `json:"-"`
}

func (a Affected) MarshalJSON() ([]byte, error) {
	if a.All {
		return []byte(`"all"`), nil
	}
	type plain Affected
	return json.Marshal(plain(a))
}
func (a *Affected) UnmarshalJSON(b []byte) error {
	if a.All = bytes.Equal(b, []byte(`"all"`)); a.All {
		return nil
	}
	type plain Affected
	return fs.Decode(b, (*plain)(a))
}

type StatusRequest struct {
	RequestID string   `json:"request_id"`
	ID        string   `json:"id"`
	Status    string   `json:"status"`
	Reason    string   `json:"reason"`
	Affected  Affected `json:"affected"`
}

// ClaimState is what a correction did to a claim. A claim whose supporting
// passages it left alone, but not the others, only gets a hint.
type ClaimState struct {
	Claim refs.Ref `json:"claim"`
	State string   `json:"state"`
	Hint  bool     `json:"hint"`
}

const (
	NeedsReview    = "needs_review"
	PartlyAffected = "partly_affected"
	Unchanged      = "unchanged"
)

// Impact lists what rests on the affected passages. Direct uses quote one of
// them. The others follow through a claim or through another object.
type Impact struct {
	Passages    []refs.Ref   `json:"passages"`
	Claims      []ClaimState `json:"claims"`
	Direct      []Use        `json:"direct"`
	Indirect    []Use        `json:"indirect"`
	Manuscripts []refs.Ref   `json:"manuscripts"` // empty until there are drafts of papers
}

// StatusLine is one change of the status of a source. Through is the last
// version of the source that it is about.
type StatusLine struct {
	Seq      int        `json:"seq"`
	Status   string     `json:"status"`
	Reason   string     `json:"reason"`
	Through  int        `json:"through"`
	Affected []Position `json:"affected"`
	Impact   Impact     `json:"impact"`
	By       refs.Actor `json:"by"`
	At       time.Time  `json:"at"`
}

func decodeLines[T any](r *Reader, kind, id string) ([]T, error) {
	raw, err := r.Lines(kind, id)
	if err != nil {
		return nil, err
	}
	out := make([]T, len(raw))
	for i, line := range raw {
		if err = fs.Decode(line, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Corrections reads the log of a source as it was written.
func (r *Reader) Corrections(id string) ([]json.RawMessage, error) {
	log, err := r.Lines("status", id)
	if err == nil {
		_, err = corrected(log)
	}
	return log, err
}

// corrected reads every line of such a log. One that lacks something, or says
// nothing of what it is about, may be a withdrawal, so nothing passes over it.
func corrected(log []json.RawMessage) ([]StatusLine, error) {
	out := make([]StatusLine, len(log))
	for i, line := range log {
		x := &out[i]
		if !has(line, reflect.TypeFor[StatusLine]()) || fs.Decode(line, x) != nil ||
			!one(x.Status, Active, Amended, Retracted) || x.Through < 1 || len(x.Affected) == 0 {
			return nil, refs.ErrDamaged
		}
	}
	return out, nil
}

func (r *Reader) corrections(id string) ([]StatusLine, error) {
	log, err := r.Lines("status", id)
	if err != nil {
		return nil, err
	}
	return corrected(log)
}

// worse is the state of a place after a correction or a withdrawal. Only a
// restoration of the place lifts a withdrawal, so a correction leaves it.
func worse(old, new string) string {
	if old == Retracted {
		return old
	}
	return new
}

// standing is the state of one version of a source: the worst of its places that
// nobody restored yet. A line is about every version up to Through. A later one
// takes from it the places of its own file only.
func (r *Reader) standing(ref refs.Ref) (string, error) {
	s, err := r.Source(ref)
	if err != nil {
		return "", err
	}
	list, err := r.corrections(ref.ID)
	places := map[Position]string{}
	for _, l := range list {
		for _, p := range l.Affected {
			switch {
			case l.Status != Active && (ref.Version <= l.Through || p.File == s.File):
				places[p] = worse(places[p], l.Status)
			case l.Status == Active && p.Page > 0:
				delete(places, p)
			case l.Status == Active:
				maps.DeleteFunc(places, func(q Position, _ string) bool { return p.covers(q) })
			}
		}
	}
	state := Active
	for _, x := range places {
		state = worse(state, x)
	}
	return state, err
}

// affected reports whether the place that a passage quotes was corrected or
// withdrawn, and not restored since.
func (r *Reader) affected(p Passage) (bool, error) {
	list, err := r.corrections(p.Source.ID)
	hit := false
	for _, l := range list {
		if slices.ContainsFunc(l.Affected, func(q Position) bool { return q.covers(*p.Place) }) {
			hit = l.Status != Active
		}
	}
	return hit, err
}

// SetStatus records a correction, a withdrawal or a restoration, and finds what
// it touches. Quotes and earlier judgments stay as they are.
func (s *Store) SetStatus(study refs.Study, by refs.Actor, q StatusRequest) (StatusLine, error) {
	var line StatusLine
	if !one(q.Status, Active, Amended, Retracted) {
		return line, invalid("status")
	}
	if blank(q.Reason) {
		return line, invalid("reason")
	}
	// Models are read too, because they rest on claims and passages.
	r, err := s.write(study, by, q.RequestID, "status", q, func(r *Reader, tx *refs.Tx) error { return r.mark(tx, q) }, refs.Models)
	if err != nil {
		return line, err
	}
	return refs.Read[StatusLine](r.Outputs[0])
}

func (r *Reader) mark(tx *refs.Tx, q StatusRequest) error {
	through, places, err := r.places(q.ID, q.Affected)
	if err != nil {
		return err
	}
	impact, reviews, err := r.impact(places, q.Status == Active)
	if err != nil {
		return err
	}
	if _, err = tx.Append("status", q.ID, func(seq int) any {
		return StatusLine{Seq: seq, Status: q.Status, Reason: q.Reason, Through: through, Affected: places, Impact: impact, By: tx.By(), At: tx.At()}
	}); err != nil || len(reviews) == 0 {
		return err
	}
	source, err := r.Version("source", q.ID, through)
	if err != nil {
		return err
	}
	for _, review := range reviews {
		review.Correction = &source.Ref
		if _, err = tx.Append("review", refs.Sole, func(seq int) any {
			review.Seq = seq
			return review
		}); err != nil {
			return err
		}
	}
	return nil
}

// places turns what a request names into positions of the originals, and finds
// the last version of the source that the request is about.
func (r *Reader) places(id string, a Affected) (int, []Position, error) {
	versions, err := r.versions("source", id)
	if err != nil {
		return 0, nil, err
	}
	if len(versions) == 0 {
		return 0, nil, refs.ErrNotFound
	}
	through, out := len(versions), []Position{}
	switch {
	case !a.All && a.ByDiff == nil && len(a.Passages) > 0:
		through = 0
		for _, ref := range a.Passages {
			p, err := r.Passage(ref)
			if err != nil {
				return 0, nil, err
			}
			if p.Source.ID != id || p.Place == nil {
				return 0, nil, invalid("affected.passages")
			}
			through, out = max(through, p.Source.Version), append(out, *p.Place)
		}
		return through, out, nil
	case a.All && a.ByDiff == nil && len(a.Passages) == 0:
	case !a.All && a.ByDiff != nil && len(a.Passages) == 0:
		if _, err = r.Source(*a.ByDiff); err != nil {
			return 0, nil, err
		}
		if a.ByDiff.ID == id {
			through = a.ByDiff.Version - 1
		}
	default:
		return 0, nil, invalid("affected")
	}
	for _, o := range versions[:through] {
		s, err := refs.Read[Source](o)
		if err != nil {
			return 0, nil, err
		}
		if a.All {
			out = append(out, Position{Source: id, File: s.File})
			continue
		}
		changes, err := r.Changes(o.Ref, *a.ByDiff)
		if err != nil {
			return 0, nil, err
		}
		out = append(out, changes.positions(Position{Source: id, File: s.File})...)
	}
	if len(out) == 0 {
		return 0, nil, refuse("no_difference")
	}
	return through, out, nil
}
