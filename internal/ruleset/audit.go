package ruleset

import (
	"cmp"
	"encoding/json"
	"math/big"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Policy says how many of the items that a ruleset labels somebody looks at, and
// when that changes. All shares are decimals from 0 to 1.
type Policy struct {
	Rate            string   `json:"rate"`
	MinRate         string   `json:"min_rate"`
	MaxRate         string   `json:"max_rate"`
	MinN            int      `json:"min_n"`
	CleanBatches    int      `json:"clean_batches"`
	MaxError        string   `json:"max_error"`
	MaxUndetermined string   `json:"max_undetermined"`
	MaxDrift        string   `json:"max_drift"`
	LowerTo         string   `json:"lower_to"`
	RaiseTo         string   `json:"raise_to"`
	HighRisk        HighRisk `json:"high_risk"`
}

// HighRisk is how many risky items are looked at beside the random ones.
type HighRisk struct {
	Base    int `json:"base"`
	OnRaise int `json:"on_raise"`
}

// share reads a decimal or a fraction. It was checked before it was stored.
func share(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return new(big.Rat)
	}
	return r
}

func (p *Policy) check() error {
	for _, x := range [][2]string{{"rate", p.Rate}, {"min_rate", p.MinRate}, {"max_rate", p.MaxRate}, {"max_error", p.MaxError},
		{"max_undetermined", p.MaxUndetermined}, {"max_drift", p.MaxDrift}, {"lower_to", p.LowerTo}, {"raise_to", p.RaiseTo}} {
		if s := x[1]; !decimal.MatchString(s) || share(s).Sign() < 0 || share(s).Cmp(whole) > 0 {
			return invalid(x[0])
		}
	}
	within := func(s string) bool { return share(p.MinRate).Cmp(share(s)) <= 0 && share(s).Cmp(share(p.MaxRate)) <= 0 }
	switch {
	case !within(p.Rate):
		return invalid("rate")
	case !within(p.LowerTo):
		return invalid("lower_to")
	case !within(p.RaiseTo):
		return invalid("raise_to")
	case p.MinN < 1:
		return invalid("min_n")
	case p.CleanBatches < 1 || p.CleanBatches > 1000:
		return invalid("clean_batches")
	case share(p.MaxError).Sign() == 0 || share(p.MaxError).Cmp(whole) == 0:
		return invalid("max_error") // no sample could ever show the one, and every sample shows the other
	case p.HighRisk.Base < 0 || p.HighRisk.OnRaise < p.HighRisk.Base:
		return invalid("high_risk")
	}
	return nil
}

var whole = big.NewRat(1, 1)

// AuditPolicy is one version of the policy for one version of a ruleset.
type AuditPolicy struct {
	Schema  string   `json:"schema"`
	Ruleset refs.Ref `json:"ruleset"`
	Policy
}

type PolicyRequest struct {
	RequestID   string   `json:"request_id"`
	BaseVersion int      `json:"base_version"`
	Ruleset     refs.Ref `json:"ruleset"`
	Policy
}

func (s *Store) SavePolicy(study refs.Study, by refs.Actor, q PolicyRequest) (refs.Object, error) {
	return saved(s.write(study, by, q.RequestID, "audit_policy", q, []refs.Study{q.Ruleset.Study}, func(r *Reader, tx *refs.Tx) error {
		if _, err := load[Ruleset](r, "ruleset", q.Ruleset); err != nil {
			return err
		}
		if err := q.Policy.check(); err != nil {
			return err
		}
		id, err := key("policy", q.Ruleset)
		if err != nil {
			return err
		}
		_, err = tx.Put("audit_policy", id, q.BaseVersion, AuditPolicy{"ariadne.audit-policy/v1", q.Ruleset, q.Policy})
		return err
	}))
}

// Drift is how far the shares of the hits have moved from those at the approval,
// where they moved most.
type Drift struct {
	Value string `json:"value"` // as a fraction
	By    string `json:"by"`
	In    string `json:"in"`
	// NotCompared are columns that one side knows nothing of.
	NotCompared []string `json:"not_compared"`
}

