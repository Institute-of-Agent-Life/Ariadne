package branch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"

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
	c := &jobs.Conditions{Deterministic: opt.Deterministic, Scripts: canonical(scripts), Inputs: canonical(inputs), Command: canonical(m.Steps), Environment: environment}
	if opt.Random == "none" {
		c.RandomBasis = "declared"
	}
	for _, probe := range m.EnvProbes {
		if probe.Name == "seed" {
			c.RandomBasis = "observed"
		}
	}
	for _, step := range m.Steps {
		for _, argv := range step.Pipeline {
			for _, arg := range argv {
				if arg == "--seed" || strings.HasPrefix(arg, "--seed=") {
					c.RandomBasis = "observed"
				}
			}
		}
	}
	// The caller's policy alone says nothing about the seed actually
	// used. Pin its execution inputs as well, including probe transcripts.
	c.Random = canonical([]any{opt.Random, c.Command, c.Inputs, c.Scripts, c.Environment})
	if opt.Expected != nil && *opt.Expected != *c {
		return nil, ErrConflict
	}
	return c, nil
}

// agrees reports whether a finished run shows what x authorizes. The run may
// come from an earlier preview of the same proposal, which it still matches.
func (d *Dispatcher) agrees(run string, x Binding, p *Proposal, b *baseData) error {
	v, e := baseline.OpenVerified(filepath.Join(d.runs.Name(), run))
	if e != nil {
		return e
	}
	defer v.Close()
	keys, e := d.drift(x, v, p, b)
	if e != nil {
		return e
	}
	if len(keys) > 0 {
		return fmt.Errorf("%w: 运行与所授权的预览不一致", ErrStale)
	}
	return nil
}

