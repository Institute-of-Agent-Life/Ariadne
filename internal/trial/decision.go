package trial

import (
	"errors"
	"io/fs"
	"reflect"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

func (d *db) pinned(ref SessionRef) (Session, error) {
	cut := 0
	if ref.Correction != nil {
		cut = *ref.Correction
		if cut < 1 {
			return Session{}, reject(WrongVersion, "correction")
		}
	}
	s, e := d.session(ref.ID, cut)
	if e != nil {
		return s, e
	}
	if s.EndSHA256 != ref.EndSHA256 {
		return s, reject(WrongDigest, "end_sha256")
	}
	return s, nil
}

func (d *db) assessDecision(v Decision) ([]Session, error) {
	starts, lock, e := d.starts()
	if e != nil {
		return nil, e
	}
	if lock.Version == 0 || lock != v.Criteria {
		return nil, reject(Unlocked, "criteria")
	}
	var c Criteria
	b, e := d.read(version("criteria", lock.Version), &c)
	if e != nil || c.AfterStart || estmodel.SHA(b) != lock.SHA256 {
		return nil, reject(Unlocked, "criteria")
	}
	if !slices.Contains([]Outcome{Stop, Continue, Rework, Narrow}, v.Outcome) || v.DecidedBy == "" || v.Reason == "" || v.ToolOutcome == "" || v.HypothesisOutcome == "" {
		return nil, reject(Invalid, "decision")
	}
	todo := map[string]bool{}
	for _, item := range c.Criteria {
		todo[item.ID] = true
	}
	var sessions []Session
	var failed []Start
	used := map[string]SessionRef{}
	for _, a := range v.PerCriterion {
		if !todo[a.ID] || len(a.Sessions) == 0 {
			return nil, reject(Invalid, "per_criterion")
		}
		delete(todo, a.ID)
		for _, ref := range a.Sessions {
			s, e := d.pinned(ref)
			if e != nil {
				return nil, e
			}
			if old, ok := used[s.ID]; ok && !reflect.DeepEqual(old, ref) {
				return nil, reject(Conflict, "correction")
			} else if !ok {
				sessions = append(sessions, s)
				used[s.ID] = ref
			}
			if !a.Met {
				failed = append(failed, s.Start)
			}
		}
	}
	if len(todo) > 0 {
		return nil, reject(Invalid, "per_criterion")
	}
	if len(failed) > 0 && v.Outcome != Stop || v.Retest != nil {
		if v.Retest == nil {
			return nil, reject(RetestMissing, "retest")
		}
		test, e := d.pinned(*v.Retest)
		if e != nil {
			return nil, e
		}
		var registry Materials
		if _, e = d.read("materials.json", &registry); e != nil || adoption(test.Start, test.latest()) != "" {
			return nil, reject(RetestMissing, "retest")
		}
		items := map[string]Material{}
		for _, m := range registry.Materials {
			items[m.ID] = m
		}
		x := test.Start
		for _, a := range starts {
			if a.Seq < x.Seq && a.Participant.Code == x.Participant.Code && a.Material == x.Material {
				return nil, reject(RetestMissing, "retest")
			}
		}
		for _, a := range failed {
			if a.Seq >= x.Seq || a.Participant != x.Participant || a.Task != x.Task || a.Equiv != x.Equiv || a.Difficulty != x.Difficulty || items[x.Material] != (Material{x.Material, x.Equiv, x.Difficulty}) || items[a.Material] != (Material{a.Material, a.Equiv, a.Difficulty}) {
				return nil, reject(RetestMissing, "retest")
			}
		}
		sessions = append(sessions, test)
	}
	return sessions, nil
}

func (s Store) Decision(req, id string, v Decision) (*Decision, error) {
	return write(s, req, "decision/"+id, 0, v, func(d *db, x *Decision) (string, error) {
		if !storage.ID(id) {
			return "", reject(Invalid, "id")
		}
		x.Schema = "ariadne.trial-decision/v1"
		_, e := d.assessDecision(*x)
		return "decisions/" + id + ".json", e
	})
}

func (s Store) ReplayDecision(id string) (Summary, error) {
	d, e := s.open()
	if e != nil {
		return Summary{}, e
	}
	defer d.root.Close()
	var v Decision
	if !storage.ID(id) {
		return Summary{}, reject(Invalid, "id")
	}
	if _, e = d.read("decisions/"+id+".json", &v); e != nil || v.Schema != "ariadne.trial-decision/v1" {
		return Summary{}, reject(EvidenceMissing, "decision")
	}
	sessions, e := d.assessDecision(v)
	if e != nil {
		return Summary{}, safe(e)
	}
	return Summarize(sessions), nil
}

func stages(p Progress) []*Milestone {
	return []*Milestone{p.Written, p.Implemented, p.Run, p.FieldPassed}
}

func (s Store) Revision(req, id string, base int, v Revision) (*Revision, error) {
	return write(s, req, "revision/"+id, base, v, func(d *db, x *Revision) (string, error) {
		if !storage.ID(id) || !storage.ID(x.DecisionRef) || x.Rule == "" || x.Original == "" || x.Change == "" || x.Acceptance == "" {
			return "", reject(Invalid, "revision")
		}
		var dec Decision
		if _, e := d.read("decisions/"+x.DecisionRef+".json", &dec); e != nil || dec.Schema != "ariadne.trial-decision/v1" {
			return "", reject(EvidenceMissing, "decision_ref")
		}
		p := "revisions/" + id + ".json"
		names, e := d.names("revisions")
		if e != nil {
			return "", e
		}
		for _, name := range names {
			var other Revision
			if _, e = d.read("revisions/"+name, &other); e != nil {
				return "", e
			}
			if name != id+".json" && other.Rule == x.Rule && other.DecisionRef == x.DecisionRef {
				return "", reject(Conflict, "rule")
			}
		}
		var old Revision
		if _, e = d.read(p, &old); e != nil && !errors.Is(e, fs.ErrNotExist) {
			return "", e
		}
		if base != old.Version {
			return "", reject(Conflict, "base_version")
		}
		x.Schema = "ariadne.taskbook-revision/v1"
		x.Version = base + 1
		prior := stages(old.Status)
		if base > 0 {
			old.Status = x.Status
			old.Version = x.Version
			if !reflect.DeepEqual(old, *x) {
				return "", reject(Conflict, "rule")
			}
		}
		gap := false
		var last string
		for i, step := range stages(x.Status) {
			if prior[i] != nil && !reflect.DeepEqual(prior[i], step) {
				return "", reject(Conflict, "status")
			}
			if step == nil {
				gap = true
				continue
			}
			if gap || !validTime(step.At) || instant(step.At).Before(instant(last)) || len(step.Evidence) == 0 {
				return "", reject(Invalid, "status")
			}
			last = step.At
		}
		return p, nil
	})
}
