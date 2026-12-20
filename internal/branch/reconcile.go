package branch

import (
	"encoding/json"
	"errors"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
)

// Paths in this set are blocked only for this locked operation. Evidence
// remains on disk so the next lock holder makes the same independent check.
type conflicts map[string]bool

type ledger struct {
	blocked       conflicts
	claims        map[string]Binding
	slots         map[string]Binding
	registrations map[string]bool
	uses          map[string]*Reservation
	runs          map[string][]string
}

func (l *ledger) claim(b Binding) {
	reg := b.registration()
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
		blocked: conflicts{}, claims: map[string]Binding{}, slots: map[string]Binding{},
		registrations: map[string]bool{}, uses: map[string]*Reservation{}, runs: map[string][]string{},
	}
	interrupted := []string{}
	files, e := list(d.work, "requests")
	if e != nil {
		return nil, e
	}
	for _, file := range files {
		if name, ok := strings.CutPrefix(file, ".interrupted-"); ok {
			interrupted = append(interrupted, "requests/"+name)
			continue
		}
		reg := "requests/" + file
		b, err := readJSON[Binding](d.work, reg)
		if err != nil || !b.valid() || b.registration() != reg {
			// An undecodable final file from an older version is local to this id.
			// Only an unambiguous reservation or verified run may repair it.
			if raw, err := readFile(d.work, reg); err != nil || json.Valid(raw) {
				l.blocked[reg] = true
			}
			continue
		}
		l.claim(*b)
		l.registrations[reg] = true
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
	for _, reg := range interrupted {
		if _, ok := l.claims[reg]; !ok {
			l.blocked[reg] = true
		}
	}
	if len(local) > 0 {
		if e = l.indexRuns(d, local); e != nil {
			return nil, e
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
	for reg, b := range l.claims {
		if l.blocked[reg] || l.blocked[b.uses()] {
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
		if e := l.repair(d, b); e != nil {
			return nil, e
		}
	}
	return l.blocked, nil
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
		if !de.IsDir() || !valid(de.Name()) {
			continue
		}
		raw, e := readFile(d.runs, de.Name()+"/run.json")
		if e != nil {
			continue
		}
		var hdr struct {
			Derivation *baseline.Derivation `json:"derivation"`
		}
		if json.Unmarshal(raw, &hdr) != nil || hdr.Derivation == nil {
			continue
		}
		x := hdr.Derivation
		if x.Mode != "run" || !local[x.Authorization] {
			continue
		}
		b := Binding{RequestID: x.RequestID, Authorization: x.Authorization, Item: x.Item, Proposal: x.Proposal, ContentSHA256: x.ContentSHA256, BaseRun: x.BaseRun, BaseRunSHA256: x.BaseRunSHA256, Preview: x.Preview, SweepKey: x.SweepKey}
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
		if exists && (u == nil || u.Result == nil) {
			return replace(d.work, slot, encode(Reservation{b, &Result{Status: "conflict"}}))
		}
		return nil
	}
	if u != nil && u.Result != nil && l.registrations[reg] {
		if u.Result.Status == "conflict" || len(matches) == 1 && matches[0] != u.Result.Run {
			block()
		}
		return nil
	}
	if !exists && len(matches) == 0 {
		// No use was created. Keep the id blocked, but do not let an
		// unreserved sweep key collide with a later transport's reservation.
		l.blocked[reg] = true
		if b.SweepKey != "" {
			dst := "requests/.interrupted-" + path.Base(reg)
			if _, err := d.work.Lstat(dst); errors.Is(err, os.ErrNotExist) {
				if err = d.work.Rename(reg, dst); err != nil {
					return err
				}
				return syncDir(d.work, "requests")
			}
		}
		return nil
	}
	result := &Result{Status: "interrupted"}
	if len(matches) == 1 {
		base, e := d.base(b.BaseRun)
		if e != nil || base.RunSHA256 != b.BaseRunSHA256 {
			block()
			return nil
		}
		result, e = d.result(matches[0], b, base.commands.GapExit)
		if e != nil {
			block()
			return nil
		}
	}
	if u != nil && u.Result != nil && *u.Result != *result {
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
	return d.publishFile(reg, "register", encode(b))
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
	if e != nil || p.Base.Run != b.BaseRun || p.Base.RunSHA256 != b.BaseRunSHA256 || p.ContentSHA256 != b.ContentSHA256 {
		return false
	}
	return item == (Item{Proposal: b.Proposal, ContentSHA256: b.ContentSHA256, BaseRunSHA256: b.BaseRunSHA256, Version: b.Preview.Version, PreviewSHA256: b.Preview.SHA256})
}

// A completed sweep summary identifies its transport request even though
// the individual reservations can belong to several earlier requests.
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
		files, e := list(d.work, dir)
		if e != nil {
			return e
		}
		for _, file := range files {
			if !strings.HasPrefix(file, "summary-") {
				continue
			}
			v, e := readJSON[Summary](d.work, dir+"/"+file)
			if e != nil || v.RequestID == "" || !valid(v.RequestID) || v.Sweep != id || v.digest() != v.SummarySHA256 {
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
