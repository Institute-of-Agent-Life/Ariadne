package reasoning

import (
	"errors"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Frozen is the rejection that a request answers, with the grounds as they were.
type Frozen struct {
	Decision       string `json:"decision"`
	DecisionSHA256 string `json:"decision_sha256"`
	ReasonsVersion int    `json:"reasons_version"`
	ReasonsSHA256  string `json:"reasons_sha256"`
}

// Address says with what one ground is answered.
type Address struct {
	Reason   string   `json:"reason"`
	Evidence []string `json:"evidence"`
	Argument string   `json:"argument"`
}

type ReopenRequest struct {
	RequestID string    `json:"request_id"`
	Rejection Frozen    `json:"rejection"`
	Addresses []Address `json:"addresses"`
}

// Mention is one place of a request that brings nothing new, and why.
type Mention struct {
	Reason   string `json:"reason"`
	Evidence string `json:"evidence"`
	Why      string `json:"why"` // considered, earlier_request or repeated
}

// Tally counts what a request brings. Several materials of one work are one
// study, and a work that was considered before is no independent finding.
type Tally struct {
	Materials  int       `json:"materials"`
	Studies    int       `json:"studies"`
	New        []string  `json:"new"`
	Duplicates []Mention `json:"duplicate_material"`
	SameWork   []string  `json:"same_work_as_considered"`
}

// Pinned is the version of a material that a request was made with.
type Pinned struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
}

type Reopening struct {
	placed
	Rejection Frozen     `json:"rejection"`
	Addresses []Address  `json:"addresses"`
	Evidence  []Pinned   `json:"evidence"`
	Material  Tally      `json:"material"`
	Initiator refs.Actor `json:"initiator"`
	At        time.Time  `json:"at"`
}

// The states of a request.
const (
	Pending   = "pending_researcher"
	Confirmed = "confirmed"
	Declined  = "declined"
	Withdrawn = "withdrawn"
	Expired   = "expired"
)

// closing is a line of the log of a request.
type closing struct {
	Seq    int        `json:"seq"`
	State  string     `json:"state"`
	Reason string     `json:"reason"`
	Actor  refs.Actor `json:"actor"`
	At     time.Time  `json:"at"`
}

// Reopened is a request with what became of it.
type Reopened struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
	Reopening
	Status string `json:"status"`
	// Reason is why it was declined or withdrawn, or what made it expire.
	Reason       string        `json:"reason,omitempty"`
	Confirmation *Confirmation `json:"confirmation,omitempty"`
}

// tally finds out what is new in a request. Only the requests about the same
// rejection that still stand have used a material up.
func (o *op) tally(decision string, list []Address) (Tally, []Pinned, error) {
	t, pins := Tally{New: []string{}, Duplicates: []Mention{}, SameWork: []string{}}, []Pinned{}
	files, works, err := o.considered(decision)
	if err != nil {
		return t, nil, err
	}
	used := map[string]bool{}
	for _, id := range o.ids(reopening) {
		old, _, err := held[Reopening](o.recorded(reopening, id, 1))
		if err != nil {
			return t, nil, err // it can have been about this rejection
		}
		if old.Rejection.Decision != decision {
			continue
		}
		if old, _, err = load[Reopening](o, reopening, id, 1); err != nil {
			return t, nil, err
		}
		status, _, err := o.status(id, old)
		if err != nil {
			return t, nil, err
		}
		if one(status, Pending, Confirmed) {
			for _, a := range old.Addresses {
				for _, e := range a.Evidence {
					used[e] = true
				}
			}
		}
	}
	studies := map[string]bool{}
	for _, a := range list {
		here := map[string]bool{}
		for _, id := range a.Evidence {
			m, err := o.material(id)
			if err != nil {
				return t, nil, err
			}
			if !slices.ContainsFunc(pins, func(p Pinned) bool { return p.ID == id }) {
				pins = append(pins, Pinned{id, m.Version, m.SHA256})
			}
			why := ""
			switch {
			case files[m.File.SHA256]:
				why = "considered"
			case used[id]:
				why = "earlier_request"
			case here[id]:
				why = "repeated"
			}
			here[id] = true
			if why != "" {
				t.Duplicates = append(t.Duplicates, Mention{a.Reason, id, why})
				continue
			}
			// One material may answer several grounds. It is still one.
			if !slices.Contains(t.New, id) {
				t.New = append(t.New, id)
				studies[m.Work.ID] = true
				if works[m.Work.ID] {
					t.SameWork = append(t.SameWork, id)
				}
			}
		}
	}
	t.Materials, t.Studies = len(t.New), len(studies)
	return t, pins, nil
}

