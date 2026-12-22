package record

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"strings"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// File is one file as it will be written, byte for byte.
type File struct {
	Path string          `json:"path"`
	Data json.RawMessage `json:"data"`
}

// Intent holds all that a decision writes. Once it is on disk, whoever takes
// dispatch.lock next completes it without asking anything again.
type Intent struct {
	Schema    string   `json:"schema"`
	RequestID string   `json:"request_id"`
	Study     Study    `json:"study"`
	Decision  Decision `json:"decision"`
	Files     []File   `json:"files"`
	// Index is the finished request index. A migrated decision has none.
	Index *File `json:"index"`
}

func intentFile(request string) string { return "decisions/intents/" + request + ".json" }

// open names the request of the only decision that can be unfinished. Without
// it every lock holder would have to compare all intents with all decisions.
const open = "decisions/.tmp-open"

func NewIntent(d Decision) *Intent {
	d.Schema, d.ID = "ariadne.decision/v1", ID(d.RequestID)
	for _, list := range []*[]Ref{&d.Inputs, &d.Evidence, &d.Outputs} {
		if *list == nil && (list != &d.Evidence || d.Entry != EntryMigrated) {
			*list = []Ref{}
		}
	}
	return &Intent{Schema: "ariadne.decision-intent/v1", RequestID: d.RequestID, Study: d.Study, Decision: d, Files: []File{}}
}

func (in *Intent) Add(file string, data []byte) {
	in.Files = append(in.Files, File{Path: file, Data: data})
}

// Known reports whether a request already led to a decision.
func Known(r *os.Root, request string) (bool, error) {
	if !fs.ID(request) {
		return false, ErrInvalid
	}
	_, e := r.Lstat(intentFile(request))
	if errors.Is(e, os.ErrNotExist) {
		return false, nil
	}
	return e == nil, e
}

// Commit writes the intent, the outputs and the decision, in this order. The
// caller holds dispatch.lock, asks the work to stop that the decision covers,
// completes the request index and then calls Close.
func Commit(r *os.Root, in *Intent, stage func(string) error) error {
	if stage == nil {
		stage = func(string) error { return nil }
	}
	if _, e := r.Lstat(open); !errors.Is(e, os.ErrNotExist) {
		return errors.Join(ErrDamaged, e)
	}
	if known, e := Known(r, in.RequestID); e != nil {
		return e
	} else if known {
		return ErrDamaged
	}
	if !in.valid(r) {
		return ErrInvalid
	}
	if _, e := fs.Dir(r, true, "decisions", "intents"); e != nil {
		return e
	}
	if e := swap(r, open, []byte(in.RequestID)); e != nil {
		return e
	}
	if e := put(r, intentFile(in.RequestID), encode(in)); e != nil {
		return e
	}
	if e := stage("decision-intent"); e != nil {
		return e
	}
	return in.finish(r, stage)
}

func (in *Intent) finish(r *os.Root, stage func(string) error) error {
	for _, f := range in.Files {
		if e := put(r, f.Path, f.Data); e != nil {
			return e
		}
		if e := stage("decision-output"); e != nil {
			return e
		}
	}
	if e := put(r, Path(in.Decision.ID), encode(in.Decision)); e != nil {
		return e
	}
	return stage("decision-recorded")
}

// Close forgets a decision that is complete.
func Close(r *os.Root) error {
	if e := r.Remove(open); e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return nil
}

// Unfinished returns the request of the decision that is being written or was
// cut off, or nothing.
func Unfinished(r *os.Root) (string, error) {
	request, e := read(r, open)
	if errors.Is(e, os.ErrNotExist) {
		return "", nil
	}
	if e != nil || !fs.ID(string(request)) {
		return "", errors.Join(ErrDamaged, e)
	}
	return string(request), nil
}

// Promised returns the intent of a request that led to a decision.
func Promised(r *os.Root, request string) (*Intent, error) {
	if !fs.ID(request) {
		return nil, ErrInvalid
	}
	var in Intent
	if e := fs.Read(r, intentFile(request), &in); errors.Is(e, os.ErrNotExist) {
		return nil, e
	} else if e != nil || in.RequestID != request || !in.valid(r) {
		return nil, errors.Join(ErrDamaged, e)
	}
	return &in, nil
}

// Reconcile completes a decision that was cut off after its intent. Every holder
// of dispatch.lock calls it before anything else. The work that a deferral or a
// rejection covers has to be asked to stop before anybody goes on, and stop does
// that. A caller without the job store passes nil, and the decision stays open
// for the next one that has it.
func Reconcile(r *os.Root, stop func(Decision) error) error {
	request, e := Unfinished(r)
	if e != nil || request == "" {
		return e
	}
	in, e := Promised(r, request)
	if errors.Is(e, os.ErrNotExist) {
		return Close(r) // nothing was promised yet
	}
	if e != nil {
		return e
	}
	if e = in.finish(r, func(string) error { return nil }); e != nil {
		return e
	}
	if in.Index != nil {
		if e = swap(r, in.Index.Path, in.Index.Data); e != nil {
			return e
		}
	}
	if in.Decision.Hold != nil {
		if stop == nil {
			return nil
		}
		if e = stop(in.Decision); e != nil {
			return e
		}
	}
	return Close(r)
}

// put writes a file that never changes. A file that is there already must be
// the same one.
func put(r *os.Root, name string, data []byte) error {
	old, e := read(r, name)
	if e == nil {
		if !bytes.Equal(old, data) {
			return ErrDamaged
		}
		return nil
	}
	if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	dir, e := prepare(r, name)
	if e != nil {
		return e
	}
	return fs.Publish(r, path.Join(dir, path.Base(name)), json.RawMessage(data), nil)
}

// swap replaces a file.
func swap(r *os.Root, name string, data []byte) error {
	dir, e := prepare(r, name)
	if e != nil {
		return e
	}
	tmp := staged(name)
	f, e := r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(data)
	if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
		return e
	}
	if e = r.Rename(tmp, name); e != nil {
		return e
	}
	return fs.Sync(r, dir)
}

func staged(name string) string { return path.Join(path.Dir(name), ".tmp-"+path.Base(name)) }

// prepare makes the directory and clears what an interrupted write left there.
func prepare(r *os.Root, name string) (string, error) {
	dir, e := fs.Dir(r, true, strings.Split(path.Dir(name), "/")...)
	if e != nil {
		return "", e
	}
	if e = r.Remove(staged(name)); e != nil && !errors.Is(e, os.ErrNotExist) {
		return "", e
	}
	return dir, nil
}

func read(r *os.Root, name string) ([]byte, error) {
	f, e := fs.File(r, name, os.O_RDONLY)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	return io.ReadAll(f)
}

func encode(v any) []byte {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e) // strings, integers and JSON that was encoded here
	}
	return b
}
