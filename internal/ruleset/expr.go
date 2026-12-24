package ruleset

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
)

// Limits of one condition. Nobody writes one by hand that is near them.
const (
	deepest   = 10
	mostParts = 200
	mostWords = 2000
	longest   = 2000 // characters of a pattern
)

// Expr is a condition about one item. It has exactly one of its members, or
// field and in together. It reads the item and the labels it has, and neither a
// clock nor chance.
type Expr struct {
	All         []Expr   `json:"all,omitzero"`
	Any         []Expr   `json:"any,omitzero"`
	Not         *Expr    `json:"not,omitempty"`
	Field       string   `json:"field,omitempty"`
	In          []string `json:"in,omitzero"`
	ContainsAny []string `json:"contains_any,omitzero"`
	Matches     string   `json:"matches,omitempty"` // RE2
	Template    string   `json:"template,omitempty"`
	Label       string   `json:"label,omitempty"`
	Length      *Length  `json:"length,omitempty"`
	Between     *Between `json:"between,omitempty"`
}

// Length compares the number of characters of the text.
type Length struct {
	Op    string `json:"op"`
	Value int    `json:"value"`
}

// Between is a stretch of time. The end is not part of it.
type Between struct {
	Time string     `json:"time"`
	From *time.Time `json:"from"`
	To   *time.Time `json:"to"`
}

// Times that every item can have, whatever its columns are.
const (
	eventAt    = "event_at"
	capturedAt = "captured_at"
)

// Truth is what a condition comes to. What cannot be told is neither true nor
// false, and stays so when it is turned around.
type Truth string

const (
	Yes     Truth = "true"
	No      Truth = "false"
	Unknown Truth = "unknown"
)

func truth(b bool) Truth {
	if b {
		return Yes
	}
	return No
}

// check compares the shape of a condition with what there is. Labels are those
// that a definition has.
func (e *Expr) check(labels []string) error {
	parts, words := 0, 0
	var walk func(e *Expr, depth int) error
	walk = func(e *Expr, depth int) error {
		if parts++; depth > deepest || parts > mostParts {
			return refuse("condition_too_large")
		}
		n := 0
		for _, has := range []bool{e.All != nil, e.Any != nil, e.Not != nil, e.Field != "" || e.In != nil, e.ContainsAny != nil,
			e.Matches != "", e.Template != "", e.Label != "", e.Length != nil, e.Between != nil} {
			if has {
				n++
			}
		}
		if n != 1 {
			return invalid("expr")
		}
		switch {
		case e.All != nil || e.Any != nil:
			list := append(slices.Clone(e.All), e.Any...)
			if len(list) == 0 {
				return invalid("expr")
			}
			for i := range list {
				if err := walk(&list[i], depth+1); err != nil {
					return err
				}
			}
		case e.Not != nil:
			return walk(e.Not, depth+1)
		case e.In != nil || e.Field != "":
			if words += len(e.In); blank(e.Field) || len(e.In) == 0 {
				return invalid("expr.field")
			}
		case e.ContainsAny != nil:
			if words += len(e.ContainsAny); len(e.ContainsAny) == 0 || slices.ContainsFunc(e.ContainsAny, blank) {
				return invalid("expr.contains_any")
			}
		case e.Matches != "":
			if utf8.RuneCountInString(e.Matches) > longest {
				return refuse("condition_too_large")
			}
			if _, err := regexp.Compile(e.Matches); err != nil {
				return invalid("expr.matches")
			}
		case e.Label != "":
			if !slices.Contains(labels, e.Label) {
				return refuse("unknown_label:" + e.Label)
			}
		case e.Length != nil:
			if !one(e.Length.Op, "lt", "le", "eq", "ge", "gt") || e.Length.Value < 0 {
				return invalid("expr.length")
			}
		case e.Between != nil:
			b := e.Between
			if !one(b.Time, eventAt, capturedAt) || b.From == nil && b.To == nil || b.From != nil && b.To != nil && !b.From.Before(*b.To) {
				return invalid("expr.between")
			}
		}
		if words > mostWords {
			return refuse("condition_too_large")
		}
		return nil
	}
	return walk(e, 1)
}

// verdict is what a condition says about one item: where in the text it holds,
// as offsets in bytes, and what it would have to know.
type verdict struct {
	is      Truth
	at      [][2]int
	missing []string
}

func lacks(what string) verdict { return verdict{is: Unknown, missing: []string{what}} }

// subject is an item with what the conditions can ask about it.
type subject struct {
	*coding.Item
	templates func() ([]string, bool) // of its capture, if somebody looked for them
	label     func(string) Truth
}

