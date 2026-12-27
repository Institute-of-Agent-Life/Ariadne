package refs

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func regular(i os.FileInfo) bool { return i.Mode().IsRegular() && i.Sys().(*syscall.Stat_t).Nlink == 1 }

// read gives the whole content of a file. One without any name was replaced after
// it was opened, by a writer that holds another lock, and is opened again.
func read(r *os.Root, name string) ([]byte, error) {
	for {
		f, err := r.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return nil, err
		}
		i, err := f.Stat()
		if err == nil && i.Sys().(*syscall.Stat_t).Nlink == 0 {
			f.Close()
			continue
		}
		defer f.Close()
		if err != nil || !regular(i) {
			return nil, ErrDamaged
		}
		return io.ReadAll(f)
	}
}

// list names the entries of a folder. A missing folder is empty.
func list(r *os.Root, dir string) ([]string, error) {
	names, err := fs.Names(r, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	names = slices.DeleteFunc(names, func(n string) bool { return strings.HasPrefix(n, ".") })
	slices.Sort(names)
	return names, err
}

func mkdir(r *os.Root, dir string) error {
	at := "."
	for part := range strings.SplitSeq(dir, "/") {
		parent := at
		at = path.Join(at, part)
		err := r.Mkdir(at, 0700)
		if err == nil {
			err = fs.Sync(r, parent)
		}
		if err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if i, err := r.Lstat(at); err != nil {
			return err
		} else if !i.IsDir() {
			return ErrDamaged
		}
	}
	return nil
}

// replace makes data visible under name all at once. The caller holds the lock
// that guards name, so a temporary file found here is what a crash left.
func replace(r *os.Root, name string, data []byte) error {
	dir := path.Dir(name)
	if err := mkdir(r, dir); err != nil {
		return err
	}
	tmp := path.Join(dir, ".tmp-"+path.Base(name))
	f, err := r.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err = r.Rename(tmp, name); err != nil {
		return err
	}
	return fs.Sync(r, dir)
}

// publish writes a file that never changes afterwards. Repeating it is safe.
func publish(r *os.Root, name string, data []byte) error {
	old, err := read(r, name)
	if errors.Is(err, os.ErrNotExist) {
		return replace(r, name, data)
	}
	if err == nil && !bytes.Equal(old, data) {
		err = ErrDamaged
	}
	return err
}

// readLines returns the complete lines, and whether half of one follows them.
func readLines(r *os.Root, name string) ([][]byte, bool, error) {
	data, err := read(r, name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	lines, end := split(data)
	return lines, end < len(data), nil
}

func split(data []byte) ([][]byte, int) {
	end := bytes.LastIndexByte(data, '\n') + 1
	if end == 0 {
		return nil, 0
	}
	return bytes.Split(data[:end-1], []byte{'\n'}), end
}

// Whole says where the last whole line of a log ends. What follows is a part of
// one line that was interrupted: without its end or, since the disk can keep the
// end of a long line and not the start, without that. If there is another such
// part before it, nobody knows what they were.
func Whole(data []byte) (int, error) {
	list, end := split(data)
	if n := len(list); end == len(data) && n > 0 && !json.Valid(list[n-1]) {
		list, end = list[:n-1], end-len(list[n-1])-1
	}
	if end < len(data) && slices.ContainsFunc(list, func(line []byte) bool { return !json.Valid(line) }) {
		return 0, ErrDamaged
	}
	return end, nil
}

// publishLine adds line number seq unless it is there already. A part of a line
// in its place was left by an interrupted attempt.
func publishLine(r *os.Root, name string, seq int, line []byte) error {
	data, err := read(r, name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	whole, err := Whole(data)
	if err != nil {
		return err
	}
	old, end := split(data)
	if whole < end && len(old) < seq {
		return ErrDamaged // the part is in the place of a line before this one
	}
	if len(old) == seq {
		old, end = split(data[:whole])
	}
	if len(old) >= seq {
		if !bytes.Equal(old[seq-1], line) {
			return ErrDamaged
		}
		return nil
	}
	if len(old) != seq-1 {
		return ErrDamaged
	}
	if err = mkdir(r, path.Dir(name)); err != nil {
		return err
	}
	f, err := r.OpenFile(name, os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteAt(append(bytes.Clone(line), '\n'), int64(end))
	err = errors.Join(err, f.Truncate(int64(end+len(line)+1)))
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return fs.Sync(r, path.Dir(name))
}

// latest counts the versions in a folder. They are numbered without a gap.
func latest(r *os.Root, dir string) (int, error) {
	names, err := list(r, dir)
	if err != nil {
		return 0, err
	}
	n, top := 0, 0
	for _, name := range names {
		v, ok := strings.CutPrefix(strings.TrimSuffix(name, ".json"), "v")
		if i, err := strconv.Atoi(v); ok && err == nil && name == "v"+strconv.Itoa(i)+".json" {
			n, top = n+1, max(top, i)
		}
	}
	if n != top {
		return 0, ErrDamaged
	}
	return n, nil
}
