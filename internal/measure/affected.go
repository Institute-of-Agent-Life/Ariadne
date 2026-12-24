package measure

import (
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
)

// Get tells the causal package of a measurement and its exports.
func (s *Store) Get(measurement refs.Ref) (causal.Measurement, error) {
	out, d := causal.Measurement{Ref: measurement}, disk{s.Journal.Root, measurement.Study}
	if _, err := load[Measurement](d, "measurement", measurement); err != nil {
		return out, err
	}
	all, err := logged[Export](d, "measure_export")
	for _, x := range all {
		if x.Measurement == measurement {
			out.Exports = append(out.Exports, x.CSVSHA256)
		}
	}
	return out, err
}

// Affected finds what was measured with the labels of a ruleset, or from a dataset
// under a definition, and who uses that. Other studies are named, but not read
// any further. What is damaged keeps nobody from seeing the rest: it comes as
// unread, and a whole study does if some of what it has may be missing.
func (s *Store) Affected(study refs.Study, from []refs.Ref) (uses, unread []ruleset.Use, err error) {
	add := func(to *[]ruleset.Use, kind string, ref refs.Ref) {
		if u := (ruleset.Use{Kind: kind, Study: ref.Study, ID: ref.ID, Version: ref.Version}); !slices.Contains(*to, u) {
			*to = append(*to, u)
		}
	}
	entire := func(x refs.Study) refs.Ref { return refs.Ref{Study: x, ID: x.ID} }
	studies, err := s.studies()
	if err != nil {
		return nil, nil, err
	}
	found, lost, err := s.measuredFrom(study, from, studies)
	if err != nil && len(found)+len(lost) == 0 {
		return nil, nil, err // an empty list would say that there is nothing
	}
	exports, err2 := logged[Export](disk{s.Journal.Root, study}, "measure_export")
	if err != nil || err2 != nil {
		add(&unread, "study", entire(study))
	}
	for _, m := range lost {
		add(&unread, "measure", m)
	}
	for _, m := range found {
		add(&uses, "measure", m)
		list, runs, err := s.consumers(study, m, exports)
		if err != nil {
			add(&unread, "study", entire(study))
		}
		for _, id := range runs {
			add(&unread, "run", refs.Ref{Study: study, ID: id})
		}
		for _, u := range list {
			if u.Confirmed && one(u.Consumer.Kind, "model", "run") {
				add(&uses, u.Consumer.Kind, u.Consumer)
			}
		}
	}
	for _, other := range studies {
		if other == study {
			continue
		}
		found, lost, err := s.measuredFrom(other, from, studies)
		if len(found) > 0 {
			add(&uses, "study", entire(other))
		} else if err != nil || len(lost) > 0 {
			add(&unread, "study", entire(other))
		}
	}
	return uses, unread, nil
}

// measuredFrom goes through every version of every measurement, since any of them can
// still be in use. Lost are those of which it cannot tell. Studies are all that have
// measured anything, so one of them without a list has lost it.
func (s *Store) measuredFrom(study refs.Study, from []refs.Ref, studies []refs.Study) (found, lost []refs.Ref, err error) {
	d := disk{s.Journal.Root, study}
	all, err := logged[Listed](d, "measure_log")
	if err == nil && len(all) == 0 && slices.Contains(studies, study) {
		err = refs.ErrDamaged
	}
	for _, x := range all {
		if x.Ref.Kind != "measurement" {
			continue
		}
		m, err := load[Measurement](d, "measurement", x.Ref)
		var c Coding
		if err == nil {
			c, err = load[Coding](d, "coding", m.Coding)
		}
		l := c.layer(m.Definition)
		switch {
		case err != nil || l == nil:
			lost = append(lost, x.Ref)
		case slices.Contains(from, m.Dataset) && slices.Contains(from, m.Definition),
			slices.ContainsFunc(l.Rulesets, func(r refs.Ref) bool { return slices.Contains(from, r) }):
			found = append(found, x.Ref)
		}
	}
	return found, lost, err
}

var (
	_ ruleset.AffectedSource = (*Store)(nil)
	_ causal.CodingSource    = (*Store)(nil)
)