func drift(base, now Shares) Drift {
	out, most := Drift{Value: "0", NotCompared: []string{}}, new(big.Rat)
	if now.Hits == 0 {
		return out // nothing came from anywhere
	}
	of := map[Stratum]*big.Rat{}
	put := func(s Shares, sign int64) {
		for _, x := range s.Strata {
			k := Stratum{By: x.By, Value: x.Value}
			if of[k] == nil {
				of[k] = new(big.Rat)
			}
			of[k].Add(of[k], big.NewRat(sign*int64(x.Hits), int64(max(1, s.Hits))))
		}
	}
	put(base, -1)
	put(now, 1)
	if base.Templates != now.Templates {
		out.NotCompared = append(out.NotCompared, "template")
	}
	order := []Stratum{}
	for k := range of {
		if k.By != "template" || base.Templates == now.Templates {
			order = append(order, k)
		}
	}
	slices.SortFunc(order, func(a, b Stratum) int { return cmp.Or(strings.Compare(a.By, b.By), strings.Compare(a.Value, b.Value)) })
	for _, k := range order {
		if d := of[k].Abs(of[k]); d.Cmp(most) > 0 {
			most, out.Value, out.By, out.In = d, d.RatString(), k.By, k.Value
		}
	}
	return out
}

// Picked is a risky item that is looked at whatever the random ones are.
type Picked struct {
	Item       string    `json:"item"`
	By         string    `json:"by"` // assistant or core
	Reason     string    `json:"reason"`
	Suggestion *refs.Ref `json:"suggestion"`
}

// Drawn begins the log of an audit. An item can be in both lists, and is judged
// once.
type Drawn struct {
	Policy   refs.Ref `json:"policy"`
	Number   int      `json:"number"` // of the audits of this ruleset, in the order in which they were drawn
	Run      refs.Ref `json:"run"`
	Rate     string   `json:"rate"`
	HighRisk int      `json:"high_risk"` // how many were asked for
	Hits     int      `json:"hits"`
	Seed     string   `json:"seed"`
	Random   []string `json:"random"`
	High     []Picked `json:"high"`
}

// Outcomes of looking at an item.
const (
	Correct = "correct"
	Wrong   = "error"
	// coding.Undetermined is the third one.
)

// Looked is what somebody found about an item. It changes no label.
type Looked struct {
	Item    string `json:"item"`
	Prev    int    `json:"prev"` // of what was found before, or zero
	Outcome string `json:"outcome"`
	Reason  string `json:"reason"`
}

// States of an audit.
const (
	Pending    = "pending"
	Empty      = "empty"
	NoEvidence = "no_evidence"
	Unclean    = "unclean"
	Complete   = "complete"
)

// Changes of the rate.
const (
	Raise = "raise"
	Lower = "lower"
	Hold  = "hold"
)

// Ruling is what followed from an audit. There is one for each.
type Ruling struct {
	Number       int     `json:"number"` // of the rulings about this ruleset
	State        string  `json:"state"`
	N            int     `json:"n"`
	Effective    int     `json:"effective"`
	Errors       int     `json:"errors"`
	Undetermined int     `json:"undetermined"`
	Drift        Drift   `json:"drift"`
	Upper        *string `json:"upper"` // of the error rate, over the last clean batches
	Batches      []int   `json:"batches"`
	From         string  `json:"from"`
	To           string  `json:"to"`
	HighFrom     int     `json:"high_from"`
	HighTo       int     `json:"high_to"`
	Rule         string  `json:"rule"`
	Reason       string  `json:"reason"`
	Value        *string `json:"value"`
	Threshold    *string `json:"threshold"`
}

// auditLine is one line of the log, with one of its parts.
type auditLine struct {
	Seq    int        `json:"seq"`
	Drawn  *Drawn     `json:"drawn,omitempty"`
	Looked *Looked    `json:"looked,omitempty"`
	Ruling *Ruling    `json:"ruling,omitempty"`
	By     refs.Actor `json:"by"`
	At     time.Time  `json:"at"`
}

// audit is the log of the audit of one run.
type audit struct {
	id string
	Drawn
	looked map[string]auditLine // the last one about an item
	ruling *Ruling
}

