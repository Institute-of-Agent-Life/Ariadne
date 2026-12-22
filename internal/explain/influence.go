package explain

import (
	"math"
	"slices"
)

// Fit is the same model on fewer rows. It is not compared with the report,
// which is about all of them.
type Fit struct {
	State    string   `json:"state"` // estimated or not_estimable
	N        int      `json:"n"`
	Rank     int      `json:"rank"`
	Estimate *float64 `json:"estimate"`
	SE       *float64 `json:"se"`
	NoSE     string   `json:"no_se,omitempty"`
	// Lost are the terms that had a coefficient on the full sample only.
	Lost []string `json:"lost"`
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
	keep := []int{}
	for i := range v.frame.model.keys {
		if _, out := slices.BinarySearch(gone, i); !out {
			keep = append(keep, i)
		}
	}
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
	out.State = "estimated"
	b := s.estimate[at]
	out.Estimate = &b
	if vcov := s.corrected(v.Correction); vcov != nil {
		se := math.Sqrt(vcov[at][at])
		out.SE = &se
	} else if out.NoSE = s.noSE; out.NoSE == "" {
		out.NoSE = "no_residual_df"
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
	Lost          []string `json:"lost"`
	Boundary      string   `json:"boundary"`
	Note          string   `json:"note"`
	// Cited is the run of a group check with the same base and the same keys.
	Cited string `json:"cited,omitempty"`
}

// maxBlock bounds the numbers that an exact deletion holds or passes over.
const maxBlock = 100_000_000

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
	after, err := Refit(v, keys)
	if err != nil {
		return nil, err
	}
	out.State, out.Baseline, out.NAfter, out.Lost = after.State, v.Estimate, after.N, after.Lost
	if after.Estimate == nil {
		return out, nil
	}
	change := *after.Estimate - *v.Estimate
	if method == DFBeta {
		if change, err = v.dfbeta(keys, change); err != nil {
			return nil, err
		}
	}
	out.EstimateAfter, out.Change = after.Estimate, &change
	if checks != nil {
		if err = out.cite(checks, f, keys); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// dfbeta gives the exact change of a linear model without fitting it again, and
// only if a new fit confirms it. A change near zero is compared in the size of
// the coefficient, below which neither way has digits.
func (v *Verification) dfbeta(keys []string, refit float64) (float64, error) {
	rows, err := v.frame.positions(keys)
	if err != nil {
		return 0, err
	}
	if len(rows) > maxBlock/v.frame.N {
		return 0, &Error{Code: "too_large", Fields: []string{DFBeta}}
	}
	changes, err := v.fit.removed(rows)
	if err != nil {
		return 0, err
	}
	at := v.fit.position(v.frame.Term)
	change := changes[at]
	if !(math.Abs(change-refit) <= 1e-8*math.Abs(refit)+1e-12*math.Abs(v.fit.scale[at])) {
		return 0, &Error{Code: "dfbeta_disagrees", Fields: []string{shortest(change), shortest(refit)}}
	}
	return change, nil
}

// cite names a group check only when it answers exactly the same question and
// came to the same number.
func (x *Influence) cite(checks GroupChecks, f *Frame, keys []string) error {
	c, err := checks.Without(f.Run, x.Unit)
	if err != nil || c == nil {
		return err
	}
	removed := slices.Clone(c.Removed)
	slices.Sort(removed)
	if c.BaseRunSHA256 != f.RunSHA256 || !slices.Equal(removed, keys) {
		return nil
	}
	if !agree(reading{value: *x.EstimateAfter}, reading{value: c.Estimate}, *x.EstimateAfter, 1) {
		return &Error{Code: "group_check_differs", Fields: []string{c.Run, shortest(c.Estimate), shortest(*x.EstimateAfter)}}
	}
	x.Cited = c.Run
	x.Label += "；另有结果相同的群体检查运行"
	return nil
}
