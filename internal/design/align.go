package design

import (
	"encoding/json"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Finding is one result on its way to being compared with another. Supports
// says how far it reaches.
type Finding struct {
	Source      *refs.Ref `json:"source"`
	Population  string    `json:"population"`
	Operation   string    `json:"operation"`
	Measure     string    `json:"measure"`
	Time        string    `json:"time"`
	Estimand    string    `json:"estimand"`
	OutcomeKind string    `json:"outcome_kind"`
	Supports    string    `json:"supports"`
	Direction   string    `json:"direction"`
}

func (f Finding) dimensions() [][2]string {
	return [][2]string{{"population", f.Population}, {"operation", f.Operation}, {"measure", f.Measure},
		{"time", f.Time}, {"estimand", f.Estimand}, {"outcome_kind", f.OutcomeKind}}
}

// AlignmentMap sets observational and experimental findings side by side. More
// than one explanation may stay open, with a plan to settle it.
type AlignmentMap struct {
	Findings     []Finding `json:"findings"`
	Explanations []string  `json:"explanations"`
	NextTest     string    `json:"next_test"`
}

type AlignmentRequest struct {
	Head
	AlignmentMap
}

func (s *Store) SaveAlignment(study refs.Study, by refs.Actor, q AlignmentRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "alignment_map", q, func(r *Reader) (any, error) {
		m := q.AlignmentMap
		if len(m.Findings) < 2 {
			return nil, invalid("findings")
		}
		for _, f := range m.Findings {
			if !one(f.OutcomeKind, "intention", "behaviour") || !one(f.Direction, "+", "-", "0") || blank(f.Supports) {
				return nil, invalid("findings")
			}
			if f.Source != nil {
				if _, err := r.Resolve(*f.Source); err != nil {
					return nil, err
				}
			}
		}
		if m.Explanations == nil {
			m.Explanations = []string{}
		}
		if !distinct(m.Explanations) {
			return nil, invalid("explanations")
		}
		return m, nil
	})
}

// Pair compares two findings. Different directions contradict each other only
// when every dimension is known to be the same.
type Pair struct {
	Findings      [2]int   `json:"findings"`
	Differences   []string `json:"differences"`
	Unknown       []string `json:"unknown"`
	Comparable    bool     `json:"comparable"`
	Contradiction bool     `json:"contradiction"`
	Notice        *Note    `json:"notice"`
}

func (m AlignmentMap) Pairs() []Pair {
	out := []Pair{}
	for i := range m.Findings {
		for j := range i {
			a, b := m.Findings[j], m.Findings[i]
			p := Pair{Findings: [2]int{j, i}, Differences: []string{}, Unknown: []string{}}
			x, y := a.dimensions(), b.dimensions()
			for k := range x {
				switch {
				case blank(x[k][1]) || blank(y[k][1]):
					p.Unknown = append(p.Unknown, x[k][0])
				case !alike(x[k][1], y[k][1]):
					p.Differences = append(p.Differences, x[k][0])
				}
			}
			p.Comparable = len(p.Differences)+len(p.Unknown) == 0
			p.Contradiction = p.Comparable && a.Direction != b.Direction
			if a.OutcomeKind != b.OutcomeKind {
				n := note("behaviour_intention", "")
				p.Notice = &n
			}
			out = append(out, p)
		}
	}
	return out
}

type ConclusionRequest struct {
	RequestID  string   `json:"request_id"`
	Alignment  refs.Ref `json:"alignment"`
	Conclusion string   `json:"conclusion"`
	Reason     string   `json:"reason"`
	Supersedes *string  `json:"supersedes"`
}

// Conclude records what the researcher makes of a comparison.
func (s *Store) Conclude(study refs.Study, by refs.Actor, q ConclusionRequest) (refs.Object, error) {
	if blank(q.Conclusion) || blank(q.Reason) || q.Alignment.Kind != "alignment_map" {
		return refs.Object{}, invalid("conclusion, reason, alignment")
	}
	value, err := json.Marshal(q.Conclusion)
	if err != nil {
		return refs.Object{}, err
	}
	return s.decide(study, by, q.RequestID, q, refs.Decision{Kind: "review", Target: q.Alignment, Value: value, Reason: q.Reason, Supersedes: q.Supersedes}, nil)
}
