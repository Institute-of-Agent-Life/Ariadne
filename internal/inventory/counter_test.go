package inventory

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// all is every path below a directory with its size, time and digest, lock files
// and other hidden ones included.
func all(t testing.TB, dir string) map[string][3]any {
	t.Helper()
	out := map[string][3]any{}
	must(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		must(t, err)
		info, err := d.Info()
		must(t, err)
		sum := ""
		if d.Type().IsRegular() {
			b, err := os.ReadFile(p)
			must(t, err)
			sum = fs.Hash(b)
		}
		out[p] = [3]any{info.Size(), info.ModTime().UnixNano(), sum}
		return nil
	}))
	return out
}

// Every entrance that takes a directory refuses one that overlaps with the store,
// and has made nothing in it by then.
func TestOverlap(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	outer := t.TempDir()
	home := filepath.Join(outer, "store")
	must(t, os.Mkdir(home, 0700))
	root, err := os.OpenRoot(home)
	must(t, err)
	t.Cleanup(func() { root.Close() })
	g := &gate{distrust: map[string]bool{}}
	l := &lab{&Store{Journal: &refs.Journal{Root: root}, Trust: g, Access: permit{g}, Runs: outer}, g, home}
	run := refs.Ref{Study: study, Kind: "run", ID: "r", SHA256: strings.Repeat("0", 64)}
	entrances := map[string]func(dir, id string) error{
		"register": func(d, id string) error {
			_, err := l.Register(ctx, study, me, Registration{Head: Head{RequestID: id}}, d)
			return err
		},
		"tables": func(d, _ string) error { _, err := l.Tables(ctx, study, d, "t.csv"); return err },
		"import": func(d, id string) error {
			_, err := l.Import(ctx, study, me, Import{Head: Head{RequestID: id}, File: "t.csv"}, d)
			return err
		},
		"preview": func(d, id string) error {
			_, err := l.Preview(ctx, study, MatchRequest{Head: Head{RequestID: id, ID: "x", BaseVersion: 1}, Run: run}, d)
			return err
		},
		"confirm": func(d, id string) error {
			_, err := l.Confirm(ctx, study, me, MatchRequest{Head: Head{RequestID: id, ID: "x", BaseVersion: 1}, Run: run}, d)
			return err
		},
		"table":  func(d, _ string) error { _, err := l.Table(ctx, study, "x", d); return err },
		"status": func(d, _ string) error { _, err := l.ScriptStatus(ctx, study, d); return err },
		"map": func(d, id string) error {
			_, err := l.MapScripts(ctx, study, me, ScriptMapping{RequestID: id, Entries: []MappingEntry{{run, "a.R", "b.R"}}}, d)
			return err
		},
	}
	refused := func(dirs ...string) {
		t.Helper()
		before := all(t, outer)
		for name, enter := range entrances {
			for _, dir := range dirs {
				if err := enter(dir, "o"); !errors.Is(err, ErrInside) || strings.Contains(err.Error(), outer) {
					t.Errorf("%s %s: %v", name, strings.TrimPrefix(dir, outer), err)
				}
			}
		}
		equal(t, all(t, outer), before)
	}
	must(t, os.Symlink(home, outer+"/link"))
	must(t, os.Symlink("store/library", outer+"/soon")) // leads nowhere yet
	refused(home, outer, home+"/library", outer+"/link", outer+"/soon")
	dir := write(t, t.TempDir(), map[string]string{"t.csv": "term,estimate,se\nx,1.5,0.5\n"})
	first, err := l.Register(ctx, study, me, Registration{Head: Head{RequestID: "one"}}, dir)
	must(t, err)
	table, err := l.Import(ctx, study, me, Import{Head: Head{RequestID: "two"}, File: "t.csv"}, dir)
	must(t, err)
	refused(home, outer, home+"/inventories", home+"/library", home+"/inventories/"+study.Dir())
	// What was done before is answered although the directory is gone.
	must(t, os.Remove(dir+"/t.csv"))
	must(t, os.Remove(dir))
	again, err := l.Register(ctx, study, me, Registration{Head: Head{RequestID: "one"}}, dir)
	must(t, err)
	equal(t, again.Ref, first.Ref)
	again, err = l.Import(ctx, study, me, Import{Head: Head{RequestID: "two"}, File: "t.csv"}, dir)
	must(t, err)
	equal(t, again.Ref, table.Ref)
	is(t, entrances["register"](dir, "new"), ErrDir)
}

// Some volumes know a folder by two spellings of an accented letter.
func TestOverlapSpelling(t *testing.T) {
	t.Parallel()
	outer := t.TempDir()
	home := outer + "/caf\u00e9"
	must(t, os.Mkdir(home, 0700))
	other := outer + "/cafe\u0301"
	if _, err := os.Stat(other); err != nil {
		t.Skip("this volume tells the two spellings apart")
	}
	root, err := os.OpenRoot(home)
	must(t, err)
	t.Cleanup(func() { root.Close() })
	s := &Store{Journal: &refs.Journal{Root: root}}
	is(t, s.apart(other), ErrInside)
	is(t, s.apart(other+"/library"), ErrInside)
	must(t, s.apart(t.TempDir()))
}

