package refs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// interrupted runs fn until it reaches a point, and leaves what a process
// leaves that ends there. The locks are released, as the system would do.
func interrupted(t *testing.T, j *Journal, at string, fn func() error) {
	t.Helper()
	defer func() {
		if x := recover(); x != at {
			t.Fatal("did not reach", at, x)
		}
		j.Fault = nil
	}()
	j.Fault = func(now string) {
		if now == at {
			panic(at)
		}
	}
	t.Error("went past", at, fn())
}

func proposal(child string) Proposal {
	return Proposal{ChildRequestID: child, Input: json.RawMessage(`{"spec":"` + child + `"}`),
		Checks: Checks{LeversSHA256: "l", ModelSHA256: "m"}, Binding: Binding{"m", json.RawMessage(`{"model":"m"}`)}}
}

// Both writers look the request up before either of them stores it. Only the
// first may have it, whichever lock it holds.
func TestOneOwner(t *testing.T) {
	t.Parallel()
	for _, first := range []Lock{Models, Library} {
		t.Run(string(first), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			both, done := make(chan bool), make(chan bool)
			write := func(l Lock, wait func()) (Result, error) {
				j, d, _ := linked(t, dir)
				d.err = io.ErrUnexpectedEOF
				return j.Write(Request{Study: study, ID: "same", Op: "op", Body: "body", By: Researcher(), Locks: []Lock{l}}, func(tx *Tx) error {
					wait()
					if l == Library {
						_, err := tx.Put("claim", "c", 0, text{"主张"})
						return err
					}
					if _, err := tx.Put("model", "m", 0, text{"模型"}); err != nil {
						return err
					}
					return tx.Propose(proposal("c-1"))
				})
			}
			second := map[Lock]Lock{Models: Library, Library: Models}[first]
			late := make(chan error)
			go func() {
				_, err := write(second, func() { both <- true; <-done })
				late <- err
			}()
			won, err := write(first, func() { <-both })
			must(t, err)
			close(done)
			is(t, <-late, ErrConflict)

			j, _, _ := linked(t, dir)
			must(t, j.Recover())
			got, err := j.Status(study, "same")
			must(t, err)
			if !reflect.DeepEqual(got.Outputs, won.Outputs) {
				t.Fatal("the request changed its owner", got.Outputs)
			}
			if first == Models && (len(got.Proposals) != 1 || got.Proposals[0].State != Proposed) {
				t.Fatal("the proposal of the first writer was lost", got.Proposals)
			}
			stored := 0
			must(t, j.Read(study, []Lock{Library, Models}, func(v *View) error {
				for _, kind := range []string{"claim", "model"} {
					ids, err := v.IDs(kind)
					must(t, err)
					stored += len(ids)
				}
				return nil
			}))
			if stored != 1 {
				t.Fatal("one request wrote twice", stored)
			}
			again, err := write(first, func() { t.Error("ran twice") })
			must(t, err)
			if !reflect.DeepEqual(again.Outputs, won.Outputs) {
				t.Fatal("a repeated request must return its first result", again)
			}
			_, err = write(second, func() { t.Error("ran") })
			is(t, err, ErrConflict)
		})
	}
}

