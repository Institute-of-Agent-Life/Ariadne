package budget

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func authority(id string) string { return "jobs/" + id + "/commitment.json" }
func projection(v Commitment) reservation {
	r := reservation{Version: v.Version, Request: v.Request, Amount: v.Amount, Start: v.Start, Usage: v.Settled.Usage}
	if v.State == Settled {
		r.Seconds = v.Settled.Seconds
	}
	return r
}

func project(s *jobs.Store, v Commitment) error {
	name := file(v.JobID)
	raw, e := s.Root.ReadFile(name)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	if v.State == Released {
		if e == nil {
			return s.RemoveLocked(name)
		}
		return nil
	}
	r := projection(v)
	want, _ := json.Marshal(r)
	if bytes.Equal(raw, want) {
		return nil
	}
	if e == nil {
		var prior reservation
		if json.Unmarshal(raw, &prior) != nil || prior.Request != r.Request || prior.Start != r.Start || prior.Amount != r.Amount || v.State == Reserved || len(prior.Usage) > 0 {
			if err := s.Root.Rename(name, fmt.Sprintf("%s.damaged-%d", name, time.Now().UnixNano())); err != nil {
				return err
			}
		}
	}
	return s.SaveLocked(name, r)
}

func persist(s *jobs.Store, v Commitment) error {
	if e := s.SaveLocked(authority(v.JobID), v); e != nil {
		return e
	}
	if e := s.Boundary("commitment-" + string(v.State)); e != nil {
		return e
	}
	return project(s, v)
}

// Held returns what was set aside for a job, whatever its object says now.
func Held(s *jobs.Store, id string) (Request, error) {
	v, e := lookup(s, id)
	if e == nil && v.State == Released {
		e = jobs.ErrConflict
	}
	return v.Request, e
}

func lookup(s *jobs.Store, id string) (Commitment, error) {
	var c Commitment
	b, e := s.Root.ReadFile(authority(id))
	if e != nil {
		return c, e
	}
	if json.Unmarshal(b, &c) != nil || c.Schema != "ariadne.commitment/v1" || c.JobID != id || c.Study == "" || c.Channel == "" || c.Amount < 0 || c.Seconds < 0 || c.Start.IsZero() || !slices.Contains([]State{Reserved, Settled, Released}, c.State) || (c.State == Settled) != (len(c.Settled.Usage) > 0) || c.Settled.Seconds < 0 {
		return c, jobs.ErrCharge
	}
	for k, n := range c.Settled.Usage {
		if k == "" || n < 0 {
			return c, jobs.ErrCharge
		}
	}
	return c, nil
}

func ids(s *jobs.Store) ([]string, error) {
	entries, e := fs.ReadDir(s.Root.FS(), "jobs")
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	var out []string
	for _, f := range entries {
		if f.IsDir() && !strings.HasPrefix(f.Name(), ".") && f.Name() != "conflicts" {
			out = append(out, f.Name())
		}
	}
	return out, nil
}

// Freeze the exception list once, before this process can register new work.
func Initialize(s *jobs.Store) error {
	_, e := meter(s, "")
	return e
}

func meter(s *jobs.Store, except string) (Metering, error) {
	m := Metering{Schema: "ariadne.metering/v1", Legacy: []string{}}
	kept, e := metered(s, &m)
	if kept || e != nil {
		return m, e
	}
	names, e := ids(s)
	if e != nil {
		return m, e
	}
	m.Legacy = append(m.Legacy, slices.DeleteFunc(names, func(id string) bool { return id == except })...)
	return m, s.SaveLocked(meteringFile, m)
}

const meteringFile = "budget/metering.json"

// metered reports whether there is a list of the work from before metering. That
// list is made once, so where work has a commitment already it is not made again:
// then it is lost.
func metered(s *jobs.Store, m *Metering) (bool, error) {
	gone := &jobs.Loss{Of: "额度的计量", Dir: "budget", Exempt: meteringFile}
	raw, e := s.Root.ReadFile(meteringFile)
	if e == nil {
		*m = Metering{}
		if json.Unmarshal(raw, m) != nil || m.Schema != "ariadne.metering/v1" || m.Legacy == nil {
			return false, gone
		}
		return true, nil
	}
	if !errors.Is(e, os.ErrNotExist) {
		return false, e
	}
	names, e := ids(s)
	if e != nil {
		return false, e
	}
	for _, id := range names {
		if _, e = s.Root.Lstat(authority(id)); !errors.Is(e, os.ErrNotExist) {
			return false, errors.Join(gone, e)
		}
	}
	return false, nil
}

func legacy(s *jobs.Store, id string, j *jobs.Job, t jobs.Task) (Commitment, error) {
	v, e := existing(s, id)
	if errors.Is(e, os.ErrNotExist) {
		if j != nil && (j.Kind == "run" || j.Kind == "preview") && (j.Exec == "intent" || j.Exec == "started" || j.Exec == "unverified") {
			return Commitment{JobID: id, Request: Request{Local: true, Study: t.Study, Synthetic: t.Synthetic, Channel: "local"}, State: Reserved}, nil
		}
		return Commitment{}, nil
	}
	if e != nil {
		return Commitment{}, e
	}
	c := Commitment{Schema: "ariadne.commitment/v1", JobID: id, Request: v.Request, Start: v.Start, Amount: v.Amount, State: Reserved}
	if len(v.Usage) > 0 {
		c.State = Settled
		c.Settled.Seconds = v.Seconds
		c.Settled.Usage = v.Usage
	}
	return c, persist(s, c)
}

