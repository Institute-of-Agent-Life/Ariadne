package branch

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const (
	units    = "data/units.csv"
	comments = "data/comments.csv"
	side     = "data/measurement.json"
	cleaner  = "scripts/clean.py"
)

// shelf is a synthetic InputSource. A test changes an entry to see who notices.
type shelf map[string]*stored
type stored struct {
	data  []byte
	sha   string
	study refs.Study
	err   error
}

func (s shelf) Open(x Source) ([]byte, string, refs.Study, error) {
	v := s[canonical(x)]
	if v == nil {
		return nil, "", refs.Study{}, os.ErrNotExist
	}
	return v.data, v.sha, v.study, v.err
}

type inputFixture struct {
	*fixture
	shelf shelf
	study refs.Study
}

func (f *inputFixture) reopen(t *testing.T) {
	t.Helper()
	f.fixture.reopen(t)
	f.Inputs = f.shelf
}

func measured(study string, version int) *refs.Ref {
	return &refs.Ref{Study: refs.Study{ID: study, Synthetic: true}, Kind: "measurement", ID: "m1", Version: version, SHA256: strings.Repeat(strconv.Itoa(version), 64)}
}
func describe(ref *refs.Ref, csv []byte) []byte {
	return encode(map[string]any{"study": ref.Study, "measurement": ref, "csv_sha256": sum(csv)})
}

// register adds a file to the manifest of the synthetic study.
func register(t *testing.T, manifest, name, role string, data []byte) {
	t.Helper()
	root := filepath.Dir(manifest)
	must(t, os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0700))
	must(t, os.WriteFile(filepath.Join(root, name), data, 0600))
	var m map[string]any
	must(t, json.Unmarshal(read(t, manifest), &m))
	files := slices.DeleteFunc(m["files"].([]any), func(x any) bool { return x.(map[string]any)["path"] == name })
	m["files"] = append(files, map[string]any{"path": name, "role": role, "sha256": sum(data)})
	save(t, manifest, m)
}

// inputs is t01 with a covariate table that comes from a measurement.
func inputs(t *testing.T, edit func(src string)) *inputFixture {
	t.Helper()
	f := setup(t, "t01", "base", func(src string) {
		manifest := filepath.Join(src, "t01/base.manifest.json")
		register(t, manifest, side, "input", describe(measured("t01", 1), read(t, filepath.Join(src, "t01", units))))
		if edit != nil {
			edit(src)
		}
	})
	x := &inputFixture{f, shelf{}, refs.Study{ID: "t01", Synthetic: true}}
	x.Inputs = x.shelf
	return x
}

// put stores content and returns the item that replaces a file with it.
func (f *inputFixture) put(t *testing.T, name string, source Source, data []byte) Replace {
	t.Helper()
	role := "input"
	if source.Script != nil {
		role = "script"
	}
	f.shelf[canonical(source)] = &stored{data, sum(data), f.study, nil}
	return Replace{Path: name, Role: role, Old: sum([]byte(f.original(t, name))), Source: source, SHA256: sum(data)}
}
func (f *inputFixture) output(run string) Source {
	return Source{Output: &Archived{Run: refs.Ref{Study: f.study, Kind: "run", ID: run, SHA256: strings.Repeat("a", 64)}, Path: "out/table.csv"}}
}

// pair replaces the measured table and its description.
func (f *inputFixture) pair(t *testing.T, table string, version int, data []byte) []Replace {
	t.Helper()
	ref := measured(f.study.ID, version)
	return []Replace{
		f.put(t, side, Source{Measurement: ref, File: "sidecar"}, describe(ref, data)),
		f.put(t, table, Source{Measurement: ref, File: "csv"}, data),
	}
}
func (f *inputFixture) input(request string, list ...Replace) Input {
	in := input(f.base, scopeInputs, "", Change{})
	in.RequestID, in.Changes, in.Replace = request, nil, list
	return in
}

