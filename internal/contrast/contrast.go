package contrast

import (
	"errors"
	"fmt"
	"maps"
	"math/big"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/studydecl"
)

type Request struct {
	Base    string   `json:"base"`
	Against []string `json:"against"`
	Ref     string   `json:"ref"`
	Focus   string   `json:"focus"`
	Sweep   string   `json:"sweep"`
	Grid    []string `json:"grid"`
	Trace   string   `json:"trace"`
}
type Table struct {
	Schema  string         `json:"schema"`
	Request Request        `json:"request"`
	Notice  string         `json:"notice"`
	Rows    []Row          `json:"rows"`
	Grid    *Grid          `json:"grid"`
	Sweep   *SweepEvidence `json:"sweep"`
}
type Interval struct {
	Low  string `json:"low"`
	High string `json:"high"`
}
type KeyDelta struct {
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
}
type Differences struct {
	Definition []string `json:"definition"`
	Sample     []string `json:"sample"`
	Model      []string `json:"model"`
	Execution  []string `json:"execution"`
	Conclusion []string `json:"conclusion"`
}
type Row struct {
	Derivation   *baseline.Derivation `json:"derivation"`
	BranchLabel  string               `json:"branch_label"`
	Run          string               `json:"run"`
	RunSHA256    string               `json:"run_sha256"`
	RunStatus    string               `json:"run_status"`
	Eligibility  lineage.Eligibility  `json:"eligibility"`
	Study        string               `json:"study"`
	Synthetic    bool                 `json:"synthetic"`
	Branch       string               `json:"branch"`
	Term         string               `json:"term"`
	Model        string               `json:"model"`
	Inputs       map[string]string    `json:"inputs"`
	Workdir      string               `json:"workdir"`
	Commands     [][]string           `json:"commands"`
	Levers       map[string][]string  `json:"levers"`
	N            *int                 `json:"n"`
	Participants *int                 `json:"participants"`
	Focus        *Ratio               `json:"focus"`
	Estimate     *string              `json:"estimate"`
	Estimate15   string               `json:"estimate_15"`
	SE           *string              `json:"se"`
	Interval     *Interval            `json:"interval"`
	Delta        *string              `json:"delta"`
	Direction    string               `json:"direction"`
	SampleKeys   []string             `json:"sample_keys"`
	Sample       KeyDelta             `json:"sample"`
	Members      KeyDelta             `json:"members"`
	ChangedUnits []string             `json:"changed_units"`
	ChangedCount int                  `json:"changed_count"`
	Status       []string             `json:"status"`
	Reasons      []string             `json:"reasons"`
	Gap          string               `json:"gap"`
	ExitCode     *int                 `json:"exit_code"`
	Attribution  string               `json:"attribution"`
	Trace        []TraceStep          `json:"trace"`
	Differences  Differences          `json:"differences"`
}

func interval(x, se *big.Rat) (*Interval, bool) {
	radius := new(big.Rat).Mul(se, big.NewRat(196, 100))
	lo := new(big.Rat).Sub(x, radius)
	hi := new(big.Rat).Add(x, radius)
	return &Interval{lo.FloatString(12), hi.FloatString(12)}, lo.Sign() <= 0 && hi.Sign() >= 0
}

func child(base, r *observation) bool {
	d := r.Derivation
	return r.Run == base.Run && r.RunSHA256 == base.RunSHA256 || d != nil && d.BaseRun == base.Run && d.BaseRunSHA256 == base.RunSHA256
}

func incompatible(base, ref, r *observation) []string {
	var reasons []string
	if !child(base, r) {
		reasons = append(reasons, "共同祖先不同")
	}
	if ref.Study != r.Study || ref.Synthetic != r.Synthetic {
		reasons = append(reasons, "研究不同")
	}
	if ref.Term != r.Term {
		reasons = append(reasons, "目標項不同")
	}
	hint, unrecorded := modelHint(ref, r)
	if ref.Model != r.Model || hint != "" {
		reasons = append(reasons, "模型不同")
	}
	if hint != "" {
		reasons = append(reasons, hint)
	}
	if unrecorded {
		reasons = append(reasons, "較早的運行沒有記下模型槓桿")
	}
	if ref.Workdir != r.Workdir || ref.leversHash != r.leversHash || !reflect.DeepEqual(ref.normalized, r.normalized) {
		reasons = append(reasons, "估計命令不同")
	}
	for _, inputs := range []map[string]string{r.Inputs, ref.Inputs} {
		for path := range inputs {
			if !base.exempt[path] && r.Inputs[path] != ref.Inputs[path] {
				reasons = append(reasons, "輸入檔不同")
				break
			}
		}
	}
	if r.unitKey == "" || r.unitKey != ref.unitKey {
		reasons = append(reasons, "單位鍵定義不同")
	}
	return slices.Compact(reasons)
}

// comparisons are the ones that are made for two models, by the setting that differs.
var comparisons = map[string]string{"terms": "分步比較", "sample": "分步比較", "inference": "誤差處理並列", "products": "名單進出", "engine": "雙引擎比較"}

