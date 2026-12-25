package measure

import (
	"encoding/json"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
)

// What a denominator counts.
const (
	PerRecord  = "record"
	PerAccount = "account"
	PerIssue   = "issue"
	PerRow     = "join_row"
)

// Whole is the unit column of a measurement that takes the dataset as one. It has
// to be asked for like any other.
const Whole = "*"

// Counting says what is counted, and for which units.
type Counting struct {
	Unit string `json:"unit"`
	// Per is the column that tells the units of the result apart.
	Per string `json:"per"`
	// Issues are those that count, when issues do.
	Issues []refs.Ref `json:"issues"`
	// Events are what the windows of the units go by.
	Events []Happened `json:"events"`
	// Filter keeps the items for which it holds. Templates is the search that
	// its conditions about templates ask.
	Filter    *ruleset.Expr      `json:"filter"`
	Templates *refs.Ref          `json:"templates"`
	Threshold *rawdata.Threshold `json:"threshold"`
}

// Happened says when something happened to a unit. What a unit or a label is called
// is a value here and in all that is stored: as the name of a member it could be one
// that only the core writes.
type Happened struct {
	Unit string    `json:"unit"`
	At   time.Time `json:"at"`
}

type Denominator struct {
	Schema string `json:"schema"`
	Counting
}

type DenominatorRequest struct {
	library.Head
	Counting
}

// SaveDenominator stores what is counted.
func (s *Store) SaveDenominator(study refs.Study, by refs.Actor, q DenominatorRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "denominator", q, func(r *Reader, _ *refs.Tx) (any, error) {
		c := &q.Counting
		if !one(c.Unit, PerRecord, PerAccount, PerIssue, PerRow) {
			return nil, invalid("unit")
		}
		if blank(c.Per) {
			return nil, invalid("per") // nobody guesses what the units are
		}
		units := map[string]bool{}
		for _, e := range c.Events {
			if units[e.Unit] || e.At.IsZero() || c.Per == Whole && e.Unit != Whole {
				return nil, invalid("events")
			}
			units[e.Unit] = true
		}
		if (c.Unit == PerIssue) != (len(c.Issues) > 0) {
			return nil, invalid("issues")
		}
		topics := map[string]bool{}
		for _, x := range c.Issues {
			if _, err := load[rawdata.Issue](r, "issue", x); err != nil {
				return nil, err
			}
			if topics[x.ID] {
				return nil, invalid("issues")
			}
			topics[x.ID] = true
		}
		if c.Filter != nil {
			if err := c.Filter.Check(nil); err != nil {
				return nil, err
			}
		}
		if c.Templates != nil {
			if _, err := r.Repeated(*c.Templates); err != nil {
				return nil, err
			}
		}
		if c.Threshold != nil {
			if _, err := c.Threshold.Apply(nil, nil); err != nil {
				return nil, err
			}
		}
		c.Issues, c.Events = list(c.Issues), list(c.Events)
		return Denominator{"ariadne.denominator/v1", *c}, nil
	})
}

// What becomes of an item of which nobody can tell what it is.
const (
	Keep    = "keep"         // it stays in the denominator, and there is no single share
	Without = "exclude_both" // it leaves the denominator too
	Bound   = "bounds"       // it stays, and the share gets its two ends
)

// Bases of a constraint.
const (
	ByJudgment   = "judgment"   // a judgment of the item
	ByResearcher = "researcher" // a constraint that the researcher wrote with the words of each item
	BySameText   = "same_text"  // two items with the same words, which the core compares
)

type Basis struct {
	Kind string    `json:"kind"`
	Ref  *refs.Ref `json:"ref"`
}

// Constraint is something that is known of undetermined items.
type Constraint struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Item  string `json:"item"`
	Other string `json:"other"`
	Value *bool  `json:"value"` // of a fixed one
	Basis Basis  `json:"basis"`
}

// Handling says what to do with undetermined items. Constraints are about the
// labels of one snapshot under one version of a definition, and do not hold for
// any other.
type Handling struct {
	Kind        string       `json:"kind"`
	Coding      *refs.Ref    `json:"coding"`
	Definition  *refs.Ref    `json:"definition"`
	Constraints []Constraint `json:"constraints"`
}

type Policy struct {
	Schema string `json:"schema"`
	Handling
}

type PolicyRequest struct {
	library.Head
	Handling
}

