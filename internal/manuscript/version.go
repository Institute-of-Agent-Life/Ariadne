package manuscript

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Pair says where a part of an old sentence went. Only an unchanged sentence
// keeps what was decided about it.
type Pair struct {
	Old            string `json:"old"`
	New            string `json:"new"`
	Source         Span   `json:"source"`
	Target         Span   `json:"target"`
	How            string `json:"how"`
	MeaningChanged bool   `json:"meaning_changed"`
	Decision       string `json:"decision"`
}

// Moves says what became of a paragraph. Several things can be true at once.
type Moves struct {
	Old   []string `json:"old"`
	New   []string `json:"new"`
	Marks []string `json:"marks"`
}

const (
	Moved   = "moved"
	Added   = "added"
	Deleted = "deleted"
	Kept    = "unchanged"
)

// mostShown is how many bytes of text an answer may repeat beside its parts.
const mostShown = 1 << 20

// Shift is a sentence whose "previous section" is another section now.
type Shift struct {
	Sentence string `json:"sentence"`
	Word     Word   `json:"word"`
	Was      string `json:"was"`
	Now      string `json:"now"`
}

// Alignment compares a version with the one that it was made from.
type Alignment struct {
	Against    refs.Ref `json:"against"`
	Pairs      []Pair   `json:"pairs"`
	Added      []string `json:"added"`
	Deleted    []string `json:"deleted"`
	Pending    []string `json:"pending"`     // new sentences in another language, which nobody tied to the old ones
	PendingOld []string `json:"pending_old"` // and the old ones
	Paragraphs []Moves  `json:"paragraphs"`
	Detached   []string `json:"footnote_detached"`
	Shifted    []Shift  `json:"reference_shifted"`
	Order      []string `json:"order,omitempty"`   // the titles of the old sections, if a sentence points at another one now
	Partial    bool     `json:"partial,omitempty"` // there was too much to compare everything
}

// spot is a sentence with the place that it stands at.
type spot struct {
	section, paragraph, sentence int
	kind, text                   string
}

func (s *Structure) spots() []spot {
	section := map[string]int{}
	for i, x := range s.Sections {
		for _, id := range x.Paragraphs {
			section[id] = i
		}
	}
	out := []spot{}
	for i, p := range s.Paragraphs {
		at, ok := section[p.ID]
		if !ok {
			at = -1
		}
		text := []rune(p.Text)
		for j, x := range p.Sentences {
			out = append(out, spot{at, i, j, p.Kind, string(text[x.Span[0]:x.Span[1]])})
		}
	}
	return out
}

// placed lists the sentences whose place is certain. The cells of a table that was
// not read to the end may belong to other headers.
func (s *Structure) placed() []spot {
	loose := map[string]bool{}
	for _, t := range s.Tables {
		for _, c := range t.Cells {
			loose[c.Paragraph] = t.Partial
		}
	}
	return slices.DeleteFunc(s.spots(), func(x spot) bool { return loose[s.Paragraphs[x.paragraph].ID] })
}

func (s *Structure) at(x spot) *Sentence { return &s.Paragraphs[x.paragraph].Sentences[x.sentence] }

// succession is the old version, the new one and how their parts belong together.
type succession struct {
	old, new   *Structure
	from, to   []spot
	pairs      []match // by index in from and to
	sections   map[int]int
	tables     map[int]int
	figures    map[int]int
	footnotes  map[int]int
	paragraphs map[int]int // those that went into one, as a whole
	// The old tables and figures that are certainly the ones they are paired with.
	sameTables, sameFigures map[int]bool
	whole                   bool
	read                    [2]map[int]reading // old and new sentences, once each
}

// reads gives an old sentence, or a new one, with the words that count in it.
func (s *succession) reads(side, i int) reading {
	if s.read[side] == nil {
		s.read[side] = map[int]reading{}
	}
	r, ok := s.read[side][i]
	if !ok {
		r = readingOf([][]spot{s.from, s.to}[side][i].text)
		s.read[side][i] = r
	}
	return r
}

