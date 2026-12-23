package manuscript

import (
	"maps"
	"reflect"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Wording is what some words claim, or what a piece of evidence shows. An empty
// member, or "other", states nothing.
type Wording struct {
	Strength    string `json:"strength"` // descriptive, association or causal
	Population  string `json:"population"`
	OutcomeType string `json:"outcome_type"` // intention or behaviour
	Level       string `json:"level"`        // individual, team or organisation
	Window      string `json:"window"`
}

func (w Wording) parts() map[string]string {
	return map[string]string{"strength": w.Strength, "population": w.Population, "outcome_type": w.OutcomeType, "level": w.Level, "window": w.Window}
}

var strengths = []string{"", other, "descriptive", "association", "causal"}

func (w Wording) check() error {
	if !one(w.Strength, strengths...) || !one(w.OutcomeType, "", other, "intention", "behaviour") || !one(w.Level, "", other, "individual", "team", "organisation") {
		return invalid("wording")
	}
	return nil
}

// exceeds lists the parts in which the words say more than the evidence shows.
func (w Wording) exceeds(shown Wording) []string {
	out, has := []string{}, shown.parts()
	for part, says := range w.parts() {
		if says == "" || says == other || norm(says) == norm(has[part]) {
			continue
		}
		if part == "strength" && slices.Index(strengths, says) <= slices.Index(strengths, shown.Strength) {
			continue
		}
		out = append(out, part)
	}
	slices.Sort(out)
	return out
}

const (
	Supports       = "supports"
	PartlySupports = "partly_supports"
	Contradicts    = "contradicts"
	DoesNotAddress = "does_not_address"
)

// Support is one piece of evidence for an assertion. Relation, Reviewed and
// Primary are the judgment of the researcher.
type Support struct {
	Ref      refs.Ref      `json:"ref"`
	Locator  *Locator      `json:"locator"`
	Parts    library.Parts `json:"parts"`
	Aspect   string        `json:"aspect"` // literature, data or inference
	Relation string        `json:"relation"`
	Reviewed bool          `json:"reviewed"`
	Primary  bool          `json:"primary"`
	Shows    Wording       `json:"shows"`
	Note     string        `json:"note"`
}

// Assertion is a part of a sentence that can be checked alone. Marks names the
// words that carry a part of the wording, for the parts that not all words do.
type Assertion struct {
	ID         string          `json:"id"`
	Span       Span            `json:"span"`
	Text       string          `json:"text"`
	Kind       string          `json:"kind"`
	Wording    Wording         `json:"wording"`
	Marks      map[string]Span `json:"marks"`
	Evidence   []Support       `json:"evidence"`
	Boundary   string          `json:"boundary"`
	Hypothesis *refs.Ref       `json:"hypothesis"`
	Role       string          `json:"role"`
}

// Thaw lets suggestions touch an assertion again. It ends when the state of the
// assertion becomes another.
type Thaw struct {
	Assertion   string `json:"assertion"`
	StateSHA256 string `json:"state_sha256"`
	Reason      string `json:"reason"`
}

// Claim is what a sentence claims. All spans count in the sentence. Whether an
// assertion is supported is not stored, because it changes with the evidence.
type Claim struct {
	Schema     string      `json:"schema"`
	Anchor     Anchor      `json:"anchor"`
	Assertions []Assertion `json:"assertions"`
	Result     *ResultLoc  `json:"result"`
	Thaws      []Thaw      `json:"thaws"`
}

// refs lists the version that the words are of, and all that is named for them.
func (c Claim) refs() []refs.Ref {
	out := []refs.Ref{c.Anchor.Document}
	if c.Result != nil {
		out = append(out, c.Result.Ref)
	}
	for _, a := range c.Assertions {
		out = append(out, a.refs()...)
	}
	return out
}

func (a Assertion) refs() []refs.Ref {
	out := []refs.Ref{}
	for _, e := range a.Evidence {
		out = append(out, e.Ref)
	}
	if a.Hypothesis != nil {
		out = append(out, *a.Hypothesis)
	}
	return out
}

type ClaimRequest struct {
	library.Head
	Paper      string      `json:"paper"`
	Anchor     Anchor      `json:"anchor"`
	Assertions []Assertion `json:"assertions"`
	Result     *ResultLoc  `json:"result"`
}

// SaveClaim divides a sentence into assertions and ties each to its evidence.
func (s *Store) SaveClaim(study refs.Study, by refs.Actor, q ClaimRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	id := name(q.Head, "claim")
	return s.change(study, by, q.Head, "paper_claim", q.Paper, id, q, func(d *desk) (any, error) {
		c, old := Claim{"ariadne.paper-claim/v1", q.Anchor, slices.Clone(q.Assertions), q.Result, []Thaw{}}, d.claim(id)
		if err := d.based(old.Ref); err != nil {
			return nil, err
		}
		c.Thaws = append(c.Thaws, old.Is.Thaws...)
		if err := d.checkClaim(&c, old.Is); err != nil {
			return nil, err
		}
		// What was decided on an assertion ends when anything of it is changed.
		c.Thaws = slices.DeleteFunc(c.Thaws, func(t Thaw) bool {
			return c.Anchor != old.Is.Anchor || !reflect.DeepEqual(c.assertion(t.Assertion), old.Is.assertion(t.Assertion))
		})
		return c, nil
	})
}

func (c Claim) assertion(id string) Assertion {
	if i := slices.IndexFunc(c.Assertions, func(a Assertion) bool { return a.ID == id }); i >= 0 {
		return c.Assertions[i]
	}
	return Assertion{}
}

// claim is the newest version of a claim of the paper, or an empty one.
func (d *desk) claim(id string) kept[Claim] {
	if i := slices.IndexFunc(d.claims, func(c kept[Claim]) bool { return c.Ref.ID == d.id+"/"+id }); i >= 0 {
		return d.claims[i]
	}
	return kept[Claim]{}
}

func (d *desk) checkClaim(c *Claim, old Claim) error {
	if c.Anchor.Figure != "" || len(c.Assertions) == 0 {
		return invalid("anchor")
	}
	if err := d.checkAnchor(c.Anchor); err != nil {
		return err
	}
	// What was tied to these words before may stay there after it fell away, and
	// the claim says so. It may not be tied to anything else.
	stays, err := d.stays(old.Anchor, c.Anchor)
	if err != nil {
		return err
	}
	// The result of a claim with one assertion is for the words of that one.
	if x, y := old.Assertions, c.Assertions; stays && (len(x) == 1 || len(y) == 1) {
		if stays = len(x) == len(y); stays {
			if stays, err = d.stays(old.at(x[0]), c.at(y[0])); err != nil {
				return err
			}
		}
	}
	if c.Result != nil && !(stays && old.Result != nil && old.Result.same(*c.Result)) {
		if err := d.usable(d.study, Formula{Loc: c.Result}); err != nil {
			return err
		}
	}
	text := d.texts[c.Anchor.Document].said(c.Anchor.Sentence)
	for i := range c.Assertions {
		a := &c.Assertions[i]
		if a.Evidence, a.Marks = list(a.Evidence), maps.Clone(a.Marks); a.Marks == nil {
			a.Marks = map[string]Span{}
		}
		if blank(a.ID) || slices.ContainsFunc(c.Assertions[:i], func(x Assertion) bool { return x.ID == a.ID }) || !inside(a.Span, c.Anchor.Span) {
			return invalid("assertions")
		}
		if !one(a.Kind, "association", "effect", "mediation", "moderation", "measurement", "descriptive", "definition") {
			return invalid("assertions.kind")
		}
		if err := quoted(text, a.Span, a.Text); err != nil {
			return err
		}
		if err := a.Wording.check(); err != nil {
			return err
		}
		for part, at := range a.Marks {
			if says := a.Wording.parts()[part]; says == "" || says == other || !inside(at, a.Span) || at[0] >= at[1] {
				return invalid("assertions.marks")
			}
			if err := quoted(text, at, cut(text, at)); err != nil {
				return err
			}
		}
		if !one(a.Role, "", Confirmatory, Exploratory) || (a.Role != "") != (a.Hypothesis != nil) || a.Hypothesis != nil && a.Hypothesis.Kind != "hypothesis" {
			return invalid("assertions.role")
		}
		if a.Hypothesis != nil {
			if err := d.cited(d.study, "hypothesis", *a.Hypothesis); err != nil {
				return err
			}
			if err := d.confirms(a.Role, *a.Hypothesis); err != nil {
				return err
			}
		}
		had := []Support{}
		for _, x := range old.Assertions {
			if x.ID != a.ID {
				continue
			}
			if stays, err := d.stays(old.at(x), c.at(*a)); err != nil {
				return err
			} else if stays {
				had = x.Evidence
			}
		}
		for j, e := range a.Evidence {
			if slices.ContainsFunc(a.Evidence[:j], e.same) {
				return invalid("evidence")
			}
			if err := e.check(); err != nil {
				return err
			}
			if slices.ContainsFunc(had, func(x Support) bool { return reflect.DeepEqual(x, e) }) {
				continue
			}
			if err := d.admit(e); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e Support) loc() ResultLoc {
	if e.Locator == nil {
		return ResultLoc{Ref: e.Ref}
	}
	return ResultLoc{e.Ref, *e.Locator}
}

func (e Support) same(f Support) bool {
	return e.loc().same(f.loc()) && slices.Equal(e.Parts.Passages, f.Parts.Passages) && slices.Equal(e.Parts.Statistics, f.Parts.Statistics)
}

func (e Support) check() error {
	if !one(e.Aspect, "literature", "data", "inference") || !one(e.Relation, Supports, PartlySupports, Contradicts, DoesNotAddress) {
		return invalid("evidence.relation")
	}
	switch e.Ref.Kind {
	case "claim", "passage", "run", "comparison", "measurement":
	case "sentence", "model", "measure", "construct":
		if e.Primary { // nothing was observed there
			return invalid("evidence.primary")
		}
	default:
		return invalid("evidence.ref")
	}
	if (e.Ref.Kind == "claim") != (len(e.Parts.Passages) > 0) || e.Ref.Kind != "claim" && len(e.Parts.Statistics) > 0 {
		return invalid("evidence.parts")
	}
	if e.Locator == nil && e.Ref.Kind == "measurement" { // without a cell nothing was measured
		return invalid("evidence.locator")
	}
	if e.Locator != nil {
		if err := e.loc().check(); err != nil {
			return err
		}
	}
	return e.Shows.check()
}

// admit looks new evidence up. The gate comes first, so a source that may not be
// used gives the same answer whether or not the place in it exists.
func (d *desk) admit(e Support) error {
	if err := d.cited(d.study, "evidence", e.Ref); err != nil {
		return err
	}
	if err := d.permitted(e.Ref); err != nil {
		return err
	}
	if e.Ref.Kind == "claim" {
		c, err := load[library.Claim](d.disk(), "claim", e.Ref)
		if err != nil {
			return err
		}
		within := func(list []int, n int) bool {
			return !slices.ContainsFunc(list, func(i int) bool { return i < 0 || i >= n })
		}
		if !within(e.Parts.Passages, len(c.Passages)) || !within(e.Parts.Statistics, len(c.Statistics)) {
			return invalid("evidence.parts")
		}
	}
	if e.Locator != nil {
		_, err := d.value(e.loc())
		return err
	}
	if e.Ref.Kind == "run" {
		_, err := d.result(e.Ref)
		return err
	}
	return nil
}

type ThawRequest struct {
	library.Head
	Paper string `json:"paper"`
	Thaw
}

// Unfreeze lets suggestions touch an assertion although its evidence is not
// settled. It names the state that the researcher has seen, and does not change
// it.
func (s *Store) Unfreeze(study refs.Study, by refs.Actor, q ThawRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	if blank(q.Reason) {
		return refs.Object{}, invalid("reason")
	}
	return s.change(study, by, q.Head, "paper_claim", q.Paper, q.ID, q, func(d *desk) (any, error) {
		c := d.claim(q.ID)
		if err := d.based(c.Ref); err != nil {
			return nil, err
		}
		if err := d.writable(c.Is.Anchor.Document); err != nil {
			return nil, err
		}
		all, err := d.assess()
		if err != nil {
			return nil, err
		}
		for i, x := range d.claims {
			if x.Ref != c.Ref {
				continue
			}
			for _, a := range all.Claims[i].Assertions {
				switch {
				case a.ID != q.Assertion:
				case len(a.Frozen) == 0:
					return nil, refuse("not_frozen")
				case a.StateSHA256 != q.StateSHA256:
					return nil, refuse("state_changed")
				case len(a.Frozen) == 1 && a.Frozen[0] == PostHoc: // a decision does not make it any older
					return nil, refuse(PostHoc)
				default:
					c.Is.Thaws = append(slices.DeleteFunc(slices.Clone(c.Is.Thaws), func(t Thaw) bool { return t.Assertion == q.Assertion }), q.Thaw)
					return c.Is, nil
				}
			}
		}
		return nil, refs.ErrNotFound
	})
}