// A decision is guarded by the lock of its target. Whoever does not hold that
// lock could meet the first of two decisions while the second is still due.
func TestDecisionLocks(t *testing.T) {
	t.Parallel()
	for kind, l := range map[string]Lock{"claim": Library, "model": Models} {
		t.Run(string(l), func(t *testing.T) {
			t.Parallel()
			j := fresh(t)
			target, err := put(j, "o", kind, "o", 0, text{"对象"})
			must(t, err)
			other := map[Lock]Lock{Library: Models, Models: Library}[l]
			count := func(kind, id string, locks ...Lock) (int, error) {
				n := 0
				err := j.Read(study, locks, func(v *View) error {
					all, err := v.Decisions(kind, id)
					n = len(all)
					return err
				})
				return n, err
			}
			interrupted(t, j, "first-output", func() error {
				_, err := j.Write(Request{Study: study, ID: "two", By: Researcher(), Locks: []Lock{l}}, func(tx *Tx) error {
					for _, matter := range []string{"focal", "sample_n"} {
						if _, err := tx.Decide(Decision{Kind: matter, Target: target.Ref, Value: json.RawMessage(`1`)}, nil); err != nil {
							return err
						}
					}
					return nil
				})
				return err
			})
			// Nobody finishes the change for a reader that holds the other lock.
			for _, of := range [][2]string{{"", ""}, {kind, "o"}} {
				if n, err := count(of[0], of[1], other); !errors.Is(err, errUnlocked) {
					t.Error("read", n, "decisions of the other lock", err)
				}
			}
			names, err := list(j.Root, "research-decisions/t01@synthetic")
			must(t, err)
			if len(names) != 1 {
				t.Fatal("the change is not half done", names)
			}
			id := names[0][:len(names[0])-len(".json")]
			must(t, j.Read(study, []Lock{other}, func(v *View) error {
				_, err := v.Version(decisionKind, id, 0)
				is(t, err, errUnlocked)
				_, err = v.IDs(decisionKind)
				is(t, err, errUnlocked)
				return nil
			}))
			if _, err = count("", "", l); !errors.Is(err, errUnlocked) {
				t.Error("one lock cannot list all decisions", err)
			}
			for _, locks := range [][]Lock{{l}, {Library, Models}} {
				if n, err := count(kind, "o", locks...); err != nil || n != 2 {
					t.Error(locks, n, err)
				}
			}
			if n, err := count("", "", Library, Models); err != nil || n != 2 {
				t.Error("all", n, err)
			}
			// A decision of the other lock does not stand in the way.
			away := map[string]string{"claim": "model", "model": "claim"}[kind]
			_, err = put(j, "away", away, "away", 0, text{"别的"})
			must(t, err)
			if n, err := count(away, "away", other); err != nil || n != 0 {
				t.Error("other", n, err)
			}
		})
	}
}

// Every write gives the proposals that wait another chance, also the write that
// brings none itself.
func TestSettling(t *testing.T) {
	t.Parallel()
	t.Run("a later write", func(t *testing.T) {
		t.Parallel()
		j, d, _ := linked(t, t.TempDir())
		d.err = io.ErrUnexpectedEOF
		r, err := change(j, "r")
		must(t, err)
		if r.Proposals[0].State != Pending {
			t.Fatal(r.Proposals[0])
		}
		d.err = nil
		_, err = put(j, "next", "model", "other", 0, text{"新"})
		must(t, err)
		if r, err = j.Status(study, "r"); err != nil || r.Proposals[0].State != Proposed {
			t.Fatal("still waiting", r.Proposals, err)
		}
	})
	t.Run("one of two", func(t *testing.T) {
		t.Parallel()
		j, _, _ := linked(t, t.TempDir())
		j.Proposer = picky{j.Proposer}
		r, err := j.Write(Request{Study: study, ID: "r", By: Researcher(), Locks: []Lock{Models}}, func(tx *Tx) error {
			if _, err := tx.Put("model", "m", 0, text{"模型"}); err != nil {
				return err
			}
			return errors.Join(tx.Propose(proposal("good")), tx.Propose(proposal("busy")))
		})
		must(t, err)
		now, err := j.Status(study, "r")
		must(t, err)
		if !reflect.DeepEqual(r, now) || r.Proposals[0].State != Proposed || r.Proposals[1].State != Pending {
			t.Fatalf("the answer %+v differs from the state %+v", r.Proposals, now.Proposals)
		}
	})
}

// picky fails for a while on one of the requests.
type picky struct{ Proposer }

func (p picky) ProposeIf(input json.RawMessage, request string, cond func() error) (Receipt, error) {
	if request == "busy" {
		return Receipt{}, io.ErrUnexpectedEOF
	}
	return p.Proposer.ProposeIf(input, request, cond)
}

