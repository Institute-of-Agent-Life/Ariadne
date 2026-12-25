package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// LibrarySearch is one query to a database of literature. It leaves the machine
// in the process that asked for it, so recovery cannot tell what became of it.
// Whoever has the database looks it up under the id of the job.
const LibrarySearch = "library_search"

// SearchBinding is what a search is registered as. The query itself stays in
// the record of what left the machine.
type SearchBinding struct {
	Study struct {
		ID        string    `json:"id"`
		Synthetic StudyKind `json:"synthetic"`
	} `json:"study"`
	Library       string   `json:"library"`
	QuerySHA256   string   `json:"query_sha256"`
	FiltersSHA256 string   `json:"filters_sha256"`
	Disciplines   []string `json:"disciplines"`
	Egress        string   `json:"egress"`
	Price         int64    `json:"price"` // of one request, as the database says
}

func (b Binding) searches() bool {
	var x SearchBinding
	return json.Unmarshal(b.Args, &x) == nil && b.ArgumentsSHA256 == sum(b.Args) && x.Study.ID != "" && x.Study.Synthetic != Unsaid && x.Library != "" &&
		x.QuerySHA256 != "" && x.FiltersSHA256 != "" && len(x.Disciplines) > 0 && x.Egress != ""
}

// Owner is the study that a search is for.
func (x SearchBinding) Owner() refs.Study {
	return refs.Study{ID: x.Study.ID, Synthetic: x.Study.Synthetic == Synthetic}
}

// same says that two searches ask for the same, whatever their requests are called.
func (x SearchBinding) same(y SearchBinding) bool {
	return x.Study == y.Study && x.Library == y.Library && x.QuerySHA256 == y.QuerySHA256 && x.FiltersSHA256 == y.FiltersSHA256
}

// OpenSearch refuses a search while nobody knows what became of an earlier one
// for the same. Sending it again could be paid for twice.
type OpenSearch struct{ Job string }

func (o *OpenSearch) Error() string {
	return fmt.Sprintf("同样的检索还有一笔没有查清（%s）。请先补上供应方的请求编号与用量，或接受重复执行与重复付费的风险", o.Job)
}
func (o *OpenSearch) Unwrap() error { return ErrUnverified }

// OpenSearches lists the searches for the same, other than that of a request,
// of which nobody knows yet what became.
func (s *Store) OpenSearches(request string, x SearchBinding) (ids []string, e error) {
	return ids, s.Locked(func() (e error) { ids, e = s.openSearches(ID(request), x); return e })
}

func (s *Store) openSearches(id string, x SearchBinding) (ids []string, e error) {
	list, e := s.Active()
	if e != nil {
		return nil, e
	}
	for _, j := range list {
		if j.ID == id || j.Kind != LibrarySearch || j.Exec != "started" && j.Exec != "unverified" {
			continue
		}
		if y, e := j.Search(); e != nil {
			return nil, errors.Join(&OpenSearch{j.ID}, e)
		} else if x.same(y) {
			ids = append(ids, j.ID)
		}
	}
	return ids, nil
}

// openSearch refuses if there is one. The caller holds dispatch.lock.
func (s *Store) openSearch(id string, x SearchBinding) error {
	ids, e := s.openSearches(id, x)
	if e == nil && len(ids) > 0 {
		e = &OpenSearch{ids[0]}
	}
	return e
}

// Asked is the price of one request to a database, as the database said last.
func (j *Job) Asked() (price int64, ok bool) {
	x, e := j.Search()
	if e != nil {
		return 0, false
	}
	if j.Price != nil {
		return *j.Price, true
	}
	return x.Price, true
}

// Search reads the binding of a literature search.
func (j *Job) Search() (x SearchBinding, e error) {
	if j.Kind != LibrarySearch || !j.searches() {
		return x, ErrConflict
	}
	return x, json.Unmarshal(j.Args, &x)
}

// Searched returns the job of a request, or nil. Another kind of work under the
// request is a conflict.
func (s *Store) Searched(request string) (j *Job, e error) {
	return j, s.Locked(func() (e error) { j, e = s.searched(request); return e })
}

