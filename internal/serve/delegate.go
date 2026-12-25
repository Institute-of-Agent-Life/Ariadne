package serve

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/assist"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ideas"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/yuki"
)

// tool is a channel that carries a whole piece of work itself: a coding
// assistant on this Mac or a Yuki service. The settings name the credential by
// its source and never hold it.
type tool struct {
	ID         string           `json:"id"`
	Provider   string           `json:"provider"` // assist or yuki
	Model      policy.Model     `json:"model,omitzero"`
	Credential model.Credential `json:"credential,omitzero"`
	Seconds    int64            `json:"limit_seconds,omitempty"`

	Adapter    string   `json:"adapter,omitempty"`
	Path       string   `json:"path,omitempty"`
	Version    string   `json:"version,omitempty"`
	ConfigDirs []string `json:"config_dirs,omitempty"`

	Endpoint     string `json:"endpoint,omitempty"`
	Entry        string `json:"entry,omitempty"`
	Device       string `json:"device_id,omitempty"`
	Instance     string `json:"instance_id,omitempty"`
	Conversation string `json:"conversation,omitempty"`
	Timeout      int64  `json:"timeout_seconds,omitempty"`
}

var errNoTool = errors.New("這個通道不承接委派")

func (d *desk) tool(id string) (tool, error) {
	var t tool
	if !plainID.MatchString(id) {
		return t, lineage.ErrBadRequest
	}
	raw, e := d.work.ReadFile(settingsDir + "/" + id + ".json")
	if e != nil {
		return t, e
	}
	var kind struct {
		Provider string `json:"provider"`
	}
	if json.Unmarshal(raw, &kind) != nil || kind.Provider != "assist" && kind.Provider != "yuki" {
		return t, errNoTool
	}
	in := json.NewDecoder(bytes.NewReader(raw))
	in.DisallowUnknownFields()
	if !jobs.UniqueJSON(raw) || in.Decode(&t) != nil || t.ID != id || t.Seconds < 0 || t.Timeout < 0 {
		return tool{}, model.ErrSettings
	}
	if t.Provider == "assist" {
		if t.Endpoint+t.Entry+t.Device+t.Instance+t.Conversation+t.Credential.File != "" || !filepath.IsAbs(t.Path) || t.Version == "" || t.Model.Vendor == "" || t.Model.Name == "" || t.Model.Version == "" {
			return tool{}, model.ErrSettings
		}
		if t.Seconds == 0 {
			t.Seconds = 1800
		}
	} else if t.Adapter+t.Path+t.Version != "" || len(t.ConfigDirs) > 0 || t.Model != (policy.Model{}) || t.Seconds != 0 {
		return tool{}, model.ErrSettings // Yuki chooses its model and its time itself
	} else {
		var e error
		if t.Endpoint, e = yuki.Origin(t.Endpoint); e != nil {
			return tool{}, e
		}
	}
	return t, nil
}

func (t tool) action() string {
	if t.Provider == "yuki" {
		return "yuki_delegate"
	}
	return "assist_code"
}

// assistant sets up the assistant. Its grace is short enough for the end of
// the core.
func (t tool) assistant(s *jobs.Store, runs string) *assist.Runner {
	return &assist.Runner{Store: s, Runs: runs, Channel: assist.Channel{Adapter: t.Adapter, Model: t.Model.Name, ConfigDirs: t.ConfigDirs, Credential: t.Credential.Env,
		Limit: time.Duration(t.Seconds) * time.Second, Grace: 2 * time.Second}}
}
func (t tool) service() yuki.Channel {
	return yuki.Channel{Origin: t.Endpoint, Entry: t.Entry, DeviceID: t.Device, InstanceID: t.Instance, TokenEnv: t.Credential.Env, TokenFile: t.Credential.File, Timeout: time.Duration(t.Timeout) * time.Second}
}
func (d *desk) identify(t tool) (policy.Executor, error) {
	x, e := t.assistant(d.s, d.runs).Identify(policy.Tool{Name: t.Adapter, Version: t.Version, Path: t.Path}, t.Model, t.Model)
	return x.Executor, e
}

// known tells which identities belong to a channel as it is set up now. Only
// the service names the person behind an entry, so there the identities that it
// confirmed before are compared with the settings.
func (d *desk) known(t tool) (func(fp string) bool, error) {
	if t.Provider == "yuki" {
		return func(fp string) bool {
			var x policy.Executor
			raw, e := d.work.ReadFile("policy/executors/" + fp + ".json")
			return e == nil && json.Unmarshal(raw, &x) == nil && x.Fingerprint() == fp && t.service().Confirmed(x)
		}, nil
	}
	x, e := d.identify(t)
	return func(fp string) bool { return fp == x.Fingerprint() }, e
}

// evidence returns what is proven about a channel as it is set up now.
func (d *desk) evidence(t tool) (*agent.Access, error) {
	known, e := d.known(t)
	if e != nil {
		return nil, e
	}
	return agent.Latest(d.s, t.ID, known)
}

