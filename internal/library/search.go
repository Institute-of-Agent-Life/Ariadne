package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Describe is what an adapter says about its database. Lookup tells whether
// the provider can be asked later what became of a request. An adapter may only
// say so if the database keeps apart that a request never arrived, and that its
// record of what arrived is missing, incomplete or not to be read now. One that
// answers both with "not found" has no Lookup.
type Describe struct {
	ID          string   `json:"id"`
	Disciplines []string `json:"disciplines"`
	Lookup      bool     `json:"lookup"`
	Price       int64    `json:"price"`
	// Records names the record that Lookup goes by. It is another one if that
	// record began anew, and empty if there is none.
	Records string `json:"-"`
}

type Query struct {
	Library    string            `json:"library"`
	Discipline string            `json:"discipline"`
	Query      string            `json:"query"`
	Filters    map[string]string `json:"filters"`
}

// Hit is one result as the provider reports it.
type Hit struct {
	Title  string `json:"title"`
	DOI    string `json:"doi"`
	Access string `json:"access"` // full, abstract or none
}

// Results is the reply to a query. An empty list of hits says that there are
// none, and a missing one that the reply does not tell.
type Results struct {
	Hits              []Hit            `json:"hits"`
	Usage             map[string]int64 `json:"usage"`
	ProviderRequestID string           `json:"provider_request_id"`
}

// settles says whether a reply can close a request. It has to tell what was
// found, what that cost and what the provider calls it.
func (r Results) settles() bool {
	return r.Hits != nil && len(r.Usage) > 0 && !blank(r.ProviderRequestID)
}

// What a provider knows about a request.
const (
	Found       = "found"
	NotAccepted = "not_accepted"
	Processing  = "processing"
)

// Searcher is a database of literature. The client token names the request, so
// that a lost one can be looked up instead of being paid for twice.
type Searcher interface {
	Describe() Describe
	Search(ctx context.Context, clientToken string, q Query) (Results, error)
	// Lookup tells what became of a request. NotAccepted closes it as never sent and
	// gives the money back, so only a whole record that does not have the request
	// says so. A request that arrived and whose reply is not there, and a record that
	// has a gap, are an error. A provider says Processing, or waits, from the moment
	// it took a request until the reply is there.
	Lookup(ctx context.Context, clientToken string) (state string, r Results, err error)
}

// Task binds a search in the ledger of tasks. Parent is the tool call of an
// assistant, or empty when the researcher searches.
type Task struct {
	RequestID     string     `json:"request_id"`
	Study         refs.Study `json:"study"`
	Parent        string     `json:"parent"`
	Library       string     `json:"library"`
	QuerySHA256   string     `json:"query_sha256"`
	FiltersSHA256 string     `json:"filters_sha256"`
	Disciplines   []string   `json:"disciplines"`
	Egress        string     `json:"egress"`
}

// States of a search in the ledger.
const (
	Prepared   = "prepared"
	Sent       = "sent"
	Finished   = "finished"
	Unverified = "unverified"
	NotRun     = "not_run"
	// AwaitingAdapter marks a search whose adapter is not installed now. Its
	// reservation stands, and it is not called lost.
	AwaitingAdapter = "awaiting_adapter"
	// Unsettled marks a search whose results are stored and whose cost is open.
	Unsettled = "unsettled"
	// Closed marks a search that the researcher ended. Its results never came.
	Closed = "closed"
)

type Receipt struct {
	ResultsSHA256     string           `json:"results_sha256"`
	Usage             map[string]int64 `json:"usage"`
	ProviderRequestID string           `json:"provider_request_id"`
}

// LookupNotFound shows that a record of the provider does not have a request.
type LookupNotFound struct {
	Adapter        string    `json:"adapter"`
	Records        string    `json:"records"`
	ClientToken    string    `json:"client_token"`
	At             time.Time `json:"at"`
	ResponseSHA256 string    `json:"response_sha256"`
}

