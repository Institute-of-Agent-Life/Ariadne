package simulate

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// broad is the script of the sample for every column of answers. The number of
// teams chooses what goes wrong, since a script knows nothing but its data.
const broad = `import csv,json,math,statistics,sys
from pathlib import Path
import analyze
rows = analyze.read("input")
teams = {r["assign_unit"]:r["group"] for r in analyze.read("assignment")}
analyze.main()
report = json.loads(Path("out/model.json").read_text())
terms = []
for name in [k for k in rows[0] if k not in ("observe_unit","y")]:
    means = {t:statistics.mean(float(r[name]) for r in rows if r[name] and r["observe_unit"].startswith(t+"-")) for t in teams}
    a,b = [[means[t] for t in teams if teams[t]==g] for g in ("fast","slow")]
    x = statistics.mean(a)-statistics.mean(b)
    se = math.sqrt(statistics.variance(a)/len(a)+statistics.variance(b)/len(b))
    terms.append(dict(term=name,estimate=x,se=se,df="normal",level=.95,ci=[x-1.959963984540054*se,x+1.959963984540054*se]))
out = dict(schema="ariadne.model-terms/v1",converged=True,flags=[],terms=terms)
first, inf = terms[0], report["inference"]
report["formula"]["terms"] = ["fast","unique","second"]
case = len(teams)//2
if case==11: del out["converged"]
if case==12: out["converged"] = None
if case==13: out["converged"] = False
if case==14: terms.pop()
if case==15: terms.append(dict(first))
if case==16: terms.append(dict(first,term=first["term"]+"\u200b"))
if case==17: first["estimate"] = None
if case==18: first["estimate"] = "1"
if case==19: first["se"] = 0
if case==20: first["df"] = 0
if case==21: first["level"] = .9
if case==22: first["ci"] = [5,6]
if case==23: first["term"] = "fast"
if case==24: out["flags"] = None
if case==25: out["flags"],out["converged"] = ["few teams"],False
if case==26: inf["df"] = "t"
if case==27: inf["se"] = 9
if case==28: inf["df"] = 12.5
if case==29: report["term"] = "other"
if case==30: inf["level"] = .9
if case==31: report["sample"] = "all"
if case==32: first["estimate"] = 7e999
if case==33: out["extra"] = 1
if case==34: inf["df"] = -1
if case==37: out["schema"] = "x"
if case==38: first["df"] = "12"
if case==39: first["df"] = None
if case==40: del first["df"]
if case==41: first["df"] = .0999
if case==42: first["df"] = .1
if case==43: inf["df"] = "12"
if case==44: inf["df"] = .009
if case==45: inf["df"] = None
text = json.dumps(report)
if case==35: text = text.replace('"df"','"df":1,"df"')
if case==46: text = text.replace('"df": '+json.dumps(inf["df"]),'"df": "n'+chr(92)+'u006frmal"')
Path("out/model.json").write_text(text)
text = json.dumps(out)
if case==46: text = text.replace('normal','n'+chr(92)+'u006frmal')
Path("out/terms.json").write_text(text)
if case==36: Path("out/terms.json").write_text(" "*(65<<20))
`

// experiment stores the design of the sample and an analysis that reports what it
// needs to tell the mechanisms apart.
func (l *lab) experiment(change func(*design.Analysis)) design.Analysis {
	l.t.Helper()
	d := sample[design.Design](l.t, "design.json")
	d.Material = nil
	for i, m := range d.Mechanisms {
		d.Mechanisms[i] = l.put("model", m.ID, map[string]string{"id": m.ID})
	}
	ref := l.put("design", "design", d)
	a := analysis(l.t)
	l.uses(broad)(&a)
	var m struct{ Files []any }
	must(l.t, json.Unmarshal(a.Manifest, &m))
	b, err := os.ReadFile(examples + "analyze.py")
	must(l.t, err)
	a.Manifest = edit(l.t, a.Manifest, append(m.Files, map[string]string{"path": "analyze.py", "role": "script", "sha256": fs.Hash(b)}), "files")
	a.Manifest = edit(l.t, a.Manifest, []string{"/usr/bin/python3", "-c", "import sys; sys.path.insert(0,'.'); exec(open('other.py').read())"}, "steps", 0, "pipeline", 0)
	a.Manifest = edit(l.t, a.Manifest, []string{"out/sample.csv", "out/population.csv", "out/model.json", "out/terms.json"}, "steps", 0, "outputs")
	a.Design = &ref
	for _, term := range []string{"unique", "second"} {
		c := a.Primary
		c.Contrast.Term = term
		a.Comparisons = append(a.Comparisons, design.Extra{ID: term, Comparison: c})
	}
	a.Decl = edit(l.t, a.Decl, []string{"fast", "unique", "second"}, "base", "terms")
	if change != nil {
		change(&a)
	}
	return a
}

