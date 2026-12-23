package inventory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// entrances are all calls that take a directory.
func (l *lab) entrances() map[string]func(dir, id string) error {
	ctx := context.Background()
	run := refs.Ref{Study: study, Kind: "run", ID: "r", SHA256: strings.Repeat("0", 64)}
	return map[string]func(dir, id string) error{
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
}

func labAt(t testing.TB, home string) *lab {
	t.Helper()
	root, err := os.OpenRoot(home)
	must(t, err)
	t.Cleanup(func() { root.Close() })
	g := &gate{distrust: map[string]bool{}}
	return &lab{&Store{Journal: &refs.Journal{Root: root}, Trust: g, Access: permit{g}, Runs: home}, g, home}
}

// Where the store is follows from the folder that is open, not from its name.
func TestOverlapByIdentity(t *testing.T) {
	t.Parallel()
	refused := func(t *testing.T, l *lab, outer string, dirs ...string) {
		t.Helper()
		before := all(t, outer)
		for name, enter := range l.entrances() {
			for _, dir := range dirs {
				if err := enter(dir, "o"); err == nil || errors.Is(err, refs.ErrNotFound) || errors.Is(err, ErrMissing) || strings.Contains(err.Error(), outer) {
					t.Errorf("%s %s: %v", name, strings.TrimPrefix(dir, outer), err)
				}
			}
		}
		equal(t, all(t, outer), before)
	}
	t.Run("a link and its parent", func(t *testing.T) {
		t.Parallel()
		outer := t.TempDir()
		write(t, outer, map[string]string{"a/real/x": "", "a/t.csv": "term,estimate,se\nx,1.5,0.5\n", "b/t.csv": "term,estimate,se\nx,1.5,0.5\n"})
		must(t, os.Symlink(outer+"/a/real", outer+"/b/link"))
		l := labAt(t, outer+"/b/link/..") // this is a, and not b
		refused(t, l, outer, outer+"/a", outer, outer+"/b/link/..", outer+"/gone/../a")
		must(t, l.entrances()["register"](outer+"/b", "fine"))
	})
	t.Run("the directory by a link", func(t *testing.T) {
		t.Parallel()
		outer := t.TempDir()
		write(t, outer, map[string]string{"a/real/x": "", "a/store/x": "", "b/x": ""})
		must(t, os.Symlink(outer+"/a/real", outer+"/b/link"))
		refused(t, labAt(t, outer+"/a/store"), outer, outer+"/b/link/..")
	})
	t.Run("renamed while open", func(t *testing.T) {
		t.Parallel()
		outer, other := t.TempDir(), write(t, t.TempDir(), map[string]string{"t.csv": "term,estimate,se\nx,1.5,0.5\n"})
		write(t, outer, map[string]string{"s/t.csv": "term,estimate,se\nx,1.5,0.5\n"})
		l := labAt(t, outer+"/s")
		must(t, os.Rename(outer+"/s", outer+"/now"))
		refused(t, l, outer, outer+"/now", outer, other)
		// Another folder that took the old name is not the store.
		write(t, outer, map[string]string{"s/t.csv": "term,estimate,se\nx,1.5,0.5\n"})
		refused(t, l, outer, outer+"/now", outer+"/s", other)
		must(t, os.RemoveAll(outer+"/s"))
		must(t, os.Rename(outer+"/now", outer+"/s"))
		must(t, l.entrances()["register"](other, "fine"))
	})
}

// What may be read is asked again whenever something is given out, also for a
// request that was carried out before.
func TestAccessAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	dir := l.project(t)
	write(t, dir, map[string]string{"new.py": "x", "estimate.py": "y"})
	inventory := func() (refs.Object, error) {
		return l.Register(ctx, study, me, Registration{Head: Head{RequestID: "reg"}}, dir)
	}
	mapping := func() (refs.Object, error) {
		return l.MapScripts(ctx, study, me, ScriptMapping{RequestID: "map", Entries: []MappingEntry{{run, "estimate.py", "new.py"}}}, dir)
	}
	importing := func() (refs.Object, error) {
		return l.Import(ctx, study, me, sampleColumns(t)["confirmed"].request(), dir)
	}
	first, err := inventory()
	must(t, err)
	_, err = mapping()
	must(t, err)
	table, err := importing()
	must(t, err)
	match := MatchRequest{Head: Head{RequestID: "m", ID: table.Ref.ID, BaseVersion: 1}, Column: "A", Run: run}
	p, err := l.Preview(ctx, study, match, dir)
	must(t, err)
	match.PreviewSHA256 = p.SHA256
	confirming := func() (refs.Object, error) { return l.Confirm(ctx, study, me, match, dir) }
	_, err = confirming()
	must(t, err)
	correct := func(id string) (refs.Object, error) {
		return l.Correct(study, me, Corrections{Head: Head{RequestID: id, ID: first.Ref.ID, BaseVersion: 1}, Classes: []Reclass{{"new.py", Raw, "数据"}}})
	}
	forbid := func(what func(Target) bool) func(string, []Target) error {
		return func(_ string, targets []Target) error {
			if slices.ContainsFunc(targets, what) {
				return errRevoked
			}
			return nil
		}
	}
	file := func(name string) func(Target) bool {
		return func(x Target) bool { return x.Run == "" && x.Path == name }
	}
	ofRun := func(x Target) bool { return x.Run == run.ID }
	type call struct {
		name string
		do   func() (any, error)
		none any
	}
	give := func(name string, do func() (refs.Object, error)) call {
		return call{name, func() (any, error) { return do() }, refs.Object{}}
	}
	bad := 0
	calls := map[string]call{
		"register": give("register", inventory), "map": give("map", mapping), "import": give("import", importing), "confirm": give("confirm", confirming),
		"correct":    give("correct", func() (refs.Object, error) { bad++; return correct("bad" + strconv.Itoa(bad)) }),
		"script map": {"script map", func() (any, error) { _, m, err := l.ScriptMap(study); return m, err }, ScriptMap{}},
		"status":     {"status", func() (any, error) { return l.ScriptStatus(ctx, study, dir) }, []RunScripts(nil)},
	}
	for name, c := range map[string]struct {
		refuse  func(string, []Target) error
		none    bool // Access is not wired
		refused []string
	}{
		"the run is not trusted": {nil, false, []string{"map", "import", "confirm", "script map"}},
		"nobody can say":         {nil, true, []string{"register", "map", "import", "confirm", "correct", "script map", "status"}},
		"any use":                {func(string, []Target) error { return errRevoked }, false, []string{"register", "map", "import", "confirm", "correct", "script map", "status"}},
		"a script":               {forbid(file("new.py")), false, []string{"register", "map", "correct", "script map", "status"}},
		"a table":                {forbid(file("a/old.csv")), false, []string{"register", "import", "confirm", "correct"}},
		"a run":                  {forbid(ofRun), false, []string{"map", "import", "confirm", "script map"}},
		"something else":         {forbid(file("none")), false, nil},
	} {
		l.refuse, l.distrust[run.ID] = c.refuse, name == "the run is not trusted"
		if l.Access = (Access)(permit{l.gate}); c.none {
			l.Access = nil
		}
		before := l.written(t)
		for _, k := range calls {
			got, err := k.do()
			switch want := slices.Contains(c.refused, k.name); {
			case want && err == nil:
				t.Errorf("%s: %s went through", name, k.name)
			case want:
				if a, _ := json.Marshal(got); true {
					if b, _ := json.Marshal(k.none); string(a) != string(b) {
						t.Errorf("%s: %s gives something out", name, k.name)
					}
				}
			case err != nil && k.name != "correct":
				t.Errorf("%s: %s: %v", name, k.name, err)
			}
		}
		if len(c.refused) == 7 && l.written(t) != before {
			t.Errorf("%s: something was published", name)
		}
	}
	l.refuse, l.Access, l.distrust[run.ID] = nil, permit{l.gate}, false
	must(t, os.RemoveAll(dir))
	for _, again := range []func() (refs.Object, error){inventory, mapping, importing, confirming} {
		_, err := again()
		must(t, err)
	}
}

