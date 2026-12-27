package branch

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func upload(data string) Source { return Source{Script: &ScriptSource{Upload: sum([]byte(data))}} }

// amended is a script of the base with one more statement at its place.
func (f *inputFixture) amended(t *testing.T, name, old, next string) string {
	t.Helper()
	raw := f.original(t, name)
	if !strings.Contains(raw, old) {
		t.Fatal("fixture mismatch")
	}
	return strings.Replace(raw, old, next, 1)
}

// A replaced script needs what any changed script needs, and data replaced with
// it is under the same permission.
func TestReplaceScript(t *testing.T) {
	t.Parallel()
	f := inputs(t, nil)
	next := f.amended(t, cleaner, `value = number(100 * numerator / denominator)`, `value = number(50 * numerator / denominator)`)
	run := refs.Ref{Study: f.study, Kind: "run", ID: "tool-1", SHA256: strings.Repeat("b", 64)}
	for name, source := range map[string]Source{"upload": upload(next), "run": {Script: &ScriptSource{Run: &run, Path: "scripts/clean.py"}}} {
		p := f.propose(t, f.input("script-"+name, f.put(t, cleaner, source, []byte(next))))
		if p.Code == nil || p.Code.Impact.Scope != "inputs" {
			t.Fatal(string(encode(p)))
		}
	}
	bad := upload(next)
	bad.Script.Upload = sum([]byte("other"))
	r := f.put(t, cleaner, bad, []byte(next))
	if _, e := f.Propose(f.input("bad", r)); !errors.Is(e, ErrScope) {
		t.Fatal("another upload", e)
	}
	list := append(f.pair(t, units, 2, f.newUnits(t)), f.put(t, cleaner, upload(next), []byte(next)))
	p := f.propose(t, f.input("mixed", list...))
	if _, e := f.Preview(p.ID); !errors.Is(e, policy.ErrDenied) {
		t.Fatal("previewed without a grant", e)
	}
	f.allowAll(t, p)
	v, e := f.Preview(p.ID)
	must(t, e)
	if !v.InScope || len(v.Units) == 0 || find(v.DataChanges, "file", cleaner, "") == nil || find(v.DataChanges, "input", units, focus) == nil {
		t.Fatalf("%s %s %v", v.Status, v.Error, v.DataChanges)
	}
	res := f.execute(t, f.authorize(t, p), 0)
	archive, e := baseline.OpenVerified(filepath.Join(f.runs, res.Run))
	must(t, e)
	defer archive.Close()
	x := archive.Record.Derivation
	if x.CodeChange == nil || x.CodeChange.ID != p.Code.ID || len(x.Replace) != 3 {
		t.Fatalf("%+v", x)
	}
	j, e := f.Jobs().Get(jobs.ID(p.RequestID))
	must(t, e)
	if j.CodeChange != p.Code.ID || j.Receipt.Scripts[cleaner] != sum([]byte(next)) || len(j.GrantIDs) != 1 {
		t.Fatal(j.Binding, j.Receipt)
	}
	var change struct{ Diff string }
	raw, e := ReadChange(f.Dispatcher.work, p.Code.ID)
	must(t, e)
	must(t, json.Unmarshal(raw, &change))
	if !strings.Contains(change.Diff, "-    value = number(100") || !strings.Contains(change.Diff, "+    value = number(50") {
		t.Fatal(change.Diff)
	}
	// A repeated run can stand for a new request, and is read back from what is kept.
	opt := RunOptions{Deterministic: true, Random: "none"}
	only, e := f.Proposal(proposalID(f.base, "script-upload"))
	must(t, e)
	for _, p := range []*Proposal{only, p} {
		f.allowAll(t, p)
		v, e := f.Preview(p.ID)
		must(t, e)
		a, e := f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: v.Version}}, 2)
		must(t, e)
		req := Request{Proposal: p.ID, Authorization: a.ID, RequestID: "repeat-" + p.RequestID, RequestedBy: "tester"}
		first, e := f.RunWithOptions(req, opt)
		must(t, e)
		if first.Status != "succeeded" {
			t.Fatal(first)
		}
		before := requestSnapshot(t, f.runs, filepath.Join(f.work, "authorizations"))
		again := opt
		again.ReuseFrom, req.RequestID = jobs.ID(req.RequestID), "again-"+p.RequestID
		for range 2 {
			r, e := f.RunWithOptions(req, again)
			if e != nil || r.Run != first.Run || r.RunSHA256 != first.RunSHA256 || r.ReuseFrom != again.ReuseFrom {
				t.Fatal(p.RequestID, r, e)
			}
			f.reopen(t)
		}
		j, e := f.Jobs().Get(jobs.ID(req.RequestID))
		must(t, e)
		if j.Outcome != "succeeded" || j.Receipt.Run != first.Run || j.Cost != 0 || len(j.Usage) != 0 {
			t.Fatal(j)
		}
		if !maps.Equal(before, requestSnapshot(t, f.runs, filepath.Join(f.work, "authorizations"))) {
			t.Fatal("a reuse ran or cost something")
		}
	}
	// The grant is for these bytes only.
	third := next + "# again\n"
	q := f.propose(t, f.input("third", f.put(t, cleaner, upload(third), []byte(third))))
	if _, e := f.Preview(q.ID); !errors.Is(e, policy.ErrDenied) {
		t.Fatal("another script under the grant", e)
	}
}

// failsPreview proposes, and expects a preview that cannot be authorized.
func (f *inputFixture) failsPreview(t *testing.T, in Input) *Preview {
	t.Helper()
	p := f.propose(t, in)
	if p.Code != nil {
		f.allowAll(t, p)
	}
	v, e := f.Preview(p.ID)
	must(t, e)
	if v.InScope {
		t.Fatalf("%s %s", v.Status, v.Error)
	}
	if _, e = f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: v.Version}}, 1); !errors.Is(e, ErrStale) {
		t.Fatal("authorized", e)
	}
	return v
}

