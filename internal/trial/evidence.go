package trial

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

type proof struct {
	binding                Evidence
	data                   []byte
	source                 *TimeSource
	at, exit, until        string
	proposal, preview, run string
	version                int // of the preview
	base, record           string
	kept                   bool
	decision               p05
	object                 objectRef
}

// changed reports that the bytes which dated this record when it was bound are
// no longer among those read. A new binding has no pin yet.
func (p *proof) changed(found ...[]byte) bool {
	pin := p.binding.TimeSource
	return pin != nil && !slices.ContainsFunc(found, func(b []byte) bool { return estmodel.SHA(b) == pin.SHA256 })
}

func (s Store) Evidence(req, id string, v Evidence) (*Ref, error) {
	x, e := write(s, req, "evidence/"+id, 0, v, func(d *db, b *Evidence) (string, error) {
		if !storage.NewID(id) || !storage.NewID(b.Session) {
			return "", reject(Invalid, "id")
		}
		if b.Study != s.Study {
			return "", reject(WrongStudy, "study")
		}
		var start Start
		if _, e := d.read("sessions/"+b.Session+"/start.json", &start); e != nil {
			return "", reject(EvidenceMissing, "start")
		}
		switch b.Kind {
		case Sequence, Audit, Run, Preview, View, SessionKind, Changes, Withdraw, DecisionKind:
		default:
			return "", reject(WrongKind, "kind")
		}
		b.Schema = "ariadne.trial-evidence/v1"
		b.RecordedAt = s.now()
		b.TimeSource = nil
		if b.Kind == Changes {
			if b.Target != nil {
				return "", reject(Invalid, "target")
			}
			got, e := d.changes(b.Request)
			if e != nil {
				return "", e
			}
			if len(b.Response) > 0 && !sameJSON(got, b.Response) {
				return "", reject(ReplayMismatch, "response")
			}
			b.Response = got
		} else if b.Target == nil || !storage.Path(b.Target.Path) || b.Target.Version < 1 || len(b.Target.SHA256) != 64 {
			return "", reject(Invalid, "target")
		}
		if slices.Contains([]Kind{Sequence, Audit, Preview, Run}, b.Kind) {
			// These are dated by another record. Pin the bytes that do so now.
			p := &proof{binding: *b}
			if e := d.target(p); e != nil {
				return "", e
			}
			b.TimeSource = p.source
		}
		if len(b.Response) == 0 {
			b.Response = json.RawMessage("null")
		}
		b.ResponseSHA256 = estmodel.SHA(storage.JSON(b.Response))
		return "evidence/" + id + ".json", nil
	})
	if e != nil {
		return nil, e
	}
	return &Ref{x.Kind, id, estmodel.SHA(storage.JSON(x))}, nil
}

func (d *db) changes(req json.RawMessage) (json.RawMessage, error) {
	var q ChangesRequest
	if json.Unmarshal(req, &q) != nil || q.Study != d.Study {
		return nil, reject(WrongStudy, "request.study")
	}
	if !sameJSON(req, storage.JSON(q)) || q.After < 0 || q.Until < q.After {
		return nil, reject(Invalid, "request")
	}
	rows, e := bundle.Changes(d.Runs, d.Workspace, q.Study, q.After, q.Until)
	if e != nil {
		return nil, reject(ReplayUnavailable, "changes")
	}
	return storage.JSON(rows), nil
}

