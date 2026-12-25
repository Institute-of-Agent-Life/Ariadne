package measure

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

	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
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

// names expects an invalid field.
func names(t testing.TB, err error, field string) {
	t.Helper()
	if !errors.Is(err, refs.ErrInvalid) || !strings.HasSuffix(err.Error(), "："+field) {
		t.Fatalf("got %v, want %s", err, field)
	}
}
func text(t testing.TB, x any) string {
	t.Helper()
	b, err := json.Marshal(x)
	must(t, err)
	return string(b)
}
func equal(t testing.TB, got, want any) {
	t.Helper()
	if a, b := text(t, got), text(t, want); a != b {
		t.Fatalf("got  %s\nwant %s", a, b)
	}
}
func or(x *string) string {
	if x == nil {
		return "-"
	}
	return *x
}

func day(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

func example[T any](t testing.TB, name string) (out T) {
	t.Helper()
	b, err := os.ReadFile(examples + name)
	must(t, err)
	must(t, json.Unmarshal(b, &out))
	return out
}

// made stands in for the archive of runs.
type made struct {
	runs   []Run
	unread []string
	lost   error // of the whole archive
}

func (m *made) List(refs.Study) ([]Run, []string, error) {
	if m.lost != nil {
		return nil, nil, m.lost
	}
	return m.runs, list(m.unread), nil
}

// uses is a run that has read an export with its note.
func (m *made) uses(id string, x *Exported) refs.Ref { return m.reads(id, x.CSVSHA256, x.NoteSHA256) }

// reads is a run that has read some files.
func (m *made) reads(id string, digests ...string) refs.Ref {
	r := Run{Ref: refs.Ref{Study: study, Kind: "run", ID: id, SHA256: strings.Repeat("c", 64)}, Inputs: map[string]string{}, Outputs: []string{"out/table.txt"}, Manifest: json.RawMessage("{}")}
	for i, sha := range digests {
		r.Inputs[fmt.Sprintf("input-%d.csv", i)] = sha
	}
	m.runs = append(m.runs, r)
	return r.Ref
}

// lab works in one study. Several labs can share a workspace.
type lab struct {
	*Store
	t     testing.TB
	dir   string
	study refs.Study
	made  *made
	calls *int
	clock *time.Time        // of imports
	id    map[string]string // of an item, by the dataset and the last word of its record
}

func open(t testing.TB, dir string) *lab {
	t.Helper()
	root, err := os.OpenRoot(dir)
	must(t, err)
	t.Cleanup(func() { root.Close() })
	l := &lab{t: t, dir: dir, study: study, made: &made{}, calls: new(int), clock: new(day("2025-12-02")), id: map[string]string{}}
	j := &refs.Journal{Root: root}
	raw := &rawdata.Store{Journal: j, Now: func() time.Time { return *l.clock }}
	c := &coding.Store{Journal: j, Raw: raw}
	rules := &ruleset.Store{Journal: j, Coding: c}
	models := &causal.Store{Journal: j, Library: &library.Store{Journal: j}, Runs: causal.Archive{Archive: refs.Archive{Runs: dir, Trust: func(refs.Study, string, string) error { return refs.ErrNotFound }}}}
	l.Store = &Store{Journal: j, Raw: raw, Coding: c, Rules: rules, Causal: models, Runs: l.made}
	c.Rules, rules.Affected, models.Coding = rules, l.Store, l.Store
	j.External = refs.Registry{"capture": raw, "record": raw, "deletion": raw, "judgment_event": c}
	return l
}

func fresh(t testing.TB) *lab { return open(t, t.TempDir()) }

// at is a lab in another study of the same workspace.
func (l *lab) at(study refs.Study) *lab {
	x := *l
	x.study = study
	return &x
}

func (l *lab) next() string {
	*l.calls++
	return fmt.Sprintf("r-%d", *l.calls)
}

func (l *lab) head(id string, base int) library.Head {
	return library.Head{RequestID: l.next(), ID: id, BaseVersion: base}
}

func uploaded(table string) rawdata.Upload {
	return rawdata.Upload{Name: "all.csv", Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(table)), nil }}
}

// enter imports a table that was collected on a day about the time from another.
func (l *lab) enter(source, from, on, table string) (batch, schema refs.Ref) {
	l.t.Helper()
	return l.entered(source, from, on, table, reading(table))
}

