package groupcheck

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Origin is the check that a group was picked from, and what was picked.
type Origin struct {
	Run              string   `json:"run"`
	RunSHA256        string   `json:"run_sha256"`
	Name             string   `json:"name"`
	DefinitionSHA256 string   `json:"definition_sha256"`
	Selected         []string `json:"selected"`
}

// Condition compares one number or text of a product.
type Condition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value any    `json:"value"` // a float64 or a string
}

type Dynamic struct {
	All         []Condition `json:"all"`
	RuleVersion int         `json:"rule_version"`
}

type Exception struct {
	Product string `json:"product"`
	Action  string `json:"action"`
	Reason  string `json:"reason"`
}

// Group is one version of a group of products. It is followed in two ways: as the
// fixed list, and as whatever meets the conditions.
type Group struct {
	Origin     Origin      `json:"origin"`
	Fixed      []string    `json:"fixed"`
	Dynamic    Dynamic     `json:"dynamic"`
	Exceptions []Exception `json:"exceptions"`
	CreatedAt  time.Time   `json:"created_at"`
}

// GroupDraft is what a researcher saves.
type GroupDraft struct {
	ID          string      `json:"id"`
	BaseVersion int         `json:"base_version"`
	Run         string      `json:"run"`
	RunSHA256   string      `json:"run_sha256"`
	Selected    []string    `json:"selected"`
	All         []Condition `json:"all"`
	Exceptions  []Exception `json:"exceptions"`
}

const (
	Include = "include"
	Exclude = "exclude"

	share      = "effective_variation.share"
	looDiff    = "leave_one_out.diff"
	cleanDiff  = "clean_swap.diff"
	ofProducts = "products."
)

// SaveGroup saves both ways of following a group as one version. A version that was
// not based on the latest one is refused with *refs.Stale.
func (s *Store) SaveGroup(study refs.Study, by refs.Actor, request string, d GroupDraft) (Group, refs.Ref, error) {
	var c *Check
	r := refs.Request{Study: study, ID: request, Op: "groupcheck.group", Body: d, By: by, Locks: ours}
	return put(s, r, groupKind, d.ID, d.BaseVersion, func() (err error) {
		if c, err = Verify(s.Runs, s.Workspace, study, d.Run, d.RunSHA256); err != nil {
			return err
		}
		return d.check(c)
	}, func(tx *refs.Tx) (Group, error) {
		selected := slices.Sorted(slices.Values(d.Selected))
		return Group{Origin{d.Run, d.RunSHA256, c.Report.Name, c.Report.DefinitionSHA256, selected}, selected,
			Dynamic{d.All, 1}, append([]Exception{}, d.Exceptions...), tx.At()}, nil
	})
}

func (d GroupDraft) check(c *Check) error {
	seen := map[string]bool{}
	for _, p := range d.Selected {
		if _, ok := c.Report.LeaveOneOut[p]; !ok || seen[p] {
			return invalid("selected." + p)
		}
		seen[p] = true
	}
	if len(d.Selected) == 0 {
		return invalid("selected")
	}
	if len(d.All) == 0 {
		return invalid("all")
	}
	for _, x := range d.All {
		if !x.valid(c) {
			return invalid("all." + x.Field)
		}
	}
	for _, x := range d.Exceptions {
		at := x.Action + " " + x.Product
		if c.products[x.Product] == nil || x.Action != Include && x.Action != Exclude || blank(x.Reason) || seen[at] {
			return invalid("exceptions." + x.Product)
		}
		seen[at] = true
	}
	return nil
}

func (x Condition) valid(c *Check) bool {
	number, isNumber := x.Value.(float64)
	_, isText := x.Value.(string)
	if !isText && (!isNumber || math.IsNaN(number) || math.IsInf(number, 0)) {
		return false
	}
	if !slices.Contains([]string{"<", "<=", ">", ">=", "=", "!="}, x.Op) || isText && x.Op != "=" && x.Op != "!=" {
		return false
	}
	if column, ok := strings.CutPrefix(x.Field, ofProducts); ok {
		for _, row := range c.products {
			if _, ok = row[column]; !ok {
				return false
			}
		}
		return true
	}
	return isNumber && (x.Field == share || x.Field == looDiff || x.Field == cleanDiff)
}

