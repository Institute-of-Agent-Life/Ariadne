package coding

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Answer is yes, no or undetermined, with what it rests on.
type Answer struct {
	Value string `json:"value"`
	Basis string `json:"basis"`
}

// Answers are the questions that are asked about texts that may be the same.
// The first and the third can make them one, all others cannot.
type Answers struct {
	DuplicateCapture Answer `json:"duplicate_capture"`
	SameAccount      Answer `json:"same_account"`
	SameEvent        Answer `json:"same_event"`
	SamePhenomenon   Answer `json:"same_phenomenon"`
	OriginalSpeaker  Answer `json:"original_speaker"`
	TextSource       Answer `json:"text_source"`
}

func (a *Answers) joins() bool {
	return a.DuplicateCapture.Value == "yes" || a.SameEvent.Value == "yes"
}

type identityJudgment struct {
	Items          []rawdata.Quote `json:"items"`
	Answers        Answers         `json:"answers"`
	DecisionReason string          `json:"decision_reason"`
}

// IdentityJudgment answers the questions about versions of records.
type IdentityJudgment struct {
	Schema string `json:"schema"`
	identityJudgment
	Supersedes *int `json:"supersedes"` // the version before
}

type IdentityJudgmentRequest struct {
	library.Head
	identityJudgment
}

// JudgeIdentity stores the answers about some texts, or a new version of them.
func (s *Store) JudgeIdentity(study refs.Study, by refs.Actor, q IdentityJudgmentRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity // before anything is said about a text
	}
	if err := q.check(); err != nil {
		return refs.Object{}, err
	}
	// Versions of records never change, so this needs no lock of its own.
	err := s.Raw.Read(study, func(r *rawdata.Reader) error {
		for _, i := range q.Items {
			e, err := r.Excerpt(i.Record, i.Span, i.Shown)
			if err != nil {
				return err
			}
			if e.Quote != i || blank(i.Quote) {
				return refuse("quote_mismatch")
			}
		}
		return nil
	})
	if err != nil {
		return refs.Object{}, err
	}
	res, err := s.write(study, by, q.RequestID, "identity_judgment", q, func(r *Reader, tx *refs.Tx) error {
		x := IdentityJudgment{Schema: "ariadne.identity-judgment/v1", identityJudgment: q.identityJudgment}
		if q.BaseVersion > 0 {
			x.Supersedes = &q.BaseVersion
		}
		o, err := tx.Put("identity_judgment", name(q.Head, "pair"), q.BaseVersion, x)
		if err != nil || q.BaseVersion == 0 {
			return err
		}
		if o, err = r.Version("identity_judgment", o.Ref.ID, q.BaseVersion); err != nil {
			return err
		}
		old, err := refs.Read[IdentityJudgment](o)
		if err != nil {
			return err
		}
		if !slices.Equal(old.about(), q.about()) {
			return invalid("items") // other comments need a judgment of their own
		}
		return nil
	})
	if err != nil {
		return refs.Object{}, err
	}
	return res.Outputs[0], nil
}

// about lists the versions of records that a judgment compares, in some order.
func (j *identityJudgment) about() []refs.Ref {
	out := []refs.Ref{}
	for _, i := range j.Items {
		out = append(out, i.Record)
	}
	slices.SortFunc(out, func(a, b refs.Ref) int { return cmp.Or(strings.Compare(a.ID, b.ID), a.Version-b.Version) })
	return out
}

func (q *IdentityJudgmentRequest) check() error {
	if about := q.about(); len(about) < 2 || twice(about) {
		return invalid("items")
	}
	a := q.Answers
	for _, x := range []Answer{a.DuplicateCapture, a.SameAccount, a.SameEvent, a.SamePhenomenon, a.OriginalSpeaker, a.TextSource} {
		if !one(x.Value, "yes", "no", Undetermined) || blank(x.Basis) {
			return invalid("answers")
		}
	}
	if blank(q.DecisionReason) {
		return invalid("decision_reason")
	}
	return nil
}

// Decisions about the items of a group.
const (
	Merge   = "merge" // they are one
	Keep    = "keep"
	Exclude = "exclude" // none of them counts for now
)

