package coding

import (
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Roles of a label.
const (
	Complaint = "complaint" // the author of the text is displeased
	Behaviour = "behaviour"
	Topic     = "topic"
)

// Stances. A text can tell what somebody did without telling what the author
// thinks of it.
const (
	Positive     = "positive"
	Negative     = "negative"
	Neutral      = "neutral"
	NotExpressed = "not_expressed"
)

// Speakers of a labelled passage.
const (
	Author  = "author"
	Quoted  = "quoted"
	Unknown = "unknown"
)

// Forward is the behaviour of somebody who passes a text on without a word of
// their own.
const Forward = "forward"

// Undetermined is what a judgment says instead of labels. No label has this id.
const Undetermined = "undetermined"

type Label struct {
	ID             string `json:"id"`
	Role           string `json:"role"`
	StanceRequired string `json:"stance_required"` // empty when any will do
}

type Confusable struct {
	Label      string `json:"label"`
	Difference string `json:"difference"`
}

// Constraint relates labels of one item. Exclusive allows one of them at most,
// implies asks for all others beside the first, co_occur for all or none.
type Constraint struct {
	Kind   string   `json:"kind"`
	Labels []string `json:"labels"`
}

// Valid is where a definition may be applied. The end is not part of the time.
type Valid struct {
	From        *time.Time `json:"from"`
	To          *time.Time `json:"to"`
	AppVersions []string   `json:"app_versions"` // null for all
	Languages   []string   `json:"languages"`
}

// Evidence is a place in the text of an item, in code points.
type Evidence struct {
	Span  library.Span `json:"span"`
	Quote string       `json:"quote"`
}

// Case is an example that the researcher picked from a dataset.
type Case struct {
	Dataset refs.Ref `json:"dataset"`
	Item    string   `json:"item"`
	Evidence
	Role string `json:"role"` // support, counter or boundary
	Note string `json:"note"`
}

// Example is a case with the record and version that it shows.
type Example struct {
	Record  string `json:"record"`
	Version int    `json:"version"`
	Case
}

// Meaning is what the researcher writes about a set of labels.
type Meaning struct {
	Construct     *refs.Ref    `json:"construct"`
	Labels        []Label      `json:"labels"`
	Statement     string       `json:"statement"`
	Include       []string     `json:"include"`
	Exclude       []string     `json:"exclude"`
	Confusable    []Confusable `json:"confusable"`
	Constraints   []Constraint `json:"constraints"`
	Roles         bool         `json:"roles"` // whether each label also says who, about what and how
	Valid         Valid        `json:"valid"`
	LanguageNotes []string     `json:"language_notes"`
}

type Definition struct {
	Schema string `json:"schema"`
	Meaning
	Examples []Example `json:"examples"`
	Parent   *int      `json:"parent"` // the version that this one follows
}

type DefinitionRequest struct {
	library.Head
	Meaning
	Examples []Case `json:"examples"`
	// AcceptBurn confirms that check sets lose the items that are not
	// independent of the examples.
	AcceptBurn bool `json:"accept_burn"`
}

func (r *Reader) Definition(ref refs.Ref) (Definition, error) {
	return load[Definition](r, "definition", ref)
}

// SaveDefinition stores a new version. An example that is not independent of a
// check set costs that set its item, which needs a confirmation. What it says
// about the set is only that.
func (s *Store) SaveDefinition(study refs.Study, by refs.Actor, q DefinitionRequest) (refs.Object, error) {
	more := []refs.Lock{}
	if q.Construct != nil {
		more = append(more, refs.Models)
	}
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity // before anything is said about the content
	}
	if err := q.Meaning.check(); err != nil {
		return refs.Object{}, err
	}
	res, err := s.write(study, by, q.RequestID, "definition", q, func(r *Reader, tx *refs.Tx) error {
		if q.Construct != nil {
			if q.Construct.Kind != "construct" {
				return invalid("construct")
			}
			if _, err := r.Resolve(*q.Construct); err != nil {
				return err
			}
		}
		d := Definition{Schema: "ariadne.definition/v1", Meaning: q.Meaning, Examples: []Example{}}
		if q.BaseVersion > 0 {
			d.Parent = &q.BaseVersion
		}
		before, shown := &used{}, &used{}
		if len(q.Examples) > 0 {
			var err error
			if before, err = r.used(""); err != nil {
				return err
			}
		}
		for _, c := range q.Examples {
			f, x, err := r.example(c)
			if err != nil {
				return err
			}
			d.Examples = append(d.Examples, Example{x.Record, x.Version, c})
			shown.add(f, x, origin{})
		}
		o, err := tx.Put("definition", name(q.Head, "definition"), q.BaseVersion, d)
		if err != nil {
			return err
		}
		return r.burn(tx, before, shown.origins, o.Ref, q.AcceptBurn)
	}, more...)
	if err != nil {
		return refs.Object{}, err
	}
	return res.Outputs[0], nil
}

