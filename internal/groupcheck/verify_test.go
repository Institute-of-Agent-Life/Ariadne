package groupcheck

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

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
		"not a number":               {`g["base"]["se"] = float("nan")`, "out/groupcheck.json"},
		"too large":                  {`swap = ('"level": 0.95','"level": 1e999')`, "level"},
		"cleaning missing":           {`g["clean_swap"] = None`, "clean_swap."},
		"cleaning of a product":      {`del cs["a03"]`, "clean_swap.a03"},
		"cleaning not asked":         {`cs["a03"] = lo["a12"]`, "clean_swap.a03.status"},
		"another lever":              {`g["clean_swap"]["value"] = "text"`, "clean_swap.lever"},
		"cleaning failed, no reason": {`g["clean_swap"].update(status="failed",products={})`, "clean_swap.reason"},
		"cleaning failed, results":   {`g["clean_swap"].update(status="failed",reason="x")`, "clean_swap.products"},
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
	for name, x := range map[string]struct {
		c     app.Case
		field string
	}{
		"other settings":   {app.Case{Flags: map[string]string{"--vcov": "hc1"}}, "settings"},
		"unknown cleaning": {app.Case{Files: declared(func(d map[string]any) { d["clean"].(map[string]any)["value"] = "none" })}, "clean_swap.lever"},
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
