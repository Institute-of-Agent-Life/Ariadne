// Package origins tells what a thing was taken from, by the records that the other
// packages keep. It takes no lock and changes nothing, so it can be asked while any
// lock is held.
package origins

import (
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/access"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/measure"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Store answers for one workspace and one folder of runs.
type Store struct {
	Runs string // the folder
	Raw  *rawdata.Store
	// Measures knows the tables that were made of comments. Without it nobody can tell
	// whether an input is one, so no run with an input has a known origin.
	Measures Measures
	// Erased says what is on record about a run of which files were erased.
	Erased func(run string) (access.Finding, error)

	// What a round has read, nil outside of one.
	given  map[refs.Study][]measure.Table
	stored map[refs.Study]record
	proved map[string]bool // the files that agree with the record
}

var _ access.Origins = (*Store)(nil)

// Under is that of access.Origins.
func (s *Store) Under(t access.Target) ([]refs.Ref, error) {
	if s.given == nil {
		s = s.round()
	}
	switch {
	case t.Passage != nil:
		return s.passage(*t.Passage, t.Source)
	case t.Source != nil:
		return s.source(*t.Source)
	case t.Capture != nil:
		of, _, err := s.capture(*t.Capture)
		return of, err
	case t.Dataset != nil:
		return s.dataset(*t.Dataset, t.Item)
	}
	return nil, refs.ErrKind
}

func (s *Store) source(ref refs.Ref) ([]refs.Ref, error) {
	x, err := load[library.Source](s, ref, "source")
	if err != nil {
		return nil, err
	}
	return []refs.Ref{ref, access.File(ref.Study, x.File.SHA256)}, nil
}

func (s *Store) passage(ref refs.Ref, of *refs.Ref) ([]refs.Ref, error) {
	x, err := load[library.Passage](s, ref, "passage")
	if err != nil {
		return nil, err
	}
	if of != nil && (x.Source.Study != of.Study || x.Source.ID != of.ID) {
		return nil, refs.ErrNotFound
	}
	return s.source(x.Source)
}

// capture also gives the batch, without which nobody can tell whether a dataset has
// the capture.
func (s *Store) capture(ref refs.Ref) ([]refs.Ref, refs.Ref, error) {
	o, err := s.Raw.Resolve(ref)
	if err != nil {
		return nil, refs.Ref{}, err
	}
	c, err := refs.Read[rawdata.Capture](o)
	if err != nil {
		return nil, refs.Ref{}, err
	}
	id, _, _ := strings.Cut(ref.ID, ":")
	batch, b, err := s.batch(ref.Study, id)
	if err != nil {
		return nil, refs.Ref{}, err
	}
	if c.File < 0 || c.File >= len(b.Files) {
		return nil, refs.Ref{}, refs.ErrDamaged
	}
	return []refs.Ref{batch, access.File(ref.Study, b.Files[c.File].SHA256)}, batch, nil
}

// dataset lists the batches of a dataset and of its joins, or the origin of one item.
// That is where the capture itself is from, which holds whether or not the dataset kept
// it. Whoever reads the dataset compares its items.
func (s *Store) dataset(ref refs.Ref, item *refs.Ref) ([]refs.Ref, error) {
	x, err := load[rawdata.Dataset](s, ref, "dataset")
	if err != nil {
		return nil, err
	}
	batches := slices.Clone(x.Batches)
	for _, r := range x.Joins {
		j, err := load[rawdata.Join](s, r, "join")
		if err != nil {
			return nil, err
		}
		batches = append(batches, j.Left.Ref, j.Right.Ref)
	}
	if item != nil {
		of, batch, err := s.capture(*item)
		if err == nil && !slices.Contains(batches, batch) {
			err = refs.ErrNotFound
		}
		return of, err
	}
	out := []refs.Ref{}
	for _, r := range batches {
		if slices.Contains(out, r) {
			continue
		}
		b, err := load[rawdata.Batch](s, r, "batch")
		if err != nil {
			return nil, err
		}
		out = append(out, r)
		for _, f := range b.Files {
			out = append(out, access.File(r.Study, f.SHA256))
		}
	}
	return out, nil
}

// Contents is that of access.Origins. The records that it goes by are never erased.
func (s *Store) Contents(ref refs.Ref) ([]string, error) {
	if s.given == nil {
		s = s.round()
	}
	switch ref.Kind {
	case "source":
		return s.originals(ref)
	case "batch":
		if ref.Version != 0 { // it has none
			return nil, refs.ErrInvalid
		}
		now, b, err := s.batch(ref.Study, ref.ID)
		if err == nil && ref.SHA256 != "" && ref.SHA256 != now.SHA256 {
			err = refs.ErrDigest
		}
		if err != nil {
			return nil, err
		}
		out := []string{b.CapturesSHA256, b.TextsSHA256}
		if b.InferredSHA256 != fs.Hash(nil) {
			out = append(out, b.InferredSHA256)
		}
		for _, f := range b.Files {
			out = append(out, f.SHA256)
		}
		return out, nil
	case "run":
		x, r, err := s.archived(ref.ID)
		if err != nil {
			return nil, err
		}
		if r != nil {
			r.Close()
		}
		if ref.SHA256 != "" && ref.SHA256 != x.SHA256 {
			return nil, refs.ErrDigest
		}
		out := []string{}
		for _, f := range x.Outputs {
			if !strings.HasPrefix(f.Path, "logs/probe.") { // every run on one computer has the same
				out = append(out, f.SHA256)
			}
		}
		return out, nil
	}
	return nil, refs.ErrKind
}

// originals are the files of all versions of a source that are there as a whole. The one
// that the reference names has to be among them, and so has each that the journal knows.
// Of a source from before the journal, a later one that is lost cannot be told from one
// that never was. A digest without a version says of nothing what it is of.
func (s *Store) originals(ref refs.Ref) ([]string, error) {
	if !plain(ref) || ref.Version < 1 && ref.SHA256 != "" {
		return nil, refs.ErrInvalid
	}
	list, err := fs.Names(s.Raw.Journal.Root, path.Dir(name(ref)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, refs.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	out, last := []string{}, 0
	for _, name := range list {
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "v"), ".json"))
		if err == nil {
			last = max(last, n)
		}
	}
	past, err := s.recorded(ref.Study)
	if err != nil {
		return nil, err
	}
	half, err := s.Raw.Journal.Unpublished(ref.Study)
	if err != nil {
		return nil, err
	}
	for n := range past.versions[key(ref)] {
		last = max(last, n)
	}
	for n := range max(last, ref.Version) {
		at := ref
		at.Version = n + 1
		if half[name(at)] && at.Version != ref.Version {
			continue
		}
		b, err := s.read(at)
		if errors.Is(err, refs.ErrNotFound) {
			err = fmt.Errorf("%w：%s 第 %d 版", refs.ErrDamaged, ref.ID, at.Version)
		}
		if err == nil {
			err = s.agrees(at, fs.Hash(b))
		}
		if err != nil {
			return nil, err
		}
		if at.Version == ref.Version && ref.SHA256 != "" && fs.Hash(b) != ref.SHA256 {
			return nil, refs.ErrDigest
		}
		x, err := refs.Read[library.Source](refs.Object{Content: b})
		if err != nil {
			return nil, err
		}
		out = append(out, x.File.SHA256)
	}
	if len(out) == 0 {
		return nil, refs.ErrNotFound
	}
	return out, nil
}

