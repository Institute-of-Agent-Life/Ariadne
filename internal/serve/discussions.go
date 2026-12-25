package serve

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// What the researcher says to a model about materials. The whole request is kept
// before anything else happens. Each later step finds what it would write by the
// ids in that request, so an interrupted request goes on when it comes again.
var discussionRoutes = []route{
	{"GET", "discussions", (*visit).discussions},
	{"POST", "discussions", (*visit).discuss},
	{"GET", "discussions/*", (*visit).discussion},
	{"POST", "discussions/*/messages", (*visit).say},
	{"GET", "discussions/*/materials", (*visit).material},
}

// remark is a message of the researcher as it was asked for. Nothing in it changes
// afterwards.
type remark struct {
	Schema    string            `json:"schema"`
	Digest    string            `json:"sha256"` // of all the rest
	RequestID string            `json:"request_id"`
	TaskID    string            `json:"task_id"`
	MessageID string            `json:"message_id"`
	SHA256    string            `json:"request_sha256"`
	At        string            `json:"at"`
	Text      string            `json:"text"`
	Executor  string            `json:"executor"`
	Channel   string            `json:"channel"`
	Selection session.Selection `json:"selection"`
	Study     record.Study      `json:"study"`
	Pos       session.Position  `json:"pos"`
	// Materials is the version that this message is about. Items are set if it is
	// the first to have them.
	Materials int             `json:"materials"`
	Items     []agent.Kept    `json:"items"`
	Request   json.RawMessage `json:"request"`
}

type discussionRequest struct {
	RequestID string            `json:"request_id"`
	Selection session.Selection `json:"selection"`
	Channel   string            `json:"channel"`
	Executor  string            `json:"executor"` // as the researcher saw it behind the channel
	Fields    fields            `json:"fields"`
	Materials []agent.Material  `json:"materials"`
	Question  string            `json:"question"`
	By        string            `json:"by"`
	Limits    agent.Limits      `json:"limits"`
}

type messageRequest struct {
	RequestID string            `json:"request_id"`
	Text      string            `json:"text"`
	Pos       *session.Position `json:"pos"`
	// Materials replace those of the version that the researcher saw.
	Materials     []agent.Material `json:"materials"`
	MaterialsBase int              `json:"materials_base"`
}

const usualTurns = 20

func remarksDir(task string) string { return "discussions/" + task + "/messages" }

func (d *desk) remark(name string) (*remark, error) {
	raw, e := d.work.ReadFile(name)
	if e != nil {
		return nil, e
	}
	var x remark
	if e = json.Unmarshal(raw, &x); e != nil || !x.valid() || name != agent.OpeningFile(x.RequestID) && name != remarksDir(x.TaskID)+"/"+x.RequestID+".json" || !x.asIn(name == agent.OpeningFile(x.RequestID)) {
		return nil, agent.Broken(name, "", e)
	}
	return &x, nil
}

// file is where a message lies. The first one brought the first materials.
func (x *remark) file() string {
	if x.Materials == 1 && x.Items != nil {
		return agent.OpeningFile(x.RequestID)
	}
	return remarksDir(x.TaskID) + "/" + x.RequestID + ".json"
}

func (x remark) digest() string { x.Digest = ""; return versionfs.Digest(x) }

func (x *remark) valid() bool {
	return x.Schema == "ariadne.discussion-message/v1" && x.RequestID != "" && x.MessageID == x.RequestID && x.TaskID != "" && x.Text != "" && x.Channel != "" && x.Executor != "" &&
		x.Selection.ID != "" && x.Study.ID != "" && x.Pos.Place.Run != "" && x.Materials > 0 && !x.when().IsZero() && x.Digest == x.digest()
}

// asIn reports that a message says what its request asked for.
func (x *remark) asIn(opening bool) bool {
	var asked []agent.Material
	if opening {
		var in discussionRequest
		if !input(x.Request, &in) || x.SHA256 != versionfs.Meaning(in) || in.RequestID != x.RequestID || strings.TrimSpace(in.Question) != x.Text || in.Channel != x.Channel || !same(in.Selection, x.Selection) || x.Materials != 1 || in.Materials == nil {
			return false
		}
		asked = in.Materials
	} else {
		var in messageRequest
		if !input(x.Request, &in) || x.SHA256 != versionfs.Meaning(in) || in.RequestID != x.RequestID || strings.TrimSpace(in.Text) != x.Text || in.Materials != nil && x.Materials != in.MaterialsBase+1 {
			return false
		}
		asked = in.Materials
	}
	for i, m := range asked {
		if len(asked) != len(x.Items) || !x.Items[i].Sound() {
			return false
		}
		if m.SHA256 = cmp.Or(m.SHA256, x.Items[i].SHA256); m != x.Items[i].Material {
			return false
		}
	}
	return len(asked) == len(x.Items)
}