// recell changes cells of a table by row key and column.
func recell(t *testing.T, raw, key string, cells map[string]map[string]string) []byte {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	header := strings.Split(lines[0], ",")
	at := slices.Index(header, key)
	done := 0
	for i, line := range lines[1:] {
		row := strings.Split(line, ",")
		for column, value := range cells[row[at]] {
			row[slices.Index(header, column)] = value
			done++
		}
		lines[i+1] = strings.Join(row, ",")
	}
	if done == 0 {
		t.Fatal("fixture mismatch")
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}
func (f *inputFixture) newUnits(t *testing.T) []byte {
	t.Helper()
	return recell(t, f.original(t, units), "unit", map[string]map[string]string{focus: {"y": "61.5"}, "01-2025-06": {"y": "70.25"}})
}

// modelled is t04, whose runs also write a model report.
func modelled(t *testing.T, edit func(manifest string)) *inputFixture {
	return modelledBy(t, "A.manifest.json", edit)
}
func modelledBy(t *testing.T, name string, edit func(manifest string)) *inputFixture {
	t.Helper()
	tmp := t.TempDir()
	f := &fixture{runs: filepath.Join(tmp, "runs"), work: filepath.Join(tmp, "work")}
	manifest := filepath.Join(tmp, "src", name)
	must(t, os.CopyFS(filepath.Dir(manifest), os.DirFS("../../examples/p06-app")))
	register(t, manifest, side, "input", describe(measured("t04", 1), read(t, filepath.Join(tmp, "src", panel))))
	if edit != nil {
		edit(manifest)
	}
	f.base = archived(t, manifest, f.runs)
	must(t, os.Mkdir(f.work, 0700))
	var e error
	f.Dispatcher, e = Open(f.runs, f.work)
	must(t, e)
	x := &inputFixture{f, shelf{}, refs.Study{ID: "t04", Synthetic: true}}
	t.Cleanup(func() { x.Close() })
	x.Inputs = x.shelf
	return x
}

// archived runs a manifest as a base. New data need not match its reference.
func archived(t *testing.T, manifest, runs string) string {
	t.Helper()
	line, _, e := baseline.Run(manifest, runs)
	must(t, e)
	id := strings.Fields(line)[1]
	v, e := baseline.OpenVerified(filepath.Join(runs, id))
	must(t, e)
	defer v.Close()
	if v.Record.Status != "succeeded" {
		t.Fatal(line, v.Record.Errors, v.Record.Refusal)
	}
	return id
}

// differing compares the three tables of two runs cell by cell, without the code
// under test.
func differing(t *testing.T, a, b string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for level, name := range map[string]string{"membership": "membership.csv", "unit": "product_month.csv", "sample": "sample.csv"} {
		var side [2]map[string]map[string]string
		for i, run := range []string{a, b} {
			side[i] = map[string]map[string]string{}
			rows, e := csv.NewReader(bytes.NewReader(read(t, filepath.Join(run, "outputs/out", name)))).ReadAll()
			must(t, e)
			for _, row := range rows[1:] {
				side[i][row[0]] = map[string]string{}
				for j, cell := range row {
					side[i][row[0]][rows[0][j]] = "=" + cell
				}
			}
		}
		for i := range side {
			for key, row := range side[i] {
				for column := range row {
					if x, y := side[0][key][column], side[1][key][column]; x != y {
						out[strings.Join([]string{level, key, column, x, y}, "|")] = true
					}
				}
			}
		}
	}
	return out
}
func listed(changes []DataChange) map[string]bool {
	out := map[string]bool{}
	cell := func(s *string) string {
		if s == nil {
			return ""
		}
		return "=" + *s
	}
	for _, c := range changes {
		for _, f := range c.Fields {
			out[strings.Join([]string{c.Level, c.Key, f.Column, cell(f.Old), cell(f.New)}, "|")] = true
		}
	}
	return out
}
func find(changes []DataChange, level, file, key string) *DataChange {
	for i, c := range changes {
		if c.Level == level && (file == "" || c.File == file) && c.Key == key {
			return &changes[i]
		}
	}
	return nil
}

const (
	panel   = "data/panel.csv"
	notices = "data/notices.csv"
)

// The measured table and the notices change together: values, a unit that leaves
// the sample, and a notice of each kind.
func TestReplaceRun(t *testing.T) {
	t.Parallel()
	f := modelled(t, nil)
	src := filepath.Join(t.TempDir(), "src")
	must(t, os.CopyFS(src, os.DirFS("../../examples/p06-app")))
	newPanel := recell(t, f.original(t, panel), "unit", map[string]map[string]string{"a01-2025-01": {"y": "19.5"}, "a02-2025-03": {"y": ""}})
	lines := strings.Split(strings.TrimSuffix(f.original(t, notices), "\n"), "\n")
	cells := strings.Split(lines[1], ",")
	fresh := slices.Clone(cells)
	fresh[0], fresh[2], fresh[3] = "n9999", "9999", "另一条合成通报"
	moved := strings.Split(lines[len(lines)-1], ",")
	gone := strings.Split(lines[2], ",")[0]
	moved[1] = cells[1]
	lines[len(lines)-1] = strings.Join(moved, ",")
	newNotices := []byte(strings.Join(append(slices.Delete(lines, 2, 3), strings.Join(fresh, ",")), "\n") + "\n")

	list := append(f.pair(t, panel, 2, newPanel), f.put(t, notices, f.output("run-1"), newNotices))
	p := f.propose(t, f.input("fresh", list...))
	if p.Code != nil || len(p.Changes) != 1 || p.Changes[0].Lever != "inputs" || p.Changes[0].Old == p.Changes[0].New {
		t.Fatal(string(encode(p)))
	}
	v, e := f.PreviewRequest("look", p.ID)
	must(t, e)
	if v.Status != "succeeded" || !v.InScope || len(v.Outside) != 0 || v.Note != "" {
		t.Fatal(v.Status, v.Error, v.Outside, v.Note)
	}
	for _, r := range p.Replace {
		if c := find(v.DataChanges, "file", r.Path, ""); c == nil || c.Old != r.Old || c.New != r.SHA256 {
			t.Error("file not listed", r.Path)
		}
	}
	for key, want := range map[string]string{"n9999": "added", gone: "removed", moved[0]: "moved"} {
		if c := find(v.DataChanges, "membership", "out/membership.csv", key); c == nil || c.Change != want {
			t.Errorf("%s: %+v, want %s", key, c, want)
		}
	}
	if c := find(v.DataChanges, "input", panel, "a02-2025-03"); c == nil || !slices.Equal(c.Columns, []string{"y"}) || c.Fields != nil {
		t.Errorf("%+v", c)
	}
	if c := find(v.DataChanges, "input", notices, moved[0]); c == nil || !slices.Equal(c.Columns, []string{"unit"}) {
		t.Errorf("%+v", c)
	}
	if !slices.Equal(v.Sample.Removed, []string{"a02-2025-03"}) || find(v.DataChanges, "rows", "out/sample.csv", "") == nil {
		t.Error(v.Sample)
	}
	if strings.Contains(string(encode(v)), "另一条合成通报") {
		t.Error("the preview holds raw text")
	}

	a, e := f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: v.Version}}, 1)
	must(t, e)
	res := f.execute(t, Request{Proposal: p.ID, Authorization: a.ID, RequestID: "formal", RequestedBy: "tester"}, 0)

	// The same data in a study of its own gives the same tables and estimate.
	must(t, os.WriteFile(filepath.Join(src, panel), newPanel, 0600))
	must(t, os.WriteFile(filepath.Join(src, notices), newNotices, 0600))
	manifest := filepath.Join(src, "A.manifest.json")
	for _, name := range []string{panel, notices} {
		register(t, manifest, name, "input", read(t, filepath.Join(src, name)))
	}
	runs := t.TempDir()
	alone := filepath.Join(runs, archived(t, manifest, runs))
	run := filepath.Join(f.runs, res.Run)
	if x := differing(t, alone, run); len(x) != 0 {
		t.Fatal("not the new data", x)
	}
	want := differing(t, filepath.Join(f.runs, f.base), alone)
	if got := listed(v.DataChanges); !maps.Equal(got, want) {
		for x := range want {
			if !got[x] {
				t.Error("not listed", x)
			}
		}
		for x := range got {
			if !want[x] {
				t.Error("does not differ", x)
			}
		}
	}
	value := func(dir string) string {
		c, e := lineage.Open(dir).Coefficient()
		must(t, e)
		return fmt.Sprint(c.Estimate, c.SE, c.N)
	}
	if value(run) != value(alone) || value(run) == value(filepath.Join(f.runs, f.base)) {
		t.Fatal(value(run), value(alone))
	}
	archive, e := baseline.OpenVerified(run)
	must(t, e)
	defer archive.Close()
	if x := archive.Record.Derivation; len(x.Replace) != 3 || !reflect.DeepEqual(x.Replace, p.replaced()) || !reflect.DeepEqual(x.Changes, p.Changes) {
		t.Fatalf("%+v", x)
	}
	if !lineage.Open(run).Eligibility.OK() {
		t.Fatal("lineage")
	}
	// The result is a base like any other.
	if _, e = f.Dispatcher.base(res.Run); e != nil {
		t.Fatal(e)
	}
	// A repeated request returns the record even without the source.
	f.Inputs = nil
	again, e := f.Propose(f.input("fresh", list...))
	must(t, e)
	if again.ContentSHA256 != p.ContentSHA256 {
		t.Fatal(again)
	}
	if old, e := f.PreviewRequest("look", p.ID); e != nil || !reflect.DeepEqual(old, v) {
		t.Fatal(old, e)
	}
	if old, e := f.Run(Request{Proposal: p.ID, Authorization: a.ID, RequestID: "formal", RequestedBy: "tester"}); e != nil || *old != *res {
		t.Fatal(old, e)
	}
}