// What a table says about its data and its months is compared with the data that
// the model used, and with the months as such.
func TestSourceAndPeriod(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	for name, c := range map[string]struct {
		edit   func(*Statement)
		status Status
		reason string
	}{
		"its data":           {func(*Statement) {}, Reproduced, ""},
		"another input":      {func(s *Statement) { s.Source = "products.csv" }, Contradicted, "source"},
		"one more input":     {func(s *Statement) { s.Source = "records.csv" }, Contradicted, "source"},
		"data elsewhere":     {func(s *Statement) { s.Source = "data/panel.csv" }, NumericMatch, "source"},
		"another year":       {func(s *Statement) { s.SamplePeriod = []string{"2024", "2024"} }, Contradicted, "sample_period"},
		"a later year":       {func(s *Statement) { s.SamplePeriod = []string{"2026", "2027"} }, Contradicted, "sample_period"},
		"the same year":      {func(s *Statement) { s.SamplePeriod = []string{"2025", "2025"} }, NumericMatch, "sample_period"},
		"days outside":       {func(s *Statement) { s.SamplePeriod = []string{"2025-09-01", "2025-09-30"} }, Contradicted, "sample_period"},
		"days at the border": {func(s *Statement) { s.SamplePeriod = []string{"2025-08-31", "2025-09-30"} }, NumericMatch, "sample_period"},
	} {
		r := sampleColumns(t)["confirmed"].request()
		r.RequestID = "i-" + strings.ReplaceAll(name, " ", "-")
		c.edit(&r.Columns[0].Statement)
		o, _ := l.imported(t, r, samples+"project")
		p, err := l.Preview(context.Background(), study, MatchRequest{Head: Head{RequestID: "p", ID: o.Ref.ID, BaseVersion: 1}, Column: "A", Run: run}, samples+"project")
		must(t, err)
		if p.Status != c.status || c.reason != "" && !slices.Equal(p.Reasons, []string{c.reason}) {
			t.Errorf("%s: %s %v", name, p.Status, p.Reasons)
		}
	}
}

// One confirmation writes to one column, whatever the header calls them.
func TestColumnNames(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	long := strings.Repeat("a", 250)
	for id, heads := range map[string][3]string{"numbered": {"A", "A #3", "A"}, "cut": {long + "1", long + "2", "B"}, "hidden": {"/home/someone/a", "/home/someone/b", "C"},
		"later": {"B", "B", "B #2"}, "cut-again": {long, strings.Repeat("a", 197) + " #2", long}} {
		text := "," + strings.Join(heads[:], ",") + "\nxw,0.683,0.683,0.7\n,(0.123),(0.123),(0.2)\nN,64,64,64\nStandard errors in parentheses\n"
		dir := write(t, t.TempDir(), map[string]string{"t.csv": text})
		o, x := l.imported(t, Import{Head: Head{RequestID: id}, File: "t.csv", Outcome: "y", Focal: "xw"}, dir)
		if id == "later" && x.Columns[2].Label != heads[2] {
			t.Fatal("a name that the table gives went to another column")
		}
		seen := map[string]bool{}
		for _, c := range x.Columns {
			seen[c.Label] = true
		}
		if len(seen) != 3 || len(x.Columns) != 3 {
			t.Fatal(id, seen)
		}
		r := MatchRequest{Head: Head{RequestID: "m-" + id, ID: o.Ref.ID, BaseVersion: 1}, Column: x.Columns[1].Label, Run: run}
		p, err := l.Preview(context.Background(), study, r, dir)
		must(t, err)
		r.PreviewSHA256 = p.SHA256
		o, err = l.Confirm(context.Background(), study, me, r, dir)
		x = decode[OldTable](t, o, err)
		if x.Columns[0].Match != nil || x.Columns[1].Match == nil || x.Columns[2].Match != nil {
			t.Fatal(id, "another column was confirmed as well")
		}
		// A stored name can be used to state more about the column.
		again := Import{Head: Head{RequestID: "s-" + id}, File: "t.csv", Outcome: "y", Focal: "xw", Columns: []ColumnImport{{Label: x.Columns[1].Label, Statement: Statement{Spec: "main"}}}}
		if _, x = l.imported(t, again, dir); x.Columns[1].Spec != "main" || x.Columns[0].Spec+x.Columns[2].Spec != "" {
			t.Fatal(id, x.Columns)
		}
	}
}

// A name that stands for two columns, as an older version may hold, is refused.
func TestAmbiguous(t *testing.T) {
	t.Parallel()
	x := OldTable{Columns: []Column{{Label: "A"}, {Label: "B"}, {Label: "A"}}}
	_, err := x.column("A")
	is(t, err, refs.ErrInvalid)
	if i, err := x.column("B"); i != 1 || err != nil {
		t.Fatal(i, err)
	}
	// Two inputs of one name in different folders are two files.
	e := &evidence{data: []string{"a/p.csv"}, manifest: baseline.Manifest{Files: []baseline.Source{{Path: "a/p.csv", Role: "input"}, {Path: "b/p.csv", Role: "input"}, {Path: "s.R", SHA256: "1", Role: "script"}}}}
	for source, want := range map[string]string{"a/p.csv": "", "b/p.csv": "against", "p.csv": "open", "q.csv": "against", "": "open"} {
		if got := (Column{Statement: Statement{Source: source}}).data(e); got != want {
			t.Errorf("%q: %q", source, got)
		}
	}
	// An entry for another run says nothing about this one, even with the same script.
	e.run = refs.Ref{Study: study, Kind: "run", ID: "a", SHA256: "x"}
	m := ScriptMap{Entries: []Mapped{{Run: e.run, RunPath: "s.R", DirPath: "now.R", SHA256: "1"}}}
	if p, known := e.proof(m, "now.R"); p == nil || !known {
		t.Error("the entry of this run is not used")
	}
	m.Entries[0].Run.ID = "b"
	if p, known := e.proof(m, "now.R"); p != nil || known {
		t.Error("the entry of another run is used")
	}
}

