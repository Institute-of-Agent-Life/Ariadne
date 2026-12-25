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
	"syscall"
	"testing"
	"time"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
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

func proposal(spec string) Proposal {
	return Proposal{Input: json.RawMessage(`{"spec":"` + spec + `"}`),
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
					return tx.Propose(proposal("full"))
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
			for _, locks := range [][]Lock{{l}, {Library, Models}, {l, Protocols}} {
				if _, err = count("", "", locks...); !errors.Is(err, errUnlocked) {
					t.Error("all decisions without every lock", locks, err)
				}
			}
			for _, locks := range [][]Lock{{l}, {Library, Models}} {
				if n, err := count(kind, "o", locks...); err != nil || n != 2 {
					t.Error(locks, n, err)
				}
			}
			if n, err := count("", "", levels...); err != nil || n != 2 {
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
		must(t, j.Read(study, []Lock{Models}, func(v *View) error {
			for model, want := range map[string]string{"m": BindingPending, "other": ""} {
				if _, state, err := v.Binding(model, Receipt{ID: "p"}, childOf("r", 0)); state != want || errors.Is(err, ErrNotFound) != (want == "") {
					t.Error(model, state, err)
				}
			}
			return nil
		}))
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
	if string(input) == `{"spec":"busy"}` {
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

// Somebody who decides about a change can look at what there was before it.
func TestPublished(t *testing.T) {
	t.Parallel()
	j := open(t, t.TempDir())
	_, err := put(j, "a", "claim", "c", 0, text{"旧"})
	must(t, err)
	_, err = j.Write(Request{Study: study, ID: "b", By: Researcher(), Locks: []Lock{Library}}, func(tx *Tx) error {
		if _, err := tx.Put("claim", "c", 1, text{"新"}); err != nil {
			return err
		}
		if _, err := tx.Put("claim", "d", 0, text{"新"}); err != nil {
			return err
		}
		now, err := tx.Latest("claim", "c")
		must(t, err)
		was, err := tx.Published().Latest("claim", "c")
		must(t, err)
		if _, err = tx.Published().Latest("claim", "d"); !errors.Is(err, ErrNotFound) || now.Ref.Version != 2 || was.Ref.Version != 1 {
			t.Error(now.Ref, was.Ref, err)
		}
		_, err = tx.Latest("claim", "d") // and the change still knows its own
		return err
	})
	must(t, err)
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
		for _, kind := range []string{"review", "status"} {
			_, err := v.IDs(kind)
			is(t, err, ErrKind)
		}
		return nil
	}))
}

// All ids of the only log of a kind would name the same file.
func TestSharedLog(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	line := func(seq int) any { return map[string]any{"seq": seq} }
	write := func(j *Journal, id string, plan func(*Tx) error) error {
		_, err := j.Write(Request{Study: study, ID: id, By: Researcher(), Locks: []Lock{Library}}, plan)
		return err
	}
	j := open(t, dir)
	for _, order := range [][]string{{Sole, "other"}, {"other", Sole}, {"other"}} {
		is(t, write(j, "names", func(tx *Tx) error {
			for _, id := range order {
				if _, err := tx.Append("review", id, line); err != nil {
					return err
				}
			}
			return nil
		}), ErrNotFound)
	}
	// Whatever put them there, lines without their own number are never committed.
	for _, numbers := range [][]int{{1, 1}, {2}, {1, 3}, {0}} {
		is(t, write(j, "numbers", func(tx *Tx) error {
			for _, n := range numbers {
				tx.add(&tx.it.Outputs, kinds["review"], "review", Sole, n, []byte(fmt.Sprintf(`{"seq":%d}`, n)))
			}
			return nil
		}), ErrDamaged)
	}
	is(t, write(j, "twice", func(tx *Tx) error {
		for range 2 {
			tx.add(&tx.it.Outputs, kinds["claim"], "claim", "c", 1, []byte(`{}`))
		}
		return nil
	}), ErrDamaged)
	interrupted(t, j, committed, func() error {
		return write(j, "good", func(tx *Tx) error {
			for range 2 {
				if _, err := tx.Append("review", Sole, line); err != nil {
					return err
				}
			}
			return nil
		})
	})
	j = open(t, dir)
	must(t, j.Recover())
	must(t, write(j, "next", func(tx *Tx) error { _, err := tx.Append("review", Sole, line); return err }))
	must(t, j.Read(study, []Lock{Library}, func(v *View) error {
		all, err := v.Lines("review", Sole)
		if len(all) != 3 || string(all[2]) != `{"seq":3}` {
			t.Errorf("%s", all)
		}
		_, other := v.Lines("review", "other")
		is(t, other, ErrNotFound)
		return err
	}))
}

// A line that carries a number carries its own. The logs that others refer to by
// that number have to carry it.
func TestNumbers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	j := open(t, dir)
	both := []Lock{Library, Models}
	writes := 0
	write := func(kind, object string, contents ...string) error {
		writes++
		_, err := j.Write(Request{Study: study, ID: fmt.Sprint("w", writes), By: Researcher(), Locks: both}, func(tx *Tx) error {
			for _, c := range contents {
				if _, err := tx.Append(kind, object, func(int) any { return json.RawMessage(c) }); err != nil {
					return err
				}
			}
			return nil
		})
		return err
	}
	lines := func(j *Journal, kind, object string) (n int, err error) {
		err = j.Read(study, both, func(v *View) error {
			all, err := v.Lines(kind, object)
			n = len(all)
			return err
		})
		return n, err
	}
	for _, c := range []struct {
		name     string
		contents []string
		logs     []string // the kinds that refuse it
	}{
		{"repeated", []string{`{"seq":1}`, `{"seq":1}`}, []string{"review", "status", "link"}},
		{"moved", []string{`{"seq":2}`}, []string{"review", "status", "link"}},
		{"swapped", []string{`{"seq":2}`, `{"seq":1}`}, []string{"review", "status", "link"}},
		{"text", []string{`{"seq":"1"}`}, []string{"review", "status", "link"}},
		{"missing", []string{`{"seq":1}`, `{"kind":"opened"}`}, []string{"review", "status"}},
		{"other case", []string{`{"Seq":1}`}, []string{"review", "status"}},
		{"inside", []string{`{"of":{"seq":1}}`}, []string{"review", "status"}},
	} {
		for _, kind := range []string{"review", "status", "link"} {
			object := map[string]string{"review": Sole}[kind]
			if object == "" {
				object = "x"
			}
			err := write(kind, object, c.contents...)
			if !slices.Contains(c.logs, kind) {
				must(t, err)
				continue
			}
			is(t, err, ErrDamaged)
			if n, err := lines(j, kind, object); err != nil || kind != "link" && n != 0 {
				t.Errorf("%s: %d lines of %s, %v", c.name, n, kind, err)
			}
		}
	}
	must(t, write("review", Sole, `{"seq":1}`, `{"seq":2}`))
	must(t, write("review", Sole, `{"seq":3}`))
	if n, err := lines(j, "review", Sole); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	// What another program wrote is not read with wrong numbers either.
	file := dir + "/library/" + study.Dir() + "/reviews.jsonl"
	for second, want := range map[string]error{`{"seq":1}`: ErrDamaged, `{}`: ErrDamaged, `{"seq":2}`: nil} {
		must(t, os.WriteFile(file, []byte(`{"seq":1}`+"\n"+second+"\n"), 0600))
		_, err := lines(open(t, dir), "review", Sole)
		is(t, err, want)
		is(t, write("review", Sole, `{"seq":3}`), want)
	}
}

