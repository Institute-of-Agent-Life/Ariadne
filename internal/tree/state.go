package tree

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// What the researcher can say about the tree itself. None of it is a decision of
// the study, and none of it allows anything to run.
const (
	Later     = "later"
	KeepAll   = "keep_all"
	Archive   = "archive"
	Unarchive = "unarchive"
	Viewed    = "viewed"
)

// Action is a request to write one line of state. A target is a node such as
// run/r1, or the id of a pending item. Viewed names a snapshot instead, and the
// lanes it covers. No lanes mean all.
type Action struct {
	RequestID     string     `json:"request_id"`
	Kind          string     `json:"kind"`
	Target        string     `json:"target,omitempty"`
	SourceVersion string     `json:"source_version,omitempty"`
	Until         *time.Time `json:"until,omitempty"`
	Snapshot      string     `json:"snapshot_id,omitempty"`
	Scope         []Key      `json:"scope,omitempty"`
}

// Seen is how far the researcher has looked: the last number in each log, single
// events behind it, and the objects without a number.
type Seen struct {
	Logs    map[string]int64    `json:"logs"`
	Events  map[string][]int64  `json:"events"`
	Objects map[string][]string `json:"objects"`
}

func newSeen() Seen {
	return Seen{map[string]int64{}, map[string][]int64{}, map[string][]string{}}
}

// whole says whether nothing in it is null, which would read like empty.
func (s *Seen) whole() bool {
	null := s.Logs == nil || s.Events == nil || s.Objects == nil
	for _, list := range s.Events {
		null = null || list == nil
	}
	for _, list := range s.Objects {
		null = null || list == nil
	}
	return !null
}

type Record struct {
	Seq int `json:"seq"`
	Action
	// Seen has only what no earlier line has.
	Seen *Seen      `json:"seen,omitempty"`
	By   refs.Actor `json:"by"`
	At   time.Time  `json:"at"`
}

// state is what the lines add up to.
type state struct {
	archived map[string]bool
	holds    map[string]Action // by pending item
	seen     Seen
}

const stateDir = "tree-state"

// endFile has the number of the last line, so that one that is lost is missed.
func endFile(log string) string { return strings.TrimSuffix(log, ".jsonl") + ".end" }

func stateFile(s refs.Study) string { return stateDir + "/" + s.Dir() + ".jsonl" }

// lines reads the whole lines of the log and says where they end. What follows
// was never confirmed to anybody.
func lines(r *os.Root, name string) ([]Record, int64, error) {
	// Each line is written before its number. Read the other way round, the log can
	// only have more.
	least := 0
	mark, e := r.ReadFile(endFile(name))
	if e == nil {
		least, e = strconv.Atoi(string(mark))
	} else if errors.Is(e, os.ErrNotExist) {
		e = nil
	}
	if e != nil || least < 0 {
		least = math.MaxInt
	}
	f, e := fs.File(r, name, os.O_RDONLY)
	if errors.Is(e, os.ErrNotExist) {
		if least > 0 {
			return nil, 0, ErrDamaged
		}
		return nil, 0, nil
	}
	if e != nil {
		return nil, 0, e
	}
	defer f.Close()
	data, e := io.ReadAll(f)
	if e != nil {
		return nil, 0, e
	}
	out, end := []Record{}, int64(0)
	for line := range bytes.Lines(data) {
		if line[len(line)-1] != '\n' {
			break
		}
		var x Record
		if fs.Decode(line, &x) != nil || x.Seq != len(out)+1 || !x.whole() || !x.exact(line) {
			return out, end, ErrDamaged
		}
		out, end = append(out, x), end+int64(len(line))
	}
	if len(out) < least {
		return out, end, ErrDamaged
	}
	return out, end, nil
}

// whole checks that a line has what its kind needs. One that lacks something was
// not written by Act.
func (x Record) whole() bool {
	return x.Action.valid() && x.By.IsResearcher() && !x.At.IsZero() && (x.Kind == Viewed) == (x.Seen != nil) && (x.Seen == nil || x.Seen.whole()) && (len(x.Scope) == 0 || len(x.Seen.Logs) == 0)
}

// exact says whether the line is what Act writes for this record. A member that is
// missing reads like one that is empty or null, and only here the difference shows.
func (x Record) exact(line []byte) bool {
	raw, e := json.Marshal(x)
	return e == nil && bytes.Equal(append(raw, '\n'), line)
}

func (t *Tree) load(s refs.Study) (state, error) {
	all, _, e := lines(t.Root, stateFile(s))
	return fold(all), e
}

func fold(all []Record) state {
	s := state{map[string]bool{}, map[string]Action{}, newSeen()}
	for _, x := range all {
		switch x.Kind {
		case Archive, Unarchive:
			s.archived[x.Target] = x.Kind == Archive
		case Later, KeepAll:
			s.holds[x.Target] = x.Action
		case Viewed:
			s.seen = s.seen.with(*x.Seen)
		}
	}
	return s
}

