package coding

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Action is one decision of the researcher about one item: judged, returned,
// locked or unlocked. Prev is the number of the state that it was made on.
type Action struct {
	Type               string     `json:"type"`
	Item               string     `json:"item"`
	Prev               int        `json:"prev"`
	Labels             Labels     `json:"labels"`
	Reason             string     `json:"reason"`
	UndeterminedReason string     `json:"undetermined_reason"`
	ReasonCode         string     `json:"reason_code"`
	Evidence           []Evidence `json:"evidence"`
}

// JudgeRequest has actions that are written together or not at all. Set is nil
// for items that are judged outside of any set.
type JudgeRequest struct {
	RequestID  string    `json:"request_id"`
	Dataset    refs.Ref  `json:"dataset"`
	Set        *refs.Ref `json:"set"`
	Definition refs.Ref  `json:"definition"`
	Actions    []Action  `json:"actions"`
}

// Stale refuses actions that were not made on the last state of their items. It
// has the states of all such items.
type Stale struct {
	Latest []State `json:"latest"`
}

func (*Stale) Error() string        { return "判断已有更新的状态" }
func (*Stale) Is(target error) bool { return target == refs.ErrConflict }

// telling gives a refusal back once it is noted what it says of the rules: a state
// can have its labels from one that the researcher has not heard of.
func (s *Store) telling(study refs.Study, by refs.Actor, dataset refs.Ref, refused error) error {
	var stale *Stale
	if !errors.As(refused, &stale) {
		return refused
	}
	list := []Sight{}
	for _, x := range stale.Latest {
		if x.Rule != nil {
			list = append(list, Sight{*x.Rule, x.Definition, []string{x.Item}})
		}
	}
	id, nothing := make([]byte, 16), errors.New("没有新的内容")
	rand.Read(id)
	_, err := s.write(study, by, "told-"+hex.EncodeToString(id), "rule_shown", nil, func(r *Reader, tx *refs.Tx) error {
		if fresh, err := r.SawAll(tx, dataset, nil, list...); err != nil || fresh {
			return err
		}
		return nothing
	})
	if err != nil && err != nothing {
		return err
	}
	return refused
}

// Outdated refuses a change of the settings of a set that did not know of the
// last event.
type Outdated struct {
	LastSeq int `json:"last_seq"`
}

func (*Outdated) Error() string        { return "记录已有更新" }
func (*Outdated) Is(target error) bool { return target == refs.ErrConflict }

// place is where actions happen.
type place struct {
	frame *Frame
	log   *Log
	set   *drawn // or nil
}

func (r *Reader) place(dataset refs.Ref, set *refs.Ref) (place, error) {
	var p place
	var err error
	if set != nil {
		if p.set, err = r.usable(*set); err != nil {
			return p, err
		}
		if p.set.set.Dataset != dataset {
			return p, invalid("dataset")
		}
	}
	if p.frame, err = r.Frame(dataset); err != nil {
		return p, err
	}
	p.log, err = r.log(dataset)
	return p, err
}

func (p *place) item(id string) (*Item, error) {
	if p.set != nil && !p.set.has(id) {
		return nil, refs.ErrNotFound
	}
	return p.frame.Item(id)
}

func (l *Log) now(item string, definition refs.Ref) State {
	if x := l.State(item, definition); x != nil {
		return *x
	}
	return State{Key: Key{item, definition}}
}

// current compares what the actions were made on with the last states.
func (p *place) current(definition refs.Ref, prev map[string]int, order []string) error {
	stale := []State{}
	for _, item := range order {
		if x := p.log.now(item, definition); x.Seq != prev[item] {
			stale = append(stale, x)
		}
	}
	if len(stale) > 0 {
		return &Stale{stale}
	}
	return nil
}

// Judge stores decisions of the researcher and returns the events. A request
// that was carried out before returns the first ones.
func (s *Store) Judge(study refs.Study, by refs.Actor, q JudgeRequest) ([]Event, error) {
	res, err := s.write(study, by, q.RequestID, "judgment", q, func(r *Reader, tx *refs.Tx) error { return r.Judge(tx, q) })
	if err != nil {
		return nil, s.telling(study, by, q.Dataset, err)
	}
	return parse(q.Dataset.ID, res.Outputs[0].Content)
}

// Judge stores decisions of the researcher as part of the write of the caller,
// whose request it belongs to.
func (r *Reader) Judge(tx *refs.Tx, q JudgeRequest) error {
	return r.JudgeUnder(tx, q.Dataset, q.Set, Under{q.Definition, q.Actions})
}

// Under has the actions that belong to one version of a definition.
type Under struct {
	Definition refs.Ref
	Actions    []Action
}

