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
	Dataset refs.Ref  `json:"dataset"`
	Item    string    `json:"item"`
	Runs    []Account `json:"runs"`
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
	Clauses   []Clause  `json:"clauses"`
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
		out = []refs.Study{}
		return r.runs(func(_ refs.Ref, x *Run) error {
			if !slices.Contains(out, x.Ruleset.Study) {
				out = append(out, x.Ruleset.Study)
			}
			return nil
		})
	})
	return out, err
}

func (s *Store) Explain(study refs.Study, by refs.Actor, dataset refs.Ref, item string) (out *Explanation, err error) {
	from, err := s.sources(study)
	if err != nil {
		return nil, err
	}
	err = s.showing(study, by, from, func(r *Reader) ([]answer, error) {
		f, err := r.Frame(dataset)
		if err != nil {
			return nil, err
		}
		x, err := f.Item(item)
		if err != nil {
			return nil, err
		}
		out = &Explanation{dataset, item, []Account{}}
		told := []answer{}
		err = r.runs(func(ref refs.Ref, b *Run) error {
			if b.Dataset != dataset || !slices.Contains(append(from, study), b.Ruleset.Study) {
				return nil // one that ran just now is for the next question
			}
			a, err := r.account(ref, b, x)
			if err != nil {
				return err
			}
			if a.Place.tells() {
				told = append(told, answer{dataset, b.Definition, b.Ruleset, []string{item}})
			}
			out.Runs = append(out.Runs, a)
			return nil
		})
		return told, err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// account goes through the steps with one item once more. What the item was before
// the run is in its place, so it comes to what it came to then.
func (r *Reader) account(ref refs.Ref, b *Run, x *coding.Item) (Account, error) {
	view, err := r.Batch(b.Ruleset, b.Dataset)
	if err != nil {
		return Account{}, err
	}
	out := Account{Ruleset: b.Ruleset, Run: ref, Definition: b.Definition, Mapping: b.Mapping, Note: view.Note, Rules: []Reasoning{}}
	m, err := r.again(b)
	if err != nil {
		return out, err
	}
	i := slices.IndexFunc(b.Items, func(p Place) bool { return p.Item == x.ID })
	if i < 0 {
		return out, refs.ErrDamaged
	}
	out.Place, out.Now = b.Items[i], before(m.log.State(x.ID, b.Definition))
	p := &passing{place: &Place{Was: out.Place.Was}}
	p.subject = m.subject(p, x)
	for k, s := range m.set.Steps {
		if s.Op != Label {
			continue
		}
		rule := m.rules[*s.Rule]
		a := Reasoning{Rule: *s.Rule, Text: rule.Text, Priority: rule.Priority, Step: k + 1, Authority: rule.Authority,
			Reached: out.Place.Left > k, Hit: slices.Contains(out.Place.Rules, *s.Rule), Clauses: []Clause{}}
		for i, e := range rule.Exceptions {
			if e.Dataset == b.Dataset && e.Item == x.ID {
				a.Exception = &rule.Exceptions[i]
			}
		}
		if a.Clauses, err = clauses(&rule.Expr, p.subject); err != nil {
			return out, err
		}
		if a.Hit {
			p.add(m.claims(rule, x, m.asks[s.ID](p.subject)))
		}
		out.Rules = append(out.Rules, a)
	}
	slices.SortStableFunc(out.Rules, func(a, b Reasoning) int { return cmp.Or(b.Priority-a.Priority, a.Step-b.Step) })
	return out, nil
}

// again prepares the ruleset of a run as it was then. The outputs of scripts are
// not needed for what the run has written down.
func (r *Reader) again(b *Run) (*machine, error) {
	with := setup{Templates: b.Templates, Scopes: b.Scopes, Scripts: map[string]outputs{}}
	if b.Mapping != nil {
		with.Mapping = &b.Mapping.Mapping
	}
	for _, x := range b.Scripts {
		with.Scripts[x.ScriptSHA256] = outputs{}
	}
	return r.machine(b.Ruleset, b.Dataset, with)
}

// clauses asks the parts of a condition one by one.
func clauses(e *Expr, x subject) ([]Clause, error) {
	parts := append(slices.Clone(e.All), e.Any...)
	if len(parts) == 0 {
		parts = []Expr{*e}
	}
	out := []Clause{}
	for _, p := range parts {
		c, err := p.compile()
		if err != nil {
			return nil, err
		}
		v := c(x)
		at := Clause{p, v.is, []coding.Evidence{}, append([]string{}, v.missing...)}
		if len(v.at) > 0 {
			at.Quotes, _ = evidence(x.Text, v.at)
		}
		out = append(out, at)
	}
	return out, nil
}
