package jobs

import (
	"encoding/json"
	"errors"
	"os"
	"syscall"
)

// LibrarySearch is one query to a database of literature. It leaves the machine
// in the process that asked for it, so recovery cannot tell what became of it.
// Whoever has the database looks it up under the id of the job.
const LibrarySearch = "library_search"

// SearchBinding is what a search is registered as. The query itself stays in
// the record of what left the machine.
type SearchBinding struct {
	Study struct {
		ID        string `json:"id"`
		Synthetic bool   `json:"synthetic"`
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
	return json.Unmarshal(b.Args, &x) == nil && b.ArgumentsSHA256 == sum(b.Args) && x.Study.ID != "" && x.Library != "" &&
		x.QuerySHA256 != "" && x.FiltersSHA256 != "" && len(x.Disciplines) > 0 && x.Egress != ""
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
// second gets the job of the first.
func (s *Store) PrepareSearch(b Binding, t Task) (j *Job, e error) {
	e = s.Locked(func() (e error) {
		if j, e = s.searched(b.RequestID); e != nil || j != nil {
			return e
		}
		j, _, e = s.Begin(b, t, "", 0, nil)
		return e
	})
	return j, e
}

// ResumeSearch goes on with a search whose cost the researcher confirmed.
func (s *Store) ResumeSearch(id string) (*Job, error) {
	return s.ContinueExternal(id, func(*Job) error { return nil })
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

// SendSearch lets one caller send a prepared search. The grant and the
// limits are asked again at the last moment. What they refuse stays prepared,
// and nothing has left. The caller holds the search until the answer is kept, so
// that nobody takes it for lost. Everybody else gets nil.
func (s *Store) SendSearch(id string) (release func(), e error) {
	e = s.changeSearch(id, func(j *Job) error {
		if j.Exec != "intent" {
			return nil
		}
		if e := s.StoppedLocked(j); e != nil {
			return errors.Join(e, s.cancelUnstarted(j, true))
		}
		if e := s.review(j); e != nil {
			return e
		}
		if release, e = s.HoldSearch(id); e != nil {
			return e
		}
		if release == nil {
			return ErrConflict // nobody has a reason to hold what was not sent
		}
		return s.accept(j, j.ID)
	})
	if e != nil && release != nil {
		release()
		release = nil
	}
	return release, e
}

// FinishSearch records the stored results of a search. Without an amount its
// cost stays open.
func (s *Store) FinishSearch(id, results, provider string, amount *int64) error {
	return s.changeSearch(id, func(j *Job) error {
		switch {
		case j.Exec == "exited" && j.Receipt != nil && j.Receipt.ReplySHA256 == results:
		case j.Exec == "started" || j.Exec == "unverified":
			if j.Ended == "" {
				j.Ended = now()
			}
			if e := s.finish(j, &Receipt{JobID: id, Outcome: "succeeded", ReplySHA256: results}); e != nil {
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
