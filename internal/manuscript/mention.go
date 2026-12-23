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

type Mentions struct {
	Bound      []BoundPlace `json:"bound"`
	Candidates []Candidate  `json:"candidates"`
	Opposite   []Candidate  `json:"opposite"`
	Scope      []Candidate  `json:"scope"` // speaks of the whole sample
	Conflicts  []Alias      `json:"alias_conflict"`
	Unsearched []Unread     `json:"unsearched"`
	Versions   []refs.Ref   `json:"versions"` // of the result, as the bound places use them
}

// Unread is a figure whose words cannot be searched and that nobody anchored, or a
// whole document that may not be shown.
type Unread struct {
	Document   refs.Ref `json:"document"`
	Figure     string   `json:"figure"`
	Label      string   `json:"label"`
	Restricted string   `json:"restricted,omitempty"`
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
	tied, err := d.bound(q, out)
	if err != nil {
		return nil, err
	}
	for _, b := range out.Bound {
		if !slices.Contains(out.Versions, b.Result.Ref) {
			out.Versions = append(out.Versions, b.Result.Ref)
		}
	}
	for _, t := range d.latest() {
		if state, err := d.closed(t.ref); err != nil {
			return nil, err
		} else if state != open {
			ref := t.ref
			ref.SHA256 = ""
			out.Unsearched = append(out.Unsearched, Unread{Document: ref, Restricted: hidden(state)})
			continue
		}
		for _, x := range t.placed() {
			ref := t.ofSentence(t.Document.at(x).ID)
			if all := find(whole, "scope", x.text); q.Narrowed != "" && len(all) > 0 {
				out.Scope = append(out.Scope, Candidate{ref, x.text, all, lowConfidence})
			}
			words := named(x.text, names)
			if tied[ref] || len(words) == 0 || q.Direction == "" {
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
			if ok, err := d.anchored(t.ref, f.ID); err != nil {
				return nil, err
			} else if !ok {
				out.Unsearched = append(out.Unsearched, Unread{Document: t.ref, Figure: f.ID, Label: f.Label})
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

// anchored says whether somebody tied a figure to anything, and the same picture
// still stands there.
func (d *desk) anchored(document refs.Ref, figure string) (bool, error) {
	for _, m := range d.notes[strings.TrimPrefix(document.ID, d.id+"/")].Is.Margins {
		if m.Anchor.Figure != figure || m.Result == nil && m.Claim == nil && blank(m.Text) {
			continue
		}
		places, err := d.now(m.Anchor)
		if err != nil || len(places) > 0 && places[0].State == Confirmed {
			return err == nil, err
		}
	}
	return false, nil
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
// ties to the result. It returns the sentences about which nothing is left to ask:
// an answer was given for the results that were asked about then, and others ask
// again, also about a sentence that something else ties. What another list keeps
// back about a claim or an answer is no place here.
func (d *desk) bound(q Query, out *Mentions) (map[refs.Ref]bool, error) {
	tied, err := map[refs.Ref]bool{}, error(nil)
	add := func(by string, settled bool, a Anchor, l ResultLoc) {
		if err != nil || !slices.ContainsFunc(q.Results, l.same) {
			return
		}
		var places []Place
		places, err = d.now(a)
		for _, p := range places {
			t := d.texts[d.head(a.Document)]
			b := BoundPlace{Sentence: t.ref, Figure: p.Figure, State: p.State, By: by, Result: l}
			if p.Figure == "" {
				b.Sentence, b.Text = t.ofSentence(p.Sentence), t.said(p.Sentence)
				tied[b.Sentence] = tied[b.Sentence] || settled
			}
			i := slices.IndexFunc(out.Bound, func(x BoundPlace) bool {
				return x.Sentence == b.Sentence && x.Figure == b.Figure && x.Result.same(l)
			})
			if i < 0 {
				out.Bound = append(out.Bound, b)
			} else if out.Bound[i].State == Pending && b.State == Confirmed {
				out.Bound[i] = b
			}
		}
	}
	shows := func(own refs.Ref, a Anchor, of ...refs.Ref) bool {
		state, e := d.closed(a.Document)
		if e == nil && state == open {
			state, e = d.itself(own)
		}
		if e == nil && state == open {
			state, e = d.hides(of...)
		}
		err = errors.Join(err, e)
		return e == nil && state == open
	}
	for _, c := range d.claims {
		if c.Is.Result != nil && shows(c.Ref, c.Is.Anchor, c.Is.refs()...) {
			add("claim", true, c.Is.Anchor, *c.Is.Result)
		}
		for _, a := range c.Is.Assertions {
			of := a.refs()
			if c.Is.Result != nil {
				of = append(of, c.Is.Result.Ref)
			}
			if !shows(c.Ref, c.Is.Anchor, of...) {
				continue
			}
			for _, e := range a.Evidence {
				if e.Locator != nil {
					add("claim", true, c.Is.at(a), e.loc())
				}
			}
		}
	}
	for _, id := range sortedKeys(d.notes) {
		n, own := d.notes[id].Is, d.notes[id].Ref
		for _, b := range n.Numbers {
			if !shows(own, b.Anchor, b.Value.refs()...) {
				continue
			}
			for _, l := range b.Value.places() {
				add("number", true, b.Anchor, l)
			}
		}
		for _, m := range n.Margins {
			if !shows(own, m.Anchor, m.refs()...) {
				continue
			}
			list, e := d.meant(m)
			err = errors.Join(err, e)
			for _, l := range list {
				add("margin", true, m.Anchor, l)
			}
		}
	}
	again := []refs.Ref{}
	for _, m := range d.mentions {
		state, a, places, e := d.mention(m)
		if err = errors.Join(err, e); err != nil {
			return nil, err
		}
		if !shows(m.Ref, a, m.Is.refs()...) {
			continue
		}
		same := sameResults(m.Is.Candidates, q.Results)
		if state == Settled {
			add("mention", same, a, m.Is.Bound.Result)
		}
		if !same && slices.ContainsFunc(m.Is.Candidates, func(l ResultLoc) bool { return slices.ContainsFunc(q.Results, l.same) }) {
			again = append(again, d.texts[d.head(a.Document)].sentences(places)...)
		}
	}
	for _, ref := range again {
		delete(tied, ref)
	}
	return tied, err
}

// meant lists the results that a margin names itself or by a claim.
func (d *desk) meant(m Margin) ([]ResultLoc, error) {
	out := []ResultLoc{}
	if m.Result != nil {
		out = append(out, *m.Result)
	}
	if m.Claim == nil {
		return out, nil
	}
	c, err := load[Claim](d.disk(), "paper_claim", *m.Claim)
	if c.Result != nil {
		out = append(out, *c.Result)
	}
	for _, a := range c.Assertions {
		for _, e := range a.Evidence {
			if e.Locator != nil {
				out = append(out, e.loc())
			}
		}
	}
	return out, err
}

// mention gives the present state of a stored guess and the places of its
// sentence. What was decided holds for the words that it was decided on, and for
// no others. The state is empty when the sentence is gone, and the question with
// it.
func (d *desk) mention(m kept[Mention]) (string, Anchor, []Place, error) {
	document, id, _ := cutSentence(m.Is.Sentence)
	from, _ := d.version(document)
	t, err := d.text(from)
	if err != nil {
		return "", Anchor{}, nil, err
	}
	a := Anchor{Document: from, Sentence: id, Span: m.Is.Span, Text: cut(t.said(id), m.Is.Span)}
	places, err := d.now(a)
	switch {
	case err != nil || len(places) == 0:
		return "", a, places, err
	case len(places) > 1 || places[0].State != Confirmed || d.texts[d.head(from)].ofSentence(places[0].Sentence).SHA256 != m.Is.TextSHA256:
		return Unresolved, a, places, nil
	}
	return m.Is.State, a, places, nil
}

type ScanRequest struct {
	RequestID string `json:"request_id"`
	Paper     string `json:"paper"`
	Query     Query  `json:"query"`
}

// Scan searches and keeps every guess as a mention, which then has to be bound or
// dismissed. One that was already answered for the same words and the same results
// stays answered. For others it is asked again, and the old answer is history.
func (s *Store) Scan(study refs.Study, by refs.Actor, q ScanRequest) ([]refs.Object, error) {
	if !by.IsResearcher() {
		return nil, refs.ErrIdentity
	}
	r, err := s.settle(study, by, library.Head{RequestID: q.RequestID}, "scan", q.Paper, q, func(d *desk) (func(*refs.Tx) error, error) {
		found, err := d.search(q.Query)
		if err != nil {
			return nil, err
		}
		return d.keep(q, found)
	})
	return r.Outputs, err
}

// keep writes a mention for every guess that nobody was asked about. A mention that
// stands alone on the sentence is asked anew, so that a place has one answer.
func (d *desk) keep(q ScanRequest, found *Mentions) (func(*refs.Tx) error, error) {
	here := map[refs.Ref][]kept[Mention]{}
	for _, m := range d.mentions {
		_, a, places, err := d.mention(m)
		if err != nil {
			return nil, err
		}
		if len(places) == 1 && places[0].Figure == "" {
			ref := d.texts[d.head(a.Document)].ofSentence(places[0].Sentence)
			here[ref] = append(here[ref], m)
		}
	}
	type put struct {
		id   string
		base int
		is   Mention
	}
	puts, seen := []put{}, map[refs.Ref]bool{}
	for i, c := range append(slices.Clone(found.Candidates), found.Scope...) {
		if seen[c.Sentence] {
			continue
		}
		seen[c.Sentence] = true
		is := Mention{Schema: "ariadne.mention/v1", Sentence: c.Sentence, Span: Span{0, len([]rune(c.Text))}, TextSHA256: c.Sentence.SHA256, Candidates: q.Query.Results, Words: c.Words,
			Confidence: "low", State: Unresolved}
		if len(here[c.Sentence]) == 0 {
			puts = append(puts, put{q.Paper + "/" + mentionID(q.RequestID, i), 0, is})
		}
		for _, m := range here[c.Sentence] {
			if state, err := d.itself(m.Ref); err != nil {
				return nil, err
			} else if state == open && (m.Is.TextSHA256 != is.TextSHA256 || m.Is.Span != is.Span || !sameResults(m.Is.Candidates, is.Candidates)) {
				puts = append(puts, put{m.Ref.ID, m.Ref.Version, is})
			}
		}
	}
	return func(tx *refs.Tx) error {
		for _, p := range puts {
			if _, err := tx.Put("mention", p.id, p.base, p.is); err != nil {
				return err
			}
		}
		return nil
	}, nil
}

// sameResults compares two lists of candidates, whatever their order.
func sameResults(a, b []ResultLoc) bool {
	in := func(list []ResultLoc) func(ResultLoc) bool {
		return func(l ResultLoc) bool { return !slices.ContainsFunc(list, l.same) }
	}
	return !slices.ContainsFunc(a, in(b)) && !slices.ContainsFunc(b, in(a))
}

type AnswerRequest struct {
	library.Head
	Paper string `json:"paper"`
	// Sentence is the one that the researcher had before them. Without it the
	// answer is about the words that the mention was stored with.
	Sentence *refs.Ref `json:"sentence"`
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
	r, err := s.settle(study, by, q.Head, "mention", q.Paper, q, func(d *desk) (func(*refs.Tx) error, error) {
		m, rest, no := d.reply(q)
		return func(tx *refs.Tx) error {
			if err := follows(tx, "mention", d.id+"/"+q.ID, q.BaseVersion); err != nil {
				return err
			}
			if no != nil {
				return no
			}
			if _, err := tx.Put("mention", d.id+"/"+q.ID, q.BaseVersion, m); err != nil {
				return err
			}
			for i, x := range rest {
				if _, err := tx.Put("mention", d.id+"/"+mentionID(q.RequestID, i), 0, x); err != nil {
					return err
				}
			}
			return nil
		}, nil
	})
	if err != nil {
		return refs.Object{}, err
	}
	return r.Outputs[0], nil
}

func mentionID(request string, i int) string {
	return "m-" + fs.Hash([]byte(request + "/" + strconv.Itoa(i)))[:16]
}

// reply puts an answer on one sentence. If the sentence was divided since, the
// other parts stay open, each as a question of its own.
func (d *desk) reply(q AnswerRequest) (m Mention, rest []Mention, err error) {
	i := slices.IndexFunc(d.mentions, func(m kept[Mention]) bool { return m.Ref.ID == d.id+"/"+q.ID })
	if i < 0 {
		return m, nil, refs.ErrNotFound
	}
	tied, err := d.answer(q)
	if err != nil {
		return m, nil, err
	}
	was := d.mentions[i].Is
	if err = d.based(d.mentions[i].Ref); err != nil {
		return m, nil, err
	}
	document, _, _ := cutSentence(was.Sentence)
	if err = d.writable(document); err != nil {
		return m, nil, err
	}
	_, a, places, err := d.mention(d.mentions[i])
	if err != nil {
		return m, nil, err
	}
	if len(places) == 0 {
		return m, nil, refuse("sentence_deleted")
	}
	if q.Sentence == nil {
		q.Sentence = &was.Sentence
	}
	found, t := false, d.texts[d.head(a.Document)]
	for _, ref := range t.sentences(places) {
		x := was
		if x.Sentence, x.Span, x.TextSHA256 = ref, t.whole(ref.ID[len(t.ref.ID)+1:]).Span, ref.SHA256; ref.SHA256 != was.TextSHA256 {
			x.Words = []Word{} // they were found in other words
		}
		if ref.ID == q.Sentence.ID && ref.Study == q.Sentence.Study && ref.SHA256 == q.Sentence.SHA256 {
			x.State, x.Reason, x.Bound = q.State, q.Reason, tied
			m, found = x, true
			continue
		}
		x.State, x.Reason, x.Bound = Unresolved, "", nil
		rest = append(rest, x)
	}
	if !found {
		return m, nil, refuse("text_changed")
	}
	return m, rest, nil
}

// sentences names the sentences of some places, each one time.
func (t *text) sentences(places []Place) []refs.Ref {
	out := []refs.Ref{}
	for _, p := range places {
		if ref := t.ofSentence(p.Sentence); !slices.Contains(out, ref) {
			out = append(out, ref)
		}
	}
	return out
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

// Asked is a mention with its present state. Now names its sentence as it stands
// in the newest version, which an answer has to name again if it changed.
type Asked struct {
	Ref   refs.Ref   `json:"ref"`
	State string     `json:"state"`
	Now   []refs.Ref `json:"now"`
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
		document, _, _ := cutSentence(m.Is.Sentence)
		own, err := d.itself(m.Ref)
		if err != nil {
			return nil, err
		}
		if closed, err := d.closed(document); err != nil {
			return nil, err
		} else if closed = worse(own, closed); closed != open {
			if m.Ref.SHA256 = ""; one(state, "", Restricted) {
				out = append(out, Asked{m.Ref, Restricted, []refs.Ref{}, Mention{Schema: m.Is.Schema, State: Restricted, Reason: hidden(closed)}})
			}
			continue
		}
		now, a, places, err := d.mention(m)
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
		if now != m.Is.State && hides == open {
			m.Is.Bound, m.Is.Reason = nil, "" // decided on other words
		}
		m.Is.State = now
		out = append(out, Asked{m.Ref, now, d.texts[d.head(a.Document)].sentences(places), m.Is})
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
	document, id, _ := cutSentence(sentence)
	if state, err := d.closed(document); err != nil {
		return nil, err
	} else if state != open {
		return []string{Restricted}, nil
	}
	if _, err = d.disk().Resolve(sentence); err != nil {
		return nil, err
	}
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
		state, a, places, err := d.mention(m)
		if err != nil {
			return nil, err
		}
		hides, err := d.hides(m.Ref)
		if err != nil {
			return nil, err
		}
		if hides == open && state != Unresolved || a.Document.ID != document.ID {
			continue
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
		if c.document.ID != document.ID {
			continue
		}
		for _, a := range c.Assertions {
			if !here(a.places) {
				continue
			}
			if slices.ContainsFunc(a.places, func(p Place) bool { return p.Sentence == id && p.State == Pending }) {
				add("anchor_pending")
			}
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
