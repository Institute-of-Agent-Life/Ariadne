package verify

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Material is one file of a data source. It is read once, from start to end.
type Material struct {
	Path string
	Open func() (io.ReadCloser, error)
}

// Sources opens the real data. It is called without a lock, because the copy can
// take long.
type Sources interface {
	Open(source refs.Ref) ([]Material, error)
}

type File struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Snapshot is the data of a protocol at the moment of sealing.
type Snapshot struct {
	Source     refs.Ref  `json:"source"`
	Domain     *refs.Ref `json:"domain"`
	Columns    []string  `json:"columns"`
	Files      []File    `json:"files"`
	KeysSHA256 string    `json:"keys_sha256"`
}

// index holds the units of a snapshot and nothing else about them, so that the
// core can compare them with what was seen while the data stay closed.
type index struct {
	Source     refs.Ref `json:"source"`
	Columns    []string `json:"columns"`
	Keys       []string `json:"keys"`
	KeysSHA256 string   `json:"keys_sha256"`
	Complete   bool     `json:"complete"`
	Files      []stamp  `json:"files"`
}

// stamp is what can be checked about a sealed file without opening it.
type stamp struct {
	Path string    `json:"path"`
	Size int64     `json:"size"`
	Time time.Time `json:"mtime"`
}

func sealedDir(study refs.Study, id string) string { return path.Join("sealed", study.Dir(), id) }
func indexFile(study refs.Study, id string) string {
	return path.Join("sealed-index", study.Dir(), id+".json")
}

type SealRequest struct {
	RequestID string   `json:"request_id"`
	Source    refs.Ref `json:"source"`
	// The domain names the columns with the keys of the units. Without one, they
	// have to be given, and nothing can be compared with them.
	Domain  *refs.Ref `json:"domain"`
	Columns []string  `json:"columns"`
}

// PublicSnapshot is what may be seen of one. How large it is may tell the result.
type PublicSnapshot struct {
	Snapshot PublicRef `json:"snapshot"`
	Source   PublicRef `json:"source"`
	Domain   *refs.Ref `json:"domain"`
	Columns  []string  `json:"columns"`
}

// Seal copies a source once. The digests and the index come from that same
// reading. After it, the core opens the data only for a run that was authorized.
func (s *Store) Seal(study refs.Study, by refs.Actor, q SealRequest) (PublicSnapshot, error) {
	if !by.IsResearcher() {
		return PublicSnapshot{}, refs.ErrIdentity
	}
	if s.Sources == nil {
		return PublicSnapshot{}, design.ErrNotWired
	}
	r, done, err := s.journal().Answered(request(study, by, q.RequestID, "seal", q))
	if err != nil {
		return PublicSnapshot{}, err
	}
	if !done {
		if r, err = s.seal(study, by, q); err != nil {
			return PublicSnapshot{}, err
		}
	}
	x, ref, err := output[Snapshot](r, "snapshot")
	if err != nil {
		return PublicSnapshot{}, err
	}
	out := PublicSnapshot{Domain: x.Domain, Columns: x.Columns}
	err = s.read(study, func(o *op) (err error) {
		if out.Snapshot, err = o.public(ref); err == nil {
			out.Source, err = o.public(x.Source)
		}
		return err
	})
	return out, err
}