func (r *Reader) example(c Case) (*Frame, *Item, error) {
	if !one(c.Role, "support", "counter", "boundary") {
		return nil, nil, invalid("examples.role")
	}
	f, err := r.Frame(c.Dataset)
	if err != nil {
		return nil, nil, err
	}
	x, err := f.Item(c.Item)
	if err != nil {
		return nil, nil, err
	}
	if why := x.judgeable(); why != "" {
		return nil, nil, refuse(why)
	}
	return f, x, c.Evidence.check(x.Text)
}

// check compares a quote with the text at its place.
func (e Evidence) check(text string) error {
	runes := []rune(text)
	if e.Span[0] < 0 || e.Span[0] >= e.Span[1] || e.Span[1] > len(runes) || string(runes[e.Span[0]:e.Span[1]]) != e.Quote || blank(e.Quote) {
		return refuse("quote_mismatch")
	}
	return nil
}

func (m *Meaning) check() error {
	if blank(m.Statement) {
		return invalid("statement")
	}
	ids := []string{}
	for _, l := range m.Labels {
		if blank(l.ID) || l.ID == Undetermined || !one(l.Role, Complaint, Behaviour, Topic) {
			return invalid("labels")
		}
		if l.StanceRequired != "" && !one(l.StanceRequired, Positive, Negative, Neutral, NotExpressed) {
			return invalid("labels.stance_required")
		}
		if l.Role == Complaint && one(l.StanceRequired, "", NotExpressed) {
			return invalid("labels.stance_required") // what somebody did is no complaint
		}
		if l.StanceRequired != "" && !m.Roles {
			return invalid("roles") // nothing would say what the stance is
		}
		ids = append(ids, l.ID)
	}
	if len(ids) == 0 || twice(ids) {
		return invalid("labels")
	}
	known := map[string]bool{}
	for _, l := range ids {
		known[l] = true
	}
	for _, c := range m.Constraints {
		strange := func(l string) bool { return !known[l] }
		if !one(c.Kind, "exclusive", "implies", "co_occur") || len(c.Labels) < 2 || twice(c.Labels) || slices.ContainsFunc(c.Labels, strange) {
			return invalid("constraints")
		}
	}
	if steps, clash := m.clash(); steps > longest {
		return refuse("constraints_too_many")
	} else if clash {
		return invalid("constraints") // some label could never be given
	}
	for _, c := range m.Confusable {
		if blank(c.Label) || blank(c.Difference) {
			return invalid("confusable")
		}
	}
	v := m.Valid
	if v.From != nil && v.To != nil && !v.From.Before(*v.To) || v.AppVersions != nil && len(v.AppVersions) == 0 || v.Languages != nil && len(v.Languages) == 0 ||
		slices.ContainsFunc(append(slices.Clone(v.AppVersions), v.Languages...), blank) {
		return invalid("valid")
	}
	for _, list := range []*[]string{&m.Include, &m.Exclude, &m.LanguageNotes} {
		if *list == nil {
			*list = []string{}
		}
	}
	if m.Confusable == nil {
		m.Confusable = []Confusable{}
	}
	if m.Constraints == nil {
		m.Constraints = []Constraint{}
	}
	return nil
}

// longest is how many steps the search below may take, which is well under a
// second. Nobody writes down constraints that need as many.
const longest = 2_000_000

// clash says whether a label brings two others that exclude each other. From
// each label that excludes others it goes back to all that bring it. What is
// reached from two of them brings both. So a label is met once for each such
// constraint that it leads to, in whichever order the labels are written down.
func (m *Meaning) clash() (steps int, found bool) {
	asks := map[string][]int{} // the constraints by which others bring a label
	for i, c := range m.Constraints {
		switch c.Kind {
		case "implies":
			for _, l := range c.Labels[1:] {
				asks[l] = append(asks[l], i)
			}
		case "co_occur":
			for _, l := range c.Labels {
				asks[l] = append(asks[l], i)
			}
		}
	}
	over := func() bool { steps++; return steps > longest }
	for _, c := range m.Constraints {
		if c.Kind != "exclusive" {
			continue
		}
		leads, done, list := map[string]string{}, map[int]string{}, slices.Clone(c.Labels)
		for _, l := range c.Labels {
			leads[l] = l
		}
		for i := 0; i < len(list); i++ {
			to := leads[list[i]]
			for _, k := range asks[list[i]] {
				if over() {
					return steps, false
				}
				if was, ok := done[k]; ok {
					if was != to {
						return steps, true
					}
					continue
				}
				done[k] = to
				from := m.Constraints[k].Labels
				if m.Constraints[k].Kind == "implies" {
					from = from[:1]
				}
				for _, l := range from {
					if over() {
						return steps, false
					}
					if was, ok := leads[l]; !ok {
						leads[l], list = to, append(list, l)
					} else if was != to {
						return steps, true
					}
				}
			}
		}
	}
	return steps, false
}

func (c Constraint) String() string { return c.Kind + ":" + strings.Join(c.Labels, ",") }

// Broken finds the constraints that a set of labels violates.
func (m *Meaning) Broken(labels []string) []Constraint {
	out, has := []Constraint{}, map[string]bool{}
	for _, l := range labels {
		has[l] = true
	}
	for _, c := range m.Constraints {
		n := 0
		for _, l := range c.Labels {
			if has[l] {
				n++
			}
		}
		if c.Kind == "exclusive" && n > 1 || c.Kind == "co_occur" && n > 0 && n < len(c.Labels) ||
			c.Kind == "implies" && has[c.Labels[0]] && n < len(c.Labels) {
			out = append(out, c)
		}
	}
	return out
}

