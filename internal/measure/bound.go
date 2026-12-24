package measure

import (
	"math/big"
	"math/bits"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bounds"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// most is how many undetermined items can be tried out in every combination.
const most = 20

// What is said of bounds that are not the narrowest there are, or of none.
const (
	tooMany       = "未定项超过 20 个，只给不计约束的宽界"
	contradiction = "约束互相矛盾"
)

const Contradiction = "contradiction"

// Bounds are the ends between which a share can lie. Legal is the number of ways
// to label the undetermined items, which is no probability.
type Bounds struct {
	Low       *string      `json:"low"` // not reduced, like a share
	High      *string      `json:"high"`
	ScoreLow  *string      `json:"score_low"`
	ScoreHigh *string      `json:"score_high"`
	Unknown   int          `json:"unknown"`
	Legal     int          `json:"legal"`
	Wide      bool         `json:"wide"` // the constraints were not used
	Used      []Constraint `json:"used"`
	Note      string       `json:"note"`
}

// constraints lists those that are about what this result counts, and sets the
// others aside.
func (r *Result) constraints() []Constraint {
	h, out := r.parts.policy.Handling, []Constraint{}
	for _, c := range h.Constraints {
		if *h.Coding != r.Coding || *h.Definition != r.Definition || len(r.Score.Weights) != 1 || r.Score.Weights[0].Label != c.Label {
			r.Lapsed = append(r.Lapsed, c)
			continue
		}
		out = append(out, c)
	}
	return out
}

// known tells what an item is in this result: open to be one or the other, or
// already labelled. Any other item is not part of the question.
func (r *Result) known(item, label string) (open, yes, counts bool) {
	s := r.standing[item]
	switch {
	case s == nil:
		return false, false, false
	case s.status == coding.Undetermined:
		return true, false, true
	case s.status == coding.Labelled:
		return false, slices.Contains(s.labels, label), true
	}
	return false, false, false
}

// simple puts what is already labelled into a constraint, so that only
// undetermined items are left. None is left when it holds anyway, and wrong says
// that it cannot hold.
func (r *Result) simple(c Constraint) (out []bounds.Constraint, wrong bool) {
	fix := func(item string, yes bool) []bounds.Constraint {
		n := 0
		if yes {
			n = 1
		}
		return []bounds.Constraint{{Kind: coding.Fixed, Item: item, Value: &n}}
	}
	open, yes, counts := r.known(c.Item, c.Label)
	if c.Kind == coding.Fixed {
		if open {
			return fix(c.Item, *c.Value), false
		}
		return nil, counts && yes != *c.Value
	}
	openOther, yesOther, countsOther := r.known(c.Other, c.Label)
	switch {
	case !counts || !countsOther:
		return nil, false
	case open && openOther:
		return []bounds.Constraint{{Kind: c.Kind, Item: c.Item, Other: c.Other}}, false
	case !open && !openOther:
		return nil, c.Kind == coding.Equal && yes != yesOther || c.Kind == coding.Exclusive && yes && yesOther
	case openOther:
		c.Item, yesOther = c.Other, yes
	}
	if c.Kind == coding.Equal {
		return fix(c.Item, yesOther), false
	}
	if yesOther {
		return fix(c.Item, false), false
	}
	return nil, false
}

// bound finds the least and the greatest share of a unit. A constraint can reach
// into other units, so all items that are tied to one of this unit are tried.
func (r *Result) bound(row *Row, sum *big.Rat, constraints []Constraint) {
	if r.Score.Aggregate != Share {
		row.Reasons = append(row.Reasons, Unsupported)
		return
	}
	open, vars := [][]string{}, []string{}
	add := func(item string) bool {
		if slices.Contains(vars, item) {
			return false
		}
		vars = append(vars, item)
		return true
	}
	for _, e := range row.Entries {
		if e.Status != coding.Undetermined {
			continue
		}
		own := []string{}
		for _, id := range e.Items {
			if r.standing[id].status == coding.Undetermined {
				own = append(own, id)
				add(id)
			}
		}
		open = append(open, own)
	}
	b := &Bounds{Unknown: len(open), Used: []Constraint{}}
	row.Bounds = b
	ends := func(low, high int) {
		n := row.Denominator
		of := func(k int) (*big.Rat, *string) {
			x := new(big.Rat).Add(sum, big.NewRat(int64(k), 1))
			s := decimal(x) + "/" + big.NewInt(int64(n)).String()
			return x, &s
		}
		a, least := of(low)
		c, greatest := of(high)
		p, q := decimal(r.score(a, n)), decimal(r.score(c, n))
		if b.Low, b.High = least, greatest; r.Score.Direction == "-" {
			p, q = q, p
		}
		b.ScoreLow, b.ScoreHigh = &p, &q
	}

	rules, wrong := []bounds.Constraint{}, false
	taken := make([]bool, len(constraints))
	for again := true; again; {
		again = false
		for i, c := range constraints {
			if taken[i] || !slices.ContainsFunc(c.items(), func(id string) bool { return slices.Contains(vars, id) }) {
				continue
			}
			simple, no := r.simple(c)
			if taken[i] = true; len(simple) == 0 && !no {
				continue
			}
			again, wrong = true, wrong || no
			rules, b.Used = append(rules, simple...), append(b.Used, c)
			for _, x := range simple {
				if x.Other != "" {
					add(x.Item)
					add(x.Other)
				}
			}
		}
	}
	if len(vars) > most {
		if ends(0, len(open)); len(b.Used) > 0 {
			b.Used, b.Wide, b.Note = []Constraint{}, true, tooMany
		}
		return
	}
	low, high, legal := try(vars, open, rules)
	if b.Legal = legal; legal == 0 || wrong {
		b.Note = contradiction
		row.Reasons = append(row.Reasons, Contradiction)
		return
	}
	ends(low, high)
}

// try labels the items in every way that the rules allow, and counts how many
// objects then have one item with the label.
func try(vars []string, objects [][]string, rules []bounds.Constraint) (low, high, legal int) {
	bit := map[string]uint{}
	for i, id := range vars {
		bit[id] = 1 << i
	}
	masks := []uint{}
	single := uint(0) // most objects have one item, and need no loop
	for _, items := range objects {
		mask := uint(0)
		for _, id := range items {
			mask |= bit[id]
		}
		if len(items) == 1 && single&mask == 0 {
			single |= mask
			continue
		}
		masks = append(masks, mask)
	}
assignments:
	for v := uint(0); v < 1<<len(vars); v++ {
		for _, x := range rules {
			a, b := v&bit[x.Item] != 0, v&bit[x.Other] != 0
			if x.Kind == coding.Fixed && a != (*x.Value == 1) || x.Kind == coding.Equal && a != b || x.Kind == coding.Exclusive && a && b {
				continue assignments
			}
		}
		n := bits.OnesCount(v & single)
		for _, mask := range masks {
			if v&mask != 0 {
				n++
			}
		}
		if legal++; legal == 1 || n < low {
			low = n
		}
		high = max(high, n)
	}
	return low, high, legal
}

// Gap is the difference between the shares of two units, in points of percent, over
// every way to label the undetermined items.
type Gap struct {
	A       string          `json:"a"`
	B       string          `json:"b"`
	Outcome *bounds.Outcome `json:"outcome"` // nil when they were not tried out
	Low     *float64        `json:"min_pp"`
	High    *float64        `json:"max_pp"`
	Wide    bool            `json:"wide"`
	Used    []Constraint    `json:"used"`
	Unused  []Constraint    `json:"unused"` // about items of neither unit
	Note    string          `json:"note"`
	Notice  string          `json:"notice"`
}

// Difference compares two units of a measurement of a share. It names the items that
// are open, and those can be open because of what rules say.
func (s *Store) Difference(study refs.Study, by refs.Actor, measurement refs.Ref, a, b string) (*Gap, error) {
	r, err := s.result(study, measurement)
	if err != nil {
		return nil, err
	}
	out, items, err := r.difference(a, b)
	if no := s.noting(study, by, r.told(items)); no != nil {
		return nil, no
	}
	return out, err
}

// difference also gives the items that the answer says something about, and a refusal
// is an answer too.
func (r *Result) difference(a, b string) (_ *Gap, told []string, _ error) {
	if r.Score.Aggregate != Share {
		return nil, nil, refuse(Unsupported)
	}
	out := &Gap{A: a, B: b, Used: []Constraint{}, Unused: []Constraint{}}
	spec := bounds.Spec{Schema: "ariadne.bounds/v1", Synthetic: r.Dataset.Study.Synthetic}
	in := map[string]bool{}
	for _, unit := range []string{a, b} {
		i := slices.IndexFunc(r.Rows, func(x Row) bool { return x.Unit == unit })
		if i < 0 {
			return nil, told, refs.ErrNotFound
		}
		told = append(told, r.lone(r.Rows[i])...)
		g, err := r.group(&r.Rows[i])
		if err != nil {
			return nil, told, err
		}
		told = append(told, g.Unknown...)
		for _, id := range g.Unknown {
			in[id] = true
		}
		spec.Groups = append(spec.Groups, g)
	}
	rules, wrong := []bounds.Constraint{}, false
	for _, c := range r.constraints() {
		told = append(told, c.items()...) // that one is not listed says that its items are not open
		simple, no := r.simple(c)
		if slices.ContainsFunc(simple, func(x bounds.Constraint) bool { return !in[x.Item] || x.Other != "" && !in[x.Other] }) {
			out.Unused = append(out.Unused, c)
			continue
		}
		if wrong = wrong || no; no || len(simple) > 0 {
			out.Used = append(out.Used, c)
		}
		rules = append(rules, simple...)
	}
	if len(in) > most {
		low, high := wide(spec.Groups)
		out.Low, out.High, out.Used, out.Wide = &low, &high, []Constraint{}, len(rules) > 0
		if out.Wide {
			out.Note = tooMany
		}
		return out, told, nil
	}
	spec.Cases = []bounds.Case{{ID: "case", Constraints: rules}}
	x, err := bounds.Calculate(spec)
	if err != nil {
		return nil, told, invalid("groups")
	}
	out.Outcome, out.Notice = &x.Cases[0], x.Notice
	if wrong || out.Outcome.Legal == 0 {
		out.Outcome, out.Note = nil, contradiction
		return out, told, nil
	}
	out.Low, out.High = out.Outcome.MinPP, out.Outcome.MaxPP
	return out, told, nil
}

// group hands a unit to the comparison, if only undetermined items are open.
func (r *Result) group(row *Row) (bounds.Group, error) {
	g := bounds.Group{ID: row.Unit, Label: row.Unit, Denominator: row.Denominator, Unknown: []string{}}
	for _, why := range row.Reasons {
		if !one(why, HasOpen, Contradiction) {
			return g, refuse(why)
		}
	}
	if row.Undetermined > 0 && r.parts.policy.Kind == Keep {
		return g, refuse(HasOpen)
	}
	for _, e := range row.Entries {
		if e.Status == coding.Labelled && *e.Value == "1" {
			g.Positive++
		}
		if e.Status != coding.Undetermined || r.parts.policy.Kind != Bound {
			continue
		}
		open := slices.DeleteFunc(slices.Clone(e.Items), func(id string) bool { return r.standing[id].status != coding.Undetermined })
		if len(open) != 1 || slices.Contains(g.Unknown, open[0]) {
			return g, refuse(Unsupported)
		}
		g.Unknown = append(g.Unknown, open[0])
	}
	return g, nil
}

// wide is the difference without any constraint, which needs no trying.
func wide(g []bounds.Group) (low, high float64) {
	at := func(i, more int) *big.Rat {
		return big.NewRat(int64(100*(g[i].Positive+more)), int64(g[i].Denominator))
	}
	low, _ = new(big.Rat).Sub(at(0, 0), at(1, len(g[1].Unknown))).Float64()
	high, _ = new(big.Rat).Sub(at(0, len(g[0].Unknown)), at(1, 0)).Float64()
	return low, high
}