// value is what a check knows of a product, or nil when it knows nothing.
func (c *Check) value(product, field string) any {
	var x *float64
	switch field {
	case share:
		x = c.Report.EffectiveVariation.Products[product].Share
	case looDiff:
		x = c.Report.LeaveOneOut[product].Diff
	case cleanDiff:
		if c.Report.CleanSwap != nil {
			x = c.Report.CleanSwap.Products[product].Diff
		}
	default:
		if text := c.products[product][strings.TrimPrefix(field, ofProducts)]; !blank(text) {
			return text
		}
	}
	if x == nil {
		return nil
	}
	return *x
}

// holds says whether a product meets the condition. Known is false when there is
// nothing to compare, or a number too small to be one. A cell of the table counts as a number only against a number.
func (x Condition) holds(c *Check, product string) (value any, holds, known bool) {
	value = c.value(product, x.Field)
	order := 0
	switch want := x.Value.(type) {
	case string:
		text, ok := value.(string)
		if !ok {
			return nil, false, false
		}
		order = strings.Compare(text, want)
	case float64:
		if text, ok := value.(string); ok {
			number, err := strconv.ParseFloat(text, 64)
			if err != nil || !finite(number) || shrunk(text, number) {
				return nil, false, false
			}
			value = number
		}
		number, ok := value.(float64)
		if !ok {
			return nil, false, false
		}
		order = cmp.Compare(number, want)
	}
	switch x.Op {
	case "<":
		holds = order < 0
	case "<=":
		holds = order <= 0
	case ">":
		holds = order > 0
	case ">=":
		holds = order >= 0
	case "=":
		holds = order == 0
	case "!=":
		holds = order != 0
	}
	return value, holds, true
}

// Why a product is no longer in a group.
const (
	Absent          = "absent_from_sample"
	ConditionFailed = "condition_failed"
	Excepted        = "exception"
)

type Exit struct {
	Reason string `json:"reason"`
	Field  string `json:"field,omitempty"`
	Value  any    `json:"value,omitempty"` // in the new run
}

type Branch struct {
	Persistent []string        `json:"persistent"`
	New        []string        `json:"new"`
	Exited     map[string]Exit `json:"exited"`
	// Undetermined names the field that a condition needs and the run does not have.
	Undetermined map[string]string `json:"undetermined"`
}

// Measure is what one check says of a product, and nil says that it was not in the
// sample.
type Measure struct {
	Share       *float64 `json:"share"`
	LeaveOneOut Refit    `json:"leave_one_out"`
	CleanSwap   *Cleaned `json:"clean_swap"`
}

type Followed struct {
	Origin *Measure `json:"origin"`
	Now    *Measure `json:"now"`
}

type Tracking struct {
	Group     refs.Ref            `json:"group"`
	Run       string              `json:"run"`
	RunSHA256 string              `json:"run_sha256"`
	Fixed     Branch              `json:"fixed"`
	Dynamic   Branch              `json:"dynamic"`
	Products  map[string]Followed `json:"products"`
}

func (c *Check) measure(product string) *Measure {
	r := c.Report
	loo, ok := r.LeaveOneOut[product]
	if !ok {
		return nil
	}
	m := &Measure{Share: r.EffectiveVariation.Products[product].Share, LeaveOneOut: loo}
	if r.CleanSwap != nil {
		if x, ok := r.CleanSwap.Products[product]; ok {
			m.CleanSwap = &x
		}
	}
	return m
}

// Group reads one version, or the latest one when version is zero. Like every reader
// of the journal it finishes a change that a crash cut short, and starts none.
func (s *Store) Group(study refs.Study, id string, version int) (g Group, ref refs.Ref, err error) {
	err = s.Journal.Read(study, []refs.Lock{refs.Reasoning}, func(v *refs.View) error {
		x, err := stored(v, groupKind, id, version)
		if err == nil {
			ref = x.Ref
			g, err = refs.Read[Group](x)
		}
		return err
	})
	return g, ref, err
}

