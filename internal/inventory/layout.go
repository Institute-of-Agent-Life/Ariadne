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

	found bool  // by the rules, and not given by the researcher
	aside []row // shown in the column, but no term
}

type row struct {
	name string
	at   Spot
}

type TermAt struct {
	Name     string `json:"name"`
	Estimate *Spot  `json:"estimate"`
	SE       *Spot  `json:"se"`

	guess bool // the notes do not say that the number in brackets is one
}

var (
	estimateHead = regexp.MustCompile(`(?i)^(?:estimate|est\.?|coef(?:\.|ficient)?|beta|估计值|估计|系数)(?:[ _.(-]+(.+?)\)?)?$`)
	errorHead    = regexp.MustCompile(`(?i)^(?:se|s\.e\.|std\.? ?err(?:or)?\.?|standard error|标准误)(?:[ _.(-]+(.+?)\)?)?$`)
	countHead    = regexp.MustCompile(`(?i)^(?:n|obs\.?|observations|num\.? ?obs\.?|no\. of obs(?:\.|ervations)?|number of observations|样本量|样本数|观测数|观测值)(?:[ _.(-]+(.+?)\)?)?$`)
	countRow     = regexp.MustCompile(`(?i)^(?:n|obs\.?|observations|num\.? ?obs\.?|no\. of obs(?:\.|ervations)?|number of observations|样本量|样本数|观测数|观测值)$`)
	noteHead     = regexp.MustCompile(`(?i)^\W*(?:notes?\b|source\b|standard err|std\.? ?err|robust|clustered|significan|[tz][- ](?:stat|val)|p ?[<>=-]|[注註]|说明|說明|括号|括號|标准误|標準誤|[资資]料来源|数据来源)`)
	statHead     = regexp.MustCompile(`(?i)^(?:(?:adj|within|overall|between|pseudo|mcfadden)[a-z.]*[ -]*r.*|f(?:[- ]?(?:stat.*|test.*))?|(?:prob|log[- ]?lik|aic|bic|rmse|root mse|mean\b|number of|no\. of|hausman|sargan|hansen|均值|组数|組數).*)$`)
	marked       = regexp.MustCompile(`(?i)^(?:yes|no|y|n|x|✓|✔|✗|√|是|否|有|无|無)$`)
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
	out, err := t.sideBySide(focal)
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = t.stacked()
	}
	if len(out) == 0 {
		return nil, ErrLayout
	}
	for i := range out {
		out[i].found = true
	}
	return out, nil
}

// counted are the counts beside an estimate that can be its own, by the header. The
// ending and the groups over them must not be those of another one. One without an
// ending counts when it is the only one, or shares a group by name, or comes before
// the next estimate.
func (t *Table) counted(estimate Spot) (out []Spot) {
	end, col := t.header(estimate), estimate[1]
	top, whose := t.heading(end, col)
	next := col + 2
	if top > 0 {
		next = t.reach(top)[col]
	}
	heads := t.counts[whose]
	if whose != "" {
		heads = slices.Concat(heads, t.counts[""])
	}
	for i, s := range heads {
		t.looked++
		mine := i < len(t.counts[whose]) && whose != "" || len(t.counts[""]) == 1 || col < s[1] && s[1] < next
		for row := 1; row < end && s[0] < end; row++ {
			if t.at(Spot{row, s[1]}) == t.at(s) {
				continue
			}
			name, _ := t.over(row, s[1])
			group, _ := t.over(row, col)
			if mine = mine || name != ""; name != "" && name != group {
				mine = false
				break
			}
		}
		if mine && s[0] < end {
			out = append(out, Spot{estimate[0], s[1]})
		}
	}
	return out
}

