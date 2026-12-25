package night

import (
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// Evidence reads outputs that were verified as the unit names them. An error,
// or no value, means that the field cannot be used. ErrAway means that it cannot
// be reached now, and then no class is given.
type Evidence interface {
	Field(Unit, Field) (json.RawMessage, error)
	// File is the digest of an output file of the unit.
	File(u Unit, path string) (string, error)
}

var ErrAway = errors.New("运行的输出暂时无法读取")

// reader gives only fields of files that can be verified, and notes whether
// anything was out of reach.
type reader struct {
	Evidence
	away  bool
	files map[string]string
}

func newReader(ev Evidence) *reader { return &reader{Evidence: ev, files: map[string]string{}} }

// verified returns the digest of a file of a unit, or nothing when it cannot be
// verified.
func (r *reader) verified(u Unit, path string) (string, error) {
	key := u.Key() + "|" + path
	digest, known := r.files[key]
	if !known {
		var e error
		digest, e = r.Evidence.File(u, path)
		r.away = r.away || errors.Is(e, ErrAway)
		if e != nil || !sha.MatchString(digest) {
			digest = ""
		}
		r.files[key] = digest
	}
	if digest == "" {
		return "", errFile
	}
	return digest, nil
}

var errFile = errors.New("night: a file cannot be verified")

func (r *reader) Field(u Unit, f Field) (json.RawMessage, error) {
	if _, e := r.verified(u, f.Path); e != nil {
		return nil, e
	}
	v, e := r.Evidence.Field(u, f)
	r.away = r.away || errors.Is(e, ErrAway)
	return v, e
}

var operators = map[string]bool{
	"<": true, "<=": true, ">": true, ">=": true, "=": true, "!=": true, "sign_differs": true, "ci_excludes_zero": true,
}

const (
	True        = "true"
	False       = "false"
	Undecidable = "undecidable"

	Enough       = "ok"
	Insufficient = "insufficient"
)

// Judgment is what the core found for one unit that was read. Checks holds
// true, false or undecidable for each check of the item.
type Judgment struct {
	Unit      Unit              `json:"unit"`
	Checks    map[string]string `json:"checks"`
	Precision string            `json:"precision"`
}

func (j Judgment) hit() bool {
	for _, v := range j.Checks {
		if v == True {
			return true
		}
	}
	return false
}

// compares tells whether a check reads its baseline.
func (c Check) compares() bool { return c.Op != "ci_excludes_zero" }

// files lists every file of a unit that the item reads: for its checks, for its
// precision, and where other units are compared with it.
func (i Item) files(u Unit) []string {
	var out []string
	for _, c := range i.Checks {
		out = append(out, c.Field.Path)
		if c.compares() && c.Baseline.unit().Key() == u.Key() {
			out = append(out, c.Baseline.Path)
		}
	}
	if i.Precision != nil {
		out = append(out, i.Precision.Field.Path)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// whole tells whether all that the item reads of a unit can be verified.
func (r *reader) whole(i Item, u Unit) bool {
	ok := true
	for _, path := range i.files(u) {
		_, e := r.verified(u, path)
		ok = ok && e == nil
	}
	return ok
}

// judge evaluates every check of an item on one unit. A unit of which one file
// cannot be verified supports nothing, and nothing can be compared with it.
func judge(i Item, u Unit, ev *reader) Judgment {
	j := Judgment{Unit: u, Checks: map[string]string{}, Precision: Enough}
	whole := ev.whole(i, u)
	for _, c := range i.Checks {
		if j.Checks[c.ID] = Undecidable; whole && (!c.compares() || ev.whole(i, c.Baseline.unit())) {
			j.Checks[c.ID] = evaluate(c, u, ev)
		}
	}
	if q := i.Precision; q != nil {
		x, ok := number(ev, u, q.Field)
		bound, valid := parseNumber(q.Threshold)
		switch {
		case !ok || !valid:
			j.Precision = Undecidable
		case q.Direction == "at_most" && x.Cmp(bound) > 0 || q.Direction == "at_least" && x.Cmp(bound) < 0:
			j.Precision = Insufficient
		}
	}
	return j
}

var tolerance = big.NewRat(1, 1_000_000_000)

func evaluate(c Check, u Unit, ev Evidence) string {
	if !c.compares() {
		low, high, ok := interval(ev, u, c.Field)
		if !ok {
			return Undecidable
		}
		return verdict(low.Sign() > 0 || high.Sign() < 0)
	}
	a, ok := number(ev, u, c.Field)
	b, known := number(ev, c.Baseline.unit(), c.Baseline.field())
	if !ok || !known {
		return Undecidable
	}
	order := a.Cmp(b)
	switch c.Op {
	case "<":
		return verdict(order < 0)
	case "<=":
		return verdict(order <= 0)
	case ">":
		return verdict(order > 0)
	case ">=":
		return verdict(order >= 0)
	case "sign_differs":
		return verdict(a.Sign() != b.Sign())
	case "=", "!=":
		apart := new(big.Rat).Sub(a, b)
		return verdict((apart.Abs(apart).Cmp(tolerance) <= 0) == (c.Op == "="))
	}
	return Undecidable
}

func verdict(v bool) string { return strconv.FormatBool(v) }

func number(ev Evidence, u Unit, f Field) (*big.Rat, bool) {
	raw, e := ev.Field(u, f)
	if e != nil {
		return nil, false
	}
	return parseNumber(string(raw))
}

func interval(ev Evidence, u Unit, f Field) (low, high *big.Rat, ok bool) {
	raw, e := ev.Field(u, f)
	var ends []json.RawMessage
	if e != nil || json.Unmarshal(raw, &ends) != nil || len(ends) != 2 {
		return nil, nil, false
	}
	low, ok1 := parseNumber(string(ends[0]))
	high, ok2 := parseNumber(string(ends[1]))
	return low, high, ok1 && ok2 && low.Cmp(high) <= 0
}

// parseNumber reads a JSON number exactly. The bounds keep an absurd exponent
// from filling the memory.
func parseNumber(s string) (*big.Rat, bool) {
	s = strings.TrimSpace(s)
	var n json.Number
	if len(s) > 400 || json.Unmarshal([]byte(s), &n) != nil || n == "" {
		return nil, false
	}
	if _, exponent, ok := strings.Cut(strings.ToLower(s), "e"); ok {
		if x, e := strconv.Atoi(exponent); e != nil || x < -400 || x > 400 {
			return nil, false
		}
	}
	return new(big.Rat).SetString(s)
}

// Ground refuses a plan whose fields name nothing. Every comparison value must
// be a number, and every other field must exist in at least one formal run of
// the scope. A field that only some units lack is undecidable there later. ErrAway
// says that nobody can tell now.
func Ground(p Plan, evidence Evidence) error {
	ev := newReader(evidence)
	e := ground(p, ev)
	if e != nil && ev.away {
		return ErrAway
	}
	return e
}

func ground(p Plan, ev Evidence) error {
	for _, i := range p.Items {
		runs := slices.DeleteFunc(slices.Clone(i.Scope.Units), func(u Unit) bool { return u.Kind != "run" })
		found := func(f Field, pair bool) bool {
			return len(runs) == 0 || slices.ContainsFunc(runs, func(u Unit) bool {
				if pair {
					_, _, ok := interval(ev, u, f)
					return ok
				}
				_, ok := number(ev, u, f)
				return ok
			})
		}
		for _, c := range i.Checks {
			if _, ok := number(ev, c.Baseline.unit(), c.Baseline.field()); !ok {
				return refuse("项目 %s 的命题 %s：比较对象里没有这个数值", i.ID, c.ID)
			}
			if !found(c.Field, c.Op == "ci_excludes_zero") {
				return refuse("项目 %s 的命题 %s：范围内的运行都没有这个字段", i.ID, c.ID)
			}
		}
		if i.Precision != nil && !found(i.Precision.Field, false) {
			return refuse("项目 %s：范围内的运行都没有精度字段", i.ID)
		}
	}
	return nil
}
