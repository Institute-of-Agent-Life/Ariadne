package simulate

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// but changes what the script gives in one stream.
func but(key string, change func(rep int, r *Rep)) func(*setup, stream, int) (Rep, error) {
	next := team(0)
	return func(x *setup, s stream, rep int) (Rep, error) {
		r, err := next(x, s, rep)
		if s.key == key {
			change(rep, &r)
			for i := range r.Terms { // no report has its estimate outside of its interval
				m := &r.Terms[i]
				m.CI = [2]float64{min(m.CI[0], m.Estimate), max(m.CI[1], m.Estimate)}
			}
		}
		return r, err
	}
}

func lost(outcome, class string) Rep {
	return Rep{Outcome: outcome, Class: class, Flags: []string{}, Terms: []Term{}}
}

func scenario(r Result, id string) Outcome {
	return r.Scenarios[slices.IndexFunc(r.Scenarios, func(o Outcome) bool { return o.ID == id })]
}

// Each kind of verdict has a case that passes in the sample. These do not.
func TestVerdicts(t *testing.T) {
	t.Parallel()
	biased := func(sign string, share json.Number) Expected {
		return Expected{Mode: "biased", Sign: &sign, MinShare: &share}
	}
	for name, c := range map[string]struct {
		plan    func(*Plan)
		run     func(*setup, stream, int) (Rep, error)
		id      string
		verdict string
		stop    string
		all     string
	}{
		"wrong sum": {run: team(2), id: "known", verdict: Fail, stop: stopPrecision, all: Fail},
		"rejects too often": {run: but("zero", func(rep int, r *Rep) {
			if rep%4 == 0 {
				r.Terms[0].Estimate = 9
			}
		}), id: "zero", verdict: Fail, stop: stopPrecision, all: Fail},
		"rejects never": {run: but("zero", func(_ int, r *Rep) { r.Terms[0].Estimate = 0 }), id: "zero", verdict: Fail, stop: stopPrecision, all: Fail},
		"interval too narrow": {run: but("known", func(_ int, r *Rep) {
			e := r.Terms[0].Estimate
			r.Terms[0].CI = [2]float64{e - 1e-3, e + 1e-3}
		}), id: "known", verdict: Fail, stop: stopPrecision, all: Fail},
		"interval too wide": {run: but("known", func(_ int, r *Rep) { r.Terms[0].CI = [2]float64{-9, 9} }), id: "known", verdict: Fail, stop: stopPrecision, all: Fail},
		"small bias":        {run: but("known", func(_ int, r *Rep) { r.Terms[0].Estimate += 0.05 }), id: "known", verdict: Fail, stop: stopPrecision, all: Fail},
		"some lost": {run: but("loss", func(rep int, r *Rep) {
			if rep%10 == 0 {
				*r = lost(NoEstimate, "terms.se")
			}
		}), id: "loss", verdict: Fail, stop: stopPrecision, all: Fail},
		"all lost": {run: but("loss", func(rep int, r *Rep) { *r = lost(TimedOut, TimedOut) }), id: "loss", verdict: Fail, stop: stopInvalid, all: Fail},
		"few valid": {plan: func(p *Plan) { p.Caps.Reps = 1000 }, run: but("loss", func(rep int, r *Rep) {
			if rep%3 != 0 {
				*r = lost(Failed, "exit_1")
			}
		}), id: "loss", verdict: Inconclusive, stop: stopReps, all: Inconclusive},
		"another error": {run: but("bad", func(rep int, r *Rep) {
			if rep%10 == 0 {
				r.Class = "exit_1"
			}
		}), id: "bad", verdict: Fail, stop: stopFixed, all: Fail},
		"estimates from bad data": {run: but("bad", func(_ int, r *Rep) {
			*r = Rep{Outcome: Estimated, Flags: []string{}, Terms: []Term{{Term: "fast", SE: 1}}}
		}), id: "bad", verdict: Fail, stop: stopFixed, all: Fail},
		"a few other errors": {run: but("bad", func(rep int, r *Rep) {
			if rep%300 == 0 {
				r.Class = "exit_1"
			}
		}), id: "bad", verdict: Inconclusive, stop: stopFixed, all: Inconclusive},
		"only a report":    {run: but("unequal", func(_ int, r *Rep) { r.Terms[0].Estimate = 9 }), id: "unequal", verdict: ReportOnly, stop: stopPrecision, all: Pass},
		"kind not covered": {plan: func(p *Plan) { p.Scenarios[2].Gate = ptr(false) }, id: "loss", verdict: ReportOnly, stop: stopPrecision, all: Inconclusive},
		"dropout is seen": {plan: func(p *Plan) {
			p.Scenarios[2].Params = Setting{Effect: ptr(json.Number("0")), Selective: ptr(json.Number("0.4"))}
			p.Scenarios[2].Truth, p.Scenarios[2].Expected = "0", biased("positive", "0.9")
		}, id: "loss", verdict: Pass, stop: stopFixed, all: Pass},
		"dropout has the other sign": {plan: func(p *Plan) {
			p.Scenarios[2].Params = Setting{Effect: ptr(json.Number("0")), Selective: ptr(json.Number("0.4"))}
			p.Scenarios[2].Truth, p.Scenarios[2].Expected = "0", biased("negative", "0.9")
		}, id: "loss", verdict: Fail, stop: stopFixed, all: Fail},
	} {
		l := fresh(t)
		if c.run == nil {
			c.run = team(0)
		}
		l.arithmetic(c.run)
		p := plan(t, "simulation.json", l.analyse(nil))
		if c.plan != nil {
			c.plan(&p)
		}
		_, r := l.finish(l.save(p, 0))
		o := scenario(r, c.id)
		if o.Verdict != c.verdict || o.Stop != c.stop || r.Verdict != c.all {
			t.Errorf("%s: got %+v in all %s", name, o, r.Verdict)
		}
		if o.Reps != o.Valid+o.Lost.Failed+o.Lost.TimedOut+o.Lost.NoEstimate {
			t.Errorf("%s: %+v", name, o)
		}
		if name == "all lost" && (o.Reps != hopeless || o.Lost.TimedOut != hopeless || o.Classes[TimedOut] != hopeless || o.Power != nil) {
			t.Errorf("%+v", o)
		}
		if name == "some lost" && (o.Lost.NoEstimate == 0 || o.Classes["terms.se"] != o.Lost.NoEstimate) {
			t.Errorf("%+v", o)
		}
	}
}

// A script that has to warn is judged by its warnings.
func TestWarnings(t *testing.T) {
	t.Parallel()
	for every, verdict := range map[int]string{1000: Pass, 2: Fail} {
		l := fresh(t)
		l.arithmetic(but("loss", func(rep int, r *Rep) {
			if rep%every != 0 {
				r.Flags = []string{"few answers"}
			}
		}))
		p := plan(t, "simulation.json", l.analyse(func(a *design.Analysis) {
			a.Manifest = edit(t, a.Manifest, []string{"out/sample.csv", "out/population.csv", "out/model.json", "out/terms.json"}, "steps", 0, "outputs")
		}))
		p.Scenarios[2].Expected = Expected{Mode: "flags", Flag: ptr("few answers"), MinShare: ptr(json.Number("0.95"))}
		if _, r := l.finish(l.save(p, 0)); r.Scenarios[2].Verdict != verdict || r.Verdict != verdict || r.Scenarios[2].Reps != fixed {
			t.Fatal(every, r)
		}
	}
}

