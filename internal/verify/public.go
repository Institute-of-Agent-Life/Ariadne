package verify

import (
	"errors"
	"regexp"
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
	if err != nil {
		return "", err
	}
	return "t-" + sha[:40], nil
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
	if err == nil && !drawn.MatchString(t.Token) {
		err = refs.ErrDamaged
	}
	if err == nil && t.Ref != r {
		err = ErrChanged
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

var drawn = regexp.MustCompile(`^[0-9a-f]{32}$`)

// named lists what has a token, of one kind. Each was stored together with its
// token, so one that is not there any more is lost and was not never there.
func (o *op) named(kind string) ([]refs.Ref, error) {
	if o.tokens == nil {
		ids, err := o.IDs("ref_token")
		if err != nil {
			return nil, err
		}
		list := []refs.Ref{}
		for _, id := range ids {
			x, err := o.Version("ref_token", id, 0)
			if err != nil {
				return nil, err
			}
			t, err := refs.Read[tokened](x)
			if err != nil {
				return nil, err
			}
			list = append(list, t.Ref)
		}
		o.tokens = list
	}
	return slices.DeleteFunc(slices.Clone(o.tokens), func(r refs.Ref) bool { return r.Kind != kind }), nil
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
		o.tokens = nil
	}
	return err
}

// public is the only way in which a reference leaves the core that anything
// sealed could be told from.
func (o *op) public(r refs.Ref) (PublicRef, error) {
	out := PublicRef{Study: r.Study, Kind: r.Kind, ID: r.ID, Version: r.Version}
	if slices.Contains(covering, r.Kind) {
		return out, nil
	}
	t, err := o.tokened(r)
	if err != nil {
		return PublicRef{}, err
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
		return PublicRef{}, errors.Join(refs.ErrDamaged, err) // its token is lost
	}
	out.SHA256 = r.SHA256
	return out, nil
}

// covering are the kinds whose content can name the digest of something sealed, or
// was made from it. Their own digest is left out, and nothing stands in for it.
// Whether a run is one of a protocol makes no difference, or that would show.
var covering = []string{"run", "exposure", "unit_domain", "research_decision", "revision"}

// sealed reports whether a snapshot was made of a source.
func (o *op) sealed(source refs.Ref) (bool, error) {
	all, err := o.snapshots()
	if err != nil {
		return false, err
	}
	for _, ref := range all {
		x, err := o.snapshot(ref)
		if err != nil {
			return false, gone(err)
		}
		if x.Source == source {
			return true, nil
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
	if err != nil {
		return nil, err
	}
	return &x, nil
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
		return PublicProtocol{}, err
	}
	if out.Data.Snapshot, err = o.publicOr(p.Data.Snapshot); err != nil {
		return PublicProtocol{}, err
	}
	if out.PilotOverlap, err = o.overlaps(p.PilotOverlap); err != nil {
		return PublicProtocol{}, err
	}
	if out.Amends, err = o.publicOr(p.Amends); err != nil {
		return PublicProtocol{}, err
	}
	if p.Corrects != nil {
		wrong, err := o.public(p.Corrects.Protocol)
		if err != nil {
			return PublicProtocol{}, err
		}
		out.Corrects = &PublicWrong{wrong, p.Corrects.Slot, p.Corrects.Reason}
	}
	return out, nil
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
