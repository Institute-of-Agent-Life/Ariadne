package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// book keeps jobs as the store of tasks will.
type book struct {
	mu       sync.Mutex
	tasks    map[string]Task
	states   map[string]string
	receipts map[string]Receipt
	evidence map[string]LookupNotFound
	refuse   error
	fail     bool             // the process ends before the receipt
	egress   map[string]Query // records of what may leave, by request
	checked  int
	held     map[string]bool
}

func (b *book) Find(x Task) (string, string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.find(x)
}
func (b *book) find(x Task) (string, string, error) {
	job := "job-" + x.RequestID
	old, ok := b.tasks[job]
	if !ok {
		return "", "", nil
	}
	if x.Egress = old.Egress; !reflect.DeepEqual(old, x) {
		return "", "", refs.ErrConflict
	}
	return job, b.states[job], nil
}
func (b *book) Register(_ context.Context, x Task) (string, string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.refuse != nil {
		return "", "", b.refuse
	}
	job, state, err := b.find(x)
	if job != "" || err != nil {
		return job, state, err
	}
	job = "job-" + x.RequestID
	b.tasks[job], b.states[job] = x, Prepared
	return job, Prepared, nil
}
func (b *book) Open(x Task) (jobs []string, _ error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for job, y := range b.tasks {
		if y.Library == x.Library && y.QuerySHA256 == x.QuerySHA256 && y.FiltersSHA256 == x.FiltersSHA256 && y.RequestID != x.RequestID && one(b.states[job], Sent, Unverified) {
			jobs = append(jobs, job)
		}
	}
	return jobs, nil
}
func (b *book) Send(_ context.Context, job string) (func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.states[job] != Prepared {
		return nil, nil
	}
	b.states[job] = Sent
	return b.hold(job), nil
}
func (b *book) Hold(job string) (func(), string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	state := b.states[job]
	if state == "" {
		state = Sent // under an earlier book
	}
	if b.held[job] {
		return nil, state, nil
	}
	return b.hold(job), state, nil
}
func (b *book) hold(job string) func() {
	b.held[job] = true
	return func() { b.gone(job) }
}

// gone is what the end of a process does as well.
func (b *book) gone(job string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.held[job] = false
}

// move takes a job on, unless it came to its end before.
func (b *book) move(job, state string, keep func()) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if old := b.states[job]; old != Finished && old != NotRun {
		keep()
		b.states[job] = state
	}
	return nil
}
func (b *book) Finish(job string, r Receipt) (string, error) {
	if b.fail {
		return "", errors.New("stopped")
	}
	return Finished, b.move(job, Finished, func() { b.receipts[job] = r })
}
func (b *book) Lost(job string) error { return b.move(job, Unverified, func() {}) }
func (b *book) NotRun(job string, e LookupNotFound) (string, error) {
	return NotRun, b.move(job, NotRun, func() { b.evidence[job] = e })
}

var noon = time.Date(2026, 10, 1, 12, 1, 0, 0, time.UTC)

// desk sets up the databases of the script.
func (l *lab) desk(t testing.TB) (*Search, *book, map[string]*Scripted) {
	t.Helper()
	s, err := script()
	must(t, err)
	b := &book{tasks: map[string]Task{}, states: map[string]string{}, receipts: map[string]Receipt{}, evidence: map[string]LookupNotFound{}, egress: map[string]Query{}, held: map[string]bool{}}
	adapters, scripts := map[string]Searcher{}, map[string]*Scripted{}
	for id, disciplines := range s.Story.Libraries {
		x := &Scripted{About: Describe{ID: id, Disciplines: disciplines, Lookup: id != "offline"}, Answers: map[string]Results{}, Lose: map[string]bool{"lost": true}}
		dir := l.dir + "/provider-" + id
		must(t, os.MkdirAll(dir, 0700))
		x.Taken, err = os.OpenRoot(dir)
		must(t, err)
		t.Cleanup(func() { x.Taken.Close() })
		must(t, BeginArrivals(x.Taken))
		var hits []Hit
		for _, access := range s.Story.Searches[0].Access {
			hits = append(hits, Hit{Title: access, DOI: "10.1/" + access, Access: access})
		}
		x.Answers["reply"] = Results{hits, map[string]int64{"requests": 1}, "p-1"}
		x.Answers["lost"] = x.Answers["reply"]
		x.Answers["no hits"] = Results{[]Hit{}, map[string]int64{"requests": 1}, "p-0"}
		adapters[id], scripts[id] = x, x
	}
	guard := func(_ refs.Study, _ refs.Actor, id string, q Query) (string, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.checked++
		if strings.Contains(q.Query, "受限") {
			return "", errors.New("restricted")
		}
		if old, ok := b.egress[id]; ok && !reflect.DeepEqual(old, q) {
			return "", refs.ErrConflict
		}
		b.egress[id] = q
		return "egress-" + id, nil
	}
	return &Search{Store: l.Store, Adapters: adapters, Ledger: b, Guard: guard, Now: func() time.Time { return noon }}, b, scripts
}

