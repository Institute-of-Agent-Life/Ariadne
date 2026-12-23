package inventory

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

type expected struct {
	Inventory struct {
		Same_Name  [][]string
		Duplicates [][]string
		Missing    []string
		Skipped    []string
		Scripts    map[string]string
	}
	Old map[string]json.RawMessage
}

func answers(t testing.TB) (x expected) {
	t.Helper()
	b, err := os.ReadFile(samples + "expected.json")
	must(t, err)
	must(t, json.Unmarshal(b, &x))
	return x
}

// state is size, time and digest of all that may be read below a directory.
func state(t testing.TB, dir string) map[string][3]any {
	t.Helper()
	out := map[string][3]any{}
	must(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && hidden(d.Name()) {
			return filepath.SkipDir
		}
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

func paths(list []Skipped) (out []string) {
	for _, k := range list {
		out = append(out, k.Path)
	}
	return out
}

func TestSampleProject(t *testing.T) {
	t.Parallel()
	l, want := fresh(t), answers(t).Inventory
	before := state(t, samples+"project")
	x := l.register(t, samples+"project")
	equal(t, state(t, samples+"project"), before)
	if !x.Unchanged || len(x.Changes) != 0 {
		t.Fatal(x.Changes)
	}
	var names [][]string
	for _, g := range x.SameName {
		var group []string
		for _, f := range g.Files {
			group = append(group, f.Path)
		}
		names = append(names, group)
		if g.Status != "candidate" || g.Designated != nil {
			t.Fatal("only the researcher says which one counts", g)
		}
	}
	equal(t, names, want.Same_Name)
	equal(t, x.Duplicates, want.Duplicates)
	equal(t, paths(x.Skipped), want.Skipped)
	var missing []string
	for _, m := range x.Missing {
		missing = append(missing, m.Path)
	}
	equal(t, missing, want.Missing)
	classes := map[string]Class{}
	for _, f := range x.Files {
		classes[f.Path] = f.Class
		b, err := os.ReadFile(samples + "project/" + f.Path)
		must(t, err)
		if f.SHA256 != fs.Hash(b) || f.Bytes != int64(len(b)) || f.ClassBasis == "" || f.Modified.IsZero() {
			t.Fatal(f)
		}
	}
	equal(t, classes, map[string]Class{"a/analyse.R": Script, "a/old.csv": Result, "b/analyse.R": Script, "b/old.csv": Result,
		"new.R": Script, "raw.dta": Unknown, "scan.pbm": Result, "table.tex": Result})
	if len(x.Undecided) != 3 || x.Undecided[0].Reason != "variable" || x.Undecided[0].Script != "a/analyse.R" {
		t.Fatal(x.Undecided)
	}
	// What differs is shown, so that nobody takes one table for the other.
	old := x.SameName[1].Files
	if *old[0].Lines != 4 || !strings.HasPrefix(old[0].Header, "term , estimate_A") || old[0].Difference != nil ||
		old[1].Difference.Line != 3 || !strings.Contains(old[1].Difference.First, "64") || !strings.Contains(old[1].Difference.Here, "65") {
		t.Fatal(old)
	}
}

func TestNeverEntersHidden(t *testing.T) {
	t.Parallel()
	const private = "SYNTHETIC-PRIVATE-VALUE"
	dir := write(t, t.TempDir(), map[string]string{"a.csv": "x\n1\n", "Secrets/k.csv": private, "sub/SECRETS/k.csv": private,
		".git/config": private, ".GIT2": private, ".env": private, "._a.csv": private, "secrets.csv": "y\n"})
	must(t, os.Symlink("Secrets", filepath.Join(dir, "open")))
	must(t, os.Symlink("Secrets/k.csv", filepath.Join(dir, "k.csv")))
	l := fresh(t)
	x := l.register(t, dir)
	equal(t, x.Skipped, []Skipped{{".GIT2", "hidden"}, {".env", "hidden"}, {".git", "hidden"}, {"Secrets", "hidden"}, {"k.csv", "symlink"}, {"open", "symlink"}, {"sub/SECRETS", "hidden"}})
	if len(x.Files) != 2 || x.Files[1].Path != "secrets.csv" || x.AppleDouble != 1 {
		t.Fatal(x.Files, x.AppleDouble)
	}
	if all := l.written(t); strings.Contains(all, private) || strings.Contains(all, fs.Hash([]byte(private))) {
		t.Fatal("something of a hidden file was stored")
	}
	must(t, os.Symlink(filepath.Join(dir, "Secrets"), filepath.Join(dir, "plain")))
	write(t, dir, map[string]string{".private/a.csv": "x"})
	for _, at := range []string{"Secrets", "secrets", "sub/SECRETS", ".git", ".private", "plain", "Secrets/../Secrets"} {
		_, err := l.Register(context.Background(), study, me, Registration{Head: Head{RequestID: "h"}}, filepath.Join(dir, at))
		is(t, err, ErrHidden)
	}
	p, err := l.open(dir)
	must(t, err)
	defer p.close()
	for at, want := range map[string]error{"Secrets/k.csv": ErrHidden, "sub/secrets/k.csv": ErrHidden, ".env": ErrHidden, "open/k.csv": ErrLink, "k.csv": ErrLink,
		"A.csv": ErrMissing, "sub": ErrSpecial, "a.csv/x": ErrSpecial, "../a.csv": refs.ErrInvalid, "/a.csv": refs.ErrInvalid} {
		if f, err := p.file(at); f != nil || !errors.Is(err, want) {
			t.Fatal(at, err)
		}
	}
}

func TestChangesDuringRegistration(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		stage string
		edit  func(dir string) error
		want  []FileChange
	}{
		"content of the same size and time": {"first", func(d string) error {
			info, err := os.Stat(d + "/a.csv")
			return errors.Join(err, os.WriteFile(d+"/a.csv", []byte("y\n2\n"), 0600), os.Chtimes(d+"/a.csv", time.Time{}, info.ModTime()))
		}, []FileChange{{"a.csv", "changed"}}},
		"time only": {"compared", func(d string) error { return os.Chtimes(d+"/a.csv", time.Time{}, time.Unix(1, 0)) }, []FileChange{{"a.csv", "changed"}}},
		"added":     {"first", func(d string) error { return os.WriteFile(d+"/b.csv", nil, 0600) }, []FileChange{{"b.csv", "added"}}},
		"removed":   {"first", func(d string) error { return os.Remove(d + "/a.csv") }, []FileChange{{"a.csv", "removed"}}},
		"exchanged for a link": {"first", func(d string) error {
			return errors.Join(os.Remove(d+"/a.csv"), os.Symlink("sub/c.csv", d+"/a.csv"))
		}, []FileChange{{"a.csv", "changed"}, {"a.csv", "removed"}}},
		"folder": {"first", func(d string) error { return os.Mkdir(d+"/new", 0700) }, []FileChange{{"new", "added"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := write(t, t.TempDir(), map[string]string{"a.csv": "x\n1\n", "sub/c.csv": "z\n"})
			l := fresh(t)
			l.pause = func(stage string) {
				if stage == c.stage {
					must(t, c.edit(dir))
				}
			}
			x := l.register(t, dir)
			equal(t, x.Changes, c.want)
			if x.Unchanged {
				t.Fatal("a changed directory was called unchanged")
			}
		})
	}
	t.Run("while a file is read", func(t *testing.T) {
		t.Parallel()
		dir := write(t, t.TempDir(), map[string]string{"a.csv": strings.Repeat("x\n", 1<<20)})
		f, err := os.OpenFile(dir+"/a.csv", os.O_RDWR|os.O_APPEND, 0)
		must(t, err)
		defer f.Close()
		// The context is asked between two parts of a file, so it can change the file.
		ctx := &meddler{Context: context.Background(), edit: func() { _, err := f.WriteString("more\n"); must(t, err) }, after: 4}
		r, err := digest(ctx, f, 0)
		must(t, err)
		if r.steady {
			t.Fatal("a file that grew was called steady")
		}
	})
}

type meddler struct {
	context.Context
	edit  func()
	after int
}

func (m *meddler) Err() error {
	if m.after--; m.after == 0 {
		m.edit()
	}
	return nil
}

func TestLimits(t *testing.T) {
	t.Parallel()
	dir := write(t, t.TempDir(), map[string]string{"a.csv": "12345678", "d/e/f/b.csv": "1234"})
	big := write(t, t.TempDir(), map[string]string{"huge.csv": ""})
	must(t, os.Truncate(big+"/huge.csv", 32<<30)) // sparse
	small := limits{entries: 5, depth: 3, file: 8, total: 12}
	for name, c := range map[string]struct {
		dir  string
		edit func(*limits)
		path string
	}{
		"entries": {dir, func(m *limits) { m.entries = 4 }, ""},
		"depth":   {dir, func(m *limits) { m.depth = 2 }, "d/e/f"},
		"file":    {dir, func(m *limits) { m.file = 7 }, "a.csv"},
		"total":   {dir, func(m *limits) { m.total = 11 }, "d/e/f/b.csv"},
		"none":    {dir, func(*limits) {}, ""},
		"sparse":  {big, func(m *limits) { *m = standard }, "huge.csv"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l, m := fresh(t), small
			c.edit(&m)
			l.limits = &m
			_, err := l.Register(context.Background(), study, me, Registration{Head: Head{RequestID: "r"}}, c.dir)
			if name == "none" {
				must(t, err)
				return
			}
			var limit *Limit
			if !errors.As(err, &limit) || limit.Path != c.path || strings.Contains(err.Error(), c.dir) {
				t.Fatal(err)
			}
			if _, err = l.Journal.Status(study, "r"); !errors.Is(err, refs.ErrNotFound) {
				t.Fatal("part of a directory was registered")
			}
		})
	}
}

func TestSpecialFiles(t *testing.T) {
	t.Parallel()
	dir := write(t, t.TempDir(), map[string]string{"a.csv": "x\n", "shut.csv": "y\n", "closed/b.csv": "z\n"})
	must(t, syscall.Mkfifo(dir+"/pipe.csv", 0600))
	must(t, os.Chmod(dir+"/shut.csv", 0))
	must(t, os.Chmod(dir+"/closed", 0))
	t.Cleanup(func() { os.Chmod(dir+"/closed", 0700) })
	done := make(chan Inventory, 1)
	l := fresh(t)
	go func() { done <- l.register(t, dir) }()
	select {
	case x := <-done:
		equal(t, x.Skipped, []Skipped{{"closed", "unreadable"}, {"pipe.csv", "special"}, {"shut.csv", "unreadable"}})
		if len(x.Files) != 1 {
			t.Fatal(x.Files)
		}
	case <-time.After(time.Minute):
		t.Fatal("waits for a pipe")
	}
}

func TestNoAbsolutePaths(t *testing.T) {
	t.Parallel()
	dir := write(t, filepath.Join(t.TempDir(), "with a space"), map[string]string{
		"a/s.R": "setwd('/home/someone/My Study')\nx <- read.csv(\"/home/someone/My Study/x.csv\")\n",
		"b/s.R": "setwd('~/other place')\nread.csv('C:\\\\data\\\\y.csv')\n", "a/n.csv": "from /home/someone/x.csv\n1\n", "b/n.csv": "from D:\\work\\x.csv\n1\n",
	})
	link := filepath.Join(t.TempDir(), "link")
	must(t, os.Symlink(dir, link))
	write(t, dir, map[string]string{"a/p.txt": dir + "/x\n", "b/p.txt": link + "/x\n"})
	l := fresh(t)
	x := l.register(t, link)
	all := l.written(t)
	real, err := filepath.EvalSymlinks(dir)
	must(t, err)
	for _, part := range []string{dir, link, real, "with a", "a space", "someone", "My Study", "other place", "work", "data"} {
		if strings.Contains(all, part) {
			t.Fatalf("%s was stored", part)
		}
	}
	for _, u := range x.Undecided {
		if u.Reason != "absolute" {
			t.Fatal(u)
		}
	}
	if len(x.Undecided) != 2 || len(x.Missing) != 0 {
		t.Fatal(x.Undecided, x.Missing)
	}
	for _, at := range []string{dir + "/none", dir + "/a/p.txt"} {
		_, err := l.Register(context.Background(), study, me, Registration{Head: Head{RequestID: "e"}}, at)
		if err == nil || strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "none") {
			t.Fatal(err)
		}
	}
	_, err = l.Register(context.Background(), study, me, Registration{Head: Head{RequestID: "l"}, Label: "at " + dir}, dir)
	is(t, err, refs.ErrInvalid)
}

