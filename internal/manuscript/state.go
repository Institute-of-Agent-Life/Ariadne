package manuscript

import (
	"errors"
	"slices"
	"strings"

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
	told    int        // how often the library said something about its sources, and those behind it
	under   []refs.Ref // the sentences that it leads to, with itself
}

// backs says whether the evidence speaks for the words, or for a part of them.
func (e weighed) backs() bool { return one(e.vote(), "P", "Q", "S") }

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
	slices.Sort(out.flags)
	return out, nil
}

// mixes finds a sample size and an estimate that come from different runs. An
// error or an interval is neither.
func (d *desk) mixes(list []weighed, numbers []ResultLoc) (bool, error) {
	sizes, estimates := []refs.Ref{}, []refs.Ref{}
	for _, e := range list {
		if e.vote() != "" && e.Locator != nil {
			numbers = append(slices.Clip(numbers), e.loc())
		}
	}
	for _, l := range numbers {
		runs, err := d.runsOf(l)
		if err != nil {
			return false, err
		}
		if one(l.field(), "n", "groups") {
			sizes = append(sizes, runs...)
		} else if one(l.field(), "estimate", "delta") {
			estimates = append(estimates, runs...)
		}
	}
	if len(sizes) == 0 || len(estimates) == 0 {
		return false, nil
	}
	strange := func(a, b []refs.Ref) bool {
		return slices.ContainsFunc(a, func(x refs.Ref) bool { return !slices.Contains(b, x) })
	}
	return strange(sizes, estimates) || strange(estimates, sizes), nil
}

// runsOf names the runs that a number was computed from: of a step the two that
// it goes between, and of the total the first and the last.
func (s *Store) runsOf(l ResultLoc) ([]refs.Ref, error) {
	at := l.Locator.Comparison
	if at == nil {
		return []refs.Ref{l.Ref}, nil
	}
	x, err := load[Comparison](s.disk(), "comparison", l.Ref)
	if err != nil {
		return nil, err
	}
	step, _, _ := strings.Cut(at.Key, ":")
	from, to, _ := strings.Cut(step, ">")
	if at.Table == "total" {
		from, to = "A", "C"
	}
	out := []refs.Ref{}
	for _, name := range []string{from, to} {
		if r := x.Request.cell(name); r != nil {
			out = append(out, *r)
		}
	}
	return out, nil
}

