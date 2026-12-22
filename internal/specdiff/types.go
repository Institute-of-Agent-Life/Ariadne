package specdiff

import (
	"encoding/json"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

const (
	SequenceSchema  = "ariadne.sequence/v1"
	InferenceSchema = "ariadne.inference-diff/v1"
	ListsSchema     = "ariadne.lists/v1"
	EnginesSchema   = "ariadne.engine-diff/v1"
)

type Study struct {
	ID        string `json:"id"`
	Synthetic bool   `json:"synthetic"`
}
type Tolerance struct {
	EstimateAbs string `json:"estimate_abs"`
	SEAbs       string `json:"se_abs"`
}
type SequenceRequest struct {
	OriginalOld string     `json:"original_old"`
	CommonOld   string     `json:"common_old"`
	CommonNew   string     `json:"common_new"`
	OriginalNew string     `json:"original_new,omitempty"`
	JointSample string     `json:"joint_sample,omitempty"`
	JointSpec   string     `json:"joint_spec,omitempty"`
	Tolerance   *Tolerance `json:"tolerance,omitempty"`
}
type ListsRequest struct {
	A         string     `json:"a"`
	B         string     `json:"b"`
	By        string     `json:"by"`
	Tolerance *Tolerance `json:"tolerance,omitempty"`
}
type InferenceRequest struct {
	Runs      []string   `json:"runs"`
	Tolerance *Tolerance `json:"tolerance,omitempty"`
}
type EnginesRequest struct {
	A         string     `json:"a"`
	B         string     `json:"b"`
	Tolerance *Tolerance `json:"tolerance,omitempty"`
}
type Evidence struct {
	Run           string               `json:"run"`
	RunSHA256     string               `json:"run_sha256"`
	ModelSHA256   string               `json:"model_sha256"`
	AuditSHA256   string               `json:"audit_sha256"`
	LineageSHA256 string               `json:"lineage_sha256"`
	Derivation    *baseline.Derivation `json:"derivation,omitempty"`
	Status        CellStatus           `json:"status"`
	Fields        []string             `json:"fields,omitempty"`
	Audit         *audit.Result        `json:"audit,omitempty"`
}
type Header[Q any] struct {
	Schema        string     `json:"schema"`
	Study         Study      `json:"study"`
	Request       Q          `json:"request"`
	RequestSHA256 string     `json:"request_sha256"`
	Tolerance     Tolerance  `json:"tolerance"`
	Evidence      []Evidence `json:"evidence"`
}
type CellStatus string

const (
	OK           CellStatus = "ok"
	Invalid      CellStatus = "invalid"
	Absent       CellStatus = "absent"
	NotEstimable CellStatus = "not_estimable"
)

type Missing struct {
	Month     string   `json:"month"`
	Count     int      `json:"count"`
	Variables []string `json:"variables"`
}
type Cell struct {
	Cell      string     `json:"cell"`
	Run       string     `json:"run,omitempty"`
	RunSHA256 string     `json:"run_sha256,omitempty"`
	Status    CellStatus `json:"status"`
	*CellEstimate
	Excluded []audit.Exclusion `json:"excluded,omitempty"`
	Reason   string            `json:"reason,omitempty"`
	Missing  []Missing         `json:"missing,omitempty"`
	Fields   []string          `json:"fields,omitempty"`
	Audit    *audit.Result     `json:"audit,omitempty"`
}

// A missing or invalid cell has no estimate. Zero estimates and SEs must survive JSON.
type CellEstimate struct {
	Estimate json.Number   `json:"estimate"`
	SE       json.Number   `json:"se"`
	CI       []json.Number `json:"ci"`
	Level    json.Number   `json:"level"`
	N        int           `json:"n"`
	Groups   *int          `json:"groups"`
	SEType   string        `json:"se_type"`
	Cluster  *string       `json:"cluster"`
}
type IntervalStatus string

const (
	NotEstimated IntervalStatus = "not_estimated"
	Estimated    IntervalStatus = "estimated"
	Inconsistent IntervalStatus = "inconsistent"
)

type Interval struct {
	Status IntervalStatus   `json:"status"`
	Reason string           `json:"reason,omitempty"`
	Fields []string         `json:"fields,omitempty"`
	CI     []json.Number    `json:"ci,omitempty"`
	Level  json.Number      `json:"level,omitempty"`
	Method *estmodel.Method `json:"method,omitempty"`
}
type Group struct {
	Name  string   `json:"name"`
	Count int      `json:"count"`
	Keys  []string `json:"keys"`
}
type Groups struct {
	Whole   []Group `json:"whole"`
	Partial []Group `json:"partial"`
}
type Exits struct {
	Items    []audit.Exclusion `json:"items"`
	Months   Groups            `json:"months"`
	Products Groups            `json:"products"`
}
type Step struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
	// Delta is the exact decimal difference of the two reported literals.
	Delta    json.Number `json:"delta"`
	Interval Interval    `json:"interval"`
	Exits    Exits       `json:"exits"`
	Mixed    string      `json:"mixed,omitempty"`
}
type Route struct {
	Order string `json:"order"`
	Steps []Step `json:"steps"`
}
type SequenceTable struct {
	Header[SequenceRequest]
	Cells []Cell `json:"cells"`
	Route
	Total       *json.Number `json:"total"`
	Alternative *Route       `json:"alternative"`
	Mixed       string       `json:"mixed,omitempty"`
}

type InferenceRow struct {
	Run    string     `json:"run"`
	Status CellStatus `json:"status"`
	Reason string     `json:"reason,omitempty"`
	*estmodel.Statistics
	WidthChange *float64 `json:"width_change,omitempty"`
}
type InferenceTable struct {
	Header[InferenceRequest]
	Rows []InferenceRow `json:"rows"`
}
type GroupList struct {
	Count   int               `json:"count"`
	Names   []string          `json:"names"`
	Whole   []Group           `json:"whole,omitempty"`
	Partial []Group           `json:"partial,omitempty"`
	Items   []audit.Exclusion `json:"items,omitempty"`
}
type ListsTable struct {
	Header[ListsRequest]
	Status CellStatus `json:"status"`
	*ListResults
}
type ListResults struct {
	AList     GroupList     `json:"a_list"`
	BList     GroupList     `json:"b_list"`
	Common    GroupList     `json:"common"`
	Exited    GroupList     `json:"exited"`
	Entered   GroupList     `json:"entered"`
	Union     GroupList     `json:"union"`
	Estimates []json.Number `json:"estimates"`
}
type EngineCheck struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	A      any    `json:"a"`
	B      any    `json:"b"`
}
type EnginesTable struct {
	Header[EnginesRequest]
	Checks          []EngineCheck       `json:"checks,omitempty"`
	FirstDivergence string              `json:"first_divergence,omitempty"`
	Status          string              `json:"status"`
	Files           []map[string]string `json:"files"`
	Results         []estmodel.Report   `json:"results,omitempty"`
}