// Ledger is what a search needs from the store of tasks, which owns grants,
// limits and receipts. Several callers may use it at once. Each method is one
// step under the lock of the ledger, and none takes a job back to an earlier
// state: a job that was sent is never prepared again, and one that is finished
// or not run stays so.
type Ledger interface {
	// Find returns the job of a request id, or an empty one if there is none yet.
	// Another task under that id is a conflict. It goes by everything in the task
	// but the egress, which only exists once something is about to leave.
	Find(Task) (job, state string, err error)
	// Register checks the grant, reserves the limits and returns the job. The
	// same task gets the same job, and another one under its request id is a
	// conflict. It looks for the job under the same lock under which it makes one,
	// because two callers may both have had nothing from Find. While the outcome of
	// an earlier search for the same is open, it refuses.
	Register(context.Context, Task) (job, state string, err error)
	// Open lists the other jobs that search for the same and were sent, as long as
	// nobody knows what became of them.
	Open(Task) (jobs []string, err error)
	// Send claims a prepared job. Only one caller ever gets a release, and holds the
	// job until it calls it or its process ends. Everything that let the job be
	// registered has to hold still. The ledger keeps which record of the provider
	// the request goes to.
	Send(ctx context.Context, job string) (release func(), err error)
	// Hold takes a job that was sent, and says how it stands once it is held. The
	// release is nil while somebody else has it, and then the state is the one of
	// this moment: the request may be on its way, or somebody asks what became of it.
	Hold(job string) (release func(), state string, err error)
	// Finish returns Finished, or Unsettled if the receipt does not tell the cost.
	Finish(job string, r Receipt) (state string, err error)
	// Lost marks a request that has no answer yet. An answer may have come in the
	// meantime, and then it does nothing.
	Lost(job string) error
	// NotRun closes a job as never sent, if the evidence comes from the record that
	// the request went to. Any other record says nothing about it, and the job stays
	// as it is.
	NotRun(job string, e LookupNotFound) (state string, err error)
}

// Search runs literature searches. Every way out of the machine is here.
type Search struct {
	Store    *Store
	Adapters map[string]Searcher
	Ledger   Ledger
	// Guard checks every word of a query, its filters too, for restricted text,
	// records what is about to leave and returns the id of that record. A request
	// that was interrupted before it left comes here again, maybe from several
	// callers at once. Each time it is checked again, but it has one record: the
	// same request id gets the same one, and with another query it is a conflict.
	Guard func(study refs.Study, by refs.Actor, requestID string, q Query) (string, error)
	Now   func() time.Time
}

type SearchRequest struct {
	RequestID string `json:"request_id"`
	Query
}

// Listing is one stored result. Source is set when the library already has the
// article.
type Listing struct {
	Title  string    `json:"title"`
	DOI    string    `json:"doi"`
	Access string    `json:"access"`
	Source *refs.Ref `json:"source"`
}

// Record is the stored outcome of a search. It never changes.
type Record struct {
	Query
	At          time.Time        `json:"at"`
	Job         string           `json:"job"`
	Results     []Listing        `json:"results"`
	NotObtained []string         `json:"not_obtained"`
	Usage       map[string]int64 `json:"usage"`
	// ProviderRequestID is what the provider calls the request.
	ProviderRequestID string `json:"provider_request_id"`
}

// ReadRecord reads the record of a search. Whoever settles, screens or shows one goes
// by it: a record of another search says nothing about this one.
func ReadRecord(o refs.Object) (Record, error) {
	rec, err := read[Record](o.Content)
	if err == nil && rec.Job != o.Ref.ID {
		err = refs.ErrDamaged
	}
	return rec, err
}

// Labels say how much of each result is there.
func (l Listing) Label() string {
	return map[string]string{"full": "全文", "abstract": "仅摘要", "none": "未取得"}[l.Access]
}

// Empty says that nothing was found, and where. That is not a gap in the
// literature, and the core never says that it is.
func (r Record) Empty() string {
	if len(r.Results) > 0 {
		return ""
	}
	return fmt.Sprintf("在此检索范围内未找到：数据库 %s，检索式「%s」，%s", r.Library, r.Query.Query, r.At.Format(time.DateOnly))
}

// Outcome of a search. Record is set once it finished.
type Outcome struct {
	Job    string       `json:"job"`
	State  string       `json:"state"`
	Record *refs.Object `json:"record"`
}

