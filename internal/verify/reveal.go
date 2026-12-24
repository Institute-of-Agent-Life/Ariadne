package verify

import (
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Rounds reads the rounds of independent judgments.
type Rounds interface {
	Round(*refs.View, refs.Ref) (Round, error)
}

// Round is one of them. Replaced says which seat took the place of another one.
type Round struct {
	Seats     []string
	Submitted []string
	Replaced  map[string]string
	Opened    *time.Time
	Judgments []SeatJudgment
}

type SeatJudgment struct {
	Seat  string          `json:"seat"`
	Arm   string          `json:"arm"`
	Value json.RawMessage `json:"value"`
	Moment
}

func (o *op) round(ref refs.Ref) (Round, error) {
	if o.store.Rounds == nil {
		return Round{}, design.ErrNotWired
	}
	return o.store.Rounds.Round(o.View, ref)
}

// Awaited names those of a round whose judgment is not in.
type Awaited struct {
	Round refs.Ref  `json:"round"`
	Seats []Waiting `json:"seats"`
}

// Waiting is who has to judge, and whose place they took if it is not their own.
type Waiting struct {
	Seat     string `json:"seat"`
	Replaces string `json:"replaces"`
}

// pending lists the seats whose judgment is not in, by them or by whoever took
// their place.
func (r Round) pending(seats []string) []Waiting {
	out := []Waiting{}
	for _, seat := range seats {
		x := Waiting{Seat: seat}
		for range r.Replaced { // somebody can take the place of a replacement too
			if next := r.Replaced[x.Seat]; next != "" && !slices.Contains(r.Submitted, x.Seat) {
				x = Waiting{next, seat}
			}
		}
		if !slices.Contains(r.Submitted, x.Seat) {
			out = append(out, x)
		}
	}
	return out
}

// Reports reads what a run gave. It is asked only about runs that somebody may
// see.
type Reports interface {
	Report(study refs.Study, run string) (Report, error)
}

type Estimate struct {
	Estimate Number `json:"estimate"`
	SE       Number `json:"se"`
	CILow    Number `json:"ci_low"`
	CIHigh   Number `json:"ci_high"`
	N        Number `json:"n"`
}

func (e Estimate) metric(name string) Number {
	return map[string]Number{"estimate": e.Estimate, "se": e.SE, "ci_low": e.CILow, "ci_high": e.CIHigh, "n": e.N}[name]
}

// Deviation is something that did not go as it was locked: the sample, the
// settings, an exclusion or the time.
type Deviation struct {
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

// Report has one estimate for each comparison. The main one is called primary.
type Report struct {
	Run        string              `json:"run"`
	Analysis   refs.Ref            `json:"analysis"`
	Snapshot   refs.Ref            `json:"snapshot"`
	Results    map[string]Estimate `json:"results"`
	Deviations []Deviation         `json:"deviations"`
}

// PublicReport is a report as others see it. The data that a run really used may
// still be sealed for another protocol.
type PublicReport struct {
	Run        string              `json:"run"`
	Analysis   refs.Ref            `json:"analysis"`
	Snapshot   PublicRef           `json:"snapshot"`
	Results    map[string]Estimate `json:"results"`
	Deviations []Deviation         `json:"deviations"`
}

func (o *op) publicReport(r Report) (*PublicReport, error) {
	snapshot, err := o.public(r.Snapshot)
	if err != nil {
		return nil, err
	}
	return &PublicReport{r.Run, r.Analysis, snapshot, r.Results, r.Deviations}, nil
}

// report is the one that a public report was made of.
func (r PublicReport) report(snapshot refs.Ref) Report {
	return Report{r.Run, r.Analysis, snapshot, r.Results, r.Deviations}
}

// Outcome is one arm on the page of a reveal.
type Outcome struct {
	Arm        string        `json:"arm"`
	State      string        `json:"state"`
	Reason     string        `json:"reason"`
	Slot       string        `json:"slot"`
	Report     *PublicReport `json:"report"`
	Criteria   []Finding     `json:"criteria"`
	Judgments  []Independent `json:"judgments"`
	Deviations []Deviation   `json:"deviations"`
}

// Finding says whether a criterion is met, and whether it stood before anything
// was seen. A criterion that somebody has to judge has no answer of its own.
type Finding struct {
	ID    string `json:"id"`
	Met   *bool  `json:"met"`
	Order string `json:"order"`
}

type Independent struct {
	SeatJudgment
	Order string `json:"order"`
}

// Failed is an arm without a result to go by.
const Failed = "failed"

// Reveal is what came out. It accepts nothing, which is a decision of its own.
type Reveal struct {
	Protocol refs.Ref `json:"protocol"`
	Moment
	Outcomes    []Outcome   `json:"outcomes"`
	Absent      []Awaited   `json:"absent"`
	StatusKnown []string    `json:"status_known"`
	Eligibility Eligibility `json:"eligibility"`
}

type RevealRequest struct {
	RequestID         string `json:"request_id"`
	ID                string `json:"id"`
	Version           int    `json:"version"`
	EligibilitySHA256 string `json:"eligibility_sha256"`
}

// Reveal shows the results of a version, once its own rule allows it. The
// results and the record that they were seen are one change.
func (s *Store) Reveal(study refs.Study, by refs.Actor, q RevealRequest) (Reveal, error) {
	var none Reveal
	if !by.IsResearcher() {
		return none, refs.ErrIdentity
	}
	if s.Reports == nil || s.Seals == nil {
		return none, design.ErrNotWired
	}
	// Who was assigned to what never changes, and reading it takes the locks.
	received, err := answer(s, study, func(o *op) (*refs.Ref, error) {
		x, err := o.state(q.ID, q.Version)
		if err != nil {
			return nil, err
		}
		return x.received, nil
	})
	if err != nil {
		return none, err
	}
	strayed := []Deviation{}
	if received != nil {
		a, err := s.Design.Assigned(*received)
		if err != nil {
			return none, err
		}
		strayed = departures(a)
	}
	r, err := s.write(study, by, q.RequestID, "reveal", q, func(o *op) error {
		x, err := o.state(q.ID, q.Version)
		if err != nil {
			return err
		}
		if err = x.can("reveal"); err != nil {
			return err
		}
		absent, err := o.met(x, IdentityOf(by))
		if err != nil {
			return err
		}
		e, err := o.current(x)
		if err != nil {
			return err
		}
		if e.SHA256 != q.EligibilitySHA256 || e.worse(*x.confirmed) {
			return ErrEligibility
		}
		// How the runs went comes last, or a refusal would tell it.
		if slices.ContainsFunc(x.arms, func(a *armState) bool { return a.state == running }) {
			return ErrReconciling
		}
		return o.reveal(x, by, Reveal{Protocol: x.ref, Moment: o.now, Outcomes: []Outcome{}, Absent: absent, StatusKnown: e.Status, Eligibility: e}, strayed)
	})
	if err != nil {
		return none, err
	}
	out, _, err := output[Reveal](r, "reveal")
	if err != nil {
		return none, err
	}
	return out, nil
}

// departures says who did not get what was assigned, and who was lost.
func departures(a design.Assigned) []Deviation {
	out := []Deviation{}
	for _, r := range a.Received {
		if r.Received != a.Groups[r.Assign] {
			out = append(out, Deviation{"received", r.Assign})
		}
	}
	for _, l := range a.Lost {
		out = append(out, Deviation{"lost", l.Observe})
	}
	return out
}

// met checks the rule that was locked. How the runs went does not matter, so a
// refusal says nothing about it.
func (o *op) met(x *state, who Identity) ([]Awaited, error) {
	reasons, dispatched := []string{}, false
	for _, a := range x.arms {
		u := a.last()
		switch {
		case a.state == abandoned:
			continue
		case u == nil:
			reasons = append(reasons, "not_dispatched."+a.id)
			continue
		case o.now.At.Before(u.PublishAt):
			return nil, &NotYet{u.PublishAt}
		}
		dispatched = true
	}
	if !dispatched {
		reasons = append(reasons, "nothing_to_reveal")
	}
	absent, rule := []Awaited{}, x.p.Reveal
	for _, r := range rule.Required {
		y, err := o.round(r.Round)
		if err != nil {
			return nil, err
		}
		if seats := y.pending(r.Seats); len(seats) > 0 && rule.When == allJudged {
			if rule.Absent != proceedAfter || !o.now.At.After(*rule.AbsentAfter) {
				reasons = append(reasons, "judgments."+r.Round.ID)
			}
			absent = append(absent, Awaited{r.Round, seats})
		}
		// Only the round itself can open what was judged.
		if len(reasons) == 0 && y.Opened == nil {
			return nil, ErrSealedRound
		}
	}
	if rule.When == atTime && o.now.At.Before(*rule.At) {
		reasons = append(reasons, "at")
	}
	if len(reasons) > 0 {
		return nil, &Unmet{Reasons: reasons}
	}
	uses := []Use{}
	for _, a := range x.arms {
		uses = append(uses, a.uses...)
	}
	if err := o.unsealed(who, x.data(uses...)...); err != nil {
		return nil, err
	}
	if err := o.nameable(x.data(uses...)...); err != nil {
		return nil, err
	}
	return absent, nil
}

// Unmet lists what a reveal still waits for.
type Unmet struct {
	Reasons []string `json:"reasons"`
}

func (e *Unmet) Error() string        { return ErrReveal.Text }
func (e *Unmet) Is(target error) bool { return target == ErrReveal }

func (o *op) reveal(x *state, by refs.Actor, out Reveal, strayed []Deviation) error {
	views := []Exposure{}
	for _, a := range x.arms {
		y := Outcome{Arm: a.id, State: a.state, Reason: a.reason, Criteria: []Finding{}, Judgments: []Independent{}, Deviations: []Deviation{}}
		u := a.last()
		var r *Report
		if u != nil {
			e := Exposure{View: View{Identity: IdentityOf(by), What: "reveal", Via: "reveal"}}
			var err error
			if e.Content, e.Shown, r, err = o.disclose(*u, true); err != nil {
				return err
			}
			y.Slot, views = u.Slot, append(views, e)
		}
		if a.state == done {
			var err error
			if y.Report, err = o.publicReport(*r); err != nil {
				return err
			}
			if y.Deviations, err = o.deviations(x, a, u, *r); err != nil {
				return err
			}
			y.Deviations = append(y.Deviations, strayed...)
		} else if a.state != abandoned {
			y.State = Failed
			if u != nil {
				y.Reason = u.Reason
			}
		}
		if err := o.findings(x, a, r, &y); err != nil {
			return err
		}
		out.Outcomes = append(out.Outcomes, y)
	}
	for _, e := range views {
		if err := o.expose(e); err != nil {
			return err
		}
	}
	ref, err := o.put("reveal", versioned(x.id, x.version), 0, out)
	if err != nil {
		return err
	}
	return o.happen(x, Event{Op: "reveal", Bound: &ref})
}

// deviations compares a run with what was locked.
func (o *op) deviations(x *state, a *armState, u *Use, r Report) ([]Deviation, error) {
	out := []Deviation{}
	n, ok := exact(r.Results[primary].N)
	if !ok || n.RatString() != strconv.Itoa(x.p.Data.PublishedN) {
		out = append(out, Deviation{"sample", string(r.Results[primary].N)})
	}
	fixed := x.p.inputs(*x.p.arm(a.id))
	if r.Analysis != fixed.Analysis {
		out = append(out, Deviation{"settings", r.Analysis.ID})
	}
	if r.Snapshot != fixed.Snapshot {
		out = append(out, Deviation{"settings", r.Snapshot.ID})
	}
	h, err := o.history()
	if err != nil {
		return nil, err
	}
	now, err := o.current(x)
	if err != nil {
		return nil, err
	}
	for _, l := range h.order[u.Order:] {
		if l.Op != seenOp || !slices.ContainsFunc(now.Affected, func(y Affected) bool { return y.Exposure == l.Exposure && y.Arm == a.id }) {
			continue
		}
		kind := "seen_during_run"
		if at, sure := h.exposures[l.Exposure-1].when(); !sure {
			kind = "seen_unverified"
		} else if at.Before(u.Consumed.At) {
			kind = "seen_before_run"
		}
		out = append(out, Deviation{kind, strconv.Itoa(l.Exposure)})
	}
	return append(out, r.Deviations...), nil
}

// judged is a version as one of its runs really was. A criterion of some version
// may judge that run only where it was given exactly what was locked, down to the
// name and the digest of both, and where the words mean the same in both versions.
// What came of anything else meets no standard.
func (x *state) judged(from *state, k Criterion, used *Inputs) (Protocol, bool) {
	out := x.p.with(k.Arm, used)
	fits := used != nil && *used == x.p.inputs(*x.p.arm(k.Arm))
	return out, fits && same(out.standard(x.id, k), from.p.standard(from.id, k))
}

// findings puts the criteria and the judgments beside the result. A judgment has
// no place in the order of the study, so it goes by its time.
func (o *op) findings(x *state, a *armState, r *Report, y *Outcome) error {
	arm := a.id
	var used *Inputs
	if r != nil {
		used = a.last().Used
	}
	for _, k := range x.p.RevisionCriteria {
		if k.Arm != arm {
			continue
		}
		judged, fits := x.judged(x, k, used)
		order, err := o.stood(x, k, x, judged)
		if err != nil {
			return err
		}
		f := Finding{ID: k.ID, Order: order}
		if fits {
			f.Met = k.met(r.Results)
		}
		y.Criteria = append(y.Criteria, f)
	}
	for _, r := range x.p.Reveal.Required {
		z, err := o.round(r.Round)
		if err != nil {
			return err
		}
		for _, j := range z.Judgments {
			if j.Arm != "" && j.Arm != arm {
				continue
			}
			order, err := o.precedes(x.id, x.p.with(arm, used), arm, 0, j.Moment)
			if err != nil {
				return err
			}
			y.Judgments = append(y.Judgments, Independent{j, order})
		}
	}
	return nil
}

// met applies a mechanical criterion to the estimate that it names. There is no
// answer without a test or without a result.
func (k Criterion) met(results map[string]Estimate) *bool {
	if k.Test == nil {
		return nil
	}
	x, ok := results[k.Comparison]
	if !ok {
		return nil
	}
	a, ok := exact(x.metric(k.Test.Metric))
	b, valid := exact(k.Test.Value)
	if !ok || !valid {
		return nil
	}
	c := a.Cmp(b)
	yes := map[string]bool{"<": c < 0, "<=": c <= 0, ">": c > 0, ">=": c >= 0}[k.Test.Op]
	return &yes
}
