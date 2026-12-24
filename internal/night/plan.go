// Package night computes a night plan: what it allows, in which order its items
// run, when they stop, what they found and what to tell the researcher. It only
// computes. Callers store the results, write the grants and start the work.
// Every time comes from internal/clock and is passed in.
package night

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	ErrPlan  = errors.New("夜间计划无效")
	ErrCycle = fmt.Errorf("%w：项目的依赖成环", ErrPlan)
	ErrState = errors.New("夜间计划的记录缺失或互相矛盾")
)

const Schema = "ariadne.nightplan/v1"

type Plan struct {
	Schema        string      `json:"schema"`
	ID            string      `json:"plan_id"`
	Version       int         `json:"version"`
	Study         refs.Study  `json:"study"`
	Window        Span        `json:"window"`
	Budget        Budget      `json:"budget"`
	Concurrency   Concurrency `json:"concurrency"`
	Devices       []string    `json:"devices"`
	Deadlines     []Deadline  `json:"deadlines"`
	Items         []Item      `json:"items"`
	Risk          string      `json:"risk_tolerance"`
	ReviewMinutes int64       `json:"review_minutes"`
	RemedyMinutes int64       `json:"remedy_minutes"`
	Calendar      *string     `json:"calendar"`
	Slots         []Span      `json:"discussion_slots"`
	Hours         Hours       `json:"working_hours"`
	Egress        Egress      `json:"egress"`
}

// Span includes its start and not its end.
type Span struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

type Budget struct {
	MaxMicros       int64 `json:"max_micros"`
	ReservePermille int64 `json:"reserve_permille"`
}

type Concurrency struct {
	Max        int `json:"max"`
	WhenActive int `json:"when_active"`
}

type Deadline struct {
	ID   string    `json:"id"`
	Kind string    `json:"kind"`
	Hard bool      `json:"hard"`
	At   time.Time `json:"at"`
}

type Hours struct {
	Start string `json:"start"`
	End   string `json:"end"`
	TZ    string `json:"tz"`
}

type Egress struct {
	Level string `json:"level"`
	Data  string `json:"data"`
}

type Item struct {
	ID           string     `json:"id"`
	Kind         string     `json:"kind"`
	Goal         string     `json:"goal"`
	Scope        Scope      `json:"scope"`
	Checks       []Check    `json:"checks"`
	Precision    *Precision `json:"precision"`
	Must         bool       `json:"must"`
	Deferrable   bool       `json:"deferrable"`
	Forbidden    []string   `json:"forbidden"`
	DeliverBy    *string    `json:"deliver_by"`
	Budget       Limits     `json:"budget"`
	Exit         []Exit     `json:"exit"`
	DependsOn    []string   `json:"depends_on"`
	OnDependency string     `json:"on_dependency_failure"`
	ShakeCore    int64      `json:"shake_core"`
	Value        int64      `json:"value"`
	Channel      string     `json:"channel"`
	Executor     string     `json:"executor"`
	Reserve      bool       `json:"reserve"`
	ThinkNow     bool       `json:"think_now"`
}

type Limits struct {
	MaxMicros  int64 `json:"max_micros"`
	MaxMinutes int64 `json:"max_minutes"`
}

type Scope struct {
	Units []Unit `json:"units"`
}

// Unit is what one read covers: a formal run or a preview, whole or narrowed to
// one version of a selection.
type Unit struct {
	Kind          string     `json:"kind"`
	Run           string     `json:"run,omitzero"`
	RunSHA256     string     `json:"run_sha256,omitzero"`
	Job           string     `json:"job,omitzero"`
	PreviewSHA256 string     `json:"preview_sha256,omitzero"`
	Selection     *Selection `json:"selection"`
}

type Selection struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}

// Key tells units apart. The parts cannot contain the separator.
func (u Unit) Key() string {
	k := strings.Join([]string{u.Kind, u.Run, u.RunSHA256, u.Job, u.PreviewSHA256}, "|")
	if u.Selection != nil {
		k += "|" + u.Selection.ID + "|" + u.Selection.SHA256
	}
	return k
}

type Field struct {
	Path  string   `json:"path"`
	Keys  []string `json:"keys"`
	Field string   `json:"field"`
}

