package serve

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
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

// claim refuses the other study of the same name. The session, the notes and the
// mainline are kept under the name alone, so only one of the two can have them.
// The first write decides which.
func (d *desk) claim(s record.Study, write bool) error {
	if !versionfs.ID(s.ID) {
		return unnamed()
	}
	name := "study-kinds/" + s.ID + ".json"
	had, e := d.claimed(name, s.ID)
	if e == nil && had == nil {
		had, e = d.usedBy(s.ID)
		if e == nil && write {
			e = d.s.Locked(func() error {
				if now, e := d.claimed(name, s.ID); e != nil || now != nil {
					had = now
					return e
				}
				if had == nil {
					had = &s
				}
				return d.s.SaveLocked(name, had)
			})
		}
	}
	if e != nil || had == nil || *had == s {
		return e
	}
	return tell(409, "other_study", "这个编号的现场、笔记和主线已属于"+kindOf(*had)+"，不能和同编号的"+kindOf(s)+"共用。请给"+kindOf(s)+"换一个编号，或为它另开一个工作区", map[string]any{"study": had})
}

func (d *desk) claimed(name, id string) (*record.Study, error) {
	raw, e := d.work.ReadFile(name)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	var s record.Study
	if e == nil && (json.Unmarshal(raw, &s) != nil || s.ID != id) {
		e = record.ErrDamaged
	}
	return &s, e
}