// probeTool checks a channel without giving it work.
func (d *desk) probeTool(t tool, study refs.Study) (agent.Access, error) {
	a := agent.NewAccess(t.ID, study, "")
	steps := map[string]*agent.Item{"found": &a.Found, "handshake": &a.Handshake, "authenticated": &a.Authenticated}
	var x policy.Executor
	if t.Provider == "assist" {
		var e error
		if x, e = d.identify(t); e != nil {
			return a, e
		}
		for _, v := range t.assistant(d.s, "").Channel.Probe(d.engine.ctx, t.Path) {
			if at := steps[v.Step]; at != nil {
				at.Passed, at.At, at.Version, at.Detail = v.Present, v.At.Format(time.RFC3339Nano), v.Version, v.Reason
				at.Command = t.Adapter + " " + v.Step
			}
		}
	} else {
		c, e := yuki.Open(t.service())
		if e != nil {
			return a, e
		}
		got, e := c.Connect(d.engine.ctx)
		for _, v := range got.Evidence {
			if at := steps[v.Step]; at != nil {
				at.Passed, at.At, at.Command, at.Detail = true, v.At.Format(time.RFC3339Nano), v.Request, ""
			}
		}
		if e != nil {
			// Without an identity there is nothing to keep the evidence under.
			a.Authenticated.Detail = describe(e)
			return a, nil
		}
		x = got.Executor
	}
	if e := policy.ConfirmExecutor(d.s, x, true); e != nil {
		return a, e
	}
	a.Executor = x.Fingerprint()
	a, e := agent.Keep(d.s, a)
	if e != nil {
		return a, e
	}
	return a.For(d.s, study, t.action())
}

// errand is one piece of work for such a channel. The task and its only job are
// named after the request. Each decision about it is a record of its own, which
// is written once and outlives the core: what was shown, what the researcher
// confirmed, and every request to stop, which the job store keeps.
type errand struct {
	Schema          string        `json:"schema"`
	Task            string        `json:"task_id"`
	RequestID       string        `json:"request_id"`
	Channel         string        `json:"channel"`
	Provider        string        `json:"provider"`
	Base            string        `json:"base_run"`
	BaseSHA256      string        `json:"base_run_sha256"`
	Fields          fields        `json:"fields"`
	SelectionSHA256 string        `json:"selection_sha256"`
	Seconds         int64         `json:"limit_seconds"`
	Work            string        `json:"work_id"`
	Trial           bool          `json:"trial"`
	Access          egress.Access `json:"access"`
	Input           string        `json:"input_id"`
}

const errands = "errand-"

func delegated(task string) bool    { return strings.HasPrefix(task, errands) }
func errandFile(task string) string { return "tasks/" + task + "/delegation.json" }
func shownFile(task string) string  { return "tasks/" + task + "/shown.json" }
func sentFile(task string) string   { return "tasks/" + task + "/confirmed.json" }
func (x errand) job() string        { return jobs.ID(x.RequestID) }
func (x errand) object(t jobs.Task, study refs.Study) policy.Object {
	return policy.Object{Study: study.ID, Synthetic: jobs.KindOf(study.Synthetic), BaseRunSHA256: x.BaseSHA256, Selection: t.Selection, SelectionSHA256: x.SelectionSHA256, WallSeconds: x.Seconds}
}

var (
	errNotShown = fmt.Errorf("要送出的內容還沒有展示過，請先查看再確認: %w", jobs.ErrConflict)
	errChanged  = fmt.Errorf("委派的內容、範圍或通道設定和展示時不同，沒有繼續。請恢復原來的設定，或重新建立委派: %w", jobs.ErrConflict)
	errSameStep = fmt.Errorf("同一步已交給另一個通道，結清之前不能再送: %w", jobs.ErrConflict)
	errPending  = fmt.Errorf("已經確認，但還不知道對方是否接下，請稍後再看: %w", jobs.ErrUnverified)
)

// origin is the same for the same change, whoever is asked to make it. The job
// layer then refuses a second one while the state of the first is unknown.
func (x errand) origin(goal string) string {
	return "delegate-" + digest(strings.Join([]string{x.Access.Study, x.BaseSHA256, x.SelectionSHA256, x.Work, strings.TrimSpace(goal)}, "\n"))[:32]
}

// errand reads both as they are on record. The digest that the researcher saw covers the
// task as it was stored, so one from before stays without the kind of its study.
func (d *desk) errand(task string) (errand, jobs.Task, error) {
	var x errand
	var t jobs.Task
	if !delegated(task) || !plainID.MatchString(task) {
		return x, t, os.ErrNotExist
	}
	for name, to := range map[string]any{errandFile(task): &x, "tasks/" + task + "/task.json": &t} {
		raw, e := d.work.ReadFile(name)
		if e != nil {
			return x, t, e
		}
		if !jobs.UniqueJSON(raw) || json.Unmarshal(raw, to) != nil {
			return x, t, jobs.ErrUnverified
		}
	}
	if x.Schema != "ariadne.delegation/v1" || x.Task != task || t.ID != task || task != errands+agent.Letters(x.RequestID) || x.Access.Study != t.Study || x.Access.Channel != t.Channel || x.Channel != t.Channel {
		return x, t, jobs.ErrUnverified
	}
	return x, t, nil
}

// jobIn returns the id of the only job of a delegated task, also while the rest
// of the errand is still being put on record.
func (d *desk) jobIn(task string) (string, error) {
	x, _, e := d.errand(task)
	if !errors.Is(e, os.ErrNotExist) {
		return x.job(), e
	}
	var t jobs.Task
	raw, e := d.work.ReadFile("tasks/" + task + "/task.json")
	if e == nil && (json.Unmarshal(raw, &t) != nil || t.Request == "" || task != errands+agent.Letters(t.Request)) {
		e = jobs.ErrUnverified
	}
	return jobs.ID(t.Request), e
}

// worker does the work of one errand. Its store knows only this task and asks
// only its own service. All that it does goes by one reading of the settings.
type worker struct {
	errand
	task    jobs.Task
	study   refs.Study
	tool    tool
	known   func(fp string) bool
	s       *jobs.Store
	assist  *assist.Runner
	yuki    *yuki.Runner
	catalog *egress.Catalog
}

