// Package decision lets the researcher adopt one exception or one passage of
// text, choose a mainline, defer or reject a direction, and withdraw any of
// these. It only ever adds records. What a decision replaced stays readable.
package decision

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Request is what the researcher asks for. The field of its kind is set and the
// others are not.
type Request struct {
	RequestID     string            `json:"request_id"`
	Study         record.Study      `json:"study"`
	Kind          string            `json:"kind"`
	By            string            `json:"by"`
	Reason        string            `json:"reason"`
	Evidence      []record.Ref      `json:"evidence"`
	PreviewSHA256 string            `json:"preview_sha256"`
	Exception     *record.Exception `json:"exception,omitempty"`
	Text          *record.Text      `json:"text,omitempty"`
	Mainline      *record.Choice    `json:"mainline,omitempty"`
	Hold          *Hold             `json:"hold,omitempty"`
	Withdraw      *Withdraw         `json:"withdraw,omitempty"`
	// Entry is set by the command line only.
	Entry string `json:"-"`
}

func (r Request) entry() string { return cmp.Or(r.Entry, record.EntryDecision) }

// asked is what a request id stands for: the same content that comes in through
// another entry is another request.
type asked struct {
	Request
	Entry string `json:"entry"`
}

// Hold defers or rejects what a proposal claims, or the version of a hypothesis,
// an explanation or a finding that Target names. No work belongs to those, so
// their impact is the target itself.
type Hold struct {
	Proposal        string        `json:"proposal"`
	Target          *record.Ref   `json:"target,omitempty"`
	ReopenCondition string        `json:"reopen_condition"`
	Impact          record.Impact `json:"impact"`
}

// Withdraw ends a decision. FromPoint is the version of the note or of the
// mainline to go back to. The other kinds have none.
type Withdraw struct {
	TargetDecision string `json:"target_decision"`
	FromPoint      *int   `json:"from_point"`
}

// ErrFinal refuses to withdraw a withdrawal.
var ErrFinal = fmt.Errorf("%w：撤回不能再被撤回，请另作新的决定", branch.ErrInvalid)

// Stale refuses a confirmation whose preview no longer applies. It carries the
// one that does.
type Stale struct {
	Preview *Preview `json:"preview"`
}

func (*Stale) Error() string { return "预览已过期，请核对新预览后再确认" }
func (*Stale) Unwrap() error { return branch.ErrConflict }

var digest = regexp.MustCompile("^[0-9a-f]{64}$")

func (r Request) check() error {
	field := map[string]bool{record.AdoptException: r.Exception != nil, record.AdoptText: r.Text != nil, record.Mainline: r.Mainline != nil, record.Defer: r.Hold != nil, record.Reject: r.Hold != nil, record.Withdraw: r.Withdraw != nil}[r.Kind]
	n := 0
	for _, set := range []bool{r.Exception != nil, r.Text != nil, r.Mainline != nil, r.Hold != nil, r.Withdraw != nil} {
		if set {
			n++
		}
	}
	if !field || n != 1 || !fs.ID(r.Study.ID) || strings.TrimSpace(r.By) == "" || strings.TrimSpace(r.Reason) == "" {
		return branch.ErrInvalid
	}
	return nil
}

// Examine computes what a decision would do, without deciding. The digest of the
// result has to be sent along to decide.
func Examine(d *branch.Dispatcher, r Request) (*Preview, error) {
	if e := r.check(); e != nil {
		return nil, e
	}
	// The files of a decision name its request. Nothing of this one is kept.
	r.RequestID = branch.NewRequestID()
	var p *Preview
	e := d.Transact(func(d *branch.Dispatcher) (e error) {
		p, _, e = plan(d, r)
		return e
	})
	return p, e
}

// Decide confirms a preview. Everything is computed again under the lock, and
// any difference refuses. A retry of the same request returns the same decision.
func Decide(d *branch.Dispatcher, r Request) (*record.Decision, error) {
	if e := r.check(); e != nil {
		return nil, e
	}
	if !digest.MatchString(r.PreviewSHA256) {
		return nil, fmt.Errorf("%w：缺少预览摘要", branch.ErrInvalid)
	}
	return d.Decide(r.RequestID, asked{r, r.entry()}, func(d *branch.Dispatcher) (*record.Intent, error) {
		p, in, e := plan(d, r)
		if errors.Is(e, branch.ErrInvalid) {
			// What was previewed was possible, so this is something else.
			return nil, fmt.Errorf("%w：%w", branch.ErrConflict, e)
		}
		if e != nil {
			return nil, e
		}
		if p.SHA256 != r.PreviewSHA256 {
			return nil, &Stale{p}
		}
		return in, nil
	})
}

// State is a decision with the withdrawal that ended it, if any.
type State struct {
	record.Decision
	WithdrawnBy string `json:"withdrawn_by,omitempty"`
}

// List returns the decisions of a study, oldest first.
func List(d *branch.Dispatcher, study record.Study) ([]State, error) {
	out := []State{}
	e := d.Transact(func(d *branch.Dispatcher) error {
		all, e := record.All(d.Workspace())
		for _, x := range all.Of(study) {
			out = append(out, State{x, all.WithdrawnBy(x.ID)})
		}
		return e
	})
	return out, e
}

