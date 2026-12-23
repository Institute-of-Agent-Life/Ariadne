package ruleset

import (
	"errors"
	"os"
	"path"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Kinds of effects.
const (
	Approved  = "approved"
	Withdrawn = "withdrawn"
)

// Approval is what the researcher agreed to: a version, where it may run, who
// decides in it and what its labels are called here.
type Approval struct {
	Scope         Scope       `json:"scope"`
	Dataset       refs.Ref    `json:"dataset"`
	Authority     []Authority `json:"authority"` // of each label step
	Scripts       []Receipt   `json:"scripts"`
	Mapping       *Stated     `json:"mapping"`
	PreviewSHA256 string      `json:"preview_sha256"`
	Baseline      Shares      `json:"baseline"` // that later runs are compared with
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

// force reads the log. A log of which a part is lost says nothing: what is
// missing could be a withdrawal.
func (r *Reader) force(study refs.Study, ruleset refs.Ref) (force, error) {
	var out force
	v, err := r.Beside(study)
	if err != nil {
		return out, err
	}
	b, err := r.store.Journal.Root.ReadFile(path.Join("coding", study.Dir(), "rule-effects.jsonl"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return out, err
	}
	if n := len(b); n > 0 && b[n-1] != '\n' {
		return out, refs.ErrDamaged
	}
	lines, err := v.Lines("rule_effect", refs.Sole)
	if err != nil {
		return out, err
	}
	for _, line := range lines {
		var e Effect
		if fs.Decode(line, &e) != nil || !e.sound() {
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
	if len(out.approvals) > 0 {
		return out, nil
	}
	// Whoever approves leaves a second mark, which says that a line was here.
	id, err := key("adoption", ruleset)
	if err != nil {
		return out, err
	}
	if _, err = v.Latest("rule_adoption", id); err == nil {
		return out, refs.ErrDamaged
	} else if !isMissing(err) {
		return out, err
	}
	return out, nil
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
