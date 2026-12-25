// Package ruleset turns judgments of the researcher into rules. A ruleset shows
// first what it would change, leave out and miss. Nothing is written on account
// of it unless the researcher takes over single items or approves the version, and
// what an approved version did can be explained, sampled, returned item by item
// and withdrawn as a whole.
package ruleset

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Store reads and writes the rules of a study. They share the lock of its raw
// data and its coding.
type Store struct {
	Journal *refs.Journal
	Coding  *coding.Store
	// Affected knows what was measured from labels. Without it a preview says
	// that this is not known.
	Affected AffectedSource
	Scripts  Scripts

	seed func() uint64 // of tests, instead of a random number
}

var locks = []refs.Lock{refs.Library}

type refused = library.Refused

func refuse(reasons ...string) error      { return &refused{Reasons: reasons} }
func invalid(field string) error          { return fmt.Errorf("%w：%s", refs.ErrInvalid, field) }
func blank(s string) bool                 { return strings.TrimSpace(s) == "" }
func one[T comparable](x T, of ...T) bool { return slices.Contains(of, x) }
func isMissing(err error) bool            { return errors.Is(err, refs.ErrNotFound) }
func twice[T comparable](list []T) bool {
	seen := map[T]bool{}
	for _, x := range list {
		if seen[x] {
			return true
		}
		seen[x] = true
	}
	return false
}

func name(h library.Head, kind string) string {
	if h.ID != "" || h.BaseVersion != 0 {
		return h.ID
	}
	return kind + "-" + fs.Hash([]byte(h.RequestID))[:16]
}

// key names what belongs to one version of a ruleset, or to that and more.
func key(prefix string, of ...refs.Ref) (string, error) {
	sum, err := refs.Digest(of)
	return prefix + "-" + sum[:32], err
}

func (s *Store) random() uint64 {
	if s.seed != nil {
		return s.seed()
	}
	b := make([]byte, 8)
	rand.Read(b)
	return binary.LittleEndian.Uint64(b)
}

// Reader is the rules of a study with its coding, while the lock is held. It also
// sees the library of the studies that the operation named.
type Reader struct {
	*coding.Reader
	store    *Store
	lists    map[refs.Study][]Stored
	enlisted bool // whether this change has added to the list
}

func (s *Store) at(v *refs.View, request string) *Reader {
	return &Reader{Reader: s.Coding.At(v, request), store: s, lists: map[refs.Study][]Stored{}}
}

// Read runs fn on the published rules of a study. It can run fn again, so fn
// starts anew each time. Beside are the studies whose rules this one uses.
func (s *Store) Read(study refs.Study, beside []refs.Study, fn func(*Reader) error) error {
	return s.Coding.Retry(func() error {
		return s.Journal.ReadBeside(study, locks, beside, func(v *refs.View) error { return fn(s.at(v, "")) })
	})
}

// write runs a change that only the researcher may make.
func (s *Store) write(study refs.Study, by refs.Actor, id, op string, body any, beside []refs.Study, plan func(*Reader, *refs.Tx) error) (refs.Result, error) {
	if !by.IsResearcher() {
		return refs.Result{}, refs.ErrIdentity
	}
	out, err := s.submit(study, by, id, op, body, beside, plan)
	var told *telling
	if !errors.As(err, &told) {
		return out, err
	}
	if err = s.show(study, by, beside, func(*Reader) ([]part, error) { return told.parts, nil }); err != nil {
		return out, err // and nobody hears what it was
	}
	return out, told.error
}

func asked(study refs.Study, by refs.Actor, id, op string, body any, beside []refs.Study) refs.Request {
	return refs.Request{Study: study, ID: id, Op: op, Body: body, By: by, Locks: locks, Beside: others(study, beside),
		Empty: one(op, "rule_run", "rule_try")} // the batch can be there, and a job is no file
}

// answered finds what a request of the researcher came to when it was sent before.
// Whoever needs something that can go away, such as the receipt of a job, asks here
// first.
func (s *Store) answered(study refs.Study, by refs.Actor, id, op string, body any, beside []refs.Study) (refs.Result, bool, error) {
	if !by.IsResearcher() {
		return refs.Result{}, false, refs.ErrIdentity
	}
	return s.Journal.Answered(asked(study, by, id, op, body, beside))
}