// record is what the journal says was stored of the batches and the sources of a study,
// by the object and the version.
type record struct {
	versions map[string]map[int]string
	damaged  bool // there can be more
}

func key(ref refs.Ref) string { return ref.Kind + " " + ref.ID }

func (s *Store) recorded(study refs.Study) (record, error) {
	if x, ok := s.stored[study]; ok {
		return x, nil
	}
	list, err := s.Raw.Journal.Published(study)
	x := record{map[string]map[int]string{}, errors.Is(err, refs.ErrDamaged)}
	if err != nil && !x.damaged {
		return x, err
	}
	for _, r := range list {
		if r.Kind != "batch" && r.Kind != "source" {
			continue
		}
		if x.versions[key(r)] == nil {
			x.versions[key(r)] = map[int]string{}
		}
		x.versions[key(r)][r.Version] = r.SHA256
	}
	s.stored[study] = x
	return x, nil
}

// agrees compares what was read of a batch or a source with the journal. One that is
// older than the first that the journal knows of it is from before the journal.
func (s *Store) agrees(ref refs.Ref, sha256 string) error {
	if s.proved[name(ref)+sha256] {
		return nil
	}
	_, old := s.stored[ref.Study]
	x, err := s.recorded(ref.Study)
	if err == nil && old && x.versions[key(ref)][ref.Version] != sha256 { // it can be newer than what was read
		delete(s.stored, ref.Study)
		x, err = s.recorded(ref.Study)
	}
	if err != nil {
		return err
	}
	want, known := x.versions[key(ref)][ref.Version]
	for n := range x.versions[key(ref)] {
		known = known || n < ref.Version
	}
	if want != sha256 && (known || x.damaged) {
		return fmt.Errorf("%w：%s 与写入记录不符", refs.ErrDamaged, ref.ID)
	}
	s.proved[name(ref)+sha256] = true
	return nil
}

