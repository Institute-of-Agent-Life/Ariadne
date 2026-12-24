package ruleset

import (
	"bufio"
	"io"
	"maps"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// child starts this test again in another process, with some settings.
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

// finish waits for a child, and shows what it said if it failed.
func finish(t *testing.T, c *exec.Cmd, out io.Reader) {
	t.Helper()
	said, _ := io.ReadAll(out)
	if err := c.Wait(); err != nil {
		t.Fatalf("%v: %s", err, said)
	}
}

// around opens a workspace that another process made, in one of its studies.
func around(t testing.TB, dir string, study refs.Study) *lab {
	l := open(t, dir)
	l.study = study
	*l.calls = 1000 * os.Getpid() // so that no request is one of another process
	return l
}

// only finds the one object of a kind.
func (l *lab) only(kind string) (out refs.Ref) {
	l.t.Helper()
	l.read(func(r *Reader) error {
		ids, err := r.IDs(kind)
		if err != nil {
			return err
		}
		if len(ids) != 1 {
			l.t.Fatal(kind, ids)
		}
		o, err := r.Latest(kind, ids[0])
		out = o.Ref
		return err
	})
	return out
}

// A study labels its items by the rules of another one, and its process ends in
// between. Then the rules are withdrawn. What was decided before is completed and
// says that it came before, and what was not decided never happens.
func TestCrashedRun(t *testing.T) {
	if dir := os.Getenv("RULESET_DIR"); dir != "" {
		b := around(t, dir, yi)
		ruleset, dataset := around(t, dir, jia).only("ruleset"), b.only("dataset")
		b.Journal.Fault = func(at string) {
			if at == os.Getenv("RULESET_AT") {
				os.Stdout.WriteString(at + "\n")
				io.Copy(io.Discard, os.Stdin) // with the locks held, until the parent kills
				os.Exit(3)
			}
		}
		_, err := b.Run(yi, me, RunRequest{RequestID: "run", Ruleset: ruleset, Dataset: dataset})
		must(t, err)
		os.Exit(4)
	}
	t.Parallel()
	x := adopted(t)
	x.a.approves(x.questionA)
	x.b.approves(x.askB)
	want := fixture[struct {
		Rules struct {
			AfterWithdraw []string `json:"after_withdraw"`
		}
	}](t, "expected.json").Rules.AfterWithdraw
	for at, done := range map[string]bool{"prepared": false, "marked": false, "committed": true, "first-output": true, "outputs": true, "published": true} {
		t.Run(at, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			must(t, os.CopyFS(dir, os.DirFS(x.a.dir)))
			c, in, out := child(t, "TestCrashedRun", "RULESET_DIR="+dir, "RULESET_AT="+at)
			defer in.Close()
			if got, err := out.ReadString('\n'); err != nil || strings.TrimSpace(got) != at {
				c.Process.Kill()
				c.Wait()
				t.Fatal("did not reach", got, err)
			}
			must(t, c.Process.Signal(syscall.SIGKILL))
			c.Wait()
			a := around(t, dir, jia)
			a.withdraws(x.ruleset)

			b := around(t, dir, yi)
			b.learn(x.dataB)
			labelled := []string{}
			for _, name := range []string{"d", "e"} {
				if s := b.state(x.dataB, x.toneB, name); s.Rule != nil {
					labelled = append(labelled, name)
				}
			}
			if !done {
				equal(t, labelled, want)
				was := tree(t, dir)
				_, err := b.Run(yi, me, RunRequest{RequestID: "run", Ruleset: x.ruleset, Dataset: x.dataB})
				refusedFor(t, err, "rule_withdrawn")
				_, err = b.runs(x.ruleset, x.dataB)
				refusedFor(t, err, "rule_withdrawn")
				for name := range tree(t, dir) {
					if _, ok := was[name]; !ok && !strings.HasPrefix(name, "intents/") {
						t.Fatal("wrote", name)
					}
				}
				equal(t, b.state(x.dataB, x.toneB, "d").Seq, 0)
				return
			}
			equal(t, labelled, []string{"d", "e"})
			// The interrupted request has its result, and the batch is there once.
			for _, id := range []string{"run", "another"} {
				r, err := b.Run(yi, me, RunRequest{RequestID: id, Ruleset: x.ruleset, Dataset: x.dataB})
				must(t, err)
				equal(t, []any{r.Before, r.Note, r.Counts[Applied]}, []any{true, "撤回前已处理", 2})
			}
			b.read(func(r *Reader) error {
				g, err := r.Log(x.dataB)
				n := 0
				for _, e := range g.Events {
					if e.Type == "rule_applied" {
						n++
					}
				}
				equal(t, n, 2)
				return err
			})
		})
	}
}