// mechanisms adds what each mechanism does to each column.
func mechanisms(p *Plan) {
	effects := func(unique, second json.Number) map[string]json.Number {
		return map[string]json.Number{"y": "1", "unique": unique, "second": second}
	}
	p.Generator.Params.Mechanisms = map[string]map[string]json.Number{"warm": effects("1", "-1"), "skill": effects("-1", "1")}
	p.Generator.Params.Conditions = []Condition{{ID: "base"}, {ID: "noise", Params: Setting{Noise: ptr(json.Number("9"))}}}
}

// Whatever a report leaves open is no estimate.
func TestUnclearReports(t *testing.T) {
	l := fresh(t)
	a := l.experiment(nil)
	o, err := l.Design.SaveAnalysis(study, me, design.AnalysisRequest{Head: l.head("", 0), Analysis: a})
	must(t, err)
	p := plan(t, "simulation.json", o.Ref)
	mechanisms(&p)
	want := map[int]string{10: "", 11: "terms.converged", 12: "terms.converged", 13: "not_converged", 14: "terms.missing", 15: "terms.repeated", 16: "terms.term",
		17: "terms.estimate", 18: "terms.estimate", 19: "terms.se", 20: "terms.df", 21: "terms.level", 22: "terms.ci", 23: "terms.repeated", 24: "terms", 25: "not_converged",
		26: "report.inference.df", 27: "report.inference.se", 28: "", 29: "report.term", 30: "terms.level", 31: "report.sample", 32: "terms", 33: "terms", 34: "terms.df", 35: "report", 36: "output_size", 37: "terms",
		38: "terms.df", 39: "terms.df", 40: "terms.df", 41: "terms.df_range", 42: "", 43: "report.inference.df", 44: "terms.df_range", 45: "report.inference.df", 46: ""}
	last, version, w := p.Scenarios[4], 0, (*work)(nil)
	p.Scenarios = p.Scenarios[:4]
	numbers := slices.Sorted(maps.Keys(want))
	for at, i := range numbers {
		class := want[i]
		if at%20 == 0 { // a plan has room for so many
			p.Scenarios = p.Scenarios[:4]
			for _, i := range numbers[at:min(at+20, len(numbers))] {
				s := last
				s.ID, s.Kind, s.Params = fmt.Sprint("case", i), "custom", Setting{Effect: s.Params.Effect, Teams: ptr(i)}
				p.Scenarios = append(p.Scenarios, s)
			}
			w = l.begin(l.save(p, version))
			version++
		}
		key := fmt.Sprint("case", i)
		r, err := w.replicate(context.Background(), w.at(key), 1)
		must(t, err)
		outcome := NoEstimate
		if class == "" {
			outcome = Estimated
			g, err := team(0)(w.setup, w.at(key), 1)
			must(t, err)
			if len(r.Terms) != 3 {
				t.Fatal(r)
			}
			for _, m := range r.Terms {
				j := slices.IndexFunc(g.Terms, func(x Term) bool { return x.Term == m.Term })
				near(t, m.Term, m.Estimate, g.Terms[j].Estimate)
				near(t, m.Term, m.SE, g.Terms[j].SE)
			}
			if i == 46 && (r.Terms[0].DF != nil || r.Terms[1].DF != nil) {
				t.Fatal(r.Terms)
			}
			if i == 28 && (r.Terms[0].DF == nil || *r.Terms[0].DF != 12.5) {
				t.Fatal(r.Terms[0])
			}
		}
		if r.Outcome != outcome || r.Class != class {
			t.Errorf("case %d: got %s %s, want %s", i, r.Outcome, r.Class, class)
		}
		if i == 25 && !slices.Equal(r.Flags, []string{"few teams"}) {
			t.Error(r.Flags)
		}
	}
	empty(t, l)
}

