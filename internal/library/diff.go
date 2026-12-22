package library

import (
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// At is a paragraph of one edition.
type At struct {
	Page      int    `json:"page"`
	Paragraph int    `json:"paragraph"`
	Text      string `json:"text"`
}

// Changed is one place where two editions differ. A side without the paragraph
// is null.
type Changed struct {
	Old *At `json:"old"`
	New *At `json:"new"`
}

// Changes are the differences between two editions, aligned by the text of the
// paragraphs. Cells are the table cells that changed or vanished.
type Changes struct {
	Paragraphs []Changed `json:"paragraphs"`
	Cells      [][3]int  `json:"cells"`
	places     [][3]int  // where each of the cells begins
}

// positions lists the changed places of the old edition, whose source and file
// at names.
func (c Changes) positions(at Position) []Position {
	out := []Position{}
	for _, x := range c.Paragraphs {
		if x.Old != nil {
			at.Page, at.Paragraph = x.Old.Page, x.Old.Paragraph
			out = append(out, at)
		}
	}
	at.Page, at.Paragraph = 1, 0
	seen := map[[3]int]bool{}
	for _, at.Cell = range c.places {
		if !seen[at.Cell] {
			seen[at.Cell], out = true, append(out, at)
		}
	}
	return out
}

func (t *Text) places() []At {
	var out []At
	for _, p := range t.Pages {
		for i, x := range p.Paragraphs {
			if !blank(x.Text) {
				out = append(out, At{p.Page, i + 1, x.Text})
			}
		}
	}
	return out
}

// Changes compares two editions.
func (r *Reader) Changes(from, to refs.Ref) (Changes, error) {
	var texts [2]*Text
	for i, ref := range []refs.Ref{from, to} {
		s, err := r.Source(ref)
		if err != nil {
			return Changes{}, err
		}
		if texts[i], err = r.store.Reading(r.Study, s.File); err != nil {
			return Changes{}, err
		}
	}
	for _, t := range texts {
		if slices.ContainsFunc(t.Pages, func(p Page) bool { return p.Text == "none" }) {
			return Changes{}, refuse("page_without_text")
		}
	}
	old, new := texts[0].places(), texts[1].places()
	out := Changes{Paragraphs: []Changed{}, Cells: [][3]int{}}
	stayed, err := align(old, new)
	if err != nil {
		return Changes{}, err
	}
	i, j := 0, 0
	// Between two paragraphs that stayed, the changed ones are shown side by side.
	for _, pair := range append(stayed, [2]int{len(old), len(new)}) {
		for i < pair[0] || j < pair[1] {
			var c Changed
			if i < pair[0] {
				c.Old, i = &old[i], i+1
			}
			if j < pair[1] {
				c.New, j = &new[j], j+1
			}
			out.Paragraphs = append(out.Paragraphs, c)
		}
		i, j = pair[0]+1, pair[1]+1
	}
	same := map[Cell]bool{}
	for _, c := range texts[1].Cells {
		c.Start = [2]int{} // the same words at the same place are no change
		same[c] = true
	}
	for _, c := range texts[0].Cells {
		place := c.place()
		if c.Start = [2]int{}; !same[c] {
			out.Cells, out.places = append(out.Cells, [3]int{c.Table, c.Row, c.Col}), append(out.places, place)
		}
	}
	return out, nil
}

// mostPairs bounds how often equal paragraphs may repeat in two editions.
const mostPairs = 1 << 24

// align pairs as many equal paragraphs as it can without crossing. This is the
// method of Hunt and Szymanski, which is quick when few paragraphs repeat.
func align(a, b []At) ([][2]int, error) {
	type pair struct {
		at   [2]int
		prev *pair
	}
	where := map[string][]int{}
	for j, x := range b {
		where[x.Text] = append(where[x.Text], j)
	}
	pairs := 0
	for _, x := range a {
		if pairs += len(where[x.Text]); pairs > mostPairs {
			return nil, ErrTooLarge
		}
	}
	var ends []*pair // ends[k] closes a run of k+1 pairs as early in b as possible
	for i, x := range a {
		for _, j := range slices.Backward(where[x.Text]) {
			k, found := slices.BinarySearchFunc(ends, j, func(p *pair, j int) int { return p.at[1] - j })
			if found {
				continue
			}
			p := &pair{at: [2]int{i, j}}
			if k > 0 {
				p.prev = ends[k-1]
			}
			if k == len(ends) {
				ends = append(ends, nil)
			}
			ends[k] = p
		}
	}
	var out [][2]int
	if len(ends) > 0 {
		for p := ends[len(ends)-1]; p != nil; p = p.prev {
			out = append(out, p.at)
		}
	}
	slices.Reverse(out)
	return out, nil
}
