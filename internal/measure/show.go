package measure

import (
	"errors"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
)

// answer is what somebody is about to see. It knows itself what it says about rules.
type answer interface{ told() []ruleset.Sighting }

// telling is a refusal that says something about rules, as an answer does.
type telling struct {
	error
	says []ruleset.Sighting
}

func (t *telling) told() []ruleset.Sighting { return t.says }
func (t *telling) Unwrap() error            { return t.error }

// noting notes what the researcher is about to see of some rules. An assistant is not
// told what a rule says of an item, here as little as anywhere else, and what it
// reads the researcher has not seen.
func (s *Store) noting(study refs.Study, by refs.Actor, told []ruleset.Sighting) error {
	if by.IsResearcher() {
		return s.Rules.Shown(study, by, told...)
	}
	if job, _ := by.Seat(); job == "" || slices.ContainsFunc(told, func(x ruleset.Sighting) bool { return len(x.Items) > 0 }) {
		return refs.ErrIdentity
	}
	return nil
}

// show gives an answer or a refusal once it is noted, or neither.
func show[T answer](s *Store, study refs.Study, by refs.Actor, x T, err error) (none T, _ error) {
	var no answer
	if err == nil {
		no = x
	} else if !errors.As(err, &no) {
		return none, err
	}
	if bad := s.noting(study, by, no.told()); bad != nil {
		err = bad
	}
	if err != nil {
		return none, err
	}
	return x, nil
}

func (r *Result) told() []ruleset.Sighting      { return r.tells(r.Rows, nil) }
func (x *Explanation) told() []ruleset.Sighting { return x.of.tells([]Row{x.Row}, nil) }

func (x *Cross) told() (out []ruleset.Sighting) {
	for _, c := range x.Cells {
		if c.of != nil {
			out = append(out, c.of.tells(c.Rows, nil)...)
		}
	}
	return out
}

func (d *Diff) told() []ruleset.Sighting {
	old, now := []string{}, []string{}
	for _, c := range d.Items {
		if len(c.A) > 0 {
			old = append(old, c.Item)
		}
		if len(c.B) > 0 {
			now = append(now, c.Item)
		}
	}
	out := append(d.was.tells(nil, d.was.Rows, old...), d.is.tells(nil, d.is.Rows, now...)...)
	if d.Cross != nil {
		out = append(out, d.Cross.told()...)
	}
	return out
}

func (p *UpgradePreview) told() []ruleset.Sighting { return p.Diff.told() }
func (x *UpgradeStale) told() []ruleset.Sighting   { return x.Now.told() }

// told takes the numbers of both units for known if no others have the same difference.
func (g *Gap) told() []ruleset.Sighting {
	items, rows := []string{}, []Row(nil)
	for _, c := range g.of.used { // that one had no effect says something too
		items = append(items, c.items()...)
	}
	if g.Outcome != nil {
		for item := range g.Outcome.MinAssignment {
			items = append(items, item)
		}
	}
	known := map[string]bool{}
	for _, item := range items {
		known[item] = true
	}
	g.of.members(known)
	only := g.Low != nil && !g.other(1, known) && !g.other(-1, known)
	for i := range g.rows {
		if only || tangled(g.of.guesses(&g.rows[i], known)) {
			rows = append(rows, g.rows[i])
		}
	}
	return g.of.tells(nil, rows, items...)
}

// other says whether both numerators could be some steps further up or down, although
// what somebody knows stays what it is.
func (g *Gap) other(steps int, known map[string]bool) bool {
	a, b := g.groups[0].denominator, g.groups[1].denominator
	step := int(new(big.Int).GCD(nil, nil, big.NewInt(int64(a)), big.NewInt(int64(b))).Int64())
	for i, x := range g.groups {
		n, most := x.positive+steps*x.denominator/step, x.denominator-len(x.open)
		for k := range g.rows[i].Entries {
			e := &g.rows[i].Entries[k]
			if e.Status != coding.Labelled || len(g.of.guess(e, known).items) > 0 {
				continue
			}
			if most--; *e.Value == "1" {
				n--
			}
		}
		if n < 0 || n > most {
			return false
		}
	}
	return true
}

