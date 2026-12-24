package refs

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// dispatcher keeps its proposals on disk, so that they outlive the process that
// made them. It counts how often it made one.
type dispatcher struct {
	dir string
	err error
}

func (d *dispatcher) ProposeIf(input json.RawMessage, request string, cond func() error) (Receipt, error) {
	r, err := os.OpenRoot(d.dir)
	if err != nil {
		return Receipt{}, err
	}
	defer r.Close()
	l, err := fs.Lock(r, "dispatch.lock")
	if err != nil {
		return Receipt{}, err
	}
	defer l.Close()
	name := "proposal-" + request
	if b, err := r.ReadFile(name); err == nil {
		return Receipt{"p-" + request, fs.Hash(b)}, nil
	}
	if d.err != nil {
		return Receipt{}, d.err
	}
	if err := cond(); err != nil {
		return Receipt{}, err
	}
	return Receipt{"p-" + request, fs.Hash(input)}, r.WriteFile(name, input, 0600)
}

// declared stands for the archived run that a recalculation starts from.
type declared struct {
	levers, model string
	err           error
}

func (d *declared) Declarations(Ref) (string, string, error) { return d.levers, d.model, d.err }

func linked(t testing.TB, dir string) (*Journal, *dispatcher, *declared) {
	j := open(t, dir)
	d, b := &dispatcher{dir: dir}, &declared{levers: "l", model: "m"}
	j.Proposer, j.Baseline = d, b
	return j, d, b
}

// childOf is the request id that the journal gives to a proposal.
func childOf(request string, i int) string {
	id, _ := Digest([]any{study, request, i})
	return "c-" + id[:32]
}

// change writes a claim, a decision about it, a model, a review line and one
// proposal, which need both locks.
func change(j *Journal, request string) (Result, error) { return changeBy(j.Write, request) }

func changeBy(write func(Request, func(*Tx) error) (Result, error), request string) (Result, error) {
	return write(Request{Study: study, ID: request, Op: "change", By: Researcher(), Locks: []Lock{Models, Library}}, func(tx *Tx) error {
		c, err := tx.Put("claim", "c", 0, text{"主张"})
		if err != nil {
			return err
		}
		if _, err = tx.Put("model", "m", 0, c.Ref); err != nil {
			return err
		}
		if _, err = tx.Append("review", Sole, func(seq int) any { return map[string]any{"seq": seq, "target": c.Ref} }); err != nil {
			return err
		}
		if _, err = tx.Decide(Decision{Kind: "claim_adopt", Target: c.Ref, Value: json.RawMessage(`null`)}, nil); err != nil {
			return err
		}
		return tx.Propose(Proposal{Input: json.RawMessage(`{"spec":"full"}`),
			Checks: Checks{LeversSHA256: "l", ModelSHA256: "m"}, Binding: Binding{"m", json.RawMessage(`{"model":"m"}`)}})
	})
}

// seen counts the parts of the change that a caller can find.
func seen(t *testing.T, j *Journal, locks ...Lock) int {
	t.Helper()
	n := 0
	must(t, j.Read(study, locks, func(v *View) error {
		for kind, l := range map[string]Lock{"claim": Library, "model": Models} {
			if v.holds(l) {
				ids, err := v.IDs(kind)
				must(t, err)
				n += len(ids)
			}
		}
		if v.holds(Library) {
			lines, err := v.Lines("review", Sole)
			must(t, err)
			n += len(lines)
		}
		if v.holds(Library) {
			all, err := v.Decisions("claim", "c")
			must(t, err)
			n += len(all)
		}
		return nil
	}))
	return n
}

// kill runs the change in another process and ends that process at a point.
func kill(t *testing.T, dir, at string) {
	t.Helper()
	bin, err := os.Executable()
	must(t, err)
	c := exec.Command(bin, "-test.run=^TestCrash$")
	c.Env = append(os.Environ(), "REFS_DIR="+dir, "REFS_AT="+at)
	c.Stderr = os.Stderr
	in, err := c.StdinPipe()
	must(t, err)
	defer in.Close()
	out, err := c.StdoutPipe()
	must(t, err)
	must(t, c.Start())
	var got string
	if err = json.NewDecoder(out).Decode(&got); err != nil || got != at {
		c.Process.Kill()
		c.Wait()
		t.Fatal("did not reach", at, got, err)
	}
	must(t, c.Process.Signal(syscall.SIGKILL))
	if c.Wait() == nil || c.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatal("not killed")
	}
}

