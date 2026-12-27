package library

import (
	"bytes"
	"cmp"
	"encoding/json"
	"maps"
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

func (p Position) whole() bool {
	return !blank(p.Source) && p.File.known() && p.Page >= 0 && p.Paragraph >= 0 && !slices.ContainsFunc(p.Cell[:], func(n int) bool { return n < 0 })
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

// StatusRequest says what became of a source. Target is the version that the
// researcher looked at. What is said of the whole source, or by a comparison, is
// about the versions up to it, so it has to be the latest one.
type StatusRequest struct {
	RequestID string    `json:"request_id"`
	ID        string    `json:"id"`
	Target    *refs.Ref `json:"target,omitempty"`
	Status    string    `json:"status"`
	Reason    string    `json:"reason"`
	Affected  Affected  `json:"affected"`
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

// decodeLines reads every line of a log. One that lacks something could be the one
// that takes a source or a claim out of use, so nothing passes over it.
func decodeLines[T record](log []json.RawMessage) ([]T, error) {
	out := make([]T, len(log))
	for i, line := range log {
		var err error
		if out[i], err = read[T](line); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Corrections reads the log of a source as it was written.
func (r *Reader) Corrections(id string) ([]json.RawMessage, error) {
	log, _, err := r.corrected(id)
	return log, err
}

// corrected refuses a line that is about another source, or about a file or a version
// that the source did not have: what it was meant for would pass for sound.
func (r *Reader) corrected(id string) ([]json.RawMessage, []StatusLine, error) {
	log, err := r.Lines("status", id)
	if err != nil || len(log) == 0 {
		return log, nil, err
	}
	list, err := decodeLines[StatusLine](log)
	if err != nil {
		return log, nil, err
	}
	files, err := r.filesOf(id)
	if err != nil {
		return log, nil, err
	}
	for _, l := range list {
		if l.Through > len(files) || !all(l.Affected, func(p Position) bool { return p.Source == id && slices.Contains(files[:l.Through], p.File) }) {
			return log, nil, refs.ErrDamaged
		}
	}
	return log, list, nil
}

// filesOf names the file of every version of a source, the first one first.
func (r *Reader) filesOf(id string) ([]File, error) {
	if out, ok := r.files[id]; ok {
		return out, nil
	}
	list, err := r.versions("source", id)
	if err != nil {
		return nil, err
	}
	out := []File{}
	for _, o := range list {
		s, err := r.Source(o.Ref)
		if err != nil {
			return nil, err
		}
		out = append(out, s.File)
	}
	r.files[id] = out
	return out, nil
}

func (l StatusLine) whole() bool {
	i := l.Impact
	return one(l.Status, Active, Amended, Retracted) && l.Through >= 1 && !blank(l.Reason) && l.By.IsResearcher() && !l.At.IsZero() &&
		len(l.Affected) > 0 && all(l.Affected, Position.whole) &&
		all(i.Passages, func(p refs.Ref) bool { return full(p, "passage") }) && i.Direct != nil && i.Indirect != nil && i.Manuscripts != nil &&
		all(i.Claims, func(c ClaimState) bool {
			return full(c.Claim, "claim") && one(c.State, NeedsReview, PartlyAffected, Unchanged)
		})
}

func (r *Reader) corrections(id string) ([]StatusLine, error) {
	_, list, err := r.corrected(id)
	return list, err
}

// worse is the state of a place after a correction or a withdrawal. Only a
// restoration of the place lifts a withdrawal, so a correction leaves it.
func worse(old, new string) string {
	if old == Retracted {
		return old
	}
	return new
}

// Condition is how one version of a source stands: the worst of its places that
// nobody restored yet. Places lists these and, as active, the ones that somebody
// did restore. Restored says that there are any, so if the state is not active the
// source is restored in part only.
type Condition struct {
	State    string   `json:"state"`
	Restored bool     `json:"restored"`
	Places   []Placed `json:"places"`
}

// Placed is a place and how it stands. Versions are those of the source that have the
// file of the place: two files can have the same page and paragraph.
type Placed struct {
	Position
	State    string `json:"state"`
	Versions []int  `json:"versions"`
}

func (r *Reader) standing(ref refs.Ref) (string, error) {
	c, err := r.Condition(ref)
	return c.State, err
}

// Condition goes by every line about the source. One is about each version up to
// Through. A later version takes from it the places of its own file only.
func (r *Reader) Condition(ref refs.Ref) (Condition, error) {
	out := Condition{State: Active, Places: []Placed{}}
	s, err := r.Source(ref)
	if err != nil {
		return out, err
	}
	list, err := r.corrections(ref.ID)
	places, restored := map[Position]string{}, map[Position]bool{}
	for _, l := range list {
		for _, p := range l.Affected {
			switch {
			case l.Status != Active && (ref.Version <= l.Through || p.File == s.File):
				places[p] = worse(places[p], l.Status)
				maps.DeleteFunc(restored, func(q Position, _ bool) bool { return p.covers(q) })
			case l.Status == Active:
				for q := range places {
					if p.covers(q) {
						delete(places, q)
						restored[q] = true
					} else if q.covers(p) {
						restored[p] = true // the rest of the file is not
					}
				}
			}
		}
	}
	if err != nil || len(places)+len(restored) == 0 {
		return out, err
	}
	versions := map[File][]int{}
	files, err := r.filesOf(ref.ID)
	if err != nil {
		return out, err
	}
	for i, f := range files {
		versions[f] = append(versions[f], i+1)
	}
	for p, x := range places {
		out.State = worse(out.State, x)
		out.Places = append(out.Places, Placed{p, x, versions[p.File]})
	}
	for p := range restored {
		out.Places = append(out.Places, Placed{p, Active, versions[p.File]})
	}
	out.Restored = len(restored) > 0
	slices.SortFunc(out.Places, func(a, b Placed) int {
		return cmp.Or(cmp.Compare(a.Page, b.Page), cmp.Compare(a.Paragraph, b.Paragraph), slices.Compare(a.Cell[:], b.Cell[:]), cmp.Compare(a.File.SHA256, b.File.SHA256))
	})
	return out, err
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

// about checks the version that a request is about.
func (r *Reader) about(q StatusRequest) error {
	if q.Target == nil {
		if len(q.Affected.Passages) == 0 {
			return invalid("target")
		}
		return nil // the passages name their versions
	}
	if q.Target.Kind != "source" || q.Target.ID != q.ID {
		return invalid("target")
	}
	if _, err := r.Source(*q.Target); err != nil {
		return err
	}
	last, err := r.Latest("source", q.ID)
	if err == nil && last.Ref != *q.Target {
		err = &refs.Stale{Latest: last}
	}
	return err
}

func (r *Reader) mark(tx *refs.Tx, q StatusRequest) error {
	if err := r.about(q); err != nil {
		return err
	}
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
		s, err := r.Source(o.Ref)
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
