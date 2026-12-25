package reasoning

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

type Estimand struct {
	Outcome string `json:"outcome"`
	Term    string `json:"term"`
}

type Bounds struct {
	Low  Number `json:"low"`
	High Number `json:"high"`
}

// Settings are those that a run is expected to use. All of them have to be
// written down, or a later run could never deviate from one that was forgotten.
type Settings struct{ estmodel.Settings }

func (s *Settings) UnmarshalJSON(b []byte) error {
	var got, inference map[string]json.RawMessage
	if json.Unmarshal(b, &got) != nil || json.Unmarshal(got["inference"], &inference) != nil {
		return refs.ErrInvalid
	}
	for _, name := range []string{"outcome", "terms", "fixed_effects", "weights", "sample", "inference", "engine", "products"} {
		if got[name] == nil {
			return invalid("settings." + name)
		}
	}
	if inference["se_type"] == nil || inference["cluster"] == nil {
		return invalid("settings.inference")
	}
	return fs.Decode(b, &s.Settings)
}

func (s Settings) MarshalJSON() ([]byte, error) { return json.Marshal(s.Settings) }

// Sample names the units of the estimation by the digest of their sorted keys.
type Sample struct {
	Kind   string `json:"kind"`
	SHA256 string `json:"sha256"`
}

// Prediction holds everything that a result is judged by. It is fixed when the
// hypothesis is registered.
type Prediction struct {
	Estimand    Estimand `json:"estimand"`
	Direction   string   `json:"direction"`
	Equivalence *Bounds  `json:"equivalence"`
	Level       Number   `json:"level"`
	Settings    Settings `json:"settings"`
	Sample      Sample   `json:"sample"`
}

// Change is a result that would make the researcher give the hypothesis up.
type Change struct {
	ID           string `json:"id"`
	Description  string `json:"description"`
	EvidenceKind string `json:"evidence_kind"`
}

// When a hypothesis was registered, seen from the results. Unknown means that
// nobody can show it came first, so nothing may present it as if it had.
const (
	ExAnte  = "ex_ante"
	PostHoc = "post_hoc"
	Unknown = "unknown"
)

// Prior is a run that keeps a hypothesis from being a prediction, and why.
type Prior struct {
	Run       string `json:"run"`
	RunSHA256 string `json:"run_sha256,omitempty"`
	Why       string `json:"why"` // trusted, untrusted, unverified_report or unknown_run
}

type Hypothesis struct {
	placed
	Statement       string     `json:"statement"`
	Prediction      Prediction `json:"prediction"`
	WouldChangeMind []Change   `json:"would_change_mind"`
	Moment
	Timing      string     `json:"timing"`
	Prior       []Prior    `json:"prior"`
	Respecified bool       `json:"respecified_after_contradiction"`
	By          refs.Actor `json:"by"`
	Reason      string     `json:"reason,omitempty"`
	Reopens     string     `json:"reopens,omitempty"`
}

type HypothesisRequest struct {
	RequestID string `json:"request_id"`
	// ID and BaseVersion are for another version, which narrows the last one.
	ID              string     `json:"id,omitempty"`
	BaseVersion     int        `json:"base_version,omitempty"`
	Reason          string     `json:"reason,omitempty"`
	Statement       string     `json:"statement"`
	Prediction      Prediction `json:"prediction"`
	WouldChangeMind []Change   `json:"would_change_mind"`
}

func (p Prediction) check() error {
	b, s := p.Equivalence, p.Settings
	switch {
	case blank(p.Estimand.Outcome, p.Estimand.Term):
		return invalid("prediction.estimand")
	case !one(p.Direction, "positive", "negative", "zero"):
		return invalid("prediction.direction")
	case p.Direction == "zero" && b == nil:
		return ErrEquivalence
	case b != nil && (p.Direction != "zero" || !less(b.Low, b.High)):
		return invalid("prediction.equivalence")
	case !less("0", p.Level) || !less(p.Level, "1"):
		return invalid("prediction.level")
	case p.Sample.Kind != "frame_keys" || !digest(p.Sample.SHA256):
		return invalid("prediction.sample")
	case s.Outcome != p.Estimand.Outcome || !slices.Contains(s.Terms, p.Estimand.Term) || s.FixedEffects == nil ||
		blank(s.Sample, s.Inference.SEType, s.Engine, s.Products):
		return invalid("prediction.settings")
	}
	return nil
}

