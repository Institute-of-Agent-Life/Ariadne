package layout

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const (
	lockFile    = ".lock"
	pendingFile = "pending.json"
	eventLog    = "events.jsonl"
	feedbackLog = "feedback.jsonl"
	presetLog   = "presets.jsonl"
	researcher  = "_researcher"
)

// Store keeps everything under layouts/ in an existing workspace. A study and
// the researcher's own settings have separate locks. No operation holds both.
type Store struct {
	Workspace string
	stage     func(string)
	fault     func(string) error // Runs before each sync, with its name.
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }
func moment(at string) bool {
	_, err := time.Parse(time.RFC3339Nano, at)
	return err == nil && strings.HasSuffix(at, "Z")
}

// room is one folder under its lock. It counts an interrupted write as what
// the next writer makes of it.
type room struct {
	root     *os.Root
	name     string
	events   []Event
	feedback []Entry
	presets  []saved
	settings []change // Only for a writer.
	left     leftover
	// claims holds the record that each request id of the folder stands for.
	claims map[string]any
	stage  func(string)
	fault  func(string) error
}

// leftover is what an interrupted writer left on the disk.
type leftover struct {
	cleanup fs.Cleanup
	torn    map[string]int64 // The length of the whole lines of a journal.
	intent  *pending
	lost    bool  // The version of the intent was never published.
	rows    []row // The rows of the intent that are missing.
}

// folder finds one directory under layouts/. A study's name contains an @,
// which fs.Dir does not accept, so its spelling is checked here. Many disks
// open a folder under another case as well. So a name counts only when it was
// listed exactly, and a new one is listed again after it was made.
func (s *Store) folder(name string, create bool) (*os.Root, error) {
	if name == "" {
		return nil, ErrInvalid
	}
	work, err := fs.Root(s.Workspace)
	if err != nil {
		return nil, err
	}
	defer work.Close()
	dir, err := fs.Dir(work, create, "layouts")
	if err != nil {
		return nil, err
	}
	listed := func() (bool, error) {
		names, err := fs.Names(work, dir)
		for _, n := range names {
			if n != name && strings.EqualFold(n, name) {
				return false, ErrInvalid
			}
		}
		return slices.Contains(names, name), err
	}
	found, err := listed()
	if err != nil {
		return nil, err
	}
	file := path.Join(dir, name)
	if !found && s.stage != nil {
		s.stage("listed")
	}
	if !found && create {
		made := work.Mkdir(file, 0700)
		if made != nil && !errors.Is(made, os.ErrExist) {
			return nil, made
		}
		if found, err = listed(); err != nil {
			if made == nil {
				work.Remove(file) // Two spellings side by side would block both.
			}
			return nil, err
		}
	}
	if !found {
		return nil, os.ErrNotExist
	}
	info, err := work.Lstat(file)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, ErrDamaged
	}
	if _, err = work.Lstat(path.Join(file, lockFile)); create && errors.Is(err, os.ErrNotExist) {
		// The lock is made after this. So a folder with a lock is durable,
		// whoever made it and wherever that writer stopped.
		if err = durable(work, s.fault, dir, "."); err != nil {
			return nil, err
		}
	}
	return work.OpenRoot(file)
}

// look reads a folder and changes nothing on the disk, not even to finish an
// interrupted write or to create the lock. A study that has no layouts yet
// reads as empty.
func look[T any](s *Store, name string, fn func(*room) (T, error)) (T, error) {
	var none T
	root, err := s.folder(name, false)
	if errors.Is(err, os.ErrNotExist) {
		return fn(&room{name: name})
	}
	if err != nil {
		return none, err
	}
	defer root.Close()
	for {
		lock, err := shared(root)
		if err != nil {
			return none, err
		}
		out, rm := none, &room{root: root, name: name}
		if err = rm.load(); err == nil {
			out, err = fn(rm)
		}
		if lock != nil {
			lock.Close()
			return out, err
		}
		// The first writer creates the lock. If it came meanwhile, this may
		// have read half of its work.
		if _, e := root.Lstat(lockFile); errors.Is(e, os.ErrNotExist) {
			return out, err
		}
	}
}

