package ruleset

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Accept is what the researcher takes over: the ruleset for all that it is for, or
// single items while it stays a draft. A record stands for all its captures, which
// has to be said.
type Accept struct {
	Rule        bool
	Items       []string
	Records     []string
	AllCaptures bool
}

type accepted struct {
	Items       []string `json:"items,omitzero"`
	Records     []string `json:"records,omitzero"`
	AllCaptures bool     `json:"all_captures,omitempty"`
}

func (a Accept) MarshalJSON() ([]byte, error) {
	if a.Rule {
		return json.Marshal(byRule)
	}
	return json.Marshal(accepted{a.Items, a.Records, a.AllCaptures})
}

func (a *Accept) UnmarshalJSON(b []byte) error {
	if string(b) == `"`+byRule+`"` {
		*a = Accept{Rule: true}
		return nil
	}
	var x accepted
	if fs.Decode(b, &x) != nil {
		return refs.ErrInvalid
	}
	*a = Accept{Items: x.Items, Records: x.Records, AllCaptures: x.AllCaptures}
	return nil
}

func (a *Accept) check() error {
	items, records := len(a.Items) > 0, len(a.Records) > 0
	if a.Rule && (items || records || a.AllCaptures) || !a.Rule && items == records || records != a.AllCaptures || twice(a.Items) || twice(a.Records) {
		return invalid("accept")
	}
	return nil
}

// Question is what somebody wants to know about a ruleset before anything is
// written.
type Question struct {
	Ruleset   refs.Ref  `json:"ruleset"`
	Dataset   refs.Ref  `json:"dataset"`
	Scope     Scope     `json:"scope"`
	Templates *refs.Ref `json:"templates"`
	Mapping   *Mapping  `json:"mapping"`
	Jobs      []string  `json:"jobs"` // that ran the scripts of the ruleset
	Accept    Accept    `json:"accept"`
}

func (q *Question) beside() []refs.Study { return []refs.Study{q.Ruleset.Study} }

// Old is what an item is before a rule changes it.
type Old struct {
	Seq      int           `json:"seq"`
	Status   string        `json:"status"`
	Labels   coding.Labels `json:"labels"`
	Rule     *refs.Ref     `json:"rule"`
	Reason   string        `json:"original_reason"`
	LockedBy *coding.Lock  `json:"locked_by"`
}

func before(x *coding.State) *Old {
	if x == nil {
		return nil
	}
	return &Old{x.Seq, x.Status, x.Labels, x.Rule, x.Reason, x.Locked}
}

// Hit is an item that gets labels.
type Hit struct {
	Item  string        `json:"item"`
	Old   *Old          `json:"old"`
	New   coding.Labels `json:"new"`
	Rules []refs.Ref    `json:"rules"`
}

// Contested is an item that a rule has an answer for and does not label. With says
// why: rules that contradict each other, or the word of the researcher, which can
// be the same as that of the rule.
type Contested struct {
	Item    string        `json:"item"`
	With    string        `json:"with"`
	Old     *Old          `json:"old"`
	New     coding.Labels `json:"new"`
	Reasons []string      `json:"reasons"`
	Rules   []refs.Ref    `json:"rules"`
	// OtherEvidence says that both mean the same and rest on other places of the text.
	OtherEvidence bool `json:"other_evidence"`
}

// Kept is an item that the researcher took out of a rule.
type Kept struct {
	Item    string `json:"item"`
	Keep    string `json:"keep"`
	Reason  string `json:"reason"`
	Recheck string `json:"recheck"`
	Old     *Old   `json:"old"`
}

// Near is an item that no rule hits, and that misses some by a single condition.
type Near struct {
	Item  string   `json:"item"`
	Sim   float64  `json:"sim"` // to the hit that is most like it
	Rules []Missed `json:"rules"`
}

// Missed is a rule with the condition that failed.
type Missed struct {
	Rule   refs.Ref `json:"rule"`
	Failed Expr     `json:"failed_clause"`
	Place  int      `json:"place"` // of the condition in the rule
}

// NearMisses has the first items of them. When there is too much to compare it has
// none and says so, and Total is right all the same.
type NearMisses struct {
	Total      int    `json:"total"`
	NotRanked  bool   `json:"not_ranked"`
	Candidates []Near `json:"list"`
}

const (
	mostNear     = 50
	mostCompared = 20_000_000 // characters, which takes some seconds
)