func (q HypothesisRequest) check(by refs.Actor) error {
	if blank(q.Statement) {
		return invalid("statement")
	}
	if len(q.WouldChangeMind) == 0 {
		return invalid("would_change_mind")
	}
	seen := map[string]bool{}
	for _, c := range q.WouldChangeMind {
		if !fs.ID(c.ID) || seen[c.ID] || blank(c.Description, c.EvidenceKind) {
			return invalid("would_change_mind")
		}
		seen[c.ID] = true
	}
	if q.ID == "" {
		if q.BaseVersion != 0 {
			return invalid("base_version")
		}
		return q.Prediction.check()
	}
	if !by.IsResearcher() {
		return refs.ErrIdentity // to narrow a hypothesis is a decision
	}
	if q.BaseVersion < 1 || blank(q.Reason) {
		return invalid("base_version, reason")
	}
	return q.Prediction.check()
}

// Hypothesize registers a hypothesis, or a narrower version of one. The version
// before stays, with all its results. It is registered as of the time that the
// archive was read, since the prediction was made by then and no run that ended
// later can be missing from what was read.
func (s *Store) Hypothesize(study refs.Study, by refs.Actor, q HypothesisRequest) (HypothesisView, error) {
	if err := q.check(by); err != nil {
		return HypothesisView{}, err
	}
	r := s.request(study, by, q.RequestID, "hypothesis", q)
	res, done, err := s.Journal.Answered(r)
	if err == nil && !done {
		id := q.ID
		if id == "" {
			id = newID("h", q.RequestID, study)
		}
		err = s.current(study, func(seen *runs) (err error) {
			res, err = s.write(s.Journal.Write, r, func(o *op) error {
				_, err := o.register(id, q.BaseVersion, Hypothesis{Statement: q.Statement, Prediction: q.Prediction, WouldChangeMind: q.WouldChangeMind, By: by, Reason: q.Reason}, seen)
				return err
			})
			return err
		})
	}
	if err != nil {
		return HypothesisView{}, err
	}
	_, ref, err := output[Hypothesis](res, hypothesis)
	if err != nil {
		return HypothesisView{}, err
	}
	return s.Hypothesis(study, ref.ID, ref.Version)
}

// register stores a version. What the versions before it came to is worked out
// and recorded first, as a new one after a contradiction has to say so.
func (o *op) register(id string, base int, h Hypothesis, seen *runs) (int, error) {
	h.placed, h.Moment = o.here(), seen.at
	if base != o.latest(hypothesis, id) {
		return 0, o.put(hypothesis, id, base, h) // refused before anything is found out
	}
	h.Timing, h.Prior = seen.timing(h.Prediction, func(*result) bool { return true })
	for _, p := range seen.unknown {
		h.Prior = append(h.Prior, p.Prior)
		if h.Timing == ExAnte {
			h.Timing = Unknown
		}
	}
	known, sure, err := o.known(h.Prediction, seen)
	if err != nil {
		return 0, err
	}
	h.Prior = append(h.Prior, known...)
	if h.Timing == ExAnte && (len(known) > 0 || !sure || !seen.at.Trusted) {
		h.Timing = Unknown
	}
	for n := range o.latest(hypothesis, id) {
		e, fresh, err := o.evaluate(id, n+1, seen)
		if err != nil {
			return 0, err
		}
		if err = o.keep(id, n+1, fresh); err != nil {
			return 0, err
		}
		h.Respecified = h.Respecified || e.Result == Contradicts
	}
	return base + 1, o.put(hypothesis, id, base, h)
}

// known lists the runs that the archive has no more and that gave a result on record
// for the same estimand and settings. sure is false when a damaged hypothesis may
// have had one more.
func (o *op) known(p Prediction, seen *runs) (out []Prior, sure bool, err error) {
	sure = true
	for _, id := range o.ids(event) {
		log, bad := events[entry](o, event, id)
		sure = sure && bad == nil
		for i, x := range log {
			if x.Result == nil || seen.has(x.Result.Run) {
				continue
			}
			if i >= seen.logs[id] {
				return nil, false, errOlder
			}
			h, _, bad := load[Hypothesis](o, hypothesis, id, x.Version)
			if bad != nil {
				sure = false
				continue
			}
			// Of a result with other settings than registered nobody can say which.
			deviates := slices.Contains(x.Result.Deviations, "settings")
			if h.Prediction.Estimand != p.Estimand || sameSettings(h.Prediction.Settings.Settings, p.Settings.Settings) == deviates {
				continue
			}
			if !slices.ContainsFunc(out, func(q Prior) bool { return q.Run == x.Result.Run }) {
				out = append(out, Prior{x.Result.Run, x.Result.RunSHA256, "unknown_run"})
			}
		}
	}
	return out, sure, nil
}

