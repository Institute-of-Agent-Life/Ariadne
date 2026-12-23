package manuscript

import (
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Card stands for a figure or a draft that came without the study behind it. It
// keeps what can be seen and what the authors say apart, and never fills in
// where a number came from.
type Card struct {
	Schema   string          `json:"schema"`
	Title    string          `json:"title"`
	File     File            `json:"file"`
	Media    string          `json:"media"`
	Bytes    []byte          `json:"bytes"`
	Visible  []string        `json:"visible"` // relations that the figure shows
	Claimed  []string        `json:"claimed"` // conclusions of its authors
	Numbers  []CardNumber    `json:"numbers"`
	Supplied map[string]Part `json:"missing"` // sample, code and data
}

// CardNumber is a number as it can be read on the card.
type CardNumber struct {
	Text  string `json:"text"`
	State string `json:"state"`
}

// Part is something that the card came without.
type Part struct {
	State  string    `json:"state"`
	Source string    `json:"source"`
	SHA256 string    `json:"sha256"`
	Run    *refs.Ref `json:"run"`
	Note   string    `json:"note"`
}

const (
	Absent   = "absent"
	Provided = "provided"
	Verified = "verified"
)

var cardParts = []string{"sample", "code", "data"}

type CardRequest struct {
	library.Head
	Title   string   `json:"title"`
	Media   string   `json:"media"`
	Data    []byte   `json:"data"`
	Visible []string `json:"visible"`
	Claimed []string `json:"claimed"`
	Numbers []string `json:"numbers"`
}

const mostCard = 32 << 20

const unsourcedText = "来源未核"

// NewCard registers a figure or a draft.
func (s *Store) NewCard(study refs.Study, by refs.Actor, q CardRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	if blank(q.Title) || blank(q.Media) || len(q.Data) == 0 || len(q.Data) > mostCard || q.BaseVersion != 0 || slices.ContainsFunc(slices.Concat(q.Visible, q.Claimed, q.Numbers), blank) {
		return refs.Object{}, invalid("card")
	}
	c := Card{Schema: "ariadne.figure-card/v1", Title: q.Title, File: File{fs.Hash(q.Data), len(q.Data)}, Media: q.Media, Bytes: q.Data,
		Visible: list(q.Visible), Claimed: list(q.Claimed), Numbers: []CardNumber{}, Supplied: map[string]Part{}}
	for _, n := range q.Numbers {
		c.Numbers = append(c.Numbers, CardNumber{n, unsourcedText})
	}
	for _, p := range cardParts {
		c.Supplied[p] = Part{State: Absent}
	}
	return s.put(study, by, q.Head, "figure_card", name(q.Head, "card"), q, func(*refs.Tx) (any, error) { return c, nil })
}

type SupplyRequest struct {
	library.Head
	Part   string `json:"part"`
	Source string `json:"source"`
	SHA256 string `json:"sha256"`
	Note   string `json:"note"`
}

func digest(s string) bool { return len(s) == 64 && strings.Trim(s, "0123456789abcdef") == "" }

// Supply records that a missing part was found. That alone verifies nothing.
func (s *Store) Supply(study refs.Study, by refs.Actor, q SupplyRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	if !one(q.Part, cardParts...) || blank(q.Source) || q.SHA256 != "" && !digest(q.SHA256) {
		return refs.Object{}, invalid("part")
	}
	return s.card(study, by, q.Head, q, func(c *Card) error {
		c.Supplied[q.Part] = Part{State: Provided, Source: q.Source, SHA256: q.SHA256, Note: q.Note}
		return nil
	})
}

type VerifyRequest struct {
	library.Head
	Part string    `json:"part"`
	Run  *refs.Ref `json:"run"`
	Note string    `json:"note"`
}

// A run says what it used a file for. It says so of no file that it is the
// sample.
var partRoles = map[string]string{"code": "script", "data": "input"}

// Verify looks a part up in a run. Without a run it stays only provided. A run
// that holds the data does not vouch for the numbers on the card.
func (s *Store) Verify(study refs.Study, by refs.Actor, q VerifyRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	if !one(q.Part, cardParts...) {
		return refs.Object{}, invalid("part")
	}
	files := []RunFile{}
	if q.Run != nil {
		if err := s.cited(study, "run", *q.Run); err != nil {
			return refs.Object{}, err
		}
		if err := s.permitted(*q.Run); err != nil {
			return refs.Object{}, err
		}
		r, err := s.result(*q.Run)
		if err != nil {
			return refs.Object{}, err
		}
		files = r.Files
	}
	return s.card(study, by, q.Head, q, func(c *Card) error {
		p := c.Supplied[q.Part]
		if p.State == Absent {
			return refuse("part_absent")
		}
		if p.Note, p.Run, p.State = q.Note, q.Run, Provided; q.Run != nil {
			if role := partRoles[q.Part]; role == "" || !slices.Contains(files, RunFile{role, p.SHA256}) {
				return refuse("not_in_run")
			}
			p.State = Verified
		}
		c.Supplied[q.Part] = p
		return nil
	})
}

func (s *Store) card(study refs.Study, by refs.Actor, h library.Head, body any, change func(*Card) error) (refs.Object, error) {
	return s.put(study, by, h, "figure_card", h.ID, body, func(tx *refs.Tx) (any, error) {
		o, err := tx.Latest("figure_card", h.ID)
		if err != nil {
			return nil, err
		}
		c, err := refs.Read[Card](o)
		if err != nil {
			return nil, err
		}
		return c, change(&c)
	})
}