// Answer is what one way to decide says about an item.
type Answer struct {
	Destination string        `json:"destination"`
	Labels      coding.Labels `json:"labels"`
}

// Difference is an item for which a script and the condition of its rule come to
// different things. The script decides.
type Difference struct {
	Item      string `json:"item"`
	Condition Answer `json:"condition"`
	Script    Answer `json:"script"`
}

// Whole lists the items of a record that is taken over with all its captures.
type Whole struct {
	Record string   `json:"record"`
	Items  []string `json:"items"`
}

// InForce is an approval that there is already.
type InForce struct {
	Seq   int   `json:"seq"`
	Scope Scope `json:"scope"`
}

// Preview is what a ruleset would do to a dataset. The digest is that of all of
// it, so whoever confirms it confirms what was shown.
type Preview struct {
	Schema     string     `json:"schema"`
	Ruleset    refs.Ref   `json:"ruleset"`
	Rules      []refs.Ref `json:"rules"`
	Dataset    refs.Ref   `json:"dataset"`
	Definition refs.Ref   `json:"definition"` // of the labels below
	Scope      Scope      `json:"scope"`
	// InForce are the approvals that one of the whole ruleset would be added to. All
	// that is said below is what they come to together with it.
	InForce      []InForce      `json:"in_force"`
	Templates    *refs.Ref      `json:"templates"`
	Mapping      *Mapping       `json:"mapping"`
	Authority    []Authority    `json:"authority"`
	Scripts      []Receipt      `json:"scripts"`
	Accept       Accept         `json:"accept"`
	Steps        []Stage        `json:"steps"`
	Destinations map[string]int `json:"destinations"`
	Hits         []Hit          `json:"hits"`
	NearMisses   NearMisses     `json:"near_misses"`
	Conflicts    []Contested    `json:"conflicts"`
	// Exceptions are items that somebody took out of a rule, and Agreed those that
	// the researcher had judged just as the rule does.
	Exceptions   []Kept       `json:"exceptions"`
	Agreed       []Contested  `json:"agreed"`
	Out          []Place      `json:"out"` // of the scope, by a filter, merged or ambiguous
	Denominators Denominators `json:"denominators"`
	Affected     *Affected    `json:"affected"` // null if nobody can tell
	Differences  []Difference `json:"differences"`
	Captures     []Whole      `json:"captures"`
	Shares       Shares       `json:"shares"`
	SHA256       string       `json:"preview_sha256"`
}

// shown are the items of which a preview says what the ruleset makes of them.
func (p *Preview) shown() []string {
	out, seen := []string{}, map[string]bool{}
	add := func(item string) {
		if !seen[item] {
			seen[item], out = true, append(out, item)
		}
	}
	for _, x := range p.Hits {
		add(x.Item)
	}
	for _, x := range append(slices.Clone(p.Conflicts), p.Agreed...) {
		add(x.Item)
	}
	for _, x := range p.NearMisses.Candidates {
		add(x.Item)
	}
	for _, x := range p.Differences {
		add(x.Item)
	}
	for _, x := range p.Out {
		if x.told(p.Steps) {
			add(x.Item)
		}
	}
	slices.Sort(out)
	return out
}

// posed prepares a ruleset for what somebody asks about it. An approval is added to
// those that there are, and a run goes by all of them, so whoever is asked for one
// sees what they do together.
func (r *Reader) posed(q *Question, receipts []Receipt) (*machine, []InForce, error) {
	if err := q.Scope.check(); err != nil {
		return nil, nil, err
	}
	scripts, err := r.accepted(q.Ruleset, q.Dataset, receipts)
	if err != nil {
		return nil, nil, err
	}
	scopes, there := []Scope{}, []InForce{}
	if q.Accept.Rule {
		own, err := r.force(r.Study, q.Ruleset)
		if err != nil {
			return nil, nil, err
		}
		if own.withdrawn == nil {
			for _, e := range own.approvals {
				scopes, there = append(scopes, e.Approval.Scope), append(there, InForce{e.Seq, e.Approval.Scope})
			}
		}
	}
	m, err := r.machine(q.Ruleset, q.Dataset, setup{q.Templates, q.Mapping, append(scopes, q.Scope), scripts})
	return m, there, err
}

