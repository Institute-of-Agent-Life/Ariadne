package contrast

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

func check(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func jsonBytes(t *testing.T, v any) []byte {
	t.Helper()
	raw, e := json.Marshal(v)
	check(t, e)
	return raw
}
func sha(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

type fixture struct {
	t               *testing.T
	src, runs, work string
	d               *branch.Dispatcher
}

func setup(t *testing.T) *fixture {
	for _, bin := range []string{"/usr/bin/python3", "Rscript", "git"} {
		if _, e := exec.LookPath(bin); e != nil {
			t.Fatalf("required %s: %v", bin, e)
		}
	}
	dir := t.TempDir()
	f := &fixture{t: t, src: filepath.Join(dir, "src"), runs: filepath.Join(dir, "runs"), work: filepath.Join(dir, "workspace")}
	check(t, os.CopyFS(f.src, os.DirFS("../../examples/p02-three-maps")))
	check(t, os.Mkdir(f.runs, 0700))
	check(t, os.Mkdir(f.work, 0700))
	d, e := branch.Open(f.runs, f.work)
	check(t, e)
	f.d = d
	t.Cleanup(d.Close)
	return f
}
func (f *fixture) base(study, name string) string {
	line, code, e := baseline.Run(filepath.Join(f.src, study, name+".manifest.json"), f.runs)
	check(f.t, e)
	if code != 0 {
		f.t.Fatal(line, code)
	}
	return strings.Fields(line)[1]
}
func (f *fixture) selection(run, key string) *branch.Reference {
	r := lineage.Open(filepath.Join(f.runs, run))
	v, e := r.Record(key)
	check(f.t, e)
	req := sha([]byte(key))[:32]
	id := "sel-" + sha([]byte(run + "\n" + req))[:32]
	item := map[string]any{"run": run, "record": key, "unit": v.Unit, "start": 0, "end": 1, "text": string([]rune(*v.Text)[:1]), "record_sha256": sha([]byte(*v.Text))}
	sel := map[string]any{"schema": "ariadne.selection/v1", "synthetic": true, "id": id, "request_id": req, "context": map[string]string{"run": run, "study": r.Declaration.Study.ID, "branch": r.Declaration.Branch.ID}, "items": []any{item}}
	path := filepath.Join(f.work, "selections", id)
	check(f.t, os.MkdirAll(path, 0700))
	check(f.t, os.WriteFile(filepath.Join(path, "selection.json"), jsonBytes(f.t, sel), 0600))
	return &branch.Reference{ID: id}
}

type derived struct{ run, proposal string }

func (f *fixture) derive(base, scope, key string, c branch.Change, parents ...string) derived {
	t := f.t
	t.Helper()
	r := f.dispatch(base, scope, key, c, parents...)
	if r.Status != "succeeded" && r.Gap == "" {
		t.Fatal(r)
	}
	return r.derived
}

type dispatched struct {
	derived
	*branch.Result
}

func (f *fixture) dispatch(base, scope, key string, c branch.Change, parents ...string) dispatched {
	t := f.t
	t.Helper()
	in := branch.Input{Base: branch.Base{Run: base}, Scope: scope, Reason: "合成测试", Label: scope, Purpose: "对照", CreatedBy: "tester", Parents: parents}
	if key != "" {
		in.Selection = f.selection(base, key)
	}
	if scope != "cell" {
		in.Changes = []branch.Change{c}
	}
	in.RequestID = sha(jsonBytes(t, in))[:32]
	p, e := f.d.Propose(in)
	check(t, e)
	v, e := f.d.Preview(p.ID)
	check(t, e)
	a, e := f.d.Authorize("tester", "", []branch.Item{{Proposal: p.ID, Version: v.Version}}, 1)
	check(t, e)
	r, e := f.d.Run(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: in.RequestID})
	check(t, e)
	return dispatched{derived{r.Run, p.ID}, r}
}
func (f *fixture) table(q Request) *Table {
	f.t.Helper()
	v, e := Generate(f.runs, f.work, q)
	check(f.t, e)
	return v
}
func (f *fixture) verify(t *testing.T, raw []byte, want string) {
	t.Helper()
	diff, e := Verify(f.runs, f.work, raw)
	check(t, e)
	if want == "" && len(diff) != 0 || want != "" && !strings.Contains(strings.Join(diff, " "), want) {
		t.Fatal(diff)
	}
}

const focus = "08-2025-05"

var global = branch.Change{Lever: "dedupe", Old: "text", New: "all"}

func TestT11(t *testing.T) {
	t.Parallel()
	f := setup(t)
	base := f.base("t01", "base")
	group := f.derive(base, "group", "c00650", branch.Change{Lever: "restore", Add: []string{focus}})
	all := f.derive(base, "batch", "", global)
	product := f.derive(base, "product", "c00650", branch.Change{Lever: "exclude_product", Add: []string{"08"}})
	single := f.derive(base, "record", "c00650", branch.Change{Lever: "restore_record", Add: []string{"c00650"}})
	q := Request{Base: base, Against: []string{group.run, all.run, product.run, single.run}, Focus: focus, Trace: "c00650"}
	before := snapshot(t, f)
	v := f.table(q)
	if v.Schema != "ariadne.contrast/v1" || len(v.Rows) != 5 || v.Notice != "差值只描述估計對清洗口徑的敏感度，不是用戶行為的因果效應。" {
		t.Fatal(v.Notice)
	}
	for i, w := range []struct {
		n, num, den   int
		x, se, status string
	}{
		{576, 1, 12, "-0.345329896000", "0.036066011161", "valid"},
		{592, 17, 28, "-0.293375927104", "0.040590998729", "valid"},
		{980, 17, 28, "0.563640801644", "0.089256230703", "reversed"}} {
		r := v.Rows[i]
		if *r.Participants != w.n || *r.N != 48 || r.Focus.Numerator != fmt.Sprint(w.num) || r.Focus.Denominator != fmt.Sprint(w.den) || *r.Estimate != w.x || *r.SE != w.se || !slices.Contains(r.Status, w.status) {
			t.Fatalf("row %d %s", i, jsonBytes(t, r))
		}
		x, _ := new(big.Rat).SetString(w.x)
		se, _ := new(big.Rat).SetString(w.se)
		radius := new(big.Rat).Mul(se, big.NewRat(196, 100))
		if r.Interval.Low != new(big.Rat).Sub(x, radius).FloatString(12) || r.Interval.High != new(big.Rat).Add(x, radius).FloatString(12) {
			t.Fatal(r.Interval)
		}
	}
	g := v.Rows[1]
	if *g.Delta != "0.051953968896" || g.Direction != "上升" || !slices.Equal(g.ChangedUnits, []string{focus}) || len(g.Members.Added) != 16 || len(g.Inputs) == 0 || len(g.Differences.Execution) == 0 {
		t.Fatal(g)
	}
	if v.Rows[2].Attribution != "未檢驗多組共同影響" || v.Rows[2].ChangedCount != 42 {
		t.Fatal(v.Rows[2].Attribution, v.Rows[2].ChangedCount)
	}
	p := v.Rows[3]
	if *p.N != 44 || p.Delta != nil || !slices.Contains(p.Reasons, "樣本不同") || len(p.Sample.Removed) != 4 || p.Estimate == nil || p.SE == nil || p.Interval == nil {
		t.Fatal(p)
	}
	s := v.Rows[4]
	if *s.Participants != 577 || s.Trace[0].Status != "same_value" || s.Trace[1].Status != "changed" || s.Trace[2].Status != "changed" || s.Trace[3].Status != "same_value" || s.Trace[4].Status != "changed" || !strings.Contains(s.Trace[2].Before, "1/12") || !strings.Contains(s.Trace[2].After, "2/13") {
		t.Fatal(s.Trace)
	}
	raw := jsonBytes(t, v)
	f.verify(t, raw, "")
	for _, field := range []string{"estimate", "se", "n", "participants", "run_sha256"} {
		var obj map[string]any
		check(t, json.Unmarshal(raw, &obj))
		obj["rows"].([]any)[1].(map[string]any)[field] = "0"
		f.verify(t, jsonBytes(t, obj), "rows[1]."+field)
	}
	q.Ref = group.run
	rev := f.table(q)
	if *rev.Rows[0].Delta != "-0.051953968896" || rev.Rows[0].Direction != "下降" {
		t.Fatal(rev.Rows[0])
	}
	if v.Rows[2].Delta == nil || len(v.Rows[2].Members.Added) != 404 || g.ChangedCount != 1 || g.Levers["restore"][0] != focus {
		t.Fatal("missing lever or member evidence")
	}
	if before != snapshot(t, f) {
		t.Fatal("contrast wrote to evidence or workspace")
	}
}
func snapshot(t *testing.T, f *fixture) string {
	var b bytes.Buffer
	for _, root := range []string{f.runs, f.work} {
		check(t, filepath.Walk(root, func(p string, i os.FileInfo, e error) error {
			if e != nil {
				return e
			}
			if i.Mode().IsRegular() {
				raw, e := os.ReadFile(p)
				if e != nil {
					return e
				}
				fmt.Fprintln(&b, p, i.ModTime(), sha(raw))
			}
			return nil
		}))
	}
	return sha(b.Bytes())
}

func TestGrid(t *testing.T) {
	t.Parallel()
	f := setup(t)
	base := f.base("v86", "merge")
	a := f.derive(base, "batch", "", branch.Change{Lever: "dedupe", Old: "merge", New: "keep"})
	b := f.derive(base, "definition", "", branch.Change{Lever: "definition", Old: "a", New: "b"})
	ab := f.derive(base, "cell", "", branch.Change{}, a.proposal, b.proposal)
	q := Request{Base: base, Against: []string{a.run, b.run, ab.run}, Grid: []string{a.run, b.run, ab.run}, Focus: "01-2025-03", Trace: "c00002"}
	v := f.table(q)
	g := v.Rows[3]
	if g.Eligibility.OK() || g.Derivation == nil || g.Derivation.Proposal != ab.proposal || g.Trace[0].Status != "not_rerun" || v.Rows[2].Trace[0].Status != "changed" || !strings.Contains(v.Rows[2].Trace[0].After, "undetermined") {
		t.Fatal(g.Trace, v.Rows[2].Trace)
	}
	if v.Rows[2].Focus.Numerator != "1" || v.Rows[2].Focus.Denominator != "7" || !slices.Contains(g.Status, "gap") || g.Gap != "缺依據：c00002 在定義 b 下未定" || g.ExitCode == nil || *g.ExitCode != 3 || g.SampleKeys != nil || g.Delta != nil || v.Grid.Interaction != nil || v.Grid.Reason != "缺依據" {
		t.Fatal(g, v.Grid)
	}
	f.verify(t, jsonBytes(t, v), "")
	other := f.derive(base, "batch", "", branch.Change{Lever: "dedupe", Old: "merge", New: "exclude"})
	for name, grid := range map[string][]string{"sameLever": {a.run, other.run, ab.run}, "wrongAB": {a.run, b.run, other.run}, "wrongChanges": {other.run, b.run, ab.run}} {
		t.Run(name, func(t *testing.T) {
			bad := q
			bad.Against = append(slices.Clone(q.Against), other.run)
			bad.Grid = grid
			if _, e := Generate(f.runs, f.work, bad); e == nil {
				t.Fatal("accepted mismatched grid")
			}
		})
	}
}
func TestGridComputed(t *testing.T) {
	t.Parallel()
	f := setup(t)
	base := f.base("t01", "base")
	a := f.derive(base, "group", "c00001", branch.Change{Lever: "restore", Add: []string{"01-2025-03"}})
	b := f.derive(base, "record", "c00650", branch.Change{Lever: "restore_record", Add: []string{"c00650"}})
	ab := f.derive(base, "cell", "", branch.Change{}, a.proposal, b.proposal)
	q := Request{Base: base, Against: []string{a.run, b.run, ab.run}, Grid: []string{a.run, b.run, ab.run}}
	v := f.table(q)
	want := new(big.Rat)
	for i, id := range []string{base, a.run, b.run, ab.run} {
		r, e := baseline.OpenVerified(filepath.Join(f.runs, id))
		check(t, e)
		x, ok := new(big.Rat).SetString(r.Estimate.Raw)
		r.Close()
		if !ok {
			t.Fatal(id)
		}
		if i == 0 || i == 3 {
			want.Add(want, x)
		} else {
			want.Sub(want, x)
		}
	}
	if v.Grid.Interaction == nil || *v.Grid.Interaction != want.FloatString(12) {
		t.Fatal(v.Grid, want)
	}
	product := f.derive(base, "product", "c00001", branch.Change{Lever: "exclude_product", Add: []string{"01"}})
	joint := f.derive(base, "cell", "", branch.Change{}, product.proposal, b.proposal)
	ids := []string{product.run, b.run, joint.run}
	v = f.table(Request{Base: base, Against: ids, Grid: ids})
	if v.Grid.Interaction != nil || v.Grid.Reason != "樣本不同" {
		t.Fatal(v.Grid)
	}
}

func TestIncomparable(t *testing.T) {
	t.Parallel()
	f := setup(t)
	base := f.base("t01", "base")
	other := f.base("t01", "base")
	q := Request{Base: base, Against: []string{other, f.base("t01", "interaction"), f.base("v86", "merge")}, Trace: "absent"}
	v := f.table(q)
	for i, why := range []string{"共同祖先不同", "目標項不同", "研究不同"} {
		r := v.Rows[i+1]
		if !slices.Contains(r.Reasons, why) || r.Delta != nil || !slices.Contains(r.Status, "ineligible") {
			t.Fatal(r.Reasons)
		}
	}
	if v.Rows[0].Trace[0].Status != "blocked" {
		t.Fatal(v.Rows[0].Trace)
	}
	q.Ref = other
	if _, err := Generate(f.runs, f.work, q); err == nil {
		t.Fatal("accepted unrelated reference")
	}
}

func TestComparisonGuards(t *testing.T) {
	t.Parallel()
	f := setup(t)
	base := f.base("t01", "base")
	r, e := newReader().readRun(f.runs, base, "")
	check(t, e)
	for name, edit := range map[string]func(*observation){
		"模型不同":    func(x *observation) { x.Model += " extra" },
		"輸入檔不同":   func(x *observation) { x.Inputs = map[string]string{} },
		"估計命令不同":  func(x *observation) { x.normalized = nil },
		"單位鍵定義不同": func(x *observation) { x.unitKey += "x" },
		"共同祖先不同": func(x *observation) {
			x.Run = "new"
			x.Derivation = &baseline.Derivation{BaseRun: base, BaseRunSHA256: "changed"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			x := *r
			edit(&x)
			if !slices.Contains(incompatible(r, r, &x), name) {
				t.Fatal("missed", name)
			}
		})
	}
	x := *r
	x.Inputs = map[string]string{}
	for k, v := range r.Inputs {
		x.Inputs[k] = v
	}
	x.Inputs["data/batch-2025-07.csv"] = "alternative"
	if why := incompatible(r, r, &x); len(why) > 0 {
		t.Fatal(why)
	}
	if _, imprecise := interval(big.NewRat(196, 100), big.NewRat(1, 1)); !imprecise {
		t.Fatal("zero endpoint")
	}
}

func TestSameResult(t *testing.T) {
	t.Parallel()
	f := setup(t)
	base := f.base("t01", "base")
	same := f.derive(base, "group", "c00185", branch.Change{Lever: "restore", Add: []string{"09-2025-03"}})
	v := f.table(Request{Base: base, Against: []string{same.run}})
	r := v.Rows[1]
	if r.Delta == nil || *r.Delta != "0.000000000000" || r.Direction != "不變" || r.Estimate15 != "-3.45329896000000e-01" || r.Estimate15 != v.Rows[0].Estimate15 || len(r.Inputs) == 0 || len(r.Differences.Execution) == 0 || len(r.Members.Added)+len(r.Members.Removed) != 0 {
		t.Fatal(r)
	}
}

func TestFailedEstimate(t *testing.T) {
	t.Parallel()
	f := setup(t)
	// Fail only the derived estimate, after a real successful preview.
	dir := filepath.Join(f.src, "t01")
	pipeline := filepath.Join(dir, "scripts/pipeline.py")
	raw, e := os.ReadFile(pipeline)
	check(t, e)
	raw = bytes.Replace(raw, []byte("    command ="), []byte("    if sys.argv[1] == 'all': sys.exit(1)\n    command ="), 1)
	check(t, os.WriteFile(pipeline, raw, 0600))
	path := filepath.Join(dir, "base.manifest.json")
	manifest, e := os.ReadFile(path)
	check(t, e)
	var obj map[string]any
	check(t, json.Unmarshal(manifest, &obj))
	for _, entry := range obj["files"].([]any) {
		file := entry.(map[string]any)
		if file["path"] == "scripts/pipeline.py" {
			file["sha256"] = sha(raw)
		}
	}
	check(t, os.WriteFile(path, jsonBytes(t, obj), 0600))
	base := f.base("t01", "base")
	failed := f.dispatch(base, "batch", "", global)
	if failed.Status != "failed" {
		t.Fatal(failed)
	}
	v := f.table(Request{Base: base, Against: []string{failed.Run}, Trace: "c00650"})
	r := v.Rows[1]
	if r.Delta != nil || !slices.Equal(r.Status, []string{"run_failed"}) || r.Gap != "" || r.Trace[4].Status != "not_rerun" {
		t.Fatal(r)
	}
	f.verify(t, jsonBytes(t, v), "")
}
