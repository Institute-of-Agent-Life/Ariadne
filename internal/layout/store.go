package layout

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"strings"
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
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }
func moment(at string) bool {
	_, err := time.Parse(time.RFC3339Nano, at)
	return err == nil && strings.HasSuffix(at, "Z")
}

// room is one locked folder with its interrupted write already settled.
type room struct {
	root     *os.Root
	events   []Event
	feedback []Entry
	presets  []saved
	stage    func(string)
}

// folder finds one directory under layouts/. A study's name contains an @,
// which fs.Dir does not accept, so its spelling is checked here.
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
	names, err := fs.Names(work, dir)
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		if n != name && strings.EqualFold(n, name) {
			return nil, ErrInvalid
		}
	}
	dir = path.Join(dir, name)
	if create {
		if err = work.Mkdir(dir, 0700); err == nil {
			err = fs.Sync(work, "layouts")
		}
		if err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	info, err := work.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, ErrDamaged
	}
	return work.OpenRoot(dir)
}

func (s *Store) enter(root *os.Root, fn func(*room) error) error {
	defer root.Close()
	lock, err := fs.Lock(root, lockFile)
	if err != nil {
		return err
	}
	defer lock.Close()
	rm := &room{root: root, stage: s.stage}
	if err = rm.settle(); err != nil {
		return err
	}
	return fn(rm)
}

// read leaves a study that has no layouts yet without a folder.
func (s *Store) read(name string, fn func(*room) error) error {
	root, err := s.folder(name, false)
	if errors.Is(err, os.ErrNotExist) {
		return fn(&room{})
	}
	if err != nil {
		return err
	}
	return s.enter(root, fn)
}
func (s *Store) write(name, request string, fn func(*room) error) error {
	if !fs.ID(request) {
		return ErrInvalid
	}
	root, err := s.folder(name, true)
	if err != nil {
		return err
	}
	return s.enter(root, fn)
}

// lines reads the committed rows of a journal. A torn last line was never
// acknowledged and is cut off. A damaged complete line stays and is reported.
func lines[T any](r *os.Root, name string) ([]T, error) {
	f, err := fs.File(r, name, os.O_RDWR)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []T
	var end int64
	for in := bufio.NewReader(f); ; {
		line, err := in.ReadBytes('\n')
		if err == io.EOF {
			if len(line) == 0 {
				return out, nil
			}
			return out, errors.Join(f.Truncate(end), f.Sync())
		}
		if err != nil {
			return nil, err
		}
		var v T
		if fs.Decode(line, &v) != nil {
			return nil, ErrDamaged
		}
		out, end = append(out, v), end+int64(len(line))
	}
}

func (rm *room) load() (err error) {
	if rm.events, err = lines[Event](rm.root, eventLog); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i, e := range rm.events {
		if e.Seq != int64(i)+1 || !moment(e.At) || !fs.ID(e.RequestID) || seen[e.RequestID] {
			return ErrDamaged
		}
		seen[e.RequestID] = true
	}
	if rm.feedback, err = lines[Entry](rm.root, feedbackLog); err != nil {
		return err
	}
	rm.presets, err = lines[saved](rm.root, presetLog)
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
	return rm.finish(p)
}

func (rm *room) finish(p pending) error {
	for _, r := range p.Rows {
		if err := rm.append(r); err != nil {
			return err
		}
		rm.phase("row")
	}
	return fs.Remove(rm.root, pendingFile)
}

func (rm *room) append(r row) error {
	f, err := fs.File(rm.root, r.Log, os.O_CREATE|os.O_RDWR|os.O_APPEND)
	if err != nil {
		return err
	}
	defer f.Close()
	old, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	line := append(bytes.Clone(r.Line), '\n')
	switch rows := bytes.SplitAfter(old, []byte("\n")); {
	case len(rows) > r.N && bytes.Equal(rows[r.N-1], line):
		return nil // Written before the interruption.
	case len(rows) != r.N:
		return ErrDamaged
	}
	if _, err = f.Write(line); err != nil {
		return err
	}
	if err = f.Sync(); err == nil && len(old) == 0 {
		err = fs.Sync(rm.root, ".")
	}
	return err
}

// settle runs before anything else under the lock. A version that was
// published gets its missing rows. One that was not is kept as a copy and
// dropped, so that a retry starts from the same base.
func (rm *room) settle() error {
	var cleanup fs.Cleanup
	for dir, levels := range map[string]int{"envs": 1, "presets": 1, "settings": 0} {
		if err := cleanup.Tree(rm.root, dir, levels); err != nil {
			return err
		}
	}
	if _, err := rm.root.Lstat(".tmp-" + pendingFile); err == nil {
		cleanup = append(cleanup, ".tmp-"+pendingFile)
	}
	if err := rm.load(); err != nil {
		return err
	}
	var p pending
	err := fs.Read(rm.root, pendingFile, &p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if e := cleanup.Apply(rm.root); e != nil || err != nil {
		return e
	}
	if p.SHA256 != p.digest() {
		return ErrDamaged
	}
	if p.File != "" {
		var body json.RawMessage
		err = fs.Read(rm.root, p.File, &body)
		if errors.Is(err, os.ErrNotExist) {
			if err = fs.KeepConflict(rm.root, path.Dir(p.File), p); err != nil {
				return err
			}
			return fs.Remove(rm.root, pendingFile)
		}
		if err != nil {
			return err
		}
		if !bytes.Equal(body, p.Body) {
			return ErrDamaged
		}
	}
	if err = rm.finish(p); err != nil {
		return err
	}
	return rm.load()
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
