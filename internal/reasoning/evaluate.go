package reasoning

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/reqid"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust"
)

// What a result says about a prediction, and all of them about a version.
const (
	Consistent    = "consistent"
	Contradicts   = "contradicts"
	Inconclusive  = "inconclusive"
	NoEligibleRun = "no_eligible_run"
)

type Observed struct {
	Estimate json.Number   `json:"estimate"`
	CI       []json.Number `json:"ci"`
	Level    json.Number   `json:"level"`
	N        int           `json:"n"`
}

// Result is what one run says about one version.
type Result struct {
	Run          string    `json:"run"`
	RunSHA256    string    `json:"run_sha256"`
	ReportSHA256 string    `json:"report_sha256"`
	EndedAt      time.Time `json:"ended_at"`
	Observed     Observed  `json:"observed"`
	Verdict      string    `json:"verdict"`
	Deviations   []string  `json:"deviations"` // settings, sample or level
}

// decides says whether a result counts. One that deviates from what was
// registered only stands beside the others.
func (r Result) decides() bool { return len(r.Deviations) == 0 }

// verdict compares the reported interval with the prediction.
func (p Prediction) verdict(ci []json.Number) (string, error) {
	if len(ci) != 2 {
		return "", refs.ErrDamaged
	}
	low, high := Number(ci[0]), Number(ci[1])
	if !less(low, high) && !same(low, high) {
		return "", refs.ErrDamaged
	}
	from, to := Number("0"), Number("0")
	if p.Direction == "zero" {
		from, to = p.Equivalence.Low, p.Equivalence.High
	}
	above, below := less(to, low), less(high, from)
	switch {
	case p.Direction == "positive" && above, p.Direction == "negative" && below, p.Direction == "zero" && !less(low, from) && !less(to, high):
		return Consistent, nil
	case above || below:
		return Contradicts, nil
	}
	return Inconclusive, nil
}

// keysSHA is the identity of a sample. The keys are sorted.
func keysSHA(keys []string) string { return fs.Hash([]byte(strings.Join(keys, "\n"))) }

// result is a run of the study that reports an estimate, or that should have.
type result struct {
	run, sha, term string
	ended          time.Time
	model          *estmodel.Model
	unproven       string // why the run or its report proves nothing
	framed         bool   // it was estimated on the sample that its report names
}

// runs is what the archive holds at one moment. unknown are the runs that nobody
// can assign to a study or read. at is a time before anything was read, and logs is
// how long the log of each hypothesis was before that, with what an evaluation by
// this reading has added.
type runs struct {
	at      Moment
	logs    map[string]int
	list    []result
	unknown []missing
}

// missing is a run that nobody can read. ended is what its receipt says, and zero if
// that says nothing.
type missing struct {
	Prior
	ended time.Time
}

func (r *runs) has(run string) bool {
	return slices.ContainsFunc(r.list, func(x result) bool { return x.run == run }) ||
		slices.ContainsFunc(r.unknown, func(x missing) bool { return x.Run == run })
}

// errOlder says that somebody recorded something after the archive was read, and
// may have known more by then.
var errOlder = errors.New("运行记录已过时")

// current gives fn what the archive holds, and reads it again when that turns out to
// be older than the record.
func (s *Store) current(study refs.Study, fn func(*runs) error) error {
	for range 5 {
		seen, err := s.scan(study)
		if err == nil {
			err = fn(seen)
		}
		if !errors.Is(err, errOlder) {
			return err
		}
	}
	return ErrAgain
}