func TestP10_R04_08_fixture_Search(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	search, b, scripts := l.desk(t)
	s, _ := script()
	label := map[string]string{"全文": "全文", "仅摘要": "僅摘要", "未取得": "未取得"}
	got := []any{}
	for _, q := range s.Story.Searches {
		words := q.Query
		if q.Lost {
			words = "lost"
		}
		out, err := search.Run(t.Context(), study, me, SearchRequest{q.ID, Query{q.Library, q.Discipline, words, nil}})
		if no := (*Refused)(nil); errors.As(err, &no) {
			got = append(got, "denied")
			continue
		}
		must(t, err)
		if out.State == Unverified {
			out, err = search.Reconcile(t.Context(), Pending{out.Job, study, me, Query{q.Library, q.Discipline, words, nil}})
			must(t, err)
			if out.State == Finished {
				got = append(got, "recovered")
			} else {
				got = append(got, out.State)
			}
			continue
		}
		rec := decode[Record](t, *out.Record)
		if len(rec.Results) == 0 {
			got = append(got, NotFoundLabel)
			if text := rec.Empty(); !strings.Contains(text, q.Library) || !strings.Contains(text, q.Query) || !strings.Contains(text, "2026-10-01") {
				t.Error(text)
			}
			continue
		}
		var labels []string
		for _, x := range rec.Results {
			labels = append(labels, label[x.Label()])
		}
		got = append(got, labels)
		if rec.Empty() != "" || strings.Join(rec.NotObtained, "") != "none" {
			t.Errorf("%+v", rec)
		}
	}
	equal(t, got, func() (out []any) {
		for _, x := range s.Expected.Story.Search {
			var v any
			must(t, json.Unmarshal(x, &v))
			out = append(out, v)
		}
		return out
	}())
	// Two of the six requests were refused before anything left.
	if n := scripts["fixture"].Requests() + scripts["offline"].Requests(); n != 4 {
		t.Fatal("requests sent:", n)
	}
	if r := b.receipts["job-q2"]; r.ProviderRequestID != "p-1" || r.Usage["requests"] != 1 || r.ResultsSHA256 != l.latest(t, "search", "job-q2").Ref.SHA256 {
		t.Fatalf("%+v", r)
	}

	// Only the abstract is there, so words of the body cannot be quoted.
	abstract := l.write(t, "abstract", 0, []byte("Synthetic abstract."), "text", "other")
	if p := l.quote(t, "body", Excerpt{Source: abstract, Loc: Loc{Page: 1, Paragraph: 1}, Quote: "Delay coefficient", Span: Span{0, 17}}); p.Check != QuoteMismatch {
		t.Fatal(p.Check)
	}
}

const NotFoundLabel = "not_found"