// Tie says that a new sentence, which is named by its words, puts an old one in
// other words or in another language.
type Tie struct {
	Sentence string `json:"sentence"`
	Text     string `json:"text"`
}

func succeed(old, now *Structure, ties []Tie) (*succession, error) {
	s := &succession{old: old, new: now, from: old.spots(), to: now.spots(), whole: true}
	tied, err := s.ties(ties)
	if err != nil {
		return nil, err
	}
	s.partners()
	for _, kinds := range [][]string{{Text, Item}, {Note}} {
		of := func(x spot) bool { return slices.Contains(kinds, x.kind) }
		s.match(pick(s.from, of), pick(s.to, of), tied)
	}
	s.captions(tied)
	s.cells()
	for _, t := range tied {
		if !slices.ContainsFunc(s.pairs, func(m match) bool { return m.old == t[0] && m.new == t[1] }) {
			return nil, refuse("anchor_conflict")
		}
	}
	slices.SortFunc(s.pairs, func(x, y match) int { return cmp.Or(x.old-y.old, x.new-y.new) })
	s.renamed()
	s.wholes()
	return s, nil
}

func pick(all []spot, of func(spot) bool) []int {
	out := []int{}
	for i, x := range all {
		if of(x) {
			out = append(out, i)
		}
	}
	return out
}

// match aligns some old sentences with some new ones.
func (s *succession) match(a, b []int, tied [][2]int) []match {
	said := func(all []spot, list []int) []string {
		out := []string{}
		for _, i := range list {
			out = append(out, all[i].text)
		}
		return out
	}
	own := [][2]int{}
	for _, t := range tied {
		if i, j := slices.Index(a, t[0]), slices.Index(b, t[1]); i >= 0 && j >= 0 {
			own = append(own, [2]int{i, j})
		}
	}
	pairs, whole := align(said(s.from, a), said(s.to, b), own)
	s.whole = s.whole && whole
	for i := range pairs {
		m := &pairs[i]
		m.old, m.new = a[m.old], b[m.new]
	}
	first := len(s.pairs)
	s.pairs = append(s.pairs, pairs...)
	return s.pairs[first:]
}

func (s *succession) ties(list []Tie) ([][2]int, error) {
	out := [][2]int{}
	for _, t := range list {
		i := slices.IndexFunc(s.from, func(x spot) bool { return s.old.at(x).ID == t.Sentence })
		j := slices.IndexFunc(s.to, func(x spot) bool { return x.text == t.Text })
		if i < 0 || j < 0 || slices.IndexFunc(s.to[j+1:], func(x spot) bool { return x.text == t.Text }) >= 0 {
			return nil, invalid("anchors")
		}
		out = append(out, [2]int{i, j})
	}
	return out, nil
}

// partner pairs two lists, one to one, by names. A list of names is one way to
// name everything, and every way is tried on all before the next one. A pair is
// certain when only these two have a name, for as many ways as are said to tell one
// thing from another. The first way takes in all that is known, so what has the same
// name there may be exchanged.
func partner(telling int, names ...[2][]string) (map[int]int, map[int]bool) {
	out, taken, certain := map[int]int{}, map[int]bool{}, map[int]bool{}
	for k, way := range names {
		at, times := map[string][]int{}, [2]map[string]int{{}, {}}
		for side := range way {
			for _, name := range way[side] {
				times[side][name]++
			}
		}
		for j, name := range way[1] {
			if name != "" && !taken[j] {
				at[name] = append(at[name], j)
			}
		}
		for i, name := range way[0] {
			if _, done := out[i]; !done && len(at[name]) > 0 {
				out[i], taken[at[name][0]], at[name] = at[name][0], true, at[name][1:]
				n := times[0][name]
				certain[i] = k < telling && n == times[1][name] && (n == 1 || k == 0)
			}
		}
	}
	return out, certain
}

