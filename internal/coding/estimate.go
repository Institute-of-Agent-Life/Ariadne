package coding

import (
	"fmt"
	"math/big"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Estimate is a share of all items that could have been drawn, or the reasons
// why there is none. Low and High are what undetermined cases leave open, and
// without such cases both are the value.
type Estimate struct {
	Value   *string  `json:"value"`
	Low     *string  `json:"low"`
	High    *string  `json:"high"`
	Reasons []string `json:"reasons"`
	Missing []string `json:"missing"` // strata of which nothing is known
	Cases   int      `json:"cases"`   // that count
	// Aside are the cases that were not drawn by chance or are not independent
	// any more, with the reason.
	Aside []Exclusion `json:"aside"`
	Scope string      `json:"scope"`
}

// Outcomes of a case, beside undetermined.
const (
	Yes     = "yes"
	No      = "no"
	Outside = "out_of_validity" // the question does not apply to it
)

// Estimate weighs the cases of an opened set by how likely each was drawn. The
// outcome of a case that nobody has judged is empty.
func (r *Reader) Estimate(set refs.Ref, outcome func(item string) string) (Estimate, error) {
	d, err := r.usable(set)
	if err != nil {
		return Estimate{}, err
	}
	detail, err := r.details(d)
	if err != nil {
		return Estimate{}, err
	}
	return d.estimate(outcome, detail.Withheld), nil
}

// Share estimates how many of the items have a label.
func (r *Reader) Share(set, definition refs.Ref, label string) (Estimate, error) {
	d, err := r.Definition(definition)
	if err != nil {
		return Estimate{}, err
	}
	if !slices.ContainsFunc(d.Labels, func(l Label) bool { return l.ID == label }) {
		return Estimate{}, invalid("label")
	}
	s, err := r.usable(set)
	if err != nil {
		return Estimate{}, err
	}
	return r.Estimate(set, func(item string) string {
		x := s.log.State(item, definition)
		switch {
		case len(d.judgeable(s.frame.at[item])) > 0:
			return Outside
		case !x.judged():
			return ""
		case x.Status == Undetermined:
			return Undetermined
		case slices.Contains(x.Labels.IDs(), label):
			return Yes
		}
		return No
	})
}

func (d *drawn) estimate(outcome func(string) string, hidden bool) Estimate {
	out := Estimate{Reasons: []string{}, Missing: []string{}, Aside: []Exclusion{}, Scope: "只代表抽样框"}
	known, open := map[string]int{}, []string{}
	low, high, all := new(big.Rat), new(big.Rat), new(big.Rat)
	for _, c := range d.Items {
		if c.Prob == "" {
			out.Aside = append(out.Aside, Exclusion{Item: c.Item, Reason: c.Via})
			continue
		}
		if d.burned[c.Item] {
			out.Aside = append(out.Aside, Exclusion{Item: c.Item, Reason: Burned})
			continue
		}
		known[c.Stratum]++
		result := outcome(c.Item)
		if result == Outside {
			out.Aside = append(out.Aside, Exclusion{Item: c.Item, Reason: Outside})
			continue
		}
		out.Cases++
		weight, _ := new(big.Rat).SetString(c.Prob)
		weight.Inv(weight)
		all.Add(all, weight)
		switch result {
		case Yes:
			low.Add(low, weight)
			high.Add(high, weight)
		case No:
		case Undetermined:
			high.Add(high, weight)
		default:
			open = append(open, c.Item)
		}
	}
	for _, s := range d.Strata {
		lost := slices.ContainsFunc(d.Items, func(c Chosen) bool { return c.Stratum == s.ID && d.burned[c.Item] })
		if s.Size > 0 && (s.N == 0 && d.RandomN == 0 || known[s.ID] == 0 && lost) {
			out.Missing = append(out.Missing, s.ID)
		}
	}
	if hidden {
		// Sizes, and what follows from them, would tell what another set holds.
		out.Reasons, out.Missing = append(out.Reasons, "other_set_closed"), []string{}
		return out
	}
	out.Scope = fmt.Sprintf("只代表抽样框的 %d 条，不含已排除的 %d 条", d.Eligible, len(d.Excluded))
	if out.Cases == 0 {
		out.Reasons = append(out.Reasons, "no_random_cases")
	}
	if len(out.Missing) > 0 {
		out.Reasons = append(out.Reasons, "strata_missing")
	}
	if len(open) > 0 {
		out.Reasons = append(out.Reasons, "not_judged")
	}
	if len(out.Reasons) > 0 {
		return out
	}
	a, b := low.Quo(low, all).RatString(), high.Quo(high, all).RatString()
	out.Low, out.High = &a, &b
	if a == b {
		out.Value = &a
	}
	return out
}

// Standings of a case as something to measure others by.
const (
	Independent = "independent"
	SeenBefore  = "seen"        // a suggestion about it, before it was judged
	Development = "development" // something was made from it
)

// Reference is the first judgment of a case after its set was opened. Later ones
// do not change it, since they can know what was measured.
type Reference struct {
	Item     string    `json:"item"`
	Standing string    `json:"standing"`
	Event    *refs.Ref `json:"event"` // nil if there is none
	Status   string    `json:"status"`
	Labels   Labels    `json:"labels"`
}

// References lists the cases of an opened set in the order of judging.
func (r *Reader) References(set, definition refs.Ref) ([]Reference, error) {
	d, err := r.usable(set)
	if err != nil {
		return nil, err
	}
	earlier, err := r.judgedBefore(d)
	if err != nil {
		return nil, err
	}
	out := []Reference{}
	for _, item := range d.order() {
		x := Reference{Item: item, Standing: Independent, Status: NotCovered}
		for _, e := range d.log.Events {
			var j Judgment
			if e.Seq <= d.opened || e.Type != JudgedEvent || e.Item != item || fs.Decode(e.Body, &j) != nil || j.Definition != definition {
				continue
			}
			ref, err := r.Event(e.ID)
			if err != nil {
				return nil, err
			}
			x.Event, x.Status, x.Labels = &ref, Labelled, j.Labels
			if j.Labels == nil {
				x.Status = Undetermined
			}
			if len(j.Seen) > 0 {
				x.Standing = SeenBefore
			}
			break
		}
		if d.set.Role != Check || d.burned[item] || earlier[d.frame.at[item].Record] {
			x.Standing = Development
		}
		out = append(out, x)
	}
	return out, nil
}

// judgedBefore finds the records that somebody judged before a set was opened,
// which nobody could be told then.
func (r *Reader) judgedBefore(d *drawn) (map[string]bool, error) {
	out := map[string]bool{}
	i := slices.IndexFunc(d.log.Events, func(e Event) bool { return e.Seq == d.opened })
	opened := d.log.Events[i].At
	err := r.eachLog(func(l *Log) error {
		for _, e := range l.Events {
			before := e.At.Before(opened)
			if l.Dataset.ID == d.log.Dataset.ID {
				before = e.Seq < d.opened
			}
			if e.Type != JudgedEvent || !before {
				continue
			}
			f, err := r.Frame(l.Dataset)
			if err != nil {
				return err
			}
			if x := f.at[e.Item]; x != nil {
				out[x.Record] = true
			}
		}
		return nil
	})
	return out, err
}