func (d *desk) worker(x errand, task jobs.Task) (*worker, error) {
	t, e := d.tool(x.Channel)
	if errors.Is(e, errNoTool) || e == nil && t.Provider != x.Provider {
		return nil, model.ErrSettings
	}
	if e != nil {
		return nil, e
	}
	study, e := lineage.Identify(d.work, d.runs, task).Owner()
	if e != nil {
		return nil, e
	}
	w := &worker{errand: x, task: task, study: study, tool: t, s: d.branches.Jobs()}
	w.s.Fault = d.s.Boundary // one place can interrupt both
	if w.known, e = d.known(t); e != nil {
		return nil, e
	}
	if w.catalog, e = d.Catalog(x.Base, egress.Fields(x.Fields)); e != nil {
		return nil, e
	}
	other := d.s.ResourceObject
	policy.Attach(w.s, func(j *jobs.Job) (o policy.Object, e error) {
		if j.TaskID == x.Task {
			return x.object(task, study), nil
		}
		raw, e := other(j)
		if e == nil {
			e = json.Unmarshal(raw, &o)
		}
		return o, e
	})
	d.limit(w)
	if t.Provider == "assist" {
		w.s.Gated = true
		w.assist = t.assistant(w.s, d.runs)
		w.assist.Catalog, w.assist.Run = w.catalog, x.Base
		return w, nil
	}
	c, e := yuki.Open(t.service())
	if e != nil {
		return nil, e
	}
	c.Ready = func() error { return d.still(w) }
	w.yuki = yuki.New(w.s, c, w.catalog)
	ask := w.s.Query
	w.s.Query = func(j *jobs.Job) (string, *jobs.Receipt, error) {
		if j.TaskID != x.Task {
			return "", nil, jobs.ErrElsewhere
		}
		return ask(j)
	}
	return w, nil
}

// terms are those of the record. One from before the kind was written keeps its
// bytes, because the researcher confirmed their digest.
func (w *worker) terms() egress.Access {
	a := w.Access
	a.Synthetic = jobs.KindOf(w.study.Synthetic)
	return a
}

// limit adds to the final review, under the lock that starts work, that nothing
// starts while the core ends, that the job is still what was confirmed, and that
// no other channel has the same step. One that still waits for the researcher
// has it as well.
func (d *desk) limit(w *worker) {
	check, grant := w.s.Check, w.s.CheckGrant
	confirmed := func(j *jobs.Job) error {
		if d.engine.remote.Err() != nil {
			return errClosing
		}
		if j.TaskID != w.Task {
			return nil
		}
		return w.intact(j)
	}
	w.s.CheckGrant = func(j *jobs.Job) error {
		if e := confirmed(j); e != nil {
			return e
		}
		return grant(j)
	}
	w.s.Check = func(j *jobs.Job) error {
		if e := confirmed(j); e != nil {
			return e
		}
		list, e := w.s.Active()
		if e != nil {
			return e
		}
		for _, a := range list {
			if a.ID != j.ID && a.OriginStep == j.OriginStep && a.Exec != "exited" && a.Exec != "abandoned" {
				return errSameStep
			}
		}
		return check(j)
	}
}

func (d *desk) workerFor(task string) (*worker, error) {
	x, t, e := d.errand(task)
	if e != nil {
		return nil, e
	}
	return d.worker(x, t)
}

// jobOf returns the job of an errand. Other work may have used the same request
// id, and then the errand can never start.
func (d *desk) jobOf(x errand) (*jobs.Job, error) {
	j, e := d.s.Get(x.job())
	if e == nil && j.TaskID != x.Task {
		return nil, jobs.ErrConflict
	}
	return j, e
}

type part struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}

// request names the content by reference only.
func (w *worker) request() yuki.Request {
	return yuki.Request{ID: w.RequestID, TaskID: w.Task, StepKey: "delegate", OriginStep: w.origin(w.task.Goal), Access: w.terms(), Work: w.Work,
		References: []egress.Reference{{Kind: "input", TaskID: w.Task, ID: w.Input}}, InputVersion: agent.Letters(w.BaseSHA256)}
}

// stage stores exactly what would leave. Staging the same errand again returns
// the same.
func (w *worker) stage() ([]part, error) {
	q := w.request()
	if w.yuki != nil {
		r, e := w.yuki.Prepare(q)
		return []part{{r.ID, r.SHA256}}, e
	}
	files, text, e := w.assist.Prepare(q.ID, q.Access, w.Task, q.References)
	copied, said := assist.Deliveries(q.ID)
	return []part{{copied, files}, {said, text}}, e
}

// binding derives all that the job of this errand is registered as, once its
// content is staged. The first registration and every later look at the job go
// by it. at is where the service attached the entry.
func (w *worker) binding(grants []string, at yuki.Me) (jobs.Binding, error) {
	q := w.request()
	q.GrantIDs = grants
	if w.yuki != nil {
		return w.yuki.Binding(q, at)
	}
	copied, said := assist.Deliveries(q.ID)
	files, e := w.staged(copied)
	text, bad := w.staged(said)
	return jobs.Binding{Kind: "assist", RequestID: q.ID, TaskID: q.TaskID, StepKey: q.StepKey, OriginStep: q.OriginStep, Executor: w.Access.Recipient,
		GrantIDs: q.GrantIDs, PolicyVersion: w.Access.PolicyVersion, CopySHA256: files, InstructionSHA256: text}, errors.Join(e, bad)
}

// staged returns the digest of content on record.
func (w *worker) staged(id string) (string, error) {
	var r egress.Record
	raw, e := w.s.Root.ReadFile("egress/" + id + ".json")
	if e == nil && (json.Unmarshal(raw, &r) != nil || r.ID != id) {
		e = jobs.ErrUnverified
	}
	return r.SHA256, e
}

