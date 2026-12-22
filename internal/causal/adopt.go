package causal

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/suggest"
)

// ModelBody is a model as an assistant suggests it. In its members a claim, a
// construct or a measure is a stored one, or a place in the same suggestion.
type ModelBody struct {
	suggest.ClaimSet
	Recommendation *suggest.Recommendation `json:"recommendation"`
	Constructs     []json.RawMessage       `json:"constructs"` // Meaning
	Measures       []json.RawMessage       `json:"measures"`   // MeasureRequest without its head
	Ops            []Op                    `json:"ops"`
}

// Models adopts the chosen operations of a suggestion, as a new model or as the
// next version of the one that they are applied to. The difference is always
// worked out here, whatever the assistant says about it.
type Models struct{ Store *Store }

func (Models) Kind() string { return "model" }

func (a Models) Preview(v refs.Resolver, c suggest.Content, target *refs.Ref, s suggest.Selection) ([]refs.Output, error) {
	x, err := a.adopt(v, c, target, s)
	return x.outputs, err
}

func (a Models) Explain(v refs.Resolver, c suggest.Content, target *refs.Ref, s suggest.Selection) (suggest.Details, error) {
	x, err := a.adopt(v, c, target, s)
	if err != nil {
		return suggest.Details{}, err
	}
	d := suggest.Details{Omitted: x.omitted, Ops: x.ops}
	x.impact.Usage = nil
	d.Impact, err = encode(x.impact)
	return d, err
}

type adoption struct {
	outputs []refs.Output
	omitted []suggest.Omitted
	ops     []Op
	impact  Preview
}

func (a Models) adopt(res refs.Resolver, c suggest.Content, target *refs.Ref, s suggest.Selection) (out adoption, err error) {
	v, ok := res.(*refs.View)
	if !ok {
		return out, refs.ErrInvalid
	}
	var body ModelBody
	if fs.Decode(c.Body, &body) != nil {
		return out, invalid("content")
	}
	if len(s.Ops) == 0 || !slices.IsSorted(s.Ops) {
		return out, invalid("selection.ops")
	}
	outputs, claims, err := suggest.ClaimOutputs(a.Store.Library, v, c, body.ClaimSet, s.Claims)
	if err != nil {
		return out, err
	}
	out.outputs, out.omitted = outputs, body.Omitted(s.Claims)
	base := a.Store.at(v)
	defer base.close()
	r, err := base.with(outputs...)
	if err != nil {
		return out, err
	}
	places := map[string]map[int]refs.Ref{"claim": claims, "construct": {}, "measure": {}}
	suffix := strings.TrimPrefix(c.Origin.Origin.ID, "s-")
	place := func(kind string, i int, content any) error {
		b, err := encode(content)
		if err != nil {
			return err
		}
		o := refs.Output{Kind: kind, ID: fmt.Sprintf("%s-%s-%d", kind, suffix, i), Content: b}
		if places[kind][i], err = o.Ref(r.Study); err != nil {
			return err
		}
		next, err := r.with(o)
		if stale := (*refs.Stale)(nil); errors.As(err, &stale) {
			// Another part of this suggestion, adopted before, may have brought it.
			first, e := r.Version(kind, o.ID, 1)
			var by struct{ Origin *refs.Ref }
			if e == nil && json.Unmarshal(first.Content, &by) == nil && by.Origin != nil && *by.Origin == *c.Origin.Origin {
				places[kind][i] = first.Ref
				return nil
			}
		}
		if err == nil {
			r, out.outputs = next, append(out.outputs, o)
		}
		return err
	}

	chosen := []Op{}
	for i, x := range s.Ops {
		if x < 0 || x >= len(body.Ops) || i > 0 && s.Ops[i-1] == x {
			return out, invalid("selection.ops")
		}
		chosen = append(chosen, body.Ops[x])
	}
	for i := range body.Ops {
		if !slices.Contains(s.Ops, i) {
			out.omitted = append(out.omitted, suggest.Omitted{Item: fmt.Sprintf("ops[%d]", i), Reason: "not_selected"})
		}
	}
	// A variable that no chosen operation needs is not stored either.
	needs := map[string][]int{}
	for _, op := range chosen {
		collect(op, needs)
	}
	for _, i := range needs["measure"] {
		if i >= 0 && i < len(body.Measures) {
			collect(body.Measures[i], needs)
		}
	}
	f := &filler{places: places, out: &out}
	for i := range body.Constructs {
		item := fmt.Sprintf("constructs[%d]", i)
		if !slices.Contains(needs["construct"], i) {
			out.omitted = append(out.omitted, suggest.Omitted{Item: item, Reason: "not_selected"})
			continue
		}
		var m Meaning
		if err = f.fill(item, body.Constructs[i], &m); err != nil {
			return out, err
		}
		x, err := r.construct(m, Construct{})
		if err != nil {
			return out, err
		}
		x.Origin = c.Origin
		if err = place("construct", i, x); err != nil {
			return out, err
		}
	}
	for i := range body.Measures {
		item := fmt.Sprintf("measures[%d]", i)
		if !slices.Contains(needs["measure"], i) {
			out.omitted = append(out.omitted, suggest.Omitted{Item: item, Reason: "not_selected"})
			continue
		}
		var q MeasureRequest
		if err = f.fill(item, body.Measures[i], &q); err != nil {
			return out, err
		}
		x, err := r.measure(q, Measure{})
		if err != nil {
			return out, err
		}
		x.Origin = c.Origin
		if err = place("measure", i, x); err != nil {
			return out, err
		}
	}
	for k, i := range s.Ops {
		var op any
		if err = f.fill(fmt.Sprintf("ops[%d]", i), chosen[k], &op); err != nil {
			return out, err
		}
		if chosen[k], err = encode(op); err != nil {
			return out, err
		}
	}
	out.ops = chosen

	at := At{Ref: refs.Ref{Study: r.Study, Kind: "model", ID: "model-" + suffix}}
	at.Model = blankModel(at.Ref.ID)
	if target != nil {
		if target.Kind != "model" {
			return out, invalid("target")
		}
		if at, err = r.history(target.ID, target.Version); err != nil {
			return out, err
		}
	}
	op, err := encode(map[string]any{"kind": "batch", "ops": chosen})
	if err != nil {
		return out, err
	}
	p, models, err := r.impact(at, op, c.Origin)
	if err == nil {
		err = p.admissible()
	}
	out.impact, out.outputs = p, append(out.outputs, models...)
	return out, err
}