func (d *db) verify(id string, s Start, end *End, ref Ref) (*proof, error) {
	if !storage.NewID(ref.ID) {
		return nil, reject(Invalid, "id")
	}
	var x Evidence
	raw, e := d.read("evidence/"+ref.ID+".json", &x)
	if e != nil || x.Schema != "ariadne.trial-evidence/v1" {
		return nil, reject(EvidenceMissing, "evidence")
	}
	if x.Kind != ref.Kind {
		return nil, reject(WrongKind, "kind")
	}
	if estmodel.SHA(raw) != ref.SHA256 {
		return nil, reject(WrongDigest, "evidence")
	}
	if x.Study != d.Study {
		return nil, reject(WrongStudy, "study")
	}
	if x.Session != id {
		return nil, reject(WrongSession, "session")
	}
	if x.ResponseSHA256 != estmodel.SHA(x.Response) {
		return nil, reject(WrongDigest, "response")
	}
	p := &proof{binding: x, until: end.EndedAt}
	if !validTime(s.StartedAt) || !validTime(end.EndedAt) {
		return nil, reject(TimeUnknown, "session")
	}
	if x.Kind == Changes {
		if x.Target != nil {
			return nil, reject(Invalid, "target")
		}
		got, e := d.changes(x.Request)
		if e != nil {
			return nil, e
		}
		if estmodel.SHA(got) != x.ResponseSHA256 {
			return nil, reject(ReplayMismatch, "response")
		}
		p.at = x.RecordedAt
	} else {
		if e := d.target(p); e != nil {
			return nil, e
		}
		if !reflect.DeepEqual(p.source, x.TimeSource) {
			return nil, reject(WrongDigest, "time_source")
		}
	}
	if x.Kind != Changes && string(x.Response) != "null" || d.Replayer != nil && x.Kind == Changes {
		if d.Replayer == nil {
			return nil, reject(ReplayUnavailable, "response")
		}
		got, e := d.Replayer.Replay(x.Kind, x.Request)
		if e != nil {
			return nil, reject(ReplayUnavailable, "response")
		}
		if estmodel.SHA(storage.JSON(got)) != x.ResponseSHA256 {
			return nil, reject(ReplayMismatch, "response")
		}
	}
	for _, v := range []struct{ field, at string }{{"recorded_at", x.RecordedAt}, {"target", p.at}, {"exited", p.exit}} {
		if v.field == "exited" && v.at == "" {
			continue
		}
		when := instant(v.at)
		if when.IsZero() {
			return nil, reject(TimeUnknown, v.field)
		}
		start := instant(s.StartedAt)
		previous := v.field == "target" && (x.Kind == DecisionKind || x.Kind == Withdraw) && s.Task == NextDay
		if previous && when.In(start.Location()).Format("2006-01-02") != start.AddDate(0, 0, -1).Format("2006-01-02") {
			return nil, reject(WrongTime, v.field)
		}
		if !previous && (when.Before(instant(s.StartedAt)) || when.After(instant(end.EndedAt))) {
			return nil, reject(WrongTime, v.field)
		}
	}
	return p, nil
}

func (d *db) studyRun(id string) error {
	s, e := bundle.RunStudy(d.Runs, id)
	if e != nil {
		return reject(EvidenceMissing, "run")
	}
	if s != d.Study {
		return reject(WrongStudy, "run")
	}
	return nil
}

func (d *db) target(p *proof) error {
	x := p.binding
	t := x.Target
	if t == nil || !storage.Path(t.Path) || t.Version < 1 {
		return reject(Invalid, "target")
	}
	parts := strings.Split(t.Path, "/")
	var e error
	switch parts[0] {
	case "workspace":
		p.data, e = storage.Read(d.root, strings.TrimPrefix(t.Path, "workspace/"))
	case "runs":
		if x.Kind != Run || len(parts) != 3 || parts[2] != "run.json" {
			return reject(WrongKind, "target")
		}
		r, err := os.OpenRoot(d.Runs)
		if err != nil {
			return reject(EvidenceMissing, "runs")
		}
		defer r.Close()
		p.data, e = storage.Read(r, strings.TrimPrefix(t.Path, "runs/"))
	default:
		return reject(Invalid, "target.path")
	}
	if e != nil {
		return reject(EvidenceMissing, "target")
	}
	if x.Kind == View {
		var match []byte
		for line := range bytes.SplitSeq(p.data, []byte("\n")) {
			if estmodel.SHA(line) == t.SHA256 {
				match = line
				break
			}
		}
		p.data = match
	}
	if estmodel.SHA(p.data) != t.SHA256 {
		return reject(WrongDigest, "target")
	}
	if x.Kind != Preview && x.Kind != View && t.Version != 1 {
		return reject(WrongVersion, "target.version")
	}
	switch x.Kind {
	case Sequence, Audit:
		return d.table(p)
	case Run:
		if parts[0] != "runs" {
			return reject(WrongKind, "target")
		}
		return d.run(p, parts[1])
	case Preview:
		return d.preview(p)
	case SessionKind:
		if t.Path != "workspace/"+d.dir()+"/sessions/"+x.Session+"/start.json" {
			return reject(WrongSession, "target")
		}
		var a Start
		if json.Unmarshal(p.data, &a) != nil {
			return reject(WrongKind, "target")
		}
		p.at = a.StartedAt
	case DecisionKind, Withdraw:
		return d.decision(p)
	case View:
		return d.view(p)
	default:
		return reject(ReplayUnavailable, "kind")
	}
	return nil
}