// shared waits for the writer. It returns nil when nobody ever wrote.
func shared(root *os.Root) (*os.File, error) {
	f, err := fs.File(root, lockFile, os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for {
		if err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH); err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// write takes the lock and finishes an interrupted write first. Then fn gets
// the record that the request id already stands for, nil for a new id.
func (s *Store) write(name, request string, fn func(rm *room, old any) error) error {
	if !fs.ID(request) {
		return ErrInvalid
	}
	root, err := s.folder(name, true)
	if err != nil {
		return err
	}
	defer root.Close()
	lock, err := fs.Lock(root, lockFile)
	if err != nil {
		return err
	}
	defer lock.Close()
	rm := &room{root: root, name: name, stage: s.stage, fault: s.fault}
	if err = rm.load(); err != nil {
		return err
	}
	if rm.settings, err = rm.changes(); err != nil {
		return err
	}
	if err = rm.register(); err != nil {
		return err
	}
	if err = rm.settle(); err != nil {
		return err
	}
	return fn(rm, rm.claims[request])
}

// register is the only place that says which request ids are in use. A layout
// is known by its event. The event of a suggestion or of an answer shares the
// id of its feedback row.
func (rm *room) register() error {
	rm.claims = map[string]any{}
	ok := true
	claim := func(id string, record any) {
		ok = ok && fs.ID(id) && rm.claims[id] == nil
		rm.claims[id] = record
	}
	for _, e := range rm.feedback {
		claim(e.RequestID, e)
	}
	for _, e := range rm.events {
		if kind := map[string]string{"suggested": "shown", "feedback": "response"}[e.Type]; kind != "" {
			row, found := rm.claims[e.RequestID].(Entry)
			ok = ok && found && row.Type == kind
			continue
		}
		claim(e.RequestID, e)
	}
	for _, p := range rm.presets {
		claim(p.RequestID, p)
	}
	for _, c := range rm.settings {
		claim(c.RequestID, c)
	}
	if !ok {
		return ErrDamaged
	}
	return nil
}

// journal reads the committed rows and adds those that an interrupted write
// still owes. A torn last line was never acknowledged and does not count. A
// damaged complete line is reported.
func journal[T any](rm *room, name string) ([]T, error) {
	var raw []byte
	f, err := fs.File(rm.root, name, os.O_RDONLY)
	if err == nil {
		raw, err = io.ReadAll(f)
		f.Close()
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	lines := bytes.SplitAfter(raw, []byte("\n"))
	last := len(lines) - 1
	if len(lines[last]) > 0 {
		rm.left.torn[name] = int64(len(raw) - len(lines[last]))
	}
	lines = lines[:last]
	if rm.left.intent != nil && !rm.left.lost {
		for _, r := range rm.left.intent.Rows {
			if r.Log != name {
				continue
			}
			line := append(bytes.Clone(r.Line), '\n')
			switch {
			case r.N == len(lines)+1:
				lines = append(lines, line)
				rm.left.rows = append(rm.left.rows, r)
			case r.N < 1 || r.N > len(lines) || !bytes.Equal(lines[r.N-1], line):
				return nil, ErrDamaged
			}
		}
	}
	out := make([]T, len(lines))
	for i, line := range lines {
		if fs.Decode(line, &out[i]) != nil {
			return nil, ErrDamaged
		}
	}
	return out, nil
}

// load reads and checks everything without a change on the disk.
func (rm *room) load() (err error) {
	rm.left.torn = map[string]int64{}
	for dir, levels := range map[string]int{"envs": 1, "presets": 1, "settings": 0} {
		if err = rm.left.cleanup.Tree(rm.root, dir, levels); err != nil {
			return err
		}
	}
	if _, err = rm.root.Lstat(".tmp-" + pendingFile); err == nil {
		rm.left.cleanup = append(rm.left.cleanup, ".tmp-"+pendingFile)
	}
	if err = rm.intent(); err != nil {
		return err
	}
	if rm.events, err = journal[Event](rm, eventLog); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i, e := range rm.events {
		if e.Seq != int64(i)+1 || !moment(e.At) || !fs.ID(e.RequestID) || seen[e.RequestID] {
			return ErrDamaged
		}
		seen[e.RequestID] = true
	}
	if rm.feedback, err = journal[Entry](rm, feedbackLog); err != nil {
		return err
	}
	rm.presets, err = journal[saved](rm, presetLog)
	return err
}

// intent decides what becomes of an interrupted write. A published version
// gets its missing rows. One that was not published does not count.
func (rm *room) intent() error {
	var p pending
	err := fs.Read(rm.root, pendingFile, &p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if p.SHA256 != p.digest() {
		return ErrDamaged
	}
	rm.left.intent = &p
	if p.File == "" {
		return nil
	}
	var body json.RawMessage
	err = fs.Read(rm.root, p.File, &body)
	if errors.Is(err, os.ErrNotExist) {
		rm.left.lost = true
		return nil
	}
	if err == nil && !bytes.Equal(body, p.Body) {
		return ErrDamaged
	}
	return err
}

// row is one journal line at a fixed position, counted from one.
type row struct {
	Log  string          `json:"log"`
	N    int             `json:"n"`
	Line json.RawMessage `json:"line"`
}

// pending names everything that one operation writes. It reaches the disk
// first, so that the next operation can finish or drop the whole.
type pending struct {
	File   string          `json:"file"`
	Body   json.RawMessage `json:"body"`
	Rows   []row           `json:"rows"`
	SHA256 string          `json:"sha256"`
}

func (p pending) digest() string { p.SHA256 = ""; return fs.Digest(p) }

func (rm *room) phase(at string) {
	if rm.stage != nil {
		rm.stage(at)
	}
}

func (rm *room) add(p *pending, log string, n int, v any) error {
	line, err := json.Marshal(v)
	p.Rows = append(p.Rows, row{log, n, line})
	return err
}

func (rm *room) publish(file string, body json.RawMessage) error {
	if _, err := fs.Dir(rm.root, true, strings.Split(path.Dir(file), "/")...); err != nil {
		return err
	}
	return fs.Publish(rm.root, file, body, rm.stage)
}

func (rm *room) commit(p pending) error {
	p.SHA256 = p.digest()
	if err := fs.Publish(rm.root, pendingFile, p, nil); err != nil {
		return err
	}
	rm.phase("pending")
	if p.File != "" {
		if err := rm.publish(p.File, p.Body); err != nil {
			return err
		}
	}
	return rm.finish(p, p.Rows)
}

// finish appends the rows and then gives the intent up. An interrupted writer
// may have left a version or a row that can be read but was never synced. So
// everything that the intent names is synced first, also what was there.
func (rm *room) finish(p pending, rows []row) error {
	for _, r := range rows {
		if err := rm.append(r); err != nil {
			return err
		}
		rm.phase("row")
	}
	var names []string
	for _, r := range p.Rows {
		if !slices.Contains(names, r.Log) {
			names = append(names, r.Log)
		}
	}
	return rm.release(append(names, folders(p.File)...))
}

// folders lists the folders that lead to a file, the deepest one first.
func folders(file string) []string {
	out := []string{"."}
	for dir := path.Dir(file); file != "" && dir != "."; dir = path.Dir(dir) {
		out = slices.Insert(out, len(out)-1, dir)
	}
	return out
}

// release removes the intent once the named files and folders are durable.
func (rm *room) release(names []string) error {
	if err := durable(rm.root, rm.fault, names...); err != nil {
		return err
	}
	rm.phase("synced")
	return fs.Remove(rm.root, pendingFile)
}

// durable syncs files and folders one after the other.
func durable(root *os.Root, fault func(string) error, names ...string) error {
	for _, name := range names {
		if fault != nil {
			if err := fault(name); err != nil {
				return err
			}
		}
		if err := fs.Sync(root, name); err != nil {
			return err
		}
	}
	return nil
}

func (rm *room) append(r row) error {
	f, err := fs.File(rm.root, r.Log, os.O_CREATE|os.O_WRONLY|os.O_APPEND)
	if err != nil {
		return err
	}
	_, err = f.Write(append(bytes.Clone(r.Line), '\n'))
	return errors.Join(err, f.Close())
}

func (rm *room) cut(name string, end int64) error {
	f, err := fs.File(rm.root, name, os.O_WRONLY)
	if err != nil {
		return err
	}
	if err = errors.Join(f.Truncate(end), f.Close()); err != nil {
		return err
	}
	return durable(rm.root, rm.fault, name)
}

// settle brings the disk to the state that load has worked out. A version
// that was not published is kept as a copy and dropped, so that a retry
// starts from the same base.
func (rm *room) settle() error {
	l := rm.left
	var keep func() error
	if l.lost {
		copies, err := fs.ReadConflicts[pending](rm.root, path.Dir(l.intent.File), nil)
		if err != nil {
			return err
		}
		keep = copies.Plan(rm.root, *l.intent)
	}
	if err := l.cleanup.Apply(rm.root); err != nil {
		return err
	}
	for name, end := range l.torn {
		if err := rm.cut(name, end); err != nil {
			return err
		}
	}
	if l.intent == nil {
		return nil
	}
	if keep != nil {
		if err := keep(); err != nil {
			return err
		}
		return rm.release(folders(path.Join(path.Dir(l.intent.File), "conflicts", "copy")))
	}
	return rm.finish(*l.intent, l.rows)
}

// history reads every version in dir. A missing directory is empty.
func history[T any](rm *room, dir string, check func(T, int) string) ([]T, error) {
	if rm.root == nil {
		return nil, nil
	}
	if _, err := fs.Dir(rm.root, false, strings.Split(dir, "/")...); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return fs.History(rm.root, dir, check)
}
