package causal

import (
	"errors"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// measurements stands in for the package that measures.
type measurements map[refs.Ref][]string

func (m measurements) Get(ref refs.Ref) (Measurement, error) {
	list, ok := m[ref]
	if !ok {
		return Measurement{}, refs.ErrNotFound
	}
	return Measurement{ref, list}, nil
}

func measurement(version int) refs.Ref {
	return refs.Ref{Study: study, Kind: "measurement", ID: "share", Version: version, SHA256: strings.Repeat("a", 64)}
}

func TestP11_R08_13_Coded(t *testing.T) {
	l := fixture(t)
	one, two, export := measurement(1), measurement(2), strings.Repeat("b", 64)
	l.Coding = measurements{one: {export}, two: {}}
	ask := func(kind string, c Coded) error {
		_, err := l.SaveMeasure(study, me, MeasureRequest{Head: l.head("", 0), Construct: l.construct["speed"], Kind: kind, Coding: &c})
		return err
	}
	if err := ask("coding", Coded{two, export}); !errors.Is(err, refs.ErrInvalid) || !strings.Contains(err.Error(), "coding.export_sha256") {
		t.Fatal(err)
	}
	is(t, ask("coding", Coded{measurement(3), export}), refs.ErrNotFound)
	is(t, ask("coding", Coded{l.measure["speed"], export}), refs.ErrKind)
	is(t, ask("manipulation", Coded{one, export}), refs.ErrInvalid) // its values come from the experiment
	elsewhere := one
	elsewhere.Study.ID = "t11"
	is(t, ask("coding", Coded{elsewhere, export}), refs.ErrStudy)

	before := l.gauge(t, "older", 0, MeasureRequest{Construct: l.construct["speed"], Kind: "coding"})
	if strings.Contains(string(before.Content), "\"coding\":null") {
		t.Fatal("a measure without a measurement has a new member", string(before.Content))
	}
	o := l.gauge(t, "coded", 0, MeasureRequest{Construct: l.construct["speed"], Kind: "coding", Coding: &Coded{one, export}})
	equal(t, decode[Measure](t, o).Coding, Coded{one, export})

	// The model and the draft take their values from it through the measure. The
	// change that puts it there can still be previewed.
	l.full(t)
	model := l.change(t, "story", 2, op(t, "redefine", object{"element": "speed", "fields": object{"measure": o.Ref}}))[0]
	q := l.factorial(model.Ref, 0)
	q.Measures = append(q.Measures, o.Ref)
	draft, err := l.SaveExperiment(study, me, q)
	must(t, err)
	uses, err := l.Uses(study, []refs.Ref{one, two})
	must(t, err)
	equal(t, uses, []library.Use{{User: draft.Ref, Of: one}, {User: o.Ref, Of: one}, {User: model.Ref, Element: "speed", Of: one}})

	l.Coding = nil
	is(t, ask("coding", Coded{one, export}), refs.ErrKind)
}