func (x *remark) when() time.Time {
	t, _ := time.Parse(time.RFC3339Nano, x.At) // whose digits do not sort as text
	return t
}

// earlier returns the message of an earlier request with this id, or nil. Requests are
// compared by what they say: a window can write back differently what it is shown.
func (c *visit) earlier(name, request string) (*remark, error) {
	x, e := c.remark(name)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e == nil && x.SHA256 != request {
		return nil, tell(409, "conflict", "这个请求编号已用于另一段内容，那一段原样保留。请用新的请求编号发送这一段", nil)
	}
	return x, e
}

func (c *visit) discuss() (any, error) {
	var in discussionRequest
	if !input(c.body, &in) || !plainID.MatchString(in.RequestID) || in.Selection.ID == "" {
		return nil, lineage.ErrBadRequest
	}
	name := agent.OpeningFile(in.RequestID)
	x, e := c.earlier(name, versionfs.Meaning(in))
	if e != nil {
		return nil, e
	}
	if x != nil {
		if e = c.asksFor(x.Study); e != nil {
			return nil, e
		}
		defer c.speaks(x.TaskID)()
		return c.opened(x)
	}
	if e = c.storable(in.Channel, c.body); e != nil {
		return nil, e
	}
	if x, e = c.opening(in); e != nil {
		return nil, e
	}
	if e = c.asksFor(x.Study); e != nil {
		return nil, e
	}
	defer c.speaks(x.TaskID)()
	if x, e = c.keepRemark(name, x); e != nil {
		return nil, e
	}
	return c.opened(x)
}

// speaks lets the messages of a discussion pass one after the other, from before one is
// kept until it is handed over. What another one finds unsent was left behind.
func (c *visit) speaks(task string) (release func()) { return c.wait("discussion " + task) }

// opened sends the first message. Its request names no study, so the results in the
// answer are written down here.
func (c *visit) opened(x *remark) (any, error) {
	v, e := c.send(x)
	return c.bench.Shown.Said("task", Whole(refs.Study(x.Study)), v, e)
}

// storable refuses to keep anything with the credential of the channel that it is
// meant for. A refusal afterwards would leave the credential in the workspace.
func (c *visit) storable(channel string, content []byte) error {
	s, e := c.settings(channel)
	if t, bad := c.tool(channel); bad == nil {
		s, e = model.Settings{Credential: t.Credential}, nil
	}
	if e == nil {
		e = agent.Storable(s, content)
	}
	if errors.Is(e, egress.ErrRestricted) {
		return &told{e, 403, "restricted", "内容里有这个通道的访问凭据，所以没有保存，也没有送出。请删去凭据再试", nil}
	}
	return e
}

// asRequest is the task behind a discussion.
func (c *visit) asRequest(in discussionRequest, study, base string) (agent.Request, error) {
	s, e := c.settings(in.Channel)
	if in.Limits.Turns == 0 {
		in.Limits.Turns = usualTurns
	}
	return agent.Request{RequestID: in.RequestID, Settings: s, Study: study, Base: base, Fields: egress.Fields(in.Fields), Selection: in.Selection.ID, Goal: strings.TrimSpace(in.Question), By: strings.TrimSpace(in.By), Limits: in.Limits, Executor: in.Executor}, e
}