// Nothing that is refused may leave a proposal or a permission behind.
func (f *inputFixture) refuses(t *testing.T, in Input, want error, says string) {
	t.Helper()
	_, e := f.Propose(in)
	if !errors.Is(e, want) || !strings.Contains(e.Error(), says) {
		t.Errorf("got %v, want %v with %q", e, want, says)
	}
	if got, e := list(f.Dispatcher.work, "proposals"); e != nil || len(got) > 0 {
		t.Error("on record", got, e)
	}
}

func TestReplaceRefused(t *testing.T) {
	t.Parallel()
	f := inputs(t, nil)
	data := f.newUnits(t)
	next := recell(t, f.original(t, comments), "comment_id", map[string]map[string]string{"c00650": {"label": "0"}, "c00638": {"label": "0"}})
	single := func(edit func(*Replace)) Input {
		r := f.put(t, comments, f.output("one"), next)
		edit(&r)
		return f.input("one", r)
	}
	both := func(edit func(list []Replace)) Input {
		list := f.pair(t, units, 2, data)
		edit(list)
		return f.input("both", list...)
	}
	keep := func(*Replace) {}
	for _, tc := range []struct {
		name string
		in   func() Input
		want error
		says string
	}{
		{"content under another digest", func() Input {
			in := single(keep)
			f.shelf[canonical(in.Replace[0].Source)].data = append(slices.Clone(next), '\n')
			return in
		}, ErrStale, "摘要"},
		{"reference under another digest", func() Input {
			in := single(keep)
			f.shelf[canonical(in.Replace[0].Source)].sha = sum(data)
			return in
		}, ErrStale, "摘要"},
		{"source out of reach", func() Input {
			in := single(keep)
			f.shelf[canonical(in.Replace[0].Source)].err = fs.ErrPermission
			return in
		}, fs.ErrPermission, comments},
		{"content of another study", func() Input {
			in := single(keep)
			f.shelf[canonical(in.Replace[0].Source)].study.ID = "t02"
			return in
		}, ErrScope, "其他研究"},
		{"real content in a synthetic study", func() Input {
			in := single(keep)
			f.shelf[canonical(in.Replace[0].Source)].study.Synthetic = false
			return in
		}, ErrScope, "其他研究"},
		{"reference to another study", func() Input {
			return single(func(r *Replace) { r.Source.Output.Run.Study.ID = "t02" })
		}, ErrScope, "来源"},
		{"reference of another kind", func() Input {
			return single(func(r *Replace) { r.Source.Output.Run.Kind = "measurement" })
		}, ErrScope, "来源"},
		{"unlisted", func() Input { return single(func(r *Replace) { r.Path = "data/other.csv" }) }, ErrScope, "基准清单没有"},
		{"dotted path", func() Input { return single(func(r *Replace) { r.Path = "./" + comments }) }, ErrScope, "基准清单没有"},
		{"doubled slash", func() Input { return single(func(r *Replace) { r.Path = "data//comments.csv" }) }, ErrScope, "基准清单没有"},
		{"detour", func() Input { return single(func(r *Replace) { r.Path = "data/../" + comments }) }, ErrScope, "基准清单没有"},
		{"other case", func() Input { return single(func(r *Replace) { r.Path = "Data/comments.CSV" }) }, ErrScope, "基准清单没有"},
		{"as evidence", func() Input { return single(func(r *Replace) { r.Path = "evidence/files/" + comments }) }, ErrScope, "基准清单没有"},
		{"other role", func() Input { return single(func(r *Replace) { r.Role = "support" }) }, ErrScope, "来源"},
		{"unknown role", func() Input { return single(func(r *Replace) { r.Role = "data" }) }, ErrScope, "来源"},
		{"data as a script", func() Input {
			return single(func(r *Replace) { r.Role, r.Source = "script", Source{Script: &ScriptSource{Upload: r.SHA256}} })
		}, ErrScope, "来源"},
		{"other original", func() Input { return single(func(r *Replace) { r.Old = sum(data) }) }, ErrStale, "原摘要"},
		{"no change", func() Input {
			return f.input("same", f.put(t, comments, f.output("same"), []byte(f.original(t, comments))))
		}, ErrScope, "来源"},
		{"two sources", func() Input {
			return single(func(r *Replace) { r.Source.Script = &ScriptSource{Upload: r.SHA256} })
		}, ErrScope, "来源"},
		{"no source", func() Input { return single(func(r *Replace) { r.Source = Source{} }) }, ErrScope, "来源"},
		{"output outside the run", func() Input { return single(func(r *Replace) { r.Source.Output.Path = "../run.json" }) }, ErrScope, "来源"},
		{"twice", func() Input {
			in := single(keep)
			in.Replace = append(in.Replace, in.Replace[0])
			return in
		}, ErrScope, "重复"},
		{"twice in another case", func() Input {
			in := single(keep)
			r := in.Replace[0]
			r.Path = "DATA/comments.csv"
			in.Replace = append(in.Replace, r)
			return in
		}, ErrScope, "基准清单没有"},
		{"with a lever", func() Input {
			in := single(keep)
			in.Changes = []Change{{Lever: "dedupe", Old: "text", New: "all"}}
			return in
		}, ErrScope, "杠杆"},
		{"with a lever besides", func() Input {
			in := single(keep)
			b, e := f.Dispatcher.base(f.base)
			must(t, e)
			in.Changes = append(b.exchanged(in.Replace), Change{Lever: "dedupe", Old: "text", New: "all"})
			return in
		}, ErrScope, "杠杆"},
		{"in another scope", func() Input {
			in := single(keep)
			in.Scope, in.Changes = "batch", []Change{{Lever: "dedupe", Old: "text", New: "all"}}
			return in
		}, ErrScope, ""},
		{"with changed code", func() Input {
			in := single(keep)
			code := f.change(t, map[string]string{cleaner: f.original(t, cleaner) + "\n"})
			in.Code = &code
			return in
		}, ErrScope, ""},
		{"nothing", func() Input { return f.input("none") }, ErrScope, ""},
		{"with parents", func() Input {
			in := single(keep)
			in.Parents = []string{"a", "b"}
			return in
		}, ErrScope, ""},
		{"table alone", func() Input { return f.input("table", f.pair(t, units, 2, data)[1]) }, ErrScope, "成对"},
		{"table alone from a run", func() Input { return f.input("table", f.put(t, units, f.output("one"), data)) }, ErrScope, "成对"},
		{"description alone", func() Input { return f.input("side", f.pair(t, units, 2, data)[0]) }, ErrScope, "成对"},
		{"another measurement", func() Input {
			in := both(func([]Replace) {})
			in.Replace[1] = f.pair(t, units, 3, data)[1]
			return in
		}, ErrScope, "同一测量"},
		{"description of another table", func() Input {
			in := both(func([]Replace) {})
			in.Replace[0] = f.put(t, side, in.Replace[0].Source, describe(measured("t01", 2), next))
			return in
		}, ErrStale, "说明"},
		{"description of another measurement", func() Input {
			in := both(func([]Replace) {})
			in.Replace[0] = f.put(t, side, in.Replace[0].Source, describe(measured("t01", 3), data))
			return in
		}, ErrStale, "说明"},
		{"description of another study", func() Input {
			in := both(func([]Replace) {})
			raw := encode(map[string]any{"study": refs.Study{ID: "t02", Synthetic: true}, "measurement": measured("t01", 2), "csv_sha256": sum(data)})
			in.Replace[0] = f.put(t, side, in.Replace[0].Source, raw)
			return in
		}, ErrStale, "说明"},
		{"description with a repeated key", func() Input {
			in := both(func([]Replace) {})
			raw := bytes.Replace(describe(measured("t01", 2), data), []byte(`{`), []byte(`{"csv_sha256":"x",`), 1)
			in.Replace[0] = f.put(t, side, in.Replace[0].Source, raw)
			return in
		}, ErrStale, "说明"},
		{"files exchanged", func() Input {
			in := both(func([]Replace) {})
			in.Replace[0].Source.File, in.Replace[1].Source.File = "csv", "sidecar"
			return in
		}, ErrStale, ""},
		{"file of no measurement", func() Input { return both(func(l []Replace) { l[1].Source.File = "json" }) }, ErrScope, "来源"},
	} {
		t.Run(tc.name, func(t *testing.T) { f.refuses(t, tc.in(), tc.want, tc.says) })
	}
	t.Run("no source wired", func(t *testing.T) {
		f.Inputs = nil
		defer func() { f.Inputs = f.shelf }()
		f.refuses(t, single(keep), ErrNotWired, "not_wired")
		if !errors.Is(ErrNotWired, ErrInvalid) {
			t.Error("unknown to the callers")
		}
	})
	// The requests differ from a good one only in what each case names.
	f.propose(t, single(keep))
	f.propose(t, both(func([]Replace) {}))
}

