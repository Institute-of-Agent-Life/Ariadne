package verify

import (
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Origin says what made this worth confirming. It keeps the runs that were
// explored, so that nobody can call their data new.
type Origin struct {
	Exploration []refs.Ref `json:"exploration"`
	Branch      string     `json:"branch"`
	Reason      string     `json:"reason"`
}

// Arm is one reasonable way to analyse the data, with its own simulation.
type Arm struct {
	ID               string    `json:"id"`
	Analysis         *refs.Ref `json:"analysis"`
	SimulationResult *refs.Ref `json:"simulation_result"`
}

const (
	Mechanical = "mechanical"
	Judgment   = "judgment"
)

type Test struct {
	Metric string `json:"metric"`
	Op     string `json:"op"`
	Value  Number `json:"value"`
}

// Number is a number as it was written. An empty one is missing, and stays so when it
// is stored and read again: a json.Number would come back as zero.
type Number string

func (n Number) MarshalJSON() ([]byte, error) {
	if n == "" {
		return []byte("null"), nil
	}
	return json.Marshal(json.Number(n))
}

func (n *Number) UnmarshalJSON(b []byte) error {
	var x json.Number
	err := json.Unmarshal(b, &x)
	*n = Number(x)
	return err
}

// Criterion says beforehand which evidence would change the conclusion.
type Criterion struct {
	ID          string `json:"id"`
	Arm         string `json:"arm"`
	Comparison  string `json:"comparison"`
	Kind        string `json:"kind"`
	Test        *Test  `json:"test"`
	Evidence    string `json:"evidence"`
	WouldChange string `json:"would_change"`
}

type Data struct {
	Snapshot   *refs.Ref `json:"snapshot"`
	PublishedN int       `json:"published_n"`
}

type Caps struct {
	Attempts   int   `json:"attempts"`
	CostMicros int64 `json:"cost_micros"`
	Minutes    int   `json:"minutes"`
}

// Required names the seats of one round whose judgments have to be in.
type Required struct {
	Round refs.Ref `json:"round"`
	Seats []string `json:"seats"`
}

// Rule says when the results are shown.
type Rule struct {
	When        string     `json:"when"`
	At          *time.Time `json:"at"`
	Required    []Required `json:"required"`
	Absent      string     `json:"absent"`
	AbsentAfter *time.Time `json:"absent_after"`
}

const (
	allJudged    = "all_judged"
	atTime       = "at"
	manual       = "manual"
	wait         = "wait"
	proceedAfter = "proceed_after"
)

// Assignment fixes how groups will be drawn when nobody has been assigned yet.
// Together with the list of units it leaves nothing to choose.
type Assignment struct {
	Method string    `json:"method"`
	Unit   string    `json:"unit"`
	Seed   [2]uint64 `json:"seed"`
	Ratio  []int     `json:"ratio"`
}

// BySeed is the only method there is, which design.Assign carries out.
const BySeed = "by_seed"

// draws reports whether a launch was drawn as it was fixed beforehand.
func (a Assignment) draws(l design.Assignment) bool {
	return a.Method == BySeed && a.Unit == l.Unit && a.Seed == l.Seed && slices.Equal(ratio(a.Ratio), ratio(l.Ratio))
}

// ratio leaves out one that makes all groups equal, as no ratio does too.
func ratio(r []int) []int {
	if len(r) > 0 && !slices.ContainsFunc(r, func(n int) bool { return n != r[0] }) {
		return nil
	}
	return r
}

// Draft is what the researcher writes. It may lack things until it is locked.
type Draft struct {
	Schema           string      `json:"schema"`
	Origin           Origin      `json:"origin"`
	Hypothesis       *refs.Ref   `json:"hypothesis"`
	Design           *refs.Ref   `json:"design"`
	Arms             []Arm       `json:"arms"`
	StopRule         string      `json:"stop_rule"`
	RevisionCriteria []Criterion `json:"revision_criteria"`
	Data             Data        `json:"data"`
	Caps             Caps        `json:"caps"`
	Reveal           Rule        `json:"reveal"`
	Launch           *refs.Ref   `json:"launch"`
	Received         *refs.Ref   `json:"received"`
	Assignment       *Assignment `json:"assignment"`
}

// Overlap is a batch of units that were seen before. Decision is the one with
// which the researcher went on knowingly.
type Overlap struct {
	Source   refs.Ref  `json:"source"`
	Domain   refs.Ref  `json:"domain"`
	Count    int       `json:"count"`
	Decision *refs.Ref `json:"decision"`
}

// Wrong is a run that turned out to use the wrong version. It stays as it is.
type Wrong struct {
	Protocol refs.Ref `json:"protocol"`
	Slot     string   `json:"slot"`
	Run      string   `json:"run"`
	Reason   string   `json:"reason"`
}

// Protocol is one version. The core adds what the researcher cannot claim: the
// units that were seen, and the locked version that this one amends.
type Protocol struct {
	Draft
	PilotOverlap []Overlap `json:"pilot_overlap"`
	Amends       *refs.Ref `json:"amends"`
	Corrects     *Wrong    `json:"corrects"`
}

func (p Protocol) arm(id string) *Arm {
	i := slices.IndexFunc(p.Arms, func(a Arm) bool { return a.ID == id })
	if i < 0 {
		return nil
	}
	return &p.Arms[i]
}

type SaveRequest struct {
	design.Head
	Draft
}

type Saved struct {
	ID             string `json:"id"`
	Version        int    `json:"version"`
	ProtocolSHA256 string `json:"protocol_sha256"`
}

func name(h design.Head, kind string) string {
	if h.ID != "" || h.BaseVersion != 0 {
		return h.ID
	}
	return kind + "-" + fs.Hash([]byte(h.RequestID))[:16]
}

// Save stores a version of a protocol. It may be incomplete, but not wrong.
func (s *Store) Save(study refs.Study, by refs.Actor, q SaveRequest) (Saved, error) {
	return s.save(study, by, q.Head, "save", q, func(*op) (Protocol, error) { return Protocol{Draft: q.Draft}, nil })
}

func (s *Store) save(study refs.Study, by refs.Actor, h design.Head, what string, body any, content func(*op) (Protocol, error)) (Saved, error) {
	id := name(h, "protocol")
	if !protocolID.MatchString(id) {
		return Saved{}, invalid("id")
	}
	r, err := s.write(study, by, h.RequestID, what, body, func(o *op) error {
		p, err := content(o)
		if err != nil {
			return err
		}
		return o.save(id, h.BaseVersion, p)
	})
	if err != nil {
		return Saved{}, err
	}
	p, ref, err := output[Protocol](r, "protocol")
	if err != nil {
		return Saved{}, err
	}
	return answer(s, study, func(o *op) (Saved, error) {
		sha, err := o.seal(p)
		if err != nil {
			return Saved{}, err
		}
		return Saved{ref.ID, ref.Version, sha}, nil
	})
}

// seal is the digest of what may be seen of a protocol.
func (o *op) seal(p Protocol) (string, error) {
	x, err := o.project(p)
	if err != nil {
		return "", err
	}
	return digest(x)
}

func (o *op) save(id string, base int, p Protocol) error {
	last, err := o.latest(id)
	if err != nil {
		return err
	}
	if last != base {
		return ErrVersion
	}
	if p.Amends, err = o.locked(id, last); err != nil {
		return err
	}
	if err = o.wellFormed(&p); err != nil {
		return err
	}
	if p.Corrects == nil && last > 0 {
		x, err := o.state(id, last)
		if err != nil {
			return err
		}
		if x.phase == Drafted {
			p.Corrects = x.p.Corrects // what the core said about a draft stays with it
		}
	}
	if p.Corrects != nil {
		if err = o.corrects(p); err != nil {
			return err
		}
	}
	x, err := o.independence(p, p.Arms, nil)
	if err != nil {
		return err
	}
	p.PilotOverlap = x.overlaps()
	ref, err := o.put("protocol", id, base, p)
	if err != nil {
		return err
	}
	// Its digest covers the one of the snapshot.
	return o.hide(ref)
}

// latest is the number of versions, and zero for a new protocol. The token of a
// version stays when the version is lost.
func (o *op) latest(id string) (int, error) {
	x, err := o.Latest("protocol", id)
	if err != nil && !errors.Is(err, refs.ErrNotFound) {
		return 0, err
	}
	n := x.Ref.Version
	named, err := o.named("protocol")
	if err != nil {
		return 0, err
	}
	if slices.ContainsFunc(named, func(r refs.Ref) bool { return r.ID == id && r.Version > n }) {
		return 0, refs.ErrDamaged
	}
	return n, nil
}

// protocols lists the protocols of the study.
func (o *op) protocols() ([]string, error) {
	ids, err := o.IDs("protocol")
	if err != nil {
		return nil, err
	}
	named, err := o.named("protocol")
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(named, func(r refs.Ref) bool { return !slices.Contains(ids, r.ID) }) {
		return nil, refs.ErrDamaged
	}
	return ids, nil
}

// locked finds the last version up to n that was locked.
func (o *op) locked(id string, n int) (*refs.Ref, error) {
	for ; n > 0; n-- {
		x, err := o.state(id, n)
		if err != nil {
			return nil, err
		}
		if x.lock != nil {
			return &x.ref, nil
		}
	}
	return nil, nil
}

func (o *op) protocol(id string, version int) (Protocol, refs.Ref, error) {
	named, err := o.named("protocol")
	if err != nil {
		return Protocol{}, refs.Ref{}, err
	}
	x, err := o.Version("protocol", id, version)
	// Its token knows of every version that there was, and with which content.
	if (err == nil || errors.Is(err, refs.ErrNotFound)) && slices.ContainsFunc(named, func(r refs.Ref) bool { return r.ID == id && r.Version == version && r != x.Ref }) {
		err = refs.ErrDamaged
	}
	if err != nil {
		return Protocol{}, refs.Ref{}, err
	}
	p, err := refs.Read[Protocol](x)
	if err != nil {
		return Protocol{}, refs.Ref{}, err
	}
	return p, x.Ref, nil
}

// wellFormed refuses what could never be locked, and references that lead
// nowhere. It fills in the lists that were left out.
func (o *op) wellFormed(p *Protocol) error {
	if p.Schema != "ariadne.protocol/v1" {
		return invalid("schema")
	}
	p.Origin.Exploration = append([]refs.Ref{}, p.Origin.Exploration...)
	p.Arms = append([]Arm{}, p.Arms...)
	p.RevisionCriteria = append([]Criterion{}, p.RevisionCriteria...)
	p.Reveal.Required = append([]Required{}, p.Reveal.Required...)
	names := map[string]bool{}
	for _, a := range p.Arms {
		if !partID.MatchString(a.ID) || names[a.ID] {
			return invalid("arms." + a.ID)
		}
		names[a.ID] = true
	}
	if len(p.Arms) > 2 {
		return invalid("arms")
	}
	names = map[string]bool{}
	for _, k := range p.RevisionCriteria {
		if !partID.MatchString(k.ID) || names[k.ID] {
			return invalid("revision_criteria." + k.ID)
		}
		names[k.ID] = true
	}
	if p.Caps.Attempts < 0 || p.Caps.CostMicros < 0 || p.Caps.Minutes < 0 || p.Caps.Minutes > maxMinutes || p.Data.PublishedN < 0 {
		return invalid("caps, data.published_n")
	}
	return o.resolves(p.links())
}

// link is a reference and the kind of object that it has to lead to.
type link struct {
	ref   *refs.Ref
	kind  string
	field string
}

func (p Protocol) links() []link {
	out := []link{{p.Hypothesis, "hypothesis", "hypothesis"}, {p.Design, "design", "design"}, {p.Data.Snapshot, "snapshot", "data.snapshot"},
		{p.Launch, "launch", "launch"}, {p.Received, "received", "received"}}
	for i := range p.Origin.Exploration {
		out = append(out, link{&p.Origin.Exploration[i], "run", "origin.exploration"})
	}
	for _, a := range p.Arms {
		out = append(out, link{a.Analysis, "analysis", "arms." + a.ID + ".analysis"}, link{a.SimulationResult, "simulation_result", "arms." + a.ID + ".simulation_result"})
	}
	for i := range p.Reveal.Required {
		out = append(out, link{&p.Reveal.Required[i].Round, "round", "reveal.required"})
	}
	return out
}

func (o *op) resolves(links []link) error {
	for _, l := range links {
		if l.ref == nil {
			continue
		}
		if l.ref.Kind != l.kind {
			return invalid(l.field)
		}
		if _, err := o.Resolve(*l.ref); err != nil {
			return err
		}
	}
	return nil
}

// maxMinutes keeps the time of publication within what the clock can hold.
const maxMinutes = 60 * 24 * 366

// Rules says whether a rule of exclusion is still a draft.
type Rules interface {
	Draft(v *refs.View, rule refs.Ref) (bool, error)
}

// lacks lists what keeps a version from being locked.
func (o *op) lacks(p Protocol, version int) ([]string, error) {
	out := []string{}
	need := func(ok bool, code string) {
		if !ok {
			out = append(out, code)
		}
	}
	need(!blank(p.Origin.Branch) && !blank(p.Origin.Reason), "origin")
	need(p.Hypothesis != nil, "hypothesis")
	need(!blank(p.StopRule), "stop_rule")
	need(p.Data.Snapshot != nil, "data.snapshot")
	need(p.Data.PublishedN > 0, "data.published_n")
	need(p.Caps.Attempts > 0 && p.Caps.Minutes > 0, "caps")
	need(len(p.Arms) > 0, "arms")
	known := map[string][]string{} // the comparisons of each arm
	for _, a := range p.Arms {
		reasons, comparisons, err := o.lacking(p, a)
		if err != nil {
			return nil, err
		}
		out, known[a.ID] = append(out, reasons...), comparisons
	}
	need(len(p.RevisionCriteria) > 0, "revision_criteria")
	for _, k := range p.RevisionCriteria {
		need(k.complete() && slices.Contains(known[k.Arm], k.Comparison), "revision_criteria."+k.ID)
	}
	ok, err := o.determined(p.Reveal)
	if err != nil {
		return nil, err
	}
	need(ok, "reveal")
	reasons, err := o.launching(p, version, p.Launch, p.Received)
	if err != nil {
		return nil, err
	}
	a := p.Assignment
	need(p.Design == nil || p.Launch != nil || a != nil && a.Method == BySeed && !blank(a.Unit), "assignment")
	return append(out, reasons...), nil
}

// lacking checks one arm and lists the comparisons that its analysis reports.
func (o *op) lacking(p Protocol, a Arm) (out, comparisons []string, err error) {
	if a.Analysis == nil {
		return []string{"analysis." + a.ID}, nil, nil
	}
	x, err := o.Analysis(*a.Analysis)
	if err != nil {
		return nil, nil, err
	}
	comparisons = []string{primary}
	for _, c := range x.Comparisons {
		comparisons = append(comparisons, c.ID)
	}
	if !same(x.Design, p.Design) {
		out = append(out, "analysis_of_another_design."+a.ID)
	}
	for _, rule := range x.Exclusions {
		if o.store.Rules == nil {
			return nil, nil, design.ErrNotWired
		}
		draft, err := o.store.Rules.Draft(o.View, rule)
		if err != nil {
			return nil, nil, err
		}
		if draft {
			out = append(out, "rule_is_a_draft."+rule.ID)
		}
	}
	if a.SimulationResult == nil {
		return append(out, "simulation_result."+a.ID), comparisons, nil
	}
	if o.store.Design.Simulated == nil {
		return nil, nil, design.ErrNotWired
	}
	sim, err := o.store.Design.Simulated.At(o.Reader, *a.SimulationResult)
	switch {
	case errors.Is(err, design.ErrNoSimulation):
		out = append(out, "simulation_result."+a.ID)
	case err != nil:
		return nil, nil, err
	case sim.Analysis != *a.Analysis:
		out = append(out, "simulation_of_another_analysis."+a.ID)
	case sim.Verdict != "pass":
		out = append(out, "simulation_not_passed."+a.ID)
	}
	return out, comparisons, nil
}

const primary = "primary"

func (k Criterion) complete() bool {
	if blank(k.Evidence) || blank(k.WouldChange) {
		return false
	}
	if k.Kind == Judgment {
		return k.Test == nil
	}
	if k.Kind != Mechanical || k.Test == nil {
		return false
	}
	_, ok := exact(k.Test.Value)
	return ok && slices.Contains(metrics, k.Test.Metric) && slices.Contains([]string{"<", "<=", ">", ">="}, k.Test.Op)
}

var metrics = []string{"estimate", "se", "ci_low", "ci_high", "n"}

// exact reads a number as it was written. One that a float cannot tell from zero
// or infinity would cost too much to hold.
func exact(n Number) (*big.Rat, bool) {
	f, err := json.Number(n).Float64()
	if err != nil || len(n) > 40 || math.IsInf(f, 0) {
		return nil, false
	}
	if mantissa, _, _ := strings.Cut(strings.ToLower(string(n)), "e"); f == 0 {
		return new(big.Rat), !strings.ContainsAny(mantissa, "123456789")
	}
	return new(big.Rat).SetString(string(n))
}

// determined reports whether everybody can tell from the rule when it is met.
func (o *op) determined(r Rule) (bool, error) {
	ok := slices.Contains([]string{allJudged, atTime, manual}, r.When) && slices.Contains([]string{wait, proceedAfter}, r.Absent) &&
		(r.When == atTime) == (r.At != nil) && (r.Absent == proceedAfter) == (r.AbsentAfter != nil) && (r.When != allJudged || len(r.Required) > 0)
	named := []refs.Ref{}
	for _, q := range r.Required {
		x, err := o.round(q.Round)
		if err != nil {
			return false, err
		}
		seats := slices.Clone(q.Seats)
		slices.Sort(seats)
		ok = ok && len(seats) > 0 && len(slices.Compact(seats)) == len(q.Seats) && !slices.Contains(named, q.Round) &&
			!slices.ContainsFunc(q.Seats, func(seat string) bool { return !slices.Contains(x.Seats, seat) })
		named = append(named, q.Round)
	}
	return ok, nil
}

// launching checks who was assigned to what in a version, as far as it is given.
func (o *op) launching(p Protocol, version int, launch, received *refs.Ref) ([]string, error) {
	out := []string{}
	if launch != nil {
		l, err := o.Launch(*launch)
		if err != nil {
			return nil, err
		}
		a := p.Assignment
		if p.Design == nil || l.Design != *p.Design || l.Analysis == nil || !slices.ContainsFunc(p.Arms, func(x Arm) bool { return same(x.Analysis, l.Analysis) }) ||
			a != nil && !a.draws(l.Assignment) {
			out = append(out, "launch")
		}
	}
	if received != nil {
		r, err := o.Received(*received)
		if err != nil {
			return nil, err
		}
		if launch == nil || r.Launch != *launch || r.ProtocolVersion != version {
			out = append(out, "received")
		}
	}
	return out, nil
}
