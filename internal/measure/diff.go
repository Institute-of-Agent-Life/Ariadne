package measure

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Verdicts about two measurements.
const (
	Same         = "same"          // no part differs
	OneChanged   = "one"           // so the difference comes from it
	TwoChanged   = "two"           // and four cells tell what each does
	ManyChanged  = "many"          // nobody can say what comes from which
	NotCrossable = "not_crossable" // they are about different data
)

// Part is one component that differs.
type Part struct {
	Component string          `json:"component"`
	A         json.RawMessage `json:"a"`
	B         json.RawMessage `json:"b"`
}

// Totals are the numbers of a unit without its records.
type Totals struct {
	Numerator    string   `json:"numerator"`
	Denominator  int      `json:"denominator"`
	Undetermined int      `json:"undetermined"`
	Share        *string  `json:"share"`
	Score        *string  `json:"score"`
	Bounds       *Bounds  `json:"bounds"`
	Reasons      []string `json:"reasons"`
}

// same says whether two units come to the same numbers, or lack the same ones.
func (r *Row) same(o *Row) bool {
	numbers := func(x *Row) []any {
		out := []any{x.Numerator, x.Denominator, x.Undetermined, len(x.Gap), x.Share, x.Score, x.Missing, x.Reasons}
		if b := x.Bounds; b != nil {
			out = append(out, b.Low, b.High, b.ScoreLow, b.ScoreHigh)
		}
		return out
	}
	return reflect.DeepEqual(numbers(r), numbers(o))
}

type RowChange struct {
	Unit string  `json:"unit"`
	A    *Totals `json:"a"` // nil when the unit is not there
	B    *Totals `json:"b"`
	// Offsetting says that the numbers are the same although records changed.
	Offsetting bool `json:"offsetting"`
}

// Ways in which an item can change.
const (
	Relabelled = "label"
	Entered    = "entered"
	Left       = "left"
	Regrouped  = "group"
	Moved      = "unit"
)

type ItemChange struct {
	Item  string   `json:"item"`
	Kinds []string `json:"kinds"`
	A     []Side   `json:"a"`
	B     []Side   `json:"b"`
}

// Diff is how two measurements differ, by component, by unit and by record.
type Diff struct {
	A          refs.Ref     `json:"a"`
	B          refs.Ref     `json:"b"`
	Parts      []Part       `json:"parts"`
	Verdict    string       `json:"verdict"`
	Component  string       `json:"component"` // that the difference comes from, if it is one
	Text       string       `json:"text"`
	Cross      *Cross       `json:"cross"`
	Axes       [][2]string  `json:"axes"` // pairs that can still be crossed when many differ
	Rows       []RowChange  `json:"rows"`
	Items      []ItemChange `json:"items"`
	Offsetting bool         `json:"offsetting"`
	// Constraints that do not hold for one of the two.
	LapsedA []Constraint `json:"lapsed_a"`
	LapsedB []Constraint `json:"lapsed_b"`

	was, is *Result
}

// components are the parts that can be exchanged for another, in the order in which
// they are shown.
var components = []string{"definition", "coding", "identity", "window", "denominator", "undetermined_policy",
	"score.direction", "score.weights", "score.aggregate", "score.missing"}

// values writes every component as JSON.
func (x *Spec) values() (map[string]json.RawMessage, error) {
	b, err := json.Marshal(x)
	if err != nil {
		return nil, err
	}
	var all, score map[string]json.RawMessage
	if err = json.Unmarshal(b, &all); err == nil {
		err = json.Unmarshal(all["score"], &score)
	}
	for k, v := range score {
		all["score."+k] = v
	}
	return all, err
}

// with exchanges one component.
func (x Spec) with(component string, value json.RawMessage) (Spec, error) {
	var to any
	switch component {
	case "dataset":
		return x, refuse(NotCrossable)
	case "definition":
		to = &x.Definition
	case "coding":
		to = &x.Coding
	case "identity":
		x.Identity, to = nil, &x.Identity
	case "window":
		x.Window, to = nil, &x.Window
	case "denominator":
		to = &x.Denominator
	case "undetermined_policy":
		to = &x.Policy
	case "score":
		x.Score, to = Score{}, &x.Score
	case "score.direction":
		to = &x.Score.Direction
	case "score.weights":
		x.Score.Weights, to = nil, &x.Score.Weights
	case "score.aggregate":
		to = &x.Score.Aggregate
	case "score.missing":
		to = &x.Score.Missing
	default:
		return x, invalid("component")
	}
	if len(value) == 0 || fs.Decode(value, to) != nil {
		return x, invalid(component)
	}
	return x, nil
}

