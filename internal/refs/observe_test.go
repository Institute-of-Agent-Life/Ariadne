package refs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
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
			// Without its mark, what was decided is not finished either, and nobody will
			// finish it.
			marks, err := filepath.Glob(path.Join(dir, "intents", study.Dir(), "open", "*"))
			must(t, err)
			for _, mark := range marks {
				must(t, os.Remove(mark))
				err = j.Observe(study, func(*View) error { return nil })
				if decided := at != "marked" && at != "published"; errors.Is(err, ErrDamaged) != decided || !decided && err != nil {
					t.Error("without a mark", err)
				}
				must(t, os.WriteFile(mark, nil, 0600))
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

func versions(all map[string]Ref) map[string]int {
	if all == nil {
		return nil
	}
	out := map[string]int{}
	for id, r := range all {
		out[id] = r.Version
	}
	return out
}

// What was stored is told from the intents, whatever became of the files.
func TestStored(t *testing.T) {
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
			all, err := v.Stored("idea")
			got := versions(all)
			if !errors.Is(err, bad) || !reflect.DeepEqual(got, want) {
				t.Error(when, got, err)
			}
			none, err := v.Stored("direction")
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
	// What the others say stands, and so nothing goes back behind it unnoticed.
	rest := map[string]int{"i": 1, "other": 1}
	check("a damaged intent", rest, ErrDamaged)
	must(t, os.WriteFile(intents, member(t, whole, "", false), 0600))
	check("the members in another order", all, nil)
	for _, name := range []string{"outputs", "decisions", "proposals", "kind", "id", "version", "path", "sha256", "content", "state", "request_id"} {
		for _, null := range []bool{false, true} {
			must(t, os.WriteFile(intents, member(t, whole, name, null), 0600))
			check(fmt.Sprintf("an intent without its %s, null %v", name, null), rest, ErrDamaged)
		}
	}
	must(t, os.RemoveAll(path.Dir(intents)))
	check("no intents", nil, nil)
}

// Every version keeps the digest that it was published with, whatever became of the
// files and in whichever order the intents are read.
func TestStoredVersions(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	j := open(t, dir)
	want := []Ref{}
	for i := range 12 {
		res, err := put(j, fmt.Sprint("r", i), "idea", "i", i, text{fmt.Sprint(i)})
		must(t, err)
		want = append(want, res.Ref)
	}
	_, err := put(j, "other", "idea", "other", 0, text{"甲"})
	must(t, err)
	check := func(when, id string, want []Ref, bad error) {
		t.Helper()
		must(t, j.Read(study, []Lock{Library}, func(v *View) error {
			got, err := v.Versions("idea", id)
			if !errors.Is(err, bad) || !reflect.DeepEqual(got, want) {
				t.Error(when, got, err)
			}
			return nil
		}))
	}
	check("whole", "i", want, nil)
	check("nobody stored it", "nothing", []Ref{}, nil)
	must(t, os.RemoveAll(path.Join(dir, "ideas", study.Dir(), "i")))
	check("the files are gone", "i", want, nil)
	must(t, os.WriteFile(path.Join(dir, intentName(study, "r3")), []byte("{"), 0600))
	check("a damaged intent", "i", slices.Delete(slices.Clone(want), 3, 4), ErrDamaged)
	must(t, os.RemoveAll(path.Join(dir, "intents")))
	check("no intents", "i", nil, nil)
	must(t, j.Read(study, []Lock{Papers}, func(v *View) error {
		if _, err := v.Versions("idea", "i"); !errors.Is(err, errUnlocked) {
			t.Error(err)
		}
		if _, err := v.Versions("nothing", "i"); !errors.Is(err, ErrKind) {
			t.Error(err)
		}
		return nil
	}))
}

// Only what was published counts, and only for the study that wrote it.
func TestStoredOnly(t *testing.T) {
	t.Parallel()
	for at, want := range map[string]int{"prepared": 1, "marked": 1, "committed": 1, "published": 2} {
		j := fresh(t)
		_, err := put(j, "a", "idea", "i", 0, text{"甲"})
		must(t, err)
		interrupted(t, j, at, func() error { _, err := put(j, "b", "idea", "i", 1, text{"乙"}); return err })
		h, err := j.history(study)
		must(t, err)
		if h.damaged || h.stored["idea"]["i"].Version != want {
			t.Error(at, h)
		}
		if at != "marked" {
			continue
		}
		// The next writer makes it void.
		_, err = put(j, "c", "idea", "other", 0, text{"丙"})
		must(t, err)
		if h, err = j.history(study); err != nil || h.states[path.Base(intentName(study, "b"))] != void || h.stored["idea"]["i"].Version != 1 {
			t.Error(h, err)
		}
	}
	j := fresh(t)
	_, err := put(j, "a", "idea", "i", 0, text{"甲"})
	must(t, err)
	must(t, j.Observe(Study{ID: study.ID}, func(v *View) error {
		if got, err := v.Stored("idea"); got != nil || err != nil {
			t.Error("of the real study with the same id", got, err)
		}
		return nil
	}))
	must(t, j.Read(study, []Lock{Papers}, func(v *View) error {
		if _, err := v.Stored("idea"); !errors.Is(err, errUnlocked) {
			t.Error(err)
		}
		if _, err := v.Stored("nothing"); !errors.Is(err, ErrKind) {
			t.Error(err)
		}
		return nil
	}))
	must(t, j.Read(study, []Lock{Library}, func(v *View) error {
		if got, err := v.Stored("idea"); got["i"].Version != 1 || err != nil {
			t.Error("with the lock", got, err)
		}
		return nil
	}))
}

// BenchmarkStored observes a study with 1000 intents.
func BenchmarkStored(b *testing.B) {
	j := fresh(b)
	for i := range 1000 {
		_, err := put(j, fmt.Sprint("r", i), "idea", fmt.Sprint("i", i%50), i/50, text{"甲"})
		must(b, err)
	}
	for b.Loop() {
		must(b, j.Observe(study, func(v *View) error {
			for _, kind := range []string{"idea", "direction", "start"} {
				if _, err := v.Stored(kind); err != nil {
					return err
				}
			}
			return nil
		}))
	}
}

// member writes the text without that member of the change, or of its first output,
// or with null for it. Without a name it stays the same.
func member(t *testing.T, text []byte, name string, null bool) []byte {
	t.Helper()
	var whole map[string]any
	must(t, json.Unmarshal(text, &whole))
	in := whole
	if _, ok := whole[name]; !ok {
		in = whole["outputs"].([]any)[0].(map[string]any)
	}
	if _, ok := in[name]; !ok && name != "" {
		t.Fatal("no member", name)
	}
	if delete(in, name); null {
		in[name] = nil
	}
	out, err := json.Marshal(whole)
	must(t, err)
	return out
}
