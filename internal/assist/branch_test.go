package assist

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// What an assistant wrote is run by the branch package, which checks it again
// and trusts nothing that the assistant said about it.
func TestChangeRuns(t *testing.T) {
	const unit = "08-2025-05"
	for scenario, want := range map[string]string{"edit_pipeline": "succeeded", "sneaky_scope": "quarantined"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			f := setup(t, "agent "+scenario)
			j, r := f.start()
			if j.Outcome != "succeeded" || r.CodeChange == "" {
				t.Fatal(j.Outcome, r.codes())
			}
			raw, e := f.s.Root.ReadFile("code_changes/" + r.CodeChange + ".json")
			must(t, e)

			runs := filepath.Join(t.TempDir(), "runs")
			must(t, os.CopyFS(runs, os.DirFS(study.runs)))
			d, e := branch.Open(runs, f.ws)
			must(t, e)
			t.Cleanup(d.Close)
			p, e := d.Propose(branch.Input{RequestID: "proposal", Base: branch.Base{Run: study.run}, Scope: "code", Reason: "合成", Label: "合成", Purpose: "核对", CreatedBy: "test",
				Selection: &branch.Reference{ID: choose(t, f.ws, unit)},
				Code:      &branch.Code{ID: r.CodeChange, SHA256: digest(raw), Impact: branch.Impact{Scope: "group", Keys: []string{unit}}}})
			must(t, e)
			allow(t, d, p)
			v, e := d.Preview(p.ID)
			must(t, e)
			if v.Status != "succeeded" || !v.InScope {
				t.Fatal(v.Status, v.Error, v.Outside)
			}
			a, e := d.Authorize("tester", "", []branch.Item{{Proposal: p.ID, Version: v.Version}}, 1)
			must(t, e)
			res, e := d.Run(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "formal", RequestedBy: "tester"})
			if res == nil {
				t.Fatal(e)
			}
			_, held := os.Stat(filepath.Join(f.ws, "quarantine", res.Run+".json"))
			if (res.Status == "succeeded") != (want == "succeeded") || (held == nil) != (want == "quarantined") || want == "quarantined" && res.Reason != "preview_mismatch" {
				t.Fatalf("%v %+v %v", e, res, held)
			}
		})
	}
}

// choose keeps the researcher's selection of one record of the unit.
func choose(t *testing.T, ws, unit string) string {
	t.Helper()
	r := lineage.Open(filepath.Join(study.runs, study.run))
	u, e := r.Unit(unit)
	must(t, e)
	key := u.Members[0].Key
	v, e := r.Record(key)
	must(t, e)
	sum := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	req := sum(key)[:32]
	id := "sel-" + sum(study.run + "\n" + req)[:32]
	raw, e := json.Marshal(map[string]any{"schema": "ariadne.selection/v1", "id": id, "context": lineage.Context{Study: r.Declaration.Study.ID, Branch: r.Declaration.Branch.ID, Run: study.run, Map: "tree", Object: lineage.Object{Kind: "coefficient", ID: "x"}, Sample: []string{}}, "request_id": req,
		"items":     []any{map[string]any{"run": study.run, "record": key, "start": 0, "end": 1, "text": string([]rune(*v.Text)[:1]), "record_sha256": sum(*v.Text), "unit": v.Unit, "state": "ok", "path_up": v.PathUp, "stop": v.Stop, "source": v.Source, "rule_version": v.Membership.RuleVersion, "label_version": v.Membership.LabelVersion}},
		"synthetic": true, "question": r.Declaration.Study.Question, "note": "合成", "status": "ok", "created_at": time.Now().UTC()})
	must(t, e)
	must(t, os.MkdirAll(filepath.Join(ws, "selections", id), 0700))
	must(t, os.WriteFile(filepath.Join(ws, "selections", id, "selection.json"), raw, 0600))
	return id
}

// allow lets the researcher preview and run this proposal.
func allow(t *testing.T, d *branch.Dispatcher, p *branch.Proposal) {
	t.Helper()
	s := d.Jobs()
	raw, e := s.ResourceObject(&jobs.Job{Binding: jobs.Binding{Kind: "run", Proposal: p.ID, ContentSHA256: p.ContentSHA256, CodeChange: p.Code.ID}})
	must(t, e)
	var o policy.Object
	must(t, json.Unmarshal(raw, &o))
	now, e := policy.Current(s, refs.Study{ID: "t01", Synthetic: true})
	must(t, e)
	next := now
	next.Grants = slices.Clone(now.Grants)
	for _, action := range []string{"preview", "run_derived"} {
		next.Grants = append(next.Grants, policy.Grant{ID: action, Fingerprint: policy.Local(), Action: action, Object: o, ExpiresAt: time.Now().Add(time.Hour)})
	}
	must(t, policy.Publish(s, next, true, now.Version))
}
