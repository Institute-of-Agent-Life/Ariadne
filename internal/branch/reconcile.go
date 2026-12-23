package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Paths in this set are blocked only for this locked operation. Evidence
// remains on disk so the next lock holder makes the same independent check.
type conflicts map[string]bool

type ledger struct {
	held          heldSlots
	retired       map[string]bool
	reuses        map[string][]Result
	live          map[string]bool
	uncertain     map[string]bool
	blocked       conflicts
	claims        map[string]Binding
	slots         map[string]Binding
	registrations map[string]bool
	uses          map[string]*Reservation
	runs          map[string][]string
	stages        map[string]string
	charged       map[string]Result
}

func (l *ledger) claim(b Binding) {
	reg := b.registration()
	if l.retired[reg] {
		l.blocked[reg] = true
		return
	}
	if old, ok := l.claims[reg]; ok && old != b {
		l.blocked[reg] = true
		l.blocked[old.uses()] = true
		l.blocked[b.uses()] = true
		return
	}
	l.claims[reg] = b
	if b.Sweep != "" {
		return
	}
	if old, ok := l.slots[b.use()]; ok && old != b {
		l.blocked[b.uses()] = true
		l.blocked[reg] = true
		l.blocked[old.registration()] = true
	}
	l.slots[b.use()] = b
}

func (b Binding) valid() bool {
	if !valid(b.RequestID) || !valid(b.Authorization) || b.Item < 0 || !valid(b.BaseRun) {
		return false
	}
	if b.Sweep != "" {
		return valid(b.Sweep) && b.Proposal == "" && b.SweepKey == ""
	}
	return valid(b.Proposal) && (b.SweepKey == "" || valid(b.SweepKey))
}

func (c conflicts) check(b Binding) error {
	if c[b.uses()] {
		return fmt.Errorf("%w: 授权项 %s/%d 的耗用证据不一致或无法确认", ErrConflict, b.Authorization, b.Item)
	}
	if c[b.registration()] {
		return fmt.Errorf("%w: 请求 %s 已中断或登记不一致", ErrConflict, b.RequestID)
	}
	return nil
}

// An incomplete binding is never authority to run. Decode only complete
// fields so a torn final registration can still identify a quota to hold.
func (l *ledger) holdFragment(reg string, raw []byte) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, _ := dec.Token(); tok != json.Delim('{') {
		return
	}
	var auth string
	var item *int
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			break
		}
		switch key {
		case "authorization":
			err = dec.Decode(&auth)
		case "item":
			err = dec.Decode(&item)
		default:
			err = dec.Decode(new(json.RawMessage))
		}
		if err != nil {
			break
		}
		if valid(auth) && item != nil && *item >= 0 {
			l.blocked[reg] = true
			l.blocked[(Binding{Authorization: auth, Item: *item}).uses()] = true
			return
		}
	}
}