func TestStoreInsideDirectory(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	for _, dir := range []string{l.home, filepath.Dir(l.home)} {
		_, err := l.Register(context.Background(), study, me, Registration{Head: Head{RequestID: "r"}}, dir)
		is(t, err, ErrInside)
	}
}

func TestCorrections(t *testing.T) {
	t.Parallel()
	dir := write(t, t.TempDir(), map[string]string{"old/t.csv": "term,se\nx,1\n", "new/t.csv": "term,se\nx,2\n", "d.csv": "a\n1\n", "e.csv": "a\n2\n"})
	l := fresh(t)
	ctx := context.Background()
	first, err := l.Register(ctx, study, me, Registration{Head: Head{RequestID: "r1"}}, dir)
	must(t, err)
	at := Head{RequestID: "r2", ID: first.Ref.ID, BaseVersion: 1}
	classes := []Reclass{{"d.csv", Raw, "平台导出"}, {"e.csv", Derived, "手工汇总"}}
	_, err = l.Correct(study, refs.Assistant("job", "seat"), Corrections{Head: at, Classes: classes})
	is(t, err, refs.ErrIdentity)
	for _, bad := range []Corrections{{Head: at}, {Head: at, Classes: []Reclass{{"none", Raw, "x"}}}, {Head: at, Classes: []Reclass{{"d.csv", "other", "x"}}},
		{Head: at, Classes: []Reclass{{"d.csv", Raw, " "}}}, {Head: at, Designate: []string{"d.csv"}}} {
		_, err = l.Correct(study, me, bad)
		is(t, err, refs.ErrInvalid)
	}
	o, err := l.Correct(study, me, Corrections{Head: at, Classes: classes, Designate: []string{"new/t.csv"}})
	x := decode[Inventory](t, o, err)
	if o.Ref.Version != 2 || x.Files[0].Class != Raw || x.Files[0].Corrected.From != Unknown || x.SameName[0].Status != "designated" || x.SameName[0].Designated.Path != "new/t.csv" {
		t.Fatal(x)
	}
	write(t, dir, map[string]string{"e.csv": "a\n3\n"})
	o, err = l.Register(ctx, study, me, Registration{Head: Head{RequestID: "r3", ID: first.Ref.ID, BaseVersion: 2}}, dir)
	x = decode[Inventory](t, o, err)
	if x.Files[0].Class != Raw || x.Files[1].Class != Unknown || x.SameName[0].Designated == nil {
		t.Fatal(x)
	}
	equal(t, x.Lapsed, []string{"e.csv"})
	write(t, dir, map[string]string{"new/t.csv": "term,se\nx,3\n"})
	o, err = l.Register(ctx, study, me, Registration{Head: Head{RequestID: "r4", ID: first.Ref.ID, BaseVersion: 3}}, dir)
	if x = decode[Inventory](t, o, err); x.SameName[0].Status != "candidate" || x.SameName[0].Designated != nil {
		t.Fatal("other content stands under an old designation")
	}
	// A request that was carried out answers without reading the disk again.
	must(t, os.Remove(dir+"/d.csv"))
	again, err := l.Register(ctx, study, me, Registration{Head: Head{RequestID: "r1"}}, dir+"/gone")
	must(t, err)
	if again.Ref != first.Ref {
		t.Fatal(again.Ref)
	}
}