// The recognition rate comes from all observations that differ, for each
// mechanism under each condition. Few replicates decide nothing.
func TestCells(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.arithmetic(team(0))
	o, err := l.Design.SaveAnalysis(study, me, design.AnalysisRequest{Head: l.head("", 0), Analysis: l.experiment(nil)})
	must(t, err)
	p := plan(t, "simulation.json", o.Ref)
	p.Generator.Params.Tail, p.Generator.Params.TailZ = nil, nil
	for i := range p.Scenarios {
		p.Scenarios[i].Params.Teams = ptr(10)
	}
	p.DiscriminateMin = "0.5"
	mechanisms(&p)
	p.Generator.Params.Conditions = append(p.Generator.Params.Conditions, Condition{"misread", Setting{Misread: ptr(json.Number("1"))}}, Condition{"careless", Setting{Careless: ptr(json.Number("1"))}})
	ref, r := l.finish(l.save(p, 0))
	if len(r.Cells) != 8 {
		t.Fatal(r.Cells)
	}
	for _, c := range r.Cells {
		if c.Reps != atLeast || c.Stop != stopFixed || c.Valid != c.Right+c.Wrong+c.Undecided || c.Rate != float64(c.Right)/float64(c.Valid) || c.CI != interval(c.Right, c.Valid) {
			t.Fatalf("%+v", c)
		}
		ok := map[string]bool{
			"base":     c.Threshold == "above" && c.Rate > .9,
			"noise":    c.Threshold == "below" && c.Undecided > 200,
			"misread":  c.Threshold == "below" && c.Wrong > 350,
			"careless": c.Threshold == "below" && c.Undecided > 350,
		}[c.Condition]
		if !ok {
			t.Errorf("%+v", c)
		}
	}
	page, err := l.Page(ref)
	must(t, err)
	got := codes(page.Notes)
	if !slices.Contains(got, "below noise/warm") || slices.Contains(got, "below base/warm") || slices.Contains(got, "cells_missing") || slices.Contains(got, "layered") {
		t.Fatal(got)
	}
	for _, n := range page.Notes {
		if n.Code == "below" && !strings.Contains(n.Text, "无法区分") {
			t.Fatal(n)
		}
	}
	// A replicate without one of its terms is none.
	x, err := l.load(r.Plan)
	must(t, err)
	reps, _, err := l.reps(x, x.at("base/warm"))
	must(t, err)
	part := reps[1]
	if !x.composed(part) {
		t.Fatal(part)
	}
	if part.Terms = []Term{part.Terms[1], part.Terms[0], part.Terms[2]}; x.composed(part) {
		t.Fatal(part)
	}
	part.Terms = reps[1].Terms
	if part.Terms = part.Terms[:len(part.Terms)-1]; x.composed(part) {
		t.Fatal(part)
	}
	// The signs need levels that a critical value can be worked out for.
	d := sample[design.Design](t, "design.json")
	must(t, x.cells(&d))
	for i, o := range x.reading.Observations {
		if o.Rule.Alpha != nil {
			x.reading.Observations[i].Rule.Alpha = ptr(json.Number("1e-13"))
		}
	}
	if err = x.cells(&d); !errors.Is(err, refs.ErrInvalid) || !strings.HasSuffix(err.Error(), ".alpha") {
		t.Fatal(err)
	}
	// The design shows the same numbers.
	sum, err := l.Get(ref)
	must(t, err)
	if len(sum.Cells) != 8 || sum.Cells[0] != r.Cells[0].SimCell {
		t.Fatal(sum.Cells)
	}

	// Even a change that no count shows is another set of replicates.
	log := x.log("base/warm")
	whole, err := l.root().ReadFile(log)
	must(t, err)
	l.edit(log, func(s string) string {
		first, rest, _ := strings.Cut(s, "\n")
		var r Rep
		must(t, json.Unmarshal([]byte(first), &r))
		r.Terms[0].CI[1]++
		r.Seal = r.sealed()
		b, err := encode(r)
		must(t, err)
		return string(b) + rest
	})
	_, err = l.Result(ref)
	is(t, err, refs.ErrDamaged)
	must(t, l.root().WriteFile(log, whole, 0o600))
	_, err = l.Result(ref)
	must(t, err)

	p.Caps.Reps, p.Seed = 200, ptr(uint64(5))
	_, r = l.finish(l.save(p, 1))
	for _, c := range r.Cells {
		if c.Threshold != "undecided" || c.Stop != stopReps || c.Reps != 200 {
			t.Fatalf("%+v", c)
		}
	}
	// One of the observations is not enough, and lost replicates are shown.
	l.arithmetic(func(x *setup, s stream, rep int) (Rep, error) {
		r, err := team(0)(x, s, rep)
		if s.condition == "base" {
			r.Terms[1].Estimate, r.Terms[1].CI = 0, [2]float64{-1, 1}
			if rep%2 == 0 {
				r = lost(Failed, "exit_1")
			}
		}
		return r, err
	})
	p.Caps.Reps, p.Seed = 5000, ptr(uint64(7))
	_, r = l.finish(l.save(p, 2))
	if c := r.Cells[0]; c.Undecided != c.Valid || c.Valid != 400 || c.Reps != 800 || c.Lost.Failed != 400 || c.Threshold != "below" {
		t.Fatalf("%+v", c)
	}
	// A test of equivalence comes before one of difference.
	q := quantiles{}
	for _, c := range []struct {
		estimate  float64
		direction string
		bounds    *[2]float64
		want      string
	}{
		{.05, "two_sided", &[2]float64{-.2, .2}, "0"}, {.05, "two_sided", nil, "+"}, {-.05, "two_sided", nil, "-"}, {.01, "two_sided", nil, ""}, {.19, "two_sided", &[2]float64{-.2, .2}, "+"},
		{.05, "negative", nil, ""}, {-.05, "negative", nil, "-"}, {-.05, "positive", nil, ""}, {.018, "positive", nil, "+"}, {.018, "two_sided", nil, ""},
	} {
		if got := q.classify(Term{Estimate: c.estimate, SE: .01}, .05, c.direction, c.bounds); got != c.want {
			t.Error(c, got)
		}
	}
	if q.classify(Term{Estimate: 2, SE: 1}, .05, "two_sided", nil) != "+" || q.classify(Term{Estimate: 2, SE: 1, DF: ptr(1.0)}, .05, "two_sided", nil) != "" {
		t.Error("the degrees of freedom do not count")
	}
}

// What the generator promises has to be in the files.
func TestGenerator(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	p := plan(t, "simulation.json", l.analyse(nil))
	x, err := l.load(l.save(p, 0))
	must(t, err)
	// These bytes belong to the version of the generator.
	digest := ""
	for _, s := range x.streams {
		for _, name := range files {
			digest += string(s.world.generate(42, s.key, 3)[name])
		}
	}
	free := p.Generator
	free.Params.Tail, free.Params.TailZ = nil, nil
	w, _, err := free.scenario(Setting{Effect: ptr(json.Number("1")), Missing: ptr(json.Number("0.2")), Careless: ptr(json.Number("0.1")), Misread: ptr(json.Number("0.1")), Selective: ptr(json.Number("0.1"))}, [2]string{"fast", "slow"})
	must(t, err)
	digest += string(w.generate(42, "free", 1)["input.csv"])
	if got := sum(digest); got != golden || version != "team/v1" {
		t.Fatal(got)
	}

	mean := func(s Setting) (difference, missing float64, teams [2]int) {
		w, _, err := free.scenario(s, [2]string{"fast", "slow"})
		must(t, err)
		const n = 300
		for rep := 1; rep <= n; rep++ {
			data := w.generate(1, "k", rep)
			group, counts, sums := map[string]int{}, [2]float64{}, [2]float64{}
			teams = [2]int{}
			for _, r := range table(data["assignment.csv"])[1:] {
				if r[1] == "slow" {
					group[r[0]] = 1
				}
				teams[group[r[0]]]++
			}
			all := table(data["input.csv"])[1:]
			for _, r := range all {
				if r[1] == "" {
					missing += 1 / float64(n*len(all))
					continue
				}
				v, err := json.Number(r[1]).Float64()
				must(t, err)
				g := group[r[0][:6]]
				counts[g], sums[g] = counts[g]+1, sums[g]+v
			}
			difference += (sums[0]/counts[0] - sums[1]/counts[1]) / n
		}
		return
	}
	one := ptr(json.Number("1"))
	n := func(s string) *json.Number { return ptr(json.Number(s)) }
	for name, c := range map[string]struct {
		s                   Setting
		difference, missing float64
		teams               [2]int
	}{
		"plain":    {Setting{Effect: one}, 1, 0, [2]int{25, 25}},
		"missing":  {Setting{Effect: one, Missing: n("0.3")}, 1, .3, [2]int{25, 25}},
		"quality":  {Setting{Effect: one, Quality: n("0.6")}, 1, .4, [2]int{25, 25}},
		"careless": {Setting{Effect: one, Careless: n("0.5")}, .5, 0, [2]int{25, 25}},
		"misread":  {Setting{Effect: one, Misread: n("0.25")}, .5, 0, [2]int{25, 25}},
		"ratio":    {Setting{Effect: one, Ratio: []int{1, 3}}, 1, 0, [2]int{25, 75}},
	} {
		d, m, g := mean(c.s)
		if math.Abs(d-c.difference) > .06 || math.Abs(m-c.missing) > .01 || g != c.teams {
			t.Error(name, d, m, g)
		}
	}
	if d, m, _ := mean(Setting{Effect: one, Selective: n("0.4")}); d < 1.3 || math.Abs(m-.2) > .001 {
		t.Error("selective", d, m)
	}
}