// Where a script is now is one thing, and whether it is the script of the run is
// another. Neither lifts a status that the researcher confirmed.
func TestMappedScriptInTable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	script, err := os.ReadFile(samples + "models/base/estimate.py")
	must(t, err)
	setup := func(t *testing.T) (*lab, refs.Ref, string, refs.Object, func(string, int, string) error) {
		l := fresh(t)
		run, _ := withRuns(t, l, false)
		dir := l.project(t)
		write(t, dir, map[string]string{"code/other.py": "x", "code/model.py": string(script)})
		r := sampleColumns(t)["confirmed"].request()
		r.Columns[0].Script = "code/model.py"
		o, _ := l.imported(t, r, dir)
		return l, run, dir, o, func(id string, version int, to string) error {
			_, err := l.MapScripts(ctx, study, me, ScriptMapping{RequestID: id, BaseVersion: version, Entries: []MappingEntry{{run, "estimate.py", to}}}, dir)
			return err
		}
	}
	look := func(l *lab, run refs.Ref, o refs.Object, dir string) Preview {
		p, err := l.Preview(ctx, study, MatchRequest{Head: Head{RequestID: "p", ID: o.Ref.ID, BaseVersion: o.Ref.Version}, Column: "A", Run: run}, dir)
		must(t, err)
		return p
	}
	t.Run("other content", func(t *testing.T) {
		t.Parallel()
		l, run, dir, o, link := setup(t)
		write(t, dir, map[string]string{"code/model.py": "x"})
		must(t, link("a", 0, "code/model.py"))
		if p := look(l, run, o, dir); p.Status != NumericMatch || !slices.Equal(p.Reasons, []string{"script"}) {
			t.Fatal("a file with other content proved the script", p.Status, p.Reasons)
		}
	})
	t.Run("same content", func(t *testing.T) {
		t.Parallel()
		l, run, dir, o, link := setup(t)
		if _, c := l.confirm(t, o.Ref, "A", run, dir); c.Status != Contradicted {
			t.Fatal(c.Status)
		}
		must(t, link("a", 0, "code/model.py"))
		if status, reasons := l.now(t, o.Ref.ID, dir, "A"); status != Contradicted || !slices.Contains(reasons, "reconfirm") {
			t.Fatal("lifted without the researcher", status, reasons)
		}
		o.Ref.Version = 2
		p := look(l, run, o, dir)
		if p.Status != Reproduced {
			t.Fatal(p.Status, p.Reasons)
		}
		r := MatchRequest{Head: Head{RequestID: "again", ID: o.Ref.ID, BaseVersion: 2}, Column: "A", Run: run, PreviewSHA256: p.SHA256}
		// The map changes between the preview and the confirmation, and once more
		// after the confirmation has read it.
		must(t, link("b", 1, ""))
		_, err := l.Confirm(ctx, study, me, r, dir)
		is(t, err, ErrPreview)
		must(t, link("c", 2, "code/model.py"))
		l.pause = func(stage string) {
			if l.pause = nil; stage == "prepared" {
				must(t, link("d", 3, ""))
			}
		}
		_, err = l.Confirm(ctx, study, me, r, dir)
		is(t, err, ErrPreview)
		l.pause = nil
		must(t, link("e", 4, "code/model.py"))
		_, err = l.Confirm(ctx, study, me, r, dir)
		must(t, err)
		if status, _ := l.now(t, o.Ref.ID, dir, "A"); status != Reproduced {
			t.Fatal(status)
		}
		// The file may change, and is still the one that the run used then.
		write(t, dir, map[string]string{"code/model.py": "changed"})
		if s := l.status(t, dir, run).script(t, "estimate.py"); s.State != "changed" || !s.Rerun {
			t.Fatal(s)
		}
		must(t, link("f", 5, "code/other.py"))
		if status, reasons := l.now(t, o.Ref.ID, dir, "A"); status != Candidate || !slices.Equal(reasons, []string{"script_changed"}) {
			t.Fatal(status, reasons)
		}
	})
}

// fitted runs the sample again and changes the report of all terms afterwards.
func (l *lab) fitted(t testing.TB, change string) refs.Ref {
	t.Helper()
	r := l.rerun(t, func(dir string, m map[string]any) {
		text := touch(t, dir, m) + "\np = \"out/fit.json\"\nd = json.load(open(p))\nt = {x[\"name\"]: x for x in d[\"terms\"]}\n" + change + "\njson.dump(d, open(p, \"w\"))\n"
		must(t, os.WriteFile(dir+"/estimate.py", []byte(text), 0600))
		for _, f := range m["files"].([]any) {
			if x := f.(map[string]any); x["path"] == "estimate.py" {
				x["sha256"] = fs.Hash([]byte(text))
				m["reference"].(map[string]any)["file_sha256"].(map[string]any)["estimate.py"] = x["sha256"]
			}
		}
	}, false)
	must(t, compare(filepath.Join(l.Runs, r.ID)))
	return r
}

