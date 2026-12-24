package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

type transaction struct {
	*Store
	root     *os.Root
	dir      string
	file     *os.File
	events   []Event
	requests map[string]Event
	state    State
	versions map[string][]Version
	copies   map[string]*fs.Conflicts[Version]
}

// Read only committed lines. Never truncate malformed *complete* records.
func (tx *transaction) readLog() (int64, bool, error) {
	f, err := fs.File(tx.root, path.Join(tx.dir, "activity.jsonl"), os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	defer f.Close()
	reader := bufio.NewReader(f)
	var end int64
	for {
		line, e := reader.ReadBytes('\n')
		if e == io.EOF {
			return end, len(line) > 0, nil
		}
		if e != nil {
			return 0, false, e
		}
		var ev Event
		if fs.Decode(line, &ev) != nil || ev.Seq != int64(len(tx.events))+1 || tx.requests[ev.RequestID].Seq != 0 {
			return 0, false, ErrDamaged
		}
		if !ev.legible(tx.Study) {
			return 0, false, ErrDamaged
		}
		tx.record(ev)
		end += int64(len(line))
	}
}

// legible says whether a line of the log can be believed by itself.
func (e Event) legible(study refs.Study) bool {
	if _, err := time.Parse(time.RFC3339Nano, e.At); err != nil {
		return false
	}
	if e.Type == "log_repaired" {
		return e.Actor == "system" && fs.ID(e.RequestID) && fs.Digest(e) == fs.Digest(Event{Type: e.Type, Actor: e.Actor, RequestID: e.RequestID, Study: study, Seq: e.Seq, At: e.At})
	}
	return e.valid(study)
}

func repairTail(f *os.File, end int64) error {
	if e := f.Truncate(end); e != nil {
		return e
	}
	return f.Sync()
}
func (tx *transaction) record(e Event) {
	tx.events = append(tx.events, e)
	tx.requests[e.RequestID] = e
}
func (tx *transaction) stamp(e Event) Event {
	e.Seq = int64(len(tx.events)) + 1
	e.At = time.Now().UTC().Format(time.RFC3339Nano)
	return e
}
func (tx *transaction) openLog() error {
	if tx.file != nil {
		return nil
	}
	f, err := fs.File(tx.root, path.Join(tx.dir, "activity.jsonl"), os.O_CREATE|os.O_APPEND|os.O_RDWR)
	if err != nil {
		return err
	}
	tx.file = f
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return fs.Sync(tx.root, tx.dir)
	}
	return nil
}
func (tx *transaction) writeLine(e Event) error {
	if err := tx.openLog(); err != nil {
		return err
	}
	b, err := json.Marshal(e)
	if err != nil {
		return ErrInvalid
	}
	if _, err = tx.file.Write(append(b, '\n')); err != nil {
		return err
	}
	return tx.file.Sync()
}
func (tx *transaction) appendLine(e Event) error {
	if e.Seq != int64(len(tx.events))+1 || tx.requests[e.RequestID].Seq != 0 {
		return ErrDamaged
	}
	if err := tx.writeLine(e); err != nil {
		return err
	}
	tx.record(e)
	return nil
}

// All entry points (including reads after a restart) reconcile before
// checking control versions. A pending line owns the next seq even when
// only part of it reached disk.
func (s *Store) locked(which scope, fn func(*transaction) error) error {
	if !fs.ID(s.Study.ID) {
		return ErrInvalid
	}
	r, e := fs.Root(s.Workspace)
	if e != nil {
		return e
	}
	defer r.Close()
	if _, e = fs.Studies(r, "sessions"); e != nil {
		return e
	}
	dir, e := fs.Dir(r, true, "sessions", s.Study.Dir())
	if e != nil {
		return e
	}
	l, e := fs.Lock(r, path.Join(dir, "session.lock"))
	if e != nil {
		return e
	}
	defer l.Close()
	tx := &transaction{Store: s, root: r, dir: dir, requests: map[string]Event{}, versions: map[string][]Version{}}
	defer func() {
		if tx.file != nil {
			tx.file.Close()
		}
	}()
	found, e := tx.inspect(which)
	if e != nil {
		return e
	}

	// All requested histories and the projected log agree. Only now write.
	if e = found.cleanup.Apply(r); e != nil {
		return e
	}
	if found.torn {
		if found.repair == "" {
			found.repair, e = tx.startRepair()
			if e != nil {
				return e
			}
		}
		if e = tx.openLog(); e != nil {
			return e
		}
		if e = repairTail(tx.file, found.end); e != nil {
			return e
		}
		tx.phase("truncated")
	}
	if e = tx.reconcile(found.entries, found.committed); e != nil {
		return e
	}
	if found.repair != "" {
		if e = tx.finishRepair(found.repair); e != nil {
			return e
		}
	}
	return fn(tx)
}

// inspection is what there is to finish in a study whose files agree.
type inspection struct {
	cleanup   fs.Cleanup
	end       int64 // of the last complete line
	torn      bool
	committed int
	entries   []pending
	repair    string
}