// scan reads every run of the study. It takes no lock.
func (s *Store) scan(study refs.Study) (*runs, error) {
	out := &runs{logs: map[string]int{}}
	err := s.read(study, func(o *op) error {
		for _, id := range o.ids(event) {
			out.logs[id] = o.latest(event, id)
		}
		return nil
	})
	if err == nil {
		out.at, err = s.now()
	}
	if err != nil {
		return nil, err
	}
	err = trust.Each(s.Runs, s.Workspace, study, func(f trust.Found) error {
		if f.Err != nil && !errors.Is(f.Err, trust.ErrUntrusted) {
			out.unknown = append(out.unknown, missing{Prior{Run: f.ID, Why: "unknown_run"}, f.Ended})
			return nil
		}
		if !slices.ContainsFunc(f.V.Manifest.Files, func(x baseline.Source) bool { return x.Path == "model.json" }) {
			return nil // it does not say what it estimated, so it is no test of anything
		}
		if _, err := estmodel.File(f.V, "support", "model.json"); err != nil {
			out.unknown = append(out.unknown, missing{Prior{Run: f.ID, Why: "unknown_run"}, f.Ended})
			return nil
		}
		r := f.V.Record
		x := result{run: f.ID, sha: f.V.RunSHA256(), term: f.V.Manifest.Target.Term}
		var bad error
		if x.ended, bad = time.Parse(time.RFC3339Nano, r.EndedAt); bad != nil {
			out.unknown = append(out.unknown, missing{Prior{Run: f.ID, Why: "unknown_run"}, f.Ended})
			return nil
		}
		x.model, bad = estmodel.Check(f.V)
		if r.Status == "failed" && x.model.ModelSHA256 == "" && f.V.Estimate.Reason != "" {
			return nil // it showed no result to anybody
		}
		if f.Err != nil {
			x.unproven = "untrusted"
		} else if bad != nil {
			x.unproven = "unverified_report"
		} else {
			_, bad = trust.ReadFrame(f.V, x.model)
			x.framed = bad == nil
		}
		out.list = append(out.list, x)
		return nil
	})
	slices.SortFunc(out.list, func(a, b result) int { return cmp.Or(a.ended.Compare(b.ended), strings.Compare(a.run, b.run)) })
	return out, err
}

// about says whether a run estimates what a prediction is about. Without a
// checked report this goes by what the run was started with.
func (x *result) about(e Estimand) bool {
	if x.unproven == "" {
		return x.model.Report.Formula.Outcome == e.Outcome && x.model.Report.Term == e.Term
	}
	outcome := x.model.Expected.Outcome
	return x.term == e.Term && (outcome == "" || outcome == e.Outcome)
}

func sameSettings(a, b estmodel.Settings) bool {
	x, err := refs.Digest(a)
	y, other := refs.Digest(b)
	return err == nil && other == nil && x == y
}

// timing finds out whether results were there before the prediction, among the
// runs that before selects. Registering and evaluating both go by it.
func (r *runs) timing(p Prediction, before func(*result) bool) (string, []Prior) {
	timing, prior := ExAnte, []Prior{}
	for i := range r.list {
		x := &r.list[i]
		known := x.model.Expected.Outcome != ""
		if !before(x) || !x.about(p.Estimand) || known && !sameSettings(x.model.Expected, p.Settings.Settings) {
			continue
		}
		why := x.unproven
		if why == "" {
			timing, why = PostHoc, "trusted"
		} else if timing == ExAnte {
			timing = Unknown
		}
		prior = append(prior, Prior{x.run, x.sha, why})
	}
	return timing, prior
}

// judge says what a run means for a prediction.
func (x *result) judge(p Prediction) (Result, error) {
	m := x.model
	i := m.Report.Inference
	v, err := p.verdict(i.CI)
	out := Result{x.run, x.sha, m.ModelSHA256, x.ended, Observed{i.Estimate, i.CI, i.Level, m.Report.N}, v, []string{}}
	if !sameSettings(m.Expected, p.Settings.Settings) {
		out.Deviations = append(out.Deviations, "settings")
	}
	if !x.framed || keysSHA(m.Keys) != p.Sample.SHA256 {
		out.Deviations = append(out.Deviations, "sample")
	}
	if !same(Number(i.Level), p.Level) {
		out.Deviations = append(out.Deviations, "level")
	}
	return out, err
}

