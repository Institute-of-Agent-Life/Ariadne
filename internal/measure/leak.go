package measure

import (
	"cmp"
	"encoding/json"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Ways in which what is to be predicted can be known already.
const (
	AlreadyHappened = "target_already_happened"
	AfterTarget     = "after_target"
	LateFeature     = "late_feature"
	Backfilled      = "backfilled"
	TargetInText    = "target_in_text"
	NearDuplicate   = "near_duplicate_of_train"
	Unverified      = "unverified" // some time is not known, which is no clearance
)

// How the values of several items become the one that a unit has. A share is no such
// thing, and last is the item that was collected last.
const (
	OnlyOne  = "one"
	Least    = "min"
	Greatest = "max"
	Count    = "count"
	Last     = "last"
)

// near is how alike two texts are that count as one.
const near = 0.8

// Predicted is a unit with the item that its prediction is about.
type Predicted struct {
	Unit string     `json:"unit"`
	Item string     `json:"item"`
	At   *time.Time `json:"prediction_at"` // nothing is clear of a unit without it
}

// Taken is an item that a unit has a value from.
type Taken struct {
	Unit string `json:"unit"`
	Item string `json:"item"`
}

type Feature struct {
	Name      string   `json:"name"`
	Dataset   refs.Ref `json:"dataset"`
	Field     string   `json:"field"`
	Aggregate string   `json:"aggregate"`
	Used      []Taken  `json:"used"` // all items that the value of a unit is made of
}

type Target struct {
	Dataset  refs.Ref `json:"dataset"`
	Field    string   `json:"field"`
	AtField  string   `json:"at_field"` // when it happened
	Used     []Taken  `json:"used"`
	Patterns []string `json:"patterns"` // RE2, of words that tell the target
}

// LeakSpec says what is predicted, when, and from what.
type LeakSpec struct {
	Prediction struct {
		Dataset refs.Ref    `json:"dataset"`
		Units   []Predicted `json:"units"`
	} `json:"prediction"`
	Target   Target    `json:"target"`
	Features []Feature `json:"features"`
	Train    refs.Ref  `json:"train"` // a dataset, or an opened set that is not for checking
}

type LeakRequest struct {
	RequestID string `json:"request_id"`
	LeakSpec
}

// Hit is one leak. Used is the capture that a value was taken from and Start the
// one since which it has not changed. Against is the capture that tells of the leak:
// that of the target, of the training, or an earlier one with another value.
type Hit struct {
	Unit      string        `json:"unit"`
	Kind      string        `json:"kind"`
	Feature   string        `json:"feature"`
	Item      string        `json:"item"`
	Used      *refs.Ref     `json:"used"`
	Start     *refs.Ref     `json:"start"`
	Against   *refs.Ref     `json:"against"`
	VisibleAt *time.Time    `json:"visible_at"`
	TargetAt  *time.Time    `json:"target_at"`
	Span      *library.Span `json:"span"` // of the words that tell the target
	Train     string        `json:"train"`
	Sim       *float64      `json:"sim"`
}

// Cleared is a value that the masked file does not have.
type Cleared struct {
	Unit    string          `json:"unit"`
	Feature string          `json:"feature"`
	Missing rawdata.Missing `json:"missing"`
}

// Absent is an item without a value that can be used. What is made of it is empty in
// both files, and never nought.
type Absent struct {
	Unit    string          `json:"unit"`
	Feature string          `json:"feature"` // or the target
	Item    string          `json:"item"`
	Missing rawdata.Missing `json:"missing"`
	Text    string          `json:"text"`
}

const (
	noValue  = "这一条没有值，不当成零"
	noNumber = "这一条的值不能当数字用，不当成零"
	noUnit   = "这个特征用到的值单位不同，没有换算依据，不放在一起算"
)

// LeakCheck is the result of a check. The two files are kept under their digests.
type LeakCheck struct {
	Schema string `json:"schema"`
	LeakSpec
	Hits         []Hit     `json:"hits"`
	Cleared      []Cleared `json:"cleared"`
	Absent       []Absent  `json:"absent"`
	Removed      []string  `json:"removed"` // units
	BeforeSHA256 string    `json:"before_sha256"`
	AfterSHA256  string    `json:"after_sha256"`
	Restricted   bool      `json:"restricted"`
	Text         string    `json:"text"`
}

const restricted = "有泄题，未屏蔽的版本不能用来说明预测能力，只能用屏蔽后的版本"

// CheckLeaks looks for what a prediction could not have known. It stores the table
// as it is and with all of that taken out.
func (s *Store) CheckLeaks(study refs.Study, by refs.Actor, q LeakRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	if done, ok, err := s.Journal.Answered(s.request(study, by, q.RequestID, "leakcheck", q)); err != nil {
		return refs.Object{}, err
	} else if ok {
		return sole(done, "leakcheck")
	}
	out, before, after, err := s.leaks(study, q.LeakSpec)
	for _, b := range [][]byte{before, after} {
		if err == nil {
			_, err = s.keep(study, b)
		}
	}
	if err != nil {
		return refs.Object{}, err
	}
	return s.put(study, by, library.Head{RequestID: q.RequestID}, "leakcheck", q, func(*Reader, *refs.Tx) (any, error) { return out, nil })
}

func (s *Store) leakCheck(study refs.Study, check refs.Ref) (x LeakCheck, err error) {
	err = s.Read(study, func(r *Reader) error { x, err = load[LeakCheck](r, "leakcheck", check); return err })
	return x, err
}

// LeakTables reads the two files of a check.
func (s *Store) LeakTables(study refs.Study, check refs.Ref) (before, after []byte, err error) {
	x, err := s.leakCheck(study, check)
	if err != nil {
		return nil, nil, err
	}
	if before, err = s.kept(study, x.BeforeSHA256); err != nil {
		return nil, nil, err
	}
	if after, err = s.kept(study, x.AfterSHA256); err != nil {
		return nil, nil, err // one without the other would hide the leaks
	}
	return before, after, nil
}

// CompareLeaks accepts two runs as a comparison of the table before and after
// masking.
func (s *Store) CompareLeaks(study refs.Study, check, before, after refs.Ref) (*Compared, error) {
	x, err := s.leakCheck(study, check)
	if err != nil {
		return nil, err
	}
	return s.alike(study, x.BeforeSHA256, x.AfterSHA256, before, after)
}

func (q *LeakSpec) check() ([]*regexp.Regexp, error) {
	units, names := map[string]bool{}, map[string]bool{"unit": true, targetName: true}
	q.Prediction.Units = slices.Clone(q.Prediction.Units) // the request stays what it was
	for i, u := range q.Prediction.Units {
		if blank(u.Unit) || units[u.Unit] {
			return nil, invalid("prediction.units")
		}
		if units[u.Unit] = true; u.At != nil && u.At.IsZero() {
			q.Prediction.Units[i].At = nil
		}
	}
	if len(units) == 0 {
		return nil, invalid("prediction.units")
	}
	taken := func(field string, used []Taken, several bool) error {
		seen := map[Taken]bool{}
		for _, x := range used {
			what := x
			if !several {
				what.Item = ""
			}
			if !units[x.Unit] || seen[what] {
				return invalid(field)
			}
			seen[what] = true
		}
		return nil
	}
	for _, f := range q.Features {
		if blank(f.Name) || names[f.Name] || blank(f.Field) {
			return nil, invalid("features")
		}
		if names[f.Name] = true; !one(f.Aggregate, OnlyOne, Mean, Sum, Least, Greatest, Count, Last) {
			return nil, invalid("features.aggregate")
		}
		if err := taken("features.used", f.Used, f.Aggregate != OnlyOne); err != nil {
			return nil, err
		}
	}
	if len(q.Features) == 0 {
		return nil, invalid("features")
	}
	if blank(q.Target.Field) || blank(q.Target.AtField) {
		return nil, invalid("target")
	}
	patterns := []*regexp.Regexp{}
	for _, x := range q.Target.Patterns {
		p, err := regexp.Compile(x)
		if err != nil || p.MatchString("") {
			return nil, invalid("target.patterns")
		}
		patterns = append(patterns, p)
	}
	return patterns, taken("target.used", q.Target.Used, false)
}

// capture is a row in the history of a record, or its deletion, which says nothing.
type capture struct {
	ref       refs.Ref
	says      map[string]rawdata.Sense // by the schema of its own batch
	alone     bool                     // nobody knows other captures of the record
	available time.Time
	arrived   time.Time
	place     int // among all that arrived
}

// known is when the study could know of it. One that claims to be old counts from its
// arrival.
func (c *capture) known() *time.Time {
	if c.arrived.After(c.available) {
		return &c.arrived
	}
	return &c.available
}

// order is that of the dataset, whose last state of a record goes by it too.
func (c *capture) order(o capture) int {
	last := func(gone bool) int {
		if gone {
			return 0
		}
		return 1
	}
	return cmp.Or(c.available.Compare(o.available), c.arrived.Compare(o.arrived), last(c.says == nil)-last(o.says == nil), c.place-o.place)
}

// source is what a check has to know of a dataset.
type source struct {
	rows    map[string]rawdata.Record // by item
	history map[string][]capture      // by record, in the order of collection
	columns map[string]bool           // that its batches have
}

func (s *Store) leaks(study refs.Study, q LeakSpec) (*LeakCheck, []byte, []byte, error) {
	patterns, err := q.check()
	if err != nil {
		return nil, nil, nil, err
	}
	train, only := q.Train, map[string]bool(nil)
	if q.Train.Kind == "coding_set" {
		err = s.Read(study, func(r *Reader) error {
			if _, err := load[coding.Set](r, "coding_set", q.Train); err != nil {
				return err
			}
			x, err := r.Set(q.Train.ID)
			if err != nil {
				return err
			}
			// To find a text near a case would tell that it is one.
			if x.Role == coding.Check || x.Details == nil {
				return refuse("train_is_check_set")
			}
			only = map[string]bool{}
			for _, c := range x.Details.Items {
				only[c.Item] = true
			}
			train = x.Dataset
			return nil
		})
		if err != nil {
			return nil, nil, nil, err
		}
	}
	c := checker{LeakSpec: q, patterns: patterns}
	err = s.Raw.Read(study, func(r *rawdata.Reader) error {
		c.sources, c.train = map[refs.Ref]*source{}, []rawdata.Record{}
		used := map[refs.Ref][]Taken{q.Target.Dataset: q.Target.Used}
		for _, u := range q.Prediction.Units {
			used[q.Prediction.Dataset] = append(used[q.Prediction.Dataset], Taken{u.Unit, u.Item})
		}
		for _, f := range q.Features {
			used[f.Dataset] = append(used[f.Dataset], f.Used...)
		}
		for dataset, list := range used {
			x, err := follow(r, dataset, list)
			if err != nil {
				return err
			}
			c.sources[dataset] = x
		}
		collected := func(dataset refs.Ref, field string) bool { return c.sources[dataset].columns[field] }
		if !collected(q.Target.Dataset, q.Target.Field) || !collected(q.Target.Dataset, q.Target.AtField) {
			return invalid("target")
		}
		for _, f := range q.Features {
			if !collected(f.Dataset, f.Field) {
				return invalid("features.field")
			}
		}
		return r.Records(train, func(x rawdata.Record) error {
			if x.TextMissing == "" && (only == nil || only[x.Item.Item]) {
				c.train = append(c.train, x)
			}
			return nil
		})
	})
	if err != nil {
		return nil, nil, nil, err
	}
	return c.run()
}

// follow reads the items that somebody took values from, and all that the dataset
// has seen of their records.
func follow(r *rawdata.Reader, dataset refs.Ref, used []Taken) (*source, error) {
	out := &source{map[string]rawdata.Record{}, map[string][]capture{}, map[string]bool{}}
	want := map[string]bool{}
	for _, x := range used {
		want[x.Item] = true
	}
	d, err := r.Dataset(dataset)
	if err != nil {
		return nil, err
	}
	records := map[string]bool{}
	err = r.Records(dataset, func(x rawdata.Record) error {
		if want[x.Item.Item] {
			out.rows[x.Item.Item], records[x.Record] = x, true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(out.rows) != len(want) {
		return nil, refs.ErrNotFound
	}
	senses := map[string]func(map[string]string) map[string]rawdata.Sense{} // by batch
	for _, ref := range d.Schemas {
		x, err := r.Fields(ref)
		if err != nil {
			return nil, err
		}
		if senses[ref.ID], err = x.Senses(); err != nil {
			return nil, err
		}
		for name := range x.Columns {
			out.columns[name] = true
		}
	}
	n := 0
	add := func(record string, c capture) {
		n++
		if c.place = n; records[record] && !c.known().After(d.AsOf) {
			out.history[record] = append(out.history[record], c)
		}
	}
	arrival, batches := map[string]rawdata.Batch{}, slices.Clone(d.Batches)
	for _, ref := range batches {
		if arrival[ref.ID], err = r.Batch(ref); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(batches, func(a, b refs.Ref) int {
		x, y := arrival[a.ID], arrival[b.ID]
		return cmp.Or(x.ArrivedAt.Compare(y.ArrivedAt), x.Arrival-y.Arrival)
	})
	for _, batch := range batches {
		err = r.Deletions(batch, func(ref refs.Ref, x rawdata.Deletion) error {
			add(x.Record, capture{ref: ref, available: x.AvailableAt, arrived: x.ArrivedAt})
			return nil
		})
		if err != nil {
			return nil, err
		}
		err = r.Captures(batch, func(ref refs.Ref, x rawdata.Capture) error {
			if records[x.Record] {
				add(x.Record, capture{ref: ref, says: senses[batch.ID](x.Values), alone: x.NoReliableID, available: x.AvailableAt, arrived: x.ArrivedAt})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for _, h := range out.history {
		slices.SortFunc(h, func(a, b capture) int { return a.order(b) })
	}
	return out, nil
}

// span is how long a value has been what it is. A value that went away and came back
// counts from when it came back.
type span struct {
	used, start capture
	before      []capture
}

func (s *source) span(x rawdata.Record, field string) (out span, ok bool) {
	h := s.history[x.Record]
	at := slices.IndexFunc(h, func(c capture) bool { return c.ref == x.Capture })
	if at < 0 {
		return out, false
	}
	start := at
	for start > 0 && h[start-1].same(h[at], field) {
		start--
	}
	return span{h[at], h[start], h[:start]}, true
}

// same tells a missing value, which has a reason, from a table without the column.
func (c *capture) same(o capture, field string) bool { return c.says[field] == o.says[field] }

type checker struct {
	LeakSpec
	patterns []*regexp.Regexp
	sources  map[refs.Ref]*source
	train    []rawdata.Record
}

// targetName is the column of the target in both files.
const targetName = "target"

// goal is when the target of a unit happened, and the capture that says so.
type goal struct {
	at   *time.Time
	item string
	span span
}

func (g *goal) ref() *refs.Ref {
	if g.item == "" {
		return nil
	}
	return &g.span.used.ref
}

func (c *checker) run() (*LeakCheck, []byte, []byte, error) {
	out := &LeakCheck{Schema: "ariadne.leakcheck/v1", LeakSpec: c.LeakSpec, Hits: []Hit{}, Cleared: []Cleared{}, Absent: []Absent{}, Removed: []string{}}
	head := []string{"unit"}
	for _, f := range c.Features {
		head = append(head, f.Name)
	}
	head = append(head, targetName)
	before, after, mixed := [][]string{head}, [][]string{head}, map[string]bool{}
	for _, f := range c.Features {
		mixed[f.Name] = c.mixed(f)
	}
	for _, u := range c.Prediction.Units {
		row, masked, removed := []string{u.Unit}, []string{u.Unit}, false
		outcome, g := c.goal(out, u)
		if g.at != nil && u.At != nil && !g.at.After(*u.At) {
			out.Hits = append(out.Hits, Hit{Unit: u.Unit, Kind: AlreadyHappened, Item: g.item, Used: g.ref(), Start: &g.span.start.ref, VisibleAt: g.span.start.known(), TargetAt: g.at})
			removed = true
		}
		if h := c.twin(u); h != nil {
			out.Hits, removed = append(out.Hits, *h), true
		}
		for _, f := range c.Features {
			value, hits, words := c.feature(out, f, u, g, mixed[f.Name])
			clean := hide(value, words)
			if len(hits) > 0 {
				clean = ""
				missing := rawdata.NotVisible
				if !slices.ContainsFunc(hits, func(h Hit) bool { return h.Kind != Unverified }) {
					missing = rawdata.Unknown
				}
				out.Cleared = append(out.Cleared, Cleared{u.Unit, f.Name, missing})
			}
			row, masked = append(row, value), append(masked, clean)
			out.Hits = append(out.Hits, append(hits, words...)...)
		}
		before = append(before, append(row, outcome))
		if removed {
			out.Removed = append(out.Removed, u.Unit)
			continue
		}
		after = append(after, append(masked, outcome))
	}
	if out.Restricted = len(out.Hits) > 0; out.Restricted {
		out.Text = restricted
	}
	a, err := lines(before)
	if err != nil {
		return nil, nil, nil, err
	}
	b, err := lines(after)
	out.BeforeSHA256, out.AfterSHA256 = hash(a), hash(b)
	return out, a, b, err
}

func itemsOf(used []Taken, unit string) (out []string) {
	for _, x := range used {
		if x.Unit == unit {
			out = append(out, x.Item)
		}
	}
	return out
}

func (c *checker) goal(out *LeakCheck, u Predicted) (value string, g goal) {
	s := c.sources[c.Target.Dataset]
	for _, item := range itemsOf(c.Target.Used, u.Unit) {
		x := s.rows[item]
		value = out.read(x, Absent{Unit: u.Unit, Feature: targetName, Item: item}, c.Target.Field)
		if at, ok := s.span(x, c.Target.AtField); ok {
			g = goal{x.Values[c.Target.AtField].At, item, at}
		}
	}
	return value, g
}

// read gives the value of an item. One that is missing leaves a note and nothing else,
// because the sign that stands for it could be taken for a value.
func (out *LeakCheck) read(x rawdata.Record, note Absent, field string) string {
	v, ok := x.Values[field]
	if !ok {
		v.Missing = rawdata.NotCollected
	}
	if v.Missing == "" {
		return v.Raw
	}
	note.Missing, note.Text = v.Missing, noValue
	out.Absent = append(out.Absent, note)
	return ""
}

// mixed says whether the numbers that a feature is worked out from are in different units,
// also those of different predictions, since somebody will compare them.
func (c *checker) mixed(f Feature) bool {
	s, units := c.sources[f.Dataset], map[string]bool{}
	for _, x := range f.Used {
		at, _ := s.span(s.rows[x.Item], f.Field)
		if v := at.used.says[f.Field]; v.Kind != "" {
			units[v.Unit] = true
		}
	}
	return one(f.Aggregate, Mean, Sum, Least, Greatest) && len(units) > 1
}

// feature makes the value of a unit out of all its items, and checks each of them.
func (c *checker) feature(out *LeakCheck, f Feature, u Predicted, g goal, mixed bool) (value string, hits, words []Hit) {
	s, items := c.sources[f.Dataset], itemsOf(f.Used, u.Unit)
	if len(items) == 0 {
		return "", []Hit{{Unit: u.Unit, Kind: Unverified, Feature: f.Name, Against: g.ref(), TargetAt: g.at}}, nil
	}
	absent, numbers := len(out.Absent), []*big.Rat{}
	var last capture
	for i, item := range items {
		x, note := s.rows[item], Absent{Unit: u.Unit, Feature: f.Name, Item: item}
		at, known := s.span(x, f.Field)
		hits = append(hits, c.times(s, f, u, g, x)...)
		missing := len(out.Absent)
		text := out.read(x, note, f.Field)
		if len(out.Absent) > missing {
			continue
		}
		if one(f.Aggregate, OnlyOne, Last) {
			if i == 0 || known && last.order(at.used) <= 0 {
				value, last = text, at.used
				words = c.words(Hit{Unit: u.Unit, Feature: f.Name, Item: item, Used: &at.used.ref, Start: &at.start.ref, VisibleAt: at.start.known(), TargetAt: g.at}, text)
			}
			continue
		}
		n, ok := number(json.Number(strings.TrimSpace(strings.TrimSuffix(text, at.used.says[f.Field].Unit))))
		if mixed || !ok && f.Aggregate != Count {
			note.Missing, note.Text = rawdata.Unrecognized, map[bool]string{false: noNumber, true: noUnit}[mixed]
			out.Absent = append(out.Absent, note)
			continue
		}
		numbers = append(numbers, n)
	}
	if len(out.Absent) > absent { // of a part nobody knows the whole
		return "", hits, nil
	}
	if !one(f.Aggregate, OnlyOne, Last) {
		value = together(f.Aggregate, numbers)
	}
	return value, hits, words
}

func together(aggregate string, list []*big.Rat) string {
	if aggregate == Count {
		return strconv.Itoa(len(list))
	}
	out := new(big.Rat).Set(list[0])
	for _, x := range list[1:] {
		switch {
		case one(aggregate, Mean, Sum):
			out.Add(out, x)
		case x.Cmp(out) == map[string]int{Least: -1, Greatest: 1}[aggregate]:
			out.Set(x)
		}
	}
	if aggregate == Mean {
		out.Quo(out, big.NewRat(int64(len(list)), 1))
	}
	return decimal(out)
}

// times finds what is wrong with the time since which a value was known.
func (c *checker) times(s *source, f Feature, u Predicted, g goal, x rawdata.Record) []Hit {
	hit := Hit{Unit: u.Unit, Kind: Unverified, Feature: f.Name, Item: x.Item.Item, Against: g.ref(), TargetAt: g.at}
	at, ok := s.span(x, f.Field)
	if !ok {
		return []Hit{hit}
	}
	known := at.start.known()
	hit.Used, hit.Start, hit.VisibleAt = &at.used.ref, &at.start.ref, known
	late := u.At != nil && known.After(*u.At)
	if u.At == nil || g.at == nil || at.used.alone && late {
		return []Hit{hit} // with an unknown time, or an earlier capture that nobody can find, nothing is clear
	}
	hits := []Hit{}
	add := func(kind string, against *refs.Ref) {
		hit.Kind, hit.Against = kind, against
		hits = append(hits, hit)
	}
	if late {
		add(LateFeature, nil)
	}
	if !known.Before(*g.at) {
		add(AfterTarget, g.ref())
	}
	if late {
		for i := len(at.before) - 1; i >= 0; i-- {
			if old := &at.before[i]; !old.known().After(*u.At) && !old.same(at.used, f.Field) {
				add(Backfilled, &old.ref)
				break
			}
		}
	}
	return hits
}

// words finds what tells the target in a text.
func (c *checker) words(hit Hit, value string) []Hit {
	out := []Hit{}
	for _, p := range c.patterns {
		for _, at := range p.FindAllStringIndex(value, -1) {
			if at[0] == at[1] {
				continue
			}
			from := utf8.RuneCountInString(value[:at[0]])
			hit.Kind, hit.Span = TargetInText, &library.Span{from, from + utf8.RuneCountInString(value[at[0]:at[1]])}
			out = append(out, hit)
		}
	}
	return out
}

// hide puts as many signs in the place of the words that were found in a value, so that
// everything else stays where it was.
func hide(value string, words []Hit) string {
	out := []rune(value)
	for _, h := range words {
		for i := h.Span[0]; i < h.Span[1]; i++ {
			out[i] = '□'
		}
	}
	return string(out)
}

// twin finds a text of the training that is as good as that of the unit.
func (c *checker) twin(u Predicted) *Hit {
	x := c.sources[c.Prediction.Dataset].rows[u.Item]
	if x.TextMissing != "" || rawdata.Norm(x.Text) == "" {
		return nil
	}
	for _, t := range c.train {
		if sim := rawdata.Sim(x.Text, t.Text); sim >= near {
			return &Hit{Unit: u.Unit, Kind: NearDuplicate, Item: u.Item, Used: &x.Capture, Against: &t.Capture, Train: t.Item.Item, Sim: &sim}
		}
	}
	return nil
}
