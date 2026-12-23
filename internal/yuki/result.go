package yuki

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Observation is what the original request last showed. It is journalled next
// to the job's own events and never replaces them.
type Observation struct {
	Schema      string   `json:"schema"`
	JobID       string   `json:"job_id"`
	RequestID   string   `json:"request_id"`
	Origin      string   `json:"origin"`
	Turn        string   `json:"turn,omitempty"`
	Outcome     string   `json:"outcome,omitempty"`
	Disposition string   `json:"input_disposition,omitempty"`
	Works       []Work   `json:"works"`
	Adopted     *Work    `json:"adopted_work"`
	Execution   string   `json:"execution"`
	Artifacts   string   `json:"artifacts"`
	Reasons     []string `json:"reasons,omitempty"`
}

// Cancellation is one cancel command. State "sent" has no recorded answer, and
// "held" means that it never left.
// Decision is the request of the researcher that it carries out.
type Cancellation struct {
	JobID     string    `json:"job_id"`
	WorkID    string    `json:"work_id"`
	Revision  int64     `json:"revision"`
	RequestID string    `json:"request_id"`
	Decision  string    `json:"decision"`
	State     string    `json:"state"`
	Latest    *Work     `json:"latest,omitempty"`
	SentAt    time.Time `json:"sent_at"`
}

type State struct {
	Observation *Observation
	Cancels     []Cancellation
}

const observed, cancelled = "yuki_observed", "yuki_cancel"

// Read returns the recorded view of one job.
func Read(s *jobs.Store, id string) (State, error) {
	var out State
	events, e := s.Read(&jobs.Cursor{})
	if e != nil {
		return out, e
	}
	for _, ev := range events {
		switch ev.Type {
		case observed:
			var o Observation
			if json.Unmarshal(ev.Data, &o) != nil {
				return out, jobs.ErrUnverified
			}
			if o.JobID == id {
				out.Observation = &o
			}
		case cancelled:
			var c Cancellation
			if json.Unmarshal(ev.Data, &c) != nil {
				return out, jobs.ErrUnverified
			}
			if c.JobID != id {
				continue
			}
			i := slices.IndexFunc(out.Cancels, func(x Cancellation) bool { return x.RequestID == c.RequestID })
			if i < 0 {
				out.Cancels = append(out.Cancels, c)
			} else {
				out.Cancels[i] = c
			}
		}
	}
	return out, nil
}

// answer is one assessed reading. state follows jobs.Store.Query, and
// "unverified" stands for an answer that contradicts the binding.
type answer struct {
	state   string
	receipt *jobs.Receipt
	seen    Observation
	err     error
}

func (r *Runner) blank(j *jobs.Job, reasons ...string) Observation {
	return Observation{Schema: "ariadne.yuki/v1", JobID: j.ID, RequestID: RequestID(j.ID), Origin: j.Yuki.Origin, Works: []Work{}, Execution: "missing", Artifacts: "missing", Reasons: reasons}
}

// conclude runs under dispatch.lock. The journal entry carries no job id in
// its envelope, because the store reads such entries as versions of the job.
func (r *Runner) conclude(j *jobs.Job, a answer) (string, *jobs.Receipt, error) {
	old, e := Read(r.Store, j.ID)
	if e != nil {
		return "", nil, e
	}
	if a.err != nil {
		a.seen = r.blank(j, "request_unreadable")
	} else if a.seen.Turn != "" && disputed(old.Observation, a.seen) {
		// No order of the two readings explains this one.
		a = answer{state: "unverified", seen: r.blank(j, "works_changed")}
	}
	if last := old.Observation; last != nil && a.seen.Turn == "" {
		// A failed reading adds its reason and keeps the last known Works.
		kept := *last
		kept.Reasons = a.seen.Reasons
		a.seen = kept
	}
	if a.seen.Turn != "" && !follows(old.Observation, a.seen) {
		// Another reader has recorded a newer reading in the meantime.
		return "running", nil, nil
	}
	if old.Observation == nil || !reflect.DeepEqual(*old.Observation, a.seen) {
		if e = r.Store.Emit(observed, j.TaskID, "", a.seen); e != nil {
			return "", nil, e
		}
	}
	return a.state, a.receipt, a.err
}

// disputed reports a Work that one reading calls created and the other adopted.
func disputed(old *Observation, now Observation) bool {
	if old == nil {
		return false
	}
	both := func(works []Work, adopted *Work) bool {
		return adopted != nil && slices.ContainsFunc(works, func(w Work) bool { return w.ID == adopted.ID })
	}
	return both(old.Works, now.Adopted) || both(now.Works, old.Adopted)
}

