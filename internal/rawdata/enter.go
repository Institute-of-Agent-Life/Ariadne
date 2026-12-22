package rawdata

import (
	"io"
	"path"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// FieldsRequest confirms how the columns of a batch are to be read. FailedRows
// repeats the number of rows that could not be read, so nobody loses them
// without knowing.
type FieldsRequest struct {
	RequestID   string `json:"request_id"`
	Batch       string `json:"batch"`
	BaseVersion int    `json:"base_version"`
	FailedRows  int    `json:"failed_rows"`
	Reading
}

type Confirmed struct {
	Batch  refs.Object `json:"batch"`
	Fields refs.Object `json:"schema"`
}

// Confirm stores a reading of the columns. The first one makes the batch part of
// the records. Later ones stand beside it and change no record, so they keep the
// columns that make one.
func (s *Store) Confirm(study refs.Study, by refs.Actor, q FieldsRequest) (Confirmed, error) {
	res, err := s.write(study, by, q.RequestID, "raw_schema", q, func(r *Reader, tx *refs.Tx) error {
		x, err := r.imported(q.Batch)
		if err != nil {
			return err
		}
		report, err := r.Parse(q.Batch)
		if err != nil {
			return err
		}
		for _, f := range report.Files {
			if f.Problem != "" {
				return refuse("file:" + f.Problem)
			}
		}
		if q.FailedRows != report.failed() {
			return refuse("failed_rows_unconfirmed")
		}
		read, err := q.compile(report.Files[0].Header)
		if err != nil {
			return err
		}
		out := Schema{Schema: "ariadne.rawschema/v1", Reading: q.Reading, Failed: q.FailedRows, Missing: map[string]map[Missing]int{}}
		_, old, err := r.latestFields(q.Batch)
		switch {
		case isMissing(err):
			b, err := r.enter(q.Batch, x, read, &out)
			if err != nil {
				return err
			}
			if _, err = tx.Put("batch", q.Batch, 0, b); err != nil {
				return err
			}
		case err != nil:
			return err
		case old.Roles.ID != q.Roles.ID || old.Roles.Text != q.Roles.Text || !sameIDs(old.Reading, q.Reading):
			return refuse("record_columns_fixed")
		default:
			o, err := r.Version("batch", q.Batch, 0)
			if err != nil {
				return err
			}
			if err = r.Captures(o.Ref, func(_ refs.Ref, c Capture) error { out.tally(read, &c); return nil }); err != nil {
				return err
			}
		}
		_, err = tx.Put("schema", q.Batch, q.BaseVersion, out)
		return err
	})
	if err != nil {
		return Confirmed{}, err
	}
	out := Confirmed{Fields: res.Outputs[len(res.Outputs)-1]}
	err = s.Read(study, func(r *Reader) (err error) { out.Batch, err = r.Version("batch", q.Batch, 0); return err })
	return out, err
}

// sameIDs says that both readings find an identifier in the same cells.
func sameIDs(a, b Reading) bool {
	x, y := a.Columns[a.Roles.ID].MissingCodes, b.Columns[b.Roles.ID].MissingCodes
	for code := range x {
		if _, ok := y[code]; !ok {
			return false
		}
	}
	return len(x) == len(y)
}

func (s *Schema) tally(read readers, c *Capture) {
	for column := range s.Columns {
		if kind := read.cell(c, column).Missing; kind != "" {
			if s.Missing[column] == nil {
				s.Missing[column] = map[Missing]int{}
			}
			s.Missing[column][kind]++
		}
	}
}

// latestFields reads the newest reading of a batch.
func (r *Reader) latestFields(batch string) (refs.Ref, Schema, error) {
	o, err := r.Latest("schema", batch)
	if err != nil {
		return refs.Ref{}, Schema{}, err
	}
	s, err := refs.Read[Schema](o)
	return o.Ref, s, err
}

// enter turns the rows of an import into captures and record versions. All its
// files are durable before the batch that names them is committed.
func (r *Reader) enter(id string, x Import, read readers, s *Schema) (Batch, error) {
	out := Batch{Import: x}
	out.Schema = "ariadne.rawbatch/v1"
	texts := &numbering{Reader: r, batch: id, published: map[string]bool{}, texts: map[string][]string{}}
	seen, nameless := map[string]bool{}, false
	var err error
	out.CapturesSHA256, err = r.disk.create(r.disk.captures(id), func(w io.Writer) error {
		lines := &log{w: w}
		return r.rows(x, func(file int, header []string, cells row) error {
			c := Capture{File: file, Line: cells.line, Values: map[string]string{}, CapturedAt: x.CollectedAt, AvailableAt: x.CollectedAt, ArrivedAt: x.ArrivedAt}
			for i, name := range header {
				c.Values[name] = cells.cells[i]
			}
			key := read.cell(&c, s.Roles.ID)
			if c.Record = x.Source + ":" + key.Raw; key.Missing != "" || keyless(key.Raw) {
				c.Record, c.NoReliableID, nameless = "tmp:"+captureID(id, file, cells.line), true, true
			}
			seen[c.Record] = true
			s.tally(read, &c)
			text, err := s.Roles.row(c.Values)
			if err != nil {
				return err
			}
			if err = texts.add(lines, &c, text); err == nil && lines.n == 1 {
				r.store.point("first-record")
			}
			return err
		})
	})
	if err == nil {
		err = r.disk.place(texts.files...)
	}
	if err != nil {
		return out, err
	}
	r.store.point("captured")
	gone := []string{}
	if !nameless { // a row without a name could be any record that seems to be gone
		if gone, err = r.gone(id, x, seen); err != nil {
			return out, err
		}
	}
	inferred := r.disk.batch(id, "deletions_inferred.jsonl")
	out.InferredSHA256, err = r.disk.create(inferred, func(w io.Writer) error {
		lines := &log{w: w}
		for _, record := range gone {
			if _, err := lines.add(Deletion{record, nil, x.CollectedAt, x.ArrivedAt, true}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	written := []string{r.disk.captures(id), inferred}
	if len(seen) > 0 {
		written = append(written, path.Join("records", r.disk.dir, "any"))
	}
	err = r.disk.settle(written...)
	r.store.point("entered")
	return out, err
}

// rows goes through the rows of an import that could be read.
func (r *Reader) rows(x Import, each func(file int, header []string, cells row) error) error {
	most := r.store.bounds()
	for i, f := range x.Files {
		err := r.disk.open(r.disk.raw(f.SHA256), f.SHA256, func(in io.Reader) error {
			_, err := most.sheet(in, f.Name, func(header []string, cells row) error {
				if cells.broken {
					return nil
				}
				return each(i, header, cells)
			})
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// gone lists the records of the batch before that this one shows to be deleted.
// It has to be a later full snapshot, and what the record belongs to has to be
// complete in both.
func (r *Reader) gone(id string, x Import, seen map[string]bool) ([]string, error) {
	out := []string{}
	if x.Mode != FullSnapshot || x.Previous == nil {
		return out, nil
	}
	before, err := r.Batch(*x.Previous)
	if err != nil {
		return nil, err
	}
	if !x.CollectedAt.After(before.CollectedAt) {
		return out, nil
	}
	for _, d := range x.Deletions {
		seen[x.Source+":"+d.ExternalID] = true // the source said so itself
	}
	now, err := r.Coverage(id)
	if err != nil {
		return nil, err
	}
	was, err := r.Coverage(x.Previous.ID)
	if err != nil {
		return nil, err
	}
	_, s, err := r.latestFields(x.Previous.ID)
	if err != nil {
		return nil, err
	}
	read, err := s.compile(columnNames(s))
	if err != nil {
		return nil, err
	}
	err = r.Captures(*x.Previous, func(_ refs.Ref, c Capture) error {
		if seen[c.Record] || c.NoReliableID {
			return nil
		}
		if i := targetOf(was, read, s.Roles, &c); i >= 0 && complete(was[i], now) {
			seen[c.Record] = true
			out = append(out, c.Record)
		}
		return nil
	})
	return lookalikes(out, seen), err
}

// lookalikes drops the records whose key only looks different now, for instance
// without its leading zeros. The core cannot tell whether they are gone.
func lookalikes(gone []string, seen map[string]bool) []string {
	keys, missing := map[string]bool{}, map[string]bool{}
	for _, record := range gone {
		missing[record] = true
		keys[foldRecord(record)] = false
	}
	for record := range seen {
		if f := foldRecord(record); !missing[record] {
			if _, ok := keys[f]; ok {
				keys[f] = true
			}
		}
	}
	return slices.DeleteFunc(gone, func(record string) bool { return keys[foldRecord(record)] })
}

func foldRecord(record string) string {
	source, key, _ := strings.Cut(record, ":")
	return source + ":" + fold(key)
}

// complete says whether both collections of a target were complete, and the
// later one looked at least where the earlier one did.
func complete(was Coverage, now []Coverage) bool {
	if was.Status != Complete {
		return false
	}
	for _, t := range now {
		if t.Product == was.Product && t.AppVersion == was.AppVersion && t.Window.covers(*was.Window) {
			return t.Status == Complete
		}
	}
	return false
}