// A control file is refused whatever its role in the manifest says.
func TestReplaceControl(t *testing.T) {
	t.Parallel()
	typed, plain := `{"schema":"ariadne.model-decl/v1"}`, "{}"
	named := map[string][2]string{
		"model.json": {"script", plain}, "conf/Levers.json": {"input", plain}, "conf/model.JSON": {"script", plain}, "conf/manifest.json": {"script", plain},
		"conf/audit.json": {"script", plain}, "figure_spec.json": {"script", plain}, "figure_style.json": {"script", plain}, "conf/other.LINEAGE.json": {"script", plain},
		"conf/settings.json": {"script", typed}, "notes.txt": {"input", plain},
		"timing.json": {"script", plain}, "conf/Timing.JSON": {"script", plain}, "conf/window.json": {"script", plain}, "conf/other.json": {"input", plain},
	}
	f := inputs(t, func(src string) {
		for name, x := range named {
			register(t, filepath.Join(src, "t01/base.manifest.json"), name, x[0], []byte(x[1]))
		}
	})
	for name := range named {
		f.refusesReplace(t, name)
	}
	for _, name := range []string{"levers.json", "base.lineage.json", "data/batch-2025-07.csv"} {
		f.refusesReplace(t, name)
	}
	// A value of a lever can also read a file of its own.
	f = inputs(t, nil)
	b, e := f.Dispatcher.base(f.base)
	must(t, e)
	if _, e = b.replaceable(comments); e != nil {
		t.Fatal(e)
	}
	b.levers["definition"] = Lever{ID: "definition", Values: map[string]Value{"b": {File: comments}}}
	if _, e = b.replaceable(comments); !errors.Is(e, ErrScope) {
		t.Fatal("the file of a lever", e)
	}
}
func (f *inputFixture) refusesReplace(t *testing.T, name string) {
	t.Helper()
	data := []byte("unit\n1\n")
	for _, source := range []Source{f.output("one"), {Script: &ScriptSource{Upload: sum(data)}}} {
		f.refuses(t, f.input("control", f.put(t, name, source, data)), ErrScope, strconv.Quote(name))
	}
}