// A power cut in the middle of a line can leave any part of it. The write is
// decided, so whoever comes next finishes it. Another line in its place is not
// a part of it.
func TestInterruptedLine(t *testing.T) {
	t.Parallel()
	first, second := `{"seq":1}`+"\n", `{"seq":2}`+"\n"
	type state struct {
		left, then string
		want       error
	}
	try := func(c state, before bool) {
		dir := t.TempDir()
		j := open(t, dir)
		add := func(id string) error {
			_, err := j.Write(Request{Study: study, ID: id, Op: "log", By: Researcher(), Locks: []Lock{Library}}, func(tx *Tx) error {
				_, err := tx.Append("coding_log", "d", func(seq int) any { return map[string]any{"seq": seq} })
				return err
			})
			return err
		}
		if before {
			must(t, add("one"))
		}
		interrupted(t, j, "committed", func() error { return add("two") })
		file := dir + "/coding/t01@synthetic/datasets/d/events.jsonl"
		must(t, os.MkdirAll(filepath.Dir(file), 0700))
		must(t, os.WriteFile(file, []byte(c.left), 0600))
		is(t, open(t, dir).Read(study, []Lock{Library}, func(*View) error { return nil }), c.want)
		b, err := os.ReadFile(file)
		must(t, err)
		if c.want != nil {
			c.then = c.left
		}
		if string(b) != c.then {
			t.Errorf("of %q the log is %q", c.left, b)
		}
	}
	for _, c := range []state{
		{first, first + second, nil}, {first + second, first + second, nil}, {first + `{"se`, first + second, nil}, {first + `"seq":2}` + "\n", first + second, nil},
		{first + strings.Repeat("\x00", 99), first + second, nil}, {first + strings.Repeat("\x00", 99) + "\n", first + second, nil},
		{first + `{"seq":3}` + "\n", "", ErrDamaged}, {first + "{\n{\n", "", ErrDamaged},
		{first + "{\n{", "", ErrDamaged}, {first + "{\n" + `{"seq":3}`, "", ErrDamaged}, {first + "{\n" + `{"seq":3}` + "\n", "", ErrDamaged},
		{"{\n{\n", "", ErrDamaged}, {`{"seq":1` + "\n" + `"seq":2}` + "\n", "", ErrDamaged}, {"{\n", "", ErrDamaged}, {"{\n" + `{"se`, "", ErrDamaged},
		{first + second + second, first + second + second, nil}, {first + second + "{\n", first + second + "{\n", nil}, // for the reader of the log to find
	} {
		try(c, true)
	}
	for _, c := range []state{ // with nothing before it
		{"", first, nil}, {"{", first, nil}, {`"seq":1}` + "\n", first, nil},
		{"{\n{", "", ErrDamaged}, {"{\n" + `{"seq":3}`, "", ErrDamaged}, {`{"seq":3}` + "\n", "", ErrDamaged},
	} {
		try(c, false)
	}
}

// Whatever a write reports can be looked up again, a line of a log as well.
func TestLines(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	j := open(t, dir)
	_, err := put(j, "m", "model", "m", 0, text{"模型"})
	must(t, err)
	both := []Lock{Library, Models}
	r, err := j.Write(Request{Study: study, ID: "r", By: Researcher(), Locks: both}, func(tx *Tx) error {
		if _, err := tx.Put("claim", "c", 0, text{"主张"}); err != nil {
			return err
		}
		for _, x := range [][2]string{{"review", Sole}, {"review", Sole}, {"status", "s"}, {"status", "s"}, {"link", "m"}} {
			if _, err := tx.Append(x[0], x[1], func(seq int) any { return map[string]any{"seq": seq, "of": x[0]} }); err != nil {
				return err
			}
		}
		o, err := tx.Version("review", "2", 0)
		if string(o.Content) != `{"of":"review","seq":2}` {
			t.Error("planned line", string(o.Content))
		}
		return err
	})
	must(t, err)
	want := []string{}
	for _, o := range r.Outputs {
		want = append(want, fmt.Sprint(o.Ref.Kind, " ", o.Ref.ID, " ", o.Ref.Version))
	}
	if !slices.Equal(want, []string{"claim c 1", "review 1 0", "review 2 0", "status s 1", "status s 2", "link m 1"}) {
		t.Error(want)
	}
	j = open(t, dir)
	later, err := j.Status(study, "r")
	must(t, err)
	if !reflect.DeepEqual(r, later) {
		t.Error("the state differs from the answer", later)
	}
	for _, o := range slices.Concat(r.Outputs, later.Outputs) {
		if got, err := j.Resolve(o.Ref); err != nil || !reflect.DeepEqual(got, o) {
			t.Error(o.Ref, got, err)
		}
	}
	must(t, j.Read(study, both, func(v *View) error {
		for _, x := range []Ref{{Kind: "review", ID: Sole, Version: 1}, {Kind: "review", ID: "3"}, {Kind: "review", ID: "1", Version: 1},
			{Kind: "status", ID: "s"}, {Kind: "status", ID: "s", Version: 3}, {Kind: "status", ID: "none", Version: 1}} {
			_, err := v.Version(x.Kind, x.ID, x.Version)
			is(t, err, ErrNotFound)
		}
		return nil
	}))
}
