package coding

import (
	"math/big"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// pairing is what the researcher and an assistant say about one item. The
// proposal is the one that was opened last.
type pairing struct {
	item       string
	record     string
	state      *State
	suggestion refs.Ref
	proposal   *Proposal
}

// pairs reads the proposals of labels under a definition. Those that nobody
// opened come back closed.
func (r *Reader) pairs(p place, definition refs.Ref) (list []pairing, closed []Card, err error) {
	at := map[string]*pairing{}
	closed = []Card{}
	err = r.suggestions(func(ref refs.Ref, x Suggestion) error {
		if x.Tool != SuggestLabel || x.Dataset != p.frame.Dataset || x.Definition != definition {
			return nil
		}
		for _, item := range x.Items {
			if p.set != nil && !p.set.has(item) {
				continue
			}
			if !p.log.seen(ref, item) {
				closed = append(closed, withheld(ref, item))
				continue
			}
			order := p.log.opened[item]
			if old := at[item]; old != nil && slices.Index(order, old.suggestion) > slices.Index(order, ref) {
				continue
			}
			c, _, err := r.card(ref, x, item, func(string) bool { return true })
			if err != nil {
				return err
			}
			at[item] = &pairing{item, p.frame.at[item].Record, p.log.State(item, definition), ref, c.Proposal}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	order := []string{}
	if p.set != nil {
		order = p.set.order()
	} else {
		for _, x := range p.frame.Items {
			order = append(order, x.ID)
		}
	}
	for _, item := range order {
		if at[item] != nil {
			list = append(list, *at[item])
		}
	}
	return list, closed, nil
}

// Class are the cases where the researcher and the assistant said the same two
// things for the same kind of reason. Labels are null where the researcher
// could not tell.
type Class struct {
	Researcher []string `json:"researcher"`
	Assistant  []string `json:"assistant"`
	ReasonCode string   `json:"reason_code"`
	Agree      bool     `json:"agree"`
	Cases      []Paired `json:"cases"`
}

// Paired has what a judgment about the case has to name.
type Paired struct {
	Item       string   `json:"item"`
	Prev       int      `json:"prev"`
	Researcher string   `json:"researcher_reason"`
	Assistant  string   `json:"assistant_reason"`
	Suggestion refs.Ref `json:"suggestion"`
}

type Disagreements struct {
	Set        refs.Ref `json:"set"`
	Definition refs.Ref `json:"definition"`
	Classes    []Class  `json:"classes"`
	Withheld   []Card   `json:"withheld"`
	// Waiting are cases that were judged but whose group is not finished.
	Waiting []string `json:"waiting"`
}

// Disagreements sorts the judged cases of a set by what was said about them and
// why. The same labels for another kind of reason are another class.
func (r *Reader) Disagreements(set, definition refs.Ref) (Disagreements, error) {
	out := Disagreements{Set: set, Definition: definition, Classes: []Class{}, Waiting: []string{}}
	d, err := r.usable(set)
	if err != nil {
		return out, err
	}
	progress, err := r.progress(d, definition)
	if err != nil {
		return out, err
	}
	list, closed, err := r.pairs(place{frame: d.frame, log: d.log, set: d}, definition)
	if err != nil {
		return out, err
	}
	out.Withheld = closed
	open := progress.reviewable()
	for _, p := range list {
		if !p.state.judged() {
			continue
		}
		if !open(p.item) {
			out.Waiting = append(out.Waiting, p.item)
			continue
		}
		c := Class{Assistant: Labels(p.proposal.Labels).IDs(), ReasonCode: p.state.ReasonCode, Cases: []Paired{}}
		if p.state.Status == Labelled {
			c.Researcher = p.state.Labels.IDs()
		}
		c.Agree = c.Researcher != nil && slices.Equal(c.Researcher, c.Assistant)
		i := slices.IndexFunc(out.Classes, func(x Class) bool {
			return (x.Researcher == nil) == (c.Researcher == nil) && slices.Equal(x.Researcher, c.Researcher) &&
				slices.Equal(x.Assistant, c.Assistant) && x.ReasonCode == c.ReasonCode
		})
		if i < 0 {
			i, out.Classes = len(out.Classes), append(out.Classes, c)
		}
		out.Classes[i].Cases = append(out.Classes[i].Cases, Paired{p.item, p.state.Seq, p.state.Reason, p.proposal.Reason, p.suggestion})
	}
	return out, nil
}

// reviewable says which cases are to be discussed now.
func (p *Progress) reviewable() func(string) bool {
	return func(item string) bool {
		switch p.Review {
		case OneByOne:
			return true
		case AfterAll:
			return p.Remaining == 0
		}
		return slices.ContainsFunc(p.Groups, func(g Group) bool { return g.Done && slices.Contains(g.Items, item) })
	}
}

// Conflict is a case where the assistant was sure and the researcher says
// something else.
type Conflict struct {
	Item       string   `json:"item"`
	Confidence string   `json:"confidence"`
	Researcher []string `json:"researcher"`
	Assistant  []string `json:"assistant"`
	Suggestion refs.Ref `json:"suggestion"`
}

type Rate struct {
	N       int `json:"n"`
	Correct int `json:"correct"`
}

// Comparison keeps the cases that the definition shows as examples apart from
// all others. The assistant has read those, so to get them right proves little,
// and one number for both would hide it.
type Comparison struct {
	Definition   refs.Ref   `json:"definition"`
	Threshold    string     `json:"threshold"`
	Conflicts    []Conflict `json:"conflicts"`
	Used         Rate       `json:"used_in_definition"`
	Unused       Rate       `json:"not_used_in_definition"`
	Undetermined []string   `json:"undetermined"`
	NotCovered   []string   `json:"not_covered"` // opened, but not judged
	Withheld     []Card     `json:"withheld"`
}

// Compare compares the opened proposals with the judgments of the researcher
// under one version of a definition.
func (r *Reader) Compare(dataset refs.Ref, set *refs.Ref, definition refs.Ref, threshold string) (Comparison, error) {
	out := Comparison{Definition: definition, Threshold: threshold, Conflicts: []Conflict{}, Undetermined: []string{}, NotCovered: []string{}}
	if !share.MatchString(threshold) {
		return out, invalid("threshold")
	}
	least, _ := new(big.Rat).SetString(threshold)
	p, err := r.place(dataset, set)
	if err != nil {
		return out, err
	}
	if _, err = r.Definition(definition); err != nil {
		return out, err
	}
	_, all, err := versions[Definition](r, "definition", definition.ID)
	if err != nil {
		return out, err
	}
	example := map[string]bool{}
	for _, d := range all[:definition.Version] {
		for _, e := range d.Examples {
			example[e.Record] = true
		}
	}
	list, closed, err := r.pairs(p, definition)
	if err != nil {
		return out, err
	}
	out.Withheld = closed
	for _, x := range list {
		if !x.state.judged() {
			out.NotCovered = append(out.NotCovered, x.item)
			continue
		}
		if x.state.Status == Undetermined {
			out.Undetermined = append(out.Undetermined, x.item)
			continue
		}
		mine, other := x.state.Labels.IDs(), Labels(x.proposal.Labels).IDs()
		rate := &out.Unused
		if example[x.record] {
			rate = &out.Used
		}
		rate.N++
		if slices.Equal(mine, other) {
			rate.Correct++
		} else if sure, _ := new(big.Rat).SetString(x.proposal.Confidence); sure.Cmp(least) >= 0 {
			out.Conflicts = append(out.Conflicts, Conflict{x.item, x.proposal.Confidence, mine, other, x.suggestion})
		}
	}
	return out, nil
}
