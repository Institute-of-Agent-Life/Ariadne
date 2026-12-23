package simulate

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
	// The design shows the same numbers.
	sum, err := l.Get(ref)
	must(t, err)
	if len(sum.Cells) != 8 || sum.Cells[0] != r.Cells[0].SimCell {
		t.Fatal(sum.Cells)
	}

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
	people := float64(2 * b.Teams[0] * b.Members)
	if b.Effect != 1 || b.Expected == nil || b.Teams[0] != p.Generator.Params.Teams || b.Members != p.Generator.Params.Members {
		t.Fatalf("%+v", b)
	}
	near(t, "expected", *b.Expected, 0.35)
	near(t, "misread", b.Misread, people/4)
	near(t, "careless", b.Careless, people*0.15)
	if b = scenario(page.Result, "loss").Basis; b.Missing < 1 {
		t.Fatalf("%+v", b)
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
	// The two ways meet where one takes over from the other.
	for _, alpha := range []float64{0.4, 0.05, 0.025, 0.0005} {
		below, above := manyDF, math.Nextafter(manyDF, 2*manyDF)
		near(t, "quantile", critical(alpha, &above), critical(alpha, &below))
	}
	for _, df := range []float64{1e-3, 1e-300, math.SmallestNonzeroFloat64} {
		if got := (quantiles{}).classify(Term{Estimate: 1e200, SE: 1, DF: &df}, 0.05, "two_sided", nil); got != "" {
			t.Error(df, got)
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
	} {
		a := x.tally(x.streams[1], nil)
		if name == "large and near" {
			a.stream.truth = 0x1p40
		}
		for i := range 400 {
			e := c.at(i)
			a.add(Rep{Rep: i + 1, Outcome: Estimated, Terms: []Term{{Term: "fast", Estimate: e, SE: .1, CI: [2]float64{e - 2, e + 2}}}})
		}
		if o := a.outcome(stopPrecision); o.Verdict != c.verdict || math.Abs(*o.BiasSE-c.biasSE) > 1e-6*c.biasSE {
			t.Error(name, o.Verdict, *o.Bias, *o.BiasSE)
		}
	}
}
