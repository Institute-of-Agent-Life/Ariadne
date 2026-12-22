// Package rawdata keeps the raw records of a study: every import, every
// version of a text and every gap with where it comes from. What was imported
// never changes. New batches, corrections and new readings of a column stand
// beside the old ones, so a dataset gives the same items for ever.
package rawdata

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	ErrTooLarge = errors.New("文件超出导入上限")
	// ErrUnreadable stands for every failure of a file outside the workspace,
	// because the message of the system would name its path.
	ErrUnreadable = errors.New("无法读取所选文件")
)

// limits of one import. The whole of it is refused beyond them.
type limits struct {
	file    int64 // bytes
	row     int   // bytes of one row as UTF-8
	columns int
	rows    int // of a batch
	files   int
	keys    int // values of one column that are looked at as colliding keys
}

// Store reads and writes the raw data. Only the researcher writes here.
type Store struct {
	Journal *refs.Journal
	Now     func() time.Time // the time of the system when nil

	limits *limits // of tests, instead of the standard ones
}

func (s *Store) bounds() limits {
	if s.limits != nil {
		return *s.limits
	}
	return limits{file: 2 << 30, row: 1 << 20, columns: 1000, rows: 2_000_000, files: 1000, keys: 200_000}
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Store) point(at string) {
	if s.Journal.Fault != nil {
		s.Journal.Fault(at)
	}
}

func refuse(reasons ...string) error { return &library.Refused{Reasons: reasons} }
func invalid(field string) error     { return fmt.Errorf("%w：%s", refs.ErrInvalid, field) }
func blank(s string) bool            { return strings.TrimSpace(s) == "" }
func isMissing(err error) bool       { return errors.Is(err, refs.ErrNotFound) }

func one[T comparable](x T, of ...T) bool { return slices.Contains(of, x) }

// Reader is the raw data of a study while its lock is held.
type Reader struct {
	*refs.View
	store *Store
	disk  shelf
	sound bool // whole found nothing lost, and the lock keeps it so
}

func (s *Store) at(v *refs.View) *Reader { return &Reader{View: v, store: s, disk: s.shelf(v.Study)} }

// Read runs fn on the published raw data of a study.
func (s *Store) Read(study refs.Study, fn func(*Reader) error) error {
	return s.Journal.Read(study, []refs.Lock{refs.Library}, func(v *refs.View) error { return fn(s.at(v)) })
}

// write runs a change that only the researcher may make. Large files are
// written inside plan, before the object that names them is committed.
func (s *Store) write(study refs.Study, by refs.Actor, id, op string, body any, plan func(*Reader, *refs.Tx) error) (refs.Result, error) {
	if !by.IsResearcher() {
		return refs.Result{}, refs.ErrIdentity
	}
	r := refs.Request{Study: study, ID: id, Op: op, Body: body, By: by, Locks: []refs.Lock{refs.Library}}
	return s.Journal.Write(r, func(tx *refs.Tx) error {
		at := s.at(&tx.View)
		if err := at.whole(); err != nil {
			return err
		}
		return plan(at, tx)
	})
}

// whole looks for imports and batches of which a part is lost. As long as there is
// one, a write could replace what it still has, give out its version numbers again
// or quietly put a lost original back.
func (r *Reader) whole() error {
	if r.sound {
		return nil
	}
	parts := map[string][]string{}
	for _, kind := range []string{"batch", "schema", "import"} {
		ids, err := r.IDs(kind)
		if err != nil {
			return err
		}
		for _, id := range ids {
			parts[id] = append(parts[id], kind)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(parts)) {
		confirmed := len(parts[id]) == 3
		if !confirmed && !slices.Equal(parts[id], []string{"import"}) {
			return fmt.Errorf("%w：批次 %s 不完整", refs.ErrDamaged, id)
		}
		x, err := r.imported(id)
		if err != nil {
			return err
		}
		for _, name := range r.disk.parts(id, x, confirmed) {
			if info, err := r.disk.root.Lstat(name); errors.Is(err, os.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
				return fmt.Errorf("%w：批次 %s 缺少文件", refs.ErrDamaged, id)
			} else if err != nil {
				return err
			}
		}
	}
	r.sound = true
	return nil
}

func name(h library.Head, kind string) string {
	if h.ID != "" || h.BaseVersion != 0 {
		return h.ID
	}
	return strings.ReplaceAll(kind, "_", "-") + "-" + fs.Hash([]byte(h.RequestID))[:16]
}

func head(request, id string, base int) library.Head {
	return library.Head{RequestID: request, ID: id, BaseVersion: base}
}

// put writes one version of one object.
func (s *Store) put(study refs.Study, by refs.Actor, h library.Head, kind string, body any, content func(*Reader) (any, error)) (refs.Object, error) {
	r, err := s.write(study, by, h.RequestID, kind, body, func(at *Reader, tx *refs.Tx) error {
		x, err := content(at)
		if err == nil {
			_, err = tx.Put(kind, name(h, kind), h.BaseVersion, x)
		}
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return r.Outputs[0], nil
}

// beside names the large files of the version that a request is going to write.
// It refuses an outdated request before those of a stored version are replaced.
func (r *Reader) beside(kind string, h library.Head) (string, error) {
	_, err := r.With(refs.Output{Kind: kind, ID: name(h, kind), BaseVersion: h.BaseVersion, Content: json.RawMessage("{}")})
	return r.disk.version(kind, name(h, kind), h.BaseVersion+1), err
}

func load[T any](r *Reader, kind string, ref refs.Ref) (T, error) {
	var none T
	if ref.Kind != kind {
		return none, refs.ErrKind
	}
	o, err := r.Resolve(ref)
	if err != nil {
		return none, err
	}
	return refs.Read[T](o)
}

func (r *Reader) Batch(ref refs.Ref) (Batch, error)   { return load[Batch](r, "batch", ref) }
func (r *Reader) Fields(ref refs.Ref) (Schema, error) { return load[Schema](r, "schema", ref) }

var _ refs.Resolver = (*Store)(nil)

// Resolve reads the kinds that the journal does not keep, for its External and
// for a registry. They never change and nothing names them before their batch is
// published, so it needs no lock and takes none.
func (s *Store) Resolve(ref refs.Ref) (refs.Object, error) {
	if !one(ref.Kind, "capture", "deletion", "record") {
		return refs.Object{}, refs.ErrKind
	}
	line, err := s.shelf(ref.Study).line(ref)
	return refs.Object{Ref: ref, Content: json.RawMessage(line)}, err
}

// Resolve also finds the captures, deletions and record versions, whoever set
// up the journal.
func (r *Reader) Resolve(ref refs.Ref) (refs.Object, error) {
	if !one(ref.Kind, "capture", "deletion", "record") {
		return r.View.Resolve(ref)
	}
	if ref.Study != r.Study {
		return refs.Object{}, refs.ErrStudy
	}
	return r.store.Resolve(ref)
}
