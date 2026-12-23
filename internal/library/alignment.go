package library

import (
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// dimensions along which conflicting claims are compared, in reading order.
var dimensions = []string{"population", "definition", "time", "design", "statistic", "proposition"}

// AlignedCell is what one claim says about one dimension. It cites the passages
// that show it, unless the state is unknown.
type AlignedCell struct {
	Claim    refs.Ref   `json:"claim"`
	Text     string     `json:"text"`
	State    string     `json:"state"`
	Passages []refs.Ref `json:"passages"`
}

type AlignedRow struct {
	Dimension string        `json:"dimension"`
	Cells     []AlignedCell `json:"cells"`
}

// Conflict is what remains after the comparison.
type Conflict struct {
	Text   string     `json:"text"`
	Claims []refs.Ref `json:"claims"`
}

// Alignment compares claims dimension by dimension. It has no count of the
// papers on either side and no verdict: that would weigh reports, not evidence.
type Alignment struct {
	Claims    []refs.Ref   `json:"claims"`
	Rows      []AlignedRow `json:"rows"`
	Conflicts []Conflict   `json:"conflicts"`
}

type AlignmentRequest struct {
	Head
	Alignment
}

func (s *Store) SaveAlignment(study refs.Study, by refs.Actor, q AlignmentRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "alignment", q, func(r *Reader) (any, error) {
		return q.Alignment, r.alignable(&q.Alignment)
	})
}

func (r *Reader) alignable(a *Alignment) error {
	if len(a.Claims) < 2 {
		return invalid("claims")
	}
	claims := map[refs.Ref]Claim{}
	for _, ref := range a.Claims {
		c, err := r.Claim(ref)
		if err != nil {
			return err
		}
		claims[ref] = c
	}
	if len(claims) != len(a.Claims) {
		return invalid("claims")
	}
	if len(a.Rows) != len(dimensions) {
		return invalid("rows")
	}
	for i, row := range a.Rows {
		if row.Dimension != dimensions[i] || len(row.Cells) != len(a.Claims) {
			return invalid("rows")
		}
		for j, cell := range row.Cells {
			if cell.Claim != a.Claims[j] || !one(cell.State, "same", "different", "unknown") {
				return invalid("rows." + row.Dimension)
			}
			if err := r.shown(cell, claims[cell.Claim]); err != nil {
				return err
			}
		}
	}
	for _, c := range a.Conflicts {
		if blank(c.Text) || len(c.Claims) < 2 || slices.ContainsFunc(c.Claims, func(ref refs.Ref) bool { _, ok := claims[ref]; return !ok }) {
			return invalid("conflicts")
		}
	}
	if a.Conflicts == nil {
		a.Conflicts = []Conflict{}
	}
	return nil
}

func (r *Reader) shown(cell AlignedCell, c Claim) error {
	if cell.State != "unknown" && len(cell.Passages) == 0 {
		return refuse("no_passage")
	}
	for _, ref := range cell.Passages {
		if !c.cites([]refs.Ref{ref}, "support", "against", "background") {
			return invalid("passages")
		}
		p, err := r.Passage(ref)
		if err != nil {
			return err
		}
		if p.Check != OK {
			return refuse(QuoteMismatch)
		}
	}
	return nil
}