// modelHint says how the levers of the model differ, and what to use instead. A lever
// that one side did not record tells nothing about its value there.
func modelHint(ref, r *observation) (hint string, unrecorded bool) {
	var changes, use []string
	if ref.models == nil || r.models == nil {
		return "", false // the levers could not be read, which is a reason of its own
	}
	for id := range ref.models {
		unrecorded = unrecorded || r.models[id] == ""
	}
	for _, id := range slices.Sorted(maps.Keys(r.models)) {
		if ref.models[id] == "" {
			unrecorded = true
		} else if !slices.Equal(ref.Levers[id], r.Levers[id]) {
			changes = append(changes, fmt.Sprintf("%s %v → %v", id, ref.Levers[id], r.Levers[id]))
			use = append(use, comparisons[studydecl.Field(r.models[id])])
		}
	}
	if len(changes) == 0 {
		return "", unrecorded
	}
	slices.Sort(use)
	hint = strings.Join(changes, "，") + "，請改用"
	if use = slices.Compact(use); len(use) > 1 {
		hint += "（每次只比一種差別）"
	}
	return hint + strings.Join(use, "、"), unrecorded
}
func delta(old, next []string) KeyDelta {
	d := KeyDelta{[]string{}, []string{}}
	for _, x := range old {
		if _, ok := slices.BinarySearch(next, x); !ok {
			d.Removed = append(d.Removed, x)
		}
	}
	for _, x := range next {
		if _, ok := slices.BinarySearch(old, x); !ok {
			d.Added = append(d.Added, x)
		}
	}
	return d
}

func ratioChanged(a, b Ratio) bool {
	if a.Value == nil || b.Value == nil {
		return a.Value != b.Value
	}
	x, _ := new(big.Rat).SetString(*a.Value)
	y, _ := new(big.Rat).SetString(*b.Value)
	return x.Cmp(y) != 0
}

func compare(base, ref, r *observation, trace string, sweep *SweepEvidence) Row {
	row := r.Row
	d := &row.Differences
	d.Definition = []string{}
	d.Sample = []string{}
	d.Model = []string{}
	d.Execution = []string{}
	d.Conclusion = []string{}
	if !reflect.DeepEqual(ref.Commands, r.Commands) || r.Workdir != ref.Workdir {
		d.Execution = append(d.Execution, fmt.Sprintf("估計命令 %q %q → %q %q", ref.Workdir, ref.Commands, r.Workdir, r.Commands))
	}
	if !maps.Equal(ref.Inputs, r.Inputs) {
		d.Execution = append(d.Execution, "輸入檔指紋改變")
	}
	if ref.RunStatus != r.RunStatus {
		d.Execution = append(d.Execution, ref.RunStatus+" → "+r.RunStatus)
	}
	if ref.Model != r.Model {
		d.Model = append(d.Model, "模型不同")
	}
	if ref.Term != r.Term {
		d.Model = append(d.Model, "目標項不同")
	}
	for _, k := range slices.Sorted(maps.Keys(r.Levers)) {
		if slices.Equal(ref.Levers[k], r.Levers[k]) || r.models[k] != "" && ref.models[k] == "" {
			continue
		}
		in := &d.Definition
		if r.models[k] != "" {
			in = &d.Model
		}
		*in = append(*in, fmt.Sprintf("%s %v → %v", k, ref.Levers[k], r.Levers[k]))
	}
	issues := incompatible(base, ref, r)
	row.Reasons = append(row.Reasons, issues...)
	if trace != "" {
		row.Trace = traceRecord(ref, r, trace, len(issues) > 0)
	}
	if len(issues) > 0 || r.x == nil || len(row.Reasons) > 0 {
		if len(issues) > 0 || len(row.Status) == 0 {
			row.Status = append(row.Status, "ineligible")
		}
		d.Conclusion = slices.Clone(row.Reasons)
		return row
	}
	row.Sample = delta(ref.SampleKeys, r.SampleKeys)
	row.Members = delta(ref.kept, r.kept)
	row.ChangedUnits = []string{}
	for _, k := range r.SampleKeys {
		if old, ok := ref.ratios[k]; ok && ratioChanged(old, r.ratios[k]) {
			row.ChangedUnits = append(row.ChangedUnits, k)
		}
	}
	row.ChangedCount = len(row.ChangedUnits)
	if len(row.Members.Added)+len(row.Members.Removed) > 0 {
		d.Definition = append(d.Definition, fmt.Sprintf("參與計數的成員增加 %d，減少 %d", len(row.Members.Added), len(row.Members.Removed)))
	}
	if !slices.Equal(ref.SampleKeys, r.SampleKeys) {
		row.Reasons = append(row.Reasons, "樣本不同")
		row.Status = []string{"ineligible"}
		d.Sample = append(d.Sample, fmt.Sprintf("樣本不同，增加 %d，減少 %d", len(row.Sample.Added), len(row.Sample.Removed)))
		d.Conclusion = append(d.Conclusion, "樣本不同，未計算差值")
		return row
	}
	if r.imprecise {
		row.Status = append(row.Status, "imprecise")
	}
	if r.x.Sign()*ref.x.Sign() < 0 {
		row.Status = append(row.Status, "reversed")
		row.Attribution = "未檢驗多組共同影響"
		if sweep != nil {
			if len(sweep.Issues) > 0 {
				row.Reasons = append(row.Reasons, sweep.Issues...)
			} else if sweep.Status == "complete" {
				row.Attribution = fmt.Sprintf("單組恢復 %d 支中變號 %d 支", len(sweep.Expected), sweep.Reversed)
			} else if sweep.Status == "partial" {
				row.Attribution = fmt.Sprintf("掃描不完整（完成 %d／%d），未能檢驗多組共同影響", sweep.Completed, len(sweep.Expected))
			}
		}
		d.Conclusion = append(d.Conclusion, fmt.Sprintf("%s，比例改變 %d 個單位", row.Attribution, row.ChangedCount))
	}
	if len(row.Status) == 0 {
		row.Status = []string{"valid"}
	}
	diff := new(big.Rat).Sub(r.x, ref.x)
	value := diff.FloatString(12)
	row.Delta = &value
	row.Direction = []string{"下降", "不變", "上升"}[diff.Sign()+1]
	d.Conclusion = append(d.Conclusion, row.Direction+" "+value, strings.Join(row.Status, ", "))
	return row
}

