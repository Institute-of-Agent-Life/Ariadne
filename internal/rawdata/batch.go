package rawdata

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Period is a half-open range of time as somebody at TZ sees it.
type Period struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	TZ    string    `json:"tz"`
}

func (p *Period) check(field string) error {
	if _, err := zone(p.TZ); err != nil || !p.Start.Before(p.End) {
		return invalid(field)
	}
	p.Start, p.End = p.Start.UTC(), p.End.UTC()
	return nil
}

func (p Period) covers(q Period) bool { return !p.Start.After(q.Start) && !p.End.Before(q.End) }
func (p Period) has(t time.Time) bool { return !t.Before(p.Start) && t.Before(p.End) }

// Modes of a collection. Only a full snapshot can show that something is gone.
const (
	FullSnapshot = "full_snapshot"
	Partial      = "partial"
	Incremental  = "incremental"
)

// File is an original as it was imported, under its name without any folder.
type File struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
	Rows   int    `json:"rows"`
}

// Removal is a deletion that the source itself reported.
type Removal struct {
	ExternalID  string     `json:"external_id"`
	EventAt     *time.Time `json:"event_at"`
	AvailableAt time.Time  `json:"available_at"`
}

// Origin says where a batch comes from. Source, CollectedAt and Window name one
// act of collecting.
type Origin struct {
	Source      string    `json:"source"`
	CollectedAt time.Time `json:"collected_at"`
	Window      Period    `json:"window"`
	Mode        string    `json:"mode"`
	Deletions   []Removal `json:"deletions"`
	AllowedUses []string  `json:"allowed_uses"`
	Previous    *refs.Ref `json:"previous"`
	Corrects    *refs.Ref `json:"corrects"`
}

// Import is a batch whose columns nobody has confirmed yet. No record comes
// from it.
type Import struct {
	Schema string `json:"schema"`
	Origin
	Files          []File    `json:"files"`
	ArrivedAt      time.Time `json:"arrived_at"`
	Arrival        int       `json:"arrival"` // among the imports of the study, which can share an instant
	CoverageSHA256 string    `json:"coverage_sha256"`
	ParseSHA256    string    `json:"parse_sha256"`
}

// Batch is an import that is part of the records.
type Batch struct {
	Import
	CapturesSHA256 string `json:"captures_sha256"`
	TextsSHA256    string `json:"texts_sha256"`
	// InferredSHA256 covers the deletions that a full snapshot shows.
	InferredSHA256 string `json:"deletions_inferred_sha256"`
}

// Upload is a file outside the workspace. Open is called twice.
type Upload struct {
	Name string
	Open func() (io.ReadCloser, error)
}

type ImportRequest struct {
	RequestID string `json:"request_id"`
	Origin
	Targets []Target `json:"targets"`
}

// Twin says that a file has the same content as one that arrived before.
type Twin struct {
	File  string `json:"file"`
	Batch string `json:"batch"`
}

type Imported struct {
	Batch  string      `json:"batch"`
	Object refs.Object `json:"object"`
	// Existing says that this collection was imported before, by another request.
	Existing bool   `json:"existing"`
	Same     []Twin `json:"same_content"`
}

// BatchConflict refuses a second account of one act of collecting. The
// researcher can import a correction that names the first.
type BatchConflict struct {
	Batch       string   `json:"batch"`
	Differences []string `json:"differences"`
}

func (e *BatchConflict) Error() string {
	return "同一次采集已有不同内容的批次 " + e.Batch + "，差异：" + strings.Join(e.Differences, "、")
}
func (e *BatchConflict) Is(target error) bool { return target == refs.ErrConflict }

// quiet hides what the system says about a file outside the workspace.
type quiet struct{ io.Reader }

func (q quiet) Read(b []byte) (int, error) {
	n, err := q.Reader.Read(b)
	if err != nil && err != io.EOF {
		err = ErrUnreadable
	}
	return n, err
}