// Of a withdrawal and a run in another study one comes first, whichever process
// is faster. A batch that names an approval was decided before the withdrawal, and
// after it there is none.
func TestWithdrawWhileRunning(t *testing.T) {
	const sets = 8
	if dir := os.Getenv("RULESET_RACE"); dir != "" {
		b := around(t, dir, yi)
		dataset := b.only("dataset")
		ids := []refs.Ref{}
		around(t, dir, jia).read(func(r *Reader) error {
			names, err := r.IDs("ruleset")
			for _, id := range names {
				o, err := r.Latest("ruleset", id)
				must(t, err)
				ids = append(ids, o.Ref)
			}
			return err
		})
		os.Stdout.WriteString("ready\n")
		bufio.NewReader(os.Stdin).ReadString('\n')
		for _, ruleset := range ids {
			if _, err := b.runs(ruleset, dataset); err != nil {
				refusedFor(t, err, "rule_withdrawn")
			}
		}
		os.Exit(0)
	}
	t.Parallel()
	x := adopted(t)
	list := []refs.Ref{}
	for range sets {
		ruleset := x.a.set(x.toneA, x.a.gives(x.toneA, words("慢"), "slow"))
		x.a.approves(asks(ruleset, x.dataA))
		q := asks(ruleset, x.dataB)
		q.Mapping = x.askB.Mapping
		x.b.approves(q)
		list = append(list, ruleset)
	}
	x.a.approves(x.questionA)
	x.b.approves(x.askB)
	c, in, out := child(t, "TestWithdrawWhileRunning", "RULESET_RACE="+x.a.dir)
	_, err := out.ReadString('\n')
	must(t, err)
	in.Write([]byte("\n"))
	for i := range list {
		x.a.withdraws(list[len(list)-1-i])
	}
	finish(t, c, out)
	x.b.read(func(r *Reader) error {
		return r.runs(whichever, nil, func(_ refs.Ref, b *Run) error {
			source, err := r.force(jia, b.Ruleset)
			if err == nil && b.Ruleset != x.ruleset && (source.withdrawn == nil || b.SourceSeq == 0 || b.SourceSeq >= source.withdrawn.Seq || !b.At.Before(source.withdrawn.At)) {
				t.Fatalf("%+v ran after %+v", b.Ruleset, source.withdrawn)
			}
			return err
		})
	}, jia)
	coded := func() map[string]string {
		out := tree(t, x.a.dir)
		maps.DeleteFunc(out, func(name, _ string) bool { return !strings.HasPrefix(name, "coding/") }) // only the request is kept
		return out
	}
	was := coded()
	for _, ruleset := range list {
		if b, err := x.b.runs(ruleset, x.dataB); err == nil {
			equal(t, b.Before, true)
		} else {
			refusedFor(t, err, "rule_withdrawn")
		}
	}
	equal(t, coded(), was)
}

// Two studies use the rules of each other at the same time, in two processes.
// Neither waits for the other for ever.
func TestAdoptEachOther(t *testing.T) {
	const rounds = 6
	table := func(i int) string { return "id,text\na" + strconv.Itoa(i) + ",慢\n" }
	work := func(l *lab, ruleset refs.Ref, m *Mapping) error {
		for i := range rounds {
			q := asks(ruleset, l.data(table(i)))
			q.Mapping = m
			p, err := l.Preview(l.study, me, q)
			if err != nil {
				return err
			}
			if _, err = l.Approve(l.study, me, ApproveRequest{l.next(), q, p.SHA256, ""}); err != nil {
				return err
			}
			if _, err = l.runs(ruleset, q.Dataset); err != nil {
				return err
			}
		}
		return nil
	}
	if dir := os.Getenv("RULESET_EACH"); dir != "" {
		b, a := around(t, dir, yi), around(t, dir, jia)
		m := here(a.only("definition"), b.only("definition"))
		ruleset := a.only("ruleset")
		os.Stdout.WriteString("ready\n")
		bufio.NewReader(os.Stdin).ReadString('\n')
		must(t, work(b, ruleset, m))
		os.Exit(0)
	}
	t.Parallel()
	a := fresh(t)
	b := a.at(yi)
	toneA, toneB := a.define(tone()), b.define(tone())
	ofA, ofB := a.set(toneA, a.gives(toneA, words("慢"), "slow")), b.set(toneB, b.gives(toneB, words("慢"), "negative"))
	a.approves(asks(ofA, a.data(table(100))))
	b.approves(asks(ofB, b.data(table(100))))
	c, in, out := child(t, "TestAdoptEachOther", "RULESET_EACH="+a.dir)
	_, err := out.ReadString('\n')
	must(t, err)
	late := time.AfterFunc(150*time.Second, func() {
		c.Process.Kill()
		panic("the two wait for each other")
	})
	in.Write([]byte("\n"))
	must(t, work(a, ofB, here(toneB, toneA)))
	finish(t, c, out)
	late.Stop()
	for l, ruleset := range map[*lab]refs.Ref{a: ofB, b: ofA} {
		l.read(func(r *Reader) error {
			n := 0
			err := r.runs(whichever, nil, func(_ refs.Ref, x *Run) error {
				n += map[bool]int{true: 1}[x.Ruleset == ruleset && x.Counts[Applied] == 1]
				return nil
			})
			equal(t, n, rounds)
			return err
		})
	}
}
