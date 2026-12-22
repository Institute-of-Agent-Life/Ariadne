package library

import (
	"bytes"
	"encoding/json"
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
	Cell      [3]int `json:"cell"` // table, row and column of an HTML table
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

// about reports whether the line is about a version of its source: one that it
// was written for, or a later one that still has a file which it names.
func (l StatusLine) about(version int, f File) bool {
	return version <= l.Through || slices.ContainsFunc(l.Affected, func(p Position) bool { return p.File == f })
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

// standing is the state of one version of a source.
func (r *Reader) standing(ref refs.Ref) (string, error) {
	s, err := r.Source(ref)
	if err != nil {
		return "", err
	}
	list, err := decodeLines[StatusLine](r, "status", ref.ID)
	state, open := Active, []Position{}
	for _, l := range list {
		if !l.about(ref.Version, s.File) {
			continue
		}
		if l.Status != Active {
			state, open = l.Status, append(open, l.Affected...)
			continue
		}
		open = slices.DeleteFunc(open, func(p Position) bool {
			return slices.ContainsFunc(l.Affected, func(q Position) bool { return q.covers(p) })
		})
		if len(open) == 0 {
			state = Active
		}
	}
	return state, err
}

func (p Passage) position(s Source) Position {
	at := Position{Source: p.Source.ID, File: s.File, Page: p.Loc.Page}
	if c := p.Loc.Table; c != nil && s.File.Kind == "html" {
		at.Cell = [3]int{c.Table, c.Row, c.Col}
	} else {
		at.Paragraph = p.Loc.Paragraph
	}
	return at
}

// affected reports whether the place that a passage quotes was corrected or
// withdrawn, and not restored since.
func (r *Reader) affected(p Passage) (bool, error) {
	s, err := r.Source(p.Source)
	if err != nil {
		return false, err
	}
	list, err := decodeLines[StatusLine](r, "status", p.Source.ID)
	hit, at := false, p.position(s)
	for _, l := range list {
		if slices.ContainsFunc(l.Affected, func(q Position) bool { return q.covers(at) }) {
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
	r, err := s.write(study, by, q.RequestID, "status", q, func(r *Reader, tx *refs.Tx) error {
		through, places, err := r.places(q.ID, q.Affected)
		if err != nil {
			return err
		}
		impact, reviews, err := r.impact(places, q.Status == Active)
		if err != nil {
			return err
		}
		line = StatusLine{Status: q.Status, Reason: q.Reason, Through: through, Affected: places, Impact: impact, By: by, At: tx.At()}
		if _, err = tx.Append("status", q.ID, func(seq int) any {
			line.Seq = seq
			return line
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
	}, refs.Models)
	if err != nil {
		return line, err
	}
	return line, fs.Decode(r.Outputs[0].Content, &line)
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
			s, err := r.Source(p.Source)
			if err != nil {
				return 0, nil, err
			}
			if p.Source.ID != id {
				return 0, nil, invalid("affected.passages")
			}
			through, out = max(through, p.Source.Version), append(out, p.position(s))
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
