package design

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const maxText = 5000

// Version is what one group sees. Carries are the words that bring about the
// manipulation. Everything else should be the same for every group. Order is
// the order in which the parts are shown.
type Version struct {
	ID      string   `json:"id"`
	Text    string   `json:"text"`
	Carries []string `json:"carries"`
	Order   []string `json:"order"`
}

// Tone marks a sentence that sounds different, which no count can find.
type Tone struct {
	Version string `json:"version"`
	Quote   string `json:"quote"`
}

type MarkedTone struct {
	Tone
	By refs.Actor `json:"by"`
}

type Material struct {
	Schema   string       `json:"schema"`
	Versions []Version    `json:"versions"`
	Tones    []MarkedTone `json:"tones"`
}

type MaterialRequest struct {
	Head
	Versions []Version `json:"versions"`
	Tones    []Tone    `json:"tones"`
}

var (
	sentenceEnd = regexp.MustCompile(`[。！？!?]+|\.(?:\s|$)`)
	numberIn    = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)?`)
	addressIn   = regexp.MustCompile(`您|贵方|貴方|先生|女士|老师|老師`)
)

func sentences(text string) []string {
	out, from := []string{}, 0
	for _, at := range append(sentenceEnd.FindAllStringIndex(text, -1), []int{len(text), len(text)}) {
		if s := strings.TrimSpace(text[from:at[1]]); s != "" {
			out = append(out, s)
		}
		from = at[1]
	}
	return out
}

func (s *Store) SaveMaterial(study refs.Study, by refs.Actor, q MaterialRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "material", q, func(*Reader) (any, error) {
		m := Material{Schema: "ariadne.material/v1", Versions: q.Versions, Tones: []MarkedTone{}}
		ids := []string{}
		for _, v := range q.Versions {
			ids = append(ids, v.ID)
			if blank(v.Text) || utf8.RuneCountInString(v.Text) > maxText || !distinct(v.Order) {
				return nil, invalid("versions." + v.ID)
			}
			for _, c := range v.Carries {
				if blank(c) || !strings.Contains(v.Text, c) {
					return nil, invalid("versions." + v.ID + ".carries")
				}
			}
		}
		if len(ids) < 2 || !distinct(ids) {
			return nil, invalid("versions")
		}
		for _, t := range q.Tones {
			i := slices.Index(ids, t.Version)
			if i < 0 || !slices.Contains(sentences(q.Versions[i].Text), t.Quote) {
				return nil, refuse("quote_not_a_sentence")
			}
			m.Tones = append(m.Tones, MarkedTone{t, by})
		}
		return m, nil
	})
}

// Counts are differences that the core can find by itself.
type Counts struct {
	Characters int `json:"characters"`
	Sentences  int `json:"sentences"`
	Numbers    int `json:"numbers"`
	Addresses  int `json:"addresses"`
	Entries    int `json:"entries"`
}

func counts(text string) Counts {
	return Counts{utf8.RuneCountInString(text), len(sentenceEnd.FindAllString(text, -1)), len(numberIn.FindAllString(text, -1)),
		len(addressIn.FindAllString(text, -1)), len(sentences(text))}
}

func (a Counts) minus(b Counts) Counts {
	return Counts{a.Characters - b.Characters, a.Sentences - b.Sentences, a.Numbers - b.Numbers, a.Addresses - b.Addresses, a.Entries - b.Entries}
}

// Edit is a stretch of text that differs.
type Edit struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Difference compares two versions word for word. Unintended is what the
// manipulation does not explain.
type Difference struct {
	Edits      []Edit       `json:"edits"`
	Counts     Counts       `json:"counts"`
	Orders     [2][]string  `json:"orders"`
	Tones      []MarkedTone `json:"tones"`
	Unintended Unintended   `json:"unintended"`
}

type Unintended struct {
	Any    bool         `json:"any"`
	Edits  []Edit       `json:"edits"`
	Counts Counts       `json:"counts"`
	Order  bool         `json:"order"`
	Tones  []MarkedTone `json:"tones"`
}

// Compare compares two versions of a material.
func (m Material) Compare(from, to string) (Difference, error) {
	var pair [2]Version
	for i, id := range []string{from, to} {
		at := slices.IndexFunc(m.Versions, func(v Version) bool { return v.ID == id })
		if at < 0 {
			return Difference{}, refs.ErrNotFound
		}
		pair[i] = m.Versions[at]
	}
	a, b := pair[0], pair[1]
	d := Difference{Edits: []Edit{}, Counts: counts(b.Text).minus(counts(a.Text)), Orders: [2][]string{a.Order, b.Order},
		Tones: []MarkedTone{}, Unintended: Unintended{Edits: []Edit{}, Tones: []MarkedTone{}}}
	x, y := []rune(a.Text), []rune(b.Text)
	inX, inY := a.carried(x), b.carried(y)
	for _, e := range diff(x, y) {
		edit := Edit{string(x[e[0]:e[1]]), string(y[e[2]:e[3]])}
		d.Edits = append(d.Edits, edit)
		if slices.Contains(inX[e[0]:e[1]], false) || slices.Contains(inY[e[2]:e[3]], false) {
			d.Unintended.Edits = append(d.Unintended.Edits, edit)
		}
	}
	for _, t := range m.Tones {
		if from != to && (t.Version == from || t.Version == to) {
			d.Tones = append(d.Tones, t)
		}
	}
	u := &d.Unintended
	u.Counts, u.Order, u.Tones = counts(b.plain()).minus(counts(a.plain())), !slices.Equal(a.Order, b.Order), d.Tones
	u.Any = len(u.Edits) > 0 || u.Counts != Counts{} || u.Order || len(u.Tones) > 0
	return d, nil
}

// carried marks the characters that belong to the manipulation.
func (v Version) carried(text []rune) []bool {
	in := make([]bool, len(text))
	for _, c := range v.Carries {
		words := []rune(c)
		for i := 0; i+len(words) <= len(text); i++ {
			if slices.Equal(text[i:i+len(words)], words) {
				for k := range words {
					in[i+k] = true
				}
			}
		}
	}
	return in
}

// plain is the text without the manipulation. A mark keeps the words around it
// apart.
func (v Version) plain() string {
	text := []rune(v.Text)
	in, out := v.carried(text), []rune{}
	for i, r := range text {
		if !in[i] {
			out = append(out, r)
		} else if i == 0 || !in[i-1] {
			out = append(out, '\u00a0', '·', '\u00a0')
		}
	}
	return string(out)
}

// diff lists the stretches that differ, as ranges of a and b. The equal rest is
// a longest common subsequence.
func diff(a, b []rune) [][4]int {
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	x, y := a[head:len(a)-tail], b[head:len(b)-tail]
	width := len(y) + 1
	best := make([]uint16, (len(x)+1)*width) // maxText fits
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if x[i] == y[j] {
				best[i*width+j] = best[(i+1)*width+j+1] + 1
			} else {
				best[i*width+j] = max(best[(i+1)*width+j], best[i*width+j+1])
			}
		}
	}
	out := [][4]int{}
	i, j := 0, 0
	for i < len(x) || j < len(y) {
		if i < len(x) && j < len(y) && x[i] == y[j] {
			i, j = i+1, j+1
			continue
		}
		p, q := i, j
		for (i < len(x) || j < len(y)) && !(i < len(x) && j < len(y) && x[i] == y[j]) {
			if j == len(y) || i < len(x) && best[(i+1)*width+j] >= best[i*width+j+1] {
				i++
			} else {
				j++
			}
		}
		out = append(out, [4]int{head + p, head + i, head + q, head + j})
	}
	return out
}
