package tree

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// The fields of a text.
const (
	InQuestion  = "question"
	InSentence  = "sentence" // an original, which not everybody may see
	InVariable  = "variable"
	InProduct   = "product"
	InAssistant = "assistant"
	InRejection = "rejection"
	InText      = "text"
)

// Query has conditions that hold together. The times are half open.
type Query struct {
	Text      string     `json:"text"`
	Sentence  string     `json:"sentence"`
	Variable  string     `json:"variable"`
	Product   string     `json:"product"`
	Assistant string     `json:"assistant"`
	Rejection string     `json:"rejection"`
	From      *time.Time `json:"from"`
	To        *time.Time `json:"to"`
	// Scope keeps to these nodes and what is below them.
	Scope []Key `json:"scope"`
}

type Match struct {
	Field   string `json:"field"`
	Snippet string `json:"snippet"`
}

type Hit struct {
	Node       Key      `json:"node"`
	Label      string   `json:"label"`
	State      string   `json:"state"`
	Unverified string   `json:"unverified"` // why the state may be another one
	Group      string   `json:"group"`
	Matches    []Match  `json:"matches"`
	Ancestors  Ancestry `json:"ancestors"`
}

// Found has the first hits. Originals says in general that only those count that
// the researcher may see. It never says that one was left out.
type Found struct {
	Basis
	Hits      []Hit  `json:"hits"`
	Total     int    `json:"total"`
	Originals string `json:"originals"`
}

const (
	mostHits = 200
	around   = 30 // runes on both sides of a match
)

const (
	originalsUnwired = "未接入查看权核对，原句不参与检索"
	originalsAllowed = "只检索研究者现在有权查看的原句"
)

func (v *View) Search(q Query) (Found, error) {
	may := v.sight()
	out := Found{Basis: v.basis(may), Hits: []Hit{}, Originals: originalsAllowed}
	if v.access == nil {
		out.Originals = originalsUnwired
	}
	wanted := q.wanted()
	if len(wanted) == 0 && q.From == nil && q.To == nil || q.From != nil && q.To != nil && !q.From.Before(*q.To) {
		return out, ErrInvalid
	}
	in, e := v.below(q.Scope)
	if e != nil {
		return out, e
	}
	texts := v.searchable(may)
	for _, k := range v.order {
		n := v.nodes[k]
		if in != nil && !in[k] || !q.dated(n) {
			continue
		}
		matches, ok := match(texts[k], wanted)
		if !ok {
			continue
		}
		if out.Total++; len(out.Hits) < mostHits {
			out.Hits = append(out.Hits, Hit{k, n.Label, n.state, v.unverified(n), groupID(n.question), matches, v.ancestors(k, mostPaths)})
		}
	}
	return out, nil
}

type want struct {
	field string
	text  []rune
}

func (q Query) wanted() []want {
	out := []want{}
	for _, x := range []struct{ field, text string }{{InText, q.Text}, {InSentence, q.Sentence}, {InVariable, q.Variable}, {InProduct, q.Product}, {InAssistant, q.Assistant}, {InRejection, q.Rejection}} {
		if text, _ := normal(x.text); len(text) > 0 {
			out = append(out, want{x.field, text})
		}
	}
	return out
}

// dated says whether anything happened to a node in the time asked for.
func (q Query) dated(n *node) bool {
	if q.From == nil && q.To == nil {
		return true
	}
	within := func(at string) bool {
		t, e := time.Parse(time.RFC3339Nano, at)
		return e == nil && (q.From == nil || !t.Before(*q.From)) && (q.To == nil || t.Before(*q.To))
	}
	return within(n.At) || n.verdict != nil && within(n.verdict.At) || slices.ContainsFunc(n.moments, func(m Moment) bool { return within(m.At) })
}