func (s *Store) submit(study refs.Study, by refs.Actor, id, op string, body any, beside []refs.Study, plan func(*Reader, *refs.Tx) error) (out refs.Result, err error) {
	q := asked(study, by, id, op, body, beside)
	err = s.Coding.Retry(func() error {
		out, err = s.Journal.Write(q, func(tx *refs.Tx) error {
			r := s.at(&tx.View, id)
			if err := plan(r, tx); err != nil || !r.enlisted {
				return err
			}
			return r.seal(tx, listKind, refs.Sole)
		})
		return err
	})
	return out, err
}

// others leaves out the study itself, so that a request says the same whether it
// named it or not.
func others(study refs.Study, list []refs.Study) []refs.Study {
	return slices.DeleteFunc(slices.Clone(list), func(x refs.Study) bool { return x == study })
}

// load reads an object of this study, or of one beside it.
func load[T any](r *Reader, kind string, ref refs.Ref) (T, error) {
	var none T
	if ref.Kind != kind {
		return none, refs.ErrKind
	}
	o, err := r.version(ref.Study, kind, ref.ID, ref.Version)
	if err != nil {
		return none, err
	}
	if o.Ref != ref {
		return none, refs.ErrDigest
	}
	return refs.Read[T](o)
}

// saved is the first output of a write.
func saved(res refs.Result, err error) (refs.Object, error) {
	if err != nil {
		return refs.Object{}, err
	}
	return res.Outputs[0], nil
}

// output finds the one of a kind that a write stored one of.
func output(res refs.Result, kind string) refs.Object {
	return res.Outputs[slices.IndexFunc(res.Outputs, func(o refs.Object) bool { return o.Ref.Kind == kind })]
}

// Assign is a label that a rule gives, with what the definition asks for beside
// it. Of a definition without roles there is nothing but the label.
type Assign struct {
	Label     string `json:"label"`
	Stance    string `json:"stance"`
	Speaker   string `json:"speaker"`
	Reporter  string `json:"reporter,omitempty"`
	Target    string `json:"target,omitempty"`
	Behaviour string `json:"behaviour,omitempty"`
}

func (a *Assign) roles() *coding.Roles {
	return &coding.Roles{Speaker: a.Speaker, Reporter: a.Reporter, Target: a.Target, Behaviour: a.Behaviour, Stance: a.Stance}
}

// Exception is an item that a rule leaves to the researcher.
type Exception struct {
	Dataset refs.Ref `json:"dataset"`
	Item    string   `json:"item"`
	Keep    string   `json:"keep"` // a label, or undetermined
	Reason  string   `json:"reason"`
	Recheck string   `json:"recheck"` // when to look at it again
}

// Origin is what a rule was made from.
type Origin struct {
	Judgments []refs.Ref `json:"judgments"`
}

// None is the outcome of a reading under which no label applies.
const None = "none"

// Discriminating is a case for which the two readings of a rule come to
// different labels.
type Discriminating struct {
	Dataset refs.Ref `json:"dataset"`
	Item    string   `json:"item"`
	IfA     string   `json:"if_a"`
	IfB     string   `json:"if_b"`
}

// Readings are the two ways in which somebody could mean a rule.
type Readings struct {
	A string `json:"a"`
	B string `json:"b"`
}

// Wording is a rule as a person reads it: what it says first, then the cases that
// tell its two readings apart, and only then how it is computed.
type Wording struct {
	Text           string           `json:"text"`
	Readings       *Readings        `json:"readings"`
	Discriminating []Discriminating `json:"discriminating"`
	Expr           Expr             `json:"expr"`
	Definition     refs.Ref         `json:"definition"`
	Assign         []Assign         `json:"assign"`
	Priority       int              `json:"priority"` // only of the order in which it is explained
	Exceptions     []Exception      `json:"exceptions"`
	Origin         Origin           `json:"origin"`
}