func TestReplacePreviewRefused(t *testing.T) {
	t.Parallel()
	f := inputs(t, nil)
	table := f.original(t, comments)
	label := func(key string) []byte {
		return recell(t, table, "comment_id", map[string]map[string]string{key: {"label": "0"}})
	}
	for _, name := range []string{"levers.json", "base.lineage.json", units, comments, "scripts/estimate.R", cleaner} {
		t.Run("script writes "+name, func(t *testing.T) {
			next := f.amended(t, cleaner, "def clean(args):\n", fmt.Sprintf("def clean(args):\n    with open(%q, 'a') as f: f.write('\\n')\n", name))
			if name == comments || name == units {
				// After the last read, or the script would see its own edit.
				next = f.amended(t, cleaner, "    records = defaultdict(list)\n", fmt.Sprintf("    with open(%q, 'a') as f: f.write('\\n')\n    records = defaultdict(list)\n", name))
			}
			v := f.failsPreview(t, f.input("w"+sum([]byte(name))[:8], f.put(t, cleaner, upload(next), []byte(next))))
			if v.Status != "failed" || v.Error != "out_of_scope" || !slices.Equal(v.Outside, []string{name}) {
				t.Fatal(v.Status, v.Error, v.Outside)
			}
		})
	}
	for name, tc := range map[string]struct {
		data []byte
		says string
	}{
		"repeated key":   {[]byte(table + strings.Split(table, "\n")[1] + "\n"), "无法读取"},
		"no key":         {[]byte(strings.Replace(table, "comment_id", "id", 1)), "无法读取"},
		"no column":      {[]byte(strings.Replace(table, "account", "owner", 1)), "account"},
		"not a table":    {[]byte("comment_id,unit\nc1\n"), "无法读取"},
		"broken quoting": {[]byte(table + "\"x\n"), "无法读取"},
	} {
		t.Run(name, func(t *testing.T) {
			v := f.failsPreview(t, f.input("r"+sum([]byte(name))[:8], f.put(t, comments, f.output(name), tc.data)))
			if v.Status != "failed" || !strings.Contains(v.Error, tc.says) || find(v.DataChanges, "file", comments, "") == nil || v.ExitCode != -1 {
				t.Fatal(v.Status, v.Error, v.ExitCode)
			}
		})
	}
	t.Run("gap", func(t *testing.T) {
		next := f.amended(t, cleaner, "def clean(args):\n", "def clean(args):\n    print('no basis', file=sys.stderr); sys.exit(3)\n")
		v := f.failsPreview(t, f.input("gap", f.put(t, cleaner, upload(next), []byte(next))))
		if v.Status != "gap" || v.Gap != "no basis" {
			t.Fatal(v.Status, v.Gap)
		}
	})
	t.Run("nothing else is refused", func(t *testing.T) {
		p := f.propose(t, f.input("good", f.put(t, comments, f.output("good"), label("c00650"))))
		if v, e := f.Preview(p.ID); e != nil || !v.InScope || v.Note != noEstimate {
			t.Fatal(v, e)
		}
	})
}

// What moves the estimate is listed by the keys that the study declares, also if
// the three tables of the run stay as they were.
func TestReplaceDeclaredKeys(t *testing.T) {
	t.Parallel()
	const activity, month, products = "data/activity.csv", "data/exports/2025-01.csv", "data/products.csv"
	f := modelledBy(t, "python-C.manifest.json", nil)
	edit := func(name, old, next string) []byte {
		raw := f.original(t, name)
		if strings.Count(raw, old) != 1 {
			t.Fatal("fixture mismatch", name)
		}
		return []byte(strings.Replace(raw, old, next, 1))
	}
	// A column can have a name in the language of the study.
	lines := strings.Split(strings.TrimSuffix(string(edit(activity, "a01,2025-01,59.94861\n", "a01,2025-01,69.94861\n")), "\n"), "\n")
	for i := range lines {
		lines[i] += map[bool]string{true: ",备注", false: ",合成私语"}[i == 0]
	}
	next := []byte(strings.Join(lines, "\n") + "\n")
	p := f.propose(t, f.input("activity",
		f.put(t, activity, f.output("a"), next),
		f.put(t, month, f.output("m"), edit(month, "a01,59.94861\n", "a01,69.94861\n")),
		f.put(t, products, f.output("p"), edit(products, strings.Split(f.original(t, products), "\n")[1], strings.Split(f.original(t, products), "\n")[1]+" "))))
	req := f.authorize(t, p)
	v, e := f.ReadPreview(p.ID, 1)
	must(t, e)
	for _, x := range []struct {
		file, key string
		columns   []string
	}{{activity, `["a01","2025-01"]`, []string{"active", "备注"}}, {month, "a01", []string{"active"}}} {
		if c := find(v.DataChanges, "input", x.file, x.key); c == nil || c.Change != "changed" || !slices.Equal(c.Columns, x.columns) || c.Fields != nil {
			t.Errorf("%s: %+v", x.file, c)
		}
	}
	if find(v.DataChanges, "column", activity, "备注") == nil {
		t.Error("new column not listed")
	}
	if !slices.ContainsFunc(v.DataChanges, func(c DataChange) bool { return c.Level == "input" && c.File == products && c.Key != "" }) {
		t.Error("no key for the products")
	}
	for _, cell := range []string{"69.94861", "59.94861", "合成私语"} {
		if strings.Contains(string(encode(v)), cell) {
			t.Error("the preview holds a cell", cell)
		}
	}
	if len(v.Units)+len(v.Records)+len(v.Sample.Added)+len(v.Sample.Removed) != 0 {
		t.Error("the tables were meant to stay")
	}
	res := f.execute(t, req, 0)
	value := func(run string) string {
		c, e := lineage.Open(filepath.Join(f.runs, run)).Coefficient()
		must(t, e)
		return c.Estimate
	}
	if value(res.Run) == value(f.base) {
		t.Error("the estimate was meant to move")
	}
	if _, e = f.Dispatcher.base(res.Run); e != nil {
		t.Error("no base", e)
	}
	// Every key that the study declares for a table holds, not only the first.
	const row = "a01-2025-02,a01,2025-02,"
	for name, tc := range map[string]string{"second key twice": "a01-2025-02,a01,2025-01,", "second key empty": "a01-2025-02,,2025-02,"} {
		v := f.failsPreview(t, f.input("panel-"+sum([]byte(name))[:8], f.pair(t, panel, 2, edit(panel, row, tc))...))
		if v.ExitCode != -1 || !strings.Contains(v.Error, "键 app、month") {
			t.Error(name, v.ExitCode, v.Error)
		}
	}
	other := f.propose(t, f.input("panel", f.pair(t, panel, 2, edit(panel, row+"9.0671755", row+"9.1671755"))...))
	if v, e := f.Preview(other.ID); e != nil || !v.InScope || find(v.DataChanges, "input", panel, "a01-2025-02") == nil {
		t.Error("lawful keys", v, e)
	}
	for name, tc := range map[string]struct {
		data []byte
		says string
	}{
		"key twice":     {append(slices.Clone(next), "a01,2025-01,1,\n"...), "无法读取"},
		"no key column": {[]byte(strings.Replace(f.original(t, activity), "month", "when", 1)), "month"},
		"no value":      {[]byte(strings.Replace(f.original(t, activity), "active", "live", 1)), "active"},
		"column twice":  {[]byte(strings.Replace(f.original(t, activity), "active", "month", 1)), "无法读取"},
		"no name":       {[]byte(strings.Replace(f.original(t, activity), "active", " ", 1)), "无法读取"},
	} {
		v := f.failsPreview(t, f.input("bad-"+sum([]byte(name))[:8], f.put(t, activity, f.output(name), tc.data)))
		if v.ExitCode != -1 || !strings.Contains(v.Error, tc.says) {
			t.Error(name, v.ExitCode, v.Error)
		}
	}
}