func (d *db) table(p *proof) error {
	t := p.binding.Target
	if path.Dir(t.Path) != "workspace/comparisons" || path.Ext(t.Path) != ".json" {
		return reject(WrongKind, "target")
	}
	id := strings.TrimSuffix(path.Base(t.Path), ".json")
	saved := "comparisons/" + id + ".saved.json"
	b, e := storage.Read(d.root, saved)
	if e == nil && p.changed(b) {
		return reject(WrongDigest, "time_source")
	}
	p.source = &TimeSource{"workspace/" + saved, estmodel.SHA(b)}
	var x Saved
	if e != nil || json.Unmarshal(b, &x) != nil || x.Schema != "ariadne.comparison-save/v1" || x.RequestID != id || "workspace/"+x.Path != t.Path || !validTime(x.SavedAt) || x.By == "" {
		return reject(TimeUnknown, "saved_at")
	}
	if x.SHA256 != t.SHA256 {
		return reject(WrongDigest, "saved.sha256")
	}
	if x.Kind != p.binding.Kind || !validTable(x.Kind, x.Request, p.data) {
		return reject(WrongKind, "table")
	}
	var h struct {
		Run   string
		Study Study
	}
	if json.Unmarshal(p.data, &h) != nil {
		return reject(Invalid, "table")
	}
	if x.Kind == Audit {
		if e = d.studyRun(h.Run); e != nil {
			return e
		}
	} else if h.Study != d.Study {
		return reject(WrongStudy, "table")
	}
	if bundle.VerifyTable(d.Runs, d.Workspace, p.data) != nil {
		return reject(ReplayMismatch, "table")
	}
	p.at = x.SavedAt
	return nil
}

func (d *db) run(p *proof, id string) error {
	if e := d.studyRun(id); e != nil {
		return e
	}
	var v baseline.Record
	if json.Unmarshal(p.data, &v) != nil || v.RunID != id || v.Status != "succeeded" || specdiff.VerifyDerived(d.Runs, d.Workspace, id) != nil {
		return reject(ReplayMismatch, "run")
	}
	p.at = v.EndedAt
	p.run = id
	if x := v.Derivation; x != nil {
		p.proposal = x.Proposal
		p.preview = x.Preview.SHA256
		p.version = x.Preview.Version
		p.base = x.BaseRun
		exit, e := d.exited(p, "run", jobs.ID(x.RequestID))
		if e != nil {
			return e
		}
		if instant(exit).Before(instant(v.EndedAt)) {
			return reject(Reversed, "exited")
		}
		p.exit = exit
		var added, removed []string
		for _, c := range x.Changes {
			if c.Lever == "restore_record" {
				added, removed = append(added, c.Add...), append(removed, c.Remove...)
			}
		}
		if len(added) == 1 && len(removed) == 0 {
			p.record = added[0]
			r, e := lineage.Open(filepath.Join(d.Runs, id)).Record(p.record)
			p.kept = e == nil && r.Membership != nil && r.Membership.Kept
		}
	}
	return nil
}

func (d *db) preview(p *proof) error {
	t := p.binding.Target
	var x branch.Preview
	if json.Unmarshal(p.data, &x) != nil || x.Schema != "ariadne.preview/v1" || x.Status != "succeeded" || !x.InScope || !storage.ID(x.Proposal) {
		return reject(WrongKind, "preview")
	}
	if t.Version != x.Version || t.Path != fmt.Sprintf("workspace/proposals/%s/previews/%d/preview.json", x.Proposal, x.Version) {
		return reject(WrongVersion, "preview")
	}
	disp, e := branch.Open(d.Runs, d.Workspace)
	if e != nil {
		return reject(EvidenceMissing, "workspace")
	}
	defer disp.Close()
	prop, e := disp.Proposal(x.Proposal)
	if e != nil || prop.ContentSHA256 != x.ContentSHA256 {
		return reject(ReplayMismatch, "proposal")
	}
	if e = d.studyRun(prop.Base.Run); e != nil {
		return e
	}
	if _, e = disp.ReadPreview(x.Proposal, x.Version); e != nil {
		return reject(ReplayMismatch, "preview")
	}
	p.preview = t.SHA256
	p.proposal = x.Proposal
	p.version = x.Version
	p.at, e = d.exited(p, "preview", "")
	return e
}

