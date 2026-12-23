package trial

import (
	"path"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	versionfs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// decisions returns every decision of the workspace. Only the whole log can tell
// whether one of them stands, so nothing is verified while a part is damaged.
func (d *db) decisions() (record.Log, error) {
	log, e := record.All(d.root)
	if e != nil {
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
		p.run = taken(old)
		p.back = p.run
		if w.FromPoint != nil && w.FromPoint.Kind == "mainline" {
			p.back = taken(x)
		}
	}
	return nil
}

// taken is the run that a decision adopted, made the mainline or went back to.
// The other kinds have none.
func taken(x *record.Decision) record.Ref {
	if x.Hold != nil {
		return record.Ref{} // its input is the run that the proposal starts from
	}
	return x.Input("run")
}
