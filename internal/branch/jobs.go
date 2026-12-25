package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

// The P03 reservation stays comparable. Only the immutable registration
// gains the common job fields, with the same binding in the job journal.
type registration struct {
	Binding
	Continues     string   `json:"continues,omitempty"`
	Kind          string   `json:"kind"`
	TaskID        string   `json:"task_id"`
	Parent        string   `json:"parent"`
	StepKey       string   `json:"step_key"`
	OriginStep    string   `json:"origin_step"`
	Executor      string   `json:"executor"`
	GrantIDs      []string `json:"grant_ids"`
	PolicyVersion int      `json:"policy_version"`
	CodeChange    string   `json:"code_change"`
}
type execution struct {
	Binding
	Name   string `json:"manifest"`
	Digest string `json:"manifest_sha256"`
}

func jobBinding(req, kind, proposal, content string, args any) jobs.Binding {
	return jobs.Binding{RequestID: req, Kind: kind, TaskID: "task-" + hash([]byte(proposal))[:32], StepKey: req, OriginStep: jobs.ID(req), Executor: hash([]byte("ariadne-local")), GrantIDs: []string{}, Proposal: proposal, ContentSHA256: content, Args: encode(args)}
}

// job returns the binding of the formal run with all of its identity.
func (b Binding) job(args any) jobs.Binding {
	j := jobBinding(b.RequestID, "run", b.Proposal, b.ContentSHA256, args)
	if b.Executor != "" {
		j.Executor = string(b.Executor)
	}
	b.grants(&j)
	b.Step.apply(&j)
	return j
}
func (b Binding) grants(j *jobs.Binding) {
	j.CodeChange = b.CodeChange
	j.PolicyVersion = b.PolicyVersion
	if b.GrantIDs != "" {
		j.GrantIDs = strings.Split(string(b.GrantIDs), ",")
	}
}
func (b Binding) record() []byte {
	if b.Sweep != "" {
		return encode(b)
	}
	j := b.job(nil)
	return encode(registration{Binding: b, Parent: j.Parent, Continues: j.Continues, PolicyVersion: j.PolicyVersion, Kind: j.Kind, TaskID: j.TaskID, StepKey: j.StepKey, OriginStep: j.OriginStep, Executor: j.Executor, GrantIDs: j.GrantIDs, CodeChange: j.CodeChange})
}
func task(p *Proposal, b *baseData, j jobs.Binding) jobs.Task {
	t := jobs.Task{ID: j.TaskID, Study: b.commands.Study, Synthetic: jobs.KindOf(b.decl.Synthetic), Branch: p.ID, Goal: p.Purpose, Channel: "local", By: p.CreatedBy}
	if p.Selection != nil {
		t.Selection = p.Selection.ID
	}
	return t
}
func decodeRun(j *jobs.Job) (execution, error) {
	var x execution
	if json.Unmarshal(j.Args, &x) != nil || !x.valid() || x.Proposal != j.Proposal || x.RequestID != j.RequestID || x.ContentSHA256 != j.ContentSHA256 {
		return x, ErrConflict
	}
	if x.Step != (Step{}) && x.Step != stepOf(j.Binding) {
		return x, ErrConflict
	}
	by := string(x.Executor)
	if by == "" {
		by = policy.Local()
	}
	if by != j.Executor || string(x.GrantIDs) != strings.Join(j.GrantIDs, ",") || x.PolicyVersion != j.PolicyVersion || x.CodeChange != j.CodeChange {
		return x, ErrConflict
	}
	return x, nil
}
func (d *Dispatcher) store() *jobs.Store {
	return d.storeWith(d.policyObject)
}

