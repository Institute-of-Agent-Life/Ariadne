package measure

import (
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
)

// noting notes what the researcher is about to see of some rules. An assistant is not
// told what a rule says of an item, here as little as anywhere else, and what it
// reads the researcher has not seen.
func (s *Store) noting(study refs.Study, by refs.Actor, told []ruleset.Sighting) error {
	if by.IsResearcher() {
		return s.Rules.Shown(study, by, told...)
	}
	if job, _ := by.Seat(); job == "" || slices.ContainsFunc(told, func(x ruleset.Sighting) bool { return len(x.Items) > 0 }) {
		return refs.ErrIdentity
	}
	return nil
}

// show gives an answer once it is noted, or nothing.
func show[T any](s *Store, study refs.Study, by refs.Actor, x *T, told []ruleset.Sighting) (*T, error) {
	if err := s.noting(study, by, told); err != nil {
		return nil, err
	}
	return x, nil
}

func shownIn(rows ...Row) (items []string) {
	for _, row := range rows {
		for _, e := range row.Entries {
			items = append(items, e.Items...)
		}
	}
	return items
}

// lone finds the items that a number is about alone. It says of such an item what its
// labels are, whether or not it names it. One that is left out whatever its labels are
// does not hide the one that counts.
func (r *Result) lone(rows ...Row) (items []string) {
	for _, row := range rows {
		in := []string{}
		for _, e := range row.Entries {
			for _, id := range e.Items {
				s := r.standing[id]
				aside := e.Status == coding.Excluded && e.Reason != filtered || s.status == coding.Excluded && (s.reason != filtered || s.without)
				if !aside && !slices.Contains(in, id) {
					in = append(in, id)
				}
			}
		}
		if len(in) == 1 {
			items = append(items, in[0])
		}
	}
	return items
}

// told is what somebody who sees some items of a result learns about the rules.
func (r *Result) told(items []string) []ruleset.Sighting {
	in := map[string]bool{}
	for _, id := range items {
		in[id] = true
	}
	for _, g := range r.parts.identity.Groups {
		if g.Decision == coding.Merge && slices.ContainsFunc(g.Members, func(id string) bool { return in[id] }) {
			for _, id := range g.Members {
				in[id] = true // the representative says whether they agree
			}
		}
	}
	return r.parts.layer.told(r.Dataset, r.given.States, in)
}

// told is about the rules of a layer. A label that the researcher gave says nothing
// about them, and one that is missing says that no rule gave any.
func (l *Layer) told(dataset refs.Ref, states []label, items map[string]bool) []ruleset.Sighting {
	by := map[string]*label{}
	for i := range states {
		by[states[i].Item] = &states[i]
	}
	out := []ruleset.Sighting{}
	for _, rules := range l.Rulesets {
		x := ruleset.Sighting{Ruleset: rules, Dataset: dataset}
		for id := range items {
			s := by[id]
			if s == nil && !slices.Contains(l.LeftOut, id) || s != nil && s.Rule != nil && *s.Rule == rules {
				x.Items = append(x.Items, id)
			}
		}
		out = append(out, x)
	}
	return out
}