func (d *Dispatcher) reconcile() (conflicts, error) {
	dirs, e := list(d.work, "proposals")
	if e != nil {
		return nil, e
	}
	for _, id := range dirs {
		if valid(id) {
			if _, e = d.indexPreviews(id); e != nil {
				return nil, e
			}
		}
	}
	if e = d.recoverTemps("requests"); e != nil {
		return nil, e
	}
	l := ledger{
		stages: map[string]string{}, charged: map[string]Result{},
		blocked: conflicts{}, claims: map[string]Binding{}, slots: map[string]Binding{},
		registrations: map[string]bool{}, uses: map[string]*Reservation{}, runs: map[string][]string{},
	}
	if e = l.jobStates(d); e != nil {
		return nil, e
	}
	interrupted := map[string]bool{}
	files, e := list(d.work, "requests")
	if e != nil {
		return nil, e
	}
	for _, file := range files {
		if name, ok := strings.CutPrefix(file, ".interrupted-"); ok {
			interrupted["requests/"+name] = true
			continue
		}
		reg := "requests/" + file
		b, err := readJSON[Binding](d.work, reg)
		if err != nil && l.otherRequest(d, reg) {
			continue
		}
		if err != nil || !b.valid() || b.registration() != reg {
			// An undecodable final file from an older version is local to this id.
			// Only an unambiguous reservation or verified run may repair it.
			raw, err := readFile(d.work, reg)
			if err != nil || json.Valid(raw) {
				l.blocked[reg] = true
			}
			l.holdFragment(reg, raw)
			continue
		}
		l.claim(*b)
		l.registrations[reg] = true
	}
	if e = l.indexStages(d, interrupted); e != nil {
		return nil, e
	}
	auths, e := list(d.work, "authorizations")
	if e != nil {
		return nil, e
	}
	local := map[string]bool{}
	for _, auth := range auths {
		if !valid(auth) {
			continue
		}
		local[auth] = true
		parent := "authorizations/" + auth + "/uses"
		items, err := list(d.work, parent)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			index, err := strconv.Atoi(item)
			if err != nil || index < 0 || strconv.Itoa(index) != item {
				continue
			}
			dir := parent + "/" + item
			names, err := list(d.work, dir)
			if err != nil {
				return nil, err
			}
			for _, name := range names {
				path := dir + "/" + name
				use, err := readJSON[Reservation](d.work, path)
				l.uses[path] = nil
				if err != nil {
					continue
				}
				if !use.Binding.valid() || use.Sweep != "" || use.use() != path {
					l.blocked[dir] = true
					l.blocked["requests/"+name] = true
					if valid(use.RequestID) {
						l.blocked[use.registration()] = true
					}
					continue
				}
				l.uses[path] = use
				l.claim(use.Binding)
			}
		}
	}
	if e = l.indexSummaries(d); e != nil {
		return nil, e
	}
	if len(local) > 0 {
		if e = l.indexRuns(d, local); e != nil {
			return nil, e
		}
	}
	for reg := range interrupted {
		if _, ok := l.claims[reg]; !ok {
			l.blocked[reg] = true
		}
	}
	for file, u := range l.uses {
		if u == nil {
			if _, ok := l.slots[file]; !ok {
				l.blocked[path.Dir(file)] = true
				l.blocked["requests/"+path.Base(file)] = true
			}
		}
	}
	for slot := range l.charged {
		if _, ok := l.slots[slot]; !ok {
			// A summary proves consumption even if its request is no longer identifiable.
			l.blocked[path.Dir(slot)] = true
		}
	}
	for reg, b := range l.claims {
		if b.Sweep == "" && !l.consumed(b) {
			// Only a proven pre-reservation stop may free a sweep slot.
			l.blocked[reg] = true
			if b.SweepKey != "" && l.registrations[reg] {
				dst := "requests/.interrupted-" + path.Base(reg)
				if _, err := d.work.Lstat(dst); errors.Is(err, os.ErrNotExist) {
					if err = d.work.Rename(reg, dst); err != nil {
						return nil, err
					}
					if err = syncDir(d.work, "requests"); err != nil {
						return nil, err
					}
				}
			}
			continue
		}
		if l.blocked[reg] {
			// Rejecting a registration cannot erase evidence of a debit.
			l.blocked[b.uses()] = true
		}
		if l.blocked[b.uses()] {
			continue
		}
		if b.Sweep != "" {
			if !l.registrations[reg] {
				if e = d.restoreRegistration(b); e != nil {
					return nil, e
				}
			}
			continue
		}
		if l.uncertain[reg] && len(l.runs[reg]) == 1 {
			if l.uses[b.use()] == nil {
				l.blocked[b.uses()] = true
			}
			continue
		}
		if l.live[reg] {
			continue
		}
		if e := l.repair(d, b); e != nil {
			return nil, e
		}
	}
	return l.blocked, nil
}

// Missing files alone never release quota. A reservation (even a torn
// one), a run or a summary takes precedence over a registered-only log.
func (l *ledger) consumed(b Binding) bool {
	_, reservation := l.uses[b.use()]
	_, summarized := l.charged[b.use()]
	reg := b.registration()
	return l.uncertain[reg] || reservation || summarized || l.blocked[reg] || len(l.runs[reg]) != 0 || l.stages[reg] != "registered"
}

// Index run headers once. A header locates candidates; only OpenVerified
// can supply a result or justify reconstructing a request from a run.
func (l *ledger) indexRuns(d *Dispatcher, local map[string]bool) error {
	f, e := d.runs.Open(".")
	if e != nil {
		return e
	}
	defer f.Close()
	dirs, e := f.ReadDir(-1)
	if e != nil {
		return e
	}
	for _, de := range dirs {
		if !de.IsDir() || !valid(strings.TrimPrefix(de.Name(), ".tmp-")) {
			continue
		}
		var hdr struct {
			Derivation *baseline.Derivation `json:"derivation"`
		}
		raw, err := readFile(d.runs, de.Name()+"/run.json")
		if err != nil || json.Unmarshal(raw, &hdr) != nil {
			// Even an unpublished or damaged run may still identify its
			// authorization in the manifest. It can never supply a result.
			raw, err = readFile(d.runs, de.Name()+"/manifest.json")
			hdr.Derivation = nil
			if err != nil || json.Unmarshal(raw, &hdr) != nil {
				continue
			}
		}
		if hdr.Derivation == nil {
			continue
		}
		x := hdr.Derivation
		if x.Mode != "run" || !local[x.Authorization] {
			continue
		}
		b := Binding{RequestID: x.RequestID, Authorization: x.Authorization, Item: x.Item, Proposal: x.Proposal, ContentSHA256: x.ContentSHA256, BaseRun: x.BaseRun, BaseRunSHA256: x.BaseRunSHA256, Preview: x.Preview, SweepKey: x.SweepKey, CodeChange: changeID(x)}
		// P01 records the derivation. Its executor is pinned separately in
		// the immutable request, reservation and job binding.
		if prior, ok := l.claims[b.registration()]; ok && prior.matches(x) {
			b = prior
		}
		if !b.valid() {
			continue
		}
		l.claim(b)
		l.runs[b.registration()] = append(l.runs[b.registration()], de.Name())
	}
	return nil
}

