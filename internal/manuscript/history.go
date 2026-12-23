package manuscript

import (
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Meaning is what a hypothesis states, apart from its wording.
type Meaning struct {
	Relation   string `json:"relation"`
	Direction  string `json:"direction"`
	Scope      string `json:"scope"`
	Moderation string `json:"moderation"`
}

// digest compares meanings as a whole. One new combination of old parts is new.
func (m Meaning) digest() (string, error) {
	return refs.Digest([]string{norm(m.Relation), norm(m.Direction), norm(m.Scope), norm(m.Moderation)})
}

// Version is a version of a hypothesis. At is nil when the time is in doubt.
type Version struct {
	Ref     refs.Ref   `json:"ref"`
	Text    string     `json:"text"`
	Meaning Meaning    `json:"meaning"`
	At      *time.Time `json:"at"`
}

// Past is everything that is known about a hypothesis: all its versions in their
// order, when the first result about it could be seen, and the meanings that a
// plan had fixed before that.
type Past struct {
	Versions  []Version  `json:"versions"`
	Available *time.Time `json:"available"` // nil when there is no result yet
	Locked    []Meaning  `json:"locked"`
}

type Hypotheses interface {
	Past(hypothesis refs.Ref) (Past, error)
}

// Moment is one line of the time axis of a hypothesis.
type Moment struct {
	Version
	MeaningSHA256 string   `json:"meaning_sha256"`
	Changed       []string `json:"changed"` // the parts that differ from the version before
	PostHoc       bool     `json:"post_hoc"`
	Restored      bool     `json:"restored_after_result"` // and not given up since
	TimeUnknown   bool     `json:"time_unknown"`
	Role          string   `json:"role"` // the strongest that the paper may claim
}

// timeline judges every version by the first time that its whole meaning was
// stated. The number of a hypothesis says nothing about when that was.
func timeline(p Past) ([]Moment, error) {
	locked := map[string]bool{}
	for _, m := range p.Locked {
		sha, err := m.digest()
		if err != nil {
			return nil, err
		}
		locked[sha] = true
	}
	first, out := map[string]*time.Time{}, []Moment{}
	last, restored := "", false
	for i, v := range p.Versions {
		sha, err := v.Meaning.digest()
		if err != nil {
			return nil, err
		}
		m := Moment{Version: v, MeaningSHA256: sha, Changed: []string{}, TimeUnknown: v.At == nil, Role: Confirmatory}
		if i > 0 {
			m.Changed = p.Versions[i-1].Meaning.differs(v.Meaning)
		}
		stated, known := first[sha]
		if !known {
			stated = v.At
			first[sha] = stated
		}
		after := func(t *time.Time) bool { return t == nil || p.Available != nil && !t.Before(*p.Available) }
		// Other words for a meaning that came back do not make it any older.
		if sha != last {
			restored = known && after(v.At)
		}
		m.Restored = restored
		if m.PostHoc = after(stated); m.PostHoc || m.Restored && !locked[sha] {
			m.Role = Exploratory
		}
		out, last = append(out, m), sha
	}
	return out, nil
}

func (m Meaning) differs(n Meaning) []string {
	out := []string{}
	for _, x := range [][3]string{{"relation", m.Relation, n.Relation}, {"direction", m.Direction, n.Direction}, {"scope", m.Scope, n.Scope}, {"moderation", m.Moderation, n.Moderation}} {
		if norm(x[1]) != norm(x[2]) {
			out = append(out, x[0])
		}
	}
	return out
}

// Timeline shows when a hypothesis took its present meaning.
func (s *Store) Timeline(hypothesis refs.Ref) ([]Moment, error) {
	p, state, err := s.history(hypothesis)
	if err != nil {
		return nil, err
	}
	if state != open {
		return nil, refuse(state)
	}
	return timeline(p)
}

// history reads a hypothesis with all its versions. Each of them has a say in how
// the others are judged, so one that may not be shown hides them all.
func (s *Store) history(hypothesis refs.Ref) (Past, string, error) {
	if s.Hypotheses == nil {
		return Past{}, open, ErrNotWired
	}
	state, err := s.hides(hypothesis)
	if err != nil || state != open {
		return Past{}, state, err
	}
	p, err := s.Hypotheses.Past(hypothesis)
	if err != nil {
		return p, open, err
	}
	all := []refs.Ref{}
	for _, v := range p.Versions {
		all = append(all, v.Ref)
	}
	state, err = s.hides(all...)
	return p, state, err
}

// confirms refuses to call a hypothesis confirmatory that was stated after the
// result, or whose meaning came back after it.
func (s *Store) confirms(role string, hypothesis refs.Ref) error {
	if role != Confirmatory {
		return nil
	}
	role, err := s.role(hypothesis)
	if err == nil && role != Confirmatory {
		err = refuse("post_hoc_hypothesis")
	}
	return err
}

// confirmed asks again about every hypothesis that a paper calls confirmatory. A
// result can turn up that is older than the paper knew.
func (s *Store) confirmed(p Paper) error {
	for _, c := range p.Studies {
		for _, h := range c.Hypotheses {
			if err := s.confirms(h.Role, h.Ref); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) role(hypothesis refs.Ref) (string, error) {
	p, state, err := s.history(hypothesis)
	if err != nil {
		return "", err
	}
	if state != open {
		return "", refuse(state)
	}
	return p.role(hypothesis)
}

// role is the strongest that a paper may call a version.
func (p Past) role(hypothesis refs.Ref) (string, error) {
	all, err := timeline(p)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(all, func(m Moment) bool { return m.Ref == hypothesis })
	if i < 0 {
		return "", refs.ErrNotFound
	}
	return all[i].Role, nil
}
