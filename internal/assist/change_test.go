package assist

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

func (f *fixture) change(id string) (codeChange, []byte) {
	f.Helper()
	raw, e := f.s.Root.ReadFile(changeFile(id))
	must(f.T, e)
	var c codeChange
	must(f.T, json.Unmarshal(raw, &c))
	return c, raw
}

func TestAcceptedChanges(t *testing.T) {
	cases := map[string]struct {
		body string
		want []string
	}{
		"modify":            {"echo '# note' >>scripts/clean.py", []string{"modify scripts/clean.py"}},
		"without last line": {"printf '# note' >>scripts/clean.py", []string{"modify scripts/clean.py"}},
		"replaced file":     {"cp scripts/clean.py new; echo '# note' >>new; mv new scripts/clean.py", []string{"modify scripts/clean.py"}},
		"three kinds": {"echo 1 >scripts/a.py; echo 2 >scripts/b.R; echo 3 >scripts/c.do; echo '# n' >>scripts/clean.py",
			[]string{"add scripts/a.py", "add scripts/b.R", "add scripts/c.do", "modify scripts/clean.py"}},
		"new folder":   {"mkdir -p scripts/lib/deep; echo 1 >scripts/lib/deep/a.py", []string{"add scripts/lib/deep/a.py"}},
		"empty script": {": >scripts/empty.py", []string{"add scripts/empty.py"}},
		"companion":    {`echo '# n' >>scripts/clean.py; printf '\000\005\026\007rest' >scripts/._clean.py`, []string{"modify scripts/clean.py"}},
	}
	rounds(t, slices.Collect(keys(cases)), func(f *fixture, name string) {
		t, c := f.T, cases[name]
		f.body(c.body)
		j, r := f.start()
		if j.Outcome != "succeeded" || j.Receipt.Reason != "code_only" || !slices.Equal(j.Receipt.Keys, []string{r.CodeChange}) {
			t.Fatalf("%+v", r)
		}
		got, raw := f.change(r.CodeChange)
		var ops []string
		for _, x := range got.Files {
			ops = append(ops, x.Op+" "+x.Path)
			if x.Kind != "code" || x.Op == "add" && x.Before != "" {
				t.Errorf("%+v", x)
			}
		}
		want := slices.Clone(c.want)
		slices.SortFunc(want, func(a, b string) int { return strings.Compare(strings.Fields(a)[1], strings.Fields(b)[1]) })
		if !slices.Equal(ops, want) || got.Job != j.ID {
			t.Fatal(ops, got.Job)
		}
		base := map[string]string{}
		must(t, scripts(base))
		if _, e := policy.ChangedObject(object(), base, raw); e != nil {
			t.Fatal(e)
		}
		if len(f.changeFiles()) != f.kept+1+len(slices.CompactFunc(slices.Clone(got.Files), func(a, b Change) bool { return a.After == b.After })) {
			t.Fatal(f.changeFiles())
		}
		// The stored text alone turns the study's scripts into the new ones.
		dir := t.TempDir()
		must(t, os.CopyFS(dir, os.DirFS(study.source)))
		patch := exec.Command("/usr/bin/patch", "-s", "-p1", "-d", dir)
		patch.Stdin = strings.NewReader(got.Diff)
		if name != "empty script" {
			if out, e := patch.CombinedOutput(); e != nil {
				t.Fatal(e, string(out), got.Diff)
			}
		}
		for _, x := range got.Files {
			stored, e := f.s.Root.ReadFile("code_changes/" + r.CodeChange + ".files/" + x.After)
			must(t, e)
			if digest(stored) != x.After || !strings.Contains(got.Diff, "+++ b/"+x.Path+"\n") {
				t.Fatal(x.Path)
			}
			if name == "empty script" {
				continue
			}
			if applied, e := os.ReadFile(dir + "/" + x.Path); e != nil || !bytes.Equal(applied, stored) {
				t.Fatal("the text does not lead to the stored script", x.Path, e)
			}
		}
		f.finished()
	})
}