// bound lists the content that a binding stands for.
func (w *worker) bound(b jobs.Binding) []part {
	if w.yuki != nil {
		return []part{{b.ContextID, b.ContextSHA256}}
	}
	copied, said := assist.Deliveries(w.RequestID)
	return []part{{copied, b.CopySHA256}, {said, b.InstructionSHA256}}
}

// intact refuses a job that is not the delegation that the researcher
// confirmed. The grants, the nonce and the place at the service were fixed when
// it was registered. Everything else follows from the delegation.
func (w *worker) intact(j *jobs.Job) error {
	was, e := w.s.Registered(w.RequestID)
	if e != nil {
		return e
	}
	var at yuki.Me
	if was.Yuki != nil {
		at.RequestPersonID, at.Conversation = was.Yuki.RequestPersonID, was.Yuki.Conversation
	}
	b, e := w.binding(was.GrantIDs, at)
	if e != nil {
		return e
	}
	if b.GrantNonceSHA256 = was.GrantNonceSHA256; !same(b, j.Binding) {
		return errChanged
	}
	return w.agreed(w.bound(b))
}

// still refuses every contact with a service unless the settings are the ones
// that this worker goes by, and those and the job on record are what the
// researcher confirmed. Nothing here speaks for the service, so whatever cannot
// be read counts as a change.
func (d *desk) still(w *worker) error {
	now, e := d.tool(w.Channel)
	if e == nil && !same(now.fixed(), w.tool.fixed()) {
		return errChanged
	}
	if e == nil {
		var j *jobs.Job
		if j, e = d.jobOf(w.errand); e == nil {
			e = w.intact(j)
		} else if errors.Is(e, os.ErrNotExist) {
			var b jobs.Binding
			if b, e = w.binding(nil, yuki.Me{}); e == nil {
				e = w.agreed(w.bound(b))
			}
		}
	}
	if e != nil && !errors.Is(e, errChanged) {
		e = fmt.Errorf("%w（%v）", errChanged, e)
	}
	return e
}

// fixed leaves out what is no part of a delegation: how long to wait for an
// answer and where ideas are read.
func (t tool) fixed() tool {
	t.Timeout, t.Conversation = 0, ""
	return t
}

// seal is the one digest under which a delegation is shown, confirmed, sent and
// taken up again. It covers the whole errand, the content and the channel as it
// is set up now. A channel that is no longer the named recipient has none.
func (w *worker) seal(content []part) (string, error) {
	if !w.known(w.Access.Recipient) {
		return "", errChanged
	}
	raw, e := json.Marshal(struct {
		Errand  errand    `json:"delegation"`
		Task    jobs.Task `json:"task"`
		Action  string    `json:"action"`
		Origin  string    `json:"origin_step"`
		Channel tool      `json:"channel"`
		Content []part    `json:"content"`
	}{w.errand, w.task, w.tool.action(), w.origin(w.task.Goal), w.tool.fixed(), content})
	return digest(string(raw)), e
}

// agreed refuses anything but what the researcher confirmed.
func (w *worker) agreed(content []part) error {
	sum, e := w.seal(content)
	if e != nil {
		return e
	}
	said, e := w.said(sentFile(w.Task))
	if e == nil && said != sum {
		e = errChanged
	}
	return e
}

// send starts the job. The final review of the job layer decides.
func (w *worker) send(ctx context.Context) (*jobs.Job, error) {
	content, e := w.stage()
	if e == nil {
		e = w.agreed(content)
	}
	if e != nil {
		return nil, e
	}
	if ctx.Err() != nil {
		return nil, errClosing // before anything is registered, so it can be sent later
	}
	p, e := policy.Current(w.s, w.study)
	if e != nil {
		return nil, e
	}
	grants := p.Given(w.Access.Recipient, w.tool.action())
	if w.yuki != nil {
		q := w.request()
		q.GrantIDs = grants
		return w.yuki.Delegate(ctx, q)
	}
	b, e := w.binding(grants, yuki.Me{})
	if e != nil {
		return nil, e
	}
	return w.assist.Start(b)
}

// proceed sends a job that waited for the researcher.
func (w *worker) proceed(ctx context.Context) (*jobs.Job, error) {
	if w.yuki != nil {
		return w.yuki.Continue(ctx, w.job())
	}
	return w.s.ContinueExternal(w.job(), w.assist.Execute)
}

// decision binds one act to the delegation that it was about.
type decision struct {
	SHA256 string `json:"content_sha256"`
	At     string `json:"at"`
}

// say records that the delegation was shown or confirmed. It was the same one if
// there is a record already.
func (w *worker) say(name, sum string) error {
	e := w.s.Locked(func() error {
		return w.s.CreateLocked(name, decision{sum, time.Now().UTC().Format(time.RFC3339Nano)})
	})
	if errors.Is(e, os.ErrExist) {
		var old string
		if old, e = w.said(name); e == nil && old != sum {
			return errChanged
		}
	}
	return e
}
func (w *worker) said(name string) (string, error) {
	var x decision
	raw, e := w.s.Root.ReadFile(name)
	if e == nil && (json.Unmarshal(raw, &x) != nil || x.SHA256 == "") {
		e = jobs.ErrUnverified
	}
	return x.SHA256, e
}