// The report of the terms counts by where it is, not by how the manifest writes
// it. A warning counts only beside a word on convergence.
func TestTermsReport(t *testing.T) {
	t.Parallel()
	l, version := fresh(t), 0
	const (
		none  = `{"schema":"ariadne.model-terms/v1","converged":false,"flags":["few answers"],"terms":[]}`
		main  = "import analyze,json\nfrom pathlib import Path\nanalyze.main()\n"
		again = main + "r=json.loads(Path('out/model.json').read_text())\n%s\nPath('out/model.json').write_text(json.dumps(r))"
	)
	writes := func(text string) string { return main + "Path('out/terms.json').write_text('''" + text + "''')" }
	unsaid := strings.Replace(none, `"converged":false,`, "", 1)
	fine := strings.Replace(none, "false", "true", 1)
	for name, c := range map[string]struct {
		script, output, stdout string // where the terms are written or printed
		outcome, class         string
		flags                  int
	}{
		"quoted":           {fmt.Sprintf(again, `r["inference"]["df"]="12"`), "", "", NoEstimate, "report.inference.df", 0},
		"plain":            {writes(none), "out/terms.json", "", NoEstimate, "not_converged", 1},
		"spelled":          {writes(none), "./out//terms.json", "", NoEstimate, "not_converged", 1},
		"printed":          {main, "", "out/terms.json", NoEstimate, "not_converged", 1},
		"printed, spelled": {main, "", "./out//terms.json", NoEstimate, "not_converged", 1},
		"unsaid":           {writes(unsaid), "out/terms.json", "", NoEstimate, "terms.converged", 0},
		"converged":        {writes(fine), "out/terms.json", "", Estimated, "", 1},
		"not there":        {main, "", "", Estimated, "", 0},
		"normal":           {fmt.Sprintf(again, `r["inference"]["df"]="normal"`), "", "", Estimated, "", 0},
		"version":          {fmt.Sprintf(again, `r["inference"]["df"]="normal";r["engine"]["version"]="0.0"`), "", "", NoEstimate, "report.engine.version", 0},
		"algorithm":        {fmt.Sprintf(again, `r["inference"]["df"]="normal";del r["engine"]["algorithm"]`), "", "", NoEstimate, "report.engine.algorithm", 0},
		"defaults":         {fmt.Sprintf(again, `r["inference"]["df"]="normal";del r["engine"]["defaults"]`), "", "", NoEstimate, "report.engine.defaults", 0},
	} {
		analysis := l.analyse(func(a *design.Analysis) {
			l.uses(c.script)(a)
			b, err := os.ReadFile(examples + "analyze.py")
			must(t, err)
			l.support(a, map[string]string{"path": "analyze.py", "role": "script", "sha256": fs.Hash(b)})
			a.Manifest = edit(t, a.Manifest, []string{"/usr/bin/python3", "-c", "import sys; sys.path.insert(0,'.'); exec(open('other.py').read())"}, "steps", 0, "pipeline", 0)
			outputs := []string{"out/sample.csv", "out/population.csv", "out/model.json"}
			if c.output != "" {
				outputs = append(outputs, c.output)
			}
			a.Manifest = edit(t, a.Manifest, outputs, "steps", 0, "outputs")
			if c.stdout != "" {
				var m struct{ Steps []any }
				must(t, json.Unmarshal(a.Manifest, &m))
				a.Manifest = edit(t, a.Manifest, append(m.Steps, map[string]any{"name": "terms", "role": "adapter", "workdir": ".", "timeout_seconds": 9,
					"pipeline": []any{[]string{"/bin/echo", none}}, "stdout": c.stdout, "outputs": []string{}}), "steps")
			}
		})
		p := plan(t, "simulation.json", analysis)
		if c.output+c.stdout != "" {
			p.Scenarios[2].Expected = Expected{Mode: "flags", Flag: ptr("few answers"), MinShare: ptr(json.Number("0.9"))}
		}
		w := l.begin(l.save(p, version))
		version++
		r, err := w.replicate(context.Background(), w.at("loss"), 1)
		must(t, err)
		if r.Outcome != c.outcome || r.Class != c.class || len(r.Flags) != c.flags {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

// A declared report of the terms is read, or the plan is refused.
func TestTermsReportHasOnePlace(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	for i, c := range []struct {
		outputs []string
		stdout  string
		refused string
	}{
		{nil, "", ""},
		{[]string{"out/terms.json"}, "", ""},
		{[]string{"out/terms.json.txt", "out/my-terms.json"}, "", ""},
		{[]string{"reports/terms.json"}, "", "reports/terms.json"},
		{[]string{"terms.json"}, "", "terms.json"},
		{[]string{"out/deep/terms.json"}, "", "out/deep/terms.json"},
		{[]string{"out/Terms.json"}, "", "out/Terms.json"},
		{nil, "reports/terms.json", "reports/terms.json"},
		{[]string{"out/terms.json"}, "reports/terms.json", "reports/terms.json"},
		{[]string{"out/terms.json", "reports/terms.json"}, "", "reports/terms.json"},
		{[]string{"reports/terms.json", "out/terms.json"}, "", "reports/terms.json"},
	} {
		a := analysis(t)
		a.Manifest = edit(t, a.Manifest, append([]string{"out/sample.csv", "out/population.csv", "out/model.json"}, c.outputs...), "steps", 0, "outputs")
		if c.stdout != "" {
			var m struct{ Steps []any }
			must(t, json.Unmarshal(a.Manifest, &m))
			a.Manifest = edit(t, a.Manifest, append(m.Steps, map[string]any{"name": "terms", "role": "adapter", "workdir": ".", "timeout_seconds": 9,
				"pipeline": []any{[]string{"/bin/echo", "x"}}, "stdout": c.stdout, "outputs": []string{}}), "steps")
		}
		o, err := l.Design.SaveAnalysis(study, me, design.AnalysisRequest{Head: l.head("", 0), Analysis: a})
		must(t, err)
		_, err = l.Save(study, me, PlanRequest{l.head(fmt.Sprint("plan", i), 0), plan(t, "simulation.json", o.Ref)})
		if c.refused == "" {
			must(t, err)
		} else {
			field(t, err, "analysis.manifest.outputs."+c.refused)
		}
	}
}

// With a design the groups are levels of the factor that has the main term.
func TestGroupsAreThoseOfTheDesign(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	o, err := l.Design.SaveAnalysis(study, me, design.AnalysisRequest{Head: l.head("", 0), Analysis: l.experiment(nil)})
	must(t, err)
	for i, c := range []struct {
		groups []string
		ok     bool
	}{{[]string{"fast", "slow"}, true}, {nil, true}, {[]string{"slow", "fast"}, false}, {[]string{"fast", "high"}, false}, {[]string{"low", "high"}, false}, {[]string{"red", "blue"}, false}, {[]string{"fast"}, false}} {
		p := plan(t, "simulation.json", o.Ref)
		p.Generator.Params.Groups = c.groups
		o, err := l.Save(study, me, PlanRequest{l.head(fmt.Sprint("plan", i), 0), p})
		if !c.ok {
			field(t, err, "generator.params.groups")
			continue
		}
		must(t, err)
		x, err := l.load(o.Ref)
		must(t, err)
		if got := x.streams[0].world.groups; got != [2]string{"fast", "slow"} {
			t.Fatal(got)
		}
	}
	// A script that has the groups the wrong way round does not pass.
	l.arithmetic(func(x *setup, s stream, rep int) (Rep, error) {
		r, err := team(0)(x, s, rep)
		for i, m := range r.Terms {
			r.Terms[i].Estimate, r.Terms[i].CI = -m.Estimate, [2]float64{-m.CI[1], -m.CI[0]}
		}
		return r, err
	})
	p := plan(t, "simulation.json", l.analyse(nil))
	if _, r := l.finish(l.save(p, 0)); r.Verdict != Fail || scenario(r, "known").Verdict != Fail || scenario(r, "zero").Verdict != Pass {
		t.Fatal(r)
	}
}
