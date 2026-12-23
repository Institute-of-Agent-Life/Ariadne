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
		"same":            {report, nil},
		"term":            {report + `    report["term"] = "z"` + "\n", []string{"model_report.term"}},
		"size":            {report + `    report["n"] -= 1` + "\n", []string{"model_report.n"}},
		"no size":         {report + `    del report["n"]` + "\n", unread},
		"schema":          {report + `    report["schema"] = "other"` + "\n", []string{"model_report"}},
		"row":             {report + `    p = OUT/"membership.csv"; p.write_text(p.read_text().replace("同月首次通报", "首次", 1))` + "\n", []string{"n0001"}},
	} {
		t.Run(name, func(t *testing.T) {
			old := written
			if strings.HasPrefix(tc.code, report) {
				old = report
			}
			next := f.amended(t, pipeline, old, tc.code+"    # "+name+"\n")
			p := f.propose(t, f.input("m-"+strings.ReplaceAll(name, " ", "-"), f.put(t, pipeline, upload(next), []byte(next))))
			f.allowStudy(t, p)
			req := f.authorize(t, p)
			if name == "absent" {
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
			if name == "fails by itself" {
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

// A base that declares a model and has no report that can be compared leaves the
// estimate of a run unchecked. That is not the same as having no model.
func TestReplaceUnreadableReport(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ file, old, new string }{
		"size as text":   {"scripts/pipeline.py", `n=len(frame), inference`, `n=str(len(frame)), inference`},
		"other case":     {"scripts/pipeline.py", `term="x",`, `term="x", Term="z",`},
		"declaration":    {"model.json", `"output"`, `"Output": "out/frame.csv", "output"`},
		"no such output": {"model.json", `"out/model.json"`, `"out/other.json"`},
		"readable":       {"model.json", `"output"`, `"note": "x", "output"`},
	} {
		t.Run(name, func(t *testing.T) {
			f := modelled(t, func(manifest string) {
				old := string(read(t, filepath.Join(filepath.Dir(manifest), tc.file)))
				if strings.Count(old, tc.old) != 1 {
					t.Fatal("fixture mismatch")
				}
				role := map[bool]string{true: "support", false: "script"}[tc.file == "model.json"]
				register(t, manifest, tc.file, role, []byte(strings.Replace(old, tc.old, tc.new, 1)))
			})
			next := recell(t, f.original(t, notices), "notice", map[string]map[string]string{"n0001": {"label": "0"}, "n0002": {"label": "1"}})
			in := f.input("report", f.put(t, notices, f.output("one"), next))
			if name == "readable" {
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
	x, e := policy.Current(f.Jobs(), f.study.ID)
	must(t, e)
	version := x.Version
	x.Study, x.Grants = f.study.ID, []policy.Grant{grant("view", "preview", o), grant("execute", "run_derived", o)}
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
	if want := b.reaches(); !reflect.DeepEqual(b.reachedBy(p), want) {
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
