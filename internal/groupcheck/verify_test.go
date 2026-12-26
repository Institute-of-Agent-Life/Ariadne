package groupcheck

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust/testdata/app"
)

type expectation struct {
	Report       any             `json:"report"`
	Flips        map[string]bool `json:"flips"`
	JointOnly    []string        `json:"joint_only"`
	Undetermined []string        `json:"undetermined"`
}

func TestVerify(t *testing.T) {
	t.Parallel()
	l := setup(t, "main", "python", "batch2", "plain")
	var want struct{ Main, Batch2 expectation }
	load(t, "expected.json", &want)
	metrics := map[string]string{}
	for name, w := range map[string]expectation{"main": want.Main, "python": want.Main, "batch2": want.Batch2} {
		c, e := l.verify(name)
		app.Must(t, e)
		equal(t, name, tree(t, c.Report), w.Report)
		equal(t, name+" flips", tree(t, c.Flips.Joint), tree(t, w.Flips))
		if !slices.Equal(c.JointOnly, w.JointOnly) || !slices.Equal(c.Undetermined, w.Undetermined) {
			t.Error(name, c.JointOnly, c.Undetermined)
		}
		metrics[name] = c.MetricSHA256
		// A product without an influence was estimated, and one that nobody asked for was not.
		a06, a12 := c.Report.LeaveOneOut["a06"], c.Report.LeaveOneOut["a12"]
		if a06.Status != Estimated || name != "batch2" && math.Abs(*a06.Diff) > 1e-12 || a12.Status != NotEstimated || a12.Reason != "not_requested" || a12.Diff != nil {
			t.Error(name, a06, a12)
		}
		if _, known := c.Flips.LeaveOneOut["a12"]; known || c.Flips.LeaveOneOut["a07"] {
			t.Error(name, c.Flips.LeaveOneOut)
		}
		if gone := map[string][]string{"batch2": {"a09"}}[name]; !slices.Equal(c.LooAbsent, gone) || c.LooAbsent == nil {
			t.Error(name, "asked for and not in the sample", c.LooAbsent)
		}
		if x := c.Report.NotRun; len(x) != 1 || x[0].ID != "review" || x[0].Reason != "joint_limit" {
			t.Error(name, x)
		}
	}
	// New data measure the same, and another engine is another setting.
	if metrics["main"] != metrics["batch2"] || metrics["main"] == metrics["python"] {
		t.Error(metrics)
	}
	_, e := l.verify("plain")
	refusal(t, "plain", e, "not_a_group_check", l.set.IDs["plain"])
	id := l.set.IDs["main"]
	if _, e = Verify(l.Runs, l.Workspace, study, id, strings.Repeat("0", 64)); !errors.Is(e, refs.ErrDigest) {
		t.Error("another digest", e)
	}
	if _, e = Verify(l.Runs, l.Workspace, refs.Study{ID: study.ID}, id, app.SHA(t, l.Runs, id)); !errors.Is(e, refs.ErrStudy) {
		t.Error("the real study with the same id", e)
	}
	app.Quarantine(t, l.Workspace, id)
	if _, e = l.verify("main"); !errors.Is(e, trust.ErrUntrusted) {
		t.Error("in quarantine", e)
	}
}

// altered lets the script of the sample write one thing wrongly at the end. swap
// replaces text of the file after that.
func altered(code string) edits {
	const end = `    print("N=",len(frame))` + "\n"
	return edits{"scripts/pipeline.py": app.Swap(end, `    G,swap = OUT/"groupcheck.json",("","")
    g = json.loads(G.read_bytes())
    lo,ev,cs,jo,nr = g["leave_one_out"],g["effective_variation"],g["clean_swap"]["products"],g["joint"],g["not_run"]
    `+code+`
    G.write_text(json.dumps(g).replace(*swap))
`+end)}
}

func declared(change func(check map[string]any)) edits {
	return edits{"model.json": func(b []byte) []byte {
		var m map[string]any
		if json.Unmarshal(b, &m) != nil {
			panic("model.json")
		}
		change(m["groupchecks"].(map[string]any)["main"].(map[string]any))
		b, _ = json.Marshal(m)
		return b
	}}
}