func called[T any](list []T, name func(T) string) []string {
	out := []string{}
	for _, x := range list {
		out = append(out, norm(name(x)))
	}
	return out
}

// places names the members of two lists by their number, if there are as many.
func places(n, m int) (out [2][]string) {
	if n == m {
		for i := range n {
			out[0], out[1] = append(out[0], strconv.Itoa(i)), append(out[1], strconv.Itoa(i))
		}
	}
	return out
}

func (s *Structure) texts() map[string]string {
	out := map[string]string{}
	for _, p := range s.Paragraphs {
		out[p.ID] = p.Text
	}
	return out
}

// partners finds the tables, figures, footnotes and sections of the old version
// by what names them.
func (s *succession) partners() {
	type side struct {
		sections, tables, titles, tableLabels, pictures, files, figures, figureLabels, notes, noteLabels []string
	}
	names := func(x *Structure) side {
		text, files := x.texts(), []string{}
		for _, f := range x.Figures {
			files = append(files, f.File) // as it is written: a.png and A.png are two files
		}
		return side{
			called(x.Sections, func(x Section) string { return x.Title }),
			called(x.Tables, func(x Table) string {
				all := strings.Builder{}
				all.WriteString(text[x.Caption])
				for _, c := range x.Cells {
					fmt.Fprintf(&all, "\n%d %d %s", c.Row, c.Col, text[c.Paragraph])
				}
				return all.String()
			}),
			called(x.Tables, func(x Table) string { return text[x.Caption] }), called(x.Tables, func(x Table) string { return x.Label }),
			called(x.Figures, func(x Figure) string {
				if x.File == "" {
					return ""
				}
				return text[x.Caption]
			}),
			files, called(x.Figures, func(x Figure) string { return text[x.Caption] }),
			called(x.Figures, func(x Figure) string { return x.Label }),
			called(x.Footnotes, func(x Footnote) string { return text[x.Paragraph] }), called(x.Footnotes, func(x Footnote) string { return x.Label }),
		}
	}
	a, b := names(s.old), names(s.new)
	for _, x := range []side{a, b} {
		for i, file := range x.files {
			if file != "" {
				x.pictures[i] = file + "\n" + x.pictures[i]
			}
		}
	}
	s.sections, _ = partner(0, [2][]string{a.sections, b.sections})
	if len(a.sections) > 0 && len(b.sections) > 0 && a.sections[0] == "" && b.sections[0] == "" {
		s.sections[0] = 0 // what stands before the first title
	}
	named, _ := partner(0, [2][]string{a.tables, b.tables}, [2][]string{a.titles, b.titles}, [2][]string{a.tableLabels, b.tableLabels})
	telling := 3
	if len(named) == len(a.tables)-1 && len(a.tables) == len(b.tables) {
		telling = 4 // only one is left
	}
	s.tables, s.sameTables = partner(telling, [2][]string{a.tables, b.tables}, [2][]string{a.titles, b.titles}, [2][]string{a.tableLabels, b.tableLabels}, places(len(a.tables), len(b.tables)))
	// Another file is another picture, whatever is written under it.
	s.figures, s.sameFigures = partner(2, [2][]string{a.pictures, b.pictures}, [2][]string{a.files, b.files}, [2][]string{a.figures, b.figures}, [2][]string{a.figureLabels, b.figureLabels}, places(len(a.files), len(b.files)))
	s.footnotes, _ = partner(0, [2][]string{a.notes, b.notes}, [2][]string{a.noteLabels, b.noteLabels})
}

