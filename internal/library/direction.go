package library

import (
	"encoding/json"
	"reflect"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Cite names the parts of a claim or a passage that something rests on.
type Cite struct {
	Ref   refs.Ref `json:"ref"`
	Parts Parts    `json:"parts"`
}

type Prediction struct {
	Observation string `json:"observation"`
	Expected    string `json:"expected"`
}

type Explanation struct {
	ID          string       `json:"id"`
	Text        string       `json:"text"`
	Mechanism   string       `json:"mechanism"`
	Predictions []Prediction `json:"predictions"`
	Support     []Cite       `json:"support"`
	Against     []Cite       `json:"against"`
}

type Watch struct {
	ID         string `json:"id"`
	Text       string `json:"text"`
	Measurable string `json:"measurable"`
}

type NextTest struct {
	What         string   `json:"what"`
	Cost         string   `json:"cost"`
	Observations []string `json:"observations"`
}

// Plan is a direction as the researcher, or an assistant in a suggestion, puts
// it. It has no place for evidence.
type Plan struct {
	Phenomenon   refs.Ref      `json:"phenomenon"`
	Explanations []Explanation `json:"explanations"`
	Observations []Watch       `json:"observations"`
	Gaps         []string      `json:"gaps"`
	NextTest     NextTest      `json:"next_test"`
	StopWhen     string        `json:"stop_when"`
	Searched     []RefOrText   `json:"searched"`
}

// Evidence says which explanation a finding speaks for. By is the decision of
// the researcher who said so.
type Evidence struct {
	Cite
	Favors string   `json:"favors"`
	By     refs.Ref `json:"by"`
}

const Neither = "neither"

type Observation struct {
	Watch
	Evidence []Evidence `json:"evidence"`
}

type Direction struct {
	Phenomenon   refs.Ref      `json:"phenomenon"`
	Explanations []Explanation `json:"explanations"`
	Observations []Observation `json:"observations"`
	Gaps         []string      `json:"gaps"`
	NextTest     NextTest      `json:"next_test"`
	StopWhen     string        `json:"stop_when"`
	Searched     []RefOrText   `json:"searched"`
	Origin
}

type DirectionRequest struct {
	Head
	Plan
}

func (s *Store) SaveDirection(study refs.Study, by refs.Actor, q DirectionRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "direction", q, func(r *Reader) (any, error) {
		return r.Direct(q.Plan, q.name("direction"), q.BaseVersion)
	})
}

func (p Plan) check() error {
	seen := map[string]bool{}
	for _, o := range p.Observations {
		if blank(o.ID) || blank(o.Text) || seen[o.ID] || !one(o.Measurable, "yes", "no", "pending") {
			return invalid("observations")
		}
		seen[o.ID] = true
	}
	named := map[string]bool{Neither: true}
	for _, e := range p.Explanations {
		if blank(e.ID) || blank(e.Text) || named[e.ID] {
			return invalid("explanations")
		}
		named[e.ID] = true
		about := map[string]bool{}
		for _, x := range e.Predictions {
			if !seen[x.Observation] || about[x.Observation] || !one(x.Expected, "+", "-", "0", "?") {
				return invalid("predictions")
			}
			about[x.Observation] = true
		}
	}
	if len(p.Explanations) == 0 {
		return invalid("explanations")
	}
	for _, id := range p.NextTest.Observations {
		if !seen[id] {
			return invalid("next_test")
		}
	}
	if blank(p.StopWhen) {
		return invalid("stop_when")
	}
	return nil
}

// question is what a judgment about an observation answered. The order of the
// explanations, what they cite and what comes next are no part of it.
type question struct {
	phenomenon   Phenomenon
	observation  string
	explanations map[string][3]string // text, mechanism and prediction
}

func (d Direction) question(p Phenomenon, w Watch) question {
	q := question{p, w.Text, map[string][3]string{}}
	for _, e := range d.Explanations {
		expected := "?"
		for _, x := range e.Predictions {
			if x.Observation == w.ID {
				expected = x.Expected
			}
		}
		q.explanations[e.ID] = [3]string{e.Text, e.Mechanism, expected}
	}
	return q
}

