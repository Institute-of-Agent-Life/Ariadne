// Package agent runs model tasks. A model proposes, this program executes and
// checks, and every byte for a provider passes the egress rules first.
package agent

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

var ErrInvalid = errors.New("任務請求無效")
var ErrRefused = errors.New("工具請求被攔下")
var errStopped = errors.New("任務已停止")

// ErrExecutor refuses what was confirmed for another program.
var ErrExecutor = errors.New("这个通道的执行程序和你确认时看到的不同，所以没有送出。请重新查看通道，核对后再确认一次")

var errMoved = errors.New("執行程式與任務登記的不同，請先為現在的程式重做能力測試，再續接任務")

// Version is part of the executor identity.
const Version = "p04-c/1"

// turnSeconds bounds one request and is what its reservation holds.
const turnSeconds = 600

func hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// Letters names a value without digits, so that it never looks like a key.
func Letters(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' {
			return r - 'a' + 'q'
		}
		return r - '0' + 'g'
	}, hash([]byte(s))[:32])
}

type Limits struct {
	Turns int   `json:"turns"`
	Cost  int64 `json:"cost,omitempty"`
}

// Request creates a task. The same request id always names the same task.
type Request struct {
	RequestID string
	Settings  model.Settings
	Study     string
	Base      string
	Fields    egress.Fields
	Selection string
	Goal      string
	By        string
	Limits    Limits
	// Copy is the digest of the visible copy that the researcher has seen.
	Copy string
	// Executor is the program that the researcher saw behind the channel. Older
	// windows do not say it.
	Executor string
	// Hints lets the model point the researcher to something.
	Hints bool
	// Sample and Proposal belong to a capability test only.
	Sample, Proposal string
}

// Spec is the part of a task that jobs.Task has no field for.
type Spec struct {
	Schema     string         `json:"schema"`
	TaskID     string         `json:"task_id"`
	RequestID  string         `json:"request_id"`
	Kind       string         `json:"kind"`
	Base       string         `json:"base_run"`
	BaseSHA256 string         `json:"base_run_sha256"`
	Fields     egress.Fields  `json:"fields"`
	Settings   model.Settings `json:"channel"`
	Executor   string         `json:"executor"`
	Limits     Limits         `json:"limits"`
	Copy       *Copy          `json:"visible_copy,omitempty"`
	Sample     string         `json:"sample_sha256,omitempty"`
	Proposal   string         `json:"proposal,omitempty"`
	// Discussion marks a task that starts from materials instead of a goal.
	Discussion bool `json:"discussion,omitempty"`
	// Hints lets the model point the researcher to something.
	Hints bool `json:"hints,omitempty"`
}

type Copy struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
	Level  string `json:"level"`
}

type Runner struct {
	// Provider opens the adapter of a channel.
	Provider func(model.Settings) (model.Provider, error)
	// Halt stops an advance before its next step.
	Halt func() bool
	// Whole refuses a discussion of which a part is lost or changed. Who keeps the
	// messages knows, and without that nothing is sent in a discussion.
	Whole func(task string) error

	d        *branch.Dispatcher
	s        *jobs.Store
	runs     string
	exe      string
	fault    func(string) error
	mu       sync.Mutex
	catalogs map[string]*egress.Catalog
	refused  map[string]string
}

func Open(runs, workspace string) (*Runner, error) {
	d, e := branch.Open(runs, workspace)
	if e != nil {
		return nil, e
	}
	runs, e = filepath.Abs(runs)
	exe, bad := os.Executable()
	if e = errors.Join(e, bad); e != nil {
		d.Close()
		return nil, e
	}
	r := &Runner{Provider: model.Open, d: d, runs: runs, exe: exe, catalogs: map[string]*egress.Catalog{}, refused: map[string]string{}}
	s := d.Jobs()
	object := s.ResourceObject
	policy.Attach(s, func(j *jobs.Job) (policy.Object, error) { return r.object(j, object) })
	r.guard(s)
	// Previews and formal runs use the branch store. They follow the same
	// stop and identity rules as the turns.
	d.Configure = r.guard
	s.Fault = func(name string) error {
		if r.fault != nil {
			return r.fault(name)
		}
		return nil
	}
	r.s = s
	if e = s.Recover(); e != nil {
		d.Close()
		return nil, e
	}
	return r, nil
}
func (r *Runner) Close()            { r.d.Close() }
func (r *Runner) Jobs() *jobs.Store { return r.s }

