package rawdata

import (
	"bytes"
	"errors"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Showing lists the captures that show a version of a text, in the order of the ids
// of their batches. It takes no lock, for a reader that may hold any of them.
//
// A batch that no longer has its captures shows none, whether they were erased or lost:
// the others can be used all the same, and if there are none the caller has nothing to
// go by and refuses. Who erased what is not known here.
func (s *Store) Showing(version refs.Ref) ([]refs.Ref, error) {
	if version.Kind != "record" {
		return nil, refs.ErrKind
	}
	if !fs.ID(version.Study.ID) {
		return nil, refs.ErrInvalid
	}
	d, out := s.shelf(version.Study), []refs.Ref{}
	if err := d.told(version); errors.Is(err, refs.ErrNotFound) {
		return out, nil
	} else if err != nil {
		return nil, err
	}
	list, err := s.confirmed(version.Study)
	if err != nil {
		return nil, err
	}
	first, err := refs.Canonical(version.ID)
	if err != nil {
		return nil, err
	}
	first = append([]byte(`"first":`), first...)
	for _, id := range list {
		b, err := d.published(id)
		if err != nil {
			return nil, err
		}
		if _, err = d.root.Lstat(d.captures(id)); errors.Is(err, os.ErrNotExist) {
			continue
		}
		err = d.lines(d.captures(id), b.CapturesSHA256, func(line []byte) error {
			if !bytes.Contains(line, first) { // to decode every line takes much longer
				return nil
			}
			var c Capture
			err := fs.Decode(line, &c)
			if err == nil && c.First == version.ID && c.Version == version.Version {
				out = append(out, refs.Ref{Study: version.Study, Kind: "capture", ID: captureID(id, c.File, c.Line), SHA256: fs.Hash(line)})
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// told compares a version with the text that it names. Where the texts of its batch are
// gone, there is nothing to compare it with. That lets nothing through: each capture has
// a permission of its own, whatever digest was asked for, and the text cannot be read.
func (d shelf) told(version refs.Ref) error {
	batch, _, _ := strings.Cut(version.ID, ":")
	if _, err := d.published(batch); err != nil {
		return err
	}
	if _, err := d.root.Lstat(d.texts(batch)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	_, err := d.line(version)
	return err
}

// confirmed lists the batches that are part of the records, without a lock. One that
// is still being published is not.
func (s *Store) confirmed(study refs.Study) ([]string, error) {
	dir := path.Join("raw", study.Dir(), "batches")
	list, err := fs.Names(s.Journal.Root, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	half, err := s.Journal.Unpublished(study)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, name := range list {
		if id, ok := strings.CutSuffix(name, ".json"); ok && batchID.MatchString(id) && !half[path.Join(dir, name)] {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out, nil
}
