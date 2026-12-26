package branch

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

type Adoption struct {
	Study          string   `json:"study"`
	Synthetic      bool     `json:"synthetic"`
	Schema         string   `json:"schema"`
	ID             string   `json:"id"`
	Proposal       string   `json:"proposal"`
	Run            string   `json:"run"`
	RunSHA256      string   `json:"run_sha256"`
	By             string   `json:"by"`
	At             string   `json:"at"`
	Status         string   `json:"status"`
	Scope          string   `json:"scope"`
	Reason         string   `json:"reason"`
	ManifestSHA256 string   `json:"manifest_sha256"`
	Changes        []Change `json:"changes"`
	Priority       string   `json:"priority"`
	Recheck        string   `json:"recheck"`
	Global         string   `json:"global"`
	Outside        string   `json:"outside"`
	Batch          string   `json:"batch"`
	Conflicts      []string `json:"conflicts"`
	// Adoptions from before decisions existed have none.
	DecisionRequestID string `json:"decision_request_id,omitempty"`
}

// Adoptions lists those that nobody withdrew. One that conflicts with another
// is among them, although it does not apply.
func (d *Dispatcher) Adoptions() ([]Adoption, error) {
	all, e := d.AdoptionHistory()
	if e != nil {
		return nil, e
	}
	out := []Adoption{}
	for _, a := range all {
		if a.WithdrawnBy == "" {
			out = append(out, a.Adoption)
		}
	}
	return out, nil
}