// Run sends a query once. Repeating the request returns the same job and does
// not search again, whatever became of it.
func (s *Search) Run(ctx context.Context, study refs.Study, by refs.Actor, q SearchRequest) (Outcome, error) {
	raw, err := json.Marshal(q)
	if err != nil {
		return Outcome{}, err
	}
	if err = refs.Reserved(raw, nil); err != nil {
		return Outcome{}, err
	}
	if q.Filters == nil {
		q.Filters = map[string]string{} // the same search as one with none
	}
	out, release, err := s.claim(ctx, study, by, q)
	if err != nil || release == nil {
		return out, err
	}
	defer release()
	r, err := s.Adapters[q.Library].Search(ctx, out.Job, q.Query)
	if err != nil {
		out.State = Unverified
		return out, s.Ledger.Lost(out.Job)
	}
	return s.finish(study, by, out, q.Query, r)
}

// claim finds the job of a request, or makes it. Only a caller that gets a release
// has to send it. What is checked and recorded before a query leaves says nothing
// about one that left already, so a repeat goes by the ledger alone.
func (s *Search) claim(ctx context.Context, study refs.Study, by refs.Actor, q SearchRequest) (out Outcome, release func(), err error) {
	query, err := refs.Digest(q.Query.Query)
	if err != nil {
		return out, nil, err
	}
	filters, err := refs.Digest(q.Filters)
	if err != nil {
		return out, nil, err
	}
	parent, _ := by.Seat()
	task := Task{RequestID: q.RequestID, Study: study, Parent: parent, Library: q.Library,
		QuerySHA256: query, FiltersSHA256: filters, Disciplines: []string{q.Discipline}}
	out.Job, out.State, err = s.Ledger.Find(task)
	if err != nil {
		return out, nil, err
	}
	if out.Job == "" || out.State == Prepared {
		a := s.Adapters[q.Library]
		if a == nil || !slices.Contains(a.Describe().Disciplines, q.Discipline) {
			return out, nil, refuse("out_of_scope")
		}
		if blank(q.Query.Query) {
			return out, nil, invalid("query")
		}
		same, err := s.Ledger.Open(task)
		if err != nil {
			return out, nil, err
		}
		for _, job := range same {
			if _, err = s.Settle(study, job); err != nil {
				return out, nil, err
			}
		}
		if task.Egress, err = s.Guard(study, by, q.RequestID, q.Query); err != nil {
			return out, nil, err
		}
		if out.Job, out.State, err = s.Ledger.Register(ctx, task); err != nil {
			return out, nil, err
		}
	}
	if out.State == Prepared {
		if release, err = s.Ledger.Send(ctx, out.Job); err != nil {
			return out, nil, err
		}
		if release != nil {
			out.State = Sent
			return out, release, nil
		}
		// Somebody else did something with it since.
		if _, out.State, err = s.Ledger.Find(task); err != nil {
			return out, nil, err
		}
	}
	out, err = s.stored(study, out)
	return out, nil, err
}

func (s *Search) stored(study refs.Study, out Outcome) (Outcome, error) {
	err := s.Store.Read(study, func(r *Reader) error {
		o, err := r.Latest("search", out.Job)
		if isMissing(err) {
			return nil
		}
		if err == nil {
			_, err = ReadRecord(o)
		}
		if err == nil {
			out.Record = &o
		}
		return err
	})
	return out, err
}

// finish stores the results before it settles the job, so a job that has a
// receipt always has its results. A reply that leaves something open is not
// taken for one that found nothing.
func (s *Search) finish(study refs.Study, by refs.Actor, out Outcome, q Query, found Results) (Outcome, error) {
	out.State = Unverified
	if !found.settles() {
		return out, s.Ledger.Lost(out.Job)
	}
	req := refs.Request{Study: study, ID: "results-" + out.Job, Op: "search", Body: out.Job, By: by, Locks: []refs.Lock{refs.Library}}
	r, err := s.Store.Journal.Write(req, func(tx *refs.Tx) error {
		rec, err := s.Store.At(&tx.View).record(q, found)
		if err != nil {
			return err
		}
		rec.Job, rec.At = out.Job, s.Now().UTC()
		return s.Store.At(&tx.View).put(tx, "search", out.Job, 0, rec)
	})
	if err != nil {
		return out, errors.Join(err, s.Ledger.Lost(out.Job))
	}
	out.Record = &r.Outputs[0]
	return s.settle(out)
}