// guard adds the rules of this package to the final review.
func (r *Runner) guard(s *jobs.Store) {
	identity, check := s.ValidateIdentity, s.Check
	s.ValidateIdentity = func(fp string) error {
		if e := identity(fp); e != nil {
			return e
		}
		return known(s, fp)
	}
	s.Check = func(j *jobs.Job) error {
		if reason := r.refusal(j.ID); reason != "" {
			return r.record(s, j, reason)
		}
		var spec Spec
		if e := load(s, specFile(j.TaskID), &spec); errors.Is(e, os.ErrNotExist) {
			return check(j)
		} else if e != nil {
			return e
		}
		if _, e := s.Root.Lstat(stopFile(j.TaskID)); !errors.Is(e, os.ErrNotExist) {
			return errors.Join(errStopped, e)
		}
		if j.Executor == spec.Executor {
			// The record of an identity says nothing about who is running now.
			if x, e := r.executor(spec.Settings); e != nil || x.Fingerprint() != spec.Executor {
				return errors.Join(errMoved, e)
			}
		}
		if j.Kind == "model_turn" && spec.Kind == "task" {
			if e := passed(s, spec.Settings.ID, spec.Executor); e != nil {
				return e
			}
		}
		if j.Tool == "suggest" {
			var a toolArgs
			if json.Unmarshal(j.Args, &a) != nil || a.Place == nil {
				return ErrInvalid
			}
			// The run was found by the task when the call was planned.
			if now, reason, e := r.point(spec, jobs.Task{}, *a.Place); e != nil {
				return e
			} else if reason != "" {
				return r.record(s, j, reason)
			} else if now != *a.Place {
				return r.record(s, j, "object")
			}
		}
		return check(j)
	}
}

func load(s *jobs.Store, name string, x any) error {
	b, e := s.Root.ReadFile(name)
	if e != nil {
		return e
	}
	if !jobs.UniqueJSON(b) || json.Unmarshal(b, x) != nil {
		return fmt.Errorf("%s: %w", name, jobs.ErrUnverified)
	}
	return nil
}
func specFile(task string) string { return "tasks/" + task + "/agent.json" }
func stopFile(task string) string { return jobs.TaskStopFile(task) }

func (r *Runner) spec(task string) (Spec, jobs.Task, error) {
	var spec Spec
	var t jobs.Task
	if !strings.HasPrefix(task, "agent-") || strings.ContainsAny(task, "/\\") {
		return spec, t, ErrInvalid
	}
	if e := load(r.s, specFile(task), &spec); e != nil {
		return spec, t, e
	}
	t, e := r.s.TaskOf(task)
	if e == nil && (spec.TaskID != task || t.ID != task || spec.Schema != "ariadne.agent-task/v1") {
		e = jobs.ErrUnverified
	}
	return spec, t, e
}

func (r *Runner) catalog(spec Spec) (*egress.Catalog, error) {
	return r.Catalog(spec.Base, spec.Fields)
}

// Catalog opens a run for the disclosure checks, once for all users.
func (r *Runner) Catalog(base string, fields egress.Fields) (*egress.Catalog, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := base + "\n" + fmt.Sprint(fields)
	if c := r.catalogs[key]; c != nil {
		return c, nil
	}
	c, e := egress.Open(r.runs, base, fields)
	if e != nil {
		return nil, e
	}
	c.Proposal = r.shown
	r.catalogs[key] = c
	return c, nil
}

// shown reads a proposal for a reviewer. The branch package proves that its
// content still has the digest it was registered with.
func (r *Runner) shown(id string) (egress.Proposal, error) {
	p, e := r.d.Proposal(id)
	if e != nil {
		return egress.Proposal{}, e
	}
	return egress.Proposal{SHA256: p.ContentSHA256, Scope: p.Scope, Changes: p.Changes, Purpose: p.Purpose, Reason: p.Reason}, nil
}

// names are the ids that can be derived from one, in the order in which they are tried.
func names(base string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for n := range 100 {
			id := base
			if n > 0 {
				id += "-" + Letters(fmt.Sprint(n))[:4]
			}
			if !yield(id) {
				return
			}
		}
	}
}