// draft collects what one decision writes and what its preview says.
type draft struct {
	*branch.Dispatcher
	facts   map[string]*branch.Facts
	r       Request
	log     record.Log // of the study
	line    []Mainline
	current Mainline
	next    *Mainline                 // what the decision makes the mainline
	latest  map[string]map[string]int // the newest notes of that branch and of the one before
	read    []record.Ref              // the computed previews of proposals
	working []record.Ref              // what the tasks given as evidence are doing
	x       record.Decision
	p       *Preview
	files   []record.File
}

func plan(d *branch.Dispatcher, r Request) (*Preview, *record.Intent, error) {
	t := &draft{Dispatcher: d, facts: map[string]*branch.Facts{}, r: r, p: newPreview()}
	all, e := record.All(d.Workspace())
	if e != nil {
		return nil, nil, e
	}
	t.log = all.Of(r.Study)
	if t.line, t.current, e = line(d, t.log, r.Study, func() (Mainline, error) { return implicit(d, r.Study, t.Baseline) }); e != nil {
		return nil, nil, e
	}
	t.x = record.Decision{RequestID: r.RequestID, Kind: r.Kind, Study: r.Study, At: time.Now().UTC().Format(time.RFC3339Nano), ProposedBy: r.By, DecidedBy: r.By, Reason: r.Reason, Evidence: []record.Ref{}}
	for _, ref := range r.Evidence {
		if ref, e = t.evidence(ref); e != nil {
			return nil, nil, fmt.Errorf("%w：依据 %s %s%s：%w", branch.ErrInvalid, ref.Kind, ref.ID, ref.File, e)
		}
		t.x.Evidence = merge(t.x.Evidence, ref)
	}
	step := map[string]func() error{record.AdoptException: t.exception, record.AdoptText: t.text, record.Mainline: t.mainline, record.Defer: t.hold, record.Reject: t.hold, record.Withdraw: t.withdraw}[r.Kind]
	if e = step(); e != nil {
		return nil, nil, e
	}
	if t.x.Seen, e = record.See(d.Workspace(), r.Study); e != nil {
		return nil, nil, e
	}
	t.x.Entry = r.entry()
	t.seal()
	t.x.PreviewSHA256 = &t.p.SHA256
	in := record.NewIntent(t.x)
	in.Files = append(in.Files, t.files...)
	return t.p, in, nil
}

// Facts loads a run once. Its files are all verified, which takes time.
func (t *draft) Facts(run string) (*branch.Facts, error) {
	if f := t.facts[run]; f != nil {
		return f, nil
	}
	f, e := t.Dispatcher.Facts(run)
	if e == nil {
		t.facts[run] = f
	}
	return f, e
}

func (t *draft) Baseline(study record.Study) (*branch.Facts, error) {
	f, e := t.Dispatcher.Baseline(study)
	if e == nil {
		t.facts[f.Run] = f
	}
	return f, e
}

// merge appends the references that are not there yet to a new list.
func merge(refs []record.Ref, more ...record.Ref) []record.Ref {
	out := append([]record.Ref{}, refs...)
	for _, ref := range more {
		if !slices.Contains(out, ref) {
			out = append(out, ref)
		}
	}
	return out
}

// add writes one file of the decision and returns the reference to it.
func (t *draft) add(ref record.Ref, name string, data []byte) {
	t.files = append(t.files, record.File{Path: name, Data: data})
	ref.SHA256 = fs.Hash(data)
	t.x.Outputs = append(t.x.Outputs, ref)
}

// evidence completes a reference that the researcher gives. The files of jobs and
// tasks go on changing, so it keeps what they were doing.
func (t *draft) evidence(ref record.Ref) (record.Ref, error) {
	ref.State = ""
	ref, e := t.Pin(ref)
	if e != nil {
		return ref, e
	}
	switch ref.Kind {
	case "job":
		j, e := t.Jobs().Get(ref.ID)
		if e != nil {
			return ref, e
		}
		ref.State, e = t.state(j)
		return ref, e
	case "task":
		ref.State, e = t.standing(ref.ID)
	}
	return ref, e
}

// standing says whether a task was stopped for good, or has work under way. The
// preview lists that work: a task can go on running with something else.
func (t *draft) standing(task string) (string, error) {
	if ended, e := t.Jobs().Ended(task); ended || e != nil {
		return "stopped", e
	}
	list, e := t.Jobs().Active()
	now := "idle"
	for _, j := range list {
		if j.TaskID == task && !j.Terminal() {
			now = "running"
			t.working = merge(t.working, record.Ref{Kind: "job", ID: j.ID, State: state(j)})
		}
	}
	return now, e
}

// input pins a version that the decision rests on.
func (t *draft) input(ref record.Ref) error {
	ref, e := t.Pin(ref)
	if e == nil {
		t.x.Inputs = merge(t.x.Inputs, ref)
	}
	return e
}

var errStudy = errors.New("不属于这个研究")
