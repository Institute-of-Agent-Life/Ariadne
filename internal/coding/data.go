package coding

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Columns that the raw data has no role for are found by their names.
const (
	languageColumn    = "language"
	translationColumn = "translation_of" // the identifier of the original in the same source
)

// Item is one item of a dataset with what a judgment about it needs. An empty
// member is not known.
type Item struct {
	ID         string
	Record     string // the same in every version and capture
	Version    int
	Capture    refs.Ref
	EventAt    *time.Time
	CapturedAt time.Time
	Text       string
	Missing    rawdata.Missing // why there is no text to judge
	Source     string
	Account    string
	Language   string
	AppVersion string
	Product    string
	Original   string // the record of which this is a translation
	Values     map[string]rawdata.Value
}

// Frame holds the items of one dataset, which never change.
type Frame struct {
	Dataset refs.Ref
	Items   []*Item
	at      map[string]*Item
	of      map[string][]*Item // by record
	columns map[string]bool
}

// absent asks for something of the raw data that was not read yet. Reading it
// takes the lock, so the operation has to let go of that first.
type absent struct{ ref refs.Ref }

func (*absent) Error() string { return "尚未读入 " }

// Retry runs an operation, and runs it again each time after reading what it
// lacked. All of that is immutable, so nothing can change in between, and what
// is lacking a second time will never be there.
func (s *Store) Retry(run func() error) error {
	tried := map[refs.Ref]bool{}
	for {
		err := run()
		var x *absent
		if !errors.As(err, &x) || tried[x.ref] {
			return err
		}
		tried[x.ref] = true
		switch x.ref.Kind {
		case "template":
			err = s.readShared(x.ref)
		case "capture":
			err = s.readText(x.ref)
		default:
			err = s.readFrame(x.ref)
		}
		if err != nil {
			return err
		}
	}
}

// Frame reads the items of a dataset. All that is read of a dataset goes through
// here first, so a reference that names none, or not just this one, ends here.
func (r *Reader) Frame(dataset refs.Ref) (*Frame, error) {
	if dataset.Kind != "dataset" {
		return nil, refs.ErrKind
	}
	if dataset.Study != r.Study {
		return nil, refs.ErrStudy
	}
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if f := r.store.frames[dataset]; f != nil {
		return f, nil
	}
	return nil, &absent{dataset}
}

// told is a cell that names something.
func told(v rawdata.Value) string {
	seen := func(c rune) bool { return !unicode.IsSpace(c) && !unicode.IsControl(c) && !unicode.Is(unicode.Cf, c) }
	if v.Missing != "" || !strings.ContainsFunc(v.Raw, seen) {
		return ""
	}
	return v.Raw
}

func (s *Store) readFrame(ref refs.Ref) error {
	f := &Frame{Dataset: ref, at: map[string]*Item{}, of: map[string][]*Item{}, columns: map[string]bool{"source": true}}
	err := s.Raw.Read(ref.Study, func(r *rawdata.Reader) error {
		d, err := r.Dataset(ref)
		if err != nil {
			return err
		}
		type origin struct {
			source string
			roles  rawdata.Roles
		}
		from := map[string]origin{}
		for i, b := range d.Batches {
			batch, err := r.Batch(b)
			if err != nil {
				return err
			}
			k := slices.IndexFunc(d.Schemas, func(x refs.Ref) bool { return x.ID == b.ID })
			if k < 0 {
				return refs.ErrDamaged
			}
			fields, err := r.Fields(d.Schemas[k])
			if err != nil {
				return err
			}
			from[d.Batches[i].ID] = origin{batch.Source, fields.Roles}
			for column := range fields.Columns {
				f.columns[column] = true
			}
		}
		return r.Records(ref, func(x rawdata.Record) error {
			batch, _, _ := strings.Cut(x.Capture.ID, ":")
			o := from[batch]
			i := &Item{ID: x.Item.Item, Record: x.Record, Version: x.Version, Capture: x.Capture, EventAt: x.EventAt, CapturedAt: x.CapturedAt,
				Text: x.Text, Missing: x.TextMissing, Source: o.source, Values: x.Values,
				Account: told(x.Values[o.roles.Account]), Product: told(x.Values[o.roles.Product]),
				AppVersion: told(x.Values[o.roles.AppVersion]), Language: told(x.Values[languageColumn])}
			if original := told(x.Values[translationColumn]); original != "" {
				i.Original = o.source + ":" + original
			}
			f.Items = append(f.Items, i)
			f.at[i.ID], f.of[i.Record] = i, append(f.of[i.Record], i)
			return nil
		})
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frames == nil {
		s.frames = map[refs.Ref]*Frame{}
	}
	s.frames[ref] = f
	return nil
}

// textOf is what a capture says.
func (r *Reader) textOf(capture refs.Ref) (string, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if text, ok := r.store.texts[capture]; ok {
		return text, nil
	}
	return "", &absent{capture}
}

func (s *Store) readText(ref refs.Ref) error {
	return s.Raw.Read(ref.Study, func(r *rawdata.Reader) error {
		c, err := r.Capture(ref)
		if err != nil {
			return err
		}
		_, t, err := r.Text(c)
		if err != nil {
			return err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.texts == nil {
			s.texts = map[refs.Ref]string{}
		}
		s.texts[ref] = t.Text
		return nil
	})
}

// Item finds an item by its id.
func (f *Frame) Item(id string) (*Item, error) {
	if x := f.at[id]; x != nil {
		return x, nil
	}
	return nil, refs.ErrNotFound
}

// judgeable says why nobody can judge an item, if so.
func (x *Item) judgeable() string {
	switch {
	case x.Missing != "":
		return "text_missing"
	case x.Original != "":
		return "translation" // what is judged is the original
	}
	return ""
}

// Column reads one cell, or the source of the batch. Empty is not known.
func (x *Item) Column(name string) string {
	if name == "source" {
		return x.Source
	}
	return told(x.Values[name])
}

// Repeated says where a search found templates.
type Repeated struct {
	Dataset refs.Ref            // that was searched
	Records map[string][]string // of each template
	// Captures has the templates of each capture, without the passages that
	// somebody only retells.
	Captures map[string][]string
}

func (r *Reader) Repeated(search refs.Ref) (*Repeated, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if x := r.store.shared[search]; x != nil {
		return x, nil
	}
	return nil, &absent{search}
}

func (s *Store) readShared(ref refs.Ref) error {
	m := &Repeated{Records: map[string][]string{}, Captures: map[string][]string{}}
	err := s.Raw.Read(ref.Study, func(r *rawdata.Reader) error {
		t, err := r.Templates(ref)
		if err != nil {
			return err
		}
		m.Dataset = t.Dataset
		err = r.Uses(ref, func(x rawdata.Use) error {
			m.Records[x.Template] = append(m.Records[x.Template], x.Record)
			return nil
		})
		if err != nil {
			return err
		}
		return r.Parted(ref, func(x rawdata.Parted) error {
			for _, p := range x.Parts {
				if p.Label == rawdata.Template && !slices.Contains(m.Captures[x.Capture.ID], p.Template) {
					m.Captures[x.Capture.ID] = append(m.Captures[x.Capture.ID], p.Template)
				}
			}
			slices.Sort(m.Captures[x.Capture.ID])
			return nil
		})
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shared == nil {
		s.shared = map[refs.Ref]*Repeated{}
	}
	s.shared[ref] = m
	return nil
}
