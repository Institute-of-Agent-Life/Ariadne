package serve

import (
	"os"
	"path/filepath"
	"testing"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestRenameNonempty(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	must(t, err)
	defer root.Close()
	for name, data := range map[string]string{"existing": "saved", ".tmp-new": "incoming"} {
		must(t, root.Mkdir(name, 0700))
		must(t, root.WriteFile(name+"/selection.json", []byte(data), 0600))
	}
	before, err := root.Stat("existing/selection.json")
	must(t, err)
	err = root.Rename(".tmp-new", "existing")
	if err == nil {
		t.Fatal("rename replaced nonempty directory")
	}
	t.Logf("volume test %s: %v", filepath.Dir(dir), err)
	after, err := root.Stat("existing/selection.json")
	must(t, err)
	b, err := root.ReadFile("existing/selection.json")
	must(t, err)
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || string(b) != "saved" {
		t.Fatalf("published file changed: %q", b)
	}
}