// Each run is a real one whose script reports something that the archive refutes.
func TestVerifyRefuses(t *testing.T) {
	t.Parallel()
	keys := func(rows, count string) string {
		return `k = OUT/"groupcheck/clean-a01.keys"; rows = ` + rows + `; k.write_text("".join(r+"\n" for r in rows)); cs["a01"].update(n=` + count + `,sample_sha256=sha("\n".join(rows)))`
	}
	const lines = `k.read_text().splitlines()`
	cases := map[string][2]string{
		"shares swapped":             {`p = ev["products"]; p["a01"]["share"],p["a02"]["share"] = p["a02"]["share"],p["a01"]["share"]`, "effective_variation.a01.share"},
		"share above one":            {`ev["products"]["a01"]["share"] = 1.5`, "effective_variation.a01.share"},
		"share missing":              {`ev["products"]["a01"]["share"] = None`, "effective_variation.a01.share"},
		"sum negative":               {`ev["products"]["a01"]["sum"] = -1.0`, "effective_variation.a01.sum"},
		"sum missing":                {`del ev["products"]["a01"]["sum"]`, "effective_variation.a01.sum"},
		"total differs":              {`ev["denominator"] *= 2; [p.update(share=p["sum"]/ev["denominator"]) for p in ev["products"].values()]`, "effective_variation.denominator"},
		"total beyond any number":    {`[p.update(sum=0.0,share=0.0) for p in ev["products"].values()]; [ev["products"][a].update(sum=1e308,share=1.0) for a in ("a01","a02")]; ev["denominator"] = 1e308`, "effective_variation.denominator"},
		"small total differs":        {`[p.update(sum=1e-14,share=1.0) for p in ev["products"].values()]; ev["denominator"] = 1e-14`, "effective_variation.denominator"},
		"small share differs":        {`p = ev["products"]["a01"]; ev["denominator"] -= p["sum"]*(1-1e-14); p.update(sum=p["sum"]*1e-14); [q.update(share=q["sum"]/ev["denominator"]) for q in ev["products"].values()]; p["share"] *= 2`, "effective_variation.a01.share"},
		"ratio beyond any number":    {`[p.update(sum=0.0,share=0.0) for p in ev["products"].values()]; ev["products"]["a01"].update(sum=1e300,share=1.0); ev["denominator"] = 1e-300`, "effective_variation.a01.share"},
		"no share without a word":    {`ev.update(status="not_estimable",denominator=0.0); [p.update(sum=0.0,share=None) for p in ev["products"].values()]; del ev["products"]["a03"]["share"]`, "effective_variation.a03.share"},
		"rows of a product":          {`ev["products"]["a01"]["n"] += 1`, "effective_variation.a01.n"},
		"no variation unmarked":      {`ev["denominator"] = 0.0; [p.update(sum=0.0,share=0.0) for p in ev["products"].values()]`, "effective_variation.status"},
		"variation unmarked":         {`ev["status"] = "not_estimable"`, "effective_variation.status"},
		"another method":             {`ev["method"] = "x"`, "effective_variation.method"},
		"product without variation":  {`del ev["products"]["a05"]`, "effective_variation.a05"},
		"base estimate":              {`g["base"]["estimate"] += .1`, "base.estimate"},
		"base error":                 {`g["base"]["se"] += .1`, "base.se"},
		"base interval":              {`g["base"]["ci"][0] -= .1`, "base.ci"},
		"base count":                 {`g["base"]["n"] += 1`, "base.n"},
		"base sample":                {`g["base"]["sample_sha256"] = "0"*64`, "base.sample_sha256"},
		"another term":               {`g["term"] = "lag_x"`, "term"},
		"another level":              {`g["level"] = .9`, "level"},
		"another name":               {`g["name"] = "other"`, "name"},
		"another definition":         {`g["definition_sha256"] = "0"*64`, "definition_sha256"},
		"another schema":             {`g["schema"] = "x"`, "schema"},
		"unknown member":             {`g["note"] = 1`, "out/groupcheck.json"},
		"product missing":            {`del lo["a05"]`, "leave_one_out.a05"},
		"product twice":              {`swap = ('"a05":','"a04":')`, "out/groupcheck.json"},
		"product outside":            {`lo["a99"] = lo["a12"]`, "leave_one_out.a99"},
		"not asked, with a number":   {`lo["a12"]["estimate"] = 1.0`, "leave_one_out.a12.estimate"},
		"not asked, estimated":       {`lo["a12"] = lo["a11"]`, "leave_one_out.a12.status"},
		"not asked, other reason":    {`lo["a12"]["reason"] = "x"`, "leave_one_out.a12.reason"},
		"asked, not estimated":       {`lo["a01"] = lo["a12"]`, "leave_one_out.a01.status"},
		"failed without a reason":    {`lo["a01"] = dict(status="failed")`, "leave_one_out.a01.reason"},
		"failed with a difference":   {`lo["a01"] = dict(status="failed",reason="singular",diff=0.0)`, "leave_one_out.a01.diff"},
		"estimated without an error": {`del lo["a01"]["se"]`, "leave_one_out.a01.se"},
		"error of zero":              {`lo["a01"]["se"] = 0.0`, "leave_one_out.a01.se"},
		"estimate outside":           {`lo["a01"]["ci"] = [5.0,6.0]`, "leave_one_out.a01.ci"},
		"interval of null":           {`lo["a01"]["ci"][0] = None`, "leave_one_out.a01.ci"},
		"count of the rest":          {`lo["a01"]["n"] += 1`, "leave_one_out.a01.n"},
		"sample of the rest":         {`lo["a01"]["sample_sha256"] = lo["a02"]["sample_sha256"]`, "leave_one_out.a01.sample_sha256"},
		"difference":                 {`lo["a01"]["diff"] += .001`, "leave_one_out.a01.diff"},
		"difference near zero":       {`lo["a06"]["diff"] = 3e-9`, "leave_one_out.a06.diff"},
		"not asked, estimate null":   {`lo["a12"]["estimate"] = None`, "leave_one_out.a12.estimate"},
		"not a number":               {`g["base"]["se"] = float("nan")`, "out/groupcheck.json"},
		"too large":                  {`swap = ('"level": 0.95','"level": 1e999')`, "level"},
		"cleaning missing":           {`g["clean_swap"] = None`, "clean_swap"},
		"cleaning of a product":      {`del cs["a03"]`, "clean_swap.a03"},
		"cleaning not asked":         {`cs["a03"] = lo["a12"]`, "clean_swap.a03.status"},
		"another lever":              {`g["clean_swap"]["lever"] = "x"`, "clean_swap.lever"},
		"another cleaning":           {`g["clean_swap"]["value"] = "text"`, "clean_swap.value"},
		"cleaning failed, no reason": {`g["clean_swap"].update(status="failed",products={})`, "clean_swap.reason"},
		"cleaning failed, results":   {`g["clean_swap"].update(status="failed",reason="x")`, "clean_swap.products"},
		"units beyond the product":   {`cs["a01"]["units_changed"] = 9`, "clean_swap.a01.units_changed"},
		"change without a unit":      {`cs["a01"]["units_changed"] = 0`, "clean_swap.a01.estimate"},
		"key lost without a unit":    {keys(lines+"[1:]", "len(rows)") + `; cs["a01"]["units_changed"] = 0`, "clean_swap.a01.keys"},
		"changed units":              {`del cs["a01"]["units_changed"]`, "clean_swap.a01.units_changed"},
		"key file":                   {`cs["a01"]["keys"] = cs["a02"]["keys"]`, "clean_swap.a01.keys"},
		"key lost":                   {keys(lines+"[1:]", `cs["a01"]["n"]`), "clean_swap.a01.n"},
		"key of another product":     {keys(`[r for r in `+lines+` if r!="a02-2025-01"]`, "len(rows)"), "clean_swap.a01.keys"},
		"keys in disorder":           {keys(lines+"[1::-1]+"+lines+"[2:]", "len(rows)"), "clean_swap.a01.keys"},
		"frame lost a row":           {`f = OUT/"frame.csv"; f.write_text("".join(f.read_text().splitlines(True)[:-1]))`, "out/frame.csv"},
		"group missing":              {`del jo[1]`, "joint.dev2"},
		"group twice":                {`jo.append(jo[0])`, "joint"},
		"group with another basis":   {`jo[2]["basis"]["value"] = "dev1"`, "joint.dev3.basis"},
		"members":                    {`jo[2]["members"].pop()`, "joint.dev3.members"},
		"members null":               {`jo[2]["members_absent"] = None`, "joint.dev3.members_absent"},
		"members absent":             {`jo[2]["members_absent"].append("a01")`, "joint.dev3.members_absent"},
		"group not estimated":        {`[jo[2].pop(k) for k in ("estimate","se","ci","n","diff","sample_sha256")]; jo[2].update(status="not_estimated",reason="x")`, "joint.dev3.status"},
		"count without the group":    {`jo[2]["n"] += 1`, "joint.dev3.n"},
		"sample without the group":   {`jo[2]["sample_sha256"] = jo[1]["sample_sha256"]`, "joint.dev3.sample_sha256"},
		"group over the limit":       {`nr.clear()`, "not_run.review"},
		"products over the limit":    {`nr[0]["products"].pop()`, "not_run.review.products"},
		"reason over the limit":      {`nr[0]["reason"] = "x"`, "not_run.review.reason"},
		"over the limit twice":       {`nr.append(nr[0])`, "not_run"},
	}
	for name, x := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runs := t.TempDir()
			id, sha := ran(t, runs, app.Case{Manifest: "python/main-python", Files: altered(x[0])})
			_, e := Verify(runs, t.TempDir(), study, id, sha)
			refusal(t, name, e, "group_check_mismatch", x[1])
		})
	}
	// again gives a table one column more, before or after the others.
	again := func(column string, front bool) func([]byte) []byte {
		return func(b []byte) []byte {
			rows, e := csv.NewReader(bytes.NewReader(b)).ReadAll()
			if e != nil {
				panic(e)
			}
			i := slices.Index(rows[0], column)
			var out bytes.Buffer
			for n, row := range rows {
				value := ""
				if i >= 0 {
					value = row[i]
				} else if n > 0 {
					value = "x"
				}
				if front {
					rows[n] = append([]string{value}, row...)
				} else {
					rows[n] = append(slices.Clone(row), value)
				}
			}
			if e = csv.NewWriter(&out).WriteAll(rows); e != nil {
				panic(e)
			}
			return out.Bytes()
		}
	}
	for name, x := range map[string]struct {
		c     app.Case
		field string
	}{
		"other settings":   {app.Case{Flags: map[string]string{"--vcov": "hc1"}}, "settings"},
		"unknown cleaning": {app.Case{Files: declared(func(d map[string]any) { d["clean"].(map[string]any)["value"] = "none" })}, "clean_swap.value"},
		"unknown lever":    {app.Case{Files: declared(func(d map[string]any) { d["clean"].(map[string]any)["lever"] = "none" })}, "clean_swap.lever"},
		"cleaning in use": {app.Case{Edit: func(m map[string]any) {
			m["steps"].([]any)[0].(map[string]any)["pipeline"].([]any)[0].([]any)[2] = "all"
		}}, "clean_swap.value"},
		"levers of a study":    {app.Case{Files: edits{"levers.json": app.Swap(`"study": "p07-app"`, `"study": "other"`)}}, "levers.json.study"},
		"lever of a model":     {app.Case{Files: edits{"levers.json": app.Swap(`"kind": "enum"`, `"kind": "model"`)}}, "clean_swap.lever"},
		"lever without a kind": {app.Case{Files: edits{"levers.json": app.Swap(`"kind": "enum",`, ``)}}, "clean_swap.lever"},
		"column twice":         {app.Case{Files: edits{"data/products.csv": again("developer", false)}}, "data/products.csv.developer"},
		"column twice first":   {app.Case{Files: edits{"data/products.csv": again("developer", true)}}, "data/products.csv.developer"},
		"product twice":        {app.Case{Files: edits{"data/panel.csv": again("app", false)}}, "data/panel.csv.app"},
		"product twice first":  {app.Case{Files: edits{"data/panel.csv": again("app", true)}}, "data/panel.csv.app"},
		"column of no name":    {app.Case{Files: edits{"data/products.csv": again("", false)}}, "data/products.csv.#5"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runs := t.TempDir()
			x.c.Manifest = "python/main-python"
			id, sha := ran(t, runs, x.c)
			_, e := Verify(runs, t.TempDir(), study, id, sha)
			refusal(t, name, e, "group_check_mismatch", x.field)
		})
	}
}

