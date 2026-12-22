package explain

import (
	"cmp"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Combination is a value for each lever, in the order of the levers.
type Combination []string

// Constraint allows only some values of some levers where When holds.
type Constraint struct {
	When  map[string]string   `json:"when"`
	Allow map[string][]string `json:"allow"`
}

// Coverage is a declaration of the settings that a claim should hold in. The
// core adds what each lever changes, all that must stay equal, and the direction.
type Coverage struct {
	Base        refs.Ref     `json:"base"`
	Term        string       `json:"term"`
	Levers      []Lever      `json:"levers"`
	Constraints []Constraint `json:"constraints"`
	Fixed       profile      `json:"fixed"`
	Direction   string       `json:"direction"`
	Legal       int          `json:"legal"`
}

// Directions of the estimate of the base.
const (
	Positive = "positive"
	Negative = "negative"
	None     = "none"
)

// States of a legal combination.
const (
	Same     = "same"
	Opposite = "opposite"
	Zero     = "zero"
	Conflict = "conflict"
	NoResult = "no_result"
)

const (
	maxRaw    = 1 << 20 // combinations before constraints
	maxListed = 4096    // legal ones that are listed one by one
)

// CoverageRequest is what the researcher declares.
type CoverageRequest struct {
	RequestID   string       `json:"request_id"`
	ID          string       `json:"id"`
	BaseVersion int          `json:"base_version"`
	Base        refs.Ref     `json:"base"`
	Term        string       `json:"term"`
	Levers      []LeverSpec  `json:"levers"`
	Constraints []Constraint `json:"constraints"`
}

// Declare records the settings to be covered. Only the researcher may do so.
func (s *Store) Declare(study refs.Study, by refs.Actor, r CoverageRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	if s.Journal == nil {
		return refs.Object{}, refs.ErrInvalid
	}
	// The gate may need the locks of the study, so the base is read before. A
	// request that was carried out returns its result even if that fails now.
	c, cause := s.declaration(study, r)
	w := refs.Request{Study: study, ID: r.RequestID, Op: "coverage", Body: r, By: by, Locks: []refs.Lock{refs.Models}}
	out, err := s.Journal.Write(w, func(tx *refs.Tx) error {
		if cause != nil {
			return cause
		}
		_, err := tx.Put("coverage", r.ID, r.BaseVersion, c)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return out.Outputs[0], nil
}

func (s *Store) declaration(study refs.Study, r CoverageRequest) (*Coverage, error) {
	c := &Coverage{Base: r.Base, Term: r.Term, Constraints: r.Constraints}
	if c.Constraints == nil {
		c.Constraints = []Constraint{}
	}
	x, err := s.base(study, r.Base)
	if err != nil {
		return nil, err
	}
	defer x.Close()
	if x.Manifest.Target.Term != r.Term {
		return nil, &Error{Code: "unknown_term", Fields: []string{r.Term}}
	}
	if c.Levers, err = x.resolve(r.Levers); err != nil {
		return nil, err
	}
	legal, err := c.combinations()
	if err != nil {
		return nil, err
	}
	c.Legal = len(legal)
	seen := x.observe(c.Levers)
	if seen.reason != "" {
		return nil, &Error{Code: "base_unusable", Fields: []string{seen.reason}}
	}
	for i, l := range c.Levers {
		if !slices.Contains(l.Values, seen.at[i]) {
			return nil, &Error{Code: "base_unusable", Fields: []string{"levers." + l.ID}}
		}
	}
	if !c.allows(seen.at) {
		return nil, &Error{Code: "base_unusable", Fields: []string{"constraints"}}
	}
	if len(seen.off) > 0 {
		return nil, &Error{Code: "base_unusable", Fields: seen.off}
	}
	c.Fixed = seen.profile
	c.Direction = [3]string{Negative, None, Positive}[seen.estimate.Sign()+1]
	return c, nil
}

// base opens the run that a declaration starts from, exactly as it was.
func (s *Store) base(study refs.Study, r refs.Ref) (*source, error) {
	if r.Kind != "run" || r.Study != study || r.Version != 0 {
		return nil, refs.ErrKind
	}
	x, err := s.open(study, r.ID)
	if err != nil {
		return nil, err
	}
	if x.RunSHA256() != r.SHA256 {
		x.Close()
		return nil, refs.ErrDigest
	}
	return x, nil
}

// combinations lists the legal ones. The size is known before any is made.
func (c *Coverage) combinations() ([]Combination, error) {
	raw := 1
	values := map[string][]string{}
	for _, l := range c.Levers {
		if len(l.Values) == 0 || len(l.Values) > maxRaw/raw {
			return nil, &Error{Code: "too_many_combinations", Fields: []string{l.ID}}
		}
		raw *= len(l.Values)
		values[l.ID] = l.Values
	}
	for i, x := range c.Constraints {
		bad := len(x.When) == 0 || len(x.Allow) == 0
		for id, v := range x.When {
			bad = bad || !slices.Contains(values[id], v)
		}
		for id, list := range x.Allow {
			bad = bad || len(list) == 0 || slices.ContainsFunc(list, func(v string) bool { return !slices.Contains(values[id], v) })
		}
		if bad {
			return nil, &Error{Code: "invalid_constraint", Fields: []string{fmt.Sprintf("constraints[%d]", i)}}
		}
	}
	out := []Combination{}
	for n := range raw {
		at := make(Combination, len(c.Levers))
		for i := len(c.Levers) - 1; i >= 0; i-- {
			v := c.Levers[i].Values
			at[i], n = v[n%len(v)], n/len(v)
		}
		if c.allows(at) {
			out = append(out, at)
		}
	}
	if len(out) == 0 {
		return nil, &Error{Code: "invalid_constraint", Fields: []string{"constraints"}}
	}
	return out, nil
}

func (c *Coverage) allows(at Combination) bool {
	value := map[string]string{}
	for i, l := range c.Levers {
		value[l.ID] = at[i]
	}
	for _, x := range c.Constraints {
		holds := true
		for id, v := range x.When {
			holds = holds && value[id] == v
		}
		for id, list := range x.Allow {
			if holds && !slices.Contains(list, value[id]) {
				return false
			}
		}
	}
	return true
}

// Checked is one legal combination with its state and the runs behind it.
type Checked struct {
	At       Combination `json:"at"`
	State    string      `json:"state"`
	Estimate *float64    `json:"estimate"`
	Runs     []string    `json:"runs"`
}

// Incomparable is a run that differs in more than the levers.
type Incomparable struct {
	Run    string   `json:"run"`
	Fields []string `json:"fields"`
}

// Unused is a run that is comparable but gives no number to rely on, or that
// cannot be read at all.
type Unused struct {
	Run    string `json:"run"`
	Reason string `json:"reason"`
}

// Covered says how many of the declared settings were tried, and what they gave.
type Covered struct {
	Legal         int            `json:"legal"`
	Enumerated    bool           `json:"enumerated"`
	Checked       int            `json:"checked"`
	Conflict      int            `json:"conflict"`
	NoResult      int            `json:"no_result"`
	Counts        map[string]int `json:"counts"`
	Combinations  []Checked      `json:"combinations"` // all legal ones, or those with a run
	Uncovered     []Combination  `json:"uncovered"`
	NotComparable []Incomparable `json:"not_comparable"`
	Unused        []Unused       `json:"unused"`
	WorstChecked  *float64       `json:"worst_checked"`
	WorstOverall  *float64       `json:"worst_overall"`
	Bounds        *[2]float64    `json:"bounds"` // only without a direction
	Note          string         `json:"note,omitempty"`
	Sentence      string         `json:"sentence"`
}

// observation is what one run says about the levers. at is empty when it is not
// comparable.
type observation struct {
	run      string
	at       Combination
	profile  profile
	off      []string // correspondences that do not fit the value of a lever
	estimate *big.Rat
	se       *big.Rat
	reason   string // why there is no estimate to use
}

// Coverage counts what the runs of the study show about a declaration.
func (s *Store) Coverage(ref refs.Ref) (*Covered, error) {
	if ref.Kind != "coverage" {
		return nil, refs.ErrKind
	}
	if s.Journal == nil {
		return nil, refs.ErrInvalid
	}
	var c Coverage
	err := s.Journal.Read(ref.Study, []refs.Lock{refs.Models}, func(v *refs.View) error {
		o, err := v.Resolve(ref)
		if err == nil {
			c, err = refs.Read[Coverage](o)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	base, err := s.base(ref.Study, c.Base)
	if err != nil {
		return nil, err
	}
	now := base.observe(c.Levers)
	base.Close()
	if d := c.Fixed.differences(now.profile); len(d) > 0 || now.reason != "" {
		return nil, &Error{Code: "declaration_outdated", Fields: append(d, now.reason)}
	}
	ids, err := s.ids()
	if err != nil {
		return nil, err
	}
	seen, unread := []observation{}, []Unused{}
	for _, id := range ids {
		x, err := s.open(ref.Study, id)
		if e, ok := err.(*Error); ok && e.Code == "study_mismatch" {
			continue
		}
		if err != nil {
			unread = append(unread, Unused{id, err.Error()})
			continue
		}
		seen = append(seen, x.observe(c.Levers))
		x.Close()
	}
	out, err := c.tally(seen)
	if err != nil {
		return nil, err
	}
	out.Unused = append(out.Unused, unread...)
	slices.SortFunc(out.Unused, func(a, b Unused) int { return cmp.Compare(a.Run, b.Run) })
	return out, nil
}

// tally sorts the observations into the legal combinations.
func (c *Coverage) tally(seen []observation) (*Covered, error) {
	legal, err := c.combinations()
	if err != nil {
		return nil, err
	}
	out := &Covered{Legal: len(legal), Enumerated: len(legal) <= maxListed, Counts: map[string]int{}, Combinations: []Checked{},
		Uncovered: []Combination{}, NotComparable: []Incomparable{}, Unused: []Unused{}}
	byKey := map[string][]observation{}
	key := func(at Combination) string { return strings.Join(at, "\x00") }
	for _, o := range seen {
		fields := append(c.Fixed.differences(o.profile), o.off...)
		for i, l := range c.Levers {
			if i >= len(o.at) || !slices.Contains(l.Values, o.at[i]) {
				fields = append(fields, "levers."+l.ID)
			}
		}
		if len(fields) == 0 && !c.allows(o.at) {
			fields = append(fields, "constraints")
		}
		switch {
		case len(fields) > 0:
			slices.Sort(fields)
			out.NotComparable = append(out.NotComparable, Incomparable{o.run, slices.Compact(fields)})
		case o.reason != "":
			out.Unused = append(out.Unused, Unused{o.run, o.reason})
		default:
			byKey[key(o.at)] = append(byKey[key(o.at)], o)
		}
	}
	var low, high *big.Rat
	for _, at := range legal {
		x := c.check(at, byKey[key(at)])
		out.Counts[x.State]++
		switch x.State {
		case NoResult:
			out.NoResult++
		case Conflict:
			out.Conflict++
		default:
			out.Checked++
			b := byKey[key(at)][0].estimate
			if low == nil || b.Cmp(low) < 0 {
				low = b
			}
			if high == nil || b.Cmp(high) > 0 {
				high = b
			}
		}
		if out.Enumerated || x.State != NoResult {
			out.Combinations = append(out.Combinations, x)
		}
		if out.Enumerated && (x.State == NoResult || x.State == Conflict) {
			out.Uncovered = append(out.Uncovered, at)
		}
	}
	complete := out.Enumerated && out.Checked == out.Legal
	if low != nil {
		a, b := float(low), float(high)
		switch c.Direction {
		case Positive:
			out.WorstChecked = &a
		case Negative:
			b = -b + 0 // no negative zero
			out.WorstChecked = &b
		default:
			out.Bounds = &[2]float64{a, b}
		}
		if complete {
			out.WorstOverall = out.WorstChecked
		}
	}
	if !complete {
		out.Note = "未查完"
	}
	out.Sentence = c.sentence(out)
	return out, nil
}

// check gives the state of one combination. Two runs that differ in the estimate
// or its standard error leave it open, whichever sign they have.
func (c *Coverage) check(at Combination, runs []observation) Checked {
	out := Checked{At: at, State: NoResult, Runs: []string{}}
	for _, o := range runs {
		out.Runs = append(out.Runs, o.run)
	}
	if len(runs) == 0 {
		return out
	}
	first := runs[0]
	for _, o := range runs[1:] {
		if o.estimate.Cmp(first.estimate) != 0 || o.se.Cmp(first.se) != 0 {
			out.State = Conflict
			return out
		}
	}
	b := float(first.estimate)
	out.Estimate = &b
	sign := [3]string{Negative, Zero, Positive}[first.estimate.Sign()+1]
	switch {
	case sign == Zero || c.Direction == None:
		out.State = sign
	case sign == c.Direction:
		out.State = Same
	default:
		out.State = Opposite
	}
	return out
}

// sentence never says more than was checked. Only a complete list where every
// legal combination agrees is called unanimous.
func (c *Coverage) sentence(x *Covered) string {
	open := []string{}
	if x.NoResult > 0 {
		open = append(open, fmt.Sprintf("%d 种没有结果", x.NoResult))
	}
	if x.Conflict > 0 {
		open = append(open, fmt.Sprintf("%d 种结果互相冲突", x.Conflict))
	}
	rest := ""
	if len(open) > 0 {
		rest = fmt.Sprintf("；允许的 %d 种中有 %s，未查完", x.Legal, strings.Join(open, "、"))
	}
	if !x.Enumerated {
		rest += fmt.Sprintf("；允许的组合超过 %d 种，没有逐一列出", maxListed)
	}
	switch same := x.Counts[Same]; {
	case x.Checked == 0:
		return "没有可用的已查情形" + rest
	case c.Direction == None:
		return fmt.Sprintf("已查 %d 种，其中 %d 种为正、%d 种为负、%d 种为零；基准估计为零，不判断方向%s", x.Checked, x.Counts[Positive], x.Counts[Negative], x.Counts[Zero], rest)
	case same == x.Legal && x.Enumerated:
		return "全部允许情形同向"
	case same == x.Checked:
		return fmt.Sprintf("已查 %d 种均同向%s", x.Checked, rest)
	}
	return fmt.Sprintf("已查 %d 种，其中 %d 种反向、%d 种为零%s", x.Checked, x.Counts[Opposite], x.Counts[Zero], rest)
}

// profile is everything about a run that a declaration holds fixed, by field.
type profile map[string]string

func (p profile) differences(o profile) []string {
	out := []string{}
	for _, k := range slices.Sorted(maps.Keys(p)) {
		if v, ok := o[k]; !ok || v != p[k] {
			out = append(out, k)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(o)) {
		if _, ok := p[k]; !ok {
			out = append(out, k)
		}
	}
	return out
}