// renamed pairs the sections with new titles by the sentences that they share.
func (s *succession) renamed() {
	taken, votes := map[int]bool{}, map[[2]int]int{}
	for _, j := range s.sections {
		taken[j] = true
	}
	for _, m := range s.pairs {
		votes[[2]int{s.from[m.old].section, s.to[m.new].section}]++
	}
	for _, v := range slices.SortedFunc(maps.Keys(votes), func(x, y [2]int) int { return cmp.Or(x[0]-y[0], votes[y]-votes[x], x[1]-y[1]) }) {
		if _, done := s.sections[v[0]]; !done && !taken[v[1]] && v[0] >= 0 && v[1] >= 0 {
			s.sections[v[0]], taken[v[1]] = v[1], true
		}
	}
}

// captions pairs the captions of the same table or figure, however different they
// are, and what is left by its words. The words alone never say that a caption stands
// at the same table or figure.
func (s *succession) captions(tied [][2]int) {
	list := func(x *Structure, all []spot) (map[string][]int, map[string]bool) {
		of, owned := map[string][]int{}, map[string]bool{}
		for i, p := range all {
			if p.kind == Caption {
				id := x.Paragraphs[p.paragraph].ID
				of[id] = append(of[id], i)
			}
		}
		for _, t := range x.Tables {
			owned[t.Caption] = true
		}
		for _, f := range x.Figures {
			owned[f.Caption] = true
		}
		return of, owned
	}
	from, mine := list(s.old, s.from)
	to, theirs := list(s.new, s.to)
	doubt := func(pairs []match) {
		for i := range pairs {
			if pairs[i].how == Same {
				pairs[i].how = Edited
			}
		}
	}
	loose := func(list []int, side int) bool { // nobody tied them to other words
		return len(list) > 0 && !slices.ContainsFunc(tied, func(t [2]int) bool { return slices.Contains(list, t[side]) })
	}
	add := func(old, now string, certain bool) {
		a, b := from[old], to[now]
		if !loose(a, 0) || !loose(b, 1) {
			return
		}
		delete(from, old)
		delete(to, now)
		pairs := s.match(a, b, nil)
		if len(pairs) == 0 && len(a) == 1 && len(b) == 1 {
			s.pairs = append(s.pairs, match{a[0], b[0], Span{0, len([]rune(s.from[a[0]].text))}, Span{0, len([]rune(s.to[b[0]].text))}, Edited})
		} else if !certain {
			doubt(pairs)
		}
	}
	for i := range s.old.Tables {
		if j, ok := s.tables[i]; ok {
			add(s.old.Tables[i].Caption, s.new.Tables[j].Caption, s.sameTables[i])
		}
	}
	for i := range s.old.Figures {
		if j, ok := s.figures[i]; ok {
			add(s.old.Figures[i].Caption, s.new.Figures[j].Caption, s.sameFigures[i])
		}
	}
	left := func(x *Structure, all []spot, of map[string][]int) []int {
		return pick(all, func(p spot) bool { return len(of[x.Paragraphs[p.paragraph].ID]) > 0 && p.kind == Caption })
	}
	pairs := s.match(left(s.old, s.from, from), left(s.new, s.to, to), tied)
	for i, m := range pairs {
		if mine[s.old.Paragraphs[s.from[m.old].paragraph].ID] || theirs[s.new.Paragraphs[s.to[m.new].paragraph].ID] {
			doubt(pairs[i : i+1])
		}
	}
}

