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
		"total too small":            {`ev.update(status="not_estimable",denominator="?"); [p.update(sum=0.0,share=None) for p in ev["products"].values()]; ev["products"]["a01"]["sum"] = "?"; swap = ('"?"',"1e-1000")`, "effective_variation.denominator"},
		"sum too small, negative":    {`p = ev["products"]; p["a01"]["sum"] = 0.0; ev["denominator"] = sum(q["sum"] for q in p.values()); [q.update(share=q["sum"]/ev["denominator"]) for q in p.values()]; p["a01"]["sum"] = "?"; swap = ('"?"',"-1e-1000")`, "effective_variation.a01.sum"},
		"share too small to hold":    {`[p.update(sum=0.0,share=0.0) for p in ev["products"].values()]; ev["products"]["a01"]["sum"] = 1e-200; ev["products"]["a02"].update(sum=1e200,share=1.0); ev["denominator"] = 1e200`, "effective_variation.a01.share"},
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
		"cleaned away, other result": {keys(`[r for r in `+lines+` if r[:3]!="a01"]`, "len(rows)"), "clean_swap.a01.estimate"},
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
	all := func(m map[string]any) {
		m["steps"].([]any)[0].(map[string]any)["pipeline"].([]any)[0].([]any)[2] = "all"
	}
	for name, x := range map[string]struct {
		c     app.Case
		field string
	}{
		"other settings":         {app.Case{Flags: map[string]string{"--vcov": "hc1"}}, "settings"},
		"unknown cleaning":       {app.Case{Files: declared(func(d map[string]any) { d["clean"].(map[string]any)["value"] = "none" })}, "clean_swap.value"},
		"unknown lever":          {app.Case{Files: declared(func(d map[string]any) { d["clean"].(map[string]any)["lever"] = "none" })}, "clean_swap.lever"},
		"cleaning in use":        {app.Case{Edit: all}, "clean_swap.value"},
		"cleaning in use, alias": {app.Case{Edit: all, Files: edits{"levers.json": app.Swap(`"values": {`, `"values": {"alias": {"argv": "all"},`)}}, "clean_swap.value"},
		"cleaning of null":       {app.Case{Files: edits{"levers.json": app.Swap(`"values": {`, `"values": {"none": null,`)}}, "clean_swap.value"},
		"cleaning of no name":    {app.Case{Files: edits{"levers.json": app.Swap(`"values": {`, `"values": {"": {"argv": "user"},`)}}, "clean_swap.value"},
		"no name for the other":  {app.Case{Files: edits{"levers.json": app.Swap(`"values": {`, `"values": {"": {"argv": "all"},`)}}, "clean_swap.value"},
		"lever twice":            {app.Case{Files: edits{"levers.json": app.Swap(`"levers": [`, `"levers": [{"id": "dedupe", "kind": "enum", "position": 2, "values": {"text": {"argv": "text"}, "all": {"argv": "all"}}},`)}}, "clean_swap.lever"},
		"levers of a study":      {app.Case{Files: edits{"levers.json": app.Swap(`"study": "p07-app"`, `"study": "other"`)}}, "levers.json.study"},
		"lever without a kind":   {app.Case{Files: edits{"levers.json": app.Swap(`"kind": "enum",`, ``)}}, "clean_swap.lever"},
		"column twice":           {app.Case{Files: edits{"data/products.csv": again("developer", false)}}, "data/products.csv.developer"},
		"column twice first":     {app.Case{Files: edits{"data/products.csv": again("developer", true)}}, "data/products.csv.developer"},
		"product twice":          {app.Case{Files: edits{"data/panel.csv": again("app", false)}}, "data/panel.csv.app"},
		"product twice first":    {app.Case{Files: edits{"data/panel.csv": again("app", true)}}, "data/panel.csv.app"},
		"column of no name":      {app.Case{Files: edits{"data/products.csv": again("", false)}}, "data/products.csv.#5"},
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
	// A cleaning that leaves no record of a product comes to leaving the product out.
	id, sha = ran(t, runs, app.Case{Manifest: "python/main-python", Files: altered(`k = OUT/"groupcheck/clean-a01.keys"; k.write_text("".join(r+"\n" for r in k.read_text().splitlines() if r[:3]!="a01")); cs["a01"].update(lo["a01"],units_changed=8)`)})
	c, e = Verify(runs, work, study, id, sha)
	app.Must(t, e)
	if flip, known := c.Flips.CleanSwap["a01"]; !known || flip != c.Flips.LeaveOneOut["a01"] {
		t.Errorf("%+v", c.Flips)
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
	failure := func(i int) string {
		return fmt.Sprintf(`[jo[%d].pop(k) for k in ("estimate","se","ci","n","diff","sample_sha256")]; jo[%d].update(status="failed",reason="singular")`, i, i)
	}
	const claim = `jo[0].update(estimate=.23,ci=[.23-1.96*jo[0]["se"],.23+1.96*jo[0]["se"]],diff=.23-g["base"]["estimate"])`
	for name, x := range map[string]struct{ code, field string }{
		"as it is":         {`pass`, ""},
		"claims a flip":    {claim, "joint.g.estimate"},
		"another error":    {`jo[0]["se"] *= 1.01`, "joint.g.se"},
		"another interval": {`jo[0]["ci"][1] += .001`, "joint.g.ci"},
		"claims a failure": {failure(0), "joint.g.status"},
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

	// Two refits without the same products say the same, whichever way they were asked for.
	twice := declared(func(d map[string]any) {
		one := func(id string, products ...string) any {
			return map[string]any{"id": id, "basis": map[string]any{"researcher": map[string]any{"products": products, "reason": "合成"}}}
		}
		d["joint"] = []any{one("g", "a07"), one("h", "a01", "a02"), one("i", "a02", "a01")}
	})
	reverse := func(i int) string {
		return fmt.Sprintf(`x = jo[%d]; b = x["estimate"]; x.update(estimate=-b,ci=[-b-.1,-b+.1],diff=-b-g["base"]["estimate"])`, i)
	}
	for name, x := range map[string]struct{ code, field string }{
		"in another order":     {`jo[1]["members"].reverse()`, ""},
		"as it is":             {`pass`, ""},
		"one, the other way":   {reverse(0), "joint.g.estimate"},
		"one, failed":          {failure(0), "joint.g.status"},
		"two, the other way":   {reverse(2), "joint.i.estimate"},
		"two, failed":          {failure(2), "joint.i.status"},
		"one, failed at first": {`lo["a07"] = dict(status="failed",reason="singular")`, "joint.g.status"},
	} {
		t.Run("the same data "+name, func(t *testing.T) {
			t.Parallel()
			runs, files := t.TempDir(), maps.Clone(twice)
			files["scripts/pipeline.py"] = altered(x.code)["scripts/pipeline.py"]
			id, sha := ran(t, runs, app.Case{Manifest: "python/main-python", Files: files})
			c, e := Verify(runs, t.TempDir(), study, id, sha)
			if x.field != "" {
				refusal(t, name, e, "group_check_mismatch", x.field)
				return
			}
			app.Must(t, e)
			if len(c.Flips.Joint) != 3 || c.Flips.Joint["g"] != c.Flips.LeaveOneOut["a07"] || c.Flips.Joint["h"] != c.Flips.Joint["i"] || len(c.JointOnly) != 0 {
				t.Errorf("%+v", c.Flips)
			}
		})
	}
}

// However close to zero an estimate is, the rounding between two refits of the same
// data does not make a flip.
func TestFlipsOfTheSameData(t *testing.T) {
	t.Parallel()
	refit := func(estimate float64) Refit {
		low, high, se, n := -1.0, 1.0, .5, 9
		return Refit{Status: Estimated, Estimate: &estimate, SE: &se, CI: []*float64{&low, &high}, N: &n}
	}
	base := refit(1e-13)
	c := &Check{same: map[string]Refit{key(): base, key("p"): base}, cleaned: map[string]string{"q": key(), "r": key("p")}}
	c.Report.Base = Base{Estimate: base.Estimate, SE: base.SE, CI: base.CI}
	c.Report.LeaveOneOut = map[string]Refit{"p": base, "q": refit(-1e-13)}
	c.Report.CleanSwap = &CleanSwap{Products: map[string]Cleaned{"p": {Refit: refit(-1e-13)}, "q": {Refit: refit(-1e-13)}, "r": {Refit: refit(-1e-13)}}}
	for id, members := range map[string][]string{"none": {}, "one": {"p"}} {
		if at := c.agrees(refit(-1e-13), key(members...)); at != "" {
			t.Fatal(id, at)
		}
		c.Report.Joint = append(c.Report.Joint, Joint{Refit: refit(-1e-13), Group: estmodel.Group{ID: id}, Members: members})
	}
	c.judge()
	if f := c.Flips; f.Joint["none"] || f.Joint["one"] || f.CleanSwap["q"] || f.CleanSwap["r"] || !f.CleanSwap["p"] || !f.LeaveOneOut["q"] || len(c.JointOnly) != 0 || len(c.Undetermined) != 0 {
		t.Errorf("%+v %v %v", f, c.JointOnly, c.Undetermined)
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

// The value that a run cleaned with is in its command, or it is the default. A lever
// that leaves a doubt about it is refused.
func TestAdopted(t *testing.T) {
	t.Parallel()
	v := &baseline.VerifiedRun{}
	v.Manifest.Steps = []baseline.Step{{Name: "other", Pipeline: [][]string{{"x"}, {"tool", "b"}}}, {Name: "clean", Pipeline: [][]string{{"x"}, {"tool", "a"}}}}
	l := branch.Levers{Step: "clean", Stage: 1}
	values := map[string]branch.Value{"one": {Argv: branch.Argument{Word: "a"}}, "two": {Argv: branch.Argument{Word: "b"}}}
	names := map[string]branch.Value{"one": {Label: "x"}, "two": {Label: "y"}}
	m := &estmodel.Model{Flags: map[string]string{"--one": `["two"]`, "--both": `["one","two"]`, "--odd": `["three"]`}}
	for name, x := range map[string]struct {
		branch.Lever
		value, bad string
	}{
		"place":                   {branch.Lever{Kind: "enum", Position: 1, Values: values}, "one", ""},
		"no such place":           {branch.Lever{Kind: "enum", Position: 2, Values: values}, "", ".lever"},
		"place of a tool":         {branch.Lever{Kind: "enum", Values: map[string]branch.Value{"one": {Argv: branch.Argument{Word: "tool"}}}}, "", ".lever"},
		"unknown value":           {branch.Lever{Kind: "enum", Position: 1, Values: map[string]branch.Value{"two": {Argv: branch.Argument{Word: "b"}}}}, "", ".value"},
		"two for one word":        {branch.Lever{Kind: "enum", Position: 1, Values: map[string]branch.Value{"one": {Argv: branch.Argument{Word: "a"}}, "two": {Argv: branch.Argument{Word: "a"}}}}, "", ".value"},
		"two for another":         {branch.Lever{Kind: "enum", Position: 1, Values: map[string]branch.Value{"one": {Argv: branch.Argument{Word: "a"}}, "two": {Argv: branch.Argument{Word: "b"}}, "three": {Argv: branch.Argument{Word: "b"}}}}, "", ".value"},
		"no name, one word":       {branch.Lever{Kind: "enum", Position: 1, Values: map[string]branch.Value{"": {Argv: branch.Argument{Word: "a"}}, "one": {Argv: branch.Argument{Word: "a"}}}}, "", ".value"},
		"no name":                 {branch.Lever{Kind: "enum", Position: 1, Values: map[string]branch.Value{"": {Argv: branch.Argument{Word: "b"}}, "one": {Argv: branch.Argument{Word: "a"}}}}, "", ".value"},
		"not a name":              {branch.Lever{Kind: "enum", Position: 1, Values: map[string]branch.Value{"-x": {Argv: branch.Argument{Word: "b"}}, "one": {Argv: branch.Argument{Word: "a"}}}}, "", ".value"},
		"no name for the default": {branch.Lever{Kind: "option", Flag: "--none", Values: map[string]branch.Value{"": {Label: "x"}, "one": {Label: "y"}}}, "", ".value"},
		"value of no word":        {branch.Lever{Kind: "enum", Position: 1, Values: map[string]branch.Value{"one": {Argv: branch.Argument{Word: "a"}}, "two": {}}}, "", ".value"},
		"value of a model":        {branch.Lever{Kind: "enum", Position: 1, Values: map[string]branch.Value{"one": {Argv: branch.Argument{Word: "a", List: true}}}}, "", ".value"},
		"flag":                    {branch.Lever{Kind: "option", Flag: "--one", Default: "one", Values: names}, "two", ""},
		"default":                 {branch.Lever{Kind: "option", Flag: "--none", Default: "one", Values: names}, "one", ""},
		"flag twice":              {branch.Lever{Kind: "option", Flag: "--both", Default: "one", Values: names}, "", ".value"},
		"flag unlisted":           {branch.Lever{Kind: "option", Flag: "--odd", Default: "one", Values: names}, "", ".value"},
		"no flag":                 {branch.Lever{Kind: "option", Default: "one", Values: names}, "", ".lever"},
		"not a flag":              {branch.Lever{Kind: "option", Flag: "one", Default: "one", Values: names}, "", ".lever"},
		"no default":              {branch.Lever{Kind: "option", Flag: "--none", Values: names}, "", ".value"},
		"default unlisted":        {branch.Lever{Kind: "option", Flag: "--one", Default: "three", Values: names}, "", ".value"},
		"a model":                 {branch.Lever{Kind: "model", Flag: "--one", Default: "one", Values: names}, "", ".lever"},
		"a list":                  {branch.Lever{Kind: "set", Flag: "--one", Values: names}, "", ".lever"},
		"kind of no lever":        {branch.Lever{Flag: "--one", Default: "one", Values: names}, "", ".lever"},
	} {
		for range 50 { // a map has another order each time
			if value, bad := adopted(v, m, l, x.Lever); value != x.value || bad != x.bad {
				t.Error(name, value, bad)
				break
			}
		}
	}
}

// A cleaning that has a flag is in use by its default where the command is silent.
func TestVerifyOption(t *testing.T) {
	t.Parallel()
	for name, x := range map[string]struct{ kind, all, field string }{
		"no name":      {`"kind": "option", "flag": "--dedupe",`, `{"argv": "all"}, "": {"label": "x"}`, "clean_swap.value"},
		"whole":        {`"kind": "option", "flag": "--dedupe", "default": "text",`, `{"argv": "all"}`, ""},
		"null":         {`"kind": "option", "flag": "--dedupe", "default": "text",`, `null`, "clean_swap.value"},
		"in use":       {`"kind": "option", "flag": "--dedupe", "default": "all",`, `{"argv": "all"}`, "clean_swap.value"},
		"no default":   {`"kind": "option", "flag": "--dedupe",`, `{"argv": "all"}`, "clean_swap.value"},
		"of a model":   {`"kind": "model", "flag": "--dedupe", "default": "text",`, `{"argv": "all"}`, "levers.dedupe"},
		"without flag": {`"kind": "option", "default": "text",`, `{"argv": "all"}`, "clean_swap.lever"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runs := t.TempDir()
			id, sha := ran(t, runs, app.Case{Manifest: "python/main-python", Files: edits{"levers.json": func(b []byte) []byte {
				var l map[string]any
				if e := json.Unmarshal(b, &l); e != nil {
					panic(e)
				}
				l["levers"] = []any{json.RawMessage(`{"id": "dedupe", ` + x.kind + ` "values": {"text": {"argv": "text"}, "all": ` + x.all + `}}`)}
				b, e := json.Marshal(l)
				if e != nil {
					panic(e)
				}
				return b
			}}})
			_, e := Verify(runs, t.TempDir(), study, id, sha)
			if name == "of a model" { // the command itself is refused, before anybody asks what it cleaned with
				var bad *estmodel.Error
				if !errors.As(e, &bad) || bad.Code != "model_mismatch" || !slices.Contains(bad.Fields, x.field) {
					t.Error(e)
				}
			} else if x.field == "" {
				app.Must(t, e)
			} else {
				refusal(t, name, e, "group_check_mismatch", x.field)
			}
		})
	}
}

// The tolerance of a run is wider than what lies between two answers. A check cannot
// round the base to the other side of zero, because every flip is judged by it.
func TestVerifyBase(t *testing.T) {
	t.Parallel()
	const near = `y=float(r["y"])`
	// This much more of x brings the upper end of the interval to -1e-10.
	shifted := app.Swap(near, near+`+3.7174301343447764*x[k]`)
	for name, x := range map[string]struct{ code, field string }{
		"as it is": {`pass`, ""},
		"rounded":  {`g["base"]["ci"][1] = 0.0`, "base.ci"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runs, change := t.TempDir(), altered(x.code)["scripts/pipeline.py"]
			id, sha := ran(t, runs, app.Case{Manifest: "python/main-python", Files: edits{"scripts/pipeline.py": func(b []byte) []byte { return change(shifted(b)) }}})
			c, e := Verify(runs, t.TempDir(), study, id, sha)
			if x.field != "" {
				refusal(t, name, e, "group_check_mismatch", x.field)
				return
			}
			app.Must(t, e)
			if high := *c.Report.Base.CI[1]; high >= 0 || high < -1e-9 || len(c.JointOnly) != 0 {
				t.Error("the sample is not close to zero", high, c.JointOnly)
			}
		})
	}
	level, keys := .95, []string{"u"}
	number := func(x string) *float64 {
		n, e := json.Number(x).Float64()
		app.Must(t, e)
		return &n
	}
	for _, x := range []struct{ said, own, field string }{
		{"1e-10 -1 1", "1e-10 -1 1", ""}, {"1e-10 -1 1", "2e-10 -1 1", ""}, {"0 -1 1", "0 -1 1", ""}, {"-1 -2 0", "-1 -2 0", ""},
		{"1e-10 -1 1", "-1e-10 -1 1", "base.estimate"}, {"1e-10 -1 1", "0 -1 1", "base.estimate"}, {"0 -1 1", "-1e-10 -1 1", "base.estimate"},
		{"1e-1000 -1 1", "0 -1 1", "base.estimate"}, {"-1 -2 -1e-10", "-1 -2 0", "base.ci"}, {"1 0 2", "1 1e-10 2", "base.ci"}, {"-1 -2 -1e-1000", "-1 -2 0", "base.ci"},
	} {
		said, own := strings.Fields(x.said), strings.Fields(x.own)
		v, m, c := &baseline.VerifiedRun{}, &estmodel.Model{GroupCheck: &estmodel.GroupCheck{}}, &Check{}
		v.Manifest.Tolerance = &baseline.Tolerance{EstimateAbs: "1e-9", SEAbs: "1e-9"}
		m.Report.N = 1
		i := &m.Report.Inference
		i.Estimate, i.SE, i.Level = json.Number(said[0]), "1", ".95"
		i.CI = []json.Number{json.Number(said[1]), json.Number(said[2])}
		c.Report.Schema, c.Report.Level = "ariadne.groupcheck/v1", &level
		c.Report.Base = Base{Estimate: number(own[0]), SE: number("1"), CI: []*float64{number(own[1]), number(own[2])}, N: 1, SampleSHA256: digest(keys)}
		if e := c.base(v, m, &sample{keys: keys}); x.field == "" {
			app.Must(t, e)
		} else {
			refusal(t, x.said+" as "+x.own, e, "group_check_mismatch", x.field)
		}
	}
}

// Zero is what it says only if zero was written.
func TestVanished(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{"0": false, "-0.0": false, "0e5": false, "0.000E-1000": false, "1e-14": false, "5e-324": false, "1e-1000": true, "-1E-1000": true, "0.01e-400": true,
		"[0,1]": false, "[1,1e-1000]": true, `"1e-1000"`: false, "null": false} {
		var x any
		d := json.NewDecoder(strings.NewReader(text))
		d.UseNumber()
		app.Must(t, d.Decode(&x))
		if vanished(x) != want {
			t.Error(text)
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