// opening fixes everything that the first message of a discussion is about.
func (c *visit) opening(in discussionRequest) (*remark, error) {
	s, raw, e := c.picks.load(in.Selection.ID)
	if errors.Is(e, errDamaged) {
		return nil, tell(409, "damaged", "选区的记录损坏，或没有写明属于真实研究还是合成研究，没有送出。请重新选取", nil)
	}
	if e != nil {
		return nil, e
	}
	if digest(string(raw)) != in.Selection.SHA256 {
		return nil, tell(409, "selection_changed", "选区和你看到的不同，没有送出。请重新核对选区", nil)
	}
	q, e := c.asRequest(in, s.Context.Study, s.Context.Run)
	if e != nil {
		return nil, e
	}
	items, e := c.take(q.Base, in.Materials)
	if e != nil {
		return nil, e
	}
	task, fp, e := c.Plan(q)
	if e != nil {
		return nil, e
	}
	sum, e := c.sealed(s.Context.Run)
	if e != nil {
		return nil, e
	}
	place := session.Place{Branch: s.Context.Branch, Run: s.Context.Run, RunSHA256: sum, Map: s.Context.Map, Object: session.Object{Kind: "selection", ID: s.ID, Version: in.Selection.SHA256}, Context: s.Context}
	place.Context.Object = lineage.Object{Kind: "selection", ID: s.ID}
	if place.Context.Sample == nil {
		place.Context.Sample = []string{}
	}
	id := in.RequestID
	return &remark{RequestID: id, TaskID: task, MessageID: id, Text: q.Goal, Executor: fp, Channel: in.Channel, Selection: in.Selection, Study: record.Study{ID: s.Context.Study, Synthetic: *s.Synthetic},
		Pos:       session.Position{Place: place, Viewport: session.Viewport{Map: place.Map, Zoom: 1}, Filters: map[string]json.RawMessage{}, Breakpoint: &task, Version: 1, Discussion: &session.Discussion{TaskID: task, MessageID: &id}},
		Materials: 1, Items: items, SHA256: versionfs.Meaning(in), Request: c.body}, nil
}

func (d *desk) sealed(run string) (string, error) {
	v, e := baseline.OpenVerified(filepath.Join(d.runs, run))
	if e != nil {
		return "", e
	}
	defer v.Close()
	return v.RunSHA256(), nil
}

// take reads the materials of a request, and says what is wrong with them.
func (c *visit) take(base string, list []agent.Material) ([]agent.Kept, error) {
	items, e := c.Take(base, list)
	if errors.Is(e, agent.ErrInvalid) {
		return nil, tell(400, "bad_request", strings.ReplaceAll(e.Error(), agent.ErrInvalid.Error()+"：", ""), nil)
	}
	return items, e
}

// keepRemark stores a message. Of two requests with one id the first one counts, and
// the other is not compared with what that one changed.
func (c *visit) keepRemark(name string, x *remark) (*remark, error) {
	x.Schema, x.At = "ariadne.discussion-message/v1", time.Now().UTC().Format(time.RFC3339Nano)
	x.Digest = x.digest()
	kept, e := json.Marshal(x)
	if e == nil {
		e = c.storable(x.Channel, kept)
	}
	if e != nil {
		return nil, e
	}
	var old *remark
	e = c.s.Locked(func() (e error) {
		if old, e = c.earlier(name, x.SHA256); old != nil || e != nil {
			return e
		}
		if name == agent.OpeningFile(x.RequestID) {
			e = c.unused(x.TaskID)
		} else if x.Items != nil {
			e = c.nextMaterials(x)
		}
		if e != nil {
			return e
		}
		return c.s.CreateLocked(name, x)
	})
	if old != nil || e != nil {
		return old, e
	}
	return x, c.s.Boundary("discussion-requested")
}

// unused refuses the id of a task that is there already. If that is a discussion,
// what opened it is lost.
func (c *visit) unused(task string) error {
	if _, e := c.work.Lstat("tasks/" + task); errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if talk, e := c.Discusses(task); talk || e != nil && !errors.Is(e, os.ErrNotExist) {
		return errors.Join(record.ErrDamaged, e)
	}
	return occupied()
}

func occupied() error {
	return tell(409, "conflict", "这个请求编号已用于另一项任务，这段讨论没有送出。请用新的请求编号重新发起", nil)
}

// nextMaterials refuses materials that replace others than the researcher saw. A
// version that an interrupted message asked for is written first.
func (c *visit) nextMaterials(x *remark) error {
	list, e := c.remarks(x.TaskID)
	if e != nil {
		return e
	}
	for _, old := range list {
		if e = c.writeMaterials(old); e != nil {
			return e
		}
	}
	now, e := c.Materials(x.TaskID)
	if e == nil && len(now) != x.Materials-1 {
		return tell(409, "conflict", "材料在这期间已经改变，没有送出。请核对现在的材料，再用新的请求编号发送", map[string]any{"latest": last(now)})
	}
	return e
}