// Names of what an item can lack.
const (
	lacksText     = "text"
	lacksTemplate = "template"
	lacksLabel    = "label"
	lacksField    = "field:"
)

// value reads what an item can be sorted or picked by: a column, or what the
// core knows itself, which goes first.
func value(x *coding.Item, name string) string {
	switch name {
	case "record":
		return x.Record
	case eventAt, capturedAt:
		if at := moment(x, name); at != nil {
			return at.UTC().Format(time.RFC3339Nano)
		}
		return ""
	}
	return x.Column(name)
}

// moment is the time that value names, if it is one. The text of a time does not
// sort: a fraction of a second is only as long as it has to be, and a column has
// it in the notation of its source.
func moment(x *coding.Item, name string) *time.Time {
	switch name {
	case "record", "source":
		return nil
	case eventAt:
		return x.EventAt
	case capturedAt:
		return &x.CapturedAt
	}
	return x.Values[name].At
}

type condition func(subject) verdict

// compile turns a checked condition into a function, so that a pattern is only
// read once.
func (e *Expr) compile() (condition, error) {
	switch {
	case e.All != nil || e.Any != nil:
		list, ends, other := e.clauses()
		of, err := compiled(list)
		return func(x subject) verdict { return join(verdicts(of, x), ends, other) }, err
	case e.Not != nil:
		of, err := e.Not.compile()
		return func(x subject) verdict {
			v := of(x)
			switch v.is {
			case Yes:
				return verdict{is: No}
			case No:
				return verdict{is: Yes}
			}
			return v
		}, err
	case e.Field != "":
		return func(x subject) verdict {
			v := value(x.Item, e.Field)
			if v == "" {
				return lacks(lacksField + e.Field)
			}
			return verdict{is: truth(slices.Contains(e.In, v))}
		}, nil
	case e.ContainsAny != nil:
		return written(func(text string) (at [][2]int) {
			for _, w := range e.ContainsAny {
				for from := 0; ; {
					i := strings.Index(text[from:], w)
					if i < 0 {
						break
					}
					at = append(at, [2]int{from + i, from + i + len(w)})
					from += i + len(w)
				}
			}
			return at
		}), nil
	case e.Matches != "":
		re, err := regexp.Compile(e.Matches)
		if err != nil {
			return nil, invalid("expr.matches")
		}
		return written(func(text string) (at [][2]int) {
			for _, m := range re.FindAllStringIndex(text, -1) {
				at = append(at, [2]int{m[0], m[1]})
			}
			return at
		}), nil
	case e.Template != "":
		return func(x subject) verdict {
			list, ok := x.templates()
			if !ok {
				return lacks(lacksTemplate)
			}
			return verdict{is: truth(slices.Contains(list, e.Template))}
		}, nil
	case e.Label != "":
		return func(x subject) verdict {
			if is := x.label(e.Label); is != Unknown {
				return verdict{is: is}
			}
			return lacks(lacksLabel)
		}, nil
	case e.Length != nil:
		return func(x subject) verdict {
			if x.Missing != "" {
				return lacks(lacksText)
			}
			d := cmp.Compare(utf8.RuneCountInString(x.Text), e.Length.Value)
			return verdict{is: truth(map[string]bool{"lt": d < 0, "le": d <= 0, "eq": d == 0, "ge": d >= 0, "gt": d > 0}[e.Length.Op])}
		}, nil
	case e.Between != nil:
		b := e.Between
		return func(x subject) verdict {
			at := moment(x.Item, b.Time)
			if at == nil {
				return lacks(b.Time)
			}
			return verdict{is: truth((b.From == nil || !at.Before(*b.From)) && (b.To == nil || at.Before(*b.To)))}
		}, nil
	}
	return nil, invalid("expr")
}

// clauses are the conditions that one is made of. One that comes to ends decides
// them all, and other is what it is if none does.
func (e *Expr) clauses() (list []Expr, ends, other Truth) {
	if e.All != nil {
		return e.All, No, Yes
	}
	if e.Any != nil {
		return e.Any, Yes, No
	}
	return []Expr{*e}, Yes, No
}

func compiled(list []Expr) ([]condition, error) {
	of := []condition{}
	for i := range list {
		c, err := list[i].compile()
		if err != nil {
			return nil, err
		}
		of = append(of, c)
	}
	return of, nil
}

func verdicts(of []condition, x subject) []verdict {
	out := []verdict{}
	for _, c := range of {
		out = append(out, c(x))
	}
	return out
}

