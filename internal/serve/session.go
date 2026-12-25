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

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// What the researcher left where. The stores behind these routes know a request
// by its id and give the same answer again, so nothing is kept about it here.
var sceneRoutes = []route{
	{"GET", "session/*", (*visit).scene},
	{"POST", "session/*/breakpoints", (*visit).keepBreakpoint},
	{"POST", "session/*/events", (*visit).logEvent},
	{"POST", "session/*/breakpoints/*/relink", (*visit).relink},
	{"POST", "anchors/resolve", (*visit).resolveAnchor},
	{"GET", "notes", (*visit).note},
	{"POST", "notes", (*visit).saveNote},
}

// studyAsked reads which study a request is about. It has to say whether that is
// the synthetic one, because a real one can have the same name.
func (c *visit) studyAsked(id string) (record.Study, error) {
	q := c.r.URL.Query()["synthetic"]
	if !versionfs.ID(id) || len(q) != 1 || q[0] != "true" && q[0] != "false" {
		return record.Study{}, unnamed()
	}
	return record.Study{ID: id, Synthetic: q[0] == "true"}, nil
}

func unnamed() error {
	return tell(400, "bad_request", "请写明研究的编号，以及它是不是合成研究（synthetic）", nil)
}

func kindOf(s record.Study) string {
	if s.Synthetic {
		return "合成研究"
	}
	return "真实研究"
}

func placeOf(e session.Event) *session.Place {
	if e.Pos != nil {
		return &e.Pos.Place
	}
	return e.Place
}

// owner reads which study a run says it belongs to, or returns nil. It does not
// verify the archive: this only finds mistakes, and drafts are saved every few
// seconds.
func (d *desk) owner(run string) *record.Study {
	if !plainID.MatchString(run) {
		return nil
	}
	root, e := os.OpenRoot(d.runs)
	if e != nil {
		return nil
	}
	defer root.Close()
	var m baseline.Manifest
	raw, e := root.ReadFile(run + "/manifest.json")
	if e != nil || json.Unmarshal(raw, &m) != nil {
		return nil
	}
	i := slices.IndexFunc(m.Files, func(f baseline.Source) bool { return f.Role == "support" && strings.HasSuffix(f.Path, ".lineage.json") })
	if i < 0 {
		return nil
	}
	var says lineage.Declaration
	if raw, e = root.ReadFile(run + "/evidence/files/" + m.Files[i].Path); e != nil || json.Unmarshal(raw, &says) != nil {
		return nil
	}
	return &record.Study{ID: says.Study.ID, Synthetic: m.Synthetic}
}

// placed refuses a place in a run of another study, or on a selection of one. What is
// gone or cannot be read is no reason to lose a draft.
func (d *desk) placed(s record.Study, places ...*session.Place) error {
	for _, p := range places {
		if p == nil {
			continue
		}
		if e := d.ofStudy(s, d.owner(p.Run)); e != nil {
			return e
		}
		if p.Object.Kind == "selection" {
			if e := d.selected(s, p.Object.ID); e != nil {
				return e
			}
		}
	}
	return nil
}

// selected refuses a selection of another study.
func (d *desk) selected(s record.Study, id string) error {
	at, _, e := d.picks.load(id)
	if e != nil {
		return nil
	}
	return d.ofStudy(s, &record.Study{ID: at.Context.Study, Synthetic: at.Synthetic})
}

func (d *desk) ofStudy(s record.Study, of *record.Study) error {
	if of == nil || *of == s {
		return nil
	}
	return tell(409, "other_study", "这个位置属于"+kindOf(*of)+" "+of.ID+"，不属于正在打开的"+kindOf(s)+"。请切换到那个研究再操作", map[string]any{"study": of})
}

func (d *desk) site(s record.Study) *session.Store {
	return &session.Store{Workspace: d.work.Name(), Study: refs.Study(s)}
}

func noteOf(s record.Study, branch, node string) notes.Key {
	return notes.Key{Study: refs.Study(s), Branch: branch, Node: node}
}

type sceneView struct {
	Study       record.Study        `json:"study"`
	State       session.State       `json:"state"`
	Restoration session.Restoration `json:"restoration"`
	Breakpoints []session.Version   `json:"breakpoints"`
	Hints       []hintView          `json:"hints"`
	HintsError  string              `json:"hints_error,omitempty"` // the list may lack some
}

