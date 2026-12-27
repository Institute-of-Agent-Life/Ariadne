package measure

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Nobody reads a log of measurements without its end: a line that is missing would
// be a use that nobody hears of.
const logEndKind = "measure_log_end"

// Listed is a line of the log of all that this package has stored in a study.
type Listed struct {
	Seq int      `json:"seq"`
	Ref refs.Ref `json:"ref"`
}

// logEnd says what a log had come to with its last line. It is stored apart from the
// log and by the same change, since a log that has lost its last lines still looks
// whole.
type logEnd struct {
	Seq    int    `json:"seq"`
	SHA256 string `json:"sha256"` // of all lines
}

func endOf(lines []json.RawMessage) logEnd {
	list := [][]byte{}
	for _, l := range lines {
		list = append(list, l)
	}
	return logEnd{len(list), hash(bytes.Join(list, []byte("\n")))}
}

func logName(kind, id string) string {
	if id == refs.Sole {
		return kind // the only log of its kind
	}
	return id
}

// whole reads a log with the version of its end, and refuses one that is not as it
// was written.
func whole(v *refs.View, kind, id string) ([]json.RawMessage, int, error) {
	lines, err := v.Lines(kind, id)
	if err != nil {
		return nil, 0, err
	}
	o, err := v.Latest(logEndKind, logName(kind, id))
	if isMissing(err) && len(lines) == 0 {
		return nil, 0, nil
	}
	if isMissing(err) {
		return nil, 0, refs.ErrDamaged
	}
	if err != nil {
		return nil, 0, err
	}
	if end, err := refs.Read[logEnd](o); err != nil || end != endOf(lines) {
		return nil, 0, refs.ErrDamaged
	}
	return lines, o.Ref.Version, nil
}

// add writes the next line of a log, with how the log ends then. A new end does not
// make good what was lost before.
func add(tx *refs.Tx, kind, id string, line func(seq int) any) error {
	_, base, err := whole(&tx.View, kind, id)
	if err != nil {
		return err
	}
	if _, err = tx.Append(kind, id, line); err != nil {
		return err
	}
	lines, err := tx.Lines(kind, id)
	if err != nil {
		return err
	}
	_, err = tx.Put(logEndKind, logName(kind, id), base, endOf(lines))
	return err
}

// intact refuses an object of which the last version is not the last on the list. If
// the file is gone the one before would count as the last, and if the line is gone
// nobody would hear of that version again.
func (r *Reader) intact(kind, id string) error {
	all, err := readLines[Listed](r, "measure_log", refs.Sole)
	if err != nil {
		return err
	}
	o, err := r.Latest(kind, id)
	_, err = refs.Held(func(yield func(refs.Ref) bool) {
		for _, x := range all {
			if !yield(x.Ref) {
				return
			}
		}
	}, kind, id, refs.Last, o, err)
	if isMissing(err) {
		return nil
	}
	return err
}

// Resolve tells what was never there from what is gone.
func (r *Reader) Resolve(ref refs.Ref) (refs.Object, error) {
	o, err := r.Reader.Resolve(ref)
	if isMissing(err) && one(ref.Kind, "coding", "denominator", "undetermined_policy", "measurement", "leakcheck", "upgrade") {
		all, damaged := readLines[Listed](r, "measure_log", refs.Sole)
		return o, gone(all, damaged, ref)
	}
	return o, err
}

func gone(all []Listed, err error, ref refs.Ref) error {
	if err == nil && !slices.ContainsFunc(all, func(x Listed) bool { return x.Ref == ref }) {
		return refs.ErrNotFound
	}
	return refs.ErrDamaged
}

func readLines[T any](r *Reader, kind, id string) ([]T, error) {
	all, _, err := whole(r.View, kind, id)
	if err != nil {
		return nil, err
	}
	return decode[T](all)
}

