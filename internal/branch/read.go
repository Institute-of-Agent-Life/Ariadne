package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

var ErrNoLevers = errors.New("该运行未登记杠杆声明 levers.json")

type LeverState struct {
	Base        Base           `json:"base"`
	Declaration Levers         `json:"declaration"`
	Current     map[string]any `json:"current"`
}

func (d *Dispatcher) Levers(id string) (*LeverState, error) {
	if !valid(id) {
		return nil, ErrInvalid
	}
	if info, e := d.runs.Lstat(id); e != nil {
		return nil, e
	} else if !info.IsDir() {
		return nil, os.ErrNotExist
	}
	b, e := d.base(id)
	if errors.Is(e, ErrInvalid) || errors.Is(e, lineage.ErrIneligible) {
		// Older P01 archives may have neither a lineage nor a lever declaration.
		v, err := baseline.OpenVerified(filepath.Join(d.runs.Name(), id))
		if err != nil {
			return nil, ErrStale
		}
		defer v.Close()
		for _, f := range v.Record.Files {
			if f.Path == "levers.json" && f.Role == "support" {
				return nil, e
			}
		}
		return nil, ErrNoLevers
	}
	if e != nil {
		return nil, e
	}
	current := map[string]any{}
	for id, l := range b.levers {
		if l.Kind == "set" {
			current[id] = append([]string{}, b.sets[id]...)
		} else {
			current[id] = b.values[id]
		}
	}
	return &LeverState{b.Base, b.commands, current}, nil
}
func (d *Dispatcher) Refusals() ([]Refusal, error) {
	unlock, err := d.snapshot()
	if err != nil {
		return nil, err
	}
	defer unlock()
	out := []Refusal{}
	data, e := readFile(d.work, "refusals.jsonl")
	if errors.Is(e, os.ErrNotExist) {
		return out, nil
	}
	if e != nil {
		return nil, e
	}
	for line := range bytes.Lines(data) {
		var r Refusal
		if json.Unmarshal(line, &r) != nil || r.At == "" || r.Reason == "" {
			return nil, ErrStale
		}
		out = append(out, r)
	}
	return out, nil
}

type SweepState struct {
	Sweep   *Sweep   `json:"sweep"`
	Summary *Summary `json:"summary"`
}

func (d *Dispatcher) LatestSweep(id string) (*SweepState, error) {
	unlock, err := d.snapshot()
	if err != nil {
		return nil, err
	}
	defer unlock()
	return d.readSweep(id, nil)
}

// The latest summary is for display. Older summaries still count as
// evidence of usage for their respective authorizations.
func (d *Dispatcher) readSweep(id string, l *ledger) (*SweepState, error) {
	if !valid(id) {
		return nil, ErrInvalid
	}
	if e := parents(d.work, "sweeps/"+id+"/sweep.json", false); e != nil {
		return nil, e
	}
	s, _, e := d.loadSweep(id)
	if e != nil {
		return nil, e
	}
	out := &SweepState{Sweep: s}
	dir := "sweeps/" + id
	names, e := list(d.work, dir)
	if e != nil {
		return nil, e
	}
	for _, name := range names {
		if !strings.HasPrefix(name, "summary-") {
			continue
		}
		v, e := readJSON[Summary](d.work, dir+"/"+name)
		if e != nil {
			// Pre-atomic writers could leave an incomplete final version.
			if raw, err := readFile(d.work, dir+"/"+name); err == nil && !json.Valid(raw) {
				continue
			}
			return nil, ErrStale
		}
		if v.Schema != "ariadne.sweep-summary/v1" || v.Sweep != id || v.SweepSHA256 != s.SweepSHA256 || v.Version < 1 || name != fmt.Sprintf("summary-%d.json", v.Version) || v.SummarySHA256 != v.digest() {
			return nil, ErrStale
		}
		if l != nil && valid(v.Authorization) {
			for _, row := range slices.Concat(v.Rows, v.Failed) {
				slot := Binding{Authorization: v.Authorization, SweepKey: row.Key}.use()
				if old, ok := l.charged[slot]; ok && !old.same(row.Result) {
					return nil, ErrConflict
				}
				l.charged[slot] = row.Result
			}
		}
		if out.Summary == nil || v.Version > out.Summary.Version {
			out.Summary = v
		}
	}
	return out, nil
}