func (c *visit) scene() (any, error) {
	s, e := c.studyAsked(c.id)
	if e != nil {
		return nil, e
	}
	v, site := sceneView{Study: s}, c.site(s)
	if v.State, e = site.ReadState(); e != nil {
		return nil, e
	}
	if v.Restoration, e = site.Restore(); e != nil {
		return nil, e
	}
	// The researcher gets back to their place also if the journal is damaged.
	if v.Hints, e = c.hints(s); e != nil {
		v.HintsError = describe(e)
	}
	list, e := site.ListBreakpoints()
	v.Breakpoints = append([]session.Version{}, list...)
	return v, e
}

// said refuses what only the core may record: that a message was sent, and that a
// result was shown.
func said(e *session.Event) error {
	if e == nil {
		return nil
	}
	switch e.Type {
	case "discuss_send":
		return tell(400, "bad_request", "发言只能从讨论里送出，不能直接写进现场记录", nil)
	case session.CoverageStarted, session.ResultShown:
		return tell(400, "bad_request", "看过哪些结果由核心自己记录，不能直接写进现场记录", nil)
	}
	return nil
}

func (c *visit) keepBreakpoint() (any, error) {
	s, e := c.studyAsked(c.id)
	if e != nil {
		return nil, e
	}
	var in session.Write
	if !input(c.body, &in) {
		return nil, lineage.ErrBadRequest
	}
	if e = said(in.Event); e != nil {
		return nil, e
	}
	site := c.site(s)
	was, known := &session.Version{}, false
	if in.BaseVersion > 0 {
		v, e := site.ReadBreakpoint(in.BPID, in.BaseVersion)
		if known = e == nil; known {
			was = v
		} else if !errors.Is(e, os.ErrNotExist) && !errors.Is(e, session.ErrInvalid) {
			return nil, e
		} // the store says what is wrong with the version
	}
	if e = c.within(s, in, was.Breakpoint); e != nil {
		return nil, e
	}
	if in.BaseVersion == 0 && in.Editor.Surface == "discussion" {
		_, e = site.ReadBreakpoint(in.BPID, 0)
		known = errors.Is(e, os.ErrNotExist) // there is none before it
	}
	if e = c.clean(in, was.Editor, known); e != nil {
		return nil, e
	}
	saved, ev, e := site.WriteBreakpoint(in)
	if e != nil {
		return nil, e
	}
	return map[string]any{"breakpoint": saved, "event": ev}, nil
}

// within refuses a draft that refers to another study anywhere, or that says of a
// passage what its run does not. What cannot be read now is no reason to lose it.
func (c *visit) within(s record.Study, w session.Write, was session.Breakpoint) error {
	if w.Relinks != nil && !same(w.Relinks, was.Relinks) {
		return tell(400, "bad_request", "批注改挂的记录由核心写下，不能直接提交", nil)
	}
	if e := c.placed(s, &w.Place); e != nil {
		return e
	}
	if x := w.Selection; x != nil {
		for _, p := range x.Pieces {
			if e := c.ofStudy(s, c.owner(p.Run)); e != nil {
				return e
			}
		}
		if x.ID != "" {
			if e := c.selected(s, x.ID); e != nil {
				return e
			}
		}
	}
	if e := c.discussed(s, targetOf(w.Editor)); e != nil {
		return e
	}
	if w.Event != nil {
		if e := c.at(s, *w.Event); e != nil {
			return e
		}
	}
	added := lacking(w.Anchors, was.Anchors)
	for _, i := range added {
		if e := c.ofStudy(s, c.owner(w.Anchors[i].Run)); e != nil {
			return e
		}
		if at, e := c.quoted(w.Anchors[i]); e != nil {
			return e
		} else if at != nil {
			return unquoted(i, at)
		}
	}
	if len(added) > 0 && len(lacking(was.Anchors, w.Anchors)) > 0 {
		return tell(409, "relink", "批注改挂到另一段文字，要先核对原文再确认。请用“重新关联”，草稿没有改动", nil)
	}
	return nil
}

// lacking counts the anchors that another list does not have. Where the caret was
// in the passage does not matter.
func lacking(list, other []session.Anchor) (out []int) {
	for i, a := range list {
		if !slices.ContainsFunc(other, func(b session.Anchor) bool { b.Caret = a.Caret; return a == b }) {
			out = append(out, i)
		}
	}
	return out
}

// quoted returns what was found instead of the passage of an anchor, or nil if it is
// there or its run cannot be read now.
func (d *desk) quoted(a session.Anchor) (*session.AnchorResult, error) {
	if !versionfs.ID(a.Run) {
		return nil, session.ErrInvalid
	}
	v, e := baseline.OpenVerified(filepath.Join(d.runs, a.Run))
	if e != nil {
		return nil, nil
	}
	v.Close()
	at, e := session.ResolveAnchor(d.runs, a, a.Run, a.RunSHA256)
	if e != nil || at.Status == "exact" {
		return nil, e
	}
	return &at, nil
}

