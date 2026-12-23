// Package trial stores study-scoped observations and replays their evidence.
package trial

import (
	"encoding/json"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
)

type Study = bundle.Study
type Status string

const (
	Started    Status = "started"
	NotAdopted Status = "not_adopted"
	Passed     Status = "passed"
	Failed     Status = "failed"
	Unverified Status = "unverified"
)

type Task string

const (
	Handover Task = "t04_handover"
	Rescue   Task = "v308_rescue"
	NextDay  Task = "v324_next_day"
	Retell   Task = "r18_10_retell"
	Demo     Task = "r18_16_demo"
)

type Code string

const (
	Months      Code = "exited_months"
	Steps       Code = "two_steps"
	Mismatch    Code = "mismatch"
	Restored    Code = "restored"
	Previewed   Code = "preview"
	Executed    Code = "executed"
	Withdrawn   Code = "withdrawn"
	OldVersion  Code = "old_version"
	Night       Code = "night"
	Independent Code = "independent"
	Question    Code = "question"
	Basis       Code = "basis"
	NextStep    Code = "next_step"
	Refusal     Code = "refusal"
	Tree        Code = "tree"
	Replacement Code = "replacement"
	Comparison  Code = "comparison"
	Original    Code = "original"
	Recount     Code = "retell"
)

type Kind string

const (
	Sequence     Kind = "sequence"
	Audit        Kind = "audit"
	Preview      Kind = "preview"
	Run          Kind = "run"
	Withdraw     Kind = "withdraw"
	DecisionKind Kind = "decision"
	View         Kind = "view"
	SessionKind  Kind = "session"
	Changes      Kind = "changes"
)

type Outcome string

const (
	Continue Outcome = "continue"
	Narrow   Outcome = "narrow"
	Stop     Outcome = "stop"
	Rework   Outcome = "rework"
)

type Reason string

const (
	Invalid           Reason = "invalid"
	Conflict          Reason = "conflict"
	Unlocked          Reason = "criteria_lock"
	RetestMissing     Reason = "retest_missing"
	EvidenceMissing   Reason = "evidence_missing"
	WrongKind         Reason = "kind_mismatch"
	WrongDigest       Reason = "digest_mismatch"
	WrongStudy        Reason = "study_mismatch"
	WrongSession      Reason = "session_mismatch"
	WrongVersion      Reason = "version_mismatch"
	WrongTime         Reason = "outside_session"
	TimeUnknown       Reason = "time_unknown"
	Reversed          Reason = "time_reversed"
	Incomplete        Reason = "adoption_incomplete"
	ReplayUnavailable Reason = "replay_unavailable"
	ReplayMismatch    Reason = "replay_mismatch"
	Unconfirmed       Reason = "unconfirmed"
	AnswerMismatch    Reason = "answer_mismatch"
	Reminder          Reason = "external_reminder"
	NotKept           Reason = "not_restored"
	Unpaired          Reason = "unpaired"
	Ineligible        Reason = "pair_mismatch"
)

type Error struct {
	Code  Reason `json:"code"`
	Field string `json:"field"`
}

func (e *Error) Error() string { return string(e.Code) + " " + e.Field }
func (e *Error) StatusCode() int {
	if e.Code == Conflict {
		return 409
	}
	return 400
}

func reject(c Reason, f string) error { return &Error{c, f} }

type Lock struct {
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
}
type Criterion struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	Measure   string `json:"measure"`
	Threshold any    `json:"threshold"`
}
type Criteria struct {
	Schema     string      `json:"schema"`
	Criteria   []Criterion `json:"criteria"`
	ChosenBy   string      `json:"chosen_by"`
	At         string      `json:"at"`
	AfterStart bool        `json:"after_start"`
}
type Material struct {
	ID         string `json:"id"`
	Equiv      string `json:"equiv"`
	Difficulty int    `json:"difficulty"`
}
type Materials struct {
	Version   int        `json:"version"`
	Materials []Material `json:"materials"`
}
type Participant struct {
	Role string `json:"role"`
	Code string `json:"code"`
}

// Assignment names the record a rescue session was asked to bring back. It is
// fixed at the start, so a later run cannot choose its own target.
type Assignment struct {
	BaseRun string `json:"base_run"`
	Record  string `json:"record"`
}
type Start struct {
	Seq           int         `json:"seq"`
	Participant   Participant `json:"participant"`
	Task          Task        `json:"task"`
	Tool          string      `json:"tool"`
	Material      string      `json:"material"`
	Equiv         string      `json:"equiv"`
	Difficulty    int         `json:"difficulty"`
	Pair          string      `json:"pair"`
	Order         int         `json:"order_index"`
	ErrorPosition string      `json:"error_position"`
	StartedAt     string      `json:"started_at"`
	CriteriaLock  Lock        `json:"criteria_lock"`
	Interview     string      `json:"interview"`
	Assignment    *Assignment `json:"assignment"`
}
type Segment struct {
	Kind    string `json:"kind"`
	Minutes int    `json:"minutes"`
}
type Ref struct {
	Kind   Kind   `json:"kind"`
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}
type Check struct {
	Passed      *bool  `json:"passed"`
	Evidence    []Ref  `json:"evidence"`
	ConfirmedBy string `json:"confirmed_by"`
}
type End struct {
	GoalSetAt         string         `json:"goal_set_at"`
	AdoptedAt         string         `json:"adopted_at"`
	ConfirmedBy       string         `json:"adopted_confirmed_by"`
	EndedAt           string         `json:"ended_at"`
	Segments          []Segment      `json:"segments"`
	ErrorsFound       int            `json:"errors_found"`
	HelpRequests      int            `json:"help_requests"`
	ExternalReminders int            `json:"external_reminders"`
	Answers           map[string]any `json:"answers"`
	Retell            map[string]any `json:"retell"`
	Checks            map[Code]Check `json:"checks"`
}

