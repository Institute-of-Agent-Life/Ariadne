package library

import (
	"encoding/json"
	"reflect"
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
	return decodeLines[ReviewLine](r, "review", refs.Sole)
}

// cites reports whether a claim rests on one of the passages.
func (c Claim) cites(list []refs.Ref, roles ...string) bool {
	return slices.ContainsFunc(c.Passages, func(p Cited) bool { return one(p.Role, roles...) && slices.Contains(list, p.Ref) })
}

// judged reports whether a review of target also binds another version of the
// claim. A version adopted afresh was checked against the corrections known by
// then, and stands on its own.
func (r *Reader) judged(target refs.Ref, ref refs.Ref, c Claim) (bool, error) {
	if target.ID != ref.ID {
		return false, nil
	}
	t, err := r.Claim(target)
	if err != nil {
		return false, err
	}
	return ref.Version <= target.Version || c.adoption() == t.adoption(), nil
}

// adoption names the decision that made a claim evidence. For one that came
// with an adopted suggestion, this is the decision about the suggestion.
func (c Claim) adoption() refs.Ref {
	switch {
	case c.Status == Adopted && c.Decision != nil:
		return *c.Decision
	case c.Status == Adopted && c.Origin.Origin != nil:
		return *c.Origin.Origin
	}
	return refs.Ref{}
}

type kept struct {
	passages   []refs.Ref
	statistics []CheckedStatistic
}

// keep is what every settled review of a claim left usable.
type keep []kept

func (k keep) passage(ref refs.Ref) bool {
	return !slices.ContainsFunc(k, func(x kept) bool { return !slices.Contains(x.passages, ref) })
}