// Track shows what became of a group in another check. Both ways start from the list
// that was picked then, also the dynamic one: only so can an exception be the reason
// why a product left. Tracking the check that the group came from shows where the
// conditions and the list differ to begin with. The result shows estimates.
func (s *Store) Track(study refs.Study, id string, version int, run, sha256 string) (*Tracking, error) {
	g, ref, err := s.Group(study, id, version)
	if err != nil {
		return nil, err
	}
	then, err := Verify(s.Runs, s.Workspace, study, g.Origin.Run, g.Origin.RunSHA256)
	if err != nil {
		return nil, err
	}
	now, err := Verify(s.Runs, s.Workspace, study, run, sha256)
	if err != nil {
		return nil, err
	}
	if differ := then.Metric.differ(now.Metric); len(differ) > 0 {
		return nil, &Refusal{"not_comparable", differ, "两次群体检查量的不是同一件事"}
	}
	t := &Tracking{Group: ref, Run: run, RunSHA256: sha256, Fixed: now.fixed(g), Dynamic: now.dynamic(g), Products: map[string]Followed{}}
	for _, list := range [][]string{g.Fixed, t.Dynamic.New, sorted(t.Dynamic.Undetermined)} {
		for _, p := range list {
			t.Products[p] = Followed{then.measure(p), now.measure(p)}
		}
	}
	return t, nil
}

func (m Metric) differ(n Metric) []string {
	out := []string{}
	for _, x := range []struct {
		field string
		same  bool
	}{
		{"name", m.Name == n.Name}, {"definition_sha256", m.DefinitionSHA256 == n.DefinitionSHA256}, {"estimand", m.Estimand == n.Estimand},
		{"settings_sha256", m.SettingsSHA256 == n.SettingsSHA256}, {"level", m.Level == n.Level},
	} {
		if !x.same {
			out = append(out, x.field)
		}
	}
	return out
}

func newBranch() Branch {
	return Branch{Persistent: []string{}, New: []string{}, Exited: map[string]Exit{}, Undetermined: map[string]string{}}
}

func (c *Check) fixed(g Group) Branch {
	b := newBranch()
	for _, p := range g.Fixed {
		if _, ok := c.Report.LeaveOneOut[p]; ok {
			b.Persistent = append(b.Persistent, p)
		} else {
			b.Exited[p] = Exit{Reason: Absent}
		}
	}
	return b
}

func (c *Check) dynamic(g Group) Branch {
	b := newBranch()
	for _, p := range g.Origin.Selected {
		if _, ok := c.Report.LeaveOneOut[p]; !ok {
			b.Exited[p] = Exit{Reason: Absent}
		}
	}
	for _, p := range sorted(c.Report.LeaveOneOut) {
		exit, missing := g.decide(c, p)
		was := slices.Contains(g.Origin.Selected, p)
		switch {
		case missing != "":
			b.Undetermined[p] = missing
		case exit == nil && was:
			b.Persistent = append(b.Persistent, p)
		case exit == nil:
			b.New = append(b.New, p)
		case was:
			b.Exited[p] = *exit
		}
	}
	return b
}

// decide says why a product is not in the group, or which field nobody knows. One
// condition that fails is enough, whatever is unknown about the others.
func (g Group) decide(c *Check, product string) (exit *Exit, missing string) {
	excepted := func(action string) bool {
		return slices.ContainsFunc(g.Exceptions, func(x Exception) bool { return x.Product == product && x.Action == action })
	}
	if excepted(Exclude) {
		return &Exit{Reason: Excepted}, ""
	}
	if excepted(Include) {
		return nil, ""
	}
	for _, x := range g.Dynamic.All {
		value, holds, known := x.holds(c, product)
		if !known {
			missing = cmp.Or(missing, x.Field)
		} else if !holds {
			return &Exit{ConditionFailed, x.Field, value}, ""
		}
	}
	return nil, missing
}