// step runs one stretch of an errand under the engine and says where it stands.
func (d *desk) step(w *worker, run func(context.Context) (*jobs.Job, error)) (agent.State, error) {
	ctx := d.engine.remote
	if ctx.Err() != nil {
		return agent.State{}, errClosing
	}
	if w.assist != nil {
		// An assistant cannot be asked again later. The end of the core stops it.
		defer context.AfterFunc(ctx, func() {
			if j, e := d.jobOf(w.errand); e == nil {
				d.s.Control(j.ID, "stop")
			}
		})()
	}
	if e := d.s.Boundary("delegation-compared"); e != nil {
		return agent.State{}, e
	}
	_, e := run(ctx)
	if e != nil {
		e = d.altered(w, e)
	}
	j, bad := d.jobOf(w.errand)
	if errors.Is(e, errChanged) && bad != nil {
		return agent.State{}, e
	}
	if errors.Is(bad, os.ErrNotExist) && e != nil {
		return agent.State{}, e // refused before anything was registered
	}
	if bad != nil {
		return agent.State{}, bad
	}
	if ctx.Err() != nil && !j.Terminal() {
		return agent.State{State: "halted", Detail: "核心正在結束，之後按原請求接回", Job: j.ID}, nil
	}
	st := standing(j)
	if e != nil && !j.Terminal() && j.Waiting == "" {
		return st, e
	}
	if e != nil && j.Outcome != "succeeded" {
		st.Detail = describe(e)
	}
	return st, d.credit(w, j)
}

// altered compares once more if the work ended with an answer that is only general.
// The job can change after it was compared, and whoever meets that first cannot say
// what it means.
func (d *desk) altered(w *worker, e error) error {
	switch describe(e) {
	case describe(jobs.ErrConflict), describe(jobs.ErrUnverified), describe(nil): // nil stands for an error without words
		if now := d.still(w); now != nil {
			return now
		}
	}
	return e
}

// standing puts the state of the only job into the words of a task.
func standing(j *jobs.Job) agent.State {
	st := agent.State{Job: j.ID, Waiting: string(j.Waiting)}
	switch {
	case j.Waiting != "":
		st.State = "waiting"
	case !j.Terminal():
		st.State = "running"
	case j.Exec == "unverified":
		st.State = "unverified"
	case j.Outcome == "succeeded":
		st.State = "completed"
	case j.StopRequested || j.Outcome == "stopped":
		st.State = "stopped"
	case j.NeverRan():
		st.State = "blocked"
		if j.HeldBy() != nil {
			st.Detail = "这项委派曾被暂缓或否决拦下，没有送出。那个决定撤回之后，请重新提出委派"
		}
	default:
		st.State = "failed"
	}
	return st
}

// credit accepts a trial once the program itself has checked its result. What
// the channel says about its own work does not count, and neither does a job
// that the researcher closed by hand.
func (d *desk) credit(w *worker, j *jobs.Job) error {
	if !w.Trial || j.Exec != "exited" || j.Outcome != "succeeded" || j.Receipt == nil || j.Resolution != nil {
		return nil
	}
	detail := "試派工作的執行回執與產物已核對"
	if w.assist != nil {
		if made, e := d.delivered(j); e != nil || !made {
			return e
		}
		detail = "試派工作交付的改動已核對"
	} else if j.Receipt.Evidence["execution"] != "present" || j.Receipt.Evidence["artifacts"] != "present" {
		return nil
	}
	return agent.PassTrial(d.s, w.Channel, j.Executor, j.ID, detail)
}

// delivered reports whether a job made the change that its result names. The
// receipt, the result and the change each have to say so.
func (d *desk) delivered(j *jobs.Job) (bool, error) {
	if j.Receipt.Reason != "code_only" {
		return false, nil
	}
	r, e := assist.Read(d.s, j.ID)
	if e != nil {
		return false, e
	}
	if !slices.Equal(j.Receipt.Keys, []string{r.CodeChange}) || r.Job != j.ID || r.Executor != j.Executor || r.CopySHA256 != j.CopySHA256 || r.InstructionSHA256 != j.InstructionSHA256 {
		return false, jobs.ErrUnverified
	}
	raw, e := branch.ReadChange(d.work, r.CodeChange)
	if e != nil {
		return false, e
	}
	var made struct {
		Job string `json:"job"`
	}
	if json.Unmarshal(raw, &made) != nil || made.Job != j.ID {
		return false, jobs.ErrUnverified
	}
	return true, nil
}

// follow goes on with an errand. It sends only what the researcher confirmed
// and what was never sent, and asks only the service that has it.
func (d *desk) follow(task string) (agent.State, error) {
	w, e := d.workerFor(task)
	if e != nil {
		return agent.State{}, e
	}
	j, e := d.jobOf(w.errand)
	run := w.send
	switch {
	case errors.Is(e, os.ErrNotExist):
		if said, e := d.s.Stops(task, w.job()); e != nil || len(said) > 0 {
			return agent.State{State: "stopped"}, e
		}
		if _, e = d.work.Stat(sentFile(task)); errors.Is(e, os.ErrNotExist) {
			return agent.State{State: "idle", Detail: "尚未確認要送出的內容"}, nil
		} else if e != nil {
			return agent.State{}, e
		}
	case e != nil:
		return agent.State{}, e
	case j.Waiting == "budget_confirm":
		run = w.proceed
	case w.yuki != nil && !j.Unstarted() && !j.Terminal():
		run = func(ctx context.Context) (*jobs.Job, error) { return w.yuki.Follow(ctx, j.ID) }
	default:
		return standing(j), d.credit(w, j)
	}
	if j != nil {
		if e = w.intact(j); e != nil {
			return agent.State{}, e
		}
	}
	return d.step(w, run)
}