// The states that the researcher can give a hypothesis. A version with another
// one after it is narrowed.
const (
	Active    = "active"
	Narrowed  = "narrowed"
	Deferred  = "deferred"
	Ended     = "ended"
	Failed    = "failed"
	Supported = "supported"
)

// Check is what the researcher found out beside the runs.
type Check struct {
	Kind     string   `json:"kind"` // counterexample, measurement or identification
	Text     string   `json:"text"`
	Evidence []string `json:"evidence"`
}

// entry is a line of the log of a hypothesis: a state, a check, or something that
// an evaluation found out.
type entry struct {
	Seq     int        `json:"seq"`
	Version int        `json:"version"`
	At      time.Time  `json:"at"`
	Actor   refs.Actor `json:"actor"`
	State   string     `json:"state,omitempty"`
	Reason  string     `json:"reason,omitempty"`
	Check   *Check     `json:"check,omitempty"`
	Result  *Result    `json:"result,omitempty"`
	// Runs are what a hypothesis was called supported on.
	Runs []Tested `json:"runs,omitempty"`
	// Timing is worse than what was thought before, because of Prior.
	Timing string  `json:"timing,omitempty"`
	Prior  []Prior `json:"prior,omitempty"`
	// Lapsed ends the support that the version had until then.
	Lapsed bool `json:"lapsed,omitempty"`
}

// log appends one entry about a version.
func (o *op) log(id string, version int, by refs.Actor, x entry) error {
	return o.add(event, id, func(seq int) any {
		x.Seq, x.Version, x.At, x.Actor = seq, version, o.now.At, by
		return x
	})
}

type StateRequest struct {
	RequestID string `json:"request_id"`
	Version   int    `json:"version"`
	State     string `json:"state"`
	Reason    string `json:"reason"`
}

// SetState records what the researcher makes of a hypothesis. No state takes a
// contradiction back, and support needs results that all agree.
func (s *Store) SetState(study refs.Study, by refs.Actor, id string, q StateRequest) (HypothesisView, error) {
	if !by.IsResearcher() {
		return HypothesisView{}, refs.ErrIdentity
	}
	if !one(q.State, Active, Deferred, Ended, Failed, Supported) || blank(q.Reason) {
		return HypothesisView{}, invalid("state, reason")
	}
	r := s.request(study, by, q.RequestID, "hypothesis.state", []any{id, q})
	_, done, err := s.Journal.Answered(r)
	if err == nil && !done {
		set := func(seen *runs) error { return s.set(study, r, id, q, seen) }
		if q.State == Supported {
			err = s.current(study, set)
		} else {
			err = set(nil)
		}
	}
	if err != nil {
		return HypothesisView{}, err
	}
	return s.Hypothesis(study, id, q.Version)
}

// set needs what the archive holds only for support. What that says of the version
// stays on record, also when the state is refused because of it.
func (s *Store) set(study refs.Study, r refs.Request, id string, q StateRequest, seen *runs) error {
	x := entry{State: q.State, Reason: q.Reason}
	if seen != nil {
		e, err := s.record(study, id, q.Version, seen)
		if err != nil {
			return err
		}
		if e.State == Narrowed {
			return invalid("version")
		}
		if e.Result == Contradicts {
			return ErrContradicted
		}
		if e.Result != Consistent {
			return ErrUnsupported
		}
		for _, r := range e.Results {
			if r.Counts {
				x.Runs = append(x.Runs, Tested{r.Run, r.RunSHA256})
			}
		}
	}
	_, err := s.write(s.Journal.Write, r, func(o *op) error {
		if _, _, err := load[Hypothesis](o, hypothesis, id, q.Version); err != nil {
			return err
		}
		if q.Version != o.latest(hypothesis, id) {
			return invalid("version")
		}
		if seen != nil {
			// All of it was read before the lock was there.
			_, fresh, err := o.evaluate(id, q.Version, seen)
			if err != nil {
				return err
			}
			if len(fresh) > 0 || o.trusted(x.Runs...) != nil {
				return errOlder
			}
		}
		return o.log(id, q.Version, r.By, x)
	})
	return err
}