func (r *Reader) audit(id string) (*audit, error) {
	lines, err := r.Lines("audit", id)
	if err != nil {
		return nil, err
	}
	out := &audit{id: id, looked: map[string]auditLine{}}
	for i, line := range lines {
		var x auditLine
		if fs.Decode(line, &x) != nil || (i == 0) != (x.Drawn != nil) {
			return nil, refs.ErrDamaged
		}
		switch {
		case x.Drawn != nil:
			out.Drawn = *x.Drawn
		case x.Looked != nil && one(x.Looked.Outcome, Correct, Wrong, coding.Undetermined):
			out.looked[x.Looked.Item] = x
		case x.Ruling != nil && out.ruling == nil:
			out.ruling = x.Ruling
		default:
			return nil, refs.ErrDamaged
		}
	}
	return out, nil
}

// audits reads those of a ruleset, in the order in which they were drawn.
func (r *Reader) audits(ruleset refs.Ref) ([]*audit, error) {
	out := []*audit{}
	err := r.runs(func(_ refs.Ref, b *Run) error {
		if b.Ruleset != ruleset {
			return nil
		}
		id, err := batchID(ruleset, b.Dataset)
		if err != nil {
			return err
		}
		a, err := r.audit(id)
		if isMissing(err) || err == nil && a.Number == 0 {
			return nil
		}
		out = append(out, a)
		return err
	})
	slices.SortFunc(out, func(a, b *audit) int { return a.Number - b.Number })
	return out, err
}

func (a *audit) outcome(item string) string {
	if x, ok := a.looked[item]; ok {
		return x.Looked.Outcome
	}
	return ""
}

func (a *audit) has(item string) bool {
	return slices.Contains(a.Random, item) || slices.ContainsFunc(a.High, func(p Picked) bool { return p.Item == item })
}

// count sums up the random items. Risky ones were chosen to find mistakes, so they
// say nothing about the rate.
func (a *audit) count(p *Policy) Ruling {
	out := Ruling{N: len(a.Random), Batches: []int{}}
	waiting := 0
	for _, item := range a.Random {
		switch a.outcome(item) {
		case Correct:
			out.Effective++
		case Wrong:
			out.Effective++
			out.Errors++
		case coding.Undetermined:
			out.Undetermined++
		default:
			waiting++
		}
	}
	switch {
	case waiting > 0:
		out.State = Pending
	case out.N == 0:
		out.State = Empty
	case out.Effective == 0:
		out.State = NoEvidence
	case big.NewRat(int64(out.Undetermined), int64(out.N)).Cmp(share(p.MaxUndetermined)) > 0:
		out.State = Unclean
	default:
		out.State = Complete
	}
	return out
}

// standard is the rate and the number of risky items that hold now.
func standard(p *Policy, policy refs.Ref, list []*audit) (rate string, high int) {
	rate, high = p.Rate, p.HighRisk.Base
	last := 0
	for _, a := range list {
		if a.Policy == policy && a.ruling != nil && a.ruling.Number > last {
			last, rate, high = a.ruling.Number, a.ruling.To, a.ruling.HighTo
		}
	}
	return rate, high
}

// rule decides about the rate once all random items of an audit were looked at.
// list has all audits of the ruleset in their order, this one among them.
func (a *audit) rule(p *Policy, moved Drift, list []*audit) Ruling {
	out := a.count(p)
	rate, high := standard(p, a.Policy, list)
	out.Drift, out.From, out.To, out.HighFrom, out.HighTo, out.Rule, out.Reason = moved, rate, rate, high, high, Hold, out.State
	for _, x := range list {
		if x.ruling != nil {
			out.Number = max(out.Number, x.ruling.Number)
		}
	}
	out.Number++
	if out.State != Complete {
		return out
	}
	found := big.NewRat(int64(out.Errors), int64(out.Effective))
	raise := func(why string, value, threshold string) Ruling {
		out.To, out.HighTo, out.Rule, out.Reason = p.RaiseTo, p.HighRisk.OnRaise, Raise, why
		if share(rate).Cmp(share(p.RaiseTo)) > 0 {
			out.To = rate
		}
		out.Value, out.Threshold = &value, &threshold
		return out
	}
	if found.Cmp(share(p.MaxError)) > 0 {
		return raise("error_rate", found.RatString(), p.MaxError)
	}
	if share(moved.Value).Cmp(share(p.MaxDrift)) > 0 {
		return raise("drift", moved.Value, p.MaxDrift)
	}
	errors, n, enough := a.clean(p, list, &out)
	value := found.RatString()
	out.Value, out.Threshold, out.Reason = &value, &p.MaxError, "few_clean_batches"
	if !enough {
		return out
	}
	upper := wilson(errors, n)
	out.Upper, out.Value = &upper, &upper
	switch {
	case !below(errors, n, share(p.MaxError)):
		out.Reason = "upper_bound_above"
	case share(p.LowerTo).Cmp(share(rate)) >= 0:
		out.Reason = "at_lowest"
	default:
		out.To, out.Rule, out.Reason = p.LowerTo, Lower, "upper_bound"
	}
	return out
}

