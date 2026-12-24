// Package simulate runs the real analysis on generated data, before anyone is
// recruited. It shows whether a design and its script can tell two mechanisms
// apart and compute what they claim. Its results are kept apart from all others
// and never count as formal ones.
package simulate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const (
	planKind   = "simulation"
	resultKind = "simulation_result"
)

var (
	ErrFinished = errors.New("这一版模拟计划已有结果，继续须保存新版本")
	ErrRunning  = errors.New("模拟的子进程没有全部退出，不能继续")
)

// Task is what a dispatch asks for, and all that its grant covers.
type Task struct {
	Kind       string   `json:"kind"`
	Plan       refs.Ref `json:"plan"`
	Binding    string   `json:"binding"`
	CostMicros int64    `json:"cost_micros"`
	Minutes    int      `json:"minutes"`
}

// Jobs is what a simulation needs of the job layer.
type Jobs interface {
	// Dispatch grants and registers one job. A repeated request gets the first one.
	Dispatch(by refs.Actor, request string, t Task) (job string, err error)
	// Authorize reports whether a job may go on with its task, and what one
	// replicate costs. It is asked before each batch.
	Authorize(job string, t Task) (micros int64, err error)
	// Clear ends whatever any process of a job left running, also when that process
	// is gone and when another job goes on with the plan. Nil says that this was
	// checked and that no process group of the job has a member left. A job layer
	// that cannot tell has to give an error.
	Clear(job string) error
	// Open gives one replicate a process group of its own and writes it down before
	// anything starts in it. The function closes the group with all its members.
	Open(job string) (control *baseline.Control, end func() error, err error)
}

// Store keeps the plans of simulations with their replicates and results. Files
// opens the folder that holds the scripts of a study.
type Store struct {
	Design *design.Store
	Jobs   Jobs
	Files  func(refs.Study) (*os.Root, error)

	// For tests of the arithmetic, which need many replicates and no process.
	run   func(*setup, stream, int) (Rep, error)
	flush func(*os.File) error

	digests sync.Map // of the manifests of replicates, by material
}

func (s *Store) root() *os.Root { return s.Design.Journal.Root }

func home(study refs.Study, id string) string { return path.Join("simulations", study.Dir(), id) }
func planFile(study refs.Study, id string, version int) string {
	return fs.Name(home(study, id), version)
}
func resultFile(study refs.Study, id string, version int) string {
	return fs.Name(path.Join(home(study, id), "results"), version)
}

