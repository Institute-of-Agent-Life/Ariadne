package manuscript

import (
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Query asks where a paper speaks about a result. Results holds the result in
// every version, such as before and after a rerun.
type Query struct {
	Results    []ResultLoc `json:"results"`
	Constructs []refs.Ref  `json:"constructs"` // what the result is about
	Names      []string    `json:"names"`      // other words that the researcher uses for it
	Direction  string      `json:"direction"`  // "+", "-" or empty
	Narrowed   string      `json:"narrowed"`   // the part of the sample that the result holds for now
}

// BoundPlace is a place that is tied to the result.
type BoundPlace struct {
	Sentence refs.Ref  `json:"sentence"`
	Figure   string    `json:"figure,omitempty"`
	Text     string    `json:"text"`
	State    string    `json:"state"`
	By       string    `json:"by"` // claim, number, margin or mention
	Result   ResultLoc `json:"result"`
}

// Candidate is a sentence that may speak about the result without being tied to
// it. It is only a guess by its words.
type Candidate struct {
	Sentence   refs.Ref `json:"sentence"`
	Text       string   `json:"text"`
	Words      []Word   `json:"words"`
	Confidence string   `json:"confidence"`
}

// Alias is a name in the question that the dictionary gives to a construct. The
// names of one question should all lead to the same.
type Alias struct {
	Name      string   `json:"name"`
	Construct refs.Ref `json:"construct"`
}

var errNothing = errors.New("nothing to keep")

type Mentions struct {
	Bound      []BoundPlace `json:"bound"`
	Candidates []Candidate  `json:"candidates"`
	Opposite   []Candidate  `json:"opposite"`
	Scope      []Candidate  `json:"scope"` // speaks of the whole sample
	Conflicts  []Alias      `json:"alias_conflict"`
	Unsearched []Unread     `json:"unsearched"`
	Versions   []refs.Ref   `json:"versions"` // of the result, as the bound places use them
}

// Unread is a figure whose words cannot be searched and that nobody anchored.
type Unread struct {
	Document refs.Ref `json:"document"`
	Figure   string   `json:"figure"`
	Label    string   `json:"label"`
}

const lowConfidence = "低置信，待核"

// Mention is a guess that has to be settled before anything is suggested for
// its sentence.
type Mention struct {
	Schema     string      `json:"schema"`
	Sentence   refs.Ref    `json:"sentence"`
	Span       Span        `json:"span"`
	TextSHA256 string      `json:"text_sha256"`
	Candidates []ResultLoc `json:"candidates"`
	Words      []Word      `json:"words"`
	Confidence string      `json:"confidence"`
	State      string      `json:"state"`
	Reason     string      `json:"reason"`
	Bound      *Tied       `json:"bound"`
}

func (m Mention) refs() []refs.Ref {
	out := []refs.Ref{}
	for _, l := range m.Candidates {
		out = append(out, l.Ref)
	}
	if m.Bound != nil {
		out = append(out, m.Bound.Result.Ref, m.Bound.Claim)
	}
	return out
}

// Tied names the assertion and the result that a mention was bound to.
type Tied struct {
	Claim     refs.Ref  `json:"claim"`
	Assertion string    `json:"assertion"`
	Result    ResultLoc `json:"result"`
}

const (
	Unresolved = "unresolved"
	Settled    = "bound"
	Dismissed  = "dismissed"
)

// Mentions looks through the newest versions of all documents of a paper.
func (s *Store) Mentions(study refs.Study, paper string, q Query) (*Mentions, error) {
	d, err := s.desk(study, paper)
	if err != nil {
		return nil, err
	}
	return d.search(q)
}

func (d *desk) search(q Query) (*Mentions, error) {
	if !one(q.Direction, "", up, down) || len(q.Results) == 0 || slices.ContainsFunc(q.Names, blank) {
		return nil, invalid("query")
	}
	for _, l := range q.Results {
		if err := l.check(); err != nil {
			return nil, err
		}
		if err := d.cited(d.study, "results", l.Ref); err != nil {
			return nil, err
		}
		// Not even the places are listed for a result that nobody may see.
		if err := d.permitted(l.Ref); err != nil {
			return nil, err
		}
	}
	out := &Mentions{Bound: []BoundPlace{}, Candidates: []Candidate{}, Opposite: []Candidate{}, Scope: []Candidate{}, Conflicts: []Alias{}, Unsearched: []Unread{}, Versions: []refs.Ref{}}
	names, err := d.names(q, out)
	if err != nil {
		return nil, err
	}
	if err = d.bound(q, out); err != nil {
		return nil, err
	}
	for _, b := range out.Bound {
		if !slices.Contains(out.Versions, b.Result.Ref) {
			out.Versions = append(out.Versions, b.Result.Ref)
		}
	}
	tied := func(ref refs.Ref) bool {
		return slices.ContainsFunc(out.Bound, func(b BoundPlace) bool { return b.Sentence == ref && b.Figure == "" })
	}
	for _, t := range d.latest() {
		for _, x := range t.spots() {
			ref := t.ofSentence(t.Document.at(x).ID)
			if all := find(whole, "scope", x.text); q.Narrowed != "" && len(all) > 0 {
				out.Scope = append(out.Scope, Candidate{ref, x.text, all, lowConfidence})
			}
			words := named(x.text, names)
			if tied(ref) || len(words) == 0 || q.Direction == "" {
				continue
			}
			same, against := []Word{}, []Word{}
			for _, w := range turns(x.text) {
				if w.Kind == q.Direction {
					same = append(same, w)
				} else if w.Kind != negation {
					against = append(against, w)
				}
			}
			if len(same) > 0 {
				out.Candidates = append(out.Candidates, Candidate{ref, x.text, append(words, same...), lowConfidence})
			} else if len(against) > 0 {
				out.Opposite = append(out.Opposite, Candidate{ref, x.text, append(words, against...), lowConfidence})
			}
		}
		for _, f := range t.Figures {
			if !d.anchored(t.ref, f.ID) {
				out.Unsearched = append(out.Unsearched, Unread{t.ref, f.ID, f.Label})
			}
		}
	}
	return out, nil
}

// latest opens the newest main version of every document, by name.
func (d *desk) latest() []*text {
	out := []*text{}
	for _, id := range sortedKeys(d.heads) {
		if t, err := d.text(d.heads[id]); err == nil && t.Line == Main {
			out = append(out, t)
		}
	}
	return out
}

// anchored says whether somebody tied a figure to anything.
func (d *desk) anchored(document refs.Ref, figure string) bool {
	return slices.ContainsFunc(d.notes[strings.TrimPrefix(document.ID, d.id+"/")].Is.Margins, func(m Margin) bool {
		return m.Anchor.Figure == figure && (m.Result != nil || m.Claim != nil || !blank(m.Text))
	})
}

func named(text string, names []string) []Word {
	out, runes := []Word{}, []rune(text)
	have, at := normalized(text)
	taken := make([]bool, len(have))
	for _, name := range names {
		want := []rune(norm(name))
		for i := 0; i+len(want) <= len(have); i++ {
			end := i + len(want)
			if !slices.Equal(have[i:end], want) || partOfWord(have, i, end) || slices.Contains(taken[i:end], true) {
				continue
			}
			s := Span{at[i][0], at[end-1][1]}
			out = append(out, Word{"name", s, string(runes[s[0]:s[1]])})
			for ; i < end; i++ {
				taken[i] = true
			}
			i--
		}
	}
	slices.SortFunc(out, func(a, b Word) int { return a.Span[0] - b.Span[0] })
	return out
}

// partOfWord keeps "reply" from being found in "replying".
func partOfWord(text []rune, from, to int) bool {
	letter := func(i int) bool {
		return i >= 0 && i < len(text) && text[i] < 0x250 && (text[i] == '_' || unicode.IsLetter(text[i]))
	}
	return letter(from-1) && letter(from) || letter(to-1) && letter(to)
}

// names collects what the result can be called. A name of the question that the
// dictionary gives to different constructs is reported and not decided on.
func (d *desk) names(q Query, out *Mentions) ([]string, error) {
	names, about := slices.Clone(q.Names), []Alias{}
	studies := []refs.Study{d.study}
	if err := d.cited(d.study, "constructs", q.Constructs...); err != nil {
		return nil, err
	}
	if err := d.permitted(q.Constructs...); err != nil {
		return nil, err
	}
	for _, ref := range q.Constructs {
		c, err := load[causal.Construct](d.disk(), "construct", ref)
		if err != nil {
			return nil, err
		}
		for _, n := range append([]string{c.Name}, c.Aliases...) {
			names, about = append(names, n), append(about, Alias{n, ref})
		}
		if !slices.Contains(studies, ref.Study) {
			studies = append(studies, ref.Study)
		}
	}
	for _, study := range studies {
		words, err := d.newest(study, "construct")
		if err != nil {
			return nil, err
		}
		for _, o := range words {
			c, err := refs.Read[causal.Construct](o)
			if err != nil {
				return nil, err
			}
			for _, n := range append([]string{c.Name}, c.Aliases...) {
				if slices.ContainsFunc(names, func(x string) bool { return alike(x, n) }) {
					about = append(about, Alias{n, o.Ref})
				}
			}
		}
	}
	// The same id in two studies names two constructs.
	same := func(a, b refs.Ref) bool { return a.Study == b.Study && a.ID == b.ID }
	for _, a := range about {
		if !same(a.Construct, about[0].Construct) && len(out.Conflicts) == 0 {
			out.Conflicts = append(out.Conflicts, about[0])
		}
		if len(out.Conflicts) > 0 && !slices.ContainsFunc(out.Conflicts, func(x Alias) bool { return same(x.Construct, a.Construct) && alike(x.Name, a.Name) }) {
			out.Conflicts = append(out.Conflicts, a)
		}
	}
	return slices.DeleteFunc(names, blank), nil
}

// newest reads every object of a kind in a study, each in the newest version that
// may be shown. Nothing tells that there is another.
func (s *Store) newest(study refs.Study, kind string) ([]refs.Object, error) {
	d := s.disk()
	all, err := d.latest(study, func() ([]refs.Ref, error) {
		out := []refs.Ref{}
		ids, err := d.list(path.Dir(d.dir(study, kind, "x")))
		for _, id := range ids {
			list, e := d.versions(study, kind, id)
			out, err = append(out, list...), errors.Join(err, e)
		}
		return out, err
	})
	out := []refs.Object{}
	for _, o := range all {
		for err == nil {
			var state string
			if state, err = s.gate(Derived, o.Ref); err == nil && state == open {
				out = append(out, o)
			}
			if state == open || o.Ref.Version == 1 {
				break
			}
			o.Ref.Version--
			o.Content, err = d.read(o.Ref)
			o.Ref.SHA256 = fs.Hash(o.Content)
		}
	}
	return out, err
}

func alike(a, b string) bool { return norm(a) == norm(b) }

// bound lists the places that a claim, a number, a margin or a settled mention
// ties to the result.
func (d *desk) bound(q Query, out *Mentions) error {
	wanted := func(l ResultLoc) bool {
		return slices.ContainsFunc(q.Results, func(x ResultLoc) bool { return x.same(l) })
	}
	add := func(by string, a Anchor, l ResultLoc) error {
		if !wanted(l) {
			return nil
		}
		if a.Figure != "" {
			b := BoundPlace{Sentence: a.Document, Figure: a.Figure, State: Confirmed, By: by, Result: l}
			if !slices.Contains(out.Bound, b) {
				out.Bound = append(out.Bound, b)
			}
			return nil
		}
		places, err := d.now(a)
		if err != nil {
			return err
		}
		for _, p := range places {
			t := d.texts[d.head(a.Document)]
			b := BoundPlace{Sentence: t.ofSentence(p.Sentence), Text: t.said(p.Sentence), State: p.State, By: by, Result: l}
			if !slices.ContainsFunc(out.Bound, func(x BoundPlace) bool { return x.Sentence == b.Sentence && x.Figure == "" && x.Result.same(l) }) {
				out.Bound = append(out.Bound, b)
			}
		}
		return nil
	}
	for _, c := range d.claims {
		if c.Is.Result != nil {
			if err := add("claim", c.Is.Anchor, *c.Is.Result); err != nil {
				return err
			}
		}
		for _, a := range c.Is.Assertions {
			for _, e := range a.Evidence {
				if e.Locator != nil {
					if err := add("claim", c.Is.Anchor, e.loc()); err != nil {
						return err
					}
				}
			}
		}
	}
	for _, id := range sortedKeys(d.notes) {
		n := d.notes[id].Is
		for _, b := range n.Numbers {
			for _, l := range b.Value.places() {
				if err := add("number", b.Anchor, l); err != nil {
					return err
				}
			}
		}
		for _, m := range n.Margins {
			if m.Result != nil {
				if err := add("margin", m.Anchor, *m.Result); err != nil {
					return err
				}
			}
		}
	}
	for _, m := range d.mentions {
		if state, a, err := d.mention(m); err != nil {
			return err
		} else if state == Settled {
			if err := add("mention", a, m.Is.Bound.Result); err != nil {
				return err
			}
		}
	}
	return nil
}

// mention gives the present state of a stored guess. What was decided holds for
// the words that it was decided on, and for no others.
func (d *desk) mention(m kept[Mention]) (string, Anchor, error) {
	document, id, _ := cutSentence(m.Is.Sentence)
	from, _ := d.version(document)
	t, err := d.text(from)
	if err != nil {
		return "", Anchor{}, err
	}
	a := Anchor{Document: from, Sentence: id, Span: m.Is.Span, Text: cut(t.said(id), m.Is.Span)}
	places, err := d.now(a)
	switch {
	case err != nil:
		return "", a, err
	case len(places) == 0:
		return "", a, nil // the sentence is gone, and the question with it
	case places[0].State != Confirmed || d.texts[d.head(from)].ofSentence(places[0].Sentence).SHA256 != m.Is.TextSHA256:
		return Unresolved, a, nil
	}
	return m.Is.State, a, nil
}

type ScanRequest struct {
	RequestID string `json:"request_id"`
	Paper     string `json:"paper"`
	Query     Query  `json:"query"`
}

// Scan searches and keeps every guess as a mention, which then has to be bound or
// dismissed. One that was already answered for the same words stays answered.
func (s *Store) Scan(study refs.Study, by refs.Actor, q ScanRequest) ([]refs.Object, error) {
	if !by.IsResearcher() {
		return nil, refs.ErrIdentity
	}
	r, err := s.settle(study, by, library.Head{RequestID: q.RequestID}, "scan", q.Paper, q, func(d *desk) (func(*refs.Tx) error, error) {
		found, err := d.search(q.Query)
		if err != nil {
			return nil, err
		}
		return d.keep(q, found), nil
	})
	if err == errNothing {
		return []refs.Object{}, nil
	}
	return r.Outputs, err
}

// keep writes a mention for every guess that nobody was asked about.
func (d *desk) keep(q ScanRequest, found *Mentions) func(*refs.Tx) error {
	return func(tx *refs.Tx) error {
		fresh := []refs.Output{}
		for i, c := range append(slices.Clone(found.Candidates), found.Scope...) {
			at := Span{0, len([]rune(c.Text))}
			same := func(m kept[Mention]) bool {
				return m.Is.TextSHA256 == c.Sentence.SHA256 && m.Is.Span == at && m.Is.Sentence.ID == c.Sentence.ID &&
					slices.EqualFunc(m.Is.Candidates, q.Query.Results, ResultLoc.same)
			}
			if slices.ContainsFunc(d.mentions, same) || slices.ContainsFunc(fresh, func(o refs.Output) bool { return o.ID == c.Sentence.ID }) {
				continue
			}
			m := Mention{Schema: "ariadne.mention/v1", Sentence: c.Sentence, Span: at, TextSHA256: c.Sentence.SHA256, Candidates: q.Query.Results, Words: c.Words,
				Confidence: "low", State: Unresolved}
			fresh = append(fresh, refs.Output{ID: c.Sentence.ID})
			id := q.Paper + "/m-" + fs.Hash([]byte(q.RequestID + "/" + strconv.Itoa(i)))[:16]
			if _, err := tx.Put("mention", id, 0, m); err != nil {
				return err
			}
		}
		if len(fresh) == 0 {
			return errNothing
		}
		return nil
	}
}

type AnswerRequest struct {
	library.Head
	Paper string `json:"paper"`
	// State is bound, dismissed, or unresolved to open the question again.
	State     string     `json:"state"`
	Claim     *refs.Ref  `json:"claim"`
	Assertion string     `json:"assertion"`
	Result    *ResultLoc `json:"result"`
	Reason    string     `json:"reason"`
}

// Answer settles a mention, or takes the answer back.
func (s *Store) Answer(study refs.Study, by refs.Actor, q AnswerRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	return s.change(study, by, q.Head, "mention", q.Paper, q.ID, q, func(d *desk) (any, error) {
		i := slices.IndexFunc(d.mentions, func(m kept[Mention]) bool { return m.Ref.ID == d.id+"/"+q.ID })
		if i < 0 {
			return nil, refs.ErrNotFound
		}
		tied, err := d.answer(q)
		if err != nil {
			return nil, err
		}
		m := d.mentions[i].Is
		_, a, err := d.mention(d.mentions[i])
		if err != nil {
			return nil, err
		}
		places, err := d.now(a)
		if err != nil {
			return nil, err
		}
		if len(places) == 0 {
			return nil, refuse("sentence_deleted")
		}
		// The answer is about the sentence as it stands now.
		t := d.texts[d.head(a.Document)]
		m.Sentence, m.Span = t.ofSentence(places[0].Sentence), places[0].Span
		m.TextSHA256, m.State, m.Reason, m.Bound = m.Sentence.SHA256, q.State, q.Reason, tied
		return m, nil
	})
}

// answer checks what a mention is to be bound to, if it is.
func (d *desk) answer(q AnswerRequest) (*Tied, error) {
	switch q.State {
	case Settled:
		if q.Claim == nil || q.Result == nil || q.Claim.Kind != "paper_claim" || q.Claim.Study != d.study || !strings.HasPrefix(q.Claim.ID, d.id+"/") {
			return nil, invalid("result")
		}
		c, err := load[Claim](d.disk(), "paper_claim", *q.Claim)
		if err != nil {
			return nil, err
		}
		if err = d.permitted(*q.Claim); err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(c.Assertions, func(a Assertion) bool { return a.ID == q.Assertion }) {
			return nil, invalid("assertion")
		}
		return &Tied{*q.Claim, q.Assertion, *q.Result}, d.usable(d.study, Formula{Loc: q.Result})
	case Dismissed:
		if blank(q.Reason) {
			return nil, invalid("reason")
		}
	case Unresolved:
	default:
		return nil, invalid("state")
	}
	return nil, nil
}

// Asked is a mention with its present state.
type Asked struct {
	Ref   refs.Ref `json:"ref"`
	State string   `json:"state"`
	Mention
}

// Open lists the mentions of a paper in a state, or all of them. Of a guess about
// a result that may not be shown only the place is given, and its state is
// restricted, whatever was answered.
func (s *Store) Open(study refs.Study, paper, state string) ([]Asked, error) {
	d, err := s.desk(study, paper)
	if err != nil {
		return nil, err
	}
	out := []Asked{}
	for _, m := range d.mentions {
		now, _, err := d.mention(m)
		if err != nil {
			return nil, err
		}
		hides, err := d.hides(m.Is.refs()...)
		if err != nil {
			return nil, err
		}
		if hides != open && now != "" {
			now, m.Ref.SHA256 = Restricted, ""
			m.Is = Mention{Schema: m.Is.Schema, Sentence: m.Is.Sentence, Span: m.Is.Span, Reason: hidden(hides)}
		}
		if now == "" || state != "" && now != state {
			continue
		}
		m.Is.State = now
		out = append(out, Asked{m.Ref, now, m.Is})
	}
	return out, nil
}

// Holds lists why no suggestion may touch a sentence of the newest version now.
// The researcher may still change it.
func (s *Store) Holds(study refs.Study, sentence refs.Ref) ([]string, error) {
	if sentence.Study != study {
		return nil, refs.ErrStudy
	}
	paper, _, _ := strings.Cut(sentence.ID, "/")
	d, err := s.desk(study, paper)
	if err != nil {
		return nil, err
	}
	if _, err = d.disk().Resolve(sentence); err != nil {
		return nil, err
	}
	document, id, _ := cutSentence(sentence)
	head := d.head(document)
	if head.ID != document.ID || head.Version != document.Version {
		return []string{"not_latest"}, nil
	}
	out := []string{}
	add := func(reason string) {
		if !slices.Contains(out, reason) {
			out = append(out, reason)
		}
	}
	if own, err := d.protected(head); err != nil {
		return nil, err
	} else if own[id] {
		add("handwritten")
	}
	here := func(list []Place) bool {
		return slices.ContainsFunc(list, func(p Place) bool { return p.Sentence == id })
	}
	for _, m := range d.mentions {
		state, a, err := d.mention(m)
		if err != nil {
			return nil, err
		}
		hides, err := d.hides(m.Is.refs()...)
		if err != nil {
			return nil, err
		}
		if hides == open && state != Unresolved || a.Document.ID != document.ID {
			continue
		}
		places, err := d.now(a)
		if err != nil {
			return nil, err
		}
		if here(places) && hides != open {
			add(Restricted)
		} else if here(places) {
			add("mention_unresolved")
		}
	}
	all, err := d.assess()
	if err != nil {
		return nil, err
	}
	for _, c := range all.Claims {
		if c.Anchor.Document.ID != document.ID || !here(c.Places) {
			continue
		}
		if slices.ContainsFunc(c.Places, func(p Place) bool { return p.Sentence == id && p.State == Pending }) {
			add("anchor_pending")
		}
		for _, a := range c.Assertions {
			if a.Restricted != "" {
				add(Restricted)
			}
			for _, f := range a.Frozen {
				add(f)
			}
		}
	}
	return out, nil
}