// saved finds the job that got one of the names of base, or returns os.ErrNotExist.
// The run that decided on the name is not needed for that.
func (r *Runner) saved(base string) (*jobs.Job, error) {
	j, e := r.own(jobs.ID(base))
	if !errors.Is(e, os.ErrNotExist) {
		return j, e
	}
	given, e := r.s.Named()
	if e != nil {
		return nil, e
	}
	for request := range names(base) {
		id := jobs.ID(request)
		if request != base && !slices.Contains(given, id) {
			continue
		}
		if j, e = r.own(id); !errors.Is(e, os.ErrNotExist) {
			return j, e
		}
		if lost, e := r.s.Forgotten(request); e != nil || lost {
			return nil, Broken("jobs/"+id+"/job.json", id, e)
		}
	}
	return nil, os.ErrNotExist
}

// name derives a stable id. Job ids are hexadecimal digests and can contain a
// short record key by chance, which the egress check would refuse for ever. A
// "task-" prefix does not work either: its end reads like an API key.
func (r *Runner) name(spec Spec, base string) (string, error) {
	c, e := r.catalog(spec)
	if e != nil {
		return "", e
	}
	for id := range names(base) {
		if c.Log([]byte(id+" "+jobs.ID(id))) != "" {
			return id, nil
		}
	}
	return "", ErrInvalid
}

func (r *Runner) executor(s model.Settings) (policy.Executor, error) {
	return policy.Measure(policy.Executor{Kind: "api", Tool: policy.Tool{Name: "ariadne", Version: Version, Path: r.exe}, Model: s.Model, Workdir: r.s.Root.Name(), Destinations: []string{s.Provider + " " + s.Destination()}}, nil)
}

// access states what the channel may see now.
func (r *Runner) access(spec Spec, t jobs.Task) (egress.Access, error) {
	study, e := t.Owner()
	if e != nil {
		return egress.Access{}, e
	}
	return Terms(r.s, study, t.Channel, spec.Executor, t.Selection)
}

// Terms returns what the latest policy lets this executor read of a study.
func Terms(s *jobs.Store, study refs.Study, channel, executor, selection string) (egress.Access, error) {
	p, e := policy.Current(s, study)
	if e != nil {
		return egress.Access{}, e
	}
	ch := p.Channels[channel]
	if ch.Fingerprint != executor || ch.Egress == "none" {
		return egress.Access{}, policy.ErrDenied
	}
	// Published numbers only exist at the summary level, so a wider level still
	// starts there. Selected originals are added by their own grant.
	a := egress.Access{Recipient: executor, Study: study.ID, Synthetic: jobs.KindOf(study.Synthetic), Channel: channel, Level: "summary", PolicyVersion: p.Version}
	if ch.Egress != "excerpt" {
		return a, nil
	}
	for _, g := range p.Grants {
		if selection != "" && g.Fingerprint == executor && g.Action == "read_excerpt" && g.Object.Selection == selection && g.ExpiresAt.After(time.Now()) {
			a.Level, a.Selection, a.GrantID = "excerpt", selection, g.ID
			return a, nil
		}
	}
	return a, nil
}

func (r *Runner) policyOf(t jobs.Task) (policy.Policy, error) {
	study, e := t.Owner()
	if e != nil {
		return policy.Policy{}, e
	}
	return policy.Current(r.s, study)
}
func (r *Runner) grants(t jobs.Task, fp string, actions ...string) ([]string, int, error) {
	p, e := r.policyOf(t)
	return p.Given(fp, actions...), p.Version, e
}

// allowed asks the policy, and what else is given, about work that nobody
// registered. The caller holds dispatch.lock.
func (r *Runner) allowed(t jobs.Task, b jobs.Binding, checks ...func(*jobs.Job, budget.Request) error) (bool, error) {
	p, e := r.policyOf(t)
	if e != nil {
		return false, e
	}
	j := &jobs.Job{Binding: b, ID: jobs.ID(b.RequestID)}
	var o policy.Object
	raw, e := r.s.ResourceObject(j)
	if e != nil || json.Unmarshal(raw, &o) != nil {
		return false, nil
	}
	q, e := p.Authorize(j, o, policy.Action(j, o.Excerpt))
	for _, check := range checks {
		if e == nil {
			e = check(j, q)
		}
	}
	if errors.Is(e, policy.ErrDenied) || errors.Is(e, budget.ErrLimit) {
		return false, nil
	}
	return e == nil, e
}

