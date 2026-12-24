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
// Attachment says that it is no table with units, such as a description. Any
// other file has to name the units, or nobody can say who is in it.
type Material struct {
	Path       string
	Attachment bool
	Open       func() (io.ReadCloser, error)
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
	Source      refs.Ref  `json:"source"`
	Domain      *refs.Ref `json:"domain"`
	Columns     []string  `json:"columns"`
	Files       []File    `json:"files"`
	IndexSHA256 string    `json:"index_sha256"`
}

// index holds the units of a snapshot and nothing else about them, so that the
// core can compare them with what was seen while the data stay closed.
type index struct {
	Source   refs.Ref `json:"source"`
	Columns  []string `json:"columns"`
	Keys     []string `json:"keys"`
	Complete bool     `json:"complete"`
	Files    []stamp  `json:"files"`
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
	Snapshot PublicRef  `json:"snapshot"`
	Source   PublicRef  `json:"source"`
	Domain   *PublicRef `json:"domain"`
	Columns  []string   `json:"columns"`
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
	return answer(s, study, func(o *op) (PublicSnapshot, error) {
		both, err := o.publics([]refs.Ref{ref, x.Source})
		if err != nil {
			return PublicSnapshot{}, err
		}
		domain, err := o.publicOr(x.Domain)
		if err != nil {
			return PublicSnapshot{}, err
		}
		return PublicSnapshot{both[0], both[1], domain, x.Columns}, nil
	})
}

func (s *Store) seal(study refs.Study, by refs.Actor, q SealRequest) (refs.Result, error) {
	var none refs.Result
	x := Snapshot{Source: q.Source, Domain: q.Domain}
	columns, err := answer(s, study, func(o *op) ([]string, error) { return o.columns(q) })
	if err != nil {
		return none, err
	}
	x.Columns = columns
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
	// Nor is what they stored to be replaced when only their answer is lost.
	old, err := answer(s, study, func(o *op) (*refs.Object, error) { return o.stored(id, x) })
	if err != nil {
		return none, err
	}
	if old != nil {
		return refs.Result{Outputs: []refs.Object{*old}}, nil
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
		return o.install(id, tmp, x, found)
	})
	if err != nil {
		return none, errors.Join(err, s.root().RemoveAll(tmp), s.withdraw(request(study, by, q.RequestID, "seal", q), id))
	}
	if err = s.root().RemoveAll(tmp); err != nil {
		return none, err
	}
	return r, nil
}

// withdraw takes away what a seal that failed has put into place. The caller holds
// the lock of that id and found nothing stored under it. Where the change was made
// all the same, or nobody can tell, it stays.
func (s *Store) withdraw(r refs.Request, id string) error {
	if _, done, err := s.journal().Answered(r); err != nil || done {
		return err
	}
	return errors.Join(s.root().RemoveAll(sealedDir(r.Study, id)), s.root().RemoveAll(indexFile(r.Study, id)))
}

// stored finds the snapshot that a request made before. Everything that names it
// speaks for it, so one that is lost does not make room for another.
func (o *op) stored(id string, want Snapshot) (*refs.Object, error) {
	all, err := o.snapshots()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(r refs.Ref) bool { return r.ID == id })
	if i < 0 {
		return nil, nil
	}
	v, err := o.Resolve(all[i])
	if err != nil {
		return nil, gone(err)
	}
	x, err := refs.Read[Snapshot](v)
	if err != nil {
		return nil, err
	}
	if !same([]any{x.Source, x.Domain, x.Columns}, []any{want.Source, want.Domain, want.Columns}) {
		return nil, ErrConflict
	}
	return &v, nil
}

