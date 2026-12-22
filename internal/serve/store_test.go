package serve

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"
)

func TestPublication(t *testing.T) {
	runs, id := fixture(t)
	before := snapshot(t, runs)
	req := createFor(id)
	key := selectionID(id, req.RequestID)
	t.Run("resync", func(t *testing.T) {
		work := t.TempDir()
		a := setup(t, runs, work)
		n := 0
		a.store.syncParent = func() error {
			n++
			if n <= 2 {
				return errors.New("injected")
			}
			return syncDirectory(a.store.root)
		}
		b := request(t, a, selections, req, 500)
		if !bytes.Contains(b, []byte("未确认")) {
			t.Fatal(string(b))
		}
		file := filepath.Join(work, "selections", key, "selection.json")
		original, err := os.ReadFile(file)
		must(t, err)
		snapshotBefore := snapshot(t, work)
		request(t, a, selections, req, 500)
		b = request(t, a, selections, req, 200)
		var got, saved selection
		must(t, json.Unmarshal(original, &saved))
		must(t, json.Unmarshal(b, &got))
		if n != 3 || !reflect.DeepEqual(saved, got) || !reflect.DeepEqual(snapshotBefore, snapshot(t, work)) {
			t.Fatal("durability retry changed data", n)
		}
	})
	t.Run("existing", func(t *testing.T) {
		work := t.TempDir()
		a := setup(t, runs, work)
		var existing []byte
		a.store.beforeRename = func(tmp, id string) {
			root := a.store.root
			b, err := root.ReadFile(tmp + "/selection.json")
			must(t, err)
			var prior selection
			must(t, json.Unmarshal(b, &prior))
			prior.Note = "先发布"
			existing, err = json.Marshal(prior)
			must(t, err)
			must(t, root.Mkdir(id, 0700))
			must(t, root.WriteFile(id+"/selection.json", existing, 0600))
		}
		request(t, a, selections, req, 409)
		b, err := a.store.root.ReadFile(key + "/selection.json")
		must(t, err)
		if existing == nil || !bytes.Equal(b, existing) {
			t.Fatal("overwritten")
		}
	})
	t.Run("parallel", func(t *testing.T) {
		a := setup(t, runs, t.TempDir())
		ready := make(chan struct{}, 2)
		release := make(chan struct{})
		a.store.beforeRename = func(tmp, id string) {
			ready <- struct{}{}
			select {
			case <-release:
			case <-time.After(25 * time.Second):
				t.Error("timeout")
			}
		}
		result := make(chan int, 2)
		raw, err := json.Marshal(req)
		must(t, err)
		for range 2 {
			go func() { result <- call(a, "POST", selections, raw).Code }()
		}
		for range 2 {
			select {
			case <-ready:
			case <-time.After(30 * time.Second):
				close(release)
				t.Fatal("publication timeout")
			}
		}
		close(release)
		var codes []int
		for range 2 {
			select {
			case c := <-result:
				codes = append(codes, c)
			case <-time.After(30 * time.Second):
				t.Fatal("response timeout")
			}
		}
		sort.Ints(codes)
		if codes[0] != 200 || codes[1] != 201 {
			t.Fatal(codes)
		}
		var list struct{ Selections []selection }
		must(t, json.Unmarshal(request(t, a, selections, nil, 200), &list))
		if len(list.Selections) != 1 || list.Selections[0].ID != key {
			t.Fatal(list)
		}
	})
	t.Run("damaged", func(t *testing.T) {
		work := t.TempDir()
		a := setup(t, runs, work)
		saved := request(t, a, selections, req, 201)
		root := a.store.root
		var invalid selection
		must(t, json.Unmarshal(saved, &invalid))
		invalid.RequestID = "88888888888888888888888888888888"
		invalid.ID = selectionID(id, invalid.RequestID)
		invalid.Items[0].PathUp[1].Level = "unknown"
		invalidBytes, err := json.Marshal(invalid)
		must(t, err)
		for name, data := range map[string][]byte{
			".tmp-leftover": []byte("{"), "invalid": []byte("{"),
			"sel-00000000000000000000000000000000": saved,
			"sel-11111111111111111111111111111111": []byte("{}"),
			"sel-22222222222222222222222222222222": []byte("{"),
			invalid.ID:                             invalidBytes,
		} {
			must(t, root.Mkdir(name, 0700))
			must(t, root.WriteFile(name+"/selection.json", data, 0600))
		}
		stable := snapshot(t, work)
		var list struct {
			Selections []selection
			Damaged    []struct{ Name, Reason string }
		}
		must(t, json.Unmarshal(request(t, a, selections, nil, 200), &list))
		if len(list.Selections) != 1 || len(list.Damaged) != 5 {
			t.Fatalf("valid=%d damaged=%d, want 1 and 5", len(list.Selections), len(list.Damaged))
		}
		for _, p := range list.Damaged {
			if p.Name == ".tmp-leftover" || p.Reason == "" {
				t.Fatal(p)
			}
		}
		if !reflect.DeepEqual(stable, snapshot(t, work)) {
			t.Fatal("cleaned damaged files")
		}
	})
	if !reflect.DeepEqual(before, snapshot(t, runs)) {
		t.Fatal("publication changed runs")
	}
}

func TestStoreLocation(t *testing.T) {
	runs, id := fixture(t)
	req := createFor(id)
	raw, err := json.Marshal(req)
	must(t, err)
	for _, mode := range []string{"moved", "replaced", "workspace", "beforeRename"} {
		t.Run(mode, func(t *testing.T) {
			work := filepath.Join(filepath.Dir(runs), mode)
			must(t, os.Mkdir(work, 0700))
			a := setup(t, runs, work)
			src := filepath.Join(work, "selections")
			dst := filepath.Join(runs, "selections")
			var before map[string]string
			move := func() {
				must(t, os.Rename(src, dst))
				if mode == "replaced" {
					must(t, os.Mkdir(src, 0700))
				}
				before = snapshot(t, runs)
			}
			switch mode {
			case "beforeRename":
				a.store.beforeRename = func(tmp, id string) { move() }
			case "workspace":
				// Put the original selections back under a different workspace inode.
				must(t, os.Rename(work, work+"-old"))
				must(t, os.Mkdir(work, 0700))
				must(t, os.Rename(filepath.Join(work+"-old", "selections"), src))
				before = snapshot(t, work)
			default:
				move()
			}
			w := call(a, "POST", selections, raw)
			check := runs
			if mode == "workspace" {
				check = work
			}
			unchanged := reflect.DeepEqual(before, snapshot(t, check))
			if w.Code != 500 || !unchanged {
				t.Errorf("POST=%d snapshot unchanged=%t, want 500 and true", w.Code, unchanged)
			}

			a.store.beforeRename = nil
			switch mode {
			case "workspace":
				must(t, os.Rename(src, filepath.Join(work+"-old", "selections")))
				must(t, os.Remove(work))
				must(t, os.Rename(work+"-old", work))
			default:
				if mode == "replaced" {
					must(t, os.Remove(src))
				}
				must(t, os.Rename(dst, src))
			}
			if !t.Failed() {
				request(t, a, selections, req, 201)
			}
		})
	}
}