func (s *Search) settle(out Outcome) (Outcome, error) {
	rec, err := ReadRecord(*out.Record)
	if err != nil {
		return out, err
	}
	state, err := s.Ledger.Finish(out.Job, Receipt{out.Record.Ref.SHA256, rec.Usage, rec.ProviderRequestID})
	if err == nil {
		out.State = state
	}
	return out, err
}

func (r *Reader) record(q Query, found Results) (Record, error) {
	rec := Record{Query: q, Results: []Listing{}, NotObtained: []string{}, Usage: found.Usage, ProviderRequestID: found.ProviderRequestID}
	if rec.Filters == nil {
		rec.Filters = map[string]string{}
	}
	known := map[string]refs.Ref{}
	all, err := r.latest("source")
	if err != nil {
		return rec, err
	}
	for _, o := range all {
		s, err := r.Source(o.Ref)
		if err != nil {
			return rec, err
		}
		if s.DOI != "" {
			known[strings.ToLower(s.DOI)] = o.Ref
		}
	}
	for _, h := range found.Hits {
		if !one(h.Access, "full", "abstract", "none") {
			return rec, invalid("access")
		}
		l := Listing{Title: h.Title, DOI: h.DOI, Access: h.Access}
		if ref, ok := known[strings.ToLower(h.DOI)]; ok {
			l.Source = &ref
		}
		if h.Access == "none" {
			rec.NotObtained = append(rec.NotObtained, h.Title)
		}
		rec.Results = append(rec.Results, l)
	}
	return rec, nil
}

// Pending is a job of the ledger whose request may have been lost.
type Pending struct {
	Job   string
	Study refs.Study
	By    refs.Actor
	Query Query
}

// Settle closes a search that was sent by its results, if they are stored and
// only the receipt is missing. It asks no database. One that somebody still works
// on is left to them.
func (s *Search) Settle(study refs.Study, job string) (Outcome, error) {
	out, release, err := s.take(study, job)
	if release != nil {
		release()
	}
	return out, err
}

// take does so, and holds the search if it is still open after that.
func (s *Search) take(study refs.Study, job string) (Outcome, func(), error) {
	release, state, err := s.Ledger.Hold(job)
	if err != nil {
		return Outcome{Job: job, State: state}, nil, err
	}
	if release == nil {
		out, err := s.stored(study, Outcome{Job: job, State: state})
		return out, nil, err
	}
	out, err := s.SettleHeld(study, job, state)
	if err == nil && out.Record == nil && one(out.State, Sent, Unverified, Unsettled) {
		return out, release, nil
	}
	release()
	return out, nil, err
}

// SettleHeld is Settle for a caller that holds the search, and goes on holding it.
func (s *Search) SettleHeld(study refs.Study, job, state string) (Outcome, error) {
	out, err := s.stored(study, Outcome{Job: job, State: state})
	if err == nil && out.Record != nil && one(state, Sent, Unverified, Unsettled) {
		return s.settle(out)
	}
	return out, err
}

// Reconcile finds out what became of a request that was sent, and never sends
// it again. Without lookup it stays unverified until the researcher supplies
// evidence from the provider. A request that somebody still works on is left to
// them: the database may not have it yet, and would say that it never came. One
// that came to its end before it could be held keeps that end.
func (s *Search) Reconcile(ctx context.Context, p Pending) (Outcome, error) {
	out, release, err := s.take(p.Study, p.Job)
	if err != nil || release == nil {
		return out, err
	}
	defer release()
	out.State = Unverified
	a := s.Adapters[p.Query.Library]
	if a == nil {
		out.State = AwaitingAdapter
		return out, nil
	}
	if err = s.Ledger.Lost(p.Job); err != nil || !a.Describe().Lookup {
		return out, err
	}
	known, found, err := a.Lookup(ctx, p.Job)
	if err != nil {
		return out, nil // no answer is no evidence either way
	}
	switch known {
	case Found:
		return s.finish(p.Study, p.By, out, p.Query, found)
	case NotAccepted:
		sha, err := refs.Digest(map[string]any{"state": known, "results": found})
		if err != nil {
			return out, err
		}
		now := a.Describe() // after the answer, which may come from a record that is gone
		state, err := s.Ledger.NotRun(p.Job, LookupNotFound{now.ID, now.Records, p.Job, s.Now().UTC(), sha})
		if err == nil {
			out.State = state
		}
		return out, err
	}
	return out, nil
}