// affordable reports whether new work fits the budget.
func (r *Runner) affordable(j *jobs.Job, q budget.Request) error {
	_, e := budget.Check(r.s, j, q)
	return e
}

// readable reports whether the task may still see what it has read. That needs
// the permission, but no new count.
func (r *Runner) readable(spec Spec, t jobs.Task, x reading) (ok bool, e error) {
	e = r.s.Locked(func() (e error) { ok, e = r.readableLocked(spec, t, x); return e })
	return ok, e
}
func (r *Runner) readableLocked(spec Spec, t jobs.Task, x reading) (bool, error) {
	b := jobs.Binding{Kind: "tool_call", Tool: x.Tool, TaskID: t.ID, RequestID: "read-" + t.ID, Executor: spec.Executor}
	b.Args, _ = json.Marshal(toolArgs{Run: x.Run})
	var e error
	if b.GrantIDs, b.PolicyVersion, e = r.grants(t, spec.Executor, "read_summary", "read_excerpt"); e != nil {
		return false, e
	}
	return r.allowed(t, b)
}

type toolArgs struct {
	Scope string `json:"scope,omitempty"`
	Run   string `json:"run,omitempty"`
	Place *Place `json:"place,omitempty"` // of a hint
}

// baseOf is the run that a grant has to name before this one can be read: the
// base of the task for all that comes from it, else the start of its own line.
func (r *Runner) baseOf(spec Spec, run string) (string, error) {
	for run != spec.Base {
		v, e := baseline.OpenVerified(filepath.Join(r.runs, run))
		if e != nil {
			return "", policy.ErrDenied
		}
		digest, from := v.RunSHA256(), v.Record.Derivation
		v.Close()
		if from == nil {
			return digest, nil
		}
		run = from.BaseRun
	}
	return spec.BaseSHA256, nil
}

// object states what a job touches, from saved records only.
func (r *Runner) object(j *jobs.Job, branches func(*jobs.Job) (json.RawMessage, error)) (policy.Object, error) {
	var o policy.Object
	if j.Proposal != "" {
		raw, e := branches(j)
		if e != nil {
			return o, e
		}
		return o, json.Unmarshal(raw, &o)
	}
	spec, t, e := r.spec(j.TaskID)
	if e != nil || j.Executor != spec.Executor {
		return o, policy.ErrDenied
	}
	o = policy.Object{Study: t.Study, Synthetic: t.Synthetic, BaseRunSHA256: spec.BaseSHA256, Selection: t.Selection}
	if t.Selection != "" {
		raw, e := r.s.Root.ReadFile("selections/" + t.Selection + "/selection.json")
		if e != nil {
			return o, policy.ErrDenied
		}
		o.SelectionSHA256 = hash(raw)
	}
	switch j.Kind {
	case "model_turn":
		o.WallSeconds = turnSeconds
	case "tool_call":
		var a toolArgs
		if len(j.Args) > 0 && json.Unmarshal(j.Args, &a) != nil {
			return o, policy.ErrDenied
		}
		if a.Scope != "" {
			o.Scopes = []string{a.Scope}
		}
		if a.Run != "" {
			if o.BaseRunSHA256, e = r.baseOf(spec, a.Run); e != nil {
				return o, e
			}
		}
		if j.Tool == "describe_unit" {
			a, e := r.access(spec, t)
			o.Excerpt = e == nil && a.Level == "excerpt"
		}
	}
	return o, nil
}

