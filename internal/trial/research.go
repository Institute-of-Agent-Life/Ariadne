package trial

import (
	"encoding/json"
	"errors"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	versionfs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// decisions returns every decision of the workspace. Only the whole log can tell
// whether one of them stands, so nothing is verified while a part is damaged, or
// while one that was cut off is not in the log yet.
func (d *db) decisions() (record.Log, error) {
	before, e := record.Unfinished(d.root)
	log, bad := record.All(d.root)
	after, late := record.Unfinished(d.root)
	if errors.Join(e, bad, late) != nil || before != "" || after != "" {
		return nil, reject(ReplayUnavailable, "decision")
	}
	return log, nil
}

// decision finds a decision of the researcher that evidence cites.
func (d *db) decision(p *proof) error {
	id := strings.TrimSuffix(path.Base(p.binding.Target.Path), ".json")
	if p.binding.Target.Path != "workspace/"+record.Path(id) {
		return reject(WrongKind, "decision")
	}
	log, e := d.decisions()
	if e != nil {
		return e
	}
	x := log.Find(id)
	if x == nil {
		return reject(EvidenceMissing, "target") // another spelling opened the file
	}
	if x.Study != record.Study(d.Study) {
		return reject(WrongStudy, "decision")
	}
	if (p.binding.Kind == Withdraw) != (x.Withdraw != nil) {
		return reject(WrongKind, "decision")
	}
	// What was withdrawn after the session still stood during it.
	if by := log.Find(log.WithdrawnBy(id)); by != nil && !instant(by.At).After(instant(p.until)) {
		return reject(Invalid, "withdrawn")
	}
	p.at, p.decision = x.At, x
	if w := x.Withdraw; w != nil {
		old := log.Find(w.TargetDecision)
		if x.Input("decision").SHA256 != versionfs.Digest(old) {
			return reject(WrongDigest, "target_decision")
		}
		if instant(old.At).After(instant(x.At)) {
			return reject(Invalid, "target_decision")
		}
		return d.withdrawal(p, log, old)
	}
	return nil
}

// withdrawal finds the run that a withdrawal ended and the one that it went back
// to. What it was meant to do does not count, only what applied afterwards.
func (d *db) withdrawal(p *proof, log record.Log, old *record.Decision) error {
	x := p.decision
	line, e := decision.Chosen(d.root, log, x.Study)
	if e != nil {
		return reject(ReplayUnavailable, "mainline")
	}
	chosen := func(version int) record.Ref {
		m := line[version-1]
		return record.Ref{Kind: "run", ID: m.Run, SHA256: m.RunSHA256}
	}
	// One run can be chosen again for more, or with other notes.
	alike := func(a, b decision.Mainline) bool {
		return a.Branch == b.Branch && a.Run == b.Run && a.RunSHA256 == b.RunSHA256 && a.Scope == b.Scope && maps.Equal(a.Notes, b.Notes)
	}
	run, e := d.taken(old)
	if e != nil {
		return e
	}
	p.back, p.restored = run, true
	var before decision.Mainline
	if out := old.Output("mainline"); out != nil {
		again := x.Output("mainline").Version
		p.back, before = chosen(again), line[again-1]
		// The first choice also wrote what applied before it, if anything did.
		p.restored = out.Version > 1 && alike(before, line[out.Version-2])
	}
	// Until then another decision can have put the same run in force.
	then := log[:slices.IndexFunc(log, func(y record.Decision) bool { return y.ID == x.ID })+1]
	var now record.Ref
	for _, y := range then {
		if out := y.Output("mainline"); y.Study == x.Study && out != nil {
			now = chosen(out.Version)
		}
	}
	for _, y := range then.Effective() {
		if now == run || y.Exception == nil {
			continue
		}
		if now, e = d.taken(&y); e != nil {
			return e
		}
	}
	if p.run = run; now == run {
		p.run, p.restored = record.Ref{}, false
	}
	if p.restored {
		d.pinned(p, before)
	}
	return nil
}

// pinned reads the notes that a version of the mainline names, and only those: they
// are no output of a decision, so nothing else has compared them.
func (d *db) pinned(p *proof, m decision.Mainline) {
	for _, node := range slices.Sorted(maps.Keys(m.Notes)) {
		n := m.Notes[node]
		name := record.NoteFile(m.Study, m.Branch, node, n)
		raw, e := storage.Read(d.root, name)
		if e = errors.Join(e, notes.Check(d.root, notes.Key{Study: refs.Study(m.Study), Branch: m.Branch, Node: node}, n)); e != nil {
			p.lost = true
			continue
		}
		p.files = append(p.files, Target{"workspace/" + name, estmodel.SHA(raw), n})
	}
}

// taken is the run that a decision put in force. An adoption with a conflict never
// did, and the kinds that are not about a result have none.
func (d *db) taken(x *record.Decision) (record.Ref, error) {
	if x.Hold != nil {
		return record.Ref{}, nil // its input is the run that the proposal starts from
	}
	if x.Exception != nil {
		var a branch.AdoptionState
		raw, e := storage.Read(d.root, "adoptions/"+x.Output("adoption").ID+".json")
		if e != nil || json.Unmarshal(raw, &a.Adoption) != nil {
			return record.Ref{}, reject(ReplayUnavailable, "adoption")
		}
		if !a.Effective() {
			return record.Ref{}, nil
		}
	}
	return x.Input("run"), nil
}