func (u Upload) read(fn func(io.Reader) error) error {
	f, err := u.Open()
	if err != nil {
		return ErrUnreadable
	}
	defer f.Close()
	return fn(quiet{f})
}

// base drops the folders of a name, whichever system wrote them.
func base(name string) (string, error) {
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	if blank(name) || name == "." || name == ".." || len(name) > 255 || strings.ContainsFunc(name, unicode.IsControl) {
		return "", invalid("files.name")
	}
	return name, nil
}

// measure reads an upload once within the limits, before anything is stored.
func (m *limits) measure(u Upload) (File, error) {
	out := File{Name: u.Name}
	err := u.read(func(in io.Reader) error {
		sum := sha256.New()
		in = io.TeeReader(io.LimitReader(in, m.file+1), sum)
		all := &counted{Reader: in}
		s, err := m.sheet(all, u.Name, func([]string, row) error { return nil })
		if err == nil {
			_, err = io.Copy(io.Discard, all)
		}
		if err == nil && all.n > m.file {
			err = ErrTooLarge
		}
		out.SHA256, out.Bytes, out.Rows = hex.EncodeToString(sum.Sum(nil)), all.n, s.Rows
		return err
	})
	return out, err
}

type counted struct {
	io.Reader
	n int64
}

func (c *counted) Read(b []byte) (int, error) {
	n, err := c.Reader.Read(b)
	c.n += int64(n)
	return n, err
}

func (o *Origin) check(now time.Time) error {
	switch {
	case blank(o.Source), strings.ContainsFunc(o.Source, func(r rune) bool { return r == ':' || unicode.IsControl(r) }), o.Source == "tmp", len(o.Source) > 200:
		return invalid("source") // it ends at the colon in the name of a record
	case !one(o.Mode, FullSnapshot, Partial, Incremental):
		return invalid("mode")
	case o.CollectedAt.IsZero() || o.CollectedAt.After(now):
		return invalid("collected_at")
	}
	if err := o.Window.check("window"); err != nil {
		return err
	}
	o.CollectedAt = o.CollectedAt.UTC()
	o.AllowedUses = append([]string{}, o.AllowedUses...)
	o.Deletions = append([]Removal{}, o.Deletions...)
	for i := range o.Deletions {
		d := &o.Deletions[i]
		if keyless(d.ExternalID) || d.AvailableAt.IsZero() || d.AvailableAt.After(now) || d.EventAt != nil && d.EventAt.After(d.AvailableAt) {
			return invalid("deletions")
		}
		if d.AvailableAt = d.AvailableAt.UTC(); d.EventAt != nil {
			d.EventAt = new(d.EventAt.UTC())
		}
	}
	return nil
}

var errExists = errors.New("the collection is there already")

// Import stores a batch of files and reports on them. The same collection comes
// back as it is, and a different account of it is a conflict.
func (s *Store) Import(study refs.Study, by refs.Actor, q ImportRequest, uploads []Upload) (Imported, error) {
	now, most := s.now(), s.bounds()
	if err := q.check(now); err != nil {
		return Imported{}, err
	}
	targets, err := covered(q.Targets, q.Window)
	if err != nil {
		return Imported{}, err
	}
	if len(uploads) == 0 {
		return Imported{}, invalid("files")
	}
	if len(uploads) > most.files {
		return Imported{}, ErrTooLarge
	}
	files := make([]File, len(uploads))
	for i := range uploads {
		if uploads[i].Name, err = base(uploads[i].Name); err != nil {
			return Imported{}, err
		}
		if files[i], err = most.measure(uploads[i]); err != nil {
			return Imported{}, err
		}
	}
	x := Import{Schema: "ariadne.rawimport/v1", Origin: q.Origin, Files: files, ArrivedAt: now}
	sha, err := refs.Digest([]any{study, x.Source, x.CollectedAt, x.Window, x.Files, x.Corrects})
	if err != nil {
		return Imported{}, err
	}
	out := Imported{Batch: sha[:16]}
	r, err := s.write(study, by, q.RequestID, "raw_import", []any{x.Origin, x.Files, q.Targets}, func(r *Reader, tx *refs.Tx) error {
		if err := r.origins(x); err != nil {
			return err
		}
		if err := r.imports(func(_ refs.Object, y Import) error { x.Arrival = max(x.Arrival, y.Arrival); return nil }); err != nil {
			return err
		}
		x.Arrival++
		old, err := r.before(x, targets)
		if err != nil {
			return err
		}
		if old != nil {
			out.Batch, out.Object, out.Existing = old.Ref.ID, *old, true
			return errExists
		}
		if err = r.keep(uploads, x.Files); err != nil {
			return err
		}
		if err = r.describe(out.Batch, &x, targets); err != nil {
			return err
		}
		s.point("reported")
		_, err = tx.Put("import", out.Batch, 0, x)
		return err
	})
	if err != nil && !errors.Is(err, errExists) {
		return Imported{}, err
	}
	if err == nil {
		out.Object = r.Outputs[0]
	}
	err = s.Read(study, func(r *Reader) (err error) { out.Same, err = r.twins(out.Batch); return err })
	return out, err
}

