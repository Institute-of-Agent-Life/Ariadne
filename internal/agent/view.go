package agent

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Layer is one of six kinds of evidence. What a model says fills none of them.
// Nothing records a review of the finished run yet, so that layer stays open. A
// review that a risk asked for came before the run and says nothing about it.
type Layer struct {
	Name     string   `json:"name"`
	State    string   `json:"state"`
	Evidence []string `json:"evidence"`
	Missing  string   `json:"missing,omitempty"`
}

var layerNames = []struct{ name, missing string }{
	{"plan", "沒有登記的方案"},
	{"command", "沒有已發出的預覽或運行命令"},
	{"execution", "沒有 P01 收據，不能視為已運行"},
	{"artifacts", "沒有通過核驗的運行產物"},
	{"review", "沒有完成的內容複核"},
	{"adoption", "研究者尚未採納"},
}

// verified checks a finished run against its P01 archive.
func (r *Runner) verified(j *jobs.Job) error {
	if j == nil || j.Kind != "run" || j.Outcome != "succeeded" || j.Receipt == nil || j.Receipt.Run == "" {
		return jobs.ErrUnverified
	}
	v, e := baseline.OpenVerified(filepath.Join(r.runs, j.Receipt.Run))
	if e != nil {
		return e
	}
	defer v.Close()
	if v.RunSHA256() != j.Receipt.RunSHA256 {
		return jobs.ErrUnverified
	}
	x := v.Manifest.Derivation
	if x == nil {
		return jobs.ErrUnverified
	}
	return r.d.CheckRunEvidence(j.Receipt.Run, j.Receipt.RunSHA256, "succeeded", x)
}

func (r *Runner) layers(spec Spec, t jobs.Task, hist []turnState) ([]Layer, error) {
	found := map[string][]string{}
	add := func(name, evidence string) { found[name] = append(found[name], evidence) }
	adopted, unread := r.d.Adoptions()
	if unread != nil && !errors.Is(unread, decisions.ErrDamaged) {
		return nil, unread
	}
	for _, x := range hist {
		for _, c := range x.calls {
			if c.job == nil {
				continue
			}
			res, e := r.result(c.job)
			if e != nil {
				return nil, e
			}
			if c.job.Tool == "propose" && res.Proposal != "" {
				add("plan", res.Proposal)
			}
			for _, kind := range []string{"preview", "run"} {
				child, e := r.child(spec, c.job, kind)
				if e != nil {
					return nil, e
				}
				if child == nil {
					continue
				}
				if len(found["plan"]) == 0 {
					add("plan", child.Proposal)
				}
				if child.Exec == "started" || child.Exec == "exited" && !child.NeverRan() {
					add("command", child.ID)
				}
				if kind == "preview" || child.Receipt == nil || child.Receipt.Run == "" {
					continue
				}
				add("execution", child.Receipt.Run+" "+child.Receipt.RunSHA256)
				if r.verified(child) == nil {
					add("artifacts", child.Receipt.Run)
				}
				for _, a := range adopted {
					// An undetermined one met an opposite decision and decides nothing.
					if a.Status == "adopted" && a.Run == child.Receipt.Run && a.RunSHA256 == child.Receipt.RunSHA256 {
						add("adoption", a.ID)
					}
				}
			}
		}
	}
	var out []Layer
	for _, x := range layerNames {
		l := Layer{Name: x.name, State: "present", Evidence: found[x.name]}
		if len(l.Evidence) == 0 {
			l.State, l.Evidence, l.Missing = "missing", []string{}, x.missing
		}
		if x.name == "adoption" && unread != nil {
			l.State, l.Missing = "unread", "决定记录不完整，无法判断是否已采纳"
		}
		out = append(out, l)
	}
	return out, nil
}

// met reports that the task has a run that passed verification.
func (r *Runner) met(spec Spec, t jobs.Task, hist []turnState) (bool, error) {
	for _, x := range hist {
		for _, c := range x.calls {
			if c.job == nil {
				continue
			}
			child, e := r.child(spec, c.job, "run")
			if e != nil {
				return false, e
			}
			if child != nil && r.verified(child) == nil {
				return true, nil
			}
		}
	}
	return false, nil
}

type Usage struct {
	Settled    int64 `json:"settled"`
	Held       int64 `json:"held"`
	Unverified int   `json:"unverified"`
}
type View struct {
	Task     jobs.Task  `json:"task"`
	Spec     Spec       `json:"spec"`
	Stopped  bool       `json:"stopped"`
	Turns    []TurnView `json:"turns"`
	Inputs   []Input    `json:"inputs"`
	Evidence []Layer    `json:"evidence"`
	Usage    Usage      `json:"usage"`
	Handoff  *Handoff   `json:"handoff,omitempty"`
}

// Show reads a task without changing it.
func (r *Runner) Show(task string) (View, error) {
	var v View
	spec, t, e := r.spec(task)
	if e != nil {
		return v, e
	}
	v.Task, v.Spec, v.Stopped = t, spec, r.stopped(task)
	if v.Turns, e = r.Turns(task); e != nil {
		return v, e
	}
	if v.Inputs, e = r.inputs(task); e != nil {
		return v, e
	}
	hist, e := r.history(task)
	if e != nil {
		return v, e
	}
	if v.Evidence, e = r.layers(spec, t, hist); e != nil {
		return v, e
	}
	if v.Usage.Settled, v.Usage.Held, v.Usage.Unverified, e = r.spent(hist); e != nil {
		return v, e
	}
	if t.ContinuesFrom != "" {
		h, e := r.handoff(task)
		if e != nil {
			return v, fmt.Errorf("%s: %w", task, e)
		}
		v.Handoff = &h
	}
	return v, nil
}