func (r *Runner) begin(q Request, kind, from string) (Spec, jobs.Task, error) {
	none := func(e error) (Spec, jobs.Task, error) { return Spec{}, jobs.Task{}, e }
	q.Goal, q.By = strings.TrimSpace(q.Goal), strings.TrimSpace(q.By)
	if q.RequestID == "" || len(q.RequestID) > 200 || q.Study == "" || q.Base == "" || q.Goal == "" || q.By == "" || q.Limits.Turns < 1 || q.Limits.Cost < 0 {
		return none(ErrInvalid)
	}
	if e := withoutSecret(q.Settings, q.RequestID, q.Goal, q.By, q.Sample); e != nil {
		return none(e)
	}
	x, e := r.executor(q.Settings)
	if e != nil {
		return none(e)
	}
	if q.Executor != "" && q.Executor != x.Fingerprint() {
		return none(ErrExecutor)
	}
	run := lineage.Open(filepath.Join(r.runs, q.Base))
	if !run.Eligibility.OK() || run.Declaration.Study.ID != q.Study {
		return none(fmt.Errorf("%w：基準運行不屬於這個研究", ErrInvalid))
	}
	v, e := baseline.OpenVerified(filepath.Join(r.runs, q.Base))
	if e != nil {
		return none(e)
	}
	defer v.Close()
	spec := Spec{Schema: "ariadne.agent-task/v1", RequestID: q.RequestID, Kind: kind, Base: q.Base, BaseSHA256: v.RunSHA256(), Fields: q.Fields, Settings: q.Settings, Executor: x.Fingerprint(), Limits: q.Limits, Proposal: q.Proposal}
	spec.Hints = q.Hints
	if q.Sample != "" {
		spec.Sample = hash([]byte(q.Sample))
	}
	if spec.TaskID, e = r.name(spec, "agent-"+Letters(q.RequestID)); e != nil {
		return none(e)
	}
	t := jobs.Task{ID: spec.TaskID, Study: q.Study, Synthetic: jobs.KindOf(run.Declaration.Synthetic), Branch: run.Declaration.Branch.ID, Selection: q.Selection, Goal: q.Goal, Channel: q.Settings.ID, By: q.By, ContinuesFrom: from}
	return spec, t, nil
}

// Preview stages the visible copy that a new task would work with.
func (r *Runner) Preview(q Request) (Copy, error) {
	spec, t, e := r.begin(q, "task", "")
	if e != nil {
		return Copy{}, e
	}
	return r.copy(spec, t)
}
func (r *Runner) copy(spec Spec, t jobs.Task) (Copy, error) {
	a, e := r.access(spec, t)
	if e != nil {
		return Copy{}, e
	}
	c, e := r.catalog(spec)
	if e != nil {
		return Copy{}, e
	}
	id := fmt.Sprintf("copy-%s-v%d", spec.TaskID, a.PolicyVersion)
	record, e := c.Stage(r.s, id, a, []egress.Reference{{Kind: "copy", Seed: spec.TaskID}})
	return Copy{ID: id, SHA256: record.SHA256, Level: record.Level}, e
}

// withoutSecret refuses text that holds the credential of the channel. Its form is not
// known, so no general rule finds it.
func withoutSecret(s model.Settings, texts ...string) error {
	secret, e := s.Secret()
	if e == nil && secret != "" && slices.ContainsFunc(texts, func(v string) bool { return strings.Contains(v, secret) }) {
		return fmt.Errorf("%w：內容含有通道的憑據", egress.ErrRestricted)
	}
	return e
}

// check applies the outgoing rules to text before anything keeps it.
func (r *Runner) check(spec Spec, t jobs.Task, text string) error {
	a, e := r.access(spec, t)
	if e != nil {
		return e
	}
	c, e := r.catalog(spec)
	if e != nil {
		return e
	}
	return c.Check(r.s, a, []byte(text))
}

