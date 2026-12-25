package measure

import (
	"math/big"
	"math/bits"
	"slices"
	"strconv"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bounds"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// most is how many undetermined items can be tried out in every combination.
const most = 20

// What is said of bounds that are not the narrowest there are, or of none.
const (
	tooMany       = "未定项超过 20 个，没有穷举，只给不计约束的宽界"
	notTried      = "未定项超过 20 个，没有穷举；没有约束，两端仍然准确"
	contradiction = "约束互相矛盾"
	noChance      = "赋值数不是各种情况的概率；共用账号本身不能说明两条说的是同一件事"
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

// hold tells the constraints that are about what a measurement counts from those that
// have lapsed.
func (h *Handling) hold(x Spec) (used, lapsed []Constraint) {
	used, lapsed = []Constraint{}, []Constraint{}
	for _, c := range h.Constraints {
		if *h.Coding == x.Coding && *h.Definition == x.Definition && len(x.Score.Weights) == 1 && x.Score.Weights[0].Label == c.Label {
			used = append(used, c)
		} else {
			lapsed = append(lapsed, c)
		}
	}
	return used, lapsed
}

// known tells what an item is, whether or not it counts. Without a label it is open.
func (r *Result) known(item, label string) (open, yes bool) {
	s := r.standing[item]
	if s == nil || !s.labelled {
		return true, false
	}
	return false, slices.Contains(s.own, label)
}

// solved is what follows from all constraints together and from what is labelled.
type solved struct {
	of    map[string]string // the next item of the same class
	value map[string]bool   // of a class, once it is certain
	apart [][2]string       // classes of which one at most has the label
	wrong bool              // they cannot all hold
}

func (x *solved) class(item string) string {
	for x.of[item] != "" {
		item = x.of[item]
	}
	return item
}

// know draws a conclusion, and says whether it is new.
func (x *solved) know(class string, yes bool) bool {
	was, ok := x.value[class]
	x.wrong = x.wrong || ok && was != yes
	x.value[class] = yes
	return !ok
}

// solve finds all that is certain. A class of which nothing is certain can still be
// either, and of two that exclude each other one can always go without the label.
func (r *Result) solve() *solved {
	x := &solved{of: map[string]string{}, value: map[string]bool{}}
	for _, c := range r.used {
		if a, b := x.class(c.Item), x.class(c.Other); c.Kind == coding.Equal && a != b {
			x.of[a] = b
		}
	}
	for _, c := range r.used {
		for _, item := range c.items() {
			if open, yes := r.known(item, c.Label); !open {
				x.know(x.class(item), yes)
			}
		}
		switch c.Kind {
		case coding.Fixed:
			x.know(x.class(c.Item), *c.Value)
		case coding.Exclusive:
			x.apart = append(x.apart, [2]string{x.class(c.Item), x.class(c.Other)}, [2]string{x.class(c.Other), x.class(c.Item)})
		}
	}
	for again := true; again && !x.wrong; {
		again = false
		for _, p := range x.apart {
			if p[0] == p[1] || x.value[p[1]] {
				again = x.know(p[0], false) || again
			}
		}
	}
	return x
}

// allowed says which labels of some open items go together. Each item is a bit.
type allowed struct {
	yes, no uint
	equal   []uint
	apart   [][2]uint
}

// What is known of one member says nothing of a group whose members disagree.
func (r *Result) allows(items []string) (out allowed) {
	x, in := r.truth, map[string]uint{}
	for i, item := range items {
		if !r.standing[item].split {
			in[x.class(item)] |= 1 << i
		}
	}
	for class, mask := range in {
		yes, certain := x.value[class]
		switch {
		case !certain:
			out.equal = append(out.equal, mask)
		case yes:
			out.yes |= mask
		default:
			out.no |= mask
		}
	}
	for _, p := range x.apart {
		if a, b := in[p[0]], in[p[1]]; a != 0 && b != 0 {
			out.apart = append(out.apart, [2]uint{a, b})
		}
	}
	return out
}

func (a *allowed) has(v uint) bool {
	if v&a.yes != a.yes || v&a.no != 0 {
		return false
	}
	for _, m := range a.equal {
		if v&m != 0 && v&m != m {
			return false
		}
	}
	for _, p := range a.apart {
		if v&p[0] != 0 && v&p[1] != 0 {
			return false
		}
	}
	return true
}

// group is a unit with the objects that can still be either. Each has the open items
// that speak for it, and one item can speak for several objects.
type group struct {
	positive, denominator int
	open                  [][]string
	single                uint // most objects have one item, and need no loop
	masks                 []uint
}

func (r *Result) group(row *Row) *group {
	g := &group{denominator: row.Denominator}
	for _, e := range row.Entries {
		if e.Status == coding.Labelled && *e.Value == "1" {
			g.positive++
		}
		if e.Status != coding.Undetermined || !e.Counts {
			continue
		}
		own := []string{}
		for _, m := range e.Items {
			if m.Status == coding.Undetermined {
				own = append(own, m.Item)
			}
		}
		g.open = append(g.open, own)
	}
	return g
}

// arrange gives every open item of the groups its bit.
func arrange(groups ...*group) (items []string) {
	for _, g := range groups {
		for _, own := range g.open {
			mask := uint(0)
			for _, item := range own {
				i := slices.Index(items, item)
				if i < 0 {
					i, items = len(items), append(items, item)
				}
				mask |= 1 << i
			}
			if len(own) == 1 && g.single&mask == 0 {
				g.single |= mask
			} else {
				g.masks = append(g.masks, mask)
			}
		}
	}
	return items
}

// has counts the objects that have the label.
func (g *group) has(v uint) int {
	n := g.positive + bits.OnesCount(v&g.single)
	for _, mask := range g.masks {
		if v&mask != 0 {
			n++
		}
	}
	return n
}

// tried is what all ways to label some items come to.
type tried struct {
	legal, more, tie, less int
	low, high              int
	least, most            uint // the first ways that give the ends
}

func try(items int, can allowed, value func(uint) int) (x tried) {
	for v := uint(0); v < 1<<items; v++ {
		if !can.has(v) {
			continue
		}
		n := value(v)
		switch {
		case n > 0:
			x.more++
		case n < 0:
			x.less++
		default:
			x.tie++
		}
		if x.legal++; x.legal == 1 || n < x.low {
			x.low, x.least = n, v
		}
		if x.legal == 1 || n > x.high {
			x.high, x.most = n, v
		}
	}
	return x
}

// about divides the constraints into those that some open items depend on, directly or
// by way of other open items, and those that they do not. One that holds anyway is in
// neither. It also counts all open items that depend on each other.
func (r *Result) about(items []string) (used, unused []Constraint, n int) {
	in, split := map[string]bool{}, 0
	for _, item := range items {
		if r.standing[item].split {
			split++
		} else {
			in[item] = true
		}
	}
	taken := make([]bool, len(r.used))
	for again := true; again; {
		again = false
		for i, c := range r.used {
			open := slices.DeleteFunc(c.items(), func(item string) bool { open, _ := r.known(item, c.Label); return !open })
			if taken[i] || !slices.ContainsFunc(open, func(item string) bool { return in[item] }) {
				continue
			}
			taken[i], again = true, true
			for _, item := range open {
				in[item] = true
			}
		}
	}
	used, unused = []Constraint{}, []Constraint{}
	for i, c := range r.used {
		if taken[i] {
			used = append(used, c)
		} else if r.bites(c) {
			unused = append(unused, c)
		}
	}
	return slices.DeleteFunc(used, func(c Constraint) bool { return !r.bites(c) }), unused, len(in) + split
}

// bites says whether a constraint leaves less open than there was without it.
func (r *Result) bites(c Constraint) bool {
	open, yes := r.known(c.Item, c.Label)
	if c.Other == "" {
		return open
	}
	other, also := r.known(c.Other, c.Label)
	return open && other || (open || other) && (c.Kind == coding.Equal || yes || also)
}

// bound finds the least and the greatest share of a unit.
func (r *Result) bound(row *Row) {
	if r.Score.Aggregate != Share {
		row.Reasons = append(row.Reasons, Unsupported)
		return
	}
	g := r.group(row)
	b := &Bounds{Unknown: len(g.open), Used: []Constraint{}}
	row.Bounds = b
	end := func(n int) (share, score string) {
		return strconv.Itoa(n) + "/" + strconv.Itoa(g.denominator), decimal(r.score(big.NewRat(int64(n), 1), g.denominator))
	}
	items := arrange(g)
	used, _, n := r.about(items)
	low, high := g.positive, g.positive+len(g.open)
	switch {
	case n <= most:
		x := try(len(items), r.allows(items), g.has)
		low, high, b.Legal, b.Used = x.low, x.high, x.legal, used
	case len(used) > 0:
		b.Wide, b.Note = true, tooMany
	default:
		b.Note = notTried
	}
	a, p := end(low)
	c, q := end(high)
	if b.Low, b.High = &a, &c; r.Score.Direction == "-" {
		p, q = q, p
	}
	b.ScoreLow, b.ScoreHigh = &p, &q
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
	Unused  []Constraint    `json:"unused"` // that the items of neither unit depend on
	Note    string          `json:"note"`
	Notice  string          `json:"notice"`

	of     *Result
	rows   []Row
	groups []*group
}

// Difference compares two units of a measurement of a share. It names the items that
// are open, and those can be open because of what rules say.
func (s *Store) Difference(study refs.Study, by refs.Actor, measurement refs.Ref, a, b string) (*Gap, error) {
	r, err := s.result(study, measurement)
	if err != nil {
		return nil, err
	}
	out, err := r.difference(a, b)
	return show(s, study, by, out, err)
}

func (r *Result) difference(a, b string) (*Gap, error) {
	if r.Score.Aggregate != Share {
		return nil, refuse(Unsupported)
	}
	if a == b {
		return nil, invalid("groups")
	}
	out := &Gap{A: a, B: b, Used: []Constraint{}, Unused: []Constraint{}, of: r}
	for _, unit := range []string{a, b} {
		i := slices.IndexFunc(r.Rows, func(x Row) bool { return x.Unit == unit })
		if i < 0 {
			return nil, refs.ErrNotFound
		}
		out.rows = append(out.rows, r.Rows[i])
		if why := r.incomparable(&r.Rows[i]); why != "" {
			return nil, &telling{refuse(why), r.tells(nil, nil, r.alone(out.rows)...)}
		}
		out.groups = append(out.groups, r.group(&r.Rows[i]))
	}
	g := out.groups
	if r.truth.wrong {
		out.Used, out.Note = r.used, contradiction
		return out, nil
	}
	// Over their common denominator the shares are whole numbers.
	over := func(n, m int) int { return n*g[1].denominator - m*g[0].denominator }
	pp := func(n int) *float64 {
		x, _ := big.NewRat(int64(100*n), int64(g[0].denominator*g[1].denominator)).Float64()
		return &x
	}
	items := arrange(g...)
	used, unused, n := r.about(items)
	if out.Unused = unused; n > most {
		out.Low, out.High = pp(over(g[0].positive, g[1].positive+len(g[1].open))), pp(over(g[0].positive+len(g[0].open), g[1].positive))
		if out.Note = notTried; len(used) > 0 {
			out.Wide, out.Note = true, tooMany
		}
		return out, nil
	}
	x := try(len(items), r.allows(items), func(v uint) int { return over(g[0].has(v), g[1].has(v)) })
	labels := func(v uint) map[string]int {
		out := map[string]int{}
		for i, item := range items {
			out[item] = int(v >> i & 1)
		}
		return out
	}
	out.Used, out.Notice, out.Low, out.High = used, noChance, pp(x.low), pp(x.high)
	out.Outcome = &bounds.Outcome{ID: "case", Legal: x.legal, AMore: x.more, Tie: x.tie, BMore: x.less, MinPP: out.Low, MaxPP: out.High,
		MinAssignment: labels(x.least), MaxAssignment: labels(x.most)}
	return out, nil
}

// incomparable says why a unit cannot be compared. Only undetermined items may be open.
func (r *Result) incomparable(row *Row) string {
	for _, why := range row.Reasons {
		if !one(why, HasOpen, Contradiction) || why == HasOpen && r.parts.policy.Kind == Keep {
			return why
		}
	}
	return ""
}