// Rule is one version of a rule. What has effect is a ruleset, so nothing here
// says whether the rule is used.
type Rule struct {
	Schema string `json:"schema"`
	Wording
	Authority Authority `json:"authority"`
	Parent    *int      `json:"parent"`    // the version that this one was made from
	Suggested *refs.Ref `json:"suggested"` // the proposal of an assistant that it comes from
	// MadeFrom are all judgments and captures that somebody looked at for it.
	MadeFrom []refs.Ref `json:"made_from"`
}

// Authority says what decides: the condition, or a script that somebody wrote or
// changed by hand. Then the condition is only there to compare.
type Authority struct{ Script string }

const byRule = "rule"

func (a Authority) MarshalJSON() ([]byte, error) {
	if a.Script == "" {
		return json.Marshal(byRule)
	}
	return json.Marshal(map[string]string{"script": a.Script})
}

func (a *Authority) UnmarshalJSON(b []byte) error {
	if string(b) == `"`+byRule+`"` {
		*a = Authority{}
		return nil
	}
	var x struct {
		Script string `json:"script"`
	}
	if fs.Decode(b, &x) != nil || !isDigest(x.Script) {
		return refs.ErrInvalid
	}
	a.Script = x.Script
	return nil
}

func isDigest(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 32 && strings.ToLower(s) == s
}

// Limits of what one rule or ruleset can have.
const (
	mostAssigned   = 50
	mostExceptions = 10_000
	mostOrigins    = 10_000
	mostCases      = 100
	mostSteps      = 100
)

// RuleRequest saves a version of a rule. Without an authority it keeps that of
// the version before, so whoever edits the condition of a rule with a script does
// not replace the script unnoticed.
type RuleRequest struct {
	library.Head
	Wording
	Authority  *Authority `json:"authority"`
	Suggestion *refs.Ref  `json:"suggestion"`
	// AcceptBurn confirms that check sets lose the items that are not
	// independent of what the rule was made from.
	AcceptBurn bool `json:"accept_burn"`
}

func (s *Store) SaveRule(study refs.Study, by refs.Actor, q RuleRequest) (refs.Object, error) {
	return saved(s.write(study, by, q.RequestID, "rule", q, nil, func(r *Reader, tx *refs.Tx) error {
		_, err := r.saveRule(tx, q, q.BaseVersion, nil)
		return err
	}))
}

// saveRule plans a version of a rule that was made from an earlier one, or from
// none, and from cases that the rule itself does not name.
func (r *Reader) saveRule(tx *refs.Tx, q RuleRequest, parent int, cases []Misused) (refs.Object, error) {
	x := Rule{Schema: "ariadne.rule/v1", Wording: q.Wording}
	id := name(q.Head, "rule")
	if parent > 0 {
		x.Parent = &parent
		o, err := r.Version("rule", id, parent)
		if err != nil {
			return refs.Object{}, err
		}
		old, err := refs.Read[Rule](o)
		if err != nil {
			return refs.Object{}, err
		}
		x.Authority = old.Authority
		if sha := x.Authority.Script; sha != "" {
			if _, err = r.store.script(r.Study, sha); isMissing(err) {
				err = refs.ErrDamaged // the version before had it
			}
			if err != nil {
				return refs.Object{}, err
			}
		}
		if q.Authority != nil && *q.Authority != old.Authority {
			// Who decides changes by itself or not at all, so nobody replaces a
			// script by editing the condition.
			if a, b := digest(old.Expr), digest(q.Expr); a != b {
				return refs.Object{}, refuse("authority_with_condition")
			}
			x.Authority = *q.Authority
		}
	} else if q.Authority != nil {
		x.Authority = *q.Authority
	}
	if err := r.checkRule(&x); err != nil {
		return refs.Object{}, err
	}
	var err error
	if x.MadeFrom, err = r.origins(&x, cases...); err != nil {
		return refs.Object{}, err
	}
	if q.Suggestion != nil {
		if err = r.follows(tx, &x, *q.Suggestion); err != nil {
			return refs.Object{}, err
		}
	}
	o, err := r.put(tx, "rule", id, q.BaseVersion, x)
	if err != nil {
		return refs.Object{}, err
	}
	if q.Suggestion != nil {
		if err = r.decide(tx, "suggestion_adopt", *q.Suggestion, o.Ref, "存为规则草稿"); err != nil {
			return refs.Object{}, err
		}
	}
	return o, r.Burn(tx, x.MadeFrom, o.Ref, q.AcceptBurn)
}