var (
	objectID = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,179}$`)
	resultID = regexp.MustCompile(`^(.+)\.v([1-9][0-9]{0,8})$`)
)

func resultRef(plan refs.Ref, sha string) refs.Ref {
	return refs.Ref{Study: plan.Study, Kind: resultKind, ID: fmt.Sprintf("%s.v%d", plan.ID, plan.Version), SHA256: sha}
}

// Resolve reads a plan or a result. Neither ever changes, so it takes no lock and
// can serve a journal that holds the locks of the study.
func (s *Store) Resolve(r refs.Ref) (refs.Object, error) {
	id, version := r.ID, r.Version
	switch r.Kind {
	case planKind:
	case resultKind:
		m := resultID.FindStringSubmatch(r.ID)
		if m == nil || r.Version != 0 {
			return refs.Object{}, refs.ErrNotFound
		}
		id = m[1]
		version, _ = strconv.Atoi(m[2])
	default:
		return refs.Object{}, refs.ErrKind
	}
	if !fs.ID(r.Study.ID) || !objectID.MatchString(id) || version < 1 {
		return refs.Object{}, refs.ErrNotFound
	}
	name := planFile(r.Study, id, version)
	if r.Kind == resultKind {
		name = resultFile(r.Study, id, version)
	}
	b, err := s.read(name, maxFile)
	if errors.Is(err, os.ErrNotExist) {
		return refs.Object{}, refs.ErrNotFound
	}
	if err != nil {
		return refs.Object{}, err
	}
	o := refs.Object{Ref: r, Content: b}
	if o.Ref.SHA256 = fs.Hash(b); o.Ref != r {
		return refs.Object{}, refs.ErrDigest
	}
	return o, nil
}

// file opens a file of this store for reading.
func (s *Store) file(name string) (*os.File, error) {
	if err := s.folder(path.Dir(name), false); err != nil {
		return nil, err
	}
	return fs.File(s.root(), name, os.O_RDONLY)
}

// read refuses a file that is larger than anything written here.
func (s *Store) read(name string, limit int64) ([]byte, error) {
	f, err := s.file(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	i, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if i.Size() > limit {
		return nil, fmt.Errorf("%w：%s", refs.ErrDamaged, path.Base(name))
	}
	return io.ReadAll(f)
}

// maxFile is the size of a plan or a result.
const maxFile = 16 << 20

// publish writes a new immutable file, unless it could not be read back. The
// caller holds the lock for it, so a temporary file is what a crash left.
func (s *Store) publish(name string, content any) error {
	if b, err := json.Marshal(content); err != nil || len(b) > maxFile {
		return invalid("size")
	}
	dir := path.Dir(name)
	if err := s.folder(dir, true); err != nil {
		return err
	}
	if err := s.root().Remove(path.Join(dir, ".tmp-"+path.Base(name))); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return fs.Publish(s.root(), name, content, nil)
}

// folder goes down to a folder from the root. Nothing on the way may be a link,
// or what is written or cleared here could be somebody else's.
func (s *Store) folder(dir string, create bool) error {
	at := "."
	for part := range strings.SplitSeq(dir, "/") {
		parent := at
		at = path.Join(at, part)
		if create {
			if err := s.root().Mkdir(at, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			if err := fs.Sync(s.root(), parent); err != nil {
				return err
			}
		}
		i, err := s.root().Lstat(at)
		if err != nil {
			return err
		}
		if !i.IsDir() {
			return refs.ErrDamaged
		}
	}
	return nil
}

// latest counts the versions of a plan.
func (s *Store) latest(study refs.Study, id string) (int, error) {
	for n := 1; ; n++ {
		_, err := s.root().Lstat(planFile(study, id, n))
		if errors.Is(err, os.ErrNotExist) {
			return n - 1, nil
		}
		if err != nil {
			return 0, err
		}
	}
}

func (s *Store) version(study refs.Study, id string, n int) (refs.Object, error) {
	b, err := s.read(planFile(study, id, n), maxFile)
	return refs.Object{Ref: refs.Ref{Study: study, Kind: planKind, ID: id, Version: n, SHA256: fs.Hash(b)}, Content: b}, err
}

type PlanRequest struct {
	design.Head
	Plan
}

// Save stores a version of a plan. Saving the same content again on the same base
// gives the version that is there.
func (s *Store) Save(study refs.Study, by refs.Actor, q PlanRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	if !fs.ID(q.RequestID) {
		return refs.Object{}, refs.ErrInvalid
	}
	id := q.ID
	if id == "" && q.BaseVersion == 0 {
		id = planKind + "-" + fs.Hash([]byte(q.RequestID))[:16]
	}
	if !objectID.MatchString(id) || q.BaseVersion < 0 {
		return refs.Object{}, invalid("id")
	}
	var out refs.Object
	return out, s.Design.Read(study, func(r *design.Reader) error {
		x, err := prepare(r, q.Plan)
		if err != nil {
			return err
		}
		content, err := json.Marshal(q.Plan)
		if err != nil {
			return refs.ErrInvalid
		}
		n, err := s.latest(study, id)
		if err != nil {
			return err
		}
		if n > 0 {
			if out, err = s.version(study, id, n); err != nil {
				return err
			}
			if n == q.BaseVersion+1 && string(out.Content) == string(content) {
				return nil
			}
		}
		if n < q.BaseVersion {
			return refs.ErrNotFound
		}
		if n > q.BaseVersion {
			return &refs.Stale{Latest: out}
		}
		a, end, err := s.account(study, id)
		if err == nil {
			err = x.room(a.of(x.binding))
		}
		if err == nil {
			err = x.fitting(refs.Ref{Study: study, Kind: planKind, ID: id, Version: n + 1}, end, a.of(x.binding), spare)
		}
		if err != nil {
			return err
		}
		if err = s.publish(planFile(study, id, n+1), q.Plan); err == nil {
			out, err = s.version(study, id, n+1)
		}
		return err
	})
}

// load reads a plan and checks it again with everything it refers to.
func (s *Store) load(ref refs.Ref) (x *setup, err error) {
	err = s.Design.Read(ref.Study, func(r *design.Reader) error {
		x, err = s.loadAt(r, ref)
		return err
	})
	return x, err
}

func (s *Store) loadAt(r *design.Reader, ref refs.Ref) (*setup, error) {
	if ref.Kind != planKind {
		return nil, refs.ErrKind
	}
	o, err := s.Resolve(ref)
	if err != nil {
		return nil, err
	}
	p, err := refs.Read[Plan](o)
	if err != nil {
		return nil, err
	}
	x, err := prepare(r, p)
	if err != nil {
		return nil, err
	}
	x.ref = ref
	return x, nil
}

func (x *setup) task() Task {
	return Task{jobKind, x.ref, x.binding, x.plan.Caps.CostMicros, x.plan.Caps.Minutes}
}

// jobKind is the kind of the job and the action that its grant allows.
const jobKind = "simulate"

// Dispatch starts the job of a plan. Only the researcher can, and only for the
// latest version or for one that has stopped and still lacks its result.
func (s *Store) Dispatch(by refs.Actor, request string, plan refs.Ref) (string, error) {
	if !by.IsResearcher() {
		return "", refs.ErrIdentity
	}
	if s.Jobs == nil {
		return "", design.ErrNotWired
	}
	x, err := s.load(plan)
	if err != nil {
		return "", err
	}
	a, end, err := s.account(plan.Study, plan.ID)
	if err != nil {
		return "", err
	}
	used := a.of(x.binding)
	stopped := used.stops[plan] != nil
	if !stopped {
		if err = s.current(plan); err != nil {
			return "", err
		}
	}
	if _, err = s.finished(plan); err == nil {
		return "", ErrFinished
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if !stopped {
		// What would stop the job at once is said here already.
		if err = x.room(used); err == nil {
			err = x.fitting(plan, end, used, spare/2)
		}
		if err == nil {
			_, err = s.scripts(x)
		}
		if err != nil {
			return "", err
		}
	}
	return s.Jobs.Dispatch(by, request, x.task())
}

// current refuses a plan that has a later version.
func (s *Store) current(plan refs.Ref) error {
	n, err := s.latest(plan.Study, plan.ID)
	if err != nil || n == plan.Version {
		return err
	}
	o, err := s.version(plan.Study, plan.ID, n)
	return errors.Join(err, &refs.Stale{Latest: o})
}

// finished reads the result of a plan.
func (s *Store) finished(plan refs.Ref) (refs.Object, error) {
	b, err := s.read(resultFile(plan.Study, plan.ID, plan.Version), maxFile)
	return refs.Object{Ref: resultRef(plan, fs.Hash(b)), Content: b}, err
}

// Guard is asked by whatever compares, exports or trusts formal results. True
// means that the object is or may be simulated. Every error comes with true.
type Guard interface {
	Simulated(refs.Ref) (bool, error)
}

// Archive is the guard of a folder of runs.
type Archive struct{ Runs string }

func (a Archive) Simulated(r refs.Ref) (bool, error) {
	switch r.Kind {
	case "":
		return true, refs.ErrKind
	case planKind, resultKind:
		return true, nil
	case "run", "script":
		run, _, _ := strings.Cut(r.ID, "/")
		if !fs.ID(run) {
			return true, refs.ErrNotFound
		}
		return baseline.Marked(filepath.Join(a.Runs, run)), nil
	}
	return false, nil // the other kinds cannot carry the mark
}
