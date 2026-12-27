package measure

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Table is a file that was made here for runs to read, by its digest. Of is the
// measurement or the check that it was made of.
type Table struct {
	SHA256 string
	Of     refs.Ref
	As     Form
}

// Form is what a file is.
type Form string

const (
	CSV    Form = "csv"
	Note   Form = "note"
	Bare   Form = "bare" // the numbers without the version. Another file can have the same
	Before Form = "before"
	After  Form = "after"
)

// Unread names what cannot be read of the records in which the tables of a study are
// listed. Line is 0 if nobody can tell which it is.
type Unread struct {
	Study refs.Study
	What  string
	Line  int
	why   error
}

func (e *Unread) Error() string {
	at := ""
	if e.Line > 0 {
		at = fmt.Sprintf("第 %d 条", e.Line)
	}
	return fmt.Sprintf("%v：%s 的%s%s", e.why, e.Study.Dir(), e.What, at)
}

func (e *Unread) Unwrap() error { return e.why }

// Studies lists the studies that have measured anything. It takes no lock.
func (s *Store) Studies() ([]refs.Study, error) { return s.studies() }

// Tables lists the exports of a study with their notes, and both files of each leak
// check. It takes no lock, so it can be asked while any is held. With an error it gives
// what it could read. While a change of these records is under way it says only that,
// because then they look damaged.
func (s *Store) Tables(study refs.Study) ([]Table, error) {
	if !fs.ID(study.ID) {
		return nil, refs.ErrInvalid
	}
	d, out := disk{s.Journal.Root, study}, []Table{}
	exports, err := d.exports()
	for _, x := range exports {
		out = append(out, Table{x.CSVSHA256, x.Measurement, CSV}, Table{x.NoteSHA256, x.Measurement, Note}, Table{x.BareSHA256, x.Measurement, Bare})
	}
	listed, bad := d.listed()
	err = errors.Join(err, bad)
	for _, x := range listed {
		if x.Ref.Kind != "leakcheck" {
			continue
		}
		c, bad := d.check(x.Ref)
		if err = errors.Join(err, bad); bad == nil {
			out = append(out, Table{c.BeforeSHA256, x.Ref, Before}, Table{c.AfterSHA256, x.Ref, After})
		}
	}
	half, bad := s.Journal.Unpublished(study)
	err = errors.Join(err, bad)
	for file := range half {
		if top, _, _ := strings.Cut(file, "/"); one(top, "measure-logs", "measure-exports", "measure-log-ends", "leakchecks") {
			return out, refs.ErrBusy
		}
	}
	return out, err
}

// Mention looks for a file in those records of a study that do not hold together, and
// says where it is named. If none of them names it, it is nil. The exports count as a
// whole, because only their end proves any line. Each leak check counts by itself. It
// goes by the bytes, because nothing else is left of a damaged line. That they have the
// same bare numbers says nothing, as in Tables. What cannot be read at all names
// nothing. It takes no lock.
func (s *Store) Mention(study refs.Study, sha256 string) error {
	if !fs.ID(study.ID) || !digests(sha256) {
		return refs.ErrInvalid
	}
	bare := regexp.MustCompile(`"bare_sha256":\s*"` + sha256 + `"`)
	names := func(b []byte) bool { return bytes.Contains(bare.ReplaceAll(b, nil), []byte(sha256)) }
	d := disk{s.Journal.Root, study}
	if _, err := d.exports(); err != nil {
		b, _ := d.root.ReadFile(path.Join(logs["measure_export"][0], study.Dir(), logs["measure_export"][1]))
		line := 0
		for text := range bytes.Lines(b) {
			if line++; names(text) {
				return &Unread{study, "测量导出记录", line, refs.ErrDamaged}
			}
		}
	}
	sound := map[string]bool{}
	listed, _ := d.listed()
	for _, x := range listed {
		if _, err := d.check(x.Ref); x.Ref.Kind == "leakcheck" && err == nil {
			sound[x.Ref.ID+".json"] = true
		}
	}
	dir := path.Join("leakchecks", study.Dir())
	list, _ := fs.Names(d.root, dir)
	for _, name := range list {
		if b, _ := d.root.ReadFile(path.Join(dir, name)); !sound[name] && names(b) {
			return &Unread{study, "泄题检查 " + strings.TrimSuffix(name, ".json"), 0, refs.ErrDamaged}
		}
	}
	return nil
}

