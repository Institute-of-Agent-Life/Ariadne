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
	// Changes says which counts of the window the batch bears on, or its coverage.
	Changes []string `json:"changes"`
}

const covering = "coverage"

// Diff is what a batch brings beside the one before. It changes nothing: an
// existing dataset keeps its items until the researcher makes another one.
type Diff struct {
	Batch    string   `json:"batch"`
	Previous string   `json:"previous"`
	Added    []Change `json:"added"`
	Modified []Change `json:"modified"`
	Deleted  []Gone   `json:"deleted"`
	Captures int      `json:"captures"`
	// Versions are the texts that the batch before does not show, also those that
	// a later row of this batch replaced.
	Versions []Change `json:"versions"`
	// NotSeen are records of the batch before that this one does not show, which
	// is no proof that they are gone.
	NotSeen []string `json:"not_seen"`
	// Lookalikes are keys that may be one record under two spellings.
	Lookalikes  [][2]string `json:"lookalikes"`
	Months      []string    `json:"months"`
	MonthsAdded []string    `json:"months_added"`
	Windows     []Affected  `json:"windows"`
}

// shown is a record as one row of a batch has it.
type shown struct {
	capture, values string
	version         int
	event           *time.Time
	silent          bool
}

func (r *Reader) shown(batch refs.Ref, each func(record string, x shown)) error {
	ref, _, err := r.latestFields(batch.ID)
	if err != nil {
		return err
	}
	list, err := r.sources([]refs.Ref{batch}, []refs.Ref{ref})
	if err != nil {
		return err
	}
	s := list[0]
	return r.Captures(batch, func(ref refs.Ref, c Capture) error {
		sha, err := refs.Digest(c.Values)
		each(c.Record, shown{ref.ID, sha, c.Version, s.read.cell(&c, s.fields.Roles.EventAt).At, s.silent(&c) != ""})
		return err
	})
}

// touched are the times of what a batch changes, by the count that it changes.
type touched map[string][]time.Time

func (x touched) add(s shown, counts ...string) {
	for _, count := range counts {
		if s.event != nil {
			x[count] = append(x[count], *s.event)
		}
	}
}

