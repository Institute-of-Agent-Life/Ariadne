// Package record stores decisions of the researcher. It holds what the job
// store, the notes and the dispatcher all need to know about them, so it
// depends on none of these.
package record

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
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

type Study = refs.Study

// StudyOf reads the name that the directory of a study has.
func StudyOf(dir string) (Study, bool) {
	id, synthetic, ok := fs.ParseStudy(dir)
	return Study{ID: id, Synthetic: synthetic}, ok
}

// MainlineFile is where one version of the mainline of a study lies. A real
// study and a synthetic one can have the same id, and each has its own.
func MainlineFile(s Study, version int) string {
	return fs.Name(path.Join("mainline", s.Dir()), version)
}

// NoteFile is where one version of a note lies.
func NoteFile(s Study, branch, node string, version int) string {
	return fs.Name(path.Join("notes", s.Dir(), branch, node), version)
}

// thoughts are the folders of what the researcher and the assistants reason
// about. Their references name the file too, which tells the study.
var thoughts = map[string]string{"hypothesis": "hypotheses", "explanation": "explanations", "finding": "findings"}

// Thought names a version of a hypothesis, an explanation or a finding.
func Thought(s Study, kind, id string, version int, sha256 string) Ref {
	return Ref{Kind: kind, ID: id, File: fs.Name(path.Join("reasoning", s.Dir(), thoughts[kind], id), version), Version: version, SHA256: sha256}
}

