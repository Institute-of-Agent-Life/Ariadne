package notes

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func readFile(t *testing.T, file string) []byte {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// F3 揭露缺陷。兩個程序使用同一請求號，重送被拒內容兩次只保存一份。
func checkNoteConflict(t *testing.T, dir string, w Write, winner *Version) {
	t.Helper()
	d := filepath.Join(dir, "notes/t01@synthetic/base/x/conflicts")
	first, err := os.ReadFile(filepath.Join(d, "1.json"))
	if err != nil {
		t.Error("missing copy on first rejection")
	}
	for range 2 {
		_, err := Save(dir, w)
		var c *Conflict
		if !errors.As(err, &c) || c.Latest == nil || *c.Latest != *winner {
			t.Fatal("missing latest note")
		}
	}
	var v storedVersion
	raw, err := os.ReadFile(filepath.Join(d, "1.json"))
	if err != nil {
		t.Fatal("rejected note missing")
	}
	if !bytes.Equal(first, raw) || json.Unmarshal(raw, &v) != nil || v.Key != w.Key || v.Note != w.Note || v.Version != 1 || len(v.SHA256) != 64 {
		t.Fatal("wrong note conflict")
	}
	if _, err = os.Stat(filepath.Join(d, "2.json")); !os.IsNotExist(err) {
		t.Fatal("duplicate conflict")
	}
	w.Note = winner.Note
	if retry, e := Save(dir, w); e != nil || *retry != *winner {
		t.Fatal("winner retry")
	}
}

// F1 揭露缺陷。只修復違規項後才可清理與保存。
func TestNotePreflight(t *testing.T) {
	for _, kind := range []string{"temp-dir", "conflict-file", "unknown", "bad-copy", "bad-current"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			if _, err := Save(root, req("saved")); err != nil {
				t.Fatal(err)
			}
			d := filepath.Join(root, "notes/t01@synthetic/base/x")
			temp := filepath.Join(d, ".tmp-v2.json")
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			check(os.WriteFile(temp, []byte("partial"), 0600))
			bad := filepath.Join(d, "conflicts")
			switch kind {
			case "temp-dir":
				bad = filepath.Join(d, ".tmp-v3.json")
				check(os.Mkdir(bad, 0700))
			case "conflict-file":
				check(os.WriteFile(bad, nil, 0600))
			default:
				check(os.Mkdir(bad, 0700))
				if kind == "unknown" {
					bad = filepath.Join(bad, "unknown")
				} else {
					bad = filepath.Join(bad, "1.json")
				}
				check(os.WriteFile(bad, []byte("{"), 0600))
			}
			file := filepath.Join(d, "v1.json")
			before := readFile(t, file)
			w := req("later")
			if kind != "bad-copy" {
				w.BaseVersion = 1
			}
			if _, err := Save(root, w); !errors.Is(err, ErrDamaged) {
				t.Errorf("invalid note tree accepted: %v", err)
			}
			if b, err := os.ReadFile(temp); err != nil || string(b) != "partial" || !bytes.Equal(before, readFile(t, file)) {
				t.Error("note preflight changed files")
			}
			if _, err := os.Stat(filepath.Join(d, "v2.json")); !os.IsNotExist(err) {
				t.Error("published despite damage")
			}
			check(os.Remove(bad))
			if kind == "bad-copy" || kind == "bad-current" {
				check(os.WriteFile(bad, before, 0600))
			}
			_, err := Save(root, w)
			if kind == "bad-copy" {
				var c *Conflict
				if !errors.As(err, &c) {
					t.Fatal("missing stale conflict")
				}
				w.BaseVersion = 1
				_, err = Save(root, w)
			}
			check(err)
			if _, err := os.Stat(temp); !os.IsNotExist(err) {
				t.Fatal("temp retained")
			}
		})
	}
}

// r14 F1 揭露缺陷。只更新基準不改變副本識別，另一份正文才取得新編號。
func TestNoteConflictIdentity(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	w := req("same")
	latest, err := Save(dir, w)
	if err != nil {
		t.Fatal(err)
	}
	d := filepath.Join(dir, "notes/t01@synthetic/base/x")
	file := filepath.Join(d, "v1.json")
	saved := readFile(t, file)
	first := filepath.Join(d, "conflicts/1.json")
	second := filepath.Join(d, "conflicts/2.json")
	reject := func() {
		t.Helper()
		_, err := Save(dir, w)
		var c *Conflict
		if !errors.As(err, &c) || c.Latest == nil || *c.Latest != *latest {
			t.Fatal("wrong latest")
		}
	}
	check := func(file string, n int) {
		t.Helper()
		var v storedVersion
		if json.Unmarshal(readFile(t, file), &v) != nil || !v.valid(w.Key) || v.Note != w.Note || v.Version != n {
			t.Error("wrong note copy", n)
		}
	}
	w.Text = "second"
	reject()
	check(first, 1)
	original := readFile(t, first)
	w.BaseVersion = 1
	reject()
	reject()
	if _, err := os.Stat(second); !os.IsNotExist(err) {
		t.Error("base-only retry created a second copy")
	}
	w.Text = "third"
	reject()
	reject()
	check(second, 2)
	if _, err := os.Stat(filepath.Join(d, "conflicts/3.json")); !os.IsNotExist(err) {
		t.Error("unexpected third copy")
	}
	if _, err := os.Stat(filepath.Join(d, "v2.json")); !os.IsNotExist(err) {
		t.Error("unexpected v2")
	}
	if !bytes.Equal(saved, readFile(t, file)) || !bytes.Equal(original, readFile(t, first)) {
		t.Fatal("rewrote existing note")
	}
	w.Text = latest.Text
	if got, err := Save(dir, w); err != nil || *got != *latest {
		t.Fatal("successful retry lost")
	}
}
