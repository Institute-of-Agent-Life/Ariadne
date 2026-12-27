// Package studydecl reads what a study declares about its data and its model.
// Every package that uses such a file reads it here, so that no two of them can
// disagree on what it says.
package studydecl

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
)

type Inference struct {
	SEType  string  `json:"se_type"`
	Cluster *string `json:"cluster"`
}
type Settings struct {
	Outcome      string    `json:"outcome"`
	Terms        []string  `json:"terms"`
	FixedEffects []string  `json:"fixed_effects"`
	Weights      any       `json:"weights"`
	Sample       string    `json:"sample"`
	Inference    Inference `json:"inference"`
	Engine       string    `json:"engine"`
	Products     string    `json:"products"`
}
type Stage struct {
	Step  int `json:"step"`
	Stage int `json:"stage"`
}
type Engine struct {
	Probe   string   `json:"probe"`
	Argv    []string `json:"argv"`
	Version string   `json:"version"`
	Files   []string `json:"files"`
}
type ProductList struct {
	Column string `json:"column"`
	RankBy string `json:"rank_by"`
	Top    int    `json:"top"`
}
type Products struct {
	Table string                 `json:"table"`
	Key   string                 `json:"key"`
	Lists map[string]ProductList `json:"lists"`
}
type Lag struct {
	Source string `json:"source"`
	Value  string `json:"value"`
	Step   int    `json:"step"`
}
type Variable struct {
	Source string  `json:"source"`
	Column string  `json:"column"`
	Unit   string  `json:"unit"`
	Scale  float64 `json:"scale"`
	Lag    *Lag    `json:"lag"`
}
type Sample struct {
	Require []string `json:"require"`
}

// Patch is what one value of a flag sets, by the names of patched. Which of them a
// flag may set is for the reader that applies it.
type Patch map[string]json.RawMessage
type patched struct {
	Terms      []string  `json:"terms"`
	Sample     string    `json:"sample"`
	Inference  Inference `json:"inference"`
	Engine     string    `json:"engine"`
	Products   string    `json:"products"`
	Joint      string    `json:"joint"`
	Groupcheck string    `json:"groupcheck"`
}

// check reads the known fields by their types, so that no reader sees another
// setting than the next.
func (p Patch) check() error {
	raw, e := json.Marshal(p)
	if e != nil {
		return e
	}
	v, e := DecodeUnique(raw, &patched{})
	if e != nil {
		return e
	}
	return given(v)
}

// given refuses a null, which decodes as an empty value. Only the cluster can be none.
func given(v any) error {
	fields, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("$ 不能為 null")
	}
	known := reflect.TypeFor[patched]()
	for i := range known.NumField() {
		name := known.Field(i).Tag.Get("json")
		set, there := fields[name]
		if x, ok := set.(map[string]any); ok {
			set, there = x["se_type"]
			name += ".se_type"
		}
		list, _ := set.([]any)
		if there && set == nil || slices.Contains(list, nil) {
			return fmt.Errorf("$.%s 不能為 null", name)
		}
	}
	return nil
}

// Field is the one setting that a flag changes, whatever model.json says.
func Field(flag string) string {
	switch flag {
	case "--spec":
		return "terms"
	case "--sample":
		return "sample"
	case "--engine":
		return "engine"
	case "--vcov":
		return "inference"
	case "--products":
		return "products"
	case "--joint":
		return "joint"
	case "--groupcheck":
		return "groupcheck"
	}
	return ""
}

// Selects tells whether a flag asks for one more part of the report by its name. It
// changes no setting, so it needs no lever and cannot be one.
func Selects(flag string) bool {
	field := Field(flag)
	return field == "joint" || field == "groupcheck"
}

// ModelDecl is model.json.
type ModelDecl struct {
	Schema    string                      `json:"schema"`
	Output    string                      `json:"output"`
	Stage     Stage                       `json:"stage"`
	Base      Settings                    `json:"base"`
	Flags     map[string]map[string]Patch `json:"flags"`
	Engines   map[string]Engine           `json:"engines"`
	Products  Products                    `json:"products"`
	Variables map[string]Variable         `json:"variables"`
	Samples   map[string]Sample           `json:"samples"`
}

