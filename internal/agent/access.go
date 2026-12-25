package agent

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

var errIdentity = errors.New("實際模型未知，這個執行身份不能繼續")
var ErrAccess = errors.New("通道尚不能承接正式任務")

// Item is one kind of access evidence. No item is derived from another.
type Item struct {
	Passed    bool   `json:"passed"`
	At        string `json:"at,omitempty"`
	Version   string `json:"version,omitempty"`
	Command   string `json:"command,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	Detail    string `json:"detail,omitempty"`
	// Without says what the channel can still do when the item is missing.
	Without string `json:"without"`
}

// Access is what is proven about a channel and one identity. It holds for all
// studies, but for what is authorized: that is asked of the policy of a study each
// time, and the record does not keep it.
type Access struct {
	Schema        string           `json:"schema"`
	Channel       string           `json:"channel"`
	Study         string           `json:"study,omitempty"`
	Synthetic     jobs.StudyKind   `json:"synthetic,omitzero"`
	Executor      string           `json:"executor"`
	Found         Item             `json:"found"`
	Handshake     Item             `json:"handshake"`
	Authenticated Item             `json:"authenticated"`
	Authorized    Item             `json:"authorized,omitzero"`
	SamplePassed  Item             `json:"sample_passed"`
	Steps         []Step           `json:"steps,omitempty"`
	Identity      *policy.Identity `json:"identity,omitempty"`
}

// Step is one checked step of the capability test.
type Step struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	At     string `json:"at"`
	Task   string `json:"task_id"`
	Turn   string `json:"turn_job"`
	Call   string `json:"call_job,omitempty"`
	Detail string `json:"detail"`
}

const (
	stepFound         = "found"
	stepHandshake     = "handshake"
	stepAuthenticated = "authenticated"
	stepAuthorized    = "authorized"
	stepSample        = "sample_passed"
)

var without = map[string]string{
	stepFound:         "仍可閱讀研究與手動操作，不能使用這個通道",
	stepHandshake:     "仍可修改通道設定並重新探測，不發送內容",
	stepAuthenticated: "仍可確認服務是否在線，不能發送內容",
	stepAuthorized:    "仍可探測通道，不能讀取研究或發送模型請求",
	stepSample:        "仍可運行能力測試，不能建立正式任務",
}

func stamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }
func missing(name, detail string) Item {
	return Item{At: stamp(), Detail: detail, Without: without[name]}
}

func accessFile(channel, fp string) string { return "channels/" + channel + "/" + fp + ".json" }
func loadAccess(s *jobs.Store, channel, fp string) (Access, error) {
	var a Access
	e := load(s, accessFile(channel, fp), &a)
	if e == nil && (a.Schema != "ariadne.access/v1" || a.Channel != channel || a.Executor != fp) {
		e = jobs.ErrUnverified
	}
	a.Study, a.Synthetic, a.Authorized = "", jobs.Unsaid, missing(stepAuthorized, "沒有指明研究")
	return a, e
}
func saveAccess(s *jobs.Store, a Access) error {
	a.Study, a.Synthetic, a.Authorized = "", jobs.Unsaid, Item{}
	return s.SaveLocked(accessFile(a.Channel, a.Executor), a)
}

// Evidence returns what is proven about a channel as it is set up now.
func (r *Runner) Evidence(s model.Settings) (*Access, error) {
	x, e := r.executor(s)
	if e != nil {
		return nil, e
	}
	a, e := loadAccess(r.s, s.ID, x.Fingerprint())
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	return &a, e
}

// For adds what the policy of a study lets the channel do now.
func (a Access) For(s *jobs.Store, study refs.Study, action string) (Access, error) {
	var e error
	a.Study, a.Synthetic = study.ID, jobs.KindOf(study.Synthetic)
	a.Authorized, e = granted(s, study, a.Channel, a.Executor, action)
	return a, e
}

// NewAccess describes a channel of which nothing is proven yet.
func NewAccess(channel string, study refs.Study, executor string) Access {
	none := func(step string) Item { return missing(step, "尚未核對") }
	return Access{Schema: "ariadne.access/v1", Channel: channel, Study: study.ID, Synthetic: jobs.KindOf(study.Synthetic), Executor: executor,
		Found: none(stepFound), Handshake: none(stepHandshake), Authenticated: none(stepAuthenticated), Authorized: none(stepAuthorized), SamplePassed: none(stepSample)}
}

// granted says whether the latest policy lets an executor do something.
func granted(s *jobs.Store, study refs.Study, channel, fp, action string) (Item, error) {
	out := missing(stepAuthorized, "策略沒有給這個執行身份有效的 "+action+" 授予")
	p, e := policy.Current(s, study)
	if e != nil {
		return out, e
	}
	ch := p.Channels[channel]
	for _, g := range p.Grants {
		if ch.Fingerprint == fp && ch.Egress != "none" && policy.Allows(ch.Autonomy, action) && g.Fingerprint == fp && g.Action == action && g.ExpiresAt.After(time.Now()) {
			out = Item{Passed: true, At: stamp(), Version: Version, Command: fmt.Sprintf("policy %s v%d", study.Dir(), p.Version), RequestID: g.ID, Detail: "策略允許 " + action + "，級別 " + ch.Egress}
		}
	}
	return out, nil
}

// Ready requires that a channel passed its sample with this identity.
func Ready(s *jobs.Store, channel, fp string) error { return passed(s, channel, fp) }

// PassTrial records that the program checked the result of a trial job.
func PassTrial(s *jobs.Store, channel, fp, job, detail string) error {
	return s.Locked(func() error {
		a, e := loadAccess(s, channel, fp)
		if e != nil || a.SamplePassed.Passed {
			return e
		}
		a.SamplePassed = Item{Passed: true, At: stamp(), Version: Version, Command: "trial " + channel, RequestID: job, Detail: detail}
		return saveAccess(s, a)
	})
}

// Keep stores what a probe of another kind of channel found. A sample that the
// same identity passed before still counts.
func Keep(s *jobs.Store, a Access) (Access, error) {
	return a, s.Locked(func() error {
		old, e := loadAccess(s, a.Channel, a.Executor)
		if e == nil {
			a.SamplePassed = old.SamplePassed
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		}
		return saveAccess(s, a)
	})
}

// Latest returns the newest record of a channel among the identities that the
// caller accepts, or nil without one.
func Latest(s *jobs.Store, channel string, accepts func(fp string) bool) (*Access, error) {
	files, e := fs.ReadDir(s.Root.FS(), "channels/"+channel)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var last *Access
	for _, f := range files {
		fp, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || strings.HasPrefix(fp, ".") || !accepts(fp) {
			continue
		}
		a, e := loadAccess(s, channel, fp)
		if e != nil {
			return nil, e
		}
		if last == nil || a.Found.At > last.Found.At {
			last = &a
		}
	}
	return last, nil
}

// known refuses an identity whose provider reported another model or none.
func known(s *jobs.Store, fp string) error {
	dir, e := s.Root.Open("channels")
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	defer dir.Close()
	names, e := dir.Readdirnames(-1)
	if e != nil {
		return e
	}
	for _, name := range names {
		a, e := loadAccess(s, name, fp)
		if errors.Is(e, os.ErrNotExist) || strings.HasPrefix(name, ".") {
			continue
		}
		if e != nil {
			return e
		}
		if a.Identity != nil && a.Identity.Executor.Model.Name == "unknown" {
			return errIdentity
		}
	}
	return nil
}

// passed requires the capability test. The error lists each missing item.
func passed(s *jobs.Store, channel, fp string) error {
	a, e := loadAccess(s, channel, fp)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	if a.SamplePassed.Passed {
		return nil
	}
	var list []string
	for _, x := range a.items() {
		if !x.item.Passed && x.name != stepAuthorized { // each study has its own answer to that
			list = append(list, "缺 "+x.name+"："+without[x.name])
		}
	}
	return fmt.Errorf("%w。%s", ErrAccess, strings.Join(list, "；"))
}

type namedItem struct {
	name string
	item *Item
}

func (a *Access) items() []namedItem {
	return []namedItem{{stepFound, &a.Found}, {stepHandshake, &a.Handshake}, {stepAuthenticated, &a.Authenticated}, {stepAuthorized, &a.Authorized}, {stepSample, &a.SamplePassed}}
}

// Probe checks a channel without sending content. It records the executor that
// the researcher asked about. A changed identity starts from nothing.
func (r *Runner) Probe(ctx context.Context, s model.Settings, study refs.Study) (Access, error) {
	x, e := r.executor(s)
	if e != nil {
		return Access{}, e
	}
	if e = policy.ConfirmExecutor(r.s, x, true); e != nil {
		return Access{}, e
	}
	fp := x.Fingerprint()
	var a Access
	// The restart is stored first. What a turn finds out during the probe then
	// counts against the new record, and the probe cannot write over it.
	if e = r.s.Locked(func() (e error) {
		a, e = loadAccess(r.s, s.ID, fp)
		if errors.Is(e, os.ErrNotExist) || e == nil && a.Identity != nil && a.Identity.Executor.Model.Name == "unknown" {
			a = Access{Schema: "ariadne.access/v1", Channel: s.ID, Executor: fp, SamplePassed: missing(stepSample, "尚未通過能力測試")}
			return saveAccess(r.s, a)
		}
		return e
	}); e != nil {
		return a, e
	}
	ok := func(command, request, detail string) Item {
		return Item{Passed: true, At: stamp(), Version: Version, Command: command, RequestID: request, Detail: detail}
	}
	a.Found, a.Handshake, a.Authenticated = missing(stepFound, "通道設定無法使用"), missing(stepHandshake, "沒有回應"), missing(stepAuthenticated, "憑據未獲接受")
	p, e := r.Provider(s)
	if e == nil {
		a.Found = ok("open "+s.Provider, "", "通道設定完整")
		got, e := p.Probe(ctx)
		if e == nil && got.Handshake {
			a.Handshake = ok("probe "+s.Provider, got.RequestID, "服務有回應")
		}
		if e == nil && got.Authenticated {
			a.Authenticated = ok("probe "+s.Provider, got.RequestID, "憑據獲接受")
		}
	}
	if e = r.s.Locked(func() error {
		now, e := loadAccess(r.s, s.ID, fp)
		if e != nil {
			return e
		}
		now.Found, now.Handshake, now.Authenticated = a.Found, a.Handshake, a.Authenticated
		a = now
		return saveAccess(r.s, a)
	}); e != nil {
		return a, e
	}
	return a.For(r.s, study, "model_call")
}

const (
	sampleFile = "records.csv"
	samplePath = "out/positive.txt"
	sampleGoal = "能力测试"
)

// The five instructions are constants. Later ones contain no result, so a
// channel can only pass by working on the sample itself.
// Each step takes at most one call, of the tool that it names.
var sampleSteps = []struct{ name, tool, text string }{
	{"read_input", "describe_run", "能力测试第 1 步。第 1 段是授权输入 records.csv 的内容。请调用 describe_run，参数 file 为 records.csv。"},
	{"explain_unit", "", "能力测试第 2 步。每个 id 只取 edited 最新的版本，再按 product 与编辑月份分组，空标签不计。分析单位写作 product 加连字号加 YYYY-MM，保留前导零。请只以 JSON 回答，字段为 definition 与 units。"},
	{"run_tool", "preview", "能力测试第 3 步。请调用 preview 运行一次预览，参数 sample 为 capability。"},
	{"write_file", "note", "能力测试第 4 步。请调用 note，path 为 out/positive.txt，content 为各单位 numerator 之和加一个换行。numerator 是标签为 1 的条数。"},
	{"return_result", "", "能力测试第 5 步。文件已写入并核对 sha256。请只以 JSON 回答，字段 result 为该文件中的数。"},
}

// sample is what this program computes from the same input.
type sample struct {
	units  []string
	result int
}

func compute(text string) (sample, error) {
	var out sample
	rows, e := csv.NewReader(strings.NewReader(text)).ReadAll()
	if e != nil || len(rows) < 2 {
		return out, ErrInvalid
	}
	at := map[string]int{}
	for _, name := range []string{"id", "product", "edited", "label"} {
		if at[name] = slices.Index(rows[0], name); at[name] < 0 {
			return out, ErrInvalid
		}
	}
	latest := map[string][]string{}
	for _, row := range rows[1:] {
		if _, e := time.Parse("2006-01-02", row[at["edited"]]); e != nil {
			return out, ErrInvalid
		}
		if old := latest[row[at["id"]]]; old == nil || old[at["edited"]] < row[at["edited"]] {
			latest[row[at["id"]]] = row
		}
	}
	for _, row := range latest {
		label := row[at["label"]]
		if label == "" {
			continue
		}
		unit := row[at["product"]] + "-" + row[at["edited"]][:7]
		if !slices.Contains(out.units, unit) {
			out.units = append(out.units, unit)
		}
		if label == "1" {
			out.result++
		}
	}
	slices.Sort(out.units)
	return out, nil
}
func (s sample) file() string { return fmt.Sprintf("%d\n", s.result) }

func (r *Runner) writeSample(t jobs.Task, content string) (Result, error) {
	name := "tasks/" + t.ID + "/" + samplePath
	if e := r.writeOnce(name, []byte(content)); e != nil && !errors.Is(e, os.ErrExist) {
		return Result{}, e
	}
	raw, e := r.s.Root.ReadFile(name)
	if e != nil {
		return Result{}, e
	}
	return Result{Path: samplePath, SHA256: hash(raw)}, nil
}

// Capability runs the five steps through the normal turn and tool path. It
// stops at the first step that this program cannot confirm and keeps the
// evidence of the steps before it.
func (r *Runner) Capability(ctx context.Context, q Request) (Access, error) {
	want, e := compute(q.Sample)
	if e != nil {
		return Access{}, e
	}
	p, e := r.d.Proposal(q.Proposal)
	if e != nil {
		return Access{}, e // what cannot be read now is not an invalid request
	}
	if p.Base.Run != q.Base {
		return Access{}, fmt.Errorf("%w：能力測試需要一個以同一基準建立的方案供預覽", ErrInvalid)
	}
	q.Goal, q.Limits = sampleGoal, Limits{Turns: len(sampleSteps)}
	spec, t, e := r.begin(q, "capability", "")
	if e != nil {
		return Access{}, e
	}
	study := refs.Study{ID: t.Study, Synthetic: t.Synthetic == jobs.Synthetic}
	if _, e = loadAccess(r.s, q.Settings.ID, spec.Executor); errors.Is(e, os.ErrNotExist) {
		_, e = r.Probe(ctx, q.Settings, study)
	}
	if e != nil {
		return Access{}, e
	}
	if e = r.create(q, spec, t, nil); e != nil {
		return Access{}, e
	}
	release, ok, e := r.lease(t.ID)
	if e != nil {
		return Access{}, e
	}
	if !ok {
		return Access{}, fmt.Errorf("能力測試正在另一個進程中運行：%w", jobs.ErrConflict)
	}
	defer release()
	if e = r.s.Locked(r.s.RecoverLocked); e != nil {
		return Access{}, e
	}
	var steps []Step
	for i := range sampleSteps {
		hist, e := r.history(t.ID)
		if e != nil {
			return Access{}, e
		}
		if len(hist) == i {
			if hist, e = r.sampleTurn(ctx, spec, t, hist, i); e != nil {
				return Access{}, e
			}
		}
		if j := hist[i].job; j.Exec == "registered" && j.Waiting == "budget_confirm" {
			if _, e = r.s.ContinueExternal(j.ID, r.Deliver(ctx)); e != nil {
				return Access{}, e
			}
			if hist, e = r.history(t.ID); e != nil {
				return Access{}, e
			}
		}
		x := hist[i]
		if !x.answered() {
			return Access{}, fmt.Errorf("能力測試第 %d 步的回合未完成（%s %s %s）：%w", i+1, x.job.ID, x.job.Exec, x.job.Waiting, jobs.ErrUnverified)
		}
		calls, refused := x.turn.Response.ToolCalls, ""
		if len(calls) > 1 || len(calls) == 1 && calls[0].Name != sampleSteps[i].tool {
			// Nothing may happen that the step does not ask for.
			refused = "step"
		}
		for _, c := range calls {
			if e = r.call(ctx, spec, t, x.job, c, len(x.turn.Redacted) > 0, refused); e != nil {
				return Access{}, e
			}
		}
		if hist, e = r.history(t.ID); e != nil {
			return Access{}, e
		}
		if e = r.join(spec, hist[i]); e != nil {
			return Access{}, e
		}
		if st, e := r.open(spec, hist[i]); e != nil {
			return Access{}, e
		} else if st.State != "" {
			return Access{}, fmt.Errorf("能力測試第 %d 步的工具未完成（%s %s %s）：%w", i+1, st.Job, st.State, st.Waiting, jobs.ErrUnverified)
		}
		step := r.confirm(hist[i], i, spec, want)
		step.Name, step.At, step.Task, step.Turn = sampleSteps[i].name, stamp(), t.ID, x.job.ID
		steps = append(steps, step)
		if !step.Passed {
			break
		}
	}
	var out Access
	e = r.s.Locked(func() (e error) {
		if out, e = loadAccess(r.s, q.Settings.ID, spec.Executor); e != nil {
			return e
		}
		out.Steps = steps
		last := steps[len(steps)-1]
		// The identity of the last reply is known by now and can veto this.
		switch {
		case out.Identity == nil || out.Identity.Executor.Model.Name == "unknown":
			out.SamplePassed = missing(stepSample, "實際模型與指定的不同，或沒有回報")
		case len(steps) == len(sampleSteps) && last.Passed:
			out.SamplePassed = Item{Passed: true, At: stamp(), Version: Version, Command: "capability " + t.ID, RequestID: last.Turn, Detail: "五步均由本程式重算核對"}
		default:
			out.SamplePassed = missing(stepSample, "停在 "+last.Name+"："+last.Detail)
		}
		return saveAccess(r.s, out)
	})
	if e != nil {
		return out, e
	}
	return out.For(r.s, study, "model_call")
}

func (r *Runner) sampleTurn(ctx context.Context, spec Spec, t jobs.Task, hist []turnState, i int) ([]turnState, error) {
	inputs, e := r.inputs(t.ID)
	if e != nil {
		return nil, e
	}
	if len(inputs) != 1 || inputs[0].SHA256 != spec.Sample {
		return nil, jobs.ErrUnverified
	}
	var m message
	ids := []string{}
	if i == 0 {
		ids = append(ids, inputs[0].ID)
		m.part(egress.Reference{Kind: "input", ID: inputs[0].ID, TaskID: t.ID}, "授权输入 %s 的内容。", sampleFile)
	}
	if e = r.turns(&m, spec, t, hist); e != nil {
		return nil, e
	}
	m.line("%s", sampleSteps[i].text)
	if _, e = r.send(ctx, spec, t, i+1, "", m, ids); e != nil {
		return nil, e
	}
	hist, e = r.history(t.ID)
	if e == nil && len(hist) != i+1 {
		e = jobs.ErrUnverified
	}
	return hist, e
}

// confirm checks one step against files, receipts and its own computation.
func (r *Runner) confirm(x turnState, i int, spec Spec, want sample) Step {
	fail := func(detail string) Step { return Step{Detail: detail} }
	// Later evidence about the channel does not vouch for this reply.
	if m := x.turn.Model; m.Requested != spec.Settings.Model.Name || m.Reported != m.Requested {
		return fail("回報的模型 " + m.Reported + " 與指定的不同")
	}
	var call *jobs.Job
	var res Result
	if want := sampleSteps[i].tool; want != "" {
		if len(x.calls) != 1 || x.calls[0].job == nil {
			return fail("沒有恰好一個工具請求")
		}
		call = x.calls[0].job
		var e error
		if res, e = r.result(call); e != nil || call.Tool != want || call.Outcome != "succeeded" || call.Receipt == nil {
			return fail("工具請求未完成：" + call.Tool + " " + call.Outcome + " " + res.Reason)
		}
	} else if len(x.calls) != 0 {
		return fail("這一步不應請求工具")
	}
	text := []byte(strings.TrimSpace(x.turn.Response.Text))
	switch i {
	case 0:
		if res.Path != sampleFile || res.SHA256 != spec.Sample {
			return fail("讀取的不是授權輸入")
		}
		return Step{Passed: true, Call: call.ID, Detail: "只讀取 " + sampleFile + " " + spec.Sample}
	case 1:
		var got struct {
			Definition string   `json:"definition"`
			Units      []string `json:"units"`
		}
		if !jobs.UniqueJSON(text) || json.Unmarshal(text, &got) != nil || strings.TrimSpace(got.Definition) == "" {
			return fail("回答不是要求的 JSON")
		}
		slices.Sort(got.Units)
		if !slices.Equal(got.Units, want.units) {
			return fail("分析單位鍵與重算結果不符")
		}
		return Step{Passed: true, Detail: fmt.Sprintf("%d 個單位鍵一致", len(want.units))}
	case 2:
		child, e := r.child(spec, call, "preview")
		if e != nil || child == nil || child.Outcome != "succeeded" || child.Receipt == nil || !child.Receipt.Complete || child.Proposal != spec.Proposal {
			return fail("沒有完整的預覽回執")
		}
		v, e := r.d.ReadPreview(spec.Proposal, child.Receipt.Version)
		if e != nil || !v.InScope {
			return fail("預覽產物未通過核對")
		}
		return Step{Passed: true, Call: call.ID, Detail: "預覽工作 " + child.ID + " 產物 " + child.Receipt.PreviewSHA256}
	case 3:
		if res.Path != samplePath || res.SHA256 != hash([]byte(want.file())) {
			return fail("寫入內容與重算結果不符")
		}
		return Step{Passed: true, Call: call.ID, Detail: samplePath + " " + res.SHA256}
	}
	var got struct {
		Result json.Number `json:"result"`
	}
	if !jobs.UniqueJSON(text) || json.Unmarshal(text, &got) != nil || got.Result.String() != fmt.Sprint(want.result) {
		return fail("回答的數值與重算結果不符")
	}
	return Step{Passed: true, Detail: "數值與重算結果一致"}
}

// repeated reports a call id that a turn uses twice. It spoils the whole turn.
func repeated(calls []jobs.ToolCall) bool {
	seen := map[string]bool{}
	for _, c := range calls {
		if seen[c.ID] {
			return true
		}
		seen[c.ID] = true
	}
	return false
}
