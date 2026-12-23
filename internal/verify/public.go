package verify

import (
	"errors"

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

func (o *op) public(r refs.Ref) (PublicRef, error) {
	out := PublicRef{Study: r.Study, Kind: r.Kind, ID: r.ID, Version: r.Version}
	if r.Kind == "exposure" {
		return out, nil // its line can cover the digest of something sealed
	}
	t, err := o.tokened(r)
	if t != nil {
		out.Token = t.Token
	} else {
		out.SHA256 = r.SHA256
	}
	return out, err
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
	Origin           Origin          `json:"origin"`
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

type PublicData struct {
	Snapshot   *PublicRef `json:"snapshot"`
	PublishedN int        `json:"published_n"`
}

type PublicOverlap struct {
	Source   PublicRef `json:"source"`
	Domain   refs.Ref  `json:"domain"`
	Count    int       `json:"count"`
	Decision *refs.Ref `json:"decision"`
}

// PublicWrong names a run by its slot, since the run was made from the data.
type PublicWrong struct {
	Protocol PublicRef `json:"protocol"`
	Slot     string    `json:"slot"`
	Reason   string    `json:"reason"`
}

func (o *op) project(p Protocol) (PublicProtocol, error) {
	out := PublicProtocol{Schema: p.Schema, Origin: p.Origin, Hypothesis: p.Hypothesis, Design: p.Design, Arms: p.Arms,
		StopRule: p.StopRule, RevisionCriteria: p.RevisionCriteria, Caps: p.Caps, Reveal: p.Reveal, Launch: p.Launch,
		Received: p.Received, Assignment: p.Assignment, PilotOverlap: []PublicOverlap{}}
	out.Data.PublishedN = p.Data.PublishedN
	var err error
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
		source, err := o.public(x.Source)
		if err != nil {
			return nil, err
		}
		out = append(out, PublicOverlap{source, x.Domain, x.Count, x.Decision})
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