type ProposalState struct {
	Proposal       Proposal             `json:"proposal"`
	Previews       []int                `json:"previews"`
	Authorizations []AuthorizationState `json:"authorizations"`
}
type AuthorizationState struct {
	Item
	ID     string        `json:"id"`
	By     string        `json:"by"`
	Limit  int           `json:"limit"`
	Used   int           `json:"used"`
	Runs   []Reservation `json:"runs"`
	Reuses []Result      `json:"reuses,omitempty"`
}

// Hold a shared lock on the existing dispatcher file. Never create it or
// update its holder information on a read.
func (d *Dispatcher) snapshot() (func(), error) {
	f, e := d.work.OpenFile("dispatch.lock", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(e, os.ErrNotExist) {
		return func() {}, nil
	}
	if e != nil {
		return nil, e
	}
	for {
		e = syscall.Flock(int(f.Fd()), syscall.LOCK_SH)
		if e != syscall.EINTR {
			break
		}
	}
	if e != nil {
		f.Close()
		return nil, e
	}
	return func() { f.Close() }, nil
}

func (d *Dispatcher) readLedger(auths []string) (*ledger, error) {
	l := &ledger{blocked: conflicts{}, claims: map[string]Binding{}, slots: map[string]Binding{}, registrations: map[string]bool{}, uses: map[string]*Reservation{}, runs: map[string][]string{}, stages: map[string]string{}, charged: map[string]Result{}}
	if e := l.jobStates(d); e != nil {
		return nil, e
	}
	names, e := list(d.work, "requests")
	if e != nil {
		return nil, e
	}
	for _, name := range names {
		if strings.HasPrefix(name, ".") {
			continue
		}
		file := "requests/" + name
		b, e := readJSON[Binding](d.work, file)
		if e != nil && l.otherRequest(d, file) {
			continue
		}
		if e != nil || !b.valid() || b.registration() != file {
			raw, _ := readFile(d.work, file)
			l.holdFragment(file, raw)
			l.blocked[file] = true
			continue
		}
		l.claim(*b)
		l.registrations[file] = true
	}
	if e = l.indexStages(d, map[string]bool{}); e != nil {
		return nil, e
	}
	local := map[string]bool{}
	for _, id := range auths {
		local[id] = true
	}
	if len(local) > 0 {
		if e = l.indexRuns(d, local); e != nil {
			return nil, e
		}
	}
	return l, nil
}

func (d *Dispatcher) ProposalStatus(id string) (*ProposalState, error) {
	unlock, err := d.snapshot()
	if err != nil {
		return nil, err
	}
	defer unlock()
	p, e := d.Proposal(id)
	if e != nil {
		return nil, e
	}
	out, e := d.proposalStates([]Proposal{*p})
	if e != nil {
		return nil, e
	}
	return &out[0], nil
}
func (d *Dispatcher) ProposalStatuses() ([]ProposalState, error) {
	unlock, err := d.snapshot()
	if err != nil {
		return nil, err
	}
	defer unlock()
	ps, e := d.Proposals()
	if e != nil {
		return nil, e
	}
	return d.proposalStates(ps)
}

func (d *Dispatcher) proposalStates(ps []Proposal) ([]ProposalState, error) {
	out := make([]ProposalState, len(ps))
	selected := map[string]*ProposalState{}
	for i, p := range ps {
		versions, e := d.PreviewVersions(p.ID)
		if e != nil {
			return nil, e
		}
		out[i] = ProposalState{p, versions, []AuthorizationState{}}
		selected[p.ID] = &out[i]
	}
	ids, e := list(d.work, "authorizations")
	if e != nil {
		return nil, e
	}
	l, e := d.readLedger(ids)
	if e != nil {
		return nil, e
	}
	open := d.verifiedResult(map[string]int{})
	for _, id := range ids {
		a, e := d.Authorization(id)
		if e != nil {
			return nil, ErrStale
		}
		for index, item := range a.Items {
			entries := []SweepEntry{{Item: item}}
			if item.Sweep != "" {
				state, e := d.readSweep(item.Sweep, l)
				if e != nil || state.Sweep.SweepSHA256 != item.SweepSHA256 {
					return nil, ErrStale
				}
				entries = state.Sweep.Entries
			}
			at := Binding{Authorization: id, Item: index}
			if e = l.readUses(d, at.uses()); e != nil {
				return nil, e
			}
			slots := sorted(l.slots)
			for _, entry := range entries {
				p := selected[entry.Proposal]
				if p == nil {
					continue
				}
				status := AuthorizationState{Item: entry.Item, ID: id, By: a.By, Limit: a.Limit, Runs: []Reservation{}}
				status.Sweep = item.Sweep
				status.SweepSHA256 = item.SweepSHA256
				at.SweepKey, at.BaseRun = entry.Key, p.Proposal.Base.Run
				if status.Runs, status.Used, e = l.taken(slots, at, entry.Item, open); e != nil {
					return nil, e
				}
				status.Reuses = l.reuses[at.uses()]
				if entry.Key != "" && status.Used == 0 {
					if _, ok := l.charged[at.use()]; ok {
						return nil, ErrConflict
					}
				}
				p.Authorizations = append(p.Authorizations, status)
			}
		}
	}
	return out, nil
}

// readUses adds the reservations of one item of an authorization.
func (l *ledger) readUses(d *Dispatcher, dir string) error {
	files, e := list(d.work, dir)
	if e != nil {
		return e
	}
	for _, file := range files {
		slot := dir + "/" + file
		r, e := readJSON[Reservation](d.work, slot)
		if e != nil || !r.valid() || r.use() != slot {
			return ErrConflict
		}
		l.uses[slot] = r
		l.claim(r.Binding)
	}
	if l.blocked[dir] {
		return ErrConflict
	}
	return nil
}

// opener finds the result of a published run.
type opener func(run string, b Binding) (*Result, error)

// taken lists what uses up an item, and counts it together with the contradicted
// registrations that nobody has resolved. The base of at may be left open.
func (l *ledger) taken(slots []string, at Binding, item Item, open opener) ([]Reservation, int, error) {
	out := []Reservation{}
	for _, slot := range slots {
		b := l.slots[slot]
		if b.uses() != at.uses() || b.SweepKey != at.SweepKey || !l.consumed(b) {
			continue
		}
		if at.BaseRun != "" && b.BaseRun != at.BaseRun || b.Proposal != item.Proposal || b.ContentSHA256 != item.ContentSHA256 || b.BaseRunSHA256 != item.BaseRunSHA256 || b.Preview.Version != item.Version || b.Preview.SHA256 != item.PreviewSHA256 || l.blocked[b.registration()] {
			return nil, 0, ErrConflict
		}
		r, e := l.reservation(b, open)
		if e != nil {
			return nil, 0, e
		}
		out = append(out, r)
	}
	return out, len(out) + l.held.count(at, nil), nil
}

// Quota is what one item of an authorization still allows.
type Quota struct {
	Authorization string
	Index         int
	Item
	Limit, Used int
	// Runs were made with it, each as the records of the workspace have it. Whether
	// the archive bears them out is not checked here. One from before there were jobs,
	// whose result was never written down, has no digest.
	Runs []Result
	// Err says why the count cannot be confirmed. Then nothing may rest on it.
	Err error
}

// Quotas counts by the same records as ProposalStatus, and like it changes
// nothing. It does not open the archives, and damage to one authorization leaves
// the others readable. A sweep has a count for each of its entries, which are not
// here. The caller must not hold dispatch.lock.
func (d *Dispatcher) Quotas() ([]Quota, error) {
	unlock, e := d.snapshot()
	if e != nil {
		return nil, e
	}
	defer unlock()
	ids, e := list(d.work, "authorizations")
	if e != nil {
		return nil, e
	}
	l, e := d.readLedger(ids)
	if e != nil {
		return nil, e
	}
	out := []Quota{}
	for _, id := range ids {
		a, e := d.Authorization(id)
		if e != nil {
			continue // whoever reads the authorizations finds this
		}
		for index, item := range a.Items {
			if item.Sweep == "" {
				q := Quota{Authorization: id, Index: index, Item: item, Limit: a.Limit}
				q.Err = l.readUses(d, q.at().uses())
				out = append(out, q)
			}
		}
	}
	// A use of one item can contradict another, so all are read before.
	slots := sorted(l.slots)
	for i := range out {
		if q := &out[i]; q.Err == nil {
			_, q.Used, q.Err = l.taken(slots, q.at(), q.Item, func(run string, b Binding) (*Result, error) {
				r, e := d.recorded(l.uses[b.use()], run, b)
				if e == nil {
					q.Runs = append(q.Runs, *r)
				}
				return r, e
			})
		}
	}
	return out, nil
}

func (q Quota) at() Binding { return Binding{Authorization: q.Authorization, Item: q.Index} }

// recorded is the result of a run that used an authorization, as its use and its job
// have it. They have to agree in the same way as for verifiedResult.
func (d *Dispatcher) recorded(use *Reservation, run string, b Binding) (*Result, error) {
	r := Result{Run: run}
	if use != nil && use.Result != nil {
		if r = *use.Result; r.Run != run || r.RunSHA256 == "" {
			return nil, ErrStale
		}
	} else if j, e := d.store().Get(jobs.ID(b.RequestID)); e == nil && j.Receipt != nil { // cut short before it was written
		r.RunSHA256, r.Status = j.Receipt.RunSHA256, j.Outcome
	}
	if d.verifyJob(b, run, r.RunSHA256, r.Status, false) != nil {
		return nil, ErrStale
	}
	return &r, nil
}

func (d *Dispatcher) verifiedResult(gaps map[string]int) opener {
	return func(run string, b Binding) (*Result, error) {
		gap, ok := gaps[b.BaseRun]
		if !ok {
			base, e := d.pastBase(b.BaseRun)
			if e != nil {
				return nil, e
			}
			gap = base.commands.GapExit
			gaps[b.BaseRun] = gap
		}
		actual, e := d.result(run, b, gap)
		if e != nil {
			return nil, ErrStale
		}
		return actual, nil
	}
}

// reservation checks the reserved result against the published run without
// repairing or inferring an interruption. A request may still be in flight.
func (l *ledger) reservation(b Binding, open opener) (Reservation, error) {
	slot := b.use()
	r := Reservation{Binding: b}
	if saved := l.uses[slot]; saved != nil {
		r = *saved
	}
	if l.uncertain[b.registration()] {
		r.Result = &Result{Status: "unverified"}
		return r, nil
	}
	if l.live[b.registration()] {
		return r, nil
	}
	runs := l.runs[b.registration()]
	if len(runs) > 1 {
		return Reservation{}, ErrConflict
	}
	if len(runs) == 1 && !strings.HasPrefix(runs[0], ".tmp-") {
		actual, e := open(runs[0], b)
		if e != nil {
			return Reservation{}, e
		} else if r.Result != nil && !r.Result.same(*actual) {
			return Reservation{}, ErrStale
		}
		r.Result = actual
	} else if r.Result != nil && r.Result.Run != "" {
		return Reservation{}, ErrStale
	}
	if result, ok := l.charged[slot]; ok {
		if r.Result != nil && !r.Result.same(result) || result.Run != "" && r.Result == nil {
			return Reservation{}, ErrStale
		}
		r.Result = &result
	}
	return r, nil
}
