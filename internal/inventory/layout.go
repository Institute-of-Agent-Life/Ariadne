package inventory

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Layout says which cells make up one column of results.
type Layout struct {
	Label string   `json:"label"`
	Terms []TermAt `json:"terms"`
	N     *Spot    `json:"n"`
	R2    *Spot    `json:"r2"`
}

type TermAt struct {
	Name     string `json:"name"`
	Estimate *Spot  `json:"estimate"`
	SE       *Spot  `json:"se"`
}

var (
	estimateHead = regexp.MustCompile(`(?i)^(?:estimate|est\.?|coef(?:\.|ficient)?|beta|估计值|估计|系数)(?:[ _.(-]+(.+?)\)?)?$`)
	errorHead    = regexp.MustCompile(`(?i)^(?:se|s\.e\.|std\.? ?err(?:or)?\.?|standard error|标准误)(?:[ _.(-]+(.+?)\)?)?$`)
	countHead    = regexp.MustCompile(`(?i)^(?:n|obs\.?|observations|num\.? ?obs\.?|no\. of obs(?:\.|ervations)?|number of observations|样本量|样本数|观测数|观测值)(?:[ _.(-]+(.+?)\)?)?$`)
	fitHead      = regexp.MustCompile(`(?i)^(?:r2|r\^2|r²|r-?squared|r-?sq\.?|r 2)$`)
)

// mostPlaces is far more than a table of results has. A few long spans can make
// a table much larger than its cells.
const mostPlaces = 50_000

// detect finds the columns by two fixed rules. The first is a header that names
// estimates and standard errors. The second is a stack: a name with estimates,
// and under it a row without a name whose numbers stand in brackets.
func (t *Table) detect(focal string) ([]Layout, error) {
	if t.Rows*t.Cols > mostPlaces {
		return nil, ErrLayout
	}
	out := t.sideBySide(focal)
	if out == nil {
		out = t.stacked()
	}
	if len(out) == 0 {
		return nil, ErrLayout
	}
	seen := map[string]bool{}
	for i := range out {
		if seen[out[i].Label] {
			out[i].Label = fmt.Sprintf("%s #%d", out[i].Label, i+1)
		}
		seen[out[i].Label] = true
	}
	return out, nil
}

func (t *Table) text(s Spot) string {
	if c := t.at(s); c != nil && c.At == s {
		return c.Text
	}
	return ""
}

func (t *Table) read(s Spot, as field) reads {
	c := t.at(s)
	if c == nil {
		return blank
	}
	if c.Unclear {
		return unclear
	}
	_, how := readNumber(c.Text, as)
	return how
}

// heads maps the endings of the header cells that match to their columns. Two
// columns with one ending cannot be told apart.
func (t *Table) heads(row int, name *regexp.Regexp) (map[string]int, bool) {
	out := map[string]int{}
	for col := 1; col <= t.Cols; col++ {
		if m := name.FindStringSubmatch(t.text(Spot{row, col})); m != nil {
			if out[m[1]] != 0 {
				return nil, false
			}
			out[m[1]] = col
		}
	}
	return out, true
}

func (t *Table) sideBySide(focal string) []Layout {
	for row := 1; row <= t.Rows; row++ {
		estimates, one := t.heads(row, estimateHead)
		errors, two := t.heads(row, errorHead)
		counts, _ := t.heads(row, countHead)
		if !one || !two || len(estimates) == 0 || len(errors) == 0 {
			continue
		}
		var out []Layout
		for col := 1; col <= t.Cols; col++ {
			for _, name := range sorted(estimates) {
				if estimates[name] == col {
					out = append(out, t.below(row, name, col, errors[name], counts[name], focal))
				}
			}
		}
		return out
	}
	return nil
}

// below collects the terms under one header.
func (t *Table) below(row int, name string, estimate, se, count int, focal string) Layout {
	x := Layout{Label: name}
	if name == "" {
		x.Label = fmt.Sprintf("%d", estimate)
	}
	for row++; row <= t.Rows; row++ {
		term, at := t.text(Spot{row, 1}), Spot{row, estimate}
		if term == "" || t.read(at, fieldEstimate) == blank {
			continue
		}
		switch {
		case countHead.MatchString(term):
			x.N = &at
		case fitHead.MatchString(term):
			x.R2 = &at
		default:
			y := TermAt{Name: term, Estimate: &at}
			if se != 0 {
				y.SE = &Spot{row, se}
			}
			x.Terms = append(x.Terms, y)
			if count != 0 && (term == focal || focal == "" && len(x.Terms) == 1) {
				x.N = &Spot{row, count}
			}
		}
	}
	return x
}

func (t *Table) stacked() []Layout {
	first := 0
	var pairs []int
	for row := 1; row < t.Rows; row++ {
		if t.text(Spot{row, 1}) == "" || t.text(Spot{row + 1, 1}) != "" {
			continue
		}
		for col := 2; col <= t.Cols; col++ {
			if t.read(Spot{row, col}, fieldEstimate) == clear && t.bracketed(Spot{row + 1, col}) {
				if pairs = append(pairs, row); first == 0 {
					first = row
				}
				break
			}
		}
	}
	var out []Layout
	for col := 2; col <= t.Cols; col++ {
		x := Layout{Label: t.head(first, col)}
		for _, row := range pairs {
			at := Spot{row, col}
			if t.read(at, fieldEstimate) == blank {
				continue
			}
			y := TermAt{Name: t.text(Spot{row, 1}), Estimate: &at}
			if t.errors {
				y.SE = &Spot{row + 1, col}
			}
			x.Terms = append(x.Terms, y)
		}
		for row := 1; row <= t.Rows && first != 0; row++ {
			at := Spot{row, col}
			switch name := t.text(Spot{row, 1}); {
			case row < first || t.read(at, fieldEstimate) == blank:
			case countHead.MatchString(name) && x.N == nil:
				x.N = &at
			case fitHead.MatchString(name) && x.R2 == nil:
				x.R2 = &at
			}
		}
		if len(x.Terms) > 0 {
			out = append(out, x)
		}
	}
	return out
}

func (t *Table) bracketed(s Spot) bool {
	text := t.text(s)
	return text != "" && pairs[[]rune(text)[0]] != 0 && t.read(s, fieldSE) == clear
}

// head joins what the rows above the first term say over a column.
func (t *Table) head(first, col int) string {
	var parts []string
	for row := 1; row < first; row++ {
		if c := t.at(Spot{row, col}); c != nil && c.Text != "" && !slices.Contains(parts, c.Text) && c.Span[1] < t.Cols-1 {
			parts = append(parts, c.Text)
		}
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%d", col)
	}
	return strings.Join(parts, " / ")
}

func sorted(m map[string]int) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
