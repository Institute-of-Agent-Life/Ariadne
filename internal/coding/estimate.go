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
	Isolated bool `json:"time_isolated"` // whether the set still is

	Value   *string  `json:"value"`
	Low     *string  `json:"low"`
	High    *string  `json:"high"`
	Reasons []string `json:"reasons"`
	Missing []string `json:"missing"` // strata of which nothing is known, or of a part that nothing could be drawn from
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
	known, err := r.developed(d)
	return d.estimate(outcome, known, detail.Withheld), err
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
		case len(d.Judgeable(s.frame.at[item])) > 0:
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

func (d *drawn) estimate(outcome func(string) string, known map[string]string, hidden bool) Estimate {
	out := Estimate{Isolated: d.isolated, Reasons: []string{}, Missing: []string{}, Aside: []Exclusion{}, Scope: "只代表抽样框"}
	left, lost, open := map[string]bool{}, map[string]bool{}, []string{}
	low, high, all := new(big.Rat), new(big.Rat), new(big.Rat)
	for _, c := range d.Items {
		if c.Prob == "" {
			out.Aside = append(out.Aside, Exclusion{Item: c.Item, Reason: c.Via})
			continue
		}
		result, why := outcome(c.Item), known[c.Item]
		if why == "" && result == Outside {
			why = Outside
		}
		if result != Outside { // what it does not apply to says nothing of its stratum, lost or not
			left[c.Stratum], lost[c.Stratum] = left[c.Stratum] || why == "", lost[c.Stratum] || why != ""
		}
		if why != "" {
			out.Aside = append(out.Aside, Exclusion{Item: c.Item, Reason: why})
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
		if !d.covered(s) || lost[s.ID] && !left[s.ID] {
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
	if _, err = r.Definition(definition); err != nil {
		return nil, err
	}
	known, err := r.developed(d)
	if err != nil {
		return nil, err
	}
	out := []Reference{}
	for _, item := range d.order() {
		x := Reference{Item: item, Standing: Independent, Status: NotCovered}
		for _, i := range d.log.about[Key{item, definition}] {
			var j Judgment
			e := d.log.Events[i]
			if e.Seq <= d.opened || e.Type != JudgedEvent {
				continue
			}
			if err = fs.Decode(e.Body, &j); err != nil {
				return nil, err
			}
			ref := d.log.ref(e)
			x.Event, x.Status, x.Labels = &ref, Labelled, j.Labels
			if j.Labels == nil {
				x.Status = Undetermined
			}
			if len(j.Seen) > 0 {
				x.Standing = SeenBefore
			}
			break
		}
		if d.set.Role != Check || known[item] != "" {
			x.Standing = Development
		}
		out = append(out, x)
	}
	return out, nil
}

// developed finds the cases of a check set that development knows, and why: the
// set lost them, or somebody judged their records before it was opened, which
// nobody could be told then.
func (r *Reader) developed(d *drawn) (map[string]string, error) {
	out, early := map[string]string{}, map[string]bool{}
	if d.set.Role != Check {
		return out, nil
	}
	err := r.eachLog(func(l *Log) error {
		f, err := r.Frame(l.Dataset)
		if err != nil {
			return err
		}
		for _, e := range l.Events {
			if x := f.at[e.Item]; x != nil && e.Type == JudgedEvent && e.Seq <= d.before[l.Dataset.ID] {
				early[x.Record] = true
			}
		}
		return nil
	})
	for _, c := range d.Items {
		if d.burned[c.Item] {
			out[c.Item] = Burned
		} else if early[d.frame.at[c.Item].Record] {
			out[c.Item] = Development
		}
	}
	return out, err
}