type IdentityGroup struct {
	Members        []string   `json:"members"`
	Decision       string     `json:"decision"`
	Representative *string    `json:"representative"`
	Judgments      []refs.Ref `json:"judgments"`
}

// Identity says which items of a dataset are one. All others stand for
// themselves.
type Identity struct {
	Schema  string          `json:"schema"`
	Dataset refs.Ref        `json:"dataset"`
	Groups  []IdentityGroup `json:"groups"`
}

func (r *Reader) Identity(ref refs.Ref) (Identity, error) {
	return load[Identity](r, "identity", ref)
}

type IdentityRequest struct {
	library.Head
	Dataset refs.Ref        `json:"dataset"`
	Groups  []IdentityGroup `json:"groups"`
}

func (s *Store) SaveIdentity(study refs.Study, by refs.Actor, q IdentityRequest) (refs.Object, error) {
	res, err := s.write(study, by, q.RequestID, "identity", q, func(r *Reader, tx *refs.Tx) error {
		f, err := r.Frame(q.Dataset)
		if err != nil {
			return err
		}
		id, all := name(q.Head, "identity"), []string{}
		if q.BaseVersion > 0 {
			o, err := r.Latest("identity", id)
			if err != nil {
				return err
			}
			old, err := refs.Read[Identity](o)
			if err != nil {
				return err
			}
			if old.Dataset != q.Dataset {
				return invalid("dataset")
			}
		}
		groups := append([]IdentityGroup{}, q.Groups...) // the request stays as it came
		for i := range groups {
			g := &groups[i]
			if g.Judgments == nil {
				g.Judgments = []refs.Ref{}
			}
			if err := r.sameItems(f, g); err != nil {
				return err
			}
			all = append(all, g.Members...)
		}
		if twice(all) {
			return invalid("groups.members")
		}
		_, err = tx.Put("identity", id, q.BaseVersion, Identity{"ariadne.identity/v1", q.Dataset, groups})
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return res.Outputs[0], nil
}

// sameItems checks a group. Its judgments are about its items only, in the
// versions that the dataset has, and those that say that items are one have to
// connect all that are merged.
func (r *Reader) sameItems(f *Frame, g *IdentityGroup) error {
	if len(g.Members) == 0 || slices.ContainsFunc(g.Members, func(i string) bool { return f.at[i] == nil }) {
		return invalid("groups.members")
	}
	if !one(g.Decision, Merge, Keep, Exclude) {
		return invalid("groups.decision")
	}
	if g.Decision == Merge != (g.Representative != nil) || g.Representative != nil && !slices.Contains(g.Members, *g.Representative) {
		return invalid("groups.representative")
	}
	if g.Representative != nil && f.at[*g.Representative].judgeable() != "" {
		return refuse(f.at[*g.Representative].judgeable()) // nothing would be left of the group
	}
	if g.Decision == Merge && len(g.Members) < 2 {
		return invalid("groups.members")
	}
	type version struct {
		record string
		n      int
	}
	in, links, shared := map[version]int{}, &groups{node: map[string]int{}}, false
	for _, item := range g.Members {
		x := f.at[item]
		in[version{x.Record, x.Version}] = links.add(x.Record + "\x00" + strconv.Itoa(x.Version))
	}
	told := map[version]bool{}
	for _, ref := range g.Judgments {
		j, err := load[IdentityJudgment](r, "identity_judgment", ref)
		if err != nil {
			return err
		}
		if last, err := r.Latest("identity_judgment", ref.ID); err != nil {
			return err
		} else if last.Ref != ref {
			return refuse("judgment_outdated")
		}
		shared = shared || !j.Answers.joins() && j.Answers.SameAccount.Value == "yes"
		first := -1
		for _, i := range j.Items {
			t, err := load[rawdata.Text](r, "record", i.Record)
			if err != nil {
				return err
			}
			v := version{t.Record, t.Version}
			n, ok := in[v]
			if !ok {
				return refuse("judgment_outside_group")
			}
			if !j.Answers.joins() {
				continue
			}
			if told[v] = true; first < 0 {
				first = n
			}
			links.join(first, n)
		}
	}
	if g.Decision != Merge {
		return nil
	}
	apart, all := map[int]bool{}, true
	for v, n := range in {
		apart[links.root(n)], all = true, all && told[v]
	}
	if all && len(apart) == 1 {
		return nil
	}
	if shared {
		return refuse("shared_account_only") // two comments of one person are two
	}
	return refuse("not_connected")
}

// Statuses of a unit beside those of an item.
const (
	NotCovered = "not_covered" // nobody and no rule has said anything about it
	Excluded   = "excluded"
)

// Unit is what counts once: an item, or the representative of merged ones.
type Unit struct {
	Item    string   `json:"item"`
	Members []string `json:"members"`
	Status  string   `json:"status"`
	Labels  Labels   `json:"labels"`
	Reason  string   `json:"reason"` // why it is excluded
	// Conflict says that the merged items are not labelled alike, so nobody
	// knows what the unit is until the researcher resolves it.
	Conflict bool `json:"label_conflict"`
	// Resolved is the number of the resolution in force, or 0.
	Resolved int `json:"resolution_seq"`
	// Group is the number of the group from 0, or -1.
	Group       int     `json:"group"`
	StateSHA256 string  `json:"members_state_sha256"`
	States      []State `json:"states"`
}

// Resolution is the word of the researcher about a merged unit. It holds as
// long as no member, the definition and the identity do not change.
type Resolution struct {
	Identity    refs.Ref `json:"identity"`
	Group       int      `json:"group"`
	Definition  refs.Ref `json:"definition"`
	StateSHA256 string   `json:"members_state_sha256"`
	Claims      Labels   `json:"claims"`
	Reason      string   `json:"reason"`
}

// Units lists what counts in a dataset under a definition. Without an identity
// every item stands for itself.
func (r *Reader) Units(dataset refs.Ref, identity *refs.Ref, definition refs.Ref) ([]Unit, error) {
	p, err := r.place(dataset, nil)
	if err != nil {
		return nil, err
	}
	d, err := r.Definition(definition)
	if err != nil {
		return nil, err
	}
	var same Identity
	if identity != nil {
		if same, err = load[Identity](r, "identity", *identity); err != nil {
			return nil, err
		}
		if same.Dataset != dataset {
			return nil, invalid("identity")
		}
	}
	in := map[string]int{}
	for i, g := range same.Groups {
		if g.Decision != Keep {
			for _, item := range g.Members {
				in[item] = i
			}
		}
	}
	out := []Unit{}
	for _, x := range p.frame.Items {
		u := Unit{Item: x.ID, Members: []string{x.ID}, Group: -1}
		i, grouped := in[x.ID]
		if grouped {
			u.Group = i
		}
		why := d.Judgeable(x)
		switch {
		case grouped && same.Groups[i].Decision == Exclude:
			u.Status, u.Reason = Excluded, Exclude
		case grouped && *same.Groups[i].Representative != x.ID:
			u.Status, u.Reason = Excluded, Merge
		case len(why) > 0:
			u.Status, u.Reason = Excluded, why[0]
		case grouped:
			u.Members = same.Groups[i].Members
			fallthrough
		default:
			u.states(p.log, definition)
			if u.Conflict {
				u.resolve(p.log, *identity, definition)
			}
		}
		out = append(out, u)
	}
	return out, nil
}

// states takes the state of the representative if no member says otherwise.
func (u *Unit) states(l *Log, definition refs.Ref) {
	u.StateSHA256, u.States = l.merged(definition, u.Members)
	status := func(x State) string {
		switch x.Status {
		case "":
			return NotCovered
		case Returned:
			return Undetermined
		}
		return x.Status
	}
	at := l.now(u.Item, definition)
	u.Status, u.Labels = status(at), at.Labels
	for _, x := range u.States {
		if s := status(x); s != NotCovered && (s != u.Status || !slices.Equal(x.Labels.IDs(), at.Labels.IDs())) {
			u.Conflict = true
		}
	}
	if u.Conflict {
		u.Status, u.Labels = Undetermined, nil
	}
}

func (l *Log) merged(definition refs.Ref, members []string) (string, []State) {
	out := []State{}
	for _, item := range members {
		out = append(out, l.now(item, definition))
	}
	return fs.Hash(body(out)), out
}

// resolve finds the last resolution that is about just these states, whose
// digest covers the items and the definition too.
func (u *Unit) resolve(l *Log, identity, definition refs.Ref) (last *Resolution) {
	for _, i := range l.about[Key{u.Item, definition}] {
		var x Resolution
		if e := l.Events[i]; e.Type == ResolvedEvent && fs.Decode(e.Body, &x) == nil &&
			x.Identity == identity && x.StateSHA256 == u.StateSHA256 {
			last, u.Resolved = &x, e.Seq
			u.Status, u.Labels, u.Conflict = Labelled, x.Claims, false
			if x.Claims == nil {
				u.Status = Undetermined
			}
		}
	}
	return last
}

// ResolveRequest follows the resolution in force, whose number is Prev, or 0.
type ResolveRequest struct {
	RequestID string `json:"request_id"`
	Prev      int    `json:"prev"`
	Resolution
}

// Resolved refuses a resolution that did not know of the one in force.
type Resolved struct {
	Seq    int         `json:"seq"`
	Latest *Resolution `json:"latest"`
}

func (*Resolved) Error() string        { return "这一组已有更新的处置" }
func (*Resolved) Is(target error) bool { return target == refs.ErrConflict }

// ResolveGroup says what a merged unit is although its members differ.
func (s *Store) ResolveGroup(study refs.Study, by refs.Actor, q ResolveRequest) error {
	var dataset refs.Ref
	_, err := s.write(study, by, q.RequestID, "coding_resolve_group", q, func(r *Reader, tx *refs.Tx) error {
		x, err := load[Identity](r, "identity", q.Identity)
		if err != nil {
			return err
		}
		dataset = x.Dataset
		if q.Group < 0 || q.Group >= len(x.Groups) || x.Groups[q.Group].Decision != Merge {
			return invalid("group")
		}
		g := x.Groups[q.Group]
		d, err := r.Definition(q.Definition)
		if err != nil {
			return err
		}
		p, err := r.place(x.Dataset, nil)
		if err != nil {
			return err
		}
		u := Unit{Item: *g.Representative, Members: g.Members}
		if u.states(p.log, q.Definition); u.StateSHA256 != q.StateSHA256 {
			return &Stale{u.States}
		}
		if !u.Conflict {
			return refuse("no_conflict")
		}
		if blank(q.Reason) {
			return refuse("reason_missing")
		}
		if last := u.resolve(p.log, q.Identity, q.Definition); u.Resolved != q.Prev {
			return &Resolved{u.Resolved, last}
		}
		if err = ValidateLabels(&d, p.frame.at[u.Item], q.Claims); err != nil {
			return err
		}
		return r.append(tx, x.Dataset, nil, Act{Item: u.Item, Type: ResolvedEvent, Prev: q.Prev, Body: body(q.Resolution)})
	})
	return s.telling(study, by, dataset, err)
}

// Count is how often a label was given. However often a text mentions it, it is
// one of Items.
type Count struct {
	Label    string `json:"label"`
	Items    int    `json:"items"`
	Mentions int    `json:"mentions"`
}

// Tally counts units. Undetermined ones are in the denominator, and as long as
// some are not covered there is nothing to divide.
type Tally struct {
	Denominator  int      `json:"denominator"`
	Counts       []Count  `json:"counts"`
	None         int      `json:"none"` // that no label applies to
	Undetermined []string `json:"undetermined"`
	NotCovered   []string `json:"not_covered"`
	Excluded     []Unit   `json:"excluded"`
}

func (d *Definition) Tally(units []Unit) Tally {
	out := Tally{Counts: []Count{}, Undetermined: []string{}, NotCovered: []string{}, Excluded: []Unit{}}
	at := map[string]int{}
	for i, l := range d.Labels {
		out.Counts, at[l.ID] = append(out.Counts, Count{Label: l.ID}), i
	}
	for _, u := range units {
		if u.Status == Excluded {
			out.Excluded = append(out.Excluded, u)
			continue
		}
		out.Denominator++
		switch {
		case u.Status == NotCovered:
			out.NotCovered = append(out.NotCovered, u.Item)
		case u.Status == Undetermined:
			out.Undetermined = append(out.Undetermined, u.Item)
		case len(u.Labels) == 0:
			out.None++
		}
		for _, c := range u.Labels {
			if i, ok := at[c.Label]; ok {
				out.Counts[i].Items++
				out.Counts[i].Mentions += min(c.Count, most)
			}
		}
	}
	return out
}

// Constraint kinds, about one label of one or two items.
const (
	Fixed     = "fixed"
	Equal     = "equal"
	Exclusive = "exclusive"
)

// Bond is a decision of the researcher about undetermined items that a bound may
// use. Prev are the states of the items that it was made on.
type Bond struct {
	Kind       string         `json:"kind"`
	Definition refs.Ref       `json:"definition"`
	Label      string         `json:"label"`
	Items      []string       `json:"items"`
	Prev       []int          `json:"prev"`
	Value      *bool          `json:"value"` // of a fixed one
	Reason     string         `json:"reason"`
	Evidence   []BondEvidence `json:"evidence"`
}

type BondEvidence struct {
	Item string `json:"item"`
	Evidence
}

type BondRequest struct {
	RequestID string   `json:"request_id"`
	Dataset   refs.Ref `json:"dataset"`
	Bond
}

// Constrain stores a constraint. Each item needs its own words for it, since one
// account can say one thing today and another tomorrow.
func (s *Store) Constrain(study refs.Study, by refs.Actor, q BondRequest) error {
	_, err := s.write(study, by, q.RequestID, "coding_constraint", q, func(r *Reader, tx *refs.Tx) error {
		p, err := r.place(q.Dataset, nil)
		if err != nil {
			return err
		}
		d, err := r.Definition(q.Definition)
		if err != nil {
			return err
		}
		n := 2
		if q.Kind == Fixed {
			n = 1
		}
		if !one(q.Kind, Fixed, Equal, Exclusive) || len(q.Items) != n || twice(q.Items) || len(q.Prev) != n || (q.Value != nil) != (q.Kind == Fixed) {
			return invalid("items")
		}
		if !slices.ContainsFunc(d.Labels, func(l Label) bool { return l.ID == q.Label }) {
			return invalid("label")
		}
		prev, told := map[string]int{}, map[string]bool{}
		for i, item := range q.Items {
			x, err := p.item(item)
			if err != nil {
				return err
			}
			if why := d.Judgeable(x); len(why) > 0 {
				return refuse(why...)
			}
			prev[item] = q.Prev[i]
		}
		if err = p.current(q.Definition, prev, q.Items); err != nil {
			return err
		}
		if blank(q.Reason) {
			return refuse("reason_missing")
		}
		for _, e := range q.Evidence {
			x := p.frame.at[e.Item]
			if !slices.Contains(q.Items, e.Item) {
				return invalid("evidence")
			}
			if err := e.check(x.Text); err != nil {
				return err
			}
			told[e.Item] = true
		}
		if len(told) < n {
			if shared, err := r.sharedOnly(p.frame, q.Items); err != nil {
				return err
			} else if shared {
				return refuse("shared_account_only")
			}
			return refuse("evidence_missing")
		}
		return r.append(tx, q.Dataset, nil, Act{Item: q.Items[0], Type: ConstraintEvent, Body: body(q.Bond)})
	})
	return s.telling(study, by, q.Dataset, err)
}

// sharedOnly says whether all that is known to connect some items is that one
// account wrote them.
func (r *Reader) sharedOnly(f *Frame, items []string) (bool, error) {
	ids, err := r.IDs("identity_judgment")
	if err != nil {
		return false, err
	}
	shared := false
	for _, id := range ids {
		o, err := r.Latest("identity_judgment", id)
		if err != nil {
			return false, err
		}
		j, err := refs.Read[IdentityJudgment](o)
		if err != nil {
			return false, err
		}
		about := map[string]bool{}
		for _, i := range j.Items {
			t, err := load[rawdata.Text](r, "record", i.Record)
			if err != nil {
				return false, err
			}
			about[t.Record] = true
		}
		if slices.ContainsFunc(items, func(i string) bool { return !about[f.at[i].Record] }) {
			continue
		}
		if j.Answers.joins() {
			return false, nil
		}
		shared = shared || j.Answers.SameAccount.Value == "yes"
	}
	return shared, nil
}
