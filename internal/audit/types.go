// Package audit reconstructs samples from verified inputs, independently of model output.
package audit

import (
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

type Kind string

const (
	Source Kind = "source"
	Sample Kind = "sample"
	List   Kind = "list"
	Frame  Kind = "frame"
)

type Status string

const (
	OK       Status = "ok"
	Mismatch Status = "mismatch"
	Error    Status = "error"
)

type Item struct {
	Key      string `json:"key"`
	Product  string `json:"product"`
	Month    string `json:"month"`
	File     string `json:"file"`
	Row      int    `json:"row"`
	Variable string `json:"variable,omitempty"`
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
	Reason   string `json:"reason"`
}
type Check struct {
	ID     string         `json:"id"`
	Kind   Kind           `json:"kind"`
	Status Status         `json:"status"`
	Items  []Item         `json:"items"`
	Counts map[string]int `json:"counts"`
}

func (c *Check) add(status Status, item Item) {
	if c.Status != Error {
		c.Status = status
	}
	c.Items = append(c.Items, item)
	c.Counts[item.Reason]++
}

type Exclusion struct {
	Key     string   `json:"key"`
	Product string   `json:"product"`
	Month   string   `json:"month"`
	Reason  string   `json:"reason"`
	Missing []string `json:"missing"`
}
type Result struct {
	Schema              string                    `json:"schema"`
	Run                 string                    `json:"run"`
	RunSHA256           string                    `json:"run_sha256"`
	Expected            estmodel.Settings         `json:"expected"`
	Checks              []Check                   `json:"checks"`
	Excluded            []Exclusion               `json:"excluded"`
	UnrecognizedColumns []string                  `json:"unrecognized_columns,omitempty"`
	Entity              string                    `json:"-"`
	FixedGroups         map[string]map[string]int `json:"-"`
	Keys                []string                  `json:"-"`
	FrameFile, FrameKey string                    `json:"-"`
	Period              []string                  `json:"-"` // first and last month that the run declares
	Unused              []string                  `json:"-"` // only from RunData
	data                *panel
}

func (a *Result) OK() bool {
	if a == nil || len(a.Checks) != 4 {
		return false
	}
	for _, c := range a.Checks {
		if c.Status != OK {
			return false
		}
	}
	return true
}

type candidates struct{ Table, Key, Entity, Time string }
type origin struct {
	By          string
	Files       map[string]string
	Key, Values []string
}
type sourceSpec struct {
	ID, Table   string
	Key, Values []string
	Label       struct{ Product, Month string }
	From        *origin
}
type declaration struct {
	Schema string
	Time   struct {
		Column, Format string
		Range          []string
	}
	Candidates candidates
	Sources    []sourceSpec
	Frame      struct{ File, Key string }
}