// reach gives for every estimate of a header row the column where the next one
// begins. Estimates side by side have what follows them in common.
func (t *Table) reach(row int) []int {
	if out := t.reaches[row]; out != nil {
		return out
	}
	out, next := make([]int, t.Cols+2), t.Cols+1
	for col := t.Cols; col > 0; col-- {
		t.looked++
		if !estimateHead.MatchString(t.seen(Spot{row, col})) {
			continue
		}
		if out[col] = next; next == col+1 && next <= t.Cols {
			out[col] = out[next]
		}
		next = col
	}
	if t.reaches == nil {
		t.reaches = map[int][]int{}
	}
	t.reaches[row] = out
	return out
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
		if m := name.FindStringSubmatch(t.seen(Spot{row, col})); m != nil {
			if out[m[1]] != 0 {
				return nil, false
			}
			out[m[1]] = col
		}
	}
	return out, true
}

func (t *Table) sideBySide(focal string) ([]Layout, error) {
	for row := 1; row <= t.Rows; row++ {
		estimates, one := t.heads(row, estimateHead)
		errors, two := t.heads(row, errorHead)
		counts, _ := t.heads(row, countHead)
		if !one || !two || len(estimates) == 0 || len(errors) == 0 {
			continue
		}
		var out []Layout
		for col := 1; col <= t.Cols; col++ {
			m := estimateHead.FindStringSubmatch(t.seen(Spot{row, col}))
			if m == nil {
				continue
			}
			x, err := t.below(row, m[1], col, errors[m[1]], counts[m[1]], focal)
			if err != nil {
				return nil, err
			}
			if len(x.Terms) > 0 {
				out = append(out, x)
			}
		}
		return out, nil
	}
	return nil, nil
}

// below collects the terms under one header. A row that shows numbers and has no
// name cannot be given to a term, so the cells have to be named then.
func (t *Table) below(row int, name string, estimate, se, count int, focal string) (Layout, error) {
	x := Layout{Label: name}
	if name == "" {
		x.Label = fmt.Sprintf("%d", estimate)
	}
	for row++; row <= t.Rows; row++ {
		term, at, by := t.text(Spot{row, 1}), Spot{row, estimate}, Spot{}
		if se != 0 {
			by = Spot{row, se}
		}
		if t.read(at, fieldEstimate) == blank && t.read(by, fieldSE) == blank {
			continue
		}
		if term == "" {
			return x, ErrLayout
		}
		if x.apart(t, term, at, by) {
			continue
		}
		x.Terms = append(x.Terms, TermAt{Name: term, Estimate: t.spot(at), SE: t.spot(by)})
		if count != 0 && (term == focal || focal == "" && len(x.Terms) == 1) {
			x.N = t.spot(Spot{row, count})
		}
	}
	return x, nil
}

func (t *Table) spot(s Spot) *Spot {
	if t.at(s) == nil {
		return nil
	}
	return &s
}

// apart takes a row that is no term: the count, the fit, and what can be told by
// its name or its words. All of it stays on record. by is the place of a standard
// error, and a row with one is a term.
func (x *Layout) apart(t *Table, name string, at, by Spot) bool {
	first := at
	if t.read(at, fieldEstimate) == blank {
		first = by
	}
	number := t.read(at, fieldEstimate) == clear || t.read(by, fieldSE) == clear
	switch {
	case countRow.MatchString(name) && x.N == nil:
		x.N = &first
	case fitHead.MatchString(name) && x.R2 == nil:
		x.R2 = &first
	case countRow.MatchString(name) || fitHead.MatchString(name), !number && noteHead.MatchString(name), t.read(by, fieldSE) == blank && (statHead.MatchString(name) || marked.MatchString(t.text(at))):
		x.aside = append(x.aside, row{name, first})
	default:
		return false
	}
	if first == at && t.read(by, fieldSE) != blank {
		x.aside = append(x.aside, row{name, by})
	}
	return true
}