// What a new table lacks is refused whatever the base has. If the rows of the base
// cannot be told apart, the preview says that it does not list them.
func TestReplaceBadBase(t *testing.T) {
	t.Parallel()
	const activity, month, extra = "data/activity.csv", "data/exports/2025-01.csv", "data/extra.csv"
	root := "../../examples/p06-app/"
	source := func(name string) string { return string(read(t, root+name)) }
	const cell = "59.94861"
	twice := source(activity) + "a01,2025-01," + cell + "\n"
	open := strings.Replace(source(month), "a01,", "\xff01,", 1)
	other := func(data string) string { return strings.Replace(data, cell, "99.94861", 1) }
	last := func(data string) string {
		i := strings.LastIndex(data, cell)
		return data[:i] + "99.94861" + data[i+len(cell):]
	}
	for name, tc := range map[string]struct {
		file, base, next string
		refused          string
		key, why         string
	}{
		"key twice in both":      {activity, twice, last(twice), "键 app、month", "", ""},
		"key twice in the base":  {activity, twice, other(source(activity)), "", "app、month", "第 120 行的键为空或重复"},
		"key empty in both":      {activity, source(activity) + ",2025-01,1\n", source(activity) + ",2025-01,2\n", "键 app、month", "", ""},
		"unreadable in both":     {month, open, open + "a99,1\n", "键 app", "", ""},
		"unreadable in the base": {month, open, other(source(month)), "", "", "编码或换行无效"},
		"no key in both":         {month, strings.Replace(source(month), "app", "who", 1), strings.Replace(other(source(month)), "app", "who", 1), "键 app", "", ""},
		"no key in the base":     {month, strings.Replace(source(month), "app", "who", 1), other(source(month)), "", "app", "需要键 app"},
		"no value in both":       {month, strings.Replace(source(month), "active", "live", 1), strings.Replace(other(source(month)), "active", "live", 1), "缺少声明的列 active", "", ""},
		"no value in the base":   {month, strings.Replace(source(month), "active", "live", 1), other(source(month)), "", "-", ""},
		"unreadable now":         {extra, "k,v\n1,2\n", "k,v\n1,\xff\n", "无法读取", "", ""},
		"nothing declared":       {extra, "k,v\n1," + cell + "\n", "k,v\n1,2\n", "", "", "没有声明这张表的键"},
		"nothing readable":       {extra, "k,v\n\xff,2\n", "k,v\n1,\xff\n", "", "", "编码或换行无效"},
	} {
		t.Run(name, func(t *testing.T) {
			f := modelledBy(t, "python-C.manifest.json", func(manifest string) { register(t, manifest, tc.file, "input", []byte(tc.base)) })
			in := f.input("bad", f.put(t, tc.file, f.output("one"), []byte(tc.next)))
			if tc.refused != "" {
				if v := f.failsPreview(t, in); v.ExitCode != -1 || !strings.Contains(v.Error, tc.refused) || strings.Contains(string(encode(v)), cell) {
					t.Fatal(v.ExitCode, v.Error)
				}
				return
			}
			p := f.propose(t, in)
			f.authorize(t, p)
			v, e := f.ReadPreview(p.ID, 1)
			must(t, e)
			said, rows := find(v.DataChanges, "key", tc.file, tc.key), false
			for _, c := range v.DataChanges {
				rows = rows || c.Level == "input" && c.File == tc.file
			}
			if tc.key == "-" {
				if said != nil || !rows {
					t.Error("the rows can be compared", v.DataChanges)
				}
				return
			}
			if rows || said == nil || said.Change != "not_compared" || !strings.HasPrefix(said.Reason, "无法逐列比较：基准") || !strings.Contains(said.Reason, tc.why) || strings.Contains(string(encode(v)), cell) {
				t.Errorf("%+v", v.DataChanges)
			}
		})
	}
	// Another key does not stand in for the first one, and the first does not hide
	// what the second would not tell.
	const second = "a01-2025-02,a01,2025-02,"
	for name, base := range map[string]string{
		"unit":      strings.Replace(source(panel), second, "a01-2025-01,a01,2025-02,", 1),
		"app、month": strings.Replace(source(panel), second, "a01-2025-02,a01,2025-01,", 1),
	} {
		t.Run(name, func(t *testing.T) {
			f := modelledBy(t, "python-C.manifest.json", func(manifest string) {
				register(t, manifest, panel, "input", []byte(base))
				register(t, manifest, side, "input", describe(measured("t04", 1), []byte(base)))
			})
			_, b, e := f.checked(f.propose(t, f.input("panel", f.pair(t, panel, 2, []byte(source(panel)))...)).ID)
			must(t, e)
			q := &Proposal{Input: Input{Replace: []Replace{{Path: panel, Role: "input", Old: sum([]byte(base)), SHA256: sum([]byte(source(panel)))}}}, inputs: map[string][]byte{panel: []byte(source(panel))}}
			got, e := b.inputChanges(q)
			must(t, e)
			rows := slices.ContainsFunc(got, func(c DataChange) bool { return c.Level == "input" })
			other := map[string]string{"unit": "app、month", "app、month": "unit"}[name]
			if find(got, "key", panel, name) == nil || find(got, "key", panel, other) != nil || rows == (name == "unit") {
				t.Errorf("%+v", got)
			}
		})
	}
}

