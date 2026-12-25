package decision

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func (t *draft) exception() error {
	c := t.r.Exception
	id := "adopt-" + fs.Hash([]byte(t.r.RequestID))[:32]
	a, in, e := t.PlanAdoption(id, t.r.RequestID, c.Proposal, c.Run, t.r.By)
	if e != nil {
		return e
	}
	if in.Study != t.r.Study {
		return fmt.Errorf("%w：运行%w", branch.ErrInvalid, errStudy)
	}
	given := t.x
	t.x, t.files = in.Decision, in.Files
	t.x.Reason, t.x.Evidence = given.Reason, merge(t.x.Evidence, given.Evidence...)
	t.p.Status, t.p.Conflicts = a.Status, a.Conflicts
	f, e := t.Facts(c.Run)
	if e != nil {
		return e
	}
	if e = t.made(f.Origin, false); e != nil {
		return e
	}
	return t.work(record.Impact{Scope: "proposal", ID: c.Proposal}, "")
}

func (t *draft) key(k record.NoteKey) notes.Key {
	return notes.Key{Study: refs.Study(t.r.Study), Branch: k.Branch, Node: k.Node}
}

func noteRef(k notes.Key, version int) record.Ref {
	return record.Ref{Kind: "note", File: notes.File(k, version), Version: version}
}

// moved tells the caller which version there is now.
func moved(e error) error {
	var c *notes.Conflict
	if errors.As(e, &c) {
		return fmt.Errorf("%w：%w", branch.ErrConflict, e)
	}
	return e
}

func (t *draft) text() error {
	c := t.r.Text
	source, target := t.key(c.SourceNote), t.key(c.TargetNote)
	if source.Node != target.Node || c.SourceVersion < 1 {
		return fmt.Errorf("%w：只能合入同一节点的笔记", branch.ErrInvalid)
	}
	if t.current.Run == "" {
		return fmt.Errorf("%w：这个研究还没有主线", branch.ErrInvalid)
	}
	if target.Branch != t.current.Branch {
		return &Moved{t.current}
	}
	from, e := notes.ReadLocked(t.Workspace(), source, c.SourceVersion)
	if e != nil {
		return e
	}
	old, e := notes.HistoryLocked(t.Workspace(), target)
	if e != nil {
		return e
	}
	var into []rune
	if n := len(old); c.TargetBaseVersion == n && n > 0 {
		into = []rune(old[n-1].Text)
		if e = t.input(noteRef(target, n)); e != nil {
			return e
		}
	}
	text := []rune(from.Text)
	if e = t.input(noteRef(source, c.SourceVersion)); e != nil {
		return e
	}
	w := notes.Write{Key: target, BaseVersion: c.TargetBaseVersion, Note: notes.Note{RequestID: t.r.RequestID, DecisionRequestID: t.r.RequestID}}
	if c.TargetBaseVersion == len(old) {
		inside := func(start, end, size int) bool { return 0 <= start && start <= end && end <= size }
		if !inside(c.SourceStart, c.SourceEnd, len(text)) || c.SourceStart == c.SourceEnd || !inside(c.TargetStart, c.TargetEnd, len(into)) ||
			c.Op != "insert" && c.Op != "replace" || (c.Op == "insert") != (c.TargetStart == c.TargetEnd) {
			return fmt.Errorf("%w：段落或目标范围", branch.ErrInvalid)
		}
		text = text[c.SourceStart:c.SourceEnd]
		w.Text = string(slices.Concat(into[:c.TargetStart], text, into[c.TargetEnd:]))
	}
	name, data, e := notes.PrepareLocked(t.Workspace(), w)
	if e != nil {
		return moved(e)
	}
	t.add(noteRef(target, w.BaseVersion+1), name, data)
	t.x.Text = c
	if e = t.passage(old, string(into[c.TargetStart:c.TargetEnd]), string(text)); e != nil {
		return e
	}
	return t.wording(target, c.Op, t.p.Passage.Before, t.p.Passage.After)
}

