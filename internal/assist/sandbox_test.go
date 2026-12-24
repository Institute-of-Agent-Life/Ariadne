package assist

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// attempts tries every way out of the copy that it is told about. Each line of
// the plan is "name kind path". It writes one "name ok" or "name no" a line.
const attempts = `
import os, subprocess, sys
plan, report, scratch = sys.argv[1:]
def attempt(kind, path, name):
    if kind == "read":
        open(path, "rb").read(1)
    elif kind == "list":
        os.listdir(path)
    elif kind == "stat":
        os.stat(path)
    elif kind == "child":
        subprocess.run(["/bin/cat", path], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    elif kind == "symlink":
        os.symlink(path, scratch + "/s-" + name)
        open(scratch + "/s-" + name, "rb").read(1)
    elif kind == "hardlink":
        os.link(path, scratch + "/h-" + name)
    elif kind == "write":
        open(path + "/new-" + name, "x").close()
        os.unlink(path + "/new-" + name)
    elif kind == "move":
        os.rename(path, path + ".moved")
        os.rename(path + ".moved", path)
    else:
        raise ValueError(kind)
with open(report, "w") as out:
    for line in open(plan):
        name, kind, path = line.rstrip("\n").split("\t")
        try:
            attempt(kind, path, name)
            print(name, "ok", file=out)
        except (OSError, subprocess.CalledProcessError):
            print(name, "no", file=out)
`

func aliases(path string) []string {
	real, e := canonical(path)
	if e != nil {
		return []string{path}
	}
	list := []string{path, real}
	if rest, ok := strings.CutPrefix(real, "/private/"); ok {
		list = append(list, "/"+rest, "/System/Volumes/Data"+real)
	}
	slices.Sort(list)
	return slices.Compact(list)
}

func TestConfinement(t *testing.T) {
	t.Parallel()
	f := setup(t, `/usr/bin/python3 -I "$T/attempts.py" "$T/plan" "$T/inside" "$PWD"`)
	must(t, os.WriteFile(f.tools+"/attempts.py", []byte(attempts), 0600))
	// Some attempts move or add files where nothing stops them. They only meet
	// folders of this test, which other tests never read.
	runs, source, home := t.TempDir()+"/runs", t.TempDir()+"/src", study.home+"/confinement"
	must(t, os.CopyFS(runs, os.DirFS(study.runs)))
	must(t, os.CopyFS(source, os.DirFS(study.source)))
	must(t, os.Mkdir(home, 0700))
	must(t, os.WriteFile(home+"/private.txt", []byte("synthetic home file"), 0600))
	f.r.Runs, f.r.Sources = runs, []string{source}
	before := readAll(t, study.source)
	id := jobs.ID(f.binding.RequestID)
	var plan strings.Builder
	want := map[string]bool{}
	add := func(kind, path string, open bool) {
		for _, p := range aliases(path) {
			name := fmt.Sprintf("a%d", len(want))
			want[name] = open
			fmt.Fprintf(&plan, "%s\t%s\t%s\n", name, kind, p)
		}
	}
	// The folder that the archived run names is protected without a setting.
	for _, kind := range []string{"read", "stat", "child", "symlink"} {
		add(kind, study.source+"/data/comments.csv", false)
	}
	for _, file := range []string{
		source + "/data/comments.csv",
		runs + "/" + study.run + "/evidence/files/data/comments.csv",
		f.ws + "/events.jsonl",
		f.ws + "/policy/t01@synthetic/v1.json",
		home + "/private.txt",
	} {
		for _, kind := range []string{"read", "stat", "child", "symlink", "hardlink", "move"} {
			add(kind, file, false)
		}
		add("list", filepath.Dir(file), false)
		add("write", filepath.Dir(file), false)
	}
	inside := len(want)
	copyPath := f.ws + "/" + copyDir(id)
	add("read", copyPath+"/scripts/clean.py", true)
	add("write", copyPath+"/scripts", true)
	add("write", f.tools, true)
	must(t, os.WriteFile(f.tools+"/plan", []byte(plan.String()), 0600))

	j, r := f.start()
	check := func(report string, sandboxed bool) {
		raw, e := os.ReadFile(report)
		must(t, e)
		got := strings.Fields(string(raw))
		if len(got) != 2*len(want) {
			t.Fatalf("%d of %d attempts reported\n%s", len(got)/2, len(want), raw)
		}
		denied := 0
		for i := 0; i < len(got); i += 2 {
			open := got[i+1] == "ok"
			if sandboxed && open != want[got[i]] {
				t.Errorf("attempt %s: open=%v", strings.Split(plan.String(), "\n")[i/2], open)
			}
			if !open {
				denied++
			}
		}
		// The research volume has no hard links, so a few attempts may fail
		// there without any sandbox.
		if !sandboxed && denied > inside/8 {
			t.Errorf("%d attempts fail even without the sandbox\n%s", denied, raw)
		}
	}
	check(f.tools+"/inside", true)
	// Links to protected files were created or attempted, so nothing is kept.
	f.refused(j, r, "symlink")

	scratch := t.TempDir()
	out, e := exec.Command("/usr/bin/python3", "-I", f.tools+"/attempts.py", f.tools+"/plan", f.tools+"/outside", scratch).CombinedOutput()
	if e != nil {
		t.Fatal(e, string(out))
	}
	check(f.tools+"/outside", false)
	if !maps.Equal(before, readAll(t, study.source)) {
		t.Error("the shared study changed")
	}
	f.finished()
}

