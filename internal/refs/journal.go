package refs

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Journal writes every change of a study as one intent, which holds all the
// content before any of it is published. Whoever takes a lock next finishes
// what a crash cut short, so no reader sees half of a change.
type Journal struct {
	Root *os.Root // the workspace
	// External resolves the kinds of other packages. It is called with the
	// locks of the study held and must not take dispatch.lock.
	External Resolver
	Proposer Proposer
	Baseline Baseline
	// Fault stops at a named point, for tests that end the process there.
	Fault func(string)
}

func (j *Journal) point(at string) {
	if j.Fault != nil {
		j.Fault(at)
	}
}

const (
	prepared  = "prepared"  // nothing is visible, and nothing will be
	committed = "committed" // decided, and still to be published
	published = "published"
	void      = "void"
)

// Output is one version that a write produces. BaseVersion is the version that
// it follows, and zero for a new object.
type Output struct {
	Kind        string          `json:"kind"`
	ID          string          `json:"id"`
	BaseVersion int             `json:"base_version"`
	Content     json.RawMessage `json:"content"`
}

// Stored is an output with the place that it gets. Version is the number of a
// line in a log.
type Stored struct {
	Path    string          `json:"path"`
	Kind    string          `json:"kind"`
	ID      string          `json:"id"`
	Version int             `json:"version"`
	Content json.RawMessage `json:"content"`
	SHA256  string          `json:"sha256"`
}

func (s Stored) object(study Study) Object {
	p, _ := placeOf(s.Kind)
	return Object{p.ref(study, s.Kind, s.ID, s.Version, s.SHA256), s.Content}
}

// Ref names the output as it will be stored. Only outputs of the kinds that
// have versions or never change can be referred to.
func (o Output) Ref(s Study) (Ref, error) {
	p, ok := placeOf(o.Kind)
	content, err := json.Marshal(o.Content)
	if !ok || err != nil || p.shape == lines {
		return Ref{}, ErrInvalid
	}
	version := 0
	if p.shape == versioned {
		version = o.BaseVersion + 1
	}
	return Ref{s, o.Kind, o.ID, version, fs.Hash(content)}, nil
}

type intent struct {
	Study         Study      `json:"study"`
	RequestID     string     `json:"request_id"`
	RequestSHA256 string     `json:"request_sha256"`
	Locks         []Lock     `json:"locks"`
	Outputs       []Stored   `json:"outputs"`
	Decisions     []Stored   `json:"decisions"`
	Proposals     []Proposal `json:"proposals"`
	By            Actor      `json:"by"`
	At            time.Time  `json:"at"`
	State         string     `json:"state"`
}

func (it *intent) name() string { return intentName(it.Study, it.RequestID) }
func (it *intent) mark() string {
	return path.Join("intents", it.Study.Dir(), "open", path.Base(it.name()))
}
func (it *intent) files() []Stored { return slices.Concat(it.Outputs, it.Decisions) }

// The digest keeps two request ids apart that differ only in letter case.
func intentName(s Study, request string) string {
	return path.Join("intents", s.Dir(), "i-"+fs.Hash([]byte(request))[:40]+".json")
}

// pending says that a published change still waits for a proposal.
func (it *intent) pending() bool {
	return it.State == published && slices.ContainsFunc(it.Proposals, func(p Proposal) bool { return p.State == Pending })
}

// Result is what a write produced. A repeated request gets the first one.
type Result struct {
	Outputs   []Object   `json:"outputs"`
	Decisions []Object   `json:"decisions"`
	Proposals []Proposal `json:"proposals"`
}

func (it *intent) result() Result {
	r := Result{Outputs: []Object{}, Decisions: []Object{}, Proposals: it.Proposals}
	for _, s := range it.Outputs {
		r.Outputs = append(r.Outputs, s.object(it.Study))
	}
	for _, s := range it.Decisions {
		r.Decisions = append(r.Decisions, s.object(it.Study))
	}
	return r
}

func (j *Journal) load(name string) (*intent, error) {
	b, err := read(j.Root, name)
	if err != nil {
		return nil, err
	}
	var it intent
	if err = fs.Decode(b, &it); err != nil {
		return nil, err
	}
	if it.name() != name || !slices.Contains([]string{prepared, committed, published, void}, it.State) {
		return nil, ErrDamaged
	}
	for _, s := range it.files() {
		if fs.Hash(s.Content) != s.SHA256 {
			return nil, ErrDamaged
		}
	}
	return &it, nil
}

