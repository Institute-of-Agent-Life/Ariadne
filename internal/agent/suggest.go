package agent

import (
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
)

// Place is an object in the run that a hint was checked against.
type Place struct {
	Run       string `json:"run"`
	RunSHA256 string `json:"run_sha256"`
	Kind      string `json:"kind"`
	ID        string `json:"id"`
}

// Hint is what a model thinks the researcher should look at. Nothing changes
// because of it. It exists once its call succeeded, whatever became of the costs.
type Hint struct {
	Place    Place  `json:"place"`
	Question string `json:"question"`
	Reason   string `json:"reason"`
}

// toolsOf leaves suggest to the tasks that were created with it. A model that was
// set up without it gets the same request as before.
func toolsOf(spec Spec) []model.Tool {
	if spec.Discussion || spec.Hints {
		return tools
	}
	return slices.DeleteFunc(slices.Clone(tools), func(t model.Tool) bool { return t.Name == "suggest" })
}

// point finds the place of a hint, or says what is wrong with it. The run has to
// be of the very study of the task: a real and a synthetic one can share a name.
func (r *Runner) point(spec Spec, t jobs.Task, p Place) (Place, string, error) {
	switch {
	case p.Run == "":
		p.Run = spec.Base
	case strings.HasPrefix(p.Run, "job-"):
		run, e := r.derived(spec, t, p.Run)
		if e != nil {
			return p, "", e
		}
		p.Run = run
	}
	from := r.reader(spec.Base)
	run, e := from.run(p.Run)
	if e != nil {
		return p, "study", nil
	}
	if !has(run, p.Kind, p.ID) {
		return p, "object", nil
	}
	p.RunSHA256 = from.sums[p.Run]
	return p, "", nil
}

// has leaves out records, because no model may repeat their keys.
func has(run *lineage.Run, kind, id string) bool {
	d := run.Declaration
	switch kind {
	case "coefficient":
		return d.Coefficient.Term == id
	case "theory_node":
		return slices.ContainsFunc(d.Theory.Nodes, func(x lineage.TheoryNode) bool { return x.ID == id })
	case "theory_edge":
		return slices.ContainsFunc(d.Theory.Edges, func(x lineage.TheoryEdge) bool { return x.ID == id })
	case "flow_node":
		return slices.ContainsFunc(d.Flow.Nodes, func(x lineage.FlowNode) bool { return x.ID == id })
	}
	return false
}

// Hint returns what a finished call suggested. Only its receipt proves it.
func (r *Runner) Hint(job string) (*Hint, error) {
	j, e := r.s.Get(job)
	if e != nil || j.Tool != "suggest" || j.Outcome != "succeeded" {
		return nil, e
	}
	x, e := r.result(j)
	return x.Hint, e
}
