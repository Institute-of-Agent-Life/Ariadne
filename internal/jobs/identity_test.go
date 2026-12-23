package jobs

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The system can take a while to say when a process started. The holder of a run
// is there all the time, so that is no reason to give the run up.
func TestSlowAnswerAboutTheHolder(t *testing.T) {
	s := setup(t)
	j := &Job{ID: ID("slow")}
	must(t, s.Root.MkdirAll(j.dir(), 0700))
	hold := exec.Command("sleep", "60")
	must(t, hold.Start())
	defer func() { hold.Process.Kill(); hold.Wait() }()
	want := processStart(hold.Process.Pid)

	real, e := exec.LookPath("ps")
	must(t, e)
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "ps"), []byte("#!/bin/sh\nmkdir '"+dir+"/asked' 2>/dev/null && sleep 4\nexec "+real+" \"$@\"\n"), 0700))
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	g := &Group{store: s, JobID: j.ID, PGID: hold.Process.Pid}
	must(t, g.Record(hold.Process.Pid, "hold"))
	if st, e := s.leader(j); e != nil || want == "" || st.Start != want {
		t.Fatalf("%+v %q %v", st, want, e)
	}
}
