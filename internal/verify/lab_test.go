package verify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/clock"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	study = refs.Study{ID: "speed", Synthetic: true}
	me    = refs.Researcher()
	bot   = refs.Assistant("job-1", "seat-1")
	start = time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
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
func refused(t testing.TB, err error, reasons ...string) {
	t.Helper()
	var r *design.Refused
	if !errors.As(err, &r) || !slices.Equal(r.Reasons, reasons) {
		t.Fatalf("got %v, want %v", err, reasons)
	}
}
func equal(t testing.TB, got, want any) {
	t.Helper()
	a, err := refs.Canonical(got)
	must(t, err)
	b, err := refs.Canonical(want)
	must(t, err)
	if string(a) != string(b) {
		t.Fatalf("got  %s\nwant %s", a, b)
	}
}
func ptr[T any](x T) *T { return &x }

// lab is a workspace in which the test plays every other package.
type lab struct {
	*Store
	t       testing.TB
	time    time.Time
	doubt   bool // the clock is not to be trusted
	calls   int
	objects map[refs.Ref]string
	data    map[string]map[string]string // the files of each source
	opened  int                          // how often a source was read
	logs    map[string]*book
	rounds  map[string]*Round
	sealed  map[string]string
	origins map[string][]refs.Ref
	drafts  map[string]bool
	verdict map[string]design.SimSummary
	jobs    map[string]*Facts
	reports map[string]Report
	shared  []Shared
	wrong   *Inputs // what jobs are given in place of what was locked
}

func (l *lab) Effective() (clock.Reading, error) {
	return clock.Reading{Wall: l.time, At: l.time, Trusted: !l.doubt}, nil
}

func (l *lab) Resolve(r refs.Ref) (refs.Object, error) {
	content, ok := l.objects[r]
	if !ok {
		return refs.Object{}, refs.ErrNotFound
	}
	return refs.Object{Ref: r, Content: json.RawMessage(content)}, nil
}

func (l *lab) Open(source refs.Ref) ([]Material, error) {
	l.opened++
	out := []Material{}
	files := l.data[source.ID]
	names := []string{}
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		out = append(out, Material{name, !strings.HasSuffix(name, ".csv"), func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(files[name])), nil }})
	}
	return out, nil
}

// book is a log of another package.
type book struct {
	name  string
	lines []Record
	fails error
}

func (b *book) Name(s refs.Study) string { return b.name + "/" + s.Dir() }
func (b *book) Read(s refs.Study) ([]Record, error) {
	if s != study {
		return nil, nil
	}
	return b.lines, b.fails
}

func (l *lab) Round(_ *refs.View, r refs.Ref) (Round, error) {
	if x := l.rounds[r.ID]; x != nil {
		return *x, nil
	}
	return Round{}, refs.ErrNotFound
}
func (l *lab) Sealed(_ *refs.View, _ Identity, r refs.Ref) (string, error) {
	return l.sealed[r.ID], nil
}
func (l *lab) Of(_ *refs.View, r refs.Ref) ([]refs.Ref, error) { return l.origins[r.ID], nil }
func (l *lab) Draft(_ *refs.View, r refs.Ref) (bool, error)    { return l.drafts[r.ID], nil }
func (l *lab) Report(_ refs.Study, run string) (Report, error) { return l.reports[run], nil }
func (l *lab) List(refs.Ref) ([]Shared, error)                 { return l.shared, nil }
func (l *lab) Facts(job string) (Facts, error) {
	switch f, ok := l.jobs[job]; {
	case f != nil:
		return *f, nil
	case ok: // nobody can read it
		return Facts{}, os.ErrPermission
	}
	return Facts{Started: Absent, Process: Absent}, nil
}

// simulations stands for the package that keeps their results.
type simulations struct{ l *lab }

func (s simulations) Get(r refs.Ref) (design.SimSummary, error) {
	x, ok := s.l.verdict[r.ID]
	if !ok {
		return x, design.ErrNoSimulation
	}
	return x, nil
}

func (s simulations) At(_ *design.Reader, r refs.Ref) (design.SimSummary, error) { return s.Get(r) }

