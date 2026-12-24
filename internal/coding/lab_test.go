package coding

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const examples = "../../examples/p11-coding/"

var (
	study = refs.Study{ID: "p11", Synthetic: true}
	me    = refs.Researcher()
	bot   = refs.Assistant("job-1", "seat-1")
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

// outdated expects a request that did not know the last version.
func outdated(t testing.TB, err error) {
	t.Helper()
	var s *refs.Stale
	if !errors.As(err, &s) {
		t.Fatalf("got %v, want a newer version", err)
	}
}

// names expects an invalid field.
func names(t testing.TB, err error, field string) {
	t.Helper()
	if !errors.Is(err, refs.ErrInvalid) || !strings.HasSuffix(err.Error(), "："+field) {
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

// rules stands in for the package of the rules.
type rules struct{ list []refs.Ref }

func (r *rules) Used(*refs.View) ([]refs.Ref, error) { return r.list, nil }

type lab struct {
	*Store
	t     testing.TB
	dir   string
	calls int
	rules *rules
	id    map[string]string // of an item, by the last word of its record
}

func open(t testing.TB, dir string) *lab {
	t.Helper()
	root, err := os.OpenRoot(dir)
	must(t, err)
	t.Cleanup(func() { root.Close() })
	j := &refs.Journal{Root: root}
	raw := &rawdata.Store{Journal: j}
	j.External = raw
	l := &lab{t: t, dir: dir, rules: &rules{}, id: map[string]string{}}
	l.Store = &Store{Journal: j, Raw: raw, Rules: l.rules}
	return l
}

func fresh(t testing.TB) *lab { return open(t, t.TempDir()) }

func (l *lab) next() string {
	l.calls++
	return fmt.Sprintf("r-%d", l.calls)
}

// data makes a dataset of a table from a source of its own. The columns are read
// by their names.
func (l *lab) data(table string) refs.Ref {
	l.t.Helper()
	source := "store"
	if l.calls > 0 {
		source += l.next()
	}
	batch, schema := l.enter(source, "2025-12-01", table, nil)
	return l.pick([]refs.Ref{batch}, []refs.Ref{schema})
}

// enter imports a complete collection of a source.
func (l *lab) enter(source, on, table string, previous *refs.Ref) (batch, schema refs.Ref) {
	l.t.Helper()
	q := rawdata.ImportRequest{RequestID: l.next(), Origin: rawdata.Origin{Source: source, CollectedAt: day(on), Mode: rawdata.FullSnapshot, Previous: previous,
		Window: rawdata.Period{Start: day("2025-01-01"), End: day(on), TZ: "UTC"}}, Targets: []rawdata.Target{{ExpectedPages: new(1), ReceivedPages: []int{1}}}}
	x, err := l.Raw.Import(study, me, q, []rawdata.Upload{{Name: "all.csv", Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(table)), nil }}})
	must(l.t, err)
	c, err := l.Raw.Confirm(study, me, rawdata.FieldsRequest{RequestID: l.next(), Batch: x.Batch, Reading: reading(table)})
	must(l.t, err)
	return c.Batch.Ref, c.Fields.Ref
}

// reading takes the columns of a table for what their names say.
func reading(table string) rawdata.Reading {
	r := rawdata.Reading{Columns: map[string]rawdata.Field{}, Roles: rawdata.Roles{ID: "id", Text: "text"}}
	for _, c := range strings.Split(strings.SplitN(table, "\n", 2)[0], ",") {
		f := rawdata.Field{Type: "text"}
		switch c {
		case "text":
			f.MissingCodes = map[string]rawdata.Missing{"NA": rawdata.NotCollected}
		case "date":
			f = rawdata.Field{Type: "date", Format: "YYYY-MM-DD", TZ: "UTC"}
			r.Roles.EventAt = c
		case "account":
			r.Roles.Account = c
		case "product":
			r.Roles.Product = c
		case "app":
			r.Roles.AppVersion = c
		}
		r.Columns[c] = f
	}
	return r
}

// pick makes a dataset of what some batches last showed.
func (l *lab) pick(batches, schemas []refs.Ref) refs.Ref {
	l.t.Helper()
	return l.choose(rawdata.Latest, batches, schemas)
}

// captures makes one of all that they showed. A name is that of the last item of
// its record.
func (l *lab) captures(batches, schemas []refs.Ref) refs.Ref {
	l.t.Helper()
	return l.choose(rawdata.PerCapture, batches, schemas)
}

func (l *lab) choose(basis string, batches, schemas []refs.Ref) refs.Ref {
	l.t.Helper()
	o, err := l.Raw.CreateDataset(study, me, rawdata.DatasetRequest{RequestID: l.next(), Selection: rawdata.Selection{
		Batches: batches, Schemas: schemas, AsOf: time.Now().Add(time.Hour), CountBasis: basis, Deleted: "exclude"}})
	must(l.t, err)
	l.learn(o.Ref)
	return o.Ref
}

// again makes another dataset of what a dataset has.
func (l *lab) again(dataset refs.Ref) refs.Ref {
	l.t.Helper()
	var d rawdata.Dataset
	must(l.t, l.Raw.Read(study, func(r *rawdata.Reader) (err error) { d, err = r.Dataset(dataset); return err }))
	o, err := l.Raw.CreateDataset(study, me, rawdata.DatasetRequest{RequestID: l.next(), Selection: d.Selection})
	must(l.t, err)
	l.learn(o.Ref)
	return o.Ref
}

// learn finds the items of a dataset by the ids of their rows.
func (l *lab) learn(dataset refs.Ref) {
	l.t.Helper()
	l.read(func(r *Reader) error {
		f, err := r.Frame(dataset)
		if err != nil {
			return err
		}
		for _, x := range f.Items {
			l.id[x.Record[strings.LastIndex(x.Record, ":")+1:]] = x.ID
		}
		return nil
	})
}

func (l *lab) ids(names ...string) []string {
	l.t.Helper()
	out := []string{}
	for _, n := range names {
		if l.id[n] == "" {
			l.t.Fatal("no item", n)
		}
		out = append(out, l.id[n])
	}
	return out
}

// short turns ids back into names, in order.
func (l *lab) short(items []string) string {
	out := []string{}
	for _, i := range items {
		found := "?" + i
		for name, id := range l.id {
			if id == i {
				found = name
			}
		}
		out = append(out, found)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func (l *lab) read(fn func(*Reader) error) {
	l.t.Helper()
	must(l.t, l.Read(study, fn))
}

func (l *lab) head(id string, base int) library.Head {
	return library.Head{RequestID: l.next(), ID: id, BaseVersion: base}
}

// tone is a definition without roles.
func tone() Meaning {
	return Meaning{Labels: []Label{{ID: "good", Role: Topic}, {ID: "bad", Role: Topic}, {ID: "slow", Role: Topic}}, Statement: "语气",
		Constraints: []Constraint{{Kind: "exclusive", Labels: []string{"good", "bad"}}}}
}

func (l *lab) define(m Meaning, cases ...Case) refs.Ref {
	l.t.Helper()
	o, err := l.SaveDefinition(study, me, DefinitionRequest{Head: l.head("", 0), Meaning: m, Examples: cases})
	must(l.t, err)
	return o.Ref
}

// shows is an example of the whole text of an item.
func (l *lab) shows(dataset refs.Ref, item string) Case {
	x := l.item(dataset, item)
	return Case{Dataset: dataset, Item: x.ID, Evidence: Evidence{library.Span{0, len([]rune(x.Text))}, x.Text}, Role: "support", Note: "例"}
}

// item needs no lock, so a test can call it while it reads.
func (l *lab) item(dataset refs.Ref, item string) *Item {
	l.t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.frames[dataset].at[l.ids(item)[0]]
}

// record names the version of a record that an item shows.
func (l *lab) record(dataset refs.Ref, item string) (ref refs.Ref) {
	l.t.Helper()
	must(l.t, l.Raw.Read(study, func(r *rawdata.Reader) error {
		c, err := r.Capture(l.item(dataset, item).Capture)
		if err == nil {
			ref, _, err = r.Text(c)
		}
		return err
	}))
	return ref
}

// fake is a dataset that nobody made.
func (l *lab) fake() refs.Ref {
	return refs.Ref{Study: study, Kind: "dataset", ID: "dataset-none", SHA256: strings.Repeat("0", 64)}
}

// says claims labels for an item with its whole text as the evidence.
func (l *lab) says(dataset refs.Ref, item string, labels ...string) Labels {
	x, out := l.item(dataset, item), Labels{}
	for _, label := range labels {
		out = append(out, LabelClaim{Label: label, Count: 1, Spans: []Evidence{{library.Span{0, len([]rune(x.Text))}, x.Text}}})
	}
	return out
}

// dev is an opened set for development with chosen cases.
func (l *lab) dev(dataset refs.Ref, items ...string) refs.Ref {
	l.t.Helper()
	o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: dataset, Selection: Selection{Purposive: l.ids(items...)}})
	must(l.t, err)
	return l.opened(o.Ref)
}

func (l *lab) opened(set refs.Ref) refs.Ref {
	l.t.Helper()
	v, err := l.OpenSet(study, me, Named{l.next(), set.ID, set.SHA256})
	must(l.t, err)
	return v.Ref
}

func (l *lab) sealed(set refs.Ref) refs.Ref {
	l.t.Helper()
	o, err := l.SealSet(study, me, Named{l.next(), set.ID, set.SHA256})
	must(l.t, err)
	return o.Ref
}

// judge gives labels to one item on its present state.
func (l *lab) judge(dataset refs.Ref, set *refs.Ref, definition refs.Ref, item string, labels ...string) Event {
	l.t.Helper()
	list, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, set, definition, []Action{l.action(dataset, definition, item, labels...)}})
	must(l.t, err)
	return list[0]
}

