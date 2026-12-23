package verify

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// States of a use.
const (
	reserved = "reserved"
	consumed = "consumed"
	released = "released"
	settled  = "settled"
)

// Use is one line of the ledger: one time that the data were asked for. All but
// a released one count against the authorization.
type Use struct {
	N             int       `json:"n"`
	RequestID     string    `json:"request_id"`
	RequestSHA256 string    `json:"request_sha256"`
	Job           string    `json:"job"`
	Protocol      string    `json:"protocol"`
	Version       int       `json:"version"`
	Arm           string    `json:"arm"`
	Authorization string    `json:"authorization"`
	Slot          string    `json:"slot"`
	State         string    `json:"state"`
	Reserved      Moment    `json:"reserved"`
	Consumed      *Moment   `json:"consumed"`
	Order         int       `json:"order"` // what was seen before the data were given out
	PublishAt     time.Time `json:"publish_at"`
	Started       bool      `json:"started"`
	CostReserved  int64     `json:"cost_reserved"`
	CostActual    *int64    `json:"cost_actual"`
	Result        bool      `json:"result"`
	Run           string    `json:"run"`
	Reason        string    `json:"reason"`
}

// open says that a use ended before anything about the data could matter, so
// that everybody may know it at once.
func (u Use) open() bool { return u.State == released && u.Consumed == nil }

// nth is the place of a use among those of its arm.
func (u Use) nth() int {
	n, _ := strconv.Atoi(strings.TrimPrefix(u.Slot, u.Arm+"-"))
	return n
}

func usesDir(study refs.Study, protocol string) string {
	return path.Join("protocols", study.Dir(), protocol, "uses")
}
func (u Use) file(study refs.Study) string {
	return path.Join(usesDir(study, u.Protocol), u.Authorization, fmt.Sprintf("%d.json", u.N))
}

// uses reads the ledger of a protocol. Those of one arm are in the order in which
// the data were asked for.
func (o *op) uses(id string) ([]Use, error) {
	if x, ok := o.used[id]; ok {
		return x, nil
	}
	dir := usesDir(o.Study, id)
	grants, err := o.store.names(dir)
	if err != nil {
		return nil, err
	}
	out := []Use{}
	for _, grant := range grants {
		files, err := o.store.names(path.Join(dir, grant))
		if err != nil {
			return nil, err
		}
		for n := range files {
			u := Use{Protocol: id, Authorization: grant, N: n + 1}
			name := u.file(o.Study)
			if err = fs.Read(o.store.root(), name, &u); err != nil {
				return nil, errors.Join(err, missing(err))
			}
			if u.file(o.Study) != name || armOf(u.Slot) != u.Arm || u.nth() < 1 {
				return nil, refs.ErrDamaged
			}
			out = append(out, u)
		}
	}
	slices.SortFunc(out, func(a, b Use) int {
		return cmp.Or(cmp.Compare(a.Version, b.Version), cmp.Compare(a.Arm, b.Arm), cmp.Compare(a.nth(), b.nth()))
	})
	o.used[id] = out
	return out, nil
}

// missing turns a hole in the numbers of a ledger into damage.
func missing(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return refs.ErrDamaged
	}
	return nil
}

// find looks for a use in all the protocols of the study.
func (o *op) find(is func(Use) bool) (*Use, error) {
	ids, err := o.IDs("protocol")
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		all, err := o.uses(id)
		if err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(all, is); i >= 0 {
			return &all[i], nil
		}
	}
	return nil, nil
}

// Mark is what can be said about something on the disk.
type Mark string

const (
	Absent     Mark = "absent"
	Present    Mark = "present"
	Unreadable Mark = "unreadable"
)

// Facts are what the job layer knows of a job. Process is present while any
// process of it is left.
type Facts struct {
	Registered bool
	Started    Mark
	Process    Mark
	Receipt    *Receipt
	CostMicros *int64 // as far as it is known
	Stop       string // why it was stopped before it started
}

// Receipt is how a run ended. Result says that it gave a result to go by.
type Receipt struct {
	Run        string
	Result     bool
	CostMicros int64
}

// Work is what the ledger needs of the job layer. It is asked with the dispatch
// lock held.
type Work interface {
	Facts(job string) (Facts, error)
}

// Verdict is what the facts mean for a use. Hold leaves it as it is, and Unknown
// does so until somebody has looked.
type Verdict string

const (
	Hold    Verdict = "hold"
	Unknown Verdict = "unknown"
	Free    Verdict = released
	Settle  Verdict = settled
)