// stacked reads names with estimates and a row under each whose numbers stand in
// brackets. From the first row with a decimal number on nothing that is shown is
// dropped: up to the count and the fit a lone row is a term without a standard
// error, and the rest is kept aside. Whole numbers above it may be years, and are
// part of the header.
func (t *Table) stacked() []Layout {
	paired, sure := map[int]bool{}, false
	first, footer := t.body, t.Rows+1
	for row := first; row <= t.Rows; row++ {
		name := t.text(Spot{row, 1})
		paired[row] = t.pair(row)
		if footer > t.Rows && (countRow.MatchString(name) || fitHead.MatchString(name)) {
			footer = row
		}
		for col := 2; col <= t.Cols && paired[row]; col++ {
			sure = sure || t.read(Spot{row, col}, fieldEstimate) == clear && t.bracketed(Spot{row + 1, col}) && t.read(Spot{row + 1, col}, fieldSE) == clear
		}
	}
	if !sure {
		return nil
	}
	var out []Layout
	for col := 2; col <= t.Cols; col++ {
		x := Layout{Label: t.head(first, col)}
		for row := first; row <= t.Rows; row++ {
			x.stack(t, row, col, paired[row], row < footer)
			if paired[row] {
				row++
			}
		}
		if len(x.Terms) > 0 {
			out = append(out, x)
		}
	}
	return out
}

func (x *Layout) stack(t *Table, at, col int, pair, terms bool) {
	name, here, by := t.text(Spot{at, 1}), Spot{at, col}, Spot{}
	if pair {
		by = Spot{at + 1, col}
	}
	if t.read(here, fieldEstimate) == blank && t.read(by, fieldSE) == blank {
		return
	}
	switch {
	case name != "" && x.apart(t, name, here, by):
	case name != "" && (pair || terms):
		x.Terms = append(x.Terms, TermAt{Name: name, Estimate: t.spot(here), SE: t.spot(by), guess: t.text(by) != "" && !t.explained(by)})
	default:
		x.aside = append(x.aside, row{name, here})
	}
}

// begin is the first row with numbers, and one behind the last row without any.
func (t *Table) begin() int {
	for row := 1; row <= t.Rows; row++ {
		if t.pair(row) || t.text(Spot{row, 1}) != "" && t.decimals(row) {
			return row
		}
	}
	return t.Rows + 1
}

// pair reports a named row over one with numbers in brackets. A row that numbers
// the columns is a header.
func (t *Table) pair(at int) bool {
	name := t.text(Spot{at, 1})
	if name == "" || at == t.Rows || t.shows(Spot{at + 1, 1}) || countRow.MatchString(name) || fitHead.MatchString(name) {
		return false
	}
	found, numbers, next := false, true, 1
	for col := 2; col <= t.widths[at+1]; col++ {
		by := Spot{at + 1, col}
		text := t.text(by)
		if text == "" {
			continue
		}
		numbers = numbers && strings.Trim(text, "()[]（）［］ ") == fmt.Sprint(next)
		next++
		found = found || t.bracketed(by) && (t.read(Spot{at, col}, fieldEstimate) == clear || t.read(by, fieldSE) == clear)
	}
	return found && !numbers
}

func (t *Table) decimals(row int) bool {
	for col := 2; col <= t.widths[row]; col++ {
		if s := (Spot{row, col}); strings.Contains(t.text(s), ".") && t.read(s, fieldEstimate) == clear {
			return true
		}
	}
	return false
}

func (t *Table) bracketed(s Spot) bool {
	text := t.text(s)
	return text != "" && pairs[[]rune(text)[0]] != 0
}

// explained reports whether the notes say that such brackets hold standard errors.
func (t *Table) explained(s Spot) bool {
	return t.bracketed(s) && strings.ContainsRune(t.errors, []rune(t.text(s))[0])
}

// head joins what the rows above the first term say over a column.
func (t *Table) head(first, col int) string {
	var parts []string
	said := map[string]bool{}
	for row := 1; row < first; row++ {
		if c := t.at(Spot{row, col}); c != nil && c.Text != "" && !said[c.Text] && c.Span[1] < t.Cols-1 {
			parts, said[c.Text] = append(parts, c.Text), true
		}
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%d", col)
	}
	return strings.Join(parts, " / ")
}
