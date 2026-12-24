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

// Entry is one thing that a denominator is about, with the items that speak for it.
type Entry struct {
	Object string   `json:"object"`
	Items  []string `json:"items"`
	Status string   `json:"status"`
	Labels []string `json:"labels"`
	Reason string   `json:"reason"` // why it is excluded
	Lacks  []string `json:"lacks"`  // what nobody knows of it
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
}

// Result is a measurement worked out.
type Result struct {
	Measurement *refs.Ref `json:"measurement"`
	Spec
	Rows    []Row         `json:"rows"`
	NoUnit  []string      `json:"no_unit"` // items that do not say of what unit they are
	Outside []string      `json:"outside"` // items in no window
	Edge    *rawdata.Edge `json:"edge"`
	// Lapsed are constraints about another snapshot, definition or label. They
	// were not used.
	Lapsed []Constraint `json:"lapsed"`

	parts    *parts
	given    *labels
	standing map[string]*standing
}

// Compute works out a stored measurement. Whoever asks is shown what the rules made
// of its items.
func (s *Store) Compute(study refs.Study, by refs.Actor, measurement refs.Ref) (*Result, error) {
	out, err := s.result(study, measurement)
	if err != nil {
		return nil, err
	}
	return show(s, study, by, out, out.told(shownIn(out.Rows...)))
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
	var seen *rawdata.Observed
	joined := map[string][]string{}
	err = s.Raw.Read(study, func(r *rawdata.Reader) (err error) {
		if x.Window != nil {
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
			if seen, err = r.Observe(q); err != nil {
				return err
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

// standing is what one item of the dataset comes to.
type standing struct {
	id     string
	item   *coding.Item // nil if the dataset does not have it
	status string
	labels []string
	reason string
	lacks  []string
	into   string // the item that stands for it
	// without says that the filter leaves it out whatever its labels are.
	without bool
}

// standings applies the identity, the definition and the filter to every item.
func (p *parts) standings(given *labels) (map[string]*standing, error) {
	states, in := map[string]*label{}, map[string]int{}
	for i := range given.States {
		states[given.States[i].Item] = &given.States[i]
	}
	for i, g := range p.identity.Groups {
		if g.Decision != coding.Keep {
			for _, item := range g.Members {
				in[item] = i
			}
		}
	}
	out := map[string]*standing{}
	for _, x := range p.frame.Items {
		s := &standing{id: x.ID, item: x, labels: []string{}}
		out[x.ID] = s
		i, grouped := in[x.ID]
		why := p.definition.Judgeable(x)
		switch {
		case grouped && p.identity.Groups[i].Decision == coding.Exclude:
			s.status, s.reason = coding.Excluded, coding.Exclude
		case grouped && *p.identity.Groups[i].Representative != x.ID:
			s.status, s.reason, s.into = coding.Excluded, coding.Merge, *p.identity.Groups[i].Representative
		case len(why) > 0:
			s.status, s.reason = coding.Excluded, why[0]
		case grouped:
			p.merged(s, p.identity.Groups[i].Members, states, given.Groups)
		default:
			s.take(states[x.ID])
		}
		if s.status == coding.Excluded || p.denominator.Filter == nil {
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
	if s.status = statusOf(x); s.status == coding.Labelled {
		s.labels = x.Labels.IDs()
	}
}

// merged takes the label of the representative if no member says otherwise. If one
// does, nobody knows what the group is until the researcher says so, and that
// holds as long as nothing about a member changes.
func (p *parts) merged(s *standing, members []string, states map[string]*label, groups []settled) {
	s.take(states[s.id])
	conflict, all := false, []coding.State{}
	for _, item := range members {
		x := states[item]
		if x == nil {
			all = append(all, coding.State{Key: coding.Key{Item: item, Definition: p.Definition}})
			continue
		}
		all = append(all, x.State)
		conflict = conflict || statusOf(x) != s.status || !slices.Equal(x.Labels.IDs(), s.labels)
	}
	if !conflict {
		return
	}
	s.status, s.labels = coding.Undetermined, []string{}
	b, _ := json.Marshal(all)
	sha := fs.Hash(b)
	for _, g := range groups {
		if g.Item == s.id && g.Identity == *p.Identity && g.StateSHA256 == sha {
			s.status, s.labels = coding.Labelled, g.Claims.IDs()
			if g.Claims == nil {
				s.status = coding.Undetermined
			}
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
		case s.status != coding.Labelled:
			return ruleset.Unknown
		case slices.Contains(s.labels, label):
			return ruleset.Yes
		}
		return ruleset.No
	})
	switch is {
	case ruleset.No:
		s.status, s.reason, s.labels = coding.Excluded, filtered, []string{}
		is, _, err = p.denominator.Filter.Ask(s.item, templates, nil)
		s.without = is == ruleset.No
	case ruleset.Unknown:
		s.status, s.lacks, s.labels = Unclear, lacks, []string{}
	}
	return err
}

// objects names what an item speaks for in the denominator. Without a name there
// is a reason, or something that nobody knows.
func (p *parts) objects(s *standing, joined map[string][]string) (names []string, reason, lacks string) {
	if s.item == nil {
		return []string{s.id}, "", ""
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
		return joined[s.id], noRow, ""
	}
	return []string{s.item.Record}, "", ""
}

// place is a unit with the items that it has in its time.
type place struct {
	unit  string
	seen  *rawdata.Observation
	items []string
}

func (p *parts) places(out *Result, seen *rawdata.Observed) []place {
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
		out.NoUnit = append(out.NoUnit, seen.NoUnit...)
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

func (p *parts) count(given *labels, seen *rawdata.Observed, joined map[string][]string) (*Result, error) {
	out := &Result{Spec: p.Spec, Rows: []Row{}, NoUnit: []string{}, Outside: []string{}, Lapsed: []Constraint{}, parts: p, given: given}
	var err error
	if out.standing, err = p.standings(given); err != nil {
		return nil, err
	}
	places := p.places(out, seen)
	for _, at := range places {
		row := Row{Unit: at.unit, Days: []string{}, Reasons: []string{}, Gap: []string{}, Entries: p.entries(at.items, out.standing, joined)}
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
	constraints := out.constraints()
	for i := range out.Rows {
		out.total(&out.Rows[i], places[i].seen, constraints)
	}
	return out, nil
}

// entries joins the items of a unit into what is counted.
func (p *parts) entries(items []string, all map[string]*standing, joined map[string][]string) []Entry {
	of, order := map[string][]*standing{}, []string{}
	out := []Entry{}
	for _, id := range items {
		s := all[id]
		if s == nil { // the window shows an earlier capture than the dataset
			s = &standing{id: id, status: coding.NotCovered, labels: []string{}}
			all[id] = s
		}
		names, reason, lacks := p.objects(s, joined)
		if len(names) == 0 {
			e := Entry{Object: id, Items: []string{id}, Status: coding.Excluded, Labels: []string{}, Reason: reason, Lacks: []string{}}
			if s.status == coding.Excluded {
				e.Reason = s.reason
			} else if lacks != "" {
				e.Status, e.Lacks = Unclear, []string{lacks}
			}
			out = append(out, e)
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
	return out
}

// entry says what several items come to together: an object has a label if one of
// them has it. As long as one is not judged the object is not either, whatever
// the others say.
func (p *parts) entry(object string, of []*standing) Entry {
	e := Entry{Object: object, Items: []string{}, Labels: []string{}, Lacks: []string{}}
	has, left := map[string]bool{}, ""
	for _, s := range of {
		e.Items = append(e.Items, s.id)
		has[s.status] = true
		if s.status == coding.Excluded && left == "" {
			left = s.reason
		}
		e.Lacks, e.Labels = append(e.Lacks, s.lacks...), append(e.Labels, s.labels...)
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
// something out of it.
func (r *Result) thresholds() error {
	t := r.parts.denominator.Threshold
	if t == nil {
		return nil
	}
	units, steps, at := map[string][]string{}, []rawdata.Step{}, map[string]int{}
	for _, row := range r.Rows {
		units[row.Unit] = []string{}
		for _, e := range row.Entries {
			units[row.Unit] = append(units[row.Unit], e.Object)
			if e.Status != coding.Excluded {
				continue
			}
			i, ok := at[e.Reason]
			if !ok {
				i = len(steps)
				at[e.Reason], steps = i, append(steps, rawdata.Step{Name: e.Reason, Removed: map[string][]string{}})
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

// total sums a unit up. It has a score only when everything that counts is known.
func (r *Result) total(row *Row, seen *rawdata.Observation, constraints []Constraint) {
	sum, clear := new(big.Rat), true
	policy := r.parts.policy.Kind
	for _, e := range row.Entries {
		switch e.Status {
		case coding.Labelled:
			row.Denominator++
			x, _ := new(big.Rat).SetString(*e.Value)
			sum.Add(sum, x)
		case coding.Undetermined:
			if row.Undetermined++; policy != Without {
				row.Denominator++
			}
		case coding.NotCovered:
			row.Denominator++
			for _, id := range e.Items {
				if r.standing[id].status == coding.NotCovered {
					row.Gap = append(row.Gap, id)
				}
			}
		case Unclear:
			clear = false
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
	if row.Threshold != nil && !row.Threshold.Eligible {
		no(BelowThreshold, rawdata.NotApplicable)
	}
	if len(row.Gap) > 0 {
		no(NoLabels, rawdata.NotCollected)
	}
	if !clear {
		no(NotClear, rawdata.Unknown)
	}
	if row.Denominator == 0 && clear {
		missing := rawdata.NotApplicable
		if seen != nil && len(row.Entries) == 0 && seen.CountMissing != "" {
			missing = seen.CountMissing
		}
		if r.Score.Missing != Zero || missing != rawdata.TrueZero {
			no(Empty, missing)
		}
	}
	complete := len(row.Reasons) == 0
	if row.Undetermined > 0 && policy != Without {
		no(HasOpen, rawdata.Unknown)
		if policy == Bound && complete {
			r.bound(row, sum, constraints)
		}
		return
	}
	if !complete {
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