// A match that is taken over into a new version is published again, and has to
// hold like a new one.
func TestCarriedMatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const secret = "0.682733560186"
	both := func() Import {
		r := sampleColumns(t)["confirmed"].request()
		r.Columns = append(r.Columns, ColumnImport{Label: "B", Statement: r.Columns[0].Statement})
		return r
	}
	for name, c := range map[string]struct {
		edit    func(l *lab, dir string, run refs.Ref)
		reason  string
		restore bool
	}{
		"nothing": {func(*lab, string, refs.Ref) {}, "", false},
		"trust":   {func(l *lab, _ string, r refs.Ref) { l.distrust[r.ID] = true }, "run_untrusted", false},
		"access": {func(l *lab, _ string, r refs.Ref) {
			l.refuse = func(_ string, targets []Target) error {
				if slices.ContainsFunc(targets, func(x Target) bool { return x.Run == r.ID }) {
					return errRevoked
				}
				return nil
			}
		}, "run_untrusted", false},
		"run": {func(l *lab, _ string, r refs.Ref) {
			at := filepath.Join(l.Runs, r.ID, "outputs/out/model.json")
			must(t, os.Chmod(at, 0600))
			must(t, os.WriteFile(at, []byte("{}"), 0600))
		}, "run_changed", false},
	} {
		for _, stage := range []string{"before", "import"} {
			t.Run(name+"/"+stage, func(t *testing.T) {
				t.Parallel()
				l := fresh(t)
				run, _ := withRuns(t, l, false)
				dir := l.project(t)
				o, _ := l.imported(t, both(), dir)
				if _, a := l.confirm(t, o.Ref, "A", run, dir); a.Status != Reproduced {
					t.Fatal(a.Status, a.Reasons)
				}
				if stage == "before" {
					c.edit(l, dir, run)
				} else {
					l.pause = func(at string) {
						if at == stage {
							c.edit(l, dir, run)
						}
					}
				}
				r := both()
				r.Head = Head{RequestID: "again", ID: o.Ref.ID, BaseVersion: 2}
				o, err := l.Import(ctx, study, me, r, dir)
				if stage == "import" && c.reason != "" && err != nil {
					return // a candidate was read before, so nothing at all is published
				}
				a := decode[OldTable](t, o, err).Columns[0]
				if c.reason == "" {
					if a.Status != Reproduced || a.Match == nil || len(a.Match.Checks) != 3 {
						t.Fatal(a)
					}
					return
				}
				if a.Status != Candidate || !slices.Equal(a.Reasons, []string{c.reason}) || strings.Contains(string(fieldOf(t, o.Content, "columns", 0, "match")), secret) {
					t.Fatal("carried on", a.Status, a.Reasons)
				}
				v, err := l.Table(ctx, study, o.Ref.ID, dir)
				must(t, err)
				if len(v.Table.Candidates) != 0 || v.Table.Columns[0].Status != Candidate {
					t.Fatal(v.Table)
				}
			})
		}
	}
	// The same when another column of the table is confirmed, with another run.
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	second := l.rerun(t, func(dir string, m map[string]any) { touch(t, dir, m) }, false)
	must(t, compare(filepath.Join(l.Runs, second.ID)))
	dir := l.project(t)
	o, _ := l.imported(t, both(), dir)
	l.confirm(t, o.Ref, "A", run, dir)
	l.distrust[run.ID] = true
	v, err := l.Table(ctx, study, o.Ref.ID, dir)
	must(t, err)
	a := v.Table.Columns[0]
	raw, _ := json.Marshal(a.Match)
	if a.Status != Candidate || strings.Contains(string(raw), secret) || slices.ContainsFunc(v.Table.Candidates, func(x Likely) bool { return x.Run == run }) {
		t.Fatal("the run that is refused is still shown", string(raw), v.Table.Candidates)
	}
	r := MatchRequest{Head: Head{RequestID: "b", ID: o.Ref.ID, BaseVersion: 2}, Column: "B", Run: second}
	p, err := l.Preview(ctx, study, r, dir)
	must(t, err)
	r.PreviewSHA256 = p.SHA256
	o, err = l.Confirm(ctx, study, me, r, dir)
	x := decode[OldTable](t, o, err)
	raw, _ = json.Marshal(x.Columns[0].Match)
	if x.Columns[0].Status != Candidate || strings.Contains(string(raw), secret) || x.Columns[1].Status != p.Status || x.Columns[1].Match == nil || slices.ContainsFunc(x.Candidates, func(x Likely) bool { return x.Run == run }) {
		t.Fatal("the confirmation of B published A again", x.Columns[0].Status, x.Columns[0].Reasons)
	}
	// It does not come back by itself.
	l.distrust[run.ID] = false
	if status, _ := l.now(t, o.Ref.ID, dir, "A"); status != Candidate {
		t.Fatal(status)
	}
}

// The run of column A changes while column B is confirmed with another one.
func TestCarriedWhileConfirming(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	second := l.rerun(t, func(dir string, m map[string]any) { touch(t, dir, m) }, false)
	must(t, compare(filepath.Join(l.Runs, second.ID)))
	r := sampleColumns(t)["confirmed"].request()
	r.Columns = append(r.Columns, ColumnImport{Label: "B", Statement: r.Columns[0].Statement})
	dir := l.project(t)
	o, _ := l.imported(t, r, dir)
	l.confirm(t, o.Ref, "A", run, dir)
	b := MatchRequest{Head: Head{RequestID: "b", ID: o.Ref.ID, BaseVersion: 2}, Column: "B", Run: second}
	p, err := l.Preview(ctx, study, b, dir)
	must(t, err)
	b.PreviewSHA256 = p.SHA256
	l.pause = func(at string) {
		if at == "confirm" {
			file := filepath.Join(l.Runs, run.ID, "outputs/out/model.json")
			must(t, os.Chmod(file, 0600))
			must(t, os.WriteFile(file, []byte("{}"), 0600))
		}
	}
	o, err = l.Confirm(ctx, study, me, b, dir)
	x := decode[OldTable](t, o, err)
	if a := x.Columns[0]; a.Status != Candidate || !slices.Equal(a.Reasons, []string{"run_changed"}) || len(a.Match.Checks) != 0 {
		t.Fatal(a.Status, a.Reasons)
	}
	if x.Columns[1].Status != p.Status || slices.ContainsFunc(x.Candidates, func(x Likely) bool { return x.Run == run }) {
		t.Fatal(x.Columns[1].Status, x.Candidates)
	}
}

