package causal

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

type Level struct {
	ID        string `json:"id"`
	Operation string `json:"operation"`
	Element   string `json:"element"`
}

// Treatment is a factor of the design. Only a manipulated one makes groups.
type Treatment struct {
	Node   string  `json:"node"`
	Kind   string  `json:"kind"`
	Levels []Level `json:"levels"`
}

type Planned struct {
	ID       string         `json:"id"`
	Elements []string       `json:"elements"`
	Weights  map[string]int `json:"weights"`
	Failure  string         `json:"failure"`
}

type Step struct {
	Measure string `json:"measure"`
	When    string `json:"when"`
}

// Design is what the researcher, or an assistant, writes. The groups follow
// from the manipulated levels. Dropped names those that the design leaves out.
type Design struct {
	Edges           []string    `json:"edges"`
	Measures        []refs.Ref  `json:"measures"`
	Factors         []Treatment `json:"factors"`
	Dropped         []string    `json:"dropped"`
	Contrasts       []Planned   `json:"planned_contrasts"`
	OrderConditions [][]string  `json:"order_conditions"`
	Timing          []Step      `json:"timing"`
	Rule            struct {
		Text string `json:"text"`
		Test string `json:"test"` // of discriminant validity
	} `json:"judgment_rule"`
}

// Verdict is a judgment of the researcher on something that has a basis.
type Verdict struct {
	State    string    `json:"state"`
	Basis    *refs.Ref `json:"basis"`
	Decision *refs.Ref `json:"decision"`
}

// Seen is which results had been shown when the rule was written. It never
// changes, so nobody can make a rule look earlier than it is.
type Seen struct {
	State   string     `json:"state"` // complete or gap
	FromSeq int        `json:"from_seq"`
	ToSeq   int        `json:"to_seq"`
	Runs    []refs.Ref `json:"runs"`
}

type Rule struct {
	Text      string `json:"text"`
	OnMissing string `json:"on_missing"`
	// Test tells the two mediators apart, and Discriminant is its outcome.
	Test          string     `json:"test"`
	Discriminant  Verdict    `json:"discriminant"`
	OrderEvidence Verdict    `json:"order_evidence"`
	SetAt         *time.Time `json:"set_at"`
	// SetSeq is the last line of the activity log when the rule was written, so
	// that anybody can check Seen again.
	SetSeq *int  `json:"set_seq"`
	Seen   *Seen `json:"seen"`
}

type SampleSize struct {
	N        *int      `json:"n"`
	Decision *refs.Ref `json:"decision"`
}

// Experiment is a draft that pins the versions of its model and measures.
type Experiment struct {
	Schema          string      `json:"schema"`
	Model           refs.Ref    `json:"model"`
	Edges           []string    `json:"edges"`
	Measures        []refs.Ref  `json:"measures"`
	Factors         []Treatment `json:"factors"`
	Groups          []string    `json:"groups"`
	Contrasts       []Planned   `json:"planned_contrasts"`
	OrderConditions [][]string  `json:"order_conditions"`
	Timing          []Step      `json:"timing"`
	Rule            Rule        `json:"judgment_rule"`
	Sample          SampleSize  `json:"sample"`
	library.Origin
}

// Event is a line of the activity log of a study, in order.
type Event struct {
	Seq  int
	Kind string    // CoverageStarted, ResultShown or anything else
	Run  *refs.Ref // of a result that was shown
	// Older says that runs existed before the coverage started.
	Older bool
}

const (
	CoverageStarted = "coverage_started"
	ResultShown     = "result_shown"
)

// Activity reads the log of what was shown to the researcher. Whole is false
// when a line is damaged.
type Activity interface {
	Events(study refs.Study) (events []Event, whole bool, err error)
}

// seen takes the snapshot. A log that does not cover everything leaves a gap.
func (s *Store) seen(study refs.Study) (*Seen, error) {
	out := &Seen{State: "gap", Runs: []refs.Ref{}}
	if s.Activity == nil {
		return out, nil
	}
	events, whole, err := s.Activity.Events(study)
	if err != nil {
		return nil, err
	}
	for i, e := range events {
		whole = whole && (i == 0 || e.Seq == events[i-1].Seq+1)
		out.ToSeq = e.Seq
		switch {
		case e.Kind == CoverageStarted && out.FromSeq == 0:
			out.FromSeq = e.Seq
			whole = whole && !e.Older
		case e.Kind == ResultShown && e.Run == nil:
			whole = false // Nobody knows which result it was.
		case e.Kind == ResultShown && !slices.Contains(out.Runs, *e.Run):
			out.Runs = append(out.Runs, *e.Run)
		}
	}
	if whole && out.FromSeq > 0 {
		out.State = "complete"
	}
	return out, nil
}

