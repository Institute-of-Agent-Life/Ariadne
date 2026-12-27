package measure

import (
	"encoding/json"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Unclear says that nobody can tell whether something counts at all. The other
// statuses are those of the coding: labelled, undetermined, not covered and
// excluded.
const Unclear = "unclear"

// Why something is excluded, beside what the identity and the definition say.
const (
	filtered = "filtered"
	noIssue  = "no_issue"
	noRow    = "no_row"
)

// Reasons why a unit has no score.
const (
	NoLabels       = "not_covered"
	NotClear       = "unclear"
	HasOpen        = "undetermined"
	BelowThreshold = "below_threshold"
	Empty          = "no_records"
	Unsupported    = "bounds_unsupported"
)

// ItemState is what an item is by itself, whatever the others that speak for the same
// thing are.
type ItemState struct {
	Status string   `json:"status"`
	Labels []string `json:"labels"`
	Reason string   `json:"reason"` // why it is excluded
	Into   string   `json:"into"`   // the item that it was merged into
	Lacks  []string `json:"lacks"`  // what nobody knows of it
	// Conflict says that the members of its group do not agree, and that the
	// researcher has not said yet what holds.
	Conflict bool `json:"label_conflict"`
}

type Member struct {
	Item string `json:"item"`
	ItemState
}

// Entry is one thing that a denominator is about, with the items that speak for it.
type Entry struct {
	Object string   `json:"object"` // empty when nobody knows which it is
	Items  []Member `json:"items"`
	Status string   `json:"status"`
	Labels []string `json:"labels"`
	Reason string   `json:"reason"`
	Lacks  []string `json:"lacks"`
	Counts bool     `json:"counts"` // it is in the denominator
	Value  *string  `json:"value"`  // what it adds to the numerator
}

// Row is the result for one unit. Without a score it says why there is none.
type Row struct {
	Unit         string           `json:"unit"`
	Start        *time.Time       `json:"start"`
	End          *time.Time       `json:"end"`
	Days         []string         `json:"missing_days"`
	Assumption   bool             `json:"assumption"` // some days were not collected and it counts all the same
	Numerator    string           `json:"numerator"`
	Denominator  int              `json:"denominator"`
	Undetermined int              `json:"undetermined"`
	Share        *string          `json:"share"` // not reduced
	Score        *string          `json:"score"`
	Reasons      []string         `json:"reasons"`
	Missing      rawdata.Missing  `json:"missing"`
	Gap          []string         `json:"gap"` // items that nobody has judged
	Bounds       *Bounds          `json:"bounds"`
	Threshold    *rawdata.Verdict `json:"threshold"`
	Entries      []Entry          `json:"entries"`
	NoObject     []Member         `json:"no_object"` // items that speak for nothing that is counted
}

// Result is a measurement worked out.
type Result struct {
	Measurement *refs.Ref `json:"measurement"`
	Spec
	Rows   []Row    `json:"rows"`
	NoUnit []string `json:"no_unit"` // items that do not say of what unit they are, or such records
	// NoEvent are items that do not say when it was, or their record if the dataset
	// does not have it as it was at the time of the window.
	NoEvent []string      `json:"no_event"`
	Outside []string      `json:"outside"` // items in no window
	Edge    *rawdata.Edge `json:"edge"`
	// Lapsed are constraints about another snapshot, definition or label. They
	// were not used.
	Lapsed []Constraint `json:"lapsed"`

	parts    *parts
	states   map[string]*label // by item
	standing map[string]*standing
	used     []Constraint
	truth    *solved
	// What the rules could have made of an object, as far as it was worked out.
	sets    [][]string
	reached map[string][2]*big.Rat
}

// Compute works out a stored measurement. Whoever asks is shown what the rules made
// of its items.
func (s *Store) Compute(study refs.Study, by refs.Actor, measurement refs.Ref) (*Result, error) {
	out, err := s.result(study, measurement)
	return show(s, study, by, out, err)
}

// result works it out for this package, which shows no item of it.
func (s *Store) result(study refs.Study, measurement refs.Ref) (*Result, error) {
	x, err := s.measurement(study, measurement)
	if err != nil {
		return nil, err
	}
	out, err := s.compute(study, x.Spec)
	if isMissing(err) {
		return nil, refs.ErrDamaged // everything was there when it was stored
	}
	if err == nil {
		out.Measurement = &measurement
	}
	return out, err
}

func (s *Store) measurement(study refs.Study, ref refs.Ref) (x Measurement, err error) {
	err = s.Read(study, func(r *Reader) error { x, err = load[Measurement](r, "measurement", ref); return err })
	return x, err
}

// compute reads what a measurement names and counts. All of it is immutable, so
// it does not matter that it is not read at one time.
func (s *Store) compute(study refs.Study, x Spec) (*Result, error) {
	var p *parts
	err := s.Read(study, func(r *Reader) (err error) { p, err = r.parts(x); return err })
	if err != nil {
		return nil, err
	}
	given, err := s.labels(study, p.layer)
	if err != nil {
		return nil, err
	}
	var seen *watched
	joined := map[string][]string{}
	err = s.Raw.Read(study, func(r *rawdata.Reader) (err error) {
		if x.Window != nil {
			d, err := r.Dataset(x.Dataset)
			if err != nil {
				return err
			}
			name := func(unit string) string {
				if p.denominator.Per == Whole {
					return ""
				}
				return unit
			}
			q := rawdata.ObserveRequest{Dataset: x.Dataset, Windows: []refs.Ref{*x.Window}, Unit: name(p.denominator.Per), Events: map[string]time.Time{}}
			for _, e := range p.denominator.Events {
				q.Events[name(e.Unit)] = e.At
			}
			seen = &watched{changed: map[string]bool{}}
			if seen.Observed, err = r.Observe(q); err != nil {
				return err
			}
			if p.window.AsOf.Before(d.AsOf) {
				if err = seen.since(r, x.Dataset, p.window.AsOf); err != nil {
					return err
				}
			}
		}
		if p.denominator.Unit != PerRow {
			return nil
		}
		return r.JoinedRows(x.Dataset, func(j rawdata.JoinedRow) error {
			joined[j.Left] = append(joined[j.Left], j.Row)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return p.count(given, seen, joined)
}

// watched is what the window shows. Changed are records without a time or a unit that
// were collected again after the time of the window, or that the dataset has lost since.
type watched struct {
	*rawdata.Observed
	changed map[string]bool
}

func (w *watched) since(r *rawdata.Reader, dataset refs.Ref, at time.Time) error {
	then := map[string]bool{}
	err := r.Items(dataset, func(x rawdata.Item) error {
		was, ok := then[x.Record]
		then[x.Record] = (was || !ok) && !x.AvailableAt.After(at) && !x.ArrivedAt.After(at)
		return nil
	})
	for _, record := range slices.Concat(w.NoUnit, w.NoEvent) {
		if !then[record] {
			w.changed[record] = true
		}
	}
	return err
}

// standing is what one item of the dataset comes to.
type standing struct {
	Member
	item *coding.Item // nil if the dataset does not have it
	// labelled and own are what the snapshot says of its labels, whether or not it counts
	// and whatever becomes of its group.
	labelled bool
	own      []string
	split    bool // it stands for a group whose members say different things
	unjudged bool // it could count, and nobody gave it a label
	hangs    bool // only its labels tell the filter whether it counts
}

func (s *standing) exclude(why string) {
	s.Status, s.Reason, s.Labels = coding.Excluded, why, []string{}
}

// standings applies the identity, the definition and the filter to every item.
func (p *parts) standings(states map[string]*label, groups []settled) (map[string]*standing, error) {
	in := map[string]int{}
	for i, g := range p.identity.Groups {
		if g.Decision != coding.Keep {
			for _, item := range g.Members {
				in[item] = i
			}
		}
	}
	out := map[string]*standing{}
	for _, x := range p.frame.Items {
		s := &standing{Member: Member{x.ID, ItemState{Lacks: []string{}}}, item: x}
		out[x.ID] = s
		s.take(states[x.ID])
		i, grouped := in[x.ID]
		why := p.definition.Judgeable(x)
		switch {
		case grouped && p.identity.Groups[i].Decision == coding.Exclude:
			s.exclude(coding.Exclude)
		case grouped && *p.identity.Groups[i].Representative != x.ID:
			s.exclude(coding.Merge)
			s.Into = *p.identity.Groups[i].Representative
		case len(why) > 0:
			s.exclude(why[0])
		case grouped:
			p.merged(s, p.identity.Groups[i].Members, states, groups)
		}
		s.unjudged = s.Status == coding.NotCovered
		if s.Status == coding.Excluded || p.denominator.Filter == nil {
			continue
		}
		if err := p.filter(s); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func statusOf(x *label) string {
	switch {
	case x == nil:
		return coding.NotCovered
	case x.Status == coding.Returned:
		return coding.Undetermined
	}
	return x.Status
}

func (s *standing) take(x *label) {
	if s.be(statusOf(x), nil); s.Status == coding.Labelled {
		s.be(s.Status, x.Labels.IDs())
	}
	s.labelled, s.own = s.Status == coding.Labelled, s.Labels
}

func (s *standing) be(status string, labels []string) {
	s.Status, s.Labels = status, list(labels)
}

// merged takes the label of the representative if no member says otherwise. If one
// does, nobody knows what the group is until the researcher says so, and that
// holds as long as nothing about a member changes.
func (p *parts) merged(s *standing, members []string, states map[string]*label, groups []settled) {
	all := []coding.State{}
	for _, item := range members {
		x := states[item]
		if x == nil {
			all = append(all, coding.State{Key: coding.Key{Item: item, Definition: p.Definition}})
			continue
		}
		all = append(all, x.State)
		s.Conflict = s.Conflict || statusOf(x) != s.Status || !slices.Equal(x.Labels.IDs(), s.Labels)
	}
	if !s.Conflict {
		return
	}
	s.split = true
	s.be(coding.Undetermined, nil)
	b, _ := json.Marshal(all)
	sha := fs.Hash(b)
	for _, g := range groups {
		if g.Item != s.Item || g.Identity != *p.Identity || g.StateSHA256 != sha {
			continue
		}
		if s.Conflict = false; g.Claims == nil {
			s.be(coding.Undetermined, nil)
		} else {
			s.be(coding.Labelled, g.Claims.IDs())
		}
	}
}

// filter leaves out an item for which the condition does not hold. One that lacks
// what it asks for is neither in nor out.
func (p *parts) filter(s *standing) error {
	var templates func() ([]string, bool)
	if p.repeated != nil {
		templates = func() ([]string, bool) { return p.repeated.Captures[s.item.Capture.ID], true }
	}
	is, lacks, err := p.denominator.Filter.Ask(s.item, templates, func(label string) ruleset.Truth {
		switch {
		case s.Status != coding.Labelled:
			return ruleset.Unknown
		case slices.Contains(s.Labels, label):
			return ruleset.Yes
		}
		return ruleset.No
	})
	if err != nil {
		return err
	}
	switch is {
	case ruleset.No:
		s.exclude(filtered)
	case ruleset.Unknown:
		s.Status, s.Lacks, s.Labels = Unclear, list(lacks), []string{}
	}
	is, _, err = p.denominator.Filter.Ask(s.item, templates, nil)
	s.hangs = is == ruleset.Unknown
	return err
}

// objects names what an item speaks for in the denominator. Without a name there
// is a reason, or something that nobody knows.
func (p *parts) objects(s *standing, joined map[string][]string) (names []string, reason, lacks string) {
	if s.item == nil {
		return []string{s.Item}, "", ""
	}
	switch p.denominator.Unit {
	case PerAccount:
		if s.item.Account == "" {
			return nil, "", "account"
		}
		return []string{s.item.Account}, "", ""
	case PerIssue:
		return p.about[version{s.item.Record, s.item.Version}], noIssue, ""
	case PerRow:
		return joined[s.Item], noRow, ""
	}
	return []string{s.item.Record}, "", ""
}

// place is a unit with the items that it has in its time.
type place struct {
	unit  string
	seen  *rawdata.Observation
	items []string
}

func (p *parts) places(out *Result, seen *watched) []place {
	list := []place{}
	if seen != nil {
		inside := map[string]bool{}
		for i := range seen.Windows {
			o := &seen.Windows[i]
			unit := o.Unit
			if p.denominator.Per == Whole {
				unit = Whole
			}
			list = append(list, place{unit, o, o.Items})
			for _, id := range o.Items {
				inside[id] = true
			}
		}
		out.NoUnit = p.itemsOf(seen, seen.NoUnit, func(x *coding.Item) bool { return p.unitIn(x) == "" })
		out.NoEvent = p.itemsOf(seen, seen.NoEvent, func(x *coding.Item) bool { return x.EventAt == nil })
		for _, x := range p.frame.Items {
			if !inside[x.ID] {
				out.Outside = append(out.Outside, x.ID)
			}
		}
		return list
	}
	at := map[string]int{}
	for _, x := range p.frame.Items {
		unit := Whole
		if p.denominator.Per != Whole {
			unit = x.Column(p.denominator.Per)
		}
		if unit == "" {
			out.NoUnit = append(out.NoUnit, x.ID)
			continue
		}
		i, ok := at[unit]
		if !ok {
			i = len(list)
			at[unit], list = i, append(list, place{unit: unit})
		}
		list[i].items = append(list[i].items, x.ID)
	}
	slices.SortFunc(list, func(a, b place) int { return strings.Compare(a.unit, b.unit) })
	return list
}

// unitIn reads the unit of an item as a window does: from the cell, also in a column of
// the name that otherwise stands for the source of the batch.
func (p *parts) unitIn(x *coding.Item) string {
	if v := x.Values[p.denominator.Per]; v.Missing == "" {
		return v.Raw
	}
	return ""
}

// itemsOf lists the items of some records that lack something. A record that has none, or
// that is not what it was, gives its own name.
func (p *parts) itemsOf(seen *watched, records []string, lacks func(*coding.Item) bool) []string {
	of, out := map[string][]string{}, []string{}
	for _, x := range p.frame.Items {
		if !seen.changed[x.Record] && lacks(x) {
			of[x.Record] = append(of[x.Record], x.ID)
		}
	}
	for _, record := range records {
		if out = append(out, of[record]...); len(of[record]) == 0 {
			out = append(out, record)
		}
	}
	return out
}

// astray says whether a record of which the time or the unit is not known could be one
// of an empty window. Then nobody can say that there was none. What a changed record was
// at the time of the window is not worked out again, so it could be in any of them. That
// makes some windows unknown that were empty for certain.
func (p *parts) astray(seen *watched, o *rawdata.Observation) bool {
	if len(seen.changed) > 0 {
		return true
	}
	left := map[string]bool{} // by record, whether its time is not known either
	for _, record := range seen.NoUnit {
		left[record] = false
	}
	for _, record := range seen.NoEvent {
		left[record] = true
	}
	for _, x := range p.frame.Items {
		anytime, ok := left[x.Record]
		if !ok {
			continue
		}
		if unit := p.unitIn(x); p.denominator.Per != Whole && unit != "" && unit != o.Unit {
			continue
		}
		if anytime || x.EventAt == nil || !x.EventAt.Before(o.Start) && x.EventAt.Before(o.End) {
			return true
		}
	}
	return false
}

func (p *parts) count(given *labels, seen *watched, joined map[string][]string) (*Result, error) {
	out := &Result{Spec: p.Spec, Rows: []Row{}, NoUnit: []string{}, NoEvent: []string{}, Outside: []string{}, parts: p, states: map[string]*label{}}
	for i := range given.States {
		out.states[given.States[i].Item] = &given.States[i]
	}
	var err error
	if out.standing, err = p.standings(out.states, given.Groups); err != nil {
		return nil, err
	}
	places := p.places(out, seen)
	for _, at := range places {
		row := Row{Unit: at.unit, Days: []string{}, Reasons: []string{}, Gap: []string{}}
		row.Entries, row.NoObject = p.entries(at.items, out.standing, joined)
		if o := at.seen; o != nil {
			row.Days, row.Assumption = o.Missing, o.Assumption
			if o.Excluded != "event_missing" {
				row.Start, row.End = &o.Start, &o.End
			}
		}
		out.Rows = append(out.Rows, row)
	}
	if err = out.thresholds(); err != nil {
		return nil, err
	}
	out.used, out.Lapsed = p.policy.hold(p.Spec)
	out.truth = out.solve()
	for i := range out.Rows {
		o := places[i].seen
		none := rawdata.NotApplicable // everything that there is was taken out
		if o != nil && o.CountMissing != "" {
			none = o.CountMissing
		}
		if none == rawdata.TrueZero && p.astray(seen, o) {
			none = rawdata.Unknown
		}
		out.total(&out.Rows[i], o, none)
	}
	return out, nil
}

// entries joins the items of a unit into what is counted. Aside are those that speak
// for nothing of that kind.
func (p *parts) entries(items []string, all map[string]*standing, joined map[string][]string) (out []Entry, aside []Member) {
	of, order := map[string][]*standing{}, []string{}
	out, aside = []Entry{}, []Member{}
	for _, id := range items {
		s := all[id]
		if s == nil { // the window shows an earlier capture than the dataset
			s = &standing{Member: Member{id, ItemState{Status: coding.NotCovered, Labels: []string{}, Lacks: []string{}}}, unjudged: true}
			all[id] = s
		}
		names, reason, lacks := p.objects(s, joined)
		switch {
		case len(names) > 0:
		case lacks != "":
			out = append(out, p.nameless(*s, lacks))
		default:
			if s.Status != coding.Excluded {
				s.exclude(reason)
			}
			aside = append(aside, s.Member)
		}
		for _, n := range names {
			if of[n] == nil {
				order = append(order, n)
			}
			of[n] = append(of[n], s)
		}
	}
	for _, n := range order {
		out = append(out, p.entry(n, of[n]))
	}
	return out, aside
}

// nameless is an item of which nobody knows for what it speaks.
func (p *parts) nameless(s standing, lacks string) Entry {
	if s.Lacks = append(slices.Clone(s.Lacks), lacks); s.Status == coding.Excluded {
		return p.entry("", []*standing{&s})
	}
	return Entry{Items: []Member{s.Member}, Status: Unclear, Labels: []string{}, Lacks: s.Lacks}
}

// entry says what several items come to together: an object has a label if one of
// them has it. As long as one is not judged the object is not either, whatever
// the others say.
func (p *parts) entry(object string, of []*standing) Entry {
	e := Entry{Object: object, Items: []Member{}, Labels: []string{}, Lacks: []string{}}
	has, left := map[string]bool{}, ""
	for _, s := range of {
		e.Items = append(e.Items, s.Member)
		has[s.Status] = true
		if s.Status == coding.Excluded && left == "" {
			left = s.Reason
		}
		e.Lacks, e.Labels = append(e.Lacks, s.Lacks...), append(e.Labels, s.Labels...)
	}
	slices.Sort(e.Lacks)
	slices.Sort(e.Labels)
	e.Lacks, e.Labels = slices.Compact(e.Lacks), slices.Compact(e.Labels)
	value, yes := p.value(e.Labels)
	switch {
	case has[Unclear]:
		e.Status = Unclear
	case has[coding.NotCovered]:
		e.Status = coding.NotCovered
	case has[coding.Undetermined] && !(p.Score.Aggregate == Share && yes): // one item with the label is enough for a share
		e.Status = coding.Undetermined
	case has[coding.Labelled]:
		e.Status = coding.Labelled
		v := decimal(value)
		e.Value = &v
	default:
		e.Status, e.Reason = coding.Excluded, left
	}
	e.Counts = one(e.Status, coding.Labelled, coding.NotCovered) || e.Status == coding.Undetermined && p.policy.Kind != Without
	return e
}

// value is what some labels add to the numerator.
func (p *parts) value(labels []string) (sum *big.Rat, yes bool) {
	sum = new(big.Rat)
	for _, w := range p.Score.Weights {
		if slices.Contains(labels, w.Label) {
			x, _ := number(w.Weight)
			sum.Add(sum, x)
			yes = true
		}
	}
	if yes && p.Score.Aggregate == Share {
		sum.SetInt64(1)
	}
	return sum, yes
}

// thresholds counts what each unit has, before and after the steps that take
// something out of it. What is left is just what the denominator counts.
func (r *Result) thresholds() error {
	t := r.parts.denominator.Threshold
	if t == nil {
		return nil
	}
	units, steps, at := map[string][]string{}, []rawdata.Step{}, map[string]int{}
	for _, row := range r.Rows {
		units[row.Unit] = []string{}
		for _, e := range row.Entries {
			if e.Object == "" {
				continue // it can be one of the others
			}
			if units[row.Unit] = append(units[row.Unit], e.Object); e.Counts {
				continue
			}
			step := e.Reason
			switch e.Status {
			case coding.Undetermined:
				step = Without
			case Unclear:
				step = Unclear
			}
			i, ok := at[step]
			if !ok {
				i = len(steps)
				at[step], steps = i, append(steps, rawdata.Step{Name: step, Removed: map[string][]string{}})
			}
			steps[i].Removed[row.Unit] = append(steps[i].Removed[row.Unit], e.Object)
		}
	}
	report, err := t.Apply(units, steps)
	if err != nil {
		return err
	}
	for i := range r.Rows {
		for k := range report.Units {
			if report.Units[k].Unit == r.Rows[i].Unit {
				r.Rows[i].Threshold = &report.Units[k]
			}
		}
	}
	r.Edge = &report.Edge
	return nil
}

// total sums a unit up. It has a score only when everything that counts is known. None
// is what it means that a unit has nothing.
func (r *Result) total(row *Row, seen *rawdata.Observation, none rawdata.Missing) {
	sum, clear := new(big.Rat), true
	policy := r.parts.policy.Kind
	missed := map[string]bool{}
	for _, e := range row.Entries {
		if e.Counts {
			row.Denominator++
		}
		switch e.Status {
		case coding.Labelled:
			x, _ := new(big.Rat).SetString(*e.Value)
			sum.Add(sum, x)
		case coding.Undetermined:
			row.Undetermined++
		case Unclear:
			clear = false
		}
		for _, m := range e.Items {
			if m.Status != coding.Excluded && r.standing[m.Item].unjudged && !missed[m.Item] {
				missed[m.Item], row.Gap = true, append(row.Gap, m.Item)
			}
		}
	}
	row.Numerator = decimal(sum)
	no := func(reason string, missing rawdata.Missing) {
		if row.Reasons = append(row.Reasons, reason); row.Missing == "" {
			row.Missing = missing
		}
	}
	if seen != nil && seen.Excluded != "" {
		missing := rawdata.NotCollected
		if seen.Excluded == "event_missing" {
			missing = rawdata.Unknown
		}
		no(seen.Excluded, missing)
	}
	if !clear {
		no(NotClear, rawdata.Unknown) // so nobody can tell either what a threshold would say
	}
	if row.Threshold != nil && !row.Threshold.Eligible {
		no(BelowThreshold, rawdata.NotApplicable)
	}
	if len(row.Gap) > 0 {
		no(NoLabels, rawdata.NotCollected)
	}
	if row.Denominator == 0 && clear && (r.Score.Missing != Zero || none != rawdata.TrueZero) {
		no(Empty, none)
	}
	complete, open := len(row.Reasons) == 0, row.Undetermined > 0 && policy != Without
	if open {
		no(HasOpen, rawdata.Unknown)
	}
	if r.truth.wrong { // whatever this unit has, the measurement has no numbers
		no(Contradiction, rawdata.Unknown)
		row.Bounds = &Bounds{Unknown: len(r.group(row).open), Used: r.used, Note: contradiction}
		return
	}
	if open && policy == Bound && complete {
		r.bound(row)
	}
	if open || !complete {
		return
	}
	if r.Score.Aggregate == Share {
		share := decimal(sum) + "/" + big.NewInt(int64(row.Denominator)).String()
		row.Share = &share
	}
	score := decimal(r.score(sum, row.Denominator))
	row.Score = &score
}

// score turns a sum into what the measurement reports. The other direction of a
// share is the share of all others.
func (r *Result) score(sum *big.Rat, n int) *big.Rat {
	out := new(big.Rat).Set(sum)
	if r.Score.Aggregate != Sum {
		out.Quo(out, big.NewRat(int64(n), 1))
	}
	switch {
	case r.Score.Direction == "+":
	case r.Score.Aggregate == Share:
		out.Sub(big.NewRat(1, 1), out)
	default:
		out.Neg(out)
	}
	return out
}