// judge is the only place that decides what became of a use.
func judge(state string, f Facts) Verdict {
	switch {
	case state != reserved && state != consumed:
		return Hold
	case state == reserved && !f.Registered:
		return Free
	case f.Started != Absent && f.Started != Present:
		return Unknown
	case f.Started == Absent && f.Process == Absent:
		return Free
	case f.Started == Absent && f.Process == Present:
		return Hold
	case state == reserved: // it cannot have started
		return Unknown
	case f.Started == Present && f.Receipt != nil:
		return Settle
	case f.Process == Present:
		return Hold
	case f.Started == Present && f.Process == Absent:
		return Settle
	}
	return Unknown
}

type RunRequest struct {
	RequestID     string `json:"request_id"`
	ID            string `json:"id"`
	Version       int    `json:"version"`
	Authorization string `json:"authorization"`
}

// Dispatched is all that anybody hears of a run until it is published.
type Dispatched struct {
	Slot      string    `json:"slot"`
	PublishAt time.Time `json:"publish_at"`
}

// Reserve takes one of the attempts for a job that is about to be registered.
// The caller holds the dispatch lock, and its registration is what commits the
// dispatch: a reservation without a job is given back. A repeated request gets
// its first answer, whatever has happened to the authorization since.
func (s *Store) Reserve(study refs.Study, by refs.Actor, job string, q RunRequest) (Dispatched, error) {
	var out Dispatched
	if !by.IsResearcher() {
		return out, refs.ErrIdentity
	}
	if s.Work == nil {
		return out, design.ErrNotWired
	}
	if !fs.ID(q.RequestID) || !fs.ID(job) {
		return out, refs.ErrInvalid
	}
	sha, err := refs.Digest(q)
	if err != nil {
		return out, err
	}
	err = s.direct(study, func(o *op) error {
		if err := o.returnUnregistered(job); err != nil {
			return err
		}
		old, err := o.find(func(u Use) bool { return u.RequestID == q.RequestID })
		if err != nil {
			return err
		}
		if old != nil {
			if old.RequestSHA256 != sha {
				return ErrConflict
			}
			out = Dispatched{old.Slot, old.PublishAt}
			return nil
		}
		u, err := o.reserve(q)
		if err != nil {
			return err
		}
		u.RequestID, u.RequestSHA256, u.Job = q.RequestID, sha, job
		out = Dispatched{u.Slot, u.PublishAt}
		return o.record(*u)
	})
	return out, err
}

// returnUnregistered gives back what was reserved for jobs that do not exist. Only
// a dispatch reserves, and the caller holds its lock, so none can be on its way.
func (o *op) returnUnregistered(job string) error {
	for {
		u, err := o.find(func(u Use) bool { return u.State == reserved && u.Job != job && !o.registered(u.Job) })
		if err != nil || u == nil {
			return err
		}
		u.forget()
		if err = o.record(*u); err != nil {
			return err
		}
	}
}

// forget gives back what nobody was told about, so that the request can start
// over.
func (u *Use) forget() {
	u.State, u.Reason, u.RequestID, u.RequestSHA256 = released, "not_registered", "", ""
}

func (o *op) registered(job string) bool {
	f, err := o.store.Work.Facts(job)
	return err != nil || f.Registered
}

func (o *op) record(u Use) error {
	delete(o.used, u.Protocol)
	delete(o.states, versioned(u.Protocol, u.Version))
	if err := o.store.replace(u.file(o.Study), u); err != nil {
		return err
	}
	o.store.point(u.State)
	return nil
}

func (o *op) reserve(q RunRequest) (*Use, error) {
	x, err := o.state(q.ID, q.Version)
	if err != nil {
		return nil, err
	}
	if err = x.can("arm"); err != nil {
		return nil, err
	}
	arm, ok := x.granted(q.Authorization)
	if !ok {
		return nil, ErrStale
	}
	a := x.arm(arm)
	if err = o.guard(x, a); err != nil {
		return nil, err
	}
	// Each of these leaves the arm ready. The first that applies says why.
	switch {
	case a.state == running:
		return nil, ErrReconciling
	case a.state == done || a.state == abandoned:
		return nil, ErrPhase
	case a.left() <= 0:
		return nil, ErrExhausted
	case a.state != authorized:
		return nil, ErrEligibility
	}
	if err = o.stands(x, a); err != nil {
		return nil, err
	}
	n, err := o.store.names(path.Join(usesDir(o.Study, q.ID), q.Authorization))
	if err != nil {
		return nil, err
	}
	g := a.authorization
	return &Use{N: len(n) + 1, Protocol: q.ID, Version: q.Version, Arm: arm, Authorization: g.ID, Slot: fmt.Sprintf("%s-%d", arm, len(a.uses)+1),
		State: reserved, Reserved: o.now, PublishAt: o.now.At.Add(time.Duration(g.Caps.Minutes) * time.Minute), CostReserved: g.Caps.CostMicros}, nil
}

