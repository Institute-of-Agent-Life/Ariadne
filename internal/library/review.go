package library

import (
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// ReviewLine is one line of the review log. The core opens a review when a
// correction touches a claim. The researcher settles it.
type ReviewLine struct {
	Seq    int      `json:"seq"`
	Kind   string   `json:"kind"`
	Target refs.Ref `json:"target"`
	State  string   `json:"state"`

	// Of an opened review.
	Correction *refs.Ref  `json:"correction,omitempty"`
	Passages   []refs.Ref `json:"passages,omitempty"`

	// Of a settled one.
	Settles []int       `json:"settles,omitempty"`
	Keep    *Parts      `json:"keep,omitempty"`
	Reason  string      `json:"reason,omitempty"`
	By      *refs.Actor `json:"by,omitempty"`
	At      *time.Time  `json:"at,omitempty"`
}

const (
	Opened  = "opened"
	Settled = "settled"
	Kept    = "kept"
	Revised = "revised"
)

func (r *Reader) Reviews() ([]ReviewLine, error) {
	out, lost, err := r.LegibleReviews()
	if err == nil && len(lost) > 0 {
		return nil, refs.ErrDamaged
	}
	return out, err
}

// whole says whether a line has what its kind is written with, and nothing of the
// other kind. Only the researcher settles anything.
func (l ReviewLine) whole() bool {
	opens, settles := l.Correction != nil || l.Passages != nil, l.Settles != nil || l.Keep != nil || l.Reason != "" || l.By != nil || l.At != nil
	if !full(l.Target, "claim") {
		return false
	}
	if l.Kind == Opened {
		return !settles && one(l.State, NeedsReview, PartlyAffected) && l.Correction != nil && full(*l.Correction, "source") &&
			len(l.Passages) > 0 && all(l.Passages, func(p refs.Ref) bool { return full(p, "passage") })
	}
	if opens || l.Kind != Settled || len(l.Settles) == 0 || !distinct(l.Settles, 1) || l.Keep == nil || !l.Keep.whole() || blank(l.Reason) ||
		l.By == nil || !l.By.IsResearcher() || l.At == nil || l.At.IsZero() {
		return false
	}
	return l.State == Kept && len(l.Keep.Passages) > 0 || l.State == Revised && len(l.Keep.Passages)+len(l.Keep.Statistics) == 0
}

// distinct says whether a list has numbers from least on, and each of them once.
func distinct(list []int, least int) bool {
	seen := map[int]bool{}
	for _, n := range list {
		if n < least || seen[n] {
			return false
		}
		seen[n] = true
	}
	return true
}

func (p Parts) whole() bool { return distinct(p.Passages, 0) && distinct(p.Statistics, 0) }

func (p Parts) within(c Claim) bool {
	beyond := func(n int) func(int) bool { return func(i int) bool { return i >= n } }
	return p.whole() && !slices.ContainsFunc(p.Passages, beyond(len(c.Passages))) && !slices.ContainsFunc(p.Statistics, beyond(len(c.Statistics)))
}

// LegibleReviews lists the reviews to show them, and the numbers of the lines
// that cannot be read.
func (r *Reader) LegibleReviews() (out []ReviewLine, lost []int, err error) {
	raw, err := r.Legible("review", refs.Sole)
	open := map[int]refs.Ref{} // what waits, by the number of its line
	for i, line := range raw {
		l, bad := read[ReviewLine](line)
		ok := bad == nil
		// A line settles what was opened before it about the same claim, and once. Of
		// one that cannot be read nobody knows what it opened.
		for _, n := range l.Settles {
			ok = ok && (open[n] == l.Target || slices.Contains(lost, n))
		}
		// It keeps parts that the claim has. A claim that cannot be read is lost itself,
		// and nothing rests on it.
		if ok && l.Keep != nil {
			c, bad := r.Claim(l.Target)
			ok = bad != nil || l.Keep.within(c)
		}
		if !ok {
			lost = append(lost, i+1)
			continue
		}
		for _, n := range l.Settles {
			delete(open, n)
		}
		if l.Kind == Opened {
			open[l.Seq] = l.Target
		}
		out = append(out, l)
	}
	return out, lost, err
}

// cites reports whether a claim rests on one of the passages.
func (c Claim) cites(list []refs.Ref, roles ...string) bool {
	return slices.ContainsFunc(c.Passages, func(p Cited) bool { return one(p.Role, roles...) && slices.Contains(list, p.Ref) })
}

// adoption is one act of adopting a claim. A review belongs to one of them, and
// so does each part that it keeps or lets go. Versions that only change the
// measure share theirs. One that is adopted afresh was checked against the
// corrections known by then, and has reviews of its own.
type adoption struct {
	claim string
	by    refs.Ref // the decision, or the suggestion that brought the claim
}

// adoption of a draft is the zero one, which no review is about.
func (c Claim) adoption(ref refs.Ref) adoption {
	switch {
	case c.Status == Adopted && c.Decision != nil:
		return adoption{ref.ID, *c.Decision}
	case c.Status == Adopted && c.Origin.Origin != nil:
		return adoption{ref.ID, *c.Origin.Origin}
	}
	return adoption{}
}

// keep is what each settled review of an adoption left usable, by the place of
// the parts in the claim. Two of them can look the same.
type keep []Parts

func (k keep) passage(i int) bool {
	return !slices.ContainsFunc(k, func(p Parts) bool { return !slices.Contains(p.Passages, i) })
}

// number asks for the passage too: a number stands with the text that prints it.
func (k keep) number(c Claim, i int) bool {
	return k.passage(c.printed(i)) && !slices.ContainsFunc(k, func(p Parts) bool { return !slices.Contains(p.Statistics, i) })
}

// printed is the place of the passage that a number is from.
func (c Claim) printed(i int) int {
	return slices.IndexFunc(c.Passages, func(p Cited) bool { return p.Ref == c.Statistics[i].Passage })
}

// unsettled lists the opened reviews that no line settles.
func unsettled(all []ReviewLine) []ReviewLine {
	done := map[int]bool{}
	for _, l := range all {
		for _, n := range l.Settles {
			done[n] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(all), func(l ReviewLine) bool { return l.Kind != Opened || done[l.Seq] })
}

// reviewed gathers the reviews of the adoption that a version belongs to: what
// the settled ones kept, and the reason why it cannot be used, if there is one.
func (r *Reader) reviewed(ref refs.Ref, c Claim) (keep, string, error) {
	all, err := r.Reviews()
	if err != nil {
		return nil, "", err
	}
	out, reason := keep{}, ""
	for _, l := range all {
		if l.Kind != Opened || l.Target.ID != ref.ID {
			continue
		}
		target, err := r.Claim(l.Target)
		if err != nil {
			return nil, "", err
		}
		if target.adoption(l.Target) != c.adoption(ref) {
			continue
		}
		i := slices.IndexFunc(all, func(s ReviewLine) bool { return slices.Contains(s.Settles, l.Seq) })
		switch {
		case i < 0:
			reason = "review_open"
		case all[i].State == Revised:
			out = append(out, Parts{})
			if reason == "" {
				reason = Revised
			}
		default:
			out = append(out, *all[i].Keep)
		}
	}
	return out, reason, nil
}

// Due is a claim with open reviews, and what each part of it may do if it is kept
// now. A number stands with the passage that prints it: With is its place.
type Due struct {
	Target     refs.Ref  `json:"target"`
	Settles    []int     `json:"settles"`
	Passages   []Verdict `json:"passages"`
	Statistics []Verdict `json:"statistics"`
	With       []int     `json:"with"`
}

// Due gathers the open reviews by the version of the claim that they are about. One
// whose claim cannot be read has the parts nil, and is in the errors by its place.
func (r *Reader) Due() ([]Due, map[int]error, error) {
	all, err := r.Reviews()
	if err != nil {
		return nil, nil, err
	}
	out, lost := []Due{}, map[int]error{}
	for _, l := range unsettled(all) {
		i := slices.IndexFunc(out, func(d Due) bool { return d.Target == l.Target })
		if i < 0 {
			i, out = len(out), append(out, Due{Target: l.Target})
			if out[i], err = r.due(l.Target); err != nil {
				out[i], lost[i] = Due{Target: l.Target}, err
			}
		}
		out[i].Settles = append(out[i].Settles, l.Seq)
	}
	return out, lost, nil
}

// due judges each part by the rule that a review is checked by.
func (r *Reader) due(ref refs.Ref) (Due, error) {
	out := Due{Target: ref, Passages: []Verdict{}, Statistics: []Verdict{}, With: []int{}}
	c, err := r.Claim(ref)
	if err != nil {
		return out, err
	}
	kept, _, err := r.reviewed(ref, c)
	if err != nil {
		return out, err
	}
	for i := range c.Passages {
		why := codes{}
		if err = r.admitPassage(c, i, kept, why.add); err != nil {
			return out, err
		}
		out.Passages = append(out.Passages, Verdict{len(why) == 0, why})
	}
	for i := range c.Statistics {
		why := codes{}
		if err = r.admitNumber(c, i, kept, why.add); err != nil {
			return out, err
		}
		out.Statistics = append(out.Statistics, Verdict{len(why) == 0, why})
		out.With = append(out.With, c.printed(i))
	}
	return out, nil
}

type ReviewRequest struct {
	RequestID string   `json:"request_id"`
	Target    refs.Ref `json:"target"`
	BaseSeq   int      `json:"base_seq"`
	Settles   []int    `json:"settles"`
	State     string   `json:"state"`
	Keep      Parts    `json:"keep"`
	Reason    string   `json:"reason"`
}

// Settle closes reviews of a claim. Keeping it means naming the parts that
// still hold: the rest cannot serve as evidence any more.
func (s *Store) Settle(study refs.Study, by refs.Actor, q ReviewRequest) (ReviewLine, error) {
	var line ReviewLine
	if !one(q.State, Kept, Revised) {
		return line, invalid("state")
	}
	if blank(q.Reason) {
		return line, invalid("reason")
	}
	r, err := s.write(study, by, q.RequestID, "review", q, func(r *Reader, tx *refs.Tx) error { return r.settle(tx, q) })
	if err != nil {
		return line, err
	}
	return refs.Read[ReviewLine](r.Outputs[0])
}

func (r *Reader) settle(tx *refs.Tx, q ReviewRequest) error {
	all, err := r.Reviews()
	if err != nil {
		return err
	}
	if len(all) != q.BaseSeq {
		o, err := r.Version("review", strconv.Itoa(len(all)), 0)
		if err != nil {
			return err
		}
		return &refs.Stale{Latest: o}
	}
	open := unsettled(all)
	for i, n := range q.Settles {
		if slices.Contains(q.Settles[:i], n) || !slices.ContainsFunc(open, func(l ReviewLine) bool { return l.Seq == n && l.Target == q.Target }) {
			return invalid("settles")
		}
	}
	if len(q.Settles) == 0 {
		return invalid("settles")
	}
	if err = r.keepable(q); err != nil {
		return err
	}
	value, err := json.Marshal(map[string]any{"settles": q.Settles, "state": q.State, "keep": q.Keep})
	if err != nil {
		return err
	}
	// What one review let go stays gone after the next, and another adoption has
	// nothing to do with it. So no review replaces the decision of another one.
	alone := func(json.RawMessage) bool { return false }
	if _, err = tx.Decide(refs.Decision{Kind: "review", Target: q.Target, Value: value, Reason: q.Reason}, alone); err != nil {
		return err
	}
	by, at := tx.By(), tx.At()
	_, err = tx.Append("review", refs.Sole, func(seq int) any {
		return ReviewLine{Seq: seq, Kind: Settled, Target: q.Target, State: q.State, Settles: q.Settles, Keep: &q.Keep, Reason: q.Reason, By: &by, At: &at}
	})
	return err
}

// decide records a decision that replaces the one that stands, if any.
// One object can have several matters of a kind, which same tells apart.
func (r *Reader) decide(tx *refs.Tx, d refs.Decision, same func(json.RawMessage) bool) (refs.Ref, error) {
	old, err := r.Standing(d.Kind, d.Target, same)
	if err != nil {
		return refs.Ref{}, err
	}
	if old != nil {
		d.Supersedes = &old.Ref.ID
	}
	return tx.Decide(d, same)
}

// keepable checks the parts that a review wants to keep. They have to stand after
// it, with everything that the reviews before it let go.
func (r *Reader) keepable(q ReviewRequest) error {
	c, err := r.Claim(q.Target)
	if err != nil {
		return err
	}
	if q.State == Revised {
		if len(q.Keep.Passages)+len(q.Keep.Statistics) > 0 {
			return invalid("keep")
		}
		return nil
	}
	if !q.Keep.within(c) {
		return invalid("keep")
	}
	after, _, err := r.reviewed(q.Target, c)
	if err != nil {
		return err
	}
	after = append(after, q.Keep)
	var why codes
	supported := false
	for _, i := range q.Keep.Passages {
		if err = r.admitPassage(c, i, after, why.add); err != nil {
			return err
		}
		supported = supported || c.Passages[i].Role == "support"
	}
	for _, i := range q.Keep.Statistics {
		if err = r.admitNumber(c, i, after, why.add); err != nil {
			return err
		}
	}
	if !supported {
		why.add("no_support")
	}
	if len(why) > 0 {
		return refuse(why...)
	}
	return nil
}

// impact finds the claims that a correction touches, and opens their reviews. A
// restoration lists the passages alone: the open reviews wait for the researcher.
func (r *Reader) impact(places []Position, restored bool) (Impact, []ReviewLine, error) {
	out := Impact{Passages: []refs.Ref{}, Claims: []ClaimState{}, Direct: []Use{}, Indirect: []Use{}, Manuscripts: []refs.Ref{}}
	passages, err := r.every("passage")
	if err != nil {
		return out, nil, err
	}
	for _, o := range passages {
		p, err := r.Passage(o.Ref)
		if err != nil {
			return out, nil, err
		}
		if p.Place != nil && slices.ContainsFunc(places, func(q Position) bool { return q.covers(*p.Place) }) {
			out.Passages = append(out.Passages, o.Ref)
		}
	}
	if restored {
		return out, nil, nil
	}
	ids, err := r.IDs("claim")
	if err != nil {
		return out, nil, err
	}
	reviews, of := []ReviewLine{}, slices.Clone(out.Passages)
	for _, id := range ids {
		list, err := r.editions(id)
		if err != nil {
			return out, nil, err
		}
		for _, x := range list {
			if x.cites(out.Passages, "support") {
				of = append(of, x.ref)
			}
		}
		for i, x := range list {
			// The newest version speaks for its adoption. Nobody rests on an old draft.
			mine := x.adoption(x.ref)
			if i+1 < len(list) && (x.Status != Adopted || list[i+1].adoption(x.ref) == mine) {
				continue
			}
			state, err := r.touched(x, out.Passages)
			if err != nil {
				return out, nil, err
			}
			if state.State != Unchanged || state.Hint {
				out.Claims = append(out.Claims, state)
			}
			if state.State != Unchanged && x.Status == Adopted {
				reviews = append(reviews, ReviewLine{Kind: Opened, Target: x.ref, State: state.State, Passages: x.quoted(out.Passages)})
			}
		}
	}
	return out, reviews, r.uses(&out, of)
}

// edition is one version of a claim. Others may hold on to any of them.
type edition struct {
	ref refs.Ref
	Claim
}

func (r *Reader) editions(id string) ([]edition, error) {
	list, err := r.versions("claim", id)
	if err != nil {
		return nil, err
	}
	out := make([]edition, len(list))
	for i, o := range list {
		out[i].ref = o.Ref
		if out[i].Claim, err = r.Claim(o.Ref); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// quoted lists the passages of a list that support the claim.
func (c Claim) quoted(list []refs.Ref) []refs.Ref {
	out := []refs.Ref{}
	for _, p := range c.Passages {
		if p.Role == "support" && slices.Contains(list, p.Ref) {
			out = append(out, p.Ref)
		}
	}
	return out
}

// touched says what a correction did to one version of a claim.
func (r *Reader) touched(x edition, hit []refs.Ref) (ClaimState, error) {
	out := ClaimState{Claim: x.ref, State: Unchanged, Hint: x.cites(hit, "background", "against")}
	if !x.cites(hit, "support") {
		return out, nil
	}
	out.State = NeedsReview
	kept, _, err := r.reviewed(x.ref, x.Claim)
	if err != nil {
		return out, err
	}
	for i, p := range x.Passages {
		if p.Role != "support" || slices.Contains(hit, p.Ref) {
			continue
		}
		var why codes
		if err = r.admitPassage(x.Claim, i, kept, why.add); err != nil {
			return out, err
		}
		if len(why) == 0 {
			out.State = PartlyAffected
		}
	}
	return out, nil
}

// uses asks the owner of the models what rests on the passages and on every
// version of the claims.
func (r *Reader) uses(out *Impact, of []refs.Ref) error {
	if r.store.Impact == nil || len(of) == 0 {
		return nil
	}
	list, err := r.store.Impact.Uses(r.Study, of)
	if err != nil {
		return err
	}
	direct := func(u Use) bool { return slices.Contains(out.Passages, u.Of) }
	for _, u := range list {
		same := func(x Use) bool { return x.User == u.User && x.Element == u.Element }
		switch {
		case direct(u):
			out.Direct = append(out.Direct, u)
		case !slices.ContainsFunc(list, func(x Use) bool { return same(x) && direct(x) }):
			out.Indirect = append(out.Indirect, u)
		}
	}
	return nil
}

// States implements Snapshot for a caller that already holds the lock of the
// library, such as a preview that also reads the models.
func (r *Reader) States(study refs.Study, list []refs.Ref) (map[refs.Ref]string, error) {
	if study != r.Study {
		return nil, refs.ErrStudy
	}
	out := map[refs.Ref]string{}
	for _, ref := range list {
		state, err := r.state(ref)
		if err != nil {
			return nil, err
		}
		out[ref] = state
	}
	return out, nil
}

func (r *Reader) state(ref refs.Ref) (string, error) {
	var x any
	var err error
	switch ref.Kind {
	case "source":
		if _, err = r.Source(ref); err == nil {
			return r.standing(ref)
		}
		return "", err
	case "passage":
		x, err = r.Admissible(ref, "", Parts{})
	case "claim":
		x, err = r.claimState(ref)
	default:
		_, err = r.Resolve(ref)
		x = "stored"
	}
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(x)
	return string(b), err
}

// claimState names the verdict on every part of a claim.
func (r *Reader) claimState(ref refs.Ref) ([][]string, error) {
	c, err := r.Claim(ref)
	if err != nil {
		return nil, err
	}
	out := [][]string{}
	for i := range len(c.Passages) + len(c.Statistics) {
		parts := Parts{Passages: []int{i}}
		if n := i - len(c.Passages); n >= 0 {
			parts = Parts{Statistics: []int{n}}
		}
		v, err := r.Admissible(ref, "background", parts)
		if err != nil {
			return nil, err
		}
		out = append(out, v.Reasons)
	}
	return out, nil
}