// Together the files of a replicate have a limit, and each column adds to them.
func TestInputSize(t *testing.T) {
	t.Parallel()
	for columns, ok := range map[int]bool{20: true, maxNames: false} {
		effects := map[string]json.Number{answer: "1"}
		for i := range columns - 1 {
			effects[fmt.Sprint("c", i)] = "1"
		}
		g := Generator{Kind: "team", Params: Params{Teams: 1000, Members: 50, Noise: "1", TeamEffect: "1", Mechanisms: map[string]map[string]json.Number{"m": effects}}}
		if _, _, err := g.scenario(Setting{Effect: ptr(json.Number("0"))}, [2]string{"fast", "slow"}); (err == nil) != ok {
			t.Error(columns, err)
		}
	}
}

const golden = "3b7e3418c31738166a9f102d0a3f72f874f69a0ca7582318a8879c4b29917a28"

// Everything that a plan leaves open or that is too large is refused, by name.
func TestPlanRefusals(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	base := plan(t, "simulation.json", l.analyse(nil))
	n := func(s string) *json.Number { return ptr(json.Number(s)) }
	for name, change := range map[string]func(*Plan){
		"alpha":                       func(p *Plan) { p.Alpha = "" },
		"ci_level":                    func(p *Plan) { p.CILevel = "1" },
		"precision.mc_se_power":       func(p *Plan) { p.Precision.MCSEPower = "0" },
		"precision.max_invalid_share": func(p *Plan) { p.Precision.MaxInvalidShare = "1.1" },
		"discriminate_min":            func(p *Plan) { p.DiscriminateMin = "" },
		"seed":                        func(p *Plan) { p.Seed = nil },
		"precision.min_valid":         func(p *Plan) { p.Precision.MinValid = most + 1 },
		"caps.reps":                   func(p *Plan) { p.Caps.Reps = 0 },
		"caps.cost_micros":            func(p *Plan) { p.Caps.CostMicros = -1 },
		"caps.minutes":                func(p *Plan) { p.Caps.Minutes = 1 << 40 },
		"scenarios.id":                func(p *Plan) { p.Scenarios[1].ID = "zero" },
		"scenarios.id ":               func(p *Plan) { p.Scenarios[1].ID = "zero\u200b" },
		"scenarios.id  ":              func(p *Plan) { p.Scenarios[1].ID = "base/warm" },
		"scenarios.id   ":             func(p *Plan) { p.Scenarios = nil },
		"scenarios.id    ": func(p *Plan) {
			for i := range maxNames {
				s := p.Scenarios[4]
				s.ID = strings.Repeat("x", i+1)
				p.Scenarios = append(p.Scenarios, s)
			}
		},
		"scenarios.zero.truth":     func(p *Plan) { p.Scenarios[0].Truth = "" },
		"scenarios.zero.gate":      func(p *Plan) { p.Scenarios[0].Gate = nil },
		"scenarios.zero":           func(p *Plan) { p.Scenarios[0].Truth, p.Scenarios[0].Params.Effect = "1", n("1") },
		"scenarios.zero.truth ":    func(p *Plan) { p.Scenarios[0].Params.Effect = n("1") },
		"scenarios.known.truth":    func(p *Plan) { p.Scenarios[1].Truth = "2" },
		"scenarios.known ":         func(p *Plan) { p.Scenarios[1].Truth, p.Scenarios[1].Params.Effect = "0", n("0") },
		"scenarios.known  ":        func(p *Plan) { p.Scenarios[1].Expected = p.Scenarios[3].Expected },
		"scenarios.loss":           func(p *Plan) { p.Scenarios[2].Expected = p.Scenarios[3].Expected },
		"scenarios.bad":            func(p *Plan) { p.Scenarios[3].Expected = p.Scenarios[0].Expected },
		"scenarios.unequal":        func(p *Plan) { p.Scenarios[4].Kind = "other" },
		"scenarios.bad.expected":   func(p *Plan) { p.Scenarios[3].Expected.MinShare = n("0.5") },
		"scenarios.bad.expected ":  func(p *Plan) { p.Scenarios[3].Expected.MinShare = nil },
		"scenarios.bad.expected  ": func(p *Plan) { p.Scenarios[3].Expected.Class = ptr("Low quality") },
		"scenarios.bad.expected   ": func(p *Plan) {
			p.Scenarios[3].Expected = Expected{Mode: "biased", Sign: ptr("up"), MinShare: n("0.9")}
		},
		"scenarios.bad.expected    ":               func(p *Plan) { p.Scenarios[3].Expected.Flag = ptr("x") },
		"scenarios.bad.expected     ":              func(p *Plan) { p.Scenarios[3].Expected.Mode = "" },
		"scenarios.zero.expected":                  func(p *Plan) { p.Scenarios[0].Expected.MinShare = n("0.9") },
		"scenarios.gate":                           func(p *Plan) { p.Scenarios[0].Gate = ptr(false) },
		"scenarios.gate ":                          func(p *Plan) { p.Scenarios[1].Gate = ptr(false) },
		"analysis.manifest.outputs.out/terms.json": func(p *Plan) { p.Scenarios[2].Expected = Expected{Mode: "flags", Flag: ptr("x"), MinShare: n("0.9")} },
		"generator.params.groups":                  func(p *Plan) { p.Generator.Params.Groups = nil },
		"generator.params.groups ":                 func(p *Plan) { p.Generator.Params.Groups = []string{"fast", "fast"} },
		"scenarios.zero.generator.kind":            func(p *Plan) { p.Generator.Kind = "" },
		"scenarios.zero.params.teams":              func(p *Plan) { p.Scenarios[0].Params.Teams = ptr(1) },
		"scenarios.zero.params.teams ":             func(p *Plan) { p.Scenarios[0].Params.Teams = ptr(math.MaxInt) },
		"scenarios.zero.params.teams  ":            func(p *Plan) { p.Scenarios[0].Params.Teams = ptr(maxPeople) },
		"scenarios.zero.params.teams   ":           func(p *Plan) { p.Scenarios[0].Params.Members = ptr(math.MaxInt) },
		"scenarios.zero.params.teams    ":          func(p *Plan) { p.Scenarios[0].Params.Members = ptr(0) },
		"scenarios.zero.params.ratio":              func(p *Plan) { p.Scenarios[0].Params.Ratio = []int{1} },
		"scenarios.zero.params.ratio ":             func(p *Plan) { p.Scenarios[0].Params.Ratio = []int{1, math.MaxInt} },
		"scenarios.zero.params.effect":             func(p *Plan) { p.Scenarios[0].Params.Effect = nil },
		"scenarios.zero.params.missing":            func(p *Plan) { p.Scenarios[0].Params.Missing = n("1") },
		"scenarios.zero.params.quality":            func(p *Plan) { p.Scenarios[0].Params.Quality = n("1.5") },
		"scenarios.zero.params.careless":           func(p *Plan) { p.Scenarios[0].Params.Careless = n("-1") },
		"scenarios.zero.params.misread":            func(p *Plan) { p.Scenarios[0].Params.Misread = n("2") },
		"scenarios.zero.params.selective":          func(p *Plan) { p.Scenarios[0].Params.Selective = n("1") },
		"scenarios.zero.params.noise":              func(p *Plan) { p.Generator.Params.Noise = "" },
		"scenarios.zero.params.team_effect":        func(p *Plan) { p.Generator.Params.TeamEffect = "-1" },
		"scenarios.zero.params.tail":               func(p *Plan) { p.Generator.Params.TailZ = nil },
		"generator.params.mechanisms":              func(p *Plan) { mechanisms(p) },
	} {
		p := base
		p.Scenarios = slices.Clone(base.Scenarios)
		change(&p)
		_, err := l.Save(study, me, PlanRequest{l.head("refused", 0), p})
		if err == nil || !strings.HasSuffix(err.Error(), "："+strings.TrimRight(name, " ")) {
			t.Errorf("%q: got %v", name, err)
		}
	}

	if _, ok := (Expected{Mode: "flags", Flag: ptr("few\u200b"), MinShare: n("0.9")}).check(); ok {
		t.Error("a warning that nobody can read")
	}

	// These are about the design.
	a := l.experiment(nil)
	save := func(change func(*design.Analysis)) refs.Ref {
		b := a
		b.Comparisons = slices.Clone(a.Comparisons)
		if change != nil {
			change(&b)
		}
		o, err := l.Design.SaveAnalysis(study, me, design.AnalysisRequest{Head: l.head("", 0), Analysis: b})
		must(t, err)
		return o.Ref
	}
	full := plan(t, "simulation.json", save(nil))
	mechanisms(&full)
	l.save(full, 0)
	for name, change := range map[string]func(*Plan){
		"generator.params.mechanisms.skill":             func(p *Plan) { delete(p.Generator.Params.Mechanisms, "skill") },
		"generator.params.mechanisms":                   func(p *Plan) { p.Generator.Params.Mechanisms["third"] = p.Generator.Params.Mechanisms["warm"] },
		"generator.params.conditions":                   func(p *Plan) { p.Generator.Params.Conditions = nil },
		"generator.params.conditions ":                  func(p *Plan) { p.Generator.Params.Conditions[1].ID = "base" },
		"generator.params.conditions.base.effect":       func(p *Plan) { p.Generator.Params.Conditions[0].Params.Effect = n("1") },
		"generator.params.conditions.base.params.noise": func(p *Plan) { p.Generator.Params.Conditions[0].Params.Noise = n("-1") },
		"scenarios.zero.mechanisms.warm":                func(p *Plan) { delete(p.Generator.Params.Mechanisms["warm"], "second") },
		"scenarios.zero.mechanisms.warm.y":              func(p *Plan) { p.Generator.Params.Mechanisms["warm"]["y"] = "" },
		"analysis.comparisons.second":                   func(p *Plan) { p.Analysis = save(func(a *design.Analysis) { a.Comparisons = a.Comparisons[:1] }) },
		"analysis.manifest.outputs.out/terms.json": func(p *Plan) {
			p.Analysis = save(func(a *design.Analysis) {
				a.Manifest = edit(t, a.Manifest, []string{"out/sample.csv", "out/population.csv", "out/model.json"}, "steps", 0, "outputs")
			})
		},
	} {
		p := full
		p.Scenarios = slices.Clone(full.Scenarios)
		mechanisms(&p)
		change(&p)
		_, err := l.Save(study, me, PlanRequest{l.head("refused", 0), p})
		if err == nil || !strings.HasSuffix(err.Error(), "："+strings.TrimRight(name, " ")) {
			t.Errorf("%q: got %v", name, err)
		}
	}
	if left, err := l.root().Lstat("simulations/" + study.Dir() + "/refused"); err == nil {
		t.Fatal(left)
	}
	// Both bounds of an equivalence test need their own scenario.
	b, err := os.ReadFile(examples + "alternative.json")
	must(t, err)
	other := l.analyse(func(a *design.Analysis) { must(t, json.Unmarshal(b, a)); a.Design = nil })
	p := plan(t, "alt_plan.json", other)
	i := slices.IndexFunc(p.Scenarios, func(s Scenario) bool { return s.Kind == "null_effect" })
	p.Scenarios[i].Gate = ptr(false)
	_, err = l.Save(study, me, PlanRequest{l.head("refused", 0), p})
	field(t, err, "scenarios.gate")
}