// What a change that was cut short left behind is finished before anybody reads. So
// half a line that is still there is damage: it may have been the last correction.
func TestHalfALine(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	add := func(j *Journal, id, kind, object string) error {
		_, err := j.Write(Request{Study: study, ID: id, Op: "log", By: Researcher(), Locks: levels}, func(tx *Tx) error {
			_, err := tx.Append(kind, object, func(seq int) any { return map[string]any{"seq": seq} })
			return err
		})
		return err
	}
	for i, c := range []struct{ kind, object string }{{"review", Sole}, {"status", "s"}, {"link", "m"}, {"coding_log", "d"}} {
		must(t, add(open(t, dir), fmt.Sprint("first", i), c.kind, c.object))
		file := dir + "/" + kinds[c.kind].file(study, c.object, 0)
		first, err := os.ReadFile(file)
		must(t, err)
		for _, tail := range []string{`{"seq":2,"st`, `{"seq":2}`, "\x00\x00"} {
			must(t, os.WriteFile(file, append(slices.Clone(first), tail...), 0600))
			j := open(t, dir)
			must(t, j.Read(study, levels, func(v *View) error {
				_, err := v.Lines(c.kind, c.object)
				is(t, err, ErrDamaged)
				all, err := v.Legible(c.kind, c.object)
				if err != nil || len(all) != 2 || string(all[0])+"\n" != string(first) || all[1] != nil {
					t.Errorf("%s with %q: %q %v", c.kind, tail, all, err)
				}
				return nil
			}))
			// Nothing is written over it either.
			is(t, add(j, "second"+c.kind, c.kind, c.object), ErrDamaged)
			if b, err := os.ReadFile(file); err != nil || string(b) != string(first)+tail {
				t.Errorf("%s is now %q, %v", c.kind, b, err)
			}
		}
	}
}