func TestSearchOnce(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	search, b, scripts := l.desk(t)
	sha, err := l.AddFile(study, me, []byte("a"))
	must(t, err)
	known, err := l.AddSource(study, me, SourceRequest{l.head("known", 0), Article{Title: "甲", Edition: "other", DOI: "10.1/FULL", File: File{sha, "text"}}})
	must(t, err)
	ask := func(by refs.Actor, id, words string) (Outcome, error) {
		return search.Run(t.Context(), study, by, SearchRequest{id, Query{"fixture", "psychology", words, nil}})
	}
	var wait sync.WaitGroup
	for range 4 {
		wait.Go(func() {
			if _, err := ask(bot, "one", "reply"); err != nil {
				t.Error(err)
			}
		})
	}
	wait.Wait()
	first, err := ask(bot, "one", "reply")
	must(t, err)
	if len(b.egress) != 1 {
		t.Fatal("records of one request:", b.egress)
	}
	if first.State != Finished || scripts["fixture"].Requests() != 1 || b.tasks[first.Job].Parent != "job-1" || b.tasks[first.Job].Egress != "egress-one" {
		t.Fatalf("%+v %+v", first, b.tasks)
	}
	if rec := decode[Record](t, *first.Record); rec.Results[0].Source == nil || *rec.Results[0].Source != known.Ref || rec.Results[1].Source != nil {
		t.Fatalf("%+v", rec.Results)
	}
	_, err = ask(bot, "one", "other words")
	is(t, err, refs.ErrConflict)

	// A lost request stays lost: asking again shows its state and sends nothing.
	lost, err := ask(me, "two", "lost")
	must(t, err)
	again, err := ask(me, "two", "lost")
	must(t, err)
	if lost.State != Unverified || again.State != Unverified || again.Job != lost.Job || b.tasks[lost.Job].Parent != "" || scripts["fixture"].Requests() != 2 {
		t.Fatalf("%+v %+v", lost, again)
	}

	for name, err := range map[string]error{
		"restricted": func() error { _, err := ask(me, "three", "受限原文"); return err }(),
		"empty":      func() error { _, err := ask(me, "four", " "); return err }(),
		"grant":      func() error { b.refuse = errors.New("expired"); _, err := ask(bot, "five", "reply"); return err }(),
	} {
		if err == nil {
			t.Error("sent", name)
		}
	}
	if n := scripts["fixture"].Requests(); n != 2 {
		t.Fatal("a refused query was sent", n)
	}
}

// Whoever searches writes nothing that only the core writes, also not in a
// filter. That is seen before anything is asked or recorded.
func TestSearchFields(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	search, b, scripts := l.desk(t)
	ledger, guard := search.Ledger, search.Guard
	ask := func(filters map[string]string) error {
		_, err := search.Run(t.Context(), study, me, SearchRequest{"one", Query{"fixture", "psychology", "reply", filters}})
		return err
	}
	search.Ledger, search.Guard = nil, nil // nobody may ask them
	for member, value := range map[string]string{"pass": "true", "sufficient": "true", "state": "pass", "verdict": "sufficient", "set_at": "2026-10-01", "set_seq": "1",
		"seen": "", "proposed_by": "researcher", "Decided_By": "", "by": "researcher", "kind": "decision", "Kind": "research_decision"} {
		err := func() (err error) {
			defer func() {
				if x := recover(); x != nil {
					err = fmt.Errorf("went on: %v", x)
				}
			}()
			return ask(map[string]string{"year": "2026", member: value})
		}()
		if fields := (*refs.FieldError)(nil); !errors.As(err, &fields) || !reflect.DeepEqual(fields.Fields, []string{"filters." + member}) {
			t.Error(member, err)
		}
	}
	if b.checked != 0 || len(b.tasks) != 0 || scripts["fixture"].Requests() != 0 {
		t.Fatal(b.checked, b.tasks, scripts["fixture"].Requests())
	}
	search.Ledger, search.Guard = ledger, guard
	must(t, ask(map[string]string{"year": "2026", "state": "published", "kind": "article"}))
	if scripts["fixture"].Requests() != 1 {
		t.Fatal("not sent")
	}
}

// raced is a ledger where somebody else moved the job on just before.
type raced struct {
	*book
	to string
}

func (r raced) Send(_ context.Context, job string) (func(), error) {
	return nil, r.move(job, r.to, func() {})
}

func TestSearchRace(t *testing.T) {
	t.Parallel()
	for _, to := range []string{Sent, Unverified, NotRun, Closed} {
		l := fresh(t)
		search, b, scripts := l.desk(t)
		search.Ledger = raced{b, to}
		out, err := search.Run(t.Context(), study, me, SearchRequest{"q", Query{"fixture", "psychology", "reply", nil}})
		if err != nil || out.State != to || scripts["fixture"].Requests() != 0 {
			t.Fatal(to, out, err)
		}
	}
}

// meeting is a ledger that answers nobody before all have looked.
type meeting struct {
	*book
	all *sync.WaitGroup
}

func (m meeting) Find(x Task) (string, string, error) {
	job, state, err := m.book.Find(x)
	m.all.Done()
	m.all.Wait()
	return job, state, err
}