// with takes the further of both in each log, and all events and objects of both.
func (s Seen) with(o Seen) Seen {
	out := newSeen()
	for _, x := range []Seen{s, o} {
		for log, seq := range x.Logs {
			out.Logs[log] = max(out.Logs[log], seq)
		}
		for log, list := range x.Events {
			out.Events[log] = union(out.Events[log], list)
		}
		for kind, ids := range x.Objects {
			out.Objects[kind] = union(out.Objects[kind], ids)
		}
	}
	return out
}

func union[T cmp.Ordered](a, b []T) []T {
	out := slices.Concat(a, b)
	slices.Sort(out)
	return slices.Compact(out)
}

// Act writes one line. A request that is sent again gets the line it has.
func (t *Tree) Act(study refs.Study, by refs.Actor, a Action) (Record, error) {
	var none Record
	if !by.IsResearcher() {
		return none, ErrIdentity
	}
	if !fs.ID(study.ID) || !a.valid() {
		return none, ErrInvalid
	}
	var out Record
	e := t.locked(study, func() error {
		all, end, e := lines(t.Root, stateFile(study))
		if e != nil {
			return e
		}
		for _, x := range all {
			if x.RequestID == a.RequestID {
				if out = x; !x.Action.same(a) {
					return ErrConflict
				}
				return nil
			}
		}
		out = Record{Seq: len(all) + 1, Action: a, By: by, At: t.now().UTC()}
		if e = t.check(study, &out, fold(all)); e != nil {
			return e
		}
		return t.append(stateFile(study), end, out)
	})
	if e != nil {
		return none, e
	}
	return out, nil
}

func (a Action) same(b Action) bool {
	x, _ := refs.Digest(a)
	y, _ := refs.Digest(b)
	return x == y
}

// valid checks that a request has what its kind needs, and nothing else.
func (a Action) valid() bool {
	target := a.Target != ""
	version := a.SourceVersion != ""
	until := a.Until != nil
	viewed := a.Snapshot != "" || len(a.Scope) > 0
	switch a.Kind {
	case Later:
		return fs.ID(a.RequestID) && target && version && until && !viewed
	case KeepAll:
		return fs.ID(a.RequestID) && target && version && !until && !viewed
	case Archive, Unarchive:
		return fs.ID(a.RequestID) && target && !version && !until && !viewed
	case Viewed:
		return fs.ID(a.RequestID) && !target && !version && !until && fs.ID(a.Snapshot)
	}
	return false
}

// check compares a new line with what the tree shows now.
func (t *Tree) check(study refs.Study, x *Record, s state) error {
	if x.Kind == Viewed {
		return t.look(study, x, s)
	}
	v, e := t.Open(study)
	if e != nil {
		return e
	}
	if x.Kind == Archive || x.Kind == Unarchive {
		kind, id, _ := strings.Cut(x.Target, "/")
		if v.nodes[Key{kind, id}] == nil {
			return ErrNotFound
		}
		if s.archived[x.Target] == (x.Kind == Archive) {
			return ErrChanged
		}
		return nil
	}
	i := slices.IndexFunc(v.items, func(i Item) bool { return i.ID == x.Target })
	switch {
	case i < 0:
		return ErrNotFound
	case v.items[i].Version != x.SourceVersion:
		return ErrChanged
	case x.Until != nil && !x.Until.After(x.At):
		return ErrInvalid
	}
	return nil
}

// locked keeps other writers of the same state away. A workspace that came out
// of a handoff is for reading only.
func (t *Tree) locked(study refs.Study, fn func() error) error {
	if e := jobs.Received(t.Root); e != nil {
		return e
	}
	if e := t.Root.MkdirAll(stateDir, 0700); e != nil {
		return e
	}
	f, e := fs.Lock(t.Root, stateDir+"/"+study.Dir()+".lock")
	if e != nil {
		return e
	}
	defer f.Close()
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}

// append writes after the last whole line. A write that fails is taken back, so
// that the same request can be sent again.
func (t *Tree) append(name string, end int64, x Record) error {
	line, e := json.Marshal(x)
	if e != nil {
		return ErrInvalid
	}
	f, e := fs.File(t.Root, name, os.O_CREATE|os.O_RDWR)
	if e != nil {
		return e
	}
	defer f.Close()
	if e = f.Truncate(end); e != nil {
		return e
	}
	_, e = f.WriteAt(append(line, '\n'), end)
	if e = errors.Join(e, f.Sync()); e != nil {
		return errors.Join(e, f.Truncate(end))
	}
	return errors.Join(fs.Sync(t.Root, stateDir), fs.Sync(t.Root, "."), t.mark(endFile(name), x.Seq))
}

// mark replaces the number of the last line. If that fails, the line is there all
// the same, and the request finds it when it is sent again.
func (t *Tree) mark(name string, seq int) error {
	tmp := name + ".tmp"
	f, e := fs.File(t.Root, tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY)
	if e != nil {
		return e
	}
	_, e = f.WriteString(strconv.Itoa(seq))
	if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
		return e
	}
	return errors.Join(t.Root.Rename(tmp, name), fs.Sync(t.Root, stateDir))
}