// Direct checks a plan and makes the next version of the direction from it.
// Evidence stays with an observation as long as it answers the same question.
// The decision behind it is kept in any case.
func (r *Reader) Direct(p Plan, id string, base int) (Direction, error) {
	d := Direction{Phenomenon: p.Phenomenon, Explanations: p.Explanations, Observations: []Observation{}, Gaps: p.Gaps,
		NextTest: p.NextTest, StopWhen: p.StopWhen, Searched: p.Searched}
	if err := p.check(); err != nil {
		return d, err
	}
	start, err := load[Start](r, "start", p.Phenomenon)
	if err != nil {
		return d, err
	}
	if start.Phenomenon == nil || start.Phenomenon.State != Complete || blank(start.Phenomenon.Observation) {
		return d, refuse("phenomenon_incomplete")
	}
	clues := 0
	for _, e := range p.Explanations {
		for _, c := range slices.Concat(e.Support, e.Against) {
			if !one(c.Ref.Kind, "claim", "passage", "run") {
				return d, invalid("support")
			}
			if _, err := r.Resolve(c.Ref); err != nil {
				return d, err
			}
			clues++
		}
	}
	for _, x := range p.Searched {
		if x.Ref == nil && blank(x.Text) || x.Ref != nil && x.Ref.Kind != "search" {
			return d, invalid("searched")
		}
		if x.Ref != nil {
			if _, err := r.Resolve(*x.Ref); err != nil {
				return d, err
			}
		}
	}
	if clues == 0 && len(p.Searched) == 0 {
		return d, refuse("searched_missing")
	}
	var old Direction
	var was Phenomenon
	if base > 0 {
		o, err := r.Version("direction", id, base)
		if err != nil {
			return d, err
		}
		if old, err = refs.Read[Direction](o); err != nil {
			return d, err
		}
		seen, err := load[Start](r, "start", old.Phenomenon)
		if err != nil {
			return d, err
		}
		was = *seen.Phenomenon
	}
	for _, w := range p.Observations {
		o := Observation{Watch: w, Evidence: []Evidence{}}
		i := slices.IndexFunc(old.Observations, func(x Observation) bool { return x.ID == w.ID })
		if i >= 0 && reflect.DeepEqual(old.question(was, old.Observations[i].Watch), d.question(*start.Phenomenon, w)) {
			o.Evidence = old.Observations[i].Evidence
		}
		d.Observations = append(d.Observations, o)
	}
	return d, nil
}

func (d Direction) explanation(id string) string {
	for _, e := range d.Explanations {
		if e.ID == id {
			return e.Text
		}
	}
	return ""
}

type EvidenceRequest struct {
	Head
	Observation string `json:"observation"`
	Cite
	Favors string `json:"favors"`
	Reason string `json:"reason"`
}

// judgment is the value of the decision behind a piece of evidence.
type judgment struct {
	Observation string   `json:"observation"`
	Finding     refs.Ref `json:"finding"`
	Favors      string   `json:"favors"`
}