// stands makes sure that a rejection is in force and that its grounds are those
// that a request answers.
func (o *op) stands(f Frozen) (Rejection, error) {
	r, err := o.rejection(f.Decision)
	switch {
	case err != nil:
	case r.WithdrawnBy != "":
		err = ErrWithdrawn
	case r.DecisionSHA256 != f.DecisionSHA256:
		err = refs.ErrDigest
	case r.Version != f.ReasonsVersion || r.SHA256 != f.ReasonsSHA256:
		err = ErrReasons
	}
	return r, err
}

// Reopen asks the researcher to look at a rejected direction again. A request
// without anything new is refused.
func (s *Store) Reopen(study refs.Study, by refs.Actor, q ReopenRequest) (Reopened, error) {
	id := newID("r", q.RequestID, study)
	_, err := s.write(s.Journal.Write, s.request(study, by, q.RequestID, "reopen", q), func(o *op) error {
		r, err := o.stands(q.Rejection)
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, a := range q.Addresses {
			known := slices.ContainsFunc(r.Reasons.Reasons, func(x Reason) bool { return x.ID == a.Reason })
			if !known || seen[a.Reason] || len(a.Evidence) == 0 || blank(a.Argument) {
				return invalid("addresses")
			}
			seen[a.Reason] = true
		}
		if len(seen) == 0 {
			return invalid("addresses")
		}
		t, pins, err := o.tally(q.Rejection.Decision, q.Addresses)
		if err != nil {
			return err
		}
		if t.Materials == 0 {
			no := *ErrDuplicate
			no.Material = &t
			return &no
		}
		for _, p := range pins {
			if _, err = o.cited(p.ID); err != nil {
				return err
			}
		}
		return o.put(reopening, id, 0, Reopening{o.here(), q.Rejection, q.Addresses, pins, t, by, o.now.At})
	})
	if err != nil {
		return Reopened{}, err
	}
	return s.Reopening(study, id)
}

// reopening reads a request and works out its state.
func (o *op) reopening(id string) (Reopened, error) {
	x, sha, err := load[Reopening](o, reopening, id, 1)
	if err != nil {
		return Reopened{}, err
	}
	out := Reopened{ID: id, SHA256: sha, Reopening: x}
	if out.Status, out.Reason, err = o.status(id, x); err == nil && out.Status == Confirmed {
		var c Confirmation
		c, err = o.confirmation(id)
		out.Confirmation = &c
	}
	return out, err
}

// status does not look at what a confirmation came to.
func (o *op) status(id string, x Reopening) (status, reason string, err error) {
	ends, err := events[closing](o, reopened, id)
	if err != nil {
		return "", "", err
	}
	if o.latest(confirmed, id) > 0 {
		return Confirmed, "", nil
	}
	if len(ends) > 0 {
		return ends[0].State, ends[0].Reason, nil
	}
	_, err = o.stands(x.Rejection)
	if no := (*Refusal)(nil); errors.As(err, &no) {
		return Expired, no.Code, nil
	}
	return Pending, "", err
}

func (s *Store) Reopening(study refs.Study, id string) (x Reopened, err error) {
	err = s.read(study, func(o *op) error { x, err = o.reopening(id); return err })
	return x, err
}

func (s *Store) Reopenings(study refs.Study) (list []Reopened, bad []Damaged, err error) {
	err = s.read(study, func(o *op) error { list, bad = each(o, reopening, o.reopening); return nil })
	return list, bad, err
}

type CloseRequest struct {
	RequestID string `json:"request_id"`
	Reason    string `json:"reason"`
}

// Decline is the answer of the researcher.
func (s *Store) Decline(study refs.Study, by refs.Actor, id string, q CloseRequest) (Reopened, error) {
	if !by.IsResearcher() {
		return Reopened{}, refs.ErrIdentity
	}
	return s.end(study, by, id, Declined, q)
}

// WithdrawRequest is for whoever made the request.
func (s *Store) WithdrawRequest(study refs.Study, by refs.Actor, id string, q CloseRequest) (Reopened, error) {
	return s.end(study, by, id, Withdrawn, q)
}

func (s *Store) end(study refs.Study, by refs.Actor, id, state string, q CloseRequest) (Reopened, error) {
	if !fs.ID(id) || blank(q.Reason) {
		return Reopened{}, invalid("reason")
	}
	_, err := s.write(s.Journal.Write, s.request(study, by, q.RequestID, "reopen."+state, []any{id, q}), func(o *op) error {
		x, err := o.reopening(id)
		switch {
		case err != nil:
			return err
		case state == Withdrawn && x.Initiator != by:
			return refs.ErrIdentity
		case x.Status != Pending:
			return ErrSettled
		}
		return o.add(reopened, id, func(seq int) any { return closing{seq, state, q.Reason, by, o.now.At} })
	})
	if err != nil {
		return Reopened{}, err
	}
	return s.Reopening(study, id)
}