// A result that no later work could start from is refused before anyone allows it.
func TestReplaceIncoherent(t *testing.T) {
	t.Parallel()
	const pipeline = "scripts/pipeline.py"
	f := modelled(t, nil)
	alters := func(name, from, to string) string {
		return fmt.Sprintf("    p = OUT/%q; q = p.read_text(); assert %q in q; p.write_text(q.replace(%q, %q, 1))\n", name, from, from, to)
	}
	const differ, flags, listed = "的入样标志与样本名单不一致", "product_month.csv", "sample.csv"
	for name, tc := range map[string]struct{ file, from, to, says, hides string }{
		"listed without a flag": {flags, ",computable,1", ",computable,0", "单位 a01-2025-01 " + differ, ""},
		"flag without a place":  {listed, "a01-2025-01\n", "", "单位 a01-2025-01 " + differ, ""},
		"as many of both":       {"", "", "", "单位 a01-2025-01 " + differ, ""},
		"unit gone":             {"", "", "", "成员 n0001 的单位", ""},
		"flag":                  {"product_month.csv", ",computable,1", ",computable,perhaps", "outputs/out/product_month.csv 第 1 行 列 in_sample：无效的入样标志或状态", "perhaps"},
		"number":                {"membership.csv", "同月首次通报,1", "同月首次通报,heavy", "outputs/out/membership.csv 第 1 行 列 weight：无效的保留标志、分子标志或权重", "heavy"},
		"rule":                  {"membership.csv", "n0001,text", "n0001,unheard", "outputs/out/membership.csv 第 1 行 列 rule：未定义的规则", "unheard"},
		"no unit":               {"product_month.csv", "a01-2025-02,", "a01-2030-02,", "的单位不在单位表", "a01-20"},
		"sample only":           {"sample.csv", "a01-2025-01", "a01-2030-01", "样本单位 a01-2030-01", ""},
	} {
		t.Run(name, func(t *testing.T) {
			var in Input
			if name == "unit gone" {
				raw := f.original(t, panel)
				line := strings.Split(raw, "\n")[1] + "\n"
				data := []byte(strings.Replace(raw, line, "", 1))
				in = f.input("gone", f.pair(t, panel, 2, data)...)
			} else {
				lines := alters(tc.file, tc.from, tc.to)
				if name == "as many of both" {
					lines = alters(flags, ",computable,1", ",computable,0") + alters(listed, "a01-2025-02\n", "")
				}
				next := strings.Replace(f.original(t, pipeline), "    if args.preview:\n", lines+"    if args.preview:\n", 1)
				in = f.input("i-"+sum([]byte(name))[:8], f.put(t, pipeline, upload(next), []byte(next)))
			}
			p := f.propose(t, in)
			if p.Code != nil {
				f.allowStudy(t, p)
			}
			v, e := f.Preview(p.ID)
			must(t, e)
			if v.Status != "failed" || v.InScope || !strings.Contains(v.Error, tc.says) || tc.hides != "" && strings.Contains(v.Error, tc.hides) {
				t.Fatal(v.Status, v.Error)
			}
			if _, e = f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: v.Version}}, 1); !errors.Is(e, ErrStale) {
				t.Fatal("authorized", e)
			}
		})
	}
	// Without a row there is nothing to compare but the columns.
	t.Run("columns of an empty table", func(t *testing.T) {
		empty := `    p = OUT/"membership.csv"; p.write_text(p.read_text().split("\n")[0] + %s + "\n")` + "\n"
		for i, name := range []string{`("" if args.preview else ",extra")`, `",extra"`} {
			next := strings.Replace(f.original(t, pipeline), "    if args.preview:\n", fmt.Sprintf(empty, name)+"    if args.preview:\n", 1)
			p := f.propose(t, f.input(fmt.Sprint("columns-", i), f.put(t, pipeline, upload(next), []byte(next))))
			f.allowStudy(t, p)
			req := f.authorize(t, p)
			v, e := f.ReadPreview(p.ID, 1)
			must(t, e)
			if shown := find(v.DataChanges, "column", "out/membership.csv", "extra") != nil; shown != (i == 1) {
				t.Error("listed", shown, i)
			}
			res, e := f.Run(req)
			must(t, e)
			if i == 0 && (res.Reason != "preview_mismatch" || res.Differences != "membership.extra") || i == 1 && res.Status != "succeeded" {
				t.Error(res)
			}
		}
	})
	t.Run("batch", func(t *testing.T) {
		f := inputs(t, nil)
		b, e := f.Dispatcher.base(f.base)
		must(t, e)
		if !slices.Contains(b.commands.Batch.Units, "01-2025-07") {
			t.Fatal("fixture mismatch")
		}
		raw := f.original(t, units)
		last := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
		add := func(unit string) []byte {
			cells := strings.Split(last[len(last)-1], ",")
			cells[0] = unit
			for i, name := range strings.Split(last[0], ",") {
				if name == "month" {
					cells[i] = unit[len(unit)-7:]
				}
			}
			return []byte(raw + strings.Join(cells, ",") + "\n")
		}
		v := f.failsPreview(t, f.input("clash", f.pair(t, units, 2, add("01-2025-07"))...))
		if !strings.Contains(v.Error, "01-2025-07") || !strings.Contains(v.Error, "批次") {
			t.Fatal(v.Error)
		}
	})
}

// Every part that a run with new inputs keeps from its base is on one list. Each
// is altered here on its own.
func TestReplaceFixed(t *testing.T) {
	t.Parallel()
	f := inputs(t, nil)
	next := f.newUnits(t)
	id := f.propose(t, f.input("fixed", f.pair(t, units, 2, next)...)).ID
	p, b, e := f.checked(id)
	must(t, e)
	for name, tc := range map[string]struct {
		edit func(*baseline.Manifest, map[string][]byte)
		want string
	}{
		"nothing":      {func(*baseline.Manifest, map[string][]byte) {}, ""},
		"study":        {func(m *baseline.Manifest, _ map[string][]byte) { m.Study += "x" }, "study"},
		"synthetic":    {func(m *baseline.Manifest, _ map[string][]byte) { m.Synthetic = false }, "study"},
		"target":       {func(m *baseline.Manifest, _ map[string][]byte) { m.Target.Term = "a" }, "target"},
		"sample text":  {func(m *baseline.Manifest, _ map[string][]byte) { m.Spec.Sample += "x" }, "spec"},
		"parameters":   {func(m *baseline.Manifest, _ map[string][]byte) { m.Spec.Parameters = "x" + m.Spec.Parameters }, "spec"},
		"argument":     {func(m *baseline.Manifest, _ map[string][]byte) { m.Steps[0].Pipeline[0][2] = "all" }, "steps"},
		"time limit":   {func(m *baseline.Manifest, _ map[string][]byte) { m.Steps[0].TimeoutSeconds++ }, "steps"},
		"extra step":   {func(m *baseline.Manifest, _ map[string][]byte) { m.Steps = append(m.Steps, m.Steps[0]) }, "steps"},
		"probe":        {func(m *baseline.Manifest, _ map[string][]byte) { m.EnvProbes = nil }, "env_probes"},
		"extract":      {func(m *baseline.Manifest, _ map[string][]byte) { m.Extract.N.Occurrence++ }, "extract"},
		"tolerance":    {func(m *baseline.Manifest, _ map[string][]byte) { m.Tolerance = nil }, "tolerance"},
		"role":         {func(m *baseline.Manifest, _ map[string][]byte) { m.Files[1].Role = "support" }, "data/comments_export.csv"},
		"other file":   {func(m *baseline.Manifest, _ map[string][]byte) { m.Files[1].SHA256 = sum(next) }, "data/comments_export.csv"},
		"row format":   {func(m *baseline.Manifest, _ map[string][]byte) { m.Files[1].Rows = nil }, "data/comments_export.csv"},
		"missing file": {func(m *baseline.Manifest, _ map[string][]byte) { m.Files = m.Files[1:] }, comments},
		"added file": {func(m *baseline.Manifest, _ map[string][]byte) {
			m.Files = append(m.Files, baseline.Source{Path: "x.py"})
		}, "x.py"},
		"other content":  {func(_ *baseline.Manifest, x map[string][]byte) { x[units] = append(slices.Clone(next), '\n') }, units},
		"replaced twice": {func(m *baseline.Manifest, x map[string][]byte) { edit(m, x, units, []byte("other")) }, units},
		"levers":         {func(m *baseline.Manifest, x map[string][]byte) { edit(m, x, "levers.json", []byte("{}")) }, "levers.json"},
		"rule": {func(m *baseline.Manifest, x map[string][]byte) {
			edit(m, x, "base.lineage.json", []byte(strings.Replace(string(x["base.lineage.json"]), "原始评论", "其他评论", 1)))
		}, "base.lineage.json"},
	} {
		t.Run(name, func(t *testing.T) {
			m, files, e := b.derive(p)
			must(t, e)
			tc.edit(&m, files)
			got, e := b.fixed(p, m, files)
			must(t, e)
			want := []string{tc.want}
			if tc.want == "" {
				want = nil
			}
			if !slices.Equal(got, want) {
				t.Fatal(got, want)
			}
			// The preview uses the same answer.
			v := &Preview{}
			ok, e := f.foresee(p, b, m, files, v)
			must(t, e)
			if ok != (tc.want == "") || !ok && (v.Error != "out_of_scope" || !slices.Equal(v.Outside, want)) {
				t.Fatal(ok, v.Error, v.Outside)
			}
		})
	}
}
func edit(m *baseline.Manifest, files map[string][]byte, name string, data []byte) {
	files[name] = data
	for i, f := range m.Files {
		if f.Path == name {
			m.Files[i].SHA256 = sum(data)
		}
	}
}

