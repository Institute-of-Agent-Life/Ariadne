package rawdata

import (
	"maps"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Kinds of windows.
const (
	CalendarMonth   = "calendar_month"          // the month of the event of a unit
	Rolling         = "rolling"                 // the whole days before AsOf
	FullMonthsAfter = "full_months_after_event" // the first whole month after the event
)

// What to do with a window of which some days were not collected.
const (
	Exclude    = "exclude"
	Common     = "common" // only the days that every unit has
	Assumption = "include_as_assumption"
)

type WindowSpec struct {
	Kind       string    `json:"kind"`
	TZ         string    `json:"tz"`
	LengthDays int       `json:"length_days"`
	MinDays    int       `json:"min_days"`
	Partial    string    `json:"partial"`
	AsOf       time.Time `json:"asof"`
}

type Window struct {
	Schema string `json:"schema"`
	WindowSpec
}

type WindowRequest struct {
	library.Head
	WindowSpec
}

func (w *WindowSpec) check() error {
	if _, err := zone(w.TZ); err != nil {
		return err
	}
	switch {
	case !one(w.Kind, CalendarMonth, Rolling, FullMonthsAfter):
		return invalid("kind")
	case w.Kind == Rolling && (w.LengthDays < 1 || w.LengthDays > 3660), w.Kind != Rolling && w.LengthDays != 0:
		return invalid("length_days")
	case w.MinDays < 0 || w.Kind == Rolling && w.MinDays > w.LengthDays || w.MinDays > 31 && w.Kind != Rolling:
		return invalid("min_days")
	case !one(w.Partial, Exclude, Common, Assumption):
		return invalid("partial")
	case w.AsOf.IsZero():
		return invalid("asof")
	}
	w.AsOf = w.AsOf.UTC()
	return nil
}

// SaveWindow stores a definition of an observation window.
func (s *Store) SaveWindow(study refs.Study, by refs.Actor, q WindowRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "window", q, func(*Reader) (any, error) {
		err := q.check()
		return Window{"ariadne.window/v1", q.WindowSpec}, err
	})
}

// days lists the first instant of every day of a window and the end of the last.
// Days are counted by the calendar, so one of 23 hours is a day.
func (w WindowSpec) days(event *time.Time) []time.Time {
	loc, err := zone(w.TZ)
	if err != nil || event == nil && w.Kind != Rolling {
		return nil
	}
	var y, d int
	var m time.Month
	n := w.LengthDays
	switch w.Kind {
	case Rolling:
		y, m, d = w.AsOf.In(loc).Date()
		d -= n
	case CalendarMonth, FullMonthsAfter:
		if y, m, _ = event.In(loc).Date(); w.Kind == FullMonthsAfter {
			m++
		}
		d, n = 1, time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
	}
	out := make([]time.Time, n+1)
	for i := range out {
		out[i] = dayStart(y, m, d+i, loc)
	}
	return out
}

// ObserveRequest applies several windows to one dataset, so that they can be
// compared. Unit names the column that tells the units apart, or nothing for the
// whole. Events gives the time that the window of a unit goes by.
type ObserveRequest struct {
	Dataset refs.Ref             `json:"dataset"`
	Windows []refs.Ref           `json:"windows"`
	Unit    string               `json:"unit"`
	Events  map[string]time.Time `json:"events"`
}

// Crossing is a record inside a window whose text changed after its end. Before
// is the version that was known then, or else the first that was ever collected.
type Crossing struct {
	Record string `json:"record"`
	Before int    `json:"before"`
	After  int    `json:"after"`
}

