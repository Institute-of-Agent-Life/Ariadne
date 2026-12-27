// Package estmodel checks archived model reports against their commands and P01 readings.
package estmodel

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/studydecl"
)

type Error struct {
	Code   string   `json:"code"`
	Fields []string `json:"fields"`
}

func (e *Error) Error() string        { return e.Code + " " + strings.Join(e.Fields, ", ") }
func mismatch(fields ...string) error { return &Error{"model_mismatch", fields} }

// What a study declares about its model is read in one place for every package.
type (
	Inference   = studydecl.Inference
	Settings    = studydecl.Settings
	Stage       = studydecl.Stage
	Engine      = studydecl.Engine
	ProductList = studydecl.ProductList
	Products    = studydecl.Products
	Lag         = studydecl.Lag
	Variable    = studydecl.Variable
	Sample      = studydecl.Sample
	Patch       = studydecl.Patch
	Declaration = studydecl.ModelDecl
)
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
	GroupCheck  *GroupCheck       `json:"-"` // the one that the command names
}