// clean merges the last clean batches up to this one. An audit that waits or was
// not clean ends the sequence, and so does a change of the rate or the policy. One
// without any evidence is passed over. A batch that is finished after a later one
// lowers nothing: what came later is known already.
func (a *audit) clean(p *Policy, list []*audit, out *Ruling) (errors, n int, enough bool) {
	at := slices.Index(list, a)
	for _, later := range list[at+1:] {
		if later.ruling != nil {
			return 0, 0, false
		}
	}
	for i := at; i >= 0 && len(out.Batches) < p.CleanBatches; i-- {
		x := list[i]
		if x.Policy != a.Policy || x != a && (x.ruling == nil || x.ruling.State == Unclean || x.ruling.Rule != Hold) {
			break
		}
		if c := x.count(p); c.State == Complete {
			errors, n = errors+c.Errors, n+c.Effective
			out.Batches = append(out.Batches, x.Number)
		}
	}
	slices.Sort(out.Batches)
	return errors, n, len(out.Batches) == p.CleanBatches
}

// The bound is that of Wilson for 95 %, with 1.96 for the quantile.
var quantile = big.NewRat(196, 100)

// below says whether the upper bound of an error rate is at most limit, which is
// more than zero and less than one. The bound is the greater root of
// (p - errors/n)^2 = z^2 p (1-p) / n, so this needs no root and is exact.
func below(errors, n int, limit *big.Rat) bool {
	d := new(big.Rat).Sub(limit, big.NewRat(int64(errors), int64(n)))
	if d.Sign() <= 0 {
		return false
	}
	right := new(big.Rat).Mul(quantile, quantile)
	right.Mul(right, limit).Mul(right, new(big.Rat).Sub(whole, limit)).Mul(right, big.NewRat(1, int64(n)))
	return d.Mul(d, d).Cmp(right) >= 0
}

// wilson writes the bound for a reader. Nothing is decided by it.
func wilson(errors, n int) string {
	f := func(r *big.Rat) *big.Float { return new(big.Float).SetPrec(200).SetRat(r) }
	z, p, size := quantile, big.NewRat(int64(errors), int64(n)), big.NewRat(int64(n), 1)
	zz := new(big.Rat).Mul(z, z)
	share := new(big.Rat).Quo(zz, size) // z^2 / n
	under := new(big.Rat).Mul(p, new(big.Rat).Sub(whole, p))
	under.Quo(under, size).Add(under, new(big.Rat).Quo(share, new(big.Rat).Mul(big.NewRat(4, 1), size)))
	root := new(big.Float).SetPrec(200).Sqrt(f(under))
	sum := f(new(big.Rat).Add(p, new(big.Rat).Mul(share, big.NewRat(1, 2))))
	sum.Add(sum, root.Mul(root, f(z)))
	return sum.Quo(sum, f(new(big.Rat).Add(whole, share))).Text('f', 12)
}

// size is how many of n items a rate asks for.
func (p *Policy) size(rate string, n int) int {
	r := new(big.Rat).Mul(share(rate), big.NewRat(int64(n), 1))
	up := new(big.Int).Add(r.Num(), new(big.Int).Sub(r.Denom(), big.NewInt(1)))
	return min(n, max(p.MinN, int(up.Quo(up, r.Denom()).Int64())))
}

// sample draws n items without putting any back. The seed is kept, so that
// anybody can draw them again.
func sample(seed uint64, items []string, n int) []string {
	out := []string{}
	for _, i := range rand.New(rand.NewPCG(seed, 0)).Perm(len(items))[:n] {
		out = append(out, items[i])
	}
	return out
}

type DrawRequest struct {
	RequestID string   `json:"request_id"`
	Ruleset   refs.Ref `json:"ruleset"`
	Dataset   refs.Ref `json:"dataset"`
}