// Two callers that both found no job still get the same one, and one of them
// sends it. Two other requests at the same time have nothing to do with it.
func TestSearchTogether(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	search, b, scripts := l.desk(t)
	all := &sync.WaitGroup{}
	search.Ledger = meeting{b, all}
	ids := []string{"one", "one", "two", "three"}
	all.Add(len(ids))
	outs := make([]Outcome, len(ids))
	var wait sync.WaitGroup
	for i, id := range ids {
		wait.Go(func() {
			var err error
			if outs[i], err = search.Run(t.Context(), study, me, SearchRequest{id, Query{"fixture", "psychology", "reply", nil}}); err != nil {
				t.Error(err)
			}
		})
	}
	wait.Wait()
	if outs[0].Job != outs[1].Job || outs[0].State != Finished && outs[1].State != Finished {
		t.Error(outs[:2])
	}
	if scripts["fixture"].Requests() != 3 || len(b.tasks) != 3 || len(b.receipts) != 3 || len(b.egress) != 3 || b.states["job-one"] != Finished {
		t.Fatal(scripts["fixture"].Requests(), b.states, b.receipts, b.egress)
	}
}

// To look a job up and to make it is one step, so no caller makes one again that
// another has sent already.
func TestLedgerOnce(t *testing.T) {
	t.Parallel()
	b := &book{tasks: map[string]Task{}, states: map[string]string{}, held: map[string]bool{}}
	for i := range 20000 {
		x := Task{RequestID: fmt.Sprint(i)}
		var sent atomic.Int32
		var wait sync.WaitGroup
		for range 2 {
			wait.Go(func() {
				job, state, err := b.Register(t.Context(), x)
				if err == nil && state == Prepared {
					if release, _ := b.Send(t.Context(), job); release != nil {
						sent.Add(1)
					}
				}
			})
		}
		if wait.Wait(); sent.Load() != 1 || b.states["job-"+x.RequestID] != Sent {
			t.Fatal("round", i, "sent:", sent.Load(), b.states["job-"+x.RequestID])
		}
	}
}

// looked tells when somebody looks a request up.
type looked struct {
	*Scripted
	looking chan bool
}

func (a looked) Lookup(ctx context.Context, clientToken string) (string, Results, error) {
	a.looking <- true
	return a.Scripted.Lookup(ctx, clientToken)
}

// The provider took the request and has not written its reply down yet, and whoever
// sent it seems to be gone. Whoever looks it up then learns nothing that would close
// it as not run.
func TestLookupMeanwhile(t *testing.T) {
	t.Parallel()
	for _, words := range []string{"reply", "lost"} {
		t.Run(words, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			search, b, scripts := l.desk(t)
			x := scripts["fixture"]
			a := looked{x, make(chan bool, 1)}
			search.Adapters["fixture"] = a
			q := Query{"fixture", "psychology", words, nil}
			p := Pending{"job-one", study, me, q}
			done := make(chan Outcome, 1)
			x.stage = func(at string) {
				if at != "before-rename" {
					return
				}
				b.gone("job-one")
				go func() {
					out, err := search.Reconcile(t.Context(), p)
					if err != nil {
						t.Error(err)
					}
					done <- out
				}()
				<-a.looking
				select {
				case out := <-done:
					t.Errorf("before the reply was there: %+v %+v", out, b.evidence)
					done <- out
				case <-time.After(200 * time.Millisecond):
				}
			}
			_, err := search.Run(t.Context(), study, me, SearchRequest{"one", q})
			must(t, err)
			if out := <-done; out.State != Finished || len(b.evidence) != 0 || b.states["job-one"] != Finished || len(b.receipts) != 1 || x.Requests() != 1 {
				t.Fatal(out, b.evidence, b.states, b.receipts, x.Requests())
			}
			// Whoever starts again later finds the same reply.
			l.Store = open(t, l.dir)
			search, b, _ = l.desk(t)
			out, err := search.Reconcile(t.Context(), p)
			if err != nil || out.State != Finished || !reflect.DeepEqual(b.receipts["job-one"].Usage, x.Answers[words].Usage) {
				t.Fatal(out, err, b.receipts)
			}
			state, found, err := search.Adapters["fixture"].Lookup(t.Context(), "job-one")
			if err != nil || state != Found || !reflect.DeepEqual(found, x.Answers[words]) {
				t.Fatal(state, found, err)
			}
		})
	}
}

