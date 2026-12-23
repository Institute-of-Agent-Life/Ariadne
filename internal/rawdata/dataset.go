package rawdata

import (
	"cmp"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// What one item of a dataset is.
const (
	PerCapture = "captures"
	PerVersion = "versions"
	Latest     = "latest"
)

// Selection says which items of which batches are meant. Nothing outside the
// batches counts, however well it fits, and nothing that came after AsOf.
type Selection struct {
	Batches    []refs.Ref `json:"batches"`
	Schemas    []refs.Ref `json:"schemas"` // one for each batch
	AsOf       time.Time  `json:"as_of"`
	CountBasis string     `json:"count_basis"`
	Deleted    string     `json:"deleted"` // include or exclude
}

// Item is one item of a dataset. The item of a deleted record is its deletion,
// and Capture then is the last one that still showed it.
type Item struct {
	Item         string     `json:"item"`
	Capture      refs.Ref   `json:"capture"`
	Record       string     `json:"record"`
	Version      int        `json:"version"`
	EventAt      *time.Time `json:"event_at"`
	EventMissing Missing    `json:"event_missing"`
	CapturedAt   time.Time  `json:"captured_at"`
	AvailableAt  time.Time  `json:"available_at"`
	ArrivedAt    time.Time  `json:"arrived_at"`
	Deleted      bool       `json:"deleted"`
}

// event is a capture or a deletion on the way to an item.
type event struct {
	Item
	batch, file, line int    // the place, with batches in the order of arrival
	unit              Value  // of the column that a caller asked for
	silent            bool   // a capture without a text
	gone              bool   // a deletion
	id                string // of the deletion
	key               string // the same for captures that say the same, if a caller made it
}

// order sorts by when the study could know of an event. At one instant a
// deletion comes first, so a record that is captured again is there again.
func order(a, b *event) int {
	last := func(x *event) int {
		if x.gone {
			return 0
		}
		return 1
	}
	return cmp.Or(a.AvailableAt.Compare(b.AvailableAt), a.ArrivedAt.Compare(b.ArrivedAt), last(a)-last(b), place(a, b))
}

func place(a, b *event) int {
	return cmp.Or(a.batch-b.batch, a.file-b.file, a.line-b.line)
}

// name is the id of the capture or of the deletion.
func (e *event) name() string { return e.id + e.Item.Item }

func (e *event) visible(t time.Time) bool { return visible(e.AvailableAt, e.ArrivedAt, t) }

// visible says whether the study knew something at t.
func visible(available, arrived, t time.Time) bool { return !available.After(t) && !arrived.After(t) }

// source is a batch with the schema that reads it.
type source struct {
	ref    refs.Ref
	schema refs.Ref
	batch  Batch
	fields Schema
	read   readers
}

// sources pairs the batches with their schemas, in the order of arrival. No two of
// them may be accounts of one collection.
func (r *Reader) sources(batches, schemas []refs.Ref) ([]source, error) {
	out, err := r.paired(batches, schemas)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, s := range out {
		ids = append(ids, s.ref.ID)
	}
	return out, r.apart(ids)
}

func (r *Reader) paired(batches, schemas []refs.Ref) ([]source, error) {
	out := []source{}
	for _, ref := range batches {
		if slices.ContainsFunc(out, func(s source) bool { return s.ref.ID == ref.ID }) {
			return nil, invalid("batches")
		}
		b, err := r.Batch(ref)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(schemas, func(s refs.Ref) bool { return s.ID == ref.ID })
		if i < 0 {
			return nil, refuse("schema_missing:" + ref.ID)
		}
		s, err := r.Fields(schemas[i])
		if err != nil {
			return nil, err
		}
		read, err := s.compile(columnNames(s))
		if err != nil {
			return nil, err
		}
		out = append(out, source{ref, schemas[i], b, s, read})
	}
	if len(batches) == 0 || len(schemas) != len(batches) {
		return nil, invalid("schemas")
	}
	slices.SortFunc(out, func(a, b source) int { return a.batch.order(b.batch.Import) })
	return out, nil
}

// newest lists the newest schemas of some batches.
func (r *Reader) newest(batches []refs.Ref) ([]refs.Ref, error) {
	out := []refs.Ref{}
	for _, b := range batches {
		ref, _, err := r.latestFields(b.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, nil
}

// silent says why a row has no text, if there should be one.
func (s source) silent(c *Capture) Missing {
	if s.fields.Roles.Text == "" {
		return ""
	}
	return s.read.cell(c, s.fields.Roles.Text).Missing
}

// history collects the events until t, one list for each record. Keep can add to
// an event what the caller needs of its capture, and says whether it needs the
// event. A deletion has no capture.
func (r *Reader) history(list []source, t time.Time, keep func(*event, source, *Capture) (bool, error)) ([][]*event, error) {
	all := []*event{}
	add := func(e *event, s source, c *Capture) error {
		ok := e.visible(t)
		var err error
		if ok && keep != nil {
			ok, err = keep(e, s, c)
		}
		if ok {
			all = append(all, e)
		}
		return err
	}
	for i, s := range list {
		err := r.Captures(s.ref, func(ref refs.Ref, c Capture) error {
			at := s.read.cell(&c, s.fields.Roles.EventAt)
			e := &event{batch: i, file: c.File, line: c.Line, silent: s.silent(&c) != "", Item: Item{Item: ref.ID, Capture: ref, Record: c.Record, Version: c.Version,
				EventAt: at.At, EventMissing: at.Missing, CapturedAt: c.CapturedAt, AvailableAt: c.AvailableAt, ArrivedAt: c.ArrivedAt}}
			return add(e, s, &c)
		})
		if err != nil {
			return nil, err
		}
		n := 0
		err = r.Deletions(s.ref, func(ref refs.Ref, x Deletion) error {
			n++
			e := &event{batch: i, line: n, gone: true, id: ref.ID, Item: Item{Record: x.Record, EventAt: x.EventAt, AvailableAt: x.AvailableAt, ArrivedAt: x.ArrivedAt}}
			if x.EventAt == nil {
				e.EventMissing = Unknown
			}
			return add(e, s, nil)
		})
		if err != nil {
			return nil, err
		}
	}
	if len(all) == 0 {
		return nil, nil
	}
	slices.SortFunc(all, func(a, b *event) int { return cmp.Or(strings.Compare(a.Record, b.Record), order(a, b)) })
	out := [][]*event{}
	for from, i := 0, 1; i <= len(all); i++ {
		if i == len(all) || all[i].Record != all[from].Record {
			out = append(out, all[from:i:i])
			from = i
		}
	}
	return out, nil
}

// state is what is known of a record at a time.
type state struct {
	events []*event // the visible ones
	last   *event   // capture, or nil when only a deletion is known
	gone   *event   // the deletion that still holds, or nil
}

func stateAt(events []*event, t time.Time) state {
	var out state
	for _, e := range events {
		if !e.visible(t) {
			continue
		}
		out.events = append(out.events, e)
		if e.gone {
			out.gone = e
		} else {
			out.last, out.gone = e, nil
		}
	}
	return out
}

// items picks the items of one record.
func (s state) items(basis, deleted string) []*event {
	out := []*event{}
	if s.last == nil || s.gone != nil && deleted == "exclude" {
		return out
	}
	if basis == Latest {
		if s.gone == nil {
			return append(out, s.last)
		}
		e := *s.last
		e.Item.Item, e.EventAt, e.EventMissing = s.gone.id, s.gone.EventAt, s.gone.EventMissing
		e.AvailableAt, e.ArrivedAt, e.Deleted = s.gone.AvailableAt, s.gone.ArrivedAt, true
		return append(out, &e)
	}
	seen := map[int]bool{}
	for _, x := range s.events {
		if x.gone || basis == PerVersion && (x.silent || seen[x.Version]) {
			continue
		}
		seen[x.Version] = true
		e := *x
		e.Deleted = s.gone != nil
		out = append(out, &e)
	}
	return out
}

func (q *Selection) check() error {
	if q.AsOf.IsZero() {
		return invalid("as_of")
	}
	if !one(q.CountBasis, PerCapture, PerVersion, Latest) {
		return invalid("count_basis")
	}
	if !one(q.Deleted, "include", "exclude") {
		return invalid("deleted")
	}
	q.AsOf = q.AsOf.UTC()
	return nil
}

// choose returns the items in the order of their captures, and the deletions of
// records that no capture shows.
func (r *Reader) choose(q Selection) ([]*event, []string, error) {
	if err := q.check(); err != nil {
		return nil, nil, err
	}
	list, err := r.sources(q.Batches, q.Schemas)
	if err != nil {
		return nil, nil, err
	}
	records, err := r.history(list, q.AsOf, nil)
	if err != nil {
		return nil, nil, err
	}
	out, unmatched := []*event{}, []string{}
	for _, events := range records {
		s := stateAt(events, q.AsOf)
		if s.last == nil {
			unmatched = append(unmatched, s.gone.id)
		}
		out = append(out, s.items(q.CountBasis, q.Deleted)...)
	}
	slices.SortFunc(out, place)
	return out, unmatched, nil
}

// Select returns the items of a selection without storing them.
func (r *Reader) Select(q Selection) ([]Item, error) {
	list, _, err := r.choose(q)
	out := make([]Item, len(list))
	for i, e := range list {
		out[i] = e.Item
	}
	return out, err
}

// AsOf returns the last state of every record that the study could know at t
// from these batches, deleted ones too. The newest schemas read the columns.
func (r *Reader) AsOf(batches []refs.Ref, t time.Time) ([]Item, error) {
	schemas, err := r.newest(batches)
	if err != nil {
		return nil, err
	}
	return r.Select(Selection{batches, schemas, t, Latest, "include"})
}

// Dataset is a selection whose items are written down. It never changes.
type Dataset struct {
	Schema string `json:"schema"`
	Selection
	Products    []refs.Ref `json:"products"`
	Joins       []refs.Ref `json:"joins"`
	ItemsSHA256 string     `json:"items_sha256"`
	N           int        `json:"n"`
	// JoinedSHA256 covers the rows of the joins, which are no items.
	JoinedSHA256 string `json:"joined_sha256"`
	Joined       int    `json:"joined"`
	// Unmatched are deletions of records that no capture in the batches shows.
	Unmatched []string `json:"deletions_without_capture"`
}

func (r *Reader) Dataset(ref refs.Ref) (Dataset, error) { return load[Dataset](r, "dataset", ref) }

type DatasetRequest struct {
	RequestID string `json:"request_id"`
	Selection
	Products []refs.Ref `json:"products"`
	Joins    []refs.Ref `json:"joins"`
}

// CreateDataset writes a selection down.
func (s *Store) CreateDataset(study refs.Study, by refs.Actor, q DatasetRequest) (refs.Object, error) {
	res, err := s.write(study, by, q.RequestID, "raw_dataset", q, func(r *Reader, tx *refs.Tx) error {
		id := "dataset-" + fs.Hash([]byte(q.RequestID))[:16]
		if err := q.check(); err != nil {
			return err
		}
		out := Dataset{Schema: "ariadne.dataset/v1", Selection: q.Selection, Products: append([]refs.Ref{}, q.Products...), Joins: append([]refs.Ref{}, q.Joins...)}
		for _, p := range out.Products {
			if _, err := load[Product](r, "product", p); err != nil {
				return err
			}
		}
		items, unmatched, err := r.choose(q.Selection)
		if err != nil {
			return err
		}
		out.N, out.Unmatched = len(items), unmatched
		names := []string{r.disk.dataset(id, "items.jsonl"), r.disk.dataset(id, "joined.jsonl")}
		out.ItemsSHA256, err = r.disk.create(names[0], func(w io.Writer) error {
			lines := &log{w: w}
			for _, e := range items {
				if _, err := lines.add(e.Item); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		s.point("items")
		if err = r.compatible(out.Batches, out.Joins); err != nil {
			return err
		}
		out.JoinedSHA256, err = r.disk.create(names[1], func(w io.Writer) error {
			lines, seen, twice := &log{w: w}, map[string]bool{}, &JoinOverlap{}
			for _, ref := range out.Joins {
				err := r.joined(ref, out, items, func(x JoinedRow) error {
					if seen[x.Row] {
						twice.Rows = append(twice.Rows, x.Row)
						return nil
					}
					seen[x.Row] = true
					_, err := lines.add(x)
					return err
				})
				if err != nil {
					return err
				}
			}
			if out.Joined = lines.n; len(twice.Rows) > 0 {
				return twice
			}
			return nil
		})
		if err != nil {
			return err
		}
		if err = r.disk.settle(names...); err != nil {
			return err
		}
		s.point("joined")
		_, err = tx.Put("dataset", id, 0, out)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return res.Outputs[0], nil
}

// Items goes through the items of a dataset. What each received counts only when
// Items returns no error.
func (r *Reader) Items(ref refs.Ref, each func(Item) error) error {
	d, err := r.Dataset(ref)
	if err != nil {
		return err
	}
	return decoded(r.disk, r.disk.dataset(ref.ID, "items.jsonl"), d.ItemsSHA256, func(x Item, _ []byte) error { return each(x) })
}

// Record is an item with its text and its cells, as the schema of the dataset
// reads them. A missing text is empty, whatever the cell says.
type Record struct {
	Item
	Text        string           `json:"text"`
	TextMissing Missing          `json:"text_missing"`
	Values      map[string]Value `json:"values"`
}

// Records goes through the items of a dataset with their content.
func (r *Reader) Records(ref refs.Ref, each func(Record) error) error {
	d, err := r.Dataset(ref)
	if err != nil {
		return err
	}
	want := map[string]Item{}
	if err = r.Items(ref, func(x Item) error { want[x.Capture.ID] = x; return nil }); err != nil {
		return err
	}
	list, err := r.sources(d.Batches, d.Schemas)
	if err != nil {
		return err
	}
	for _, s := range list {
		err = r.Captures(s.ref, func(at refs.Ref, c Capture) error {
			x, ok := want[at.ID]
			if !ok {
				return nil
			}
			out := Record{Item: x, TextMissing: s.silent(&c), Values: map[string]Value{}}
			if out.TextMissing == "" {
				var err error
				if out.Text, err = s.fields.Roles.row(c.Values); err != nil {
					return err
				}
			}
			for column := range s.read {
				out.Values[column] = s.read.cell(&c, column)
			}
			return each(out)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Counts are three different numbers that are easily taken for one another.
type Counts struct {
	Captures int `json:"captures"`
	Versions int `json:"versions"`
	Latest   int `json:"latest"`
}

// Seen is one version of a text with when it was first and last collected.
type Seen struct {
	Version   int       `json:"version"`
	Text      string    `json:"text"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	Captures  int       `json:"captures"`
}

// Track is everything that a set of batches knows of one record.
type Track struct {
	Record   string `json:"record"`
	Counts   Counts `json:"counts"`
	Versions []Seen `json:"versions"`
	Events   []Item `json:"events"`
	Deleted  bool   `json:"deleted"`
}

// Track follows one record at a time.
func (r *Reader) Track(record string, batches []refs.Ref, t time.Time) (Track, error) {
	schemas, err := r.newest(batches)
	if err != nil {
		return Track{}, err
	}
	list, err := r.sources(batches, schemas)
	if err != nil {
		return Track{}, err
	}
	records, err := r.history(list, t, func(e *event, _ source, _ *Capture) (bool, error) { return e.Record == record, nil })
	if err != nil {
		return Track{}, err
	}
	if len(records) == 0 {
		return Track{}, refs.ErrNotFound
	}
	now := stateAt(records[0], t)
	out := Track{Record: record, Versions: []Seen{}, Events: []Item{}, Deleted: now.gone != nil}
	for _, e := range now.events {
		x := e.Item
		if e.gone {
			x.Item, x.Deleted = e.id, true
		}
		out.Events = append(out.Events, x)
		if e.gone {
			continue
		}
		out.Counts.Captures++
		if e.silent {
			continue
		}
		k := slices.IndexFunc(out.Versions, func(v Seen) bool { return v.Version == e.Version })
		if k < 0 {
			c, err := r.Capture(e.Capture)
			if err != nil {
				return Track{}, err
			}
			_, text, err := r.Text(c)
			if err != nil {
				return Track{}, err
			}
			k = len(out.Versions)
			out.Versions = append(out.Versions, Seen{Version: e.Version, Text: text.Text, FirstSeen: e.CapturedAt, LastSeen: e.CapturedAt})
		}
		v := &out.Versions[k]
		v.Captures++
		if v.FirstSeen.After(e.CapturedAt) {
			v.FirstSeen = e.CapturedAt
		}
		if v.LastSeen.Before(e.CapturedAt) {
			v.LastSeen = e.CapturedAt
		}
	}
	out.Counts.Versions = len(out.Versions)
	if now.last != nil {
		out.Counts.Latest = 1
	}
	return out, nil
}