// Claim is the digest of what a rejection of a hypothesis, an explanation or a
// finding is about.
func (r Ref) Claim() (string, error) {
	return refs.Digest(map[string]any{"kind": r.Kind, "id": r.ID, "version": r.Version, "sha256": r.SHA256})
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

// files says for each kind of reference where the record lies. Those that name
// their file have nothing here.
var files = map[string]string{
	"run": "runs/{id}/run.json", "proposal": "proposals/{id}/proposal.json", "preview": "proposals/{id}/previews/{version}/preview.json",
	"selection": "selections/{id}/selection.json", "judgment": "judgments/{id}/v{version}.json", "sweep": "sweeps/{id}/sweep.json",
	"adoption": "adoptions/{id}.json", "decision": "decisions/{id}.json", "authorization": "authorizations/{id}/authorization.json",
	"job": "jobs/{id}/job.json", "task": "tasks/{id}/task.json", "comparison": "comparisons/{id}.json",
	"note": "", "mainline": "", "hypothesis": "", "explanation": "", "finding": "",
}

// Kinds lists everything that a reference can name. Whoever follows references
// has to know them all.
func Kinds() []string { return slices.Sorted(maps.Keys(files)) }

// Path returns the file that a reference pins. The one of a run lies beside the
// workspace, in the archive.
func (r Ref) Path() (string, error) {
	file, known := files[r.Kind]
	if !known {
		return "", ErrInvalid
	}
	if file == "" {
		at := strings.Split(r.File, "/")
		if (r.ID != "") != (thoughts[r.Kind] != "") || r.Version < 1 || len(at) < 2 {
			return "", ErrInvalid
		}
		s, known := StudyOf(at[1])
		switch {
		case !known:
		case thoughts[r.Kind] != "":
			known = fs.ID(r.ID) && r.File == Thought(s, r.Kind, r.ID, r.Version, "").File
		case r.Kind == "mainline":
			known = r.File == MainlineFile(s, r.Version)
		case r.Kind == "note" && len(at) == 5:
			known = fs.ID(at[2]) && fs.ID(at[3]) && r.File == NoteFile(s, at[2], at[3], r.Version)
		default:
			known = false
		}
		if !known {
			return "", ErrInvalid
		}
		return r.File, nil
	}
	if !fs.ID(r.ID) || r.File != "" || strings.Contains(file, "{version}") != (r.Version > 0) {
		return "", ErrInvalid
	}
	return strings.NewReplacer("{id}", r.ID, "{version}", strconv.Itoa(r.Version)).Replace(file), nil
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
	Scope string `json:"scope"` // proposal, branch or task, or the kind of any other target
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

// Input returns the first reference of one kind that a decision rests on, or an
// empty one.
func (d Decision) Input(kind string) Ref {
	if i := slices.IndexFunc(d.Inputs, func(r Ref) bool { return r.Kind == kind }); i >= 0 {
		return d.Inputs[i]
	}
	return Ref{}
}

// Load returns one decision, if everything on disk agrees about it.
func Load(r *os.Root, id string) (*Decision, error) {
	if !fs.ID(id) {
		return nil, ErrInvalid
	}
	d, e := alone(r, id)
	if errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if e == nil {
		d, e = settled(r, d.RequestID)
	}
	if e != nil || d == nil {
		return nil, fmt.Errorf("%w：决定 %s：%v", ErrDamaged, id, e)
	}
	return d, nil
}

// alone reads the file of a decision and compares it with nothing.
func alone(r *os.Root, id string) (*Decision, error) {
	var d Decision
	if e := fs.Read(r, Path(id), &d); e != nil {
		return nil, e
	}
	if d.ID != id || !d.valid() {
		return nil, ErrDamaged
	}
	return &d, nil
}

// settled returns the decision of an intent, or nothing while it is only
// promised. Reading takes no lock, so what looks wrong may just have been written
// and gets a second look.
func settled(r *os.Root, request string) (d *Decision, e error) {
	for range 2 {
		in, bad := Promised(r, request)
		if e = bad; e != nil {
			continue
		}
		recorded, whole, bad := in.check(r)
		if e = bad; e == nil && !whole {
			var open string
			if open, e = Unfinished(r); e == nil && open != request {
				e = ErrDamaged
			}
		}
		if e == nil && recorded {
			return &in.Decision, nil
		}
		if e == nil {
			return nil, nil
		}
	}
	return nil, e
}

// stored lists the identifiers of the records in a directory.
func stored(r *os.Root, dir string) (ids []string, e error) {
	names, e := fs.Names(r, dir)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	for _, name := range names {
		if id, ok := strings.CutSuffix(name, ".json"); ok && !strings.HasPrefix(name, ".") {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, e
}

// Log is every decision of a workspace, oldest first.
type Log []Decision

func All(r *os.Root) (Log, error) {
	// A decision has its intent first, so this order misses none.
	ids, e := stored(r, "decisions")
	if e != nil {
		return nil, e
	}
	requests, e := stored(r, "decisions/intents")
	if e != nil {
		return nil, e
	}
	var out Log
	for _, kind := range []string{"decision", "adoption"} {
		asked, e := stored(r, path.Dir(IndexFile(kind, "x")))
		if e != nil {
			return nil, e
		}
		for _, request := range asked {
			if _, promised := slices.BinarySearch(requests, request); promised {
				continue
			}
			if e := lost(r, request); e != nil {
				return nil, e
			}
		}
	}
	for _, request := range requests {
		d, e := settled(r, request)
		if e != nil {
			return nil, fmt.Errorf("%w：决定请求 %s：%v", ErrDamaged, request, e)
		}
		if d != nil {
			out = append(out, *d)
		}
	}
	for _, id := range ids {
		if out.Find(id) == nil {
			return nil, fmt.Errorf("%w：决定 %s 没有原始记录", ErrDamaged, id)
		}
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

// Holds returns the deferrals and rejections in force. If the records are damaged
// it says so, and returns those whose scope can still be told: the work that they
// cover has to stop, whatever else was changed about them.
func Holds(r *os.Root) (Log, error) {
	log, bad := All(r)
	if !errors.Is(bad, ErrDamaged) {
		return log.Holds(), bad
	}
	// One copy is the file of the decision, and the other one is in its intent.
	type copied struct {
		Decision
		changed bool
	}
	copies := map[string][]copied{}
	add := func(d Decision, changed bool) {
		// The finished index vouches for both.
		var x index
		raw, e := read(r, IndexFile("decision", d.RequestID))
		if e == nil && json.Unmarshal(raw, &x) == nil && x.Complete && x.Result != fs.Hash(encode(d)) {
			changed = true
		}
		copies[d.ID] = append(copies[d.ID], copied{d, changed})
	}
	ids, _ := stored(r, "decisions")
	for _, id := range ids {
		if d, e := alone(r, id); e == nil {
			add(*d, false)
		}
	}
	m, _ := opened(r)
	requests, _ := stored(r, "decisions/intents")
	for _, request := range requests {
		var in Intent
		if fs.Read(r, intentFile(request), &in) == nil && in.RequestID == request && in.Decision.RequestID == request && in.Decision.valid() {
			add(in.Decision, m.RequestID == request && m.SHA256 != fs.Hash(encode(in)))
		}
	}
	var out Log
	ended := map[string]bool{}
	for _, id := range slices.Sorted(maps.Keys(copies)) {
		list := copies[id]
		for _, d := range list {
			if d.Withdraw != nil {
				ended[d.Withdraw.TargetDecision] = true // either copy is enough to leave the work alone
			}
		}
		// Two copies have to agree about the scope. One alone must be as it was.
		if d := list[0]; d.Hold != nil && (len(list) == 1 && !d.changed || len(list) == 2 && d.covers(list[1].Decision)) {
			out = append(out, d.Decision)
		}
	}
	return slices.DeleteFunc(out, func(d Decision) bool { return ended[d.ID] }), bad
}

// covers reports whether another copy of a deferral or a rejection holds the same
// work.
func (d Decision) covers(other Decision) bool {
	return other.Hold != nil && d.Study == other.Study && d.Hold.Impact == other.Hold.Impact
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

// Made returns the decision that wrote an object.
func (l Log) Made(kind, id string) *Decision {
	for i := range l {
		if out := l[i].Output(kind); out != nil && out.ID == id {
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