// The provider took a request, and its process ends before the reply is there.
// Whoever asks later does not hear that the request never came.
func TestLookupAfterAnEnd(t *testing.T) {
	t.Parallel()
	for _, at := range []string{"writing", "before-rename"} {
		l := fresh(t)
		search, b, scripts := l.desk(t)
		q := Query{"fixture", "psychology", "reply", nil}
		scripts["fixture"].stage = func(s string) {
			if s == at {
				panic(at)
			}
		}
		func() {
			defer func() {
				if recover() != at {
					t.Error("it did not end", at)
				}
			}()
			search.Run(t.Context(), study, me, SearchRequest{"one", q})
		}()
		b.gone("job-one")
		l.Store = open(t, l.dir)
		search, b, scripts = l.desk(t)
		for range 2 {
			out, err := search.Reconcile(t.Context(), Pending{"job-one", study, me, q})
			if err != nil || out.State == NotRun || len(b.evidence) != 0 || scripts["fixture"].Requests() != 0 {
				t.Fatal(at, out, err, b.evidence)
			}
		}
	}
}

// A record only says that a request never came if nothing of it is missing.
func TestLookupNeedsTheWholeRecord(t *testing.T) {
	t.Parallel()
	q := Query{"fixture", "psychology", "reply", nil}
	cut := func(n int) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			log, err := os.ReadFile(dir + "/" + ArrivalsFile)
			must(t, err)
			lines := strings.SplitAfter(string(log), "\n")
			must(t, os.WriteFile(dir+"/"+ArrivalsFile, []byte(strings.Join(lines[:len(lines)-1-n], "")), 0600))
		}
	}
	remove := func(names ...string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			for _, name := range names {
				must(t, os.Remove(dir+"/"+name))
			}
		}
	}
	add := func(text string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			f, err := os.OpenFile(dir+"/"+ArrivalsFile, os.O_APPEND|os.O_WRONLY, 0600)
			must(t, err)
			_, err = f.WriteString(text)
			must(t, errors.Join(err, f.Close()))
		}
	}
	reply := takenName("job-one")
	for name, c := range map[string]struct {
		change       func(*testing.T, string)
		taken, never string // empty if nobody can tell
	}{
		"whole":                        {func(*testing.T, string) {}, Found, NotAccepted},
		"no reply":                     {remove(reply), "", NotAccepted},
		"no log":                       {remove(ArrivalsFile), "", ""},
		"no seal":                      {remove(SealFile), "", ""},
		"neither":                      {remove(ArrivalsFile, SealFile), "", ""},
		"the last line is gone":        {cut(1), "", ""},
		"both lines are gone":          {cut(2), "", ""},
		"and so is the reply":          {func(t *testing.T, dir string) { cut(2)(t, dir); remove(reply)(t, dir) }, "", ""},
		"nothing is left":              {cut(3), "", ""},
		"half a line":                  {add(`{"token":"job-`), "", ""},
		"no request":                   {add("{}\n"), "", ""},
		"a request twice":              {add(`{"token":"job-one"}` + "\n"), "", ""},
		"one that ended before a seal": {add(`{"token":"job-three"}` + "\n"), Found, NotAccepted},
		"another request": {func(t *testing.T, dir string) {
			log, err := os.ReadFile(dir + "/" + ArrivalsFile)
			must(t, err)
			must(t, os.WriteFile(dir+"/"+ArrivalsFile, []byte(strings.Replace(string(log), "job-one", "job-0ne", 1)), 0600))
		}, "", ""},
		"a reply without a request": {func(t *testing.T, dir string) {
			raw, err := os.ReadFile(dir + "/" + reply)
			must(t, err)
			must(t, os.WriteFile(dir+"/"+takenName("job-never"), raw, 0600))
		}, Found, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			search, _, scripts := l.desk(t)
			x := scripts["fixture"]
			for _, id := range []string{"one", "two"} {
				_, err := search.Run(t.Context(), study, me, SearchRequest{id, q})
				must(t, err)
			}
			before := x.Describe().Records
			c.change(t, l.dir+"/provider-fixture")
			for token, want := range map[string]string{"job-one": c.taken, "job-never": c.never} {
				state, found, err := x.Lookup(t.Context(), token)
				if state != want || (err == nil) != (want != "") || (len(found.Hits) > 0) != (want == Found) {
					t.Errorf("%s: %q %v %+v", token, state, err, found)
				}
			}
			// Whoever starts again begins a new log only if the old one is gone, and it
			// has another name. A damaged one takes no further request.
			must(t, BeginArrivals(x.Taken))
			after := x.Describe().Records
			if gone := strings.Contains(name, "no log") || name == "neither"; before == "" || after == "" && name != "nothing is left" || (after != before) != (gone || name == "nothing is left") {
				t.Errorf("the log was called %q and now %q", before, after)
			}
			_, err := x.Search(t.Context(), "job-new", q)
			if state, _, bad := x.Lookup(t.Context(), "job-new"); (err == nil) != (state == Found) || err != nil && bad == nil {
				t.Error(err, state, bad)
			}
		})
	}
}