// origins checks the batches that an import names.
func (r *Reader) origins(x Import) error {
	if x.Previous != nil {
		if b, err := r.Batch(*x.Previous); err != nil {
			return err
		} else if b.Source != x.Source {
			return invalid("previous")
		}
	}
	if x.Corrects != nil {
		old, err := r.account(*x.Corrects)
		if err != nil {
			return err
		}
		_, err = r.Version("batch", x.Corrects.ID, 0)
		if err != nil && !isMissing(err) {
			return err
		}
		if !old.sameCollection(x) || (err == nil) != (x.Corrects.Kind == "batch") {
			return invalid("corrects")
		}
	}
	return nil
}

// account reads what a correction names: a batch, or an import that never became
// one.
func (r *Reader) account(ref refs.Ref) (Import, error) {
	if ref.Kind == "batch" {
		b, err := r.Batch(ref)
		return b.Import, err
	}
	return load[Import](r, "import", ref)
}

// accounts lists an import and all that it corrects, back to the first account
// of that act of collecting. The references have digests, so the list ends.
func (r *Reader) accounts(id string) ([]string, error) {
	out := []string{id}
	x, err := r.imported(id)
	for err == nil && x.Corrects != nil {
		out = append(out, x.Corrects.ID)
		x, err = r.account(*x.Corrects)
	}
	return out, err
}

// root is the first account of an act of collecting, which all others lead to.
func (r *Reader) root(id string) (string, error) {
	list, err := r.accounts(id)
	return list[len(list)-1], err
}

// apart refuses batches of which two are accounts of one act of collecting.
func (r *Reader) apart(batches []string) error {
	first := map[string]bool{}
	for _, id := range batches {
		root, err := r.root(id)
		if err != nil {
			return err
		}
		if first[root] {
			return refuse("batch_and_correction:" + id)
		}
		first[root] = true
	}
	return nil
}

// corrected finds the last correction of an import.
func (r *Reader) corrected(id string) (by string, err error) {
	last := 0
	err = r.imports(func(o refs.Object, x Import) error {
		list, err := r.accounts(o.Ref.ID)
		if x.Arrival > last && slices.Contains(list[1:], id) {
			by, last = o.Ref.ID, x.Arrival
		}
		return err
	})
	return by, err
}

func (x Import) sameCollection(y Import) bool {
	return x.Source == y.Source && x.CollectedAt.Equal(y.CollectedAt) && x.Window == y.Window
}