// A description that fits no table leaves nothing to compare a new table with.
func TestReplaceUnknownPair(t *testing.T) {
	t.Parallel()
	for name, raw := range map[string]string{"orphan": string(describe(measured("t01", 1), []byte("other"))), "unreadable": "[]"} {
		t.Run(name, func(t *testing.T) {
			f := inputs(t, func(src string) {
				register(t, filepath.Join(src, "t01/base.manifest.json"), side, "input", []byte(raw))
			})
			f.refuses(t, f.input("table", f.put(t, units, f.output("one"), f.newUnits(t))), ErrScope, "哪张表")
			next := f.amended(t, cleaner, "def clean(args):\n", "def clean(args):\n    # same\n")
			f.propose(t, f.input("script", f.put(t, cleaner, upload(next), []byte(next))))
		})
	}
}

// What belongs together follows from the digests of the base, whatever its files
// are registered as.
func TestReplaceMislabeled(t *testing.T) {
	t.Parallel()
	const extra, about = "data/extra.csv", "extra/measurement.json"
	table := "k,v\n1,2\n"
	for name, roles := range map[string][2]string{"table": {"script", "input"}, "description": {"input", "script"}, "both": {"script", "script"}} {
		t.Run(name, func(t *testing.T) {
			f := inputs(t, func(src string) {
				manifest := filepath.Join(src, "t01/base.manifest.json")
				register(t, manifest, extra, roles[0], []byte(table))
				register(t, manifest, about, roles[1], describe(measured("t01", 4), []byte(table)))
			})
			data := []byte("k,v\n1,3\n")
			for file, content := range map[string][]byte{extra: data, about: describe(measured("t01", 5), data)} {
				f.refuses(t, f.input("alone", f.put(t, file, upload(string(content)), content)), ErrScope, "")
			}
			f.propose(t, f.input("pair", f.pair(t, units, 2, f.newUnits(t))...))
		})
	}
	// Nothing says that this one is a table but its name.
	t.Run("exported table", func(t *testing.T) {
		const export = "data/comments_export.csv"
		f := inputs(t, func(src string) {
			register(t, filepath.Join(src, "t01/base.manifest.json"), export, "script", read(t, filepath.Join(src, "t01", export)))
		})
		for _, next := range []string{"comment_id\nc1\n", "import sys\nprint(len(sys.argv))\n"} {
			f.refuses(t, f.input("upload", f.put(t, export, upload(next), []byte(next))), ErrScope, "没有登记为资料或脚本")
		}
		if got, e := list(f.Dispatcher.work, "code_changes"); e == nil && len(got) > 0 {
			t.Error("a change of code is on record", got)
		}
	})
	t.Run("table of a description", func(t *testing.T) {
		const odd, notes, tabs = "data/extra.dat", "data/notes.dat", "data/tabs.tsv"
		f := inputs(t, func(src string) {
			manifest := filepath.Join(src, "t01/base.manifest.json")
			for name, data := range map[string]string{extra: table, odd: "k,v\n8,9\n", notes: "k,v\n5,6\n", "data/none.dat": "", tabs: "k\tv\n1\ta,b\n2\tc\n"} {
				register(t, manifest, name, "input", []byte(data))
			}
			register(t, manifest, about, "input", describe(measured("t01", 4), []byte(table)))
			register(t, manifest, "odd/measurement.json", "input", describe(measured("t01", 6), []byte("k,v\n8,9\n")))
			register(t, manifest, "scripts/extra.py", "script", []byte("k,v\n7,7\n"))
			register(t, manifest, "code/measurement.json", "input", describe(measured("t01", 8), []byte("k,v\n7,7\n")))
		})
		pair := func(table, about string, version int, data string) []Replace {
			ref := measured("t01", version)
			return []Replace{f.put(t, table, Source{Measurement: ref, File: "csv"}, []byte(data)), f.put(t, about, Source{Measurement: ref, File: "sidecar"}, describe(ref, []byte(data)))}
		}
		f.refuses(t, f.input("notes", f.put(t, notes, f.output("n"), []byte("k,v\n5,7\n"))), ErrScope, "没有登记为资料或脚本")
		// A script cannot have the content of a table, old or new.
		f.refuses(t, f.input("was", f.put(t, "scripts/extra.py", upload("pass\n"), []byte("pass\n"))), ErrScope, "没有登记为资料或脚本")
		code := func(data string) Replace { return f.put(t, cleaner, upload(data), []byte(data)) }
		// Nothing but its role says that the notes are data.
		for _, data := range []string{table, f.original(t, comments), "k,v\n5,6\n"} {
			f.refuses(t, f.input("code", code(data)), ErrScope, "不是脚本")
		}
		f.refuses(t, f.input("both", append(pair(extra, about, 5, "k,v\n1,3\n"), code("k,v\n1,3\n"))...), ErrScope, "不能作为脚本")
		f.propose(t, f.input("empty", code("")))
		f.execute(t, f.authorize(t, f.propose(t, f.input("pair", pair(extra, about, 5, "k,v\n1,3\n")...))), 0)
		f.propose(t, f.input("odd", pair(odd, "odd/measurement.json", 7, "k,v\n8,8\n")...))
		v, e := f.Preview(f.propose(t, f.input("tabs", f.put(t, tabs, f.output("t"), []byte("k\tv\tw\n1\ta,b\t\n")))).ID)
		must(t, e)
		if !v.InScope || find(v.DataChanges, "column", tabs, "w") == nil || find(v.DataChanges, "rows", tabs, "") == nil {
			t.Error(v.Status, v.Error, v.DataChanges)
		}
	})
	// The record of a changed script repeats it, so a table must not pass through one.
	t.Run("new table", func(t *testing.T) {
		const script = "scripts/estimate.R"
		f := modelled(t, nil)
		next := recell(t, f.original(t, notices), "notice", map[string]map[string]string{"n0001": {"label": "0"}})
		data := func(content []byte) Replace { return f.put(t, notices, f.output("one"), content) }
		code := func(content []byte) Replace { return f.put(t, script, upload(string(content)), content) }
		old := []byte(f.original(t, script))
		for name, list := range map[string][]Replace{
			"the same for both":      {data(next), code(next)},
			"was a script":           {data(old)},
			"was this script":        {data(old), code([]byte("# none\n"))},
			"was the script of both": {data([]byte(f.original(t, "scripts/pipeline.py"))), code([]byte("# none\n"))},
		} {
			f.refuses(t, f.input("t-"+sum([]byte(name))[:8], list...), ErrScope, "不能作为脚本")
		}
		if got, e := list(f.Dispatcher.work, "code_changes"); e == nil && len(got) > 0 {
			t.Error("a change of code is on record", got)
		}
		f.propose(t, f.input("apart", data(next), code(append(old, "# more\n"...))))
	})
	t.Run("declared table", func(t *testing.T) {
		f := inputs(t, func(src string) {
			register(t, filepath.Join(src, "t01/base.manifest.json"), comments, "script", read(t, filepath.Join(src, "t01", comments)))
		})
		next := recell(t, f.original(t, comments), "comment_id", map[string]map[string]string{"c00650": {"label": "0"}})
		f.refuses(t, f.input("upload", f.put(t, comments, upload(string(next)), next)), ErrScope, "没有登记为资料或脚本")
	})
}

