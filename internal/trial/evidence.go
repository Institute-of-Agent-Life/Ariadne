package trial

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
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
	binding                                  Evidence
	data                                     []byte
	at, exit, proposal, preview, run, record string
	kept                                     bool
	decision                                 p05
	object                                   objectRef
}

func (s Store) Evidence(req, id string, v Evidence) (*Ref, error) {
	x, e := write(s, req, "evidence/"+id, 0, v, func(d *db, b *Evidence) (string, error) {
		if !storage.ID(id) || !storage.ID(b.Session) {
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
	if !storage.ID(ref.ID) {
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
	p := &proof{binding: x}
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
	b, e := storage.Read(d.root, "comparisons/"+id+".saved.json")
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
		exit, e := d.exited("run", x.Proposal, x.Preview.Version, id, p.binding.Target.SHA256, jobs.ID(x.RequestID))
		if e != nil {
			return e
		}
		if instant(exit).Before(instant(v.EndedAt)) {
			return reject(Reversed, "exited")
		}
		p.exit = exit
		for _, c := range x.Changes {
			if c.Lever == "restore_record" && len(c.Add) == 1 {
				p.record = c.Add[0]
				r, e := lineage.Open(filepath.Join(d.Runs, id)).Record(p.record)
				p.kept = e == nil && r.Membership != nil && r.Membership.Kept
			}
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
	p.at, e = d.exited("preview", x.Proposal, x.Version, "", t.SHA256, "")
	return e
}

func (d *db) exited(kind, proposal string, version int, run, sha, id string) (string, error) {
	raw, e := storage.Read(d.root, "events.jsonl")
	if e != nil {
		return "", reject(TimeUnknown, "exited")
	}
	var at string
	for line := range bytes.SplitSeq(raw, []byte("\n")) {
		var ev jobs.Event
		var j jobs.Job
		if json.Unmarshal(line, &ev) != nil || ev.Type != "exited" || json.Unmarshal(ev.Data, &j) != nil || j.Kind != kind || j.Proposal != proposal || j.Version != version || id != "" && id != ev.JobID {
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
		if kind == "run" && j.CheckRunReceipt(j.RequestID, run, sha, &receipt) != nil || kind == "preview" && (!receipt.Complete || receipt.Version != version || receipt.PreviewSHA256 != sha) {
			return "", reject(ReplayMismatch, "receipt")
		}
		at = ev.At
	}
	if !validTime(at) {
		return "", reject(TimeUnknown, "exited")
	}
	return at, nil
}

type objectRef struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version int    `json:"version"`
}
type p05 struct {
	Schema, Kind, At, Reason string
	Study                    Study
	TargetDecision           string    `json:"target_decision"`
	FromPoint                objectRef `json:"from_point"`
	Target                   objectRef `json:"target"`
}

func (d *db) decision(p *proof) error {
	t := p.binding.Target
	x := &p.decision
	if path.Dir(t.Path) != "workspace/decisions" || path.Ext(t.Path) != ".json" || json.Unmarshal(p.data, x) != nil || x.Schema != "ariadne.decision/v1" || (p.binding.Kind == Withdraw) != (x.Kind == "withdraw") {
		return reject(WrongKind, "decision")
	}
	if x.Study != d.Study {
		return reject(WrongStudy, "decision")
	}
	p.at = x.At
	id := strings.TrimSuffix(path.Base(t.Path), ".json")
	if x.Kind == "withdraw" {
		id = x.TargetDecision
		if !storage.ID(id) {
			return reject(Invalid, "target_decision")
		}
		b, e := storage.Read(d.root, "decisions/"+id+".json")
		var old p05
		if e != nil || json.Unmarshal(b, &old) != nil || old.Schema != x.Schema || old.Kind == "withdraw" || old.Kind == "" || !validTime(old.At) || instant(old.At).After(instant(x.At)) {
			return reject(Invalid, "target_decision")
		}
		if old.Study != d.Study {
			return reject(WrongStudy, "target_decision")
		}
		if x.FromPoint.Version < 1 || x.FromPoint.ID == "" || x.FromPoint.Kind == "" {
			return reject(WrongVersion, "from_point")
		}
	}
	list, e := storage.List(d.root, "decisions")
	if e != nil {
		return e
	}
	for _, f := range list {
		if storage.Ignore(f.Name()) || f.IsDir() || path.Ext(f.Name()) != ".json" {
			continue
		}
		b, err := storage.Read(d.root, "decisions/"+f.Name())
		var other p05
		if err != nil || json.Unmarshal(b, &other) != nil || other.Schema != x.Schema || other.Study != d.Study || other.Kind != "withdraw" || other.TargetDecision != id {
			continue
		}
		if x.Kind != "withdraw" || "workspace/decisions/"+f.Name() != t.Path && (!instant(other.At).After(instant(x.At))) {
			return reject(Invalid, "withdrawn")
		}
	}
	return nil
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
