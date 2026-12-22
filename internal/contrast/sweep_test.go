package contrast

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
)

func (f *fixture) scan(base, req string) *branch.Summary {
	t := f.t
	s, e := f.d.CreateSweep(base, "restore", "unit")
	check(t, e)
	a, e := f.d.Authorize("tester", "", []branch.Item{{Sweep: s.ID}}, 1)
	check(t, e)
	m, e := f.d.RunSweep(s.ID, a.ID, req)
	check(t, e)
	return m
}
func TestPinnedSweep(t *testing.T) {
	t.Parallel()
	f := setup(t)
	base := f.base("t01", "base")
	all := f.derive(base, "batch", "", global)
	m := f.scan(base, "scan-one")
	q := Request{Base: base, Against: []string{all.run}, Sweep: fmt.Sprintf("%s:%d", m.Sweep, m.Version)}
	before := snapshot(t, f)
	v := f.table(q)
	raw := jsonBytes(t, v)
	if v.Rows[1].Attribution != "單組恢復 48 支中變號 0 支" || v.Sweep.Completed != 48 || len(v.Sweep.Expected) != 48 || v.Sweep.SummarySHA256 != m.SummarySHA256 || v.Sweep.SweepSHA256 != m.SweepSHA256 {
		t.Fatal(v.Sweep.Issues, v.Rows[1].Attribution)
	}
	var xs []string
	for _, r := range v.Sweep.Runs {
		if r.RunSHA256 == "" || !strings.HasPrefix(r.Estimate, "-") {
			t.Fatal(r)
		}
		xs = append(xs, r.Estimate)
	}
	if len(xs) != 48 || slices.Min(xs) != "-0.217616347929" || slices.Max(xs) != "-0.346606231067" {
		t.Fatal(xs)
	}
	if before != snapshot(t, f) {
		t.Fatal("sweep verification wrote files")
	}
	sweepPath := filepath.Join(f.work, "sweeps", m.Sweep, "sweep.json")
	fixed, e := os.ReadFile(sweepPath)
	check(t, e)
	for _, name := range []string{"sweepKey", "sweepLever", "sweepBase", "sweepProposal"} {
		t.Run(name, func(t *testing.T) {
			var s branch.Sweep
			check(t, json.Unmarshal(fixed, &s))
			key := s.Expected[0]
			switch name {
			case "sweepKey":
				s.Expected = s.Expected[1:]
			case "sweepBase":
				s.Base.RunSHA256 = "bad"
			case "sweepLever":
				s.Lever = "dedupe"
			case "sweepProposal":
				s.Entries[0].Proposal = s.Entries[1].Proposal
			}
			check(t, os.WriteFile(sweepPath, jsonBytes(t, s), 0600))
			defer func() { check(t, os.WriteFile(sweepPath, fixed, 0600)) }()
			tab := f.table(q)
			if tab.Rows[1].Attribution != "未檢驗多組共同影響" || len(tab.Sweep.Issues) == 0 || ((name == "sweepKey" || name == "sweepProposal") && !strings.Contains(strings.Join(tab.Sweep.Issues, " "), key)) {
				t.Fatal(tab.Sweep.Issues)
			}
		})
	}
	path := filepath.Join(f.work, "sweeps", m.Sweep, fmt.Sprintf("summary-%d.json", m.Version))
	orig, e := os.ReadFile(path)
	check(t, e)
	for name, edit := range map[string]func(*branch.Summary){
		"missingKey":   func(s *branch.Summary) { s.Expected = s.Expected[1:] },
		"duplicateKey": func(s *branch.Summary) { s.Expected[0] = s.Expected[1] },
		"missingRun":   func(s *branch.Summary) { s.Rows = s.Rows[1:] },
		"duplicateRun": func(s *branch.Summary) { s.Rows[0].Result = s.Rows[1].Result },
		"wrongRestore": func(s *branch.Summary) { s.Rows[0].Result, s.Rows[1].Result = s.Rows[1].Result, s.Rows[0].Result },
		"unitTable":    func(s *branch.Summary) { s.Rows[0].Changed = !s.Rows[0].Changed },
		"estimate":     func(s *branch.Summary) { s.Rows[0].Estimate = "1" },
		"eligibility":  func(s *branch.Summary) { s.Rows[0].Eligibility.Run.OK = false },
		"content":      func(s *branch.Summary) { s.Rows[0].ContentSHA256 = "changed" },
		"preview":      func(s *branch.Summary) { s.Rows[0].PreviewSHA256 = "wrong" },
		"sign":         func(s *branch.Summary) { s.Rows[0].Reversed = true },
		"sha":          func(s *branch.Summary) { s.Rows[0].RunSHA256 = "wrong" },
		"partial": func(s *branch.Summary) {
			s.Status = "partial"
			for _, r := range s.Rows[1:] {
				s.Unrun = append(s.Unrun, branch.SweepRow{SweepEntry: r.SweepEntry, Result: branch.Result{Status: "not_run"}})
			}
			s.Rows = s.Rows[:1]
		},
	} {
		t.Run(name, func(t *testing.T) {
			var s branch.Summary
			check(t, json.Unmarshal(orig, &s))
			edit(&s)
			s.SummarySHA256 = ""
			var obj any
			check(t, json.Unmarshal(jsonBytes(t, s), &obj))
			s.SummarySHA256 = sha(jsonBytes(t, obj))
			check(t, os.WriteFile(path, jsonBytes(t, s), 0600))
			defer func() { check(t, os.WriteFile(path, orig, 0600)) }()
			table := f.table(q)
			if name == "duplicateRun" {
				want := m.Rows[0].Key + "、" + m.Rows[1].Key + " 重複運行 " + m.Rows[1].Run
				if !slices.Contains(table.Sweep.Issues, want) {
					t.Errorf("missing %q, got %v", want, table.Sweep.Issues)
				}
			}
			if name == "wrongRestore" && !strings.Contains(strings.Join(table.Sweep.Issues, " "), "實際 restore 增量不符") {
				t.Fatal(table.Sweep.Issues)
			}
			if name == "partial" {
				if table.Rows[1].Attribution != "掃描不完整（完成 1／48），未能檢驗多組共同影響" {
					t.Fatal(table.Sweep.Issues)
				}
			} else {
				key := m.Rows[0].Key
				if name == "missingKey" || name == "duplicateKey" {
					key = m.Expected[0]
				}
				if table.Rows[1].Attribution != "未檢驗多組共同影響" || !strings.Contains(strings.Join(table.Sweep.Issues, " "), key) {
					t.Fatal(table.Sweep.Issues)
				}
			}
		})
	}
	f.derive(base, "group", "c00650", branch.Change{Lever: "restore", Add: []string{focus}})
	next := f.scan(base, "scan-two")
	if next.Sweep == m.Sweep || next.Status != "complete" {
		t.Fatal("second sweep")
	}
	f.verify(t, raw, "")
	v.Sweep.Runs[0].RunSHA256 = "tampered"
	f.verify(t, jsonBytes(t, v), "runs[0].run_sha256")
	v.Sweep.Runs[0].RunSHA256 = m.Rows[0].RunSHA256
	v.Sweep.SummarySHA256 = "tampered"
	f.verify(t, jsonBytes(t, v), "summary_sha256")
	check(t, os.Remove(filepath.Join(f.runs, m.Rows[0].Run, "outputs/out/sample.csv")))
	f.verify(t, raw, "sweep")
}