// Correction replaces only what it carries. Null segments leave the recorded
// ones in place. An empty list says that no time was spent.
type Correction struct {
	At       string    `json:"at"`
	Reason   string    `json:"reason"`
	Segments []Segment `json:"segments"`
	End      *End      `json:"end,omitempty"`
}
type Session struct {
	ID          string          `json:"id"`
	Start       Start           `json:"start"`
	End         *End            `json:"end"`
	EndSHA256   string          `json:"end_sha256"`
	Corrections []Correction    `json:"corrections"`
	Verified    map[Code]Reason `json:"verified"`
	broken      map[Code]bool   // the evidence itself failed, not what it shows
}
type Target struct {
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
	Version int    `json:"version"`
}

// TimeSource is the record that dates a target which carries no time itself:
// the save record of a table, or the exited line of a job.
type TimeSource struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}
type Evidence struct {
	Schema         string          `json:"schema"`
	Study          Study           `json:"study"`
	Session        string          `json:"session"`
	Kind           Kind            `json:"kind"`
	Target         *Target         `json:"target"`
	TimeSource     *TimeSource     `json:"time_source"`
	Files          []Target        `json:"files,omitempty"` // what else a view or a withdrawal rests on
	Request        json.RawMessage `json:"request"`
	Response       json.RawMessage `json:"response"`
	ResponseSHA256 string          `json:"response_sha256"`
	RecordedAt     string          `json:"recorded_at"`
}
type ChangesRequest struct {
	Study Study `json:"study"`
	After int64 `json:"after_seq"`
	Until int64 `json:"until_seq"`
}
type Saved struct {
	Schema    string          `json:"schema"`
	RequestID string          `json:"request_id"`
	Kind      Kind            `json:"kind"`
	Path      string          `json:"path"`
	SHA256    string          `json:"sha256"`
	Request   json.RawMessage `json:"request"`
	SavedAt   string          `json:"saved_at"`
	By        string          `json:"by"`
}
type Stage struct {
	Observed *bool    `json:"observed"`
	At       *string  `json:"at"`
	Evidence []string `json:"evidence"`
	Payer    *string  `json:"payer"`
}
type Adoption struct {
	Schema   string `json:"schema"`
	Demo     Stage  `json:"demo_feedback"`
	Question Stage  `json:"real_question"`
	Reuse    Stage  `json:"independent_reuse"`
	Proposal Stage  `json:"procurement_proposal"`
	Budget   Stage  `json:"budget"`
	Payment  Stage  `json:"payment"`
}
type SessionRef struct {
	ID         string `json:"id"`
	EndSHA256  string `json:"end_sha256"`
	Correction *int   `json:"correction"`
}
type Assessment struct {
	ID       string       `json:"id"`
	Met      bool         `json:"met"`
	Sessions []SessionRef `json:"sessions"`
}
type MaterialBasis struct {
	Version int        `json:"version"`
	SHA256  string     `json:"sha256"`
	Used    []Material `json:"used"`
}

// CorrectionBasis digests the JSON array of the digests of versions 1 to
// Version, because later versions build on earlier ones.
type CorrectionBasis struct {
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
}
type SessionBasis struct {
	ID          string           `json:"id"`
	StartSHA256 string           `json:"start_sha256"`
	EndSHA256   string           `json:"end_sha256"`
	Correction  *CorrectionBasis `json:"correction"`
}

// DecisionBasis is written by the core when a decision is made. A replay
// reads nothing newer than what is listed here.
type DecisionBasis struct {
	Materials MaterialBasis  `json:"materials"`
	Sessions  []SessionBasis `json:"sessions"`
}
type Decision struct {
	Schema            string         `json:"schema"`
	Criteria          Lock           `json:"criteria"`
	DecidedBy         string         `json:"decided_by"`
	Outcome           Outcome        `json:"outcome"`
	PerCriterion      []Assessment   `json:"per_criterion"`
	FailingStep       string         `json:"failing_step"`
	Retest            *SessionRef    `json:"retest"`
	HypothesisOutcome string         `json:"hypothesis_outcome"`
	ToolOutcome       string         `json:"tool_outcome"`
	Reason            string         `json:"reason"`
	Basis             *DecisionBasis `json:"basis"`
}
type Milestone struct {
	At       string   `json:"at"`
	Evidence []string `json:"evidence"`
}
type Progress struct {
	Written     *Milestone `json:"written"`
	Implemented *Milestone `json:"implemented"`
	Run         *Milestone `json:"run"`
	FieldPassed *Milestone `json:"field_passed"`
}
type Revision struct {
	Schema      string   `json:"schema"`
	Version     int      `json:"version"`
	Rule        string   `json:"rule"`
	Original    string   `json:"original"`
	Change      string   `json:"change"`
	Conditions  string   `json:"conditions"`
	Affected    string   `json:"affected"`
	Acceptance  string   `json:"acceptance"`
	Exception   string   `json:"exception"`
	DecisionRef string   `json:"decision_ref"`
	Status      Progress `json:"status"`
}
type Replayer interface {
	Replay(kind Kind, request json.RawMessage) (json.RawMessage, error)
}
type Store struct {
	Runs, Workspace string
	Study           Study
	Clock           func() time.Time
	Replayer        Replayer
	rename          storage.Rename
}

func (s Store) now() string {
	clock := s.Clock
	if clock == nil {
		clock = time.Now
	}
	return clock().UTC().Format(time.RFC3339Nano)
}

func instant(s string) time.Time { v, _ := time.Parse(time.RFC3339Nano, s); return v }
func validTime(s string) bool    { return !instant(s).IsZero() }