// Judged is a result with what holds for it now.
type Judged struct {
	Result
	// Doubt is set when the run can no longer be trusted. A result against the
	// prediction counts all the same, and any other one does not.
	Doubt  string `json:"doubt,omitempty"`
	Counts bool   `json:"counts"`
}

type Evaluation struct {
	ID      string   `json:"id"`
	Version int      `json:"version"`
	Timing  string   `json:"timing"`
	Prior   []Prior  `json:"prior"`
	Results []Judged `json:"results"`
	// Unproven are runs about the same estimand that cannot be evidence, and
	// runs that got lost since the version was registered.
	Unproven    []Prior `json:"unproven"`
	Result      string  `json:"result"`
	Respecified bool    `json:"respecified_after_contradiction"`
	Checks      []Check `json:"checks"`
	State       string  `json:"state"`
	Lapsed      bool    `json:"lapsed,omitempty"`
}

// evaluate works out what all runs say about a version. The second value holds
// what is not on record yet: results, a worse timing, and that support lapsed. All
// other readers go by the record.
func (o *op) evaluate(id string, version int, seen *runs) (Evaluation, []entry, error) {
	h, err := o.hypothesis(id, version)
	if err != nil {
		return Evaluation{}, nil, err
	}
	log, err := events[entry](o, event, id)
	if err != nil {
		return Evaluation{}, nil, err
	}
	e := Evaluation{ID: id, Version: version, Timing: h.Timing, Prior: h.Prior, Results: []Judged{}, Unproven: []Prior{}, Respecified: h.Respecified, Checks: h.Checks, State: h.State, Lapsed: h.Lapsed}
	after := func(x *result) bool { return x.ended.After(h.Wall) }
	ends := map[string]time.Time{} // of the runs with a result
	for i, x := range log {
		if x.Result != nil {
			ends[x.Result.Run] = x.Result.EndedAt
		}
		if i >= seen.logs[id] && x.Version == version {
			return Evaluation{}, nil, errOlder
		}
	}
	// Runs that got lost since the registration. Of some nobody can say that they
	// ended after it.
	lost, early := []Prior{}, []Prior{}
	for _, p := range seen.unknown {
		if slices.ContainsFunc(h.registered, func(q Prior) bool { return q.Run == p.Run && q.Why == p.Why }) {
			continue
		}
		lost = append(lost, p.Prior)
		if at, ok := ends[p.Run]; ok {
			p.ended = at
		}
		if !p.ended.After(h.Wall) {
			early = append(early, p.Prior)
		}
	}
	var fresh []entry
	found := func(x entry) { x.Actor = core; fresh = append(fresh, x) }
	if h.Timing != PostHoc && h.Trusted {
		timing, prior := seen.timing(h.Prediction, func(x *result) bool { return !after(x) })
		if prior = append(prior, early...); len(early) > 0 && timing == ExAnte {
			timing = Unknown
		}
		if timing == PostHoc || h.Timing == ExAnte && timing == Unknown {
			for _, p := range h.Prior {
				if !slices.ContainsFunc(prior, func(q Prior) bool { return q.Run == p.Run }) {
					prior = append(prior, p)
				}
			}
			e.Timing, e.Prior = timing, prior
			found(entry{Timing: timing, Prior: prior})
		}
	}
	recorded, current, lapsed := map[[2]string]bool{}, map[[2]string]bool{}, false
	for _, x := range log {
		if x.Version != version {
			continue
		}
		lapsed = x.Lapsed || lapsed && x.State == ""
		if x.Result != nil {
			recorded[[2]string{x.Result.Run, x.Result.RunSHA256}] = true
		}
	}
	for i := range seen.list {
		x := &seen.list[i]
		if !x.about(h.Prediction.Estimand) || e.Timing == ExAnte && !after(x) {
			continue
		}
		if x.unproven != "" {
			e.Unproven = append(e.Unproven, Prior{x.run, x.sha, x.unproven})
			continue
		}
		r, err := x.judge(h.Prediction)
		if err != nil {
			return Evaluation{}, nil, err
		}
		key := [2]string{x.run, x.sha}
		current[key] = true
		e.Results = append(e.Results, Judged{Result: r, Counts: r.decides()})
		if !recorded[key] {
			found(entry{Result: &r})
		}
	}
	for _, x := range log {
		if x.Version != version || x.Result == nil || current[[2]string{x.Result.Run, x.Result.RunSHA256}] {
			continue
		}
		r := *x.Result
		e.Results = append(e.Results, Judged{r, seen.doubt(r.Run), r.decides() && r.Verdict == Contradicts})
	}
	slices.SortFunc(e.Results, func(a, b Judged) int { return cmp.Or(a.EndedAt.Compare(b.EndedAt), strings.Compare(a.Run, b.Run)) })
	e.Unproven = append(e.Unproven, lost...)
	e.Result = conclude(e.Results, len(lost) > 0)
	if e.State == Supported && e.Result != Consistent {
		e.State, e.Lapsed = Active, true
	}
	if e.Lapsed && !lapsed {
		found(entry{Lapsed: true})
	}
	return e, fresh, nil
}