type CheckRequest struct {
	RequestID string `json:"request_id"`
	Version   int    `json:"version"`
	Check     Check  `json:"check"`
}

// AddCheck puts a counterexample or a check of the measurement or of the
// identification beside the results of a version.
func (s *Store) AddCheck(study refs.Study, by refs.Actor, id string, q CheckRequest) (HypothesisView, error) {
	if !by.IsResearcher() {
		return HypothesisView{}, refs.ErrIdentity
	}
	if !one(q.Check.Kind, "counterexample", "measurement", "identification") || blank(q.Check.Text) || q.Check.Evidence == nil {
		return HypothesisView{}, invalid("check")
	}
	_, err := s.write(s.Journal.Write, s.request(study, by, q.RequestID, "hypothesis.check", []any{id, q}), func(o *op) error {
		if _, _, err := load[Hypothesis](o, hypothesis, id, q.Version); err != nil {
			return err
		}
		for _, e := range q.Check.Evidence {
			if _, err := o.cited(e); err != nil {
				return err
			}
		}
		return o.log(id, q.Version, by, entry{Check: &q.Check})
	})
	if err != nil {
		return HypothesisView{}, err
	}
	return s.Hypothesis(study, id, q.Version)
}

// HypothesisView is a version with what was recorded about it. Its timing is the
// worst that is known, and can be worse than what it was registered with. A run
// that nobody has evaluated yet is not in here.
type HypothesisView struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	Latest  int    `json:"latest"`
	SHA256  string `json:"sha256"`
	Hypothesis
	State       string  `json:"state"`
	StateReason string  `json:"state_reason,omitempty"`
	Checks      []Check `json:"checks"`
	// Contradicted says that a result against it is on record.
	Contradicted bool `json:"contradicted"`
	// Lapsed says that the researcher called it supported and the results do not
	// say so any more.
	Lapsed bool `json:"lapsed,omitempty"`

	registered []Prior // what was there when it was registered
}

func (o *op) hypothesis(id string, version int) (HypothesisView, error) {
	h, sha, err := load[Hypothesis](o, hypothesis, id, version)
	if err != nil {
		return HypothesisView{}, err
	}
	log, err := events[entry](o, event, id)
	if err != nil {
		return HypothesisView{}, err
	}
	v := HypothesisView{ID: id, Version: version, Latest: o.latest(hypothesis, id), SHA256: sha, Hypothesis: h, State: Active, Checks: []Check{}, registered: h.Prior}
	var runs []Tested
	for _, x := range log {
		if x.Version != version {
			continue
		}
		if x.Timing != "" {
			v.Timing, v.Prior = x.Timing, x.Prior
		}
		if x.Check != nil {
			v.Checks = append(v.Checks, *x.Check)
		}
		if x.Result != nil && x.Result.decides() && x.Result.Verdict == Contradicts {
			v.Contradicted = true
		}
		if x.State != "" {
			v.State, v.StateReason, v.Lapsed, runs = x.State, x.Reason, false, x.Runs
		}
		v.Lapsed = v.Lapsed || x.Lapsed
	}
	if v.State == Supported && (v.Lapsed || o.trusted(runs...) != nil) {
		v.State, v.StateReason, v.Lapsed = Active, "", true
	}
	if version < v.Latest {
		v.State, v.StateReason = Narrowed, ""
	}
	return v, nil
}

func (s *Store) Hypothesis(study refs.Study, id string, version int) (v HypothesisView, err error) {
	err = s.read(study, func(o *op) error { v, err = o.hypothesis(id, version); return err })
	return v, err
}

func (s *Store) Hypotheses(study refs.Study) (list []HypothesisView, bad []Damaged, err error) {
	err = s.read(study, func(o *op) error {
		list, bad = each(o, hypothesis, func(id string) (HypothesisView, error) { return o.hypothesis(id, o.latest(hypothesis, id)) })
		return nil
	})
	return list, bad, err
}
