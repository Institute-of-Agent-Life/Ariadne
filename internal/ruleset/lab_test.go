package ruleset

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

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const examples = "../../examples/p11-coding/"

var (
	jia = refs.Study{ID: "jia", Synthetic: true}
	yi  = refs.Study{ID: "yi", Synthetic: true}
	me  = refs.Researcher()
	bot = refs.Assistant("job-1", "seat-1")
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

// refusedFor expects the reasons of a refusal.
func refusedFor(t testing.TB, err error, reasons ...string) {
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

// made stands in for the package that measures.
type made struct {
	list, unread []Use
	from         []refs.Ref
	err          error
}

func (m *made) Affected(_ refs.Study, from []refs.Ref) (uses, unread []Use, err error) {
	m.from = from
	return m.list, m.unread, m.err
}

// lab works in one study. Several labs can share a workspace.
type lab struct {
	*Store
	t     testing.TB
	dir   string
	study refs.Study
	calls *int
	made  *made
	id    map[string]string // of an item, by the dataset and the last word of its record
}

func open(t testing.TB, dir string) *lab {
	t.Helper()
	root, err := os.OpenRoot(dir)
	must(t, err)
	t.Cleanup(func() { root.Close() })
	j := &refs.Journal{Root: root}
	raw := &rawdata.Store{Journal: j}
	c := &coding.Store{Journal: j, Raw: raw}
	j.External = refs.Registry{"capture": raw, "record": raw, "deletion": raw, "judgment_event": c}
	l := &lab{t: t, dir: dir, study: jia, calls: new(int), made: &made{}, id: map[string]string{}}
	l.Store = &Store{Journal: j, Coding: c, Affected: l.made}
	c.Rules = l.Store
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

// data makes a dataset of a table from a source of its own. The columns are read
// by their names.
func (l *lab) data(table string) refs.Ref {
	l.t.Helper()
	return l.from("store"+l.next(), table)
}

func (l *lab) from(source, table string) refs.Ref {
	l.t.Helper()
	q := rawdata.ImportRequest{RequestID: l.next(), Origin: rawdata.Origin{Source: source, CollectedAt: day("2025-12-01").Add(time.Duration(*l.calls%1000) * time.Second), Mode: rawdata.FullSnapshot,
		Window: rawdata.Period{Start: day("2025-01-01"), End: day("2025-12-01"), TZ: "UTC"}}, Targets: []rawdata.Target{{ExpectedPages: new(1), ReceivedPages: []int{1}}}}
	x, err := l.Coding.Raw.Import(l.study, me, q, []rawdata.Upload{{Name: "all.csv", Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(table)), nil }}})
	must(l.t, err)
	c, err := l.Coding.Raw.Confirm(l.study, me, rawdata.FieldsRequest{RequestID: l.next(), Batch: x.Batch, Reading: reading(table)})
	must(l.t, err)
	o, err := l.Coding.Raw.CreateDataset(l.study, me, rawdata.DatasetRequest{RequestID: l.next(), Selection: rawdata.Selection{
		Batches: []refs.Ref{c.Batch.Ref}, Schemas: []refs.Ref{c.Fields.Ref}, AsOf: time.Now().Add(time.Hour), CountBasis: rawdata.PerCapture, Deleted: "exclude"}})
	must(l.t, err)
	l.learn(o.Ref)
	return o.Ref
}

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
		case "app":
			r.Roles.AppVersion = c
		}
		r.Columns[c] = f
	}
	return r
}