// JudgeUnder stores decisions about one dataset under several definitions. They
// are one event of its log, so whoever reads the log has all of them or none.
func (r *Reader) JudgeUnder(tx *refs.Tx, dataset refs.Ref, set *refs.Ref, list ...Under) error {
	if !tx.By().IsResearcher() {
		return refs.ErrIdentity
	}
	p, err := r.place(dataset, set)
	if err != nil {
		return err
	}
	codes := p.log.codes(set)
	seen, err := r.seen()
	if err != nil {
		return err
	}
	acts, definitions := []Act{}, []refs.Ref{}
	for _, u := range list {
		d, err := r.Definition(u.Definition)
		if err != nil {
			return err
		}
		definitions = append(definitions, u.Definition)
		prev, order := map[string]int{}, []string{}
		for _, a := range u.Actions {
			if _, err := p.item(a.Item); err != nil {
				return err
			}
			prev[a.Item], order = a.Prev, append(order, a.Item)
		}
		if len(order) == 0 || twice(order) {
			return invalid("actions")
		}
		if err = p.current(u.Definition, prev, order); err != nil {
			return err
		}
		for _, a := range u.Actions {
			x := p.frame.at[a.Item]
			b, err := a.decide(&d, x, p.log.now(a.Item, u.Definition), codes)
			if err != nil {
				return err
			}
			if j, ok := b.(Judgment); ok {
				j.Definition, j.Seen = u.Definition, append([]refs.Ref{}, seen[x.Record]...)
				acts = append(acts, Act{a.Item, a.Type, a.Prev, body(j)})
			} else {
				acts = append(acts, Act{a.Item, a.Type, a.Prev, body(Change{u.Definition, a.Reason, nil})})
			}
		}
	}
	if len(acts) == 0 || twice(definitions) {
		return invalid("actions")
	}
	return r.append(tx, dataset, set, acts...)
}

// decide checks an action against the state that it changes.
func (a *Action) decide(d *Definition, x *Item, old State, codes []string) (any, error) {
	known := one(old.Status, Labelled, Undetermined)
	if a.Type == UnlockedEvent {
		if old.Locked == nil {
			return nil, refuse("not_locked")
		}
	} else if old.Locked != nil {
		return nil, refuse("locked")
	}
	if a.Type != JudgedEvent {
		if !one(a.Type, ReturnedEvent, LockedEvent, UnlockedEvent) || a.Labels != nil || a.UndeterminedReason+a.ReasonCode != "" || len(a.Evidence) > 0 {
			return nil, invalid("actions.type")
		}
		if !known {
			return nil, refuse("not_judged")
		}
		if blank(a.Reason) {
			return nil, refuse("reason_missing")
		}
		return nil, nil
	}
	out := Judgment{Labels: a.Labels, Reason: a.Reason, UndeterminedReason: a.UndeterminedReason, ReasonCode: a.ReasonCode, Evidence: append([]Evidence{}, a.Evidence...)}
	if err := ValidateLabels(d, x, a.Labels); err != nil {
		return nil, err
	}
	for _, e := range a.Evidence {
		if err := e.check(x.Text); err != nil {
			return nil, err
		}
	}
	if a.ReasonCode != "" && !slices.Contains(codes, a.ReasonCode) {
		return nil, refuse("reason_code_unknown")
	}
	if a.Labels == nil && blank(a.UndeterminedReason) || a.Labels != nil && a.UndeterminedReason != "" {
		return nil, refuse("undetermined_reason")
	}
	if known && blank(a.Reason) {
		return nil, refuse("reason_missing") // why it changed is part of the record
	}
	return out, nil
}

// largest is how many cases somebody can discuss together, by far.
const largest = 1000

// Mode is how a set is worked through. A group is what is discussed together.
type Mode struct {
	Mode      string `json:"mode"`
	GroupSize int    `json:"group_size"`
	Review    string `json:"review"`
}

const (
	ResearcherFirst = "researcher_first"
	SuggestionFirst = "suggestion_first"
	PerGroup        = "per_group"
	OneByOne        = "one_by_one"
	AfterAll        = "after_all"
)

var usual = Mode{ResearcherFirst, 10, PerGroup}

type ModeRequest struct {
	RequestID string   `json:"request_id"`
	Set       refs.Ref `json:"set"`
	LastSeq   int      `json:"last_seq"`
	Mode
}

