package notes

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func req(id string) Write { return Write{Key{"t01", "base", "x"}, 0, Note{"text-" + id, id, ""}} }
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
	for _, k := range []Key{{"T01", "base", "x"}, {"t01", "Base", "x"}, {"t01", "base", "X"}, {"..", "base", "x"}, {"t01", "base", "a/b"}} {
		w.Key = k
		if _, err = Save(dir, w); !errors.Is(err, ErrInvalid) {
			t.Fatal("accepted alias/path", err)
		}
	}
	path := filepath.Join(dir, "notes/t01/base/x/v2.json")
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
	for label, k := range map[string]Key{"node": {"t01", "base", "y"}, "branch": {"t01", "other", "x"}, "study": {"t02", "base", "x"}} {
		t.Run(label, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			a := req("one")
			b := a
			b.Key = k
			b.Text = "other"
			b.DecisionRequestID = "decision"
			path := func(w Write) string { return filepath.Join(dir, "notes", w.Study, w.Branch, w.Node, "v1.json") }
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
			other.Study = "t02"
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
