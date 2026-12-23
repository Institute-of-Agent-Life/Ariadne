package rawdata

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const examples = "../../examples/p11-coding/"

var (
	study = refs.Study{ID: "p11", Synthetic: true}
	me    = refs.Researcher()
	bot   = refs.Assistant("job-1", "seat-1")
	later = day("2025-12-31")
	all   = Period{Start: day("2025-01-01"), End: day("2025-12-01"), TZ: "UTC"}
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func is(t testing.TB, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

// refused expects the reasons of a refusal.
func refused(t testing.TB, err error, reasons ...string) {
	t.Helper()
	var r *library.Refused
	if !errors.As(err, &r) || !slices.Equal(r.Reasons, reasons) {
		t.Fatalf("got %v, want %v", err, reasons)
	}
}

// names expects an invalid field.
func names(t testing.TB, err error, field string) {
	t.Helper()
	if !errors.Is(err, refs.ErrInvalid) || !strings.Contains(err.Error(), field) {
		t.Fatalf("got %v, want %s", err, field)
	}
}
func equal(t testing.TB, got, want any) {
	t.Helper()
	a, err := json.Marshal(got)
	must(t, err)
	b, err := json.Marshal(want)
	must(t, err)
	if string(a) != string(b) {
		t.Fatalf("got  %s\nwant %s", a, b)
	}
}

func day(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}
func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

type lab struct {
	*Store
	t     testing.TB
	dir   string
	calls int
	clock time.Time           // when an import arrives, or as soon as it is collected
	batch map[string]refs.Ref // and its first schema
	field map[string]refs.Ref
}

func open(t testing.TB, dir string) *lab {
	t.Helper()
	root, err := os.OpenRoot(dir)
	must(t, err)
	t.Cleanup(func() { root.Close() })
	l := &lab{t: t, dir: dir, batch: map[string]refs.Ref{}, field: map[string]refs.Ref{}}
	l.Store = &Store{Journal: &refs.Journal{Root: root}, Now: func() time.Time { return l.clock }}
	l.clock = later
	l.Journal.External = l.Store
	return l
}

func fresh(t testing.TB) *lab { return open(t, t.TempDir()) }

func (l *lab) id() string {
	l.calls++
	return fmt.Sprintf("r-%d", l.calls)
}

func upload(name, content string) Upload {
	return Upload{name, func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(content)), nil }}
}

func example(t testing.TB, name string) Upload {
	t.Helper()
	b, err := os.ReadFile(examples + name)
	must(t, err)
	return upload(name, string(b))
}

// snapshot is a complete collection on a day.
func snapshot(on string, previous *refs.Ref) ImportRequest {
	return ImportRequest{Origin: Origin{Source: "store", CollectedAt: day(on), Window: Period{day("2025-01-01"), day(on), "UTC"}, Mode: FullSnapshot, Previous: previous},
		Targets: []Target{{ExpectedPages: new(1), ReceivedPages: []int{1}}}}
}

func (l *lab) load(q ImportRequest, files ...Upload) Imported {
	l.t.Helper()
	if q.RequestID == "" {
		q.RequestID = l.id()
	}
	if l.clock == later {
		l.clock = q.CollectedAt
		defer func() { l.clock = later }()
	}
	x, err := l.Import(study, me, q, files)
	must(l.t, err)
	return x
}

// comments is the usual reading of the columns that a file has.
func comments(columns ...string) Reading {
	r := Reading{Columns: map[string]Field{}, Roles: Roles{ID: "id", Text: "text"}}
	for _, c := range columns {
		r.Columns[c] = Field{Type: "text"}
		switch c {
		case "date":
			r.Columns[c] = Field{Type: "date", Format: "YYYY-MM-DD", TZ: "UTC"}
			r.Roles.EventAt = c
		case "account":
			r.Roles.Account = c
		}
	}
	return r
}

func (l *lab) confirm(name string, x Imported, r Reading) {
	l.t.Helper()
	o, err := l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: x.Batch, Reading: r})
	must(l.t, err)
	l.batch[name], l.field[name] = o.Batch.Ref, o.Fields.Ref
}

// enter imports one text file on a day and makes it part of the records.
func (l *lab) enter(name, on, content string, previous ...string) {
	l.t.Helper()
	var before *refs.Ref
	if len(previous) > 0 {
		before = new(l.batch[previous[0]])
	}
	columns := strings.Split(strings.SplitN(content, "\n", 2)[0], ",")
	l.confirm(name, l.load(snapshot(on, before), upload(name+".csv", content)), comments(columns...))
}

func (l *lab) read(fn func(*Reader) error) {
	l.t.Helper()
	must(l.t, l.Read(study, fn))
}

func (l *lab) pick(t string, basis, deleted string, batches ...string) Selection {
	q := Selection{AsOf: at(t), CountBasis: basis, Deleted: deleted}
	for _, b := range batches {
		q.Batches, q.Schemas = append(q.Batches, l.batch[b]), append(q.Schemas, l.field[b])
	}
	return q
}

func (l *lab) dataset(q Selection, joins ...refs.Ref) refs.Ref {
	l.t.Helper()
	o, err := l.CreateDataset(study, me, DatasetRequest{RequestID: l.id(), Selection: q, Joins: joins})
	must(l.t, err)
	return o.Ref
}

func (l *lab) asOf(t string, batches ...string) map[string]Item {
	l.t.Helper()
	out := map[string]Item{}
	l.read(func(r *Reader) error {
		items, err := r.Select(l.pick(t, Latest, "include", batches...))
		for _, x := range items {
			out[strings.TrimPrefix(x.Record, "store:")] = x
		}
		return err
	})
	return out
}

// tree reads every stored file but the locks and the intents.
func tree(t testing.TB, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	must(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || d.Name() == ".lock" || strings.HasPrefix(d.Name(), "._") {
			return nil
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		if out[rel] = string(b); strings.HasPrefix(rel, "intents") {
			delete(out, rel)
		}
		return err
	}))
	return out
}

func sorted[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func capture(batch refs.Ref, file, line int) string { return captureID(batch.ID, file, line) }

func writeFile(name, content string) error { return os.WriteFile(name, []byte(content), 0600) }

// textOf finds one version of a record in whatever batch shows it.
func textOf(r *Reader, record string, n int) (refs.Ref, Text, error) {
	var ref refs.Ref
	var text Text
	list, err := r.Batches()
	for _, b := range list {
		err = errors.Join(err, r.Texts(b.Ref, func(at refs.Ref, t Text) error {
			if t.Record == record && t.Version == n {
				ref, text = at, t
			}
			return nil
		}))
	}
	if err == nil && text.Version == 0 {
		err = refs.ErrNotFound
	}
	return ref, text, err
}