// What was asked for and could not be estimated stays visible as such, and nobody
// says more of a group than its products allow.
func TestVerifyPartial(t *testing.T) {
	t.Parallel()
	const lost = `lo["a07"] = dict(status="failed",reason="singular")
    g["clean_swap"].update(status="not_estimated",reason="no records",products={})`
	runs, work := t.TempDir(), t.TempDir()
	id, sha := ran(t, runs, app.Case{Manifest: "python/main-python", Files: altered(lost)})
	c, e := Verify(runs, work, study, id, sha)
	app.Must(t, e)
	if len(c.JointOnly) != 0 || !slices.Equal(c.Undetermined, []string{"dev3", "dev4"}) || !c.Flips.Joint["dev3"] || len(c.Flips.CleanSwap) != 0 {
		t.Errorf("%+v", c)
	}
	if _, known := c.Flips.LeaveOneOut["a07"]; known {
		t.Error("a failed refit was judged")
	}
	// A product of the group turns the result around by itself.
	id, sha = ran(t, runs, app.Case{Manifest: "python/main-python", Files: altered(`b = g["base"]["estimate"]; lo["a07"].update(estimate=-b,ci=[-b-.1,-b+.1],diff=-b-b)`)})
	c, e = Verify(runs, work, study, id, sha)
	app.Must(t, e)
	if !c.Flips.LeaveOneOut["a07"] || !c.Flips.Joint["dev3"] || slices.Contains(c.JointOnly, "dev3") {
		t.Errorf("%v %v", c.Flips, c.JointOnly)
	}
	// The same estimate with an interval that reaches zero is another answer.
	id, sha = ran(t, runs, app.Case{Manifest: "python/main-python", Files: altered(`b = lo["a07"]["estimate"]; lo["a07"].update(ci=[b-2*abs(b),b+2*abs(b)])`)})
	c, e = Verify(runs, work, study, id, sha)
	app.Must(t, e)
	if !c.Flips.LeaveOneOut["a07"] || c.Flips.LeaveOneOut["a08"] {
		t.Errorf("%+v", c.Flips)
	}
	// Nobody knows what a group does whose own estimate failed.
	id, sha = ran(t, runs, app.Case{Manifest: "python/main-python", Files: altered(`[jo[2].pop(k) for k in ("estimate","se","ci","n","diff","sample_sha256")]; jo[2].update(status="failed",reason="singular")`)})
	c, e = Verify(runs, work, study, id, sha)
	app.Must(t, e)
	if _, known := c.Flips.Joint["dev3"]; known || !slices.Contains(c.Undetermined, "dev3") || slices.Contains(c.JointOnly, "dev3") {
		t.Errorf("%v %v %v", c.Flips.Joint, c.JointOnly, c.Undetermined)
	}
	// Without variation there are no shares.
	id, sha = ran(t, runs, app.Case{Manifest: "python/main-python", Files: altered(`ev.update(status="not_estimable",denominator=0.0); [p.update(sum=0.0,share=None) for p in ev["products"].values()]`)})
	c, e = Verify(runs, work, study, id, sha)
	app.Must(t, e)
	if x := c.Report.EffectiveVariation; x.Status != NotEstimable || x.Products["a01"].Share != nil || *x.Products["a01"].Sum != 0 {
		t.Errorf("%+v", x)
	}
	// Very small numbers are as good as others, and a cleaning can change every unit.
	id, sha = ran(t, runs, app.Case{Manifest: "python/main-python", Files: altered(`ev["denominator"] *= 1e-14; [p.update(sum=p["sum"]*1e-14) for p in ev["products"].values()]; cs["a01"]["units_changed"] = 8`)})
	c, e = Verify(runs, work, study, id, sha)
	app.Must(t, e)
	if x := c.Report.EffectiveVariation; *x.Denominator > 1e-10 || *x.Products["a01"].Share <= 0 {
		t.Errorf("%+v", x)
	}
	// With room for one more, the list of the researcher is estimated as well, and
	// "all" asks for every product.
	files := declared(func(d map[string]any) { d["joint_limit"], d["loo"] = 9, "all" })
	files["scripts/pipeline.py"] = app.Swap(`if a in definition["loo"]:`, `if definition["loo"]=="all":`)
	id, sha = ran(t, runs, app.Case{Manifest: "python/main-python", Files: files})
	c, e = Verify(runs, work, study, id, sha)
	app.Must(t, e)
	if g := c.Report.Joint; len(g) != 5 || g[4].ID != "review" || !slices.Equal(g[4].Members, []string{"a01", "a03"}) || len(c.Report.NotRun) != 0 || c.Report.LeaveOneOut["a12"].Status != Estimated || len(c.Undetermined) != 0 {
		t.Errorf("%+v", c.Report)
	}
}