// tells is what somebody learns about the rules who sees some rows with their items,
// only the numbers of others, and something about some items by themselves.
func (r *Result) tells(rows, sums []Row, items ...string) []ruleset.Sighting {
	in := map[string]bool{}
	for _, item := range items {
		in[item] = true
	}
	for _, row := range rows {
		for _, m := range row.NoObject {
			in[m.Item] = true
		}
		for _, e := range row.Entries {
			for _, m := range e.Items {
				in[m.Item] = true
			}
		}
	}
	for _, c := range r.used {
		if len(rows)+len(sums) > 0 { // each row says whether they can all hold
			for _, item := range c.items() {
				in[item] = true
			}
		}
	}
	r.members(in)
	for i := range sums {
		for _, item := range evident(r.guesses(&sums[i], in)) {
			in[item] = true
		}
	}
	r.members(in)
	return r.parts.layer.told(r.Dataset, r.states, in)
}

// members adds the others of a merged group, because the representative says whether
// they agree.
func (r *Result) members(in map[string]bool) {
	for _, g := range r.parts.identity.Groups {
		if g.Decision == coding.Merge && slices.ContainsFunc(g.Members, func(id string) bool { return in[id] }) {
			for _, id := range g.Members {
				in[id] = true
			}
		}
	}
}

// told is about the rules of a layer. A label that the researcher gave says nothing
// about them, and one that is missing says that no rule gave any.
func (l *Layer) told(dataset refs.Ref, states map[string]*label, items map[string]bool) []ruleset.Sighting {
	out := []ruleset.Sighting{}
	for _, rules := range l.Rulesets {
		x := ruleset.Sighting{Ruleset: rules, Dataset: dataset}
		for id := range items {
			if l.ruled(states[id], id, rules) {
				x.Items = append(x.Items, id)
			}
		}
		out = append(out, x)
	}
	return out
}

func (l *Layer) ruled(s *label, item string, rules refs.Ref) bool {
	return s == nil && !slices.Contains(l.LeftOut, item) || s != nil && s.Rule != nil && *s.Rule == rules
}

// guess is an object of which only rules know what it is.
type guess struct {
	items     []string
	status    string
	value     *big.Rat // what it adds to the numerator, between the least and the most that it could
	low, high *big.Rat
	hangs     bool // whether it counts at all is up to its labels
}

func (x *guess) counts() bool { return !one(x.status, coding.Excluded, Unclear) }

// alone finds the only object or item of a unit of which nobody knows the labels.
func (r *Result) alone(rows []Row) (items []string) {
	for i := range rows {
		if all := r.guesses(&rows[i], nil); lone(all) {
			items = append(items, all[0].items...)
		}
	}
	return items
}

// lone is true of one object, and of several that the same item speaks for. Whatever is
// said of all of them is said of that.
func lone(all []guess) bool {
	items := map[string]bool{}
	for _, x := range all {
		for _, item := range x.items {
			items[item] = true
		}
	}
	return len(all) == 1 || len(items) == 1
}

// few is how many items of a row are noted without looking what its numbers leave open.
const few = 12

// tangled is true if one item speaks for several objects. Which numbers there can be then
// is not worked out, so they are taken to tell what each item is.
func tangled(all []guess) bool {
	items, several := map[string]bool{}, false
	for _, x := range all {
		for _, item := range x.items {
			several, items[item] = several || items[item], true
		}
	}
	return several && len(items) <= few
}

func (r *Result) guesses(row *Row, known map[string]bool) (out []guess) {
	for i := range row.Entries {
		if x := r.guess(&row.Entries[i], known); len(x.items) > 0 {
			out = append(out, x)
		}
	}
	return out
}

// evident finds the items of which the numbers of a row alone say what the rules made
// of them. That is so for the only one that nobody knows yet, and for all when the
// numerator is the least or the most that there can be, or when all or none of those
// count that a filter looks at the labels of. What somebody could work out from
// several answers together is not noted.
func evident(all []guess) (items []string) {
	told, counted, hanging, in := []guess{}, []guess{}, 0, 0
	for _, x := range all {
		if x.counts() {
			counted = append(counted, x)
		}
		if x.hangs {
			told, hanging = append(told, x), hanging+1
			if x.counts() {
				in++
			}
		}
	}
	switch {
	case lone(all), tangled(all):
		told = all
	case in > 0 && in < hanging:
		told = nil // nobody can tell which
	case extreme(counted):
		told = append(told, counted...)
	}
	for _, x := range told {
		items = append(items, x.items...)
	}
	return items
}

