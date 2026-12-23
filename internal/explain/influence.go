package explain

import (
	"math"
	"slices"
)

// Fit is the same model on fewer rows. It is not compared with the report,
// which is about all of them.
type Fit struct {
	State    string   `json:"state"` // estimated, not_estimable or undetermined
	N        int      `json:"n"`
	Rank     int      `json:"rank"`
	Estimate *float64 `json:"estimate"`
	SE       *float64 `json:"se"`
	NoSE     string   `json:"no_se,omitempty"`
	// Lost are the terms that had a coefficient on the full sample only.
	Lost []string `json:"lost"`

	scale float64
}

// Refit leaves out some sample keys and keeps all settings.
func Refit(v *Verification, drop []string) (*Fit, error) {
	if !v.usable() {
		return nil, &Error{Code: "not_verified", Fields: []string{"run"}}
	}
	gone, err := v.frame.positions(drop)
	if err != nil {
		return nil, err
	}
	keep := v.frame.others(gone)
	if len(keep) == 0 {
		return nil, &Error{Code: "empty_sample", Fields: []string{"drop"}}
	}
	s, err := v.fit.regression.rows(keep).solve()
	if err != nil {
		return nil, err
	}
	out := &Fit{State: "not_estimable", N: len(keep), Rank: s.rank, Lost: []string{}}
	for _, i := range v.fit.order {
		if s.states[i] != Estimable {
			out.Lost = append(out.Lost, s.names[i])
		}
	}
	at := s.position(v.frame.Term)
	if at < 0 {
		return out, nil
	}
	if !s.signed(at) {
		out.State = Undetermined
		return out, nil
	}
	out.State = "estimated"
	b := s.estimate[at]
	out.Estimate, out.scale = &b, math.Abs(s.scale[at])
	var vcov [][]float64
	if vcov, out.NoSE = s.corrected(v.Correction); vcov != nil {
		se := s.deviation(vcov, at)
		out.SE = &se
	}
	return out, nil
}

// positions finds sample keys. Each has to be there, and once.
func (f *Frame) positions(keys []string) ([]int, error) {
	if len(keys) == 0 {
		return nil, &Error{Code: "unknown_key", Fields: []string{"drop"}}
	}
	out, seen := []int{}, map[int]bool{}
	for _, k := range keys {
		i, ok := slices.BinarySearch(f.model.keys, k)
		if !ok || seen[i] {
			return nil, &Error{Code: "unknown_key", Fields: []string{k}}
		}
		out, seen[i] = append(out, i), true
	}
	slices.Sort(out)
	return out, nil
}

func (f *Frame) others(gone []int) []int {
	out := []int{}
	for i := range f.model.keys {
		if _, found := slices.BinarySearch(gone, i); !found {
			out = append(out, i)
		}
	}
	return out
}

// Ways to measure the influence of a unit.
const (
	DeleteRefit = "delete_refit"
	DFBeta      = "dfbeta"
)

// GroupCheck is an archived run without some group.
type GroupCheck struct {
	Run           string
	BaseRunSHA256 string
	Removed       []string // sample keys
	Estimate      float64
}

// GroupChecks finds a verified group check of a run that left out an entity, or
// returns nil. It stands for the package that will keep them.
type GroupChecks interface {
	Without(run, entity string) (*GroupCheck, error)
}

// Influence is what the estimate does when one entity leaves the sample.
type Influence struct {
	State         string   `json:"state"`
	Alternative   string   `json:"alternative,omitempty"`
	Unit          string   `json:"unit"`
	Method        string   `json:"method"`
	Label         string   `json:"label"`
	Baseline      *float64 `json:"baseline"`
	NBefore       int      `json:"n_before"`
	NAfter        int      `json:"n_after"`
	EstimateAfter *float64 `json:"estimate_after"`
	Change        *float64 `json:"change"`
	Reason        string   `json:"reason,omitempty"` // why Change is absent beside an estimate
	Lost          []string `json:"lost"`
	Boundary      string   `json:"boundary"`
	Note          string   `json:"note"`
	// Cited is the run of a group check with the same base and the same keys.
	Cited string `json:"cited,omitempty"`
}

// tooLarge is the state of a calculation that was not begun because of its cost.
const tooLarge = "too_large"

// maxWork bounds the steps of an exact deletion: over all rows for each one that
// leaves, and then over the square of those that leave.
const maxWork = 1e9

