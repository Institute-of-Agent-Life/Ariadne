package jobs

import (
	"bufio"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

// Between fork and exec a process that is being started has a copy of every open
// file. It must not keep a job locked whose holder is done, or recovery would
// take the job for one that still runs.
func TestLeaseEndsWithItsHolder(t *testing.T) {
	s := setup(t)
	l, e := s.lock("run.lock", true)
	must(t, e)
	child, e := syscall.Dup(int(l.Fd()))
	must(t, e)
	defer syscall.Close(child)
	if _, e = s.lock("run.lock", true); e == nil {
		t.Fatal("two holders")
	}
	must(t, l.Close())
	next, e := s.lock("run.lock", true)
	if e != nil {
		t.Fatal("still locked after its holder closed it: ", e)
	}
	// A second close of the first holder does not touch the next one.
	l.Close()
	if _, e = s.lock("run.lock", true); e == nil {
		t.Fatal("two holders")
	}
	must(t, next.Close())
}

// Whoever sends a search holds it, in every process, until that one ends in any way.
func TestHoldSearch(t *testing.T) {
	const holder = "ARIADNE_TEST_HOLDER"
	if dir := os.Getenv(holder); dir != "" {
		root, e := os.OpenRoot(dir)
		must(t, e)
		release, e := (&Store{Root: root}).HoldSearch("job")
		must(t, e)
		if release == nil {
			t.Fatal("not free")
		}
		os.Stdout.WriteString("held\n")
		select {}
	}
	s := setup(t)
	must(t, s.Root.MkdirAll("jobs/job", 0700))
	release, e := s.HoldSearch("job")
	must(t, e)
	if second, e := s.HoldSearch("job"); second != nil || e != nil {
		t.Fatal("two holders", e)
	}
	release()

	cmd := exec.Command(os.Args[0], "-test.run=^TestHoldSearch$")
	cmd.Env = append(os.Environ(), holder+"="+s.Root.Name())
	out, e := cmd.StdoutPipe()
	must(t, e)
	must(t, cmd.Start())
	line, e := bufio.NewReader(out).ReadString('\n')
	if second, bad := s.HoldSearch("job"); line != "held\n" || second != nil || bad != nil {
		t.Error("not held by the other process:", line, e, bad)
	}
	must(t, cmd.Process.Kill())
	cmd.Wait()
	if release, e = s.HoldSearch("job"); release == nil || e != nil {
		t.Fatal("still held by a process that ended", e)
	}
	release()
	if _, e = s.HoldSearch("../job"); e == nil {
		t.Fatal("not the name of a job")
	}
}
