// Package assist lets a local coding assistant edit scripts in a restricted
// copy. It records which files changed. It never applies or runs a change.
package assist

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

var (
	ErrSandbox   = errors.New("沙箱不可用")
	ErrStopped   = errors.New("已停止，助手未啟動")
	ErrCopy      = errors.New("可見副本與登記或封存不符")
	ErrSetting   = errors.New("助手設定無效")
	ErrWithdrawn = errors.New("外發授權已縮小或撤回")
)

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// Channel holds the researcher's settings for one assistant.
type Channel struct {
	Adapter string // codex, claude, agy or fake
	Model   string
	// ConfigDirs are the only readable folders inside the home folder.
	ConfigDirs []string
	// Credential names one environment variable. Its value reaches only the
	// assistant process.
	Credential string
	Limit      time.Duration // can only shorten the reserved time
	Grace      time.Duration
}

type Runner struct {
	Store   *jobs.Store
	Catalog *egress.Catalog
	Runs    string // folder of archived runs
	Run     string // run that the copy was made from
	Sources []string
	Channel Channel
	// Price converts reported usage into units of the price table. Without it
	// only usage that already names an amount is settled.
	Price func(Usage) (int64, bool)

	launcher string // replaced only by tests of a broken sandbox
	uuid     func(string) (string, error)
	holders  func(string) (writers, users int, err error)
}

type Exit struct {
	State  string `json:"state"` // not_started, exited, killed, timeout, stopped, unverified
	Code   int    `json:"code"`
	Signal string `json:"signal,omitempty"`
}

type Reason struct {
	Code   string `json:"code"`
	Path   string `json:"path,omitempty"`
	Detail string `json:"detail,omitempty"`
}

type Result struct {
	Job               string           `json:"job"`
	Executor          string           `json:"executor_fingerprint"`
	CopySHA256        string           `json:"copy_sha256"`
	InstructionSHA256 string           `json:"instruction_sha256"`
	ProfileSHA256     string           `json:"profile_sha256"`
	Exit              Exit             `json:"exit"`
	Author            *policy.Identity `json:"author"`
	Changes           []Change         `json:"changes"`
	CodeChange        string           `json:"code_change"`
	Reasons           []Reason         `json:"reasons"`
}

func folder(id string) string     { return "assist/" + id }
func copyDir(id string) string    { return folder(id) + "/copy" }
func resultFile(id string) string { return folder(id) + "/result.json" }

// Deliveries are found again from the request, so a retry reads the same ones.
func copyID(request string) string {
	return egress.DeliveryID("assist-copy-", jobs.ID(request))
}
func textID(request string) string {
	return egress.DeliveryID("assist-text-", jobs.ID(request))
}

// Deliveries names what Prepare stages for a request.
func Deliveries(request string) (files, instruction string) {
	return copyID(request), textID(request)
}

// Prepare stages the visible copy and the instruction. The two digests belong
// in the job binding. An excerpt grant with a count is used once for each.
func (r *Runner) Prepare(request string, a egress.Access, seed string, instruction []egress.Reference) (copySHA, instructionSHA string, err error) {
	for _, ref := range instruction {
		if ref.Kind != "input" && ref.Kind != "template" {
			return "", "", egress.ErrRestricted
		}
	}
	text, err := r.Catalog.Stage(r.Store, textID(request), a, instruction)
	if err != nil {
		return "", "", err
	}
	files, err := r.Catalog.Stage(r.Store, copyID(request), a, []egress.Reference{{Kind: "copy", Seed: seed}})
	if err != nil {
		return "", "", err
	}
	return files.SHA256, text.SHA256, nil
}

// Identify measures the assistant for a channel. Its working folder is the
// parent of every copy, so one identity covers all jobs of a workspace.
func (r *Runner) Identify(tool policy.Tool, requested, reported policy.Model) (policy.Identity, error) {
	if err := r.Store.Root.MkdirAll("assist", 0700); err != nil {
		return policy.Identity{}, err
	}
	dir, err := canonical(r.Store.Root.Name() + "/assist")
	if err != nil {
		return policy.Identity{}, err
	}
	return policy.Identify(policy.Executor{Kind: "cli", Tool: tool, Model: requested, Workdir: dir, Destinations: []string{dir}}, reported, nil)
}

// Start registers and performs one delegation. A retry returns the first job.
func (r *Runner) Start(b jobs.Binding) (*jobs.Job, error) {
	if b.Kind != "assist" {
		return nil, jobs.ErrConflict
	}
	r.Sweep() // whatever cannot be cleaned now stays marked for the next time
	return r.Store.ExecuteExternal(b, r.Execute)
}

