package origins

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/access"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/measure"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

var (
	t01   = refs.Study{ID: "t01", Synthetic: true}
	other = refs.Study{ID: "t02", Synthetic: true}
	me    = refs.Researcher()
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func is(t testing.TB, what string, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Errorf("%s: %v, want %v", what, got, want)
	}
}

// same compares lists of which the order says nothing.
func same[T any](t testing.TB, what string, got, want []T) {
	t.Helper()
	text := func(list []T) []string {
		out := []string{}
		for _, x := range list {
			b, err := json.Marshal(x)
			must(t, err)
			out = append(out, string(b))
		}
		slices.Sort(out)
		return out
	}
	if a, b := text(got), text(want); !slices.Equal(a, b) {
		t.Errorf("%s\ngot  %s\nwant %s", what, a, b)
	}
}

func sum(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func day(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

// lab is a workspace with a folder of runs, all written by the packages that keep
// them.
type lab struct {
	*Store
	t     testing.TB
	dir   string
	lib   *library.Store
	m     *measure.Store
	old   part // what the runs are compared with, or old.txt
	calls int
	after *refs.Ref // the batch before the next one, which is then a snapshot
}

func open(t testing.TB) *lab {
	t.Helper()
	l := &lab{t: t, dir: t.TempDir()}
	for _, name := range []string{"work", "runs", "study"} {
		must(t, os.Mkdir(filepath.Join(l.dir, name), 0700))
	}
	root, err := os.OpenRoot(filepath.Join(l.dir, "work"))
	must(t, err)
	t.Cleanup(func() { root.Close() })
	raw := &rawdata.Store{Journal: &refs.Journal{Root: root}}
	raw.Journal.External = raw
	l.lib = &library.Store{Journal: raw.Journal}
	l.Store = &Store{Runs: filepath.Join(l.dir, "runs"), Raw: raw}
	l.measures()
	return l
}

func (l *lab) id() string { l.calls++; return fmt.Sprintf("r-%d", l.calls) }

func (l *lab) work(name string) string { return filepath.Join(l.dir, "work", name) }

// table is a batch with everything that a join or a dataset has to name.
type table struct{ batch, fields, meaning refs.Ref }

// enter imports files that were collected on a day and makes them part of the records.
func (l *lab) enter(study refs.Study, on string, files ...string) table {
	l.t.Helper()
	list := []rawdata.Upload{}
	for i, text := range files {
		list = append(list, rawdata.Upload{Name: fmt.Sprintf("part-%d.csv", i), Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(text)), nil }})
	}
	mode := rawdata.Partial
	if l.after != nil {
		mode = rawdata.FullSnapshot
	}
	x, err := l.Raw.Import(study, me, rawdata.ImportRequest{RequestID: l.id(), Origin: rawdata.Origin{Source: "store", CollectedAt: day(on), Window: rawdata.Period{Start: day("2025-01-01"), End: day(on), TZ: "UTC"}, Mode: mode, Previous: l.after},
		Targets: []rawdata.Target{{ExpectedPages: new(1), ReceivedPages: []int{1}}}}, list)
	must(l.t, err)
	columns, roles := map[string]rawdata.Field{}, rawdata.Roles{ID: "id", Text: "text"}
	head, _, _ := strings.Cut(files[0], "\n")
	for _, name := range strings.Split(head, ",") {
		if columns[name] = (rawdata.Field{Type: "text"}); name == "date" {
			columns[name], roles.EventAt = rawdata.Field{Type: "date", Format: "YYYY-MM-DD", TZ: "UTC"}, name
		}
	}
	o, err := l.Raw.Confirm(study, me, rawdata.FieldsRequest{RequestID: l.id(), Batch: x.Batch, Reading: rawdata.Reading{Columns: columns, Roles: roles}})
	must(l.t, err)
	m, err := l.Raw.SetMeaning(study, me, rawdata.MeaningRequest{RequestID: l.id(), Batch: o.Batch.Ref, Meaning: rawdata.Meaning{Unit: "一条记录", GeneratedBy: "合成程序", Population: "合成的人"}})
	must(l.t, err)
	return table{o.Batch.Ref, o.Fields.Ref, m.Ref}
}

