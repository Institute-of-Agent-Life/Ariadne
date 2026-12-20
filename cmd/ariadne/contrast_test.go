package main

import (
	"bytes"
	"encoding/json"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestContrastAndBoundsCLI(t *testing.T) {
	call := func(code int, args ...string) string {
		t.Helper()
		var out, err bytes.Buffer
		if got := run(args, &out, &err); got != code {
			t.Fatalf("%v exit=%d %s %s", args, got, err.String(), out.String())
		}
		return out.String() + err.String()
	}
	if !strings.Contains(call(0, "bounds", "-in", "../../examples/p03-bounds/t03.json"), "exclusive") {
		t.Fatal("bounds")
	}
	call(2, "bounds")
	call(2, "contrast", "-base", "bad")
	root := t.TempDir()
	src := filepath.Join(root, "src")
	runs := filepath.Join(root, "runs")
	work := filepath.Join(root, "work")
	if err := os.CopyFS(src, os.DirFS("../../examples/p02-three-maps")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(work, 0700); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, name := range []string{"base", "interaction"} {
		line, code, e := baseline.Run(filepath.Join(src, "t01", name+".manifest.json"), runs)
		if e != nil || code != 0 {
			t.Fatal(line, e, code)
		}
		ids = append(ids, strings.Fields(line)[1])
	}
	t.Setenv("ARIADNE_RUNS", runs)
	t.Setenv("ARIADNE_WORKSPACE", work)
	result := call(0, "contrast", "-base", ids[0], "-against", ids[1], "-focus", "08-2025-05", "-trace", "c00650")
	var obj map[string]any
	if err := json.Unmarshal([]byte(result), &obj); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "table.json")
	verify := func(code int, s string) string {
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		return call(code, "contrast", "-verify", path)
	}
	verify(0, result)
	pretty, e := json.MarshalIndent(obj, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	verify(0, string(pretty))
	for _, tc := range []struct{ field, key, value string }{
		{"$.rows[0].n", "n", "999"},
		{"$.rows[0].run_sha256", "run_sha256", `"bad"`},
		{"$.request", "request", "{}"},
		{"$.request.base", "base", `"other"`},
	} {
		t.Run(tc.field, func(t *testing.T) {
			token := `"` + tc.key + `":`
			duplicate := strings.Replace(result, token, token+tc.value+","+token, 1)
			if duplicate == result {
				t.Fatal("key not found")
			}
			if e := os.WriteFile(path, []byte(duplicate), 0600); e != nil {
				t.Fatal(e)
			}
			var log bytes.Buffer
			code := run([]string{"contrast", "-verify", path}, &log, &log)
			if code != 1 || !strings.Contains(log.String(), tc.field) {
				t.Fatalf("duplicate %s exit=%d %s", tc.field, code, log.String())
			}
		})
	}
	for _, k := range []string{"estimate", "run_sha256"} {
		row := obj["rows"].([]any)[0].(map[string]any)
		old := row[k]
		row[k] = "0"
		data, _ := json.Marshal(obj)
		if !strings.Contains(verify(1, string(data)), "rows[0]."+k) {
			t.Fatal(k)
		}
		row[k] = old
	}
}