// away is a database that a request has not reached yet.
type away struct {
	*Scripted
	meanwhile func()
}

func (a away) Search(ctx context.Context, clientToken string, q Query) (Results, error) {
	a.meanwhile()
	return a.Scripted.Search(ctx, clientToken, q)
}

// The database knows nothing of a request that is still on its way to it. That
// does not close it while whoever sent it is there.
func TestReconcileOnTheWay(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	search, b, scripts := l.desk(t)
	q := Query{"fixture", "psychology", "reply", nil}
	reconcile := func() Outcome {
		out, err := search.Reconcile(t.Context(), Pending{"job-one", study, me, q})
		must(t, err)
		return out
	}
	search.Adapters["fixture"] = away{scripts["fixture"], func() {
		if out := reconcile(); out.State != Sent || b.states["job-one"] != Sent || len(b.evidence) != 0 {
			t.Error(out, b.states, b.evidence)
		}
	}}
	out, err := search.Run(t.Context(), study, me, SearchRequest{"one", q})
	if err != nil || out.State != Finished || len(b.receipts) != 1 || b.held["job-one"] {
		t.Fatal(out, err, b.receipts, b.held)
	}

	// Once that process is gone, the answer of the database counts.
	b.tasks["job-two"], b.states["job-two"] = Task{RequestID: "two"}, Prepared
	_, err = b.Send(t.Context(), "job-two")
	must(t, err)
	p := Pending{"job-two", study, me, q}
	for _, want := range []string{Sent, NotRun} {
		if out, err := search.Reconcile(t.Context(), p); err != nil || out.State != want || b.states["job-two"] != want {
			t.Fatal(want, out, err, b.states)
		}
		b.gone("job-two")
	}
}

func TestReconcile(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	search, b, scripts := l.desk(t)
	q := Query{"fixture", "psychology", "reply", nil}
	p := Pending{"job-a", study, me, q}

	// The provider never took it.
	out, err := search.Reconcile(t.Context(), p)
	must(t, err)
	if e := b.evidence["job-a"]; out.State != NotRun || e.Adapter != "fixture" || e.ClientToken != "job-a" || !e.At.Equal(noon) || len(e.ResponseSHA256) != 64 {
		t.Fatalf("%+v %+v", out, e)
	}

	// Without an adapter the job keeps its state, and is not called lost.
	b.states["job-a"] = Sent
	p.Query.Library = "removed"
	if out, err = search.Reconcile(t.Context(), p); err != nil || out.State != AwaitingAdapter || b.states["job-a"] != Sent {
		t.Fatal(out, err, b.states)
	}

	// The process ended after the results were stored and before the receipt.
	b.fail = true
	_, err = search.Run(t.Context(), study, me, SearchRequest{"b", q})
	if err == nil {
		t.Fatal("no receipt was written")
	}
	b.fail = false
	must(t, scripts["fixture"].Taken.Remove(takenName("job-b")))
	if out, err = search.Reconcile(t.Context(), Pending{"job-b", study, me, q}); err != nil || out.State != Finished || b.receipts["job-b"].Usage["requests"] != 1 {
		t.Fatal(out, err)
	}

	// No answer and an unfinished request say nothing.
	for name, x := range map[string]Searcher{"unreachable": answer{err: errors.New("offline")}, "processing": answer{state: Processing}} {
		search.Adapters["fixture"] = x
		if out, err = search.Reconcile(t.Context(), Pending{"job-c", study, me, q}); err != nil || out.State != Unverified || b.states["job-c"] != Unverified {
			t.Error(name, out, err)
		}
	}
}