// The two reports of a run have to say the same before a number counts.
func TestFitReport(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	withRuns(t, l, false)
	o, _ := l.imported(t, sampleColumns(t)["confirmed"].request(), samples+"project")
	for name, c := range map[string]struct {
		change string
		status Status
		reason string
	}{
		"as it was":     {"pass", Reproduced, ""},
		"none":          {"d[\"schema\"] = \"another\"", Reproduced, ""},
		"other count":   {"d[\"n\"] = 63", Candidate, "fit_different:xw.n"},
		"no count":      {"del d[\"n\"]", Candidate, "fit_absent:xw.n"},
		"no focal term": {"d[\"terms\"].remove(t[\"xw\"])", Candidate, "fit_absent:xw.estimate"},
		"other error":   {"t[\"xw\"][\"se\"] *= 2", Candidate, "fit_different:xw.se"},
		"same twice":    {"d[\"terms\"].append(dict(t[\"xw\"]))", Candidate, "fit_repeated:xw.estimate"},
		"other first":   {"d[\"terms\"].insert(0, dict(t[\"xw\"], estimate=9.0))", Candidate, "fit_repeated:xw.estimate"},
		"not a number":  {"t[\"xw\"][\"se\"] = float(\"nan\")", Candidate, "fit_unread:xw.se"},
	} {
		run := l.fitted(t, c.change)
		p, err := l.Preview(context.Background(), study, MatchRequest{Head: Head{RequestID: "p", ID: o.Ref.ID, BaseVersion: 1}, Column: "A", Run: run}, samples+"project")
		must(t, err)
		if p.Status != c.status || c.reason != "" && !slices.Contains(p.Reasons, c.reason) {
			t.Errorf("%s: %s %v", name, p.Status, p.Reasons)
		}
	}
}

// Between reading and publishing anything that was relied on may change.
func TestChangedBeforePublishing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	spoil := func(l *lab, run refs.Ref, name string) {
		at := filepath.Join(l.Runs, run.ID, name)
		must(t, os.Chmod(at, 0600))
		must(t, os.WriteFile(at, []byte("{}"), 0600))
	}
	for name, edit := range map[string]func(l *lab, dir string, run refs.Ref){
		"model report": func(l *lab, _ string, r refs.Ref) { spoil(l, r, "outputs/out/model.json") },
		"fit report":   func(l *lab, _ string, r refs.Ref) { spoil(l, r, "outputs/out/fit.json") },
		"reading":      func(l *lab, _ string, r refs.Ref) { spoil(l, r, "outputs/out/estimate.txt") },
		"declaration":  func(l *lab, _ string, r refs.Ref) { spoil(l, r, "evidence/files/audit.json") },
		"reference":    func(l *lab, _ string, r refs.Ref) { spoil(l, r, "evidence/reference/old.csv") },
		"manifest":     func(l *lab, _ string, r refs.Ref) { spoil(l, r, "manifest.json") },
		"comparison":   func(l *lab, _ string, r refs.Ref) { spoil(l, r, "comparison.json") },
		"table":        func(_ *lab, d string, _ refs.Ref) { write(t, d, map[string]string{"a/old.csv": "x"}) },
	} {
		t.Run("confirm/"+name, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			run, _ := withRuns(t, l, false)
			dir := l.project(t)
			o, _ := l.imported(t, sampleColumns(t)["confirmed"].request(), dir)
			r := MatchRequest{Head: Head{RequestID: "m", ID: o.Ref.ID, BaseVersion: 1}, Column: "A", Run: run}
			p, err := l.Preview(ctx, study, r, dir)
			must(t, err)
			r.PreviewSHA256 = p.SHA256
			l.pause = func(stage string) {
				if stage == "confirm" {
					edit(l, dir, run)
				}
			}
			if _, err = l.Confirm(ctx, study, me, r, dir); err == nil {
				t.Error("published")
			}
			if now, _, err := l.stored(study, o.Ref.ID, 0); err != nil || now.Ref.Version != 1 {
				t.Error("a version was written", err)
			}
		})
		t.Run("import/"+name, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			run, _ := withRuns(t, l, false)
			dir := l.project(t)
			l.pause = func(stage string) {
				if stage == "import" {
					edit(l, dir, run)
				}
			}
			r := sampleColumns(t)["confirmed"].request()
			if _, err := l.Import(ctx, study, me, r, dir); err == nil {
				t.Error("published")
			}
			_, err := l.Journal.Status(study, r.RequestID)
			is(t, err, refs.ErrNotFound)
		})
	}
	t.Run("import/trust", func(t *testing.T) {
		t.Parallel()
		l := fresh(t)
		run, _ := withRuns(t, l, false)
		l.pause = func(stage string) {
			if stage == "import" {
				l.gate.distrust[run.ID] = true
			}
		}
		if _, err := l.Import(ctx, study, me, sampleColumns(t)["confirmed"].request(), l.project(t)); err == nil {
			t.Error("published with a run that is no longer trusted")
		}
	})
	t.Run("map/run", func(t *testing.T) {
		t.Parallel()
		l := fresh(t)
		run, _ := withRuns(t, l, false)
		dir := write(t, t.TempDir(), map[string]string{"new.py": "x"})
		l.pause = func(stage string) {
			if stage == "map" {
				spoil(l, run, "manifest.json")
			}
		}
		_, err := l.MapScripts(ctx, study, me, ScriptMapping{RequestID: "a", Entries: []MappingEntry{{run, "estimate.py", "new.py"}}}, dir)
		is(t, err, ErrRun)
	})
	t.Run("map", func(t *testing.T) {
		t.Parallel()
		l := fresh(t)
		run, _ := withRuns(t, l, false)
		dir := write(t, t.TempDir(), map[string]string{"new.py": "x"})
		ask := func(id string) error {
			_, err := l.MapScripts(ctx, study, me, ScriptMapping{RequestID: id, Entries: []MappingEntry{{run, "estimate.py", "new.py"}}}, dir)
			return err
		}
		l.pause = func(stage string) {
			if stage == "map" {
				write(t, dir, map[string]string{"new.py": "y"})
			}
		}
		is(t, ask("a"), ErrMoving)
		if _, m, err := l.ScriptMap(study); err != nil || len(m.Entries) != 0 {
			t.Fatal("published", m, err)
		}
		l.pause = nil
		must(t, ask("b"))
		must(t, ask("b")) // the same request makes no second version
		if r, _, err := l.ScriptMap(study); err != nil || r.Version != 1 {
			t.Fatal(r, err)
		}
		var stale *refs.Stale
		if err := ask("c"); !errors.As(err, &stale) {
			t.Fatal(err)
		}
	})
}