// A run that does not agree is no candidate, but its numbers are shown by the
// match, and go when it changes before the table is stored again.
func TestCarriedWhileImporting(t *testing.T) {
	t.Parallel()
	for _, change := range []bool{false, true} {
		l := fresh(t)
		run, _ := withRuns(t, l, false)
		dir := write(t, t.TempDir(), map[string]string{"t.csv": "term,estimate,se,n\nxw,0.9,0.1,64\n"})
		r := Import{Head: Head{RequestID: "one"}, File: "t.csv", Focal: "xw"}
		o, x := l.imported(t, r, dir)
		if _, c := l.confirm(t, o.Ref, x.Columns[0].Label, run, dir); c.Status != Candidate || len(c.Match.Checks) != 3 {
			t.Fatal(c)
		}
		l.pause = func(at string) {
			if at == "import" && change {
				file := filepath.Join(l.Runs, run.ID, "outputs/out/model.json")
				must(t, os.Chmod(file, 0600))
				must(t, os.WriteFile(file, []byte("{}"), 0600))
			}
		}
		r.Head = Head{RequestID: "two", ID: o.Ref.ID, BaseVersion: 2}
		o, err := l.Import(context.Background(), study, me, r, dir)
		c := decode[OldTable](t, o, err).Columns[0]
		if c.Match == nil || change != (len(c.Match.Checks) == 0) || change != slices.Equal(c.Reasons, []string{"run_changed"}) {
			t.Fatal(change, c.Reasons, c.Match)
		}
	}
}

// fieldOf digs a part out of stored content.
func fieldOf(t testing.TB, raw json.RawMessage, at ...any) json.RawMessage {
	t.Helper()
	for _, k := range at {
		switch k := k.(type) {
		case string:
			var m map[string]json.RawMessage
			must(t, json.Unmarshal(raw, &m))
			raw = m[k]
		case int:
			var m []json.RawMessage
			must(t, json.Unmarshal(raw, &m))
			raw = m[k]
		}
	}
	return raw
}

// A mapped script is evidence only while the file is there, is the script of the
// run, and may be read.
func TestMappedFile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	script, err := os.ReadFile(samples + "models/base/estimate.py")
	must(t, err)
	edits := map[string]func(l *lab, dir string){
		"rewritten": func(_ *lab, dir string) { write(t, dir, map[string]string{"code/model.py": "x"}) },
		"removed":   func(_ *lab, dir string) { must(t, os.Remove(dir+"/code/model.py")) },
		"revoked": func(l *lab, _ string) {
			l.refuse = func(_ string, targets []Target) error {
				if slices.ContainsFunc(targets, func(x Target) bool { return x.Path == "code/model.py" }) {
					return errRevoked
				}
				return nil
			}
		},
	}
	for name, edit := range edits {
		for _, stage := range []string{"after the preview", "prepared", "confirm", "after"} {
			t.Run(name+"/"+stage, func(t *testing.T) {
				t.Parallel()
				l := fresh(t)
				run, _ := withRuns(t, l, false)
				dir := l.project(t)
				write(t, dir, map[string]string{"code/model.py": string(script)})
				r := sampleColumns(t)["confirmed"].request()
				r.Columns[0].Script = "code/model.py"
				_, err := l.MapScripts(ctx, study, me, ScriptMapping{RequestID: "map", Entries: []MappingEntry{{run, "estimate.py", "code/model.py"}}}, dir)
				must(t, err)
				o, _ := l.imported(t, r, dir)
				m := MatchRequest{Head: Head{RequestID: "m", ID: o.Ref.ID, BaseVersion: 1}, Column: "A", Run: run}
				p, err := l.Preview(ctx, study, m, dir)
				must(t, err)
				if p.Status != Reproduced || p.Bound.Script == nil {
					t.Fatal(p.Status, p.Reasons)
				}
				m.PreviewSHA256 = p.SHA256
				if stage == "after the preview" {
					edit(l, dir)
				}
				l.pause = func(at string) {
					if at == stage {
						edit(l, dir)
					}
				}
				_, err = l.Confirm(ctx, study, me, m, dir)
				l.pause = nil
				if stage != "after" {
					is(t, err, ErrPreview)
					return
				}
				must(t, err)
				if status, _ := l.now(t, o.Ref.ID, dir, "A"); status != Reproduced {
					t.Fatal(status)
				}
				edit(l, dir)
				if status, reasons := l.now(t, o.Ref.ID, dir, "A"); status != Candidate || !slices.Equal(reasons, []string{"script_changed"}) {
					t.Fatal(status, reasons)
				}
			})
		}
	}
}