// usedBy looks at what is there already under the name of a study.
func (d *desk) usedBy(id string) (*record.Study, error) {
	var first struct{ Study *record.Study }
	raw, e := d.work.ReadFile("mainline/" + id + "/v1.json")
	if e == nil && json.Unmarshal(raw, &first) == nil && first.Study != nil {
		return first.Study, nil
	}
	if _, e = d.work.Lstat("sessions/" + id); errors.Is(e, os.ErrNotExist) {
		return nil, nil
	} else if e != nil {
		return nil, e
	}
	log, e := d.site(record.Study{ID: id}).Events()
	if e != nil {
		return nil, e
	}
	for _, ev := range log {
		if p := placeOf(ev); p != nil {
			if s := d.owner(p.Run); s != nil && s.ID == id {
				return s, nil
			}
		}
	}
	return nil, nil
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

// placed refuses a place in a run of another study. A run that is gone or cannot
// be read is no reason to lose a draft.
func (d *desk) placed(s record.Study, places ...*session.Place) error {
	for _, p := range places {
		if p == nil {
			continue
		}
		if of := d.owner(p.Run); of != nil && *of != s {
			return tell(409, "other_study", "这个位置的运行属于"+kindOf(*of)+" "+of.ID+"，不属于正在打开的"+kindOf(s)+"。请切换到那个研究再操作", map[string]any{"study": of})
		}
	}
	return nil
}

func (d *desk) site(s record.Study) *session.Store {
	return &session.Store{Workspace: d.work.Name(), Study: s.ID}
}

type sceneView struct {
	Study       record.Study        `json:"study"`
	State       session.State       `json:"state"`
	Restoration session.Restoration `json:"restoration"`
	Breakpoints []session.Version   `json:"breakpoints"`
}

func (c *visit) scene() (any, error) {
	s, e := c.studyAsked(c.id)
	if e == nil {
		e = c.claim(s, false)
	}
	if e != nil {
		return nil, e
	}
	v := sceneView{Study: s, State: session.Fold(nil), Restoration: session.Restoration{FocusState: "ok", Target: session.Resolve(session.Fold(nil))}, Breakpoints: []session.Version{}}
	if _, e = c.work.Lstat("sessions/" + s.ID); errors.Is(e, os.ErrNotExist) {
		return v, nil // asking leaves nothing behind
	}
	site := c.site(s)
	if v.State, e = site.ReadState(); e != nil {
		return nil, e
	}
	if v.Restoration, e = site.Restore(); e != nil {
		return nil, e
	}
	v.Breakpoints, e = site.ListBreakpoints()
	return v, e
}

// said refuses what only sending a message may record.
func said(e *session.Event) error {
	if e != nil && e.Type == "discuss_send" {
		return tell(400, "bad_request", "发言只能从讨论里送出，不能直接写进现场记录", nil)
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
	if e = c.mine(s, &in.Place); e != nil {
		return nil, e
	}
	v, ev, e := c.site(s).WriteBreakpoint(in)
	if e != nil {
		return nil, e
	}
	return map[string]any{"breakpoint": v, "event": ev}, nil
}

// mine is asked before every write to the scene of a study.
func (c *visit) mine(s record.Study, places ...*session.Place) error {
	if e := c.placed(s, places...); e != nil {
		return e
	}
	return c.claim(s, true)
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
	if e = c.mine(s, placeOf(in)); e != nil {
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
	if a, b := c.owner(in.Anchor.Run), c.owner(in.Run); a != nil && b != nil && *a != *b {
		return nil, tell(409, "other_study", "这段文字和要显示的运行属于不同的研究，不能互相对应", nil)
	}
	return session.ResolveAnchor(c.runs, in.Anchor, in.Run, in.RunSHA256)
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
	if e = c.claim(s, true); e != nil {
		return nil, e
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
		at, e := session.ResolveAnchor(c.runs, a, a.Run, a.RunSHA256)
		if e != nil {
			return nil, e
		}
		if of := c.owner(a.Run); at.Status != "exact" || of != nil && *of != s {
			return nil, tell(409, "anchor", "所选的文字和运行里的原文对不上，没有改动批注。请在当前版本里重新选一次", map[string]any{"anchor": i, "found": at})
		}
	}
	w := session.Write{BPID: c.id, RequestID: in.RequestID, BaseVersion: in.BaseVersion, Breakpoint: from.Breakpoint}
	w.Anchors = in.Anchors
	w.Relinks = &session.Relink{Version: in.BaseVersion, By: in.By, At: time.Now().UTC().Format(time.RFC3339Nano)}
	for again := false; ; again = true {
		// The same request again has to be the same version, with the time of the first.
		if done, e := site.ReadBreakpoint(c.id, in.BaseVersion+1); e == nil && done.RequestID == in.RequestID && done.Relinks != nil {
			w.Relinks.At = done.Relinks.At
		} else if e != nil && !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
		v, _, e := site.WriteBreakpoint(w)
		var other *session.Conflict
		if !again && errors.As(e, &other) && other.Latest != nil && other.Latest.RequestID == in.RequestID {
			continue // it was being answered just now
		}
		if e != nil {
			return nil, e
		}
		return map[string]any{"breakpoint": v}, nil
	}
}

func (c *visit) note() (any, error) {
	q := c.r.URL.Query()
	s, e := c.studyAsked(q.Get("study"))
	if e == nil {
		e = c.claim(s, false)
	}
	if e != nil {
		return nil, e
	}
	version := 0
	if text := q.Get("version"); text != "" {
		if version, e = strconv.Atoi(text); e != nil || version < 1 {
			return nil, lineage.ErrBadRequest
		}
	}
	v, e := notes.Read(c.work.Name(), notes.Key{Study: s.ID, Branch: q.Get("branch"), Node: q.Get("node")}, version)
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
	if e := c.claim(in.Study, true); e != nil {
		return nil, e
	}
	v, e := notes.Save(c.work.Name(), notes.Write{Key: notes.Key{Study: in.Study.ID, Branch: in.Branch, Node: in.Node}, BaseVersion: in.BaseVersion, Note: notes.Note{Text: in.Text, RequestID: in.RequestID}})
	if e != nil {
		return nil, e
	}
	return map[string]any{"note": v}, nil
}

// stated refuses a body that leaves out whether its study is synthetic.
func stated(body []byte) error {
	var in struct {
		Study struct{ Synthetic *bool }
	}
	if json.Unmarshal(body, &in) != nil || in.Study.Synthetic == nil {
		return unnamed()
	}
	return nil
}
