package verify

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	// Used is what the job was given, whatever came of it.
	Used         *Inputs `json:"used"`
	ReportSHA256 string  `json:"report_sha256"`
	// Token is another one after every change, so that what somebody agreed to can
	// be bound to how the use stood.
	Token string `json:"token"`
}

// Inputs are what an estimate comes from.
type Inputs struct {
	Analysis refs.Ref `json:"analysis"`
	Snapshot refs.Ref `json:"snapshot"`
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

// ledger lists the uses of a protocol, so that none can go missing or change
// unnoticed. It is written before the use. What a crash left out of the file of
// that use is here in full, with the digest that the file had before.
type ledger struct {
	Uses   []entry `json:"uses"`
	Last   *Use    `json:"last"`
	Before string  `json:"before"`
}

type entry struct {
	Authorization string `json:"authorization"`
	N             int    `json:"n"`
	Job           string `json:"job"`
	SHA256        string `json:"sha256"`
}

func (l ledger) find(u Use) int {
	return slices.IndexFunc(l.Uses, func(e entry) bool { return e.Authorization == u.Authorization && e.N == u.N })
}

func ledgerFile(study refs.Study, protocol string) string {
	return path.Join("protocols", study.Dir(), protocol, "ledger.json")
}

// ledger reads the list and holds the folder to it. There is one from the first
// authorization on.
func (o *op) ledger(id string) (ledger, error) {
	var l ledger
	err := fs.Read(o.store.root(), ledgerFile(o.Study, id), &l)
	if errors.Is(err, os.ErrNotExist) {
		granted, err := o.granted(id)
		if granted {
			err = refs.ErrDamaged
		}
		return ledger{}, err
	}
	if err == nil {
		err = o.whole(id, l)
	}
	if err != nil {
		return ledger{}, err
	}
	dir := usesDir(o.Study, id)
	if _, err = o.store.root().Lstat(dir); err != nil {
		return ledger{}, errors.Join(err, missing(err))
	}
	grants, err := o.store.names(dir)
	if err != nil {
		return ledger{}, err
	}
	for _, grant := range grants {
		files, err := o.store.names(path.Join(dir, grant))
		if err != nil {
			return ledger{}, err
		}
		for _, name := range files {
			if !slices.ContainsFunc(l.Uses, func(e entry) bool { return e.Authorization == grant && fmt.Sprintf("%d.json", e.N) == name }) {
				return ledger{}, refs.ErrDamaged
			}
		}
	}
	return l, nil
}

// whole holds the use that a list has in full to its own line, and to the file that
// is there: the one of that use, or the one that it was going to replace. Nothing is
// taken from it or written by it before.
func (o *op) whole(id string, l ledger) error {
	seen := []entry{}
	for _, e := range l.Uses {
		at := entry{Authorization: e.Authorization, N: e.N}
		if slices.Contains(seen, at) {
			return refs.ErrDamaged
		}
		seen = append(seen, at)
	}
	if l.Last == nil {
		if len(l.Uses) > 0 {
			return refs.ErrDamaged
		}
		return nil
	}
	b, err := json.Marshal(l.Last)
	if err != nil {
		return refs.ErrDamaged
	}
	i := l.find(*l.Last)
	if i < 0 || l.Last.Protocol != id || l.Uses[i].Job != l.Last.Job || l.Uses[i].SHA256 != fs.Hash(b) {
		return refs.ErrDamaged
	}
	_, sha, err := o.store.stored(l.Last.file(o.Study))
	if err == nil && sha != l.Uses[i].SHA256 && sha != l.Before {
		err = refs.ErrDamaged
	}
	return err
}

// granted reports whether a protocol was ever authorized.
func (o *op) granted(id string) (bool, error) {
	if o.grants == nil {
		list, err := o.IDs("authorization")
		if err != nil {
			return false, err
		}
		o.grants = append([]string{}, list...)
	}
	return slices.ContainsFunc(o.grants, func(g string) bool { return strings.HasPrefix(g, id+"/") }), nil
}

// open starts the ledger of a protocol.
func (o *op) open(id string) error {
	name := ledgerFile(o.Study, id)
	if _, err := o.store.root().Lstat(name); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := o.store.folder(usesDir(o.Study, id)); err != nil {
		return err
	}
	return o.store.replace(name, ledger{Uses: []entry{}})
}

// stored gives the content of a file and its digest, which is empty for none.
func (s *Store) stored(name string) ([]byte, string, error) {
	f, err := fs.File(s.root(), name, os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, "", err
	}
	return b, fs.Hash(b), nil
}

// uses reads the ledger of a protocol. Those of one arm are in the order in which
// the data were asked for.
func (o *op) uses(id string) ([]Use, error) {
	if x, ok := o.used[id]; ok {
		return x, nil
	}
	h, err := o.history()
	if err != nil {
		return nil, err
	}
	l, err := o.ledger(id)
	if err != nil {
		return nil, err
	}
	out := []Use{}
	for _, e := range l.Uses {
		var u Use
		name := Use{Protocol: id, Authorization: e.Authorization, N: e.N}.file(o.Study)
		b, sha, err := o.store.stored(name)
		switch {
		case err != nil:
			return nil, err
		case sha == e.SHA256:
			err = fs.Decode(b, &u)
		case l.Last != nil && l.Last.file(o.Study) == name && sha == l.Before:
			u = *l.Last
		default:
			err = refs.ErrDamaged
		}
		if err != nil {
			return nil, err
		}
		if u.file(o.Study) != name || u.Job != e.Job || armOf(u.Slot) != u.Arm || u.nth() < 1 || (u.Used == nil) != (u.Consumed == nil) || u.Order > len(h.order) {
			return nil, refs.ErrDamaged
		}
		out = append(out, u)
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
	ids, err := o.protocols()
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
// process of it is left. Both marks are absent for a job that nobody has heard
// of, and only when that is certain. Inputs are those of the job itself, and not
// what it should have been given.
type Facts struct {
	Registered bool
	Inputs     *Inputs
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
// the first answer of a job that is registered, whatever has happened to the
// authorization since.
func (s *Store) Reserve(study refs.Study, by refs.Actor, job string, q RunRequest) (Dispatched, error) {
	var out, none Dispatched
	if !by.IsResearcher() {
		return none, refs.ErrIdentity
	}
	if s.Work == nil {
		return none, design.ErrNotWired
	}
	if !fs.ID(q.RequestID) || !fs.ID(job) {
		return none, refs.ErrInvalid
	}
	sha, err := refs.Digest(q)
	if err != nil {
		return none, err
	}
	err = s.direct(study, func(o *op) error {
		if err := o.returnUncommitted(); err != nil {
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
			if !o.facts(old.Job).Registered {
				return ErrReconciling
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
	if err != nil {
		return none, err
	}
	return out, nil
}

// returnUncommitted gives back what was reserved for jobs that do not exist. Only
// a dispatch reserves, and the caller holds its lock, so none can be on its way.
func (o *op) returnUncommitted() error {
	for {
		var f Facts
		u, err := o.find(func(u Use) bool {
			f = o.facts(u.Job)
			return u.State == reserved && !f.Registered && judge(u.State, f) == Free
		})
		if err != nil || u == nil {
			return err
		}
		if _, err = o.conclude(u, f); err == nil {
			err = o.record(*u)
		}
		if err != nil {
			return err
		}
	}
}

// facts asks the job layer. Where it cannot tell, nothing is certain.
func (o *op) facts(job string) Facts {
	f, err := o.store.Work.Facts(job)
	if err != nil {
		return Facts{Started: Unreadable, Process: Unreadable}
	}
	return f
}

// conclude does to a use what the facts mean for it.
func (o *op) conclude(u *Use, f Facts) (Verdict, error) {
	out := judge(u.State, f)
	switch out {
	case Free:
		if u.State == reserved && !f.Registered {
			// Nobody was told about it, so the request can start over.
			u.State, u.Reason, u.RequestID, u.RequestSHA256 = released, "not_registered", "", ""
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
		if u.Result {
			_, sha, err := o.report(*u)
			if err != nil {
				return Unknown, err
			}
			u.ReportSHA256 = sha
		}
	}
	return out, nil
}

// report reads what a run gave. It has to come from what the job was given, and
// to be the one that was there when the use was settled.
func (o *op) report(u Use) (Report, string, error) {
	if o.store.Reports == nil {
		return Report{}, "", design.ErrNotWired
	}
	r, err := o.store.Reports.Report(o.Study, u.Run)
	if err != nil {
		return Report{}, "", err
	}
	sha, err := refs.Digest(r)
	if err == nil && (r.Run != u.Run || u.Used == nil || *u.Used != Inputs{r.Analysis, r.Snapshot} || u.ReportSHA256 != "" && u.ReportSHA256 != sha) {
		err = refs.ErrDamaged
	}
	if err != nil {
		return Report{}, "", err
	}
	return r, sha, nil
}

// complete writes the file of the last use, if a crash kept it from being written.
func (o *op) complete(l ledger) error {
	if l.Last == nil {
		return nil
	}
	name := l.Last.file(o.Study)
	_, sha, err := o.store.stored(name)
	if err == nil && sha != l.Uses[l.find(*l.Last)].SHA256 {
		err = o.store.replace(name, l.Last)
	}
	return err
}

func (o *op) record(u Use) error {
	l, err := o.ledger(u.Protocol)
	if err != nil {
		return err
	}
	// The list can hold only one use in full.
	if err = o.complete(l); err != nil {
		return err
	}
	if u.Token, err = o.store.token(); err != nil {
		return err
	}
	b, err := json.Marshal(u)
	if err != nil {
		return refs.ErrInvalid
	}
	if _, l.Before, err = o.store.stored(u.file(o.Study)); err != nil {
		return err
	}
	i := l.find(u)
	if i < 0 {
		i, l.Uses = len(l.Uses), append(l.Uses, entry{})
	}
	l.Uses[i], l.Last = entry{u.Authorization, u.N, u.Job, fs.Hash(b)}, &u
	delete(o.used, u.Protocol)
	delete(o.states, versioned(u.Protocol, u.Version))
	if err = o.store.replace(ledgerFile(o.Study, u.Protocol), l); err != nil {
		return err
	}
	o.store.point("listed")
	if err = o.store.replace(u.file(o.Study), u); err != nil {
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
	switch {
	case a.state == running:
		return nil, ErrReconciling
	case a.state == done || a.state == abandoned:
		return nil, ErrPhase
	case a.left() <= 0:
		return nil, ErrExhausted
	}
	if err = o.unchanged(x, a); err != nil {
		return nil, err
	}
	if err = o.stands(x, a); err != nil {
		return nil, err
	}
	n, g := 1, a.authorization
	for _, u := range a.uses {
		if u.Authorization == g.ID {
			n++
		}
	}
	return &Use{N: n, Protocol: q.ID, Version: q.Version, Arm: arm, Authorization: g.ID, Slot: fmt.Sprintf("%s-%d", arm, len(a.uses)+1),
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
		if err = fn(o, u); err != nil {
			return err
		}
		if same(old, *u) {
			l, err := o.ledger(u.Protocol)
			if err == nil {
				err = o.complete(l)
			}
			return err
		}
		return o.record(*u)
	})
}

// Consume is the last check before a job gets the data. What is seen before it
// can still stop the job, and what is seen after it was seen during the run.
func (s *Store) Consume(study refs.Study, job string) error {
	if s.Work == nil {
		return design.ErrNotWired
	}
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
		if err = o.unchanged(x, a); err != nil {
			return err
		}
		// From now on everybody may be told what the job was given, so it has to be
		// certain. That it is the wrong one is for the reveal to say.
		in := o.facts(job).Inputs
		if in == nil {
			return refuse("inputs")
		}
		if err = o.resolves([]link{{&in.Analysis, "analysis", "inputs.analysis"}, {&in.Snapshot, "snapshot", "inputs.snapshot"}}); err != nil {
			return err
		}
		h, err := o.history()
		if err != nil {
			return err
		}
		u.State, u.Consumed, u.Order, u.Used = consumed, &o.now, len(h.order), in
		return nil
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
		v, err := o.conclude(u, o.facts(job))
		out = v
		return err
	})
	if err != nil {
		return Unknown, err // nobody has settled it yet
	}
	return out, nil
}