type ExperimentRequest struct {
	library.Head
	Model refs.Ref `json:"model"`
	Design
}

// Drafted gives what came of a draft that was asked for before.
func (s *Store) Drafted(study refs.Study, by refs.Actor, q ExperimentRequest) (refs.Result, bool, error) {
	return s.Journal.Answered(request(study, by, q.RequestID, "experiment", q))
}

// SaveExperiment stores a draft. The size of the sample and the verdicts are
// not part of it: they have requests of their own.
func (s *Store) SaveExperiment(study refs.Study, by refs.Actor, q ExperimentRequest) (refs.Object, error) {
	done, err := s.write(study, by, q.RequestID, "experiment", q, func(r *reader, tx *refs.Tx) error {
		old, err := before[Experiment](r, q.Head, "experiment")
		if err != nil {
			return err
		}
		x, err := r.design(q.Model, q.Design, old)
		if err != nil {
			return err
		}
		if x.rewritten(old) {
			x.Rule.SetAt, x.Rule.SetSeq = new(tx.At()), nil
			if x.Rule.Seen, err = s.seen(study); err != nil {
				return err
			}
			if s.Activity != nil {
				x.Rule.SetSeq = &x.Rule.Seen.ToSeq
			}
		}
		if err = r.lapse(tx, q.Head, old.Rule, x.Rule); err != nil {
			return err
		}
		_, err = tx.Put("experiment", named(q.Head, "experiment"), q.BaseVersion, x)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return done.Outputs[0], nil
}

// rewritten says whether the rule counts as written now. The same words about
// something else are another rule.
func (x Experiment) rewritten(old Experiment) bool {
	return old.Rule.SetAt == nil || fs.Digest(x.meaning()) != fs.Digest(old.meaning())
}

type lapsed struct {
	kind     string
	old, now Verdict
}

// lapses finds the decisions on verdicts that a new draft does not have any more.
func (old Rule) lapses(now Rule) []lapsed {
	all := []lapsed{{"discriminant", old.Discriminant, now.Discriminant}, {"order_evidence", old.OrderEvidence, now.OrderEvidence}}
	return slices.DeleteFunc(all, func(v lapsed) bool { return v.old.Decision == nil || v.now.Decision != nil })
}

// lapse takes them back, so that none stands for what nobody judged.
func (r *reader) lapse(tx *refs.Tx, h library.Head, old, now Rule) error {
	for _, v := range old.lapses(now) {
		o, err := r.Latest("experiment", h.ID)
		if err != nil {
			return err
		}
		if _, err = r.decide(tx, refs.Decision{Kind: v.kind, Target: o.Ref, Reason: "检验对象已改变，原判定不再适用"}, v.now.State, ""); err != nil {
			return err
		}
	}
	return nil
}

func unordered(x []string) []string { return slices.Compact(sortedCopy(x)) }

// about is what a verdict on a draft was made for: the model, the measures, and
// which parts each contrast tests and each factor changes. The order of a list
// says nothing.
func (x Experiment) about() any {
	measures, tested, changed := []string{}, map[string][]string{}, map[string][]string{}
	for _, m := range x.Measures {
		measures = append(measures, refText(m))
	}
	for _, c := range x.Contrasts {
		tested[c.ID] = unordered(c.Elements)
	}
	for _, f := range x.Factors {
		for _, l := range f.Levels {
			changed[f.Node] = append(changed[f.Node], l.Element)
		}
		changed[f.Node] = unordered(changed[f.Node])
	}
	return []any{x.Model, unordered(measures), unordered(x.Edges), tested, changed}
}

// meaning is everything that says what the rule of a draft would decide on: what
// is done to which group, what is asked when, and what each contrast compares.
// The groups count by their levels, because their names follow the order of the
// factors.
func (x Experiment) meaning() any {
	groups, level := []string{}, map[string]string{}
	for _, g := range x.crossing() {
		if level[g.name] = fs.Digest(unordered(g.levels)); slices.Contains(x.Groups, g.name) {
			groups = append(groups, level[g.name])
		}
	}
	contrasts, factors, pages, timing := map[string]any{}, []string{}, []string{}, []string{}
	for _, c := range x.Contrasts {
		weights := map[string]int{}
		for g, w := range c.Weights {
			if w != 0 {
				weights[level[g]] = w
			}
		}
		contrasts[c.ID] = []any{weights, c.Failure}
	}
	for _, f := range x.Factors {
		levels := map[string]Level{}
		for _, l := range f.Levels {
			levels[l.ID] = l
		}
		factors = append(factors, fs.Digest([]any{f.Node, f.Kind, levels}))
	}
	for _, p := range x.OrderConditions {
		pages = append(pages, fs.Digest(p))
	}
	for _, s := range x.Timing {
		timing = append(timing, fs.Digest(s))
	}
	return []any{x.about(), x.Rule.Text, x.Rule.Test, unordered(groups), contrasts, unordered(factors), unordered(pages), unordered(timing)}
}

// design checks a draft against its model and works out the groups. A verdict
// does not pass on to a draft that is about something else.
func (r *reader) design(model refs.Ref, d Design, old Experiment) (Experiment, error) {
	x := Experiment{Schema: "ariadne.experiment-draft/v1", Model: model, Edges: list(d.Edges), Measures: list(d.Measures), Factors: list(d.Factors),
		Contrasts: list(d.Contrasts), OrderConditions: list(d.OrderConditions), Timing: list(d.Timing), Sample: old.Sample, Rule: old.Rule}
	other := old.Schema == "" || fs.Digest(x.about()) != fs.Digest(old.about())
	if other || d.Rule.Test != old.Rule.Test {
		x.Rule.Discriminant = Verdict{State: "untested"}
	}
	if other {
		x.Rule.OrderEvidence = Verdict{State: "unreviewed"}
	}
	x.Rule.Text, x.Rule.Test, x.Rule.OnMissing = d.Rule.Text, d.Rule.Test, Undetermined
	m, err := load[Model](r, "model", model)
	if err != nil {
		return x, err
	}
	if !Check(m).Executable() {
		return x, refuse(NotExecutable)
	}
	if blank(d.Rule.Text) {
		return x, invalid("judgment_rule.text")
	}
	if len(d.Edges) == 0 || slices.ContainsFunc(d.Edges, func(id string) bool { return m.edge(id) == nil }) {
		return x, invalid("edges")
	}
	measures := map[string]bool{}
	for _, ref := range d.Measures {
		if _, err = load[Measure](r, "measure", ref); err != nil {
			return x, err
		}
		measures[ref.ID] = true
	}
	for _, page := range d.OrderConditions {
		if slices.ContainsFunc(page, func(id string) bool { return !measures[id] }) {
			return x, invalid("order_conditions")
		}
	}
	for i, f := range d.Factors {
		// The groups and the digests know a factor by its variable.
		if slices.ContainsFunc(d.Factors[:i], func(o Treatment) bool { return o.Node == f.Node }) {
			return x, refuse("duplicate_factor")
		}
		if m.node(f.Node) == nil || !one(f.Kind, "manipulated", "measured") || f.Kind == "measured" && len(f.Levels) > 0 {
			return x, invalid("factors")
		}
		for i, l := range f.Levels {
			if !fs.ID(l.ID) || slices.ContainsFunc(f.Levels[:i], func(o Level) bool { return o.ID == l.ID }) || l.Element != "" && m.node(l.Element) == nil {
				return x, invalid("factors.levels")
			}
		}
	}
	all := groupNames(x.crossing())
	if len(slices.Compact(sortedCopy(all))) != len(all) {
		return x, refuse("group_names_clash")
	}
	x.Groups = without(all, d.Dropped)
	if len(x.Groups)+len(d.Dropped) != len(all) {
		return x, invalid("dropped")
	}
	for i, c := range d.Contrasts {
		if blank(c.ID) || slices.ContainsFunc(d.Contrasts[:i], func(o Planned) bool { return o.ID == c.ID }) {
			return x, invalid("planned_contrasts")
		}
		for group, w := range c.Weights {
			if !slices.Contains(all, group) || w < -1 || w > 1 {
				return x, invalid("planned_contrasts.weights")
			}
		}
		if slices.ContainsFunc(c.Elements, func(id string) bool { return m.edge(id) == nil && m.moderation(id) == nil }) {
			return x, invalid("planned_contrasts.elements")
		}
	}
	return x, nil
}

// group is one combination of manipulated levels, each with its variable.
type group struct {
	name   string
	levels []string
}

func groupNames(all []group) []string {
	out := []string{}
	for _, g := range all {
		out = append(out, g.name)
	}
	return out
}

// crossing lists every combination of the manipulated levels.
func (x Experiment) crossing() []group {
	out := []group{}
	for _, f := range x.Factors {
		if f.Kind != "manipulated" {
			continue
		}
		next := []group{}
		for _, l := range f.Levels {
			if len(out) == 0 {
				next = append(next, group{l.ID, []string{fs.Digest([]string{f.Node, l.ID})}})
			}
		}
		for _, g := range out {
			for _, l := range f.Levels {
				next = append(next, group{g.name + "-" + l.ID, append(slices.Clone(g.levels), fs.Digest([]string{f.Node, l.ID}))})
			}
		}
		out = next
	}
	return out
}

// Draft is an experiment with everything that follows from it today.
type Draft struct {
	Ref                 refs.Ref   `json:"ref"`
	Experiment          Experiment `json:"experiment"`
	MissingGroups       []string   `json:"missing_groups"`
	MissingContrasts    []string   `json:"missing_contrasts"`
	IncompleteFactorial bool       `json:"incomplete_factorial"`
	Incomplete          []Finding  `json:"incomplete"`
	Notes               []string   `json:"notes"`
	// Timing is when the rule was written: before, after or unknown.
	Timing string `json:"timing"`
	// Order stays undetermined until both verdicts allow it, whatever the
	// estimates say.
	Order string `json:"order"`
}

// Draft reads the version of an experiment that ref names.
func (s *Store) Draft(ref refs.Ref) (d Draft, err error) {
	err = s.read(ref.Study, func(r *reader) error {
		if d.Experiment, err = load[Experiment](r, "experiment", ref); err != nil {
			return err
		}
		d.Ref = ref
		return r.draft(&d)
	})
	return d, err
}

func (r *reader) draft(d *Draft) (err error) {
	x := d.Experiment
	d.MissingGroups = without(groupNames(x.crossing()), x.Groups)
	d.IncompleteFactorial = len(d.MissingGroups) > 0
	d.MissingContrasts, d.Incomplete, d.Notes = []string{}, []Finding{}, []string{}
	add := func(element, code string) { d.Incomplete = append(d.Incomplete, Finding{Element: element, Code: code}) }
	for _, f := range x.Factors {
		if f.Kind == "manipulated" && len(f.Levels) < 2 {
			add(f.Node, "no_levels")
		}
		for _, l := range f.Levels {
			if blank(l.Operation) {
				add(f.Node+"."+l.ID, "no_operation")
			}
			if l.Element == "" {
				add(f.Node+"."+l.ID, "no_element")
			}
		}
	}
	if len(x.Contrasts) == 0 {
		add("planned_contrasts", "no_contrast")
	}
	for _, c := range x.Contrasts {
		if blank(c.Failure) {
			add(c.ID, "no_failure")
		}
		if len(c.Elements) == 0 {
			add(c.ID, "no_element")
		}
		if len(c.Weights) == 0 {
			add(c.ID, "no_weights")
		}
		if slices.ContainsFunc(d.MissingGroups, func(g string) bool { return c.Weights[g] != 0 }) {
			d.MissingContrasts = append(d.MissingContrasts, c.ID)
		}
	}
	if len(x.OrderConditions) > 1 {
		d.Notes = append(d.Notes, "题序对调能检查测量次序的影响，不能证明心理发生的先后")
	}
	if d.Order, err = r.order(x.Rule); err != nil {
		return err
	}
	d.Timing, err = r.timing(x)
	return err
}

func (r *reader) order(rule Rule) (string, error) {
	if rule.Discriminant.State != "pass" || rule.OrderEvidence.State != Sufficient {
		return Undetermined, nil
	}
	for _, v := range []Verdict{rule.Discriminant, rule.OrderEvidence} {
		if v.Basis == nil {
			return Undetermined, nil
		}
		var no *library.Refused
		if err := r.usable(*v.Basis); errors.As(err, &no) {
			return Undetermined, nil
		} else if err != nil {
			return Undetermined, err
		}
	}
	return Supported, nil
}

// usable refuses the basis of a verdict that no longer holds, of whatever kind.
func (r *reader) usable(ref refs.Ref) error {
	switch ref.Kind {
	case "passage":
		return r.admissible(ref, "", library.Parts{})
	case "claim":
		c, err := r.library().Claim(ref)
		if err != nil {
			return err
		}
		all := library.Parts{}
		for i := range c.Passages {
			all.Passages = append(all.Passages, i)
		}
		for i := range c.Statistics {
			all.Statistics = append(all.Statistics, i)
		}
		return r.admissible(ref, "background", all)
	case "source":
		states, err := r.library().States(r.Study, []refs.Ref{ref})
		if err == nil && states[ref] != library.Active {
			err = refuse("source_" + states[ref])
		}
		return err
	case "run":
		if _, err := r.run(ref); err != nil {
			return refuse("run_unavailable")
		}
		return nil
	}
	_, err := r.Resolve(ref)
	return err
}

// timing compares the snapshot with what is known about the runs today. A later
// link can only make the answer worse.
func (r *reader) timing(x Experiment) (string, error) {
	seen := x.Rule.Seen
	if seen == nil {
		return Unknown, nil
	}
	columns := []*ColumnAt{}
	for _, ref := range x.Measures {
		m, err := load[Measure](r, "measure", ref)
		if err != nil {
			return "", err
		}
		if m.Column != nil {
			columns = append(columns, m.Column)
		}
	}
	linked, err := r.linkedTo(x)
	if err != nil {
		return "", err
	}
	known := seen.State == "complete"
	for _, ref := range seen.Runs {
		if linked[ref] {
			return "after", nil
		}
		// A run that may no longer be used was still seen.
		run, err := r.run(ref)
		if err != nil || run.Estimate == nil {
			known = false
			continue
		}
		s := run.Estimate.Settings
		for _, name := range factors(append([]string{s.Outcome}, s.Terms...)) {
			for _, c := range columns {
				switch run.reads(name, c) {
				case Yes:
					return "after", nil
				case Unknown:
					known = false
				}
			}
		}
	}
	if !known {
		return Unknown, nil
	}
	return "before", nil
}

// linkedTo lists the runs that anybody linked to a part that the draft tests, in
// its model or in one that this was made from. A part is known by its place: an
// arrow that was drawn anew is still the same one under another name, also when
// its variables were made anew, and one that only took the name over is not.
func (r *reader) linkedTo(x Experiment) (map[refs.Ref]bool, error) {
	mine, err := load[Model](r, "model", x.Model)
	if err != nil {
		return nil, err
	}
	tested, places, out := x.elements(), map[string]bool{}, map[refs.Ref]bool{}
	for id, place := range mine.places(false) {
		if slices.Contains(tested, id) {
			places[place] = true
		}
	}
	for at := &x.Model; at != nil; {
		all, err := r.links(at.ID)
		if err != nil {
			return nil, err
		}
		for _, l := range all {
			if l.Kind != "run" || out[l.Ref] {
				continue
			}
			m, err := load[Model](r, "model", l.Model)
			if err != nil {
				return nil, err
			}
			at := m.places(false)
			out[l.Ref] = slices.ContainsFunc(l.Elements, func(id string) bool {
				// A moderation that is on no arrow has no place, only its name.
				v, w := m.moderation(id), mine.moderation(id)
				waits := v != nil && w != nil && (m.on(v) == nil || mine.on(w) == nil)
				return places[at[id]] || waits && slices.Contains(tested, id)
			})
		}
		id := at.ID
		for at != nil && at.ID == id {
			m, err := load[Model](r, "model", *at)
			if err != nil {
				return nil, err
			}
			if at = nil; m.Parent != nil {
				at = &m.Parent.Ref
			}
		}
	}
	return out, nil
}

type SampleRequest struct {
	library.Head
	N      int    `json:"n"`
	Reason string `json:"reason"`
}

// SetSample records how many the researcher will recruit. Nothing else can.
func (s *Store) SetSample(study refs.Study, by refs.Actor, q SampleRequest) (refs.Object, error) {
	if q.N < 1 {
		return refs.Object{}, invalid("n")
	}
	return s.settle(study, by, q.Head, "sample_n", q, q.Reason, q.N, nil, func(x *Experiment, d refs.Ref) { x.Sample = SampleSize{&q.N, &d} })
}

// VerdictRequest names its answer apart from the members that only the core
// writes. Any request with a verdict in one of those is refused.
type VerdictRequest struct {
	library.Head
	Matter   string    `json:"matter"` // discriminant or order_evidence
	Judgment string    `json:"judgment"`
	Basis    *refs.Ref `json:"basis"`
	Reason   string    `json:"reason"`
}

// SetVerdict records whether the mediators are distinct, or whether a passage
// shows their order. Neither follows from how significant an estimate is.
func (s *Store) SetVerdict(study refs.Study, by refs.Actor, q VerdictRequest) (refs.Object, error) {
	states := map[string][]string{"discriminant": {"pass", "fail", "untested"}, "order_evidence": {Sufficient, "insufficient", "unreviewed"}}[q.Matter]
	if !slices.Contains(states, q.Judgment) {
		return refs.Object{}, invalid("judgment")
	}
	// Taking a verdict back rests on nothing.
	if q.Basis == nil && by.IsResearcher() && !one(q.Judgment, "untested", "unreviewed") {
		return refs.Object{}, &refs.FieldError{Fields: []string{"basis"}}
	}
	return s.settle(study, by, q.Head, q.Matter, q, q.Reason, q.Judgment, q.Basis, func(x *Experiment, d refs.Ref) {
		v := Verdict{q.Judgment, q.Basis, &d}
		if q.Matter == "discriminant" {
			x.Rule.Discriminant = v
		} else {
			x.Rule.OrderEvidence = v
		}
	})
}

func (s *Store) settle(study refs.Study, by refs.Actor, h library.Head, kind string, body any, reason string, value any, basis *refs.Ref, set func(*Experiment, refs.Ref)) (refs.Object, error) {
	done, err := s.write(study, by, h.RequestID, kind, body, func(r *reader, tx *refs.Tx) error {
		o, err := r.Latest("experiment", h.ID)
		if err != nil {
			return err
		}
		if o.Ref.Version != h.BaseVersion {
			return &refs.Stale{Latest: o}
		}
		x, err := refs.Read[Experiment](o)
		if err != nil {
			return err
		}
		d := refs.Decision{Kind: kind, Target: o.Ref, Reason: reason}
		if basis != nil {
			if d.Basis = []refs.Ref{*basis}; kind == "order_evidence" {
				err = r.quoted(basis, nil)
			} else if _, err = r.Resolve(*basis); err == nil {
				err = r.usable(*basis)
			}
			if err != nil {
				return err
			}
		}
		decision, err := r.decide(tx, d, value, "")
		if err != nil {
			return err
		}
		set(&x, decision)
		_, err = tx.Put("experiment", h.ID, h.BaseVersion, x)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return done.Outputs[0], nil
}

// decide stores a decision in place of the standing one. When an object has
// several of a kind, part is the member of the value that tells them apart.
func (r *reader) decide(tx *refs.Tx, d refs.Decision, value any, part string) (refs.Ref, error) {
	raw, err := encode(value)
	if err != nil {
		return refs.Ref{}, err
	}
	d.Value = raw
	var same func(json.RawMessage) bool
	if part != "" {
		mine := member(raw, part)
		same = func(other json.RawMessage) bool { return member(other, part) == mine }
	}
	old, err := r.Standing(d.Kind, d.Target, same)
	if err != nil {
		return refs.Ref{}, err
	}
	if old != nil {
		d.Supersedes = &old.Ref.ID
	}
	return tx.Decide(d, same)
}

func member(raw json.RawMessage, name string) string {
	var x map[string]string
	if json.Unmarshal(raw, &x) != nil {
		return ""
	}
	return strings.TrimSpace(x[name])
}
