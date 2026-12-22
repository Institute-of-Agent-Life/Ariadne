package trial

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"reflect"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

// measured counts what a session recorded, for the measures whose threshold is
// an upper bound that the core can check.
var measured = map[string]func(*End) int{
	"external_reminders": func(x *End) int { return x.ExternalReminders },
	"help_requests":      func(x *End) int { return x.HelpRequests },
}

func (c Criterion) exceeded(x *End) (bool, error) {
	count := measured[c.Measure]
	if count == nil {
		return false, nil
	}
	var limit *float64
	if json.Unmarshal(storage.JSON(c.Threshold), &limit) != nil || limit == nil {
		return false, reject(Invalid, "threshold")
	}
	return float64(count(x)) > *limit, nil
}

// unusable returns the first evidence failure among the required checks. What a
// participant got wrong is a result and not a failure of the evidence.
func unusable(s Session) Reason {
	for _, code := range slices.Sorted(maps.Keys(required[s.Start.Task])) {
		if s.broken[code] {
			return s.Verified[code]
		}
		switch r := s.Verified[code]; r {
		case "", AnswerMismatch, Reminder, NotKept, WrongVersion:
		default:
			return r
		}
	}
	return ""
}

// digests identifies the exact files that make up one cited session.
func (d *db) digests(id string, cut int) (SessionBasis, error) {
	x := SessionBasis{ID: id}
	sum := func(p, field string) (string, error) {
		b, e := storage.Read(d.root, d.dir()+"/sessions/"+id+"/"+p)
		if e != nil {
			return "", reject(EvidenceMissing, field)
		}
		return estmodel.SHA(b), nil
	}
	var e error
	if x.StartSHA256, e = sum("start.json", "start"); e != nil {
		return x, e
	}
	if x.EndSHA256, e = sum("end.json", "end"); e != nil {
		return x, e
	}
	var chain []string
	for i := 1; i <= cut; i++ {
		v, e := sum(version("corrections", i), "correction")
		if e != nil {
			return x, e
		}
		chain = append(chain, v)
	}
	if cut > 0 {
		x.Correction = &CorrectionBasis{cut, estmodel.SHA(storage.JSON(chain))}
	}
	return x, nil
}

// citation loads the sessions of one decision. Every reference passes through
// add, so a session cited twice is counted once and in one version only.
type citation struct {
	d        *db
	fixed    *DecisionBasis // set on replay
	refs     []SessionRef
	sessions []Session
	basis    []SessionBasis
}

func (c *citation) add(ref SessionRef) (Session, error) {
	cut := 0
	if ref.Correction != nil {
		cut = *ref.Correction
		if cut < 1 {
			return Session{}, reject(WrongVersion, "correction")
		}
	}
	if !storage.NewID(ref.ID) {
		return Session{}, reject(Invalid, "id")
	}
	i := slices.IndexFunc(c.refs, func(v SessionRef) bool { return v.ID == ref.ID })
	if i >= 0 && c.basis[i].EndSHA256 == ref.EndSHA256 {
		if !reflect.DeepEqual(c.refs[i], ref) {
			return Session{}, reject(Conflict, "correction")
		}
		return c.sessions[i], nil
	}
	now, e := c.d.digests(ref.ID, cut)
	if c.fixed != nil {
		if e != nil {
			return Session{}, e
		}
		if !slices.ContainsFunc(c.fixed.Sessions, func(v SessionBasis) bool { return reflect.DeepEqual(v, now) }) {
			return Session{}, reject(WrongDigest, "basis.sessions")
		}
	}
	s, err := c.d.session(ref.ID, cut)
	if err = errors.Join(err, e); err != nil {
		return Session{}, err
	}
	if s.EndSHA256 != ref.EndSHA256 {
		return Session{}, reject(WrongDigest, "end_sha256")
	}
	c.refs, c.sessions, c.basis = append(c.refs, ref), append(c.sessions, s), append(c.basis, now)
	return s, nil
}

// registry returns the materials as registered now, or on replay as they were
// when the decision was made. The request journal keeps replaced versions.
func (d *db) registry(fixed *DecisionBasis) (Materials, string, error) {
	var x Materials
	b, e := d.read("materials.json", &x)
	if fixed == nil {
		if errors.Is(e, fs.ErrNotExist) {
			e = reject(RetestMissing, "retest")
		} else if e == nil {
			e = d.kept("materials.json")
		}
		return x, estmodel.SHA(b), e
	}
	want := fixed.Materials
	if e == nil && x.Version == want.Version {
		if estmodel.SHA(b) != want.SHA256 {
			e = reject(WrongDigest, "basis.materials")
		}
		return x, want.SHA256, e
	}
	names, e := d.names("requests")
	if e != nil {
		return x, "", e
	}
	for _, name := range names {
		var v intent
		if _, e = d.read("requests/"+name, &v); e == nil && v.Path == "materials.json" && estmodel.SHA(v.Body) == want.SHA256 {
			var old Materials
			e = json.Unmarshal(v.Body, &old)
			return old, want.SHA256, e
		}
	}
	return x, "", reject(WrongDigest, "basis.materials")
}