// cells pairs the cells of a table by their headers, because the same number
// stands in many places. Without telling headers the place decides, but a number
// is only the same one under the same headers.
func (s *succession) cells() {
	list := func(x *Structure, all []spot) map[string]int {
		index := map[string]int{}
		for i, p := range all {
			if p.kind == CellText {
				index[x.Paragraphs[p.paragraph].ID] = i
			}
		}
		return index
	}
	from, to := list(s.old, s.from), list(s.new, s.to)
	words := map[string]int{"": 0} // each text once, however many cells it heads
	names := func(index map[string]int, all []spot, t Table) (map[[2]int]int, map[[2]int]int, map[[2]int]int) {
		text, places := map[[2]int]int{}, map[[2]int]int{}
		for _, c := range t.Cells {
			at := [2]int{c.Row, c.Col}
			places[at] = index[c.Paragraph]
			word := norm(all[index[c.Paragraph]].text)
			if _, ok := words[word]; !ok {
				words[word] = len(words)
			}
			text[at] = words[word]
		}
		named, twice := map[[2]int]int{}, map[[2]int]bool{}
		for _, c := range t.Cells {
			key := [2]int{text[[2]int{c.Row, 0}], text[[2]int{0, c.Col}]}
			if _, twice[key] = named[key]; !twice[key] {
				named[key] = places[[2]int{c.Row, c.Col}]
			}
		}
		for key, x := range twice {
			if x {
				delete(named, key)
			}
		}
		return named, places, text
	}
	for i := range s.old.Tables {
		j, ok := s.tables[i]
		if !ok {
			continue
		}
		if s.old.Tables[i].Partial || s.new.Tables[j].Partial {
			s.whole = false
			continue
		}
		a, x, was := names(from, s.from, s.old.Tables[i])
		b, y, is := names(to, s.to, s.new.Tables[j])
		used, done := map[int]bool{}, map[int]bool{}
		certain := s.sameTables[i]
		add := func(i, j int, headers bool) {
			if used[j] || done[i] {
				return
			}
			used[j], done[i] = true, true
			how := Edited
			if headers && certain && norm(s.from[i].text) == norm(s.to[j].text) {
				how = Same
			}
			s.pairs = append(s.pairs, match{i, j, Span{0, len([]rune(s.from[i].text))}, Span{0, len([]rune(s.to[j].text))}, how})
		}
		for key, i := range a {
			if j, ok := b[key]; ok {
				add(i, j, true)
			}
		}
		if len(x) == len(y) {
			for at, i := range x {
				row, column := [2]int{at[0], 0}, [2]int{0, at[1]}
				if j, ok := y[at]; ok {
					add(i, j, at[0] == 0 || at[1] == 0 || was[row] == is[row] && was[column] == is[column])
				}
			}
		}
	}
}

// wholes finds the paragraphs that went into one paragraph and nothing else.
func (s *succession) wholes() {
	to, from := map[int][]int{}, map[int][]int{}
	note := func(m map[int][]int, a, b int) {
		if !slices.Contains(m[a], b) {
			m[a] = append(m[a], b)
		}
	}
	for _, m := range s.pairs {
		note(to, s.from[m.old].paragraph, s.to[m.new].paragraph)
		note(from, s.to[m.new].paragraph, s.from[m.old].paragraph)
	}
	s.paragraphs = map[int]int{}
	for i, list := range to {
		if len(list) == 1 && len(from[list[0]]) == 1 {
			s.paragraphs[i] = list[0]
		}
	}
}