// at does something the first time that a stage is reached.
func at(stage string, act func()) func(string) error {
	done := false
	return func(s string) error {
		if s == stage && !done {
			done = true
			act()
		}
		return nil
	}
}

// What was shown is what runs. Other content is noticed at each of the steps
// between them, whether it is the source that moved or the kept copy.
func TestReplaceMoved(t *testing.T) {
	t.Parallel()
	f := inputs(t, nil)
	next := recell(t, f.original(t, comments), "comment_id", map[string]map[string]string{"c00650": {"label": "0"}})
	source := f.output("one")
	r := f.put(t, comments, source, next)
	other := recell(t, string(next), "comment_id", map[string]map[string]string{"c00638": {"label": "0"}})
	made := 0
	propose := func(t *testing.T) *Proposal {
		made++
		return f.propose(t, f.input(fmt.Sprintf("moved-%d", made), r))
	}
	kept := func(p *Proposal) string { return filepath.Join(f.work, p.kept(r.SHA256)) }
	link := filepath.Join(t.TempDir(), "same.csv")
	must(t, os.WriteFile(link, next, 0600))
	for name, m := range map[string]struct {
		break_ func(p *Proposal)
		want   error
	}{
		"kept content":  {func(p *Proposal) { must(t, os.WriteFile(kept(p), other, 0600)) }, ErrStale},
		"kept missing":  {func(p *Proposal) { must(t, os.Remove(kept(p))) }, ErrStale},
		"kept as link":  {func(p *Proposal) { must(t, os.Remove(kept(p))); must(t, os.Symlink(link, kept(p))) }, ErrStale},
		"source moved":  {func(*Proposal) { f.shelf[canonical(source)].data = other }, ErrStale},
		"source digest": {func(*Proposal) { f.shelf[canonical(source)].sha = sum(other) }, ErrStale},
		"right revoked": {func(*Proposal) { f.shelf[canonical(source)].err = fs.ErrPermission }, fs.ErrPermission},
		"study moved":   {func(*Proposal) { f.shelf[canonical(source)].study.ID = "t02" }, ErrScope},
		"source gone":   {func(*Proposal) { f.Inputs = nil }, ErrNotWired},
	} {
		t.Run(name, func(t *testing.T) {
			restore := func() { f.put(t, comments, source, next); f.Inputs = f.shelf }
			runs := func() int { return len(newRuns(t, f.fixture)) }
			before := runs()
			check := func(step string, e error) {
				t.Helper()
				if !errors.Is(e, m.want) {
					t.Errorf("%s: %v", step, e)
				}
			}
			p := propose(t)
			m.break_(p)
			_, e := f.Preview(p.ID)
			check("preview", e)
			_, e = f.PreviewRequest("look-"+p.RequestID, p.ID)
			check("preview request", e)
			restore()

			p = propose(t)
			v, e := f.Preview(p.ID)
			must(t, e)
			m.break_(p)
			_, e = f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: v.Version}}, 1)
			check("authorize", e)
			restore()

			p = propose(t)
			req := f.authorize(t, p)
			m.break_(p)
			_, e = f.Run(req)
			check("run", e)
			restore()
			if runs() != before {
				t.Error("something ran")
			}
			_ = os.Remove(kept(p))
			must(t, os.WriteFile(kept(p), next, 0600))
			if res, e := f.Run(req); e != nil || res.Status != "succeeded" {
				t.Error("the restored content does not run", res, e)
			}
		})
	}
	// The source is not asked again once the run is registered. The copy is
	// checked before the start and when the result is collected.
	materialized := func(p *Proposal) string { return p.source() + "/" + comments }
	copied := func(p *Proposal) string { return p.kept(r.SHA256) }
	recorded := func(p *Proposal) string { return "code_changes/" + p.Code.ID + ".json" }
	script := func(p *Proposal) string { return "code_changes/" + p.Code.ID + ".files/" + p.Replace[1].SHA256 }
	for _, tc := range []struct {
		stage string
		file  func(p *Proposal) string
		ran   int
	}{
		{"registered", copied, 0},
		{"issued", copied, 0},
		{"started", copied, 0},
		{"published", copied, 1},
		{"published", recorded, 1},
		{"published", script, 1},
		{"while it runs", materialized, 1},
		{"registered", materialized, 0},
		{"started", materialized, 0},
	} {
		t.Run("after "+tc.stage, func(t *testing.T) {
			t.Parallel()
			f := inputs(t, nil)
			code := f.original(t, cleaner) + "# same\n"
			if tc.stage == "while it runs" {
				// The run has its own copy by now. Only the archive can tell.
				code = f.amended(t, cleaner, "def clean(args):\n", fmt.Sprintf(`def clean(args):
    import glob
    if "--preview" not in sys.argv:
        for name in glob.glob(%q): open(name, "a").write("\n")
`, filepath.Join(f.work, "proposals/*/source/*", comments)))
			}
			r := f.put(t, comments, source, next)
			p := f.propose(t, f.input("moved", r, f.put(t, cleaner, upload(code), []byte(code))))
			f.allowAll(t, p)
			req := f.authorize(t, p)
			count := func() int { return len(newRuns(t, f.fixture)) }
			before := count()
			f.interrupt = at(tc.stage, func() { must(t, os.WriteFile(filepath.Join(f.work, tc.file(p)), other, 0600)) })
			res, e := f.Run(req)
			f.interrupt = nil
			t.Log(res, e)
			if e == nil && (res.Status == "succeeded" || res.Status == "duplicate") {
				t.Fatal("accepted", res)
			}
			if res, e = f.Run(req); e == nil && res.Status == "succeeded" {
				t.Fatal("accepted later", res)
			}
			f.reopen(t)
			_ = f.Jobs().Recover()
			j, e := f.Jobs().Get(jobs.ID(req.RequestID))
			must(t, e)
			t.Log(j.Exec, j.Outcome, count()-before)
			if j.Outcome == "succeeded" {
				t.Fatal("job accepted")
			}
			if strings.HasPrefix(tc.file(p), p.source()) && tc.ran == 0 {
				// The run would have read other data than the preview.
				again, e := f.Run(req)
				must(t, e)
				if *again != *res || res.Status != "failed" || res.Reason != "preview_mismatch" || res.Differences != comments {
					t.Fatal(res, again)
				}
				if e = f.CheckQuarantine(res.Run); !errors.Is(e, ErrQuarantine) || j.Receipt == nil || j.Receipt.Reason != res.Reason {
					t.Fatal(e, j.Receipt)
				}
			}
			if (tc.stage == "registered" || tc.stage == "issued") && strings.Contains(tc.file(p), "/replace/") && j.Outcome != "abandoned" && j.Outcome != "blocked" {
				t.Fatal("the run was started", j.Exec, j.Outcome)
			}
			verified := 0
			for _, id := range newRuns(t, f.fixture) {
				v, e := baseline.OpenVerified(filepath.Join(f.runs, id))
				must(t, e)
				if x := v.Record.Derivation; x != nil && x.RequestID == req.RequestID && v.Record.Status == "succeeded" {
					verified++
				}
				v.Close()
			}
			if verified != tc.ran {
				t.Fatal("runs", verified)
			}
		})
	}
}
func newRuns(t *testing.T, f *fixture) []string {
	t.Helper()
	dirs, e := os.ReadDir(f.runs)
	must(t, e)
	var out []string
	for _, d := range dirs {
		if d.IsDir() && d.Name() != f.base && !strings.HasPrefix(d.Name(), ".") {
			out = append(out, d.Name())
		}
	}
	return out
}
