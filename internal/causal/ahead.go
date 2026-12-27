package causal

import (
	"encoding/json"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// ahead is the study as it would be with the next versions of some measures. One that
// is there already counts if it is just what would be stored.
func (r *reader) ahead(list []MeasureRequest) (*reader, []refs.Ref, error) {
	out := []refs.Ref{}
	for _, q := range list {
		o, err := r.Version("measure", q.ID, q.BaseVersion)
		if err != nil {
			return nil, nil, err
		}
		old, err := refs.Read[Measure](o)
		if err != nil {
			return nil, nil, err
		}
		m, err := r.measure(q, old)
		if err != nil {
			return nil, nil, err
		}
		content, err := json.Marshal(m) // as it is when it is stored
		if err != nil {
			return nil, nil, err
		}
		next := refs.Output{Kind: "measure", ID: q.ID, BaseVersion: q.BaseVersion, Content: content}
		ref, err := next.Ref(r.Study)
		if err != nil {
			return nil, nil, err
		}
		last, err := r.Latest("measure", q.ID)
		if err == nil && last.Ref != ref {
			r, err = r.with(next)
		}
		if err != nil {
			return nil, nil, err
		}
		out = append(out, ref)
	}
	return r, out, nil
}

// PreviewAhead shows a change of a model that takes the next versions of some measures,
// which are stored only when it is made. Op gets them in the order of the requests.
func (s *Store) PreviewAhead(study refs.Study, id string, base int, next []MeasureRequest, op func([]refs.Ref) (Op, error)) (p Preview, err error) {
	err = s.read(study, func(r *reader) error {
		at, err := r.history(id, base)
		if err != nil {
			return err
		}
		r, measures, err := r.ahead(next)
		if err != nil {
			return err
		}
		change, err := op(measures)
		if err != nil {
			return err
		}
		if p, _, err = r.impact(at, change, library.Origin{}); err != nil {
			return err
		}
		return p.admissible()
	})
	return p, err
}

// Redraft is a draft as it would be. Lapsed are the decisions on its verdicts that it
// takes back, and Rewritten says that its rule counts as written then.
type Redraft struct {
	Experiment Experiment `json:"experiment"`
	Lapsed     []refs.Ref `json:"lapsed"`
	Rewritten  bool       `json:"rule_rewritten"`
}

// DraftAhead is PreviewAhead for a draft.
func (s *Store) DraftAhead(study refs.Study, next []MeasureRequest, ask func([]refs.Ref) ExperimentRequest) (out Redraft, err error) {
	err = s.read(study, func(r *reader) error {
		r, measures, err := r.ahead(next)
		if err != nil {
			return err
		}
		q := ask(measures)
		old, err := before[Experiment](r, q.Head, "experiment")
		if err != nil {
			return err
		}
		x, err := r.design(q.Model, q.Design, old)
		if err != nil {
			return err
		}
		out = Redraft{x, []refs.Ref{}, x.rewritten(old)}
		for _, v := range old.Rule.lapses(x.Rule) {
			out.Lapsed = append(out.Lapsed, *v.old.Decision)
		}
		return nil
	})
	return out, err
}