func last(list []agent.Materials) *agent.Materials {
	if len(list) == 0 {
		return nil
	}
	return &list[len(list)-1]
}

// given is the version of the materials that a message brought.
func (x *remark) given() agent.Materials {
	return agent.Materials{Schema: "ariadne.materials/v1", TaskID: x.TaskID, Version: x.Materials, RequestID: x.RequestID, At: x.At, Items: x.Items}
}

// writeMaterials runs under dispatch.lock.
func (d *desk) writeMaterials(x *remark) error {
	if x.Items == nil {
		return nil
	}
	name := agent.MaterialsFile(x.TaskID, x.Materials)
	e := d.s.CreateLocked(name, x.given())
	if !errors.Is(e, os.ErrExist) {
		return e
	}
	var old agent.Materials
	if e = d.stored(name, &old); e != nil || !same(old, x.given()) {
		return agent.Broken(name, "", e)
	}
	return nil
}

func (c *visit) say() (any, error) {
	var in messageRequest
	if !input(c.body, &in) || !plainID.MatchString(in.RequestID) || strings.TrimSpace(in.Text) == "" {
		return nil, lineage.ErrBadRequest
	}
	defer c.speaks(c.id)()
	list, e := c.remarks(c.id)
	if e != nil {
		return nil, e
	}
	first := list[0]
	if e = c.asksFor(first.Study); e != nil {
		return nil, e
	}
	name := remarksDir(c.id) + "/" + in.RequestID + ".json"
	x, e := c.earlier(name, versionfs.Meaning(in))
	if e != nil {
		return nil, e
	}
	if x != nil {
		return c.send(x)
	}
	if first.RequestID == in.RequestID {
		return nil, jobs.ErrConflict
	}
	if e = c.storable(first.Channel, c.body); e != nil {
		return nil, e
	}
	if x, e = c.reply(first, in); e != nil {
		return nil, e
	}
	if x, e = c.keepRemark(name, x); e != nil {
		return nil, e
	}
	return c.send(x)
}

// reply fixes what a later message of a discussion is about.
func (c *visit) reply(first *remark, in messageRequest) (*remark, error) {
	was, e := c.talk(first.TaskID)
	if e != nil {
		return nil, e
	}
	for _, m := range was.Messages { // the model reads them in order
		if m.State == "unsent" {
			said := []rune(m.Text)
			return nil, tell(409, "unsent", "较早的发言「"+string(said[:min(len(said), 40)])+"」还没有送出，请先补发它", map[string]any{"message_id": m.ID})
		}
	}
	id := in.RequestID
	x := &remark{RequestID: id, TaskID: first.TaskID, MessageID: id, Text: strings.TrimSpace(in.Text), Executor: first.Executor, Channel: first.Channel, Selection: first.Selection, Study: first.Study, Pos: first.Pos, Materials: len(was.Materials), SHA256: versionfs.Meaning(in), Request: c.body}
	if in.Materials != nil {
		if x.Items, e = c.take(first.Pos.Place.Run, in.Materials); e != nil {
			return nil, e
		}
		if x.Materials = in.MaterialsBase + 1; x.Materials < 2 {
			return nil, lineage.ErrBadRequest
		}
	}
	start, end := 0, 0
	if p := in.Pos; p != nil {
		if p.Discussion != nil {
			start, end = p.Discussion.Start, p.Discussion.End
		}
		if p.Breakpoint != nil {
			x.Pos = *p
		}
	}
	if e = c.placed(x.Study, &x.Pos.Place); e != nil {
		return nil, e
	}
	x.Pos.Discussion = &session.Discussion{TaskID: first.TaskID, MessageID: &id, Start: start, End: end}
	return x, nil
}

func (v *discussionView) sent(message string) bool {
	return slices.ContainsFunc(v.Messages, func(m messageView) bool { return m.ID == message && m.State == "sent" })
}

