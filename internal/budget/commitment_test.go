package budget

import (
	"errors"
	"os"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func TestHoldRebuild(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	s := &jobs.Store{Root: root}
	cfg := Config{Studies: map[string]Limits{"s@synthetic": {Cost: 10}}, Prices: map[string]int64{"m": 6}}
	if e = Publish(s, cfg, true, 0); e != nil {
		t.Fatal(e)
	}
	r := Request{Study: "s", Synthetic: jobs.Synthetic, Channel: "c", Price: "m", Seconds: 2}
	if e = Reserve(s, &jobs.Job{ID: "first"}, r); e != nil {
		t.Fatal(e)
	}
	if e = root.Remove(file("first")); e != nil {
		t.Fatal(e)
	}
	if e = Reserve(s, &jobs.Job{ID: "second"}, r); !errors.Is(e, ErrLimit) {
		t.Error("6+6 over limit 10", e)
	}
	if _, e = root.Stat(file("first")); e != nil {
		t.Error("no rebuild", e)
	}
}
