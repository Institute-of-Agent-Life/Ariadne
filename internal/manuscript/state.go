package manuscript

import (
	"errors"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// States of an assertion, in the order in which they are looked for.
const (
	MixedRuns  = "mixed_runs"
	Conflict   = "conflict"
	Refuted    = "refuted"
	OutOfScope = "out_of_scope"
	Supported  = "supported"
	Partial    = "partial"
	// Pending comes seventh.
	Missing = "missing"
)

// vote puts one piece of evidence into at most one group: P and Q are reviewed
// and first-hand, for all or a part of the words, S is second-hand, C is against
// them, and U was not reviewed.
func (e Support) vote() string {
	switch {
	case e.Relation == DoesNotAddress:
		return ""
	case !e.Reviewed:
		return "U"
	case e.Relation == Contradicts:
		return "C"
	case !e.Primary:
		return "S"
	case e.Relation == Supports:
		return "P"
	}
	return "Q"
}

// decide is the only place that gives an assertion its state.
func decide(votes []string, mixed, beyond bool) string {
	has := func(of ...string) bool {
		return slices.ContainsFunc(votes, func(v string) bool { return slices.Contains(of, v) })
	}
	switch {
	case mixed:
		return MixedRuns
	case has("C") && has("P", "Q", "S"):
		return Conflict
	case has("C"):
		return Refuted
	case has("P") && beyond:
		return OutOfScope
	case has("P"):
		return Supported
	case has("Q"):
		return Partial
	case has("S", "U"):
		return Pending
	}
	return Missing
}

// weighed is a piece of evidence with what is known about it now.
type weighed struct {
	Support
	hidden  string   // why nothing of it may be shown
	fallen  []string // why it is no evidence any more
	works   []string // the independent works that it comes from
	early   []refs.Ref
	carries []refs.Ref // everything that stands behind it
}

// verdict is what a list of evidence says about an assertion.
type verdict struct {
	state  string
	beyond []string // the parts of the wording that no evidence covers
	flags  []string
	groups []string // the populations that only a part of the evidence speaks for
	mixed  bool
}

func (d *desk) judge(a Assertion, list []weighed, numbers []ResultLoc) (verdict, error) {
	out, votes := verdict{beyond: []string{}, flags: []string{}, groups: []string{}}, []string{}
	covered := false
	flag := func(f string) {
		if !slices.Contains(out.flags, f) {
			out.flags = append(out.flags, f)
		}
	}
	for _, e := range list {
		v := e.vote()
		votes = append(votes, v)
		switch v {
		case "S":
			flag("secondary")
		case "U":
			flag("unreviewed")
		case "Q":
			if p := e.Shows.Population; p != "" && !slices.Contains(out.groups, p) {
				out.groups = append(out.groups, p)
			}
		case "P":
			more := a.Wording.exceeds(e.Shows)
			if !covered && (len(out.beyond) == 0 || len(more) < len(out.beyond)) {
				out.beyond, covered = more, len(more) == 0
			}
		}
		if len(e.early) > 0 && v != "" {
			flag("preprint")
		}
	}
	var err error
	if out.mixed, err = d.mixes(list, numbers); err != nil {
		return out, err
	}
	out.state = decide(votes, out.mixed, len(out.beyond) > 0)
	if out.state != OutOfScope {
		out.beyond = []string{}
	}
	slices.Sort(out.flags)
	return out, nil
}

// mixes finds a sample size and an estimate that come from different runs.
func (d *desk) mixes(list []weighed, numbers []ResultLoc) (bool, error) {
	sizes, estimates := []string{}, []string{}
	for _, e := range list {
		if e.vote() != "" && e.Locator != nil {
			numbers = append(numbers, e.loc())
		}
	}
	for _, l := range numbers {
		runs, err := d.runsOf(l)
		if err != nil {
			return false, err
		}
		if one(l.field(), "n", "groups") {
			sizes = append(sizes, runs...)
		} else if l.field() != "" {
			estimates = append(estimates, runs...)
		}
	}
	if len(sizes) == 0 || len(estimates) == 0 {
		return false, nil
	}
	strange := func(a, b []string) bool {
		return slices.ContainsFunc(a, func(x string) bool { return !slices.Contains(b, x) })
	}
	return strange(sizes, estimates) || strange(estimates, sizes), nil
}

// runsOf names the runs that a number was computed from.
func (s *Store) runsOf(l ResultLoc) ([]string, error) {
	if l.Ref.Kind != "comparison" {
		return []string{l.Ref.ID}, nil
	}
	x, err := load[Comparison](s.disk(), "comparison", l.Ref)
	if err != nil {
		return nil, err
	}
	t, err := x.table()
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, c := range t.Cells {
		if at := l.Locator.Comparison; at != nil && (at.Table != "cells" || at.Key == c.Cell) && c.Run != "" {
			out = append(out, c.Run)
		}
	}
	return out, nil
}

// Fallen is evidence that does not count any more.
type Fallen struct {
	Ref     refs.Ref `json:"ref"`
	Reasons []string `json:"reasons"`
}

// Narrowed says which words of a sentence have to say less, and why. Remaining
// is what still speaks for the assertion.
type Narrowed struct {
	Claim     refs.Ref   `json:"claim"`
	Assertion string     `json:"assertion"`
	Sentence  refs.Ref   `json:"sentence"` // in the newest version, if it is there unchanged
	Span      Span       `json:"span"`
	Text      string     `json:"text"`
	Reason    string     `json:"reason"`
	Remaining []refs.Ref `json:"remaining"`
}

// Judged is the present state of an assertion. When a part of its evidence may
// not be shown, Restricted says so and there is no state. For evidence of a blinded
// plan nothing else is said.
type Judged struct {
	ID          string     `json:"id"`
	Span        Span       `json:"span"`
	Text        string     `json:"text"`
	Restricted  string     `json:"restricted,omitempty"`
	State       string     `json:"state,omitempty"`
	Before      string     `json:"before,omitempty"` // with the evidence that fell away
	Flags       []string   `json:"flags,omitempty"`
	Beyond      []Word     `json:"beyond,omitempty"`
	Groups      []string   `json:"groups,omitempty"`
	Remaining   []refs.Ref `json:"remaining,omitempty"`
	Fallen      []Fallen   `json:"fallen,omitempty"`
	Independent int        `json:"independent,omitempty"`
	Frozen      []string   `json:"frozen,omitempty"`
	StateSHA256 string     `json:"state_sha256,omitempty"`
}

type Assessed struct {
	Claim      refs.Ref `json:"claim"`
	Anchor     Anchor   `json:"anchor"`
	Places     []Place  `json:"places"` // in the newest version, empty when the sentence is gone
	Assertions []Judged `json:"assertions"`
}

// Tombstone keeps a sentence that was deleted although it held the only finding
// against an assertion.
type Tombstone struct {
	Sentence refs.Ref `json:"sentence"`
	Text     string   `json:"text"`
	Claim    refs.Ref `json:"claim"`
	Assert   string   `json:"assertion"`
}

// Early is a preprint that a paper still cites although the published version is
// in the library.
type Early struct {
	Preprint  refs.Ref   `json:"preprint"`
	Sentences []refs.Ref `json:"sentences"`
}

type Assessment struct {
	Paper      refs.Ref    `json:"paper"`
	Claims     []Assessed  `json:"claims"`
	Narrow     []Narrowed  `json:"narrow"`
	Tombstones []Tombstone `json:"tombstones"`
	Preprints  []Early     `json:"preprints"`
}

const (
	CounterRemoved = "sole_counterevidence_removed"
	PostHoc        = "post_hoc_hypothesis"
	Restricted     = "restricted"
)

// Assess works out what every assertion of a paper still rests on. Lost names
// sources that are to be left out as if they had fallen away.
func (s *Store) Assess(study refs.Study, paper string, lost ...refs.Ref) (*Assessment, error) {
	d, err := s.desk(study, paper)
	if err != nil {
		return nil, err
	}
	return d.assess(lost...)
}

func (d *desk) assess(lost ...refs.Ref) (*Assessment, error) {
	out := &Assessment{Paper: d.paper.Ref, Claims: []Assessed{}, Narrow: []Narrowed{}, Tombstones: []Tombstone{}, Preprints: []Early{}}
	all := []Support{}
	for _, c := range d.claims {
		for _, a := range c.Is.Assertions {
			all = append(all, a.Evidence...)
		}
	}
	known, err := d.weigh(all)
	if err != nil {
		return nil, err
	}
	next := 0
	for _, c := range d.claims {
		x := Assessed{Claim: c.Ref, Anchor: c.Is.Anchor, Assertions: []Judged{}}
		if x.Places, err = d.now(c.Is.Anchor); err != nil {
			return nil, err
		}
		for _, a := range c.Is.Assertions {
			list := known[next : next+len(a.Evidence)]
			next += len(a.Evidence)
			j, err := d.assertion(c, a, list, lost, out)
			if err != nil {
				return nil, err
			}
			x.Assertions = append(x.Assertions, j)
		}
		out.Claims = append(out.Claims, x)
	}
	return out, nil
}

func (d *desk) assertion(c kept[Claim], a Assertion, list []weighed, lost []refs.Ref, all *Assessment) (Judged, error) {
	j := Judged{ID: a.ID, Span: a.Span, Text: a.Text}
	bound, state, err := d.boundIn(c.Is.Anchor, a.Span)
	if err != nil {
		return j, err
	}
	if a.Hypothesis != nil && state != Protected {
		if hides, err := d.gate(Fragment, *a.Hypothesis); err != nil {
			return j, err
		} else if hides != open {
			state = hides
		}
	}
	if state == Protected || slices.ContainsFunc(list, func(e weighed) bool { return e.hidden == Protected }) {
		j.Restricted = protectedText
		return j, nil
	}
	before, live, counter, gone := []weighed{}, []weighed{}, 0, []weighed{}
	for _, e := range list {
		if e.hidden != open {
			j.Restricted = revokedText
			continue
		}
		before = append(before, e)
		if slices.ContainsFunc(e.carries, func(r refs.Ref) bool { return slices.Contains(lost, r) }) {
			e.fallen = append(slices.Clone(e.fallen), "lost")
		}
		if len(e.fallen) > 0 {
			j.Fallen = append(j.Fallen, Fallen{e.Ref, e.fallen})
			continue
		}
		live = append(live, e)
		if e.vote() != "C" {
			continue
		}
		if deleted, err := d.deleted(e.Ref); err != nil {
			return j, err
		} else if deleted {
			gone = append(gone, e)
		} else {
			counter++
		}
	}
	if state == Revoked {
		j.Restricted = revokedText
	}
	if j.Restricted != "" {
		// What may not be shown could speak against the words. A state without it
		// would claim more than the evidence.
		for _, e := range live {
			j.Remaining = append(j.Remaining, e.Ref)
		}
		if sentence, at, ok := d.stands(c.Is.Anchor, a.Span); ok {
			all.Narrow = append(all.Narrow, Narrowed{c.Ref, a.ID, sentence, at, a.Text, Restricted, append([]refs.Ref{}, j.Remaining...)})
		}
		j.Fallen = nil
		return j, nil
	}
	was, err := d.judge(a, before, bound)
	if err != nil {
		return j, err
	}
	now, err := d.judge(a, live, bound)
	if err != nil {
		return j, err
	}
	j.State, j.Flags, j.Groups, j.Remaining = now.state, now.flags, now.groups, []refs.Ref{}
	works := []string{}
	for _, e := range live {
		j.Remaining = append(j.Remaining, e.Ref)
		if v := e.vote(); v != "P" && v != "Q" && v != "S" {
			continue
		}
		for _, w := range e.works {
			if !slices.Contains(works, w) {
				works = append(works, w)
			}
		}
		for _, p := range e.early {
			if sentence, _, ok := d.stands(c.Is.Anchor, a.Span); ok {
				all.reuse(p, sentence)
			}
		}
	}
	j.Independent = len(works)
	for _, part := range now.beyond {
		at, ok := a.Marks[part]
		if !ok {
			at = a.Span
		}
		j.Beyond = append(j.Beyond, Word{part, at, cut(d.sentenceOf(c.Is.Anchor), at)})
	}
	if one(j.State, MixedRuns, Conflict, Pending) {
		j.Frozen = append(j.Frozen, j.State)
	}
	if len(gone) > 0 && counter == 0 {
		j.Frozen = append(j.Frozen, CounterRemoved)
		for _, e := range gone {
			o, err := d.disk().Resolve(e.Ref)
			if err != nil {
				return j, err
			}
			text, err := refs.Read[string](o)
			if err != nil {
				return j, err
			}
			all.Tombstones = append(all.Tombstones, Tombstone{e.Ref, text, c.Ref, a.ID})
		}
	}
	if a.Role == Confirmatory {
		if role, err := d.role(*a.Hypothesis); err != nil && !errors.Is(err, refs.ErrNotFound) {
			return j, err
		} else if role != Confirmatory {
			j.Frozen = append(j.Frozen, PostHoc)
		}
	}
	reason := ""
	if j.Before = was.state; j.Before != j.State && j.State != Supported {
		if reason = j.State; j.State == Partial && len(j.Groups) > 0 {
			reason = j.Groups[0]
		}
	}
	if sentence, at, ok := d.stands(c.Is.Anchor, a.Span); ok && reason != "" {
		all.Narrow = append(all.Narrow, Narrowed{c.Ref, a.ID, sentence, at, a.Text, reason, j.Remaining})
	}
	if j.StateSHA256, err = refs.Digest([]any{a.ID, a.Text, j.State, j.Flags, j.Frozen, j.Remaining, j.Fallen}); err != nil {
		return j, err
	}
	if slices.ContainsFunc(c.Is.Thaws, func(t Thaw) bool { return t.Assertion == a.ID && t.StateSHA256 == j.StateSHA256 }) {
		j.Frozen = nil
	}
	return j, nil
}

func (d *desk) sentenceOf(a Anchor) string {
	if t := d.texts[a.Document]; t != nil {
		return t.said(a.Sentence)
	}
	return ""
}

// stands names the sentence of an anchor and a range in it: in the newest version
// if the sentence is there unchanged, and else as it was. A deleted sentence has
// nothing left to change.
func (d *desk) stands(a Anchor, at Span) (refs.Ref, Span, bool) {
	places, err := d.now(a)
	if err != nil || len(places) == 0 {
		return refs.Ref{}, at, false
	}
	if p := places[0]; p.State == Confirmed {
		t := d.texts[d.head(a.Document)]
		return t.ofSentence(p.Sentence), carried(d.sentenceOf(a), t.said(p.Sentence), at), true
	}
	return d.texts[a.Document].ofSentence(a.Sentence), at, true
}

func (x *Assessment) reuse(preprint, sentence refs.Ref) {
	i := slices.IndexFunc(x.Preprints, func(e Early) bool { return e.Preprint == preprint })
	if i < 0 {
		i = len(x.Preprints)
		x.Preprints = append(x.Preprints, Early{preprint, []refs.Ref{}})
	}
	if e := &x.Preprints[i]; !slices.Contains(e.Sentences, sentence) {
		e.Sentences = append(e.Sentences, sentence)
	}
}

// deleted says whether a sentence of this paper is gone from the newest version.
// One that came back word for word is not, and neither is one whose deletion the
// researcher gave a reason for.
func (d *desk) deleted(ref refs.Ref) (bool, error) {
	if ref.Kind != "sentence" || ref.Study != d.study {
		return false, nil
	}
	document, id, _ := cutSentence(ref)
	from, ok := d.version(document)
	if !ok {
		return false, nil
	}
	t, err := d.text(from)
	if err != nil {
		return false, err
	}
	text := t.said(id)
	places, err := d.now(Anchor{Document: from, Sentence: id, Span: Span{0, len([]rune(text))}, Text: text})
	if err != nil || len(places) > 0 {
		return false, err
	}
	for _, n := range d.notes {
		if slices.ContainsFunc(n.Is.Deletions, func(x Deletion) bool { return x.Sentence == ref }) {
			return false, nil
		}
	}
	last, err := d.text(d.head(from))
	if err != nil {
		return false, err
	}
	for _, x := range last.at {
		if norm(x.text) == norm(text) {
			return false, nil
		}
	}
	return true, nil
}

// boundIn lists the results that numbers inside a range are bound to.
func (d *desk) boundIn(a Anchor, at Span) ([]ResultLoc, string, error) {
	out, state := []ResultLoc{}, open
	places, err := d.now(a)
	if err != nil {
		return nil, "", err
	}
	for _, n := range d.notes {
		for _, b := range n.Is.Numbers {
			stands := []Place{{b.Anchor.Sentence, b.Anchor.Span, "", Confirmed}}
			if b.Anchor.Document != a.Document {
				if stands, err = d.follow(b.Anchor, a.Document); err != nil {
					return nil, "", err
				}
			}
			same := slices.ContainsFunc(stands, func(p Place) bool { return p.Sentence == a.Sentence && inside(p.Span, at) })
			if !same && b.Anchor.Document.ID == a.Document.ID && b.Anchor.Document.Version > a.Document.Version && len(places) > 0 {
				// The number was bound in a later version of the same sentence.
				now, err := d.now(b.Anchor)
				if err != nil {
					return nil, "", err
				}
				for _, p := range places {
					in := carried(d.sentenceOf(a), d.texts[d.head(a.Document)].said(p.Sentence), at)
					same = same || p.State == Confirmed && slices.ContainsFunc(now, func(q Place) bool { return q.Sentence == p.Sentence && inside(q.Span, in) })
				}
			}
			if !same {
				continue
			}
			hides, err := d.gate(Derived, b.Value.refs()...)
			if err != nil {
				return nil, "", err
			}
			if hides == open {
				out = append(out, b.Value.places()...)
			} else if state != Protected {
				state = hides
			}
		}
	}
	return out, state, nil
}

// weigh finds out about all evidence at once, so that the library of a study is
// read one time. No lock of a paper is held here.
func (d *desk) weigh(all []Support) ([]weighed, error) {
	out := make([]weighed, len(all))
	studies := []refs.Study{}
	for i, e := range all {
		out[i].Support = e
		var err error
		if out[i].hidden, err = d.gate(Derived, e.Ref); err != nil {
			return nil, err
		}
		if out[i].hidden != open {
			continue
		}
		if out[i].carries, err = d.closure(e.Ref); err != nil {
			return nil, err
		}
		if one(e.Ref.Kind, "claim", "passage") {
			if !slices.Contains(studies, e.Ref.Study) {
				studies = append(studies, e.Ref.Study)
			}
			continue
		}
		if out[i].fallen, err = d.falls(e); err != nil {
			return nil, err
		}
	}
	for _, study := range studies {
		if d.Library == nil {
			return nil, ErrNotWired
		}
		if err := d.Library.Read(study, func(r *library.Reader) error {
			works, err := r.Works()
			if err != nil {
				return err
			}
			for i := range out {
				if e := &out[i]; e.hidden == open && e.Ref.Study == study && one(e.Ref.Kind, "claim", "passage") {
					if err := e.read(r, works); err != nil {
						return err
					}
				}
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// closure lists a source with everything behind it.
func (s *Store) closure(ref refs.Ref) ([]refs.Ref, error) {
	out := []refs.Ref{ref}
	for i := 0; i < len(out); i++ {
		more, err := s.behind(out[i])
		if err != nil {
			return nil, err
		}
		for _, r := range more {
			if !slices.Contains(out, r) {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

// falls says why a result is no evidence now.
func (d *desk) falls(e Support) ([]string, error) {
	runs := []refs.Ref{}
	switch e.Ref.Kind {
	case "run":
		runs = append(runs, e.Ref)
	case "comparison":
		x, err := load[Comparison](d.disk(), "comparison", e.Ref)
		if err != nil {
			return nil, err
		}
		runs = x.Request.runs()
	}
	for _, r := range runs {
		if _, err := d.result(r); errors.Is(err, ErrNotWired) {
			return nil, err
		} else if err != nil {
			return []string{"run_unusable"}, nil
		}
	}
	if e.Locator != nil && (e.Locator.Output == nil || e.Locator.Output.Column != "") {
		q, err := d.value(e.loc())
		if errors.Is(err, ErrNotWired) {
			return nil, err
		} else if err != nil {
			return []string{"result_unusable"}, nil
		}
		if q.rat == nil {
			return []string{"no_value:" + q.Reason}, nil
		}
	}
	return nil, nil
}

// read asks the library about a claim or a passage.
func (e *weighed) read(r *library.Reader, works library.Works) error {
	use := map[string]string{Supports: "support", PartlySupports: "support", Contradicts: "against", DoesNotAddress: "background"}[e.Relation]
	v, err := r.Admissible(e.Ref, use, e.Parts)
	if err != nil {
		return err
	}
	if !v.OK {
		e.fallen = v.Reasons
	}
	passages := []refs.Ref{e.Ref}
	if e.Ref.Kind == "claim" {
		c, err := r.Claim(e.Ref)
		if err != nil {
			return err
		}
		passages = nil
		for _, i := range e.Parts.Passages {
			passages = append(passages, c.Passages[i].Ref)
		}
		// Nobody can show more by a claim than the claim itself says.
		if e.Shows.Strength == "" {
			e.Shows.Strength = "causal"
		}
		e.Shows.Strength = strengths[min(slices.Index(strengths, e.Shows.Strength), max(2, slices.Index(strengths, c.Relation)))]
	}
	for _, p := range passages {
		x, err := r.Passage(p)
		if err != nil {
			return err
		}
		if w := x.Source.Study.Dir() + "/" + works.Work[x.Source.ID]; !slices.Contains(e.works, w) {
			e.works = append(e.works, w)
		}
		o, err := r.Latest("source", x.Source.ID)
		if err != nil {
			return err
		}
		last, err := refs.Read[library.Source](o)
		if err != nil {
			return err
		}
		if last.Edition == "preprint" && slices.ContainsFunc(last.Relations, func(l library.Relation) bool { return one(l.Kind, "preprint_of", "published_as") }) {
			e.early = append(e.early, x.Source)
		}
	}
	return nil
}
