package branch

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
)

type Item struct {
	Proposal      string `json:"proposal,omitempty"`
	ContentSHA256 string `json:"content_sha256,omitempty"`
	BaseRunSHA256 string `json:"base_run_sha256,omitempty"`
	Version       int    `json:"version,omitempty"`
	PreviewSHA256 string `json:"preview_sha256,omitempty"`
	Sweep         string `json:"sweep,omitempty"`
	SweepSHA256   string `json:"sweep_sha256,omitempty"`
}
type Authorization struct {
	Schema string `json:"schema"`
	ID     string `json:"id"`
	By     string `json:"by"`
	At     string `json:"at"`
	Note   string `json:"note"`
	Items  []Item `json:"items"`
	Limit  int    `json:"limit"`
}
type Request struct {
	Proposal      string `json:"proposal"`
	Authorization string `json:"authorization"`
	RequestID     string `json:"request_id"`
	RequestedBy   string `json:"requested_by"`
}
type Binding struct {
	RequestID     string                  `json:"request_id"`
	Authorization string                  `json:"authorization"`
	Item          int                     `json:"item"`
	Proposal      string                  `json:"proposal"`
	ContentSHA256 string                  `json:"content_sha256"`
	BaseRun       string                  `json:"base_run"`
	BaseRunSHA256 string                  `json:"base_run_sha256"`
	Preview       baseline.PreviewBinding `json:"preview"`
	SweepKey      string                  `json:"sweep_key"`
}
type Result struct {
	Run       string `json:"run"`
	RunSHA256 string `json:"run_sha256"`
	Status    string `json:"status"`
	Gap       string `json:"gap,omitempty"`
}
type Reservation struct {
	Binding
	Result *Result `json:"result,omitempty"`
}

func (a Authorization) id() string { a.ID = ""; return "auth-" + canonical(a)[:32] }
func (d *Dispatcher) Authorization(id string) (*Authorization, error) {
	if !valid(id) {
		return nil, ErrUnauthorized
	}
	a, e := readJSON[Authorization](d.work, "authorizations/"+id+"/authorization.json")
	if e != nil || a.ID != id || a.id() != id || a.Schema != "ariadne.authorization/v1" || len(a.Items) == 0 || a.Limit < 1 || strings.TrimSpace(a.By) == "" {
		return nil, ErrUnauthorized
	}
	return a, nil
}
func (d *Dispatcher) pin(p *Proposal, n int) (Item, error) {
	v, e := d.ReadPreview(p.ID, n)
	if e != nil || v.ContentSHA256 != p.ContentSHA256 || !v.InScope || (v.Status != "succeeded" && v.Status != "gap") {
		return Item{}, fmt.Errorf("%w: 预览缺失、失败、越界或已改变", ErrStale)
	}
	return Item{Proposal: p.ID, Version: n, ContentSHA256: p.ContentSHA256, BaseRunSHA256: p.Base.RunSHA256, PreviewSHA256: hash(encode(v))}, nil
}
func samePin(i, w Item) bool {
	return i.Proposal == w.Proposal && i.Sweep == w.Sweep && i.Version == w.Version && (i.ContentSHA256 == "" || i.ContentSHA256 == w.ContentSHA256) && (i.BaseRunSHA256 == "" || i.BaseRunSHA256 == w.BaseRunSHA256) && (i.PreviewSHA256 == "" || i.PreviewSHA256 == w.PreviewSHA256) && (i.SweepSHA256 == "" || i.SweepSHA256 == w.SweepSHA256)
}

// Authorize is called only after explicit confirmation by the researcher.
func (d *Dispatcher) Authorize(by, note string, items []Item, limit int) (*Authorization, error) {
	return locked(d, func() (*Authorization, error) {
		if limit == 0 {
			limit = 1
		}
		if len(items) == 0 || limit < 1 || strings.TrimSpace(by) == "" {
			return nil, ErrInvalid
		}
		pins, e := d.AuthorizationItems(items, limit)
		if e != nil {
			return nil, e
		}
		a := &Authorization{Schema: "ariadne.authorization/v1", By: by, At: now(), Note: note, Limit: limit, Items: pins}
		a.ID = a.id()
		if e := d.publish("authorizations/"+a.ID, "authorization.json", a); e != nil {
			return nil, e
		}
		return a, nil
	})
}