// What a request became is in the ledger. Neither the adapter nor the check of
// what may leave has to be there to read it.
func TestResend(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	search, b, scripts := l.desk(t)
	ask := func(words, discipline string) (Outcome, error) {
		return search.Run(t.Context(), study, me, SearchRequest{"one", Query{"fixture", discipline, words, nil}})
	}
	first, err := ask("reply", "psychology")
	must(t, err)
	delete(search.Adapters, "fixture")
	search.Guard = func(refs.Study, refs.Actor, string, Query) (string, error) {
		t.Error("checked again")
		return "", errors.New("restricted")
	}
	again, err := ask("reply", "psychology")
	must(t, err)
	equal(t, again, first)
	for _, other := range [][2]string{{"other", "psychology"}, {"reply", "finance"}, {" ", "psychology"}} {
		_, err = ask(other[0], other[1])
		is(t, err, refs.ErrConflict)
	}
	if len(b.egress) != 1 || scripts["fixture"].Requests() != 1 || len(b.tasks) != 1 {
		t.Fatal("a repeat left something:", b.egress, scripts["fixture"].Requests(), len(b.tasks))
	}
	// A new request still needs both.
	_, err = search.Run(t.Context(), study, me, SearchRequest{"two", Query{"fixture", "psychology", "reply", nil}})
	refused(t, err, "out_of_scope")
}

// stopping ends the process at one step of the way out: before or after what
// the ledger or the guard does.
type stopping struct {
	*book
	at string
}

var errStopped = errors.New("stopped")

func (s *stopping) stop(at string) error {
	if s.at == at {
		s.at = ""
		return errStopped
	}
	return nil
}
func (s *stopping) Register(ctx context.Context, x Task) (string, string, error) {
	job, state, err := s.book.Register(ctx, x)
	return job, state, errors.Join(err, s.stop("registered"))
}
func (s *stopping) Send(ctx context.Context, job string) (func(), error) {
	if err := s.stop("unsent"); err != nil {
		return nil, err
	}
	release, err := s.book.Send(ctx, job)
	if x := s.stop("sent"); x != nil {
		s.gone(job)
		return nil, x
	}
	return release, err
}

// Wherever a request was interrupted, it has one record of what left, one job
// and at most one query. What may leave is checked again before it does.
func TestInterrupted(t *testing.T) {
	t.Parallel()
	for _, at := range []string{"guarded", "registered", "unsent", "sent"} {
		t.Run(at, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			search, b, scripts := l.desk(t)
			ledger := &stopping{b, at}
			search.Ledger = ledger
			guard := search.Guard
			search.Guard = func(s refs.Study, by refs.Actor, id string, q Query) (string, error) {
				record, err := guard(s, by, id, q)
				return record, errors.Join(err, ledger.stop("guarded"))
			}
			q := Query{"fixture", "psychology", "reply", map[string]string{"year": "2026"}}
			ask := func() (Outcome, error) { return search.Run(t.Context(), study, me, SearchRequest{"one", q}) }
			_, err := ask()
			is(t, err, errStopped)
			if scripts["fixture"].Requests() != 0 {
				t.Fatal("an interrupted request left")
			}
			if at == "sent" {
				// It may have left, so nobody sends it again. The provider knows.
				out, err := ask()
				if err != nil || out.State != Sent || b.checked != 1 {
					t.Fatal(out, err, b.checked)
				}
				out, err = search.Reconcile(t.Context(), Pending{out.Job, study, me, q})
				if err != nil || out.State != NotRun || scripts["fixture"].Requests() != 0 || len(b.egress) != 1 || len(b.tasks) != 1 {
					t.Fatal(out, err)
				}
				return
			}
			b.refuse = errors.New("expired")
			if _, err = ask(); !errors.Is(err, b.refuse) || scripts["fixture"].Requests() != 0 {
				t.Fatal("sent without a grant", err)
			}
			b.refuse = nil
			out, err := ask()
			if err != nil || out.State != Finished || b.checked != 3 {
				t.Fatal(out, err, b.checked)
			}
			if len(b.egress) != 1 || len(b.tasks) != 1 || len(b.receipts) != 1 || scripts["fixture"].Requests() != 1 || b.tasks[out.Job].Egress != "egress-one" {
				t.Fatal("more than one of something:", b.egress, b.tasks, scripts["fixture"].Requests())
			}
		})
	}
}

