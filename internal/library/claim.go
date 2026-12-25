package library

import (
	"encoding/json"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type Scope struct {
	Population string `json:"population"`
	Setting    string `json:"setting"`
	Time       string `json:"time"`
	Design     string `json:"design"`
	N          *int   `json:"n"`
}

// Statistic points at a number inside the quote of a passage. The spans count
// from the start of the quote.
type Statistic struct {
	Kind         string     `json:"kind"`
	Value        string     `json:"value"`
	Unit         string     `json:"unit"`
	Interval     *[2]string `json:"interval"`
	Passage      refs.Ref   `json:"passage"`
	ValueSpan    Span       `json:"value_span"`
	IntervalSpan *Span      `json:"interval_span"`
}

type CheckedStatistic struct {
	Statistic
	Check string `json:"check"`
}

type Cited struct {
	Ref  refs.Ref `json:"ref"`
	Role string   `json:"role"`
}

// Refutes says which general statement a counterexample speaks against. It
// never says how common the counterexample is.
type Refutes struct {
	Proposition string `json:"proposition"`
	Form        string `json:"form"`
}

// Statement is what a claim says and what it cites.
type Statement struct {
	Text           string      `json:"text"`
	Relation       string      `json:"relation"`
	Constructs     []RefOrText `json:"constructs"`
	Measure        *string     `json:"measure"`
	Scope          Scope       `json:"scope"`
	Passages       []Cited     `json:"passages"`
	Boundary       string      `json:"boundary"`
	Strength       string      `json:"strength"`
	Refutes        *Refutes    `json:"refutes"`
	InferenceScope string      `json:"inference_scope"`
	Measurable     string      `json:"measurable"`
}

const (
	Draft   = "draft"
	Adopted = "adopted"
)

type Claim struct {
	Schema string `json:"schema"`
	Statement
	Statistics []CheckedStatistic `json:"statistics"`
	Status     string             `json:"status"`
	Decision   *refs.Ref          `json:"decision"`
	Origin
}

// Direction is "unverified" for a claim that only reports an association. An
// edge that rests on it shows that the causal direction still has to be tested.
func (c Claim) Direction() string {
	if c.Relation == "association" {
		return "unverified"
	}
	return ""
}

type ClaimRequest struct {
	Head
	Statement
	Statistics []Statistic `json:"statistics"`
}

// AddClaim stores a draft, or a new version of a claim, which is a draft again.
func (s *Store) AddClaim(study refs.Study, by refs.Actor, q ClaimRequest) (refs.Object, error) {
	// Its constructs are kept with the models.
	return s.put(study, by, q.Head, "claim", q, func(r *Reader) (any, error) { return r.Assemble(q.Statement, q.Statistics) }, refs.Models)
}

func (x Statement) check() error {
	switch {
	case blank(x.Text):
		return invalid("text")
	case !one(x.Relation, "association", "causal", "descriptive", "definition", "theoretical"):
		return invalid("relation")
	case !one(x.Scope.Design, "experiment", "survey", "archival", "interview", "meta", "theory"):
		return invalid("scope.design")
	case !one(x.Strength, "strong", "moderate", "weak", "unclear"):
		return invalid("strength")
	case !one(x.Measurable, "yes", "no", "pending"), x.Measure == nil && x.Measurable != "pending":
		return invalid("measurable")
	case x.Refutes != nil && (x.Refutes.Form != "universal" || blank(x.Refutes.Proposition)):
		return invalid("refutes")
	case x.Refutes != nil && blank(x.InferenceScope):
		return invalid("inference_scope")
	}
	for i, p := range x.Passages {
		if !one(p.Role, "support", "against", "background") || slices.ContainsFunc(x.Passages[:i], func(q Cited) bool { return q.Ref == p.Ref }) {
			return invalid("passages")
		}
	}
	return nil
}

// Assemble compares the numbers of a claim with the passages that it cites. A
// claim that names a construct needs the lock of the models too.
func (r *Reader) Assemble(x Statement, numbers []Statistic) (Claim, error) {
	if err := x.check(); err != nil {
		return Claim{}, err
	}
	if x.Constructs == nil {
		x.Constructs = []RefOrText{}
	}
	for i, c := range x.Constructs {
		if !c.names("construct") {
			return Claim{}, invalid(fmt.Sprintf("constructs[%d]", i))
		}
		if c.Ref == nil {
			continue
		}
		if _, err := r.Resolve(*c.Ref); err != nil {
			return Claim{}, err
		}
	}
	if x.Passages == nil {
		x.Passages = []Cited{}
	}
	c := Claim{Schema: "ariadne.claim/v1", Statement: x, Statistics: []CheckedStatistic{}, Status: Draft}
	quoted := map[refs.Ref]Passage{}
	for _, p := range x.Passages {
		passage, err := r.Passage(p.Ref)
		if err != nil {
			return Claim{}, err
		}
		quoted[p.Ref] = passage
	}
	for _, n := range numbers {
		if err := n.check(x); err != nil {
			return Claim{}, err
		}
		check, err := r.number(n, quoted[n.Passage])
		if err != nil {
			return Claim{}, err
		}
		c.Statistics = append(c.Statistics, CheckedStatistic{n, check})
	}
	return c, nil
}

// check says what a claim refuses of a number, whatever the text says.
func (n Statistic) check(x Statement) error {
	switch {
	case !one(n.Kind, "coef", "corr", "mean_diff", "share", "other"):
		return invalid("statistics.kind")
	case !one(n.Unit, "raw", "percent"):
		return invalid("statistics.unit")
	case n.Kind == "share" && x.Scope.Design == "interview":
		return refuse("interview_share")
	case !slices.Contains(x.Passages, Cited{n.Passage, "support"}):
		return invalid("statistics.passage")
	}
	return nil
}

func (r *Reader) number(n Statistic, p Passage) (string, error) {
	if p.Check != OK || n.ValueSpan[0] < 0 || n.ValueSpan[1] > utf8.RuneCountInString(p.Quote) ||
		n.IntervalSpan != nil && (n.IntervalSpan[0] < 0 || n.IntervalSpan[1] > utf8.RuneCountInString(p.Quote)) {
		return ValueMismatch, nil
	}
	source, err := r.Source(p.Source)
	if err != nil {
		return "", err
	}
	text, err := r.reading(source.File)
	if err != nil {
		return "", err
	}
	if _, around, ok := text.place(p.Excerpt, source.File.Kind); !ok || !n.matches(around, p.Span[0]) {
		return ValueMismatch, nil
	}
	return OK, nil
}

type AdoptRequest struct {
	Head
	Reason string `json:"reason"`
}

// AdoptClaim makes a claim usable as evidence. A claim that quotes a corrected
// or withdrawn source has to cite the new text first.
func (s *Store) AdoptClaim(study refs.Study, by refs.Actor, q AdoptRequest) (refs.Object, error) {
	r, err := s.write(study, by, q.RequestID, "claim_adopt", q, func(r *Reader, tx *refs.Tx) error {
		o, claim, err := r.base(q.Head)
		if err != nil {
			return err
		}
		if claim.Status == Adopted {
			return refuse("already_adopted")
		}
		if reasons, err := r.Unadoptable(claim); err != nil {
			return err
		} else if len(reasons) > 0 {
			return refuse(reasons...)
		}
		d := refs.Decision{Kind: "claim_adopt", Target: o.Ref, Value: json.RawMessage("null"), Reason: q.Reason}
		for _, p := range claim.Passages {
			d.Basis = append(d.Basis, p.Ref)
		}
		decision, err := r.decide(tx, d, nil)
		if err != nil {
			return err
		}
		claim.Status, claim.Decision = Adopted, &decision
		_, err = tx.Put("claim", q.ID, q.BaseVersion, claim)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return r.Outputs[0], nil
}

// base reads the claim that a change starts from. It has to be the latest.
func (r *Reader) base(h Head) (refs.Object, Claim, error) {
	o, err := r.Latest("claim", h.ID)
	if err != nil {
		return o, Claim{}, err
	}
	if o.Ref.Version != h.BaseVersion {
		return o, Claim{}, &refs.Stale{Latest: o}
	}
	c, err := r.Claim(o.Ref)
	return o, c, err
}

// Unadoptable lists what stands between a draft and its adoption.
func (r *Reader) Unadoptable(c Claim) ([]string, error) {
	var out codes
	for _, x := range c.Statistics {
		if x.Check != OK {
			out.add(ValueMismatch)
		}
	}
	for _, x := range c.Passages {
		reason, err := r.usable(x.Ref)
		if err != nil {
			return nil, err
		}
		out.add(reason)
		p, err := r.Passage(x.Ref)
		if err != nil {
			return nil, err
		}
		state, err := r.standing(p.Source)
		if err != nil {
			return nil, err
		}
		if state != Active {
			out.add("source_" + state)
		}
	}
	return out, nil
}

type MeasurableRequest struct {
	Head
	Measure    *string `json:"measure"`
	Measurable string  `json:"measurable"`
}

// SetMeasurable records that data for a construct appeared, or cannot be had.
// The quotes, the counterexamples and an adoption stay as they are.
func (s *Store) SetMeasurable(study refs.Study, by refs.Actor, q MeasurableRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "claim", q, func(r *Reader) (any, error) {
		_, c, err := r.base(q.Head)
		if err != nil {
			return nil, err
		}
		c.Measure, c.Measurable = q.Measure, q.Measurable
		return c, c.Statement.check()
	})
}

// Parts names the passages and statistics of a claim that a use rests on, by
// their place in the claim.
type Parts struct {
	Passages   []int `json:"passages"`
	Statistics []int `json:"statistics"`
}

// Verdict says whether something may serve as evidence now.
type Verdict struct {
	OK      bool     `json:"ok"`
	Reasons []string `json:"reasons"`
}

// Admissible decides whether a claim or a passage may be used as evidence. The
// rules apply to every part that the use names, so a corrected number cannot
// hide behind another passage that still holds.
func (r *Reader) Admissible(ref refs.Ref, use string, parts Parts) (Verdict, error) {
	why, err := codes{}, refs.ErrKind
	switch ref.Kind {
	case "passage":
		var reason string
		reason, err = r.usable(ref)
		why.add(reason)
	case "claim":
		err = r.admitClaim(ref, use, parts, why.add)
	}
	return Verdict{err == nil && len(why) == 0, why}, err
}

// usable gives the reason why a passage cannot be evidence, if there is one.
func (r *Reader) usable(ref refs.Ref) (string, error) {
	p, err := r.Passage(ref)
	if err != nil {
		return "", err
	}
	if p.Check != OK || p.Place == nil {
		return QuoteMismatch, nil
	}
	hit, err := r.affected(p)
	if hit {
		return "passage_affected", err
	}
	return "", err
}

func (r *Reader) admitClaim(ref refs.Ref, use string, parts Parts, add func(string)) error {
	if !one(use, "support", "against", "measurement", "background", "inference") {
		return invalid("use")
	}
	c, err := r.Claim(ref)
	if err != nil {
		return err
	}
	if c.Status != Adopted {
		add("not_adopted")
	}
	kept, reason, err := r.reviewed(ref, c)
	if err != nil {
		return err
	}
	add(reason)
	supported := false
	for _, i := range parts.Passages {
		if i < 0 || i >= len(c.Passages) {
			return invalid("parts.passages")
		}
		if err = r.admitPassage(c, i, kept, add); err != nil {
			return err
		}
		supported = supported || c.Passages[i].Role == "support"
	}
	for _, i := range parts.Statistics {
		if i < 0 || i >= len(c.Statistics) {
			return invalid("parts.statistics")
		}
		if err = r.admitNumber(c, i, kept, add); err != nil {
			return err
		}
	}
	if len(parts.Passages) == 0 {
		add("no_passage")
	} else if use != "background" && !supported {
		add("no_support")
	}
	return nil
}

// admitPassage and admitNumber judge one part of a claim, given what the reviews
// kept of it. Uses, reviews and corrections all go by them.
func (r *Reader) admitPassage(c Claim, i int, kept keep, add func(string)) error {
	reason, err := r.usable(c.Passages[i].Ref)
	add(reason)
	if !kept.passage(i) {
		add("not_kept")
	}
	return err
}

func (r *Reader) admitNumber(c Claim, i int, kept keep, add func(string)) error {
	x := c.Statistics[i]
	if x.Check != OK {
		add(ValueMismatch)
	}
	reason, err := r.usable(x.Passage)
	if err != nil {
		return err
	}
	add(reason)
	if !kept.number(c, i) {
		add("not_kept")
	}
	p, err := r.Passage(x.Passage)
	if err == nil && p.TableCheck != nil && *p.TableCheck == Unverifiable {
		add("table_unverified")
	}
	return err
}
