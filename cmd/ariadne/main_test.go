package main

import (
	"bytes"
	"os"
	"path/filepath"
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
		if got != code || !strings.HasPrefix(out.String(), prefix) || prefix == "" && (out.Len() != 0 || stderr.Len() == 0) {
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
	save(`{"schema":"ariadne.baseline/v1","study":"風","synthetic":true,"confirmation":null,"target":{"label":"合成<&>\t\n","term":"坡度"},"spec":{"sample":"群","model":"線","parameters":"甲"},"files":[],"steps":[],"env_probes":[],"extract":null,"tolerance":{"estimate_abs":".04","se_abs":"8e-4","block_abs":"0"},"reference":{"kind":"transcribed","values":{"estimate":"9"}}}`)
	check(0, "292d3abfcfd8b6d6235ad5d7c5ce87cda85b26fd77b7f8690bfd3b628ed55196\n", "baseline", "digest", "-manifest", manifest)
	check(0, "run ", args...)
}