// SetMode changes how a set is worked through from now on. What was seen or
// finished stays so.
func (s *Store) SetMode(study refs.Study, by refs.Actor, q ModeRequest) error {
	return s.configure(study, by, q.RequestID, "coding_mode", q, q.Set, q.LastSeq, func(*Log) (Act, error) {
		if !one(q.Mode.Mode, ResearcherFirst, SuggestionFirst) || q.GroupSize < 1 || q.GroupSize > largest || !one(q.Review, PerGroup, OneByOne, AfterAll) {
			return Act{}, invalid("mode")
		}
		return Act{Type: ModeEvent, Body: body(q.Mode)}, nil
	})
}

// Code is a kind of reason that the researcher found while discussing.
type Code struct {
	Code string `json:"code"`
	Text string `json:"text"`
}

type CodeRequest struct {
	RequestID string   `json:"request_id"`
	Set       refs.Ref `json:"set"`
	LastSeq   int      `json:"last_seq"`
	Code
}

func (s *Store) AddReasonCode(study refs.Study, by refs.Actor, q CodeRequest) error {
	return s.configure(study, by, q.RequestID, "coding_reason_code", q, q.Set, q.LastSeq, func(l *Log) (Act, error) {
		if blank(q.Code.Code) || blank(q.Text) {
			return Act{}, invalid("code")
		}
		if slices.Contains(l.codes(&q.Set), q.Code.Code) {
			return Act{}, refuse("reason_code_exists")
		}
		return Act{Type: CodeEvent, Body: body(q.Code)}, nil
	})
}

func (s *Store) configure(study refs.Study, by refs.Actor, id, op string, q any, set refs.Ref, last int, act func(*Log) (Act, error)) error {
	_, err := s.write(study, by, id, op, q, func(r *Reader, tx *refs.Tx) error {
		d, err := r.usable(set)
		if err != nil {
			return err
		}
		if d.log.Last != last {
			return &Outdated{d.log.Last}
		}
		a, err := act(d.log)
		if err != nil {
			return err
		}
		return r.append(tx, d.set.Dataset, &set, a)
	})
	return err
}

func (l *Log) codes(set *refs.Ref) []string {
	out := []string{}
	if set == nil {
		return out
	}
	for _, i := range l.in[set.ID] {
		var c Code
		if e := l.Events[i]; e.Type == CodeEvent && fs.Decode(e.Body, &c) == nil {
			out = append(out, c.Code)
		}
	}
	return out
}

// mode is the last one that was set.
func (l *Log) mode(set *refs.Ref) Mode {
	out := usual
	for _, i := range l.in[set.ID] {
		if e := l.Events[i]; e.Type == ModeEvent {
			_ = fs.Decode(e.Body, &out)
		}
	}
	return out
}

// Group is a part of a set in the order of judging.
type Group struct {
	Items  []string `json:"items"`
	Judged int      `json:"judged"`
	Done   bool     `json:"done"`
}

// Progress follows from the log alone, so it is the same after a restart. Of a
// check set only what came after it was opened counts.
type Progress struct {
	Set        refs.Ref `json:"set"`
	Definition refs.Ref `json:"definition"`
	Mode
	LastSeq   int      `json:"last_seq"`
	Order     []string `json:"order"`
	Judged    int      `json:"judged"`
	Remaining int      `json:"remaining"`
	// Outside are items that the definition is not made for. Nobody has to
	// judge them.
	Outside []string `json:"out_of_validity"`
	Groups  []Group  `json:"groups"`
	Current int      `json:"current"` // the first group that is not done, or -1
	Next    string   `json:"next"`
}

func (r *Reader) Progress(set, definition refs.Ref) (Progress, error) {
	d, err := r.usable(set)
	if err != nil {
		return Progress{}, err
	}
	return r.progress(d, definition)
}

func (r *Reader) progress(d *drawn, definition refs.Ref) (Progress, error) {
	out := Progress{Set: d.ref, Definition: definition, Mode: usual, LastSeq: d.log.Last, Order: d.order(), Outside: []string{}, Groups: []Group{}, Current: -1}
	def, err := r.Definition(definition)
	if err != nil {
		return out, err
	}
	outside, judged := map[string]bool{}, map[string]bool{}
	places := slices.Clone(d.log.in[d.id])
	for _, item := range out.Order {
		if len(def.Judgeable(d.frame.at[item])) > 0 {
			out.Outside, outside[item] = append(out.Outside, item), true
		}
		places = append(places, d.log.about[Key{item, definition}]...)
	}
	slices.Sort(places)
	open := func(item string) bool { return !judged[item] && !outside[item] }
	ends := cut(0, len(out.Order), out.GroupSize)
	for _, i := range places {
		switch e := d.log.Events[i]; e.Type {
		case JudgedEvent, ReturnedEvent:
			judged[e.Item] = e.Type == JudgedEvent && (d.set.Role != Check || e.Seq > d.opened)
		case ModeEvent:
			if err := fs.Decode(e.Body, &out.Mode); err != nil {
				return out, err
			}
			ends = recut(ends, out.GroupSize, func(from, to int) bool { return !slices.ContainsFunc(out.Order[from:to], open) })
		}
	}
	from := 0
	for i, to := range ends {
		g := Group{Items: out.Order[from:to], Done: true}
		for _, item := range g.Items {
			if judged[item] {
				g.Judged++
			}
			if !open(item) {
				continue
			}
			out.Remaining++
			if g.Done = false; out.Next == "" {
				out.Next, out.Current = item, i
			}
		}
		out.Groups, from = append(out.Groups, g), to
		out.Judged += g.Judged
	}
	return out, nil
}