// valid leaves out the results that are no numbers any more.
func (d *desk) valid(numbers []ResultLoc) ([]ResultLoc, error) {
	out := []ResultLoc{}
	for _, l := range numbers {
		q, err := d.value(l)
		if errors.Is(err, ErrNotWired) {
			return nil, err
		}
		if err == nil && q.rat != nil {
			out = append(out, l)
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
	Sentence  refs.Ref   `json:"sentence"` // in the newest version
	Span      Span       `json:"span"`
	Text      string     `json:"text"`
	State     string     `json:"state"` // pending when the sentence changed since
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

	places []Place // of its own words
	backed []refs.Ref
}

type Assessed struct {
	Claim      refs.Ref `json:"claim"`
	Anchor     Anchor   `json:"anchor"`
	Places     []Place  `json:"places"`     // in the newest version, empty when the sentence is gone
	Assertions []Judged `json:"assertions"` // one without a name if the claim itself may not be shown

	document refs.Ref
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
	d.memory.lost = lost
	return d.assess()
}

func (d *desk) assess() (*Assessment, error) {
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
		first, gone := len(out.Narrow), len(out.Tombstones)
		x := Assessed{Claim: c.Ref, Anchor: c.Is.Anchor, Places: []Place{}, Assertions: []Judged{}, document: c.Is.Anchor.Document}
		own, err := d.itself(c.Ref)
		if err != nil {
			return nil, err
		}
		state, err := d.closed(c.Is.Anchor.Document)
		if err != nil {
			return nil, err
		}
		if state = worse(own, state); state != open {
			x.Claim.SHA256, x.Anchor = "", Anchor{}
			for _, a := range c.Is.Assertions {
				next += len(a.Evidence)
				x.Assertions = append(x.Assertions, Judged{ID: a.ID, Restricted: hidden(state)})
			}
			if own != open {
				places, err := d.now(c.Is.Anchor)
				if err != nil {
					return nil, err
				}
				x.Assertions = []Judged{{Restricted: hidden(state), places: places}}
			}
			out.Claims = append(out.Claims, x)
			continue
		}
		if x.Places, err = d.now(c.Is.Anchor); err != nil {
			return nil, err
		}
		for _, a := range c.Is.Assertions {
			list := known[next : next+len(a.Evidence)]
			next += len(a.Evidence)
			j, err := d.assertion(c, a, list, out)
			if err != nil {
				return nil, err
			}
			x.Assertions = append(x.Assertions, j)
			if j.Restricted != "" {
				x.Claim.SHA256 = "" // of a text that names what is hidden
			}
		}
		for i := first; i < len(out.Narrow); i++ {
			out.Narrow[i].Claim = x.Claim
		}
		for i := gone; i < len(out.Tombstones); i++ {
			out.Tombstones[i].Claim = x.Claim
		}
		out.Claims = append(out.Claims, x)
	}
	return out, nil
}

func (d *desk) assertion(c kept[Claim], a Assertion, list []weighed, all *Assessment) (Judged, error) {
	j := Judged{ID: a.ID, Span: a.Span, Text: a.Text}
	at := c.Is.at(a)
	var err error
	if j.places, err = d.now(at); err != nil {
		return j, err
	}
	bound, state, err := d.boundIn(at, j.places)
	if err != nil {
		return j, err
	}
	// Of several assertions nobody says which one the result of the claim is for.
	if c.Is.Result != nil && len(c.Is.Assertions) == 1 {
		bound = append(bound, *c.Is.Result)
	}
	history, more, err := d.premises(c.Is, a)
	if err != nil {
		return j, err
	}
	state = worse(state, more)
	for _, e := range list {
		state = worse(state, e.hidden)
	}
	if state == Protected {
		j.Restricted = protectedText
		return j, nil
	}
	before, live, counter, gone := []weighed{}, []weighed{}, 0, []weighed{}
	for _, e := range list {
		if e.hidden != open {
			continue
		}
		before = append(before, e)
		// That a finding was deleted waits for the researcher, whatever becomes of the
		// finding itself.
		deleted := false
		if e.vote() == "C" {
			if deleted, err = d.deleted(e.Ref); err != nil {
				return j, err
			} else if deleted {
				gone = append(gone, e)
			}
		}
		if len(e.fallen) > 0 {
			j.Fallen = append(j.Fallen, Fallen{e.Ref, e.fallen})
			continue
		}
		live = append(live, e)
		if e.backs() {
			j.backed = append(j.backed, e.Ref)
		}
		if e.vote() == "C" && !deleted {
			counter++
		}
	}
	if state == Revoked {
		j.Restricted = revokedText
		// What may not be shown could speak against the words. A state without it
		// would claim more than the evidence.
		for _, e := range live {
			j.Remaining = append(j.Remaining, e.Ref)
		}
		j.Fallen = nil
		return j, d.narrow(all, c, a, j, Restricted, a.Span)
	}
	was, err := d.judge(a, before, bound)
	if err != nil {
		return j, err
	}
	numbers, err := d.valid(bound)
	if err != nil {
		return j, err
	}
	now, err := d.judge(a, live, numbers)
	if err != nil {
		return j, err
	}
	j.State, j.Flags, j.Groups, j.Remaining = now.state, now.flags, now.groups, []refs.Ref{}
	works := []string{}
	for _, e := range live {
		j.Remaining = append(j.Remaining, e.Ref)
		if !e.backs() {
			continue
		}
		for _, w := range e.works {
			if !slices.Contains(works, w) {
				works = append(works, w)
			}
		}
		for _, p := range e.early {
			for _, x := range j.places {
				all.reuse(p, d.texts[d.head(at.Document)].ofSentence(x.Sentence))
			}
		}
	}
	j.Independent = len(works)
	for _, part := range now.beyond {
		s := a.words(part)
		j.Beyond = append(j.Beyond, Word{part, s, cut(d.sentenceOf(at), s)})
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
		if role, err := history.role(*a.Hypothesis); err != nil && !errors.Is(err, refs.ErrNotFound) {
			return j, err
		} else if role != Confirmatory {
			j.Frozen = append(j.Frozen, PostHoc)
		}
	}
	j.Before = was.state
	if reason, spans := a.less(was, now, before, live); reason != "" {
		if err = d.narrow(all, c, a, j, reason, spans...); err != nil {
			return j, err
		}
	}
	if len(j.Frozen) == 0 {
		return j, nil
	}
	if j.StateSHA256, err = d.seenAs(c, a, j, list, bound); err != nil {
		return j, err
	}
	if slices.ContainsFunc(c.Is.Thaws, func(t Thaw) bool { return t.Assertion == a.ID && t.StateSHA256 == j.StateSHA256 }) {
		if j.Frozen = slices.DeleteFunc(j.Frozen, func(f string) bool { return f != PostHoc }); len(j.Frozen) == 0 {
			j.Frozen = nil
		}
	}
	return j, nil
}

// words are those that carry a part of the wording.
func (a Assertion) words(part string) Span {
	if at, ok := a.Marks[part]; ok {
		return at
	}
	return a.Span
}

// less says why an assertion has to say less than it could with all its evidence,
// and in which words. A part of the wording that nothing shows any more is named
// by the words that carry it.
func (a Assertion) less(was, now verdict, before, live []weighed) (string, []Span) {
	reason, parts := now.state, []string{}
	switch now.state {
	case Supported:
		return "", nil
	case OutOfScope:
		for _, part := range now.beyond {
			if !slices.Contains(was.beyond, part) {
				parts = append(parts, part)
			}
		}
	case Partial:
		if len(now.groups) > 0 {
			reason = now.groups[0]
		}
		says := a.Wording.parts()
		for _, part := range unshown(before, live) {
			if one(part, "population", "window") || says[part] != "" && says[part] != other {
				parts = append(parts, part)
			}
		}
	}
	if was.state == now.state && len(parts) == 0 {
		return "", nil
	}
	out := []Span{}
	for _, part := range parts {
		if s := a.words(part); s == a.Span {
			return reason, []Span{s}
		} else if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		out = append(out, a.Span)
	}
	return reason, out
}

// unshown lists the parts of a wording for which the first-hand evidence showed
// something that it shows no more.
func unshown(before, live []weighed) []string {
	shows := func(list []weighed) map[string][]string {
		out := map[string][]string{}
		for _, e := range list {
			if one(e.vote(), "P", "Q") {
				for part, says := range e.Shows.parts() {
					out[part] = append(out[part], norm(says))
				}
			}
		}
		return out
	}
	was, is, out := shows(before), shows(live), []string{}
	for _, part := range sortedKeys(was) {
		if slices.ContainsFunc(was[part], func(x string) bool { return !slices.Contains(is[part], x) }) {
			out = append(out, part)
		}
	}
	return out
}

// narrow names some words of an assertion at every place where they stand now.
func (d *desk) narrow(all *Assessment, c kept[Claim], a Assertion, j Judged, reason string, spans ...Span) error {
	for _, s := range spans {
		at := c.Is.at(a)
		at.Span, at.Text = s, cut(d.sentenceOf(at), s)
		places, err := d.now(at)
		if err != nil {
			return err
		}
		for _, p := range places {
			all.Narrow = append(all.Narrow, Narrowed{c.Ref, a.ID, d.texts[d.head(at.Document)].ofSentence(p.Sentence), p.Span, p.Text, p.State, reason, list(j.backed)})
		}
	}
	return nil
}

// seenAs is the digest of all that a decision on an assertion was made on. It
// also holds what only grows, so that a state which comes back is another one.
func (d *desk) seenAs(c kept[Claim], a Assertion, j Judged, evidence []weighed, bound []ResultLoc) (string, error) {
	turns, err := d.marked(c.Is.at(a), a.Evidence)
	if err != nil {
		return "", err
	}
	was, err := d.wrote(c, a.ID)
	if err != nil {
		return "", err
	}
	told, cited := []int{}, []any{was}
	for _, e := range evidence {
		told = append(told, e.told)
		for _, ref := range e.under {
			past, err := d.became(ref)
			if err != nil {
				return "", err
			}
			cited = append(cited, past)
		}
	}
	return refs.Digest([]any{a, c.Is.Anchor, c.Is.Result, stands(j.places), j.State, j.Flags, j.Frozen, j.Beyond, j.Groups, j.Remaining, j.Fallen, bound, turns, told, cited})
}

type stand struct{ Sentence, State string }

func stands(list []Place) []stand {
	out := []stand{}
	for _, p := range list {
		out = append(out, stand{p.Sentence, p.State})
	}
	return out
}

// became tells where a sentence that is cited stands, and in which versions
// anything changed that it is judged by.
func (d *desk) became(sentence refs.Ref) ([]any, error) {
	d, err := d.of(sentence)
	if err != nil {
		return nil, err
	}
	at, ok, err := d.whole(sentence)
	if err != nil || !ok {
		return nil, err
	}
	places, turns, err := d.presence(at)
	if err != nil {
		return nil, err
	}
	out, all := []any{sentence, stands(places), turns}, []Support{}
	for _, c := range d.claims {
		for _, a := range c.Is.Assertions {
			if here, err := d.meet(c.Is.at(a), at); err != nil {
				return nil, err
			} else if here == "" {
				continue
			}
			was, err := d.wrote(c, a.ID)
			if err != nil {
				return nil, err
			}
			out, all = append(out, was), append(all, a.Evidence...)
		}
	}
	marks, err := d.marked(at, all)
	return append(out, marks), err
}

// wrote lists the versions in which an assertion, its place or the result of its
// claim changed, and tells nothing of what stood there. What was decided on it since
// is no such change.
func (d *desk) wrote(c kept[Claim], assertion string) ([]int, error) {
	out, last, ref := []int{}, "", c.Ref
	for ref.Version = 1; ref.Version <= c.Ref.Version; ref.Version++ {
		b, err := d.disk().read(ref)
		if err != nil {
			return nil, err
		}
		x, err := refs.Read[Claim](refs.Object{Ref: ref, Content: b})
		if err != nil {
			return nil, err
		}
		now, err := refs.Digest([]any{x.Anchor, x.Result, x.assertion(assertion)})
		if err != nil {
			return nil, err
		}
		if now != last {
			out, last = append(out, ref.Version), now
		}
	}
	return out, nil
}

// marked lists the versions in which the marks on some words changed: the numbers
// bound in them, and the reasons for deleting their evidence.
func (d *desk) marked(at Anchor, evidence []Support) ([]refs.Ref, error) {
	out := []refs.Ref{}
	for _, id := range sortedKeys(d.notes) {
		ref := d.notes[id].Ref
		if state, err := d.shown(Derived, ref); err != nil {
			return nil, err
		} else if state != open {
			continue
		}
		last, err := refs.Digest([]any{[]Binding{}, []Deletion{}})
		for ref.Version = 1; err == nil && ref.Version <= d.notes[id].Ref.Version; ref.Version++ {
			b, e := d.disk().read(ref)
			if e != nil {
				return nil, e
			}
			x, e := refs.Read[Notes](refs.Object{Ref: ref, Content: b})
			if e != nil {
				return nil, e
			}
			numbers, deletions := []Binding{}, []Deletion{}
			for _, n := range x.Numbers {
				here, e := d.meet(n.Anchor, at)
				if e != nil {
					return nil, e
				}
				if here != "" {
					numbers = append(numbers, n)
				}
			}
			for _, x := range x.Deletions {
				if slices.ContainsFunc(evidence, func(e Support) bool { return e.Ref == x.Sentence }) {
					deletions = append(deletions, x)
				}
			}
			now, e := refs.Digest([]any{numbers, deletions})
			if err = e; now != last {
				out, last = append(out, refs.Ref{ID: ref.ID, Version: ref.Version}), now
			}
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// premises asks about what an assertion names beside its evidence: the result of
// its claim and its hypothesis, with the past of one that is confirmatory.
func (d *desk) premises(c Claim, a Assertion) (Past, string, error) {
	past, state, err := Past{}, open, error(nil)
	if a.Role == Confirmatory {
		if past, state, err = d.history(*a.Hypothesis); errors.Is(err, refs.ErrNotFound) {
			err = nil
		}
	} else if a.Hypothesis != nil {
		state, err = d.hides(*a.Hypothesis)
	}
	if err != nil || c.Result == nil {
		return past, state, err
	}
	more, err := d.hides(c.Result.Ref)
	return past, worse(state, more), err
}

func (d *desk) sentenceOf(a Anchor) string {
	if t := d.texts[a.Document]; t != nil {
		return t.said(a.Sentence)
	}
	return ""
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
// One that was put back is not, and neither is one whose deletion the researcher
// gave a reason for.
func (d *desk) deleted(ref refs.Ref) (bool, error) {
	if ref.Kind != "sentence" || ref.Study != d.study {
		return false, nil
	}
	at, ok, err := d.whole(ref)
	if err != nil || !ok {
		return false, err
	}
	places, _, err := d.presence(at)
	if err != nil || len(places) > 0 {
		return false, err
	}
	for _, n := range d.notes {
		if !slices.ContainsFunc(n.Is.Deletions, func(x Deletion) bool { return x.Sentence == ref }) {
			continue
		}
		if state, err := d.shown(Derived, n.Ref); err != nil || state == open {
			return false, err
		}
	}
	return true, nil
}

// presence finds where a sentence stands now, and the versions in which it came or
// went. It is back when somebody adds the same words after it was deleted. The
// same words that stood beside it all the time are another sentence.
func (d *desk) presence(a Anchor) ([]Place, []int, error) {
	chain, err := d.chain(d.head(a.Document))
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(chain, func(t *text) bool { return t.ref == a.Document })
	if i < 0 {
		return []Place{}, nil, nil
	}
	places, turns := []Place{{Sentence: a.Sentence, Span: a.Span, Text: a.Text, State: Confirmed}}, []int{}
	for i++; i < len(chain); i++ {
		t, next := chain[i], []Place{}
		for _, p := range places {
			next = append(next, p.step(chain[i-1], t)...)
		}
		if len(places) == 0 {
			for _, id := range t.Alignment.Added {
				if norm(t.said(id)) == norm(a.Text) {
					w := t.whole(id)
					next = append(next, Place{Sentence: id, Span: w.Span, Text: w.Text, State: Confirmed})
				}
			}
		}
		if (len(next) == 0) != (len(places) == 0) {
			turns = append(turns, t.ref.Version)
		}
		places = next
	}
	return places, turns, nil
}

// boundIn lists the results that numbers inside some words are bound to, where
// both stand now. What waits to be confirmed again counts for nothing, but it can
// still hide what is behind it.
func (d *desk) boundIn(a Anchor, places []Place) ([]ResultLoc, string, error) {
	out, state := []ResultLoc{}, open
	for _, id := range sortedKeys(d.notes) {
		for _, b := range d.notes[id].Is.Numbers {
			if b.Anchor.Document.ID != a.Document.ID {
				continue
			}
			stands, err := d.now(b.Anchor)
			if err != nil {
				return nil, "", err
			}
			here := together(places, stands)
			if here == "" {
				continue
			}
			hides, err := d.hides(b.Value.refs()...)
			if err != nil {
				return nil, "", err
			}
			if state = worse(state, hides); hides == open && here == Confirmed {
				out = append(out, b.Value.places()...)
			}
		}
	}
	return out, state, nil
}

// of gives the desk of the paper that a sentence stands in.
func (d *desk) of(sentence refs.Ref) (*desk, error) {
	paper, _, _ := strings.Cut(sentence.ID, "/")
	if sentence.Study == d.study && paper == d.id {
		return d, nil
	}
	return d.Store.paper(sentence.Study, paper)
}

// footing is what a sentence of a paper rests on: the evidence of each of its
// assertions, and the results that are named for its words.
type footing struct {
	parts   [][]Support
	results []ResultLoc
}

func (d *desk) footing(sentence refs.Ref) (f footing, err error) {
	if d, err = d.of(sentence); err != nil {
		return f, err
	}
	at, ok, err := d.whole(sentence)
	if err != nil || !ok {
		return f, err
	}
	add := func(a Anchor, l ...ResultLoc) {
		here, e := d.meet(a, at)
		if err = errors.Join(err, e); here != "" {
			f.results = append(f.results, l...)
		}
	}
	for _, c := range d.claims {
		if c.Is.Result != nil {
			add(c.Is.Anchor, *c.Is.Result)
		}
		for _, a := range c.Is.Assertions {
			here, e := d.meet(c.Is.at(a), at)
			err = errors.Join(err, e)
			list := slices.DeleteFunc(slices.Clone(a.Evidence), func(e Support) bool { return e.vote() == "" })
			if here != "" && len(list) > 0 {
				f.parts = append(f.parts, list)
			}
		}
	}
	for _, id := range sortedKeys(d.notes) {
		for _, b := range d.notes[id].Is.Numbers {
			add(b.Anchor, b.Value.places()...)
		}
	}
	return f, err
}

// beneath lists some evidence with all that stands behind the sentences in it, each
// sentence one time.
func (d *desk) beneath(all []Support) ([]Support, map[refs.Ref]footing, error) {
	flat, of := slices.Clone(all), map[refs.Ref]footing{}
	for i := 0; i < len(flat); i++ {
		ref := flat[i].Ref
		if _, done := of[ref]; done || ref.Kind != "sentence" {
			continue
		}
		f, err := d.footing(ref)
		if err != nil {
			return nil, nil, err
		}
		of[ref] = f
		for _, p := range f.parts {
			flat = append(flat, p...)
		}
	}
	return flat, of, nil
}

// weigh finds out about all evidence at once. A sentence is none when one of its
// assertions lost everything that it rested on, over however many other sentences,
// or when nothing but such sentences was ever behind it.
func (d *desk) weigh(all []Support) ([]weighed, error) {
	flat, of, err := d.beneath(all)
	if err != nil {
		return nil, err
	}
	out, err := d.each(flat)
	if err != nil {
		return nil, err
	}
	usable, at, next := map[refs.Ref]bool{}, map[refs.Ref]int{}, len(all)
	order := []refs.Ref{}
	for _, e := range flat {
		f, ok := of[e.Ref]
		if _, done := at[e.Ref]; !ok || done {
			continue
		}
		at[e.Ref], order = next, append(order, e.Ref)
		for _, p := range f.parts {
			next += len(p)
		}
		left, err := d.valid(f.results)
		if err != nil {
			return nil, err
		}
		usable[e.Ref] = len(left) == len(f.results)
	}
	had, has := map[refs.Ref][]bool{}, map[refs.Ref][]bool{}
	stood := func(ref refs.Ref) bool { return len(of[ref].parts) == 0 || slices.Contains(had[ref], true) }
	stands := func(ref refs.Ref) bool {
		if len(of[ref].parts) == 0 {
			return usable[ref]
		}
		for i, x := range had[ref] {
			if x && !has[ref][i] {
				return false
			}
		}
		return stood(ref)
	}
	grow := func(state map[refs.Ref][]bool, holds func(weighed) bool) {
		for _, ref := range order {
			state[ref] = make([]bool, len(of[ref].parts))
		}
		for more := true; more; {
			more = false
			for _, ref := range order {
				from := at[ref]
				for i, p := range of[ref].parts {
					if to := from + len(p); !state[ref][i] && slices.ContainsFunc(out[from:to], holds) {
						state[ref][i], more = true, true
					}
					from += len(p)
				}
			}
		}
	}
	grow(had, func(e weighed) bool { return e.Ref.Kind != "sentence" || stood(e.Ref) })
	grow(has, func(e weighed) bool { return len(e.fallen) == 0 && (e.Ref.Kind != "sentence" || stands(e.Ref)) })
	for i := range all {
		e := &out[i]
		if e.Ref.Kind != "sentence" {
			continue
		}
		e.under = []refs.Ref{e.Ref}
		for k := 0; k < len(e.under); k++ {
			from := at[e.under[k]]
			for _, p := range of[e.under[k]].parts {
				for _, x := range out[from : from+len(p)] {
					if e.told += x.told; x.Ref.Kind == "sentence" && !slices.Contains(e.under, x.Ref) {
						e.under = append(e.under, x.Ref)
					}
				}
				from += len(p)
			}
		}
	}
	for i, e := range out[:len(all)] {
		if e.Ref.Kind == "sentence" && e.hidden == open && len(e.fallen) == 0 && !stands(e.Ref) {
			out[i].fallen = []string{"basis_lost"}
		}
	}
	return out[:len(all)], nil
}

// each looks at every piece of evidence by itself, so that the library of a study
// is read one time. No lock of a paper is held here.
func (d *desk) each(all []Support) ([]weighed, error) {
	out := make([]weighed, len(all))
	studies := map[refs.Study]map[string]library.Source{}
	for i, e := range all {
		w := &out[i]
		w.Support = e
		var err error
		if w.hidden, err = d.hides(e.Ref); err != nil {
			return nil, err
		}
		if w.hidden != open {
			continue
		}
		if w.carries, err = d.needs(e); err != nil {
			return nil, err
		}
		if !one(e.Ref.Kind, "run", "comparison", "measurement") && slices.ContainsFunc(w.carries, d.lost) {
			w.fallen = []string{"lost"} // why it would fall away is not known
			continue
		}
		if !one(e.Ref.Kind, "claim", "passage") {
			w.fallen, err = d.falls(w)
		} else if studies[e.Ref.Study] == nil {
			studies[e.Ref.Study], err = d.sources(e.Ref.Study)
		}
		if err != nil {
			return nil, err
		}
	}
	for study, sources := range studies {
		if d.Library == nil {
			return nil, ErrNotWired
		}
		of := works(sources)
		if err := d.Library.Read(study, func(r *library.Reader) error {
			// The count of works rests on what each source says of the others.
			for id := range sources {
				if _, err := r.Latest("source", id); err != nil {
					return err
				}
			}
			for i := range out {
				if e := &out[i]; e.hidden == open && len(e.fallen) == 0 && e.Ref.Study == study && one(e.Ref.Kind, "claim", "passage") {
					if err := e.read(r, sources, of); err != nil {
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

// sources reads the library of a study as far as it may be shown. What is hidden
// changes no count and no flag.
func (d *desk) sources(study refs.Study) (map[string]library.Source, error) {
	all, err := d.newest(study, "source")
	out := map[string]library.Source{}
	for _, o := range all {
		x, e := refs.Read[library.Source](o)
		out[o.Ref.ID], err = x, errors.Join(err, e)
	}
	return out, err
}

// works names the independent work that every source reports. Sources that say
// they are related report one.
func works(all map[string]library.Source) map[string]string {
	to := map[string]string{}
	root := func(id string) string {
		for to[id] != "" {
			id = to[id]
		}
		return id
	}
	for _, id := range sortedKeys(all) {
		for _, r := range all[id].Relations {
			if a, b := root(id), root(r.Source.ID); a != b {
				to[max(a, b)] = min(a, b)
			}
		}
	}
	out := map[string]string{}
	for id := range all {
		out[id] = root(id)
	}
	return out
}

// rests lists what a piece of evidence rests on, down to the last sentence that is
// cited on the way.
func (d *desk) rests(e Support) ([]refs.Ref, error) {
	flat, of, err := d.beneath([]Support{e})
	out := []refs.Ref{}
	add := func(list []refs.Ref, e error) {
		err = errors.Join(err, e)
		out = append(out, list...)
	}
	for _, x := range flat {
		add(d.needs(x))
		for _, l := range of[x.Ref].results {
			add(d.closure(l.Ref))
		}
		delete(of, x.Ref)
	}
	return out, err
}

// needs lists what a piece of evidence cannot do without, and of a sentence only
// itself. Of a claim in the library these are only the passages that were named.
func (s *Store) needs(e Support) ([]refs.Ref, error) {
	if e.Ref.Kind == "sentence" {
		return []refs.Ref{e.Ref}, nil
	}
	if e.Ref.Kind != "claim" {
		return s.closure(e.Ref)
	}
	all, err := s.behind(e.Ref)
	if err != nil {
		return nil, err
	}
	used := []refs.Ref{}
	for _, i := range e.Parts.Passages {
		if i >= 0 && i < len(all) {
			used = append(used, all[i])
		}
	}
	used, err = s.closure(used...)
	return append([]refs.Ref{e.Ref}, used...), err
}

// closure lists some sources with everything behind them.
func (s *Store) closure(list ...refs.Ref) ([]refs.Ref, error) {
	out := slices.Clone(list)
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
func (d *desk) falls(e *weighed) ([]string, error) {
	for _, r := range e.carries {
		if r.Kind != "run" {
			continue
		}
		if _, err := d.result(r); errors.Is(err, ErrNotWired) {
			return nil, err
		} else if err != nil {
			return []string{"run_unusable"}, nil
		}
	}
	if e.Locator == nil {
		if e.Ref.Kind == "measurement" {
			return []string{"no_locator"}, nil
		}
		return nil, nil
	}
	q, err := d.value(e.loc())
	switch at := e.Locator.Output; {
	case errors.Is(err, ErrNotWired):
		return nil, err
	case err != nil:
		return []string{"result_unusable"}, nil
	case q.rat == nil && (at == nil || at.Column != ""): // a whole file has no number
		return []string{"no_value:" + q.Reason}, nil
	}
	return nil, nil
}

// read asks the library about a claim or a passage.
func (e *weighed) read(r *library.Reader, sources map[string]library.Source, works map[string]string) error {
	use := map[string]string{Supports: "support", PartlySupports: "support", Contradicts: "against", DoesNotAddress: "background"}[e.Relation]
	v, err := r.Admissible(e.Ref, use, e.Parts)
	if err != nil {
		return err
	}
	if !v.OK {
		e.fallen = v.Reasons
	}
	if e.Ref.Kind == "claim" {
		c, err := r.Claim(e.Ref)
		if err != nil {
			return err
		}
		// Nobody can show more by a claim than the claim itself says.
		if e.Shows.Strength == "" {
			e.Shows.Strength = "causal"
		}
		if c.Scope.Population != "" {
			e.Shows.Population = c.Scope.Population
		}
		if c.Scope.Time != "" {
			e.Shows.Window = c.Scope.Time
		}
		e.Shows.Strength = strengths[min(slices.Index(strengths, e.Shows.Strength), max(2, slices.Index(strengths, c.Relation)))]
	}
	for _, x := range e.carries {
		if x.Kind != "source" {
			continue
		}
		lines, err := r.Corrections(x.ID)
		if err != nil {
			return err
		}
		e.told += len(lines)
		if w := x.Study.Dir() + "/" + works[x.ID]; !slices.Contains(e.works, w) {
			e.works = append(e.works, w)
		}
		last := sources[x.ID]
		if last.Edition == "preprint" && slices.ContainsFunc(last.Relations, func(l library.Relation) bool { return one(l.Kind, "preprint_of", "published_as") }) {
			e.early = append(e.early, x)
		}
	}
	return nil
}
