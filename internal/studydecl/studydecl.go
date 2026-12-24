// Package studydecl reads what a study declares about its data and its model.
// Every package that uses such a file reads it here, so that no two of them can
// disagree on what it says.
package studydecl

import (
	"encoding/json"
	"fmt"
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
type Patch map[string]json.RawMessage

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
	}
	return ""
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

// Model reads model.json. What it leaves out never looks like something that it
// says: a stage is not valid, and only an explicit null means unweighted.
func Model(raw []byte) (d ModelDecl, _ error) {
	d.Stage = Stage{-1, -1}
	d.Base.Weights = ""
	_, e := DecodeUnique(raw, &d)
	return d, typed(e, d.Schema, "ariadne.model-decl/v1")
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
