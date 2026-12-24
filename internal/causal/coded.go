package causal

import (
	"errors"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Coded names the version of a measurement that a measure of the kind "coding"
// has its values from, and the export that has them.
type Coded struct {
	Measurement  refs.Ref `json:"measurement"`
	ExportSHA256 string   `json:"export_sha256"`
}

// Measurement is what this package has to know of a measurement made of labels.
type Measurement struct {
	Ref     refs.Ref
	Exports []string // the digests of its registered exports
}

// CodingSource knows the measurements. Get is called with the locks of the study
// held and must not take them.
type CodingSource interface {
	Get(measurement refs.Ref) (Measurement, error)
}

// coded checks where the values of a measure come from.
func (r *reader) coded(kind string, c *Coded) error {
	switch {
	case c == nil:
		return nil
	case kind != "coding":
		return invalid("coding")
	case c.Measurement.Kind != "measurement" || r.store.Coding == nil:
		return refs.ErrKind
	case c.Measurement.Study != r.Study:
		return refs.ErrStudy
	}
	x, err := r.store.Coding.Get(c.Measurement)
	if err == nil && !slices.Contains(x.Exports, c.ExportSHA256) {
		err = invalid("coding.export_sha256")
	}
	return err
}

// coded finds the measures that have their values from a measurement, and the
// models and drafts that name such a measure. This is no literature, so a preview
// does not ask for its state.
func (d disk) coded(use func(user refs.Ref, element string, rests []refs.Ref)) error {
	known := map[refs.Ref][]refs.Ref{}
	from := func(user refs.Ref, element string, measure refs.Ref) error {
		rests, ok := known[measure]
		if !ok {
			m, err := load[Measure](d, "measure", measure)
			if err != nil {
				return err
			}
			if m.Coding != nil {
				rests = []refs.Ref{m.Coding.Measurement}
			}
			known[measure] = rests
		}
		use(user, element, rests)
		return nil
	}
	return errors.Join(
		each(d, "measure", func(ref refs.Ref, _ Measure) error { return from(ref, "", ref) }),
		each(d, "model", func(ref refs.Ref, m Model) error {
			for _, n := range m.Nodes {
				if n.Measure == nil {
					continue
				}
				if err := from(ref, n.ID, *n.Measure); err != nil {
					return err
				}
			}
			return nil
		}),
		each(d, "experiment", func(ref refs.Ref, x Experiment) error {
			for _, m := range x.Measures {
				if err := from(ref, "", m); err != nil {
					return err
				}
			}
			return nil
		}))
}