// The researcher path has already verified the proposal and loaded the
// entire base in this dispatch. Recheck their bindings for each metering
// call, without decoding every table twice more under dispatch.lock.
// A supervisor or a later recovery opens its own store with the full resolver.
func (d *Dispatcher) registrationStore(p *Proposal, b *baseData) *jobs.Store {
	if d.actor != nil {
		return d.store()
	}
	return d.storeWith(func(j *jobs.Job) (policy.Object, error) {
		if j.Exec != "registered" || j.Executor != policy.Local() || j.CodeChange != "" || j.Proposal != p.ID {
			return d.policyObject(j)
		}
		current, err := d.Proposal(p.ID)
		if err != nil || current.ContentSHA256 != j.ContentSHA256 || current.Base != b.Base || j.Runs != d.runs.Name() {
			return policy.Object{}, ErrStale
		}
		raw, err := readFile(d.runs, b.Run+"/run.json")
		if err != nil || hash(raw) != b.RunSHA256 {
			return policy.Object{}, ErrStale
		}
		return d.objectFor(j, current, b)
	})
}
func (d *Dispatcher) storeWith(resolve policy.Resolver) *jobs.Store {
	s := &jobs.Store{Root: d.work, Fault: d.interrupt, Restore: d.restoreJobRegistration, Started: d.recordStart, Debit: d.debit, CheckVoid: func(j *jobs.Job) error { return d.void(j, false) }, Void: func(j *jobs.Job) error { return d.void(j, true) }, Validate: d.validateGrant, Inspect: d.inspect, Commit: d.commitJob}
	s.Identify = func(t jobs.Task) jobs.Task { return lineage.Identify(d.work, d.runs.Name(), t) }
	policy.Attach(s, resolve)
	s.Clear = d.sourced
	s.CheckConflict = d.checkConflict
	s.CheckDebit = d.checkDebit
	s.VerifyReuse = func(j *jobs.Job) error { _, e := d.reuseResult(j); return e }
	s.PreviewIdentity = func(b jobs.Binding) bool {
		want := jobBinding(b.RequestID, "preview", b.Proposal, b.ContentSHA256, nil)
		d.identify(&want)
		if d.actor == nil && b.CodeChange != "" {
			// These grants came from the policy at registration, not from the caller.
			want.GrantIDs, want.PolicyVersion = b.GrantIDs, b.PolicyVersion
		}
		return stepOf(want) == stepOf(b) && want.Executor == b.Executor && want.PolicyVersion == b.PolicyVersion && reflect.DeepEqual(want.GrantIDs, b.GrantIDs)
	}
	if d.Configure != nil {
		d.Configure(s)
	}
	return s
}
func (d *Dispatcher) Jobs() *jobs.Store { return d.store() }
func (d *Dispatcher) checkDebit(j *jobs.Job) error {
	x, e := decodeRun(j)
	if e != nil {
		return e
	}
	// Budget confirmation can occur after another job has used the slot.
	held, e := d.registrationConflicts(nil)
	if e != nil {
		return e
	}
	if x.SweepKey == "" {
		a, err := d.Authorization(x.Authorization)
		if err != nil {
			return err
		}
		uses, err := list(d.work, x.uses())
		if err != nil {
			return err
		}
		if len(uses)+held.count(x.Binding, uses) >= a.Limit {
			return ErrUnauthorized
		}
	} else if _, blocked := held[x.use()]; blocked {
		return ErrUnauthorized
	}
	return nil
}
func (d *Dispatcher) debit(j *jobs.Job) error {
	if e := d.checkDebit(j); e != nil {
		return e
	}
	x, e := decodeRun(j)
	if e != nil {
		return e
	}
	if e = d.appendStage(x.Binding, "reserved"); e != nil {
		return e
	}
	if e = d.httpStage("reserved-durable"); e != nil {
		return e
	}
	if e = write(d.work, x.use(), encode(Reservation{Binding: x.Binding})); e != nil {
		return e
	}
	return syncDir(d.work, x.uses())
}
func (d *Dispatcher) void(j *jobs.Job, apply bool) error {
	x, e := decodeRun(j)
	if e != nil {
		return e
	}
	// A missing or contradictory P03 record cannot justify freeing a slot.
	reg, e := readJSON[Binding](d.work, x.registration())
	if e != nil || *reg != x.Binding {
		return ErrConflict
	}
	data, e := readFile(d.work, "ledger/"+j.RequestID+".jsonl")
	if e != nil {
		return e
	}
	b, last := parseStages(data, j.RequestID)
	if b != x.Binding || last != "reserved" && last != "registered" {
		return ErrConflict
	}
	u, e := readJSON[Reservation](d.work, b.use())
	if e == nil && (u.Binding != b || u.Result != nil || last != "reserved") {
		return ErrConflict
	}
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	if !apply {
		return nil
	}
	marker := "void/" + j.RequestID + ".json"
	if e = replace(d.work, marker, encode(Reservation{b, &Result{Status: "void"}})); e != nil {
		return e
	}
	if u != nil {
		if e = d.work.Remove(b.use()); e != nil {
			return e
		}
		return syncDir(d.work, b.uses())
	}
	return nil
}

