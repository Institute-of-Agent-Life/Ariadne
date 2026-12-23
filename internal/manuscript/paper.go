package manuscript

import (
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Cited is a study that a paper draws on. The hypotheses are fixed versions.
type Cited struct {
	Study      refs.Study       `json:"study"`
	Question   string           `json:"question"`
	Hypotheses []HypothesisRole `json:"hypotheses"`
}

const (
	Confirmatory = "confirmatory"
	Exploratory  = "exploratory"
)

type HypothesisRole struct {
	Ref  refs.Ref `json:"ref"`
	Role string   `json:"role"`
}

type PaperDocument struct {
	ID   string    `json:"id"`
	Role string    `json:"role"` // body, abstract, appendix, talk or captions
	Ref  *refs.Ref `json:"ref"`  // the version that the paper was planned with
}

type Plan struct {
	Title     string          `json:"title"`
	Purpose   string          `json:"purpose"`
	Studies   []Cited         `json:"studies"`
	Documents []PaperDocument `json:"documents"`
	Parent    *refs.Ref       `json:"parent"` // the paper that this one branched off
}

type Paper struct {
	Schema string `json:"schema"`
	Plan
}

type PaperRequest struct {
	library.Head
	Plan
}

// Two folders of a study hold what belongs to no single paper.
var reserved = []string{"comparisons", "figure-cards"}

// SavePaper stores a paper in its home study. The home never changes.
func (s *Store) SavePaper(study refs.Study, by refs.Actor, q PaperRequest) (refs.Object, error) {
	id := name(q.Head, "paper")
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	if blank(q.Title) || slices.Contains(reserved, id) {
		return refs.Object{}, invalid("title")
	}
	if r, known, err := s.again(study, by, q.Head, "paper", q); err != nil || known {
		return first(r), err
	}
	p := q.Plan
	p.Studies, p.Documents = slices.Clone(list(p.Studies)), list(p.Documents) // the request stays as it was sent
	for i := range p.Studies {
		c := &p.Studies[i]
		c.Hypotheses = list(c.Hypotheses)
		if c.Study.Synthetic != study.Synthetic {
			return refs.Object{}, refuse("synthetic_mixed")
		}
		for _, h := range c.Hypotheses {
			if h.Ref.Kind != "hypothesis" || h.Ref.Study != c.Study || !one(h.Role, Confirmatory, Exploratory) {
				return refs.Object{}, invalid("hypotheses")
			}
			if err := s.confirms(h.Role, h.Ref); err != nil {
				return refs.Object{}, err
			}
		}
	}
	for i, d := range p.Documents {
		if !one(d.Role, "body", "abstract", "appendix", "talk", "captions") ||
			slices.ContainsFunc(p.Documents[:i], func(x PaperDocument) bool { return x.ID == d.ID }) ||
			strings.ContainsAny(d.ID, "@/") || d.Ref != nil && (d.Ref.Kind != "document" || d.Ref.ID != id+"/"+d.ID || d.Ref.Study != study) {
			return refs.Object{}, invalid("documents")
		}
		if d.Ref != nil {
			if err := s.cited(study, "documents", *d.Ref); err != nil {
				return refs.Object{}, err
			}
		}
	}
	if p.Parent != nil {
		if p.Parent.Kind != "paper" {
			return refs.Object{}, invalid("parent")
		}
		if err := s.cited(study, "parent", *p.Parent); err != nil {
			return refs.Object{}, err
		}
	}
	return s.put(study, by, q.Head, "paper", id, q, func(*refs.Tx) (any, error) { return Paper{"ariadne.paper/v1", p}, nil })
}