func (s *Store) seal(study refs.Study, by refs.Actor, q SealRequest) (refs.Result, error) {
	var none refs.Result
	x := Snapshot{Source: q.Source, Domain: q.Domain}
	err := s.under(every, study, func(o *op) (err error) {
		x.Columns, err = o.columns(q)
		return err
	})
	if err != nil {
		return none, err
	}
	id := "snapshot-" + fs.Hash([]byte(q.RequestID))[:16]
	base := path.Join("sealed", study.Dir())
	if err = s.folder(base); err != nil {
		return none, err
	}
	// The same request may run twice at once. What a crash left is copied again,
	// since nobody can refer to it.
	l, err := fs.Lock(s.root(), path.Join(base, "."+id+".lock"))
	if err != nil {
		return none, err
	}
	defer func() {
		syscall.Flock(int(l.Fd()), syscall.LOCK_UN)
		l.Close()
	}()
	// Whoever had the lock before may have answered the request.
	if r, done, err := s.journal().Answered(request(study, by, q.RequestID, "seal", q)); err != nil || done {
		return r, err
	}
	tmp := path.Join(base, ".tmp-"+id)
	if err = s.root().RemoveAll(tmp); err != nil {
		return none, err
	}
	found, err := s.copy(tmp, &x)
	if err != nil {
		return none, errors.Join(err, s.root().RemoveAll(tmp))
	}
	s.point("copied")
	r, err := s.write(study, by, q.RequestID, "seal", q, func(o *op) error {
		if _, err := o.columns(q); err != nil {
			return err
		}
		err := o.install(id, tmp, x, found)
		if err != nil {
			err = errors.Join(err, s.root().RemoveAll(sealedDir(study, id)))
		}
		return err
	})
	return r, errors.Join(err, s.root().RemoveAll(tmp))
}

// columns finds the columns with the keys, and checks that the source is there.
func (o *op) columns(q SealRequest) ([]string, error) {
	if _, err := o.Resolve(q.Source); err != nil {
		return nil, err
	}
	columns := q.Columns
	if q.Domain != nil {
		d, err := load[design.UnitDomain](o, "unit_domain", *q.Domain)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(d.Sources, func(x design.DomainSource) bool { return x.Source == q.Source })
		if i >= 0 && columns == nil {
			columns = d.Sources[i].Columns
		}
		if i >= 0 && !slices.Equal(columns, d.Sources[i].Columns) {
			return nil, invalid("columns")
		}
	}
	if len(columns) == 0 || slices.ContainsFunc(columns, blank) {
		return nil, invalid("columns")
	}
	return columns, nil
}

func (s *Store) copy(tmp string, x *Snapshot) (*index, error) {
	list, err := s.Sources.Open(x.Source)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, invalid("source")
	}
	out := &index{Source: x.Source, Columns: x.Columns, Complete: true}
	keys, rows, found, names := map[string]bool{}, map[string]int{}, false, map[string]bool{}
	for _, m := range list {
		// Two names that differ in letter case are one file on the usual volumes.
		if !filepath.IsLocal(m.Path) || path.Clean(m.Path) != m.Path || names[strings.ToLower(m.Path)] {
			return nil, invalid("source." + m.Path)
		}
		names[strings.ToLower(m.Path)] = true
		f, n, has, err := s.copyFile(path.Join(tmp, "files", m.Path), m, x.Columns, keys, &out.Complete)
		if err != nil {
			return nil, err
		}
		found, rows[m.Path] = found || has, n
		x.Files = append(x.Files, f)
	}
	for k := range keys {
		out.Keys = append(out.Keys, k)
	}
	slices.Sort(out.Keys)
	out.Complete = out.Complete && found && len(out.Keys) > 0
	if out.KeysSHA256, err = refs.Digest(out.Keys); err != nil {
		return nil, err
	}
	x.KeysSHA256 = out.KeysSHA256
	return out, s.replace(path.Join(tmp, "rows.json"), rows)
}