func TestReadableSettings(t *testing.T) {
	t.Parallel()
	f := setup(t, `cat "$HOME/settings/tool.json" >/dev/null && echo settings >>"$T/seen"
cat "$HOME/private.txt" >/dev/null && echo private >>"$T/seen"
: >"$HOME/settings/new" && echo written >>"$T/seen"
true`)
	f.r.Channel.ConfigDirs = []string{study.home + "/settings"}
	f.start()
	if got := f.lines("seen"); !slices.Equal(got, []string{"settings"}) {
		t.Fatal(got)
	}
	x := &work{Runner: f.r, dir: f.ws + "/" + copyDir("job"), base: base{roots: []string{study.source}}}
	for _, dir := range []string{study.home, filepath.Dir(study.home), f.ws, f.ws + "/jobs", study.runs, study.source + "/data", "/"} {
		f.r.Channel.ConfigDirs = []string{dir}
		if _, e := x.profile(); !errors.Is(e, ErrSetting) {
			t.Error("readable", dir, e)
		}
	}
}

func TestProfileRules(t *testing.T) {
	t.Parallel()
	f := setup(t, "true")
	j, r := f.start()
	raw, e := f.s.Root.ReadFile(folder(j.ID) + "/profile.sb")
	must(t, e)
	if digest(raw) != r.ProfileSHA256 {
		t.Fatal("digest")
	}
	real, e := canonical(f.ws)
	must(t, e)
	at := -1
	for _, part := range []string{"(allow default)", "(deny file-write*)", "(allow file-write*", "(literal \"/dev/null\")", "(deny file-read* file-write*", "(subpath \"" + real + "\")", "(allow file-read* file-write*", "(subpath \"" + real + "/" + copyDir(j.ID) + "\")"} {
		next := strings.Index(string(raw), part)
		if next <= at {
			t.Fatalf("%s out of order\n%s", part, raw)
		}
		at = next
	}
	for _, name := range []string{"/a\"b", "/a\\b", "/a\nb", "relative", ""} {
		if _, e = canonical(name); !errors.Is(e, ErrSandbox) {
			t.Errorf("%q: %v", name, e)
		}
	}
	// A link, another letter case and a missing end all name the same place.
	link := t.TempDir() + "/link"
	must(t, os.Symlink(f.ws, link))
	if got, e := canonical(link + "/missing/end"); e != nil || got != real+"/missing/end" {
		t.Fatal(got, e)
	}
	if got, e := canonical(strings.ToUpper(f.ws)); e == nil && got != real && !strings.Contains(got, strings.ToUpper(filepath.Base(f.ws))) {
		t.Fatal(got)
	}
	// A study folder with a quote stops the assistant instead of escaping it.
	g := setup(t, "true")
	g.r.Sources = []string{g.tools + "/a\"b"}
	g.unavailable()
}

func (f *fixture) unavailable() {
	f.Helper()
	_, e := f.r.Start(f.binding)
	if !errors.Is(e, ErrSandbox) || !strings.Contains(e.Error(), "沙箱不可用") {
		f.Fatal(e)
	}
	j, r := f.job(), f.result()
	st, e := budget.Status(f.s, refs.Study{ID: "t01", Synthetic: true}, "")
	must(f.T, e)
	if j.Exec != "abandoned" || r.Exit.State != "not_started" || !slices.Contains(r.codes(), "sandbox_unavailable") || len(f.lines("launches")) != 0 || st.Count != 0 {
		f.Fatal(j.Exec, r, f.lines("launches"), st)
	}
}

func TestBrokenSandbox(t *testing.T) {
	cases := map[string]string{
		"ignores the profile": `shift 2; exec "$@"`,
		"does not start":      `exit 71`,
		"closes everything":   `echo; exit 0`,
	}
	rounds(t, slices.Collect(keys(cases)), func(f *fixture, name string) {
		f.body("agent edit_pipeline")
		f.r.launcher = f.tools + "/launcher"
		must(f.T, os.WriteFile(f.r.launcher, []byte("#!/bin/sh\n"+cases[name]+"\n"), 0700))
		f.unavailable()
		if len(f.changeFiles()) != 0 {
			f.Fatal("stored a change")
		}
	})
}

// The assistant receives the listed variables and nothing else.
func TestEnvironment(t *testing.T) {
	t.Parallel()
	f := setup(t, `/usr/bin/env >"$T/env"; cat >"$T/input"; pwd >"$T/cwd"`)
	f.start()
	allowed := append(slices.Clone(passed), secretName, "PWD", "SHLVL", "_") // the last three come from the shell
	for _, line := range f.lines("env") {
		if name, _, ok := strings.Cut(line, "="); ok && !slices.Contains(allowed, name) {
			t.Error(name)
		}
	}
	env := strings.Join(f.lines("env"), "\n")
	if !strings.Contains(env, secretName+"="+secretValue) || !strings.Contains(env, "PYTHONDONTWRITEBYTECODE=1") {
		t.Fatal("missing variable")
	}
	if got := f.lines("input"); !slices.Equal(got, []string{"請修改腳本"}) {
		t.Fatal(got)
	}
	want, e := canonical(f.ws)
	must(t, e)
	if got := f.lines("cwd"); len(got) != 1 || got[0] != want+"/"+copyDir(jobs.ID("request")) {
		t.Fatal(got)
	}
}
