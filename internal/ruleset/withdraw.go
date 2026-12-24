package ruleset

import (
	"errors"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Decisions of a study about a ruleset that it uses.
const (
	Adopted          = "adopted"
	AcceptCorrection = "accept_correction" // what the ruleset labelled is undetermined again
	KeepOriginal     = "keep_original"     // the labels stay, and nothing new gets any
)

// Adoption is the word of one study about one version of a ruleset, its own or
// that of another study. What one study decides changes nothing for the others.
type Adoption struct {
	Schema   string     `json:"schema"`
	Ruleset  refs.Ref   `json:"ruleset"`
	Decision string     `json:"decision"`
	Reason   string     `json:"reason"`
	Returned []Returned `json:"returned"`
	By       refs.Actor `json:"by"`
	At       time.Time  `json:"at"`
}

// Returned lists the items of a dataset that lost the labels of a ruleset, and those
// that keep them because the researcher locked them.
type Returned struct {
	Ruleset    refs.Ref `json:"ruleset"`
	Dataset    refs.Ref `json:"dataset"`
	Definition refs.Ref `json:"definition"`
	Items      []string `json:"items"`
	Locked     []string `json:"locked"`
}

// Consequence is what a withdrawal means for one study that approved the version.
type Consequence struct {
	Study    refs.Study `json:"study"`
	Decision string     `json:"decision"` // empty while the ruleset is in force
	Note     string     `json:"note"`
	Labelled []Returned `json:"labelled"` // that would be returned, and that are locked
	Runs     []Batch    `json:"runs"`     // whose denominators would be those before
	Unread   []refs.Ref `json:"unread"`   // runs that are damaged and could have more of both
	Affected *Affected  `json:"affected"` // null if nobody can tell
}

const (
	undecided  = "规则已撤回，待决定"
	unreadable = "这项研究的规则记录有损坏，读不出用没用过"
)

// Consequences lists the studies that use a version of a ruleset, with what it
// labelled there, which it notes in each of them as seen. Each study is read by
// itself: they go on working, and the withdrawal does not wait for them.
func (s *Store) Consequences(by refs.Actor, ruleset refs.Ref) ([]Consequence, error) {
	if !by.IsResearcher() {
		return nil, refs.ErrIdentity
	}
	all, err := s.Journal.Studies("rule_adoption")
	if err != nil {
		return nil, err
	}
	out := []Consequence{}
	for _, study := range all {
		if study.Synthetic != ruleset.Study.Synthetic {
			continue
		}
		var x *Consequence
		err := s.show(study, by, []refs.Study{ruleset.Study}, func(r *Reader) (_ []part, err error) {
			x, err = r.consequence(ruleset)
			return []part{{shown: x}}, err
		})
		if err != nil {
			return nil, err
		}
		if x != nil {
			out = append(out, *x)
		}
	}
	return out, nil
}

func (r *Reader) consequence(ruleset refs.Ref) (*Consequence, error) {
	out := &Consequence{Study: r.Study, Labelled: []Returned{}, Runs: []Batch{}, Unread: []refs.Ref{}}
	_, last, err := r.adoption(ruleset)
	if isMissing(err) {
		return nil, nil
	}
	if err == nil {
		_, _, err = r.approvals(ruleset)
	}
	switch {
	case errors.Is(err, refs.ErrDamaged):
		out.Note = unreadable // the others are listed all the same
		return out, nil
	case err != nil && !withdrawn(err):
		return nil, err
	case last.Decision != Adopted:
		out.Decision = last.Decision
	case err != nil:
		out.Note = undecided
	}
	err = r.runs(of(ruleset), &out.Unread, func(_ refs.Ref, x *Run) error {
		at, err := r.labelled(x)
		if err != nil {
			return err
		}
		b, err := r.Batch(ruleset, x.Dataset)
		if err == nil {
			out.Labelled, out.Runs = append(out.Labelled, at), append(out.Runs, b)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	out.Affected, err = r.affected(ruleset)
	return out, err
}

func (r *Reader) adoption(ruleset refs.Ref) (refs.Ref, *Adoption, error) {
	id, err := key("adoption", ruleset)
	if err != nil {
		return refs.Ref{}, nil, err
	}
	o, err := r.Latest("rule_adoption", id)
	if err != nil {
		return refs.Ref{}, nil, err
	}
	x, err := refs.Read[Adoption](o)
	return o.Ref, &x, err
}

// labelled finds what still has its labels from a run.
func (r *Reader) labelled(x *Run) (Returned, error) {
	out := Returned{x.Ruleset, x.Dataset, x.Definition, []string{}, []string{}}
	l, err := r.Log(x.Dataset)
	if err != nil {
		return out, err
	}
	for _, p := range x.Items {
		switch now := l.State(p.Item, x.Definition); {
		case now == nil || now.Rule == nil || *now.Rule != x.Ruleset || now.Status != coding.Labelled:
		case now.Locked != nil:
			out.Locked = append(out.Locked, p.Item)
		default:
			out.Items = append(out.Items, p.Item)
		}
	}
	return out, nil
}

func of(ruleset refs.Ref) func(Stored) bool {
	return func(x Stored) bool { return *x.Ruleset == ruleset }
}

// having picks the runs of the rulesets that have one of some rules, which are of one
// study. If a ruleset cannot be read, its run says whether it had one.
func (r *Reader) having(rules []refs.Ref) func(Stored) bool {
	return func(x Stored) bool {
		if x.Ruleset.Study != rules[0].Study {
			return false
		}
		set, err := load[Ruleset](r, "ruleset", *x.Ruleset)
		return err != nil || slices.ContainsFunc(set.Steps, func(s Step) bool { return s.Rule != nil && slices.Contains(rules, *s.Rule) })
	}
}

// runs reads the batches of the study that somebody asks for, in the order in which
// they ran. Whoever goes on without those that are damaged says so in unread.
func (r *Reader) runs(asked func(Stored) bool, unread *[]refs.Ref, each func(refs.Ref, *Run) error) error {
	all, err := r.every("rule_run")
	if err != nil {
		return err
	}
	for _, at := range all {
		if !asked(at) {
			continue
		}
		ref, x, err := r.batch(*at.Ruleset, *at.Dataset)
		if err == nil {
			err = each(ref, x)
		}
		if unread != nil && errors.Is(err, refs.ErrDamaged) {
			*unread, err = append(*unread, at.Ref), nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func withdrawn(err error) bool {
	var no *refused
	return errors.As(err, &no) && slices.Equal(no.Reasons, []string{"rule_withdrawn"})
}

type WithdrawRequest struct {
	RequestID string   `json:"request_id"`
	Ruleset   refs.Ref `json:"ruleset"`
	Reason    string   `json:"reason"`
}

// Withdraw ends all approvals of a version at once. From here on nothing is
// written on account of it, in no study if it is the one that the ruleset is from.
// The labels that there are stay until each study has decided about them.
func (s *Store) Withdraw(study refs.Study, by refs.Actor, q WithdrawRequest) error {
	_, err := s.write(study, by, q.RequestID, "rule_withdraw", q, []refs.Study{q.Ruleset.Study}, func(r *Reader, tx *refs.Tx) error {
		own, _, err := r.approvals(q.Ruleset)
		if err != nil {
			return err
		}
		if len(own) == 0 {
			return refuse("not_approved")
		}
		if blank(q.Reason) {
			return refuse("reason_missing")
		}
		return r.effect(tx, q.Ruleset, Withdrawn, nil, q.Reason)
	})
	return err
}

// ChooseRequest is the decision of a study about a version that was withdrawn.
type ChooseRequest struct {
	RequestID   string   `json:"request_id"`
	Ruleset     refs.Ref `json:"ruleset"`
	BaseVersion int      `json:"base_version"` // of the last decision
	Decision    string   `json:"decision"`
	Reason      string   `json:"reason"`
}

func (s *Store) Choose(study refs.Study, by refs.Actor, q ChooseRequest) (refs.Object, error) {
	res, err := s.write(study, by, q.RequestID, "rule_choose", q, []refs.Study{q.Ruleset.Study}, func(r *Reader, tx *refs.Tx) error {
		if !one(q.Decision, AcceptCorrection, KeepOriginal) {
			return invalid("decision")
		}
		ref, last, err := r.adoption(q.Ruleset)
		if isMissing(err) {
			return refuse("not_approved")
		}
		if err != nil {
			return err
		}
		if _, _, err = r.approvals(q.Ruleset); err == nil {
			return refuse("rule_not_withdrawn")
		} else if !withdrawn(err) {
			return err
		}
		if blank(q.Reason) {
			return refuse("reason_missing")
		}
		if last.Decision == AcceptCorrection {
			return refuse("already_corrected") // the labels are gone
		}
		// Either decision is about all that the ruleset did here.
		left := []Returned{}
		err = r.runs(of(q.Ruleset), nil, func(_ refs.Ref, b *Run) error {
			at, err := r.labelled(b)
			left = append(left, at)
			return err
		})
		if err != nil {
			return err
		}
		x := Adoption{"ariadne.rule-adoption/v1", q.Ruleset, q.Decision, q.Reason, []Returned{}, tx.By(), tx.At()}
		if q.Decision == AcceptCorrection {
			x.Returned = left
			if _, err = r.note(tx, part{shown: x}); err != nil {
				return err
			}
			for _, at := range left {
				if _, err = r.Retire(tx, at.Dataset, at.Definition, q.Ruleset, q.Reason); err != nil {
					return err
				}
			}
		}
		_, err = r.put(tx, "rule_adoption", ref.ID, q.BaseVersion, x)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return output(res, "rule_adoption"), nil
}

// Correction says that a version of a rule was used wrongly, and which version
// follows it. The version, its labels and what was measured with them stay as they
// are.
type Correction struct {
	Schema   string    `json:"schema"`
	Rule     refs.Ref  `json:"rule"`
	Misuse   string    `json:"misuse"`
	Items    []Misused `json:"items"`
	Affected Touched   `json:"affected"`
	Branch   refs.Ref  `json:"branch"`

	By refs.Actor `json:"by"`
	At time.Time  `json:"at"`
}

// Misused is an item that shows the mistake.
type Misused struct {
	Dataset refs.Ref `json:"dataset"`
	Item    string   `json:"item"`
}

// Touched is all that a version of a rule reached in this study.
type Touched struct {
	Items []Returned `json:"items"` // that have their labels from a ruleset with the rule, also the locked ones
	*Affected
}

type CorrectionRequest struct {
	Rule   refs.Ref    `json:"rule"`
	Misuse string      `json:"misuse"`
	Items  []Misused   `json:"items"`
	Next   RuleRequest `json:"next"` // the version after the last one
}

// touched finds what a version of a rule has labelled and what was made from that.
func (r *Reader) touched(rule refs.Ref) (Touched, error) {
	out := Touched{Items: []Returned{}}
	if _, err := load[Rule](r, "rule", rule); err != nil {
		return out, err
	}
	from := []refs.Ref{rule}
	err := r.runs(r.having([]refs.Ref{rule}), nil, func(_ refs.Ref, x *Run) error {
		hit := map[string]bool{}
		for _, p := range x.Items {
			if p.Destination == Applied && slices.Contains(p.Rules, rule) {
				hit[p.Item] = true
			}
		}
		if len(hit) == 0 {
			return nil
		}
		from = append(from, x.Ruleset, x.Dataset)
		at, err := r.labelled(x)
		if err != nil {
			return err
		}
		other := func(item string) bool { return !hit[item] }
		at.Locked = slices.DeleteFunc(at.Locked, other)
		at.Items = append(slices.DeleteFunc(at.Items, other), at.Locked...)
		slices.Sort(at.Items)
		out.Items = append(out.Items, at)
		return nil
	})
	if err != nil {
		return out, err
	}
	out.Affected, err = r.affected(from...)
	return out, err
}

// Correct makes the next version of a rule from the one that was used wrongly. The
// new version is made from the items that show the mistake as well.
func (s *Store) Correct(study refs.Study, by refs.Actor, q CorrectionRequest) (refs.Object, error) {
	res, err := s.write(study, by, q.Next.RequestID, "rule_correct", q, nil, func(r *Reader, tx *refs.Tx) error {
		if q.Rule.Study != study {
			return refs.ErrStudy
		}
		if blank(q.Misuse) {
			return refuse("reason_missing")
		}
		if q.Next.ID != q.Rule.ID || len(q.Items) > mostExceptions || twice(q.Items) {
			return invalid("next")
		}
		reached, err := r.touched(q.Rule)
		if err != nil {
			return err
		}
		next, err := r.saveRule(tx, q.Next, q.Rule.Version, q.Items)
		if err != nil {
			return err
		}
		x := Correction{"ariadne.rule-correction/v1", q.Rule, q.Misuse, append([]Misused{}, q.Items...), reached, next.Ref, tx.By(), tx.At()}
		if _, err = r.note(tx, part{shown: x}); err != nil {
			return err
		}
		id, err := key("correction", q.Rule, next.Ref)
		if err != nil {
			return err
		}
		_, err = r.put(tx, "rule_correction", id, 0, x)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return output(res, "rule_correction"), nil
}
