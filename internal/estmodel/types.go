// Package estmodel checks archived model reports against their commands and P01 readings.
package estmodel

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

type Error struct {
	Code   string   `json:"code"`
	Fields []string `json:"fields"`
}

func (e *Error) Error() string        { return e.Code + " " + strings.Join(e.Fields, ", ") }
func mismatch(fields ...string) error { return &Error{"model_mismatch", fields} }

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
type Declaration struct {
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
type Formula struct {
	Outcome      string   `json:"outcome"`
	Terms        []string `json:"terms"`
	FixedEffects []string `json:"fixed_effects"`
}
type EngineReport struct {
	Name      string         `json:"name"`
	Version   string         `json:"version"`
	Algorithm string         `json:"algorithm"`
	Precision string         `json:"precision"`
	Missing   string         `json:"missing"`
	Defaults  map[string]any `json:"defaults"`
}

// Freedom is the degrees of freedom as a report writes them: a number, or the
// word "normal" for a test that uses the normal distribution.
type Freedom string

const Normal Freedom = "normal"

var errFreedom = errors.New("degrees of freedom have to be a number or normal")

// UnmarshalJSON goes by the value and its type, not by how it is written. A
// number in quotes is no number.
func (f *Freedom) UnmarshalJSON(b []byte) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return err
	}
	switch v := v.(type) {
	case json.Number:
		*f = Freedom(v)
		return nil
	case string:
		if v == string(Normal) {
			*f = Normal
			return nil
		}
	}
	return errFreedom
}

func (f Freedom) MarshalJSON() ([]byte, error) {
	if f == Normal {
		return []byte(`"normal"`), nil
	}
	return json.Marshal(json.Number(f))
}

type Statistics struct {
	Inference
	Groups     *int          `json:"groups"`
	DF         Freedom       `json:"df"`
	Level      json.Number   `json:"level"`
	Estimate   json.Number   `json:"estimate"`
	SE         json.Number   `json:"se"`
	CI         []json.Number `json:"ci"`
	Conditions []string      `json:"conditions"`
}
type JointCell struct {
	Settings Settings    `json:"settings"`
	Estimate json.Number `json:"estimate"`
	SE       json.Number `json:"se"`
	N        int         `json:"n"`
}
type Method struct {
	Type    string `json:"type"`
	Cluster string `json:"cluster"`
	Reps    int    `json:"reps"`
	Seed    *int64 `json:"seed"`
}
type Joint struct {
	Kind   string        `json:"kind"`
	Cells  []JointCell   `json:"cells"`
	Delta  json.Number   `json:"delta"`
	CI     []json.Number `json:"ci"`
	Level  json.Number   `json:"level"`
	Method Method        `json:"method"`
}
type Report struct {
	Schema    string       `json:"schema"`
	Term      string       `json:"term"`
	Engine    EngineReport `json:"engine"`
	Formula   Formula      `json:"formula"`
	Weights   any          `json:"weights"`
	Sample    string       `json:"sample"`
	Products  string       `json:"products"`
	N         int          `json:"n"`
	Inference Statistics   `json:"inference"`
	Joint     *Joint       `json:"joint,omitempty"`
}
type Model struct {
	Run         string            `json:"run"`
	RunSHA256   string            `json:"run_sha256"`
	ModelSHA256 string            `json:"model_sha256"`
	Expected    Settings          `json:"expected"`
	Report      Report            `json:"report"`
	Keys        []string          `json:"-"`
	Declaration Declaration       `json:"-"`
	Flags       map[string]string `json:"-"`
	FixedArgs   []string          `json:"-"`
}