func TestAccessBeforePublishing(t *testing.T) {
	t.Parallel()
	dir := write(t, t.TempDir(), map[string]string{"a.csv": "x\n"})
	for _, stage := range []string{"before", "after"} {
		l := fresh(t)
		l.refuse = func(use string, targets []Target) error {
			if use != "inventory" {
				t.Error(use)
			}
			if (stage == "after") == slices.Contains(targets, Target{Path: "a.csv", SHA256: fs.Hash([]byte("x\n"))}) {
				return errRevoked
			}
			return nil
		}
		_, err := l.Register(context.Background(), study, me, Registration{Head: Head{RequestID: "r"}}, dir)
		is(t, err, errRevoked)
		if strings.Contains(l.written(t), "a.csv") {
			t.Fatal("published after the permission ended")
		}
	}
	l := fresh(t)
	l.Access = nil
	_, err := l.Register(context.Background(), study, me, Registration{Head: Head{RequestID: "r"}}, dir)
	is(t, err, ErrUnwired)
}

func TestClasses(t *testing.T) {
	t.Parallel()
	dir := write(t, t.TempDir(), map[string]string{
		"lit/a.bib": "x", "paper.docx": "x", "paper.tex": "\\documentclass{article}\\begin{tabular}{l}", "fig.png": "x", "codebook.csv": "a\n", "vars.csv": "variable,label\nx,y\n",
		"raw/r.csv": "a\n1\n", "in.csv": "a\n1\n", "out.csv": "a\n1\n", "lone.csv": "a\n1\n", "t.tsv": "Variable\tStd. Err.\nx\t1\n", "scan.pdf": "%PDF", "notes.xyz": "?",
		"s.py": "import pandas as pd\nx = pd.read_csv('in.csv')\nx.to_csv('out.csv')\n# pd.read_csv('lone.csv')\n",
	})
	got := map[string]Class{}
	for _, f := range fresh(t).register(t, dir).Files {
		got[f.Path] = f.Class
		if f.ClassBasis == "" {
			t.Fatal(f)
		}
	}
	equal(t, got, map[string]Class{"lit/a.bib": Literature, "paper.docx": Manuscript, "paper.tex": Manuscript, "fig.png": Result, "codebook.csv": Dictionary, "vars.csv": Dictionary,
		"raw/r.csv": Raw, "in.csv": Raw, "out.csv": Derived, "lone.csv": Unknown, "t.tsv": Result, "scan.pdf": Unknown, "notes.xyz": Unknown, "s.py": Script})
}

