package rawdata

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Change is a record that a batch adds or shows in another state. Before is
// empty for a new one.
type Change struct {
	Record      string `json:"record"`
	Before      string `json:"before"`
	After       string `json:"after"`
	TextChanged bool   `json:"text_changed"`
}

type Gone struct {
	Record   string `json:"record"`
	Deletion string `json:"deletion"`
	Inferred bool   `json:"inferred"`
}

// Affected is a stored window in whose range something changed. Enters is false
// when the batch arrived after the time of the window, which then stays as it is.
type Affected struct {
	Window refs.Ref `json:"window"`
	Months []string `json:"months"`
	Enters bool     `json:"enters"`
}

// Diff is what a batch brings beside the one before. It changes nothing: an
// existing dataset keeps its items until the researcher makes another one.
type Diff struct {
	Batch    string   `json:"batch"`
	Previous string   `json:"previous"`
	Added    []Change `json:"added"`
	Modified []Change `json:"modified"`
	Deleted  []Gone   `json:"deleted"`
	// NotSeen are records of the batch before that this one does not show, which
	// is no proof that they are gone.
	NotSeen []string `json:"not_seen"`
	// Lookalikes are keys that may be one record under two spellings.
	Lookalikes  [][2]string `json:"lookalikes"`
	Months      []string    `json:"months"`
	MonthsAdded []string    `json:"months_added"`
	Windows     []Affected  `json:"windows"`
}

// shown is a record as one batch has it.
type shown struct {
	capture, values string
	version         int
	event           *time.Time
}

func (r *Reader) shown(batch refs.Ref) (map[string]shown, error) {
	ref, _, err := r.latestFields(batch.ID)
	if err != nil {
		return nil, err
	}
	list, err := r.sources([]refs.Ref{batch}, []refs.Ref{ref})
	if err != nil {
		return nil, err
	}
	out := map[string]shown{}
	err = r.Captures(batch, func(ref refs.Ref, c Capture) error {
		sha, err := refs.Digest(c.Values)
		out[c.Record] = shown{ref.ID, sha, c.Version, list[0].read.cell(&c, list[0].fields.Roles.EventAt).At}
		return err
	})
	return out, err
}

// Diff compares a batch with the one that it names as previous.
func (r *Reader) Diff(ref refs.Ref) (Diff, error) {
	out := Diff{Batch: ref.ID, Added: []Change{}, Modified: []Change{}, Deleted: []Gone{}, NotSeen: []string{}, Lookalikes: [][2]string{},
		Months: []string{}, MonthsAdded: []string{}, Windows: []Affected{}}
	b, err := r.Batch(ref)
	if err != nil {
		return out, err
	}
	now, err := r.shown(ref)
	if err != nil {
		return out, err
	}
	was := map[string]shown{}
	if b.Previous != nil {
		out.Previous = b.Previous.ID
		if was, err = r.shown(*b.Previous); err != nil {
			return out, err
		}
	}
	times := []time.Time{}
	touch := func(x shown) {
		if x.event != nil {
			times = append(times, *x.event)
		}
	}
	for _, record := range slices.Sorted(maps.Keys(now)) {
		x := now[record]
		old, ok := was[record]
		switch {
		case !ok:
			out.Added = append(out.Added, Change{record, "", x.capture, true})
		case old.values != x.values:
			out.Modified = append(out.Modified, Change{record, old.capture, x.capture, old.version != x.version})
			touch(old)
		default:
			continue
		}
		touch(x)
	}
	gone := map[string]bool{}
	err = r.Deletions(ref, func(at refs.Ref, x Deletion) error {
		out.Deleted = append(out.Deleted, Gone{x.Record, at.ID, x.Inferred})
		gone[x.Record] = true
		touch(was[x.Record])
		return nil
	})
	if err != nil {
		return out, err
	}
	for _, record := range slices.Sorted(maps.Keys(was)) {
		if _, ok := now[record]; !ok && !gone[record] {
			out.NotSeen = append(out.NotSeen, record)
		}
	}
	out.lookalikes()
	loc, err := zone(b.Window.TZ)
	if err != nil {
		return out, err
	}
	months := func(list []time.Time) []string {
		names := []string{}
		for _, t := range list {
			names = append(names, t.In(loc).Format("2006-01"))
		}
		slices.Sort(names)
		return slices.Compact(names)
	}
	out.Months = months(times)
	before := []time.Time{}
	for _, x := range was {
		if x.event != nil {
			before = append(before, *x.event)
		}
	}
	old := months(before)
	out.MonthsAdded = slices.DeleteFunc(slices.Clone(out.Months), func(m string) bool { return slices.Contains(old, m) })
	out.Windows, err = r.affected(times, b.ArrivedAt)
	return out, err
}

// lookalikes pairs new records with those that are missing or gone.
func (d *Diff) lookalikes() {
	by := map[string]string{}
	for _, c := range d.Added {
		if !strings.HasPrefix(c.Record, "tmp:") {
			by[foldRecord(c.Record)] = c.Record
		}
	}
	for _, record := range d.NotSeen {
		if other, ok := by[foldRecord(record)]; ok && !strings.HasPrefix(record, "tmp:") {
			d.Lookalikes = append(d.Lookalikes, [2]string{record, other})
		}
	}
}

// affected finds the stored windows that reach one of the times. The range of a
// window that goes by an event is only known for each unit, so any month may be
// one of its.
func (r *Reader) affected(times []time.Time, arrived time.Time) ([]Affected, error) {
	ids, err := r.IDs("window")
	if err != nil {
		return nil, err
	}
	out := []Affected{}
	for _, id := range ids {
		o, err := r.Latest("window", id)
		if err != nil {
			return nil, err
		}
		w, err := refs.Read[Window](o)
		if err != nil {
			return nil, err
		}
		loc, err := zone(w.TZ)
		if err != nil {
			return nil, err
		}
		days, months := w.days(nil), []string{}
		for _, t := range times {
			if w.Kind != Rolling || !t.Before(days[0]) && t.Before(days[len(days)-1]) {
				months = append(months, t.In(loc).Format("2006-01"))
			}
		}
		if slices.Sort(months); len(months) > 0 {
			out = append(out, Affected{o.Ref, slices.Compact(months), !arrived.After(w.AsOf)})
		}
	}
	return out, nil
}
