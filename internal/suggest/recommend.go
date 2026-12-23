package suggest

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Recommendation argues for one variable as a mediator or a moderator. A model
// suggestion has it as its member "recommendation". One that leaves something
// open is a clue in the data and not a candidate.
type Recommendation struct {
	Role       string    `json:"role"`       // mediator or moderator
	Theory     string    `json:"theory"`     // why, resting on Claims
	Claims     []Pointer `json:"claims"`     // stored, or in the same suggestion
	Node       string    `json:"node"`       // the construct, by id or another name
	Edge       string    `json:"edge"`       // where it acts
	Indicator  string    `json:"indicator"`  // a measure, or the gap
	Time       string    `json:"time"`       // when it happens
	Competitor string    `json:"competitor"` // another explanation
	Test       string    `json:"test"`       // what would tell them apart
	Expected   string    `json:"expected"`   // + or -
	Opposite   string    `json:"opposite"`   // when the sign would turn
}

const (
	MissingFields   = "missing_fields"
	AssociationOnly = "association_only"
)

func (r Recommendation) complete() bool {
	for _, x := range []string{r.Theory, r.Node, r.Edge, r.Indicator, r.Time, r.Competitor, r.Test, r.Opposite} {
		if strings.TrimSpace(x) == "" {
			return false
		}
	}
	return len(r.Claims) > 0 && slices.Contains([]string{"mediator", "moderator"}, r.Role) && slices.Contains([]string{"+", "-"}, r.Expected)
}

// clue gives the reason why a model suggestion is no candidate, or nothing.
func (s *Store) clue(v *refs.View, body json.RawMessage) (string, error) {
	r, claims, err := recommendation(body)
	if err != nil || r == nil {
		return MissingFields, err
	}
	associations := 0
	for _, p := range r.Claims {
		relation := ""
		if p.Ref != nil {
			c, err := s.Library.At(v).Claim(*p.Ref)
			if err != nil {
				return "", err
			}
			relation = c.Relation
		} else if p.Index >= 0 && p.Index < len(claims) {
			relation = claims[p.Index].Relation
		} else {
			return "", invalid("recommendation.claims")
		}
		if relation == "association" {
			associations++
		}
	}
	switch {
	case associations > 0 && associations == len(r.Claims):
		return AssociationOnly, nil
	case !r.complete():
		return MissingFields, nil
	}
	return "", nil
}

func recommendation(body json.RawMessage) (*Recommendation, []Claim, error) {
	var parts map[string]json.RawMessage
	if json.Unmarshal(body, &parts) != nil {
		return nil, nil, invalid("content")
	}
	var claims []Claim
	if raw := parts["claims"]; raw != nil && fs.Decode(raw, &claims) != nil {
		return nil, nil, invalid("claims")
	}
	raw := parts["recommendation"]
	if raw == nil || string(raw) == "null" {
		return nil, claims, nil
	}
	r, err := parse[Recommendation](raw)
	return &r, claims, err
}

type Clue struct {
	Suggestion refs.Ref `json:"suggestion"`
	Reason     string   `json:"reason"`
}

// Board sorts the model suggestions. A group holds the same variable at the
// same place with the same expected sign, under whatever name. Opposite signs
// are two explanations and stay apart, however alike their words are.
type Board struct {
	Groups [][]refs.Ref `json:"groups"`
	Clues  []Clue       `json:"clues"`
}

func (s *Store) Board(study refs.Study) (b Board, err error) {
	b = Board{Groups: [][]refs.Ref{}, Clues: []Clue{}}
	err = s.Journal.Read(study, locks, func(v *refs.View) error {
		names := map[string]string{}
		if s.Aliases != nil {
			if names, err = s.Aliases(v); err != nil {
				return err
			}
		}
		all, err := list(v)
		if err != nil {
			return err
		}
		type place struct{ role, node, edge, expected string }
		at := map[place]int{}
		for _, x := range all {
			if x.Kind != "model" {
				continue
			}
			reason, err := s.clue(v, x.Content)
			if err != nil {
				return err
			}
			if reason != "" {
				b.Clues = append(b.Clues, Clue{x.Ref, reason})
				continue
			}
			r, _, err := recommendation(x.Content)
			if err != nil {
				return err
			}
			node := r.Node
			if id, ok := names[node]; ok {
				node = id
			}
			key := place{r.Role, node, r.Edge, r.Expected}
			i, ok := at[key]
			if !ok {
				i = len(b.Groups)
				at[key], b.Groups = i, append(b.Groups, nil)
			}
			b.Groups[i] = append(b.Groups[i], x.Ref)
		}
		return nil
	})
	return b, err
}