func taskOf(s *jobs.Store, j *jobs.Job) jobs.Task {
	if j == nil {
		return jobs.Task{}
	}
	t, _ := s.TaskOf(j.TaskID)
	return t
}

func expected(j *jobs.Job) bool {
	if j == nil || j.ReuseFrom != "" {
		return false
	}
	// A provider can accept a request and then report it blocked. That job
	// still owes an amount. One blocked before delivery owes nothing.
	if j.Outcome == "blocked" && j.NeverRan() {
		return false
	}
	return j.CostState == "reserved" || j.Exec == "reserved" || j.Exec == "intent" || j.Exec == "started" || j.Exec == "unverified" || j.Exec == "exited" && j.Receipt != nil
}

// ungranted reports a turn without an identity or a study. Nothing ever
// reserved money for it.
func ungranted(j *jobs.Job, t jobs.Task) bool {
	return j.Executor == "" && t.ID == j.TaskID && t.Study == "" && j.Kind == "model_turn"
}

// scan also visits work whose commitment does not hold, with the error.
func scan(s *jobs.Store, study refs.Study, except string, visit func(Commitment, *jobs.Job, error) error) error {
	m, e := meter(s, except)
	if e != nil {
		return e
	}
	names, e := ids(s)
	if e != nil {
		return e
	}
	// Bound concurrent reads on high-latency volumes. Apply all job transitions
	// and sums in directory order while still holding dispatch.lock.
	type result struct {
		c   Commitment
		j   *jobs.Job
		err error
	}
	rows := make([]result, len(names))
	var wg sync.WaitGroup
	workers := min(12, len(names))
	for offset := range workers {
		wg.Go(func() {
			for i := offset; i < len(names); i += workers {
				if names[i] != except {
					rows[i].c, rows[i].j, rows[i].err = readEntry(s, study, m, names[i])
				}
			}
		})
	}
	wg.Wait()
	for _, row := range rows {
		if row.err != nil || row.c.JobID != "" && row.c.State != Released {
			if e = visit(row.c, row.j, row.err); e != nil {
				return e
			}
		}
	}
	return nil
}

// RepairCharge also covers dispatch-time recovery, without rescanning closed jobs.
func RepairCharge(s *jobs.Store, j *jobs.Job) error {
	c, e := lookup(s, j.ID)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return fmt.Errorf("%s: %w", authority(j.ID), e)
	}
	if c.State != Settled {
		return nil
	}
	if err := validate(s, c, j, taskOf(s, j)); err != nil {
		return unlessLost(err)
	}
	if e = project(s, c); e != nil {
		return e
	}
	return s.RestoreUsageLocked(j, c.Settled.Usage)
}

// Repair is for the start. What is lost waits for the researcher, who publishes again
// once the program runs, and until then no work of the study goes on.
func Repair(s *jobs.Store) error {
	return unlessLost(scan(s, refs.Study{}, "", func(v Commitment, j *jobs.Job, e error) error {
		if e != nil {
			return unlessLost(e)
		}
		if j == nil || v.State != Settled {
			return nil
		}
		return s.RestoreUsageLocked(j, v.Settled.Usage)
	}))
}

func unlessLost(e error) error {
	if gone := (*jobs.Loss)(nil); errors.Is(e, errPolicy) || errors.Is(e, jobs.ErrCharge) || errors.As(e, &gone) {
		return nil
	}
	return e
}

var errPolicy = fmt.Errorf("%w：工作依据的策略遗失或读不懂", jobs.ErrUnverified)

// elsewhere reports a record that certainly belongs to another study.
func elsewhere(study refs.Study, id string, kind jobs.StudyKind) bool {
	return id != study.ID || kind != jobs.Unsaid && kind != jobs.KindOf(study.Synthetic)
}