// One count in two tables of a file: the comparison has to have read this one.
func TestReadInAnotherTable(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	e, err := l.evidence(study, run, useTable)
	must(t, err)
	const one = "\\begin{tabular}{lrrr}\nxw & 0.682733560186 & 0.122854862095 & 64 \\\\\n\\end{tabular}\n"
	dir := write(t, t.TempDir(), map[string]string{"t.tex": one + one, "s.csv": "term,estimate_A,se_A,n_A,estimate_B,se_B,n_B,n\nxw , 0.682733560186 , 0.122854862095 , 64 , 0.682733560186 , 0.122854862095 , 64 , 64\n"})
	p, err := l.open(dir)
	must(t, err)
	defer p.close()
	at := func(line, field int) [2]int { return [2]int{line, field} }
	in := func(row, col int) *Spot { return &Spot{row, col} }
	for name, c := range map[string]struct {
		file       string
		se, n      *Spot
		read       [3][2]int // where the comparison found the three numbers
		reproduced bool
	}{
		"all here":            {"t.tex", in(1, 3), in(1, 4), [3][2]int{at(2, 3), at(2, 5), at(2, 7)}, true},
		"count over there":    {"t.tex", in(1, 3), in(1, 4), [3][2]int{at(2, 3), at(2, 5), at(5, 7)}, false},
		"error over there":    {"t.tex", in(1, 3), in(1, 4), [3][2]int{at(2, 3), at(5, 5), at(2, 7)}, false},
		"estimate over there": {"t.tex", in(1, 3), in(1, 4), [3][2]int{at(5, 3), at(2, 5), at(2, 7)}, false},
		"count nowhere":       {"t.tex", in(1, 3), in(1, 4), [3][2]int{at(2, 3), at(2, 5), at(9, 7)}, false},
		"own count":           {"s.csv", in(2, 3), in(2, 4), [3][2]int{at(2, 3), at(2, 5), at(2, 7)}, true},
		"count of all":        {"s.csv", in(2, 3), in(2, 8), [3][2]int{at(2, 3), at(2, 5), at(2, 15)}, true},
		"count of B":          {"s.csv", in(2, 3), in(2, 7), [3][2]int{at(2, 3), at(2, 5), at(2, 13)}, false},
		"error of B":          {"s.csv", in(2, 6), in(2, 4), [3][2]int{at(2, 3), at(2, 11), at(2, 7)}, false},
	} {
		file, err := p.table(context.Background(), c.file)
		must(t, err)
		estimate := in(1, 2)
		if c.file == "s.csv" {
			estimate = in(2, 2)
		}
		r := sampleColumns(t)["confirmed"].request()
		r.File, r.Table = c.file, 1
		r.Columns[0].Cells = &Layout{Terms: []TermAt{{Name: "xw", Estimate: estimate, SE: c.se}}, N: c.n}
		x, err := p.build(r, file)
		must(t, err)
		k, rule, d, n := *e, *e.manifest.Extract, *e.comparison, *e.comparison.NumericDetails
		n.Estimate.Reference.Line, rule.Estimate.EstimateField = c.read[0][0], c.read[0][1]
		n.SE.Reference.Line, rule.Estimate.SEField = c.read[1][0], c.read[1][1]
		n.N.Reference.Line, rule.N.Field = c.read[2][0], c.read[2][1]
		k.reference, k.manifest.Extract, d.NumericDetails, k.comparison = x.Source.SHA256, &rule, &n, &d
		f, _ := weigh(x, x.Columns[0], &k, ScriptMap{}, file)
		status, reasons := judge(f)
		if c.reproduced != (status == Reproduced) || !c.reproduced && (status != NumericMatch || !slices.Equal(reasons, []string{"column"})) {
			t.Errorf("%s: %s %v", name, status, reasons)
		}
	}
}

// A number in brackets is a standard error when its header or the researcher says
// so, and else only by the notes.
func TestBracketsByWord(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	withRuns(t, l, false)
	dir := write(t, t.TempDir(), map[string]string{"beside.csv": "term,estimate,se,n\nxw,0.683,(0.123),64\n", "stack.csv": ",A,B\nxw,0.683,0.7\n,(0.123),(0.2)\nN,64,64\n"})
	_, x := l.imported(t, Import{Head: Head{RequestID: "header"}, File: "beside.csv", Focal: "xw"}, dir)
	equal(t, x.Columns[0].Terms[0].SE, "0.123")
	r := Import{Head: Head{RequestID: "word"}, File: "stack.csv", Focal: "xw", Columns: []ColumnImport{{Label: "A", Cells: &Layout{Terms: []TermAt{{Name: "xw", Estimate: &Spot{2, 2}, SE: &Spot{3, 2}}}}}}}
	_, x = l.imported(t, r, dir)
	equal(t, x.Columns[0].Terms[0].SE, "0.123")
	_, x = l.imported(t, Import{Head: Head{RequestID: "nothing"}, File: "stack.csv", Focal: "xw"}, dir)
	if c := x.Columns[0]; c.Terms[0].SE != "" || len(c.Unclear) != 1 || c.Unclear[0].Field != "se" || c.Unclear[0].Raw != "(0.123)" {
		t.Fatal("the meaning of the brackets was guessed", c)
	}
}