// Three numbers belong together when the whole header says so.
func TestHeaderGroups(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	e, err := l.evidence(study, run, useTable)
	must(t, err)
	const row = "xw , 0.682733560186 , 0.122854862095 , 0.682733560186 , 0.122854862095\nN , 64 , - , 64 , -\n"
	const wide = "xw , 0.682733560186 , 0.122854862095 , 64 , 0.682733560186 , 0.122854862095 , 64\n"
	const page = "<table><tr><th>model</th><th colspan=2>A</th><th colspan=2>B</th></tr>\n<tr><td>term</td><td>estimate</td><td>se</td><td>estimate</td><td>se</td></tr>\n<tr><td> xw </td><td> 0.682733560186 </td><td> 0.122854862095 </td><td> 0.682733560186 </td><td> 0.122854862095 </td></tr>\n<tr><td> N </td><td> 64 </td><td> - </td><td> 64 </td><td> - </td></tr></table>"
	dir := write(t, t.TempDir(), map[string]string{
		"groups.csv": "model , A , A , B , B\nterm , estimate , se , estimate , se\n" + row,
		"same.csv":   "model , A , A , A , A\nterm , estimate , se , estimate , se\n" + row,
		"gaps.csv":   "model , A , , B ,\nterm , estimate , se , estimate , se\n" + row,
		"blank.csv":  "model , A , A , , B , B\nterm , estimate , se , n , estimate , se\nxw , 0.682733560186 , 0.122854862095 , 64 , 0.682733560186 , 0.122854862095\n",
		"names.csv":  "term , A , B\nxw , 0.682733560186 , 1\n , (0.122854862095) , 2\nfirms , 64 , 64\nStandard errors in parentheses , ,\n",
		"count.csv":  "model , A , A , A , B , B , B\nterm , estimate , se , n , estimate , se , n\n" + wide,
		"plain.csv":  "term , estimate , se , n\nxw , 0.682733560186 , 0.122854862095 , 64\n",
		"none.csv":   "xw , 0.682733560186 , 0.122854862095 , 64\ny , 0.1 , 0.2 , 64\n",
		"rows.csv":   "term , A , B\nxw , 0.682733560186 , 1\n , (0.1) , 2\nx , 0.5 , 1\n , (0.122854862095) , 2\nN , 64 , 64\nStandard errors in parentheses , ,\n",
		"spans.html": page,
	})
	p, err := l.open(dir)
	must(t, err)
	defer p.close()
	type at struct{ line, field int }
	for name, c := range map[string]struct {
		file            string
		estimate, se, n Spot
		read            [3]at
		reproduced      bool
	}{
		"one group":            {"groups.csv", Spot{3, 2}, Spot{3, 3}, Spot{4, 2}, [3]at{{3, 3}, {3, 5}, {4, 3}}, true},
		"other group":          {"groups.csv", Spot{3, 4}, Spot{3, 5}, Spot{4, 4}, [3]at{{3, 7}, {3, 9}, {4, 7}}, true},
		"error of B":           {"groups.csv", Spot{3, 2}, Spot{3, 5}, Spot{4, 2}, [3]at{{3, 3}, {3, 9}, {4, 3}}, false},
		"count of B":           {"groups.csv", Spot{3, 2}, Spot{3, 3}, Spot{4, 4}, [3]at{{3, 3}, {3, 5}, {4, 7}}, false},
		"groups of one name":   {"same.csv", Spot{3, 2}, Spot{3, 3}, Spot{4, 2}, [3]at{{3, 3}, {3, 5}, {4, 3}}, false},
		"a name left out":      {"gaps.csv", Spot{3, 2}, Spot{3, 3}, Spot{4, 2}, [3]at{{3, 3}, {3, 5}, {4, 3}}, false},
		"count beside":         {"count.csv", Spot{3, 2}, Spot{3, 3}, Spot{3, 4}, [3]at{{3, 3}, {3, 5}, {3, 7}}, true},
		"count beside B":       {"count.csv", Spot{3, 2}, Spot{3, 3}, Spot{3, 7}, [3]at{{3, 3}, {3, 5}, {3, 13}}, false},
		"count of nobody":      {"blank.csv", Spot{3, 2}, Spot{3, 3}, Spot{3, 4}, [3]at{{3, 3}, {3, 5}, {3, 7}}, false},
		"not called a count":   {"names.csv", Spot{2, 2}, Spot{3, 2}, Spot{4, 2}, [3]at{{2, 3}, {3, 2}, {4, 3}}, false},
		"no groups":            {"plain.csv", Spot{2, 2}, Spot{2, 3}, Spot{2, 4}, [3]at{{2, 3}, {2, 5}, {2, 7}}, true},
		"no header":            {"none.csv", Spot{1, 2}, Spot{1, 3}, Spot{1, 4}, [3]at{{1, 3}, {1, 5}, {1, 7}}, false},
		"error of another row": {"rows.csv", Spot{2, 2}, Spot{5, 2}, Spot{6, 2}, [3]at{{2, 3}, {5, 2}, {6, 3}}, false},
	} {
		file, err := p.table(context.Background(), c.file)
		must(t, err)
		r := sampleColumns(t)["confirmed"].request()
		r.File, r.Table = c.file, 1
		r.Columns[0].Cells = &Layout{Terms: []TermAt{{Name: "xw", Estimate: &c.estimate, SE: &c.se}}, N: &c.n}
		x, err := p.build(r, file)
		must(t, err)
		k, rule, d, n := *e, *e.manifest.Extract, *e.comparison, *e.comparison.NumericDetails
		n.Estimate.Reference.Line, rule.Estimate.EstimateField = c.read[0].line, c.read[0].field
		n.SE.Reference.Line, rule.Estimate.SEField = c.read[1].line, c.read[1].field
		n.N.Reference.Line, rule.N.Field = c.read[2].line, c.read[2].field
		k.reference, k.manifest.Extract, d.NumericDetails, k.comparison = x.Source.SHA256, &rule, &n, &d
		f, _ := weigh(x, x.Columns[0], &k, ScriptMap{}, file)
		if status, reasons := judge(f); c.reproduced != (status == Reproduced) || !c.reproduced && (status != NumericMatch || !slices.Equal(reasons, []string{"column"})) {
			t.Errorf("%s: %s %v", name, status, reasons)
		}
	}
	// A cell that spans a group names all of it.
	file, err := p.table(context.Background(), "spans.html")
	must(t, err)
	grid := file.tables[0]
	if !grid.together(Spot{3, 2}, Spot{3, 3}, Spot{4, 2}) || grid.together(Spot{3, 2}, Spot{3, 5}, Spot{4, 2}) || grid.together(Spot{3, 2}, Spot{3, 3}, Spot{4, 4}) {
		t.Error("the spans of the header are not used")
	}
}

// The source is proven by one input that all variables come from, as the run
// registers it.
func TestSourceProof(t *testing.T) {
	t.Parallel()
	inputs := []string{"panel.csv", "records.csv", "products.csv"}
	for name, c := range map[string]struct {
		data []string
		said string
		want string
	}{
		"the one": {[]string{"panel.csv"}, "panel.csv", ""}, "another input": {[]string{"panel.csv"}, "products.csv", "against"}, "no input": {[]string{"panel.csv"}, "x.csv", "against"},
		"one of two": {[]string{"panel.csv", "records.csv"}, "panel.csv", "open"}, "a third": {[]string{"panel.csv", "records.csv"}, "products.csv", "open"},
		"none of two": {[]string{"panel.csv", "records.csv"}, "x.csv", "open"}, "not known": {nil, "panel.csv", "open"}, "not known at all": {nil, "x.csv", "open"},
	} {
		e := &evidence{data: c.data}
		for _, f := range inputs {
			e.manifest.Files = append(e.manifest.Files, source(f, "input"))
		}
		if got := (Column{Statement: Statement{Source: c.said}}).data(e); got != c.want {
			t.Errorf("%s: %q", name, got)
		}
	}
	l := fresh(t)
	withRuns(t, l, false)
	o, _ := l.imported(t, sampleColumns(t)["confirmed"].request(), samples+"project")
	for name, c := range map[string]struct {
		edit   func(string) string
		status Status
	}{
		"as it was":      {func(s string) string { return s + "\n" }, Reproduced},
		"another schema": {func(s string) string { return strings.Replace(s, "ariadne.audit/v1", "ariadne.audit/v2", 1) }, NumericMatch},
		"a key twice": {func(s string) string {
			return strings.Replace(s, `"table": "panel.csv",`, `"table": "panel.csv", "table": "panel.csv",`, 2)
		}, NumericMatch},
		"no format": {func(s string) string { return strings.Replace(s, `"YYYY-MM"`, `"MM-YYYY"`, 1) }, NumericMatch},
		"no key":    {func(s string) string { return strings.Replace(s, "\"app\",\n        \"month\"", "\"app\"", 1) }, NumericMatch},
	} {
		run := l.rerun(t, func(dir string, m map[string]any) {
			touch(t, dir, m)
			b, err := os.ReadFile(dir + "/audit.json")
			must(t, err)
			text := c.edit(string(b))
			if text == string(b) {
				t.Fatal(name, "changes nothing")
			}
			must(t, os.WriteFile(dir+"/audit.json", []byte(text), 0600))
			register(m, "audit.json", text)
		}, false)
		must(t, compare(filepath.Join(l.Runs, run.ID)))
		p, err := l.Preview(context.Background(), study, MatchRequest{Head: Head{RequestID: "p", ID: o.Ref.ID, BaseVersion: 1}, Column: "A", Run: run}, samples+"project")
		must(t, err)
		if p.Status != c.status || c.status != Reproduced && !slices.Contains(p.Reasons, "source") {
			t.Errorf("%s: %s %v", name, p.Status, p.Reasons)
		}
	}
}

