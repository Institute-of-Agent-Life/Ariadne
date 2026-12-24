package notes

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func noteFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	if err := filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), "._") {
			return nil
		}
		if d.IsDir() {
			files[name] = nil
		} else {
			files[name] = readFile(t, name)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

// r14 F3 揭露缺陷。直接改位元組，在真實筆記及其副本核對結構鍵。
func TestNoteMemberIdentity(t *testing.T) {
	for _, kind := range []string{"version", "conflict"} {
		for _, mode := range []string{"duplicate", "case"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				w := req("first")
				v, err := Save(dir, w)
				if err != nil {
					t.Fatal(err)
				}
				d := filepath.Join(dir, "notes/t01@synthetic/base/x")
				file := filepath.Join(d, "v1.json")
				if kind == "conflict" {
					_, err = Save(dir, req("other"))
					var c *Conflict
					if !errors.As(err, &c) {
						t.Fatal("expected conflict")
					}
					file = filepath.Join(d, "conflicts/1.json")
				}
				raw := readFile(t, file)
				key := []byte(`"text":`)
				replacement := []byte(`"TEXT":`)
				if mode == "duplicate" {
					replacement = []byte(`"text":"哨兵","text":`)
				}
				bad := bytes.Replace(raw, key, replacement, 1)
				if bytes.Equal(raw, bad) {
					t.Fatal("fixture")
				}
				write := func(name string, b []byte) {
					if err := os.WriteFile(name, b, 0600); err != nil {
						t.Fatal(err)
					}
				}
				write(file, bad)
				write(filepath.Join(d, ".tmp-v2.json"), []byte("temporary"))
				before := noteFiles(t, dir)
				check := func(err error) {
					t.Helper()
					if !errors.Is(err, ErrDamaged) {
						t.Errorf("accepted %s %s", kind, mode)
					}
					if err != nil && strings.Contains(err.Error(), "哨兵") {
						t.Error("value leaked")
					}
					if !reflect.DeepEqual(before, noteFiles(t, dir)) {
						t.Error("note tree changed")
					}
				}
				if kind == "version" {
					_, err = Read(dir, w.Key, 1)
					check(err)
				}
				_, err = Save(dir, w)
				check(err)
				write(file, raw)
				if got, err := Save(dir, w); err != nil || *got != *v {
					t.Fatal("valid note retry")
				}
				if got, err := Read(dir, w.Key, 1); err != nil || *got != *v {
					t.Fatal("valid note read")
				}
			})
		}
	}
}
