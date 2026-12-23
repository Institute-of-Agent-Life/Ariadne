package rawdata

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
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
	First        string            `json:"first"` // the capture that brought this version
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
	N           int        `json:"n"` // among the deletions of its batch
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

// These say where a line belongs. One that cannot be read is out of place, and
// then the digests tell that the file is damaged.
func captureAt(line []byte) position {
	var c Capture
	_ = fs.Decode(line, &c)
	return position{c.File, c.Line}
}

func textAt(line []byte) position {
	var t Text
	_ = fs.Decode(line, &t)
	return positionOf(t.First.ID)
}

func deletionAt(line []byte) position {
	var x Deletion
	_ = fs.Decode(line, &x)
	return position{x.N}
}

// positionOf reads the place in the id of a capture.
func positionOf(id string) (at position) {
	_, rest, _ := strings.Cut(id, ":")
	file, line, _ := strings.Cut(rest, ":")
	at[0], _ = strconv.Atoi(file)
	at[1], _ = strconv.Atoi(line)
	return at
}

// line reads the line that a reference names. Only when it is not there as the
// reference says, the whole file is read to tell damage from a wrong reference.
func (d shelf) line(ref refs.Ref) (line []byte, err error) {
	batch, rest, _ := strings.Cut(ref.ID, ":")
	b, err := d.published(batch)
	if err != nil {
		return nil, err
	}
	at, name, sha, of := positionOf(ref.ID), d.captures(batch), b.CapturesSHA256, captureAt
	id, version := captureID(batch, at[0], at[1]), 0
	switch ref.Kind {
	case "record":
		name, sha, of = d.texts(batch), b.TextsSHA256, textAt
	case "deletion":
		n, _ := strconv.Atoi(strings.TrimPrefix(rest, "d"))
		at, name, sha, of = position{n}, d.inferred(batch), b.InferredSHA256, deletionAt
		id = deletionID(batch, n)
	}
	if id != ref.ID {
		return nil, refs.ErrNotFound
	}
	if n := at[0]; ref.Kind == "deletion" && n >= 1 && n <= len(b.Deletions) {
		line, err = refs.Canonical(b.reported(n))
	} else {
		line, err = d.find(name, at, of)
	}
	if err != nil {
		return nil, err
	}
	if ref.Kind == "record" {
		var t Text
		_ = fs.Decode(line, &t)
		version = t.Version
	}
	if line != nil && version == ref.Version && fs.Hash(line) == ref.SHA256 {
		return line, nil
	}
	if err = d.intact(name, sha); err != nil {
		return nil, err
	}
	if line == nil || version != ref.Version {
		return nil, refs.ErrNotFound
	}
	return nil, refs.ErrDigest
}

// reported is number n of the deletions that the source told.
func (b *Batch) reported(n int) Deletion {
	x := b.Deletions[n-1]
	return Deletion{n, b.Source + ":" + x.ExternalID, x.EventAt, x.AvailableAt, b.ArrivedAt, false}
}

// deletions lists what the source reported and then what the snapshot shows.
func (d shelf) deletions(batch string, b Batch, each func(Deletion, []byte) error) error {
	for i := range b.Deletions {
		gone := b.reported(i + 1)
		line, err := refs.Canonical(gone)
		if err == nil {
			err = each(gone, line)
		}
		if err != nil {
			return err
		}
	}
	return decoded(d, d.inferred(batch), b.InferredSHA256, each)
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
	return r.disk.deletions(batch.ID, b, func(x Deletion, line []byte) error {
		return each(refs.Ref{Study: r.Study, Kind: "deletion", ID: deletionID(batch.ID, x.N), SHA256: fs.Hash(line)}, x)
	})
}

// Texts goes through the versions that a batch brought, in the order of the
// captures that brought them.
func (r *Reader) Texts(batch refs.Ref, each func(refs.Ref, Text) error) error {
	b, err := r.Batch(batch)
	if err != nil {
		return err
	}
	return decoded(r.disk, r.disk.texts(batch.ID), b.TextsSHA256, func(t Text, line []byte) error { return each(r.textRef(t, line), t) })
}

func (r *Reader) textRef(t Text, line []byte) refs.Ref {
	return refs.Ref{Study: r.Study, Kind: "record", ID: t.First.ID, Version: t.Version, SHA256: fs.Hash(line)}
}

func (r *Reader) Capture(ref refs.Ref) (Capture, error) { return load[Capture](r, "capture", ref) }

// Text returns the version that a capture shows, with the reference that names
// it. No digest of its line is known here, so that of the whole file counts.
func (r *Reader) Text(c Capture) (refs.Ref, Text, error) {
	batch, _, _ := strings.Cut(c.First, ":")
	b, err := r.disk.published(batch)
	if err != nil {
		return refs.Ref{}, Text{}, err
	}
	line, err := r.disk.find(r.disk.texts(batch), positionOf(c.First), textAt)
	if err == nil {
		err = r.disk.intact(r.disk.texts(batch), b.TextsSHA256)
	}
	if err != nil {
		return refs.Ref{}, Text{}, err
	}
	var t Text
	if line == nil {
		return refs.Ref{}, Text{}, refs.ErrDamaged
	}
	err = fs.Decode(line, &t)
	return r.textRef(t, line), t, err
}

// Row is the text that has versions. A table without one has the whole row.
func (r Roles) row(values map[string]string) (string, error) {
	if r.Text != "" {
		return values[r.Text], nil
	}
	b, err := refs.Canonical(values)
	return string(b), err
}

// version is what numbering has to know of a text: its number, its digest and
// the capture that brought it.
type version struct {
	sha           [sha256.Size]byte
	batch         string
	n, file, line int32
}

// numbering gives the texts of a batch their versions, which follow those of the
// published batches.
type numbering struct {
	*Reader
	batch    string
	versions map[string][]version // of every record
}

// numbered reads the versions that there are. Whatever is not part of a
// published batch is none.
func (r *Reader) numbered(batch string) (*numbering, error) {
	out := &numbering{r, batch, map[string][]version{}}
	list, err := r.Batches()
	if err != nil {
		return nil, err
	}
	for _, b := range list {
		err = r.Texts(b.Ref, func(_ refs.Ref, t Text) error {
			at := positionOf(t.First.ID)
			v := version{batch: b.Ref.ID, n: int32(t.Version), file: int32(at[0]), line: int32(at[1])}
			sha, err := hex.DecodeString(t.SHA256)
			copy(v.sha[:], sha)
			out.versions[t.Record] = append(out.versions[t.Record], v)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// add sets the version of a capture and writes its line, and that of a new text.
func (x *numbering) add(captures, texts *log, c *Capture, text string) error {
	sha, known := sha256.Sum256([]byte(text)), x.versions[c.Record]
	i := slices.IndexFunc(known, func(v version) bool { return v.sha == sha })
	fresh := i < 0
	if fresh {
		i = len(known)
		known = append(known, version{sha, x.batch, int32(i + 1), int32(c.File), int32(c.Line)})
		x.versions[c.Record] = known
	}
	v := known[i]
	c.Version, c.First = int(v.n), captureID(v.batch, int(v.file), int(v.line))
	line, err := captures.add(c)
	if err != nil || !fresh {
		return err
	}
	first := refs.Ref{Study: x.Study, Kind: "capture", ID: c.First, SHA256: fs.Hash(line)}
	_, err = texts.add(Text{c.Record, c.Version, text, hex.EncodeToString(sha[:]), first})
	return err
}
