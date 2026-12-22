package rawdata

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const before = "id,text,date\n1,原文,2025-05-01\n2,乙,2025-05-01\n3,丙,2025-05-01\n"

// begin is the state in which the process that dies starts.
func begin(l *lab) {
	l.enter("may", "2025-05-03", before)
	l.calls = 100
}

// next makes a second batch part of the records and draws a dataset from both.
func next(l *lab) {
	l.enter("june", "2025-06-03", "id,text,date\n1,改过,2025-05-01\n2,乙,2025-05-01\n4,新,2025-06-01\n", "may")
	l.dataset(l.pick("2025-12-31T00:00:00Z", Latest, "include", "may", "june"))
}

// kill runs next in another process and ends that process at a point. The points
// of the journal come once for every write, so n says at which of them.
func kill(t *testing.T, dir, at string, n string) {
	t.Helper()
	bin, err := os.Executable()
	must(t, err)
	c := exec.Command(bin, "-test.run=^TestCrash$")
	c.Env = append(os.Environ(), "RAW_DIR="+dir, "RAW_AT="+at, "RAW_N="+n)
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

// resume opens a workspace whose May batch is there.
func resume(t testing.TB, dir string) *lab {
	l := open(t, dir)
	l.calls = 100
	l.read(func(r *Reader) error {
		list, err := r.Batches()
		must(t, err)
		l.batch["may"] = list[0].Ref
		l.field["may"], _, err = r.latestFields(list[0].Ref.ID)
		return err
	})
	return l
}

func TestCrash(t *testing.T) {
	if dir := os.Getenv("RAW_DIR"); dir != "" {
		l := resume(t, dir)
		left := int(os.Getenv("RAW_N")[0] - '0')
		l.Journal.Fault = func(at string) {
			if at != os.Getenv("RAW_AT") {
				return
			}
			if left--; left == 0 {
				json.NewEncoder(os.Stdout).Encode(at)
				io.Copy(io.Discard, os.Stdin) // with the lock held, until the parent kills
				os.Exit(3)
			}
		}
		next(l)
		os.Exit(4)
	}
	t.Parallel()
	whole := fresh(t)
	begin(whole)
	next(whole)
	want := tree(t, whole.dir)

	// How much is there when the process dies: the import, the batch, the dataset.
	for _, c := range []struct {
		at, n string
		parts int
	}{
		{"files", "1", 0}, {"reported", "1", 0}, {"committed", "1", 1},
		{"first-record", "1", 1}, {"captured", "1", 1}, {"entered", "1", 1}, {"marked", "2", 1}, {"committed", "2", 2},
		{"items", "1", 2}, {"joined", "1", 2}, {"committed", "3", 3},
	} {
		t.Run(c.at+c.n, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			begin(open(t, dir))
			kill(t, dir, c.at, c.n)
			l := resume(t, dir)
			// Whoever comes next sees all of a step or nothing.
			l.read(func(r *Reader) error {
				count := []int{}
				for _, kind := range []string{"import", "batch", "schema", "dataset"} {
					ids, err := r.IDs(kind)
					must(t, err)
					count = append(count, len(ids))
				}
				equal(t, count, map[int][]int{0: {1, 1, 1, 0}, 1: {2, 1, 1, 0}, 2: {2, 2, 2, 0}, 3: {2, 2, 2, 1}}[c.parts])
				_, _, err := r.Text("store:1", 2)
				_, _, err2 := r.Text("store:4", 1)
				if (err == nil) != (c.parts >= 2) || (err2 == nil) != (c.parts >= 2) {
					t.Fatal("a version of a batch that is not there", err, err2)
				}
				return nil
			})
			// Something else happens before the work goes on.
			next(l)
			got := tree(t, dir)
			for name, content := range want {
				if got[name] != content {
					t.Fatalf("%s is\n%s\nwant\n%s", name, got[name], content)
				}
			}
			for name := range got {
				if _, ok := want[name]; !ok && !strings.Contains(name, ".tmp-") {
					t.Fatal("left over", name)
				}
			}
		})
	}
}