// Create registers a task for a channel that passed its capability test.
func (r *Runner) Create(q Request) (string, error) {
	spec, t, e := r.begin(q, "task", "")
	if e != nil {
		return "", e
	}
	return spec.TaskID, r.create(q, spec, t, nil)
}
func (r *Runner) create(q Request, spec Spec, t jobs.Task, handoff *Handoff) error {
	var old Spec
	if e := load(r.s, specFile(spec.TaskID), &old); e == nil {
		// A retry can come after a policy change. The first copy stays.
		if handoff == nil && spec.Kind == "task" && (old.Copy == nil || q.Copy != old.Copy.SHA256) {
			return jobs.ErrConflict
		}
		spec.Copy = old.Copy
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	} else if spec.Kind == "task" {
		if e = passed(r.s, spec.Settings.ID, spec.Executor); e != nil {
			return e
		}
		shown, e := r.copy(spec, t)
		if e != nil {
			return e
		}
		if handoff == nil && q.Copy != shown.SHA256 {
			return fmt.Errorf("%w：請先核對可見副本 %s（級別 %s）", ErrInvalid, shown.SHA256, shown.Level)
		}
		spec.Copy = &shown
	}
	for _, text := range []string{t.Goal, q.Sample} {
		if e := r.check(spec, t, text); e != nil && old.TaskID == "" {
			return e
		}
	}
	e := r.s.Locked(func() error {
		if e := r.s.RepairDirtyLocked(); e != nil {
			return e
		}
		if !spec.Discussion {
			// The discussion that has this id already may not be a task yet.
			if _, e := r.s.Root.Lstat(OpeningFile(spec.RequestID)); !errors.Is(e, os.ErrNotExist) {
				return errors.Join(jobs.ErrConflict, e)
			}
		}
		if e := r.s.Task(t); e != nil {
			return e
		}
		if handoff != nil {
			if e := r.s.CreateLocked(handoffFile(t.ID), handoff); e != nil && !errors.Is(e, os.ErrExist) {
				return e
			}
		}
		e := r.s.CreateLocked(specFile(t.ID), spec)
		if !errors.Is(e, os.ErrExist) {
			return e
		}
		// Another process may have stored the same task in the meantime.
		if e = load(r.s, specFile(t.ID), &old); e != nil {
			return e
		}
		spec.Copy = old.Copy
		a, _ := json.Marshal(old)
		b, _ := json.Marshal(spec)
		if string(a) != string(b) {
			return jobs.ErrConflict
		}
		return nil
	})
	if e != nil || handoff != nil {
		return e
	}
	if spec.Kind == "capability" {
		_, e = r.input(t, "sample", q.Sample, "", 0)
	} else if !spec.Discussion {
		_, e = r.input(t, "goal", t.Goal, "", 0)
	}
	return e
}

type Input struct {
	RequestID string `json:"request_id"`
	ID        string `json:"input_id"`
	SHA256    string `json:"text_sha256"`
	// Materials is the version that the words of a discussion are about.
	Materials int `json:"materials,omitempty"`
}

func inputsFile(task string) string { return "tasks/" + task + "/agent-inputs.json" }
func (r *Runner) inputs(task string) ([]Input, error) {
	var list []Input
	e := load(r.s, inputsFile(task), &list)
	if errors.Is(e, os.ErrNotExist) {
		e = nil
	}
	return list, e
}

// Handed checks that every input is there once, that it is from somebody, and that it
// says what it was registered as.
func (r *Runner) Handed(task string, list []Input) error {
	for i, x := range list {
		if !x.Typed() && !strings.HasPrefix(x.RequestID, handback) || slices.ContainsFunc(list[:i], func(old Input) bool { return old.ID == x.ID || old.RequestID == x.RequestID }) {
			return Broken(inputsFile(task), "", nil)
		}
		text, e := egress.Words(r.s, task, x.ID)
		if e != nil {
			return Broken(egress.InputFile(task, x.ID), "", e)
		}
		if hash([]byte(text)) != x.SHA256 {
			return Broken(inputsFile(task), "", nil)
		}
	}
	return nil
}

// AddInput queues the researcher's words for the next turn. A request id adds
// its text once. Turns that were already sent never change.
func (r *Runner) AddInput(task, request, text string) (Input, error) {
	if talk, e := r.Discusses(task); talk || e != nil {
		return Input{}, errors.Join(ErrInvalid, e) // its messages are kept and checked by Say
	}
	return r.addInput(task, request, text, 0)
}

func (r *Runner) addInput(task, request, text string, materials int) (Input, error) {
	spec, t, e := r.spec(task)
	if e != nil {
		return Input{}, e
	}
	if request == "" || strings.TrimSpace(text) == "" || spec.Kind != "task" {
		return Input{}, ErrInvalid
	}
	if e = errors.Join(withoutSecret(spec.Settings, request, text), r.check(spec, t, text)); e != nil {
		return Input{}, e
	}
	return r.input(t, said(request), text, "", materials)
}
func (r *Runner) input(t jobs.Task, request, text, takeover string, materials int) (Input, error) {
	x := Input{RequestID: request, SHA256: hash([]byte(text)), Materials: materials}
	find := func() (list []Input, found bool, e error) {
		if list, e = r.inputs(t.ID); e != nil {
			return nil, false, e
		}
		for _, old := range list {
			if old.RequestID != request {
				continue
			}
			if old.SHA256 != x.SHA256 || old.Materials != x.Materials {
				return nil, false, jobs.ErrConflict
			}
			x = old
			return list, true, nil
		}
		return list, false, nil
	}
	if _, found, e := find(); e != nil || found {
		return x, e
	}
	id, e := egress.RecordDecision(r.s, t.ID, t.By, text, takeover)
	if e != nil {
		return x, e
	}
	return x, r.s.Locked(func() error {
		// A concurrent retry can have won. Only listed inputs are ever sent.
		list, found, e := find()
		if e != nil || found {
			return e
		}
		x.ID = id
		return r.s.SaveLocked(inputsFile(t.ID), append(list, x))
	})
}