// Two changes never share a proposal, whatever their requests have in common.
func TestChildren(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	j, _, _ := linked(t, dir)
	receipts := map[Receipt]string{}
	add := func(j *Journal, s Study, request, model string) Proposal {
		r, err := j.Write(Request{Study: s, ID: request, By: Researcher(), Locks: []Lock{Models}}, func(tx *Tx) error {
			if _, err := tx.Put("model", model, 0, text{model}); err != nil {
				return err
			}
			p := proposal(model)
			p.Binding = Binding{model, json.RawMessage(`{"model":"` + model + `"}`)}
			p.ChildRequestID = "mine"
			is(t, tx.Propose(p), ErrInvalid)
			p.ChildRequestID = ""
			return errors.Join(tx.Propose(p), tx.Propose(p))
		})
		must(t, err)
		for i, p := range r.Proposals {
			at := fmt.Sprint(s, request, i)
			if p.State != Proposed || receipts[*p.Proposal] != "" {
				t.Fatalf("%s has the proposal of %s: %+v", at, receipts[*p.Proposal], p)
			}
			receipts[*p.Proposal] = at
			must(t, j.Read(s, []Lock{Models}, func(v *View) error {
				b, _, err := v.Binding(model, *p.Proposal, p.ChildRequestID)
				if !strings.Contains(string(b), `"model":"`+model+`"`) {
					t.Errorf("%s is bound to %s", at, b)
				}
				return err
			}))
		}
		return r.Proposals[0]
	}
	first := add(j, study, "one", "m1")
	add(j, study, "two", "m2")
	add(j, Study{ID: "t02", Synthetic: true}, "one", "m1") // another study may use the same ids
	add(j, Study{ID: study.ID}, "one", "m1")
	r, err := open(t, dir).Write(Request{Study: study, ID: "one", By: Researcher(), Locks: []Lock{Models}}, nil)
	must(t, err)
	if !reflect.DeepEqual(r.Proposals[0], first) {
		t.Fatal("a repeated request asks for another proposal", r.Proposals[0])
	}
}