// A provider remembers what it took and what it replied, whoever restarts in the
// meantime and whatever it would reply now.
func TestRestart(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	search, _, _ := l.desk(t)
	q := Query{"fixture", "psychology", "lost", nil}
	lost, err := search.Run(t.Context(), study, me, SearchRequest{"one", q})
	if err != nil || lost.State != Unverified {
		t.Fatal(lost, err)
	}
	l.Store = open(t, l.dir)
	search, b, scripts := l.desk(t)
	taken := scripts["fixture"].Taken
	scripts["fixture"].Taken = nil
	out, err := search.Reconcile(t.Context(), Pending{lost.Job, study, me, q})
	if err != nil || out.State != Unverified || len(b.evidence) != 0 {
		t.Fatal("a provider without a memory is no evidence", out, err)
	}
	scripts["fixture"].Taken = taken
	want := scripts["fixture"].Answers["lost"]
	scripts["fixture"].Answers["lost"] = Results{[]Hit{}, map[string]int64{"requests": 9}, "p-9"}
	if _, err = scripts["fixture"].Search(t.Context(), lost.Job, q); err == nil {
		t.Error("one request has two replies")
	}
	out, err = search.Reconcile(t.Context(), Pending{lost.Job, study, me, q})
	if err != nil || out.State != Finished || len(b.evidence) != 0 {
		t.Fatal(out, err)
	}
	rec := decode[Record](t, *out.Record)
	if len(rec.Results) != len(want.Hits) || rec.ProviderRequestID != want.ProviderRequestID || !reflect.DeepEqual(rec.Usage, want.Usage) || b.receipts[lost.Job].ProviderRequestID != want.ProviderRequestID {
		t.Fatalf("the reply was %+v, and is now %+v", want, rec)
	}
}

// Only a reply that says so means that nothing was found.
func TestNothingFound(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	search, b, scripts := l.desk(t)
	x := scripts["fixture"]
	usage := map[string]int64{"requests": 1}
	x.Answers["no list"] = Results{nil, usage, "p-2"}
	x.Answers["no usage"] = Results{[]Hit{}, nil, "p-3"}
	x.Answers["no number"] = Results{[]Hit{}, usage, " "}
	for i, c := range []struct{ words, state string }{
		{"no hits", Finished}, {"unscripted", Unverified}, {"lost", Unverified}, {"no list", Unverified}, {"no usage", Unverified}, {"no number", Unverified},
	} {
		q := Query{"fixture", "psychology", c.words, nil}
		out, err := search.Run(t.Context(), study, me, SearchRequest{string(rune('a' + i)), q})
		must(t, err)
		if out.State != c.state || b.states[out.Job] != c.state || (out.Record != nil) != (c.state == Finished) {
			t.Errorf("%s: %+v", c.words, out)
			continue
		}
		if c.state == Finished {
			if text := decode[Record](t, *out.Record).Empty(); !strings.Contains(text, "未找到") {
				t.Error(text)
			}
			continue
		}
		// Asking later finds what was lost, but completes no half reply.
		want := map[string]string{"unscripted": NotRun, "lost": Finished}[c.words]
		if want == "" {
			want = Unverified
		}
		if out, err = search.Reconcile(t.Context(), Pending{out.Job, study, me, q}); err != nil || out.State != want || (out.Record != nil) != (want == Finished) {
			t.Errorf("%s, asked later: %+v %v", c.words, out, err)
		}
	}
	var ids []string
	must(t, l.Read(study, func(r *Reader) (err error) { ids, err = r.IDs("search"); return err }))
	if len(ids) != 2 {
		t.Fatal("stored searches:", ids)
	}
}

type answer struct {
	state string
	err   error
}

func (answer) Describe() Describe { return Describe{ID: "fixture", Lookup: true} }
func (answer) Search(context.Context, string, Query) (Results, error) {
	panic("a lost request must not be sent again")
}
func (a answer) Lookup(context.Context, string) (string, Results, error) {
	return a.state, Results{}, a.err
}

func TestScreening(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	search, _, _ := l.desk(t)
	out, err := search.Run(t.Context(), study, me, SearchRequest{"q", Query{"fixture", "psychology", "reply", nil}})
	must(t, err)
	screen := func(base int, list ...Screened) error {
		_, err := l.SaveScreening(study, me, ScreeningRequest{l.head(out.Job, base), list})
		return err
	}
	must(t, screen(0, Screened{0, "include", "同一人群"}))
	must(t, screen(1, Screened{0, "exclude", "量表不同"}, Screened{1, "include", "对照"}))
	for name, x := range map[string]Screened{"place": {3, "include", "甲"}, "decision": {1, "maybe", "甲"}, "reason": {1, "exclude", ""}} {
		if err := screen(2, x); !errors.Is(err, refs.ErrInvalid) {
			t.Error(name, err)
		}
	}
	if o := l.latest(t, "search", out.Job); o.Ref != out.Record.Ref {
		t.Fatal("the screening changed the results")
	}
}