func (t *draft) mainline() error {
	c := t.r.Mainline
	if c.BaseVersion != t.current.Version {
		return &Moved{t.current}
	}
	if strings.TrimSpace(c.Scope) == "" {
		return fmt.Errorf("%w：主线范围", branch.ErrInvalid)
	}
	next, e := t.usable(c.Run)
	if e != nil {
		return e
	}
	if len(t.line) == 0 && t.current.Run != "" {
		// The implicit mainline becomes a point that a withdrawal can go back to.
		first := t.current
		first.Version = 1
		t.write(first)
	}
	next.Reason, next.Evidence, next.Scope = t.r.Reason, t.x.Evidence, c.Scope
	next.Version, next.BaseVersion = t.number(), c.BaseVersion
	t.write(next)
	t.x.Mainline = c
	if t.x.ExecutedBy, e = t.Executor(c.Run); e != nil {
		return e
	}
	if e = t.input(record.Ref{Kind: "run", ID: c.Run}); e != nil {
		return e
	}
	return t.turn(next)
}

// usable describes a run as the mainline of now, if new work may start from it.
func (t *draft) usable(run string) (Mainline, error) {
	f, e := t.Facts(run)
	if e == nil {
		e = t.Fit(f)
	}
	if e != nil {
		return Mainline{}, e
	}
	if f.Study != t.r.Study {
		return Mainline{}, fmt.Errorf("%w：运行%w", branch.ErrInvalid, errStudy)
	}
	return mainline(t.Dispatcher, f)
}

func (t *draft) number() int { return max(len(t.line), len(t.files)) + 1 }

func (t *draft) write(m Mainline) {
	m.At, m.DecisionRequestID = t.x.At, t.r.RequestID
	m.SHA256 = m.digest()
	data, _ := json.Marshal(m)
	name := record.MainlineFile(m.Study, m.Version)
	t.add(record.Ref{Kind: "mainline", File: name, Version: m.Version}, name, data)
}

// thought holds something that is no proposal, and so has no run and no work.
func (t *draft) thought() error {
	c := t.r.Hold
	target := record.Thought(t.r.Study, c.Target.Kind, c.Target.ID, c.Target.Version, c.Target.SHA256)
	if c.Proposal != "" || c.Target.File != "" && c.Target.File != target.File || t.r.Kind == record.Defer && strings.TrimSpace(c.ReopenCondition) == "" {
		return fmt.Errorf("%w：目标或重开条件", branch.ErrInvalid)
	}
	if c.Impact != (record.Impact{Scope: target.Kind, ID: target.ID}) {
		return fmt.Errorf("%w：影响范围", branch.ErrInvalid)
	}
	target, e := t.Pin(target)
	if e != nil {
		return e
	}
	// What lies there can be half of a change.
	half, e := (&refs.Journal{Root: t.Workspace()}).Unpublished(t.r.Study)
	if e != nil {
		return e
	}
	if half[target.File] {
		return branch.ErrStale
	}
	claim, e := target.Claim()
	if e != nil {
		return e
	}
	t.x.Inputs = append(t.x.Inputs, target)
	t.x.Hold = &record.Hold{Target: target, ClaimSHA256: claim, ReopenCondition: c.ReopenCondition, Impact: c.Impact}
	return nil
}

func (t *draft) hold() error {
	c := t.r.Hold
	if c.Target != nil {
		return t.thought()
	}
	p, e := t.Proposal(c.Proposal)
	if e != nil {
		return e
	}
	f, e := t.Facts(p.Base.Run)
	if e != nil {
		return e
	}
	if f.Study != t.r.Study {
		return fmt.Errorf("%w：提案%w", branch.ErrInvalid, errStudy)
	}
	if t.r.Kind == record.Defer && strings.TrimSpace(c.ReopenCondition) == "" {
		return fmt.Errorf("%w：暂缓需要重开条件", branch.ErrInvalid)
	}
	if e = t.reach(p, c.Impact); e != nil {
		return e
	}
	target, e := t.Pin(record.Ref{Kind: "proposal", ID: p.ID})
	if e != nil {
		return e
	}
	t.x.ProposedBy = p.CreatedBy
	t.x.Inputs = append(t.x.Inputs, target)
	if e = t.input(record.Ref{Kind: "run", ID: p.Base.Run, SHA256: p.Base.RunSHA256}); e != nil {
		return e
	}
	t.x.Hold = &record.Hold{Target: target, ClaimSHA256: p.Claim(), ReopenCondition: c.ReopenCondition, Impact: c.Impact}
	if e = t.work(c.Impact, "stop"); e != nil {
		return e
	}
	for _, w := range t.p.Work {
		t.x.Outputs = append(t.x.Outputs, record.Ref{Kind: "job", ID: w.Job, State: w.State})
	}
	return t.proposed(target, false)
}

