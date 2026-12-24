package design

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Checks are what a pilot tries out: whether the material is understood,
// whether the manipulation works, and whether the order of measures holds up.
type Checks struct {
	Comprehension string `json:"comprehension"`
	Manipulation  string `json:"manipulation"`
	Order         string `json:"order"`
}

const (
	passed   = "passed"
	failed   = "failed"
	untested = "untested"
)

// Failure keeps the version that failed and what the next one changes. About
// is a material or a measure. A pilot is too small to speak about a hypothesis.
type Failure struct {
	Issue       string    `json:"issue"`
	About       *refs.Ref `json:"about"`
	Change      string    `json:"change"`
	NextVersion int       `json:"next_version"`
}

type Trial struct {
	Design   *refs.Ref `json:"design"`
	Material refs.Ref  `json:"material"`
	Checks   Checks    `json:"checks"`
	Failures []Failure `json:"failures"`
	Batch    string    `json:"batch"`
	Keys     []string  `json:"keys"`
}

// Pilot is a trial with what still stands before the experiment. Its people
// count as seen and never join the sample by themselves.
type Pilot struct {
	Schema string `json:"schema"`
	Trial
	Missing []string `json:"missing"`
}

type PilotRequest struct {
	Head
	Trial
}

// redo says which part a kind of failure sends back.
var redo = map[string]string{"comprehension": "material", "manipulation": "material", "presentation": "material", "scale": "measure", "sample": "sample"}

func (s *Store) SavePilot(study refs.Study, by refs.Actor, q PilotRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "pilot", q, func(r *Reader) (any, error) {
		p := Pilot{Schema: "ariadne.pilot/v1", Trial: q.Trial, Missing: []string{}}
		if _, err := r.Material(p.Material); err != nil {
			return nil, err
		}
		if p.Design != nil {
			if _, err := r.Design(*p.Design); err != nil {
				return nil, err
			}
		}
		if blank(p.Batch) || !distinct(p.Keys) {
			return nil, invalid("batch, keys")
		}
		issues := []string{}
		for _, f := range p.Failures {
			if err := r.failure(f); err != nil {
				return nil, err
			}
			issues = append(issues, f.Issue)
		}
		if err := p.Checks.explain(issues); err != nil {
			return nil, err
		}
		for _, c := range []struct{ name, state string }{{"comprehension", p.Checks.Comprehension}, {"manipulation", p.Checks.Manipulation}, {"order", p.Checks.Order}} {
			if c.state != passed {
				p.Missing = append(p.Missing, c.name)
			}
		}
		if len(issues) > 0 {
			p.Missing = append(p.Missing, "retest")
		}
		if p.Failures == nil {
			p.Failures = []Failure{}
		}
		return p, r.keepsKeys(q)
	})
}

// failure refuses a conclusion that a pilot cannot carry.
func (r *Reader) failure(f Failure) error {
	part, ok := redo[f.Issue]
	if !ok {
		return refuse("hypothesis_not_tested")
	}
	if blank(f.Change) {
		return invalid("failures.change")
	}
	if part == "sample" && f.About == nil {
		return nil
	}
	if f.About == nil || f.About.Kind != part || f.NextVersion <= f.About.Version {
		return invalid("failures.about")
	}
	_, err := r.Resolve(*f.About)
	return err
}

// explain demands a located failure for each check that failed, and no other.
func (c Checks) explain(issues []string) error {
	for _, x := range []struct {
		name, state string
		by          []string
	}{{"comprehension", c.Comprehension, []string{"comprehension"}}, {"manipulation", c.Manipulation, []string{"manipulation"}},
		{"order", c.Order, []string{"presentation", "scale"}}} {
		located := slices.ContainsFunc(issues, func(i string) bool { return slices.Contains(x.by, i) })
		if !one(x.state, passed, failed, untested) || located != (x.state == failed) {
			return invalid("checks." + x.name)
		}
	}
	return nil
}

