package serve

import (
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	decided "github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// What the researcher decides. A decision keeps its own request, so a repeated one
// gets the same decision, and what became of it since.
var decisionRoutes = []route{
	{"POST", "decisions/preview", (*visit).previewDecision},
	{"POST", "decisions", (*visit).decide},
	{"GET", "decisions", (*visit).decided},
	{"GET", "history", (*visit).history},
	{"GET", "mainline", (*visit).mainline},
}

// deciding gives f a dispatcher of its own. It holds dispatch.lock for a whole
// decision, and other requests go on meanwhile.
func (d *desk) deciding(f func(*branch.Dispatcher) error) error {
	b, e := branch.Open(d.runs, d.work.Name())
	if e != nil {
		return e
	}
	defer b.Close()
	return f(b)
}

func (c *visit) decisionAsked() (in decided.Request, e error) {
	if !input(c.body, &in) {
		return in, lineage.ErrBadRequest
	}
	return in, stated(c.body)
}

func (c *visit) previewDecision() (any, error) {
	in, e := c.decisionAsked()
	if e != nil {
		return nil, e
	}
	var p *decided.Preview
	e = c.deciding(func(b *branch.Dispatcher) (e error) {
		p, e = decided.Examine(b, in)
		return undecided(b, in, e)
	})
	return p, e
}

func (c *visit) decide() (any, error) {
	in, e := c.decisionAsked()
	if e != nil {
		return nil, e
	}
	var made decided.State
	e = c.deciding(func(b *branch.Dispatcher) error {
		x, e := decided.Decide(b, in)
		if e != nil {
			return undecided(b, in, e)
		}
		made.Decision = *x
		log, e := record.All(b.Workspace())
		made.WithdrawnBy = log.WithdrawnBy(x.ID)
		return e
	})
	if e != nil {
		return nil, e
	}
	if made.Hold != nil && made.WithdrawnBy == "" {
		c.recall(made.Decision)
	}
	return map[string]any{"decision": made}, nil
}

// recall tells the services about their work that a deferral asked to stop.
func (c *visit) recall(x record.Decision) {
	for _, ref := range x.Outputs {
		if ref.Kind != "job" {
			continue
		}
		if j, e := c.s.Get(ref.ID); e == nil && j.Kind == "yuki" && delegated(j.TaskID) {
			c.callOff(j, x.RequestID)
		}
	}
}

// undecided puts a refusal of the decision package into words.
func undecided(b *branch.Dispatcher, in decided.Request, e error) error {
	var (
		stale *decided.Stale
		moved *decided.Moved
		note  *notes.Conflict
	)
	no := func(status int, code, text string, more map[string]any) error {
		return &told{e, status, code, text, more}
	}
	switch {
	case e == nil:
		return nil
	case errors.As(e, &stale):
		return no(409, "preview_stale", "预览之后情况变了，还没有作出决定。请核对新的预览，再确认一次", map[string]any{"preview": stale.Preview})
	case errors.As(e, &moved):
		return no(409, "moved", "主线在这期间已经改变，还没有作出决定。请先看现在的主线，再重新预览", map[string]any{"latest": moved.Latest})
	case errors.As(e, &note):
		return no(409, "conflict", "目标笔记已有更新的版本，还没有作出决定。请在现在的版本里重新选择位置，再预览", map[string]any{"latest": note.Latest})
	case errors.Is(e, jobs.ErrHeld), errors.Is(e, record.ErrDamaged):
		return e
	case errors.Is(e, decided.ErrFinal):
		return no(409, "final", "撤回本身不能再撤回。要恢复原来的决定，请照常预览并另作一份新的决定", nil)
	case errors.Is(e, branch.ErrConflict) && errors.Is(e, branch.ErrInvalid):
		return no(409, "preview_stale", "预览之后情况变了，这个决定已不能照原样成立。请重新选择并预览", nil)
	case errors.Is(e, branch.ErrConflict):
		if in.Withdraw != nil {
			log, bad := record.All(b.Workspace())
			if by := log.WithdrawnBy(in.Withdraw.TargetDecision); bad == nil && by != "" && by != record.ID(in.RequestID) {
				return no(409, "withdrawn", "这个决定已经撤回过，不需要再撤回一次", map[string]any{"withdrawn_by": by})
			}
		}
		return no(409, "conflict", "这个请求编号已用于另一份内容，或已从另一个入口送出。请用新的请求编号重新提交", nil)
	case errors.Is(e, branch.ErrInvalid):
		// Only the part that the package wrote itself: what it met may name files.
		if parts := strings.Split(e.Error(), "："); len(parts) > 1 {
			return no(400, "bad_request", "请求内容无效："+parts[1], nil)
		}
	}
	return e
}

func (c *visit) decided() (any, error) {
	s, e := c.studyAsked(c.r.URL.Query().Get("study"))
	if e != nil {
		return nil, e
	}
	var list []decided.State
	e = c.deciding(func(b *branch.Dispatcher) (e error) {
		list, e = decided.List(b, s)
		return e
	})
	return map[string]any{"decisions": list}, e
}

func (c *visit) history() (any, error) {
	object := c.r.URL.Query().Get("object")
	entries := []decided.Entry{}
	e := c.deciding(func(b *branch.Dispatcher) error {
		list, e := decided.History(b, object)
		entries = append(entries, list...)
		return undecided(b, decided.Request{}, e)
	})
	if e != nil {
		return c.bench.Shown.Said("task", About{}, nil, because(c.work, e))
	}
	of, e := c.ownersOf(object, entries)
	if e != nil {
		return nil, e
	}
	// The object itself knows best. Otherwise it is the only study that is known.
	mine, known := c.itself(object), slices.DeleteFunc(slices.Clone(of), func(s *record.Study) bool { return s == nil })
	if mine == nil && len(known) == 1 {
		mine = known[0]
	}
	if mine != nil {
		if e = c.asksFor(*mine); e != nil {
			return nil, e
		}
	}
	var study About // any: they are of several studies, or nobody can tell
	if len(of) == 1 && of[0] != nil {
		study = Whole(refs.Study(*of[0]))
	}
	return c.bench.Shown.Said("task", study, map[string]any{"object": object, "entries": entries}, nil)
}

// itself is the study of an object that belongs to one, if that can be told.
func (c *visit) itself(object string) *record.Study {
	switch kind, id, _ := strings.Cut(object, ":"); kind {
	case "run":
		return c.owner(id)
	case "mainline", "note":
		dir, _, _ := strings.Cut(id, "/")
		if s, ok := record.StudyOf(dir); ok {
			return &s
		}
	}
	return nil
}

// ownersOf lists the studies that a history is about. One that cannot be told is nil.
func (c *visit) ownersOf(object string, entries []decided.Entry) (out []*record.Study, e error) {
	add := func(s *record.Study) {
		if !slices.ContainsFunc(out, func(old *record.Study) bool { return old == nil && s == nil || old != nil && s != nil && *old == *s }) {
			out = append(out, s)
		}
	}
	runs := map[string]bool{}
	if id, ok := strings.CutPrefix(object, "run:"); ok {
		runs[id] = true
	} else if s := c.itself(object); s != nil {
		add(s)
	}
	log, e := record.All(c.work)
	if e != nil {
		return nil, e
	}
	for _, x := range entries {
		if x.Run != "" {
			runs[x.Run] = true
		}
		for _, ref := range slices.Concat(x.Inputs, x.Outputs, x.Evidence) {
			if ref.Kind == "run" {
				runs[ref.ID] = true
			}
		}
		if x.Object.Kind != "decision" {
			continue
		}
		var s *record.Study
		if made := log.Find(x.Object.ID); made != nil && made.Study.ID != "" {
			s = &made.Study
		}
		add(s)
	}
	for id := range runs {
		add(c.owner(id))
	}
	if len(out) == 0 {
		add(nil)
	}
	return out, nil
}

func (c *visit) mainline() (any, error) {
	s, e := c.studyAsked(c.r.URL.Query().Get("study"))
	if e != nil {
		return nil, e
	}
	var current *decided.Mainline
	versions := []decided.Mainline{}
	e = c.deciding(func(b *branch.Dispatcher) error {
		now, all, e := decided.Mainlines(b, s)
		if now.Run != "" {
			current = &now
		}
		versions = append(versions, all...)
		return e
	})
	return map[string]any{"current": current, "versions": versions}, e
}

type holding struct {
	ID              string `json:"id"`
	Kind            string `json:"kind"`
	Reason          string `json:"reason"`
	ReopenCondition string `json:"reopen_condition"`
	DecidedBy       string `json:"decided_by"`
	At              string `json:"at"`
	WithdrawnBy     string `json:"withdrawn_by,omitempty"`
}

// because adds to a refusal by a deferral or a rejection which one it was and why.
func because(work *os.Root, e error) error {
	var by *jobs.Held
	if !errors.As(e, &by) {
		return e
	}
	list := []holding{}
	log, bad := record.All(work)
	for _, id := range by.Decisions {
		h := holding{ID: id}
		if x := log.Find(id); bad == nil && x != nil && x.Hold != nil {
			h = holding{x.ID, x.Kind, x.Reason, x.Hold.ReopenCondition, x.DecidedBy, x.At, log.WithdrawnBy(id)}
		}
		list = append(list, h)
	}
	open := slices.IndexFunc(list, func(h holding) bool { return h.WithdrawnBy == "" })
	text := "这个请求提出时，它的方向正被暂缓或否决，所以没有执行。那个决定已经撤回，请用新的请求编号重新提出"
	if open >= 0 {
		text = map[string]string{record.Defer: "研究者已暂缓这个方向", record.Reject: "研究者已否决这个方向"}[list[open].Kind]
		if text == "" {
			text = "研究者已暂缓或否决这个方向"
		} else {
			text += "，理由：" + list[open].Reason
		}
		text += "。要继续，请先撤回这个决定，再用新的请求编号重新提出"
	}
	return &told{e, 409, "held", text, map[string]any{"decisions": list}}
}

// onHold lets a deferral show in a task as soon as it is made, and no longer than
// it is in force.
func (c *visit) onHold(task string, st agent.State) agent.State {
	switch st.State {
	case "running", "stopped", "taken_over", "completed", "unverified":
		return st
	}
	now, e := c.Held(task)
	switch {
	case e != nil && explain(e) != nil:
		return agent.State{State: "blocked", Detail: describe(e)}
	case now.State != "":
		return now
	case st.State == "held":
		return agent.State{State: "idle", Detail: "暂缓或否决已撤回。需要时可以让任务继续，它不会自动重新开始"}
	}
	return st
}
