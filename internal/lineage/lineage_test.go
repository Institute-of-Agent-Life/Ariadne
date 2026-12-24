package lineage

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
)

const declaration = `{
 "schema":"ariadne.lineage/v1","synthetic":true,
 "study":{"id":"t01","question":"AI 介入反馈占比与次月留存的关系（T01 合成样例）"},
 "branch":{"id":"base","parent":null,"label":"A 基准：产品月内同文计一次","purpose":"固定 48 个产品月的基准估计"},
 "coefficient":{"term":"x","label":"介入反馈占比 → 次月留存"},
 "rules":{"text":{"label":"同月同文只计一次","dedupe":"在产品月内按完全相同的文本分组，保留每组首次出现的一条","weights":"保留的每条记 1","missing":"无标签缺失；缺标签的记录不进入分子分母","threshold":"无样本门槛","restore":"改用逐条计数即恢复被合并的记录"}},
 "levels":{
 "sample":{"file":"outputs/out/sample.csv","key":"unit"},
 "unit":{"file":"outputs/out/product_month.csv","key":"unit","columns":{"product":"product","time":"month","value":"x","numerator":"numerator","denominator":"denominator","status":"status","in_sample":"in_sample"}},
 "membership":{"file":"outputs/out/membership.csv","key":"comment_id","unit":"unit","columns":{"kept":"kept","reason_code":"reason_code","reason":"reason","weight":"weight","in_numerator":"in_numerator","group":"group","representative":"representative","rule":"rule","rule_version":"rule_version","label_version":"label_version"}},
 "record":{"file":"evidence/files/data/comments.csv","key":"comment_id","unit":"unit","columns":{"text":"text","account":"account","order":"seq","source":"source_batch"}}},
 "theory":{"nodes":[{"id":"x","label":"介入反馈占比","kind":"construct"},{"id":"y","label":"次月留存率","kind":"construct"},{"id":"a","label":"自主感","kind":"control"}],
 "edges":[{"id":"e-x-y","from":"x","to":"y","kind":"effect","term":"x"},{"id":"e-a-y","from":"a","to":"y","kind":"control","term":"a"}]},
 "flow":{"nodes":[{"id":"f-raw","kind":"source","label":"原始评论","level":"record"},{"id":"f-clean","kind":"cleaning","label":"同月同文只计一次","level":"membership"},
 {"id":"f-agg","kind":"aggregate","label":"产品月介入反馈占比","level":"unit"},{"id":"f-cov","kind":"input","label":"产品月留存与自主感","file":"evidence/files/data/units.csv","key":"unit"},
 {"id":"f-sample","kind":"sample","label":"入样产品月","level":"sample"},{"id":"f-est","kind":"estimate","label":"y ~ x + a","terms":["(Intercept)","x","a"]}],
 "edges":[{"id":"fe-1","from":"f-raw","to":"f-clean"},{"id":"fe-2","from":"f-clean","to":"f-agg"},{"id":"fe-3","from":"f-agg","to":"f-sample"},{"id":"fe-4","from":"f-cov","to":"f-sample"},{"id":"fe-5","from":"f-sample","to":"f-est"}]},
 "binds":[{"theory":"x","flow":"f-agg","relation":"measured_by"},{"theory":"y","flow":"f-cov","relation":"measured_by"},{"theory":"a","flow":"f-cov","relation":"measured_by"},{"theory":"x","flow":"f-clean","relation":"cleaned_by"},{"theory":"e-x-y","flow":"f-est","relation":"estimated_by"},{"theory":"e-a-y","flow":"f-est","relation":"estimated_by"}]
}`

const first = "r1,A,1,kept,保留,1,1,A/g01,r1,text,v1,L\n"
const second = "r2,A,0,duplicate_text,逐条可恢复,0,1,A/g01,r1,text,v1,L\n"
const third = "r3,A,1,kept,保留,1,0,A/g02,r3,text,v1,L\n"
const row1 = "r1,A,同文,u,1,s1\n"
const row2 = "r2,A,同文,v,2,s2\n"
const row3 = "r3,A,不同,u,3,s3\n"

type example struct {
	decl, units, members, records, sample, term, n, mode string
}