// send takes the steps after the request that are still missing, and none if the model
// has the message. The answer says how things stand now.
func (c *visit) send(x *remark) (any, error) {
	v, e := c.talk(x.TaskID)
	if e != nil {
		return nil, e // nothing goes out of a discussion that is damaged
	}
	if v.sent(x.MessageID) {
		return map[string]any{"discussion": v, "message_id": x.MessageID}, nil
	}
	said, e := c.deliver(x)
	if e == nil {
		e = c.answer(x.TaskID, said.ID)
	}
	if errors.Is(e, errClosing) {
		return nil, e
	}
	var bad error
	if v, bad = c.talk(x.TaskID); bad != nil {
		return nil, errors.Join(e, bad)
	}
	if e != nil {
		_, cause := status(because(c.work, e))
		return nil, &told{e, 409, "unsent", "这条发言已保存，但没有送出：" + c.why(e), map[string]any{"discussion": v, "message_id": x.MessageID, "cause": cause}}
	}
	return map[string]any{"discussion": v, "message_id": x.MessageID}, nil
}

// answer has the model look at what was said, also past the last turn if that was
// refused or failed. A message that was sent meanwhile moves nothing.
func (c *visit) answer(task, said string) error {
	turns, e := c.Turns(task)
	if e != nil {
		return e
	}
	last := ""
	for _, x := range turns {
		if last = x.JobID; slices.Contains(x.Inputs, said) && x.Sent() {
			return nil
		}
	}
	c.engine.drive(task, last)
	return nil
}

// why says in words what keeps a message from being sent.
func (c *visit) why(e error) string {
	if errors.Is(e, agent.ErrAccess) {
		return "这个通道还没有通过能力测试。请先完成通道检查，再发送"
	}
	e = because(c.work, e)
	if t := explain(e); t != nil {
		return t.text
	}
	return describe(e)
}

func (c *visit) deliver(x *remark) (said agent.Input, e error) {
	site := c.site(x.Study)
	step := func(name string, do func() error) error {
		if e := do(); e != nil {
			return e
		}
		return c.s.Boundary("discussion-" + name)
	}
	if x.Materials == 1 && x.Items != nil {
		var in discussionRequest
		if json.Unmarshal(x.Request, &in) != nil {
			return said, record.ErrDamaged
		}
		q, e := c.asRequest(in, x.Study.ID, x.Pos.Place.Run)
		if e != nil {
			return said, e
		}
		q.Executor = x.Executor
		if e = step("task", func() error { _, e := c.Discuss(q); return e }); e != nil {
			return said, e
		}
	}
	if e = step("materials", func() error { return c.s.Locked(func() error { return c.writeMaterials(x) }) }); e != nil {
		return said, e
	}
	if x.Materials == 1 && x.Items != nil {
		if e = step("breakpoint", func() error { _, _, e := site.WriteBreakpoint(x.breakpoint()); return e }); e != nil {
			return said, e
		}
	}
	if e = step("event", func() error {
		_, e := site.Append(session.Event{Actor: "researcher", Type: "discuss_send", RequestID: x.MessageID, Pos: &x.Pos})
		return e
	}); e != nil {
		return said, e
	}
	e = step("input", func() (e error) { said, e = c.Say(x.TaskID, x.RequestID, x.Text, x.Materials); return e })
	return said, e
}

// breakpoint is the empty draft that a discussion starts with. The window saves
// what is typed next as its later versions.
func (x *remark) breakpoint() session.Write {
	target, _ := json.Marshal(map[string]string{"task_id": x.TaskID})
	return session.Write{BPID: x.TaskID, RequestID: "bp-" + x.RequestID, Breakpoint: session.Breakpoint{Kind: "discussion", Place: x.Pos.Place, Viewport: x.Pos.Viewport, Selection: &x.Selection, Anchors: []session.Anchor{},
		Editor: session.Editor{Surface: "discussion", Target: target, Fields: map[string]json.RawMessage{"draft": json.RawMessage(`""`)}, Focus: session.Focus{Field: "draft", Direction: "none"}}}}
}