// reach checks that a scope belongs to the proposal or to the study.
func (t *draft) reach(p *branch.Proposal, at record.Impact) error {
	switch at.Scope {
	case "proposal":
		if at.ID == p.ID {
			return nil
		}
	case "branch":
		if at.ID == p.ID || at.ID == p.Base.Branch {
			return nil
		}
	case "task":
		var of jobs.Task
		raw, e := t.Workspace().ReadFile("tasks/" + at.ID + "/task.json")
		if fs.ID(at.ID) && e == nil && json.Unmarshal(raw, &of) == nil {
			if same, e := of.SameStudy(jobs.Task{Study: t.r.Study.ID, Synthetic: jobs.KindOf(t.r.Study.Synthetic)}); same || e != nil {
				return e
			}
		}
	}
	return fmt.Errorf("%w：影响范围", branch.ErrInvalid)
}

// Awaiting is the state of a run request that an approval would still continue.
const Awaiting = "awaiting_authorization"

func (t *draft) state(j *jobs.Job) (string, error) {
	if open, e := t.Jobs().Approvable(j); open || e != nil {
		return Awaiting, e
	}
	return state(j), nil
}

func state(j *jobs.Job) string {
	s := j.Exec
	if j.Exec == "exited" {
		s += ":" + j.Outcome
	}
	if j.Waiting != "" {
		s += ":" + string(j.Waiting)
	}
	if j.StopRequested {
		s += ":stop_requested"
	}
	return s
}

// work lists what has not ended in a scope and what a decision does to it. Two
// scopes can have the same work, which is listed once.
func (t *draft) work(at record.Impact, effect string) error {
	listed := func(j *jobs.Job) bool {
		return slices.ContainsFunc(t.p.Work, func(w Work) bool { return w.Job == j.ID })
	}
	scope := record.Decision{Study: t.r.Study, Hold: &record.Hold{Impact: at}}
	list, e := t.Jobs().HeldLocked(scope)
	if e != nil {
		return e
	}
	for _, j := range slices.DeleteFunc(list, listed) {
		w := Work{Job: j.ID, Kind: j.Kind, Task: j.TaskID, State: state(j), Effect: "continue"}
		switch {
		case j.Exec == "unverified":
			w.Effect = "verify"
		case effect == "" && j.StopRequested || effect != "" && j.Passed():
			w.Effect = "stop"
		case effect != "":
			w.Effect = "block"
		default:
			if e = t.held(&w, j, ""); e != nil {
				return e
			}
		}
		t.p.Work = append(t.p.Work, w)
	}
	if list, e = t.Jobs().AwaitingLocked(scope); e != nil {
		return e
	}
	for _, j := range slices.DeleteFunc(list, listed) {
		w := Work{Job: j.ID, Kind: j.Kind, Task: j.TaskID, State: Awaiting, Effect: "continue"}
		if effect != "" {
			w.Effect = "block"
		} else if e = t.held(&w, j, ""); e != nil {
			return e
		}
		t.p.Work = append(t.p.Work, w)
	}
	return nil
}

// held corrects the effect on a job that another deferral or rejection than the
// given one still holds.
func (t *draft) held(w *Work, j *jobs.Job, but string) error {
	ids, e := t.Jobs().HeldByLocked(j)
	ids = slices.DeleteFunc(ids, func(id string) bool { return id == but })
	switch {
	case len(ids) > 0:
		w.Effect, w.HeldBy = "block", ids
	case errors.Is(e, jobs.ErrUnverified):
		w.Effect = "verify"
	default:
		return e
	}
	return nil
}

