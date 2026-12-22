package inventory

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// limits bound what one directory may cost.
type limits struct {
	entries     int   // names in the whole directory, skipped ones included
	depth       int   // folders below the directory
	file, total int64 // bytes
	table       int64 // bytes of a file that is read as a table
	cells       int   // of one table, places that a span covers included
}

var standard = limits{entries: 100_000, depth: 48, file: 16 << 30, total: 64 << 30, table: 8 << 20, cells: 200_000}

func (s *Store) bounds() limits {
	if s.limits != nil {
		return *s.limits
	}
	return standard
}

const (
	openFlags = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	headBytes = 64 << 10 // enough for the first lines of a file
	scriptMax = 4 << 20  // a longer script is not searched for paths
)

// hidden names are never entered, read or digested. The usual volumes do not
// tell upper from lower case, so another spelling opens the same folder.
func hidden(name string) bool {
	return strings.HasPrefix(name, ".") || strings.EqualFold(name, "secrets")
}

// project is an opened directory. Everything in it is reached through handles,
// so a folder that is exchanged for a link meanwhile leads nowhere else.
type project struct {
	root   *os.Root
	path   string // resolved. Only to keep it out of what is stored
	given  string // as it was asked for, for the same reason
	limits limits
	read   int64 // bytes of the files counted so far
}

func (s *Store) open(dir string) (*project, error) {
	if dir == "" {
		return nil, ErrDir
	}
	if err := s.apart(dir); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, ErrDir
	}
	at, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, ErrDir
	}
	parts := strings.Split(at, "/")
	for i, part := range parts {
		if strings.EqualFold(part, "secrets") || strings.EqualFold(part, ".git") || i == len(parts)-1 && hidden(part) {
			return nil, ErrHidden
		}
	}
	root, err := os.OpenRoot(at)
	if err != nil {
		return nil, ErrDir
	}
	return &project{root: root, path: at, given: abs, limits: s.bounds()}, nil
}

// apart refuses a directory that holds the store or lies in it. The journal makes
// lock files even to read, so this comes before the journal is asked anything. A
// directory that is gone is no reason to refuse: an earlier result may be asked
// for again.
func (s *Store) apart(dir string) error {
	if dir == "" {
		return nil
	}
	at, err := resolve(dir)
	if err != nil {
		return ErrDir
	}
	store, err := resolve(s.Journal.Root.Name())
	if err != nil {
		return ErrDir
	}
	if within(store, at) || within(at, store) {
		return ErrInside
	}
	return nil
}

// resolve follows links as far as something exists, also a link whose target
// does not exist yet.
func resolve(name string) (string, error) {
	at, err := filepath.Abs(name)
	rest := ""
	for range 256 {
		if err != nil {
			return "", err
		}
		if real, err := filepath.EvalSymlinks(at); err == nil {
			return filepath.Join(real, rest), nil
		}
		if to, bad := os.Readlink(at); bad == nil {
			if !filepath.IsAbs(to) {
				to = filepath.Join(filepath.Dir(at), to)
			}
			at = to
			continue
		}
		if at == filepath.Dir(at) {
			break
		}
		at, rest = filepath.Dir(at), filepath.Join(filepath.Base(at), rest)
	}
	return "", ErrDir
}

// within reports whether at is top or lies below it. The usual volumes know a
// folder by several spellings, so the folders themselves are compared.
func within(at, top string) bool {
	info, err := os.Stat(top)
	for {
		if strings.EqualFold(at, top) {
			return true
		}
		if here, e := os.Stat(at); e == nil && err == nil && os.SameFile(info, here) {
			return true
		}
		if at == filepath.Dir(at) {
			return false
		}
		at = filepath.Dir(at)
	}
}

// count takes a file into account that is about to be read.
func (p *project) count(rel string, size int64) error {
	if p.read += size; size > p.limits.file || p.read > p.limits.total {
		return &Limit{"文件过大", rel}
	}
	return nil
}

func (p *project) close() { p.root.Close() }

// sub opens a folder that Lstat has just shown to be one.
func sub(d *os.Root, name string, info os.FileInfo) (*os.Root, error) {
	next, err := d.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if now, err := next.Stat("."); err != nil || !os.SameFile(info, now) {
		next.Close()
		return nil, ErrMoving
	}
	return next, nil
}