// Baseline is the field of a formal run that a check compares with.
type Baseline struct {
	Run       string   `json:"run"`
	RunSHA256 string   `json:"run_sha256"`
	Path      string   `json:"path"`
	Keys      []string `json:"keys"`
	Field     string   `json:"field"`
}

func (b Baseline) unit() Unit   { return Unit{Kind: "run", Run: b.Run, RunSHA256: b.RunSHA256} }
func (b Baseline) field() Field { return Field{b.Path, b.Keys, b.Field} }

type Check struct {
	ID       string   `json:"id"`
	Field    Field    `json:"field"`
	Op       string   `json:"op"`
	Baseline Baseline `json:"baseline"`
}

type Precision struct {
	Field     Field  `json:"field"`
	Direction string `json:"direction"`
	Threshold string `json:"threshold"`
}

// Exit is one condition after which the item starts nothing more. Count belongs
// to verified_claims and Max to all other kinds.
type Exit struct {
	Kind  string `json:"kind"`
	Count int64  `json:"count,omitzero"`
	Max   int64  `json:"max,omitzero"`
}

func (p Plan) Batch() string { return fmt.Sprintf("%s@%d", p.ID, p.Version) }

func (p Plan) item(id string) (Item, bool) {
	i := slices.IndexFunc(p.Items, func(x Item) bool { return x.ID == id })
	if i < 0 {
		return Item{}, false
	}
	return p.Items[i], true
}

func (p Plan) deadline(id *string) (Deadline, bool) {
	if id == nil {
		return Deadline{}, false
	}
	i := slices.IndexFunc(p.Deadlines, func(d Deadline) bool { return d.ID == *id })
	if i < 0 {
		return Deadline{}, false
	}
	return p.Deadlines[i], true
}

// Digest identifies the content of one version.
func (p Plan) Digest() (string, error) { return refs.Digest(p) }

// DecodePlan accepts only a complete and consistent plan.
func DecodePlan(raw []byte) (Plan, error) {
	p, e := exact[Plan](raw)
	if e != nil {
		return Plan{}, e
	}
	return p, p.Check()
}

// exact decodes a value and writes it again. A member that is missing, null
// where nothing may be null, or written in another form shows as a difference.
func exact[T any](raw []byte) (T, error) {
	var x, none T
	if fs.Decode(raw, &x) != nil {
		return none, refuse("有无法识别或类型不对的字段")
	}
	again, e := jsonv2.Marshal(x)
	if e != nil {
		return none, refuse("无法写回")
	}
	a, e1 := refs.Canonical(json.RawMessage(raw))
	b, e2 := refs.Canonical(json.RawMessage(again))
	if e1 != nil || e2 != nil || !bytes.Equal(a, b) {
		return none, refuse("缺少字段、字段为空，或时间与数字没有按规定格式写")
	}
	return x, nil
}

func refuse(format string, args ...any) error {
	return fmt.Errorf("%w：%s", ErrPlan, fmt.Sprintf(format, args...))
}

var (
	planID    = regexp.MustCompile(`^np-[0-9a-f]{16}$`)
	sha       = regexp.MustCompile(`^[0-9a-f]{64}$`)
	decimal   = regexp.MustCompile(`^-?(0|[1-9][0-9]{0,29})(\.[0-9]{1,30})?$`)
	clockTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

	earliest = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	farthest = time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC)
)

// Sums over all items of one plan stay far below the largest int64.
const (
	mostItems   = 1000
	mostMicros  = 1_000_000_000_000_000
	mostMinutes = 366 * 24 * 60
	mostRank    = 1_000_000
)

func between(v, least, most int64) bool { return least <= v && v <= most }

func (s Span) valid() bool { return plausible(s.Start) && plausible(s.End) && s.Start.Before(s.End) }

func (s Span) holds(t time.Time) bool { return !t.Before(s.Start) && t.Before(s.End) }

func plausible(t time.Time) bool { return !t.Before(earliest) && t.Before(farthest) }

