package branch

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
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

// Grant identifiers are safe IDs. Their ordered, delimited representation keeps
// the P03 reservation and stage journal comparable without pointer equality.
type grantList string

func (g grantList) MarshalJSON() ([]byte, error) { return json.Marshal(strings.Split(string(g), ",")) }
func (g *grantList) UnmarshalJSON(b []byte) error {
	var ids []string
	if e := json.Unmarshal(b, &ids); e != nil {
		return e
	}
	for _, id := range ids {
		if !valid(id) {
			return ErrInvalid
		}
	}
	*g = grantList(strings.Join(ids, ","))
	return nil
}

type executor string

func (e executor) IsZero() bool { return e == "" || string(e) == hash([]byte("ariadne-local")) }

type Binding struct {
	Step          Step                    `json:"step,omitzero"`
	Executor      executor                `json:"executor,omitzero"`
	GrantIDs      grantList               `json:"grant_ids,omitempty"`
	PolicyVersion int                     `json:"policy_version,omitempty"`
	CodeChange    string                  `json:"code_change,omitempty"`
	Sweep         string                  `json:"sweep,omitempty"`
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
	JobID       string `json:"job_id,omitempty"`
	RandomBasis string `json:"random_basis,omitempty"`
	ReuseFrom   string `json:"reuse_from,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Differences string `json:"differences,omitempty"`
	Run         string `json:"run"`
	RunSHA256   string `json:"run_sha256"`
	Status      string `json:"status"`
	Gap         string `json:"gap,omitempty"`
	// Refusal says why nothing was started, for example a missing program.
	Refusal string `json:"refusal,omitempty"`
}

// same leaves out the refusal, which results that were stored earlier lack.
func (r Result) same(o Result) bool {
	r.Refusal, o.Refusal = "", ""
	return r == o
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

// Runnable says whether a run of p may be authorized with this preview. For a model it
// needs the tables, which a gap has none of.
func (v *Preview) Runnable(p *Proposal) bool {
	return v.ContentSHA256 == p.ContentSHA256 && v.InScope && (v.Status == "succeeded" || v.Status == "gap" && p.Scope != scopeModel)
}

func (d *Dispatcher) pin(p *Proposal, n int) (Item, error) {
	v, e := d.ReadPreview(p.ID, n)
	if e != nil || !v.Runnable(p) {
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
		a, e := d.prepareAuthorization(by, note, items, limit, "")
		if e != nil {
			return nil, e
		}
		return d.authorize(a)
	})
}
func (d *Dispatcher) prepareAuthorization(by, note string, items []Item, limit int, at string) (*Authorization, error) {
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
	if at == "" {
		at = now()
	}
	a := &Authorization{Schema: "ariadne.authorization/v1", By: by, At: at, Note: note, Limit: limit, Items: pins}
	a.ID = a.id()
	return a, nil
}
func (d *Dispatcher) authorize(a *Authorization) (*Authorization, error) {
	if e := d.publish("authorizations/"+a.ID, "authorization.json", a); e != nil {
		return nil, e
	}
	return a, nil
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
			if e == nil {
				e = d.fit(b)
			}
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
			p, _, e := d.ready(i.Proposal)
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
	return b.Sweep == "" && x != nil && x.Mode == "run" && x.Authorization == b.Authorization && x.Item == b.Item && x.RequestID == b.RequestID && x.SweepKey == b.SweepKey && x.Proposal == b.Proposal && x.ContentSHA256 == b.ContentSHA256 && x.BaseRun == b.BaseRun && x.BaseRunSHA256 == b.BaseRunSHA256 && x.Preview == b.Preview && changeID(x) == b.CodeChange
}
func changeID(x *baseline.Derivation) string {
	if x.CodeChange == nil {
		return ""
	}
	return x.CodeChange.ID
}
func (d *Dispatcher) Run(req Request) (*Result, error) {
	return d.RunWithOptions(req, RunOptions{})
}
func (d *Dispatcher) RunWithOptions(req Request, opt RunOptions) (*Result, error) {
	var probe reuseProbe
	var verified *reuseProbe
	attempt := func(refusal error) (*Result, error) {
		return transaction(d, func(d *Dispatcher, blocked conflicts) (*Result, error) {
			p, b, e := d.checked(req.Proposal)
			scope := ""
			if p != nil {
				scope = p.Scope
			}
			if e == nil && p.Generated {
				e = ErrScope
			}
			if e == nil {
				e = refusal
			}
			if e == nil {
				var res *Result
				d.verifiedProbe = verified
				res, e = d.dispatch(req, p, b, nil, nil, blocked, opt, &probe)
				if e == errProbeRequired || e == nil || errors.Is(e, jobs.ErrDuplicate) {
					return res, e
				}
			}
			return nil, d.refuse(req, scope, e)
		})
	}
	result, err := attempt(nil)
	if err != errProbeRequired {
		return result, err
	}
	// No lock or execution reservation while the research probes run.
	var refusal *refused
	if err := probe.verify(d, opt); errors.As(err, &refusal) {
		return attempt(refusal.error)
	} else if err != nil {
		return nil, ErrConflict
	}
	verified = &probe
	return attempt(nil)
}
func (d *Dispatcher) dispatch(req Request, p *Proposal, b *baseData, s *Sweep, entry *SweepEntry, blocked conflicts, opt RunOptions, probe *reuseProbe) (*Result, error) {
	if !valid(req.RequestID) {
		return nil, ErrInvalid
	}
	if e := d.store().CheckPreviewClaim(req.RequestID, "", ""); e != nil {
		return nil, ErrConflict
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
	ids, version, e := d.codeGrant(req.RequestID, "run", p, b)
	if e != nil {
		return nil, e
	}
	bind := Binding{CodeChange: p.codeID(), GrantIDs: ids, PolicyVersion: version, RequestID: req.RequestID, Authorization: a.ID, Item: index, Proposal: p.ID, ContentSHA256: p.ContentSHA256, BaseRun: b.Run, BaseRunSHA256: b.RunSHA256, Preview: baseline.PreviewBinding{Version: item.Version, SHA256: item.PreviewSHA256}, SweepKey: key}
	if d.actor != nil {
		if d.actor.Step != nil {
			bind.Step = *d.actor.Step
		}
		bind.Executor = executor(d.actor.Executor)
		bind.GrantIDs = grantList(strings.Join(d.actor.GrantIDs, ","))
		bind.PolicyVersion = d.actor.PolicyVersion
	}
	c, e := d.conditions(p, b, opt)
	if e != nil {
		return nil, e
	}
	if r, err := d.priorRun(bind, opt, c); err != nil || r != nil {
		return r, err
	}
	if d.actor != nil {
		if err := d.agentReady(req.RequestID, p.ID); err != nil {
			return nil, err
		}
		if old, e := d.store().Get(jobs.ID(req.RequestID)); e == nil && old.Outcome == "blocked" {
			return nil, cmp.Or(withheld(old), policy.ErrDenied)
		}
	}
	if err := blocked.check(bind); err != nil {
		if r := d.inactiveResult(bind); r != nil {
			return r, nil
		}
		return nil, err
	}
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
		if e != nil || use.Result != nil && use.Result.Status == "conflict" {
			return nil, ErrConflict
		}
		if file == path.Base(bind.use()) {
			if !registered || use.Binding != bind {
				return nil, ErrConflict
			}
			if use.Result == nil {
				return d.joinRun(bind, b)
			}
			retry = use.Result
		}
	}
	if retry != nil {
		if *retry == (Result{Status: "interrupted"}) {
			return retry, nil
		}
		actual, err := d.result(retry.Run, bind, b.commands.GapExit)
		if err != nil || !actual.same(*retry) {
			return nil, ErrConflict
		}
		return actual, nil
	}
	if registered {
		return nil, ErrConflict
	}
	// Everything above returns what is on record. From here on it is new work.
	if e := d.fit(b); e != nil {
		return nil, e
	}
	if _, e := d.fetch(p, b); e != nil {
		return nil, e
	}
	if c != nil && !opt.Rerun {
		j := bind.job(nil)
		j.Conditions, j.ReuseFrom = c, opt.ReuseFrom
		store := d.offers(d.store(), bind, p, b)
		prior, err := store.Duplicate(j)
		if err != nil && !errors.Is(err, jobs.ErrDuplicate) {
			if errors.Is(err, jobs.ErrConflict) {
				return nil, ErrConflict
			}
			return nil, err
		}
		if prior != nil {
			if e := store.ReviewReuse(j); e != nil {
				return nil, e
			}
			want := reuseProbe{bind, *c, prior.ID, prior.Receipt.Run, prior.Receipt.RunSHA256}
			if probe.run == "" {
				*probe = want
				return nil, errProbeRequired
			}
			if *probe != want {
				return nil, ErrConflict
			}
			if err != nil {
				return &Result{RandomBasis: c.RandomBasis, JobID: prior.ID, Run: prior.Receipt.Run, RunSHA256: prior.Receipt.RunSHA256, Status: "duplicate"}, err
			}
		} else if probe.run != "" {
			return nil, ErrConflict
		}
	}
	if key == "" && opt.ReuseFrom == "" {
		held, err := d.registrationConflicts(nil)
		if err != nil {
			return nil, err
		}
		if len(uses)+held.count(bind, uses) >= a.Limit {
			return nil, ErrUnauthorized
		}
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
	return d.runJob(p, b, bind, name, digest, opt, c)
}
func (d *Dispatcher) result(run string, bind Binding, gapExit int) (*Result, error) {
	v, e := d.archiveResult(run, bind, gapExit)
	if e != nil {
		return nil, e
	}
	if e = d.verifyJob(bind, run, v.RunSHA256, v.Status, false); e != nil {
		return nil, e
	}
	return v, nil
}
func (d *Dispatcher) archiveResult(run string, bind Binding, gapExit int) (*Result, error) {
	if !valid(run) {
		return nil, ErrStale
	}
	v, e := baseline.OpenVerified(filepath.Join(d.runs.Name(), run))
	if e != nil {
		return nil, e
	}
	defer v.Close()
	rec := v.Record
	if !bind.matches(rec.Derivation) || rec.Status != "refused" && !reflect.DeepEqual(rec.Derivation, v.Manifest.Derivation) {
		return nil, ErrStale
	}
	res := &Result{Run: run, RunSHA256: v.RunSHA256(), Status: rec.Status}
	if r := rec.Refusal; r != nil {
		res.Refusal = strings.Join(append([]string{r.Kind}, r.Paths...), " ")
	}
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
	if e := d.CheckQuarantine(run); errors.Is(e, ErrQuarantine) {
		q, e := readJSON[quarantine](d.work, "quarantine/"+run+".json")
		if e != nil || q.Run != run || q.SHA256 != v.RunSHA256() {
			return nil, ErrStale
		}
		res.Status = "failed"
		res.Reason = "preview_mismatch"
		res.Differences = strings.Join(q.Keys, ",")
	} else if e != nil {
		return nil, e
	}
	return res, nil
}
