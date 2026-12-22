package rawdata

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const before = "id,text,date,account\n1,原文,2025-05-01,a\n2,乙,2025-05-01,b\n3,丙,2025-05-01,c\n"

// begin is the state in which the process that dies starts.
func begin(l *lab) {
	l.enter("may", "2025-05-03", before)
	l.calls = 100
}

// The first text of after goes through the buffer of a file, so half of the file
// is on the disk.
var after = "id,text,date,account\n1,改过" + strings.Repeat("。很长", 2000) + ",2025-05-01,a\n2,乙,2025-05-01,b\n4,乙,2025-06-01,d\n"

// next makes a second batch part of the records, draws a dataset from both, joins
// them and looks for templates.
func next(l *lab) {
	l.enter("june", "2025-06-03", after, "may")
	ds := l.dataset(l.pick("2025-12-31T00:00:00Z", Latest, "include", "may", "june"))
	l.meaning("may")
	l.meaning("june")
	_, err := l.CreateJoin(study, me, JoinRequest{head(l.id(), "", 0), JoinSpec{Left: l.side("may", "id"), Right: l.side("june", "id"), Cardinality: OneOne}})
	must(l.t, err)
	_, err = l.SaveTemplates(study, me, TemplatesRequest{Head: head(l.id(), "", 0), Dataset: ds, Accounts: 2})
	must(l.t, err)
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

	// How much is there when the process dies: the import, the batch, the dataset,
	// the join, the templates.
	for _, c := range []struct {
		at, n string
		parts int
	}{
		{"files", "1", 0}, {"reported", "1", 0}, {"committed", "1", 1},
		{"first-record", "1", 1}, {"rows", "1", 1}, {"captured", "1", 1}, {"recorded", "1", 1}, {"entered", "1", 1},
		{"prepared", "2", 1}, {"marked", "2", 1}, {"committed", "2", 2}, {"first-output", "2", 2}, {"published", "2", 2},
		{"items", "1", 2}, {"joined", "1", 2}, {"committed", "3", 3},
		{"report", "1", 3}, {"committed", "6", 4}, {"found", "1", 4}, {"committed", "7", 5},
	} {
		t.Run(c.at+c.n, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			begin(open(t, dir))
			kill(t, dir, c.at, c.n)
			if c.at == "first-record" || c.at == "rows" {
				half, err := filepath.Glob(dir + "/records/*/.tmp-*")
				if must(t, err); len(half) != 1 {
					t.Fatal("no unfinished file", half)
				}
				if i, err := os.Stat(half[0]); err != nil || i.Size() == 0 {
					t.Fatal("nothing was written yet", err)
				}
			}
			l := resume(t, dir)
			// Whoever comes next sees all of a step or nothing.
			l.read(func(r *Reader) error {
				count := []int{}
				for _, kind := range []string{"import", "batch", "schema", "dataset", "join", "template"} {
					ids, err := r.IDs(kind)
					must(t, err)
					count = append(count, len(ids))
				}
				equal(t, count, [][]int{{1, 1, 1, 0, 0, 0}, {2, 1, 1, 0, 0, 0}, {2, 2, 2, 0, 0, 0}, {2, 2, 2, 1, 0, 0}, {2, 2, 2, 1, 1, 0}, {2, 2, 2, 1, 1, 1}}[c.parts])
				_, _, err := textOf(r, "store:1", 2)
				_, _, err2 := textOf(r, "store:4", 1)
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

// An interrupted attempt leaves a file of versions that nobody knows. Another
// batch that comes first gets their numbers.
func TestAfterCrash(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	begin(open(t, dir))
	kill(t, dir, "entered", "1")
	l := resume(t, dir)
	for _, kind := range []string{"capture", "record"} {
		files, err := filepath.Glob(dir + "/" + kind + "s/*/*.jsonl")
		must(t, err)
		equal(t, len(files), 2)
		for _, file := range files {
			b, err := os.ReadFile(file)
			must(t, err)
			line, _, _ := strings.Cut(string(b), "\n")
			batch := strings.TrimSuffix(filepath.Base(file), ".jsonl")
			ref := refs.Ref{Study: study, Kind: kind, ID: captureID(batch, 0, 2), SHA256: fs.Hash([]byte(line))}
			if kind == "record" {
				var text Text
				must(t, json.Unmarshal([]byte(line), &text))
				ref.Version = text.Version
			}
			if _, err = l.Resolve(ref); batch == l.batch["may"].ID {
				must(t, err)
			} else {
				is(t, err, refs.ErrNotFound)
			}
		}
	}
	l.calls = 200
	l.enter("other", "2025-06-01", "id,text,date\n1,别的,2025-05-01\n1,又一个,2025-05-01\n", "may")
	l.calls = 100
	l.enter("june", "2025-06-03", after, "may")
	l.read(func(r *Reader) error {
		for i, want := range []string{"原文", "别的", "又一个", "改过"} {
			_, text, err := textOf(r, "store:1", i+1)
			must(t, err)
			equal(t, strings.TrimSuffix(text.Text, strings.Repeat("。很长", 2000)), want)
		}
		_, _, err := textOf(r, "store:1", 5)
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
		ref, _, err := textOf(r, "store:1", 2)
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
	_, err = l.Resolve(list[0])
	is(t, err, refs.ErrDamaged)
	must(t, os.Rename(name, name+".away"))
	_, err = l.Resolve(list[0])
	is(t, err, refs.ErrDamaged)
	must(t, os.Rename(name+".away", name))
	is(t, l.Read(study, func(r *Reader) error {
		_, err := r.Select(l.pick("2025-12-31T00:00:00Z", Latest, "include", "june"))
		return err
	}), refs.ErrDamaged)
}

// While a batch cannot be read, nobody can tell which versions count, so
// nothing is numbered.
func TestDamagedBatch(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	begin(l)
	x := l.load(snapshot("2025-06-03", nil), upload("june.csv", "id,text,date\n1,改过,2025-05-01\n"))
	may := l.batch["may"].ID
	for _, name := range []string{"/raw/p11@synthetic/batches/" + may + ".json", "/records/p11@synthetic/" + may + ".jsonl"} {
		name = l.dir + name
		b, err := os.ReadFile(name)
		must(t, err)
		must(t, os.Chmod(name, 0600))
		for _, damage := range []string{"{", strings.Replace(string(b), "a", "b", 1), string(b[:len(b)-1])} {
			must(t, writeFile(name, damage))
			if _, err = l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: x.Batch, Reading: comments("id", "text", "date")}); err == nil {
				t.Fatal("numbered without knowing the versions")
			}
		}
		must(t, writeFile(name, string(b)))
	}
	l.confirm("june", x, comments("id", "text", "date"))
}

// References lead to their line wherever it is, without the whole file.
func TestFind(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	name := func(folder, batch string) string {
		return l.dir + "/" + folder + "/p11@synthetic/" + l.batch[batch].ID + ".jsonl"
	}
	all := func(batch string) (out []refs.Ref) {
		add := func(ref refs.Ref) { out = append(out, ref) }
		l.read(func(r *Reader) error {
			return errors.Join(r.Captures(l.batch[batch], func(ref refs.Ref, _ Capture) error { add(ref); return nil }),
				r.Texts(l.batch[batch], func(ref refs.Ref, _ Text) error { add(ref); return nil }),
				r.Deletions(l.batch[batch], func(ref refs.Ref, _ Deletion) error { add(ref); return nil }))
		})
		return out
	}
	l.enter("one", "2025-05-01", "id,text,date\n1,只有一行,2025-04-01\n")
	// Rows of any length, with gaps where a text is not new, in two files.
	rows, repeated := "id,text,date\n", "id,text,date\n"
	for i := range 40 {
		text := fmt.Sprint("评论", i)
		if i%13 == 5 {
			text += strings.Repeat("很长的一行", 1<<uint(i%16))
		}
		rows += fmt.Sprintf("%d,%s,2025-04-01\n", i+10, text)
		repeated += fmt.Sprintf("%d,%s,2025-04-01\n%d,别的%d,2025-04-01\n", i+10, text, i+10, i)
	}
	q := snapshot("2025-05-02", nil)
	q.Deletions = []Removal{{"77", nil, day("2025-05-01")}, {"78", nil, day("2025-05-01")}}
	q.Previous = new(l.batch["one"])
	l.confirm("many", l.load(q, upload("a.csv", rows), upload("b.csv", repeated)), comments("id", "text", "date"))
	l.enter("last", "2025-05-03", "id,text,date\n10,评论0,2025-04-01\n", "many") // everything else is gone
	for batch, n := range map[string]int{"one": 2, "many": 120 + 80 + 3, "last": 1 + 0 + 39} {
		list := all(batch)
		equal(t, len(list), n)
		for _, ref := range list {
			o, err := l.Resolve(ref)
			must(t, err)
			equal(t, fs.Hash(o.Content), ref.SHA256)
		}
	}
	list := all("many")
	var shown Capture
	l.read(func(r *Reader) (err error) {
		if shown, err = r.Capture(list[3]); err == nil {
			_, _, err = r.Text(shown)
		}
		return err
	})
	for _, id := range []string{":0:1", ":0:42", ":1:1", ":1:82", ":2:2", ":0:0", ":-1:2", ":0", "", ":x:2", ":0:02", ":d0", ":d4", ":d01"} {
		for _, kind := range []string{"capture", "record", "deletion"} {
			_, err := l.Resolve(refs.Ref{Study: study, Kind: kind, ID: l.batch["many"].ID + id, Version: map[bool]int{true: 1}[kind == "record"], SHA256: list[0].SHA256})
			is(t, err, refs.ErrNotFound)
		}
	}
	// A row whose text was there before is a capture and no version.
	old := list[40]
	old.Kind, old.Version = "record", 1
	_, err := l.Resolve(old)
	is(t, err, refs.ErrNotFound)

	// Of a damaged file nothing is believed but what still has its digest.
	for _, folder := range []string{"captures", "records"} {
		file := name(folder, "many")
		b, err := os.ReadFile(file)
		must(t, err)
		must(t, os.Chmod(file, 0600))
		kind := strings.TrimSuffix(folder, "s")
		for what, damage := range map[string]string{
			"half": string(b[:len(b)/2]), "a line less": string(b[:strings.LastIndexByte(string(b[:len(b)-1]), '\n')+1]), "no end": string(b[:len(b)-1]),
			"empty": "", "one line changed": strings.Replace(string(b), "评论20", "评论02", 1), "no JSON": strings.Replace(string(b), "{", "[", 1),
			"other order": strings.Replace(strings.Replace(string(b), `:0:2"`, `:0:92"`, 1), `"line":`, `"line":9`, 1),
		} {
			must(t, writeFile(file, damage))
			bad := 0
			for _, ref := range list {
				if ref.Kind != kind {
					continue
				}
				o, err := l.Resolve(ref)
				if err == nil {
					equal(t, fs.Hash(o.Content), ref.SHA256)
					continue
				}
				if is(t, err, refs.ErrDamaged); true {
					bad++
				}
			}
			if bad == 0 {
				t.Fatal(folder, what, "went unnoticed")
			}
			if folder == "records" { // even if the line of this one is whole
				is(t, l.Read(study, func(r *Reader) error { _, _, err := r.Text(shown); return err }), refs.ErrDamaged)
			}
		}
		must(t, writeFile(file, string(b)))
	}
}

// A batch that lost one of its parts stops every write, before a file is
// replaced or a version numbered.
func TestMissingPart(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	begin(l)
	const june = "id,text,date,account\n1,改过,2025-05-01,a\n"
	may, reading := l.batch["may"], comments("id", "text", "date", "account")
	// A dataset has the second reading of may, and only a join that of april.
	l.enter("april", "2025-04-03", "id,text,date,account\n7,别的,2025-03-01,a\n")
	april, old2 := l.batch["april"], l.field["may"]
	for _, name := range []string{"may", "april"} {
		o, err := l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: l.batch[name].ID, BaseVersion: 1, Reading: reading})
		must(t, err)
		l.field[name] = o.Fields.Ref
		l.meaning(name)
	}
	pinned := l.dataset(l.pick("2025-12-31T00:00:00Z", Latest, "include", "may"))
	l.field["may"] = old2
	o, err := l.CreateJoin(study, me, JoinRequest{head(l.id(), "", 0), JoinSpec{Left: l.side("may", "id"), Right: l.side("april", "id"), Cardinality: OneOne}})
	must(t, err)
	joined := o.Ref
	l.enter("march", "2025-03-03", "id,text,date,account\n8,没人用,2025-02-01,a\n")
	march := l.batch["march"]
	x := l.load(snapshot("2025-06-03", nil), upload("june.csv", june))
	var old refs.Ref
	l.read(func(r *Reader) (err error) { old, _, err = textOf(r, "store:1", 1); return err })
	q := snapshot("2025-07-03", nil)
	raw := "raw/p11@synthetic/"
	inside := func(batch, name string) string { return raw + "batches/" + batch + "/" + name }
	parts := map[string]string{"import": raw + "imports/" + may.ID + ".json", "batch": raw + "batches/" + may.ID + ".json", "schema": raw + "schemas/" + may.ID + "/v1.json",
		"import of march": raw + "imports/" + march.ID + ".json", "batch of march": raw + "batches/" + march.ID + ".json",
		"schema of a dataset": raw + "schemas/" + may.ID + "/v2.json", "schema of a join": raw + "schemas/" + april.ID + "/v2.json",
		"captures": "captures/p11@synthetic/" + may.ID + ".jsonl", "texts": "records/p11@synthetic/" + may.ID + ".jsonl", "deletions": inside(may.ID, "deletions_inferred.jsonl"),
		"original": raw + "files/" + fs.Hash([]byte(before)), "parse": inside(may.ID, "parse.json"), "findings": inside(may.ID, "findings.jsonl"), "coverage": inside(may.ID, "coverage.json"),
		"original of an import": raw + "files/" + fs.Hash([]byte(june)), "parse of an import": inside(x.Batch, "parse.json"), "findings of an import": inside(x.Batch, "findings.jsonl"), "coverage of an import": inside(x.Batch, "coverage.json")}
	cases := [][]string{{"import", "schema", "schema of a dataset"}, {"import", "batch"}, {"import of march", "batch of march"}}
	for _, part := range sorted(parts) {
		cases = append(cases, []string{part})
		if strings.HasPrefix(part, "schema of") {
			cases = append(cases, []string{part, "another in its place"})
		}
		if strings.HasSuffix(parts[part], ".jsonl") || strings.HasPrefix(part, "schema") || part == "batch" || part == "import" {
			cases = append(cases, []string{part, "a folder in its place"})
		}
	}
	for _, lost := range cases {
		away, folder, id := t.TempDir()+"/", lost[len(lost)-1] == "a folder in its place", may.ID
		if strings.HasSuffix(lost[0], "of an import") {
			id = x.Batch
		} else if lost[0] == "schema of a join" {
			id = april.ID
		} else if strings.HasSuffix(lost[0], "of march") {
			id = march.ID
		}
		for _, part := range lost {
			if parts[part] != "" {
				must(t, os.Rename(l.dir+"/"+parts[part], away+part))
			}
		}
		if folder {
			must(t, os.Mkdir(l.dir+"/"+parts[lost[0]], 0700))
		}
		if lost[len(lost)-1] == "another in its place" {
			b, err := os.ReadFile(away + lost[0])
			must(t, err)
			must(t, os.WriteFile(l.dir+"/"+parts[lost[0]], []byte(strings.Replace(string(b), `"failed_rows":0`, `"failed_rows":7`, 1)), 0600))
		}
		was := tree(t, l.dir)
		for what, write := range map[string]func() error{
			"confirm again": func() error {
				_, err := l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: may.ID, Reading: reading})
				return err
			},
			"read anew": func() error {
				_, err := l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: may.ID, BaseVersion: 1, Reading: reading})
				return err
			},
			"read april anew": func() error {
				_, err := l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: april.ID, BaseVersion: 1, Reading: reading})
				return err
			},
			"confirm another": func() error {
				_, err := l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: x.Batch, Reading: reading})
				return err
			},
			"import": func() error {
				q.RequestID = l.id()
				_, err := l.Import(study, me, q, []Upload{upload("a.csv", "id,text\n")})
				return err
			},
			"import the same": func() error { // which must not bring back what was lost
				q.RequestID = l.id()
				_, err := l.Import(study, me, q, []Upload{upload("a.csv", before), upload("b.csv", june)})
				return err
			},
			"window": func() error {
				_, err := l.SaveWindow(study, me, WindowRequest{head(l.id(), "", 0), WindowSpec{Kind: CalendarMonth, TZ: "UTC", Partial: Exclude, AsOf: later}})
				return err
			},
			"list": func() error {
				return l.Read(study, func(r *Reader) error { _, err := r.Batches(); return err })
			},
		} {
			if err := write(); !errors.Is(err, refs.ErrDamaged) || !strings.Contains(err.Error(), id) {
				t.Fatalf("%s without %s: %v", what, lost, err)
			}
		}
		equal(t, tree(t, l.dir), was)
		if len(lost) == 2 && parts[lost[1]] == "" {
			must(t, os.Remove(l.dir+"/"+parts[lost[0]]))
		}
		for _, part := range lost {
			if parts[part] != "" {
				must(t, os.Rename(away+part, l.dir+"/"+parts[part]))
			}
		}
	}
	// With everything back the numbers go on.
	l.confirm("june", x, reading)
	_, err = l.Resolve(old)
	must(t, err)
	l.read(func(r *Reader) error {
		must(t, r.Items(pinned, func(Item) error { return nil }))
		_, err := r.JoinReport(joined)
		return err
	})
	l.read(func(r *Reader) error {
		_, text, err := textOf(r, "store:1", 2)
		equal(t, text.Text, "改过")
		return err
	})
}
