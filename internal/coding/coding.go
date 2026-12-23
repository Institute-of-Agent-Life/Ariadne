// Package coding keeps how the records of a study are labelled: definitions,
// sets of cases, every judgment and what assistants suggest. The researcher
// judges first. What was seen before a judgment, when it changed and why is
// taken from the log and never from what a request says about itself.
package coding

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// RuleOrigins finds the judgments and records that the rules of a study were
// made from, each as a judgment_event, capture or record. Used is called with
// the lock of the study held and must not take it.
type RuleOrigins interface {
	Used(study refs.Study) ([]refs.Ref, error)
}

// Store reads and writes the coding of a study.
type Store struct {
	Journal *refs.Journal
	Raw     *rawdata.Store
	Rules   RuleOrigins

	// Of tests: a number instead of a random one, and what is told of each file
	// of this package that is read.
	seed  func() uint64
	reads func(file string)

	mu     sync.Mutex
	frames map[refs.Ref]*Frame
	shared map[refs.Ref]map[string][]string // of a search for templates
	texts  map[refs.Ref]string              // that a capture shows
}

// The raw data and the coding of a study share one lock, so a dataset, the sets
// drawn from it and the judgments about it are always read together.
var locks = []refs.Lock{refs.Library}

func refuse(reasons ...string) error      { return &library.Refused{Reasons: reasons} }
func invalid(field string) error          { return fmt.Errorf("%w：%s", refs.ErrInvalid, field) }
func blank(s string) bool                 { return strings.TrimSpace(s) == "" }
func one[T comparable](x T, of ...T) bool { return slices.Contains(of, x) }
func isMissing(err error) bool            { return errors.Is(err, refs.ErrNotFound) }
func twice[T comparable](list []T) bool {
	seen := map[T]bool{}
	for _, x := range list {
		if seen[x] {
			return true
		}
		seen[x] = true
	}
	return false
}

func name(h library.Head, kind string) string {
	if h.ID != "" || h.BaseVersion != 0 {
		return h.ID
	}
	return kind + "-" + fs.Hash([]byte(h.RequestID))[:16]
}

// Reader is the coding of a study while its lock is held. It reads each log and
// each sealed file once, so one Reader has to do all that an operation does.
type Reader struct {
	*refs.View
	store   *Store
	request string // that a write belongs to
	logs    map[string]*Log
	known   map[string]any // the sealed content by its digest
	sets    map[string]*drawn
}

// At reads the coding inside an operation that already holds the lock, and
// writes for its request. The operation has to run inside Retry.
func (s *Store) At(v *refs.View, request string) *Reader {
	return &Reader{v, s, request, map[string]*Log{}, map[string]any{}, map[string]*drawn{}}
}

// Read runs fn on the published coding of a study. It can run fn again, so fn
// starts anew each time.
func (s *Store) Read(study refs.Study, fn func(*Reader) error) error {
	return s.Retry(func() error {
		return s.Journal.Read(study, locks, func(v *refs.View) error { return fn(s.At(v, "")) })
	})
}

// write runs a change that only the researcher may make.
func (s *Store) write(study refs.Study, by refs.Actor, id, op string, body any, plan func(*Reader, *refs.Tx) error, more ...refs.Lock) (refs.Result, error) {
	if !by.IsResearcher() {
		return refs.Result{}, refs.ErrIdentity
	}
	return s.submit(study, by, id, op, body, plan, more...)
}

func (s *Store) submit(study refs.Study, by refs.Actor, id, op string, body any, plan func(*Reader, *refs.Tx) error, more ...refs.Lock) (out refs.Result, err error) {
	q := refs.Request{Study: study, ID: id, Op: op, Body: body, By: by, Locks: append(more, locks...)}
	err = s.Retry(func() error {
		out, err = s.Journal.Write(q, func(tx *refs.Tx) error { return plan(s.At(&tx.View, id), tx) })
		return err
	})
	return out, err
}

// proper checks what can be told from a reference alone, before anything is read
// or written by it. What never changes has no version, and by another number it
// would pass for something else.
func proper(kind string, ref refs.Ref) error {
	fixed := one(kind, "dataset", "coding_suggestion", "capture")
	switch {
	case ref.Kind != kind:
		return refs.ErrKind
	case fixed && ref.Version != 0 || !fixed && ref.Version < 1:
		return refs.ErrNotFound
	}
	return nil
}

func load[T any](r *Reader, kind string, ref refs.Ref) (T, error) {
	var none T
	if err := proper(kind, ref); err != nil {
		return none, err
	}
	o, err := r.Resolve(ref)
	if err != nil {
		return none, err
	}
	return refs.Read[T](o)
}

// versions reads every version of an object, oldest first.
func versions[T any](r *Reader, kind, id string) ([]refs.Ref, []T, error) {
	last, err := r.Latest(kind, id)
	if err != nil {
		return nil, nil, err
	}
	at, out := []refs.Ref{}, []T{}
	for n := 1; n <= last.Ref.Version; n++ {
		o, err := r.Version(kind, id, n)
		if err != nil {
			return nil, nil, err
		}
		x, err := refs.Read[T](o)
		if err != nil {
			return nil, nil, err
		}
		at, out = append(at, o.Ref), append(out, x)
	}
	return at, out, nil
}

// salt keeps a digest that everybody may see from being tried out against all
// that the content could be.
func (s *Store) salt() string {
	b := []byte{}
	for range 4 {
		b = binary.LittleEndian.AppendUint64(b, s.random())
	}
	return hex.EncodeToString(b)
}

func (s *Store) random() uint64 {
	if s.seed != nil {
		return s.seed()
	}
	b := make([]byte, 8)
	rand.Read(b)
	return binary.LittleEndian.Uint64(b)
}

func sealed(study refs.Study, sha string) string {
	return path.Join("coding", study.Dir(), "sealed", sha+".json")
}

// hide stores what is not to be read yet, with a salt in it, under its digest.
// No reference leads there, and the result of a request, an event and an error
// have only the digest. The caller holds the lock and names the digest in what
// it writes, so a file that nothing names is what an interrupted attempt left.
func (s *Store) hide(study refs.Study, content any) (string, error) {
	b, err := json.Marshal(content)
	if err != nil {
		return "", refs.ErrInvalid
	}
	sha := fs.Hash(b)
	dir := path.Dir(sealed(study, sha))
	if err = s.Journal.Root.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	var stage func(string)
	if s.Journal.Fault != nil {
		stage = func(at string) { s.Journal.Fault("sealed-" + at) }
	}
	if err = fs.Publish(s.Journal.Root, sealed(study, sha), json.RawMessage(b), stage); err != nil {
		return "", err
	}
	for dir != "." {
		dir = path.Dir(dir)
		if err = fs.Sync(s.Journal.Root, dir); err != nil {
			return "", err
		}
	}
	return sha, nil
}

// reveal reads sealed content, which nobody may change.
func reveal[T any](r *Reader, sha string) (*T, error) {
	if x, ok := r.known[sha].(*T); ok {
		return x, nil
	}
	r.store.read(sealed(r.Study, sha))
	b, err := r.store.Journal.Root.ReadFile(sealed(r.Study, sha))
	if errors.Is(err, os.ErrNotExist) || err == nil && fs.Hash(b) != sha {
		return nil, refs.ErrDamaged
	}
	if err != nil {
		return nil, err
	}
	x := new(T)
	if err = fs.Decode(b, x); err != nil {
		return nil, err
	}
	r.known[sha] = x
	return x, nil
}

func (s *Store) read(file string) {
	if s.reads != nil {
		s.reads(file)
	}
}