// name gives the parts of the new version their ids: the old one where a part is
// the same, and one that was never used elsewhere.
func (s *Structure) name(from *succession, next int) int {
	renamed := map[string]string{}
	fresh := func(letter string) string {
		next++
		return letter + strconv.Itoa(next)
	}
	inverse := func(m map[int]int) map[int]int {
		out := map[int]int{}
		for a, b := range m {
			out[b] = a
		}
		return out
	}
	if from == nil {
		from = &succession{old: &Structure{}, new: s, to: s.spots()}
	}
	back := inverse(from.paragraphs)
	for i := range s.Paragraphs {
		p := &s.Paragraphs[i]
		id := ""
		if a, ok := back[i]; ok {
			id = from.old.Paragraphs[a].ID
		} else {
			id = fresh("p")
		}
		renamed["p"+p.ID], p.ID = id, id
	}
	same := map[int]string{}
	for _, m := range from.pairs {
		x := from.old.at(from.from[m.old])
		if m.how == Same {
			same[m.new] = x.ID
		} else {
			y := s.at(from.to[m.new])
			y.From = append(y.From, Origin{x.ID, m.source})
		}
	}
	for i, x := range from.to {
		y := s.at(x)
		id := same[i]
		if id == "" {
			id = fresh("s")
		}
		renamed["s"+y.ID], y.ID = id, id
	}
	back = inverse(from.sections)
	for i := range s.Sections {
		x := &s.Sections[i]
		if a, ok := back[i]; ok {
			x.ID = from.old.Sections[a].ID
		} else {
			x.ID = fresh("h")
		}
		for j := range x.Paragraphs {
			x.Paragraphs[j] = renamed["p"+x.Paragraphs[j]]
		}
	}
	back = inverse(from.tables)
	for i := range s.Tables {
		x := &s.Tables[i]
		if a, ok := back[i]; ok {
			x.ID = from.old.Tables[a].ID
		} else {
			x.ID = fresh("t")
		}
		x.Caption = renamed["p"+x.Caption]
		for j := range x.Cells {
			x.Cells[j].Paragraph = renamed["p"+x.Cells[j].Paragraph]
		}
	}
	back = inverse(from.figures)
	for i := range s.Figures {
		x := &s.Figures[i]
		if a, ok := back[i]; ok {
			x.ID = from.old.Figures[a].ID
		} else {
			x.ID = fresh("f")
		}
		x.Caption = renamed["p"+x.Caption]
	}
	back = inverse(from.footnotes)
	for i := range s.Footnotes {
		x := &s.Footnotes[i]
		if a, ok := back[i]; ok {
			x.ID = from.old.Footnotes[a].ID
		} else {
			x.ID = fresh("n")
		}
		x.Paragraph, x.Sentence = renamed["p"+x.Paragraph], renamed["s"+x.Sentence]
	}
	return next
}

var pointing = regexp.MustCompile(`(?i)((?:上|前)一?[节節章]|前文|上文|前述|\b(?:previous|preceding|last) (?:section|chapter)\b|\b(?:see|shown|noted|described|discussed|reported) (?:above|earlier)\b)|(下一?[节節章]|[后後]文|下文|\b(?:next|following) (?:section|chapter)\b|\b(?:see|shown|noted|described|discussed|reported) below\b)`)

// alignment reports the succession by the names of the parts, which the new
// version has to have by now.
func (s *succession) alignment(against refs.Ref) *Alignment {
	out := &Alignment{Against: against, Pairs: []Pair{}, Added: []string{}, Deleted: []string{}, Pending: []string{}, PendingOld: []string{}, Detached: []string{}, Shifted: []Shift{}, Partial: !s.whole}
	became := map[string][]Pair{}
	left, right := make([]bool, len(s.from)), make([]bool, len(s.to))
	for _, m := range s.pairs {
		p := Pair{Old: s.old.at(s.from[m.old]).ID, New: s.new.at(s.to[m.new]).ID, Source: m.source, Target: m.target, How: m.how, Decision: Reconfirm}
		if m.how == Same {
			p.Decision = Inherited
		} else {
			was, is := contrast(s.reads(0, m.old).in(m.source), s.reads(1, m.new).in(m.target))
			p.MeaningChanged = len(was)+len(is) > 0
		}
		out.Pairs, left[m.old], right[m.new] = append(out.Pairs, p), true, true
		became[p.Old] = append(became[p.Old], p)
	}
	// What is left on both sides may be one text in two languages.
	foreign := func(all []spot, paired []bool) func(spot) bool {
		seen := map[string]bool{}
		for i, x := range all {
			seen[language(x.text)] = seen[language(x.text)] || !paired[i]
		}
		return func(x spot) bool {
			lang := language(x.text)
			return lang == "han" && seen["other"] || lang == "other" && seen["han"]
		}
	}
	translated, original := foreign(s.to, right), foreign(s.from, left)
	for i, x := range s.from {
		if !left[i] {
			if id := s.old.at(x).ID; translated(x) {
				out.PendingOld = append(out.PendingOld, id)
			} else {
				out.Deleted = append(out.Deleted, id)
			}
		}
	}
	for i, x := range s.to {
		if !right[i] {
			if id := s.new.at(x).ID; original(x) {
				out.Pending = append(out.Pending, id)
			} else {
				out.Added = append(out.Added, id)
			}
		}
	}
	start := map[string]int{}
	for _, p := range s.old.Paragraphs {
		for _, x := range p.Sentences {
			start[x.ID] = x.Span[0]
		}
	}
	for i, j := range s.footnotes {
		// The part of the sentence that the mark stood at has to hold it still. The
		// parts may stand in another order now.
		from, to, at := s.old.Footnotes[i], s.new.Footnotes[j], ""
		parts := slices.SortedFunc(slices.Values(became[from.Sentence]), func(x, y Pair) int { return x.Source[0] - y.Source[0] })
		for _, p := range parts {
			if at == "" || p.Source[0] < from.At-start[from.Sentence] {
				at = p.New
			}
		}
		if from.Sentence != "" && at != to.Sentence {
			out.Detached = append(out.Detached, to.ID)
		}
	}
	slices.Sort(out.Detached)
	out.Paragraphs = s.moves()
	s.shifts(out)
	return out
}