func (d disk) exports() ([]Export, error) {
	return entries(d, "measure_export", "测量导出记录", func(x *Export, line int) bool {
		return x.Seq == line && d.owns(x.Measurement, "measurement") && digests(x.CSVSHA256, x.NoteSHA256, x.BareSHA256)
	})
}

func (d disk) listed() ([]Listed, error) {
	return entries(d, "measure_log", "测量清单", func(x *Listed, line int) bool { return x.Seq == line && d.owns(x.Ref, x.Ref.Kind) })
}

// entries reads the only log of a kind, and names the first line that is not as it was
// written. Then it gives those before it.
func entries[T any](d disk, kind, what string, sound func(x *T, line int) bool) ([]T, error) {
	unread := func(line int, why error) error { return &Unread{d.study, what, line, why} }
	end, err := d.end(kind)
	if err != nil {
		return nil, unread(0, err)
	}
	all, more, err := d.lines(kind)
	if err != nil {
		return nil, unread(0, err)
	}
	out := []T{}
	for i := range all {
		x, err := decode[T](all[i : i+1])
		if err != nil || !sound(&x[0], i+1) {
			return out, unread(i+1, refs.ErrDamaged)
		}
		out = append(out, x[0])
	}
	switch {
	case more:
		return out, unread(len(all)+1, refs.ErrDamaged)
	case end == nil && len(all) == 0:
		return out, nil
	case end != nil && end.Seq > len(all):
		return out, unread(len(all)+1, refs.ErrDamaged)
	case end == nil || *end != endOf(all):
		return out, unread(0, refs.ErrDamaged)
	}
	return out, nil
}

func (d disk) owns(ref refs.Ref, kind string) bool {
	return ref.Study == d.study && ref.Kind == kind && fs.ID(ref.ID)
}

// check reads a leak check that is on record.
func (d disk) check(ref refs.Ref) (x LeakCheck, err error) {
	b, err := d.stored(ref, path.Join("leakchecks", d.study.Dir(), ref.ID+".json"))
	if err == nil {
		x, err = refs.Read[LeakCheck](refs.Object{Content: b})
	}
	if err == nil && !digests(x.BeforeSHA256, x.AfterSHA256) {
		err = refs.ErrDamaged
	}
	if err != nil {
		err = &Unread{d.study, "泄题检查 " + ref.ID, 0, err}
	}
	return x, err
}

// stored reads what something else names, so that it is gone is damage.
func (d disk) stored(ref refs.Ref, file string) ([]byte, error) {
	b, err := d.root.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, refs.ErrDamaged
	}
	if err == nil && fs.Hash(b) != ref.SHA256 {
		err = refs.ErrDigest
	}
	return b, err
}

func digests(list ...string) bool {
	return !slices.ContainsFunc(list, func(s string) bool { return len(s) != 64 || strings.Trim(s, "0123456789abcdef") != "" })
}

// Datasets lists what a measurement or a leak check was made from. It takes no lock.
func (s *Store) Datasets(of refs.Ref) ([]refs.Ref, error) {
	if !fs.ID(of.Study.ID) || !fs.ID(of.ID) {
		return nil, refs.ErrInvalid
	}
	d := disk{s.Journal.Root, of.Study}
	switch of.Kind {
	case "measurement":
		x, err := load[Measurement](d, "measurement", of)
		if err != nil {
			return nil, err
		}
		return []refs.Ref{x.Dataset}, nil
	case "leakcheck":
		x, err := d.check(of)
		if err != nil {
			return nil, err
		}
		train := x.Train
		if train.Kind == "coding_set" {
			if !fs.ID(train.ID) || train.Study != d.study {
				return nil, refs.ErrDamaged
			}
			b, err := d.stored(train, path.Join("coding", d.study.Dir(), "sets", train.ID, fmt.Sprintf("v%d.json", train.Version)))
			if err != nil {
				return nil, err
			}
			set, err := refs.Read[coding.Set](refs.Object{Content: b})
			if err != nil {
				return nil, err
			}
			train = set.Dataset
		}
		out := []refs.Ref{x.Prediction.Dataset, x.Target.Dataset, train}
		for _, f := range x.Features {
			out = append(out, f.Dataset)
		}
		return out, nil
	}
	return nil, refs.ErrKind
}
