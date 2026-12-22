package design

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const Unspecified = "unspecified"

// Signs are the possible results of an observation.
var Signs = []string{"+", "-", "0"}

// Prediction says what each mechanism expects of one observation, by the id of
// its model. ReportTerm names the estimate that answers it. An observation that
// was copied or computed from another column names that column as its source.
type Prediction struct {
	Observation string            `json:"observation"`
	Item        string            `json:"item"`
	Column      string            `json:"column"`
	Source      string            `json:"source,omitempty"`
	Measure     *refs.Ref         `json:"measure"`
	Occasion    string            `json:"occasion,omitempty"`
	ReportTerm  string            `json:"report_term"`
	Direction   string            `json:"direction"`
	Equivalence *[2]json.Number   `json:"equivalence"`
	Alpha       *json.Number      `json:"alpha"`
	Expected    map[string]string `json:"expected"`
}

func (p Prediction) label() string {
	if p.Item == "" && p.Measure != nil {
		return p.Measure.ID
	}
	return p.Item
}

func checkPredictions(list []Prediction, models []string) error {
	names, terms := []string{}, []string{}
	for _, p := range list {
		names, terms = append(names, p.Observation), append(terms, p.ReportTerm)
		at := "predictions." + p.Observation
		if !one(p.Direction, "two_sided", "positive", "negative", "zero") || len(p.Expected) != len(models) {
			return invalid(at)
		}
		for _, m := range models {
			if !one(p.Expected[m], "+", "-", "0", Unspecified) {
				return invalid(at + ".expected")
			}
		}
		if p.Alpha != nil && !share(*p.Alpha) {
			return invalid(at + ".alpha")
		}
		if p.Equivalence != nil && !interval(*p.Equivalence) || p.Direction == "zero" && p.Equivalence == nil {
			return invalid(at + ".equivalence")
		}
	}
	if !distinct(names) || !distinct(terms) {
		return invalid("predictions")
	}
	return nil
}

func interval(x [2]json.Number) bool {
	low, a := exact(x[0])
	high, b := exact(x[1])
	return a && b && low.Cmp(high) < 0
}

// observed is a prediction with what is known of its measure. Two observations
// that share a key are one measurement.
type observed struct {
	construct string
	keys      []string
}

func (x observed) known() bool { return len(x.keys) > 0 }

func (r *Reader) observed(list []Prediction) ([]observed, error) {
	out := []observed{}
	for _, p := range list {
		// Without a measure of the dictionary, the item stands for its construct.
		x := observed{construct: strings.TrimSpace(p.Item)}
		add := func(kind, value string) {
			if value = strings.ToLower(strings.Join(strings.Fields(value), " ")); value != "" {
				x.keys = append(x.keys, kind+":"+value)
			}
		}
		add("item", p.Item)
		add("column", p.Column)
		add("column", p.Source)
		if p.Measure != nil {
			c, err := r.causal()
			if err != nil {
				return nil, err
			}
			m, err := c.Measure(r.View, *p.Measure)
			if err != nil {
				return nil, err
			}
			x.construct = m.Construct
			for _, item := range m.Items {
				add("item", item)
			}
			add("column", m.Column)
			add("measure", p.Measure.ID)
		}
		out = append(out, x)
	}
	return out, nil
}

// Observation is one measurement after copies were put together. Results says
// what each possible result would mean.
type Observation struct {
	Members  []string          `json:"members"`
	Terms    []string          `json:"terms"`
	Kind     string            `json:"kind"`
	Expected map[string]string `json:"expected"`
	Results  map[string]string `json:"results"`

	rows []int
}

// Reading is what the predictions of a design can tell apart. Missing lists the
// conditions that are not met.
type Reading struct {
	Observations    []Observation `json:"observations"`
	Distinguishable bool          `json:"distinguishable"`
	Missing         []Note        `json:"missing"`
	Copies          []Note        `json:"copies"`
	// Unverified are pairs of measures whose data could not be compared.
	Unverified [][2]string `json:"unverified"`
}

// classify gives the kind of a prediction and the meaning of each result.
func classify(expected map[string]string) (string, map[string]string) {
	count, open := map[string]int{}, false
	for _, sign := range expected {
		if sign == Unspecified {
			open = true
		} else {
			count[sign]++
		}
	}
	kind := "shared"
	if len(count) > 1 {
		kind = "differs"
	} else if open {
		kind = "undetermined"
	}
	results := map[string]string{}
	for _, sign := range Signs {
		switch {
		case open:
			results[sign] = "undetermined"
		case count[sign] == 0:
			results[sign] = "supports_neither"
		case count[sign] == 1:
			results[sign] = "distinguishes"
		default:
			results[sign] = "compatible_with_both"
		}
	}
	return kind, results
}

// Predictions reads the table of predictions of a design.
func (r *Reader) Predictions(d Design) (Reading, error) {
	out := Reading{Observations: []Observation{}, Copies: []Note{}, Unverified: [][2]string{}}
	seen, err := r.observed(d.Predictions)
	if err != nil {
		return out, err
	}
	same, err := r.copies(d.Predictions, seen, &out)
	if err != nil {
		return out, err
	}
	for i := range d.Predictions {
		if same[i] == i {
			out.Observations = append(out.Observations, merge(d.Predictions, same, i))
		}
	}
	slices.SortFunc(out.Observations, func(a, b Observation) int { return strings.Compare(a.Members[0], b.Members[0]) })
	for _, o := range out.Observations {
		if len(o.Members) > 1 {
			out.Copies = append(out.Copies, note("copied", strings.Join(o.Members, "、")))
		}
	}
	models, err := r.models(d.Mechanisms)
	if err != nil {
		return out, err
	}
	out.Missing = notes(missing(d, models, seen, out.Observations))
	out.Distinguishable = len(out.Missing) == 0
	return out, nil
}

