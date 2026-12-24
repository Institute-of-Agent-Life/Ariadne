package access

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	iofs "io/fs"
	"os"
	"path"
	"strings"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// replace makes the whole content visible at once. The caller holds the lock of
// the file, so a temporary one found here is what a crash left.
func (s *Store) replace(r *os.Root, name string, data []byte) error {
	dir, e := within(r, true, path.Dir(name))
	if e != nil {
		return e
	}
	tmp := path.Join(dir, ".tmp-"+path.Base(name))
	// It can be a second name of something else, so it is never written to.
	if e = r.Remove(tmp); e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	f, e := r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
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
	e = fs.Sync(r, dir)
	s.step("wrote " + path.Base(name))
	return e
}

func within(r *os.Root, create bool, dir string) (string, error) {
	if dir == "." {
		return dir, nil
	}
	return fs.Dir(r, create, strings.Split(dir, "/")...)
}

func (s *Store) save(r *os.Root, name string, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return refs.ErrInvalid
	}
	return s.replace(r, name, b)
}

// load reads a file of this package. It is os.ErrNotExist if there is none.
func load(r *os.Root, name string, out any) error {
	if _, e := within(r, false, path.Dir(name)); e != nil {
		return e
	}
	f, e := fs.File(r, name, os.O_RDONLY)
	if e != nil {
		return e
	}
	defer f.Close()
	data, e := io.ReadAll(f)
	if e != nil {
		return e
	}
	return exact(data, out)
}

// fixed is a value of its own, as it will be read again. Nothing that the caller
// still has leads into it.
func fixed[T any](x T) (out T, raw []byte, e error) {
	if raw, e = json.Marshal(x); e != nil {
		return out, nil, refs.ErrInvalid
	}
	return out, raw, exact(raw, &out)
}

// exact decodes what this package wrote. A member that is missing would count as
// "nothing has to stay" or "no date", so the value must encode to the same bytes.
func exact(data []byte, out any) error {
	if e := fs.Decode(data, out); e != nil {
		return e
	}
	if again, e := json.Marshal(out); e != nil || !bytes.Equal(again, data) {
		return refs.ErrDamaged
	}
	return nil
}

// names lists a folder of this package. One that is not there is empty.
func names(r *os.Root, dir string) ([]string, error) {
	at, e := lstat(r, dir)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	} else if e != nil {
		return nil, e
	} else if !at.IsDir() {
		return nil, refs.ErrDamaged
	}
	return fs.Names(r, dir)
}

const (
	inWork = "work"
	inRuns = "runs"
)

// Place is a file or folder in the workspace or among the archived runs.
type Place struct {
	Root string `json:"root"` // work or runs
	Path string `json:"path"`
}

func (s *Store) root(p Place) (*os.Root, error) {
	switch {
	case !iofs.ValidPath(p.Path) || p.Path == ".":
	case p.Root == inWork && s.Work != nil:
		return s.Work, nil
	case p.Root == inRuns && s.Runs != nil:
		return s.Runs, nil
	}
	return nil, refs.ErrInvalid
}

// lstat looks at the end of a path of which no part is a symbolic link.
func lstat(r *os.Root, name string) (os.FileInfo, error) {
	for i, c := range name {
		if c != '/' {
			continue
		}
		if at, e := r.Lstat(name[:i]); e != nil {
			return nil, e
		} else if !at.IsDir() {
			return nil, fs.Damaged
		}
	}
	return r.Lstat(name)
}

// What a stored file is like now, compared with what is on record.
const (
	same    = "same"
	gone    = "gone"
	changed = "changed"
)

// examine never follows a link. A file with a second name counts as changed: the
// content would stay under the other one.
func (s *Store) examine(p Place, sha string) (state string, size int64, e error) {
	r, e := s.root(p)
	if e != nil {
		return "", 0, e
	}
	at, e := lstat(r, p.Path)
	if errors.Is(e, os.ErrNotExist) {
		return gone, 0, nil
	} else if errors.Is(e, fs.Damaged) {
		return changed, 0, nil
	} else if e != nil {
		return "", 0, e
	}
	if !at.Mode().IsRegular() || at.Sys().(*syscall.Stat_t).Nlink != 1 {
		return changed, 0, nil
	}
	f, e := r.OpenFile(p.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return "", 0, e
	}
	defer f.Close()
	if now, e := f.Stat(); e != nil {
		return "", 0, e
	} else if !os.SameFile(at, now) {
		return changed, 0, nil
	}
	now, size, e := sum(f)
	if e != nil {
		return "", 0, e
	}
	if now != sha {
		return changed, size, nil
	}
	return same, size, nil
}

func sum(f io.Reader) (sha string, size int64, e error) {
	h := sha256.New()
	size, e = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), size, e
}