// before finds the import of the same collection that corrects the same batch.
func (r *Reader) before(x Import, targets []Coverage) (*refs.Object, error) {
	var out *refs.Object
	err := r.imports(func(o refs.Object, old Import) error {
		if !old.sameCollection(x) || !sameRef(old.Corrects, x.Corrects) {
			return nil
		}
		was, err := r.Coverage(o.Ref.ID)
		if err != nil {
			return err
		}
		p, err := r.Parse(o.Ref.ID)
		if err != nil {
			return err
		}
		differ := &BatchConflict{Batch: o.Ref.ID, Differences: []string{}}
		for _, d := range []struct {
			field    string
			old, now any
		}{
			{"files", old.Files, x.Files}, {"mode", old.Mode, x.Mode}, {"deletions", old.Deletions, x.Deletions},
			{"allowed_uses", old.AllowedUses, x.AllowedUses}, {"previous", old.Previous, x.Previous}, {"targets", was, unread(targets, p.failed())},
		} {
			a, err := refs.Digest(d.old)
			if err != nil {
				return err
			}
			b, err := refs.Digest(d.now)
			if err != nil {
				return err
			}
			if a != b {
				differ.Differences = append(differ.Differences, d.field)
			}
		}
		if len(differ.Differences) > 0 {
			return differ
		}
		out = &o
		return nil
	})
	return out, err
}

func sameRef(a, b *refs.Ref) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

