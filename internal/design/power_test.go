package design

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func near(t testing.TB, got, want float64) {
	t.Helper()
	if math.IsNaN(got) || math.Abs(got-want) > 1e-9*math.Abs(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// scenarios are the assumptions of the sample. What the sample leaves to its
// checker is written out here, because the core has no defaults.
func scenarios(t testing.TB) map[string]Assumptions {
	t.Helper()
	list := sample[map[string]Assumptions](t, "power.json")
	for name, a := range list {
		a.Name, a.Outcome, a.Sizes, a.Sides = name, "continuous", "equal", 2
		list[name] = a
	}
	return list
}

type answer struct {
	Feasible    bool
	Q           *int
	Recruit     []int
	Cost        *int64
	Method      string
	Detectable  *float64
	MinimumCost *int64 `json:"minimum_cost"`
}

type answered struct {
	Forward, Reverse, Minimum answer
	Formula                   int
	Limited                   bool
	Choices                   []string
}

func (w answered) check(t testing.TB, name string, got Estimate) {
	t.Helper()
	for side, x := range map[string]struct {
		got  Point
		want answer
	}{"forward": {got.Forward, w.Forward}, "reverse": {got.Reverse, w.Reverse}, "minimum": {got.Minimum, w.Minimum}} {
		g := x.got
		equal(t, []any{name, side, g.Feasible, g.Q, g.Recruit, g.Cost, g.Method, g.MinimumCost},
			[]any{name, side, x.want.Feasible, x.want.Q, x.want.Recruit, x.want.Cost, x.want.Method, x.want.MinimumCost})
		if x.want.Detectable != nil {
			near(t, *g.Detectable, *x.want.Detectable)
		}
	}
	if got.Formula != nil && *got.Formula != w.Formula || got.Limited != w.Limited || !slices.Equal(codes(got.Choices), w.Choices) {
		t.Fatal(name, got.Formula, got.Limited, codes(got.Choices))
	}
}

func TestP12_R12_07_Power(t *testing.T) {
	t.Parallel()
	want := expected(t).Power
	for name, a := range scenarios(t) {
		var w answered
		must(t, json.Unmarshal(want[name], &w))
		got, err := a.Estimate()
		must(t, err)
		w.check(t, name, got)
	}
	// The cost of the answer, given back as a budget, finds the same size.
	for _, r := range [][]int{{1, 1}, {1, 2}, {3, 5}} {
		for _, loss := range []json.Number{"0", "0.07", "0.15", "0.333"} {
			a := scenarios(t)["loss"]
			a.R, a.TeamLoss, a.MaxUnits = r, loss, 4000
			there, err := a.Estimate()
			must(t, err)
			a.Budget = there.Forward.Cost
			back, err := a.Estimate()
			must(t, err)
			if *back.Reverse.Q != *there.Forward.Q || *back.Reverse.Detectable > 0.4 {
				t.Fatal(r, loss, *back.Reverse.Q, *there.Forward.Q)
			}
			*a.Budget--
			if back, err = a.Estimate(); err != nil || *back.Reverse.Q != *there.Forward.Q-1 {
				t.Fatal("one unit of money less", r, loss, err)
			}
		}
	}
	free, err := scenarios(t)["free"].Estimate()
	must(t, err)
	if free.Limited || !slices.Contains(codes(free.Notes), "cost_free") || *free.Reverse.Q != 50 {
		t.Fatal("a price of zero", codes(free.Notes))
	}
	// Four groups and an interaction.
	a := scenarios(t)["ratio"]
	a.R, a.Contrast, a.MaxUnits = []int{1, 1, 1, 1}, []int{1, -1, -1, 1}, 1000
	four, err := a.Estimate()
	must(t, err)
	near(t, *four.Forward.Detectable, (1.959963984540054+0.8416212335729143)*math.Sqrt(4*0.36/float64(*four.Forward.Q)))
	// A ratio that is only approximate says what it became.
	a = scenarios(t)["ratio"]
	a.Approximate = true
	rough, err := a.Estimate()
	must(t, err)
	if u := rough.Forward.Units; *rough.Forward.Detectable > 0.4 || u[0]+u[1] > 81 || !slices.Contains(codes(rough.Notes), "approximate") {
		t.Fatal(u, codes(rough.Notes))
	}
}

// Outside its range the formula gives no number at all.
func TestNeedsSimulation(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*Assumptions){
		"too few units": func(a *Assumptions) { a.MaxUnits = 29 },
		"binary":        func(a *Assumptions) { a.Outcome = "binary" },
		"unequal teams": func(a *Assumptions) { a.Sizes = "unequal" },
		"empty teams":   func(a *Assumptions) { a.PersonLoss = "0.9" },
	} {
		a := scenarios(t)["ratio"]
		change(&a)
		x, err := a.Estimate()
		must(t, err)
		for _, p := range []Point{x.Forward, x.Reverse, x.Minimum} {
			if p.Method != "needs_simulation" || p.Detectable != nil || p.Q != nil {
				t.Error(name, p)
			}
		}
		if x.Formula != nil || slices.Contains(codes(x.Notes), "normal") {
			t.Error(name, "still names the formula")
		}
	}
	a := scenarios(t)["ratio"]
	a.Delta = "0.001"
	if x, err := a.Estimate(); err != nil || x.Forward.Method != "infeasible" || *x.Forward.MinimumCost != 650 {
		t.Error(x.Forward, err)
	}
}

func TestPowerRefusals(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*Assumptions){
		"r":             func(a *Assumptions) { a.R = []int{2, 4} },
		"contrast":      func(a *Assumptions) { a.Contrast = []int{1, 1} },
		"m":             func(a *Assumptions) { a.M = 0 },
		"rho":           func(a *Assumptions) { a.Rho = "-0.1" },
		"variance":      func(a *Assumptions) { a.Variance = "0" },
		"alpha":         func(a *Assumptions) { a.Alpha = "1" },
		"sides":         func(a *Assumptions) { a.Sides = 0 },
		"power":         func(a *Assumptions) { a.Power = "0.025" },
		"delta":         func(a *Assumptions) { a.Delta = "" },
		"team_loss":     func(a *Assumptions) { a.TeamLoss = "1" },
		"person_loss":   func(a *Assumptions) { a.PersonLoss = "-1" },
		"min_units":     func(a *Assumptions) { a.MinUnits = 9 },
		"max_units":     func(a *Assumptions) { a.MaxUnits = 0 },
		"budget":        func(a *Assumptions) { a.Budget = ptr(int64(-1)) },
		"price_micros":  func(a *Assumptions) { a.Person = -1 },
		"outcome":       func(a *Assumptions) { a.Outcome = "" },
		"sizes":         func(a *Assumptions) { a.Sizes = "" },
		"rho#one":       func(a *Assumptions) { a.M = 1 },
		"r#one":         func(a *Assumptions) { a.R = []int{1} },
		"contrast#four": func(a *Assumptions) { a.R = []int{1, 1, 1} },
		"price_micros#": func(a *Assumptions) { a.Team = math.MaxInt64 },
		"delta#huge":    func(a *Assumptions) { a.Delta = "1e200" },
		"variance#huge": func(a *Assumptions) { a.Variance = "1e300" },
		"variance#tiny": func(a *Assumptions) { a.Variance = "1e-999999999" },
	} {
		a := scenarios(t)["ratio"]
		change(&a)
		_, err := a.Estimate()
		want, _, _ := bytes.Cut([]byte(name), []byte("#"))
		field(t, err, string(want))
	}
}

