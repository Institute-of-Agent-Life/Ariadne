package jobs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type Task struct {
	ID            string    `json:"task_id"`
	Study         string    `json:"study"`
	Synthetic     StudyKind `json:"synthetic,omitzero"`
	Branch        string    `json:"branch"`
	Selection     string    `json:"selection"`
	Goal          string    `json:"goal"`
	Channel       string    `json:"channel"`
	By            string    `json:"by"`
	ContinuesFrom string    `json:"continues_from,omitempty"`
	// Request names the only job of a task that has one, from the first moment.
	// So the job can be stopped before anything else about it is on record.
	Request string `json:"request_id,omitempty"`
}

type Wait string

func (w Wait) MarshalJSON() ([]byte, error) {
	if w == "" {
		return []byte("null"), nil
	}
	return json.Marshal(string(w))
}

type Binding struct {
	GrantNonceSHA256  string          `json:"grant_nonce_sha256,omitempty"`
	Conditions        *Conditions     `json:"conditions,omitempty"`
	ReuseFrom         string          `json:"reuse_from,omitempty"`
	Rerun             bool            `json:"rerun,omitempty"`
	Required          []string        `json:"required,omitempty"`
	RequestID         string          `json:"request_id"`
	Kind              string          `json:"kind"`
	TaskID            string          `json:"task_id"`
	Parent            string          `json:"parent"`
	StepKey           string          `json:"step_key"`
	OriginStep        string          `json:"origin_step"`
	Executor          string          `json:"executor"`
	GrantIDs          []string        `json:"grant_ids"`
	PolicyVersion     int             `json:"policy_version"`
	Continues         string          `json:"continues,omitempty"`
	Proposal          string          `json:"proposal,omitempty"`
	ContentSHA256     string          `json:"content_sha256,omitempty"`
	CodeChange        string          `json:"code_change,omitempty"`
	ContextID         string          `json:"context_id,omitempty"`
	ContextSHA256     string          `json:"context_sha256,omitempty"`
	Tool              string          `json:"tool,omitempty"`
	ArgumentsSHA256   string          `json:"arguments_sha256,omitempty"`
	CallID            string          `json:"call_id,omitempty"`
	CopySHA256        string          `json:"copy_sha256,omitempty"`
	InstructionSHA256 string          `json:"instruction_sha256,omitempty"`
	Yuki              *YukiBinding    `json:"yuki,omitempty"`
	Args              json.RawMessage `json:"args,omitempty"`
}
type YukiBinding struct {
	Origin          string          `json:"origin"`
	RequestPersonID string          `json:"request_person_id"`
	Entry           string          `json:"binding_id"`
	Conversation    string          `json:"conversation_id"`
	Operation       string          `json:"operation"`
	Target          string          `json:"target"`
	AgentTarget     json.RawMessage `json:"agent_target"`
	Payload         json.RawMessage `json:"payload"`
	PayloadHash     string          `json:"payload_hash"`
}
type Job struct {
	Binding
	Schema        string            `json:"schema"`
	ID            string            `json:"job_id"`
	Runs          string            `json:"runs,omitempty"`
	Version       int               `json:"version,omitempty"`
	Exec          string            `json:"exec"`
	Outcome       string            `json:"outcome"`
	Waiting       Wait              `json:"waiting"`
	StopRequested bool              `json:"stop_requested"`
	CostState     string            `json:"cost_state"`
	Cost          int64             `json:"cost"`
	Usage         map[string]int64  `json:"usage,omitempty"`
	Evidence      map[string]string `json:"evidence"`
	Executed      bool              `json:"executed,omitempty"`
	UsageConflict bool              `json:"usage_conflict,omitempty"`
	Accepted      string            `json:"accepted,omitempty"`
	Note          string            `json:"note,omitempty"`
	Cause         *Cause            `json:"cause,omitempty"`
	Receipt       *Receipt          `json:"receipt,omitempty"`
	Price         *int64            `json:"price,omitempty"`   // of a search, if the database raised or lowered it since
	Records       string            `json:"records,omitempty"` // where the database would find a search, as it was sent
	Resolution    *Resolution       `json:"resolution,omitempty"`
	// Wall time is charged from these two marks. An empty end means that
	// nothing recorded when the work stopped.
	Began string `json:"began_at,omitempty"`
	Ended string `json:"ended_at,omitempty"`
}
type Receipt struct {
	ReplySHA256   string            `json:"reply_sha256,omitempty"`
	JobID         string            `json:"job_id"`
	Outcome       string            `json:"outcome"`
	Run           string            `json:"run,omitempty"`
	RunSHA256     string            `json:"run_sha256,omitempty"`
	Version       int               `json:"version,omitempty"`
	PreviewSHA256 string            `json:"preview_sha256,omitempty"`
	Complete      bool              `json:"complete,omitempty"`
	ExitCodes     []int             `json:"exit_codes,omitempty"`
	Scripts       map[string]string `json:"scripts,omitempty"`
	Reason        string            `json:"reason,omitempty"`
	Keys          []string          `json:"keys,omitempty"`
	Ended         string            `json:"ended_at,omitempty"`
	Amount        *int64            `json:"amount,omitempty"` // what a search costs, until it is settled
	// Evidence says for a remote job which layers were proven. Without it the
	// end of the job counts as proof, as it does for a local process.
	Evidence map[string]string `json:"evidence,omitempty"`
}
type Grant struct {
	Nonce  string `json:"nonce"`
	Digest string `json:"binding_sha256"`
	State  string `json:"state"`
}
type Resolution struct {
	AcceptUnknownCost bool   `json:"accept_unknown_cost,omitempty"`
	ConfirmUsage      bool   `json:"confirm_usage,omitempty"`
	Outcome           string `json:"outcome"`
	NotFound          bool   `json:"not_found"`
	ExitEvidence      string `json:"exit_evidence"`
	Artifact          string `json:"artifact"`
	ProviderID        string `json:"provider_id"`
	Usage             *int64 `json:"usage"`
	AcceptRisk        bool   `json:"accept_risk"`
	Reason            string `json:"reason"`
}
type Store struct {
	Root                         *os.Root
	ReplayPolicy, RepairMetering func() error
	ValidateIdentity             func(string) error
	ResourceObject               func(*Job) (json.RawMessage, error)
	// Identify adds the kind of its study to a task from before that was recorded.
	Identify           func(Task) Task
	InitializeMetering func() error
	RepairCharge       func(*Job) error
	// CheckAllocation returns a Loss if the policy of the job cannot be read, joined
	// with os.ErrNotExist if it is gone for certain.
	CheckAllocation func(j *Job, study refs.Study, channel, grant string) error
	CheckPrice      func(*Job) error
	// Hooks run under dispatch.lock. Reserve and release are keyed by job;
	// charging is keyed by (job, usage source) even across a process crash.
	Check, Reserve, Release func(*Job) error
	// Clear runs last, when everything is reserved and nothing is debited or
	// issued yet. If it refuses, the reservation is given back.
	Clear           func(*Job) error
	CheckStorage    func(*Job) error
	CheckGrant      func(*Job) error
	RequireIdentity bool
	// MayPause reports whether policy can park a job. Paused reports whether
	// it already recorded a reason to park this one.
	MayPause        func(*Job) bool
	Paused          func(*Job) (bool, error)
	PreviewIdentity func(Binding) bool
	Charge          func(*Job, string, int64) error
	Query           func(*Job) (string, *Receipt, error)
	// Provider names a remote request as the other side knows it.
	Provider func(*Job) string
	// Gated promises that external work of this store waits at a gate of its
	// own, which opens only after AcceptLocked recorded the start.
	Gated bool
	// P03-specific reservation and evidence operations.
	CheckConflict, CheckDebit                          func(*Job) error
	Restore, Debit, Validate, Started, CheckVoid, Void func(*Job) error
	Inspect                                            func(*Job) (*Receipt, error)
	// CheckProbe is installed only on the dispatcher's one-shot store
	// after a live probe. It is never part of the persisted request.
	CheckProbe  func(Binding) bool
	VerifyReuse func(*Job) error
	Commit      func(*Job, *Receipt) error
	Fault       func(string) error
}

