// Package baselinetest archives runs for the tests of other packages.
package baselinetest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
)

// Twin archives the synthetic example as a run of the real study with the same
// id. It returns the id of the run and its digest. The declaration can be edited before.
func Twin(t testing.TB, runs string, edits ...func(string) string) (id, sha string) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	dir := t.TempDir()
	must(os.CopyFS(dir, os.DirFS("../../examples/p02-three-maps/t01")))
	raw, e := os.ReadFile(dir + "/base.lineage.json")
	must(e)
	text := strings.Replace(string(raw), `"synthetic": true`, `"synthetic": false`, 1)
	for _, edit := range edits {
		text = edit(text)
	}
	declared := []byte(text)
	must(os.WriteFile(dir+"/base.lineage.json", declared, 0600))
	file := dir + "/base.manifest.json"
	raw, e = os.ReadFile(file)
	must(e)
	var m map[string]any
	must(json.Unmarshal(raw, &m))
	save := func() {
		raw, e := json.Marshal(m)
		must(e)
		must(os.WriteFile(file, raw, 0600))
	}
	m["synthetic"] = false
	for _, x := range m["files"].([]any) {
		if x := x.(map[string]any); x["path"] == "base.lineage.json" {
			sum := sha256.Sum256(declared)
			x["sha256"] = hex.EncodeToString(sum[:])
		}
	}
	save()
	m["confirmation"].(map[string]any)["digest"], e = baseline.Digest(file)
	must(e)
	save()
	line, code, e := baseline.Run(file, runs)
	must(e)
	if code != 0 {
		t.Fatal(line)
	}
	id = strings.Fields(line)[1]
	v, e := baseline.OpenVerified(runs + "/" + id)
	must(e)
	defer v.Close()
	return id, v.RunSHA256()
}
