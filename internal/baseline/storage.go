package baseline

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const readFlags = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK

var errEscape = errors.New("path leaves study root")
var errFileIdentity = errors.New("expected same regular file")
var errMetadataDir = errors.New("directory with filesystem metadata name")

func hashBytes(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

// Resolve study links explicitly so a missing target outside the tree is
// still a manifest error. Actual reads remain confined by os.Root.
func sourcePath(root *os.Root, name string) (string, error) {
	pending := strings.Split(name, "/")
	dir := "."
	links := 0
	for len(pending) > 0 {
		part := pending[0]
		pending = pending[1:]
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			if dir == "." {
				return "", errEscape
			}
			dir = path.Dir(dir)
			continue
		}
		p := path.Join(dir, part)
		st, err := root.Lstat(p)
		if err != nil {
			return "", err
		}
		if st.Mode()&os.ModeSymlink == 0 {
			if len(pending) > 0 && !st.IsDir() {
				return "", &os.PathError{Op: "resolve", Path: p, Err: syscall.ENOTDIR}
			}
			dir = p
			continue
		}
		links++
		if links > 40 {
			return "", errEscape
		}
		target, err := root.Readlink(p)
		if err != nil {
			return "", err
		}
		if path.IsAbs(target) {
			var ok bool
			target, ok = studyRelative(root, target)
			if !ok {
				return "", errEscape
			}
			dir = "."
		}
		pending = append(strings.Split(target, "/"), pending...)
	}
	// Let the kernel traverse the original link, including search checks
	// on components that disappeared when resolving "." or "..". Only
	// metadata is inspected here. Content is still opened via openRegular.
	if links > 0 {
		f, resolved, err := openRegular(root, dir)
		if err != nil {
			return "", err
		}
		defer f.Close()
		actual, err := os.Stat(filepath.Join(root.Name(), name))
		if err != nil {
			return "", err
		}
		if !os.SameFile(actual, resolved) {
			return "", fmt.Errorf("%s: source link target changed", name)
		}
	}
	return dir, nil
}

// The same study may be named through e.g. /var and /private/var on macOS.
// Stop resolving absolute prefixes as soon as the study itself is reached.
// The remainder, including any further links, is checked inside sourcePath.
func studyRelative(root *os.Root, target string) (string, bool) {
	if rel, ok := strings.CutPrefix(target, root.Name()+"/"); ok {
		return rel, true
	}
	study, err := root.Stat(".")
	if err != nil {
		return "", false
	}
	for i := 1; i < len(target); i++ {
		if target[i] != '/' {
			continue
		}
		st, err := os.Stat(target[:i])
		if err != nil {
			return "", false
		}
		if os.SameFile(st, study) {
			return target[i+1:], true
		}
	}
	return "", false
}

func parents(root *os.Root, name string, create bool) error {
	if !fs.ValidPath(name) || name == "." {
		return fmt.Errorf("invalid path %q", name)
	}
	dir := "."
	for part := range strings.SplitSeq(path.Dir(name), "/") {
		if part == "." {
			continue
		}
		dir = path.Join(dir, part)
		info, err := root.Lstat(dir)
		if create && errors.Is(err, fs.ErrNotExist) {
			if err = root.Mkdir(dir, 0700); err != nil {
				return err
			}
			info, err = root.Lstat(dir)
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s: not a directory or is a symlink", dir)
		}
	}
	return nil
}

type destination struct {
	*os.Root
	beforeCreate func(*os.Root, string)
}

func (d destination) create(name string) (*os.File, error) {
	if err := parents(d.Root, name, true); err != nil {
		return nil, err
	}
	if d.beforeCreate != nil {
		d.beforeCreate(d.Root, name)
	}
	return d.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
}