// follows reports whether a reading can come after an earlier one. A known Work
// does not leave its request, a created one never turns into an adopted one or
// back, and its content changes only with its revision.
func follows(old *Observation, now Observation) bool {
	if old == nil {
		return true
	}
	later := func(list []Work, w Work) bool {
		return slices.ContainsFunc(list, func(x Work) bool { return x == w || x.ID == w.ID && x.Revision > w.Revision })
	}
	for _, w := range old.Works {
		if !later(now.Works, w) {
			return false
		}
	}
	return old.Adopted == nil || now.Adopted != nil && later([]Work{*now.Adopted}, *old.Adopted)
}

// shown hides remote text that repeats a restricted original.
func (r *Runner) shown(w Work) Work {
	if w.Reason != "" && r.Catalog.Log([]byte(w.Reason)) == "" {
		w.Reason = "已隱藏"
	}
	return w
}

// assess reads the original request once. It compares the whole binding before
// it reads any result.
func (r *Runner) assess(ctx context.Context, j *jobs.Job) answer {
	y, c := j.Yuki, r.Client
	if y == nil {
		return answer{err: jobs.ErrConflict}
	}
	if e := c.ready(); e != nil {
		return answer{err: e} // before the job is judged by settings that do not count
	}
	seen := r.blank(j)
	reject := func(reason string) answer {
		// Nothing of a refused answer is kept.
		return answer{state: "unverified", seen: r.blank(j, reason)}
	}
	fault := func(e error) answer {
		if errors.Is(e, jobs.ErrUnverified) {
			return reject("response_invalid")
		}
		return answer{err: e}
	}
	if y.Origin != c.origin {
		return reject("origin_mismatch")
	}
	if y.Entry != c.entry {
		return reject("entry_mismatch")
	}
	// The entry may have been bound to someone else since the last reading.
	x, e := c.Connect(ctx)
	if e != nil {
		return fault(e)
	}
	me := x.Me
	if me.RequestPersonID != y.RequestPersonID {
		return reject("person_mismatch")
	}
	if me.Conversation != y.Conversation {
		return reject("conversation_mismatch")
	}
	if x.Executor.Fingerprint() != j.Executor {
		return reject("identity_mismatch")
	}
	// Whatever is recorded now must reappear in an answer that comes later.
	known, e := Read(r.Store, j.ID)
	if e != nil {
		return answer{err: e}
	}
	s, e := c.request(ctx, RequestID(j.ID))
	if status(e) == 404 && refused(e, "not_found") {
		seen.Reasons = []string{"not_found"}
		return answer{state: "not_found", seen: seen}
	}
	if e != nil {
		return fault(e)
	}
	switch {
	case s.operation != y.Operation:
		return reject("operation_mismatch")
	case s.target != y.Target:
		return reject("target_mismatch")
	case s.hash != y.PayloadHash:
		return reject("payload_mismatch")
	case !sameTarget(s.agent, y.AgentTarget):
		return reject("agent_target_mismatch")
	}
	seen.Turn, seen.Outcome, seen.Disposition = s.turn, s.outcome, s.disposition
	for _, w := range s.works {
		seen.Works = append(seen.Works, r.shown(w))
	}
	results := slices.Clone(seen.Works)
	if s.adopted != nil {
		w := r.shown(*s.adopted)
		seen.Adopted = &w
	}
	if !follows(known.Observation, seen) {
		return reject("works_changed")
	}
	if seen.Adopted != nil {
		w := *seen.Adopted
		if !slices.ContainsFunc(results, func(x Work) bool { return x.ID == w.ID }) {
			results = append(results, w)
		}
	}
	// An open supplement may still be adopted. An open message whose turn ended
	// has nothing left to wait for.
	pending := s.disposition == "sending" || s.disposition == "open" && y.Operation == "work_input" && len(results) == 0
	if s.turn != "ended" || pending || slices.ContainsFunc(results, func(w Work) bool { return w.Active }) {
		return answer{state: "running", seen: seen}
	}
	return r.result(ctx, j, seen, results)
}

// result judges a request whose turn ended and whose Works all stopped.
func (r *Runner) result(ctx context.Context, j *jobs.Job, seen Observation, works []Work) answer {
	end := func(outcome, reason string) answer {
		receipt := &jobs.Receipt{Outcome: outcome, Reason: reason, Evidence: map[string]string{"execution": seen.Execution, "artifacts": seen.Artifacts}}
		for _, w := range works {
			receipt.Keys = append(receipt.Keys, fmt.Sprintf("%s@%d", w.ID, w.Revision))
		}
		return answer{state: "ended", receipt: receipt, seen: seen}
	}
	if len(works) == 0 {
		// The service took the request and closed it without executing anything.
		switch {
		case seen.Disposition == "withdrawn":
			return end("stopped", "withdrawn")
		case seen.Outcome == "reply":
			return end("failed", "reply_without_work")
		case seen.Outcome == "silent":
			return end("failed", "silent")
		default:
			return end("failed", "turn_failed")
		}
	}
	states := map[string]bool{}
	for _, w := range works {
		if !slices.Contains([]string{"succeeded", "failed", "cancelled"}, w.State) {
			seen.Reasons = []string{"work_state_unknown"}
			return answer{state: "unverified", seen: seen}
		}
		states[w.State] = true
	}
	switch {
	case states["failed"]:
		return end("failed", "work_failed")
	case states["cancelled"]:
		return end("stopped", "work_cancelled")
	case seen.Outcome == "failed":
		return end("failed", "turn_failed")
	}
	if e := r.prove(ctx, j, &seen, works); e != nil {
		if errors.Is(e, errMoved) {
			return answer{state: "running", seen: seen}
		}
		if errors.Is(e, jobs.ErrUnverified) {
			seen.Reasons = append(seen.Reasons, "response_invalid")
			return answer{state: "unverified", seen: seen}
		}
		return answer{err: e}
	}
	if seen.Execution != "present" || seen.Artifacts != "present" {
		return answer{state: "unverified", seen: seen}
	}
	return end("succeeded", "")
}

