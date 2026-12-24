package ruleset

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Sighting is a run with items of its dataset whose labels somebody is shown
// outside of this package.
type Sighting struct {
	Ruleset, Dataset refs.Ref
	Items            []string
}

// Shown notes what the researcher learns about some runs before they see it, all of
// it with one write. Of an item that no rule has looked at they learn nothing.
func (s *Store) Shown(study refs.Study, by refs.Actor, list ...Sighting) error {
	if !by.IsResearcher() {
		return refs.ErrIdentity
	}
	type run struct{ ruleset, dataset refs.Ref }
	items := map[run]map[string]bool{}
	for _, x := range list {
		at := run{x.Ruleset, x.Dataset}
		if items[at] == nil {
			items[at] = map[string]bool{}
		}
		for _, item := range x.Items {
			items[at][item] = true
		}
	}
	if len(items) == 0 {
		return nil
	}
	order := slices.SortedFunc(maps.Keys(items), func(a, b run) int {
		return cmp.Or(strings.Compare(a.dataset.ID, b.dataset.ID), a.ruleset.Study.Compare(b.ruleset.Study), strings.Compare(a.ruleset.ID, b.ruleset.ID), a.ruleset.Version-b.ruleset.Version)
	})
	return s.showing(study, by, nil, func(r *Reader) (told []answer, err error) {
		for _, at := range order {
			_, b, err := r.batch(at.ruleset, at.dataset)
			if err != nil {
				return nil, err
			}
			see := answer{at.dataset, b.Definition, at.ruleset, []string{}}
			for i := range b.Items {
				if p := &b.Items[i]; items[at][p.Item] && p.told(b.Steps) {
					see.items = append(see.items, p.Item)
				}
			}
			told = append(told, see)
		}
		return told, nil
	})
}
