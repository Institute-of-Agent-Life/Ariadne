package ruleset

import (
	"cmp"
	"encoding/json"
	"errors"
	"math/big"
	"regexp"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Destinations of an item. Each gets one, that which comes first.
const (
	OutOfScope = "out_of_scope"
	Excepted   = "exception"
	Filtered   = "filtered"
	Merged     = "merged"
	Ambiguous  = "ambiguous"
	Conflict   = "conflict"
	Applied    = "applied"
	NoMatch    = "no_match"
)

var destinations = []string{OutOfScope, Excepted, Filtered, Merged, Ambiguous, Conflict, Applied, NoMatch}

// Who stands against a rule, or keeps an item out of it.
const (
	withRule     = "rule" // another rule, or an exception that a rule has
	withJudged   = "judged"
	withLocked   = "locked"
	withReturned = "returned"
)

// Place is where an item ended. Left is the number of the step that took it out,
// zero if that was before the first one, and one more than there are steps if it
// went through all.
type Place struct {
	Item        string `json:"item"`
	Destination string `json:"destination"`
	Left        int    `json:"left"`
	// With says who is against it, for a conflict and an exception.
	With    string   `json:"with,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
	Missing []string `json:"missing,omitempty"`
	// Representative stands for an item that was merged.
	Representative string        `json:"representative,omitempty"`
	Rules          []refs.Ref    `json:"rules,omitempty"` // that hit it
	Was            []string      `json:"was,omitzero"`    // labels that the item had before
	Labels         coding.Labels `json:"labels,omitzero"`
}

// Stage is one step with how many items came to it and how many went on.
type Stage struct {
	ID  string `json:"id"`
	Op  string `json:"op"`
	In  int    `json:"in"`
	Out int    `json:"out"`
}

// Execution is one pass through the steps. All that is said about a ruleset and a
// dataset is read from it, so no two numbers can come from different passes.
type Execution struct {
	Steps  []Stage        `json:"steps"`
	Counts map[string]int `json:"counts"`
	Items  []Place        `json:"items"`
}

// Lists names the items that came to a step, counted from one, and those that
// went on.
func (x *Execution) Lists(step int) (in, out []string) {
	in, out = []string{}, []string{}
	for _, p := range x.Items {
		if p.Left >= step {
			in = append(in, p.Item)
		}
		if p.Left > step {
			out = append(out, p.Item)
		}
	}
	return in, out
}

// Denominators are how many items count before and after a ruleset leaves some
// out. An item outside of its scope still counts.
type Denominators struct {
	Before int `json:"before"`
	After  int `json:"after"`
}

func (x *Execution) denominators() Denominators {
	n := len(x.Items)
	return Denominators{n, n - x.Counts[Filtered] - x.Counts[Merged]}
}

// Mapping translates the labels of a ruleset into those of another definition,
// which every other study has and a later version of the definition is. Only the
// researcher can say that two labels mean the same.
type Mapping struct {
	From   refs.Ref          `json:"from"`
	To     refs.Ref          `json:"to"`
	Map    map[string]string `json:"map"`
	Reason string            `json:"reason"`
}

// Stated is a mapping with who stated it.
type Stated struct {
	Mapping
	By refs.Actor `json:"by"`
}

// machine is a ruleset that is ready to run on a dataset.
type machine struct {
	ref     refs.Ref
	set     Ruleset
	dataset refs.Ref
	rules   map[refs.Ref]*Rule
	own     coding.Definition // that the labels are given under
	target  refs.Ref
	mapping *Mapping
	scopes  []Scope // that it may run on, of which one is enough

	frame     *coding.Frame
	log       *coding.Log
	templates *coding.Repeated
	groups    map[string]map[string]string // of each identity: the group of an item
	excluded  map[string]map[string]bool   // and those that it does not count
	scripts   map[string]outputs           // by the digest of the script
	asks      map[string]condition         // by the id of the step
}

// setup is what a pass depends on beside the ruleset and the dataset.
type setup struct {
	Templates *refs.Ref // a search for templates in this dataset
	Mapping   *Mapping
	Scopes    []Scope
	Scripts   map[string]outputs
}

func (r *Reader) machine(ruleset, dataset refs.Ref, with setup) (*machine, error) {
	m := &machine{ref: ruleset, dataset: dataset, rules: map[refs.Ref]*Rule{}, mapping: with.Mapping, scopes: with.Scopes, scripts: with.Scripts,
		groups: map[string]map[string]string{}, excluded: map[string]map[string]bool{}, asks: map[string]condition{}}
	var err error
	if m.set, err = load[Ruleset](r, "ruleset", ruleset); err != nil {
		return nil, err
	}
	if m.frame, err = r.Frame(dataset); err != nil {
		return nil, err
	}
	if m.log, err = r.Log(dataset); err != nil {
		return nil, err
	}
	if with.Templates != nil {
		if m.templates, err = r.Repeated(*with.Templates); err != nil {
			return nil, err
		}
		if m.templates.Dataset != dataset {
			return nil, invalid("templates") // a search elsewhere says nothing here
		}
	}
	for i := range m.set.Steps {
		if err = r.ready(m, &m.set.Steps[i]); err != nil {
			return nil, err
		}
	}
	return m, r.translate(m)
}

func (r *Reader) ready(m *machine, x *Step) (err error) {
	switch x.Op {
	case Filter:
		m.asks[x.ID], err = x.Expr.compile()
	case Label:
		rule, err := load[Rule](r, "rule", *x.Rule)
		if err != nil {
			return err
		}
		m.rules[*x.Rule] = &rule
		if sha := rule.Authority.Script; sha != "" && m.scripts[sha] == nil {
			return refuse("script_receipt_missing:" + x.Rule.ID)
		}
		m.asks[x.ID], err = rule.Expr.compile()
		return err
	case Dedupe:
		if x.Same.Template && m.templates == nil {
			return refuse("templates_missing")
		}
		if x.Same.Identity == nil {
			return nil
		}
		same, err := load[coding.Identity](r, "identity", *x.Same.Identity)
		if err != nil {
			return err
		}
		if same.Dataset != m.dataset {
			return refuse("identity_of_other_dataset")
		}
		of, out := map[string]string{}, map[string]bool{}
		for _, g := range same.Groups {
			for _, item := range g.Members {
				if g.Decision == coding.Merge {
					of[item] = g.Members[0]
				}
				out[item] = g.Decision == coding.Exclude
			}
		}
		m.groups[x.ID], m.excluded[x.ID] = of, out
	}
	return err
}

// translate finds the definition that the labels are given under, and checks that
// every label of the rules has a meaning there.
func (r *Reader) translate(m *machine) (err error) {
	m.target = m.set.Definition
	q := m.mapping
	if q == nil {
		if m.target.Study != r.Study {
			return refuse("mapping_missing")
		}
		m.own, err = r.Definition(m.target)
		return err
	}
	if q.From != m.set.Definition || q.To == q.From || q.To.Study != r.Study {
		return invalid("mapping")
	}
	if blank(q.Reason) {
		return refuse("reason_missing")
	}
	from, err := load[coding.Definition](r, "definition", q.From)
	if err != nil {
		return err
	}
	if m.own, err = r.Definition(q.To); err != nil {
		return err
	}
	m.target = q.To
	known := func(d *coding.Definition, label string) bool {
		return slices.ContainsFunc(d.Labels, func(l coding.Label) bool { return l.ID == label })
	}
	for a, b := range q.Map {
		if !known(&from, a) || !known(&m.own, b) {
			return invalid("mapping")
		}
	}
	missing := []string{}
	need := func(label string) {
		if reason := "mapping_missing:" + label; q.Map[label] == "" && !slices.Contains(missing, reason) {
			missing = append(missing, reason)
		}
	}
	for _, x := range m.set.Steps {
		list := []Assign{}
		if x.Expr != nil {
			x.Expr.labels(need)
		}
		if x.Rule != nil {
			rule := m.rules[*x.Rule]
			rule.Expr.labels(need)
			for _, a := range rule.Assign {
				if need(a.Label); q.Map[a.Label] != "" {
					list = append(list, m.mapped(a))
				}
			}
		}
		for _, a := range list { // two labels can become one here
			if err := assignable(&m.own, []Assign{a}); err != nil {
				return err
			}
		}
	}
	if slices.Sort(missing); len(missing) > 0 {
		return refuse(missing...)
	}
	return nil
}

// labels names those that a condition asks about.
func (e *Expr) labels(each func(string)) {
	for i := range e.All {
		e.All[i].labels(each)
	}
	for i := range e.Any {
		e.Any[i].labels(each)
	}
	if e.Not != nil {
		e.Not.labels(each)
	}
	if e.Label != "" {
		each(e.Label)
	}
}

// mapped gives an assignment the label that it has here. A definition without
// roles does not ask for them.
func (m *machine) mapped(a Assign) Assign {
	if m.mapping == nil {
		return a
	}
	if a.Label = m.mapping.Map[a.Label]; !m.own.Roles {
		a = Assign{Label: a.Label}
	}
	return a
}

// passing is an item on its way through the steps.
type passing struct {
	subject
	place  *Place
	old    *coding.State
	claims coding.Labels // so far, as this study calls them
	clash  []string      // labels for which two rules say different things
}

func (p *passing) leave(step int, destination string) *Place {
	p.place.Destination, p.place.Left = destination, step
	return p.place
}

// run passes the items of a dataset through some steps, in this order.
func (m *machine) run(steps []Step) (*Execution, error) {
	out := &Execution{Steps: []Stage{}, Counts: map[string]int{}, Items: make([]Place, len(m.frame.Items))}
	excepted := m.exceptions()
	on := []*passing{}
	for i, x := range m.frame.Items {
		p := &passing{place: &out.Items[i], old: m.log.State(x.ID, m.target)}
		if p.place.Item = x.ID; p.old != nil && p.old.Status == coding.Labelled {
			p.place.Was = p.old.Labels.IDs()
		}
		p.subject = m.subject(p, x)
		if m.enter(p, excepted) {
			on = append(on, p)
		}
	}
	for i := range steps {
		n := i + 1
		in := len(on)
		m.step(&steps[i], n, on)
		on = slices.DeleteFunc(on, func(p *passing) bool { return p.place.Destination != "" })
		out.Steps = append(out.Steps, Stage{steps[i].ID, steps[i].Op, in, len(on)})
	}
	for _, p := range on {
		if err := m.settle(p, len(steps)+1); err != nil {
			return nil, err
		}
	}
	for _, d := range destinations {
		out.Counts[d] = 0
	}
	for i := range out.Items {
		out.Counts[out.Items[i].Destination]++
	}
	return out, nil
}

func (m *machine) subject(p *passing, x *coding.Item) subject {
	return subject{x, func() ([]string, bool) { return m.found(x) }, func(label string) Truth { return m.labelled(p, label) }}
}

func (m *machine) found(x *coding.Item) ([]string, bool) {
	if m.templates == nil {
		return nil, false
	}
	return m.templates.Captures[x.Capture.ID], true
}

// labelled asks for a label by the name that the ruleset has for it. What an
// earlier step gave the item counts beside what it already is.
func (m *machine) labelled(p *passing, label string) Truth {
	if m.mapping != nil {
		label = m.mapping.Map[label]
	}
	switch {
	case slices.Contains(p.claims.IDs(), label):
		return Yes
	case p.place == nil || p.place.Was == nil:
		return Unknown
	}
	return truth(slices.Contains(p.place.Was, label))
}

func (m *machine) exceptions() map[string]*Exception {
	out := map[string]*Exception{}
	for _, x := range m.set.Steps {
		if x.Rule == nil {
			continue
		}
		rule := m.rules[*x.Rule]
		for i, e := range rule.Exceptions {
			if e.Dataset == m.dataset && out[e.Item] == nil {
				out[e.Item] = &rule.Exceptions[i]
			}
		}
	}
	return out
}

// enter looks at the scope and the exceptions, before any step.
func (m *machine) enter(p *passing, excepted map[string]*Exception) bool {
	if why := slices.DeleteFunc(m.own.Judgeable(p.Item), func(w string) bool { return w == textMissing }); len(why) > 0 {
		p.leave(0, OutOfScope).Reasons = why
		return false
	}
	is := m.set.Scope.has(p.Item)
	if is.is != No {
		is = within(is, m.scopes, p.Item)
	}
	switch is.is {
	case No:
		p.leave(0, OutOfScope).Reasons = is.missing
		return false
	case Unknown:
		p.leave(0, Ambiguous).Missing = is.missing
		return false
	}
	if e := excepted[p.ID]; e != nil {
		at := p.leave(0, Excepted)
		at.With, at.Reasons = withRule, []string{e.Reason}
		return false
	}
	return true
}

const textMissing = "text_missing" // a step can still take such an item out

// within asks for any of several scopes in addition to what is known.
func within(own verdict, list []Scope, x *coding.Item) verdict {
	best := verdict{is: No}
	for i := range list {
		v := list[i].has(x)
		if v.is == Yes {
			return own
		}
		if v.is == Unknown || best.is == No {
			best = v
		}
	}
	if best.is == Unknown {
		best.missing = append(best.missing, own.missing...)
		slices.Sort(best.missing)
		best.missing = slices.Compact(best.missing)
	}
	return best
}

func (m *machine) step(x *Step, n int, on []*passing) {
	switch x.Op {
	case Filter:
		for _, p := range on {
			switch v := m.asks[x.ID](p.subject); {
			case v.is == Unknown:
				p.leave(n, Ambiguous).Missing = v.missing
			case (v.is == Yes) == (x.OnTrue == "drop"):
				p.leave(n, Filtered).Reasons = []string{x.Reason}
			}
		}
	case Dedupe:
		m.merge(x, n, on)
	case Label:
		for _, p := range on {
			m.label(x, n, p)
		}
	}
}

// merge leaves one item of each group.
func (m *machine) merge(x *Step, n int, on []*passing) {
	of, order := map[string][]*passing{}, []string{}
	for _, p := range on {
		group, missing := m.group(x, p)
		switch {
		case m.excluded[x.ID][p.ID]:
			p.leave(n, Filtered).Reasons = []string{"identity_excluded"}
		case len(missing) > 0:
			p.leave(n, Ambiguous).Missing = missing
		case group != "":
			if of[group] == nil {
				order = append(order, group)
			}
			of[group] = append(of[group], p)
		}
	}
	for _, g := range order {
		first := slices.MinFunc(of[g], func(a, b *passing) int { return x.Representative.compare(a.Item, b.Item) })
		for _, p := range of[g] {
			if p != first {
				p.leave(n, Merged).Representative = first.ID
			}
		}
	}
}

// group names what an item is the same as, or nothing if it stands for itself.
func (m *machine) group(x *Step, p *passing) (group string, missing []string) {
	switch {
	case x.Same.Identity != nil:
		return m.groups[x.ID][p.ID], nil
	case x.Same.Template:
		list, _ := m.found(p.Item)
		return strings.Join(list, " "), nil
	}
	values := []string{}
	for _, f := range x.Same.Fields {
		v := value(p.Item, f)
		if values = append(values, v); v == "" {
			missing = append(missing, lacksField+f)
		}
	}
	b, _ := json.Marshal(values) // so that no two lists of values look the same
	return string(b), missing
}

var decimal = regexp.MustCompile(`^[+-]?[0-9]{1,100}(\.[0-9]{1,100})?$`)

// compare orders two items by a column: numbers by their size and before all
// other words, and an item without a value after all that have one.
func (r *Representative) compare(a, b *coding.Item) int {
	x, y := value(a, r.Field), value(b, r.Field)
	c := 0
	p, q := decimal.MatchString(x), decimal.MatchString(y)
	switch {
	case x == "" && y != "":
		return 1
	case x != "" && y == "":
		return -1
	case p && q:
		m, _ := new(big.Rat).SetString(x)
		n, _ := new(big.Rat).SetString(y)
		c = m.Cmp(n)
	case p != q:
		if c = 1; p {
			c = -1
		}
	default:
		c = strings.Compare(x, y)
	}
	if r.Order == "desc" {
		c = -c
	}
	return cmp.Or(c, strings.Compare(a.ID, b.ID))
}

// label gives an item the labels of one rule, if it hits. They are given for good
// only when the item went through all steps.
func (m *machine) label(x *Step, n int, p *passing) {
	rule := m.rules[*x.Rule]
	v := m.asks[x.ID](p.subject)
	claims := coding.Labels{}
	if out := m.scripts[rule.Authority.Script]; out != nil {
		if v, claims = m.told(out[p.ID]); v.is == Unknown {
			p.leave(n, Ambiguous).Reasons = v.missing
			return
		}
	} else if v.is == Yes {
		claims = m.claims(rule, p.Item, v)
	}
	switch v.is {
	case Unknown:
		p.leave(n, Ambiguous).Missing = v.missing
	case Yes:
		p.place.Rules = append(p.place.Rules, *x.Rule)
		p.add(claims)
		for _, c := range m.own.Broken(p.claims.IDs()) {
			if c.Kind == exclusive { // no later label can mend this
				p.clash = append(p.clash, c.String())
			}
		}
		if len(p.clash) > 0 {
			m.against(p, n)
		}
	}
}

func (m *machine) claims(rule *Rule, x *coding.Item, v verdict) coding.Labels {
	out := coding.Labels{}
	list, count := evidence(x.Text, v.at)
	for _, a := range rule.Assign {
		a = m.mapped(a)
		c := a.claim(&m.own, list...)
		c.Count = count
		out = append(out, c)
	}
	return out
}

// add joins new labels with those that there are. Where two rules give the same
// one, the places of both are kept.
func (p *passing) add(list coding.Labels) {
	for _, c := range list {
		i := slices.IndexFunc(p.claims, func(x coding.LabelClaim) bool { return x.Label == c.Label })
		if i < 0 {
			p.claims = append(p.claims, c)
			continue
		}
		x := &p.claims[i]
		if (x.Roles == nil) != (c.Roles == nil) || x.Roles != nil && *x.Roles != *c.Roles {
			p.clash = append(p.clash, "roles:"+c.Label)
			continue
		}
		spans := slices.Clone(x.Spans)
		for _, e := range c.Spans {
			if !slices.Contains(spans, e) {
				spans = append(spans, e)
			}
		}
		slices.SortFunc(spans, func(a, b coding.Evidence) int { return cmp.Or(a.Span[0]-b.Span[0], a.Span[1]-b.Span[1]) })
		x.Spans, x.Count = spans, max(x.Count, c.Count, len(spans))
	}
}

func (m *machine) against(p *passing, n int) {
	at := p.leave(n, Conflict)
	slices.Sort(p.clash)
	at.With, at.Reasons, at.Labels = withRule, slices.Compact(p.clash), p.claims
}

// settle decides about an item that went through all steps. What the researcher
// said about it stands, whatever the rules found.
func (m *machine) settle(p *passing, n int) error {
	if len(p.claims) == 0 {
		p.leave(n, NoMatch)
		return nil
	}
	for _, c := range m.own.Broken(p.claims.IDs()) {
		p.clash = append(p.clash, c.String())
	}
	if len(p.clash) > 0 {
		m.against(p, n)
		return nil
	}
	if err := coding.ValidateLabels(&m.own, p.Item, p.claims); err != nil {
		var no *refused
		if !errors.As(err, &no) {
			return err
		}
		p.leave(n, Ambiguous).Reasons = no.Reasons
		return nil
	}
	with, same := standing(p.old, p.claims)
	switch {
	case with == "":
		p.leave(n, Applied)
	case same:
		p.leave(n, Excepted)
	default:
		p.leave(n, Conflict)
	}
	p.place.With, p.place.Labels = with, p.claims
	return nil
}

// standing says how the word of the researcher stands against some labels, if
// there is one. What a rule gave is not their word, unless they locked it.
func standing(x *coding.State, claims coding.Labels) (with string, same bool) {
	switch {
	case x == nil:
		return "", false
	case x.Locked != nil:
		with = withLocked
	case x.Rule != nil:
		return "", false
	case x.Status == coding.Returned:
		return withReturned, false
	default:
		with = withJudged
	}
	return with, x.Labels != nil && alike(x.Labels, claims)
}

// alike compares labels with who says them and how, and not where.
func alike(a, b coding.Labels) bool {
	short := func(l coding.Labels) []string {
		out := []string{}
		for _, c := range l {
			s := c.Label
			if c.Roles != nil {
				s += "\x00" + c.Roles.Speaker + "\x00" + c.Roles.Stance
			}
			out = append(out, s)
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(short(a), short(b))
}
