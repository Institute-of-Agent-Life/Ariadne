package simulate

import (
	"encoding/json"
	"fmt"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const (
	batch     = 200
	most      = 5000 // replicates of one scenario
	fixed     = 600  // replicates of a scenario that is meant to go wrong
	atLeast   = 400
	hopeless  = 1000 // replicates without one usable estimate
	maxPeople = 100_000
	maxNames  = 32
)

// Plan says what is simulated and what counts as passing, before anything runs.
type Plan struct {
	Analysis        refs.Ref    `json:"analysis"`
	Generator       Generator   `json:"generator"`
	Scenarios       []Scenario  `json:"scenarios"`
	Alpha           json.Number `json:"alpha"`
	CILevel         json.Number `json:"ci_level"`
	Seed            *uint64     `json:"seed"`
	Caps            Caps        `json:"caps"`
	Precision       Precision   `json:"precision"`
	DiscriminateMin json.Number `json:"discriminate_min"`
}

// Caps are totals over all versions of a plan that share their replicates. Reps
// holds for each scenario.
type Caps struct {
	Reps       int   `json:"reps"`
	CostMicros int64 `json:"cost_micros"`
	Minutes    int   `json:"minutes"`
}

type Precision struct {
	MinValid        int         `json:"min_valid"`
	MaxInvalidShare json.Number `json:"max_invalid_share"`
	MCSEPower       json.Number `json:"mc_se_power"`
}

type Scenario struct {
	ID       string      `json:"id"`
	Kind     string      `json:"kind"`
	Params   Setting     `json:"params"`
	Truth    json.Number `json:"truth"`
	Expected Expected    `json:"expected"`
	Gate     *bool       `json:"gate"`
}

// Expected says how the analysis has to behave: give estimates that are right, or
// fail, warn or miss the truth in the way that is named.
type Expected struct {
	Mode     string       `json:"mode"`
	Class    *string      `json:"class"`
	Flag     *string      `json:"flag"`
	MinShare *json.Number `json:"min_share"`
	Sign     *string      `json:"sign"`
}

// required are the kinds that a plan needs to pass.
var required = []string{"null_effect", "known_effect", "missing", "low_quality"}

// setup is a plan with all that it refers to, checked and ready to run.
type setup struct {
	ref      refs.Ref
	plan     Plan
	analysis design.Analysis
	reading  design.Reading
	manifest baseline.Manifest
	terms    string // the file with the other terms, if the script writes one
	streams  []stream
	binding  string
	base     map[string]json.RawMessage // of the manifest of each replicate
	sources  []map[string]any           // its files

	alpha, level, precision, invalid, least float64
	bounds                                  *[2]float64
	quantiles                               quantiles
}

// stream is a sequence of replicates: those of a scenario, or those of one
// mechanism under one condition.
type stream struct {
	key                  string
	scenario             *Scenario
	truth, share         float64
	basis                Basis
	condition, mechanism string
	world                world
}

func one[T comparable](x T, of ...T) bool { return slices.Contains(of, x) }

func invalid(field string) error { return fmt.Errorf("%w：%s", refs.ErrInvalid, field) }

// number refuses what a float cannot tell from zero, since zero has a meaning of
// its own here.
func number(n json.Number, ok func(float64) bool) (float64, bool) {
	x, err := strconv.ParseFloat(n.String(), 64)
	digits, _, _ := strings.Cut(strings.ToLower(n.String()), "e")
	lost := x == 0 && strings.ContainsAny(digits, "123456789")
	return x, err == nil && !math.IsNaN(x) && !lost && ok(x)
}

func share(x float64) bool   { return x > 0 && x < 1 }
func portion(x float64) bool { return x >= 0 && x <= 1 }

// finite leaves room for sums and differences of all numbers that it accepts.
func finite(x float64) bool { return math.Abs(x) <= 1e300 }

// level is a share that has a critical value which can be worked out.
func level(x float64) bool { return x >= minAlpha && x <= 1-minAlpha }

// clear refuses a name that does not look like what it is. Nobody could tell two
// names apart that differ in a character without width.
func clear(name string) bool {
	hidden := strings.ContainsFunc(name, func(r rune) bool {
		return r != ' ' && unicode.IsSpace(r) || unicode.IsControl(r) ||
			unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
	})
	return name != "" && len(name) <= 200 && utf8.ValidString(name) && !hidden && strings.Join(strings.Fields(name), " ") == name
}

func names(list []string) bool {
	if len(list) > maxNames {
		return false
	}
	for i, x := range list {
		if !clear(x) || strings.Contains(x, "/") || slices.Contains(list[:i], x) {
			return false
		}
	}
	return true
}

// prepare checks a plan against the analysis and the design that it is about.
func prepare(r *design.Reader, p Plan) (*setup, error) {
	x := &setup{plan: p, quantiles: quantiles{}}
	var err error
	if x.analysis, err = r.Analysis(p.Analysis); err != nil {
		return nil, err
	}
	if err = json.Unmarshal(x.analysis.Manifest, &x.manifest); err != nil {
		return nil, refs.ErrDamaged
	}
	var d *design.Design
	if x.analysis.Design != nil {
		got, err := r.Design(*x.analysis.Design)
		if err != nil {
			return nil, err
		}
		if x.reading, err = r.Predictions(got); err != nil {
			return nil, err
		}
		d = &got
	}
	for _, step := range []func() error{x.numbers, x.outputs, func() error { return x.scenarios(d) }, func() error { return x.cells(d) }, x.template} {
		if err = step(); err != nil {
			return nil, err
		}
	}
	x.binding, err = p.binding()
	return x, err
}

func (x *setup) numbers() error {
	p := x.plan
	for _, n := range []struct {
		name  string
		value json.Number
		ok    func(float64) bool
		to    *float64
	}{
		{"alpha", p.Alpha, level, &x.alpha}, {"ci_level", p.CILevel, share, &x.level},
		{"precision.mc_se_power", p.Precision.MCSEPower, share, &x.precision},
		{"precision.max_invalid_share", p.Precision.MaxInvalidShare, portion, &x.invalid},
		{"discriminate_min", p.DiscriminateMin, share, &x.least},
	} {
		var ok bool
		if *n.to, ok = number(n.value, n.ok); !ok {
			return invalid(n.name)
		}
	}
	switch {
	case p.Seed == nil:
		return invalid("seed")
	case p.Precision.MinValid < 1 || p.Precision.MinValid > most:
		return invalid("precision.min_valid")
	case p.Caps.Reps < 1:
		return invalid("caps.reps")
	case p.Caps.CostMicros < 0:
		return invalid("caps.cost_micros")
	case p.Caps.Minutes < 1 || p.Caps.Minutes > 366*24*60:
		return invalid("caps.minutes")
	}
	var ok bool
	if x.bounds, ok = limits(x.analysis.Primary.Equivalence); !ok {
		return invalid("analysis.primary.equivalence")
	}
	return nil
}

// limits reads the bounds of a test of equivalence, if it is one.
func limits(n *[2]json.Number) (*[2]float64, bool) {
	if n == nil {
		return nil, true
	}
	a, low := number(n[0], finite)
	b, high := number(n[1], finite)
	return &[2]float64{a, b}, low && high && a < b
}

// outputs finds the report with the terms besides the main one, however the
// manifest spells its path and whether a command writes it or prints it. There
// is at most one, next to the main report. An analysis that tests several terms,
// or that is expected to warn, has to give it.
func (x *setup) outputs() error {
	var decl estmodel.Declaration
	if json.Unmarshal(x.analysis.Decl, &decl) != nil {
		return refs.ErrDamaged
	}
	name := path.Join(path.Dir(decl.Output), "terms.json")
	for _, s := range x.manifest.Steps {
		products := s.Outputs
		if s.Stdout != nil {
			products = append(slices.Clone(products), *s.Stdout)
		}
		for _, p := range products {
			if !strings.EqualFold(path.Base(path.Clean(p)), "terms.json") {
				continue
			}
			// Read from one place only, or a warning elsewhere would go unheard.
			if path.Clean(p) != name || x.terms != "" {
				return invalid("analysis.manifest.outputs." + p)
			}
			x.terms = name
		}
	}
	warns := slices.ContainsFunc(x.plan.Scenarios, func(s Scenario) bool { return s.Expected.Mode == "flags" })
	if x.terms == "" && (warns || len(x.others()) > 0) {
		return invalid("analysis.manifest.outputs." + name)
	}
	return nil
}

// others are the terms that the analysis tests besides the main one.
func (x *setup) others() []string {
	out := []string{}
	for _, c := range x.analysis.Comparisons {
		if t := c.Contrast.Term; t != x.analysis.Primary.Contrast.Term && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

var className = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

func (x *setup) scenarios(d *design.Design) error {
	ids := []string{}
	for _, s := range x.plan.Scenarios {
		ids = append(ids, s.ID)
	}
	if len(ids) == 0 || !names(ids) {
		return invalid("scenarios.id")
	}
	groups, err := x.groups(d)
	if err != nil {
		return err
	}
	gates, nulls := map[string]bool{}, map[float64]bool{}
	for i := range x.plan.Scenarios {
		s := &x.plan.Scenarios[i]
		at := "scenarios." + s.ID
		truth, ok := number(s.Truth, finite)
		if !ok {
			return invalid(at + ".truth")
		}
		if s.Gate == nil {
			return invalid(at + ".gate")
		}
		least, ok := s.Expected.check()
		if !ok {
			return invalid(at + ".expected")
		}
		if s.Expected.Mode != "estimates" && x.plan.Precision.MinValid > fixed {
			return invalid("precision.min_valid") // these stop before that many
		}
		w, effect, err := x.plan.Generator.scenario(s.Params, groups)
		if err != nil {
			return invalid(at + "." + err.Error())
		}
		basis := w.basis(effect, *x.plan.Seed, s.ID)
		if !basis.shows(s.Kind) {
			return invalid(at + ".params")
		}
		// Zero, the sign and an effect that nothing disturbs have to be exact. Only
		// a product of shares may differ in its last digits.
		right := basis.truth(s.Expected.Mode)
		if truth != right && (right == basis.Effect || math.Abs(truth-right) > 1e-9*math.Abs(right)) {
			return invalid(at + ".truth")
		}
		truth = right
		if !x.fits(s, truth, basis) {
			return invalid(at)
		}
		if s.Expected.Mode == "estimates" && *s.Gate {
			gates[s.Kind] = true
			if s.Kind == "null_effect" {
				nulls[truth] = true
			}
		}
		x.streams = append(x.streams, stream{key: s.ID, scenario: s, truth: truth, share: least, basis: basis, world: w})
	}
	// Both ends of an equivalence test need a scenario of their own.
	if !gates["known_effect"] || !gates["null_effect"] || x.bounds != nil && len(nulls) != 2 {
		return invalid("scenarios.gate")
	}
	return nil
}

// check allows each mode its own members only.
func (e Expected) check() (float64, bool) {
	least := 0.0
	if e.MinShare != nil {
		var ok bool
		if least, ok = number(*e.MinShare, func(v float64) bool { return v > 0 && v <= 1 }); !ok {
			return 0, false
		}
	}
	given := [4]bool{e.Class != nil, e.Flag != nil, e.Sign != nil, e.MinShare != nil}
	switch e.Mode {
	case "estimates":
		return 0, given == [4]bool{}
	case "fails":
		return least, given == [4]bool{true, false, false, true} && className.MatchString(*e.Class) && least == 0.99
	case "flags":
		return least, given == [4]bool{false, true, false, true} && clear(*e.Flag)
	case "biased":
		return least, given == [4]bool{false, false, true, true} && one(*e.Sign, "positive", "negative")
	}
	return 0, false
}

// fits holds a scenario to its kind. The truth of the null hypothesis is a bound
// when the test is one of equivalence, and zero otherwise.
func (x *setup) fits(s *Scenario, truth float64, b Basis) bool {
	straight := b.Expected != nil && *b.Expected == b.Effect
	mode, equivalence := s.Expected.Mode, x.bounds != nil
	switch s.Kind {
	case "null_effect":
		null := truth == 0
		if equivalence {
			null = truth == x.bounds[0] || truth == x.bounds[1]
		}
		return mode == "estimates" && straight && null
	case "known_effect":
		return mode == "estimates" && straight && (truth == 0) == equivalence
	case "missing":
		return mode != "fails"
	case "low_quality":
		return mode != "estimates"
	}
	return one(s.Kind, "imbalance", "misunderstood", "custom")
}

// cells adds a stream for each mechanism under each condition.
func (x *setup) cells(d *design.Design) error {
	g := x.plan.Generator.Params
	if len(g.Mechanisms) == 0 && len(g.Conditions) == 0 {
		return nil
	}
	if d == nil {
		return invalid("generator.params.mechanisms")
	}
	if !x.reading.Distinguishable {
		return &design.Refused{Reasons: []string{"not_distinguishable"}}
	}
	if left := x.analysis.Uncovered(x.reading); len(left) > 0 {
		return invalid("analysis.comparisons." + strings.Join(left, "、"))
	}
	ids, conditions := []string{}, []string{}
	for _, m := range d.Mechanisms {
		if g.Mechanisms[m.ID] == nil {
			return invalid("generator.params.mechanisms." + m.ID)
		}
		ids = append(ids, m.ID)
	}
	for _, c := range g.Conditions {
		conditions = append(conditions, c.ID)
	}
	for _, o := range x.reading.Observations {
		at := "design.predictions." + o.Rule.ReportTerm
		if _, ok := limits(o.Rule.Equivalence); !ok {
			return invalid(at + ".equivalence")
		}
		if o.Rule.Alpha != nil {
			if _, ok := number(*o.Rule.Alpha, level); !ok {
				return invalid(at + ".alpha")
			}
		}
	}
	if len(ids) != len(g.Mechanisms) || !names(ids) {
		return invalid("generator.params.mechanisms")
	}
	if len(conditions) == 0 || !names(conditions) {
		return invalid("generator.params.conditions")
	}
	groups, err := x.groups(d)
	if err != nil {
		return err
	}
	for _, c := range g.Conditions {
		for _, m := range ids {
			w, err := x.plan.Generator.condition(c.Params, m, groups)
			if err != nil {
				return invalid("generator.params.conditions." + c.ID + "." + err.Error())
			}
			x.streams = append(x.streams, stream{key: c.ID + "/" + m, condition: c.ID, mechanism: m, world: w})
		}
	}
	return nil
}

// groups names the two groups, the one that the main term stands for first. With
// a design they are two levels of the factor that has the term. A plan may repeat
// them but not turn them around, or its true effect would have the wrong sign.
func (x *setup) groups(d *design.Design) ([2]string, error) {
	term, given := x.analysis.Primary.Contrast.Term, x.plan.Generator.Params.Groups
	refused := invalid("generator.params.groups")
	if d != nil {
		others := []string{}
		for _, f := range d.Factors {
			at := slices.IndexFunc(f.Levels, func(l design.Level) bool { return l.ID == term })
			if at < 0 {
				continue
			}
			if len(others) > 0 {
				return [2]string{}, refused // two factors have it
			}
			for i, l := range f.Levels {
				if i != at {
					others = append(others, l.ID)
				}
			}
		}
		if given == nil && len(others) == 1 {
			given = []string{term, others[0]}
		}
		if len(given) == 2 && !slices.Contains(others, given[1]) {
			return [2]string{}, refused
		}
	}
	if len(given) != 2 || !names(given) || given[0] != term {
		return [2]string{}, refused
	}
	return [2]string{given[0], given[1]}, nil
}

// keys names the streams of a plan.
func (p Plan) keys() []string {
	out := []string{}
	for _, s := range p.Scenarios {
		out = append(out, s.ID)
	}
	for _, c := range p.Generator.Params.Conditions {
		for m := range p.Generator.Params.Mechanisms {
			out = append(out, c.ID+"/"+m)
		}
	}
	return out
}

// binding sums up all that a replicate depends on. The caps and the target of the
// precision only say how many there are, so a new version of the plan that
// changes nothing else goes on with the replicates of the one before.
func (p Plan) binding() (string, error) {
	p.Caps, p.Precision.MCSEPower = Caps{}, "0"
	b, err := refs.Canonical(map[string]any{"generator": version, "plan": p})
	return fs.Hash(b), err
}