// register gives a changed file of a run its new digest.
func register(m map[string]any, name, text string) {
	for _, f := range m["files"].([]any) {
		if x := f.(map[string]any); x["path"] == name {
			x["sha256"] = fs.Hash([]byte(text))
			if sums, ok := m["reference"].(map[string]any)["file_sha256"].(map[string]any); ok && sums[name] != nil {
				sums[name] = x["sha256"]
			}
		}
	}
}

// A report is found by what it says and not by how it is written down.
func TestFitFound(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	withRuns(t, l, false)
	o, _ := l.imported(t, sampleColumns(t)["confirmed"].request(), samples+"project")
	const fit = `d["n"] = 63; s = json.dumps(d)`
	for name, c := range map[string]struct {
		change string
		status Status
		reason string
	}{
		"escaped":             {fit + `; open(p, "w").write(s.replace("fit/v1", "fit\\/v1")); p = "/dev/null"`, Candidate, "fit_different:xw.n"},
		"late and long":       {fit + `; k = json.dumps(d["schema"]); d.pop("schema"); s = json.dumps(d)[:-1]; f = open(p, "w"); f.write(s + ", \"pad\": ["); [f.write("\"" + "x" * 1048000 + "\", ") for i in range(65)]; f.write("0], \"schema\": " + k + "}"); f.close(); p = "/dev/null"`, Candidate, "fit_unread:xw.n"},
		"broken":              {fit + `; open(p, "w").write(s[:-1]); p = "/dev/null"`, Candidate, "fit_unread:xw.n"},
		"cut short":           {`open(p, "w").write("{\"n\": 63, "); p = "/dev/null"`, Candidate, "fit_unread:xw.n"},
		"a schema of its own": {`d = {"schema": {"like": d["schema"]}, "n": 63}`, Reproduced, ""},
		"long and not one":    {`d = {"schema": "another", "pad": ["x" * 1048000] * 65}`, Reproduced, ""},
		"inside another":      {`d = {"schema": "another", "about": {"schema": d["schema"]}, "n": 63}`, Reproduced, ""},
	} {
		run := l.fitted(t, c.change)
		p, err := l.Preview(context.Background(), study, MatchRequest{Head: Head{RequestID: "p", ID: o.Ref.ID, BaseVersion: 1}, Column: "A", Run: run}, samples+"project")
		must(t, err)
		if p.Status != c.status || c.reason != "" && !slices.Contains(p.Reasons, c.reason) {
			t.Errorf("%s: %s %v", name, p.Status, p.Reasons)
		}
	}
}

// Two counts that differ are a gap, and a term that is only called like a count
// is a term.
func TestCounts(t *testing.T) {
	t.Parallel()
	const note = "Standard errors in parentheses\n"
	dir := write(t, t.TempDir(), map[string]string{
		"two.csv":    ",A,B\nxw,0.683,0.7\n,(0.123),(0.2)\nN,64,64\nObservations,63,64\n" + note,
		"beside.csv": "term,estimate,se,n\nxw,0.683,0.123,64\nN,63,,\n",
		"term.csv":   ",A,B\nxw,0.683,0.7\n,(0.123),(0.2)\nn_children,0.5,0.6\n,(0.1),(0.2)\nN,64,64\n" + note,
		"term2.csv":  "term,estimate,se\nxw,0.683,0.123\nn_children,0.5,0.1\nN,64,\n",
	})
	for file, c := range map[string]struct{ label, reason string }{"two.csv": {"A", "conflict:n"}, "beside.csv": {"2", "conflict:n"}, "term.csv": {"A", "n_children"}, "term2.csv": {"2", "n_children"}} {
		l := fresh(t)
		run, _ := withRuns(t, l, false)
		r := Import{Head: Head{RequestID: file}, File: file, Outcome: "y", Focal: "xw", Columns: []ColumnImport{{Label: c.label, Statement: sampleColumns(t)["confirmed"].statement()}}}
		o, x := l.imported(t, r, dir)
		if strings.HasPrefix(file, "term") && (len(x.Columns[0].Terms) != 2 || x.Columns[0].Terms[1].SE == "" || x.Columns[0].N != "64") {
			t.Error(file, x.Columns[0])
		}
		_, k := l.confirm(t, o.Ref, c.label, run, dir)
		if k.Status == Reproduced || k.Status == NumericMatch || !strings.Contains(strings.Join(k.Reasons, " ")+fmt.Sprint(k.Terms), c.reason) {
			t.Error(file, k.Status, k.Reasons)
		}
		if file == "two.csv" && x.Columns[1].N != "64" {
			t.Error("two equal counts are no conflict", x.Columns[1])
		}
	}
	// The researcher has named one of the two.
	for _, at := range []Spot{{2, 4}, {3, 2}} {
		r := Import{Head: Head{RequestID: "given"}, File: "beside.csv", Focal: "xw", Columns: []ColumnImport{{Label: "A", Cells: &Layout{Terms: []TermAt{{Name: "xw", Estimate: &Spot{2, 2}, SE: &Spot{2, 3}}}, N: &at}}}}
		_, x := fresh(t).imported(t, r, dir)
		if c := x.Columns[0]; c.N != "" || len(c.Conflicts) != 2 {
			t.Error(at, c)
		}
	}
}