func (x spot) body() bool { return x.kind == Text || x.kind == Item }

// kept finds the pairs that stand in their old order: the longest such list.
func (s *succession) kept() map[int]bool {
	best, before := []int{}, make([]int, len(s.pairs))
	for i, m := range s.pairs {
		if !s.from[m.old].body() {
			continue
		}
		k, _ := slices.BinarySearchFunc(best, m.new, func(j, to int) int { return s.pairs[j].new - to })
		before[i] = -1
		if k > 0 {
			before[i] = best[k-1]
		}
		if k == len(best) {
			best = append(best, i)
		} else {
			best[k] = i
		}
	}
	out := map[int]bool{}
	if len(best) > 0 {
		for i := best[len(best)-1]; i >= 0; i = before[i] {
			out[i] = true
		}
	}
	return out
}

// letters counts what is no white space.
func letters(s string) int { return utf8.RuneCountInString(strings.Join(strings.Fields(s), "")) }

// moves derives what became of the paragraphs from what became of their
// sentences.
func (s *succession) moves() []Moves {
	type fate struct {
		to            []int
		moved, edited bool
	}
	fates, sources, order := map[int]*fate{}, map[int][]int{}, s.kept()
	seen, covered := map[int]bool{}, map[int]int{}
	for i, m := range s.pairs {
		a, b := s.from[m.old], s.to[m.new]
		f := fates[a.paragraph]
		if f == nil {
			f = &fate{}
			fates[a.paragraph] = f
		}
		if !slices.Contains(f.to, b.paragraph) {
			f.to = append(f.to, b.paragraph)
		}
		if !slices.Contains(sources[b.paragraph], a.paragraph) {
			sources[b.paragraph] = append(sources[b.paragraph], a.paragraph)
		}
		at, ok := s.sections[a.section]
		f.moved = f.moved || !order[i] || a.section >= 0 && (!ok || at != b.section)
		seen[m.new] = true
		if m.how == Same {
			covered[m.old] = letters(a.text)
			continue
		}
		was, is := string(s.reads(0, m.old).runes[m.source[0]:m.source[1]]), string(s.reads(1, m.new).runes[m.target[0]:m.target[1]])
		f.edited = f.edited || m.how == Edited || m.how == Rewritten || norm(was) != norm(is)
		covered[m.old] += letters(was)
	}
	partly, more := map[int]bool{}, map[int]bool{}
	for i, x := range s.from {
		if covered[i] < letters(x.text) {
			partly[x.paragraph] = true
		}
	}
	for i, x := range s.to {
		more[x.paragraph] = more[x.paragraph] || !seen[i]
	}
	own := func(p Paragraph) bool { return p.Kind == Text || p.Kind == Item }
	out := []Moves{}
	for i, p := range s.old.Paragraphs {
		if !own(p) {
			continue
		}
		f := fates[i]
		if f == nil {
			out = append(out, Moves{[]string{p.ID}, []string{}, []string{Deleted}})
			continue
		}
		slices.Sort(f.to)
		x := Moves{[]string{p.ID}, []string{}, []string{}}
		merged, edited := false, f.edited || partly[i]
		for _, j := range f.to {
			x.New = append(x.New, s.new.Paragraphs[j].ID)
			merged, edited = merged || len(sources[j]) > 1, edited || more[j]
		}
		for _, mark := range []struct {
			name string
			on   bool
		}{{Moved, f.moved}, {Split, len(f.to) > 1}, {Merged, merged}, {Edited, edited}} {
			if mark.on {
				x.Marks = append(x.Marks, mark.name)
			}
		}
		if len(x.Marks) == 0 {
			x.Marks = append(x.Marks, Kept)
		}
		out = append(out, x)
	}
	for j, p := range s.new.Paragraphs {
		if own(p) && len(sources[j]) == 0 {
			out = append(out, Moves{[]string{}, []string{p.ID}, []string{Added}})
		}
	}
	return out
}