func (s *Store) stage(name string) error {
	if s.Fault != nil {
		return s.Fault(name)
	}
	return nil
}
func (j *Job) dir() string  { return "jobs/" + j.ID + "/" }
func (j *Job) script() bool { return j.Kind == "run" || j.Kind == "preview" }

// Pausable reports whether the processes of a job can be held where they are.
// Nothing outside this machine can.
func (j *Job) Pausable() bool { return j.script() && j.Exec == "started" && !j.StopRequested }

// Jobs lists the jobs of a task, or all of them, in the order of their ids.
func (s *Store) Jobs(task string) ([]*Job, error) {
	names, e := s.names("jobs")
	if e != nil {
		return nil, e
	}
	out := []*Job{}
	for _, id := range names {
		if !strings.HasPrefix(id, "job-") {
			continue
		}
		j, e := s.Get(id)
		if errors.Is(e, os.ErrNotExist) {
			continue // a registration that was interrupted or is in conflict
		}
		if e != nil {
			return nil, e
		}
		if task == "" || j.TaskID == task {
			out = append(out, j)
		}
	}
	return out, nil
}
func (j *Job) Terminal() bool {
	return j.Exec == "exited" || j.Exec == "abandoned" || j.Exec == "unverified"
}
func (s *Store) Get(id string) (*Job, error) {
	j, e := s.projection(id)
	if e != nil {
		return nil, e
	}
	if j.ReuseFrom != "" && j.Exec == "exited" && j.Outcome == "succeeded" && s.VerifyReuse != nil {
		if e := s.VerifyReuse(j); e != nil {
			return nil, e
		}
	}
	return j, nil
}
func (s *Store) projection(id string) (*Job, error) {
	if !safe.MatchString(id) {
		return nil, ErrConflict
	}
	var j Job
	if e := s.load("jobs/"+id+"/job.json", &j); e != nil {
		return nil, e
	}
	if j.ID != id || ID(j.RequestID) != id || j.Schema != "ariadne.job/v1" {
		return nil, ErrUnverified
	}
	return &j, nil
}
func (j *Job) executed() bool {
	return j.Executed || j.Accepted != "" || j.Exec == "started" || j.CostState == "committed" || len(j.Usage) > 0
}

// Named lists the ids that jobs have been given, also those of registrations that
// were interrupted.
func (s *Store) Named() ([]string, error) { return s.names("jobs") }

// Forgotten reports a request that was registered and whose job is gone. A request
// that is being registered, or that was in conflict, has no job because none was
// saved. The files are looked at in the order in which a registration writes them.
func (s *Store) Forgotten(request string) (bool, error) {
	id := ID(request)
	if _, e := s.Root.Lstat("requests/" + request + ".json"); e != nil {
		return false, missing(e)
	}
	var now Job
	if e := s.load(registering, &now); e == nil && now.ID == id {
		return false, nil
	} else if missing(e) != nil {
		return false, e
	}
	for _, name := range []string{conflictDir + id + ".json", "jobs/" + id + "/job.json"} {
		if _, e := s.Root.Lstat(name); e == nil || missing(e) != nil {
			return false, missing(e)
		}
	}
	return true, nil
}

// missing leaves only the errors that do not just say that a file is not there.
func missing(e error) error {
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	return e
}

