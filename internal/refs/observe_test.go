package refs

import (
	"errors"
	"fmt"
	"os"
	"path"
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

// What was stored is told from the intents, whatever became of the files.
func TestPublished(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	j := open(t, dir)
	for i, x := range []struct {
		id   string
		base int
	}{{"i", 0}, {"i", 1}, {"other", 0}} {
		_, err := put(j, fmt.Sprint("r", i), "idea", x.id, x.base, text{"甲"})
		must(t, err)
	}
	check := func(when string, want map[string]int, bad error) {
		t.Helper()
		must(t, j.Observe(study, func(v *View) error {
			got, err := v.Published("idea")
			if !errors.Is(err, bad) || !reflect.DeepEqual(got, want) {
				t.Error(when, got, err)
			}
			none, err := v.Published("direction")
			if !errors.Is(err, bad) || len(none) != 0 || (none == nil) != (want == nil) {
				t.Error(when, "of another kind", none, err)
			}
			return nil
		}))
	}
	all := map[string]int{"i": 2, "other": 1}
	check("whole", all, nil)
	at := path.Join(dir, "ideas", study.Dir())
	for _, gone := range []string{at + "/i/v2.json", at + "/i", at} {
		must(t, os.RemoveAll(gone))
		check(gone, all, nil)
	}
	intents := path.Join(dir, intentName(study, "r1"))
	whole, err := os.ReadFile(intents)
	must(t, err)
	must(t, os.WriteFile(intents, whole[:len(whole)/2], 0600))
	check("a damaged intent", nil, ErrDamaged)
	must(t, os.RemoveAll(path.Dir(intents)))
	check("no intents", nil, nil)
}

// Only what was published counts, and only for the study that wrote it.
func TestPublishedOnly(t *testing.T) {
	t.Parallel()
	for at, want := range map[string]int{"prepared": 1, "marked": 1, "committed": 1, "published": 2} {
		j := fresh(t)
		_, err := put(j, "a", "idea", "i", 0, text{"甲"})
		must(t, err)
		interrupted(t, j, at, func() error { _, err := put(j, "b", "idea", "i", 1, text{"乙"}); return err })
		h, err := j.history(study)
		must(t, err)
		if h.damaged || h.stored["idea"]["i"] != want {
			t.Error(at, h)
		}
		if at != "marked" {
			continue
		}
		// The next writer makes it void.
		_, err = put(j, "c", "idea", "other", 0, text{"丙"})
		must(t, err)
		if h, err = j.history(study); err != nil || h.states[path.Base(intentName(study, "b"))] != void || h.stored["idea"]["i"] != 1 {
			t.Error(h, err)
		}
	}
	j := fresh(t)
	_, err := put(j, "a", "idea", "i", 0, text{"甲"})
	must(t, err)
	must(t, j.Observe(Study{ID: study.ID}, func(v *View) error {
		if got, err := v.Published("idea"); got != nil || err != nil {
			t.Error("of the real study with the same id", got, err)
		}
		return nil
	}))
	must(t, j.Read(study, []Lock{Papers}, func(v *View) error {
		if _, err := v.Published("idea"); !errors.Is(err, errUnlocked) {
			t.Error(err)
		}
		if _, err := v.Published("nothing"); !errors.Is(err, ErrKind) {
			t.Error(err)
		}
		return nil
	}))
	must(t, j.Read(study, []Lock{Library}, func(v *View) error {
		if got, err := v.Published("idea"); got["i"] != 1 || err != nil {
			t.Error("with the lock", got, err)
		}
		return nil
	}))
}

// BenchmarkPublished observes a study with 1000 intents.
func BenchmarkPublished(b *testing.B) {
	j := fresh(b)
	for i := range 1000 {
		_, err := put(j, fmt.Sprint("r", i), "idea", fmt.Sprint("i", i%50), i/50, text{"甲"})
		must(b, err)
	}
	for b.Loop() {
		must(b, j.Observe(study, func(v *View) error {
			for _, kind := range []string{"idea", "direction", "start"} {
				if _, err := v.Published(kind); err != nil {
					return err
				}
			}
			return nil
		}))
	}
}
