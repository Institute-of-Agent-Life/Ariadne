package jobs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The holder of a run is there all the time, so nothing that is slow or missing on a
// busy machine is a reason to give the run up. Older records have the start as ps
// writes it, and still name the same process.
func TestHolderIsKnownWithoutHelp(t *testing.T) {
	s := setup(t)
	j := &Job{ID: ID("slow")}
	must(t, s.Root.MkdirAll(j.dir(), 0700))
	hold := exec.Command("sleep", "60")
	must(t, hold.Start())
	defer func() { hold.Process.Kill(); hold.Wait() }()
	ps := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(hold.Process.Pid))
	ps.Env = append(os.Environ(), "LC_ALL=C")
	want, e := ps.Output()
	must(t, e)

	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "ps"), []byte("#!/bin/sh\nexit 1\n"), 0700))
	t.Setenv("PATH", dir)
	g := &Group{store: s, JobID: j.ID, PGID: hold.Process.Pid}
	must(t, g.Record(hold.Process.Pid, "hold"))
	if st, e := s.leader(j); e != nil || len(want) == 0 || st.Start != strings.TrimSpace(string(want)) {
		t.Fatalf("%+v %q %v", st, want, e)
	}
}

func TestStartIsWrittenAlike(t *testing.T) {
	for at, want := range map[time.Time]string{
		time.Date(2026, 3, 5, 4, 3, 2, 987654000, time.Local): "Thu Mar  5 04:03:02 2026",
		time.Date(2026, 12, 24, 16, 30, 59, 0, time.Local):    "Thu Dec 24 16:30:59 2026",
	} {
		if got := written(at); got != want {
			t.Errorf("%q %q", got, want)
		}
	}
}

// A group can have more members than fit into the first answer. Each is listed, and
// whether it is stopped.
func TestMembersOfAGroup(t *testing.T) {
	all := []*exec.Cmd{}
	defer func() {
		for _, c := range all {
			c.Process.Kill()
			c.Wait()
		}
	}()
	for range 40 {
		c := exec.Command("sleep", "60")
		c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if len(all) > 0 {
			c.SysProcAttr.Pgid = all[0].Process.Pid
		}
		must(t, c.Start())
		all = append(all, c)
	}
	pg := all[0].Process.Pid
	must(t, syscall.Kill(all[7].Process.Pid, syscall.SIGSTOP))
	var got map[int]bool
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && !got[all[7].Process.Pid]; time.Sleep(10 * time.Millisecond) {
		got = groupMembers(pg)
	}
	if len(got) != 40 {
		t.Fatal(len(got))
	}
	for i, c := range all {
		if stopped, ok := got[c.Process.Pid]; !ok || stopped != (i == 7) {
			t.Error(i, ok, stopped)
		}
	}
	if len(groupMembers(os.Getpid()<<8|1<<30)) != 0 {
		t.Error("members of no group")
	}
	if _, e := StartOf(1 << 30); e == nil {
		t.Error("a start of no process")
	}
}