// cut divides a range into groups and returns their ends. A size that was
// stored can be anything.
func cut(from, to, size int) []int {
	out := []int{}
	for from < to {
		from += max(1, min(size, to-from))
		out = append(out, from)
	}
	return out
}

// recut divides what lies between the finished groups anew.
func recut(ends []int, size int, done func(from, to int) bool) []int {
	out, open, from := []int{}, 0, 0
	for _, to := range ends {
		if done(from, to) {
			out = append(append(out, cut(open, from, size)...), to)
			open = to
		}
		from = to
	}
	return append(out, cut(open, from, size)...)
}

// completed says whether all cases were judged under some definition.
func (r *Reader) completed(d *drawn) (bool, error) {
	under := map[refs.Ref]bool{}
	for k := range d.log.states {
		if d.has(k.Item) {
			under[k.Definition] = true
		}
	}
	for definition := range under {
		p, err := r.progress(d, definition)
		if err != nil || p.Remaining == 0 {
			return err == nil, err
		}
	}
	return false, nil
}

// Outcome is what a rule found for an item, made on its state Prev.
type Outcome struct {
	Item   string       `json:"item"`
	Prev   int          `json:"prev"`
	Claims []LabelClaim `json:"claims"`
}

// Apply writes what an approved ruleset found, as part of the write of the
// caller. It never replaces what the researcher judged, returned or locked.
func (r *Reader) Apply(tx *refs.Tx, dataset, definition, ruleset refs.Ref, list []Outcome) error {
	if !tx.By().IsResearcher() {
		return refs.ErrIdentity
	}
	p, err := r.place(dataset, nil)
	if err != nil {
		return err
	}
	d, err := r.Definition(definition)
	if err != nil {
		return err
	}
	prev, order, acts := map[string]int{}, []string{}, []Act{}
	for _, o := range list {
		prev[o.Item], order = o.Prev, append(order, o.Item)
	}
	if len(order) == 0 || twice(order) {
		return invalid("outcomes")
	}
	if err = p.current(definition, prev, order); err != nil {
		return err
	}
	for _, o := range list {
		x, err := p.item(o.Item)
		if err != nil {
			return err
		}
		if old := p.log.State(o.Item, definition); old != nil && (old.Rule == nil || old.Locked != nil) {
			return refuse("judged_by_researcher")
		}
		if err = ValidateLabels(&d, x, o.Claims); err != nil {
			return err
		}
		acts = append(acts, Act{o.Item, AppliedEvent, o.Prev, body(Applied{definition, ruleset, append([]LabelClaim{}, o.Claims...)})})
	}
	return r.append(tx, dataset, nil, acts...)
}

// Retire returns all that a withdrawn ruleset applied in a dataset and nobody has
// locked or judged since. A later ruleset may label these items, other than those
// that the researcher returned one by one.
func (r *Reader) Retire(tx *refs.Tx, dataset, definition, ruleset refs.Ref, reason string) (items []string, err error) {
	if !tx.By().IsResearcher() {
		return nil, refs.ErrIdentity
	}
	p, err := r.place(dataset, nil)
	if err != nil {
		return nil, err
	}
	if blank(reason) {
		return nil, refuse("reason_missing")
	}
	acts := []Act{}
	for _, x := range p.frame.Items {
		if old := p.log.State(x.ID, definition); old.appliedBy(ruleset) {
			items = append(items, x.ID)
			acts = append(acts, Act{x.ID, ReturnedEvent, old.Seq, body(Change{definition, reason, &ruleset})})
		}
	}
	if len(acts) == 0 {
		return nil, nil
	}
	return items, r.append(tx, dataset, nil, acts...)
}

// appliedBy says that an item has its labels from a ruleset and that they can
// still change.
func (x *State) appliedBy(ruleset refs.Ref) bool {
	return x != nil && x.Rule != nil && *x.Rule == ruleset && x.Status == Labelled && x.Locked == nil
}