// An interrupted attempt leaves files of versions that nobody knows. Another
// batch that comes first gets their numbers.
func TestAfterCrash(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	begin(open(t, dir))
	kill(t, dir, "entered", "1")
	l := resume(t, dir)
	l.calls = 200
	l.enter("other", "2025-06-01", "id,text,date\n1,别的,2025-05-01\n1,又一个,2025-05-01\n", "may")
	l.calls = 100
	l.enter("june", "2025-06-03", "id,text,date\n1,改过,2025-05-01\n2,乙,2025-05-01\n4,新,2025-06-01\n", "may")
	l.read(func(r *Reader) error {
		for i, want := range []string{"原文", "别的", "又一个", "改过"} {
			_, text, err := r.Text("store:1", i+1)
			must(t, err)
			equal(t, text.Text, want)
		}
		_, _, err := r.Text("store:1", 5)
		is(t, err, refs.ErrNotFound)
		return nil
	})
}

func TestResolve(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	begin(l)
	next(l)
	list := []refs.Ref{}
	l.read(func(r *Reader) error {
		must(t, r.Captures(l.batch["june"], func(ref refs.Ref, c Capture) error { list = append(list, ref); return nil }))
		must(t, r.Deletions(l.batch["june"], func(ref refs.Ref, d Deletion) error { list = append(list, ref); return nil }))
		ref, _, err := r.Text("store:1", 2)
		list = append(list, ref)
		return err
	})
	equal(t, len(list), 5)
	for _, ref := range list {
		// Through the journal of another package, and without one.
		must(t, l.Journal.Read(study, []refs.Lock{refs.Library}, func(v *refs.View) error { _, err := v.Resolve(ref); return err }))
		_, err := refs.Registry{ref.Kind: l.Store}.Resolve(ref)
		must(t, err)
		bad := ref
		bad.SHA256 = strings.Repeat("0", 64)
		_, err = l.Resolve(bad)
		is(t, err, refs.ErrDigest)
		bad = ref
		bad.ID += "9"
		_, err = l.Resolve(bad)
		is(t, err, refs.ErrNotFound)
		bad = ref
		bad.Version += 7
		_, err = l.Resolve(bad)
		is(t, err, refs.ErrNotFound)
		bad = ref
		bad.Study.Synthetic = false
		_, err = l.Resolve(bad)
		is(t, err, refs.ErrNotFound)
	}
	other := list[0]
	other.Study.ID = "p12"
	l.read(func(r *Reader) error {
		_, err := r.Resolve(other)
		is(t, err, refs.ErrStudy)
		_, err = r.Batch(l.field["june"])
		is(t, err, refs.ErrKind)
		return nil
	})
	_, err := l.Resolve(l.batch["june"])
	is(t, err, refs.ErrKind)

	// A changed file is damage and not another answer.
	name := l.dir + "/captures/p11@synthetic/" + l.batch["june"].ID + ".jsonl"
	b, err := os.ReadFile(name)
	must(t, err)
	must(t, os.Chmod(name, 0600))
	must(t, writeFile(name, strings.Replace(string(b), "改过", "改了", 1)))
	_, err = l.Resolve(list[1])
	is(t, err, refs.ErrDamaged)
	must(t, os.Rename(name, name+".away"))
	_, err = l.Resolve(list[1])
	is(t, err, refs.ErrDamaged)
	must(t, os.Rename(name+".away", name))
	is(t, l.Read(study, func(r *Reader) error {
		_, err := r.Select(l.pick("2025-12-31T00:00:00Z", Latest, "include", "june"))
		return err
	}), refs.ErrDamaged)
}

// While a batch cannot be read, nobody can tell which versions count. Nothing
// is numbered then, or a version that others refer to would be replaced.
func TestDamagedBatch(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	begin(l)
	x := l.load(snapshot("2025-06-03", nil), upload("june.csv", "id,text,date\n1,改过,2025-05-01\n"))
	name := l.dir + "/raw/p11@synthetic/batches/" + l.batch["may"].ID + ".json"
	version := l.dir + "/records/p11@synthetic/" + l.shelf(study).record("store:1") + "/v1.json"
	was, err := os.ReadFile(version)
	must(t, err)
	for _, damage := range []func() error{
		func() error { return os.Chmod(name, 0) },
		func() error { return errors.Join(os.Chmod(name, 0600), writeFile(name, "{")) },
	} {
		must(t, damage())
		if _, err = l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: x.Batch, Reading: comments("id", "text", "date")}); err == nil {
			t.Fatal("numbered without knowing the versions")
		}
		now, err := os.ReadFile(version)
		must(t, err)
		equal(t, string(now), string(was))
	}
}