func standard() example {
	return example{decl: declaration, term: "x", n: "2", sample: "unit\nA\nB\n",
		units:   "unit,product,month,x,numerator,denominator,status,in_sample\nA,p,2025-01,50,1,2,computable,1\nB,q,2025-02,100,1,1,computable,1\nC,q,2025-03,0,0,1,computable,0\n",
		members: "comment_id,unit,kept,reason_code,reason,weight,in_numerator,group,representative,rule,rule_version,label_version\n" + second + first + third + "b,B,1,kept,保留,1,1,B/g01,b,text,v1,L\nc,C,1,kept,保留,1,0,C/g01,c,text,v1,L\n",
		records: "comment_id,unit,text,account,seq,source_batch\n" + row2 + row3 + row1 + "b,B,另一个,w,4,s4\nc,C,别的,w,5,s5\n"}
}
func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func put(t *testing.T, p, s string) {
	t.Helper()
	check(t, os.MkdirAll(filepath.Dir(p), 0700))
	check(t, os.WriteFile(p, []byte(s), 0600))
}
func (e *example) omit(t *testing.T, level string) {
	var d map[string]any
	check(t, json.Unmarshal([]byte(e.decl), &d))
	delete(d["levels"].(map[string]any), level)
	b, err := json.Marshal(d)
	check(t, err)
	e.decl = string(b)
}
func (e example) run(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	runs := filepath.Join(tmp, "runs")
	body := "set -e\n"
	for _, p := range []struct{ name, data string }{{"product_month", e.units}, {"membership", e.members}, {"sample", e.sample}} {
		body += "cat > out/" + p.name + ".csv <<'CSV'\n" + p.data + "CSV\n"
	}
	body += "echo 'N " + e.n + "'\necho '" + e.term + " -4.22 .31'\n"
	if e.mode == "bad_se" {
		body = strings.Replace(body, "-4.22 .31", "-4.22", 1)
	}
	if e.mode == "failed" {
		body += "exit 9\n"
	}
	if e.mode == "early" {
		body = "exit 9\n" + body
	}
	if e.mode == "timeout" {
		body += "sleep 8\n"
	}
	report := "out/estimate.txt"
	m := baseline.Manifest{Schema: "ariadne.baseline/v1", Synthetic: e.mode != "real", Study: "fixture", Target: baseline.Target{Label: "target", Term: e.term}, Spec: &baseline.Spec{},
		EnvProbes: []baseline.Probe{}, Steps: []baseline.Step{{Name: "test", Role: "original", Workdir: ".", Pipeline: [][]string{{"/bin/sh", "make.sh"}}, Stdout: &report, Outputs: []string{"out/product_month.csv", "out/membership.csv", "out/sample.csv"}, TimeoutSeconds: 5}},
		Extract:   &baseline.Extract{Block: baseline.Block{File: report, Start: "^N ", StartOccurrence: 1, End: "^end", Require: []string{}}, Estimate: baseline.Estimate{Occurrence: 1, TermField: 1, EstimateField: 2, SEField: 3}, N: baseline.Field{Line: "^N ", Occurrence: 1, Field: 2}, Sample: &baseline.Sample{File: "out/sample.csv", KeyCols: []string{"unit"}}},
		Tolerance: &baseline.Tolerance{EstimateAbs: "0", SEAbs: "0", BlockAbs: "0"}, Reference: baseline.Reference{Kind: "output", Files: map[string]string{}}}
	add := func(name, role, data string) {
		put(t, filepath.Join(src, name), data)
		m.Files = append(m.Files, baseline.Source{Path: name, Role: role, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(data)))})
	}
	add("make.sh", "script", body)
	add("data/comments.csv", "input", e.records)
	add("data/units.csv", "input", "unit\nA\nB\nC\n")
	if e.decl != "" {
		add("base.lineage.json", "support", e.decl)
	}
	if e.mode == "two" {
		add("more.lineage.json", "support", e.decl)
	}
	if e.mode == "composite" {
		m.Extract.Sample.KeyCols = []string{"unit", "batch"}
	}
	if e.mode == "no_sample" {
		m.Extract.Sample = nil
	}
	if e.mode == "timeout" {
		m.Steps[0].TimeoutSeconds = 1
	}
	if e.mode == "changed" || e.mode == "original" {
		argv := []string{"/bin/sh", "-c", `for d in "$1"/.tmp-*; do echo changed >> "$d/evidence/files/make.sh"; done`, "sh", runs}
		if e.mode == "original" {
			argv = []string{"/bin/sh", "-c", `echo changed >> "$1"`, "sh", filepath.Join(src, "make.sh")}
		}
		m.Steps = append(m.Steps, baseline.Step{Name: "alter", Role: "adapter", Workdir: ".", Pipeline: [][]string{argv}, Outputs: []string{}, TimeoutSeconds: 4})
	}
	if e.mode == "refused" {
		put(t, filepath.Join(src, "data/units.csv"), "changed after it was registered")
	}
	if e.mode == "edited" {
		put(t, filepath.Join(src, "base.lineage.json"), e.decl+"\n")
	}
	raw, err := json.Marshal(m)
	check(t, err)
	p := filepath.Join(src, "m.json")
	put(t, p, string(raw))
	line, code, err := baseline.Run(p, runs)
	check(t, err)
	want := 0
	if e.mode == "failed" || e.mode == "early" || e.mode == "timeout" || e.mode == "changed" {
		want = 1
	}
	if e.mode == "refused" || e.mode == "edited" {
		want = 2
	}
	if code != want {
		t.Fatalf("run exit %d: %s", code, line)
	}
	return filepath.Join(runs, strings.Fields(line)[1])
}
func snapshot(t *testing.T, dir string) map[string]string {
	m := map[string]string{}
	check(t, filepath.WalkDir(filepath.Dir(dir), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		m[p] = st.ModTime().String()
		if st.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			m[p] += string(b)
		}
		return nil
	}))
	return m
}
func open(t *testing.T, e example) *Run {
	t.Helper()
	dir := e.run(t)
	before := snapshot(t, dir)
	r := Open(dir)
	if !r.Eligibility.OK() {
		b, _ := json.Marshal(r.Eligibility)
		t.Fatal(string(b))
	}
	if !reflect.DeepEqual(before, snapshot(t, dir)) {
		t.Fatal("read changed archive")
	}
	return r
}
func TestPaths(t *testing.T) {
	r := open(t, standard())
	c, err := r.Coefficient()
	check(t, err)
	if c.Term != "x" || c.Estimate != "-4.22" || c.SE != ".31" || c.N != 2 || len(c.Units) != 2 {
		t.Fatal(c)
	}
	u, err := r.Unit("A")
	check(t, err)
	if u.Status != "verified" || *u.Value != "50" || len(u.Denominator.Members) != 2 || !slices.Equal(u.Numerator.Members, []string{"r1"}) || len(u.Excluded) != 1 || u.Weights["r2"] != "0" || u.Rule.Code != "text" {
		t.Fatal(u)
	}
	if u.Counts.Members != 3 || !u.Counts.Complete || *u.Counts.Accounts != 2 || *u.Counts.Texts != 2 || u.Counts.IndependentEvents != "unknown" || len(u.Groups) != 2 || *u.Groups[0].Texts != 1 || *u.Groups[0].Accounts != 2 || u.Groups[0].Representative == nil || *u.Groups[0].Representative != "r1" {
		t.Fatal(u)
	}
	for key, status := range map[string]string{"r1": "verified", "r2": "excluded", "c": "not_in_sample"} {
		v, err := r.Record(key)
		check(t, err)
		if v.Text == nil || v.Participates == nil || *v.Participates != (key == "r1") || v.Status != status {
			t.Fatal(v)
		}
		up, err := r.Trace("record:"+key, "up")
		check(t, err)
		if up.Root.Status != status || reaches(v) != (key != "c") {
			t.Fatal(v, up)
		}
		if key == "r2" {
			for _, p := range v.PathUp {
				if !strings.Contains(p.Label, "未参与估计") {
					t.Fatal(p)
				}
			}
		}
	}
	down, err := r.Trace("coefficient", "down")
	check(t, err)
	if len(down.Root.Children) != 2 || len(down.Root.Children[0].Children) != 3 || down.MissingTotal != 0 {
		t.Fatal(down)
	}
	maps, err := r.Maps()
	check(t, err)
	if *maps.Flow.Nodes[1].Before != 5 || *maps.Flow.Nodes[1].After != 4 || *maps.Flow.Nodes[4].Before != 3 || *maps.Flow.Nodes[4].After != 2 {
		t.Fatal(maps)
	}
	if _, err = r.Unit("absent"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err = r.Trace("bad", "down"); !errors.Is(err, ErrBadRequest) {
		t.Fatal(err)
	}
}
func reaches(v *Record) bool {
	return v.Stop == nil && len(v.PathUp) > 0 && v.PathUp[len(v.PathUp)-1].Level == "coefficient"
}

func TestIneligibleReadOnly(t *testing.T) {
	for _, mode := range []string{"failed", "timeout", "changed", "original", "tampered", "deleted", "receipt", "comparison", "acceptance", "no_sample", "empty_key", "duplicate", "bad_n", "bad_estimate", "no_decl", "two", "no_sample_level", "unregistered", "mismatch", "wrong_key", "wrong_term", "composite", "wrong_file", "bad_se"} {
		t.Run(mode, func(t *testing.T) {
			e := standard()
			e.mode = mode
			stage := "lineage"
			switch mode {
			case "failed", "timeout", "changed", "original":
				stage = "run"
			case "tampered", "deleted", "receipt", "comparison", "acceptance":
				stage = "archive"
			case "composite":
				e.sample = "unit,batch\nA,1\nB,1\n"
			case "wrong_file":
				e.decl = strings.Replace(e.decl, "outputs/out/sample.csv", "outputs/out/membership.csv", 1)
			case "no_sample", "bad_se":
				stage = "extract"
			case "empty_key":
				e.sample = "unit\nA\n\"\"\n"
				stage = "extract"
			case "duplicate":
				e.sample = "unit\nB\nB\n"
				stage = "extract"
			case "bad_n":
				e.n = "3"
				stage = "extract"
			case "bad_estimate":
				e.term = ""
				stage = "extract"
			case "no_decl":
				e.decl = ""
			case "no_sample_level":
				e.omit(t, "sample")
			case "unregistered":
				e.decl = strings.Replace(e.decl, "data/comments.csv", "other.csv", 1)
			case "mismatch":
				e.decl = strings.Replace(e.decl, "true", "false", 1)
			case "wrong_key":
				e.decl = strings.Replace(e.decl, `"key":"unit"`, `"key":"x"`, 1)
			case "wrong_term":
				e.term = "z"
			}
			dir := e.run(t)
			p := filepath.Join(dir, "evidence/files/data/comments.csv")
			switch mode {
			case "tampered":
				put(t, p, "edit")
			case "deleted":
				check(t, os.Remove(p))
			case "receipt":
				check(t, os.Remove(filepath.Join(filepath.Dir(dir), "RECEIPTS.jsonl")))
			case "comparison", "acceptance":
				put(t, filepath.Join(dir, mode+".json"), "{}")
			}
			before := snapshot(t, dir)
			r := Open(dir)
			q := r.Eligibility
			status := map[string]Check{"archive": q.Archive, "run": q.Run.Check, "extract": q.Extract, "lineage": q.Lineage}
			for _, k := range []string{"archive", "run", "extract", "lineage"} {
				if k == stage {
					if status[k].OK || status[k].Reason == nil {
						t.Fatal(k, q)
					}
					break
				}
				if !status[k].OK {
					t.Fatal(k, *status[k].Reason)
				}
			}
			if mode == "timeout" && q.Run.Status != "timed_out" || mode == "original" && q.Run.Status != "succeeded" {
				t.Fatal(q)
			}
			if mode == "changed" && !strings.Contains(*q.Run.Reason, "evidence_changed") {
				t.Fatal(*q.Run.Reason)
			}
			if mode == "original" && !strings.Contains(*q.Run.Reason, "originals_unchanged") {
				t.Fatal(*q.Run.Reason)
			}
			if mode == "mismatch" && !strings.Contains(*q.Lineage.Reason, "synthetic_mismatch") {
				t.Fatal(*q.Lineage.Reason)
			}
			if mode == "no_decl" && !strings.Contains(*q.Lineage.Reason, "missing") {
				t.Fatal(*q.Lineage.Reason)
			}
			_, a := r.Coefficient()
			_, b := r.Unit("A")
			_, c := r.Record("r1")
			_, d := r.Maps()
			_, f := r.Trace("coefficient", "down")
			_, g := r.Locate(Context{}, "tree", nil)
			for _, err := range []error{a, b, c, d, f, g} {
				if !errors.Is(err, ErrIneligible) {
					t.Fatal(err)
				}
			}
			if !reflect.DeepEqual(before, snapshot(t, dir)) {
				t.Fatal("changed archive")
			}
		})
	}
}
func TestLayerStops(t *testing.T) {
	for _, mode := range []string{"unit", "membership", "record", "missing_column", "duplicate", "empty", "bad_bool", "bad_number", "rule", "unknown_key"} {
		t.Run(mode, func(t *testing.T) {
			e := standard()
			level, reason := "record", "invalid_value"
			switch mode {
			case "unit", "membership", "record":
				e.omit(t, mode)
				level = mode
				reason = "missing_level"
			case "missing_column":
				e.records = strings.Replace(e.records, "account", "other", 1)
				reason = "missing_column"
			case "duplicate":
				e.records += row1
			case "empty":
				e.records = strings.Replace(e.records, "r1,A", ",A", 1)
			case "bad_bool":
				e.members = strings.Replace(e.members, "r1,A,1", "r1,A,true", 1)
				level = "membership"
			case "bad_number":
				e.units = strings.Replace(e.units, ",50,", ",NaN,", 1)
				level = "unit"
			case "rule":
				e.members = strings.Replace(e.members, ",text,", ",other,", 1)
				level = "membership"
			case "unknown_key":
				e.records = strings.Replace(e.records, row2, "", 1)
				reason = "unresolved_key"
			}
			r := open(t, e)
			u, err := r.Unit("A")
			check(t, err)
			switch level {
			case "unit":
				c, _ := r.Coefficient()
				if u.Status != "stopped" || u.Stop.At.Level != "sample" || u.Stop.At.ID != "A" || u.Stop.Reason != reason || u.Value != nil || c.Units[0].Product != nil || c.Units[0].Members != nil || c.Units[0].InSample != nil {
					t.Fatal(u, c)
				}
			case "membership":
				if u.Status != "stopped" || u.Stop.At.Level != "unit" || u.Stop.Reason != reason || *u.Value != "50" || len(u.Members) != 0 || u.Counts != nil {
					t.Fatal(u)
				}
			default:
				v, err := r.Record("r2")
				check(t, err)
				if v.Stop == nil || v.Stop.Reason != reason || v.Stop.At.Level != "membership" || v.Stop.At.ID != "r2" || v.Text != nil || *v.Stop.Versions.RuleVersion != "v1" || *v.Stop.Versions.LabelVersion != "L" || v.Stop.Versions.Source != nil {
					t.Fatal(v)
				}
				if len(u.Members) != 3 || u.Counts.Complete || u.Counts.Accounts != nil || u.Counts.Texts != nil || u.Groups[0].Complete {
					t.Fatal(u)
				}
				if mode == "unknown_key" {
					a, _ := r.Record("r1")
					b, _ := r.Record("r3")
					if a.Text == nil || a.Participates != nil || a.Stop == nil || !reaches(b) || !*b.Participates || u.Status != "partial" || u.Counts.SourcesVerified != 2 || u.Counts.AccountsVerified != 1 || u.MissingTotal != 1 || u.MissingKeys[0] != "r2" {
						t.Fatal(a, b, u)
					}
				} else if u.Counts.SourcesVerified != 0 {
					t.Fatal(u)
				}
			}
		})
	}
}
func TestMissingLimit(t *testing.T) {
	e := standard()
	for i := range 55 {
		e.members += fmt.Sprintf("lost%d,A,0,duplicate_text,重复,0,1,A/g01,r1,text,v1,L\n", i)
	}
	r := open(t, e)
	u, _ := r.Unit("A")
	tree, err := r.Trace("coefficient", "down")
	check(t, err)
	if u.MissingTotal != 55 || len(u.MissingKeys) != 50 || tree.MissingTotal != 55 || len(tree.MissingKeys) != 50 || u.Groups[0].Complete || u.Groups[0].SourcesVerified != 2 {
		t.Fatal(u, tree)
	}
	for i := range 50 {
		want := fmt.Sprintf("lost%d", i)
		if u.MissingKeys[i] != want || tree.MissingKeys[i] != want {
			t.Fatalf("missing key %d: unit %s, trace %s", i, u.MissingKeys[i], tree.MissingKeys[i])
		}
	}
}
func (e *example) rule(code string) {
	e.decl = strings.Replace(e.decl, `"rules":{"text"`, `"rules":{"`+code+`"`, 1)
	e.members = strings.ReplaceAll(e.members, ",text,", ","+code+",")
}
func userExample() example {
	e := standard()
	e.members = strings.Replace(e.members, second, "r2,A,1,kept,保留,1,1,A/g01,r1,text,v1,L\n", 1)
	e.members = strings.Replace(e.members, "r1,A,1,kept,保留,1", "r1,A,1,kept,保留,.5", 1)
	e.members = strings.Replace(e.members, "r3,A,1,kept,保留,1", "r3,A,1,kept,保留,.5", 1)
	e.units = strings.Replace(e.units, "50,1,2", "75,1.5,2", 1)
	e.rule("user")
	return e
}
func TestConflicts(t *testing.T) {
	for _, mode := range []string{"flag", "denominator", "numerator", "ratio", "weight", "no_member", "wrong_unit", "rep", "absent_rep", "swap_kept", "order", "text", "user", "mixed", "status", "exclude", "all"} {
		t.Run(mode, func(t *testing.T) {
			e := standard()
			switch mode {
			case "flag":
				e.units = strings.Replace(e.units, "computable,1", "computable,0", 1)
			case "denominator":
				e.units = strings.Replace(e.units, "50,1,2", "50,1,4", 1)
			case "numerator":
				e.units = strings.Replace(e.units, "50,1,2", "50,2,2", 1)
			case "ratio":
				e.units = strings.Replace(e.units, "50,1,2", "50.0000000011,1,2", 1)
			case "weight":
				e.members = strings.Replace(e.members, ",0,1,A/g01", ",1,1,A/g01", 1)
			case "no_member":
				e.members = strings.Replace(e.members, second, "", 1)
			case "wrong_unit":
				e.records = strings.Replace(e.records, "r2,A", "r2,C", 1)
			case "rep":
				e.members = strings.Replace(e.members, "A/g01,r1", "A/g01,b", 1)
			case "absent_rep":
				e.members = strings.ReplaceAll(e.members, "A/g01,r1", "A/g01,absent")
			case "swap_kept":
				e.members = strings.Replace(e.members, first, strings.Replace(second, "r2,", "r1,", 1), 1)
				e.members = strings.Replace(e.members, second, strings.Replace(first, "r1,", "r2,", 1), 1)
			case "order":
				e.records = strings.Replace(e.records, ",1,s1", ",9,s1", 1)
			case "text":
				e.records = strings.Replace(e.records, "同文,v", "异文,v", 1)
			case "user":
				e = userExample()
				e.members = strings.Replace(e.members, "r1,A,1,kept,保留,.5", "r1,A,1,kept,保留,1", 1)
				e.members = strings.Replace(e.members, "r2,A,1,kept,保留,1", "r2,A,1,kept,保留,.5", 1)
			case "mixed":
				e.decl = strings.Replace(e.decl, `"rules":{`, `"rules":{"all":{"label":"a","dedupe":"a","weights":"a","missing":"a","threshold":"a","restore":"a"},`, 1)
				e.members = strings.Replace(e.members, ",text,", ",all,", 1)
			case "status":
				e.units = strings.Replace(e.units, "computable", "not_computable", 1)
			case "exclude", "all":
				e.rule(mode)
			}
			r := open(t, e)
			u, err := r.Unit("A")
			check(t, err)
			if u.Status != "conflict" || len(u.Conflicts) == 0 || u.Value != nil || len(u.Members) > 0 {
				t.Fatal(u)
			}
			wantCheck := map[string]string{
				"flag": "in_sample", "denominator": "denominator", "numerator": "numerator", "ratio": "value",
				"weight": "weight", "no_member": "extra_record", "wrong_unit": "record_unit",
				"rep": "representative", "absent_rep": "representative", "swap_kept": "kept", "order": "order",
				"text": "text", "user": "account_weight", "mixed": "rule", "status": "status", "exclude": "kept", "all": "kept",
			}
			if !slices.ContainsFunc(u.Conflicts, func(c Conflict) bool { return c.Check == wantCheck[mode] }) {
				t.Fatal(u.Conflicts)
			}
			if mode == "absent_rep" && (u.Groups[0].Complete || u.Groups[0].Accounts != nil || u.Groups[0].Texts != nil) {
				t.Fatalf("unresolved representative reported as complete: %+v", u.Groups[0])
			}
			if mode == "text" && (u.Groups[0].Status != "conflict" || u.Groups[0].Texts != nil && *u.Groups[0].Texts == 1) {
				t.Fatal(u.Groups)
			}
			v, _ := r.Record("r1")
			if v.Text == nil || v.Stop == nil || v.Stop.Reason != "conflict" || v.Stop.At.Level != "membership" || *v.Stop.Versions.Source != "s1" || *v.Participates || reaches(v) {
				t.Fatal(v)
			}
			b, _ := r.Record("b")
			if !reaches(b) || !*b.Participates {
				t.Fatal(b)
			}
			tree, _ := r.Trace("unit:A", "down")
			if tree.Root.Status != "conflict" || len(tree.Root.Children) > 0 {
				t.Fatal(tree)
			}
		})
	}
}
func TestSampleSwap(t *testing.T) {
	e := standard()
	e.sample = "unit\nA\nC\n"
	r := open(t, e)
	for _, key := range []string{"B", "C"} {
		u, _ := r.Unit(key)
		if u.Status != "conflict" {
			t.Fatal(u)
		}
	}
	c, _ := r.Coefficient()
	if c.N != 2 || c.Units[1].Unit != "C" || c.Units[1].Status != "conflict" {
		t.Fatal(c)
	}
	a, _ := r.Record("r1")
	if !reaches(a) {
		t.Fatal(a)
	}
	e.sample = "unit\nA\nD\n"
	r = open(t, e)
	u, err := r.Unit("D")
	check(t, err)
	if u.Status != "conflict" {
		t.Fatal(u)
	}
}

func excludeExample() example {
	e := standard()
	e.rule("exclude")
	e.members = strings.ReplaceAll(e.members, "duplicate_text", "repeated_text_excluded")
	e.members = strings.Replace(e.members, "r1,A,1,kept,保留,1", "r1,A,0,repeated_text_excluded,排除,0", 1)
	e.units = strings.Replace(e.units, "50,1,2", "0,0,1", 1)
	return e
}

func TestRuleBoundaries(t *testing.T) {
	e := userExample()
	r := open(t, e)
	u, _ := r.Unit("A")
	if u.Status != "verified" {
		t.Fatal(u)
	}
	e.records = strings.Replace(e.records, row2, "", 1)
	r = open(t, e)
	u, _ = r.Unit("A")
	v, _ := r.Record("r3")
	if u.Status != "partial" || v.Participates != nil || v.Stop == nil {
		t.Fatal(u, v)
	}
	e = standard()
	e.units = strings.Replace(e.units, "50,", "50.000000001,", 1)
	u, _ = open(t, e).Unit("A")
	if u.Status != "verified" {
		t.Fatal(u)
	}
	e = excludeExample()
	e.members = strings.Replace(e.members, strings.Replace(third, ",text,", ",exclude,", 1), "", 1)
	e.records = strings.Replace(e.records, row3, "", 1)
	e.units = strings.Replace(e.units, "0,0,1,computable,1", ",0,0,not_computable,0", 1)
	e.sample = "unit\nB\n"
	e.n = "1"
	u, _ = open(t, e).Unit("A")
	if u.Status != "verified" || u.Value != nil || *u.Computable {
		t.Fatal(u)
	}
	e.records = strings.Replace(e.records, row2, "", 1)
	r = open(t, e)
	u, _ = r.Unit("A")
	v, _ = r.Record("r1")
	if u.Status != "partial" || *u.Computable || u.Counts.SourcesVerified != 1 || !slices.Equal(u.MissingKeys, []string{"r2"}) ||
		v.Text == nil || v.Stop != nil || reaches(v) || *v.Participates || v.Status != "not_in_sample" {
		t.Fatal(u, v)
	}
}

// A P01 run may be used before or after a comparison. The original study
// directory is deliberately removed from reach before opening the archive.
func TestReadOnlyRecovery(t *testing.T) {
	dir := standard().run(t)
	_, err := baseline.Compare(dir, nil)
	check(t, err)
	check(t, baseline.Accept(dir, "synthetic", "fixture only", nil))
	src := filepath.Join(filepath.Dir(filepath.Dir(dir)), "src")
	check(t, os.Rename(src, src+".gone"))
	verify := func(ok bool) {
		before := snapshot(t, dir)
		r := Open(dir)
		if r.Eligibility.OK() != ok || r.Eligibility.Archive.OK != ok {
			t.Fatalf("expected eligible=%t, got %+v", ok, r.Eligibility)
		}
		if ok {
			v, err := r.Record("r1")
			check(t, err)
			if !reaches(v) {
				t.Fatal(v)
			}
		}
		if !reflect.DeepEqual(before, snapshot(t, dir)) {
			t.Fatal("review wrote to archive")
		}
	}
	verify(true)
	for _, name := range []string{"comparison.json", "acceptance.json", "evidence/files/data/comments.csv", "../RECEIPTS.jsonl"} {
		p := filepath.Join(dir, name)
		b, err := os.ReadFile(p)
		check(t, err)
		put(t, p, "broken")
		verify(false)
		put(t, p, string(b))
		verify(true)
	}
	v, err := baseline.OpenVerified(dir)
	check(t, err)
	defer v.Close()
	const p = "outputs/out/membership.csv"
	put(t, filepath.Join(dir, p), "modified after verification")
	if _, err = v.Evidence(p); err == nil {
		t.Fatal("read without rechecking inventory")
	}
}
func TestSourceBytes(t *testing.T) {
	e := standard()
	e.records = strings.Replace(e.records, "同文,v", "\"同\r\n文\",v", 1)
	e.records = strings.Replace(e.records, "同文,u", "\"同\n文\",u", 1)
	r := open(t, e)
	u, _ := r.Unit("A")
	if u.Status != "conflict" || u.Groups[0].TextsVerified != 2 {
		t.Fatal(u)
	}
	v, _ := r.Record("r2")
	if *v.Text != "同\r\n文" {
		t.Fatal(v)
	}
}
func TestMissingRepresentative(t *testing.T) {
	e := standard()
	e.records = strings.Replace(e.records, row1, "", 1)
	r := open(t, e)
	u, _ := r.Unit("A")
	v, _ := r.Record("r1")
	other, _ := r.Record("r2")
	if u.Status != "partial" || u.Groups[0].Complete || u.Groups[0].Texts != nil || v.Text != nil || v.Participates != nil || v.Stop.Reason != "unresolved_key" || v.Stop.At.ID != "r1" || other.Text == nil || *other.Participates {
		t.Fatal(u, v, other)
	}
	e.units = strings.Replace(e.units, "50,1,2", "49,1,2", 1)
	r = open(t, e)
	u, _ = r.Unit("A")
	v, _ = r.Record("r1")
	if u.Status != "conflict" || v.Participates == nil || *v.Participates || v.Stop.Reason != "conflict" || v.Stop.At.Level != "membership" {
		t.Fatalf("conflict must block participation even when the original is absent: %+v", v)
	}
}

func allAndRestoreExample() example {
	e := standard()
	e.members = strings.Replace(e.members, second, "r2,A,1,kept,保留,1,1,A/g01,r1,text,v1,L\n", 1)
	e.units = strings.Replace(e.units, "50,1,2", "66.666666667,2,3", 1)
	e.rule("all")
	e.decl = strings.Replace(e.decl, `"rules":{`, `"rules":{"text":{"label":"t","dedupe":"t","weights":"t","missing":"t","threshold":"t","restore":"t"},`, 1)
	e.members = strings.Replace(e.members, "B/g01,b,all", "B/g01,b,text", 1)
	return e
}

func TestAllAndRestore(t *testing.T) {
	r := open(t, allAndRestoreExample())
	a, _ := r.Unit("A")
	b, _ := r.Unit("B")
	v, _ := r.Record("r2")
	if a.Status != "verified" || b.Status != "verified" || a.Rule.Code != "all" || b.Rule.Code != "text" || !*v.Participates {
		t.Fatal(a, b, v)
	}
}
func TestStopOrder(t *testing.T) {
	e := standard()
	e.omit(t, "membership")
	r := open(t, e)
	v, _ := r.Record("r1")
	if v.Text == nil || v.Stop.At.Level != "record" || v.Stop.Reason != "missing_level" || v.Stop.Level != "membership" || *v.Stop.Versions.Source != "s1" || v.Membership != nil || v.Participates != nil {
		t.Fatal(v)
	}
	// Missing membership stops a downward trace, not the separate
	// unit-to-sample link backed by both the roster and the unit flag.
	up, err := r.Trace("unit:A", "up")
	check(t, err)
	if up.Root.Stop != nil || len(up.Root.Children) != 1 || up.Root.Children[0].Level != "coefficient" {
		t.Fatal(up.Root)
	}
	m, _ := r.Maps()
	if m.Flow.Nodes[1].Available || m.Flow.Nodes[1].Stop.Reason != "missing_level" {
		t.Fatal(m.Flow.Nodes)
	}
	e = standard()
	e.records = strings.Replace(e.records, row2, "", 1)
	r = open(t, e)
	tr, _ := r.Trace("coefficient", "down")
	if tr.MissingTotal != 1 || len(tr.Root.Children[1].Children) != 1 || tr.Root.Children[1].Children[0].Children[0].ID != "b" {
		t.Fatal(tr)
	}
	// Only r2 is missing. We cannot certify r1's precedence, but the
	// member-to-record link for r1 is still backed by its own exact key.
	nodes := map[string]*Node{}
	for _, n := range tr.Root.Children[0].Children {
		nodes[n.ID] = n
	}
	if n := nodes["r2"]; n == nil || n.Stop == nil || len(n.Children) != 0 || n.Stop.At.ID != "r2" || n.Stop.Reason != "unresolved_key" {
		t.Fatal(n)
	}
	if n := nodes["r1"]; n == nil || n.Stop != nil || n.Participates != nil || len(n.Children) != 1 || n.Children[0].ID != "r1" || n.Children[0].Participates != nil {
		t.Fatalf("unresolved sibling hid the verified source: %+v", n)
	}
}
func TestTraceBoundary(t *testing.T) {
	for _, mode := range []string{"partial", "conflict"} {
		t.Run(mode, func(t *testing.T) {
			e := standard()
			if mode == "partial" {
				e.records = strings.Replace(e.records, row2, "", 1)
			} else {
				e.units = strings.Replace(e.units, "50,1,2", "49,1,2", 1)
			}
			r := open(t, e)
			tr, err := r.Trace("record:r1", "up")
			check(t, err)
			root := tr.Root
			if root.Status != "verified" || root.Level != "record" || root.Stop != nil || len(root.Children) != 1 {
				t.Fatalf("resolved text must remain verified: %+v", root)
			}
			end := root.Children[0]
			if end.Stop == nil || end.Level != "membership" || end.Stop.At.ID != "r1" || len(end.Children) > 0 {
				t.Fatal(end)
			}
		})
	}
}
func TestNullAndVersionFields(t *testing.T) {
	e := standard()
	e.omit(t, "unit")
	r := open(t, e)
	u, _ := r.Unit("A")
	raw, err := json.Marshal(u)
	check(t, err)
	var fields map[string]any
	check(t, json.Unmarshal(raw, &fields))
	for _, key := range []string{"product", "time", "in_sample", "value", "computable", "counts", "numerator", "denominator", "rule", "rule_version", "label_version"} {
		if v, present := fields[key]; !present || v != nil {
			t.Fatal(key, string(raw))
		}
	}
	e = standard()
	e.decl = strings.Replace(e.decl, `,"source":"source_batch"`, "", 1)
	r = open(t, e)
	v, _ := r.Record("r1")
	if v.Source != nil || !reaches(v) {
		t.Fatal(v)
	}
}
func TestInvalidKeys(t *testing.T) {
	for _, level := range []string{"unit", "membership", "record"} {
		t.Run(level, func(t *testing.T) {
			e := standard()
			switch level {
			case "unit":
				e.units += "A,p,2025-01,50,1,2,computable,1\n"
			case "membership":
				e.members += first
			case "record":
				e.records += row1
			}
			r := open(t, e)
			u, _ := r.Unit("A")
			p := u.Stop
			want := "r1"
			if level == "record" {
				v, _ := r.Record("r1")
				p = v.Stop
			}
			if level == "unit" {
				want = "A"
			}
			if p == nil || p.Reason != "invalid_value" || p.Level != level || !slices.Equal(p.Keys, []string{want}) {
				t.Fatal(p)
			}
		})
	}
}

func TestUnitWithoutMembership(t *testing.T) {
	for _, layer := range []string{"omitted", "missing_column"} {
		for _, tc := range []struct{ check, values string }{
			{"value", "51,1,2"}, {"status", "0,0,0"},
		} {
			t.Run(layer+"/"+tc.check, func(t *testing.T) {
				e := standard()
				if layer == "omitted" {
					e.omit(t, "membership")
				} else {
					e.members = strings.Replace(e.members, ",weight,", ",other,", 1)
				}
				e.units = strings.Replace(e.units, "50,1,2", tc.values, 1)
				r := open(t, e)
				u, err := r.Unit("A")
				check(t, err)
				up, err := r.Trace("unit:A", "up")
				check(t, err)
				loc, err := r.Locate(contextFor(r, "unit", "A"), "tree", nil)
				check(t, err)
				if u.Status != "conflict" || u.Value != nil || len(u.Conflicts) != 1 || u.Conflicts[0].Check != tc.check ||
					up.Root.Stop == nil || up.Root.Stop.Reason != "conflict" || up.Root.Stop.Level != "unit" || len(up.Root.Children) != 0 ||
					loc.Context.Object != (Object{"unit", "A"}) || len(loc.Missing) == 0 {
					t.Fatalf("A: want %s conflict, got status=%s visible=%t up=%d locate=%s", tc.check, u.Status, u.Value != nil, len(up.Root.Children), loc.Context.Object.Kind)
				}
				up, err = r.Trace("unit:B", "up")
				check(t, err)
				loc, err = r.Locate(contextFor(r, "unit", "B"), "tree", nil)
				check(t, err)
				if up.Root.Stop != nil || len(up.Root.Children) != 1 || up.Root.Children[0].Level != "coefficient" || loc.Context.Object.Kind != "coefficient" {
					t.Fatalf("B blocked: %+v %+v", up.Root, loc)
				}
			})
		}
	}
}

func TestPartialTextOrder(t *testing.T) {
	for _, mode := range []string{"contradicted", "unconfirmed"} {
		t.Run(mode, func(t *testing.T) {
			e := standard()
			e.members += "lost,A,0,duplicate_text,重复,0,1,A/g01,r1,text,v1,L\n"
			if mode == "contradicted" {
				e.records = strings.Replace(e.records, ",1,s1", ",9,s1", 1)
			}
			r := open(t, e)
			u, err := r.Unit("A")
			check(t, err)
			b, err := r.Record("b")
			check(t, err)
			if !reaches(b) || !*b.Participates {
				t.Fatal(b)
			}
			if mode == "unconfirmed" {
				v, err := r.Record("r1")
				check(t, err)
				if u.Status != "partial" || len(u.Conflicts) != 0 || v.Participates != nil || v.Stop == nil || !slices.Equal(v.Stop.Keys, []string{"lost"}) {
					t.Fatal(u, v)
				}
				return
			}
			loc, err := r.Locate(contextFor(r, "selection", "s"), "tree", []string{"b", "r2"})
			check(t, err)
			if u.Status != "conflict" || !slices.ContainsFunc(u.Conflicts, func(c Conflict) bool { return c.Check == "order" }) ||
				loc.Context.Object.Kind != "run" || len(loc.Missing) != 1 || !strings.Contains(loc.Missing[0].Detail, "r2") {
				t.Fatalf("want order conflict, got status=%s selection=%s", u.Status, loc.Context.Object.Kind)
			}
			for _, id := range []string{"r1", "r2"} {
				v, err := r.Record(id)
				check(t, err)
				if v.Participates == nil || *v.Participates || v.Stop == nil || v.Stop.Reason != "conflict" ||
					v.Stop.At != (At{"membership", id}) || v.PathUp[len(v.PathUp)-1].Level != "membership" {
					t.Fatal(v)
				}
			}
		})
	}
}

func TestGroupRepresentative(t *testing.T) {
	for _, claim := range []string{"absent", "r2"} {
		bad := strings.Replace(second, "g01,r1", "g01,"+claim, 1)
		for _, order := range []string{"first", "second"} {
			t.Run(claim+"/"+order, func(t *testing.T) {
				e := standard()
				rows := first + bad
				if order == "second" {
					rows = bad + first
				}
				e.members = strings.Replace(e.members, second+first, rows, 1)
				r := open(t, e)
				u, err := r.Unit("A")
				check(t, err)
				g := u.Groups[0]
				rep, err := json.Marshal(g.Representative)
				check(t, err)
				if u.Status != "conflict" || g.Status != "conflict" || string(rep) != "null" || g.Complete || g.Accounts != nil || g.Texts != nil ||
					g.SourcesVerified != 2 || g.AccountsVerified != 2 || g.TextsVerified != 1 {
					t.Fatalf("want unresolved representative, got representative=%s complete=%t verified=%d", rep, g.Complete, g.SourcesVerified)
				}
				if !slices.ContainsFunc(u.Conflicts, func(c Conflict) bool {
					return c.Check == "representative" && slices.Contains(c.Keys, "r1") && slices.Contains(c.Keys, "r2") && slices.Contains(c.Keys, claim)
				}) {
					t.Fatal(u.Conflicts)
				}
			})
		}
	}
}

func TestPartialSources(t *testing.T) {
	for _, rule := range []string{"all", "exclude"} {
		t.Run(rule, func(t *testing.T) {
			e := allAndRestoreExample()
			if rule == "exclude" {
				e = excludeExample() // Retain the singleton r3 so A is sampled.
			}
			e.records = strings.Replace(e.records, row2, "", 1)
			r := open(t, e)
			u, err := r.Unit("A")
			check(t, err)
			c, err := r.Coefficient()
			check(t, err)
			if u.Status != "partial" || c.Units[0].Status != "stopped" || c.Units[1].Status != "verified" {
				t.Fatalf("want partial/stopped, got %s/%s", u.Status, c.Units[0].Status)
			}
			if u.MissingTotal != 1 || !slices.Equal(u.MissingKeys, []string{"r2"}) || u.Counts.Complete || u.Counts.SourcesVerified != 2 ||
				u.Counts.Accounts != nil || u.Counts.Texts != nil || u.Counts.AccountsVerified != 1 || u.Counts.TextsVerified != 2 || u.Groups[0].Complete {
				t.Fatal(u)
			}
			lost, err := r.Record("r2")
			check(t, err)
			if lost.Text != nil || lost.Stop == nil || lost.Stop.Reason != "unresolved_key" {
				t.Fatal(lost)
			}
			for _, key := range []string{"r1", "r3"} {
				v, err := r.Record(key)
				check(t, err)
				if !reaches(v) || v.Participates == nil || *v.Participates != (key == "r3" || rule == "all") {
					t.Fatal(v)
				}
			}
			e.records += row2
			restored := open(t, e)
			a, err := restored.Unit("A")
			check(t, err)
			v, err := restored.Record("r2")
			check(t, err)
			if a.Status != "verified" || !a.Counts.Complete || a.MissingTotal != 0 || !reaches(v) || *v.Participates != (rule == "all") {
				t.Fatal(a, v)
			}
		})
	}
}