func (l *lab) dataset(study refs.Study, joins []refs.Ref, of ...table) refs.Ref {
	l.t.Helper()
	q := rawdata.DatasetRequest{RequestID: l.id(), Joins: joins, Selection: rawdata.Selection{AsOf: time.Now().UTC().Add(time.Minute), CountBasis: rawdata.Latest, Deleted: "include"}}
	for _, x := range of {
		q.Batches, q.Schemas = append(q.Batches, x.batch), append(q.Schemas, x.fields)
	}
	o, err := l.Raw.CreateDataset(study, me, q)
	must(l.t, err)
	return o.Ref
}

func (l *lab) join(study refs.Study, left, right table) refs.Ref {
	l.t.Helper()
	side := func(x table) rawdata.Side {
		return rawdata.Side{Ref: x.batch, Schema: x.fields, RowMeaning: x.meaning, Keys: []string{"id"}}
	}
	o, err := l.Raw.CreateJoin(study, me, rawdata.JoinRequest{Head: library.Head{RequestID: l.id()}, JoinSpec: rawdata.JoinSpec{Left: side(left), Right: side(right), Cardinality: rawdata.OneOne, Unit: "id", Carry: []string{}}})
	must(l.t, err)
	return o.Ref
}

// rows are the captures of a batch, by the text that they show.
func (l *lab) rows(batch refs.Ref) map[string]refs.Ref {
	l.t.Helper()
	out := map[string]refs.Ref{}
	must(l.t, l.Raw.Read(batch.Study, func(r *rawdata.Reader) error {
		return r.Captures(batch, func(ref refs.Ref, c rawdata.Capture) error { out[c.Values["text"]] = ref; return nil })
	}))
	return out
}

// texts are the versions that a batch brought.
func (l *lab) texts(batch refs.Ref) map[string]refs.Ref {
	l.t.Helper()
	out := map[string]refs.Ref{}
	must(l.t, l.Raw.Read(batch.Study, func(r *rawdata.Reader) error {
		return r.Texts(batch, func(ref refs.Ref, x rawdata.Text) error { out[x.Text] = ref; return nil })
	}))
	return out
}

func (l *lab) article(id string, base int, text string) refs.Ref {
	l.t.Helper()
	return l.source(t01, id, base, text)
}

func (l *lab) source(study refs.Study, id string, base int, text string) refs.Ref {
	l.t.Helper()
	sha, err := l.lib.AddFile(study, me, []byte(text))
	must(l.t, err)
	o, err := l.lib.AddSource(study, me, library.SourceRequest{Head: library.Head{RequestID: l.id(), ID: id, BaseVersion: base}, Article: library.Article{Title: id, Edition: "published", File: library.File{SHA256: sha, Kind: "text"}}})
	must(l.t, err)
	return o.Ref
}

func (l *lab) quote(source refs.Ref, text string) refs.Ref {
	l.t.Helper()
	o, err := l.lib.AddPassage(t01, me, library.PassageRequest{Head: library.Head{RequestID: l.id()}, Excerpt: library.Excerpt{Source: source, Loc: library.Loc{Page: 1, Paragraph: 1}, Quote: text, Span: library.Span{0, len([]rune(text))}}})
	must(l.t, err)
	return o.Ref
}

// part is a file that a run is registered with.
type part struct{ path, role, text string }

const (
	program  = "echo open\necho x\necho stop\necho made > made.txt\n"
	declares = `{"schema":"ariadne.lineage/v1","study":{"id":"t01"},"synthetic":true}`
)

var usual = []part{{"calc.sh", "script", program}, {"base.lineage.json", "support", declares}, {"levers.json", "support", "{}"}}

