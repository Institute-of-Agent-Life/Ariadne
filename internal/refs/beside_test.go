package refs

import (
	"bufio"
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
// by the name of the study, with one's own study among them.
func TestBesideOrder(t *testing.T) {
	t.Parallel()
	third := Study{ID: "c", Synthetic: true}
	beside, err := besides(second, []Study{third, second, first, third})
	must(t, err)
	got, want := guards(second, []Lock{Library, Models}, beside), []guard{{first, Library}, {second, Library}, {third, Library}, {second, Models}}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

// What another study has not finished is finished before anybody reads it from
// here, also when that takes more of its locks.
func TestBesideUnfinished(t *testing.T) {
	t.Parallel()
	for _, locks := range [][]Lock{{Library}, {Library, Models}} {
		j := fresh(t)
		interrupted(t, j, committed, func() error {
			_, err := j.Write(Request{Study: second, ID: "r", Op: "op", By: Researcher(), Locks: locks}, func(tx *Tx) error {
				if len(locks) > 1 {
					if _, err := tx.Put("model", "m", 0, text{"模型"}); err != nil {
						return err
					}
				}
				_, err := tx.Append("review", Sole, func(seq int) any { return note{Seq: seq} })
				return err
			})
			return err
		})
		_, err := heed(j, first, second, "r")
		must(t, err)
		if got := notes(t, j, first); len(got) != 1 || got[0].Other != 1 {
			t.Fatalf("%v: %+v", locks, got)
		}
	}
}

// An operation sees the library of the studies that it named, and nothing else.
func TestBesideNamed(t *testing.T) {
	t.Parallel()
	j := fresh(t)
	_, err := put2(j, second, "r")
	must(t, err)
	third := Study{ID: "c", Synthetic: true}
	must(t, j.ReadBeside(first, []Lock{Library, Models}, []Study{second, first, second}, func(v *View) error {
		own, err := v.Beside(first)
		must(t, err)
		_, err = own.IDs("model")
		must(t, err)
		other, err := v.Beside(second)
		must(t, err)
		if lines, err := other.Lines("review", Sole); err != nil || len(lines) != 1 {
			t.Fatal(lines, err)
		}
		_, err = other.IDs("model")
		is(t, err, errUnlocked)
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
