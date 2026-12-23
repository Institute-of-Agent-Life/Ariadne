package refs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// everything has the digest of every file, and the name of every folder.
func everything(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	must(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if out[p] = "folder"; !d.IsDir() {
			b, err := os.ReadFile(p)
			out[p] = fs.Hash(b)
			return err
		}
		return nil
	}))
	return out
}

// An observer meets a change that was cut short at any point. It never finishes
// it, and never shows a part of it.
func TestObserveCutShort(t *testing.T) {
	t.Parallel()
	for at, shown := range map[string]int{"prepared": 1, "marked": 0, "committed": 0, "first-output": 0, "outputs": 0, "published": 2} {
		t.Run(at, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			j := open(t, dir)
			_, err := put(j, "a", "idea", "i", 0, text{"甲"})
			must(t, err)
			interrupted(t, j, at, func() error { _, err := put(j, "b", "idea", "i", 1, text{"乙"}); return err })
			before := everything(t, dir)
			version := 0
			err = j.Observe(study, func(v *View) error {
				o, err := v.Latest("idea", "i")
				version = o.Ref.Version
				return err
			})
			if version != shown || errors.Is(err, ErrBusy) != (shown == 0) || shown > 0 && err != nil {
				t.Error(err, version)
			}
			if now := everything(t, dir); !reflect.DeepEqual(now, before) {
				t.Errorf("changed: %v\n%v", now, before)
			}
			// The next writer finishes it, and then it can be observed.
			_, err = put(j, "c", "idea", "other", 0, text{"丙"})
			must(t, err)
			must(t, j.Observe(study, func(*View) error { return nil }))
		})
	}
}

// A change that is made while fn runs makes what it saw useless, whatever fn
// says about it.
func TestObserveMeanwhile(t *testing.T) {
	t.Parallel()
	j := fresh(t)
	_, err := put(j, "a", "idea", "i", 0, text{"甲"})
	must(t, err)
	for i, said := range []error{nil, ErrDamaged, ErrNotFound} {
		err := j.Observe(study, func(*View) error {
			_, err := put(j, fmt.Sprint("r", i), "idea", fmt.Sprint("x", i), 0, text{"乙"})
			must(t, err)
			return said
		})
		if !errors.Is(err, ErrBusy) {
			t.Error(said, err)
		}
	}
	// A change that began before and ends while fn runs adds no file.
	interrupted(t, j, "prepared", func() error { _, err := put(j, "late", "idea", "late", 0, text{"丁"}); return err })
	if err = j.Observe(study, func(*View) error {
		_, err := put(j, "late", "idea", "late", 0, text{"丁"})
		must(t, err)
		return nil
	}); !errors.Is(err, ErrBusy) {
		t.Error("an intent that was there before", err)
	}
	// Nothing changed, so what fn says counts.
	if err = j.Observe(study, func(*View) error { return ErrDamaged }); !errors.Is(err, ErrDamaged) {
		t.Error(err)
	}
}

func TestObserveRefuses(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	j := open(t, dir)
	must(t, j.Observe(study, func(v *View) error {
		all, err := v.IDs("idea")
		if len(all) != 0 {
			t.Error(all)
		}
		return err
	}))
	if now := everything(t, dir); len(now) != 1 {
		t.Error("made", now)
	}
	_, err := put(j, "a", "idea", "i", 0, text{"甲"})
	must(t, err)
	never := func(*View) error { t.Error("ran"); return nil }
	for _, s := range []Study{{ID: "../x"}, {ID: "T01", Synthetic: true}} {
		if err := j.Observe(s, never); !errors.Is(err, ErrInvalid) {
			t.Error(s, err)
		}
	}
	// Nobody can tell what an open change that is damaged was about to do.
	interrupted(t, j, "committed", func() error { _, err := put(j, "b", "idea", "i", 1, text{"乙"}); return err })
	must(t, j.Root.WriteFile(intentName(study, "b"), []byte("{"), 0600))
	if err = j.Observe(study, never); err == nil || errors.Is(err, ErrBusy) {
		t.Error(err)
	}
}
