package access

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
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

// Temp is a place where work writes before it publishes. Holds says what lies
// there: fragment, copy or derived, or run for the folder in which one is made.
type Temp struct {
	Place
	Holds string `json:"holds"`
}

// LeaseRequest registers work that reads content and publishes something later.
// Temps are where it writes until then. Each has a name that only this work has and
// that is never used again, because a holder whose registration is lost still writes
// there and nobody else can see it. Study is nil if no record names one.
type LeaseRequest struct {
	Kind  string      `json:"kind"`
	Study *refs.Study `json:"study"`
	Needs []Need      `json:"needs"`
	// Run is a run that is about to start. Its record does not exist yet.
	Run   *Run   `json:"run,omitempty"`
	Temps []Temp `json:"temps"`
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
	raw  []byte // what is in the file, and x is what it says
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

// temporary keeps a registration from ever naming something published, such as a
// file with such a name in a run. The place has to be the temporary thing itself.
func temporary(p Place) bool {
	dir, name := path.Split(p.Path)
	marked := strings.HasPrefix(name, ".tmp-") || strings.HasPrefix(name, ".work-")
	if p.Root == inRuns {
		return marked && dir == ""
	}
	return (marked || path.Base(dir) == ".staging") && !own(p)
}

// overlap says whether one place is the other or lies in it, on a disk that may
// not tell letter case apart.
func overlap(a, b Place) bool {
	x, y := strings.ToLower(a.Path)+"/", strings.ToLower(b.Path)+"/"
	return a.Root == b.Root && (strings.HasPrefix(x, y) || strings.HasPrefix(y, x))
}

func (q LeaseRequest) check(s *Store) error {
	if !fs.ID(q.Kind) || q.Study != nil && !fs.ID(q.Study.ID) || len(q.Needs) == 0 && q.Run == nil {
		return fmt.Errorf("%w：lease", refs.ErrInvalid)
	}
	// The files of a run can only be told apart if one is named.
	some := q.Run != nil || slices.ContainsFunc(q.Needs, func(n Need) bool { return n.Target.Run != "" })
	for i, p := range q.Temps {
		_, e := s.root(p.Place)
		known := slices.Contains([]string{string(Fragment), string(Copy), string(Derived)}, p.Holds) || p.Holds == kindRun && some
		if e != nil || !known || !temporary(p.Place) || slices.ContainsFunc(q.Temps[:i], func(o Temp) bool { return overlap(o.Place, p.Place) }) {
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
// dispatch.lock while it works, and calls Close in the end whatever happened. The
// temporary places must be empty: of what is there already nobody knows the origin.
func (s *Store) BeginLocked(q LeaseRequest) (*Lease, error) {
	if e := s.wired(s.Runs != nil, s.Origins != nil); e != nil {
		return nil, e
	}
	q.Needs, q.Temps = append([]Need{}, q.Needs...), append([]Temp{}, q.Temps...)
	if q.Run != nil {
		q.Run = new(q.Run.filled())
	}
	x, raw, e := fixed(registration{ID: "lease-" + strings.ToLower(rand.Text()), LeaseRequest: q, At: s.clock()})
	if e != nil {
		return nil, refs.ErrInvalid
	}
	if e := x.check(s); e != nil {
		return nil, e
	}
	if e := x.allowed(s); e != nil {
		return nil, e
	}
	// Whoever ends first would put aside what the other one is writing.
	live, e := s.live("")
	if e != nil {
		return nil, e
	}
	left, e := s.written(x.Temps)
	if e != nil {
		return nil, e
	}
	if len(left) > 0 || slices.ContainsFunc(x.Temps, func(p Temp) bool { return taken(live, p) }) {
		return nil, fmt.Errorf("%w：temps", refs.ErrConflict)
	}
	dir, e := within(s.Work, true, leases(x.Study))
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
	return &Lease{s, x, raw, name, f}, nil
}

func (l *Lease) ID() string { return l.x.ID }

// CheckLocked asks again for everything that the holder has read. An erasure may
// have counted on nothing being under way if the registration is not there or is
// not what it was.
func (l *Lease) CheckLocked() error {
	if l.file == nil {
		return refs.ErrInvalid
	}
	if !l.registered() {
		return unknown("登记", refs.ErrDamaged)
	}
	return l.x.allowed(l.s)
}

// PublishLocked asks once more and then runs publish, which gives the result its
// name. If anything was withdrawn since, the result goes where nobody reads.
func (l *Lease) PublishLocked(publish func() error) error {
	if l.file == nil {
		return refs.ErrInvalid
	}
	if e := l.CheckLocked(); e != nil {
		return errors.Join(e, l.Close())
	}
	return publish()
}

func (l *Lease) registered() bool {
	now := make([]byte, len(l.raw)+1)
	n, e := l.file.ReadAt(now, 0)
	return errors.Is(e, io.EOF) && bytes.Equal(now[:n], l.raw) && l.named()
}

// named says whether the registration still has its name.
func (l *Lease) named() bool {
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
	left, e := l.left()
	if e == nil {
		e = l.s.aside(l.x, left)
	}
	if e == nil && l.named() {
		e = fs.Remove(l.s.Work, l.name)
	}
	f := l.file
	l.file = nil
	return errors.Join(e, fs.Unlock(f))
}

// left lists the places with something of this holder. If its registration was lost
// or altered, another one can have begun in the same place, and what is there now
// is not touched. Looking for content comes first, since nobody begins beside some.
func (l *Lease) left() ([]int, error) {
	list, e := l.s.written(l.x.Temps)
	if e != nil || len(list) == 0 || l.registered() {
		return list, e
	}
	live, e := l.s.live(l.name)
	return slices.DeleteFunc(list, func(i int) bool { return taken(live, l.x.Temps[i]) }), e
}

// written lists the places where there is something.
func (s *Store) written(temps []Temp) (out []int, e error) {
	for i, p := range temps {
		r, e := s.root(p.Place)
		if e != nil {
			return nil, e
		}
		if _, e = lstat(r, p.Path); e == nil {
			out = append(out, i)
		} else if !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
	}
	return out, nil
}

// taken says whether somebody else is registered for a place.
func taken(live []registration, p Temp) bool {
	return slices.ContainsFunc(live, func(x registration) bool {
		return slices.ContainsFunc(x.Temps, func(q Temp) bool { return overlap(p.Place, q.Place) })
	})
}

// Where put-aside content lies. Nothing reads it. Among the runs its name is
// none that a run can have.
func quarantine(root, id string) string {
	if root == inRuns {
		return ".quarantine/" + id
	}
	return "quarantine/" + id
}

// aside moves what a holder left in some of its places. It can be repeated after
// any interruption. The registration stands beside the content, so that its origin
// stays known.
func (s *Store) aside(x registration, left []int) error {
	for _, i := range left {
		p := x.Temps[i]
		r, e := s.root(p.Place)
		if e != nil || !temporary(p.Place) {
			return refs.ErrDamaged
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
	if e := s.wired(s.Runs != nil); e != nil {
		return nil, e
	}
	list, e := s.live("")
	if e != nil {
		return nil, e
	}
	out := []Flight{}
	for _, x := range list {
		out = append(out, Flight{Kind: x.Kind, ID: x.ID, Study: x.Study})
	}
	return out, nil
}

// live lists the registrations with a holder, except one, and clears the others.
func (s *Store) live(except string) ([]registration, error) {
	dirs, e := fs.Studies(s.Work, "access")
	if e != nil {
		return nil, unknown("登记", e)
	}
	for i, dir := range dirs {
		dirs[i] = path.Join("access", dir, "leases")
	}
	slices.Sort(dirs)
	live := []registration{}
	for _, dir := range append(dirs, leases(nil)) {
		list, e := names(s.Work, dir)
		if e != nil {
			return nil, unknown("登记", e)
		}
		slices.Sort(list)
		for _, name := range list {
			if path.Join(dir, name) == except {
				continue
			}
			x, e := s.sweep(path.Join(dir, name))
			if e != nil {
				return nil, unknown("登记", e)
			}
			if x != nil {
				live = append(live, *x)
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
		if e = s.registration(name, &x); errors.Is(e, os.ErrNotExist) {
			return nil, nil
		}
		return &x, e
	}
	defer fs.Unlock(f)
	if strings.HasPrefix(path.Base(name), ".tmp-") {
		return nil, fs.Remove(s.Work, name) // it never began
	}
	if e = s.registration(name, &x); errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	var left []int
	if e == nil {
		left, e = s.written(x.Temps)
	}
	if e == nil {
		e = s.aside(x, left)
	}
	if e == nil {
		e = fs.Remove(s.Work, name)
	}
	return nil, e
}

func (s *Store) registration(name string, x *registration) error {
	e := load(s.Work, name, x)
	if e == nil && (!x.whole(s, x.ID) || path.Join(leases(x.Study), x.ID+".json") != name) {
		e = refs.ErrDamaged
	}
	return e
}
