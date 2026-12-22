package simulate

import (
	"errors"
	"math"
	"os"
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
	Verdict  string         `json:"verdict"`
}

// Cell adds to the counts of the design why the replicates stopped.
type Cell struct {
	design.SimCell
	Reps int    `json:"reps"`
	Lost Lost   `json:"lost"`
	Stop string `json:"stop"`
}

// Earlier is a version of the plan whose replicates this result goes on with.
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
	reps      int
	valid     int
	hits      int // rejections, expected faults or mechanisms that were recognized
	wrong     int // mechanisms that were taken for another one
	covered   int
	estimates []float64
	lost      Lost
	classes   map[string]int
	cost      int64
}

func (x *setup) tally(s stream) *tally {
	return &tally{x: x, stream: s, classes: map[string]int{}}
}

func (t *tally) add(r Rep) {
	t.reps++
	t.cost += r.CostMicros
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

// stop says whether a stream is finished, and why. It is asked after whole
// batches only and never looks at which way the results point.
func (t *tally) stop() string {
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
	o := Outcome{ID: s.ID, Kind: s.Kind, Gate: *s.Gate, Stop: stop, Reps: t.reps, Valid: t.valid, Lost: t.lost, Classes: t.classes, Verdict: Inconclusive}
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
	mean, squares := 0.0, 0.0
	for _, e := range t.estimates {
		mean += e / n
	}
	for _, e := range t.estimates {
		squares += (e - mean) * (e - mean)
	}
	bias, biasSE, coverage := mean-t.stream.truth, math.Sqrt(squares/(n-1))/math.Sqrt(n), float64(t.covered)/n
	o.Power, o.MCSE, o.Bias, o.BiasSE, o.Coverage = &power, &mcse, &bias, &biasSE, &coverage
	var ci [2]float64
	good := false
	if o.Kind == "null_effect" {
		// A test of equivalence may reject less often than its level at a bound.
		ci = interval(t.hits, t.valid)
		good = ci[0] <= t.x.alpha && (t.x.bounds != nil || t.x.alpha <= ci[1])
	} else {
		ci = interval(t.covered, t.valid)
		good = ci[0] <= t.x.level && t.x.level <= ci[1] && math.Abs(bias) <= 3*biasSE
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

// conclude makes the result out of the replicates alone. Halt is the cap that
// ended the plan, if one did.
func (s *Store) conclude(x *setup, logs map[string]map[int]Rep, halt string, upTo func(stream) int) (Result, error) {
	out := Result{Simulated: true, Analysis: x.plan.Analysis, Plan: x.ref, Generator: version, Binding: x.binding,
		Scenarios: []Outcome{}, Cells: []Cell{}}
	cut := false
	for _, st := range x.streams {
		t, stop := x.tally(st), ""
		for {
			if t.reps%batch == 0 {
				if stop = t.stop(); stop != "" {
					break
				}
			}
			r, ok := logs[st.key][t.reps+1]
			if !ok || t.reps >= upTo(st) {
				break
			}
			t.add(r)
		}
		if stop == "" {
			stop, cut = halt, true
		}
		out.CostMicros += t.cost
		if st.scenario != nil {
			out.Scenarios = append(out.Scenarios, t.outcome(stop))
		} else {
			out.Cells = append(out.Cells, t.cell(stop))
		}
	}
	out.Verdict = overall(out.Scenarios, cut)
	var err error
	out.Earlier, err = s.earlier(x)
	return out, err
}

// earlier lists the results of former versions that share the replicates.
func (s *Store) earlier(x *setup) ([]Earlier, error) {
	out := []Earlier{}
	for n := 1; n < x.ref.Version; n++ {
		b, err := s.read(resultFile(x.ref.Study, x.ref.ID, n), 16<<20)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		var r Result
		if err == nil {
			err = fs.Decode(b, &r)
		}
		if err != nil {
			return nil, err
		}
		if r.Binding != x.binding {
			continue
		}
		e := Earlier{r.Plan, r.CostMicros, map[string]int{}, map[string]string{}}
		for _, o := range r.Scenarios {
			e.Reps[o.ID], e.Stops[o.ID] = o.Reps, o.Stop
		}
		for _, c := range r.Cells {
			key := c.Condition + "/" + c.Mechanism
			e.Reps[key], e.Stops[key] = c.Reps, c.Stop
		}
		out = append(out, e)
	}
	return out, nil
}

// Result reads a result and works it out again from the replicates, so that a
// file which was written by hand does not pass.
func (s *Store) Result(ref refs.Ref) (Result, error) {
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
	x, err := s.load(r.Plan)
	if err != nil {
		return r, err
	}
	reps, halt := map[string]int{}, ""
	mark := func(key, stop string, n int) {
		reps[key] = n
		if one(stop, stopCost, stopMinutes) {
			halt = stop
		}
	}
	for _, o := range r.Scenarios {
		mark(o.ID, o.Stop, o.Reps)
	}
	for _, c := range r.Cells {
		mark(c.Condition+"/"+c.Mechanism, c.Stop, c.Reps)
	}
	logs := map[string]map[int]Rep{}
	for _, st := range x.streams {
		if logs[st.key], _, err = s.reps(x, st.key); err != nil {
			return r, err
		}
	}
	again, err := s.conclude(x, logs, halt, func(st stream) int { return reps[st.key] })
	if err != nil {
		return r, err
	}
	if fs.Digest(again) != ref.SHA256 {
		return r, refs.ErrDamaged
	}
	return r, nil
}

// Get serves the pages of the design.
func (s *Store) Get(ref refs.Ref) (design.SimSummary, error) {
	r, err := s.Result(ref)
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
