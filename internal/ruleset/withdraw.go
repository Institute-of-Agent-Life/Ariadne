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

// Returned lists the items of a dataset that lost their labels, and those that keep
// them because the researcher locked them.
type Returned struct {
	Dataset refs.Ref `json:"dataset"`
	Items   []string `json:"items"`
	Locked  []string `json:"locked"`
}

// Consequence is what a withdrawal means for one study that approved the version.
type Consequence struct {
	Study    refs.Study `json:"study"`
	Decision string     `json:"decision"` // empty while the ruleset is in force
	Note     string     `json:"note"`
	Labelled []Returned `json:"labelled"` // that would be returned, and that are locked
	Runs     []Batch    `json:"runs"`     // whose denominators would be those before
	Affected *Affected  `json:"affected"` // null if nobody can tell
}

const undecided = "规则已撤回，待决定"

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
		err := s.showing(study, by, []refs.Study{ruleset.Study}, func(r *Reader) (told []answer, err error) {
			x, told, err = r.consequence(ruleset)
			return told, err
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

func (r *Reader) consequence(ruleset refs.Ref) (*Consequence, []answer, error) {
	_, last, err := r.adoption(ruleset)
	if isMissing(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	_, _, err = r.approvals(ruleset)
	if err != nil && !withdrawn(err) {
		return nil, nil, err
	}
	out := &Consequence{Study: r.Study, Runs: []Batch{}}
	switch {
	case last.Decision != Adopted:
		out.Decision = last.Decision
	case err != nil:
		out.Note = undecided
	}
	var told []answer
	if out.Labelled, told, err = r.labelled(ruleset); err != nil {
		return nil, nil, err
	}
	err = r.runs(func(_ refs.Ref, x *Run) error {
		if x.Ruleset != ruleset {
			return nil
		}
		b, err := r.Batch(ruleset, x.Dataset)
		out.Runs = append(out.Runs, b)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	out.Affected, err = r.affected(ruleset)
	return out, told, err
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

// labelled finds what has its labels from a ruleset, in each dataset of the study,
// and what somebody knows who sees that.
func (r *Reader) labelled(ruleset refs.Ref) ([]Returned, []answer, error) {
	out, told := []Returned{}, []answer{}
	err := r.runs(func(ref refs.Ref, x *Run) error {
		if x.Ruleset != ruleset {
			return nil
		}
		l, err := r.Log(x.Dataset)
		if err != nil {
			return err
		}
		at := Returned{x.Dataset, []string{}, []string{}}
		for _, p := range x.Items {
			switch now := l.State(p.Item, x.Definition); {
			case now == nil || now.Rule == nil || *now.Rule != ruleset || now.Status != coding.Labelled:
			case now.Locked != nil:
				at.Locked = append(at.Locked, p.Item)
			default:
				at.Items = append(at.Items, p.Item)
			}
		}
		out = append(out, at)
		told = append(told, answer{x.Dataset, x.Definition, ruleset, slices.Concat(at.Items, at.Locked)})
		return nil
	})
	return out, told, err
}

// runs reads all batches of the study.
func (r *Reader) runs(each func(refs.Ref, *Run) error) error {
	ids, err := r.IDs("rule_run")
	if err != nil {
		return err
	}
	for _, id := range ids {
		o, err := r.Latest("rule_run", id)
		if err != nil {
			return err
		}
		x, err := refs.Read[Run](o)
		if err == nil {
			err = each(o.Ref, &x)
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
		x := Adoption{"ariadne.rule-adoption/v1", q.Ruleset, q.Decision, q.Reason, []Returned{}, tx.By(), tx.At()}
		if q.Decision == AcceptCorrection {
			var told []answer
			if x.Returned, told, err = r.labelled(q.Ruleset); err != nil {
				return err
			}
			if _, err = r.note(tx, told); err != nil {
				return err
			}
			err = r.runs(func(_ refs.Ref, b *Run) error {
				if b.Ruleset != q.Ruleset {
					return nil
				}
				_, err := r.Retire(tx, b.Dataset, b.Definition, q.Ruleset, q.Reason)
				return err
			})
			if err != nil {
				return err
			}
		}
		_, err = tx.Put("rule_adoption", ref.ID, q.BaseVersion, x)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return res.Outputs[len(res.Outputs)-1], nil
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
	Items []Returned `json:"items"` // that have their labels from a ruleset with the rule
	*Affected
}

type CorrectionRequest struct {
	Rule   refs.Ref    `json:"rule"`
	Misuse string      `json:"misuse"`
	Items  []Misused   `json:"items"`
	Next   RuleRequest `json:"next"` // the version after the last one
}

// touched finds what a version of a rule has labelled and what was made from that,
// and what somebody knows who sees it.
func (r *Reader) touched(rule refs.Ref) (Touched, []answer, error) {
	out, told := Touched{Items: []Returned{}}, []answer{}
	if _, err := load[Rule](r, "rule", rule); err != nil {
		return out, nil, err
	}
	sets, from := []refs.Ref{}, []refs.Ref{rule}
	err := r.runs(func(_ refs.Ref, x *Run) error {
		hit := map[string]bool{}
		for _, p := range x.Items {
			if p.Destination == Applied && slices.Contains(p.Rules, rule) {
				hit[p.Item] = true
			}
		}
		if len(hit) == 0 {
			return nil
		}
		sets, from = append(sets, x.Ruleset), append(from, x.Ruleset, x.Dataset)
		l, err := r.Log(x.Dataset)
		if err != nil {
			return err
		}
		at := Returned{x.Dataset, []string{}, []string{}}
		for _, p := range x.Items {
			if now := l.State(p.Item, x.Definition); hit[p.Item] && now != nil && now.Rule != nil && *now.Rule == x.Ruleset && now.Status == coding.Labelled {
				if at.Items = append(at.Items, p.Item); now.Locked != nil {
					at.Locked = append(at.Locked, p.Item)
				}
			}
		}
		out.Items = append(out.Items, at)
		told = append(told, answer{x.Dataset, x.Definition, x.Ruleset, at.Items})
		return nil
	})
	if err != nil {
		return out, nil, err
	}
	out.Affected, err = r.affected(from...)
	return out, told, err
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
		reached, told, err := r.touched(q.Rule)
		if err != nil {
			return err
		}
		next, err := r.saveRule(tx, q.Next, q.Rule.Version, q.Items)
		if err != nil {
			return err
		}
		if _, err = r.note(tx, told); err != nil {
			return err
		}
		id, err := key("correction", q.Rule, next.Ref)
		if err != nil {
			return err
		}
		_, err = tx.Put("rule_correction", id, 0, Correction{"ariadne.rule-correction/v1", q.Rule, q.Misuse, append([]Misused{}, q.Items...), reached, next.Ref, tx.By(), tx.At()})
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return res.Outputs[len(res.Outputs)-1], nil
}