func TestUses(t *testing.T) {
	t.Parallel()
	type list = []use
	for _, c := range []struct {
		lang, text string
		want       list
		moves      bool
	}{
		{"r", `x <- read.csv("a.csv", header = TRUE)`, list{{path: "a.csv", line: 1}}, false},
		{"r", "# read.csv('no')\ny <- readr::read_csv(file = 'd/b.csv') # read.csv('no')", list{{path: "d/b.csv", line: 2}}, false},
		{"r", `s <- "read.csv('no')"; f <- function(p) read.csv(p)`, list{{line: 1, reason: "variable"}}, false},
		{"r", `read.csv(paste0("a", i, ".csv")); read.csv(file.path("a", "b.csv"))`, list{{line: 1, reason: "variable"}, {line: 1, reason: "variable"}}, false},
		{"r", `read.csv(r"(d\e.csv)"); setwd("x"); read.csv("d\\f.csv")`, list{{path: "d/e.csv", line: 1}, {path: "d/f.csv", line: 1}}, true},
		{"r", `write.csv(x, "out.csv"); saveRDS(x, file = name); unread.csv("a")`, list{{path: "out.csv", line: 1, writes: true}, {line: 1, reason: "variable", writes: true}}, false},
		{"r", `fread("https://host/x.csv"); fread("/abs/x.csv"); readRDS("*.rds"); fread("~/x")`, list{{line: 1, reason: "remote"}, {line: 1, reason: "absolute"}, {line: 1, reason: "pattern"}, {line: 1, reason: "absolute"}}, false},
		{"r", `read.csv("never ends`, list{{line: 1, reason: "variable"}}, false},
		{"python", "\"\"\"\nopen('no')\n\"\"\"\nopen('a.txt')\nopen('b.txt', 'w')\nopen('c.txt', mode='a')", list{{path: "a.txt", line: 4}, {path: "b.txt", line: 5, writes: true}, {path: "c.txt", line: 6, writes: true}}, false},
		{"python", "def read_csv(x): pass\npd.read_csv(f'a{i}.csv')\npd.read_csv('a' + x)\npd.read_csv('a\\n.csv')\nos.chdir('x')", list{{line: 2, reason: "variable"}, {line: 3, reason: "variable"}, {line: 4, reason: "variable"}}, true},
		{"stata", "* use \"no\"\nquietly use \"a\", clear\nuse x y using b.dta // use c\nimport delimited \"d.csv\"\n/* use z\nuse z */\nsave \"e\", replace\nsave, replace",
			list{{path: "a.dta", line: 2}, {path: "b.dta", line: 3}, {path: "d.csv", line: 4}, {path: "e.dta", line: 7, writes: true}}, false},
		{"stata", "use \"`dir'/a.dta\"\nuse $raw/a\nmerge 1:1 id ///\n  using \"m\"\ndo \"sub/clean\"\ncd sub", list{{line: 1, reason: "variable"}, {line: 2, reason: "variable"}, {path: "m.dta", line: 3}, {path: "sub/clean.do", line: 5}}, true},
		{"python", "p = Path(name); p.open(\"r\")\nPath(\"data.csv\").open(\"r\")\npathlib.Path('out.txt').open(mode='w')\nPath('b.txt').open('w')\ngzip.open('z.gz', 'rt')\nzipped.open('data.csv')\n(Path('a') / 'b').open()",
			list{{line: 1, reason: "variable"}, {path: "data.csv", line: 2}, {path: "out.txt", line: 3, writes: true}, {path: "b.txt", line: 4, writes: true}, {path: "z.gz", line: 5}, {line: 6, reason: "variable"}, {line: 7, reason: "variable"}}, false},
		{"python", "pathlib . Path('a.csv') . open()\nmy.Path('b.csv').open()\nMyPath('c.csv').open()\n(Path('d.csv')).open()\nPath('e', 'f.csv').open()\nmy.gzip.open('g.gz')\nio . open('h.csv')\nx = pathlib.('i.csv').open()\nmy.pathlib.Path('j.csv').open()",
			list{{path: "a.csv", line: 1}, {line: 2, reason: "variable"}, {line: 3, reason: "variable"}, {line: 4, reason: "variable"}, {line: 5, reason: "variable"}, {line: 6, reason: "variable"}, {path: "h.csv", line: 7}, {line: 8, reason: "variable"}, {line: 9, reason: "variable"}}, false},
		{"stata", "use \"data using panel.dta\", clear\nuse x if inlist(a, 1, 2) ///\n using ///\n \"far.dta\" // using no\nuse `\"a \"b\" c.dta\"'\nappend using a \"b c\", force\nuse \"`dir'\"/x.dta\nmerge 1:1 id using m.dta, keep(using )\n* use no ///\nuse no\nuse a /* using b\n */ , clear\nuse \"never\nuse last",
			list{{path: "data using panel.dta", line: 1}, {path: "far.dta", line: 2}, {line: 5, reason: "variable"}, {path: "a.dta", line: 6}, {path: "b c.dta", line: 6}, {line: 7, reason: "variable"}, {path: "m.dta", line: 8}, {path: "a.dta", line: 11}, {line: 13, reason: "variable"}, {path: "last.dta", line: 14}}, false},
		{"stata", "#delimit ;\nuse x\n using\n \"m.dta\" ;\n* no use a ;\nuse b; #delimit cr\nuse c\nuse d", list{{path: "m.dta", line: 2}, {path: "b.dta", line: 6}, {path: "c.dta", line: 7}, {path: "d.dta", line: 8}}, false},
	} {
		got, moves := uses(c.lang, c.text)
		if !slices.Equal(got, c.want) || moves != c.moves {
			t.Errorf("%s\ngot  %+v %v\nwant %+v", c.text, got, moves, c.want)
		}
	}
	// The time does not grow with the square of the length.
	start := time.Now()
	for _, text := range []string{strings.Repeat("read.csv(", 100_000), strings.Repeat("#'\n", 250_000), strings.Repeat("`", 700_000), strings.Repeat("r\"(", 250_000), strings.Repeat("`\"", 300_000), strings.Repeat("/*", 300_000), strings.Repeat("Path(x).open(", 50_000), strings.Repeat("\n\"", 300_000)} {
		uses("r", text)
		uses("python", text)
		uses("stata", text)
	}
	if time.Since(start) > 2*time.Minute {
		t.Fatal(time.Since(start))
	}
}

