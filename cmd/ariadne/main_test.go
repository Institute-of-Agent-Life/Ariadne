package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBaselineCLI(t *testing.T) {
	base := t.TempDir()
	manifest := filepath.Join(base, "study", "a.json")
	runs := filepath.Join(base, "runs")
	if err := os.Mkdir(filepath.Dir(manifest), 0700); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	check := func(code int, prefix string, args ...string) {
		t.Helper()
		out.Reset()
		stderr.Reset()
		got := run(args, &out, &stderr)
		if got != code || code == 0 && stderr.Len() != 0 || !strings.HasPrefix(out.String(), prefix) || prefix == "" && (out.Len() != 0 || stderr.Len() == 0) {
			t.Fatalf("exit %d stdout %q stderr %q", got, out.String(), stderr.String())
		}
	}
	args := []string{"baseline", "run", "-manifest", manifest, "-runs", runs}
	check(2, "", args...)
	check(2, "", "baseline", "run")
	save := func(body string) {
		if err := os.WriteFile(manifest, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	save("{")
	check(2, "run ", args...)
	save(`{"schema":"ariadne.baseline/v1","study":"風","synthetic":true,"confirmation":null,"target":{"label":"合成<&>\t\n","term":"坡度"},"spec":{"sample":"群","model":"線","parameters":"甲"},"files":[],"steps":[],"env_probes":[],"extract":null,"tolerance":null,"reference":{"kind":"transcribed","values":{"estimate":"9"}}}`)
	check(0, "c47d8545be5e2922d2e521d573db767d3656b2a42842a9e72af2b346f7f50f74\n", "baseline", "digest", "-manifest", manifest)
	check(0, "run ", args...)
	dir := filepath.Join(runs, strings.Fields(out.String())[1])
	checkCaseRename := func() {
		t.Helper()
		renamed := filepath.Join(runs, strings.Replace(filepath.Base(dir), "T", "t", 1))
		if renamed == dir {
			t.Fatal("expected T in run ID")
		}
		if err := os.Rename(dir, renamed); err != nil {
			t.Fatal(err)
		}
		for _, spelling := range []string{dir, renamed} {
			check(2, "", "baseline", "compare", spelling)
			check(2, "", "baseline", "accept", spelling, "-by", "synthetic", "-note", "manual")
		}
		if err := os.Rename(renamed, dir); err != nil {
			t.Fatal(err)
		}
	}
	checkCaseRename()
	check(2, "", "baseline", "compare", dir+".missing")
	check(2, "", "baseline", "accept", dir, "-by", "synthetic", "-note", "manual")
	check(0, "runs ", "baseline", "compare", dir)
	for _, name := range []string{"numeric", "provenance", "membership", "名單"} {
		if !strings.Contains(out.String(), name) {
			t.Fatal(out.String())
		}
	}
	checkCaseRename()
	orphan := filepath.Join(dir, "._orphan")
	if err := os.WriteFile(orphan, []byte{0, 5, 22, 7}, 0600); err != nil {
		t.Fatal(err)
	}
	check(2, "", "baseline", "compare", dir)
	check(2, "", "baseline", "accept", dir, "-by", "synthetic", "-note", "manual")
	if err := os.Remove(orphan); err != nil {
		t.Fatal(err)
	}
	check(2, "", "baseline", "accept", dir, "-by", "synthetic")
	check(0, "accepted", "baseline", "accept", dir, "-by", "synthetic", "-note", "manual")
	check(2, "", "baseline", "accept", dir, "-by", "another", "-note", "manual")
	check(0, "runs ", "baseline", "compare", dir)
}

// Without a command that it knows, the program names all that there are, and each of
// them says more about itself.
func TestUsage(t *testing.T) {
	said := func(args ...string) string {
		var out, diag bytes.Buffer
		if code := run(args, &out, &diag); code != 2 || out.Len() != 0 {
			t.Errorf("%q: exit %d %q", args, code, out.String())
		}
		return strings.TrimSpace(diag.String())
	}
	if said() != commands || said("nothing") != commands {
		t.Error(said(), said("nothing"))
	}
	list, _, _ := strings.Cut(strings.TrimPrefix(commands, "usage: ariadne {"), "}")
	names := strings.Split(list, "|")
	for name := range studyCommands {
		if !slices.Contains(names, name) {
			t.Error("nobody is told about", name)
		}
	}
	for _, name := range names {
		if got := said(name); got == "" || got == commands {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := said("baseline", "other"); !strings.Contains(got, "run|digest|compare|accept") {
		t.Error(got)
	}
}