// keepsKeys refuses a version that forgets people who were already seen.
func (r *Reader) keepsKeys(q PilotRequest) error {
	if q.BaseVersion == 0 {
		return nil
	}
	o, err := r.Latest("pilot", q.ID)
	if err != nil {
		return err
	}
	old, err := refs.Read[Pilot](o)
	if err == nil && slices.ContainsFunc(old.Keys, func(k string) bool { return !slices.Contains(q.Keys, k) }) {
		err = refuse("seen_keys_dropped")
	}
	return err
}

// Step is what a failure asks for next.
type Step struct {
	Failure
	Redo string `json:"redo"`
	Text string `json:"text"`
}

// Next lists what has to be done again. Whatever is not listed stays.
func (p Pilot) Next() []Step {
	out := []Step{}
	for _, f := range p.Failures {
		out = append(out, Step{f, redo[f.Issue], texts[f.Issue]})
	}
	return out
}

// DomainSource is a place that holds keys of units, and the columns with them.
type DomainSource struct {
	Source  refs.Ref `json:"source"`
	Columns []string `json:"columns"`
}

// UnitDomain says that the keys of several sources name the same units. Only
// within one confirmed domain can two batches be compared.
type UnitDomain struct {
	ID          string         `json:"id"`
	Normalize   string         `json:"normalize"`
	Sources     []DomainSource `json:"sources"`
	ConfirmedBy *refs.Actor    `json:"confirmed_by"`
}

type DomainRequest struct {
	Head
	Unit      string         `json:"unit"`
	Normalize string         `json:"normalize"`
	Sources   []DomainSource `json:"sources"`
	// Confirm says that the researcher checked the correspondence.
	Confirm    bool    `json:"confirm"`
	Reason     string  `json:"reason"`
	Supersedes *string `json:"supersedes"`
}