// Nothing that a table shows is lost because something beside it cannot be read.
func TestIncompleteRows(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	dir := write(t, t.TempDir(), map[string]string{
		"stack.csv":  ",(1),(2)\nxw,0.683,0.7\n,(0.123),(0.2)\nx,999,0.5\n,(?),(0.1)\nw,1.5,\nN,64,64\nFirm FE,Yes,Yes\nStandard errors in parentheses\n",
		"beside.csv": "term,estimate,se\nxw,0.683,0.123\nx,,0.5\nw,0.7,\nN,64,\nFirm FE,Yes,\nMean of y,3.5,\n",
		"above.csv":  ",2010,2011\nw,1.5,2.5\n,,\nxw,0.683,0.7\n,(0.123),(0.2)\nN,64,64\nStandard errors in parentheses\n",
		"both.csv":   "term,estimate,se\nxw,0.683,0.123\nN,64,63\n",
		"loose.csv":  "term,estimate,se\nxw,0.683,0.123\n,999,0.5\n",
	})
	ask := func(file, label string) Import {
		return Import{Head: Head{RequestID: file}, File: file, Outcome: "y", Focal: "xw", Columns: []ColumnImport{{Label: label, Statement: sampleColumns(t)["confirmed"].statement()}}}
	}
	o, x := l.imported(t, ask("stack.csv", "(1)"), dir)
	var names []string
	for _, k := range x.Columns[0].Terms {
		names = append(names, k.Name+"="+k.Estimate+"/"+k.SE)
	}
	equal(t, names, []string{"xw=0.683/0.123", "x=999/", "w=1.5/"})
	if u := x.Columns[0].Unclear; len(u) != 1 || u[0].Term != "x" || u[0].Raw != "(?)" {
		t.Fatal(u)
	}
	_, c := l.confirm(t, o.Ref, "(1)", run, dir)
	if c.Status != Candidate || !slices.Contains(c.Reasons, "different:x.estimate") || !slices.Contains(c.Reasons, "unclear:x.se") || !slices.Contains(c.Reasons, "absent:w.se") {
		t.Fatal(c.Status, c.Reasons)
	}
	_, x = l.imported(t, ask("beside.csv", "2"), dir)
	b := x.Columns[0]
	if len(b.Terms) != 3 || b.Terms[1].SE != "0.5" || b.Terms[1].Estimate != "" || b.Terms[2].Estimate != "0.7" || b.N != "64" || !slices.Contains(x.Missing, "columns[2].x.estimate") || !slices.Contains(x.Missing, "columns[2].w.se") {
		t.Fatal(b, x.Missing)
	}
	if len(b.Aside) != 2 || b.Aside[0].Label != "Firm FE" || b.Aside[1].Raw != "3.5" {
		t.Fatal(b.Aside)
	}
	_, x = l.imported(t, ask("above.csv", "2010"), dir)
	if a := x.Columns[0]; len(x.Columns) != 2 || len(a.Terms) != 2 || a.Terms[0].Name != "w" || a.Terms[0].Estimate != "1.5" || a.Terms[1].SE != "0.123" {
		t.Fatal("a row above the first pair is lost", x.Columns)
	}
	_, x = l.imported(t, ask("both.csv", "2"), dir)
	if a := x.Columns[0]; a.N != "64" || len(a.Aside) != 1 || a.Aside[0].Raw != "63" {
		t.Fatal("the second count is lost", a)
	}
	_, err := l.Import(context.Background(), study, me, ask("loose.csv", "2"), dir)
	is(t, err, ErrLayout)
}

// What is shown about a file comes from the content that was registered.
func TestComparedContent(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*lab, string) {
		return fresh(t), write(t, t.TempDir(), map[string]string{"a/t.csv": "k\n1\n", "b/t.csv": "k\n2\n"})
	}
	for _, at := range []string{"a/t.csv", "b/t.csv"} {
		t.Run("changed and put back "+filepath.Dir(at), func(t *testing.T) {
			t.Parallel()
			l, dir := setup(t)
			info, err := os.Stat(filepath.Join(dir, at))
			must(t, err)
			old, err := os.ReadFile(filepath.Join(dir, at))
			must(t, err)
			put := func(text string) {
				write(t, dir, map[string]string{at: text})
				must(t, os.Chtimes(filepath.Join(dir, at), info.ModTime(), info.ModTime()))
			}
			l.pause = func(stage string) {
				switch stage {
				case "first":
					put("m\n9\n")
				case "compared":
					put(string(old))
				}
			}
			x := l.register(t, dir)
			if x.Unchanged || !slices.Contains(x.Changes, FileChange{at, "reading"}) {
				t.Fatal(x.Changes)
			}
			if b, _ := json.Marshal(x.SameName); strings.Contains(string(b), "9") && strings.Contains(string(b), `"first":"9"`) || strings.Contains(string(b), `"m"`) {
				t.Fatal("shows what was never registered", string(b))
			}
		})
	}
	t.Run("removed after it was chosen", func(t *testing.T) {
		t.Parallel()
		l, dir := setup(t)
		first, err := l.Register(context.Background(), study, me, Registration{Head: Head{RequestID: "one"}}, dir)
		must(t, err)
		_, err = l.Correct(study, me, Corrections{Head: Head{RequestID: "two", ID: first.Ref.ID, BaseVersion: 1}, Classes: []Reclass{{"b/t.csv", Raw, "导出"}}, Designate: []string{"b/t.csv"}})
		must(t, err)
		l.pause = func(stage string) {
			if stage == "compared" {
				must(t, os.Remove(dir+"/b/t.csv"))
			}
		}
		o, err := l.Register(context.Background(), study, me, Registration{Head: Head{RequestID: "three", ID: first.Ref.ID, BaseVersion: 2}}, dir)
		x := decode[Inventory](t, o, err)
		if x.SameName[0].Designated != nil || x.Files[1].Corrected != nil || !slices.Equal(x.Lapsed, []string{"b/t.csv"}) {
			t.Fatal("a file that is gone keeps what was said about it", x)
		}
	})
	t.Run("attribute file", func(t *testing.T) {
		t.Parallel()
		l, dir := setup(t)
		l.pause = func(stage string) {
			if stage == "first" {
				write(t, dir, map[string]string{"._name": "x"})
			}
		}
		x := l.register(t, dir)
		if x.Unchanged || len(x.Changes) != 1 || x.Changes[0].What != "apple_double" || strings.Contains(l.written(t), "._name") {
			t.Fatal(x.Changes)
		}
	})
}