// changed lists the components that differ. Judgments are about one dataset and one
// definition, and what was said of a group about one identity, so those are only the
// same if they are the same version. Of the others equal content is enough.
func changed(a, b *Spec, coding bool) (out []Part, err error) {
	x, err := a.values()
	if err != nil {
		return nil, err
	}
	y, err := b.values()
	if err != nil {
		return nil, err
	}
	alike := func(p, q *refs.Ref) bool { return p == q || p != nil && q != nil && p.SHA256 == q.SHA256 }
	same := map[string]bool{
		"dataset":             a.Dataset == b.Dataset,
		"definition":          a.Definition == b.Definition,
		"coding":              coding,
		"identity":            a.Identity == b.Identity || a.Identity != nil && b.Identity != nil && *a.Identity == *b.Identity,
		"window":              alike(a.Window, b.Window),
		"denominator":         alike(&a.Denominator, &b.Denominator),
		"undetermined_policy": alike(&a.Policy, &b.Policy),
	}
	for _, k := range append([]string{"dataset"}, components...) {
		if alike, ok := same[k]; !ok && string(x[k]) != string(y[k]) || ok && !alike {
			out = append(out, Part{k, x[k], y[k]})
		}
	}
	return out, nil
}

// common is the snapshot that can stand in for that of both measurements, or nil. It
// has the layers of both. No constraint may hold for either snapshot in any combination
// of the two, since it would lapse with the other. If both can stand in, their layers
// are the same, so it does not matter which one does.
func (s *Store) common(study refs.Study, a, b *Result) (*refs.Ref, error) {
	if a.Coding == b.Coding {
		return &a.Coding, nil
	}
	var p, q Coding
	err := s.Read(study, func(r *Reader) (err error) {
		if p, err = load[Coding](r, "coding", a.Coding); err == nil {
			q, err = load[Coding](r, "coding", b.Coding)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	two := []*Result{a, b}
	for n := range 16 {
		x := Spec{Coding: two[n&1].Coding, Definition: two[n>>1&1].Definition, Score: two[n>>2&1].Score}
		if used, _ := two[n>>3].parts.policy.hold(x); len(used) > 0 {
			return nil, nil
		}
	}
	switch {
	case p.standsFor(&q, b.Definition):
		return &a.Coding, nil
	case q.standsFor(&p, a.Definition):
		return &b.Coding, nil
	}
	return nil, nil
}

// standsFor says whether this snapshot also has the layer of a definition that somebody
// uses of the other.
func (c *Coding) standsFor(other *Coding, definition refs.Ref) bool {
	p, q := c.layer(definition), other.layer(definition)
	return p != nil && q != nil && p.same(*q)
}

// Diff compares two stored measurements.
func (s *Store) Diff(study refs.Study, by refs.Actor, a, b refs.Ref) (*Diff, error) {
	out, err := s.diff(study, a, b)
	return show(s, study, by, out, err)
}

func (s *Store) diff(study refs.Study, a, b refs.Ref) (*Diff, error) {
	p, err := s.result(study, a)
	if err != nil {
		return nil, err
	}
	q, err := s.result(study, b)
	if err != nil {
		return nil, err
	}
	out := &Diff{A: a, B: b, Axes: [][2]string{}, LapsedA: p.Lapsed, LapsedB: q.Lapsed, was: p, is: q}
	snapshot, err := s.common(study, p, q)
	if err != nil {
		return nil, err
	}
	if out.Parts, err = changed(&p.Spec, &q.Spec, snapshot != nil); err != nil {
		return nil, err
	}
	out.Parts = list(out.Parts)
	out.compare(p, q)
	switch {
	case p.Dataset != q.Dataset:
		out.Verdict, out.Text = NotCrossable, "数据集不同，只列差异，不归因"
	case len(out.Parts) == 0:
		out.Verdict, out.Text = Same, "各组件相同"
	case len(out.Parts) == 1:
		out.Verdict, out.Component, out.Text = OneChanged, out.Parts[0].Component, "只有一项不同，差异来自这一项"
	case len(out.Parts) == 2:
		out.Verdict, out.Text = TwoChanged, "两项同时变化"
		base := p.Spec
		if snapshot != nil {
			base.Coding = *snapshot
		}
		out.Cross, err = s.cross(study, base, Axis(out.Parts[0]), Axis(out.Parts[1]))
	default:
		out.Verdict, out.Text = ManyChanged, "多项同时变化，不归因"
		for i, x := range out.Parts {
			for _, y := range out.Parts[i+1:] {
				out.Axes = append(out.Axes, [2]string{x.Component, y.Component})
			}
		}
	}
	return out, err
}

func (r *Row) totals() *Totals {
	return &Totals{r.Numerator, r.Denominator, r.Undetermined, r.Share, r.Score, r.Bounds, r.Reasons}
}

// compare lists every record that changed, even when the numbers did not.
func (d *Diff) compare(p, q *Result) {
	was, is := p.sides(), q.sides()
	d.Items = []ItemChange{}
	touched := map[string]bool{} // units with a record that changed
	all := maps.Clone(was)
	maps.Copy(all, is)
	for _, id := range slices.Sorted(maps.Keys(all)) {
		c := ItemChange{Item: id, Kinds: kinds(was[id], is[id]), A: list(was[id]), B: list(is[id])}
		if len(c.Kinds) == 0 {
			continue
		}
		d.Items = append(d.Items, c)
		for _, x := range slices.Concat(c.A, c.B) {
			touched[x.Unit] = true
		}
	}
	d.Rows = []RowChange{}
	rows := map[string][2]*Row{}
	for i := range p.Rows {
		rows[p.Rows[i].Unit] = [2]*Row{&p.Rows[i], nil}
	}
	for i := range q.Rows {
		x := rows[q.Rows[i].Unit]
		x[1] = &q.Rows[i]
		rows[q.Rows[i].Unit] = x
	}
	for _, unit := range slices.Sorted(maps.Keys(rows)) {
		x, c := rows[unit], RowChange{Unit: unit}
		if x[0] != nil {
			c.A = x[0].totals()
		}
		if x[1] != nil {
			c.B = x[1].totals()
		}
		c.Offsetting = c.A != nil && c.B != nil && touched[unit] && x[0].same(x[1])
		d.Offsetting = d.Offsetting || c.Offsetting
		d.Rows = append(d.Rows, c)
	}
}

// kinds says how an item changed. It can be in several units, for example when
// joined rows count, and it enters and leaves each object that it speaks for.
func kinds(was, is []Side) []string {
	out := []string{}
	objects := func(list []Side) (out []string) {
		for _, x := range list {
			out = append(out, x.Objects...)
		}
		return out
	}
	a, b := objects(was), objects(is)
	lacks := func(list []string) func(string) bool {
		return func(x string) bool { return !slices.Contains(list, x) }
	}
	if slices.ContainsFunc(b, lacks(a)) {
		out = append(out, Entered)
	}
	if slices.ContainsFunc(a, lacks(b)) {
		out = append(out, Left)
	}
	if (len(a) > 0) == (len(b) > 0) && len(was) > 0 && len(is) > 0 && !slices.Equal(labelsOf(was), labelsOf(is)) {
		out = append(out, Relabelled)
	}
	into := func(list []Side) string {
		if len(list) == 0 {
			return ""
		}
		return list[0].Into
	}
	units := func(list []Side) (out []string) {
		for _, x := range list {
			out = append(out, x.Unit)
		}
		return out
	}
	if len(was) > 0 && len(is) > 0 {
		if into(was) != into(is) {
			out = append(out, Regrouped)
		}
		if !slices.Equal(units(was), units(is)) {
			out = append(out, Moved)
		}
	}
	return out
}

// labelsOf is what the item is taken for. It is the same in every unit.
func labelsOf(list []Side) []string {
	return append([]string{list[0].Status}, list[0].Labels...)
}

// Axis is a component with two values for it.
type Axis Part

type CrossRequest struct {
	Base refs.Ref `json:"base"` // where all other components come from
	One  Axis     `json:"one"`
	Two  Axis     `json:"two"`
}

// Cell is one of four combinations, worked out by itself. A gap in it is not
// filled from the other three.
type Cell struct {
	One  json.RawMessage `json:"one"`
	Two  json.RawMessage `json:"two"`
	Rows []Row           `json:"rows"`
	Gap  []string        `json:"gap"`
	// Reason says why the two do not go together. Then there are no rows.
	Reason string `json:"reason"`
	// Lapsed are the constraints that do not hold for this combination.
	Lapsed []Constraint `json:"lapsed"`

	of *Result
}

// Cross has the cells in the order of a and a, a and b, b and a, b and b.
type Cross struct {
	One   Axis    `json:"one"`
	Two   Axis    `json:"two"`
	Cells [4]Cell `json:"cells"`
}

// Cross works out four combinations of two components.
func (s *Store) Cross(study refs.Study, by refs.Actor, q CrossRequest) (*Cross, error) {
	x, err := s.measurement(study, q.Base)
	if err != nil {
		return nil, err
	}
	out, err := s.cross(study, x.Spec, q.One, q.Two)
	return show(s, study, by, out, err)
}

func (s *Store) cross(study refs.Study, base Spec, one, two Axis) (*Cross, error) {
	if one.Component == two.Component || overlaps(one.Component, two.Component) || overlaps(two.Component, one.Component) {
		return nil, invalid("component")
	}
	out, n := &Cross{One: one, Two: two}, 0
	for _, a := range []json.RawMessage{one.A, one.B} {
		for _, b := range []json.RawMessage{two.A, two.B} {
			x, err := base.with(one.Component, a)
			if err == nil {
				x, err = x.with(two.Component, b)
			}
			if err != nil {
				return nil, err
			}
			c := Cell{One: a, Two: b, Rows: []Row{}, Gap: []string{}, Lapsed: []Constraint{}}
			if c.of, err = s.compute(study, x); err != nil {
				if c.Reason = reasonOf(err); c.Reason == "" {
					return nil, err
				}
			} else {
				c.Rows, c.Lapsed = c.of.Rows, c.of.Lapsed
			}
			for _, row := range c.Rows {
				c.Gap = append(c.Gap, row.Gap...)
			}
			out.Cells[n] = c
			n++
		}
	}
	return out, nil
}

// overlaps says that one component has the other in it.
func overlaps(all, part string) bool { return all == "score" && len(part) > 6 && part[:6] == "score." }