// Check refuses a plan that cannot be carried out as written.
func (p Plan) Check() error {
	switch {
	case p.Schema != Schema || !planID.MatchString(p.ID) || p.Version < 1:
		return refuse("格式、编号或版本不对")
	case !fs.ID(p.Study.ID):
		return refuse("研究编号不对")
	case !p.Window.valid():
		return refuse("窗口的开始必须早于结束")
	case !between(p.Budget.MaxMicros, 0, mostMicros) || !between(p.Budget.ReservePermille, 0, 1000):
		return refuse("额度或保留比例超出范围")
	case p.Concurrency.Max < 1 || p.Concurrency.WhenActive < 0 || p.Concurrency.WhenActive > p.Concurrency.Max:
		return refuse("并行上限不对")
	case len(p.Devices) == 0 || !distinct(p.Devices) || !all(p.Devices, fs.ID):
		return refuse("设备列表不对")
	case !slices.Contains([]string{"low", "medium", "high"}, p.Risk):
		return refuse("风险偏好只能是 low、medium 或 high")
	case !between(p.ReviewMinutes, 0, mostMinutes) || !between(p.RemedyMinutes, 0, mostMinutes):
		return refuse("复核或补救时间超出范围")
	case p.Calendar != nil && !fs.ID(*p.Calendar):
		return refuse("日历授权编号不对")
	case !all(p.Slots, Span.valid):
		return refuse("讨论时段的开始必须早于结束")
	case !slices.Contains(levels[:3], p.Egress.Level) || p.Egress.Data != "scope":
		return refuse("外发范围只能是 none、summary 或 excerpt，数据只能是 scope")
	}
	if _, e := p.Hours.zone(); e != nil {
		return e
	}
	if e := p.checkDeadlines(); e != nil {
		return e
	}
	return p.checkItems()
}

func (h Hours) zone() (*time.Location, error) {
	if !clockTime.MatchString(h.Start) || !clockTime.MatchString(h.End) || h.Start >= h.End {
		return nil, refuse("工作时间必须写成 HH:MM，且开始早于结束")
	}
	z, e := location(h.TZ)
	if e != nil {
		return nil, refuse("工作时间的时区不对")
	}
	return z, nil
}

// location refuses the two names that Go reads as something other than an entry
// of the time zone database.
func location(name string) (*time.Location, error) {
	if name == "" || name == "Local" {
		return nil, errors.New("night: unknown time zone")
	}
	return time.LoadLocation(name)
}

func (p Plan) checkDeadlines() error {
	var ids []string
	for _, d := range p.Deadlines {
		if !fs.ID(d.ID) || !plausible(d.At) || d.Kind != "submission" && d.Kind != "meeting" {
			return refuse("期限 %q 的编号、种类或时间不对", d.ID)
		}
		ids = append(ids, d.ID)
	}
	if !distinct(ids) {
		return refuse("期限编号重复")
	}
	return nil
}

func (p Plan) checkItems() error {
	if len(p.Items) == 0 || len(p.Items) > mostItems {
		return refuse("项目数必须在 1 到 %d 之间", mostItems)
	}
	var ids []string
	for _, i := range p.Items {
		ids = append(ids, i.ID)
	}
	if !distinct(ids) {
		return refuse("项目编号重复")
	}
	for _, i := range p.Items {
		if e := p.checkItem(i, ids); e != nil {
			return fmt.Errorf("%w（项目 %s）", e, i.ID)
		}
	}
	if _, ok := sequence(p.Items); !ok {
		return ErrCycle
	}
	return nil
}

func (p Plan) checkItem(i Item, ids []string) error {
	known := func(id string) bool { return slices.Contains(ids, id) }
	switch {
	case !fs.ID(i.ID):
		return refuse("项目编号不对")
	case tools[i.Kind] == nil:
		return refuse("项目种类只能是 counterexample、check 或 explore")
	case strings.TrimSpace(i.Goal) == "":
		return refuse("没有写目标")
	case !distinct(i.Forbidden) || !all(i.Forbidden, func(t string) bool { return actionOf[t] != "" }):
		return refuse("禁止项里有不认识或重复的工具")
	case !between(i.Budget.MaxMicros, 0, mostMicros) || !between(i.Budget.MaxMinutes, 1, mostMinutes):
		return refuse("项目额度或时限超出范围")
	case !distinct(i.DependsOn) || !all(i.DependsOn, known):
		return refuse("依赖了重复的或不存在的项目")
	case i.OnDependency != "block" && i.OnDependency != "continue":
		return refuse("前置项失败时的处理只能是 block 或 continue")
	case !between(i.ShakeCore, 0, mostRank) || !between(i.Value, 0, mostRank):
		return refuse("重要程度超出范围")
	case !fs.ID(i.Channel) || !sha.MatchString(i.Executor):
		return refuse("通道或执行身份不对")
	case len(i.Exit) == 0 || !all(i.Exit, Exit.valid):
		return refuse("退出条件不对")
	}
	if i.DeliverBy != nil {
		if d, ok := p.deadline(i.DeliverBy); !ok || !d.At.After(p.Window.Start) {
			return refuse("交付期限不存在，或不晚于窗口开始")
		}
	}
	if e := i.checkScope(); e != nil {
		return e
	}
	return i.checkClaims()
}

