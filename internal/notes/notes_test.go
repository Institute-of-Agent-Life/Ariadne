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