func TestCrash(t *testing.T) {
	if dir := os.Getenv("REFS_DIR"); dir != "" {
		j, _, _ := linked(t, dir)
		j.Fault = func(at string) {
			if at == os.Getenv("REFS_AT") {
				json.NewEncoder(os.Stdout).Encode(at)
				io.Copy(io.Discard, os.Stdin) // with the locks held, until the parent kills
				os.Exit(3)
			}
		}
		change(j, "r")
		os.Exit(4)
	}
	t.Parallel()
	for _, at := range []string{"prepared", "marked", "committed", "first-output", "outputs", "published", "answered", "bound", "marked-proposal"} {
		t.Run(at, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			kill(t, dir, at)
			undone := at == "prepared" || at == "marked"
			if at == "committed" {
				// The process can also end while it writes a file or a line.
				folder := filepath.Join(dir, "library/t01@synthetic")
				must(t, os.MkdirAll(folder+"/claims/c", 0700))
				must(t, os.WriteFile(folder+"/claims/c/.tmp-v1.json", []byte(`{"te`), 0600))
				must(t, os.WriteFile(folder+"/reviews.jsonl", []byte(`{"seq"`), 0600))
			}
			j, d, _ := linked(t, dir)
			// A reader with one lock finishes a change that needs both.
			want := map[bool][2]int{true: {0, 0}, false: {1, 4}}[undone]
			if n := seen(t, j, Models); n != want[0] {
				t.Fatalf("%d of the parts are visible with the model lock, want %d", n, want[0])
			}
			if n := seen(t, j, Library, Models); n != want[1] {
				t.Fatalf("%d parts are visible, want %d", n, want[1])
			}
			child := childOf("r", 0)
			receipt := Receipt{"p-" + child, fs.Hash([]byte(`{"spec":"full"}`))}
			state := func() string {
				var s string
				must(t, j.Read(study, []Lock{Models}, func(v *View) error {
					content, pending, err := v.Binding("m", receipt, child)
					if s = pending; err != nil && err != ErrNotFound {
						return err
					}
					if content != nil {
						s = string(content)
					}
					return nil
				}))
				return s
			}
			bound := `{"model":"m","proposal":{"id":"` + receipt.ID + `","content_sha256":"` + receipt.ContentSHA256 + `"}}`
			first := map[string]string{"prepared": "", "marked": "", "bound": bound, "marked-proposal": bound}
			wait, ok := first[at]
			if !ok {
				wait = BindingPending
			}
			if got := state(); got != wait {
				t.Fatalf("binding %q, want %q", got, wait)
			}
			if undone {
				if _, err := os.Stat(d.dir + "/proposal-" + child); err == nil {
					t.Fatal("proposal of a change that never happened")
				}
			}
			must(t, j.Recover())
			if !undone && state() != bound {
				t.Fatal("the binding was not published", state())
			}
			for range 2 {
				r, err := change(j, "r")
				must(t, err)
				if len(r.Outputs) != 3 || r.Outputs[0].Ref.Version != 1 || len(r.Proposals) != 1 {
					t.Fatalf("%+v", r)
				}
				if p := r.Proposals[0]; p.State != Proposed || *p.Proposal != receipt {
					t.Fatalf("%+v", p)
				}
			}
			if seen(t, j, Library, Models) != 4 || state() != bound {
				t.Fatal("the repeated request changed the result")
			}
			if marks, err := list(j.Root, "intents/t01@synthetic/open"); err != nil || len(marks) != 0 {
				t.Fatal("still open", marks, err)
			}
			proposals, err := filepath.Glob(dir + "/proposal-*")
			must(t, err)
			if len(proposals) != 1 {
				t.Fatal("proposals", proposals)
			}
		})
	}
	t.Run("model writer", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		kill(t, dir, "first-output")
		j := open(t, dir)
		_, err := put(j, "next", "model", "m", 1, text{"新"})
		must(t, err)
		if n := seen(t, j, Library); n != 3 {
			t.Fatal("the change of both locks was not finished first", n)
		}
	})
}

