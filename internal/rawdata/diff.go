package rawdata

import (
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

// touched is what a batch changes, by the count that it changes.
type touched struct {
	times map[string][]time.Time
	// units are the counts in which other units than before can have records. A
	// deleted record still has its unit.
	units map[string]bool
}

var counts = []string{PerCapture, PerVersion, Latest}

// compare adds the times of the items that one of two states has and the other has
// not. Outside the count of captures, two that say the same are one.
func (x touched) compare(before, after state) {
	for _, count := range counts {
		a, b := before.items(count, "exclude"), after.items(count, "exclude")
		x.units[count] = x.units[count] || !slices.Equal(before.says(count), after.says(count))
		for i, list := range [][]*event{a, b} {
			for _, e := range list {
				same := func(o *event) bool { return o.key == e.key && (count != PerCapture || o.Item.Item == e.Item.Item) }
				if e.EventAt != nil && !slices.ContainsFunc([][]*event{b, a}[i], same) {
					x.times[count] = append(x.times[count], *e.EventAt)
				}
			}
		}
	}
}

// says lists what the captures of a record say, deleted or not.
func (s state) says(count string) []string {
	out := []string{}
	for _, e := range s.items(count, "include") {
		out = append(out, e.key)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// compared is a batch with those that were there before it.
type compared struct {
	list   []source
	mine   []bool   // of the list, the batch itself
	others [][]bool // the previous batch, and all that were there
	end    time.Time
	// records has the events of what the batch shows or deletes, and of everything
	// in the previous one.
	records [][]*event
	times   []time.Time // of everything
}

// known is a record as some of the batches have it.
func (x compared) known(events []*event, batches ...[]bool) state {
	return stateAt(slices.DeleteFunc(slices.Clone(events), func(e *event) bool {
		return !slices.ContainsFunc(batches, func(in []bool) bool { return in[e.batch] })
	}), x.end)
}

// compare reads what a batch is compared with. Here are the records of the batch.
func (r *Reader) compare(ref refs.Ref, b Batch, here map[string]bool) (compared, error) {
	var out compared
	old, err := r.earlier(ref, b)
	if err != nil {
		return out, err
	}
	batches, previous := append(slices.Clone(old), ref), []refs.Ref{}
	if b.Previous != nil {
		previous = append(previous, *b.Previous)
		if !slices.Contains(old, *b.Previous) { // a correction can follow what it corrects
			batches = append(batches, *b.Previous)
		}
	}
	schemas, err := r.newest(batches)
	if err != nil {
		return out, err
	}
	if out.list, err = r.paired(batches, schemas); err != nil {
		return out, err
	}
	among := func(some []refs.Ref) (in []bool) {
		for _, s := range out.list {
			in = append(in, slices.Contains(some, s.ref))
		}
		return in
	}
	out.mine, out.others = among([]refs.Ref{ref}), [][]bool{among(previous), among(old)}
	for _, s := range out.list {
		if s.batch.ArrivedAt.After(out.end) { // the clock can have been put back
			out.end = s.batch.ArrivedAt
		}
	}
	out.records, err = r.history(out.list, out.end, func(e *event, s source, c *Capture) (bool, error) {
		if e.EventAt != nil {
			out.times = append(out.times, *e.EventAt)
		}
		if c == nil || !here[c.Record] {
			return here[e.Record] || out.others[0][e.batch], nil
		}
		cells := map[string]Value{}
		for column := range s.read {
			cells[column] = s.read.cell(c, column)
		}
		var err error
		e.key, err = refs.Digest([]any{e.Version, s.silent(c), e.EventAt, e.EventMissing, cells})
		return true, err
	})
	return out, err
}

// Diff compares a batch with the one that it names as previous. The windows and
// their months also tell what it changes for all batches that were there before.
func (r *Reader) Diff(ref refs.Ref) (Diff, error) {
	out := Diff{Batch: ref.ID, Added: []Change{}, Modified: []Change{}, Deleted: []Gone{}, Versions: []Change{}, NotSeen: []string{}, Lookalikes: [][2]string{},
		Months: []string{}, MonthsAdded: []string{}, Windows: []Affected{}}
	b, err := r.Batch(ref)
	if err != nil {
		return out, err
	}
	if b.Previous != nil {
		out.Previous = b.Previous.ID
	}
	here := map[string]bool{}
	err = r.Deletions(ref, func(at refs.Ref, x Deletion) error {
		out.Deleted = append(out.Deleted, Gone{x.Record, at.ID, x.Inferred})
		here[x.Record] = true
		return nil
	})
	if err == nil {
		err = r.Captures(ref, func(_ refs.Ref, c Capture) error { out.Captures++; here[c.Record] = true; return nil })
	}
	if err != nil {
		return out, err
	}
	loc, err := zone(b.Window.TZ)
	if err != nil {
		return out, err
	}
	x, err := r.compare(ref, b, here)
	if err != nil {
		return out, err
	}
	changes, before, after := touched{map[string][]time.Time{}, map[string]bool{}}, []*event{}, []*event{}
	for _, events := range x.records {
		record, was, now := events[0].Record, x.known(events, x.others[0]).last, x.known(events, x.mine).last
		if was != nil {
			before = append(before, was)
		}
		if !here[record] {
			if was != nil {
				out.NotSeen = append(out.NotSeen, record)
			}
			continue
		}
		for _, others := range x.others {
			changes.compare(x.known(events, others), x.known(events, others, x.mine))
		}
		switch {
		case now == nil:
			continue
		case was == nil:
			out.Added = append(out.Added, Change{record, "", now.Capture.ID, true})
		case was.key != now.key:
			out.Modified = append(out.Modified, Change{record, was.Capture.ID, now.Capture.ID, was.Version != now.Version && !was.silent && !now.silent})
		default:
			continue
		}
		after = append(after, now)
	}
	out.Versions = x.versions()
	out.lookalikes()
	months := func(list []*event) map[string]bool {
		out := map[string]bool{}
		for _, e := range list {
			if e.EventAt != nil {
				out[e.EventAt.In(loc).Format("2006-01")] = true
			}
		}
		return out
	}
	old, added, changed := months(before), months(after), map[string]bool{}
	for m := range old {
		delete(added, m)
	}
	for _, t := range changes.times[Latest] {
		changed[t.In(loc).Format("2006-01")] = true
	}
	out.Months, out.MonthsAdded = sortedTrue(changed), sortedTrue(added)
	out.Windows, err = r.affected(changes, b.ArrivedAt, x)
	return out, err
}

// versions lists the texts that the previous batch does not show, in the order of
// the rows.
func (x compared) versions() []Change {
	list, from, out := []*event{}, map[string]string{}, []Change{}
	for _, events := range x.records {
		was := x.known(events, x.others[0])
		had := was.items(PerVersion, "include")
		for _, e := range x.known(events, x.others[0], x.mine).items(PerVersion, "include") {
			if !slices.ContainsFunc(had, func(o *event) bool { return o.Version == e.Version }) {
				list = append(list, e)
			}
		}
		if was.last != nil {
			from[events[0].Record] = was.last.Capture.ID
		}
	}
	slices.SortFunc(list, place)
	for _, e := range list {
		out = append(out, Change{e.Record, from[e.Record], e.Capture.ID, true})
	}
	return out
}

// earlier lists the batches that were there when a batch arrived, with one account
// of each collection: that of the previous batch, or else the last.
func (r *Reader) earlier(ref refs.Ref, b Batch) ([]refs.Ref, error) {
	list, err := r.Batches()
	if err != nil {
		return nil, err
	}
	list = list[:slices.IndexFunc(list, func(o refs.Object) bool { return o.Ref == ref })]
	if b.Previous != nil {
		list = append(list, refs.Object{Ref: *b.Previous})
	}
	mine, err := r.root(ref.ID)
	if err != nil {
		return nil, err
	}
	out, seen := []refs.Ref{}, map[string]bool{mine: true}
	for _, o := range slices.Backward(list) {
		root, err := r.root(o.Ref.ID)
		if err != nil {
			return nil, err
		}
		if !seen[root] {
			out = append(out, o.Ref)
		}
		seen[root] = true
	}
	return out, nil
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

// widened finds the days, by the clocks of a place, that a batch makes complete or
// incomplete beside some others. Observe asks the same of the areas of a unit.
func (r *Reader) widened(x compared, loc *time.Location) ([]Period, error) {
	out, columns, targets := []Period{}, map[string]bool{"": true}, make([][]Coverage, len(x.list))
	for i, s := range x.list {
		var err error
		if targets[i], err = r.Coverage(s.ref.ID); err != nil {
			return nil, err
		}
		columns[s.fields.Roles.Product], columns[s.fields.Roles.AppVersion] = true, true
	}
	for column := range columns {
		areas := func(in []bool) (out []area) {
			for i, s := range x.list {
				if in[i] {
					out = append(out, areasOf(s, targets[i], column)...)
				}
			}
			return out
		}
		more := areas(x.mine)
		for _, others := range x.others {
			before := areas(others)
			units := map[string]bool{"": true, "\x00": true} // all, and one that no target names
			for _, a := range slices.Concat(before, more) {
				units[a.unit] = true
			}
			for unit := range units {
				if mine := areasFor(more, unit); len(mine) > 0 {
					out = append(out, turned(areasFor(before, unit), mine, loc)...)
				}
			}
		}
	}
	return out, nil
}

// turned finds the runs of whole days for which more areas give another answer.
func turned(before, more []area, loc *time.Location) []Period {
	after, cuts, out := slices.Concat(before, more), []time.Time{}, []Period{}
	next := func(t time.Time, days int) time.Time {
		y, m, d := t.In(loc).Date()
		return dayStart(y, m, d+days, loc)
	}
	for _, a := range after {
		for _, t := range []time.Time{a.Window.Start, a.Window.End, a.collected} {
			cuts = append(cuts, next(t, 0), next(t, 1))
		}
	}
	slices.SortFunc(cuts, time.Time.Compare)
	cuts = slices.CompactFunc(cuts, time.Time.Equal)
	// Nothing begins or ends within the days from one cut to the next, so they are
	// all like the first.
	for i, to := range cuts[1:] {
		if day := (Period{Start: cuts[i], End: next(cuts[i], 1)}); collected(before, day) != collected(after, day) {
			out = append(out, Period{Start: cuts[i], End: to})
		}
	}
	return out
}

// affected finds the windows that reach something of a batch. Every version of a
// window is one that another package can hold on to, or that somebody looks at.
// The range of a window that goes by an event is only known for each unit, so any
// month may be one of its.
func (r *Reader) affected(what touched, arrived time.Time, x compared) ([]Affected, error) {
	ids, err := r.IDs("window")
	if err != nil {
		return nil, err
	}
	out, days := []Affected{}, map[string][]Period{}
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
			loc, err := zone(w.TZ)
			if err != nil {
				return nil, err
			}
			if _, ok := days[w.TZ]; !ok {
				if days[w.TZ], err = r.widened(x, loc); err != nil {
					return nil, err
				}
			}
			months, changes := w.meets(what, x.times, days[w.TZ], loc)
			if len(changes) > 0 {
				out = append(out, Affected{o.Ref, months, !arrived.After(w.AsOf), changes})
			}
		}
	}
	return out, nil
}

// meets lists what of a batch is in the range of a window, and in which months. The
// days that all units share can change with the units, wherever their records are.
// A window does not say by which column it is used, so any new cell can be a unit,
// and any month of the window can be affected.
func (w WindowSpec) meets(what touched, all []time.Time, areas []Period, loc *time.Location) (months, changes []string) {
	days, seen := w.days(nil), map[string]bool{}
	for _, count := range counts {
		hit := false
		times := what.times[count]
		if w.Partial == Common && what.units[count] {
			hit, times = true, append(slices.Clone(all), days...)
		}
		for _, t := range times {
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
	return sortedTrue(seen), changes
}
