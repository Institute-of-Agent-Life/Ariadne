package rawdata

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Capture is one row of one batch, as it was collected. When its event took
// place is not here, because that depends on how a schema reads the column.
type Capture struct {
	Record       string            `json:"record"`
	NoReliableID bool              `json:"no_reliable_id"`
	Version      int               `json:"version"`
	File         int               `json:"file"`
	Line         int               `json:"line"`
	Values       map[string]string `json:"values"`
	CapturedAt   time.Time         `json:"captured_at"`
	AvailableAt  time.Time         `json:"available_at"`
	ArrivedAt    time.Time         `json:"arrived_at"`
}

func captureID(batch string, file, line int) string {
	return fmt.Sprintf("%s:%d:%d", batch, file, line)
}

// Text is one version of the text of a record. First is the capture that
// brought it into the records.
type Text struct {
	Record  string   `json:"record"`
	Version int      `json:"version"`
	Text    string   `json:"text"`
	SHA256  string   `json:"sha256"`
	First   refs.Ref `json:"first"`
}

// Deletion says that the source no longer has a record. An inferred one follows
// from a full snapshot, which does not tell when it happened.
type Deletion struct {
	Record      string     `json:"record"`
	EventAt     *time.Time `json:"event_at"`
	AvailableAt time.Time  `json:"available_at"`
	ArrivedAt   time.Time  `json:"arrived_at"`
	Inferred    bool       `json:"inferred"`
}

func deletionID(batch string, n int) string { return fmt.Sprintf("%s:d%d", batch, n) }

// keyless says that an identifier has nothing that can be seen.
func keyless(id string) bool { return fold(id) == "" }

var batchID = regexp.MustCompile(`^[0-9a-f]{16}$`)

// folder of a record. Its name can have any character, and two names that
// differ only in case are two records.
func (d shelf) record(name string) string { return "r-" + fs.Hash([]byte(name))[:40] }
func (d shelf) version(id string, n int) string {
	return path.Join("records", d.dir, id, "v"+strconv.Itoa(n)+".json")
}

func (d shelf) readVersion(id string, n int) (Text, []byte, error) {
	var out Text
	f, err := d.root.Open(d.version(id, n))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil, refs.ErrNotFound
	}
	if err != nil {
		return out, nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err == nil {
		err = fs.Decode(b, &out)
	}
	return out, b, err
}

var recordID = regexp.MustCompile(`^r-[0-9a-f]{40}$`)

// versionFile reads a record version by the id of its reference. A file whose
// batch was never published is what an interrupted attempt left.
func (d shelf) versionFile(id string, n int) ([]byte, error) {
	if !recordID.MatchString(id) || n < 1 {
		return nil, refs.ErrNotFound
	}
	v, b, err := d.readVersion(id, n)
	if err != nil {
		return nil, err
	}
	batch, _, _ := strings.Cut(v.First.ID, ":")
	if _, err = d.published(batch); err != nil {
		return nil, err
	}
	return b, nil
}

func (d shelf) captureLine(id string) ([]byte, error) {
	batch, place, _ := strings.Cut(id, ":")
	b, err := d.published(batch)
	if err != nil {
		return nil, err
	}
	var out []byte
	err = decoded(d, d.captures(batch), b.CapturesSHA256, func(c Capture, line []byte) error {
		if place == fmt.Sprintf("%d:%d", c.File, c.Line) {
			out = bytes.Clone(line)
		}
		return nil
	})
	return found(out, err)
}

func (d shelf) deletionLine(id string) ([]byte, error) {
	batch, place, _ := strings.Cut(id, ":")
	b, err := d.published(batch)
	if err != nil {
		return nil, err
	}
	var out []byte
	err = d.deletions(batch, b, func(n int, _ Deletion, line []byte) error {
		if place == "d"+strconv.Itoa(n) {
			out = bytes.Clone(line)
		}
		return nil
	})
	return found(out, err)
}

func found(line []byte, err error) ([]byte, error) {
	if err == nil && line == nil {
		err = refs.ErrNotFound
	}
	return line, err
}