// SavePolicy stores how undetermined items are handled, once the core has checked
// what each constraint rests on.
func (s *Store) SavePolicy(study refs.Study, by refs.Actor, q PolicyRequest) (refs.Object, error) {
	var says []ruleset.Sighting // whether a rule gave an item its label since
	o, err := s.put(study, by, q.Head, "undetermined_policy", q, func(r *Reader, _ *refs.Tx) (_ any, err error) {
		h := &q.Handling
		if !one(h.Kind, Keep, Without, Bound) {
			return nil, invalid("kind")
		}
		if n := len(h.Constraints); n > 0 && h.Kind != Bound || (n > 0) != (h.Coding != nil) || (n > 0) != (h.Definition != nil) {
			return nil, invalid("constraints")
		}
		h.Constraints = list(h.Constraints)
		says, err = r.constrained(h)
		return Policy{"ariadne.undetermined-policy/v1", *h}, err
	})
	if err == nil && says == nil { // the request was answered before
		err = s.Read(study, func(r *Reader) (err error) { says, err = r.constrained(&q.Handling); return err })
	}
	if err != nil {
		err = &telling{err, says}
	}
	x, err := show(s, study, by, &snapshot{o, says}, err)
	if err != nil {
		return refs.Object{}, err
	}
	return x.Object, nil
}

