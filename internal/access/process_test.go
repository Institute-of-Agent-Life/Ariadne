package access

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	files "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// A process that is killed in the middle of its work leaves nothing that can be
// read, and an erasure can go on after it.
func TestS01_R18_08_KilledHolder(t *testing.T) {
	if dir := os.Getenv("S01A_LEASE"); dir != "" {
		_, w := lab(t)
		w.dir = dir
		l := lease(t, w.open(), capture(mays))
		w.write(Place{inWork, draft.Path + "/content.json"}, "合成副本")
		fmt.Println("held", l.ID())
		io.Copy(io.Discard, os.Stdin)
		t.Fatal("not killed")
	}
	t.Parallel()
	s, w := lab(t)
	c := exec.Command(os.Args[0], "-test.run=^TestS01_R18_08_KilledHolder$")
	// It cannot clear its own folder.
	c.Env = append(os.Environ(), "S01A_LEASE="+w.dir, "TMPDIR="+t.TempDir())
	in, e := c.StdinPipe()
	must(t, e)
	defer in.Close()
	out, e := c.StdoutPipe()
	must(t, e)
	must(t, c.Start())
	defer c.Process.Kill()
	line, e := bufio.NewReader(out).ReadString('\n')
	must(t, e)
	var id string
	_, e = fmt.Sscanf(line, "held %s", &id)
	must(t, e)
	x := withdraw(t, s, "q1", may, Keep{})
	p := planned(t, s, x.Seq)
	if len(p.InFlight) != 1 || p.InFlight[0].ID != id || !w.there(draft) {
		t.Fatal("while it lives:", p.InFlight)
	}
	var busy *InFlightError
	if _, e = erase(s, "e1", p, mayFile); !errors.As(e, &busy) || !w.there(mayFile) {
		t.Error("erased beside it:", e)
	}
	must(t, c.Process.Signal(syscall.SIGKILL))
	c.Wait()
	at := Place{inWork, "quarantine/" + id + "/0/content.json"}
	p = planned(t, s, x.Seq)
	if verdict(t, p, at, Erasable); w.there(draft) || len(p.InFlight) != 0 {
		t.Error("after it:", p.InFlight)
	}
	_, e = erase(s, "e1", p, mayFile, at)
	if must(t, e); w.there(mayFile) || w.there(at) {
		t.Error("not erased")
	}
}

// Checks run beside a writer without a lock. They never take a log that grows for
// one that lost something, and see a withdrawal as soon as it is made.
func TestS01_R18_08_ChecksBesideWriter(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	until := day.Add(time.Hour)
	permit(t, s, "q0", may, &until, Keep{})
	stop := make(chan struct{})
	var wait sync.WaitGroup
	for range 3 {
		mine := w.open()
		wait.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				if e := mine.Check(&t01, Original, capture(mays)); e != nil {
					t.Error("beside the writer:", e)
					return
				}
			}
		})
	}
	for i := range 40 {
		withdraw(t, s, fmt.Sprintf("w%d", i), File(t01, files.Hash([]byte{byte(i)})), Keep{})
	}
	withdraw(t, s, "last", june, Keep{})
	is(t, "at once", w.open().Check(&t01, Original, capture(junes)), ErrRevoked)
	close(stop)
	wait.Wait()
	if t.Failed() {
		return
	}

	// All of them see the date pass at the same time, and one writes it down.
	w.now = until
	for range 6 {
		mine := w.open()
		wait.Go(func() { is(t, "over", mine.Check(&t01, Original, capture(mays)), ErrRevoked) })
	}
	wait.Wait()
	w.now = day
	is(t, "set back", w.open().Check(&t01, Original, capture(mays)), ErrRevoked)
}

// An erasure that did not see the registration may have counted on it.
func TestS01_R18_08_LostRegistration(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	l := lease(t, s, capture(mays))
	w.write(Place{inWork, draft.Path + "/content.json"}, "合成副本")
	must(t, os.RemoveAll(filepath.Join(w.dir, "work/access/t01@synthetic/leases")))
	is(t, "publish", l.PublishLocked(func() error { t.Error("published"); return nil }), refs.ErrDamaged)
	if w.there(draft) || !w.there(Place{inWork, "quarantine/" + l.ID() + "/0/content.json"}) {
		t.Error("the content is still there")
	}
}