func (v *View) below(scope []Key) (map[Key]bool, error) {
	if len(scope) == 0 {
		return nil, nil
	}
	in := map[Key]bool{}
	next := slices.Clone(scope)
	for i := 0; i < len(next); i++ {
		n := v.nodes[next[i]]
		if n == nil {
			return nil, ErrNotFound
		}
		if !in[next[i]] {
			in[next[i]] = true
			next = append(next, n.children...)
		}
	}
	return in, nil
}

// searchable collects the texts of every node. What the researcher may not see
// drops out here, before anything is compared, so no answer depends on it.
func (v *View) searchable(may func(*refs.Ref) bool) map[Key][]Text {
	out := map[Key][]Text{}
	add := func(k Key, field string, values ...string) {
		for _, x := range values {
			if x != "" {
				out[k] = append(out[k], Text{Node: k, Field: field, Value: x})
			}
		}
	}
	for _, k := range v.order {
		n := v.nodes[k]
		add(k, InQuestion, n.Question)
		add(k, InText, n.Label, n.Testing, k.ID)
		add(k, InAssistant, n.By)
		for _, w := range n.works {
			add(k, InAssistant, w.Seat)
		}
		if n.verdict != nil && n.verdict.State == Rejected {
			add(k, InRejection, n.verdict.Reason)
		} else if n.verdict != nil {
			add(k, InText, n.verdict.Reason)
		}
	}
	for _, x := range v.texts {
		if (x.Field == InSentence || x.Of != nil) && !may(x.Of) {
			continue
		}
		out[x.Node] = append(out[x.Node], x)
	}
	return out
}

// sight says for one answer what the researcher may see. The right to see an
// original can end at any time, so the next answer asks again.
func (v *View) sight() func(*refs.Ref) bool {
	allowed := map[refs.Ref]bool{}
	return func(of *refs.Ref) bool {
		if v.access == nil || of == nil {
			return false
		}
		ok, asked := allowed[*of]
		if !asked {
			ok = v.access.Check(v.Study, "original", *of) == nil
			allowed[*of] = ok
		}
		return ok
	}
}

func (v *View) basis(may func(*refs.Ref) bool) Basis {
	b := v.Basis
	b.Problems = slices.Clone(b.Problems)
	for _, x := range v.hidden {
		if may(x.Of) {
			b.Problems = append(b.Problems, x)
		}
	}
	return b
}

// match finds one place for each condition. The general one looks everywhere but
// in originals, which have a condition of their own.
func match(texts []Text, wanted []want) ([]Match, bool) {
	out := []Match{}
	for _, w := range wanted {
		i := slices.IndexFunc(texts, func(x Text) bool {
			if x.Field != w.field && (w.field != InText || x.Field == InSentence) {
				return false
			}
			s := excerpt(x.Value, w.text)
			if s != "" {
				out = append(out, Match{x.Field, s})
			}
			return s != ""
		})
		if i < 0 {
			return nil, false
		}
	}
	return out, true
}

// normal makes case, width and spacing no matter. It also returns where each
// rune came from.
func normal(s string) (out []rune, from []int) {
	space := true
	for i, r := range s {
		if r >= '！' && r <= '～' {
			r -= '！' - '!'
		}
		if unicode.IsSpace(r) {
			if space {
				continue
			}
			r = ' '
		}
		space = r == ' '
		out, from = append(out, unicode.ToLower(r)), append(from, i)
	}
	if n := len(out); n > 0 && space {
		out, from = out[:n-1], from[:n-1]
	}
	return out, from
}

// excerpt returns the surroundings of the first match, as they were written, or
// nothing.
func excerpt(s string, want []rune) string {
	text, from := normal(s)
	folded := string(text)
	at := strings.Index(folded, string(want))
	if at < 0 {
		return ""
	}
	first := utf8.RuneCountInString(folded[:at])
	start, end := max(0, first-around), first+len(want)+around
	if end >= len(from) {
		return strings.TrimSpace(s[from[start]:])
	}
	return s[from[start]:from[end]]
}