// AddEvidence records which explanation a finding speaks for. This is a
// judgment of the researcher, so it comes with a decision.
func (s *Store) AddEvidence(study refs.Study, by refs.Actor, q EvidenceRequest) (refs.Object, error) {
	r, err := s.write(study, by, q.RequestID, "direction_evidence", q, func(r *Reader, tx *refs.Tx) error {
		o, err := r.Latest("direction", q.ID)
		if err != nil {
			return err
		}
		if o.Ref.Version != q.BaseVersion {
			return &refs.Stale{Latest: o}
		}
		d, err := refs.Read[Direction](o)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(d.Observations, func(x Observation) bool { return x.ID == q.Observation })
		if i < 0 {
			return invalid("observation")
		}
		if q.Favors != Neither && d.explanation(q.Favors) == "" {
			return invalid("favors")
		}
		if v, err := r.finding(q.Cite); err != nil {
			return err
		} else if !v.OK {
			return refuse(v.Reasons...)
		}
		value, err := json.Marshal(judgment{q.Observation, q.Ref, q.Favors})
		if err != nil {
			return err
		}
		decision, err := r.decide(tx, refs.Decision{Kind: "review", Target: o.Ref, Value: value, Basis: []refs.Ref{q.Ref}, Reason: q.Reason}, func(old json.RawMessage) bool {
			var x judgment
			return fs.Decode(old, &x) == nil && x.Observation == q.Observation && x.Finding == q.Ref
		})
		if err != nil {
			return err
		}
		// A new judgment of the same finding replaces the old one.
		list := slices.DeleteFunc(d.Observations[i].Evidence, func(e Evidence) bool { return e.Ref == q.Ref })
		d.Observations[i].Evidence = append(list, Evidence{q.Cite, q.Favors, decision})
		_, err = tx.Put("direction", q.ID, q.BaseVersion, d)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return r.Outputs[0], nil
}

// finding admits a claim or a run as evidence between explanations.
func (r *Reader) finding(c Cite) (Verdict, error) {
	switch c.Ref.Kind {
	case "claim":
		return r.Admissible(c.Ref, "support", c.Parts)
	case "run":
		// The resolver of runs refuses one that is quarantined or was changed.
		if _, err := r.Resolve(c.Ref); err != nil {
			return Verdict{Reasons: []string{"run_unavailable"}}, nil
		}
		return Verdict{OK: true}, nil
	}
	return Verdict{}, refs.ErrKind
}

// Theories of an observation, from the predictions of the explanations.
const (
	Distinguishes = "distinguishes"
	Shared        = "shared"
	Unknown       = "unknown"
)

// Outlook is what can be said about a direction now. Nothing here is a result.
type Outlook struct {
	Theory    map[string]string `json:"theory"`
	Competing bool              `json:"competing"`
	// Supported lists the explanations that usable evidence speaks for.
	Supported []string `json:"supported"`
	// Undecided holds while no evidence can tell the explanations apart.
	Undecided bool     `json:"undecided"`
	NextTest  []string `json:"next_test"`
	// Unusable lists what an explanation cites but may not rest on now.
	Unusable []Unusable `json:"unusable"`
	// Evidence says of every piece of evidence whether it still counts, in the
	// order of the observations. What the researcher decided stays as it was.
	Evidence []Standing `json:"evidence"`
}

type Standing struct {
	Observation string   `json:"observation"`
	Ref         refs.Ref `json:"ref"`
	OK          bool     `json:"ok"`
	Reasons     []string `json:"reasons"`
}

type Unusable struct {
	Explanation string   `json:"explanation"`
	Ref         refs.Ref `json:"ref"`
	Reasons     []string `json:"reasons"`
}

// theory compares every explanation. A missing prediction is an unknown one.
func (d Direction) theory(id string) string {
	seen := map[string]bool{}
	for _, e := range d.Explanations {
		i := slices.IndexFunc(e.Predictions, func(p Prediction) bool { return p.Observation == id })
		if i < 0 || e.Predictions[i].Expected == "?" {
			return Unknown
		}
		seen[e.Predictions[i].Expected] = true
	}
	switch len(seen) {
	case 0:
		return Unknown
	case 1:
		return Shared
	}
	return Distinguishes
}

func (r *Reader) Outlook(d Direction) (Outlook, error) {
	out := Outlook{Theory: map[string]string{}, Competing: len(d.Explanations) > 1, Supported: []string{}, NextTest: []string{}, Unusable: []Unusable{}, Evidence: []Standing{}}
	for _, e := range d.Explanations {
		for _, c := range slices.Concat(e.Support, e.Against) {
			judge := r.finding
			if c.Ref.Kind == "passage" {
				judge = func(c Cite) (Verdict, error) { return r.Admissible(c.Ref, "support", c.Parts) }
			}
			v, err := judge(c)
			if err != nil {
				return out, err
			}
			if !v.OK {
				out.Unusable = append(out.Unusable, Unusable{e.ID, c.Ref, v.Reasons})
			}
		}
	}
	measurable := map[string]bool{}
	for _, o := range d.Observations {
		out.Theory[o.ID] = d.theory(o.ID)
		measurable[o.ID] = o.Measurable == "yes"
		for _, e := range o.Evidence {
			v, err := r.finding(e.Cite)
			if err != nil {
				return out, err
			}
			out.Evidence = append(out.Evidence, Standing{o.ID, e.Ref, v.OK, v.Reasons})
			if out.Theory[o.ID] == Distinguishes && v.OK && e.Favors != Neither && !slices.Contains(out.Supported, e.Favors) {
				out.Supported = append(out.Supported, e.Favors)
			}
		}
	}
	out.Undecided = out.Competing && len(out.Supported) == 0
	points := d.NextTest.Observations
	if !slices.ContainsFunc(points, func(id string) bool { return out.Theory[id] == Distinguishes }) {
		out.NextTest = append(out.NextTest, "cannot_distinguish")
	}
	if slices.ContainsFunc(points, func(id string) bool { return !measurable[id] }) {
		out.NextTest = append(out.NextTest, "measure_first")
	}
	return out, nil
}
