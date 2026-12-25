// Package versionfs handles immutable numbered files. Callers serialize all
// changes with the owning study's session.lock or the workspace dispatch.lock.
// The final absence check and rename rely on every Ariadne writer holding
// that same lock. They cannot exclude an outside writer racing the rename.
package versionfs

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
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

// Meaning is a digest of what a value says. Spaces, escapes and the order of names do
// not count in it, also inside raw JSON. Numbers count as they are written, and so does
// everything if a name comes twice in one object. A number that was decoded counts as
// what is kept of it, so that 1 and 1.0 are one value of a coordinate.
func Meaning(v any) string {
	raw, e := json.Marshal(v)
	if e != nil {
		return ""
	}
	if !UniqueJSON(raw) {
		return Digest(v)
	}
	var said any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&said) != nil {
		return ""
	}
	return Digest(said)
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
// case-sensitive hosts where Lstat alone would allow a second spelling. A
// component is an identifier or the name of a study.
func Dir(r *os.Root, create bool, parts ...string) (string, error) {
	dir := "."
	for _, name := range parts {
		if _, _, study := ParseStudy(name); !study && !ID(name) {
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

// replaced says that a file has no name any more, because a writer put another in
// its place since it was looked up.
func replaced(i os.FileInfo) bool { return i.Sys().(*syscall.Stat_t).Nlink == 0 }

// File opens a regular file with one name. Whoever does not hold the lock of its
// writer gets the old file or the new one.
func File(r *os.Root, p string, flags int) (*os.File, error) {
	if e := exact(r, path.Dir(p), path.Base(p)); e != nil {
		return nil, e
	}
	if i, e := r.Lstat(p); e == nil {
		if !regular(i) && !replaced(i) {
			return nil, Damaged
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	open := flags | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	f, e := r.OpenFile(p, open, 0600)
	if errors.Is(e, os.ErrNotExist) && open&os.O_CREATE != 0 {
		f, e = r.OpenFile(p, open&^os.O_CREATE, 0600)
	}
	if e != nil {
		return nil, e
	}
	i, e := f.Stat()
	if e == nil && replaced(i) {
		f.Close()
		return File(r, p, flags)
	}
	if e != nil || !regular(i) {
		f.Close()
		return nil, Damaged
	}
	return f, nil
}
func Lock(r *os.Root, p string) (*os.File, error) {
	return flock(r, p, os.O_CREATE|os.O_RDWR, syscall.LOCK_EX)
}

// Share takes an existing lock for a reader. It excludes writers only.
func Share(r *os.Root, p string) (*os.File, error) {
	return flock(r, p, os.O_RDONLY, syscall.LOCK_SH)
}

// Unlock gives a lock back. Closing the file is not enough while a child process
// that was just started still has it open.
func Unlock(f *os.File) error {
	return errors.Join(syscall.Flock(int(f.Fd()), syscall.LOCK_UN), f.Close())
}
func flock(r *os.Root, p string, flags, how int) (*os.File, error) {
	f, e := File(r, p, flags)
	if e != nil {
		return nil, e
	}
	for {
		e = syscall.Flock(int(f.Fd()), how)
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

// UniqueJSON checks exactly one value. The token decoder tracks decoded
// member names per object (including escaped names) and nesting depth.
func UniqueJSON(data []byte) bool {
	d := jsontext.NewDecoder(bytes.NewReader(data))
	for {
		if _, err := d.ReadToken(); err != nil {
			return false
		}
		if d.StackDepth() == 0 {
			_, err := d.ReadToken()
			return err == io.EOF
		}
	}
}

// Keep historical editor values opaque. Only the inside of each raw value
// can have legacy duplicates, never the fields map or any record envelope.
var historicalValues = jsonv2.WithUnmarshalers(jsonv2.UnmarshalFromFunc(func(d *jsontext.Decoder, raw *json.RawMessage) error {
	p := d.StackPointer()
	target := strings.HasSuffix(string(p), "/editor/target")
	field := strings.HasSuffix(string(p.Parent()), "/editor/fields")
	if !target && !field {
		return errors.ErrUnsupported
	}
	return jsonv2.UnmarshalDecode(d, raw, jsontext.AllowDuplicateNames(true), jsonv2.WithUnmarshalers(nil))
}))

func Decode(data []byte, out any) error {
	// v2 rejects duplicate names and matches declared names case-sensitively.
	if !utf8.Valid(data) || jsonv2.Unmarshal(data, out, jsonv2.RejectUnknownMembers(true), historicalValues) != nil {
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
