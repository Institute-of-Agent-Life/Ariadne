package agent

import (
	"crypto/sha256"
	"fmt"
)

// rest is where an advance came to a stop, and the records that it saw. A core
// that starts later can say the same without advancing the task again.
type rest struct {
	State State  `json:"state"`
	Basis string `json:"basis_sha256"`
}

func restFile(task string) string { return "tasks/" + task + "/state.json" }

// basis changes with every turn, tool, input and end of a job.
func (r *Runner) basis(task string) (string, error) {
	list, e := r.s.Jobs(task)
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
