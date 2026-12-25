package agent

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// rest is where an advance came to a stop, and the records that it saw. A core
// that starts later can say the same without advancing the task again.
type rest struct {
	State State  `json:"state"`
	Basis string `json:"basis_sha256"`
}

func restFile(task string) string { return "tasks/" + task + "/state.json" }

// basis changes with every turn, tool, input and end of a job. It reads only what
// belongs to the task, so that nothing else can hide its state.
func (r *Runner) basis(task string) (string, error) {
	list, e := r.jobsOf(task)
	if e != nil {
		return "", e
	}
	h := sha256.New()
	for _, j := range list {
		fmt.Fprintf(h, "%s %s %s %s\n", j.ID, j.Exec, j.Outcome, j.Waiting)
	}
	inputs, e := r.inputs(task)
	if e != nil {
		return "", e
	}
	for _, x := range inputs {
		fmt.Fprintln(h, x.ID)
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// jobsOf finds the turns and calls of a task, and what the calls started, by name.
func (r *Runner) jobsOf(task string) (out []*jobs.Job, e error) {
	spec, _, e := r.spec(task)
	if e != nil {
		return nil, e
	}
	hist, e := r.history(task)
	if e != nil {
		return nil, e
	}
	for _, x := range hist {
		out = append(out, x.job)
		for _, c := range x.calls {
			if c.job == nil {
				continue
			}
			out = append(out, c.job)
			for _, kind := range []string{"preview", "run"} {
				child, e := r.child(spec, c.job, kind)
				if e != nil {
					return nil, e
				}
				if child != nil {
					out = append(out, child)
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b *jobs.Job) int { return strings.Compare(a.ID, b.ID) })
	return slices.CompactFunc(out, func(a, b *jobs.Job) bool { return a.ID == b.ID }), nil
}

func (r *Runner) remember(task string, st State) error {
	switch st.State {
	case "running", "halted", "paused", "stopped", "taken_over", "held":
		return nil // these are read from what they come from
	}
	basis, e := r.basis(task)
	if e != nil {
		return e
	}
	return r.s.Locked(func() error { return r.s.SaveLocked(restFile(task), rest{st, basis}) })
}

// Rest is the state of a task that nobody advances. Without a record that
// still fits it is idle.
func (r *Runner) Rest(task string) State {
	var x rest
	if load(r.s, restFile(task), &x) == nil && x.State.State != "" {
		if basis, e := r.basis(task); e == nil && basis == x.Basis {
			return x.State
		}
	}
	return State{State: "idle"}
}