// Roles say who speaks in a labelled passage, who reports it, about what, what
// is done and with which stance.
type Roles struct {
	Speaker   string `json:"speaker"`
	Reporter  string `json:"reporter"`
	Target    string `json:"target"`
	Behaviour string `json:"behaviour"`
	Stance    string `json:"stance"`
}

// LabelClaim gives one label to an item, whoever claims it. Count is how often
// the text mentions it, which never makes more than one item of it.
type LabelClaim struct {
	Label string     `json:"label"`
	Count int        `json:"count"`
	Spans []Evidence `json:"spans"`
	Roles *Roles     `json:"roles"`
}

// Validity says in what respects an item lies outside of what a definition was
// made for, and in which this cannot be told.
type Validity struct {
	Outside []string `json:"outside"`
	Unknown []string `json:"unknown"`
}

func (d *Definition) Validity(x *Item) Validity {
	out := Validity{[]string{}, []string{}}
	add := func(what string, limited, known, inside bool) {
		if limited && !known {
			out.Unknown = append(out.Unknown, what)
		} else if limited && !inside {
			out.Outside = append(out.Outside, what)
		}
	}
	v := d.Valid
	add("time", v.From != nil || v.To != nil, x.EventAt != nil,
		x.EventAt != nil && (v.From == nil || !x.EventAt.Before(*v.From)) && (v.To == nil || x.EventAt.Before(*v.To)))
	add("app_version", v.AppVersions != nil, x.AppVersion != "", slices.Contains(v.AppVersions, x.AppVersion))
	add("language", v.Languages != nil, x.Language != "", slices.ContainsFunc(v.Languages, func(l string) bool {
		have, want := strings.ToLower(x.Language), strings.ToLower(l)
		return have == want || strings.HasPrefix(have, want+"-") // zh covers zh-tw
	}))
	return out
}

// Judgeable says why an item cannot be judged by a definition, if so.
func (d *Definition) Judgeable(x *Item) []string {
	if why := x.judgeable(); why != "" {
		return []string{why}
	}
	out := []string{}
	for _, what := range d.Validity(x).Outside {
		out = append(out, "out_of_validity:"+what)
	}
	return out
}

// ValidateLabels is the one check of labels, whether they come from the
// researcher, an assistant, a rule or a script. No labels at all are valid and
// say that none applies.
func ValidateLabels(d *Definition, x *Item, claims []LabelClaim) error {
	reasons := d.Judgeable(x)
	if len(reasons) > 0 {
		return refuse(reasons...)
	}
	labels := []string{}
	for _, c := range claims {
		i := slices.IndexFunc(d.Labels, func(l Label) bool { return l.ID == c.Label })
		if i < 0 {
			reasons = append(reasons, "unknown_label:"+c.Label)
			continue
		}
		if slices.Contains(labels, c.Label) {
			reasons = append(reasons, "label_twice:"+c.Label)
		}
		labels = append(labels, c.Label)
		for _, why := range d.claimed(d.Labels[i], c, x.Text) {
			reasons = append(reasons, why+":"+c.Label)
		}
	}
	for _, c := range d.Broken(labels) {
		reasons = append(reasons, c.String())
	}
	if len(reasons) > 0 {
		return refuse(reasons...)
	}
	return nil
}

// most is how often a text can mention a label, by far.
const most = 1_000_000

// claimed checks one label by itself.
func (d *Definition) claimed(l Label, c LabelClaim, text string) []string {
	out := []string{}
	if c.Count < 1 || c.Count > most {
		out = append(out, "count")
	}
	if len(c.Spans) == 0 {
		out = append(out, "evidence_missing")
	}
	if slices.ContainsFunc(c.Spans, func(e Evidence) bool { return e.check(text) != nil }) {
		out = append(out, "quote_mismatch")
	}
	if !d.Roles {
		if c.Roles != nil {
			out = append(out, "roles")
		}
		return out
	}
	r := c.Roles
	if r == nil || !r.complete() {
		return append(out, "roles")
	}
	if r.Behaviour == Forward && (r.Speaker == Author || r.Stance != NotExpressed) {
		out = append(out, "forwarded") // the words are of somebody else
	}
	if l.StanceRequired != "" && r.Stance != l.StanceRequired {
		out = append(out, "stance")
	}
	if l.Role == Complaint && r.Speaker != Author {
		out = append(out, "not_the_author") // to quote a complaint is not to complain
	}
	return out
}

func (r *Roles) complete() bool {
	if blank(r.Reporter) || blank(r.Behaviour) || !one(r.Stance, Positive, Negative, Neutral, NotExpressed) {
		return false
	}
	if r.Behaviour == Forward {
		return one(r.Speaker, "", Author, Quoted, Unknown)
	}
	return one(r.Speaker, Author, Quoted, Unknown) && !blank(r.Target)
}