// preview computes everything anew from what is stored, for whoever shows it and
// for whoever confirms it.
func (r *Reader) preview(q Question, receipts []Receipt) (*Preview, error) {
	if err := q.Accept.check(); err != nil {
		return nil, err
	}
	m, there, err := r.posed(&q, receipts)
	if err != nil {
		return nil, err
	}
	x := m.run(m.set.Steps)
	out := &Preview{Schema: "ariadne.rule-preview/v1", Ruleset: q.Ruleset, Rules: []refs.Ref{}, Dataset: q.Dataset, Definition: m.target, Scope: q.Scope, InForce: there,
		Templates: q.Templates, Mapping: q.Mapping, Authority: []Authority{}, Scripts: receipts, Accept: q.Accept, Steps: x.Steps, Destinations: x.Counts,
		Hits: []Hit{}, Conflicts: []Contested{}, Exceptions: []Kept{}, Agreed: []Contested{}, Out: []Place{},
		Denominators: x.denominators(), Differences: []Difference{}, Captures: []Whole{}}
	for _, s := range m.set.Steps {
		if s.Rule != nil {
			out.Rules, out.Authority = append(out.Rules, *s.Rule), append(out.Authority, m.rules[*s.Rule].Authority)
		}
	}
	excepted := m.exceptions()
	for _, p := range x.Items {
		old := before(m.log.State(p.Item, m.target))
		switch {
		case p.Destination == Applied:
			out.Hits = append(out.Hits, Hit{p.Item, old, p.Labels, p.Rules})
		case p.Destination == Conflict:
			out.Conflicts = append(out.Conflicts, Contested{p.Item, p.With, old, p.Labels, p.Reasons, p.Rules, false})
		case p.Destination == Excepted && p.With == withRule:
			e := excepted[p.Item]
			out.Exceptions = append(out.Exceptions, Kept{p.Item, e.Keep, e.Reason, e.Recheck, old})
		case p.Destination == Excepted:
			out.Agreed = append(out.Agreed, Contested{p.Item, p.With, old, p.Labels, p.Reasons, p.Rules, p.OtherEvidence})
		case p.Destination != NoMatch:
			out.Out = append(out.Out, p)
		}
	}
	out.NearMisses, out.Shares, out.Differences = m.near(x), m.shares(x), m.compare(x)
	for _, record := range q.Accept.Records {
		w := Whole{record, []string{}}
		for _, i := range m.frame.Items {
			if i.Record == record {
				w.Items = append(w.Items, i.ID)
			}
		}
		if len(w.Items) == 0 {
			return nil, refs.ErrNotFound
		}
		out.Captures = append(out.Captures, w)
	}
	if out.Affected, err = r.affected(q.Ruleset, q.Dataset, m.target); err != nil {
		return nil, err
	}
	out.SHA256 = digest(out)
	return out, nil
}

// chosen lists the hits that the researcher takes over one by one. Nothing goes in
// with them that is not a hit.
func (p *Preview) chosen() ([]Hit, error) {
	hits, reasons := map[string]Hit{}, []string{}
	for _, h := range p.Hits {
		hits[h.Item] = h
	}
	why := map[string]string{}
	for _, x := range append(slices.Clone(p.Conflicts), p.Agreed...) {
		why[x.Item] = x.With
		if x.With == withRule {
			why[x.Item] = Conflict
		}
	}
	for _, x := range p.Exceptions {
		why[x.Item] = Excepted
	}
	for _, x := range p.Out {
		why[x.Item] = x.Destination
	}
	items := slices.Clone(p.Accept.Items)
	for _, w := range p.Captures {
		items = append(items, w.Items...)
	}
	out := []Hit{}
	for _, item := range items {
		if h, ok := hits[item]; ok {
			out = append(out, h)
		} else {
			reasons = append(reasons, cmp.Or(why[item], NoMatch)+":"+item)
		}
	}
	if len(reasons) > 0 {
		return nil, refuse(reasons...)
	}
	return out, nil
}

// missed finds the items that no rule hits and that miss some by one condition,
// each item once.
func (m *machine) missed(x *Execution) []Near {
	out := []Near{}
	for i, p := range x.Items {
		if p.Destination != NoMatch {
			continue
		}
		about, list := m.subject(&passing{place: &x.Items[i]}, m.frame.Items[i]), []Missed{}
		for _, s := range m.set.Steps {
			if s.Rule == nil {
				continue
			}
			rule := m.rules[*s.Rule]
			if len(rule.Expr.All) < 2 || rule.Authority.Script != "" {
				continue
			}
			if k := onlyFailure(m.probes[s.ID].clauses, about); k >= 0 {
				list = append(list, Missed{*s.Rule, rule.Expr.All[k], k})
			}
		}
		if len(list) > 0 {
			out = append(out, Near{Item: p.Item, Rules: list})
		}
	}
	return out
}