// Adopt is AdoptRequest for a caller that will not retry.
func (d *Dispatcher) Adopt(id, run, by string) (*Adoption, error) {
	return d.AdoptRequest(NewRequestID(), id, run, by)
}
func (d *Dispatcher) adopt(identity, id, run, by string) (*Adoption, error) {
	if !valid(run) || strings.TrimSpace(by) == "" {
		return nil, ErrInvalid
	}
	if e := d.CheckQuarantine(run); e != nil {
		return nil, e
	}
	p, b, e := d.ready(id)
	if e != nil {
		return nil, e
	}
	if !slices.Contains([]string{"record", "group", "class"}, p.Scope) {
		return nil, fmt.Errorf("%w: 仅可采纳记录或单位例外", ErrScope)
	}
	dir := filepath.Join(d.runs.Name(), run)
	v, e := baseline.OpenVerified(dir)
	if e != nil {
		return nil, e
	}
	defer v.Close()
	x := v.Record.Derivation
	if x == nil || x.Proposal != id || x.ContentSHA256 != p.ContentSHA256 || x.BaseRun != b.Run || x.BaseRunSHA256 != b.RunSHA256 || !reflect.DeepEqual(x.Changes, p.Changes) || !valid(x.RequestID) || v.Record.Status != "succeeded" {
		return nil, ErrStale
	}
	if e = d.CheckRunEvidence(run, v.RunSHA256(), v.Record.Status, x); e != nil {
		return nil, e
	}
	auth, e := d.Authorization(x.Authorization)
	if e != nil || x.Item < 0 || x.Item >= len(auth.Items) {
		return nil, ErrUnauthorized
	}
	pin, e := d.pin(p, x.Preview.Version)
	if e != nil || auth.Items[x.Item] != pin || pin.PreviewSHA256 != x.Preview.SHA256 {
		return nil, ErrStale
	}
	bind, e := readJSON[Binding](d.work, "requests/"+x.RequestID+".json")
	if e != nil || !bind.matches(x) {
		return nil, ErrConflict
	}
	use, e := readJSON[Reservation](d.work, bind.use())
	if e != nil || use.Binding != *bind || use.Result == nil || use.Result.Run != run || use.Result.RunSHA256 != v.RunSHA256() || use.Result.Status != "succeeded" {
		return nil, ErrUnauthorized
	}
	l := lineage.Open(dir)
	if !l.Eligibility.OK() {
		return nil, lineage.ErrIneligible
	}
	m, files, e := b.derive(p)
	if e != nil {
		return nil, e
	}
	if !reflect.DeepEqual(m.Steps, v.Manifest.Steps) {
		return nil, fmt.Errorf("%w: 全局规则或命令改变", ErrStale)
	}
	for _, f := range v.Record.Files {
		if hash(files[f.Path]) != f.SHA256 {
			return nil, fmt.Errorf("%w: %s", ErrStale, f.Path)
		}
	}
	next := tables{}
	for _, k := range []string{"membership", "unit", "sample"} {
		spec := l.Declaration.Levels[k]
		raw, e := v.Evidence(spec.File)
		if e != nil {
			return nil, e
		}
		next[k], e = parseCSV(raw, spec.Key)
		if e != nil {
			return nil, e
		}
		if k == "membership" {
			prev, e := readFile(d.work, previewPath(id, pin.Version)+"/"+strings.TrimPrefix(spec.File, "outputs/"))
			if e != nil {
				return nil, e
			}
			rows, e := parseCSV(prev, spec.Key)
			if e != nil || !reflect.DeepEqual(rows, next[k]) {
				return nil, fmt.Errorf("%w: 成员表与授权预览不同", ErrStale)
			}
		}
	}
	if e = b.checkDecisions(p, next, l); e != nil {
		return nil, e
	}
	a := &Adoption{Study: b.decl.Study.ID, Synthetic: b.decl.Synthetic, Schema: "ariadne.adoption/v1", ID: identity, Proposal: id, Run: run, RunSHA256: v.RunSHA256(), By: by, At: now(), Status: "adopted", Scope: p.Scope, Reason: p.Reason, ManifestSHA256: b.ManifestSHA256, Changes: p.Changes, Priority: "例外先於規則", Recheck: "基準清單、槓桿聲明或例外清單改變時", Global: "pass", Outside: "pass", Batch: "not_applicable", Conflicts: []string{}}
	if b.commands.Batch != nil {
		if e = d.checkBatch(b, m, files); e != nil {
			return nil, e
		}
		a.Batch = "pass"
	}
	old, e := d.AdoptionHistory()
	if e != nil {
		return nil, e
	}
	for _, prior := range old {
		if !prior.Effective() || prior.Study != a.Study || prior.Synthetic != a.Synthetic {
			continue
		}
		for _, first := range prior.Changes {
			for _, second := range a.Changes {
				if first.Lever != second.Lever {
					continue
				}
				for _, k := range first.Add {
					if slices.Contains(second.Remove, k) {
						a.Conflicts = append(a.Conflicts, prior.ID)
					}
				}
				for _, k := range first.Remove {
					if slices.Contains(second.Add, k) {
						a.Conflicts = append(a.Conflicts, prior.ID)
					}
				}
			}
		}
	}
	if len(a.Conflicts) > 0 {
		a.Status = "undetermined"
	}
	return a, nil
}
func (b *baseData) checkDecisions(p *Proposal, next tables, l *lineage.Run) error {
	c := p.Changes[0]
	seen := map[string]bool{}
	for _, k := range union(b.data["membership"], next["membership"]) {
		unit := b.member(k, "unit")
		if unit == "" || unit != b.get(next, "membership", k, "unit") {
			return fmt.Errorf("%w: 成员或单位改变 %s", ErrStale, k)
		}
		if !p.allows(b, k, unit) {
			for _, col := range []string{"kept", "reason", "reason_code", "weight", "in_numerator"} {
				if b.member(k, col) != b.get(next, "membership", k, col) {
					return fmt.Errorf("%w: 范围外 %s %s 改变", ErrScope, k, col)
				}
			}
			if (b.data["sample"][unit] == nil) != (next["sample"][unit] == nil) || b.get(b.data, "unit", unit, "in_sample") != b.get(next, "unit", unit, "in_sample") {
				return fmt.Errorf("%w: 范围外入样改变", ErrScope)
			}
			continue
		}
		v, e := l.Record(k)
		if e != nil || v.Membership == nil || v.Stop != nil || len(v.PathUp) == 0 || v.PathUp[len(v.PathUp)-1].Level != "coefficient" {
			return fmt.Errorf("%w: %s 无法回到系数", ErrStale, k)
		}
		m := v.Membership
		if c.Lever == "restore_record" {
			seen[k] = true
			if slices.Contains(c.Add, k) && (!m.Kept || m.ReasonCode != "exception_restore" || m.Rule != b.member(k, "rule") || b.get(next, "membership", b.member(k, "representative"), "kept") != "1") {
				return fmt.Errorf("%w: %s 恢复决定未落实", ErrStale, k)
			}
			if slices.Contains(c.Remove, k) && m.ReasonCode == "exception_restore" {
				return ErrStale
			}
		} else {
			seen[unit] = true
			if slices.Contains(c.Add, unit) && (!m.Kept || m.Rule != b.levers["restore"].Rule || m.ReasonCode != "kept" && m.ReasonCode != "exception_restore") {
				return fmt.Errorf("%w: %s 未逐条计数", ErrStale, k)
			}
			if slices.Contains(c.Remove, unit) && m.Rule != b.levers["dedupe"].Values[b.values["dedupe"]].Argv.Word {
				return ErrStale
			}
		}
	}
	for _, key := range append(slices.Clone(c.Add), c.Remove...) {
		if !seen[key] {
			return fmt.Errorf("%w: 缺少预期键 %s", ErrStale, key)
		}
		unit := key
		if c.Lever == "restore_record" {
			unit = b.member(key, "unit")
		}
		u, e := l.Unit(unit)
		if e != nil || u.Status != "verified" {
			return fmt.Errorf("%w: 单位 %s 未核实", ErrStale, unit)
		}
	}
	return nil
}
func (d *Dispatcher) checkBatch(b *baseData, m baseline.Manifest, files map[string][]byte) error {
	if e := d.store().DecidedLocked(); e != nil {
		return e
	}
	batch := b.commands.Batch
	root := ".tmp-batch-" + token()
	if e := d.work.Mkdir(root, 0700); e != nil {
		return e
	}
	defer d.work.RemoveAll(root)
	var base baseline.Manifest
	if e := json.Unmarshal(encode(b.manifest), &base); e != nil {
		return e
	}
	base.Derivation = &baseline.Derivation{BaseRun: b.Run, BaseRunSHA256: b.RunSHA256}
	before, e := d.previewCommand(root+"/base", b, base, b.files, true, &Preview{Outputs: map[string]string{}})
	if e != nil || before == nil {
		return fmt.Errorf("%w: 基准新批次预览失败", ErrStale)
	}
	after, e := d.previewCommand(root+"/derived", b, m, files, true, &Preview{Outputs: map[string]string{}})
	if e != nil || after == nil {
		return fmt.Errorf("%w: 派生新批次预览失败", ErrStale)
	}
	expected, e := parseCSV(b.files[batch.File], b.decl.Levels["membership"].Key)
	if e != nil {
		return e
	}
	seen := map[string]bool{}
	for key, x := range expected {
		unit := x[b.col("membership", "unit")]
		if !slices.Contains(batch.Units, unit) || b.get(before, "membership", key, "unit") != unit || !reflect.DeepEqual(before["membership"][key], after["membership"][key]) {
			return fmt.Errorf("%w: 新批次 %s 改变", ErrScope, key)
		}
		seen[unit] = true
	}
	for _, key := range union(before["membership"], after["membership"]) {
		if expected[key] == nil && (slices.Contains(batch.Units, b.get(before, "membership", key, "unit")) || slices.Contains(batch.Units, b.get(after, "membership", key, "unit"))) {
			return ErrScope
		}
	}
	if len(seen) != len(batch.Units) {
		return ErrStale
	}
	return nil
}
