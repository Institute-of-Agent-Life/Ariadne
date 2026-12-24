// Package verify keeps exploring apart from confirming. A protocol says before
// the data are opened what will be tested and what would change the conclusion.
// The core keeps its own record of who saw what and when, and of every use of
// the data, so nothing depends on what anybody says about it afterwards.
package verify

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/clock"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Refusal is an error with the code that a client goes by.
type Refusal struct {
	Code string `json:"code"`
	Text string `json:"text"`
}

func (e *Refusal) Error() string { return e.Text }

var (
	ErrNotYet      = &Refusal{"not_yet", "还没有到公布时间"}
	ErrProtected   = &Refusal{"status_protected", "执行状态在揭晓前受保护"}
	ErrEligibility = &Refusal{"eligibility_changed", "验证资格已变化，须由研究者重新确认"}
	ErrStale       = &Refusal{"authorization_stale", "授权已失效"}
	ErrExhausted   = &Refusal{"attempts_exhausted", "授权的次数已用完"}
	ErrConflict    = &Refusal{"request_conflict", "同一请求编号已有不同内容"}
	ErrReconciling = &Refusal{"reconciling", "有一次预留正在核对"}
	ErrChanged     = &Refusal{"binding_changed", "所绑定的内容已改变"}
	ErrVersion     = &Refusal{"version_changed", "方案已有新版本"}
	ErrPhase       = &Refusal{"phase", "当前阶段不允许这一操作"}
	ErrClock       = &Refusal{"clock", "无法确定现在的时间"}
	ErrSealedRound = &Refusal{"sealed_round", "这一轮判断还没有展开"}
	ErrSealedSet   = &Refusal{"sealed_set", "所涉的核对集还没有揭开"}
	ErrReveal      = &Refusal{"reveal_not_met", "揭晓条件还没有满足"}
)

// Clock is the clock of the workspace.
type Clock interface {
	Effective() (clock.Reading, error)
}

// Store keeps the protocols of a workspace. What other packages know comes in
// through the interfaces. All of them are called with every lock of the study
// held and must take none of these, except for Sources. Those that may have to
// read objects of the study get the view that holds the locks.
type Store struct {
	Design    *design.Store
	Clock     Clock
	Sources   Sources
	Logs      []Log
	Rounds    Rounds
	Seals     Seals
	Origins   Origins
	Rules     Rules
	Work      Work
	Reports   Reports
	Materials Materials
	Rand      io.Reader // crypto/rand without one
}

func (s *Store) journal() *refs.Journal { return s.Design.Journal }
func (s *Store) root() *os.Root         { return s.Design.Journal.Root }

// point lets a test end the process between two steps.
func (s *Store) point(at string) {
	if s.journal().Fault != nil {
		s.journal().Fault(at)
	}
}