// Apply puts what a value of a flag sets into s. The patch of a flag has nothing but
// the one setting of that flag. The result is the place that does not fit, or "".
func (d ModelDecl) Apply(s *Settings, flag, value string) string {
	field, patch := Field(flag), d.Flags[flag][value]
	path := "flags." + flag + "." + value
	if field == "" || value == "" {
		return path
	}
	for _, key := range slices.Sorted(maps.Keys(patch)) {
		if key != field {
			return path + "." + key
		}
	}
	path += "." + field
	raw := patch[field]
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return path
	}
	var name string
	var dst any
	switch field {
	case "terms":
		s.Terms = nil // the slice can be that of the base
		dst = &s.Terms
	case "sample":
		dst = &s.Sample
	case "inference":
		s.Inference = Inference{}
		dst = &s.Inference
	case "engine":
		dst = &s.Engine
	case "products":
		dst = &s.Products
	case "joint", "groupcheck":
		dst = &name
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil || dst == &name && name != value || field == "joint" && name != "sample" && name != "spec" {
		return path
	}
	return ""
}

// ValidWeight accepts none, or a variable that is declared.
func (d ModelDecl) ValidWeight(value any) bool {
	if value == nil {
		return true
	}
	name, ok := value.(string)
	_, declared := d.Variables[name]
	return ok && name != "" && declared
}

// AuditDecl is audit.json.
type AuditDecl struct {
	Schema string `json:"schema"`
	Time   struct {
		Column string   `json:"column"`
		Format string   `json:"format"`
		Range  []string `json:"range"`
	} `json:"time"`
	Candidates Candidates `json:"candidates"`
	Sources    []Source   `json:"sources"`
	Frame      struct {
		File string `json:"file"`
		Key  string `json:"key"`
	} `json:"frame"`
}
type Candidates struct {
	Table  string `json:"table"`
	Key    string `json:"key"`
	Entity string `json:"entity"`
	Time   string `json:"time"`
}
type Source struct {
	ID     string   `json:"id"`
	Table  string   `json:"table"`
	Key    []string `json:"key"`
	Values []string `json:"values"`
	Label  struct {
		Product string `json:"product"`
		Month   string `json:"month"`
	} `json:"label"`
	From *Origin `json:"from"`
}

// Origin names the exports that a table was put together from.
type Origin struct {
	By     string            `json:"by"`
	Files  map[string]string `json:"files"`
	Key    []string          `json:"key"`
	Values []string          `json:"values"`
}

// Fault is the place of the first option that is not a value for the setting of its flag.
// Even an unused one is part of the declaration.
func (d ModelDecl) Fault() string {
	for _, flag := range slices.Sorted(maps.Keys(d.Flags)) {
		if Field(flag) == "" || len(d.Flags[flag]) == 0 {
			return "flags." + flag
		}
		for _, value := range slices.Sorted(maps.Keys(d.Flags[flag])) {
			s := d.Base
			if at := d.Apply(&s, flag, value); at != "" {
				return at
			}
		}
	}
	return ""
}

// Confused names two engines that one probe or one command stands for.
func (d ModelDecl) Confused() []string {
	names := slices.Sorted(maps.Keys(d.Engines))
	for i, name := range names {
		for _, other := range names[:i] {
			a, b := d.Engines[name], d.Engines[other]
			if a.Probe == b.Probe {
				return []string{"engines." + name + ".probe", "engines." + other + ".probe"}
			}
			if slices.Equal(a.Argv, b.Argv) {
				return []string{"engines." + name + ".argv", "engines." + other + ".argv"}
			}
		}
	}
	return nil
}

// Model reads model.json. What it leaves out never looks like something that it
// says: a stage is not valid, and only an explicit null means unweighted.
func Model(raw []byte) (d ModelDecl, _ error) {
	d.Stage = Stage{-1, -1}
	d.Base.Weights = ""
	_, e := DecodeUnique(raw, &d)
	if e = typed(e, d.Schema, "ariadne.model-decl/v1"); e != nil {
		return d, e
	}
	for _, flag := range slices.Sorted(maps.Keys(d.Flags)) {
		for _, value := range slices.Sorted(maps.Keys(d.Flags[flag])) {
			if e = d.Flags[flag][value].check(); e != nil {
				return d, fmt.Errorf("$.flags.%s.%s: %w", flag, value, e)
			}
		}
	}
	return d, nil
}

// Audit reads audit.json.
func Audit(raw []byte) (d AuditDecl, _ error) {
	_, e := DecodeUnique(raw, &d)
	return d, typed(e, d.Schema, "ariadne.audit/v1")
}

func typed(e error, schema, want string) error {
	if e == nil && schema != want {
		e = fmt.Errorf("$.schema 应为 %s", want)
	}
	return e
}