func (j *Journal) save(it *intent) error {
	b, err := json.Marshal(it)
	if err != nil {
		return ErrInvalid
	}
	return replace(j.Root, it.name(), b)
}

// distinct refuses a study whose name differs only in letter case from that of
// another one, since the two would share a folder.
func (j *Journal) distinct(s Study) error {
	for _, top := range levels {
		names, err := list(j.Root, string(top))
		if err != nil {
			return err
		}
		if slices.ContainsFunc(names, func(n string) bool { return n != s.Dir() && strings.EqualFold(n, s.Dir()) }) {
			return ErrInvalid
		}
	}
	return nil
}

func (j *Journal) lock(s Study, l Lock) (*os.File, error) {
	if err := j.distinct(s); err != nil {
		return nil, err
	}
	dir := path.Join(string(l), s.Dir())
	if err := mkdir(j.Root, dir); err != nil {
		return nil, err
	}
	return fs.Lock(j.Root, path.Join(dir, ".lock"))
}

// unlock gives a lock back at once. A child process that was started meanwhile
// can still have the file, and closing it here would not be enough then.
func unlock(f *os.File) {
	syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	f.Close()
}

// besides checks the other studies that an operation reads. A synthetic study and
// a real one never have anything to do with each other.
func besides(s Study, list []Study) ([]Study, error) {
	out := []Study{}
	for _, x := range list {
		if !x.valid() {
			return nil, ErrInvalid
		}
		if x.Synthetic != s.Synthetic {
			return nil, ErrStudy
		}
		if x != s && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, Study.Compare)
	return out, nil
}

// guard is one lock of one study.
type guard struct {
	study Study
	lock  Lock
}

// guards puts the locks of a study and the library locks of others in the only
// order in which they may be taken: by level, and in a level by the study. So two
// studies that read each other never wait for one another.
func guards(s Study, locks []Lock, beside []Study) []guard {
	out := []guard{}
	for _, x := range beside {
		out = append(out, guard{x, Library})
	}
	for _, l := range locks {
		out = append(out, guard{s, l})
	}
	slices.SortFunc(out, func(a, b guard) int {
		return cmp.Or(slices.Index(levels, a.lock)-slices.Index(levels, b.lock), a.study.Compare(b.study))
	})
	return out
}

// hold runs fn with the locks. Changes that a crash cut short are finished
// first. One of them can need more locks than the caller has. Then all are
// released, taken again in their order, and the caller starts over.
func (j *Journal) hold(s Study, want []Lock, beside []Study, fn func() error) error {
	locks, ok := ordered(want)
	if !ok || !s.valid() {
		return ErrInvalid
	}
	beside, err := besides(s, beside)
	if err != nil {
		return err
	}
	for {
		var more []Lock
		of := s
		err := func() error {
			for _, g := range guards(s, locks, beside) {
				f, err := j.lock(g.study, g.lock)
				if err != nil {
					return err
				}
				defer unlock(f)
			}
			var err error
			if more, err = j.recover(s, locks); err != nil || more != nil {
				return err
			}
			for _, of = range beside {
				if more, err = j.recover(of, []Lock{Library}); err != nil || more != nil {
					return err
				}
			}
			return fn()
		}()
		if err != nil || more == nil {
			return err
		}
		if err = j.hold(of, more, nil, func() error { return nil }); err != nil {
			return err
		}
	}
}

