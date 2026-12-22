package jobs

import (
	"os"
	"syscall"
	"testing"
)

// A child that starts while a lock is held has a copy of its file. The copy must
// not keep the lock from the next one once the holder has let go.
func TestLockEndsWithItsHolder(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	s := &Store{Root: root}
	l, e := s.lock("run.lock", true)
	if e != nil {
		t.Fatal(e)
	}
	copied, e := syscall.Dup(int(l.Fd()))
	if e != nil {
		t.Fatal(e)
	}
	defer syscall.Close(copied)
	if _, e = s.lock("run.lock", true); e != syscall.EWOULDBLOCK {
		t.Fatal("a held lock was given twice", e)
	}
	if e = l.Close(); e != nil {
		t.Fatal(e)
	}
	next, e := s.lock("run.lock", true)
	if e != nil {
		t.Fatal(e)
	}
	next.Close()
}