func fresh(t testing.TB) *lab {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	must(t, err)
	t.Cleanup(func() { root.Close() })
	l := &lab{t: t, time: start, objects: map[refs.Ref]string{}, data: map[string]map[string]string{}, logs: map[string]*book{},
		rounds: map[string]*Round{}, sealed: map[string]string{}, origins: map[string][]refs.Ref{}, drafts: map[string]bool{},
		verdict: map[string]design.SimSummary{}, jobs: map[string]*Facts{}, reports: map[string]Report{}}
	l.Store = l.store(root)
	return l
}

// store opens the workspace anew, as another process would.
func (l *lab) store(root *os.Root) *Store {
	known := refs.Registry{}
	for _, kind := range []string{"hypothesis", "run", "round", "ruleset", "simulation_result", "evidence"} {
		known[kind] = l
	}
	d := &design.Store{Journal: &refs.Journal{Root: root, External: known}, Simulated: simulations{l}}
	views, activity := l.logs["views"], l.logs["activity"]
	if views == nil {
		views, activity = &book{name: "views"}, &book{name: "activity"}
		l.logs["views"], l.logs["activity"] = views, activity
	}
	s := &Store{Design: d, Clock: l, Sources: l, Logs: []Log{views, activity}, Rounds: l, Seals: l, Origins: l, Rules: l, Work: l, Reports: l,
		Materials: l, Rand: rand.NewChaCha8([32]byte{1})}
	d.Seen = s
	return s
}

func (l *lab) id() string { l.calls++; return fmt.Sprintf("r%d", l.calls) }

func (l *lab) pass(d time.Duration) { l.time = l.time.Add(d) }

// give makes an object of another package.
func (l *lab) give(kind, id string, content any) refs.Ref {
	l.t.Helper()
	if kind == "dataset" {
		return l.keep(kind, id, 0, content)
	}
	b, err := json.Marshal(content)
	must(l.t, err)
	version := 1
	if slices.Contains([]string{"run", "round", "simulation_result"}, kind) {
		version = 0
	}
	r := refs.Ref{Study: study, Kind: kind, ID: id, Version: version, SHA256: fs.Hash(b)}
	l.objects[r] = string(b)
	return r
}

// keep puts an object into the journal as its own package would.
func (l *lab) keep(kind, id string, base int, content any) refs.Ref {
	l.t.Helper()
	r, err := l.journal().Write(refs.Request{Study: study, ID: l.id(), Op: "put", Body: id, By: me, Locks: every},
		func(tx *refs.Tx) error { _, err := tx.Put(kind, id, base, content); return err })
	must(l.t, err)
	return r.Outputs[0].Ref
}

func (l *lab) analysis(id, outcome, term string, rules ...refs.Ref) refs.Ref {
	a := design.Analysis{Schema: "ariadne.analysis/v1", Measures: []refs.Ref{}, Exclusions: rules, Decl: json.RawMessage(`{}`),
		Primary:     design.Comparison{Outcome: outcome, Contrast: design.Contrast{Term: term}, Test: "difference", Sides: 2, Direction: "positive"},
		Comparisons: []design.Extra{{ID: "second", Comparison: design.Comparison{Outcome: outcome, Contrast: design.Contrast{Term: "other"}, Test: "difference", Sides: 2, Direction: "positive"}}},
		Missing:     "complete_case", Manifest: json.RawMessage(`{"files":[{"path":"input.csv","role":"input","sha256":""},{"path":"analyze.py","role":"script","sha256":"` + strings.Repeat("a", 64) + `"}]}`)}
	r := l.keep("analysis", id, 0, a)
	l.passed(r)
	return r
}

func (l *lab) passed(analysis refs.Ref) refs.Ref {
	id := analysis.ID + "-result"
	l.verdict[id] = design.SimSummary{Analysis: analysis, Verdict: "pass"}
	return l.give("simulation_result", id, id)
}

// table is a data file with these units. The values are all that two twins
// differ in.
func table(units string, value int) string {
	var b strings.Builder
	b.WriteString("unit,y\n")
	for _, u := range strings.Fields(units) {
		fmt.Fprintf(&b, "%s,%d\n", u, value)
	}
	return b.String()
}