func unquoted(i int, at *session.AnchorResult) error {
	return tell(409, "anchor", "所选的文字和运行里的原文对不上，没有改动批注。请在当前版本里重新选一次", map[string]any{"anchor": i, "found": at})
}

// targetOf is the discussion that a draft is for.
func targetOf(w session.Editor) string {
	var to struct {
		Task string `json:"task_id"`
	}
	if w.Surface != "discussion" || json.Unmarshal(w.Target, &to) != nil || !plainID.MatchString(to.Task) {
		return ""
	}
	return to.Task
}

// discussed refuses a discussion of another study, and one whose task does not say
// which study it is from. A task that cannot be read is no reason to lose a draft.
func (d *desk) discussed(s record.Study, task string) error {
	var t jobs.Task
	if !plainID.MatchString(task) || d.stored("tasks/"+task+"/task.json", &t) != nil {
		return nil
	}
	mine, e := t.SameStudy(jobs.Task{Study: s.ID, Synthetic: jobs.KindOf(s.Synthetic)})
	if e != nil {
		return &told{e, 409, "unverified", "任务 " + task + " 没有写明属于真实研究还是合成研究，无法核实，所以没有保存", map[string]any{"task_id": task}}
	}
	if mine {
		return nil
	}
	return tell(409, "other_study", "这段讨论不属于正在打开的"+kindOf(s)+"。请切换到它的研究再操作", nil)
}

// at refuses an event about another study.
func (d *desk) at(s record.Study, e session.Event) error {
	if e.Pos != nil && e.Pos.Discussion != nil {
		if bad := d.discussed(s, e.Pos.Discussion.TaskID); bad != nil {
			return bad
		}
	}
	return d.placed(s, placeOf(e))
}

// clean refuses a draft for a discussion that has the credential of a channel: that of
// this discussion, or of the one that the version before was for. If nobody can tell
// one of them, it is compared with those of all channels, and kept if none of them is
// in it: losing it would be worse.
func (c *visit) clean(w session.Write, was session.Editor, known bool) error {
	if w.Editor.Surface != "discussion" {
		return nil
	}
	drafts := []session.Editor{w.Editor}
	if was.Surface != "" {
		drafts = append(drafts, was)
	}
	for _, x := range drafts {
		var t jobs.Task
		if task := targetOf(x); task == "" || c.stored("tasks/"+task+"/task.json", &t) != nil {
			known = false
			continue
		}
		e := c.storable(t.Channel, c.body)
		if errors.Is(e, egress.ErrRestricted) {
			return e
		}
		known = known && e == nil
	}
	if known {
		return nil
	}
	names, e := c.dir(settingsDir)
	if e != nil {
		return e
	}
	for _, name := range names {
		if e := c.storable(strings.TrimSuffix(name, ".json"), c.body); errors.Is(e, egress.ErrRestricted) {
			return e
		}
	}
	return nil
}

func (c *visit) logEvent() (any, error) {
	s, e := c.studyAsked(c.id)
	if e != nil {
		return nil, e
	}
	var in session.Event
	if !input(c.body, &in) {
		return nil, lineage.ErrBadRequest
	}
	if e = said(&in); e != nil {
		return nil, e
	}
	if e = c.at(s, in); e != nil {
		return nil, e
	}
	out, e := c.site(s).Append(in)
	if e != nil {
		return nil, e
	}
	return map[string]any{"event": out}, nil
}

type anchorRequest struct {
	Anchor    session.Anchor `json:"anchor"`
	Run       string         `json:"run"`
	RunSHA256 string         `json:"run_sha256"`
}

func (c *visit) resolveAnchor() (any, error) {
	var in anchorRequest
	if !input(c.body, &in) {
		return nil, lineage.ErrBadRequest
	}
	a, b := c.owner(in.Anchor.Run), c.owner(in.Run)
	if a != nil && b != nil && *a != *b {
		return nil, tell(409, "other_study", "这段文字和要显示的运行属于不同的研究，不能互相对应", nil)
	}
	for _, of := range []*record.Study{a, b} {
		if of == nil {
			continue
		}
		if e := c.asksFor(*of); e != nil {
			return nil, e
		}
	}
	at, e := session.ResolveAnchor(c.runs, in.Anchor, in.Run, in.RunSHA256)
	if e != nil {
		return nil, e
	}
	study := "" // any
	if b != nil {
		study = b.ID
	}
	return c.bench.Shown.Said("task", study, at, nil) // records can quote a result
}