// remarks lists the messages of the researcher, first the one that opened the
// discussion.
func (c *visit) remarks(task string) ([]*remark, error) {
	all, lost, e := c.openings()
	if e != nil {
		return nil, e
	}
	out := slices.DeleteFunc(all, func(x *remark) bool { return x.TaskID != task })
	if len(out) == 0 {
		return nil, c.unopened(task, len(lost) > 0)
	}
	if len(out) > 1 {
		return nil, record.ErrDamaged
	}
	first := out[0]
	if e = c.became(first); e != nil {
		return nil, e
	}
	names, e := c.dir(remarksDir(task))
	if e != nil {
		return nil, e
	}
	for _, name := range names {
		name = remarksDir(task) + "/" + name
		x, e := c.remark(name)
		if e == nil && (x.Study != first.Study || x.Channel != first.Channel || x.Executor != first.Executor || !same(x.Selection, first.Selection)) {
			e = agent.Broken(name, "", nil)
		}
		if e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	slices.SortStableFunc(out[1:], func(a, b *remark) int { return a.when().Compare(b.when()) })
	return out, nil
}

// became refuses a task that is not the one which a first message asked for. There is
// none yet if that message was cut off.
func (c *visit) became(x *remark) error {
	s, t, e := c.Registered(x.TaskID)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	if !s.Discussion {
		return occupied()
	}
	if s.RequestID != x.RequestID || s.Executor != x.Executor || s.Base != x.Pos.Place.Run || s.Settings.ID != x.Channel {
		return agent.Broken("tasks/"+x.TaskID+"/agent.json", "", nil)
	}
	if t.Study != x.Study.ID || t.Synthetic != jobs.KindOf(x.Study.Synthetic) || t.Selection != x.Selection.ID || t.Channel != x.Channel || t.Goal != x.Text {
		return agent.Broken("tasks/"+x.TaskID+"/task.json", "", nil)
	}
	return nil
}

// lostTalk names a discussion that cannot be read, and what is wrong with it.
type lostTalk struct {
	damaged
	File string `json:"file,omitempty"`
	Job  string `json:"job_id,omitempty"`
}

func (c *visit) lost(name string, e error) lostTalk {
	x := lostTalk{damaged: damaged{name, c.why(e)}}
	var file *agent.BrokenFile
	if errors.As(e, &file) {
		x.File, x.Job = file.Name, file.Job
	}
	return x
}

// openings reads what opened every discussion. One that cannot be read is named and
// hides no other.
func (c *visit) openings() (out []*remark, lost []lostTalk, e error) {
	names, e := c.dir("discussions/requests")
	for _, name := range names {
		x, bad := c.remark("discussions/requests/" + name)
		if bad != nil {
			lost = append(lost, c.lost(strings.TrimSuffix(name, ".json"), bad))
			continue
		}
		out = append(out, x)
	}
	return out, lost, e
}

// unopened says why nothing opened a discussion: there is none, or that is lost.
func (c *visit) unopened(task string, broken bool) error {
	x, _, e := c.Registered(task)
	switch {
	case e == nil && x.Discussion:
		return agent.Broken(agent.OpeningFile(x.RequestID), "", nil)
	case broken && errors.Is(e, os.ErrNotExist):
		return record.ErrDamaged
	case e == nil || errors.Is(e, agent.ErrInvalid):
		return os.ErrNotExist
	}
	return e
}

// messageView is a message with how far it got. An unsent one comes with its whole
// request, so that a window which knows nothing can send it again.
type messageView struct {
	ID        string          `json:"message_id"`
	Text      string          `json:"text"`
	At        string          `json:"at"`
	Materials int             `json:"materials"`
	State     string          `json:"state"` // unsent, queued or sent
	Turn      string          `json:"job_id,omitempty"`
	Reason    string          `json:"reason,omitempty"`
	Request   json.RawMessage `json:"request,omitempty"`
}

type discussionView struct {
	TaskID    string            `json:"task_id"`
	Study     record.Study      `json:"study"`
	Selection session.Selection `json:"selection"`
	Channel   string            `json:"channel"`
	Executor  string            `json:"executor"`
	State     agent.State       `json:"state"`
	Messages  []messageView     `json:"messages"`
	Materials []agent.Materials `json:"materials"`
	// Turns are the answers of the model, each with what was sent for it.
	Turns []agent.TurnView `json:"turns"`
	// Missing are the runs that are not in the archive now. What was said about them
	// is still here, but cannot be checked.
	Missing []string `json:"missing_runs,omitempty"`
}

func (c *visit) talk(task string) (*discussionView, error) {
	v := &discussionView{TaskID: task, State: agent.State{State: "idle"}, Messages: []messageView{}, Turns: []agent.TurnView{}}
	inputs := []agent.Input{}
	// The files are read in the order opposite to that in which they are written.
	// Then what is missing was lost, and is not just on its way.
	if _, e := c.work.Stat("tasks/" + task + "/agent.json"); e == nil {
		t, state, e := c.progress(task)
		if e != nil {
			return nil, e
		}
		if e = c.Handed(task, t.Inputs); e != nil {
			return nil, e
		}
		v.State, inputs = state, t.Inputs
		for _, x := range t.Turns {
			if x.Waiting != "researcher_input" { // the state says it, and nothing was asked yet
				v.Turns = append(v.Turns, x)
			}
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	brought, e := c.Materials(task)
	if e != nil {
		return nil, e
	}
	list, e := c.remarks(task)
	if e != nil {
		return nil, e
	}
	first := list[0]
	v.Study, v.Selection, v.Channel, v.Executor = first.Study, first.Selection, first.Channel, first.Executor
	if name := unasked(task, brought, list); name != "" {
		return nil, agent.Broken(name, "", nil)
	}
	if v.Materials, e = c.Materials(task); e != nil {
		return nil, e
	}
	if len(v.Materials) > 0 {
		name := "tasks/" + task + "/agent.json"
		if _, e = c.work.Stat(name); e != nil {
			return nil, agent.Broken(name, "", e)
		}
	}
	if name := v.lacks(list, inputs); name != "" {
		return nil, agent.Broken(name, "", nil)
	}
	for _, x := range list {
		m := messageView{ID: x.MessageID, Text: x.Text, At: x.At, Materials: x.Materials, State: "queued"}
		i := slices.IndexFunc(inputs, func(in agent.Input) bool { return in.Said(x.RequestID) })
		if i < 0 {
			m.State, m.Request, m.Reason = "unsent", x.Request, "上次没有送完，可以再送一次"
			if e := c.waiting(x, v.Materials); e != nil {
				m.Reason = c.why(e)
			}
		} else {
			for _, turn := range v.Turns {
				if slices.Contains(turn.Inputs, inputs[i].ID) && turn.Sent() {
					m.State, m.Turn = "sent", turn.JobID
				}
			}
		}
		v.Messages = append(v.Messages, m)
	}
	v.Missing = c.Missing(append(v.items(), first.Pos.Place.Run)...)
	return v, nil
}

// items are the runs that the materials are from.
func (v *discussionView) items() (runs []string) {
	for _, x := range v.Materials {
		for _, m := range x.Items {
			runs = append(runs, m.Run)
		}
	}
	return runs
}

// unasked names the message that brought a version of the materials and is gone. The
// versions were read before the messages, which are written first.
func unasked(task string, brought []agent.Materials, list []*remark) string {
	for _, m := range brought {
		if slices.ContainsFunc(list, func(x *remark) bool { return x.Materials == m.Version && x.Items != nil }) {
			continue
		}
		if !plainID.MatchString(m.RequestID) {
			return agent.MaterialsFile(task, m.Version)
		}
		return remarksDir(task) + "/" + m.RequestID + ".json"
	}
	return ""
}

// lacks names a file that the rest tells of and that is gone, or says something else:
// a message, a version of the materials or what was handed to the model.
func (v *discussionView) lacks(list []*remark, inputs []agent.Input) string {
	handed := "tasks/" + v.TaskID + "/agent-inputs.json"
	for _, in := range inputs {
		if in.Typed() && !slices.ContainsFunc(list, func(x *remark) bool { return in.Said(x.RequestID) }) {
			return remarksDir(v.TaskID) + "/" + in.Request() + ".json"
		}
	}
	for _, x := range list {
		i := slices.IndexFunc(inputs, func(in agent.Input) bool { return in.Said(x.RequestID) })
		if i >= 0 && inputs[i].SHA256 != digest(x.Text) {
			return x.file() // the two records of the input agree with each other
		}
		if i >= 0 && inputs[i].Materials != x.Materials {
			return handed
		}
		file := agent.MaterialsFile(v.TaskID, x.Materials)
		if x.Materials > len(v.Materials) {
			if x.Items == nil || i >= 0 {
				return file
			}
		} else if x.Items != nil && !same(v.Materials[x.Materials-1], x.given()) {
			return file
		}
	}
	for _, turn := range v.Turns {
		for _, id := range turn.Inputs {
			if !slices.ContainsFunc(inputs, func(in agent.Input) bool { return in.ID == id }) {
				return handed
			}
		}
	}
	return ""
}

// waiting says what keeps an unsent message back, as far as the workspace tells. No run
// is opened for that. Whoever sends it checks everything.
func (c *visit) waiting(x *remark, written []agent.Materials) error {
	items := x.Items
	if items == nil {
		items = written[x.Materials-1].Items
	}
	return c.Waiting(x.TaskID, x.Channel, x.Executor, refs.Study(x.Study), x.Pos.Place.Run, items)
}

func (c *visit) discussion() (any, error) {
	v, e := c.talk(c.id)
	if e == nil {
		e = c.asksFor(v.Study)
	}
	if e != nil {
		return nil, e
	}
	return map[string]any{"discussion": v}, nil
}

type discussionLine struct {
	TaskID    string            `json:"task_id"`
	Selection session.Selection `json:"selection"`
	Channel   string            `json:"channel"`
	Question  string            `json:"question"`
	At        string            `json:"at"`
	State     agent.State       `json:"state"`
	Unsent    int               `json:"unsent"`

	at time.Time
}

// discussions finds the discussions of a study without anything that a window
// remembers.
func (c *visit) discussions() (any, error) {
	s, e := c.studyAsked(c.r.URL.Query().Get("study"))
	if e != nil {
		return nil, e
	}
	// A discussion has its opening before it has a task, so the tasks are read first.
	tasks, e := c.dir("tasks")
	if e != nil {
		return nil, e
	}
	all, broken, e := c.openings()
	if e != nil {
		return nil, e
	}
	out := []discussionLine{}
	lost, e := c.lostOpenings(s, tasks, all, broken)
	if e != nil {
		return nil, e
	}
	for _, x := range all {
		if x.Study != s {
			continue
		}
		v, e := c.talk(x.TaskID)
		if e != nil {
			lost = append(lost, c.lost(x.TaskID, e))
			continue
		}
		line := discussionLine{TaskID: x.TaskID, Selection: x.Selection, Channel: x.Channel, Question: x.Text, At: x.At, State: v.State, at: x.when()}
		for _, m := range v.Messages {
			if m.State == "unsent" {
				line.Unsent++
			}
		}
		out = append(out, line)
	}
	slices.SortFunc(out, func(a, b discussionLine) int { return b.at.Compare(a.at) })
	return map[string]any{"discussions": out, "damaged": lost}, nil
}

// lostOpenings finds the discussions of a study that nothing opened any more. Their
// tasks still say what they were. A broken opening without a task can be of any study.
func (c *visit) lostOpenings(s record.Study, tasks []string, all []*remark, broken []lostTalk) (out []lostTalk, e error) {
	out = append([]lostTalk{}, broken...)
	// The journal says of which study they were. One that is damaged says less.
	if _, _, e = c.entries(); e != nil && !errors.Is(e, jobs.ErrUnverified) {
		return nil, e
	}
	for _, task := range tasks {
		if !strings.HasPrefix(task, "agent-") || slices.ContainsFunc(all, func(x *remark) bool { return x.TaskID == task }) {
			continue
		}
		spec, _, bad := c.Registered(task)
		if bad != nil || !spec.Discussion {
			continue // a task that cannot be read shows as damaged among the tasks
		}
		out = slices.DeleteFunc(out, func(x lostTalk) bool { return x.Name == spec.RequestID })
		if mine, bad := c.belongs(s, task); mine || bad != nil {
			out = append(out, c.lost(task, c.unopened(task, true)))
		}
	}
	return out, nil
}

// material goes back from a discussion to what one of its materials says now.
func (c *visit) material() (any, error) {
	q := c.r.URL.Query()
	version, e := strconv.Atoi(q.Get("version"))
	item, bad := strconv.Atoi(q.Get("item"))
	if e != nil || bad != nil {
		return nil, lineage.ErrBadRequest
	}
	v, e := c.talk(c.id)
	if e != nil {
		return nil, e
	}
	if e = c.asksFor(v.Study); e != nil {
		return nil, e
	}
	all := v.Materials
	if version < 1 || version > len(all) || item < 0 || item >= len(all[version-1].Items) {
		return nil, os.ErrNotExist
	}
	was := all[version-1].Items[item]
	spec, _, e := c.Registered(c.id)
	if e != nil {
		return nil, e
	}
	now, e := c.Look(spec.Base, was.Material)
	switch {
	case e != nil:
		return map[string]any{"material": was, "state": "missing", "reason": describe(e)}, nil
	case now != was:
		return map[string]any{"material": was, "state": "changed", "now": now}, nil
	}
	return map[string]any{"material": was, "state": "same"}, nil
}