func names(d *os.Root, each func(string) error) error {
	f, err := d.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	for {
		list, err := f.Readdirnames(512)
		for _, name := range list {
			if err := each(name); err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

var errFound = errors.New("found")

// file opens one file by its path in the directory. The names have to be spelled
// as they are stored, or the same file would be known under two paths.
func (p *project) file(rel string) (*os.File, error) {
	if !iofs.ValidPath(rel) || rel == "." {
		return nil, invalid("file")
	}
	d := p.root
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		if hidden(part) {
			return nil, ErrHidden
		}
		err := names(d, func(name string) error {
			if name == part {
				return errFound
			}
			return nil
		})
		var info os.FileInfo
		if err == nil {
			err = ErrMissing
		} else if errors.Is(err, errFound) {
			info, err = d.Lstat(part)
		}
		var next *os.Root
		var f *os.File
		switch last := i == len(parts)-1; {
		case err != nil:
		case info.Mode()&os.ModeSymlink != 0:
			err = ErrLink
		case info.IsDir() && !last:
			next, err = sub(d, part, info)
		case !info.Mode().IsRegular() || !last:
			err = ErrSpecial
		default:
			f, err = openSame(d, part, info)
		}
		if d != p.root {
			d.Close()
		}
		if err != nil {
			return nil, plain(err)
		}
		if f != nil {
			return f, nil
		}
		d = next
	}
	return nil, ErrMissing
}

// plain drops the text of a system error, which names the path it came from.
func plain(err error) error {
	for _, known := range []error{ErrMissing, ErrLink, ErrSpecial, ErrMoving, ErrHidden} {
		if errors.Is(err, known) {
			return known
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return ErrMissing
	}
	return ErrDir
}

func openSame(d *os.Root, name string, info os.FileInfo) (*os.File, error) {
	f, err := d.OpenFile(name, openFlags, 0)
	if err != nil {
		return nil, err
	}
	if now, err := f.Stat(); err != nil || !now.Mode().IsRegular() || !os.SameFile(info, now) {
		f.Close()
		return nil, ErrMoving
	}
	return f, nil
}

// reading is what one pass over one open file shows.
type reading struct {
	bytes    int64
	modified time.Time
	sha256   string
	lines    int
	head     []byte
	whole    bool // head is all of the file
	steady   bool // size and time were the same after the last byte
}

func (x reading) same(y reading) bool {
	return x.steady && y.steady && x.bytes == y.bytes && x.modified.Equal(y.modified) && x.sha256 == y.sha256
}

func (x reading) binary() bool { return bytes.IndexByte(x.head, 0) >= 0 }

// digest reads a file to its end through one handle and looks at the handle
// again afterwards. It keeps the first bytes.
func digest(ctx context.Context, f *os.File, keep int) (reading, error) {
	before, err := f.Stat()
	if err != nil {
		return reading{}, err
	}
	x := reading{bytes: before.Size(), modified: before.ModTime().UTC()}
	sum, buffer := sha256.New(), make([]byte, 256<<10)
	var n int64
	var last byte
	// One byte more than expected is enough to see that the file grows.
	for r := io.LimitReader(f, before.Size()+1); ; {
		if err = ctx.Err(); err != nil {
			return x, err
		}
		k, err := r.Read(buffer)
		b := buffer[:k]
		sum.Write(b)
		x.lines += bytes.Count(b, []byte{'\n'})
		x.head = append(x.head, b[:min(k, keep-len(x.head))]...)
		if n += int64(k); k > 0 {
			last = b[k-1]
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return x, err
		}
	}
	if n > 0 && last != '\n' {
		x.lines++
	}
	after, err := f.Stat()
	if err != nil {
		return x, err
	}
	x.whole = int64(len(x.head)) == n
	x.sha256 = fmt.Sprintf("%x", sum.Sum(nil))
	x.steady = n == before.Size() && after.Size() == before.Size() && after.ModTime().Equal(before.ModTime())
	return x, nil
}

// Skipped is an entry that was not entered or read, and why.
type Skipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"` // hidden, symlink, special, unreadable or name
}

// walker visits the readable files of a directory once.
type walker struct {
	ctx     context.Context
	from    *project
	entries int
	skipped []Skipped
	closed  map[string]bool // what was skipped, by path
	folders map[string]bool
	double  int // files in which macOS keeps attributes on some volumes
	visit   func(d *os.Root, name, rel string, info os.FileInfo) error
}

func (p *project) walk(ctx context.Context, visit func(*os.Root, string, string, os.FileInfo) error) (*walker, error) {
	p.read = 0
	w := &walker{ctx: ctx, from: p, skipped: []Skipped{}, closed: map[string]bool{}, folders: map[string]bool{".": true}, visit: visit}
	err := w.folder(p.root, ".", 0)
	slices.SortFunc(w.skipped, func(a, b Skipped) int { return strings.Compare(a.Path, b.Path) })
	return w, err
}

func (w *walker) skip(rel, reason string) {
	w.skipped, w.closed[rel] = append(w.skipped, Skipped{rel, reason}), true
}

// shut reports a path at or below something that was skipped.
func (w *walker) shut(at string) bool {
	for ; at != "." && at != ".." && at != "/"; at = path.Dir(at) {
		if w.closed[at] || path.Base(at) != ".." && hidden(path.Base(at)) {
			return true
		}
	}
	return false
}

func (w *walker) folder(d *os.Root, at string, depth int) error {
	var list []string
	err := names(d, func(name string) error {
		if w.entries++; w.entries > w.from.limits.entries {
			return &Limit{"文件与文件夹过多", ""}
		}
		list = append(list, name)
		return nil
	})
	var limit *Limit
	if errors.As(err, &limit) {
		return err
	}
	if err != nil && depth == 0 {
		return ErrDir
	}
	if err != nil {
		w.skip(at, "unreadable")
		return nil
	}
	slices.Sort(list)
	for _, name := range list {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		if err := w.entry(d, name, path.Join(at, name), depth); err != nil {
			return err
		}
	}
	return nil
}

func (w *walker) entry(d *os.Root, name, rel string, depth int) error {
	if !utf8.ValidString(name) {
		w.skip(fmt.Sprintf("%+q", rel), "name")
		return nil
	}
	if hidden(name) {
		if info, err := d.Lstat(name); strings.HasPrefix(name, "._") && err == nil && info.Mode().IsRegular() {
			w.double++
			return nil
		}
		w.skip(rel, "hidden")
		return nil
	}
	info, err := d.Lstat(name)
	switch {
	case err != nil:
		w.skip(rel, "unreadable")
	case info.Mode()&os.ModeSymlink != 0:
		w.skip(rel, "symlink")
	case info.IsDir():
		if depth == w.from.limits.depth {
			return &Limit{"文件夹层数过多", rel}
		}
		next, err := sub(d, name, info)
		if err != nil {
			w.skip(rel, "unreadable")
			return nil
		}
		defer next.Close()
		w.folders[rel] = true
		return w.folder(next, rel, depth+1)
	case info.Mode().IsRegular():
		if err := w.from.count(rel, info.Size()); err != nil {
			return err
		}
		return w.visit(d, name, rel, info)
	default:
		w.skip(rel, "special")
	}
	return nil
}
