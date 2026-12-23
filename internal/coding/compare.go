package coding

import (
	"math/big"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// pairing is what the researcher and an assistant say about one item. The
// proposal is the one that was opened last, or nil. Closed says that there is
// one that nobody opened.
type pairing struct {
	item       string
	record     string
	state      *State
	suggestion refs.Ref
	proposal   *Proposal
	closed     bool
}

// pairs puts the judgments and the proposals of labels under a definition side
// by side. It has each item that either of them is about under some version, so
// that one that has only half of a pair, or none under this version, is not
// lost. The proposals that nobody opened come back closed too.
func (r *Reader) pairs(p place, definition refs.Ref) (list []pairing, closed []Card, err error) {
	at := map[string]*pairing{}
	pair := func(item string) *pairing {
		if at[item] == nil && (p.set == nil || p.set.has(item)) {
			at[item] = &pairing{item: item, record: p.frame.at[item].Record, state: p.log.State(item, definition)}
		}
		return at[item]
	}
	for k, x := range p.log.states {
		if k.Definition.ID == definition.ID && x.judged() {
			pair(k.Item)
		}
	}
	closed = []Card{}
	err = r.suggestions(func(ref refs.Ref, x Suggestion) error {
		if x.Tool != SuggestLabel || x.Dataset != p.frame.Dataset || x.Definition.ID != definition.ID {
			return nil
		}
		for _, item := range x.Items {
			y := pair(item)
			if y == nil || x.Definition != definition {
				continue
			}
			c, _, err := r.card(p, ref, x, item, false)
			if err != nil {
				return err
			}
			if c.Withheld {
				closed, y.closed = append(closed, c), true
				continue
			}
			order := p.log.opened[item]
			if y.proposal == nil || slices.Index(order, y.suggestion) < slices.Index(order, ref) {
				y.suggestion, y.proposal = ref, c.Proposal
			}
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
	open, class := progress.reviewable(), map[string]int{}
	for _, p := range list {
		if p.proposal == nil || !p.state.judged() {
			continue
		}
		if !open[p.item] {
			out.Waiting = append(out.Waiting, p.item)
			continue
		}
		c := Class{Assistant: Labels(p.proposal.Labels).IDs(), ReasonCode: p.state.ReasonCode, Cases: []Paired{}}
		if p.state.Status == Labelled {
			c.Researcher = p.state.Labels.IDs()
		}
		c.Agree = c.Researcher != nil && slices.Equal(c.Researcher, c.Assistant)
		key := string(body(c))
		i, ok := class[key]
		if !ok {
			i, out.Classes = len(out.Classes), append(out.Classes, c)
			class[key] = i
		}
		out.Classes[i].Cases = append(out.Classes[i].Cases, Paired{p.item, p.state.Seq, p.state.Reason, p.proposal.Reason, p.suggestion})
	}
	return out, nil
}

// reviewable says which cases are to be discussed now.
func (p *Progress) reviewable() map[string]bool {
	out := map[string]bool{}
	for _, g := range p.Groups {
		for _, item := range g.Items {
			out[item] = p.Review == OneByOne || g.Done && (p.Review == PerGroup || p.Remaining == 0)
		}
	}
	return out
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
	// NotCovered are items without a judgment or without a proposal under this
	// version. Withheld are the proposals that nobody opened.
	NotCovered []string `json:"not_covered"`
	Withheld   []Card   `json:"withheld"`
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
		if !x.state.judged() || x.proposal == nil && !x.closed {
			out.NotCovered = append(out.NotCovered, x.item)
			continue
		}
		if x.proposal == nil {
			continue // Withheld has it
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
