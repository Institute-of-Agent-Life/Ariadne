package manuscript

import (
	"errors"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// States of a number in a document.
const (
	Agrees       = "ok"
	Mismatch     = "mismatch"
	UnitMismatch = "unit_mismatch"
	NoValue      = "no_value"
	Unsourced    = "unsourced"
	Unconfirmed  = "unconfirmed" // the number is right, but not what the text says about it
)

// Checked is a number of a document against the result that it is bound to. A
// number without a binding is never compared with a guess.
type Checked struct {
	Sentence refs.Ref   `json:"sentence"`
	Number   Number     `json:"number"`
	State    string     `json:"state"`
	Note     string     `json:"note,omitempty"`
	Expected string     `json:"expected,omitempty"` // as it has to be written
	Exact    string     `json:"exact,omitempty"`
	Context  *Context   `json:"context,omitempty"`
	Source   *Context   `json:"source,omitempty"` // what the result says about itself
	Binding  string     `json:"binding,omitempty"`
	Pending  bool       `json:"pending,omitempty"` // the sentence changed since the number was bound
	Results  []refs.Ref `json:"results,omitempty"`
	*Lack
}

// Share is a change between two percentages that the same sentence states. The
// difference is in points, and the change relative to the first is in percent.
type Share struct {
	Sentence refs.Ref `json:"sentence"`
	Number   Number   `json:"number"`
	From     string   `json:"from"`
	To       string   `json:"to"`
	Points   string   `json:"points"`
	Relative string   `json:"relative"`
	Problem  string   `json:"problem"` // mismatch, or ambiguous for a bare percent
}

// Strong is a word that says more than an association, in a sentence whose
// evidence shows no more than one.
type Strong struct {
	Sentence refs.Ref `json:"sentence"`
	Word     Word     `json:"word"`
	Shown    string   `json:"shown"` // the strongest that the evidence shows, or empty without any
}

// Written lists the ways in which one result is written in all documents.
type Written struct {
	Result  Formula   `json:"result"`
	Numbers []Checked `json:"numbers"`
}

type Report struct {
	Document refs.Ref  `json:"document"`
	Numbers  []Checked `json:"numbers"`
	Shares   []Share   `json:"shares"`
	Causal   []Strong  `json:"causal"`
	Together []Written `json:"together"`
}

// Check compares every number and every causal word of the newest version of a
// document with what it rests on.
func (s *Store) Check(study refs.Study, paper, document string) (*Report, error) {
	d, err := s.desk(study, paper)
	if err != nil {
		return nil, err
	}
	t, err := d.opened(document)
	if err != nil {
		return nil, err
	}
	head := t.ref
	out := &Report{Document: head, Numbers: []Checked{}, Shares: []Share{}, Causal: []Strong{}, Together: []Written{}}
	if out.Numbers, err = d.numbersOf(t, &out.Together); err != nil {
		return nil, err
	}
	for _, other := range d.latest() {
		if state, err := d.closed(other.ref); err != nil {
			return nil, err
		} else if other.ref != head && state == open {
			if _, err = d.numbersOf(other, &out.Together); err != nil {
				return nil, err
			}
		}
	}
	here := func(c Checked) bool { return strings.HasPrefix(c.Sentence.ID, head.ID+"#") }
	out.Together = slices.DeleteFunc(out.Together, func(w Written) bool { return !slices.ContainsFunc(w.Numbers, here) || len(w.Numbers) < 2 })
	for _, x := range t.placed() {
		out.Shares = append(out.Shares, shares(t.ofSentence(t.Document.at(x).ID), x.text)...)
	}
	out.Causal, err = d.causal(t)
	return out, err
}

// numbersOf checks the numbers of one version, and files each under its result.
func (d *desk) numbersOf(t *text, together *[]Written) ([]Checked, error) {
	type stand struct {
		Binding
		Place
	}
	bindings := map[string][]stand{}
	for _, b := range d.notes[strings.TrimPrefix(t.ref.ID, d.id+"/")].Is.Numbers {
		places, err := d.now(b.Anchor)
		if err != nil {
			return nil, err
		}
		for _, p := range places {
			bindings[p.Sentence] = append(bindings[p.Sentence], stand{b, p})
		}
	}
	out := []Checked{}
	for _, x := range t.placed() {
		id := t.Document.at(x).ID
		all := numbers(x.text)
		for i, n := range all {
			if n.Kind == Label || n.Kind == Date {
				continue
			}
			c := Checked{Sentence: t.ofSentence(id), Number: n, State: Unsourced, Note: unsourcedText}
			means := []Binding{}
			for _, b := range bindings[id] {
				if !meets(n.Span, b.Span) || b.State == Pending && !inside(b.Span, n.Span) {
					continue // the words were rewritten, and the number is not known in them
				}
				c.Pending = c.Pending || b.State == Pending
				if !slices.ContainsFunc(means, b.means) {
					means = append(means, b.Binding)
				}
			}
			if err := d.settled(&c, means, x.text, all[:i+1]); err != nil {
				return nil, err
			}
			for _, b := range means {
				if c.State == Restricted {
					break
				}
				i := slices.IndexFunc(*together, func(w Written) bool { return w.Result.same(b.Value) })
				if i < 0 {
					i = len(*together)
					*together = append(*together, Written{Result: b.Value})
				}
				if list := &(*together)[i].Numbers; len(*list) == 0 || (*list)[len(*list)-1].Sentence != c.Sentence || (*list)[len(*list)-1].Number.Span != n.Span {
					*list = append(*list, c)
				}
			}
			out = append(out, c)
		}
	}
	return out, nil
}

var hundred = big.NewRat(100, 1)

// settled checks one number against all that it is bound to. Nothing about a
// hidden source is said but that there is one, and nothing is chosen between two
// results.
func (d *desk) settled(c *Checked, means []Binding, text string, upTo []Number) error {
	all := []refs.Ref{}
	for _, b := range means {
		all = append(all, b.Value.refs()...)
	}
	hides, err := d.hides(all...)
	switch {
	case err != nil:
		return err
	case hides != open:
		c.State, c.Note, c.Pending = Restricted, hidden(hides), false
		return nil
	case len(means) > 1:
		c.State, c.Note, c.Results = Conflict, conflictText, all
		return nil
	case len(means) == 1:
		return d.compare(c, means[0], text, upTo)
	}
	return nil
}

const conflictText = "同一个数字绑定了不同的结果"

// means says whether two bindings ask the same of a number.
func (b Binding) means(x Binding) bool {
	digits := func(n *int) int {
		if n == nil {
			return -1
		}
		return *n
	}
	return b.Value.same(x.Value) && b.Unit == x.Unit && digits(b.Digits) == digits(x.Digits) && b.Context == x.Context
}

func (d *desk) compare(c *Checked, b Binding, text string, upTo []Number) error {
	q, err := d.compute(b.Value)
	if errors.Is(err, ErrNotWired) {
		return err
	} else if err != nil {
		q = Quantity{Reason: "result_unusable"} // one lost run does not stop the check of the others
	}
	n := c.Number
	c.Binding, c.Results, c.Note, c.Context = b.ID, b.Value.refs(), "", &b.Context
	if q.rat == nil {
		c.State, c.Note, c.Lack = NoValue, q.Reason, q.Lack
		if state := map[string]string{"unit_mismatch": UnitMismatch, "unit_unknown": Unconfirmed}[q.Reason]; state != "" {
			c.State = state
		}
		return nil
	}
	if q.context != (Context{}) {
		c.Source = &q.context
	}
	x, fits := inUnit(q.rat, b, n)
	if stated := one(q.unit, Fraction, Percent, Point); stated && b.Unit != q.unit || q.unit != "" && !stated && b.Unit != "" {
		fits = false
	}
	if !fits {
		if c.State, c.Exact = UnitMismatch, q.Number; q.unit == "" && b.Unit == "" && b.Value.Op != "percent" && b.Value.Op != "ratio" {
			c.State = Agrees // nobody says what unit it has, so this one may be right
			c.unproven(q, b)
		}
		return nil
	}
	c.Exact = short(x)
	if n.Kind == Unclear {
		c.State, c.Note = Unclear, "看不清这个数字"
		return nil
	}
	defer func() {
		if c.State == Agrees {
			c.unproven(q, b)
		}
	}()
	digits := n.decimals()
	if b.Digits != nil {
		digits = *b.Digits
	}
	words, aside := b.Value.wordsFor(text, upTo)
	sign, clear := n.direction(words)
	if aside {
		sign, clear = n.aside(words)
		// A size and a value with its sign are written the same way there.
		clear = clear && (sign >= 0 || !n.holds(x, digits))
	}
	if !clear {
		c.State, c.Note = Unclear, "看不清变化的方向"
		return nil
	}
	if sign < 0 {
		x = new(big.Rat).Neg(x)
	}
	if n.Kind != Bound {
		c.Expected = rounded(x, digits)
	}
	if c.State = Mismatch; n.holds(x, digits) {
		c.State = Agrees
	}
	return nil
}

// unproven takes back that a number agrees when its result does not say the same
// about its unit and about what it was computed on.
func (c *Checked) unproven(q Quantity, b Binding) {
	missing := []string{}
	for _, x := range [][3]string{{"分母", b.Context.Denominator, q.context.Denominator}, {"时间窗", b.Context.Window, q.context.Window}, {"尺度", b.Context.Scale, q.context.Scale}} {
		if x[1] != "" && norm(x[1]) != norm(x[2]) {
			missing = append(missing, x[0])
		}
	}
	// A quotient and a relative change have their own unit, whatever the results have.
	if q.unit == "" && (b.Unit != "" || c.Number.Unit != "") && !one(b.Value.Op, "percent", "ratio") {
		missing = append(missing, "单位")
	}
	if len(missing) > 0 {
		c.State, c.Note = Unconfirmed, "结果没有证实："+strings.Join(missing, "、")
	}
}

// inUnit turns a result into the unit that a number is written in. It says no if
// a difference of percentages is not written in points, or a relative change is
// not called one.
func inUnit(x *big.Rat, b Binding, n Number) (*big.Rat, bool) {
	times := func() *big.Rat { return new(big.Rat).Mul(x, hundred) }
	switch {
	case b.Value.Op == "percent":
		return times(), n.Unit == Percent && n.relative
	case b.Value.Op == "ratio":
		return x, n.Unit == ""
	case b.Value.Op == "diff" && one(b.Unit, Fraction, Percent), b.Unit == Point:
		if b.Unit == Fraction {
			x = times()
		}
		return x, n.Unit == Point && !n.relative
	case n.Unit == Point, n.Unit == Percent && b.Unit == "":
		return x, false
	case n.Unit == Percent && b.Unit == Fraction:
		return times(), true
	}
	return x, true
}

var (
	starts   = regexp.MustCompile(`(?i)(?:从|從|由|自|\bfrom)\s*$`)
	reaches  = regexp.MustCompile(`(?i)^\s*(?:上升|下降|增加|减少|減少|提高|降低|升|降|增|减|減)?\s*(?:到|至|为|為|\bto\b)\s*(?:了\s*)?$`)
	changing = regexp.MustCompile(`(?i)` + ups + `|` + downs + `|` + `变化|變化|相差|差|\b(?:by|change[sd]?|difference|gain(?:s|ed)?|drop(?:s|ped)?)\b`)
)

// marksOfClauses end the words that belong to a number.
const marksOfClauses = "，,。；;、：:！？!?()（）"

// clause gives the words before the last of some numbers, and the one that
// follows it as in "1 percentage point decrease". Words before the clause count
// when the clause itself tells no direction.
func clause(runes []rune, upTo []Number) string {
	n, from := upTo[len(upTo)-1], 0
	if len(upTo) > 1 {
		from = upTo[len(upTo)-2].Span[1]
	}
	before, after := string(runes[min(from, n.lead):n.lead]), behind(runes, n).Text
	if i := strings.LastIndexAny(before, marksOfClauses); i >= 0 {
		_, size := utf8.DecodeRuneInString(before[i:])
		if near := before[i+size:] + " " + after; len(turns(near)) > 0 {
			return near
		}
	}
	return before + " " + after
}

// behind finds the word of direction right after a number.
func behind(runes []rune, n Number) Word {
	// No word that counts is longer than this, and a long sentence has many numbers.
	next := runes[n.Span[1]:min(n.Span[1]+40, len(runes))]
	if list := turns(strings.TrimPrefix(strings.TrimSpace(string(next)), "的")); len(list) > 0 && list[0].Span[0] == 0 {
		return list[0]
	}
	return Word{}
}

var filler = regexp.MustCompile(`(?i)(?:了|大?[约約]|[达達]|\b(?:by|of|about)\b|\s)*$`)

// closely is the most that stands between a denial and the number that it denies,
// as in "is not equal to".
var closely = regexp.MustCompile(`^(?:\P{Latin}{0,4}|\s*(?:\p{Latin}+\s+){0,3})$`)

// wordsFor gives the words that tell the direction of a number. A change has them
// anywhere in its clause, and so has any other value with such a word beside it.
// Without one only a denial of the number itself counts, or for a number that stands
// aside the words that it is added to.
func (f Formula) wordsFor(text string, upTo []Number) (words string, aside bool) {
	field, runes, n := f.places()[0].field(), []rune(text), upTo[len(upTo)-1]
	if one(f.Op, "diff", "percent") || f.Loc != nil && field == "delta" {
		return clause(runes, upTo), false
	}
	before := string(runes[:n.lead])
	before = before[max(0, strings.LastIndexAny(before, marksOfClauses)):]
	before = before[:filler.FindStringIndex(before)[0]]
	last, rest := Word{}, ""
	if list := turns(before); len(list) > 0 {
		last = list[len(list)-1]
		rest = string([]rune(before)[last.Span[1]:])
	}
	switch {
	case last.Kind == negation && closely.MatchString(rest+" "):
		return last.Text, false
	case f.Op == "ratio" || one(field, "n", "groups", "se"):
		return "", false
	case one(last.Kind, up, down) && rest == "", one(behind(runes, n).Kind, up, down):
		return clause(runes, upTo), false
	case last.Kind != "" || one(field, "ci.lo", "ci.hi", "interval.lo", "interval.hi") || field == "" && chance.MatchString(before):
		return "", false
	}
	return outside(runes[max(0, n.lead-longestBracket):n.lead]), true
}

var (
	chance      = regexp.MustCompile(`(?i)\bp\b`)
	significant = regexp.MustCompile(`(?i)(?:` + denials + `)\P{P}{0,8}?(?:[显顯]著|\bsignifican\w+)`)
)

// outside gives the clause that the innermost bracket or colon around the end of a
// text is added to, if it tells a direction or denies one.
func outside(text []rune) string {
	const opening, closing = "(（[", ")）]"
	deep, own, after := 0, true, false // whether no other clause was passed yet, and a bracket was
	for i := len(text) - 1; i >= 0; i-- {
		r := text[i]
		switch {
		case strings.ContainsRune(closing, r):
			deep++
			continue
		case strings.ContainsRune(opening, r) && deep > 0:
			deep--
			continue
		case deep > 0 || after && unicode.IsSpace(r):
			continue
		case strings.ContainsRune(opening, r) || own && strings.ContainsRune("：:", r):
			after = true // the words that it is added to may have other brackets
			continue
		case !after:
			own = own && !strings.ContainsRune(marksOfClauses, r)
			continue
		}
		before := string(text[:i+1])
		if j := strings.LastIndexAny(before, marksOfClauses); j >= 0 {
			_, size := utf8.DecodeRuneInString(before[j:])
			before = before[j+size:]
		}
		if len(turns(before)) > 0 {
			return before
		}
		after, own = false, false
	}
	return ""
}

// aside is the direction of a number that stands beside the words, as in a bracket.
// It can have its own sign then. That something is not significant denies nothing.
func (n Number) aside(words string) (sign int, clear bool) {
	ways := func(w Word) bool { return w.Kind != negation }
	if !slices.ContainsFunc(turns(words), ways) {
		words = significant.ReplaceAllString(words, "")
	}
	negative := n.negative
	n.negative = false
	sign, clear = n.direction(words)
	if negative {
		return 0, clear && sign <= 0
	}
	return sign, clear
}

// direction says which way a number goes by the words around it: 1 for up, -1 for
// down and 0 when they do not tell. Words against each other or against a sign, and
// those that are denied, are not clear.
func (n Number) direction(words string) (sign int, clear bool) {
	list := turns(words)
	for _, w := range list {
		way := map[string]int{up: 1, down: -1}[w.Kind]
		if way != 0 && (n.negative || sign == -way) {
			return 0, false
		}
		if way != 0 {
			sign = way
		}
	}
	return sign, !slices.ContainsFunc(list, func(w Word) bool { return w.Kind == negation })
}

// shares checks "from a% to b%" against the changes that the sentence goes on to
// state.
func shares(ref refs.Ref, text string) []Share {
	out, all, runes := []Share{}, numbers(text), []rune(text)
	bad := func(x Share, n Number, problem string) { x.Number, x.Problem = n, problem; out = append(out, x) }
	between := func(a, b int) string { return string(runes[a:b]) }
	begins := func(n Number) bool { return starts.MatchString(between(max(0, n.lead-20), n.lead)) }
	for i := 0; i+1 < len(all); i++ {
		a, b := all[i], all[i+1]
		if a.Unit != Percent && (a.Unit != "" || b.Unit != Percent) || b.Unit != Percent || a.Kind != Value || b.Kind != Value ||
			!begins(a) || !reaches.MatchString(between(a.Span[1], b.Span[0])) {
			continue
		}
		points := new(big.Rat).Sub(b.rat(), a.rat())
		relative := (*big.Rat)(nil)
		if a.rat().Sign() != 0 {
			relative = new(big.Rat).Mul(new(big.Rat).Quo(points, a.rat()), hundred)
		}
		x := Share{Sentence: ref, From: a.key(), To: b.key(), Points: short(points)}
		if relative != nil {
			x.Relative = short(relative)
		}
		// The words between the two may already say the wrong way.
		if way, clear := b.direction(between(a.Span[1], b.Span[0])); !clear {
			bad(x, b, "ambiguous")
		} else if way != 0 && way != points.Sign() {
			bad(x, b, Mismatch)
		}
		last := b.Span[1]
		for j, c := range all[i+2:] {
			said, words := between(last, max(last, c.lead)), clause(runes, all[:i+j+3])
			last = c.Span[1]
			if c.Unit == "" || c.Kind != Value && c.Kind != Bound || begins(c) || !changing.MatchString(said+words) {
				break
			}
			want := points
			if c.Unit == Percent {
				want = relative
			}
			way, clear := c.direction(words)
			switch {
			case c.Unit == Percent && !c.relative, !clear:
				bad(x, c, "ambiguous")
			case want == nil:
				bad(x, c, NoValue)
			case !c.fits(want, way):
				bad(x, c, Mismatch)
			}
		}
	}
	return out
}

// fits compares a number with a change. Without a direction and a sign only the
// size counts.
func (n Number) fits(x *big.Rat, way int) bool {
	if way == 0 && !n.negative {
		x = new(big.Rat).Abs(x)
	} else if way < 0 {
		x = new(big.Rat).Neg(x)
	}
	return n.holds(x, n.decimals())
}

// causal finds the words that claim a cause where no reviewed evidence for the
// sentence shows one.
func (d *desk) causal(t *text) ([]Strong, error) {
	type words struct {
		sentence string
		at       Span
		shown    string
		hidden   bool
	}
	said, all, of := []words{}, []Support{}, []int{}
	for _, c := range d.claims {
		if c.Is.Anchor.Document.ID != t.ref.ID {
			continue
		}
		own, err := d.itself(c.Ref)
		if err != nil {
			return nil, err
		}
		for _, a := range c.Is.Assertions {
			places, err := d.now(c.Is.at(a))
			if err != nil {
				return nil, err
			}
			for _, p := range places {
				if p.State != Confirmed {
					continue // the evidence was given for other words
				}
				said = append(said, words{sentence: p.Sentence, at: p.Span, hidden: own != open})
				for _, e := range a.Evidence {
					all, of = append(all, e), append(of, len(said)-1)
				}
			}
		}
	}
	list, err := d.weigh(all)
	if err != nil {
		return nil, err
	}
	for i, e := range list {
		x := &said[of[i]]
		if e.hidden != open {
			x.hidden = true
		} else if len(e.fallen) == 0 && one(e.vote(), "P", "Q") && slices.Index(strengths, e.Shows.Strength) > slices.Index(strengths, x.shown) {
			x.shown = e.Shows.Strength
		}
	}
	more := []string{}
	for _, w := range d.notes[strings.TrimPrefix(t.ref.ID, d.id+"/")].Is.CausalWords {
		more = append(more, regexp.QuoteMeta(w))
	}
	verbs := causing
	if len(more) > 0 {
		verbs = regexp.MustCompile(`(?i)` + strings.Join(more, "|") + `|` + causes)
	}
	out := []Strong{}
	for _, x := range t.placed() {
		id := t.Document.at(x).ID
		text := []rune(x.text)
		for _, w := range find(verbs, "causal", x.text) {
			s, hides := "", false
			for _, a := range said {
				if a.sentence == id && inside(w.Span, a.at) {
					hides = hides || a.hidden
					if slices.Index(strengths, a.shown) > slices.Index(strengths, s) {
						s = a.shown
					}
				}
			}
			if s != "causal" && !hides && !denial.MatchString(string(text[max(0, w.Span[0]-20):w.Span[0]])) {
				out = append(out, Strong{t.ofSentence(id), w, s})
			}
		}
	}
	return out, nil
}

// denial takes back the word that follows it.
var denial = regexp.MustCompile(`(?i)(?:不|未|没有|沒有|并未|並未|不会|不會|不能|\b(?:not|never|cannot))\s*$`)