func (d destination) write(name string, data []byte) error {
	f, err := d.create(name)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// exFAT may assign a temporary inode until pending writes are flushed.
// Take regular-file identities only after sync, including for files written
// by child processes. Directory identities do not require this step.
func syncedStat(f *os.File) (os.FileInfo, error) {
	if err := f.Sync(); err != nil {
		return nil, err
	}
	return f.Stat()
}

// settledStat is syncedStat for a file that is only read. Its identity settles
// once its writes left the page cache. The drive need not empty its own cache,
// which takes tens of milliseconds for every file on a busy external disk.
func settledStat(f *os.File) (os.FileInfo, error) {
	for {
		if err := syscall.Fsync(int(f.Fd())); err == nil {
			return f.Stat()
		} else if err != syscall.EINTR {
			return nil, &os.PathError{Op: "fsync", Path: f.Name(), Err: err}
		}
	}
}

func openRegular(root *os.Root, name string) (*os.File, fs.FileInfo, error) {
	return openRegularChecked(root, name, nil)
}

func openRegularChecked(root *os.Root, name string, beforeOpen func()) (*os.File, fs.FileInfo, error) {
	if err := parents(root, name, false); err != nil {
		return nil, nil, err
	}
	before, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s: expected regular file", name)
	}
	if beforeOpen != nil {
		beforeOpen()
	}
	f, err := root.OpenFile(name, readFlags, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := settledStat(f)
	if err == nil {
		entry, statErr := root.Lstat(name)
		if statErr != nil {
			err = statErr
		} else if !st.Mode().IsRegular() || !os.SameFile(before, st) || !os.SameFile(entry, st) {
			err = fmt.Errorf("%s: %w", name, errFileIdentity)
		}
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, st, nil
}

func manifestLocation(filename string) (*os.Root, string, error) {
	full, err := realPath(filename)
	if err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(filepath.Dir(full))
	return root, filepath.Base(full), err
}

func readManifest(root *os.Root, name string) ([]byte, error) {
	file, _, err := openRegular(root, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

func realPath(p string) (string, error) {
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	return filepath.Abs(resolved)
}

type fingerprint struct {
	hash string
	info fs.FileInfo
}

func transfer(from *os.Root, name string, to *destination, target string) (Snapshot, fingerprint, error) {
	s := Snapshot{Path: name}
	f, st, err := openRegular(from, name)
	if err != nil {
		return s, fingerprint{}, err
	}
	defer f.Close()
	h := sha256.New()
	var out io.Writer = h
	var dest *os.File
	if to != nil {
		dest, err = to.create(target)
		if err != nil {
			return s, fingerprint{}, err
		}
		out = io.MultiWriter(dest, h)
	}
	s.Size, err = io.Copy(out, f)
	if dest != nil {
		err = errors.Join(err, dest.Sync(), dest.Close())
	}
	if err != nil {
		return s, fingerprint{}, err
	}
	s.SHA256 = hex.EncodeToString(h.Sum(nil))
	return s, fingerprint{s.SHA256, st}, nil
}

// Programs can create outputs by path without giving us their writing
// descriptor. Stabilize those files before the normal Lstat/open checks.
func syncProduct(root *os.Root, name string) error {
	if err := parents(root, name, false); err != nil {
		return err
	}
	entry, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !entry.Mode().IsRegular() {
		return fmt.Errorf("%s: expected regular file", name)
	}
	f, err := root.OpenFile(name, readFlags, 0)
	if err != nil {
		return err
	}
	st, err := syncedStat(f)
	if err == nil && !st.Mode().IsRegular() {
		err = fmt.Errorf("%s: expected regular file", name)
	}
	return errors.Join(err, f.Close())
}

// Only verified filesystem metadata is exempt. A lookup by path alone
// cannot establish the sibling's exact spelling on case-insensitive volumes.
func filesystemMetadata(root *os.Root, name string) bool {
	base := path.Base(name)
	if !metadata(base) {
		return false
	}
	f, _, err := openRegular(root, name)
	if err != nil {
		return false
	}
	defer f.Close()
	var header [8]byte
	if base == ".DS_Store" {
		_, err = io.ReadFull(f, header[:])
		return err == nil && string(header[:]) == "\x00\x00\x00\x01Bud1"
	}
	if _, err = io.ReadFull(f, header[:4]); err != nil || string(header[:4]) != "\x00\x05\x16\x07" {
		return false
	}
	dir, err := root.Open(path.Dir(name))
	if err != nil {
		return false
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	return err == nil && slices.Contains(names, base[2:])
}

func walkFiles(root *os.Root, visit func(string, error)) {
	// WalkDir does not follow symlinks. Do not discard unreadable entries.
	fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			visit(name, err)
		} else if entry.IsDir() {
			// Report a directory masquerading as metadata and still descend.
			if metadata(entry.Name()) {
				visit(name, errMetadataDir)
			}
		} else if !filesystemMetadata(root, name) {
			visit(name, nil)
		}
		return nil
	})
}

// Resolve the existing prefix first, before creating any missing component.
// This also catches a symlink into the study followed by a missing child.
func openRuns(dir string, study *os.Root) (*os.Root, error) {
	if dir == "" {
		return nil, errors.New("missing -runs")
	}
	var missing []string
	base := dir
	for {
		_, err := os.Lstat(base)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		parent, part := filepath.Split(base)
		if part == ".." || part == "." {
			return nil, fmt.Errorf("unresolved runs path %q", dir)
		}
		if part != "" {
			missing = append([]string{part}, missing...)
		}
		base = strings.TrimSuffix(parent, "/")
		if base == "" {
			if filepath.IsAbs(dir) {
				base = "/"
			} else {
				base = "."
			}
		}
	}
	base, err := realPath(base)
	if err != nil {
		return nil, err
	}
	if err := rejectAncestor(study, base); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	if len(missing) == 0 {
		if err := rejectAncestor(root, study.Name()); err != nil {
			root.Close()
			return nil, err
		}
		return root, nil
	}
	// A missing child cannot contain the existing study. Its nearest
	// existing ancestor may legitimately be a parent of both directories.
	defer root.Close()
	name := filepath.Join(missing...)
	if err = parents(root, name+"/placeholder", true); err != nil {
		return nil, err
	}
	return root.OpenRoot(name)
}

// Resolved paths can still have different Unicode spellings for one inode.
func rejectAncestor(root *os.Root, dir string) error {
	ancestor, err := root.Stat(".")
	if err != nil {
		return err
	}
	for {
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if os.SameFile(ancestor, info) {
			return errors.New("-runs and study root must be disjoint")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}
