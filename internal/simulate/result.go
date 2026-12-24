package simulate

import (
	"errors"
	"maps"
	"math"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const (
	Pass         = "pass"
	Fail         = "fail"
	Inconclusive = "inconclusive"
	ReportOnly   = "report_only"
)

// Why a stream stopped. The caps on cost and time end the whole plan.
const (
	stopPrecision = "precision"
	stopFixed     = "fixed"
	stopInvalid   = "invalid"
	stopReps      = "cap"
	stopCost      = "cost"
	stopMinutes   = "minutes"
)

// Lost counts the replicates that gave no usable estimate, by how they ended.
type Lost struct {
	Failed     int `json:"failed"`
	TimedOut   int `json:"timed_out"`
	NoEstimate int `json:"no_estimate"`
}

// Outcome is what became of one scenario. The numbers are there only when enough
// replicates were run to judge it. CI is the interval of the share that decides:
// of rejections, of coverage, or of the replicates that went wrong as expected.
type Outcome struct {
	ID       string         `json:"id"`
	Kind     string         `json:"kind"`
	Gate     bool           `json:"gate"`
	Stop     string         `json:"stop"`
	Reps     int            `json:"reps"`
	Valid    int            `json:"valid"`
	Lost     Lost           `json:"lost"`
	Classes  map[string]int `json:"classes"`
	Power    *float64       `json:"power"`
	MCSE     *float64       `json:"mc_se"`
	Bias     *float64       `json:"bias"`
	BiasSE   *float64       `json:"bias_se"`
	Coverage *float64       `json:"coverage"`
	Share    *float64       `json:"share"`
	CI       *[2]float64    `json:"ci"`
	Basis    Basis          `json:"basis"`
	Verdict  string         `json:"verdict"`
}

// Cell adds to the counts of the design why the replicates stopped.
type Cell struct {
	design.SimCell
	Reps int    `json:"reps"`
	Lost Lost   `json:"lost"`
	Stop string `json:"stop"`
}

// Earlier is a former version of the plan whose replicates are part of this
// result, with their number and cost, and how the streams of that version ended. A
// version that was interrupted has no stops.
type Earlier struct {
	Plan       refs.Ref          `json:"plan"`
	CostMicros int64             `json:"cost_micros"`
	Reps       map[string]int    `json:"reps"`
	Stops      map[string]string `json:"stops"`
}

// Result is what a plan came to. It holds no time and no name of a run, so an
// interrupted simulation ends with the same bytes as one that ran through.
type Result struct {
	Simulated  bool      `json:"simulated"`
	Analysis   refs.Ref  `json:"analysis"`
	Plan       refs.Ref  `json:"plan"`
	Generator  string    `json:"generator"`
	Binding    string    `json:"binding"`
	Scenarios  []Outcome `json:"scenarios"`
	Cells      []Cell    `json:"cells"`
	CostMicros int64     `json:"cost_micros"`
	Earlier    []Earlier `json:"earlier"`
	Verdict    string    `json:"verdict"`
}

// tally counts the replicates of a stream in their order.
type tally struct {
	x         *setup
	stream    stream
	floor     int // the last replicate of former versions
	reps      int
	valid     int
	hits      int // rejections, expected faults or mechanisms that were recognized
	wrong     int // mechanisms that were taken for another one
	covered   int
	estimates []float64
	lost      Lost
	classes   map[string]int
}

func (x *setup) tally(s stream, reps map[int]Rep) *tally {
	t := &tally{x: x, stream: s, classes: map[string]int{}}
	for rep, r := range reps {
		if r.Source != x.ref {
			t.floor = max(t.floor, rep)
		}
	}
	return t
}

// maxClasses is how many names of errors a result lists. The rest is one more.
const maxClasses = 100

func (t *tally) add(r Rep) {
	t.reps++
	switch r.Outcome {
	case Estimated:
		t.valid++
	case Failed:
		t.lost.Failed++
	case TimedOut:
		t.lost.TimedOut++
	default:
		t.lost.NoEstimate++
	}
	if r.Outcome != Estimated {
		if _, known := t.classes[r.Class]; !known && len(t.classes) >= maxClasses {
			r.Class = "other"
		}
		t.classes[r.Class]++
	}
	if t.stream.scenario == nil {
		t.recognize(r)
		return
	}
	e := t.stream.scenario.Expected
	hit := false
	switch e.Mode {
	case "fails":
		hit = r.Outcome == Failed && r.Class == *e.Class
	case "flags":
		hit = slices.Contains(r.Flags, *e.Flag)
	case "biased":
		hit = r.Outcome == Estimated && (*e.Sign == "positive" && r.Terms[0].Estimate > t.stream.truth || *e.Sign == "negative" && r.Terms[0].Estimate < t.stream.truth)
	default:
		if r.Outcome == Estimated {
			m := r.Terms[0]
			hit = t.x.rejects(m)
			t.estimates = append(t.estimates, m.Estimate)
			if m.CI[0] <= t.stream.truth && t.stream.truth <= m.CI[1] {
				t.covered++
			}
		}
	}
	if hit {
		t.hits++
	}
}

// rejects applies the main test of the analysis. A test of equivalence rejects
// when both of its sides do.
func (x *setup) rejects(m Term) bool {
	p := x.analysis.Primary
	direction := p.Direction
	if p.Sides == 2 {
		direction = "two_sided"
	}
	sign := x.quantiles.classify(m, x.alpha, direction, x.bounds)
	return x.bounds != nil && sign == "0" || x.bounds == nil && sign != ""
}

// recognize compares the signs of all observations that differ with what the
// design expects of each mechanism.
func (t *tally) recognize(r Rep) {
	if r.Outcome != Estimated {
		return
	}
	signs := map[string]string{}
	for _, o := range t.x.reading.Observations {
		if o.Kind != "differs" {
			continue
		}
		i := slices.IndexFunc(r.Terms, func(m Term) bool { return m.Term == o.Rule.ReportTerm })
		if i < 0 || o.Rule.Alpha == nil {
			return
		}
		alpha, _ := o.Rule.Alpha.Float64()
		signs[o.Members[0]] = t.x.quantiles.classify(r.Terms[i], alpha, o.Rule.Direction, limits(o.Rule.Equivalence))
	}
	switch t.x.reading.Judge(signs) {
	case t.stream.mechanism:
		t.hits++
	case "":
	default:
		t.wrong++
	}
}

// ended says whether a stream is finished, and why. It is asked after whole
// batches only and never looks at which way the results point. What former versions
// ran is all used before the first look, or a new target could drop a part of it.
func (t *tally) ended() string {
	if t.reps%batch != 0 || t.reps < t.floor {
		return ""
	}
	p := t.x.plan
	enough := t.valid >= max(atLeast, p.Precision.MinValid)
	switch s := t.stream.scenario; {
	case s != nil && s.Expected.Mode != "estimates":
		if t.reps >= fixed {
			return stopFixed
		}
	case t.valid == 0 && t.reps >= hopeless:
		return stopInvalid
	case enough && s == nil:
		return stopFixed
	case enough:
		share := float64(t.hits+1) / float64(t.valid+2)
		if math.Sqrt(share*(1-share)/float64(t.valid+2)) <= t.x.precision {
			return stopPrecision
		}
	}
	if t.reps+batch > min(most, p.Caps.Reps) {
		return stopReps
	}
	return ""
}

func (t *tally) outcome(stop string) Outcome {
	s := t.stream.scenario
	o := Outcome{ID: s.ID, Kind: s.Kind, Gate: *s.Gate, Stop: stop, Reps: t.reps, Valid: t.valid, Lost: t.lost, Classes: t.classes, Basis: t.stream.basis, Verdict: Inconclusive}
	switch {
	case stop == stopFixed:
		ci, share := interval(t.hits, t.reps), float64(t.hits)/float64(t.reps)
		o.CI, o.Share = &ci, &share
		if ci[0] >= t.stream.share {
			o.Verdict = Pass
		} else if ci[1] < t.stream.share {
			o.Verdict = Fail
		}
	case stop == stopInvalid:
		o.Verdict = Fail
	case stop == stopPrecision:
		t.judge(&o)
	}
	if !o.Gate {
		o.Verdict = ReportOnly
	}
	return o
}

// judge decides once, on all replicates.
func (t *tally) judge(o *Outcome) {
	n := float64(t.valid)
	power := float64(t.hits) / n
	mcse := math.Sqrt(power * (1 - power) / n)
	bias, biasSE, unbiased := deviation(t.estimates, t.stream.truth)
	coverage := float64(t.covered) / n
	o.Power, o.MCSE, o.Bias, o.BiasSE, o.Coverage = &power, &mcse, &bias, &biasSE, &coverage
	var ci [2]float64
	good := false
	if o.Kind == "null_effect" {
		// A test of equivalence may reject less often than its level at a bound.
		ci = interval(t.hits, t.valid)
		good = ci[0] <= t.x.alpha && (t.x.bounds != nil || t.x.alpha <= ci[1])
	} else {
		ci = interval(t.covered, t.valid)
		good = ci[0] <= t.x.level && t.x.level <= ci[1] && unbiased
	}
	o.CI, o.Verdict = &ci, Fail
	if good && float64(t.reps-t.valid)/float64(t.reps) <= t.x.invalid {
		o.Verdict = Pass
	}
}

func (t *tally) cell(stop string) Cell {
	s := t.stream
	c := Cell{design.SimCell{Condition: s.condition, Mechanism: s.mechanism, Valid: t.valid, Right: t.hits, Wrong: t.wrong,
		Undecided: t.valid - t.hits - t.wrong, CI: interval(t.hits, t.valid), Threshold: "undecided"}, t.reps, t.lost, stop}
	if t.valid > 0 {
		c.Rate = float64(t.hits) / float64(t.valid)
	}
	// Too few replicates decide nothing, whichever way they point.
	if stop == stopFixed && c.CI[0] > t.x.least {
		c.Threshold = "above"
	} else if stop == stopFixed && c.CI[1] < t.x.least {
		c.Threshold = "below"
	}
	return c
}

// overall is the only rule for the verdict of a plan.
func overall(list []Outcome, cut bool) string {
	covered := map[string]bool{}
	open := cut
	for _, o := range list {
		if !o.Gate {
			continue
		}
		if o.Verdict == Fail {
			return Fail
		}
		covered[o.Kind] = true
		open = open || o.Verdict != Pass
	}
	for _, kind := range required {
		open = open || !covered[kind]
	}
	if open {
		return Inconclusive
	}
	return Pass
}

// conclude makes the result out of the replicates and the account alone. Halt is
// the cap that ended the plan, if one did.
func (x *setup) conclude(logs map[string]map[int]Rep, used *total, halt string) (Result, error) {
	out := Result{Simulated: true, Analysis: x.plan.Analysis, Plan: x.ref, Generator: version, Binding: x.binding,
		Scenarios: []Outcome{}, Cells: []Cell{}, Earlier: []Earlier{}}
	cut := false
	former := map[int]*Earlier{}
	for _, st := range x.streams {
		reps := logs[st.key]
		t, stop := x.tally(st, reps), ""
		for {
			r, ok := reps[t.reps+1]
			if stop = t.ended(); stop != "" || !ok {
				break
			}
			price, ok := used.prices[st.key][r.Rep]
			if !ok {
				return out, refs.ErrDamaged
			}
			out.CostMicros += price.micros
			if v := r.Source.Version; r.Source != x.ref {
				if former[v] == nil {
					former[v] = &Earlier{Plan: r.Source, Reps: map[string]int{}, Stops: map[string]string{}}
					for key, e := range used.stops[r.Source] {
						former[v].Stops[key] = e.Stop
					}
				}
				former[v].Reps[st.key]++
				former[v].CostMicros += price.micros
			}
			t.add(r)
		}
		if t.reps != len(reps) {
			return out, refs.ErrDamaged // nothing that ran may be left out
		}
		if stop == "" {
			stop, cut = halt, true
		}
		if st.scenario != nil {
			out.Scenarios = append(out.Scenarios, t.outcome(stop))
		} else {
			out.Cells = append(out.Cells, t.cell(stop))
		}
	}
	if stops := used.stops[x.ref]; stops != nil && !maps.Equal(stops, out.stops(logs)) {
		return out, refs.ErrDamaged
	}
	for _, v := range slices.Sorted(maps.Keys(former)) {
		out.Earlier = append(out.Earlier, *former[v])
	}
	out.Verdict = overall(out.Scenarios, cut)
	return out, nil
}

// stops lists how each stream ended, with its replicates.
func (r Result) stops(logs map[string]map[int]Rep) map[string]ending {
	out := map[string]ending{}
	for _, o := range r.Scenarios {
		out[o.ID] = ending{o.Stop, o.Reps, digests(logs[o.ID])}
	}
	for _, c := range r.Cells {
		key := c.Condition + "/" + c.Mechanism
		out[key] = ending{c.Stop, c.Reps, digests(logs[key])}
	}
	return out
}

// halted finds the cap that ended a whole plan.
func halted(stops map[string]ending) string {
	for _, e := range stops {
		if one(e.Stop, stopCost, stopMinutes) {
			return e.Stop
		}
	}
	return ""
}

// Result reads a result and works it out again from the replicates, so that a
// file which was written by hand does not pass.
func (s *Store) Result(ref refs.Ref) (Result, error) { return s.result(ref, s.load) }

func (s *Store) result(ref refs.Ref, load func(refs.Ref) (*setup, error)) (Result, error) {
	var r Result
	if ref.Kind != resultKind {
		return r, refs.ErrKind
	}
	o, err := s.Resolve(ref)
	if err != nil {
		return r, err
	}
	if r, err = refs.Read[Result](o); err != nil {
		return r, err
	}
	if !r.Simulated || resultRef(r.Plan, ref.SHA256) != ref {
		return r, refs.ErrDamaged
	}
	x, err := load(r.Plan)
	if err != nil {
		return r, err
	}
	h, err := s.history(x)
	if err != nil {
		return r, err
	}
	used := h.account.of(x.binding)
	if used.stops[x.ref] == nil {
		return r, refs.ErrDamaged
	}
	again, err := x.conclude(h.logs, used, halted(used.stops[x.ref]))
	if err != nil {
		return r, err
	}
	if fs.Digest(again) != ref.SHA256 {
		return r, refs.ErrDamaged
	}
	return r, nil
}

// Get serves the pages of the design.
func (s *Store) Get(ref refs.Ref) (design.SimSummary, error) { return summary(s.Result(ref)) }

// At serves whoever holds the locks of the study already.
func (s *Store) At(r *design.Reader, ref refs.Ref) (design.SimSummary, error) {
	return summary(s.result(ref, func(plan refs.Ref) (*setup, error) { return s.loadAt(r, plan) }))
}

func summary(r Result, err error) (design.SimSummary, error) {
	if errors.Is(err, refs.ErrNotFound) {
		err = design.ErrNoSimulation
	}
	if err != nil {
		return design.SimSummary{}, err
	}
	out := design.SimSummary{Analysis: r.Analysis, Plan: r.Plan, Scenarios: []design.SimScenario{}, Verdict: r.Verdict, Cells: []design.SimCell{}}
	for _, o := range r.Scenarios {
		out.Scenarios = append(out.Scenarios, design.SimScenario{ID: o.ID, Kind: o.Kind, Verdict: o.Verdict, Power: o.Power, MCSE: o.MCSE, Reps: o.Reps, Stop: o.Stop})
	}
	for _, c := range r.Cells {
		out.Cells = append(out.Cells, c.SimCell)
	}
	return out, nil
}

var texts = map[string]string{
	"not_covered":              "必测的情境种类没有设为门槛，不能通过",
	stopReps:                   "已到重复次数上限而未达到所需精度，待研究者批准后以新版本继续",
	stopCost:                   "已到费用上限而停下，待研究者批准后以新版本继续",
	stopMinutes:                "已到时间上限而停下，待研究者批准后以新版本继续",
	stopInvalid:                "没有一次重复给出可用的估计",
	"lost":                     "有重复没有给出可用的估计，已计入总次数",
	"below":                    "已无法区分两种机制",
	"undecided":                "未定",
	"cells_missing":            "计划没有写明各机制的数据生成过程，区分率没有检验",
	"convergence_not_reported": "分析脚本没有报告模型是否收敛",
	"layered":                  "误差按固定比例分层，只能检验脚本算得对不对，不代表真实抽样的波动",
}

// Page shows a result with what the researcher has to know or decide.
type Page struct {
	Ref    refs.Ref      `json:"ref"`
	Result Result        `json:"result"`
	Notes  []design.Note `json:"notes"`
}

func (s *Store) Page(ref refs.Ref) (Page, error) {
	out := Page{Ref: ref, Notes: []design.Note{}}
	r, err := s.Result(ref)
	if err != nil {
		return out, err
	}
	x, err := s.load(r.Plan)
	if err != nil {
		return out, err
	}
	out.Result = r
	note := func(code, item string) {
		out.Notes = append(out.Notes, design.Note{Code: code, Item: item, Text: texts[code]})
	}
	for _, kind := range required {
		if !slices.ContainsFunc(r.Scenarios, func(o Outcome) bool { return o.Gate && o.Kind == kind }) {
			note("not_covered", kind)
		}
	}
	about := func(item, stop string, lost Lost) {
		if one(stop, stopReps, stopCost, stopMinutes, stopInvalid) {
			note(stop, item)
		}
		if lost != (Lost{}) {
			note("lost", item)
		}
	}
	for _, o := range r.Scenarios {
		about(o.ID, o.Stop, o.Lost)
	}
	for _, c := range r.Cells {
		about(c.Condition+"/"+c.Mechanism, c.Stop, c.Lost)
		if c.Threshold != "above" {
			note(c.Threshold, c.Condition+"/"+c.Mechanism)
		}
	}
	if len(r.Cells) == 0 {
		note("cells_missing", "")
	}
	if x.terms == "" {
		note("convergence_not_reported", "")
	}
	if x.streams[0].world.layered {
		note("layered", "")
	}
	return out, nil
}