// The guard says yes to all that is simulated and to all that it cannot read.
func TestGuard(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	w := l.begin(l.save(plan(t, "simulation.json", l.analyse(nil)), 0))
	inputs := w.at("known").world.generate(42, "known", 1)
	dir := t.TempDir()
	b, err := w.marked(w.ref, w.at("known"), 1, inputs)
	must(t, err)
	for _, part := range []map[string][]byte{inputs, w.scripts, {"manifest.json": b}} {
		for name, data := range part {
			must(t, os.WriteFile(filepath.Join(dir, name), data, 0o600))
		}
	}
	runs := t.TempDir()
	// The formal entry does not take the manifest of a simulation.
	if _, _, err = baseline.Run(filepath.Join(dir, "manifest.json"), runs); err == nil {
		t.Fatal("a formal run of a simulation")
	}
	c, done, err := l.office.Open("job")
	must(t, err)
	line, _, err := baseline.RunSimulated(filepath.Join(dir, "manifest.json"), runs, func(*baseline.Simulation, string) error { return nil }, c)
	must(t, err)
	must(t, done())
	run := strings.Fields(line)[1]
	if _, err = baseline.OpenVerified(filepath.Join(runs, run)); err == nil {
		t.Fatal("the formal reader opened a simulation")
	}
	guard := Guard(Archive{runs})
	for _, c := range []struct {
		kind, id string
		want     bool
		fails    bool
	}{
		{"run", run, true, false}, {"script", run + "/analyze.py", true, false}, {planKind, "simulation", true, false}, {resultKind, "simulation.v1", true, false},
		{"run", "R-none", true, false}, {"run", "../x", true, true}, {"run", "", true, true}, {"", run, true, true}, {"claim", "x", false, false},
	} {
		got, err := guard.Simulated(refs.Ref{Study: study, Kind: c.kind, ID: c.id})
		if got != c.want || (err != nil) != c.fails {
			t.Error(c, got, err)
		}
	}
}