// assessDecision applies the same rules when a decision is made and when it is
// replayed. A replay takes its materials and sessions from the stored basis.
func (d *db) assessDecision(v *Decision, replay bool) ([]Session, error) {
	cited := &citation{d: d}
	var starts map[string]Start
	if replay {
		if v.Basis == nil {
			return nil, reject(EvidenceMissing, "basis")
		}
		cited.fixed = v.Basis
	} else {
		var lock Lock
		var e error
		if starts, lock, e = d.starts(); e != nil {
			return nil, e
		}
		if lock.Version == 0 || lock != v.Criteria {
			return nil, reject(Unlocked, "criteria")
		}
	}
	var c Criteria
	b, e := d.read(version("criteria", v.Criteria.Version), &c)
	if e != nil || c.AfterStart || estmodel.SHA(b) != v.Criteria.SHA256 {
		return nil, reject(Unlocked, "criteria")
	}
	if !slices.Contains([]Outcome{Stop, Continue, Rework, Narrow}, v.Outcome) || v.DecidedBy == "" || v.Reason == "" || v.ToolOutcome == "" || v.HypothesisOutcome == "" {
		return nil, reject(Invalid, "decision")
	}
	todo := map[string]Criterion{}
	for _, item := range c.Criteria {
		todo[item.ID] = item
	}
	var failed []Start
	for _, a := range v.PerCriterion {
		item, ok := todo[a.ID]
		if !ok || len(a.Sessions) == 0 {
			return nil, reject(Invalid, "per_criterion")
		}
		delete(todo, a.ID)
		for _, ref := range a.Sessions {
			s, e := cited.add(ref)
			if e != nil {
				return nil, e
			}
			// Broken evidence shows neither success nor failure. It leaves
			// the researcher free only to stop, and nothing to replay.
			if r := unusable(s); r != "" && (replay || a.Met || v.Outcome != Stop) {
				return nil, reject(r, "per_criterion")
			}
			over, e := item.exceeded(s.latest())
			if e != nil {
				return nil, e
			}
			if a.Met && over {
				return nil, reject(AnswerMismatch, "per_criterion")
			}
			if !a.Met {
				failed = append(failed, s.Start)
			}
		}
	}
	if len(todo) > 0 {
		return nil, reject(Invalid, "per_criterion")
	}
	basis := &DecisionBasis{Materials: MaterialBasis{Used: []Material{}}}
	if len(failed) > 0 && v.Outcome != Stop || v.Retest != nil {
		if v.Retest == nil {
			return nil, reject(RetestMissing, "retest")
		}
		test, e := cited.add(*v.Retest)
		if e != nil {
			return nil, e
		}
		if adoption(test.Start, test.latest()) != "" {
			return nil, reject(RetestMissing, "retest")
		}
		registry, digest, e := d.registry(cited.fixed)
		if e != nil {
			return nil, e
		}
		basis.Materials.Version, basis.Materials.SHA256 = registry.Version, digest
		x := test.Start
		// Seen only while deciding. Starts never change, so a replay need not
		// read sessions that the decision does not cite.
		for _, a := range starts {
			if a.Seq < x.Seq && a.Participant.Code == x.Participant.Code && a.Material == x.Material {
				return nil, reject(RetestMissing, "retest")
			}
		}
		for _, a := range append(failed, x) {
			m := Material{a.Material, a.Equiv, a.Difficulty}
			if !slices.Contains(registry.Materials, m) {
				return nil, reject(RetestMissing, "retest")
			}
			if !slices.Contains(basis.Materials.Used, m) {
				basis.Materials.Used = append(basis.Materials.Used, m)
			}
		}
		for _, a := range failed {
			if a.Seq >= x.Seq || a.Participant != x.Participant || a.Task != x.Task || a.Equiv != x.Equiv || a.Difficulty != x.Difficulty {
				return nil, reject(RetestMissing, "retest")
			}
		}
		if r := unusable(test); r != "" {
			return nil, reject(r, "retest")
		}
	}
	basis.Sessions = cited.basis
	if replay && !reflect.DeepEqual(basis, v.Basis) {
		return nil, reject(WrongDigest, "basis")
	}
	v.Basis = basis
	return cited.sessions, nil
}

func (s Store) Decision(req, id string, v Decision) (*Decision, error) {
	return write(s, req, "decision/"+id, 0, v, func(d *db, x *Decision) (string, error) {
		if !storage.NewID(id) {
			return "", reject(Invalid, "id")
		}
		x.Schema = "ariadne.trial-decision/v1"
		_, e := d.assessDecision(x, false)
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
	if !storage.NewID(id) {
		return Summary{}, reject(Invalid, "id")
	}
	file := "decisions/" + id + ".json"
	if e = d.kept(file); e != nil {
		return Summary{}, safe(e)
	}
	if _, e = d.read(file, &v); e != nil || v.Schema != "ariadne.trial-decision/v1" {
		return Summary{}, reject(EvidenceMissing, "decision")
	}
	sessions, e := d.assessDecision(&v, true)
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
		if !storage.NewID(id) || !storage.NewID(x.DecisionRef) || x.Rule == "" || x.Original == "" || x.Change == "" || x.Acceptance == "" {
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