// launch runs the first stretch in the background. It returns once the work was
// taken, or with the reason why it was not. An answer that takes long is not
// known yet, and a repeated request asks for it again.
func (d *desk) launch(w *worker, run func(context.Context) (*jobs.Job, error)) error {
	done := make(chan error, 1)
	if !d.engine.start(w.Task, "", func(context.Context) (agent.State, error) {
		var sent error
		st, e := d.step(w, func(ctx context.Context) (*jobs.Job, error) {
			j, e := run(ctx)
			sent = e
			return j, e
		})
		done <- errors.Join(sent, e)
		return st, e
	}) {
		if d.engine.remote.Err() != nil {
			return errClosing
		}
		return errPending
	}
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	late := time.After(10 * time.Second)
	for {
		select {
		case e := <-done:
			return e
		case <-tick.C:
			if j, e := d.jobOf(w.errand); e == nil && j.Accepted != "" {
				return nil
			}
		case <-late:
			return errPending
		}
	}
}

// reconnect asks again about what an earlier core sent to a service, and cleans
// up after its assistants. It sends nothing. What cannot be cleaned up shows in
// the task as long as it is there.
func (d *desk) reconnect() {
	list, e := d.s.Active()
	if e != nil {
		return // the tasks show the same error
	}
	for _, j := range list {
		if j.Kind == "yuki" && delegated(j.TaskID) && !j.Unstarted() && !j.Terminal() {
			d.engine.drive(j.TaskID, "")
		}
	}
	d.engine.group.Go(func() { (&assist.Runner{Store: d.s}).Sweep() })
}

type errandRequest struct {
	RequestID string `json:"request_id"`
	Channel   string `json:"channel"`
	Study     string `json:"study"`
	Base      string `json:"base_run"`
	Fields    fields `json:"fields"`
	Selection string `json:"selection"`
	Goal      string `json:"goal"`
	By        string `json:"by"`
	Work      string `json:"work_id"` // an existing Yuki work that this adds to
	Trial     bool   `json:"trial"`
	Content   string `json:"content_sha256"`
}

// delegate shows first what would leave. Only the digest of that starts the
// work.
func (c *visit) delegate() (any, error) {
	var in errandRequest
	if !input(c.body, &in) || !plainID.MatchString(in.RequestID) {
		return nil, lineage.ErrBadRequest
	}
	run := func() (any, error) { return c.errandFrom(in) }
	if in.Content == "" {
		return run()
	}
	return c.once(in.RequestID, "POST /v1/"+c.path, c.body, nil, run)
}

func (c *visit) errandFrom(in errandRequest) (any, error) {
	w, e := c.prepare(in)
	if e != nil {
		return nil, e
	}
	if _, e := c.jobOf(w.errand); e == nil && in.Content != "" {
		return c.receipt(w.errand) // the answer was lost
	} else if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if said, e := c.s.Stops(w.Task, w.job()); e != nil {
		return nil, e
	} else if len(said) > 0 {
		return nil, jobs.ErrStopped // perhaps before there was anything to show
	}
	content, e := w.stage()
	if e != nil {
		return nil, e
	}
	sum, e := w.seal(content)
	if e != nil {
		return nil, e
	}
	if in.Content == "" {
		if e = w.say(shownFile(w.Task), sum); e != nil {
			return nil, e
		}
		return map[string]any{"created": false, "task_id": w.Task, "content": content, "content_sha256": sum}, nil
	}
	if shown, e := w.said(shownFile(w.Task)); errors.Is(e, os.ErrNotExist) {
		return nil, errNotShown
	} else if e != nil {
		return nil, e
	} else if shown != sum || in.Content != sum {
		return nil, errChanged
	}
	if !w.Trial {
		if e = agent.Ready(c.s, w.Channel, w.Access.Recipient); e != nil {
			return nil, e
		}
	}
	if e = w.say(sentFile(w.Task), sum); e != nil {
		return nil, e
	}
	if e = c.s.Boundary("delegation-confirmed"); e != nil {
		return nil, e
	}
	e = c.launch(w, w.send)
	if made, bad := c.receipt(w.errand); bad == nil || e == nil {
		return made, bad
	}
	return nil, e
}

// receipt says that work was created only once its job shows it: it was taken,
// it ended, or it waits for the researcher.
func (d *desk) receipt(x errand) (any, error) {
	j, e := d.jobOf(x)
	switch {
	case errors.Is(e, os.ErrNotExist):
		return nil, errPending
	case e != nil:
		return nil, e
	case j.NeverRan():
		// It stays refused, and a new try is a new request.
		return nil, cmp.Or(j.HeldBy(), jobs.ErrConflict)
	case j.Accepted == "" && j.Waiting == "" && j.Exec != "exited":
		return nil, errPending
	}
	return map[string]any{"created": true, "task_id": x.Task, "job_id": j.ID}, nil
}

