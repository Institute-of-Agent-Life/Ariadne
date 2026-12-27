package refs

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestObjectsOfAPaper(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	j := open(t, dir)
	for i, id := range []string{"main/body", "main/body@left", "main/talk", "other/body"} {
		o, err := put(j, "r"+string(rune('a'+i)), "document", id, 0, text{id})
		must(t, err)
		got, err := j.Resolve(o.Ref)
		must(t, err)
		if got.Ref.ID != id || got.Ref.Version != 1 {
			t.Fatal(got.Ref)
		}
	}
	_, err := put(j, "paper", "paper", "main", 0, text{"甲"})
	must(t, err)
	_, err = put(j, "next", "document", "main/body@left", 1, text{"乙"})
	must(t, err)
	_, err = put(j, "file", "paper_file", "main/f", 0, text{"丙"})
	must(t, err)
	must(t, j.Read(study, []Lock{Papers}, func(v *View) error {
		for kind, want := range map[string][]string{
			"document": {"main/body", "main/body@left", "main/talk", "other/body"},
			"paper":    {"main"}, "paper_file": {"main/f"}, "mention": {},
		} {
			got, err := v.IDs(kind)
			must(t, err)
			if !slices.Equal(got, want) {
				t.Fatal(kind, got)
			}
		}
		// One id for each object: the version of a co-author is not the paper's.
		if o, err := v.Latest("document", "main/body"); err != nil || o.Ref.Version != 1 {
			t.Fatal(o.Ref, err)
		}
		return nil
	}))
	for _, file := range []string{"main/v1.json", "main/documents/body/v1.json", "main/documents/body/incoming/left/v2.json"} {
		if _, err := os.Stat(filepath.Join(dir, "papers/t01@synthetic", file)); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"body", "main/", "/body", "main/../x", "main/a/b", "main/body@", "main/body@a@b", "main/body@a/b", "Main/body"} {
		_, err := put(j, "bad", "document", id, 0, text{"丁"})
		is(t, err, ErrInvalid)
		is(t, j.Read(study, []Lock{Papers}, func(v *View) error { _, err := v.Latest("document", id); return err }), ErrNotFound)
	}
	is(t, j.Read(study, []Lock{Library, Models}, func(v *View) error { _, err := v.Latest("paper", "main"); return err }), errUnlocked)
	is(t, j.Read(study, []Lock{Library, Models}, func(v *View) error { _, err := v.IDs("document"); return err }), errUnlocked)
}

// A writer of a paper does not wait for the literature or the models.
func TestPaperLock(t *testing.T) {
	t.Parallel()
	j := fresh(t)
	done := make(chan error, 1)
	must(t, j.Read(study, []Lock{Library, Models}, func(*View) error {
		go func() { _, err := put(j, "r", "paper", "main", 0, text{"甲"}); done <- err }()
		select {
		case err := <-done:
			return err
		case <-time.After(20 * time.Second):
			t.Error("the paper waited for another lock")
			return nil
		}
	}))
	for _, want := range [][]Lock{{Papers, Library}, {Papers, Models, Library}} {
		if got, ok := ordered(want); !ok || got[len(got)-1] != Papers || got[0] != Library {
			t.Fatal(got)
		}
	}
}

// A figure card with the name of a group is no paper.
func TestCardsAreNoPapers(t *testing.T) {
	t.Parallel()
	j := open(t, t.TempDir())
	for i, o := range [][2]string{{"document", "main/body"}, {"figure_card", "documents"}, {"figure_card", "main"}, {"comparison", "claims"}} {
		_, err := put(j, "r"+string(rune('a'+i)), o[0], o[1], 0, text{"甲"})
		must(t, err)
	}
	must(t, j.Read(study, []Lock{Papers}, func(v *View) error {
		for kind, want := range map[string][]string{"document": {"main/body"}, "paper_claim": {}, "figure_card": {"documents", "main"}, "comparison": {"claims"}} {
			got, err := v.IDs(kind)
			must(t, err)
			if !slices.Equal(got, want) {
				t.Fatal(kind, got)
			}
		}
		return nil
	}))
}

// The files of a change are named from its decision until all of them are there, and
// from then on the versions that it stored are.
func TestUnpublished(t *testing.T) {
	t.Parallel()
	j := open(t, t.TempDir())
	got := map[string]int{}
	j.Fault = func(at string) {
		all, err := j.Unpublished(study)
		must(t, err)
		got[at] = len(all)
		list, err := j.Published(study)
		must(t, err)
		if there := len(list) == 1 && list[0].ID == "main/body" && list[0].Version == 1; there != (at == "published") {
			t.Error(at, list)
		}
	}
	_, err := put(j, "r", "document", "main/body", 0, text{"甲"})
	must(t, err)
	for at, want := range map[string]int{"prepared": 0, "marked": 0, "committed": 1, "first-output": 1, "outputs": 1, "published": 0} {
		if n, reached := got[at]; !reached || n != want {
			t.Fatal(at, n, reached)
		}
	}
}

// A card may be called like a version of a paper.
func TestCardsCalledLikeAVersion(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"v1.json", "v2.json"} {
		j := open(t, t.TempDir())
		for i, o := range [][2]string{{"paper", "main"}, {"figure_card", id}} {
			_, err := put(j, "r"+string(rune('a'+i)), o[0], o[1], 0, text{"甲"})
			must(t, err)
		}
		must(t, j.Read(study, []Lock{Papers}, func(v *View) error {
			for kind, want := range map[string][]string{"paper": {"main"}, "figure_card": {id}} {
				got, err := v.IDs(kind)
				must(t, err)
				if !slices.Equal(got, want) {
					t.Fatal(kind, got)
				}
			}
			return nil
		}))
	}
}

// Who holds another lock reads an intent while its writer puts the next state in
// its place.
func TestReadWhileReplaced(t *testing.T) {
	t.Parallel()
	j := fresh(t)
	must(t, replace(j.Root, "x/a", []byte("whole")))
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				if b, err := read(j.Root, "x/a"); err != nil || string(b) != "whole" {
					t.Error(string(b), err)
					return
				}
			}
		})
	}
	for range 2000 {
		must(t, j.Root.WriteFile("x/b", []byte("whole"), 0600))
		must(t, j.Root.Rename("x/b", "x/a"))
	}
	close(stop)
	wg.Wait()
}