// mostPointed is how many words that point somewhere are looked at in all pairs.
const mostPointed = 1 << 16

// shifts finds the sentences that point at the section before or after them,
// where that is not the same section any more.
func (s *succession) shifts(out *Alignment) {
	titles, size := []string{}, 0
	for _, x := range s.old.Sections {
		titles, size = append(titles, x.Title), size+len(x.Title)
	}
	title := func(x *Structure, i int) string {
		if i < 0 || i >= len(x.Sections) {
			return ""
		}
		return x.Sections[i].Title
	}
	found, steps := map[int][]Word{}, 0
	for _, m := range s.pairs {
		a, b := s.from[m.old], s.to[m.new]
		if a.section < 0 || b.section < 0 {
			continue
		}
		words, ok := found[m.new]
		if !ok {
			at := counter(b.text)
			for _, w := range pointing.FindAllStringSubmatchIndex(b.text, -1) {
				kind := "previous"
				if w[2] < 0 {
					kind = "next"
				}
				words = append(words, Word{kind, Span{at(w[0]), at(w[1])}, b.text[w[0]:w[1]]})
			}
			found[m.new] = words
		}
		// Only those that came from this sentence.
		from, _ := slices.BinarySearchFunc(words, m.target[0], func(w Word, at int) int { return cmp.Compare(w.Span[1], at+1) })
		for _, word := range words[from:] {
			if word.Span[0] >= m.target[1] {
				break
			}
			if steps++; steps > mostPointed {
				out.Partial = true
				return
			}
			step := map[string]int{"previous": -1, "next": 1}[word.Kind]
			word.Kind = "pointer"
			was, now := a.section+step, b.section+step
			target, ok := s.sections[was]
			if was < 0 || was >= len(s.old.Sections) {
				target = -1 // it pointed at nothing before
			} else if !ok {
				target = -2 // the section is gone
			}
			if now < 0 || now >= len(s.new.Sections) {
				now = -1
			}
			if target == now {
				continue
			}
			x := Shift{s.new.at(b).ID, word, title(s.old, was), title(s.new, now)}
			if size += len(x.Was) + len(x.Now) + len(word.Text); size > mostShown {
				out.Partial = true
				return
			}
			out.Shifted, out.Order = append(out.Shifted, x), titles
		}
	}
}

func (s *Structure) paragraph(id string) *Paragraph {
	i := slices.IndexFunc(s.Paragraphs, func(p Paragraph) bool { return p.ID == id })
	if i < 0 {
		return &Paragraph{}
	}
	return &s.Paragraphs[i]
}