// copyFile takes the digest and the keys from the bytes that it writes. A file
// that is no table has no keys, and a row without a key may be anybody.
func (s *Store) copyFile(name string, m Material, columns []string, keys map[string]bool, complete *bool) (f File, rows int, has bool, err error) {
	if err = s.folder(path.Dir(name)); err != nil {
		return f, 0, false, err
	}
	from, err := m.Open()
	if err != nil {
		return f, 0, false, err
	}
	defer from.Close()
	to, err := s.root().OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return f, 0, false, err
	}
	sum, size := sha256.New(), &counter{}
	tee := io.TeeReader(from, io.MultiWriter(to, sum, size))
	r := csv.NewReader(tee)
	r.ReuseRecord = true
	at, bad := []int{}, false
	if head, err := r.Read(); err == nil {
		head[0] = strings.TrimPrefix(head[0], "\ufeff")
		for _, c := range columns {
			at = append(at, slices.Index(head, c))
		}
		has = !slices.Contains(at, -1)
		for {
			row, err := r.Read()
			if err != nil {
				bad = err != io.EOF
				break
			}
			rows++
			if !has {
				continue
			}
			key := make([]string, len(at))
			for i, c := range at {
				key[i] = row[c]
			}
			if slices.ContainsFunc(key, blank) {
				*complete = false
				continue
			}
			keys[strings.Join(key, "\x1f")] = true
		}
	}
	// What is behind the table, or no table at all, is part of the copy as well.
	_, err = io.Copy(io.Discard, tee)
	if err = errors.Join(err, to.Sync(), to.Close()); err != nil {
		return f, 0, false, err
	}
	*complete = *complete && !(has && bad)
	return File{m.Path, size.n, hex.EncodeToString(sum.Sum(nil))}, rows, has, nil
}

type counter struct{ n int64 }

func (c *counter) Write(b []byte) (int, error) { c.n += int64(len(b)); return len(b), nil }

// install gives the copy its place and says that it is there. The folder of an
// earlier attempt has no snapshot, or this request would have been answered.
func (o *op) install(id, tmp string, x Snapshot, found *index) error {
	s, dir := o.store, sealedDir(o.Study, id)
	if err := s.root().RemoveAll(dir); err != nil {
		return err
	}
	if err := errors.Join(s.root().Rename(tmp, dir), fs.Sync(s.root(), path.Dir(dir))); err != nil {
		return err
	}
	s.point("installed")
	var err error
	if found.Files, err = s.stamps(o.Study, id, x.Files); err != nil {
		return err
	}
	if err = s.replace(indexFile(o.Study, id), found); err != nil {
		return err
	}
	ref, err := o.put("snapshot", id, 0, x)
	if err != nil {
		return err
	}
	return errors.Join(o.hide(ref), o.hide(x.Source))
}

func (s *Store) stamps(study refs.Study, id string, files []File) ([]stamp, error) {
	out := []stamp{}
	for _, f := range files {
		i, err := s.root().Lstat(path.Join(sealedDir(study, id), "files", f.Path))
		if err != nil {
			return nil, err
		}
		if !i.Mode().IsRegular() {
			return nil, refs.ErrDamaged
		}
		out = append(out, stamp{f.Path, i.Size(), i.ModTime().UTC()})
	}
	return out, nil
}

func (o *op) snapshot(ref refs.Ref) (Snapshot, error) { return load[Snapshot](o, "snapshot", ref) }

// index reads the units of a snapshot. Without them nobody can say that nothing
// was seen, so a missing or changed index is an answer and no error.
func (o *op) index(ref refs.Ref) (*index, Snapshot, error) {
	x, err := o.snapshot(ref)
	if err != nil {
		return nil, x, err
	}
	if i, ok := o.units[ref.ID]; ok {
		return i, x, nil
	}
	o.units[ref.ID] = nil
	var i index
	err = fs.Read(o.store.root(), indexFile(o.Study, ref.ID), &i)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, refs.ErrDamaged) {
		return nil, x, nil
	}
	if err != nil {
		return nil, x, err
	}
	sha, err := refs.Digest(i.Keys)
	if err == nil && sha == x.KeysSHA256 {
		o.units[ref.ID] = &i
	}
	return o.units[ref.ID], x, err
}

// untouched compares the sealed files with what was noted about them. It opens
// none, so another content of the same size shows only when a run copies it.
func (o *op) untouched(ref refs.Ref) (bool, error) {
	i, x, err := o.index(ref)
	if err != nil || i == nil {
		return false, err
	}
	now, err := o.store.stamps(o.Study, ref.ID, x.Files)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, refs.ErrDamaged) {
		return false, nil
	}
	return same(now, i.Files), err
}