// The checker of the sample was written apart from this package. Both have to
// agree far from the usual values as well.
func TestPowerAgreesWithChecker(t *testing.T) {
	t.Parallel()
	cases := map[string]map[string]any{}
	for i, x := range []struct {
		alpha, power, rho, delta string
		sides                    int
	}{
		{"0.05", "0.8", "0.2", "0.4", 1}, {"0.05", "0.05000000000001", "0.2", "0.4", 1}, {"0.05", "0.0250001", "0.2", "0.4", 2}, {"0.05", "0.026", "0", "0.4", 2},
		{"1e-12", "0.8", "0.05", "0.7", 2}, {"1e-30", "0.999999999999", "0.01", "1.5", 1}, {"0.9", "0.99", "1", "0.9", 1}, {"0.4", "0.5", "0.3", "0.2", 2}, {"0.005", "0.95", "0.111", "0.123", 2},
	} {
		for j, r := range [][]int{{1, 1}, {3, 7}} {
			for k, loss := range [][2]string{{"0", "0"}, {"0.15", "0.2"}, {"0.29", "0.07"}} {
				cases[fmt.Sprint(i, j, k)] = map[string]any{"r": r, "m": 7, "rho": json.Number(x.rho), "variance": json.Number("1.7"), "alpha": json.Number(x.alpha),
					"power": json.Number(x.power), "sides": x.sides, "delta": json.Number(x.delta), "min_units": 11, "max_units": 5000,
					"team_loss": json.Number(loss[0]), "person_loss": json.Number(loss[1]), "fixed": 13, "team": 17, "person": 3, "budget": 40000 + 1000*i}
			}
		}
	}
	input, err := json.Marshal(cases)
	must(t, err)
	dir, err := os.Getwd()
	must(t, err)
	c := exec.Command("/usr/bin/python3", "-I", "-c", `
import json,sys
sys.path.insert(0,sys.argv[1]); sys.dont_write_bytecode = True
import check,design
print(json.dumps({k:design.power(v) for k,v in check.decode(sys.stdin.read()).items()}))`, dir+"/"+examples)
	c.Stdin, c.Stderr = bytes.NewReader(input), os.Stderr
	out, err := c.Output()
	must(t, err)
	var want map[string]answered
	must(t, json.Unmarshal(out, &want))
	if len(want) != len(cases) {
		t.Fatal(len(want))
	}
	for name, x := range cases {
		b, err := json.Marshal(x)
		must(t, err)
		var a Assumptions
		must(t, json.Unmarshal(b, &a))
		a.Outcome, a.Sizes = "continuous", "equal"
		got, err := a.Estimate()
		must(t, err)
		want[name].check(t, name, got)
	}
}

func TestPowerPage(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	p.Allocation = &Allocation{"team", "person", nil, nil, true}
	ref, basis := l.save(p), l.keep("measure", "earlier")
	a := scenarios(t)["ratio"]
	b := a
	b.Name, b.Basis, b.Delta = "依据旧数据", &basis, "0.5"
	x, err := l.Power(ref, []Assumptions{a, b}, nil)
	must(t, err)
	// A scenario without a source is called an assumption.
	if !x.Estimates[0].Assumed || !slices.Contains(codes(x.Estimates[0].Notes), "assumed") || x.Estimates[1].Assumed || x.Simulation != nil {
		t.Fatal(x)
	}
	equal(t, x.Groups, []string{"slow", "fast"})
	c := a
	c.R, c.Contrast = []int{1, 1, 1}, []int{1, 0, -1}
	_, err = l.Power(ref, []Assumptions{c}, nil)
	field(t, err, "r")
	b.Basis = &refs.Ref{Study: study, Kind: "measure", ID: "none", Version: 1}
	_, err = l.Power(ref, []Assumptions{b}, nil)
	is(t, err, refs.ErrNotFound)
}
