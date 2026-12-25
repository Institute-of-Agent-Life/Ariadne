package refs

import (
	"bufio"
	"cmp"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

var (
	first  = Study{ID: "a", Synthetic: true}
	second = Study{ID: "b", Synthetic: true}
)

// note is a line that says how many lines the other study had.
type note struct {
	Seq   int `json:"seq"`
	Other int `json:"other"`
}

func heed(j *Journal, s, other Study, request string) (Result, error) {
	return j.Write(Request{Study: s, ID: request, Op: "heed", By: Researcher(), Locks: []Lock{Library}, Beside: []Study{other}}, func(tx *Tx) error {
		v, err := tx.Beside(other)
		if err != nil {
			return err
		}
		lines, err := v.Lines("review", Sole)
		if err != nil {
			return err
		}
		_, err = tx.Append("review", Sole, func(seq int) any { return note{seq, len(lines)} })
		return err
	})
}

func notes(t *testing.T, j *Journal, s Study) (out []note) {
	t.Helper()
	must(t, j.Read(s, []Lock{Library}, func(v *View) error {
		lines, err := v.Lines("review", Sole)
		for _, l := range lines {
			var x note
			must(t, json.Unmarshal(l, &x))
			out = append(out, x)
		}
		return err
	}))
	return out
}

// child runs this test in another process.
func child(t *testing.T, name string, env ...string) (*exec.Cmd, io.WriteCloser, *bufio.Reader) {
	t.Helper()
	bin, err := os.Executable()
	must(t, err)
	c := exec.Command(bin, "-test.run=^"+name+"$")
	c.Env, c.Stderr = append(os.Environ(), env...), os.Stderr
	in, err := c.StdinPipe()
	must(t, err)
	out, err := c.StdoutPipe()
	must(t, err)
	must(t, c.Start())
	return c, in, bufio.NewReader(out)
}

// Two processes write in one study each and read the other one. Neither waits
// for the other for ever, and what each of them read was still so when its own
// line was there.
func TestBesideEachOther(t *testing.T) {
	const rounds = 25
	run := func(j *Journal, s, other Study) error {
		for i := range rounds {
			if _, err := heed(j, s, other, "r-"+strconv.Itoa(i)); err != nil {
				return err
			}
		}
		return nil
	}
	if dir := os.Getenv("REFS_BESIDE"); dir != "" {
		os.Stdout.WriteString("ready\n")
		bufio.NewReader(os.Stdin).ReadString('\n')
		if err := run(open(t, dir), second, first); err != nil {
			os.Stderr.WriteString(err.Error())
			os.Exit(3)
		}
		os.Exit(0)
	}
	t.Parallel()
	dir := t.TempDir()
	c, in, out := child(t, "TestBesideEachOther", "REFS_BESIDE="+dir)
	_, err := out.ReadString('\n')
	must(t, err)
	done := make(chan error, 2)
	j := open(t, dir)
	in.Write([]byte("\n"))
	go func() { done <- run(j, first, second) }()
	go func() { done <- c.Wait() }()
	late := time.After(100 * time.Second)
	for range 2 {
		select {
		case err := <-done:
			must(t, err)
		case <-late:
			c.Process.Kill()
			t.Fatal("the two wait for each other")
		}
	}
	a, b := notes(t, j, first), notes(t, j, second)
	if len(a) != rounds || len(b) != rounds {
		t.Fatal(len(a), len(b))
	}
	for _, x := range a {
		for _, y := range b {
			if before := y.Seq <= x.Other; before == (x.Seq <= y.Other) {
				t.Fatalf("%+v and %+v both came first, or neither", x, y)
			}
		}
	}
}

// A process that ends after its change was decided leaves it to the next one,
// also when the other study has moved on. Before that nothing has happened.
func TestBesideCrash(t *testing.T) {
	if dir := os.Getenv("REFS_BESIDE_DIR"); dir != "" {
		j := open(t, dir)
		j.Fault = func(at string) {
			if at == os.Getenv("REFS_AT") {
				os.Stdout.WriteString(at + "\n")
				io.Copy(io.Discard, os.Stdin)
			}
		}
		heed(j, first, second, "r")
		os.Exit(4)
	}
	t.Parallel()
	for at, want := range map[string]int{prepared: 0, "marked": 0, committed: 1, "outputs": 1} {
		t.Run(at, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			c, in, out := child(t, "TestBesideCrash", "REFS_BESIDE_DIR="+dir, "REFS_AT="+at)
			defer in.Close()
			if got, err := out.ReadString('\n'); err != nil || strings.TrimSpace(got) != at {
				c.Process.Kill()
				t.Fatal("did not reach", got, err)
			}
			must(t, c.Process.Signal(syscall.SIGKILL))
			c.Wait()
			j := open(t, dir)
			_, err := put2(j, second, "moved")
			must(t, err)
			if got := notes(t, j, first); len(got) != want || want == 1 && got[0].Other != 0 {
				t.Fatalf("%+v", got)
			}
			_, err = heed(j, first, second, "r")
			must(t, err)
			if got := notes(t, j, first); len(got) != 1 || got[0].Other != 1-want {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func put2(j *Journal, s Study, request string) (Result, error) {
	return j.Write(Request{Study: s, ID: request, Op: "note", By: Researcher(), Locks: []Lock{Library}}, func(tx *Tx) error {
		_, err := tx.Append("review", Sole, func(seq int) any { return note{Seq: seq} })
		return err
	})
}

// Everybody takes locks in one order: those of a lower level first, and in a level
// by the study, with one's own study among them. An id comes before all that it
// begins, whatever a path would add to it.
func TestBesideOrder(t *testing.T) {
	t.Parallel()
	of := func(ids ...string) (out []Study) {
		for _, id := range ids {
			name, real := strings.CutPrefix(id, "real:")
			out = append(out, Study{ID: name, Synthetic: !real})
		}
		return out
	}
	sorted := of("a0", "b", "a", "a-1", "real:a0", "real:a", "real:a-1")
	slices.SortFunc(sorted, Study.Compare)
	if want := of("real:a", "a", "real:a-1", "a-1", "real:a0", "a0", "b"); !slices.Equal(sorted, want) {
		t.Fatal(sorted)
	}
	for i, x := range sorted {
		for k, y := range sorted {
			if x.Compare(y) != cmp.Compare(i, k) {
				t.Fatal(x, y)
			}
		}
	}
	for i, own := range of("a", "a-1", "a0") {
		all := of("a", "a-1", "a0")
		beside, err := besides(own, []Study{all[2], all[0], all[1]})
		must(t, err)
		if want := slices.Delete(slices.Clone(all), i, i+1); !slices.Equal(beside, want) {
			t.Fatal(beside)
		}
		want := []guard{{all[0], Library}, {all[1], Library}, {all[2], Library}, {own, Models}, {own, Protocols}, {own, Papers}, {own, Reasoning}}
		if got := guards(own, levels, beside); !slices.Equal(got, want) {
			t.Fatal(got)
		}
	}
	third := Study{ID: "c", Synthetic: true}
	beside, err := besides(second, []Study{third, second, first, third})
	must(t, err)
	got := guards(second, []Lock{Papers, Models, Library, Protocols}, beside)
	want := []guard{{first, Library}, {second, Library}, {third, Library}, {second, Models}, {second, Protocols}, {second, Papers}}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
	// Who writes a paper has the lock of the paper last, whatever its name is.
	if got = guards(first, []Lock{Papers}, []Study{second}); !slices.Equal(got, []guard{{second, Library}, {first, Papers}}) {
		t.Fatal(got)
	}
}

// What another study has not finished is finished before anybody reads it from
// here, also when that takes more of its locks.
func TestBesideUnfinished(t *testing.T) {
	t.Parallel()
	for _, locks := range [][]Lock{{Library}, {Library, Models}, {Library, Papers}, levels} {
		// Each of the two reads others too, among them the one that comes for its answer.
		for _, first := range []Study{{ID: "a", Synthetic: true}, {ID: "b0", Synthetic: true}} {
			j := fresh(t)
			third := Study{ID: "b-1", Synthetic: true}
			q := Request{Study: second, ID: "r", Op: "op", By: Researcher(), Locks: locks, Beside: []Study{first, third}}
			interrupted(t, j, committed, func() error {
				_, err := j.Write(q, func(tx *Tx) error {
					return written(tx, locks)
				})
				return err
			})
			_, err := heed(j, first, second, "r")
			must(t, err)
			if got := notes(t, j, first); len(got) != 1 || got[0].Other != 1 {
				t.Fatalf("%v: %+v", locks, got)
			}
			// Whoever began it finds the answer, and plans nothing again.
			q.Beside = []Study{third, first}
			res, err := j.Write(q, func(*Tx) error { t.Error("planned again"); return nil })
			must(t, err)
			if known, ok, err := j.Answered(q); err != nil || !ok || len(known.Outputs) != len(locks) || len(res.Outputs) != len(locks) {
				t.Fatal(known, ok, err)
			}
		}
	}
}

// written has one output for each lock.
func written(tx *Tx, locks []Lock) error {
	for kind, lock := range map[string]Lock{"model": Models, "design": Protocols, "paper": Papers, "reasoning_finding": Reasoning} {
		if !slices.Contains(locks, lock) {
			continue
		}
		if _, err := tx.Put(kind, "m", 0, text{"甲"}); err != nil {
			return err
		}
	}
	_, err := tx.Append("review", Sole, func(seq int) any { return note{Seq: seq} })
	return err
}

// An operation sees the library of the studies that it named, and nothing else.
func TestBesideNamed(t *testing.T) {
	t.Parallel()
	j := fresh(t)
	_, err := put2(j, second, "r")
	must(t, err)
	third := Study{ID: "c", Synthetic: true}
	must(t, j.ReadBeside(first, levels, []Study{second, first, second}, func(v *View) error {
		own, err := v.Beside(first)
		must(t, err)
		other, err := v.Beside(second)
		must(t, err)
		if lines, err := other.Lines("review", Sole); err != nil || len(lines) != 1 {
			t.Fatal(lines, err)
		}
		for _, kind := range []string{"model", "design", "paper", "document"} {
			_, err = own.IDs(kind)
			must(t, err)
			_, err = other.IDs(kind)
			is(t, err, errUnlocked)
		}
		_, err = v.Beside(third)
		is(t, err, errUnlocked)
		_, err = other.Beside(first)
		is(t, err, errUnlocked)
		return nil
	}))
	must(t, j.Read(first, []Lock{Library}, func(v *View) error {
		_, err := v.Beside(second)
		is(t, err, errUnlocked)
		return nil
	}))
	for _, x := range []Study{{ID: "b"}, {ID: "a"}} {
		_, err = heed(j, first, x, "real")
		is(t, err, ErrStudy)
		is(t, j.ReadBeside(x, []Lock{Library}, []Study{first}, func(*View) error { t.Fatal("read"); return nil }), ErrStudy)
	}
	_, err = heed(j, first, Study{ID: "../b", Synthetic: true}, "bad")
	is(t, err, ErrInvalid)

	_, err = heed(j, first, second, "same")
	must(t, err)
	_, err = heed(j, first, third, "same")
	is(t, err, ErrConflict)
	if got := notes(t, j, first); len(got) != 1 {
		t.Fatalf("%+v", got)
	}
}

// The studies beside are part of what was asked for. The same id with other ones
// is another request, for whoever writes and for whoever only asks for the answer.
func TestBesideIsAsked(t *testing.T) {
	t.Parallel()
	third := Study{ID: "c", Synthetic: true}
	for _, empty := range []bool{false, true} {
		j := fresh(t)
		planned := 0
		send := func(beside ...Study) (Result, error) {
			return j.Write(scan(empty, beside...), func(tx *Tx) error {
				if planned++; empty {
					return nil
				}
				_, err := tx.Append("review", Sole, func(seq int) any { return note{Seq: seq} })
				return err
			})
		}
		_, known, err := j.Answered(scan(empty, second, third))
		if must(t, err); known {
			t.Fatal("nobody has sent it yet")
		}
		made, err := send(second, third)
		must(t, err)
		// Naming them in another order, twice, or with one's own study asks for the same.
		for _, same := range [][]Study{{second, third}, {third, second}, {second, first, third, second}} {
			again, err := send(same...)
			must(t, err)
			known, ok, err := j.Answered(scan(empty, same...))
			must(t, err)
			if !ok || planned != 1 || len(again.Outputs) != len(made.Outputs) || len(known.Outputs) != len(made.Outputs) {
				t.Fatal(same, ok, planned)
			}
		}
		for _, other := range [][]Study{nil, {second}, {third}, {first}} {
			_, err = send(other...)
			is(t, err, ErrConflict)
			_, _, err = j.Answered(scan(empty, other...))
			is(t, err, ErrConflict)
		}
		_, _, err = j.Answered(scan(empty, Study{ID: "b"}))
		is(t, err, ErrStudy)
		_, _, err = j.Answered(scan(empty, Study{ID: "../b", Synthetic: true}))
		is(t, err, ErrInvalid)
	}
}

// Whoever holds dispatch.lock can read other studies too. They stay as they are
// until its line is there.
func TestWriteLockedBeside(t *testing.T) {
	t.Parallel()
	j := open(t, t.TempDir())
	line := func(s Study, request string) (Result, error) {
		return j.Write(Request{Study: s, ID: request, Op: "line", By: Researcher(), Locks: []Lock{Library}}, func(tx *Tx) error {
			_, err := tx.Append("review", Sole, func(seq int) any { return note{Seq: seq} })
			return err
		})
	}
	_, err := line(second, "one")
	must(t, err)
	done := make(chan error, 1)
	_, err = j.WriteLocked(Request{Study: first, ID: "r", Op: "heed", By: Researcher(), Locks: []Lock{Library}, Beside: []Study{second}}, func(tx *Tx) error {
		go func() { _, err := line(second, "two"); done <- err }()
		select {
		case err := <-done:
			t.Error("the other study went on", err)
		case <-time.After(300 * time.Millisecond):
		}
		v, err := tx.Beside(second)
		if err != nil {
			return err
		}
		lines, err := v.Lines("review", Sole)
		if err != nil {
			return err
		}
		_, err = tx.Append("review", Sole, func(seq int) any { return note{seq, len(lines)} })
		return err
	})
	must(t, err)
	if !t.Failed() {
		must(t, <-done)
	}
	if got := notes(t, j, first); !slices.Equal(got, []note{{1, 1}}) || len(notes(t, j, second)) != 2 {
		t.Fatal(got)
	}
}

func scan(empty bool, beside ...Study) Request {
	return Request{Study: first, ID: "r", Op: "scan", Body: "a", By: Researcher(), Locks: []Lock{Library, Papers}, Beside: beside, Empty: empty}
}

// A request that names nobody has the digest that it had before studies could be
// named, so what was sent then is still known.
func TestRequestDigestStays(t *testing.T) {
	t.Parallel()
	for _, beside := range [][]Study{nil, {}, {first}} {
		it, err := scan(true, beside...).intent()
		must(t, err)
		if it.RequestSHA256 != "d30574ee0fe7b6419b7d73705733d9ad87f45c1df67a37851d2db988b52b03a0" {
			t.Fatal(beside, it.RequestSHA256)
		}
	}
	it, err := scan(true, second).intent()
	must(t, err)
	if it.RequestSHA256 == "d30574ee0fe7b6419b7d73705733d9ad87f45c1df67a37851d2db988b52b03a0" {
		t.Fatal("the study beside is not in it")
	}
}

// The answer to a request is in one's own study. Whoever asks for it does not wait
// for the others.
func TestAnswerWaitsForNobody(t *testing.T) {
	t.Parallel()
	j := fresh(t)
	_, err := heed(j, first, second, "r")
	must(t, err)
	done := make(chan error, 1)
	must(t, j.Read(second, []Lock{Library}, func(*View) error {
		go func() {
			_, known, err := j.Answered(Request{Study: first, ID: "r", Op: "heed", By: Researcher(), Locks: []Lock{Library}, Beside: []Study{second}})
			if err == nil && !known {
				err = ErrNotFound
			}
			done <- err
		}()
		select {
		case err := <-done:
			return err
		case <-time.After(20 * time.Second):
			t.Error("the answer waited for the other study")
			return nil
		}
	}))
}
