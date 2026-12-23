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

// SignRule says how an estimate becomes a sign: the term of the report, the side
// and level of its test, and the bounds within which it counts as zero.
type SignRule struct {
	ReportTerm  string          `json:"report_term"`
	Direction   string          `json:"direction"`
	Equivalence *[2]json.Number `json:"equivalence"`
	Alpha       *json.Number    `json:"alpha"`
}

func (p Prediction) rule() SignRule {
	return SignRule{p.ReportTerm, p.Direction, p.Equivalence, p.Alpha}
}

// sorts reports whether the rule can give every sign that is expected. A test of
// one side never gives the other.
func (r SignRule) sorts(expected map[string]string) bool {
	gives := map[string]bool{Unspecified: true, "+": r.Direction != "negative", "-": r.Direction != "positive", "0": r.Equivalence != nil}
	for _, sign := range expected {
		if !gives[sign] {
			return false
		}
	}
	return !blank(r.ReportTerm) && r.Alpha != nil
}

// alike compares two rules apart from their terms.
func (r SignRule) alike(o SignRule) bool {
	same := func(a, b *json.Number) bool {
		if a == nil || b == nil {
			return a == b
		}
		x, _ := exact(*a)
		y, _ := exact(*b)
		return x.Cmp(y) == 0
	}
	if r.Direction != o.Direction || !same(r.Alpha, o.Alpha) || (r.Equivalence == nil) != (o.Equivalence == nil) {
		return false
	}
	return r.Equivalence == nil || same(&r.Equivalence[0], &o.Equivalence[0]) && same(&r.Equivalence[1], &o.Equivalence[1])
}

// observed is a prediction with what is known of its measure. Two observations
// that share a key are one measurement. Asks is what the measure itself asks.
type observed struct {
	construct string
	keys      []string
	asks      []string
}

func (x observed) known() bool { return len(x.keys) > 0 }

func (r *Reader) observed(list []Prediction) ([]observed, error) {
	out := []observed{}
	for _, p := range list {
		// Without a measure of the dictionary, the item stands for its construct.
		x := observed{construct: strings.TrimSpace(p.Item)}
		add := func(kind, value string) {
			if value = plain(value); value != "" {
				x.keys = append(x.keys, kind+":"+value)
			}
		}
		x.asks = Measure{Items: []string{p.Item}, Column: p.Column}.asks()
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
			x.construct, x.asks = m.Construct, m.asks()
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

// asks names the questions of a measure, or the column of one that asks none.
func (m Measure) asks() []string {
	out := []string{}
	for _, item := range m.Items {
		if item = plain(item); item != "" {
			out = append(out, "item:"+item)
		}
	}
	if column := plain(m.Column); len(out) == 0 && column != "" {
		out = append(out, "column:"+column)
	}
	return out
}

// Observation is one measurement after copies were put together. It goes by the
// first of its members, whose rule is the only one that judges it. Results says
// what each possible result would mean.
type Observation struct {
	Members  []string          `json:"members"`
	Rule     SignRule          `json:"rule"`
	Kind     string            `json:"kind"`
	Expected map[string]string `json:"expected"`
	Results  map[string]string `json:"results"`

	rows []int
}

// Reading is what the predictions of a design can tell apart, and the only
// place that decides it. Missing lists the conditions that are not met.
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
	layout, err := r.layout(d.Plan)
	if err != nil {
		return out, err
	}
	out.Missing = missing(d, layout, models, seen, out.Observations)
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
	o.Expected, o.Rule = maps.Clone(list[o.rows[0]].Expected), list[o.rows[0]].rule()
	for _, i := range o.rows {
		o.Members = append(o.Members, list[i].Observation)
		if !maps.Equal(list[i].Expected, o.Expected) || !list[i].rule().alike(o.Rule) {
			// One measurement cannot be expected to go two ways nor be judged in two,
			// and none is picked.
			for m := range o.Expected {
				o.Expected[m] = Unspecified
			}
		}
	}
	o.Kind, o.Results = classify(o.Expected)
	return o
}

func missing(d Design, layout Layout, models []Model, seen []observed, list []Observation) []Note {
	out := []Note{}
	// A question asked for two constructs belongs to neither of them.
	of := func(construct string) (rows []int) {
		for i, o := range list {
			if !blank(construct) && !slices.ContainsFunc(o.rows, func(k int) bool { return !seen[k].known() || !alike(seen[k].construct, construct) }) {
				rows = append(rows, i)
			}
		}
		return rows
	}
	// Each condition has to hold for every pair of mechanisms.
	differs, own, separate, apart := len(models) > 1, true, len(models) > 1, true
	for i, a := range models {
		for j, b := range models[:i] {
			x, y := false, false
			for _, o := range list {
				if p, q := o.Expected[d.Mechanisms[i].ID], o.Expected[d.Mechanisms[j].ID]; p != q && p != Unspecified && q != Unspecified {
					x, y = true, y || seen[o.rows[0]].known()
				}
			}
			differs, own = differs && x, own && y
			separate = separate && !alike(a.Mediator, b.Mediator) && len(of(a.Mediator)) > 0 && len(of(b.Mediator)) > 0
			apart = apart && occasions(d, list, of(a.Mediator), of(b.Mediator))
		}
	}
	if !differs {
		out = append(out, note("no_differing_observation", ""))
	} else if !own {
		out = append(out, note("no_own_measure", ""))
	}
	for _, o := range list {
		if o.Kind == "differs" && !o.Rule.sorts(o.Expected) {
			out = append(out, note("rule_incomplete", o.Members[0]))
		}
	}
	if !separate {
		out = append(out, note("mediators_share_items", ""))
	}
	switch d.Discriminant {
	case "pass":
	case Elsewhere:
		out = append(out, note("discriminant_elsewhere", ""))
	default:
		out = append(out, note("discriminant_not_passed", ""))
	}
	// Without a comparison that changes one factor alone, only time can help.
	if len(layout.Remaining) == 0 && !apart {
		out = append(out, note("single_correlation", ""))
		for _, x := range layout.Unknown {
			out = append(out, note("material_unknown", strings.Join(x.Groups[:], "、")))
		}
	}
	return out
}

// occasions reports whether two mediators are measured at different times.
func occasions(d Design, list []Observation, a, b []int) bool {
	at := func(rows []int) (out []string) {
		for _, i := range rows {
			for _, k := range list[i].rows {
				out = append(out, plain(d.Predictions[k].Occasion))
			}
		}
		return out
	}
	x, y := at(a), at(b)
	return len(x) > 0 && len(y) > 0 && !slices.Contains(x, "") && !slices.Contains(y, "") &&
		!slices.ContainsFunc(x, func(s string) bool { return slices.Contains(y, s) })
}

// Judge names the mechanism whose predictions fit the signs of all observations
// that differ, and nothing when none or several fit. The signs go by the first
// member of each observation. A design that cannot tell the mechanisms apart
// names none, whatever the signs.
func (r Reading) Judge(signs map[string]string) string {
	if !r.Distinguishable {
		return ""
	}
	fits := map[string]bool{}
	for _, o := range r.Observations {
		if o.Kind != "differs" {
			continue
		}
		for m, sign := range o.Expected {
			if _, ok := fits[m]; !ok {
				fits[m] = true
			}
			// Every sign has to match. No result is what a mechanism left open.
			fits[m] = fits[m] && slices.Contains(Signs, sign) && sign == signs[o.Members[0]]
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
