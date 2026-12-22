package policy

import (
	"os"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func TestLateRunsVolume(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	s := &jobs.Store{Root: root}
	vol := "external"
	probe := func(p string) (string, error) {
		if p == "runs" {
			return vol, nil
		}
		return "work", nil
	}
	for _, r := range []string{"", "runs", "", "runs"} {
		if e = CheckVolumes(s, r, probe); e != nil {
			t.Fatal("first separate volume", e)
		}
	}
	vol = "changed"
	if CheckVolumes(s, "runs", probe) == nil {
		t.Fatal("replaced")
	}
}