func (s *Store) save(j *Job, kind string) error {
	j.Executed = j.executed()
	if e := s.Root.MkdirAll(j.dir(), 0700); e != nil {
		return e
	}
	if e := s.Root.WriteFile("jobs/.dirty", []byte(j.ID), 0600); e != nil {
		return e
	}
	if e := s.Emit(kind, j.TaskID, j.ID, j); e != nil {
		return e
	}
	if e := s.stage(kind + "-synced"); e != nil {
		return e
	}
	if e := s.project(j.dir()+"job.json", j); e != nil {
		return e
	}
	if j.Exec == "abandoned" || j.Exec == "exited" && j.CostState == "settled" {
		if e := s.Root.Remove("active/" + j.ID); e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
	}
	if e := s.Root.Remove("jobs/.dirty"); e != nil {
		return e
	}
	return s.stage(kind)
}
func (s *Store) Task(t Task) error {
	if !safe.MatchString(t.ID) {
		return ErrConflict
	}
	if e := s.stored(t); !errors.Is(e, os.ErrNotExist) {
		return e
	}
	if e := errors.Join(t.Identified(), s.follows(t)); e != nil {
		return e
	}
	if e := s.Emit("task", t.ID, "", t); e != nil {
		return e
	}
	return s.project("tasks/"+t.ID+"/task.json", t)
}