func digest(v any) string {
	sum, err := refs.Digest(v)
	if err != nil {
		panic(err) // of the types of this package, which always have a text
	}
	return sum
}

func (r *Reader) checkRule(x *Rule) error {
	if blank(x.Text) {
		return invalid("text")
	}
	d, err := r.Definition(x.Definition)
	if err != nil {
		return err
	}
	labels := []string{}
	for _, l := range d.Labels {
		labels = append(labels, l.ID)
	}
	if err = x.Expr.check(labels); err != nil {
		return err
	}
	if len(x.Assign) == 0 || len(x.Assign) > mostAssigned {
		return invalid("assign")
	}
	if err = assignable(&d, x.Assign); err != nil {
		return err
	}
	if len(x.Exceptions) > mostExceptions || len(x.Origin.Judgments) > mostOrigins || twice(x.Origin.Judgments) || len(x.Discriminating) > mostCases {
		return invalid("origin")
	}
	about := [][2]string{}
	for _, e := range x.Exceptions {
		if e.Keep != coding.Undetermined && !slices.Contains(labels, e.Keep) || blank(e.Reason) {
			return invalid("exceptions")
		}
		about = append(about, [2]string{e.Dataset.ID, e.Item})
	}
	if twice(about) {
		return invalid("exceptions")
	}
	if (len(x.Discriminating) > 0) != (x.Readings != nil) || x.Readings != nil && (blank(x.Readings.A) || blank(x.Readings.B)) {
		return invalid("readings")
	}
	for _, c := range x.Discriminating {
		outcomes := append(slices.Clone(labels), coding.Undetermined, None)
		if !slices.Contains(outcomes, c.IfA) || !slices.Contains(outcomes, c.IfB) || c.IfA == c.IfB {
			return invalid("discriminating") // both readings would come to the same
		}
	}
	if sha := x.Authority.Script; sha != "" {
		if _, err := r.store.script(r.Study, sha); isMissing(err) {
			return refuse("script_unknown")
		} else if err != nil {
			return err
		}
	}
	x.Exceptions = append([]Exception{}, x.Exceptions...)
	x.Discriminating = append([]Discriminating{}, x.Discriminating...)
	x.Origin.Judgments = append([]refs.Ref{}, x.Origin.Judgments...)
	return nil
}

// assignable checks the labels of a rule without an item, so that no rule is
// saved that could never give them. What several rules give together shows when
// they run.
func assignable(d *coding.Definition, list []Assign) error {
	alone := *d
	alone.Constraints = nil
	claims, ids := []coding.LabelClaim{}, []string{}
	for _, a := range list {
		claims = append(claims, a.claim(d, coding.Evidence{Span: library.Span{0, 1}, Quote: "x"}))
		ids = append(ids, a.Label)
		if !d.Roles && *a.roles() != (coding.Roles{}) {
			return refuse("roles:" + a.Label)
		}
	}
	if err := coding.ValidateLabels(&alone, &coding.Item{Text: "x"}, claims); err != nil {
		return err
	}
	for _, c := range d.Broken(ids) {
		if c.Kind == exclusive {
			return refuse(c.String())
		}
	}
	return nil
}

const exclusive = "exclusive"

func (a *Assign) claim(d *coding.Definition, at ...coding.Evidence) coding.LabelClaim {
	out := coding.LabelClaim{Label: a.Label, Count: 1, Spans: at}
	if d.Roles {
		out.Roles = a.roles()
	}
	return out
}

// origins names the judgments and captures that a rule was made from. An
// exception and a case that tells two readings apart were looked at too.
func (r *Reader) origins(x *Rule, cases ...Misused) ([]refs.Ref, error) {
	out := []refs.Ref{}
	for _, ref := range x.Origin.Judgments {
		if at, err := r.Event(ref.ID); err != nil {
			return nil, err
		} else if at != ref {
			return nil, refs.ErrDigest
		}
		out = append(out, ref)
	}
	cases = slices.Clone(cases)
	for _, e := range x.Exceptions {
		cases = append(cases, Misused{e.Dataset, e.Item})
	}
	for _, c := range x.Discriminating {
		cases = append(cases, Misused{c.Dataset, c.Item})
	}
	for _, c := range cases {
		f, err := r.Frame(c.Dataset)
		if err != nil {
			return nil, err
		}
		i, err := f.Item(c.Item)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, i.Capture) {
			out = append(out, i.Capture)
		}
	}
	return out, nil
}