// copies maps each observation to the first one that is the same measurement.
// Being the same carries over: a copy of a copy is one too.
func (r *Reader) copies(list []Prediction, seen []observed, out *Reading) ([]int, error) {
	same := make([]int, len(list))
	for i := range same {
		same[i] = i
	}
	for i := range list {
		for j := range i {
			equal := slices.ContainsFunc(seen[i].keys, func(k string) bool { return slices.Contains(seen[j].keys, k) })
			if !equal && list[i].Measure != nil && list[j].Measure != nil {
				state, err := r.store.Causal.Independent(r.View, *list[j].Measure, *list[i].Measure)
				if err != nil {
					return nil, err
				}
				if equal = state == "no"; state == "unknown" {
					out.Unverified = append(out.Unverified, [2]string{list[j].Observation, list[i].Observation})
				}
			}
			if a, b := same[i], same[j]; equal && a != b {
				for k := range same {
					if same[k] == max(a, b) {
						same[k] = min(a, b)
					}
				}
			}
		}
	}
	return same, nil
}

func merge(list []Prediction, same []int, first int) Observation {
	o := Observation{}
	for i := range list {
		if same[i] == first {
			o.rows = append(o.rows, i)
		}
	}
	slices.SortFunc(o.rows, func(a, b int) int { return strings.Compare(list[a].Observation, list[b].Observation) })
	o.Expected = maps.Clone(list[o.rows[0]].Expected)
	for _, i := range o.rows {
		o.Members, o.Terms = append(o.Members, list[i].Observation), append(o.Terms, list[i].ReportTerm)
		if !maps.Equal(list[i].Expected, o.Expected) {
			// One measurement cannot be expected to go two ways, and none is picked.
			for m := range o.Expected {
				o.Expected[m] = Unspecified
			}
		}
	}
	o.Kind, o.Results = classify(o.Expected)
	return o
}

func missing(d Design, models []Model, seen []observed, list []Observation) []string {
	out := []string{}
	differs, own, apart := false, false, false
	for _, o := range list {
		if o.Kind == "differs" {
			differs = true
			own = own || seen[o.rows[0]].known()
		}
	}
	if !differs {
		out = append(out, "no_differing_observation")
	} else if !own {
		out = append(out, "no_own_measure")
	}
	// A question asked for two constructs belongs to neither of them.
	of := func(construct string) (rows []int) {
		for i, o := range list {
			if construct != "" && !slices.ContainsFunc(o.rows, func(k int) bool { return !seen[k].known() || seen[k].construct != construct }) {
				rows = append(rows, i)
			}
		}
		return rows
	}
	separate := len(models) > 1
	for i, a := range models {
		for _, b := range models[:i] {
			separate = separate && a.Mediator != b.Mediator && len(of(a.Mediator)) > 0 && len(of(b.Mediator)) > 0
			apart = apart || occasions(d, list, of(a.Mediator), of(b.Mediator))
		}
	}
	if !separate {
		out = append(out, "mediators_share_items")
	}
	if d.Discriminant != "pass" {
		out = append(out, "discriminant_not_passed")
	}
	if !apart && !slices.ContainsFunc(d.Factors, func(f Factor) bool { return f.Kind == Manipulated }) {
		out = append(out, "single_correlation")
	}
	return out
}

// occasions reports whether two mediators are measured at different times.
func occasions(d Design, list []Observation, a, b []int) bool {
	at := func(rows []int) (out []string) {
		for _, i := range rows {
			for _, k := range list[i].rows {
				out = append(out, d.Predictions[k].Occasion)
			}
		}
		return out
	}
	x, y := at(a), at(b)
	return len(x) > 0 && len(y) > 0 && !slices.Contains(x, "") && !slices.Contains(y, "") &&
		!slices.ContainsFunc(x, func(s string) bool { return slices.Contains(y, s) })
}

// Judge names the mechanism whose predictions fit the signs of all observations
// that differ, and nothing when none or several fit.
func (r Reading) Judge(signs map[string]string) string {
	fits := map[string]bool{}
	for _, o := range r.Observations {
		if o.Kind != "differs" {
			continue
		}
		for m, sign := range o.Expected {
			if _, ok := fits[m]; !ok {
				fits[m] = true
			}
			fits[m] = fits[m] && slices.Contains(Signs, sign) && signs[o.Members[0]] == sign
		}
	}
	found := ""
	for m, ok := range fits {
		if ok && found != "" {
			return ""
		}
		if ok {
			found = m
		}
	}
	return found
}

// Condition says whether simulated data of a condition still told the
// mechanisms apart, by the worst of them.
type Condition struct {
	Condition string `json:"condition"`
	Threshold string `json:"threshold"`
	Text      string `json:"text"`
}

func conditions(cells []SimCell) []Condition {
	out := []Condition{}
	rank := []string{"above", "undecided", "below"}
	for _, c := range cells {
		i := slices.IndexFunc(out, func(x Condition) bool { return x.Condition == c.Condition })
		if i < 0 {
			i, out = len(out), append(out, Condition{c.Condition, "above", ""})
		}
		if slices.Index(rank, c.Threshold) > slices.Index(rank, out[i].Threshold) {
			out[i].Threshold, out[i].Text = c.Threshold, texts[c.Threshold]
		}
	}
	return out
}
