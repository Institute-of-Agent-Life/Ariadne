package access

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Need is one thing that the holder of a lease reads.
type Need struct {
	Use    Use    `json:"use"`
	Target Target `json:"target"`
}

// LeaseRequest registers work that reads content and publishes something later.
// Temps are where it writes until then. Study is nil if no record names one.
type LeaseRequest struct {
	Kind  string      `json:"kind"`
	Study *refs.Study `json:"study"`
	Needs []Need      `json:"needs"`
	// Run is a run that is about to start. Its record does not exist yet.
	Run   *Run    `json:"run,omitempty"`
	Temps []Place `json:"temps"`
}

type registration struct {
	ID string `json:"id"`
	LeaseRequest
	At time.Time `json:"at"`
}

// Lease is held as long as its file is locked, so a holder that is gone cannot
// keep it.
type Lease struct {
	s    *Store
	x    registration
	name string
	file *os.File
}

// leases is the folder of the registrations of a study. Work whose study no
// record names has its own.
func leases(study *refs.Study) string {
	if study == nil {
		return "leases"
	}
	return home(*study, "leases")
}

// temporary keeps a registration from ever naming something published.
func temporary(p Place) bool {
	return slices.ContainsFunc(strings.Split(p.Path, "/"), func(part string) bool {
		return strings.HasPrefix(part, ".tmp-") || strings.HasPrefix(part, ".work-") || part == ".staging"
	}) && !own(p)
}

func (q LeaseRequest) check(s *Store) error {
	if !fs.ID(q.Kind) || q.Study != nil && !fs.ID(q.Study.ID) || len(q.Needs) == 0 && q.Run == nil {
		return fmt.Errorf("%w：lease", refs.ErrInvalid)
	}
	for _, p := range q.Temps {
		if _, e := s.root(p); e != nil || !temporary(p) {
			return fmt.Errorf("%w：temps", refs.ErrInvalid)
		}
	}
	return nil
}

// whole checks a registration that was read. Without its lists nobody could tell
// what its holder read and where it wrote.
func (x registration) whole(s *Store, id string) bool {
	return x.ID == id && x.Needs != nil && x.Temps != nil && x.check(s) == nil
}

// allowed asks for everything that the work reads.
func (q LeaseRequest) allowed(s *Store) error {
	if q.Run != nil {
		if e := s.CheckRun(q.Study, Rerun, *q.Run); e != nil {
			return e
		}
	}
	for _, n := range q.Needs {
		if e := s.Check(q.Study, n.Use, n.Target); e != nil {
			return e
		}
	}
	return nil
}

// BeginLocked registers work before it reads anything. The holder releases
// dispatch.lock while it works, and calls Close in the end whatever happened.
func (s *Store) BeginLocked(q LeaseRequest) (*Lease, error) {
	if e := q.check(s); e != nil {
		return nil, e
	}
	if e := q.allowed(s); e != nil {
		return nil, e
	}
	q.Needs, q.Temps = append([]Need{}, q.Needs...), append([]Place{}, q.Temps...)
	x := registration{ID: "lease-" + strings.ToLower(rand.Text()), LeaseRequest: q, At: s.clock()}
	raw, e := json.Marshal(x)
	if e != nil {
		return nil, refs.ErrInvalid
	}
	dir, e := within(s.Work, true, leases(q.Study))
	if e != nil {
		return nil, e
	}
	// The lock stays with the file when it gets its name, so nobody ever sees the
	// registration of a live holder without it.
	tmp, name := path.Join(dir, ".tmp-"+x.ID+".json"), path.Join(dir, x.ID+".json")
	f, e := s.Work.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e == nil {
		_, e = f.Write(raw)
	}
	if e == nil {
		e = f.Sync()
	}
	if e == nil {
		e = s.Work.Rename(tmp, name)
	}
	if e == nil {
		e = fs.Sync(s.Work, dir)
	}
	if e != nil {
		return nil, errors.Join(e, fs.Unlock(f))
	}
	s.step("leased")
	return &Lease{s, x, name, f}, nil
}

func (l *Lease) ID() string { return l.x.ID }

// CheckLocked asks again for everything that the holder has read.
func (l *Lease) CheckLocked() error { return l.x.allowed(l.s) }

// PublishLocked asks once more and then runs publish, which gives the result its
// name. If anything was withdrawn since, the result goes where nobody reads.
func (l *Lease) PublishLocked(publish func() error) error {
	if l.file == nil {
		return refs.ErrInvalid
	}
	e := l.CheckLocked()
	if e == nil && !l.registered() {
		// An erasure may have counted on nothing being under way.
		e = unknown("登记", refs.ErrDamaged)
	}
	if e != nil {
		return errors.Join(e, l.Close())
	}
	return publish()
}