// The words of both runs come before names that are the same by chance.
func TestCrossedNames(t *testing.T) {
	t.Parallel()
	older := refs.Ref{Study: study, Kind: "run", ID: "old", SHA256: "1"}
	newer := refs.Ref{Study: study, Kind: "run", ID: "new", SHA256: "2"}
	entry := func(r refs.Ref, from, to string) Mapped { return Mapped{Run: r, RunPath: from, DirPath: to} }
	for name, c := range map[string]struct {
		has     []string
		entries []Mapped
		want    string
	}{
		"crossed":          {[]string{"a.py", "b.py"}, []Mapped{entry(older, "a.py", "b.py"), entry(newer, "a.py", "b.py"), entry(newer, "b.py", "c.py")}, "a.py"},
		"two for one":      {[]string{"a.py", "b.py"}, []Mapped{entry(older, "a.py", "x.py"), entry(newer, "a.py", "x.py"), entry(newer, "b.py", "x.py")}, ""},
		"both names there": {[]string{"a.py", "b.py"}, []Mapped{entry(older, "a.py", "b.py")}, ""},
		"moved away":       {[]string{"b.py"}, []Mapped{entry(older, "a.py", "b.py"), entry(newer, "b.py", "c.py")}, ""},
		"by its new name":  {[]string{"b.py"}, []Mapped{entry(older, "a.py", "b.py")}, "b.py"},
		"by its old name":  {[]string{"a.py"}, []Mapped{entry(older, "a.py", "b.py")}, "a.py"},
		"said and by name": {[]string{"a.py", "b.py"}, []Mapped{entry(older, "a.py", "b.py"), entry(newer, "a.py", "b.py")}, "a.py"},
		"nobody said":      {[]string{"a.py", "b.py"}, nil, "a.py"},
		"none":             {[]string{"c.py"}, nil, ""},
	} {
		e := &evidence{run: newer}
		for _, f := range c.has {
			e.manifest.Files = append(e.manifest.Files, source(f, "script"))
		}
		for range 2 {
			if got := (ScriptMap{Entries: c.entries}).renamed(older, "a.py", e); got != c.want {
				t.Errorf("%s: %q", name, got)
			}
			slices.Reverse(c.entries)
		}
	}
}

// Uses that cannot be told are reported as such, and not as missing files.
func TestUsesUndecided(t *testing.T) {
	t.Parallel()
	dir := write(t, t.TempDir(), map[string]string{"clean.do": "", "sub/real.csv": "", "nested.csv": "",
		"a.py": "open('out.csv', mode='w' if fresh else 'wb')\nopen('late.csv', m)\nopen('some.csv', *how)\npd.read_csv(open('nested.csv'))\npd.read_csv(open('gone1.csv'))\nopen('gone2.csv', 'rb')\nopen('made.csv', 'x')\nopen('perhaps.csv', encoding='u', **how)\n",
		"b.R":  "obj$ read.csv('argument.csv')\nmy.read.csv('argument3.csv')\nobj @\n read.csv('argument2.csv')\nutils :: read.csv('gone3.csv')\nread.csv(file('gone4.csv'))\nx = c(readLines('gone5.txt'))\n",
		"c.do": "do clean.do using argument\nrun \"clean\" using argument.do\ninclude gone6 x y\nuse id using gone7\n",
	})
	x := fresh(t).register(t, dir)
	var missing []string
	for _, m := range x.Missing {
		missing = append(missing, m.Path)
	}
	equal(t, missing, []string{"gone1.csv", "gone2.csv", "gone3.csv", "gone5.txt", "gone6.do", "gone7.dta"})
	got := map[string]string{}
	for _, u := range x.Undecided {
		got[fmt.Sprint(u.Script, ":", u.Line)] = u.Reason
	}
	for _, at := range []string{"a.py:1", "a.py:2", "a.py:3", "a.py:8"} {
		if got[at] != "mode" {
			t.Error(at, got[at])
		}
	}
	if i := slices.IndexFunc(x.Files, func(f File) bool { return f.Path == "nested.csv" }); x.Files[i].Class != Raw {
		t.Error("the call inside a call is not seen", x.Files[i])
	}
}

// A file that is named goes through the same limits and rules as one that is
// found.
func TestNamedFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	deep := func(n int) string { return strings.Repeat("d/", n) }
	const table = "term,estimate,se\nx,1.5,0.5\n"
	dir := write(t, t.TempDir(), map[string]string{deep(48) + "t.csv": table, deep(48) + "s.py": "x"})
	small := standard
	l.limits = &small
	base := 0
	entrances := map[string]func(rel string) error{
		"register": func(string) error {
			base++
			_, err := l.Register(ctx, study, me, Registration{Head: Head{RequestID: "r" + strconv.Itoa(base)}}, dir)
			return err
		},
		"tables": func(rel string) error { _, err := l.Tables(ctx, study, dir, rel+"t.csv"); return err },
		"import": func(rel string) error {
			base++
			_, err := l.Import(ctx, study, me, Import{Head: Head{RequestID: "i" + strconv.Itoa(base)}, File: rel + "t.csv", Focal: "x"}, dir)
			return err
		},
		"map": func(rel string) error {
			base++
			now, _, err := l.ScriptMap(study)
			must(t, err)
			_, err = l.MapScripts(ctx, study, me, ScriptMapping{RequestID: "m" + strconv.Itoa(base), BaseVersion: now.Version, Entries: []MappingEntry{{run, "estimate.py", rel + "s.py"}}}, dir)
			return err
		},
	}
	for name, enter := range entrances {
		if err := enter(deep(48)); err != nil {
			t.Error("48", name, err)
		}
	}
	write(t, dir, map[string]string{deep(49) + "t.csv": table, deep(49) + "s.py": "x"})
	before := l.written(t)
	for name, enter := range entrances {
		var limit *Limit
		if err := enter(deep(49)); !errors.As(err, &limit) {
			t.Error("49", name, err)
		}
	}
	dir = write(t, t.TempDir(), map[string]string{"C:/t.csv": table, "C:/s.py": "x", "c/t.csv": table})
	for _, name := range []string{"tables", "import", "map"} {
		if err := entrances[name]("C:/"); !errors.Is(err, refs.ErrInvalid) {
			t.Error("C:", name, err)
		}
	}
	if l.written(t) != before {
		t.Error("something was published")
	}
	must(t, entrances["import"]("c/"))
}

