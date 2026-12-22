package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBranchGate(t *testing.T) {
	for _, mode := range []string{"preview", "run"} {
		dir := t.TempDir()
		p := filepath.Join(dir, "src", "m.json")
		runs := filepath.Join(dir, "runs")
		if err := os.Mkdir(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(`{"derivation":{"mode":"`+mode+`"}}`), 0600); err != nil {
			t.Fatal(err)
		}
		var out, diag bytes.Buffer
		code := run([]string{"baseline", "run", "-manifest", p, "-runs", runs}, &out, &diag)
		if _, err := os.Stat(runs); !os.IsNotExist(err) || code != 2 || out.Len() != 0 || !strings.Contains(diag.String(), "branch") {
			t.Errorf("%s exit=%d runs=%v stdout=%q stderr=%q", mode, code, err, out.String(), diag.String())
		}
	}
	for _, name := range []string{"propose", "preview", "authorize", "run", "sweep", "judge", "adopt"} {
		var out, diag bytes.Buffer
		if run([]string{"branch", name}, &out, &diag) != 2 || strings.Contains(diag.String(), "usage: ariadne baseline") {
			t.Errorf("unhandled branch %s", name)
		}
	}
}
