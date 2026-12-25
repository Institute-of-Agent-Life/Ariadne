package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

// text has one number only. The egress check reads two numbers in one object as
// a row of the records.
func text(max int) string {
	return fmt.Sprintf(`{"type":"string","pattern":"\\S","maxLength":%d}`, max)
}
func object(required, properties string) json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"required":[` + required + `],"properties":{` + properties + `}}`)
}

// tools is the whole list. A model can neither authorize nor adopt.
var tools = []model.Tool{
	{Name: "describe_run", Description: "读取一次运行的已核统计与规则。省略 run 时读取任务基准。", Schema: object(``, `"run":`+text(200)+`,"file":`+text(200))},
	{Name: "describe_unit", Description: "读取一个分析单位的分子、分母与比例。", Schema: object(`"unit"`, `"unit":`+text(200)+`,"run":`+text(200))},
	{Name: "propose", Description: "提出一个清洗方案。group 用 restore 恢复一个分析单位，batch 用 dedupe 改变全样本的去重规则。只登记，不运行。", Schema: object(`"scope"`, `"scope":{"type":"string","enum":["group","batch"]},"restore":{"type":"array","maxItems":20,"items":`+text(200)+`},"dedupe":`+text(40)+`,"as":{"type":"string","pattern":"^[a-z][a-z0-9_-]{0,39}$"}`)},
	{Name: "preview", Description: "预览一个方案，不产生正式运行。proposal 可用提出它的调用的 job_id。", Schema: object(``, `"proposal":`+text(200)+`,"sample":{"type":"string","enum":["capability"]}`)},
	{Name: "request_run", Description: "请求正式试跑一个已预览的方案。须由研究者授权后才会运行。", Schema: object(`"proposal"`, `"proposal":`+text(200))},
	{Name: "contrast", Description: "把一次派生运行与任务基准比较。against 可用请求试跑的调用的 job_id。", Schema: object(`"against"`, `"against":`+text(200))},
	{Name: "note", Description: "记录说明。kind 为 question 时向研究者提问并等待答复，为 disagreement 时登记分歧。", Schema: object(``, `"text":`+text(4000)+`,"kind":{"type":"string","enum":["note","question","disagreement"]},"path":`+text(200)+`,"content":`+text(4000))},
	{Name: "suggest", Description: "提醒研究者去看一个位置。place 指明一次运行里的一个对象，省略 run 时为任务基准。只留下一条提醒，不改变研究者的标记、分类和当前位置。", Schema: object(`"place","question","reason"`, `"place":`+string(object(`"kind","id"`, `"run":`+text(200)+`,"kind":{"type":"string","enum":["coefficient","theory_node","theory_edge","flow_node"]},"id":`+text(200)))+`,"question":`+text(1000)+`,"reason":`+text(2000))},
}

// reasons are the only explanations that a model receives for a refusal.
var reasons = map[string]string{
	"tool":            "工具不在清单内",
	"researcher_only": "授权与采纳只能由研究者进行",
	"schema":          "参数不符合工具的格式",
	"arguments":       "参数组合不能用于这个任务",
	"redacted":        "参数含受限内容，已隐去，未执行",
	"duplicate":       "同一回合的调用编号重复，全部未执行",
	"study":           "引用不属于本任务的研究",
	"scope":           "方案超出允许范围",
	"unit":            "没有这个分析单位",
	"object":          "这次运行里没有所指的对象",
	"preview":         "这个方案还没有范围内的完整预览，不能试跑",
	"authorization":   "等待研究者授权",
	"identity":        "实际模型未知，已停止使用这个通道",
	"denied":          "没有有效授予，或已超出额度",
	"restricted":      "结果含受限内容，未返回",
	"failed":          "执行失败",
	"unverified":      "结果未核实，不能引用",
	"step":            "能力测试的这一步不接受这个请求",
	"ready":           "已获授权，由程序启动运行",
	"waiting":         "预览等待研究者处理",
}

// valid checks a value against the subset of JSON schema used above.
func valid(schema, value json.RawMessage) bool {
	var s struct {
		Type       string                     `json:"type"`
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
		Items      json.RawMessage            `json:"items"`
		Enum       []string                   `json:"enum"`
		Pattern    string                     `json:"pattern"`
		MaxLength  int                        `json:"maxLength"`
		MaxItems   int                        `json:"maxItems"`
	}
	if json.Unmarshal(schema, &s) != nil || !jobs.UniqueJSON(value) || string(value) == "null" {
		return false
	}
	switch s.Type {
	case "object":
		var fields map[string]json.RawMessage
		if json.Unmarshal(value, &fields) != nil {
			return false
		}
		for _, name := range s.Required {
			if fields[name] == nil {
				return false
			}
		}
		for name, v := range fields {
			if s.Properties[name] == nil || !valid(s.Properties[name], v) {
				return false
			}
		}
		return true
	case "array":
		var items []json.RawMessage
		if json.Unmarshal(value, &items) != nil || len(items) > s.MaxItems {
			return false
		}
		return !slices.ContainsFunc(items, func(v json.RawMessage) bool { return !valid(s.Items, v) })
	case "string":
		var x string
		if json.Unmarshal(value, &x) != nil {
			return false
		}
		return (s.MaxLength == 0 || utf8.RuneCountInString(x) <= s.MaxLength) && (len(s.Enum) == 0 || slices.Contains(s.Enum, x)) && (s.Pattern == "" || regexp.MustCompile(s.Pattern).MatchString(x))
	}
	return false
}

type arguments struct {
	Run      string   `json:"run"`
	File     string   `json:"file"`
	Unit     string   `json:"unit"`
	Scope    string   `json:"scope"`
	Restore  []string `json:"restore"`
	Dedupe   string   `json:"dedupe"`
	As       string   `json:"as"`
	Proposal string   `json:"proposal"`
	Sample   string   `json:"sample"`
	Against  string   `json:"against"`
	Text     string   `json:"text"`
	Kind     string   `json:"kind"`
	Path     string   `json:"path"`
	Content  string   `json:"content"`
	Place    Place    `json:"place"`
	Question string   `json:"question"`
	Reason   string   `json:"reason"`
}

// Result is what one tool call left behind. It holds references and codes.
type Result struct {
	Schema    string         `json:"schema"`
	JobID     string         `json:"job_id"`
	Tool      string         `json:"tool"`
	Outcome   string         `json:"outcome"`
	Reason    string         `json:"reason,omitempty"`
	Report    *egress.Report `json:"report,omitempty"`
	Published string         `json:"published,omitempty"`
	Proposal  string         `json:"proposal,omitempty"`
	Preview   int            `json:"preview,omitempty"`
	Contrast  string         `json:"contrast_sha256,omitempty"`
	Note      string         `json:"note,omitempty"`
	Path      string         `json:"path,omitempty"`
	SHA256    string         `json:"sha256,omitempty"`
	Hint      *Hint          `json:"hint,omitempty"`
}

func resultFile(task, id string) string { return "tasks/" + task + "/calls/" + id + ".json" }

func (r *Runner) refusal(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.refused[id]
}

// record keeps an interception. It runs under dispatch.lock in the final
// review, so the call ends as blocked without any execution.
func (r *Runner) record(s *jobs.Store, j *jobs.Job, reason string) error {
	x := Result{Schema: "ariadne.tool-result/v1", JobID: j.ID, Tool: j.Tool, Outcome: "blocked", Reason: reason}
	if e := s.SaveLocked(resultFile(j.TaskID, j.ID), x); e != nil {
		return e
	}
	e := s.Emit("tool_blocked", j.TaskID, j.ID, map[string]string{"job_id": j.ID, "request_id": j.RequestID, "tool": j.Tool, "reason": reason})
	return errors.Join(ErrRefused, e)
}

// result reads what a call left. The file counts only once the receipt names
// its digest. Until then a crash can have separated the two.
func (r *Runner) result(j *jobs.Job) (Result, error) {
	x := Result{JobID: j.ID, Tool: j.Tool, Outcome: j.Outcome}
	raw, e := r.s.Root.ReadFile(resultFile(j.TaskID, j.ID))
	missing := errors.Is(e, os.ErrNotExist)
	if e != nil && !missing {
		return x, e
	}
	if j.Receipt != nil && j.Receipt.ReplySHA256 != "" {
		if missing || j.Receipt.ReplySHA256 != hash(raw) {
			return x, Broken(resultFile(j.TaskID, j.ID), j.ID, nil)
		}
	} else if j.Outcome != "blocked" {
		if !missing || j.Resolution != nil {
			x.Reason = "unverified"
		}
		return x, nil
	} else if missing {
		x.Reason = "denied"
		if errors.Is(known(r.s, j.Executor), errIdentity) {
			x.Reason = "identity"
		}
		if slices.Equal(j.Required, []string{"run"}) {
			x.Reason = "ready"
		}
		return x, nil
	}
	x = Result{}
	if e = json.Unmarshal(raw, &x); e != nil {
		return Result{}, Broken(resultFile(j.TaskID, j.ID), j.ID, e)
	}
	if x.Schema != "ariadne.tool-result/v1" || x.JobID != j.ID || x.Tool != j.Tool || x.Outcome != j.Outcome || !x.whole() {
		return Result{}, Broken(resultFile(j.TaskID, j.ID), j.ID, nil)
	}
	if x.Tool == "preview" && x.Outcome == "succeeded" && x.Preview == 0 {
		return r.previewResult(j, x)
	}
	return x, nil
}

// whole reports whether a result has what its tool must return, and numbers
// only together with the report that they come from.
func (x Result) whole() bool {
	if x.Outcome != "succeeded" {
		return x.Report == nil && x.Published == ""
	}
	if (x.Report == nil) != (x.Published == "") || x.Report != nil && x.Report.Run == "" {
		return false
	}
	switch x.Tool {
	case "describe_run":
		return x.Path != "" || x.Report != nil
	case "describe_unit", "contrast":
		return x.Report != nil
	case "propose", "preview", "request_run":
		return x.Proposal != ""
	case "note":
		return x.Note != "" || x.Path != ""
	case "suggest":
		return x.Hint != nil
	}
	return false
}

// previewResult follows a preview that had to wait. Its own job knows the end.
func (r *Runner) previewResult(call *jobs.Job, x Result) (Result, error) {
	spec, _, e := r.spec(call.TaskID)
	if e != nil {
		return x, e
	}
	child, e := r.child(spec, call, "preview")
	switch {
	case e != nil:
		return x, e
	case child == nil || child.Exec == "unverified" || child.Resolution != nil:
		x.Outcome, x.Reason = "", "unverified"
	case !child.Terminal():
		x.Reason = "waiting"
	case child.Outcome == "blocked":
		x.Outcome, x.Reason = "blocked", "denied"
	case child.Outcome != "succeeded" || child.Receipt == nil:
		x.Outcome, x.Reason = "failed", "failed"
	default:
		v, e := r.d.ReadPreview(child.Proposal, child.Receipt.Version)
		if e != nil {
			return x, e
		}
		if x.Preview = v.Version; !v.InScope {
			x.Outcome, x.Reason = "failed", "scope"
		}
	}
	return x, nil
}

// plannedCall is a call after every reference in it was resolved.
type plannedCall struct {
	arguments
	reason   string
	proposal *branch.Proposal
	run      string
	required []string
}

// inStudy reports whether a run belongs to the study of a task. One that is
// synthetic and a real one can have the same id.
func (r *Runner) inStudy(t jobs.Task, run string) bool {
	if run == "" || run != filepath.Base(run) || strings.HasPrefix(run, ".") {
		return false
	}
	x := lineage.Open(filepath.Join(r.runs, run))
	d := x.Declaration
	return x.Eligibility.OK() && d.Study.ID == t.Study && jobs.KindOf(d.Synthetic) == t.Synthetic
}

// cited returns the job of an earlier call that a model names by its job id, or nil
// if there is none in the study of this task. An earlier task that may be of the
// other study with that id is an error, which names it.
func (r *Runner) cited(t jobs.Task, id, tool string) (*jobs.Job, error) {
	j, e := r.s.Get(id)
	if e != nil || j.Kind != "tool_call" || j.Tool != tool {
		return nil, nil
	}
	of, e := r.s.TaskOf(j.TaskID)
	if e != nil {
		return nil, nil
	}
	if same, e := t.SameStudy(of); !same {
		return nil, e
	}
	return j, nil
}

// proposal returns nil for one that is not in the study of the task.
func (r *Runner) proposal(t jobs.Task, ref string) (*branch.Proposal, error) {
	if strings.HasPrefix(ref, "job-") {
		j, e := r.cited(t, ref, "propose")
		if j == nil {
			return nil, e
		}
		x, e := r.result(j)
		if e != nil {
			return nil, nil
		}
		ref = x.Proposal
	}
	p, e := r.d.Proposal(ref)
	if e != nil || !r.inStudy(t, p.Base.Run) {
		return nil, nil
	}
	return p, nil
}

// derived returns "" for a run that is not in the study of the task.
func (r *Runner) derived(spec Spec, t jobs.Task, ref string) (string, error) {
	if strings.HasPrefix(ref, "job-") {
		j, e := r.cited(t, ref, "request_run")
		if j == nil {
			return "", e
		}
		child, e := r.child(spec, j, "run")
		if e != nil || child == nil || child.Receipt == nil {
			return "", nil
		}
		ref = child.Receipt.Run
	}
	if !r.inStudy(t, ref) {
		return "", nil
	}
	return ref, nil
}

// child returns the preview or the run that a call started.
func (r *Runner) child(spec Spec, call *jobs.Job, kind string) (*jobs.Job, error) {
	j, e := r.saved(call.RequestID + "-" + kind)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	return j, e
}

// previewed returns the newest complete preview that stayed in scope.
func (r *Runner) previewed(p *branch.Proposal) int {
	versions, e := r.d.PreviewVersions(p.ID)
	if e != nil {
		return 0
	}
	for _, n := range slices.Backward(versions) {
		if v, e := r.d.ReadPreview(p.ID, n); e == nil && v.InScope && v.Status == "succeeded" {
			return n
		}
	}
	return 0
}

// authorized finds an unused authorization that pins this proposal.
func (r *Runner) authorized(p *branch.Proposal) (string, error) {
	state, e := r.d.ProposalStatus(p.ID)
	if e != nil {
		return "", e
	}
	for _, a := range state.Authorizations {
		if a.Proposal == p.ID && a.ContentSHA256 == p.ContentSHA256 && a.Used < a.Limit {
			return a.ID, nil
		}
	}
	return "", nil
}

// runnable prepares the formal run of a proposal and reports whether a grant
// covers exactly that run now.
func (r *Runner) runnable(spec Spec, t jobs.Task, p *branch.Proposal) (jobs.Binding, bool, error) {
	b := jobs.Binding{Kind: "run", TaskID: t.ID, RequestID: "run-" + p.ID, Proposal: p.ID, ContentSHA256: p.ContentSHA256, Executor: spec.Executor}
	var e error
	if b.GrantIDs, b.PolicyVersion, e = r.grants(t, spec.Executor, "run_derived"); e != nil {
		return b, false, e
	}
	ok := false
	e = r.s.Locked(func() (e error) { ok, e = r.allowed(t, b, r.affordable); return e })
	return b, ok, e
}

func (r *Runner) plan(spec Spec, t jobs.Task, c jobs.ToolCall, redacted bool) (plannedCall, error) {
	var x plannedCall
	refuse := func(reason string) (plannedCall, error) { x.reason = reason; return x, nil }
	tools := toolsOf(spec)
	i := slices.IndexFunc(tools, func(v model.Tool) bool { return v.Name == c.Name })
	if i < 0 {
		if slices.Contains([]string{"authorize", "approve", "grant", "adopt", "accept"}, c.Name) {
			return refuse("researcher_only")
		}
		return refuse("tool")
	}
	if redacted {
		return refuse("redacted")
	}
	if !valid(tools[i].Schema, c.Arguments) || json.Unmarshal(c.Arguments, &x.arguments) != nil {
		return refuse("schema")
	}
	capability := spec.Kind == "capability"
	refer := func(run string) (e error) {
		if x.run, e = r.derived(spec, t, run); x.run == "" {
			x.reason = "study"
		}
		return e
	}
	switch c.Name {
	case "describe_run":
		if x.File != "" {
			if !capability || x.File != sampleFile || x.Run != "" {
				return refuse("arguments")
			}
			return x, nil
		}
		if capability {
			return refuse("arguments")
		}
		x.run = spec.Base
		if x.Run != "" {
			if e := refer(x.Run); e != nil {
				return x, e
			}
		}
	case "describe_unit":
		x.run = spec.Base
		if x.Run != "" {
			if e := refer(x.Run); e != nil {
				return x, e
			}
		}
		if x.run != "" {
			if _, e := lineage.Open(filepath.Join(r.runs, x.run)).Unit(x.Unit); e != nil {
				return refuse("unit")
			}
		}
	case "contrast":
		if e := refer(x.Against); e != nil {
			return x, e
		}
		if x.run != "" {
			// Both sides are read, so they have to share the base of the task.
			if base, e := r.baseOf(spec, x.run); e != nil || base != spec.BaseSHA256 {
				return refuse("arguments")
			}
		}
	case "propose":
		if (x.Scope == "group") != (len(x.Restore) > 0) || (x.Scope == "batch") != (x.Dedupe != "") {
			return refuse("arguments")
		}
		return x, nil
	case "suggest":
		var e error
		x.Place, x.reason, e = r.point(spec, t, x.Place)
		return x, e
	case "note":
		if (x.Path != "") != (x.Content != "") || (x.Path != "") != (x.Text == "") || x.Path != "" && (!capability || x.Path != samplePath) {
			return refuse("arguments")
		}
		return x, nil
	case "preview", "request_run":
		if capability != (x.Sample != "") {
			return refuse("arguments")
		}
		if capability {
			if x.arguments.Proposal != "" {
				return refuse("arguments")
			}
			x.arguments.Proposal = spec.Proposal
		}
		if x.arguments.Proposal == "" {
			return refuse("arguments")
		}
		var e error
		if x.proposal, e = r.proposal(t, x.arguments.Proposal); e != nil {
			return x, e
		} else if x.proposal == nil {
			return refuse("study")
		}
		if c.Name == "preview" {
			return x, nil
		}
		if r.previewed(x.proposal) == 0 {
			x.required = append(x.required, "preview")
		}
		auth, e := r.authorized(x.proposal)
		if e != nil {
			return x, e
		}
		if auth == "" {
			x.required = append(x.required, "authorization")
		}
		_, ok, e := r.runnable(spec, t, x.proposal)
		if e == nil && !ok {
			x.required = append(x.required, "run_derived")
		}
		if len(x.required) == 0 {
			// The request takes nothing from the grant. Only its run does.
			x.required = []string{"run"}
		}
		return x, e
	}
	return x, nil
}

// origin keeps one logical run step for a proposal, across later requests and
// the tasks that this one continues.
func (r *Runner) origin(t jobs.Task, request string, p *branch.Proposal) (string, error) {
	own := "step-" + Letters(request)
	if p == nil {
		return own, nil
	}
	first := ""
	for id := t.ID; id != ""; {
		hist, e := r.history(id)
		if e != nil {
			return "", e
		}
		for _, turn := range hist {
			for _, c := range turn.calls {
				if first == "" && c.job != nil && c.job.Tool == "request_run" && c.job.Proposal == p.ID {
					first = c.job.OriginStep
				}
			}
		}
		if first != "" {
			return first, nil
		}
		var parent jobs.Task
		if e = load(r.s, "tasks/"+id+"/task.json", &parent); e != nil {
			return "", e
		}
		id = parent.ContinuesFrom
	}
	return own, nil
}

var toolName = regexp.MustCompile(`^[a-z_]{1,64}$`)

// call dispatches one request of a saved turn. A call that already has a job
// is never executed again.
func (r *Runner) call(ctx context.Context, spec Spec, t jobs.Task, turn *jobs.Job, c jobs.ToolCall, redacted bool, refused string) error {
	request, e := r.callName(spec, turn, c.ID)
	if e != nil {
		return e
	}
	id := jobs.ID(request)
	if _, e = r.s.Get(id); !errors.Is(e, os.ErrNotExist) {
		return e
	}
	x, e := r.plan(spec, t, c, redacted)
	if e != nil {
		return e
	}
	if refused != "" {
		x.reason = refused
	}
	tool := c.Name
	if !toolName.MatchString(tool) {
		tool = "unknown"
	}
	b := jobs.Binding{RequestID: request, Kind: "tool_call", TaskID: t.ID, Parent: turn.ID, StepKey: hash([]byte(c.ID)), Executor: spec.Executor, Tool: tool, ArgumentsSHA256: hash(c.Arguments), CallID: c.ID}
	wanted := []string{policy.Action(&jobs.Job{Binding: b}, false)}
	if tool == "describe_unit" {
		wanted = append(wanted, "read_excerpt")
	}
	if b.GrantIDs, b.PolicyVersion, e = r.grants(t, spec.Executor, wanted...); e != nil {
		return e
	}
	if x.reason == "" && (x.Scope != "" || x.run != "") {
		b.Args, _ = json.Marshal(toolArgs{Scope: x.Scope, Run: x.run})
	}
	if x.reason == "" && tool == "suggest" {
		b.Args, _ = json.Marshal(toolArgs{Place: &x.Place})
	}
	if x.reason == "" && x.proposal != nil {
		b.Proposal, b.ContentSHA256 = x.proposal.ID, x.proposal.ContentSHA256
	}
	var step *branch.Proposal
	if tool == "request_run" {
		step = x.proposal
	}
	if b.OriginStep, e = r.origin(t, request, step); e != nil {
		return e
	}
	if x.reason == "" && len(x.required) > 0 {
		reason := "authorization"
		if x.required[0] == "preview" {
			reason = "preview"
		}
		if e = r.s.Locked(func() error {
			if x.required[0] == "run" {
				return nil
			}
			e := r.record(r.s, &jobs.Job{ID: id, Binding: b}, reason)
			if errors.Is(e, ErrRefused) {
				return nil
			}
			return e
		}); e != nil {
			return e
		}
		_, e = r.s.BlockRun(b, x.required)
		return e
	}
	if x.reason != "" {
		r.mu.Lock()
		r.refused[id] = x.reason
		r.mu.Unlock()
	} else if e = r.clear(spec, t, r.report(spec, tool, x), asIs); e != nil {
		return e
	}
	_, e = r.s.ExecuteExternal(b, func(j *jobs.Job) error { return r.execute(ctx, spec, t, j, x) })
	if e == nil {
		return nil
	}
	// A blocked call is an answer for the model, not a failure of the task.
	if j, err := r.s.Get(id); err == nil && j.Outcome == "blocked" {
		return nil
	}
	return e
}

func callBase(turn *jobs.Job, id string) string { return turn.RequestID + "-" + Letters(id)[:16] }

// callName is the request id of a tool call.
func (r *Runner) callName(spec Spec, turn *jobs.Job, id string) (string, error) {
	return r.name(spec, callBase(turn, id))
}

// CallJob names the job of a tool call, also before the call exists.
func (r *Runner) CallJob(task string, turn int, call string) (string, error) {
	spec, _, e := r.spec(task)
	if e != nil {
		return "", e
	}
	request, e := r.turnName(spec, turn)
	if e != nil {
		return "", e
	}
	request, e = r.callName(spec, &jobs.Job{Binding: jobs.Binding{RequestID: request}}, call)
	return jobs.ID(request), e
}

func (r *Runner) execute(ctx context.Context, spec Spec, t jobs.Task, j *jobs.Job, x plannedCall) error {
	if e := r.s.Enter(j.ID, "ariadne"); errors.Is(e, jobs.ErrTaken) || errors.Is(e, jobs.ErrConflict) {
		// The task finds out for itself that it was stopped or taken over.
		return r.abandon(j.ID, "開始前已停止或被接管，沒有執行")
	} else if e != nil {
		return e
	}
	out, e := r.perform(ctx, spec, t, j, x)
	if e != nil {
		return e
	}
	return r.keep(t, j, out)
}

// keep saves a result and ends its call with the digest.
func (r *Runner) keep(t jobs.Task, j *jobs.Job, out Result) error {
	out.Schema, out.JobID, out.Tool = "ariadne.tool-result/v1", j.ID, j.Tool
	if out.Outcome == "" {
		out.Outcome = "succeeded"
	}
	raw, e := json.Marshal(out)
	if e != nil {
		return e
	}
	if e = r.s.Locked(func() error { return r.s.CreateLocked(resultFile(t.ID, j.ID), json.RawMessage(raw)) }); e != nil {
		return e
	}
	if e = r.s.Boundary("call-saved"); e != nil {
		return e
	}
	if e = r.s.FinishExternal(j.ID, jobs.Receipt{Outcome: out.Outcome, ReplySHA256: hash(raw), Reason: out.Reason}); e != nil {
		return e
	}
	return r.s.Settle(j.ID, "ariadne", 0)
}

// publish asks the egress package to recompute a report from the archive.
func (r *Runner) publish(spec Spec, t jobs.Task, id string, report egress.Report) (string, error) {
	a, e := r.access(spec, t)
	if e != nil {
		return "", e
	}
	return r.publishTo(spec, a, id, report)
}
func (r *Runner) publishTo(spec Spec, a egress.Access, id string, report egress.Report) (string, error) {
	c, e := r.catalog(spec)
	if e != nil {
		return "", e
	}
	id = fmt.Sprintf("%s-v%d", id, a.PolicyVersion)
	_, e = c.Publish(r.s, id, a, report)
	return id, e
}

// clear asks before a call begins whether its report can be decided. A call that has
// begun cannot be repeated.
func (r *Runner) clear(spec Spec, t jobs.Task, report *egress.Report, terms func(egress.Access) egress.Access) error {
	if report == nil {
		return nil
	}
	a, e := r.access(spec, t)
	if errors.Is(e, policy.ErrDenied) {
		return nil // which is the answer to the call
	}
	if e != nil {
		return e
	}
	c, e := r.catalog(spec)
	if e != nil {
		return e
	}
	return c.Clear(r.s, terms(a), *report)
}

func asIs(a egress.Access) egress.Access { return a }

// report is what a call ends with, if that is numbers from the archive.
func (r *Runner) report(spec Spec, tool string, x plannedCall) *egress.Report {
	switch {
	case tool == "describe_run" && x.File == "":
		report := egress.Report{Run: x.run}
		for code := range lineage.Open(filepath.Join(r.runs, x.run)).Declaration.Rules {
			report.Rules = append(report.Rules, code)
		}
		slices.Sort(report.Rules)
		return &report
	case tool == "describe_unit":
		return &egress.Report{Run: x.run, Units: []string{x.Unit}}
	case tool == "contrast":
		return &egress.Report{Run: x.run, Compare: spec.Base}
	}
	return nil
}

func (r *Runner) perform(ctx context.Context, spec Spec, t jobs.Task, j *jobs.Job, x plannedCall) (Result, error) {
	var out Result
	blocked := func(reason string) (Result, error) { return Result{Outcome: "blocked", Reason: reason}, nil }
	reply := func() (Result, error) {
		report := r.report(spec, j.Tool, x)
		id, e := r.publish(spec, t, "pub-"+j.RequestID, *report)
		if errors.Is(e, egress.ErrRestricted) || errors.Is(e, policy.ErrDenied) {
			return blocked("restricted")
		}
		out.Report, out.Published = report, id
		return out, e
	}
	switch j.Tool {
	case "describe_run":
		if x.File != "" {
			out.Path, out.SHA256 = x.File, spec.Sample
			return out, nil
		}
		return reply()
	case "describe_unit":
		return reply()
	case "contrast":
		table, e := contrast.Generate(r.runs, r.s.Root.Name(), contrast.Request{Base: spec.Base, Against: []string{x.run}})
		if e != nil {
			return Result{Outcome: "failed", Reason: "failed"}, nil
		}
		raw, e := json.Marshal(table)
		if e != nil {
			return out, e
		}
		if e = r.s.Locked(func() error { return r.s.SaveLocked("tasks/"+t.ID+"/contrasts/"+j.ID+".json", json.RawMessage(raw)) }); e != nil {
			return out, e
		}
		out.Contrast = hash(raw)
		return reply()
	case "propose":
		p, e := r.propose(spec, t, j, x)
		if errors.Is(e, branch.ErrScope) || errors.Is(e, branch.ErrInvalid) {
			return blocked("scope")
		}
		if e == nil {
			out.Proposal = p.ID
		}
		return out, e
	case "preview":
		request, e := r.name(spec, j.RequestID+"-preview")
		if e != nil {
			return out, e
		}
		step := branch.Step{TaskID: t.ID, Parent: j.ID, StepKey: "preview", OriginStep: "step-" + Letters(request)}
		v, e := r.d.AgentPreview(branch.Agent{Step: &step, Executor: spec.Executor, GrantIDs: j.GrantIDs, PolicyVersion: j.PolicyVersion}, request, x.proposal.ID)
		out.Proposal = x.proposal.ID
		if errors.Is(e, policy.ErrDenied) {
			return blocked("denied")
		}
		if e != nil {
			child, bad := r.child(spec, j, "preview")
			if bad != nil {
				return out, bad
			}
			if child != nil && child.Exec == "registered" && child.Waiting != "" {
				// The request is done. What it asked for is up to the researcher.
				return out, nil
			}
			out.Outcome, out.Reason = "failed", "failed"
			return out, nil
		}
		if out.Preview = v.Version; !v.InScope {
			out.Outcome, out.Reason = "failed", "scope"
		}
		return out, nil
	case "suggest":
		out.Hint = &Hint{x.Place, strings.TrimSpace(x.Question), strings.TrimSpace(x.Reason)}
		return out, nil
	case "note":
		out.Note = x.Kind
		if x.Path == "" {
			return out, nil
		}
		return r.writeSample(t, x.Content)
	}
	return out, ErrInvalid
}

func (r *Runner) propose(spec Spec, t jobs.Task, j *jobs.Job, x plannedCall) (*branch.Proposal, error) {
	state, e := r.d.Levers(spec.Base)
	if e != nil {
		return nil, e
	}
	in := branch.Input{RequestID: j.RequestID, Base: branch.Base{Run: spec.Base}, Scope: x.Scope, Reason: "模型任务提出", Label: "模型方案", Purpose: "由研究者决定是否试跑", CreatedBy: "model:" + t.Channel}
	if x.As != "" {
		in.Label = x.As
	}
	if x.Scope == "batch" {
		old, _ := state.Current["dedupe"].(string)
		in.Changes = []branch.Change{{Lever: "dedupe", Old: old, New: x.Dedupe}}
	} else {
		base, _ := state.Current["restore"].([]string)
		in.Changes = []branch.Change{{Lever: "restore", Base: base, Add: x.Restore}}
		if t.Selection != "" {
			in.Selection = &branch.Reference{ID: t.Selection}
		}
	}
	return r.d.Propose(in)
}

// start runs an authorized request. The request and its run share one step. A
// blocked request is continued, so the run names it.
func (r *Runner) start(spec Spec, t jobs.Task, call *jobs.Job) (bool, error) {
	if j, e := r.child(spec, call, "run"); e != nil || j != nil {
		if j != nil && !j.Terminal() && j.Waiting == "" {
			_, e = r.s.Wait(j.ID)
		}
		return false, e
	}
	p, e := r.d.Proposal(call.Proposal)
	if e != nil {
		return false, e
	}
	auth, e := r.authorized(p)
	if e != nil || auth == "" {
		return false, e
	}
	// A run that the policy refuses would use up the step. It is not registered.
	b, ok, e := r.runnable(spec, t, p)
	if e != nil || !ok {
		return false, e
	}
	request, e := r.name(spec, call.RequestID+"-run")
	if e != nil {
		return false, e
	}
	step := branch.Step{TaskID: t.ID, Parent: call.ID, StepKey: "run", OriginStep: call.OriginStep}
	if call.Outcome == "blocked" {
		step.Continues = call.ID
	}
	_, e = r.d.AgentRun(branch.Agent{Step: &step, Executor: spec.Executor, GrantIDs: b.GrantIDs, PolicyVersion: b.PolicyVersion}, branch.Request{Proposal: p.ID, Authorization: auth, RequestID: request, RequestedBy: spec.Executor})
	if j, err := r.child(spec, call, "run"); err != nil || j != nil {
		return err == nil, err
	}
	return false, e
}