// A result that is not what the preview showed is set aside, and says why.
func TestReplaceMismatch(t *testing.T) {
	t.Parallel()
	const pipeline = "scripts/pipeline.py"
	const report = `    report, cell, boot = estimate(state, frame, draws)` + "\n"
	const written = `    (OUT/"model.json").write_text(json.dumps(report, ensure_ascii=False, indent=2, allow_nan=False)+"\n", encoding="utf8")` + "\n"
	f := modelled(t, nil)
	unread := []string{"model_report"}
	const touches = written + `    open("data/notices.csv", "a").write("\n")` + "\n"
	const drops = written + `    (OUT/"sample.csv").unlink()` + "\n"
	// Each of these keeps a run from success and says nothing about the preview.
	const loses = `    import atexit; atexit.register(lambda: (OUT/"frame.csv").unlink())` + "\n"
	const adds = `    (OUT/"more.txt").write_text("x")` + "\n"
	const smaller = report + `    report["n"] -= 1` + "\n"
	const row = `    p = OUT/"membership.csv"; p.write_text(p.read_text().replace("同月首次通报", "首次", 1))` + "\n"
	next := recell(t, f.original(t, notices), "notice", map[string]map[string]string{"n0001": {"label": "0"}, "n0002": {"label": "1"}})
	for name, tc := range map[string]struct {
		code string
		keys []string
	}{
		"other case":      {report + `    report["Term"] = "z"` + "\n", unread},
		"same in two":     {report + `    report["Term"] = "x"` + "\n", unread},
		"size as text":    {report + `    report["n"] = str(report["n"])` + "\n", unread},
		"size as float":   {report + `    report["n"] = float(report["n"])` + "\n", unread},
		"twice":           {strings.Replace(written, `+"\n"`, `.replace('"n":', '"n": 95, "n":', 1)`, 1), unread},
		"absent":          {`    # ` + "\n", unread},
		"fails by itself": {"    sys.exit(4)\n", []string{}},
		// The report is complete in all of these.
		"writes data":            {touches, []string{notices}},
		"writes data, recovered": {touches, []string{notices}},
		"no list":                {drops, []string{"outputs/out/sample.csv"}},
		"no list, recovered":     {drops, []string{"outputs/out/sample.csv"}},
		"writes both":            {touches + `    p = OUT/"product_month.csv"; p.unlink()` + "\n", []string{notices, "outputs/out/product_month.csv"}},
		"writes and fails":       {touches + "    sys.exit(4)\n", []string{}},
		"another output":         {written + `    (OUT/"frame.csv").unlink()` + "\n", []string{}},
		"loss":                   {report + loses, []string{}},
		"loss, size":             {smaller + loses, []string{"model_report.n"}},
		"loss, size, recovered":  {smaller + loses, []string{"model_report.n"}},
		"loss, term":             {report + loses + `    report["term"] = "z"` + "\n", []string{"model_report.term"}},
		"loss, row":              {report + loses + row, []string{"n0001"}},
		"loss, report":           {report + loses + `    del report["n"]` + "\n", unread},
		"more":                   {report + adds, []string{}},
		"more, size":             {smaller + adds, []string{"model_report.n"}},
		"no list, size":          {smaller + `    (OUT/"sample.csv").unlink()` + "\n", []string{"model_report.n", "outputs/out/sample.csv"}},
		"writes data, size":      {smaller + `    open("data/notices.csv", "a").write("\n")` + "\n", []string{notices, "model_report.n"}},
		"size and fails":         {smaller + loses + "    import os; atexit.register(lambda: os._exit(4))\n", []string{}},
		"same":                   {report, nil},
		"term":                   {report + `    report["term"] = "z"` + "\n", []string{"model_report.term"}},
		"size":                   {report + `    report["n"] -= 1` + "\n", []string{"model_report.n"}},
		"no size":                {report + `    del report["n"]` + "\n", unread},
		"schema":                 {report + `    report["schema"] = "other"` + "\n", []string{"model_report"}},
		"row":                    {report + `    p = OUT/"membership.csv"; p.write_text(p.read_text().replace("同月首次通报", "首次", 1))` + "\n", []string{"n0001"}},
	} {
		t.Run(name, func(t *testing.T) {
			old := written
			if strings.HasPrefix(tc.code, report) {
				old = report
			}
			script := f.amended(t, pipeline, old, tc.code+"    # "+name+"\n")
			list := []Replace{f.put(t, pipeline, upload(script), []byte(script))}
			if strings.HasPrefix(tc.code, touches) {
				list = append(list, f.put(t, notices, f.output("one"), next))
			}
			p := f.propose(t, f.input("m-"+sum([]byte(name))[:8], list...))
			f.allowStudy(t, p)
			req := f.authorize(t, p)
			if name == "absent" || strings.HasSuffix(name, "recovered") {
				// A recovery comes to the same answer as the run would have.
				f.interrupt = stopAt("published")
				if _, e := f.Run(req); !errors.Is(e, errStopped) {
					t.Fatal("not interrupted", e)
				}
				f.reopen(t)
				must(t, f.Jobs().Recover())
			}
			res, e := f.Run(req)
			must(t, e)
			if len(tc.keys) == 0 && tc.keys != nil {
				if e = f.CheckQuarantine(res.Run); res.Status != "failed" || res.Reason != "" || e != nil {
					t.Fatal(res, e)
				}
				return
			}
			if tc.keys == nil {
				if res.Status != "succeeded" {
					t.Fatal(res)
				}
				return
			}
			if res.Status != "failed" || res.Reason != "preview_mismatch" || res.Differences != strings.Join(tc.keys, ",") {
				t.Fatal(res)
			}
			if e = f.CheckQuarantine(res.Run); !errors.Is(e, ErrQuarantine) {
				t.Fatal(e)
			}
			if again, e := f.Run(req); e != nil || *again != *res {
				t.Fatal(again, e)
			}
		})
	}
}