// Several processes may settle at once. A proposal that one of them was refused
// is not made by another one, and one that exists is never given up.
func TestSettlers(t *testing.T) {
	t.Parallel()
	waiting := func(t *testing.T) (dir string, count func() int) {
		dir = t.TempDir()
		j, d, _ := linked(t, dir)
		d.err = io.ErrUnexpectedEOF
		r, err := change(j, "r")
		must(t, err)
		if r.Proposals[0].State != Pending {
			t.Fatal(r.Proposals[0])
		}
		return dir, func() int {
			names, err := filepath.Glob(dir + "/proposal-*")
			must(t, err)
			return len(names)
		}
	}
	state := func(t *testing.T, dir string) Proposal {
		r, err := open(t, dir).Status(study, "r")
		must(t, err)
		return r.Proposals[0]
	}
	t.Run("refused before", func(t *testing.T) {
		t.Parallel()
		dir, count := waiting(t)
		one, _, base := linked(t, dir)
		base.levers = "new"
		two, _, _ := linked(t, dir)
		// The second process looked while the proposal was still pending.
		two.Proposer = hooked{two.Proposer, func() { must(t, one.Settle(study)) }, nil}
		must(t, two.Settle(study))
		if p := state(t, dir); p.State != Failed || p.Reason != "levers_changed" || count() != 0 {
			t.Fatalf("%d proposals, and the change says %+v", count(), p)
		}
	})
	t.Run("refused meanwhile", func(t *testing.T) {
		t.Parallel()
		dir, count := waiting(t)
		one, _, base := linked(t, dir)
		base.levers = "new"
		two, _, _ := linked(t, dir)
		// The first process has its refusal, and has done nothing with it yet. It
		// was the first to ask, so nobody may ask with more success now.
		one.Proposer = hooked{one.Proposer, nil, func() { two.Fault = fault("answered"); try(func() { two.Settle(study) }) }}
		must(t, one.Settle(study))
		if p := state(t, dir); p.State != Failed || count() != 0 {
			t.Fatalf("%d proposals, and the change says %+v", count(), p)
		}
	})
	// The dispatcher says so itself, without the condition. By the time that it is
	// heard, another process may have got the proposal and ended before the binding.
	t.Run("closed meanwhile", func(t *testing.T) {
		t.Parallel()
		dir, count := waiting(t)
		one, d, _ := linked(t, dir)
		d.err = &Refusal{"closed"}
		two, _, _ := linked(t, dir)
		one.Proposer = hooked{one.Proposer, nil, func() { two.Fault = fault("answered"); try(func() { two.Settle(study) }) }}
		if err := one.Settle(study); !errors.Is(err, d.err) || state(t, dir).State != Pending {
			t.Error("a refusal that nobody could write down:", err, state(t, dir))
		}
		j, _, _ := linked(t, dir)
		must(t, j.Recover())
		p := state(t, dir)
		if p.State != Proposed || p.Proposal == nil || p.Reason != "" || count() != 1 {
			t.Fatalf("%d proposals, and the change says %+v", count(), p)
		}
		must(t, j.Read(study, []Lock{Models}, func(v *View) error {
			b, wait, err := v.Binding("m", *p.Proposal, p.ChildRequestID)
			if wait != "" || !strings.Contains(string(b), p.Proposal.ID) {
				t.Errorf("bound to %s %s", b, wait)
			}
			return err
		}))
	})
	t.Run("made meanwhile", func(t *testing.T) {
		t.Parallel()
		dir, count := waiting(t)
		one, _, base := linked(t, dir)
		base.levers = "new"
		two, _, _ := linked(t, dir)
		two.Proposer = hooked{two.Proposer, nil, func() {
			must(t, os.Remove(dir+"/proposal-"+childOf("r", 0)))
			must(t, one.Settle(study))
			if p := state(t, dir); p.State != Failed || p.Reason != "levers_changed" {
				t.Errorf("%+v", p)
			}
			must(t, os.WriteFile(dir+"/proposal-"+childOf("r", 0), []byte(`{"spec":"full"}`), 0600))
		}}
		must(t, two.Settle(study))
		if p := state(t, dir); p.State != Proposed || p.Proposal == nil || p.Reason != "" || count() != 1 {
			t.Fatalf("%d proposals, and the change says %+v", count(), p)
		}
	})
}

// asked counts how often the dispatcher is asked for a proposal.
func asked(j *Journal) *int {
	n := 0
	j.Proposer = hooked{j.Proposer, func() { n++ }, nil}
	return &n
}

// Whoever holds dispatch.lock can write. The proposals wait until the lock is
// free, for the next write or for Settle, and are made once.
func TestWriteLocked(t *testing.T) {
	t.Parallel()
	for name, next := range map[string]func(*Journal) error{
		"settle": func(j *Journal) error { return j.Settle(study) },
		"write":  func(j *Journal) error { _, err := put(j, "next", "idea", "i", 0, text{"想法"}); return err },
	} {
		j, _, _ := linked(t, t.TempDir())
		n := asked(j)
		held, err := fs.Lock(j.Root, "dispatch.lock")
		must(t, err)
		done := make(chan Result, 1)
		go func() {
			r, err := changeBy(j.WriteLocked, "r")
			if err != nil {
				t.Error(err)
			}
			done <- r
		}()
		select {
		case r := <-done:
			if r.Proposals[0].State != Pending || *n != 0 || seen(t, j, Library, Models) != 4 {
				t.Fatal(name, *n, r.Proposals[0])
			}
		case <-time.After(20 * time.Second):
			t.Fatal("waits for the lock of its caller")
		}
		must(t, errors.Join(syscall.Flock(int(held.Fd()), syscall.LOCK_UN), held.Close()))
		must(t, next(j))
		r, err := j.Status(study, "r")
		must(t, err)
		if r.Proposals[0].State != Proposed || *n != 1 {
			t.Fatal(name, *n, r.Proposals[0])
		}
		must(t, j.Settle(study))
		must(t, next(j))
		if *n != 1 {
			t.Fatal(name, "asked", *n, "times")
		}
	}
}

