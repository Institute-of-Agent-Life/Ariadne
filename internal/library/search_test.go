package library

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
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
	fail     bool // the process ends before the receipt
}

func (b *book) Register(x Task) (string, string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.refuse != nil {
		return "", "", b.refuse
	}
	job := "job-" + x.RequestID
	if old, ok := b.tasks[job]; !ok {
		b.tasks[job], b.states[job] = x, Prepared
	} else if old.QuerySHA256 != x.QuerySHA256 || old.Library != x.Library || old.FiltersSHA256 != x.FiltersSHA256 {
		return "", "", refs.ErrConflict
	}
	return job, b.states[job], nil
}
func (b *book) Send(job string) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	mine := b.states[job] == Prepared
	if mine {
		b.states[job] = Sent
	}
	return mine, nil
}
func (b *book) set(job, state string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.states[job] = state
	return nil
}
func (b *book) Finish(job string, r Receipt) error {
	if b.fail {
		return errors.New("stopped")
	}
	b.receipts[job] = r
	return b.set(job, Finished)
}
func (b *book) Lost(job string) error { return b.set(job, Unverified) }
func (b *book) NotRun(job string, e LookupNotFound) error {
	b.evidence[job] = e
	return b.set(job, NotRun)
}

var noon = time.Date(2026, 10, 1, 12, 1, 0, 0, time.UTC)

// desk sets up the databases of the script.
func (l *lab) desk(t testing.TB) (*Search, *book, map[string]*Scripted) {
	t.Helper()
	s, err := script()
	must(t, err)
	b := &book{tasks: map[string]Task{}, states: map[string]string{}, receipts: map[string]Receipt{}, evidence: map[string]LookupNotFound{}}
	adapters, scripts := map[string]Searcher{}, map[string]*Scripted{}
	for id, disciplines := range s.Story.Libraries {
		x := &Scripted{About: Describe{ID: id, Disciplines: disciplines, Lookup: id != "offline"}, Answers: map[string]Results{}, Lose: map[string]bool{"lost": true}}
		var hits []Hit
		for _, access := range s.Story.Searches[0].Access {
			hits = append(hits, Hit{Title: access, DOI: "10.1/" + access, Access: access})
		}
		x.Answers["reply"] = Results{hits, map[string]int64{"requests": 1}, "p-1"}
		x.Answers["lost"] = x.Answers["reply"]
		adapters[id], scripts[id] = x, x
	}
	guard := func(_ refs.Study, _ refs.Actor, q Query) (string, error) {
		if strings.Contains(q.Query, "受限") {
			return "", errors.New("restricted")
		}
		return "egress-1", nil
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
	if first.State != Finished || scripts["fixture"].Requests() != 1 || b.tasks[first.Job].Parent != "job-1" || b.tasks[first.Job].Egress != "egress-1" {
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

// raced is a ledger where another caller claimed the job just before.
type raced struct{ *book }

func (raced) Send(string) (bool, error) { return false, nil }

func TestSearchRace(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	search, b, scripts := l.desk(t)
	search.Ledger = raced{b}
	out, err := search.Run(t.Context(), study, me, SearchRequest{"q", Query{"fixture", "psychology", "reply", nil}})
	if err != nil || out.State != Sent || scripts["fixture"].Requests() != 0 {
		t.Fatal(out, err)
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
	delete(scripts["fixture"].taken, "job-b")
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