// deletions lists what the source reported and then what the snapshot shows.
func (d shelf) deletions(batch string, b Batch, each func(int, Deletion, []byte) error) error {
	n := 0
	for _, x := range b.Deletions {
		n++
		gone := Deletion{b.Source + ":" + x.ExternalID, x.EventAt, x.AvailableAt, b.ArrivedAt, false}
		line, err := refs.Canonical(gone)
		if err == nil {
			err = each(n, gone, line)
		}
		if err != nil {
			return err
		}
	}
	return decoded(d, d.batch(batch, "deletions_inferred.jsonl"), b.InferredSHA256, func(x Deletion, line []byte) error {
		n++
		return each(n, x, line)
	})
}

// Captures goes through the rows of a batch in their order.
func (r *Reader) Captures(batch refs.Ref, each func(refs.Ref, Capture) error) error {
	b, err := r.Batch(batch)
	if err != nil {
		return err
	}
	return decoded(r.disk, r.disk.captures(batch.ID), b.CapturesSHA256, func(c Capture, line []byte) error {
		return each(refs.Ref{Study: r.Study, Kind: "capture", ID: captureID(batch.ID, c.File, c.Line), SHA256: fs.Hash(line)}, c)
	})
}

// Deletions goes through the deletions that a batch reports or shows.
func (r *Reader) Deletions(batch refs.Ref, each func(refs.Ref, Deletion) error) error {
	b, err := r.Batch(batch)
	if err != nil {
		return err
	}
	return r.disk.deletions(batch.ID, b, func(n int, x Deletion, line []byte) error {
		return each(refs.Ref{Study: r.Study, Kind: "deletion", ID: deletionID(batch.ID, n), SHA256: fs.Hash(line)}, x)
	})
}

// Text returns one version of a record with the reference that names it.
func (r *Reader) Text(record string, version int) (refs.Ref, Text, error) {
	ref := refs.Ref{Study: r.Study, Kind: "record", ID: r.disk.record(record), Version: version}
	b, err := r.disk.versionFile(ref.ID, version)
	if err != nil {
		return refs.Ref{}, Text{}, err
	}
	ref.SHA256 = fs.Hash(b)
	var out Text
	return ref, out, fs.Decode(b, &out)
}

// Row is the text that has versions. A table without one has the whole row.
func (r Roles) row(values map[string]string) (string, error) {
	if r.Text != "" {
		return values[r.Text], nil
	}
	b, err := refs.Canonical(values)
	return string(b), err
}

// numbering gives the texts of a batch their versions. Files of an attempt that
// was interrupted are no versions, so counting goes by what is published and by
// what this attempt adds.
type numbering struct {
	*Reader
	batch     string
	published map[string]bool
	texts     map[string][]string // digests of all versions, once this attempt added one
	files     []string
}

// versions returns the digests of the texts that a record had so far.
func (x *numbering) versions(id string) ([]string, error) {
	if list, ok := x.texts[id]; ok {
		return list, nil
	}
	list := []string{}
	for {
		v, _, err := x.disk.readVersion(id, len(list)+1)
		if isMissing(err) {
			return list, nil
		}
		if err != nil {
			return nil, err
		}
		if ok, err := x.known(v.First); !ok || err != nil {
			return list, err
		}
		list = append(list, v.SHA256)
	}
}

func (x *numbering) known(first refs.Ref) (bool, error) {
	batch, _, _ := strings.Cut(first.ID, ":")
	ok, seen := x.published[batch]
	if !seen {
		_, err := x.disk.published(batch)
		if err != nil && !isMissing(err) {
			return false, err // or a version that counts would be replaced
		}
		ok = err == nil
		x.published[batch] = ok
	}
	return ok, nil
}

// add sets the version of a capture, writes its line and drafts a new text.
func (x *numbering) add(out *log, c *Capture, text string) error {
	id, sha := x.disk.record(c.Record), fs.Hash([]byte(text))
	list, err := x.versions(id)
	if err != nil {
		return err
	}
	i := slices.Index(list, sha)
	if c.Version = i + 1; i < 0 {
		c.Version = len(list) + 1
	}
	line, err := out.add(c)
	if err != nil || i >= 0 {
		return err
	}
	first := refs.Ref{Study: x.Study, Kind: "capture", ID: captureID(x.batch, c.File, c.Line), SHA256: fs.Hash(line)}
	b, err := json.Marshal(Text{c.Record, c.Version, text, sha, first})
	if err != nil {
		return err
	}
	x.texts[id] = append(list, sha)
	x.files = append(x.files, x.disk.version(id, c.Version))
	_, err = x.disk.draft(x.files[len(x.files)-1], func(w io.Writer) error { _, err := w.Write(b); return err })
	return err
}