func (s *solution) work(drop int) float64 {
	n, d := float64(len(s.keys)), float64(drop)
	return n*d*float64(1+s.rank+s.passes*len(s.effects)) + d*d*d
}

// Influence leaves out all rows of one entity. checks may be nil.
func (v *Verification) Influence(unit, method string, checks GroupChecks) (*Influence, error) {
	f := v.frame
	out := &Influence{State: v.State, Unit: unit, Method: method, Label: "本机重算，未另立运行", NBefore: f.N, Lost: []string{},
		Boundary: "只从模型样本中去掉该单位的全部行，设定不变；样本和名单没有重新构造",
		Note:     "这是估计值对样本的敏感度，不是该产品的因果贡献"}
	if v.State == Unsupported {
		out.Alternative, out.NAfter = v.Alternative, f.N
		return out, nil
	}
	if !v.usable() {
		return nil, &Error{Code: NotReproduced, Fields: []string{f.Run}}
	}
	if method != DeleteRefit && method != DFBeta {
		return nil, &Error{Code: "unknown_method", Fields: []string{method}}
	}
	keys := []string{}
	for i, p := range f.products {
		if p == unit {
			keys = append(keys, f.model.keys[i])
		}
	}
	if len(keys) == 0 {
		return nil, &Error{Code: "unknown_unit", Fields: []string{unit}}
	}
	if method == DFBeta && v.fit.work(len(keys)) > maxWork {
		out.State, out.Alternative, out.NAfter = tooLarge, DeleteRefit, f.N-len(keys)
		return out, nil
	}
	after, err := Refit(v, keys)
	if err != nil {
		return nil, err
	}
	out.State, out.Baseline, out.NAfter, out.Lost = after.State, v.Estimate, after.N, after.Lost
	if after.State == Undetermined {
		out.Reason = "去掉该单位后的估计值小于自身的计算误差，不能确定正负"
	}
	if after.Estimate == nil {
		return out, nil
	}
	out.EstimateAfter = after.Estimate
	if out.Change, err = v.change(keys, method); err != nil {
		return nil, err
	}
	if out.Change == nil {
		out.Reason = "去掉该单位前后的变化小到无法与舍入误差区分"
	}
	if checks != nil {
		if err = out.cite(checks, f, keys, after.scale); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// confirmed is how far the formula and the new fit may differ, as a part of the change.
const confirmed = 1e-8

// change is nil when it cannot be told from rounding. For DFBeta it is the exact
// formula for a linear model, and only if a new fit confirms it.
func (v *Verification) change(keys []string, method string) (*float64, error) {
	rows, err := v.frame.positions(keys)
	if err != nil {
		return nil, err
	}
	refit, noise, err := v.fit.change(v.frame.others(rows), v.frame.Term)
	limit := relative
	if method == DFBeta {
		limit = confirmed
	}
	if err != nil || !(noise <= limit*math.Abs(refit)) {
		return nil, err
	}
	if method != DFBeta {
		return &refit, nil
	}
	changes, err := v.fit.removed(rows)
	if err != nil {
		return nil, err
	}
	change := changes[v.fit.position(v.frame.Term)]
	if !(math.Abs(change-refit) <= confirmed*math.Abs(refit)) {
		return nil, &Error{Code: "dfbeta_disagrees", Fields: []string{shortest(change), shortest(refit)}}
	}
	return &change, nil
}

// cite names a group check only when it answers exactly the same question and
// came to the same number, in the size that the coefficient has there.
func (x *Influence) cite(checks GroupChecks, f *Frame, keys []string, unit float64) error {
	c, err := checks.Without(f.Run, x.Unit)
	if err != nil || c == nil {
		return err
	}
	removed := slices.Clone(c.Removed)
	slices.Sort(removed)
	if c.BaseRunSHA256 != f.RunSHA256 || !slices.Equal(removed, keys) {
		return nil
	}
	if !agree(reading{value: *x.EstimateAfter}, reading{value: c.Estimate}, *x.EstimateAfter, unit) {
		return &Error{Code: "group_check_differs", Fields: []string{c.Run, shortest(c.Estimate), shortest(*x.EstimateAfter)}}
	}
	x.Cited = c.Run
	x.Label += "；另有结果相同的群体检查运行"
	return nil
}