// inspect reads and checks everything that an operation needs. It writes nothing.
func (tx *transaction) inspect(which scope) (x inspection, e error) {
	if e = x.cleanup.Session(tx.root, tx.dir); e != nil {
		return x, e
	}
	if e = x.cleanup.Tree(tx.root, path.Join(tx.dir, "breakpoints"), 1); e != nil {
		return x, e
	}
	if x.end, x.torn, e = tx.readLog(); e != nil {
		return x, e
	}
	x.committed = len(tx.events)
	if x.entries, e = tx.planPending(); e != nil {
		return x, e
	}
	if x.repair, e = tx.readRepair(); e != nil {
		return x, e
	}
	if which.all || x.committed == 0 {
		if e = tx.loadAll(); e != nil {
			return x, e
		}
	}
	if which.id != "" {
		if e = tx.loadHistory(which.id); e != nil {
			return x, e
		}
	}
	if which.write {
		if _, e = tx.conflicts(which.id); e != nil {
			return x, e
		}
	}
	if e = tx.checkHistories(); e != nil {
		return x, e
	}
	tx.state = Fold(nil)
	for _, ev := range tx.events {
		if tx.state.check(ev) != nil {
			return x, ErrDamaged
		}
		tx.state.apply(ev)
	}
	return x, nil
}

func (s *Store) Events() ([]Event, error) {
	var log []Event
	err := s.locked(scope{}, func(tx *transaction) error { log = tx.events; return nil })
	return log, err
}

// Legible returns the events that can be read one by one, in order, for a reader
// who can live with a log that lacks some. Whole is false if a line is missing or
// says nothing that can be used. It repairs nothing, and nothing else goes by it.
func (s *Store) Legible() (events []Event, whole bool, err error) {
	if !fs.ID(s.Study.ID) {
		return nil, false, ErrInvalid
	}
	root, err := fs.Root(s.Workspace)
	if err != nil {
		return nil, false, err
	}
	defer root.Close()
	f, err := fs.File(root, path.Join("sessions", s.Study.Dir(), "activity.jsonl"), os.O_RDONLY)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, false, err
	}
	last, seen := int64(0), map[string]bool{}
	whole = true
	for line := range bytes.Lines(raw) {
		var e Event
		if !bytes.HasSuffix(line, []byte("\n")) || fs.Decode(line, &e) != nil || e.Seq <= last || seen[e.RequestID] || !e.legible(s.Study) {
			whole = false
			continue
		}
		whole = whole && e.Seq == last+1
		last, seen[e.RequestID] = e.Seq, true
		events = append(events, e)
	}
	return events, whole, nil
}

// Committed reads the events whose lines are complete, each with the bytes of its
// line. It refuses the files that the other operations refuse, but writes nothing:
// what was cut off stays as it is and does not count. With whole, every breakpoint
// is checked as well.
func (s *Store) Committed(whole bool) (events []Event, lines [][]byte, e error) {
	if !fs.ID(s.Study.ID) {
		return nil, nil, ErrInvalid
	}
	r, e := fs.Root(s.Workspace)
	if e != nil {
		return nil, nil, e
	}
	defer r.Close()
	if _, e = fs.Studies(r, "sessions"); e != nil {
		return nil, nil, e
	}
	dir, e := fs.Dir(r, false, "sessions", s.Study.Dir())
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil, nil
	}
	if e != nil {
		return nil, nil, e
	}
	// A copy that nobody writes to has no lock.
	l, e := fs.Share(r, path.Join(dir, "session.lock"))
	if e == nil {
		defer fs.Unlock(l)
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, nil, e
	}
	tx := &transaction{Store: s, root: r, dir: dir, requests: map[string]Event{}, versions: map[string][]Version{}}
	x, e := tx.inspect(scope{all: whole})
	if e != nil || x.committed == 0 {
		return nil, nil, e
	}
	f, e := fs.File(r, path.Join(dir, "activity.jsonl"), os.O_RDONLY)
	if e != nil {
		return nil, nil, e
	}
	defer f.Close()
	raw := make([]byte, x.end)
	if _, e = io.ReadFull(f, raw); e != nil {
		return nil, nil, e
	}
	return tx.events[:x.committed], bytes.Split(raw[:len(raw)-1], []byte("\n")), nil
}
func (s *Store) ReadState() (State, error) {
	var state State
	err := s.locked(scope{all: true}, func(tx *transaction) error { state = tx.state; return nil })
	return state, err
}

// sign names the study in an event that does not. One that names another is
// not valid.
func (s *Store) sign(e *Event) {
	if e.Study == (refs.Study{}) {
		e.Study = s.Study
	}
}
func payload(e Event) string { e.Seq = 0; e.At = ""; return fs.Digest(e) }

// repeats reports whether an event says the same as one that is in the log.
func (e Event) repeats(old Event) bool {
	e.Seq, e.At = old.Seq, old.At
	said := fs.Meaning(e)
	return said != "" && said == fs.Meaning(old)
}

// Append assigns seq and at under session.lock and returns the stored event.
func (s *Store) Append(e Event) (Event, error) {
	s.sign(&e)
	if err := e.checkPosition(s.Study); err != nil {
		return Event{}, err
	}
	var out Event
	if !e.valid(s.Study) {
		return Event{}, ErrInvalid
	}
	id := e.breakpointID()
	err := s.locked(scope{id: id}, func(tx *transaction) error {
		if old, ok := tx.requests[e.RequestID]; ok {
			if !e.repeats(old) {
				return tx.state.conflict()
			}
			out = old
			return nil
		}
		if e.At != "" || e.Seq != 0 {
			return ErrInvalid
		}
		if err := tx.state.check(e); err != nil {
			return err
		}
		if id != "" {
			vs := tx.versions[id]
			if !validReference(e, vs) {
				return ErrInvalid
			}
		}
		out = tx.stamp(e)
		return tx.appendLine(out)
	})
	return out, err
}
