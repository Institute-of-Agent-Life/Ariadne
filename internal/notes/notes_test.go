package notes

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

var t01 = refs.Study{ID: "t01", Synthetic: true}

func req(id string) Write { return Write{Key{t01, "base", "x"}, 0, Note{"text-" + id, id, ""}} }
func TestNotes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	w := req("one")
	a, err := Save(dir, w)
	if err != nil || a.Version != 1 || len(a.SHA256) != 64 {
		t.Fatal("first", err)
	}
	b := req("two")
	b.BaseVersion = 1
	b.DecisionRequestID = "decision"
	if _, err = Save(dir, b); err != nil {
		t.Fatal(err)
	}
	if retry, e := Save(dir, w); e != nil || *retry != *a {
		t.Fatal("retry", e)
	}
	if v, e := Read(dir, w.Key, 1); e != nil || *v != *a {
		t.Fatal("history", e)
	}
	w.Text = "private"
	_, err = Save(dir, w)
	var c *Conflict
	if !errors.As(err, &c) || c.Latest.Note != b.Note || strings.Contains(err.Error(), w.Text) {
		t.Fatal("conflict")
	}
	for _, k := range []Key{{refs.Study{ID: "T01", Synthetic: true}, "base", "x"}, {t01, "Base", "x"}, {t01, "base", "X"}, {refs.Study{ID: ".."}, "base", "x"}, {t01, "base", "a/b"}} {
		w.Key = k
		if _, err = Save(dir, w); !errors.Is(err, ErrInvalid) {
			t.Fatal("accepted alias/path", err)
		}
	}
	path := filepath.Join(dir, "notes/t01@synthetic/base/x/v2.json")
	if err = os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Read(dir, b.Key, 0); !errors.Is(err, ErrDamaged) {
		t.Fatal("corruption")
	}
}

// F7 揭露缺陷。相同請求與版號在不同位置不可互換。
// 正常版本先經四個入口讀取與重送，作為成功對照。
func TestNoteBinding(t *testing.T) {
	for label, k := range map[string]Key{"node": {t01, "base", "y"}, "branch": {t01, "other", "x"},
		"study": {refs.Study{ID: "t02", Synthetic: true}, "base", "x"}, "twin": {refs.Study{ID: "t01"}, "base", "x"}} {
		t.Run(label, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			a := req("one")
			b := a
			b.Key = k
			b.Text = "other"
			b.DecisionRequestID = "decision"
			path := func(w Write) string { return filepath.Join(dir, File(w.Key, 1)) }
			for _, w := range []Write{a, b} {
				if _, err := Save(dir, w); err != nil {
					t.Fatal(err)
				}
			}
			check := func(w Write, swapped bool) {
				t.Helper()
				verify := func(name string, v *Version, err error) {
					if swapped {
						if !errors.Is(err, ErrDamaged) {
							t.Errorf("%s misplaced note: %v", name, err)
						}
					} else if err != nil || v == nil || v.Note != w.Note || v.Version != 1 {
						t.Fatalf("%s valid note: %v", name, err)
					}
				}
				v, e := Read(dir, w.Key, 1)
				verify("Read", v, e)
				v, e = Save(dir, w)
				verify("Save", v, e)
				_, e = locked(dir, func(r *os.Root) (*Version, error) {
					v, e := ReadLocked(r, w.Key, 0)
					verify("ReadLocked", v, e)
					v, e = SaveLocked(r, w)
					verify("SaveLocked", v, e)
					return nil, nil
				})
				if e != nil {
					t.Fatal(e)
				}
			}
			check(a, false)
			check(b, false)
			tmp := filepath.Join(dir, "swap")
			for _, pair := range [][2]string{{path(a), tmp}, {path(b), path(a)}, {tmp, path(b)}} {
				if err := os.Rename(pair[0], pair[1]); err != nil {
					t.Fatal(err)
				}
			}
			check(a, true)
			check(b, true)
		})
	}
}

// F7 揭露缺陷。保持文字、請求與決定不變，分別只改鍵的一部分或版本號。
// 成功對照為在另一份空白工作區寫入同鍵、同版，摘要應相同。
func TestNoteDigestBinding(t *testing.T) {
	t.Parallel()
	digest := func(w Write) string {
		t.Helper()
		dir := t.TempDir()
		if w.BaseVersion == 1 {
			if _, err := Save(dir, req("prior")); err != nil {
				t.Fatal(err)
			}
		}
		v, err := Save(dir, w)
		if err != nil {
			t.Fatal(err)
		}
		return v.SHA256
	}
	w := req("same")
	w.DecisionRequestID = "decision"
	want := digest(w)
	if digest(w) != want {
		t.Fatal("unstable note digest")
	}
	for _, field := range []string{"study", "branch", "node", "version"} {
		other := w
		switch field {
		case "study":
			other.Study = refs.Study{ID: "t02", Synthetic: true}
		case "branch":
			other.Branch = "other"
		case "node":
			other.Node = "y"
		case "version":
			other.BaseVersion = 1
		}
		if digest(other) == want {
			t.Errorf("note digest omitted %s", field)
		}
	}
}