// Draw picks the items of a run to look at. A run is sampled once. One without any
// hits is ruled about at once.
func (s *Store) Draw(study refs.Study, by refs.Actor, q DrawRequest) error {
	seed := s.random()
	_, err := s.write(study, by, q.RequestID, "audit_draw", q, []refs.Study{q.Ruleset.Study}, func(r *Reader, tx *refs.Tx) error {
		ref, b, err := r.batch(q.Ruleset, q.Dataset)
		if err != nil {
			return err
		}
		if a, err := r.audit(ref.ID); err != nil && !isMissing(err) {
			return err
		} else if err == nil && a.Number > 0 {
			return refuse("already_drawn")
		}
		policy, p, err := r.policy(q.Ruleset)
		if err != nil {
			return err
		}
		list, err := r.audits(q.Ruleset)
		if err != nil {
			return err
		}
		rate, high := standard(p, policy, list)
		hits := []string{}
		for _, x := range b.Items {
			if x.Destination == Applied {
				hits = append(hits, x.Item)
			}
		}
		x := Drawn{Policy: policy, Number: len(list) + 1, Run: ref, Rate: rate, HighRisk: high, Hits: len(hits), Seed: strconv.FormatUint(seed, 10), Random: sample(seed, hits, p.size(rate, len(hits))), High: []Picked{}}
		if x.High, err = r.risky(b, high); err != nil {
			return err
		}
		if _, err = tx.Append("audit", ref.ID, func(seq int) any { return auditLine{Seq: seq, Drawn: &x, By: tx.By(), At: tx.At()} }); err != nil {
			return err
		}
		if len(hits) > 0 {
			return nil
		}
		a := &audit{id: ref.ID, Drawn: x, looked: map[string]auditLine{}}
		return r.conclude(tx, a, p, b, append(list, a))
	})
	return err
}

func (r *Reader) policy(ruleset refs.Ref) (refs.Ref, *Policy, error) {
	id, err := key("policy", ruleset)
	if err != nil {
		return refs.Ref{}, nil, err
	}
	o, err := r.Latest("audit_policy", id)
	if isMissing(err) {
		return refs.Ref{}, nil, refuse("no_audit_policy")
	}
	if err != nil {
		return refs.Ref{}, nil, err
	}
	x, err := refs.Read[AuditPolicy](o)
	return o.Ref, &x.Policy, err
}

// conclude writes the ruling about an audit as soon as nothing is missing for it.
func (r *Reader) conclude(tx *refs.Tx, a *audit, p *Policy, b *Run, list []*audit) error {
	if a.ruling != nil || a.count(p).State == Pending {
		return nil
	}
	own, err := r.force(r.Study, b.Ruleset)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(own.approvals, func(e Effect) bool { return e.Seq == b.EffectSeq })
	if i < 0 {
		return refs.ErrDamaged
	}
	out := a.rule(p, drift(own.approvals[i].Approval.Baseline, b.Shares), list)
	_, err = tx.Append("audit", a.id, func(seq int) any { return auditLine{Seq: seq, Ruling: &out, By: tx.By(), At: tx.At()} })
	return err
}

// risky picks the items that are most likely wrong: what an assistant named and the
// researcher accepted, then hits next to a near miss, then those that an assistant
// was unsure about, then rare labels.
func (r *Reader) risky(b *Run, most int) ([]Picked, error) {
	pool, err := r.flagged(b.Ruleset, b.Dataset)
	if err != nil {
		return nil, err
	}
	core := func(item, reason string) { pool = append(pool, Picked{Item: item, By: "core", Reason: reason}) }
	for _, item := range b.Near {
		core(item, "near")
	}
	unsure, err := r.unsure(b)
	if err != nil {
		return nil, err
	}
	for _, x := range unsure {
		core(x[0], "low_confidence:"+x[1])
	}
	rare, err := r.rare(b)
	if err != nil {
		return nil, err
	}
	for _, x := range rare {
		core(x[0], "rare:"+x[1])
	}
	return pick(pool, most), nil
}