// Diff compares a batch with the one that it names as previous.
func (r *Reader) Diff(ref refs.Ref) (Diff, error) {
	out := Diff{Batch: ref.ID, Added: []Change{}, Modified: []Change{}, Deleted: []Gone{}, Versions: []Change{}, NotSeen: []string{}, Lookalikes: [][2]string{},
		Months: []string{}, MonthsAdded: []string{}, Windows: []Affected{}}
	b, err := r.Batch(ref)
	if err != nil {
		return out, err
	}
	gone, times := map[string]bool{}, touched{}
	err = r.Deletions(ref, func(at refs.Ref, x Deletion) error {
		out.Deleted = append(out.Deleted, Gone{x.Record, at.ID, x.Inferred})
		gone[x.Record] = true
		return nil
	})
	if err != nil {
		return out, err
	}
	type text struct {
		record  string
		version int
	}
	was, now, known, before := map[string]shown{}, map[string]shown{}, map[text]bool{}, []time.Time{}
	lose := func(record string, x shown) {
		if gone[record] {
			times.add(x, PerCapture, PerVersion, Latest)
		}
	}
	if b.Previous != nil {
		out.Previous = b.Previous.ID
		err = r.shown(*b.Previous, func(record string, x shown) {
			was[record], known[text{record, x.version}] = x, true
			lose(record, x)
		})
		if err != nil {
			return out, err
		}
	}
	err = r.shown(ref, func(record string, x shown) {
		out.Captures++
		times.add(x, PerCapture)
		if v := (text{record, x.version}); !known[v] && !x.silent {
			known[v] = true
			out.Versions = append(out.Versions, Change{record, was[record].capture, x.capture, true})
			times.add(x, PerVersion)
		}
		now[record] = x
	})
	if err != nil {
		return out, err
	}
	for _, record := range slices.Sorted(maps.Keys(now)) {
		x := now[record]
		old, ok := was[record]
		switch {
		case !ok:
			out.Added = append(out.Added, Change{record, "", x.capture, true})
		case old.values != x.values:
			out.Modified = append(out.Modified, Change{record, old.capture, x.capture, old.version != x.version && !old.silent && !x.silent})
			times.add(old, Latest)
		default:
			continue
		}
		times.add(x, Latest)
	}
	// A deletion can be of a record that only another batch shows.
	if slices.ContainsFunc(out.Deleted, func(x Gone) bool { _, ok := was[x.Record]; return !ok }) {
		list, err := r.Batches()
		for _, o := range list {
			if err == nil && o.Ref != ref && (b.Previous == nil || o.Ref != *b.Previous) {
				err = r.shown(o.Ref, lose)
			}
		}
		if err != nil {
			return out, err
		}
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
	out.Months = months(times[Latest])
	for _, x := range was {
		if x.event != nil {
			before = append(before, *x.event)
		}
	}
	old := months(before)
	out.MonthsAdded = slices.DeleteFunc(slices.Clone(out.Months), func(m string) bool { return slices.Contains(old, m) })
	areas, err := r.widened(ref, b.Previous)
	if err != nil {
		return out, err
	}
	out.Windows, err = r.affected(times, areas, b.ArrivedAt)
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

// widened finds the stretches of time in which a batch makes something complete,
// or means to collect something, for the first time since the one before.
func (r *Reader) widened(ref refs.Ref, previous *refs.Ref) ([]Period, error) {
	was, all, ends := map[aim][]area{}, map[aim][]area{}, map[aim][]time.Time{}
	add := func(ref refs.Ref, to ...map[aim][]area) error {
		b, err := r.Batch(ref)
		if err != nil {
			return err
		}
		targets, err := r.Coverage(ref.ID)
		for _, a := range areasOf(source{batch: b}, targets, "") {
			for _, m := range to {
				m[a.aim()] = append(m[a.aim()], a)
			}
			ends[a.aim()] = append(ends[a.aim()], a.Window.Start, a.Window.End, a.collected)
		}
		return err
	}
	if previous != nil {
		if err := add(*previous, was, all); err != nil {
			return nil, err
		}
	}
	if err := add(ref, all); err != nil {
		return nil, err
	}
	out := []Period{}
	for aim, list := range all {
		slices.SortFunc(ends[aim], time.Time.Compare)
		for i, end := range ends[aim][1:] {
			p := Period{Start: ends[aim][i], End: end}
			old, had := reached(was[aim], p)[aim]
			if now, has := reached(list, p)[aim]; p.Start.Before(p.End) && (had != has || old != now) {
				out = append(out, p)
			}
		}
	}
	return out, nil
}

// affected finds the windows that reach something of a batch. Every version of a
// window is one that another package can hold on to, or that somebody looks at.
// The range of a window that goes by an event is only known for each unit, so any
// month may be one of its.
func (r *Reader) affected(times touched, areas []Period, arrived time.Time) ([]Affected, error) {
	ids, err := r.IDs("window")
	if err != nil {
		return nil, err
	}
	out := []Affected{}
	for _, id := range ids {
		last, err := r.Latest("window", id)
		if err != nil {
			return nil, err
		}
		for n := range last.Ref.Version {
			o, err := r.Version("window", id, n+1)
			if err != nil {
				return nil, err
			}
			w, err := refs.Read[Window](o)
			if err != nil {
				return nil, err
			}
			months, changes, err := w.meets(times, areas)
			if err != nil {
				return nil, err
			}
			if len(changes) > 0 {
				out = append(out, Affected{o.Ref, months, !arrived.After(w.AsOf), changes})
			}
		}
	}
	return out, nil
}

// meets lists what of a batch is in the range of a window, and in which months.
func (w WindowSpec) meets(times touched, areas []Period) (months, changes []string, err error) {
	loc, err := zone(w.TZ)
	if err != nil {
		return nil, nil, err
	}
	days, seen := w.days(nil), map[string]bool{}
	for _, count := range []string{PerCapture, PerVersion, Latest} {
		hit := false
		for _, t := range times[count] {
			if days == nil || !t.Before(days[0]) && t.Before(days[len(days)-1]) {
				hit, seen[t.In(loc).Format("2006-01")] = true, true
			}
		}
		if hit {
			changes = append(changes, count)
		}
	}
	hit := false
	for _, p := range areas {
		if days != nil {
			if from := days[0]; p.Start.Before(from) {
				p.Start = from
			}
			if to := days[len(days)-1]; to.Before(p.End) {
				p.End = to
			}
		}
		for t := p.Start.In(loc); t.Before(p.End); t = dayStart(t.Year(), t.Month()+1, 1, loc) {
			hit, seen[t.Format("2006-01")] = true, true
		}
	}
	if hit {
		changes = append(changes, covering)
	}
	return sortedTrue(seen), changes, nil
}
