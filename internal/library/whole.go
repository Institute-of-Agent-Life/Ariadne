package library

import (
	"encoding/json"
	"math"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// record is something that the library stores. Its whole says what the text of it
// does not show: a value that nobody can have saved.
type record interface{ whole() bool }

// read decodes what is stored, and refuses what the core did not write like this.
func read[T record](raw json.RawMessage) (T, error) {
	x, err := refs.Exact[T](raw)
	if err == nil && !x.whole() {
		err = refs.ErrDamaged
	}
	return x, err
}

// Whole refuses content that the core did not write. Shown as it is, a damaged one
// would pass for one that says nothing.
func Whole(o refs.Object) (err error) {
	switch o.Ref.Kind {
	case "source":
		_, err = read[Source](o.Content)
	case "passage":
		_, err = read[Passage](o.Content)
	case "claim":
		_, err = read[Claim](o.Content)
	case "alignment":
		_, err = read[Alignment](o.Content)
	case "start":
		_, err = read[Start](o.Content)
	case "idea":
		_, err = read[Idea](o.Content)
	case "direction":
		_, err = read[Direction](o.Content)
	case "search":
		var x Record
		if x, err = read[Record](o.Content); err == nil && x.Job != o.Ref.ID {
			err = refs.ErrDamaged
		}
	case "screening":
		// How many results there are is in the record of the search.
		var list []Screened
		if list, err = refs.Exact[[]Screened](o.Content); err == nil && (list == nil || !screens(list, math.MaxInt)) {
			err = refs.ErrDamaged
		}
	default:
		var x map[string]json.RawMessage
		if json.Unmarshal(o.Content, &x) != nil || x == nil {
			err = refs.ErrDamaged
		}
	}
	return err
}

func full(ref refs.Ref, kind string) bool { return ref.Kind == kind && ref.Whole() }

// all says whether each of a list is sound. A list that is null is not.
func all[T any](list []T, sound func(T) bool) bool {
	return list != nil && !slices.ContainsFunc(list, func(x T) bool { return !sound(x) })
}

func (x Source) whole() bool {
	// Earlier writes left authors and relations null when nobody named any.
	return x.stated() == nil && !slices.ContainsFunc(x.Relations, func(to Relation) bool { return !to.known() || !full(to.Source, "source") })
}

func (x Passage) whole() bool {
	return full(x.Source, "source") && one(x.Check, OK, QuoteMismatch) && (x.Check != OK || x.Place != nil) &&
		(x.TableCheck == nil || one(*x.TableCheck, OK, ByResearcher, Unverifiable))
}

func (x Claim) whole() bool {
	// An adopted claim names what adopted it, and a draft has no decision.
	by, adopted := x.adoption(refs.Ref{}), x.Status == Adopted
	return x.check() == nil && one(x.Status, Draft, Adopted) && adopted == by.by.Whole() && (adopted || x.Decision == nil) &&
		all(x.Constructs, func(c RefOrText) bool { return c.names("construct") }) &&
		all(x.Passages, func(p Cited) bool { return full(p.Ref, "passage") }) &&
		all(x.Statistics, func(n CheckedStatistic) bool {
			return n.check(x.Statement) == nil && (n.Check == OK && (n.Interval == nil) == (n.IntervalSpan == nil) || n.Check == ValueMismatch)
		})
}

func (x Alignment) whole() bool {
	return x.Conflicts != nil && x.check() == nil && all(x.Claims, func(c refs.Ref) bool { return full(c, "claim") }) &&
		all(x.Rows, func(row AlignedRow) bool {
			return all(row.Cells, func(c AlignedCell) bool {
				return !slices.ContainsFunc(c.Passages, func(p refs.Ref) bool { return !full(p, "passage") })
			})
		})
}

func (x Idea) whole() bool {
	return !blank(x.Text) && x.Anchor.Whole() && one(x.Kind, "unspecified", "note", "ask", "propose", "run")
}

func (rec Record) whole() bool {
	return !blank(rec.Query.Query) && rec.Filters != nil && !rec.At.IsZero() && rec.NotObtained != nil &&
		len(rec.Usage) > 0 && !blank(rec.ProviderRequestID) &&
		all(rec.Results, func(l Listing) bool { return l.Label() != "" && (l.Source == nil || full(*l.Source, "source")) })
}

func (x Start) whole() bool {
	p := x.Phenomenon
	if x.Wordings == nil || p != nil && (p.Falsifiers == nil || !one(p.State, Note, Complete) || p.State == Complete && !p.explainable()) {
		return false
	}
	switch x.Kind {
	case "question":
		return !blank(x.Original)
	case "phenomenon":
		return !blank(x.Original) && p != nil
	case "literature":
		return len(x.Literature) > 0
	}
	return x.Kind == "data" && len(x.Data) > 0
}

func (d Direction) whole() bool {
	p := Plan{Explanations: d.Explanations, Observations: []Watch{}, NextTest: d.NextTest, StopWhen: d.StopWhen}
	for _, o := range d.Observations {
		p.Observations = append(p.Observations, o.Watch)
		if !all(o.Evidence, func(e Evidence) bool { return e.Favors == Neither || d.explanation(e.Favors) != "" }) {
			return false
		}
	}
	cited := slices.ContainsFunc(d.Explanations, func(e Explanation) bool { return len(e.Support)+len(e.Against) > 0 })
	return full(d.Phenomenon, "start") && d.Observations != nil && p.check() == nil && (cited || len(d.Searched) > 0) &&
		!slices.ContainsFunc(d.Searched, func(x RefOrText) bool { return !x.names("search") })
}