// open lists the intents that are not finished.
func (j *Journal) open(s Study) ([]*intent, error) {
	dir := path.Join("intents", s.Dir())
	names, err := list(j.Root, dir+"/open")
	if err != nil {
		return nil, err
	}
	out := []*intent{}
	for _, name := range names {
		it, err := j.load(path.Join(dir, name))
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, nil
}

// Unpublished names the files of the changes that are decided and not yet there
// as a whole. It takes no lock, for a reader that may hold any of them.
func (j *Journal) Unpublished(s Study) (map[string]bool, error) {
	all, err := j.open(s)
	out := map[string]bool{}
	for _, it := range all {
		if it.State != committed {
			continue
		}
		for _, f := range it.files() {
			out[f.Path] = true
		}
	}
	return out, err
}

// Published lists every version that the intents of a study say was stored, in no order.
// It takes no lock, for a reader that may hold any of them, and it leaves out a change
// that is not there as a whole. It is nil if there is no intent to compare with. If some
// are damaged, it returns what the others say together with ErrDamaged.
func (j *Journal) Published(s Study) ([]Ref, error) {
	past, err := j.history(s)
	if err == nil && past.damaged {
		err = ErrDamaged
	}
	return past.all, err
}

// ErrBusy says that a change of the study is under way or was cut short.
var ErrBusy = errors.New("有一次写入还没有完成")

// Observe runs fn on what a study has published, for a reader that must not
// change anything: it takes no lock, creates no file and finishes nothing. It
// returns ErrBusy if a change is open, or if one was made while fn ran. What fn
// has seen is then of no use, and the caller may try again.
func (j *Journal) Observe(s Study, fn func(*View) error) error {
	if !s.valid() {
		return ErrInvalid
	}
	if err := j.distinct(s); err != nil {
		return err
	}
	before, err := j.history(s)
	if err != nil {
		return err
	}
	open, err := j.open(s)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(open, func(it *intent) bool { return it.State == prepared || it.State == committed }) {
		return ErrBusy
	}
	if err = j.unmarked(s, before); err != nil {
		return err
	}
	err = fn(&View{Study: s, journal: j, locks: levels, past: before})
	// What looked damaged may have been half of a change, so this comes first.
	if after, e := j.history(s); e != nil {
		return e
	} else if !maps.Equal(before.states, after.states) {
		return ErrBusy
	}
	return err
}

// unmarked looks for a change that is decided and not finished, and yet not among
// the open ones. No writer finds it to finish it, so it is not one to wait for.
func (j *Journal) unmarked(s Study, h *history) error {
	for name, state := range h.states {
		if state != committed {
			continue
		}
		if it, err := j.load(path.Join("intents", s.Dir(), name)); err != nil || it.State != committed {
			return ErrBusy // it was finished since
		}
		return fmt.Errorf("%w：有一次写入没有完成，它的标记却不见了", ErrDamaged)
	}
	return nil
}

// history is what the intents of a study say.
type history struct {
	// states says how far each has come. An intent is never removed and never
	// changes any more once it is published, so equal states mean that nothing was
	// published in between.
	states map[string]string
	// stored has the last version of each object by kind, and is nil if nothing was
	// published.
	stored  map[string]map[string]Ref
	all     []Ref // every version, in no order
	damaged bool
}

func (j *Journal) history(s Study) (*history, error) {
	dir := path.Join("intents", s.Dir())
	names, err := list(j.Root, dir)
	h := &history{states: map[string]string{}}
	for _, name := range names {
		if name == "open" {
			continue
		}
		// A finished intent that is damaged leaves what it published as it is. One
		// that is not finished has a mark, and open refuses it.
		it, err := j.load(path.Join(dir, name))
		if err != nil || !it.whole() {
			h.states[name], h.damaged = "", true
			continue
		}
		if h.states[name] = it.State; it.State != published {
			continue
		}
		if h.stored == nil {
			h.stored = map[string]map[string]Ref{}
		}
		for _, x := range it.files() {
			if h.stored[x.Kind] == nil {
				h.stored[x.Kind] = map[string]Ref{}
			}
			r := x.object(s).Ref
			if r.Version >= h.stored[x.Kind][x.ID].Version {
				h.stored[x.Kind][x.ID] = r
			}
			h.all = append(h.all, r)
		}
	}
	return h, err
}

// whole checks that an intent says what it stored and where. A writer leaves none of
// the lists out.
func (it *intent) whole() bool {
	return it.Outputs != nil && it.Decisions != nil && it.Proposals != nil && !slices.ContainsFunc(it.files(), func(x Stored) bool {
		p, ok := placeOf(x.Kind)
		return !ok || x.ID == "" || p.shape != lines && x.Path != p.file(it.Study, x.ID, x.Version)
	})
}

// recover finishes the open intents that the held locks guard. It returns the
// locks of one that needs others too. An intent that shares no lock with the
// caller may belong to a writer that is still alive.
func (j *Journal) recover(s Study, held []Lock) ([]Lock, error) {
	all, err := j.open(s)
	if err != nil {
		return nil, err
	}
	for _, it := range all {
		mine := func(l Lock) bool { return slices.Contains(held, l) }
		if !slices.ContainsFunc(it.Locks, mine) || it.pending() {
			continue // the proposals wait for Settle, not for a lock
		}
		if slices.ContainsFunc(it.Locks, func(l Lock) bool { return !mine(l) }) {
			return it.Locks, nil
		}
		if err = j.finish(it); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// finish carries an intent to its end from whatever state it is in.
func (j *Journal) finish(it *intent) error {
	switch it.State {
	case prepared:
		it.State = void
		if err := j.save(it); err != nil {
			return err
		}
	case committed:
		for i, s := range it.files() {
			var err error
			if kinds[s.Kind].shape == lines {
				err = publishLine(j.Root, s.Path, s.Version, s.Content)
			} else {
				err = publish(j.Root, s.Path, s.Content)
			}
			if err != nil {
				return err
			}
			if i == 0 {
				j.point("first-output")
			}
		}
		j.point("outputs")
		it.State = published
		if err := j.save(it); err != nil {
			return err
		}
		j.point(published)
	}
	return j.settled(it)
}

// settled takes the mark away once nothing is left to do.
func (j *Journal) settled(it *intent) error {
	if it.pending() {
		return nil
	}
	err := j.Root.Remove(it.mark())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// claimed returns the change that the same request made before, or nothing while
// its id is free. The digest covers the locks and the studies beside, so nobody
// takes over what a writer with other locks began, who may still be at it.
func (j *Journal) claimed(it *intent) (*intent, error) {
	old, err := j.load(it.name())
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	case old.RequestSHA256 != it.RequestSHA256:
		return nil, ErrConflict
	case old.State == committed || old.State == published:
		return old, nil
	}
	return nil, nil
}

// begin stores the intent. Two writers with different locks may use the same
// request id at once and both find it free, so a lock of its own decides which
// of them has it.
func (j *Journal) begin(it *intent) error {
	return j.alone(it.Study, func() error {
		if _, err := j.claimed(it); err != nil {
			return err
		}
		return j.save(it)
	})
}

// alone holds the last lock that anybody takes. Nothing waits while it is held,
// so it may be taken under any other lock, also under dispatch.lock.
func (j *Journal) alone(s Study, fn func() error) error {
	dir := path.Join("intents", s.Dir())
	if err := mkdir(j.Root, dir); err != nil {
		return err
	}
	l, err := fs.Lock(j.Root, dir+"/.lock")
	if err != nil {
		return err
	}
	defer unlock(l)
	return fn()
}

// check reads the intent back and confirms that every place is still free, and
// that each line follows the one before it and carries that number. Once a change
// is committed it has to succeed, or nobody could get past it.
func (j *Journal) check(name string) error {
	it, err := j.load(name)
	if err != nil {
		return err
	}
	planned := map[string]int{}
	for _, s := range it.files() {
		_, err := j.Root.Lstat(s.Path)
		free := errors.Is(err, os.ErrNotExist) && planned[s.Path] == 0
		if kinds[s.Kind].shape == lines {
			old, _, err := readLines(j.Root, s.Path)
			if err != nil {
				return err
			}
			free = s.Version == len(old)+planned[s.Path]+1 && kinds[s.Kind].numbered(s.Content, s.Version)
		}
		if !free {
			return ErrDamaged
		}
		planned[s.Path]++
	}
	return nil
}

// Request identifies one write. Body is everything the caller asked for, which
// tells a repeated request from another one with the same id.
type Request struct {
	Study Study
	ID    string
	Op    string
	Body  any
	By    Actor
	Locks []Lock
	// Beside are other studies that plan reads. Nothing is written there, but
	// their library stays as it is until this change is published.
	Beside []Study
	// Empty says that a plan may leave nothing to publish. The request is kept all
	// the same, so that it has the same end when it is sent again.
	Empty bool
}

// Read runs fn on the published state of a study.
func (j *Journal) Read(s Study, locks []Lock, fn func(*View) error) error {
	return j.ReadBeside(s, locks, nil, fn)
}

// ReadBeside also shows the library of other studies.
func (j *Journal) ReadBeside(s Study, locks []Lock, beside []Study, fn func(*View) error) error {
	return j.hold(s, locks, beside, func() error { return fn(&View{Study: s, journal: j, locks: locks, beside: beside}) })
}

// Write runs plan under the locks and publishes all it planned, or nothing. The
// result of a request that was already carried out comes back without running
// plan. Proposals follow after the locks are released, which takes dispatch.lock:
// those of this change, and those that an earlier one could not make.
func (j *Journal) Write(r Request, plan func(*Tx) error) (Result, error) {
	it, err := j.write(r, plan)
	if err != nil {
		return Result{}, err
	}
	if j.Proposer != nil {
		_ = j.Settle(r.Study) // what fails now stays pending and is tried again later
		if now, err := j.load(it.name()); err == nil {
			it = now
		}
	}
	return it.result(), nil
}

// WriteLocked is Write for a caller who holds dispatch.lock, and for nobody else.
// Making a proposal takes that lock, so all that are pending stay so: the next
// Write of the study makes them. The caller cannot count on one, and has to call
// Settle once it has released the lock.
func (j *Journal) WriteLocked(r Request, plan func(*Tx) error) (Result, error) {
	it, err := j.write(r, plan)
	if err != nil {
		return Result{}, err
	}
	return it.result(), nil
}

// write publishes what plan planned, and leaves the proposals alone.
func (j *Journal) write(r Request, plan func(*Tx) error) (*intent, error) {
	it, err := r.intent()
	if err != nil {
		return nil, err
	}
	return it, j.hold(r.Study, it.Locks, r.Beside, func() error {
		if old, err := j.claimed(it); err != nil {
			return err
		} else if old != nil {
			*it = *old
			return nil
		}
		it.At = time.Now().UTC()
		tx := &Tx{View{Study: r.Study, journal: j, locks: it.Locks, beside: r.Beside}, it}
		if err := plan(tx); err != nil {
			return err
		}
		if len(it.files()) == 0 && !r.Empty {
			return ErrInvalid
		}
		return j.commit(it)
	})
}

// intent is the change that a request begins with.
func (r Request) intent() (*intent, error) {
	if !fs.ID(r.ID) {
		return nil, ErrInvalid
	}
	body, err := json.Marshal(r.Body)
	if err != nil {
		return nil, ErrInvalid
	}
	// Whoever calls a package directly has not been through Parse.
	if err = Reserved(body, nil); err != nil {
		return nil, err
	}
	locks, _ := ordered(r.Locks)
	beside, err := besides(r.Study, r.Beside)
	if err != nil {
		return nil, err
	}
	asked := map[string]any{"op": r.Op, "body": r.Body, "by": r.By, "locks": locks}
	if len(beside) > 0 { // most requests name nobody, and keep the digest that they had
		asked["beside"] = beside
	}
	sha, err := Digest(asked)
	return &intent{Study: r.Study, RequestID: r.ID, RequestSHA256: sha, Locks: locks, By: r.By, State: prepared,
		Outputs: []Stored{}, Decisions: []Stored{}, Proposals: []Proposal{}}, err
}

// Answered gives the result of a request that was already carried out. A caller
// asks before it checks what can have changed since.
func (j *Journal) Answered(r Request) (Result, bool, error) {
	it, err := r.intent()
	if err != nil {
		return Result{}, false, err
	}
	var old *intent
	// The intent is one's own, so this waits for no other study.
	err = j.hold(r.Study, it.Locks, nil, func() (err error) {
		old, err = j.claimed(it)
		return err
	})
	if err != nil || old == nil {
		return Result{}, false, err
	}
	return old.result(), true, nil
}

func (j *Journal) commit(it *intent) error {
	if err := j.begin(it); err != nil {
		return err
	}
	j.point(prepared)
	// The mark follows the intent, so whoever finds a mark finds its intent.
	if err := replace(j.Root, it.mark(), nil); err != nil {
		return err
	}
	j.point("marked")
	if err := j.check(it.name()); err != nil {
		return errors.Join(err, j.finish(it))
	}
	it.State = committed
	if err := j.save(it); err != nil {
		return err
	}
	j.point(committed)
	return j.finish(it)
}

// Status reads the result of an earlier request, with the state of each of its
// proposals.
func (j *Journal) Status(s Study, request string) (Result, error) {
	var out Result
	err := j.hold(s, levels, nil, func() error {
		it, err := j.load(intentName(s, request))
		if errors.Is(err, os.ErrNotExist) || err == nil && it.State != published {
			return ErrNotFound
		}
		if err == nil {
			out = it.result()
		}
		return err
	})
	return out, err
}

// Studies lists the studies that have a stored object of a kind.
func (j *Journal) Studies(kind string) ([]Study, error) {
	p, ok := placeOf(kind)
	if !ok {
		return nil, ErrKind
	}
	return j.studies(p.top)
}

func (j *Journal) studies(top string) ([]Study, error) {
	names, err := list(j.Root, top)
	if err != nil {
		return nil, err
	}
	out := []Study{}
	for _, n := range names {
		if s, ok := parseStudy(n); ok {
			out = append(out, s)
		}
	}
	return out, nil
}

// Recover finishes everything that an earlier process left. The core calls it
// once when it starts.
func (j *Journal) Recover() error {
	all, err := j.studies("intents")
	if err != nil {
		return err
	}
	for _, s := range all {
		err = errors.Join(err, j.hold(s, levels, nil, func() error { return nil }), j.Settle(s))
	}
	return err
}

// Keep stores bytes that are too large for an intent, such as an imported file,
// in the library of a study. The first content of a name stays. Nothing refers
// to it until a version does.
func (j *Journal) Keep(s Study, name string, data []byte) error {
	return j.hold(s, []Lock{Library}, nil, func() error {
		file := path.Join("library", s.Dir(), name)
		if _, err := j.Root.Lstat(file); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return replace(j.Root, file, data)
	})
}

// Kept reads such bytes. They never change, so it needs no lock.
func (j *Journal) Kept(s Study, name string) ([]byte, error) {
	if !s.valid() {
		return nil, ErrInvalid
	}
	b, err := read(j.Root, path.Join("library", s.Dir(), name))
	return b, missing(err)
}

// Resolve reads a reference from outside any lock.
func (j *Journal) Resolve(r Ref) (Object, error) {
	locks := levels
	if p, ok := placeOf(r.Kind); !ok {
		return Object{}, ErrKind
	} else if p.lock != "" {
		locks = []Lock{p.lock}
	}
	var o Object
	err := j.Read(r.Study, locks, func(v *View) (err error) { o, err = v.Resolve(r); return err })
	return o, err
}

// Tx plans the outputs of one write.
type Tx struct {
	View
	it *intent
}

func (t *Tx) By() Actor     { return t.it.By }
func (t *Tx) At() time.Time { return t.it.At }

func (t *Tx) add(list *[]Stored, p place, kind, id string, version int, content []byte) Object {
	s := Stored{p.file(t.Study, id, version), kind, id, version, content, fs.Hash(content)}
	*list = append(*list, s)
	t.planned = append(t.planned, s)
	return s.object(t.Study)
}

// Put plans the version after base.
func (t *Tx) Put(kind, id string, base int, content any) (Object, error) {
	b, err := json.Marshal(content)
	if err != nil {
		return Object{}, ErrInvalid
	}
	return t.Add(Output{kind, id, base, b})
}

func (t *Tx) Add(o Output) (Object, error) {
	s, err := t.plan(o)
	if err != nil {
		return Object{}, err
	}
	t.it.Outputs = append(t.it.Outputs, s)
	t.planned = append(t.planned, s)
	return s.object(t.Study), nil
}

// Append plans the next line of a log. The line receives its number.
func (t *Tx) Append(kind, id string, line func(seq int) any) (int, error) {
	p := kinds[kind]
	old, err := t.Lines(kind, id)
	if err != nil {
		return 0, err
	}
	seq := len(old) + 1
	b, err := Canonical(line(seq))
	if err != nil {
		return 0, err
	}
	t.add(&t.it.Outputs, p, kind, id, seq, b)
	return seq, nil
}

// Decide plans a decision of the researcher. It has to supersede the standing
// decision of the same matter, if there is one.
func (t *Tx) Decide(d Decision, same func(json.RawMessage) bool) (Ref, error) {
	if !t.it.By.researcher {
		return Ref{}, ErrIdentity
	}
	p, ok := placeOf(d.Target.Kind)
	if matters[d.Kind] == "" || !ok || !t.holds(p.lock) {
		return Ref{}, ErrInvalid
	}
	for _, r := range append([]Ref{d.Target}, d.Basis...) {
		if _, err := t.Resolve(r); err != nil {
			return Ref{}, err
		}
	}
	old, err := t.Standing(d.Kind, d.Target, same)
	if err != nil {
		return Ref{}, err
	}
	if (old == nil) != (d.Supersedes == nil) || old != nil && old.Ref.ID != *d.Supersedes {
		return Ref{}, ErrDecision
	}
	if d.Basis == nil {
		d.Basis = []Ref{}
	}
	d.By, d.At = t.it.By, t.it.At
	b, err := json.Marshal(d)
	if err != nil {
		return Ref{}, ErrInvalid
	}
	id, err := Digest([]any{t.it.RequestID, len(t.it.Decisions)})
	if err != nil {
		return Ref{}, err
	}
	return t.add(&t.it.Decisions, decisions, decisionKind, "d-"+id[:32], 0, b).Ref, nil
}
