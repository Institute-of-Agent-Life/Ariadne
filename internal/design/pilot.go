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
	return out, s.Read(study, func(r *Reader) error {
		d, err := load[UnitDomain](r, "unit_domain", domain)
		if err != nil {
			return err
		}
		aligned, err := r.confirmed(domain)
		if err != nil {
			return err
		}
		aligned = aligned && d.has(sample)
		var people []person
		people, out.Unaligned = d.people(keys)
		verified, overlaps := aligned && !out.NotWired && len(people) > 0 && len(out.Unaligned) == 0, false
		if seen, err = r.batches(seen, domain); err != nil {
			return err
		}
		for _, b := range seen {
			x := Overlap{Source: b.Source, Domain: domain, Use: b.Use, State: "unverified", Keys: []string{}}
			known, unnamed := d.people(b.Keys)
			// The same person twice in a batch changes nothing. One without a key may be anybody.
			whole := b.Complete && !slices.ContainsFunc(unnamed, func(k string) bool { return blank(d.key(k)) })
			if aligned && (d.has(b.Source) || b.Domain != nil && *b.Domain == domain) {
				x.Keys = shared(people, known)
				if x.Count = len(x.Keys); x.Count > 0 {
					if x.State, x.Decision, err = r.accepted(b.Source, domain); err != nil {
						return err
					}
				} else if whole {
					x.State = "new"
				}
			}
			out.Batches = append(out.Batches, x.explained())
			out.Blocked = out.Blocked || x.State == "overlap_undecided"
			overlaps = overlaps || x.Count > 0
			verified = verified && whole && x.State != "unverified"
		}
		switch {
		case !verified:
			out.State = "unverified"
		case overlaps:
			out.State = "overlap"
		default:
			out.State = "new"
		}
		return nil
	})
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

func shared(sample, seen []person) []string {
	known, out := map[string]bool{}, []string{}
	for _, p := range seen {
		known[p.key] = true
	}
	for _, p := range sample {
		if known[p.key] {
			out = append(out, p.written)
		}
	}
	return out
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

// batches puts the pilots of the study and the reports together, one batch for
// each source. A batch is complete only if every report about it says so.
func (r *Reader) batches(reports []Batch, domain refs.Ref) ([]Batch, error) {
	ids, err := r.IDs("pilot")
	if err != nil {
		return nil, err
	}
	all, out := []Batch{}, []Batch{}
	for _, id := range ids {
		o, err := r.Latest("pilot", id)
		if err != nil {
			return nil, err
		}
		p, err := refs.Read[Pilot](o)
		if err != nil {
			return nil, err
		}
		// A pilot has people. Without keys, nobody knows who they were.
		all = append(all, Batch{Source: o.Ref, Keys: p.Keys, Complete: len(p.Keys) > 0, Use: "pilot"})
	}
	for _, b := range append(all, reports...) {
		i := slices.IndexFunc(out, func(x Batch) bool { return x.Source == b.Source })
		if i < 0 {
			b.Keys = slices.Clone(b.Keys)
			out = append(out, b)
			continue
		}
		x := &out[i]
		x.Keys, x.Complete = append(x.Keys, b.Keys...), x.Complete && b.Complete
		if x.Domain == nil || b.Domain != nil && *b.Domain == domain {
			x.Domain = b.Domain
		}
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