// A test of equivalence turns the hypotheses around: no difference is the effect,
// and each bound is a null hypothesis.
func TestEquivalence(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.arithmetic(team(0))
	bounds := [2]json.Number{"-1", "1"}
	p := plan(t, "simulation.json", l.analyse(func(a *design.Analysis) {
		a.Primary.Sides, a.Primary.Direction, a.Primary.Test, a.Primary.Equivalence = 1, "zero", "equivalence", &bounds
	}))
	at := func(s *Scenario, id string, n json.Number) {
		s.ID, s.Truth, s.Params.Effect = id, n, &n
	}
	low := p.Scenarios[0]
	at(&low, "low", "-1")
	at(&p.Scenarios[0], "high", "1")
	at(&p.Scenarios[1], "known", "0")
	_, err := l.Save(study, me, PlanRequest{l.head("refused", 0), p})
	field(t, err, "scenarios.gate")
	p.Scenarios = append(p.Scenarios, low)
	ref := l.save(p, 0)
	_, r := l.finish(ref)
	if r.Verdict != Pass || *scenario(r, "known").Power != 1 {
		t.Fatal(r)
	}
	for _, id := range []string{"low", "high"} {
		if o := scenario(r, id); o.Verdict != Pass || *o.Power != 0.025 {
			t.Fatalf("%+v", o)
		}
	}
	// Rejecting less often than allowed is fine here, more often is not.
	never := p
	never.Seed = ptr(uint64(1))
	l.arithmetic(but("low", func(_ int, r *Rep) {
		if r.Terms[0].Estimate > -1 {
			r.Terms[0].Estimate = -1
		}
	}))
	if _, r = l.finish(l.save(never, 1)); *scenario(r, "low").Power != 0 || scenario(r, "low").Verdict != Pass {
		t.Fatal(r)
	}
	often := p
	often.Seed = ptr(uint64(2))
	l.arithmetic(but("low", func(rep int, r *Rep) {
		if rep%8 == 0 {
			r.Terms[0].Estimate = 0
		}
	}))
	if _, r = l.finish(l.save(often, 2)); scenario(r, "low").Verdict != Fail || r.Verdict != Fail {
		t.Fatal(r)
	}
	wrong := p
	wrong.Scenarios = slices.Clone(p.Scenarios)
	at(&wrong.Scenarios[5], "low", "0")
	_, err = l.Save(study, me, PlanRequest{l.head("refused", 0), wrong})
	field(t, err, "scenarios.low")
	// However near the bounds are, zero is none of them.
	for _, c := range []struct {
		bound, truth json.Number
		refused      string
	}{{"5e-10", "5e-10", ""}, {"5e-10", "0", "scenarios.high"}, {"5e-10", "4.9e-10", "scenarios.high"}} {
		bounds = [2]json.Number{"-" + c.bound, c.bound}
		tiny := p
		tiny.Analysis = l.analyse(func(a *design.Analysis) {
			a.Primary.Sides, a.Primary.Direction, a.Primary.Test, a.Primary.Equivalence = 1, "zero", "equivalence", &bounds
		})
		tiny.Scenarios = slices.Clone(p.Scenarios)
		at(&tiny.Scenarios[0], "high", c.truth)
		at(&tiny.Scenarios[5], "low", "-"+c.truth)
		_, err = l.Save(study, me, PlanRequest{l.head("tiny"+digestOf(string(c.bound + c.truth))[:8], 0), tiny})
		if c.refused == "" {
			must(t, err)
		} else {
			field(t, err, c.refused)
		}
	}
}