// decode reads what it can. With an error some lines are not among it. A member that
// is not there would count as nothing at all, so each has to be there.
func decode[T any](all []json.RawMessage) (out []T, err error) {
	for _, b := range all {
		var x T
		bad := fs.Decode(b, &x)
		if again, _ := refs.Canonical(x); bad != nil || !bytes.Equal(again, b) {
			err = refs.ErrDamaged
			continue
		}
		out = append(out, x)
	}
	return out, err
}

// disk reads the published measurements for packages that ask while they hold the
// lock of the study and have no view to pass on. Every file is published as a
// whole and never changes.
type disk struct {
	root  *os.Root
	study refs.Study
}

var tops = map[string]string{"measurement": "measures", "coding": "codings"}

func (d disk) Resolve(ref refs.Ref) (refs.Object, error) {
	if tops[ref.Kind] == "" {
		return refs.Object{}, refs.ErrKind
	}
	if ref.Study != d.study {
		return refs.Object{}, refs.ErrStudy
	}
	if !fs.ID(ref.ID) || ref.Version < 1 {
		return refs.Object{}, refs.ErrNotFound
	}
	b, err := d.version(path.Join(tops[ref.Kind], d.study.Dir(), ref.ID), ref.Version)
	if errors.Is(err, os.ErrNotExist) {
		all, damaged := logged[Listed](d, "measure_log")
		err = gone(all, damaged, ref)
	}
	if err == nil && fs.Hash(b) != ref.SHA256 {
		err = refs.ErrDigest
	}
	return refs.Object{Ref: ref, Content: b}, err
}

func (d disk) version(dir string, n int) ([]byte, error) {
	return d.root.ReadFile(path.Join(dir, "v"+strconv.Itoa(n)+".json"))
}

// end is how a log ended after the last change of it, or nil if there was none.
func (d disk) end(kind string) (*logEnd, error) {
	dir := path.Join("measure-log-ends", d.study.Dir(), kind)
	names, err := fs.Names(d.root, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	last := 0
	for _, name := range names {
		if n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "v"), ".json")); err == nil {
			last = max(last, n)
		}
	}
	if err != nil || last == 0 {
		return nil, err
	}
	b, err := d.version(dir, last)
	if err != nil {
		return nil, err
	}
	out, err := refs.Read[logEnd](refs.Object{Content: b})
	return &out, err
}

// logs are the places of those that somebody reads without a view.
var logs = map[string][2]string{"measure_log": {"measure-logs", "measures.jsonl"}, "measure_export": {"measure-exports", "exports.jsonl"}}

// lines gives the whole lines of a log, and whether there is part of one after them.
func (d disk) lines(kind string) (all []json.RawMessage, more bool, err error) {
	b, err := d.root.ReadFile(path.Join(logs[kind][0], d.study.Dir(), logs[kind][1]))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	all = []json.RawMessage{}
	for line := range bytes.Lines(b) {
		if line, ok := bytes.CutSuffix(line, []byte("\n")); ok { // or it is still being written
			all = append(all, line)
		} else {
			more = true
		}
	}
	return all, more, nil
}

// logged reads the only log of a kind. A damaged one still gives the lines that can be
// read. Where nobody holds the lock, one that is just being written looks damaged too:
// it cannot be told from one that has lost its end.
func logged[T any](d disk, kind string) ([]T, error) {
	end, err := d.end(kind)
	if err != nil {
		return nil, err
	}
	all, _, err := d.lines(kind)
	if err != nil {
		return nil, err
	}
	out, err := decode[T](all)
	if end == nil && len(all) > 0 || end != nil && *end != endOf(all) {
		err = refs.ErrDamaged
	}
	return out, err
}

// studies lists those that have measured anything, by whatever is left of it.
func (s *Store) studies() ([]refs.Study, error) {
	out := []refs.Study{}
	for _, kind := range []string{"measurement", "measure_log", logEndKind, "measure_export", "leakcheck"} {
		list, err := s.Journal.Studies(kind)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	slices.SortFunc(out, refs.Study.Compare)
	return slices.Compact(out), nil
}