// Execute is the callback for ExecuteExternal, ContinueExternal and
// policy.ResumeExternal. The job layer calls it at most once for a job.
func (r *Runner) Execute(j *jobs.Job) error {
	x := &work{Runner: r, job: j, result: Result{Job: j.ID, Executor: j.Executor, CopySHA256: j.CopySHA256, InstructionSHA256: j.InstructionSHA256, Changes: []Change{}, Reasons: []Reason{}}}
	p, err := x.prepare()
	if err == nil {
		err = r.Store.Boundary("assist-ready")
	}
	if err != nil {
		return x.notStarted(err)
	}
	if err = p.start(); err != nil {
		return x.notStarted(errors.Join(ErrSandbox, err))
	}
	if err = r.Store.Boundary("assist-forked"); err == nil {
		err = x.admit(p)
	}
	if err != nil {
		p.dismiss()
		return x.notStarted(err)
	}
	return x.follow(p)
}

// work is one delegation in progress.
type work struct {
	*Runner
	job    *jobs.Job
	secret string
	who    policy.Executor // measured right before the start
	wall   time.Duration
	base   base
	dir    string            // canonical path of the copy
	before []Item            // listing taken right after the copy was written
	after  map[string][]byte // accepted scripts by path
	result Result
}

// permitted runs under dispatch.lock before each irreversible step.
func (x *work) permitted() error {
	j, err := x.Store.Get(x.job.ID)
	if err != nil {
		return err
	}
	if j.Exec != "intent" {
		return ErrStopped
	}
	if err = x.Store.StoppedLocked(j); errors.Is(err, jobs.ErrStopped) {
		return ErrStopped
	} else if err != nil {
		return err
	}
	if err = x.Store.TakenLocked(j); err != nil {
		return err
	}
	if x.Store.Check != nil {
		if err = x.Store.Check(j); err != nil {
			return err
		}
	}
	if err = policy.CheckVolumes(x.Store, x.Runs, x.uuid); err != nil {
		return err
	}
	return x.allowed()
}

// reason keeps no name that repeats a restricted text or the credential.
func (x *work) reason(code, path, detail string) {
	if path != "" && x.withheld(path) {
		path = "(withheld)"
	}
	x.result.Reasons = append(x.result.Reasons, Reason{code, path, detail})
}

// notStarted closes a job whose assistant provably never ran. The job layer
// then returns the held amount.
func (x *work) notStarted(cause error) error {
	code, detail := "not_started", ""
	for err, name := range map[error]string{ErrStopped: "stopped", ErrSandbox: "sandbox_unavailable", ErrCopy: "copy_mismatch", ErrSetting: "invalid_setting", ErrWithdrawn: "disclosure_withdrawn", jobs.ErrUnverified: "volume_or_identity_unverified"} {
		if errors.Is(cause, err) {
			code, detail = name, err.Error()
		}
	}
	var unsaid *jobs.UnsaidError
	if errors.As(cause, &unsaid) {
		detail = unsaid.Error()
	}
	x.result.Exit = Exit{State: "not_started"}
	x.reason(code, "", detail)
	if err := x.save(); err != nil {
		return errors.Join(cause, err)
	}
	if err := x.Store.GiveUp(x.job.ID, "助手未啟動："+code); err != nil {
		// Its start may be on record after all.
		return errors.Join(cause, err, x.Store.Lost(x.job.ID))
	}
	return cause
}

func (x *work) save() error {
	return x.Store.Locked(func() error { return x.Store.CreateLocked(resultFile(x.job.ID), x.result) })
}

// follow owns the assistant from the opening of its gate to the final record.
func (x *work) follow(p *process) error {
	s, id := x.Store, x.job.ID
	defer p.gate.Close()
	// The time runs from the start. Slow records below do not extend it.
	watched := make(chan Exit, 1)
	go func() { watched <- x.watch(p) }()
	exit := sync.OnceValue(func() Exit { return <-watched })
	abort := sync.OnceFunc(func() { close(p.abort) })
	fail := func(err error) error {
		abort()
		exit()
		return errors.Join(err, s.Lost(id))
	}
	if err := s.Boundary("assist-started"); err != nil {
		return fail(err)
	}
	x.result.Exit = exit()
	if x.result.Exit.State == "unverified" {
		x.reason("group_alive", "", "")
		return errors.Join(jobs.ErrUnverified, x.save(), s.Lost(id))
	}
	if err := s.Boundary("assist-exited"); err != nil {
		return fail(err)
	}
	x.logs(p)
	usage := x.usage(p)
	x.author(usage.Model)
	accepted, err := x.collect(p)
	if err != nil {
		return fail(err)
	}
	receipt := jobs.Receipt{Outcome: "failed", ExitCodes: []int{x.result.Exit.Code}}
	switch x.result.Exit.State {
	case "stopped":
		receipt.Outcome, receipt.Reason = "stopped", "stopped"
	case "timeout", "killed":
		receipt.Reason = x.result.Exit.State
	default:
		switch {
		case x.result.Exit.Code != 0:
			receipt.Reason = "exit_nonzero"
		case !accepted:
			receipt.Reason = "change_refused"
		case len(x.result.Changes) == 0:
			receipt.Outcome, receipt.Reason = "succeeded", "no_change"
		default:
			if x.result.CodeChange, err = x.record(); err != nil {
				return fail(err)
			}
			receipt.Outcome, receipt.Reason = "succeeded", "code_only"
			receipt.Keys = []string{x.result.CodeChange}
			receipt.Scripts = map[string]string{}
			for _, c := range x.result.Changes {
				receipt.Scripts[c.Path] = c.After
			}
		}
	}
	x.reason(receipt.Reason, "", "")
	if err = x.save(); err != nil {
		return fail(err)
	}
	if err = s.FinishExternal(id, receipt); err != nil {
		return err
	}
	return x.settle(usage)
}