// stands compares what an authorization covers with what is there now.
func (o *op) stands(x *state, a *armState) error {
	g, arm := a.authorization, x.p.arm(a.id)
	if !o.now.Trusted {
		return ErrClock
	}
	_, sha, err := o.binding(x, *arm, g.Caps)
	if err != nil {
		return err
	}
	if sha != g.BindingSHA256 || !same(g.bound, x.bound(*arm, g.Caps)) {
		return ErrStale
	}
	return o.mayStart(x)
}

// change moves the use of a job. The caller holds the dispatch lock.
func (s *Store) change(study refs.Study, job string, fn func(*op, *Use) error) error {
	return s.direct(study, func(o *op) error {
		u, err := o.find(func(u Use) bool { return u.Job == job && u.RequestID != "" })
		if err != nil {
			return err
		}
		if u == nil {
			return refs.ErrNotFound
		}
		old := *u
		if err = fn(o, u); err != nil || same(old, *u) {
			return err
		}
		return o.record(*u)
	})
}

// Consume is the last check before a job gets the data. What is seen before it
// can still stop the job, and what is seen after it was seen during the run.
func (s *Store) Consume(study refs.Study, job string) error {
	return s.change(study, job, func(o *op, u *Use) error {
		if u.State == consumed {
			return nil
		}
		if u.State != reserved {
			return ErrPhase
		}
		x, a, err := o.holder(u)
		if err != nil {
			return err
		}
		if err = o.stands(x, a); err != nil {
			return err
		}
		now, err := o.current(x)
		if err != nil {
			return err
		}
		if now.worse(a.authorization.Eligibility) {
			return ErrEligibility
		}
		h, err := o.history()
		u.State, u.Consumed, u.Order = consumed, &o.now, len(h.order)
		return err
	})
}

// holder gives the version and the arm of a use whose authorization stands.
func (o *op) holder(u *Use) (*state, *armState, error) {
	x, err := o.state(u.Protocol, u.Version)
	if err != nil {
		return nil, nil, err
	}
	arm, ok := x.granted(u.Authorization)
	switch {
	case !ok:
		return nil, nil, refuse("revoked")
	case !o.now.At.Before(u.PublishAt):
		return nil, nil, refuse("expired")
	}
	return x, x.arm(arm), nil
}

// Check is asked once more when the private copy is ready, before a script
// starts. What the job layer knows it checks by itself.
func (s *Store) Check(study refs.Study, job string) error {
	return s.change(study, job, func(o *op, u *Use) error {
		if u.State != consumed {
			return ErrPhase
		}
		_, _, err := o.holder(u)
		return err
	})
}

// Reconcile brings the ledger in line with what became of a job. It is the only
// way in which a use is given back or settled, so that the end of a run, its
// supervisor and the recovery after a crash all come to the same. The caller
// holds the dispatch lock and does the same to the money.
func (s *Store) Reconcile(study refs.Study, job string) (Verdict, error) {
	if s.Work == nil {
		return Unknown, design.ErrNotWired
	}
	out := Hold
	err := s.change(study, job, func(o *op, u *Use) error {
		f, err := s.Work.Facts(job)
		if err != nil {
			f = Facts{Registered: true, Started: Unreadable, Process: Unreadable}
		}
		out = judge(u.State, f)
		switch out {
		case Free:
			if !f.Registered {
				u.forget()
				break
			}
			u.State, u.Reason = released, "not_started"
			if f.Stop != "" {
				u.Reason = f.Stop
			}
		case Settle:
			u.State, u.Started, u.Reason = settled, true, "interrupted"
			cost := u.CostReserved
			if f.CostMicros != nil {
				cost = *f.CostMicros
			}
			if r := f.Receipt; r != nil {
				u.Reason, u.Run, u.Result, cost = "receipt", r.Run, r.Result, r.CostMicros
			}
			u.CostActual = &cost
		}
		return nil
	})
	return out, err
}