func TestProposals(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		edit   func(*declared)
		reason string
	}{
		"quarantined": {func(d *declared) { d.err = &Refusal{"base_run_quarantined"} }, "base_run_quarantined"},
		"gone":        {func(d *declared) { d.err = ErrDigest }, "base_run_changed"},
		"levers":      {func(d *declared) { d.levers = "new" }, "levers_changed"},
		"model":       {func(d *declared) { d.model = "new" }, "model_changed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			j, _, b := linked(t, t.TempDir())
			c.edit(b)
			r, err := change(j, "r")
			must(t, err)
			if p := r.Proposals[0]; p.State != Failed || p.Reason != c.reason || p.Proposal != nil {
				t.Fatalf("%+v", p)
			}
			// The model version stays, and the refusal is final.
			*b = declared{levers: "l", model: "m"}
			must(t, j.Recover())
			r, err = j.Status(study, "r")
			must(t, err)
			if seen(t, j, Models) != 1 || r.Proposals[0].State != Failed {
				t.Fatal("partial result was rolled back or retried", r.Proposals[0])
			}
		})
	}
	t.Run("later", func(t *testing.T) {
		t.Parallel()
		j, d, _ := linked(t, t.TempDir())
		d.err = io.ErrUnexpectedEOF
		r, err := change(j, "r")
		must(t, err)
		if r.Proposals[0].State != Pending {
			t.Fatal("an error that may pass", r.Proposals[0])
		}
		is(t, j.Settle(study), io.ErrUnexpectedEOF)
		d.err = nil
		must(t, j.Settle(study))
		r, err = j.Status(study, "r")
		must(t, err)
		if r.Proposals[0].State != Proposed {
			t.Fatal(r.Proposals[0])
		}
	})
	t.Run("one lock", func(t *testing.T) {
		t.Parallel()
		j := fresh(t)
		_, err := j.Write(Request{Study: study, ID: "r", By: Researcher(), Locks: []Lock{Library}}, func(tx *Tx) error {
			if _, err := tx.Put("claim", "c", 0, text{}); err != nil {
				return err
			}
			return tx.Propose(Proposal{Binding: Binding{"m", json.RawMessage(`{}`)}})
		})
		is(t, err, ErrInvalid)
	})
}

// A half line without an intent is damage, not something to complete.
func TestDamage(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	kill(t, dir, "committed")
	names, err := filepath.Glob(dir + "/intents/t01@synthetic/i-*.json")
	must(t, err)
	b, err := os.ReadFile(names[0])
	must(t, err)
	must(t, os.WriteFile(names[0], []byte(strings.Replace(string(b), "主张", "改动", 1)), 0600))
	is(t, open(t, dir).Read(study, []Lock{Library}, func(*View) error { return nil }), ErrDamaged)
}

// The third lock guards kinds of its own. What a crash cut short under it is
// finished by the next start, and by whoever takes one of its locks.
func TestProtocolsLock(t *testing.T) {
	t.Parallel()
	write := func(j *Journal, request string, locks ...Lock) error {
		_, err := j.Write(Request{Study: study, ID: request, Op: "plan", By: Researcher(), Locks: locks}, func(tx *Tx) error {
			o, err := tx.Put("launch", "l", 0, text{"清单"})
			if err != nil {
				return err
			}
			_, err = tx.Decide(Decision{Kind: "recruit", Target: o.Ref, Value: json.RawMessage(`{}`)}, nil)
			return err
		})
		return err
	}
	for name, finish := range map[string]func(*Journal) error{
		"start": (*Journal).Recover,
		"writer": func(j *Journal) error {
			_, err := put(j, "next", "idea", "i", 0, text{"想法"})
			return err
		},
	} {
		dir := t.TempDir()
		func() {
			defer func() { recover() }()
			j := open(t, dir)
			j.Fault = func(at string) {
				if at == "committed" {
					panic(at)
				}
			}
			write(j, "r", Protocols, Library)
			t.Error(name, "was not cut short")
		}()
		j := open(t, dir)
		must(t, finish(j))
		for _, file := range []string{"launch/t01@synthetic/l/v1.json", "protocols/t01@synthetic/.lock"} {
			if _, err := j.Root.Stat(file); err != nil {
				t.Error(name, err)
			}
		}
		must(t, j.Read(study, []Lock{Protocols}, func(v *View) error {
			o, err := v.Latest("launch", "l")
			must(t, err)
			d, err := v.Standing("recruit", o.Ref, nil)
			must(t, err)
			if d == nil {
				t.Error(name, "decision lost")
			}
			if d, err = v.Standing("pay", o.Ref, nil); d != nil || err != nil {
				t.Error("one decision brought the other", d, err)
			}
			return nil
		}))
	}
	if write(fresh(t), "r", Library, Models) == nil {
		t.Fatal("written without its lock")
	}
	for _, list := range [][]Lock{{Protocols, Models, Library}, {Library, Protocols, Models}} {
		if got, ok := ordered(list); !ok || !slices.Equal(got, []Lock{Library, Models, Protocols}) {
			t.Fatal("order", got)
		}
	}
}