// Captures is that of access.Origins.
func (s *Store) Captures(version refs.Ref) ([]refs.Ref, error) { return s.Raw.Showing(version) }

// batch reads a batch that nothing names with its digest.
func (s *Store) batch(study refs.Study, id string) (refs.Ref, rawdata.Batch, error) {
	ref := refs.Ref{Study: study, Kind: "batch", ID: id}
	b, err := s.read(ref)
	if err != nil {
		return ref, rawdata.Batch{}, err
	}
	ref.SHA256 = fs.Hash(b)
	if err = s.agrees(ref, ref.SHA256); err != nil {
		return ref, rawdata.Batch{}, err
	}
	x, err := refs.Read[rawdata.Batch](refs.Object{Content: b})
	return ref, x, err
}

func load[T any](s *Store, ref refs.Ref, kind string) (T, error) {
	var none T
	if ref.Kind != kind {
		return none, refs.ErrKind
	}
	b, err := s.read(ref)
	if err != nil {
		return none, err
	}
	if fs.Hash(b) != ref.SHA256 {
		return none, refs.ErrDigest
	}
	return refs.Read[T](refs.Object{Content: b})
}

// read gives a stored object unless the change that it belongs to is still being
// published. A version never changes, so this needs no lock.
func (s *Store) read(ref refs.Ref) ([]byte, error) {
	if !plain(ref) {
		return nil, refs.ErrInvalid
	}
	b, err := s.Raw.Journal.Root.ReadFile(name(ref))
	if errors.Is(err, os.ErrNotExist) {
		return nil, refs.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	half, err := s.Raw.Journal.Unpublished(ref.Study)
	if err == nil && half[name(ref)] {
		err = refs.ErrNotFound
	}
	return b, err
}

func plain(ref refs.Ref) bool { return fs.ID(ref.Study.ID) && fs.ID(ref.ID) }

// name is where the journal keeps an object of one of these kinds.
func name(ref refs.Ref) string {
	study := ref.Study.Dir()
	version := "v" + strconv.Itoa(ref.Version) + ".json"
	switch ref.Kind {
	case "batch":
		return path.Join("raw", study, "batches", ref.ID+".json")
	case "dataset":
		return path.Join("datasets", study, ref.ID+".json")
	case "join":
		return path.Join("joins", study, ref.ID, version)
	}
	return path.Join("library", study, ref.Kind+"s", ref.ID, version)
}