func TestMissingReferences(t *testing.T) {
	t.Parallel()
	dir := write(t, t.TempDir(), map[string]string{"data/x.csv": "a\n", "code/s.R": strings.Join([]string{
		`read.csv("data/x.csv")`, `read.csv("../data/x.csv")`, `read.csv("gone.csv")`, `read.csv("../gone.csv")`, `read.csv("../../far.csv")`,
		`read.csv("secrets/k.csv")`, `read.csv("x.csv")`, `read.csv("Data/X.csv")`, `read.csv("gone.csv")`, `write.csv(d, "new.csv")`}, "\n"), "secrets/k.csv": "k", "m.jl": "x"})
	write(t, dir, map[string]string{"move/a.R": "setwd(where)\nread.csv('nowhere.csv')\nsource('b.R')", "move/b.R": "read.csv('inherited.csv')", "stay/c.py": "Path(name).open('r')\nopen('real-gap.txt')"})
	x := fresh(t).register(t, dir)
	i := slices.IndexFunc(x.Missing, func(m Missing) bool { return m.Path == "real-gap.txt" })
	if i < 0 {
		t.Fatal("a file that a script names is not reported", x.Missing)
	}
	x.Missing = slices.Delete(x.Missing, i, i+1)
	equal(t, x.Undecided[5:], []Undecided{{Place{"move/a.R", 2}, "workdir"}, {Place{"move/b.R", 1}, "workdir"}, {Place{"stay/c.py", 1}, "variable"}})
	x.Undecided = x.Undecided[:5]
	equal(t, x.Missing, []Missing{{"../gone.csv", []Place{{"code/s.R", 4}}}, {"gone.csv", []Place{{"code/s.R", 3}, {"code/s.R", 9}}}})
	equal(t, x.Undecided, []Undecided{{Place{"code/s.R", 5}, "outside"}, {Place{"code/s.R", 6}, "skipped"}, {Place{"code/s.R", 7}, "elsewhere"}, {Place{"code/s.R", 8}, "elsewhere"}, {Place{"m.jl", 0}, "unsupported"}})
}
