// Package storage supplies the two P06 writers with rooted files and durable
// publication. All replacements require an exclusive lock on the logical id.
package storage

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var safe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$`)

func ID(s string) bool { return safe.MatchString(s) }

var fresh = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,199}$`)

// NewID accepts an identifier that these packages turn into a file name. The
// study volume ignores case, so two spellings would share one file.
func NewID(s string) bool { return fresh.MatchString(s) }

func Path(p string) bool { return p != "." && fs.ValidPath(p) && !strings.ContainsAny(p, "\\:\x00") }
func Ignore(n string) bool {
	return strings.HasPrefix(n, "._") || n == ".DS_Store" || strings.HasPrefix(n, ".tmp-")
}

func JSON(x any) []byte {
	b, e := json.Marshal(x)
	if e != nil {
		return nil
	}
	return b
}

// Seal is the digest of the index in a manifest, whatever its fields are. The
// manifest itself adds the three that are left out.
func Seal(raw []byte) string {
	var tree map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&tree) != nil {
		return ""
	}
	for _, own := range []string{"schema", "created_at", "preview_sha256"} {
		delete(tree, own)
	}
	return versionfs.Hash(JSON(tree))
}

func Parents(r *os.Root, p string, create bool) error {
	if !Path(p) {
		return fs.ErrInvalid
	}
	d := "."
	for _, v := range strings.Split(path.Dir(p), "/") {
		d = path.Join(d, v)
		if create && d != "." {
			if e := r.Mkdir(d, 0700); e != nil && !errors.Is(e, fs.ErrExist) {
				return e
			}
		}
		i, e := r.Lstat(d)
		if e != nil {
			return e
		}
		if !i.IsDir() {
			return fs.ErrInvalid
		}
	}
	return nil
}

func Read(r *os.Root, p string) ([]byte, error) {
	if e := Parents(r, p, false); e != nil {
		return nil, e
	}
	i, e := r.Lstat(p)
	if e != nil {
		return nil, e
	}
	if !i.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	return r.ReadFile(p)
}

func List(r *os.Root, p string) ([]fs.DirEntry, error) {
	if p != "." {
		if e := Parents(r, p+"/entry", false); errors.Is(e, fs.ErrNotExist) {
			return nil, nil
		} else if e != nil {
			return nil, e
		}
	}
	return fs.ReadDir(r.FS(), p)
}

func Lock(r *os.Root, p string, flags int) (*os.File, error) {
	if e := jobs.Received(r); e != nil {
		return nil, e
	}
	if e := Parents(r, p, true); e != nil {
		return nil, e
	}
	if i, e := r.Lstat(p); e == nil && !i.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	const mode = os.O_RDWR | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	f, e := r.OpenFile(p, mode|os.O_CREATE, 0600)
	if errors.Is(e, fs.ErrNotExist) {
		f, e = r.OpenFile(p, mode, 0600)
	}
	if e != nil {
		return nil, e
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
	i, e := f.Stat()
	j, err := r.Lstat(p)
	if e != nil || err != nil || !i.Mode().IsRegular() || !os.SameFile(i, j) || i.Sys().(*syscall.Stat_t).Nlink != 1 {
		f.Close()
		return nil, fs.ErrInvalid
	}
	return f, nil
}

func Sync(r *os.Root, p string) error {
	f, e := r.Open(p)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}

type Rename func(*os.Root, string, string) error

func Atomic(r *os.Root, p string, data []byte, replace bool, rename Rename) error {
	if data == nil {
		return fs.ErrInvalid
	}
	if e := Parents(r, p, true); e != nil {
		return e
	}
	tmp := path.Join(path.Dir(p), ".tmp-"+rand.Text())
	f, e := r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer r.Remove(tmp)
	_, e = f.Write(data)
	if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
		return e
	}
	if i, e := r.Lstat(p); e == nil {
		if !replace || !i.Mode().IsRegular() {
			return fs.ErrExist
		}
	} else if !errors.Is(e, fs.ErrNotExist) {
		return e
	}
	if rename == nil {
		rename = (*os.Root).Rename
	}
	if e := rename(r, tmp, p); e != nil {
		return e
	}
	return Sync(r, path.Dir(p))
}