// collect lists the places of constructs and measures that a text refers to.
func collect(raw json.RawMessage, into map[string][]int) {
	var x any
	if json.Unmarshal(raw, &x) != nil {
		return
	}
	var walk func(any)
	walk = func(x any) {
		switch x := x.(type) {
		case map[string]any:
			for name, value := range x {
				if n, ok := value.(float64); ok && one(name, "construct", "measure") {
					into[name] = append(into[name], int(n))
				}
				walk(value)
			}
		case []any:
			for _, value := range x {
				walk(value)
			}
		}
	}
	walk(x)
}

// filler puts references in the place of numbers. Evidence that rests on a claim
// which was not chosen is left out, and named.
type filler struct {
	places map[string]map[int]refs.Ref
	out    *adoption
}

func (f *filler) fill(item string, raw json.RawMessage, into any) error {
	var x any
	if !fs.UniqueJSON(raw) || json.Unmarshal(raw, &x) != nil {
		return invalid(item)
	}
	x, err := f.walk(item, x)
	if err != nil {
		return err
	}
	b, err := encode(x)
	if err != nil {
		return err
	}
	if fs.Decode(b, into) != nil {
		return invalid(item)
	}
	return nil
}

var errOmitted = errors.New("rests on a claim that was not chosen")

func (f *filler) walk(item string, x any) (any, error) {
	switch x := x.(type) {
	case map[string]any:
		for name, value := range x {
			if n, ok := value.(float64); ok && f.places[name] != nil {
				ref, ok := f.places[name][int(n)]
				if !ok && name == "claim" {
					return nil, errOmitted
				}
				if !ok {
					return nil, invalid(item + "." + name)
				}
				x[name] = ref
				continue
			}
			next, err := f.walk(item, value)
			if err != nil {
				return nil, err
			}
			x[name] = next
		}
		return x, nil
	case []any:
		kept := []any{}
		for _, value := range x {
			next, err := f.walk(item, value)
			if errors.Is(err, errOmitted) {
				f.out.omitted = append(f.out.omitted, suggest.Omitted{Item: item + ".evidence", Reason: "claim_not_selected"})
				continue
			}
			if err != nil {
				return nil, err
			}
			kept = append(kept, next)
		}
		return kept, nil
	}
	return x, nil
}

// Check looks at the claims of a suggestion when it arrives. Whether its
// operations fit depends on the model and the choice, so the preview says that.
func (a Models) Check(v *refs.View, body json.RawMessage) ([]suggest.Check, error) {
	var x ModelBody
	if fs.Decode(body, &x) != nil {
		return nil, invalid("content")
	}
	return x.ClaimSet.Check(a.Store.Library, v)
}

// Experiments adopts the draft of an experiment. How many to recruit and whether
// the rule is met stay open: only the researcher fills them in.
type Experiments struct{ Store *Store }

type ExperimentBody struct {
	Model refs.Ref `json:"model"`
	Design
}

func (Experiments) Kind() string { return "experiment" }

func (a Experiments) Preview(res refs.Resolver, c suggest.Content, target *refs.Ref, _ suggest.Selection) ([]refs.Output, error) {
	v, ok := res.(*refs.View)
	if !ok || target != nil {
		return nil, invalid("target")
	}
	r := a.Store.at(v)
	defer r.close()
	x, err := r.suggested(c.Body)
	if err != nil {
		return nil, err
	}
	x.Origin = c.Origin
	b, err := encode(x)
	return []refs.Output{{Kind: "experiment", ID: "experiment-" + strings.TrimPrefix(c.Origin.Origin.ID, "s-"), Content: b}}, err
}

// suggested leaves the time of the rule open, because an adoption shows its
// outputs before it happens. The rule counts from when the researcher saves it.
func (r *reader) suggested(body json.RawMessage) (Experiment, error) {
	var q ExperimentBody
	if fs.Decode(body, &q) != nil {
		return Experiment{}, invalid("content")
	}
	return r.design(q.Model, q.Design, Experiment{})
}

func (a Experiments) Check(v *refs.View, body json.RawMessage) ([]suggest.Check, error) {
	r := a.Store.at(v)
	defer r.close()
	_, err := r.suggested(body)
	var no *library.Refused
	if !errors.As(err, &no) {
		return nil, err
	}
	out := []suggest.Check{}
	for _, reason := range no.Reasons {
		out = append(out, suggest.Check{Item: "experiment", Code: reason})
	}
	return out, nil
}