func (t *draft) withdraw() error {
	c := t.r.Withdraw
	target := t.log.Find(c.TargetDecision)
	if target == nil {
		return fmt.Errorf("%w：决定 %s", os.ErrNotExist, c.TargetDecision)
	}
	if target.Kind == record.Withdraw {
		return ErrFinal
	}
	if by := t.log.WithdrawnBy(target.ID); by != "" {
		return fmt.Errorf("%w：已由 %s 撤回", branch.ErrConflict, by)
	}
	t.x.Withdraw = &record.Withdrawal{TargetDecision: target.ID, Carried: []record.Item{}, NotCarried: []record.Item{}}
	if e := t.input(record.Ref{Kind: "decision", ID: target.ID}); e != nil {
		return e
	}
	back := map[string]func(*record.Decision) error{record.AdoptText: t.revertText, record.Mainline: t.revertMainline}[target.Kind]
	if (back != nil) != (c.FromPoint != nil) {
		return fmt.Errorf("%w：历史点", branch.ErrInvalid)
	}
	if back != nil {
		if e := back(target); e != nil {
			return e
		}
		t.later(target, *c.FromPoint)
		return nil
	}
	t.later(target, 0)
	if target.Hold != nil {
		if e := t.resume(target); e != nil {
			return e
		}
		if target.Hold.Target.Kind != "proposal" {
			return nil
		}
		return t.proposed(target.Hold.Target, true)
	}
	t.x.Withdraw.NotCarried = append(t.x.Withdraw.NotCarried, record.Item{Ref: *target.Output("adoption")})
	if e := t.work(record.Impact{Scope: "proposal", ID: target.Exception.Proposal}, ""); e != nil {
		return e
	}
	f, e := t.onRecord(target.Input("run"))
	if e != nil {
		return e
	}
	if f != nil && f.Origin != nil {
		return t.made(f.Origin, true)
	}
	// Without the run nobody can tell which preview it was.
	p, e := t.known(target.Input("proposal"))
	if e != nil {
		return e
	}
	return t.causes(target.Exception.Proposal, p, nil, true)
}

// revertText writes the note again as it was at an earlier version. What was
// written since then is listed, so that the researcher can take it in again.
func (t *draft) revertText(target *record.Decision) error {
	key, point := t.key(target.Text.TargetNote), *t.r.Withdraw.FromPoint
	vs, e := notes.HistoryLocked(t.Workspace(), key)
	if e != nil {
		return e
	}
	adopted := target.Output("note").Version
	if len(vs) < adopted {
		return record.ErrDamaged
	}
	if point < 0 || point >= adopted {
		return fmt.Errorf("%w：历史点须早于合入的版本 %d", branch.ErrInvalid, adopted)
	}
	text := ""
	w := t.x.Withdraw
	w.FromPoint = &record.Ref{Kind: "note"} // before the first version
	if point > 0 {
		text = vs[point-1].Text
		ref, e := t.Pin(noteRef(key, point))
		if e != nil {
			return e
		}
		w.FromPoint = &ref
		w.Carried = append(w.Carried, record.Item{Ref: ref})
	}
	before := text
	for _, v := range vs[point:] {
		ref, e := t.Pin(noteRef(key, v.Version))
		if e != nil {
			return e
		}
		w.NotCarried = append(w.NotCarried, record.Item{Ref: ref, Edit: difference(before, v.Text)})
		before = v.Text
	}
	name, data, e := notes.PrepareLocked(t.Workspace(), notes.Write{Key: key, BaseVersion: len(vs), Note: notes.Note{Text: text, RequestID: t.r.RequestID, DecisionRequestID: t.r.RequestID}})
	if e != nil {
		return moved(e)
	}
	if e = t.input(noteRef(key, len(vs))); e != nil {
		return e
	}
	t.add(noteRef(key, len(vs)+1), name, data)
	change := difference(before, text)
	return t.wording(key, "withdraw", change.Removed, change.Added)
}