func (e Exit) valid() bool {
	switch e.Kind {
	case "verified_claims":
		return e.Count > 0 && e.Max == 0
	case "tool_calls", "micros":
		return e.Max > 0 && e.Count == 0
	case "minutes":
		return between(e.Max, 1, mostMinutes) && e.Count == 0
	}
	return false
}

func (i Item) checkScope() error {
	var keys []string
	for _, u := range i.Scope.Units {
		if !u.valid() {
			return refuse("范围里有不完整的单位")
		}
		keys = append(keys, u.Key())
	}
	if len(keys) == 0 || !distinct(keys) {
		return refuse("范围为空或有重复的单位")
	}
	return nil
}

func (u Unit) valid() bool {
	if s := u.Selection; s != nil && (!fs.ID(s.ID) || !sha.MatchString(s.SHA256)) {
		return false
	}
	switch u.Kind {
	case "run":
		return fs.ID(u.Run) && sha.MatchString(u.RunSHA256) && u.Job == "" && u.PreviewSHA256 == ""
	case "preview":
		return fs.ID(u.Job) && sha.MatchString(u.PreviewSHA256) && u.Run == "" && u.RunSHA256 == ""
	}
	return false
}

func (f Field) valid() bool {
	return f.Path != "" && f.Field != "" && !strings.HasPrefix(f.Path, "/") && !slices.Contains(strings.Split(f.Path, "/"), "..")
}

func (i Item) checkClaims() error {
	var ids []string
	for _, c := range i.Checks {
		b := c.Baseline
		compared := slices.ContainsFunc(i.Scope.Units, func(u Unit) bool {
			return u.Kind == "run" && u.Run == b.Run && u.RunSHA256 == b.RunSHA256
		})
		if !fs.ID(c.ID) || !c.Field.valid() || !b.field().valid() || !operators[c.Op] || !compared {
			return refuse("命题 %q 的字段、比较或比较对象不对，比较对象必须在范围内", c.ID)
		}
		ids = append(ids, c.ID)
	}
	if len(ids) == 0 || !distinct(ids) {
		return refuse("没有可核对的命题，或命题编号重复")
	}
	if q := i.Precision; q != nil && (!q.Field.valid() || !decimal.MatchString(q.Threshold) || q.Direction != "at_least" && q.Direction != "at_most") {
		return refuse("精度的字段、方向或门槛不对")
	}
	return nil
}

func distinct(list []string) bool {
	seen := map[string]bool{}
	for _, s := range list {
		if seen[s] {
			return false
		}
		seen[s] = true
	}
	return true
}

func all[T any](list []T, ok func(T) bool) bool {
	return !slices.ContainsFunc(list, func(x T) bool { return !ok(x) })
}

// sequence orders items so that each follows everything it depends on. It
// reports false for a cycle.
func sequence(items []Item) ([]string, bool) {
	var out []string
	missing, children := map[string]int{}, map[string][]string{}
	for _, i := range items {
		missing[i.ID] = len(i.DependsOn)
		for _, d := range i.DependsOn {
			children[d] = append(children[d], i.ID)
		}
	}
	for len(out) < len(items) {
		before := len(out)
		for _, i := range items {
			if missing[i.ID] != 0 {
				continue
			}
			out, missing[i.ID] = append(out, i.ID), -1
			for _, c := range children[i.ID] {
				missing[c]--
			}
		}
		if len(out) == before {
			return nil, false
		}
	}
	return out, true
}