// A group none of whose products is in the sample leaves nothing out, so it cannot
// change anything. One with all of them leaves nothing to estimate from.
func TestVerifyEmptyGroup(t *testing.T) {
	t.Parallel()
	group := func(products ...string) edits {
		return declared(func(d map[string]any) {
			d["joint"] = []any{map[string]any{"id": "g", "basis": map[string]any{"researcher": map[string]any{"products": products, "reason": "合成"}}}}
		})
	}
	const claim = `jo[0].update(estimate=.23,ci=[.23-1.96*jo[0]["se"],.23+1.96*jo[0]["se"]],diff=.23-g["base"]["estimate"])`
	for name, x := range map[string]struct{ code, field string }{
		"as it is":         {`pass`, ""},
		"claims a flip":    {claim, "joint.g.estimate"},
		"another error":    {`jo[0]["se"] *= 1.01`, "joint.g.se"},
		"another interval": {`jo[0]["ci"][1] += .001`, "joint.g.ci"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files, runs := group("a09"), t.TempDir()
			files["scripts/pipeline.py"] = altered(x.code)["scripts/pipeline.py"]
			id, sha := ran(t, runs, app.Case{Manifest: "batch2/main-r", Files: files})
			c, e := Verify(runs, t.TempDir(), study, id, sha)
			if x.field != "" {
				refusal(t, name, e, "group_check_mismatch", x.field)
				return
			}
			app.Must(t, e)
			g := c.Report.Joint[0]
			if flip, known := c.Flips.Joint["g"]; flip || !known || len(c.JointOnly) != 0 || len(c.Undetermined) != 0 || len(g.Members) != 0 || !slices.Equal(g.MembersAbsent, []string{"a09"}) {
				t.Errorf("%+v %v %v", c.Flips.Joint, c.JointOnly, g)
			}
		})
	}
	files, runs, all := edits{}, t.TempDir(), []string{}
	for i := range 12 {
		all = append(all, fmt.Sprintf("a%02d", i+1))
	}
	files["model.json"] = group(all...)["model.json"]
	files["scripts/pipeline.py"] = func(b []byte) []byte {
		b = app.Swap(`[r for r in frame if r["app"] not in members]`, `[r for r in frame if r["app"] not in members] or frame`)(b)
		return altered(`jo[0].update(n=0,sample_sha256=sha(""))`)["scripts/pipeline.py"](b)
	}
	id, sha := ran(t, runs, app.Case{Manifest: "python/main-python", Files: files})
	_, e := Verify(runs, t.TempDir(), study, id, sha)
	refusal(t, "nothing left", e, "group_check_mismatch", "joint.g.status")

	// However close to zero the base is, its rounding does not make a flip.
	number := func(x float64) *float64 { return &x }
	c := &Check{Report: Report{Base: Base{Estimate: number(1e-13), CI: []*float64{number(-1), number(1)}}}}
	c.Report.Joint = []Joint{{Refit: Refit{Status: Estimated, Estimate: number(-1e-13), CI: c.Report.Base.CI}, Group: estmodel.Group{ID: "g"}, Members: []string{}}}
	if c.judge(); c.Flips.Joint["g"] || len(c.JointOnly) != 0 {
		t.Error(c.Flips, c.JointOnly)
	}
}