// AuthorizationItems resolves the exact digests shown by the terminal.
// Authorize checks these again under lock after the confirmation.
func (d *Dispatcher) AuthorizationItems(items []Item, limit int) ([]Item, error) {
	if len(items) == 0 || limit < 1 {
		return nil, ErrInvalid
	}
	var pins []Item
	seen := map[string]bool{}
	for _, i := range items {
		var item Item
		if i.Sweep != "" {
			if len(items) != 1 || limit != 1 {
				return nil, ErrScope
			}
			s, b, e := d.loadSweep(i.Sweep)
			if e != nil {
				return nil, e
			}
			for _, entry := range s.Entries {
				if _, e = d.sweepProposal(s, b, entry); e != nil {
					return nil, e
				}
			}
			item = Item{Sweep: s.ID, SweepSHA256: s.SweepSHA256}
		} else {
			p, _, e := d.checked(i.Proposal)
			if e != nil {
				return nil, e
			}
			if p.Generated || seen[p.ID] {
				return nil, ErrScope
			}
			seen[p.ID] = true
			item, e = d.pin(p, i.Version)
			if e != nil {
				return nil, e
			}
		}
		if !samePin(i, item) {
			return nil, ErrStale
		}
		pins = append(pins, item)
	}
	return pins, nil
}
func (b Binding) registration() string { return "requests/" + b.RequestID + ".json" }
func (b Binding) uses() string {
	return fmt.Sprintf("authorizations/%s/uses/%d", b.Authorization, b.Item)
}
func (b Binding) use() string {
	key := b.RequestID
	if b.SweepKey != "" {
		key = b.SweepKey
	}
	return b.uses() + "/" + key + ".json"
}
func (b Binding) matches(x *baseline.Derivation) bool {
	return x != nil && x.Mode == "run" && x.Authorization == b.Authorization && x.Item == b.Item && x.RequestID == b.RequestID && x.SweepKey == b.SweepKey && x.Proposal == b.Proposal && x.ContentSHA256 == b.ContentSHA256 && x.BaseRun == b.BaseRun && x.BaseRunSHA256 == b.BaseRunSHA256 && x.Preview == b.Preview
}
func (d *Dispatcher) Run(req Request) (*Result, error) {
	return locked(d, func() (*Result, error) {
		p, b, e := d.checked(req.Proposal)
		scope := ""
		if p != nil {
			scope = p.Scope
		}
		if e == nil && p.Generated {
			e = ErrScope
		}
		if e == nil {
			var res *Result
			res, e = d.dispatch(req, p, b, nil, nil)
			if e == nil {
				return res, nil
			}
		}
		return nil, d.refuse(req, scope, e)
	})
}
func (d *Dispatcher) dispatch(req Request, p *Proposal, b *baseData, s *Sweep, entry *SweepEntry) (*Result, error) {
	if !valid(req.RequestID) {
		return nil, ErrInvalid
	}
	a, e := d.Authorization(req.Authorization)
	if e != nil {
		return nil, e
	}
	index := -1
	var item Item
	key := ""
	for j, it := range a.Items {
		if s == nil && it.Proposal == p.ID {
			index = j
			item = it
			break
		}
		if s != nil && it.Sweep == s.ID && it.SweepSHA256 == s.SweepSHA256 && entry.Proposal == p.ID {
			index = j
			item = entry.Item
			key = entry.Key
			break
		}
	}
	if index < 0 {
		return nil, ErrUnauthorized
	}
	pin, e := d.pin(p, item.Version)
	if e != nil || pin != item {
		return nil, ErrStale
	}
	bind := Binding{req.RequestID, a.ID, index, p.ID, p.ContentSHA256, b.Run, b.RunSHA256, baseline.PreviewBinding{Version: item.Version, SHA256: item.PreviewSHA256}, key}
	old, e := readJSON[Binding](d.work, bind.registration())
	if e == nil && *old != bind {
		return nil, ErrConflict
	}
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	registered := e == nil
	var uses []string
	if key == "" {
		uses, e = list(d.work, bind.uses())
		if e != nil {
			return nil, e
		}
	} else if registered {
		uses = []string{path.Base(bind.use())}
	}
	var retry *Result
	for _, file := range uses {
		use, e := readJSON[Reservation](d.work, bind.uses()+"/"+file)
		if e != nil || use.Result == nil || use.Result.Status == "conflict" {
			return nil, ErrConflict
		}
		if file == path.Base(bind.use()) {
			if !registered || use.Binding != bind {
				return nil, ErrConflict
			}
			retry = use.Result
		}
	}
	if retry != nil {
		return retry, nil
	}
	if registered {
		return nil, ErrConflict
	}
	if key == "" && len(uses) >= a.Limit {
		return nil, ErrUnauthorized
	}
	if s != nil {
		// A long sweep must not dispatch further keys after archival changes.
		v, e := baseline.OpenVerified(filepath.Join(d.runs.Name(), b.Run))
		if e != nil {
			return nil, ErrStale
		}
		digest := v.RunSHA256()
		v.Close()
		if digest != b.RunSHA256 {
			return nil, ErrStale
		}
	}
	name, digest, e := d.runManifest(p, b, bind, a.By)
	if e != nil {
		return nil, e
	}
	if e = write(d.work, bind.registration(), encode(bind)); e != nil {
		return nil, e
	}
	if e = syncDir(d.work, "requests"); e != nil {
		return nil, e
	}
	use := Reservation{Binding: bind}
	if e = write(d.work, bind.use(), encode(use)); e != nil {
		return nil, e
	}
	if e = syncDir(d.work, bind.uses()); e != nil {
		return nil, e
	}
	if d.interrupt != nil {
		if e = d.interrupt("reserved"); e != nil {
			return nil, e
		}
	}
	line, _, e := baseline.RunDerived(name, d.runs.Name(), func(x *baseline.Derivation, actual string) error {
		if !bind.matches(x) || digest != actual || !reflect.DeepEqual(x.Changes, p.Changes) {
			return ErrStale
		}
		if err := d.checkRoots(); err != nil {
			return err
		}
		registered, e := readJSON[Binding](d.work, bind.registration())
		if e != nil || *registered != bind {
			return ErrConflict
		}
		reserved, e := readJSON[Reservation](d.work, bind.use())
		if e != nil || *reserved != use {
			return ErrConflict
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	if d.interrupt != nil {
		if e = d.interrupt("published"); e != nil {
			return nil, e
		}
	}
	id := strings.Fields(line)[1]
	use.Result, e = d.result(id, bind, b.commands.GapExit)
	if e != nil {
		return nil, e
	}
	if e = replace(d.work, bind.use(), encode(use)); e != nil {
		return nil, e
	}
	return use.Result, nil
}
func (d *Dispatcher) result(run string, bind Binding, gapExit int) (*Result, error) {
	v, e := baseline.OpenVerified(filepath.Join(d.runs.Name(), run))
	if e != nil {
		return nil, e
	}
	defer v.Close()
	rec := v.Record
	if !bind.matches(rec.Derivation) {
		return nil, ErrStale
	}
	res := &Result{Run: run, RunSHA256: v.RunSHA256(), Status: rec.Status}
	for _, s := range rec.Steps {
		for _, st := range s.Stages {
			if st.ExitCode != nil && *st.ExitCode == gapExit {
				data, e := v.Evidence(st.Stderr)
				if e != nil {
					return nil, e
				}
				res.Gap, _, _ = strings.Cut(string(data), "\n")
			}
		}
	}
	return res, nil
}

// The registration predates the reservation. It can reconstruct the
// binding even if the process died in the middle of the exclusive write.
func (d *Dispatcher) reconcile() error {
	dirs, e := list(d.work, "proposals")
	if e != nil {
		return e
	}
	for _, id := range dirs {
		if valid(id) {
			if _, e = d.indexPreviews(id); e != nil {
				return e
			}
		}
	}
	requests, e := list(d.work, "requests")
	if e != nil {
		return e
	}
	for _, file := range requests {
		b, e := readJSON[Binding](d.work, "requests/"+file)
		if e != nil || !valid(b.RequestID) || !valid(b.Authorization) || b.SweepKey != "" && !valid(b.SweepKey) || file != b.RequestID+".json" {
			return ErrStale
		}
		use, e := readJSON[Reservation](d.work, b.use())
		if e == nil {
			if use.Binding != *b {
				return ErrConflict
			}
			if use.Result != nil {
				continue
			}
		}
		res, e := d.findResult(*b)
		if e != nil {
			return e
		}
		if e = replace(d.work, b.use(), encode(Reservation{*b, res})); e != nil {
			return e
		}
	}
	return nil
}
func (d *Dispatcher) findResult(b Binding) (*Result, error) {
	f, e := d.runs.Open(".")
	if e != nil {
		return nil, e
	}
	defer f.Close()
	dirs, e := f.ReadDir(-1)
	if e != nil {
		return nil, e
	}
	var match string
	for _, de := range dirs {
		if !de.IsDir() || !valid(de.Name()) {
			continue
		}
		raw, e := readFile(d.runs, de.Name()+"/run.json")
		if e != nil {
			continue
		}
		var r baseline.Record
		if json.Unmarshal(raw, &r) != nil || !b.matches(r.Derivation) {
			continue
		}
		if match != "" {
			return &Result{Status: "conflict"}, nil
		}
		match = de.Name()
	}
	if match == "" {
		return &Result{Status: "interrupted"}, nil
	}
	base, e := d.base(b.BaseRun)
	if e != nil {
		return nil, e
	}
	return d.result(match, b, base.commands.GapExit)
}