// number asks for the passage too: a number stands with the text that prints it.
func (k keep) number(n CheckedStatistic) bool {
	return k.passage(n.Passage) && !slices.ContainsFunc(k, func(x kept) bool {
		return !slices.ContainsFunc(x.statistics, func(m CheckedStatistic) bool { return reflect.DeepEqual(m, n) })
	})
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

// reviewed gathers the reviews of a claim: what the settled ones kept, and the
// reason why it cannot be used, if there is one.
func (r *Reader) reviewed(ref refs.Ref, c Claim) (keep, string, error) {
	all, err := r.Reviews()
	if err != nil {
		return nil, "", err
	}
	open, out, reason := unsettled(all), keep{}, ""
	for _, l := range all {
		if l.Kind != Opened || !c.cites(l.Passages, "support") {
			continue
		}
		if mine, err := r.judged(l.Target, ref, c); err != nil {
			return nil, "", err
		} else if !mine {
			continue
		}
		if slices.ContainsFunc(open, func(o ReviewLine) bool { return o.Seq == l.Seq }) {
			reason = "review_open"
			continue
		}
		i := slices.IndexFunc(all, func(s ReviewLine) bool { return slices.Contains(s.Settles, l.Seq) })
		if all[i].State == Revised {
			out = append(out, kept{})
			if reason == "" {
				reason = Revised
			}
			continue
		}
		target, err := r.Claim(l.Target)
		if err != nil {
			return nil, "", err
		}
		out = append(out, target.pick(*all[i].Keep))
	}
	return out, reason, nil
}

func (c Claim) pick(p Parts) (k kept) {
	for _, i := range p.Passages {
		k.passages = append(k.passages, c.Passages[i].Ref)
	}
	for _, i := range p.Statistics {
		k.statistics = append(k.statistics, c.Statistics[i])
	}
	return k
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
	r, err := s.write(study, by, q.RequestID, "review", q, func(r *Reader, tx *refs.Tx) error {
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
		if _, err = r.decide(tx, refs.Decision{Kind: "review", Target: q.Target, Value: value, Reason: q.Reason}, nil); err != nil {
			return err
		}
		by, at := tx.By(), tx.At()
		line = ReviewLine{Kind: Settled, Target: q.Target, State: q.State, Settles: q.Settles, Keep: &q.Keep, Reason: q.Reason, By: &by, At: &at}
		_, err = tx.Append("review", refs.Sole, func(seq int) any {
			line.Seq = seq
			return line
		})
		return err
	})
	if err != nil {
		return line, err
	}
	return refs.Read[ReviewLine](r.Outputs[0])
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
	after = append(after, c.pick(q.Keep))
	var why codes
	supported := false
	for _, i := range q.Keep.Passages {
		if err = r.admitPassage(c.Passages[i].Ref, after, why.add); err != nil {
			return err
		}
		supported = supported || c.Passages[i].Role == "support"
	}
	for _, i := range q.Keep.Statistics {
		if err = r.admitNumber(c.Statistics[i], after, why.add); err != nil {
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

func (p Parts) within(c Claim) bool {
	good := func(list []int, n int) bool {
		for k, i := range list {
			if i < 0 || i >= n || slices.Contains(list[:k], i) {
				return false
			}
		}
		return true
	}
	return good(p.Passages, len(c.Passages)) && good(p.Statistics, len(c.Statistics))
}

// impact finds the claims that a correction touches, and opens their reviews. A
// restoration lists the passages alone: the open reviews wait for the researcher.
func (r *Reader) impact(places []Position, restored bool) (Impact, []ReviewLine, error) {
	out := Impact{Passages: []refs.Ref{}, Claims: []ClaimState{}, Direct: []Use{}, Indirect: []Use{}, Manuscripts: []refs.Ref{}}
	ids, err := r.IDs("passage")
	if err != nil {
		return out, nil, err
	}
	for _, id := range ids {
		list, err := r.versions("passage", id)
		if err != nil {
			return out, nil, err
		}
		for _, o := range list {
			p, err := refs.Read[Passage](o)
			if err != nil {
				return out, nil, err
			}
			s, err := r.Source(p.Source)
			if err != nil {
				return out, nil, err
			}
			if at := p.position(s); slices.ContainsFunc(places, func(q Position) bool { return q.covers(at) }) {
				out.Passages = append(out.Passages, o.Ref)
			}
		}
	}
	if restored {
		return out, nil, nil
	}
	if ids, err = r.IDs("claim"); err != nil {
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
		state, review, err := r.touched(list, out.Passages)
		if err != nil {
			return out, nil, err
		}
		if state.State != Unchanged || state.Hint {
			out.Claims = append(out.Claims, state)
		}
		if review != nil {
			reviews = append(reviews, *review)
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
		if out[i].Claim, err = refs.Read[Claim](o); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// touched judges a claim by its newest adopted version that rests on an
// affected passage, because models may still refer to that one. Without any it
// judges the latest version, which needs no review.
func (r *Reader) touched(list []edition, hit []refs.Ref) (ClaimState, *ReviewLine, error) {
	c, quoted := list[len(list)-1], []refs.Ref{}
	for _, x := range slices.Backward(list) {
		if x.Status != Adopted || !x.cites(hit, "support") {
			continue
		}
		if len(quoted) == 0 {
			c = x
		}
		for _, p := range x.Passages {
			if p.Role == "support" && slices.Contains(hit, p.Ref) && !slices.Contains(quoted, p.Ref) {
				quoted = append(quoted, p.Ref)
			}
		}
	}
	out := ClaimState{Claim: c.ref, State: Unchanged, Hint: c.cites(hit, "background", "against")}
	if !c.cites(hit, "support") {
		return out, nil, nil
	}
	out.State = NeedsReview
	kept, _, err := r.reviewed(c.ref, c.Claim)
	if err != nil {
		return out, nil, err
	}
	for _, p := range c.Passages {
		if p.Role != "support" || slices.Contains(hit, p.Ref) {
			continue
		}
		var why codes
		if err = r.admitPassage(p.Ref, kept, why.add); err != nil {
			return out, nil, err
		}
		if len(why) == 0 {
			out.State = PartlyAffected
		}
	}
	if len(quoted) == 0 {
		return out, nil, nil
	}
	return out, &ReviewLine{Kind: Opened, Target: c.ref, State: out.State, Passages: quoted}, nil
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
