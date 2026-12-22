// Package record stores decisions of the researcher. It holds what the job
// store, the notes and the dispatcher all need to know about them, so it
// depends on none of these.
package record

import (
	"cmp"
	"errors"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	ErrInvalid = fs.Invalid
	ErrDamaged = fs.Damaged
)

const (
	AdoptException = "adopt_exception"
	AdoptText      = "adopt_text"
	Mainline       = "mainline"
	Defer          = "defer"
	Reject         = "reject"
	Withdraw       = "withdraw"
)

// Entries say how a decision came in. Only the first two rest on a preview.
const (
	EntryDecision = "decision"
	EntryCLI      = "cli"
	EntryLegacy   = "legacy"
	EntryMigrated = "migrated"
)

// Unknown stands for a person or an executor that no record names. An empty name
// says that there was none.
const Unknown = "unknown"

type Study struct {
	ID        string `json:"id"`
	Synthetic bool   `json:"synthetic"`
}

// Ref names one version of a record. Notes and mainlines have no identifier of
// their own, so their file names them.
type Ref struct {
	Kind    string `json:"kind"`
	ID      string `json:"id,omitempty"`
	File    string `json:"file,omitempty"`
	Version int    `json:"version,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
	// State is what a job or a task was doing at the time of the decision. Its
	// files go on changing, so they have no digest.
	State string `json:"state,omitempty"`
}

// Path returns the file that a reference pins. The one of a run lies beside the
// workspace, in the archive.
func (r Ref) Path() (string, error) {
	if r.File != "" {
		dir, _, _ := strings.Cut(r.File, "/")
		if r.ID != "" || r.Version < 1 || path.Clean(r.File) != r.File || !map[string]bool{"note/notes": true, "mainline/mainline": true}[r.Kind+"/"+dir] || path.Base(r.File) != "v"+strconv.Itoa(r.Version)+".json" {
			return "", ErrInvalid
		}
		return r.File, nil
	}
	n := strconv.Itoa(r.Version)
	file, versioned := map[string]string{
		"run": "runs/" + r.ID + "/run.json", "proposal": "proposals/" + r.ID + "/proposal.json",
		"selection": "selections/" + r.ID + "/selection.json", "sweep": "sweeps/" + r.ID + "/sweep.json",
		"adoption": "adoptions/" + r.ID + ".json", "decision": "decisions/" + r.ID + ".json",
		"authorization": "authorizations/" + r.ID + "/authorization.json", "job": "jobs/" + r.ID + "/job.json",
		"task": "tasks/" + r.ID + "/task.json", "comparison": "comparisons/" + r.ID + ".json",
	}[r.Kind], false
	if file == "" {
		file, versioned = map[string]string{
			"preview": "proposals/" + r.ID + "/previews/" + n + "/preview.json", "judgment": "judgments/" + r.ID + "/v" + n + ".json",
		}[r.Kind], true
	}
	if file == "" || !fs.ID(r.ID) || versioned != (r.Version > 0) {
		return "", ErrInvalid
	}
	return file, nil
}

type Object struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version string `json:"version"`
}

// Viewed is the last time that the researcher opened one object of a run.
type Viewed struct {
	Seq       int64  `json:"seq"`
	Branch    string `json:"branch"`
	Run       string `json:"run"`
	RunSHA256 string `json:"run_sha256"`
	Object    Object `json:"object"`
}
type Seen struct {
	Events  int64    `json:"events"` // the last session event at that moment
	Objects []Viewed `json:"objects"`
}

type Exception struct {
	Proposal string `json:"proposal"`
	Run      string `json:"run"`
}

type NoteKey struct {
	Branch string `json:"branch"`
	Node   string `json:"node"`
}

// Text takes one passage of a note into a note of the mainline. Offsets count
// Unicode code points and exclude the end.
type Text struct {
	SourceNote        NoteKey `json:"source_note"`
	SourceVersion     int     `json:"source_version"`
	SourceStart       int     `json:"source_start"`
	SourceEnd         int     `json:"source_end"`
	TargetNote        NoteKey `json:"target_note"`
	TargetBaseVersion int     `json:"target_base_version"`
	TargetStart       int     `json:"target_start"`
	TargetEnd         int     `json:"target_end"`
	Op                string  `json:"op"`
}

// Choice makes a run the mainline.
type Choice struct {
	Run         string `json:"run"`
	Scope       string `json:"scope"`
	BaseVersion int    `json:"base_version"`
}

// Impact is how far a deferral or a rejection reaches.
type Impact struct {
	Scope string `json:"scope"` // proposal, branch or task
	ID    string `json:"id"`
}
type Hold struct {
	Target          Ref    `json:"target"`
	ClaimSHA256     string `json:"claim_sha256"`
	ReopenCondition string `json:"reopen_condition"`
	Impact          Impact `json:"impact"`
}

// Edit is the passage in which one version of a note differs from the last.
type Edit struct {
	Start   int    `json:"start"`
	Removed string `json:"removed"`
	Added   string `json:"added"`
}
type Item struct {
	Ref
	Edit *Edit `json:"edit,omitempty"`
}
type Withdrawal struct {
	TargetDecision string `json:"target_decision"`
	FromPoint      *Ref   `json:"from_point"`
	Carried        []Item `json:"carried"`
	NotCarried     []Item `json:"not_carried"`
}

type Decision struct {
	Schema        string      `json:"schema"`
	ID            string      `json:"id"`
	RequestID     string      `json:"request_id"`
	Kind          string      `json:"kind"`
	Study         Study       `json:"study"`
	At            string      `json:"at"`
	Entry         string      `json:"entry"`
	ProposedBy    string      `json:"proposed_by"`
	ExecutedBy    string      `json:"executed_by"`
	DecidedBy     string      `json:"decided_by"`
	Reason        string      `json:"reason"`
	Inputs        []Ref       `json:"inputs"`
	Evidence      []Ref       `json:"evidence"` // null if nobody can tell any more
	Seen          *Seen       `json:"seen"`
	PreviewSHA256 *string     `json:"preview_sha256"`
	Exception     *Exception  `json:"exception,omitempty"`
	Text          *Text       `json:"text,omitempty"`
	Mainline      *Choice     `json:"mainline,omitempty"`
	Hold          *Hold       `json:"hold,omitempty"`
	Withdraw      *Withdrawal `json:"withdraw,omitempty"`
	Outputs       []Ref       `json:"outputs"`
}

func ID(request string) string { return "dec-" + fs.Hash([]byte(request))[:32] }
func Path(id string) string    { return "decisions/" + id + ".json" }

// Output returns the last reference of one kind that a decision wrote. The first
// choice of a mainline writes two.
func (d Decision) Output(kind string) *Ref {
	for i := len(d.Outputs) - 1; i >= 0; i-- {
		if d.Outputs[i].Kind == kind {
			return &d.Outputs[i]
		}
	}
	return nil
}

// Load returns one decision.
func Load(r *os.Root, id string) (*Decision, error) {
	if !fs.ID(id) {
		return nil, ErrInvalid
	}
	var d Decision
	if e := fs.Read(r, Path(id), &d); e != nil {
		return nil, e
	}
	if d.ID != id || !d.valid() {
		return nil, ErrDamaged
	}
	return &d, nil
}

// Log is every decision of a workspace, oldest first.
type Log []Decision

func All(r *os.Root) (Log, error) {
	names, e := fs.Names(r, "decisions")
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var out Log
	for _, name := range names {
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || strings.HasPrefix(name, ".") {
			continue
		}
		d, e := Load(r, id)
		if e != nil {
			return nil, errors.Join(ErrDamaged, e)
		}
		out = append(out, *d)
	}
	slices.SortFunc(out, func(a, b Decision) int {
		x, _ := time.Parse(time.RFC3339Nano, a.At)
		y, _ := time.Parse(time.RFC3339Nano, b.At)
		return cmp.Or(x.Compare(y), strings.Compare(a.ID, b.ID))
	})
	ended := map[string]bool{}
	for i := range out {
		if w := out[i].Withdraw; w != nil {
			if ended[w.TargetDecision] || !out[i].ends(out.Find(w.TargetDecision)) {
				return nil, ErrDamaged
			}
			ended[w.TargetDecision] = true
		}
	}
	return out, nil
}

// Of keeps the decisions of one study.
func (l Log) Of(s Study) Log {
	var out Log
	for _, d := range l {
		if d.Study == s {
			out = append(out, d)
		}
	}
	return out
}

func (l Log) Find(id string) *Decision {
	for i := range l {
		if l[i].ID == id {
			return &l[i]
		}
	}
	return nil
}

// WithdrawnBy returns the withdrawal that ended a decision, or nothing. A
// withdrawal cannot be withdrawn itself, so one level is enough.
func (l Log) WithdrawnBy(id string) string {
	for _, d := range l {
		if d.Withdraw != nil && d.Withdraw.TargetDecision == id {
			return d.ID
		}
	}
	return ""
}

// Effective keeps the decisions that nobody withdrew.
func (l Log) Effective() Log {
	var out Log
	for _, d := range l {
		if l.WithdrawnBy(d.ID) == "" {
			out = append(out, d)
		}
	}
	return out
}

// Holds keeps the deferrals and rejections that are in force.
func (l Log) Holds() Log {
	var out Log
	for _, d := range l.Effective() {
		if d.Hold != nil {
			out = append(out, d)
		}
	}
	return out
}