// flagged lists the risky items of a run that the researcher wants sampled, with
// the proposal that each comes from.
func (r *Reader) flagged(ruleset, dataset refs.Ref) ([]Picked, error) {
	ids, err := r.IDs("rule_suggestion")
	if err != nil {
		return nil, err
	}
	out := []Picked{}
	for _, id := range ids {
		o, err := r.Latest("rule_suggestion", id)
		if err != nil {
			return nil, err
		}
		x, err := refs.Read[Suggestion](o)
		if err != nil {
			return nil, err
		}
		if x.Tool != FlagRisky || x.Dataset != dataset || *x.Ruleset != ruleset {
			continue
		}
		d, err := r.Standing("suggestion_adopt", o.Ref, nil)
		if err != nil {
			return nil, err
		}
		if d == nil || d.Kind != "suggestion_adopt" {
			continue
		}
		var items []string
		if err = json.Unmarshal(d.Value, &items); err != nil {
			return nil, refs.ErrDamaged
		}
		_, c, err := r.proposal(o.Ref)
		if err != nil {
			return nil, err
		}
		for _, risk := range c.Risks {
			if slices.Contains(items, risk.Item) {
				out = append(out, Picked{Item: risk.Item, By: "assistant", Reason: risk.Reason, Suggestion: &o.Ref})
			}
		}
	}
	return out, nil
}

// pick takes the first ones, each item once.
func pick(pool []Picked, most int) []Picked {
	out, have := []Picked{}, map[string]bool{}
	for _, x := range pool {
		if len(out) < most && !have[x.Item] {
			have[x.Item], out = true, append(out, x)
		}
	}
	return out
}

// unsure lists the hits for which an assistant suggested a label with a low
// confidence, the lowest first. A suggestion that nobody has opened is left out:
// that an item is picked would tell about it.
func (r *Reader) unsure(b *Run) ([][2]string, error) {
	cards, err := r.Cards(b.Dataset)
	if err != nil {
		return nil, err
	}
	low := map[string]string{}
	for _, c := range cards {
		if c.Withheld || c.Tool != coding.SuggestLabel {
			continue
		}
		x, err := load[coding.Suggestion](r, "coding_suggestion", c.Suggestion)
		if err != nil {
			return nil, err
		}
		if old, ok := low[c.Item]; x.Definition == b.Definition && (!ok || share(c.Proposal.Confidence).Cmp(share(old)) < 0) {
			low[c.Item] = c.Proposal.Confidence
		}
	}
	out := [][2]string{}
	for _, p := range b.Items {
		if c, ok := low[p.Item]; ok && p.Destination == Applied {
			out = append(out, [2]string{p.Item, c})
		}
	}
	slices.SortFunc(out, func(a, b [2]string) int { return cmp.Or(share(a[1]).Cmp(share(b[1])), strings.Compare(a[0], b[0])) })
	return out, nil
}

// rare lists the hits by how seldom their rarest label is in the run.
func (r *Reader) rare(b *Run) ([][2]string, error) {
	labels, n := map[string][]string{}, map[string]int{}
	err := r.given(b, func(item string, l coding.Labels) {
		labels[item] = l.IDs()
		for _, id := range l.IDs() {
			n[id]++
		}
	})
	out := [][2]string{}
	for item, list := range labels {
		out = append(out, [2]string{item, slices.MinFunc(list, func(a, b string) int { return cmp.Or(n[a]-n[b], strings.Compare(a, b)) })})
	}
	slices.SortFunc(out, func(a, b [2]string) int {
		return cmp.Or(n[a[1]]-n[b[1]], strings.Compare(a[1], b[1]), strings.Compare(a[0], b[0]))
	})
	return out, err
}

// given calls each with the labels that a run gave an item, whatever became of them
// since.
func (r *Reader) given(b *Run, each func(item string, l coding.Labels)) error {
	l, err := r.Log(b.Dataset)
	if err != nil {
		return err
	}
	for _, e := range l.Events {
		if e.Type != coding.AppliedEvent {
			continue
		}
		var x coding.Applied
		if err = json.Unmarshal(e.Body, &x); err != nil {
			return refs.ErrDamaged
		}
		if x.Ruleset == b.Ruleset {
			each(e.Item, x.Claims)
		}
	}
	return nil
}

type LookRequest struct {
	RequestID string   `json:"request_id"`
	Ruleset   refs.Ref `json:"ruleset"`
	Dataset   refs.Ref `json:"dataset"`
	Looked
}