// A void slot blocks a new execution under the original request number.
func (d *Dispatcher) inactiveResult(b Binding) *Result {
	j, err := d.store().Get(jobs.ID(b.RequestID))
	if err != nil || (j.Exec != "abandoned" && !(j.Exec == "registered" && j.Waiting != "")) || j.Runs != d.runs.Name() {
		return nil
	}
	x, err := decodeRun(j)
	if err != nil || x.Binding != b {
		return nil
	}
	reg, err := readJSON[Binding](d.work, b.registration())
	if err != nil || *reg != b {
		return nil
	}
	if _, e := d.work.Lstat("requests/.interrupted-" + b.RequestID + ".json"); e == nil {
		return &Result{Status: "interrupted"}
	}
	return &Result{Status: j.Exec}
}
func (d *Dispatcher) validateGrant(j *jobs.Job) error {
	if e := d.checkRoots(); e != nil {
		return e
	}
	if j.Runs != d.runs.Name() {
		return ErrConflict
	}
	// The last moment at which nothing has started and all of it can be undone.
	// What replaces an input was compared with its source before the permission.
	// Here only the copy that will run is checked, because a supervisor has no
	// source.
	if _, b, e := d.checked(j.Proposal); e != nil {
		return e
	} else if e = d.fit(b); e != nil {
		return e
	}
	if j.Kind == "preview" {
		var owner previewOwner
		if json.Unmarshal(j.Args, &owner) != nil || owner.Proposal != j.Proposal {
			return ErrConflict
		}
		ok, e := d.checkPreview(owner, j.Version, false)
		if e != nil || ok {
			return ErrConflict
		}
		return nil
	}
	x, e := decodeRun(j)
	if e != nil {
		return e
	}
	r, e := readJSON[Binding](d.work, x.registration())
	if e != nil || *r != x.Binding || !d.authorizedBinding(*r) {
		return ErrConflict
	}
	u, e := readJSON[Reservation](d.work, x.use())
	if e != nil || u.Binding != x.Binding || u.Result != nil {
		return ErrConflict
	}
	return nil
}
func (d *Dispatcher) recordStart(j *jobs.Job) error {
	x, e := decodeRun(j)
	if e != nil {
		return e
	}
	return d.appendStage(x.Binding, "started")
}
func (d *Dispatcher) restoreJobRegistration(j *jobs.Job) error {
	x, e := decodeRun(j)
	if e != nil {
		return e
	}
	conflict := errors.Join(ErrConflict, jobs.ErrContradiction)
	for _, file := range []string{x.use(), "jobs/" + j.ID + "/started", "jobs/" + j.ID + "/stages.jsonl", "jobs/" + j.ID + "/grant.json"} {
		if _, err := d.work.Lstat(file); err == nil {
			return conflict
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	data, e := readFile(d.work, "ledger/"+j.RequestID+".jsonl")
	if errors.Is(e, os.ErrNotExist) {
		if e = d.appendStage(x.Binding, "registered"); e != nil {
			return e
		}
	} else {
		// Only the pending .registering job can repair an interrupted
		// first write. Never truncate later stages or another binding.
		want := append(encode(stageEntry{x.Binding, "registered"}), '\n')
		if e != nil {
			return e
		}
		if !bytes.HasPrefix(want, data) {
			return conflict
		}
		if len(data) < len(want) {
			if _, err := d.work.Lstat(x.registration()); err == nil {
				return conflict
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if err := replace(d.work, "ledger/"+j.RequestID+".jsonl", want); err != nil {
				return err
			}
		}
	}
	old, e := readJSON[Binding](d.work, x.registration())
	if errors.Is(e, os.ErrNotExist) {
		if e = d.recoverTemps("requests"); e != nil {
			return e
		}
		return d.publishFile(x.registration(), "register", x.record())
	}
	if e != nil {
		return e
	}
	if *old != x.Binding {
		return conflict
	}
	return nil
}
func (d *Dispatcher) deliver(s *jobs.Store, j *jobs.Job, nonce string) (*jobs.Job, error) {
	e := s.Deliver(j, nonce, d.unlock)
	if e != nil {
		if err := d.relock(); err != nil {
			return nil, err
		}
		if d.interrupt != nil {
			return nil, e
		}
		if err := s.RecoverLocked(); err != nil {
			return nil, err
		}
	}
	d.unlock()
	j, e = s.Wait(j.ID)
	if err := d.httpStage("before-relock"); err != nil {
		return nil, err
	}
	if err := d.relock(); err != nil {
		return nil, err
	}
	return j, e
}
func (owner previewOwner) jobRequest() string {
	if owner.Sweep != "" {
		return "preview-" + canonical(owner)[:32]
	}
	return owner.Request
}
func (d *Dispatcher) previewJob(owner previewOwner, p *Proposal, b *baseData, n int) (*Preview, error) {
	if _, _, e := d.source(p, b); e != nil {
		return nil, e
	}
	request := owner.jobRequest()
	ids, version, e := d.previewGrant(owner, p, b)
	if e != nil {
		return nil, e
	}
	binding := jobBinding(request, "preview", p.ID, p.ContentSHA256, owner)
	Binding{CodeChange: p.codeID(), GrantIDs: ids, PolicyVersion: version}.grants(&binding)
	d.identify(&binding)
	s := d.registrationStore(p, b)
	t, e := d.boundTask(p, b, binding)
	if e != nil {
		return nil, e
	}
	j, nonce, e := s.Begin(binding, t, d.runs.Name(), n, nil)
	if errors.Is(e, jobs.ErrHeld) {
		return nil, fmt.Errorf("%w: %w", ErrConflict, e)
	}
	if errors.Is(e, jobs.ErrConflict) {
		return nil, ErrConflict
	}
	if e != nil {
		return nil, e
	}
	j, e = d.deliver(s, j, nonce)
	if e == nil {
		e = withheld(j)
	}
	if e != nil {
		return nil, e
	}
	if j.Waiting == "paused" {
		return nil, jobs.ErrRisk
	}
	if j.Outcome == "blocked" {
		return nil, policy.ErrDenied
	}
	if j.Receipt != nil && j.Receipt.Reason == ErrPreviewName.Error() {
		return nil, ErrPreviewName
	}
	if j.Exec != "exited" || j.Receipt == nil || !j.Receipt.Complete {
		return nil, fmt.Errorf("%w: %s", ErrStale, j.Exec)
	}
	return d.ReadPreview(p.ID, n)
}
func (d *Dispatcher) runJob(p *Proposal, b *baseData, x Binding, name, digest string, opt RunOptions, c *jobs.Conditions) (*Result, error) {
	binding := x.job(execution{x, name, digest})
	s := d.offers(d.registrationStore(p, b), x, p, b)
	binding.Conditions = c
	binding.Rerun = opt.Rerun
	binding.ReuseFrom = opt.ReuseFrom
	if proof := d.verifiedProbe; proof != nil && proof.binding == x {
		s.CheckProbe = func(b jobs.Binding) bool {
			return b.RequestID == proof.binding.RequestID && b.ReuseFrom == proof.source && b.Conditions != nil && *b.Conditions == proof.conditions
		}
	}
	var register func() error
	if binding.ReuseFrom == "" {
		register = func() error {
			if e := d.appendStage(x, "registered"); e != nil {
				return e
			}
			return d.publishFile(x.registration(), "register", x.record())
		}
	}
	t, e := d.boundTask(p, b, binding)
	if e != nil {
		return nil, e
	}
	j, nonce, e := s.Begin(binding, t, d.runs.Name(), x.Preview.Version, register)
	if errors.Is(e, jobs.ErrHeld) {
		return nil, fmt.Errorf("%w: %w", ErrConflict, e)
	}
	if errors.Is(e, jobs.ErrConflict) {
		return nil, ErrConflict
	}
	if e != nil {
		return nil, e
	}
	if j.ReuseFrom != "" {
		return d.reuseResult(j)
	}
	j, e = d.deliver(s, j, nonce)
	if e == nil {
		e = withheld(j)
	}
	if e != nil {
		return nil, e
	}
	return d.jobResult(j, x, b)
}

// withheld returns ErrHeld for work that a deferral kept from starting, whatever
// was decided since.
func withheld(j *jobs.Job) error {
	if e := j.HeldBy(); e != nil {
		return fmt.Errorf("%w: %w", ErrConflict, e)
	}
	return nil
}
func (d *Dispatcher) joinRun(x Binding, b *baseData) (*Result, error) {
	d.unlock()
	j, e := d.store().Wait(jobs.ID(x.RequestID))
	if err := d.relock(); err != nil {
		return nil, err
	}
	if e != nil {
		return nil, e
	}
	return d.jobResult(j, x, b)
}
func (d *Dispatcher) jobResult(j *jobs.Job, x Binding, b *baseData) (*Result, error) {
	if j.Exec != "exited" || j.Receipt == nil || j.Receipt.Run == "" {
		return &Result{Status: j.Exec}, nil
	}
	return d.result(j.Receipt.Run, x, b.commands.GapExit)
}
func (d *Dispatcher) commitJob(j *jobs.Job, r *jobs.Receipt) error {
	if j.Kind == "preview" {
		if r.Complete {
			v, e := d.ReadPreview(j.Proposal, j.Version)
			if e != nil || r.Version != j.Version || hash(encode(v)) != r.PreviewSHA256 {
				return ErrStale
			}
			_, e = d.indexPreviews(j.Proposal)
			return e
		}
		if r.Outcome != "failed" {
			return ErrStale
		}
		return nil
	}
	x, e := decodeRun(j)
	if e != nil {
		return e
	}
	if r.Run == "" {
		return ErrConflict
	}
	v, e := d.archiveResult(r.Run, x.Binding, -1)
	if e != nil || v.RunSHA256 != r.RunSHA256 {
		return ErrStale
	}
	if (v.Status == "succeeded") != (r.Outcome == "succeeded") || v.Reason != r.Reason || v.Differences != strings.Join(r.Keys, ",") {
		return ErrStale
	}
	if v.Status == "failed" {
		b, e := d.pastBase(x.BaseRun)
		if e != nil {
			return e
		}
		v, e = d.archiveResult(r.Run, x.Binding, b.commands.GapExit)
		if e != nil {
			return e
		}
	}
	u, e := readJSON[Reservation](d.work, x.use())
	if errors.Is(e, os.ErrNotExist) && d.authorizedBinding(x.Binding) {
		return replace(d.work, x.use(), encode(Reservation{x.Binding, v}))
	}
	if e != nil || u.Binding != x.Binding {
		return ErrConflict
	}
	if u.Result != nil {
		if !u.Result.same(*v) {
			return ErrConflict
		}
		return nil
	}
	u.Result = v
	return replace(d.work, x.use(), encode(u))
}

func (d *Dispatcher) execute(j *jobs.Job, g *jobs.Group) (*jobs.Receipt, error) {
	d.group = g
	p, b, e := d.checked(j.Proposal)
	if e != nil || p.ContentSHA256 != j.ContentSHA256 || p.codeID() != j.CodeChange {
		return nil, ErrStale
	}
	if j.Kind == "preview" {
		v, e := d.publishPreview(p, b, j.Version)
		if errors.Is(e, ErrPreviewName) {
			// Retain the rejected execution tree with its job, outside the
			// publication directory. No product of this attempt is visible.
			source := previewPath(p.ID, j.Version) + "/source"
			if err := d.work.Rename(source, "jobs/"+j.ID+"/rejected-source"); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			return &jobs.Receipt{Outcome: "failed", Reason: ErrPreviewName.Error()}, nil
		}
		if e != nil {
			return nil, e
		}
		return previewReceipt(v), nil
	}
	x, e := decodeRun(j)
	if e != nil {
		return nil, e
	}
	line, _, e := baseline.RunDerived(x.Name, j.Runs, func(actual *baseline.Derivation, digest string) error {
		if !x.matches(actual) || x.Digest != digest || !reflect.DeepEqual(actual.Changes, p.Changes) || !reflect.DeepEqual(actual.CodeChange, p.derived()) || !reflect.DeepEqual(actual.Replace, p.replaced()) {
			return ErrStale
		}
		return d.checkRoots()
	}, &baseline.Control{JobID: j.ID, PGID: g.PGID, Start: g.Start, Record: g.Record, Stop: g.Stop})
	if e != nil {
		return nil, e
	}
	if e = d.store().Locked(func() error { return d.appendStage(x.Binding, "published") }); e != nil {
		return nil, e
	}
	if e = d.httpStage("published"); e != nil {
		return nil, e
	}
	return d.runReceipt(x.Binding, strings.Fields(line)[1], p, b)
}
func previewReceipt(v *Preview) *jobs.Receipt {
	outcome := v.Status
	if outcome == "gap" {
		outcome = "failed"
	}
	if v.ExitCode < 0 && v.Error != "" && strings.Contains(v.Error, "signal:") {
		outcome = "stopped"
	}
	return &jobs.Receipt{Outcome: outcome, Version: v.Version, PreviewSHA256: hash(encode(v)), Complete: true, ExitCodes: []int{v.ExitCode}}
}
func (d *Dispatcher) inspect(j *jobs.Job) (*jobs.Receipt, error) {
	if j.Kind == "preview" {
		v, e := d.ReadPreview(j.Proposal, j.Version)
		if e != nil || v.ContentSHA256 != j.ContentSHA256 {
			return nil, ErrStale
		}
		return previewReceipt(v), nil
	}
	x, e := decodeRun(j)
	if e != nil {
		return nil, e
	}
	l := ledger{claims: map[string]Binding{}, slots: map[string]Binding{}, runs: map[string][]string{}, blocked: conflicts{}}
	if e = l.indexRuns(d, map[string]bool{x.Authorization: true}); e != nil {
		return nil, e
	}
	names := l.runs[x.registration()]
	if len(names) != 1 || !valid(names[0]) {
		return nil, ErrConflict
	}
	p, b, e := d.checked(j.Proposal)
	if e != nil {
		return nil, e
	}
	// A duplicate offer requires the source's actual successful probe
	// results to agree with the pre-dispatch fingerprint.
	if j.Exec == "exited" && j.Conditions != nil {
		v, err := baseline.OpenVerified(filepath.Join(j.Runs, names[0]))
		if err != nil {
			return nil, err
		}
		defer v.Close()
		environment, err := environmentDigest(v, false)
		if err != nil || environment != j.Conditions.Environment || d.verifyJob(x.Binding, names[0], v.RunSHA256(), v.Record.Status, false) != nil {
			return nil, ErrStale
		}
	}
	return d.runReceipt(x.Binding, names[0], p, b)
}

type quarantine struct {
	Run    string   `json:"run"`
	SHA256 string   `json:"run_sha256"`
	Reason string   `json:"reason"`
	Keys   []string `json:"keys"`
}

var ErrQuarantine = errors.New("运行已隔离: preview_mismatch")

func (d *Dispatcher) CheckQuarantine(id string) error {
	if !valid(id) {
		return ErrInvalid
	}
	if _, e := d.work.Lstat("quarantine/" + id + ".json"); errors.Is(e, os.ErrNotExist) {
		return nil
	} else if e != nil {
		return e
	}
	return ErrQuarantine
}
func (d *Dispatcher) runReceipt(x Binding, id string, p *Proposal, b *baseData) (*jobs.Receipt, error) {
	v, e := baseline.OpenVerified(filepath.Join(d.runs.Name(), id))
	if e != nil {
		return nil, e
	}
	defer v.Close()
	if !x.matches(v.Record.Derivation) {
		return nil, ErrStale
	}
	r := &jobs.Receipt{Run: id, RunSHA256: v.RunSHA256(), Outcome: v.Record.Status, Scripts: map[string]string{}}
	for _, f := range v.Record.Files {
		if f.Role == "script" {
			r.Scripts[f.Path] = f.SHA256
		}
	}
	for _, step := range v.Record.Steps {
		for _, st := range step.Stages {
			if st.ExitCode != nil {
				r.ExitCodes = append(r.ExitCodes, *st.ExitCode)
				if *st.ExitCode < 0 {
					r.Outcome = "stopped"
				}
			}
		}
	}
	var keys []string
	switch {
	case r.Outcome == "succeeded":
		keys, e = d.drift(x, v, p, b)
	case r.Outcome != "stopped":
		r.Outcome = "failed"
		if p.Scope == scopeInputs {
			keys, e = d.missed(x, v, p, b)
		}
	}
	if e != nil {
		return nil, e
	}
	if len(keys) > 0 {
		r.Outcome = "failed"
		r.Reason = "preview_mismatch"
		r.Keys = keys
		q := quarantine{id, r.RunSHA256, r.Reason, r.Keys}
		if e = replace(d.work, "quarantine/"+id+".json", encode(q)); e != nil {
			return nil, e
		}
	}
	return r, nil
}

// drift lists the keys on which a run differs from the preview that x binds,
// or leaves the scope of the proposal. It records nothing. Of a run that did not
// succeed it compares what the archive has.
func (d *Dispatcher) drift(x Binding, v *baseline.VerifiedRun, p *Proposal, b *baseData) ([]string, error) {
	prev, e := d.ReadPreview(p.ID, x.Preview.Version)
	if e != nil || hash(encode(prev)) != x.Preview.SHA256 {
		return nil, ErrStale
	}
	diff := map[string]bool{}
	next := tables{}
	sample := 0
	for _, level := range []string{"membership", "unit", "sample"} {
		spec := b.decl.Levels[level]
		preview, e := readFile(d.work, previewPath(p.ID, prev.Version)+"/"+strings.TrimPrefix(spec.File, "outputs/"))
		if e != nil {
			return nil, e
		}
		shown, e := readSheet(preview, []string{spec.Key})
		if e != nil {
			return nil, e
		}
		old := shown.table
		if level == "sample" {
			sample = len(old)
		}
		if v.Record.Status != "succeeded" && collected(v, b.result(level)) == "" {
			diff[spec.File] = true
			continue
		}
		formal, e := v.Evidence(spec.File)
		if e != nil {
			return nil, e
		}
		s, e := readSheet(formal, []string{spec.Key})
		if e != nil {
			diff[spec.File] = true
			continue
		}
		t := s.table
		if p.Scope == scopeInputs {
			// A table without rows would hide them.
			for _, c := range columnChanges("", shown.columns, s.columns) {
				diff[level+"."+c.Key] = true
			}
		}
		next[level] = t
		for _, k := range union(old, t) {
			if !reflect.DeepEqual(old[k], t[k]) {
				diff[k] = true
			}
		}
	}
	if len(next) == 3 {
		scope := &Preview{Counts: map[string]int{}}
		b.diff(p, scope, next)
		for _, k := range scope.Outside {
			diff[k] = true
		}
	}
	if p.Scope == scopeInputs {
		// The preview listed what else it wrote by the digest only.
		for file, sha := range prev.Outputs {
			table := slices.ContainsFunc(results, func(level string) bool { return b.result(level) == file })
			if !table && collected(v, file) != sha {
				diff["outputs/"+file] = true
			}
		}
		if e = d.driftInputs(v, p, b, sample, diff); e != nil {
			return nil, e
		}
	}
	return sorted(diff), nil
}

func RecoveryStore(work, runs string) (*jobs.Store, func(), error) {
	d, e := Open(runs, work)
	if e != nil {
		return nil, nil, e
	}
	return d.store(), d.Close, nil
}
func (d *Dispatcher) Supervise(id, nonce string, ready func(), hook func(string) error) error {
	d.interrupt = hook
	return d.store().Supervise(id, nonce, ready, d.execute)
}

// CheckRunEvidence gates use of a P01 archive on the original request's
// protocol. A P03 registration is sufficient only for a genuinely legacy run.
func (d *Dispatcher) CheckRunEvidence(run, digest, status string, x *baseline.Derivation) error {
	if x == nil {
		return nil
	}
	if !valid(x.RequestID) {
		return ErrStale
	}
	reg := "requests/" + x.RequestID + ".json"
	b, e := readJSON[Binding](d.work, reg)
	if e != nil || !b.matches(x) {
		return ErrStale
	}
	if e = d.verifyJobReceipt(*b, run, digest, status, false); e != nil {
		return e
	}
	return d.CheckQuarantine(run)
}

// A failed summary may replay an authenticated mismatch. A consumer of
// P01 estimates must never treat that same receipt as approval.
func (d *Dispatcher) verifyJob(b Binding, run, digest, status string, repair bool) error {
	err := d.verifyJobReceipt(b, run, digest, status, repair)
	if err == ErrQuarantine {
		return nil
	}
	return err
}
func (d *Dispatcher) verifyJobReceipt(b Binding, run, digest, status string, repair bool) error {
	id := jobs.ID(b.RequestID)
	data, e := readFile(d.work, b.registration())
	if e == nil && string(data) == string(encode(b)) {
		if _, err := d.work.Lstat("jobs/" + id); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return ErrStale
	}
	if !repair && (e != nil || string(data) != string(b.record())) {
		return ErrStale
	}
	j, e := d.store().Get(id)
	if e != nil || j.Exec != "exited" || j.Kind != "run" || j.Receipt == nil || j.ReuseFrom != "" || j.Receipt.JobID != id || j.Receipt.Run != run || j.Receipt.RunSHA256 != digest || j.Outcome != j.Receipt.Outcome {
		return ErrStale
	}
	x, e := decodeRun(j)
	if e != nil || x.Binding != b {
		return ErrStale
	}
	receipt, e := readJSON[jobs.Receipt](d.work, "jobs/"+id+"/receipt.json")
	if e != nil || !reflect.DeepEqual(receipt, j.Receipt) {
		return ErrStale
	}
	if receipt.Reason == "preview_mismatch" {
		if status != "succeeded" && status != "failed" && status != "refused" {
			return errors.Join(ErrQuarantine, ErrStale)
		}
		q, e := readJSON[quarantine](d.work, "quarantine/"+run+".json")
		if e != nil || q.Run != run || q.SHA256 != digest || q.Reason != receipt.Reason || !reflect.DeepEqual(q.Keys, receipt.Keys) || j.Outcome != "failed" {
			return errors.Join(ErrQuarantine, ErrStale)
		}
		return ErrQuarantine
	} else if j.Outcome == "succeeded" {
		if status != "succeeded" || j.Evidence["artifacts"] != "present" {
			return ErrStale
		}
	} else if status == "succeeded" || j.Outcome != "failed" && j.Outcome != "stopped" {
		return ErrStale
	}
	return nil
}

// Step ties a tool request and its authorized continuation to their original task.
type Step struct {
	TaskID     string `json:"task_id"`
	Parent     string `json:"parent"`
	StepKey    string `json:"step_key"`
	OriginStep string `json:"origin_step"`
	Continues  string `json:"continues,omitempty"`
}

// Agent carries the caller's policy snapshot, never the local researcher identity.
type Agent struct {
	Step          *Step
	Executor      string
	GrantIDs      []string
	PolicyVersion int
}

func (a Agent) valid() bool {
	if len(a.Executor) != 64 || a.Executor == policy.Local() || a.PolicyVersion < 1 {
		return false
	}
	for _, ch := range a.Executor {
		if !strings.ContainsRune("0123456789abcdef", ch) {
			return false
		}
	}
	for _, id := range a.GrantIDs {
		if !valid(id) {
			return false
		}
	}
	return true
}
func (d *Dispatcher) AgentPreview(a Agent, request, proposal string) (*Preview, error) {
	if !a.valid() {
		return nil, ErrInvalid
	}
	c := *d
	c.actor = &a
	return c.PreviewRequest(request, proposal)
}
func (d *Dispatcher) AgentRun(a Agent, r Request) (*Result, error) {
	if !a.valid() {
		return nil, ErrInvalid
	}
	c := *d
	c.actor = &a
	return c.Run(r)
}
func (x Step) apply(b *jobs.Binding) {
	if x != (Step{}) {
		b.TaskID = x.TaskID
		b.Parent = x.Parent
		b.StepKey = x.StepKey
		b.OriginStep = x.OriginStep
		b.Continues = x.Continues
	}
}
func stepOf(b jobs.Binding) Step {
	return Step{b.TaskID, b.Parent, b.StepKey, b.OriginStep, b.Continues}
}
func (d *Dispatcher) agentReady(request, id string) error {
	a := d.actor
	if a == nil {
		return nil
	}
	if x := a.Step; x != nil {
		if !valid(x.TaskID) || !valid(x.Parent) || x.StepKey == "" || x.OriginStep == "" {
			return ErrConflict
		}
		parent, e := d.store().Get(x.Parent)
		if e != nil || parent.Kind != "tool_call" || parent.TaskID != x.TaskID {
			return ErrConflict
		}
		if x.Continues != "" {
			prior, e := d.store().Get(x.Continues)
			if e != nil || prior.TaskID != x.TaskID || prior.Kind != "tool_call" || prior.Outcome != "blocked" || prior.OriginStep != x.OriginStep {
				return ErrConflict
			}
		}
		p, b, e := d.checked(id)
		if e != nil {
			return ErrConflict
		}
		if _, e = d.agentTask(x.TaskID, task(p, b, jobs.Binding{})); e != nil {
			return e
		}
	}
	s := d.store()
	if _, err := s.Get(jobs.ID(request)); os.IsNotExist(err) {
		return s.ValidateIdentity(a.Executor)
	} else if err != nil {
		return ErrConflict
	}
	return nil
}

// agentTask reads the task of an agent that asks for work on a proposal. The
// proposal has to be of the same study.
func (d *Dispatcher) agentTask(id string, own jobs.Task) (jobs.Task, error) {
	stored, e := readJSON[jobs.Task](d.work, "tasks/"+id+"/task.json")
	if e != nil {
		return own, ErrConflict
	}
	t := lineage.Identify(d.work, d.runs.Name(), *stored)
	same, e := t.SameStudy(own)
	if e == nil && !same {
		e = ErrConflict
	}
	return t, e
}
func (d *Dispatcher) boundTask(p *Proposal, b *baseData, j jobs.Binding) (jobs.Task, error) {
	t := task(p, b, j)
	if d.actor == nil {
		return t, nil
	}
	if d.actor.Step != nil {
		return d.agentTask(j.TaskID, t)
	}
	// This task is named after the proposal. One from before the kind of a study
	// was recorded is therefore still the right one.
	if old, e := readJSON[jobs.Task](d.work, "tasks/"+j.TaskID+"/task.json"); e == nil && old.Study == t.Study && (old.Synthetic == t.Synthetic || old.Synthetic == jobs.Unsaid) {
		return *old, nil
	}
	return t, nil
}
func (d *Dispatcher) identify(b *jobs.Binding) {
	if a := d.actor; a != nil {
		if a.Step != nil {
			a.Step.apply(b)
		}
		b.Executor = a.Executor
		b.GrantIDs = append([]string{}, a.GrantIDs...)
		b.PolicyVersion = a.PolicyVersion
	}
}
func (d *Dispatcher) policyObject(j *jobs.Job) (policy.Object, error) {
	p, b, e := d.checked(j.Proposal)
	if e != nil || p.ContentSHA256 != j.ContentSHA256 || j.Runs != "" && j.Runs != d.runs.Name() {
		return policy.Object{}, ErrStale
	}
	return d.objectFor(j, p, b)
}
func (d *Dispatcher) objectFor(j *jobs.Job, p *Proposal, b *baseData) (policy.Object, error) {
	if p.Code != nil && (j.CodeChange != p.Code.ID || p.change == nil) {
		return policy.Object{}, ErrStale
	}
	o := policy.Object{Study: b.commands.Study, Synthetic: jobs.KindOf(b.decl.Synthetic), BaseRunSHA256: p.Base.RunSHA256, Scopes: []string{p.Scope}}
	for _, step := range b.manifest.Steps {
		o.WallSeconds += int64(step.TimeoutSeconds)
		if j.Kind == "preview" {
			break
		}
	}
	if p.Selection != nil {
		o.Selection = p.Selection.ID
		o.SelectionVersion = p.Selection.Version
		o.SelectionSHA256 = p.Selection.SHA256
	}
	scripts := make(map[string]string)
	for _, file := range b.manifest.Files {
		if file.Role == "script" {
			scripts[file.Path] = file.SHA256
			o.Scripts = append(o.Scripts, file.SHA256)
		}
	}
	if p.Code != nil {
		return policy.ChangedObject(o, scripts, p.change.Raw)
	}
	if j.CodeChange != "" {
		if !valid(j.CodeChange) {
			return policy.Object{}, policy.ErrDenied
		}
		data, err := readFile(d.work, "code_changes/"+j.CodeChange+".json")
		if err != nil {
			return policy.Object{}, policy.ErrDenied
		}
		return policy.ChangedObject(o, scripts, data)
	}

	return o, nil
}