// Observation is what one window shows of one unit.
type Observation struct {
	Window  refs.Ref  `json:"window"`
	Unit    string    `json:"unit"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Days    int       `json:"days"`    // that were collected completely
	Missing []string  `json:"missing"` // the other days
	Counted []string  `json:"counted"` // days that the count is about
	Items   []string  `json:"items"`
	// CountMissing says why a count of zero may be none.
	CountMissing Missing    `json:"count_missing"`
	Crossings    []Crossing `json:"crossings"`
	Future       []string   `json:"future"`  // known only after the time of the window
	Deleted      []string   `json:"deleted"` // deleted by then, and not counted
	Assumption   bool       `json:"assumption"`
	Excluded     string     `json:"excluded"`
}

// Observed puts the windows side by side. Records without a time or a unit are
// in no window, and are listed so that nobody takes them for counted. They are
// what was known at the time of a window, like everything that is counted.
type Observed struct {
	Windows []Observation `json:"windows"`
	NoEvent []string      `json:"no_event"`
	NoUnit  []string      `json:"no_unit"`
	// Future are later captures, and deletions of what they show, that no window has
	// as an item or in its own list. They have no time, or nobody could say then in
	// which window their unit has them.
	Future []string `json:"future"`
}

const dayFormat = time.DateOnly

// Observe applies windows to a dataset. A window sees what was known at its own
// time. What the dataset learned later is only listed.
func (r *Reader) Observe(q ObserveRequest) (*Observed, error) {
	d, err := r.Dataset(q.Dataset)
	if err != nil {
		return nil, err
	}
	list, err := r.sources(d.Batches, d.Schemas)
	if err != nil {
		return nil, err
	}
	for _, s := range list {
		if q.Unit != "" && s.read[q.Unit] == nil {
			return nil, invalid("unit")
		}
	}
	records, err := r.history(list, d.AsOf, func(e *event, s source, c *Capture) (bool, error) {
		if c != nil && q.Unit != "" {
			e.unit = s.read.cell(c, q.Unit)
		}
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	out, noEvent, noUnit, homeless := []Observation{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, ref := range q.Windows {
		w, err := load[Window](r, "window", ref)
		if err != nil {
			return nil, err
		}
		known := w.AsOf // the dataset holds nothing later than its own date
		if d.AsOf.Before(known) {
			known = d.AsOf
		}
		areas, err := r.areas(list, known, q.Unit)
		if err != nil {
			return nil, err
		}
		units := map[string]bool{"": q.Unit == ""}
		for u := range q.Events {
			units[u] = true
		}
		views := make([]view, len(records))
		for i, events := range records {
			views[i] = w.see(events, d.CountBasis)
			for _, e := range views[i].items {
				if e.EventAt == nil {
					noEvent[e.Record] = true
				}
				if q.Unit != "" && e.unit.Missing != "" {
					noUnit[e.Record] = true
				} else if q.Unit != "" {
					units[e.unit.Raw] = true
				}
			}
		}
		from := len(out)
		for _, u := range sortedTrue(units) {
			var event *time.Time
			if t, ok := q.Events[u]; ok {
				event = &t
			}
			out = append(out, w.observe(ref, u, w.days(event), areasFor(areas, u)))
		}
		w.settle(out[from:])
		placed := map[string]bool{}
		for i := range out[from:] {
			o := &out[from+i]
			o.fill(w, d, views, q.Unit)
			placed[o.Unit] = o.Excluded != "event_missing"
		}
		days := w.days(nil)
		for _, v := range views {
			for _, e := range v.future(func(e *event) bool {
				has := placed[""]
				if q.Unit != "" {
					has = e.unit.Missing == "" && placed[e.unit.Raw]
				}
				return e.EventAt == nil || !has && (days == nil || within(e, days[0], days[len(days)-1]))
			}) {
				homeless[e.name()] = true
			}
		}
	}
	// Another window can have what one had no place for.
	for _, o := range out {
		for _, id := range slices.Concat(o.Items, o.Future) {
			delete(homeless, id)
		}
	}
	return &Observed{out, sortedTrue(noEvent), sortedTrue(noUnit), sortedTrue(homeless)}, nil
}

// view is a record as it was at the time of a window. The items are the captures
// that stand for it then, whether or not it was deleted.
type view struct {
	state
	items, late []*event
	all         []*event
}

func (w Window) see(events []*event, basis string) view {
	out := view{state: stateAt(events, w.AsOf), all: events}
	there := out.state
	there.gone = nil
	out.items = there.items(basis, "include")
	for _, e := range events {
		if !e.visible(w.AsOf) {
			out.late = append(out.late, e)
		}
	}
	return out
}

// future lists the later captures of which something is true, and the deletions of
// a record of which it is true for one of the items or one of the captures before.
func (v view) future(is func(*event) bool) []*event {
	out, any := []*event{}, slices.ContainsFunc(v.items, is)
	for _, e := range v.late {
		if !e.gone && is(e) {
			any = true
			out = append(out, e)
		} else if e.gone && any {
			out = append(out, e)
		}
	}
	return out
}

func within(e *event, from, to time.Time) bool {
	return e.EventAt != nil && !e.EventAt.Before(from) && e.EventAt.Before(to)
}

func sortedTrue(m map[string]bool) []string {
	out := []string{}
	for k, ok := range m {
		if ok {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// area is what one collection covered, and until when. Unit is empty when the
// target does not tell the units apart.
type area struct {
	Coverage
	source, unit string
	collected    time.Time
}

func areasOf(s source, targets []Coverage, column string) []area {
	out := []area{}
	for _, x := range targets {
		a := area{Coverage: x, source: s.batch.Source, collected: s.batch.CollectedAt}
		switch roles := s.fields.Roles; {
		case column == "":
		case column == roles.Product:
			a.unit = x.Product
		case column == roles.AppVersion:
			a.unit = x.AppVersion
		}
		out = append(out, a)
	}
	return out
}

// areas lists the targets that the study knew at t.
func (r *Reader) areas(list []source, t time.Time, column string) ([]area, error) {
	out := []area{}
	for _, s := range list {
		if !visible(s.batch.CollectedAt, s.batch.ArrivedAt, t) {
			continue
		}
		targets, err := r.Coverage(s.ref.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, areasOf(s, targets, column)...)
	}
	return out, nil
}

// areasFor drops the areas that are only about other units.
func areasFor(areas []area, unit string) []area {
	return slices.DeleteFunc(slices.Clone(areas), func(a area) bool { return unit != "" && a.unit != "" && a.unit != unit })
}

// aim is what is collected again and again.
type aim struct{ source, product, version string }

func (a area) aim() aim { return aim{a.source, a.Product, a.AppVersion} }

// reached finds the aims that some target had in a period, and whether one of
// their collections has all of it. That was over by then.
func reached(areas []area, p Period) map[aim]bool {
	out := map[aim]bool{}
	for _, a := range areas {
		if a.Window.Start.Before(p.End) && p.Start.Before(a.Window.End) {
			out[a.aim()] = out[a.aim()] || a.Status == Complete && a.Window.covers(p) && !a.collected.Before(p.End)
		}
	}
	return out
}

// collected says whether a day has everything that anybody meant to collect. A
// day that nobody meant to collect has not.
func collected(areas []area, day Period) bool {
	all := reached(areas, day)
	for _, ok := range all {
		if !ok {
			return false
		}
	}
	return len(all) > 0
}

func (w Window) observe(ref refs.Ref, unit string, days []time.Time, areas []area) Observation {
	o := Observation{Window: ref, Unit: unit, Missing: []string{}, Counted: []string{}, Items: []string{}, Crossings: []Crossing{}, Future: []string{}, Deleted: []string{}}
	if days == nil {
		o.Excluded = "event_missing"
		return o
	}
	o.Start, o.End = days[0], days[len(days)-1]
	for i, day := range days[1:] {
		if name := days[i].Format(dayFormat); collected(areas, Period{Start: days[i], End: day}) {
			o.Days++
			o.Counted = append(o.Counted, name)
		} else {
			o.Missing = append(o.Missing, name)
		}
	}
	return o
}

// settle decides which days count. Too few days are never made up for: the
// window is left out, or it says that it is an assumption.
func (w Window) settle(list []Observation) {
	if w.Partial == Common {
		var shared []string
		first := true
		for _, o := range list {
			if o.Excluded != "" {
				continue
			}
			if first {
				shared, first = slices.Clone(o.Counted), false
			}
			shared = slices.DeleteFunc(shared, func(d string) bool { return !slices.Contains(o.Counted, d) })
		}
		for i := range list {
			if list[i].Excluded == "" {
				list[i].Counted = shared
			}
		}
	}
	for i := range list {
		o := &list[i]
		switch short := len(o.Missing) > 0; {
		case o.Excluded != "":
		case len(o.Counted) == 0 || len(o.Counted) < w.MinDays || short && w.Partial == Exclude:
			o.Excluded = "not_enough_days"
		case short && w.Partial == Assumption:
			o.Assumption = true
		}
	}
}

// lastText finds the last capture with a text that was known at t, or else the
// first of all.
func lastText(events []*event, t time.Time) (out *event) {
	for _, e := range events {
		if !e.gone && !e.silent && (out == nil || e.visible(t)) {
			out = e
		}
	}
	return out
}

// fill puts the records into a window.
func (o *Observation) fill(w Window, d Dataset, views []view, column string) {
	defer func() { o.CountMissing = o.none() }()
	if o.Excluded == "event_missing" {
		return
	}
	loc, _ := zone(w.TZ)
	mine := func(e *event) bool {
		return (column == "" || e.unit.Missing == "" && e.unit.Raw == o.Unit) && within(e, o.Start, o.End)
	}
	counted := map[string]bool{}
	for _, day := range o.Counted {
		counted[day] = true
	}
	for _, v := range views {
		here, late := slices.ContainsFunc(v.items, mine), v.future(mine)
		if here { // whatever happens to it later
			late = v.late
		}
		for _, e := range late {
			o.Future = append(o.Future, e.name())
		}
		if !here {
			continue
		}
		if v.gone != nil {
			o.Deleted = append(o.Deleted, v.last.Record)
			continue
		}
		for _, e := range v.items {
			if mine(e) && counted[e.EventAt.In(loc).Format(dayFormat)] {
				o.Items = append(o.Items, e.Item.Item)
			}
		}
		if was, now := lastText(v.all, o.End), lastText(v.all, d.AsOf); now != nil && was.Version != now.Version {
			o.Crossings = append(o.Crossings, Crossing{now.Record, was.Version, now.Version})
		}
	}
}

// none says why there are no items. It is a true zero only when the window counts
// and every day that it counts was collected.
func (o *Observation) none() Missing {
	switch {
	case o.Excluded == "event_missing":
		return Unknown
	case len(o.Items) > 0:
		return ""
	case o.Excluded == "" && !o.Assumption:
		return TrueZero
	case len(o.Missing) > 0:
		return NotCollected
	}
	return NotApplicable
}

// Threshold says which units have enough. CountBasis tells whether they are
// counted before or after the steps that take items away.
type Threshold struct {
	Op         string `json:"op"`
	Value      int    `json:"value"`
	CountBasis string `json:"count_basis"`
	Precision  int    `json:"precision"`
	Rounding   string `json:"rounding"`
}

const (
	PreFilter  = "pre_filter"
	PostFilter = "post_filter"
)

// Step is a filter or a merge with the items that it took from each unit.
type Step struct {
	Name    string              `json:"name"`
	Removed map[string][]string `json:"removed"`
}

type Removed struct {
	Step string `json:"step"`
	Item string `json:"item"`
}

// Verdict is one unit at the threshold. Reasons are the items that took it
// below, if it had enough before.
type Verdict struct {
	Unit     string    `json:"unit"`
	Pre      int       `json:"pre"`
	Post     int       `json:"post"`
	Eligible bool      `json:"eligible"`
	Dropped  bool      `json:"dropped"`
	Reasons  []Removed `json:"reasons"`
}

// Edge lists the units one below, at and one above the threshold.
type Edge struct {
	Below []string `json:"below"`
	At    []string `json:"at"`
	Above []string `json:"above"`
}

type ThresholdReport struct {
	Threshold Threshold `json:"threshold"`
	Units     []Verdict `json:"units"`
	Edge      Edge      `json:"edge"`
}

func (t Threshold) passes(n int) bool { return n > t.Value || t.Op == ">=" && n == t.Value }

// Apply counts the items of every unit. A count is a whole number, so any way to
// round it leaves it as it is. The report keeps how it was asked for.
func (t Threshold) Apply(units map[string][]string, steps []Step) (ThresholdReport, error) {
	switch {
	case !one(t.Op, ">=", ">"):
		return ThresholdReport{}, invalid("op")
	case !one(t.CountBasis, PreFilter, PostFilter):
		return ThresholdReport{}, invalid("count_basis")
	case t.Precision < 0:
		return ThresholdReport{}, invalid("precision")
	case !one(t.Rounding, "before", "after"):
		return ThresholdReport{}, invalid("rounding")
	}
	out := ThresholdReport{Threshold: t, Units: []Verdict{}, Edge: Edge{[]string{}, []string{}, []string{}}}
	for _, unit := range slices.Sorted(maps.Keys(units)) {
		left := map[string]bool{}
		for _, item := range units[unit] {
			if left[item] {
				return ThresholdReport{}, invalid("units")
			}
			left[item] = true
		}
		v := Verdict{Unit: unit, Pre: len(left), Reasons: []Removed{}}
		for _, s := range steps {
			for _, item := range s.Removed[unit] {
				if !left[item] {
					return ThresholdReport{}, invalid("steps")
				}
				delete(left, item)
				v.Reasons = append(v.Reasons, Removed{s.Name, item})
			}
		}
		v.Post = len(left)
		n := v.Post
		if t.CountBasis == PreFilter {
			n = v.Pre
		}
		v.Eligible = t.passes(n)
		if v.Dropped = t.passes(v.Pre) && !t.passes(v.Post); !v.Dropped {
			v.Reasons = []Removed{}
		}
		switch n - t.Value {
		case -1:
			out.Edge.Below = append(out.Edge.Below, unit)
		case 0:
			out.Edge.At = append(out.Edge.At, unit)
		case 1:
			out.Edge.Above = append(out.Edge.Above, unit)
		}
		out.Units = append(out.Units, v)
	}
	return out, nil
}