// Both ways to write are one request.
func TestWrittenEitherWay(t *testing.T) {
	t.Parallel()
	for _, first := range []bool{true, false} {
		j, _, _ := linked(t, t.TempDir())
		n := asked(j)
		ways := []func(Request, func(*Tx) error) (Result, error){j.Write, j.WriteLocked}
		if !first {
			slices.Reverse(ways)
		}
		var got []Result
		for _, write := range append(ways, ways...) {
			r, err := changeBy(write, "r")
			must(t, err)
			got = append(got, r)
		}
		for _, r := range got {
			if !reflect.DeepEqual(r.Outputs, got[0].Outputs) || !reflect.DeepEqual(r.Decisions, got[0].Decisions) {
				t.Fatalf("%+v, first %+v", r, got[0])
			}
		}
		if !reflect.DeepEqual(got[2], got[1]) && !first || !reflect.DeepEqual(got[3], got[1]) || *n != 1 || seen(t, j, Library, Models) != 4 {
			t.Fatal(first, *n, got)
		}
	}
}

// What a crash cuts short comes to the same end, whichever way it was written.
func TestWriteLockedCutShort(t *testing.T) {
	t.Parallel()
	for _, at := range []string{"prepared", "marked", "committed", "first-output", "outputs", "published"} {
		end := func(way func(*Journal) func(Request, func(*Tx) error) (Result, error)) (names []string, r Result) {
			dir := t.TempDir()
			j, _, _ := linked(t, dir)
			interrupted(t, j, at, func() error { _, err := changeBy(way(j), "r"); return err })
			j, _, _ = linked(t, dir)
			n := asked(j)
			must(t, j.Recover())
			r, err := j.Status(study, "r")
			if undone := at == "prepared" || at == "marked"; err != nil && !undone || len(r.Proposals) != *n {
				t.Fatal(at, err, *n)
			}
			must(t, filepath.WalkDir(dir, func(name string, d os.DirEntry, err error) error {
				// A decision has a name of its own each time.
				if !strings.Contains(name, "/decisions/") {
					names = append(names, strings.TrimPrefix(name, dir))
				}
				return err
			}))
			return names, r
		}
		names, r := end(func(j *Journal) func(Request, func(*Tx) error) (Result, error) { return j.Write })
		others, s := end(func(j *Journal) func(Request, func(*Tx) error) (Result, error) { return j.WriteLocked })
		if !slices.Equal(names, others) || !reflect.DeepEqual(r.Proposals, s.Proposals) || len(r.Outputs) != len(s.Outputs) {
			t.Fatal(at, names, others, r, s)
		}
		for i := range r.Outputs {
			if r.Outputs[i].Ref.ID != s.Outputs[i].Ref.ID || r.Outputs[i].Ref.Version != s.Outputs[i].Ref.Version {
				t.Fatal(at, r.Outputs[i], s.Outputs[i])
			}
		}
	}
}

// hooked runs something right before or after the dispatcher answers.
type hooked struct {
	Proposer
	before, after func()
}

func (h hooked) ProposeIf(input json.RawMessage, request string, cond func() error) (Receipt, error) {
	if h.before != nil {
		h.before()
	}
	r, err := h.Proposer.ProposeIf(input, request, cond)
	if h.after != nil {
		h.after()
	}
	return r, err
}

// fault ends a process at a point, and try goes on after its end.
func fault(point string) func(string) {
	return func(at string) {
		if at == point {
			panic(point)
		}
	}
}
func try(fn func()) {
	defer func() { recover() }()
	fn()
}