// source gives a dataset, with its units in a confirmed domain of their own name
// or of one that it shares with others.
func (l *lab) source(id, units string, value int) refs.Ref {
	l.data[id] = map[string]string{"input.csv": table(units, value)}
	return l.give("dataset", id, l.data[id])
}

func (l *lab) domain(id string, sources ...refs.Ref) refs.Ref {
	l.t.Helper()
	q := design.DomainRequest{Head: design.Head{RequestID: l.id(), ID: id}, Unit: "person", Normalize: "trim", Confirm: true, Reason: "checked"}
	for _, s := range sources {
		q.Sources = append(q.Sources, design.DomainSource{Source: s, Columns: []string{"unit"}})
	}
	o, err := l.Design.SaveDomain(study, me, q)
	must(l.t, err)
	return o.Ref
}

func (l *lab) snap(source refs.Ref, domain *refs.Ref) refs.Ref {
	l.t.Helper()
	x, err := l.Seal(study, me, SealRequest{RequestID: l.id(), Source: source, Domain: domain, Columns: []string{"unit"}})
	must(l.t, err)
	return l.stored("snapshot", x.Snapshot.ID, 0)
}

// stored is the reference with its digest, which no answer has.
func (l *lab) stored(kind, id string, version int) (out refs.Ref) {
	l.t.Helper()
	must(l.t, l.journal().Read(study, every, func(v *refs.View) error {
		o, err := v.Version(kind, id, version)
		out = o.Ref
		return err
	}))
	return out
}

// plain is a complete protocol on the units of a source.
func (l *lab) plain(snapshot refs.Ref, analysis refs.Ref) Draft {
	h := l.give("hypothesis", "h", "faster replies help")
	sim := l.passed(analysis)
	return Draft{Schema: "ariadne.protocol/v1", Origin: Origin{Branch: "explore", Reason: "worth a test"}, Hypothesis: &h,
		Arms:     []Arm{{"main", &analysis, &sim}},
		StopRule: "one attempt",
		RevisionCriteria: []Criterion{{ID: "k1", Arm: "main", Comparison: "primary", Kind: Mechanical, Test: &Test{"estimate", ">=", "1"}, Evidence: "difference", WouldChange: "narrow it"},
			{ID: "k2", Arm: "main", Comparison: "primary", Kind: Judgment, Evidence: "comments", WouldChange: "drop it"}},
		Data: Data{&snapshot, 4}, Caps: Caps{2, 100, 11}, Reveal: Rule{When: manual, Absent: wait}}
}

// protocol is one that is ready to be locked, on new units.
func (l *lab) protocol(id string) Draft {
	l.t.Helper()
	s := l.source(id+"-data", "u1 u2 u3 u4", 1)
	d := l.domain(id+"-units", s)
	return l.plain(l.snap(s, &d), l.analysis(id+"-analysis", "y", "fast"))
}

func (l *lab) put(id string, base int, d Draft) Saved {
	l.t.Helper()
	x, err := l.Save(study, me, SaveRequest{design.Head{RequestID: l.id(), ID: id, BaseVersion: base}, d})
	must(l.t, err)
	return x
}

func (l *lab) lockIt(x Saved) (LockReceipt, error) {
	return l.Lock(study, me, LockRequest{l.id(), x.ID, x.Version, x.ProtocolSHA256})
}

func (l *lab) locked(id string, base int, d Draft) Saved {
	l.t.Helper()
	x := l.put(id, base, d)
	_, err := l.lockIt(x)
	must(l.t, err)
	return x
}

func (l *lab) show(id string, version int) Page {
	l.t.Helper()
	p, err := l.Page(study, id, version)
	must(l.t, err)
	return p
}

func (l *lab) request(x Saved, arm string) AuthorizeRequest {
	l.t.Helper()
	r, err := l.Readiness(study, x.ID, x.Version, arm, nil)
	must(l.t, err)
	return AuthorizeRequest{l.id(), x.ID, x.Version, arm, r.Binding.Caps, r.BindingSHA256, r.Eligibility.SHA256}
}

func (l *lab) grant(x Saved, arm string) string {
	l.t.Helper()
	a, err := l.Authorize(study, me, l.request(x, arm))
	must(l.t, err)
	return a.ID
}

