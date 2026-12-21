// Package versionfs handles immutable numbered files. Callers serialize all
// changes with the owning study's session.lock or the workspace dispatch.lock.
// The final absence check and rename rely on every Ariadne writer holding
// that same lock. They cannot exclude an outside writer racing the rename.
package versionfs

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
	"syscall"
	"unicode/utf8"
)

var (
	Invalid    = errors.New("invalid field or identifier")
	Damaged    = errors.New("inconsistent stored data")
	identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$`)
)

func ID(s string) bool        { return identifier.MatchString(s) }
func Hash(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func Digest(v any) string {
	b, e := json.Marshal(v)
	if e != nil {
		return ""
	}
	return Hash(b)
}
func Root(dir string) (*os.Root, error) {
	i, e := os.Lstat(dir)
	if e != nil {
		return nil, e
	}
	if !i.IsDir() {
		return nil, Invalid
	}
	return os.OpenRoot(dir)
}
func Sync(r *os.Root, dir string) error {
	f, e := r.Open(dir)
	if e != nil {
		return e
	}
	return errors.Join(f.Sync(), f.Close())
}
func Names(r *os.Root, dir string) ([]string, error) {
	f, e := r.Open(dir)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	names, e := f.Readdirnames(-1)
	out := names[:0]
	for _, n := range names {
		if !strings.HasPrefix(n, "._") {
			out = append(out, n)
		}
	}
	return out, e
}
func exact(r *os.Root, dir, name string) error {
	names, e := Names(r, dir)
	if e != nil {
		return e
	}
	for _, n := range names {
		if n != name && strings.EqualFold(n, name) {
			return Invalid
		}
	}
	return nil
}

// Dir validates each component before looking up its child, including on
// case-sensitive hosts where Lstat alone would allow a second spelling.
func Dir(r *os.Root, create bool, parts ...string) (string, error) {
	dir := "."
	for _, name := range parts {
		if !ID(name) {
			return "", Invalid
		}
		if e := exact(r, dir, name); e != nil {
			return "", e
		}
		p := path.Join(dir, name)
		i, e := r.Lstat(p)
		if errors.Is(e, os.ErrNotExist) && create {
			if e = r.Mkdir(p, 0700); e == nil {
				e = Sync(r, dir)
			}
			if e != nil && !errors.Is(e, os.ErrExist) {
				return "", e
			}
			if e = exact(r, dir, name); e != nil {
				return "", e
			}
			i, e = r.Lstat(p)
		}
		if e != nil {
			return "", e
		}
		if !i.IsDir() {
			return "", Damaged
		}
		dir = p
	}
	return dir, nil
}
func regular(i os.FileInfo) bool { return i.Mode().IsRegular() && i.Sys().(*syscall.Stat_t).Nlink == 1 }
func File(r *os.Root, p string, flags int) (*os.File, error) {
	if e := exact(r, path.Dir(p), path.Base(p)); e != nil {
		return nil, e
	}
	if i, e := r.Lstat(p); e == nil {
		if !regular(i) {
			return nil, Damaged
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	flags |= syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	f, e := r.OpenFile(p, flags, 0600)
	if errors.Is(e, os.ErrNotExist) && flags&os.O_CREATE != 0 {
		f, e = r.OpenFile(p, flags&^os.O_CREATE, 0600)
	}
	if e != nil {
		return nil, e
	}
	if i, err := f.Stat(); err != nil || !regular(i) {
		f.Close()
		return nil, Damaged
	}
	return f, nil
}
func Lock(r *os.Root, p string) (*os.File, error) {
	f, e := File(r, p, os.O_CREATE|os.O_RDWR)
	if e != nil {
		return nil, e
	}
	for {
		e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if e != syscall.EINTR {
			break
		}
	}
	if e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}
func Decode(data []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if !utf8.Valid(data) || d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		return Damaged
	}
	return nil
}
func Read(r *os.Root, p string, out any) error {
	f, e := File(r, p, os.O_RDONLY)
	if e != nil {
		return e
	}
	defer f.Close()
	b, e := io.ReadAll(f)
	if e != nil {
		return e
	}
	return Decode(b, out)
}
func Remove(r *os.Root, p string) error {
	if e := r.Remove(p); e != nil {
		return e
	}
	return Sync(r, path.Dir(p))
}

var temp = regexp.MustCompile(`^\.tmp-(pending|v?[1-9][0-9]*)\.json$`)

func Clean(r *os.Root, dir string) error {
	names, e := Names(r, dir)
	if e != nil {
		return e
	}
	for _, n := range names {
		if temp.MatchString(n) {
			p := path.Join(dir, n)
			i, err := r.Lstat(p)
			if err != nil || !regular(i) {
				return Damaged
			}
			if err = Remove(r, p); err != nil {
				return err
			}
		}
	}
	return nil
}

// Publish requires the writer lock. Check again after fsync so even a file
// already present at the publication boundary cannot be silently replaced.
func Publish(r *os.Root, p string, v any, stage func(string)) error {
	b, e := json.Marshal(v)
	if e != nil {
		return Invalid
	}
	dir := path.Dir(p)
	tmp := path.Join(dir, ".tmp-"+path.Base(p))
	f, e := r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return e
	}
	if stage != nil {
		_, e = f.Write(b[:len(b)/2])
		b = b[len(b)/2:]
		if e == nil {
			stage("writing")
		}
	}
	if e == nil {
		_, e = f.Write(b)
	}
	if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
		return e
	}
	if stage != nil {
		stage("before-rename")
	}
	if e = exact(r, dir, path.Base(p)); e != nil {
		return e
	}
	if _, e = r.Lstat(p); e == nil {
		return Damaged
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	if e = r.Rename(tmp, p); e != nil {
		return e
	}
	if e = Sync(r, dir); e != nil {
		return e
	}
	if stage != nil {
		stage("published")
	}
	return nil
}

// CleanTree visits only the store's fixed hierarchy (one bp_id or three
// note key components). Do not descend through a link or a metadata file.
func CleanTree(r *os.Root, dir string, levels int) error {
	i, e := r.Lstat(dir)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	if !i.IsDir() {
		return Damaged
	}
	if levels == 0 {
		if err := Clean(r, dir); err != nil {
			return err
		}
		conflicts := path.Join(dir, "conflicts")
		info, err := r.Lstat(conflicts)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return Damaged
		}
		return Clean(r, conflicts)
	}
	names, e := Names(r, dir)
	if e != nil {
		return e
	}
	for _, n := range names {
		if !ID(n) {
			return Damaged
		}
		if err := CleanTree(r, path.Join(dir, n), levels-1); err != nil {
			return err
		}
	}
	return nil
}