// A preview can declare more files than the three tables. They are listed by their
// digest, and the run has to have the same.
func TestReplaceOtherOutput(t *testing.T) {
	t.Parallel()
	const program, begins, ends = "scripts/pipeline.py", "    unit_rows = []\n", `    print("END MODEL")` + "\n"
	const writes = `    (OUT/"notes.txt").write_text("%s")` + "\n"
	f := modelled(t, func(manifest string) {
		root := filepath.Dir(manifest)
		for name, change := range map[string][2]string{program: {begins, fmt.Sprintf(writes, "base") + begins}, "levers.json": {`"out/sample.csv"`, `"out/sample.csv", "out/notes.txt"`}} {
			old := string(read(t, filepath.Join(root, name)))
			if strings.Count(old, change[0]) != 1 {
				t.Fatal("fixture mismatch", name)
			}
			register(t, manifest, name, map[bool]string{true: "script", false: "support"}[name == program], []byte(strings.Replace(old, change[0], change[1], 1)))
		}
		old := string(read(t, manifest))
		next := strings.Replace(old, `"out/product_month.csv"`, `"out/product_month.csv","out/notes.txt"`, 1)
		if strings.Count(old, `"out/product_month.csv"`) != 1 {
			t.Fatal("fixture mismatch")
		}
		must(t, os.WriteFile(manifest, []byte(next), 0600))
	})
	for name, tc := range map[string]struct{ late, differs string }{
		"same":              {"", ""},
		"other":             {fmt.Sprintf(writes, "late"), "outputs/out/notes.txt"},
		"other, and a loss": {fmt.Sprintf(writes, "late") + `    (OUT/"frame.csv").unlink()` + "\n", "outputs/out/notes.txt"},
		"gone":              {`    (OUT/"notes.txt").unlink()` + "\n", "outputs/out/notes.txt"},
	} {
		next := strings.Replace(f.amended(t, program, fmt.Sprintf(writes, "base"), fmt.Sprintf(writes, "new")), ends, tc.late+ends, 1)
		p := f.propose(t, f.input("o-"+sum([]byte(name))[:8], f.put(t, program, upload(next), []byte(next))))
		f.allowStudy(t, p)
		req := f.authorize(t, p)
		if v, e := f.ReadPreview(p.ID, 1); e != nil || find(v.DataChanges, "output", "out/notes.txt", "") == nil {
			t.Error(name, "not listed", e)
		}
		if res, e := f.Run(req); e != nil || res.Differences != tc.differs || (res.Status == "succeeded") != (tc.differs == "") {
			t.Error(name, res, e)
		}
	}
}

// A base that declares a model and has no report that can be compared leaves the
// estimate of a run unchecked. That is not the same as having no model.
func TestReplaceUnreadableReport(t *testing.T) {
	t.Parallel()
	const program, model, checks = "scripts/pipeline.py", "model.json", "audit.json"
	const vcov = "\"cluster_app\": {\n        \"inference\": {\n          \"se_type\":"
	named := strings.TrimSuffix(vcov, `"se_type":`)
	// says is what the proposal is refused with. A report is only read later.
	for name, tc := range map[string]struct{ file, old, new, says string }{
		"size as text":     {program, `n=len(frame), inference`, `n=str(len(frame)), inference`, ""},
		"other case":       {program, `term="x",`, `term="x", Term="z",`, ""},
		"no such output":   {model, `"out/model.json"`, `"out/other.json"`, ""},
		"readable":         {model, `"output"`, `"note": "x", "output"`, ""},
		"checks":           {checks, `"frame": {`, `"note": "x", "frame": {`, ""},
		"output twice":     {model, `"output"`, `"Output": "out/frame.csv", "output"`, "$.output"},
		"no output":        {model, `"output": "out/model.json",`, ``, "$.output"},
		"no schema":        {model, `"schema": "ariadne.model-decl/v1",`, ``, "$.schema"},
		"stage as text":    {model, `"stage": {`, `"stage": "0", "was": {`, "stage"},
		"stage null":       {model, `"stage": {`, `"stage": null, "was": {`, "$.stage"},
		"frame as list":    {checks, `"frame": {`, `"frame": [], "was": {`, "frame"},
		"frame named":      {checks, `"frame": {`, `"Frame": {`, "應為 $.frame"},
		"time as text":     {checks, `"time": {`, `"time": "2025", "was": {`, "time"},
		"no candidates":    {checks, `"candidates": {`, `"candidates": null, "was": {`, "$.candidates"},
		"flag, other case": {model, vcov, named + `"SE_TYPE": "iid", "was":`, "$.flags.--vcov.cluster_app: $.inference.SE_TYPE"},
		"flag in two":      {model, vcov, named + `"SE_TYPE": "iid", "se_type":`, "$.flags.--vcov.cluster_app: $.inference.SE_TYPE"},
		"flag as number":   {model, vcov, named + `"se_type": 1, "was":`, "$.flags.--vcov.cluster_app: "},
		"flag null":        {model, vcov, named + `"se_type": null, "was":`, "$.flags.--vcov.cluster_app: $.inference.se_type"},
		"checks schema":    {checks, `"schema": "ariadne.audit/v1",`, ``, "$.schema"},
	} {
		t.Run(name, func(t *testing.T) {
			f := modelled(t, func(manifest string) {
				old := string(read(t, filepath.Join(filepath.Dir(manifest), tc.file)))
				if strings.Count(old, tc.old) != 1 {
					t.Fatal("fixture mismatch")
				}
				role := map[bool]string{true: "script", false: "support"}[tc.file == program]
				register(t, manifest, tc.file, role, []byte(strings.Replace(old, tc.old, tc.new, 1)))
			})
			next := recell(t, f.original(t, notices), "notice", map[string]map[string]string{"n0001": {"label": "0"}, "n0002": {"label": "1"}})
			in := f.input("report", f.put(t, notices, f.output("one"), next))
			if tc.says != "" {
				f.refuses(t, in, ErrInvalid, tc.says)
				return
			}
			if name == "readable" || name == "checks" {
				if v, e := f.Preview(f.propose(t, in).ID); e != nil || !v.InScope || v.Note != "" {
					t.Fatal(v, e)
				}
				return
			}
			v := f.failsPreview(t, in)
			if v.Status != "failed" || v.ExitCode != -1 || v.Note != "" || !strings.Contains(v.Error, "不能核对估计") {
				t.Fatal(v.Status, v.ExitCode, v.Note, v.Error)
			}
		})
	}
}
func (f *inputFixture) allowStudy(t *testing.T, p *Proposal) {
	t.Helper()
	o := f.object(t, p)
	x, e := policy.Current(f.Jobs(), f.study)
	must(t, e)
	version := x.Version
	x.Study, x.Synthetic, x.Grants = f.study.ID, jobs.KindOf(f.study.Synthetic), []policy.Grant{grant("view", "preview", o), grant("execute", "run_derived", o)}
	must(t, policy.Publish(f.Jobs(), x, true, version))
}

