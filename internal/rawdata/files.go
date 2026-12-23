package rawdata

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"strconv"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// shelf holds the files of a study that are too large for an intent.
type shelf struct {
	root *os.Root
	dir  string // of the study, in every folder
}

func (s *Store) shelf(study refs.Study) shelf { return shelf{s.Journal.Root, study.Dir()} }

func (d shelf) raw(sha string) string { return path.Join("raw", d.dir, "files", sha) }
func (d shelf) batch(id, file string) string {
	return path.Join("raw", d.dir, "batches", id, file)
}
func (d shelf) captures(batch string) string { return path.Join("captures", d.dir, batch+".jsonl") }
func (d shelf) texts(batch string) string    { return path.Join("records", d.dir, batch+".jsonl") }
func (d shelf) inferred(batch string) string { return d.batch(batch, "deletions_inferred.jsonl") }

// parts lists every file that an import needs, and those that it needs too once
// it is a batch.
func (d shelf) parts(id string, x Import, confirmed bool) []string {
	out := []string{d.batch(id, "parse.json"), d.batch(id, "findings.jsonl"), d.batch(id, "coverage.json")}
	for _, f := range x.Files {
		out = append(out, d.raw(f.SHA256))
	}
	if confirmed {
		out = append(out, d.captures(id), d.texts(id), d.inferred(id))
	}
	return out
}

func (d shelf) dataset(id, file string) string {
	return path.Join("datasets", d.dir, id, file)
}

// version is the start of the names of the files of one version of an object.
func (d shelf) version(kind, id string, n int) string {
	return path.Join(kind+"s", d.dir, id, "v"+strconv.Itoa(n))
}

func fsync(root *os.Root, dir string) error {
	f, err := root.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(syscall.Fsync(int(f.Fd())), f.Close())
}

// create writes a file that appears all at once and returns its digest. The
// caller holds the lock and names the file only afterwards, so what it replaces
// is what an interrupted attempt left.
func (d shelf) create(name string, fill func(io.Writer) error) (string, error) {
	dir := path.Dir(name)
	tmp := path.Join(dir, ".tmp-"+path.Base(name))
	if err := d.root.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	if err := d.root.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	f, err := d.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0400)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	w := bufio.NewWriter(io.MultiWriter(f, sum))
	if err = fill(w); err == nil {
		err = w.Flush()
	}
	if err == nil {
		err = syscall.Fsync(int(f.Fd()))
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return "", errors.Join(err, d.root.Remove(tmp))
	}
	if err = d.root.Rename(tmp, name); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), fsync(d.root, dir)
}

// settle makes everything that create wrote durable. The new entries of the
// folders above are part of that. The last call flushes the drive for all.
func (d shelf) settle(files ...string) error {
	seen := map[string]bool{}
	for _, name := range files {
		for dir := path.Dir(name); !seen[dir]; dir = path.Dir(dir) {
			seen[dir] = true
			if err := fsync(d.root, dir); err != nil {
				return err
			}
		}
	}
	return fs.Sync(d.root, ".")
}

func (d shelf) file(name string) (*os.File, error) {
	f, err := d.root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, refs.ErrDamaged // only called for what a stored object names
	}
	return f, err
}

// open reads a stored file and compares its digest at the end. What was read
// before counts only when read returns no error.
func (d shelf) open(name, sha string, read func(io.Reader) error) error {
	f, err := d.file(name)
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	in := io.TeeReader(f, sum)
	if err = read(in); err != nil {
		return err
	}
	if _, err = io.Copy(io.Discard, in); err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != sha {
		return refs.ErrDamaged
	}
	return nil
}

// lines reads a stored log line by line. The line is only valid during each.
func (d shelf) lines(name, sha string, each func([]byte) error) error {
	return d.open(name, sha, func(in io.Reader) error {
		b := bufio.NewReaderSize(in, 1<<16)
		var long []byte
		for {
			line, err := b.ReadSlice('\n')
			switch {
			case errors.Is(err, bufio.ErrBufferFull):
				long = append(long, line...)
				continue
			case err == io.EOF && len(line)+len(long) == 0:
				return nil
			case err == io.EOF:
				return refs.ErrDamaged
			case err != nil:
				return err
			}
			if len(long) > 0 {
				long = append(long, line...)
				line = long
			}
			if err = each(line[:len(line)-1]); err != nil {
				return err
			}
			long = long[:0]
		}
	})
}

// position is where a line of a log belongs. The lines are in this order.
type position [2]int

// find looks for one line of a log without reading all of it. It returns nothing
// for a line that is missing, and in a damaged log it can miss one. Only the
// digest of the line or of the log tells whether to believe what it says.
func (d shelf) find(name string, want position, of func([]byte) position) ([]byte, error) {
	f, err := d.file(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	in := bufio.NewReader(f)
	next := func() ([]byte, error) {
		line, err := in.ReadBytes('\n')
		if err == io.EOF {
			return nil, nil
		}
		return line, err
	}
	// The line starts at lo or later, and before hi. A line starts at lo.
	for lo, hi := int64(0), size; lo < hi; {
		mid := lo + (hi-lo)/2
		start := mid
		if mid == lo {
			in.Reset(io.NewSectionReader(f, lo, size-lo))
		} else {
			in.Reset(io.NewSectionReader(f, mid-1, size-mid+1))
			rest, err := next()
			if rest == nil {
				return nil, err
			}
			if start = mid - 1 + int64(len(rest)); start >= hi {
				hi = mid
				continue
			}
		}
		line, err := next()
		if line == nil {
			return nil, err
		}
		at := of(line[:len(line)-1])
		switch slices.Compare(at[:], want[:]) {
		case 0:
			return line[:len(line)-1], nil
		case -1:
			lo = start + int64(len(line))
		default:
			hi = mid
		}
	}
	return nil, nil
}

// intact compares the digest of a whole file.
func (d shelf) intact(name, sha string) error {
	return d.open(name, sha, func(io.Reader) error { return nil })
}

// decoded reads a log whose lines all have one type.
func decoded[T any](d shelf, name, sha string, each func(T, []byte) error) error {
	return d.lines(name, sha, func(line []byte) error {
		var x T
		if err := fs.Decode(line, &x); err != nil {
			return err
		}
		return each(x, line)
	})
}

func (d shelf) load(name, sha string, out any) error {
	return d.open(name, sha, func(in io.Reader) error {
		b, err := io.ReadAll(in)
		if err != nil {
			return err
		}
		return fs.Decode(b, out)
	})
}

// log writes JSON texts, one a line.
type log struct {
	w io.Writer
	n int
}

func (l *log) add(v any) ([]byte, error) {
	b, err := refs.Canonical(v)
	if err != nil {
		return nil, err
	}
	l.n++
	_, err = l.w.Write(append(b, '\n'))
	return b, err
}