func (r *Reader) imports(each func(refs.Object, Import) error) error {
	ids, err := r.IDs("import")
	if err != nil {
		return err
	}
	for _, id := range ids {
		o, err := r.Version("import", id, 0)
		if err != nil {
			return err
		}
		x, err := refs.Read[Import](o)
		if err == nil {
			err = each(o, x)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *Reader) imported(batch string) (Import, error) {
	o, err := r.Version("import", batch, 0)
	if err != nil {
		return Import{}, err
	}
	return refs.Read[Import](o)
}

// keep copies the uploads. They were measured before, so a file that is another
// one now is refused.
func (r *Reader) keep(uploads []Upload, files []File) error {
	names := []string{}
	for i, u := range uploads {
		name := r.disk.raw(files[i].SHA256)
		if _, err := r.disk.root.Lstat(name); err == nil {
			continue
		}
		err := u.read(func(in io.Reader) error {
			// The digest is compared before the file gets its name.
			_, err := r.disk.create(name, func(w io.Writer) error {
				sum := sha256.New()
				_, err := io.Copy(io.MultiWriter(w, sum), io.LimitReader(in, files[i].Bytes+1))
				if err == nil && hex.EncodeToString(sum.Sum(nil)) != files[i].SHA256 {
					err = fmt.Errorf("%w：%s", ErrChanged, files[i].Name)
				}
				return err
			})
			return err
		})
		if err != nil {
			return err
		}
		names = append(names, name)
	}
	r.store.point("files")
	return r.disk.settle(names...)
}

// ErrChanged refuses a file that changed while it was imported.
var ErrChanged = errors.New("文件在导入时发生变化")

// describe writes what is known about a batch beside it.
func (r *Reader) describe(batch string, x *Import, targets []Coverage) error {
	report, sha, err := r.parse(batch, x.Files)
	if err != nil {
		return err
	}
	x.ParseSHA256 = sha
	name := r.disk.batch(batch, "coverage.json")
	x.CoverageSHA256, err = r.disk.create(name, func(w io.Writer) error {
		_, err := (&log{w: w}).add(unread(targets, report.failed()))
		return err
	})
	if err != nil {
		return err
	}
	return r.disk.settle(name)
}

// twins finds the files that an earlier batch had already.
func (r *Reader) twins(batch string) ([]Twin, error) {
	mine, err := r.imported(batch)
	if err != nil {
		return nil, err
	}
	out := []Twin{}
	err = r.imports(func(o refs.Object, x Import) error {
		if o.Ref.ID == batch || x.Arrival > mine.Arrival {
			return nil
		}
		for _, f := range mine.Files {
			if slices.ContainsFunc(x.Files, func(g File) bool { return g.SHA256 == f.SHA256 }) {
				out = append(out, Twin{f.Name, o.Ref.ID})
			}
		}
		return nil
	})
	return out, err
}

// Page is a page that the collector did not get, and why.
type Page struct {
	Page   int    `json:"page"`
	Reason string `json:"reason"`
}

// Target is what the collector says about one product, version and window. A
// response that reports success says nothing about how much of it arrived.
type Target struct {
	Product       string  `json:"product"`
	AppVersion    string  `json:"app_version"`
	Window        *Period `json:"window"` // that of the batch when nil
	ExpectedPages *int    `json:"expected_pages"`
	ReceivedPages []int   `json:"received_pages"`
	Truncated     bool    `json:"truncated"`
	Failures      []Page  `json:"failures"`
}

// States of a target.
const (
	Complete = "complete"
	Failed   = "failed"
)

// Coverage is a target with what the core makes of it.
type Coverage struct {
	Target
	Duplicates   []int  `json:"duplicates"`
	MissingPages []int  `json:"missing_pages"`
	UnreadRows   int    `json:"unread_rows"`
	Status       string `json:"status"`
}

const mostPages = 1_000_000

func covered(list []Target, window Period) ([]Coverage, error) {
	out, seen := []Coverage{}, map[string]bool{}
	for _, t := range list {
		if t.Window == nil {
			t.Window = &window
		}
		w := *t.Window
		if err := w.check("targets.window"); err != nil {
			return nil, err
		}
		t.Window, t.ReceivedPages, t.Failures = &w, append([]int{}, t.ReceivedPages...), append([]Page{}, t.Failures...)
		c := Coverage{Target: t, Duplicates: []int{}, MissingPages: []int{}}
		key := fmt.Sprintf("%q %q %v", t.Product, t.AppVersion, w)
		if seen[key] || t.ExpectedPages != nil && (*t.ExpectedPages < 1 || *t.ExpectedPages > mostPages) || !c.pages() {
			return nil, invalid("targets")
		}
		seen[key] = true
		c.Status = c.status()
		out = append(out, c)
	}
	return out, nil
}

// pages sorts out which pages are there. No page can be received and failed.
func (c *Coverage) pages() bool {
	got := map[int]bool{}
	fits := func(p int) bool { return p >= 1 && (c.ExpectedPages == nil || p <= *c.ExpectedPages) }
	for _, p := range c.ReceivedPages {
		if !fits(p) {
			return false
		}
		if got[p] && !slices.Contains(c.Duplicates, p) {
			c.Duplicates = append(c.Duplicates, p)
		}
		got[p] = true
	}
	for _, f := range c.Failures {
		if !fits(f.Page) || got[f.Page] {
			return false
		}
	}
	if c.ExpectedPages != nil {
		for p := range *c.ExpectedPages {
			if !got[p+1] {
				c.MissingPages = append(c.MissingPages, p+1)
			}
		}
	}
	return true
}

func (c *Coverage) status() string {
	switch {
	case len(c.ReceivedPages) == 0 && len(c.Failures) > 0:
		return Failed
	case len(c.ReceivedPages) == 0:
		return string(Unknown)
	case len(c.MissingPages) > 0 || c.Truncated || len(c.Failures) > 0 || c.UnreadRows > 0:
		return Partial
	case c.ExpectedPages == nil:
		return string(Unknown)
	}
	return Complete
}

// unread adds the rows that could not be read. Nobody knows whose they were, so
// no target of the batch is complete.
func unread(list []Coverage, rows int) []Coverage {
	out := slices.Clone(list)
	for i := range out {
		out[i].UnreadRows = rows
		out[i].Status = out[i].status()
	}
	return out
}

// Coverage returns the targets of an import with their states.
func (r *Reader) Coverage(batch string) ([]Coverage, error) {
	out := []Coverage{}
	x, err := r.imported(batch)
	if err == nil {
		err = r.disk.load(r.disk.batch(batch, "coverage.json"), x.CoverageSHA256, &out)
	}
	return out, err
}

// belonging is what the columns of a row tell of where it belongs.
type belonging struct {
	product, version Value
	at               *time.Time
}

// holds says whether a target is about a row, and whether that is known at all.
// A target that names no product or no version is about any.
func (t Target) holds(x belonging) (yes, known bool) {
	known = x.at != nil
	if known && !t.Window.has(*x.at) {
		return false, true
	}
	for _, c := range []struct {
		want string
		has  Value
	}{{t.Product, x.product}, {t.AppVersion, x.version}} {
		switch {
		case c.want == "":
		case c.has.Missing != "":
			known = false
		case c.has.Raw != c.want:
			return false, true
		}
	}
	return known, known
}

// Meaning says what one row stands for and whom the table leaves out.
type Meaning struct {
	Unit        string   `json:"unit"`
	GeneratedBy string   `json:"generated_by"`
	Population  string   `json:"population"`
	Excludes    []string `json:"excludes"`
}

type MeaningRequest struct {
	RequestID   string   `json:"request_id"`
	Batch       refs.Ref `json:"batch"`
	BaseVersion int      `json:"base_version"`
	Meaning
}

// SetMeaning stores what a row of a batch stands for. The object has the id of
// the batch.
func (s *Store) SetMeaning(study refs.Study, by refs.Actor, q MeaningRequest) (refs.Object, error) {
	if blank(q.Unit) || blank(q.GeneratedBy) || blank(q.Population) || slices.ContainsFunc(q.Excludes, blank) {
		return refs.Object{}, invalid("row_meaning")
	}
	q.Excludes = append([]string{}, q.Excludes...)
	return s.put(study, by, head(q.RequestID, q.Batch.ID, q.BaseVersion), "row_meaning", q, func(r *Reader) (any, error) {
		_, err := r.Batch(q.Batch)
		return q.Meaning, err
	})
}

// Questions lists what a table can be asked about, and what it cannot answer.
type Questions struct {
	Meaning Meaning  `json:"row_meaning"`
	Columns []string `json:"columns"`
	Cannot  []string `json:"cannot"`
}

// Questions needs the meaning of a row first.
func (r *Reader) Questions(batch refs.Ref) (Questions, error) {
	if _, err := r.Batch(batch); err != nil {
		return Questions{}, err
	}
	o, err := r.Latest("row_meaning", batch.ID)
	if isMissing(err) {
		return Questions{}, refuse("row_meaning_missing")
	}
	if err != nil {
		return Questions{}, err
	}
	m, err := refs.Read[Meaning](o)
	if err != nil {
		return Questions{}, err
	}
	_, schema, err := r.latestFields(batch.ID)
	if err != nil {
		return Questions{}, err
	}
	out := Questions{Meaning: m, Columns: slices.Sorted(maps.Keys(schema.Columns)), Cannot: []string{}}
	for _, group := range m.Excludes {
		out.Cannot = append(out.Cannot, "本表不能直接回答关于「"+group+"」的问题")
	}
	return out, nil
}

// Batches lists the batches that are part of the records in the order in which
// they arrived.
func (r *Reader) Batches() ([]refs.Object, error) {
	if err := r.whole(); err != nil {
		return nil, err
	}
	ids, err := r.IDs("batch")
	if err != nil {
		return nil, err
	}
	out, at := []refs.Object{}, map[string]Import{}
	for _, id := range ids {
		o, err := r.Version("batch", id, 0)
		if err != nil {
			return nil, err
		}
		b, err := refs.Read[Batch](o)
		if err != nil {
			return nil, err
		}
		out, at[id] = append(out, o), b.Import
	}
	slices.SortFunc(out, func(a, b refs.Object) int { return at[a.Ref.ID].order(at[b.Ref.ID]) })
	return out, nil
}

// order is that in which two imports arrived.
func (x Import) order(y Import) int {
	return cmp.Or(x.ArrivedAt.Compare(y.ArrivedAt), x.Arrival-y.Arrival)
}

// published reads a batch without a lock.
func (d shelf) published(batch string) (Batch, error) {
	var out Batch
	if !batchID.MatchString(batch) {
		return out, refs.ErrNotFound
	}
	b, err := d.root.ReadFile(path.Join("raw", d.dir, "batches", batch+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return out, refs.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	return out, fs.Decode(b, &out)
}
