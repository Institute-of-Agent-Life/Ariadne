package ruleset

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// about says what an answer speaks of: an item of a dataset, and what a ruleset or a
// proposal makes of it under a definition.
type about struct {
	dataset, definition, by refs.Ref
	item                    string
}

// part is something that the researcher is about to be shown, with what it does not
// say about itself.
type part struct {
	shown any
	about
}

// telling is a refusal that says something about items. That is noted before anybody
// hears of it, by a change of its own, since the one that was refused writes nothing.
type telling struct {
	error
	parts []part
}

func (x *telling) Unwrap() error { return x.error }

// errSeen ends an operation that shows nothing new, so that no log gets a line.
var errSeen = errors.New("已经看过")

// show notes what somebody is shown before they see it. The answer of a rule known
// beforehand makes a later judgment depend on it.
func (s *Store) show(study refs.Study, by refs.Actor, beside []refs.Study, fn func(*Reader) ([]part, error)) error {
	id := make([]byte, 16)
	rand.Read(id)
	_, err := s.write(study, by, "show-"+hex.EncodeToString(id), "rule_shown", nil, beside, func(r *Reader, tx *refs.Tx) error {
		parts, err := fn(r)
		if err != nil {
			return err
		}
		if fresh, err := r.note(tx, parts...); err != nil || fresh {
			return err
		}
		return errSeen
	})
	if errors.Is(err, errSeen) {
		return nil
	}
	return err
}

// note writes down with a change what the researcher learns from some answers, and
// says whether any of it is new. The log of a dataset gets one event for all of them.
func (r *Reader) note(tx *refs.Tx, parts ...part) (bool, error) {
	learnt := map[about]bool{}
	for _, p := range parts {
		if err := r.learn(p, learnt); err != nil {
			return false, err
		}
	}
	list := slices.SortedFunc(maps.Keys(learnt), func(a, b about) int {
		return cmp.Or(strings.Compare(a.dataset.ID, b.dataset.ID), a.by.Study.Compare(b.by.Study), strings.Compare(a.by.ID, b.by.ID), a.by.Version-b.by.Version,
			strings.Compare(a.definition.ID, b.definition.ID), a.definition.Version-b.definition.Version, strings.Compare(a.item, b.item))
	})
	any := false
	for len(list) > 0 {
		dataset, sights := list[0].dataset, []coding.Sight{}
		for len(list) > 0 && list[0].dataset == dataset {
			sights, list = append(sights, coding.Sight{What: list[0].by, Definition: list[0].definition, Items: []string{list[0].item}}), list[1:]
		}
		fresh, err := r.SawAll(tx, dataset, nil, sights...)
		if err != nil {
			return false, err
		}
		any = any || fresh
	}
	return any, nil
}

// learn collects what an answer tells: each item that it names, with every ruleset of
// which it says something there. It reads the answer as it is sent, so no member can
// be forgotten. A name after a colon is that of a reason.
func (r *Reader) learn(p part, learnt map[about]bool) error {
	b, err := json.Marshal(p.shown)
	if err != nil {
		return err
	}
	var sent any
	if err = json.Unmarshal(b, &sent); err != nil {
		return err
	}
	frames := map[refs.Ref]*coding.Frame{}
	tells := func(at about) error {
		if at.item == "" || at.by == (refs.Ref{}) || at.definition == (refs.Ref{}) || at.dataset == (refs.Ref{}) {
			return nil
		}
		f := frames[at.dataset]
		if f == nil {
			if f, err = r.Frame(at.dataset); err != nil {
				return err
			}
			frames[at.dataset] = f
		}
		if _, err := f.Item(at.item); err == nil {
			learnt[at] = true
		}
		return nil
	}
	var walk func(x any, at about) error
	walk = func(x any, at about) error {
		switch x := x.(type) {
		case string:
			whole, rest := at, at
			whole.item = x
			_, rest.item, _ = strings.Cut(x, ":")
			return errors.Join(tells(whole), tells(rest))
		case []any:
			for _, y := range x {
				if err := walk(y, at); err != nil {
					return err
				}
			}
		case map[string]any:
			at.dataset = refIn(x["dataset"], "dataset", at.dataset)
			at.definition = refIn(x["definition"], "definition", at.definition)
			at.by = refIn(x["ruleset"], "ruleset", at.by)
			if item, ok := x["item"].(string); ok {
				at.item = item
			}
			// Its labels can be from another ruleset than the one that was asked, and
			// that it was picked from a proposal.
			labelled, picked := at, at
			labelled.by = refIn(x["rule"], "ruleset", at.by)
			picked.by = refIn(x["suggestion"], "rule_suggestion", refs.Ref{})
			if err := errors.Join(tells(labelled), tells(picked)); err != nil {
				return err
			}
			for _, y := range x {
				if err := walk(y, at); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(sent, p.about)
}

// refIn reads a reference to something of one kind, or takes that of what is around it.
func refIn(x any, kind string, around refs.Ref) refs.Ref {
	if m, ok := x.(map[string]any); !ok || m["kind"] != kind {
		return around
	}
	var out refs.Ref
	b, err := json.Marshal(x)
	if err != nil || json.Unmarshal(b, &out) != nil {
		return around
	}
	return out
}

// Sighting is a run with items of its dataset whose labels somebody is shown
// outside of this package.
type Sighting struct {
	Ruleset, Dataset refs.Ref
	Items            []string
}

// Shown notes what the researcher learns about some runs before they see it, all of
// it with one write.
func (s *Store) Shown(study refs.Study, by refs.Actor, list ...Sighting) error {
	if !by.IsResearcher() {
		return refs.ErrIdentity
	}
	if len(list) == 0 {
		return nil
	}
	return s.show(study, by, nil, func(r *Reader) ([]part, error) {
		parts := []part{}
		for _, x := range list {
			_, b, err := r.batch(x.Ruleset, x.Dataset)
			if err != nil {
				return nil, err
			}
			parts = append(parts, part{x.Items, about{x.Dataset, b.Definition, x.Ruleset, ""}})
		}
		return parts, nil
	})
}