// withhold takes the estimate of a run back and says why.
func (r *observation) withhold(reason string) {
	r.Reasons = append(r.Reasons, reason)
	r.x, r.Estimate, r.SE, r.Interval, r.Estimate15 = nil, nil, nil, nil, ""
}

// modelled tells whether a proposal of this workspace about the model made the run.
// Such a run always is a diagnostic row, so nothing else would hold its estimate back.
func (r *observation) modelled(d *branch.Dispatcher) bool {
	p, e := d.Proposal(r.Derivation.Proposal)
	if e == nil {
		return p.Scope == "model"
	}
	// One that cannot be read is no excuse. Another workspace has its own.
	return !errors.Is(e, os.ErrNotExist) && slices.ContainsFunc(r.Derivation.Changes, func(c branch.Change) bool { return r.models[c.Lever] != "" })
}

func Generate(runs, workspace string, q Request) (*Table, error) {
	return newReader().generate(runs, workspace, q)
}
func (src reader) generate(runs, workspace string, q Request) (*Table, error) {
	if len(q.Against) == 0 || q.Base == "" {
		return nil, fmt.Errorf("需要共同祖先和對照運行")
	}
	d, e := branch.Open(runs, workspace)
	if e != nil {
		return nil, e
	}
	defer d.Close()
	if q.Ref == "" {
		q.Ref = q.Base
	}
	byID := map[string]*observation{}
	ordered := []*observation{}
	for _, id := range append([]string{q.Base}, q.Against...) {
		if byID[id] != nil {
			continue
		}
		if e := d.CheckQuarantine(id); e != nil && (!errors.Is(e, branch.ErrQuarantine) || id == q.Base || id == q.Ref) {
			return nil, e
		}
		r, e := src.readRun(runs, id, q.Focus)
		if e != nil {
			return nil, e
		}
		if id != q.Base && child(byID[q.Base], r) {
			if e = r.bind(d); e != nil {
				return nil, e
			}
		}
		ordered = append(ordered, r)
		byID[id] = r
	}
	base, ref := byID[q.Base], byID[q.Ref]
	if base.x == nil || len(base.Reasons) > 0 || ref == nil || ref.x == nil || len(ref.Reasons) > 0 {
		return nil, fmt.Errorf("共同祖先或差值基準無效")
	}
	if reasons := incompatible(base, base, ref); len(reasons) > 0 {
		return nil, fmt.Errorf("共同祖先或差值基準無效：%s", strings.Join(reasons, "；"))
	}
	t := &Table{Schema: "ariadne.contrast/v1", Request: q, Notice: "差值只描述估計對清洗口徑的敏感度，不是用戶行為的因果效應。"}
	if q.Sweep != "" {
		t.Sweep, e = src.checkSweep(d, runs, workspace, q.Sweep, base)
		if e != nil {
			return nil, e
		}
	}
	for _, r := range ordered {
		if r.Derivation != nil {
			err := d.CheckRunEvidence(r.Run, r.RunSHA256, r.RunStatus, r.Derivation)
			if err != nil {
				if len(incompatible(base, ref, r)) == 0 || r == ref || r == base {
					return nil, err
				}
				// Diagnostic rows can describe a different archive. Even then
				// a quarantined estimate cannot appear in a trace or interval.
				if errors.Is(err, branch.ErrQuarantine) || errors.Is(d.CheckQuarantine(r.Run), branch.ErrQuarantine) {
					r.withhold(branch.ErrQuarantine.Error())
				} else if r.modelled(d) {
					r.withhold("派生運行尚未核驗，不給估計")
				}
			}
		}
		t.Rows = append(t.Rows, compare(base, ref, r, q.Trace, t.Sweep))
	}
	if len(q.Grid) > 0 {
		t.Grid, e = grid(base, byID, q.Grid)
		if e != nil {
			return nil, e
		}
	}
	return t, nil
}