// Scope says which items a ruleset is for. Null is no limit, and the end is not
// part of the time.
type Scope struct {
	Sources     []string   `json:"sources"`
	Languages   []string   `json:"languages"`
	AppVersions []string   `json:"app_versions"`
	From        *time.Time `json:"from"`
	To          *time.Time `json:"to"`
}

func (s *Scope) check() error {
	for _, list := range [][]string{s.Sources, s.Languages, s.AppVersions} {
		if list != nil && len(list) == 0 || slices.ContainsFunc(list, blank) || twice(list) || len(list) > mostWords {
			return invalid("scope")
		}
	}
	if s.From != nil && s.To != nil && !s.From.Before(*s.To) {
		return invalid("scope")
	}
	return nil
}

// has says whether an item is in the scope. What the item does not say about
// itself leaves that open, unless something else puts it outside.
func (s *Scope) has(x *coding.Item) verdict {
	out := verdict{is: Yes}
	ask := func(limited bool, what string, known, inside bool) {
		switch {
		case !limited || known && inside || out.is == No:
		case known:
			out = verdict{is: No, missing: []string{what}}
		default:
			out.is, out.missing = Unknown, append(out.missing, what)
		}
	}
	ask(s.Sources != nil, "source", true, slices.Contains(s.Sources, x.Source))
	ask(s.Languages != nil, "language", x.Language != "", speaks(s.Languages, x.Language))
	ask(s.AppVersions != nil, "app_version", x.AppVersion != "", slices.Contains(s.AppVersions, x.AppVersion))
	ask(s.From != nil || s.To != nil, eventAt, x.EventAt != nil,
		x.EventAt != nil && (s.From == nil || !x.EventAt.Before(*s.From)) && (s.To == nil || x.EventAt.Before(*s.To)))
	return out
}

// speaks compares languages as a definition does, where zh covers zh-tw.
func speaks(list []string, language string) bool {
	d := coding.Definition{Meaning: coding.Meaning{Valid: coding.Valid{Languages: list}}}
	return len(d.Validity(&coding.Item{Language: language}).Outside) == 0
}

// Steps of a ruleset.
const (
	Filter = "filter"
	Dedupe = "dedupe"
	Label  = "label"
)

// Step is one step of a ruleset, with the members that belong to its op.
type Step struct {
	ID string `json:"id"`
	Op string `json:"op"`

	// Of a filter, whose reason is given for each item that it takes out.
	Expr   *Expr  `json:"expr,omitempty"`
	OnTrue string `json:"on_true,omitempty"` // keep or drop
	Reason string `json:"reason,omitempty"`

	// Of a dedupe.
	Same           *Same           `json:"same,omitempty"`
	Representative *Representative `json:"representative,omitempty"`

	Rule *refs.Ref `json:"rule,omitempty"`
}

// Same says when items are one: when they agree in some columns, when the
// researcher said so, or when they have the same templates.
type Same struct {
	Fields   []string  `json:"fields,omitzero"`
	Identity *refs.Ref `json:"identity,omitempty"`
	Template bool      `json:"template,omitempty"`
}

// Representative is the first of a group by a column. Those that have nothing
// there come last, and of equals the one with the smaller item id is taken.
type Representative struct {
	Field string `json:"field"`
	Order string `json:"order"` // asc or desc
}

// Plan is what a ruleset does, in this order.
type Plan struct {
	Definition refs.Ref `json:"definition"`
	Scope      Scope    `json:"scope"`
	Steps      []Step   `json:"steps"`
}

// Ruleset is what is shown, approved, run, sampled and withdrawn, always as one
// fixed version.
type Ruleset struct {
	Schema string `json:"schema"`
	Plan
	Parent *int `json:"parent"`
}