func (l *ledger) repair(d *Dispatcher, b Binding) error {
	reg, slot := b.registration(), b.use()
	u, exists := l.uses[slot]
	matches := l.runs[reg]
	block := func() { l.blocked[reg] = true; l.blocked[b.uses()] = true }
	if len(matches) > 1 {
		block()
		if exists && (u == nil || u.Result == nil || u.Result.Status == "interrupted") {
			return replace(d.work, slot, encode(Reservation{b, &Result{Status: "conflict"}}))
		}
		return nil
	}
	if row, ok := l.charged[slot]; ok && (row.Run != "" && (len(matches) != 1 || matches[0] != row.Run) || row.Status == "interrupted" && len(matches) > 0) {
		block()
		return nil
	}
	if u != nil && u.Result != nil && l.registrations[reg] {
		if u.Result.Status == "conflict" || len(matches) == 1 && matches[0] != u.Result.Run {
			block()
		}
		return nil
	}
	result := &Result{Status: "interrupted"}
	if len(matches) == 1 {
		base, e := d.pastBase(b.BaseRun)
		if e != nil || base.RunSHA256 != b.BaseRunSHA256 {
			block()
			return nil
		}
		result, e = d.archiveResult(matches[0], b, base.commands.GapExit)
		if e != nil || d.verifyJob(b, matches[0], result.RunSHA256, result.Status, !l.registrations[reg]) != nil {
			block()
			return nil
		}
	}
	if u != nil && u.Result != nil && !u.Result.same(*result) {
		block()
		return nil
	}
	if !l.registrations[reg] {
		if !d.authorizedBinding(b) {
			block()
			return nil
		}
		if e := d.restoreRegistration(b); e != nil {
			return e
		}
	}
	if u == nil || u.Result == nil {
		return replace(d.work, slot, encode(Reservation{b, result}))
	}
	return nil
}