func (t *draft) revertMainline(target *record.Decision) error {
	point := *t.r.Withdraw.FromPoint
	if point < 1 || point > len(t.line) || point == target.Output("mainline").Version {
		return fmt.Errorf("%w：历史点", branch.ErrInvalid)
	}
	old := t.line[point-1]
	if _, e := t.usable(old.Run); e != nil {
		return e // also if the run is not what its receipt says
	}
	w := t.x.Withdraw
	for _, m := range t.line[point-1:] {
		ref, e := t.Pin(record.Ref{Kind: "mainline", File: record.MainlineFile(m.Study, m.Version), Version: m.Version})
		if e != nil {
			return e
		}
		if m.Version == point {
			w.FromPoint = &ref
			w.Carried = append(w.Carried, record.Item{Ref: ref})
		} else {
			w.NotCarried = append(w.NotCarried, record.Item{Ref: ref})
		}
	}
	next := old
	next.Reason, next.Evidence, next.FromVersion = t.r.Reason, merge(old.Evidence, t.x.Evidence...), point
	next.Version, next.BaseVersion = t.number(), t.current.Version
	t.write(next)
	if e := t.input(record.Ref{Kind: "run", ID: old.Run, SHA256: old.RunSHA256}); e != nil {
		return e
	}
	return t.turn(next)
}

// resume lists the work that a deferral stopped or kept from starting, as it is
// now. Nothing goes on by itself.
func (t *draft) resume(target *record.Decision) error {
	before, ids := map[string]string{}, []string{}
	for _, ref := range target.Outputs {
		before[ref.ID] = ref.State
		ids = append(ids, ref.ID)
	}
	// A request can also have come in since.
	list, e := t.Jobs().AwaitingLocked(*target)
	if e != nil {
		return e
	}
	for _, j := range list {
		if !slices.Contains(ids, j.ID) {
			ids = append(ids, j.ID)
		}
	}
	for _, id := range ids {
		j, e := t.Jobs().Get(id)
		if e != nil {
			return e
		}
		w := Work{Job: j.ID, Kind: j.Kind, Task: j.TaskID, Before: before[id]}
		if w.State, e = t.state(j); e != nil {
			return e
		}
		if w.Effect, e = t.after(j, w.State); e != nil {
			return e
		}
		if w.Effect == "resume" {
			if e = t.held(&w, j, target.ID); e != nil {
				return e
			}
		}
		t.p.Work = append(t.p.Work, w)
	}
	return nil
}

// after tells what is left of a job once nothing holds it any more. Only work that
// a deferral cut short or refused can be taken up again, and not what ended for
// another cause or for one that nobody can tell.
func (t *draft) after(j *jobs.Job, state string) (string, error) {
	switch {
	case j.Exec == "unverified":
		return "verify", nil
	case state == Awaiting:
		return "resume", nil
	case !j.Terminal() && j.StopRequested:
		return "stop", nil // the request to stop stands
	}
	ended, e := t.Jobs().Ended(j.TaskID)
	held := j.Cause != nil && j.Cause.Kind == jobs.CauseHeld
	if ended || j.Terminal() && (!held || j.Resolution != nil || j.Outcome == "succeeded") {
		return "ended", e
	}
	return "resume", e
}

// later lists the decisions since the target, and those whose version is not
// among what is taken along.
func (t *draft) later(target *record.Decision, point int) {
	kind := map[string]string{record.AdoptText: "note", record.Mainline: "mainline"}[target.Kind]
	mine, after := target.Output(kind), false
	for _, x := range t.log {
		if x.ID == target.ID {
			after = true
			continue
		}
		if t.log.WithdrawnBy(x.ID) != "" {
			continue
		}
		l := Later{Decision: x.ID, Kind: x.Kind, At: x.At, Reason: x.Reason, Outputs: x.Outputs, Fate: "kept"}
		if out := x.Output(kind); mine != nil && out != nil && sameFile(*mine, *out) && out.Version > point {
			l.Fate = "replaced"
		}
		if after || l.Fate == "replaced" {
			t.p.Later = append(t.p.Later, l)
		}
	}
}

func sameFile(a, b record.Ref) bool {
	dir := func(r record.Ref) string { return r.File[:strings.LastIndex(r.File, "/")+1] }
	return dir(a) == dir(b)
}