// run archives a small program with these files.
func (l *lab) run(files ...part) string {
	l.t.Helper()
	dir := filepath.Join(l.dir, "study")
	list := []map[string]any{}
	for _, f := range files {
		must(l.t, os.MkdirAll(filepath.Dir(filepath.Join(dir, f.path)), 0700))
		must(l.t, os.WriteFile(filepath.Join(dir, f.path), []byte(f.text), 0600))
		list = append(list, map[string]any{"path": f.path, "role": f.role, "sha256": sum(f.text)})
	}
	old := l.old
	if old.path == "" {
		old = part{path: "old.txt", text: "before\n"}
	}
	must(l.t, os.WriteFile(filepath.Join(dir, old.path), []byte(old.text), 0600))
	step := map[string]any{"name": "core", "role": "original", "workdir": ".", "pipeline": [][]string{{"/bin/sh", "calc.sh"}}, "stdout": "out.txt", "outputs": []string{"made.txt"}, "timeout_seconds": 30}
	raw, err := json.Marshal(map[string]any{
		"schema": "ariadne.baseline/v1", "study": "合成", "synthetic": true, "confirmation": nil,
		"target": map[string]any{"label": "合成", "term": "坡度"}, "spec": map[string]any{"sample": "a", "model": "b", "parameters": "c"},
		"files": list, "env_probes": []any{map[string]any{"name": "tool", "argv": []string{"/bin/echo", "ready"}, "timeout_seconds": 30}}, "steps": []any{step},
		"extract": map[string]any{"block": map[string]any{"file": "out.txt", "start": "^open", "start_occurrence": 1, "end": "^stop", "require": []string{"x"}},
			"estimate": map[string]any{"occurrence": 1, "term_field": 4, "estimate_field": 5, "se_field": 6}, "n": map[string]any{"line": "^count", "occurrence": 1, "field": 4}, "fit": []any{}, "sample": nil},
		"tolerance": map[string]any{"estimate_abs": "0", "se_abs": "0", "block_abs": "0"},
		"reference": map[string]any{"kind": "output", "files": map[string]string{"out.txt": old.path}, "sample_file": nil, "spec": nil, "commands": map[string]any{}, "file_sha256": map[string]any{}, "env": map[string]any{}, "values": nil, "image": nil},
	})
	must(l.t, err)
	must(l.t, os.WriteFile(filepath.Join(dir, "m.json"), raw, 0600))
	line, _, err := baseline.Run(filepath.Join(dir, "m.json"), l.Runs)
	must(l.t, err)
	return strings.Fields(line)[1]
}

// derive makes an archived run one that was derived.
func (l *lab) derive(id string, d *baseline.Derivation) {
	l.t.Helper()
	l.rewrite(id, func(r *baseline.Record) { r.Derivation = d })
}

// rewrite changes the record of a run, and its receipt agrees.
func (l *lab) rewrite(id string, change func(*baseline.Record)) {
	l.t.Helper()
	name := filepath.Join(l.Runs, id, "run.json")
	raw, err := os.ReadFile(name)
	must(l.t, err)
	var r baseline.Record
	must(l.t, json.Unmarshal(raw, &r))
	change(&r)
	next, err := json.Marshal(r)
	must(l.t, err)
	must(l.t, os.Remove(name))
	must(l.t, os.WriteFile(name, next, 0600))
	scripts := map[string]string{}
	for _, f := range r.Files {
		if f.Role == "script" {
			scripts[f.Path] = f.SHA256
		}
	}
	ledger := filepath.Join(l.Runs, "RECEIPTS.jsonl")
	all, err := os.ReadFile(ledger)
	must(l.t, err)
	out := []byte{}
	for line := range bytes.Lines(all) {
		var x map[string]any
		if json.Unmarshal(line, &x) == nil && x["run_id"] == id {
			if x["run_json_sha256"] = sum(string(next)); r.Derivation != nil {
				x["scripts"] = scripts
			}
			if r.Simulated != nil {
				x["simulated"] = r.Simulated
			}
			line, err = json.Marshal(x)
			must(l.t, err)
			line = append(line, '\n')
		}
		out = append(out, line...)
	}
	must(l.t, os.WriteFile(ledger, out, 0600))
}

func (l *lab) of(id string) access.Run {
	l.t.Helper()
	x, err := l.Run(id)
	must(l.t, err)
	return x
}

// input finds a registered file of a run.
func input(x access.Run, name string) access.Input {
	i := slices.IndexFunc(x.Inputs, func(in access.Input) bool { return in.Path == "evidence/files/"+name })
	if i < 0 {
		return access.Input{}
	}
	return x.Inputs[i]
}

func digests(texts ...string) (out []string) {
	for _, s := range texts {
		out = append(out, sum(s))
	}
	return out
}