// near ranks them: those first that are most like a hit.
func (m *machine) near(x *Execution) NearMisses {
	out := NearMisses{Candidates: m.missed(x)}
	out.Total = len(out.Candidates)
	hits, near := map[string]string{}, map[string]string{}
	text := func(item string) string {
		i, _ := m.frame.Item(item)
		return i.Text
	}
	for _, p := range x.Items {
		if p.Destination == Applied {
			hits[rawdata.Norm(text(p.Item))] = ""
		}
	}
	for _, c := range out.Candidates {
		near[c.Item] = rawdata.Norm(text(c.Item))
	}
	each := map[string]float64{}
	for _, t := range near {
		each[t] = 0
	}
	if len(each)*length(hits)+len(hits)*length(each) > mostCompared {
		return NearMisses{Total: out.Total, NotRanked: true, Candidates: []Near{}}
	}
	for t := range each {
		for h := range hits {
			each[t] = max(each[t], rawdata.Sim(t, h))
		}
	}
	for i := range out.Candidates {
		out.Candidates[i].Sim = each[near[out.Candidates[i].Item]]
	}
	slices.SortStableFunc(out.Candidates, func(a, b Near) int { return cmp.Or(cmp.Compare(b.Sim, a.Sim), strings.Compare(a.Item, b.Item)) })
	out.Candidates = out.Candidates[:min(mostNear, len(out.Candidates))]
	return out
}

func length[T any](texts map[string]T) (n int) {
	for t := range texts {
		n += utf8.RuneCountInString(t)
	}
	return n
}

// onlyFailure finds the one condition that is false while all others hold. What
// cannot be told is no near miss.
func onlyFailure(asks []condition, x subject) int {
	at := -1
	for i, c := range asks {
		switch c(x).is {
		case Unknown:
			return -1
		case No:
			if at >= 0 {
				return -1
			}
			at = i
		}
	}
	return at
}

// compare runs the conditions in place of the scripts and lists what comes out
// differently, be it only in the places that it rests on.
func (m *machine) compare(x *Execution) []Difference {
	out := []Difference{}
	if len(m.scripts) == 0 {
		return out
	}
	trial := *m
	trial.scripts = nil
	for i, b := range trial.run(m.set.Steps).Items {
		if a := x.Items[i]; a.Destination != b.Destination || !identical(a.Labels, b.Labels) {
			out = append(out, Difference{a.Item, Answer{b.Destination, b.Labels}, Answer{a.Destination, a.Labels}})
		}
	}
	return out
}

// Use is something that was made from labels.
type Use struct {
	Kind    string     `json:"kind"` // measure, model, run or study
	Study   refs.Study `json:"study"`
	ID      string     `json:"id"`
	Version int        `json:"version"`
}

// AffectedSource finds what was made from the labels under some references: a
// ruleset, a dataset and a definition. It is called with the lock of the study held
// and must not take it.
type AffectedSource interface {
	// Unread are those of which nobody can tell, because something of theirs is
	// damaged. All others are found just the same.
	Affected(study refs.Study, from []refs.Ref) (uses, unread []Use, err error)
}

// Affected are the uses by their kind, each once.
type Affected struct {
	Measures []Use `json:"measures"`
	Models   []Use `json:"models"`
	Runs     []Use `json:"runs"`
	Studies  []Use `json:"studies"`
	// Unread are those of which nobody can tell, and Text says so. No list is known
	// to be complete then, even if it is empty.
	Unread []Use  `json:"unread"`
	Text   string `json:"text"`
}

const usesUnread = "有内容读不出来，可能还有用途没有列出"

func (r *Reader) affected(from ...refs.Ref) (*Affected, error) {
	if r.store.Affected == nil {
		return nil, nil
	}
	list, unread, err := r.store.Affected.Affected(r.Study, from)
	if err != nil {
		return nil, err
	}
	out := &Affected{[]Use{}, []Use{}, []Use{}, []Use{}, append([]Use{}, unread...), ""}
	if len(unread) > 0 {
		out.Text = usesUnread
	}
	of := map[string]*[]Use{"measure": &out.Measures, "model": &out.Models, "run": &out.Runs, "study": &out.Studies}
	for _, u := range list {
		at := of[u.Kind]
		if at == nil {
			return nil, refs.ErrKind
		}
		if !slices.Contains(*at, u) {
			*at = append(*at, u)
		}
	}
	for _, at := range []*[]Use{&out.Measures, &out.Models, &out.Runs, &out.Studies, &out.Unread} {
		slices.SortFunc(*at, func(a, b Use) int {
			return cmp.Or(a.Study.Compare(b.Study), strings.Compare(a.Kind, b.Kind), strings.Compare(a.ID, b.ID), a.Version-b.Version)
		})
	}
	return out, nil
}