// The first difference is the one that a plain comparison of the lines finds,
// wherever the blocks end.
func TestFirstDifference(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fill := func(n int) string { return "head," + strings.Repeat("x", n-5) }
	rows := strings.Repeat("0123456\n", blockBytes/8) // one block
	pairs := [][2]string{
		{"a\nb\nc", "a\nb\nd"}, {"a\n", "a"}, {"a\nb\n", "a\n"}, {"", "a\n"}, {"a\n", "a\n\n"},
		{rows + "a\n", rows + "b\n"}, {rows, rows + "b\n"}, {rows + "a\n", rows}, {rows + rows + "a", rows + rows}, {rows[:blockBytes-3] + "ab\n", rows[:blockBytes-3] + "ac\n"},
		{"k\n" + fill(blockBytes+100) + "1\n", "k\n" + fill(blockBytes+100) + "2\n"}, {fill(3*blockBytes) + "1", fill(3*blockBytes) + "2"},
		{rows[:blockBytes-2] + "ab" + "cd\n", rows[:blockBytes-2] + "ac" + "cd\n"}, {rows[:blockBytes-2] + "ab" + "cd\n", rows[:blockBytes-2] + "ab" + "ce\n"},
	}
	for i, c := range pairs {
		dir := write(t, t.TempDir(), map[string]string{"a/t.csv": c[0], "b/t.csv": c[1]})
		p, err := fresh(t).open(dir)
		must(t, err)
		defer p.close()
		x, err := p.pass(ctx, true)
		must(t, err)
		a, b := strings.Split(c[0], "\n"), strings.Split(c[1], "\n")
		want := Difference{Line: 1}
		for want.Line < min(len(a), len(b)) && a[want.Line-1] == b[want.Line-1] {
			want.Line++
		}
		want.First, want.Here = x.excerpt([]byte(a[want.Line-1])), x.excerpt([]byte(b[want.Line-1]))
		first, one, two := &original{path: "a/t.csv"}, Namesake{Path: "a/t.csv"}, Namesake{Path: "b/t.csv"}
		must(t, x.compare(ctx, &one, first))
		must(t, x.compare(ctx, &two, first))
		if two.Difference == nil || *two.Difference != want {
			t.Errorf("%d: %+v, want %+v", i, two.Difference, want)
		}
		// Nothing is shown of a first file that is another one by now.
		if c[0] == "" {
			continue
		}
		write(t, dir, map[string]string{"a/t.csv": strings.Repeat("z", len(c[0]))})
		two = Namesake{Path: "b/t.csv"}
		must(t, x.compare(ctx, &two, first))
		if two.Difference != nil && strings.Contains(two.Difference.First, "z") || two.Difference == nil && !x.other["a/t.csv"] {
			t.Errorf("%d: %+v", i, two.Difference)
		}
	}
}

// The work grows with the size of what is read, and not with its square. Nothing
// runs beside this test, or its allocations would count as well.
func TestWork(t *testing.T) {
	allocated := func(text string) uint64 {
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		tables, err := parse("a.csv", []byte(text), standard.cells)
		must(t, err)
		tables[0].detect("x")
		runtime.ReadMemStats(&b)
		return b.TotalAlloc - a.TotalAlloc
	}
	for name, text := range map[string]func(n int) string{
		"wide": func(n int) string { return strings.Repeat("x,", n) + "\n" },
		"headers": func(n int) string {
			return "t" + several(n, ",estimate_%d,se_%d") + "\nx" + several(n, ",%d.5,%d.1") + "\n"
		},
	} {
		one, four := allocated(text(4_000)), allocated(text(16_000))
		if four > 6*one {
			t.Errorf("%s: %d and %d bytes for four times the cells", name, one, four)
		}
	}
	// The first of several files of one name is not read again for each other.
	read := func(others int) int64 {
		files := map[string]string{"a/t.csv": "k\n" + strings.Repeat("0123456789\n", 200_000)}
		for i := range others {
			files[fmt.Sprintf("b%d/t.csv", i)] = fmt.Sprintf("k\n%d\n", i)
		}
		l := fresh(t)
		p, err := l.open(write(t, t.TempDir(), files))
		must(t, err)
		defer p.close()
		x, err := p.pass(context.Background(), true)
		must(t, err)
		var list []File
		for rel := range files {
			list = append(list, File{Path: rel, Bytes: x.files[rel].bytes, SHA256: x.files[rel].sha256})
		}
		slices.SortFunc(list, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
		g, err := x.namesakes(context.Background(), list)
		must(t, err)
		if len(g) != 1 || len(g[0].Files) != others+1 || g[0].Files[1].Difference == nil || g[0].Files[1].Difference.First != "0123456789" {
			t.Fatal(g)
		}
		return x.compared
	}
	if one, many := read(2), read(40); many > one+40*2*blockBytes {
		t.Errorf("%d bytes for 2 files and %d for 40", one, many)
	}
}

func several(n int, format string) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, format, i, i)
	}
	return b.String()
}

func source(name, role string) baseline.Source {
	return baseline.Source{Path: name, Role: role, SHA256: fs.Hash([]byte(name))}
}