// stored returns ErrConflict if another task has the id, and os.ErrNotExist if
// none has.
func (s *Store) stored(t Task) error {
	var prior Task
	if e := s.load("tasks/"+t.ID+"/task.json", &prior); e != nil {
		return e
	}
	if !t.Repeats(prior) {
		return ErrConflict
	}
	return nil
}
func (s *Store) Active() ([]*Job, error) {
	f, e := s.Root.Open("active")
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	ids, e := f.Readdirnames(-1)
	if e != nil {
		return nil, e
	}
	var out []*Job
	for _, id := range ids {
		if !strings.HasPrefix(id, "job-") {
			continue
		}
		j, e := s.Get(id)
		if errors.Is(e, os.ErrNotExist) {
			if _, err := s.Conflict(id); err == nil {
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			j = new(Job)
			e = s.load("active/"+id, j)
		}
		if e != nil {
			return nil, e
		}
		out = append(out, j)
	}
	return out, nil
}
func (s *Store) checkOrigin(j *Job) error {
	if j.StopRequested {
		return ErrConflict
	}
	list, e := s.Active()
	if e != nil {
		return e
	}
	for _, a := range list {
		if a.ID != j.ID && a.OriginStep == j.OriginStep && (a.Exec == "intent" || a.Exec == "started" || a.Exec == "unverified" || a.StopRequested) {
			return ErrConflict
		}
	}
	return nil
}
func (s *Store) review(j *Job) error {
	if e := s.checkOrigin(j); e != nil {
		return e
	}
	if e := s.TakenLocked(j); e != nil {
		return e
	}
	if s.Check != nil {
		return s.Check(j)
	}
	return nil
}
func (s *Store) Dispatch(b Binding) (*Job, error) {
	return s.dispatch(b, nil)
}

// ExecuteExternal pins the live executor while it obtains acceptance and
// result evidence. The callback reports them through Accept and FinishExternal.
// A retry returns the original job without invoking the callback again.
func (s *Store) ExecuteExternal(b Binding, run func(*Job) error) (*Job, error) {
	if b.ReuseFrom != "" {
		return nil, ErrUnverified
	}
	if b.Kind == "preview" || b.Kind == "run" || run == nil {
		return nil, ErrConflict
	}
	return s.dispatch(b, run)
}
func (s *Store) dispatch(b Binding, run func(*Job) error) (*Job, error) {
	var j *Job
	var lease *leased
	err := s.Locked(func() error {
		if e := s.RecoverLocked(); e != nil {
			return e
		}
		var nonce string
		var err error
		if !safe.MatchString(b.TaskID) {
			return ErrConflict
		}
		t := Task{ID: b.TaskID}
		if e := s.load("tasks/"+b.TaskID+"/task.json", &t); e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
		if run != nil && s.RequireIdentity && b.Executor == "" {
			return ErrConflict
		}
		j, nonce, err = s.Begin(b, t, "", 0, nil)
		if err != nil || nonce == "" {
			return err
		}
		if run == nil {
			if j.script() {
				return nil
			}
			return s.write(j.handoffFile(), delivered, false) // the caller has it now
		}
		lease, err = s.lock(j.dir()+"run.lock", true)
		return err
	})
	if lease == nil {
		return j, err
	}
	defer lease.Close()
	if err != nil {
		return nil, err
	}
	if j, err = s.handoff(j.ID); err != nil {
		return nil, err
	}
	if err = run(j); err != nil {
		return nil, err
	}
	return s.Get(j.ID)
}

// Begin is called under dispatch.lock. A P03 caller supplies the legacy
// registration writer to keep its exact authorization binding readable.
func (s *Store) Begin(b Binding, t Task, runs string, version int, register func() error) (*Job, string, error) {
	if !safe.MatchString(b.RequestID) || !safe.MatchString(t.ID) || t.ID != b.TaskID || b.StepKey == "" || b.OriginStep == "" || !slices.Contains([]string{"run", "preview", "model_turn", "tool_call", "assist", "yuki", LibrarySearch}, b.Kind) {
		return nil, "", ErrConflict
	}
	if _, err := json.Marshal(b); err != nil {
		return nil, "", ErrConflict
	}
	if b.Kind == "model_turn" && (b.ContextID == "" || b.ContextSHA256 == "") ||
		b.Kind == "tool_call" && (b.Tool == "" || b.ArgumentsSHA256 == "" || b.CallID == "") ||
		b.Kind == "assist" && (b.CopySHA256 == "" || b.InstructionSHA256 == "") ||
		b.Kind == LibrarySearch && !b.searches() ||
		b.Kind == "yuki" && (b.Yuki == nil || b.Yuki.Origin == "" || b.Yuki.Operation == "" || b.Yuki.PayloadHash == "") {
		return nil, "", ErrConflict
	}
	if b.Continues != "" {
		prior, e := s.Get(b.Continues)
		if e != nil || prior.OriginStep != b.OriginStep {
			return nil, "", ErrConflict
		}
	}
	// Only a model turn asks for a call, except that a continued task first
	// reads the numbers that were handed to it.
	if b.Kind == "tool_call" && b.Parent == "" && (t.ContinuesFrom == "" || b.Tool != "describe_run") {
		return nil, "", ErrConflict
	}
	if b.Parent != "" {
		parent, e := s.Get(b.Parent)
		if e != nil || parent.TaskID != b.TaskID || b.Kind == "tool_call" && parent.Kind != "model_turn" || (b.Kind == "run" || b.Kind == "preview") && parent.Kind != "tool_call" {
			return nil, "", ErrConflict
		}
	}
	id := ID(b.RequestID)
	if _, err := s.Root.Lstat(conflictDir + id + ".json"); !errors.Is(err, os.ErrNotExist) {
		return nil, "", ErrConflict
	}
	if old, e := s.Get(id); e == nil {
		// The grant is allocated by the store, never by the retrying caller.
		if b.GrantNonceSHA256 == "" {
			b.GrantNonceSHA256 = old.GrantNonceSHA256
		}
		if sum(raw(old.Binding)) != sum(raw(b)) || old.Version != version || old.Runs != runs {
			return nil, "", ErrConflict
		}
		if e := s.stored(t); errors.Is(e, os.ErrNotExist) {
			return nil, "", fmt.Errorf("%w：任务 %s 的记录不在了", ErrUnverified, t.ID)
		} else if e != nil {
			return nil, "", e
		}
		return old, "", nil
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, "", e
	}
	if said, e := s.Stops(t.ID, id); e != nil {
		return nil, "", e
	} else if len(said) > 0 {
		return nil, "", ErrStopped
	}
	if b.ReuseFrom != "" && (s.CheckProbe == nil || !s.CheckProbe(b)) {
		return nil, "", ErrUnverified
	}
	if b.GrantNonceSHA256 != "" {
		return nil, "", ErrConflict
	}
	if b.Kind != "preview" || runs == "" {
		if e := s.CheckPreviewClaim(b.RequestID, "", ""); e != nil {
			return nil, "", e
		}
	}
	reuse, err := s.repeat(b)
	if err != nil {
		return reuse, "", err
	}
	if s.InitializeMetering != nil {
		if e := s.InitializeMetering(); e != nil {
			return nil, "", e
		}
	}
	if e := s.Task(t); e != nil {
		return nil, "", e
	}
	nonce := token()
	b.GrantNonceSHA256 = sum([]byte(nonce))
	j := &Job{Binding: b, Schema: "ariadne.job/v1", ID: id, Runs: runs, Version: version, Exec: "registered", Evidence: map[string]string{"plan": "present", "command": "missing", "execution": "missing", "artifacts": "missing", "review": "missing", "adoption": "missing"}}
	// The lock serializes first registrations. Preserve the whole binding
	// before publishing any of the three independent indexes.
	for _, name := range []string{j.stepFile(), j.requestFile(), registering} {
		if _, e := s.Root.Lstat(name); !errors.Is(e, os.ErrNotExist) {
			return nil, "", ErrConflict
		}
	}
	if e := s.write(registering, j, false); e != nil {
		return nil, "", e
	}
	if e := s.register(j, register); e != nil {
		return nil, "", e
	}
	if len(b.Required) > 0 {
		if b.Kind != "tool_call" || b.Tool != "request_run" {
			return nil, "", ErrConflict
		}
		return j, "", s.pending(j, b.Required)
	}
	if reuse != nil {
		if e := s.review(j); errors.Is(e, ErrHeld) {
			return nil, "", s.block(j, e)
		} else if e != nil {
			return nil, "", e
		}
		r := *reuse.Receipt
		r.JobID = j.ID
		j.Receipt = &r
		j.Exec = "exited"
		j.Outcome = "succeeded"
		j.CostState = "settled"
		j.Evidence["artifacts"] = "present"
		return j, "", s.save(j, "reused")
	}
	return s.issue(j, nonce)
}

// block ends a registration that its last check refused.
func (s *Store) block(j *Job, cause error) error {
	if errors.Is(cause, ErrHeld) {
		j.Note = cause.Error()
	}
	j.because(causeOf(cause))
	j.Exec = "exited"
	j.Outcome = "blocked"
	j.CostState = "settled"
	return errors.Join(cause, s.save(j, "blocked"))
}

// refuse blocks a registration and gives back what it holds.
func (s *Store) refuse(j *Job, cause error) error {
	if j.CostState == "reserved" && s.Release != nil {
		if e := s.Release(j); e != nil {
			return e
		}
	}
	return s.block(j, cause)
}

func (s *Store) issue(j *Job, nonce string) (*Job, string, error) {
	// The check below can publish a risk record. Save the nonce first, so an
	// interruption between the two leaves a registration that can be resumed.
	if s.MayPause != nil && s.MayPause(j) {
		if err := s.write(j.dir()+"pending-nonce.json", nonce, false); err != nil {
			return nil, "", err
		}
	}
	if e := s.review(j); e != nil {
		if errors.Is(e, ErrRisk) {
			if err := s.write(j.dir()+"pending-nonce.json", nonce, false); err != nil {
				return nil, "", err
			}
			j.Waiting = "paused"
			return j, "", s.save(j, "waiting")
		}
		// A changed price can park a registration after its first hold.
		return nil, "", s.refuse(j, e)
	}
	if s.Reserve != nil {
		if e := s.Reserve(j); e != nil {
			if errors.Is(e, ErrBudget) {
				// Confirmation resumes this registration and must issue the
				// nonce committed by its first event.
				if err := s.write(j.dir()+"pending-nonce.json", nonce, false); err != nil {
					return nil, "", err
				}
				j.Waiting = "budget_confirm"
				return j, "", s.save(j, "waiting")
			}
			return nil, "", e
		}
	}
	j.Waiting = ""
	j.CostState = "reserved"
	if err := s.stage("cost-reserved"); err != nil {
		return nil, "", err
	}
	if !j.script() && s.CheckPrice != nil {
		if e := s.CheckPrice(j); e != nil {
			if !errors.Is(e, ErrBudget) {
				return nil, "", e
			}
			if e = s.write(j.dir()+"pending-nonce.json", nonce, false); e != nil {
				return nil, "", e
			}
			j.Waiting = "budget_confirm"
			return j, "", s.save(j, "waiting")
		}
	}
	if s.Clear != nil {
		if e := s.Clear(j); e != nil {
			return nil, "", s.refuse(j, e)
		}
	}
	if j.Kind == "run" && s.Debit != nil {
		if e := s.Debit(j); e != nil {
			return nil, "", e
		}
	}
	if err := s.stage("after-debit"); err != nil {
		return nil, "", err
	}
	g := Grant{nonce, sum(raw(j.Binding)), "issued"}
	if e := s.write(j.dir()+"grant.json", g, false); e != nil {
		return nil, "", e
	}
	if e := s.stage("issued"); e != nil {
		return nil, "", e
	}
	if err := s.stage("before-reserved"); err != nil {
		return nil, "", err
	}
	j.Exec = "reserved"
	if e := s.save(j, "reserved"); e != nil {
		return nil, "", e
	}
	if !j.script() {
		// Before the job can be found on its way to a start.
		if e := s.write(j.handoffFile(), held, false); e != nil {
			return nil, "", e
		}
	}
	j.Exec = "intent"
	return j, g.Nonce, s.save(j, "intent")
}
func (s *Store) Continue(id string) (*Job, error) {
	return s.continueWaiting(id, "budget_confirm", "budget_confirmed", nil, nil)
}
func (s *Store) ContinueExternal(id string, run func(*Job) error) (*Job, error) {
	if run == nil {
		return nil, ErrConflict
	}
	return s.continueWaiting(id, "budget_confirm", "budget_confirmed", nil, run)
}
func (s *Store) ContinueRiskExternal(id string, check, run func(*Job) error) (*Job, error) {
	if check == nil || run == nil {
		return nil, ErrConflict
	}
	return s.continueWaiting(id, "paused", "risk_approved", check, run)
}
func (s *Store) continueWaiting(id string, waiting Wait, event string, check, run func(*Job) error) (*Job, error) {
	before, e := s.Get(id)
	if e != nil {
		return nil, e
	}
	if before.script() != (run == nil) {
		return nil, ErrConflict
	}
	l, err := s.lock("dispatch.lock", false)
	if err != nil {
		return nil, err
	}
	defer l.Close()
	if err = s.RecoverLocked(); err != nil {
		return nil, err
	}
	j, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if j.Exec != "registered" || j.Waiting != waiting {
		return nil, ErrConflict
	}
	var nonce string
	if err = s.load(j.dir()+"pending-nonce.json", &nonce); err != nil || nonce == "" || sum([]byte(nonce)) != j.GrantNonceSHA256 {
		return nil, ErrUnverified
	}
	if j.Kind == "run" && s.CheckDebit != nil {
		if err = s.CheckDebit(j); err != nil {
			return nil, err
		}
	}
	if check != nil {
		if err = s.checkOrigin(j); err != nil {
			return nil, err
		}
		if err = check(j); err != nil {
			return nil, err
		}
	}
	j.Waiting = ""
	if err = s.save(j, event); err != nil {
		return nil, err
	}
	j, nonce, err = s.issue(j, nonce)
	if err != nil || nonce == "" {
		return j, err
	}
	if !j.script() {
		lease, err := s.lock(j.dir()+"run.lock", true)
		if err != nil {
			return nil, err
		}
		defer lease.Close()
		l.Close()
		if j, err = s.handoff(id); err != nil {
			return nil, err
		}
		if err = run(j); err != nil {
			return nil, err
		}
		return s.Get(id)
	}
	if err = s.Deliver(j, nonce, func() { l.Close() }); err != nil {
		return nil, err
	}
	return s.Wait(id)
}
func (s *Store) change(id string, fn func(*Job) error) error {
	return s.Locked(func() error {
		j, e := s.Get(id)
		if e != nil {
			return e
		}
		return fn(j)
	})
}
func (s *Store) Accept(id, provider string) error {
	return s.change(id, func(j *Job) error {
		return s.accept(j, provider)
	})
}

// Enter lets work inside this program start, unless it was stopped or taken
// over since it was handed out. An error means that nothing ran, and ErrTaken
// or ErrConflict that the work can be given up.
func (s *Store) Enter(id, name string) error {
	return s.change(id, func(j *Job) error {
		if e := s.StoppedLocked(j); e != nil {
			return errors.Join(ErrConflict, e)
		}
		if e := s.TakenLocked(j); errors.Is(e, ErrTaken) {
			return errors.Join(e, s.stopLocked(j, causeOf(e)))
		} else if errors.Is(e, ErrHeld) {
			return errors.Join(ErrConflict, e, s.stopLocked(j, causeOf(e)))
		} else if e != nil {
			// A record that cannot be read may be a takeover of this work.
			return errors.Join(ErrConflict, e)
		}
		return s.accept(j, name)
	})
}
func (s *Store) accept(j *Job, provider string) error { return s.acceptAt(j, provider, now()) }
func (s *Store) acceptAt(j *Job, provider, at string) error {
	if provider == "" {
		return ErrConflict
	}
	return s.start(j, provider, at)
}

// start records that work left. What the provider calls it may not be known yet.
func (s *Store) start(j *Job, provider, at string) error {
	if j.script() || j.Exec != "intent" {
		return ErrConflict
	}
	j.Accepted = provider
	j.Began = at
	j.Exec = "started"
	j.CostState = "committed"
	return s.save(j, "started")
}
func (s *Store) lost(j *Job) error {
	j.Executed = j.executed()
	j.Exec = "unverified"
	j.CostState = "unknown"
	return s.save(j, "unverified")
}
func (s *Store) Lost(id string) error {
	return s.change(id, func(j *Job) error {
		if !j.script() && j.Exec == "unverified" {
			return nil
		}
		if j.script() || j.Exec != "intent" && j.Exec != "started" {
			return ErrConflict
		}
		j.Ended = now()
		return s.lost(j)
	})
}
func (s *Store) FinishExternal(id string, r Receipt) error {
	return s.change(id, func(j *Job) error {
		if j.script() || j.Exec != "started" {
			return ErrConflict
		}
		r.JobID = id
		j.Ended = now()
		return s.finish(j, &r)
	})
}
func (s *Store) finish(j *Job, r *Receipt) error {
	if r.JobID != j.ID || !slices.Contains([]string{"failed", "stopped", "succeeded", "blocked"}, r.Outcome) {
		return ErrUnverified
	}
	for _, layer := range []string{"execution", "artifacts"} {
		if v := r.Evidence[layer]; r.Evidence != nil && v != "present" && (v != "missing" || r.Outcome == "succeeded") {
			return ErrUnverified
		}
	}
	if s.Commit != nil && j.script() {
		if e := s.Commit(j, r); e != nil {
			return e
		}
	}
	j.Exec = "exited"
	j.Outcome = r.Outcome
	j.Receipt = r
	if j.Ended == "" {
		j.Ended = r.Ended
	}
	j.Waiting = ""
	if j.StopRequested && j.Outcome == "succeeded" {
		j.Note = "停止请求早于成功退出"
	}
	j.Evidence["execution"] = "present"
	if r.Outcome == "succeeded" {
		j.Evidence["artifacts"] = "present"
	}
	for layer, v := range r.Evidence {
		j.Evidence[layer] = v
	}
	if !j.script() {
		j.CostState = "unknown"
	}
	if e := s.save(j, "exited"); e != nil {
		return e
	}
	if j.script() {
		return s.settle(j, "local", 0)
	}
	return nil
}
func (s *Store) settle(j *Job, source string, amount int64) error {
	if j.UsageConflict || j.conflictingUsage() || source == "" || amount < 0 {
		return ErrConflict
	}
	if r := j.Resolution; r != nil && r.Usage != nil && (r.ProviderID != source || *r.Usage != amount) {
		return ErrConflict
	}
	if n, ok := j.Usage[source]; ok {
		if n != amount {
			return ErrConflict
		}
		return nil
	}
	if s.Charge != nil {
		if e := s.fillTimes(j); e != nil {
			return e
		}
		if e := s.Charge(j, source, amount); e != nil {
			return e
		}
	}
	if j.Usage == nil {
		j.Usage = map[string]int64{}
	}
	j.Usage[source] = amount
	j.Cost += amount
	j.CostState = "settled"
	return s.save(j, "settled")
}
func (s *Store) Settle(id, source string, amount int64) error {
	return s.change(id, func(j *Job) error {
		if j.Exec != "exited" && j.Exec != "unverified" {
			return ErrConflict
		}
		if e := s.checkUsage(j, source, amount); e != nil {
			return e
		}
		return s.settle(j, source, amount)
	})
}

// OneCharge reports a job whose saved reply names its only provider request. A
// second name for the same usage would count it twice.
func (j *Job) OneCharge() bool {
	return j.Kind == "model_turn" && j.Accepted != "" && j.Receipt != nil && j.Receipt.ReplySHA256 != ""
}

// checkUsage compares a charge with the saved reply. A reply that cannot be
// read now may still show another amount later, so it settles nothing.
func (s *Store) checkUsage(j *Job, source string, amount int64) error {
	if j.Kind == LibrarySearch && j.Receipt != nil && j.Receipt.Amount != nil && (source != j.Accepted || amount != *j.Receipt.Amount) {
		return ErrConflict
	}
	if !j.OneCharge() {
		return nil
	}
	if n, ok := j.Usage[source]; ok && n == amount {
		return nil
	}
	if source != j.Accepted || len(j.Usage) > 0 {
		return ErrConflict
	}
	_, t, e := s.Turn(j)
	if e != nil {
		return fmt.Errorf("%s 的回覆無法核對: %w", j.ID, ErrUnverified)
	}
	if t.Usage != nil && *t.Usage != amount {
		return ErrConflict
	}
	return nil
}

// eventTime returns when the journal first recorded this kind of event.
func (s *Store) eventTime(j *Job, kind string) (string, error) {
	events, e := s.Read(&Cursor{})
	if e != nil {
		return "", e
	}
	for _, event := range events {
		if event.JobID == j.ID && event.Type == kind {
			return event.At, nil
		}
	}
	return "", nil
}

// fillTimes completes the two times that jobs from an earlier version lack.
// Without any record of the end, the reservation limits the charge.
func (s *Store) fillTimes(j *Job) (e error) {
	if !j.executed() {
		return nil
	}
	if j.Ended == "" && j.Kind == "model_turn" {
		if _, t, e := s.Turn(j); e == nil {
			j.Ended = t.At.UTC().Format(time.RFC3339Nano)
		}
	}
	if j.Ended == "" {
		if j.Ended, e = s.eventTime(j, "exited"); e != nil {
			return e
		}
	}
	// Work that a later recovery accepted can have a start after its end. The
	// grant is then the latest time known to come before the work.
	end, bad := time.Parse(time.RFC3339Nano, j.Ended)
	usable := func() bool {
		start, e := time.Parse(time.RFC3339Nano, j.Began)
		return e == nil && (bad != nil || !start.After(end))
	}
	for _, kind := range []string{"started", "intent"} {
		if usable() {
			return nil
		}
		if j.Began, e = s.eventTime(j, kind); e != nil {
			return e
		}
	}
	return nil
}

// A lost response may replace committed with unknown in the projection.
// A later negative lookup cannot undo historical acceptance or usage.
func (s *Store) executionRecorded(j *Job) (bool, error) {
	if j.executed() || j.Note == historyGap {
		return true, nil
	}
	events, e := s.Read(&Cursor{})
	if e != nil {
		return false, e
	}
	seen := false
	for _, event := range events {
		if event.JobID != j.ID {
			continue
		}
		var prior Job
		if json.Unmarshal(event.Data, &prior) != nil || prior.ID != j.ID || prior.RequestID != j.RequestID {
			return false, ErrUnverified
		}
		seen = seen || event.Type == j.Exec
		if event.Type == "started" || event.Type == "committed" || event.Type == "settled" || prior.executed() {
			return true, nil
		}
	}
	// An absent tail is not proof of non-execution.
	return !seen, nil
}

func (j *Job) conflictingUsage() bool {
	r := j.Resolution
	if r == nil || r.Usage == nil || len(j.Usage) == 0 && j.CostState != "settled" {
		return false
	}
	n, ok := j.Usage[r.ProviderID]
	return !ok || len(j.Usage) != 1 || n != *r.Usage || j.Cost != n
}

// leadsTo reports whether a log that holds next can follow a file that holds r.
// A decision about how a job ended may be followed by one about its cost.
func (r *Resolution) leadsTo(next *Resolution) bool {
	if r == nil || next != nil && sum(raw(r)) == sum(raw(next)) {
		return true
	}
	return next != nil && r.Usage == nil && next.Usage != nil && next.ConfirmUsage && next.Outcome == r.Outcome
}

func (g Grant) matches(j *Job) bool {
	return g.Nonce != "" && sum([]byte(g.Nonce)) == j.GrantNonceSHA256 && g.Digest == sum(raw(j.Binding))
}

func (s *Store) Resolve(id string, r Resolution) error { return s.resolve(id, r, false) }

// ResolveHeld is Resolve for a caller that holds the search since before it looked
// for stored results.
func (s *Store) ResolveHeld(id string, r Resolution) error { return s.resolve(id, r, true) }

func (s *Store) resolve(id string, r Resolution, held bool) error {
	if _, err := s.Conflict(id); err == nil {
		return s.resolveConflict(id, r)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return s.change(id, func(j *Job) error {
		if j.UsageConflict || j.conflictingUsage() {
			return ErrConflict
		}
		if old := j.Resolution; old != nil && old.Usage != nil && j.CostState != "settled" && (r.Usage == nil || *r.Usage != *old.Usage || r.ProviderID != old.ProviderID) {
			return ErrConflict // an earlier decision waits for its charge
		}
		if j.Exec == "registered" && j.Waiting == "budget_confirm" {
			if r.Outcome != "abandoned" || strings.TrimSpace(r.Reason) == "" || r.Usage != nil || r.ProviderID != "" {
				return ErrUnverified
			}
			if recorded, e := s.executionRecorded(j); e != nil || recorded || !s.noPipelineStages(j) {
				return ErrUnverified
			}
			for _, name := range []string{"grant.json", "started"} {
				if name == "grant.json" && j.Kind == LibrarySearch {
					continue // it had one when its price changed, and only its start says that it left
				}
				if _, err := s.Root.Lstat(j.dir() + name); !errors.Is(err, os.ErrNotExist) {
					return ErrUnverified
				}
			}
			// Ordinary price waits have no hold. A price increase detected
			// after Reserve has an explicit commitment but no execution grant.
			j.Resolution = &r
			if j.CostState == "reserved" && s.Release != nil {
				return s.abandon(j)
			}
			j.Exec, j.Outcome, j.Waiting, j.CostState = "abandoned", "abandoned", "", "settled"
			return s.save(j, "abandoned")
		}
		if j.Kind == LibrarySearch {
			release, e := s.closing(j, r, held)
			if e != nil {
				return e
			}
			defer release()
		}
		if j.Exec == "exited" && j.CostState == "unknown" && !j.script() {
			// The job has ended and only its cost is open.
			if r.Usage == nil || *r.Usage < 0 || !j.called(r.ProviderID) || !r.ConfirmUsage || strings.TrimSpace(r.Reason) == "" {
				return ErrUnverified
			}
			if r != (Resolution{ConfirmUsage: true, Outcome: j.Outcome, ProviderID: r.ProviderID, Usage: r.Usage, Reason: r.Reason}) {
				return ErrConflict
			}
			if old := j.Resolution; old != nil && old.Usage != nil && sum(raw(old)) != sum(raw(&r)) {
				return ErrConflict // the same amount, but for another reason
			}
			if e := s.checkUsage(j, r.ProviderID, *r.Usage); e != nil {
				return e
			}
			// The decision is kept before the charge. A charge that is found later
			// then still says why.
			j.Resolution, j.Accepted = &r, r.ProviderID
			if e := s.save(j, "resolved"); e != nil {
				return e
			}
			return s.settle(j, r.ProviderID, *r.Usage)
		}
		if j.Exec != "unverified" || !slices.Contains([]string{"abandoned", "succeeded", "stopped", "failed"}, r.Outcome) {
			return ErrConflict
		}
		if r.AcceptRisk && strings.TrimSpace(r.Reason) == "" {
			return ErrUnverified
		}
		proof := false
		if r.Usage != nil || r.ProviderID != "" {
			if j.script() || r.Outcome == "abandoned" || r.Usage == nil || *r.Usage < 0 || strings.TrimSpace(r.ProviderID) == "" || !j.called(r.ProviderID) {
				return ErrUnverified
			}
			if len(j.Usage) > 0 {
				if amount, ok := j.Usage[r.ProviderID]; !ok || len(j.Usage) != 1 || amount != *r.Usage || amount != j.Cost {
					return ErrConflict
				}
			} else if !r.ConfirmUsage {
				return ErrUnverified
			}
			proof = true
		}
		if r.NotFound {
			if j.Kind != "yuki" || r.Outcome != "abandoned" || s.Query == nil {
				return ErrUnverified
			}
			state, result, e := s.Query(j)
			if e != nil || state != "not_found" || result != nil {
				return ErrUnverified
			}
			proof = true
		}
		var verified *Receipt
		if r.ExitEvidence != "" || r.Artifact != "" {
			if r.Outcome == "abandoned" || !j.script() || s.Inspect == nil {
				return ErrUnverified
			}
			var e error
			verified, e = s.Inspect(j)
			if e != nil || verified == nil || (verified.JobID != "" && verified.JobID != j.ID) || verified.Outcome != r.Outcome {
				return ErrUnverified
			}
			if r.ExitEvidence != "" {
				var receipt Receipt
				if r.ExitEvidence != j.dir()+"receipt.json" || s.load(r.ExitEvidence, &receipt) != nil || receipt.JobID != j.ID || receipt.Outcome != r.Outcome || receipt.RunSHA256 != verified.RunSHA256 || receipt.PreviewSHA256 != verified.PreviewSHA256 || receipt.Run != verified.Run || receipt.Version != verified.Version {
					return ErrUnverified
				}
			}
			if r.Artifact != "" && (j.Kind != "run" || verified.Run == "" || r.Artifact != verified.Run) {
				return ErrUnverified
			}
			proof = true
		}
		if r.Outcome == "abandoned" {
			if j.script() {
				if recorded, e := s.executionRecorded(j); e != nil || recorded || !s.noPipelineStages(j) {
					return ErrUnverified
				}
			}
			hold := j.script() && j.GrantNonceSHA256 == ""
			if !j.script() {
				var e error
				hold, e = s.executionRecorded(j)
				if e != nil {
					return e
				}
			}
			if !hold {
				j.Resolution = &r
				return s.abandon(j)
			}
			if !r.AcceptUnknownCost {
				return ErrUnverified
			}
			// Resolve the origin only. The reservation remains outstanding.
			proof = true
		}
		if !j.script() && j.Kind != LibrarySearch && (r.Outcome == "failed" || r.Outcome == "stopped") {
			proof = true
		}
		if !proof && !r.AcceptRisk {
			return ErrUnverified
		}
		j.Resolution = &r
		if verified != nil {
			verified.JobID = j.ID
			if e := s.write(j.dir()+"receipt.json", verified, false); e != nil {
				return e
			}
			return s.finish(j, verified)
		}
		if j.Kind == LibrarySearch {
			j.Accepted = r.ProviderID
		}
		j.Exec = "exited"
		j.Outcome = r.Outcome
		j.StopRequested = false
		if e := s.save(j, "resolved"); e != nil {
			return e
		}
		if r.Usage != nil && r.ProviderID != "" {
			return s.settle(j, r.ProviderID, *r.Usage)
		}
		return nil
	})
}
func (s *Store) abandon(j *Job) error { return s.cancelUnstarted(j, false) }
func (s *Store) cancelUnstarted(j *Job, blocked bool) error {
	reject := func() error {
		if j.Resolution != nil {
			return ErrUnverified
		}
		return s.lost(j)
	}
	var g Grant
	e := s.load(j.dir()+"grant.json", &g)
	if j.script() {
		if j.GrantNonceSHA256 == "" {
			return reject()
		}
		if j.Resolution == nil {
			if recorded, err := s.executionRecorded(j); err != nil || recorded || !s.noPipelineStages(j) {
				return reject()
			}
		}
		if _, err := s.Root.Lstat(j.dir() + "started"); !errors.Is(err, os.ErrNotExist) {
			return reject()
		}
		// An interrupted registration may predate grant issuance. Manual
		// resolutions always require the complete, bound grant.
		if e == nil {
			if !g.matches(j) || !slices.Contains([]string{"issued", "consumed", "revoked"}, g.State) || g.State == "consumed" && j.Resolution == nil {
				return reject()
			}
		} else if j.Exec != "registered" || !errors.Is(e, os.ErrNotExist) {
			return reject()
		}
		if j.Kind == "run" && j.ReuseFrom == "" {
			if s.CheckVoid == nil && j.Runs != "" || s.CheckVoid != nil && s.CheckVoid(j) != nil {
				return reject()
			}
		}
	}
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return reject()
	}
	// Record the pending release only after the grant and P03 evidence
	// have passed validation. Invalid resolutions must leave no intent.
	if j.Resolution != nil && s.Release != nil {
		if err := s.SaveLocked(j.dir()+"pending-release.json", j.Resolution); err != nil {
			return err
		}
	}
	if e == nil {
		g.State = "revoked"
		if e = s.write(j.dir()+"grant.json", g, false); e != nil {
			return e
		}
	}
	if j.Kind == "run" && j.ReuseFrom == "" && s.Void != nil {
		if e := s.Void(j); e != nil {
			return reject()
		}
	}
	if s.Release != nil && j.ReuseFrom == "" {
		if e := s.Release(j); e != nil {
			return e
		}
	}
	j.CostState = "settled"
	j.Waiting = ""
	if blocked {
		j.Exec = "exited"
		j.Outcome = "blocked"
		return s.save(j, "blocked")
	}
	j.Exec = "abandoned"
	j.Outcome = "abandoned"
	if e = s.save(j, "abandoned"); e != nil {
		return e
	}
	if j.Resolution != nil && s.Release != nil {
		return s.RemoveLocked(j.dir() + "pending-release.json")
	}
	return nil
}
func (s *Store) pending(j *Job, requirements []string) error {
	id := j.ID
	item := map[string]any{"tool_call": id, "origin_step": j.OriginStep, "required": requirements}
	if e := s.write("pending/"+id+".json", item, false); e != nil {
		return e
	}
	j.Exec = "exited"
	j.Outcome = "blocked"
	j.CostState = "settled"
	return s.save(j, "blocked")
}