// errSeen ends an operation that shows nothing new, so that no log gets a line.
var errSeen = errors.New("已经看过")

// answer is what somebody is about to be shown: what a ruleset makes of some items
// of a dataset, under a definition.
type answer struct {
	dataset, definition, ruleset refs.Ref
	items                        []string
}

// show notes what somebody is shown before they see it. The answer of a rule known
// beforehand makes a later judgment depend on it.
func (s *Store) show(study refs.Study, by refs.Actor, beside []refs.Study, fn func(*Reader) (answer, error)) error {
	return s.showing(study, by, beside, func(r *Reader) ([]answer, error) {
		x, err := fn(r)
		return []answer{x}, err
	})
}

func (s *Store) showing(study refs.Study, by refs.Actor, beside []refs.Study, fn func(*Reader) ([]answer, error)) error {
	id := make([]byte, 16)
	rand.Read(id)
	_, err := s.write(study, by, "show-"+hex.EncodeToString(id), "rule_shown", nil, beside, func(r *Reader, tx *refs.Tx) error {
		list, err := fn(r)
		if err != nil {
			return err
		}
		if fresh, err := r.note(tx, list); err != nil || fresh {
			return err
		}
		return errSeen
	})
	if errors.Is(err, errSeen) {
		return nil
	}
	return err
}

// note writes down that the researcher sees some answers with what is written here,
// and says whether there was anything new in them. The log of a dataset gets one
// event for all of them.
func (r *Reader) note(tx *refs.Tx, list []answer) (bool, error) {
	of, order := map[refs.Ref][]coding.Sight{}, []refs.Ref{}
	for _, x := range list {
		if of[x.dataset] == nil {
			order = append(order, x.dataset)
		}
		of[x.dataset] = append(of[x.dataset], coding.Sight{What: x.ruleset, Definition: x.definition, Items: x.items})
	}
	any := false
	for _, dataset := range order {
		fresh, err := r.SawAll(tx, dataset, nil, of[dataset]...)
		if err != nil {
			return false, err
		}
		any = any || fresh
	}
	return any, nil
}

