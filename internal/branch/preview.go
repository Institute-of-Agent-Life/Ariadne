package branch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

type Preview struct {
	Schema         string            `json:"schema"`
	Proposal       string            `json:"proposal"`
	ContentSHA256  string            `json:"content_sha256"`
	Version        int               `json:"version"`
	Status         string            `json:"status"`
	ExitCode       int               `json:"exit_code"`
	Gap            string            `json:"gap,omitempty"`
	Error          string            `json:"error,omitempty"`
	InScope        bool              `json:"in_scope"`
	Outside        []string          `json:"outside"`
	Outputs        map[string]string `json:"outputs"`
	Records        []RecordDiff      `json:"records"`
	Counts         map[string]int    `json:"counts"`
	Units          []UnitDiff        `json:"units"`
	UnchangedCount int               `json:"unchanged_count"`
	Sample         SampleDiff        `json:"sample"`
	Downstream     []Downstream      `json:"downstream"`
	NearMisses     []NearMiss        `json:"near_misses"`
	DataChanges    []DataChange      `json:"data_changes,omitempty"`
	Note           string            `json:"note,omitempty"`
}
type RecordDiff struct {
	Key    string `json:"key"`
	Old    row    `json:"old"`
	New    row    `json:"new"`
	Change string `json:"change"`
}
type UnitDiff struct {
	Unit string `json:"unit"`
	Old  row    `json:"old"`
	New  row    `json:"new"`
}
type SampleDiff struct {
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
}
type Downstream struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}
type NearMiss struct {
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

func previewPath(id string, n int) string { return fmt.Sprintf("proposals/%s/previews/%d", id, n) }
func (d *Dispatcher) Preview(id string) (*Preview, error) {
	return transaction(d, func(d *Dispatcher, _ conflicts) (*Preview, error) {
		p, b, e := d.ready(id)
		if e != nil {
			return nil, d.refuse(Request{Proposal: id}, "", e)
		}
		return d.preview(p, b)
	})
}
func (d *Dispatcher) ReadPreview(id string, n int) (*Preview, error) {
	if !valid(id) || n < 1 {
		return nil, ErrInvalid
	}
	dir := previewPath(id, n)
	mark, e := readFile(d.work, dir+"/complete")
	if e != nil {
		return nil, e
	}
	v, e := readJSON[Preview](d.work, dir+"/preview.json")
	if e != nil || v.Schema != "ariadne.preview/v1" || v.Proposal != id || v.Version != n || hash(encode(v)) != string(mark) {
		return nil, ErrStale
	}
	if e = d.verifyOutputs(dir, v); e != nil {
		return nil, e
	}
	return v, nil
}
func (d *Dispatcher) verifyOutputs(dir string, v *Preview) error {
	for file, digest := range v.Outputs {
		raw, e := readFile(d.work, dir+"/"+file)
		if e != nil || hash(raw) != digest {
			return ErrStale
		}
	}
	return nil
}
func (d *Dispatcher) PreviewVersions(id string) ([]int, error) {
	if !valid(id) {
		return nil, ErrInvalid
	}
	v, e := readJSON[[]int](d.work, "proposals/"+id+"/previews/index.json")
	if errors.Is(e, os.ErrNotExist) {
		return []int{}, nil
	}
	if e != nil {
		return nil, e
	}
	return *v, nil
}

// Only the lock holder allocates versions. Missing markers cannot be
// inferred from the presence of an output or even a complete-looking JSON.
func (d *Dispatcher) indexPreviews(id string) (int, error) {
	parent := "proposals/" + id + "/previews"
	dirs, e := list(d.work, parent)
	if e != nil {
		return 0, e
	}
	done := []int{}
	last := 0
	for _, dir := range dirs {
		n, e := strconv.Atoi(dir)
		if e != nil || n < 1 {
			continue
		}
		last = max(last, n)
		base := parent + "/" + dir
		if mark, err := readFile(d.work, base+"/complete"); err == nil {
			if len(mark) == 64 {
				done = append(done, n)
			}
		} else if errors.Is(err, os.ErrNotExist) {
			if owner, err := readJSON[previewOwner](d.work, httpPreviewPath(id, n)+"/owner.json"); err == nil {
				if _, err = d.work.Stat("active/" + jobs.ID(owner.jobRequest())); err == nil {
					continue
				}
			}
			if _, e = d.work.Lstat(base + "/interrupted"); errors.Is(e, os.ErrNotExist) {
				if e = write(d.work, base+"/interrupted", []byte("interrupted")); e != nil {
					return 0, e
				}
			}
		} else {
			return 0, err
		}
	}
	slices.Sort(done)
	if last > 0 {
		old, e := d.PreviewVersions(id)
		if e != nil || !slices.Equal(done, old) || len(done) == 0 && len(dirs) == 1 {
			if e = replace(d.work, parent+"/index.json", encode(done)); e != nil {
				return 0, e
			}
		}
	}
	return last + 1, nil
}
func (d *Dispatcher) preview(p *Proposal, b *baseData) (*Preview, error) {
	owner := previewOwner{Request: "preview-" + token(), Proposal: p.ID}
	if _, _, e := d.previewGrant(owner, p, b); e != nil {
		return nil, e
	}
	n, e := d.reservePreview(owner)
	if e != nil {
		return nil, e
	}
	return d.previewJob(owner, p, b, n)
}
func (d *Dispatcher) computePreview(p *Proposal, b *baseData, n int, dir string, afterSetup func() error) (*Preview, error) {
	v := &Preview{Schema: "ariadne.preview/v1", Proposal: p.ID, ContentSHA256: p.ContentSHA256, Version: n, Status: "failed", ExitCode: -1, Outputs: map[string]string{}, Outside: []string{}, Records: []RecordDiff{}, Units: []UnitDiff{}, Counts: map[string]int{"entered": 0, "left": 0, "relabeled": 0, "reweighted": 0}, Sample: SampleDiff{[]string{}, []string{}}, NearMisses: []NearMiss{}, Downstream: []Downstream{}}
	if b.commands.Preview == nil {
		v.Error = "研究没有声明预览"
	} else {
		m, files, e := b.derive(p)
		if e != nil {
			return nil, e
		}
		if p.Scope == scopeInputs {
			if ok, e := d.foresee(p, b, m, files, v); e != nil || !ok {
				return v, e
			}
		}
		argv, e := d.preparePreview(dir, b, m, files, false)
		if afterSetup != nil {
			if e != nil {
				return nil, e
			}
			if e = afterSetup(); e != nil {
				return nil, e
			}
		}
		var data tables
		if e == nil {
			data, e = d.executePreview(dir, b, m.Steps[0], argv, v)
		}
		switch {
		case e != nil:
			v.Error = e.Error()
		case v.Gap != "":
			v.Status = "gap"
			// A gap shows nothing about the reach of changed code or data, or of a model.
			v.InScope = p.Code == nil && p.Scope != scopeInputs && p.Scope != scopeModel
		default:
			v.Status = "succeeded"
			v.InScope = true
			b.diff(p, v, data)
			if p.Scope == scopeInputs {
				if e = d.confine(p, b, dir, files, data, v); e != nil {
					return nil, e
				}
			}
		}
	}
	return v, nil
}
func (d *Dispatcher) previewCommand(dir string, b *baseData, m baseline.Manifest, files map[string][]byte, batch bool, v *Preview) (tables, error) {
	argv, e := d.preparePreview(dir, b, m, files, batch)
	if e != nil {
		return nil, e
	}
	return d.executePreview(dir, b, m.Steps[0], argv, v)
}
func (d *Dispatcher) preparePreview(dir string, b *baseData, m baseline.Manifest, files map[string][]byte, batch bool) ([]string, error) {
	l := b.commands
	if l.Preview == nil {
		return nil, ErrInvalid
	}
	for k, data := range files {
		if e := write(d.work, dir+"/"+k, data); e != nil {
			return nil, e
		}
	}
	step := m.Steps[0]
	argv := slices.Clone(step.Pipeline[l.Stage])
	if batch {
		argv = append(argv, l.Batch.Flag, l.Batch.File)
	}
	argv = append(argv, l.Preview.Append...)
	step.Pipeline[l.Stage] = argv
	m.Confirmation = nil
	m.Derivation.Mode = "preview"
	if e := write(d.work, dir+"/manifest.json", manifestBytes(m)); e != nil {
		return nil, e
	}
	for _, file := range l.Preview.Outputs {
		if e := parents(d.work, path.Join(dir, file), true); e != nil {
			return nil, e
		}
	}
	return argv, nil
}
func (d *Dispatcher) executePreview(dir string, b *baseData, step baseline.Step, argv []string, v *Preview) (tables, error) {
	l := b.commands
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(step.TimeoutSeconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = filepath.Join(d.work.Name(), dir, step.Workdir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	var diag bytes.Buffer
	cmd.Stderr = &diag
	var e error
	if d.group == nil {
		e = cmd.Run()
	} else {
		cmd.Env = d.group.Env()
		cmd.SysProcAttr.Pgid = d.group.PGID
		cmd.Cancel = func() error { d.group.Stop(); return nil }
		if e = d.group.Start(ctx, cmd); e == nil {
			if e = d.group.Record(cmd.Process.Pid, "preview"); e != nil {
				d.group.Stop()
			}
			e = errors.Join(e, cmd.Wait())
		}
	}
	if cmd.ProcessState != nil {
		v.ExitCode = cmd.ProcessState.ExitCode()
	}
	if e != nil {
		reason, _, _ := strings.Cut(diag.String(), "\n")
		if v.ExitCode == l.GapExit && strings.TrimSpace(reason) != "" && ctx.Err() == nil {
			v.Gap = reason
			return nil, nil
		}
		return nil, fmt.Errorf("预览失败 %w %s", e, reason)
	}
	t := tables{}
	for _, file := range l.Preview.Outputs {
		raw, e := readFile(d.work, dir+"/"+file)
		if e != nil {
			return nil, e
		}
		v.Outputs[file] = hash(raw)
		for _, k := range []string{"sample", "membership", "unit"} {
			spec := b.decl.Levels[k]
			if spec.File != "outputs/"+file {
				continue
			}
			t[k], e = parseCSV(raw, spec.Key)
			if e != nil {
				return nil, e
			}
		}
	}
	return t, nil
}
func union(a, c table) []string {
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range c {
		keys[k] = true
	}
	return sorted(keys)
}
func (b *baseData) valuesFor(data tables, level, id string, fields ...string) row {
	if data[level][id] == nil {
		return nil
	}
	out := row{}
	for _, k := range fields {
		out[k] = b.get(data, level, id, k)
		if k == "label_state" && out[k] == "" {
			out[k] = "determined"
		}
	}
	return out
}

// Reached is something that a change can alter: a node of the declared flow, or
// the coefficient at the end of it.
type Reached struct{ Kind, ID string }

// reaches follows the declared flow from the nodes that a change acts on. Every
// lever of the cleaning and every change of code acts there, as derive does.
func (b *baseData) reaches() (out []Reached) {
	return b.downstream(func(n lineage.FlowNode) bool { return n.Kind == "cleaning" })
}
func (b *baseData) downstream(from func(lineage.FlowNode) bool) (out []Reached) {
	reachable := map[string]bool{}
	for _, n := range b.decl.Flow.Nodes {
		if from(n) {
			reachable[n.ID] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for _, e := range b.decl.Flow.Edges {
			if reachable[e.From] && !reachable[e.To] {
				reachable[e.To] = true
				changed = true
			}
		}
	}
	for _, n := range b.decl.Flow.Nodes {
		if reachable[n.ID] && n.Kind != "cleaning" {
			out = append(out, Reached{n.Kind, n.ID})
		}
	}
	return append(out, Reached{"coefficient", b.decl.Coefficient.Term})
}
func (b *baseData) diff(p *Proposal, v *Preview, t tables) {
	outside := map[string]bool{}
	for _, key := range union(b.data["membership"], t["membership"]) {
		fields := []string{"kept", "reason_code", "weight", "in_numerator", "label_state"}
		old, next := b.valuesFor(b.data, "membership", key, fields...), b.valuesFor(t, "membership", key, fields...)
		a, z := b.member(key, "unit"), b.get(t, "membership", key, "unit")
		if !reflect.DeepEqual(b.data["membership"][key], t["membership"][key]) && (!p.allows(b, key, a) || a != z && p.Scope != scopeInputs) {
			outside[key] = true
		}
		if reflect.DeepEqual(old, next) {
			continue
		}
		kind := "relabeled"
		switch {
		case old["kept"] != next["kept"] && next["kept"] == "1":
			kind = "entered"
		case old["kept"] != next["kept"]:
			kind = "left"
		case old["weight"] != next["weight"]:
			kind = "reweighted"
		}
		if p.Scope == scopeInputs {
			kind = arrival(kind, old, next)
		}
		v.Records = append(v.Records, RecordDiff{key, old, next, kind})
		v.Counts[kind]++
	}
	for _, k := range union(b.data["unit"], t["unit"]) {
		fields := []string{"numerator", "denominator", "value", "in_sample"}
		old, next := b.valuesFor(b.data, "unit", k, fields...), b.valuesFor(t, "unit", k, fields...)
		if p.Scope == scopeModel && !b.kept(t, k) {
			outside[k] = true
		}
		if reflect.DeepEqual(b.data["unit"][k], t["unit"][k]) {
			v.UnchangedCount++
			continue
		}
		v.Units = append(v.Units, UnitDiff{k, old, next})
		if !p.allows(b, "", k) {
			outside[k] = true
		}
	}
	for _, k := range union(b.data["sample"], t["sample"]) {
		old, next := b.data["sample"][k], t["sample"][k]
		switch {
		case old == nil:
			v.Sample.Added = append(v.Sample.Added, k)
		case next == nil:
			v.Sample.Removed = append(v.Sample.Removed, k)
		case p.Code == nil && p.Scope != scopeModel || reflect.DeepEqual(old, next):
			// A lever of the cleaning is held only to the membership of the sample.
			continue
		}
		// A model leaves the row of a unit that stays in the sample as it was.
		if !p.allows(b, "", k) || p.Scope == scopeModel && old != nil && next != nil {
			outside[k] = true
		}
	}
	if p.Scope == scopeModel {
		for _, k := range slices.Concat(b.misplaced(b.data), b.misplaced(t)) {
			outside[k] = true
		}
	}
	v.Outside = sorted(outside)
	v.InScope = len(outside) == 0
	for _, x := range b.reachedBy(p, v) {
		v.Downstream = append(v.Downstream, Downstream{x.ID, "未重算"})
	}
	scope, delta := p.reach()
	near := map[string]string{}
	switch scope {
	case "record":
		groups := map[string]bool{}
		for _, k := range delta {
			groups[b.member(k, "group")] = true
		}
		for key := range b.data["membership"] {
			if groups[b.member(key, "group")] && !slices.Contains(delta, key) {
				near[key] = "同文组内未选择的记录"
			}
		}
	case "group":
		groups := map[string]int{}
		for key := range b.data["membership"] {
			u, g := b.member(key, "unit"), b.member(key, "group")
			groups[g]++
			if u != delta[0] && b.product(u) == b.product(delta[0]) && groups[g] > 1 {
				near[u] = "同产品其他月份也有同文组"
			}
		}
	}
	for _, k := range sorted(near) {
		v.NearMisses = append(v.NearMisses, NearMiss{k, near[k]})
	}
}