// Only a plain statement in words that belong to this table and are seen says
// what its brackets hold.
func TestNoteContext(t *testing.T) {
	t.Parallel()
	const note = "Standard errors in parentheses"
	page := func(inside, after string) string {
		return "<table>" + inside + "<tr><td></td><td>(1)</td></tr><tr><td>x</td><td>0.5</td></tr><tr><td></td><td>(0.1)</td></tr><tr><td>N</td><td>10</td></tr></table>" + after
	}
	csv := func(note string) string { return ",(1),(2)\nx,0.5,0.6\n,(0.1),(0.2)\nN,10,11\n" + note + "\n" }
	tex := func(before, after string) string {
		return `\begin{table}` + before + `\begin{tabular}{lc} & (1) \\ x & 0.5 \\ & (0.1) \\ N & 10 \end{tabular}` + after + `\end{table}`
	}
	for name, c := range map[string]struct {
		file, text string
		want       bool
	}{
		"statement":           {"a.csv", csv(note + "."), true},
		"this table":          {"a.csv", csv("This table has standard errors in parentheses"), true},
		"question":            {"a.csv", csv("Are standard errors in parentheses? No."), false},
		"question alone":      {"a.csv", csv("Are standard errors in parentheses?"), false},
		"Chinese question":    {"a.csv", csv("括号内是标准误吗？"), false},
		"taken back":          {"a.csv", csv(note + ". No."), false},
		"taken back below":    {"a.csv", csv(note + "\nNo."), false},
		"perhaps":             {"a.csv", csv("Whether standard errors are in parentheses is unknown"), false},
		"another table":       {"a.csv", csv("Table 2 has standard errors in parentheses"), false},
		"caption":             {"a.html", page("<caption>"+note+"</caption>", ""), true},
		"last row":            {"a.html", page("<tr><td colspan=2>"+note+"</td></tr>", ""), true},
		"elsewhere on a page": {"a.html", page("", "<p>Table 2 (not shown): "+note+".</p>"), false},
		"below on a page":     {"a.html", page("", "<p>"+note+"</p>"), false},
		"tex note":            {"a.tex", tex("", `\par\footnotesize `+note), true},
		"tex caption":         {"a.tex", tex(`\caption{Results. `+note+`.}\label{tab:x}`, ""), true},
		"tex label":           {"a.tex", tex(`\label{`+note+`}`, ""), false},
		"tex reference":       {"a.tex", tex("", `\ref{`+note+`}`), false},
		"tex own command":     {"a.tex", tex("", `\mystery{`+note+`}`), false},
		"tex outside":         {"a.tex", tex("", "") + note, false},
	} {
		tables, err := parse(c.file, []byte(c.text), 1000)
		must(t, err)
		list, err := tables[0].detect("")
		if err != nil || len(list) == 0 || len(list[0].Terms) != 1 {
			t.Errorf("%s: %v %+v", name, err, list)
			continue
		}
		if got := !list[0].Terms[0].guess; got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// What a reader of the page may not see is not used, also when the page says so
// in an unusual way.
func TestSeenOrNot(t *testing.T) {
	t.Parallel()
	const body = `<tr><td>x</td><td>0.5</td><td>0.1</td></tr></table>`
	const head = `<table><tr><th>term</th><th>estimate</th><th>se</th></tr>`
	for name, c := range map[string]struct {
		text string
		want bool // whether the estimate can be read
	}{
		"plain":                {head + body, true},
		"sheet":                {`<link rel="stylesheet" href="a.css">` + head + body, false},
		"sheet encoded":        {`<link rel="style&#115;heet" href="a.css">` + head + body, false},
		"sheet behind a >":     {`<link title="a>b" rel="stylesheet" href="a.css">` + head + body, false},
		"sheet below":          {head + body + `<link rel=StyleSheet href=a.css>`, false},
		"other link":           {`<link rel="icon" href="stylesheet.png">` + head + body, true},
		"harmless style":       {`<style>td{/* display:none */text-align:center;padding:0}</style>` + head + body, true},
		"style from elsewhere": {`<style>@import "a.css";</style>` + head + body, false},
		"sheet of the page":    {`<?xml-stylesheet href="a.css"?>` + head + body, false},
		"sheet without script": {`<noscript><link rel=stylesheet href=a.css></noscript>` + head + body, false},
		"white":                {head + strings.Replace(body, "0.5", "<font color=white>0.5</font>", 1), false},
		"folded":               {"<details>" + head + body + "</details>", false},
		"turned around":        {"<div dir=rtl>" + head + body + "</div>", false},
		"left to right":        {"<div dir=ltr>" + head + body + "</div>", true},
		"popover":              {"<div popover>" + head + body + "</div>", false},
		"style on a class":     {`<style>.n{display:none}</style>` + head + body, false},
		"style off the page":   {`<style>td{left:-999px}</style>` + head + body, false},
		"style with a comment": {`<style>td{display:/**/none}</style>` + head + body, false},
		"cell with a comment":  {head + strings.Replace(body, "<td>0.5", `<td style="display:/**/none">0.5`, 1), false},
		"cell half read":       {head + strings.Replace(body, "<td>0.5", `<td style="color:#fff">0.5`, 1), false},
		"cell centred":         {head + strings.Replace(body, "<td>0.5", `<td style="text-align: center">0.5`, 1), true},
		"hidden header":        {strings.Replace(head, "<th>se", "<th hidden>se", 1) + body, false},
		"hidden name":          {head + strings.Replace(body, "<td>x", "<td hidden>x", 1), false},
	} {
		tables, err := parse("a.html", []byte(c.text), 1000)
		must(t, err)
		got := false
		if list, err := tables[0].detect(""); err == nil && len(list) == 1 && len(list[0].Terms) == 1 {
			p := &project{path: "/none", given: "/none"}
			x, err := p.column(tables[0], list[0], nil, map[Spot]bool{})
			must(t, err)
			got = x.Terms[0].Estimate == "0.5" && x.Terms[0].SE == "0.1"
		}
		if got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// A count whose name is hidden is no count, and neither is a hidden caption a note.
func TestHiddenNames(t *testing.T) {
	t.Parallel()
	const body = "<tr><td></td><td>(1)</td></tr><tr><td>x</td><td>0.5</td></tr><tr><td></td><td>(0.1)</td></tr><tr><td%s>N</td><td>10</td></tr></table>"
	for name, c := range map[string]struct {
		name, caption string
		n             string
		guess         bool
	}{
		"seen": {"", "", "10", false}, "count": {" hidden", "", "", false}, "caption": {"", " hidden", "10", true},
		"part of the caption": {"", "><s></s", "10", true},
	} {
		tables, err := parse("a.html", []byte("<table><caption"+c.caption+">Standard errors in parentheses</caption>"+fmt.Sprintf(body, c.name)), 1000)
		must(t, err)
		list, err := tables[0].detect("")
		must(t, err)
		x, err := (&project{path: "/none", given: "/none"}).column(tables[0], list[0], nil, map[Spot]bool{})
		must(t, err)
		if x.N != c.n || list[0].Terms[0].guess != c.guess {
			t.Error(name, x.N, list[0].Terms[0].guess)
		}
	}
}

// A row that does not have the cells that the header has gives no numbers,
// whatever the format is.
func TestRowWidths(t *testing.T) {
	t.Parallel()
	tex := func(row string) string {
		return `\begin{tabular}{lccc} term & estimate & se \\ w & 1.5 & 0.2 \\ ` + row + ` \\ \end{tabular}`
	}
	page := func(row string) string {
		return `<table><tr><td>term</td><td>estimate</td><td>se</td></tr><tr><td>w</td><td>1.5</td><td>0.2</td></tr><tr>` + row + `</tr></table>`
	}
	for name, c := range map[string]struct {
		file, text string
		want       bool
	}{
		"csv":              {"a.csv", "term,estimate,se\nw,1.5,0.2\nx,0.5,0.1\n", true},
		"csv blank behind": {"a.csv", "term,estimate,se\nw,1.5,0.2\nx,0,683,\n", false},
		"csv all blank":    {"a.csv", "term,estimate,se,\nw,1.5,0.2,\nx,0.5,0.1,\n", true},
		"csv too few":      {"a.csv", "term,estimate,se\nw,1.5,0.2\nx,0.5\n", false},
		"tex":              {"a.tex", tex("x & 0.5 & 0.1"), true},
		"tex too many":     {"a.tex", tex("x & 0 & 683 & 0.1"), false},
		"html":             {"a.html", page("<td>x</td><td>0.5</td><td>0.1</td>"), true},
		"html too many":    {"a.html", page("<td>x</td><td>0</td><td>683</td><td>0.1</td>"), false},
		"html one cell":    {"a.html", page("<td>x</td><td colspan=2>0.5</td>"), false},
		"html span":        {"a.html", page("<td>x</td><td colspan=2>0</td><td>683</td>"), false},
	} {
		tables, err := parse(c.file, []byte(c.text), 1000)
		must(t, err)
		list, err := tables[0].detect("")
		must(t, err)
		x, err := (&project{path: "/none", given: "/none"}).column(tables[0], list[0], nil, map[Spot]bool{})
		must(t, err)
		if len(x.Terms) != 2 || x.Terms[0].Estimate != "1.5" {
			t.Errorf("%s: the other row is lost: %+v", name, x)
			continue
		}
		got := x.Terms[1].Estimate != "" || x.Terms[1].SE != ""
		if got != c.want || !got && len(x.Unclear) == 0 {
			t.Errorf("%s: %+v %v", name, x.Terms[1], x.Unclear)
		}
	}
}