func (l *lab) run(x Saved, grant, job string) (Dispatched, error) {
	d, err := l.Reserve(study, me, job, RunRequest{l.id(), x.ID, x.Version, grant})
	if err == nil {
		l.jobs[job] = l.begun(x, armOf(d.Slot))
	}
	return d, err
}

// begun is what is known of a job that is registered and has not started yet.
func (l *lab) begun(x Saved, arm string) *Facts {
	p := l.inside(x)
	in := p.inputs(*p.arm(arm))
	if l.wrong != nil {
		in = *l.wrong
	}
	return &Facts{Registered: true, Inputs: &in, Started: Absent, Process: Present}
}

// begin lets a job get as far as its script.
func (l *lab) begin(x Saved, grant, job string) Dispatched {
	l.t.Helper()
	d, err := l.run(x, grant, job)
	must(l.t, err)
	must(l.t, l.Consume(study, job))
	must(l.t, l.Check(study, job))
	l.jobs[job].Started = Present
	return d
}

// end gives a job its receipt, with an estimate or without one.
func (l *lab) end(job string, estimate string) {
	l.t.Helper()
	f := l.jobs[job]
	f.Process, f.Receipt = Absent, &Receipt{Run: "run-" + job, Result: estimate != "", CostMicros: 7}
	if estimate != "" {
		l.reports["run-"+job] = Report{Run: "run-" + job, Analysis: f.Inputs.Analysis, Snapshot: f.Inputs.Snapshot,
			Results: map[string]Estimate{"primary": {Number(estimate), "0.5", "0", "9", "4"}}, Deviations: []Deviation{}}
	}
	_, err := l.Reconcile(study, job)
	must(l.t, err)
}

// inside is the stored protocol with its digests.
func (l *lab) inside(x Saved) (p Protocol) {
	l.t.Helper()
	must(l.t, l.read(study, func(o *op) (err error) { p, _, err = o.protocol(x.ID, x.Version); return err }))
	return p
}

// finished is a protocol whose only run gave an estimate that may be published.
func (l *lab) finished(id string, estimate string) Saved {
	l.t.Helper()
	x := l.locked(id, 0, l.protocol(id))
	l.begin(x, l.grant(x, "main"), "job-"+id)
	l.pass(5 * time.Minute)
	l.end("job-"+id, estimate)
	l.pass(7 * time.Minute)
	return x
}

func (l *lab) uncover(x Saved) (Reveal, error) {
	p := l.show(x.ID, x.Version)
	return l.Reveal(study, me, RevealRequest{l.id(), x.ID, x.Version, p.Eligibility.SHA256})
}

func (l *lab) acknowledge(x Saved) {
	l.t.Helper()
	p := l.show(x.ID, x.Version)
	must(l.t, l.Acknowledge(study, me, AcknowledgeRequest{l.id(), x.ID, x.Version, p.Eligibility.SHA256, "I know"}))
}

// saw adds a view to a log of another package.
func (l *lab) saw(c Content) {
	b := l.logs["views"]
	b.lines = append(b.lines, Record{SHA256: fs.Hash([]byte(fmt.Sprint(len(b.lines)))), At: l.time, Trusted: true,
		View: &View{Identity: IdentityOf(me), What: "table", Via: "window", Content: c}})
}

func (l *lab) peek(item Item, scope string) (Peeked, error) {
	p, err := l.PreviewPeek(study, me, item, scope)
	if err != nil {
		return Peeked{}, err
	}
	return l.Peek(study, me, PeekRequest{l.id(), item, scope, p.SHA256})
}

// decide says whether a version of a revision of p holds.
func (l *lab) decide(revision string, version int, value bool, old *string) PublicRef {
	l.t.Helper()
	d, err := l.Decide(study, me, DecideRequest{RequestID: l.id(), Kind: "revision_adopted", Protocol: "p", Version: 1, Revision: &Target{revision, version}, Value: value, Reason: "read it", Supersedes: old})
	must(l.t, err)
	return d
}

func slot(x Saved, name string) Item { return Item{Slot: &Slot{x.ID, x.Version, name}} }

func text(t testing.TB, v any) string {
	t.Helper()
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetIndent("", " ")
	must(t, e.Encode(v))
	return b.String()
}
