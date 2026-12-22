package simulate

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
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
text = json.dumps(report)
if case==35: text = text.replace('"df"','"df":1,"df"')
Path("out/model.json").write_text(text)
Path("out/terms.json").write_text(json.dumps(out))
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
		26: "report.inference.df", 27: "report.inference.se", 28: "", 29: "report.term", 30: "terms.level", 31: "report.sample", 32: "terms", 33: "terms", 34: "terms.df", 35: "report", 36: "output_size", 37: "terms"}
	last := p.Scenarios[4]
	p.Scenarios = p.Scenarios[:4]
	for i := range want {
		s := last
		s.ID, s.Kind, s.Params = fmt.Sprint("case", i), "custom", Setting{Effect: s.Params.Effect, Teams: ptr(i)}
		p.Scenarios = append(p.Scenarios, s)
	}
	w := l.begin(l.save(p, 0))
	for i, class := range want {
		key := fmt.Sprint("case", i)
		r, err := w.replicate(context.Background(), w.stream(key), 1)
		must(t, err)
		outcome := NoEstimate
		if class == "" {
			outcome = Estimated
			g, err := team(0)(w.setup, w.stream(key), 1)
			must(t, err)
			if len(r.Terms) != 3 {
				t.Fatal(r)
			}
			for _, m := range r.Terms {
				j := slices.IndexFunc(g.Terms, func(x Term) bool { return x.Term == m.Term })
				near(t, m.Term, m.Estimate, g.Terms[j].Estimate)
				near(t, m.Term, m.SE, g.Terms[j].SE)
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
