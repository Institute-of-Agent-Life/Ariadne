package causal

import (
	"encoding/json"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/suggest"
)

// Requests that are wrong in themselves, whatever is stored.
func TestInvalidRequests(t *testing.T) {
	l := fixture(t)
	construct := func(m Meaning) error {
		_, err := l.SaveConstruct(study, me, ConstructRequest{l.head("x", 0), m})
		return err
	}
	measure := func(edit func(*MeasureRequest)) error {
		q := MeasureRequest{Head: l.head("x", 0), Construct: l.construct["speed"], Kind: "column", Column: column("data/panel.csv", "speed")}
		edit(&q)
		_, err := l.SaveMeasure(study, me, q)
		return err
	}
	derived := func(name, rule, variable string) error {
		return measure(func(q *MeasureRequest) {
			must(t, json.Unmarshal([]byte(text(t, object{"name": name, "rule": rule})), &q.Column.Derived))
			q.Column.Variable = variable
		})
	}
	m := l.full(t).Ref
	link := func(edit func(*LinkRequest)) error {
		q := LinkRequest{RequestID: l.request(), Model: "story", BaseVersion: 2, Kind: "run", Elements: []string{"speed-resp"}, Ref: stocked.run["full"], Equation: "resp"}
		edit(&q)
		_, err := l.AddLink(study, me, q)
		return err
	}
	layout := func(base, restore int, at map[string]Point) error {
		_, err := l.SaveLayout(study, me, LayoutRequest{l.head("story", base), at, restore})
		return err
	}
	must(t, layout(0, 0, map[string]Point{"speed": {1, 1}}))
	for name, err := range map[string]error{
		"alias":          construct(Meaning{Name: "x", Aliases: []string{" "}}),
		"theory":         construct(Meaning{Name: "x", Theories: []string{""}}),
		"definition":     construct(Meaning{Name: "x", Definition: &Definition{Text: " "}}),
		"quote":          construct(Meaning{Name: "x", Definition: &Definition{Text: "x", Passage: &l.claim}}),
		"evidence":       construct(Meaning{Name: "x", Evidence: []Evidence{{Claim: l.passage, Use: "support"}}}),
		"kind":           measure(func(q *MeasureRequest) { q.Kind = "guess" }),
		"no column":      measure(func(q *MeasureRequest) { q.Column = nil }),
		"no scale":       measure(func(q *MeasureRequest) { q.Kind = "scale" }),
		"scale name":     measure(func(q *MeasureRequest) { q.Scale = &Scale{Name: " "} }),
		"item":           measure(func(q *MeasureRequest) { q.Scale = &Scale{Name: "x", Items: []string{""}} }),
		"derived name":   derived(" ", "center", ""),
		"derived colon":  derived("a:b", "center", ""),
		"derived rule":   derived("nc", "", ""),
		"derived twice":  derived("nc", "center", "speed"),
		"link kind":      link(func(q *LinkRequest) { q.Kind = "paper" }),
		"link reference": link(func(q *LinkRequest) { q.Kind = "hypothesis" }),
		"link nothing":   link(func(q *LinkRequest) { q.Elements = nil }),
		"link equation":  link(func(q *LinkRequest) { q.Equation = "speed" }),
		"layout forward": layout(1, 1, nil),
		"layout both":    layout(1, 1, map[string]Point{"speed": {2, 2}}),
	} {
		if err == nil {
			t.Errorf("%s was taken", name)
			continue
		}
		t.Run(name, func(t *testing.T) { is(t, err, refs.ErrInvalid) })
	}
	// A hypothesis has to be one that somebody can resolve.
	if link(func(q *LinkRequest) {
		q.Kind, q.Ref = "hypothesis", refs.Ref{Study: study, Kind: "hypothesis", ID: "h1", Version: 1, SHA256: m.SHA256}
	}) == nil {
		t.Fatal("a hypothesis that nobody knows")
	}
}

func TestSuggestedNonsense(t *testing.T) {
	l := fixture(t)
	s := l.suggestions()
	two := l.full(t)
	submit := func(kind string, content json.RawMessage) (refs.Object, error) {
		return s.Submit(study, bot, suggest.Submission{RequestID: l.request(), Tool: "suggest_model", Kind: kind, Content: content})
	}
	_, err := submit("model", json.RawMessage(`{"surprise":1}`))
	is(t, err, refs.ErrInvalid)
	_, err = submit("experiment", json.RawMessage(`{"surprise":1}`))
	is(t, err, refs.ErrInvalid)

	// A place that the suggestion does not have.
	o, err := submit("model", l.candidate(t, op(t, "add_node", object{"node": object{"id": "ghost", "construct": 7, "measure": nil, "time": nil}})))
	must(t, err)
	c := suggest.Choice{ID: o.Ref.ID, Selection: suggest.Selection{Ops: []int{0}}}
	_, err = s.Preview(study, c)
	is(t, err, refs.ErrInvalid)

	// A model can only be applied to a model, and a draft to nothing.
	o, err = submit("model", l.candidate(t, op(t, "add_node", object{"node": l.node("warmth")})))
	must(t, err)
	c.ID, c.Target = o.Ref.ID, new(l.construct["speed"])
	_, err = s.Preview(study, c)
	is(t, err, refs.ErrInvalid)
	q := l.factorial(two.Ref, 0)
	o, err = submit("experiment", json.RawMessage(text(t, object{"model": q.Model, "edges": q.Edges, "judgment_rule": q.Rule})))
	must(t, err)
	_, err = s.Preview(study, suggest.Choice{ID: o.Ref.ID, Target: &two.Ref})
	is(t, err, refs.ErrInvalid)
}