// learn finds the items of a dataset by the ids of their rows. Of several captures
// of a row the later ones have a number after them.
func (l *lab) learn(dataset refs.Ref) {
	l.t.Helper()
	l.read(func(r *Reader) error {
		f, err := r.Frame(dataset)
		if err != nil {
			return err
		}
		seen := map[string]int{}
		for _, x := range f.Items {
			name := x.Record[strings.LastIndex(x.Record, ":")+1:]
			if seen[name]++; seen[name] > 1 {
				name = fmt.Sprint(name, seen[name])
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

func (l *lab) read(fn func(*Reader) error, beside ...refs.Study) {
	l.t.Helper()
	must(l.t, l.Read(l.study, beside, fn))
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

// tone is a definition without roles.
func tone() coding.Meaning {
	return coding.Meaning{Labels: []coding.Label{{ID: "negative", Role: coding.Topic}, {ID: "positive", Role: coding.Topic}, {ID: "slow", Role: coding.Topic}, {ID: "crash", Role: coding.Topic}},
		Statement: "语气", Constraints: []coding.Constraint{{Kind: "exclusive", Labels: []string{"negative", "positive"}}}}
}

func (l *lab) define(m coding.Meaning) refs.Ref {
	l.t.Helper()
	o, err := l.Coding.SaveDefinition(l.study, me, coding.DefinitionRequest{Head: l.head("", 0), Meaning: m})
	must(l.t, err)
	return o.Ref
}

func (l *lab) act(dataset, definition refs.Ref, kind, name, reason string, labels ...string) coding.Event {
	l.t.Helper()
	a := coding.Action{Type: kind, Item: l.items(dataset, name)[0], Prev: l.state(dataset, definition, name).Seq, Reason: reason}
	if kind == coding.JudgedEvent {
		a.Labels = l.says(dataset, name, labels...)
	}
	list, err := l.Coding.Judge(l.study, me, coding.JudgeRequest{RequestID: l.next(), Dataset: dataset, Definition: definition, Actions: []coding.Action{a}})
	must(l.t, err)
	return list[0]
}

func (l *lab) judge(dataset, definition refs.Ref, name string, labels ...string) refs.Ref {
	l.t.Helper()
	e := l.act(dataset, definition, coding.JudgedEvent, name, "因为 "+name, labels...)
	var ref refs.Ref
	l.read(func(r *Reader) (err error) { ref, err = r.Event(e.ID); return err })
	return ref
}

func (l *lab) says(dataset refs.Ref, name string, labels ...string) coding.Labels {
	x, out := l.item(dataset, name), coding.Labels{}
	for _, label := range labels {
		out = append(out, coding.LabelClaim{Label: label, Count: 1, Spans: []coding.Evidence{{Span: library.Span{0, len([]rune(x.Text))}, Quote: x.Text}}})
	}
	return out
}

// sealed closes a check set of just these cases.
func (l *lab) sealed(dataset refs.Ref, names ...string) refs.Ref {
	l.t.Helper()
	o, err := l.Coding.SaveSet(l.study, me, coding.SetRequest{Head: l.head("", 0), Role: coding.Check, Dataset: dataset,
		Selection: coding.Selection{Time: coding.TimeRule{Rule: "none", Reason: "同期"}, Purposive: l.items(dataset, names...)}})
	must(l.t, err)
	o, err = l.Coding.SealSet(l.study, me, coding.Named{RequestID: l.next(), Set: o.Ref.ID, SetSHA256: o.Ref.SHA256})
	must(l.t, err)
	return o.Ref
}

func (l *lab) opened(set refs.Ref) refs.Ref {
	l.t.Helper()
	v, err := l.Coding.OpenSet(l.study, me, coding.Named{RequestID: l.next(), Set: set.ID, SetSHA256: set.SHA256})
	must(l.t, err)
	return v.Ref
}

// templates looks for the templates of a dataset.
func (l *lab) templates(dataset refs.Ref) refs.Ref {
	l.t.Helper()
	return l.searched(dataset, 0)
}

// searched looks for those that at least so many accounts have.
func (l *lab) searched(dataset refs.Ref, accounts int) refs.Ref {
	l.t.Helper()
	o, err := l.Coding.Raw.SaveTemplates(l.study, me, rawdata.TemplatesRequest{Head: l.head("", 0), Dataset: dataset, Accounts: accounts})
	must(l.t, err)
	return o.Ref
}

// events lists what the log of a dataset has of one type, in its order.
func (l *lab) events(dataset refs.Ref, kind string) (out []coding.Event) {
	l.t.Helper()
	l.read(func(r *Reader) error {
		g, err := r.Log(dataset)
		for _, e := range g.Events {
			if e.Type == kind {
				out = append(out, e)
			}
		}
		return err
	})
	return out
}

// noted names the items about which the log says that somebody saw what a rule makes
// of them.
func (l *lab) noted(dataset refs.Ref) string {
	l.t.Helper()
	items := []string{}
	for _, e := range l.events(dataset, coding.SeenEvent) {
		items = append(items, e.Item)
	}
	return l.short(dataset, items...)
}

// mentioned names the items of which some answers, or refusals, have the ids.
func (l *lab) mentioned(dataset refs.Ref, said ...any) string {
	l.t.Helper()
	text := ""
	for _, x := range said {
		b, err := json.Marshal(x)
		must(l.t, err)
		if text += string(b); x != nil {
			if err, ok := x.(error); ok {
				text += err.Error()
			}
		}
	}
	items := []string{}
	for name, id := range l.id {
		if strings.HasPrefix(name, dataset.ID+" ") && strings.Contains(text, id) {
			items = append(items, id)
		}
	}
	return l.short(dataset, items...)
}

// seenOf lists by the place of a ruleset in a list what is noted of it, as "A" and
// the name of the item for the first one.
func (l *lab) seenOf(dataset refs.Ref, sets ...refs.Ref) string {
	l.t.Helper()
	out := []string{}
	for _, e := range l.events(dataset, coding.SeenEvent) {
		var x coding.Seen
		must(l.t, json.Unmarshal(e.Body, &x))
		i := slices.Index(sets, x.Suggestion)
		if i < 0 {
			l.t.Fatal("noted of something else", x.Suggestion)
		}
		out = append(out, string(rune('A'+i))+":"+l.short(dataset, e.Item))
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// computed is the digest of a preview that nobody was shown.
func (l *lab) computed(q Question) (sha string) {
	l.t.Helper()
	receipts, err := l.receipts(q.Jobs)
	must(l.t, err)
	l.read(func(r *Reader) error {
		p, err := r.preview(q, receipts)
		if err == nil {
			sha = p.SHA256
		}
		return err
	}, q.Ruleset.Study)
	return sha
}

func (l *lab) used() (out []refs.Ref, err error) {
	err = l.Read(l.study, nil, func(r *Reader) (err error) { out, err = l.Used(r.Published()); return err })
	return out, err
}

func whichever(Stored) bool { return true }

// seals says anew how a log ends, as if it had always been what it is now.
func (l *lab) seals(kind, id string) {
	l.t.Helper()
	_, err := l.submit(l.study, me, l.next(), "test", nil, nil, func(r *Reader, tx *refs.Tx) error { return r.seal(tx, kind, id) })
	must(l.t, err)
}

func words(list ...string) Expr { return Expr{ContainsAny: list} }
func not(e Expr) Expr           { return Expr{Not: &e} }
func field(name string, in ...string) Expr {
	return Expr{Field: name, In: in}
}

// wording is a rule that gives labels where a condition holds.
func wording(definition refs.Ref, e Expr, labels ...string) Wording {
	w := Wording{Text: "写到这些词的评论", Expr: e, Definition: definition}
	for _, label := range labels {
		w.Assign = append(w.Assign, Assign{Label: label})
	}
	return w
}

func (l *lab) rule(w Wording) refs.Ref {
	l.t.Helper()
	o, err := l.SaveRule(l.study, me, RuleRequest{Head: l.head("", 0), Wording: w})
	must(l.t, err)
	return o.Ref
}

// gives is a step with a rule of its own.
func (l *lab) gives(definition refs.Ref, e Expr, labels ...string) Step {
	l.t.Helper()
	return labelling(l.rule(wording(definition, e, labels...)))
}

func labelling(rule refs.Ref) Step { return Step{ID: "label-" + rule.ID, Op: Label, Rule: &rule} }
func drops(e Expr) Step {
	return Step{ID: "drop-" + digest(e)[:8], Op: Filter, Expr: &e, OnTrue: "drop", Reason: "不算数"}
}
func merges(by, order string, fields ...string) Step {
	return Step{ID: "same-" + strings.Join(fields, "-"), Op: Dedupe, Same: &Same{Fields: fields}, Representative: &Representative{by, order}}
}

func (l *lab) set(definition refs.Ref, steps ...Step) refs.Ref {
	l.t.Helper()
	return l.scoped(definition, Scope{}, steps...)
}

func (l *lab) scoped(definition refs.Ref, scope Scope, steps ...Step) refs.Ref {
	l.t.Helper()
	o, err := l.SaveRuleset(l.study, me, RulesetRequest{Head: l.head("", 0), Plan: Plan{definition, scope, steps}})
	must(l.t, err)
	return o.Ref
}

// asks is a question about a whole ruleset.
func asks(ruleset, dataset refs.Ref) Question {
	return Question{Ruleset: ruleset, Dataset: dataset, Accept: Accept{Rule: true}}
}

func (l *lab) preview(q Question) *Preview {
	l.t.Helper()
	p, err := l.Preview(l.study, me, q)
	must(l.t, err)
	return p
}

func (l *lab) confirm(q Question) (Decision, error) {
	l.t.Helper()
	return l.Approve(l.study, me, ApproveRequest{l.next(), q, l.preview(q).SHA256, ""})
}

func (l *lab) approves(q Question) {
	l.t.Helper()
	d, err := l.confirm(q)
	must(l.t, err)
	if d.Effect == nil {
		l.t.Fatal("no effect", d)
	}
}

func (l *lab) runs(ruleset, dataset refs.Ref) (Batch, error) {
	return l.Run(l.study, me, RunRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: dataset})
}

func (l *lab) ran(ruleset, dataset refs.Ref) Batch {
	l.t.Helper()
	b, err := l.runs(ruleset, dataset)
	must(l.t, err)
	return b
}

// places runs a ruleset in memory and tells where each item ended.
func (l *lab) places(q Question) map[string]Place {
	l.t.Helper()
	out := map[string]Place{}
	l.read(func(r *Reader) error {
		m, err := r.machine(q.Ruleset, q.Dataset, setup{q.Templates, q.Mapping, []Scope{q.Scope}, nil})
		if err != nil {
			return err
		}
		x, sum := m.run(m.set.Steps), 0
		for _, n := range x.Counts {
			sum += n
		}
		if len(x.Counts) != 8 || sum != len(m.frame.Items) || len(x.Items) != sum {
			l.t.Fatal("not every item has one place", x.Counts)
		}
		for _, p := range x.Items {
			out[l.short(q.Dataset, p.Item)] = p
		}
		return nil
	}, q.Ruleset.Study)
	return out
}

func ended(places map[string]Place) map[string]string {
	out := map[string]string{}
	for name, p := range places {
		out[name] = p.Destination
	}
	return out
}

// ends expects where the items of a dataset end, as "name:destination ...".
func (l *lab) ends(q Question, want string) map[string]Place {
	l.t.Helper()
	got := l.places(q)
	list := []string{}
	for _, name := range slices.Sorted(maps.Keys(got)) {
		list = append(list, name+":"+got[name].Destination)
	}
	if s := strings.Join(list, " "); s != want {
		l.t.Fatalf("got  %s\nwant %s", s, want)
	}
	return got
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