// prepare registers the task and the errand of a request that is to be shown, or
// returns those that it already has. A confirmation registers nothing.
func (c *visit) prepare(in errandRequest) (*worker, error) {
	in.Goal, in.By = strings.TrimSpace(in.Goal), strings.TrimSpace(in.By)
	if in.Goal == "" || in.By == "" || !plainID.MatchString(in.Study) || !plainID.MatchString(in.Base) || in.Selection != "" && !plainID.MatchString(in.Selection) {
		return nil, lineage.ErrBadRequest
	}
	t, e := c.tool(in.Channel)
	if e != nil {
		return nil, e
	}
	if in.Work != "" && t.Provider != "yuki" {
		return nil, lineage.ErrBadRequest
	}
	secret, e := (model.Settings{Credential: t.Credential}).Secret()
	if e != nil {
		return nil, e
	}
	if secret != "" && slices.ContainsFunc([]string{in.RequestID, in.Goal, in.By, in.Work}, func(s string) bool { return strings.Contains(s, secret) }) {
		return nil, egress.ErrRestricted
	}
	run := c.runOf(in.Base, in.Study)
	if run == nil {
		return nil, agent.ErrInvalid
	}
	selection, e := c.picked(in.Selection, run)
	if e != nil {
		return nil, e
	}
	v, e := baseline.OpenVerified(filepath.Join(c.runs, in.Base))
	if e != nil {
		return nil, e
	}
	base := v.RunSHA256()
	v.Close()
	x := errand{Schema: "ariadne.delegation/v1", Task: errands + agent.Letters(in.RequestID), RequestID: in.RequestID, Channel: t.ID, Provider: t.Provider,
		Base: in.Base, BaseSHA256: base, Fields: in.Fields, SelectionSHA256: selection, Seconds: t.Seconds, Work: in.Work, Trial: in.Trial}
	task := jobs.Task{ID: x.Task, Study: in.Study, Synthetic: jobs.KindOf(run.Declaration.Synthetic), Branch: run.Declaration.Branch.ID, Selection: in.Selection, Goal: in.Goal, Channel: t.ID, By: in.By, Request: in.RequestID}
	if w, e := c.registered(x, task); !errors.Is(e, os.ErrNotExist) {
		return w, e
	}
	if in.Content != "" {
		return nil, errNotShown
	}
	fp := ""
	if t.Provider == "assist" {
		who, e := c.identify(t)
		if e != nil {
			return nil, e
		}
		fp = who.Fingerprint()
	} else {
		// Only the service can say who it is. The last delivery check compares.
		p, e := policy.Current(c.s, studyOf(run))
		if e != nil {
			return nil, e
		}
		fp = p.Channels[t.ID].Fingerprint
	}
	if x.Access, e = agent.Terms(c.s, studyOf(run), t.ID, fp, in.Selection); e != nil {
		return nil, e
	}
	catalog, e := c.Catalog(in.Base, egress.Fields(in.Fields))
	if e != nil {
		return nil, e
	}
	if e = catalog.Check(c.s, x.Access, []byte(in.Goal)); e != nil {
		return nil, e
	}
	if e = c.s.Locked(func() error { return c.s.Task(task) }); e != nil {
		return nil, e
	}
	if x.Input, e = egress.RecordInput(c.s, x.Task, in.By, in.Goal); e != nil {
		return nil, e
	}
	if e = c.s.Boundary("delegation-prepared"); e != nil {
		return nil, e
	}
	if e = c.s.Locked(func() error { return c.s.CreateLocked(errandFile(x.Task), x) }); e != nil && !errors.Is(e, os.ErrExist) {
		return nil, e
	}
	// Another request may have stored its errand under this id first.
	return c.registered(x, task)
}

// registered returns the worker of an errand on record if it is the one that is
// asked for. What was fixed when it was made is taken from the record.
func (d *desk) registered(x errand, task jobs.Task) (*worker, error) {
	old, was, e := d.errand(x.Task)
	if e != nil {
		return nil, e
	}
	x.Seconds, x.Access, x.Input = old.Seconds, old.Access, old.Input
	if !same(x, old) || !task.Repeats(was) {
		return nil, jobs.ErrConflict
	}
	return d.worker(old, was)
}

type errandView struct {
	errand
	Confirmed   bool                `json:"confirmed"`
	Result      *assist.Result      `json:"result"`
	Observation *yuki.Observation   `json:"observation"`
	Cancels     []yuki.Cancellation `json:"cancellations"`
	// Leftover says what an assistant left behind that is not cleaned up yet.
	Leftover string `json:"leftover"`
}

func (c *visit) errandView(id string) (*errandView, agent.State, error) {
	x, _, e := c.errand(id)
	if errors.Is(e, os.ErrNotExist) {
		// It is still being put on record, or that was interrupted.
		st := agent.State{State: "idle"}
		if job, e := c.jobIn(id); e == nil {
			said, e := c.s.Stops(id, job)
			if len(said) > 0 {
				st.State = "stopped"
			}
			return nil, st, e
		}
		return nil, st, nil
	}
	st := c.engine.state(id)
	if e != nil {
		return nil, st, e
	}
	v := &errandView{errand: x, Cancels: []yuki.Cancellation{}}
	if _, e = c.work.Stat(sentFile(id)); e == nil {
		v.Confirmed = true
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, st, e
	}
	j, e := c.jobOf(x)
	if errors.Is(e, os.ErrNotExist) {
		said, e := c.s.Stops(id, x.job())
		if len(said) > 0 {
			st = agent.State{State: "stopped"}
		}
		return v, st, e
	}
	if e != nil {
		return nil, st, e
	}
	if st.State == "idle" || st.State != "running" && j.Terminal() {
		detail := st.Detail
		if st = standing(j); detail != "" {
			st.Detail = detail
		}
	}
	if x.Provider == "yuki" {
		s, e := yuki.Read(c.s, j.ID)
		if v.Observation = s.Observation; s.Cancels != nil {
			v.Cancels = s.Cancels
		}
		return v, st, e
	}
	if v.Leftover = assist.Leftover(c.s, j); v.Leftover != "" {
		st.Detail = v.Leftover
	}
	if v.Result, e = assist.Read(c.s, j.ID); errors.Is(e, os.ErrNotExist) {
		e = nil
	}
	return v, st, e
}

// halt records the request to stop a delegated job, which may not be registered
// yet. Work at a service is cancelled there once for each request.
func (c *visit) halt(request, task, id string) error {
	if e := c.s.Stop(request, task, id); e != nil {
		return e
	}
	j, e := c.s.Get(id)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil || j.Kind != "yuki" {
		return e
	}
	c.callOff(j, request)
	return nil
}