func (l *lab) entered(source, from, on, table string, as rawdata.Reading) (batch, schema refs.Ref) {
	l.t.Helper()
	q := rawdata.ImportRequest{RequestID: l.next(), Origin: rawdata.Origin{Source: source, CollectedAt: day(on), Mode: rawdata.FullSnapshot,
		Window: rawdata.Period{Start: day(from), End: day(on), TZ: "UTC"}}, Targets: []rawdata.Target{{ExpectedPages: new(1), ReceivedPages: []int{1}}}}
	x, err := l.Raw.Import(l.study, me, q, []rawdata.Upload{uploaded(table)})
	must(l.t, err)
	c, err := l.Raw.Confirm(l.study, me, rawdata.FieldsRequest{RequestID: l.next(), Batch: x.Batch, Reading: as})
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
		case "date", "happened":
			f = rawdata.Field{Type: "date", Format: "YYYY-MM-DD", TZ: "UTC"}
			if c == "date" {
				r.Roles.EventAt = c
			}
		case "account":
			r.Roles.Account = c
		case "app":
			r.Roles.AppVersion = c
		}
		r.Columns[c] = f
	}
	return r
}

func (l *lab) pick(basis string, batches, schemas []refs.Ref) refs.Ref {
	l.t.Helper()
	o, err := l.Raw.CreateDataset(l.study, me, rawdata.DatasetRequest{RequestID: l.next(), Selection: rawdata.Selection{
		Batches: batches, Schemas: schemas, AsOf: day("2025-12-31"), CountBasis: basis, Deleted: "exclude"}})
	must(l.t, err)
	l.learn(o.Ref)
	return o.Ref
}

// data makes a dataset of a table from a source of its own.
func (l *lab) data(table string) refs.Ref {
	l.t.Helper()
	b, s := l.enter("store"+l.next(), "2025-01-01", "2025-12-01", table)
	return l.pick(rawdata.PerCapture, []refs.Ref{b}, []refs.Ref{s})
}

// learn finds the items of a dataset by the ids of their rows, or by their text if
// they have none.
func (l *lab) learn(dataset refs.Ref) {
	l.t.Helper()
	l.read(func(r *Reader) error {
		f, err := r.Frame(dataset)
		if err != nil {
			return err
		}
		for _, x := range f.Items {
			name := x.Record[strings.LastIndex(x.Record, ":")+1:]
			if strings.HasPrefix(x.Record, "tmp:") {
				name = x.Text
			}
			l.id[dataset.ID+" "+name] = x.ID
		}
		return nil
	})
}

func (l *lab) items(dataset refs.Ref, names ...string) []string {
	l.t.Helper()
	out := []string{}
	for _, n := range names {
		id := l.id[dataset.ID+" "+n]
		if id == "" {
			l.t.Fatal("no item", n)
		}
		out = append(out, id)
	}
	return out
}

