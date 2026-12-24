package ruleset

import (
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Kinds of effects.
const (
	Approved  = "approved"
	Withdrawn = "withdrawn"
)

// Approval is what the researcher agreed to: a version, where it may run, who
// decides in it and what its labels are called here.
type Approval struct {
	Scope     Scope       `json:"scope"`
	Dataset   refs.Ref    `json:"dataset"`   // of the preview
	Templates *refs.Ref   `json:"templates"` // that the preview used
	Authority []Authority `json:"authority"` // of each label step
	Scripts   []Receipt   `json:"scripts"`
	Mapping   *Stated     `json:"mapping"`
	// Baseline is where the hits of the preview came from, which are those of all
	// approvals together. Later runs are compared with it.
	Baseline      Shares `json:"baseline"`
	PreviewSHA256 string `json:"preview_sha256"`
}

// previewed refuses a run on a dataset that somebody approved the ruleset for if
// it rests on something else than the last preview that they saw of it. Data that
// nobody has previewed is run as it comes.
func previewed(own []Effect, dataset refs.Ref, templates *refs.Ref, scripts []Receipt) error {
	for _, e := range slices.Backward(own) {
		a := e.Approval
		if a.Dataset != dataset {
			continue
		}
		if digest(a.Templates) != digest(templates) {
			return refuse("templates_not_previewed")
		}
		if !slices.EqualFunc(a.Scripts, scripts, func(x, y Receipt) bool {
			return x.ScriptSHA256 == y.ScriptSHA256 && x.InputSHA256 == y.InputSHA256 && x.OutputSHA256 == y.OutputSHA256
		}) {
			return refuse("script_output_not_previewed")
		}
		return nil
	}
	return nil
}

// Effect is one line of the log that says what is in force. A ruleset without a
// line is a draft, and the line that withdraws one is about all its approvals.
type Effect struct {
	Seq      int        `json:"seq"`
	Kind     string     `json:"kind"`
	Ruleset  refs.Ref   `json:"ruleset"`
	Approval *Approval  `json:"approval"`
	Reason   string     `json:"reason"`
	By       refs.Actor `json:"by"`
	At       time.Time  `json:"at"`
}

func (e *Effect) sound() bool {
	return e.Ruleset.Kind == "ruleset" && (e.Kind == Approved && e.Approval != nil || e.Kind == Withdrawn && e.Approval == nil)
}

// force is what the log of one study says about one version of a ruleset.
type force struct {
	approvals []Effect
	withdrawn *Effect
}

// force reads the log.
func (r *Reader) force(study refs.Study, ruleset refs.Ref) (force, error) {
	var out force
	lines, err := r.whole(study, "rule_effect", refs.Sole)
	if err != nil {
		return out, err
	}
	for _, b := range lines {
		e, err := line[Effect](b)
		if err != nil || !e.sound() {
			return out, refs.ErrDamaged
		}
		switch {
		case e.Ruleset != ruleset:
		case e.Kind == Withdrawn:
			out.withdrawn = &e
		default:
			out.approvals = append(out.approvals, e)
		}
	}
	return out, nil
}

// effect adds a line to the log of this study.
func (r *Reader) effect(tx *refs.Tx, ruleset refs.Ref, kind string, a *Approval, reason string) error {
	_, err := tx.Append("rule_effect", refs.Sole, func(seq int) any { return Effect{seq, kind, ruleset, a, reason, tx.By(), tx.At()} })
	if err != nil {
		return err
	}
	return r.seal(tx, "rule_effect", refs.Sole)
}

// approvals lists what was agreed to about a version, here and in the study that it
// comes from. A version that either of them withdrew is refused, for ever.
func (r *Reader) approvals(ruleset refs.Ref) (own, source []Effect, err error) {
	a, err := r.force(r.Study, ruleset)
	if err != nil {
		return nil, nil, err
	}
	b, err := r.force(ruleset.Study, ruleset)
	if err == nil && (a.withdrawn != nil || b.withdrawn != nil) {
		err = refuse("rule_withdrawn")
	}
	return a.approvals, b.approvals, err
}

// inForce says whether a ruleset may write labels in this study now, and returns
// its approvals. All that writes on account of a ruleset asks here, under the lock
// under which it writes.
func (r *Reader) inForce(ruleset refs.Ref) ([]Effect, error) {
	own, source, err := r.approvals(ruleset)
	switch {
	case err != nil:
		return nil, err
	case len(own) == 0:
		return nil, refuse("not_approved")
	case len(source) == 0:
		return nil, refuse("source_not_approved")
	}
	return own, nil
}
