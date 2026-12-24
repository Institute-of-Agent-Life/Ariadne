package impact

import (
	"maps"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Measurements gives the digest of each component of a measurement. The parts
// of the score are components of their own, such as score.weights. Two codings
// that agree on the labels under the definition in use have the same digest.
// One that cannot be read is left out, and the others are given just the same.
type Measurements interface {
	Components(refs.Ref) (map[string]string, error)
}

// components of a measurement and what changes with each. All of them have to
// be stated.
var components = map[string]Class{
	"dataset": Sample, "definition": Definition, "coding": Value, "identity": Sample, "window": Sample,
	"denominator": Sample, "undetermined_policy": Sample,
	"score.direction": Value, "score.weights": Value, "score.aggregate": Value, "score.missing": Sample,
}

// settings of a model, by the names that a comparison of two runs gives them.
var settings = map[string]Class{
	"terms": Model, "joint": Model, "engine": Model, "inference": Model, "sample": Sample, "products": Sample,
}

// CompareFields classes the fields in which two runs differ, as a comparison
// lists them. A field that is not in the table is never passed over.
func CompareFields(fields []string) Verdict {
	out := []Verdict{}
	for _, f := range slices.Compact(slices.Sorted(slices.Values(fields))) {
		name := strings.TrimPrefix(f, "argv.")
		if strings.HasPrefix(name, "--") {
			name = estmodel.Field(name)
		}
		class, known := settings[strings.TrimPrefix(name, "expected.")]
		if !known {
			out = append(out, unsureOf(clip(f), "field", "无法确定这一项不同会影响什么"))
			continue
		}
		out = append(out, decided([]Basis{{Part: f, Rule: "field", Reason: "两次运行的这一项设定不同"}}, class))
	}
	if len(out) == 0 {
		return unsureOf("run", "field", "没有列出不同的项目")
	}
	return join(out...)
}

// CompareMeasurements names the components in which two versions of a
// measurement differ.
func CompareMeasurements(m Measurements, old, new refs.Ref) (Verdict, error) {
	if old.Study != new.Study {
		return Verdict{}, refs.ErrStudy
	}
	a, err := m.Components(old)
	if err != nil {
		return Verdict{}, err
	}
	b, err := m.Components(new)
	if err != nil {
		return Verdict{}, err
	}
	out := []Verdict{}
	for _, name := range slices.Sorted(maps.Keys(components)) {
		switch x, y := a[name], b[name]; {
		case !isDigest(x) || !isDigest(y):
			out = append(out, unsureOf(name, "missing", "测量没有写明这个组件，或它读不出来"))
		case x != y:
			out = append(out, decided([]Basis{{Part: name, Rule: "component", Reason: "测量的这个组件不同"}}, components[name]))
		}
	}
	for _, name := range keys(a, b) {
		if _, known := components[name]; !known && a[name] != b[name] {
			out = append(out, unsureOf(clip(name), "component", "无法确定这个组件不同会影响什么"))
		}
	}
	if len(out) == 0 {
		return unsureOf("measurement", "component", "是两个版本，但各组件都相同"), nil
	}
	return join(out...), nil
}

func keys[V any](a, b map[string]V) []string {
	return slices.Compact(slices.Sorted(func(yield func(string) bool) {
		for _, m := range []map[string]V{a, b} {
			for k := range m {
				if !yield(k) {
					return
				}
			}
		}
	}))
}
