package ruleset

import (
	"cmp"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Explanation says why an item is what it is: what each ruleset that ran on its
// dataset made of it, and what it is now. To return it to undetermined is a
// judgment about this one item, which teaches no rule anything.
type Explanation struct {
	Dataset refs.Ref   `json:"dataset"`
	Item    string     `json:"item"`
	Runs    []Account  `json:"runs"`
	Unread  []refs.Ref `json:"unread"` // runs that are damaged, so nobody knows what they made of it
}

// Account is the part of one run.
type Account struct {
	Ruleset    refs.Ref    `json:"ruleset"`
	Run        refs.Ref    `json:"run"`
	Definition refs.Ref    `json:"definition"`
	Mapping    *Stated     `json:"mapping"`
	Note       string      `json:"note"` // that the ruleset was withdrawn
	Place      Place       `json:"place"`
	Rules      []Reasoning `json:"rules"` // by their priority
	Now        *Old        `json:"now"`
}

// Reasoning is what one rule found in the item.
type Reasoning struct {
	Rule      refs.Ref  `json:"rule"`
	Text      string    `json:"text"`
	Priority  int       `json:"priority"`
	Step      int       `json:"step"`
	Authority Authority `json:"authority"` // if it is a script, the clauses did not decide
	Reached   bool      `json:"reached"`   // whether the item came as far as this step
	Hit       bool      `json:"hit"`
	// Labels are those that this step gave.
	Labels  coding.Labels `json:"labels"`
	Clauses []Clause      `json:"clauses"` // none if nobody asked them
	// Exception is the word of the researcher that takes the item out of the rule.
	Exception *Exception `json:"exception"`
}

// Clause is a condition of a rule with what it rests on, or lacks.
type Clause struct {
	Expr    Expr              `json:"expr"`
	Is      Truth             `json:"is"`
	Quotes  []coding.Evidence `json:"quotes"`
	Missing []string          `json:"missing"`
}

// sources lists the studies whose rulesets ran in a study.
func (s *Store) sources(study refs.Study) (out []refs.Study, err error) {
	err = s.Read(study, nil, func(r *Reader) error {
		all, err := r.every("rule_run")
		out = []refs.Study{}
		for _, x := range all {
			if !slices.Contains(out, x.Ruleset.Study) {
				out = append(out, x.Ruleset.Study)
			}
		}
		return err
	})
	return out, err
}

func (s *Store) Explain(study refs.Study, by refs.Actor, dataset refs.Ref, item string) (out *Explanation, err error) {
	from, err := s.sources(study)
	if err != nil {
		return nil, err
	}
	err = s.show(study, by, from, func(r *Reader) ([]part, error) {
		f, err := r.Frame(dataset)
		if err != nil {
			return nil, err
		}
		x, err := f.Item(item)
		if err != nil {
			return nil, err
		}
		out = &Explanation{dataset, item, []Account{}, []refs.Ref{}}
		here := func(b Stored) bool { // one that ran just now is for the next question
			return *b.Dataset == dataset && slices.Contains(append(from, study), b.Ruleset.Study)
		}
		err = r.runs(here, &out.Unread, func(ref refs.Ref, b *Run) error {
			a, err := r.account(ref, b, x)
			if err == nil {
				out.Runs = append(out.Runs, a)
			}
			return err
		})
		return []part{{shown: out}}, err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// account reads what a run wrote down about an item. It asks no condition again: an
// earlier step could have given a label that nobody has heard of since.
func (r *Reader) account(ref refs.Ref, b *Run, x *coding.Item) (Account, error) {
	view, err := r.Batch(b.Ruleset, b.Dataset)
	if err != nil {
		return Account{}, err
	}
	l, err := r.Log(b.Dataset)
	if err != nil {
		return Account{}, err
	}
	i := slices.IndexFunc(b.Items, func(p Place) bool { return p.Item == x.ID })
	if i < 0 {
		return Account{}, refs.ErrDamaged
	}
	out := Account{Ruleset: b.Ruleset, Run: ref, Definition: b.Definition, Mapping: b.Mapping, Note: view.Note, Place: b.Items[i],
		Rules: []Reasoning{}, Now: before(l.State(x.ID, b.Definition))}
	for k, s := range b.Steps {
		if s.Rule == nil {
			continue
		}
		rule, err := load[Rule](r, "rule", *s.Rule)
		if err != nil {
			return out, err
		}
		a := Reasoning{Rule: *s.Rule, Text: rule.Text, Priority: rule.Priority, Step: k + 1, Authority: rule.Authority,
			Reached: out.Place.Left > k, Hit: slices.Contains(out.Place.Rules, *s.Rule), Clauses: []Clause{}}
		for i, e := range rule.Exceptions {
			if e.Dataset == b.Dataset && e.Item == x.ID {
				a.Exception = &rule.Exceptions[i]
			}
		}
		if a.Reached {
			a.Labels, a.Clauses = out.Place.found(k+1, &rule)
		}
		out.Rules = append(out.Rules, a)
	}
	slices.SortStableFunc(out.Rules, func(a, b Reasoning) int { return cmp.Or(b.Priority-a.Priority, a.Step-b.Step) })
	return out, nil
}

// found reads what a step gave the item and what the clauses of its rule came to.
// A script has none.
func (p *Place) found(step int, rule *Rule) (coding.Labels, []Clause) {
	at, out := Finding{}, []Clause{}
	if i := slices.IndexFunc(p.Findings, func(f Finding) bool { return f.Step == step }); i >= 0 {
		at = p.Findings[i]
	}
	if rule.Authority.Script != "" {
		return at.Labels, out
	}
	list, _, _ := rule.Expr.clauses()
	for i, e := range list {
		c := Clause{e, No, []coding.Evidence{}, []string{}}
		if i < len(at.Clauses) {
			h := at.Clauses[i]
			c.Is, c.Quotes, c.Missing = h.Is, append(c.Quotes, h.Quotes...), append(c.Missing, h.Missing...)
		}
		out = append(out, c)
	}
	return at.Labels, out
}