// A scenario of a kind has to have in its data what the kind is about, and it is
// held against what the generator makes of its settings.
func TestScenariosHappen(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.arithmetic(team(0))
	n := func(s string) *json.Number { return ptr(json.Number(s)) }
	drawn := func(p *Plan) { p.Generator.Params.Tail, p.Generator.Params.TailZ = nil, nil }
	misunderstood := func(effect, misread string, truth json.Number) func(*Plan) {
		return func(p *Plan) {
			p.Scenarios[4] = Scenario{ID: "swap", Kind: "misunderstood", Params: Setting{Effect: n(effect), Misread: n(misread)}, Truth: truth, Expected: Expected{Mode: "estimates"}, Gate: ptr(false)}
		}
	}
	for name, c := range map[string]struct {
		change  func(*Plan)
		refused string
	}{
		"few valid at once": {func(p *Plan) { p.Precision.MinValid = 600 }, ""},
		"fails, too few":    {func(p *Plan) { p.Precision.MinValid = 601 }, "precision.min_valid"},
		"estimates alone":   {func(p *Plan) { p.Precision.MinValid, p.Scenarios = 601, append(p.Scenarios[:3:3], p.Scenarios[4]) }, ""},
		"biased, too few": {func(p *Plan) {
			p.Precision.MinValid, p.Scenarios = 601, append(p.Scenarios[:3:3], p.Scenarios[4])
			p.Scenarios[3].Expected = Expected{Mode: "biased", Sign: ptr("positive"), MinShare: n("0.9")}
		}, "precision.min_valid"},
		"null, but selected":   {func(p *Plan) { p.Scenarios[0].Params.Selective = n("0.4") }, "scenarios.zero"},
		"nobody is missing":    {func(p *Plan) { p.Scenarios[2].Params.Missing = nil }, "scenarios.loss.params"},
		"rounded to nobody":    {func(p *Plan) { p.Scenarios[2].Params.Missing = n("0.1") }, "scenarios.loss.params"},
		"one of each team":     {func(p *Plan) { p.Scenarios[2].Params.Missing = n("0.13") }, ""},
		"drawn, a few":         {func(p *Plan) { drawn(p); p.Scenarios[2].Params.Missing = n("0.1") }, ""},
		"drawn, less than one": {func(p *Plan) { drawn(p); p.Scenarios[2].Params.Missing = n("0.0001") }, "scenarios.loss.params"},
		"all are usable":       {func(p *Plan) { p.Scenarios[3].Params.Quality = nil }, "scenarios.bad.params"},
		"careless, no effect": {func(p *Plan) {
			p.Scenarios[3].Params = Setting{Effect: n("0"), Careless: n("0.5")}
			p.Scenarios[3].Truth = "0"
		}, "scenarios.bad.params"},
		"careless": {func(p *Plan) {
			p.Scenarios[3].Params = Setting{Effect: n("1"), Careless: n("0.5")}
			p.Scenarios[3].Truth = "1"
		}, ""},
		"as many teams":         {func(p *Plan) { p.Scenarios[4].Params.Ratio = nil }, "scenarios.unequal.params"},
		"all misread":           {func(p *Plan) { p.Scenarios[1].Params.Misread = n("1") }, "scenarios.known.truth"},
		"all misread, as shown": {func(p *Plan) { p.Scenarios[1].Params.Misread, p.Scenarios[1].Truth = n("1"), "-1" }, "scenarios.known"},
		"all careless":          {func(p *Plan) { p.Scenarios[1].Params.Careless = n("1") }, "scenarios.known.truth"},
		"a wrong truth":         {func(p *Plan) { p.Scenarios[2].Truth = "2" }, "scenarios.loss.truth"},
		"misread by a quarter":  {misunderstood("1", "0.25", "0.5"), ""},
		"misread, but unsaid":   {misunderstood("1", "0.25", "1"), "scenarios.swap.truth"},
		"nobody misreads":       {misunderstood("1", "0", "1"), "scenarios.swap.params"},
		"nothing to misread":    {misunderstood("0", "0.25", "0"), "scenarios.swap.params"},
		"all are gone": {func(p *Plan) {
			p.Scenarios[3].Params, p.Scenarios[3].Truth = Setting{Effect: n("1"), Missing: n("0.99"), Careless: n("1")}, "1"
		}, "scenarios.bad.params"},
		"too small to show": {func(p *Plan) {
			p.Scenarios[3].Params, p.Scenarios[3].Truth = Setting{Effect: n("1e-30"), Careless: n("1")}, "1e-30"
		}, "scenarios.bad.params"},
		"two people, one drops out": {func(p *Plan) {
			drawn(p)
			p.Scenarios[2].Params = Setting{Effect: n("1"), Teams: ptr(2), Members: ptr(1), Quality: n("0.6"), Selective: n("0.9")}
		}, "scenarios.loss.params"},
		"four people, one drops out": {func(p *Plan) {
			drawn(p)
			p.Scenarios[2].Params = Setting{Effect: n("1"), Teams: ptr(2), Members: ptr(1), Selective: n("0.9")}
		}, ""},
		"zero, but not quite":    {func(p *Plan) { p.Scenarios[1].Truth, p.Scenarios[1].Params.Effect = "0", n("5e-10") }, "scenarios.known.truth"},
		"not quite zero":         {func(p *Plan) { p.Scenarios[0].Truth, p.Scenarios[0].Params.Effect = "5e-10", n("0") }, "scenarios.zero.truth"},
		"no effect, but a tiny":  {func(p *Plan) { p.Scenarios[0].Truth, p.Scenarios[0].Params.Effect = "5e-10", n("5e-10") }, "scenarios.zero"},
		"another sign":           {func(p *Plan) { p.Scenarios[1].Truth, p.Scenarios[1].Params.Effect = "-4e-10", n("4e-10") }, "scenarios.known.truth"},
		"a tiny effect":          {func(p *Plan) { p.Scenarios[1].Truth, p.Scenarios[1].Params.Effect = "5e-10", n("5e-10") }, ""},
		"written otherwise":      {func(p *Plan) { p.Scenarios[1].Truth, p.Scenarios[1].Params.Effect = "3.5e-1", n("0.35") }, ""},
		"nearly the effect":      {func(p *Plan) { p.Scenarios[1].Truth = "1.0000000001" }, "scenarios.known.truth"},
		"smaller than a number":  {func(p *Plan) { p.Scenarios[1].Truth, p.Scenarios[1].Params.Effect = "1e-400", n("1e-400") }, "scenarios.known.truth"},
		"zero, with an exponent": {func(p *Plan) { p.Scenarios[0].Truth, p.Scenarios[0].Params.Effect = "0.0e5", n("0e-9") }, ""},
		"half are misread":       {misunderstood("1", "0.5", "0"), ""},
		"half, but unsaid":       {misunderstood("1", "0.5", "1e-12"), "scenarios.swap.truth"},
		"in its last digit":      {misunderstood("0.1", "0.1", "0.08"), ""},
		"an odd tail":            {func(p *Plan) { p.Generator.Params.Tail, p.Generator.Params.TailZ = n("0.045"), n("201") }, "scenarios.zero.params.tail"},
		"an even tail":           {func(p *Plan) { p.Generator.Params.Tail, p.Generator.Params.TailZ = n("0.04"), n("201") }, ""},
		"a part of a replicate":  {func(p *Plan) { p.Generator.Params.Tail = n("0.0475") }, "scenarios.zero.params.tail"},
		"nearly a replicate":     {func(p *Plan) { p.Generator.Params.Tail = n("0.041") }, "scenarios.zero.params.tail"},
		"a hair more":            {func(p *Plan) { p.Generator.Params.Tail = n("0.050000000001") }, "scenarios.zero.params.tail"},
		"less than one":          {func(p *Plan) { p.Generator.Params.Tail = n("1e-12") }, "scenarios.zero.params.tail"},
		"a tail, otherwise":      {func(p *Plan) { p.Generator.Params.Tail = n("5e-2") }, ""},
		"too long for a tail":    {func(p *Plan) { *p.Generator.Params.Tail = longNumber("0.05", 40) }, "scenarios.zero.params.tail"},
		"too long to miss":       {func(p *Plan) { p.Scenarios[2].Params.Missing = ptr(longNumber("0.25", 40)) }, "scenarios.loss.params.missing"},
		"too long to select":     {func(p *Plan) { p.Scenarios[2].Params.Selective = ptr(longNumber("0.25", 40)) }, "scenarios.loss.params.selective"},
		"no tail":                {func(p *Plan) { p.Generator.Params.Tail = n("0") }, ""},
		"all in the tail":        {func(p *Plan) { p.Generator.Params.Tail = n("1") }, ""},
		"no scale":               {func(p *Plan) { p.Generator.Params.Noise = "1e-200" }, "scenarios.zero.params.noise"},
		"no level":               {func(p *Plan) { p.Alpha = "1e-13" }, "alpha"},
		"a small level":          {func(p *Plan) { p.Alpha = "1e-12" }, ""},
		"turned around":          {func(p *Plan) { p.Generator.Params.Groups = []string{"slow", "fast"} }, "generator.params.groups"},
		"unknown groups":         {func(p *Plan) { p.Generator.Params.Groups = []string{"red", "blue"} }, "generator.params.groups"},
	} {
		p := plan(t, "simulation.json", l.analyse(nil))
		p.Scenarios[1].Truth, p.Scenarios[1].Params.Effect = "1", n("1")
		c.change(&p)
		_, err := l.Save(study, me, PlanRequest{l.head("p"+digestOf(name)[:8], 0), p})
		if c.refused != "" {
			if err == nil || !strings.HasSuffix(err.Error(), "："+c.refused) {
				t.Errorf("%s: %v", name, err)
			}
		} else if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	p := plan(t, "simulation.json", l.analyse(nil))
	misunderstood("1", "0.25", "0.5")(&p)
	p.Scenarios[4].Params.Careless, p.Scenarios[4].Truth = n("0.2"), "0.35"
	ref, _ := l.finish(l.save(p, 0))
	page, err := l.Page(ref)
	must(t, err)
	b := scenario(page.Result, "swap").Basis
	swap := func() world {
		x, err := l.load(page.Result.Plan)
		must(t, err)
		return x.at("swap").world
	}()
	if b.Effect != 1 || b.Expected == nil || b.Teams[0] != p.Generator.Params.Teams || b.Members != p.Generator.Params.Members {
		t.Fatalf("%+v", b)
	}
	near(t, "expected", *b.Expected, 0.35)
	misread, both := differing(swap, "swap", func(w *world) { w.misread = 0 }), differing(swap, "swap", func(w *world) { w.misread, w.careless = 0, 0 })
	if b.Counted != batch || misread < 9000 || misread > 11000 {
		t.Fatal(b.Counted, misread)
	}
	near(t, "misread", b.Misread*batch, float64(misread))
	near(t, "careless", b.Careless*batch, float64(both-misread))
	if b = scenario(page.Result, "loss").Basis; b.Missing < 1 {
		t.Fatalf("%+v", b)
	}
}

// differing counts the people of a batch whose line would be another one without a
// disturbance.
func differing(w world, key string, without func(*world)) int {
	plain, n := w, 0
	without(&plain)
	for rep := range batch {
		a, b := table(w.generate(42, key, rep+1)["input.csv"]), table(plain.generate(42, key, rep+1)["input.csv"])
		for i := range a {
			if !slices.Equal(a[i], b[i]) {
				n++
			}
		}
	}
	return n
}

// The counts and the mean difference are those of the files.
func TestBasisIsWhatIsGenerated(t *testing.T) {
	t.Parallel()
	g := Generator{Kind: "team", Params: Params{Teams: 12, Members: 4, Noise: "1", TeamEffect: "0.5"}}
	n := func(s string) *json.Number { return ptr(json.Number(s)) }
	groups := [2]string{"fast", "slow"}
	w, effect, err := g.scenario(Setting{Effect: n("1"), Missing: n("0.2"), Quality: n("0.7"), Careless: n("0.3"), Misread: n("0.2"), Selective: n("0.35")}, groups)
	must(t, err)
	b := w.basis(effect, 42, "k")
	order := []struct {
		name string
		got  float64
		off  func(*world)
	}{{"dropout", b.Dropout, func(w *world) { w.selective = new(big.Rat) }}, {"unusable", b.Unusable, func(w *world) { w.quality = 1 }}, {"missing", b.Missing, func(w *world) { w.missing = 0 }}}
	for _, o := range order { // from the last to the first
		last := w
		o.off(&w)
		near(t, o.name, o.got*batch, float64(differing(last, "k", func(x *world) { *x = w })))
		if o.got < 1 {
			t.Fatal(o.name, o.got)
		}
	}
	w, effect, err = g.scenario(Setting{Effect: n("1"), Missing: n("0.2"), Quality: n("0.7"), Careless: n("0.3"), Misread: n("0.2")}, groups)
	must(t, err)
	b = w.basis(effect, 42, "k")
	misread, both := differing(w, "k", func(w *world) { w.misread = 0 }), differing(w, "k", func(w *world) { w.misread, w.careless = 0, 0 })
	near(t, "misread", b.Misread*batch, float64(misread))
	near(t, "careless", b.Careless*batch, float64(both-misread))
	// With two people in a group, one drops out if both have answered.
	w, effect, err = g.scenario(Setting{Effect: n("1"), Teams: ptr(2), Members: ptr(1), Quality: n("0.6"), Selective: n("0.9")}, groups)
	must(t, err)
	if b = w.basis(effect, 42, "k"); math.Abs(b.Dropout-0.36) > 0.1 || b.Expected != nil {
		t.Fatal(b)
	}

	for _, c := range [][4]string{{"0.05", "2.5", "0", "0"}, {"0.04", "201", "0", "0"}, {"0", "9", "0", "0"}, {"1", "0.5", "0", "0"}, {"0.05", "2.5", "1", "0"}, {"0.05", "2.5", "0", "1"}} {
		g.Params.Tail, g.Params.TailZ = n(c[0]), n(c[1])
		w, effect, err := g.scenario(Setting{Effect: n("1"), Misread: n(c[2]), Careless: n(c[3])}, groups)
		must(t, err)
		x := &setup{plan: Plan{Seed: ptr(uint64(42))}}
		mean := 0.0
		for rep := range batch {
			r, err := team(0)(x, stream{key: "k", world: w}, rep+1)
			must(t, err)
			mean += r.Terms[0].Estimate / batch
		}
		if want := *w.basis(effect, 42, "k").Expected; math.Abs(mean-want) > 1e-9 {
			t.Error(c, mean, want)
		}
	}
}

// Many degrees of freedom are those of the normal distribution, and equal
// estimates have no spread.
func TestLargeAndEqualNumbers(t *testing.T) {
	t.Parallel()
	normal := critical(0.025, nil)
	for _, df := range []float64{1e10, 1e16, 1e20, math.MaxFloat64} {
		if got := critical(0.025, &df); math.Abs(got-normal) > 1e-9 {
			t.Error(df, got)
		}
		q := quantiles{}
		if q.classify(Term{Estimate: 2, SE: 1, DF: &df}, 0.05, "two_sided", nil) != "+" || q.classify(Term{Estimate: 1.9, SE: 1, DF: &df}, 0.05, "two_sided", nil) != "" {
			t.Error(df)
		}
	}
	for _, near := range []float64{0x1p-30, 0x1p-53} { // where the density is that of the middle
		if got, want := critical(0.5-near, nil), math.Sqrt(2*math.Pi)*near; math.Abs(got/want-1) > 1e-10 {
			t.Error("normal", got, want)
		}
	}
	// The two ways meet where one takes over from the other.
	for _, df := range []*float64{nil, ptr(0.1), ptr(3.0), ptr(1e5), ptr(1e6)} {
		if a, b := critical(0.25, df), critical(math.Nextafter(0.25, 1), df); math.Abs(a/b-1) > 1e-10 {
			t.Error("a quarter", a, b)
		}
		if critical(0.5, df) != 0 || critical(0.5+0x1p-30, df) != -critical(0.5-0x1p-30, df) {
			t.Error("a half")
		}
	}
	for _, alpha := range []float64{0.5 - 0x1p-53, 0.5 - 0x1p-30, 0.4, 0.05, 0.025, 0.0005} {
		below, above := manyDF, math.Nextafter(manyDF, 2*manyDF)
		near(t, "quantile", critical(alpha, &above), critical(alpha, &below))
	}
	// From sums of the series of the beta function in 80 digits.
	for _, w := range [][3]float64{
		{0.1, 0.5 - 0x1p-53, 7.49684045860277515667e-16},
		{0.1, 0.5 - 0x1p-30, 6.28880558457589085014e-09},
		{0.1, 0.5 - 0x1p-10, 6.59481633340986295871e-03},
		{1, 0.5 - 0x1p-53, 3.48786849800863176352e-16},
		{1, 0.5 - 0x1p-30, 2.92583615853431924805e-09},
		{30, 0.5 - 0x1p-53, 2.80619996808990498707e-16},
		{30, 0.5 - 0x1p-10, 2.46836218591687779969e-03},
		{100000, 0.5 - 0x1p-53, 2.78292338197152526660e-16},
		{100000, 0.5 - 0x1p-30, 2.33448533453933926236e-09},
		{100000, 0.5 - 0x1p-10, 2.44788773885904484620e-03},
		{0.1, 0.4, 1.512976170677863},
		{0.1, 0.025, 1682362288745.0283},
		{0.1, 5e-13, 1.6429319226025666e+119},
		{0.11, 5e-13, 2.1319027993211084e+108},
		{0.25, 0.0001, 170469333084264.72},
		{0.5, 5e-13, 4.11396462526536e+23},
		{1, 5e-13, 636619772367.5813},
		{1.5, 1e-8, 112450.05997355733},
		{3, 5e-13, 13016.380799879968},
		{10, 0.4, 0.2601848294920802},
		{30, 5e-13, 11.722008426303951},
		{1000, 1e-8, 5.657912337679106},
		{20000, 5e-13, 7.13513033734729},
		{100000, 0.4, 0.25334777715717993},
		{100000, 5e-13, 7.1314311375235775},
	} {
		if got := critical(w[1], &w[0]); math.Abs(got/w[2]-1) > 1e-9 {
			t.Error(w, got)
		}
	}
	// A comparison may go beyond what a number holds, but not the answer.
	least := fewDF
	at := critical(minAlpha/2, &least)
	for _, c := range []struct {
		estimate, se float64
		direction    string
		bounds       *[2]float64
		want         string
	}{
		{at * 1.001 * 1e100, 1e100, "two_sided", nil, "+"}, {-at * 1.001 * 1e100, 1e100, "two_sided", nil, "-"},
		{at * .999 * 1e100, 1e100, "two_sided", nil, ""}, {1e300, 1e290, "positive", nil, ""}, {1e300, 1e-300, "positive", nil, "+"},
		{1e300, 1e-300, "negative", nil, ""}, {-1e300, 1e-300, "negative", nil, "-"},
		{0, 1e-300, "positive", &[2]float64{-1e300, 1e300}, "0"}, {0, 1e200, "positive", &[2]float64{-1e300, 1e300}, ""},
	} {
		if got := (quantiles{}).classify(Term{Estimate: c.estimate, SE: c.se, DF: &least}, minAlpha, c.direction, c.bounds); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
	// Nor may it go below: 1.5 and 1.7 standard errors, of which 1.645 are needed.
	const small = 0x1p-1074
	for _, c := range []struct {
		estimate, se float64
		direction    string
		bounds       *[2]float64
		want         string
	}{
		{3 * small, 2 * small, "positive", nil, ""}, {17 * small, 10 * small, "positive", nil, "+"},
		{-3 * small, 2 * small, "negative", nil, ""}, {-17 * small, 10 * small, "negative", nil, "-"},
		{3 * small, 2 * small, "two_sided", nil, ""}, {-4 * small, 2 * small, "two_sided", nil, "-"},
		{0, 2 * small, "positive", &[2]float64{-3 * small, 3 * small}, ""}, {0, 10 * small, "positive", &[2]float64{-17 * small, 17 * small}, "0"},
		{critical(0.05, nil), 1, "positive", nil, "+"}, {-critical(0.025, nil), 1, "two_sided", nil, "-"},
		{0, 10 * small, "positive", &[2]float64{-16 * small, 17 * small}, ""}, {0, 10 * small, "positive", &[2]float64{-17 * small, 16 * small}, ""},
	} {
		if got := (quantiles{}).classify(Term{Estimate: c.estimate, SE: c.se}, 0.05, c.direction, c.bounds); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}

	l := fresh(t)
	x, err := l.load(l.save(plan(t, "simulation.json", l.analyse(nil)), 0))
	must(t, err)
	x.level = .99
	for name, c := range map[string]struct {
		at      func(i int) float64
		biasSE  float64
		verdict string
	}{
		"equal":          {func(int) float64 { return 1 }, 0, Pass},
		"equal and off":  {func(int) float64 { return 1.0000001 }, 0, Fail},
		"nearly equal":   {func(i int) float64 { return 1 + float64(i%2*2-1)*0x1p-40 }, 0x1p-40 / math.Sqrt(399), Pass},
		"large and near": {func(i int) float64 { return 0x1p40 + float64(i%2*2-1) }, 1 / math.Sqrt(399), Pass},
		"tiny":           {func(i int) float64 { return []float64{2e-200, 1e-201}[i%2] }, 4.755949e-202, Fail},
		"tiny and right": {func(i int) float64 { return float64(i%2*2-1) * 1e-200 }, 1e-200 / math.Sqrt(399), Pass},
		"huge":           {func(i int) float64 { return float64(i%2*2-1) * 1e300 }, 1e300 / math.Sqrt(399), Pass},
		"huge, once":     {func(i int) float64 { return float64(max(0, 1-i)) * 1e300 }, 1e300 / 400, Pass},
	} {
		a := x.tally(x.streams[1], nil)
		if name == "large and near" {
			a.stream.truth = 0x1p40
		} else if strings.HasPrefix(name, "tiny") || strings.HasPrefix(name, "huge") {
			a.stream.truth = 0
		}
		for i := range 400 {
			e := c.at(i)
			a.add(Rep{Rep: i + 1, Outcome: Estimated, Terms: []Term{{Term: "fast", Estimate: e, SE: .1, CI: [2]float64{e - 2 - math.Abs(e), e + 2 + math.Abs(e)}}}})
		}
		if o := a.outcome(stopPrecision); o.Verdict != c.verdict || !(math.Abs(*o.BiasSE-c.biasSE) <= 1e-6*c.biasSE) {
			t.Error(name, o.Verdict, *o.Bias, *o.BiasSE)
		}
	}
}

// The verdict on the bias is that of exact fractions, in any order. Three standard
// errors still pass.
func TestBiasAtItsLimit(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x, err := l.load(l.save(plan(t, "simulation.json", l.analyse(nil)), 0))
	must(t, err)
	exact := func(list []float64, truth float64) bool {
		n, sum, squares := big.NewRat(int64(len(list)), 1), new(big.Rat), new(big.Rat)
		for _, e := range list {
			d := new(big.Rat).SetFloat64(e)
			d.Sub(d, new(big.Rat).SetFloat64(truth))
			sum.Add(sum, d)
			squares.Add(squares, d.Mul(d, d))
		}
		mean := new(big.Rat).Quo(sum, n)
		square := mean.Mul(mean, mean)
		// The variance of the mean, times nine.
		v := squares.Sub(squares, new(big.Rat).Mul(n, square))
		v.Quo(v, new(big.Rat).Mul(n, new(big.Rat).Sub(n, big.NewRat(1, 1))))
		return square.Cmp(v.Mul(v, big.NewRat(9, 1))) <= 0
	}
	for _, c := range []struct {
		first, scale float64
		verdict      string
	}{{-98 + 0x1p-34, 1, Fail}, {202, 1, Pass}, {math.Nextafter(202, 0), 1, Fail}, {math.Nextafter(202, 300), 1, Pass}, {-98, 1, Pass}, {202, 0x1p-1050, Pass}, {-98, 0x1p900, Pass}} {
		var seen []Outcome
		for _, at := range []int{0, 399, 123} {
			list := make([]float64, 400)
			for i := range list {
				list[i] = 2 * c.scale
			}
			list[at] = c.first * c.scale
			a := x.tally(x.streams[1], nil)
			a.stream.truth = c.scale
			for i, e := range list {
				se := c.scale
				if e == c.first*c.scale || i >= 380 && i != at { // the ones that do not cover it
					se *= 0.1
				}
				a.add(Rep{Rep: i + 1, Outcome: Estimated, Terms: []Term{{Term: "fast", Estimate: e, SE: se, CI: [2]float64{e - 1.96*se, e + 1.96*se}}}})
			}
			if exact(list, c.scale) != (c.verdict == Pass) {
				t.Fatal("the case is wrong", c)
			}
			seen = append(seen, a.outcome(stopPrecision))
		}
		for _, o := range seen {
			if o.Verdict != c.verdict || *o.Bias != *seen[0].Bias || *o.BiasSE != *seen[0].BiasSE || *o.Coverage < .94 {
				t.Errorf("%v: %s %v %v %v", c, o.Verdict, *o.Bias, *o.BiasSE, *o.Coverage)
			}
		}
	}
	// Numbers of any size lose nothing.
	for _, c := range [][3]float64{{1e300, -1e300, 0x1p-1074}, {1e300, 0x1p-1074, 0}, {0.1, 0.2, 0.3}, {1, 1, 1}, {1, 1, 2}} {
		mean, se, within := deviation(c[:2], c[2])
		if within != exact(c[:2], c[2]) || math.IsNaN(mean+se) || math.IsInf(mean+se, 0) {
			t.Error(c, mean, se, within)
		}
	}
	// A plan has up to 1056 streams with 5000 replicates each.
	list := make([]float64, most)
	for i := range list {
		list[i] = math.Sin(float64(i)) * math.Pow(10, float64(i%600-300))
	}
	start := time.Now()
	deviation(list, 1)
	t.Log("5000 estimates took", time.Since(start))
}

// Near one half the critical value is almost zero, and an estimate that is small
// beside its error decides.
func TestLevelNearOneHalf(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	p := plan(t, "simulation.json", l.analyse(func(a *design.Analysis) {
		a.Primary.Sides, a.Primary.Direction = 1, "positive"
	}))
	p.Alpha, p.Precision.MCSEPower = "0.499999999", "0.03"
	x, err := l.load(l.save(p, 0))
	must(t, err)
	want := math.Tan(math.Pi * 1e-9) // of one degree of freedom
	if got := critical(x.alpha, ptr(1.0)); math.Abs(got/want-1) > 1e-7 {
		t.Fatal(got, want)
	}
	for _, c := range []struct {
		estimate float64
		hits     int
		verdict  string
	}{{5e-9, 200, Pass}, {3.2e-9, 200, Pass}, {3.1e-9, 0, Fail}} {
		a := x.tally(x.streams[0], nil)
		for i := range 400 {
			e := c.estimate
			if i%2 == 1 {
				e = -1
			}
			a.add(Rep{Rep: i + 1, Outcome: Estimated, Terms: []Term{{Term: "fast", Estimate: e, SE: 1, DF: ptr(1.0), CI: [2]float64{e - 2, e + 2}}}})
		}
		stop := a.ended()
		if o := a.outcome(stop); stop != stopPrecision || a.hits != c.hits || o.Verdict != c.verdict || *o.CI != interval(c.hits, 400) {
			t.Error(c, stop, a.hits, o.Verdict, *o.CI)
		}
	}
}

// The numbers of replicates in the tail and of people who are gone are those of the
// decimal numbers in the plan.
func TestSharesComeOutWhole(t *testing.T) {
	t.Parallel()
	n := func(s string) *json.Number { return ptr(json.Number(s)) }
	g := Generator{Kind: "team", Params: Params{Teams: 2, Members: 100, Noise: "1", TeamEffect: "0.5", TailZ: n("2.5")}}
	groups := [2]string{"fast", "slow"}
	for tail, far := range map[string]int{"0": 0, "0.05": 10, "5e-2": 10, "0.07": 14, "0.29": 58, "0.57": 114, "1": 200} {
		g.Params.Tail = n(tail)
		w, _, err := g.scenario(Setting{Effect: n("1")}, groups)
		must(t, err)
		for _, start := range []int{1, 201} {
			got := 0
			for rep := range batch {
				if math.Abs(w.miss(42, "k", start+rep)) == 2.5 {
					got++
				}
			}
			if got != far {
				t.Error("tail", tail, got)
			}
		}
	}
	for _, tail := range []string{"0.045", "0.050000000001", "0.05000000000000000001", "1e-12", "1e-300", "0.0499999999999999999"} {
		g.Params.Tail = n(tail)
		if _, _, err := g.scenario(Setting{Effect: n("1")}, groups); err == nil || err.Error() != "params.tail" {
			t.Error(tail, err)
		}
	}
	// As floats, 0.145 of 100 is less than 14.5, and 0.29 and 0.57 of it are less than 29 and 57.
	g.Params.Tail = n("0.05")
	for share, c := range map[string][2]int{"0.145": {15, 14}, "0.29": {29, 29}, "0.57": {57, 57}, "0.144": {14, 14}, "0.004": {0, 0}, "1e-300": {0, 0}} {
		w, effect, err := g.scenario(Setting{Effect: n("1"), Missing: n(share)}, groups)
		must(t, err)
		if b := w.basis(effect, 42, "k"); b.Missing != float64(4*c[0]) {
			t.Error("missing", share, b.Missing)
		}
		if w, effect, err = g.scenario(Setting{Effect: n("1"), Teams: ptr(2), Members: ptr(50), Selective: n(share)}, groups); err != nil {
			t.Fatal(err)
		}
		if b := w.basis(effect, 42, "k"); b.Dropout != float64(c[1]) {
			t.Error("dropout", share, b.Dropout)
		}
	}
}