// Stop ends the task. Work that waits is withdrawn and running work is asked
// to stop. A turn that was already sent is still received and settled.
func (r *Runner) Stop(task string) error {
	if _, _, e := r.spec(task); e != nil {
		return e
	}
	if e := r.s.Locked(func() error {
		e := r.s.CreateLocked(stopFile(task), map[string]string{"at": time.Now().UTC().Format(time.RFC3339Nano)})
		if errors.Is(e, os.ErrExist) {
			return nil
		}
		return e
	}); e != nil {
		return e
	}
	active, e := r.s.Active()
	if e != nil {
		return e
	}
	for _, j := range active {
		if j.TaskID != task || j.Terminal() {
			continue
		}
		if e := r.s.Control(j.ID, "stop"); e != nil && !errors.Is(e, jobs.ErrConflict) {
			return e
		}
	}
	return nil
}

// Pause keeps a task from sending another turn. A turn that is on its way
// cannot be held. Its answer and the calls in it are still finished. A sample
// runs through in one go and cannot be held either.
func (r *Runner) Pause(task string) error {
	spec, _, e := r.spec(task)
	if e != nil {
		return e
	}
	if spec.Kind != "task" {
		return ErrInvalid
	}
	return r.s.Locked(func() error {
		return r.s.SaveLocked(pauseFile(task), map[string]string{"at": time.Now().UTC().Format(time.RFC3339Nano)})
	})
}

// Unpause lets the task go on. The caller advances it.
func (r *Runner) Unpause(task string) error {
	if _, _, e := r.spec(task); e != nil {
		return e
	}
	return r.s.Locked(func() error {
		return r.s.RemoveLocked(pauseFile(task))
	})
}

// Paused reports whether the researcher holds the task.
func (r *Runner) Paused(task string) bool {
	_, e := r.s.Root.Lstat(pauseFile(task))
	return !errors.Is(e, os.ErrNotExist)
}

var errHalted = errors.New("核心正在結束，沒有發送")
var errPaused = errors.New("任務已暫停，沒有發送")

// waits is the last word on pauses for every way to send a turn. The caller
// holds dispatch.lock, which a pause takes too.
func (r *Runner) waits(spec Spec) error {
	if r.Halt != nil && r.Halt() {
		return errHalted
	}
	if spec.Kind == "task" && r.Paused(spec.TaskID) {
		return errPaused
	}
	return nil
}
func pauseFile(task string) string { return "tasks/" + task + "/paused.json" }

func (r *Runner) stopped(task string) bool {
	_, e := r.s.Root.Lstat(stopFile(task))
	return !errors.Is(e, os.ErrNotExist)
}

// lease keeps two processes from advancing one task. It only saves work: the
// step index of the job store already prevents a second send. The release is
// explicit: a process that is being started can hold a copy of the file for a
// moment, and closing ours would leave the lock with it.
func (r *Runner) lease(task string) (func(), bool, error) {
	f, e := r.s.Root.OpenFile("tasks/"+task+"/advance.lock", os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, false, e
	}
	e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(e, syscall.EWOULDBLOCK) {
		return nil, false, f.Close()
	}
	if e != nil {
		return nil, false, errors.Join(e, f.Close())
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, true, nil
}

func (r *Runner) Tasks() ([]string, error) {
	dir, e := os.ReadDir(filepath.Join(r.s.Root.Name(), "tasks"))
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	var out []string
	for _, x := range dir {
		if _, e := r.s.Root.Lstat(specFile(x.Name())); e == nil {
			out = append(out, x.Name())
		}
	}
	slices.Sort(out)
	return out, e
}
