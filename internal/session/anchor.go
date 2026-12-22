package session

import (
	"slices"
	"strings"
	"unicode"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

type AnchorResult struct {
	Status     string      `json:"status"`
	Reason     string      `json:"reason,omitempty"`
	Candidates []Candidate `json:"candidates"`
	Caret      *Caret      `json:"caret"`
}
type Caret struct {
	Record   string `json:"record"`
	Offset   int    `json:"offset"`
	Boundary bool   `json:"boundary"`
}
type Candidate struct {
	Parts  []Part   `json:"parts"`
	Prefix int      `json:"prefix,omitempty"`
	Suffix int      `json:"suffix,omitempty"`
	Diff   []Change `json:"diff,omitempty"`
}
type Part struct {
	Record string `json:"record"`
	Start  int    `json:"start"`
	End    int    `json:"end"`
	Text   string `json:"text"`
	Before string `json:"before"`
	After  string `json:"after"`
}
type Change struct {
	Op   string `json:"op"`
	Text string `json:"text"`
}

func (r record) part(i, j int) Part {
	return Part{r.id, i, j, string(r.text[i:j]), string(r.text[max(0, i-40):i]), string(r.text[j:min(len(r.text), j+40)])}
}
func match(a Anchor, rs []record) AnchorResult {
	text := []rune(a.Text)
	var hits []Candidate
	for _, r := range rs {
		if r.id == a.Record && fs.Hash([]byte(string(r.text))) == a.RecordSHA256 {
			return choose("exact", []Candidate{{Parts: []Part{r.part(a.Start, a.End)}}}, text, a.Caret)
		}
		for i := 0; i+len(text) <= len(r.text); i++ {
			if slices.Equal(r.text[i:i+len(text)], text) {
				hits = append(hits, Candidate{Parts: []Part{r.part(i, i+len(text))}})
			}
		}
	}
	if len(hits) > 0 {
		return choose("moved", hits, text, a.Caret)
	}
	for i, r := range rs {
		for start, ch := range r.text {
			if ch != text[0] {
				continue
			}
			if c, ok := split(text, rs, i, start); ok {
				hits = append(hits, c)
			}
		}
	}
	if len(hits) > 0 {
		return choose("split", hits, text, a.Caret)
	}
	if len(text) >= 8 {
		for _, r := range rs {
			hits = append(hits, rewrites(text, r)...)
		}
	}
	if len(hits) > 0 {
		return choose("rewritten", hits, text, a.Caret)
	}
	return missing("not_found")
}
func choose(kind string, hits []Candidate, text []rune, offset int) AnchorResult {
	if len(hits) > 1 {
		return AnchorResult{Status: "ambiguous", Candidates: hits}
	}
	c := hits[0]
	first := c.Parts[0]
	result := AnchorResult{Status: kind, Candidates: hits}
	caret := &Caret{Record: first.Record, Offset: first.Start + offset}
	switch kind {
	case "split":
		switch {
		case offset >= c.Prefix && offset <= len(text)-c.Suffix:
			caret.Boundary = true
			caret.Offset = first.End
		case offset > len(text)-c.Suffix:
			second := c.Parts[1]
			caret.Record = second.Record
			caret.Offset = second.End - (len(text) - offset)
		}
	case "rewritten":
		// The display alignment has the longest possible prefix. Every
		// other maximum trades one prefix rune for one matching suffix
		// rune, until the first mismatch or the four-rune minimum.
		part := []rune(first.Text)
		for p, s := c.Prefix, c.Suffix; p >= 4; p, s = p-1, s+1 {
			if text[len(text)-s] != part[len(part)-s] {
				break
			}
			mapped := first.Start + offset
			if offset >= p {
				if offset < len(text)-s || p == len(text)-s && offset == p {
					return result
				}
				mapped = first.End - (len(text) - offset)
			}
			if p != c.Prefix && mapped != caret.Offset {
				return result
			}
			caret.Offset = mapped
		}
	}
	result.Caret = caret
	return result
}
func separator(ch rune) bool {
	return unicode.IsSpace(ch) || strings.ContainsRune("，。！？；,.!?;", ch)
}
func common(a, b []rune) int {
	i := 0
	for i < min(len(a), len(b)) && a[i] == b[i] {
		i++
	}
	return i
}

// Only one join may change. Skip punctuation at that join, never in the
// interior of either segment, and never skip an intervening record.
func split(text []rune, rs []record, i, start int) (Candidate, bool) {
	left := rs[i]
	k := common(text, left.text[start:])
	for k > 0 && separator(text[k-1]) {
		k--
	}
	if k == 0 || k == len(text) {
		return Candidate{}, false
	}
	j := k
	for j < len(text) && separator(text[j]) {
		j++
	}
	if j == len(text) {
		return Candidate{}, false
	}
	right := left
	at := start + k
	for at < len(right.text) && separator(right.text[at]) {
		at++
	}
	if at == len(right.text) {
		if i+1 >= len(rs) {
			return Candidate{}, false
		}
		right = rs[i+1]
		at = 0
		for at < len(right.text) && separator(right.text[at]) {
			at++
		}
	} else if at == start+k && j == k {
		return Candidate{}, false
	}
	end := at + len(text) - j
	if end > len(right.text) || !slices.Equal(right.text[at:end], text[j:]) {
		return Candidate{}, false
	}
	return Candidate{Parts: []Part{left.part(start, start+k), right.part(at, end)}, Prefix: k, Suffix: len(text) - j}, true
}

// Enumerate matching endpoints, allowing insertions and deletions in the
// middle. Prefix and suffix must not claim the same code point twice.
func rewrites(text []rune, r record) []Candidate {
	var out []Candidate
	for start := 0; start+8 <= len(r.text); start++ {
		if !slices.Equal(r.text[start:start+4], text[:4]) {
			continue
		}
		for end := start + 8; end <= len(r.text); end++ {
			if !slices.Equal(r.text[end-4:end], text[len(text)-4:]) {
				continue
			}
			part := r.text[start:end]
			p := min(common(text, part), min(len(text), len(part))-4)
			s := 0
			for s < min(len(text), len(part))-p && text[len(text)-1-s] == part[len(part)-1-s] {
				s++
			}
			if p < 4 || s < 4 || 5*(p+s) < 3*len(text) {
				continue
			}
			c := Candidate{Parts: []Part{r.part(start, end)}, Prefix: p, Suffix: s}
			c.Diff = append(c.Diff, Change{"equal", string(text[:p])})
			for _, ch := range text[p : len(text)-s] {
				c.Diff = append(c.Diff, Change{"delete", string(ch)})
			}
			for _, ch := range part[p : len(part)-s] {
				c.Diff = append(c.Diff, Change{"insert", string(ch)})
			}
			c.Diff = append(c.Diff, Change{"equal", string(text[len(text)-s:])})
			out = append(out, c)
		}
	}
	return out
}