// constrained checks the constraints, and lists the items of which the outcome tells
// whether they still have the labels that a constraint was made for.
func (r *Reader) constrained(h *Handling) (says []ruleset.Sighting, err error) {
	if len(h.Constraints) == 0 {
		return nil, nil
	}
	c, err := load[Coding](r, "coding", *h.Coding)
	if err != nil {
		return nil, err
	}
	l := c.layer(*h.Definition)
	if l == nil {
		return nil, refuse("layer_missing")
	}
	given, err := r.store.labels(r.Study, l)
	if err != nil {
		return nil, err
	}
	states, asked := map[string]*label{}, map[string]bool{}
	for i := range given.States {
		states[given.States[i].Item] = &given.States[i]
	}
	from := func(item string) string { // the judgment that it has its labels from
		if asked[item] = true; states[item] == nil {
			return ""
		}
		return states[item].From
	}
	defer func() { says = l.told(c.Dataset, states, asked) }()
	d, err := r.Definition(*h.Definition)
	if err != nil {
		return nil, err
	}
	f, err := r.Frame(c.Dataset)
	if err != nil {
		return nil, err
	}
	for _, x := range h.Constraints {
		if !slices.ContainsFunc(d.Labels, func(l coding.Label) bool { return l.ID == x.Label }) {
			return nil, invalid("label")
		}
		fixed := x.Kind == coding.Fixed && x.Other == "" && x.Value != nil
		pair := one(x.Kind, coding.Equal, coding.Exclusive) && x.Other != "" && x.Other != x.Item && x.Value == nil
		if !fixed && !pair {
			return nil, invalid("constraints")
		}
		items := []*coding.Item{}
		for _, id := range x.items() {
			i, err := f.Item(id)
			if err != nil {
				return nil, err
			}
			items = append(items, i)
		}
		if err = r.founded(x, f.Dataset, *h.Definition, items, from); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

func (c *Constraint) items() []string {
	if c.Other == "" {
		return []string{c.Item}
	}
	return []string{c.Item, c.Other}
}

// founded checks what a constraint rests on, and that the snapshot still has the items
// as they were then. That one account wrote two items, or that they are about one
// thing, says nothing about their labels.
func (r *Reader) founded(x Constraint, dataset, definition refs.Ref, items []*coding.Item, from func(string) string) error {
	switch x.Basis.Kind {
	case BySameText:
		if x.Kind != coding.Equal || x.Basis.Ref != nil {
			return invalid("basis")
		}
		a, b := rawdata.Norm(items[0].Text), rawdata.Norm(items[1].Text)
		if items[0].Missing != "" || items[1].Missing != "" || a == "" || a != b {
			return refuse("text_differs")
		}
		return nil
	case ByJudgment, ByResearcher:
	case "same_account":
		return refuse("shared_account_only")
	case "same_record", "same_issue":
		return refuse("basis_insufficient")
	default:
		return invalid("basis")
	}
	if x.Basis.Ref == nil || x.Basis.Kind == ByJudgment && x.Kind != coding.Fixed {
		return invalid("basis")
	}
	if x.Basis.Ref.Kind == "identity_judgment" {
		return r.identityOnly(*x.Basis.Ref)
	}
	e, err := r.event(dataset, *x.Basis.Ref)
	if err != nil {
		return err
	}
	if !e.By.IsResearcher() {
		return refuse("not_researcher")
	}
	if x.Basis.Kind == ByJudgment {
		var j coding.Judgment
		if e.Type != coding.JudgedEvent || json.Unmarshal(e.Body, &j) != nil || e.Item != x.Item || j.Definition != definition || j.Labels == nil ||
			slices.Contains(j.Labels.IDs(), x.Label) != *x.Value {
			return refuse("basis_mismatch")
		}
		if from(x.Item) != e.ID {
			return refuse("basis_outdated")
		}
		return nil
	}
	var b coding.Bond
	if e.Type != coding.ConstraintEvent || json.Unmarshal(e.Body, &b) != nil || b.Kind != x.Kind || b.Definition != definition || b.Label != x.Label ||
		!sameItems(b.Items, x.items()) || x.Value != nil && (b.Value == nil || *b.Value != *x.Value) {
		return refuse("basis_mismatch")
	}
	for _, i := range items {
		if !slices.ContainsFunc(b.Evidence, func(e coding.BondEvidence) bool {
			return e.Item == i.ID && !blank(e.Quote) && quoted(i.Text, e.Evidence)
		}) {
			return refuse("evidence_missing")
		}
	}
	log, err := r.Log(dataset)
	if err != nil {
		return err
	}
	for i, item := range b.Items {
		then, err := origins(log, b.Prev[i])
		if err != nil {
			return err
		}
		if then[coding.Key{Item: item, Definition: definition}].From != from(item) {
			return refuse("basis_outdated")
		}
	}
	return nil
}

func sameItems(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func quoted(text string, e coding.Evidence) bool {
	t := []rune(text)
	return e.Span[0] >= 0 && e.Span[0] <= e.Span[1] && e.Span[1] <= len(t) && string(t[e.Span[0]:e.Span[1]]) == e.Quote
}

// identityOnly refuses a judgment about who or what two texts are of as the basis
// of a label, and says so when all that it knows is a common account.
func (r *Reader) identityOnly(ref refs.Ref) error {
	j, err := load[coding.IdentityJudgment](r, "identity_judgment", ref)
	if err != nil {
		return err
	}
	if a := j.Answers; a.SameAccount.Value == "yes" && a.DuplicateCapture.Value != "yes" && a.SameEvent.Value != "yes" {
		return refuse("shared_account_only")
	}
	return refuse("basis_insufficient")
}

// event finds an event in the log of a dataset by its reference.
func (r *Reader) event(dataset, ref refs.Ref) (*coding.Event, error) {
	if ref.Kind != "judgment_event" {
		return nil, refs.ErrKind
	}
	if of, _, _ := strings.Cut(ref.ID, "#"); of != dataset.ID || ref.Study != dataset.Study {
		return nil, refuse("other_dataset")
	}
	at, err := r.Event(ref.ID)
	if err != nil {
		return nil, err
	}
	if at != ref {
		return nil, refs.ErrDigest
	}
	l, err := r.Log(dataset)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(l.Events, func(e coding.Event) bool { return e.ID == ref.ID })
	return &l.Events[i], nil
}

// How the values of a unit become one.
const (
	Share = "share" // how many have one of the labels, of all that count
	Mean  = "mean"  // of the weights of their labels
	Sum   = "sum"
)

// What a unit without any record scores.
const (
	Leave = "leave" // nothing, with the reason
	Zero  = "zero"  // nought, if everything was collected and there was none
)

// Score says how labels become a number.
type Score struct {
	Direction string   `json:"direction"` // + or -
	Weights   []Weight `json:"weights"`
	Aggregate string   `json:"aggregate"`
	Missing   string   `json:"missing"`
}

type Weight struct {
	Label  string      `json:"label"`
	Weight json.Number `json:"weight"`
}

func (s *Score) check(d *coding.Definition) error {
	switch {
	case !one(s.Direction, "+", "-"):
		return invalid("score.direction")
	case !one(s.Aggregate, Share, Mean, Sum):
		return invalid("score.aggregate")
	case !one(s.Missing, Leave, Zero) || s.Missing == Zero && s.Aggregate != Sum:
		return invalid("score.missing") // a share or a mean of nothing is not nought
	case len(s.Weights) == 0:
		return invalid("score.weights")
	}
	for i, w := range s.Weights {
		x, ok := number(w.Weight)
		if !ok || s.Aggregate == Share && x.Cmp(big.NewRat(1, 1)) != 0 || i > 0 && s.Weights[i-1].Label == w.Label {
			return invalid("score.weights")
		}
		if !slices.ContainsFunc(d.Labels, func(l coding.Label) bool { return l.ID == w.Label }) {
			return refuse("unknown_label:" + w.Label)
		}
	}
	return nil
}

// Spec names the version of every part of a measurement.
type Spec struct {
	Dataset     refs.Ref  `json:"dataset"`
	Definition  refs.Ref  `json:"definition"`
	Coding      refs.Ref  `json:"coding"`
	Identity    *refs.Ref `json:"identity"` // every item stands for itself without one
	Window      *refs.Ref `json:"window"`   // everything counts without one
	Denominator refs.Ref  `json:"denominator"`
	Policy      refs.Ref  `json:"undetermined_policy"`
	Score       Score     `json:"score"`
}

// Measurement is one fixed combination of versions.
type Measurement struct {
	Schema string `json:"schema"`
	Spec
}

type MeasurementRequest struct {
	library.Head
	Spec
}

// SaveMeasurement stores a combination of versions that fit together.
func (s *Store) SaveMeasurement(study refs.Study, by refs.Actor, q MeasurementRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "measurement", q, func(r *Reader, _ *refs.Tx) (any, error) {
		p, err := r.parts(q.Spec)
		if err != nil {
			return nil, err
		}
		return Measurement{"ariadne.measurement/v1", p.Spec}, nil
	})
}

// parts are the versions that a measurement names, read once. None of them can
// change.
type parts struct {
	Spec
	definition  coding.Definition
	layer       *Layer
	identity    coding.Identity
	window      *rawdata.Window
	denominator Denominator
	policy      Policy
	about       map[version][]string // the issues that a text is about
	repeated    *coding.Repeated
	frame       *coding.Frame
}

// version is a text as one of the captures of a record shows it.
type version struct {
	record string
	n      int
}

func (r *Reader) parts(x Spec) (*parts, error) {
	// Two lists of the same weights are one score.
	x.Score.Weights = slices.SortedFunc(slices.Values(x.Score.Weights), func(a, b Weight) int { return strings.Compare(a.Label, b.Label) })
	p := &parts{Spec: x, about: map[version][]string{}}
	var err error
	if p.frame, err = r.Frame(x.Dataset); err != nil {
		return nil, err
	}
	if p.definition, err = r.Definition(x.Definition); err != nil {
		return nil, err
	}
	c, err := load[Coding](r, "coding", x.Coding)
	if err != nil {
		return nil, err
	}
	if c.Dataset != x.Dataset {
		return nil, invalid("coding")
	}
	if p.layer = c.layer(x.Definition); p.layer == nil {
		return nil, refuse("layer_missing")
	}
	if x.Identity != nil {
		if p.identity, err = r.Identity(*x.Identity); err != nil {
			return nil, err
		}
		if p.identity.Dataset != x.Dataset {
			return nil, invalid("identity")
		}
	}
	if x.Window != nil {
		w, err := load[rawdata.Window](r, "window", *x.Window)
		if err != nil {
			return nil, err
		}
		p.window = &w
	}
	if p.denominator, err = load[Denominator](r, "denominator", x.Denominator); err != nil {
		return nil, err
	}
	for _, ref := range p.denominator.Issues {
		i, err := load[rawdata.Issue](r, "issue", ref)
		if err != nil {
			return nil, err
		}
		for _, said := range i.States {
			t, err := load[rawdata.Text](r, "record", said.Record)
			if err != nil {
				return nil, err
			}
			if said.State != rawdata.NotMentioned {
				p.about[version{t.Record, t.Version}] = append(p.about[version{t.Record, t.Version}], ref.ID)
			}
		}
	}
	if t := p.denominator.Templates; t != nil {
		if p.repeated, err = r.Repeated(*t); err != nil {
			return nil, err
		}
		if p.repeated.Dataset != x.Dataset {
			return nil, invalid("templates")
		}
	}
	if e := p.denominator.Filter; e != nil {
		known := []string{}
		for _, l := range p.definition.Labels {
			known = append(known, l.ID)
		}
		if err = e.Check(known); err != nil {
			return nil, err
		}
	}
	if p.policy, err = load[Policy](r, "undetermined_policy", x.Policy); err != nil {
		return nil, err
	}
	if p.denominator.Unit == PerRow {
		d, err := load[rawdata.Dataset](r, "dataset", x.Dataset)
		if err != nil {
			return nil, err
		}
		if len(d.Joins) != 1 {
			return nil, refuse("join_missing_or_ambiguous") // rows of two joins are not one kind of thing
		}
	}
	return p, p.Score.check(&p.definition)
}
