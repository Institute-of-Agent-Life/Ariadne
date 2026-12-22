package contrast

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
)

// Decode only references. Other values, including mistyped result fields,
// are compared as JSON after replay.
type bindings struct {
	Request Request        `json:"request"`
	Rows    []runPin       `json:"rows"`
	Sweep   *SweepEvidence `json:"sweep"`
}
type runPin struct {
	Run       string `json:"run"`
	RunSHA256 string `json:"run_sha256"`
}

// Neither Dispatcher.Sweep (which opens the named base) nor OpenVerified
// (which reads the whole archive) is safe until the preceding pins agree.
func (src *reader) preflight(runs, workspace string, b bindings) []string {
	if len(b.Rows) == 0 {
		return []string{"$.rows"}
	}
	if b.Sweep != nil || b.Request.Sweep != "" {
		if diff := src.preflightSweep(workspace, b); len(diff) > 0 {
			return diff
		}
	}
	// Generate keeps the first occurrence of each requested run.
	seen := map[string]bool{}
	for i, id := range append([]string{b.Request.Base}, b.Request.Against...) {
		if seen[id] {
			continue
		}
		j := len(seen)
		if j >= len(b.Rows) || b.Rows[j].Run != id {
			field := "$.request.base"
			if i > 0 {
				field = fmt.Sprintf("$.request.against[%d]", i-1)
			}
			return []string{field, fmt.Sprintf("$.rows[%d].run", j)}
		}
		seen[id] = true
	}
	if len(seen) != len(b.Rows) {
		return []string{"$.rows.length"}
	}

	// Check all run.json files before following any inventory, receipt or
	// proposal reference. A sweep run may also be an explicit comparison row.
	src.hashes = map[string]string{}
	for i, row := range b.Rows {
		if field := src.runDigest(runs, row.Run, row.RunSHA256); field != "" {
			return []string{fmt.Sprintf("$.rows[%d].%s", i, field)}
		}
	}
	if b.Sweep != nil {
		for i, row := range b.Sweep.Runs {
			if row.Run == "" {
				continue
			}
			if field := src.runDigest(runs, row.Run, row.RunSHA256); field != "" {
				return []string{fmt.Sprintf("$.sweep.runs[%d].%s", i, field)}
			}
		}
	}
	return nil
}

func (src reader) runDigest(runs, id, want string) string {
	if !identifier.MatchString(id) {
		return "run"
	}
	if previous, ok := src.hashes[id]; ok {
		if previous != want {
			return "run_sha256"
		}
		return ""
	}
	raw, err := src.file(runs, id+"/run.json")
	if err != nil || digest(raw) != want {
		return "run_sha256"
	}
	src.hashes[id] = want
	return ""
}

func (src *reader) preflightSweep(workspace string, b bindings) []string {
	pin := b.Sweep
	id, n, err := parseSweep(b.Request.Sweep)
	if pin == nil || err != nil || pin.ID != id || pin.Version != n {
		return []string{"$.request.sweep", "$.sweep.id", "$.sweep.version"}
	}
	raw, err := src.file(workspace, "sweeps/"+pin.ID+"/sweep.json")
	var s branch.Sweep
	if err != nil || json.Unmarshal(raw, &s) != nil || s.Schema != "ariadne.sweep/v1" || s.ID != pin.ID || s.Lever != "restore" {
		return []string{"$.sweep.id"}
	}
	if checkDigest(raw, s, "sweep_sha256", s.SweepSHA256) != nil || s.SweepSHA256 != pin.SweepSHA256 {
		return []string{"$.sweep.sweep_sha256"}
	}
	if s.Base.Run != b.Request.Base || s.Base.RunSHA256 != b.Rows[0].RunSHA256 {
		return []string{"$.request.base", "$.rows[0].run_sha256"}
	}
	if !slices.Equal(s.Expected, pin.Expected) || len(s.Entries) != len(s.Expected) {
		return []string{"$.sweep.expected"}
	}
	entries := map[string]branch.SweepEntry{}
	for i, x := range s.Entries {
		if _, exists := entries[x.Key]; exists || s.Expected[i] != x.Key {
			return []string{fmt.Sprintf("$.sweep.expected[%d]", i)}
		}
		entries[x.Key] = x
	}
	m, err := src.readSummary(workspace, pin.ID, pin.Version)
	if err != nil || m.SummarySHA256 != pin.SummarySHA256 {
		return []string{"$.sweep.summary_sha256"}
	}
	if m.Schema != "ariadne.sweep-summary/v1" || m.Sweep != pin.ID || m.Version != pin.Version || m.SweepSHA256 != pin.SweepSHA256 || !slices.Equal(m.Expected, pin.Expected) {
		return []string{"$.sweep.id", "$.sweep.version", "$.sweep.sweep_sha256"}
	}
	rows := slices.Concat(m.Rows, m.Failed, m.Unrun)
	if len(rows) != len(pin.Runs) || len(rows) != len(entries) {
		return []string{"$.sweep.runs.length"}
	}
	for i, row := range rows {
		want := pin.Runs[i]
		field := fmt.Sprintf("$.sweep.runs[%d]", i)
		entry, ok := entries[row.Key]
		if !ok || row.Key != want.Key {
			return []string{field + ".key"}
		}
		delete(entries, row.Key)
		if entry != row.SweepEntry || entry != want.SweepEntry {
			return itemDifferences(field, entry.Item, row.Item, want.Item)
		}
		if row.Run != want.Run {
			return []string{field + ".run"}
		}
		if row.RunSHA256 != want.RunSHA256 {
			return []string{field + ".run_sha256"}
		}
	}
	src.plan = &s
	src.summary = m
	return nil
}

// The key was checked separately. Compare both the summary and the table
// against the pinned plan so a mismatch identifies the actual item fields.
func itemDifferences(path string, plan, summary, table branch.Item) []string {
	var diff []string
	check := func(name string, a, b, c any) {
		if a != b || a != c {
			diff = append(diff, path+"."+name)
		}
	}
	check("proposal", plan.Proposal, summary.Proposal, table.Proposal)
	check("content_sha256", plan.ContentSHA256, summary.ContentSHA256, table.ContentSHA256)
	check("base_run_sha256", plan.BaseRunSHA256, summary.BaseRunSHA256, table.BaseRunSHA256)
	check("version", plan.Version, summary.Version, table.Version)
	check("preview_sha256", plan.PreviewSHA256, summary.PreviewSHA256, table.PreviewSHA256)
	check("sweep", plan.Sweep, summary.Sweep, table.Sweep)
	check("sweep_sha256", plan.SweepSHA256, summary.SweepSHA256, table.SweepSHA256)
	return diff
}