func readEntry(s *jobs.Store, study refs.Study, m Metering, id string) (Commitment, *jobs.Job, error) {
	c, err := lookup(s, id)
	var j jobs.Job
	var job *jobs.Job
	b, je := s.Root.ReadFile("jobs/" + id + "/job.json")
	if je == nil {
		if json.Unmarshal(b, &j) != nil || j.ID != id {
			return Commitment{}, nil, fmt.Errorf("jobs/%s/job.json: %w", id, jobs.ErrUnverified)
		}
		job = &j
	} else if !errors.Is(je, os.ErrNotExist) {
		return Commitment{}, nil, je
	}
	t := taskOf(s, job)
	if study.ID != "" && t.Study != "" && elsewhere(study, t.Study, t.Synthetic) && elsewhere(study, c.Study, c.Synthetic) {
		return Commitment{}, nil, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		if slices.Contains(m.Legacy, id) {
			c, err = legacy(s, id, job, t)
			if err != nil {
				return Commitment{}, nil, err
			}
			if c.JobID == "" {
				// Local work needed no reservation before metering. Any other
				// work that ran had one, so its amount is now unknown.
				if expected(job) && (len(j.GrantIDs) > 0 || j.Kind != "run" && j.Kind != "preview") && !ungranted(&j, t) {
					return Commitment{}, nil, fmt.Errorf("%s missing: %w", authority(id), jobs.ErrCharge)
				}
				return Commitment{}, nil, nil
			}
		} else if !expected(job) || ungranted(&j, t) || unreservedRegistration(s, &j) {
			if _, e := s.Root.Stat(file(id)); errors.Is(e, os.ErrNotExist) {
				return Commitment{}, nil, nil
			}
		}
	}
	if err != nil {
		return Commitment{}, nil, fmt.Errorf("%s missing or damaged: %w", authority(id), jobs.ErrCharge)
	}
	if err = validate(s, c, job, t); err != nil {
		return Commitment{}, nil, err
	}
	if c.Schema != "" {
		if e := project(s, c); e != nil {
			return Commitment{}, nil, e
		}
	}
	c.identify(t)
	return c, job, nil
}

func validate(s *jobs.Store, c Commitment, j *jobs.Job, t jobs.Task) error {
	if j == nil {
		return nil
	}
	invalid := func() error { return fmt.Errorf("%s: %w", authority(j.ID), jobs.ErrUnverified) }
	c.identify(t)
	if t.ID != j.TaskID || t.Study != "" && (c.Study != t.Study || t.Synthetic != jobs.Unsaid && c.Synthetic != t.Synthetic) || t.Channel != "" && t.Channel != "local" && c.Channel != t.Channel {
		return invalid()
	}
	if j.Executor != "" {
		if c.Grant != "" && !slices.Contains(j.GrantIDs, c.Grant) || c.Grant == "" && len(j.GrantIDs) > 0 || c.Local != LocalProcess(j.Kind) {
			return invalid()
		}
		if s.CheckAllocation != nil {
			// A record that does not say its kind has to hold for one of the two.
			kinds := []jobs.StudyKind{c.Synthetic}
			if c.Synthetic == jobs.Unsaid {
				kinds = []jobs.StudyKind{jobs.Real, jobs.Synthetic}
			}
			var gone *jobs.Loss
			if !slices.ContainsFunc(kinds, func(k jobs.StudyKind) bool {
				e := s.CheckAllocation(j, refs.Study{ID: c.Study, Synthetic: k == jobs.Synthetic}, c.Channel, c.Grant)
				errors.As(e, &gone)
				// What has ended still counts when nobody has the policy any more.
				return e == nil || c.State != Reserved && errors.Is(e, os.ErrNotExist)
			}) {
				if gone != nil {
					return fmt.Errorf("%s: %w（%s/v%d.json）", authority(j.ID), errPolicy, gone.Dir, gone.Last)
				}
				return invalid()
			}
		}
	}
	if c.State == Released && expected(j) && j.Exec != "unverified" {
		// A release may have been interrupted between the revocation and
		// the final abandoned/blocked event. A live grant cannot be released.
		var g jobs.Grant
		b, e := s.Root.ReadFile("jobs/" + j.ID + "/grant.json")
		if !(j.Exec == "registered" && errors.Is(e, os.ErrNotExist)) && (e != nil || json.Unmarshal(b, &g) != nil || g.State != "revoked" || j.Exec == "started" || j.Exec == "exited") {
			return invalid()
		}
	}
	for source, amount := range j.Usage {
		if n, ok := c.Settled.Usage[source]; !ok || n != amount {
			return invalid()
		}
	}
	return nil
}

// A damaged P03 registration may be unverified before Reserve has ever
// been reached. Only a complete registered -> unverified history with
// no grant, debit stage or execution evidence proves this distinction.
func unreservedRegistration(s *jobs.Store, j *jobs.Job) bool {
	if j.Kind != "run" || j.Exec != "unverified" || j.Executed || j.Accepted != "" || j.Receipt != nil || len(j.Usage) != 0 {
		return false
	}
	for _, name := range []string{"grant.json", "started", "stages.jsonl"} {
		if _, e := s.Root.Lstat("jobs/" + j.ID + "/" + name); !errors.Is(e, os.ErrNotExist) {
			return false
		}
	}
	ledger, e := s.Root.ReadFile("ledger/" + j.RequestID + ".jsonl")
	var stage struct {
		Stage string `json:"stage"`
	}
	if e != nil || json.Unmarshal(ledger, &stage) != nil || stage.Stage != "registered" {
		return false
	}
	events, e := s.Read(&jobs.Cursor{})
	if e != nil {
		return false
	}
	state := 0
	for _, event := range events {
		if event.JobID != j.ID {
			continue
		}
		if state == 0 && event.Type == "registered" {
			state = 1
			continue
		}
		if state == 1 && event.Type == "unverified" {
			state = 2
			continue
		}
		return false
	}
	return state == 2
}