var errMoved = errors.New("Work 已有新修訂")

// prove checks who executed the Works and what they produced. A claim of
// success without this evidence stays unverified.
func (r *Runner) prove(ctx context.Context, j *jobs.Job, seen *Observation, works []Work) error {
	var target AgentTarget
	if e := json.Unmarshal(j.Yuki.AgentTarget, &target); e != nil {
		return jobs.ErrUnverified
	}
	var execution, artifacts []string
	for _, w := range works {
		now, ref, e := r.Client.work(ctx, w.ID)
		if e != nil {
			return e
		}
		if now.Revision != w.Revision || now.State != w.State || now.Active {
			return errMoved
		}
		operations, e := r.Client.operations(ctx, w.ID)
		if e != nil {
			return e
		}
		if len(operations) == 0 {
			execution = append(execution, "operation_absent")
		}
		for _, id := range operations {
			reason, e := r.executed(ctx, id, target)
			if e != nil {
				return e
			}
			execution = append(execution, reason...)
		}
		if ref == nil {
			artifacts = append(artifacts, "artifact_absent")
			continue
		}
		sum, e := r.Client.artifact(ctx, *ref)
		switch {
		case status(e) == 404:
			artifacts = append(artifacts, "artifact_missing")
		case e != nil:
			return e
		case sum != ref.sha256:
			artifacts = append(artifacts, "artifact_mismatch")
		}
	}
	if len(execution) == 0 {
		seen.Execution = "present"
	}
	if len(artifacts) == 0 {
		seen.Artifacts = "present"
	}
	all := append(execution, artifacts...)
	slices.Sort(all)
	seen.Reasons = slices.Compact(all)
	return nil
}

func (r *Runner) executed(ctx context.Context, id string, want AgentTarget) ([]string, error) {
	got, ran, e := r.Client.operation(ctx, id)
	switch {
	case status(e) == 403:
		return []string{"operation_forbidden"}, nil
	case status(e) == 404:
		return []string{"operation_missing"}, nil
	case errors.Is(e, jobs.ErrUnverified):
		return []string{"operation_incomplete"}, nil
	case e != nil:
		return nil, e
	}
	var out []string
	for _, x := range [][3]string{{got, id, "operation_id_mismatch"}, {ran.DeviceID, want.DeviceID, "device_mismatch"}, {ran.InstanceID, want.InstanceID, "instance_mismatch"}, {ran.InputVersion, want.InputVersion, "input_version_mismatch"}} {
		if x[0] != x[1] {
			out = append(out, x[2])
		}
	}
	return out, nil
}

// Hints reads the conversation page and lists Works that the last reading did
// not show at that revision. They only suggest reading the request again and
// never join its set.
func (r *Runner) Hints(ctx context.Context, id string) ([]Work, error) {
	j, e := r.current(ctx, id)
	if e != nil {
		return nil, e
	}
	rec, e := r.record(j.ContextID)
	if e != nil {
		return nil, e
	}
	var page func() ([]Work, error)
	if e = r.Store.Locked(func() error {
		if e := r.authorized(j.Binding, rec.Access); e != nil {
			return e
		}
		page = egress.Start(ctx, func(ctx context.Context) ([]Work, error) { return r.Client.workEvents(ctx, j.Yuki.Conversation) })
		return nil
	}); e != nil {
		return nil, e
	}
	list, e := page()
	if e != nil {
		return nil, e
	}
	state, e := Read(r.Store, id)
	if e != nil {
		return nil, e
	}
	var known []Work
	if state.Observation != nil {
		known = state.Observation.Works
	}
	var out []Work
	for _, w := range list {
		if !slices.ContainsFunc(append(slices.Clone(known), out...), func(x Work) bool { return x.ID == w.ID && x.Revision == w.Revision }) {
			out = append(out, r.shown(w))
		}
	}
	return out, nil
}