// Every entrance keeps to the same limits, and gives nothing rather than a part.
func TestLimitsEverywhere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	dir := write(t, t.TempDir(), map[string]string{"a.py": "12345678", "estimate.py": "1234", "scan.png": "123456"})
	typed := func(id string) Import {
		return Import{Head: Head{RequestID: id}, File: "scan.png", Focal: "x", Columns: []ColumnImport{{Label: "A", Values: &Values{Terms: []TermValues{{"x", "1", "2"}, {"z", "1", "2"}}, N: "3"}}}}
	}
	entrances := map[string]func(id string) error{
		"register": func(id string) error {
			_, err := l.Register(ctx, study, me, Registration{Head: Head{RequestID: id}}, dir)
			return err
		},
		"status": func(string) error {
			x, err := l.ScriptStatus(ctx, study, dir)
			if err != nil && x != nil {
				t.Error("a part was given")
			}
			return err
		},
		"map": func(id string) error {
			now, _, err := l.ScriptMap(study)
			must(t, err)
			_, err = l.MapScripts(ctx, study, me, ScriptMapping{RequestID: id, BaseVersion: now.Version, Entries: []MappingEntry{{run, "estimate.py", "a.py"}, {run, "estimate.py", "estimate.py"}}}, dir)
			return err
		},
		"import": func(id string) error { _, err := l.Import(ctx, study, me, typed(id), dir); return err },
	}
	for _, c := range []struct {
		name string
		edit func(*limits)
		over []string
	}{
		{"file", func(m *limits) { m.file = 7 }, []string{"register", "status", "map"}},
		{"file of the table", func(m *limits) { m.file = 5 }, []string{"register", "status", "map", "import"}},
		{"total", func(m *limits) { m.total = 17 }, []string{"register", "status"}},
		{"total of the named", func(m *limits) { m.total = 11 }, []string{"register", "status", "map"}},
		{"cells", func(m *limits) { m.cells = 5 }, []string{"import"}},
		{"exactly", func(*limits) {}, nil},
	} {
		small := limits{entries: 100, depth: 3, file: 8, total: 18, table: 100, cells: 6}
		c.edit(&small)
		l.limits = &small
		for name, enter := range entrances {
			id := strings.ReplaceAll(c.name, " ", "-") + "-" + name
			err := enter(id)
			var limit *Limit
			if over := slices.Contains(c.over, name); errors.As(err, &limit) != over || !over && err != nil {
				t.Errorf("%s %s: %v", c.name, name, err)
			} else if _, e := l.Journal.Status(study, id); over && !errors.Is(e, refs.ErrNotFound) {
				t.Errorf("%s %s was published", c.name, name)
			}
		}
	}
}

// Each step of a succession is looked up for the run that it is about.
func TestRenamedSuccession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := fresh(t)
	base, legacy := withRuns(t, l, false)
	renamed := func(more string) (refs.Ref, string) {
		var text string
		r := l.rerun(t, func(dir string, m map[string]any) {
			b, err := os.ReadFile(dir + "/estimate.py")
			must(t, err)
			text = string(b) + more
			must(t, os.Remove(dir+"/estimate.py"))
			write(t, dir, map[string]string{"new.py": text})
			raw, err := json.Marshal(m)
			must(t, err)
			for k := range m {
				delete(m, k)
			}
			must(t, json.Unmarshal([]byte(strings.ReplaceAll(string(raw), "estimate.py", "new.py")), &m))
			for _, f := range m["files"].([]any) {
				if x := f.(map[string]any); x["path"] == "new.py" {
					x["sha256"] = fs.Hash([]byte(text))
					m["reference"].(map[string]any)["file_sha256"].(map[string]any)["new.py"] = x["sha256"]
				}
			}
			model, err := os.ReadFile(dir + "/model.json")
			must(t, err)
			write(t, dir, map[string]string{"model.json": strings.ReplaceAll(string(model), "estimate.py", "new.py")})
			sum, err := os.ReadFile(dir + "/model.json")
			must(t, err)
			for _, f := range m["files"].([]any) {
				if x := f.(map[string]any); x["path"] == "model.json" {
					x["sha256"] = fs.Hash(sum)
					m["reference"].(map[string]any)["file_sha256"].(map[string]any)["model.json"] = x["sha256"]
				}
			}
		}, false)
		return r, text
	}
	second, middle := renamed("# second\n")
	third, last := renamed("# third\n")
	dir := write(t, t.TempDir(), map[string]string{"new.py": middle})
	version := 0
	link := func(entries []MappingEntry, path string, older, newer refs.Ref) error {
		r := ScriptMapping{RequestID: "v" + string(rune('a'+version)), BaseVersion: version, Entries: entries, Successions: []MappingSuccess{{path, older, newer}}}
		_, err := l.MapScripts(ctx, study, me, r, dir)
		if err == nil {
			version++
		}
		return err
	}
	is(t, link(nil, "estimate.py", base, second), refs.ErrInvalid)
	// That another run has its script there by now says nothing about this one.
	is(t, link([]MappingEntry{{legacy, "estimate.py", "new.py"}}, "estimate.py", base, second), refs.ErrInvalid)
	must(t, link([]MappingEntry{{base, "estimate.py", "new.py"}}, "estimate.py", base, second))
	if s := l.status(t, dir, base).script(t, "estimate.py"); s.Rerun || s.SucceededBy == nil || *s.SucceededBy != second {
		t.Fatal(s)
	}
	write(t, dir, map[string]string{"new.py": last})
	if s := l.status(t, dir, base).script(t, "estimate.py"); !s.Rerun {
		t.Fatal(s)
	}
	must(t, link(nil, "new.py", second, third))
	if s := l.status(t, dir, base).script(t, "estimate.py"); s.Rerun || s.SucceededBy == nil || *s.SucceededBy != third {
		t.Fatal("the second step was not found", s)
	}
	write(t, dir, map[string]string{"new.py": last + "#"})
	if s := l.status(t, dir, base).script(t, "estimate.py"); !s.Rerun {
		t.Fatal(s)
	}
}