// token draws a new name for something. Tokens come from the randomness of the
// system and have nothing to do with each other, so the order in which they are
// drawn tells nothing. Only a source with a fixed seed, as in a test, repeats.
func (s *Store) token() (string, error) {
	b, from := make([]byte, 16), s.Rand
	if from == nil {
		from = rand.Reader
	}
	if _, err := io.ReadFull(from, b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Moment is when something was written. At is the time to go by, and Wall what
// the system said.
type Moment struct {
	At      time.Time `json:"at"`
	Wall    time.Time `json:"wall"`
	Trusted bool      `json:"clock_trusted"`
}

func (s *Store) now() (Moment, error) {
	if s.Clock == nil {
		return Moment{}, design.ErrNotWired
	}
	r, err := s.Clock.Effective()
	if err != nil || r.Lost {
		return Moment{}, errors.Join(ErrClock, err)
	}
	return Moment{r.At.UTC(), r.Wall.UTC(), r.Trusted}, nil
}

func refuse(reasons ...string) error { return &design.Refused{Reasons: reasons} }
func invalid(field string) error     { return fmt.Errorf("%w：%s", refs.ErrInvalid, field) }
func blank(s string) bool            { return strings.TrimSpace(s) == "" }

// digest covers what a client sees. All that goes into one was marshalled before.
func digest(v any) (string, error) { return refs.Digest(v) }

func same(a, b any) bool {
	x, err := refs.Canonical(a)
	y, other := refs.Canonical(b)
	return err == nil && other == nil && string(x) == string(y)
}

// op is one operation on a study while its locks are held. It reads each log and
// each protocol once.
type op struct {
	*design.Reader
	store   *Store
	tx      *refs.Tx // nil in a reading operation
	now     Moment
	past    *history
	states  map[string]*state
	units   map[string]*index
	read    map[refs.Ref]design.Analysis
	used    map[string][]Use
	grants  []string // the authorizations of the study
	tokens  []refs.Ref
	samples map[string]*design.Sample
}

func (s *Store) at(v *refs.View, tx *refs.Tx) (*op, error) {
	now, err := s.now()
	return &op{Reader: s.Design.At(v), store: s, tx: tx, now: now, states: map[string]*state{}, units: map[string]*index{},
		read: map[refs.Ref]design.Analysis{}, used: map[string][]Use{}, samples: map[string]*design.Sample{}}, err
}

// A protocol refers to data and rules of the library and to a hypothesis of the
// models, and all of that is read again whenever it matters.
var every = []refs.Lock{refs.Library, refs.Models, refs.Protocols}

// answer reads something for somebody. An error comes with nothing else: what was
// put together until then came from what nobody may see yet.
func answer[T any](s *Store, study refs.Study, fn func(*op) (T, error)) (T, error) {
	var out, none T
	err := s.read(study, func(o *op) (err error) { out, err = fn(o); return err })
	if err != nil {
		return none, err
	}
	return out, nil
}

func (s *Store) read(study refs.Study, fn func(*op) error) error {
	return s.journal().Read(study, every, func(v *refs.View) error {
		o, err := s.at(v, nil)
		if err != nil {
			return err
		}
		return fn(o)
	})
}

func request(study refs.Study, by refs.Actor, id, name string, body any) refs.Request {
	return refs.Request{Study: study, ID: id, Op: "verify." + name, Body: body, By: by, Locks: every}
}

// write runs a change that only the researcher may make. All that was seen until
// now goes on record before it, in the same change.
func (s *Store) write(study refs.Study, by refs.Actor, id, name string, body any, fn func(*op) error) (refs.Result, error) {
	return s.record(s.journal().Write, request(study, by, id, name, body), fn)
}

type writer func(refs.Request, func(*refs.Tx) error) (refs.Result, error)

func (s *Store) record(write writer, r refs.Request, fn func(*op) error) (refs.Result, error) {
	if !r.By.IsResearcher() {
		return refs.Result{}, refs.ErrIdentity
	}
	return write(r, func(tx *refs.Tx) error {
		o, err := s.at(&tx.View, tx)
		if err == nil {
			err = o.sync()
		}
		if err != nil {
			return err
		}
		return fn(o)
	})
}

// core is who writes what follows from the logs and not from a request.
var core = refs.Assistant("core", "core")

// direct runs a change outside of the journal, which the job layer commits. The
// caller holds the dispatch lock. What was seen has to be on record before it as
// well, so it starts over when there was something new. What is still new after that
// will never be on record.
func (s *Store) direct(study refs.Study, fn func(*op) error) error {
	before := []string{}
	for {
		pending := false
		err := s.read(study, func(o *op) error {
			h, err := o.history()
			if err != nil {
				return err
			}
			if pending = len(h.lines) > 0; pending {
				news := h.news()
				if slices.Equal(news, before) {
					return refs.ErrDamaged
				}
				before = news
				return nil
			}
			return fn(o)
		})
		if err != nil || !pending {
			return err
		}
		id, err := s.token()
		if err != nil {
			return err
		}
		q := refs.Request{Study: study, ID: "sync-" + id, Op: "verify.sync", By: core, Locks: every, Empty: true}
		if _, err = s.journal().WriteLocked(q, func(tx *refs.Tx) error {
			o, err := s.at(&tx.View, tx)
			if err != nil {
				return err
			}
			return o.sync()
		}); err != nil {
			return err
		}
	}
}

// output finds the one thing of a kind that a request wrote.
func output[T any](r refs.Result, kind string) (T, refs.Ref, error) {
	var none T
	for _, o := range r.Outputs {
		if o.Ref.Kind == kind {
			x, err := refs.Read[T](o)
			if err != nil {
				return none, refs.Ref{}, err
			}
			return x, o.Ref, nil
		}
	}
	return none, refs.Ref{}, refs.ErrDamaged
}

func load[T any](o *op, kind string, ref refs.Ref) (T, error) {
	var none T
	if ref.Kind != kind {
		return none, refs.ErrKind
	}
	x, err := o.Resolve(ref)
	if err != nil {
		return none, err
	}
	return refs.Read[T](x)
}

func (o *op) put(kind, id string, base int, content any) (refs.Ref, error) {
	x, err := o.tx.Put(kind, id, base, content)
	return x.Ref, err
}

// Identity is the one name of whoever sees something, whatever name, window or
// channel they use. A seat has a prefix, so none can pass for the researcher. An
// empty one says that nobody knows who it was.
type Identity struct{ name string }

const (
	person = "researcher"
	seated = "seat:"
)

// IdentityOf names whoever asks. This and SeatIdentity are the only ways to make
// one, also for the logs of other packages.
func IdentityOf(by refs.Actor) Identity {
	if by.IsResearcher() {
		return Identity{person}
	}
	_, seat := by.Seat()
	return SeatIdentity(seat)
}

func SeatIdentity(seat string) Identity { return Identity{seated + seat} }

func (i Identity) String() string               { return i.name }
func (i Identity) MarshalText() ([]byte, error) { return []byte(i.name), nil }
func (i *Identity) UnmarshalText(b []byte) error {
	seat, ok := strings.CutPrefix(string(b), seated)
	if len(b) > 0 && string(b) != person && (!ok || blank(seat)) {
		return invalid("identity")
	}
	i.name = string(b)
	return nil
}

func versioned(id string, version int) string { return fmt.Sprintf("%s/v%d", id, version) }

var (
	// A protocol gives its name to folders and to the names of what belongs to it.
	protocolID = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,79}$`)
	// The name of a criterion is made of both, with a dot between them.
	partID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)
)

// replace writes a file of the ledger. The caller holds the lock, so a temporary
// file is what a crash left.
func (s *Store) replace(name string, content any) error {
	b, err := json.Marshal(content)
	if err != nil {
		return refs.ErrInvalid
	}
	if err = s.folder(path.Dir(name)); err != nil {
		return err
	}
	tmp := path.Join(path.Dir(name), ".tmp-"+path.Base(name))
	f, err := s.root().OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	s.point("written")
	if err = s.root().Rename(tmp, name); err != nil {
		return err
	}
	return fs.Sync(s.root(), path.Dir(name))
}

// folder makes a folder and refuses a link on the way.
func (s *Store) folder(dir string) error {
	at := "."
	for part := range strings.SplitSeq(dir, "/") {
		parent := at
		at = path.Join(at, part)
		err := s.root().Mkdir(at, 0700)
		if err == nil {
			err = fs.Sync(s.root(), parent)
		}
		if err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if i, err := s.root().Lstat(at); err != nil {
			return err
		} else if !i.IsDir() {
			return refs.ErrDamaged
		}
	}
	return nil
}

// names lists a folder, which is empty when it is missing.
func (s *Store) names(dir string) ([]string, error) {
	list, err := fs.Names(s.root(), dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	list = slices.DeleteFunc(list, func(n string) bool { return strings.HasPrefix(n, ".") })
	slices.Sort(list)
	return list, nil
}
