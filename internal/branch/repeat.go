package branch

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Random describes the actual randomness policy (for example "none" or
// a fixed seed). Expected is an optional assertion, never the fingerprint.
type RunOptions struct {
	Deterministic bool
	Random        string
	ReuseFrom     string
	Rerun         bool
	Expected      *jobs.Conditions
}

func (d *Dispatcher) conditions(p *Proposal, b *baseData, opt RunOptions) (*jobs.Conditions, error) {
	if opt == (RunOptions{}) {
		return nil, nil
	}
	if opt.ReuseFrom != "" && opt.Rerun || opt.Deterministic && opt.Random == "" {
		return nil, ErrConflict
	}
	m, files, e := d.source(p, b)
	if e != nil {
		return nil, e
	}
	inputs, scripts := map[string]string{}, map[string]string{}
	for _, f := range m.Files {
		digest := hash(files[f.Path])
		if f.Role == "script" {
			scripts[f.Path] = digest
		} else {
			inputs[f.Path] = digest
		}
	}
	// Use the verified probe transcripts, plus the current P01 environment
	// and resolved tools. A changed tool or input invalidates the offer.
	v, e := baseline.OpenVerified(filepath.Join(d.runs.Name(), b.Run))
	if e != nil {
		return nil, e
	}
	defer v.Close()
	environment, e := environmentDigest(v, true)
	if e != nil {
		return nil, e
	}
	c := &jobs.Conditions{Deterministic: opt.Deterministic, Random: hash([]byte(opt.Random)), Scripts: canonical(scripts), Inputs: canonical(inputs), Command: canonical(m.Steps), Environment: environment}
	if opt.Expected != nil && *opt.Expected != *c {
		return nil, ErrConflict
	}
	return c, nil
}

// A reuse has its own request and job, but never a second P03 reservation.
// The original receipt, binding and archive remain authoritative.
func (d *Dispatcher) reuseResult(j *jobs.Job) (*Result, error) {
	if j.ReuseFrom == "" || j.ReuseFrom == j.ID || j.Exec != "exited" || j.Outcome != "succeeded" || j.Receipt == nil {
		return nil, ErrConflict
	}
	reg, e := readJSON[jobs.Binding](d.work, "requests/"+j.RequestID+".json")
	if e != nil || !reflect.DeepEqual(*reg, j.Binding) {
		return nil, ErrConflict
	}
	original, e := (&jobs.Store{Root: d.work}).Get(j.ReuseFrom)
	if e != nil || original.ReuseFrom != "" || original.Outcome != "succeeded" || original.Receipt == nil || original.Conditions == nil || !original.Conditions.Deterministic || !reflect.DeepEqual(original.Conditions, j.Conditions) || original.Executor != j.Executor || original.CodeChange != j.CodeChange {
		return nil, ErrStale
	}
	r := *original.Receipt
	r.JobID = j.ID
	if !reflect.DeepEqual(&r, j.Receipt) {
		return nil, ErrStale
	}
	x, e := decodeRun(original)
	if e != nil {
		return nil, e
	}
	if e = d.CheckQuarantine(r.Run); e != nil {
		return nil, e
	}
	actual, e := d.result(r.Run, x.Binding, -1)
	if e != nil || actual.Status != "succeeded" || actual.RunSHA256 != r.RunSHA256 {
		return nil, ErrStale
	}
	actual.JobID = j.ID
	actual.ReuseFrom = original.ID
	return actual, nil
}

func (d *Dispatcher) priorRun(b Binding, options RunOptions, c *jobs.Conditions) (*Result, error) {
	j, e := d.store().Get(jobs.ID(b.RequestID))
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	x, e := decodeRun(j)
	if e != nil || x.Binding != b || j.Kind != "run" || j.ReuseFrom != options.ReuseFrom || j.Rerun != options.Rerun || !reflect.DeepEqual(j.Conditions, c) {
		return nil, ErrConflict
	}
	if j.ReuseFrom != "" {
		if j.Exec == "abandoned" {
			return &Result{Status: "abandoned"}, nil
		}
		return d.reuseResult(j)
	}
	return nil, nil
}

func environmentDigest(v *baseline.VerifiedRun, current bool) (string, error) {
	env := map[string]string{}
	for key := range v.Record.Environment {
		env[key] = v.Record.Environment[key]
		if current {
			env[key] = os.Getenv(key)
		}
	}
	var probes []string
	for _, r := range v.Record.EnvProbes {
		if r.ExitCode == nil || *r.ExitCode != 0 || r.TimedOut {
			return "", ErrStale
		}
		for _, path := range []string{r.Stdout, r.Stderr} {
			data, e := v.Evidence(path)
			if e != nil {
				return "", e
			}
			probes = append(probes, hash(data))
		}
	}
	tools := map[string]any{}
	for _, r := range v.Manifest.EnvProbes {
		path, e := exec.LookPath(r.Argv[0])
		if e != nil {
			return "", e
		}
		info, e := os.Stat(path)
		if e != nil {
			return "", e
		}
		tools[r.Name] = []any{path, info.Size(), info.ModTime()}
	}

	return canonical([]any{v.Record.Host.OS, v.Record.Host.Arch, env, v.Manifest.EnvProbes, probes, tools}), nil
}
