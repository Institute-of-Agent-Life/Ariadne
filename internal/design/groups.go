package design

import (
	"maps"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// maxGroups keeps a crossing readable. Every group is shown.
const maxGroups = 256

// Group is one cell of the crossing with all of its terms.
type Group struct {
	ID          string            `json:"id"`
	Levels      map[string]string `json:"levels"`
	Material    *refs.Ref         `json:"material"`
	N           *int              `json:"n"`
	PriceMicros int64             `json:"price_micros"`
	Exclude     string            `json:"exclude"`
	Replace     string            `json:"replace"`
	CostMicros  *int64            `json:"cost_micros"`
	Removed     bool              `json:"removed"`
}

// Simple is a comparison of two groups that differ in one factor.
type Simple struct {
	Factor string    `json:"factor"`
	Groups [2]string `json:"groups"`
}

// Layout shows all groups, what the removed ones cost the design, and what can
// still be compared, which only a Reader knows. The cost is open until every
// group has a size.
type Layout struct {
	Groups    []Group    `json:"groups"`
	Complete  bool       `json:"complete"`
	Lost      [][]string `json:"lost"`
	Remaining []Simple   `json:"remaining"`
	// Unknown are pairs that nothing compares, because one of them lacks its material.
	Unknown     []Simple `json:"unknown"`
	FixedMicros int64    `json:"fixed_micros"`
	CostMicros  *int64   `json:"cost_micros"`
}

// Kept lists the groups that are not removed.
func (l Layout) Kept() []Group {
	return slices.DeleteFunc(slices.Clone(l.Groups), func(g Group) bool { return g.Removed })
}

func (l Layout) ids() []string {
	out := []string{}
	for _, g := range l.Kept() {
		out = append(out, g.ID)
	}
	return out
}

// Layout crosses the manipulated factors.
func (p Plan) Layout() (Layout, error) {
	out := Layout{Groups: []Group{}, Lost: [][]string{}, Remaining: []Simple{}, Unknown: []Simple{}, FixedMicros: p.Groups.FixedMicros}
	factors := []Factor{}
	for _, f := range p.Factors {
		if f.Kind == Manipulated {
			factors = append(factors, f)
		}
	}
	slices.SortFunc(factors, func(a, b Factor) int { return strings.Compare(a.Node, b.Node) })
	rows := []map[string]string{{}}
	if len(factors) == 0 {
		rows = nil
	}
	for _, f := range factors {
		next := []map[string]string{}
		for _, row := range rows {
			for _, l := range f.Levels {
				row := maps.Clone(row)
				row[f.Node] = l.ID
				next = append(next, row)
			}
		}
		if rows = next; len(rows) > maxGroups {
			return out, invalid("factors")
		}
	}
	names := []string{}
	for _, row := range rows {
		parts := []string{}
		for _, f := range factors {
			parts = append(parts, row[f.Node])
		}
		g := Group{ID: strings.Join(parts, "-"), Levels: row, Material: p.Material, N: p.Groups.N,
			PriceMicros: p.Groups.PriceMicros, Exclude: p.Groups.Exclude, Replace: p.Groups.Replace}
		names, out.Groups = append(names, g.ID), append(out.Groups, g)
	}
	if !distinct(names) {
		return out, invalid("factors.levels.id")
	}
	if err := out.apply(p.Cells); err != nil {
		return out, err
	}
	out.Complete = len(out.Kept()) == len(out.Groups)
	if !out.Complete {
		out.Lost = effects(factors)
	}
	return out, out.price()
}

func (l *Layout) apply(cells []Cell) error {
	used := map[string]bool{}
	for _, c := range cells {
		i := slices.IndexFunc(l.Groups, func(g Group) bool { return maps.Equal(g.Levels, c.Levels) })
		if i < 0 || used[l.Groups[i].ID] || c.N != nil && *c.N <= 0 {
			return invalid("cells")
		}
		g := &l.Groups[i]
		used[g.ID], g.Removed = true, c.Removed
		if c.Material != nil {
			g.Material = c.Material
		}
		if c.N != nil {
			g.N = c.N
		}
		if c.PriceMicros != nil {
			g.PriceMicros = *c.PriceMicros
		}
		if c.Exclude != nil {
			g.Exclude = *c.Exclude
		}
		if c.Replace != nil {
			g.Replace = *c.Replace
		}
	}
	if len(l.Groups) > 0 && len(l.Kept()) == 0 {
		return invalid("cells")
	}
	return nil
}

// effects names every main effect and interaction. Each of them averages over
// all groups, so one missing group takes all of them.
func effects(factors []Factor) [][]string {
	out := [][]string{}
	for set := 1; set < 1<<len(factors); set++ {
		names := []string{}
		for i, f := range factors {
			if set&(1<<i) != 0 {
				names = append(names, f.Node)
			}
		}
		out = append(out, names)
	}
	slices.SortStableFunc(out, func(a, b []string) int { return len(a) - len(b) })
	return out
}

// layout adds what can still be compared: two groups that differ in one factor
// and are really treated in two ways. Neither the names of the levels nor the
// number of copies of a text show that, and a material that is missing shows
// nothing at all.
func (r *Reader) layout(p Plan) (Layout, error) {
	l, err := p.Layout()
	if err != nil {
		return l, err
	}
	kept, texts := l.Kept(), [][]string{}
	for _, g := range kept {
		versions, err := r.given(g)
		if err != nil {
			return l, err
		}
		list := []string{}
		for _, v := range versions {
			list = append(list, plain(v.Text))
		}
		slices.Sort(list)
		texts = append(texts, slices.Compact(list))
	}
	for i, a := range kept {
		for j := i + 1; j < len(kept); j++ {
			b := kept[j]
			differ := []string{}
			for node, level := range a.Levels {
				if b.Levels[node] != level {
					differ = append(differ, node)
				}
			}
			if len(differ) != 1 {
				continue
			}
			x, y := p.operation(a, differ[0]), p.operation(b, differ[0])
			pair := Simple{differ[0], [2]string{a.ID, b.ID}}
			switch {
			case x != "" && y != "" && x != y:
				l.Remaining = append(l.Remaining, pair)
			case (len(texts[i]) == 0) != (len(texts[j]) == 0):
				l.Unknown = append(l.Unknown, pair)
			case !slices.Equal(texts[i], texts[j]):
				l.Remaining = append(l.Remaining, pair)
			}
		}
	}
	return l, nil
}

// operation is what a group is given for one factor.
func (p Plan) operation(g Group, node string) string {
	for _, f := range p.Factors {
		for _, x := range f.Levels {
			if f.Node == node && x.ID == g.Levels[node] {
				return plain(x.Operation)
			}
		}
	}
	return ""
}

// given reads the material of a group.
func (r *Reader) given(g Group) ([]Version, error) {
	if g.Material == nil {
		return nil, nil
	}
	m, err := r.Material(*g.Material)
	return m.Versions, err
}

func (l *Layout) price() error {
	open, rows := len(l.Groups) == 0, [][2]int64{}
	for i := range l.Groups {
		g := &l.Groups[i]
		if g.N == nil {
			open = open || !g.Removed
			if g.PriceMicros < 0 {
				return invalid("price_micros")
			}
			continue
		}
		cost, err := sum(0, [2]int64{int64(*g.N), g.PriceMicros})
		if err != nil {
			return err
		}
		if g.CostMicros = &cost; !g.Removed {
			rows = append(rows, [2]int64{int64(*g.N), g.PriceMicros})
		}
	}
	total, err := sum(l.FixedMicros, rows...)
	if err == nil && !open {
		l.CostMicros = &total
	}
	return err
}

// Split says which groups each earlier group became, for instance when a trait
// that was only measured is now manipulated.
func Split(before, after Layout) map[string][]string {
	out := map[string][]string{}
	for _, a := range before.Kept() {
		out[a.ID] = []string{}
		for _, b := range after.Kept() {
			inside := true
			for node, level := range a.Levels {
				inside = inside && b.Levels[node] == level
			}
			if inside {
				out[a.ID] = append(out[a.ID], b.ID)
			}
		}
	}
	return out
}