// guess has no items if what is known of an object decides about it. Without a label the
// object shows that one of its items has none.
func (r *Result) guess(e *Entry, known map[string]bool) guess {
	x, own, sure := guess{status: e.Status, value: new(big.Rat), hangs: true}, []string{}, false
	for _, m := range e.Items {
		s := r.standing[m.Item]
		switch {
		case e.Object == "" || m.Status == coding.Excluded && !s.hangs: // whatever its labels are
		case r.unknown(m.Item, known):
			x.items, x.hangs = append(x.items, m.Item), x.hangs && s.hangs
		default:
			own, sure = append(own, m.Labels...), sure || !one(m.Status, coding.Excluded, Unclear)
		}
	}
	if x.hangs = x.hangs && !sure; e.Value != nil {
		x.value.SetString(*e.Value)
	}
	if x.low, x.high = r.reach(own, len(x.items)); len(own) > 0 && e.Status == coding.Labelled && x.low.Cmp(x.high) == 0 && !x.hangs {
		x.items = nil
	}
	return x
}

// unknown says whether a rule had a say in what an item is, and nobody knows it yet.
func (r *Result) unknown(item string, known map[string]bool) bool {
	by := []string{item}
	for _, g := range r.parts.identity.Groups {
		if g.Decision == coding.Merge && slices.Contains(g.Members, item) {
			by = g.Members
		}
	}
	l := r.parts.layer
	return !known[item] && slices.ContainsFunc(by, func(id string) bool {
		return slices.ContainsFunc(l.Rulesets, func(rules refs.Ref) bool { return l.ruled(r.states[id], id, rules) })
	})
}

// many is how many labels a definition can have for all their combinations to be tried.
// With more of them an item is taken to have one at most.
const many = 12

// legal lists the labels that one item can have together.
func (r *Result) legal() [][]string {
	d := &r.parts.definition
	sets := [][]string{{}}
	for _, l := range d.Labels {
		for _, x := range sets {
			if len(d.Labels) <= many || len(x) == 0 {
				sets = append(sets, append(slices.Clone(x), l.ID))
			}
		}
	}
	return slices.DeleteFunc(sets, func(x []string) bool { return len(d.Broken(x)) > 0 })
}

// reach is the least and the most that an object can add to the numerator that has some
// labels, and as many items beside of which nobody knows the labels.
func (r *Result) reach(own []string, items int) (low, high *big.Rat) {
	key := strings.Join(own, "\n") + "\n" + strconv.Itoa(items)
	if x, ok := r.reached[key]; ok {
		return x[0], x[1]
	}
	if r.reached == nil {
		r.reached, r.sets = map[string][2]*big.Rat{}, r.legal()
	}
	furthest := func(sign int) *big.Rat {
		has := own
		sum, _ := r.parts.value(own)
		for range items {
			next, best := has, (*big.Rat)(nil)
			for _, x := range r.sets {
				all := slices.Concat(has, x)
				if n, _ := r.parts.value(all); best == nil || n.Cmp(best) == sign {
					next, best = all, n
				}
			}
			if has = next; best != nil {
				sum = best
			}
		}
		return sum
	}
	low, high = furthest(-1), furthest(1)
	r.reached[key] = [2]*big.Rat{low, high}
	return low, high
}

// extreme says whether objects add as little or as much as they could together, or are
// all undetermined. One that nobody can tell or has judged adds nothing.
func extreme(list []guess) bool {
	open := 0
	labelled := !slices.ContainsFunc(list, func(x guess) bool { return x.status != coding.Labelled })
	sum, least, greatest := new(big.Rat), new(big.Rat), new(big.Rat)
	for _, x := range list {
		if sum.Add(sum, x.value); x.status == coding.Undetermined {
			open++
		}
		if labelled || x.low.Sign() < 0 {
			least.Add(least, x.low)
		}
		if labelled || x.high.Sign() > 0 {
			greatest.Add(greatest, x.high)
		}
	}
	return open > 0 && open == len(list) || least.Cmp(greatest) != 0 && (sum.Cmp(least) == 0 || sum.Cmp(greatest) == 0)
}
