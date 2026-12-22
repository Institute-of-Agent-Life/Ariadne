package branch

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

type Sweep struct {
	Schema      string       `json:"schema"`
	ID          string       `json:"id"`
	Base        Base         `json:"base"`
	Lever       string       `json:"lever"`
	Expected    []string     `json:"expected"`
	Entries     []SweepEntry `json:"entries"`
	SweepSHA256 string       `json:"sweep_sha256,omitempty"`
}
type SweepEntry struct {
	Key string `json:"key"`
	Item
}
type Summary struct {
	RequestIDs    []string   `json:"request_ids,omitzero"`
	RequestID     string     `json:"request_id,omitempty"`
	Authorization string     `json:"authorization,omitempty"`
	Schema        string     `json:"schema"`
	Sweep         string     `json:"sweep"`
	SweepSHA256   string     `json:"sweep_sha256"`
	Version       int        `json:"version"`
	Status        string     `json:"status"`
	Expected      []string   `json:"expected"`
	Rows          []SweepRow `json:"rows"`
	Failed        []SweepRow `json:"failed"`
	Unrun         []SweepRow `json:"unrun"`
	SummarySHA256 string     `json:"summary_sha256,omitempty"`
}
type SweepRow struct {
	SweepEntry
	Result
	Eligibility lineage.Eligibility `json:"eligibility"`
	Estimate    string              `json:"estimate"`
	SE          string              `json:"se"`
	Changed     bool                `json:"changed"`
	Reversed    bool                `json:"reversed"`
}

