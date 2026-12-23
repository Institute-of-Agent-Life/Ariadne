package rawdata

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Segment is a stretch of time in which a listing kept its identity. To is nil
// while it goes on.
type Segment struct {
	From       time.Time  `json:"from"`
	To         *time.Time `json:"to"`
	PlatformID string     `json:"platform_id"`
	Developer  string     `json:"developer"`
	Name       string     `json:"name"`
	Category   string     `json:"category"`
	Versions   []string   `json:"versions"`
}

// Break lies between a segment and the next. Joined is what the researcher
// decided, and until then they are two products.
type Break struct {
	After   int      `json:"after"`
	Changed []string `json:"changed"`
	Joined  *Joined  `json:"joined"`
}

type Joined struct {
	Reason string     `json:"reason"`
	By     refs.Actor `json:"by"`
}

type Product struct {
	Schema   string    `json:"schema"`
	Segments []Segment `json:"segments"`
	Breaks   []Break   `json:"breaks"`
}

// JoinSegments asks to take the segment After and the next for one product.
type JoinSegments struct {
	After  int    `json:"after"`
	Reason string `json:"reason"`
}

type ProductRequest struct {
	library.Head
	Observed []Segment      `json:"observed"`
	Join     []JoinSegments `json:"join"`
}

// SaveProduct cuts what was observed of a product wherever its identity is not
// continuous. A name alone does not carry it across.
func (s *Store) SaveProduct(study refs.Study, by refs.Actor, q ProductRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "product", q, func(*Reader) (any, error) {
		out, err := Divide(q.Observed)
		if err != nil {
			return nil, err
		}
		for _, j := range q.Join {
			i := slices.IndexFunc(out.Breaks, func(b Break) bool { return b.After == j.After })
			if i < 0 || out.Breaks[i].Joined != nil || blank(j.Reason) {
				return nil, invalid("join")
			}
			out.Breaks[i].Joined = &Joined{j.Reason, by}
		}
		return out, nil
	})
}

// Divide finds the segments of what was observed, in the order of time.
func Divide(observed []Segment) (Product, error) {
	out := Product{Schema: "ariadne.product/v1", Segments: []Segment{}, Breaks: []Break{}}
	for i, x := range observed {
		if x.From.IsZero() || x.To != nil && !x.From.Before(*x.To) || blank(x.PlatformID) || blank(x.Name) ||
			i > 0 && !observed[i-1].From.Before(x.From) || i > 0 && observed[i-1].To == nil {
			return out, invalid("observed")
		}
		x.Versions = append([]string{}, x.Versions...)
		if i == 0 {
			out.Segments = append(out.Segments, x)
			continue
		}
		last := &out.Segments[len(out.Segments)-1]
		if changed := last.differs(x); len(changed) > 0 {
			out.Breaks = append(out.Breaks, Break{After: len(out.Segments) - 1, Changed: changed})
			out.Segments = append(out.Segments, x)
			continue
		}
		last.To = x.To
		for _, v := range x.Versions {
			if !slices.Contains(last.Versions, v) {
				last.Versions = append(last.Versions, v)
			}
		}
	}
	if len(out.Segments) == 0 {
		return out, invalid("observed")
	}
	return out, nil
}

func (s Segment) differs(next Segment) []string {
	out := []string{}
	add := func(name string, differs bool) {
		if differs {
			out = append(out, name)
		}
	}
	add("platform_id", s.PlatformID != next.PlatformID)
	add("developer", s.Developer != next.Developer)
	add("name", s.Name != next.Name)
	add("category", s.Category != next.Category)
	add("versions", len(s.Versions) > 0 && len(next.Versions) > 0 && !follows(s.Versions[len(s.Versions)-1], next.Versions[0]))
	add("time", !s.To.Equal(next.From))
	return out
}

// follows says whether a version can come after another. Names that are not
// numbers do not tell, unless they are the same.
func follows(a, b string) bool {
	if a == b {
		return true
	}
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(x), len(y)) {
		m, n := 0, 0
		var err error
		if i < len(x) {
			if m, err = strconv.Atoi(x[i]); err != nil {
				return false
			}
		}
		if i < len(y) {
			if n, err = strconv.Atoi(y[i]); err != nil {
				return false
			}
		}
		if m != n {
			return m < n
		}
	}
	return true
}