func TestRefusedChanges(t *testing.T) {
	can := func(command string) bool {
		c := exec.Command("/bin/sh", "-c", command)
		c.Dir = t.TempDir()
		return c.Run() == nil
	}
	modes := can("echo >a; chmod 600 a; b=$(stat -f %p a); chmod 644 a; test $b != $(stat -f %p a)")
	links, pipes := can("echo >a; ln a b"), can("mkfifo a")
	socket := `import socket; socket.socket(socket.AF_UNIX).bind("s.py")`
	sockets := can("/usr/bin/python3 -c '" + socket + "'")
	cases := map[string]struct {
		body, reason string
		possible     bool
	}{
		"delete a script":        {"rm scripts/estimate.R", "deleted", true},
		"rename a script":        {"mv scripts/estimate.R scripts/other.R", "deleted", true},
		"delete data":            {"rm data/units.csv", "deleted", true},
		"change data":            {"echo 1 >>data/units.csv", "data", true},
		"script turns into data": {"rm scripts/clean.py; mkdir scripts/clean.py", "type_changed", true},
		"mode of a script":       {"chmod 755 scripts/clean.py", "mode_only", modes},
		"mode of data":           {"chmod 600 data/units.csv", "mode_only", modes},
		"mode of a folder":       {"chmod 700 scripts", "mode_only", modes},
		"unreadable script":      {"chmod 000 scripts/clean.py", "unreadable", modes},
		"unreadable folder":      {"mkdir scripts/lib; echo 1 >scripts/lib/a.py; chmod 000 scripts/lib", "unreadable", modes},
		"notes":                  {"echo 1 >scripts/notes.txt", "other", true},
		"script next to data":    {"echo 1 >data/a.py", "other", true},
		"script at the top":      {"echo 1 >a.py", "other", true},
		"letter case of a type":  {"echo 1 >scripts/a.PY", "other", true},
		"empty folder":           {"mkdir scripts/lib", "other", true},
		"unowned companion":      {`printf '\000\005\026\007' >scripts/._none.py`, "other", true},
		"false companion":        {`echo 1 >scripts/._clean.txt; echo 1 >scripts/clean.txt`, "other", true},
		"symlink":                {"ln -s clean.py scripts/a.py", "symlink", can("ln -s x a")},
		"script behind symlink":  {"mv scripts/clean.py scripts/real.py; ln -s real.py scripts/clean.py", "symlink", can("ln -s x a")},
		"hard link inside":       {"ln scripts/clean.py scripts/a.py", "linked", links},
		"hard link from outside": {`echo 1 >"$T/a"; ln "$T/a" scripts/a.py`, "linked", links},
		"pipe":                   {"mkfifo scripts/a.py", "special", pipes},
		"socket":                 {"cd scripts; /usr/bin/python3 -c '" + socket + "'", "special", sockets},
		"not UTF-8":              {`printf '\377\376' >scripts/a.py`, "not_utf8", true},
		"too large":              {"/usr/bin/head -c 5000000 /dev/zero >scripts/a.py", "too_large", true},
		"code with data":         {"echo '# n' >>scripts/clean.py; echo 1 >>data/units.csv", "data", true},
		"code with a deletion":   {"echo '# n' >>scripts/clean.py; rm scripts/estimate.R", "deleted", true},
	}
	rounds(t, slices.Collect(keys(cases)), func(f *fixture, name string) {
		t, c := f.T, cases[name]
		if !c.possible {
			t.Skip("this volume cannot hold such an entry")
		}
		f.body(c.body)
		j, r := f.start()
		f.refused(j, r, c.reason)
		if len(r.Changes) == 0 {
			t.Fatal("nothing listed")
		}
		f.finished()
		// Let the test folder be removed again.
		os.Chmod(f.ws+"/"+copyDir(j.ID)+"/scripts/lib", 0700)
	})
}

