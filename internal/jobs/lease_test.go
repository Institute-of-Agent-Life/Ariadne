package jobs

import (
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