// A real study and a synthetic one can have the same id. Each has its notes.
func TestTwins(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a, b := req("one"), req("one")
	b.Study.Synthetic, b.Text = false, "real"
	if _, e := Save(dir, a); e != nil {
		t.Fatal(e)
	}
	if v, e := Read(dir, b.Key, 0); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(v, e)
	}
	if v, e := Save(dir, b); e != nil || v.Version != 1 {
		t.Fatal(v, e)
	}
	c := req("two")
	c.BaseVersion = 1
	if _, e := Save(dir, c); e != nil {
		t.Fatal(e)
	}
	r, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	for _, x := range []struct {
		w    Write
		last int
	}{{c, 2}, {b, 1}} {
		if v, e := Read(dir, x.w.Key, 0); e != nil || v.Text != x.w.Text {
			t.Fatal(v, e)
		}
		if latest, e := LatestLocked(r, x.w.Study, "base"); e != nil || latest["x"] != x.last {
			t.Fatal(latest, e)
		}
	}
}

// What an interrupted or a damaged write left in one of the two studies is for that
// study to find, and nobody else touches it.
func TestTwinLeftovers(t *testing.T) {
	t.Parallel()
	for _, synthetic := range []bool{true, false} {
		dir := t.TempDir()
		own, twin := req("one"), req("one")
		own.Study.Synthetic, twin.Study.Synthetic = !synthetic, synthetic
		for _, w := range []Write{own, twin} {
			if _, e := Save(dir, w); e != nil {
				t.Fatal(e)
			}
		}
		for i, name := range []string{".tmp-v2.json", "version-2.json"} {
			left := filepath.Join(dir, filepath.Dir(File(twin.Key, 1)), name)
			if e := os.WriteFile(left, []byte("{"), 0600); e != nil {
				t.Fatal(e)
			}
			next := own
			next.RequestID, next.Text, next.BaseVersion = fmt.Sprint("after-", i), "synthetic", i+1
			if v, e := Read(dir, own.Key, 0); e != nil || v.Version != i+1 {
				t.Fatal(synthetic, name, "read", v, e)
			}
			if v, e := Save(dir, next); e != nil || v.Version != i+2 {
				t.Fatal(synthetic, name, "written", v, e)
			}
			if raw, e := os.ReadFile(left); e != nil || string(raw) != "{" {
				t.Fatal(synthetic, name, "touched", string(raw), e)
			}
			// Its own study clears the one and reports the other.
			_, bad := Read(dir, twin.Key, 0)
			_, gone := os.Lstat(left)
			if i == 0 && (bad != nil || gone == nil) || i == 1 && (!errors.Is(bad, ErrDamaged) || gone != nil) {
				t.Fatal(synthetic, name, bad, gone)
			}
		}
	}
}

// A note that does not say which of the two studies it is for is damaged, also in
// the directory of the real one.
func TestStudyInFiles(t *testing.T) {
	t.Parallel()
	for _, synthetic := range []bool{true, false} {
		dir, w := t.TempDir(), req("one")
		w.Study.Synthetic = synthetic
		if _, e := Save(dir, w); e != nil {
			t.Fatal(e)
		}
		file := filepath.Join(dir, File(w.Key, 1))
		whole, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		said := fmt.Sprintf(`"synthetic":%t`, synthetic)
		for name, x := range map[string]struct{ old, new string }{"whole": {said, said}, "missing": {"," + said, ""}, "null": {said, `"synthetic":null`}} {
			if strings.Count(string(whole), x.old) != 1 {
				t.Fatal(string(whole))
			}
			if e = os.WriteFile(file, []byte(strings.Replace(string(whole), x.old, x.new, 1)), 0600); e != nil {
				t.Fatal(e)
			}
			if _, e = Read(dir, w.Key, 0); name == "whole" && e != nil || name != "whole" && !errors.Is(e, ErrDamaged) {
				t.Error(synthetic, name, e)
			}
		}
	}
}

// From a directory that is named by the id alone nobody can tell which of the
// two studies it is for.
func TestOldDirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if e := os.MkdirAll(filepath.Join(dir, "notes/t02/base/x"), 0700); e != nil {
		t.Fatal(e)
	}
	r, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	_, read := Read(dir, req("one").Key, 0)
	_, written := Save(dir, req("one"))
	_, latest := LatestLocked(r, t01, "base")
	for _, e := range []error{read, written, latest} {
		if !errors.Is(e, ErrDamaged) || !strings.Contains(e.Error(), "notes/t02 ") {
			t.Fatal(e)
		}
	}
	if _, e := os.Lstat(filepath.Join(dir, "notes/t01@synthetic")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("left something behind", e)
	}
}

// Check looks at one version only, and leaves everything as it is.
func TestCheck(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	w, next := req("one"), req("two")
	next.BaseVersion = 1
	for _, w := range []Write{w, next} {
		if _, err := Save(dir, w); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	at := filepath.Join(dir, "notes/t01@synthetic/base/x")
	first, second := readFile(t, at+"/v1.json"), readFile(t, at+"/v2.json")
	put := func(name string, raw []byte) {
		t.Helper()
		if err := os.WriteFile(at+"/"+name, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want error) {
		t.Helper()
		before := noteFiles(t, dir)
		if err := Check(root, w.Key, 1); !errors.Is(err, want) {
			t.Fatal(err, "not", want)
		}
		if after := noteFiles(t, dir); !maps.EqualFunc(before, after, bytes.Equal) {
			t.Fatal("something was written")
		}
	}
	check(nil)
	put("v2.json", []byte("{}"))
	put(".tmp-left", first)
	check(nil)
	put("v1.json", bytes.Replace(first, []byte("text-one"), []byte("text-two"), 1))
	check(ErrDamaged)
	put("v1.json", second)
	check(ErrDamaged)
	put("v1.json", []byte("{"))
	check(ErrDamaged)
	if err := os.Remove(at + "/v1.json"); err != nil {
		t.Fatal(err)
	}
	check(os.ErrNotExist)
	other := w.Key
	other.Study.Synthetic = false
	if err := Check(root, other, 1); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