// snapshots lists every snapshot that is stored, or that its token or a protocol
// still names. Whoever goes through them resolves each, so one that is lost is
// damage and not an open one.
func (o *op) snapshots() ([]refs.Ref, error) {
	out, err := o.named("snapshot")
	if err != nil {
		return nil, err
	}
	protocols, err := o.protocols()
	if err != nil {
		return nil, err
	}
	for _, id := range protocols {
		n, err := o.latest(id)
		if err != nil {
			return nil, err
		}
		for v := range n {
			p, _, err := o.protocol(id, v+1)
			if err != nil {
				return nil, err
			}
			if s := p.Data.Snapshot; s != nil && !slices.Contains(out, *s) {
				out = append(out, *s)
			}
		}
	}
	ids, err := o.IDs("snapshot")
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		v, err := o.Version("snapshot", id, 0)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, v.Ref) {
			out = append(out, v.Ref)
		}
	}
	return out, nil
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
	out := &index{Source: x.Source, Columns: x.Columns, Keys: []string{}, Complete: true}
	keys, rows, names := map[string]bool{}, map[string]int{}, map[string]bool{}
	for _, m := range list {
		// Two names that differ in letter case are one file on the usual volumes.
		if !filepath.IsLocal(m.Path) || path.Clean(m.Path) != m.Path || names[strings.ToLower(m.Path)] {
			return nil, invalid("source." + m.Path)
		}
		names[strings.ToLower(m.Path)] = true
		f, n, whole, err := s.copyFile(path.Join(tmp, "files", m.Path), m, x.Columns, keys)
		if err != nil {
			return nil, err
		}
		out.Complete, rows[m.Path] = out.Complete && whole, n
		x.Files = append(x.Files, f)
	}
	for k := range keys {
		out.Keys = append(out.Keys, k)
	}
	slices.Sort(out.Keys)
	out.Complete = out.Complete && len(out.Keys) > 0
	if err = s.replace(path.Join(tmp, "rows.json"), rows); err != nil {
		return nil, err
	}
	return out, nil
}

// faithful keeps the first error of a reader. A reader that fails once and then
// says that it is at its end would pass for a shorter file.
type faithful struct {
	from io.Reader
	err  error
}

func (r *faithful) Read(p []byte) (n int, err error) {
	if r.err == nil {
		n, r.err = r.from.Read(p)
	}
	return n, r.err
}

// copyFile takes the digest and the keys from the bytes that it writes. Whole
// says that every row of the file names its unit.
func (s *Store) copyFile(name string, m Material, columns []string, keys map[string]bool) (f File, rows int, whole bool, err error) {
	if err = s.folder(path.Dir(name)); err != nil {
		return f, 0, false, err
	}
	from, err := m.Open()
	if err != nil {
		return f, 0, false, err
	}
	defer func() {
		if err = errors.Join(err, from.Close()); err != nil {
			f, rows, whole = File{}, 0, false
		}
	}()
	to, err := s.root().OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return f, 0, false, err
	}
	sum, size := sha256.New(), &counter{}
	tee := &faithful{from: io.TeeReader(from, io.MultiWriter(to, sum, size))}
	if whole = m.Attachment; !whole {
		rows, whole = units(tee, columns, keys)
	}
	// What is behind the table, or no table at all, is part of the copy as well.
	_, err = io.Copy(io.Discard, tee)
	if err = errors.Join(err, to.Sync(), to.Close()); err != nil {
		return f, 0, false, err
	}
	return File{m.Path, size.n, hex.EncodeToString(sum.Sum(nil))}, rows, whole, nil
}

// units adds the keys of a table, as far as it can be read. A column that is
// missing or there twice says of no row who it is.
func units(from io.Reader, columns []string, keys map[string]bool) (rows int, whole bool) {
	r := csv.NewReader(from)
	r.ReuseRecord = true
	head, err := r.Read()
	if err != nil {
		return 0, false
	}
	head[0] = strings.TrimPrefix(head[0], "\ufeff")
	at := []int{}
	for _, c := range columns {
		if i := slices.Index(head, c); i >= 0 && !slices.Contains(head[i+1:], c) {
			at = append(at, i)
		}
	}
	known := len(at) == len(columns)
	whole = known
	for {
		row, err := r.Read()
		if err != nil {
			return rows, whole && err == io.EOF
		}
		rows++
		key := []string{}
		for _, i := range at {
			key = append(key, row[i])
		}
		if whole = whole && !slices.ContainsFunc(key, blank); known && !slices.ContainsFunc(key, blank) {
			keys[strings.Join(key, "\x1f")] = true
		}
	}
}

type counter struct{ n int64 }

func (c *counter) Write(b []byte) (int, error) { c.n += int64(len(b)); return len(b), nil }

// install gives the copy its place and says that it is there. Nothing is stored
// under that id, so a folder that is there already is what a crash left.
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
	if x.IndexSHA256, err = refs.Digest(found); err != nil {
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
		return nil, Snapshot{}, err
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
		return nil, Snapshot{}, err
	}
	sha, err := refs.Digest(i)
	if err != nil {
		return nil, Snapshot{}, err
	}
	if sha == x.IndexSHA256 {
		o.units[ref.ID] = &i
	}
	return o.units[ref.ID], x, nil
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
	return err == nil && same(now, i.Files), err
}
