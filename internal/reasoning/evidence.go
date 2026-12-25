package reasoning

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/reqid"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust"
)

// File is where a material came from and what it holds. The bytes lie in the
// library of the study, so nothing that happens to the original matters. For a
// run it is <run>/run.json in the archive.
type File struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// Work is the study that a material reports. A preprint, the published paper and
// a commentary on it share one.
type Work struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type Evidence struct {
	placed
	Kind    string     `json:"kind"`
	File    File       `json:"file"`
	Work    Work       `json:"work"`
	Title   string     `json:"title"`
	AddedBy refs.Actor `json:"added_by"`
	At      time.Time  `json:"at"`
	// Reason is why the researcher corrected an earlier version.
	Reason string `json:"reason,omitempty"`
}

type EvidenceRequest struct {
	RequestID string `json:"request_id"`
	Kind      string `json:"kind"`
	File      File   `json:"file"`
	Work      Work   `json:"work"`
	Title     string `json:"title"`
}

// Material is a piece of evidence as it is on record.
type Material struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
	Evidence
}

// evidenceID comes from the content, so the same content under another title is
// the same evidence.
func evidenceID(sha string) string { return "e-" + sha[:min(40, len(sha))] }

// newID names what a request creates.
func newID(prefix, request string, study refs.Study) string {
	return prefix + reqid.Child(request, "reasoning", study.Dir())[1:]
}

func digest(s string) bool {
	return len(s) == 64 && strings.Trim(s, "0123456789abcdef") == ""
}

func (w *Work) check(kind, sha string) error {
	if !one(w.Version, "preprint", "published", "commentary", "dataset", "other") {
		return invalid("work.version")
	}
	if blank(w.ID) {
		if kind == "literature" {
			return invalid("work.id")
		}
		w.ID = "file:" + sha
	}
	return nil
}

// AddEvidence registers a material. What was registered before comes back under
// its first id, whatever it is called now.
func (s *Store) AddEvidence(study refs.Study, by refs.Actor, q EvidenceRequest) (Material, error) {
	r := s.request(study, by, q.RequestID, "evidence", q)
	r.Empty = true // the content may be there already
	switch {
	case !one(q.Kind, "literature", "data", "run", "note"):
		return Material{}, invalid("kind")
	case !digest(q.File.SHA256) || blank(q.File.Path):
		return Material{}, invalid("file")
	case blank(q.Title):
		return Material{}, invalid("title")
	}
	work, id := q.Work, evidenceID(q.File.SHA256)
	if err := work.check(q.Kind, q.File.SHA256); err != nil {
		return Material{}, err
	}
	_, err := s.write(s.Journal.Write, r, func(o *op) error {
		if n := o.latest(evidence, id); n > 0 {
			_, err := o.cited(id)
			return err
		}
		x := Evidence{o.here(), q.Kind, q.File, work, q.Title, by, o.now.At, ""}
		if err := s.present(study, x); err != nil {
			return err
		}
		return o.put(evidence, id, 0, x)
	})
	if err != nil {
		return Material{}, err
	}
	return s.Material(study, id)
}

type CorrectRequest struct {
	RequestID   string `json:"request_id"`
	BaseVersion int    `json:"base_version"`
	Work        Work   `json:"work"`
	Title       string `json:"title"`
	Reason      string `json:"reason"`
}

// CorrectEvidence says better which study a material belongs to. What was
// declared before stays on record.
func (s *Store) CorrectEvidence(study refs.Study, by refs.Actor, id string, q CorrectRequest) (Material, error) {
	if !by.IsResearcher() {
		return Material{}, refs.ErrIdentity
	}
	if blank(q.Title) || blank(q.Reason) {
		return Material{}, invalid("title, reason")
	}
	_, err := s.write(s.Journal.Write, s.request(study, by, q.RequestID, "evidence.correct", []any{id, q}), func(o *op) error {
		old, err := o.material(id)
		if err != nil {
			return err
		}
		x := old.Evidence
		x.placed, x.Work, x.Title, x.Reason, x.AddedBy, x.At = o.here(), q.Work, q.Title, q.Reason, by, o.now.At
		if err = x.Work.check(x.Kind, x.File.SHA256); err != nil {
			return err
		}
		return o.put(evidence, id, q.BaseVersion, x)
	})
	if err != nil {
		return Material{}, err
	}
	return s.Material(study, id)
}

