package verify

import (
	"errors"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// PublicRef is a reference as others may see it. The digest of what was computed
// from sealed data would tell two results apart, so a random token stands for it.
type PublicRef struct {
	Study   refs.Study `json:"study"`
	Kind    string     `json:"kind"`
	ID      string     `json:"id"`
	Version int        `json:"version"`
	SHA256  string     `json:"sha256,omitempty"`
	Token   string     `json:"ref_token,omitempty"`
}

// tokened keeps the digest that a token stands for. Only the core reads it.
type tokened struct {
	Token string   `json:"token"`
	Ref   refs.Ref `json:"ref"`
}

func tokenID(r refs.Ref) (string, error) {
	sha, err := refs.Digest([]any{r.Kind, r.ID, r.Version})
	return "t-" + sha[:min(40, len(sha))], err
}

func (o *op) tokened(r refs.Ref) (*tokened, error) {
	id, err := tokenID(r)
	if err != nil {
		return nil, err
	}
	x, err := o.Version("ref_token", id, 0)
	if errors.Is(err, refs.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t, err := refs.Read[tokened](x)
	if err == nil && t.Ref != r {
		err = ErrChanged
	}
	return &t, err
}

// hide gives a reference its token, once.
func (o *op) hide(r refs.Ref) error {
	if old, err := o.tokened(r); err != nil || old != nil {
		return err
	}
	id, err := tokenID(r)
	if err != nil {
		return err
	}
	token, err := o.store.token()
	if err == nil {
		_, err = o.put("ref_token", id, 0, tokened{token, r})
	}
	return err
}

// public is the only way in which a reference leaves the core that anything
// sealed could be told from.
func (o *op) public(r refs.Ref) (PublicRef, error) {
	out := PublicRef{Study: r.Study, Kind: r.Kind, ID: r.ID, Version: r.Version}
	if secret, err := o.covers(r); err != nil || secret {
		return out, err
	}
	t, err := o.tokened(r)
	if err != nil {
		return out, err
	}
	if t != nil {
		out.Token = t.Token
		return out, nil
	}
	closed := slices.Contains([]string{"snapshot", "protocol", "authorization"}, r.Kind)
	if r.Kind == "dataset" {
		closed, err = o.sealed(r)
	}
	if closed || err != nil {
		return out, errors.Join(refs.ErrDamaged, err) // its token is lost
	}
	out.SHA256 = r.SHA256
	return out, nil
}

// covers says that the content of an object can name the digest of something
// sealed, or was made from it. Its own digest is left out, and nothing stands in
// for it.
func (o *op) covers(r refs.Ref) (bool, error) {
	if r.Kind == "run" {
		u, err := o.find(func(u Use) bool { return u.Run == r.ID })
		return u != nil, err
	}
	return slices.Contains([]string{"exposure", "unit_domain", "research_decision"}, r.Kind), nil
}

// sealed reports whether a snapshot was made of a source.
func (o *op) sealed(source refs.Ref) (bool, error) {
	ids, err := o.IDs("snapshot")
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		v, err := o.Version("snapshot", id, 0)
		if err != nil {
			return false, err
		}
		x, err := refs.Read[Snapshot](v)
		if err != nil || x.Source == source {
			return err == nil, err
		}
	}
	return false, nil
}

func (o *op) publics(list []refs.Ref) ([]PublicRef, error) {
	out := []PublicRef{}
	for _, r := range list {
		x, err := o.public(r)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

func (o *op) publicOr(r *refs.Ref) (*PublicRef, error) {
	if r == nil {
		return nil, nil
	}
	x, err := o.public(*r)
	return &x, err
}

// PublicProtocol lists what may be seen of a protocol, member by member. A new
// member of a protocol stays inside until it is added here.
type PublicProtocol struct {
	Schema           string          `json:"schema"`
	Origin           PublicOrigin    `json:"origin"`
	Hypothesis       *refs.Ref       `json:"hypothesis"`
	Design           *refs.Ref       `json:"design"`
	Arms             []Arm           `json:"arms"`
	StopRule         string          `json:"stop_rule"`
	RevisionCriteria []Criterion     `json:"revision_criteria"`
	Data             PublicData      `json:"data"`
	Caps             Caps            `json:"caps"`
	Reveal           Rule            `json:"reveal"`
	Launch           *refs.Ref       `json:"launch"`
	Received         *refs.Ref       `json:"received"`
	Assignment       *Assignment     `json:"assignment"`
	PilotOverlap     []PublicOverlap `json:"pilot_overlap"`
	Amends           *PublicRef      `json:"amends"`
	Corrects         *PublicWrong    `json:"corrects"`
}

type PublicOrigin struct {
	Exploration []PublicRef `json:"exploration"`
	Branch      string      `json:"branch"`
	Reason      string      `json:"reason"`
}

type PublicData struct {
	Snapshot   *PublicRef `json:"snapshot"`
	PublishedN int        `json:"published_n"`
}

type PublicOverlap struct {
	Source   PublicRef  `json:"source"`
	Domain   PublicRef  `json:"domain"`
	Count    int        `json:"count"`
	Decision *PublicRef `json:"decision"`
}

// PublicWrong names a run by its slot, since the run was made from the data.
type PublicWrong struct {
	Protocol PublicRef `json:"protocol"`
	Slot     string    `json:"slot"`
	Reason   string    `json:"reason"`
}

func (o *op) project(p Protocol) (PublicProtocol, error) {
	out := PublicProtocol{Schema: p.Schema, Origin: PublicOrigin{Branch: p.Origin.Branch, Reason: p.Origin.Reason}, Hypothesis: p.Hypothesis, Design: p.Design, Arms: p.Arms,
		StopRule: p.StopRule, RevisionCriteria: p.RevisionCriteria, Caps: p.Caps, Reveal: p.Reveal, Launch: p.Launch,
		Received: p.Received, Assignment: p.Assignment, PilotOverlap: []PublicOverlap{}}
	out.Data.PublishedN = p.Data.PublishedN
	var err error
	if out.Origin.Exploration, err = o.publics(p.Origin.Exploration); err != nil {
		return out, err
	}
	if out.Data.Snapshot, err = o.publicOr(p.Data.Snapshot); err != nil {
		return out, err
	}
	if out.PilotOverlap, err = o.overlaps(p.PilotOverlap); err != nil {
		return out, err
	}
	if out.Amends, err = o.publicOr(p.Amends); err != nil || p.Corrects == nil {
		return out, err
	}
	wrong, err := o.public(p.Corrects.Protocol)
	out.Corrects = &PublicWrong{wrong, p.Corrects.Slot, p.Corrects.Reason}
	return out, err
}

func (o *op) overlaps(list []Overlap) ([]PublicOverlap, error) {
	out := []PublicOverlap{}
	for _, x := range list {
		both, err := o.publics([]refs.Ref{x.Source, x.Domain})
		if err != nil {
			return nil, err
		}
		decision, err := o.publicOr(x.Decision)
		if err != nil {
			return nil, err
		}
		out = append(out, PublicOverlap{both[0], both[1], x.Count, decision})
	}
	return out, nil
}

// PublicCriterion names a criterion by its parts, so that no client has to take
// its id apart.
type PublicCriterion struct {
	Protocol string   `json:"protocol"`
	Version  int      `json:"version"`
	Arm      string   `json:"arm"`
	ID       string   `json:"id"`
	Ref      refs.Ref `json:"ref"`
}
