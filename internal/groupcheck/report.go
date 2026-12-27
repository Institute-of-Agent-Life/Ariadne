// Package groupcheck shows what a result rests on: which products and groups turn
// it around when they are left out, what became of a group of products in new data,
// which months around an event can be compared, and where every specification stands.
//
// Whatever carries an estimate has to be recorded as seen before anybody shows it.
// The caller does that; nothing here does.
package groupcheck

import (
	"cmp"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"slices"
	"strconv"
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

// Report is what the script of the study writes. Of a parsed one every member is
// set that cannot be left out, but for a share and the whole cleaning.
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

// parse reads the report. A number that no computer number can hold is named, and so
// is a member that decoding would hide: one that is left out, or null, or a number so
// small that it became zero.
func parse(raw []byte) (*Report, error) {
	var r Report
	tree, err := contrast.DecodeUnique(raw, &r)
	if wrong := (*json.UnmarshalTypeError)(nil); errors.As(err, &wrong) && wrong.Field != "" {
		return nil, mismatch(wrong.Field)
	}
	if err != nil || fs.Decode(raw, &r) != nil {
		return nil, &Refusal{"group_check_mismatch", []string{output}, "群体检查的输出格式不对，可能有多余的字段、NaN 或 Infinity"}
	}
	if at := unsaid(tree, reflect.TypeFor[Report]()); at != "" {
		return nil, mismatch(at[1:])
	}
	return &r, nil
}

// unsaid finds the first member that is neither there nor may be left out, or that
// is there and says nothing. Only a share and the whole cleaning can be null, and
// what can be left out is not written as null or as an empty text either. A number
// that became zero does not say what was written.
func unsaid(x any, t reflect.Type) string {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch {
	case t.Kind() == reflect.Struct:
		members, _ := x.(map[string]any)
		for _, f := range reflect.VisibleFields(t) {
			name, option, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "" {
				continue // embedded, and its fields are listed as well
			}
			value, ok := members[name]
			switch {
			case !ok && option == "", ok && option != "" && (value == nil || value == ""), ok && value == nil && name != "share" && name != "clean_swap", vanished(value):
				return "." + name
			case value != nil:
				at := unsaid(value, f.Type)
				if at != "" && !(name == "products" && f.Type.Kind() == reflect.Map) { // as in every other refusal
					at = "." + name + at
				}
				if at != "" {
					return at
				}
			}
		}
	case t.Kind() == reflect.Map:
		members, _ := x.(map[string]any)
		for _, name := range sorted(members) {
			if at := unsaid(members[name], t.Elem()); at != "" {
				return "." + name + at
			}
		}
	case t.Kind() == reflect.Slice:
		list, _ := x.([]any)
		for i, value := range list {
			if at := unsaid(value, t.Elem()); at != "" {
				name := strconv.Itoa(i)
				if group, _ := value.(map[string]any); group != nil {
					if id, _ := group["id"].(string); id != "" {
						name = id
					}
				}
				return "." + name + at
			}
		}
	}
	return ""
}

// vanished says whether a number, or one of a list, is only zero because no computer
// number is that small.
func vanished(x any) bool {
	switch x := x.(type) {
	case []any:
		return slices.ContainsFunc(x, vanished)
	case json.Number:
		n, err := x.Float64()
		return err == nil && shrunk(x.String(), n)
	}
	return false
}

// shrunk says whether n is zero although the text that it was read from is not. A
// table can hold a hexadecimal number too.
func shrunk(text string, n float64) bool {
	digits, exponent := strings.ToLower(text), "e"
	if strings.Contains(digits, "x") {
		exponent = "p"
	}
	digits, _, _ = strings.Cut(digits, exponent)
	return n == 0 && strings.ContainsAny(digits, "123456789abcdef")
}

func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }

// within compares two results by the size of the numbers that they were computed
// from. A sum or a ratio that overflowed is equal to nothing.
func within(a, b, size, tolerance float64) bool {
	return finite(a) && finite(b) && finite(size) && math.Abs(a-b) <= tolerance*size
}

// near is for a share and for a total. However small the numbers are, only their
// rounding is left out of account, and zero is near nothing but zero.
func near(a, b float64) bool { return within(a, b, max(math.Abs(a), math.Abs(b)), 1e-9) }

// rounding is what is left between a difference and the two estimates that it comes
// from. It is none if they are written in full, and some 1e-15 of the larger if they
// are cut to 15 digits.
const rounding = 1e-12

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
		case blank(r.Reason):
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
	case n == 0:
		return ".status" // nothing is left to estimate from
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
	case r.Diff == nil || !within(*r.Diff, *r.Estimate-*base.Estimate, max(math.Abs(*r.Estimate), math.Abs(*base.Estimate)), rounding):
		return ".diff"
	case r.SampleSHA256 != sha256:
		return ".sample_sha256"
	}
	return ""
}

// refit is the base as the result of leaving nobody out.
func (b Base) refit() Refit {
	return Refit{Status: Estimated, Estimate: b.Estimate, SE: b.SE, CI: b.CI, N: &b.N, SampleSHA256: b.SampleSHA256}
}

// repeats returns the field in which two results for the same data differ.
func (r Refit) repeats(x Refit) string {
	if r.Status != Estimated {
		return ""
	}
	size := math.Abs(*x.Estimate) + *x.SE
	same := func(a, b *float64) bool { return within(*a, *b, size, 1e-9) }
	switch {
	case !same(r.Estimate, x.Estimate):
		return ".estimate"
	case !same(r.SE, x.SE):
		return ".se"
	case !same(r.CI[0], x.CI[0]) || !same(r.CI[1], x.CI[1]):
		return ".ci"
	}
	return ""
}

// answer is all that a flip is judged by: the sign of the estimate, and whether zero
// is inside the interval.
func answer(estimate *float64, ci []*float64) (sign int, zero bool) {
	return cmp.Compare(*estimate, 0), *ci[0] <= 0 && 0 <= *ci[1]
}

// flips says whether the refit gives another answer than the base.
func (r Refit) flips(base Base) bool {
	if r.Status != Estimated {
		return false
	}
	sign, zero := answer(r.Estimate, r.CI)
	was, had := answer(base.Estimate, base.CI)
	return sign != was || zero != had
}

// digest is the identity of a sample.
func digest(keys []string) string {
	keys = slices.Clone(keys)
	slices.Sort(keys)
	return fs.Hash([]byte(strings.Join(keys, "\n")))
}
