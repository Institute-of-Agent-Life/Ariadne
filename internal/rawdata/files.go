package rawdata

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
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
func (d shelf) dataset(id, file string) string {
	return path.Join("datasets", d.dir, id, file)
}

func fsync(root *os.Root, name string) error {
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	return errors.Join(syscall.Fsync(int(f.Fd())), f.Close())
}

func draft(name string) string { return path.Join(path.Dir(name), ".tmp-"+path.Base(name)) }

// draft writes a file under a name that nothing reads and returns its digest.
func (d shelf) draft(name string, fill func(io.Writer) error) (string, error) {
	tmp := draft(name)
	if err := d.root.MkdirAll(path.Dir(name), 0700); err != nil {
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
	if err = errors.Join(err, f.Close()); err != nil {
		return "", errors.Join(err, d.root.Remove(tmp))
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// place gives drafts their names once their data is with the drive. The caller
// holds the lock and refers to the files only afterwards, so what they replace
// is what an interrupted attempt left. Going through all files in each step
// takes a fraction of the time of finishing one after the other.
func (d shelf) place(names ...string) error {
	for _, name := range names {
		if err := fsync(d.root, draft(name)); err != nil {
			return err
		}
	}
	for _, name := range names {
		if err := d.root.Rename(draft(name), name); err != nil {
			return err
		}
	}
	for _, name := range names {
		if err := fsync(d.root, path.Dir(name)); err != nil {
			return err
		}
	}
	return nil
}

func (d shelf) create(name string, fill func(io.Writer) error) (string, error) {
	sha, err := d.draft(name, fill)
	if err != nil {
		return "", err
	}
	return sha, d.place(name)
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

// open reads a stored file and compares its digest at the end. What was read
// before counts only when read returns no error.
func (d shelf) open(name, sha string, read func(io.Reader) error) error {
	f, err := d.root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return refs.ErrDamaged // only called for what a stored object names
	}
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
