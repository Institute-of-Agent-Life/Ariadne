package simulate

import (
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
)

type expected struct {
	Simulation struct {
		Seeds   [][2]uint64
		Results map[string]struct {
			Valid, Invalid, Executed int
			Rate, Share, Bias        *float64
			MCSE                     *float64 `json:"mc_se"`
			BiasSE                   *float64 `json:"bias_se"`
			Coverage                 *float64
			CI                       *[2]float64
			Stop, Verdict            string
		}
	}
}

func same(t *testing.T, what string, got, want *float64) {
	t.Helper()
	if (got == nil) != (want == nil) {
		t.Fatal(what, got, want)
	}
	if got != nil && math.Abs(*got-*want) > 1e-9 {
		t.Fatal(what, *got, *want)
	}
}

// The plan of the sample gives the result of the sample, with data that a script
// could read and an analysis in place of its own arithmetic.
func TestSampleResult(t *testing.T) {
	t.Parallel()
	for plans, result := range map[string]string{"simulation.json": "simulation_result.json", "alt_plan.json": "alt_result.json"} {
		l := fresh(t)
		l.arithmetic(team(0))
		ref := l.analyse(func(a *design.Analysis) {
			if plans == "alt_plan.json" {
				*a = sample[design.Analysis](t, "alternative.json")
				a.Design = nil
			}
		})
		o, r := l.finish(l.save(plan(t, plans, ref), 0))
		sum, err := l.Get(o)
		must(t, err)
		want := sample[design.SimSummary](t, result)
		if len(sum.Scenarios) != len(want.Scenarios) || sum.Verdict != want.Verdict || r.Verdict != Pass {
			t.Fatal(sum)
		}
		for i, w := range want.Scenarios {
			g := sum.Scenarios[i]
			same(t, w.ID+" power", g.Power, w.Power)
			same(t, w.ID+" mc_se", g.MCSE, w.MCSE)
			if g.Reps != w.Reps || g.Stop != w.Stop || g.Verdict != w.Verdict || g.Kind != w.Kind || g.ID != w.ID {
				t.Fatalf("got %+v, want %+v", g, w)
			}
		}
		if plans != "simulation.json" {
			continue
		}
		for _, g := range r.Scenarios {
			w := sample[expected](t, "expected.json").Simulation.Results[g.ID]
			if g.Valid != w.Valid || g.Reps != w.Executed || g.Lost.Failed+g.Lost.TimedOut+g.Lost.NoEstimate != w.Invalid {
				t.Fatalf("%+v", g)
			}
			same(t, g.ID+" bias", g.Bias, w.Bias)
			same(t, g.ID+" bias_se", g.BiasSE, w.BiasSE)
			same(t, g.ID+" coverage", g.Coverage, w.Coverage)
			same(t, g.ID+" share", g.Share, w.Share)
			same(t, g.ID+" low", &g.CI[0], &w.CI[0])
			same(t, g.ID+" high", &g.CI[1], &w.CI[1])
		}
	}
}

// Both programs find the bounds of the intervals and the quantiles on their own.
func TestAgainstTheChecker(t *testing.T) {
	t.Parallel()
	const program = `
import json,sys
sys.path.insert(0,sys.argv[1])
import simulate as s
print(json.dumps(dict(intervals=[[k,n]+s.interval(k,n) for n in (1,7,200,400,600,1000,5000) for k in sorted({0,1,n//20,n//2,n-n//7,n-1,n})],
 quantiles=[[a,d,s.critical(a,d or "normal")] for a in (.4,.05,.025,.005,.0001) for d in (0,1,1.5,4,48,900)])))`
	out, err := exec.Command("/usr/bin/python3", "-I", "-c", program, examples).Output()
	must(t, err)
	var x struct{ Intervals, Quantiles [][]float64 }
	must(t, json.Unmarshal(out, &x))
	if len(x.Intervals) < 40 || len(x.Quantiles) != 30 {
		t.Fatal(len(x.Intervals), len(x.Quantiles))
	}
	for _, w := range x.Intervals {
		g := interval(int(w[0]), int(w[1]))
		near(t, fmt.Sprint("low ", w), g[0], w[2])
		near(t, fmt.Sprint("high ", w), g[1], w[3])
	}
	for _, w := range x.Quantiles {
		var df *float64
		if w[1] != 0 {
			df = &w[1]
		}
		near(t, fmt.Sprint("quantile ", w), critical(w[0], df), w[2])
	}
	near(t, "symmetry", critical(0.9, nil), -critical(0.1, nil))
	if g := interval(0, 0); g != [2]float64{0, 1} {
		t.Fatal(g)
	}
}

func TestSeeds(t *testing.T) {
	t.Parallel()
	controls := sample[struct{ Controls [][2]any }](t, "trials.json").Controls
	want := sample[expected](t, "expected.json").Simulation.Seeds
	for i, c := range controls {
		a, b := seeds(42, c[0].(string), int(c[1].(float64)))
		if [2]uint64{a, b} != want[i] {
			t.Fatal(c, a, b)
		}
	}
}
