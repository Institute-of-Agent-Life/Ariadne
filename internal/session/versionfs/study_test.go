package versionfs

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func workspace(t *testing.T) *os.Root {
	t.Helper()
	r, e := os.OpenRoot(t.TempDir())
	must(t, e)
	t.Cleanup(func() { r.Close() })
	return r
}

func TestStudyName(t *testing.T) {
	for name, synthetic := range map[string]bool{"t01@real": false, "t01@synthetic": true, "a.b_c-d@real": false} {
		id, is, ok := ParseStudy(name)
		if !ok || is != synthetic || StudyName(id, is) != name {
			t.Fatal(name, id, is, ok)
		}
	}
	for _, name := range []string{"", "t01", "@real", "@synthetic", "t01@", "t01@Real", "t01@realistic", "t01@other", "t01@real@synthetic", "t01@synthetic@real", "real", ".t@real", "a/b@real", "../x@real", "t01 @real", strings.Repeat("a", 201) + "@real"} {
		if _, _, ok := ParseStudy(name); ok {
			t.Fatal("read as a study", name)
		}
		if _, e := Dir(workspace(t), true, "top", name); ok(name) != (e == nil) || !ok(name) && !errors.Is(e, Invalid) {
			t.Fatal(name, e)
		}
	}
}

// ok says which of the names above are identifiers.
func ok(name string) bool { return name == "t01" || name == "real" }

// The directory of a study is held to the rules that apply to any other.
func TestStudyDir(t *testing.T) {
	r := workspace(t)
	const name = "t01@synthetic"
	for range 2 {
		if _, e := Dir(r, false, "top", name); !errors.Is(e, os.ErrNotExist) {
			t.Fatal(e)
		}
		must(t, r.MkdirAll("top/t01@real", 0700))
	}
	for _, create := range []bool{true, false} {
		if dir, e := Dir(r, create, "top", name, "below"); e != nil || dir != "top/t01@synthetic/below" {
			t.Fatal(dir, e)
		}
	}
	if i, e := r.Stat("top/" + name); e != nil || !i.IsDir() || i.Mode().Perm() != 0700 {
		t.Fatal(i, e)
	}
	must(t, r.Remove("top/t01@synthetic/below"))
	must(t, r.Rename("top/"+name, "top/T01@synthetic"))
	for _, create := range []bool{true, false} {
		if _, e := Dir(r, create, "top", name); !errors.Is(e, Invalid) {
			t.Fatal("another spelling", e)
		}
	}
	must(t, r.Remove("top/T01@synthetic"))
	must(t, r.WriteFile("top/"+name, nil, 0600))
	if _, e := Dir(r, true, "top", name); !errors.Is(e, Damaged) {
		t.Fatal("a file", e)
	}
	must(t, r.Remove("top/"+name))
	must(t, r.Symlink("t01@real", "top/"+name))
	if _, e := Dir(r, true, "top", name); !errors.Is(e, Damaged) {
		t.Fatal("a link", e)
	}
}

func TestStudies(t *testing.T) {
	r := workspace(t)
	if names, e := Studies(r, "top"); e != nil || names != nil {
		t.Fatal(names, e)
	}
	must(t, r.MkdirAll("top/t01@real", 0700))
	must(t, r.MkdirAll("top/t01@synthetic", 0700))
	must(t, os.WriteFile(filepath.Join(r.Name(), "top/.DS_Store"), nil, 0600))
	names, e := Studies(r, "top")
	must(t, e)
	slices.Sort(names)
	if !slices.Equal(names, []string{"t01@real", "t01@synthetic"}) {
		t.Fatal(names)
	}
	must(t, r.Mkdir("top/t02", 0700))
	if _, e = Studies(r, "top"); !errors.Is(e, Damaged) || !strings.Contains(e.Error(), "top/t02 ") {
		t.Fatal(e)
	}
}