func (d *Dispatcher) restoreRegistration(b Binding) error {
	reg := b.registration()
	if _, err := d.work.Lstat(reg); err == nil {
		if err = d.work.Rename(reg, "requests/.broken-"+token()); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return d.publishFile(reg, "register", b.record())
}

func (d *Dispatcher) authorizedBinding(b Binding) bool {
	a, e := d.Authorization(b.Authorization)
	if e != nil || b.Item >= len(a.Items) {
		return false
	}
	item := a.Items[b.Item]
	if item.Sweep != "" {
		s, _, e := d.loadSweep(item.Sweep)
		if e != nil || s.SweepSHA256 != item.SweepSHA256 {
			return false
		}
		for _, entry := range s.Entries {
			if entry.Key == b.SweepKey {
				item = entry.Item
				break
			}
		}
	} else if b.SweepKey != "" {
		return false
	}
	p, e := d.Proposal(b.Proposal)
	if e != nil || p.Base.Run != b.BaseRun || p.Base.RunSHA256 != b.BaseRunSHA256 || p.ContentSHA256 != b.ContentSHA256 || p.codeID() != b.CodeChange {
		return false
	}
	return item == (Item{Proposal: b.Proposal, ContentSHA256: b.ContentSHA256, BaseRunSHA256: b.BaseRunSHA256, Version: b.Preview.Version, PreviewSHA256: b.Preview.SHA256})
}

// Transport identities precede the first key. Summaries additionally
// preserve debits, including partial snapshots without a transport id.
func (l *ledger) indexSummaries(d *Dispatcher) error {
	ids, e := list(d.work, "sweeps")
	if e != nil {
		return e
	}
	for _, id := range ids {
		if !valid(id) {
			continue
		}
		dir := "sweeps/" + id
		if e = d.recoverTemps(dir); e != nil {
			return e
		}
		if e = d.recoverTemps(dir + "/requests"); e != nil {
			return e
		}
		requests, err := d.sweepRequests(id)
		if err != nil {
			// A damaged sweep must not freeze unrelated authorizations.
			files, err := list(d.work, dir+"/requests")
			if err != nil {
				return err
			}
			for _, file := range files {
				l.blocked["requests/"+file] = true
			}
		}
		for _, b := range requests {
			l.claim(b)
		}
		files, e := list(d.work, dir)
		if e != nil {
			return e
		}
		for _, file := range files {
			if !strings.HasPrefix(file, "summary-") {
				continue
			}
			v, e := readJSON[Summary](d.work, dir+"/"+file)
			if e != nil || v.Sweep != id || !valid(v.Authorization) || v.digest() != v.SummarySHA256 {
				continue
			}
			for _, rows := range [][]SweepRow{v.Rows, v.Failed} {
				for _, row := range rows {
					b := Binding{Authorization: v.Authorization, SweepKey: row.Key}
					if !valid(row.Key) {
						l.blocked[b.uses()] = true
						continue
					}
					if prev, ok := l.charged[b.use()]; ok && !prev.same(row.Result) {
						l.blocked[b.uses()] = true
					}
					l.charged[b.use()] = row.Result
				}
			}
			for _, req := range v.RequestIDs {
				if valid(req) {
					reg := "requests/" + req + ".json"
					if b, ok := l.claims[reg]; !ok || b.Sweep != id {
						l.blocked[reg] = true
					}
				}
			}
			if !valid(v.RequestID) {
				continue
			}
			reg := "requests/" + v.RequestID + ".json"
			if prior, ok := l.claims[reg]; ok {
				if prior.Authorization != v.Authorization || prior.Sweep != id && prior.SweepKey == "" {
					l.blocked[reg] = true
				}
				continue
			}
			a, e := d.Authorization(v.Authorization)
			if e != nil || len(a.Items) != 1 || a.Items[0].Sweep != id || a.Items[0].SweepSHA256 != v.SweepSHA256 {
				l.blocked[reg] = true
				continue
			}
			s, e := readJSON[Sweep](d.work, dir+"/sweep.json")
			if e != nil || s.ID != id || s.digest() != v.SweepSHA256 || s.SweepSHA256 != v.SweepSHA256 {
				l.blocked[reg] = true
				continue
			}
			l.claim(s.binding(v.Authorization, v.RequestID))
		}
	}
	return nil
}

func (l *ledger) otherRequest(d *Dispatcher, reg string) bool {
	var header struct {
		Kind      string `json:"kind"`
		ReuseFrom string `json:"reuse_from"`
	}
	raw, e := readFile(d.work, reg)
	if e != nil || json.Unmarshal(raw, &header) != nil || header.Kind == "" {
		return false
	}
	if header.Kind != "run" {
		return true
	}
	if header.ReuseFrom == "" {
		return false
	}
	// A reuse has no slot of its own. Validate its source without claiming
	// the source run for a second request.
	var binding jobs.Binding
	if json.Unmarshal(raw, &binding) != nil || !valid(binding.RequestID) || reg != "requests/"+binding.RequestID+".json" {
		l.blocked[reg] = true
		return true
	}
	j, err := d.store().Get(jobs.ID(binding.RequestID))
	if err != nil || j.ReuseFrom != header.ReuseFrom || j.Outcome != "succeeded" || j.Receipt == nil {
		l.blocked[reg] = true
		return true
	}
	x, err := decodeRun(j)
	if err != nil {
		l.blocked[reg] = true
		return true
	}
	if l.reuses == nil {
		l.reuses = map[string][]Result{}
	}
	l.reuses[x.uses()] = append(l.reuses[x.uses()], Result{JobID: j.ID, RandomBasis: j.Conditions.RandomBasis, ReuseFrom: j.ReuseFrom, Run: j.Receipt.Run, RunSHA256: j.Receipt.RunSHA256, Status: j.Outcome})
	return true
}
func (l *ledger) jobStates(d *Dispatcher) error {
	l.retired = map[string]bool{}
	var err error
	l.held, err = d.registrationConflicts(l.retired)
	if err != nil {
		return err
	}
	for reg := range l.retired {
		l.blocked[reg] = true
	}
	l.live = map[string]bool{}
	l.uncertain = map[string]bool{}
	names, e := list(d.work, "void")
	if e != nil {
		return e
	}
	for _, name := range names {
		u, e := readJSON[Reservation](d.work, "void/"+name)
		if e != nil || u.Result == nil || u.Result.Status != "void" || name != u.RequestID+".json" {
			return ErrConflict
		}
		l.retired[u.registration()] = true
	}
	active, e := d.store().Active()
	if e != nil {
		return e
	}
	for _, j := range active {
		if j.Kind == "run" && j.Exec == "registered" && j.Waiting != "" {
			l.retired["requests/"+j.RequestID+".json"] = true
		}
		if j.Kind == "run" && j.Exec == "unverified" {
			x, err := decodeRun(j)
			if err != nil {
				return err
			}
			l.claim(x.Binding)
			l.uncertain[x.registration()] = true
		}
		if j.Kind == "run" && (j.Exec == "intent" || j.Exec == "started") {
			l.live["requests/"+j.RequestID+".json"] = true
		}
	}
	return nil
}