// exited finds the one terminal event of the job that produced a preview or a
// derived run, and returns its time.
func (d *db) exited(p *proof, kind, id string) (string, error) {
	raw, e := storage.Read(d.root, "events.jsonl")
	if e != nil {
		return "", reject(TimeUnknown, "exited")
	}
	if p.changed(bytes.Split(raw, []byte("\n"))...) {
		return "", reject(WrongDigest, "time_source")
	}
	// The time counts only if the whole log can be trusted.
	if d.log == nil {
		_, lines, e := bundle.Journal(d.Runs, d.Workspace, d.Study)
		if e != nil {
			return "", reject(TimeUnknown, "exited")
		}
		d.log = [][]byte{}
		for _, line := range lines {
			d.log = append(d.log, bytes.TrimSuffix(line, []byte("\n")))
		}
	}
	lines := d.log
	sha := p.binding.Target.SHA256
	var at string
	for _, line := range lines {
		var ev jobs.Event
		var j jobs.Job
		if json.Unmarshal(line, &ev) != nil || ev.Type != "exited" || json.Unmarshal(ev.Data, &j) != nil || j.Kind != kind || j.Proposal != p.proposal || j.Version != p.version || id != "" && id != ev.JobID {
			continue
		}
		if !storage.ID(j.ID) || ev.JobID != j.ID || j.ID != jobs.ID(j.RequestID) || ev.TaskID != j.TaskID || j.Exec != "exited" || j.Outcome != "succeeded" || j.Receipt == nil || at != "" {
			return "", reject(ReplayMismatch, "exited")
		}
		b, err := storage.Read(d.root, "jobs/"+j.ID+"/receipt.json")
		var receipt jobs.Receipt
		if err != nil || json.Unmarshal(b, &receipt) != nil || !reflect.DeepEqual(&receipt, j.Receipt) || receipt.Outcome != "succeeded" || receipt.JobID != j.ID {
			return "", reject(ReplayMismatch, "receipt")
		}
		if kind == "run" && j.CheckRunReceipt(j.RequestID, p.run, sha, &receipt) != nil || kind == "preview" && (!receipt.Complete || receipt.Version != p.version || receipt.PreviewSHA256 != sha) {
			return "", reject(ReplayMismatch, "receipt")
		}
		at = ev.At
		p.source = &TimeSource{"workspace/events.jsonl", estmodel.SHA(line)}
	}
	if !validTime(at) {
		return "", reject(TimeUnknown, "exited")
	}
	return at, nil
}

func (d *db) view(p *proof) error {
	t := p.binding.Target
	var ev struct {
		Seq             int
		Type, At, Actor string
		RequestID       string `json:"request_id"`
		Pos             struct {
			Place struct {
				Branch, Run, Map string
				SHA              string `json:"run_sha256"`
				Object           objectRef
				Context          json.RawMessage
			}
			Viewport, Filters, Breakpoint, Discussion json.RawMessage
			Version                                   *int
		}
	}
	if t.Path != "workspace/sessions/"+d.Study.Key()+"/activity.jsonl" {
		return reject(WrongStudy, "view")
	}
	if json.Unmarshal(p.data, &ev) != nil {
		return reject(Invalid, "view")
	}
	pos := ev.Pos
	place := pos.Place
	if ev.Type != "view" || ev.Seq < 1 || ev.Actor != "researcher" || !storage.ID(ev.RequestID) || pos.Version == nil || *pos.Version != 0 || string(pos.Breakpoint) != "null" || string(pos.Discussion) != "null" || len(pos.Viewport) == 0 || len(pos.Filters) == 0 || place.Branch == "" || place.Map == "" || len(place.Context) == 0 || place.Object.ID == "" || place.Object.Kind == "" {
		return reject(Invalid, "view")
	}
	if e := d.studyRun(place.Run); e != nil {
		return e
	}
	v, e := estmodel.Archive(d.Runs, place.Run)
	if e != nil {
		return reject(EvidenceMissing, "view.run")
	}
	defer v.Close()
	if v.RunSHA256() != place.SHA {
		return reject(WrongDigest, "view.run")
	}
	if place.Object.Version != t.Version {
		return reject(WrongVersion, "view")
	}
	p.at = ev.At
	p.object = place.Object
	return nil
}
