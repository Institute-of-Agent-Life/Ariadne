package ruleset

import (
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const (
	listKind     = "rule_list"
	decisionKind = "research_decision"
)

// Stored is a line of the list of all that this package has stored in a study. A
// folder does not tell that a file of it is gone, or is an older one, so nothing is
// read that is not as it is listed.
type Stored struct {
	Seq int      `json:"seq"`
	Ref refs.Ref `json:"ref"`
	// What a run, a proposal or the word about one is about. So nobody opens the
	// file for that, and one that cannot be read keeps nobody from the others.
	Ruleset *refs.Ref `json:"ruleset"`
	Dataset *refs.Ref `json:"dataset"`
}

func (x *Stored) about(ruleset, dataset refs.Ref) bool {
	return x.Ruleset != nil && x.Dataset != nil && *x.Ruleset == ruleset && *x.Dataset == dataset
}

// onList are the kinds of which every version is on the list.
var onList = []string{"rule", "ruleset", "rule_run", "rule_adoption", "rule_correction", "rule_suggestion", "similar", "audit_policy", logEndKind}

// list reads that of this study, or of one beside it.
func (r *Reader) list(study refs.Study) ([]Stored, error) {
	if all, ok := r.lists[study]; ok {
		return all, nil
	}
	lines, err := r.whole(study, listKind, refs.Sole)
	if err != nil {
		return nil, err
	}
	all := []Stored{}
	for _, b := range lines {
		x, err := line[Stored](b)
		if err != nil || x.Dataset == nil && one(x.Ref.Kind, "rule_run", "rule_suggestion", decisionKind) || x.Ruleset == nil && x.Ref.Kind == "rule_run" {
			return nil, refs.ErrDamaged
		}
		all = append(all, x)
	}
	r.lists[study] = all
	return all, nil
}

// enlist adds a line. The change seals the list once it is planned.
func (r *Reader) enlist(tx *refs.Tx, x Stored) error {
	all, err := r.list(r.Study)
	if err != nil {
		return err // nothing goes on after a line that is lost
	}
	if _, err = tx.Append(listKind, refs.Sole, func(seq int) any { x.Seq = seq; return x }); err != nil {
		return err
	}
	r.lists[r.Study], r.enlisted = append(all, x), true
	return nil
}

// put stores a version of something and lists it.
func (r *Reader) put(tx *refs.Tx, kind, id string, base int, content any) (refs.Object, error) {
	if _, err := r.Latest(kind, id); err != nil && !isMissing(err) {
		return refs.Object{}, err
	}
	o, err := tx.Put(kind, id, base, content)
	if err != nil {
		return refs.Object{}, err
	}
	at := Stored{Ref: o.Ref}
	switch x := content.(type) {
	case Run:
		at.Ruleset, at.Dataset = &x.Ruleset, &x.Dataset
	case Suggestion:
		at.Ruleset, at.Dataset = x.Ruleset, &x.Dataset
	}
	return o, r.enlist(tx, at)
}

const last = -1

// Latest reads the last version of something, which has to be the last on the list.
func (r *Reader) Latest(kind, id string) (refs.Object, error) {
	o, err := r.Reader.Latest(kind, id)
	return r.held(r.Study, kind, id, last, o, err)
}

// Version reads one version of something.
func (r *Reader) Version(kind, id string, version int) (refs.Object, error) {
	return r.version(r.Study, kind, id, version)
}

func (r *Reader) version(study refs.Study, kind, id string, version int) (refs.Object, error) {
	v, err := r.Beside(study)
	if err != nil {
		return refs.Object{}, err
	}
	o, err := v.Version(kind, id, version)
	return r.held(study, kind, id, version, o, err)
}

// held compares what was read, or that there was nothing, with the list.
func (r *Reader) held(study refs.Study, kind, id string, version int, o refs.Object, err error) (refs.Object, error) {
	if !slices.Contains(onList, kind) || err != nil && !isMissing(err) {
		return o, err
	}
	all, failed := r.list(study)
	if failed != nil {
		return refs.Object{}, failed
	}
	var want refs.Ref
	for _, x := range all {
		if x.Ref.Kind == kind && x.Ref.ID == id && (version == last || x.Ref.Version == version) {
			want = x.Ref
		}
	}
	if o.Ref != want {
		return refs.Object{}, refs.ErrDamaged
	}
	return o, err
}

// every lists what the study has stored of a kind without reading it.
func (r *Reader) every(kind string) ([]Stored, error) {
	all, err := r.list(r.Study)
	if err != nil {
		return nil, err
	}
	out := slices.DeleteFunc(slices.Clone(all), func(x Stored) bool { return x.Ref.Kind != kind })
	ids, err := r.IDs(kind)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if !slices.ContainsFunc(out, func(x Stored) bool { return x.Ref.ID == id }) {
			return nil, refs.ErrDamaged
		}
	}
	return out, nil
}