// Whatever the researcher types in goes through one rule about places on a disk.
func TestTypedPlaces(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	dir := write(t, t.TempDir(), map[string]string{"t.csv": "term,estimate,se\nxw,1.5,0.5\n", "scan.png": "x", "C:/x.py": "x"})
	first, err := l.Register(ctx, study, me, Registration{Head: Head{RequestID: "r"}}, dir)
	must(t, err)
	places := []string{"/home/zebra/a.csv", `C:\zebra\a.csv`, `D:/zebra/a.csv`, `\\server\zebra\a.csv`, `\\\\server\\zebra\\a.csv`, "//server/zebra/a.csv", "~/zebra/a.csv", "~zebra/a.csv", "file:///zebra/a.csv"}
	asked := 0
	next := func() string { asked++; return "bad" + strconv.Itoa(asked) }
	texts := map[string]func(string) error{
		"basis": func(s string) error {
			_, err := l.Correct(study, me, Corrections{Head: Head{RequestID: next(), ID: first.Ref.ID, BaseVersion: 1}, Classes: []Reclass{{"t.csv", Raw, s}}})
			return err
		},
		"label": func(s string) error {
			_, err := l.Register(ctx, study, me, Registration{Head: Head{RequestID: next()}, Label: s}, dir)
			return err
		},
	}
	table := func(edit func(*Import, string)) func(string) error {
		return func(s string) error {
			r := Import{Head: Head{RequestID: next()}, File: "t.csv", Outcome: "y", Focal: "xw", Columns: []ColumnImport{{Label: "2"}}}
			edit(&r, s)
			_, err := l.Import(ctx, study, me, r, dir)
			return err
		}
	}
	image := func(s string) *Values { return &Values{Terms: []TermValues{{s, "1", "1"}}, N: "1"} }
	for name, edit := range map[string]func(*Import, string){
		"outcome": func(r *Import, s string) { r.Outcome = s }, "focal": func(r *Import, s string) { r.Focal = s },
		"names": func(r *Import, s string) { r.Names = map[string]string{"xw": s} }, "names of": func(r *Import, s string) { r.Names = map[string]string{s: "a"} },
		"spec": func(r *Import, s string) { r.Columns[0].Spec = s }, "controls": func(r *Import, s string) { r.Columns[0].Controls = []string{s} },
		"effects": func(r *Import, s string) { r.Columns[0].FixedEffects = []string{s} }, "error": func(r *Import, s string) { r.Columns[0].SEType = s }, "cluster": func(r *Import, s string) { r.Columns[0].Cluster = s },
		"typed": func(r *Import, s string) { r.File, r.Columns[0].Values = "scan.png", image(s) },
	} {
		texts[name] = table(edit)
	}
	files := map[string]func(string) error{
		"script": table(func(r *Import, s string) { r.Columns[0].Script = s }), "source": table(func(r *Import, s string) { r.Columns[0].Source = s }),
		"map": func(s string) error {
			_, err := l.MapScripts(ctx, study, me, ScriptMapping{RequestID: next(), Entries: []MappingEntry{{run, "estimate.py", s}}}, dir)
			return err
		},
	}
	for _, place := range places {
		for name, enter := range texts {
			for _, s := range []string{place, "from " + place, "见" + place} {
				if err := enter(s); !errors.Is(err, refs.ErrInvalid) || strings.Contains(err.Error(), "zebra") {
					t.Errorf("%s %q: %v", name, s, err)
				}
			}
		}
		for name, enter := range files {
			if err := enter(place); !errors.Is(err, refs.ErrInvalid) || strings.Contains(err.Error(), "zebra") {
				t.Errorf("%s %q: %v", name, place, err)
			}
		}
	}
	for name, enter := range files {
		for _, s := range []string{"C:x.py", "C:/x.py", `a\b.py`, "../x.py"} {
			if err := enter(s); !errors.Is(err, refs.ErrInvalid) {
				t.Errorf("%s %q: %v", name, s, err)
			}
		}
	}
	if strings.Contains(l.written(t), "zebra") {
		t.Fatal("a place was stored")
	}
	_, err = l.Correct(study, me, Corrections{Head: Head{RequestID: "good", ID: first.Ref.ID, BaseVersion: 1}, Classes: []Reclass{{"t.csv", Raw, "平台导出/人工核对，见 https://host/a 与 data/raw"}}})
	must(t, err)
	must(t, table(func(r *Import, _ string) {
		r.RequestID, r.Columns[0].Script, r.Columns[0].Source, r.Columns[0].Spec = "good2", "code/a b.R", "data/raw/x.csv", "y ~ x | firm/year"
	})(""))
}