func (s *Store) searched(request string) (*Job, error) {
	if !safe.MatchString(request) {
		return nil, ErrConflict
	}
	if e := s.RecoverLocked(); e != nil {
		return nil, e
	}
	if _, e := s.Conflict(ID(request)); !errors.Is(e, os.ErrNotExist) {
		return nil, errors.Join(ErrConflict, e)
	}
	j, e := s.Get(ID(request))
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if _, e = j.Search(); e != nil {
		return nil, e
	}
	return j, nil
}

// PrepareSearch registers a search and reserves what it may use. Whoever comes
// second gets the job of the first. Nothing is registered for a caller who gave
// up while it waited for the lock.
func (s *Store) PrepareSearch(ctx context.Context, b Binding, t Task) (j *Job, e error) {
	e = s.Locked(func() (e error) {
		if j, e = s.searched(b.RequestID); e != nil || j != nil {
			return e
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		x, e := (&Job{Binding: b}).Search()
		if e != nil {
			return e
		}
		if e = s.openSearch(ID(b.RequestID), x); e != nil {
			return e
		}
		j, _, e = s.Begin(b, t, "", 0, nil)
		return e
	})
	return j, e
}

// QuoteSearch asks for the price again while a search waits for the researcher. It
// stays the same search, and whoever agrees now agrees to that price.
func (s *Store) QuoteSearch(id string, price func() (int64, error)) (j *Job, e error) {
	return j, s.changeSearch(id, func(now *Job) error {
		j = now
		if j.Exec != "registered" || j.Waiting != "budget_confirm" {
			return nil // somebody went on with it
		}
		n, e := price()
		if e != nil {
			return e
		}
		if old, _ := j.Asked(); n == old {
			return nil
		}
		j.Price = &n
		return s.save(j, "waiting")
	})
}

// ResumeSearch goes on with a search whose cost the researcher confirmed.
func (s *Store) ResumeSearch(id string) (*Job, error) {
	return s.ContinueExternal(id, func(*Job) error { return nil })
}

// Parked says what a registration waits for, if it waits for the researcher.
func (j *Job) Parked() error {
	switch j.Waiting {
	case "budget_confirm":
		return ErrBudget
	case "paused":
		return ErrRisk
	}
	return nil
}

func (s *Store) changeSearch(id string, fn func(*Job) error) error {
	return s.change(id, func(j *Job) error {
		if _, e := j.Search(); e != nil {
			return e
		}
		return fn(j)
	})
}

// HoldSearch gives a search to its caller until it is released, or the process
// ends. It returns nil while somebody else has it.
func (s *Store) HoldSearch(id string) (release func(), e error) {
	if !safe.MatchString(id) {
		return nil, ErrConflict
	}
	l, e := s.lock("jobs/"+id+"/run.lock", true)
	if errors.Is(e, syscall.EWOULDBLOCK) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	return func() { l.Close() }, nil
}

// SendSearch lets one caller send a prepared search. Everything is asked again at
// the last moment, under the lock that starts work: whether the caller still
// wants it, whether the same is on its way already, the grant and the limits. So
// is ready, which writes down what the database says about itself. A price that
// nobody agreed to takes the search back to where it waits for the researcher, and
// any other refusal ends it. The caller holds the search until the answer is kept,
// so that nobody takes it for lost. Everybody else gets nil, or hears what the
// search waits for.
func (s *Store) SendSearch(ctx context.Context, id string, ready func(*Job) error) (release func(), e error) {
	e = s.changeSearch(id, func(j *Job) error {
		if j.Exec != "intent" {
			return j.Parked()
		}
		if e := s.sendable(ctx, j, ready); errors.Is(e, ErrBudget) {
			return errors.Join(e, s.askAgain(j))
		} else if e != nil {
			j.because(causeOf(e))
			return errors.Join(e, s.cancelUnstarted(j, true))
		}
		if release, e = s.HoldSearch(id); e != nil {
			return e
		}
		if release == nil {
			return ErrConflict // nobody has a reason to hold what was not sent
		}
		return s.start(j, "", now())
	})
	if e != nil && release != nil {
		release()
		release = nil
	}
	return release, e
}

func (s *Store) sendable(ctx context.Context, j *Job, ready func(*Job) error) error {
	// Reading the literature and the runs takes a while, so the caller is asked
	// before and after that.
	wanted := func() error {
		e := ctx.Err()
		if e != nil {
			j.because(Cause{Kind: CauseStopped})
		}
		return e
	}
	if e := s.StoppedLocked(j); e != nil {
		return e
	}
	if e := wanted(); e != nil {
		return e
	}
	x, e := j.Search()
	if e != nil {
		return e
	}
	if e = s.openSearch(j.ID, x); e != nil {
		return e
	}
	if e = ready(j); e == nil {
		e = s.review(j)
	}
	// Whoever gave up is not asked about anything that was found meanwhile.
	if gone := wanted(); gone != nil {
		return gone
	}
	return e
}

// askAgain lets the researcher confirm the cost of work that was about to start.
// What was reserved stays so.
func (s *Store) askAgain(j *Job) error {
	var g Grant
	if e := s.load(j.dir()+"grant.json", &g); e != nil || !g.matches(j) {
		return errors.Join(ErrUnverified, e)
	}
	if e := s.write(j.dir()+"pending-nonce.json", g.Nonce, false); e != nil {
		return e
	}
	j.Exec, j.Waiting = "registered", "budget_confirm"
	return s.save(j, "waiting")
}

// FinishSearch records the stored results of a search. Without an amount its
// cost stays open. The receipt has the amount, so whoever comes next can settle
// what this process does not get to.
func (s *Store) FinishSearch(id, results, provider string, amount *int64) error {
	if provider == "" || amount != nil && *amount < 0 {
		return ErrConflict
	}
	return s.changeSearch(id, func(j *Job) error {
		switch {
		case j.Exec == "exited" && j.Receipt != nil && j.Receipt.ReplySHA256 == results:
			if j.Accepted != provider {
				return ErrConflict
			}
		case j.Exec == "started" || j.Exec == "unverified":
			if j.Ended == "" {
				j.Ended = now()
			}
			j.Accepted = provider
			if e := s.finish(j, &Receipt{JobID: id, Outcome: "succeeded", ReplySHA256: results, Amount: amount}); e != nil {
				return e
			}
		default:
			return ErrConflict
		}
		if amount == nil || j.CostState == "settled" {
			return nil
		}
		return s.settle(j, provider, *amount)
	})
}

// closing lets the researcher end a search that nobody works on. That takes the
// id and the usage that the provider has for it, or the word that it may run and
// be paid for twice. Whoever asks the database holds the search too, so only one
// of the two decides.
func (s *Store) closing(j *Job, r Resolution, held bool) (release func(), e error) {
	paid := r.ProviderID != "" || r.Usage != nil
	switch {
	case !slices.Contains([]string{"started", "unverified", "exited"}, j.Exec):
		return nil, ErrConflict
	case strings.TrimSpace(r.Reason) == "" || paid && !r.ConfirmUsage || !paid && !r.AcceptRisk:
		return nil, ErrUnverified
	case r.NotFound || r.ExitEvidence != "" || r.Artifact != "":
		return nil, ErrUnverified
	}
	release = func() {}
	if !held {
		if release, e = s.HoldSearch(j.ID); e == nil && release == nil {
			e = ErrConflict
		}
	}
	if e == nil && j.Exec == "started" {
		// Whoever sent it is gone.
		j.Exec, j.CostState, j.Ended, j.Executed = "unverified", "unknown", now(), true
	}
	return release, e
}

// called says whether a provider knows the job by this id. A search that was lost
// has none yet, and its own id is not one.
func (j *Job) called(provider string) bool {
	if j.Kind == LibrarySearch && j.Accepted == "" {
		return strings.TrimSpace(provider) != "" && provider != j.ID
	}
	return provider != "" && provider == j.Accepted
}

// LoseSearch marks a search without an answer. One that came to its end in the
// meantime stays as it is.
func (s *Store) LoseSearch(id string) error {
	return s.changeSearch(id, func(j *Job) error {
		if j.Exec != "started" {
			return nil
		}
		return s.lost(j)
	})
}

// VoidSearch closes a search that the database never took, and gives back what
// it reserved. The evidence is kept with the job.
func (s *Store) VoidSearch(id string, evidence any) error {
	return s.changeSearch(id, func(j *Job) error {
		if j.Exec != "started" && j.Exec != "unverified" {
			return nil
		}
		if e := s.write(j.dir()+"lookup.json", evidence, false); e != nil {
			return e
		}
		j.Resolution = &Resolution{Outcome: "abandoned", NotFound: true, Reason: "数据库没有接收这次请求"}
		return s.abandon(j)
	})
}
