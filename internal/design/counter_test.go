package design

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// A table of a report that is broken in any way is refused and stops nothing.
func TestBrokenTables(t *testing.T) {
	t.Parallel()
	p := Population{Rows: []Row{{Observe: "a", Group: "fast", Included: true, OutcomeMissing: true, Imputed: true}}, Imputed: []string{"a"}}
	people, draws := "observe_unit,group,included,excluded_by,outcome_missing,imputed\na,fast,1,,1,1\n", "observe_unit,draw,value\na,1,2.5\n"
	check := func(people, draws string) (err error) {
		defer func() {
			if x := recover(); x != nil {
				t.Errorf("panic on %q %q: %v", people, draws, x)
			}
		}()
		return p.Check(Submission{[]byte(people), []byte(draws), &Imputation{1, 1}})
	}
	must(t, check(people, draws))
	for _, bad := range []string{"", "\n", "\"observe_unit,draw\",value\na,1\n", "\"observe_unit,draw,value\"\na\n", "observe_unit,draw\na,1\n", "observe_unit,draw,value\na,1\n", "observe_unit,\"draw,value\"\na,1\n", "value,draw,observe_unit\n2.5,1,a\n"} {
		if check(people, bad) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, bad := range []string{"", "\"observe_unit,group,included,excluded_by,outcome_missing,imputed\"\na\n", "\"observe_unit,group\",included,excluded_by,outcome_missing,imputed\na,1,,1,1\n"} {
		if check(bad, draws) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

type outside map[string]bool

func (o outside) Resolve(r refs.Ref) (refs.Object, error) {
	if !o[r.ID+r.SHA256] {
		return refs.Object{}, refs.ErrNotFound
	}
	return refs.Object{Ref: r}, nil
}

type sampled struct {
	*lab
	formal refs.Ref
}

func (l sampled) domain(normalize string, confirm bool, sources ...refs.Ref) refs.Ref {
	l.t.Helper()
	q := DomainRequest{Head: l.head("", 0), Unit: "person", Normalize: normalize, Confirm: confirm, Reason: "逐项核对"}
	for _, s := range sources {
		q.Sources = append(q.Sources, DomainSource{s, []string{"observe_unit"}})
	}
	o, err := l.SaveDomain(study, me, q)
	must(l.t, err)
	return o.Ref
}

func (l sampled) pilot(id string, keys ...string) refs.Ref {
	l.t.Helper()
	o, err := l.SavePilot(study, me, PilotRequest{l.head(id, 0), Trial{Material: l.refs["material"], Checks: Checks{passed, passed, passed}, Batch: id, Keys: keys}})
	must(l.t, err)
	return o.Ref
}

func (l sampled) state(domain refs.Ref, keys ...string) Independence {
	l.t.Helper()
	x, err := l.Independence(study, domain, l.formal, keys)
	must(l.t, err)
	return x
}

func samples(t testing.TB) sampled {
	l, _ := speed(t)
	l.Seen = views(nil)
	return sampled{l, l.keep("measure", "formal")}
}

// Only a sample that can be compared is called new.
func TestNotNew(t *testing.T) {
	t.Parallel()
	l := samples(t)
	other, log := l.keep("measure", "other"), l.keep("measure", "log")
	good := l.domain("casefold", true, l.formal, log)
	if x := l.state(good, "a"); x.State != "new" {
		t.Error("nothing was seen", x)
	}
	for name, x := range map[string]Independence{
		"unconfirmed domain": l.state(l.domain("casefold", false, l.formal), "a"),
		"sample outside":     l.state(l.domain("casefold", true, other), "a"),
		"no keys":            l.state(good),
		"blank key":          l.state(good, "a", " "),
		"one person twice":   l.state(good, "a", "A"),
	} {
		if x.State != "unverified" {
			t.Error(name, x)
		}
	}
	// Two reports about one source are one batch, with every key of both.
	l.Seen = views{{Source: log, Keys: []string{"x"}, Complete: true, Use: "explore"}, {Source: log, Keys: []string{"A"}, Complete: true, Use: "explore"}}
	if x := l.state(good, "a"); !x.Blocked || len(x.Batches) != 1 || x.Batches[0].Count != 1 {
		t.Error("the second report", x)
	}
	l.Seen = views{{Source: log, Keys: []string{"x"}, Complete: false, Use: "explore"}, {Source: log, Keys: []string{"y"}, Complete: true, Use: "explore"}}
	if x := l.state(good, "a"); x.State != "unverified" {
		t.Error("the first report is incomplete", x)
	}
	l.Seen = views{{Source: log, Keys: []string{"x", " "}, Complete: true, Use: "explore"}}
	if x := l.state(good, "a"); x.State != "unverified" {
		t.Error("somebody seen has no key", x)
	}

	pilot := l.pilot("pilot", "b")
	both := l.domain("casefold", true, l.formal, pilot)
	l.Seen = views{{Domain: &both, Source: pilot, Keys: []string{"a"}, Complete: false, Use: "pilot"}}
	if x := l.state(both, "c"); x.State != "unverified" {
		t.Error("an incomplete report about a pilot", x)
	}
	if x := l.state(both, "a"); !x.Blocked {
		t.Error("a key that only the report has", x)
	}
	if x := l.state(both, "B"); !x.Blocked {
		t.Error("a key that only the pilot has", x)
	}
	l.Seen = views(nil)
	empty := l.pilot("empty")
	if x := l.state(l.domain("casefold", true, l.formal, pilot, empty), "a"); x.State != "unverified" {
		t.Error("a pilot without keys", x)
	}
}

func TestSamePerson(t *testing.T) {
	t.Parallel()
	l := samples(t)
	pilot := l.pilot("pilot", "Straße", "Anna", "ΣΊΣΥΦΟΣ", "\x1ctab\x1f")
	fold, exact, trim := l.domain("casefold", true, l.formal, pilot), l.domain("exact", true, l.formal, pilot), l.domain("trim", true, l.formal, pilot)
	for _, c := range []struct {
		domain refs.Ref
		key    string
		count  int
	}{{fold, "STRASSE", 1}, {fold, "strasse", 1}, {fold, "ANNA", 1}, {fold, "σίσυφος", 1}, {exact, "STRASSE", 0}, {exact, "anna", 0}, {exact, "Straße", 1}, {trim, "tab", 1}, {trim, " Anna ", 1}, {trim, "anna", 0}} {
		if x := l.state(c.domain, c.key); x.Batches[0].Count != c.count || x.Blocked != (c.count > 0) {
			t.Error(c.key, x)
		}
	}
	// One person under two spellings is one overlap.
	if x := l.state(fold, "STRASSE", "Straße", "x"); x.Batches[0].Count != 1 || x.State != "unverified" || !x.Blocked {
		t.Error("two spellings", x)
	}
}

// A batch of another package cannot be the target of a decision here.
func TestAcceptOutside(t *testing.T) {
	t.Parallel()
	l := samples(t)
	batch := func(id, sha string) refs.Ref {
		return refs.Ref{Study: study, Kind: "capture", ID: id, SHA256: strings.Repeat(sha, 64)}
	}
	one, changed, two := batch("one", "a"), batch("one", "b"), batch("two", "c")
	known := outside{}
	for _, r := range []refs.Ref{one, changed, two} {
		known[r.ID+r.SHA256] = true
	}
	l.Journal.External = known
	domain := l.domain("exact", true, l.formal, one, changed, two)
	saw := func(list ...refs.Ref) {
		v := views{}
		for _, r := range list {
			v = append(v, Batch{Source: r, Keys: []string{"a"}, Complete: true, Use: "explore"})
		}
		l.Seen = v
	}
	accept := func(source, domain refs.Ref) {
		t.Helper()
		_, err := l.AcceptOverlap(study, me, AcceptRequest{RequestID: l.head("", 0).RequestID, Source: source, Domain: domain, Reason: "已知重叠"})
		must(t, err)
	}
	saw(one)
	accept(one, domain)
	if x := l.state(domain, "a"); x.State != "overlap" || x.Blocked {
		t.Fatal(x)
	}
	saw(two)
	if x := l.state(domain, "a"); !x.Blocked {
		t.Error("another source", x)
	}
	saw(changed)
	if x := l.state(domain, "a"); !x.Blocked {
		t.Error("another version", x)
	}
	accept(two, domain)
	saw(one, two)
	if x := l.state(domain, "a"); x.Blocked {
		t.Error("the second decision replaced the first", x)
	}
	if x := l.state(l.domain("exact", true, l.formal, one, two), "a"); !x.Blocked {
		t.Error("another domain", x)
	}
	// Nor does it cover a later version of the domain.
	var next DomainRequest
	must(t, l.Read(study, func(r *Reader) error {
		confirmed, err := r.Standing("unit_domain_confirmed", domain, nil)
		must(t, err)
		q := DomainRequest{Head: l.head(domain.ID, 1), Unit: "person", Normalize: "trim", Confirm: true, Reason: "改为去空白", Supersedes: &confirmed.Ref.ID}
		for _, s := range []refs.Ref{l.formal, one, two} {
			q.Sources = append(q.Sources, DomainSource{s, []string{"observe_unit"}})
		}
		next = q
		return nil
	}))
	o, err := l.SaveDomain(study, me, next)
	must(t, err)
	if x := l.state(o.Ref, "a"); !x.Blocked || x.State != "overlap" {
		t.Error("another version of the domain", x)
	}
	accept(one, o.Ref)
	accept(two, o.Ref)
	if x := l.state(o.Ref, "a"); x.Blocked {
		t.Error("decided again", x)
	}
}

// Whatever cannot tell the mechanisms apart names none of them.
func TestJudgeKeepsToTheDesign(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	fits := map[string]string{"unique": "+", "second": "-", "shared": "+"}
	if got := l.page(p).Predictions; got.Judge(fits) != "warm" {
		t.Fatal("the design of the sample", got)
	}
	twin := sample[struct {
		Duplicate struct{ Item, Column, Source string }
	}](t, "variants.json").Duplicate
	for name, change := range map[string]func(*Plan){
		"one group":  func(p *Plan) { p.Cells = []Cell{{Levels: map[string]string{"speed": "slow"}, Removed: true}} },
		"correlated": func(p *Plan) { p.Factors[0].Kind = Measured },
		"copied": func(p *Plan) {
			p.Predictions[1].Item, p.Predictions[1].Column, p.Predictions[1].Source = twin.Item, twin.Column, twin.Source
		},
		"evidence": func(p *Plan) { p.Draft = nil },
	} {
		q := p
		q.Factors, q.Predictions = slices.Clone(p.Factors), slices.Clone(p.Predictions)
		change(&q)
		got := l.page(q).Predictions
		if m := got.Judge(fits); m != "" || got.Distinguishable {
			t.Errorf("%s: %q %v", name, m, codes(got.Missing))
		}
	}
	// Groups that differ in two factors at once compare neither.
	q := manipulated(t, p)
	q.Cells = []Cell{{Levels: map[string]string{"speed": "slow", "urgency": "high"}, Removed: true}, {Levels: map[string]string{"speed": "fast", "urgency": "low"}, Removed: true}}
	if l.page(q).Predictions.Distinguishable {
		t.Error("a diagonal is no contrast")
	}
}

// With three mechanisms, every pair has to be told apart.
func TestThreeMechanisms(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	l.graph.models["third"] = Model{Mediator: "trust", Edges: []Edge{{"a", "speed", "trust"}}}
	p.Mechanisms = append(p.Mechanisms, l.keep("model", "third"))
	draft := l.graph.drafts["draft"]
	draft.Discriminant.Measures = append(draft.Discriminant.Measures, Measure{"trust", []string{"trust"}, ""})
	l.graph.drafts["draft"] = draft
	p.Predictions = slices.Clone(p.Predictions)
	signs := [][3]string{{"+", "-", "0"}, {"-", "+", "0"}, {"+", "+", "+"}, {"0", "0", "+"}}
	for i := range p.Predictions {
		p.Predictions[i].Expected = map[string]string{"warm": signs[i][0], "skill": signs[i][1], "third": signs[i][2]}
		p.Predictions[i].Equivalence = &[2]json.Number{"-0.1", "0.1"}
	}
	if x := l.page(p).Predictions; !x.Distinguishable {
		t.Fatal(codes(x.Missing))
	}
	// One that expects nothing of an observation fits no result of it.
	open := p
	open.Predictions = slices.Clone(p.Predictions)
	open.Predictions[0].Expected = map[string]string{"warm": "+", "skill": "-", "third": Unspecified}
	x := l.page(open).Predictions
	for signs, want := range map[string]string{"+-+0": "warm", "-++0": "skill", "+0++": "", "-0++": "", "00++": "", "+-++": "", "?0++": ""} {
		got := map[string]string{}
		for i, name := range []string{"unique", "second", "shared", "unknown"} {
			got[name] = signs[i : i+1]
		}
		if m := x.Judge(got); m != want {
			t.Errorf("%s: %q", signs, m)
		}
	}
	if m := x.Judge(map[string]string{"unique": Unspecified, "second": "0", "shared": "+", "unknown": "+"}); m != "" {
		t.Errorf("no result of the first: %q", m)
	}
	// Measured at different times, but only the first pair.
	q := p
	q.Factors = slices.Clone(p.Factors)
	q.Factors[0].Kind = Measured
	q.Predictions = slices.Clone(p.Predictions)
	for i, day := range []string{"1", "2", "9", "2"} {
		q.Predictions[i].Occasion = day
	}
	// Which pair is looked at last makes no difference.
	turned := func(p Plan, reason string) {
		t.Helper()
		for range p.Mechanisms {
			p.Mechanisms = slices.Concat(p.Mechanisms[1:], p.Mechanisms[:1])
			equal(t, codes(l.page(p).Predictions.Missing), []string{reason})
		}
	}
	turned(q, "single_correlation")
	q.Predictions[3].Occasion = "3"
	if x := l.page(q).Predictions; !x.Distinguishable {
		t.Error(codes(x.Missing))
	}
	// Two of them expect the same everywhere.
	for i := range p.Predictions {
		p.Predictions[i].Expected = map[string]string{"warm": signs[i][0], "skill": signs[i][1], "third": signs[i][1]}
	}
	turned(p, "no_differing_observation")
}

// The evidence that constructs differ is about those constructs and questions.
func TestEvidenceIsAboutTheseMeasures(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	other := p
	other.Predictions = slices.Clone(p.Predictions)
	other.Predictions[0].Item, other.Predictions[1].Item = "calm", "speed of work"
	l.graph.models["warm2"] = Model{Mediator: "calm"}
	l.graph.models["skill2"] = Model{Mediator: "speed of work"}
	other.Mechanisms = []refs.Ref{l.keep("model", "warm2"), l.keep("model", "skill2")}
	for i := range other.Predictions {
		e := other.Predictions[i].Expected
		other.Predictions[i].Expected = map[string]string{"warm2": e["warm"], "skill2": e["skill"]}
	}
	if x := l.page(other); x.Design.Discriminant == "pass" || x.Predictions.Distinguishable {
		t.Error("evidence about other constructs", x.Design.Discriminant)
	}
	// A mediator that nobody measures yet is not covered by evidence on the other.
	half := p
	half.Predictions = slices.Delete(slices.Clone(p.Predictions), 1, 2)
	draft := l.graph.drafts["draft"]
	draft.Discriminant.Measures = draft.Discriminant.Measures[:1]
	l.graph.drafts["draft"] = draft
	if x := l.page(half); x.Design.Discriminant != Elsewhere {
		t.Error("evidence about one of two", x.Design.Discriminant)
	}
	draft.Discriminant.Measures = append(draft.Discriminant.Measures, Measure{"ability", []string{"ability"}, ""})
	l.graph.drafts["draft"] = draft
	if x := l.page(p); x.Design.Discriminant != "pass" {
		t.Error(x.Design.Discriminant)
	}
	// The same construct asked in another way needs its own evidence.
	ref := l.keep("measure", "kind")
	l.graph.measures["kind"] = Measure{Construct: "warmth", Items: []string{"另一道题"}}
	p.Predictions = slices.Clone(p.Predictions)
	p.Predictions[0].Measure = &ref
	if x := l.page(p); x.Design.Discriminant == "pass" || x.Predictions.Distinguishable {
		t.Error("evidence about another question", x.Design.Discriminant)
	}
}

// A rule that is missing or contradicts itself judges nothing.
func TestOneRuleForEachMeasure(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	try := func(change func([]Prediction) []Prediction) Reading {
		q := p
		q.Predictions = change(slices.Clone(p.Predictions))
		return l.page(q).Predictions
	}
	fits := map[string]string{"unique": "+", "second": "-", "zero": "0"}
	if x := try(func(list []Prediction) []Prediction { list[0].Alpha = nil; return list }); x.Distinguishable || x.Judge(fits) != "" {
		t.Error("no alpha")
	}
	if x := try(func(list []Prediction) []Prediction {
		list[1].Expected = map[string]string{"warm": "0", "skill": "+"}
		return list
	}); x.Distinguishable {
		t.Error("a zero is expected and nothing says what counts as one")
	}
	alias := func(name string, change func(*Prediction)) Reading {
		return try(func(list []Prediction) []Prediction {
			twin := list[0]
			twin.Observation, twin.ReportTerm = name, "term of "+name
			change(&twin)
			return append(list, twin)
		})
	}
	for name, change := range map[string]func(*Prediction){
		"alpha":       func(p *Prediction) { p.Alpha = ptr(json.Number("0.01")) },
		"no alpha":    func(p *Prediction) { p.Alpha = nil },
		"direction":   func(p *Prediction) { p.Direction = "positive" },
		"equivalence": func(p *Prediction) { p.Equivalence = &[2]json.Number{"-1", "1"} },
		"exchanged":   func(p *Prediction) { p.Alpha, p.Equivalence = nil, &[2]json.Number{"0", "0.05"} },
	} {
		if x := alias("alias", change); x.of("unique").Kind != "undetermined" || x.Judge(map[string]string{"unique": "+"}) != "" {
			t.Error("two rules for one measure:", name)
		}
	}
	x := alias("alias", func(p *Prediction) { p.Alpha = ptr(json.Number("0.050")) })
	if !x.Distinguishable {
		t.Fatal("the same number written in another way", codes(x.Missing))
	}
	// The report has to hold exactly the term that is judged.
	a := analysis(t)
	covers := func(terms ...string) []string {
		a.Comparisons = nil
		for _, name := range terms {
			a.Comparisons = append(a.Comparisons, Extra{name, Comparison{Contrast: Contrast{name}}})
		}
		return a.Uncovered(x)
	}
	judged := func(name string) bool {
		return x.Judge(map[string]string{name: "+", "second": "-"}) == "warm"
	}
	for _, c := range []struct{ name, term string }{{"unique", "unique"}, {"alias", "term of alias"}} {
		if covered := len(covers(c.term, "second")) == 0; covered != judged(c.name) {
			t.Errorf("%s: covered %v, judged %v", c.name, covered, judged(c.name))
		}
	}
}

// People who are assigned one by one are not five observations each.
func TestPowerFollowsAllocation(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	a := scenarios(t)["ratio"]
	a.R, a.M, a.Rho, a.Variance, a.Delta, a.TeamLoss, a.PersonLoss, a.MaxUnits, a.Budget = []int{1, 1}, 5, "0", "1", "0.4", "0", "0", 100000, nil
	p.Allocation = &Allocation{"person", "person", nil, nil, false}
	person := l.save(p)
	_, err := l.Power(person, []Assumptions{a}, nil)
	field(t, err, "m")
	a.M = 1
	x, err := l.Power(person, []Assumptions{a}, nil)
	must(t, err)
	equal(t, x.Estimates[0].Forward.Units, []int{99, 99})
	a.M = 5
	p.Allocation = &Allocation{"team", "person", nil, nil, true}
	x, err = l.Power(l.save(p), []Assumptions{a}, nil)
	must(t, err)
	equal(t, x.Estimates[0].Forward.Units, []int{20, 20})
	p.Allocation = nil
	_, err = l.Power(l.save(p), []Assumptions{a}, nil)
	field(t, err, "allocation")
}

func TestFewerThanOneAnswer(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		m      int
		loss   json.Number
		method string
	}{{1, "0", "normal"}, {1, "0.1", "needs_simulation"}, {5, "0.8", "normal"}, {5, "0.8000000000000000000001", "needs_simulation"}, {5, "0.7999999999999999999999", "normal"}, {10, "0.9", "normal"}, {3, "0.66666666666666666666667", "needs_simulation"}} {
		a := scenarios(t)["ratio"]
		a.M, a.PersonLoss, a.Rho, a.Delta = c.m, c.loss, "0", "1"
		x, err := a.Estimate()
		must(t, err)
		if x.Forward.Method != c.method {
			t.Error(c, x.Forward)
		}
	}
}

func TestApproximateRatio(t *testing.T) {
	t.Parallel()
	for _, r := range [][]int{{1, 1}, {1, 2}, {2, 3, 7}, {1, 1, 1, 1, 1}, {5, 1, 5}, {6, 6, 2}} {
		a := scenarios(t)["ratio"]
		a.R, a.Approximate, a.Contrast = r, true, make([]int, len(r))
		a.Contrast[0], a.Contrast[1] = 1, -1
		p, err := a.check()
		must(t, err)
		total, before := 0, make([]int, len(r))
		for _, x := range r {
			total += x
		}
		for q := 1; q <= 600; q++ {
			units, n := p.units(q), 0
			for i, k := range units {
				n += k
				if k < before[i] {
					t.Fatal(r, q, "a group shrank", before, units)
				}
				if off := math.Abs(float64(k) - float64(q*r[i])/float64(total)); off >= float64(len(r)) {
					t.Fatal(r, q, "far from the ratio", units)
				}
			}
			if n != q {
				t.Fatalf("%v: %d units for %d", r, n, q)
			}
			before = units
		}
	}
	// Every budget buys the largest size that it pays for.
	a := scenarios(t)["ratio"]
	a.R, a.Approximate, a.M, a.Rho, a.PersonLoss, a.TeamLoss, a.Fixed, a.Team, a.Person, a.MaxUnits = []int{1, 1}, true, 1, "0", "0", "0", 5, 0, 3, 60
	for budget := int64(60); budget < 200; budget++ {
		a.Budget = &budget
		x, err := a.Estimate()
		must(t, err)
		if want := (budget - 5) / 3; want < 20 {
			if x.Reverse.Feasible {
				t.Fatal(budget, x.Reverse)
			}
		} else if got := x.Reverse; !got.Feasible || int64(*got.Q) != min(want, 60) || got.Units[0]+got.Units[1] != *got.Q || *got.Cost != 5+3*int64(*got.Q) {
			t.Fatal(budget, *got.Q, got.Units, *got.Cost)
		} else {
			near(t, *got.Detectable, (1.959963984540054+0.8416212335729143)*math.Sqrt(1/float64(got.Units[0])+1/float64(got.Units[1])))
		}
	}
}

func rat(s string) *big.Rat { x, _ := new(big.Rat).SetString(s); return x }

func TestHighTail(t *testing.T) {
	t.Parallel()
	near(t, gap(rat("0.999999"), rat("0.99999999")), 0.8585769353518898)
	a := scenarios(t)["ratio"]
	a.R, a.M, a.Rho, a.Variance, a.Delta, a.Sides, a.Alpha, a.Power, a.TeamLoss, a.PersonLoss = []int{1, 1}, 1, "0", "1", "0.2", 1, "0.999999", "0.99999999", "0", "0"
	a.Budget = nil
	x, err := a.Estimate()
	must(t, err)
	if *x.Forward.Q != 37 || *x.Reverse.Q != 37 || *x.Reverse.Detectable > 0.2 {
		t.Error(*x.Forward.Q, x.Reverse)
	}
}

// The checker of the sample shares its method with the formula, so the
// quantiles are also held against a series with many digits.
func TestGapAgainstSeries(t *testing.T) {
	t.Parallel()
	points := []string{"1e-300", "1e-30", "1e-12", "0.000001", "0.001", "0.025", "0.05", "0.2", "0.4", "0.4999999999", "0.5", "0.6", "0.9", "0.95", "0.975", "0.999", "0.999999", "0.99999999", "0.999999999999", "0." + strings.Repeat("9", 30)}
	pairs := [][2]string{}
	for i, low := range points {
		for _, high := range points[i+1:] {
			pairs = append(pairs, [2]string{low, high})
		}
		x := rat(low)
		for _, near := range []string{"1e-15", "1e-9", "1e-6", "1e-4", "0.01", "0.3"} {
			up := new(big.Rat).Mul(x, new(big.Rat).Add(big.NewRat(1, 1), rat(near)))
			if x.Cmp(big.NewRat(1, 2)) > 0 {
				up = new(big.Rat).Add(x, new(big.Rat).Mul(new(big.Rat).Sub(big.NewRat(1, 1), x), rat(near)))
			}
			pairs = append(pairs, [2]string{low, up.FloatString(360)})
		}
	}
	input, err := json.Marshal(pairs)
	must(t, err)
	c := exec.Command("/usr/bin/python3", "-I", "testdata/normal.py")
	c.Stdin, c.Stderr = bytes.NewReader(input), os.Stderr
	out, err := c.Output()
	must(t, err)
	var want []json.Number
	must(t, json.Unmarshal([]byte(strings.ReplaceAll(string(out), `"`, "")), &want))
	worst := 0.0
	for i, p := range pairs {
		w, err := want[i].Float64()
		must(t, err)
		got := gap(rat(p[0]), rat(p[1]))
		if off := math.Abs(got/w - 1); !(off <= 1e-10) {
			t.Errorf("%.40s to %.40s: got %v, want %v", p[0], p[1], got, w)
		} else {
			worst = max(worst, off)
		}
	}
	t.Logf("%d pairs, off by at most %.1e", len(pairs), worst)
}

// More power never takes fewer units, nor does a stricter level.
func TestGapIsMonotone(t *testing.T) {
	t.Parallel()
	list := []*big.Rat{}
	for i := int64(1); i < 400; i++ {
		x := big.NewRat(i, 400)
		list = append(list, x)
	}
	for e := 3; e <= 36; e++ {
		small := rat(fmt.Sprintf("1e-%d", e))
		list = append(list, small, new(big.Rat).Sub(big.NewRat(1, 1), small))
	}
	slices.SortFunc(list, (*big.Rat).Cmp)
	for i, low := range list {
		before := 0.0
		for _, high := range list[i+1:] {
			d := gap(low, high)
			if !(d > before) || math.IsInf(d, 0) {
				t.Fatal(low.FloatString(40), high.FloatString(40), before, d)
			}
			before = d
			if i > 0 && gap(list[i-1], high) <= d {
				t.Fatal("a stricter level asks for less", low.FloatString(40), high.FloatString(40))
			}
		}
	}
}

// What the archive would refuse to run is refused before it is stored.
func TestAnalysisThatCannotRun(t *testing.T) {
	t.Parallel()
	l, _ := speed(t)
	manifest := func(value any, path ...any) func(*Analysis) {
		return func(a *Analysis) { a.Manifest = edit(t, a.Manifest, value, path...) }
	}
	decl := func(value any, path ...any) func(*Analysis) {
		return func(a *Analysis) { a.Decl = edit(t, a.Decl, value, path...) }
	}
	python := []string{"/usr/bin/python3", "-V"}
	for name, change := range map[string]func(*Analysis){
		"no command":       manifest([]any{}, "steps", 0, "pipeline"),
		"empty argv":       manifest([][]string{{}}, "steps", 0, "pipeline"),
		"no time":          manifest(0, "steps", 0, "timeout_seconds"),
		"role of a step":   manifest("adapter", "steps", 0, "role"),
		"same field":       manifest(2, "extract", "estimate", "se_field"),
		"bad expression":   manifest("(", "extract", "block", "start"),
		"no occurrence":    manifest(0, "extract", "n", "occurrence"),
		"output twice":     manifest([]string{"out/sample.csv", "out/sample.csv", "out/model.json"}, "steps", 0, "outputs"),
		"output outside":   manifest([]string{"../sample.csv", "out/model.json"}, "steps", 0, "outputs"),
		"sample not made":  manifest("out/none.csv", "extract", "sample", "file"),
		"no sample":        manifest(nil, "extract", "sample"),
		"two keys":         manifest([]string{"a", "b"}, "extract", "sample", "key_cols"),
		"tolerance":        manifest("-1", "tolerance", "se_abs"),
		"role of a file":   manifest("data", "files", 3, "role"),
		"probe command":    manifest(python, "env_probes", 0, "argv"),
		"probe name":       manifest("other", "env_probes", 0, "name"),
		"script not bound": manifest(nil, "files", 3, "sha256"),
		"bad require":      manifest([]string{"("}, "extract", "block", "require"),
		"weights left out": func(a *Analysis) { a.Decl = []byte(strings.Replace(string(a.Decl), `"weights": null,`, "", 1)) },
		"stage left out":   func(a *Analysis) { a.Decl = edit(t, a.Decl, map[string]int{}, "stage") },
		"version":          decl("ariadne.model-decl/v2", "schema"),
		"no such step":     decl(1, "stage", "step"),
		"no such stage":    decl(1, "stage", "stage"),
		"stage before":     decl(-1, "stage", "stage"),
		"no such engine":   decl("r", "base", "engine"),
		"no terms used":    decl("", "base", "sample"),
		"no inference":     decl("", "base", "inference", "se_type"),
		"no products":      decl("", "base", "products"),
		"unknown weight":   decl("w", "base", "weights"),
		"engines alike": func(a *Analysis) {
			var d struct{ Engines map[string]any }
			must(t, json.Unmarshal(a.Decl, &d))
			a.Decl = edit(t, a.Decl, d.Engines["python"], "engines", "twin")
		},
		"engine command":      decl(python, "engines", "python", "argv"),
		"engine probe":        decl("none", "engines", "python", "probe"),
		"engine version":      decl("(", "engines", "python", "version"),
		"version not caught":  decl("^[0-9.]+$", "engines", "python", "version"),
		"engine file":         decl([]string{"none.py"}, "engines", "python", "files"),
		"unknown flag":        decl(map[string]any{"--color": map[string]any{"red": map[string]any{}}}, "flags"),
		"flag without a use":  decl(map[string]any{"--sample": map[string]any{}}, "flags"),
		"flag of another use": decl(map[string]any{"--sample": map[string]any{"all": map[string]any{"engine": "r"}}}, "flags"),
	} {
		a := analysis(t)
		change(&a)
		if _, err := l.SaveAnalysis(study, me, AnalysisRequest{l.head("", 0), a}); !errors.Is(err, refs.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err := l.SaveAnalysis(study, me, AnalysisRequest{l.head("", 0), analysis(t)})
	must(t, err)
}

// A decision about the size belongs to the groups and units it was made for.
func TestSizeBelongsToTheGroups(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	p.Allocation = &Allocation{"team", "person", nil, nil, true}
	decided := func(change func(*Plan)) *int {
		t.Helper()
		x, err := l.Page(l.save(p), nil)
		must(t, err)
		o, err := l.SetSample(study, me, SampleRequest{Head: l.head("design", l.refs["design"].Version), N: 24, Reason: "按预算", Supersedes: x.SampleDecision})
		must(t, err)
		l.refs["design"] = o.Ref
		q := p
		q.Factors = slices.Clone(p.Factors)
		for i := range q.Factors {
			q.Factors[i].Levels = slices.Clone(q.Factors[i].Levels)
		}
		change(&q)
		x, err = l.Page(l.save(q), nil)
		must(t, err)
		r := LaunchRequest{Head: l.head("", 0), Design: l.refs["design"], Unit: q.Allocation.AssignUnit, Review: Ethics{State: "not_needed"}}
		for i := range 24 {
			u := fmt.Sprint("p", i)
			r.Units = append(r.Units, Unit{u, u})
		}
		o, err = l.SaveLaunch(study, me, r)
		must(t, err)
		if n := x.Design.PlannedN; (n == nil) != (x.Design.Decision == nil) || (n == nil) != slices.Contains(decode[Launch](t, o).Missing, "planned_n") {
			t.Error("the launch list does not follow the decision")
		}
		return x.Design.PlannedN
	}
	for name, change := range map[string]func(*Plan){
		"another factor": func(p *Plan) {
			p.Factors[0].Node = "price"
			for i := range p.Factors[0].Levels {
				p.Factors[0].Levels[i].Element = "price"
			}
		},
		"another treatment": func(p *Plan) { p.Factors[0].Levels[0].Operation = "9 天" },
		"another unit":      func(p *Plan) { p.Allocation = &Allocation{"person", "person", nil, nil, false} },
		"another trait": func(p *Plan) {
			p.Factors[1].Node = "age"
			for i := range p.Factors[1].Levels {
				p.Factors[1].Levels[i].Element = "age"
			}
		},
		"another level of a trait": func(p *Plan) { p.Factors[1].Levels[0].ID = "middle" },
		"another reading of it":    func(p *Plan) { p.Factors[1].Levels[0].Operation = "中" },
		"one more level of it": func(p *Plan) {
			p.Factors[1].Levels = append(p.Factors[1].Levels, Level{"middle", "中", p.Factors[1].Node})
		},
		"no trait":     func(p *Plan) { p.Factors = p.Factors[:1] },
		"another team": func(p *Plan) { p.Allocation = &Allocation{"class", "person", nil, nil, true} },
	} {
		if n := decided(change); n != nil {
			t.Error(name, *n)
		}
	}
	for name, change := range map[string]func(*Plan){
		"nothing":        func(*Plan) {},
		"measured trait": func(p *Plan) { p.Factors[1].Method = "covariate" },
		"numbers":        func(p *Plan) { p.Allocation = &Allocation{"team", "person", ptr(8), ptr(24), true} },
	} {
		if n := decided(change); n == nil {
			t.Error(name, "took the decision away")
		}
	}
}

// What is saved is what the researcher saw.
func TestSaveWhatWasSeen(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	p = manipulated(t, p)
	h := l.head("design", 0)
	x, err := l.Preview(study, h, p)
	must(t, err)
	save := func(p Plan, seen string) error {
		_, err := l.SaveDesign(study, me, DesignRequest{h, p, seen})
		return err
	}
	fewer := p
	fewer.Cells = []Cell{{Levels: map[string]string{"speed": "fast", "urgency": "high"}, Removed: true}}
	refused(t, save(fewer, x.Digest), "preview_differs")
	q := wording(t)
	q.Head, q.Versions[0].Text = l.head("material", 1), "您好。回覆需 5 天。謝謝。"
	o, err := l.SaveMaterial(study, me, q)
	must(t, err)
	other := p
	other.Material = &o.Ref
	refused(t, save(other, x.Digest), "preview_differs")
	refused(t, save(p, ""), "preview_differs")
	// What the page showed of the models counts as well.
	l.graph.models["warm"] = Model{Mediator: "warmth", Edges: []Edge{{"new", "speed", "warmth"}}}
	refused(t, save(p, x.Digest), "preview_differs")
	x, err = l.Preview(study, h, p)
	must(t, err)
	must(t, save(p, x.Digest))
}