// Screened says whether the study uses a result, by its place in the record.
type Screened struct {
	Result   int    `json:"result"`
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

// screens says whether a list decides about results of a search that found n, about
// each once and with a reason.
func screens(list []Screened, n int) bool {
	seen := map[int]bool{}
	for _, x := range list {
		if x.Result < 0 || x.Result >= n || seen[x.Result] || !one(x.Decision, "include", "exclude") || blank(x.Reason) {
			return false
		}
		seen[x.Result] = true
	}
	return true
}

// Screening reads what was made of the results of a search.
func (rec Record) Screening(o refs.Object) error {
	list, err := refs.Exact[[]Screened](o.Content)
	if err == nil && list == nil || err == nil && !screens(list, len(rec.Results)) {
		err = refs.ErrDamaged
	}
	return err
}

type ScreeningRequest struct {
	Head
	Results []Screened `json:"results"`
}

// SaveScreening stores a version of the screening of a search, whose id it has.
func (s *Store) SaveScreening(study refs.Study, by refs.Actor, q ScreeningRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "screening", q, func(r *Reader) (any, error) {
		o, err := r.Latest("search", q.ID)
		if err != nil {
			return nil, err
		}
		rec, err := ReadRecord(o)
		if err != nil {
			return nil, err
		}
		if !screens(q.Results, len(rec.Results)) {
			return nil, invalid("results")
		}
		return append([]Screened{}, q.Results...), nil // none is not null, which says nothing
	})
}

// Scripted answers from a synthetic script. It stands in for a database until
// a real adapter is installed.
type Scripted struct {
	About   Describe
	Answers map[string]Results // by the words of the query, one without hits too
	Lose    map[string]bool    // queries whose answer is lost on the way back
	// Taken is a folder of its own that remembers which requests arrived and what
	// the reply was, as a provider does. Without it, or without the whole of it,
	// nobody can say that one never did. BeginArrivals prepares it.
	Taken *os.Root

	mu       sync.Mutex // held from taking a request until its reply is stored
	requests int
	stage    func(string) // for tests, while a reply is stored
}

var (
	errUnscripted  = errors.New("剧本没有登记这个检索式的回复")
	errForgotten   = errors.New("没有完整保存已收到的请求，无法判断")
	errTakenBefore = errors.New("这个请求编号已经收到过一次")
)

func (s *Scripted) Describe() Describe {
	about := s.About
	about.Records = ""
	if about.Lookup && s.Taken != nil {
		about.Records = arrivalsName(s.Taken)
	}
	return about
}

func (s *Scripted) Search(_ context.Context, clientToken string, q Query) (Results, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests++
	answer, ok := s.Answers[q.Query]
	if !ok {
		return Results{}, errUnscripted
	}
	if s.Taken != nil {
		release, err := lockArrivals(s.Taken)
		if err != nil {
			return Results{}, err
		}
		defer release()
		if err = arrive(s.Taken, clientToken); err != nil {
			return Results{}, err
		}
		if err = fs.Publish(s.Taken, takenName(clientToken), answer, s.stage); err != nil {
			return Results{}, err
		}
	}
	if s.Lose[q.Query] {
		return Results{}, io.ErrUnexpectedEOF
	}
	return answer, nil
}

func (s *Scripted) Lookup(_ context.Context, clientToken string) (string, Results, error) {
	switch {
	case !s.About.Lookup:
		return "", Results{}, errors.ErrUnsupported
	case s.Taken == nil:
		return "", Results{}, errForgotten
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := lockArrivals(s.Taken)
	if err != nil {
		return "", Results{}, errors.Join(errForgotten, err)
	}
	defer release()
	_, tokens, err := readArrivals(s.Taken)
	if err != nil {
		return "", Results{}, errors.Join(errForgotten, err)
	}
	var answer Results
	err = fs.Read(s.Taken, takenName(clientToken), &answer)
	arrived := slices.Contains(tokens, clientToken)
	switch {
	case arrived && err == nil:
		return Found, answer, nil
	case !arrived && errors.Is(err, os.ErrNotExist):
		return NotAccepted, Results{}, nil
	}
	return "", Results{}, errors.Join(errForgotten, err)
}

func takenName(clientToken string) string { return fs.Hash([]byte(clientToken)) + ".json" }

// Requests is the number of requests that reached the script.
func (s *Scripted) Requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}