func (l *Lease) registered() bool {
	held, e := l.file.Stat()
	if e != nil {
		return false
	}
	now, e := lstat(l.s.Work, l.name)
	return e == nil && os.SameFile(held, now)
}

// Close ends the registration. What the holder left in its temporary places is
// put aside first.
func (l *Lease) Close() error {
	if l.file == nil {
		return nil
	}
	e := l.s.aside(l.x)
	if e == nil && l.registered() {
		e = fs.Remove(l.s.Work, l.name)
	}
	f := l.file
	l.file = nil
	return errors.Join(e, fs.Unlock(f))
}

// Where put-aside content lies. Nothing reads it. Among the runs its name is
// none that a run can have.
func quarantine(root, id string) string {
	if root == inRuns {
		return ".quarantine/" + id
	}
	return "quarantine/" + id
}

// aside moves what a holder left. It can be repeated after any interruption. The
// registration stands beside the content, so that its origin stays known.
func (s *Store) aside(x registration) error {
	for i, p := range x.Temps {
		r, e := s.root(p)
		if e != nil || !temporary(p) {
			return refs.ErrDamaged
		}
		if _, e = lstat(r, p.Path); errors.Is(e, os.ErrNotExist) {
			continue
		} else if e != nil {
			return e
		}
		dir := quarantine(p.Root, x.ID)
		if e = s.save(s.Work, quarantine(inWork, x.ID)+"/lease.json", x); e == nil {
			e = folder(r, dir)
		}
		if e == nil {
			e = r.Rename(p.Path, path.Join(dir, strconv.Itoa(i)))
		}
		if e == nil {
			e = errors.Join(fs.Sync(r, dir), fs.Sync(r, path.Dir(p.Path)))
		}
		if e != nil {
			return e
		}
		s.step("aside")
	}
	return nil
}

func folder(r *os.Root, dir string) error {
	at := "."
	for part := range strings.SplitSeq(dir, "/") {
		parent := at
		at = path.Join(at, part)
		e := r.Mkdir(at, 0700)
		if e == nil {
			e = fs.Sync(r, parent)
		}
		if e != nil && !errors.Is(e, os.ErrExist) {
			return e
		}
		if i, e := r.Lstat(at); e != nil {
			return e
		} else if !i.IsDir() {
			return refs.ErrDamaged
		}
	}
	return nil
}

// Flight is work that has begun and can still publish something.
type Flight struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	// Targets are what a job reads. Without any, nobody can tell, and it counts
	// for every subject.
	Targets []Target    `json:"-"`
	Study   *refs.Study `json:"study"`
}

// Jobs lists the jobs that have not ended for good.
type Jobs interface {
	InFlight() ([]Flight, error)
}

// SweepLocked clears the registrations whose holder is gone and lists the others.
func (s *Store) SweepLocked() ([]Flight, error) {
	dirs, e := fs.Studies(s.Work, "access")
	if e != nil {
		return nil, unknown("登记", e)
	}
	for i, dir := range dirs {
		dirs[i] = path.Join("access", dir, "leases")
	}
	slices.Sort(dirs)
	live := []Flight{}
	for _, dir := range append(dirs, leases(nil)) {
		list, e := names(s.Work, dir)
		if e != nil {
			return nil, unknown("登记", e)
		}
		slices.Sort(list)
		for _, name := range list {
			x, e := s.sweep(path.Join(dir, name))
			if e != nil {
				return nil, unknown("登记", e)
			}
			if x != nil {
				live = append(live, Flight{Kind: x.Kind, ID: x.ID, Study: x.Study})
			}
		}
	}
	return live, nil
}

func (s *Store) sweep(name string) (*registration, error) {
	f, e := fs.File(s.Work, name, os.O_RDWR)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil // its holder has just ended
	} else if e != nil {
		return nil, e
	}
	var x registration
	e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if alive := errors.Is(e, syscall.EWOULDBLOCK); alive || e != nil {
		f.Close()
		if !alive {
			return nil, e
		}
		if e = load(s.Work, name, &x); errors.Is(e, os.ErrNotExist) {
			return nil, nil
		}
		return &x, e
	}
	defer fs.Unlock(f)
	if strings.HasPrefix(path.Base(name), ".tmp-") {
		return nil, fs.Remove(s.Work, name) // it never began
	}
	if e = load(s.Work, name, &x); errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e == nil && (!x.whole(s, x.ID) || path.Join(leases(x.Study), x.ID+".json") != name) {
		e = refs.ErrDamaged
	}
	if e == nil {
		e = s.aside(x)
	}
	if e == nil {
		e = fs.Remove(s.Work, name)
	}
	return nil, e
}