// The comparison after a run also covers what the archive says it read.
func TestReplaceDriftEvidence(t *testing.T) {
	t.Parallel()
	f := inputs(t, nil)
	in := f.input("drift", f.pair(t, units, 2, f.newUnits(t))...)
	p := f.propose(t, in)
	res := f.execute(t, f.authorize(t, p), 0)
	v, e := baseline.OpenVerified(filepath.Join(f.runs, res.Run))
	must(t, e)
	defer v.Close()
	compare := func() string {
		q, b, e := f.checked(p.ID)
		must(t, e)
		diff := map[string]bool{}
		must(t, f.driftInputs(v, q, b, 0, diff))
		return strings.Join(sorted(diff), ",")
	}
	if got := compare(); got != "" {
		t.Fatal(got)
	}
	files, steps := slices.Clone(v.Record.Files), v.Manifest.Steps
	for i, x := range files {
		if x.Path == units {
			v.Record.Files[i].SHA256 = sum([]byte("other"))
		}
		if x.Path == comments {
			v.Record.Files[i].Role = "support"
		}
	}
	v.Record.Files = append(v.Record.Files, baseline.FileRecord{Snapshot: baseline.Snapshot{Path: "extra.py"}})
	v.Manifest.Steps = nil
	if got := compare(); got != comments+","+units+",extra.py,steps" {
		t.Fatal(got)
	}
	v.Record.Files, v.Manifest.Steps = files, steps
}

// Only what has run can differ from the preview.
func TestReplaceNotRun(t *testing.T) {
	t.Parallel()
	f := modelled(t, nil)
	next := recell(t, f.original(t, notices), "notice", map[string]map[string]string{"n0001": {"label": "0"}, "n0002": {"label": "1"}})
	p := f.propose(t, f.input("later", f.put(t, notices, f.output("one"), next)))
	req := f.authorize(t, p)
	res := f.execute(t, req, 0)
	v, e := baseline.OpenVerified(filepath.Join(f.runs, res.Run))
	must(t, e)
	defer v.Close()
	x, b, e := f.checked(p.ID)
	must(t, e)
	prev, e := f.ReadPreview(p.ID, 1)
	must(t, e)
	var bound Binding
	bound.Preview.Version, bound.Preview.SHA256 = 1, hash(encode(prev))
	missed := func() string {
		keys, e := f.missed(bound, v, x, b)
		must(t, e)
		return strings.Join(keys, ",")
	}
	v.Record.Status = "failed"
	if got := missed(); got != "" {
		t.Fatal(got)
	}
	lost := slices.Clone(v.Record.Outputs)
	for i := range v.Record.Outputs {
		v.Record.Outputs[i].Error = "gone"
	}
	if got := missed(); got != "outputs/out/membership.csv,outputs/out/product_month.csv,outputs/out/sample.csv" {
		t.Error(got)
	}
	v.Record.Outputs = lost
	// The report belongs to a second step.
	second := v.Manifest.Steps[0]
	second.Outputs = []string{"out/model.json"}
	v.Manifest.Steps[0].Outputs = slices.DeleteFunc(slices.Clone(v.Manifest.Steps[0].Outputs), func(p string) bool { return p == "out/model.json" })
	v.Manifest.Steps = append(v.Manifest.Steps, second)
	for _, steps := range [][]baseline.StepRecord{v.Record.Steps, append(slices.Clone(v.Record.Steps), baseline.StepRecord{})} {
		v.Record.Steps = steps
		if _, e = reported(v); !errors.Is(e, errNotRun) {
			t.Error(len(steps), e)
		}
		if got := missed(); got != "steps" {
			t.Error(got)
		}
	}
	v.Record.Steps = append(v.Record.Steps[:1], v.Record.Steps[0])
	if r, e := reported(v); e != nil || r.Term != "x" {
		t.Error("a report that is there", r, e)
	}
	// Something wrote to a file before the first program could start.
	v.Record.Steps = []baseline.StepRecord{{Before: []baseline.Change{{Path: notices}}}}
	if got := missed(); got != notices {
		t.Error(got)
	}
	v.Record.Steps = []baseline.StepRecord{{}}
	if got := missed(); got != "" {
		t.Error(got)
	}
}

func TestReplaceInterrupted(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind, stage, outcome string
		starts               int
	}{
		{"propose", "replace-kept", "", 0},
		{"preview", "source-writing", "succeeded", 1},
		{"preview", "registered", "abandoned", 0},
		{"preview", "issued", "abandoned", 0},
		{"preview", "http-manifest", "unverified", 0},
		{"preview", "http-preview-json", "unverified", 1},
		{"preview", "http-marker-renamed", "succeeded", 1},
		{"preview", "receipt", "succeeded", 1},
		{"run", "source-writing", "succeeded", 1},
		{"run", "registered", "abandoned", 0},
		{"run", "issued", "abandoned", 0},
		{"run", "started", "unverified", 0},
		{"run", "published", "succeeded", 1},
		{"run", "receipt", "succeeded", 1},
	} {
		t.Run(tc.kind+" "+tc.stage, func(t *testing.T) {
			t.Parallel()
			mark := filepath.Join(t.TempDir(), "starts")
			f := inputs(t, func(src string) {
				patch(t, src, "scripts/pipeline.py", "\nimport clean\n", fmt.Sprintf("\nimport clean\nwith open(%q, 'a') as mark: mark.write('preview\\n' if '--preview' in sys.argv else 'run\\n')\n", mark))
			})
			must(t, os.Remove(mark)) // the base itself
			in := f.input("again-p", f.pair(t, units, 2, f.newUnits(t))...)
			if tc.kind == "propose" {
				f.interrupt = stopAt(tc.stage)
				if _, e := f.Propose(in); !errors.Is(e, errStopped) {
					t.Fatal("not interrupted", e)
				}
				f.reopen(t)
				if got, e := f.Proposals(); e != nil || len(got) != 0 {
					t.Fatal("half a proposal", got, e)
				}
				p := f.propose(t, in)
				if got, e := f.Proposals(); e != nil || len(got) != 1 {
					t.Fatal(got, e)
				}
				f.execute(t, f.authorize(t, p), 0)
				return
			}
			p := f.propose(t, in)
			var want []string
			send := func() (*Result, error) { _, e := f.PreviewRequest("again", p.ID); return nil, e }
			uses := func() int { return 0 }
			if tc.kind == "run" {
				req := f.authorize(t, p)
				req.RequestID = "again"
				want = []string{"preview"}
				send = func() (*Result, error) { return f.Run(req) }
				uses = func() int {
					got, e := list(f.Dispatcher.work, Binding{Authorization: req.Authorization}.uses())
					must(t, e)
					return len(got)
				}
			}
			if tc.starts > 0 {
				want = append(want, tc.kind)
			}
			f.interrupt = stopAt(tc.stage)
			if _, e := send(); !errors.Is(e, errStopped) {
				t.Fatal("not interrupted", e)
			}
			f.reopen(t)
			// A recovery without the source still settles what was started.
			f.Inputs = nil
			must(t, f.Jobs().Recover())
			f.Inputs = f.shelf
			results := make(chan error, 2)
			for range 2 {
				go func() { _, e := send(); results <- e }()
			}
			for range 2 {
				if e := <-results; (tc.outcome == "succeeded") != (e == nil) && tc.kind == "preview" {
					t.Error(e)
				}
			}
			raw, e := os.ReadFile(mark)
			if e != nil && !os.IsNotExist(e) {
				t.Fatal(e)
			}
			if got := strings.Fields(string(raw)); !slices.Equal(got, want) {
				t.Fatalf("starts=%v want %v", got, want)
			}
			j, e := f.Jobs().Get(jobs.ID("again"))
			must(t, e)
			state := j.Outcome
			if j.Exec == "unverified" {
				state = j.Exec
			}
			if state != tc.outcome {
				t.Fatal(j.Exec, j.Outcome)
			}
			if tc.kind == "run" && uses() > 1 || tc.outcome == "succeeded" && tc.kind == "run" && uses() != 1 {
				t.Fatal("uses", uses())
			}
		})
	}
}