// offers makes s skip the earlier runs that differ from the preview x binds.
func (d *Dispatcher) offers(s *jobs.Store, x Binding, p *Proposal, b *baseData) *jobs.Store {
	inspect := s.Inspect
	s.Inspect = func(j *jobs.Job) (*jobs.Receipt, error) {
		r, e := inspect(j)
		// Recovery inspects unfinished jobs through the same hook.
		if e == nil && j.Exec == "exited" && r.Outcome == "succeeded" {
			e = d.agrees(r.Run, x, p, b)
		}
		return r, e
	}
	return s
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
	own, e := decodeRun(j)
	if e != nil {
		return nil, e
	}
	p, e := d.Proposal(own.Proposal)
	if e != nil || p.ContentSHA256 != own.ContentSHA256 {
		return nil, ErrStale
	}
	b, e := d.pastBase(p.Base.Run)
	if e != nil {
		return nil, e
	}
	if b.Base != p.Base {
		return nil, ErrStale
	}
	if e = d.agrees(r.Run, own.Binding, p, b); e != nil {
		return nil, e
	}
	actual, e := d.result(r.Run, x.Binding, -1)
	if e != nil || actual.Status != "succeeded" || actual.RunSHA256 != r.RunSHA256 {
		return nil, ErrStale
	}
	actual.JobID = j.ID
	actual.ReuseFrom = original.ID
	actual.RandomBasis = original.Conditions.RandomBasis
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

var errProbeRequired = errors.New("reuse requires live probes")

// A probe ticket is valid for one candidate and one request only. The
// second transaction must independently arrive at exactly the same ticket.
type reuseProbe struct {
	binding             Binding
	conditions          jobs.Conditions
	source, run, digest string
}

func (p reuseProbe) verify(d *Dispatcher, opt RunOptions) error {
	random := opt.Random
	v, err := baseline.OpenVerified(filepath.Join(d.runs.Name(), p.run))
	if err != nil {
		return err
	}
	defer v.Close()
	if v.RunSHA256() != p.digest || len(v.Manifest.EnvProbes) == 0 || len(v.Manifest.EnvProbes) != len(v.Record.EnvProbes) {
		return ErrStale
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	env := jobs.ExecutionEnvironment(jobs.ID(p.binding.RequestID), token())
	// Fixed seeds must be observable in the actual command or declared
	// by a seed probe. Contradictory sources disqualify the candidate.
	seed := ""
	for _, step := range v.Manifest.Steps {
		for _, argv := range step.Pipeline {
			for i, arg := range argv {
				if arg == "--seed" && i+1 < len(argv) {
					arg = "--seed=" + argv[i+1]
				}
				if strings.HasPrefix(arg, "--seed=") {
					seed = strings.TrimPrefix(arg, "--seed=")
					if seed == "" || random != "seed="+seed {
						return ErrConflict
					}
				}
			}
		}
	}
	s, reuse := d.store(), p.binding.job(nil)
	reuse.Conditions, reuse.ReuseFrom = &p.conditions, opt.ReuseFrom
	// The request was reviewed before the lock was let go.
	start := func(cmd *exec.Cmd) error {
		return s.Locked(func() error {
			if e := s.ReviewReuse(reuse); e != nil {
				return &refused{e}
			}
			return cmd.Start()
		})
	}
	for i, probe := range v.Manifest.EnvProbes {
		record := v.Record.EnvProbes[i]
		path, err := exec.LookPath(probe.Argv[0])
		if err != nil || path != record.Program || probe.Name != record.Name || !reflect.DeepEqual(probe.Argv, record.Argv) || record.TimedOut || record.ExitCode == nil || *record.ExitCode != 0 {
			return ErrStale
		}
		stdout, err := v.Evidence(record.Stdout)
		if err != nil {
			return err
		}
		stderr, err := v.Evidence(record.Stderr)
		if err != nil {
			return err
		}
		if probe.Name == "seed" {
			seed = strings.TrimSpace(string(stdout))
			if seed == "" || random != "seed="+seed {
				return ErrConflict
			}
		}
		if err := checkProbe(ctx, record, env, stdout, stderr, start); err != nil {
			return err
		}
	}
	if seed == "" && random != "none" {
		return ErrConflict
	}
	return ctx.Err()
}

// refused is the review of a request, as opposed to a probe that shows a change.
type refused struct{ error }

func (r *refused) Unwrap() error { return r.error }

func checkProbe(ctx context.Context, r baseline.ProbeRecord, env []string, stdout, stderr []byte, start func(*exec.Cmd) error) error {
	root, err := os.MkdirTemp("", "ariadne-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	cmd := exec.CommandContext(ctx, r.Program, r.Argv[1:]...)
	cmd.Args[0] = r.Argv[0]
	cmd.Env = env
	cmd.Dir = filepath.Join(root, "work")
	if err := os.Mkdir(cmd.Dir, 0700); err != nil {
		return err
	}
	// Use files outside the empty cwd. A descendant retaining stdout or
	// stderr must not keep Wait blocked after the probe has exited.
	out, err := os.Create(filepath.Join(root, "stdout"))
	if err != nil {
		return err
	}
	defer out.Close()
	log, err := os.Create(filepath.Join(root, "stderr"))
	if err != nil {
		return err
	}
	defer log.Close()
	cmd.Stdout, cmd.Stderr = out, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if err := start(cmd); err != nil {
		return err
	}
	err = cmd.Wait()
	// While the group holds only exited processes that nobody has reaped yet,
	// macOS answers EPERM. Keep asking until the group is gone.
	if e := cmd.Cancel(); e == nil || errors.Is(e, syscall.EPERM) {
		for until := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if errors.Is(syscall.Kill(-cmd.Process.Pid, 0), syscall.ESRCH) {
				break
			}
			if time.Now().After(until) {
				return ErrStale
			}
		}
	} else if !errors.Is(e, syscall.ESRCH) {
		return e
	}
	if err != nil {
		return err
	}
	for _, stream := range []struct {
		file *os.File
		want []byte
	}{{out, stdout}, {log, stderr}} {
		got, err := os.ReadFile(stream.file.Name())
		if err != nil || !bytes.Equal(got, stream.want) {
			return ErrConflict
		}
	}
	return ctx.Err()
}