// callOff passes a request to stop on to the service that has the work. The
// request stays on record, and the task shows why it does not get further.
// Otherwise the follower sends it if this try does not get so far.
func (c *visit) callOff(j *jobs.Job, request string) {
	if j.Unstarted() || j.Terminal() {
		return
	}
	c.engine.drive(j.TaskID, "")
	if w, e := c.workerFor(j.TaskID); e == nil {
		w.yuki.Cancel(c.engine.remote, j.ID, request)
	}
}

// approve continues a job that a risk stopped, after its review.
func (c *visit) approve(j *jobs.Job, checks policy.Checks, reason string) error {
	w, e := c.workerFor(j.TaskID)
	if e == nil {
		e = w.intact(j)
	}
	if e != nil {
		return e
	}
	checks.Snapshot = policy.Snapshot(w.s)
	return c.launch(w, func(ctx context.Context) (*jobs.Job, error) {
		if w.yuki != nil {
			return w.yuki.Resume(ctx, j.ID, checks, true, reason)
		}
		return policy.ResumeExternal(w.s, j.ID, checks, true, reason, w.assist.Execute)
	})
}

// settle closes a job whose end is unknown with what the researcher found out.
// Only the claim that the service does not know it has to be proven there. For
// anything else the channel may be gone.
func (c *visit) settle(j *jobs.Job, in jobs.Resolution) error {
	if !in.NotFound {
		return c.s.Resolve(j.ID, in)
	}
	w, e := c.workerFor(j.TaskID)
	if e == nil && w.yuki != nil {
		e = c.still(w)
	}
	if e != nil {
		return e
	}
	return w.s.Resolve(j.ID, in)
}

// pullIdeas reads the researcher's marked messages from the conversation in the
// settings. It answers nothing there.
func (c *visit) pullIdeas(_ string, in struct {
	Study     string `json:"study"`
	Base      string `json:"base_run"`
	Fields    fields `json:"fields"`
	Selection string `json:"selection"`
}) (any, error) {
	t, e := c.tool(c.id)
	if e != nil {
		return nil, e
	}
	if t.Provider != "yuki" || t.Conversation == "" || !plainID.MatchString(in.Study) || !plainID.MatchString(in.Base) || in.Selection != "" && !plainID.MatchString(in.Selection) {
		return nil, model.ErrSettings
	}
	run := c.runOf(in.Base, in.Study)
	if run == nil {
		return nil, agent.ErrInvalid
	}
	study := studyOf(run)
	o := policy.Object{Study: study.ID, Synthetic: jobs.KindOf(study.Synthetic), Selection: in.Selection}
	if o.SelectionSHA256, e = c.picked(in.Selection, run); e != nil {
		return nil, e
	}
	v, e := baseline.OpenVerified(filepath.Join(c.runs, in.Base))
	if e != nil {
		return nil, e
	}
	o.BaseRunSHA256 = v.RunSHA256()
	v.Close()
	catalog, e := c.Catalog(in.Base, egress.Fields(in.Fields))
	if e != nil {
		return nil, e
	}
	p, e := policy.Current(c.s, studyOf(run))
	if e != nil {
		return nil, e
	}
	fp := p.Channels[t.ID].Fingerprint
	a, e := agent.Terms(c.s, studyOf(run), t.ID, fp, in.Selection)
	if e != nil {
		return nil, e
	}
	client, e := yuki.Open(t.service())
	if e != nil {
		return nil, e
	}
	n, e := (&ideas.Connector{Store: c.s, Client: client, Catalog: catalog, Conversation: t.Conversation, Access: a, Object: o, GrantIDs: p.Given(fp, t.action()), Known: func(x ideas.Target) (bool, error) { return c.known(study, x) }}).Pull(c.engine.remote)
	if e != nil {
		return nil, e
	}
	return map[string]any{"counts": n}, nil
}

func studyOf(run *lineage.Run) refs.Study {
	return refs.Study{ID: run.Declaration.Study.ID, Synthetic: run.Declaration.Synthetic}
}

// runOf returns a usable run of a study, or nil.
func (d *desk) runOf(id, study string) *lineage.Run {
	if !plainID.MatchString(id) || !plainID.MatchString(study) {
		return nil
	}
	r := lineage.Open(filepath.Join(d.runs, id))
	if !r.Eligibility.OK() || r.Declaration.Study.ID != study {
		return nil
	}
	return r
}

// picked returns the digest by which a grant names a selection, or "" without
// one. A selection of another run is none of this one.
func (d *desk) picked(id string, run *lineage.Run) (string, error) {
	if id == "" {
		return "", nil
	}
	s, raw, e := d.picks.load(id)
	if errors.Is(e, errDamaged) {
		return "", jobs.ErrUnverified
	}
	if e != nil {
		return "", e
	}
	if !s.belongs(run) {
		return "", lineage.ErrNotFound
	}
	return digest(string(raw)), nil
}

// known finds the node that a message points at. Its version is a run.
func (c *visit) known(study refs.Study, x ideas.Target) (bool, error) {
	// A run that is of no use may be one of the other study with this id all the same.
	if id, synthetic, e := lineage.Owner(filepath.Join(c.runs, x.Version)); e == nil && id == study.ID && synthetic != study.Synthetic {
		return false, ideas.ErrOtherStudy
	}
	run := c.runOf(x.Version, x.Study)
	if run == nil || run.Declaration.Branch.ID != x.Branch {
		return false, nil
	}
	d := run.Declaration
	return slices.ContainsFunc(d.Theory.Nodes, func(n lineage.TheoryNode) bool { return n.ID == x.Node }) ||
		slices.ContainsFunc(d.Flow.Nodes, func(n lineage.FlowNode) bool { return n.ID == x.Node }), nil
}