// Preview shows what a ruleset would do.
func (s *Store) Preview(study refs.Study, by refs.Actor, q Question) (out *Preview, err error) {
	receipts, err := s.receipts(q.Jobs)
	if err != nil {
		return nil, err
	}
	err = s.show(study, by, q.beside(), func(r *Reader) (answer, error) {
		p, err := r.preview(q, receipts)
		if err != nil {
			return answer{}, err
		}
		out = p
		return answer{q.Dataset, p.Definition, q.Ruleset, p.shown()}, nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Outdated refuses to confirm a preview that things have moved on from, and has
// the new one.
type Outdated struct {
	Preview *Preview `json:"preview"`
}

func (*Outdated) Error() string        { return "预览已过期，请看新的预览" }
func (*Outdated) Is(target error) bool { return target == refs.ErrConflict }

var errOutdated = errors.New("预览已过期")

// ApproveRequest confirms a preview. The reason is that of the judgments, if single
// items are taken over.
type ApproveRequest struct {
	RequestID     string `json:"request_id"`
	Question      `json:"question"`
	PreviewSHA256 string `json:"preview_sha256"`
	Reason        string `json:"reason"`
}

// Decision says what a confirmation did: one effect, or the judgments of the items.
type Decision struct {
	Effect *Effect  `json:"effect"`
	Items  []string `json:"items"`
}

// Approve carries out just what a preview showed. For the whole ruleset it adds one
// effect and writes no label. For single items it writes judgments of the
// researcher, and the ruleset stays what it was.
func (s *Store) Approve(study refs.Study, by refs.Actor, q ApproveRequest) (Decision, error) {
	if res, known, err := s.answered(study, by, q.RequestID, "rule_approve", q, q.beside()); err != nil {
		return Decision{}, err
	} else if known {
		return decided(res)
	}
	receipts, err := s.receipts(q.Jobs)
	if err != nil {
		return Decision{}, err
	}
	res, err := s.write(study, by, q.RequestID, "rule_approve", q, q.beside(), func(r *Reader, tx *refs.Tx) error {
		if err := r.latest(q.Ruleset); err != nil {
			return err
		}
		own, source, err := r.approvals(q.Ruleset)
		if err != nil {
			return err
		}
		p, err := r.preview(q.Question, receipts)
		if err != nil {
			return err
		}
		if p.SHA256 != q.PreviewSHA256 {
			return errOutdated
		}
		if q.Accept.Rule {
			return r.approve(tx, q, p, own, source)
		}
		return r.take(tx, q, p)
	})
	if errors.Is(err, errOutdated) {
		p, err := s.Preview(study, by, q.Question)
		if err != nil {
			return Decision{}, err
		}
		return Decision{}, &Outdated{p}
	}
	if err != nil {
		return Decision{}, err
	}
	return decided(res)
}

func decided(res refs.Result) (Decision, error) {
	out := Decision{Items: []string{}}
	for _, o := range res.Outputs {
		if o.Ref.Kind == "rule_effect" {
			e, err := refs.Read[Effect](o)
			return Decision{&e, []string{}}, err
		}
	}
	for _, o := range res.Outputs {
		var line struct {
			Item   string `json:"item"`
			Type   string `json:"type"`
			Events []struct {
				Item string `json:"item"`
				Type string `json:"type"`
			} `json:"events"`
		}
		if err := json.Unmarshal(o.Content, &line); err != nil {
			return Decision{}, err
		}
		if line.Type == coding.JudgedEvent {
			out.Items = append(out.Items, line.Item)
		}
		for _, e := range line.Events {
			if e.Type == coding.JudgedEvent {
				out.Items = append(out.Items, e.Item)
			}
		}
	}
	return out, nil
}

// latest refuses an older version of a ruleset of this study.
func (r *Reader) latest(ruleset refs.Ref) error {
	if _, err := load[Ruleset](r, "ruleset", ruleset); err != nil || ruleset.Study != r.Study {
		return err
	}
	o, err := r.Latest("ruleset", ruleset.ID)
	if err == nil && o.Ref != ruleset {
		return &refs.Stale{Latest: o}
	}
	return err
}

func (r *Reader) approve(tx *refs.Tx, q ApproveRequest, p *Preview, own, source []Effect) error {
	if q.Ruleset.Study != r.Study && len(source) == 0 {
		return refuse("source_not_approved")
	}
	a := Approval{Scope: p.Scope, Dataset: p.Dataset, Templates: p.Templates, Authority: p.Authority, Scripts: p.Scripts, PreviewSHA256: p.SHA256, Baseline: p.Shares}
	if p.Mapping != nil {
		a.Mapping = &Stated{*p.Mapping, tx.By()}
	}
	if len(own) > 0 && digest(own[0].Approval.Mapping) != digest(a.Mapping) {
		return refuse("mapping_changed") // one version cannot mean two things in one study
	}
	if err := r.effect(tx, q.Ruleset, Approved, &a, q.Reason); err != nil || len(own) > 0 {
		return err
	}
	id, err := key("adoption", q.Ruleset)
	if err != nil {
		return err
	}
	_, err = tx.Put("rule_adoption", id, 0, Adoption{"ariadne.rule-adoption/v1", q.Ruleset, Adopted, q.Reason, []Returned{}, tx.By(), tx.At()})
	return err
}

// take writes the chosen hits as judgments of the researcher, who saw them first.
func (r *Reader) take(tx *refs.Tx, q ApproveRequest, p *Preview) error {
	hits, err := p.chosen()
	if err != nil {
		return err
	}
	actions, items := []coding.Action{}, []string{}
	reason := q.Reason
	if blank(reason) {
		reason = "接受规则集 " + q.Ruleset.ID + " 第 " + strconv.Itoa(q.Ruleset.Version) + " 版的预览结果"
	}
	for _, h := range hits {
		a := coding.Action{Type: coding.JudgedEvent, Item: h.Item, Labels: h.New, Reason: reason}
		if h.Old != nil {
			a.Prev = h.Old.Seq
		}
		actions, items = append(actions, a), append(items, h.Item)
	}
	if _, err = r.Saw(tx, p.Dataset, nil, p.Definition, q.Ruleset, items); err != nil {
		return err
	}
	return r.Judge(tx, coding.JudgeRequest{RequestID: q.RequestID, Dataset: p.Dataset, Definition: p.Definition, Actions: actions})
}