func (s Sweep) digest() string   { s.SweepSHA256 = ""; return canonical(s) }
func (s Summary) digest() string { s.SummarySHA256 = ""; return canonical(s) }
func (b *baseData) expected() []string {
	return slices.DeleteFunc(sorted(b.data["sample"]), func(k string) bool { return slices.Contains(b.sets["restore"], k) })
}
func (d *Dispatcher) CreateSweep(base, lever, each string) (*Sweep, error) {
	return transaction(d, func(d *Dispatcher, _ conflicts) (*Sweep, error) {
		return d.createSweep("sweep-"+token(), base, lever, each, func(_ *Sweep, _ string, p *Proposal, b *baseData) (*Preview, error) {
			return d.preview(p, b)
		})
	})
}
func (d *Dispatcher) createSweep(id, base, lever, each string, preview func(*Sweep, string, *Proposal, *baseData) (*Preview, error)) (*Sweep, error) {
	b, e := d.base(base)
	if e != nil {
		return nil, e
	}
	if lever != "restore" || each != "unit" || b.levers[lever].Domain != "unit" {
		return nil, ErrScope
	}
	s := &Sweep{Schema: "ariadne.sweep/v1", ID: id, Base: b.Base, Lever: lever, Expected: b.expected()}
	if len(s.Expected) == 0 {
		return nil, ErrScope
	}
	for _, k := range s.Expected {
		in := Input{RequestID: hash([]byte(s.ID + "\n" + k))[:32], Base: b.Base, Scope: "sweep", Changes: []Change{{Lever: lever, Base: b.sets[lever], Add: []string{k}}}, CreatedBy: "sweep", Label: "逐组恢复 " + k, Reason: "逐组恢复扫描", Purpose: "检查单组恢复后的估计变化"}
		p, e := d.propose(in, b, true)
		if e != nil {
			return nil, e
		}
		v, e := preview(s, k, p, b)
		if e != nil {
			return nil, e
		}
		s.Entries = append(s.Entries, SweepEntry{k, Item{Proposal: p.ID, ContentSHA256: p.ContentSHA256, BaseRunSHA256: b.RunSHA256, Version: v.Version, PreviewSHA256: hash(encode(v))}})
	}
	s.SweepSHA256 = s.digest()
	// A concurrent retry can finish publication while a per-key job runs.
	if prior, err := readJSON[Sweep](d.work, "sweeps/"+s.ID+"/sweep.json"); err == nil {
		if prior.digest() != s.SweepSHA256 || prior.SweepSHA256 != s.SweepSHA256 {
			return nil, ErrConflict
		}
		return prior, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return s, d.publish("sweeps/"+s.ID, "sweep.json", s)
}
func (d *Dispatcher) loadSweep(id string) (*Sweep, *baseData, error) {
	if !valid(id) {
		return nil, nil, ErrInvalid
	}
	s, e := readJSON[Sweep](d.work, "sweeps/"+id+"/sweep.json")
	if e != nil || s.ID != id || s.Schema != "ariadne.sweep/v1" || s.Lever != "restore" || s.digest() != s.SweepSHA256 {
		return nil, nil, ErrStale
	}
	b, e := d.pastBase(s.Base.Run)
	if e != nil {
		return nil, nil, e
	}
	if b.Base != s.Base || !slices.Equal(s.Expected, b.expected()) || len(s.Expected) != len(s.Entries) {
		return nil, nil, ErrStale
	}
	for i, k := range s.Expected {
		if s.Entries[i].Key != k {
			return nil, nil, ErrScope
		}
	}
	return s, b, nil
}
func (d *Dispatcher) Sweep(id string) (*Sweep, error) { s, _, e := d.loadSweep(id); return s, e }
func (d *Dispatcher) sweepProposal(s *Sweep, b *baseData, x SweepEntry) (*Proposal, error) {
	p, e := d.Proposal(x.Proposal)
	if e != nil {
		return nil, e
	}
	if e = d.validate(p, b, false); e != nil {
		return nil, e
	}
	if !p.Generated || p.Changes[0].Add[0] != x.Key || !slices.Contains(s.Expected, x.Key) {
		return nil, ErrScope
	}
	pin, e := d.pin(p, x.Version)
	if e != nil || pin != x.Item {
		return nil, ErrStale
	}
	return p, nil
}
func (s *Sweep) binding(auth, request string) Binding {
	return Binding{RequestID: request, Authorization: auth, Sweep: s.ID, ContentSHA256: s.SweepSHA256, BaseRun: s.Base.Run, BaseRunSHA256: s.Base.RunSHA256}
}

// A sweep retains a second copy of each transport binding independently
// of both the workspace request index and the per-key execution ids.
type sweepRequest struct {
	Binding
	Sequence int `json:"sequence"`
}

func (d *Dispatcher) sweepRequests(id string) ([]Binding, error) {
	dir := "sweeps/" + id + "/requests"
	names, err := list(d.work, dir)
	if err != nil {
		return nil, err
	}
	requests := make([]Binding, len(names))
	for _, name := range names {
		r, err := readJSON[sweepRequest](d.work, dir+"/"+name)
		if err != nil || !r.valid() || r.Sweep != id || name != r.RequestID+".json" || r.Sequence < 1 || r.Sequence > len(names) || requests[r.Sequence-1].RequestID != "" {
			return nil, fmt.Errorf("%w: 扫描请求记录损坏 %s", ErrConflict, name)
		}
		requests[r.Sequence-1] = r.Binding
	}
	return requests, nil
}

func (d *Dispatcher) rememberSweep(b Binding) error {
	requests, err := d.sweepRequests(b.Sweep)
	if err != nil {
		return err
	}
	for _, old := range requests {
		if old.RequestID == b.RequestID {
			if old != b {
				return ErrConflict
			}
			return nil
		}
	}
	dir := "sweeps/" + b.Sweep
	name := dir + "/requests/" + b.RequestID + ".json"
	if err = d.publishFile(name, "sweep-request", encode(sweepRequest{b, len(requests) + 1})); err != nil {
		return err
	}
	return syncDir(d.work, dir)
}

func (d *Dispatcher) RunSweep(id, auth, request string) (*Summary, error) {
	return transaction(d, func(d *Dispatcher, blocked conflicts) (*Summary, error) {
		req := Request{RequestID: request, Authorization: auth, Proposal: id}
		stop := func(e error) (*Summary, error) { return nil, d.refuse(req, "sweep", e) }
		if !valid(request) {
			return stop(ErrInvalid)
		}
		if e := d.store().CheckPreviewClaim(request, "", ""); e != nil {
			return stop(ErrConflict)
		}
		s, b, e := d.loadSweep(id)
		if e != nil {
			return stop(e)
		}
		a, e := d.Authorization(auth)
		if e != nil || len(a.Items) != 1 || a.Items[0].Sweep != id || a.Items[0].SweepSHA256 != s.SweepSHA256 {
			return stop(ErrUnauthorized)
		}
		req.RequestedBy = a.By
		transport := s.binding(auth, request)
		if err := blocked.check(transport); err != nil {
			return stop(err)
		}

		prior, e := readJSON[Binding](d.work, transport.registration())
		switch {
		case errors.Is(e, os.ErrNotExist):
			if e = d.fit(b); e != nil {
				return stop(e)
			}
			if e = d.publishFile(transport.registration(), "register", encode(transport)); e != nil {
				return stop(e)
			}
		case e != nil:
			return stop(ErrConflict)
		case *prior != transport:
			// Older workspaces used the transport id for their first key.
			// Per-key journals were introduced with distinct request ids.
			// Only an absent journal permits the legacy shared-id path.
			_, journalErr := d.work.Lstat("ledger/" + request + ".jsonl")
			if !errors.Is(journalErr, os.ErrNotExist) || prior.Authorization != auth || prior.SweepKey != s.Expected[0] || prior.Proposal != s.Entries[0].Proposal {
				return stop(ErrConflict)
			}
		}
		if e = d.rememberSweep(transport); e != nil {
			return stop(e)
		}
		// Check the fixed set up front. Each key has its own exclusive slot.
		uses, e := list(d.work, Binding{Authorization: auth}.uses())
		if e != nil {
			return stop(e)
		}
		for _, file := range uses {
			key, ok := strings.CutSuffix(file, ".json")
			if !ok || !slices.Contains(s.Expected, key) {
				return stop(ErrConflict)
			}
			u, e := readJSON[Reservation](d.work, Binding{Authorization: auth, SweepKey: key}.use())
			if e != nil || u.Result != nil && u.Result.Status == "conflict" || u.SweepKey != key || u.Authorization != auth {
				return stop(ErrConflict)
			}
		}
		priorSummary := func() (*Summary, error) {
			names, e := list(d.work, "sweeps/"+id)
			if e != nil {
				return stop(e)
			}
			for _, name := range names {
				if !strings.HasPrefix(name, "summary-") {
					continue
				}
				prev, e := readJSON[Summary](d.work, "sweeps/"+id+"/"+name)
				if e != nil {
					// A pre-atomic writer could leave a torn final version. Keep
					// its number occupied, without hiding later complete versions.
					if raw, err := readFile(d.work, "sweeps/"+id+"/"+name); err == nil && !json.Valid(raw) {
						continue
					}
					return stop(ErrStale)
				}
				if prev.SummarySHA256 != prev.digest() || prev.Sweep != id || prev.SweepSHA256 != s.SweepSHA256 || name != fmt.Sprintf("summary-%d.json", prev.Version) {
					return stop(ErrStale)
				}
				if prev.RequestID == request && prev.Authorization == auth {
					checked, err := d.summary(s, b, auth, request, prev)
					if err != nil {
						return stop(err)
					}
					return checked, nil
				}
			}
			return nil, nil
		}
		if prev, err := priorSummary(); err != nil || prev != nil {
			return prev, err
		}
		// dispatch returns the keys that are done and asks again for the others.
		for _, x := range s.Entries {
			req.Proposal = x.Proposal
			req.RequestID = hash([]byte(request + "\n" + x.Key))[:32]
			p, e := d.sweepProposal(s, b, x)
			if e != nil {
				return stop(e)
			}
			// A resumed sweep may have a fresh transport request. Reuse the
			// original per-key registration, never consume a second slot.
			slot := Binding{Authorization: a.ID, SweepKey: x.Key}
			held, err := d.registrationConflicts(nil)
			if err != nil {
				return stop(err)
			}
			if _, blocked := held[slot.use()]; blocked {
				continue
			}
			file := slot.use()
			previous, e := readJSON[Reservation](d.work, file)
			if e == nil {
				if previous.Proposal != p.ID || previous.Result != nil && previous.Result.Status == "conflict" {
					return stop(ErrConflict)
				}
				req.RequestID = previous.RequestID
			} else if !errors.Is(e, os.ErrNotExist) {
				return stop(e)
			}
			if _, e = d.dispatch(req, p, b, s, &x, blocked, RunOptions{}, nil); e != nil {
				return stop(e)
			}
		}
		// Delivery releases dispatch.lock. Recheck before allocating a version.
		if prev, err := priorSummary(); err != nil || prev != nil {
			return prev, err
		}
		return d.summary(s, b, auth, request, nil)
	})
}
func (d *Dispatcher) Summary(id, auth string) (*Summary, error) {
	return withLedger(d, func(blocked conflicts) (*Summary, error) {
		s, b, e := d.loadSweep(id)
		if e == nil {
			e = d.fit(b)
		}
		if e != nil {
			return nil, e
		}
		if auth == "" {
			ids, e := list(d.work, "authorizations")
			if e != nil {
				return nil, e
			}
			for _, candidate := range ids {
				a, e := d.Authorization(candidate)
				if e != nil {
					return nil, e
				}
				if a.Items[0].Sweep == id && a.Items[0].SweepSHA256 == s.SweepSHA256 {
					if auth != "" {
						return nil, fmt.Errorf("%w: 请指定扫描授权", ErrConflict)
					}
					auth = a.ID
				}
			}
		}
		if auth != "" {
			a, e := d.Authorization(auth)
			if e != nil || a.Items[0].SweepSHA256 != s.SweepSHA256 {
				return nil, ErrUnauthorized
			}
		}

		if blocked[(Binding{Authorization: auth}).uses()] {
			return nil, ErrConflict
		}
		return d.summary(s, b, auth, "", nil)
	})
}
func (d *Dispatcher) summary(s *Sweep, b *baseData, auth, request string, prior *Summary) (*Summary, error) {
	parent := "sweeps/" + s.ID
	summary := &Summary{RequestID: request, Authorization: auth, Schema: "ariadne.sweep-summary/v1", Sweep: s.ID, SweepSHA256: s.SweepSHA256, Expected: s.Expected, Rows: []SweepRow{}, Failed: []SweepRow{}, Unrun: []SweepRow{}, Status: "not_run"}
	if prior != nil {
		// A replay is pinned to the history at publication, not today's list.
		summary.RequestIDs = prior.RequestIDs
	} else {
		history, err := d.sweepRequests(s.ID)
		if err != nil {
			return nil, err
		}
		summary.RequestIDs = make([]string, 0, len(history))
		for _, r := range history {
			summary.RequestIDs = append(summary.RequestIDs, r.RequestID)
		}
	}
	v, e := baseline.OpenVerified(filepath.Join(d.runs.Name(), b.Run))
	if e != nil {
		return nil, e
	}
	defer v.Close()
	ref, _ := new(big.Rat).SetString(v.Estimate.Raw)
	unitFile := b.decl.Levels["unit"].File
	original, e := v.Evidence(unitFile)
	if e != nil {
		return nil, e
	}
	diffs := map[string]*big.Rat{}
	for _, x := range s.Entries {
		row := SweepRow{SweepEntry: x, Result: Result{Status: "not_run"}}
		if auth == "" {
			summary.Unrun = append(summary.Unrun, row)
			continue
		}
		use, e := readJSON[Reservation](d.work, Binding{Authorization: auth, SweepKey: x.Key}.use())
		if errors.Is(e, os.ErrNotExist) {
			summary.Unrun = append(summary.Unrun, row)
			continue
		}
		if e != nil || use.Result == nil || use.Proposal != x.Proposal || use.ContentSHA256 != x.ContentSHA256 || use.Authorization != auth || use.Item != 0 || use.BaseRun != b.Run || use.BaseRunSHA256 != b.RunSHA256 || use.Preview.SHA256 != x.PreviewSHA256 || use.Preview.Version != x.Version || use.SweepKey != x.Key {
			return nil, ErrConflict
		}
		row.Result = *use.Result
		if prior != nil {
			reg, err := readJSON[Binding](d.work, use.registration())
			if err != nil || *reg != use.Binding || row.Status == "conflict" {
				return nil, ErrConflict
			}
		}
		if row.Run != "" {
			if !valid(row.Run) {
				return nil, ErrStale
			}
			dir := filepath.Join(d.runs.Name(), row.Run)
			l := lineage.Open(dir)
			row.Eligibility = l.Eligibility
			run, e := baseline.OpenVerified(dir)
			if e == nil {
				data, err := run.Evidence(unitFile)
				statusOK := run.Record.Status == row.Status
				if row.Reason == "preview_mismatch" {
					result, err := d.result(row.Run, use.Binding, b.commands.GapExit)
					statusOK = err == nil && *result == row.Result && row.Status == "failed" && run.Record.Status == "succeeded"
				}
				if d.verifyJob(use.Binding, row.Run, run.RunSHA256(), run.Record.Status, false) != nil || prior != nil && (run.RunSHA256() != row.RunSHA256 || !use.matches(run.Record.Derivation) || !statusOK) {
					run.Close()
					return nil, ErrConflict
				}
				if row.Eligibility.OK() && err == nil && run.RunSHA256() == row.RunSHA256 && use.matches(run.Record.Derivation) && row.Status == run.Record.Status {
					row.Estimate = run.Estimate.Raw
					row.SE = run.SE.Raw
					row.Changed = hash(data) != hash(original)
					val, _ := new(big.Rat).SetString(row.Estimate)
					row.Reversed = val.Sign()*ref.Sign() < 0
					delta := new(big.Rat).Sub(val, ref)
					diffs[row.Run] = delta.Abs(delta)
				} else {
					row.Status = "failed"
				}
				run.Close()
			} else {
				if prior != nil {
					return nil, ErrConflict
				}
				row.Status = "failed"
			}
		}
		if row.Status == "succeeded" && row.Estimate != "" {
			summary.Rows = append(summary.Rows, row)
		} else {
			summary.Failed = append(summary.Failed, row)
		}
	}
	slices.SortStableFunc(summary.Rows, func(x, y SweepRow) int { return diffs[y.Run].Cmp(diffs[x.Run]) })
	if len(summary.Rows) == len(s.Expected) {
		summary.Status = "complete"
	} else if len(summary.Unrun) != len(s.Expected) {
		summary.Status = "partial"
	}
	if prior != nil {
		summary.Version = prior.Version
		if summary.digest() != prior.SummarySHA256 {
			return nil, ErrConflict
		}
		return prior, nil
	}
	names, e := list(d.work, parent)
	if e != nil {
		return nil, e
	}
	for _, name := range names {
		var n int
		if strings.HasPrefix(name, "summary-") {
			if _, e = fmt.Sscanf(name, "summary-%d.json", &n); e == nil {
				summary.Version = max(summary.Version, n)
			}
		}
	}
	summary.Version++
	summary.SummarySHA256 = summary.digest()
	return summary, d.publishFile(fmt.Sprintf("%s/summary-%d.json", parent, summary.Version), "summary", encode(summary))
}
