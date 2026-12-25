// Package groupcheck shows what a result rests on: which products and groups turn
// it around when they are left out, what became of a group of products in new data,
// which months around an event can be compared, and where every specification stands.
//
// Whatever carries an estimate has to be recorded as seen before anybody shows it.
// The caller does that; nothing here does.
package groupcheck

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Refusal says why something is not accepted. Fields name the places.
type Refusal struct {
	Code   string   `json:"code"`
	Fields []string `json:"fields"`
	Text   string   `json:"text"`
}

func (e *Refusal) Error() string { return e.Text + "：" + strings.Join(e.Fields, "、") }

func mismatch(field string) error {
	return &Refusal{"group_check_mismatch", []string{field}, "群体检查的输出与本次运行不符"}
}

// How a model without some products came out.
const (
	Estimated    = "estimated"
	NotEstimated = "not_estimated"
	NotEstimable = "not_estimable" // only for the variation: there is none
	Failed       = "failed"
)

// Refit is the model once more with other data. Only an estimated one has numbers.
type Refit struct {
	Status       string     `json:"status"`
	Reason       string     `json:"reason,omitempty"`
	Estimate     *float64   `json:"estimate,omitempty"`
	SE           *float64   `json:"se,omitempty"`
	CI           []*float64 `json:"ci,omitempty"`
	N            *int       `json:"n,omitempty"`
	Diff         *float64   `json:"diff,omitempty"`
	SampleSHA256 string     `json:"sample_sha256,omitempty"`
}

// Cleaned keeps the product and gives its records another value of the lever.
type Cleaned struct {
	Refit
	Keys         string `json:"keys,omitempty"`
	UnitsChanged *int   `json:"units_changed,omitempty"`
}

type Joint struct {
	Refit
	estmodel.Group
	Members       []string `json:"members"`
	MembersAbsent []string `json:"members_absent"`
}

type Skipped struct {
	ID       string   `json:"id"`
	Products []string `json:"products"`
	Reason   string   `json:"reason"`
}

type Part struct {
	Sum   *float64 `json:"sum"`
	Share *float64 `json:"share"`
	N     *int     `json:"n"`
}

type Variation struct {
	Method      string          `json:"method"`
	Status      string          `json:"status"`
	Denominator *float64        `json:"denominator"`
	Products    map[string]Part `json:"products"`
}

type CleanSwap struct {
	estmodel.Swap
	Status   string             `json:"status"`
	Reason   string             `json:"reason,omitempty"`
	Products map[string]Cleaned `json:"products"`
}

type Base struct {
	Estimate     *float64   `json:"estimate"`
	SE           *float64   `json:"se"`
	CI           []*float64 `json:"ci"`
	N            int        `json:"n"`
	SampleSHA256 string     `json:"sample_sha256"`
}

// Report is what the script of the study writes.
type Report struct {
	Schema             string           `json:"schema"`
	Name               string           `json:"name"`
	DefinitionSHA256   string           `json:"definition_sha256"`
	Term               string           `json:"term"`
	Level              *float64         `json:"level"`
	Base               Base             `json:"base"`
	EffectiveVariation Variation        `json:"effective_variation"`
	LeaveOneOut        map[string]Refit `json:"leave_one_out"`
	CleanSwap          *CleanSwap       `json:"clean_swap"`
	Joint              []Joint          `json:"joint"`
	NotRun             []Skipped        `json:"not_run"`
}

const output = "out/groupcheck.json"

// parse reads the report. A number that no computer number can hold is named.
func parse(raw []byte) (*Report, error) {
	var r Report
	_, err := contrast.DecodeUnique(raw, &r)
	if wrong := (*json.UnmarshalTypeError)(nil); errors.As(err, &wrong) && wrong.Field != "" {
		return nil, mismatch(wrong.Field)
	}
	if err != nil || fs.Decode(raw, &r) != nil {
		return nil, &Refusal{"group_check_mismatch", []string{output}, "群体检查的输出格式不对，可能有多余的字段、NaN 或 Infinity"}
	}
	return &r, nil
}

// near leaves room for the rounding of numbers as large as size.
func near(a, b float64, size ...float64) bool {
	most := max(math.Abs(a), math.Abs(b))
	for _, x := range size {
		most = max(most, math.Abs(x))
	}
	return math.Abs(a-b) <= max(1e-12, 1e-9*most)
}

func interval(ci []*float64, estimate float64) bool {
	return len(ci) == 2 && ci[0] != nil && ci[1] != nil && *ci[0] <= estimate && estimate <= *ci[1]
}

// valid returns the field that is wrong. n and sha256 describe the sample that the
// refit has to have.
func (r Refit) valid(base Base, n int, sha256 string) string {
	if r.Status != Estimated {
		switch {
		case r.Status != NotEstimated && r.Status != Failed:
			return ".status"
		case strings.TrimSpace(r.Reason) == "":
			return ".reason"
		case r.Estimate != nil:
			return ".estimate"
		case r.SE != nil:
			return ".se"
		case r.CI != nil:
			return ".ci"
		case r.N != nil:
			return ".n"
		case r.Diff != nil:
			return ".diff"
		case r.SampleSHA256 != "":
			return ".sample_sha256"
		}
		return ""
	}
	switch {
	case r.Reason != "":
		return ".reason"
	case r.Estimate == nil:
		return ".estimate"
	case r.SE == nil || !(*r.SE > 0):
		return ".se"
	case !interval(r.CI, *r.Estimate):
		return ".ci"
	case r.N == nil || *r.N != n:
		return ".n"
	case r.Diff == nil || !near(*r.Diff, *r.Estimate-*base.Estimate, *r.Estimate, *base.Estimate):
		return ".diff"
	case r.SampleSHA256 != sha256:
		return ".sample_sha256"
	}
	return ""
}

// flips says whether the refit has another sign, or another answer to whether zero
// is inside the interval.
func (r Refit) flips(base Base) bool {
	sign := func(x float64) int {
		switch {
		case x > 0:
			return 1
		case x < 0:
			return -1
		}
		return 0
	}
	zero := func(ci []*float64) bool { return *ci[0] <= 0 && 0 <= *ci[1] }
	return r.Status == Estimated && (sign(*r.Estimate) != sign(*base.Estimate) || zero(r.CI) != zero(base.CI))
}

// digest is the identity of a sample.
func digest(keys []string) string {
	keys = slices.Clone(keys)
	slices.Sort(keys)
	return fs.Hash([]byte(strings.Join(keys, "\n")))
}
