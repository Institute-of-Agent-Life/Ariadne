package ruleset

import "github.com/Institute-of-Agent-Life/Ariadne/internal/coding"

// Check compares a condition that is not part of a rule with what there is.
// Labels are those of a definition, or nil as long as nobody has chosen one.
func (e *Expr) Check(labels []string) error {
	if labels == nil {
		e.labels(func(label string) { labels = append(labels, label) })
	}
	return e.check(labels)
}

// Ask puts a checked condition to one item, in the way that a step does. Without
// templates or a label function nothing is known of them. Lacks names what would
// have to be known where the answer is Unknown.
func (e *Expr) Ask(x *coding.Item, templates func() ([]string, bool), label func(string) Truth) (is Truth, lacks []string, err error) {
	if templates == nil {
		templates = func() ([]string, bool) { return nil, false }
	}
	if label == nil {
		label = func(string) Truth { return Unknown }
	}
	of, err := e.compile()
	if err != nil {
		return Unknown, nil, err
	}
	v := of(subject{x, templates, label})
	return v.is, v.missing, nil
}
