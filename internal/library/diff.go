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
	for _, cell := range c.Cells {
		at.Cell = cell
		out = append(out, at)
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
	i, j := 0, 0
	// Between two paragraphs that stayed, the changed ones are shown side by side.
	for _, pair := range append(align(old, new), [2]int{len(old), len(new)}) {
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
	for _, c := range texts[0].Cells {
		if !slices.Contains(texts[1].Cells, c) {
			out.Cells = append(out.Cells, [3]int{c.Table, c.Row, c.Col})
		}
	}
	return out, nil
}

// align pairs as many equal paragraphs as it can without crossing. This is the
// method of Hunt and Szymanski, which is quick when few paragraphs repeat.
func align(a, b []At) [][2]int {
	type pair struct {
		at   [2]int
		prev *pair
	}
	where := map[string][]int{}
	for j, x := range b {
		where[x.Text] = append(where[x.Text], j)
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
			ends = append(ends[:k], append([]*pair{p}, ends[min(k+1, len(ends)):]...)...)
		}
	}
	var out [][2]int
	if len(ends) > 0 {
		for p := ends[len(ends)-1]; p != nil; p = p.prev {
			out = append(out, p.at)
		}
	}
	slices.Reverse(out)
	return out
}