// Every other way to use a proposal either refuses one with replaced inputs or
// keeps it apart from the rest.
func TestReplaceElsewhere(t *testing.T) {
	t.Parallel()
	f := inputs(t, nil)
	b, e := f.Dispatcher.base(f.base)
	must(t, e)
	next := recell(t, f.original(t, comments), "comment_id", map[string]map[string]string{"c00650": {"label": "0"}})
	p := f.propose(t, f.input("data", f.put(t, comments, f.output("one"), next)))
	third := recell(t, f.original(t, comments), "comment_id", map[string]map[string]string{"c00650": {"label": "0"}, "c00638": {"label": "0"}})
	q := f.propose(t, f.input("other", f.put(t, comments, f.output("two"), third)))
	lever := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"}))

	opt := RunOptions{Deterministic: true, Random: "none"}
	send := func(p *Proposal, name, from string) (*Result, error) {
		t.Helper()
		v, e := f.Preview(p.ID)
		must(t, e)
		a, e := f.Authorize("tester", name, []Item{{Proposal: p.ID, Version: v.Version}}, 3)
		must(t, e)
		x := opt
		x.ReuseFrom = from
		return f.RunWithOptions(Request{Proposal: p.ID, Authorization: a.ID, RequestID: name, RequestedBy: "tester"}, x)
	}
	conditions := map[string]bool{}
	var runs []*Result
	for i, p := range []*Proposal{p, q, lever} {
		r, e := send(p, fmt.Sprint("first-", i), "")
		must(t, e)
		if r.Status != "succeeded" {
			t.Fatal(r)
		}
		runs = append(runs, r)
		p, _, e := f.checked(p.ID)
		must(t, e)
		c, e := f.conditions(p, b, opt)
		must(t, e)
		conditions[c.Inputs+c.Command] = true
	}
	if len(conditions) != 3 {
		t.Error("the same conditions for other data")
	}
	if r, e := send(p, "own", ""); !errors.Is(e, jobs.ErrDuplicate) || r.Run != runs[0].Run {
		t.Error("its own run is not offered", r, e)
	}
	for i, from := range []string{"first-1", "first-2"} {
		if r, e := send(p, fmt.Sprint("claimed-", i), jobs.ID(from)); !errors.Is(e, ErrConflict) {
			t.Error("reused another result", r, e)
		}
	}
	if _, e = f.Adopt(p.ID, runs[0].Run, "tester"); !errors.Is(e, ErrScope) {
		t.Error("adopted", e)
	}
	cell := input(f.base, "cell", "", Change{})
	cell.RequestID, cell.Changes, cell.Parents = "cell", nil, []string{p.ID, lever.ID}
	if _, e = f.Propose(cell); !errors.Is(e, ErrScope) {
		t.Error("a cell without the data of its parent", e)
	}
	// A sweep on the result starts from the new data and turns only its lever.
	s, e := f.CreateSweep(runs[0].Run, "restore", "unit")
	must(t, e)
	for _, entry := range s.Entries {
		x, e := f.Proposal(entry.Proposal)
		must(t, e)
		if x.Replace != nil || x.Base.Run != runs[0].Run {
			t.Fatal(string(encode(x)))
		}
	}
	d, e := f.Dispatcher.base(runs[0].Run)
	must(t, e)
	if string(d.files[comments]) != string(next) || d.decl.Branch.ID != p.ID || *d.decl.Branch.Parent != "base" {
		t.Error(d.decl.Branch)
	}
	// An ordinary proposal on the result does not repeat the replacement.
	x := input(runs[0].Run, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"})
	w := f.propose(t, x)
	m, files, e := d.derive(w)
	must(t, e)
	if m.Derivation.Replace != nil || string(files[comments]) != string(next) {
		t.Error("replacement repeated")
	}
	if out, e := f.contrast(t, runs[0].Run); e != nil {
		t.Errorf("contrast: %s %v", out, e)
	} else {
		t.Logf("contrast: %.600s", out)
	}
}

// Fields that only replaced inputs have never show up elsewhere.
func TestReplaceAbsent(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	in := input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"})
	in.Replace = []Replace{}
	p := f.propose(t, in)
	v, e := f.Preview(p.ID)
	must(t, e)
	b, e := f.Dispatcher.base(f.base)
	must(t, e)
	m, _, e := b.derive(p)
	must(t, e)
	for name, x := range map[string]any{"proposal": p, "preview": v, "manifest": m} {
		var fields map[string]any
		must(t, json.Unmarshal(encode(x), &fields))
		if d, ok := fields["derivation"].(map[string]any); ok {
			fields = d
		}
		for _, key := range []string{"replace", "data_changes", "note"} {
			if _, ok := fields[key]; ok {
				t.Errorf("%s has %s", name, key)
			}
		}
	}
	if !maps.Equal(v.Counts, map[string]int{"entered": v.Counts["entered"], "left": 0, "relabeled": v.Counts["relabeled"], "reweighted": 0}) {
		t.Error(v.Counts)
	}
	if want := b.reaches(); !reflect.DeepEqual(b.reachedBy(p, nil), want) {
		t.Error(want)
	}
}

// A declared exception names a record. Without it the result could not be read.
func TestReplaceException(t *testing.T) {
	t.Parallel()
	f := inputs(t, nil)
	p, b, e := f.checked(f.propose(t, f.input("exception", f.pair(t, units, 2, f.newUnits(t))...)).ID)
	must(t, e)
	b.decl.Exceptions = []lineage.Exception{{Key: "c00650"}}
	for _, gone := range []bool{false, true} {
		data := maps.Clone(b.data)
		data["membership"] = maps.Clone(b.data["membership"])
		if gone {
			delete(data["membership"], "c00650")
		}
		v := &Preview{Status: "succeeded", InScope: true}
		must(t, f.confine(p, b, ".", nil, data, v))
		if v.InScope == gone || (v.Status == "failed") != gone || strings.Contains(v.Error, "c00650") != gone {
			t.Error(gone, v.Status, v.Error)
		}
	}
}
