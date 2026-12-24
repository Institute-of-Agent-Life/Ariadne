package access

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestS01_R18_08_Marker(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	runs, work := s.Runs, filepath.Join(w.dir, "work")
	work, e := filepath.EvalSymlinks(work)
	must(t, e)
	if at, e := Workspace(runs, ""); at != "" || e != nil {
		t.Error("runs of no workspace:", at, e)
	}
	if at, e := Workspace(runs, "given"); at != "given" || e != nil {
		t.Error("given:", at, e)
	}
	must(t, s.MarkLocked())
	first := w.text(Place{inRuns, Marker})
	must(t, w.open().MarkLocked())
	if w.text(Place{inRuns, Marker}) != first {
		t.Error("the marker changed")
	}
	for _, given := range []string{"", work} {
		if at, e := Workspace(runs, given); at != work || e != nil {
			t.Error(at, e)
		}
	}
	other, _ := lab(t)
	_, e = Workspace(runs, other.Work.Name())
	is(t, "a workspace without a name", e, ErrUnknown)
	must(t, other.MarkLocked())
	_, e = Workspace(runs, other.Work.Name())
	is(t, "another workspace", e, ErrOther)
	other.Runs = runs
	is(t, "mark the runs of another", other.MarkLocked(), ErrOther)

	// It was moved. Until somebody opens it, nobody knows where it is.
	moved := filepath.Join(filepath.Dir(work), "moved")
	must(t, os.Rename(work, moved))
	_, e = Workspace(runs, "")
	is(t, "not there", e, ErrUnknown)
	if at, e := Workspace(runs, moved); at != moved || e != nil {
		t.Error(at, e)
	}
	root, e := os.OpenRoot(moved)
	must(t, e)
	defer root.Close()
	s.Work = root
	must(t, s.MarkLocked())
	if at, e := Workspace(runs, ""); at != moved || e != nil {
		t.Error(at, e)
	}

	id, e := workspaceID(root)
	must(t, e)
	for name, bad := range map[string]string{"nowhere": `{"workspace_id":"` + id + `","workspace":"x"}`, "cut": "{", "no name": `{"workspace_id":"","workspace":"/x"}`, "relative": `{"workspace_id":"work-1","workspace":"x"}`} {
		w.write(Place{inRuns, Marker}, bad)
		_, e = Workspace(runs, moved)
		is(t, name, e, ErrUnknown)
		if name != "nowhere" { // that is what marking it again is for
			is(t, name+", mark", s.MarkLocked(), ErrUnknown)
		}
	}
}

// The name of the workspace comes first, so its marker is never without one.
func TestS01_R18_08_MarkerInterrupted(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	interrupt(t, s, "wrote .workspace.json", 1, func() { s.MarkLocked() })
	must(t, w.open().MarkLocked())
	if _, e := Workspace(s.Runs, ""); e != nil {
		t.Error(e)
	}
}

// Another workspace has locks of its own, so only the runs can tell the two apart.
func TestS01_R18_08_TwoMarkers(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	other, _ := lab(t)
	other.Runs = w.open().Runs
	s.fault = func(at string) {
		if at == "wrote .workspace.json" {
			must(t, other.MarkLocked())
		}
	}
	is(t, "the second", s.MarkLocked(), ErrOther)
	must(t, other.MarkLocked())
	list, e := os.ReadDir(s.Runs.Name())
	must(t, e)
	for _, d := range list {
		if !d.IsDir() && d.Name() != Marker {
			t.Error("left among the runs:", d.Name())
		}
	}

	// It waits as long as another one is at it.
	dir, e := s.Runs.Open(".")
	must(t, e)
	defer dir.Close()
	must(t, syscall.Flock(int(dir.Fd()), syscall.LOCK_SH)) // which only a lock for writing waits for
	done := make(chan error, 1)
	go func() { done <- other.MarkLocked() }()
	select {
	case e = <-done:
		t.Error("did not wait:", e)
	case <-time.After(300 * time.Millisecond):
		must(t, syscall.Flock(int(dir.Fd()), syscall.LOCK_UN))
		must(t, <-done)
	}
}