// join makes one verdict of several. If none comes to ends, one that cannot be
// told keeps all from being told.
func join(list []verdict, ends, other Truth) verdict {
	out := verdict{is: other}
	for _, v := range list {
		switch v.is {
		case ends:
			out.is = ends
		case Unknown:
			if out.missing = append(out.missing, v.missing...); out.is == other {
				out.is = Unknown
			}
		}
		if v.is == Yes {
			out.at = append(out.at, v.at...)
		}
	}
	if out.is != Unknown {
		out.missing = nil
	}
	if out.is != Yes {
		out.at = nil
	}
	slices.Sort(out.missing)
	out.missing = slices.Compact(out.missing)
	return out
}

// probe is the condition of a rule, ready to be asked clause by clause.
type probe struct {
	clauses     []condition
	ends, other Truth
	whole       piece
}

func (e *Expr) probe() (*probe, error) {
	list, ends, other := e.clauses()
	of, err := compiled(list)
	if err != nil {
		return nil, err
	}
	whole, err := e.pieces("")
	return &probe{of, ends, other, whole}, err
}

// find asks the condition about an item and writes down what the answer rests on.
func (c *probe) find(x subject, out *Finding) verdict {
	list := verdicts(c.clauses, x)
	if slices.ContainsFunc(list, func(v verdict) bool { return v.is != No }) {
		for _, v := range list {
			h := Held{Is: v.is, Missing: v.missing}
			if len(v.at) > 0 {
				h.Quotes, _ = evidence(x.Text, v.at)
			}
			out.Clauses = append(out.Clauses, h)
		}
	}
	out.Parts = c.whole.held(x)
	return join(list, c.ends, c.other)
}

// piece is a condition by its place in the whole one, with those that it is made of.
type piece struct {
	name string
	ask  condition
	of   []piece
}

// pieces takes a condition apart as far as each part holds or not by itself: the
// members of all and any, and single words. A not is left whole, since it holds because
// nothing inside of it does.
func (e *Expr) pieces(name string) (piece, error) {
	ask, err := e.compile()
	out := piece{name: cmp.Or(name, "/"), ask: ask}
	if err != nil {
		return out, err
	}
	under, list := "/any", e.Any
	switch {
	case e.All != nil:
		under, list = "/all", e.All
	case len(e.ContainsAny) > 1:
		for _, w := range e.ContainsAny {
			list = append(list, Expr{ContainsAny: []string{w}})
		}
	}
	for i := range list {
		p, err := list[i].pieces(name + under + strconv.Itoa(i))
		if err != nil {
			return out, err
		}
		out.of = append(out.of, p)
	}
	return out, nil
}

// held names the parts that made it true. A part of something that failed, or that
// nobody can tell, did nothing for that.
func (p *piece) held(x subject) []string {
	if p.ask(x).is != Yes {
		return nil
	}
	if len(p.of) == 0 {
		return []string{p.name}
	}
	var out []string
	for i := range p.of {
		out = append(out, p.of[i].held(x)...)
	}
	return out
}

// written asks about the text. A pattern can also hold where there is nothing to
// read.
func written(find func(string) [][2]int) condition {
	return func(x subject) verdict {
		if x.Missing != "" {
			return lacks(lacksText)
		}
		at := find(x.Text)
		return verdict{is: truth(at != nil), at: at}
	}
}

// mostSpans is how many places of one label are kept. All of them are counted, up
// to what a judgment can say.
const (
	mostSpans    = 100
	mostMentions = 1_000_000
)

// evidence turns places in a text into quotes, each place once. Where nothing
// can be quoted it is the whole text.
func evidence(text string, at [][2]int) (list []coding.Evidence, count int) {
	at = slices.DeleteFunc(slices.Clone(at), func(p [2]int) bool { return blank(text[p[0]:p[1]]) })
	slices.SortFunc(at, func(a, b [2]int) int { return cmp.Or(a[0]-b[0], a[1]-b[1]) })
	apart := [][2]int{}
	for _, p := range at {
		if n := len(apart); n > 0 && p[0] < apart[n-1][1] {
			apart[n-1][1] = max(apart[n-1][1], p[1])
		} else {
			apart = append(apart, p)
		}
	}
	if len(apart) == 0 {
		return []coding.Evidence{{Span: library.Span{0, utf8.RuneCountInString(text)}, Quote: text}}, 1
	}
	from, runes := 0, 0
	for _, p := range apart[:min(len(apart), mostSpans)] {
		start := runes + utf8.RuneCountInString(text[from:p[0]])
		from, runes = p[1], start+utf8.RuneCountInString(text[p[0]:p[1]])
		list = append(list, coding.Evidence{Span: library.Span{start, runes}, Quote: text[p[0]:p[1]]})
	}
	return list, min(len(apart), mostMentions)
}