type RulesetRequest struct {
	library.Head
	Plan
}

func (s *Store) SaveRuleset(study refs.Study, by refs.Actor, q RulesetRequest) (refs.Object, error) {
	return saved(s.write(study, by, q.RequestID, "ruleset", q, nil, func(r *Reader, tx *refs.Tx) error {
		x := Ruleset{Schema: "ariadne.ruleset/v1", Plan: q.Plan}
		if q.BaseVersion > 0 {
			x.Parent = &q.BaseVersion
		}
		d, err := r.Definition(x.Definition)
		if err != nil {
			return err
		}
		if err = r.checkPlan(&x.Plan, &d); err != nil {
			return err
		}
		_, err = r.put(tx, "ruleset", name(q.Head, "ruleset"), q.BaseVersion, x)
		return err
	}))
}

func (r *Reader) checkPlan(p *Plan, d *coding.Definition) error {
	if err := p.Scope.check(); err != nil {
		return err
	}
	if len(p.Steps) == 0 || len(p.Steps) > mostSteps {
		return invalid("steps")
	}
	labels, ids, rules := []string{}, []string{}, []string{}
	for _, l := range d.Labels {
		labels = append(labels, l.ID)
	}
	for _, x := range p.Steps {
		ids = append(ids, x.ID)
		if blank(x.ID) || len(x.ID) > 200 {
			return invalid("steps.id")
		}
		filter, dedupe, label := x.Expr != nil || x.OnTrue+x.Reason != "", x.Same != nil || x.Representative != nil, x.Rule != nil
		if !one(x.Op, Filter, Dedupe, Label) || filter != (x.Op == Filter) || dedupe != (x.Op == Dedupe) || label != (x.Op == Label) {
			return invalid("steps.op")
		}
		switch x.Op {
		case Filter:
			if x.Expr == nil || !one(x.OnTrue, "keep", "drop") {
				return invalid("steps.filter")
			}
			if blank(x.Reason) {
				return refuse("reason_missing") // nothing disappears without one
			}
			if err := x.Expr.check(labels); err != nil {
				return err
			}
		case Dedupe:
			if err := r.checkSame(&x); err != nil {
				return err
			}
		case Label:
			rule, err := load[Rule](r, "rule", *x.Rule)
			if err != nil {
				return err
			}
			if rule.Definition != p.Definition {
				return invalid("steps.rule") // its labels mean something else
			}
			rules = append(rules, x.Rule.ID)
		}
	}
	if twice(ids) {
		return invalid("steps.id")
	}
	if twice(rules) {
		return invalid("steps.rule")
	}
	return nil
}

func (r *Reader) checkSame(x *Step) error {
	s, p := x.Same, x.Representative
	if s == nil || p == nil || blank(p.Field) || !one(p.Order, "asc", "desc") {
		return invalid("steps.dedupe")
	}
	n := 0
	for _, has := range []bool{s.Fields != nil, s.Identity != nil, s.Template} {
		if has {
			n++
		}
	}
	if n != 1 || s.Fields != nil && (len(s.Fields) == 0 || slices.ContainsFunc(s.Fields, blank) || twice(s.Fields)) {
		return invalid("steps.same")
	}
	if s.Identity != nil {
		_, err := r.Identity(*s.Identity)
		return err
	}
	return nil
}

var _ coding.RuleOrigins = (*Store)(nil)

// Used lists what the rules of a study were made from, in every version. Whoever
// calls it holds the lock of the study, so a rule is there as a whole or not at
// all.
func (s *Store) Used(v *refs.View) ([]refs.Ref, error) {
	r := s.at(v, "")
	all, err := r.every("rule")
	if err != nil {
		return nil, err
	}
	out, seen := []refs.Ref{}, map[refs.Ref]bool{}
	for _, x := range all {
		if _, err = r.Latest("rule", x.Ref.ID); err != nil {
			return nil, err // there can be one after the last on the list
		}
		rule, err := load[Rule](r, "rule", x.Ref)
		if err != nil {
			return nil, err
		}
		for _, ref := range rule.MadeFrom {
			if !seen[ref] {
				seen[ref], out = true, append(out, ref)
			}
		}
	}
	return out, nil
}
