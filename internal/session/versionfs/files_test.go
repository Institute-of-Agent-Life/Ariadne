package versionfs

import (
	"io"
	"os"
	"sync"
	"testing"
)

// A reader without the lock of the writer meets the old file or the new one, and
// never damage.
func TestFileWhileReplaced(t *testing.T) {
	r, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	put := func(name string) {
		if err := r.WriteFile(name, []byte("whole"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("a")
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
				f, err := File(r, "a", os.O_RDONLY)
				if err != nil {
					t.Error(err)
					return
				}
				b, err := io.ReadAll(f)
				f.Close()
				if err != nil || string(b) != "whole" {
					t.Error(string(b), err)
					return
				}
			}
		})
	}
	for range 2000 {
		put("b")
		if err := r.Rename("b", "a"); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
}