func (o *op) material(id string) (Material, error) {
	x, n, sha, err := last[Evidence](o, evidence, id)
	return Material{id, n, sha, x}, err
}

// cited is a material that something new is to rest on. What rested on it before
// can still be read when it is gone.
func (o *op) cited(id string) (Material, error) {
	m, err := o.material(id)
	if err == nil {
		err = o.store.present(o.Study, m.Evidence)
	}
	return m, err
}

// trusted looks at runs once more, as they can have been put in quarantine since
// they were read.
func (o *op) trusted(list ...Tested) error {
	for _, x := range list {
		if err := trust.Run(o.store.Runs, o.store.Workspace, o.Study, x.Run, x.RunSHA256); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Material(study refs.Study, id string) (m Material, err error) {
	err = s.read(study, func(o *op) error { m, err = o.material(id); return err })
	return m, err
}

// Damaged names the records of a list that cannot be read any more.
type Damaged struct {
	ID    string `json:"id"`
	Error string `json:"error"`
}

// each reads the newest version of every record of a kind. One that is damaged
// does not hide the others.
func each[T any](o *op, kind string, get func(id string) (T, error)) ([]T, []Damaged) {
	out, bad := []T{}, []Damaged{}
	for _, id := range o.ids(kind) {
		if x, err := get(id); err != nil {
			bad = append(bad, Damaged{id, err.Error()})
		} else {
			out = append(out, x)
		}
	}
	return out, bad
}

func (s *Store) Materials(study refs.Study) (list []Material, bad []Damaged, err error) {
	err = s.read(study, func(o *op) error { list, bad = each(o, evidence, o.material); return nil })
	return list, bad, err
}

// present checks that a material is still there and the same. A run also has to be
// one that can be trusted. It takes no lock.
func (s *Store) present(study refs.Study, x Evidence) error {
	if x.Kind == "run" {
		run, ok := strings.CutSuffix(x.File.Path, "/run.json")
		if !ok {
			return invalid("file.path")
		}
		return trust.Run(s.Runs, s.Workspace, study, run, x.File.SHA256)
	}
	b, err := s.Journal.Kept(study, "files/"+x.File.SHA256)
	if err == nil && fs.Hash(b) != x.File.SHA256 {
		err = refs.ErrDamaged
	}
	return err
}

// Reason is one ground of a rejection, and what would remove it.
type Reason struct {
	ID               string `json:"id"`
	Text             string `json:"text"`
	ResolveCondition string `json:"resolve_condition"`
}

// Scope is copied from the decision.
type Scope struct {
	Target      record.Ref    `json:"target"`
	ClaimSHA256 string        `json:"claim_sha256"`
	Impact      record.Impact `json:"impact"`
}

type Reasons struct {
	placed
	Decision       string    `json:"decision"`
	DecisionSHA256 string    `json:"decision_sha256"`
	Reasons        []Reason  `json:"reasons"`
	Considered     []string  `json:"considered"`
	Scope          Scope     `json:"scope"`
	At             time.Time `json:"at"`
}

type ReasonsRequest struct {
	RequestID   string   `json:"request_id"`
	BaseVersion int      `json:"base_version"`
	Reasons     []Reason `json:"reasons"`
	Considered  []string `json:"considered"`
}

// Rejection is a version of the grounds of a rejection.
type Rejection struct {
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
	Reasons
	WithdrawnBy string `json:"withdrawn_by,omitempty"`
}

// rejected reads a rejection from the decisions of the researcher, with the digest
// of its file. There is no other place where one could come from.
func (s *Store) rejected(study refs.Study, id string) (d *record.Decision, sha, withdrawn string, err error) {
	log, err := record.All(s.Journal.Root)
	if err != nil {
		return nil, "", "", err
	}
	d = log.Find(id)
	if d == nil {
		return nil, "", "", refs.ErrNotFound
	}
	if d.Study != study {
		return nil, "", "", refs.ErrStudy
	}
	if d.Kind != record.Reject || d.Hold == nil {
		return nil, "", "", invalid("decision")
	}
	b, err := s.Journal.Root.ReadFile(record.Path(id))
	return d, fs.Hash(b), log.WithdrawnBy(id), err
}

// WriteReasons spells out the grounds of a rejection. A new version ends the
// requests that answered the one before.
func (s *Store) WriteReasons(study refs.Study, by refs.Actor, decision string, q ReasonsRequest) (Rejection, error) {
	if !by.IsResearcher() {
		return Rejection{}, refs.ErrIdentity
	}
	seen := map[string]bool{}
	for _, r := range q.Reasons {
		if !fs.ID(r.ID) || seen[r.ID] || blank(r.Text) || blank(r.ResolveCondition) {
			return Rejection{}, invalid("reasons")
		}
		seen[r.ID] = true
	}
	if len(seen) == 0 {
		return Rejection{}, invalid("reasons")
	}
	if q.Considered == nil {
		return Rejection{}, invalid("considered")
	}
	res, err := s.write(s.Journal.Write, s.request(study, by, q.RequestID, "rejection", []any{decision, q}), func(o *op) error {
		d, sha, withdrawn, err := s.rejected(study, decision)
		if err != nil {
			return err
		}
		if withdrawn != "" {
			return ErrWithdrawn
		}
		for _, id := range q.Considered {
			if _, err = o.material(id); err != nil {
				return err
			}
		}
		h := d.Hold
		return o.put(rejection, decision, q.BaseVersion, Reasons{o.here(), decision, sha, q.Reasons, q.Considered, Scope{h.Target, h.ClaimSHA256, h.Impact}, o.now.At})
	})
	if err != nil {
		return Rejection{}, err
	}
	x, ref, err := output[Reasons](res, rejection)
	return Rejection{ref.Version, ref.SHA256, x, ""}, err
}

// rejection reads the newest grounds of a rejection and whether it is in force.
func (o *op) rejection(id string) (Rejection, error) {
	x, n, sha, err := last[Reasons](o, rejection, id)
	if err != nil {
		return Rejection{}, err
	}
	_, now, withdrawn, err := o.store.rejected(o.Study, id)
	if err == nil && now != x.DecisionSHA256 {
		err = refs.ErrDamaged // a decision never changes
	}
	return Rejection{n, sha, x, withdrawn}, err
}

func (s *Store) Rejection(study refs.Study, decision string) (r Rejection, err error) {
	err = s.read(study, func(o *op) error { r, err = o.rejection(decision); return err })
	return r, err
}

func (s *Store) Rejections(study refs.Study) (list []Rejection, bad []Damaged, err error) {
	err = s.read(study, func(o *op) error { list, bad = each(o, rejection, o.rejection); return nil })
	return list, bad, err
}

// considered are the digests and the works that the researcher knew when the
// direction was rejected. What an earlier version of the grounds names still
// counts, and so does what the decision itself rests on.
func (o *op) considered(id string) (files, works map[string]bool, err error) {
	files, works = map[string]bool{}, map[string]bool{}
	d, _, _, err := o.store.rejected(o.Study, id)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range slices.Concat(d.Evidence, d.Inputs) {
		if r.SHA256 == "" {
			continue
		}
		files[r.SHA256], works["file:"+r.SHA256] = true, true
		if id := evidenceID(r.SHA256); o.latest(evidence, id) > 0 {
			m, err := o.material(id)
			if err != nil {
				return nil, nil, err
			}
			works[m.Work.ID] = true
		}
	}
	for n := range o.latest(rejection, id) {
		x, _, err := load[Reasons](o, rejection, id, n+1)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range x.Considered {
			m, err := o.material(e)
			if err != nil {
				return nil, nil, err
			}
			files[m.File.SHA256], works[m.Work.ID] = true, true
		}
	}
	return files, works, nil
}

// gone says whether an error is about the thing itself, and not about the disk.
func gone(err error) bool {
	return errors.Is(err, refs.ErrNotFound) || errors.Is(err, refs.ErrDamaged) || errors.Is(err, refs.ErrDigest) ||
		errors.Is(err, refs.ErrStudy) || errors.Is(err, trust.ErrUntrusted) || errors.Is(err, trust.ErrUnknown)
}