// doubt says why a recorded result has no run behind it any more.
func (r *runs) doubt(run string) string {
	for _, x := range r.list {
		if x.run == run && x.unproven != "" {
			return x.unproven
		}
	}
	return "unknown_run"
}

// conclude goes by all results that count. One against the prediction is enough,
// whatever came later. If a run got lost, nobody knows whether all agree.
func conclude(list []Judged, lost bool) string {
	n, agree := 0, 0
	for _, r := range list {
		if !r.Counts {
			continue
		}
		if r.Verdict == Contradicts {
			return Contradicts
		}
		if n++; r.Verdict == Consistent {
			agree++
		}
	}
	switch {
	case n == 0:
		return NoEligibleRun
	case agree < n || lost:
		return Inconclusive
	}
	return Consistent
}

// keep records what an evaluation found, so that it outlasts the runs.
func (o *op) keep(id string, version int, list []entry) error {
	for _, x := range list {
		if err := o.log(id, version, core, x); err != nil {
			return err
		}
	}
	return nil
}

// Evaluate says what all runs of the study mean for a version. Nobody chooses the
// runs. New results are on record before anybody gets to see them.
//
// The answer holds estimates. Whoever passes it on has to note first that it was
// shown.
func (s *Store) Evaluate(study refs.Study, id string, version int) (e Evaluation, err error) {
	err = s.current(study, func(seen *runs) (err error) {
		e, err = s.record(study, id, version, seen)
		return err
	})
	return e, err
}

// record works out what the archive says of a version and writes down what is new of
// it, as the core.
func (s *Store) record(study refs.Study, id string, version int, seen *runs) (Evaluation, error) {
	var e Evaluation
	var fresh []entry
	var err error
	known := 0
	err = s.read(study, func(o *op) error {
		known = o.latest(event, id) // the same can come up again, as a second lapse does
		e, fresh, err = o.evaluate(id, version, seen)
		return err
	})
	if err != nil || len(fresh) == 0 {
		return e, err
	}
	sha, err := refs.Digest(fresh)
	if err != nil {
		return Evaluation{}, err
	}
	r := s.request(study, core, reqid.Child("evaluation", study.Dir(), id, strconv.Itoa(version), strconv.Itoa(known), sha), "hypothesis.evaluate", []any{id, version, known, fresh})
	r.Empty = true // somebody else may have recorded them meanwhile
	_, err = s.write(s.Journal.Write, r, func(o *op) error {
		if e, fresh, err = o.evaluate(id, version, seen); err != nil {
			return err
		}
		if err = o.keep(id, version, fresh); err == nil {
			seen.logs[id] = o.latest(event, id)
		}
		return err
	})
	if err != nil {
		return Evaluation{}, err
	}
	return e, nil
}