type relinkRequest struct {
	RequestID   string           `json:"request_id"`
	BaseVersion int              `json:"base_version"`
	Anchors     []session.Anchor `json:"anchors"`
	By          string           `json:"by"`
}

// relink ties a draft to the passages that the researcher chose. The version from
// before keeps its own.
func (c *visit) relink() (any, error) {
	s, e := c.studyAsked(strings.Split(c.path, "/")[1])
	if e != nil {
		return nil, e
	}
	var in relinkRequest
	if !input(c.body, &in) || in.BaseVersion < 1 || strings.TrimSpace(in.By) == "" {
		return nil, lineage.ErrBadRequest
	}
	site := c.site(s)
	from, e := site.ReadBreakpoint(c.id, in.BaseVersion)
	if e != nil {
		return nil, e
	}
	for i, a := range in.Anchors {
		if slices.Contains(from.Anchors, a) {
			continue
		}
		// What another study says is not told here, not even that it is there.
		of := c.owner(a.Run)
		if e := c.ofStudy(s, of); e != nil {
			return nil, e
		}
		at, e := session.ResolveAnchor(c.runs, a, a.Run, a.RunSHA256)
		if e != nil {
			return nil, e
		}
		if of == nil {
			return nil, unquoted(i, &session.AnchorResult{Status: "missing", Reason: cmp.Or(at.Reason, "run_unavailable")})
		}
		if at.Status != "exact" {
			return nil, unquoted(i, &at)
		}
	}
	w := session.Write{BPID: c.id, RequestID: in.RequestID, BaseVersion: in.BaseVersion, Breakpoint: from.Breakpoint}
	w.Anchors = in.Anchors
	w.Relinks = &session.Relink{Version: in.BaseVersion, By: in.By, At: time.Now().UTC().Format(time.RFC3339Nano)}
	// The same request again has to be the same version, with the time of the first.
	c.relinking.Lock()
	defer c.relinking.Unlock()
	if done, e := site.ReadBreakpoint(c.id, in.BaseVersion+1); e == nil && done.RequestID == in.RequestID && done.Relinks != nil {
		w.Relinks.At = done.Relinks.At
	} else if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if e := c.s.Boundary("relink-compared"); e != nil {
		return nil, e
	}
	v, _, e := site.WriteBreakpoint(w)
	if e != nil {
		return nil, e
	}
	return map[string]any{"breakpoint": v}, nil
}

func (c *visit) note() (any, error) {
	q := c.r.URL.Query()
	s, e := c.studyAsked(q.Get("study"))
	if e != nil {
		return nil, e
	}
	version := 0
	if text := q.Get("version"); text != "" {
		if version, e = strconv.Atoi(text); e != nil || version < 1 {
			return nil, lineage.ErrBadRequest
		}
	}
	v, e := notes.Read(c.work.Name(), noteOf(s, q.Get("branch"), q.Get("node")), version)
	if errors.Is(e, os.ErrNotExist) && version == 0 {
		v, e = nil, nil // nobody wrote one yet
	}
	return map[string]any{"note": v}, e
}

type noteRequest struct {
	RequestID   string       `json:"request_id"`
	Study       record.Study `json:"study"`
	Branch      string       `json:"branch"`
	Node        string       `json:"node"`
	BaseVersion int          `json:"base_version"`
	Text        string       `json:"text"`
}

func (c *visit) saveNote() (any, error) {
	var in noteRequest
	if !input(c.body, &in) {
		return nil, lineage.ErrBadRequest
	}
	if e := stated(c.body); e != nil {
		return nil, e
	}
	v, e := notes.Save(c.work.Name(), notes.Write{Key: noteOf(in.Study, in.Branch, in.Node), BaseVersion: in.BaseVersion, Note: notes.Note{Text: in.Text, RequestID: in.RequestID}})
	if e != nil {
		return nil, e
	}
	return map[string]any{"note": v}, nil
}

// stated refuses a body that leaves out which study it is about, or whether that
// one is synthetic.
func stated(body []byte) error {
	var in struct {
		Study struct {
			ID        string
			Synthetic *bool
		}
	}
	if json.Unmarshal(body, &in) != nil || !versionfs.ID(in.Study.ID) || in.Study.Synthetic == nil {
		return unnamed()
	}
	return nil
}