// usage reads what the assistant reported. A cut stream may lack a part of it,
// so nothing in it counts.
func (x *work) usage(p *process) Usage {
	if p.out.truncated {
		x.reason("usage_incomplete", "", "")
		return Usage{}
	}
	return adapters[x.Channel.Adapter].parse(p.out.text())
}

// author records who wrote the change. The binding keeps the identity that was
// asked for. An assistant that names another model, or none, is on record as
// an unknown one, so that a later review does not take it for verified.
func (x *work) author(reported string) {
	unknown := policy.Model{Vendor: "unknown", Name: "unknown", Version: "unknown"}
	id := policy.Identity{Executor: x.who, Requested: x.who.Model, Reported: unknown}
	switch {
	case x.withheld(reported):
		x.reason("model_withheld", "", "")
	case reported == x.who.Model.Name && reported == x.Channel.Model:
		id.Reported = x.who.Model
	case reported == "":
		x.reason("model_not_reported", "", "")
	default:
		id.Reported.Name = reported
		x.reason("model_differs", "", "")
	}
	if id.Reported != id.Requested {
		id.Executor.Model = unknown
	}
	id.Fingerprint = id.Executor.Fingerprint()
	x.result.Author = &id
}

// settle charges usage only when the assistant named its source and the model
// that was asked for. Otherwise the amount stays held as unknown.
func (x *work) settle(u Usage) error {
	if !usageID.MatchString(u.Source) || x.withheld(u.Source) || u.Model != "" && u.Model != x.Channel.Model {
		return nil
	}
	amount, ok := int64(0), false
	switch {
	case u.Amount != nil:
		amount, ok = *u.Amount, true
	case x.Price != nil:
		amount, ok = x.Price(u)
	}
	if !ok || amount < 0 {
		return nil
	}
	return x.Store.Settle(x.job.ID, u.Source, amount)
}

var usageID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,199}$`)

// withheld reports text that must not be saved or shown.
func (x *work) withheld(s string) bool {
	return s != "" && (x.secret != "" && strings.Contains(s, x.secret) || x.Catalog.Log([]byte(s)) == "")
}

// logs saves each stream only as the disclosure check returned it.
func (x *work) logs(p *process) {
	for i, name := range []string{"stdout", "stderr"} {
		b := []*buffer{&p.out, &p.err}[i]
		text := string(b.text())
		if x.withheld(text) {
			x.reason("log_withheld", name, "")
			continue
		}
		if b.truncated {
			x.reason("log_truncated", name, "")
		}
		if err := x.Store.Root.WriteFile(folder(x.job.ID)+"/"+name+".log", []byte(text), 0600); err != nil {
			x.reason("log_failed", name, "")
		}
	}
}

// base is the part of the archived run that the copy is checked against.
type base struct {
	taken   map[string]bool   // every name of the run, in lower case
	roles   map[string]string // every file the copy may hold
	scripts map[string]string // sha256 by path
	bytes   map[string][]byte
	roots   []string // study folders of the run and its ancestors
}

func (x *work) object() (policy.Object, error) {
	var o policy.Object
	if x.Store.ResourceObject == nil {
		return o, jobs.ErrUnverified
	}
	raw, err := x.Store.ResourceObject(x.job)
	if err != nil || json.Unmarshal(raw, &o) != nil {
		return o, jobs.ErrUnverified
	}
	return o, nil
}

func (r *Runner) grace() time.Duration {
	if r.Channel.Grace > 0 {
		return r.Channel.Grace
	}
	return 10 * time.Second
}

func (c Channel) secret() (string, error) {
	if c.Credential == "" {
		return "", nil
	}
	v := os.Getenv(c.Credential)
	if !variable.MatchString(c.Credential) || slices.Contains(passed, c.Credential) || v == "" {
		return "", ErrSetting // the name may be a pasted value, so do not repeat it
	}
	return v, nil
}

var variable = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// Read returns the result of a finished delegation.
func Read(s *jobs.Store, job string) (*Result, error) {
	b, e := s.Root.ReadFile(resultFile(job))
	if e != nil {
		return nil, e
	}
	var r Result
	if json.Unmarshal(b, &r) != nil || r.Job != job {
		return nil, jobs.ErrUnverified
	}
	return &r, nil
}
