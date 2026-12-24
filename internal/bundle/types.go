// Package bundle projects one study into a read-only, portable archive.
package bundle

import (
	"encoding/json"
	"errors"
	"sort"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type Study struct {
	ID        string `json:"id"`
	Synthetic bool   `json:"synthetic"`
}

func (s *Study) UnmarshalJSON(raw []byte) error {
	if (*refs.Study)(s).UnmarshalJSON(raw) != nil || !storage.ID(s.ID) {
		return errors.New("invalid_study")
	}
	return nil
}

func (s Study) Key() string {
	if s.Synthetic {
		return "synthetic-" + s.ID
	}
	return "real-" + s.ID
}

type Profile string

const (
	Handoff Profile = "handoff"
	Share   Profile = "share"
)

type Class string

const (
	Unknown       Class = "unclassified"
	Archive       Class = "run"
	Raw           Class = "raw_input"
	Script        Class = "script"
	Receipt       Class = "receipt"
	Selection     Class = "selection"
	Judgment      Class = "judgment"
	Proposal      Class = "proposal"
	PreviewFile   Class = "preview"
	Authorization Class = "authorization"
	Registration  Class = "request"
	Ledger        Class = "ledger"
	Sweep         Class = "sweep"
	Adoption      Class = "adoption"
	Quarantine    Class = "quarantine"
	Refusal       Class = "refusal"
	Job           Class = "job"
	Task          Class = "task"
	Pending       Class = "pending"
	Event         Class = "event"
	DecisionFile  Class = "decision"
	Session       Class = "session"
	Note          Class = "note"
	Mainline      Class = "mainline"
	Discussion    Class = "discussion"
	Comparison    Class = "comparison"
	Policy        Class = "policy"
	Egress        Class = "egress"
	Budget        Class = "budget"
	Control       Class = "control"
	Relocation    Class = "relocation"
	Projection    Class = "projection"
	Trial         Class = "trial"
)

type Decision string

const (
	Include  Decision = "included"
	Withhold Decision = "withheld"
)

type Reason string

const (
	Selected        Reason = "selected"
	Unclassified    Reason = "unclassified"
	Undeclared      Reason = "undeclared"
	ExcludedRaw     Reason = "include_raw_false"
	NotTransferable Reason = "not_transferable"
	Shared          Reason = "shared_record"
	Unfinished      Reason = "unfinished"
	Empty           Reason = "empty_study"
	Conflict        Reason = "conflict"
	Invalid         Reason = "invalid"
	SmallCell       Reason = "small_cell"
	Restricted      Reason = "restricted"
	Unverified      Reason = "unverified_derivation"
	Isolated        Reason = "quarantined"
	Unavailable     Reason = "replay_unavailable"
	ProbeFailed     Reason = "probe_failed"
	Incomplete      Reason = "incomplete_archive"
	Interrupted     Reason = "incomplete_mainline"
)

type Level string

const (
	Readable    Level = "readable"
	Recheckable Level = "recheckable"
	Rerunnable  Level = "rerunnable"
)

type GapKind string

const (
	Withheld GapKind = "withheld"
	Missing  GapKind = "missing"
	Tampered GapKind = "tampered"
)

type Settings struct {
	IncludeRaw    bool `json:"include_raw"`
	ExcludeShared bool `json:"exclude_shared"`
	SampleKeys    bool `json:"sample_keys"`
	ProductNames  bool `json:"product_names"`
	FileNames     bool `json:"file_names"`
	Scripts       bool `json:"scripts"`
	SmallCellK    int  `json:"small_cell_k"`
}
type Request struct {
	Profile  Profile  `json:"profile"`
	Study    Study    `json:"study"`
	Settings Settings `json:"settings"`
	Question string   `json:"question,omitempty"`
}
type ExportRequest struct {
	Request
	RequestID     string `json:"request_id"`
	PreviewSHA256 string `json:"preview_sha256"`
}
type Item struct {
	Path     string   `json:"path"`
	Class    Class    `json:"class"`
	SHA256   string   `json:"sha256"`
	Decision Decision `json:"decision"`
	Reason   Reason   `json:"reason_code"`
}
type Omission struct {
	Class Class `json:"class"`
	Count *int  `json:"count,omitempty"`
}

// Scope is one run that a conclusion rests on. Run is its name in the share.
type Scope struct {
	Run    string `json:"run"`
	Branch string `json:"branch"`
	Sample string `json:"sample"`
	Model  string `json:"model"`
}

// Boundary says where a conclusion holds. Branch, Sample and Model are empty
// when its runs differ in them.
type Boundary struct {
	Conclusion string     `json:"conclusion"`
	Study      Study      `json:"study"`
	Branch     string     `json:"branch"`
	Sample     string     `json:"sample"`
	Model      string     `json:"model"`
	Runs       []Scope    `json:"runs"`
	Omitted    []Omission `json:"omitted"`
	Reason     Reason     `json:"reason_code,omitempty"`
}
type Index struct {
	Profile  Profile    `json:"profile"`
	Study    Study      `json:"study"`
	Settings Settings   `json:"settings"`
	Items    []Item     `json:"items"`
	Boundary []Boundary `json:"boundary"`
	// Mainline is the one that applies at the sender's although nobody chose it.
	// The recipient cannot always derive it. A share does not tell it.
	Mainline *decision.Mainline `json:"mainline,omitempty"`
}
type Manifest struct {
	Index
	Schema        string `json:"schema"`
	CreatedAt     string `json:"created_at"`
	PreviewSHA256 string `json:"preview_sha256"`
}
type Plan struct {
	Index
	PreviewSHA256 string                     `json:"preview_sha256"`
	Documents     map[string]json.RawMessage `json:"documents,omitempty"`
}
type Result struct {
	ID     string `json:"id"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}
type Gap struct {
	Path   string  `json:"path"`
	Kind   GapKind `json:"kind"`
	SHA256 string  `json:"sha256"`
}
type Issue struct {
	Level  Level  `json:"level"`
	Reason Reason `json:"reason_code"`
	Remedy string `json:"remedy"`
}
type RunCheck struct {
	Run         string  `json:"run"`
	OriginRoot  string  `json:"origin_root"`
	Readable    bool    `json:"readable"`
	Recheckable bool    `json:"recheckable"`
	Rerunnable  bool    `json:"rerunnable"`
	EnvOK       bool    `json:"env_ok"`
	Issues      []Issue `json:"issues"`
}
type Report struct {
	Schema   string     `json:"schema"`
	Study    Study      `json:"study"`
	ReadOnly bool       `json:"read_only"`
	Runs     []RunCheck `json:"runs"`
	Gaps     []Gap      `json:"gaps"`
}
type Error struct {
	Code  Reason   `json:"code"`
	Paths []string `json:"paths"`
	Line  int      `json:"line,omitempty"`
}

func (e *Error) Error() string { return string(e.Code) }
func (e *Error) StatusCode() int {
	if e.Code == Conflict {
		return 409
	}
	return 400
}

func fail(r Reason, p ...string) error { return &Error{Code: r, Paths: p} }

type EventIndex []int64

func (x EventIndex) After(seq int64) EventIndex {
	return x[sort.Search(len(x), func(i int) bool { return x[i] > seq }):]
}

func (x EventIndex) Cursor(seq int64) int64 {
	n := len(x) - len(x.After(seq))
	if n == 0 {
		return 0
	}
	return x[n-1]
}