// Look records what the researcher finds about an item of an audit. The last of the
// random ones brings the ruling, after which they stay as they are.
func (s *Store) Look(study refs.Study, by refs.Actor, q LookRequest) error {
	_, err := s.write(study, by, q.RequestID, "audit_look", q, []refs.Study{q.Ruleset.Study}, func(r *Reader, tx *refs.Tx) error {
		ref, b, err := r.batch(q.Ruleset, q.Dataset)
		if err != nil {
			return err
		}
		list, err := r.audits(q.Ruleset)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(list, func(a *audit) bool { return a.id == ref.ID })
		if i < 0 {
			return refuse("not_drawn")
		}
		a := list[i]
		if !a.has(q.Item) {
			return refuse("not_in_sample")
		}
		if !one(q.Outcome, Correct, Wrong, coding.Undetermined) {
			return invalid("outcome")
		}
		if q.Outcome != Correct && blank(q.Reason) {
			return refuse("reason_missing")
		}
		if a.ruling != nil && slices.Contains(a.Random, q.Item) {
			return refuse("already_ruled")
		}
		if a.looked[q.Item].Seq != q.Prev {
			return refs.ErrConflict
		}
		p, err := load[AuditPolicy](r, "audit_policy", a.Policy)
		if err != nil {
			return err
		}
		line := auditLine{Looked: &q.Looked, By: tx.By(), At: tx.At()}
		if line.Seq, err = tx.Append("audit", ref.ID, func(seq int) any { line.Seq = seq; return line }); err != nil {
			return err
		}
		a.looked[q.Item] = line
		return r.conclude(tx, a, &p.Policy, b, list)
	})
	return err
}

// Tally sums up one of the two lists of an audit.
type Tally struct {
	N            int `json:"n"`
	Correct      int `json:"correct"`
	Errors       int `json:"errors"`
	Undetermined int `json:"undetermined"`
	Waiting      int `json:"waiting"`
}

// Sampled is an item of an audit with the labels that it got.
type Sampled struct {
	Item   string        `json:"item"`
	Labels coding.Labels `json:"labels"`
	Rules  []refs.Ref    `json:"rules"`
	Looked *Looked       `json:"looked"`
	Seq    int           `json:"seq"` // that the next word about it has to name
}

// Audit is the state of an audit. The two lists name their items, and each item is
// there once.
type Audit struct {
	Drawn
	State  string    `json:"state"`
	Tally  Tally     `json:"tally"` // of the random items
	Risky  Tally     `json:"risky_tally"`
	Items  []Sampled `json:"items"`
	Ruling *Ruling   `json:"ruling"`
}

func (a *audit) tally(items []string) Tally {
	out := Tally{N: len(items)}
	for _, item := range items {
		*map[string]*int{Correct: &out.Correct, Wrong: &out.Errors, coding.Undetermined: &out.Undetermined, "": &out.Waiting}[a.outcome(item)]++
	}
	return out
}

// Audit shows the sample of a run.
func (s *Store) Audit(study refs.Study, by refs.Actor, ruleset, dataset refs.Ref) (out *Audit, err error) {
	err = s.show(study, by, []refs.Study{ruleset.Study}, func(r *Reader) (answer, error) {
		ref, b, err := r.batch(ruleset, dataset)
		if err != nil {
			return answer{}, err
		}
		a, err := r.audit(ref.ID)
		if err != nil {
			return answer{}, err
		}
		if a.Number == 0 {
			return answer{}, refuse("not_drawn")
		}
		p, err := load[AuditPolicy](r, "audit_policy", a.Policy)
		if err != nil {
			return answer{}, err
		}
		risky := []string{}
		for _, x := range a.High {
			risky = append(risky, x.Item)
		}
		out = &Audit{Drawn: a.Drawn, State: a.count(&p.Policy).State, Tally: a.tally(a.Random), Risky: a.tally(risky), Items: []Sampled{}, Ruling: a.ruling}
		labels := map[string]coding.Labels{}
		if err = r.given(b, func(item string, l coding.Labels) { labels[item] = l }); err != nil {
			return answer{}, err
		}
		items := slices.Clone(a.Random)
		for _, item := range risky {
			if !slices.Contains(items, item) {
				items = append(items, item)
			}
		}
		rules := map[string][]refs.Ref{}
		for _, x := range b.Items {
			rules[x.Item] = x.Rules
		}
		for _, item := range items {
			line := a.looked[item]
			out.Items = append(out.Items, Sampled{item, labels[item], rules[item], line.Looked, line.Seq})
		}
		return answer{dataset, b.Definition, ruleset, items}, nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