// Every member of the report says something or is not there. Decoding alone would
// take null for a number that is missing, and for an empty list.
func TestReportSaysAll(t *testing.T) {
	t.Parallel()
	l := setup(t, "main")
	raw, e := os.ReadFile(l.Runs + "/" + l.set.IDs["main"] + "/outputs/" + output)
	app.Must(t, e)
	var whole map[string]any
	app.Must(t, json.Unmarshal(raw, &whole))
	refused := func(field string) {
		t.Helper()
		b, e := json.Marshal(whole)
		app.Must(t, e)
		_, e = parse(b)
		refusal(t, field, e, "group_check_mismatch", field)
	}
	count := 0
	// said tries null for every member below x. Products are data, not members.
	var said func(x any, at string)
	said = func(x any, at string) {
		switch x := x.(type) {
		case map[string]any:
			for _, name := range sorted(x) {
				value, field := x[name], strings.TrimPrefix(at+"."+name, ".")
				if name == "products" {
					if _, table := value.(map[string]any); table {
						said(value, at)
						continue
					}
				}
				if !strings.HasPrefix(name, "a") && name != "id" && name != "share" && name != "clean_swap" {
					x[name] = nil
					refused(field)
					count++
					x[name] = value
				}
				said(value, field)
			}
		case []any:
			for i, value := range x {
				if group, ok := value.(map[string]any); ok {
					id := group["id"].(string)
					group["id"] = nil // so it has only its place to be named by
					refused(fmt.Sprintf("%s.%d.id", at, i))
					group["id"] = id
					said(value, at+"."+id)
				}
			}
		}
	}
	said(whole, "")
	if count < 200 {
		t.Error("tried only", count)
	}
	for _, place := range []struct {
		of map[string]any
		at string
	}{
		{whole["leave_one_out"].(map[string]any)["a12"].(map[string]any), "leave_one_out.a12"},
		{whole["joint"].([]any)[2].(map[string]any), "joint.dev3"},
		{whole["clean_swap"].(map[string]any)["products"].(map[string]any)["a03"].(map[string]any), "clean_swap.a03"},
	} {
		maps.DeleteFunc(place.of, func(name string, _ any) bool {
			return !slices.Contains([]string{"id", "basis", "members", "members_absent"}, name)
		})
		place.of["status"], place.of["reason"] = Failed, "singular"
		for field, empty := range map[string]any{"estimate": nil, "se": nil, "ci": nil, "n": nil, "diff": nil, "sample_sha256": ""} {
			place.of[field] = empty
			refused(place.at + "." + field)
			delete(place.of, field)
		}
	}
	for _, name := range []string{"clean_swap", "joint", "not_run", "level"} {
		value := whole[name]
		delete(whole, name)
		refused(name)
		whole[name] = value
	}
}

