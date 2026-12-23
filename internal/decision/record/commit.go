package record

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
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
	// Allocated is the digest of the index as it was when the request got its
	// identity. Only the finished one may take its place.
	Allocated string `json:"allocated_sha256,omitempty"`
}

func intentFile(request string) string { return "decisions/intents/" + request + ".json" }

// open names the request of the only decision that can be unfinished. What is
// missing of any other is lost.
const open = "decisions/.tmp-open"

// marker is what it says. The intent cannot vouch for itself, and until the
// decision is complete there is nothing else to compare it with.
type marker struct {
	RequestID string `json:"request_id"`
	SHA256    string `json:"intent_sha256"`
}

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

// Known reports whether a request already led to a decision, also if its intent
// is lost.
func Known(r *os.Root, request string) (bool, error) {
	if !fs.ID(request) {
		return false, ErrInvalid
	}
	_, e := r.Lstat(intentFile(request))
	if errors.Is(e, os.ErrNotExist) {
		return traced(r, request)
	}
	return e == nil, e
}

// lost returns ErrDamaged if something shows that a request led to a decision,
// but not its intent. The intent comes before anything that shows. So a reader
// without the lock looks for it last.
func lost(r *os.Root, request string) error {
	found, e := traced(r, request)
	if e != nil || !found {
		return e
	}
	if _, e = r.Lstat(intentFile(request)); errors.Is(e, os.ErrNotExist) {
		return fmt.Errorf("%w：决定请求 %s 的原始记录不见了", ErrDamaged, request)
	}
	return e
}

// traced looks for what else a decision leaves behind: its file, the finished
// index of its request, or an output that names the request. An index that was
// only allocated is none. Somebody else can have written the files that it names.
func traced(r *os.Root, request string) (bool, error) {
	if _, e := r.Lstat(Path(ID(request))); !errors.Is(e, os.ErrNotExist) {
		return e == nil, e
	}
	for _, kind := range []string{"decision", "adoption"} {
		raw, e := read(r, IndexFile(kind, request))
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		var x index
		if e != nil || json.Unmarshal(raw, &x) != nil || x.RequestID != request {
			return false, errors.Join(ErrDamaged, e)
		}
		outputs := x.Planned
		if kind == "adoption" {
			// One from before decisions existed is finished without any.
			x.Complete, outputs = x.Complete && x.Decision != "", []string{"adoptions/" + x.ID + ".json"}
		}
		if x.Complete {
			return true, nil
		}
		for _, name := range outputs {
			var by struct {
				Request string `json:"decision_request_id"`
			}
			raw, e := read(r, name)
			if errors.Is(e, os.ErrNotExist) {
				continue
			}
			if e != nil || json.Unmarshal(raw, &by) != nil {
				return false, errors.Join(ErrDamaged, e)
			}
			if by.Request == request {
				return true, nil
			}
		}
	}
	return false, nil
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
	if in.Index != nil {
		allocated, e := read(r, in.Index.Path)
		if e != nil {
			return errors.Join(ErrInvalid, e)
		}
		in.Allocated = fs.Hash(allocated)
	}
	if _, _, e := in.check(r); e != nil {
		return e
	}
	if _, e := fs.Dir(r, true, "decisions", "intents"); e != nil {
		return e
	}
	if e := swap(r, open, encode(marker{in.RequestID, fs.Hash(encode(in))})); e != nil {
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

// check compares an intent with everything else on disk about its decision: the
// marker, the file of the decision, what it wrote and the request index. Whoever
// writes, completes or reads a decision asks here. A contradiction is damage. A
// file that is not there yet is for the caller to judge.
func (in *Intent) check(r *os.Root) (recorded, whole bool, e error) {
	m, e := opened(r)
	if e != nil {
		return false, false, e
	}
	if m.RequestID == in.RequestID && m.SHA256 != fs.Hash(encode(in)) {
		return false, false, ErrDamaged
	}
	whole = true
	for _, f := range append(slices.Clone(in.Files), File{Path(in.Decision.ID), encode(in.Decision)}) {
		got, e := read(r, f.Path)
		recorded = e == nil // the decision comes last
		if errors.Is(e, os.ErrNotExist) {
			whole = false
		} else if e != nil {
			return false, false, e
		} else if !bytes.Equal(got, f.Data) {
			return false, false, ErrDamaged
		}
	}
	if in.Index == nil {
		// The adoption was there before its decision.
		out := in.Decision.Output("adoption")
		name, _ := out.Path()
		if got, e := read(r, name); e != nil || fs.Hash(got) != out.SHA256 {
			return false, false, errors.Join(ErrDamaged, e)
		}
		return recorded, whole, nil
	}
	got, e := read(r, in.Index.Path)
	if e != nil {
		return false, false, errors.Join(ErrDamaged, e)
	}
	if !bytes.Equal(got, in.Index.Data) {
		if fs.Hash(got) != in.Allocated {
			return false, false, ErrDamaged
		}
		whole = false
	}
	return recorded, whole, nil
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
	m, e := opened(r)
	return m.RequestID, e
}

func opened(r *os.Root) (m marker, e error) {
	if e = fs.Read(r, open, &m); errors.Is(e, os.ErrNotExist) {
		return marker{}, nil
	}
	if e != nil || !fs.ID(m.RequestID) {
		return marker{}, errors.Join(ErrDamaged, e)
	}
	return m, nil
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
		if e := lost(r, request); e != nil {
			return e
		}
		return Close(r) // nothing was promised yet
	}
	if e == nil {
		_, _, e = in.check(r)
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

// put writes a file that never changes. One that is there already was compared
// by check.
func put(r *os.Root, name string, data []byte) error {
	if _, e := r.Lstat(name); !errors.Is(e, os.ErrNotExist) {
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