func (l *lab) action(dataset, definition refs.Ref, item string, labels ...string) Action {
	l.t.Helper()
	return Action{Type: JudgedEvent, Item: l.ids(item)[0], Prev: l.state(dataset, definition, item).Seq, Labels: l.says(dataset, item, labels...), Reason: "因为 " + item}
}

// line adds acts to a log as they are, without any check.
func (l *lab) line(dataset refs.Ref, set *refs.Ref, acts ...Act) {
	l.t.Helper()
	_, err := l.Journal.Write(refs.Request{Study: study, ID: l.next(), Op: "test", By: me, Locks: locks}, func(tx *refs.Tx) error {
		return l.At(&tx.View, "test").append(tx, dataset, set, acts...)
	})
	must(l.t, err)
}

func (l *lab) file(dataset refs.Ref) string {
	return l.dir + "/" + folder(study, dataset.ID) + "/events.jsonl"
}

func (l *lab) state(dataset, definition refs.Ref, item string) (x State) {
	l.t.Helper()
	l.read(func(r *Reader) error {
		g, err := r.Log(dataset)
		if err == nil {
			x = g.now(l.ids(item)[0], definition)
		}
		return err
	})
	return x
}

func (l *lab) progress(set, definition refs.Ref) (p Progress) {
	l.t.Helper()
	l.read(func(r *Reader) (err error) { p, err = r.Progress(set, definition); return err })
	return p
}

func (l *lab) view(id string) (v SetView) {
	l.t.Helper()
	l.read(func(r *Reader) (err error) { v, err = r.Set(id); return err })
	return v
}

func (l *lab) find(r *Reader, set string) SetView {
	l.t.Helper()
	v, err := r.Set(set)
	must(l.t, err)
	return v
}

func (l *lab) last(r *Reader, set string) refs.Ref {
	l.t.Helper()
	o, err := r.Latest("coding_set", set)
	must(l.t, err)
	return o.Ref
}

// tree reads every stored file but the locks.
func tree(t testing.TB, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	must(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == ".lock" || strings.HasPrefix(d.Name(), "._") {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[rel] = string(b)
		return err
	}))
	return out
}

func fixture[T any](t testing.TB, name string) (out T) {
	t.Helper()
	b, err := os.ReadFile(examples + name)
	must(t, err)
	must(t, json.Unmarshal(b, &out))
	return out
}