func (s *Store) SaveDomain(study refs.Study, by refs.Actor, q DomainRequest) (refs.Object, error) {
	r, err := s.write(study, by, q.RequestID, "unit_domain", q, func(r *Reader, tx *refs.Tx) error {
		d := UnitDomain{ID: q.Unit, Normalize: q.Normalize, Sources: q.Sources}
		if blank(d.ID) || !one(d.Normalize, "exact", "trim", "casefold") || len(d.Sources) == 0 || q.Confirm && blank(q.Reason) {
			return invalid("unit_domain")
		}
		basis := []refs.Ref{}
		for _, x := range d.Sources {
			if len(x.Columns) == 0 || !distinct(x.Columns) || slices.Contains(basis, x.Source) {
				return invalid("sources")
			}
			if _, err := r.Resolve(x.Source); err != nil {
				return err
			}
			basis = append(basis, x.Source)
		}
		if q.Confirm {
			d.ConfirmedBy = &by
		}
		o, err := tx.Put("unit_domain", name(q.Head, "unit_domain"), q.BaseVersion, d)
		if err != nil || !q.Confirm {
			return err
		}
		_, err = tx.Decide(refs.Decision{Kind: "unit_domain_confirmed", Target: o.Ref, Value: json.RawMessage("true"), Basis: basis, Reason: q.Reason, Supersedes: q.Supersedes}, nil)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return r.Outputs[0], nil
}

func (d UnitDomain) has(source refs.Ref) bool {
	return slices.ContainsFunc(d.Sources, func(x DomainSource) bool { return x.Source == source })
}

func (d UnitDomain) key(k string) string {
	k = visible(k) // no rule can tell two people apart by what nobody sees
	switch d.Normalize {
	case "trim":
		// Python counts the four separators of ASCII as space as well.
		return strings.TrimFunc(k, func(r rune) bool { return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f })
	case "casefold":
		return fold(k)
	}
	return k
}

// Batch is a set of units that somebody has already looked at.
type Batch struct {
	Domain   *refs.Ref `json:"domain"`
	Source   refs.Ref  `json:"source"`
	Keys     []string  `json:"keys"`
	Complete bool      `json:"complete"`
	Use      string    `json:"use"`
	// Unnamed says that nobody was shown the keys, so they only count.
	Unnamed bool `json:"unnamed,omitempty"`
}

type Overlap struct {
	Source   refs.Ref  `json:"source"`
	Domain   refs.Ref  `json:"domain"`
	Use      string    `json:"use"`
	State    string    `json:"state"`
	Count    int       `json:"count"`
	Keys     []string  `json:"keys"`
	Decision *refs.Ref `json:"decision"`
	Text     string    `json:"text"`
}

// Independence says whether a sample is new. Blocked means that the sample
// cannot be used until the researcher decides about an overlap. Unaligned are
// the keys of the sample that are blank or name a person a second time.
type Independence struct {
	State     string    `json:"state"`
	Blocked   bool      `json:"blocked"`
	Batches   []Overlap `json:"batches"`
	Unaligned []string  `json:"unaligned"`
	NotWired  bool      `json:"not_wired"`
}

// Independence compares the units of a sample with everything seen before. The
// pilots of the study count even if nobody reported them. This is the only
// place that calls a sample new, and it does so only when every key could be
// compared with everything.
func (s *Store) Independence(study refs.Study, domain, sample refs.Ref, keys []string) (Independence, error) {
	out := Independence{Batches: []Overlap{}, Unaligned: []string{}, NotWired: s.Seen == nil}
	var seen []Batch
	if s.Seen != nil {
		var err error
		if seen, err = s.Seen.Seen(study); err != nil {
			return out, err
		}
	}
	err := s.Read(study, func(r *Reader) error {
		x, err := r.Sample(domain, sample, keys)
		if err == nil {
			out, err = x.Independence(seen, s.Seen != nil)
		}
		return err
	})
	return out, err
}

// Sample is a set of units inside an operation that holds the locks.
type Sample struct {
	r         *Reader
	keys      []string
	unaligned []string
	aligned   bool // every key can be compared
	now       scope
	known     []scope
}

func (r *Reader) Sample(domain, source refs.Ref, keys []string) (*Sample, error) {
	d, err := load[UnitDomain](r, "unit_domain", domain)
	if err != nil {
		return nil, err
	}
	confirmed, err := r.confirmed(domain)
	if err != nil {
		return nil, err
	}
	x := &Sample{r: r, keys: keys, now: scope{domain, d, confirmed && d.has(source)}}
	if x.known, err = r.scopes(domain, source); err != nil {
		return nil, err
	}
	people, unaligned := d.people(keys)
	x.unaligned, x.aligned = unaligned, x.now.valid && len(people) > 0 && len(unaligned) == 0
	return x, nil
}

// Compare names the units that a batch has too. Whole says that no other unit of
// the sample can be in the batch.
func (x *Sample) Compare(b Batch) (o Overlap, whole bool, err error) {
	o = Overlap{Source: b.Source, Domain: x.now.ref, Use: b.Use, State: "unverified", Keys: []string{}}
	if x.now.holds(b) {
		o.Keys, whole = x.now.shared(x.keys, b)
	}
	// Where this version cannot compare, the last confirmed one that could
	// keeps the overlap that it showed.
	if i := slices.IndexFunc(x.known, func(k scope) bool { return k.holds(b) }); i >= 0 && !x.now.holds(b) {
		if o.Keys, _ = x.known[i].shared(x.keys, b); len(o.Keys) > 0 {
			o.Domain = x.known[i].ref
		}
	}
	if o.Count = len(o.Keys); o.Count > 0 {
		o.State, o.Decision, err = x.r.accepted(b.Source, o.Domain)
	} else if whole {
		o.State = "new"
	}
	if b.Unnamed {
		o.Keys = []string{}
	}
	return o.explained(), whole && x.aligned, err
}

// Independence compares the sample with the pilots and with what was seen. Wired
// is false when nobody could say what was seen.
func (x *Sample) Independence(seen []Batch, wired bool) (Independence, error) {
	out := Independence{Batches: []Overlap{}, Unaligned: x.unaligned, NotWired: !wired}
	verified, overlaps := wired && x.aligned, false
	seen, err := x.r.batches(seen, x.now, x.known)
	if err != nil {
		return out, err
	}
	for _, b := range seen {
		o, whole, err := x.Compare(b)
		if err != nil {
			return out, err
		}
		out.Batches = append(out.Batches, o)
		out.Blocked = out.Blocked || o.State == "overlap_undecided"
		overlaps, verified = overlaps || o.Count > 0, verified && whole
	}
	switch {
	case !verified:
		out.State = "unverified"
	case overlaps:
		out.State = "overlap"
	default:
		out.State = "new"
	}
	return out, nil
}

func (x Overlap) explained() Overlap {
	x.Text = texts[map[string]string{"unverified": "overlap_unverified"}[x.State]]
	if x.Text == "" {
		x.Text = texts[x.State]
	}
	return x
}

// person is a key as it was written and as it is compared.
type person struct{ written, key string }

// people lists each person once. The rest are keys that are blank or that name
// somebody again.
func (d UnitDomain) people(keys []string) (list []person, rest []string) {
	seen := map[string]bool{}
	rest = []string{}
	for _, k := range keys {
		p := person{k, d.key(k)}
		if blank(p.key) || seen[p.key] {
			rest = append(rest, k)
			continue
		}
		seen[p.key], list = true, append(list, p)
	}
	return list, rest
}

// shared lists the people of a sample that a batch has too. Whole says that the
// batch names everybody. The same person twice changes nothing, but one without a
// key may be anybody.
func (d UnitDomain) shared(keys []string, b Batch) (list []string, whole bool) {
	sample, _ := d.people(keys)
	seen, rest := d.people(b.Keys)
	known, list := map[string]bool{}, []string{}
	for _, p := range seen {
		known[p.key] = true
	}
	for _, p := range sample {
		if known[p.key] {
			list = append(list, p.written)
		}
	}
	return list, b.Complete && !slices.ContainsFunc(rest, func(k string) bool { return blank(d.key(k)) })
}

// scope is one version of a domain. It is valid for a sample that it lists, once
// the researcher confirmed it.
type scope struct {
	ref refs.Ref
	UnitDomain
	valid bool
}

// holds reports whether the keys of a batch are in the domain. A report that
// names another domain is not. One that names any version of this domain goes by
// the sources that this version lists.
func (s scope) holds(b Batch) bool {
	switch {
	case !s.valid || b.Domain != nil && !sameObject(*b.Domain, s.ref):
		return false
	case b.Domain != nil && *b.Domain == s.ref:
		return true
	}
	return s.has(b.Source)
}

func sameObject(a, b refs.Ref) bool { return a.Study == b.Study && a.Kind == b.Kind && a.ID == b.ID }

// scopes lists the versions of a domain up to this one that were confirmed at
// some time and list the sample, the latest first.
func (r *Reader) scopes(domain, sample refs.Ref) ([]scope, error) {
	out := []scope{}
	for v := domain.Version; v > 0; v-- {
		o, err := r.Version("unit_domain", domain.ID, v)
		if err != nil {
			return nil, err
		}
		d, err := refs.Read[UnitDomain](o)
		if err != nil {
			return nil, err
		}
		if d.ConfirmedBy != nil && d.has(sample) {
			out = append(out, scope{o.Ref, d, true})
		}
	}
	return out, nil
}

func (r *Reader) confirmed(domain refs.Ref) (bool, error) {
	d, err := r.Standing("unit_domain_confirmed", domain, nil)
	return d != nil && d.Target == domain && string(d.Value) == "true", err
}

// acceptance is what the researcher decided to go on with: the people of one
// version of one batch, compared in one version of a domain.
type acceptance struct {
	Source refs.Ref `json:"source"`
	Domain refs.Ref `json:"domain"`
}

func (a acceptance) same(value json.RawMessage) bool {
	var x acceptance
	return json.Unmarshal(value, &x) == nil && x == a
}

// accepted says whether the researcher decided about the overlap with a batch.
func (r *Reader) accepted(source, domain refs.Ref) (string, *refs.Ref, error) {
	d, err := r.Standing("overlap_accepted", domain, acceptance{source, domain}.same)
	if err != nil || d == nil {
		return "overlap_undecided", nil, err
	}
	return "overlap", &d.Ref, nil
}

// pilots lists the latest version of every pilot and each earlier one that a
// domain refers to, since a decision there is about that very version.
func (r *Reader) pilots(known []scope) ([]Batch, error) {
	ids, err := r.IDs("pilot")
	if err != nil {
		return nil, err
	}
	list, out := []refs.Ref{}, []Batch{}
	for _, id := range ids {
		o, err := r.Latest("pilot", id)
		if err != nil {
			return nil, err
		}
		list = append(list, o.Ref)
	}
	for _, d := range known {
		for _, x := range d.Sources {
			if x.Source.Kind == "pilot" && !slices.Contains(list, x.Source) {
				list = append(list, x.Source)
			}
		}
	}
	for _, ref := range list {
		p, err := r.Pilot(ref)
		if err != nil {
			return nil, err
		}
		// A pilot has people. Without keys, nobody knows who they were.
		out = append(out, Batch{Source: ref, Keys: p.Keys, Complete: len(p.Keys) > 0, Use: "pilot"})
	}
	return out, nil
}

// batches puts the pilots of the study and the reports together. Keys of one
// source are merged only within one domain, and a merged batch is complete only
// if every report about it says so.
func (r *Reader) batches(reports []Batch, now scope, known []scope) ([]Batch, error) {
	all, err := r.pilots(known)
	if err != nil {
		return nil, err
	}
	out := []Batch{}
	for _, b := range append(all, reports...) {
		if now.holds(b) {
			b.Domain = &now.ref
		}
		i := slices.IndexFunc(out, func(x Batch) bool {
			return x.Source == b.Source && (x.Domain == nil) == (b.Domain == nil) && (b.Domain == nil || *x.Domain == *b.Domain)
		})
		if i < 0 {
			b.Keys = slices.Clone(b.Keys)
			out = append(out, b)
			continue
		}
		out[i].Keys, out[i].Complete = append(out[i].Keys, b.Keys...), out[i].Complete && b.Complete
		out[i].Unnamed = out[i].Unnamed || b.Unnamed
	}
	return out, nil
}

type AcceptRequest struct {
	RequestID  string   `json:"request_id"`
	Source     refs.Ref `json:"source"`
	Domain     refs.Ref `json:"domain"`
	Reason     string   `json:"reason"`
	Supersedes *string  `json:"supersedes"`
}

// AcceptOverlap records that the researcher knows of the overlap with a batch
// and goes on. The sample is an overlapping one all the same. The decision is
// about the domain, because a batch may belong to another package.
func (s *Store) AcceptOverlap(study refs.Study, by refs.Actor, q AcceptRequest) (refs.Object, error) {
	if blank(q.Reason) || q.Domain.Kind != "unit_domain" {
		return refs.Object{}, invalid("reason, domain")
	}
	x := acceptance{q.Source, q.Domain}
	value, err := json.Marshal(x)
	if err != nil {
		return refs.Object{}, err
	}
	return s.decide(study, by, q.RequestID, q, refs.Decision{Kind: "overlap_accepted", Target: q.Domain, Value: value,
		Basis: []refs.Ref{q.Source}, Reason: q.Reason, Supersedes: q.Supersedes}, x.same)
}
