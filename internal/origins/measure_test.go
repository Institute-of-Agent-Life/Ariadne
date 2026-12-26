package origins

import (
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/access"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/measure"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
)

// measures is the store that makes measurements in the lab, and Measured asks it.
func (l *lab) measures() *measure.Store {
	j := l.Raw.Journal
	c := &coding.Store{Journal: j, Raw: l.Raw}
	m := &measure.Store{Journal: j, Raw: l.Raw, Coding: c, Rules: &ruleset.Store{Journal: j, Coding: c}}
	c.Rules, m.Rules.Affected = m.Rules, m
	j.External = refs.Registry{"capture": l.Raw, "record": l.Raw, "deletion": l.Raw, "judgment_event": c}
	l.Measured = func(ref refs.Ref) (of []refs.Ref, err error) {
		err = m.Read(ref.Study, func(r *measure.Reader) error {
			o, err := r.Resolve(ref)
			if err != nil {
				return err
			}
			x, err := refs.Read[measure.Measurement](o)
			of = []refs.Ref{x.Dataset}
			return err
		})
		return of, err
	}
	return m
}

// exported judges the first text of a dataset, measures how many have the label and
// makes the files that a run reads.
func (l *lab) exported(m *measure.Store, dataset refs.Ref) *measure.Exported {
	l.t.Helper()
	head := func() library.Head { return library.Head{RequestID: l.id()} }
	definition, err := m.Coding.SaveDefinition(t01, me, coding.DefinitionRequest{Head: head(), Meaning: coding.Meaning{Statement: "合成的说法", Labels: []coding.Label{{ID: "yes", Role: coding.Topic}}}})
	must(l.t, err)
	var first coding.Item
	must(l.t, m.Read(t01, func(r *measure.Reader) error {
		f, err := r.Frame(dataset)
		if err == nil {
			first = *f.Items[0]
		}
		return err
	}))
	says := coding.Labels{{Label: "yes", Count: 1, Spans: []coding.Evidence{{Span: library.Span{0, len([]rune(first.Text))}, Quote: first.Text}}}}
	_, err = m.Coding.Judge(t01, me, coding.JudgeRequest{RequestID: l.id(), Dataset: dataset, Definition: definition.Ref,
		Actions: []coding.Action{{Type: coding.JudgedEvent, Item: first.ID, Labels: says, Reason: "合成"}}})
	must(l.t, err)
	labels, err := m.SaveCoding(t01, me, measure.CodingRequest{Head: head(), Dataset: dataset, LastSeq: 1,
		Layers: []measure.LayerRequest{{Definition: definition.Ref, Sources: []measure.Source{{Kind: measure.Judged}}}}})
	must(l.t, err)
	counted, err := m.SaveDenominator(t01, me, measure.DenominatorRequest{Head: head(), Counting: measure.Counting{Unit: measure.PerRecord, Per: measure.Whole}})
	must(l.t, err)
	policy, err := m.SavePolicy(t01, me, measure.PolicyRequest{Head: head(), Handling: measure.Handling{Kind: measure.Without}})
	must(l.t, err)
	o, err := m.SaveMeasurement(t01, me, measure.MeasurementRequest{Head: head(), Spec: measure.Spec{Dataset: dataset, Definition: definition.Ref, Coding: labels.Ref, Denominator: counted.Ref, Policy: policy.Ref,
		Score: measure.Score{Direction: "+", Weights: []measure.Weight{{Label: "yes", Weight: "1"}}, Aggregate: measure.Share, Missing: measure.Leave}}})
	must(l.t, err)
	x, err := m.Export(t01, me, measure.ExportRequest{RequestID: l.id(), Measurement: o.Ref})
	must(l.t, err)
	return x
}

// What the package of the measurements exports is followed back to the batches, so a run
// on it is refused once one of them is withdrawn.
func TestS01_R18_08_Exported(t *testing.T) {
	t.Parallel()
	l := open(t)
	m := l.measures()
	may, later := l.enter(t01, "2025-05-03", mayA), l.enter(t01, "2025-06-03", june)
	on := func(of ...table) string {
		x := l.exported(m, l.dataset(t01, nil, of...))
		return l.run(append(slices.Clone(usual), part{"data/t.csv", "input", string(x.CSV)}, part{"data/measurement.json", "input", string(x.Note)})...)
	}
	one, both, none := on(may), on(may, later), on(later)
	a := l.permits()
	for _, id := range []string{one, both, none} {
		is(t, "before", a.Check(&t01, access.Derived, access.Target{Run: id}), nil)
	}
	_, err := a.RevokeLocked(t01, me, access.RevokeRequest{RequestID: l.id(), Subject: access.Subject{Kind: "batch", Ref: &may.batch}})
	must(t, err)
	is(t, "made from it", a.Check(&t01, access.Derived, access.Target{Run: one}), access.ErrRevoked)
	is(t, "made from it and another", a.Check(&t01, access.Derived, access.Target{Run: both}), access.ErrRevoked)
	is(t, "made from another", a.Check(&t01, access.Derived, access.Target{Run: none}), nil)
}