// short turns ids back into names, in order.
func (l *lab) short(dataset refs.Ref, items ...string) string {
	out := []string{}
	for name, id := range l.id {
		if n, ok := strings.CutPrefix(name, dataset.ID+" "); ok && slices.Contains(items, id) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func (l *lab) read(fn func(*Reader) error) {
	l.t.Helper()
	must(l.t, l.Read(l.study, fn))
}

func (l *lab) item(dataset refs.Ref, name string) (x *coding.Item) {
	l.t.Helper()
	l.read(func(r *Reader) error {
		f, err := r.Frame(dataset)
		if err == nil {
			x, err = f.Item(l.items(dataset, name)[0])
		}
		return err
	})
	return x
}

func (l *lab) state(dataset, definition refs.Ref, name string) (x coding.State) {
	l.t.Helper()
	l.read(func(r *Reader) error {
		g, err := r.Log(dataset)
		if err == nil {
			if s := g.State(l.items(dataset, name)[0], definition); s != nil {
				x = *s
			}
		}
		return err
	})
	return x
}

func (l *lab) last(dataset refs.Ref) (n int) {
	l.t.Helper()
	l.read(func(r *Reader) error {
		g, err := r.Log(dataset)
		if err == nil {
			n = g.Last
		}
		return err
	})
	return n
}

// tone is a definition without roles.
func tone(labels ...string) coding.Meaning {
	m := coding.Meaning{Statement: "被迫补救"}
	for _, x := range labels {
		m.Labels = append(m.Labels, coding.Label{ID: x, Role: coding.Topic})
	}
	return m
}

func (l *lab) define(id string, base int, m coding.Meaning) refs.Ref {
	l.t.Helper()
	o, err := l.Coding.SaveDefinition(l.study, me, coding.DefinitionRequest{Head: l.head(id, base), Meaning: m})
	must(l.t, err)
	return o.Ref
}

func (l *lab) says(dataset refs.Ref, name string, labels ...string) coding.Labels {
	x, out := l.item(dataset, name), coding.Labels{}
	for _, label := range labels {
		out = append(out, coding.LabelClaim{Label: label, Count: 1, Spans: []coding.Evidence{{Span: library.Span{0, len([]rune(x.Text))}, Quote: x.Text}}})
	}
	return out
}

// unsure is the label of what nobody can tell.
const unsure = "?"

// judge gives labels to one item on its present state.
func (l *lab) judge(dataset refs.Ref, set *refs.Ref, definition refs.Ref, name string, labels ...string) refs.Ref {
	l.t.Helper()
	a := coding.Action{Type: coding.JudgedEvent, Item: l.items(dataset, name)[0], Prev: l.state(dataset, definition, name).Seq, Reason: "因为 " + name}
	if slices.Equal(labels, []string{unsure}) {
		a.UndeterminedReason = "看不出"
	} else {
		a.Labels = l.says(dataset, name, labels...)
	}
	list, err := l.Coding.Judge(l.study, me, coding.JudgeRequest{RequestID: l.next(), Dataset: dataset, Set: set, Definition: definition, Actions: []coding.Action{a}})
	must(l.t, err)
	return l.event(list[0].ID)
}

func (l *lab) event(id string) (ref refs.Ref) {
	l.t.Helper()
	l.read(func(r *Reader) (err error) { ref, err = r.Event(id); return err })
	return ref
}

// labelled judges items as "name:label name:?".
func (l *lab) labelled(dataset, definition refs.Ref, all string) {
	l.t.Helper()
	for _, x := range strings.Fields(all) {
		name, label, _ := strings.Cut(x, ":")
		l.judge(dataset, nil, definition, name, label)
	}
}

var judged = []Source{{Kind: Judged}}

// snap freezes what is judged outside of any set.
func (l *lab) snap(dataset refs.Ref, definitions ...refs.Ref) refs.Ref {
	l.t.Helper()
	return l.snapped("", 0, dataset, definitions...)
}

func (l *lab) snapped(id string, base int, dataset refs.Ref, definitions ...refs.Ref) refs.Ref {
	l.t.Helper()
	q := CodingRequest{Head: l.head(id, base), Dataset: dataset, LastSeq: l.last(dataset)}
	for _, d := range definitions {
		q.Layers = append(q.Layers, LayerRequest{Definition: d, Sources: judged})
	}
	o, err := l.SaveCoding(l.study, me, q)
	must(l.t, err)
	return o.Ref
}

func (l *lab) counting(c Counting) refs.Ref {
	l.t.Helper()
	if c.Unit == "" {
		c.Unit = PerRecord
	}
	if c.Per == "" {
		c.Per = Whole
	}
	o, err := l.SaveDenominator(l.study, me, DenominatorRequest{l.head("", 0), c})
	must(l.t, err)
	return o.Ref
}

func (l *lab) policy(h Handling) refs.Ref {
	l.t.Helper()
	o, err := l.SavePolicy(l.study, me, PolicyRequest{l.head("", 0), h})
	must(l.t, err)
	return o.Ref
}

// renamed pairs each label with what it is afterwards.
func renamed(pairs ...string) (out []ruleset.Renamed) {
	for x := range slices.Chunk(pairs, 2) {
		out = append(out, ruleset.Renamed{From: x[0], To: x[1]})
	}
	return out
}

// share is the share of one label.
func share(label string) Score {
	return Score{Direction: "+", Weights: []Weight{{label, "1"}}, Aggregate: Share, Missing: Leave}
}

func (l *lab) measure(id string, base int, x Spec) refs.Ref {
	l.t.Helper()
	o, err := l.SaveMeasurement(l.study, me, MeasurementRequest{l.head(id, base), x})
	must(l.t, err)
	return o.Ref
}

func (l *lab) computed(m refs.Ref) *Result {
	l.t.Helper()
	r, err := l.Compute(l.study, me, m)
	must(l.t, err)
	return r
}

func (r *Result) row(t testing.TB, unit string) *Row {
	t.Helper()
	for i := range r.Rows {
		if r.Rows[i].Unit == unit {
			return &r.Rows[i]
		}
	}
	t.Fatal("no unit", unit)
	return nil
}

// brief is a row in one line: numerator, denominator, undetermined, share, score and
// why there is none.
func brief(r *Row) string {
	return strings.Join(append([]string{r.Numerator, fmt.Sprint(r.Denominator), fmt.Sprint(r.Undetermined), or(r.Share), or(r.Score)}, r.Reasons...), " ")
}

// with picks the items of a row that a condition holds for.
func (l *lab) with(dataset refs.Ref, r *Row, fn func(Entry) bool) string {
	out := []string{}
	for _, e := range r.Entries {
		if fn(e) {
			out = append(out, ids(e.Items)...)
		}
	}
	return l.short(dataset, out...)
}

func ids(list []Member) (out []string) {
	for _, m := range list {
		out = append(out, m.Item)
	}
	return out
}

// aside picks the items of a row that speak for nothing that is counted.
func (l *lab) aside(dataset refs.Ref, r *Row, reason string) string {
	out := []string{}
	for _, m := range r.NoObject {
		if m.Status == coding.Excluded && m.Reason == reason {
			out = append(out, m.Item)
		}
	}
	return l.short(dataset, out...)
}

// said is what a row says of one item.
func (l *lab) said(dataset refs.Ref, r *Row, name string) ItemState {
	l.t.Helper()
	id := l.items(dataset, name)[0]
	for _, e := range r.Entries {
		for _, m := range e.Items {
			if m.Item == id {
				return m.ItemState
			}
		}
	}
	l.t.Fatal("nothing about", name)
	return ItemState{}
}

func positive(e Entry) bool { return e.Value != nil && *e.Value != "0" }

// answers says yes to some of the questions about two texts and no to all others.
func answers(yes ...string) coding.Answers {
	a := func(q string) coding.Answer {
		if slices.Contains(yes, q) {
			return coding.Answer{Value: "yes", Basis: "原文"}
		}
		return coding.Answer{Value: "no", Basis: "原文"}
	}
	return coding.Answers{DuplicateCapture: a("duplicate_capture"), SameAccount: a("same_account"), SameEvent: a("same_event"),
		SamePhenomenon: a("same_phenomenon"), OriginalSpeaker: a("original_speaker"), TextSource: a("text_source")}
}

// compared judges whether some texts are one.
func (l *lab) compared(dataset refs.Ref, a coding.Answers, items ...string) refs.Ref {
	l.t.Helper()
	q := coding.IdentityJudgmentRequest{Head: l.head("", 0)}
	q.Answers, q.DecisionReason = a, "逐字比较"
	for _, item := range items {
		x := l.item(dataset, item)
		q.Items = append(q.Items, rawdata.Quote{Record: l.record(dataset, item), Span: library.Span{0, len([]rune(x.Text))}, Quote: x.Text})
	}
	o, err := l.Coding.JudgeIdentity(l.study, me, q)
	must(l.t, err)
	return o.Ref
}

func (l *lab) record(dataset refs.Ref, item string) (ref refs.Ref) {
	l.t.Helper()
	at := l.item(dataset, item).Capture
	must(l.t, l.Raw.Read(l.study, func(r *rawdata.Reader) error {
		c, err := r.Capture(at)
		if err == nil {
			ref, _, err = r.Text(c)
		}
		return err
	}))
	return ref
}

// issue says that some words of a comment are about a topic of their own.
func (l *lab) issue(dataset refs.Ref, item, quote string, from int) refs.Ref {
	l.t.Helper()
	ref := l.record(dataset, item)
	o, err := l.Raw.SaveIssue(l.study, me, rawdata.IssueRequest{Head: l.head("", 0), Topic: quote, States: []rawdata.Said{{Record: ref, State: rawdata.New,
		Quote: &rawdata.Quote{Record: ref, Span: library.Span{from, from + len([]rune(quote))}, Quote: quote}}}})
	must(l.t, err)
	return o.Ref
}

// grouped decides about items that may be one. The first of them stands for a
// merged group.
func (l *lab) grouped(dataset refs.Ref, decision string, items ...string) *refs.Ref {
	l.t.Helper()
	g := coding.IdentityGroup{Members: l.items(dataset, items...), Decision: decision}
	if decision == coding.Merge {
		g.Representative, g.Judgments = &l.items(dataset, items[0])[0], []refs.Ref{l.compared(dataset, answers("duplicate_capture"), items...)}
	}
	o, err := l.Coding.SaveIdentity(l.study, me, coding.IdentityRequest{Head: l.head("", 0), Dataset: dataset, Groups: []coding.IdentityGroup{g}})
	must(l.t, err)
	return &o.Ref
}

// tree reads every stored file but the locks and the intents.
func tree(t testing.TB, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	must(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(p, ".lock") {
			return err
		}
		name, err := filepath.Rel(dir, p)
		if err != nil || strings.HasPrefix(name, "intents/") || strings.HasPrefix(filepath.Base(name), "._") {
			return err
		}
		b, err := os.ReadFile(p)
		out[name] = string(b)
		return err
	}))
	return out
}

// unchanged expects that every file of an earlier time is still there as it was. Logs
// may have become longer.
func unchanged(t testing.TB, was, now map[string]string) {
	t.Helper()
	for name, b := range was {
		if now[name] != b && !(strings.HasSuffix(name, ".jsonl") && strings.HasPrefix(now[name], b)) {
			t.Fatal("changed", name)
		}
	}
}

// measurementOf is what a stored measurement is made of.
func (l *lab) measurementOf(m refs.Ref) Spec {
	l.t.Helper()
	x, err := l.measurement(l.study, m)
	must(l.t, err)
	return x.Spec
}