func TestCompanions(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	must(t, os.Mkdir(dir+"/scripts", 0700))
	real := []byte("\x00\x05\x16\x07rest")
	// The owners come first. Some volumes let the system write a companion of
	// its own when an owner is created.
	for _, name := range []string{"a.py", "b.py", "scripts/c.py"} {
		must(t, os.WriteFile(dir+"/"+name, nil, 0600))
	}
	for name, data := range map[string][]byte{"._a.py": real, "._b.py": []byte("plain"), "._gone.py": real, "._scripts": real} {
		must(t, os.WriteFile(dir+"/"+name, data, 0600))
	}
	root, e := os.OpenRoot(dir)
	must(t, e)
	defer root.Close()
	items, e := scan(root)
	must(t, e)
	var got []string
	for _, i := range items {
		got = append(got, i.Path)
	}
	if want := []string{"._b.py", "._gone.py", "a.py", "b.py", "scripts", "scripts/c.py"}; !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

// Files that the assistant cannot see still keep their names.
func TestReservedNames(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	must(t, os.CopyFS(dir+"/src", os.DirFS(filepath.Dir(study.source))))
	helper := []byte("print('support')\n")
	kept := []string{"scripts/Helpers.py", "scripts/\u03a3.py", "scripts/\u0130.py"}
	for _, name := range kept {
		must(t, os.WriteFile(dir+"/src/t01/"+name, helper, 0600))
	}
	// Some volumes list a composed name in parts. No run can archive that file.
	list, e := os.ReadDir(dir + "/src/t01/scripts")
	must(t, e)
	kept = slices.DeleteFunc(kept, func(name string) bool {
		return !slices.ContainsFunc(list, func(x os.DirEntry) bool { return "scripts/"+x.Name() == name })
	})
	file := dir + "/src/t01/base.manifest.json"
	raw, e := os.ReadFile(file)
	must(t, e)
	var m map[string]any
	must(t, json.Unmarshal(raw, &m))
	for _, name := range kept {
		m["files"] = append(m["files"].([]any), map[string]any{"path": name, "role": "support", "sha256": digest(helper)})
	}
	must(t, os.WriteFile(file, []byte(encode(m)), 0600))
	m["confirmation"].(map[string]any)["digest"], e = baseline.Digest(file)
	must(t, e)
	must(t, os.WriteFile(file, []byte(encode(m)), 0600))
	line, status, e := baseline.Run(file, dir+"/runs")
	if e != nil || status != 0 {
		t.Fatal(line, e)
	}
	run := strings.Fields(line)[1]
	v, e := baseline.OpenVerified(dir + "/runs/" + run)
	must(t, e)
	sha := v.RunSHA256()
	v.Close()
	x := &work{Runner: &Runner{Runs: dir + "/runs", Run: run}}
	must(t, x.load("t01", sha))
	for _, name := range kept {
		if x.base.roles[name] != "" {
			t.Fatal("the copy would hold a supporting file")
		}
	}
	var old []Item
	for name, sha := range x.base.scripts {
		old = append(old, Item{Path: name, Type: "file", SHA256: sha})
	}
	for name, want := range map[string]bool{"scripts/Helpers.py": true, "scripts/helpers.py": true, "scripts/helpers.py/a.py": true, "scripts/HELPERS.py/deep/a.py": true, "scripts/helper.py": false, "scripts/new/a.py": false,
		"scripts/\u03c2.py": true, "scripts/\u03c3.py/a.py": true, "scripts/i.py": false} {
		now := slices.Clone(old)
		now[0].SHA256 = digest([]byte("edited")) // an ordinary edit next to it
		_, reasons := x.base.compare(old, append(now, Item{Path: name, Type: "file", SHA256: digest(nil)}))
		if got := slices.Contains(reasons, Reason{Code: "reserved_name", Path: name}); got != want || !want && len(reasons) != 0 {
			t.Error(name, reasons)
		}
		// The manifest of a later baseline has to agree.
		var next map[string]any
		must(t, json.Unmarshal(raw, &next))
		for _, name := range append(slices.Clone(kept), name) {
			next["files"] = append(next["files"].([]any), map[string]any{"path": name, "role": "support", "sha256": digest(helper)})
		}
		candidate := dir + "/src/t01/next.manifest.json"
		must(t, os.WriteFile(candidate, []byte(encode(next)), 0600))
		if _, e := baseline.Digest(candidate); (e != nil) != want {
			t.Error("the baseline disagrees", name, e)
		}
	}
	// Outputs and captured streams are taken as well, in every spelling.
	b := base{taken: map[string]bool{}}
	b.reserve("out/\u03a3.csv", "logs/\u0130.txt")
	for name, want := range map[string]bool{"out/\u03c2.csv": true, "OUT": true, "out/\u03c3.csv/a.py": true, "logs/i.txt": false, "LOGS/\u0130.TXT": true} {
		if b.reserved(name) != want {
			t.Error(name)
		}
	}
}

// Two names that one volume keeps apart must not reach another as one file.
func TestNameCollision(t *testing.T) {
	b := base{roles: map[string]string{"scripts/a.py": "script"}, scripts: map[string]string{"scripts/a.py": digest(nil)}}
	old := []Item{{Path: "scripts/a.py", Type: "file", SHA256: digest(nil)}}
	for name, reason := range map[string]string{"scripts/A.py": "name_collision", "scripts/a\nb.py": "unsafe_name", "scripts/b.py": ""} {
		_, reasons := b.compare(old, append(slices.Clone(old), Item{Path: name, Type: "file", SHA256: digest([]byte("x"))}))
		if (reason == "") != (len(reasons) == 0) || reason != "" && reasons[0].Code != reason {
			t.Errorf("%q %v", name, reasons)
		}
	}
}

func TestUnfold(t *testing.T) {
	b := base{roles: map[string]string{"scripts/a.py": "script", "data/a.csv": "input"}}
	good := map[string]string{"scripts/a.py": "1", "data/a.csv": "2"}
	root, e := os.OpenRoot(t.TempDir())
	must(t, e)
	defer root.Close()
	must(t, unfold(root, "good/copy", good, b))
	if got := readAll(t, root.Name()+"/good/copy"); got["scripts/a.py"] != "1" || got["data/a.csv"] != "2" {
		t.Fatal(got)
	}
	if e = unfold(root, "good/copy", good, b); !errors.Is(e, os.ErrExist) {
		t.Fatal("wrote into an existing copy", e)
	}
	for _, name := range []string{"../a.py", "/a.py", "scripts/../a.py", "scripts//a.py", "./a.py", ".", "", "Scripts/A.py", "unlisted.py", "a\\b", "a\nb"} {
		files := map[string]string{"scripts/a.py": "1", "data/a.csv": "2", name: "3"}
		roles := map[string]string{"scripts/a.py": "script", "data/a.csv": "input", name: "script"}
		if name == "unlisted.py" {
			delete(roles, name)
		}
		if e = unfold(root, "bad/copy", files, base{roles: roles}); !errors.Is(e, ErrCopy) {
			t.Errorf("%q: %v", name, e)
		}
		if _, e = root.Lstat("bad"); !errors.Is(e, os.ErrNotExist) {
			t.Errorf("%q left files", name)
		}
	}
	// The names are compared as in the manifest of a baseline.
	two := func(a, b string) (map[string]string, base) {
		return map[string]string{a: "1", b: "2"}, base{roles: map[string]string{a: "script", b: "script"}}
	}
	files, both := two("scripts/\u0130.py", "scripts/i.py")
	must(t, unfold(root, "apart/copy", files, both))
	for name, text := range files {
		if raw, e := root.ReadFile("apart/copy/" + name); e != nil || string(raw) != text {
			t.Errorf("%q: %q %v", name, raw, e)
		}
	}
	files, both = two("scripts/\u03a3.py", "scripts/\u03c2.py")
	if e = unfold(root, "bad/copy", files, both); !errors.Is(e, ErrCopy) {
		t.Error("one name twice", e)
	}
	if _, e = root.Lstat("bad"); !errors.Is(e, os.ErrNotExist) {
		t.Error("left files")
	}
	if e = unfold(root, "bad/copy", map[string]string{"scripts/a.py": "1"}, b); !errors.Is(e, ErrCopy) {
		t.Fatal("incomplete copy", e)
	}
}

// The copy must be the one that was checked and bound, with archived scripts.
func TestCopyBinding(t *testing.T) {
	forge := func(f *fixture, edit func(map[string]string)) {
		id := copyID(f.binding.RequestID)
		raw, e := f.s.Root.ReadFile("egress/" + id + "/content.json")
		must(f.T, e)
		var parts []map[string]string
		must(f.T, json.Unmarshal(raw, &parts))
		edit(parts[0])
		next, e := json.Marshal(parts)
		must(f.T, e)
		must(f.T, f.s.Root.WriteFile("egress/"+id+"/content.json", next, 0600))
		var rec map[string]any
		old, e := f.s.Root.ReadFile("egress/" + id + ".json")
		must(f.T, e)
		must(f.T, json.Unmarshal(old, &rec))
		rec["sha256"], rec["bytes"] = digest(next), len(next)
		old, e = json.Marshal(rec)
		must(f.T, e)
		must(f.T, f.s.Root.WriteFile("egress/"+id+".json", old, 0600))
	}
	cases := map[string]func(*fixture){
		"content changed": func(f *fixture) {
			must(f.T, f.s.Root.WriteFile("egress/"+copyID(f.binding.RequestID)+"/content.json", []byte(`[{}]`), 0600))
		},
		"another digest": func(f *fixture) { f.binding.CopySHA256 = digest([]byte("other")) },
		"other instruction": func(f *fixture) {
			f.binding.InstructionSHA256 = digest([]byte("other"))
		},
		"changed with its record": func(f *fixture) {
			forge(f, func(files map[string]string) { files["data/units.csv"] += "x\n" })
		},
		"script differs from the archive": func(f *fixture) {
			forge(f, func(files map[string]string) { files["scripts/clean.py"] += "# x\n" })
			raw, e := f.s.Root.ReadFile("egress/" + copyID(f.binding.RequestID) + "/content.json")
			must(f.T, e)
			f.binding.CopySHA256 = digest(raw)
		},
	}
	rounds(t, slices.Collect(keys(cases)), func(f *fixture, name string) {
		f.body("agent edit_pipeline")
		cases[name](f)
		_, e := f.r.Start(f.binding)
		if j := f.job(); !errors.Is(e, ErrCopy) || j.Exec != "abandoned" || len(f.lines("launches")) != 0 || !slices.Contains(f.result().codes(), "copy_mismatch") {
			f.Fatal(e, j.Exec, f.lines("launches"))
		}
	})
}

func TestInterruptedRecord(t *testing.T) {
	t.Parallel()
	f := setup(t, "true")
	data := []byte("print(1)\n")
	x := &work{Runner: f.r, job: &jobs.Job{ID: "job-synthetic"}, after: map[string][]byte{"scripts/a.py": data}, base: base{scripts: map[string]string{}}}
	x.result.Changes = []Change{{Path: "scripts/a.py", Op: "add", After: digest(data), Kind: "code"}}
	// Computed apart from this package, from the canonical JSON of the record.
	const id = "cc-10eaef5e1e0b5ccb6b0ed64717e55f46"
	content := changeDir + "/" + id + ".files/" + digest(data)
	// Half of each file, as an interrupted copy or a damaged volume leaves it.
	must(t, f.s.Root.MkdirAll(changeDir+"/"+id+".files", 0700))
	must(t, f.s.Root.WriteFile(content, data[:4], 0600))
	must(t, f.s.Root.WriteFile(changeFile(id), []byte(`{"job":"job-synth`), 0600))
	for range 2 {
		got, e := x.record()
		if e != nil || got != id {
			t.Fatal(got, e)
		}
		if raw, e := f.s.Root.ReadFile(content); e != nil || !bytes.Equal(raw, data) {
			t.Fatal(string(raw), e)
		}
	}
	c, raw := f.change(id)
	if c.Job != "job-synthetic" || !strings.Contains(c.Diff, "+print(1)") {
		t.Fatal(string(raw))
	}
	// A complete record with other content is never replaced.
	other := bytes.Replace(raw, []byte("print"), []byte("other"), 1)
	must(t, f.s.Root.WriteFile(changeFile(id), other, 0600))
	if _, e := x.record(); !errors.Is(e, jobs.ErrConflict) {
		t.Fatal(e)
	}
	if now, _ := f.s.Root.ReadFile(changeFile(id)); !bytes.Equal(now, other) {
		t.Fatal("overwritten")
	}
}
