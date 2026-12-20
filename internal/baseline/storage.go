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
	"strings"
	"syscall"
)

const readFlags = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK

var errEscape = errors.New("path leaves study root")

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
		actual, err := os.Stat(filepath.Join(root.Name(), name))
		if err != nil {
			return "", err
		}
		resolved, err := root.Lstat(dir)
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

func openRegular(root *os.Root, name string) (*os.File, fs.FileInfo, error) {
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
	f, err := root.OpenFile(name, readFlags, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err == nil && (!st.Mode().IsRegular() || !os.SameFile(before, st)) {
		err = fmt.Errorf("%s: expected same regular file", name)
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
		err = errors.Join(err, dest.Close())
	}
	if err != nil {
		return s, fingerprint{}, err
	}
	s.SHA256 = hex.EncodeToString(h.Sum(nil))
	return s, fingerprint{s.SHA256, st}, nil
}

func walkFiles(root *os.Root, visit func(string, error)) {
	// WalkDir does not follow symlinks. Do not discard unreadable entries.
	fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			visit(name, err)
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
