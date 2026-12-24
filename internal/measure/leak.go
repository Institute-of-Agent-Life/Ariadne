package measure

import (
	"cmp"
	"regexp"
	"slices"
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

// near is how alike two texts are that count as one.
const near = 0.8

// Predicted is a unit with the item that its prediction is about.
type Predicted struct {
	Unit string    `json:"unit"`
	Item string    `json:"item"`
	At   time.Time `json:"prediction_at"`
}

// Taken is the item that a unit has a value from.
type Taken struct {
	Unit string `json:"unit"`
	Item string `json:"item"`
}

type Feature struct {
	Name    string   `json:"name"`
	Dataset refs.Ref `json:"dataset"`
	Field   string   `json:"field"`
	Used    []Taken  `json:"used"`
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
// one since which it has not changed.
type Hit struct {
	Unit      string        `json:"unit"`
	Kind      string        `json:"kind"`
	Feature   string        `json:"feature"`
	Used      *refs.Ref     `json:"used"`
	Start     *refs.Ref     `json:"start"`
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

// LeakCheck is the result of a check. The two files are kept under their digests.
type LeakCheck struct {
	Schema string `json:"schema"`
	LeakSpec
	Hits         []Hit     `json:"hits"`
	Cleared      []Cleared `json:"cleared"`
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
		return done.Outputs[0], nil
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
	if before, err = s.kept(study, x.BeforeSHA256); err == nil {
		after, err = s.kept(study, x.AfterSHA256)
	}
	return before, after, err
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
	units, names := map[string]bool{}, map[string]bool{"unit": true, "target": true}
	for _, u := range q.Prediction.Units {
		if blank(u.Unit) || units[u.Unit] || u.At.IsZero() {
			return nil, invalid("prediction.units")
		}
		units[u.Unit] = true
	}
	if len(units) == 0 {
		return nil, invalid("prediction.units")
	}
	taken := func(field string, used []Taken) error {
		seen := map[string]bool{}
		for _, x := range used {
			if !units[x.Unit] || seen[x.Unit] {
				return invalid(field)
			}
			seen[x.Unit] = true
		}
		return nil
	}
	for _, f := range q.Features {
		if blank(f.Name) || names[f.Name] || blank(f.Field) {
			return nil, invalid("features")
		}
		names[f.Name] = true
		if err := taken("features.used", f.Used); err != nil {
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
	return patterns, taken("target.used", q.Target.Used)
}

// capture is a row in the history of a record, or its deletion, which has no
// values.
type capture struct {
	ref     refs.Ref
	values  map[string]string
	alone   bool // nobody knows other captures of the record
	known   time.Time
	arrived time.Time
}

// source is what a check has to know of a dataset.
type source struct {
	rows    map[string]rawdata.Record // by item
	history map[string][]capture      // by record, in the order in which they became known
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
	out := &source{map[string]rawdata.Record{}, map[string][]capture{}}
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
	add := func(record string, c capture, available time.Time) {
		if c.known = available; c.arrived.After(available) {
			c.known = c.arrived
		}
		if records[record] && !c.known.After(d.AsOf) {
			out.history[record] = append(out.history[record], c)
		}
	}
	for _, batch := range d.Batches {
		err = r.Deletions(batch, func(ref refs.Ref, x rawdata.Deletion) error {
			add(x.Record, capture{ref: ref, arrived: x.ArrivedAt}, x.AvailableAt)
			return nil
		})
		if err != nil {
			return nil, err
		}
		err = r.Captures(batch, func(ref refs.Ref, x rawdata.Capture) error {
			add(x.Record, capture{ref: ref, values: x.Values, alone: x.NoReliableID, arrived: x.ArrivedAt}, x.AvailableAt)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for _, h := range out.history {
		// A value that claims to be old counts from when it could be known.
		slices.SortStableFunc(h, func(a, b capture) int { return cmp.Or(a.known.Compare(b.known), a.arrived.Compare(b.arrived)) })
	}
	return out, nil
}

type checker struct {
	LeakSpec
	patterns []*regexp.Regexp
	sources  map[refs.Ref]*source
	train    []rawdata.Record
}

func (c *checker) run() (*LeakCheck, []byte, []byte, error) {
	out := &LeakCheck{Schema: "ariadne.leakcheck/v1", LeakSpec: c.LeakSpec, Hits: []Hit{}, Cleared: []Cleared{}, Removed: []string{}}
	head := []string{"unit"}
	for _, f := range c.Features {
		head = append(head, f.Name)
	}
	head = append(head, "target")
	before, after := [][]string{head}, [][]string{head}
	target := c.sources[c.Target.Dataset]
	for _, u := range c.Prediction.Units {
		row, masked, removed := []string{u.Unit}, []string{u.Unit}, false
		goal, at := "", (*time.Time)(nil)
		if x, ok := target.rows[itemOf(c.Target.Used, u.Unit)]; ok {
			goal, at = x.Values[c.Target.Field].Raw, x.Values[c.Target.AtField].At
		}
		if at != nil && !at.After(u.At) {
			out.Hits, removed = append(out.Hits, Hit{Unit: u.Unit, Kind: AlreadyHappened, TargetAt: at}), true
		}
		if h := c.twin(u); h != nil {
			out.Hits, removed = append(out.Hits, *h), true
		}
		for _, f := range c.Features {
			value, hits := c.feature(f, u, at)
			clean := value
			if len(hits) > 0 {
				clean = ""
				missing := rawdata.NotVisible
				if hits[0].Kind == Unverified {
					missing = rawdata.Unknown
				}
				out.Cleared = append(out.Cleared, Cleared{u.Unit, f.Name, missing})
			}
			clean = c.hide(clean)
			row, masked = append(row, value), append(masked, clean)
			out.Hits = append(out.Hits, append(hits, c.words(f.Name, u.Unit, value)...)...)
		}
		before = append(before, append(row, goal))
		if removed {
			out.Removed = append(out.Removed, u.Unit)
			continue
		}
		after = append(after, append(masked, goal))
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

func itemOf(used []Taken, unit string) string {
	for _, x := range used {
		if x.Unit == unit {
			return x.Item
		}
	}
	return ""
}

// feature finds since when a value was known without a change. A value that went
// away and came back counts from when it came back.
func (c *checker) feature(f Feature, u Predicted, target *time.Time) (string, []Hit) {
	hit := Hit{Unit: u.Unit, Kind: Unverified, Feature: f.Name, TargetAt: target}
	s := c.sources[f.Dataset]
	x, ok := s.rows[itemOf(f.Used, u.Unit)]
	if !ok {
		return "", []Hit{hit}
	}
	h := s.history[x.Record]
	at := slices.IndexFunc(h, func(c capture) bool { return c.ref == x.Capture })
	if at < 0 {
		return x.Values[f.Field].Raw, []Hit{hit}
	}
	used := h[at]
	value, start := used.values[f.Field], at
	for start > 0 && h[start-1].values[f.Field] == value {
		start--
	}
	hit.Used, hit.Start, hit.VisibleAt = &used.ref, &h[start].ref, &h[start].known
	late := h[start].known.After(u.At)
	if target == nil || used.alone && late {
		return value, []Hit{hit} // an earlier capture may be there, and nobody could tell
	}
	hits := []Hit{}
	add := func(kind string) {
		hit.Kind = kind
		hits = append(hits, hit)
	}
	if late {
		add(LateFeature)
	}
	if !h[start].known.Before(*target) {
		add(AfterTarget)
	}
	if late && slices.ContainsFunc(h[:start], func(c capture) bool { return !c.known.After(u.At) && c.values[f.Field] != value }) {
		add(Backfilled)
	}
	return value, hits
}

// words finds what tells the target in the text of a feature.
func (c *checker) words(feature, unit, value string) []Hit {
	out := []Hit{}
	for _, p := range c.patterns {
		for _, at := range p.FindAllStringIndex(value, -1) {
			if at[0] == at[1] {
				continue
			}
			from := utf8.RuneCountInString(value[:at[0]])
			span := library.Span{from, from + utf8.RuneCountInString(value[at[0]:at[1]])}
			out = append(out, Hit{Unit: unit, Kind: TargetInText, Feature: feature, Span: &span})
		}
	}
	return out
}

// hide puts as many signs in the place of such words, so that everything else
// stays where it was. All patterns look at the text as it was, not at what an
// earlier one left.
func (c *checker) hide(value string) string {
	out := []rune(value)
	for _, h := range c.words("", "", value) {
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
			return &Hit{Unit: u.Unit, Kind: NearDuplicate, Used: &x.Capture, Train: t.Item.Item, Sim: &sim}
		}
	}
	return nil
}
