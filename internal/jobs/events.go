// Package jobs journals and supervises work in an Ariadne workspace.
package jobs

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var safe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$`)
var ErrConflict = errors.New("工作绑定冲突")
var ErrBudget = errors.New("等待费用确认")
var ErrUnverified = errors.New("无法核实工作")

func token() string { return rand.Text() }
func raw(x any) []byte {
	b, e := json.Marshal(x)
	if e != nil {
		panic(e)
	}
	return b
}
func sum(b []byte) string  { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func ID(req string) string { return "job-" + sum([]byte(req))[:32] }
func now() string          { return time.Now().UTC().Format(time.RFC3339Nano) }
func (s *Store) load(name string, x any) error {
	b, e := s.Root.ReadFile(name)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, x)
}
func (s *Store) write(name string, x any, exclusive bool) error {
	dir := path.Dir(name)
	if e := s.Root.MkdirAll(dir, 0700); e != nil {
		return e
	}
	tmp := name
	if !exclusive {
		tmp = dir + "/.tmp-" + token()
	}
	f, e := s.Root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	data := raw(x)
	if strings.HasPrefix(name, "budget/v") {
		half := len(data) / 2
		if _, e = f.Write(data[:half]); e == nil {
			e = s.stage("price-half")
		}
		if e != nil {
			f.Close()
			return e
		}
		data = data[half:]
	}
	if strings.HasPrefix(name, "active/") {
		if err := s.stage("active-created"); err != nil {
			f.Close()
			return err
		}
		if _, err := f.Write(data[:1]); err != nil {
			f.Close()
			return err
		}
		if err := s.stage("active-writing"); err != nil {
			f.Close()
			return err
		}
		data = data[1:]
	}
	_, e = f.Write(data)
	if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
		return e
	}
	if !exclusive {
		if strings.HasPrefix(name, "budget/v") {
			if e = s.stage("price-rename"); e != nil {
				return e
			}
		}
		if e = s.Root.Rename(tmp, name); e != nil {
			return e
		}
	}
	return s.syncDir(dir)
}

// The journal has already been synced. Readers only need an atomic
// snapshot here. On startup the log replaces any missing projection.
func (s *Store) project(name string, x any) error {
	dir := path.Dir(name)
	if e := s.Root.MkdirAll(dir, 0700); e != nil {
		return e
	}
	tmp := dir + "/.tmp-" + token()
	if e := s.Root.WriteFile(tmp, raw(x), 0600); e != nil {
		return e
	}
	return s.Root.Rename(tmp, name)
}
func (s *Store) syncDir(dir string) error {
	f, e := s.Root.Open(dir)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}

// ErrReceived refuses work in the workspace of an opened handoff.
var ErrReceived = fmt.Errorf("交接包工作區只供閱讀: %w", fs.ErrPermission)

// Received reports a workspace that came out of a handoff. Such a workspace
// carries evidence only. Any one of the three marks is enough, so removing the
// relocation file does not turn it into a place where work can run.
func Received(work *os.Root) error {
	for _, name := range []string{"relocation.json", "events-index.json"} {
		if _, e := work.Lstat(name); e == nil {
			return ErrReceived
		} else if !errors.Is(e, fs.ErrNotExist) {
			return e
		}
	}
	dir, e := filepath.EvalSymlinks(work.Name())
	if e == nil {
		dir, e = filepath.Abs(dir)
	}
	if e != nil {
		return e
	}
	if _, e = os.Lstat(filepath.Join(dir, "..", "bundle.json")); e == nil {
		return ErrReceived
	} else if !errors.Is(e, fs.ErrNotExist) {
		return e
	}
	return nil
}

// leased is a locked file. Closing it ends the lock explicitly: a process that is
// being started can hold a copy of the file for a moment, and closing ours would
// leave the lock with it. Then recovery would pass over a job that nobody runs.
type leased struct{ *os.File }

func (l leased) Close() error {
	syscall.Flock(int(l.Fd()), syscall.LOCK_UN)
	return l.File.Close()
}

func (s *Store) lock(name string, nb bool) (*leased, error) {
	if e := Received(s.Root); e != nil {
		return nil, e
	}
	f, e := s.Root.OpenFile(name, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	// Concurrent first opens on Darwin can lose the O_CREAT lookup.
	// Only join the winner's permanent lock file.
	if errors.Is(e, os.ErrNotExist) {
		f, e = s.Root.OpenFile(name, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	}
	if e != nil {
		return nil, e
	}
	flags := syscall.LOCK_EX
	if nb {
		flags |= syscall.LOCK_NB
	}
	for {
		e = syscall.Flock(int(f.Fd()), flags)
		if e != syscall.EINTR {
			break
		}
	}
	if e != nil {
		f.Close()
		return nil, e
	}
	return &leased{f}, nil
}
func (s *Store) Locked(fn func() error) error {
	l, e := s.lock("dispatch.lock", false)
	if e != nil {
		return e
	}
	defer l.Close()
	if e = s.RepairDirtyLocked(); e != nil {
		return e
	}
	return fn()
}

type Event struct {
	Seq    int64           `json:"seq"`
	At     string          `json:"at"`
	TaskID string          `json:"task_id"`
	JobID  string          `json:"job_id"`
	Type   string          `json:"type"`
	Data   json.RawMessage `json:"data"`
}
type Cursor struct{ Offset, Seq int64 }

// A notification is only a hint. A reader subscribes before the read so
// an append between draining the backlog and sleeping cannot get lost.
var wake = make(chan struct{})
var wakeMu sync.Mutex

func notify()                    { wakeMu.Lock(); close(wake); wake = make(chan struct{}); wakeMu.Unlock() }
func subscribe() <-chan struct{} { wakeMu.Lock(); defer wakeMu.Unlock(); return wake }

// Find the last two line boundaries without scanning the entire journal.
func tail(f *os.File) (seq, end int64, torn bool, err error) {
	info, e := f.Stat()
	if e != nil {
		return 0, 0, false, e
	}
	size := info.Size()
	var part []byte
	for pos := size; pos > 0; {
		start := max(int64(0), pos-8192)
		buf := make([]byte, pos-start)
		if _, e = f.ReadAt(buf, start); e != nil {
			return 0, 0, false, e
		}
		pos = start
		if end == 0 {
			i := bytes.LastIndexByte(buf, '\n')
			if i < 0 {
				continue
			}
			end = pos + int64(i) + 1
			buf = buf[:i]
		}
		i := bytes.LastIndexByte(buf, '\n')
		part = append(buf[i+1:], part...)
		if i >= 0 || pos == 0 {
			break
		}
	}
	if end > 0 {
		var ev Event
		if json.Unmarshal(part, &ev) != nil || ev.Seq < 1 {
			return 0, 0, false, ErrUnverified
		}
		seq = ev.Seq
	}
	return seq, end, size != end, nil
}

// Emit requires dispatch.lock. Events are durable before their projections.
func (s *Store) Emit(kind, task, id string, v any) error {
	f, e := s.Root.OpenFile("events.jsonl", os.O_RDWR|os.O_APPEND|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	seq, end, torn, e := tail(f)
	if e != nil {
		return e
	}
	add := func(k, t, j string, data any) error {
		seq++
		if _, err := f.Write(append(raw(Event{seq, now(), t, j, k, raw(data)}), '\n')); err != nil {
			return err
		}
		if err := f.Sync(); err != nil {
			return err
		}
		notify()
		return nil
	}
	if torn {
		if e = f.Truncate(end); e != nil {
			return e
		}
		if e = add("log_repaired", "", "", nil); e != nil {
			return e
		}
	}
	return add(kind, task, id, v)
}

// Keep only a committed cursor. A partial line is always reread from its start.
func (s *Store) Read(c *Cursor) ([]Event, error) {
	out := []Event{}
	f, e := s.Root.Open("events.jsonl")
	if errors.Is(e, os.ErrNotExist) {
		return out, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	if _, e = f.Seek(c.Offset, 0); e != nil {
		return nil, e
	}
	r := bufio.NewReader(f)
	for {
		line, e := r.ReadBytes('\n')
		if e == io.EOF {
			return out, nil
		}
		if e != nil {
			return nil, e
		}
		var v Event
		if json.Unmarshal(line, &v) != nil || v.Seq != c.Seq+1 {
			return out, ErrUnverified
		}
		c.Offset += int64(len(line))
		c.Seq = v.Seq
		out = append(out, v)
	}
}

// Handler serves the log. Before anybody gets to read events, show says whether
// their content may be read now. Without it they only tell that something happened.
func (s *Store) Handler(show func([]Event) error) http.Handler {
	mux := http.NewServeMux()
	serve := func(w http.ResponseWriter, r *http.Request) {
		var after int64
		if a := r.URL.Query().Get("after"); a != "" {
			n, e := strconv.ParseInt(a, 10, 64)
			if e != nil || n < 0 {
				http.Error(w, "invalid after", 400)
				return
			}
			after = n
		}
		stream := r.URL.Path == "/v1/events/stream"
		var c Cursor
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		for {
			signal := subscribe()
			rows, e := s.Read(&c)
			if e != nil {
				if c.Offset == 0 {
					http.Error(w, "event log inconsistent", 409)
				}
				return
			}
			for len(rows) > 0 && rows[0].Seq <= after {
				rows = rows[1:]
			}
			withhold(rows, show)
			if !stream {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]any{"events": rows})
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			for _, ev := range rows {
				if _, e = fmt.Fprintf(w, "id: %d\ndata: %s\n\n", ev.Seq, raw(ev)); e != nil {
					return
				}
			}
			if e = http.NewResponseController(w).Flush(); e != nil {
				return
			}
			select {
			case <-signal:
			case <-tick.C:
			case <-r.Context().Done():
				return
			}
		}
	}
	mux.HandleFunc("GET /v1/events", serve)
	mux.HandleFunc("GET /v1/events/stream", serve)
	return mux
}

func withhold(rows []Event, show func([]Event) error) {
	if show(rows) == nil {
		return
	}
	for i := range rows {
		if show(rows[i:i+1]) != nil {
			rows[i].Data = nil
		}
	}
}