// The value that a run cleaned with is in its command, or it is the default.
func TestAdopted(t *testing.T) {
	t.Parallel()
	v := &baseline.VerifiedRun{}
	v.Manifest.Steps = []baseline.Step{{Name: "other", Pipeline: [][]string{{"x"}, {"tool", "b"}}}, {Name: "clean", Pipeline: [][]string{{"x"}, {"tool", "a"}}}}
	l := branch.Levers{Step: "clean", Stage: 1}
	values := map[string]branch.Value{"one": {Argv: "a"}, "two": {Argv: "b"}}
	m := &estmodel.Model{Flags: map[string]string{"--one": `["two"]`, "--both": `["one","two"]`}}
	for name, x := range map[string]struct {
		branch.Lever
		value string
	}{
		"place":           {branch.Lever{Kind: "enum", Position: 1, Values: values}, "one"},
		"no such place":   {branch.Lever{Kind: "enum", Position: 2, Values: values}, ""},
		"place of a tool": {branch.Lever{Kind: "enum", Values: map[string]branch.Value{"one": {Argv: "tool"}}}, ""},
		"unknown value":   {branch.Lever{Kind: "enum", Position: 1, Values: map[string]branch.Value{"two": {Argv: "b"}}}, ""},
		"flag":            {branch.Lever{Kind: "option", Flag: "--one", Default: "one", Values: values}, "two"},
		"default":         {branch.Lever{Kind: "option", Flag: "--none", Default: "one", Values: values}, "one"},
		"flag twice":      {branch.Lever{Kind: "option", Flag: "--both", Default: "one", Values: values}, ""},
		"a list":          {branch.Lever{Kind: "set", Flag: "--one", Values: values}, ""},
	} {
		if value, ok := adopted(v, m, l, x.Lever); value != x.value || ok != (x.value != "") {
			t.Error(name, value, ok)
		}
	}
}

// Looking at a check leaves everything of the workspace as it was.
func TestVerifyChangesNothing(t *testing.T) {
	t.Parallel()
	l := setup(t, "main", "python")
	id := l.set.IDs["main"]
	app.Derive(t, l.Dispatcher, l.set.IDs["python"], "r")
	l.mainline(id)
	work, runs := app.Tree(t, l.Workspace), app.Tree(t, l.Runs)
	_, e := l.verify("main")
	app.Must(t, e)
	_, e = ReadTiming(l.Runs, l.Workspace, study, id, app.SHA(t, l.Runs, id))
	app.Must(t, e)
	equal(t, "workspace", tree(t, app.Tree(t, l.Workspace)), tree(t, work))
	equal(t, "archive", tree(t, app.Tree(t, l.Runs)), tree(t, runs))
	if list, e := l.Dispatcher.Proposals(); e != nil || len(list) != 1 || len(slices.DeleteFunc(sorted(work), func(p string) bool { return !strings.HasPrefix(p, "mainline") })) == 0 {
		t.Error("nothing was there to change", len(list), e)
	}
}
